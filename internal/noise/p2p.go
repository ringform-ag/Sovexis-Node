package noise

import (
	"crypto/rand"
	"encoding/binary"
	"fmt"
	"net"
	"sync"
	"time"

	"golang.org/x/crypto/curve25519"
)

// ── P2P 手 し
// app 端握手使用 AcceptHandshake（Node 做 Responder）
// P2P 握手扩展，使 Node 既能响应 App 端握手，也能主动向其他 Node 发起握手

// InitiateHandshake 作为 Initiator 向对端 Node 发起 Noise IK 握手。
// peerStaticPubKey: 对端 Node 的 Ed25519 静态公钥
// peerAddress: 对端 Node 地址 (host:port)
func (sm *SessionManager) InitiateHandshake(peerStaticPubKey []byte, peerAddress string) (*NoiseSession, error) {
	if len(peerStaticPubKey) != 32 {
		return nil, ErrInvalidPublicKey
	}

	// 生成 Initiator 临时密钥
	var initiatorEphemeralPrivate [32]byte
	var initiatorEphemeralPublic [32]byte
	if _, err := rand.Read(initiatorEphemeralPrivate[:]); err != nil {
		return nil, fmt.Errorf("生成临时密钥失败: %w", err)
	}
	curve25519.ScalarBaseMult(&initiatorEphemeralPrivate, &initiatorEphemeralPublic)

	// ECDH: Initiator ephemeral × Responder static
	var sharedSecret [32]byte
	curve25519.ScalarMult(&sharedSecret, &initiatorEphemeralPrivate, (*[32]byte)(peerStaticPubKey))

	// 派生会话密钥
	sendKey := deriveKey(sharedSecret[:], "sovexis-send")
	receiveKey := deriveKey(sharedSecret[:], "sovexis-receive")

	sessionID := generateSessionID()
	session := &NoiseSession{
		SessionID:    sessionID,
		SendKey:      sendKey,
		ReceiveKey:   receiveKey,
		HandshakeHash: sharedSecret[:],
		CreatedAt:    getTimeNow(),
		MessageCount: 0,
		peerPubKey:   make([]byte, 32),
		ephemeralPub: initiatorEphemeralPublic[:],
		PeerAddress:  peerAddress,
		isP2P:        true,
	}

	copy(session.peerPubKey, peerStaticPubKey)

	sm.mu.Lock()
	if sm.peerSessions == nil {
		sm.peerSessions = make(map[string]*NoiseSession)
	}
	peerDid := fmt.Sprintf("%x", peerStaticPubKey[:8])
	sm.peerSessions[peerDid] = session
	sm.mu.Unlock()

	return session, nil
}

// AcceptPeerHandshake 作为 Responder 接受其他 Node 的 P2P 握手请求。
// conn: 已建立的 TCP 连接
func (sm *SessionManager) AcceptPeerHandshake(conn net.Conn) (*NoiseSession, error) {
	// NP-01a: keep conn alive for P2P message sending (caller must Close when done)

	// 读取 peer 发送的 ephemeral public key (32 bytes) + static public key (32 bytes)
	buf := make([]byte, 64)
	if _, err := conn.Read(buf); err != nil {
		return nil, fmt.Errorf("读取握手数据失败: %w", err)
	}

	initiatorEphemeralPub := buf[:32]
	initiatorStaticPub := buf[32:64]

	// 生成 Responder 临时密钥
	var responderEphemeralPrivate [32]byte
	var responderEphemeralPublic [32]byte
	if _, err := rand.Read(responderEphemeralPrivate[:]); err != nil {
		return nil, fmt.Errorf("生成临时密钥失败: %w", err)
	}
	curve25519.ScalarBaseMult(&responderEphemeralPrivate, &responderEphemeralPublic)

	// ECDH: Responder ephemeral × Initiator ephemeral
	var sharedSecret1 [32]byte
	curve25519.ScalarMult(&sharedSecret1, &responderEphemeralPrivate, (*[32]byte)(initiatorEphemeralPub))

	// 组合 shared secret
	sharedSecret := make([]byte, 64)
	copy(sharedSecret[:32], sharedSecret1[:])
	copy(sharedSecret[32:], responderEphemeralPublic[:])

	// 派生会话密钥
	sendKey := deriveKey(sharedSecret, "sovexis-send")
	receiveKey := deriveKey(sharedSecret, "sovexis-receive")

	// 发送 Responder ephemeral public key (32 bytes)
	if _, err := conn.Write(responderEphemeralPublic[:]); err != nil {
		return nil, fmt.Errorf("发送握手响应失败: %w", err)
	}

	peerAddr := conn.RemoteAddr().String()

	sessionID := generateSessionID()
	session := &NoiseSession{
		SessionID:    sessionID,
		SendKey:      sendKey,
		ReceiveKey:   receiveKey,
		HandshakeHash: sharedSecret,
		CreatedAt:    getTimeNow(),
		MessageCount: 0,
		peerPubKey:   make([]byte, 32),
		ephemeralPub: initiatorEphemeralPub,
		PeerAddress:  peerAddr,
		PeerConn:     conn,   // NP-01a: store conn for P2P writes
		isP2P:        true,
	}

	copy(session.peerPubKey, initiatorStaticPub)

	sm.mu.Lock()
	if sm.peerSessions == nil {
		sm.peerSessions = make(map[string]*NoiseSession)
	}
	peerDid := fmt.Sprintf("%x", initiatorStaticPub[:8])
	sm.peerSessions[peerDid] = session
	sm.mu.Unlock()

	return session, nil
}

// GetPeerSession 按 peer DID 查找 P2P 会话
func (sm *SessionManager) GetPeerSession(peerDid string) (*NoiseSession, error) {
	sm.mu.RLock()
	defer sm.mu.RUnlock()

	if sm.peerSessions == nil {
		return nil, ErrSessionNotFound
	}
	session, ok := sm.peerSessions[peerDid]
	if !ok {
		return nil, ErrSessionNotFound
	}
	return session, nil
}

// GetAllPeerSessions 返回所有 P2P 会话
func (sm *SessionManager) GetAllPeerSessions() map[string]*NoiseSession {
	sm.mu.RLock()
	defer sm.mu.RUnlock()

	result := make(map[string]*NoiseSession)
	for k, v := range sm.peerSessions {
		result[k] = v
	}
	return result
}

// P2P 消息收发 ──

// 消息格式: [2 bytes type length] [type] [4 bytes payload length] [payload]
const (
	MsgTypePeer    = "peer"
	MsgTypeSteward = "steward"
)

// SendP2PMessage 通过 P2P 通道发送加密消息
// 返回加密帧和错误。调用方通过 session.PeerConn 发送帧数据。
func (sm *SessionManager) SendP2PMessage(session *NoiseSession, msgType string, payload []byte) ([]byte, error) {
	// 构建消息
	typeLen := uint16(len(msgType))
	payloadLen := uint32(len(payload))

	totalLen := 2 + int(typeLen) + 4 + int(payloadLen)
	msg := make([]byte, totalLen)
	offset := 0

	binary.BigEndian.PutUint16(msg[offset:], typeLen)
	offset += 2
	copy(msg[offset:], msgType)
	offset += int(typeLen)
	binary.BigEndian.PutUint32(msg[offset:], payloadLen)
	offset += 4
	copy(msg[offset:], payload)

	// 加密消息
	ciphertext, err := sm.Encrypt(session.SessionID, msg)
	if err != nil {
		return nil, fmt.Errorf("encrypt P2P message failed: %w", err)
	}

	// 写入帧: [4 bytes ciphertext length] [ciphertext]
	// NP-01a: 返回帧数据，调用方通过 session.PeerConn.Write(frame) 负责实际网络写入
	frameLen := uint32(len(ciphertext))
	frame := make([]byte, 4+len(ciphertext))
	binary.BigEndian.PutUint32(frame[:4], frameLen)
	copy(frame[4:], ciphertext)
	return frame, nil
}

// ReceiveP2PMessage 从 P2P 通道接收加密消息并解密
func (sm *SessionManager) ReceiveP2PMessage(session *NoiseSession, encryptedFrame []byte) (msgType string, payload []byte, err error) {
	if len(encryptedFrame) < 4 {
		return "", nil, fmt.Errorf("帧太短")
	}

	// 解密 frame payload（跳过 4 字节长度头）
	ciphertext := encryptedFrame[4:]
	plaintext, err := sm.Decrypt(session.SessionID, ciphertext)
	if err != nil {
		return "", nil, fmt.Errorf("解密 P2P 消息失败: %w", err)
	}

	// 解析消息
	if len(plaintext) < 2 {
		return "", nil, fmt.Errorf("消息太短")
	}
	offset := 0
	typeLen := binary.BigEndian.Uint16(plaintext[offset:])
	offset += 2
	if offset+int(typeLen) > len(plaintext) {
		return "", nil, fmt.Errorf("消息格式错误")
	}
	msgType = string(plaintext[offset : offset+int(typeLen)])
	offset += int(typeLen)

	if offset+4 > len(plaintext) {
		return "", nil, fmt.Errorf("消息格式错误")
	}
	payloadLen := binary.BigEndian.Uint32(plaintext[offset:])
	offset += 4
	if offset+int(payloadLen) > len(plaintext) {
		return "", nil, fmt.Errorf("消息格式错误")
	}
	payload = make([]byte, payloadLen)
	copy(payload, plaintext[offset:offset+int(payloadLen)])

	return msgType, payload, nil
}

// EncryptP2PFrame 加密 P2P 消息帧（用于通过 HTTP 传输）
// 返回完整的加密帧: [4 bytes len] [ciphertext]
func (sm *SessionManager) EncryptP2PFrame(session *NoiseSession, msgType string, payload []byte) ([]byte, error) {
	// 构建消息
	typeLen := uint16(len(msgType))
	payloadLen := uint32(len(payload))

	totalLen := 2 + int(typeLen) + 4 + int(payloadLen)
	msg := make([]byte, totalLen)
	offset := 0

	binary.BigEndian.PutUint16(msg[offset:], typeLen)
	offset += 2
	copy(msg[offset:], msgType)
	offset += int(typeLen)
	binary.BigEndian.PutUint32(msg[offset:], payloadLen)
	offset += 4
	copy(msg[offset:], payload)

	// 加密消息
	ciphertext, err := sm.Encrypt(session.SessionID, msg)
	if err != nil {
		return nil, fmt.Errorf("加密 P2P 消息失败: %w", err)
	}

	frameLen := uint32(len(ciphertext))
	frame := make([]byte, 4+len(ciphertext))
	binary.BigEndian.PutUint32(frame[:4], frameLen)
	copy(frame[4:], ciphertext)

	return frame, nil
}

// DecryptP2PFrame 解密 P2P 消息帧
func (sm *SessionManager) DecryptP2PFrame(session *NoiseSession, frame []byte) (msgType string, payload []byte, err error) {
	return sm.ReceiveP2PMessage(session, frame)
}

// RotatePeerSession 轮换 P2P 会话
func (sm *SessionManager) RotatePeerSession(peerDid string) (*NoiseSession, error) {
	sm.mu.Lock()
	oldSession, ok := sm.peerSessions[peerDid]
	if !ok {
		sm.mu.Unlock()
		return nil, ErrSessionNotFound
	}
	peerPubKey := make([]byte, 32)
	copy(peerPubKey, oldSession.peerPubKey)
	peerAddr := oldSession.PeerAddress
	delete(sm.peerSessions, peerDid)
	sm.mu.Unlock()

	oldSession.clearKeys()

	newSession, err := sm.InitiateHandshake(peerPubKey, peerAddr)
	if err != nil {
		return nil, err
	}

	sm.mu.Lock()
	sm.peerSessions[peerDid] = newSession
	sm.mu.Unlock()

	return newSession, nil
}

// RemovePeerSession 移除 P2P 会话
func (sm *SessionManager) RemovePeerSession(peerDid string) error {
	sm.mu.Lock()
	defer sm.mu.Unlock()

	if sm.peerSessions == nil {
		return nil
	}
	session, ok := sm.peerSessions[peerDid]
	if ok {
		session.clearKeys()
		delete(sm.peerSessions, peerDid)
	}
	return nil
}

// ClosePeerSessions 关闭所有 P2P 会话
func (sm *SessionManager) ClosePeerSessions() {
	sm.mu.Lock()
	defer sm.mu.Unlock()

	for _, session := range sm.peerSessions {
		session.clearKeys()
	}
	sm.peerSessions = make(map[string]*NoiseSession)
}

// NewP2PSession 创建 P2P 会话（供 handler 使用）
func NewP2PSession(sessionID string, sendKey, receiveKey, handshakeHash []byte, peerDid, peerAddress string) *NoiseSession {
	return &NoiseSession{
		SessionID:     sessionID,
		SendKey:       sendKey,
		ReceiveKey:    receiveKey,
		HandshakeHash: handshakeHash,
		CreatedAt:     getTimeNow(),
		MessageCount:  0,
		peerPubKey:    []byte(peerDid),
		PeerAddress:   peerAddress,
		isP2P:         true,
	}
}

// StorePeerSession 存储 P2P 会话到管理器（供 handler 使用）
func (sm *SessionManager) StorePeerSession(peerDid string, session *NoiseSession) {
	sm.mu.Lock()
	defer sm.mu.Unlock()
	if sm.peerSessions == nil {
		sm.peerSessions = make(map[string]*NoiseSession)
	}
	sm.peerSessions[peerDid] = session
}

// ── 内部 ──

var timeNowFunc func() time.Time

func getTimeNow() time.Time {
	if timeNowFunc != nil {
		return timeNowFunc()
	}
	return time.Now()
}

// sessionMu provides access to the SessionManager's mutex for P2P session operations
func (sm *SessionManager) lockPeerSessions() {
	sm.mu.Lock()
}

func (sm *SessionManager) unlockPeerSessions() {
	sm.mu.Unlock()
}

func (sm *SessionManager) rlockPeerSessions() {
	sm.mu.RLock()
}

func (sm *SessionManager) runlockPeerSessions() {
	sm.mu.RUnlock()
}

// ensure imports are used
var _ = sync.RWMutex{}
