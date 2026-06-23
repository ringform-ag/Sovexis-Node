// Package storage implements storage contracts for the Sovexis storage market.
package storage

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sync"
	"time"

	"github.com/cockroachdb/pebble"
)

// ContractStatus represents the lifecycle state of a storage contract.
type ContractStatus string

const (
	ContractPending   ContractStatus = "PENDING"
	ContractAccepted  ContractStatus = "ACCEPTED"
	ContractActive    ContractStatus = "ACTIVE"
	ContractCompleted ContractStatus = "COMPLETED"
	ContractDisputed  ContractStatus = "DISPUTED"
	ContractCancelled ContractStatus = "CANCELLED"
)

// StorageContract represents a storage agreement between consumer and provider.
type StorageContract struct {
	ContractID    string         `json:"contractID"`
	ConsumerDid   string         `json:"consumerDid"`
	ProviderDid   string         `json:"providerDid"`
	ShardID       string         `json:"shardID"`
	Size          int64          `json:"size"`
	Duration      int64          `json:"duration"`
	Price         float64        `json:"price"`
	Status        ContractStatus `json:"status"`
	ProofSchedule string         `json:"proofSchedule"`
	CreatedAt     int64          `json:"createdAt"`
	ExpiresAt     int64          `json:"expiresAt"`
	DisputeReason string         `json:"disputeReason,omitempty"`
}

// StorageRequirements describes what the consumer needs.
type StorageRequirements struct {
	ConsumerDid   string `json:"consumerDid"`
	Size          int64  `json:"size"`
	Duration      int64  `json:"duration"`
	ProofSchedule string `json:"proofSchedule"`
}

const contractsDB = "contracts"

// ContractManager manages storage contract lifecycle.
type ContractManager struct {
	mu sync.RWMutex
	db *pebble.DB
}

// NewContractManager creates a contract manager backed by Pebble.
func NewContractManager(dataDir string) (*ContractManager, error) {
	dbDir := filepath.Join(dataDir, contractsDB)
	if err := os.MkdirAll(dbDir, 0700); err != nil {
		return nil, fmt.Errorf("create contracts dir: %w", err)
	}
	db, err := pebble.Open(dbDir, nil)
	if err != nil {
		return nil, fmt.Errorf("open contracts db: %w", err)
	}
	return &ContractManager{db: db}, nil
}

func makeContractKey(contractID string) []byte {
	return []byte(contractsDB + "/" + contractID)
}

// CreateContract creates a new storage contract (PENDING status).
func (m *ContractManager) CreateContract(requirements StorageRequirements) (*StorageContract, error) {
	m.mu.Lock()
	defer m.mu.Unlock()

	if requirements.ConsumerDid == "" {
		return nil, fmt.Errorf("consumer DID required")
	}
	if requirements.Size <= 0 {
		return nil, fmt.Errorf("size must be positive")
	}

	now := time.Now().Unix()
	cid := fmt.Sprintf("sc-%d-%x", now, time.Now().UnixNano())

	ps := requirements.ProofSchedule
	if ps == "" {
		ps = "hourly"
	}

	contract := &StorageContract{
		ContractID:    cid,
		ConsumerDid:   requirements.ConsumerDid,
		Size:          requirements.Size,
		Duration:      requirements.Duration,
		Status:        ContractPending,
		ProofSchedule: ps,
		CreatedAt:     now,
		ExpiresAt:     now + requirements.Duration,
	}

	data, _ := json.Marshal(contract)
	if err := m.db.Set(makeContractKey(cid), data, pebble.Sync); err != nil {
		return nil, fmt.Errorf("store contract: %w", err)
	}

	return contract, nil
}

// AcceptContract sets the provider and moves to ACCEPTED.
func (m *ContractManager) AcceptContract(contractID string, providerDid string) error {
	m.mu.Lock()
	defer m.mu.Unlock()

	contract, err := m.get(contractID)
	if err != nil {
		return err
	}
	if contract.Status != ContractPending {
		return fmt.Errorf("contract in status %s, cannot accept", contract.Status)
	}

	contract.ProviderDid = providerDid
	contract.Status = ContractAccepted
	return m.put(contract)
}

// ActivateContract moves from ACCEPTED to ACTIVE after data upload.
func (m *ContractManager) ActivateContract(contractID string) error {
	m.mu.Lock()
	defer m.mu.Unlock()

	contract, err := m.get(contractID)
	if err != nil {
		return err
	}
	if contract.Status != ContractAccepted {
		return fmt.Errorf("contract in status %s, cannot activate", contract.Status)
	}

	contract.Status = ContractActive
	return m.put(contract)
}

// CompleteContract marks the contract as completed.
func (m *ContractManager) CompleteContract(contractID string) error {
	m.mu.Lock()
	defer m.mu.Unlock()

	contract, err := m.get(contractID)
	if err != nil {
		return err
	}
	if contract.Status != ContractActive {
		return fmt.Errorf("contract in status %s, cannot complete", contract.Status)
	}

	contract.Status = ContractCompleted
	return m.put(contract)
}

// DisputeContract files a dispute.
func (m *ContractManager) DisputeContract(contractID string, reason string) error {
	m.mu.Lock()
	defer m.mu.Unlock()

	contract, err := m.get(contractID)
	if err != nil {
		return err
	}
	if contract.Status != ContractActive && contract.Status != ContractAccepted {
		return fmt.Errorf("contract in status %s, cannot dispute", contract.Status)
	}

	contract.Status = ContractDisputed
	contract.DisputeReason = reason
	return m.put(contract)
}

// CancelContract cancels a PENDING contract.
func (m *ContractManager) CancelContract(contractID string) error {
	m.mu.Lock()
	defer m.mu.Unlock()

	contract, err := m.get(contractID)
	if err != nil {
		return err
	}
	if contract.Status != ContractPending {
		return fmt.Errorf("contract in status %s, cannot cancel", contract.Status)
	}

	contract.Status = ContractCancelled
	return m.put(contract)
}

// ResolveDispute resolves a DISPUTED contract (P1: PS-03a).
// ruling: "complete" marks consumer right (provider pays), "cancel" marks provider right (refund).
func (m *ContractManager) ResolveDispute(contractID string, ruling string) error {
	m.mu.Lock()
	defer m.mu.Unlock()

	contract, err := m.get(contractID)
	if err != nil {
		return err
	}
	if contract.Status != ContractDisputed {
		return fmt.Errorf("contract in status %s, cannot resolve", contract.Status)
	}

	switch ruling {
	case "complete":
		contract.Status = ContractCompleted
	case "cancel":
		contract.Status = ContractCancelled
	default:
		return fmt.Errorf("unknown ruling: %s (valid: complete, cancel)", ruling)
	}
	return m.put(contract)
}

// GetContract returns a contract by ID.
func (m *ContractManager) GetContract(contractID string) (*StorageContract, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return m.get(contractID)
}

// GetContractExpiry implements credential.ContractExpiryProvider.
func (m *ContractManager) GetContractExpiry(contractID string) (int64, error) {
	contract, err := m.GetContract(contractID)
	if err != nil {
		return 0, err
	}
	return contract.ExpiresAt, nil
}

// GetActiveContracts returns all active contracts for a provider.
func (m *ContractManager) GetActiveContracts(providerDid string) []StorageContract {
	m.mu.RLock()
	defer m.mu.RUnlock()

	var result []StorageContract
	iter, err := m.db.NewIter(nil)
	if err != nil {
		return result
	}
	defer iter.Close()

	prefix := []byte(contractsDB + "/")
	for iter.SeekGE(prefix); iter.Valid(); iter.Next() {
		var c StorageContract
		if err := json.Unmarshal(iter.Value(), &c); err != nil {
			continue
		}
		if providerDid != "" && c.ProviderDid != providerDid {
			continue
		}
		result = append(result, c)
	}
	return result
}

// ListAvailableContracts returns all PENDING contracts.
func (m *ContractManager) ListAvailableContracts() []StorageContract {
	m.mu.RLock()
	defer m.mu.RUnlock()

	var result []StorageContract
	iter, err := m.db.NewIter(nil)
	if err != nil {
		return result
	}
	defer iter.Close()

	prefix := []byte(contractsDB + "/")
	for iter.SeekGE(prefix); iter.Valid(); iter.Next() {
		var c StorageContract
		if err := json.Unmarshal(iter.Value(), &c); err != nil {
			continue
		}
		if c.Status == ContractPending {
			result = append(result, c)
		}
	}
	return result
}

func (m *ContractManager) get(contractID string) (*StorageContract, error) {
	val, closer, err := m.db.Get(makeContractKey(contractID))
	if err != nil {
		return nil, fmt.Errorf("contract not found: %s", contractID)
	}
	defer closer.Close()

	var c StorageContract
	if err := json.Unmarshal(val, &c); err != nil {
		return nil, fmt.Errorf("unmarshal contract: %w", err)
	}
	return &c, nil
}

func (m *ContractManager) put(contract *StorageContract) error {
	data, _ := json.Marshal(contract)
	return m.db.Set(makeContractKey(contract.ContractID), data, pebble.Sync)
}

// Close shuts down the contract manager.
func (m *ContractManager) Close() error {
	return m.db.Close()
}

// ── SYNC-004: 合约主体变更方法 ──

// SuspendContractsByParty 暂停某身份的所有活跃合约
func (m *ContractManager) SuspendContractsByParty(did string) error {
	m.mu.Lock()
	defer m.mu.Unlock()

	iter, err := m.db.NewIter(nil)
	if err != nil {
		return err
	}
	defer iter.Close()

	prefix := []byte(contractsDB + "/")
	var updated []*StorageContract
	for iter.SeekGE(prefix); iter.Valid(); iter.Next() {
		var c StorageContract
		if err := json.Unmarshal(iter.Value(), &c); err != nil {
			continue
		}
		if c.Status != ContractActive && c.Status != ContractAccepted {
			continue
		}
		// Match either consumer or provider
		if c.ConsumerDid == did || c.ProviderDid == did {
			c.Status = ContractDisputed
			c.DisputeReason = "party identity revoked: " + did
			updated = append(updated, &c)
		}
	}
	for _, c := range updated {
		m.put(c)
	}
	return nil
}

// ResumeContractsByParty 恢复合约并更换主体身份
func (m *ContractManager) ResumeContractsByParty(oldDID, newDID string) error {
	m.mu.Lock()
	defer m.mu.Unlock()

	iter, err := m.db.NewIter(nil)
	if err != nil {
		return err
	}
	defer iter.Close()

	prefix := []byte(contractsDB + "/")
	var updated []*StorageContract
	for iter.SeekGE(prefix); iter.Valid(); iter.Next() {
		var c StorageContract
		if err := json.Unmarshal(iter.Value(), &c); err != nil {
			continue
		}
		if c.Status != ContractDisputed {
			continue
		}
		matched := false
		if c.ConsumerDid == oldDID {
			c.ConsumerDid = newDID
			matched = true
		}
		if c.ProviderDid == oldDID {
			c.ProviderDid = newDID
			matched = true
		}
		if matched {
			c.Status = ContractActive
			c.DisputeReason = ""
			updated = append(updated, &c)
		}
	}
	for _, c := range updated {
		m.put(c)
	}
	return nil
}

// GetActiveContractsByParty 获取某身份的所有活跃合约（SYNC-004 接口实现）
func (m *ContractManager) GetActiveContractsByParty(did string) []StorageContract {
	m.mu.RLock()
	defer m.mu.RUnlock()

	var result []StorageContract
	iter, err := m.db.NewIter(nil)
	if err != nil {
		return result
	}
	defer iter.Close()

	prefix := []byte(contractsDB + "/")
	for iter.SeekGE(prefix); iter.Valid(); iter.Next() {
		var c StorageContract
		if err := json.Unmarshal(iter.Value(), &c); err != nil {
			continue
		}
		if c.Status != ContractActive && c.Status != ContractAccepted {
			continue
		}
		if c.ConsumerDid == did || c.ProviderDid == did {
			result = append(result, c)
		}
	}
	return result
}
