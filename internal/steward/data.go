// Package steward manages AI steward migration, recovery, and verification.
package steward

import "time"

// ── Data Types ──

// StewardPersona holds the complete steward AI personality.
type StewardPersona struct {
	Instructions       []byte `json:"instructions"`       // 叮嘱文本 < 10KB
	LoRAWeights        []byte `json:"loraWeights"`        // LoRA 权重 ~100MB
	ConversationDigest []byte `json:"conversationDigest"` // 对话历史摘要 < 1MB
	SceneRules         []byte `json:"sceneRules"`         // 场景判断规则 < 100KB
	BehaviorDigest     []byte `json:"behaviorDigest"`     // 行为日志摘要 < 1MB
	Checksum           []byte `json:"checksum"`           // SHA-256 of all fields
}

// MigrationStatus tracks the lifecycle of a migration operation.
type MigrationStatus string

const (
	MigrationIdle       MigrationStatus = "idle"
	MigrationPreparing  MigrationStatus = "preparing"
	MigrationEncrypting MigrationStatus = "encrypting"
	MigrationSending    MigrationStatus = "sending"
	MigrationVerifying  MigrationStatus = "verifying"
	MigrationCompleted  MigrationStatus = "completed"
	MigrationRollingBack MigrationStatus = "rolling_back"
	MigrationFailed     MigrationStatus = "failed"
)

// MigrationRecord persisted migration log.
type MigrationRecord struct {
	RecordID       string    `json:"recordID"`
	Direction      string    `json:"direction"`       // "outbound" | "inbound"
	TargetNodeDid  string    `json:"targetNodeDid"`   // remote node DID
	TargetAddress  string    `json:"targetAddress"`   // remote node address
	TotalSize      int64    `json:"totalSize"`        // total data size in bytes
	Status         MigrationStatus `json:"status"`
	StartedAt      time.Time `json:"startedAt"`
	CompletedAt    *time.Time `json:"completedAt,omitempty"`
	ErrorReason    string    `json:"errorReason,omitempty"`
}

// RecoverySource identifies how the steward was recovered.
type RecoverySource string

const (
	RecoverySecretFile RecoverySource = "secret_file"
	RecoveryP2PNetwork RecoverySource = "p2p_network"
	RecoveryFreshStart RecoverySource = "fresh_start"
)

// RecoveryRecord persisted recovery log.
type RecoveryRecord struct {
	RecordID      string         `json:"recordID"`
	Source        RecoverySource `json:"source"`
	DataSize      int64          `json:"dataSize"`
	VerificationUntil *time.Time  `json:"verificationUntil,omitempty"`
	Status        string         `json:"status"` // "success" | "failed"
	ErrorReason   string         `json:"errorReason,omitempty"`
	StartedAt     time.Time      `json:"startedAt"`
	CompletedAt   *time.Time     `json:"completedAt,omitempty"`
}

// VerificationState tracks the post-recovery verification period.
type VerificationState struct {
	Active       bool       `json:"active"`
	Until        time.Time  `json:"until"`
	StartedAt    time.Time  `json:"startedAt"`
	Extended     bool       `json:"extended"`
	Extensions   int        `json:"extensions"` // number of times extended
}
