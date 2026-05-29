package noise

import (
	"crypto/subtle"
	"sync"
	"time"
)

// NoiseSession Noise 加密会话
type NoiseSession struct {
	SessionID     string    // 会话唯一标识
	SendKey       []byte    // 发送密钥 (本地加密，远程解密)
	ReceiveKey    []byte    // 接收密钥 (远程加密，本地解密)
	HandshakeHash []byte    // 握手哈希 (用于会话绑定)
	CreatedAt     time.Time // 创建时间
	MessageCount  int64     // 消息计数
	peerPubKey    []byte    // 对端静态公钥
	ephemeralPub  []byte    // 对端临时公钥

	mu sync.RWMutex // 保护密钥
}

// isExpired 检查会话是否过期
func (s *NoiseSession) isExpired() bool {
	return time.Since(s.CreatedAt) >= time.Hour*SessionRotationHours
}

// needsRotation 检查会话是否需要轮换
func (s *NoiseSession) needsRotation() bool {
	return s.MessageCount >= SessionRotationMessages
}

// incrementMessageCount 原子递增消息计数
func (s *NoiseSession) incrementMessageCount() {
	s.mu.Lock()
	s.MessageCount++
	s.mu.Unlock()
}

// clearKeys 安全擦除密钥材料
func (s *NoiseSession) clearKeys() {
	s.mu.Lock()
	defer s.mu.Unlock()

	for i := range s.SendKey {
		s.SendKey[i] = 0
	}
	for i := range s.ReceiveKey {
		s.ReceiveKey[i] = 0
	}
	for i := range s.HandshakeHash {
		s.HandshakeHash[i] = 0
	}
}

// VerifyPeer 公钥验证 (防中间人)
func (s *NoiseSession) VerifyPeer(expectedPubKey []byte) bool {
	return subtle.ConstantTimeCompare(s.peerPubKey, expectedPubKey) == 1
}

// GetPeerPublicKey 获取对端公钥
func (s *NoiseSession) GetPeerPublicKey() []byte {
	return s.peerPubKey
}
