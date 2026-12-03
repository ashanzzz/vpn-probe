package api

import (
	"context"
	"sort"
	"strings"
	"time"

	"github.com/gofiber/fiber/v2"
	"vpn-probe/internal/model"
	"vpn-probe/internal/monitor"
	"vpn-probe/internal/store"
)

// 记录与日志只读接口：延迟序列、单节点探测记录、家宽独立记录、分组变更日志、离线率。
// 全部 GET，沿用 middleware 的 read 可见与 reveal 仅 admin 规则；响应中不含未脱敏 URL。

func isValidSampleTime(t time.Time) bool {
	return !t.IsZero() && t.Year() >= 1970
}

func firstNonEmpty(vals ...string) string {
	for _, v := range vals {
		if strings.TrimSpace(v) != "" {
			return v
		}
	}
	return ""
}

func parseWindow(raw string, def time.Duration) time.Duration {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "30m":
		return 30 * time.Minute
	case "1h":
		return time.Hour
	case "6h":
		return 6 * time.Hour
	case "24h", "1d":
		return 24 * time.Hour
	case "7d":
		return 7 * 24 * time.Hour
	case "30d":
		return 30 * 24 * time.Hour
	}
	if d, err := time.ParseDuration(raw); err == nil && d > 0 {
		return d
	}
	return def
}

func windowLabel(d time.Duration) string {
	switch {
	case d <= 30*time.Minute:
		return "30m"
	case d <= 6*time.Hour:
		return "6h"
	case d <= 24*time.Hour:
		return "24h"
	case d <= 7*24*time.Hour:
		return "7d"
	default:
		return "30d"
	}
}

// bucketForWindow 返回曲线聚合粒度：30m 原始点、24h 5 分钟桶、7d/30d 1 小时桶。
func bucketForWindow(d time.Duration) (time.Duration, string) {
	switch {
	case d <= 30*time.Minute:
		return 0, "raw"
	case d <= 24*time.Hour:
		return 5 * time.Minute, "5m"
	default:
		return time.Hour, "1h"
	}
}

type latencyPoint struct {
	T         time.Time `json:"t"`
	LatencyMs *int      `json:"latency_ms"`
	Online    bool      `json:"online"`
}

// buildLatencyPoints 将样本转为曲线点；离线点 latency 为 null（不画 0）。
func buildLatencyPoints(samples []*model.NodeProbeResult, bucket time.Duration) []latencyPoint {
	pts := make([]latencyPoint, 0, len(samples))
	if bucket <= 0 {
		for _, r := range samples {
			var lat *int
			if r.Online && r.LatencyMs > 0 {
				v := r.LatencyMs
				lat = &v
			}
			pts = append(pts, latencyPoint{T: r.TestedAt, LatencyMs: lat, Online: r.Online})
		}
		return pts
	}
	type agg struct {
		sum, nOnline, nTotal int
	}
	buckets := map[time.Time]*agg{}
	var keys []time.Time
	for _, r := range samples {
		k := r.TestedAt.Truncate(bucket)
		a, ok := buckets[k]
		if !ok {
			a = &agg{}
			buckets[k] = a
			keys = append(keys, k)
		}
		a.nTotal++
		if r.Online && r.LatencyMs > 0 {
			a.sum += r.LatencyMs
			a.nOnline++
		}
	}
	sort.Slice(keys, func(i, j int) bool { return keys[i].Before(keys[j]) })
	for _, k := range keys {
		a := buckets[k]
		var lat *int
		if a.nOnline > 0 {
			v := a.sum / a.nOnline
			lat = &v
		}
		pts = append(pts, latencyPoint{T: k, LatencyMs: lat, Online: a.nOnline > 0})
	}
	return pts
}

// latencyStats 计算延迟统计：avg/p50/p95/max（仅在线样本）与在线率（在线样本/总样本）。
func latencyStats(samples []*model.NodeProbeResult) (avg, p50, p95, maxMs, onlineRate float64, onlineCount, offlineCount int) {
	var lats []int
	for _, r := range samples {
		if r.Online {
			onlineCount++
			if r.LatencyMs > 0 {
				lats = append(lats, r.LatencyMs)
			}
		} else {
			offlineCount++
		}
	}
	if total := onlineCount + offlineCount; total > 0 {
		onlineRate = float64(onlineCount) / float64(total)
	}
	if len(lats) == 0 {
		return 0, 0, 0, 0, onlineRate, onlineCount, offlineCount
	}
	sort.Ints(lats)
	sum := 0
	for _, v := range lats {
		sum += v
	}
	avg = float64(sum) / float64(len(lats))
	p50 = float64(lats[len(lats)/2])
	idx := int(float64(len(lats)) * 0.95)
	if idx >= len(lats) {
		idx = len(lats) - 1
	}
	p95 = float64(lats[idx])
	maxMs = float64(lats[len(lats)-1])
	return avg, p50, p95, maxMs, onlineRate, onlineCount, offlineCount
}

func latencyStatsMap(samples []*model.NodeProbeResult) fiber.Map {
	avg, p50, p95, maxMs, onlineRate, on, off := latencyStats(samples)
	return fiber.Map{
		"avg_ms": avg, "p50_ms": p50, "p95_ms": p95, "max_ms": maxMs,
		"online_rate":  onlineRate,
		"sample_count": len(samples), "online_count": on, "offline_count": off,
	}
}

// nodeIdentity 延迟序列的节点身份信息（scope 过滤与 series 身份字段共用）。
type nodeIdentity struct {
	id          string
	name        string
	isSelf      bool
	nodeType    string
	lastChecked time.Time
	isChain     bool
}

// scopeMatches 判断节点是否命中前端 LatencyScope 枚举（self/external/all/residential/transit/chain）。
func scopeMatches(scope string, isSelf bool, nodeType string) bool {
	switch strings.ToLower(strings.TrimSpace(scope)) {
	case "", "all":
		return true
	case "self":
		return isSelf
	case "external":
		return !isSelf
	case "residential":
		return nodeType == "residential"
	case "transit":
		return nodeType == "transit"
	case "chain":
		return nodeType == "chain"
	default:
		return true
	}
}

// nodeIdentities 汇总调度器监控池 + 链结果的节点身份（按稳定 ID 去重）。
func (s *APIServer) nodeIdentities() map[string]nodeIdentity {
	out := map[string]nodeIdentity{}
	if s.scheduler == nil {
		return out
	}
	for _, st := range s.scheduler.GetStatus() {
		if st == nil {
			continue
		}
		id := st.Config.Name
		nt := ""
		if st.LastResult != nil {
			id = model.StableNodeID(st.LastResult)
			nt = st.LastResult.NodeType
		}
		out[id] = nodeIdentity{id: id, name: st.Config.Name, isSelf: st.Config.IsSelf, nodeType: nt, lastChecked: st.LastChecked}
	}
	for _, r := range s.scheduler.GetChainResultMap() {
		if r == nil {
			continue
		}
		id := model.StableNodeID(r)
		if _, ok := out[id]; ok {
			continue
		}
		out[id] = nodeIdentity{id: id, name: r.Name, isSelf: true, nodeType: "chain", lastChecked: r.TestedAt, isChain: true}
	}
	return out
}

// handleLatencySeries GET /api/monitor/latency-series?node_ids=a,b&window=24h&scope=self
// scope 仅作用于默认节点池（未显式传 node_ids 时）；显式 node_ids 优先，不再过滤。
func (s *APIServer) handleLatencySeries(c *fiber.Ctx) error {
	if s.store == nil {
		return c.Status(fiber.StatusServiceUnavailable).JSON(fiber.Map{"error": "store not initialized"})
	}
	window := parseWindow(c.Query("window", "24h"), 24*time.Hour)
	bucket, bucketLabel := bucketForWindow(window)
	now := time.Now()
	from := now.Add(-window)
	scope := c.Query("scope")
	identities := s.nodeIdentities()

	var nodeIDs []string
	explicit := false
	if raw := strings.TrimSpace(c.Query("node_ids")); raw != "" {
		explicit = true
		for _, id := range strings.Split(raw, ",") {
			if id = strings.TrimSpace(id); id != "" {
				nodeIDs = append(nodeIDs, id)
			}
		}
	}
	if len(nodeIDs) == 0 {
		for id, ident := range identities {
			if scopeMatches(scope, ident.isSelf, ident.nodeType) {
				nodeIDs = append(nodeIDs, id)
			}
		}
		sort.Strings(nodeIDs)
	}
	if len(nodeIDs) > 50 {
		nodeIDs = nodeIDs[:50]
	}
	_ = explicit

	// 链样本一次性加载（scope 含链或显式请求链 ID 时用）
	var chainByID map[string][]*model.NodeProbeResult
	loadChains := func() map[string][]*model.NodeProbeResult {
		if chainByID != nil {
			return chainByID
		}
		chainByID = map[string][]*model.NodeProbeResult{}
		if items, err := s.store.GetChainSamples(c.Context(), from, now); err == nil {
			for _, it := range items {
				chainByID[it.ChainID] = append(chainByID[it.ChainID], &model.NodeProbeResult{
					NodeID: it.ChainID, Name: it.ChainName, Online: it.Online, LatencyMs: it.LatencyMs,
					ChinaExit: it.ChinaExit, OfflineReason: it.OfflineReason, TestedAt: it.TestedAt,
					IsSelf: true, NodeType: "chain",
				})
			}
		}
		return chainByID
	}

	series := make([]fiber.Map, 0, len(nodeIDs))
	for _, id := range nodeIDs {
		ident, hasIdent := identities[id]
		var samples []*model.NodeProbeResult
		if hasIdent && ident.isChain {
			samples = loadChains()[id]
		} else {
			var err error
			samples, err = s.store.GetNodeSamples(c.Context(), id, from, now, nil)
			if err != nil {
				return c.Status(fiber.StatusInternalServerError).JSON(fiber.Map{"error": err.Error()})
			}
			if len(samples) == 0 {
				// 可能是链 ID（不在监控池身份表时按链历史兜底）
				samples = loadChains()[id]
			}
		}
		name := id
		if len(samples) > 0 && samples[0].Name != "" {
			name = samples[0].Name
		} else if hasIdent && ident.name != "" {
			name = ident.name
		}
		stats := latencyStatsMap(samples)
		var rate30 *float64
		if s.scheduler != nil {
			if snap, ok := s.scheduler.GetRateSnapshot(id); ok && snap.Sufficient {
				v := snap.OfflineRate
				rate30 = &v
			}
		}
		stats["offline_rate_30m"] = rate30
		entry := fiber.Map{
			"node_id": id,
			"name":    name,
			"points":  buildLatencyPoints(samples, bucket),
			"stats":   stats,
		}
		if hasIdent {
			entry["is_self"] = ident.isSelf
			entry["node_type"] = ident.nodeType
			if isValidSampleTime(ident.lastChecked) {
				entry["last_checked"] = ident.lastChecked
			} else if len(samples) > 0 && isValidSampleTime(samples[len(samples)-1].TestedAt) {
				entry["last_checked"] = samples[len(samples)-1].TestedAt
			}
		} else if len(samples) > 0 {
			last := samples[len(samples)-1]
			entry["is_self"] = last.IsSelf
			entry["node_type"] = last.NodeType
			if isValidSampleTime(last.TestedAt) {
				entry["last_checked"] = last.TestedAt
			}
		}
		series = append(series, entry)
	}
	return c.JSON(fiber.Map{
		"generated_at": now,
		"window":       windowLabel(window),
		"bucket":       bucketLabel,
		"scope":        scope,
		"series":       series,
	})
}

// handleNodeProbeRecords GET /api/monitor/nodes/:id/probe-records?limit=100&before=&only_offline=
func (s *APIServer) handleNodeProbeRecords(c *fiber.Ctx) error {
	if s.store == nil {
		return c.Status(fiber.StatusServiceUnavailable).JSON(fiber.Map{"error": "store not initialized"})
	}
	id := c.Params("id")
	limit := c.QueryInt("limit", 100)
	var before time.Time
	if raw := c.Query("before"); raw != "" {
		if t, err := time.Parse(time.RFC3339, raw); err == nil {
			before = t
		}
	}
	records, err := s.store.GetProbeRecords(c.Context(), id, limit, before)
	if err == nil && c.QueryBool("only_offline", false) {
		filtered := records[:0]
		for _, r := range records {
			if !r.Online {
				filtered = append(filtered, r)
			}
		}
		records = filtered
	}
	if err != nil {
		return c.Status(fiber.StatusInternalServerError).JSON(fiber.Map{"error": err.Error()})
	}
	items := make([]fiber.Map, 0, len(records))
	var nextBefore *time.Time
	for _, r := range records {
		ft := ""
		if r.Diagnostic != nil {
			ft = string(r.Diagnostic.FaultType)
		}
		items = append(items, fiber.Map{
			"tested_at": r.TestedAt, "online": r.Online, "latency_ms": r.LatencyMs,
			"fault_type": ft, "offline_reason": r.OfflineReason, "probe_kind": r.ProbeKind,
			"china_exit": r.ChinaExit, "exit_ip": r.ExitIP, "exit_country": r.ExitCountry,
			"status_text": r.StatusText,
		})
		t := r.TestedAt
		nextBefore = &t
	}
	return c.JSON(fiber.Map{"generated_at": time.Now(), "node_id": id, "records": items, "next_before": nextBefore})
}

// currentGroupFor 按五组分类结果推导节点当前归属组；被离线率剔除（未发布）时为空。
func (s *APIServer) currentGroupFor(nodeID string) string {
	if s.scheduler == nil {
		return ""
	}
	if snap, ok := s.scheduler.GetRateSnapshot(nodeID); ok {
		if snap.State == model.RuleStateRemoved || snap.State == model.RuleStateRecovering {
			return ""
		}
	}
	// 持久化状态兜底：重启后状态机尚未重算时，已剔除节点仍不归属任何组
	if s.store != nil {
		if row, err := s.store.GetOfflineRateState(context.Background(), nodeID); err == nil && row != nil && !row.Published {
			return ""
		}
	}
	for _, st := range s.scheduler.GetStatus() {
		if st == nil || st.LastResult == nil {
			continue
		}
		if model.StableNodeID(st.LastResult) != nodeID && st.Config.Name != nodeID {
			continue
		}
		r := st.LastResult
		return monitor.ResolveHomeGroup(r.NodeType, r.Online, r.ChinaExit, model.ResolveCountry(r.ExitCountry, r.Name))
	}
	return ""
}

// enrichResidentialFields 补齐家宽列表/详情前端已声明的展示字段（验收 M1）。
// 数据源：LastResult/样本、离线率状态行、节点事件、链历史；无数据时给零值/空，不编造。
func (s *APIServer) enrichResidentialFields(ctx context.Context, item fiber.Map, id, name string, last *model.NodeProbeResult, samples []*model.NodeProbeResult, now time.Time) {
	if last != nil {
		item["region"] = model.ResolveCountry(last.ExitCountry, name)
		proto := strings.ToLower(strings.TrimSpace(last.Protocol))
		if proto == "" && last.OriginalURL != "" {
			if idx := strings.Index(last.OriginalURL, "://"); idx > 0 {
				proto = strings.ToLower(strings.TrimSpace(last.OriginalURL[:idx]))
			}
		}
		item["protocol"] = proto
		item["exit_city"] = last.ExitCity
		item["exit_isp"] = last.ExitISP
		item["exit_ip_type"] = last.ExitIPType
		item["is_self"] = last.IsSelf
	} else {
		item["region"] = model.ResolveCountry("", name)
		item["is_self"] = true
	}
	if s.scheduler != nil {
		if snap, ok := s.scheduler.GetRateSnapshot(id); ok {
			item["offline_count_30m"] = snap.SlotsOffline
		}
	}
	item["current_group"] = s.currentGroupFor(id)
	if s.store != nil {
		if row, err := s.store.GetOfflineRateState(ctx, id); err == nil && row != nil {
			if row.RemovedAt != nil {
				item["removed_at"] = *row.RemovedAt
			}
			if row.State == model.RuleStateRemoved || row.State == model.RuleStateRecovering {
				if changes, _, err := s.store.GetGroupChanges(ctx, store.GroupChangeFilter{NodeID: id, Limit: 1}); err == nil && len(changes) > 0 {
					item["removed_reason"] = changes[0].Reason
				}
			}
		}
		// 最近恢复时间：offline_end 事件或已闭合 offline_start 的 ended_at 取最新
		var lastRecovered *time.Time
		if events, err := s.store.GetNodeEvents(ctx, id, 100); err == nil {
			for _, e := range events {
				var t *time.Time
				switch e.EventType {
				case "offline_end":
					tt := e.StartedAt
					t = &tt
				case "offline_start":
					t = e.EndedAt
				}
				if t != nil && (lastRecovered == nil || t.After(*lastRecovered)) {
					tt := *t
					lastRecovered = &tt
				}
			}
		}
		item["last_recovered_at"] = lastRecovered
		// 挂载中继与链状态：以该家宽为落地端的最近一条链探测
		if chain, err := s.store.GetLatestChainForLanding(ctx, name); err == nil && chain != nil {
			item["relay_name"] = chain.TransitName
			segs := make([]fiber.Map, 0, len(chain.Segments))
			for _, sg := range chain.Segments {
				segs = append(segs, fiber.Map{"name": sg.Name, "online": sg.Online, "latency_ms": sg.LatencyMs})
			}
			item["chain"] = fiber.Map{"segments": segs, "composite_online": chain.Online}
		}
	}
	// 当前连续状态时长：从最新样本向前数同状态连续段
	if len(samples) > 0 {
		lastS := samples[len(samples)-1]
		if isValidSampleTime(lastS.TestedAt) {
			start := lastS.TestedAt
			for i := len(samples) - 2; i >= 0; i-- {
				if samples[i].Online != lastS.Online || !isValidSampleTime(samples[i].TestedAt) {
					break
				}
				start = samples[i].TestedAt
			}
			sec := int(now.Sub(start).Seconds())
			if sec < 0 {
				sec = 0
			}
			item["current_streak_sec"] = sec
			if lastS.Online {
				item["current_streak_state"] = "online"
			} else {
				item["current_streak_state"] = "offline"
			}
		}
	}
}

func applyProbeResultSummary(dst fiber.Map, r *model.NodeProbeResult) {
	if dst == nil || r == nil {
		return
	}
	dst["online"] = r.Online
	dst["latency_ms"] = r.LatencyMs
	dst["china_exit"] = r.ChinaExit
	dst["exit_ip"] = r.ExitIP
	dst["exit_country"] = r.ExitCountry
	if isValidSampleTime(r.TestedAt) {
		dst["last_tested_at"] = r.TestedAt
	}
	if r.Diagnostic != nil && r.Diagnostic.FaultType != "" {
		dst["fault_type"] = string(r.Diagnostic.FaultType)
	}
}

// handleResidentialRecords GET /api/monitor/residential/records
func (s *APIServer) handleResidentialRecords(c *fiber.Ctx) error {
	if s.scheduler == nil || s.store == nil {
		return c.Status(fiber.StatusServiceUnavailable).JSON(fiber.Map{"error": "scheduler/store not initialized"})
	}
	ctx := c.Context()
	now := time.Now()
	states := s.scheduler.GetStatus()

	// 名称/状态键 -> 稳定 ID（避免同 IP 多 NAT 重名碰撞）
	byKey := map[string]string{}
	byURL := map[string]string{}
	stateByURL := map[string]*monitor.NodeState{}
	for key, st := range states {
		id := st.Config.Name
		if st.LastResult != nil {
			id = model.StableNodeID(st.LastResult)
		}
		if id == "" {
			id = key
		}
		byKey[key] = id
		if st.Config.URL != "" {
			byURL[st.Config.URL] = id
			stateByURL[st.Config.URL] = st
		}
	}

	nodes := make([]fiber.Map, 0)
	for _, n := range s.scheduler.GetResidentialNodes() {
		st := stateByURL[n.URL]
		if st == nil {
			st = states[n.Name]
		}
		id := byURL[n.URL]
		if id == "" && st != nil && st.LastResult != nil {
			id = model.StableNodeID(st.LastResult)
		}
		if id == "" {
			id = model.StableNodeID(&model.NodeProbeResult{
				Name:        n.Name,
				OriginalURL: n.URL,
				VPSID:       n.VPSID,
				PrivatePort: n.PrivatePort,
			})
		}
		if id == "" {
			id = byKey[n.Name]
		}
		if id == "" {
			id = n.Name
		}
		item := fiber.Map{"node_id": id, "name": n.Name}
		if snap, ok := s.scheduler.GetRateSnapshot(id); ok {
			item["group_rule_state"] = string(snap.State)
			item["sample_count_30m"] = snap.SlotsValid
			if snap.Sufficient {
				item["offline_rate_30m"] = snap.OfflineRate
			}
		} else {
			item["group_rule_state"] = string(model.RuleStateInsufficientData)
			item["sample_count_30m"] = 0
		}
		// 最近 24h 样本推导 last_online/offline + 最近点
		samples, _ := s.store.GetNodeSamples(ctx, id, now.Add(-24*time.Hour), now, nil)
		var lastOnline, lastOffline *time.Time
		for _, r := range samples {
			if !isValidSampleTime(r.TestedAt) {
				continue
			}
			t := r.TestedAt
			if r.Online {
				lastOnline = &t
			} else {
				lastOffline = &t
			}
		}
		item["last_online_at"] = lastOnline
		item["last_offline_at"] = lastOffline

		// 顶层状态与补字段均以真实实测样本为最高优先级，防止调度器占位 LastResult 覆盖真实在线/延迟
		var lastRes *model.NodeProbeResult
		if len(samples) > 0 {
			lastRes = samples[len(samples)-1]
		} else if recs, err := s.store.GetProbeRecords(ctx, id, 1, time.Time{}); err == nil && len(recs) > 0 {
			lastRes = recs[0]
		} else if st != nil && st.LastResult != nil && isValidSampleTime(st.LastResult.TestedAt) {
			lastRes = st.LastResult
		}

		if lastRes != nil {
			applyProbeResultSummary(item, lastRes)
		} else {
			item["online"] = false
			item["latency_ms"] = 0
			item["china_exit"] = false
			if st != nil && st.LastResult != nil && st.LastResult.ExitCountry != "" {
				item["exit_country"] = st.LastResult.ExitCountry
			}
		}

		metaRes := lastRes
		if metaRes == nil && st != nil {
			metaRes = st.LastResult
		}
		if metaRes == nil {
			metaRes = &model.NodeProbeResult{
				Name:        n.Name,
				OriginalURL: n.URL,
				IsSelf:      true,
			}
		}
		s.enrichResidentialFields(ctx, item, id, n.Name, metaRes, samples, now)
		recent := samples
		if len(recent) > 15 {
			recent = recent[len(recent)-15:]
		}
		pts := buildLatencyPoints(recent, 0)
		item["recent_points"] = pts
		item["sparkline"] = pts
		nodes = append(nodes, item)
	}
	return c.JSON(fiber.Map{"generated_at": now, "rule": s.scheduler.RateRuleParams(), "nodes": nodes, "records": nodes})
}

// handleResidentialRecordDetail GET /api/monitor/residential/records/:id?window=24h
func (s *APIServer) handleResidentialRecordDetail(c *fiber.Ctx) error {
	if s.store == nil {
		return c.Status(fiber.StatusServiceUnavailable).JSON(fiber.Map{"error": "store not initialized"})
	}
	id := c.Params("id")
	ctx := c.Context()
	now := time.Now()
	window := parseWindow(c.Query("window", "24h"), 24*time.Hour)
	bucket, bucketLabel := bucketForWindow(window)
	from := now.Add(-window)

	samples, err := s.store.GetNodeSamples(ctx, id, from, now, nil)
	if err != nil {
		return c.Status(fiber.StatusInternalServerError).JSON(fiber.Map{"error": err.Error()})
	}
	records, _ := s.store.GetProbeRecords(ctx, id, 100, time.Time{})

	var schedState *monitor.NodeState
	if s.scheduler != nil {
		for key, st := range s.scheduler.GetStatus() {
			if st == nil {
				continue
			}
			stID := st.Config.Name
			if st.LastResult != nil {
				stID = model.StableNodeID(st.LastResult)
			}
			if stID == "" {
				stID = key
			}
			if stID == id || st.Config.Name == id || key == id {
				schedState = st
				break
			}
		}
	}

	nodeInfo := fiber.Map{"node_id": id, "name": id}
	var lastSample *model.NodeProbeResult
	if len(samples) > 0 {
		lastSample = samples[len(samples)-1]
	} else if len(records) > 0 {
		lastSample = records[0]
	} else if schedState != nil && schedState.LastResult != nil && isValidSampleTime(schedState.LastResult.TestedAt) {
		lastSample = schedState.LastResult
	}

	if lastSample != nil {
		if lastSample.Name != "" {
			nodeInfo["name"] = lastSample.Name
		}
		applyProbeResultSummary(nodeInfo, lastSample)
	} else {
		if schedState != nil && schedState.Config.Name != "" {
			nodeInfo["name"] = schedState.Config.Name
		}
		nodeInfo["online"] = false
		nodeInfo["latency_ms"] = 0
		nodeInfo["china_exit"] = false
	}
	if s.scheduler != nil {
		if snap, ok := s.scheduler.GetRateSnapshot(id); ok {
			nodeInfo["group_rule_state"] = string(snap.State)
			nodeInfo["sample_count_30m"] = snap.SlotsValid
			if snap.Sufficient {
				nodeInfo["offline_rate_30m"] = snap.OfflineRate
			}
		}
	}
	metaSample := lastSample
	if metaSample == nil && schedState != nil {
		metaSample = schedState.LastResult
	}
	detailName, _ := nodeInfo["name"].(string)
	s.enrichResidentialFields(ctx, nodeInfo, id, detailName, metaSample, samples, now)

	events, _ := s.store.GetNodeEvents(ctx, id, 200)
	offlineEvents, exitChanges, chinaChanges := pairNodeEvents(events, from, now)
	changes, _, _ := s.store.GetGroupChanges(ctx, store.GroupChangeFilter{NodeID: id, Limit: 50})
	recItems := make([]fiber.Map, 0, len(records))
	for _, r := range records {
		ft := ""
		if r.Diagnostic != nil {
			ft = string(r.Diagnostic.FaultType)
		}
		recItems = append(recItems, fiber.Map{
			"tested_at": r.TestedAt, "online": r.Online, "latency_ms": r.LatencyMs,
			"fault_type": ft, "offline_reason": r.OfflineReason, "probe_kind": r.ProbeKind,
			"china_exit": r.ChinaExit, "exit_ip": r.ExitIP, "status_text": r.StatusText,
		})
	}

	stats := latencyStatsMap(samples)
	record := fiber.Map{}
	for k, v := range nodeInfo {
		record[k] = v
	}
	record["offline_events"] = offlineEvents
	record["exit_ip_changes"] = exitChanges
	record["china_exit_changes"] = chinaChanges
	record["group_history"] = changes
	record["points"] = buildLatencyPoints(samples, bucket)
	record["stats"] = stats
	record["recent_records"] = recItems
	resp := fiber.Map{
		"generated_at":       now,
		"window":             windowLabel(window),
		"bucket":             bucketLabel,
		"node":               nodeInfo,
		"record":             record,
		"points":             record["points"],
		"stats":              stats,
		"offline_events":     offlineEvents,
		"exit_ip_changes":    exitChanges,
		"china_exit_changes": chinaChanges,
		"group_changes":      changes,
		"group_history":      changes,
		"recent_records":     recItems,
	}
	if s.scheduler != nil {
		resp["rule"] = s.scheduler.RateRuleParams()
	}
	return c.JSON(resp)
}

// pairNodeEvents 把节点事件整理为三类输出（验收 M3）：
//   - offline_events：仅 offline_start 行，恢复时以 offline_end 配对回填 ended_at 并计算 duration_sec；
//     已由存储层回填 ended_at 的行直接计算时长；仍未闭合的时长为截至 now 的秒数。
//   - exit_ip_changes：出口 IP 变化（原样透传 Detail）。
//   - china_exit_changes：送中判定变化（从离线时间线拆出）。
//
// 输入 events 为存储层降序（新→旧），配对按升序进行，输出保持降序。
func pairNodeEvents(events []*model.NodeEvent, from, now time.Time) (offlineEvents, exitChanges, chinaChanges []fiber.Map) {
	offlineEvents = make([]fiber.Map, 0)
	exitChanges = make([]fiber.Map, 0)
	chinaChanges = make([]fiber.Map, 0)
	asc := make([]*model.NodeEvent, 0, len(events))
	for i := len(events) - 1; i >= 0; i-- {
		asc = append(asc, events[i])
	}
	openIdx := -1 // offlineEvents 中最近一条未闭合离线事件下标
	for _, e := range asc {
		if e.CreatedAt.Before(from) || e.CreatedAt.After(now) {
			continue
		}
		switch e.EventType {
		case "exit_ip_change":
			m := fiber.Map{"changed_at": e.StartedAt, "started_at": e.StartedAt}
			for k, v := range e.Detail {
				m[k] = v
			}
			exitChanges = append(exitChanges, m)
		case "china_exit_change":
			m := fiber.Map{"changed_at": e.StartedAt, "started_at": e.StartedAt, "event_type": e.EventType}
			for k, v := range e.Detail {
				m[k] = v
			}
			chinaChanges = append(chinaChanges, m)
		case "offline_start":
			m := fiber.Map{"started_at": e.StartedAt, "ended_at": e.EndedAt, "fault_type": e.FaultType, "event_type": e.EventType}
			for k, v := range e.Detail {
				m[k] = v
			}
			end := now
			if e.EndedAt != nil {
				end = *e.EndedAt
			}
			if d := int(end.Sub(e.StartedAt).Seconds()); d >= 0 {
				m["duration_sec"] = d
			}
			offlineEvents = append(offlineEvents, m)
			if e.EndedAt == nil {
				openIdx = len(offlineEvents) - 1
			} else {
				openIdx = -1
			}
		case "offline_end":
			// 与最近一条未闭合 offline_start 配对，不单独成行
			if openIdx >= 0 {
				m := offlineEvents[openIdx]
				end := e.StartedAt
				m["ended_at"] = &end
				if st, ok := m["started_at"].(time.Time); ok {
					if d := int(end.Sub(st).Seconds()); d >= 0 {
						m["duration_sec"] = d
					}
				}
				openIdx = -1
			}
		}
	}
	// 输出恢复降序（新→旧），与存储层顺序一致
	for _, list := range []struct{ p *[]fiber.Map }{{&offlineEvents}, {&exitChanges}, {&chinaChanges}} {
		l := *list.p
		for i, j := 0, len(l)-1; i < j; i, j = i+1, j-1 {
			l[i], l[j] = l[j], l[i]
		}
	}
	return offlineEvents, exitChanges, chinaChanges
}

// handleGroupChanges GET /api/monitor/group-changes?node_id=&reason=&since=&until=&limit=&cursor=
func (s *APIServer) handleGroupChanges(c *fiber.Ctx) error {
	if s.store == nil {
		return c.Status(fiber.StatusServiceUnavailable).JSON(fiber.Map{"error": "store not initialized"})
	}
	f := store.GroupChangeFilter{
		NodeID: c.Query("node_id"),
		Reason: c.Query("reason"),
		Limit:  c.QueryInt("limit", 100),
		Cursor: c.Query("cursor"),
	}
	if raw := firstNonEmpty(c.Query("since"), c.Query("from")); raw != "" {
		if t, err := time.Parse(time.RFC3339, raw); err == nil {
			f.From = t
		}
	}
	if raw := firstNonEmpty(c.Query("until"), c.Query("to")); raw != "" {
		if t, err := time.Parse(time.RFC3339, raw); err == nil {
			f.To = t
		}
	}
	items, next, err := s.store.GetGroupChanges(c.Context(), f)
	if err != nil {
		return c.Status(fiber.StatusInternalServerError).JSON(fiber.Map{"error": err.Error()})
	}
	return c.JSON(fiber.Map{"generated_at": time.Now(), "items": items, "next_cursor": next})
}

// handleOfflineRate GET /api/monitor/nodes/offline-rate
func (s *APIServer) handleOfflineRate(c *fiber.Ctx) error {
	if s.scheduler == nil {
		return c.Status(fiber.StatusServiceUnavailable).JSON(fiber.Map{"error": "scheduler not initialized"})
	}
	byID := s.scheduler.GetRateSnapshots()
	// 监控池中尚无快照的自建节点补 insufficient_data（外部节点不在监控池，不会出现在离线率规则中）
	for _, st := range s.scheduler.GetStatus() {
		id := st.Config.Name
		if st.LastResult != nil {
			id = model.StableNodeID(st.LastResult)
		}
		if _, ok := byID[id]; !ok {
			byID[id] = model.OfflineRateSnapshot{
				NodeID: id, Name: st.Config.Name, NodeType: "node",
				IsSelf: st.Config.IsSelf, State: model.RuleStateInsufficientData,
				LastTestedAt: st.LastChecked,
			}
		}
	}
	nodes := make([]model.OfflineRateSnapshot, 0, len(byID))
	for _, sn := range byID {
		nodes = append(nodes, sn)
	}
	sort.Slice(nodes, func(i, j int) bool { return nodes[i].Name < nodes[j].Name })
	items := make([]fiber.Map, 0, len(nodes))
	for _, sn := range nodes {
		var rate *float64
		if sn.Sufficient {
			v := sn.OfflineRate
			rate = &v
		}
		item := fiber.Map{
			"node_id": sn.NodeID, "name": sn.Name, "is_self": sn.IsSelf, "node_type": sn.NodeType,
			"offline_rate_30m": rate, "sample_count_30m": sn.SlotsValid, "offline_count_30m": sn.SlotsOffline,
			"group_rule_state": string(sn.State),
			"current_group":    s.currentGroupFor(sn.NodeID),
		}
		if s.store != nil {
			if row, err := s.store.GetOfflineRateState(c.Context(), sn.NodeID); err == nil && row != nil && row.RemovedAt != nil {
				item["removed_at"] = *row.RemovedAt
			}
		}
		items = append(items, item)
	}
	return c.JSON(fiber.Map{
		"generated_at": time.Now(),
		"rule":         s.scheduler.RateRuleParams(),
		"nodes":        nodes,
		"items":        items,
	})
}

// rateFieldsFor 返回 monitor/status 单节点附加的离线率字段。
func (s *APIServer) rateFieldsFor(nodeID string) fiber.Map {
	out := fiber.Map{}
	if s.scheduler == nil {
		return out
	}
	if snap, ok := s.scheduler.GetRateSnapshot(nodeID); ok {
		out["group_rule_state"] = string(snap.State)
		out["sample_count_30m"] = snap.SlotsValid
		if snap.Sufficient {
			out["offline_rate_30m"] = snap.OfflineRate
		}
		if !snap.LastOnline && !snap.LastTestedAt.IsZero() {
			out["last_offline_at"] = snap.LastTestedAt
		}
	}
	out["current_group"] = s.currentGroupFor(nodeID)
	return out
}

// offlineRateSummaryCounts 返回 summary 附加计数。
func (s *APIServer) offlineRateSummaryCounts() (removed, nearThreshold int) {
	if s.scheduler == nil {
		return 0, 0
	}
	params := s.scheduler.RateRuleParams()
	for _, sn := range s.scheduler.GetRateSnapshots() {
		if sn.State == model.RuleStateRemoved || sn.State == model.RuleStateRecovering {
			removed++
		}
		if sn.State == model.RuleStateWatch {
			nearThreshold++
		}
		_ = params
	}
	return removed, nearThreshold
}

var _ = context.Background
