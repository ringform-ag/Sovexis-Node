// Package monitor provides system performance collection for service provider nodes.
package monitor

import (
	"fmt"
	"log"
	"os"
	"path/filepath"
	"runtime"
	"sync"
	"time"
)

// PerfSample holds a single performance metrics snapshot.
type PerfSample struct {
	Timestamp   int64   `json:"timestamp"`
	CPUPercent  float64 `json:"cpu_percent"`
	MemUsedMB   uint64  `json:"mem_used_mb"`
	MemTotalMB  uint64  `json:"mem_total_mb"`
	DiskReadMB  uint64  `json:"disk_read_mb"`
	DiskWriteMB uint64  `json:"disk_write_mb"`
	Goroutines  int     `json:"goroutines"`
}

// PerfCollector collects system performance metrics at a fixed interval.
// Data is logged locally only and never broadcast.
type PerfCollector struct {
	mu        sync.Mutex
	samples   []PerfSample
	dataDir   string
	interval  time.Duration
	logFile   *os.File
	stopCh    chan struct{}
	running   bool
}

// NewPerfCollector creates a performance collector.
func NewPerfCollector(dataDir string) (*PerfCollector, error) {
	dir := filepath.Join(dataDir, "monitor")
	if err := os.MkdirAll(dir, 0700); err != nil {
		return nil, err
	}
	return &PerfCollector{
		dataDir:  dir,
		interval: 60 * time.Second,
		stopCh:   make(chan struct{}),
	}, nil
}

// Start begins periodic collection.
func (pc *PerfCollector) Start() {
	pc.mu.Lock()
	if pc.running {
		pc.mu.Unlock()
		return
	}
	pc.running = true
	pc.mu.Unlock()

	// Open daily log file
	logFile := filepath.Join(pc.dataDir, time.Now().Format("2006-01-02")+".log")
	f, err := os.OpenFile(logFile, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0600)
	if err != nil {
		log.Printf("[Perf] cannot open log file: %v", err)
		return
	}
	pc.logFile = f

	go pc.loop()
	log.Printf("[Perf] collector started (interval=%v)", pc.interval)
}

func (pc *PerfCollector) loop() {
	ticker := time.NewTicker(pc.interval)
	defer ticker.Stop()

	for {
		select {
		case <-pc.stopCh:
			return
		case <-ticker.C:
			pc.sample()
		}
	}
}

func (pc *PerfCollector) sample() {
	var m runtime.MemStats
	runtime.ReadMemStats(&m)

	s := PerfSample{
		Timestamp:   time.Now().Unix(),
		MemUsedMB:   m.Alloc / 1024 / 1024,
		MemTotalMB:  m.Sys / 1024 / 1024,
		Goroutines:  runtime.NumGoroutine(),
	}

	pc.mu.Lock()
	pc.samples = append(pc.samples, s)
	// keep last 720 samples (12 hours at 60s)
	if len(pc.samples) > 720 {
		pc.samples = pc.samples[len(pc.samples)-720:]
	}

	if pc.logFile != nil {
		line := fmt.Sprintf("%d\t%.2f\t%d\t%d\t%d\n",
			s.Timestamp, s.CPUPercent, s.MemUsedMB, s.DiskReadMB, s.Goroutines)
		pc.logFile.WriteString(line)
	}
	pc.mu.Unlock()
}

// Stop stops the collector.
func (pc *PerfCollector) Stop() {
	pc.mu.Lock()
	defer pc.mu.Unlock()
	if !pc.running {
		return
	}
	pc.running = false
	close(pc.stopCh)
	if pc.logFile != nil {
		pc.logFile.Close()
		pc.logFile = nil
	}
	log.Println("[Perf] collector stopped")
}

// GetRecentSamples returns the last N samples.
func (pc *PerfCollector) GetRecentSamples(n int) []PerfSample {
	pc.mu.Lock()
	defer pc.mu.Unlock()
	if n <= 0 || n > len(pc.samples) {
		n = len(pc.samples)
	}
	out := make([]PerfSample, n)
	copy(out, pc.samples[len(pc.samples)-n:])
	return out
}
