package monitor

import (
	"context"
	"fmt"
	"path/filepath"
	"testing"
	"time"

	"vpn-probe/internal/config"
	"vpn-probe/internal/model"
	"vpn-probe/internal/store"
)

func testParams() rateParams {
	return rateParams{
		Window: 30 * time.Minute, SlotWidth: 2 * time.Minute,
		MinSlots: 8, MinCoverage: 0.5,
		RemoveThreshold: 0.70, WatchThreshold: 0.50, RestoreThreshold: 0.50,
		RestoreConsecutiveOnline: 2, RestoreObserveRounds: 1, MinRemovedSlots: 5,
		EngineFreezeRatio: 0.30, Enabled: true,
	}
}

// makeSamples 生成 n 个槽的样本（每槽一个），offlineSlots 标记离线槽下标。
func makeSamples(now time.Time, n int, offline map[int]bool, engineErr map[int]bool) []*model.NodeProbeResult {
	start := now.Add(-30 * time.Minute)
	var out []*model.NodeProbeResult
	for i := 0; i < n; i++ {
		r := &model.NodeProbeResult{
			ID: fmt.Sprintf("s-%d", i), NodeID: "node-a", Name: "node-a", IsSelf: true,
			Online: !offline[i], LatencyMs: 100, TestedAt: start.Add(time.Duration(i)*2*time.Minute + time.Minute),
			ProbeKind: model.ProbeKindHealth,
		}
		if engineErr[i] {
			r.Online = false
			r.OfflineReason = "probe_engine_error"
			r.Diagnostic = &model.DiagnosticInfo{FaultType: model.FaultProbeEngineError}
		}
		out = append(out, r)
	}
	return out
}

func TestComputeOfflineRateSlots(t *testing.T) {
	now := time.Now().Truncate(time.Minute)
	p := testParams()
	// 15 槽中 11 离线 = 73.3%
	offline := map[int]bool{}
	for i := 0; i < 11; i++ {
		offline[i] = true
	}
	snap := ComputeOfflineRate(makeSamples(now, 15, offline, nil), now, p)
	if !snap.Sufficient || snap.SlotsValid != 15 || snap.SlotsOffline != 11 {
		t.Fatalf("unexpected snapshot: %+v", snap)
	}
	if snap.OfflineRate < 0.73 || snap.OfflineRate > 0.74 {
		t.Fatalf("rate=%v want ~0.733", snap.OfflineRate)
	}
	if snap.ConsecutiveOnline != 4 {
		t.Fatalf("consecutive=%d want 4", snap.ConsecutiveOnline)
	}
}

func TestComputeOfflineRateEngineErrorsExcluded(t *testing.T) {
	now := time.Now().Truncate(time.Minute)
	p := testParams()
	// 15 槽：5 个引擎错误（不计），其余 10 个中 5 离线 => 50%
	offline := map[int]bool{0: true, 1: true, 2: true, 3: true, 4: true}
	engineErr := map[int]bool{10: true, 11: true, 12: true, 13: true, 14: true}
	snap := ComputeOfflineRate(makeSamples(now, 15, offline, engineErr), now, p)
	if snap.SlotsEngineErr != 5 || snap.SlotsValid != 10 || snap.OfflineRate != 0.5 {
		t.Fatalf("engine errors must be excluded: %+v", snap)
	}
}

func TestComputeOfflineRateInsufficient(t *testing.T) {
	now := time.Now().Truncate(time.Minute)
	p := testParams()
	snap := ComputeOfflineRate(makeSamples(now, 3, map[int]bool{0: true, 1: true, 2: true}, nil), now, p)
	if snap.Sufficient {
		t.Fatalf("3 samples must be insufficient: %+v", snap)
	}
}

func TestRateMachineRemoveAndRestore(t *testing.T) {
	now := time.Now()
	p := testParams()
	m := newRateMachine(model.RuleStateNormal, true, 0, 0, nil)

	// >70% 剔除
	snap := model.OfflineRateSnapshot{Sufficient: true, OfflineRate: 0.8, LastOnline: false}
	changed, reason := m.Evaluate(snap, p, now)
	if !changed || m.State != model.RuleStateRemoved || m.Published || reason != model.ChangeReasonRateRemove {
		t.Fatalf("remove failed: state=%s published=%v reason=%s", m.State, m.Published, reason)
	}
	// 恰好 70% 不剔除（新机器）
	m2 := newRateMachine(model.RuleStateNormal, true, 0, 0, nil)
	snap70 := model.OfflineRateSnapshot{Sufficient: true, OfflineRate: 0.70, LastOnline: true}
	m2.Evaluate(snap70, p, now)
	if m2.State == model.RuleStateRemoved {
		t.Fatalf("exactly 70%% must not remove")
	}
	// 迟滞区 60% 不恢复
	for i := 0; i < 6; i++ {
		m.Evaluate(model.OfflineRateSnapshot{Sufficient: true, OfflineRate: 0.6, LastOnline: true, ConsecutiveOnline: 3}, p, now)
	}
	if m.State != model.RuleStateRemoved {
		t.Fatalf("hysteresis zone must stay removed, got %s", m.State)
	}
	// <=50% + 连续在线 -> RECOVERING -> 再一轮 -> NORMAL
	changed, _ = m.Evaluate(model.OfflineRateSnapshot{Sufficient: true, OfflineRate: 0.4, LastOnline: true, ConsecutiveOnline: 2}, p, now)
	if !changed || m.State != model.RuleStateRecovering || m.Published {
		t.Fatalf("expected recovering unpublished, got %s published=%v", m.State, m.Published)
	}
	changed, _ = m.Evaluate(model.OfflineRateSnapshot{Sufficient: true, OfflineRate: 0.4, LastOnline: true, ConsecutiveOnline: 3}, p, now)
	if !changed || m.State != model.RuleStateNormal || !m.Published {
		t.Fatalf("expected restored normal published, got %s published=%v", m.State, m.Published)
	}
}

func TestRateMachineInsufficientKeepsPublished(t *testing.T) {
	now := time.Now()
	p := testParams()
	m := newRateMachine(model.RuleStateRemoved, false, 10, 0, &now)
	changed, _ := m.Evaluate(model.OfflineRateSnapshot{Sufficient: false}, p, now)
	if !changed || m.State != model.RuleStateInsufficientData || m.Published {
		t.Fatalf("insufficient must keep unpublished, got %s published=%v", m.State, m.Published)
	}
	// 数据恢复后按 REMOVED 规则继续评估（率仍高则保持剔除）
	m.Evaluate(model.OfflineRateSnapshot{Sufficient: true, OfflineRate: 0.9, LastOnline: false}, p, now)
	if m.State != model.RuleStateRemoved || m.Published {
		t.Fatalf("must return to removed, got %s published=%v", m.State, m.Published)
	}
}

func TestEligibleAndChinaSynthesis(t *testing.T) {
	if EligibleForRateRule(false) {
		t.Fatalf("external nodes must never be eligible")
	}
	if !EligibleForRateRule(true) {
		t.Fatalf("self nodes must be eligible")
	}
	// 送中优先：送中一律回送中组，与地域/类型无关
	if got := ResolveHomeGroup("residential", true, true, "US"); got != "china" {
		t.Fatalf("china must win, got %s", got)
	}
	if got := ResolveHomeGroup("transit", true, true, "JP"); got != "china" {
		t.Fatalf("china must win for transit, got %s", got)
	}
	if got := ResolveHomeGroup("residential", true, false, "JP"); got != "jp" {
		t.Fatalf("want jp, got %s", got)
	}
}

func TestChainPublishableThreeConditions(t *testing.T) {
	cases := []struct {
		chainRemoved, transitRemoved, landingRemoved, transitChina, landingChina bool
		want                                                                     bool
	}{
		{false, false, false, false, false, true},
		{true, false, false, false, false, false},
		{false, true, false, false, false, false},
		{false, false, true, false, false, false},
		{false, false, false, true, false, false},
		{false, false, false, false, true, false},
	}
	for i, c := range cases {
		if got := ChainPublishable(c.chainRemoved, c.transitRemoved, c.landingRemoved, c.transitChina, c.landingChina); got != c.want {
			t.Fatalf("case %d: got %v want %v", i, got, c.want)
		}
	}
}

func TestFiveGroupPolicyChainFreshnessAndOfflineResi(t *testing.T) {
	now := time.Now()
	transit := &model.NodeProbeResult{Name: "T1", OriginalURL: "vless://t@1.1.1.1:443#T1", Online: true, IsSelf: true, TestedAt: now}
	offlineResi := &model.NodeProbeResult{Name: "US-resi", OriginalURL: "socks5://u:p@2.2.2.2:1080#US-resi", Online: false, IsSelf: true, TestedAt: now,
		Diagnostic: &model.DiagnosticInfo{FaultType: model.FaultResidentialTunnelOffline}}
	onlineResi := &model.NodeProbeResult{Name: "JP-resi", OriginalURL: "socks5://u:p@3.3.3.3:1080#JP-resi", Online: true, IsSelf: true, ExitCountry: "JP", TestedAt: now}
	chain := "socks5://u:p@3.3.3.3:1080?dialerProxy=T1#T1%20%E2%9E%94%20JP-resi"

	// 离线家宽不进可用组
	payload := ClassifyIntoFiveGroupsWithPolicy([]*model.NodeProbeResult{transit}, []*model.NodeProbeResult{offlineResi, onlineResi}, nil, FiveGroupPolicy{})
	for _, u := range append(payload.USResiNodes, payload.OtherNodes...) {
		if u == offlineResi.OriginalURL {
			t.Fatalf("offline residential must not be published")
		}
	}

	// 链实测离线 -> 不发布；实测在线且新鲜 -> 发布；过期 -> 不发布
	chainOffline := &model.NodeProbeResult{Name: "T1 ➔ JP-resi", OriginalURL: chain, Online: false, TestedAt: now}
	payload = ClassifyIntoFiveGroupsWithPolicy([]*model.NodeProbeResult{transit}, []*model.NodeProbeResult{onlineResi}, []string{chain},
		FiveGroupPolicy{ChainResults: map[string]*model.NodeProbeResult{chain: chainOffline}, Now: now, ChainFreshness: 10 * time.Minute})
	if len(payload.JPResiNodes) != 1 { // only direct resi
		t.Fatalf("offline chain must not be published, jp=%v", payload.JPResiNodes)
	}
	chainOnline := &model.NodeProbeResult{Name: "T1 ➔ JP-resi", OriginalURL: chain, Online: true, TestedAt: now}
	payload = ClassifyIntoFiveGroupsWithPolicy([]*model.NodeProbeResult{transit}, []*model.NodeProbeResult{onlineResi}, []string{chain},
		FiveGroupPolicy{ChainResults: map[string]*model.NodeProbeResult{chain: chainOnline}, Now: now, ChainFreshness: 10 * time.Minute})
	if len(payload.JPResiNodes) != 2 {
		t.Fatalf("fresh online chain must be published, jp=%v", payload.JPResiNodes)
	}
	chainStale := &model.NodeProbeResult{Name: "T1 ➔ JP-resi", OriginalURL: chain, Online: true, TestedAt: now.Add(-time.Hour)}
	payload = ClassifyIntoFiveGroupsWithPolicy([]*model.NodeProbeResult{transit}, []*model.NodeProbeResult{onlineResi}, []string{chain},
		FiveGroupPolicy{ChainResults: map[string]*model.NodeProbeResult{chain: chainStale}, Now: now, ChainFreshness: 10 * time.Minute})
	if len(payload.JPResiNodes) != 1 {
		t.Fatalf("stale chain result must not be published, jp=%v", payload.JPResiNodes)
	}
}

func TestEvaluateOfflineRatesWritesFromGroup(t *testing.T) {
	cfg := &config.Config{}
	cfg.Monitor.OfflineRate = config.DefaultOfflineRateConfig()
	cfg.Monitor.HealthCheckInterval = "2m"
	cfg.Monitor.ResidentialSource.CachePath = filepath.Join(t.TempDir(), "resi-cache.json")
	cfg.Monitor.Nodes = []config.MonitoredNode{
		{Name: "transit-a", URL: "vless://u@1.1.1.1:443#transit-a", IsSelf: true},
	}
	st, err := store.NewStore(filepath.Join(t.TempDir(), "test.db"))
	if err != nil {
		t.Fatalf("store: %v", err)
	}
	defer st.Close()
	s := NewScheduler(cfg, nil, st, nil)
	ctx := context.Background()
	now := time.Now().Truncate(time.Second)

	// 先写一条历史变更（ToGroup=transit），本轮迁移的 FromGroup 应取它
	if err := st.SaveGroupChange(ctx, &model.GroupChangeLogEntry{
		NodeID: "transit-a", Name: "transit-a", IsSelf: true, NodeKind: "transit",
		FromState: "normal", ToState: "watch", FromGroup: "", ToGroup: "transit",
		Reason: model.ChangeReasonRateWatch, ChangedAt: now.Add(-time.Hour),
	}); err != nil {
		t.Fatalf("SaveGroupChange: %v", err)
	}

	// 15 个槽、12 离线 → 离线率 80% 触发剔除
	start := now.Add(-30 * time.Minute)
	for i := 0; i < 15; i++ {
		online := i >= 12
		r := &model.NodeProbeResult{
			ID: fmt.Sprintf("fg-%d", i), Name: "transit-a", OriginalURL: "vless://u@1.1.1.1:443#transit-a",
			Protocol: "vless", NodeType: "transit", IsSelf: true, Online: online, LatencyMs: 100,
			ProbeKind: model.ProbeKindHealth, TestedAt: start.Add(time.Duration(i)*2*time.Minute + time.Minute),
		}
		r.EnsureNodeID()
		if err := st.SaveResult(ctx, r); err != nil {
			t.Fatalf("SaveResult: %v", err)
		}
	}
	// 调度器内存状态与样本对齐（最新一轮在线）
	if stt, ok := s.nodeStates["transit-a"]; ok && stt != nil && stt.LastResult != nil {
		stt.LastResult.Online = true
		stt.LastResult.TestedAt = now
	}

	s.evaluateOfflineRates(ctx, "run-fg", true)

	changes, _, err := st.GetGroupChanges(ctx, store.GroupChangeFilter{NodeID: "transit-a", Limit: 5})
	if err != nil || len(changes) == 0 {
		t.Fatalf("GetGroupChanges: %v len=%d", err, len(changes))
	}
	latest := changes[0]
	if latest.ToState != string(model.RuleStateRemoved) {
		t.Fatalf("expected removed transition, got %+v", latest)
	}
	if latest.FromGroup != "transit" || latest.ToGroup != "transit" {
		t.Fatalf("from/to group wrong: from=%q to=%q", latest.FromGroup, latest.ToGroup)
	}
	if latest.FromState == "" {
		t.Fatalf("from_state empty: %+v", latest)
	}
}
