package steward

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/cockroachdb/pebble"
)

// ── Tool Definition ──

// ToolDef describes a steward tool capability.
// "安装即启用，卸载即移除" —— 无开关，主权在用户手中。
type ToolDef struct {
	Name            string                 `json:"name"`
	DisplayName     string                 `json:"display_name"`
	Description     string                 `json:"description"`
	Category        string                 `json:"category"`           // network_operation | knowledge_acquisition | node_management | community_interaction
	PermissionLevel string                 `json:"permission_level"`   // autonomous | require_confirmation | forbidden
	Parameters      map[string]ParamDef    `json:"parameters"`
	APIEndpoint     string                 `json:"api_endpoint"`
	APIMethod       string                 `json:"api_method"`
	Version         string                 `json:"version"`
	Author          string                 `json:"author"`
	JsonSchema      map[string]interface{} `json:"inputSchema,omitempty"` // MCP-compatible input schema
	InputTypes      []string               `json:"inputTypes,omitempty"`  // e.g. ["image","audio","text"]
	ExecTarget      string                 `json:"execTarget,omitempty"`  // "MCP" | "BUILTIN" | "HTTP"
}

// ParamDef describes a tool parameter.
type ParamDef struct {
	Type     string `json:"type"`
	Required bool   `json:"required"`
}

// ── Skill Registry ──

// SkillInstallStatus tracks the installation state of an MCP skill.
type SkillInstallStatus string

const (
	SkillNotInstalled SkillInstallStatus = "not_installed"
	SkillInstalling   SkillInstallStatus = "installing"
	SkillInstalled    SkillInstallStatus = "installed"
	SkillFailed       SkillInstallStatus = "failed"
	SkillUninstalling SkillInstallStatus = "uninstalling"
)

// SkillEntry represents an MCP skill in the marketplace registry.
type SkillEntry struct {
	Name        string             `json:"name"`
	DisplayName string             `json:"display_name"`
	Description string             `json:"description"`
	Category    string             `json:"category"`
	Author      string             `json:"author"`
	Version     string             `json:"version"`
	MCPCommand  string             `json:"mcp_command"` // e.g. "npx @modelcontextprotocol/server-filesystem"
	MCPArgs     []string           `json:"mcp_args"`
	Status      SkillInstallStatus `json:"status"`
	InstalledAt int64              `json:"installed_at,omitempty"`
	Tools       []string           `json:"tools,omitempty"`  // tool names exposed by this skill
	Rating      float64            `json:"rating,omitempty"` // community rating 0-5
	Downloads   int64              `json:"downloads,omitempty"` // install count proxy
}

// SkillRegistry manages the MCP skill marketplace.
type SkillRegistry struct {
	skills map[string]*SkillEntry
	mu     sync.RWMutex
	db     *pebble.DB
	dir    string
}

func NewSkillRegistry(dir string, db *pebble.DB) *SkillRegistry {
	sr := &SkillRegistry{skills: make(map[string]*SkillEntry), dir: dir, db: db}
	sr.loadFromDisk()
	sr.ensureBaseSkills()
	return sr
}

func (sr *SkillRegistry) loadFromDisk() {
	// load from pebble DB
	iter, _ := sr.db.NewIter(nil)
	defer iter.Close()
	for iter.First(); iter.Valid(); iter.Next() {
		key := string(iter.Key())
		if !strings.HasPrefix(key, "skill/") {
			continue
		}
		var se SkillEntry
		if json.Unmarshal(iter.Value(), &se) == nil {
			sr.skills[se.Name] = &se
		}
	}
}

func (sr *SkillRegistry) ensureBaseSkills() {
	base := []SkillEntry{
		{
			Name: "filesystem", DisplayName: "文件系统工具",
			Description: "让管家读取、写入、搜索和管理服务器上的文件",
			Category: "file_management", Author: "sovexis-core", Version: "1.0.0",
			MCPCommand: "npx", MCPArgs: []string{"-y", "@modelcontextprotocol/server-filesystem", "."},
			Status: SkillNotInstalled, Rating: 4.5, Downloads: 1230,
		},
		{
			Name: "github", DisplayName: "GitHub 工具",
			Description: "管理仓库、Issue、PR 和 Actions 工作流",
			Category: "development", Author: "sovexis-core", Version: "1.0.0",
			MCPCommand: "npx", MCPArgs: []string{"-y", "@modelcontextprotocol/server-github"},
			Status: SkillNotInstalled, Rating: 4.7, Downloads: 2100,
		},
		{
			Name: "postgres", DisplayName: "PostgreSQL 工具",
			Description: "只读数据库模式检查和查询执行",
			Category: "data", Author: "sovexis-core", Version: "1.0.0",
			MCPCommand: "npx", MCPArgs: []string{"-y", "@modelcontextprotocol/server-postgres"},
			Status: SkillNotInstalled, Rating: 4.2, Downloads: 890,
		},
		{
			Name: "brave-search", DisplayName: "Brave 搜索工具",
			Description: "使用 Brave Search API 进行网页和本地搜索",
			Category: "knowledge_acquisition", Author: "sovexis-core", Version: "1.0.0",
			MCPCommand: "npx", MCPArgs: []string{"-y", "@modelcontextprotocol/server-brave-search"},
			Status: SkillNotInstalled, Rating: 4.3, Downloads: 1560,
		},
		{
			Name: "puppeteer", DisplayName: "Puppeteer 浏览器工具",
			Description: "浏览器自动化：截图、PDF、网页抓取",
			Category: "automation", Author: "sovexis-core", Version: "1.0.0",
			MCPCommand: "npx", MCPArgs: []string{"-y", "@modelcontextprotocol/server-puppeteer"},
			Status: SkillNotInstalled, Rating: 4.0, Downloads: 720,
		},
	}
	for _, s := range base {
		if _, exists := sr.skills[s.Name]; !exists {
			sr.skills[s.Name] = &s
			data, _ := json.Marshal(s)
			sr.db.Set([]byte("skill/"+s.Name), data, pebble.Sync)
		}
	}
}

func (sr *SkillRegistry) ListAll() []*SkillEntry {
	sr.mu.RLock()
	defer sr.mu.RUnlock()
	out := make([]*SkillEntry, 0, len(sr.skills))
	for _, s := range sr.skills {
		out = append(out, s)
	}
	return out
}

func (sr *SkillRegistry) Search(query string) []*SkillEntry {
	sr.mu.RLock()
	defer sr.mu.RUnlock()
	lower := strings.ToLower(query)
	var out []*SkillEntry
	for _, s := range sr.skills {
		if strings.Contains(strings.ToLower(s.Name), lower) ||
			strings.Contains(strings.ToLower(s.DisplayName), lower) ||
			strings.Contains(strings.ToLower(s.Description), lower) ||
			strings.Contains(strings.ToLower(s.Category), lower) {
			out = append(out, s)
		}
	}
	return out
}

func (sr *SkillRegistry) Install(skillName string) error {
	sr.mu.Lock()
	defer sr.mu.Unlock()
	se, ok := sr.skills[skillName]
	if !ok {
		return fmt.Errorf("skill %s not found", skillName)
	}
	if se.Status == SkillInstalled {
		return fmt.Errorf("skill %s already installed", skillName)
	}
	se.Status = SkillInstalled
	se.InstalledAt = time.Now().Unix()
	data, _ := json.Marshal(se)
	sr.db.Set([]byte("skill/"+skillName), data, pebble.Sync)
	return nil
}

func (sr *SkillRegistry) Uninstall(skillName string) error {
	sr.mu.Lock()
	defer sr.mu.Unlock()
	se, ok := sr.skills[skillName]
	if !ok {
		return fmt.Errorf("skill %s not found", skillName)
	}
	se.Status = SkillNotInstalled
	data, _ := json.Marshal(se)
	sr.db.Set([]byte("skill/"+skillName), data, pebble.Sync)
	return nil
}

func (sr *SkillRegistry) Get(skillName string) *SkillEntry {
	sr.mu.RLock()
	defer sr.mu.RUnlock()
	return sr.skills[skillName]
}

// RegisterMCP creates a SkillEntry from a ToolDef and persists it to PebbleDB.
// This is used for MCP service discovery - when an MCP server advertises its tools,
// each tool definition is registered as a skill entry in the registry.
func (sr *SkillRegistry) RegisterMCP(toolDef *ToolDef) error {
	if toolDef == nil {
		return fmt.Errorf("toolDef must not be nil")
	}
	if toolDef.Name == "" {
		return fmt.Errorf("toolDef.Name is required")
	}
	sr.mu.Lock()
	defer sr.mu.Unlock()

	// Build a SkillEntry from the ToolDef
	se := &SkillEntry{
		Name:        toolDef.Name,
		DisplayName: toolDef.DisplayName,
		Description: toolDef.Description,
		Category:    toolDef.Category,
		Author:      toolDef.Author,
		Version:     toolDef.Version,
		Status:      SkillNotInstalled,
		Tools:       []string{toolDef.Name},
	}
	sr.skills[toolDef.Name] = se
	data, err := json.Marshal(se)
	if err != nil {
		return fmt.Errorf("marshal skill entry: %w", err)
	}
	return sr.db.Set([]byte("skill/"+toolDef.Name), data, pebble.Sync)
}

// RegisterFromEntry registers an external skill entry (from URL/file install).
func (sr *SkillRegistry) RegisterFromEntry(se *SkillEntry) error {
	sr.mu.Lock()
	defer sr.mu.Unlock()
	if se.Name == "" {
		return fmt.Errorf("skill entry name is required")
	}
	se.Status = SkillNotInstalled
	sr.skills[se.Name] = se
	data, _ := json.Marshal(se)
	return sr.db.Set([]byte("skill/"+se.Name), data, pebble.Sync)
}

// ── Tool Registry ──

const toolsDir = "tools"

// ToolRegistry manages steward tool definitions.
type ToolRegistry struct {
	tools         map[string]*ToolDef
	dir           string
	mu            sync.RWMutex
	SkillRegistry *SkillRegistry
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

// NewToolRegistryWithDB creates a ToolRegistry backed by a Pebble DB for persistence.
func NewToolRegistryWithDB(baseDir string, db *pebble.DB) (*ToolRegistry, error) {
	dir := filepath.Join(baseDir, toolsDir)
	if err := os.MkdirAll(dir, 0700); err != nil {
		return nil, fmt.Errorf("create tools dir: %w", err)
	}
	reg := &ToolRegistry{tools: make(map[string]*ToolDef), dir: dir}
	reg.ensureBaseTools()

	// Load tools from Pebble first, fall back to files
	if db != nil {
		reg.loadFromPebble(db)
	}
	reg.loadAll()

	// Create skill registry
	reg.SkillRegistry = NewSkillRegistry(filepath.Join(baseDir, "skills"), db)

	return reg, nil
}

func (r *ToolRegistry) loadFromPebble(db *pebble.DB) {
	iter, _ := db.NewIter(nil)
	defer iter.Close()

	prefix := []byte("tools/")
	for iter.SeekGE(prefix); iter.Valid() && len(iter.Key()) >= len(prefix) && string(iter.Key()[:len(prefix)]) == string(prefix); iter.Next() {
		var t ToolDef
		if err := json.Unmarshal(iter.Value(), &t); err != nil {
			continue
		}
		r.mu.Lock()
		r.tools[t.Name] = &t
		r.mu.Unlock()
	}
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
			Version: "1.0.0", Author: "sovexis-core",
			ExecTarget: "BUILTIN",
		},
		{
			Name: "query_credit_score", DisplayName: "查询信用评分",
			Description: "查询任意节点的信用评分和等级",
			Category: "network_operation", PermissionLevel: "autonomous",
			Parameters: map[string]ParamDef{"node_did": {Type: "string", Required: true}},
			APIEndpoint: "/trust/score", APIMethod: "GET",
			Version: "1.0.0", Author: "sovexis-core",
			ExecTarget: "BUILTIN",
		},
		{
			Name: "manage_binding", DisplayName: "管理绑定",
			Description: "查看、审批、重置节点绑定",
			Category: "node_management", PermissionLevel: "require_confirmation",
			Parameters: map[string]ParamDef{"action": {Type: "string", Required: true}},
			APIEndpoint: "/binding/manage", APIMethod: "POST",
			Version: "1.0.0", Author: "sovexis-core",
			ExecTarget: "BUILTIN",
		},
		{
			Name: "generate_daily_summary", DisplayName: "生成每日摘要",
			Description: "生成节点运行摘要、支付历史、合约状态",
			Category: "knowledge_acquisition", PermissionLevel: "autonomous",
			Parameters: map[string]ParamDef{},
			APIEndpoint: "/summary/daily", APIMethod: "GET",
			Version: "1.0.0", Author: "sovexis-core",
			ExecTarget: "BUILTIN",
		},
		{
			Name: "search_external_info", DisplayName: "搜索外部信息",
			Description: "通过 SearXNG 搜索外部信息",
			Category: "knowledge_acquisition", PermissionLevel: "autonomous",
			Parameters: map[string]ParamDef{"query": {Type: "string", Required: true}},
			APIEndpoint: "/search", APIMethod: "GET",
			Version: "1.0.0", Author: "sovexis-core",
			ExecTarget: "BUILTIN",
		},
		{
			Name: "send_p2p_message", DisplayName: "发送 P2P 消息",
			Description: "向其他管家发送消息",
			Category: "community_interaction", PermissionLevel: "autonomous",
			Parameters: map[string]ParamDef{"target_did": {Type: "string", Required: true}, "message": {Type: "string", Required: true}},
			APIEndpoint: "/p2p/message", APIMethod: "POST",
			Version: "1.0.0", Author: "sovexis-core",
			ExecTarget: "BUILTIN",
		},
		{
			Name: "search_mcp_tools", DisplayName: "搜索MCP技能",
			Description: "搜索 MCP 技能市场，返回匹配的技能列表",
			Category: "knowledge_acquisition", PermissionLevel: "autonomous",
			Parameters: map[string]ParamDef{"query": {Type: "string", Required: false}},
			APIMethod: "BUILTIN",
			Version: "1.0.0", Author: "sovexis-mcp",
			ExecTarget: "BUILTIN",
		},
		{
			Name: "install_mcp_skill", DisplayName: "安装MCP技能",
			Description: "从 MCP 技能市场安装指定技能",
			Category: "node_management", PermissionLevel: "require_confirmation",
			Parameters: map[string]ParamDef{"skill_name": {Type: "string", Required: true}},
			APIMethod: "BUILTIN",
			Version: "1.0.0", Author: "sovexis-mcp",
			ExecTarget: "BUILTIN",
		},
		{
			Name: "uninstall_mcp_skill", DisplayName: "卸载MCP技能",
			Description: "从节点卸载已安装的 MCP 技能",
			Category: "node_management", PermissionLevel: "require_confirmation",
			Parameters: map[string]ParamDef{"skill_name": {Type: "string", Required: true}},
			APIMethod: "BUILTIN",
			Version: "1.0.0", Author: "sovexis-mcp",
			ExecTarget: "BUILTIN",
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
	// "安装即启用，卸载即移除" —— 已安装 = 已启用
	return r.ListAll()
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
