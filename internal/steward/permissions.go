package steward

import (
	"sync"
	"time"
	"crypto/rand"
	"encoding/hex"
	"fmt"
)

// ── Phase 3: Permission Token Manager ──

// TokenManager handles temporary permission elevation tokens.
type TokenManager struct {
	mu       sync.RWMutex
	tokens   map[string]*PermissionToken
}

// NewTokenManager creates a token manager, loading active tokens from config.
func NewTokenManager(tokens []PermissionToken) *TokenManager {
	tm := &TokenManager{tokens: make(map[string]*PermissionToken)}
	for i := range tokens {
		if tokens[i].Status == "active" && tokens[i].ValidUntil > time.Now().Unix() {
			tm.tokens[tokens[i].ID] = &tokens[i]
		}
	}
	return tm
}

// RequestToken generates a new permission token and adds it to the active set.
func (tm *TokenManager) RequestToken(task string, permissions []string, validUntil int64, paymentLimit float64, scope string) *PermissionToken {
	tm.mu.Lock()
	defer tm.mu.Unlock()

	b := make([]byte, 8)
	rand.Read(b)
	token := &PermissionToken{
		ID:              hex.EncodeToString(b),
		TaskDescription: task,
		Permissions:     permissions,
		ValidUntil:      validUntil,
		PaymentLimit:    paymentLimit,
		DataAccessScope: scope,
		Status:          "active",
	}
	tm.tokens[token.ID] = token
	return token
}

// ActivateToken sets a pending token to active.
func (tm *TokenManager) ActivateToken(id string) error {
	tm.mu.Lock()
	defer tm.mu.Unlock()
	t, ok := tm.tokens[id]
	if !ok { return fmt.Errorf("token %s not found", id) }
	t.Status = "active"
	return nil
}

// RevokeToken marks a token as revoked.
func (tm *TokenManager) RevokeToken(id string) {
	tm.mu.Lock()
	defer tm.mu.Unlock()
	if t, ok := tm.tokens[id]; ok { t.Status = "revoked" }
}

// RevokeAllTokens revokes all active tokens.
func (tm *TokenManager) RevokeAllTokens() {
	tm.mu.Lock()
	defer tm.mu.Unlock()
	for _, t := range tm.tokens {
		if t.Status == "active" { t.Status = "revoked" }
	}
}

// GetActiveTokens returns all currently active tokens.
func (tm *TokenManager) GetActiveTokens() []*PermissionToken {
	tm.mu.RLock()
	defer tm.mu.RUnlock()
	now := time.Now().Unix()
	var result []*PermissionToken
	for _, t := range tm.tokens {
		if t.Status == "active" && t.ValidUntil > now {
			result = append(result, t)
		} else if t.Status == "active" && t.ValidUntil <= now {
			t.Status = "revoked" // auto-expire
		}
	}
	return result
}

// CheckPermission checks if any active token covers the given tool name.
func (tm *TokenManager) CheckPermission(toolName string) bool {
	tm.mu.RLock()
	defer tm.mu.RUnlock()
	now := time.Now().Unix()
	for _, t := range tm.tokens {
		if t.Status != "active" || t.ValidUntil <= now { continue }
		for _, p := range t.Permissions {
			if p == toolName || p == "*" { return true }
		}
	}
	return false
}

// Snapshot returns a copy of all tokens for config persistence.
func (tm *TokenManager) Snapshot() []PermissionToken {
	tm.mu.RLock()
	defer tm.mu.RUnlock()
	var result []PermissionToken
	for _, t := range tm.tokens { result = append(result, *t) }
	return result
}
