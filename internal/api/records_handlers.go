package api

import (
	"context"
	"sort"
	"strings"
	"time"

	"github.com/gofiber/fiber/v2"
	"vpn-probe/internal/model"
	"vpn-probe/internal/store"
)

// 记录与日志只读接口：延迟序列、单节点探测记录、家宽独立记录、分组变更日志、离线率。
// 全部 GET，沿用 middleware 的 read 可见与 reveal 仅 admin 规则；响应中不含未脱敏 URL。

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

func latencyStats(samples []*model.NodeProbeResult) (avg, p50, p95 float64, onlineCount, offlineCount int) {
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
	if len(lats) == 0 {
		return 0, 0, 0, onlineCount, offlineCount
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
	return avg, p50, p95, onlineCount, offlineCount
}

// handleLatencySeries GET /api/monitor/latency-series?node_ids=a,b&window=24h
func (s *APIServer) handleLatencySeries(c *fiber.Ctx) error {
	if s.store == nil {
		return c.Status(fiber.StatusServiceUnavailable).JSON(fiber.Map{"error": "store not initialized"})
	}
	window := parseWindow(c.Query("window", "24h"), 24*time.Hour)
	bucket, bucketLabel := bucketForWindow(window)
	now := time.Now()
	from := now.Add(-window)

	var nodeIDs []string
	if raw := strings.TrimSpace(c.Query("node_ids")); raw != "" {
		for _, id := range strings.Split(raw, ",") {
			if id = strings.TrimSpace(id); id != "" {
				nodeIDs = append(nodeIDs, id)
			}
		}
	}
	if len(nodeIDs) == 0 && s.scheduler != nil {
		for _, st := range s.scheduler.GetStatus() {
			if st.LastResult != nil {
				nodeIDs = append(nodeIDs, model.StableNodeID(st.LastResult))
			} else {
				nodeIDs = append(nodeIDs, st.Config.Name)
			}
		}
		sort.Strings(nodeIDs)
	}
	if len(nodeIDs) > 50 {
		nodeIDs = nodeIDs[:50]
	}

	series := make([]fiber.Map, 0, len(nodeIDs))
	for _, id := range nodeIDs {
		samples, err := s.store.GetNodeSamples(c.Context(), id, from, now, nil)
		if err != nil {
			return c.Status(fiber.StatusInternalServerError).JSON(fiber.Map{"error": err.Error()})
		}
		name := id
		if len(samples) > 0 && samples[0].Name != "" {
			name = samples[0].Name
		}
		avg, p50, p95, on, off := latencyStats(samples)
		var rate30 *float64
		if s.scheduler != nil {
			if snap, ok := s.scheduler.GetRateSnapshot(id); ok && snap.Sufficient {
				v := snap.OfflineRate
				rate30 = &v
			}
		}
		series = append(series, fiber.Map{
			"node_id": id,
			"name":    name,
			"points":  buildLatencyPoints(samples, bucket),
			"stats": fiber.Map{
				"avg_ms": avg, "p50_ms": p50, "p95_ms": p95,
				"sample_count": len(samples), "online_count": on, "offline_count": off,
				"offline_rate_30m": rate30,
			},
		})
	}
	return c.JSON(fiber.Map{
		"generated_at": now,
		"window":       windowLabel(window),
		"bucket":       bucketLabel,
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
	return c.JSON(fiber.Map{"node_id": id, "records": items, "next_before": nextBefore})
}

// handleResidentialRecords GET /api/monitor/residential/records
func (s *APIServer) handleResidentialRecords(c *fiber.Ctx) error {
	if s.scheduler == nil || s.store == nil {
		return c.Status(fiber.StatusServiceUnavailable).JSON(fiber.Map{"error": "scheduler/store not initialized"})
	}
	ctx := c.Context()
	now := time.Now()
	states := s.scheduler.GetStatus()

	// 名称 -> 稳定 ID（取 LastResult 优先）
	byName := map[string]string{}
	for name, st := range states {
		if st.LastResult != nil {
			byName[name] = model.StableNodeID(st.LastResult)
		} else {
			byName[name] = name
		}
	}

	nodes := make([]fiber.Map, 0)
	for _, n := range s.scheduler.GetResidentialNodes() {
		id := byName[n.Name]
		if id == "" {
			id = n.Name
		}
		st := states[n.Name]
		item := fiber.Map{"node_id": id, "name": n.Name}
		if st != nil && st.LastResult != nil {
			r := st.LastResult
			item["online"] = r.Online
			item["latency_ms"] = r.LatencyMs
			item["china_exit"] = r.ChinaExit
			item["exit_ip"] = r.ExitIP
			item["exit_country"] = r.ExitCountry
			item["last_tested_at"] = r.TestedAt
			if r.Diagnostic != nil {
				item["fault_type"] = string(r.Diagnostic.FaultType)
			}
		}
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
			t := r.TestedAt
			if r.Online {
				lastOnline = &t
			} else {
				lastOffline = &t
			}
		}
		item["last_online_at"] = lastOnline
		item["last_offline_at"] = lastOffline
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
	avg, p50, p95, on, off := latencyStats(samples)

	nodeInfo := fiber.Map{"node_id": id, "name": id}
	if len(samples) > 0 {
		last := samples[len(samples)-1]
		nodeInfo["name"] = last.Name
		nodeInfo["online"] = last.Online
		nodeInfo["latency_ms"] = last.LatencyMs
		nodeInfo["china_exit"] = last.ChinaExit
		nodeInfo["exit_ip"] = last.ExitIP
		nodeInfo["exit_country"] = last.ExitCountry
		nodeInfo["last_tested_at"] = last.TestedAt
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

	events, _ := s.store.GetNodeEvents(ctx, id, 200)
	offlineEvents := make([]fiber.Map, 0)
	exitChanges := make([]fiber.Map, 0)
	for _, e := range events {
		if e.CreatedAt.Before(from) || e.CreatedAt.After(now) {
			continue
		}
		if e.EventType == "exit_ip_change" {
			m := fiber.Map{"changed_at": e.StartedAt, "started_at": e.StartedAt}
			for k, v := range e.Detail {
				m[k] = v
			}
			exitChanges = append(exitChanges, m)
		} else {
			m := fiber.Map{"started_at": e.StartedAt, "ended_at": e.EndedAt, "fault_type": e.FaultType, "event_type": e.EventType}
			for k, v := range e.Detail {
				m[k] = v
			}
			offlineEvents = append(offlineEvents, m)
		}
	}
	changes, _, _ := s.store.GetGroupChanges(ctx, store.GroupChangeFilter{NodeID: id, Limit: 50})
	records, _ := s.store.GetProbeRecords(ctx, id, 100, time.Time{})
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

	stats := fiber.Map{"avg_ms": avg, "p50_ms": p50, "p95_ms": p95, "sample_count": len(samples), "online_count": on, "offline_count": off}
	record := fiber.Map{}
	for k, v := range nodeInfo {
		record[k] = v
	}
	record["offline_events"] = offlineEvents
	record["exit_ip_changes"] = exitChanges
	record["group_history"] = changes
	record["points"] = buildLatencyPoints(samples, bucket)
	record["stats"] = stats
	record["recent_records"] = recItems
	return c.JSON(fiber.Map{
		"generated_at":    now,
		"window":          windowLabel(window),
		"bucket":          bucketLabel,
		"node":            nodeInfo,
		"record":          record,
		"points":          record["points"],
		"stats":           stats,
		"offline_events":  offlineEvents,
		"exit_ip_changes": exitChanges,
		"group_changes":   changes,
		"group_history":   changes,
		"recent_records":  recItems,
	})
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
	return c.JSON(fiber.Map{"items": items, "next_cursor": next})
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
		items = append(items, fiber.Map{
			"node_id": sn.NodeID, "name": sn.Name, "is_self": sn.IsSelf, "node_type": sn.NodeType,
			"offline_rate_30m": rate, "sample_count_30m": sn.SlotsValid, "offline_count_30m": sn.SlotsOffline,
			"group_rule_state": string(sn.State),
		})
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
