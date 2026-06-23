// Package domain 定义统一消息协议与核心领域模型
package domain

// MessageType 消息类型枚举
type MessageType string

const (
	TypeRequest  MessageType = "request"  // 请求消息
	TypeResponse MessageType = "response" // 响应消息
	TypePush     MessageType = "push"     // 推送消息
	TypePeer     MessageType = "peer"     // 点对点消息
	TypeSteward  MessageType = "steward"  // Android管家消息
)

// UnifiedMessage 统一消息协议
// 所有 Node 端与外部通信均使用此结构
type UnifiedMessage struct {
	Version   int                    `json:"version"`
	Type      MessageType            `json:"type"`
	Action    string                 `json:"action"`
	RequestID string                 `json:"requestId,omitempty"`
	Timestamp int64                  `json:"timestamp"`
	Payload   map[string]interface{} `json:"payload"`
}
