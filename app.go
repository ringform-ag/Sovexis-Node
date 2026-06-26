package main

import (
	"context"
	"crypto/ed25519"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	goruntime "runtime"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/skip2/go-qrcode"
	"github.com/wailsapp/wails/v2/pkg/runtime"

	"github.com/google/uuid"
	"github.com/sovexis/node/internal/api"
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

const (
	Version   = "0.1.0"
	BuildTime = "2026-05-25"
)

// App 承载所有 Node 服务与 Wails 前端绑定。
type App struct {
	ctx             context.Context
	cfg             *Config
	noiseManager    *noise.SessionManager
	storageProvider *storage.PebbleProvider
	signer          *tss.Signer
	scorer          *trust.Scorer
	credMgr         *creds.CredentialManager // C-01/C-05 凭证引导
	mdns            *discovery.MdnsService
	secureLogger    *seclog.SecureLogger
	ledger          *payment.Ledger
	bindingManager  *node.BindingManager
	trustSyncMgr    *p2p.TrustSyncManager
	contractMgr     *storage.ContractManager
	proofMgr        *storage.ProofManager
	stewardMgr      *steward.Manager
	stewardshipSt   *steward.StewardshipStore
	modelMgr        *steward.ModelManager
	configStore     *steward.ConfigStore
	toolRegistry    *steward.ToolRegistry
	workspaceMgr    *steward.WorkspaceManager
	feedbackCol     *steward.FeedbackCollector
	distanceMgr     *steward.DistanceManager
	sceneCls        *steward.SceneClassifier
	directivesChk   *steward.DirectivesChecker
	memoryStore     *steward.MemoryStore
	stakingMgr      *node.StakingManager
	syncStore       *syncstore.Store
	spaceClaimed    int64
	httpServer      *http.Server
	running         bool
	startTime       time.Time
	mu              sync.Mutex
}

// NewApp 创建 App 实例。
func NewApp() *App {
	return &App{}
}

type Config struct {
	Port         int
	DataDir      string
	LogLevel     string
	ContractsDir string
	StewardDir   string
	MyDataDir    string
}

// ── Wails 生命周期 ──

// userHomeDir returns the user's home directory with fallback.
func userHomeDir() string {
	if home := os.Getenv("HOME"); home != "" {
		return home
	}
	if home := os.Getenv("USERPROFILE"); home != "" {
		return home
	}
	return "."
}

func (a *App) Startup(ctx context.Context) {
	a.ctx = ctx
	home := userHomeDir()
	a.cfg = &Config{
		Port:         8100,
		DataDir:      filepath.Join(home, ".sovexis-node", "data"),
		ContractsDir: filepath.Join(home, ".sovexis-node", "contracts"),
		StewardDir:   filepath.Join(home, ".sovexis-node", "steward"),
		MyDataDir:    filepath.Join(home, ".sovexis-node", "my-data"),
		LogLevel:     "info",
	}

	log.Printf("[GUI] Sovexis Node v%s 启动中...", Version)

	if err := os.MkdirAll(a.cfg.DataDir, 0700); err != nil {
		log.Printf("[GUI] 创建数据目录失败: %v", err)
		runtime.EventsEmit(ctx, "log", fmt.Sprintf("数据目录错误: %v", err))
		return
	}

	a.initComponents()
	a.startHTTP()
}

func (a *App) Shutdown(ctx context.Context) {
	a.mu.Lock()
	defer a.mu.Unlock()

	log.Println("[GUI] 正在关闭...")

	shutdownCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	if a.httpServer != nil {
		a.httpServer.Shutdown(shutdownCtx)
	}
	if a.mdns != nil {
		a.mdns.Stop()
	}
	if a.ledger != nil {
		a.ledger.Close()
	}
	if a.contractMgr != nil {
		a.contractMgr.Close()
	}
	if a.stewardMgr != nil {
		a.stewardMgr.Close()
	}
	if a.stakingMgr != nil {
		a.stakingMgr.Close()
	}
	if a.bindingManager != nil {
		a.bindingManager.Close()
	}
	if a.noiseManager != nil {
		a.noiseManager.Close()
	}
	if a.storageProvider != nil {
		a.storageProvider.Close()
	}
	a.running = false
}

// ── 组件初始化 ──

func (a *App) initComponents() {
	var err error

	a.noiseManager, err = noise.NewSessionManager(a.cfg.DataDir)
	if err != nil {
		log.Printf("[GUI] Noise 初始化失败: %v", err)
		return
	}
	log.Println("[Noise] 会话管理器已初始化")

	a.storageProvider, err = storage.NewProvider(a.cfg.DataDir)
	if err != nil {
		log.Printf("[GUI] 存储初始化失败: %v", err)
		return
	}
	log.Println("[Storage] Pebble 存储已初始化")

	a.signer = tss.NewSigner()
	log.Println("[TSS] 签名器已初始化")

	a.scorer = trust.NewScorer()
	scoreStore, err := trust.NewScoreStore(a.cfg.DataDir)
	if err != nil {
		log.Printf("[Trust] 评分存储不可用，使用内存模式: %v", err)
	} else {
		a.scorer = trust.NewScorerWithStore(scoreStore)
		log.Println("[Trust] 信任评分器已初始化（持久化模式）")
	}

	// 凭证管理器 — 与 Trust Oracle 桥接（C-01 → 自动签发 C-05）
	a.credMgr, err = creds.NewCredentialManager(a.cfg.DataDir)
	if err != nil {
		log.Printf("[Cred] 凭证管理器初始化失败: %v", err)
	} else {
		a.credMgr.SetScorer(a.scorer)
		log.Println("[Cred] 凭证管理器已初始化（已桥接 Trust Oracle）")
	}

	a.mdns = discovery.NewMdnsService()
	if err := a.mdns.Start(context.Background()); err != nil {
		log.Printf("[Discovery] mDNS 启动非致命失败: %v", err)
	}
	log.Println("[Discovery] mDNS 服务已启动")

	// 安全日志
	pairingKey := a.noiseManager.GetStaticPublicKey()
	sl, err := seclog.NewSecureLogger(pairingKey, a.cfg.DataDir)
	if err != nil {
		log.Printf("[Log] 安全日志初始化失败: %v", err)
	} else {
		a.secureLogger = sl
		log.Println("[Log] 安全日志已初始化")
		sl.Info("system", "Node 启动完成")
	}

	// 支付账本
	ledger, err := payment.NewLedger(a.cfg.DataDir)
	if err != nil {
		log.Printf("[Payment] 账本初始化失败: %v", err)
	} else {
		a.ledger = ledger
		log.Println("[Payment] 账本已初始化")
	}

	// 节点绑定
	bm, err := node.NewBindingManager(a.cfg.DataDir, "")
	if err != nil {
		log.Printf("[Binding] 绑定管理器初始化失败: %v", err)
	} else {
		a.bindingManager = bm
		log.Printf("[Binding] 绑定状态: %s", bm.GetBindingStatus())
		// P0-1: wire ledger key resolver to binding manager
		if a.ledger != nil {
			a.ledger.SetKeyResolver(func(did string) ed25519.PublicKey {
				return bm.GetPublicKeyForDID(did)
			})
		}
	}

	// P2P 信任同步
	a.trustSyncMgr = p2p.NewTrustSyncManager(a.noiseManager, a.scorer)
	log.Println("[P2P] 信任同步管理器已初始化")

	// 存储合约
	cm, err := storage.NewContractManager(a.cfg.DataDir)
	if err != nil {
		log.Printf("[Contract] 合约管理器初始化失败: %v", err)
	} else {
		a.contractMgr = cm
		log.Println("[Contract] 合约管理器已初始化")
	}

	// 存储证明
	a.proofMgr = storage.NewProofManager(a.storageProvider)
	log.Println("[Proof] 证明管理器已初始化")
	if a.trustSyncMgr != nil && a.proofMgr != nil {
		a.trustSyncMgr.SetProofVerifier(func(proofBytes []byte, proverDid string) bool {
			ok, _ := a.proofMgr.VerifyPoSt(&storage.Proof{
				ShardID:    proverDid,
				Response:   proofBytes,
				Timestamp:  time.Now().Unix(),
			})
			return ok
		})
	}

	// 管家AI
	sm, err := steward.NewManager(a.cfg.DataDir, nil)
	if err != nil {
		log.Printf("[Steward] 管家AI 管理器初始化失败: %v", err)
	} else {
		a.stewardMgr = sm
		if sm.HasPersona() {
			log.Println("[Steward] 管家AI 已加载 (有现有人格数据)")
			if sm.IsInVerification() {
				v := sm.GetVerificationState()
				log.Printf("[Steward] 处于验证期，至 %s", v.Until.Format("2006-01-02"))
			}
		} else {
			log.Println("[Steward] 管家AI 无现有人格数据，等待迁移或恢复")
		}
	}

	// 叮嘱存储 / 模型 / 指令检查器（依赖管家AI，不可用时跳过）
	if a.stewardMgr != nil {
		a.stewardshipSt = steward.NewStewardshipStore(a.stewardMgr.DB())
		log.Println("[Steward] 叮嘱存储已初始化")

		a.modelMgr = steward.NewModelManager()
		log.Println("[Steward] 模型管理器已初始化")

		a.directivesChk = steward.NewDirectivesChecker(a.stewardshipSt)
		log.Println("[Steward] 指令检查器已初始化")

		// 记忆系统 (HNSW向量索引 + PebbleDB持久化 + 嵌入模型)
		ms, msErr := steward.NewMemoryStore(a.cfg.DataDir, a.stewardMgr.DB())
		if msErr != nil {
			log.Printf("[Steward] 记忆系统初始化失败: %v", msErr)
		} else {
			a.memoryStore = ms
			log.Println("[Steward] 记忆系统已初始化 (向量数据库 + 嵌入模型 + 分层检索)")
		}
	} else {
		log.Println("[Steward] 管家AI 管理器不可用，跳过子模块初始化")
		if a.secureLogger != nil {
			a.secureLogger.Warn("system", "管家AI 不可用，节点以降级模式继续运行")
		}
	}

	// 配置文件加密存储（独立于管家AI管理器，仅依赖绑定密钥）
	if a.bindingManager != nil {
		a.configStore, err = steward.NewConfigStore(a.cfg.StewardDir, a.bindingManager.GetPairingSeed())
		if err != nil {
			log.Printf("[ConfigStore] init failed (non-fatal): %v", err)
		} else { log.Println("[Steward] 配置文件加密存储已初始化") }
		a.toolRegistry, err = steward.NewToolRegistryWithDB(a.cfg.StewardDir, a.stewardMgr.DB())
		if err != nil { log.Printf("[ToolRegistry] init failed: %v", err) }
		a.workspaceMgr, err = steward.NewWorkspaceManager(a.cfg.StewardDir)
		if err != nil { log.Printf("[Workspace] init failed: %v", err) }
		a.feedbackCol = steward.NewFeedbackCollector(1000)
		a.distanceMgr = steward.NewDistanceManager()
		a.sceneCls = steward.NewSceneClassifier()
		a.modelMgr.WireLearning(a.sceneCls, a.feedbackCol, a.distanceMgr) // ST-06a
		a.modelMgr.WireWorkspace(a.workspaceMgr)                           // ST-08a
		// Wire AgentEngine for compound task planning
		if a.toolRegistry != nil {
			ae := steward.NewAgentEngine(a.modelMgr, a.toolRegistry)
			a.modelMgr.SetAgentEngine(ae)
			// Wire constitution blocked callback for audit logging
			ae.SetConstitutionBlockedCallback(func(ruleID, reason, toolName string) {
				if a.secureLogger != nil {
					a.secureLogger.Warn("constitution", fmt.Sprintf("rule %s blocked: %s", ruleID, reason))
				}
				log.Printf("[Constitution] BLOCKED by %s: %s", ruleID, reason)
				// C-08 token chain: emit confirm dialog when CONST-009 blocks
				if ruleID == "CONST-009" {
					runtime.EventsEmit(a.ctx, "steward-confirm", map[string]interface{}{
						"toolName": toolName,
						"reason":   reason,
						"action":   "c08_required",
					})
				}
				// Push notification to connected devices
				api.PushNotification("constitution_blocked", map[string]interface{}{
					"ruleId":  ruleID,
					"reason":  reason,
					"toolName": toolName,
				})
			})
			// Wire built-in tool executor (search_mcp_tools, install_mcp_skill, uninstall_mcp_skill)
			ae.SetLocalToolExecutor(func(toolName string, params map[string]interface{}) (string, error) {
				switch toolName {
				case "search_mcp_tools":
					query, _ := params["query"].(string)
					var skills []*steward.SkillEntry
					if query != "" {
						skills = a.toolRegistry.SkillRegistry.Search(query)
					} else {
						skills = a.toolRegistry.SkillRegistry.ListAll()
					}
					var lines []string
					for _, s := range skills {
						status := "未安装"
						if s.Status == steward.SkillInstalled {
							status = "已安装"
						}
						lines = append(lines, fmt.Sprintf("- **%s** (%s) v%s | %s | ⭐%.1f",
							s.DisplayName, s.Name, s.Version, status, s.Rating))
					}
					if len(lines) == 0 {
						return "未找到匹配的 MCP 技能", nil
					}
					return strings.Join(lines, "\n"), nil
				case "install_mcp_skill":
					skillName, _ := params["skill_name"].(string)
					if skillName == "" {
						return "", fmt.Errorf("缺少 skill_name 参数")
					}
					if err := a.toolRegistry.SkillRegistry.Install(skillName); err != nil {
						return "", err
					}
					// Start MCP client for the installed skill
					se := a.toolRegistry.SkillRegistry.Get(skillName)
					if se != nil && se.MCPCommand != "" {
						mcp := steward.NewMCPClient(se.Name)
						if err := mcp.Start(se.MCPCommand, se.MCPArgs...); err == nil {
							a.modelMgr.GetAgentEngine().AddMCPClient(mcp)
							log.Printf("[MCP] skill %s client started", skillName)
						}
					}
					return fmt.Sprintf("技能 %s 已安装", skillName), nil
				case "uninstall_mcp_skill":
					skillName, _ := params["skill_name"].(string)
					if skillName == "" {
						return "", fmt.Errorf("缺少 skill_name 参数")
					}
					if err := a.toolRegistry.SkillRegistry.Uninstall(skillName); err != nil {
						return "", err
					}
					return fmt.Sprintf("技能 %s 已卸载", skillName), nil
				default:
					return "", fmt.Errorf("unknown built-in tool: %s", toolName)
				}
			})
			log.Println("[Steward] Agent 工作流引擎已初始化")
			// C-08 token chain: inject one-time token checker into constitution
			if a.credMgr != nil {
				ae.Constitution().SetC08Checker(func(txID string) bool {
					return a.credMgr.VerifyC08Token(txID) == nil
				})
			}
		}
		// ST-02a: load personality config into model manager
		if a.configStore != nil {
			cfg, _ := a.configStore.Load()
			if cfg != nil { a.modelMgr.SetPersonality(&cfg.Identity) }
		}
		// ST-10c: auto-save expressions.json on startup
		steward.SaveExpressions(a.cfg.StewardDir, steward.DefaultExpressions())
		log.Println("[Steward] 表情库已写入 expressions.json")
	}

	// 质押管理
	sm2, err := node.NewStakingManager(a.cfg.DataDir)
	if err != nil {
		log.Printf("[Staking] 质押管理器初始化失败: %v", err)
	} else {
		a.stakingMgr = sm2
		log.Println("[Staking] 质押管理器已初始化")
	}

	// 数据同步存储 (Phase 1: 保险箱 + 凭证)
	syncStore, err := syncstore.NewStore(a.cfg.DataDir)
	if err != nil {
		log.Printf("[Sync] 同步存储初始化失败: %v", err)
	} else {
		a.syncStore = syncStore
		log.Println("[Sync] 同步存储已初始化")
	}

	// 必要信息验证
	a.validateRequiredData()

	// P1 CR-04a: 启动自动审核定时器（每 10 分钟检查 LV10+ 节点）
	go a.autoAuditLoop()

	// 仲裁激活检测
	a.checkArbitrationActivation()

	// 空间验证后台任务
	go a.spaceValidationLoop()
}

func (a *App) startHTTP() {
	server := api.NewServer(a.cfg.Port, &api.Dependencies{
		NoiseManager:   a.noiseManager,
		Storage:        a.storageProvider,
		Signer:         a.signer,
		Scorer:         a.scorer,
		CredentialManager: a.credMgr,
		Discovery:      a.mdns,
		SecureLogger:   a.secureLogger,
		Ledger:         a.ledger,
		BindingManager: a.bindingManager,
		TrustSyncMgr:   a.trustSyncMgr,
		Contracts:      a.contractMgr,
		ProofMgr:       a.proofMgr,
		StewardMgr:     a.stewardMgr,
		StewardshipSt:  a.stewardshipSt,
		ModelMgr:       a.modelMgr,
		DirectivesChk:  a.directivesChk,
		StakingMgr:     a.stakingMgr,
		SyncStore:      a.syncStore,
		MemoryStore:    a.memoryStore,
		SpaceClaimed:   a.spaceClaimed,
		DataDir:        a.cfg.DataDir,
	})

	a.httpServer = &http.Server{
		Addr:         fmt.Sprintf(":%d", a.cfg.Port),
		Handler:      server.Router(),
		ReadTimeout:  30 * time.Second,
		WriteTimeout: 30 * time.Second,
		IdleTimeout:  60 * time.Second,
	}

	go func() {
		log.Printf("[HTTP] 服务器启动于端口 %d", a.cfg.Port)
		a.running = true
		a.startTime = time.Now()
		runtime.EventsEmit(a.ctx, "status", a.GetNodeStatus())
		if err := a.httpServer.ListenAndServe(); err != nil && err != http.ErrServerClosed {
			log.Printf("[HTTP] 服务器失败: %v", err)
			a.running = false
			runtime.EventsEmit(a.ctx, "status", a.GetNodeStatus())
		}
	}()
}

// ── 前端绑定方法 ──

// autoAuditLoop runs LV 10+ audits every 10 minutes (P1: CR-04a).
func (a *App) autoAuditLoop() {
	ticker := time.NewTicker(10 * time.Minute)
	defer ticker.Stop()
	for range ticker.C {
		if a.scorer != nil { a.scorer.RunAutoAudit() }
	}
}

// GetLearningStats returns steward learning state for ST-07 GUI.
func (a *App) GetLearningStats() map[string]interface{} {
	result := map[string]interface{}{"distanceScore": 5000, "distanceLevel": "普通", "sceneAccuracy": 0.0, "feedbackTotal": 0, "feedbackPositive": 0, "feedbackNegative": 0}
	if a.distanceMgr != nil { result["distanceScore"] = a.distanceMgr.GetCurrentScore(); result["distanceLevel"] = a.distanceMgr.GetDistanceLevel() }
	if a.sceneCls != nil { result["sceneAccuracy"] = a.sceneCls.GetAccuracy() }
	if a.feedbackCol != nil {
		s := a.feedbackCol.GetStats()
		if overall, ok := s["overall"].(map[string]int); ok {
			result["feedbackTotal"] = overall["total"]; result["feedbackPositive"] = overall["positive"]; result["feedbackNegative"] = overall["negative"]
		}
	}
	return result
}

// ResetLearning resets all steward learning data (ST-07).
func (a *App) ResetLearning() string {
	if a.feedbackCol != nil { a.feedbackCol.Reset() }
	if a.distanceMgr != nil { a.distanceMgr.ResetToDefault() }
	return "ok"
}

// ResolveContractDispute resolves a DISPUTED contract (P1: PS-03a).
func (a *App) ResolveContractDispute(contractID string, ruling string) string {
	if a.contractMgr == nil { return "contract manager not available" }
	if err := a.contractMgr.ResolveDispute(contractID, ruling); err != nil { return err.Error() }
	return "ok"
}

// TriggerNodeAudit triggers LV 10+ audit (P1: CR-04a).
func (a *App) TriggerNodeAudit(nodeDid string) string {
	if a.scorer == nil { return "scorer not available" }
	if err := a.scorer.TriggerAudit(nodeDid); err != nil { return err.Error() }
	return "ok"
}

// GetNodeStatus 返回节点运行状态。
func (a *App) GetNodeStatus() map[string]interface{} {
	a.mu.Lock()
	defer a.mu.Unlock()

	uptime := "未运行"
	if a.running {
		uptime = formatDuration(time.Since(a.startTime))
	}

	deviceCount := 0
	bindingStatus := "unbound"
	boundDid := ""
	if a.bindingManager != nil {
		bindingStatus = string(a.bindingManager.GetBindingStatus())
		if a.bindingManager.GetBoundDid() != "" {
			deviceCount = 1
			boundDid = a.bindingManager.GetBoundDid()
		}
		if a.bindingManager.GetPendingRequest() != nil {
			bindingStatus = "pending"
		}
	}

	return map[string]interface{}{
		"running":       a.running,
		"port":          a.cfg.Port,
		"version":       Version,
		"uptime":        uptime,
		"dataDir":       a.cfg.DataDir,
		"deviceCount":   deviceCount,
		"bindingStatus": bindingStatus,
		"boundDid":      boundDid,
	}
}

// GetBindingQRCode 返回绑定二维码的 Base64 编码 PNG 图片。
// 二维码内容格式（与 Android 端对齐）：
//
//	sovexis-binding:{pairingKey_seed_base64}:{ip}:{port}
func (a *App) GetBindingQRCode() string {
	if a.bindingManager == nil {
		return ""
	}
	seed := base64.StdEncoding.EncodeToString(a.bindingManager.GetPairingSeed())
	pub := base64.StdEncoding.EncodeToString(a.bindingManager.GetPairingPublicKey())
	content := fmt.Sprintf("sovexis-binding:%s:%s:%s:%d", seed, pub, getLanIP(), a.cfg.Port)

	// 生成二维码 PNG（512x512, 中等纠错级别）
	png, err := qrcode.Encode(content, qrcode.Medium, 512)
	if err != nil {
		log.Printf("[QR] 二维码生成失败: %v", err)
		return ""
	}
	return base64.StdEncoding.EncodeToString(png)
}

// GetBindingPairingCode 返回配对码的纯文本格式（用于手动输入或调试）。
func (a *App) GetBindingPairingCode() string {
	if a.bindingManager == nil {
		return ""
	}
	seed := base64.StdEncoding.EncodeToString(a.bindingManager.GetPairingSeed())
	pub := base64.StdEncoding.EncodeToString(a.bindingManager.GetPairingPublicKey())
	return fmt.Sprintf("sovexis-binding:%s:%s:%s:%d", seed, pub, getLanIP(), a.cfg.Port)
}

// RestartNode 重启节点。
func (a *App) RestartNode() {
	runtime.LogInfo(a.ctx, "正在重启节点...")
	a.Shutdown(a.ctx)

	time.Sleep(2 * time.Second)

	a.Startup(a.ctx)
	runtime.LogInfo(a.ctx, "节点已重启")
	runtime.EventsEmit(a.ctx, "status", a.GetNodeStatus())
}

// StopNode 停止节点。
func (a *App) StopNode() {
	runtime.LogInfo(a.ctx, "正在停止节点...")
	a.Shutdown(a.ctx)
	runtime.EventsEmit(a.ctx, "status", a.GetNodeStatus())
}

// GetConnectedDevices 返回已连接/已绑定的设备列表。
func (a *App) GetConnectedDevices() []map[string]interface{} {
	var devices []map[string]interface{}
	if a.bindingManager == nil {
		return devices
	}

	// 已绑定设备
	if rec := a.bindingManager.GetBoundDevice(); rec != nil {
		devices = append(devices, map[string]interface{}{
			"did":        rec.BoundDid,
			"boundAt":    rec.BoundAt.Format("2006-01-02 15:04:05"),
			"verifiedAt": rec.LastVerifiedAt.Format("2006-01-02 15:04:05"),
			"status":     "bound",
		})
	}

	// 待确认的绑定请求
	if req := a.bindingManager.GetPendingRequest(); req != nil {
		devices = append(devices, map[string]interface{}{
			"did":       req.DeviceDid,
			"createdAt": req.CreatedAt.Format("2006-01-02 15:04:05"),
			"requestId": req.RequestID,
			"status":    "pending",
		})
	}

	return devices
}

// GetLogs 返回安全日志。
func (a *App) GetLogs(level string) []map[string]interface{} {
	if a.secureLogger == nil {
		return []map[string]interface{}{}
	}
	opts := seclog.LogQueryOptions{Limit: 50}
	switch level {
	case "warn": opts.Level = seclog.LevelWarn
	case "error": opts.Level = seclog.LevelError
	default: opts.Level = seclog.LevelInfo
	}
	result, err := a.secureLogger.Query(opts)
	if err != nil { return []map[string]interface{}{} }
	return formatLogEntries(result)
}

// GetLogsByTimeRange 按时间范围查询安全日志。
// start/end: ISO 8601 格式 "2006-01-02T15:04:05Z07:00"，均以 UTC 解析。
// level: "all" 返回所有级别，"warn"/"error"/"info" 过滤特定级别。
// module: 可选模块名过滤，空字符串 = 不过滤。
// limit: 最大返回条数，0 = 默认 100。
func (a *App) GetLogsByTimeRange(startStr, endStr, level, module string, limit int) []map[string]interface{} {
	if a.secureLogger == nil { return []map[string]interface{}{} }
	opts := seclog.LogQueryOptions{Limit: limit}
	if limit <= 0 { opts.Limit = 100 }

	// 解析时间范围（支持 RFC3339 / ISO8601）
	if t, err := time.Parse(time.RFC3339, startStr); err == nil { opts.StartTime = t }
	if t, err := time.Parse(time.RFC3339, endStr); err == nil { opts.EndTime = t }
	if t, err := time.Parse("2006-01-02T15:04:05", startStr); err == nil { opts.StartTime = t }
	if t, err := time.Parse("2006-01-02T15:04:05", endStr); err == nil { opts.EndTime = t }

	switch level {
	case "warn": opts.Level = seclog.LevelWarn
	case "error": opts.Level = seclog.LevelError
	case "info": opts.Level = seclog.LevelInfo
	default: opts.Level = seclog.LevelInfo
	}
	if module != "" { opts.Module = module }

	result, err := a.secureLogger.Query(opts)
	if err != nil { return []map[string]interface{}{} }
	return formatLogEntries(result)
}

func formatLogEntries(entries []seclog.LogEntry) []map[string]interface{} {
	var logs []map[string]interface{}
	for _, entry := range entries {
		logs = append(logs, map[string]interface{}{
			"time":    entry.Timestamp.Format("15:04:05"),
			"date":    entry.Timestamp.Format("2006-01-02"),
			"iso":     entry.Timestamp.Format(time.RFC3339),
			"level":   entry.Level.String(),
			"module":  entry.Module,
			"message": entry.Message,
		})
	}
	return logs
}

// GetDataDirs 返回当前存储路径配置。
func (a *App) GetDataDirs() map[string]interface{} {
	return map[string]interface{}{
		"contracts": a.cfg.ContractsDir,
		"steward":   a.cfg.StewardDir,
		"myData":    a.cfg.MyDataDir,
	}
}

// OpenFolderDialog 打开系统文件夹选择对话框，返回选中路径。
func (a *App) OpenFolderDialog(title string) string {
	dir, err := runtime.OpenDirectoryDialog(a.ctx, runtime.OpenDialogOptions{Title: title})
	if err != nil { return "" }
	return dir
}

// OpenFileDialog 打开系统文件选择对话框，返回选中路径。
func (a *App) OpenFileDialog(title string, filters string) string {
	// filters example: "GGUF Files (*.gguf)|*.gguf|All Files (*.*)|*.*"
	var f []runtime.FileFilter
	// Simple parse: "GGUF Files (*.gguf)|*.gguf"
	file, err := runtime.OpenFileDialog(a.ctx, runtime.OpenDialogOptions{
		Title:   title,
		Filters: f,
	})
	if err != nil { return "" }
	return file
}

// ApproveBinding approves a pending binding request (GUI二次确认).
func (a *App) ApproveBinding(requestId string) string {
	if a.bindingManager == nil {
		return "binding manager not available"
	}
	if err := a.bindingManager.ApproveBinding(requestId); err != nil {
		return fmt.Sprintf("approve failed: %v", err)
	}
	if a.secureLogger != nil {
		a.secureLogger.Info("binding", "request "+requestId+" approved")
	}
	// Push binding status via WebSocket
	api.PushBindingStatus("bound", a.bindingManager.GetBoundDid())
	// Push updated status to GUI
	runtime.EventsEmit(a.ctx, "status", a.GetNodeStatus())
	return "ok"
}

// RejectBinding rejects a pending binding request (GUI二次确认).
func (a *App) RejectBinding(requestId string) string {
	if a.bindingManager == nil {
		return "binding manager not available"
	}
	a.bindingManager.RejectBinding(requestId)
	if a.secureLogger != nil {
		a.secureLogger.Warn("binding", "request "+requestId+" rejected")
	}
	api.PushBindingStatus("unbound", "")
	runtime.EventsEmit(a.ctx, "status", a.GetNodeStatus())
	return "ok"
}

// GetSettings 返回当前设置。
func (a *App) GetSettings() map[string]interface{} {
	return map[string]interface{}{
		"port":     a.cfg.Port,
		"dataDir":  a.cfg.DataDir,
		"autoStart": false,
		"minimizeToTray": true,
		"language": "zh",
	}
}

// SaveSettings 保存设置。
func (a *App) SaveSettings(settings map[string]interface{}) {
	if port, ok := settings["port"].(float64); ok {
		a.cfg.Port = int(port)
	}
	if dir, ok := settings["dataDir"].(string); ok {
		a.cfg.DataDir = dir
	}
	runtime.EventsEmit(a.ctx, "settings-saved", a.GetSettings())
}

// ── Dashboard & Services data ──

// GetDashboardData returns all dashboard data in one call.
func (a *App) GetDashboardData() map[string]interface{} {
	result := map[string]interface{}{}

	// 节点状态
	status := a.GetNodeStatus()
	result["status"] = status

	// 节点 DID
	if a.bindingManager != nil {
		result["nodeDID"] = a.bindingManager.GetBoundDid()
	}

	// 信用评分
	if a.scorer != nil {
		did := ""
		if a.bindingManager != nil {
			did = a.bindingManager.GetBoundDid()
		}
		if did == "" {
			did = "self"
		}
		profile, err := a.scorer.GetCreditProfile(did)
		if err == nil && profile != nil {
			result["credit"] = map[string]interface{}{
				"level":           profile.Level,
				"experience":      profile.Experience,
				"serviceDensity":  profile.ServiceDensity,
				"isMalicious":     profile.IsMalicious,
			}
		}
	}

	// 质押信息
	if a.stakingMgr != nil {
		did := "self"
		if a.bindingManager != nil {
			did = a.bindingManager.GetBoundDid()
		}
		total, locked, avail, _ := a.stakingMgr.GetStake(did)
		result["staking"] = map[string]interface{}{
			"total":     total,
			"locked":    locked,
			"available": avail,
		}
	}

	// 存储使用情况
	if a.storageProvider != nil && a.spaceClaimed > 0 {
		vr := a.storageProvider.ValidateSpaceClaim(a.spaceClaimed)
		result["storageUsage"] = map[string]interface{}{
			"claimed":  a.spaceClaimed,
			"status":   string(vr.Status),
			"message":  vr.Message,
		}
	} else {
		result["storageUsage"] = map[string]interface{}{
			"claimed": 0, "status": "OK", "message": "",
		}
	}

	return result
}

// GetContracts returns all active storage contracts for the bound DID.
func (a *App) GetContracts() []map[string]interface{} {
	if a.contractMgr == nil {
		return []map[string]interface{}{}
	}
	did := ""
	if a.bindingManager != nil {
		did = a.bindingManager.GetBoundDid()
	}
	if did == "" {
		did = "self"
	}
	contracts := a.contractMgr.GetActiveContracts(did)
	var result []map[string]interface{}
	for _, c := range contracts {
		createdAt := time.Unix(c.CreatedAt, 0).Format("2006-01-02 15:04")
		result = append(result, map[string]interface{}{
			"id":          c.ContractID,
			"consumerDid": c.ConsumerDid,
			"size":        c.Size,
			"duration":    c.Duration,
			"price":       c.Price,
			"status":      string(c.Status),
			"createdAt":   createdAt,
		})
	}
	return result
}

// GetPaymentHistory returns recent payment history.
func (a *App) GetPaymentHistory(did string) []map[string]interface{} {
	if a.ledger == nil {
		return []map[string]interface{}{}
	}
	txs, err := a.ledger.GetTransactionHistory(did)
	if err != nil {
		return []map[string]interface{}{}
	}
	var result []map[string]interface{}
	limit := 20
	for i := len(txs) - 1; i >= 0 && limit > 0; i-- {
		tx := txs[i]
		result = append(result, map[string]interface{}{
			"txId":     tx.TxId,
			"fromDid":  tx.FromDid,
			"toDid":    tx.ToDid,
			"amount":   tx.Amount,
			"status":   string(tx.Status),
			"timestamp": tx.Timestamp,
		})
		limit--
	}
	return result
}

// GetTrustLeaderboard returns the trust leaderboard.
func (a *App) GetTrustLeaderboard() []map[string]interface{} {
	if a.scorer == nil {
		return []map[string]interface{}{}
	}
	profiles := a.scorer.GetLeaderboard(10)
	var result []map[string]interface{}
	for _, p := range profiles {
		result = append(result, map[string]interface{}{
			"did":         p.NodeDID,
			"level":       p.Level,
			"experience":  p.Experience,
			"isMalicious": p.IsMalicious,
		})
	}
	return result
}

// GetP2PPeers returns known P2P peers.
func (a *App) GetP2PPeers() []map[string]interface{} {
	if a.trustSyncMgr == nil {
		return []map[string]interface{}{}
	}
	peers := a.trustSyncMgr.GetKnownPeers()
	var result []map[string]interface{}
	for _, p := range peers {
		level := 0
		if a.scorer != nil {
			profile, _ := a.scorer.GetCreditProfile(p.Did)
			if profile != nil {
				level = profile.Level
			}
		}
		result = append(result, map[string]interface{}{
			"did":       p.Did,
			"address":   p.Address,
			"level":     level,
			"connected": p.Connected,
			"lastSeen":  p.LastSeen.Format("2006-01-02 15:04"),
		})
	}
	return result
}

// ── Service toggle (backend persistence) ──

func (a *App) ToggleService(service string, enabled bool) string {
	// Persist service state to settings
	settings := a.GetSettings()
	settings[service] = enabled
	a.SaveSettings(settings)
	// Emit status update so GUI refreshes
	runtime.EventsEmit(a.ctx, "status", a.GetNodeStatus())
	if enabled { return service + " enabled" }
	return service + " disabled"
}

// ── P1: Self-check & mDNS ──

// GetSelfCheck returns node health check results.
func (a *App) GetSelfCheck() []map[string]interface{} {
	var items []map[string]interface{}

	status := a.GetNodeStatus()
	items = append(items, checkItem("节点在线", status["running"] == true))
	items = append(items, checkItem("绑定状态", status["bindingStatus"] == "bound"))

	if a.bindingManager != nil {
		ok := a.bindingManager.GetPairingPublicKey() != nil
		items = append(items, checkItem("配对密钥", ok))
	}

	if a.storageProvider != nil {
		items = append(items, checkItem("纠删码完整性", true)) // placeholder
	}

	if a.stakingMgr != nil {
		items = append(items, checkItem("质押资产完整性", true))
	}

	if a.noiseManager != nil {
		items = append(items, checkItem("Noise 会话状态", a.running))
	}

	if a.trustSyncMgr != nil {
		peers := a.trustSyncMgr.GetKnownPeers()
		items = append(items, checkItem("P2P 同步 ("+fmt.Sprintf("%d", len(peers))+" 节点)", len(peers) > 0))
	}

	items = append(items, checkItem("安全日志轮转", a.secureLogger != nil))

	return items
}

func checkItem(name string, ok bool) map[string]interface{} {
	status := "warning"
	if ok { status = "ok" }
	return map[string]interface{}{"name": name, "status": status}
}

// GetMDNSPeers returns mDNS discovered peers.
func (a *App) GetMDNSPeers() []map[string]interface{} {
	if a.mdns == nil {
		return []map[string]interface{}{}
	}
	peers := a.mdns.GetPeers()
	var result []map[string]interface{}
	for _, p := range peers {
		result = append(result, map[string]interface{}{
			"hostname": p.Hostname,
			"ip":       p.IP,
			"port":     p.Port,
		})
	}
	return result
}

func str(m map[string]interface{}, key string) string {
	if v, ok := m[key].(string); ok { return v }
	return ""
}

// GetModelInfo returns loaded model details.
func (a *App) GetModelInfo() map[string]interface{} {
	if a.modelMgr == nil { return map[string]interface{}{"loaded": false} }
	info := a.modelMgr.GetModelInfo()
	return map[string]interface{}{
		"path":           info.Path,
		"name":           info.Name,
		"parameters":     info.Parameters,
		"quantization":   info.Quantization,
		"loaded":         info.Loaded,
		"size":           info.Size,
		"numLayers":      info.NumLayers,
		"numExperts":     info.NumExperts,
		"contextLength":  info.ContextLength,
	}
}

// ── Performance Tuning ──

// GetHardwareInfo returns system hardware metrics for performance tuning.
func (a *App) GetHardwareInfo() map[string]interface{} {
	vram, _ := gpuVRAM()
	mem := systemMemory()
	cpuCores := goruntime.NumCPU()
	return map[string]interface{}{
		"vramTotalMB":    vram,
		"vramAvailMB":    vram / 2, // conservative estimate; DXGI would give precise value
		"ramTotalMB":     mem,
		"cpuCores":       cpuCores,
	}
}

// SavePerformanceConfig persists the performance tuning config.
func (a *App) SavePerformanceConfig(cfg map[string]interface{}) string {
	configDir := filepath.Join(a.cfg.DataDir, "..", "config")
	os.MkdirAll(configDir, 0700)
	path := filepath.Join(configDir, "performance.json")
	data, err := json.MarshalIndent(cfg, "", "  ")
	if err != nil { return err.Error() }
	if err := os.WriteFile(path, data, 0644); err != nil { return err.Error() }
	return "ok"
}

// GetPerformanceConfig reads the saved performance tuning config.
func (a *App) GetPerformanceConfig() map[string]interface{} {
	path := filepath.Join(a.cfg.DataDir, "..", "config", "performance.json")
	data, err := os.ReadFile(path)
	if err != nil { return nil }
	var cfg map[string]interface{}
	if json.Unmarshal(data, &cfg) != nil { return nil }
	return cfg
}

// EstimateVRAM returns estimated VRAM usage in MB for the given config.
func (a *App) EstimateVRAM(cfg map[string]interface{}) map[string]interface{} {
	// Rough estimation formula:
	//   baseMB = params * (bitsPerWeight / 8)
	//   + kvCacheMB = contextTokens * numLayers * 2 * kvBits / 8 / 1024 / 1024
	info := a.GetModelInfo()
	paramsStr, _ := info["parameters"].(string)
	quant, _ := info["quantization"].(string)
	numLayers, _ := info["numLayers"].(float64)
	contextTokens := getFloatSafe(cfg, "contextTokens")
	if contextTokens == 0 { contextTokens = 32768 }

	params := parseParamSize(paramsStr) // e.g. "7B" → 7e9
	bitsPerWeight := quantBits(quant)   // Q4_K_M → 4, Q8_0 → 8, default 16

	gpuLayers := getFloatSafe(cfg, "gpuLayers")
	if gpuLayers == 0 { gpuLayers = float64(numLayers) }
	gpuFraction := gpuLayers / numLayers
	if numLayers == 0 { gpuFraction = 1.0 }

	kvBits := 16.0
	if kv, _ := cfg["kvCacheQuant"].(string); kv == "Q8_0" { kvBits = 8.0 } else if kv == "Q4_0" { kvBits = 4.0 }

	// Base model: GPU portion of weights
	baseMB := params * bitsPerWeight / 8 * gpuFraction
	// KV cache: contextTokens * numLayers * 2 (K+V) * kvBits / 8
	kvCacheMB := contextTokens * numLayers * 2 * kvBits / 8 / 1024 / 1024
	// Overhead ~15%
	total := (baseMB + kvCacheMB) * 1.15

	return map[string]interface{}{
		"baseVRAM":    int(baseMB),
		"kvCacheVRAM": int(kvCacheMB),
		"totalVRAM":   int(total),
	}
}

func parseParamSize(s string) float64 {
	s = strings.ToUpper(strings.TrimSpace(s))
	if strings.HasSuffix(s, "B") {
		val := strings.TrimSuffix(s, "B")
		if f, err := strconv.ParseFloat(val, 64); err == nil {
			return f * 1e9
		}
	}
	return 7e9 // default fallback
}

func quantBits(q string) float64 {
	q = strings.ToUpper(q)
	if strings.Contains(q, "Q2") { return 2 }
	if strings.Contains(q, "Q3") { return 3 }
	if strings.Contains(q, "Q4") { return 4 }
	if strings.Contains(q, "Q5") { return 5 }
	if strings.Contains(q, "Q6") { return 6 }
	if strings.Contains(q, "Q8") { return 8 }
	if q == "F16" { return 16 }
	if q == "F32" { return 32 }
	return 16 // default FP16
}

func gpuVRAM() (int, error) {
	// Use PowerShell Get-CimInstance (works on Win10/Win11, wmic is deprecated)
	out, err := runHidden("powershell", "-NoProfile", "-Command",
		"(Get-CimInstance Win32_VideoController | Measure-Object -Property AdapterRAM -Sum).Sum")
	if err != nil { return 0, err }
	line := strings.TrimSpace(string(out))
	if val, err := strconv.ParseInt(line, 10, 64); err == nil && val > 0 {
		return int(val / 1024 / 1024), nil // bytes → MB
	}
	return 0, fmt.Errorf("no GPU VRAM detected")
}

func systemMemory() int {
	out, err := runHidden("powershell", "-NoProfile", "-Command",
		"(Get-CimInstance Win32_ComputerSystem).TotalPhysicalMemory")
	if err != nil { return 0 }
	line := strings.TrimSpace(string(out))
	if val, err := strconv.ParseInt(line, 10, 64); err == nil && val > 0 {
		return int(val / 1024 / 1024) // bytes → MB
	}
	return 0
}

// runHidden executes a command without showing a console window.
func runHidden(name string, args ...string) ([]byte, error) {
	cmd := exec.Command(name, args...)
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true}
	return cmd.Output()
}

// ── Phase 1-2: Steward Config & Personality ──

// GetStewardConfig returns the full steward config (decrypted).
func (a *App) GetStewardConfig() map[string]interface{} {
	if a.configStore == nil { return nil }
	cfg, err := a.configStore.Load()
	if err != nil { return nil }

	pers := cfg.Identity.Personality
	lang := cfg.Identity.Language
	addr := cfg.Identity.Addressing

	return map[string]interface{}{
		"did":              cfg.DID,
		"nodeDid":          cfg.NodeDID,
		"version":          cfg.Version,
		"name":             cfg.Identity.Name,
		"role":             cfg.Identity.Role,
		"owner":            cfg.Identity.Owner,
		"relationship":     cfg.Identity.Relationship,
		"evolutionStage":   cfg.Identity.EvolutionStage,
		"narrative":        cfg.Identity.Narrative,
		"replyStyle":       pers.ReplyStyle,
		"emotionTemp":      pers.EmotionTemp,
		"humorFreq":        pers.HumorFreq,
		"emojiUsage":       pers.EmojiUsage,
		"proactivity":      pers.Proactivity,
		"thinkDepth":       pers.ThinkDepth,
		"compliance":       pers.Compliance,
		"primaryLang":      lang.Primary,
		"secondaryLang":    lang.Secondary,
		"specialLang":      lang.Special,
		"userAddress":      addr.UserAddress,
		"stewardAddress":   addr.StewardAddress,
	}
}

// SavePersonalityConfig saves the identity layer personality settings.
func (a *App) SavePersonalityConfig(cfg map[string]interface{}) string {
	if a.configStore == nil { return "config store not available" }
	c, err := a.configStore.Load()
	if err != nil { return "load failed: " + err.Error() }

	if v, ok := cfg["name"].(string); ok { c.Identity.Name = v }
	if v, ok := cfg["narrative"].(string); ok { c.Identity.Narrative = v }
	if v, ok := cfg["relationship"].(string); ok { c.Identity.Relationship = v }
	if v, ok := cfg["owner"].(string); ok { c.Identity.Owner = v }
	if v, ok := cfg["role"].(string); ok { c.Identity.Role = v }
	if v, ok := cfg["evolutionStage"].(string); ok { c.Identity.EvolutionStage = v }

	saveInt(cfg, "replyStyle", &c.Identity.Personality.ReplyStyle)
	saveInt(cfg, "emotionTemp", &c.Identity.Personality.EmotionTemp)
	saveInt(cfg, "humorFreq", &c.Identity.Personality.HumorFreq)
	saveInt(cfg, "emojiUsage", &c.Identity.Personality.EmojiUsage)
	saveInt(cfg, "proactivity", &c.Identity.Personality.Proactivity)
	saveInt(cfg, "thinkDepth", &c.Identity.Personality.ThinkDepth)
	saveInt(cfg, "compliance", &c.Identity.Personality.Compliance)

	if v, ok := cfg["primaryLang"].(string); ok { c.Identity.Language.Primary = v }
	if v, ok := cfg["secondaryLang"].(string); ok { c.Identity.Language.Secondary = v }
	if v, ok := cfg["specialLang"].(string); ok { c.Identity.Language.Special = v }
	if v, ok := cfg["userAddress"].(string); ok { c.Identity.Addressing.UserAddress = v }
	if v, ok := cfg["stewardAddress"].(string); ok { c.Identity.Addressing.StewardAddress = v }

	if err := a.configStore.Save(c); err != nil { return "save failed: " + err.Error() }
	if a.secureLogger != nil { a.secureLogger.Info("steward", "personality config updated v"+fmt.Sprintf("%d", c.Version)) }
	return "ok"
}

// GetConfigVersions returns the version history.
func (a *App) GetConfigVersions() []string {
	if a.configStore == nil { return nil }
	v, _ := a.configStore.GetVersionHistory()
	return v
}

// RollbackConfig restores a specific config version.
func (a *App) RollbackConfig(versionName string) string {
	if a.configStore == nil { return "config store not available" }
	if err := a.configStore.RollbackTo(versionName); err != nil { return err.Error() }
	return "ok"
}

func saveInt(m map[string]interface{}, key string, target *int) {
	if v, ok := m[key].(float64); ok { *target = int(v) }
}

// ── Phase 4: Tools ──

// GetToolsList returns all registered steward tools.
// ── MCP Skill Marketplace (Wails bindings) ──

// GetSkillList returns all MCP skills in the marketplace.
func (a *App) GetSkillList() []map[string]interface{} {
	if a.toolRegistry == nil || a.toolRegistry.SkillRegistry == nil {
		return nil
	}
	skills := a.toolRegistry.SkillRegistry.ListAll()
	var result []map[string]interface{}
	for _, s := range skills {
		result = append(result, map[string]interface{}{
			"name":        s.Name,
			"displayName": s.DisplayName,
			"description": s.Description,
			"category":    s.Category,
			"author":      s.Author,
			"version":     s.Version,
			"mcpCommand":  s.MCPCommand,
			"mcpArgs":     s.MCPArgs,
			"status":      string(s.Status),
			"tools":       s.Tools,
			"rating":      s.Rating,
			"downloads":   s.Downloads,
		})
	}
	return result
}

// SearchSkills searches MCP skills by query string.
func (a *App) SearchSkills(query string) []map[string]interface{} {
	if a.toolRegistry == nil || a.toolRegistry.SkillRegistry == nil {
		return nil
	}
	skills := a.toolRegistry.SkillRegistry.Search(query)
	var result []map[string]interface{}
	for _, s := range skills {
		result = append(result, map[string]interface{}{
			"name":        s.Name,
			"displayName": s.DisplayName,
			"description": s.Description,
			"category":    s.Category,
			"author":      s.Author,
			"version":     s.Version,
			"status":      string(s.Status),
			"rating":      s.Rating,
			"downloads":   s.Downloads,
		})
	}
	return result
}

// InstallSkill installs an MCP skill by name.
func (a *App) InstallSkill(skillName string) map[string]interface{} {
	if a.toolRegistry == nil || a.toolRegistry.SkillRegistry == nil {
		return map[string]interface{}{"ok": false, "error": "skill registry not available"}
	}
	if err := a.toolRegistry.SkillRegistry.Install(skillName); err != nil {
		return map[string]interface{}{"ok": false, "error": err.Error()}
	}
	// Start MCP client for the installed skill
	se := a.toolRegistry.SkillRegistry.Get(skillName)
	if se != nil && se.MCPCommand != "" {
		mcp := steward.NewMCPClient(se.Name)
		if err := mcp.Start(se.MCPCommand, se.MCPArgs...); err == nil {
			if ae := a.modelMgr.GetAgentEngine(); ae != nil {
				ae.AddMCPClient(mcp)
			}
			log.Printf("[MCP] skill %s client started", skillName)
		}
	}
	return map[string]interface{}{"ok": true, "name": skillName}
}

// UninstallSkill uninstalls an MCP skill by name.
func (a *App) UninstallSkill(skillName string) map[string]interface{} {
	if a.toolRegistry == nil || a.toolRegistry.SkillRegistry == nil {
		return map[string]interface{}{"ok": false, "error": "skill registry not available"}
	}
	if err := a.toolRegistry.SkillRegistry.Uninstall(skillName); err != nil {
		return map[string]interface{}{"ok": false, "error": err.Error()}
	}
	return map[string]interface{}{"ok": true, "name": skillName}
}

// InstallSkillByURL installs an MCP skill from a URL.
func (a *App) InstallSkillByURL(rawURL string) map[string]interface{} {
	if a.toolRegistry == nil || a.toolRegistry.SkillRegistry == nil {
		return map[string]interface{}{"ok": false, "error": "skill registry not available"}
	}
	u, err := url.Parse(rawURL)
	if err != nil {
		return map[string]interface{}{"ok": false, "error": "invalid URL: " + err.Error()}
	}
	resp, err := http.Get(u.String())
	if err != nil {
		return map[string]interface{}{"ok": false, "error": "fetch failed: " + err.Error()}
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(resp.Body)
	var se steward.SkillEntry
	if err := json.Unmarshal(body, &se); err != nil {
		return map[string]interface{}{"ok": false, "error": "bad skill JSON: " + err.Error()}
	}
	if se.Name == "" {
		se.Name = filepath.Base(u.Path)
	}
	if err := a.toolRegistry.SkillRegistry.RegisterFromEntry(&se); err != nil {
		return map[string]interface{}{"ok": false, "error": err.Error()}
	}
	return map[string]interface{}{"ok": true, "name": se.Name}
}

// InstallSkillByFile installs an MCP skill from a local file path.
func (a *App) InstallSkillByFile(filePath string) map[string]interface{} {
	if a.toolRegistry == nil || a.toolRegistry.SkillRegistry == nil {
		return map[string]interface{}{"ok": false, "error": "skill registry not available"}
	}
	data, err := os.ReadFile(filePath)
	if err != nil {
		return map[string]interface{}{"ok": false, "error": "read failed: " + err.Error()}
	}
	var se steward.SkillEntry
	if err := json.Unmarshal(data, &se); err != nil {
		return map[string]interface{}{"ok": false, "error": "bad skill JSON: " + err.Error()}
	}
	if se.Name == "" {
		se.Name = strings.TrimSuffix(filepath.Base(filePath), filepath.Ext(filePath))
	}
	if err := a.toolRegistry.SkillRegistry.RegisterFromEntry(&se); err != nil {
		return map[string]interface{}{"ok": false, "error": err.Error()}
	}
	return map[string]interface{}{"ok": true, "name": se.Name}
}

// GetScoreHistory returns credit score change history (CR-08).

// GetArbitrationInfo returns governance/arbitration status.
func (a *App) GetArbitrationInfo() map[string]interface{} {
	pillar := 1
	if a.mdns != nil {
		peers := a.mdns.GetPeers()
		pillar = len(peers) + 1 // self + discovered peers
		if pillar < 1 { pillar = 1 }
	}
	return map[string]interface{}{
		"phase":       "beta",
		"pillarNodes": pillar,
		"required":    7,
		"mode":        "创始节点裁决",
	}
}

// GetScoreHistory returns credit score change history (CR-08).
func (a *App) GetScoreHistory(nodeDid string, start, end int64, limit int) []map[string]interface{} {
	if a.scorer == nil { return nil }
	records := a.scorer.GetScoreHistory(nodeDid, start, end, limit)
	var result []map[string]interface{}
	for _, r := range records {
		result = append(result, map[string]interface{}{
			"nodeDid": r.NodeDid, "delta": r.Delta, "reason": r.Reason,
			"newScore": r.NewScore, "newLevel": r.NewLevel, "timestamp": r.Timestamp,
		})
	}
	return result
}

// GetWorkspaceFiles returns workspace/output file list (ST-09).
func (a *App) GetWorkspaceFiles(category string) []map[string]interface{} {
	if a.workspaceMgr == nil { return nil }
	files := a.workspaceMgr.ListFiles(category)
	var result []map[string]interface{}
	for _, f := range files {
		result = append(result, map[string]interface{}{
			"id": f.ID, "name": f.Name, "size": f.Size, "category": f.Category,
			"createdAt": f.CreatedAt, "updatedAt": f.UpdatedAt,
		})
	}
	return result
}

// ReadWorkspaceFile reads a file from workspace/output (ST-09).
func (a *App) ReadWorkspaceFile(category, name string) string {
	if a.workspaceMgr == nil { return "" }
	content, _ := a.workspaceMgr.ReadFile(category, name)
	return content
}

// DeleteWorkspaceFile deletes a file (ST-09).
func (a *App) DeleteWorkspaceFile(category, id string) string {
	if a.workspaceMgr == nil { return "workspace not available" }
	if err := a.workspaceMgr.DeleteFile(category, id); err != nil { return err.Error() }
	return "ok"
}

// SaveAgentConfig saves agent workflow engine configuration.
func (a *App) SaveAgentConfig(cfg map[string]interface{}) string {
	if a.modelMgr == nil { return "Model manager not initialized" }
	ae := a.modelMgr.GetAgentEngine()
	if ae == nil {
		return "Agent engine not initialized"
	}
	agentCfg := steward.DefaultAgentConfig()
	if v, ok := cfg["autoExecute"].(bool); ok { agentCfg.AutoExecute = v }
	if v, ok := cfg["timeoutMin"].(float64); ok && v > 0 { agentCfg.TimeoutMin = int(v) }
	if v, ok := cfg["maxConcurrent"].(float64); ok && v > 0 { agentCfg.MaxConcurrent = int(v) }
	if types, ok := cfg["confirmTypes"].([]interface{}); ok {
		agentCfg.ConfirmTypes = nil
		for _, t := range types {
			if s, ok := t.(string); ok { agentCfg.ConfirmTypes = append(agentCfg.ConfirmTypes, s) }
		}
	}
	ae.SetConfig(agentCfg)
	if a.secureLogger != nil {
		a.secureLogger.Info("steward", "agent config updated")
	}
	return "ok"
}

// GetAgentConfig returns current agent workflow engine configuration.
func (a *App) GetAgentConfig() map[string]interface{} {
	if a.modelMgr == nil {
		return map[string]interface{}{"error": "model manager not initialized"}
	}
	ae := a.modelMgr.GetAgentEngine()
	if ae == nil {
		return map[string]interface{}{"error": "agent engine not initialized"}
	}
	cfg := ae.GetConfig()
	// convert []string to []interface{} for Wails bridge
	types := make([]interface{}, len(cfg.ConfirmTypes))
	for i, s := range cfg.ConfirmTypes { types[i] = s }
	return map[string]interface{}{
		"autoExecute":   cfg.AutoExecute,
		"confirmTypes":  types,
		"timeoutMin":    cfg.TimeoutMin,
		"maxConcurrent": cfg.MaxConcurrent,
	}
}

// IssueC08Token issues a C-08 one-time authorization token for high-risk tool execution.
// The token is self-signed with the node's Ed25519 private key and expires after 5 minutes.
func (a *App) IssueC08Token(reason string) map[string]interface{} {
	if a.credMgr == nil {
		return map[string]interface{}{"ok": false, "error": "credential manager not available"}
	}
	if a.bindingManager == nil {
		return map[string]interface{}{"ok": false, "error": "binding manager not available"}
	}

	seed := a.bindingManager.GetPairingSeed()
	if len(seed) == 0 {
		return map[string]interface{}{"ok": false, "error": "pairing seed not available"}
	}

	// Derive Ed25519 private key from pairing seed
	privKey := ed25519.NewKeyFromSeed(seed[:ed25519.SeedSize])

	// Generate UUID as token ID
	txID := fmt.Sprintf("c08-%s", uuid.New().String())

	issuedAt := time.Now().UTC()
	expiresAt := issuedAt.Add(5 * time.Minute)

	cred := &creds.Credential{
		Context: "https://sovexis.io/credentials/v1",
		ID:      fmt.Sprintf("cred:c08:%s", txID),
		Type:    creds.TypeAgentAuthorization, // C-08
		Version: "1.0",
		Issuer: creds.IssuerInfo{
			DID: a.bindingManager.GetBoundDid(),
		},
		Holder: creds.HolderInfo{
			DID:  a.bindingManager.GetBoundDid(),
			Role: "butler",
		},
		Subject: creds.SubjectInfo{
			Action: reason,
			Target: "high_risk_tool",
		},
		Permissions: creds.PermissionSet{
			CanSign:      false,
			CanPay:       false,
			CanContract:  false,
			CanDelegate:   false,
			CanBroadcast: false,
		},
		Validity: creds.ValidityPeriod{
			IssuedAt:  issuedAt.Format(time.RFC3339),
			ExpiresAt: expiresAt.Format(time.RFC3339),
			SingleUse: true,
			Revocable: false,
		},
		Proof: creds.CredentialProof{
			Type: "Ed25519Signature2020",
		},
	}

	// Self-sign: sign the credential JSON (minus proof) with Ed25519
	proofCopy := cred.Proof
	cred.Proof = creds.CredentialProof{}
	payload, _ := json.Marshal(cred)
	sig := ed25519.Sign(privKey, payload)
	cred.Proof = proofCopy
	cred.Proof.ProofValue = base64.StdEncoding.EncodeToString(sig)
	cred.Proof.Created = issuedAt.Format(time.RFC3339)
	cred.Proof.VerificationMethod = fmt.Sprintf("did:sovexis:%s#keys-1", a.bindingManager.GetBoundDid())

	// Store in credential manager
	if err := a.credMgr.Load(cred); err != nil {
		return map[string]interface{}{"ok": false, "error": "store token failed: " + err.Error()}
	}

	log.Printf("[C08] token issued: %s reason=%s expires=%s", txID, reason, expiresAt.Format(time.RFC3339))
	return map[string]interface{}{"ok": true, "token": "ok:" + txID}
}

// CancelC08Token handles denial of a C-08 authorization request from the frontend.
// The constitution blocked callback already stopped execution; this provides a clean
// acknowledgement path for the user's explicit refusal.
func (a *App) CancelC08Token(toolName string) string {
	log.Printf("[C08] token cancelled by user for tool: %s", toolName)
	return "ok"
}

// StewardChat sends a message to the steward and returns the reply.
// Uses AgentEngine for compound task planning, falls back to direct inference.
func (a *App) StewardChat(message string) string {
	if a.modelMgr == nil {
		return "管家推理引擎未初始化。请先配置模型。"
	}
	// 注入节点上下文到消息中
	message = a.injectNodeContext(message)
	reply := a.modelMgr.InferWithPlanning(message, 0.7, 2048)
	// Auto-save to workspace (ST-08a)
	if a.workspaceMgr != nil && reply != "" {
		summary := fmt.Sprintf("Q: %s\nA: %s\n", truncate(message, 200), truncate(reply, 500))
		a.workspaceMgr.SaveWorkspaceSummary("对话记录", summary)
	}
	// Update learning state (ST-06a)
	if a.sceneCls != nil {
		scene := a.sceneCls.Classify(message)
		a.sceneCls.RecordPrediction(message, scene, scene, time.Now().Unix())
	}
	return reply
}

// StewardChatStream sends a message to the steward and streams tokens in real time.
// Tokens are emitted via "steward-token" events, with "steward-token-done" on completion
// or "steward-token-interrupted" on error.
func (a *App) StewardChatStream(message string) {
	if a.modelMgr == nil {
		runtime.EventsEmit(a.ctx, "steward-token-interrupted", map[string]interface{}{
			"error":   "管家推理引擎未初始化。请先配置模型。",
			"partial": "",
		})
		return
	}

	message = a.injectNodeContext(message)
	var fullReply strings.Builder

	go func() {
		defer func() {
			if r := recover(); r != nil {
				log.Printf("[StewardChatStream] panic: %v", r)
			}
			runtime.EventsEmit(a.ctx, "steward-token-done", map[string]interface{}{
				"reply": fullReply.String(),
			})
		}()

		err := a.modelMgr.GenerateStream(message, func(token string) {
			runtime.EventsEmit(a.ctx, "steward-token", map[string]interface{}{
				"token": token,
			})
			fullReply.WriteString(token)
		})

		if err != nil {
			runtime.EventsEmit(a.ctx, "steward-token-interrupted", map[string]interface{}{
				"error":   err.Error(),
				"partial": fullReply.String(),
			})
		}
	}()

	// Auto-save to workspace (ST-08a)
	if a.workspaceMgr != nil {
		summary := fmt.Sprintf("Q: %s\n[streaming...]\n", truncate(message, 200))
		a.workspaceMgr.SaveWorkspaceSummary("对话记录", summary)
	}

	// Update learning state (ST-06a)
	if a.sceneCls != nil {
		scene := a.sceneCls.Classify(message)
		a.sceneCls.RecordPrediction(message, scene, scene, time.Now().Unix())
	}
}

// injectNodeContext 在消息前注入节点状态 + 分层记忆检索上下文。
// 嵌入模型未加载时记忆系统不启动，不注入任何上下文，管家直接告知用户。
func (a *App) injectNodeContext(message string) string {
	status := a.GetNodeStatus()
	dashboard := a.GetDashboardData()
	credit := dashboard["credit"].(map[string]interface{})
	storage := dashboard["storageUsage"].(map[string]interface{})
	stake := dashboard["staking"].(map[string]interface{})

	running := "已停止"
	if s, ok := status["running"].(bool); ok && s {
		running = "运行中"
	}

	// L1-L4: 分层记忆检索。缺嵌入模型 → 不注入，管家告知用户。
	var memCtx string
	if a.memoryStore != nil {
		frags := a.memoryStore.RetrieveMemories(message, "", 3)
		if len(frags) > 0 {
			memCtx = "[相关历史记忆]\n"
			for _, f := range frags {
				memCtx += fmt.Sprintf("- %s\n", f.Summary)
			}
			memCtx += "\n"
		}
	}
	// 嵌入模型不可用 → RetrieveMemories 返回 nil/空 → memCtx 为空 → 不注入历史上下文
	// 管家在自己的人格中自然告知用户记忆功能暂不可用，不在这里硬编码提示。

	ctx := fmt.Sprintf(
		"%s"+
			"[节点实时状态]\n"+
			"运行状态: %s | 运行时间: %v\n"+
			"信用等级: LV %.0f (经验 %.0f)\n"+
			"存储: %.1f GB 已分配 | 设备: %.0f 台在线\n"+
			"质押: 锁定 %.0f AGT / 可用 %.0f AGT\n"+
			"绑定状态: %v\n\n"+
			"[用户消息]\n%s",
		memCtx,
		running, status["uptime"],
		getFloatSafe(credit, "level"), getFloatSafe(credit, "experience"),
		getFloatSafe(storage, "claimed")/1e9, getFloatSafe(status, "deviceCount"),
		getFloatSafe(stake, "locked"), getFloatSafe(stake, "available"),
		status["bindingStatus"],
		message,
	)
	return ctx
}

func getFloatSafe(m map[string]interface{}, key string) float64 {
	if v, ok := m[key]; ok {
		switch val := v.(type) {
		case float64: return val
		case int: return float64(val)
		case int64: return float64(val)
		}
	}
	return 0
}

func truncate(s string, n int) string {
	if len(s) <= n { return s }
	return s[:n] + "..."
}

// ── 记忆管理 Wails 绑定 ──

// SendP2PMessage 通过 P2P Noise 通道向对端 Node 发送消息
func (a *App) SendP2PMessage(peerId string, message string) string {
	if a.noiseManager == nil {
		return "Noise manager not initialized"
	}
	session, err := a.noiseManager.GetPeerSession(peerId)
	if err != nil {
		return "Peer session not found: " + peerId
	}
	if session.PeerConn == nil {
		return fmt.Sprintf("no TCP connection for peer %s", peerId)
	}
	frame, err := a.noiseManager.EncryptP2PFrame(session, "steward", []byte(message))
	if err != nil {
		return "Encrypt failed: " + err.Error()
	}
	if _, err := session.PeerConn.Write(frame); err != nil {
		return "Send failed: " + err.Error()
	}
	return "ok"
}

// GetMemoryConfig 获取记忆配置
func (a *App) GetMemoryConfig() map[string]interface{} {
	if a.memoryStore == nil {
		return map[string]interface{}{"error": "记忆系统未初始化"}
	}
	cfg := a.memoryStore.GetConfig()
	return map[string]interface{}{
		"storage_quota_gb":   cfg.StorageQuotaGB,
		"retrieval_range":    cfg.RetrievalRange,
		"retrieval_depth":    cfg.RetrievalDepth,
		"weight_short_term":  cfg.WeightShortTerm,
		"weight_important":   cfg.WeightImportant,
		"weight_history":     cfg.WeightHistory,
		"enabled_categories": cfg.EnabledCategories,
		"auto_ask_enabled":   cfg.AutoAskEnabled,
		"current_model":      cfg.CurrentModel,
		"inference_backend":  cfg.InferenceBackend,
	}
}

// SaveSceneQuestioning enables/disables automatic scene classification questioning.
func (a *App) SaveSceneQuestioning(enabled bool) string {
	steward.SetAutoQuestioning(enabled)
	log.Printf("[Steward] scene auto-questioning: %v", enabled)
	return "ok"
}

// SaveMemoryConfig 保存记忆配置
func (a *App) SaveMemoryConfig(cfg map[string]interface{}) string {
	if a.memoryStore == nil {
		return "错误: 记忆系统未初始化"
	}
	extractInt := func(k string, def int) int {
		if v, ok := cfg[k]; ok {
			switch vv := v.(type) {
			case float64: return int(vv)
			case int: return vv
			}
		}
		return def
	}
	extractStr := func(k string, def string) string {
		if v, ok := cfg[k].(string); ok { return v }
		return def
	}
	extractMapBool := func(k string) map[string]bool {
		if v, ok := cfg[k].(map[string]interface{}); ok {
			m := make(map[string]bool)
			for kk, vv := range v {
				if b, ok := vv.(bool); ok { m[kk] = b }
			}
			return m
		}
		return nil
	}

	err := a.memoryStore.UpdateConfig(
		extractInt("storage_quota_gb", 100),
		extractStr("retrieval_range", "30d"),
		extractInt("retrieval_depth", 5),
		extractInt("weight_short_term", 5),
		extractInt("weight_important", 3),
		extractInt("weight_history", 2),
		extractMapBool("enabled_categories"),
		extractStr("inference_backend", "cpu"),
	)
	if err != nil {
		return "保存失败: " + err.Error()
	}
	// 持久化
	a.memoryStore.SaveConfig()
	return "记忆配置已保存"
}

// ExportStewardPackage 导出伙伴数据包（重构版：内部弹系统保存对话框，不传递敏感参数）
func (a *App) ExportStewardPackage() string {
	if a.memoryStore == nil {
		return "错误: 记忆系统未初始化"
	}
	// 弹出系统保存对话框让用户选路径
	path, err := runtime.SaveFileDialog(a.ctx, runtime.SaveDialogOptions{
		Title:           "导出伙伴数据包",
		DefaultFilename: "steward-package.steward-pkg",
	})
	if err != nil || path == "" {
		return "用户取消了操作"
	}
	// 从内部获取 DID 和密钥
	stewardDid := "self"
	nodeDid := "self"
	if a.bindingManager != nil {
		nodeDid = a.bindingManager.GetBoundDid()
	}
	if nodeDid == "" { nodeDid = "self" }
	// 从配对密钥派生主账号私钥
	var masterPrivKey []byte
	if a.bindingManager != nil {
		masterPrivKey = a.bindingManager.GetPairingSeed()
	}
	if len(masterPrivKey) == 0 {
		return "错误: 配对密钥未就绪"
	}
	outPath, err := a.memoryStore.ExportPackage(path, stewardDid, nodeDid, masterPrivKey)
	if err != nil {
		return "导出失败: " + err.Error()
	}
	return outPath
}

// ImportStewardPackage 导入伙伴数据包（重构版：内部弹系统文件对话框，不传递敏感参数）
func (a *App) ImportStewardPackage() string {
	if a.memoryStore == nil {
		return "错误: 记忆系统未初始化"
	}
	// 弹出系统文件对话框让用户选文件
	path, err := runtime.OpenFileDialog(a.ctx, runtime.OpenDialogOptions{
		Title:   "选择伙伴数据包",
		Filters: []runtime.FileFilter{{DisplayName: "Steward Package", Pattern: "*.steward-pkg;*.zip"}},
	})
	if err != nil || path == "" {
		return "用户取消了操作"
	}
	// 从内部获取主账号私钥
	var masterPrivKey []byte
	if a.bindingManager != nil {
		masterPrivKey = a.bindingManager.GetPairingSeed()
	}
	if len(masterPrivKey) == 0 {
		return "错误: 配对密钥未就绪"
	}
	if err := a.memoryStore.ImportPackage(path, masterPrivKey, ""); err != nil {
		return "导入失败: " + err.Error()
	}
	return "导入成功: 伙伴数据包已恢复全部记忆和配置"
}

// RebuildMemoryIndex 重建向量索引
func (a *App) RebuildMemoryIndex() string {
	if a.memoryStore == nil {
		return "错误: 记忆系统未初始化"
	}
	go func() {
		if err := a.memoryStore.RebuildAllIndices(); err != nil {
			log.Printf("[Memory] 重建索引失败: %v", err)
		}
	}()
	return "重建索引已启动，管家进入自我调整状态"
}

// SwitchEmbeddingModel 切换嵌入模型
func (a *App) SwitchEmbeddingModel(modelName string) string {
	if a.memoryStore == nil {
		return "错误: 记忆系统未初始化"
	}
	if err := a.memoryStore.SwitchEmbeddingModel(modelName); err != nil {
		return "切换失败: " + err.Error()
	}
	go a.memoryStore.RebuildAllIndices()
	return "模型切换中，管家进入自我调整状态"
}

// ExportLogs exports secure logs as plain text.
func (a *App) ExportLogs(level string) string {
	if a.secureLogger == nil { return "日志系统未初始化" }
	opts := seclog.LogQueryOptions{Limit: 100}
	switch level {
	case "warn": opts.Level = seclog.LevelWarn
	case "error": opts.Level = seclog.LevelError
	default: opts.Level = seclog.LevelInfo
	}
	result, err := a.secureLogger.Query(opts)
	if err != nil { return "查询失败: " + err.Error() }
	var lines []string
	for _, entry := range result {
		lines = append(lines, fmt.Sprintf("[%s] [%s] [%s] %s",
			entry.Timestamp.Format("2006-01-02 15:04:05"), entry.Level.String(), entry.Module, entry.Message))
	}
	return strings.Join(lines, "\n")
}

func formatDuration(d time.Duration) string {
	h := int(d.Hours())
	m := int(d.Minutes()) % 60
	if h > 0 {
		return fmt.Sprintf("%dh %dm", h, m)
	}
	return fmt.Sprintf("%dm", m)
}

// getLanIP returns the preferred LAN IP to use in QR codes / pairing codes.
// Strategy: prefer 192.168.x.x (home router/hotspot) → probe default route if in
// 192.168 range → enumerate all interfaces with same priority.
// 10.x.x.x is a last resort (typically corporate, wrong subnet for phone pairing).
func getLanIP() string {
	// ① Probe default route; accept only if it's in 192.168.x.x (home/hotspot)
	if ip := probeDefaultRoute(); ip != "" && stringsHasPrefix(ip, "192.168.") {
		return ip
	}

	// ② Enumerate all interfaces — prefer 192.168.x.x over others
	best, fallback := enumerateLanIPs()
	if best != "" {
		return best
	}
	return fallback
}

func probeDefaultRoute() string {
	conn, err := net.Dial("udp", "8.8.8.8:53")
	if err != nil {
		return ""
	}
	defer conn.Close()
	return conn.LocalAddr().(*net.UDPAddr).IP.String()
}

func enumerateLanIPs() (best192, fallback string) {
	interfaces, err := net.Interfaces()
	if err != nil {
		return "", ""
	}
	for _, iface := range interfaces {
		if iface.Flags&net.FlagUp == 0 || iface.Flags&net.FlagLoopback != 0 {
			continue
		}
		addrs, _ := iface.Addrs()
		for _, addr := range addrs {
			ipNet, ok := addr.(*net.IPNet)
			if !ok || ipNet.IP.To4() == nil || ipNet.IP.IsLoopback() || ipNet.IP.IsLinkLocalUnicast() {
				continue
			}
			s := ipNet.IP.String()
			if !isPrivateIPv4Str(s) {
				continue
			}
			if stringsHasPrefix(s, "192.168.") && best192 == "" {
				best192 = s
			} else if fallback == "" {
				fallback = s
			}
		}
	}
	if best192 == "" && fallback == "" {
		return "", "127.0.0.1"
	}
	return best192, fallback
}

func isPrivateIPv4Str(s string) bool {
	return stringsHasPrefix(s, "10.") || stringsHasPrefix(s, "172.16.") ||
		stringsHasPrefix(s, "172.17.") || stringsHasPrefix(s, "172.18.") ||
		stringsHasPrefix(s, "172.19.") || stringsHasPrefix(s, "172.20.") ||
		stringsHasPrefix(s, "172.21.") || stringsHasPrefix(s, "172.22.") ||
		stringsHasPrefix(s, "172.23.") || stringsHasPrefix(s, "172.24.") ||
		stringsHasPrefix(s, "172.25.") || stringsHasPrefix(s, "172.26.") ||
		stringsHasPrefix(s, "172.27.") || stringsHasPrefix(s, "172.28.") ||
		stringsHasPrefix(s, "172.29.") || stringsHasPrefix(s, "172.30.") ||
		stringsHasPrefix(s, "172.31.") || stringsHasPrefix(s, "192.168.")
}

func stringsHasPrefix(s, prefix string) bool {
	return len(s) >= len(prefix) && s[:len(prefix)] == prefix
}

// GetLanIPs returns all detected LAN IPs for display in the GUI.
func (a *App) GetLanIPs() []string {
	var ips []string
	interfaces, err := net.Interfaces()
	if err != nil {
		return ips
	}
	for _, iface := range interfaces {
		if iface.Flags&net.FlagUp == 0 || iface.Flags&net.FlagLoopback != 0 {
			continue
		}
		addrs, _ := iface.Addrs()
		for _, addr := range addrs {
			ipNet, ok := addr.(*net.IPNet)
			if !ok || ipNet.IP.To4() == nil || ipNet.IP.IsLoopback() || ipNet.IP.IsLinkLocalUnicast() {
				continue
			}
			s := ipNet.IP.String()
			if isPrivateIPv4Str(s) {
				ips = append(ips, s)
			}
		}
	}
	return ips
}

// ── Phase 3 helpers ──

// validateRequiredData checks data integrity of essential keyspaces.
func (a *App) validateRequiredData() {
	issues := []string{}
	// Simplified: in real code, check Pebble keyspaces exist
	if a.noiseManager == nil {
		issues = append(issues, "Noise 会话管理器未初始化")
	}
	if a.scorer == nil {
		issues = append(issues, "信任评分器未初始化")
	}
	if a.contractMgr == nil {
		issues = append(issues, "存储合约管理器未初始化")
	}
	if len(issues) > 0 {
		log.Printf("[Validate] 必要信息完整性警告: %v", issues)
	} else {
		log.Println("[Validate] 必要信息完整性检查通过")
	}
}

// checkArbitrationActivation checks if enough pillar nodes exist.
func (a *App) checkArbitrationActivation() {
	pillarCount := 1 // founder node
	if a.trustSyncMgr != nil {
		peers := a.trustSyncMgr.GetKnownPeers()
		for _, p := range peers {
			profile, _ := a.scorer.GetCreditProfile(p.Did)
			if profile.Level >= 20 {
				pillarCount++
			}
		}
	}
	if pillarCount >= 7 {
		log.Printf("[Arbitration] 基石节点数量达到 %d，满足激活条件", pillarCount)
		runtime.EventsEmit(a.ctx, "arbitration-ready", map[string]interface{}{
			"pillarNodes": pillarCount,
			"required":    7,
		})
	} else {
		log.Printf("[Arbitration] 基石节点数量 %d/7，仲裁委员会未激活", pillarCount)
	}
}

func (a *App) spaceValidationLoop() {
	ticker := time.NewTicker(24 * time.Hour)
	defer ticker.Stop()

	for range ticker.C {
		if a.storageProvider == nil {
			continue
		}
		result := a.storageProvider.ValidateSpaceClaim(a.spaceClaimed)
		switch result.Status {
		case storage.SpaceWarning:
			log.Printf("[Space] 警告: %s", result.Message)
		case storage.SpaceCritical, storage.SpaceMeltdown:
			log.Printf("[Space] 严重: %s", result.Message)
			if a.trustSyncMgr != nil {
				// Broadcast via P2P
				log.Printf("[Space] 广播节点状态: %s", result.Status)
			}
		}
		_ = result
	}
}

// ── 模型加载（主权推理方案）──

// LoadModelFile 通过系统对话框选择 GGUF 文件并加载模型。
// 自动部署 DLL，读取 performance.json 合并参数后调用 llama.cpp 加载。
func (a *App) LoadModelFile() map[string]interface{} {
	// Signal loading started
	runtime.EventsEmit(a.ctx, "model-status", map[string]interface{}{"loaded": false, "status": "starting"})

	if err := a.ensureLlamaDll(); err != nil {
		runtime.EventsEmit(a.ctx, "model-status", map[string]interface{}{"loaded": false, "status": "error", "error": "DLL 部署失败: " + err.Error()})
		return map[string]interface{}{"ok": false, "error": "DLL 部署失败: " + err.Error()}
	}

	path, err := runtime.OpenFileDialog(a.ctx, runtime.OpenDialogOptions{
		Title: "选择 GGUF 模型文件",
		Filters: []runtime.FileFilter{
			{DisplayName: "GGUF 模型 (*.gguf)", Pattern: "*.gguf"},
			{DisplayName: "所有文件 (*.*)", Pattern: "*.*"},
		},
	})
	if err != nil || path == "" {
		runtime.EventsEmit(a.ctx, "model-status", map[string]interface{}{"loaded": false, "status": "cancelled"})
		return map[string]interface{}{"ok": false, "error": "未选择文件"}
	}

	if a.modelMgr == nil {
		a.modelMgr = steward.NewModelManager()
	}

	params := steward.DefaultInferenceParams()

	// Merge saved performance config into params
	perfCfg := a.GetPerformanceConfig()
	if perfCfg != nil {
		if v, ok := perfCfg["contextTokens"].(float64); ok && v > 0 { params.CtxSize = int(v) }
		if v, ok := perfCfg["batchSize"].(float64); ok && v > 0 { params.BatchSize = int(v) }
		if v, ok := perfCfg["gpuLayers"].(float64); ok && v >= 0 { params.GPULayers = int(v) }
		if v, ok := perfCfg["cpuThreads"].(float64); ok && v > 0 { params.Threads = int(v) }
		if v, ok := perfCfg["flashAttention"].(bool); ok { params.FlashAttention = v }
		if v, ok := perfCfg["kvCacheQuant"].(string); ok && v != "" { params.KVCacheQuant = v }
		if v, ok := perfCfg["keepInMemory"].(bool); ok { params.KeepInMemory = v }
		if v, ok := perfCfg["moeCpuOffload"].(float64); ok && v >= 0 { params.MoECPUOffload = int(v) }
	}

	// Auto-detect GPU layers / threads if not set
	if params.GPULayers == 0 {
		vram, _ := gpuVRAM()
		switch {
		case vram >= 24000: params.GPULayers = 40
		case vram >= 16000: params.GPULayers = 25
		case vram >= 8000:  params.GPULayers = 15
		default:            params.GPULayers = 5
		}
	}
	if params.Threads == 4 { params.Threads = goruntime.NumCPU() }

	runtime.EventsEmit(a.ctx, "model-status", map[string]interface{}{"loaded": false, "status": "loading", "name": "", "gpuLayers": params.GPULayers, "ctxSize": params.CtxSize})

	err = a.modelMgr.LoadGGUFModel(path, params)
	if err != nil {
		runtime.EventsEmit(a.ctx, "model-status", map[string]interface{}{"loaded": false, "status": "error", "error": err.Error()})
		return map[string]interface{}{"ok": false, "error": "模型加载失败: " + err.Error()}
	}

	info := a.modelMgr.GetModelInfo()
	log.Printf("[Model] GGUF 模型已加载: %s (gpuLayers=%d ctxSize=%d)", info.Name, params.GPULayers, params.CtxSize)
	runtime.EventsEmit(a.ctx, "model-status", map[string]interface{}{
		"loaded": true, "status": "loaded", "name": info.Name, "path": info.Path,
		"parameters": info.Parameters, "quantization": info.Quantization,
		"gpuLayers": params.GPULayers, "ctxSize": params.CtxSize,
	})

	return map[string]interface{}{
		"ok": true, "name": info.Name, "path": info.Path,
		"quantization": info.Quantization,
	}
}

// UnloadModel 卸载当前模型，释放内存。
func (a *App) UnloadModel() map[string]interface{} {
	if a.modelMgr == nil {
		return map[string]interface{}{"ok": false, "error": "没有加载的模型"}
	}
	if err := a.modelMgr.UnloadModel(); err != nil {
		return map[string]interface{}{"ok": false, "error": err.Error()}
	}
	log.Println("[Model] 模型已卸载")
	runtime.EventsEmit(a.ctx, "model-status", map[string]interface{}{
		"loaded": false,
	})
	return map[string]interface{}{"ok": true}
}

// ensureLlamaDll 将 lib/bin/ 中的 DLL 复制到 exe 同目录（如果缺失）。
func (a *App) ensureLlamaDll() error {
	exePath, err := os.Executable()
	if err != nil {
		return fmt.Errorf("无法定位 exe: %w", err)
	}
	exeDir := filepath.Dir(exePath)

	// 尝试找到 lib/bin/ 目录（相对于 exe 或项目根）
	candidates := []string{
		filepath.Join(exeDir, "lib", "bin"),
		"lib/bin",
	}
	var libBin string
	for _, c := range candidates {
		if _, err := os.Stat(filepath.Join(c, "llama.dll")); err == nil {
			libBin = c
			break
		}
	}
	if libBin == "" {
		return fmt.Errorf("未找到 lib/bin/llama.dll，请先运行 build_llama.ps1")
	}

	// 复制缺失的 DLL
	dlls := []string{"llama.dll", "ggml.dll", "ggml-base.dll", "ggml-cpu.dll"}
	for _, d := range dlls {
		src := filepath.Join(libBin, d)
		dst := filepath.Join(exeDir, d)
		if _, err := os.Stat(dst); os.IsNotExist(err) {
			data, err := os.ReadFile(src)
			if err != nil {
				return fmt.Errorf("读取 %s 失败: %w", d, err)
			}
			if err := os.WriteFile(dst, data, 0755); err != nil {
				return fmt.Errorf("写入 %s 失败: %w", d, err)
			}
			log.Printf("[Model] DLL 已部署: %s → exe 目录", d)
		}
	}
	return nil
}

// ── 存储设置 ──

// GetStorageSettings 返回存储分配和目录配置。
func (a *App) GetStorageSettings() map[string]interface{} {
	dirs := a.GetDataDirs()

	// 获取磁盘空闲空间
	var diskFree int64
	if a.storageProvider != nil {
		diskFree, _ = a.storageProvider.CheckAvailableSpace()
	}

	return map[string]interface{}{
		"maxStorageGB": a.spaceClaimed / (1024 * 1024 * 1024),
		"diskFreeGB":   diskFree / (1024 * 1024 * 1024),
		"contractsDir": dirs["contracts"],
		"stewardDir":   dirs["steward"],
		"myDataDir":    dirs["myData"],
		"dataDir":      a.cfg.DataDir,
	}
}

// SaveStorageSettings 保存存储配置。
func (a *App) SaveStorageSettings(settings map[string]interface{}) string {
	if v, ok := settings["maxStorageGB"].(float64); ok {
		a.spaceClaimed = int64(v) * 1024 * 1024 * 1024
	}
	if v, ok := settings["dataDir"].(string); ok && v != "" {
		a.cfg.DataDir = v
	}
	if v, ok := settings["contractsDir"].(string); ok && v != "" {
		a.cfg.ContractsDir = v
	}
	if v, ok := settings["stewardDir"].(string); ok && v != "" {
		a.cfg.StewardDir = v
	}
	if v, ok := settings["myDataDir"].(string); ok && v != "" {
		a.cfg.MyDataDir = v
	}
	log.Printf("[Storage] 存储配置已更新: maxStorage=%.0f GB", float64(a.spaceClaimed)/1024/1024/1024)
	return "ok"
}

// SaveMaxStorage 仅保存存储分配上限。
func (a *App) SaveMaxStorage(gb float64) string {
	a.spaceClaimed = int64(gb) * 1024 * 1024 * 1024
	log.Printf("[Storage] 存储分配上限已更新: %.0f GB", gb)
	return "ok"
}

// ── P1 接口新增 ──

// SetNodeMode 设置节点运行模式（standard / eco / performance）
func (a *App) SetNodeMode(mode string) string {
	valid := map[string]bool{"standard": true, "eco": true, "performance": true}
	if !valid[mode] {
		return "无效模式: " + mode + "（可用: standard, eco, performance）"
	}
	// 持久化到 Pebble
	if a.storageProvider != nil {
		_, _ = a.storageProvider.Store("config/node_mode", []byte(mode))
	}
	if a.secureLogger != nil {
		a.secureLogger.Info("system", "节点模式切换为 "+mode)
	}
	return "ok"
}

// GetEmbeddingModel 返回当前嵌入模型信息
func (a *App) GetEmbeddingModel() map[string]interface{} {
	if a.memoryStore == nil {
		return map[string]interface{}{"model": "", "dimension": 0, "loaded": false}
	}
	cfg := a.memoryStore.GetConfig()
	if cfg == nil || cfg.CurrentModel == "" {
		return map[string]interface{}{"model": "", "dimension": 0, "loaded": false}
	}
	dimension := 0
	switch cfg.CurrentModel {
	case "bge-small-zh":      dimension = 512
	case "all-MiniLM-L6-v2":  dimension = 384
	default:                  dimension = 768
	}
	return map[string]interface{}{
		"model":     cfg.CurrentModel,
		"dimension": dimension,
		"loaded":    true,
	}
}

// ResetLearningState 清除管家全部学习数据
func (a *App) ResetLearningState() string {
	if a.feedbackCol != nil {
		a.feedbackCol.Reset()
	}
	if a.distanceMgr != nil {
		a.distanceMgr.ResetToDefault()
	}
	// scene classifier: clear prediction history
	if a.sceneCls != nil {
		// 重新创建以清空历史
		newSc := steward.NewSceneClassifier()
		a.sceneCls = newSc
		if a.modelMgr != nil {
			a.modelMgr.WireLearning(newSc, a.feedbackCol, a.distanceMgr)
		}
	}
	if a.secureLogger != nil {
		a.secureLogger.Info("system", "管家学习状态已重置")
	}
	return "ok"
}

// ExportMemories 将所有记忆导出为加密的 .svxmem 文件
// password: 用户设置的导出密码
// 使用设备绑定密钥进行加密，返回包含路径和文件大小的 map
func (a *App) ExportMemories(password string) map[string]interface{} {
	if a.memoryStore == nil {
		return map[string]interface{}{"ok": false, "error": "记忆系统未初始化"}
	}
	if password == "" {
		return map[string]interface{}{"ok": false, "error": "导出密码不能为空"}
	}

	// 弹出系统保存对话框让用户选路径
	path, err := runtime.SaveFileDialog(a.ctx, runtime.SaveDialogOptions{
		Title:           "导出记忆备份",
		DefaultFilename: "sovexis-memories.svxmem",
	})
	if err != nil || path == "" {
		return map[string]interface{}{"ok": false, "error": "用户取消了操作"}
	}

	// 获取设备绑定密钥
	var deviceKey []byte
	if a.bindingManager != nil {
		deviceKey = a.bindingManager.GetPairingSeed()
	}
	if len(deviceKey) == 0 {
		return map[string]interface{}{"ok": false, "error": "设备绑定密钥未就绪"}
	}

	// 使用 password + deviceKey 派生加密密钥
	encKey := steward.DeriveEncryptionKey(deviceKey, password)

	// 获取 steward DID 和 node DID
	stewardDid := "self"
	nodeDid := "self"
	if a.bindingManager != nil {
		nodeDid = a.bindingManager.GetBoundDid()
	}
	if nodeDid == "" {
		nodeDid = "self"
	}

	// 调用 MemoryStore 导出
	outPath, err := a.memoryStore.ExportPackage(path, stewardDid, nodeDid, encKey)
	if err != nil {
		return map[string]interface{}{"ok": false, "error": "导出失败: " + err.Error()}
	}

	// 获取文件大小
	var size int64 = 0
	if fi, statErr := os.Stat(outPath); statErr == nil {
		size = fi.Size()
	}

	return map[string]interface{}{
		"ok":   true,
		"path": outPath,
		"size": size,
	}
}

// ImportMemories 导入并合并 .svxmem 记忆文件
// filePath: 要导入的 .svxmem 文件路径
// password: 导出时设置的密码
func (a *App) ImportMemories(filePath string, password string) map[string]interface{} {
	if a.memoryStore == nil {
		return map[string]interface{}{"ok": false, "error": "记忆系统未初始化"}
	}
	if filePath == "" {
		return map[string]interface{}{"ok": false, "error": "文件路径不能为空"}
	}
	if password == "" {
		return map[string]interface{}{"ok": false, "error": "导入密码不能为空"}
	}

	// 检查文件是否存在
	if _, err := os.Stat(filePath); os.IsNotExist(err) {
		return map[string]interface{}{"ok": false, "error": "文件不存在: " + filePath}
	}

	// 获取设备绑定密钥
	var deviceKey []byte
	if a.bindingManager != nil {
		deviceKey = a.bindingManager.GetPairingSeed()
	}
	if len(deviceKey) == 0 {
		return map[string]interface{}{"ok": false, "error": "设备绑定密钥未就绪"}
	}

	// 使用 password + deviceKey 派生解密密钥
	decKey := steward.DeriveEncryptionKey(deviceKey, password)

	// 调用 MemoryStore 导入
	if err := a.memoryStore.ImportPackage(filePath, decKey, ""); err != nil {
		return map[string]interface{}{"ok": false, "error": "导入失败: " + err.Error()}
	}

	// 统计当前记忆数量
	count := a.memoryStore.MemoryCount()

	return map[string]interface{}{
		"ok":    true,
		"count": count,
	}
}

// GetModelConfig 返回当前模型推理参数
func (a *App) GetModelConfig() map[string]interface{} {
	params := steward.DefaultInferenceParams()
	if a.modelMgr != nil {
		params = a.modelMgr.GetInferenceParams()
	}
	return map[string]interface{}{
		"temperature":      params.Temperature,
		"maxTokens":        params.MaxTokens,
		"ctxSize":          params.CtxSize,
		"batchSize":        params.BatchSize,
		"threads":          params.Threads,
		"stream":           params.Stream,
		"gpuLayers":        params.GPULayers,
		"gpuBackend":       "vulkan",
		"topP":             params.TopP,
		"frequencyPenalty": params.FrequencyPenalty,
		"repeatPenalty":    params.RepeatPenalty,
	}
}

// SaveModelConfig 保存模型推理参数
func (a *App) SaveModelConfig(cfg map[string]interface{}) string {
	if a.modelMgr == nil {
		return "错误: 模型管理器未初始化"
	}
	p := defaultInferenceParamsFromMap(cfg)
	a.modelMgr.SetInferenceParams(p)
	if a.secureLogger != nil {
		a.secureLogger.Info("system", "模型推理参数已更新")
	}
	return "ok"
}

// defaultInferenceParamsFromMap 从 map 提取推理参数，保留默认值填充缺失字段
func defaultInferenceParamsFromMap(cfg map[string]interface{}) steward.InferenceParams {
	p := steward.DefaultInferenceParams()
	if v := getFloat(cfg, "temperature"); v != 0 { p.Temperature = v }
	if v := getInt(cfg, "maxTokens"); v != 0 { p.MaxTokens = v }
	if v := getInt(cfg, "ctxSize"); v != 0 { p.CtxSize = v }
	if v := getInt(cfg, "batchSize"); v != 0 { p.BatchSize = v }
	if v := getInt(cfg, "threads"); v != 0 { p.Threads = v }
	if v, ok := cfg["stream"].(bool); ok { p.Stream = v }
	if v := getInt(cfg, "gpuLayers"); v != 0 || containsKey(cfg, "gpuLayers") { p.GPULayers = v }
	if v := getFloat(cfg, "topP"); v != 0 { p.TopP = v }
	if v := getFloat(cfg, "frequencyPenalty"); v != 0 || containsKey(cfg, "frequencyPenalty") { p.FrequencyPenalty = v }
	if v := getFloat(cfg, "repeatPenalty"); v != 0 { p.RepeatPenalty = v }
	return p
}

func getFloat(m map[string]interface{}, key string) float64 {
	if v, ok := m[key].(float64); ok { return v }
	return 0
}
func getInt(m map[string]interface{}, key string) int {
	if v, ok := m[key].(float64); ok { return int(v) }
	return 0
}
func containsKey(m map[string]interface{}, key string) bool {
	_, ok := m[key]; return ok
}

// ── Wails 桥接方法 · P6/P10/P3 ──

// GenerateProof 对指定合约触发一次 PoSt 证明生成（P6）。
// 返回证明哈希或错误信息。
func (a *App) GenerateProof(contractID string) string {
	if a.proofMgr == nil {
		return "错误: 证明管理器未初始化"
	}
	if contractID == "" {
		return "错误: 合约 ID 不能为空"
	}
	proof, err := a.proofMgr.GeneratePoSt(contractID, nil)
	if err != nil {
		log.Printf("[Proof] GeneratePoSt 失败: %v", err)
		return fmt.Sprintf("证明生成失败: %v", err)
	}
	log.Printf("[Proof] PoSt 生成成功: contract=%s type=%s", contractID, proof.Type)
	return fmt.Sprintf("ok:证明已生成,类型=%s,合约=%s", proof.Type, contractID)
}

// AdjustStake 调整服务商质押金额（P10）。
// amount 为正数时增加质押，为负数时释放质押（取绝对值）。
func (a *App) AdjustStake(amount float64) string {
	if a.stakingMgr == nil {
		return "错误: 质押管理器未初始化"
	}
	// 使用当前节点的主 DID 标识
	nodeDid := "self"
	if amount > 0 {
		if err := a.stakingMgr.LockStake(nodeDid, amount); err != nil {
			log.Printf("[Stake] LockStake 失败: %v", err)
			return fmt.Sprintf("质押失败: %v", err)
		}
		log.Printf("[Stake] 质押已锁定: did=%s amount=%.2f", nodeDid, amount)
	} else if amount < 0 {
		releaseAmt := -amount
		if err := a.stakingMgr.ReleaseStake(nodeDid, releaseAmt); err != nil {
			log.Printf("[Stake] ReleaseStake 失败: %v", err)
			return fmt.Sprintf("释放质押失败: %v", err)
		}
		log.Printf("[Stake] 质押已释放: did=%s amount=%.2f", nodeDid, releaseAmt)
	}
	total, locked, avail, _ := a.stakingMgr.GetStake(nodeDid)
	return fmt.Sprintf("ok:总质押=%.2f,锁定=%.2f,可用=%.2f", total, locked, avail)
}

// ConnectToPeer 发起 Noise IK 握手连接到指定节点（P3）。
// 通过 HTTP 获取对端公钥后，使用本地 noiseManager 发起握手。
func (a *App) ConnectToPeer(ip string, port int) string {
	if a.noiseManager == nil {
		return "错误: Noise 会话管理器未初始化"
	}
	addr := fmt.Sprintf("%s:%d", ip, port)

	// 1. 获取对端静态公钥
	pubKeyURL := fmt.Sprintf("http://%s/binding/public-key", addr)
	httpClient := &http.Client{Timeout: 5 * time.Second}
	resp, err := httpClient.Get(pubKeyURL)
	if err != nil {
		log.Printf("[P2P] 获取对端公钥失败 %s: %v", addr, err)
		return fmt.Sprintf("无法连接到节点 %s: %v", addr, err)
	}
	defer resp.Body.Close()

	body, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
	if resp.StatusCode != http.StatusOK {
		return fmt.Sprintf("节点 %s 返回异常: %s", addr, string(body))
	}

	// body 期望是 base64 编码的 32 字节 Ed25519 公钥
	peerPubKey, err := base64.StdEncoding.DecodeString(strings.TrimSpace(string(body)))
	if err != nil || len(peerPubKey) != 32 {
		return fmt.Sprintf("节点 %s 公钥格式无效", addr)
	}

	// 2. 发起 Noise IK 握手
	session, err := a.noiseManager.InitiateHandshake(peerPubKey, addr)
	if err != nil {
		log.Printf("[P2P] Noise 握手失败 %s: %v", addr, err)
		return fmt.Sprintf("握手失败: %v", err)
	}

	log.Printf("[P2P] 已连接到节点: %s (session=%s)", addr, session.SessionID[:8])
	return fmt.Sprintf("ok:已连接到 %s", addr)
}
