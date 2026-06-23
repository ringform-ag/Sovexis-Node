// Package sync 实现安卓端保险箱与凭证数据同步至自有Node节点的存储层。
//
// 核心原则: 端到端加密。Node 端只存密文，物理管理者无法解密。
// 解密密钥只存在于安卓端。
//
// Phase 1（创始版）: 手动同步 + 状态指示器 + 一致性校验
//
// 存储结构:
//
//	~/.sovexis-node/sync/
//	├── vault/             # 保险箱笔记密文
//	│   ├── {itemId}.enc
//	│   └── manifest.json   # 文件清单 + SHA-256 哈希
//	├── credentials/        # 已签发凭证
//	│   ├── {credentialId}.json
//	│   └── manifest.json
//	└── sync_state.json     # 全局同步状态
package sync

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sync"
	"time"
)

// ── Types ──

// SyncItemType 区分同步数据类型
type SyncItemType string

const (
	TypeVault      SyncItemType = "vault"
	TypeCredential SyncItemType = "credentials"
)

// SyncStatus 单条记录的同步状态
type SyncStatus string

const (
	StatusSynced     SyncStatus = "SYNCED"
	StatusPending    SyncStatus = "PENDING_SYNC"
	StatusConflict   SyncStatus = "CONFLICT"
)

// VaultItem 保险箱笔记条目
type VaultItem struct {
	ID            string     `json:"id"`
	TitleCipher   string     `json:"titleCipher"`   // 标题密文 (Base64)
	ContentCipher string     `json:"contentCipher"` // 内容密文 (Base64)
	IV            string     `json:"iv"`            // AES-GCM IV (Base64)
	CreatedAt     int64      `json:"createdAt"`     // Unix 时间戳
	ModifiedAt    int64      `json:"modifiedAt"`
	SyncedAt      int64      `json:"syncedAt"`
	Status        SyncStatus `json:"status"`
	SHA256        string     `json:"sha256"`
}

// CredentialItem 已签发凭证条目
type CredentialItem struct {
	ID         string     `json:"id"`
	Type       string     `json:"type"`       // 凭证类型
	Content    string     `json:"content"`     // 凭证 JSON（含签名）
	IssuedAt   int64      `json:"issuedAt"`   // Unix 时间戳
	SyncedAt   int64      `json:"syncedAt"`
	Status     SyncStatus `json:"status"`
	SHA256     string     `json:"sha256"`
}

// Manifest 同步清单
type Manifest struct {
	Items      []ManifestEntry `json:"items"`
	UpdatedAt  int64           `json:"updatedAt"`
}

// ManifestEntry 清单条目
type ManifestEntry struct {
	ID     string `json:"id"`
	SHA256 string `json:"sha256"`
}

// SyncState 全局同步状态
type SyncState struct {
	LastSyncAt      int64          `json:"lastSyncAt"`      // 上次同步时间
	VaultCount      int            `json:"vaultCount"`      // 保险箱笔记数量
	CredentialCount int            `json:"credentialCount"` // 凭证数量
	ConflictFiles   []string       `json:"conflictFiles"`   // 冲突文件列表
	VaultDigest     string         `json:"vaultDigest"`     // vault/ 目录 SHA-256 摘要（用于一致性检查）
	CredDigest      string         `json:"credDigest"`      // credentials/ 目录 SHA-256 摘要
}

// Store 管理同步数据的存储与检索
type Store struct {
	mu        sync.RWMutex
	baseDir   string
	vaultDir  string
	credDir   string
}

// NewStore 创建同步存储实例
func NewStore(dataDir string) (*Store, error) {
	baseDir := filepath.Join(dataDir, "sync")
	vaultDir := filepath.Join(baseDir, "vault")
	credDir := filepath.Join(baseDir, "credentials")

	for _, d := range []string{vaultDir, credDir} {
		if err := os.MkdirAll(d, 0700); err != nil {
			return nil, fmt.Errorf("create sync dir %s: %w", d, err)
		}
	}

	return &Store{
		baseDir:  baseDir,
		vaultDir: vaultDir,
		credDir:  credDir,
	}, nil
}

// ── Vault (保险箱笔记) ──

// ReceiveVaultItem 接收一条保险箱笔记（密文存储）
func (s *Store) ReceiveVaultItem(item VaultItem) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	// 计算 SHA-256
	hash := sha256.Sum256([]byte(item.TitleCipher + item.ContentCipher + item.IV))
	item.SHA256 = hex.EncodeToString(hash[:])
	item.SyncedAt = time.Now().Unix()
	item.Status = StatusSynced

	// 写入文件
	filePath := filepath.Join(s.vaultDir, item.ID+".enc")
	data, err := json.Marshal(item)
	if err != nil {
		return fmt.Errorf("marshal vault item: %w", err)
	}
	if err := os.WriteFile(filePath, data, 0600); err != nil {
		return fmt.Errorf("write vault item: %w", err)
	}

	// 更新 manifest
	return s.updateManifest(TypeVault, ManifestEntry{
		ID: item.ID, SHA256: item.SHA256,
	})
}

// ListVaultItems 列出所有已同步的保险箱笔记
func (s *Store) ListVaultItems() ([]VaultItem, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()

	entries, err := os.ReadDir(s.vaultDir)
	if err != nil {
		if os.IsNotExist(err) { return nil, nil }
		return nil, err
	}

	var items []VaultItem
	for _, e := range entries {
		if e.IsDir() || filepath.Ext(e.Name()) != ".enc" {
			continue
		}
		data, err := os.ReadFile(filepath.Join(s.vaultDir, e.Name()))
		if err != nil { continue }

		var item VaultItem
		if err := json.Unmarshal(data, &item); err != nil { continue }
		items = append(items, item)
	}
	return items, nil
}

// GetVaultItem 获取单条保险箱笔记
func (s *Store) GetVaultItem(id string) (*VaultItem, error) {
	filePath := filepath.Join(s.vaultDir, id+".enc")
	data, err := os.ReadFile(filePath)
	if err != nil {
		if os.IsNotExist(err) { return nil, fmt.Errorf("vault item not found: %s", id) }
		return nil, err
	}
	var item VaultItem
	if err := json.Unmarshal(data, &item); err != nil {
		return nil, err
	}
	return &item, nil
}

// DeleteVaultItem 删除单条保险箱笔记
func (s *Store) DeleteVaultItem(id string) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	filePath := filepath.Join(s.vaultDir, id+".enc")
	if err := os.Remove(filePath); err != nil {
		if os.IsNotExist(err) { return fmt.Errorf("vault item not found: %s", id) }
		return err
	}
	return s.removeFromManifest(TypeVault, id)
}

// ── Credentials (已签发凭证) ──

// ReceiveCredential 接收一条凭证
func (s *Store) ReceiveCredential(item CredentialItem) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	hash := sha256.Sum256([]byte(item.Content + item.Type))
	item.SHA256 = hex.EncodeToString(hash[:])
	item.SyncedAt = time.Now().Unix()
	item.Status = StatusSynced

	filePath := filepath.Join(s.credDir, item.ID+".json")
	data, err := json.Marshal(item)
	if err != nil {
		return fmt.Errorf("marshal credential: %w", err)
	}
	if err := os.WriteFile(filePath, data, 0600); err != nil {
		return fmt.Errorf("write credential: %w", err)
	}

	return s.updateManifest(TypeCredential, ManifestEntry{
		ID: item.ID, SHA256: item.SHA256,
	})
}

// ListCredentials 列出所有已同步的凭证
func (s *Store) ListCredentials() ([]CredentialItem, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()

	entries, err := os.ReadDir(s.credDir)
	if err != nil {
		if os.IsNotExist(err) { return nil, nil }
		return nil, err
	}

	var items []CredentialItem
	for _, e := range entries {
		if e.IsDir() || filepath.Ext(e.Name()) != ".json" {
			continue
		}
		data, err := os.ReadFile(filepath.Join(s.credDir, e.Name()))
		if err != nil { continue }

		var item CredentialItem
		if err := json.Unmarshal(data, &item); err != nil { continue }
		items = append(items, item)
	}
	return items, nil
}

// GetCredential 获取单条凭证
func (s *Store) GetCredential(id string) (*CredentialItem, error) {
	filePath := filepath.Join(s.credDir, id+".json")
	data, err := os.ReadFile(filePath)
	if err != nil {
		if os.IsNotExist(err) { return nil, fmt.Errorf("credential not found: %s", id) }
		return nil, err
	}
	var item CredentialItem
	if err := json.Unmarshal(data, &item); err != nil {
		return nil, err
	}
	return &item, nil
}

// DeleteCredential 删除单条凭证
func (s *Store) DeleteCredential(id string) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	filePath := filepath.Join(s.credDir, id+".json")
	if err := os.Remove(filePath); err != nil {
		if os.IsNotExist(err) { return fmt.Errorf("credential not found: %s", id) }
		return err
	}
	return s.removeFromManifest(TypeCredential, id)
}

// ── Manifest ──

func (s *Store) manifestPath(itemType SyncItemType) string {
	return filepath.Join(s.baseDir, string(itemType), "manifest.json")
}

func (s *Store) loadManifest(itemType SyncItemType) (*Manifest, error) {
	path := s.manifestPath(itemType)
	data, err := os.ReadFile(path)
	if err != nil {
		if os.IsNotExist(err) {
			return &Manifest{Items: []ManifestEntry{}}, nil
		}
		return nil, err
	}
	var m Manifest
	if err := json.Unmarshal(data, &m); err != nil {
		return &Manifest{Items: []ManifestEntry{}}, nil
	}
	return &m, nil
}

func (s *Store) saveManifest(itemType SyncItemType, m *Manifest) error {
	m.UpdatedAt = time.Now().Unix()
	data, err := json.MarshalIndent(m, "", "  ")
	if err != nil { return err }
	return os.WriteFile(s.manifestPath(itemType), data, 0600)
}

func (s *Store) updateManifest(itemType SyncItemType, entry ManifestEntry) error {
	m, err := s.loadManifest(itemType)
	if err != nil { return err }

	found := false
	for i, e := range m.Items {
		if e.ID == entry.ID {
			m.Items[i] = entry
			found = true
			break
		}
	}
	if !found {
		m.Items = append(m.Items, entry)
	}
	return s.saveManifest(itemType, m)
}

func (s *Store) removeFromManifest(itemType SyncItemType, id string) error {
	m, err := s.loadManifest(itemType)
	if err != nil { return err }

	for i, e := range m.Items {
		if e.ID == id {
			m.Items = append(m.Items[:i], m.Items[i+1:]...)
			break
		}
	}
	return s.saveManifest(itemType, m)
}

// GetManifest 返回指定类型的清单（含 SHA-256 哈希，用于一致性检查）
func (s *Store) GetManifest(itemType SyncItemType) (*Manifest, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.loadManifest(itemType)
}

// ── Sync State ──

// GetSyncState 返回当前同步状态
func (s *Store) GetSyncState() (*SyncState, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()

	state, err := s.loadSyncState()
	if err != nil { return nil, err }

	// 更新计数
	vaultItems, _ := s.listVaultItemsUnsafe()
	credItems, _ := s.listCredsUnsafe()
	state.VaultCount = len(vaultItems)
	state.CredentialCount = len(credItems)

	// 计算目录摘要
	state.VaultDigest = s.dirDigest(s.vaultDir)
	state.CredDigest = s.dirDigest(s.credDir)

	return state, nil
}

// UpdateSyncState 更新同步时间戳
func (s *Store) UpdateSyncState(lastSyncAt int64) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	state, err := s.loadSyncState()
	if err != nil { return err }
	if lastSyncAt > 0 { state.LastSyncAt = lastSyncAt }
	return s.saveSyncState(state)
}

func (s *Store) syncStatePath() string {
	return filepath.Join(s.baseDir, "sync_state.json")
}

func (s *Store) loadSyncState() (*SyncState, error) {
	data, err := os.ReadFile(s.syncStatePath())
	if err != nil {
		if os.IsNotExist(err) {
			return &SyncState{}, nil
		}
		return nil, err
	}
	var state SyncState
	if err := json.Unmarshal(data, &state); err != nil {
		return &SyncState{}, nil
	}
	return &state, nil
}

func (s *Store) saveSyncState(state *SyncState) error {
	data, err := json.MarshalIndent(state, "", "  ")
	if err != nil { return err }
	return os.WriteFile(s.syncStatePath(), data, 0600)
}

// ── Internal helpers (caller must hold lock) ──

func (s *Store) listVaultItemsUnsafe() ([]VaultItem, error) {
	entries, err := os.ReadDir(s.vaultDir)
	if err != nil { return nil, nil }
	var items []VaultItem
	for _, e := range entries {
		if e.IsDir() || filepath.Ext(e.Name()) != ".enc" { continue }
		data, err := os.ReadFile(filepath.Join(s.vaultDir, e.Name()))
		if err != nil { continue }
		var item VaultItem
		if err := json.Unmarshal(data, &item); err != nil { continue }
		items = append(items, item)
	}
	return items, nil
}

func (s *Store) listCredsUnsafe() ([]CredentialItem, error) {
	entries, err := os.ReadDir(s.credDir)
	if err != nil { return nil, nil }
	var items []CredentialItem
	for _, e := range entries {
		if e.IsDir() || filepath.Ext(e.Name()) != ".json" { continue }
		data, err := os.ReadFile(filepath.Join(s.credDir, e.Name()))
		if err != nil { continue }
		var item CredentialItem
		if err := json.Unmarshal(data, &item); err != nil { continue }
		items = append(items, item)
	}
	return items, nil
}

// dirDigest 计算目录中所有文件名的组合摘要（用于一致性检查）
func (s *Store) dirDigest(dir string) string {
	entries, err := os.ReadDir(dir)
	if err != nil { return "" }
	h := sha256.New()
	for _, e := range entries {
		if e.IsDir() { continue }
		data, err := os.ReadFile(filepath.Join(dir, e.Name()))
		if err != nil { continue }
		h.Write(data)
	}
	return hex.EncodeToString(h.Sum(nil))
}
