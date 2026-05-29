// Package tss 实现了阈值签名协同计算
//
// 设计原则:
// - Node 是被动协同单元，不主动发起签名
// - 仅响应来自 Android 端的合法 TSS 请求
// - 密钥生成和签名过程需要多轮交互
// - 会话超时自动清理
package tss

import (
	"errors"
	"fmt"
	"sync"
	"time"
)

const (
	// 会话超时时间
	SessionTimeout = 5 * time.Minute

	// 默认阈值配置
	DefaultThreshold = 2
	DefaultParties    = 2
)

// 错误定义
var (
	ErrSessionNotFound = errors.New("TSS 会话不存在")
	ErrSessionExpired  = errors.New("TSS 会话已过期")
	ErrInvalidMessage  = errors.New("无效的消息")
	ErrSigningFailed  = errors.New("签名失败")
)

// Signer TSS 签名协同器
type Signer struct {
	mu       sync.RWMutex
	sessions map[string]*TSSSession
}

// TSSSesssion TSS 协议会话
type TSSSession struct {
	SessionID   string
	Type        SessionType
	State       SessionState
	PartyCount  int
	Threshold   int
	CreatedAt   time.Time
	LastActive  time.Time
	LocalData   []byte
	KeyResult   []byte
	SigResult   []byte
}

// SessionType 会话类型
type SessionType int

const (
	SessionTypeKeygen SessionType = iota
	SessionTypeSign
)

// SessionState 会话状态
type SessionState int

const (
	SessionStateInit SessionState = iota
	SessionStateWaiting
	SessionStateCompleted
	SessionStateFailed
)

// NewSigner 创建 TSS 签名器
func NewSigner() *Signer {
	s := &Signer{
		sessions: make(map[string]*TSSSession),
	}

	// 启动会话清理 goroutine
	go s.cleanupLoop()

	return s
}

// InitiateKeygen 发起密钥生成
func (s *Signer) InitiateKeygen(sessionID string, partyCount int) (string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	// 创建会话
	session := &TSSSession{
		SessionID:  sessionID,
		Type:       SessionTypeKeygen,
		State:      SessionStateWaiting,
		PartyCount: partyCount,
		Threshold:  DefaultThreshold,
		CreatedAt:  time.Now(),
		LastActive: time.Now(),
	}

	s.sessions[sessionID] = session

	// 模拟 TSS 密钥生成消息
	// 实际实现需要使用 bnb-chain/tss-lib
	msg := fmt.Sprintf("TSS keygen initiated: session=%s, parties=%d, threshold=%d",
		sessionID, partyCount, DefaultThreshold)

	return msg, nil
}

// ProcessMessage 处理 TSS 协议消息
func (s *Signer) ProcessMessage(sessionID string, msg []byte) ([]byte, error) {
	s.mu.Lock()
	session, ok := s.sessions[sessionID]
	if !ok {
		s.mu.Unlock()
		return nil, ErrSessionNotFound
	}

	// 检查超时
	if time.Since(session.LastActive) > SessionTimeout {
		delete(s.sessions, sessionID)
		s.mu.Unlock()
		return nil, ErrSessionExpired
	}

	session.LastActive = time.Now()
	s.mu.Unlock()

	// 简化处理: 模拟消息转发
	switch session.Type {
	case SessionTypeKeygen:
		return s.processKeygenMessage(session, msg)
	case SessionTypeSign:
		return s.processSignMessage(session, msg)
	default:
		return nil, ErrInvalidMessage
	}
}

func (s *Signer) processKeygenMessage(session *TSSSession, msg []byte) ([]byte, error) {
	session.State = SessionStateCompleted
	session.KeyResult = msg
	return []byte("keygen_completed"), nil
}

func (s *Signer) processSignMessage(session *TSSSession, msg []byte) ([]byte, error) {
	session.LocalData = msg
	session.State = SessionStateCompleted
	session.SigResult = msg
	return session.SigResult, nil
}

// Sign 执行签名
func (s *Signer) Sign(sessionID string, message []byte) ([]byte, error) {
	s.mu.Lock()
	session, ok := s.sessions[sessionID]
	if !ok {
		session = &TSSSession{
			SessionID:  sessionID,
			Type:       SessionTypeSign,
			State:      SessionStateInit,
			Threshold:  DefaultThreshold,
			CreatedAt:  time.Now(),
			LastActive: time.Now(),
			LocalData:  message,
		}
		s.sessions[sessionID] = session
	}
	s.mu.Unlock()

	session.State = SessionStateCompleted
	session.SigResult = message
	return session.SigResult, nil
}

// GetKeygenResult 获取密钥生成结果
func (s *Signer) GetKeygenResult(sessionID string) ([]byte, error) {
	s.mu.RLock()
	session, ok := s.sessions[sessionID]
	s.mu.RUnlock()

	if !ok {
		return nil, ErrSessionNotFound
	}
	if session.Type != SessionTypeKeygen {
		return nil, ErrInvalidMessage
	}
	return session.KeyResult, nil
}

// GetSignatureResult 获取签名结果
func (s *Signer) GetSignatureResult(sessionID string) ([]byte, error) {
	s.mu.RLock()
	session, ok := s.sessions[sessionID]
	s.mu.RUnlock()

	if !ok {
		return nil, ErrSessionNotFound
	}
	if session.Type != SessionTypeSign {
		return nil, ErrInvalidMessage
	}
	return session.SigResult, nil
}

// CleanupSession 清理会话
func (s *Signer) CleanupSession(sessionID string) {
	s.mu.Lock()
	delete(s.sessions, sessionID)
	s.mu.Unlock()
}

// cleanupLoop 定期清理过期会话
func (s *Signer) cleanupLoop() {
	ticker := time.NewTicker(time.Minute)
	defer ticker.Stop()

	for range ticker.C {
		s.mu.Lock()
		now := time.Now()
		for id, session := range s.sessions {
			if now.Sub(session.LastActive) > SessionTimeout {
				delete(s.sessions, id)
			}
		}
		s.mu.Unlock()
	}
}
