package api

import (
	"encoding/base64"
	"errors"
	"fmt"
	"net/http"
	"strings"

	"github.com/gin-gonic/gin"
	"github.com/sovexis/node/internal/storage"
)

// ── 存储请求/响应类型 ──

type StoreRequest struct {
	ShardID string `json:"shardID"`
	Data    string `json:"data"`
}

type StoreResponse struct {
	Receipt *storage.StoreReceipt `json:"receipt"`
}

type RetrieveResponse struct {
	ShardID string `json:"shardID"`
	Data    string `json:"data"`
}

type ProofRequest struct {
	ShardID   string `json:"shardID"`
	Challenge string `json:"challenge"`
}

type ProofResponse struct {
	Proof *storage.PoStProof `json:"proof"`
}

// ── 存储处理器 ──

func (s *Server) handleStorageStore(c *gin.Context) {
	var req StoreRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid request"})
		return
	}

	if len(req.ShardID) == 0 || strings.Contains(req.ShardID, "\x00") {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid shardID"})
		return
	}

	data, err := base64.StdEncoding.DecodeString(req.Data)
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid data encoding"})
		return
	}

	receipt, err := s.deps.Storage.Store(req.ShardID, data)
	if err != nil {
		if errors.Is(err, storage.ErrShardTooLarge) {
			c.JSON(http.StatusRequestEntityTooLarge, gin.H{"error": "data too large (max 10MB)"})
			return
		}
		c.JSON(http.StatusInternalServerError, gin.H{"error": fmt.Sprintf("store failed: %v", err)})
		return
	}

	c.JSON(http.StatusOK, StoreResponse{Receipt: receipt})
}

func (s *Server) handleStorageRetrieve(c *gin.Context) {
	shardID := c.Param("shardID")

	if strings.Contains(shardID, "\x00") {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid shardID"})
		return
	}

	data, err := s.deps.Storage.Retrieve(shardID)
	if err != nil {
		if errors.Is(err, storage.ErrShardNotFound) {
			c.JSON(http.StatusNotFound, gin.H{"error": "shard not found"})
			return
		}
		c.JSON(http.StatusInternalServerError, gin.H{"error": fmt.Sprintf("retrieve failed: %v", err)})
		return
	}

	c.JSON(http.StatusOK, RetrieveResponse{
		ShardID: shardID,
		Data:    base64.StdEncoding.EncodeToString(data),
	})
}

func (s *Server) handleStorageDelete(c *gin.Context) {
	shardID := c.Param("shardID")

	if strings.Contains(shardID, "\x00") {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid shardID"})
		return
	}

	if err := s.deps.Storage.Delete(shardID); err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": fmt.Sprintf("delete failed: %v", err)})
		return
	}

	c.JSON(http.StatusOK, gin.H{"status": "deleted", "shardID": shardID})
}

func (s *Server) handleStorageProof(c *gin.Context) {
	var req ProofRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid request"})
		return
	}

	challenge, err := base64.StdEncoding.DecodeString(req.Challenge)
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid challenge encoding"})
		return
	}

	proof, err := s.deps.Storage.GeneratePoSt(req.ShardID, challenge)
	if err != nil {
		if errors.Is(err, storage.ErrShardNotFound) {
			c.JSON(http.StatusNotFound, gin.H{"error": "shard not found"})
			return
		}
		c.JSON(http.StatusInternalServerError, gin.H{"error": fmt.Sprintf("generate proof failed: %v", err)})
		return
	}

	c.JSON(http.StatusOK, ProofResponse{Proof: proof})
}
