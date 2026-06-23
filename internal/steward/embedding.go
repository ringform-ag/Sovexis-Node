// Package steward - 嵌入模型管理器
//
// 嵌入模型是记忆系统的强制依赖。不可用时记忆系统不启动。
// 生产路径不使用伪向量降级 — PseudoEmbedding 仅用于开发测试。
package steward

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"time"
)

// EmbeddingManager 嵌入模型管理器
type EmbeddingManager struct {
	httpClient *http.Client
	config     *MemoryConfig
}

// NewEmbeddingManager 创建嵌入模型管理器
func NewEmbeddingManager(_ string, config *MemoryConfig) *EmbeddingManager {
	return &EmbeddingManager{
		httpClient: &http.Client{Timeout: 30 * time.Second},
		config:     config,
	}
}

// CheckAvailability 检查嵌入模型是否可用
// 尝试调用 Ollama API，失败返回错误
func (em *EmbeddingManager) CheckAvailability() error {
	_, err := em.callOllamaEmbedding("test", em.config.CurrentModel)
	if err != nil {
		return fmt.Errorf("嵌入模型 %s 不可用: %w", em.config.CurrentModel, err)
	}
	return nil
}

// GenerateEmbedding 生成文本向量
// 必须依赖 Ollama embedding API，无降级
func (em *EmbeddingManager) GenerateEmbedding(text string) ([]float32, error) {
	return em.callOllamaEmbedding(text, em.config.CurrentModel)
}

// callOllamaEmbedding 调用 Ollama embedding API
func (em *EmbeddingManager) callOllamaEmbedding(text string, modelName string) ([]float32, error) {
	if modelName == "" {
		modelName = "bge-small-zh"
	}

	reqBody := map[string]interface{}{
		"model":  modelName,
		"prompt": text,
	}
	jsonBody, _ := json.Marshal(reqBody)

	resp, err := em.httpClient.Post(
		"http://localhost:11434/api/embeddings",
		"application/json",
		bytes.NewReader(jsonBody),
	)
	if err != nil {
		return nil, fmt.Errorf("Ollama 服务不可用 (localhost:11434): %w", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != 200 {
		return nil, fmt.Errorf("Ollama 返回 HTTP %d", resp.StatusCode)
	}

	var result struct {
		Embedding []float64 `json:"embedding"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&result); err != nil {
		return nil, fmt.Errorf("解析 embedding 响应失败: %w", err)
	}

	vec := make([]float32, len(result.Embedding))
	for i, v := range result.Embedding {
		vec[i] = float32(v)
	}
	return vec, nil
}

// SwitchModel 切换嵌入模型 (需重建索引)
func (em *EmbeddingManager) SwitchModel(modelName string) error {
	em.config.CurrentModel = modelName
	return nil
}

// ListAvailableModels 列出可用嵌入模型
func (em *EmbeddingManager) ListAvailableModels() []ModelInfo {
	var models []ModelInfo

	// 查询 Ollama 模型列表
	resp, err := em.httpClient.Get("http://localhost:11434/api/tags")
	if err == nil && resp.StatusCode == 200 {
		defer resp.Body.Close()
		var result struct {
			Models []struct {
				Name string `json:"name"`
				Size int64  `json:"size"`
			} `json:"models"`
		}
		if json.NewDecoder(resp.Body).Decode(&result) == nil {
			for _, m := range result.Models {
				name := strings.ToLower(m.Name)
				if strings.Contains(name, "embed") ||
					strings.Contains(name, "bge") ||
					strings.Contains(name, "all-") ||
					strings.Contains(name, "nomic") {
					models = append(models, ModelInfo{
						Name: m.Name,
						Size: m.Size,
						Type: "embedding",
					})
				}
			}
		}
	}

	// 默认模型始终列出
	models = append(models,
		ModelInfo{Name: "bge-small-zh", Size: 100 * 1024 * 1024, Type: "embedding", Lang: "zh"},
		ModelInfo{Name: "all-MiniLM-L6-v2", Size: 80 * 1024 * 1024, Type: "embedding", Lang: "en"},
	)
	return models
}
