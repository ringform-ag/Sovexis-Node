package steward

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"log"
	"net/http"
	"strings"
	"sync"
	"time"
)

// ── Task Plan Data Structures ──

// TaskStatus represents the lifecycle state of a task plan.
type TaskStatus string

const (
	TaskPending    TaskStatus = "pending"
	TaskRunning    TaskStatus = "running"
	TaskPaused     TaskStatus = "paused"
	TaskCompleted  TaskStatus = "completed"
	TaskFailed     TaskStatus = "failed"
	TaskCancelled  TaskStatus = "cancelled"
	TaskWaitingConfirm TaskStatus = "waiting_confirm"
)

// StepStatus represents the state of a single step.
type StepStatus string

const (
	StepPending   StepStatus = "pending"
	StepRunning   StepStatus = "running"
	StepCompleted StepStatus = "completed"
	StepFailed    StepStatus = "failed"
	StepSkipped   StepStatus = "skipped"
	StepCancelled StepStatus = "cancelled"
)

// FailStrategy defines what to do when a step fails.
type FailStrategy string

const (
	FailAbort  FailStrategy = "abort"
	FailRetry  FailStrategy = "retry"
	FailSkip   FailStrategy = "skip"
)

// TaskStep represents a single execution step within a task plan.
type TaskStep struct {
	StepNumber       int                    `json:"step_number"`
	Description      string                 `json:"description"`
	ToolName         string                 `json:"tool_name"`
	ToolParams       map[string]interface{} `json:"tool_params"`
	RequireConfirm   bool                   `json:"require_confirmation"`
	Status           StepStatus             `json:"status"`
	Result           string                 `json:"result,omitempty"`
	Error            string                 `json:"error,omitempty"`
	FailStrategy     FailStrategy           `json:"fail_strategy,omitempty"`
	StartedAt        *time.Time             `json:"started_at,omitempty"`
	CompletedAt      *time.Time             `json:"completed_at,omitempty"`
}

// TaskPlan represents a full execution plan for a compound task.
type TaskPlan struct {
	TaskID          string      `json:"task_id"`
	TaskDescription string      `json:"task_description"`
	Steps           []TaskStep  `json:"steps"`
	CurrentStep     int         `json:"current_step"`
	Status          TaskStatus  `json:"status"`
	CreatedAt       time.Time   `json:"created_at"`
	UpdatedAt       time.Time   `json:"updated_at"`
	ResultSummary   string      `json:"result_summary,omitempty"`
}

// AgentConfig holds user-configurable agent settings.
type AgentConfig struct {
	AutoExecute   bool     `json:"auto_execute"`   // enable auto-execution for non-confirmation steps
	ConfirmTypes  []string `json:"confirm_types"`  // types that require confirmation: payment, contract, binding, config
	TimeoutMin    int      `json:"timeout_min"`    // task timeout in minutes, default 30
	MaxConcurrent int      `json:"max_concurrent"` // max concurrent tasks, default 1
}

// DefaultAgentConfig returns safe defaults.
func DefaultAgentConfig() AgentConfig {
	return AgentConfig{
		AutoExecute:   false,
		ConfirmTypes:  []string{"payment", "contract", "binding", "config"},
		TimeoutMin:    30,
		MaxConcurrent: 1,
	}
}

// AgentEngine manages agent task plans, execution, and lifecycle.
type AgentEngine struct {
	mu            sync.RWMutex
	activePlan    *TaskPlan
	history       []*TaskPlan         // last 10 completed/failed/cancelled
	config        AgentConfig
	modelMgr      *ModelManager
	toolRegistry  *ToolRegistry
	pushProgress  func(taskID, desc string, currentStep, totalSteps int, stepDesc, status string)

	// Constitution engine: gate every step through CONST-001..CONST-013
	constitution *ConstitutionEngine

	// MCP client pool: STDIO tool servers
	mcpClients map[string]*MCPClient

	// Local tool executor: function reference for in-process tool dispatch
	localExecutor func(toolName string, params map[string]interface{}) (string, error)

	// Constitution blocked callback: invoked when a rule blocks an action
	onBlocked func(ruleID, reason, toolName string)
}

// NewAgentEngine creates an agent engine.
func NewAgentEngine(mm *ModelManager, tr *ToolRegistry) *AgentEngine {
	return &AgentEngine{
		history:      make([]*TaskPlan, 0, 10),
		config:       DefaultAgentConfig(),
		modelMgr:     mm,
		toolRegistry: tr,
		constitution: NewConstitution(),
		mcpClients:   make(map[string]*MCPClient),
	}
}

// SetProgressPusher sets the WebSocket progress callback.
func (ae *AgentEngine) SetProgressPusher(fn func(taskID, desc string, currentStep, totalSteps int, stepDesc, status string)) {
	ae.mu.Lock()
	defer ae.mu.Unlock()
	ae.pushProgress = fn
}

// SetConfig updates agent configuration.
func (ae *AgentEngine) SetConfig(cfg AgentConfig) {
	ae.mu.Lock()
	defer ae.mu.Unlock()
	ae.config = cfg
}

// GetConfig returns current agent configuration.
func (ae *AgentEngine) GetConfig() AgentConfig {
	ae.mu.RLock()
	defer ae.mu.RUnlock()
	return ae.config
}

// Constitution returns the constitution engine.
func (ae *AgentEngine) Constitution() *ConstitutionEngine {
	ae.mu.RLock()
	defer ae.mu.RUnlock()
	return ae.constitution
}

// SetConstitutionBlockedCallback sets the callback invoked when a rule blocks an action.
func (ae *AgentEngine) SetConstitutionBlockedCallback(fn func(ruleID, reason, toolName string)) {
	ae.mu.Lock()
	defer ae.mu.Unlock()
	ae.onBlocked = fn
}

// SetLocalToolExecutor sets the in-process tool execution function.
func (ae *AgentEngine) SetLocalToolExecutor(fn func(toolName string, params map[string]interface{}) (string, error)) {
	ae.mu.Lock()
	defer ae.mu.Unlock()
	ae.localExecutor = fn
}

// AddMCPClient registers an MCP STDIO client.
func (ae *AgentEngine) AddMCPClient(client *MCPClient) {
	ae.mu.Lock()
	defer ae.mu.Unlock()
	ae.mcpClients[client.Name()] = client
}

// GetMCPClient retrieves a registered MCP client by name.
func (ae *AgentEngine) GetMCPClient(name string) *MCPClient {
	ae.mu.RLock()
	defer ae.mu.RUnlock()
	return ae.mcpClients[name]
}

// GetActivePlan returns the currently executing task plan, or nil.
func (ae *AgentEngine) GetActivePlan() *TaskPlan {
	ae.mu.RLock()
	defer ae.mu.RUnlock()
	return ae.activePlan
}

// GetHistory returns recent task history (up to 10).
func (ae *AgentEngine) GetHistory() []*TaskPlan {
	ae.mu.RLock()
	defer ae.mu.RUnlock()
	h := make([]*TaskPlan, len(ae.history))
	copy(h, ae.history)
	return h
}

// ── Plan + Execute Pipeline ──

// planPrompt returns the system prompt fragment for task planning.
func (ae *AgentEngine) planPrompt() string {
	tools := ae.toolRegistry.ListEnabled()
	var toolList strings.Builder
	for _, t := range tools {
		toolList.WriteString(fmt.Sprintf("- %s: %s\n", t.Name, t.Description))
	}
	return fmt.Sprintf(`

可用工具列表：
%s

如果用户的消息包含一个可拆解为多个步骤的复合任务，请先输出一个JSON格式的执行计划。格式如下：
{"plan":{"task_description":"任务描述","steps":[{"step_number":1,"description":"步骤描述","tool_name":"工具名","tool_params":{},"require_confirmation":false,"fail_strategy":"abort"}]}}

如果任务无法拆解或不需要拆解（如单步查询或闲聊），直接正常回复，不要输出JSON。

示例：用户说"帮我管理存储合约"，可拆解为查询合约→检查信用评分→分析风险→汇总报告。
`, toolList.String())
}

// PlanAndExecute tries to parse a plan from the user message, and if found, executes it.
// Returns (finalReply, isTaskExecuted).
func (ae *AgentEngine) PlanAndExecute(userMessage string) (string, bool) {
	// Step 1: ask the model to plan
	planPrompt := ae.planPrompt()
	fullPrompt := planPrompt + "\n\n用户消息: " + userMessage

	reply, err := ae.modelMgr.Infer(fullPrompt, 0.3, 1024)
	if err != nil || reply == "" {
		return "", false
	}

	// Step 2: try to extract a JSON plan from the reply
	plan := ae.extractPlan(reply)
	if plan == nil {
		// No plan found — this is a normal chat response
		return reply, false
	}

	// Step 3: validate and execute
	if len(plan.Steps) == 0 {
		return reply, false
	}

	// Check concurrent limit
	ae.mu.Lock()
	if ae.config.MaxConcurrent == 1 && ae.activePlan != nil && ae.activePlan.Status == TaskRunning {
		ae.mu.Unlock()
		return "当前有任务正在执行中，请等待完成后再提交新任务。", false
	}
	ae.activePlan = plan
	plan.Status = TaskRunning
	ae.mu.Unlock()

	// Execute
	finalReply := ae.executePlan(plan)

	// Archive to history
	ae.mu.Lock()
	ae.history = append([]*TaskPlan{plan}, ae.history...)
	if len(ae.history) > 10 {
		ae.history = ae.history[:10]
	}
	ae.activePlan = nil
	ae.mu.Unlock()

	return finalReply, true
}

// extractPlan tries to find and parse a JSON plan from the model's reply.
func (ae *AgentEngine) extractPlan(reply string) *TaskPlan {
	// Look for JSON block
	jsonStr := extractJSONBlock(reply)
	if jsonStr == "" {
		return nil
	}

	var wrapper struct {
		Plan struct {
			TaskDescription string                   `json:"task_description"`
			Steps           []map[string]interface{} `json:"steps"`
		} `json:"plan"`
	}
	if err := json.Unmarshal([]byte(jsonStr), &wrapper); err != nil {
		return nil
	}
	if len(wrapper.Plan.Steps) == 0 {
		return nil
	}

	plan := &TaskPlan{
		TaskID:          fmt.Sprintf("task_%d", time.Now().UnixNano()),
		TaskDescription: wrapper.Plan.TaskDescription,
		CurrentStep:     0,
		Status:          TaskPending,
		CreatedAt:       time.Now(),
		UpdatedAt:       time.Now(),
	}

	for _, s := range wrapper.Plan.Steps {
		sn, _ := s["step_number"].(float64)
		desc, _ := s["description"].(string)
		toolName, _ := s["tool_name"].(string)
		params, _ := s["tool_params"].(map[string]interface{})
		needConfirm, _ := s["require_confirmation"].(bool)
		fsStr, _ := s["fail_strategy"].(string)
		if params == nil {
			params = make(map[string]interface{})
		}

		fs := FailAbort
		switch fsStr {
		case "retry": fs = FailRetry
		case "skip":  fs = FailSkip
		}

		plan.Steps = append(plan.Steps, TaskStep{
			StepNumber:     int(sn),
			Description:    desc,
			ToolName:       toolName,
			ToolParams:     params,
			RequireConfirm: needConfirm,
			Status:         StepPending,
			FailStrategy:   fs,
		})
	}
	return plan
}

// executePlan runs all steps of the plan sequentially.
func (ae *AgentEngine) executePlan(plan *TaskPlan) string {
	var summaryLines []string
	totalSteps := len(plan.Steps)

	for i := range plan.Steps {
		step := &plan.Steps[i]
		ae.mu.RLock()
		cfg := ae.config
		push := ae.pushProgress
		ae.mu.RUnlock()

		// Check for pause request
		ae.mu.RLock()
		status := plan.Status
		ae.mu.RUnlock()
		if status == TaskPaused || status == TaskCancelled {
			summaryLines = append(summaryLines, fmt.Sprintf("⚡ 任务已%s", string(status)))
			break
		}

		// Check timeout
		if cfg.TimeoutMin > 0 && time.Since(plan.CreatedAt) > time.Duration(cfg.TimeoutMin)*time.Minute {
			plan.Status = TaskPaused
			summaryLines = append(summaryLines, "⏰ 任务超时，已自动暂停")
			break
		}

		// Push progress update
		plan.CurrentStep = i
		ae.mu.Lock()
		plan.UpdatedAt = time.Now()
		if step.Status == StepPending {
			step.Status = StepRunning
			now := time.Now()
			step.StartedAt = &now
		}
		ae.mu.Unlock()

		if push != nil {
			push(plan.TaskID, plan.TaskDescription, plan.CurrentStep+1, totalSteps, step.Description, "running")
		}

		// Check if auto-execute is disabled and step needs confirmation
		needConfirm := step.RequireConfirm
		if !needConfirm {
			// Check against confirm_types
			for _, ct := range cfg.ConfirmTypes {
				if ct == "payment" && containsAny(step.ToolName, "payment", "ledger") {
					needConfirm = true; break
				}
				if ct == "contract" && containsAny(step.ToolName, "contract", "staking") {
					needConfirm = true; break
				}
				if ct == "binding" && containsAny(step.ToolName, "binding", "bind") {
					needConfirm = true; break
				}
				if ct == "config" && containsAny(step.ToolName, "config", "setting", "personality") {
					needConfirm = true; break
				}
			}
		}

		// Constitution check: gate through CONST rules before executing
		ae.mu.RLock()
		constitution := ae.constitution
		onBlocked := ae.onBlocked
		ae.mu.RUnlock()
		if constitution != nil {
			category := mapToolToCategory(step.ToolName)
			result := constitution.Check(category, step.Description)
			if !result.Allowed {
				step.Status = StepFailed
				step.Error = result.Reason
				if onBlocked != nil {
					onBlocked(result.RuleID, result.Reason, step.ToolName)
				}
				summaryLines = append(summaryLines, fmt.Sprintf("BLOCKED [%d/%d] %s — %s (%s)", step.StepNumber, totalSteps, step.Description, result.Reason, result.RuleID))
				plan.Status = TaskFailed
				return strings.Join(summaryLines, "\n")
			}
			if result.Layer == "soft" {
				summaryLines = append(summaryLines, fmt.Sprintf("SOFT-WARN [%d/%d] %s — %s (%s)", step.StepNumber, totalSteps, step.Description, result.Reason, result.RuleID))
			}
		}

		if needConfirm && !cfg.AutoExecute {
			plan.Status = TaskWaitingConfirm
			step.Status = StepPending
			summaryLines = append(summaryLines, fmt.Sprintf("⏳ [%d/%d] %s — 等待用户确认", step.StepNumber, totalSteps, step.Description))
			return strings.Join(summaryLines, "\n")
		}

		// Execute the step
		result, execErr := ae.executeStep(step)
		if execErr != nil {
			log.Printf("[Agent] step %d failed: %v", step.StepNumber, execErr)
			step.Error = execErr.Error()
			switch step.FailStrategy {
			case FailSkip:
				step.Status = StepSkipped
				summaryLines = append(summaryLines, fmt.Sprintf("⊘ [%d/%d] %s — 已跳过 (%v)", step.StepNumber, totalSteps, step.Description, execErr))
				continue
			case FailRetry:
				result2, err2 := ae.executeStep(step)
				if err2 != nil {
					step.Status = StepFailed
					step.Result = result2
					plan.Status = TaskFailed
					summaryLines = append(summaryLines, fmt.Sprintf("✗ [%d/%d] %s — 重试后仍失败", step.StepNumber, totalSteps, step.Description))
					return strings.Join(summaryLines, "\n")
				}
				result = result2
			default: // FailAbort
				step.Status = StepFailed
				plan.Status = TaskFailed
				summaryLines = append(summaryLines, fmt.Sprintf("✗ [%d/%d] %s — 失败，任务中止", step.StepNumber, totalSteps, step.Description))
				return strings.Join(summaryLines, "\n")
			}
		}

		// Success
		now := time.Now()
		step.Status = StepCompleted
		step.Result = result
		step.CompletedAt = &now
		summaryLines = append(summaryLines, fmt.Sprintf("✓ [%d/%d] %s", step.StepNumber, totalSteps, step.Description))

		if push != nil {
			push(plan.TaskID, plan.TaskDescription, plan.CurrentStep+1, totalSteps, step.Description, "completed")
		}
	}

	if plan.Status != TaskFailed && plan.Status != TaskPaused && plan.Status != TaskCancelled && plan.Status != TaskWaitingConfirm {
		plan.Status = TaskCompleted
	}

	// Build final summary
	header := fmt.Sprintf("任务「%s」执行完成\n", plan.TaskDescription)
	header += "━━━━━━━━━━━━━━━━\n"
	for _, l := range summaryLines {
		header += l + "\n"
	}
	header += "━━━━━━━━━━━━━━━━"
	plan.ResultSummary = header
	return header
}

// executeStep simulates executing a single tool step.
// In production this would call HTTP endpoints; here we produce a meaningful stub result.
func (ae *AgentEngine) executeStep(step *TaskStep) (string, error) {
	tool := ae.toolRegistry.Get(step.ToolName)
	if tool == nil {
		return "", fmt.Errorf("工具 %s 未注册", step.ToolName)
	}
	// "安装即启用，卸载即移除" — 无禁用状态

	// 1. Try local executor first (in-process dispatch)
	ae.mu.RLock()
	localExec := ae.localExecutor
	ae.mu.RUnlock()
	if localExec != nil {
		if result, err := localExec(step.ToolName, step.ToolParams); err == nil {
			return result, nil
		}
	}

	// 2. Try MCP client dispatch
	ae.mu.RLock()
	mcpClients := ae.mcpClients
	ae.mu.RUnlock()
	for _, mcp := range mcpClients {
		if !mcp.IsRunning() {
			continue
		}
		tools, err := mcp.ListTools()
		if err != nil {
			continue
		}
		for _, mt := range tools {
			if mt.Name == step.ToolName {
				raw, err := mcp.CallTool(step.ToolName, step.ToolParams)
				if err != nil {
					return "", fmt.Errorf("MCP tool %s error: %w", step.ToolName, err)
				}
				return string(raw), nil
			}
		}
	}

	// 3. Fallback: HTTP endpoint
	if tool.APIEndpoint != "" {
		return ae.executeToolHTTP(tool, step.ToolParams)
	}

	// 无 API 端点的工具返回有意义占位
	return fmt.Sprintf("[%s] 工具已就绪，等待外部服务配置: %s", tool.DisplayName, tool.Name), nil
}

// mapToolToCategory maps a tool name to a constitution category.
func mapToolToCategory(toolName string) string {
	switch {
	case containsAny(toolName, "payment", "ledger", "balance"):
		return "payment"
	case containsAny(toolName, "contract", "staking"):
		return "contract"
	case containsAny(toolName, "binding", "bind"):
		return "binding"
	case containsAny(toolName, "config", "setting", "personality"):
		return "autonomy"
	case containsAny(toolName, "memory", "history", "data"):
		return "privacy"
	case containsAny(toolName, "p2p", "peer", "network"):
		return "security"
	default:
		return "autonomy"
	}
}

// executeToolHTTP 通过 HTTP 调用工具注册的 API 端点。
func (ae *AgentEngine) executeToolHTTP(tool *ToolDef, params map[string]interface{}) (string, error) {
	var reqBody []byte
	var err error
	if len(params) > 0 {
		reqBody, err = json.Marshal(params)
		if err != nil {
			return "", fmt.Errorf("序列化工具参数失败: %w", err)
		}
	}

	method := tool.APIMethod
	if method == "" { method = "GET" }

	req, err := http.NewRequest(method, tool.APIEndpoint, bytes.NewReader(reqBody))
	if err != nil {
		return "", fmt.Errorf("创建HTTP请求失败: %w", err)
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("User-Agent", "Sovexis-Steward/1.0")

	client := &http.Client{Timeout: 30 * time.Second}
	resp, err := client.Do(req)
	if err != nil {
		return "", fmt.Errorf("工具执行请求失败 [%s]: %w", tool.Name, err)
	}
	defer resp.Body.Close()

	respBody, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20)) // 1MB limit
	if resp.StatusCode >= 400 {
		return "", fmt.Errorf("工具 %s 返回错误 HTTP %d: %s", tool.Name, resp.StatusCode, string(respBody))
	}

	result := string(respBody)
	if result == "" {
		result = fmt.Sprintf("[%s] 执行成功 (无返回内容)", tool.DisplayName)
	}
	log.Printf("[Agent] tool=%s status=%d", tool.Name, resp.StatusCode)
	return result, nil
}

// ── Lifecycle ──

// PausePlan pauses the currently running task plan.
func (ae *AgentEngine) PausePlan() string {
	ae.mu.Lock()
	defer ae.mu.Unlock()
	if ae.activePlan == nil {
		return "没有正在执行的任务"
	}
	ae.activePlan.Status = TaskPaused
	ae.activePlan.UpdatedAt = time.Now()
	return "任务已暂停"
}

// ResumePlan resumes a paused task plan.
func (ae *AgentEngine) ResumePlan() string {
	ae.mu.Lock()
	defer ae.mu.Unlock()
	if ae.activePlan == nil {
		return "没有可恢复的任务"
	}
	if ae.activePlan.Status != TaskPaused {
		return fmt.Sprintf("任务状态为 %s，无法恢复", ae.activePlan.Status)
	}
	ae.activePlan.Status = TaskRunning
	ae.activePlan.UpdatedAt = time.Now()

	// Resume execution from current step
	plan := ae.activePlan
	ae.mu.Unlock()

	result := ae.executePlan(plan)
	ae.mu.Lock()
	ae.history = append([]*TaskPlan{plan}, ae.history...)
	if len(ae.history) > 10 {
		ae.history = ae.history[:10]
	}
	ae.activePlan = nil
	ae.mu.Unlock()
	return result
}

// CancelPlan cancels the currently running task plan.
func (ae *AgentEngine) CancelPlan() string {
	ae.mu.Lock()
	defer ae.mu.Unlock()
	if ae.activePlan == nil {
		return "没有可取消的任务"
	}
	ae.activePlan.Status = TaskCancelled
	// Mark all pending steps as cancelled
	for i := range ae.activePlan.Steps {
		if ae.activePlan.Steps[i].Status == StepPending || ae.activePlan.Steps[i].Status == StepRunning {
			ae.activePlan.Steps[i].Status = StepCancelled
		}
	}
	ae.activePlan.UpdatedAt = time.Now()
	ae.history = append([]*TaskPlan{ae.activePlan}, ae.history...)
	if len(ae.history) > 10 {
		ae.history = ae.history[:10]
	}
	ae.activePlan = nil
	return "任务已取消"
}

// ConfirmContinue confirms a step that was waiting for user confirmation.
func (ae *AgentEngine) ConfirmContinue() string {
	ae.mu.Lock()
	if ae.activePlan == nil || ae.activePlan.Status != TaskWaitingConfirm {
		ae.mu.Unlock()
		return "没有待确认的任务"
	}
	ae.activePlan.Status = TaskRunning
	plan := ae.activePlan
	ae.mu.Unlock()

	result := ae.executePlan(plan)
	ae.mu.Lock()
	ae.history = append([]*TaskPlan{plan}, ae.history...)
	if len(ae.history) > 10 {
		ae.history = ae.history[:10]
	}
	ae.activePlan = nil
	ae.mu.Unlock()
	return result
}

// ── Helpers ──

func extractJSONBlock(s string) string {
	// Find {...} block containing "plan"
	start := -1
	for i := 0; i < len(s); i++ {
		if s[i] == '{' {
			// Check if "plan" appears within reasonable distance
			restStart := i
			restEnd := i + 800
			if restEnd > len(s) { restEnd = len(s) }
			if strings.Contains(s[restStart:restEnd], "\"plan\"") {
				start = i
				break
			}
		}
	}
	if start < 0 { return "" }

	depth := 0
	for i := start; i < len(s); i++ {
		if s[i] == '{' { depth++ }
		if s[i] == '}' {
			depth--
			if depth == 0 {
				return s[start : i+1]
			}
		}
	}
	return ""
}

func containsAny(s string, subs ...string) bool {
	for _, sub := range subs {
		if strings.Contains(strings.ToLower(s), sub) {
			return true
		}
	}
	return false
}
