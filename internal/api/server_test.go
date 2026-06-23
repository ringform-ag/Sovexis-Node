package api

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/sovexis/node/internal/discovery"
	"github.com/sovexis/node/internal/noise"
	"github.com/sovexis/node/internal/storage"
	"github.com/sovexis/node/internal/trust"
	"github.com/sovexis/node/internal/tss"
)

func setupTestServer(t *testing.T) (*Server, func()) {
	gin.SetMode(gin.TestMode)

	// 创建临时数据目录
	tmpDir, err := os.MkdirTemp("", "api-test-*")
	if err != nil {
		t.Fatalf("创建临时目录失败: %v", err)
	}

	// 初始化依赖
	noiseMgr, err := noise.NewSessionManager(tmpDir)
	if err != nil {
		os.RemoveAll(tmpDir)
		t.Fatalf("初始化 Noise 失败: %v", err)
	}

	storageProvider, err := storage.NewProvider(tmpDir)
	if err != nil {
		noiseMgr.Close()
		os.RemoveAll(tmpDir)
		t.Fatalf("初始化存储失败: %v", err)
	}

	signer := tss.NewSigner()
	scorer := trust.NewScorer()
	mdns := discovery.NewMdnsService()

	deps := &Dependencies{
		NoiseManager:   noiseMgr,
		Storage:        storageProvider,
		Signer:         signer,
		Scorer:         scorer,
		Discovery:      mdns,
		DataDir:        tmpDir,
	}

	server := NewServer(0, deps) // 端口 0 表示随机端口

	cleanup := func() {
		noiseMgr.Close()
		storageProvider.Close()
		mdns.Stop()
		os.RemoveAll(tmpDir)
	}

	return server, cleanup
}

func TestHealthz(t *testing.T) {
	server, cleanup := setupTestServer(t)
	defer cleanup()

	router := server.Router()

	req, _ := http.NewRequest("GET", "/healthz", nil)
	w := httptest.NewRecorder()
	router.ServeHTTP(w, req)

	if w.Code != http.StatusOK {
		t.Errorf("期望状态码 %d，实际 %d", http.StatusOK, w.Code)
	}

	var resp map[string]interface{}
	if err := json.Unmarshal(w.Body.Bytes(), &resp); err != nil {
		t.Fatalf("解析响应失败: %v", err)
	}

	if resp["status"] != "alive" {
		t.Errorf("期望 status=alive，实际 %v", resp["status"])
	}
}

func TestReadyz(t *testing.T) {
	server, cleanup := setupTestServer(t)
	defer cleanup()

	router := server.Router()

	req, _ := http.NewRequest("GET", "/readyz", nil)
	w := httptest.NewRecorder()
	router.ServeHTTP(w, req)

	if w.Code != http.StatusOK {
		t.Errorf("期望状态码 %d，实际 %d", http.StatusOK, w.Code)
	}
}

func TestTrustScore(t *testing.T) {
	server, cleanup := setupTestServer(t)
	defer cleanup()

	router := server.Router()

	// 获取未知节点评分（应返回默认评分）
	req, _ := http.NewRequest("GET", "/trust/score/unknown-node", nil)
	w := httptest.NewRecorder()
	router.ServeHTTP(w, req)

	if w.Code != http.StatusOK {
		t.Errorf("期望状态码 %d，实际 %d", http.StatusOK, w.Code)
	}

	var resp struct {
		NodeID string `json:"nodeID"`
		Score  int    `json:"score"`
		Level  string `json:"level"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &resp); err != nil {
		t.Fatalf("解析响应失败: %v", err)
	}

	if resp.Score != trust.InitialScore {
		t.Errorf("期望默认评分 %d，实际 %d", trust.InitialScore, resp.Score)
	}
	if resp.Level != "normal" {
		t.Errorf("期望级别 normal，实际 %s", resp.Level)
	}
}

func TestDiscoveryNodes(t *testing.T) {
	server, cleanup := setupTestServer(t)
	defer cleanup()

	router := server.Router()

	req, _ := http.NewRequest("GET", "/discovery/nodes", nil)
	w := httptest.NewRecorder()
	router.ServeHTTP(w, req)

	if w.Code != http.StatusOK {
		t.Errorf("期望状态码 %d，实际 %d", http.StatusOK, w.Code)
	}

	var resp map[string]interface{}
	if err := json.Unmarshal(w.Body.Bytes(), &resp); err != nil {
		t.Fatalf("解析响应失败: %v", err)
	}

	nodes, ok := resp["nodes"].([]interface{})
	if !ok {
		t.Fatal("nodes 应为数组")
	}
	if len(nodes) != 0 {
		t.Errorf("期望 0 个节点，实际 %d", len(nodes))
	}
}

func TestNoiseHandshake_InvalidRequest(t *testing.T) {
	server, cleanup := setupTestServer(t)
	defer cleanup()

	router := server.Router()

	// 发送无效请求
	req, _ := http.NewRequest("POST", "/noise/handshake", bytes.NewBufferString("invalid json"))
	req.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	router.ServeHTTP(w, req)

	if w.Code != http.StatusBadRequest {
		t.Errorf("期望状态码 %d，实际 %d", http.StatusBadRequest, w.Code)
	}
}

func TestNoiseHandshake_InvalidPublicKey(t *testing.T) {
	server, cleanup := setupTestServer(t)
	defer cleanup()

	router := server.Router()

	// 发送无效公钥
	body := `{"peerPublicKey": "not-a-valid-base64-or-not-32-bytes!"}`
	req, _ := http.NewRequest("POST", "/noise/handshake", bytes.NewBufferString(body))
	req.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	router.ServeHTTP(w, req)

	if w.Code != http.StatusBadRequest {
		t.Errorf("期望状态码 %d，实际 %d", http.StatusBadRequest, w.Code)
	}
}

func TestStorageStore_InvalidRequest(t *testing.T) {
	server, cleanup := setupTestServer(t)
	defer cleanup()

	router := server.Router()

	// 发送无效请求 - 此端点需要认证，所以返回 401
	req, _ := http.NewRequest("POST", "/storage/store", bytes.NewBufferString("invalid json"))
	req.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	router.ServeHTTP(w, req)

	// 需要认证返回 401
	if w.Code != http.StatusUnauthorized {
		t.Errorf("期望状态码 %d，实际 %d", http.StatusUnauthorized, w.Code)
	}
}

func TestStorageRetrieve_NotFound(t *testing.T) {
	server, cleanup := setupTestServer(t)
	defer cleanup()

	router := server.Router()

	// 此端点需要认证
	req, _ := http.NewRequest("GET", "/storage/retrieve/non-existent-shard", nil)
	w := httptest.NewRecorder()
	router.ServeHTTP(w, req)

	// 需要认证返回 401
	if w.Code != http.StatusUnauthorized {
		t.Errorf("期望状态码 %d，实际 %d", http.StatusUnauthorized, w.Code)
	}
}

func TestTSSKeygen_InvalidRequest(t *testing.T) {
	server, cleanup := setupTestServer(t)
	defer cleanup()

	router := server.Router()

	// 此端点需要认证
	req, _ := http.NewRequest("POST", "/tss/keygen", bytes.NewBufferString("invalid"))
	req.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	router.ServeHTTP(w, req)

	// 需要认证返回 401
	if w.Code != http.StatusUnauthorized {
		t.Errorf("期望状态码 %d，实际 %d", http.StatusUnauthorized, w.Code)
	}
}

func TestNulByteInShardID(t *testing.T) {
	server, cleanup := setupTestServer(t)
	defer cleanup()

	router := server.Router()

	// 测试空字节在 ShardID 参数中 - 这个在查询参数中会被处理
	req, _ := http.NewRequest("GET", "/storage/retrieve/shard%00id", nil)
	w := httptest.NewRecorder()
	router.ServeHTTP(w, req)

	// 由于 URL 编码，实际请求会成功但可能找不到数据
	// 这主要测试路由不会崩溃
	if w.Code == http.StatusInternalServerError {
		t.Error("服务器不应返回 500 错误")
	}
}
