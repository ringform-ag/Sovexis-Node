package steward

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"os"
	"path/filepath"
	"sync"
	"time"

	"github.com/cockroachdb/pebble"
	"golang.org/x/crypto/hkdf"
)

// ── Constants ──

const (
	stewardDB     = "steward"
	migrationPath = "migration"
	personaKey    = "persona/current"

	migrationTimeout = 30 * time.Minute   // 超时自动回滚
	recoveryTimeout  = 10 * time.Minute
	verificationDays = 7

	hkdfSalt = "sovexis-steward-migration"
)

// ── Manager ──

// Manager handles steward AI lifecycle: migration, recovery, verification.
type Manager struct {
	mu     sync.RWMutex
	db     *pebble.DB
	dataDir string

	persona       *StewardPersona
	migration     *MigrationRecord
	verification  *VerificationState
	secureLogger  Logger
}

// Logger interface for secure audit logging.
type Logger interface {
	Info(module, msg string)
	Warn(module, msg string)
	Error(module, msg string)
}

// NewManager creates a steward manager.
func NewManager(dataDir string, logger Logger) (*Manager, error) {
	dbDir := filepath.Join(dataDir, stewardDB)
	if err := os.MkdirAll(dbDir, 0700); err != nil {
		return nil, fmt.Errorf("create steward dir: %w", err)
	}
	db, err := pebble.Open(dbDir, nil)
	if err != nil {
		return nil, fmt.Errorf("open steward db: %w", err)
	}

	m := &Manager{
		db:           db,
		dataDir:      dataDir,
		secureLogger: logger,
	}

	// Load existing persona
	m.loadPersona()
	// Load any active migration
	m.loadMigration()
	// Load verification state
	m.loadVerification()

	return m, nil
}

// ── Persona Management ──

// GetPersona returns the current steward persona (nil if not loaded).
func (m *Manager) GetPersona() *StewardPersona {
	m.mu.RLock()
	defer m.mu.RUnlock()
	if m.persona == nil {
		return nil
	}
	cp := *m.persona
	return &cp
}

// HasPersona returns true if the steward persona is loaded.
func (m *Manager) HasPersona() bool {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return m.persona != nil
}

// SavePersona stores a persona to Pebble.
func (m *Manager) SavePersona(p *StewardPersona) error {
	m.mu.Lock()
	defer m.mu.Unlock()

	// Compute checksum
	h := sha256.New()
	h.Write(p.Instructions)
	h.Write(p.LoRAWeights)
	h.Write(p.ConversationDigest)
	h.Write(p.SceneRules)
	h.Write(p.BehaviorDigest)
	p.Checksum = h.Sum(nil)

	data, _ := json.Marshal(p)
	if err := m.db.Set([]byte(personaKey), data, pebble.Sync); err != nil {
		return err
	}
	m.persona = p
	return nil
}

// ClearPersona securely removes the persona data.
func (m *Manager) ClearPersona() {
	m.mu.Lock()
	defer m.mu.Unlock()

	m.db.Delete([]byte(personaKey), pebble.Sync)
	if m.persona != nil {
		m.persona = nil
	}
	log.Printf("[Steward] persona data cleared from local storage")
}

func (m *Manager) loadPersona() {
	val, closer, err := m.db.Get([]byte(personaKey))
	if err != nil {
		return
	}
	defer closer.Close()

	var p StewardPersona
	if json.Unmarshal(val, &p) == nil {
		m.persona = &p
	}
}

// ── Migration (outbound) ──

// InitiateMigration starts an outbound migration.
// Returns the encrypted persona bytes for the caller to transmit via P2P.
func (m *Manager) InitiateMigration(targetNodeDid, targetAddress string, masterPrivKey []byte) (*MigrationRecord, []byte, error) {
	m.mu.Lock()
	defer m.mu.Unlock()

	if m.persona == nil {
		return nil, nil, errors.New("no steward persona to migrate")
	}
	if m.migration != nil && m.migration.Status != MigrationFailed && m.migration.Status != MigrationCompleted {
		return nil, nil, fmt.Errorf("migration already in progress: %s", m.migration.Status)
	}

	rec := &MigrationRecord{
		RecordID:      fmt.Sprintf("mig-%d", time.Now().UnixNano()),
		Direction:     "outbound",
		TargetNodeDid: targetNodeDid,
		TargetAddress: targetAddress,
		Status:        MigrationPreparing,
		StartedAt:     time.Now(),
	}
	m.migration = rec
	m.saveMigration(rec)

	if m.secureLogger != nil {
		m.secureLogger.Info("steward", fmt.Sprintf("migration outbound started → %s", targetNodeDid))
	}

	// Encrypt persona
	personaJSON, _ := json.Marshal(m.persona)
	rec.TotalSize = int64(len(personaJSON))

	encryptionKey := deriveMigrationKey(masterPrivKey)
	encrypted, err := encryptAES256GCM(encryptionKey, personaJSON)
	if err != nil {
		rec.Status = MigrationFailed
		rec.ErrorReason = err.Error()
		m.saveMigration(rec)
		return rec, nil, fmt.Errorf("encrypt persona: %w", err)
	}

	rec.Status = MigrationEncrypting
	m.saveMigration(rec)

	return rec, encrypted, nil
}

// FinalizeOutboundMigration called when the target node confirms successful import.
func (m *Manager) FinalizeOutboundMigration(recordID string) error {
	m.mu.Lock()
	defer m.mu.Unlock()

	if m.migration == nil || m.migration.RecordID != recordID {
		return errors.New("migration record mismatch")
	}

	// Clear local persona
	m.ClearPersona()
	now := time.Now()

	m.migration.Status = MigrationCompleted
	m.migration.CompletedAt = &now
	m.saveMigration(m.migration)

	if m.secureLogger != nil {
		m.secureLogger.Info("steward",
			"管家AI 已成功迁移到节点 "+m.migration.TargetNodeDid+"，本地数据已清除")
	}

	return nil
}

// RollbackOutboundMigration rolls back an outbound migration.
func (m *Manager) RollbackOutboundMigration(recordID string, reason string) error {
	m.mu.Lock()
	defer m.mu.Unlock()

	if m.migration == nil || m.migration.RecordID != recordID {
		return errors.New("migration record mismatch")
	}

	m.migration.Status = MigrationFailed
	m.migration.ErrorReason = reason
	m.saveMigration(m.migration)

	// Persona is preserved in-memory and in Pebble — no data loss
	if m.secureLogger != nil {
		m.secureLogger.Error("steward",
			"迁移失败，已回滚: "+reason)
	}
	return nil
}

// ── Migration (inbound) ──

// ReceiveMigration imports an encrypted persona from another node.
func (m *Manager) ReceiveMigration(remoteNodeDid string, encryptedData []byte, masterPrivKey []byte) (*MigrationRecord, error) {
	m.mu.Lock()
	defer m.mu.Unlock()

	if m.migration != nil && m.migration.Status != MigrationFailed && m.migration.Status != MigrationCompleted {
		return nil, fmt.Errorf("migration already in progress: %s", m.migration.Status)
	}

	rec := &MigrationRecord{
		RecordID:      fmt.Sprintf("mig-%d", time.Now().UnixNano()),
		Direction:     "inbound",
		TargetNodeDid: remoteNodeDid,
		Status:        MigrationVerifying,
		StartedAt:     time.Now(),
	}
	m.migration = rec
	m.saveMigration(rec)

	// Decrypt and verify
	encryptionKey := deriveMigrationKey(masterPrivKey)
	plaintext, err := decryptAES256GCM(encryptionKey, encryptedData)
	if err != nil {
		rec.Status = MigrationFailed
		rec.ErrorReason = "decryption failed: " + err.Error()
		m.saveMigration(rec)
		return rec, err
	}

	var p StewardPersona
	if err := json.Unmarshal(plaintext, &p); err != nil {
		rec.Status = MigrationFailed
		rec.ErrorReason = "invalid persona data: " + err.Error()
		m.saveMigration(rec)
		return rec, err
	}

	// Verify checksum
	h := sha256.New()
	h.Write(p.Instructions)
	h.Write(p.LoRAWeights)
	h.Write(p.ConversationDigest)
	h.Write(p.SceneRules)
	h.Write(p.BehaviorDigest)
	if !bytesEqual(h.Sum(nil), p.Checksum) {
		rec.Status = MigrationFailed
		rec.ErrorReason = "checksum verification failed"
		m.saveMigration(rec)
		// Clear partial data
		m.ClearPersona()
		return rec, errors.New("checksum verification failed")
	}

	// Save persona directly to Pebble (no temp files)
	p.Checksum = h.Sum(nil)
	if err := m.SavePersona(&p); err != nil {
		rec.Status = MigrationFailed
		rec.ErrorReason = "save persona: " + err.Error()
		m.saveMigration(rec)
		m.ClearPersona()
		return rec, err
	}

	rec.TotalSize = int64(len(plaintext))
	rec.Status = MigrationCompleted
	now := time.Now()
	rec.CompletedAt = &now
	m.saveMigration(rec)

	if m.secureLogger != nil {
		m.secureLogger.Info("steward",
			"管家AI 已成功从节点 "+remoteNodeDid+" 迁入")
	}

	return rec, nil
}

// ── Recovery ──

// RecoverFromFile recovers the steward persona from a .secret file.
func (m *Manager) RecoverFromFile(secretFilePath string, masterPrivKey []byte) (*RecoveryRecord, error) {
	m.mu.Lock()
	defer m.mu.Unlock()

	data, err := os.ReadFile(secretFilePath)
	if err != nil {
		return nil, fmt.Errorf("read secret file: %w", err)
	}

	rec := &RecoveryRecord{
		RecordID:  fmt.Sprintf("rec-%d", time.Now().UnixNano()),
		Source:    RecoverySecretFile,
		DataSize:  int64(len(data)),
		Status:    "recovering",
		StartedAt: time.Now(),
	}

	// Decrypt with master private key
	encryptionKey := deriveMigrationKey(masterPrivKey)
	plaintext, err := decryptAES256GCM(encryptionKey, data)
	if err != nil {
		rec.Status = "failed"
		rec.ErrorReason = "decrypt secret file: " + err.Error()
		return rec, err
	}

	var p StewardPersona
	if err := json.Unmarshal(plaintext, &p); err != nil {
		rec.Status = "failed"
		rec.ErrorReason = "invalid persona in secret file"
		return rec, err
	}

	if err := m.SavePersona(&p); err != nil {
		rec.Status = "failed"
		rec.ErrorReason = "save persona: " + err.Error()
		return rec, err
	}

	// Start verification period
	vUntil := time.Now().AddDate(0, 0, verificationDays)
	m.verification = &VerificationState{
		Active:    true,
		Until:     vUntil,
		StartedAt: time.Now(),
	}

	rec.Status = "success"
	rec.VerificationUntil = &vUntil
	now := time.Now()
	rec.CompletedAt = &now

	if m.secureLogger != nil {
		m.secureLogger.Info("steward",
			"管家AI 从 .secret 文件恢复成功，进入验证期（"+humanDuration(vUntil.Sub(time.Now()))+"）")
	}

	return rec, nil
}

// FreshStart resets the steward to empty state.
func (m *Manager) FreshStart() (*RecoveryRecord, error) {
	m.mu.Lock()
	defer m.mu.Unlock()

	m.ClearPersona()

	rec := &RecoveryRecord{
		RecordID:  fmt.Sprintf("rec-%d", time.Now().UnixNano()),
		Source:    RecoveryFreshStart,
		Status:    "success",
		StartedAt: time.Now(),
		CompletedAt: func() *time.Time { t := time.Now(); return &t }(),
	}

	vUntil := time.Now().AddDate(0, 0, verificationDays)
	rec.VerificationUntil = &vUntil
	m.verification = &VerificationState{
		Active:    true,
		Until:     vUntil,
		StartedAt: time.Now(),
	}

	m.saveVerification()

	if m.secureLogger != nil {
		m.secureLogger.Warn("steward", "管家AI 已重新初始化")
	}
	return rec, nil
}

// ── Verification ──

// GetVerificationState returns the current verification state.
func (m *Manager) GetVerificationState() *VerificationState {
	m.mu.RLock()
	defer m.mu.RUnlock()
	if m.verification == nil {
		return nil
	}
	cp := *m.verification
	return &cp
}

// IsInVerification checks if the steward is in verification period.
func (m *Manager) IsInVerification() bool {
	m.mu.RLock()
	defer m.mu.RUnlock()
	if m.verification == nil || !m.verification.Active {
		return false
	}
	return time.Now().Before(m.verification.Until)
}

// EndVerificationEarly ends the verification period before its scheduled end.
func (m *Manager) EndVerificationEarly() error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.verification == nil || !m.verification.Active {
		return errors.New("no active verification")
	}

	m.verification.Active = false
	m.verification.Until = time.Now()
	m.saveVerification()

	if m.secureLogger != nil {
		m.secureLogger.Info("steward", "验证期提前结束，管家AI 已完全激活")
	}
	return nil
}

// ExtendVerification extends the verification period by 7 more days.
func (m *Manager) ExtendVerification() error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.verification == nil || !m.verification.Active {
		return errors.New("no active verification")
	}

	m.verification.Until = m.verification.Until.AddDate(0, 0, verificationDays)
	m.verification.Extended = true
	m.verification.Extensions++
	m.saveVerification()

	if m.secureLogger != nil {
		m.secureLogger.Info("steward", fmt.Sprintf("验证期已延长至 %s", m.verification.Until.Format("2006-01-02")))
	}
	return nil
}

// IsAllowed checks if a restricted action is permitted during verification.
// Restricted actions during verification: accept new contracts, P2P knowledge sharing, modify instructions.
func (m *Manager) IsAllowed(action string) bool {
	if !m.IsInVerification() {
		return true
	}
	// During verification, only certain actions are allowed
	allowed := map[string]bool{
		"query_contracts": true,
		"query_network":   true,
		"user_dialogue":   true,
		"explicit_user":   true,
	}
	return allowed[action]
}

// ── persistence ──

func (m *Manager) saveMigration(rec *MigrationRecord) {
	if rec == nil {
		return
	}
	data, _ := json.Marshal(rec)
	m.db.Set([]byte("migration/"+rec.RecordID), data, pebble.Sync)
	m.migration = rec
}

func (m *Manager) loadMigration() {
	iter, err := m.db.NewIter(nil)
	if err != nil {
		return
	}
	defer iter.Close()

	prefix := []byte("migration/")
	for iter.SeekGE(prefix); iter.Valid(); iter.Next() {
		var rec MigrationRecord
		if json.Unmarshal(iter.Value(), &rec) != nil {
			continue
		}
		// Load the latest active/failed record
		if rec.Status == MigrationSending || rec.Status == MigrationVerifying ||
			rec.Status == MigrationPreparing || rec.Status == MigrationEncrypting {
			m.migration = &rec
			return
		}
	}
}

func (m *Manager) loadVerification() {
	val, closer, err := m.db.Get([]byte("verification/state"))
	if err != nil {
		return
	}
	defer closer.Close()

	var v VerificationState
	if json.Unmarshal(val, &v) == nil {
		if v.Active && time.Now().Before(v.Until) {
			m.verification = &v
		} else if v.Active {
			// Expired — deactivate
			v.Active = false
			m.verification = &v
			m.saveVerification()
		}
	}
}

func (m *Manager) saveVerification() {
	if m.verification == nil {
		m.db.Delete([]byte("verification/state"), pebble.Sync)
		return
	}
	data, _ := json.Marshal(m.verification)
	m.db.Set([]byte("verification/state"), data, pebble.Sync)
}

// GetCurrentMigration returns the active migration record, if any.
func (m *Manager) GetCurrentMigration() *MigrationRecord {
	m.mu.RLock()
	defer m.mu.RUnlock()
	if m.migration == nil {
		return nil
	}
	cp := *m.migration
	return &cp
}

// Close shuts down the steward manager.
func (m *Manager) Close() error {
	return m.db.Close()
}

// DB returns the underlying Pebble database for sub-stores.
func (m *Manager) DB() *pebble.DB { return m.db }

// ── Encryption Helpers ──

func deriveMigrationKey(masterPrivKey []byte) []byte {
	r := hkdf.New(sha256.New, masterPrivKey, nil, []byte(hkdfSalt))
	key := make([]byte, 32)
	io.ReadFull(r, key)
	return key
}

func encryptAES256GCM(key, plaintext []byte) ([]byte, error) {
	block, err := aes.NewCipher(key)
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
	return gcm.Seal(nonce, nonce, plaintext, nil), nil
}

func decryptAES256GCM(key, ciphertext []byte) ([]byte, error) {
	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, err
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return nil, err
	}
	nonceSize := gcm.NonceSize()
	if len(ciphertext) < nonceSize {
		return nil, errors.New("ciphertext too short")
	}
	nonce, ct := ciphertext[:nonceSize], ciphertext[nonceSize:]
	return gcm.Open(nil, nonce, ct, nil)
}

func bytesEqual(a, b []byte) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

func humanDuration(d time.Duration) string {
	if d < time.Hour {
		return fmt.Sprintf("%d分钟", int(d.Minutes()))
	}
	days := int(d.Hours() / 24)
	hours := int(d.Hours()) % 24
	if hours > 0 {
		return fmt.Sprintf("%d天%d小时", days, hours)
	}
	return fmt.Sprintf("%d天", days)
}

var _ = log.Printf // ensure imports used
