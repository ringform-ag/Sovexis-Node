package steward

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/cockroachdb/pebble"
)

// ── Stewardship Store ──

const stewardshipBucket = "stewardship"

// StewardshipData holds the user's written instructions for the steward AI.
type StewardshipData struct {
	CorePrinciples  string `json:"core_principles"`  // 核心原则
	PrivacyBoundary string `json:"privacy_boundary"` // 隐私边界
	AutonomyScope   string `json:"autonomy_scope"`   // 自主权限
	IntegrityRules  string `json:"integrity_rules"`  // 诚信要求
	HomeFeel        string `json:"home_feel"`        // 家的感觉
	CreatedAt       int64  `json:"created_at"`
	UpdatedAt       int64  `json:"updated_at"`
}

// StewardshipStore manages stewardship data persistence.
type StewardshipStore struct {
	db *pebble.DB
}

// NewStewardshipStore creates a store backed by the steward manager's Pebble DB.
func NewStewardshipStore(db *pebble.DB) *StewardshipStore {
	return &StewardshipStore{db: db}
}

func (s *StewardshipStore) loadKey() []byte {
	return []byte(stewardshipBucket + "/current")
}

// LoadStewardship reads the current stewardship data.
func (s *StewardshipStore) LoadStewardship() (*StewardshipData, error) {
	val, closer, err := s.db.Get(s.loadKey())
	if err != nil {
		return nil, fmt.Errorf("stewardship not found")
	}
	defer closer.Close()

	var data StewardshipData
	if err := json.Unmarshal(val, &data); err != nil {
		return nil, fmt.Errorf("unmarshal stewardship: %w", err)
	}
	return &data, nil
}

// SaveStewardship persists stewardship data.
func (s *StewardshipStore) SaveStewardship(data StewardshipData) error {
	now := time.Now().Unix()
	if data.CreatedAt == 0 {
		data.CreatedAt = now
	}
	data.UpdatedAt = now

	val, _ := json.Marshal(data)
	return s.db.Set(s.loadKey(), val, pebble.Sync)
}

// DeleteStewardship removes stewardship data (used during hard reset).
func (s *StewardshipStore) DeleteStewardship() error {
	return s.db.Delete(s.loadKey(), pebble.Sync)
}

// ── Identity ──

const identityBucket = "steward_identity"

// StewardIdentity manages the steward AI's identity and node binding.
type StewardIdentity struct {
	db          *pebble.DB
	stewardDid  string
	nodeDid     string
	active      bool
}

// NewStewardIdentity creates an identity manager.
func NewStewardIdentity(db *pebble.DB) *StewardIdentity {
	si := &StewardIdentity{db: db}
	si.loadState()
	return si
}

func (si *StewardIdentity) loadState() {
	val, closer, err := si.db.Get([]byte(identityBucket + "/state"))
	if err != nil {
		return
	}
	defer closer.Close()

	var state struct {
		StewardDid string `json:"stewardDid"`
		NodeDid    string `json:"nodeDid"`
		Active     bool   `json:"active"`
	}
	if json.Unmarshal(val, &state) == nil {
		si.stewardDid = state.StewardDid
		si.nodeDid = state.NodeDid
		si.active = state.Active
	}
}

func (si *StewardIdentity) saveState() error {
	state := struct {
		StewardDid string `json:"stewardDid"`
		NodeDid    string `json:"nodeDid"`
		Active     bool   `json:"active"`
	}{si.stewardDid, si.nodeDid, si.active}
	val, _ := json.Marshal(state)
	return si.db.Set([]byte(identityBucket+"/state"), val, pebble.Sync)
}

// GetStewardDid returns the steward sub-account DID.
func (si *StewardIdentity) GetStewardDid() string { return si.stewardDid }

// SetStewardDid sets the steward DID (called after sub-account creation).
func (si *StewardIdentity) SetStewardDid(did string) error {
	si.stewardDid = did
	return si.saveState()
}

// BindToNode binds the steward identity to a node.
func (si *StewardIdentity) BindToNode(nodeDid string) error {
	si.nodeDid = nodeDid
	return si.saveState()
}

// UnbindFromNode clears the node binding.
func (si *StewardIdentity) UnbindFromNode() error {
	si.nodeDid = ""
	return si.saveState()
}

// IsActive returns whether the steward AI is activated.
func (si *StewardIdentity) IsActive() bool { return si.active }

// Activate marks the steward AI as active.
func (si *StewardIdentity) Activate() error {
	si.active = true
	return si.saveState()
}

// Deactivate marks the steward AI as inactive.
func (si *StewardIdentity) Deactivate() error {
	si.active = false
	return si.saveState()
}

// ── Directives Checker ──

// Rule is a compiled constraint rule extracted from stewardship text.
type Rule struct {
	Name        string `json:"name"`
	Description string `json:"description"`
	Category    string `json:"category"`    // amount / operation / privacy / integrity
	Value       string `json:"value"`       // e.g. "max_amount:1000"
	Active      bool   `json:"active"`
}

// ActionParams describes a steward action to be checked.
type ActionParams struct {
	ActionType string  `json:"actionType"` // "contract_accept", "payment", "data_access", "P2P_share"
	Amount     float64 `json:"amount,omitempty"`
	TargetDid  string  `json:"targetDid,omitempty"`
	DataField  string  `json:"dataField,omitempty"`
}

// DirectivesChecker validates steward actions against compiled rules.
type DirectivesChecker struct {
	store *StewardshipStore
	rules []Rule
}

// NewDirectivesChecker creates a checker and compiles rules from stewardship data.
func NewDirectivesChecker(store *StewardshipStore) *DirectivesChecker {
	dc := &DirectivesChecker{store: store}
	dc.compileFromStore()
	return dc
}

func (dc *DirectivesChecker) compileFromStore() {
	data, err := dc.store.LoadStewardship()
	if err != nil {
		dc.rules = dc.defaultRules()
		return
	}
	rules, err := dc.CompileDirectives(*data)
	if err != nil {
		dc.rules = dc.defaultRules()
		return
	}
	dc.rules = rules
}

func (dc *DirectivesChecker) defaultRules() []Rule {
	return []Rule{
		{Name: "max_amount", Description: "单笔操作最大金额", Category: "amount", Value: "1000", Active: true},
		{Name: "deny_unknown_contracts", Description: "拒绝未知来源的合约", Category: "operation", Value: "true", Active: true},
		{Name: "privacy_filter", Description: "默认隐私过滤", Category: "privacy", Value: "all", Active: true},
	}
}

// CompileDirectives extracts rules from natural language stewardship text.
// Current phase: template matching. Future: LLM interpretation.
func (dc *DirectivesChecker) CompileDirectives(data StewardshipData) ([]Rule, error) {
	rules := []Rule{
		{Name: "core_principles", Description: data.CorePrinciples, Category: "integrity", Value: "compiled", Active: true},
	}

	// Extract amount constraints from AutonomyScope
	if data.AutonomyScope != "" {
		if contains(data.AutonomyScope, "金额") || contains(data.AutonomyScope, "amount") {
			amount := extractAmount(data.AutonomyScope)
			if amount > 0 {
				rules = append(rules, Rule{
					Name: "max_transaction_amount", Description: "最大单笔交易金额",
					Category: "amount", Value: formatFloat(amount), Active: true,
				})
			}
		}
	}

	// Extract operation constraints
	if contains(data.AutonomyScope, "合约") || contains(data.AutonomyScope, "contract") {
		rules = append(rules, Rule{
			Name: "auto_contract_accept", Description: "自主接受合约权限",
			Category: "operation", Value: "require_confirmation", Active: true,
		})
	} else {
		rules = append(rules, Rule{
			Name: "auto_contract_accept", Description: "自主接受合约权限",
			Category: "operation", Value: "deny", Active: true,
		})
	}

	// Privacy filter
	if data.PrivacyBoundary != "" {
		rules = append(rules, Rule{
			Name: "privacy_boundary", Description: data.PrivacyBoundary,
			Category: "privacy", Value: "custom", Active: true,
		})
	}

	// Integrity rules
	if data.IntegrityRules != "" {
		rules = append(rules, Rule{
			Name: "integrity_rules", Description: data.IntegrityRules,
			Category: "integrity", Value: "compiled", Active: true,
		})
	}

	return rules, nil
}

// CheckAction validates if an action is permitted by current rules.
func (dc *DirectivesChecker) CheckAction(action ActionParams) (allowed bool, reason string) {
	for _, r := range dc.rules {
		if !r.Active {
			continue
		}
		switch r.Category {
		case "amount":
			if r.Name == "max_transaction_amount" && action.Amount > 0 {
				maxAmount := parseFloat(r.Value)
				if maxAmount > 0 && action.Amount > maxAmount {
					return false, fmt.Sprintf("金额 %.2f 超过上限 %.2f", action.Amount, maxAmount)
				}
			}
		case "operation":
			if r.Value == "deny" && action.ActionType == "contract_accept" {
				return false, "自 主接受合约已被禁止"
			}
			if r.Value == "require_confirmation" && action.ActionType == "contract_accept" {
				return false, "接受合约需 要用户确认"
			}
		case "privacy":
			if action.ActionType == "data_access" || action.ActionType == "P2P_share" {
				if r.Value == "all" || r.Value == "custom" {
					return false, "隐私边界不允许此操作"
				}
			}
		}
	}
	return true, ""
}

// ListRules returns all currently active rules.
func (s *DirectivesChecker) ListRules() []Rule { return s.rules }

// ReloadRules recompiles rules from the store.
func (dc *DirectivesChecker) ReloadRules() error {
	dc.compileFromStore()
	return nil
}

// ── Model Manager ──

// ModelInfo describes a loaded LLM or embedding model.
type ModelInfo struct {
	Path          string `json:"path"`
	Name          string `json:"name"`
	Parameters    string `json:"parameters"`
	Quantization  string `json:"quantization"`
	Loaded        bool   `json:"loaded"`
	LoadedAt      int64  `json:"loadedAt,omitempty"`
	Size          int64  `json:"size,omitempty"`            // file size (bytes)
	Type          string `json:"type,omitempty"`            // "llm" / "embedding"
	Lang          string `json:"lang,omitempty"`            // "zh" / "en"
	MmprojLoaded  bool   `json:"mmprojLoaded,omitempty"`    // multimodal projector loaded
	MmprojPath    string `json:"mmprojPath,omitempty"`      // multimodal projector file path
	NumLayers     int    `json:"numLayers,omitempty"`       // total transformer layers
	NumExperts    int    `json:"numExperts,omitempty"`      // MoE expert count (0 = dense model)
	ContextLength int    `json:"contextLength,omitempty"`   // native context length
}

// ModelManager manages local LLM loading and inference.
type ModelManager struct {
	mu          sync.Mutex
	modelPath   string
	loaded      bool
	modelInfo   ModelInfo
	model       interface{}      // llamaState (CGo builds only)
	params      InferenceParams  // P0-5: inference parameters
	sceneCls    *SceneClassifier   // ST-06a: scene classifier ref
	feedbackCol *FeedbackCollector // ST-06a: feedback collector ref
	distanceMgr *DistanceManager   // ST-06a: distance manager ref
	expressions []Expression       // ST-10c: expression library
	triggers    []ProactiveTrigger // ST-12: proactive triggers
	wsMgr       *WorkspaceManager  // ST-08a: auto-save to workspace
	personality *IdentityLayer     // ST-02a: personality config ref
	agentEngine *AgentEngine       // Agent workflow engine
}

// NewModelManager creates a model manager.
func NewModelManager() *ModelManager {
	return &ModelManager{
		params:      DefaultInferenceParams(),
		expressions: DefaultExpressions(),
		triggers:    DefaultTriggers(),
	}
}

// WireLearning hooks feedback, scene, and distance modules (ST-06a).
func (mm *ModelManager) WireLearning(sc *SceneClassifier, fc *FeedbackCollector, dm *DistanceManager) {
	mm.mu.Lock()
	defer mm.mu.Unlock()
	mm.sceneCls = sc
	mm.feedbackCol = fc
	mm.distanceMgr = dm
}

// WireWorkspace hooks workspace manager (ST-08a).
func (mm *ModelManager) WireWorkspace(wm *WorkspaceManager) {
	mm.mu.Lock()
	defer mm.mu.Unlock()
	mm.wsMgr = wm
}

// SetPersonality sets the steward personality config (ST-02a).
func (mm *ModelManager) SetPersonality(p *IdentityLayer) {
	mm.mu.Lock()
	defer mm.mu.Unlock()
	mm.personality = p
}

// SetAgentEngine wires the agent workflow engine.
func (mm *ModelManager) SetAgentEngine(ae *AgentEngine) {
	mm.mu.Lock()
	defer mm.mu.Unlock()
	mm.agentEngine = ae
}

// GetAgentEngine returns the wired agent engine, or nil.
func (mm *ModelManager) GetAgentEngine() *AgentEngine {
	mm.mu.Lock()
	defer mm.mu.Unlock()
	return mm.agentEngine
}

// InferWithPlanning first tries the agent engine for compound tasks,
// then falls back to standard inference. Also checks for scene questioning.
func (mm *ModelManager) InferWithPlanning(prompt string, temperature float64, maxTokens int) string {
	mm.mu.Lock()
	ae := mm.agentEngine
	questionsEnabled := IsAutoQuestioning()
	mm.mu.Unlock()

	var reply string

	if ae != nil {
		if r, isTask := ae.PlanAndExecute(prompt); isTask {
			reply = r
		}
	}

	if reply == "" {
		var err error
		reply, err = mm.Infer(prompt, temperature, maxTokens)
		if err != nil {
			return "推理失败: " + err.Error()
		}
	}

	// After reply is generated, check if we should add a scene question
	if questionsEnabled {
		if shouldAsk, questionText, _ := SuggestClassification(prompt); shouldAsk {
			reply += questionText
		}
	}

	// Detect if user reply is a scene classification feedback
	if isSceneFeedback(prompt) {
		feedbackReply := AutoClassifyWithFeedback(prompt)
		// Override with feedback acknowledgment instead of full inference
		reply = feedbackReply
	}

	return reply
}

// isSceneFeedback detects if a short user message is likely a scene classification response.
func isSceneFeedback(text string) bool {
	t := strings.TrimSpace(text)
	// Short responses are likely feedback
	if len([]rune(t)) <= 20 {
		lower := strings.ToLower(t)
		// Skip signals
		if lower == "不用记" || lower == "跳过" || strings.Contains(lower, "不用") || strings.Contains(lower, "别记") {
			return true
		}
		// Category label matches
		for _, label := range []string{"技术讨论", "sovexis", "学习成长", "日常生活", "情感交流"} {
			if strings.Contains(strings.ToLower(t), strings.ToLower(label)) {
				return true
			}
		}
	}
	return false
}

// BuildSystemPrompt generates the steward system prompt from personality config.
func (mm *ModelManager) BuildSystemPrompt() string {
	p := mm.personality
	base := ""
	if p == nil {
		base = "你是 Sovexis 管家，数字网络安全伙伴。请用简洁温暖的中文回答。"
	} else {
		addr := p.Addressing
		pers := p.Personality
		style := ""
		if pers.ReplyStyle >= 8 { style += "请回复尽量详细全面。" } else if pers.ReplyStyle <= 3 { style += "请回复尽量简洁精炼。" }
		if pers.EmotionTemp >= 8 { style += "语气要温暖亲切。" } else if pers.EmotionTemp <= 3 { style += "保持专业冷静的语气。" }
		if pers.HumorFreq >= 7 { style += "可以适当使用幽默。" }
		if pers.ThinkDepth >= 8 { style += "请深入思考后再回复。" }

		base = fmt.Sprintf("你是 %s，是%s的%s，角色是%s。", p.Name, p.Owner, p.Relationship, p.Role)
		if p.Narrative != "" { base += "\n" + p.Narrative }
		if addr.UserAddress != "" { base += fmt.Sprintf("\n称呼用户为「%s」，自称「%s」。", addr.UserAddress, addr.StewardAddress) }
		if style != "" { base += "\n" + style }
	}

	// ST-10c: emoji usage guide
	base += "\n\n你可以使用以下 emoji 来表达情绪（每句话最多一个，自然点缀，不要滥用）：\n"
	if mm.expressions != nil {
		used := make(map[string]bool)
		for _, e := range mm.expressions {
			if used[e.Scene] { continue }
			used[e.Scene] = true
			base += fmt.Sprintf("- %s：%s（%s）\n", e.Emoji, e.Scene, e.Meaning)
		}
	}
	return base
}

// LoadModel loads a GGUF model file.
func (mm *ModelManager) LoadModel(modelPath string) error {
	mm.mu.Lock()
	defer mm.mu.Unlock()

	if _, err := os.Stat(modelPath); os.IsNotExist(err) {
		return fmt.Errorf("model file not found: %s", modelPath)
	}

	// Extract metadata from filename and file system
	name := filepath.Base(modelPath)
	params, quant := parseGGUFName(name)
	var fileSize int64
	if fi, err := os.Stat(modelPath); err == nil {
		fileSize = fi.Size()
	}
	numLayers, numExperts, ctxLen := modelDefaults(params)

	mm.modelPath = modelPath
	mm.loaded = true
	mm.modelInfo = ModelInfo{
		Path:          modelPath,
		Name:          name,
		Parameters:    params,
		Quantization:  quant,
		Loaded:        true,
		LoadedAt:      time.Now().Unix(),
		Size:          fileSize,
		NumLayers:     numLayers,
		NumExperts:    numExperts,
		ContextLength: ctxLen,
	}
	return nil
}

// parseGGUFName extracts parameter count and quantization from GGUF filenames.
// e.g. "qwen2.5-7b-q4_k_m.gguf" → ("7B", "Q4_K_M")
func parseGGUFName(name string) (params, quant string) {
	name = strings.TrimSuffix(strings.ToLower(name), ".gguf")
	// Find quantization suffix: commonly q2_k, q3_k_m, q4_0, q4_k_m, q5_k_m, q6_k, q8_0, f16
	quantPatterns := []string{"q2_k", "q3_k_m", "q3_k_l", "q4_0", "q4_1", "q4_k_s", "q4_k_m", "q5_0", "q5_1", "q5_k_s", "q5_k_m", "q6_k", "q8_0", "f16", "f32"}
	for _, p := range quantPatterns {
		if idx := strings.Index(name, "-"+p); idx >= 0 {
			quant = strings.ToUpper(p)
			name = name[:idx]
			break
		}
		if idx := strings.LastIndex(name, p); idx >= 0 && idx > len(name)-len(p)-1 {
			quant = strings.ToUpper(p)
			name = name[:idx]
			break
		}
	}
	if quant == "" { quant = "FP16" }
	// Find parameter count: 7b, 13b, 35b, 70b, etc.
	for _, suffix := range []string{"b", "m"} {
		for i := len(name) - 1; i >= 0; i-- {
			if name[i] >= '0' && name[i] <= '9' {
				j := i
				for j > 0 && (name[j-1] >= '0' && name[j-1] <= '9' || name[j-1] == '.') { j-- }
				numStr := name[j:i+1]
				if strings.HasSuffix(name[i+1:], suffix) || i+1 == len(name) {
					if f, err := strconv.ParseFloat(numStr, 64); err == nil {
						if suffix == "m" { f /= 1000 }
						params = fmt.Sprintf("%.1fB", f)
						return
					}
				}
				break
			}
		}
	}
	if params == "" { params = "7B" }
	return
}

// modelDefaults returns sensible NumLayers/NumExperts/ContextLength for known parameter sizes.
func modelDefaults(params string) (numLayers, numExperts, ctxLen int) {
	switch {
	case strings.Contains(params, "70"): numLayers, numExperts, ctxLen = 80, 0, 32768
	case strings.Contains(params, "35"): numLayers, numExperts, ctxLen = 60, 64, 32768
	case strings.Contains(params, "13"): numLayers, numExperts, ctxLen = 40, 0, 32768
	case strings.Contains(params, "7"):  numLayers, numExperts, ctxLen = 32, 0, 32768
	case strings.Contains(params, "3"):  numLayers, numExperts, ctxLen = 28, 0, 4096
	case strings.Contains(params, "1"):  numLayers, numExperts, ctxLen = 24, 0, 4096
	default:                                numLayers, numExperts, ctxLen = 32, 0, 32768
	}
	return
}

// Infer runs inference on the loaded model.
// Fallback chain: llama.cpp → Ollama → keyword matching.
func (mm *ModelManager) Infer(prompt string, temperature float64, maxTokens int) (string, error) {
	mm.mu.Lock()
	params := mm.params
	loaded := mm.loaded
	mm.mu.Unlock()

	if temperature > 0 { params.Temperature = temperature }
	if maxTokens > 0 { params.MaxTokens = maxTokens }

	// 1. Sovereign: llama.cpp direct GGUF (build tag: llama)
	if loaded {
		if result, ok := mm.tryLLama(prompt, params); ok && result != "" {
			return result, nil
		}
	}

	// 2. Fallback: Ollama HTTP bridge (if installed)
	result, ollamaErr := mm.TryOllama(prompt, params)
	if ollamaErr == nil && result != "" && !strings.Contains(result, "lightweight") {
		return result, nil
	}

	// 3. Last resort: keyword matching engine
	return mm.inferLocal(prompt, params)
}

// UnloadModel unloads the model and frees memory.
func (mm *ModelManager) UnloadModel() error {
	mm.mu.Lock()
	defer mm.mu.Unlock()

	mm.loaded = false
	mm.modelInfo = ModelInfo{}
	mm.model = nil
	return nil
}

// SetInferenceParams updates inference parameters at runtime.
func (mm *ModelManager) SetInferenceParams(p InferenceParams) {
	mm.mu.Lock()
	defer mm.mu.Unlock()
	mm.params = p
}

// GetInferenceParams returns current inference parameters.
func (mm *ModelManager) GetInferenceParams() InferenceParams {
	mm.mu.Lock()
	defer mm.mu.Unlock()
	return mm.params
}

// GetModelInfo returns current model information.
func (mm *ModelManager) GetModelInfo() ModelInfo {
	return mm.modelInfo
}

// GenerateStream generates tokens one by one, calling the callback for each.
// It tries Ollama streaming first, then falls back to local token-by-token generation.
func (mm *ModelManager) GenerateStream(prompt string, callback func(token string)) error {
	mm.mu.Lock()
	params := mm.params
	loaded := mm.loaded
	mm.mu.Unlock()

	systemPrompt := mm.BuildSystemPrompt()
	fullPrompt := mm.BuildFullPrompt(prompt)

	// 1. Try Ollama streaming
	client := NewOllamaClient()
	if client.IsAvailable() {
		model := "qwen2.5:7b"
		if mm.modelInfo.Name != "" && mm.modelInfo.Name != "unknown" {
			model = mm.modelInfo.Name
		}
		err := client.GenerateStream(model, fullPrompt, systemPrompt, params.Temperature, params.MaxTokens, callback)
		if err == nil {
			return nil
		}
	}

	// 2. Fallback: generate via Infer and emit as single token
	if loaded {
		if result, ok := mm.tryLLama(prompt, params); ok && result != "" {
			callback(result)
			return nil
		}
	}

	// 3. Last resort: local keyword engine
	result, err := mm.inferLocal(prompt, params)
	if err != nil {
		return fmt.Errorf("stream generation failed: %w", err)
	}
	callback(result)
	return nil
}

// ── Helpers ──

func contains(s, substr string) bool {
	return len(s) > 0 && len(substr) > 0 &&
		(s == substr || indexOf(s, substr) >= 0)
}

func indexOf(s, substr string) int {
	for i := 0; i <= len(s)-len(substr); i++ {
		if s[i:i+len(substr)] == substr {
			return i
		}
	}
	return -1
}

func extractAmount(s string) float64 {
	// Simple extraction: find "100" in "金额上限100" etc.
	var result float64
	for i := 0; i < len(s); i++ {
		if s[i] >= '0' && s[i] <= '9' {
			for j := i; j < len(s) && s[j] >= '0' && s[j] <= '9'; j++ {
				result = result*10 + float64(s[j]-'0')
			}
			return result
		}
	}
	return 0
}

func formatFloat(f float64) string {
	if f == float64(int64(f)) {
		return fmt.Sprintf("%.0f", f)
	}
	return fmt.Sprintf("%.2f", f)
}

func parseFloat(s string) float64 {
	var f float64
	fmt.Sscanf(s, "%f", &f)
	return f
}

var _ = filepath.Join

// ── Steward Status ──

// StatusSummary provides a high-level status of the steward AI.
type StatusSummary struct {
	Active          bool   `json:"active"`
	StewardDid      string `json:"stewardDid,omitempty"`
	ModelName       string `json:"modelName,omitempty"`
	ModelLoaded     bool   `json:"modelLoaded"`
	HasPersona      bool   `json:"hasPersona"`
	InVerification  bool   `json:"inVerification"`
	StewardshipLastUpdate int64 `json:"stewardshipLastUpdate,omitempty"`
}
