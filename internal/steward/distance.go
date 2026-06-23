package steward

import (
	"sync"
	"time"
)

// ── Phase 5: Distance Manager ──

// DistanceManager tracks the emotional/professional distance between steward and user.
// Range: 1000 (very distant) to 10000 (very close). Starts at 5000.
// Scores rise slowly, fall fast.
type DistanceManager struct {
	mu      sync.RWMutex
	score   int       // 1000-10000
	history []distanceRecord
}

type distanceRecord struct {
	Delta     int    `json:"delta"`
	Reason    string `json:"reason"`
	Timestamp int64  `json:"timestamp"`
}

// NewDistanceManager creates a distance manager with default score 5000.
func NewDistanceManager() *DistanceManager {
	return &DistanceManager{score: 5000}
}

// GetCurrentScore returns the current distance score.
func (dm *DistanceManager) GetCurrentScore() int {
	dm.mu.RLock()
	defer dm.mu.RUnlock()
	return dm.score
}

// GetDistanceLevel returns a human-readable distance description.
func (dm *DistanceManager) GetDistanceLevel() string {
	s := dm.GetCurrentScore()
	switch {
	case s < 2000: return "疏远"
	case s < 3500: return "客气"
	case s < 5000: return "普通"
	case s < 6500: return "熟悉"
	case s < 8000: return "亲近"
	default: return "亲密"
	}
}

// AdjustScore adjusts the distance score based on interaction signals.
// Positive signals (deep conversation, trust, emotional resonance) push score up.
// Negative signals (correction, disengagement) push score down faster.
func (dm *DistanceManager) AdjustScore(positiveSignals, negativeSignals int) int {
	dm.mu.Lock()
	defer dm.mu.Unlock()

	// Rise slow (+10 per positive), fall fast (-25 per negative)
	delta := positiveSignals*10 - negativeSignals*25
	dm.score += delta
	if dm.score < 1000 { dm.score = 1000 }
	if dm.score > 10000 { dm.score = 10000 }

	now := time.Now().Unix()
	dm.history = append(dm.history, distanceRecord{
		Delta: delta, Reason: "interaction_signals", Timestamp: now,
	})
	if len(dm.history) > 100 { dm.history = dm.history[1:] }
	return dm.score
}

// ResetToDefault resets the distance score to the default (5000).
func (dm *DistanceManager) ResetToDefault() {
	dm.mu.Lock()
	defer dm.mu.Unlock()
	dm.score = 5000
	dm.history = append(dm.history, distanceRecord{
		Delta: 0, Reason: "manual_reset", Timestamp: time.Now().Unix(),
	})
}

// GetHistory returns recent distance change records.
func (dm *DistanceManager) GetHistory(limit int) []distanceRecord {
	dm.mu.RLock()
	defer dm.mu.RUnlock()
	n := len(dm.history)
	if limit <= 0 || limit > n { limit = n }
	result := make([]distanceRecord, limit)
	copy(result, dm.history[n-limit:])
	return result
}
