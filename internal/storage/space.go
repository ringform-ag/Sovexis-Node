package storage

import "fmt"

// SpaceValidationResult service space validation outcome.
type SpaceValidationResult struct {
	Status       string  `json:"status"`       // OK / WARNING / CRITICAL / MELTDOWN
	Claimed      int64   `json:"claimed"`      // claimed space bytes
	Actual       int64   `json:"actual"`       // actual available space bytes
	Utilization  float64 `json:"utilization"`  // utilization ratio
	Message      string  `json:"message"`
}

const (
	SpaceOK       = "OK"
	SpaceWarning  = "WARNING"
	SpaceCritical = "CRITICAL"
	SpaceMeltdown = "MELTDOWN"
)

// CheckAvailableSpace returns the actual available disk space in bytes.
func (p *PebbleProvider) CheckAvailableSpace() (int64, error) {
	// Use the data directory for space check
	// Simplified: check the dataDir volume
	return checkDiskSpace(p.dataDir)
}

// ValidateSpaceClaim validates claimed service space against actual.
func (p *PebbleProvider) ValidateSpaceClaim(claimedSize int64) SpaceValidationResult {
	actual, err := p.CheckAvailableSpace()
	result := SpaceValidationResult{
		Claimed: claimedSize,
		Status:  SpaceOK,
	}

	if err != nil {
		result.Status = SpaceCritical
		result.Message = fmt.Sprintf("无法检查可用空间: %v", err)
		return result
	}

	result.Actual = actual
	if claimedSize > 0 {
		result.Utilization = float64(claimedSize-actual) / float64(claimedSize) * 100
	}

	if actual < claimedSize/2 {
		result.Status = SpaceMeltdown
		result.Message = "实际空间不足声明空间的 50% — 所有合约应暂停等待迁移"
	} else if actual < claimedSize*8/10 {
		result.Status = SpaceCritical
		result.Message = "实际空间不足声明空间的 80% — 暂停所有活跃合约"
	} else if actual < claimedSize {
		result.Status = SpaceWarning
		result.Message = "实际空间低于声明空间 — 限制接受新合约"
	} else {
		result.Message = "空间充足"
	}

	return result
}

// checkDiskSpace is OS-specific (see space_windows.go / space_unix.go).
// Returns available bytes on the volume containing path.
