package api

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"testing"
	"time"

	"vpn-probe/internal/config"
	"vpn-probe/internal/model"
	"vpn-probe/internal/monitor"
	"vpn-probe/internal/substore"
)

func TestVerifyEndpoint_ResidentialAware(t *testing.T) {
	ResetAuthTracker()
	cleanupDomains := substore.SetShareDomainsForTest(nil)
	defer cleanupDomains()
	tmpDir := t.TempDir()
	t.Setenv("VPN_PROBE_POLICY_STATE", tmpDir+"/policy_sync_state.json")
	t.Setenv("VPN_PROBE_PUBLISH_JOBS", tmpDir+"/publish_jobs.json")
	t.Setenv("VPN_PROBE_SNAPSHOT_DIR", tmpDir+"/snapshots")

	// 1. Mock SubStore Server: 返回合法订阅与策略组
	mockSubStore := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"status": "success",
			"data": []map[string]any{
				{
					"name":    "ashan",
					"content": "vless://transit@1.1.1.1:443#Transit\nsocks5://user:pass@167.104.167.151:40981#Resi01",
				},
			},
		})
	}))
	defer mockSubStore.Close()

	cfg := &config.Config{
		Monitor: config.MonitorConfig{
			ResidentialSource: config.ResidentialSourceConfig{
				CachePath: filepath.Join(t.TempDir(), "residential_nodes.json"),
			},
		},
		Server: config.ServerConfig{
			AuthToken: "admin-token-123",
		},
		SubStore: config.SubStoreConfig{
			Enabled: true,
			URL:     mockSubStore.URL,
		},
	}

	sc := substore.NewClient(&cfg.SubStore)
	sch := monitor.NewScheduler(cfg, nil, nil, sc)

	// 注入 1 个在线骨干专线节点 + 1 个国内阻断但海外隧道畅通的住宅家宽节点
	now := time.Now()
	transitResult := &model.NodeProbeResult{
		ID:          "transit-1",
		Name:        "JP-Tokyo-Transit",
		OriginalURL: "vless://transit@1.1.1.1:443#Transit",
		NodeType:    "transit",
		IsSelf:      true,
		Online:      true,
		LatencyMs:   100,
		TestedAt:    now,
	}

	resiResult := &model.NodeProbeResult{
		ID:          "resi-1",
		Name:        "LZ-JP-Resi-01",
		OriginalURL: "socks5://user:pass@167.104.167.151:40981#Resi01",
		NodeType:    "residential",
		IsSelf:      true,
		Online:      false, // 国内直连被墙，但海外隧道通
		LatencyMs:   0,
		TestedAt:    now,
		Diagnostic: &model.DiagnosticInfo{
			FaultType:       model.FaultResidentialDirectBlocked,
			StatusText:      "【仅境外通】国内直连受阻/需经自建专线链式中继",
			AbroadReachable: true,
			ActionType:      "CHAIN_VIA_TRANSIT",
		},
	}

	sch.InjectNodeStateForTest("JP-Tokyo-Transit", transitResult)
	sch.InjectNodeStateForTest("LZ-JP-Resi-01", resiResult)

	server := NewAPIServer(cfg, nil, nil, sc, nil, sch, nil)
	defer server.Shutdown(2 * time.Second)
	app := server.app

	// 请求 /api/substore/verify?file=ashan
	req := httptest.NewRequest("GET", "/api/substore/verify?file=ashan", nil)
	req.Header.Set("Authorization", "Bearer admin-token-123")

	resp, err := app.Test(req, 5000)
	if err != nil {
		t.Fatalf("request failed: %v", err)
	}
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("expected 200 OK, got %d", resp.StatusCode)
	}

	var res map[string]any
	if err := json.NewDecoder(resp.Body).Decode(&res); err != nil {
		t.Fatalf("decode failed: %v", err)
	}

	// 验证自建节点健康判定：住宅家宽境外隧道正常时，必须判定整体自建节点健康！
	healthy, _ := res["self_nodes_healthy"].(bool)
	if !healthy {
		t.Errorf("expected self_nodes_healthy to be true for healthy chained residential nodes, got false")
	}

	chainedCount, _ := res["self_nodes_residential_chained"].(float64)
	if chainedCount != 1 {
		t.Errorf("expected self_nodes_residential_chained == 1, got %v", chainedCount)
	}

	onlineCount, _ := res["self_nodes_online"].(float64)
	if onlineCount != 1 {
		t.Errorf("expected self_nodes_online == 1, got %v", onlineCount)
	}

	// 模拟家宽节点中转端口通但家庭端反向隧道断开 (AbroadReachable=true 但 FaultType=FaultResidentialTunnelOffline)
	resiResult.Diagnostic.AbroadReachable = true
	resiResult.Diagnostic.FaultType = model.FaultResidentialTunnelOffline
	sch.InjectNodeStateForTest("LZ-JP-Resi-01", resiResult)

	reqTunnelDown := httptest.NewRequest("GET", "/api/substore/verify?file=ashan", nil)
	reqTunnelDown.Header.Set("Authorization", "Bearer admin-token-123")
	respTunnelDown, _ := app.Test(reqTunnelDown, 5000)
	var resTunnelDown map[string]any
	_ = json.NewDecoder(respTunnelDown.Body).Decode(&resTunnelDown)

	healthyTunnelDown, _ := resTunnelDown["self_nodes_healthy"].(bool)
	if healthyTunnelDown {
		t.Errorf("expected self_nodes_healthy to be false when residential home tunnel is offline even if relay port is open, got true")
	}

	// 模拟家宽节点彻底故障 (机器离线且海外隧道断)
	resiResult.Diagnostic.AbroadReachable = false
	resiResult.Diagnostic.FaultType = model.FaultMachineDown
	sch.InjectNodeStateForTest("LZ-JP-Resi-01", resiResult)

	req2 := httptest.NewRequest("GET", "/api/substore/verify?file=ashan", nil)
	req2.Header.Set("Authorization", "Bearer admin-token-123")
	resp2, _ := app.Test(req2, 5000)
	var res2 map[string]any
	_ = json.NewDecoder(resp2.Body).Decode(&res2)

	healthy2, _ := res2["self_nodes_healthy"].(bool)
	if healthy2 {
		t.Errorf("expected self_nodes_healthy to be false when residential node tunnel is down, got true")
	}
}

func TestVerifyEndpoint_ResidentialFallbackNameMatch(t *testing.T) {
	ResetAuthTracker()
	cleanupDomains := substore.SetShareDomainsForTest(nil)
	defer cleanupDomains()
	tmpDir := t.TempDir()
	t.Setenv("VPN_PROBE_POLICY_STATE", tmpDir+"/policy_sync_state.json")
	t.Setenv("VPN_PROBE_PUBLISH_JOBS", tmpDir+"/publish_jobs.json")
	t.Setenv("VPN_PROBE_SNAPSHOT_DIR", tmpDir+"/snapshots")

	mockSubStore := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"status": "success",
			"data": []map[string]any{
				{
					"name":    "ashan",
					"content": "socks5://user:pass@167.104.167.151:40981#LZ-US-Pavlov-家宽-01",
				},
			},
		})
	}))
	defer mockSubStore.Close()

	cfg := &config.Config{
		Monitor: config.MonitorConfig{
			ResidentialSource: config.ResidentialSourceConfig{
				CachePath: filepath.Join(t.TempDir(), "residential_nodes.json"),
			},
		},
		Server: config.ServerConfig{
			AuthToken: "admin-token-123",
		},
		SubStore: config.SubStoreConfig{
			Enabled: true,
			URL:     mockSubStore.URL,
		},
	}

	sc := substore.NewClient(&cfg.SubStore)
	sch := monitor.NewScheduler(cfg, nil, nil, sc)

	now := time.Now()
	// 模拟冷启动或历史数据中 NodeType 为空，但名称带“家宽”且海外隧道畅通
	resiResult := &model.NodeProbeResult{
		ID:          "resi-fallback-1",
		Name:        "LZ-US-Pavlov-家宽-01",
		OriginalURL: "socks5://user:pass@167.104.167.151:40981#LZ-US-Pavlov-家宽-01",
		NodeType:    "", // 无显式标记
		Protocol:    "socks5",
		IsSelf:      true,
		Online:      false,
		TestedAt:    now,
		Diagnostic: &model.DiagnosticInfo{
			FaultType:       model.FaultResidentialDirectBlocked,
			AbroadReachable: true,
			ActionType:      "CHAIN_VIA_TRANSIT",
		},
	}

	sch.InjectNodeStateForTest("LZ-US-Pavlov-家宽-01", resiResult)

	server := NewAPIServer(cfg, nil, nil, sc, nil, sch, nil)
	defer server.Shutdown(2 * time.Second)
	app := server.app

	req := httptest.NewRequest("GET", "/api/substore/verify?file=ashan", nil)
	req.Header.Set("Authorization", "Bearer admin-token-123")

	resp, err := app.Test(req, 5000)
	if err != nil {
		t.Fatalf("request failed: %v", err)
	}
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("expected 200 OK, got %d", resp.StatusCode)
	}

	var res map[string]any
	if err := json.NewDecoder(resp.Body).Decode(&res); err != nil {
		t.Fatalf("decode failed: %v", err)
	}

	healthy, _ := res["self_nodes_healthy"].(bool)
	if !healthy {
		t.Errorf("expected self_nodes_healthy to be true via fallback name matching, got false")
	}

	chainedCount, _ := res["self_nodes_residential_chained"].(float64)
	if chainedCount != 1 {
		t.Errorf("expected self_nodes_residential_chained == 1, got %v", chainedCount)
	}
}

func TestAuditEndpoint_UsesSnapshotFirstAndSupportsLiveOverride(t *testing.T) {
	ResetAuthTracker()
	cleanupDomains := substore.SetShareDomainsForTest(nil)
	defer cleanupDomains()
	tmpDir := t.TempDir()
	t.Setenv("VPN_PROBE_POLICY_STATE", tmpDir+"/policy_sync_state.json")
	t.Setenv("VPN_PROBE_PUBLISH_JOBS", tmpDir+"/publish_jobs.json")
	t.Setenv("VPN_PROBE_SNAPSHOT_DIR", tmpDir+"/snapshots")

	liveHits := 0
	mockSubStore := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		liveHits++
		w.Header().Set("Content-Type", "application/x-yaml")
		_, _ = w.Write([]byte("proxies:\n  - name: N1\n    type: vless\nproxy-groups:\n  - name: G1\n    type: select\n    proxies: [N1]\n"))
	}))
	defer mockSubStore.Close()

	cfg := &config.Config{
		Monitor:  config.MonitorConfig{ResidentialSource: config.ResidentialSourceConfig{CachePath: tmpDir + "/resi.json"}},
		Server:   config.ServerConfig{AuthToken: "admin-token-123"},
		SubStore: config.SubStoreConfig{Enabled: true, URL: mockSubStore.URL},
	}
	sc := substore.NewClient(&cfg.SubStore)
	sch := monitor.NewScheduler(cfg, nil, nil, sc)
	server := NewAPIServer(cfg, nil, nil, sc, nil, sch, nil)
	defer server.Shutdown(2 * time.Second)

	// Pre-bake snapshot once so cached audit avoids hitting live Sub-Store
	if _, err := server.snapshotMgr.WarmupOne(t.Context(), "Q"); err != nil {
		t.Fatalf("warmup failed: %v", err)
	}
	hitsBefore := liveHits

	reqCached := httptest.NewRequest("GET", "/api/substore/audit?file=Q", nil)
	reqCached.Header.Set("Authorization", "Bearer admin-token-123")
	respCached, err := server.app.Test(reqCached, 5000)
	if err != nil || respCached.StatusCode != http.StatusOK {
		t.Fatalf("cached audit failed: resp=%v err=%v", respCached, err)
	}
	if liveHits != hitsBefore {
		t.Fatalf("expected /api/substore/audit to use snapshot without live SubStore hit (before=%d after=%d)", hitsBefore, liveHits)
	}

	reqLive := httptest.NewRequest("GET", "/api/substore/audit?file=Q&live=true", nil)
	reqLive.Header.Set("Authorization", "Bearer admin-token-123")
	respLive, err := server.app.Test(reqLive, 5000)
	if err != nil || respLive.StatusCode != http.StatusOK {
		t.Fatalf("live audit failed: resp=%v err=%v", respLive, err)
	}
	if liveHits != hitsBefore+1 {
		t.Fatalf("expected ?live=true to query live SubStore (want %d hits, got %d)", hitsBefore+1, liveHits)
	}
}
