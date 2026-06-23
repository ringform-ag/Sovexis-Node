package api

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"net/http"
	"strconv"
	"time"

	"github.com/gin-gonic/gin"

	syncstore "github.com/sovexis/node/internal/sync"
)

// -- Vault sync --

func (s *Server) handleSyncReceiveVault(c *gin.Context) {
	if s.deps.SyncStore == nil {
		c.JSON(http.StatusServiceUnavailable, gin.H{"error": "sync not initialized"})
		return
	}
	var item syncstore.VaultItem
	if err := c.ShouldBindJSON(&item); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid request: " + err.Error()})
		return
	}
	if item.ID == "" || item.ContentCipher == "" {
		c.JSON(http.StatusBadRequest, gin.H{"error": "id and contentCipher required"})
		return
	}
	if err := s.deps.SyncStore.ReceiveVaultItem(item); err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}
	c.JSON(http.StatusOK, gin.H{"ok": true, "id": item.ID})
}

func (s *Server) handleSyncListVault(c *gin.Context) {
	if s.deps.SyncStore == nil {
		c.JSON(http.StatusServiceUnavailable, gin.H{"error": "sync not initialized"})
		return
	}
	items, err := s.deps.SyncStore.ListVaultItems()
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}
	if items == nil {
		items = []syncstore.VaultItem{}
	}
	c.JSON(http.StatusOK, gin.H{"items": items, "count": len(items)})
}

func (s *Server) handleSyncGetVault(c *gin.Context) {
	if s.deps.SyncStore == nil {
		c.JSON(http.StatusServiceUnavailable, gin.H{"error": "sync not initialized"})
		return
	}
	item, err := s.deps.SyncStore.GetVaultItem(c.Param("id"))
	if err != nil {
		c.JSON(http.StatusNotFound, gin.H{"error": err.Error()})
		return
	}
	c.JSON(http.StatusOK, item)
}

func (s *Server) handleSyncDeleteVault(c *gin.Context) {
	if s.deps.SyncStore == nil {
		c.JSON(http.StatusServiceUnavailable, gin.H{"error": "sync not initialized"})
		return
	}
	if err := s.deps.SyncStore.DeleteVaultItem(c.Param("id")); err != nil {
		c.JSON(http.StatusNotFound, gin.H{"error": err.Error()})
		return
	}
	c.JSON(http.StatusOK, gin.H{"ok": true})
}

// -- Credential sync --

func (s *Server) handleSyncReceiveCredential(c *gin.Context) {
	if s.deps.SyncStore == nil {
		c.JSON(http.StatusServiceUnavailable, gin.H{"error": "sync not initialized"})
		return
	}
	var item syncstore.CredentialItem
	if err := c.ShouldBindJSON(&item); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid request: " + err.Error()})
		return
	}
	if item.ID == "" || item.Content == "" {
		c.JSON(http.StatusBadRequest, gin.H{"error": "id and content required"})
		return
	}
	if err := s.deps.SyncStore.ReceiveCredential(item); err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}
	c.JSON(http.StatusOK, gin.H{"ok": true, "id": item.ID})
}

func (s *Server) handleSyncListCredentials(c *gin.Context) {
	if s.deps.SyncStore == nil {
		c.JSON(http.StatusServiceUnavailable, gin.H{"error": "sync not initialized"})
		return
	}
	items, err := s.deps.SyncStore.ListCredentials()
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}
	if items == nil {
		items = []syncstore.CredentialItem{}
	}
	c.JSON(http.StatusOK, gin.H{"items": items, "count": len(items)})
}

// -- Status & manifest --

func (s *Server) handleSyncStatus(c *gin.Context) {
	if s.deps.SyncStore == nil {
		c.JSON(http.StatusServiceUnavailable, gin.H{"error": "sync not initialized"})
		return
	}
	state, err := s.deps.SyncStore.GetSyncState()
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}
	c.JSON(http.StatusOK, state)
}

func (s *Server) handleSyncManifest(c *gin.Context) {
	if s.deps.SyncStore == nil {
		c.JSON(http.StatusServiceUnavailable, gin.H{"error": "sync not initialized"})
		return
	}
	itemType := syncstore.SyncItemType(c.Param("type"))
	if itemType != syncstore.TypeVault && itemType != syncstore.TypeCredential {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid type: must be vault or credentials"})
		return
	}
	m, err := s.deps.SyncStore.GetManifest(itemType)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}
	c.JSON(http.StatusOK, m)
}

// -- Binding check middleware --

func (s *Server) bindingCheckMiddleware() gin.HandlerFunc {
	return func(c *gin.Context) {
		if s.deps.BindingManager == nil {
			c.JSON(http.StatusServiceUnavailable, gin.H{"error": "binding manager not available"})
			c.Abort()
			return
		}
		if s.deps.BindingManager.GetBindingStatus() != "bound" {
			c.JSON(http.StatusForbidden, gin.H{"error": "node not bound - cannot sync"})
			c.Abort()
			return
		}
		c.Next()
	}
}

// -- Sync token auth middleware (Phase 1: HMAC-SHA256 based on pairing seed) --

// syncTokenAuth validates the X-Sync-Token header using the pairing seed.
// The token is: HMAC-SHA256(pairingSeed, timestamp).
// Timestamp must be within ±5 minutes of server time.
func (s *Server) syncTokenAuth() gin.HandlerFunc {
	return func(c *gin.Context) {
		if s.deps.BindingManager == nil {
			c.JSON(http.StatusServiceUnavailable, gin.H{"error": "binding manager not available"})
			c.Abort()
			return
		}

		tsStr := c.GetHeader("X-Sync-Ts")
		token := c.GetHeader("X-Sync-Token")
		if tsStr == "" || token == "" {
			c.JSON(http.StatusUnauthorized, gin.H{"error": "missing sync token headers"})
			c.Abort()
			return
		}

		ts, err := strconv.ParseInt(tsStr, 10, 64)
		if err != nil {
			c.JSON(http.StatusUnauthorized, gin.H{"error": "invalid timestamp"})
			c.Abort()
			return
		}

		// Check timestamp within ±5 minutes
		now := time.Now().Unix()
		if abs(now-ts) > 300 {
			c.JSON(http.StatusUnauthorized, gin.H{"error": "sync token expired"})
			c.Abort()
			return
		}

		// Verify HMAC
		seed := s.deps.BindingManager.GetPairingSeed()
		if seed == nil {
			c.JSON(http.StatusServiceUnavailable, gin.H{"error": "pairing seed not available"})
			c.Abort()
			return
		}

		mac := hmac.New(sha256.New, seed)
		mac.Write([]byte(tsStr))
		expected := hex.EncodeToString(mac.Sum(nil))

		if !hmac.Equal([]byte(token), []byte(expected)) {
			c.JSON(http.StatusForbidden, gin.H{"error": "invalid sync token"})
			c.Abort()
			return
		}

		c.Next()
	}
}

func abs(x int64) int64 {
	if x < 0 {
		return -x
	}
	return x
}
