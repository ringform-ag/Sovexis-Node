// Package p2p · NAT 穿透 (Phase 3)
//
// 通过多 STUN 服务器查询公网 UDP 地址，双方交换候选地址后打洞。
// STUN 请求不携带节点 DID。查询结果交叉验证。
// 无须 pion 依赖 —— 使用原始 RFC 5389 STUN Binding 请求。
package p2p

import (
	"crypto/rand"
	"encoding/binary"
	"fmt"
	"log"
	"net"
	"sync"
	"time"
)

// ── STUN Constants (RFC 5389) ──

const (
	stunMagicCookie  = 0x2112A442
	stunBindingReq   = 0x0001
	stunBindingResp  = 0x0101
	stunAttrMappedAddr = 0x0001
	stunAttrXorMapped  = 0x0020
	stunTimeout        = 3 * time.Second
)

// DefaultSTUNServers 默认 STUN 服务器列表（至少 3 个，用户可自定义）
var DefaultSTUNServers = []string{
	"stun.l.google.com:19302",
	"stun1.l.google.com:19302",
	"stun.cloudflare.com:3478",
}

// ── NAT Result ──

// NATResult contains a discovered public address.
type NATResult struct {
	Server    string `json:"stun_server"`
	PublicIP  string `json:"public_ip"`
	PublicPort int   `json:"public_port"`
	LatencyMs int64  `json:"latency_ms"`
}

// ── NAT Traversal Manager ──

// NATTraversalManager handles STUN-based NAT discovery and UDP hole punching.
type NATTraversalManager struct {
	mu           sync.RWMutex
	stunServers  []string
	publicAddrs  []NATResult
	udpConn      *net.UDPConn
}

// NewNATTraversalManager creates a NAT traversal manager.
func NewNATTraversalManager(stunServers []string) *NATTraversalManager {
	if len(stunServers) == 0 {
		stunServers = DefaultSTUNServers
	}
	return &NATTraversalManager{
		stunServers: stunServers,
	}
}

// ── STUN Binding Request ──

// DiscoverPublicAddr queries all configured STUN servers for the public address.
func (nt *NATTraversalManager) DiscoverPublicAddr() []NATResult {
	nt.mu.Lock()
	defer nt.mu.Unlock()

	nt.publicAddrs = nil

	for _, server := range nt.stunServers {
		result := nt.querySTUN(server)
		if result != nil {
			nt.publicAddrs = append(nt.publicAddrs, *result)
		}
	}

	// Cross-validation: require at least 2 servers agree on the IP
	nt.crossValidate()

	log.Printf("[NAT] STUN discovery complete: %d/%d servers responded, %d addresses validated",
		len(nt.publicAddrs), len(nt.stunServers), len(nt.publicAddrs))
	return nt.publicAddrs
}

func (nt *NATTraversalManager) querySTUN(server string) *NATResult {
	start := time.Now()

	conn, err := net.DialTimeout("udp", server, stunTimeout)
	if err != nil {
		log.Printf("[NAT] STUN dial %s failed: %v", server, err)
		return nil
	}
	defer conn.Close()

	// Build STUN Binding Request (RFC 5389)
	req := nt.buildBindingRequest()

	if _, err := conn.Write(req); err != nil {
		log.Printf("[NAT] STUN write %s failed: %v", server, err)
		return nil
	}

	// Read response
	resp := make([]byte, 256)
	conn.SetReadDeadline(time.Now().Add(stunTimeout))
	n, err := conn.Read(resp)
	if err != nil {
		log.Printf("[NAT] STUN read %s failed: %v", server, err)
		return nil
	}

	// Parse response
	ip, port := nt.parseBindingResponse(resp[:n])
	if ip == "" {
		return nil
	}

	latency := time.Since(start).Milliseconds()
	return &NATResult{
		Server:     server,
		PublicIP:   ip,
		PublicPort: port,
		LatencyMs: latency,
	}
}

func (nt *NATTraversalManager) buildBindingRequest() []byte {
	buf := make([]byte, 20)

	// Message Type: Binding Request (0x0001)
	binary.BigEndian.PutUint16(buf[0:2], stunBindingReq)
	// Message Length: 0 (no attributes)
	binary.BigEndian.PutUint16(buf[2:4], 0)
	// Magic Cookie
	binary.BigEndian.PutUint32(buf[4:8], stunMagicCookie)
	// Transaction ID: 12 random bytes
	rand.Read(buf[8:20])

	return buf
}

func (nt *NATTraversalManager) parseBindingResponse(data []byte) (string, int) {
	if len(data) < 20 {
		return "", 0
	}

	// Verify message type is Binding Success Response
	msgType := binary.BigEndian.Uint16(data[0:2])
	if msgType != stunBindingResp {
		return "", 0
	}

	msgLen := int(binary.BigEndian.Uint16(data[2:4]))
	if 20+msgLen > len(data) {
		return "", 0
	}

	// Parse attributes
	attrs := data[20 : 20+msgLen]
	for i := 0; i+4 <= len(attrs); {
		attrType := binary.BigEndian.Uint16(attrs[i : i+2])
		attrLen := int(binary.BigEndian.Uint16(attrs[i+2 : i+4]))
		i += 4

		if attrType == stunAttrMappedAddr || attrType == stunAttrXorMapped {
			if i+attrLen > len(attrs) {
				break
			}
			// MAPPED-ADDRESS: [0]family, [2]port, [4]ip
			if attrLen >= 8 && attrs[i] == 0x01 { // IPv4
				port := int(binary.BigEndian.Uint16(attrs[i+2 : i+4]))
				ip := net.IPv4(attrs[i+4], attrs[i+5], attrs[i+6], attrs[i+7])
				return ip.String(), port
			}
		}
		i += attrLen
		// Align to 4 bytes
		if attrLen%4 != 0 {
			i += 4 - (attrLen % 4)
		}
	}
	return "", 0
}

// crossValidate filters results to those with IP consensus across at least 2 servers.
func (nt *NATTraversalManager) crossValidate() {
	if len(nt.publicAddrs) < 2 {
		return
	}

	ipCount := make(map[string]int)
	for _, r := range nt.publicAddrs {
		ipCount[r.PublicIP]++
	}

	validated := make([]NATResult, 0)
	for _, r := range nt.publicAddrs {
		if ipCount[r.PublicIP] >= 2 {
			validated = append(validated, r)
		}
	}
	nt.publicAddrs = validated
}

// ── UDP Hole Punching ──

// PunchHole initiates UDP hole punching to a peer.
// Both sides call this simultaneously with each other's public addresses.
func (nt *NATTraversalManager) PunchHole(localPort int, peerAddr string) (*net.UDPConn, error) {
	localAddr := &net.UDPAddr{Port: localPort}
	peerUDPAddr, err := net.ResolveUDPAddr("udp", peerAddr)
	if err != nil {
		return nil, fmt.Errorf("resolve peer: %w", err)
	}

	conn, err := net.ListenUDP("udp", localAddr)
	if err != nil {
		return nil, fmt.Errorf("listen UDP: %w", err)
	}

	// Send binding packets (up to 5 attempts)
	bindPkt := make([]byte, 4)
	binary.BigEndian.PutUint32(bindPkt, stunMagicCookie) // identify as Sovexis punch

	for attempt := 0; attempt < 5; attempt++ {
		conn.WriteToUDP(bindPkt, peerUDPAddr)

		// Wait for response
		resp := make([]byte, 32)
		conn.SetReadDeadline(time.Now().Add(stunTimeout))
		n, addr, err := conn.ReadFromUDP(resp)
		if err == nil && n >= 4 {
			cookie := binary.BigEndian.Uint32(resp[:4])
			if cookie == stunMagicCookie {
				log.Printf("[NAT] hole punched: peer=%s local=%d attempt=%d", addr.String(), localPort, attempt+1)
				return conn, nil
			}
		}
		time.Sleep(200 * time.Millisecond)
	}

	conn.Close()
	return nil, fmt.Errorf("hole punch failed after 5 attempts to %s", peerAddr)
}

// GetPublicAddrs returns the discovered public addresses.
func (nt *NATTraversalManager) GetPublicAddrs() []NATResult {
	nt.mu.RLock()
	defer nt.mu.RUnlock()
	out := make([]NATResult, len(nt.publicAddrs))
	copy(out, nt.publicAddrs)
	return out
}
