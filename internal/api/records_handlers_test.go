package api

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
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
	"vpn-probe/internal/substore"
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

func TestResidentialRecords_PlaceholderOverriddenAndNoZeroTimestamp(t *testing.T) {
	ResetAuthTracker()
	cfg := &config.Config{Server: config.ServerConfig{AuthToken: "admin-token-123"}}
	cfg.Monitor.OfflineRate = config.DefaultOfflineRateConfig()
	cfg.Monitor.ResidentialSource.CachePath = filepath.Join(t.TempDir(), "resi-cache.json")
	cfg.Monitor.ResidentialNodes = []config.MonitoredNode{
		{Name: "US-RESI-REAL", URL: "socks5://u:p@203.0.113.10:1001#US-RESI-REAL", IsSelf: true},
		{Name: "US-RESI-UNPROBED", URL: "socks5://u:p@203.0.113.11:1002#US-RESI-UNPROBED", IsSelf: true},
	}

	st, err := store.NewStore(filepath.Join(t.TempDir(), "test.db"))
	if err != nil {
		t.Fatalf("store: %v", err)
	}
	defer st.Close()
	sch := monitor.NewScheduler(cfg, nil, st, nil)

	now := time.Now().Truncate(time.Second)
	// 为 US-RESI-REAL 写入真实历史样本（在 24h 内为 12h 前，以测试 window=6h 的详情降级）
	realTestedAt := now.Add(-12 * time.Hour)
	realRec := &model.NodeProbeResult{
		ID:          "real-1",
		Name:        "US-RESI-REAL",
		OriginalURL: "socks5://u:p@203.0.113.10:1001#US-RESI-REAL",
		Protocol:    "socks5",
		NodeType:    "residential",
		IsSelf:      true,
		Online:      true,
		LatencyMs:   218,
		ExitIP:      "203.0.113.10",
		ExitCountry: "US",
		ProbeKind:   model.ProbeKindHealth,
		TestedAt:    realTestedAt,
	}
	realRec.EnsureNodeID()
	if err := st.SaveResult(context.Background(), realRec); err != nil {
		t.Fatalf("save real rec: %v", err)
	}

	// 新建 server（传入真实 substore.Client 以覆盖 SubStore 禁用态与快照路径），
	// 此时调度器中节点 LastResult 均处于刚启动/待巡检状态（Online=false, LatencyMs=0, TestedAt=zero），
	// 但 SQLite 中已经存在真实样本 US-RESI-REAL，且 US-RESI-UNPROBED 从未探测。
	sc := substore.NewClient(&cfg.SubStore)
	server := NewAPIServer(cfg, nil, st, sc, nil, sch, nil)
	server.SetSnapshotManager(substore.NewSnapshotManager(sc, t.TempDir()))

	req := httptest.NewRequest(http.MethodGet, "/api/monitor/residential/records", nil)
	req.Header.Set("Authorization", "Bearer admin-token-123")
	resp, err := server.app.Test(req)
	if err != nil || resp.StatusCode != http.StatusOK {
		t.Fatalf("GET /api/monitor/residential/records -> %v %v", resp.StatusCode, err)
	}
	rawBytes, _ := io.ReadAll(resp.Body)
	if strings.Contains(string(rawBytes), "0001-01-01") {
		t.Fatalf("response must never expose zero time 0001-01-01: %s", string(rawBytes))
	}

	var listBody map[string]any
	if err := json.Unmarshal(rawBytes, &listBody); err != nil {
		t.Fatalf("decode list: %v", err)
	}
	nodes, _ := listBody["nodes"].([]any)
	if len(nodes) != 2 {
		t.Fatalf("expected 2 nodes, got %d: %s", len(nodes), string(rawBytes))
	}
	byName := map[string]map[string]any{}
	for _, rawN := range nodes {
		m, _ := rawN.(map[string]any)
		if name, _ := m["name"].(string); name != "" {
			byName[name] = m
		}
	}

	realItem := byName["US-RESI-REAL"]
	if realItem == nil {
		t.Fatalf("missing US-RESI-REAL in %v", byName)
	}
	if realItem["online"] != true || realItem["latency_ms"] != float64(218) || realItem["exit_ip"] != "203.0.113.10" {
		t.Fatalf("top-level summary must prefer latest real sample over placeholder: %+v", realItem)
	}
	if realItem["last_tested_at"] == nil {
		t.Fatalf("expected non-nil last_tested_at for US-RESI-REAL: %+v", realItem)
	}

	unprobedItem := byName["US-RESI-UNPROBED"]
	if unprobedItem == nil {
		t.Fatalf("missing US-RESI-UNPROBED in %v", byName)
	}
	if unprobedItem["online"] != false || unprobedItem["protocol"] != "socks5" {
		t.Fatalf("unprobed placeholder unexpected: %+v", unprobedItem)
	}
	if _, hasTested := unprobedItem["last_tested_at"]; hasTested && unprobedItem["last_tested_at"] != nil {
		t.Fatalf("unprobed node must not have last_tested_at: %v", unprobedItem["last_tested_at"])
	}

	// 验证 window=6h 时虽然窗口内无样本，详情仍可从历史 probe_records 拿到最新真实状态
	nodeID, _ := realItem["node_id"].(string)
	dReq := httptest.NewRequest(http.MethodGet, "/api/monitor/residential/records/"+nodeID+"?window=6h", nil)
	dReq.Header.Set("Authorization", "Bearer admin-token-123")
	dResp, err := server.app.Test(dReq)
	if err != nil || dResp.StatusCode != http.StatusOK {
		t.Fatalf("GET detail -> %v %v", dResp.StatusCode, err)
	}
	dBytes, _ := io.ReadAll(dResp.Body)
	if strings.Contains(string(dBytes), "0001-01-01") {
		t.Fatalf("detail response must never expose 0001-01-01: %s", string(dBytes))
	}
	var detailBody map[string]any
	if err := json.Unmarshal(dBytes, &detailBody); err != nil {
		t.Fatalf("decode detail: %v", err)
	}
	rec, _ := detailBody["record"].(map[string]any)
	if rec["online"] != true || rec["latency_ms"] != float64(218) || rec["exit_ip"] != "203.0.113.10" {
		t.Fatalf("detail empty-window fallback failed: %+v", rec)
	}

	// 验证禁用 SubStore 时 shares 与 scripts 与 manifest 及 warmup 一致返回 503 substore_disabled
	for _, ep := range []string{"/api/substore/manifest", "/api/substore/shares", "/api/substore/scripts"} {
		sReq := httptest.NewRequest(http.MethodGet, ep, nil)
		sReq.Header.Set("Authorization", "Bearer admin-token-123")
		sResp, sErr := server.app.Test(sReq)
		if sErr != nil {
			t.Fatalf("GET %s error: %v", ep, sErr)
		}
		if sResp.StatusCode != http.StatusServiceUnavailable {
			t.Fatalf("GET %s status = %d, want 503 when substore disabled", ep, sResp.StatusCode)
		}
	}
	mReq := httptest.NewRequest(http.MethodGet, "/api/substore/mode", nil)
	mReq.Header.Set("Authorization", "Bearer admin-token-123")
	mResp, mErr := server.app.Test(mReq)
	if mErr != nil || mResp.StatusCode != http.StatusOK {
		t.Fatalf("GET /api/substore/mode -> %v %v", mResp, mErr)
	}
	var mBody map[string]any
	if err := json.NewDecoder(mResp.Body).Decode(&mBody); err != nil {
		t.Fatalf("decode mode: %v", err)
	}
	if mBody["enabled"] != false {
		t.Fatalf("expected mode.enabled=false when substore disabled, got %+v", mBody)
	}
	wReq := httptest.NewRequest(http.MethodPost, "/api/sub/snapshot/warmup", strings.NewReader(`{"files":["Q"]}`))
	wReq.Header.Set("Authorization", "Bearer admin-token-123")
	wReq.Header.Set("Content-Type", "application/json")
	wResp, wErr := server.app.Test(wReq)
	if wErr != nil || wResp.StatusCode != http.StatusServiceUnavailable {
		t.Fatalf("POST /api/sub/snapshot/warmup -> %v %v, want 503", wResp, wErr)
	}
}
