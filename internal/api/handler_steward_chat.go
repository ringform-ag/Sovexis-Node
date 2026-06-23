package api

import (
	"encoding/json"
	"io"
	"net/http"

	"github.com/gin-gonic/gin"
)

// ── AN-07a: Steward Chat ──

type stewardChatRequest struct {
	Model   string `json:"model"`
	Message string `json:"message"`
}

// handleStewardChat POST /steward/chat
func (s *Server) handleStewardChat(c *gin.Context) {
	if s.deps.ModelMgr == nil {
		c.JSON(http.StatusServiceUnavailable, gin.H{"error": "model manager not available"})
		return
	}

	var req stewardChatRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid request"})
		return
	}

	reply, err := s.deps.ModelMgr.Infer(req.Message, 0.7, 2048)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}

	c.JSON(http.StatusOK, gin.H{"reply": reply, "model": req.Model})
}

// ── SO-03c: Admin Password Middleware ──

const adminHeaderKey = "X-Node-Admin-Password"

// adminAuth returns middleware requiring admin password verification.
func adminAuth(adminPassword string) gin.HandlerFunc {
	return func(c *gin.Context) {
		if adminPassword == "" { c.Next(); return }
		pw := c.GetHeader(adminHeaderKey)
		if pw == "" { pw = c.Query("admin_password") }
		if pw == "" {
			b, _ := c.GetRawData()
			if b != nil {
				var m map[string]interface{}
				if json.Unmarshal(b, &m) == nil {
					if v, ok := m["adminPassword"].(string); ok { pw = v }
					if v, ok := m["admin_password"].(string); ok { pw = v }
				}
				c.Request.Body = io.NopCloser(ioReader(b))
			}
		}
		if pw != adminPassword {
			c.AbortWithStatusJSON(http.StatusForbidden, gin.H{"error": "invalid admin password"})
			return
		}
		c.Next()
	}
}

type byteReader struct{ data []byte; pos int }

func (r *byteReader) Read(p []byte) (int, error) {
	if r.pos >= len(r.data) { return 0, io.EOF }
	n := copy(p, r.data[r.pos:])
	r.pos += n
	return n, nil
}

func ioReader(b []byte) *byteReader { return &byteReader{data: b} }
