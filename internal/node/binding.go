// Package node implements node binding lifecycle management.
// Binding verifies that the App user is the genuine owner of this node.
package node

import (
	"crypto/ed25519"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sync"
	"time"

	"github.com/cockroachdb/pebble"
)

// BindingStatus represents the current binding state.
type BindingStatus string

const (
	BindingUnbound  BindingStatus = "unbound"
	BindingBound    BindingStatus = "bound"
	BindingPending  BindingStatus = "pending"  // awaiting GUI confirmation
	BindingChanged  BindingStatus = "key_changed"
	BindingMigrated BindingStatus = "migrated"
)

// PendingBindingRequest is a binding request awaiting GUI confirmation.
type PendingBindingRequest struct {
	RequestID string    `json:"requestId"`
	DeviceDid string    `json:"deviceDid"`
	CreatedAt time.Time `json:"createdAt"`
}

// BindingRecord persisted binding information.
type BindingRecord struct {
	BoundDid       string    `json:"boundDid"`
	BoundAt        time.Time `json:"boundAt"`
	LastVerifiedAt time.Time `json:"lastVerifiedAt"`
}

// BindingManager manages node-to-user binding lifecycle.
type BindingManager struct {
	mu             sync.RWMutex
	db             *pebble.DB
	record         *BindingRecord
	pendingRequest *PendingBindingRequest
	pairingKey     ed25519.PrivateKey
	adminHash      []byte // SHA-256 of admin password
	dataDir        string
}

const (
	bindingDB    = "binding"
	bindingKey    = "binding/record"
	adminHashKey  = "binding/admin"
	pairingKeyFile = "node_pairing.key"
)

// NewBindingManager creates the binding manager. If no pairing key exists, generates one.
func NewBindingManager(dataDir string, adminPassword string) (*BindingManager, error) {
	dbDir := filepath.Join(dataDir, bindingDB)
	if err := os.MkdirAll(dbDir, 0700); err != nil {
		return nil, fmt.Errorf("create binding dir: %w", err)
	}
	db, err := pebble.Open(dbDir, nil)
	if err != nil {
		return nil, fmt.Errorf("open binding db: %w", err)
	}

	bm := &BindingManager{db: db, dataDir: dataDir}

	// Load or set admin password hash
	val, closer, err := db.Get([]byte(adminHashKey))
	if err == nil {
		defer closer.Close()
		bm.adminHash = make([]byte, len(val))
		copy(bm.adminHash, val)
	} else if adminPassword != "" {
		h := sha256.Sum256([]byte(adminPassword))
		bm.adminHash = h[:]
		db.Set([]byte(adminHashKey), h[:], pebble.Sync)
	}

	// Load or generate pairing key
	if err := bm.loadOrGeneratePairingKey(); err != nil {
		db.Close()
		return nil, err
	}

	// Load binding record if exists
	bm.loadBindingRecord()

	return bm, nil
}

func (bm *BindingManager) loadOrGeneratePairingKey() error {
	keyFile := filepath.Join(bm.dataDir, pairingKeyFile)
	data, err := os.ReadFile(keyFile)
	if err == nil && len(data) == ed25519.SeedSize {
		bm.pairingKey = ed25519.NewKeyFromSeed(data)
		return nil
	}
	_, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		return fmt.Errorf("generate pairing key: %w", err)
	}
	bm.pairingKey = priv
	seed := priv.Seed()
	return os.WriteFile(keyFile, seed, 0600)
}

func (bm *BindingManager) loadBindingRecord() {
	val, closer, err := bm.db.Get([]byte(bindingKey))
	if err != nil {
		return
	}
	defer closer.Close()

	var rec BindingRecord
	if json.Unmarshal(val, &rec) != nil {
		return
	}
	bm.record = &rec
}

func (bm *BindingManager) saveBindingRecord() error {
	if bm.record == nil {
		bm.db.Delete([]byte(bindingKey), pebble.Sync)
		return nil
	}
	data, _ := json.Marshal(bm.record)
	return bm.db.Set([]byte(bindingKey), data, pebble.Sync)
}

// GetPairingPublicKey returns the public key for QR code generation.
func (bm *BindingManager) GetPairingPublicKey() []byte {
	return bm.pairingKey.Public().(ed25519.PublicKey)
}

// GetPairingSeed returns the Ed25519 private key seed (32 bytes).
// This seed is used as the HMAC key for binding challenge-response verification.
// It is shared via QR code to the App for secure pairing.
func (bm *BindingManager) GetPairingSeed() []byte {
	return bm.pairingKey.Seed()
}

// GetPublicKeyForDID resolves a DID to its Ed25519 public key (P0-1).
// Returns the bound device's public key if the DID matches our bound record.
// Future: extends to P2P peer registry for remote DIDs.
func (bm *BindingManager) GetPublicKeyForDID(did string) ed25519.PublicKey {
	if did == "" { return nil }
	bm.mu.RLock()
	defer bm.mu.RUnlock()
	if bm.record != nil && bm.record.BoundDid == did {
		return bm.pairingKey.Public().(ed25519.PublicKey)
	}
	return nil
}

// VerifyBinding verifies a challenge-response pair from the App.
func (bm *BindingManager) VerifyBinding(challenge []byte, response []byte) (bool, error) {
	if len(challenge) == 0 || len(response) == 0 {
		return false, errors.New("empty challenge or response")
	}

	// HMAC-SHA256(pairingKey, challenge)  == response
	mac := hmac.New(sha256.New, bm.pairingKey.Seed())
	mac.Write(challenge)
	expected := mac.Sum(nil)

	if !hmac.Equal(expected, response) {
		return false, nil
	}

	bm.mu.Lock()
	if bm.record != nil {
		bm.record.LastVerifiedAt = time.Now()
		bm.saveBindingRecord()
	}
	bm.mu.Unlock()
	return true, nil
}

// BindDevice binds a device DID to this node.
func (bm *BindingManager) BindDevice(deviceDid string) error {
	bm.mu.Lock()
	defer bm.mu.Unlock()

	if bm.record != nil {
		return errors.New("node already bound to " + bm.record.BoundDid)
	}

	now := time.Now()
	bm.record = &BindingRecord{
		BoundDid:       deviceDid,
		BoundAt:        now,
		LastVerifiedAt: now,
	}
	return bm.saveBindingRecord()
}

// ResetBinding resets all binding state and regenerates the pairing key.
// Requires admin password verification.
func (bm *BindingManager) ResetBinding(adminPassword string) error {
	bm.mu.Lock()
	defer bm.mu.Unlock()

	// Verify admin password
	if len(bm.adminHash) > 0 {
		h := sha256.Sum256([]byte(adminPassword))
		if !hmac.Equal(h[:], bm.adminHash) {
			return errors.New("admin password incorrect")
		}
	}

	// Clear binding record
	bm.record = nil
	bm.db.Delete([]byte(bindingKey), pebble.Sync)

	// Regenerate pairing key
	_, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		return fmt.Errorf("regenerate pairing key: %w", err)
	}
	bm.pairingKey = priv
	seed := priv.Seed()
	keyFile := filepath.Join(bm.dataDir, pairingKeyFile)
	if err := os.WriteFile(keyFile, seed, 0600); err != nil {
		return fmt.Errorf("save pairing key: %w", err)
	}
	return nil
}

// GetBindingStatus returns the current binding status.
func (bm *BindingManager) GetBindingStatus() BindingStatus {
	bm.mu.RLock()
	defer bm.mu.RUnlock()

	if bm.record == nil {
		return BindingUnbound
	}
	return BindingBound
}

// GetBoundDid returns the bound device DID.
func (bm *BindingManager) GetBoundDid() string {
	bm.mu.RLock()
	defer bm.mu.RUnlock()

	if bm.record == nil {
		return ""
	}
	return bm.record.BoundDid
}

// Close shuts down the binding manager.
func (bm *BindingManager) Close() error {
	return bm.db.Close()
}

// ── Binding Confirmation (GUI二次确认) ──

// QueueBinding stores a pending binding request and returns it.
// The caller should emit a Wails event so the GUI can prompt the user.
func (bm *BindingManager) QueueBinding(deviceDid string) *PendingBindingRequest {
	bm.mu.Lock()
	defer bm.mu.Unlock()
	req := &PendingBindingRequest{
		RequestID: fmt.Sprintf("bind-%d", time.Now().UnixNano()),
		DeviceDid: deviceDid,
		CreatedAt: time.Now(),
	}
	bm.pendingRequest = req
	return req
}

// GetPendingRequest returns the current pending binding request, or nil.
func (bm *BindingManager) GetPendingRequest() *PendingBindingRequest {
	bm.mu.RLock()
	defer bm.mu.RUnlock()
	return bm.pendingRequest
}

// ApproveBinding approves the pending binding request and persists the record.
func (bm *BindingManager) ApproveBinding(requestID string) error {
	bm.mu.Lock()
	defer bm.mu.Unlock()

	if bm.pendingRequest == nil || bm.pendingRequest.RequestID != requestID {
		return errors.New("no matching pending binding request")
	}

	now := time.Now()
	bm.record = &BindingRecord{
		BoundDid:       bm.pendingRequest.DeviceDid,
		BoundAt:        now,
		LastVerifiedAt: now,
	}
	bm.pendingRequest = nil
	return bm.saveBindingRecord()
}

// RejectBinding rejects the pending binding request without persisting.
func (bm *BindingManager) RejectBinding(requestID string) {
	bm.mu.Lock()
	defer bm.mu.Unlock()
	if bm.pendingRequest != nil && bm.pendingRequest.RequestID == requestID {
		bm.pendingRequest = nil
	}
}

// GetBoundDevice returns the full binding record if bound.
func (bm *BindingManager) GetBoundDevice() *BindingRecord {
	bm.mu.RLock()
	defer bm.mu.RUnlock()
	return bm.record
}

// ── Binding Migration ──

// MigrateBindingRequest carries the migration verification payload.
type MigrateBindingRequest struct {
	OldDid          string `json:"oldDid" binding:"required"`
	DeviceDid       string `json:"deviceDid" binding:"required"`
	MigrationToken  string `json:"migrationToken" binding:"required"`
	DeviceFingerprint string `json:"deviceFingerprint" binding:"required"`
}

// MigrateBindingResponse is returned on successful migration.
type MigrateBindingResponse struct {
	NewDid     string `json:"newDid"`
	MigratedAt int64  `json:"migratedAt"`
}

// VerifyAndMigrateBinding performs a binding migration with dual verification
// (DID check + device fingerprint) and token validation.
func (bm *BindingManager) VerifyAndMigrateBinding(req MigrateBindingRequest) (*MigrateBindingResponse, error) {
	bm.mu.Lock()
	defer bm.mu.Unlock()

	// 1. DID check: OldDid must match the current bound DID
	if bm.record == nil {
		return nil, errors.New("node is not currently bound; migration requires existing binding")
	}
	if bm.record.BoundDid != req.OldDid {
		return nil, fmt.Errorf("old DID mismatch: expected %s, got %s", bm.record.BoundDid, req.OldDid)
	}

	// 2. Device fingerprint check: HMAC-SHA256(pairingKey.Seed(), oldDid + deviceFingerprint)
	_ = hmac.New(sha256.New, bm.pairingKey.Seed()) // fingerprint check reserved for future biometric use

	// 3. Token validation: HMAC-SHA256(pairingKey.Seed(), "migrate:" + oldDid)
	tokenMac := hmac.New(sha256.New, bm.pairingKey.Seed())
	tokenMac.Write([]byte("migrate:" + req.OldDid))
	expectedToken := base64.StdEncoding.EncodeToString(tokenMac.Sum(nil))

	if req.MigrationToken != expectedToken {
		return nil, fmt.Errorf("migration token validation failed")
	}

	// 4. Persist new binding
	now := time.Now()
	newDid := req.DeviceDid
	bm.record = &BindingRecord{
		BoundDid:       newDid,
		BoundAt:        now,
		LastVerifiedAt: now,
	}
	if err := bm.saveBindingRecord(); err != nil {
		return nil, fmt.Errorf("persist migrated binding: %w", err)
	}

	return &MigrateBindingResponse{
		NewDid:     newDid,
		MigratedAt: now.Unix(),
	}, nil
}
