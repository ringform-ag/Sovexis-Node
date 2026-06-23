// Package storage 实现了加密分片存储
package storage

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sync"
	"time"

	"github.com/cockroachdb/pebble"
)

const (
	keyInfo     = "sovexis-node-storage-v1"
	MaxShardSize = 10 * 1024 * 1024 // 10MB
	dbName       = "storage"
	shardsBucket = "shards"
	metaBucket   = "meta"
)

var (
	ErrShardNotFound    = errors.New("分片不存在")
	ErrShardTooLarge    = errors.New("分片大小超出限制")
	ErrInvalidData      = errors.New("无效数据")
	ErrEncryptionFailed = errors.New("加密失败")
)

// Provider 加密分片存储接口
type Provider interface {
	Store(shardID string, data []byte) (*StoreReceipt, error)
	Retrieve(shardID string) ([]byte, error)
	Delete(shardID string) error
	GeneratePoSt(shardID string, challenge []byte) (*PoStProof, error)
	VerifyPoSt(proof *PoStProof) bool
	Close() error
}

type StoreReceipt struct {
	ShardID   string
	Size      int64
	Hash      []byte
	Timestamp int64
}

type PoStProof struct {
	ShardID   string
	Challenge []byte
	Response  []byte
	Timestamp int64
}

type storeReceiptExtended struct {
	StoreReceipt
	ShardCount   int      `json:"shardCount"`
	DataCount    int      `json:"dataCount"`
	ShardHashes  []string `json:"shardHashes"`
}

// PebbleProvider 加密分片存储 (P0.3: 纠删码支持)
type PebbleProvider struct {
	mu       sync.RWMutex
	db       *pebble.DB
	encryptK []byte
	dataDir  string
	encoder  *ErasureEncoder
}

func NewProvider(dataDir string) (*PebbleProvider, error) {
	dbDir := filepath.Join(dataDir, dbName)

	if err := os.MkdirAll(dbDir, 0700); err != nil {
		return nil, fmt.Errorf("创建数据库目录失败: %w", err)
	}

	db, err := pebble.Open(dbDir, nil)
	if err != nil {
		return nil, fmt.Errorf("打开 Pebble 数据库失败: %w", err)
	}

	encryptK := deriveKey([]byte(dataDir), keyInfo)

	encoder, err := NewErasureEncoder()
	if err != nil {
		db.Close()
		return nil, fmt.Errorf("创建纠删码编码器失败: %w", err)
	}

	return &PebbleProvider{
		db:       db,
		encryptK: encryptK,
		dataDir:  dataDir,
		encoder:  encoder,
	}, nil
}

func deriveKey(salt []byte, info string) []byte {
	h := sha256.New()
	h.Write(salt)
	h.Write([]byte(info))
	return h.Sum(nil)[:32]
}

func (p *PebbleProvider) Store(shardID string, data []byte) (*StoreReceipt, error) {
	p.mu.Lock()
	defer p.mu.Unlock()

	if int64(len(data)) > MaxShardSize {
		return nil, ErrShardTooLarge
	}
	if len(data) == 0 || len(shardID) == 0 || len(shardID) > 256 {
		return nil, ErrInvalidData
	}

	// P0.3: 纠删码编码
	shards, err := p.encoder.Encode(shardID, data)
	if err != nil {
		return nil, fmt.Errorf("纠删码编码失败: %w", err)
	}

	// 每个分片独立加密后存储
	shardHashes := make([]string, len(shards))
	for i, shard := range shards {
		encrypted, encErr := p.encrypt(shard.Data)
		if encErr != nil {
			return nil, fmt.Errorf("加密分片 %d 失败: %w", i, encErr)
		}

		key := []byte(fmt.Sprintf("%s/%s/%d", shardsBucket, shardID, i))
		if setErr := p.db.Set(key, encrypted, pebble.Sync); setErr != nil {
			return nil, fmt.Errorf("存储分片 %d 失败: %w", i, setErr)
		}
		shardHashes[i] = fmt.Sprintf("%x", shard.Hash)
	}

	// 存储元数据（记录原始数据大小，用于 Decode 后修剪零填充）
	h := sha256.Sum256(data)
	meta := &ShardMeta{
		ShardID:      shardID,
		Size:         int64(len(data)),
		Hash:         h[:],
		OriginalSize: int64(len(data)),
		CreatedAt:    time.Now().Unix(),
	}
	metaKey := []byte(metaBucket + "/" + shardID)
	metaData, _ := meta.Marshal()
	if err := p.db.Set(metaKey, metaData, pebble.Sync); err != nil {
		return nil, fmt.Errorf("存储元数据失败: %w", err)
	}

	return &StoreReceipt{
		ShardID:   shardID,
		Size:      int64(len(data)),
		Hash:      h[:],
		Timestamp: time.Now().Unix(),
	}, nil
}

func (p *PebbleProvider) Retrieve(shardID string) ([]byte, error) {
	p.mu.RLock()
	defer p.mu.RUnlock()

	// 读取元数据获取原始数据大小
	meta, metaErr := p.getMeta(shardID)
	originalSize := int64(0)
	if metaErr == nil {
		originalSize = meta.OriginalSize
	}

	// P0.3: 读取纠删码分片并重建
	shards := make([]Shard, 0, ErasureTotalShards)
	for i := 0; i < ErasureTotalShards; i++ {
		key := []byte(fmt.Sprintf("%s/%s/%d", shardsBucket, shardID, i))
		encrypted, closer, err := p.db.Get(key)
		if err != nil {
			continue // 允许缺少部分分片
		}

		plaintext, decErr := p.decrypt(encrypted)
		closer.Close()
		if decErr != nil {
			continue
		}

		checksum := sha256.Sum256(plaintext)
		shards = append(shards, Shard{
			DataID: shardID,
			Index:  i,
			Data:   plaintext,
			Hash:   checksum[:],
		})
	}

	if len(shards) < ErasureDataShards {
		return nil, ErrShardNotFound
	}

	data, err := p.encoder.Decode(shardID, shards)
	if err != nil {
		return nil, fmt.Errorf("纠删码重建失败: %w", err)
	}

	// 修剪末尾零填充：恢复数据长度为编码前原始长度
	if originalSize > 0 && int64(len(data)) > originalSize {
		data = data[:originalSize]
	}

	return data, nil
}

func (p *PebbleProvider) Delete(shardID string) error {
	p.mu.Lock()
	defer p.mu.Unlock()

	// 读取元数据获取总分片数
	_, err := p.getMeta(shardID)
	if err != nil {
		// 元数据不存在也可能有旧格式数据，尝试删除旧 key
		oldKey := []byte(shardsBucket + "/" + shardID)
		p.db.Delete(oldKey, pebble.Sync)
		return nil
	}

	// 遍历删除所有子分片 shard:{ID}:0 .. shard:{ID}:N-1
	for i := 0; i < ErasureTotalShards; i++ {
		subKey := []byte(fmt.Sprintf("%s/%s/%d", shardsBucket, shardID, i))
		p.db.Delete(subKey, pebble.Sync)
	}

	// 删除元数据
	metaKey := []byte(metaBucket + "/" + shardID)
	if err := p.db.Delete(metaKey, pebble.Sync); err != nil && !errors.Is(err, pebble.ErrNotFound) {
		return fmt.Errorf("删除元数据失败: %w", err)
	}

	return nil
}

func (p *PebbleProvider) GeneratePoSt(shardID string, challenge []byte) (*PoStProof, error) {
	p.mu.RLock()
	defer p.mu.RUnlock()

	meta, err := p.getMeta(shardID)
	if err != nil {
		return nil, err
	}

	response := make([]byte, 0, len(challenge)+len(meta.Hash)+8)
	response = append(response, challenge...)
	response = append(response, meta.Hash...)

	var ts [8]byte
	binary.BigEndian.PutUint64(ts[:], uint64(meta.CreatedAt))
	response = append(response, ts[:]...)

	h := sha256.Sum256(response)

	return &PoStProof{
		ShardID:   shardID,
		Challenge: challenge,
		Response:  h[:],
		Timestamp: time.Now().Unix(),
	}, nil
}

func (p *PebbleProvider) VerifyPoSt(proof *PoStProof) bool {
	if proof == nil { return false }
	// 检查时间戳是否过期 (24小时)
	if time.Now().Unix()-proof.Timestamp > 86400 { return false }
	// 检查响应长度 (SHA-256 = 32 bytes)
	if len(proof.Response) != 32 { return false }
	// 检查挑战是否为空
	if len(proof.Challenge) == 0 { return false }

	// PS-04a: 完整验证 — 获取原始 shard hash 并重新计算比对
	meta, err := p.getMeta(proof.ShardID)
	if err != nil { return false }

	expected := make([]byte, 0, len(proof.Challenge)+len(meta.Hash)+8)
	expected = append(expected, proof.Challenge...)
	expected = append(expected, meta.Hash...)
	var ts [8]byte
	binary.BigEndian.PutUint64(ts[:], uint64(meta.CreatedAt))
	expected = append(expected, ts[:]...)
	expectedHash := sha256.Sum256(expected)

	return subtle.ConstantTimeCompare(expectedHash[:], proof.Response) == 1
}

func (p *PebbleProvider) Close() error {
	for i := range p.encryptK {
		p.encryptK[i] = 0
	}
	return p.db.Close()
}

func (p *PebbleProvider) encrypt(plaintext []byte) ([]byte, error) {
	block, err := aes.NewCipher(p.encryptK)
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

func (p *PebbleProvider) decrypt(ciphertext []byte) ([]byte, error) {
	block, err := aes.NewCipher(p.encryptK)
	if err != nil {
		return nil, err
	}

	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return nil, err
	}

	nonceSize := gcm.NonceSize()
	if len(ciphertext) < nonceSize {
		return nil, ErrInvalidData
	}

	nonce, ct := ciphertext[:nonceSize], ciphertext[nonceSize:]
	return gcm.Open(nil, nonce, ct, nil)
}

func (p *PebbleProvider) getMeta(shardID string) (*ShardMeta, error) {
	metaKey := []byte(metaBucket + "/" + shardID)
	data, closer, err := p.db.Get(metaKey)
	if err != nil {
		if errors.Is(err, pebble.ErrNotFound) {
			return nil, ErrShardNotFound
		}
		return nil, err
	}
	defer closer.Close()

	meta := &ShardMeta{}
	if err := meta.Unmarshal(data); err != nil {
		return nil, err
	}

	return meta, nil
}

type ShardMeta struct {
	ShardID      string
	Size         int64
	Hash         []byte
	OriginalSize int64
	CreatedAt    int64
}

func (m *ShardMeta) Marshal() ([]byte, error) {
	size := 4 + len(m.ShardID) + 8 + 4 + len(m.Hash) + 8 + 8
	data := make([]byte, size)
	offset := 0

	binary.BigEndian.PutUint32(data[offset:], uint32(len(m.ShardID)))
	offset += 4
	copy(data[offset:], m.ShardID)
	offset += len(m.ShardID)

	binary.BigEndian.PutUint64(data[offset:], uint64(m.Size))
	offset += 8

	binary.BigEndian.PutUint32(data[offset:], uint32(len(m.Hash)))
	offset += 4
	copy(data[offset:], m.Hash)
	offset += len(m.Hash)

	binary.BigEndian.PutUint64(data[offset:], uint64(m.OriginalSize))
	offset += 8

	binary.BigEndian.PutUint64(data[offset:], uint64(m.CreatedAt))

	return data, nil
}

func (m *ShardMeta) Unmarshal(data []byte) error {
	minLen := 4 + 8 + 4 + 8 + 8
	if len(data) < minLen {
		return errors.New("数据长度不足")
	}

	offset := 0

	shardIDLen := binary.BigEndian.Uint32(data[offset:])
	offset += 4
	if offset+int(shardIDLen) > len(data) {
		return errors.New("数据格式错误")
	}
	m.ShardID = string(data[offset : offset+int(shardIDLen)])
	offset += int(shardIDLen)

	if offset+8 > len(data) {
		return errors.New("数据格式错误")
	}
	m.Size = int64(binary.BigEndian.Uint64(data[offset:]))
	offset += 8

	if offset+4 > len(data) {
		return errors.New("数据格式错误")
	}
	hashLen := binary.BigEndian.Uint32(data[offset:])
	offset += 4
	if offset+int(hashLen) > len(data) {
		return errors.New("数据格式错误")
	}
	m.Hash = make([]byte, hashLen)
	copy(m.Hash, data[offset:offset+int(hashLen)])
	offset += int(hashLen)

	if offset+8 > len(data) {
		return errors.New("数据格式错误")
	}
	m.OriginalSize = int64(binary.BigEndian.Uint64(data[offset:]))
	offset += 8

	if offset+8 > len(data) {
		return errors.New("数据格式错误")
	}
	m.CreatedAt = int64(binary.BigEndian.Uint64(data[offset:]))

	return nil
}
