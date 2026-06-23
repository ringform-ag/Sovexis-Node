// Package service 业务服务层，封装存储、TSS、信任评分、状态等业务逻辑
package service

import "github.com/sovexis/node/internal/storage"

// StorageService 存储业务服务，封装加密分片存储操作
type StorageService struct {
	provider *storage.PebbleProvider
}

// NewStorageService 创建存储服务实例
func NewStorageService(provider *storage.PebbleProvider) *StorageService {
	return &StorageService{provider: provider}
}

// Store 存储分片数据，返回存储凭证
func (s *StorageService) Store(shardID string, data []byte) (*storage.StoreReceipt, error) {
	return s.provider.Store(shardID, data)
}

// Retrieve 检索分片数据
func (s *StorageService) Retrieve(shardID string) ([]byte, error) {
	return s.provider.Retrieve(shardID)
}

// Delete 删除分片数据
func (s *StorageService) Delete(shardID string) error {
	return s.provider.Delete(shardID)
}

// GenerateProof 为指定分片生成 PoSt 证明
func (s *StorageService) GenerateProof(shardID string, challenge []byte) (*storage.PoStProof, error) {
	return s.provider.GeneratePoSt(shardID, challenge)
}
