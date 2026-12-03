package model

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"net/url"
	"strconv"
	"strings"
	"time"
)

// ProbeKind 探测样本来源标记，用于离线率采样口径区分。
const (
	ProbeKindHealth = "health" // 常规健康巡检轮（离线率样本）
	ProbeKindSplit  = "split"  // 分流探测轮（不计入离线率）
	ProbeKindManual = "manual" // 手动触发（不计入离线率）
	ProbeKindChain  = "chain"  // 链式端到端探测
)

// ParseNodeEndpoint 从代理链接提取规范化 (host, port, scheme)。
func ParseNodeEndpoint(rawURL string) (host string, port int, scheme string) {
	u, err := url.Parse(strings.TrimSpace(rawURL))
	if err != nil {
		return "", 0, ""
	}
	host = strings.ToLower(strings.TrimSpace(u.Hostname()))
	if p, err := strconv.Atoi(u.Port()); err == nil && p > 0 {
		port = p
	}
	scheme = strings.ToLower(strings.TrimSpace(u.Scheme))
	switch scheme {
	case "socks":
		scheme = "socks5"
	case "hy2":
		scheme = "hysteria2"
	}
	return host, port, scheme
}

// NodeEndpointKey 生成基于 (host, port, scheme) 的网络端点复合键。
func NodeEndpointKey(rawURL string) string {
	host, port, scheme := ParseNodeEndpoint(rawURL)
	if host != "" {
		return fmt.Sprintf("%s:%d:%s", host, port, scheme)
	}
	return strings.TrimSpace(rawURL)
}

// StableNodeID 返回节点的稳定身份键。
// 优先级：显式 NodeID -> (VPSID + 私网端口/主机/协议) -> 节点名（单实例向后兼容） -> (host, port, scheme) -> URL 哈希。
func StableNodeID(r *NodeProbeResult) string {
	if r == nil {
		return ""
	}
	if strings.TrimSpace(r.NodeID) != "" {
		return strings.TrimSpace(r.NodeID)
	}
	host, port, scheme := ParseNodeEndpoint(r.OriginalURL)
	if vpsID := strings.TrimSpace(r.VPSID); vpsID != "" {
		if r.PrivatePort > 0 && scheme != "" {
			return fmt.Sprintf("vps:%s:p%d:%s", vpsID, r.PrivatePort, scheme)
		}
		if host != "" && scheme != "" {
			return fmt.Sprintf("vps:%s:%s:%s", vpsID, host, scheme)
		}
		if scheme != "" {
			return fmt.Sprintf("vps:%s:%s", vpsID, scheme)
		}
		return "vps:" + vpsID
	}
	if strings.TrimSpace(r.Name) != "" {
		return strings.TrimSpace(r.Name)
	}
	if host != "" && port > 0 && scheme != "" {
		return fmt.Sprintf("%s:%d:%s", host, port, scheme)
	}
	if r.OriginalURL != "" {
		sum := sha256.Sum256([]byte(r.OriginalURL))
		return "url-" + hex.EncodeToString(sum[:8])
	}
	return r.ID
}

// EnsureNodeID 补齐稳定节点键，返回该键。
func (r *NodeProbeResult) EnsureNodeID() string {
	if r == nil {
		return ""
	}
	if strings.TrimSpace(r.NodeID) == "" {
		r.NodeID = StableNodeID(r)
	}
	return r.NodeID
}

// ChainSegmentResult 链式探测的单段结果。段延迟优先取该段直连实测值，
// LatencySource 标明来源，禁止把合成值冒充实测值。
type ChainSegmentResult struct {
	Name          string    `json:"name"`
	Role          string    `json:"role"` // transit | landing
	Online        bool      `json:"online"`
	LatencyMs     int       `json:"latency_ms"`
	LatencySource string    `json:"latency_source"` // measured | inherited | composite
	ChinaExit     bool      `json:"china_exit"`
	FaultType     FaultType `json:"fault_type,omitempty"`
	TestedAt      time.Time `json:"tested_at"`
}

// GroupRuleState 离线率发布资格状态机状态。
type GroupRuleState string

const (
	RuleStateNormal           GroupRuleState = "normal"
	RuleStateWatch            GroupRuleState = "watch"
	RuleStateRemoved          GroupRuleState = "removed"
	RuleStateRecovering       GroupRuleState = "recovering"
	RuleStateInsufficientData GroupRuleState = "insufficient_data"
	RuleStateNotApplicable    GroupRuleState = "not_applicable"
)

// GroupChangeReason 分组变更触发原因枚举。
const (
	ChangeReasonRateRemove       = "rate_remove"
	ChangeReasonRateRestore      = "rate_restore"
	ChangeReasonRateWatch        = "rate_watch"
	ChangeReasonInsufficientData = "insufficient_data"
	ChangeReasonChinaChange      = "china_change"
	ChangeReasonOnlineState      = "online_state"
	ChangeReasonManual           = "manual"
	ChangeReasonChainRebuild     = "chain_rebuild"
	ChangeReasonHeal             = "heal"
)

// GroupChangeLogEntry 分组变更结构化流水（group_change_log 表一行）。
type GroupChangeLogEntry struct {
	ID            int64                `json:"id"`
	ChangedAt     time.Time            `json:"changed_at"`
	NodeID        string               `json:"node_id"`
	Name          string               `json:"name"`
	IsSelf        bool                 `json:"is_self"`
	NodeKind      string               `json:"node_kind,omitempty"` // transit | residential | chain
	FromState     string               `json:"from_state,omitempty"`
	ToState       string               `json:"to_state,omitempty"`
	FromGroup     string               `json:"from_group,omitempty"`
	ToGroup       string               `json:"to_group,omitempty"`
	Reason        string               `json:"reason"`
	Evidence      map[string]any       `json:"evidence,omitempty"`
	Actor         string               `json:"actor,omitempty"` // scheduler | api | user
	ChainID       string               `json:"chain_id,omitempty"`
	ChainSegments []ChainSegmentResult `json:"chain_segments,omitempty"`
	RunID         string               `json:"run_id,omitempty"`
}

// NodeEvent 节点事件（离线/恢复/出口 IP 变化/送中变化）。
type NodeEvent struct {
	ID        int64          `json:"id"`
	NodeID    string         `json:"node_id"`
	Name      string         `json:"name"`
	EventType string         `json:"event_type"` // offline_start | offline_end | exit_ip_change | china_exit_change
	StartedAt time.Time      `json:"started_at"`
	EndedAt   *time.Time     `json:"ended_at,omitempty"`
	FaultType string         `json:"fault_type,omitempty"`
	Detail    map[string]any `json:"detail,omitempty"`
	CreatedAt time.Time      `json:"created_at"`
}

// OfflineRateSnapshot 单节点离线率计算快照（时间槽口径）。
type OfflineRateSnapshot struct {
	NodeID            string         `json:"node_id"`
	Name              string         `json:"name"`
	IsSelf            bool           `json:"is_self"`
	NodeType          string         `json:"node_type,omitempty"`
	WindowStart       time.Time      `json:"window_start"`
	WindowEnd         time.Time      `json:"window_end"`
	SlotsTotal        int            `json:"slots_total"`      // 窗口应有槽数
	SlotsValid        int            `json:"slots_valid"`      // 有数据槽数（不含引擎错误槽）
	SlotsOffline      int            `json:"slots_offline"`    // 离线槽数
	SlotsEngineErr    int            `json:"slots_engine_err"` // 引擎错误槽数（不计入率）
	OfflineRate       float64        `json:"offline_rate"`     // 0~1，数据不足时为 0 且 Sufficient=false
	Sufficient        bool           `json:"sufficient"`
	LastOnline        bool           `json:"last_online"`
	LastLatencyMs     int            `json:"last_latency_ms"`
	LastTestedAt      time.Time      `json:"last_tested_at"`
	ConsecutiveOnline int            `json:"consecutive_online"` // 末尾连续在线槽数
	State             GroupRuleState `json:"state"`
}

// OfflineRateRuleParams 下发给前端的离线率规则参数（前端不硬编码判定）。
type OfflineRateRuleParams struct {
	WindowMin                int     `json:"window_min"`
	SlotMin                  int     `json:"slot_min"`
	RemoveThreshold          float64 `json:"remove_threshold"`
	RestoreThreshold         float64 `json:"restore_threshold"`
	WatchThreshold           float64 `json:"watch_threshold"`
	MinSlots                 int     `json:"min_slots"`
	MinCoverage              float64 `json:"min_coverage"`
	RestoreConsecutiveOnline int     `json:"restore_consecutive_online"`
	RestoreObserveRounds     int     `json:"restore_observe_rounds"`
	MinRemovedSlots          int     `json:"min_removed_slots"`
	EngineFreezeRatio        float64 `json:"engine_freeze_ratio"`
}
