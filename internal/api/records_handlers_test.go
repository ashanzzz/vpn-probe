package api

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"vpn-probe/internal/config"
	"vpn-probe/internal/model"
	"vpn-probe/internal/monitor"
	"vpn-probe/internal/store"
)

func TestRecordsEndpoints(t *testing.T) {
	ResetAuthTracker()
	cfg := &config.Config{Server: config.ServerConfig{AuthToken: "admin-token-123"}}
	st, err := store.NewStore(filepath.Join(t.TempDir(), "test.db"))
	if err != nil {
		t.Fatalf("store: %v", err)
	}
	defer st.Close()
	sch := monitor.NewScheduler(cfg, nil, st, nil)

	now := time.Now()
	for i := 0; i < 5; i++ {
		r := &model.NodeProbeResult{
			ID:   fmt.Sprintf("rec-%d", i),
			Name: "node-a", OriginalURL: "vless://u@1.1.1.1:443#node-a", IsSelf: true,
			Online: i != 2, LatencyMs: 100 + i*10, TestedAt: now.Add(-time.Duration(5-i) * 2 * time.Minute),
			ProbeKind: model.ProbeKindHealth, NodeType: "transit",
		}
		r.EnsureNodeID()
		if err := st.SaveResult(context.Background(), r); err != nil {
			t.Fatalf("save: %v", err)
		}
	}
	_ = st.SaveGroupChange(context.Background(), &model.GroupChangeLogEntry{
		NodeID: "node-a", Name: "node-a", NodeKind: "transit", IsSelf: true,
		FromGroup: "transit", ToGroup: "", Reason: model.ChangeReasonRateRemove,
		ChangedAt: now,
	})

	server := NewAPIServer(cfg, nil, st, nil, nil, sch, nil)
	get := func(path string) map[string]any {
		req := httptest.NewRequest(http.MethodGet, path, nil)
		req.Header.Set("Authorization", "Bearer admin-token-123")
		resp, err := server.app.Test(req)
		if err != nil || resp.StatusCode != http.StatusOK {
			t.Fatalf("GET %s -> %v %v", path, resp.StatusCode, err)
		}
		var body map[string]any
		if err := json.NewDecoder(resp.Body).Decode(&body); err != nil {
			t.Fatalf("decode %s: %v", path, err)
		}
		return body
	}

	series := get("/api/monitor/latency-series?node_ids=node-a&window=30m")
	if s, ok := series["series"].([]any); !ok || len(s) != 1 {
		t.Fatalf("latency-series unexpected: %v", series)
	}

	recs := get("/api/monitor/nodes/node-a/probe-records?limit=10")
	if r, ok := recs["records"].([]any); !ok || len(r) != 5 {
		t.Fatalf("probe-records unexpected: %v", recs)
	}

	changes := get("/api/monitor/group-changes?node_id=node-a")
	if items, ok := changes["items"].([]any); !ok || len(items) != 1 {
		t.Fatalf("group-changes unexpected: %v", changes)
	}

	rate := get("/api/monitor/nodes/offline-rate")
	rule, ok := rate["rule"].(map[string]any)
	if !ok || rule["remove_threshold"] == nil {
		t.Fatalf("offline-rate rule missing: %v", rate)
	}

	resi := get("/api/monitor/residential/records")
	if _, ok := resi["nodes"]; !ok {
		t.Fatalf("residential records missing nodes: %v", resi)
	}
}

func TestScopeMatchesAndWindowLabel(t *testing.T) {
	cases := []struct {
		scope    string
		isSelf   bool
		nodeType string
		want     bool
	}{
		{"all", false, "transit", true},
		{"", true, "", true},
		{"self", true, "transit", true},
		{"self", false, "transit", false},
		{"external", false, "transit", true},
		{"external", true, "transit", false},
		{"residential", true, "residential", true},
		{"residential", true, "transit", false},
		{"transit", true, "transit", true},
		{"chain", true, "chain", true},
		{"chain", true, "residential", false},
	}
	for _, tc := range cases {
		if got := scopeMatches(tc.scope, tc.isSelf, tc.nodeType); got != tc.want {
			t.Errorf("scopeMatches(%q,%v,%q)=%v want %v", tc.scope, tc.isSelf, tc.nodeType, got, tc.want)
		}
	}
	if got := windowLabel(6 * time.Hour); got != "6h" {
		t.Errorf("windowLabel(6h)=%q want 6h", got)
	}
	if got := windowLabel(30 * time.Minute); got != "30m" {
		t.Errorf("windowLabel(30m)=%q want 30m", got)
	}
}

func TestRecordsAcceptanceFixes(t *testing.T) {
	ResetAuthTracker()
	cfg := &config.Config{Server: config.ServerConfig{AuthToken: "admin-token-123"}}
	cfg.Monitor.OfflineRate = config.DefaultOfflineRateConfig()
	cfg.Monitor.ResidentialSource.CachePath = filepath.Join(t.TempDir(), "resi-cache.json")
	cfg.Monitor.Nodes = []config.MonitoredNode{
		{Name: "transit-a", URL: "vless://u@1.1.1.1:443#transit-a", IsSelf: true},
	}
	cfg.Monitor.ResidentialNodes = []config.MonitoredNode{
		{Name: "resi-a", URL: "vless://u@2.2.2.2:443#resi-a", IsSelf: true},
	}
	st, err := store.NewStore(filepath.Join(t.TempDir(), "test.db"))
	if err != nil {
		t.Fatalf("store: %v", err)
	}
	defer st.Close()
	sch := monitor.NewScheduler(cfg, nil, st, nil)
	ctx := context.Background()
	now := time.Now().Truncate(time.Second)

	// resi-a 样本：3 在线（100/200/300ms）+ 1 离线，带出口城市/ISP
	lats := []int{100, 200, 300, 0}
	for i, lat := range lats {
		r := &model.NodeProbeResult{
			ID: fmt.Sprintf("resi-%d", i), Name: "resi-a", OriginalURL: "vless://u@2.2.2.2:443#resi-a",
			Protocol: "vless", NodeType: "residential", IsSelf: true,
			Online: lat > 0, LatencyMs: lat, ExitIP: "203.0.113.9", ExitCountry: "US",
			ExitCity: "Los Angeles", ExitISP: "ExampleISP", ExitIPType: "家宽",
			ProbeKind: model.ProbeKindHealth, TestedAt: now.Add(-time.Duration(4-i) * 2 * time.Minute),
		}
		r.EnsureNodeID()
		if err := st.SaveResult(ctx, r); err != nil {
			t.Fatalf("save resi: %v", err)
		}
	}
	// transit-a 样本 1 条在线
	tr := &model.NodeProbeResult{
		ID: "tr-0", Name: "transit-a", OriginalURL: "vless://u@1.1.1.1:443#transit-a",
		Protocol: "vless", NodeType: "transit", IsSelf: true, Online: true, LatencyMs: 50,
		ProbeKind: model.ProbeKindHealth, TestedAt: now.Add(-2 * time.Minute),
	}
	tr.EnsureNodeID()
	if err := st.SaveResult(ctx, tr); err != nil {
		t.Fatalf("save transit: %v", err)
	}

	// 事件：离线开始→结束（配对）、送中变化、出口 IP 变化
	offStart := now.Add(-20 * time.Minute)
	_ = st.SaveNodeEvent(ctx, &model.NodeEvent{NodeID: "resi-a", Name: "resi-a", EventType: "offline_start", StartedAt: offStart, FaultType: "node_down", Detail: map[string]any{"status_text": "离线"}})
	_ = st.SaveNodeEvent(ctx, &model.NodeEvent{NodeID: "resi-a", Name: "resi-a", EventType: "offline_end", StartedAt: offStart.Add(10 * time.Minute)})
	_ = st.SaveNodeEvent(ctx, &model.NodeEvent{NodeID: "resi-a", Name: "resi-a", EventType: "china_exit_change", StartedAt: now.Add(-5 * time.Minute), Detail: map[string]any{"from": false, "to": true}})
	_ = st.SaveNodeEvent(ctx, &model.NodeEvent{NodeID: "resi-a", Name: "resi-a", EventType: "exit_ip_change", StartedAt: now.Add(-4 * time.Minute), Detail: map[string]any{"from_ip": "203.0.113.1", "to_ip": "203.0.113.9"}})

	// 链结果（落地 resi-a）与剔除状态
	chainRes := &model.NodeProbeResult{
		ID: "chain-1", NodeID: "chain-a", Name: "transit-a→resi-a", Online: true, LatencyMs: 200,
		ProbeKind: model.ProbeKindChain, TestedAt: now.Add(-time.Minute),
		Segments: []model.ChainSegmentResult{
			{Name: "transit-a", Role: "transit", Online: true, LatencyMs: 80, LatencySource: "measured", TestedAt: now},
			{Name: "resi-a", Role: "landing", Online: true, LatencyMs: 120, LatencySource: "measured", TestedAt: now},
		},
	}
	if err := st.SaveChainResult(ctx, chainRes, "transit-a", "resi-a"); err != nil {
		t.Fatalf("SaveChainResult: %v", err)
	}
	removedAt := now.Add(-time.Minute)
	_ = st.SaveOfflineRateState(ctx, &store.OfflineRateStateRow{
		NodeID: "resi-a", Name: "resi-a", State: model.RuleStateRemoved, Published: false,
		StateSince: removedAt, RemovedAt: &removedAt, UpdatedAt: now,
	})
	_ = st.SaveGroupChange(ctx, &model.GroupChangeLogEntry{
		NodeID: "resi-a", Name: "resi-a", IsSelf: true, NodeKind: "residential",
		FromState: "watch", ToState: "removed", FromGroup: "us", ToGroup: "",
		Reason: model.ChangeReasonRateRemove, ChangedAt: removedAt,
	})

	server := NewAPIServer(cfg, nil, st, nil, nil, sch, nil)
	get := func(path string) map[string]any {
		req := httptest.NewRequest(http.MethodGet, path, nil)
		req.Header.Set("Authorization", "Bearer "+cfg.Server.AuthToken)
		resp, err := server.app.Test(req)
		if err != nil || resp.StatusCode != http.StatusOK {
			t.Fatalf("GET %s -> %v %v", path, resp.StatusCode, err)
		}
		var body map[string]any
		if err := json.NewDecoder(resp.Body).Decode(&body); err != nil {
			t.Fatalf("decode %s: %v", path, err)
		}
		return body
	}

	// H2/M6：scope 过滤 + 身份字段 + max/online_rate
	series := get("/api/monitor/latency-series?window=30m&scope=residential")
	list, _ := series["series"].([]any)
	if len(list) != 1 {
		t.Fatalf("scope=residential series len=%d want 1: %v", len(list), series)
	}
	s0, _ := list[0].(map[string]any)
	if s0["node_id"] != "resi-a" || s0["is_self"] != true || s0["node_type"] != "residential" || s0["last_checked"] == nil {
		t.Fatalf("series identity fields missing: %v", s0)
	}
	stats, _ := s0["stats"].(map[string]any)
	if stats["max_ms"] != float64(300) || stats["online_rate"] != 0.75 {
		t.Fatalf("stats max/online_rate wrong: %v", stats)
	}
	seriesT := get("/api/monitor/latency-series?window=30m&scope=transit")
	if l, _ := seriesT["series"].([]any); len(l) != 1 {
		t.Fatalf("scope=transit series len=%d want 1", len(l))
	}
	seriesExt := get("/api/monitor/latency-series?window=30m&scope=external")
	if l, _ := seriesExt["series"].([]any); len(l) != 0 {
		t.Fatalf("scope=external series len=%d want 0 (monitor pool is self-only)", len(l))
	}

	// M1/M2/M3：家宽详情补字段 + rule + 事件配对/拆分
	detail := get("/api/monitor/residential/records/resi-a?window=24h")
	if _, ok := detail["rule"].(map[string]any); !ok {
		t.Fatalf("detail rule missing: %v", detail["rule"])
	}
	rec, _ := detail["record"].(map[string]any)
	for _, k := range []string{"region", "protocol", "exit_city", "exit_isp", "exit_ip_type", "is_self", "current_group", "removed_at", "removed_reason", "relay_name", "chain", "last_recovered_at", "current_streak_sec", "current_streak_state"} {
		if _, ok := rec[k]; !ok {
			t.Fatalf("detail record missing field %s: %v", k, rec)
		}
	}
	if rec["exit_city"] != "Los Angeles" || rec["relay_name"] != "transit-a" || rec["removed_reason"] != model.ChangeReasonRateRemove {
		t.Fatalf("detail enriched values wrong: %v", rec)
	}
	if rec["current_group"] != "" {
		t.Fatalf("removed node current_group should be empty, got %v", rec["current_group"])
	}
	chain, _ := rec["chain"].(map[string]any)
	if chain["composite_online"] != true {
		t.Fatalf("chain composite_online wrong: %v", chain)
	}
	offEv, _ := detail["offline_events"].([]any)
	if len(offEv) != 1 {
		t.Fatalf("offline_events len=%d want 1 (paired): %v", len(offEv), offEv)
	}
	ev0, _ := offEv[0].(map[string]any)
	if ev0["duration_sec"] != float64(600) || ev0["ended_at"] == nil {
		t.Fatalf("offline event not paired: %v", ev0)
	}
	if cc, _ := detail["china_exit_changes"].([]any); len(cc) != 1 {
		t.Fatalf("china_exit_changes len=%d want 1", len(cc))
	}
	if xc, _ := detail["exit_ip_changes"].([]any); len(xc) != 1 {
		t.Fatalf("exit_ip_changes len=%d want 1", len(xc))
	}

	// M1：家宽列表同样补字段
	resiList := get("/api/monitor/residential/records")
	nodes, _ := resiList["nodes"].([]any)
	if len(nodes) != 1 {
		t.Fatalf("residential list len=%d want 1: %v", len(nodes), resiList)
	}
	n0, _ := nodes[0].(map[string]any)
	if n0["exit_city"] != "Los Angeles" || n0["relay_name"] != "transit-a" {
		t.Fatalf("residential list enriched fields wrong: %v", n0)
	}

	// M7：reveal 与非 reveal 形状一致（均带离线率字段），reveal 不脱敏
	plain := get("/api/monitor/status")
	revealed := get("/api/monitor/status?reveal=true")
	pe, _ := plain["resi-a"].(map[string]any)
	re, _ := revealed["resi-a"].(map[string]any)
	if pe == nil || re == nil {
		t.Fatalf("status entries missing: plain=%v revealed=%v", plain, revealed)
	}
	for _, k := range []string{"current_group", "config", "last_result", "last_checked"} {
		if _, ok := pe[k]; !ok {
			t.Fatalf("plain status missing %s", k)
		}
		if _, ok := re[k]; !ok {
			t.Fatalf("reveal status missing %s (shape mismatch)", k)
		}
	}
	reCfg, _ := re["config"].(map[string]any)
	peCfg, _ := pe["config"].(map[string]any)
	if reCfg["url"] == peCfg["url"] {
		t.Fatalf("reveal url should be unmasked, plain masked: %v vs %v", reCfg["url"], peCfg["url"])
	}

	// G1：反向订阅排除离线率剔除节点
	req := httptest.NewRequest(http.MethodGet, "/api/sub/self-online", nil)
	req.Header.Set("Authorization", "Bearer "+cfg.Server.AuthToken)
	resp, err := server.app.Test(req)
	if err != nil || resp.StatusCode != http.StatusOK {
		t.Fatalf("GET /api/sub/self-online -> %v %v", resp.StatusCode, err)
	}
	buf := make([]byte, 8192)
	n, _ := resp.Body.Read(buf)
	bodyText := string(buf[:n])
	if !strings.Contains(bodyText, "transit-a") {
		t.Fatalf("sub should contain transit-a: %q", bodyText)
	}
	if strings.Contains(bodyText, "resi-a") {
		t.Fatalf("sub must exclude removed resi-a: %q", bodyText)
	}
}
