package store

import (
	"context"
	"path/filepath"
	"testing"
	"time"

	"vpn-probe/internal/model"
)

func newTestStore(t *testing.T) *Store {
	t.Helper()
	s, err := NewStore(filepath.Join(t.TempDir(), "test.db"))
	if err != nil {
		t.Fatalf("NewStore: %v", err)
	}
	t.Cleanup(func() { s.Close() })
	return s
}

func TestRecordsRoundTrip(t *testing.T) {
	s := newTestStore(t)
	ctx := context.Background()
	now := time.Now().Truncate(time.Second)
	res := &model.NodeProbeResult{
		ID: "id-1", Name: "node-a", OriginalURL: "vless://x@1.2.3.4:443#node-a",
		Protocol: "vless", NodeType: "residential", IsSelf: true, Online: false,
		OfflineReason: "node_down", ProbeKind: model.ProbeKindHealth, RunID: "run-1",
		Diagnostic: &model.DiagnosticInfo{FaultType: model.FaultResidentialTunnelOffline},
		TestedAt:   now,
	}
	if err := s.SaveResult(ctx, res); err != nil {
		t.Fatalf("SaveResult: %v", err)
	}
	if res.NodeID != "node-a" {
		t.Fatalf("NodeID not ensured: %q", res.NodeID)
	}
	samples, err := s.GetNodeSamples(ctx, "node-a", now.Add(-time.Hour), now.Add(time.Hour), []string{model.ProbeKindHealth})
	if err != nil || len(samples) != 1 {
		t.Fatalf("GetNodeSamples: %v len=%d", err, len(samples))
	}
	if samples[0].OfflineReason != "node_down" || samples[0].RunID != "run-1" {
		t.Fatalf("new cols lost: %+v", samples[0])
	}
	if samples[0].Diagnostic == nil || samples[0].Diagnostic.FaultType != model.FaultResidentialTunnelOffline {
		t.Fatalf("fault type lost: %+v", samples[0].Diagnostic)
	}

	// 分组变更流水
	e := &model.GroupChangeLogEntry{
		ChangedAt: now, NodeID: "node-a", Name: "node-a", IsSelf: true, NodeKind: "residential",
		FromState: "watch", ToState: "removed", Reason: model.ChangeReasonRateRemove,
		Evidence: map[string]any{"offline_rate": 0.8, "slots_valid": 15}, Actor: "scheduler", RunID: "run-1",
	}
	if err := s.SaveGroupChange(ctx, e); err != nil {
		t.Fatalf("SaveGroupChange: %v", err)
	}
	changes, _, err := s.GetGroupChanges(ctx, GroupChangeFilter{NodeID: "node-a"})
	if err != nil || len(changes) != 1 || changes[0].Reason != model.ChangeReasonRateRemove {
		t.Fatalf("GetGroupChanges: %v %+v", err, changes)
	}

	// 状态机持久化
	st := &OfflineRateStateRow{NodeID: "node-a", Name: "node-a", State: model.RuleStateRemoved, StateSince: now, SlotsInState: 3, LastRate: 0.8}
	if err := s.SaveOfflineRateState(ctx, st); err != nil {
		t.Fatalf("SaveOfflineRateState: %v", err)
	}
	got, err := s.GetOfflineRateState(ctx, "node-a")
	if err != nil || got == nil || got.State != model.RuleStateRemoved || got.SlotsInState != 3 {
		t.Fatalf("GetOfflineRateState: %v %+v", err, got)
	}
}

func TestCleanupRetentionDeletesOld(t *testing.T) {
	s := newTestStore(t)
	ctx := context.Background()
	old := time.Now().Add(-40 * 24 * time.Hour)
	res := &model.NodeProbeResult{ID: "old-1", Name: "node-a", OriginalURL: "vless://x@1.2.3.4:443#a", IsSelf: true, Online: true, LatencyMs: 100, ProbeKind: model.ProbeKindHealth, TestedAt: old}
	if err := s.SaveResult(ctx, res); err != nil {
		t.Fatalf("SaveResult: %v", err)
	}
	counts, err := s.CleanupRetention(ctx, time.Now(), RetentionConfig{History: 30 * 24 * time.Hour, Speed: 90 * 24 * time.Hour, ChangeLog: 180 * 24 * time.Hour, Aggregate: 180 * 24 * time.Hour})
	if err != nil {
		t.Fatalf("CleanupRetention: %v", err)
	}
	if counts["probe_history"] != 1 {
		t.Fatalf("expected 1 deleted, got %v", counts)
	}
	hourly, err := s.GetHourlySeries(ctx, "node-a", old.Add(-time.Hour), time.Now())
	if err != nil || len(hourly) != 1 {
		t.Fatalf("hourly aggregate missing: %v len=%d", err, len(hourly))
	}
}

func TestGetNodeSamplesNameFallback(t *testing.T) {
	s := newTestStore(t)
	ctx := context.Background()
	now := time.Now().Truncate(time.Second)
	res := &model.NodeProbeResult{
		ID: "id-fb", NodeID: "stable-1", Name: "node-a", OriginalURL: "vless://x@1.2.3.4:443#node-a",
		Protocol: "vless", NodeType: "transit", IsSelf: true, Online: true, LatencyMs: 120,
		ProbeKind: model.ProbeKindHealth, TestedAt: now,
	}
	if err := s.SaveResult(ctx, res); err != nil {
		t.Fatalf("SaveResult: %v", err)
	}
	// 按名称查询：node_id 精确匹配未命中时回退 name（验收 H1 后端兜底）
	samples, err := s.GetNodeSamples(ctx, "node-a", now.Add(-time.Hour), now.Add(time.Hour), nil)
	if err != nil || len(samples) != 1 {
		t.Fatalf("GetNodeSamples by name: %v len=%d", err, len(samples))
	}
	recs, err := s.GetProbeRecords(ctx, "node-a", 10, time.Time{})
	if err != nil || len(recs) != 1 {
		t.Fatalf("GetProbeRecords by name: %v len=%d", err, len(recs))
	}
	// 按稳定 ID 查询仍命中
	samples, err = s.GetNodeSamples(ctx, "stable-1", now.Add(-time.Hour), now.Add(time.Hour), nil)
	if err != nil || len(samples) != 1 {
		t.Fatalf("GetNodeSamples by stable id: %v len=%d", err, len(samples))
	}
}

func TestCloseOfflineEventAndChainSegments(t *testing.T) {
	s := newTestStore(t)
	ctx := context.Background()
	now := time.Now().Truncate(time.Second)
	start := now.Add(-10 * time.Minute)
	if err := s.SaveNodeEvent(ctx, &model.NodeEvent{
		NodeID: "resi-a", Name: "resi-a", EventType: "offline_start", StartedAt: start,
	}); err != nil {
		t.Fatalf("SaveNodeEvent: %v", err)
	}
	closed, err := s.CloseOfflineEvent(ctx, "resi-a", now)
	if err != nil || !closed {
		t.Fatalf("CloseOfflineEvent: closed=%v err=%v", closed, err)
	}
	events, err := s.GetNodeEvents(ctx, "resi-a", 10)
	if err != nil || len(events) != 1 || events[0].EndedAt == nil || !events[0].EndedAt.Equal(now) {
		t.Fatalf("event not closed: %v %+v", err, events)
	}
	// 无未闭合事件时返回 false
	closed, err = s.CloseOfflineEvent(ctx, "resi-a", now)
	if err != nil || closed {
		t.Fatalf("CloseOfflineEvent second time: closed=%v err=%v", closed, err)
	}

	// 链结果带分段落库，按落地端取最近一条
	chainRes := &model.NodeProbeResult{
		ID: "chain-1", NodeID: "chain-a", Name: "transit-a→resi-a", Online: true, LatencyMs: 200,
		ProbeKind: model.ProbeKindChain, TestedAt: now,
		Segments: []model.ChainSegmentResult{
			{Name: "transit-a", Role: "transit", Online: true, LatencyMs: 80, LatencySource: "measured", TestedAt: now},
			{Name: "resi-a", Role: "landing", Online: true, LatencyMs: 120, LatencySource: "measured", TestedAt: now},
		},
	}
	if err := s.SaveChainResult(ctx, chainRes, "transit-a", "resi-a"); err != nil {
		t.Fatalf("SaveChainResult: %v", err)
	}
	latest, err := s.GetLatestChainForLanding(ctx, "resi-a")
	if err != nil || latest == nil || latest.TransitName != "transit-a" || len(latest.Segments) != 2 {
		t.Fatalf("GetLatestChainForLanding: %v %+v", err, latest)
	}
	if latest.Segments[1].Name != "resi-a" || latest.Segments[1].LatencyMs != 120 {
		t.Fatalf("segments lost: %+v", latest.Segments)
	}
}
