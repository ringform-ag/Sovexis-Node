package steward

import (
	"sync"
	"time"
)

// ── Phase 5: Feedback Collector ──

// FeedbackSignal captures user feedback from a single interaction.
type FeedbackSignal struct {
	ConversationID string `json:"conversation_id"`
	Scene          string `json:"scene"`
	Signal         string `json:"signal"` // positive | negative | neutral
	Reason         string `json:"reason,omitempty"`
	Timestamp      int64  `json:"timestamp"`
}

// FeedbackCollector accumulates user feedback to drive steward learning.
type FeedbackCollector struct {
	mu       sync.RWMutex
	records  []FeedbackSignal
	maxSize  int
}

// NewFeedbackCollector creates a collector with max record limit.
func NewFeedbackCollector(maxSize int) *FeedbackCollector {
	if maxSize <= 0 { maxSize = 1000 }
	return &FeedbackCollector{maxSize: maxSize}
}

// Record adds a feedback signal.
func (fc *FeedbackCollector) Record(convID, scene, signal, reason string) {
	fc.mu.Lock()
	defer fc.mu.Unlock()
	fc.records = append(fc.records, FeedbackSignal{
		ConversationID: convID, Scene: scene, Signal: signal,
		Reason: reason, Timestamp: time.Now().Unix(),
	})
	if len(fc.records) > fc.maxSize { fc.records = fc.records[len(fc.records)-fc.maxSize:] }
}

// GetRecent returns the most recent N feedback records.
func (fc *FeedbackCollector) GetRecent(limit int) []FeedbackSignal {
	fc.mu.RLock()
	defer fc.mu.RUnlock()
	if limit <= 0 || limit > len(fc.records) { limit = len(fc.records) }
	start := len(fc.records) - limit
	result := make([]FeedbackSignal, limit)
	copy(result, fc.records[start:])
	return result
}

// GetStats returns aggregated feedback statistics.
func (fc *FeedbackCollector) GetStats() map[string]interface{} {
	fc.mu.RLock()
	defer fc.mu.RUnlock()
	stats := map[string]int{"positive": 0, "negative": 0, "neutral": 0, "total": len(fc.records)}
	for _, r := range fc.records {
		stats[r.Signal]++
	}
	sceneStats := make(map[string]map[string]int)
	for _, r := range fc.records {
		if _, ok := sceneStats[r.Scene]; !ok { sceneStats[r.Scene] = map[string]int{"positive": 0, "negative": 0, "neutral": 0} }
		sceneStats[r.Scene][r.Signal]++
	}
	return map[string]interface{}{
		"overall": stats, "by_scene": sceneStats,
	}
}

// Reset clears all feedback data.
func (fc *FeedbackCollector) Reset() {
	fc.mu.Lock()
	defer fc.mu.Unlock()
	fc.records = nil
}
