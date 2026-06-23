package p2p

import (
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"log"
	"sync"
	"time"
)

// ── DHT 服务发现 (SYNC-004 Phase 1) ──

const dhtServicePrefix = "/sovexis/svc/"

// ServiceEntry represents a published service provider record in the DHT.
type ServiceEntry struct {
	ProviderDID    string            `json:"provider_did"`
	ServiceType    string            `json:"service_type"`   // storage / relay / compute
	Region         string            `json:"region"`         // apac / europe / global
	CredentialHash string            `json:"credential_hash"` // C-09 凭证 SHA256
	PriceRange     string            `json:"price_range"`     // "议价" / "0.01-0.05 AGT/GB"
	SLAUptime      float64           `json:"sla_uptime"`      // 0.999
	SLAResponseMs  int               `json:"sla_response_ms"`
	Capacity       float64           `json:"capacity"`        // TB / Mbps / TFLOPS
	Signature      []byte            `json:"signature"`       // 服务商 Ed25519 签名
	ExpiresAt      int64             `json:"expires_at"`      // unix epoch
	LastHeartbeat  int64             `json:"last_heartbeat"`  // Phase 2: 心跳时间戳
}

const (
	heartbeatInterval = 10 * time.Minute
	heartbeatStale    = 30 * time.Minute // 降权
	heartbeatZombie   = 2 * time.Hour   // 标记僵尸
)

// DHTServiceRegistry handles service provider discovery via local key-value store.
type DHTServiceRegistry struct {
	mu      sync.RWMutex
	entries map[string][]ServiceEntry // key = /sovexis/svc/{type}/{region}
}

// NewDHTServiceRegistry creates a service registry.
func NewDHTServiceRegistry() *DHTServiceRegistry {
	return &DHTServiceRegistry{
		entries: make(map[string][]ServiceEntry),
	}
}

func makeDHTKey(serviceType, region string) string {
	return fmt.Sprintf("%s%s/%s", dhtServicePrefix, serviceType, region)
}

// PublishService registers a service entry under the DHT key.
func (d *DHTServiceRegistry) PublishService(serviceType, region string, entry ServiceEntry) error {
	d.mu.Lock()
	defer d.mu.Unlock()

	key := makeDHTKey(serviceType, region)
	existing := d.entries[key]

	// Replace if same provider already published
	found := false
	for i, e := range existing {
		if e.ProviderDID == entry.ProviderDID {
			existing[i] = entry
			found = true
			break
		}
	}
	if !found {
		existing = append(existing, entry)
	}
	d.entries[key] = existing

	log.Printf("[DHT] 发布服务: provider=%s type=%s region=%s capacity=%.1f",
		entry.ProviderDID, serviceType, region, entry.Capacity)
	return nil
}

// FindServices looks up service providers for a given type and region.
func (d *DHTServiceRegistry) FindServices(serviceType, region string) []ServiceEntry {
	d.mu.RLock()
	defer d.mu.RUnlock()

	key := makeDHTKey(serviceType, region)
	return d.entries[key]
}

// RemoveService removes a provider's entry from a service type/region.
func (d *DHTServiceRegistry) RemoveService(providerDID, serviceType, region string) {
	d.mu.Lock()
	defer d.mu.Unlock()

	key := makeDHTKey(serviceType, region)
	existing := d.entries[key]
	filtered := make([]ServiceEntry, 0, len(existing))
	for _, e := range existing {
		if e.ProviderDID != providerDID {
			filtered = append(filtered, e)
		}
	}
	if len(filtered) == 0 {
		delete(d.entries, key)
	} else {
		d.entries[key] = filtered
	}

	log.Printf("[DHT] 移除服务: provider=%s type=%s region=%s", providerDID, serviceType, region)
}

// RemoveAll removes all entries for a provider (used during downgrade).
func (d *DHTServiceRegistry) RemoveAll(providerDID string) {
	d.mu.Lock()
	defer d.mu.Unlock()

	for key, entries := range d.entries {
		filtered := make([]ServiceEntry, 0, len(entries))
		for _, e := range entries {
			if e.ProviderDID != providerDID {
				filtered = append(filtered, e)
			}
		}
		if len(filtered) == 0 {
			delete(d.entries, key)
		} else {
			d.entries[key] = filtered
		}
	}
	log.Printf("[DHT] 批量移除服务: provider=%s", providerDID)
}

// GetAllEntries returns the full registry (for debug/UI).
func (d *DHTServiceRegistry) GetAllEntries() map[string][]ServiceEntry {
	d.mu.RLock()
	defer d.mu.RUnlock()
	out := make(map[string][]ServiceEntry, len(d.entries))
	for k, v := range d.entries {
		out[k] = v
	}
	return out
}

// ExportJSON returns the full registry as JSON.
func (d *DHTServiceRegistry) ExportJSON() ([]byte, error) {
	d.mu.RLock()
	defer d.mu.RUnlock()
	return json.Marshal(d.entries)
}

// ── Phase 2: Heartbeat & Zombie Cleanup ──

// RefreshHeartbeat updates a provider's heartbeat across all their entries.
func (d *DHTServiceRegistry) RefreshHeartbeat(providerDID string) {
	d.mu.Lock()
	defer d.mu.Unlock()

	now := time.Now().Unix()
	for _, entries := range d.entries {
		for i := range entries {
			if entries[i].ProviderDID == providerDID {
				entries[i].LastHeartbeat = now
			}
		}
	}
}

// CleanZombies removes entries whose heartbeat has exceeded zombie threshold.
// Returns count of removed entries.
func (d *DHTServiceRegistry) CleanZombies() int {
	d.mu.Lock()
	defer d.mu.Unlock()

	now := time.Now().Unix()
	zombieThreshold := now - int64(heartbeatZombie.Seconds())
	removed := 0

	for key, entries := range d.entries {
		filtered := make([]ServiceEntry, 0, len(entries))
		for _, e := range entries {
			if e.LastHeartbeat > 0 && e.LastHeartbeat < zombieThreshold {
				log.Printf("[DHT] 清理僵尸条目: provider=%s type=%s", e.ProviderDID, e.ServiceType)
				removed++
				continue
			}
			filtered = append(filtered, e)
		}
		if len(filtered) == 0 {
			delete(d.entries, key)
		} else {
			d.entries[key] = filtered
		}
	}
	if removed > 0 {
		log.Printf("[DHT] 僵尸清理完成: %d entries removed", removed)
	}
	return removed
}

// FindServicesWithHealth returns services with health annotation (stale/zombie).
func (d *DHTServiceRegistry) FindServicesWithHealth(serviceType, region string) []ServiceEntry {
	d.mu.RLock()
	defer d.mu.RUnlock()

	key := makeDHTKey(serviceType, region)
	entries := d.entries[key]
	now := time.Now().Unix()
	staleThreshold := now - int64(heartbeatStale.Seconds())
	zombieThreshold := now - int64(heartbeatZombie.Seconds())

	result := make([]ServiceEntry, 0, len(entries))
	for _, e := range entries {
		if e.LastHeartbeat > 0 && e.LastHeartbeat < zombieThreshold {
			continue // skip zombies
		}
		if e.LastHeartbeat > 0 && e.LastHeartbeat < staleThreshold {
			// Stale but not zombie → include with degraded weight
		}
		result = append(result, e)
	}
	return result
}

// StartHeartbeatLoop runs periodic heartbeat refresh and zombie cleanup.
func (d *DHTServiceRegistry) StartHeartbeatLoop(providerDID string, stopCh <-chan struct{}) {
	go func() {
		ticker := time.NewTicker(heartbeatInterval)
		cleanupTicker := time.NewTicker(1 * time.Hour)
		defer ticker.Stop()
		defer cleanupTicker.Stop()

		for {
			select {
			case <-stopCh:
				return
			case <-ticker.C:
				d.RefreshHeartbeat(providerDID)
			case <-cleanupTicker.C:
				d.CleanZombies()
			}
		}
	}()
}

// ComputeDHTEntryHash returns SHA256 of a serialized entry for integrity checks.
func ComputeDHTEntryHash(entry *ServiceEntry) string {
	data, _ := json.Marshal(entry)
	h := sha256.Sum256(data)
	return fmt.Sprintf("%x", h)
}
