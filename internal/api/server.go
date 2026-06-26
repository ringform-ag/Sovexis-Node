// Package api 实现了 HTTP API 服务器
package api

import (
	"bytes"
	"context"
	"encoding/base64"
	"io"
	"log"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/prometheus/client_golang/prometheus/promhttp"
	creds "github.com/sovexis/node/internal/butler/credential"
	"github.com/sovexis/node/internal/discovery"
	seclog "github.com/sovexis/node/internal/log"
	"github.com/sovexis/node/internal/node"
	"github.com/sovexis/node/internal/noise"
	"github.com/sovexis/node/internal/p2p"
	"github.com/sovexis/node/internal/payment"
	"github.com/sovexis/node/internal/steward"
	"github.com/sovexis/node/internal/storage"
	syncstore "github.com/sovexis/node/internal/sync"
	"github.com/sovexis/node/internal/trust"
	"github.com/sovexis/node/internal/tss"
)

// Dependencies 注入到 Server 的基础设施依赖
type Dependencies struct {
	NoiseManager      *noise.SessionManager
	Storage           *storage.PebbleProvider
	Signer            *tss.Signer
	Scorer            *trust.Scorer
	Discovery         *discovery.MdnsService
	SecureLogger      *seclog.SecureLogger
	Ledger            *payment.Ledger
	BindingManager    *node.BindingManager
	TrustSyncMgr      *p2p.TrustSyncManager
	CredentialManager *creds.CredentialManager // SYNC-001
	Contracts         *storage.ContractManager
	ProofMgr          *storage.ProofManager
	StewardMgr        *steward.Manager
	StewardshipSt     *steward.StewardshipStore
	ModelMgr          *steward.ModelManager
	DirectivesChk     *steward.DirectivesChecker
	MemoryStore       *steward.MemoryStore
	StakingMgr        *node.StakingManager
	SyncStore         *syncstore.Store
	SpaceClaimed      int64
	BidEngine         *node.BidEngine         // Phase 2
	RevenueLedger     *node.RevenueLedger     // Phase 2
	BioRegistry       *trust.BioRegistry      // Phase 3
	DataDir           string
}

// Server HTTP API 服务器
type Server struct {
	deps   *Dependencies
	router *gin.Engine
}

// NewServer 创建服务器实例并注册所有路由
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

// Router 返回 gin 路由引擎
func (s *Server) Router() *gin.Engine {
	return s.router
}

// registerRoutes 注册所有 HTTP 路由
func (s *Server) registerRoutes() {
	// 公开端点
	s.router.GET("/healthz", s.handleLiveness)
	s.router.GET("/readyz", s.handleReadiness)
	s.router.GET("/metrics", gin.WrapH(promhttp.Handler()))

	// Noise 握手（公开 + 限流）
	noiseGroup := s.router.Group("/noise")
	noiseGroup.Use(rateLimiter(5, time.Minute))
	noiseGroup.POST("/handshake", s.handleNoiseHandshake)

	// P2P 握手（公开 + 限流）
	p2pGroup := s.router.Group("/p2p")
	p2pGroup.Use(rateLimiter(5, time.Minute))
	p2pGroup.POST("/handshake", s.handleP2PHandshake)
	p2pGroup.POST("/message", s.handleP2PMessage)
	p2pGroup.GET("/status", s.handleP2PStatus)

	// P2P 同步（P0-4: Noise 认证 + 限流）
	p2pSyncGroup := s.router.Group("/p2p")
	p2pSyncGroup.Use(rateLimiter(5, time.Minute))
	p2pSyncGroup.Use(noiseAuth(s.deps.NoiseManager))
	p2pSyncGroup.POST("/sync/trust", s.handleP2PSyncTrust)
	p2pSyncGroup.POST("/broadcast/malicious", s.handleP2PBroadcastMalicious)
	p2pSyncGroup.GET("/peers", s.handleP2PPeers)
	p2pSyncGroup.POST("/peers/register", s.handleP2PPeersRegister)
	p2pSyncGroup.POST("/peers/remove", s.handleP2PPeersRemove)

	// 存储（Noise 认证 + 限流）
	storageGroup := s.router.Group("/storage")
	storageGroup.Use(rateLimiter(10, time.Second))
	storageGroup.Use(noiseAuth(s.deps.NoiseManager))
	storageGroup.POST("/store", s.handleStorageStore)
	storageGroup.GET("/retrieve/:shardID", s.handleStorageRetrieve)
	storageGroup.DELETE("/delete/:shardID", s.handleStorageDelete)
	storageGroup.POST("/proof", s.handleStorageProof)

	// 存储市场（P2.1）
	storageGroup.GET("/contracts", s.handleStorageContracts)
	storageGroup.POST("/contracts/create", s.handleStorageContractsCreate)
	storageGroup.POST("/contracts/:id/accept", s.handleStorageContractAccept)
	storageGroup.GET("/contracts/:id/status", s.handleStorageContractStatus)
	storageGroup.POST("/contracts/:id/dispute", s.handleStorageContractDispute)
	storageGroup.POST("/contracts/:id/cancel", s.handleStorageContractCancel)
	storageGroup.POST("/proof/submit", s.handleStorageProofSubmit)
	storageGroup.POST("/proof/verify", s.handleStorageProofVerify)
	storageGroup.POST("/challenge", s.handleStorageChallenge)
	storageGroup.GET("/market/stats", s.handleStorageMarketStats)

	// TSS（Noise 认证 + 限流）
	tssGroup := s.router.Group("/tss")
	tssGroup.Use(rateLimiter(10, time.Second))
	tssGroup.Use(noiseAuth(s.deps.NoiseManager))
	tssGroup.POST("/keygen", s.handleTSSKeygen)
	tssGroup.POST("/sign", s.handleTSSSign)

	// 信任评分（P3 SO-03b: Noise 认证 + 限流）
	trustGroup := s.router.Group("/trust")
	trustGroup.Use(rateLimiter(10, time.Second))
	trustGroup.Use(noiseAuth(s.deps.NoiseManager))
	trustGroup.GET("/score/:nodeID", s.handleTrustScore)
	trustGroup.GET("/profile/:nodeDid", s.handleTrustProfile)
	trustGroup.GET("/leaderboard", s.handleTrustLeaderboard)
	trustGroup.POST("/report", s.handleTrustReport)
	trustGroup.POST("/mark-malicious", s.handleTrustMarkMalicious)

	// 支付（Noise 认证）
	paymentGroup := s.router.Group("/payment")
	paymentGroup.Use(noiseAuth(s.deps.NoiseManager))
	paymentGroup.POST("/submit", s.handlePaymentSubmit)
	paymentGroup.GET("/status/:txId", s.handlePaymentStatus)
	paymentGroup.GET("/pending", s.handlePaymentPending)
	paymentGroup.POST("/cancel/:txId", s.handlePaymentCancel)
	paymentGroup.GET("/history/:did", s.handlePaymentHistory)
	paymentGroup.GET("/balance/:did", s.handlePaymentBalance)

	// 节点绑定
	bindingGroup := s.router.Group("/binding")
	bindingGroup.POST("/verify", s.handleBindingVerify)
	bindingGroup.GET("/status", s.handleBindingStatus)
	bindingGroup.POST("/reset", s.handleBindingReset)
	bindingGroup.GET("/public-key", s.handleBindingPublicKey)
	bindingGroup.POST("/migrate", s.handleBindingMigrate)

	// 节点信息（公开 + 限流）
	nodeGroup := s.router.Group("/api/v1/node")
	nodeGroup.Use(rateLimiter(30, time.Minute))
	nodeGroup.GET("/capabilities", s.handleNodeCapabilities)
	nodeGroup.GET("/info", s.handleNodeInfo)
	nodeGroup.GET("/name", s.handleNodeNameGet)
	nodeGroup.POST("/name", s.handleNodeNameSet)

	// 公开管家AI对话端点 (rate-limited for Android clients)
	stewardPublicGroup := s.router.Group("/api/v1/steward")
	stewardPublicGroup.Use(rateLimiter(30, time.Minute))
	stewardPublicGroup.POST("/chat", s.handleStewardChat)

	// WebSocket 实时通知
	s.router.GET("/ws", s.handleWS)

	// 管家AI（Noise 认证）
	stewardGroup := s.router.Group("/steward")
	stewardGroup.Use(noiseAuth(s.deps.NoiseManager))
	stewardGroup.POST("/migrate/outbound", s.handleStewardMigrateOutbound)
	stewardGroup.POST("/migrate/inbound", s.handleStewardMigrateInbound)
	stewardGroup.POST("/migrate/finalize", s.handleStewardMigrateFinalize)
	stewardGroup.GET("/migrate/status", s.handleStewardMigrationStatus)
	stewardGroup.POST("/recover/file", s.handleStewardRecoverFile)
	stewardGroup.POST("/recover/fresh", s.handleStewardFreshStart)
	stewardGroup.GET("/verification", s.handleStewardVerification)
	stewardGroup.POST("/verification/end", s.handleStewardEndVerification)
	stewardGroup.POST("/verification/extend", s.handleStewardExtendVerification)
	stewardGroup.GET("/persona", s.handleStewardPersona)
	stewardGroup.GET("/status", s.handleStewardStatus)
	stewardGroup.GET("/stewardship", s.handleStewardStewardshipGET)
	stewardGroup.POST("/stewardship", s.handleStewardStewardshipPOST)
	stewardGroup.GET("/model/info", s.handleStewardModelInfo)
	stewardGroup.POST("/model/load", s.handleStewardModelLoad)
	stewardGroup.POST("/model/unload", s.handleStewardModelUnload)
	stewardGroup.POST("/activate", s.handleStewardActivate)
	stewardGroup.POST("/deactivate", s.handleStewardDeactivate)
	stewardGroup.GET("/directives", s.handleStewardDirectives)
	stewardGroup.POST("/chat", s.handleStewardChat) // AN-07a: Android chat endpoint

	// 记忆管理路由
	s.RegisterMemoryRoutes(stewardGroup)

	// 仲裁（P3 SO-03b: Noise 认证）
	arbGroup := s.router.Group("/arbitration")
	arbGroup.Use(rateLimiter(10, time.Second))
	arbGroup.Use(noiseAuth(s.deps.NoiseManager))
	arbGroup.GET("/status", s.handleArbitrationStatus)
	arbGroup.POST("/dispute", s.handleArbitrationDispute)
	arbGroup.GET("/ruling/:caseId", s.handleArbitrationRuling)

	// 可验证凭证 (AN-06: Noise 认证)
	credGroup := s.router.Group("/credentials")
	credGroup.Use(rateLimiter(10, time.Second))
	credGroup.Use(noiseAuth(s.deps.NoiseManager))
	credGroup.POST("/issue", s.handleCredentialIssue)
	credGroup.POST("/present", s.handleCredentialPresent)
	credGroup.POST("/verify", s.handleCredentialVerify)
	credGroup.GET("/list/:did", s.handleCredentialList)

	// 同步（保险箱 + 凭证同步 — Phase 1 创始版）
	// /sync/* 仅接受已绑定 (BOUND) 节点的请求。Noise 认证 + 绑定状态检查。
	syncGroup := s.router.Group("/sync")
	syncGroup.Use(rateLimiter(20, time.Second))
	syncGroup.Use(s.syncTokenAuth())
	syncGroup.Use(s.bindingCheckMiddleware())
	syncGroup.POST("/vault/receive", s.handleSyncReceiveVault)
	syncGroup.GET("/vault/list", s.handleSyncListVault)
	syncGroup.GET("/vault/:id", s.handleSyncGetVault)
	syncGroup.DELETE("/vault/:id", s.handleSyncDeleteVault)
	syncGroup.POST("/credentials/receive", s.handleSyncReceiveCredential)
	syncGroup.GET("/credentials/list", s.handleSyncListCredentials)
	syncGroup.GET("/status", s.handleSyncStatus)
	syncGroup.GET("/manifest/:type", s.handleSyncManifest)

	storageAdminGroup := s.router.Group("/storage/admin")
	storageAdminGroup.Use(noiseAuth(s.deps.NoiseManager))
	storageAdminGroup.GET("/space", s.handleStorageAdminSpace)
	storageAdminGroup.POST("/validate", s.handleStorageAdminValidate)
	storageAdminGroup.POST("/claim", s.handleStorageAdminClaim)

	// 质押
	stakingGroup := s.router.Group("/staking")
	stakingGroup.Use(noiseAuth(s.deps.NoiseManager))
	stakingGroup.GET("/info/:did", s.handleStakingInfo)
	stakingGroup.POST("/lock", s.handleStakingLock)
	stakingGroup.POST("/release", s.handleStakingRelease)
	stakingGroup.POST("/slash", s.handleStakingSlash)

	// 发现（公开）
	s.router.GET("/discovery/nodes", s.handleDiscoveryNodes)

	// 安全日志（Noise 认证）
	logGroup := s.router.Group("/log")
	logGroup.Use(noiseAuth(s.deps.NoiseManager))
	logGroup.POST("/query", s.handleLogQuery)
	logGroup.POST("/export", s.handleLogExport)
}

// ── 中间件 ──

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

// ── 工具函数 ──

func encodeBase64(data []byte) string {
	return base64.StdEncoding.EncodeToString(data)
}

func decodeBase64(s string) ([]byte, error) {
	return base64.StdEncoding.DecodeString(s)
}

var _ = context.Background // avoid unused import warning
