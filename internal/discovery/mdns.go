// Package discovery 实现了节点发现服务
package discovery

import (
	"context"
	"fmt"
	"log"
	"net"
	"os"
	"strings"
	"sync"
	"time"

	"github.com/hashicorp/mdns"
)

const (
	// 服务类型
	ServiceType = "_sovexis-node._tcp"
	ServiceDomain = "local."

	// 扫描间隔
	scanInterval = 30 * time.Second

	// 最大历史记录
	maxPeersHistory = 50
)

// MDNSDiscovery mDNS 服务注册与发现接口
type MDNSDiscovery interface {
	// Register 注册本地 Node 到 mDNS
	Register(port int, did string) error
	// Discover 扫描局域网内的 Sovexis Node 实例
	Discover() (<-chan *NodeInfo, error)
	// Stop 停止 mDNS 服务
	Stop() error
}

// NodeInfo 发现的节点信息
type NodeInfo struct {
	Hostname string
	IP       net.IP
	Port     int
	DID      string
	Version  string
	SeenAt   time.Time
}

// MdnsService mDNS 发现服务实现
type MdnsService struct {
	ctx      context.Context
	cancel   context.CancelFunc
	port     int
	nodeDID  string
	instanceName string

	mu         sync.RWMutex
	peers      map[string]*NodeInfo
	localIP    net.IP
	server     *mdns.Server

	// 发现通道
	discoverCh chan *NodeInfo
}

// NewMdnsService 创建 mDNS 服务
func NewMdnsService() *MdnsService {
	ctx, cancel := context.WithCancel(context.Background())
	return &MdnsService{
		ctx:        ctx,
		cancel:     cancel,
		peers:      make(map[string]*NodeInfo),
		discoverCh: make(chan *NodeInfo, 10),
	}
}

// Start 启动 mDNS 服务
func (s *MdnsService) Start(ctx context.Context) error {
	// 获取本机 IP
	if err := s.detectLocalIP(); err != nil {
		return fmt.Errorf("获取本机网络地址失败: %w", err)
	}

	// 生成实例名
	hostname, _ := getHostname()
	s.instanceName = fmt.Sprintf("Sovexis-Node-%s", hostname)

	log.Printf("[Discovery] mDNS 服务已准备就绪，实例名: %s", s.instanceName)
	return nil
}

// Register 注册本地 Node 到 mDNS (NP-06a: 启用 mdns.Server 进行服务广播)
func (s *MdnsService) Register(port int, did string) error {
	s.mu.Lock()
	s.port = port
	s.nodeDID = did
	s.localIP = s.getLocalIP()
	s.mu.Unlock()

	// NP-06a: 创建 mdns.Server 实际广播服务
	hostname, _ := getHostname()
	info := []string{
		fmt.Sprintf("did=%s", did),
		fmt.Sprintf("version=%s", "0.1.0"),
		fmt.Sprintf("hostname=%s", hostname),
	}
	server, err := mdns.NewServer(&mdns.Config{
		Zone: &mdns.MDNSService{
			Instance: s.instanceName,
			Service:  ServiceType,
			Domain:   ServiceDomain,
			Port:     port,
			IPs:      []net.IP{s.localIP},
			TXT:      info,
		},
	})
	if err != nil {
		log.Printf("[Discovery] mDNS 服务注册失败: %v", err)
	} else {
		s.mu.Lock()
		s.server = server
		s.mu.Unlock()
		log.Printf("[Discovery] mDNS 已注册广播: %s:%d (DID: %s)", s.localIP.String(), port, did)
	}

	// 启动发现循环
	go s.discoverLoop()

	return nil
}

// LocalNodeInfo 返回本地节点信息
func (s *MdnsService) LocalNodeInfo() *NodeInfo {
	s.mu.RLock()
	defer s.mu.RUnlock()

	if s.localIP == nil || s.port == 0 {
		return nil
	}

	return &NodeInfo{
		Hostname: s.instanceName,
		IP:       s.localIP,
		Port:     s.port,
		DID:      s.nodeDID,
		Version:  "0.1.0",
		SeenAt:   time.Now(),
	}
}

// discoverLoop 持续发现局域网内的节点
func (s *MdnsService) discoverLoop() {
	ticker := time.NewTicker(scanInterval)
	defer ticker.Stop()

	// 立即执行一次发现
	s.doDiscover()

	for {
		select {
		case <-s.ctx.Done():
			return
		case <-ticker.C:
			s.doDiscover()
		}
	}
}

// doDiscover 执行一次发现
func (s *MdnsService) doDiscover() {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	entries := make(chan *mdns.ServiceEntry, 10)
	errCh := make(chan error, 1)

	go func() {
		errCh <- mdns.Query(&mdns.QueryParam{
			Service: ServiceType,
			Domain:  ServiceDomain,
			Timeout: 5 * time.Second,
			Entries: entries,
		})
	}()

	for {
		select {
		case entry, ok := <-entries:
			if !ok {
				return
			}
			s.handleEntry(entry)
		case <-ctx.Done():
			return
		case err := <-errCh:
			if err != nil {
				log.Printf("[Discovery] mDNS 查询失败: %v", err)
			}
			return
		}
	}
}

// handleEntry 处理发现的服务条目
func (s *MdnsService) handleEntry(entry *mdns.ServiceEntry) {
	if entry == nil {
		return
	}

	// 跳过自身
	if entry.Name == s.instanceName || strings.HasPrefix(entry.Name, s.instanceName+".") {
		return
	}

	// 解析 TXT 记录
	txtMap := parseTXT(entry.InfoFields)

	// 获取 IP
	var ip net.IP
	if len(entry.AddrV4) > 0 {
		ip = entry.AddrV4
	} else if len(entry.AddrV6) > 0 {
		ip = entry.AddrV6
	}

	if ip == nil {
		return
	}

	// 提取主机名（从完整名称中）
	hostname := entry.Name
	if idx := strings.Index(hostname, "."); idx > 0 {
		hostname = hostname[:idx]
	}

	peer := &NodeInfo{
		Hostname: hostname,
		IP:       ip,
		Port:     entry.Port,
		DID:      txtMap["did"],
		Version:  txtMap["version"],
		SeenAt:   time.Now(),
	}

	// 检查是否是已知节点
	s.mu.Lock()
	key := fmt.Sprintf("%s:%d", ip.String(), entry.Port)
	existing, known := s.peers[key]

	if !known || existing.SeenAt.Before(peer.SeenAt) {
		s.peers[key] = peer

		// 限制历史记录大小
		if len(s.peers) > maxPeersHistory {
			s.pruneOldestPeer()
		}

		// 发送发现通知
		select {
		case s.discoverCh <- peer:
		default:
		}

		if !known {
			log.Printf("[Discovery] 发现新节点: %s (%s:%d) DID: %s",
				hostname, ip.String(), entry.Port, txtMap["did"])
		}
	}
	s.mu.Unlock()
}

// parseTXT 解析 TXT 记录
func parseTXT(fields []string) map[string]string {
	result := make(map[string]string)
	for _, field := range fields {
		parts := strings.SplitN(field, "=", 2)
		if len(parts) == 2 {
			result[parts[0]] = parts[1]
		}
	}
	return result
}

// pruneOldestPeer 删除最旧的节点记录
func (s *MdnsService) pruneOldestPeer() {
	var oldestKey string
	var oldestTime time.Time

	for key, peer := range s.peers {
		if oldestTime.IsZero() || peer.SeenAt.Before(oldestTime) {
			oldestKey = key
			oldestTime = peer.SeenAt
		}
	}

	if oldestKey != "" {
		delete(s.peers, oldestKey)
	}
}

// Discover 返回发现通道
func (s *MdnsService) Discover() (<-chan *NodeInfo, error) {
	return s.discoverCh, nil
}

// GetPeers 获取所有发现的节点
func (s *MdnsService) GetPeers() []*NodeInfo {
	s.mu.RLock()
	defer s.mu.RUnlock()

	peers := make([]*NodeInfo, 0, len(s.peers))
	for _, peer := range s.peers {
		peers = append(peers, peer)
	}
	return peers
}

// GetPeerByDID 根据 DID 查找节点
func (s *MdnsService) GetPeerByDID(did string) *NodeInfo {
	s.mu.RLock()
	defer s.mu.RUnlock()

	for _, peer := range s.peers {
		if peer.DID == did {
			return peer
		}
	}
	return nil
}

// Stop 停止 mDNS 服务
func (s *MdnsService) Stop() error {
	s.cancel()

	if s.server != nil {
		if err := s.server.Shutdown(); err != nil {
			return fmt.Errorf("关闭 mDNS 服务失败: %w", err)
		}
		s.server = nil
	}

	close(s.discoverCh)

	s.mu.Lock()
	s.peers = make(map[string]*NodeInfo)
	s.mu.Unlock()

	log.Println("[Discovery] mDNS 服务已停止")
	return nil
}

// getLocalIP 获取本地 IP
func (s *MdnsService) getLocalIP() net.IP {
	return s.localIP
}

// detectLocalIP 检测本地 IP
func (s *MdnsService) detectLocalIP() error {
	addrs, err := net.InterfaceAddrs()
	if err != nil {
		return err
	}

	for _, addr := range addrs {
		if ipnet, ok := addr.(*net.IPNet); ok && !ipnet.IP.IsLoopback() {
			if ipnet.IP.To4() != nil {
				s.localIP = ipnet.IP
				return nil
			}
		}
	}

	return fmt.Errorf("未找到可用网络接口")
}

// getHostname 获取主机名
func getHostname() (string, error) {
	hostname, err := getSystemHostname()
	if err != nil {
		return "unknown", err
	}
	// 简化主机名，移除域名部分
	return strings.SplitN(hostname, ".", 2)[0], nil
}

// getSystemHostname 获取系统主机名
func getSystemHostname() (string, error) {
	return os.Hostname()
}
