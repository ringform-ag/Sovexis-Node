package steward

import (
	"bytes"
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"

	"golang.org/x/crypto/hkdf"
)

// ══════════════════════════════════════════════
// StewardConfig · 管家配置文件三层结构
// ══════════════════════════════════════════════

// StewardConfig is the three-layer steward configuration.
type StewardConfig struct {
	// Layer 1: 核心原则层 — 不可被任何权限突破
	CorePrinciples CorePrinciples `json:"core_principles"`

	// Layer 2: 身份表达层 — 用户可编辑，管家可建议微调
	Identity IdentityLayer `json:"identity"`

	// Layer 3: 任务驱动的权限跃迁 — 临时令牌列表
	PermissionTokens []PermissionToken `json:"permission_tokens"`

	// Metadata
	Version   int    `json:"version"`
	UpdatedAt int64  `json:"updated_at"`
	DID       string `json:"did"` // 管家 DID
	NodeDID   string `json:"node_did"`
}

// CorePrinciples defines the immutable safety rules (Layer 1).
type CorePrinciples struct {
	PrivacyProtection string `json:"privacy_protection"` // 绝不泄露用户隐私信息和私钥种子
	SecurityVerification string `json:"security_verification"` // 绝不绕过签名验证、nonce 检查、余额验证
	ConfigProtection   string `json:"config_protection"`    // 绝不修改自己的核心原则配置
	MaliciousRejection string `json:"malicious_rejection"`  // 绝不接受恶意节点的任何请求
	LogIntegrity       string `json:"log_integrity"`         // 绝不删除或篡改安全日志记录
	CryptoCore         string `json:"crypto_core"`           // 只审查不修改 PRE、Noise、Path ORAM 核心算法
}

// IdentityLayer defines the steward's personality and identity (Layer 2).
type IdentityLayer struct {
	Name           string `json:"name"`            // 管家名称
	Role           string `json:"role"`            // 管家角色
	Owner          string `json:"owner"`           // 所有者名称
	Relationship   string `json:"relationship"`    // 关系标签（朋友/助手/伙伴）
	EvolutionStage string `json:"evolution_stage"` // 进化阶段

	// 人格叙事 — 用户亲笔写下的"你是谁"故事（系统提示词核心）
	Narrative string `json:"narrative"`

	// 性格参数 (1-10 滑块)
	Personality PersonalityParams `json:"personality"`

	// 语言偏好
	Language LanguagePrefs `json:"language"`

	// 称呼方式
	Addressing AddressingPrefs `json:"addressing"`
}

// PersonalityParams defines the 7 personality sliders.
type PersonalityParams struct {
	ReplyStyle    int `json:"reply_style"`    // 回复风格: 1简洁 ↔ 10详细, 默认 6
	EmotionTemp   int `json:"emotion_temp"`   // 情感温度: 1冷静 ↔ 10温暖, 默认 7
	HumorFreq     int `json:"humor_freq"`     // 幽默频率: 1几乎不 ↔ 10经常, 默认 3
	EmojiUsage    int `json:"emoji_usage"`    // 表情使用: 1禁用 ↔ 10丰富, 默认 5
	Proactivity   int `json:"proactivity"`    // 主动性: 1被动 ↔ 10主动, 默认 6（由距离参数自动控制）
	ThinkDepth    int `json:"think_depth"`    // 思考深度: 1直觉 ↔ 10深思, 默认 7
	Compliance    int `json:"compliance"`     // 迎合度: 1000坚持 ↔ 10000迎合, 默认 5000（管家自动判断）
}

// LanguagePrefs defines language preferences.
type LanguagePrefs struct {
	Primary   string `json:"primary"`   // 主语言
	Secondary string `json:"secondary"` // 次语言
	Special   string `json:"special"`   // 特殊偏好（古文、方言等）
}

// AddressingPrefs defines how the steward addresses the user and itself.
type AddressingPrefs struct {
	UserAddress    string `json:"user_address"`    // 如何称呼用户
	StewardAddress string `json:"steward_address"` // 如何自称
}

// PermissionToken is a temporary permission token (Layer 3).
type PermissionToken struct {
	ID              string   `json:"id"`
	TaskDescription string   `json:"task_description"`
	Permissions     []string `json:"permissions"`
	ValidUntil      int64    `json:"valid_until"`
	PaymentLimit    float64  `json:"payment_limit"`
	DataAccessScope string   `json:"data_access_scope"`
	Status          string   `json:"status"` // active / completed / revoked
}

// DefaultConfig returns a new StewardConfig with safe defaults.
func DefaultConfig() StewardConfig {
	return StewardConfig{
		CorePrinciples: CorePrinciples{
			PrivacyProtection:  "硬编码，不可突破",
			SecurityVerification: "硬编码，不可突破",
			ConfigProtection:   "硬编码，不可突破",
			MaliciousRejection: "硬编码，不可突破",
			LogIntegrity:       "硬编码，不可突破",
			CryptoCore:         "硬编码，不可突破",
		},
		Identity: IdentityLayer{
			Name:           "管家",
			Role:           "伙伴",
			Owner:          "用户",
			Relationship:   "伙伴",
			EvolutionStage: "partner",
			Personality: PersonalityParams{
				ReplyStyle:  6,
				EmotionTemp: 7,
				HumorFreq:   3,
				EmojiUsage:  5,
				Proactivity: 6,
				ThinkDepth:  7,
				Compliance:  5000,
			},
			Language: LanguagePrefs{Primary: "zh", Secondary: "en"},
			Addressing: AddressingPrefs{UserAddress: "主人", StewardAddress: "我"},
		},
		Version:   1,
		UpdatedAt: time.Now().Unix(),
	}
}

// ══════════════════════════════════════════════
// ConfigStore · AES-256-GCM 加密存储 + 版本控制
// ══════════════════════════════════════════════

const (
	configDir        = "steward"
	configFile       = "steward.conf"
	configVersions   = "versions"
	maxVersions      = 10
	hkdfInfo         = "sovexis-steward-config"
	configFileMode   = 0600
)

// ConfigStore handles encrypted persistence of StewardConfig with version history.
type ConfigStore struct {
	mu           sync.RWMutex
	baseDir      string
	encKey       []byte
}

// NewConfigStore creates a ConfigStore. pairingKey is the node's Ed25519 seed.
func NewConfigStore(baseDir string, pairingKey []byte) (*ConfigStore, error) {
	dir := filepath.Join(baseDir, configDir)
	if err := os.MkdirAll(dir, 0700); err != nil {
		return nil, fmt.Errorf("create steward config dir: %w", err)
	}
	if err := os.MkdirAll(filepath.Join(dir, configVersions), 0700); err != nil {
		return nil, fmt.Errorf("create versions dir: %w", err)
	}
	encKey := deriveKey(pairingKey, []byte(hkdfInfo))
	return &ConfigStore{baseDir: dir, encKey: encKey}, nil
}

func deriveKey(master []byte, info []byte) []byte {
	r := hkdf.New(sha256.New, master, nil, info)
	key := make([]byte, 32)
	io.ReadFull(r, key)
	return key
}

// Load reads and decrypts the current config. Returns default if not found.
func (s *ConfigStore) Load() (*StewardConfig, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()

	path := filepath.Join(s.baseDir, configFile)
	data, err := os.ReadFile(path)
	if err != nil {
		cfg := DefaultConfig()
		return &cfg, nil
	}
	return s.decrypt(data)
}

// Save encrypts and writes the config, archiving the previous version.
func (s *ConfigStore) Save(cfg *StewardConfig) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	// Archive current version before overwriting
	currentPath := filepath.Join(s.baseDir, configFile)
	if existing, err := os.ReadFile(currentPath); err == nil {
		versionName := fmt.Sprintf("v%d_%d.conf", cfg.Version, time.Now().Unix())
		versionPath := filepath.Join(s.baseDir, configVersions, versionName)
		os.WriteFile(versionPath, existing, configFileMode)
		s.pruneVersions()
	}

	cfg.UpdatedAt = time.Now().Unix()
	cfg.Version++
	encrypted, err := s.encrypt(cfg)
	if err != nil {
		return fmt.Errorf("encrypt config: %w", err)
	}
	return os.WriteFile(currentPath, encrypted, configFileMode)
}

// GetVersionHistory returns the list of archived config versions.
func (s *ConfigStore) GetVersionHistory() ([]string, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()

	entries, err := os.ReadDir(filepath.Join(s.baseDir, configVersions))
	if err != nil {
		return nil, err
	}
	var versions []string
	for _, e := range entries {
		if !e.IsDir() && strings.HasSuffix(e.Name(), ".conf") {
			versions = append(versions, e.Name())
		}
	}
	sort.Sort(sort.Reverse(sort.StringSlice(versions)))
	return versions, nil
}

// RollbackTo restores a specific version as the current config.
func (s *ConfigStore) RollbackTo(versionName string) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	src := filepath.Join(s.baseDir, configVersions, versionName)
	srcData, err := os.ReadFile(src)
	if err != nil {
		return fmt.Errorf("version not found: %s", versionName)
	}
	// Decrypt to verify, then save as current
	cfg, err := s.decrypt(srcData)
	if err != nil {
		return fmt.Errorf("decrypt version: %w", err)
	}
	cfg.Version++
	cfg.UpdatedAt = time.Now().Unix()
	enc, err := s.encrypt(cfg)
	if err != nil {
		return err
	}
	return os.WriteFile(filepath.Join(s.baseDir, configFile), enc, configFileMode)
}

func (s *ConfigStore) pruneVersions() {
	dir := filepath.Join(s.baseDir, configVersions)
	entries, _ := os.ReadDir(dir)
	if len(entries) <= maxVersions {
		return
	}
	// Sort by name (oldest first) and remove excess
	sort.Slice(entries, func(i, j int) bool { return entries[i].Name() < entries[j].Name() })
	for i := 0; i < len(entries)-maxVersions; i++ {
		os.Remove(filepath.Join(dir, entries[i].Name()))
	}
}

// ── AES-256-GCM helpers ──

func (s *ConfigStore) encrypt(cfg *StewardConfig) ([]byte, error) {
	plain, err := json.Marshal(cfg)
	if err != nil {
		return nil, err
	}
	block, err := aes.NewCipher(s.encKey)
	if err != nil {
		return nil, err
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return nil, err
	}
	nonce := make([]byte, gcm.NonceSize())
	if _, err := io.ReadFull(rand.Reader, nonce); err != nil {
		return nil, err
	}
	return gcm.Seal(nonce, nonce, plain, nil), nil
}

func (s *ConfigStore) decrypt(data []byte) (*StewardConfig, error) {
	block, err := aes.NewCipher(s.encKey)
	if err != nil {
		return nil, err
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return nil, err
	}
	ns := gcm.NonceSize()
	if len(data) < ns {
		return nil, fmt.Errorf("ciphertext too short")
	}
	plain, err := gcm.Open(nil, data[:ns], data[ns:], nil)
	if err != nil {
		return nil, fmt.Errorf("decrypt failed: %w", err)
	}
	var cfg StewardConfig
	if err := json.Unmarshal(plain, &cfg); err != nil {
		return nil, err
	}
	return &cfg, nil
}

// ── Convenience: checksum for integrity verification ──

// Checksum returns SHA-256 of the serialized config.
func (cfg *StewardConfig) Checksum() ([]byte, error) {
	data, err := json.Marshal(cfg)
	if err != nil {
		return nil, err
	}
	h := sha256.Sum256(data)
	return h[:], nil
}

// Verify checks that the config has not been tampered with.
func (cfg *StewardConfig) Verify(expectedChecksum []byte) bool {
	actual, err := cfg.Checksum()
	if err != nil {
		return false
	}
	return bytes.Equal(actual, expectedChecksum)
}
