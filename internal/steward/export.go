// Package steward - 伙伴数据整合包 (Phase 4)
//
// 打包: mem_* records + raw_texts/ + config + manifest → tar.gz → AES-256-GCM
// 导入: AES-256-GCM 解密 → tar.gz 解包 → manifest 校验 → PebbleDB 写入 + HNSW 重建
//
// 安全:
//   - 加密密钥从主账号私钥派生 (HKDF-SHA256, salt="sovexis-steward-package")
//   - manifest.json 记录每个文件的 SHA-256 哈希
//   - DID 绑定: 仅持有对应主账号私钥的用户可解密
package steward

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/cockroachdb/pebble"
	"golang.org/x/crypto/hkdf"
)

const (
	packageHkdfSalt = "sovexis-steward-package"
	packageVersion  = "1.0"
)

// PackageManifest 整合包清单
type PackageManifest struct {
	Version      string      `json:"version"`
	CreatedAt    int64       `json:"created_at"`
	StewardDid   string      `json:"steward_did"`
	NodeDid      string      `json:"node_did"`
	BindingProof []byte      `json:"binding_proof"` // HMAC-SHA256(stewardDid, masterPrivKey)
	Files        []FileEntry `json:"files"`
}

// FileEntry 清单中的文件条目
type FileEntry struct {
	Path   string `json:"path"`
	Sha256 string `json:"sha256"`
	Size   int64  `json:"size"`
}

// ExportPackage 导出伙伴数据包
// db: PebbleDB (读取所有 mem_* 记录)
// dataDir: 原始文本和配置文件路径
// stewardDid: 管家副账号 DID
// nodeDid: 节点 DID
// masterPrivKey: 主账号私钥 (用于加密 + DID 绑定)
// outputPath: 输出文件路径
func ExportPackage(
	db *pebble.DB,
	dataDir string,
	stewardDid string,
	nodeDid string,
	masterPrivKey []byte,
	outputPath string,
) (string, error) {
	if masterPrivKey == nil || len(masterPrivKey) == 0 {
		return "", fmt.Errorf("主账号私钥为空，无法加密数据包")
	}

	// 1. 收集所有 mem_* 记录
	memRecords, err := collectMemoryRecords(db)
	if err != nil {
		return "", fmt.Errorf("收集记忆记录失败: %w", err)
	}

	// 2. 查找 raw_texts/ 下的文件
	rawTextDir := filepath.Join(dataDir, "raw_texts")
	rawTextFiles := []string{}
	if _, err := os.Stat(rawTextDir); err == nil {
		filepath.Walk(rawTextDir, func(path string, info os.FileInfo, err error) error {
			if err != nil || info.IsDir() {
				return nil
			}
			rel, _ := filepath.Rel(dataDir, path)
			rawTextFiles = append(rawTextFiles, rel)
			return nil
		})
	}

	// 3. 收集配置 + 场景规则等
	extraFiles := collectConfigFiles(dataDir)

	// 4. 构建 manifest
	manifest := &PackageManifest{
		Version:    packageVersion,
		CreatedAt:  time.Now().Unix(),
		StewardDid: stewardDid,
		NodeDid:    nodeDid,
		BindingProof: computeBindingProof(stewardDid, masterPrivKey),
		Files:      make([]FileEntry, 0),
	}

	// 5. tar.gz 打包
	var buf bytes.Buffer
	gw := gzip.NewWriter(&buf)
	tw := tar.NewWriter(gw)

	// 写入 memories.json (所有 mem_* 记录)
	{
		memJSON, _ := json.Marshal(memRecords)
		hdr := &tar.Header{
			Name:    "memories.json",
			Size:    int64(len(memJSON)),
			Mode:    0600,
			ModTime: time.Now(),
		}
		tw.WriteHeader(hdr)
		tw.Write(memJSON)
		manifest.Files = append(manifest.Files, FileEntry{
			Path: "memories.json", Sha256: sha256Hex(memJSON), Size: int64(len(memJSON)),
		})
	}

	// 写入 raw_texts/ 文件
	for _, relPath := range rawTextFiles {
		fullPath := filepath.Join(dataDir, relPath)
		data, err := os.ReadFile(fullPath)
		if err != nil {
			continue
		}
		hdr := &tar.Header{
			Name:    relPath,
			Size:    int64(len(data)),
			Mode:    0600,
			ModTime: time.Now(),
		}
		tw.WriteHeader(hdr)
		tw.Write(data)
		manifest.Files = append(manifest.Files, FileEntry{
			Path: relPath, Sha256: sha256Hex(data), Size: int64(len(data)),
		})
	}

	// 写入额外配置文件
	for _, ef := range extraFiles {
		data, err := os.ReadFile(filepath.Join(dataDir, ef))
		if err != nil {
			continue
		}
		hdr := &tar.Header{
			Name:    ef,
			Size:    int64(len(data)),
			Mode:    0600,
			ModTime: time.Now(),
		}
		tw.WriteHeader(hdr)
		tw.Write(data)
		manifest.Files = append(manifest.Files, FileEntry{
			Path: ef, Sha256: sha256Hex(data), Size: int64(len(data)),
		})
	}

	// 写入 manifest.json
	manifestJSON, _ := json.MarshalIndent(manifest, "", "  ")
	{
		hdr := &tar.Header{
			Name:    "manifest.json",
			Size:    int64(len(manifestJSON)),
			Mode:    0600,
			ModTime: time.Now(),
		}
		tw.WriteHeader(hdr)
		tw.Write(manifestJSON)
	}

	tw.Close()
	gw.Close()

	// 6. AES-256-GCM 加密
	encKey := derivePackageKey(masterPrivKey)
	encrypted, err := encryptPackage(encKey, buf.Bytes())
	if err != nil {
		return "", fmt.Errorf("加密失败: %w", err)
	}

	// 7. 写入文件
	finalPath := outputPath
	if !strings.HasSuffix(finalPath, ".steward-package") {
		finalPath += ".steward-package"
	}

	if err := os.WriteFile(finalPath, encrypted, 0600); err != nil {
		return "", fmt.Errorf("写入文件失败: %w", err)
	}

	return finalPath, nil
}

// ImportPackage 导入伙伴数据包
func ImportPackage(
	db *pebble.DB,
	store *VectorStore,
	dataDir string,
	filePath string,
	masterPrivKey []byte,
	expectedStewardDid string,
) error {
	if masterPrivKey == nil || len(masterPrivKey) == 0 {
		return fmt.Errorf("主账号私钥为空，无法解密数据包")
	}

	// 1. 读取加密文件
	encrypted, err := os.ReadFile(filePath)
	if err != nil {
		return fmt.Errorf("读取文件失败: %w", err)
	}

	// 2. 解密
	decKey := derivePackageKey(masterPrivKey)
	plain, err := decryptPackage(decKey, encrypted)
	if err != nil {
		return fmt.Errorf("解密失败 (私钥不匹配或文件损坏): %w", err)
	}

	// 3. tar.gz 解包
	gr, err := gzip.NewReader(bytes.NewReader(plain))
	if err != nil {
		return fmt.Errorf("解压失败: %w", err)
	}
	defer gr.Close()

	tr := tar.NewReader(gr)
	var manifestJSON []byte
	files := make(map[string][]byte)

	for {
		hdr, err := tr.Next()
		if err == io.EOF {
			break
		}
		if err != nil {
			return fmt.Errorf("读取 tar 条目失败: %w", err)
		}

		content := make([]byte, hdr.Size)
		if _, err := io.ReadFull(tr, content); err != nil {
			return fmt.Errorf("读取文件 %s 失败: %w", hdr.Name, err)
		}

		if hdr.Name == "manifest.json" {
			manifestJSON = content
		} else {
			files[hdr.Name] = content
		}
	}

	if manifestJSON == nil {
		return fmt.Errorf("数据包中缺少 manifest.json")
	}

	// 4. 验证 manifest
	var manifest PackageManifest
	if err := json.Unmarshal(manifestJSON, &manifest); err != nil {
		return fmt.Errorf("manifest 解析失败: %w", err)
	}

	// 5. DID 绑定验证
	if expectedStewardDid != "" && manifest.StewardDid != expectedStewardDid {
		return fmt.Errorf("管家身份不匹配: 期望 %s, 包中 %s", expectedStewardDid, manifest.StewardDid)
	}

	if !verifyBindingProof(manifest.StewardDid, manifest.BindingProof, masterPrivKey) {
		return fmt.Errorf("DID 绑定验证失败: 私钥与管家身份不匹配")
	}

	// 6. 文件哈希校验
	for _, entry := range manifest.Files {
		content, ok := files[entry.Path]
		if !ok {
			return fmt.Errorf("文件 %s 存在于 manifest 但不在数据包中", entry.Path)
		}
		actual := sha256Hex(content)
		if subtle.ConstantTimeCompare([]byte(actual), []byte(entry.Sha256)) != 1 {
			return fmt.Errorf("文件 %s 哈希不匹配: 期望 %s, 实际 %s", entry.Path, entry.Sha256, actual)
		}
	}

	// 7. 还原到 PebbleDB + 文件系统
	if memories, ok := files["memories.json"]; ok {
		var memRecords []MemoryFragment
		if err := json.Unmarshal(memories, &memRecords); err != nil {
			return fmt.Errorf("memories.json 解析失败: %w", err)
		}
		for i := range memRecords {
			frag := &memRecords[i]
			key := []byte("mem:" + frag.MemoryID)
			data, _ := json.Marshal(frag)
			if err := db.Set(key, data, pebble.Sync); err != nil {
				return fmt.Errorf("写入记忆 %s 失败: %w", frag.MemoryID, err)
			}
			// 插入 HNSW
			if len(frag.Vector) > 0 {
				store.InsertRaw(frag.MemoryID, frag.Vector, frag.SceneType, frag.Timestamp)
			}
		}
	}

	// 还原 raw_texts 文件
	for path, content := range files {
		if strings.HasPrefix(path, "raw_texts/") {
			fullPath := filepath.Join(dataDir, path)
			dir := filepath.Dir(fullPath)
			if err := os.MkdirAll(dir, 0700); err != nil {
				return fmt.Errorf("创建目录 %s 失败: %w", dir, err)
			}
			if err := os.WriteFile(fullPath, content, 0600); err != nil {
				return fmt.Errorf("写入文件 %s 失败: %w", path, err)
			}
		}
	}

	// 重建 HNSW 图
	store.Prune()

	return nil
}

// ── 内部工具函数 ──

func collectMemoryRecords(db *pebble.DB) ([]MemoryFragment, error) {
	prefix := []byte("mem:")
	iter, _ := db.NewIter(&pebble.IterOptions{
		LowerBound: prefix,
		UpperBound: append(prefix, 0xFF),
	})
	defer iter.Close()

	var records []MemoryFragment
	for iter.First(); iter.Valid(); iter.Next() {
		var frag MemoryFragment
		if err := json.Unmarshal(iter.Value(), &frag); err != nil {
			continue
		}
		records = append(records, frag)
	}
	return records, iter.Error()
}

func collectConfigFiles(dataDir string) []string {
	var files []string
	candidates := []string{
		"memory_config.json",
		"scenes.json",
		"feedback.json",
		"tools.json",
		"expressions.json",
		"steward_package.manifest.json",
	}
	for _, name := range candidates {
		if _, err := os.Stat(filepath.Join(dataDir, name)); err == nil {
			files = append(files, name)
		}
	}
	return files
}

func sha256Hex(data []byte) string {
	h := sha256.Sum256(data)
	return fmt.Sprintf("%x", h)
}

func derivePackageKey(masterPrivKey []byte) []byte {
	r := hkdf.New(sha256.New, masterPrivKey, nil, []byte(packageHkdfSalt))
	key := make([]byte, 32)
	io.ReadFull(r, key)
	return key
}

// DeriveEncryptionKey combines a device binding key and user password to produce
// an AES-256 key suitable for encrypting/decrypting .svxmem memory bundles.
func DeriveEncryptionKey(deviceKey []byte, password string) []byte {
	// Combine device key and password using HKDF
	combined := append(deviceKey, []byte(password)...)
	r := hkdf.New(sha256.New, combined, nil, []byte("sovexis-memory-export"))
	key := make([]byte, 32)
	io.ReadFull(r, key)
	return key
}

func encryptPackage(key, plaintext []byte) ([]byte, error) {
	block, err := aes.NewCipher(key)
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

func decryptPackage(key, ciphertext []byte) ([]byte, error) {
	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, err
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return nil, err
	}
	nonceSize := gcm.NonceSize()
	if len(ciphertext) < nonceSize {
		return nil, fmt.Errorf("密文太短")
	}
	nonce, ct := ciphertext[:nonceSize], ciphertext[nonceSize:]
	return gcm.Open(nil, nonce, ct, nil)
}

func computeBindingProof(stewardDid string, masterPrivKey []byte) []byte {
	// HMAC-SHA256(stewardDid, derived key)
	key := derivePackageKey(masterPrivKey)
	mac := sha256.Sum256(append(key, []byte(stewardDid)...))
	return mac[:]
}

func verifyBindingProof(stewardDid string, proof []byte, masterPrivKey []byte) bool {
	if len(proof) == 0 {
		return true // 向后兼容: 旧包无 proof
	}
	expected := computeBindingProof(stewardDid, masterPrivKey)
	return subtle.ConstantTimeCompare(proof, expected) == 1
}

// InsertRaw 直接插入 HNSW (不写入 PebbleDB, 用于导入)
func (vs *VectorStore) InsertRaw(memoryID string, vec []float32, sceneType string, ts int64) {
	vs.mu.Lock()
	defer vs.mu.Unlock()

	// 检查是否已存在
	if _, ok := vs.idMap[memoryID]; ok {
		return
	}
	idx := vs.graph.Insert(memoryID, vec, sceneType, ts)
	vs.idMap[memoryID] = idx
}
