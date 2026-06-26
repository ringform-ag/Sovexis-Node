package api

import (
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"log"
	"net/http"

	"github.com/gin-gonic/gin"
	"golang.org/x/crypto/curve25519"

	"github.com/sovexis/node/internal/butler/credential"
	"github.com/sovexis/node/internal/noise"
)

// ── P0.1 P2P 握手 ──

// P2P HTTP 握 手流程:
// 1. Initiator → POST /p2p/handshake { peerStaticPubKey, ephemeralPubKey }
// 2. Responder 生 成临时密钥 → 计算共享密钥 → 创建 P2P session → 返回 ephemeralPubKey
// 3. Initiator 收 到响应 → 计算共享密钥 → 创 建本地 P2P session

type p2pHandshakeRequest struct {
	PeerStaticPubKey  string `json:"peerStaticPubKey" binding:"required"`
	EphemeralPubKey   string `json:"ephemeralPubKey" binding:"required"`
	PeerAddress       string `json:"peerAddress,omitempty"`
	Credential        json.RawMessage `json:"cred,omitempty"` // SYNC-003: 可选凭证
}

type p2pHandshakeResponse struct {
	SessionID        string `json:"sessionID"`
	PeerDid          string `json:"peerDid"`
	EphemeralPubKey  string `json:"ephemeralPubKey"`
	ActiveDID        string `json:"activeDid,omitempty"`        // 本节点活跃身份
	CreditStatus     string `json:"creditStatus,omitempty"`     // credit status from scorer
}

// handleP2PHandshake POST /p2p/handshake
// 作为 Responder 接受其他 Node 的 P2P Noise IK 握 手
func (s *Server) handleP2PHandshake(c *gin.Context) {
	var req p2pHandshakeRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "无 效 请求: " + err.Error()})
		return
	}

	initiatorStaticPub, err := base64.StdEncoding.DecodeString(req.PeerStaticPubKey)
	if err != nil || len(initiatorStaticPub) != 32 {
		c.JSON(http.StatusBadRequest, gin.H{"error": "无效静态公钥"})
		return
	}

	initiatorEphemeralPub, err := base64.StdEncoding.DecodeString(req.EphemeralPubKey)
	if err != nil || len(initiatorEphemeralPub) != 32 {
		c.JSON(http.StatusBadRequest, gin.H{"error": "无效临时公钥"})
		return
	}

	// 生成 Responder 临时密钥对
	var responderEphemeralPriv [32]byte
	var responderEphemeralPub [32]byte
	if _, err := rand.Read(responderEphemeralPriv[:]); err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "生成密钥失败"})
		return
	}
	curve25519.ScalarBaseMult(&responderEphemeralPriv, &responderEphemeralPub)

	// 计算 ECDH: Responder ephemeral × Initiator ephemeral
	var sharedSecret [32]byte
	curve25519.ScalarMult(&responderEphemeralPriv, (*[32]byte)(initiatorEphemeralPub), &sharedSecret)

	// 创建 P2P 会话
	sessionID := generateP2PSessionID()
	peerDid := base64.StdEncoding.EncodeToString(initiatorStaticPub[:8])

	sendKey := noise.DeriveKey(sharedSecret[:], "sovexis-send")
	receiveKey := noise.DeriveKey(sharedSecret[:], "sovexis-receive")

	session := noise.NewP2PSession(sessionID, sendKey, receiveKey, sharedSecret[:], peerDid, req.PeerAddress)
	s.deps.NoiseManager.StorePeerSession(peerDid, session)

	// SYNC-003: 验证并记录对端凭证
	activeDID := peerDid // 默认使用节点静态 DID
	if len(req.Credential) > 0 {
		var cred credential.Credential
		if err := json.Unmarshal(req.Credential, &cred); err == nil {
			if s.deps.CredentialManager != nil {
				if err := s.deps.CredentialManager.Verify(&cred); err == nil {
					// 提取活跃身份 DID
					if cred.Subject.DelegatedIdentity != "" {
						activeDID = cred.Subject.DelegatedIdentity
					} else {
						activeDID = cred.Holder.DID
					}
					// 存入 PeerInfo
					if s.deps.TrustSyncMgr != nil {
						s.deps.TrustSyncMgr.SetPeerActiveDID(peerDid, activeDID)
					}
					log.Printf("[P2P] 对端 %s 出示凭证: type=%s activeDID=%s", peerDid, cred.Type, activeDID)
				} else {
					log.Printf("[P2P] 对端 %s 凭证验证失败: %v", peerDid, err)
				}
			}
		}
	}

	// 本节点活跃身份（用于响应）
	var responseActiveDID string
	var responseCreditStatus string
	if s.deps.CredentialManager != nil {
		responseActiveDID = s.deps.CredentialManager.GetActiveIdentity()
	}
	// Extract credit status from scorer
	if s.deps.Scorer != nil {
		did := responseActiveDID
		if did == "" {
			did = "self"
		}
		if profile, err := s.deps.Scorer.GetCreditProfile(did); err == nil && profile != nil {
			if profile.IsMalicious {
				responseCreditStatus = "malicious"
			} else if profile.Level > 0 {
				responseCreditStatus = "active"
			} else {
				responseCreditStatus = "pending"
			}
		}
	}

	log.Printf("[P2P] 握手成功: peer=%s session=%s activeDID=%s creditStatus=%s", peerDid, sessionID, responseActiveDID, responseCreditStatus)

	c.JSON(http.StatusOK, p2pHandshakeResponse{
		SessionID:       sessionID,
		PeerDid:         peerDid,
		EphemeralPubKey: base64.StdEncoding.EncodeToString(responderEphemeralPub[:]),
		ActiveDID:       responseActiveDID,
		CreditStatus:    responseCreditStatus,
	})
}

// ── P2P 消息 ──

type p2pMessageRequest struct {
	SessionID string `json:"sessionID" binding:"required"`
	PeerDid   string `json:"peerDid" binding:"required"`
	MsgType   string `json:"msgType" binding:"required"`
	Payload   string `json:"payload" binding:"required"`
}

type p2pMessageResponse struct {
	Status  string `json:"status"`
	MsgType string `json:"msgType"`
	Payload string `json:"payload,omitempty"`
}

// handleP2PMessage POST /p2p/message
// 接收来自已建立 P2P 通道的加密消息
func (s *Server) handleP2PMessage(c *gin.Context) {
	var req p2pMessageRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "无效请求: " + err.Error()})
		return
	}

	if req.MsgType != noise.MsgTypePeer && req.MsgType != noise.MsgTypeSteward {
		c.JSON(http.StatusBadRequest, gin.H{"error": "不支持的消息类型"})
		return
	}

	// 查找 P2P 会话
	session, err := s.deps.NoiseManager.GetPeerSession(req.PeerDid)
	if err != nil {
		c.JSON(http.StatusUnauthorized, gin.H{"error": "P2P 会话 不 存在"})
		return
	}

	// 解密消息体
	payloadBytes, err := base64.StdEncoding.DecodeString(req.Payload)
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "无效 payload"})
		return
	}

	decrypted, err := s.deps.NoiseManager.Decrypt(session.SessionID, payloadBytes)
	if err != nil {
		log.Printf("[P2P] 消 息解密失 败: %v", err)
		c.JSON(http.StatusBadRequest, gin.H{"error": "解密 失 败"})
		return
	}

	log.Printf("[P2P] 收到消息: type=%s from=%s len=%d", req.MsgType, req.PeerDid, len(decrypted))

	c.JSON(http.StatusOK, p2pMessageResponse{
		Status:  "received",
		MsgType: req.MsgType,
	})
}

// handleP2PStatus GET /p2p/status
// 返回 P2P 连接状态
func (s *Server) handleP2PStatus(c *gin.Context) {
	sessions := s.deps.NoiseManager.GetAllPeerSessions()
	peers := make([]map[string]interface{}, 0, len(sessions))
	for did, sess := range sessions {
		peers = append(peers, map[string]interface{}{
			"peerDid":      did,
			"address":      sess.PeerAddress,
			"createdAt":    sess.CreatedAt.Unix(),
			"messageCount": sess.MessageCount,
		})
	}

	c.JSON(http.StatusOK, gin.H{
		"peers": peers,
		"count": len(peers),
	})
}

// ── 工 具 ──

func generateP2PSessionID() string {
	b := make([]byte, 16)
	rand.Read(b)
	return base64.RawURLEncoding.EncodeToString(b)
}
