// Package trust 实现了信任评分系统
package trust

import (
	"encoding/binary"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sync"
	"time"

	"github.com/cockroachdb/pebble"
)

const (
	scoreBucket = "trust-scores"
	dbName      = "trust"
)

// ScoreStore 信任评分持久化存储接口
type ScoreStore interface {
	// Save 保存节点评分
	Save(nodeID string, score *NodeScore) error
	// Load 加载节点评分
	Load(nodeID string) (*NodeScore, error)
	// LoadAll 加载所有节点评分
	LoadAll() (map[string]*NodeScore, error)
	// Delete 删除节点评分
	Delete(nodeID string) error
	// Close 关闭存储
	Close() error
}

// PebbleScoreStore Pebble 实现
type PebbleScoreStore struct {
	mu sync.RWMutex
	db *pebble.DB
}

// NewScoreStore 创建评分存储
func NewScoreStore(dataDir string) (*PebbleScoreStore, error) {
	dbDir := filepath.Join(dataDir, dbName)

	if err := os.MkdirAll(dbDir, 0700); err != nil {
		return nil, fmt.Errorf("创建信任数据库目录失败: %w", err)
	}

	db, err := pebble.Open(dbDir, nil)
	if err != nil {
		return nil, fmt.Errorf("打开信任 Pebble 数据库失败: %w", err)
	}

	return &PebbleScoreStore{
		db: db,
	}, nil
}

// Save 保存节点评分到数据库
func (s *PebbleScoreStore) Save(nodeID string, score *NodeScore) error {
	if score == nil {
		return errors.New("评分数据为空")
	}

	data, err := score.Marshal()
	if err != nil {
		return fmt.Errorf("序列化评分失败: %w", err)
	}

	key := []byte(scoreBucket + "/" + nodeID)
	return s.db.Set(key, data, pebble.Sync)
}

// Load 从数据库加载节点评分
func (s *PebbleScoreStore) Load(nodeID string) (*NodeScore, error) {
	key := []byte(scoreBucket + "/" + nodeID)
	data, closer, err := s.db.Get(key)
	if err != nil {
		if errors.Is(err, pebble.ErrNotFound) {
			return nil, nil // 不存在时返回 nil
		}
		return nil, fmt.Errorf("加载评分失败: %w", err)
	}
	defer closer.Close()

	score := &NodeScore{}
	if err := score.Unmarshal(data); err != nil {
		return nil, fmt.Errorf("反序列化评分失败: %w", err)
	}

	return score, nil
}

// LoadAll 加载所有节点评分
func (s *PebbleScoreStore) LoadAll() (map[string]*NodeScore, error) {
	scores := make(map[string]*NodeScore)

	iter, err := s.db.NewIter(nil)
	if err != nil {
		return nil, fmt.Errorf("创建迭代器失败: %w", err)
	}
	defer iter.Close()

	prefix := []byte(scoreBucket + "/")
	for iter.SeekGE(prefix); iter.Valid(); iter.Next() {
		key := iter.Key()
		if len(key) <= len(prefix) {
			continue
		}

		// 提取 nodeID
		nodeID := string(key[len(prefix):])
		if nodeID == "" {
			continue
		}

		score := &NodeScore{}
		if err := score.Unmarshal(iter.Value()); err != nil {
			continue // 跳过无效数据
		}
		scores[nodeID] = score
	}

	return scores, nil
}

// Delete 删除节点评分
func (s *PebbleScoreStore) Delete(nodeID string) error {
	key := []byte(scoreBucket + "/" + nodeID)
	return s.db.Delete(key, pebble.Sync)
}

// Close 关闭数据库
func (s *PebbleScoreStore) Close() error {
	return s.db.Close()
}

// Marshal 序列化 NodeScore
func (n *NodeScore) Marshal() ([]byte, error) {
	// 格式: NodeID长度(4) + NodeID + Score(4) + Level长度(4) + Level + LastUpdate(8)
	nodeIDBytes := []byte(n.NodeID)
	levelBytes := []byte(n.Level)

	size := 4 + len(nodeIDBytes) + 4 + 4 + len(levelBytes) + 8
	data := make([]byte, size)
	offset := 0

	// NodeID
	binary.BigEndian.PutUint32(data[offset:], uint32(len(nodeIDBytes)))
	offset += 4
	copy(data[offset:], nodeIDBytes)
	offset += len(nodeIDBytes)

	// Score
	binary.BigEndian.PutUint32(data[offset:], uint32(n.Score))
	offset += 4

	// Level
	binary.BigEndian.PutUint32(data[offset:], uint32(len(levelBytes)))
	offset += 4
	copy(data[offset:], levelBytes)
	offset += len(levelBytes)

	// LastUpdate UnixNano
	binary.BigEndian.PutUint64(data[offset:], uint64(n.LastUpdate.UnixNano()))

	return data, nil
}

// Unmarshal 反序列化 NodeScore
func (n *NodeScore) Unmarshal(data []byte) error {
	if len(data) < 20 {
		return errors.New("数据长度不足")
	}

	offset := 0

	// NodeID
	nodeIDLen := int(binary.BigEndian.Uint32(data[offset:]))
	offset += 4
	n.NodeID = string(data[offset : offset+nodeIDLen])
	offset += nodeIDLen

	// Score
	n.Score = int(binary.BigEndian.Uint32(data[offset:]))
	offset += 4

	// Level
	levelLen := int(binary.BigEndian.Uint32(data[offset:]))
	offset += 4
	n.Level = ScoreLevel(data[offset : offset+levelLen])
	offset += levelLen

	// LastUpdate
	ts := int64(binary.BigEndian.Uint64(data[offset:]))
	n.LastUpdate = time.Unix(0, ts)

	return nil
}
