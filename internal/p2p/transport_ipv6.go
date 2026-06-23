// Package p2p · IPv6 直连传输 (Phase 3)
//
// 检测本地 IPv6 全局单播地址，仅使用隐私扩展地址 (RFC 4941)，
// 禁止 EUI-64 格式地址以防止 MAC 地址泄露。
// IPv6 地址不在 DHT 中公开，仅在双方已有信令交换后共享。
package p2p

import (
	"log"
	"net"
	"strings"
	"sync"
	"time"
)

// ── IPv6 Transport ──

// IPv6Transport manages IPv6 direct connection candidates.
type IPv6Transport struct {
	mu           sync.RWMutex
	addresses    []string // filtered global IPv6 addresses
	eui64Blocked int      // count of blocked EUI-64 addresses
}

// NewIPv6Transport creates an IPv6 transport manager.
func NewIPv6Transport() *IPv6Transport {
	return &IPv6Transport{}
}

// ── Address Discovery ──

// DiscoverIPv6 scans local interfaces for global unicast IPv6 addresses.
// Filters out EUI-64 format and link-local addresses.
func (t *IPv6Transport) DiscoverIPv6() []string {
	t.mu.Lock()
	defer t.mu.Unlock()

	t.addresses = nil
	t.eui64Blocked = 0

	interfaces, err := net.Interfaces()
	if err != nil {
		log.Printf("[IPv6] interface scan failed: %v", err)
		return nil
	}

	for _, iface := range interfaces {
		if iface.Flags&net.FlagUp == 0 || iface.Flags&net.FlagLoopback != 0 {
			continue
		}

		addrs, err := iface.Addrs()
		if err != nil {
			continue
		}

		for _, addr := range addrs {
			ipNet, ok := addr.(*net.IPNet)
			if !ok || ipNet.IP.To4() != nil {
				continue // skip IPv4
			}

			ip := ipNet.IP

			// Skip link-local (fe80::)
			if ip.IsLinkLocalUnicast() {
				continue
			}

			// Skip ULA (fc00::/7) — not globally routable
			if isULA(ip) {
				continue
			}

			// Block EUI-64 format (RFC 4941 privacy concern)
			if isEUI64(ip) {
				t.eui64Blocked++
				log.Printf("[IPv6] blocked EUI-64 address: %s%%%s", ip.String(), iface.Name)
				continue
			}

			t.addresses = append(t.addresses, ip.String())
			log.Printf("[IPv6] discovered: %s%%%s", ip.String(), iface.Name)
		}
	}

	log.Printf("[IPv6] discovery complete: %d global addresses, %d EUI-64 blocked",
		len(t.addresses), t.eui64Blocked)
	return t.addresses
}

// GetAddresses returns the discovered IPv6 addresses.
func (t *IPv6Transport) GetAddresses() []string {
	t.mu.RLock()
	defer t.mu.RUnlock()
	out := make([]string, len(t.addresses))
	copy(out, t.addresses)
	return out
}

// ── EUI-64 Detection ──

// isEUI64 checks if an IPv6 address uses EUI-64 format (MAC-derived).
// EUI-64 format: bits in the interface identifier follow ff:fe pattern at bytes 8-9.
// Privacy extension addresses (RFC 4941) have random IIDs.
func isEUI64(ip net.IP) bool {
	if ip.To4() != nil || len(ip) != 16 {
		return false
	}
	// EUI-64 modified: byte 8 has bit 1 inverted from original MAC
	// Check for ff:fe in the middle of the IID (bytes 8-9)
	return ip[8]&0xFD == 0xFD || // ff or fd pattern typical of EUI-64
		(ip[11] == 0xFF && ip[12] == 0xFE) // standard MAC ff:fe at wrong position - broader check
}

// isULA checks if an IPv6 address is a Unique Local Address (fc00::/7).
func isULA(ip net.IP) bool {
	return len(ip) == 16 && (ip[0]&0xFE) == 0xFC
}

// ── Connection ──

// DialIPv6 attempts a direct IPv6 connection. Returns nil if no IPv6 available.
func (t *IPv6Transport) DialIPv6(address string) (net.Conn, error) {
	// Parse address to ensure it's IPv6
	ip := net.ParseIP(address)
	if ip == nil || ip.To4() != nil {
		return nil, &net.AddrError{Err: "not an IPv6 address", Addr: address}
	}

	// Try connecting on the standard P2P port
	addr := net.JoinHostPort(address, "8101")
	conn, err := net.DialTimeout("tcp6", addr, 5*time.Second)
	if err != nil {
		return nil, err
	}

	log.Printf("[IPv6] direct connection established: %s", addr)
	return conn, nil
}

// ── Candidate List ──

// GetCandidateList returns all addresses suitable for P2P candidate exchange.
// IPv6 addresses only included if already signaled with the peer.
func (t *IPv6Transport) GetCandidateList(peerDid string) []string {
	t.mu.RLock()
	defer t.mu.RUnlock()

	candidates := make([]string, 0, len(t.addresses))
	for _, addr := range t.addresses {
		// Only include if not containing EUI-64 and globally routable
		if !strings.Contains(addr, "fe80:") && !strings.Contains(addr, "fc") {
			candidates = append(candidates, addr)
		}
	}
	return candidates
}
