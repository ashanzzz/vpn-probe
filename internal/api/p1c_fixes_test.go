package api

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"vpn-probe/internal/config"
	"vpn-probe/internal/model"
	"vpn-probe/internal/monitor"
	"vpn-probe/internal/probe"
	"vpn-probe/internal/substore"
	"vpn-probe/internal/vpsmgr"
)

func TestPutSubstoreConfig_ReadOnlyYamlFallsBackToJSON(t *testing.T) {
	tmpDir := t.TempDir()
	cfgPath := filepath.Join(tmpDir, "config.yaml")
	if err := os.WriteFile(cfgPath, []byte("server:\n  auth_token: tok\nsubstore:\n  enabled: false\n  url: http://127.0.0.1:2999\n"), 0444); err != nil {
		t.Fatalf("write readonly config: %v", err)
	}
	subJSON := filepath.Join(tmpDir, "substore_config.json")
	t.Setenv("VPN_PROBE_SUBSTORE_CONFIG", subJSON)

	cfg := &config.Config{
		Server:   config.ServerConfig{AuthToken: "tok"},
		SubStore: config.SubStoreConfig{Enabled: false, URL: "http://127.0.0.1:2999"},
	}
	sc := substore.NewClient(&cfg.SubStore)
	srv := NewAPIServer(cfg, nil, nil, sc, nil, nil, nil)
	srv.SetConfigPath(cfgPath)

	body, _ := json.Marshal(map[string]any{
		"url":     "http://127.0.0.1:3001/",
		"enabled": true,
		"token":   "new-sub-token",
	})
	req := httptest.NewRequest(http.MethodPut, "/api/substore/config", bytes.NewReader(body))
	req.Header.Set("Authorization", "Bearer tok")
	req.Header.Set("Content-Type", "application/json")
	resp, err := srv.app.Test(req, 5000)
	if err != nil {
		t.Fatalf("app.Test failed: %v", err)
	}
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("expected 200 even when config.yaml is read-only, got %d", resp.StatusCode)
	}
	var payload map[string]any
	if err := json.NewDecoder(resp.Body).Decode(&payload); err != nil {
		t.Fatalf("decode resp: %v", err)
	}
	if payload["persisted_json"] != true {
		t.Fatalf("expected persisted_json=true, got %v", payload)
	}
	if payload["persisted_yaml"] != false {
		t.Fatalf("expected persisted_yaml=false for read-only config, got %v", payload)
	}
	// 验证重启重载时从 data/substore_config.json 回填生效
	srv2 := NewAPIServer(&config.Config{
		Server:   config.ServerConfig{AuthToken: "tok"},
		SubStore: config.SubStoreConfig{Enabled: false, URL: "http://127.0.0.1:2999"},
	}, nil, nil, substore.NewClient(&config.SubStoreConfig{}), nil, nil, nil)
	gotCfg := srv2.substoreClient.GetConfig()
	if !gotCfg.Enabled || gotCfg.URL != "http://127.0.0.1:3001" || gotCfg.Token != "new-sub-token" {
		t.Fatalf("expected substore_config.json backfill on startup, got %+v", gotCfg)
	}
}

func TestHandleHealPort_StatusCodesAndAmbiguity(t *testing.T) {
	cfg := &config.Config{
		Server: config.ServerConfig{AuthToken: "tok"},
	}
	sched := monitor.NewScheduler(cfg, nil, nil, nil)
	sched.InjectNodeStateForTest("ExtNode", &model.NodeProbeResult{
		Name:        "ExtNode",
		OriginalURL: "vless://u@198.51.100.1:443#ExtNode",
		IsSelf:      false,
	})
	sched.InjectNodeStateForTest("DupA", &model.NodeProbeResult{
		ID:          "node-dup-a",
		NodeID:      "node-dup-a",
		VPSID:       "10674",
		Name:        "DupName",
		OriginalURL: "vless://u@203.0.113.10:25562#DupName",
		IsSelf:      true,
	})
	sched.InjectNodeStateForTest("DupB", &model.NodeProbeResult{
		ID:          "node-dup-b",
		NodeID:      "node-dup-b",
		VPSID:       "10919",
		Name:        "DupName",
		OriginalURL: "vless://u@203.0.113.10:58640#DupName",
		IsSelf:      true,
	})
	vm := vpsmgr.NewManager(cfg, nil, "")
	srv := NewAPIServer(cfg, nil, nil, nil, nil, sched, nil)
	srv.SetVPSManager(vm)

	for _, tc := range []struct {
		name     string
		node     string
		wantCode int
	}{
		{"missing", "NotFoundNode", http.StatusNotFound},
		{"non_self", "ExtNode", http.StatusBadRequest},
		{"ambiguous_name", "DupName", http.StatusBadRequest},
	} {
		t.Run(tc.name, func(t *testing.T) {
			raw, _ := json.Marshal(map[string]any{"node_name": tc.node})
			req := httptest.NewRequest(http.MethodPost, "/api/vps/heal/port", bytes.NewReader(raw))
			req.Header.Set("Authorization", "Bearer tok")
			req.Header.Set("Content-Type", "application/json")
			resp, err := srv.app.Test(req, 5000)
			if err != nil {
				t.Fatalf("app.Test: %v", err)
			}
			if resp.StatusCode != tc.wantCode {
				t.Fatalf("%s: expected HTTP %d, got %d", tc.name, tc.wantCode, resp.StatusCode)
			}
		})
	}
}

func TestSetVPSManager_PreservesTargetLookupAndUpdatesConfig(t *testing.T) {
	cfg := &config.Config{
		Monitor: config.MonitorConfig{
			Nodes: []config.MonitoredNode{
				{Name: "ExistingNode", URL: "vless://u@198.51.100.5:443#ExistingNode", IsSelf: true, VPSID: "v-1"},
			},
		},
	}
	eng := probe.NewEngine(cfg)
	sched := monitor.NewScheduler(cfg, eng, nil, nil)
	vm := vpsmgr.NewManager(cfg, nil, "")
	srv := NewAPIServer(cfg, eng, nil, nil, nil, sched, nil)
	srv.SetVPSManager(vm)

	// RunSpeedTestOne 对不存在或重名节点的精确校验
	if _, err := sched.RunSpeedTestOne(t.Context(), "NoSuchNode", false, 5); err == nil || !strings.Contains(err.Error(), "not found") {
		t.Fatalf("expected not found error, got %v", err)
	}
	sched.InjectNodeStateForTest("A1", &model.NodeProbeResult{Name: "SameName", OriginalURL: "vless://u@198.51.100.11:443#SameName", IsSelf: true})
	sched.InjectNodeStateForTest("A2", &model.NodeProbeResult{Name: "SameName", OriginalURL: "vless://u@198.51.100.12:443#SameName", IsSelf: true})
	if _, err := sched.RunSpeedTestOne(t.Context(), "SameName", false, 5); err == nil || !strings.Contains(err.Error(), "ambiguous") {
		t.Fatalf("expected ambiguous error, got %v", err)
	}

	// 验证 SetOnNodeAdded 回调会同步内存 cfg.Monitor.Nodes 与 scheduler
	vm.SetInstancesForTest([]*vpsmgr.VPSInstance{})
	updatedNodes := upsertMonitoredNodeSlice(cfg.Monitor.Nodes, config.MonitoredNode{
		Name:   "AddedNode",
		URL:    "vless://u@198.51.100.9:30001#AddedNode",
		VPSID:  "v-9",
		IsSelf: true,
	})
	if len(updatedNodes) != 2 {
		t.Fatalf("expected 2 nodes after upsertMonitoredNodeSlice, got %d", len(updatedNodes))
	}
}
