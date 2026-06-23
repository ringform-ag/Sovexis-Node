package steward

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sync"
)

// ── Tool Definition ──

// ToolDef describes a steward tool capability.
type ToolDef struct {
	Name            string            `json:"name"`
	DisplayName     string            `json:"display_name"`
	Description     string            `json:"description"`
	Category        string            `json:"category"` // network_operation | knowledge_acquisition | node_management | community_interaction
	PermissionLevel string            `json:"permission_level"` // autonomous | require_confirmation | forbidden
	Parameters      map[string]ParamDef `json:"parameters"`
	APIEndpoint     string            `json:"api_endpoint"`
	APIMethod       string            `json:"api_method"`
	Version         string            `json:"version"`
	Author          string            `json:"author"`
	Enabled         bool              `json:"enabled"`
}

// ParamDef describes a tool parameter.
type ParamDef struct {
	Type     string `json:"type"`
	Required bool   `json:"required"`
}

// ── Tool Registry ──

const toolsDir = "tools"

// ToolRegistry manages steward tool definitions.
type ToolRegistry struct {
	mu     sync.RWMutex
	tools  map[string]*ToolDef
	dir    string
}

// NewToolRegistry loads tools from the steward tools directory.
func NewToolRegistry(baseDir string) (*ToolRegistry, error) {
	dir := filepath.Join(baseDir, toolsDir)
	if err := os.MkdirAll(dir, 0700); err != nil {
		return nil, fmt.Errorf("create tools dir: %w", err)
	}
	reg := &ToolRegistry{tools: make(map[string]*ToolDef), dir: dir}
	reg.ensureBaseTools()
	reg.loadAll()
	return reg, nil
}

// ensureBaseTools writes the six base tool definitions if they don't exist.
func (r *ToolRegistry) ensureBaseTools() {
	baseTools := []ToolDef{
		{
			Name: "query_network_status", DisplayName: "查询网络状态",
			Description: "查询节点运行状态、连接设备数、运行时间",
			Category: "node_management", PermissionLevel: "autonomous",
			Parameters: map[string]ParamDef{},
			APIEndpoint: "/status", APIMethod: "GET",
			Version: "1.0.0", Author: "sovexis-core", Enabled: true,
		},
		{
			Name: "query_credit_score", DisplayName: "查询信用评分",
			Description: "查询任意节点的信用评分和等级",
			Category: "network_operation", PermissionLevel: "autonomous",
			Parameters: map[string]ParamDef{"node_did": {Type: "string", Required: true}},
			APIEndpoint: "/trust/score", APIMethod: "GET",
			Version: "1.0.0", Author: "sovexis-core", Enabled: true,
		},
		{
			Name: "manage_binding", DisplayName: "管理绑定",
			Description: "查看、审批、重置节点绑定",
			Category: "node_management", PermissionLevel: "require_confirmation",
			Parameters: map[string]ParamDef{"action": {Type: "string", Required: true}},
			APIEndpoint: "/binding/manage", APIMethod: "POST",
			Version: "1.0.0", Author: "sovexis-core", Enabled: true,
		},
		{
			Name: "generate_daily_summary", DisplayName: "生成每日摘要",
			Description: "生成节点运行摘要、支付历史、合约状态",
			Category: "knowledge_acquisition", PermissionLevel: "autonomous",
			Parameters: map[string]ParamDef{},
			APIEndpoint: "/summary/daily", APIMethod: "GET",
			Version: "1.0.0", Author: "sovexis-core", Enabled: true,
		},
		{
			Name: "search_external_info", DisplayName: "搜索外部信息",
			Description: "通过 SearXNG 搜索外部信息",
			Category: "knowledge_acquisition", PermissionLevel: "autonomous",
			Parameters: map[string]ParamDef{"query": {Type: "string", Required: true}},
			APIEndpoint: "/search", APIMethod: "GET",
			Version: "1.0.0", Author: "sovexis-core", Enabled: true,
		},
		{
			Name: "send_p2p_message", DisplayName: "发送 P2P 消息",
			Description: "向其他管家发送消息",
			Category: "community_interaction", PermissionLevel: "autonomous",
			Parameters: map[string]ParamDef{"target_did": {Type: "string", Required: true}, "message": {Type: "string", Required: true}},
			APIEndpoint: "/p2p/message", APIMethod: "POST",
			Version: "1.0.0", Author: "sovexis-core", Enabled: true,
		},
	}
	for _, t := range baseTools {
		path := filepath.Join(r.dir, t.Name+".json")
		if _, err := os.Stat(path); os.IsNotExist(err) {
			data, _ := json.MarshalIndent(t, "", "  ")
			os.WriteFile(path, data, 0644)
		}
	}
}

func (r *ToolRegistry) loadAll() {
	r.mu.Lock()
	defer r.mu.Unlock()
	entries, _ := os.ReadDir(r.dir)
	for _, e := range entries {
		if e.IsDir() || filepath.Ext(e.Name()) != ".json" { continue }
		data, err := os.ReadFile(filepath.Join(r.dir, e.Name()))
		if err != nil { continue }
		var t ToolDef
		if json.Unmarshal(data, &t) != nil { continue }
		r.tools[t.Name] = &t
	}
}

// ── Public API ──

func (r *ToolRegistry) ListAll() []*ToolDef {
	r.mu.RLock(); defer r.mu.RUnlock()
	var list []*ToolDef
	for _, t := range r.tools { list = append(list, t) }
	return list
}

func (r *ToolRegistry) ListEnabled() []*ToolDef {
	r.mu.RLock(); defer r.mu.RUnlock()
	var list []*ToolDef
	for _, t := range r.tools { if t.Enabled { list = append(list, t) } }
	return list
}

func (r *ToolRegistry) ListByCategory(category string) []*ToolDef {
	r.mu.RLock(); defer r.mu.RUnlock()
	var list []*ToolDef
	for _, t := range r.tools { if t.Category == category { list = append(list, t) } }
	return list
}

func (r *ToolRegistry) Get(name string) *ToolDef {
	r.mu.RLock(); defer r.mu.RUnlock()
	return r.tools[name]
}

func (r *ToolRegistry) Enable(name string) error {
	r.mu.Lock(); defer r.mu.Unlock()
	t, ok := r.tools[name]
	if !ok { return fmt.Errorf("tool %s not found", name) }
	t.Enabled = true
	return r.persist(t)
}

func (r *ToolRegistry) Disable(name string) error {
	r.mu.Lock(); defer r.mu.Unlock()
	t, ok := r.tools[name]
	if !ok { return fmt.Errorf("tool %s not found", name) }
	t.Enabled = false
	return r.persist(t)
}

func (r *ToolRegistry) UpdatePermission(name string, level string) error {
	r.mu.Lock(); defer r.mu.Unlock()
	t, ok := r.tools[name]
	if !ok { return fmt.Errorf("tool %s not found", name) }
	t.PermissionLevel = level
	return r.persist(t)
}

func (r *ToolRegistry) Register(t *ToolDef) error {
	r.mu.Lock(); defer r.mu.Unlock()
	r.tools[t.Name] = t
	return r.persist(t)
}

func (r *ToolRegistry) persist(t *ToolDef) error {
	path := filepath.Join(r.dir, t.Name+".json")
	data, err := json.MarshalIndent(t, "", "  ")
	if err != nil { return err }
	return os.WriteFile(path, data, 0644)
}
