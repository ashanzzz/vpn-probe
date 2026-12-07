package model

import (
	"strings"
	"time"
)

// Category 分类标签定义
type Category string

const (
	CategorySelfOnline      Category = "在线自有服务"
	CategorySelfOffline     Category = "离线自有服务"
	CategorySelfOnlineChina Category = "在线自有服务送中"
	CategorySelfOnlineClean Category = "在线自有服务不送中"
	CategoryExtOnlineClean  Category = "不送中"
	CategoryExtOnlineChina  Category = "送中"
	CategoryExtOffline      Category = "离线"
)

// FaultType 离线根因与被墙类型枚举
type FaultType string

const (
	FaultNone                     FaultType = "none"                       // 正常
	FaultPortBlocked              FaultType = "port_blocked"               // 端口被墙 (机器软件正常，国内阻断)
	FaultIPBlocked                FaultType = "ip_blocked"                 // IP被墙 (机器软件正常，整机阻断)
	FaultProtocolMismatch         FaultType = "protocol_mismatch"          // 协议认证失败 (端口通但UUID/Reality验证失败)
	FaultMachineDown              FaultType = "machine_offline"            // 真正离线 (全球不通: 机子关机/软件坏了/线路断)
	FaultResidentialTunnelOffline FaultType = "residential_tunnel_offline" // 家宽穿透隧道掉线/家庭设备离线 (Issue #26)
	FaultTransitRelayDown         FaultType = "transit_relay_down"         // 家宽中转宿主机宕机/网络中断 (Issue #26)
	FaultResidentialDirectBlocked FaultType = "residential_direct_blocked" // 家宽国内直连受阻(境外隧道正常，需中继) (Issue #26)
	FaultNetworkCongestion        FaultType = "network_congestion"         // 网络拥塞/链路抖动超时 (国内外TCP握手成功但应用层握手超时)
	FaultProbeEngineError         FaultType = "probe_engine_error"         // 本地探针引擎异常 (本地沙箱启动或端口连接失败)
)

// DiagnosticInfo 深度故障与被墙诊断信息
type DiagnosticInfo struct {
	FaultType         FaultType `json:"fault_type"`
	StatusText        string    `json:"status_text"` // "33338端口被墙" | "IP被墙" | "【离线】机子关机/软件崩溃/线路中断"
	TargetIP          string    `json:"target_ip"`
	TargetPort        int       `json:"target_port"`
	AbroadReachable   bool      `json:"abroad_reachable"`        // 海外探针是否畅通
	AbroadSource      string    `json:"abroad_source,omitempty"` // 探针来源 (如 "peer:JP-Tokyo-Softbank-SS2022" 或 "public:check-host.net")
	AbroadRTTMs       int       `json:"abroad_rtt_ms,omitempty"` // 海外探测耗时 (毫秒)
	DomesticReachable bool      `json:"domestic_reachable"`      // 国内是否连通
	DomesticPing      bool      `json:"domestic_ping"`           // 国内是否可 Ping 通
	ActionType        string    `json:"action_type"`             // AI_CHANGE_PORT | AI_RESTART_SERVICE | CHANGE_IP
	TroubleshootTip   string    `json:"troubleshoot_tip"`        // 排查与处置指引
}

// SplitTargetResult 单个分流目标的深度探测结果
type SplitTargetResult struct {
	Target      string `json:"target"`                 // "chatgpt", "claude", "gemini", "youtube", "baidu"
	Name        string `json:"name"`                   // "ChatGPT", "Claude", "Gemini", "YouTube", "百度直连"
	Status      string `json:"status"`                 // "ok" | "blocked" | "timeout" | "fail"
	LatencyMs   int    `json:"latency_ms"`             // 延迟 (ms)
	ExitIP      string `json:"exit_ip,omitempty"`      // 落地具体 IP
	ExitCity    string `json:"exit_city,omitempty"`    // 落地城市 (e.g. "San Jose", "Tokyo")
	ExitCountry string `json:"exit_country,omitempty"` // 落地国家代码 (e.g. "US", "JP")
	IPType      string `json:"ip_type,omitempty"`      // 落地 IP 属性: "家宽" | "机房"
	Detail      string `json:"detail,omitempty"`       // 详情或状态码文案
}

// SplitInfo 拓展分流探测结果（供人类/AI展示）
type SplitInfo struct {
	ChatGPT string                       `json:"chatgpt,omitempty"` // e.g. "ok (200)", "blocked (403)", "timeout"
	Claude  string                       `json:"claude,omitempty"`  // e.g. "ok (200)", "blocked (403)", "timeout"
	Gemini  string                       `json:"gemini,omitempty"`  // e.g. "ok (200)", "blocked (403)", "timeout"
	YouTube string                       `json:"youtube,omitempty"` // e.g. "ok (204)", "timeout"
	Baidu   string                       `json:"baidu,omitempty"`   // 国内连通性 / 直连参考
	Details map[string]SplitTargetResult `json:"details,omitempty"` // 各目标深度结果字典
}

// SpeedResult 真实测速结果 (VPS 30MB 互测或 30s 流媒体测试)
type SpeedResult struct {
	Method      string    `json:"method"` // "vps_30m" | "stream_30s"
	TestedAt    time.Time `json:"tested_at"`
	DurationSec float64   `json:"duration_sec"`        // 耗时(秒)
	TotalBytes  int64     `json:"total_bytes"`         // 传输字节数
	SpeedMBps   float64   `json:"speed_mb_s"`          // 传输速率 (MB/s)
	SpeedMbps   float64   `json:"speed_mbps"`          // 传输速率 (Mbps)
	PeakMbps    float64   `json:"peak_mbps,omitempty"` // 峰值速率 (Mbps)
	AvgMbps     float64   `json:"avg_mbps,omitempty"`  // 平均速率 (Mbps)
	TTFBMs      int       `json:"ttfb_ms,omitempty"`   // 首包/首字节延迟 (毫秒)
	Score       float64   `json:"score"`               // 综合加权评分 (0~100)
}

// NodeProbeResult 单个节点的探测结果
type NodeProbeResult struct {
	ID          string `json:"id"`
	NodeID      string `json:"node_id,omitempty"`      // 稳定节点身份键（见 StableNodeID）
	VPSID       string `json:"vps_id,omitempty"`       // 托管 VPS 实例 ID（区分同 IP 多 NAT 实例）
	PrivatePort int    `json:"private_port,omitempty"` // 宿主侧 NAT 私网端口（不随公网重发布漂移）
	ProbeKind   string `json:"probe_kind,omitempty"`   // health | split | manual | chain
	RunID       string `json:"run_id,omitempty"`       // 探测轮次标识（同轮共享）
	OriginalURL string `json:"original_url"`
	Protocol    string `json:"protocol"`            // vmess, vless, ss, trojan, singbox, socks5
	Name        string `json:"name"`                // 节点备注名
	NodeType    string `json:"node_type,omitempty"` // "transit" | "residential" | "cf_ws"
	IsSelf      bool   `json:"is_self"`             // 是否为自有服务
	Online      bool   `json:"online"`              // 是否在线
	LatencyMs   int    `json:"latency_ms"`          // 延迟 (毫秒)
	ChinaExit   bool   `json:"china_exit"`          // 是否送中
	// ChinaExitUncertain 为真表示本轮送中双路判定均失败、结论不确定。
	// 此时 ChinaExit 不可信，调度层应保持上一轮判定并隔离，不默认不送中。
	ChinaExitUncertain bool `json:"china_exit_uncertain,omitempty"`
	// FailedSegment 链式探测失败段定位: transit | nat | landing | exit（非链式为空）
	FailedSegment string `json:"failed_segment,omitempty"`
	// Segments 链式分段结果（段延迟为直连实测或继承值，来源见 LatencySource）
	Segments      []ChainSegmentResult `json:"segments,omitempty"`
	ExitIP        string               `json:"exit_ip"`                // 出口 IP
	ExitCountry   string               `json:"exit_country"`           // 出口国家 (CN, US, JP...)
	ExitCity      string               `json:"exit_city,omitempty"`    // 出口具体城市 (Tokyo, San Jose, Los Angeles...)
	ExitISP       string               `json:"exit_isp,omitempty"`     // 出口运营商 / 组织 (Cloudflare, SoftBank...)
	ExitIPType    string               `json:"exit_ip_type,omitempty"` // 出口 IP 属性: "家宽" | "机房"
	Category      Category             `json:"category"`               // 最终判定类别
	StatusText    string               `json:"status_text,omitempty"`  // 规范化展示文案 ("33338端口被墙" / "【离线】机子关机/软件崩溃/线路中断")
	ErrorMsg      string               `json:"error_msg,omitempty"`
	OfflineReason string               `json:"offline_reason,omitempty"` // "probe_engine_error" | "node_down"
	HealedURL     string               `json:"healed_url,omitempty"`     // 自愈生成的安全候选 URL (不直接覆盖 OriginalURL)
	Diagnostic    *DiagnosticInfo      `json:"diagnostic,omitempty"`
	Split         *SplitInfo           `json:"split,omitempty"`
	Speed         *SpeedResult         `json:"speed,omitempty"`
	TopologyTrace []*TopologyHopTrace  `json:"topology_trace,omitempty"`
	Score         float64              `json:"score,omitempty"` // 综合评分 (由测速+延迟+稳定性计算)
	TestedAt      time.Time            `json:"tested_at"`
}

// BatchProbeRequest 批量探测请求
type BatchProbeRequest struct {
	Links              []string `json:"links"`
	NodeNames          []string `json:"node_names,omitempty"`
	IsSelf             bool     `json:"is_self"`
	SyncSubStore       bool     `json:"sync_substore"`
	CheckDetailedSplit bool     `json:"check_detailed_split"`
	ForceRefresh       bool     `json:"force_refresh,omitempty"`
	TimeoutSeconds     int      `json:"timeout_seconds,omitempty"`
	Concurrency        int      `json:"concurrency,omitempty"`
}

// BatchProbeResponse 批量探测响应
type BatchProbeResponse struct {
	Total           int                `json:"total"`
	Online          int                `json:"online"`
	Offline         int                `json:"offline"`
	EngineErrors    int                `json:"engine_errors,omitempty"`
	ChinaExit       int                `json:"china_exit"`
	CleanExit       int                `json:"clean_exit"`
	Results         []*NodeProbeResult `json:"results"`
	GroupCounts     map[Category]int   `json:"group_counts"`
	SubStoreSynced  bool               `json:"substore_synced"`
	SubStoreMessage string             `json:"substore_message,omitempty"`
}

// HasRegionToken 判断节点名称中是否包含作为独立词元出现的区域代号 (避免 "NODE" 误判为 "DE", "BUSINESS" 误判为 "US"/"SG", "PROJEKT" 误判为 "KR", "INFRA" 误判为 "DE")
func HasRegionToken(upper, code string) bool {
	tokens := strings.FieldsFunc(upper, func(r rune) bool {
		return r == '-' || r == '_' || r == ' ' || r == '[' || r == ']' ||
			r == '(' || r == ')' || r == '/' || r == '|' || r == '➔' ||
			r == ':' || r == '.' || r == ','
	})
	for _, t := range tokens {
		if t == code || strings.HasPrefix(t, code+"-") || strings.HasPrefix(t, code+"_") || strings.TrimRight(t, "0123456789") == code {
			return true
		}
	}
	return false
}

// ResolveCountry 通用解析节点的所属国家/地区 ISO/区域代码 (如 US, JP, HK, SG, TW, KR, DE, UK...)
// 严禁绑定具体机房名或运营商名 (4837 仅为美区线路机举例，非硬编码标识)，严格依据真实探测出口或规范国别标签
func ResolveCountry(exitCountry, nodeName string) string {
	c := strings.ToUpper(strings.TrimSpace(exitCountry))
	if c != "" && len(c) == 2 {
		if c == "GB" {
			return "UK"
		}
		return c
	}

	// 若为链式中继 (如 "链式|线路机 ➔ 家宽机")，其出口国家优先以落地的目标家宽机为准
	targetSide := nodeName
	if idx := strings.LastIndex(nodeName, "➔"); idx != -1 {
		targetSide = nodeName[idx+len("➔"):]
	} else if idx := strings.LastIndex(nodeName, "%E2%9E%94"); idx != -1 {
		targetSide = nodeName[idx+len("%E2%9E%94"):]
	}

	reg := resolveRegionText(targetSide)
	if reg != "OTHER" {
		return reg
	}

	// 若落地端未包含明确区域标识 (例如 "未知家宽01")，回退尝试从前置中继或全标签解析
	if targetSide != nodeName {
		regFull := resolveRegionText(nodeName)
		if regFull != "OTHER" {
			return regFull
		}
	}

	return "OTHER"
}

func resolveRegionText(nodeName string) string {
	upper := strings.ToUpper(nodeName)

	// 针对紧凑型链式代理命名 [前置]-[落地区域]-[运营商] (如 SB-美宽-Pavlov, LAX-日宽-SoftBank, SB-台宽-HiNet)，
	// 必须优先以落地家宽区域标识为准，彻底防止前置机前缀 (如 LAX/美西) 误导国别解析
	if strings.Contains(upper, "美宽") {
		return "US"
	}
	if strings.Contains(upper, "日宽") {
		return "JP"
	}
	if strings.Contains(upper, "台宽") {
		return "TW"
	}
	if strings.Contains(upper, "韩宽") {
		return "KR"
	}
	if strings.Contains(upper, "新宽") {
		return "SG"
	}

	switch {
	case HasRegionToken(upper, "JP") || strings.Contains(upper, "东京") || strings.Contains(upper, "大阪") || strings.Contains(upper, "日本") || HasRegionToken(upper, "NRT") || HasRegionToken(upper, "HND"):
		return "JP"
	case HasRegionToken(upper, "US") || strings.Contains(upper, "美西") || strings.Contains(upper, "美东") || strings.Contains(upper, "洛杉矶") || strings.Contains(upper, "美国") || strings.Contains(upper, "4837") || HasRegionToken(upper, "LAX") || HasRegionToken(upper, "SJC") || strings.Contains(upper, "PAVLOV") || strings.Contains(upper, "FRONTIER") || strings.Contains(upper, "VERIZON") || HasRegionToken(upper, "USA") || strings.Contains(upper, "UNITED STATES"):
		return "US"
	case HasRegionToken(upper, "HK") || strings.Contains(upper, "香港") || HasRegionToken(upper, "HKG"):
		return "HK"
	case HasRegionToken(upper, "TW") || strings.Contains(upper, "台湾") || strings.Contains(upper, "台北") || strings.Contains(upper, "HINET") || HasRegionToken(upper, "TPE"):
		return "TW"
	case HasRegionToken(upper, "SG") || strings.Contains(upper, "新加坡") || strings.Contains(upper, "狮城") || strings.Contains(upper, "STARHUB") || HasRegionToken(upper, "SIN"):
		return "SG"
	case HasRegionToken(upper, "KR") || strings.Contains(upper, "韩国") || strings.Contains(upper, "首尔") || HasRegionToken(upper, "ICN") || HasRegionToken(upper, "KT"):
		return "KR"
	case HasRegionToken(upper, "PH") || strings.Contains(upper, "菲律宾") || strings.Contains(upper, "DITO") || HasRegionToken(upper, "MNL"):
		return "PH"
	case HasRegionToken(upper, "DE") || strings.Contains(upper, "德国") || strings.Contains(upper, "法兰克福") || HasRegionToken(upper, "FRA"):
		return "DE"
	case HasRegionToken(upper, "UK") || HasRegionToken(upper, "GB") || strings.Contains(upper, "英国") || strings.Contains(upper, "伦敦") || HasRegionToken(upper, "LHR"):
		return "UK"
	default:
		return "OTHER"
	}
}

// IsResidentialNode 通用住宅家宽节点判定函数，消除不同探测阶段的判定分裂与周期性身份震荡
func IsResidentialNode(name, rawURL, proto string) bool {
	nameLower := strings.ToLower(name)
	urlLower := strings.ToLower(rawURL)
	protoLower := strings.ToLower(proto)

	// 1. 协议特征
	if protoLower == "socks" || protoLower == "socks5" || strings.Contains(urlLower, "socks") {
		return true
	}

	// 2. 节点名关键字
	if strings.Contains(name, "家宽") ||
		strings.Contains(name, "动态") ||
		strings.Contains(name, "LZ-") ||
		strings.HasPrefix(name, "LZ-") ||
		strings.Contains(nameLower, "resi") ||
		strings.Contains(nameLower, "residential") ||
		strings.Contains(name, "美宽") ||
		strings.Contains(name, "日宽") ||
		strings.Contains(name, "台宽") ||
		strings.Contains(name, "韩宽") ||
		strings.Contains(name, "新宽") {
		return true
	}

	return false
}

// IPGeoRecord IP 归属地与网络组织信息持久化实体
type IPGeoRecord struct {
	IP          string    `json:"ip"`
	City        string    `json:"city"`
	Region      string    `json:"region"`
	Country     string    `json:"country"`
	CountryCode string    `json:"country_code"`
	ISP         string    `json:"isp"`
	Org         string    `json:"org"`
	IPType      string    `json:"ip_type"` // "家宽" | "机房"
	Source      string    `json:"source"`
	UpdatedAt   time.Time `json:"updated_at"`
}

// Clone 返回 DiagnosticInfo 的深拷贝。
func (d *DiagnosticInfo) Clone() *DiagnosticInfo {
	if d == nil {
		return nil
	}
	cp := *d
	return &cp
}

// Clone 返回 SplitInfo 的深拷贝。
func (s *SplitInfo) Clone() *SplitInfo {
	if s == nil {
		return nil
	}
	cp := *s
	if s.Details != nil {
		cp.Details = make(map[string]SplitTargetResult, len(s.Details))
		for k, v := range s.Details {
			cp.Details[k] = v
		}
	}
	return &cp
}

// Clone 返回 SpeedResult 的深拷贝。
func (s *SpeedResult) Clone() *SpeedResult {
	if s == nil {
		return nil
	}
	cp := *s
	return &cp
}

// Clone 返回 NodeProbeResult 的完整深拷贝，消除跨 goroutine 共享嵌套指针/切片的数据竞争。
func (r *NodeProbeResult) Clone() *NodeProbeResult {
	if r == nil {
		return nil
	}
	cp := *r
	if r.Segments != nil {
		cp.Segments = make([]ChainSegmentResult, len(r.Segments))
		copy(cp.Segments, r.Segments)
	}
	cp.Diagnostic = r.Diagnostic.Clone()
	cp.Split = r.Split.Clone()
	cp.Speed = r.Speed.Clone()
	if r.TopologyTrace != nil {
		cp.TopologyTrace = make([]*TopologyHopTrace, len(r.TopologyTrace))
		for i, hop := range r.TopologyTrace {
			if hop != nil {
				hc := *hop
				cp.TopologyTrace[i] = &hc
			}
		}
	}
	return &cp
}
