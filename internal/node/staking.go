package node

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sync"

	"github.com/cockroachdb/pebble"
)

// ── Staking Manager ──

const stakingDB = "stakes"

// StakingManager manages staking asset lifecycle.
// Separate from Payment Gateway ledger — independent fund pool.
type StakingManager struct {
	mu            sync.RWMutex
	db            *pebble.DB
	serviceStakes map[string]float64 // serviceDID → 锁定质押 (内存, 数据库持久化)
}

const serviceStakePrefix = "svcStake/"

// NewStakingManager creates a staking manager backed by Pebble.
func NewStakingManager(dataDir string) (*StakingManager, error) {
	dbDir := filepath.Join(dataDir, stakingDB)
	if err := os.MkdirAll(dbDir, 0700); err != nil {
		return nil, fmt.Errorf("create staking dir: %w", err)
	}
	db, err := pebble.Open(dbDir, nil)
	if err != nil {
		return nil, fmt.Errorf("open staking db: %w", err)
	}
	sm := &StakingManager{
		db:            db,
		serviceStakes: make(map[string]float64),
	}
	sm.loadServiceStakes()
	return sm, nil
}

func (sm *StakingManager) loadServiceStakes() {
	iter, err := sm.db.NewIter(nil)
	if err != nil {
		return
	}
	defer iter.Close()
	prefix := []byte(serviceStakePrefix)
	for iter.SeekGE(prefix); iter.Valid(); iter.Next() {
		if len(iter.Key()) < len(prefix) || string(iter.Key()[:len(prefix)]) != serviceStakePrefix {
			break
		}
		var val float64
		if err := json.Unmarshal(iter.Value(), &val); err == nil {
			did := string(iter.Key()[len(prefix):])
			sm.serviceStakes[did] = val
		}
	}
}

type stakeRecord struct {
	TotalStaked   float64 `json:"totalStaked"`
	LockedStake   float64 `json:"lockedStake"`
	AvailableStake float64 `json:"availableStake"`
}

func makeStakeKey(nodeDid string) []byte {
	return []byte("stake/" + nodeDid)
}

func (sm *StakingManager) getRecord(nodeDid string) (stakeRecord, error) {
	val, closer, err := sm.db.Get(makeStakeKey(nodeDid))
	if err != nil {
		return stakeRecord{}, nil // no record = zero
	}
	defer closer.Close()
	var r stakeRecord
	json.Unmarshal(val, &r)
	return r, nil
}

func (sm *StakingManager) saveRecord(nodeDid string, r stakeRecord) error {
	data, _ := json.Marshal(r)
	return sm.db.Set(makeStakeKey(nodeDid), data, pebble.Sync)
}

// GetStake returns the current staking info for a DID.
func (sm *StakingManager) GetStake(nodeDid string) (float64, float64, float64, error) {
	sm.mu.RLock()
	defer sm.mu.RUnlock()
	r, _ := sm.getRecord(nodeDid)
	return r.TotalStaked, r.LockedStake, r.AvailableStake, nil
}

// LockStake locks a portion of stake for a contract.
func (sm *StakingManager) LockStake(nodeDid string, amount float64) error {
	sm.mu.Lock()
	defer sm.mu.Unlock()

	r, _ := sm.getRecord(nodeDid)
	if r.AvailableStake+r.LockedStake < amount {
		delta := amount - (r.AvailableStake + r.LockedStake)
		r.TotalStaked += delta
		r.AvailableStake += delta // P1 PS-06a: auto top-up also increases available
	}
	if r.AvailableStake < amount {
		return fmt.Errorf("available stake %.2f < %.2f", r.AvailableStake, amount)
	}
	r.AvailableStake -= amount
	r.LockedStake += amount
	return sm.saveRecord(nodeDid, r)
}

// ReleaseStake releases staked assets after contract completion.
func (sm *StakingManager) ReleaseStake(nodeDid string, amount float64) error {
	sm.mu.Lock()
	defer sm.mu.Unlock()

	r, _ := sm.getRecord(nodeDid)
	if r.LockedStake < amount {
		return fmt.Errorf("locked stake %.2f < %.2f", r.LockedStake, amount)
	}
	r.LockedStake -= amount
	r.AvailableStake += amount
	return sm.saveRecord(nodeDid, r)
}

// SlashStake penalizes a node's staked assets (arbitration ruling).
func (sm *StakingManager) SlashStake(nodeDid string, amount float64, reason string) error {
	sm.mu.Lock()
	defer sm.mu.Unlock()

	r, _ := sm.getRecord(nodeDid)
	if r.TotalStaked < amount {
		amount = r.TotalStaked
	}
	r.TotalStaked -= amount
	if r.LockedStake >= amount {
		r.LockedStake -= amount
	} else {
		remaining := amount - r.LockedStake
		r.LockedStake = 0
		r.AvailableStake -= remaining
		if r.AvailableStake < 0 {
			r.AvailableStake = 0
		}
	}
	return sm.saveRecord(nodeDid, r)
}

// Close closes the staking database.
func (sm *StakingManager) Close() error {
	return sm.db.Close()
}

// ── 服务商独立质押池 (SYNC-004 Phase 1) ──

func makeServiceStakeKey(serviceDID string) []byte {
	return []byte(serviceStakePrefix + serviceDID)
}

// LockServiceStake locks stake from the master account into the service provider pool.
func (sm *StakingManager) LockServiceStake(serviceDID string, amount float64) error {
	sm.mu.Lock()
	defer sm.mu.Unlock()

	existing := sm.serviceStakes[serviceDID]
	sm.serviceStakes[serviceDID] = existing + amount

	data, _ := json.Marshal(sm.serviceStakes[serviceDID])
	return sm.db.Set(makeServiceStakeKey(serviceDID), data, pebble.Sync)
}

// UnlockServiceStake releases service provider stake after all contracts are settled.
func (sm *StakingManager) UnlockServiceStake(serviceDID string) error {
	sm.mu.Lock()
	defer sm.mu.Unlock()

	delete(sm.serviceStakes, serviceDID)
	return sm.db.Delete(makeServiceStakeKey(serviceDID), pebble.Sync)
}

// SlashServiceStake penalizes a service provider's stake (flows to Trust Oracle penalty pool).
func (sm *StakingManager) SlashServiceStake(serviceDID string, amount float64) error {
	sm.mu.Lock()
	defer sm.mu.Unlock()

	existing := sm.serviceStakes[serviceDID]
	if amount > existing {
		amount = existing
	}
	sm.serviceStakes[serviceDID] = existing - amount

	if sm.serviceStakes[serviceDID] <= 0 {
		delete(sm.serviceStakes, serviceDID)
		return sm.db.Delete(makeServiceStakeKey(serviceDID), pebble.Sync)
	}
	data, _ := json.Marshal(sm.serviceStakes[serviceDID])
	return sm.db.Set(makeServiceStakeKey(serviceDID), data, pebble.Sync)
}

// GetServiceStake returns the locked service provider stake for a DID.
func (sm *StakingManager) GetServiceStake(serviceDID string) float64 {
	sm.mu.RLock()
	defer sm.mu.RUnlock()
	return sm.serviceStakes[serviceDID]
}
