// Package noise 实现了 Noise IK 握手协议
//
// 设计原则:
// - Node 作为 Responder，始终被动接受握手
// - 会话密钥从不离开安全存储
// - 每 1000 条消息或 1 小时自动轮换
// - 使用 ECDH (Curve25519) 进行密钥交换
package noise

import (
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sync"
	"time"

	"golang.org/x/crypto/curve25519"
	"golang.org/x/crypto/chacha20poly1305"
)

const (
	// 会话轮换阈值
	SessionRotationMessages = 1000
	SessionRotationHours   = 1

	// 会话密钥文件名
	StaticKeyFile = "noise_static.key"
)

// 错误定义
var (
	ErrSessionNotFound    = errors.New("session not found")
	ErrSessionExpired     = errors.New("session expired")
	ErrSessionNeedsRotation = errors.New("session needs rotation")
	ErrInvalidPublicKey   = errors.New("invalid public key")
	ErrHandshakeFailed    = errors.New("handshake failed")
)

// SessionManager Noise IK 会话管理器
type SessionManager struct {
	mu           sync.RWMutex
	sessions     map[string]*NoiseSession  // App 会话 (sessionID → session)
	peerSessions map[string]*NoiseSession  // P2P 会话 (peerDid → session)
	staticKey    [32]byte                  // Ed25519 静态私钥
	keysDir      string
}

// NewSessionManager 创建会话管理器
func NewSessionManager(dataDir string) (*SessionManager, error) {
	keysDir := filepath.Join(dataDir, "noise")
	if err := os.MkdirAll(keysDir, 0700); err != nil {
		return nil, fmt.Errorf("创建 keys 目录失败: %w", err)
	}

	sm := &SessionManager{
		sessions: make(map[string]*NoiseSession),
		keysDir:  keysDir,
	}

	if err := sm.loadOrGenerateStaticKey(); err != nil {
		return nil, err
	}

	return sm, nil
}

// loadOrGenerateStaticKey 加载或生成静态密钥对
func (sm *SessionManager) loadOrGenerateStaticKey() error {
	keyFile := filepath.Join(sm.keysDir, StaticKeyFile)

	if data, err := os.ReadFile(keyFile); err == nil && len(data) == 32 {
		copy(sm.staticKey[:], data)
		return nil
	}

	_, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		return fmt.Errorf("生成 Ed25519 密钥失败: %w", err)
	}

	if err := os.WriteFile(keyFile, priv, 0600); err != nil {
		return fmt.Errorf("保存静态密钥失败: %w", err)
	}

	copy(sm.staticKey[:], priv)
	return nil
}

// GetStaticPublicKey 获取节点静态公钥
func (sm *SessionManager) GetStaticPublicKey() []byte {
	return ed25519.PrivateKey(sm.staticKey[:]).Public().(ed25519.PublicKey)
}

// GetStaticPrivateKey 获取节点静态 Ed25519 私钥（用于 C-08 SelfSign 等签名场景）
func (sm *SessionManager) GetStaticPrivateKey() []byte {
	key := make([]byte, 32)
	copy(key, sm.staticKey[:])
	return key
}

// AcceptHandshake 作为 Responder 接受 Noise IK 握手
//
// IK 模式简化实现:
// 1. 接收 Initiator 的临时公钥 (ephemeral public key)
// 2. 生成 Responder 临时密钥对
// 3. 计算 ECDH 共享密钥
// 4. 返回 Responder 临时公钥
func (sm *SessionManager) AcceptHandshake(initiatorPubKey []byte) (*NoiseSession, error) {
	if len(initiatorPubKey) != 32 {
		return nil, ErrInvalidPublicKey
	}

	// 生成 Responder 临时密钥
	var responderEphemeralPrivate [32]byte
	var responderEphemeralPublic [32]byte
	if _, err := io.ReadFull(rand.Reader, responderEphemeralPrivate[:]); err != nil {
		return nil, fmt.Errorf("生成临时密钥失败: %w", err)
	}
	curve25519.ScalarBaseMult(&responderEphemeralPrivate, &responderEphemeralPublic)

	// 计算 ECDH 共享密钥
	// IK 模式: ECDH(Responder ephemeral, Initiator static)
	var sharedSecret [32]byte
	curve25519.ScalarMult(&sharedSecret, &responderEphemeralPrivate, (*[32]byte)(initiatorPubKey))

	// 派生会话密钥
	sendKey := deriveKey(sharedSecret[:], "sovexis-send")
	receiveKey := deriveKey(sharedSecret[:], "sovexis-receive")

	// 创建会话
	sessionID := generateSessionID()
	session := &NoiseSession{
		SessionID:     sessionID,
		SendKey:       sendKey,
		ReceiveKey:    receiveKey,
		HandshakeHash: sharedSecret[:],
		CreatedAt:     time.Now(),
		MessageCount:  0,
		peerPubKey:    make([]byte, 32),
		ephemeralPub: responderEphemeralPublic[:],
	}

	copy(session.peerPubKey, initiatorPubKey)

	sm.mu.Lock()
	sm.sessions[sessionID] = session
	sm.mu.Unlock()

	return session, nil
}

// DeriveKey 派生密钥（导出供外部使用）
func DeriveKey(secret []byte, info string) []byte {
	h := sha256.New()
	h.Write(secret)
	h.Write([]byte(info))
	return h.Sum(nil)
}

// deriveKey 内部别名
func deriveKey(secret []byte, info string) []byte {
	return DeriveKey(secret, info)
}

// Decrypt 解密数据
func (sm *SessionManager) Decrypt(sessionID string, ciphertext []byte) ([]byte, error) {
	sm.mu.RLock()
	session, ok := sm.sessions[sessionID]
	sm.mu.RUnlock()

	if !ok {
		return nil, ErrSessionNotFound
	}

	if session.isExpired() {
		return nil, ErrSessionExpired
	}

	if session.needsRotation() {
		return nil, ErrSessionNeedsRotation
	}

	if len(ciphertext) < 24+16 {
		return nil, errors.New("ciphertext too short")
	}

	aead, err := chacha20poly1305.NewX(session.ReceiveKey)
	if err != nil {
		return nil, fmt.Errorf("创建 AEAD 失败: %w", err)
	}

	nonce := ciphertext[:24]
	ct := ciphertext[24 : len(ciphertext)-16]
	tag := ciphertext[len(ciphertext)-16:]

	plaintext, err := aead.Open(nil, nonce, append(ct, tag...), nil)
	if err != nil {
		return nil, fmt.Errorf("解密失败: %w", err)
	}

	session.incrementMessageCount()
	return plaintext, nil
}

// Encrypt 加密数据
func (sm *SessionManager) Encrypt(sessionID string, plaintext []byte) ([]byte, error) {
	sm.mu.RLock()
	session, ok := sm.sessions[sessionID]
	sm.mu.RUnlock()

	if !ok {
		return nil, ErrSessionNotFound
	}

	if session.isExpired() {
		return nil, ErrSessionExpired
	}

	if session.needsRotation() {
		return nil, ErrSessionNeedsRotation
	}

	aead, err := chacha20poly1305.NewX(session.SendKey)
	if err != nil {
		return nil, fmt.Errorf("创建 AEAD 失败: %w", err)
	}

	var nonce [24]byte
	if _, err := io.ReadFull(rand.Reader, nonce[:]); err != nil {
		return nil, fmt.Errorf("生成 nonce 失败: %w", err)
	}

	ciphertext := aead.Seal(nil, nonce[:], plaintext, nil)

	result := make([]byte, 24+len(ciphertext))
	copy(result[:24], nonce[:])
	copy(result[24:], ciphertext)

	session.incrementMessageCount()
	return result, nil
}

// RotateSession 轮换会话
func (sm *SessionManager) RotateSession(sessionID string) (*NoiseSession, error) {
	sm.mu.Lock()
	oldSession, ok := sm.sessions[sessionID]
	if !ok {
		sm.mu.Unlock()
		return nil, ErrSessionNotFound
	}
	peerPubKey := make([]byte, 32)
	copy(peerPubKey, oldSession.peerPubKey)
	delete(sm.sessions, sessionID)
	sm.mu.Unlock()

	oldSession.clearKeys()

	newSession, err := sm.AcceptHandshake(peerPubKey)
	if err != nil {
		return nil, err
	}

	return newSession, nil
}

// RemoveSession 移除会话
func (sm *SessionManager) RemoveSession(sessionID string) error {
	sm.mu.Lock()
	defer sm.mu.Unlock()

	session, ok := sm.sessions[sessionID]
	if ok {
		session.clearKeys()
		delete(sm.sessions, sessionID)
	}
	return nil
}

// GetSession 获取会话
func (sm *SessionManager) GetSession(sessionID string) (*NoiseSession, error) {
	sm.mu.RLock()
	defer sm.mu.RUnlock()

	session, ok := sm.sessions[sessionID]
	if !ok {
		return nil, ErrSessionNotFound
	}
	return session, nil
}

// Close 关闭会话管理器
func (sm *SessionManager) Close() error {
	sm.mu.Lock()
	defer sm.mu.Unlock()

	for _, session := range sm.sessions {
		session.clearKeys()
	}
	sm.sessions = make(map[string]*NoiseSession)
	return nil
}

// GetEphemeralPublicKey 获取响应握手需要的临时公钥
func (sm *SessionManager) GetEphemeralPublicKey() ([]byte, error) {
	var ephemeralPrivate [32]byte
	var ephemeralPublic [32]byte
	if _, err := io.ReadFull(rand.Reader, ephemeralPrivate[:]); err != nil {
		return nil, err
	}
	curve25519.ScalarBaseMult(&ephemeralPrivate, &ephemeralPublic)
	return ephemeralPublic[:], nil
}

func generateSessionID() string {
	var b [16]byte
	binary.BigEndian.PutUint64(b[:8], uint64(time.Now().UnixNano()))
	rand.Read(b[8:])
	return fmt.Sprintf("%x", b)
}
