package steward

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"
)

// ── Ollama API Integration ──
// Connects Node steward to a local Ollama instance for GGUF model inference.
// Ollama is the recommended deployment path: it handles GGUF loading, quantization,
// GPU acceleration, and model management. No CGo/llama.cpp build required.

const (
	ollamaBaseURL      = "http://localhost:11434"
	ollamaGeneratePath = "/api/generate"
	ollamaListPath     = "/api/tags"
	ollamaTimeout      = 120 * time.Second
)

// OllamaClient manages HTTP communication with a local Ollama server.
type OllamaClient struct {
	baseURL    string
	httpClient *http.Client
}

// NewOllamaClient creates an Ollama API client.
func NewOllamaClient() *OllamaClient {
	return &OllamaClient{
		baseURL: ollamaBaseURL,
		httpClient: &http.Client{
			Timeout: ollamaTimeout,
		},
	}
}

// IsAvailable checks if Ollama is running and reachable.
func (oc *OllamaClient) IsAvailable() bool {
	resp, err := oc.httpClient.Get(oc.baseURL + "/")
	if err != nil {
		return false
	}
	defer resp.Body.Close()
	return resp.StatusCode == 200
}

// GenerateRequest mirrors Ollama's /api/generate JSON schema.
type ollamaGenerateRequest struct {
	Model   string            `json:"model"`
	Prompt  string            `json:"prompt"`
	System  string            `json:"system,omitempty"`
	Stream  bool              `json:"stream"`
	Options map[string]interface{} `json:"options,omitempty"`
}

// GenerateResponse is the first (or only) response from Ollama /api/generate.
type ollamaGenerateResponse struct {
	Model     string `json:"model"`
	Response  string `json:"response"`
	Done      bool   `json:"done"`
	TotalDuration int64 `json:"total_duration,omitempty"`
}

// Generate sends a prompt to Ollama and returns the full response.
func (oc *OllamaClient) Generate(model, prompt, system string, temperature float64, maxTokens int) (string, error) {
	reqBody := ollamaGenerateRequest{
		Model:  model,
		Prompt: prompt,
		System: system,
		Stream: false,
		Options: map[string]interface{}{
			"temperature":  temperature,
			"num_predict":  maxTokens,
			"top_p":        0.9,
			"repeat_penalty": 1.1,
		},
	}

	payload, err := json.Marshal(reqBody)
	if err != nil {
		return "", fmt.Errorf("marshal ollama request: %w", err)
	}

	req, err := http.NewRequest("POST", oc.baseURL+ollamaGeneratePath, bytes.NewReader(payload))
	if err != nil {
		return "", fmt.Errorf("create ollama request: %w", err)
	}
	req.Header.Set("Content-Type", "application/json")

	resp, err := oc.httpClient.Do(req)
	if err != nil {
		return "", fmt.Errorf("ollama request failed: %w", err)
	}
	defer resp.Body.Close()

	body, err := io.ReadAll(resp.Body)
	if err != nil {
		return "", fmt.Errorf("read ollama response: %w", err)
	}

	var genResp ollamaGenerateResponse
	if err := json.Unmarshal(body, &genResp); err != nil {
		return "", fmt.Errorf("unmarshal ollama response: %w", err)
	}

	return strings.TrimSpace(genResp.Response), nil
}

// ListModels returns the models available in the local Ollama instance.
func (oc *OllamaClient) ListModels() ([]string, error) {
	resp, err := oc.httpClient.Get(oc.baseURL + ollamaListPath)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()

	var result struct {
		Models []struct {
			Name string `json:"name"`
		} `json:"models"`
	}
	body, _ := io.ReadAll(resp.Body)
	if err := json.Unmarshal(body, &result); err != nil {
		return nil, err
	}

	names := make([]string, len(result.Models))
	for i, m := range result.Models {
		names[i] = m.Name
	}
	return names, nil
}

// ── Build prompt with emoji + personality context ──

// BuildFullPrompt constructs the steward system + user prompt for inference.
func (mm *ModelManager) BuildFullPrompt(userMessage string) string {
	systemPrompt := mm.BuildSystemPrompt()

	// Append emoji usage guide if expressions are loaded
	systemPrompt += "\n\n回复时每句话可以自然带一个 emoji（不要每句都带），但不要解释你为什么使用它。"

	return fmt.Sprintf("<|system|>\n%s\n<|endoftext|>\n<|user|>\n%s\n<|endoftext|>\n<|assistant|>\n", systemPrompt, userMessage)
}

// TryOllama attempts inference via local Ollama, falling back to local engine.
func (mm *ModelManager) TryOllama(prompt string, params InferenceParams) (string, error) {
	mm.mu.Lock()
	defer mm.mu.Unlock()

	client := NewOllamaClient()
	if !client.IsAvailable() {
		return mm.inferLocal(prompt, params)
	}

	model := "qwen2.5:7b" // default; user can change in model config
	if mm.modelInfo.Name != "" && mm.modelInfo.Name != "unknown" {
		model = mm.modelInfo.Name
	}

	systemPrompt := mm.BuildSystemPrompt()
	result, err := client.Generate(model, prompt, systemPrompt, params.Temperature, params.MaxTokens)
	if err != nil {
		// Fall back to local on Ollama error
		return mm.inferLocal(prompt, params)
	}

	return result, nil
}
