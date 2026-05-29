// Package api 实现了 HTTP API 服务器
package api

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/prometheus/client_golang/prometheus/promhttp"
	"github.com/sovexis/node/internal/discovery"
	"github.com/sovexis/node/internal/noise"
	"github.com/sovexis/node/internal/storage"
	"github.com/sovexis/node/internal/trust"
	"github.com/sovexis/node/internal/tss"
)

type Dependencies struct {
	NoiseManager *noise.SessionManager
	Storage      *storage.PebbleProvider
	Signer       *tss.Signer
	Scorer       *trust.Scorer
	Discovery    *discovery.MdnsService
	DataDir      string
}

type Server struct {
	deps   *Dependencies
	router *gin.Engine
}

func NewServer(port int, deps *Dependencies) *Server {
	gin.SetMode(gin.ReleaseMode)
	router := gin.New()
	router.Use(gin.Recovery())
	router.Use(requestLogger())
	router.Use(nulByteFilter())

	s := &Server{deps: deps, router: router}
	s.registerRoutes()
	return s
}

func (s *Server) Router() *gin.Engine {
	return s.router
}

func (s *Server) registerRoutes() {
	s.router.GET("/healthz", s.handleLiveness)
	s.router.GET("/readyz", s.handleReadiness)
	s.router.GET("/metrics", gin.WrapH(promhttp.Handler()))

	noiseGroup := s.router.Group("/noise")
	noiseGroup.Use(rateLimiter(5, time.Minute))
	noiseGroup.POST("/handshake", s.handleNoiseHandshake)

	storageGroup := s.router.Group("/storage")
	storageGroup.Use(rateLimiter(10, time.Second))
	storageGroup.Use(noiseAuth(s.deps.NoiseManager))
	storageGroup.POST("/store", s.handleStorageStore)
	storageGroup.GET("/retrieve/:shardID", s.handleStorageRetrieve)
	storageGroup.DELETE("/delete/:shardID", s.handleStorageDelete)
	storageGroup.POST("/proof", s.handleStorageProof)

	tssGroup := s.router.Group("/tss")
	tssGroup.Use(rateLimiter(10, time.Second))
	tssGroup.Use(noiseAuth(s.deps.NoiseManager))
	tssGroup.POST("/keygen", s.handleTSSKeygen)
	tssGroup.POST("/sign", s.handleTSSSign)

	trustGroup := s.router.Group("/trust")
	trustGroup.GET("/score/:nodeID", s.handleTrustScore)

	discoveryGroup := s.router.Group("/discovery")
	discoveryGroup.GET("/nodes", s.handleDiscoveryNodes)
}

func (s *Server) handleLiveness(c *gin.Context) {
	pubKey := base64.StdEncoding.EncodeToString(s.deps.NoiseManager.GetStaticPublicKey())
	nodeDid := "node:" + hexSha256(pubKey)[:16]
	c.JSON(http.StatusOK, gin.H{
		"status":    "alive",
		"version":   "0.1.0",
		"timestamp": time.Now().Unix(),
		"publicKey": pubKey,
		"did":       nodeDid,
	})
}

func (s *Server) handleReadiness(c *gin.Context) {
	if s.deps.Storage == nil {
		c.JSON(http.StatusServiceUnavailable, gin.H{"status": "not_ready", "reason": "storage not initialized"})
		return
	}
	if s.deps.NoiseManager == nil {
		c.JSON(http.StatusServiceUnavailable, gin.H{"status": "not_ready", "reason": "noise not initialized"})
		return
	}
	c.JSON(http.StatusOK, gin.H{
		"status":    "ready",
		"version":   "0.1.0",
		"timestamp": time.Now().Unix(),
	})
}

type HandshakeRequest struct {
	PeerPublicKey string `json:"peerPublicKey"`
}

type HandshakeResponse struct {
	SessionID        string `json:"sessionID"`
	ResponderPubKey  string `json:"responderPubKey"`
}

func (s *Server) handleNoiseHandshake(c *gin.Context) {
	var req HandshakeRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid request"})
		return
	}

	pubKey, err := base64.StdEncoding.DecodeString(req.PeerPublicKey)
	if err != nil || len(pubKey) != 32 {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid public key"})
		return
	}

	session, err := s.deps.NoiseManager.AcceptHandshake(pubKey)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": fmt.Sprintf("handshake failed: %v", err)})
		return
	}

	c.JSON(http.StatusOK, HandshakeResponse{
		SessionID:       session.SessionID,
		ResponderPubKey: base64.StdEncoding.EncodeToString(s.deps.NoiseManager.GetStaticPublicKey()),
	})
}

type StoreRequest struct {
	ShardID string `json:"shardID"`
	Data    string `json:"data"`
}

type StoreResponse struct {
	Receipt *storage.StoreReceipt `json:"receipt"`
}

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

type RetrieveResponse struct {
	ShardID string `json:"shardID"`
	Data    string `json:"data"`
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

type ProofRequest struct {
	ShardID   string `json:"shardID"`
	Challenge string `json:"challenge"`
}

type ProofResponse struct {
	Proof *storage.PoStProof `json:"proof"`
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

type KeygenRequest struct {
	SessionID string `json:"sessionID"`
	PartyCount int   `json:"partyCount"`
}

type KeygenResponse struct {
	Status  string `json:"status"`
	Message string `json:"message,omitempty"`
}

func (s *Server) handleTSSKeygen(c *gin.Context) {
	var req KeygenRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid request"})
		return
	}

	msg, err := s.deps.Signer.InitiateKeygen(req.SessionID, req.PartyCount)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": fmt.Sprintf("keygen failed: %v", err)})
		return
	}

	c.JSON(http.StatusOK, KeygenResponse{Status: "initiated", Message: msg})
}

type SignRequest struct {
	SessionID string `json:"sessionID"`
	Message   string `json:"message"`
}

type SignResponse struct {
	Status    string `json:"status"`
	Signature string `json:"signature,omitempty"`
}

func (s *Server) handleTSSSign(c *gin.Context) {
	var req SignRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid request"})
		return
	}

	msg, err := base64.StdEncoding.DecodeString(req.Message)
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid message encoding"})
		return
	}

	sig, err := s.deps.Signer.Sign(req.SessionID, msg)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": fmt.Sprintf("sign failed: %v", err)})
		return
	}

	c.JSON(http.StatusOK, SignResponse{
		Status:    "completed",
		Signature: base64.StdEncoding.EncodeToString(sig),
	})
}

type ScoreResponse struct {
	NodeID string `json:"nodeID"`
	Score  int    `json:"score"`
	Level  string `json:"level"`
}

func (s *Server) handleTrustScore(c *gin.Context) {
	nodeID := c.Param("nodeID")
	score, level := s.deps.Scorer.GetScore(nodeID)
	c.JSON(http.StatusOK, ScoreResponse{
		NodeID: nodeID,
		Score:  score,
		Level:  level,
	})
}

func requestLogger() gin.HandlerFunc {
	return func(c *gin.Context) {
		start := time.Now()
		path := c.Request.URL.Path
		c.Next()
		latency := time.Since(start)
		log.Printf("[API] %s %s %d %v", c.Request.Method, path, c.Writer.Status(), latency)
	}
}

func nulByteFilter() gin.HandlerFunc {
	return func(c *gin.Context) {
		if strings.Contains(c.Request.URL.Path, "\x00") {
			c.AbortWithStatusJSON(http.StatusBadRequest, gin.H{"error": "invalid path"})
			return
		}
		if c.Request.ContentLength > 10*1024*1024 {
			c.AbortWithStatusJSON(http.StatusRequestEntityTooLarge, gin.H{"error": "request too large"})
			return
		}
		if c.Request.Body != nil {
			body, err := io.ReadAll(io.LimitReader(c.Request.Body, 10*1024*1024))
			if err != nil {
				c.AbortWithStatusJSON(http.StatusBadRequest, gin.H{"error": "failed to read body"})
				return
			}
			if bytes.Contains(body, []byte{0}) {
				c.AbortWithStatusJSON(http.StatusBadRequest, gin.H{"error": "nul byte not allowed"})
				return
			}
			c.Request.Body = io.NopCloser(bytes.NewBuffer(body))
		}
		c.Next()
	}
}

func rateLimiter(limit int, window time.Duration) gin.HandlerFunc {
	type entry struct {
		count   int
		resetAt time.Time
	}
	entries := make(map[string]*entry)
	mu := &sync.Mutex{}

	return func(c *gin.Context) {
		key := c.ClientIP()
		now := time.Now()

		mu.Lock()
		e, ok := entries[key]
		if !ok || now.After(e.resetAt) {
			entries[key] = &entry{count: 1, resetAt: now.Add(window)}
			mu.Unlock()
			c.Next()
			return
		}
		if e.count >= limit {
			mu.Unlock()
			c.AbortWithStatusJSON(http.StatusTooManyRequests, gin.H{"error": "rate limit exceeded"})
			return
		}
		e.count++
		mu.Unlock()
		c.Next()
	}
}

func noiseAuth(mgr *noise.SessionManager) gin.HandlerFunc {
	return func(c *gin.Context) {
		sessionID := c.GetHeader("X-Session-ID")
		if sessionID == "" {
			c.AbortWithStatusJSON(http.StatusUnauthorized, gin.H{"error": "missing session ID"})
			return
		}
		session, err := mgr.GetSession(sessionID)
		if err != nil {
			c.AbortWithStatusJSON(http.StatusUnauthorized, gin.H{"error": "invalid session"})
			return
		}
		c.Set("noise_session", session)
		c.Next()
	}
}

// handleDiscoveryNodes 返回发现的局域网节点列表
func (s *Server) handleDiscoveryNodes(c *gin.Context) {
	if s.deps.Discovery == nil {
		c.JSON(http.StatusServiceUnavailable, gin.H{"error": "discovery not initialized"})
		return
	}

	peers := s.deps.Discovery.GetPeers()

	// 转换为 API 响应格式
	type PeerResponse struct {
		Hostname string `json:"hostname"`
		IP       string `json:"ip"`
		Port     int    `json:"port"`
		DID      string `json:"did"`
		Version  string `json:"version"`
		SeenAt   int64  `json:"seenAt"`
	}

	response := make([]PeerResponse, 0, len(peers))
	for _, peer := range peers {
		response = append(response, PeerResponse{
			Hostname: peer.Hostname,
			IP:       peer.IP.String(),
			Port:     peer.Port,
			DID:      peer.DID,
			Version:  peer.Version,
			SeenAt:   peer.SeenAt.Unix(),
		})
	}

	c.JSON(http.StatusOK, gin.H{
		"nodes": response,
		"count": len(response),
	})
}

func decodeBase64(s string) ([]byte, error) {
	return base64.StdEncoding.DecodeString(s)
}

func encodeBase64(data []byte) string {
	return base64.StdEncoding.EncodeToString(data)
}

func hexSha256(s string) string {
	h := sha256.Sum256([]byte(s))
	return hex.EncodeToString(h[:])
}

var _ = context.Background // avoid unused import warning
