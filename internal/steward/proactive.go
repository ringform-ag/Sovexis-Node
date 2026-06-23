package steward

import "time"

// ── ST-12: Proactive Speaking Triggers ──

// ProactiveTrigger defines a condition that triggers steward active speaking.
type ProactiveTrigger struct {
	Type        string `json:"type"`        // new_contract / contract_expiry / credit_change / malicious_broadcast / daily_summary / inactivity
	Enabled     bool   `json:"enabled"`     // user toggle
	CooldownSec int64  `json:"cooldownSec"` // minimum seconds between triggers of this type
	LastFired   int64  `json:"lastFired"`   // unix timestamp of last trigger
	MessageTmpl string `json:"messageTmpl"` // template message, {vars} get substituted
}

// DefaultTriggers returns the built-in proactive triggers all enabled.
func DefaultTriggers() []ProactiveTrigger {
	return []ProactiveTrigger{
		{Type: "new_contract", Enabled: true, CooldownSec: 3600,
			MessageTmpl: "有一笔新的存储合约 #{contractID}，需要我帮你评估吗？"},
		{Type: "contract_expiry", Enabled: true, CooldownSec: 1800,
			MessageTmpl: "合约 #{contractID} 将在 {remaining} 后到期。"},
		{Type: "credit_change", Enabled: true, CooldownSec: 3600,
			MessageTmpl: "{nodeDID} 的信用评分从 LV {oldLevel} 变更为 LV {newLevel}。"},
		{Type: "malicious_broadcast", Enabled: true, CooldownSec: 600,
			MessageTmpl: "收到一个恶意节点广播：{nodeDID}，证据已验证通过。"},
		{Type: "daily_summary", Enabled: true, CooldownSec: 86400,
			MessageTmpl: "下午好。今天有 {txCount} 笔新交易确认，节点信用评分保持在 LV {creditLevel}。"},
		{Type: "inactivity", Enabled: true, CooldownSec: 604800,
			MessageTmpl: "你已经有 {days} 天没有来了。这周网络中有 {newNodes} 个新节点加入。"},
	}
}

// CanFire checks if this trigger is allowed to fire (enabled + cooldown elapsed).
func (t *ProactiveTrigger) CanFire() bool {
	if !t.Enabled { return false }
	return time.Now().Unix()-t.LastFired >= t.CooldownSec
}

// MarkFired records this trigger as having fired now.
func (t *ProactiveTrigger) MarkFired() {
	t.LastFired = time.Now().Unix()
}
