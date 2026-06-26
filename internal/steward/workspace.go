package steward

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"sync"
	"time"
)

// ── Phase 6: Workspace Manager ──

// WsFile represents a file in the steward's workspace or output area.
type WsFile struct {
	ID        string `json:"id"`
	Name      string `json:"name"`
	Category  string `json:"category"` // workspace | output
	Size      int64  `json:"size"`
	CreatedAt int64  `json:"created_at"`
	UpdatedAt int64  `json:"updated_at"`
}

// WorkspaceManager manages steward workspace and output files.
type WorkspaceManager struct {
	mu          sync.RWMutex
	workspaceDir string
	outputDir   string

	// ACL: maps file ID -> allowed accessor DIDs
	acl map[string][]string
}

// NewWorkspaceManager creates a workspace manager.
func NewWorkspaceManager(baseDir string) (*WorkspaceManager, error) {
	ws := filepath.Join(baseDir, "workspace")
	out := filepath.Join(baseDir, "output")
	if err := os.MkdirAll(ws, 0700); err != nil { return nil, fmt.Errorf("create workspace: %w", err) }
	if err := os.MkdirAll(out, 0700); err != nil { return nil, fmt.Errorf("create output: %w", err) }
	return &WorkspaceManager{
		workspaceDir: ws,
		outputDir:    out,
		acl:          make(map[string][]string),
	}, nil
}

// ListFiles returns files in the given category.
func (wm *WorkspaceManager) ListFiles(category string) []WsFile {
	wm.mu.RLock()
	defer wm.mu.RUnlock()
	return wm.list(category)
}

// CreateFile creates a file in the given category with content.
func (wm *WorkspaceManager) CreateFile(category, name, content string) (*WsFile, error) {
	wm.mu.Lock()
	defer wm.mu.Unlock()
	dir := wm.dirFor(category)
	path := filepath.Join(dir, name)
	if err := os.WriteFile(path, []byte(content), 0644); err != nil { return nil, err }
	info, _ := os.Stat(path)
	return wm.fileInfo(category, info), nil
}

// MoveToOutput moves a file from workspace to output.
func (wm *WorkspaceManager) MoveToOutput(id string) error {
	wm.mu.Lock()
	defer wm.mu.Unlock()
	files := wm.list("workspace")
	for _, f := range files {
		if f.ID == id {
			src := filepath.Join(wm.workspaceDir, f.Name)
			dst := filepath.Join(wm.outputDir, f.Name)
			return os.Rename(src, dst)
		}
	}
	return fmt.Errorf("file %s not found in workspace", id)
}

// DeleteFile removes a file.
func (wm *WorkspaceManager) DeleteFile(category, id string) error {
	wm.mu.Lock()
	defer wm.mu.Unlock()
	files := wm.list(category)
	for _, f := range files {
		if f.ID == id { return os.Remove(filepath.Join(wm.dirFor(category), f.Name)) }
	}
	return fmt.Errorf("file %s not found", id)
}

// ReadFile reads a file's content.
func (wm *WorkspaceManager) ReadFile(category, name string) (string, error) {
	wm.mu.RLock()
	defer wm.mu.RUnlock()
	path := filepath.Join(wm.dirFor(category), name)
	data, err := os.ReadFile(path)
	if err != nil { return "", err }
	return string(data), nil
}

func (wm *WorkspaceManager) dirFor(category string) string {
	if category == "output" { return wm.outputDir }
	return wm.workspaceDir
}

func (wm *WorkspaceManager) list(category string) []WsFile {
	dir := wm.dirFor(category)
	entries, _ := os.ReadDir(dir)
	var files []WsFile
	for _, e := range entries {
		if e.IsDir() { continue }
		info, _ := e.Info()
		files = append(files, *wm.fileInfo(category, info))
	}
	sort.Slice(files, func(i, j int) bool { return files[i].UpdatedAt > files[j].UpdatedAt })
	return files
}

func (wm *WorkspaceManager) fileInfo(category string, info os.FileInfo) *WsFile {
	return &WsFile{
		ID:        info.Name(),
		Name:      info.Name(),
		Category:  category,
		Size:      info.Size(),
		CreatedAt: info.ModTime().Unix(),
		UpdatedAt: info.ModTime().Unix(),
	}
}

// ── ACL ──

// SetACL sets the allowed DIDs for a file.
func (wm *WorkspaceManager) SetACL(fileID string, allowedDIDs []string) {
	wm.mu.Lock()
	defer wm.mu.Unlock()
	if allowedDIDs == nil {
		delete(wm.acl, fileID)
	} else {
		wm.acl[fileID] = allowedDIDs
	}
}

// IsAllowed checks if a DID is allowed to access a file.
func (wm *WorkspaceManager) IsAllowed(fileID, did string) bool {
	wm.mu.RLock()
	defer wm.mu.RUnlock()
	allowed, exists := wm.acl[fileID]
	if !exists || len(allowed) == 0 {
		return true // no ACL set → everyone allowed
	}
	for _, a := range allowed {
		if a == did {
			return true
		}
	}
	return false
}

// ── JSON helpers ──

func (wm *WorkspaceManager) WriteJSON(category, name string, data interface{}) error {
	wm.mu.Lock()
	defer wm.mu.Unlock()
	path := filepath.Join(wm.dirFor(category), name)
	content, err := json.MarshalIndent(data, "", "  ")
	if err != nil { return err }
	return os.WriteFile(path, content, 0644)
}

// SaveWorkspaceSummary auto-saves a steward workspace summary.
func (wm *WorkspaceManager) SaveWorkspaceSummary(title, content string) error {
	ts := time.Now().Format("2006-01-02T150405")
	return wm.WriteJSON("output", "summary-"+ts+".json", map[string]string{
		"title": title, "content": content, "generated_at": time.Now().UTC().Format(time.RFC3339),
	})
}
