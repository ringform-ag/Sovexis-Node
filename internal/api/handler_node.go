package api

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"

	"github.com/sovexis/node/internal/sensitive"

	"github.com/gin-gonic/gin"

	"net/http"
)

// ── Node capabilities ──

func (s *Server) handleNodeCapabilities(c *gin.Context) {
	caps := make([]string, 0, 3)
	if s.deps.Storage != nil {
		caps = append(caps, "storage")
	}
	if s.deps.Signer != nil {
		caps = append(caps, "tss")
	}
	if s.deps.ModelMgr != nil {
		if s.deps.ModelMgr.GetModelInfo().Loaded {
			caps = append(caps, "ai")
		}
	}
	c.JSON(http.StatusOK, gin.H{
		"capabilities": caps,
		"version":      "2.1.0",
	})
}

// ── Node info ──

func (s *Server) handleNodeInfo(c *gin.Context) {
	did := ""
	if s.deps.BindingManager != nil {
		did = s.deps.BindingManager.GetBoundDid()
	}

	nodeName := getNodeName(s.deps.DataDir)

	caps := make([]string, 0, 3)
	if s.deps.Storage != nil {
		caps = append(caps, "storage")
	}
	if s.deps.Signer != nil {
		caps = append(caps, "tss")
	}
	if s.deps.ModelMgr != nil && s.deps.ModelMgr.GetModelInfo().Loaded {
		caps = append(caps, "ai")
	}

	c.JSON(http.StatusOK, gin.H{
		"did":          did,
		"name":         nodeName,
		"version":      "2.1.0",
		"capabilities": caps,
	})
}

// ── Node name ──

func (s *Server) handleNodeNameGet(c *gin.Context) {
	c.JSON(http.StatusOK, gin.H{"name": getNodeName(s.deps.DataDir)})
}

func (s *Server) handleNodeNameSet(c *gin.Context) {
	var req struct {
		Name string `json:"name" binding:"required"`
	}
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "name is required"})
		return
	}
	if req.Name == "" {
		c.JSON(http.StatusBadRequest, gin.H{"error": "name cannot be empty"})
		return
	}
	if !sensitive.Check(req.Name) {
		c.JSON(http.StatusBadRequest, gin.H{"error": "节点名称包含敏感词，请更换"})
		return
	}
	if err := setNodeName(s.deps.DataDir, req.Name); err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}
	c.JSON(http.StatusOK, gin.H{"ok": true, "name": req.Name})
}

// ── persistence (file-based, one key per file in config/ dir) ──

func getNodeName(dataDir string) string {
	if dataDir == "" {
		return "Sovexis-Node"
	}
	v, err := readConfigKey(dataDir, "node_name")
	if err != nil || v == "" {
		hn, _ := os.Hostname()
		if hn != "" {
			return "Sovexis-Node-" + hn
		}
		return "Sovexis-Node"
	}
	return v
}

func setNodeName(dataDir, name string) error {
	if dataDir == "" {
		return fmt.Errorf("dataDir not set")
	}
	return writeConfigKey(dataDir, "node_name", name)
}

func readConfigKey(dataDir, key string) (string, error) {
	p := filepath.Join(dataDir, "config", key+".json")
	data, err := os.ReadFile(p)
	if err != nil {
		return "", err
	}
	var m map[string]string
	if err := json.Unmarshal(data, &m); err != nil {
		return "", err
	}
	return m["value"], nil
}

func writeConfigKey(dataDir, key, value string) error {
	dir := filepath.Join(dataDir, "config")
	if err := os.MkdirAll(dir, 0700); err != nil {
		return err
	}
	m := map[string]string{"value": value}
	data, err := json.Marshal(m)
	if err != nil {
		return err
	}
	return os.WriteFile(filepath.Join(dir, key+".json"), data, 0600)
}
