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
