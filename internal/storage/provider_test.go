package storage

import (
	"bytes"
	"os"
	"path/filepath"
	"testing"
)

func TestProvider_Store_Retrieve(t *testing.T) {
	tmpDir, err := os.MkdirTemp("", "storage-test-*")
	if err != nil {
		t.Fatalf("创建临时目录失败: %v", err)
	}
	defer os.RemoveAll(tmpDir)

	provider, err := NewProvider(tmpDir)
	if err != nil {
		t.Fatalf("创建存储提供者失败: %v", err)
	}
	defer provider.Close()

	// 测试存储
	testData := []byte("Hello, Sovexis Node! 这是一条测试数据。")
	receipt, err := provider.Store("shard-001", testData)
	if err != nil {
		t.Fatalf("Store 失败: %v", err)
	}

	if receipt.ShardID != "shard-001" {
		t.Errorf("ShardID 不匹配: %s", receipt.ShardID)
	}
	if receipt.Size != int64(len(testData)) {
		t.Errorf("Size 不匹配: %d vs %d", receipt.Size, len(testData))
	}
	if len(receipt.Hash) != 32 {
		t.Errorf("Hash 长度应为 32，实际 %d", len(receipt.Hash))
	}

	// 测试检索
	retrieved, err := provider.Retrieve("shard-001")
	if err != nil {
		t.Fatalf("Retrieve 失败: %v", err)
	}

	if !bytes.Equal(retrieved, testData) {
		t.Error("检索的数据与原始数据不匹配")
	}
}

func TestProvider_Retrieve_NotFound(t *testing.T) {
	tmpDir, err := os.MkdirTemp("", "storage-test-*")
	if err != nil {
		t.Fatalf("创建临时目录失败: %v", err)
	}
	defer os.RemoveAll(tmpDir)

	provider, err := NewProvider(tmpDir)
	if err != nil {
		t.Fatalf("创建存储提供者失败: %v", err)
	}
	defer provider.Close()

	_, err = provider.Retrieve("non-existent")
	if err == nil {
		t.Error("应返回错误")
	}
	if err != ErrShardNotFound {
		t.Errorf("期望 ErrShardNotFound，实际 %v", err)
	}
}

func TestProvider_Delete(t *testing.T) {
	tmpDir, err := os.MkdirTemp("", "storage-test-*")
	if err != nil {
		t.Fatalf("创建临时目录失败: %v", err)
	}
	defer os.RemoveAll(tmpDir)

	provider, err := NewProvider(tmpDir)
	if err != nil {
		t.Fatalf("创建存储提供者失败: %v", err)
	}
	defer provider.Close()

	// 存储数据
	testData := []byte("Test data for deletion")
	_, err = provider.Store("shard-delete", testData)
	if err != nil {
		t.Fatalf("Store 失败: %v", err)
	}

	// 删除数据
	err = provider.Delete("shard-delete")
	if err != nil {
		t.Fatalf("Delete 失败: %v", err)
	}

	// 验证删除
	_, err = provider.Retrieve("shard-delete")
	if err != ErrShardNotFound {
		t.Errorf("期望 ErrShardNotFound，实际 %v", err)
	}
}

func TestProvider_StoreTooLarge(t *testing.T) {
	tmpDir, err := os.MkdirTemp("", "storage-test-*")
	if err != nil {
		t.Fatalf("创建临时目录失败: %v", err)
	}
	defer os.RemoveAll(tmpDir)

	provider, err := NewProvider(tmpDir)
	if err != nil {
		t.Fatalf("创建存储提供者失败: %v", err)
	}
	defer provider.Close()

	// 创建超大数据 (11MB > 10MB)
	largeData := make([]byte, MaxShardSize+1)
	_, err = provider.Store("shard-large", largeData)
	if err != ErrShardTooLarge {
		t.Errorf("期望 ErrShardTooLarge，实际 %v", err)
	}
}

func TestProvider_InvalidData(t *testing.T) {
	tmpDir, err := os.MkdirTemp("", "storage-test-*")
	if err != nil {
		t.Fatalf("创建临时目录失败: %v", err)
	}
	defer os.RemoveAll(tmpDir)

	provider, err := NewProvider(tmpDir)
	if err != nil {
		t.Fatalf("创建存储提供者失败: %v", err)
	}
	defer provider.Close()

	// 空数据
	_, err = provider.Store("shard-empty", []byte{})
	if err != ErrInvalidData {
		t.Errorf("期望 ErrInvalidData (空数据)，实际 %v", err)
	}

	// 空 ShardID
	_, err = provider.Store("", []byte("test"))
	if err != ErrInvalidData {
		t.Errorf("期望 ErrInvalidData (空 ShardID)，实际 %v", err)
	}

	// 超长 ShardID
	longID := make([]byte, 257)
	for i := range longID {
		longID[i] = 'a'
	}
	_, err = provider.Store(string(longID), []byte("test"))
	if err != ErrInvalidData {
		t.Errorf("期望 ErrInvalidData (超长 ShardID)，实际 %v", err)
	}
}

func TestProvider_GeneratePoSt(t *testing.T) {
	tmpDir, err := os.MkdirTemp("", "storage-test-*")
	if err != nil {
		t.Fatalf("创建临时目录失败: %v", err)
	}
	defer os.RemoveAll(tmpDir)

	provider, err := NewProvider(tmpDir)
	if err != nil {
		t.Fatalf("创建存储提供者失败: %v", err)
	}
	defer provider.Close()

	// 存储数据
	testData := []byte("Test data for PoSt")
	_, err = provider.Store("shard-post", testData)
	if err != nil {
		t.Fatalf("Store 失败: %v", err)
	}

	// 生成证明
	challenge := []byte("random-challenge-123")
	proof, err := provider.GeneratePoSt("shard-post", challenge)
	if err != nil {
		t.Fatalf("GeneratePoSt 失败: %v", err)
	}

	if proof.ShardID != "shard-post" {
		t.Errorf("ShardID 不匹配: %s", proof.ShardID)
	}
	if !bytes.Equal(proof.Challenge, challenge) {
		t.Error("Challenge 不匹配")
	}
	if len(proof.Response) != 32 {
		t.Errorf("Response 长度应为 32，实际 %d", len(proof.Response))
	}
}

func TestProvider_VerifyPoSt(t *testing.T) {
	tmpDir, err := os.MkdirTemp("", "storage-test-*")
	if err != nil {
		t.Fatalf("创建临时目录失败: %v", err)
	}
	defer os.RemoveAll(tmpDir)

	provider, err := NewProvider(tmpDir)
	if err != nil {
		t.Fatalf("创建存储提供者失败: %v", err)
	}
	defer provider.Close()

	// 存储数据
	testData := []byte("Test data for PoSt verification")
	_, err = provider.Store("shard-verify", testData)
	if err != nil {
		t.Fatalf("Store 失败: %v", err)
	}

	// 生成并验证
	challenge := []byte("verification-challenge")
	proof, err := provider.GeneratePoSt("shard-verify", challenge)
	if err != nil {
		t.Fatalf("GeneratePoSt 失败: %v", err)
	}

	if !provider.VerifyPoSt(proof) {
		t.Error("PoSt 验证应通过")
	}

	// 测试无效证明
	invalidProof := &PoStProof{
		ShardID:   "shard-verify",
		Challenge: challenge,
		Response:  []byte("short"),
	}
	if provider.VerifyPoSt(invalidProof) {
		t.Error("无效 PoSt 验证应失败")
	}

	// 测试 nil
	if provider.VerifyPoSt(nil) {
		t.Error("nil PoSt 验证应失败")
	}
}

func TestShardMeta_Marshal_Unmarshal(t *testing.T) {
	original := &ShardMeta{
		ShardID:   "test-shard",
		Size:      1024,
		Hash:      []byte("abcdef123456"),
		CreatedAt: 1700000000,
	}

	data, err := original.Marshal()
	if err != nil {
		t.Fatalf("Marshal 失败: %v", err)
	}

	restored := &ShardMeta{}
	if err := restored.Unmarshal(data); err != nil {
		t.Fatalf("Unmarshal 失败: %v", err)
	}

	if restored.ShardID != original.ShardID {
		t.Errorf("ShardID 不匹配")
	}
	if restored.Size != original.Size {
		t.Errorf("Size 不匹配")
	}
	if !bytes.Equal(restored.Hash, original.Hash) {
		t.Errorf("Hash 不匹配")
	}
	if restored.CreatedAt != original.CreatedAt {
		t.Errorf("CreatedAt 不匹配")
	}
}

func TestProvider_MultipleShards(t *testing.T) {
	tmpDir, err := os.MkdirTemp("", "storage-test-*")
	if err != nil {
		t.Fatalf("创建临时目录失败: %v", err)
	}
	defer os.RemoveAll(tmpDir)

	provider, err := NewProvider(tmpDir)
	if err != nil {
		t.Fatalf("创建存储提供者失败: %v", err)
	}
	defer provider.Close()

	// 存储多个分片
	shards := map[string][]byte{
		"shard-a": []byte("Data for shard A"),
		"shard-b": []byte("Data for shard B"),
		"shard-c": []byte("Data for shard C"),
	}

	for id, data := range shards {
		_, err := provider.Store(id, data)
		if err != nil {
			t.Fatalf("Store %s 失败: %v", id, err)
		}
	}

	// 验证所有分片
	for id, expectedData := range shards {
		retrieved, err := provider.Retrieve(id)
		if err != nil {
			t.Errorf("Retrieve %s 失败: %v", id, err)
			continue
		}
		if !bytes.Equal(retrieved, expectedData) {
			t.Errorf("Shard %s 数据不匹配", id)
		}
	}

	// 验证数据目录结构
	dbPath := filepath.Join(tmpDir, dbName)
	if _, err := os.Stat(dbPath); os.IsNotExist(err) {
		t.Error("数据库目录未创建")
	}
}
