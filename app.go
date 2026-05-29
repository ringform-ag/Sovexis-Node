package main

import (
	"context"
	"encoding/base64"
	"fmt"
	"log"
	"net/http"
	"os"
	"sync"
	"time"

	"github.com/wailsapp/wails/v2/pkg/runtime"

	"github.com/sovexis/node/internal/api"
	"github.com/sovexis/node/internal/discovery"
	"github.com/sovexis/node/internal/noise"
	"github.com/sovexis/node/internal/storage"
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
	mdns            *discovery.MdnsService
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
	Port     int
	DataDir  string
	LogLevel string
}

// ── Wails 生命周期 ──

func (a *App) Startup(ctx context.Context) {
	a.ctx = ctx
	a.cfg = &Config{
		Port:     8100,
		DataDir:  os.ExpandEnv("$HOME/.sovexis-node/data"),
		LogLevel: "info",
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

	a.mdns = discovery.NewMdnsService()
	if err := a.mdns.Start(context.Background()); err != nil {
		log.Printf("[Discovery] mDNS 启动非致命失败: %v", err)
	}
	log.Println("[Discovery] mDNS 服务已启动")
}

func (a *App) startHTTP() {
	server := api.NewServer(a.cfg.Port, &api.Dependencies{
		NoiseManager: a.noiseManager,
		Storage:      a.storageProvider,
		Signer:       a.signer,
		Scorer:       a.scorer,
		Discovery:    a.mdns,
		DataDir:      a.cfg.DataDir,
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

// GetNodeStatus 返回节点运行状态。
func (a *App) GetNodeStatus() map[string]interface{} {
	a.mu.Lock()
	defer a.mu.Unlock()

	uptime := "未运行"
	if a.running {
		uptime = formatDuration(time.Since(a.startTime))
	}

	return map[string]interface{}{
		"running":   a.running,
		"port":      a.cfg.Port,
		"version":   Version,
		"uptime":    uptime,
		"dataDir":   a.cfg.DataDir,
		"deviceCount": 0,
	}
}

// GetPublicKey 返回 Noise 静态公钥（Base64）。
func (a *App) GetPublicKey() string {
	if a.noiseManager == nil {
		return ""
	}
	return base64.StdEncoding.EncodeToString(a.noiseManager.GetStaticPublicKey())
}

// GetServices 返回各服务开关状态。
func (a *App) GetServices() map[string]interface{} {
	a.mu.Lock()
	defer a.mu.Unlock()

	return map[string]interface{}{
		"storage": map[string]interface{}{
			"name":    "存储备份",
			"running": a.running,
			"enabled": a.running,
		},
		"tss": map[string]interface{}{
			"name":    "TSS 协同签名",
			"running": a.running,
			"enabled": a.running,
		},
		"ai": map[string]interface{}{
			"name":    "AI 推理",
			"running": false,
			"enabled": false,
			"comingSoon": true,
		},
	}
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

// GetConnectedDevices 返回已连接设备列表。
func (a *App) GetConnectedDevices() []map[string]interface{} {
	// 当前由 Noise 会话管理器追踪
	return []map[string]interface{}{}
}

// GetLogs 返回最近日志。
func (a *App) GetLogs(level string) []map[string]interface{} {
	return []map[string]interface{}{}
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

func formatDuration(d time.Duration) string {
	h := int(d.Hours())
	m := int(d.Minutes()) % 60
	if h > 0 {
		return fmt.Sprintf("%dh %dm", h, m)
	}
	return fmt.Sprintf("%dm", m)
}
