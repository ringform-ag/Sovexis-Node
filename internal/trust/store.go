// Package trust implements trust scoring persistence.
package trust

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"time"

	"github.com/cockroachdb/pebble"
)

const (
	profileBucket = "credit-profiles"
	dbName        = "trust"
)

// NodeScore retained for backwards compatibility (existing tests + api use).
type NodeScore struct {
	NodeID     string
	Score      int
	Level      ScoreLevel
	LastUpdate interface{}
}

// ── PebbleScoreStore implements CreditStore ──

type PebbleScoreStore struct {
	db *pebble.DB
}

// NewScoreStore creates a Pebble-backed score store.
func NewScoreStore(dataDir string) (*PebbleScoreStore, error) {
	dbDir := filepath.Join(dataDir, dbName)
	if err := os.MkdirAll(dbDir, 0700); err != nil {
		return nil, fmt.Errorf("create trust db dir: %w", err)
	}
	db, err := pebble.Open(dbDir, nil)
	if err != nil {
		return nil, fmt.Errorf("open trust db: %w", err)
	}
	return &PebbleScoreStore{db: db}, nil
}

func makeProfileKey(nodeDid string) []byte {
	return []byte(profileBucket + "/" + nodeDid)
}

// Save persists a credit profile.
func (s *PebbleScoreStore) Save(nodeDid string, profile *CreditProfile) error {
	if profile == nil {
		return errors.New("nil profile")
	}
	data, err := profile.Marshal()
	if err != nil {
		return fmt.Errorf("marshal profile: %w", err)
	}
	return s.db.Set(makeProfileKey(nodeDid), data, pebble.Sync)
}

// Load retrieves a credit profile.
func (s *PebbleScoreStore) Load(nodeDid string) (*CreditProfile, error) {
	val, closer, err := s.db.Get(makeProfileKey(nodeDid))
	if err != nil {
		if errors.Is(err, pebble.ErrNotFound) {
			return nil, nil
		}
		return nil, fmt.Errorf("load profile: %w", err)
	}
	defer closer.Close()

	p := &CreditProfile{}
	if err := p.Unmarshal(val); err != nil {
		return nil, fmt.Errorf("unmarshal profile: %w", err)
	}
	return p, nil
}

// LoadAll retrieves all credit profiles.
func (s *PebbleScoreStore) LoadAll() (map[string]*CreditProfile, error) {
	result := make(map[string]*CreditProfile)
	iter, err := s.db.NewIter(nil)
	if err != nil {
		return nil, err
	}
	defer iter.Close()

	prefix := []byte(profileBucket + "/")
	for iter.SeekGE(prefix); iter.Valid(); iter.Next() {
		key := string(iter.Key())
		if len(key) <= len(prefix) {
			continue
		}
		nodeDid := key[len(prefix):]
		if nodeDid == "" {
			continue
		}
		p := &CreditProfile{}
		if err := p.Unmarshal(iter.Value()); err != nil {
			continue
		}
		result[nodeDid] = p
	}
	return result, nil
}

// Delete removes a credit profile.
func (s *PebbleScoreStore) Delete(nodeDid string) error {
	return s.db.Delete(makeProfileKey(nodeDid), pebble.Sync)
}

// Close closes the database.
func (s *PebbleScoreStore) Close() error {
	return s.db.Close()
}

// AppendHistory appends a score change record (CR-08).
func (s *PebbleScoreStore) AppendHistory(record ScoreHistoryRecord) error {
	data, err := json.Marshal(record)
	if err != nil { return err }
	key := []byte(fmt.Sprintf("history/%s/%d", record.NodeDid, record.Timestamp))
	return s.db.Set(key, data, pebble.Sync)
}

// QueryHistory queries score change records for a node (CR-08).
func (s *PebbleScoreStore) QueryHistory(nodeDid string, start, end int64, limit int) ([]ScoreHistoryRecord, error) {
	var result []ScoreHistoryRecord
	prefix := []byte(fmt.Sprintf("history/%s/", nodeDid))
	iter, err := s.db.NewIter(nil)
	if err != nil { return nil, err }
	defer iter.Close()
	for iter.SeekGE(prefix); iter.Valid(); iter.Next() {
		var r ScoreHistoryRecord
		if json.Unmarshal(iter.Value(), &r) != nil { continue }
		if start > 0 && r.Timestamp < start { continue }
		if end > 0 && r.Timestamp > end { break }
		result = append(result, r)
		if limit > 0 && len(result) >= limit { break }
	}
	return result, nil
}

var _ = json.Marshal // ensure import used

// ── NodeScore Marshal/Unmarshal (backwards compatible) ──

func (n *NodeScore) Marshal() ([]byte, error) {
	type alias struct {
		NodeID     string `json:"nodeID"`
		Score      int    `json:"score"`
		Level      string `json:"level"`
		LastUpdate int64  `json:"lastUpdate"`
	}
	var ts int64
	if t, ok := n.LastUpdate.(time.Time); ok {
		ts = t.UnixNano()
	}
	a := alias{NodeID: n.NodeID, Score: n.Score, Level: string(n.Level), LastUpdate: ts}
	return json.Marshal(a)
}

func (n *NodeScore) Unmarshal(data []byte) error {
	type alias struct {
		NodeID     string `json:"nodeID"`
		Score      int    `json:"score"`
		Level      string `json:"level"`
		LastUpdate int64  `json:"lastUpdate"`
	}
	var a alias
	if err := json.Unmarshal(data, &a); err != nil {
		return err
	}
	n.NodeID = a.NodeID
	n.Score = a.Score
	n.Level = ScoreLevel(a.Level)
	n.LastUpdate = time.Unix(0, a.LastUpdate)
	return nil
}
