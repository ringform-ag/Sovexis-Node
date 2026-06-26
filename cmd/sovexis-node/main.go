package main

import (
	"context"
	"encoding/base64"
	"flag"
	"fmt"
	"log"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"syscall"
	"time"

	"github.com/sovexis/node/internal/api"
	"github.com/sovexis/node/internal/discovery"
	"github.com/sovexis/node/internal/noise"
	"github.com/sovexis/node/internal/storage"
	"github.com/sovexis/node/internal/trust"
	"github.com/sovexis/node/internal/tss"
)

// 版本信息
const (
	Version   = "0.1.0"
	BuildTime = "2026-05-25"
)

// 配置
type Config struct {
	Port     int    // HTTP 端口，默认 8100
	DataDir  string // 数据目录，默认 ~/.sovexis-node/data
	LogLevel string // 日志级别
}

func main() {
	log.SetFlags(log.LstdFlags | log.Lshortfile)
	log.Printf("Sovexis Node v%s (构建时间: %s)", Version, BuildTime)

	// 解析命令行参数
	cfg := parseFlags()

	// 创建数据目录
	if err := os.MkdirAll(cfg.DataDir, 0700); err != nil {
		log.Fatalf("创建数据目录失败: %v", err)
	}

	// 初始化核心组件
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	// 1. 初始化 Noise 会话管理器
	noiseManager, err := noise.NewSessionManager(cfg.DataDir)
	if err != nil {
		log.Fatalf("初始化 Noise 会话管理器失败: %v", err)
	}
	defer noiseManager.Close()
	log.Println("[Noise] 会话管理器已初始化")
	staticPubKey := noiseManager.GetStaticPublicKey()
	pubKeyB64 := base64.StdEncoding.EncodeToString(staticPubKey)
	log.Printf("[Noise] 静态公钥: %s", pubKeyB64)
	log.Println("")
	log.Println("══════════════════════════════════════════════════════")
	log.Println("  📋 请将此公钥粘贴到 Sovexis App「我的节点」页面：")
	log.Println("")
	log.Println("     ", pubKeyB64)
	log.Println("")
	log.Println("══════════════════════════════════════════════════════")
	log.Println("")

	// 2. 初始化加密存储
	storageProvider, err := storage.NewProvider(cfg.DataDir)
	if err != nil {
		log.Fatalf("初始化存储提供者失败: %v", err)
	}
	defer storageProvider.Close()
	log.Println("[Storage] Pebble 存储已初始化")

	// 3. 初始化 TSS 签名器
	signer := tss.NewSigner()
	log.Println("[TSS] 签名器已初始化")

	// 4. 初始化信任评分器（带持久化）
	var scoreStore *trust.PebbleScoreStore
	scorer := trust.NewScorer()
	scoreStore, err = trust.NewScoreStore(cfg.DataDir)
	if err != nil {
		log.Printf("[Trust] 初始化评分存储失败: %v，将使用内存模式", err)
	} else {
		scorer = trust.NewScorerWithStore(scoreStore)
		log.Println("[Trust] 信任评分器已初始化（持久化模式）")
	}

	// 5. 初始化 mDNS 发现服务
	mdns := discovery.NewMdnsService()
	if err := mdns.Start(ctx); err != nil {
		log.Printf("[Discovery] mDNS 启动失败 (非致命): %v", err)
	}
	defer mdns.Stop()
	log.Println("[Discovery] mDNS 服务已启动")

	// 6. 创建 HTTP 服务器
	server := api.NewServer(cfg.Port, &api.Dependencies{
		NoiseManager:   noiseManager,
		Storage:       storageProvider,
		Signer:        signer,
		Scorer:        scorer,
		Discovery:     mdns,
		DataDir:       cfg.DataDir,
	})

	// 启动 HTTP 服务器
	addr := fmt.Sprintf(":%d", cfg.Port)
	srv := &http.Server{
		Addr:         addr,
		Handler:      server.Router(),
		ReadTimeout:  30 * time.Second,
		WriteTimeout: 30 * time.Second,
		IdleTimeout:  60 * time.Second,
	}

	// 启动 goroutine
	go func() {
		log.Printf("[HTTP] 服务器启动于端口 %d", cfg.Port)
		if err := srv.ListenAndServe(); err != nil && err != http.ErrServerClosed {
			log.Fatalf("HTTP 服务器失败: %v", err)
		}
	}()

	// 等待终止信号
	quit := make(chan os.Signal, 1)
	signal.Notify(quit, syscall.SIGINT, syscall.SIGTERM)
	<-quit

	log.Println("[Shutdown] 正在关闭...")
	cancel()

	// 优雅关闭
	shutdownCtx, shutdownCancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer shutdownCancel()

	if err := srv.Shutdown(shutdownCtx); err != nil {
		log.Printf("[Shutdown] HTTP 服务器强制关闭: %v", err)
	}

	log.Println("[Shutdown] Sovexis Node 已退出")
}

func parseFlags() *Config {
	cfg := &Config{
		Port:     8100,
		DataDir:  defaultDataDir(),
		LogLevel: "info",
	}

	flag.IntVar(&cfg.Port, "port", cfg.Port, "HTTP 端口")
	flag.StringVar(&cfg.DataDir, "data-dir", cfg.DataDir, "数据目录")
	flag.StringVar(&cfg.LogLevel, "log-level", cfg.LogLevel, "日志级别 (debug/info/warn/error)")
	flag.Parse()

	return cfg
}

func defaultDataDir() string {
	// Windows: %USERPROFILE%\.sovexis-node\data
	// Unix: $HOME/.sovexis-node/data
	if home := os.Getenv("USERPROFILE"); home != "" {
		return filepath.Join(home, ".sovexis-node", "data")
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return ".sovexis-node/data"
	}
	return filepath.Join(home, ".sovexis-node", "data")
}
