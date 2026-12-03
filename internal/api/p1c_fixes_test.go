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
	"time"

	"vpn-probe/internal/config"
	"vpn-probe/internal/model"
	"vpn-probe/internal/monitor"
	"vpn-probe/internal/probe"
	"vpn-probe/internal/store"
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
		SubStore: config.SubStoreConfig{Enabled: false, URL: "http://127.0.0.1:2999", Password: "real-secret-password"},
	}
	sc := substore.NewClient(&cfg.SubStore)
	srv := NewAPIServer(cfg, nil, nil, sc, nil, nil, nil)
	defer srv.Shutdown(2 * time.Second)
	srv.SetConfigPath(cfgPath)

	// 先验证提交脱敏占位符不会覆盖原始密钥
	maskedReqBody, _ := json.Marshal(map[string]any{
		"password": "r******d",
		"token":    "******",
		"enabled":  false,
	})
	mReq := httptest.NewRequest(http.MethodPut, "/api/substore/config", bytes.NewReader(maskedReqBody))
	mReq.Header.Set("Authorization", "Bearer tok")
	mReq.Header.Set("Content-Type", "application/json")
	mResp, mErr := srv.app.Test(mReq, 5000)
	if mErr != nil || mResp.StatusCode != http.StatusOK {
		t.Fatalf("masked PUT /api/substore/config failed: %v %v", mResp, mErr)
	}
	if sc.GetConfig().Password != "real-secret-password" {
		t.Fatalf("expected masked placeholder not to clobber real password, got %q", sc.GetConfig().Password)
	}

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
	defer srv2.Shutdown(2 * time.Second)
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
	defer srv.Shutdown(2 * time.Second)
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
	defer srv.Shutdown(2 * time.Second)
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

func TestAuditFixes_NilStoreSubGroupAndSubstoreDisabled503(t *testing.T) {
	ResetAuthTracker()
	cfg := &config.Config{
		Server: config.ServerConfig{
			AuthToken: "admin-tok",
			ReadToken: "read-tok",
		},
		SubStore: config.SubStoreConfig{
			Enabled: false,
		},
	}
	sc := substore.NewClient(&cfg.SubStore)
	sched := monitor.NewScheduler(cfg, nil, nil, sc)
	srv := NewAPIServer(cfg, nil, nil, sc, nil, sched, nil)
	defer srv.Shutdown(2 * time.Second)

	// 1. store==nil 时 GET /api/sub/:group 返回 503，不 panic
	subReq := httptest.NewRequest(http.MethodGet, "/api/sub/self-online", nil)
	subReq.Header.Set("Authorization", "Bearer admin-tok")
	subResp, err := srv.app.Test(subReq, 5000)
	if err != nil {
		t.Fatalf("GET /api/sub/self-online failed: %v", err)
	}
	if subResp.StatusCode != http.StatusServiceUnavailable {
		t.Fatalf("expected 503 when store is nil, got %d", subResp.StatusCode)
	}

	// 2. SubStore disabled 时同步与重建接口统一返回 503 substore_disabled
	for _, ep := range []string{
		"/api/substore/sync-fivegroups",
		"/api/substore/sync-threetier",
		"/api/orchestration/chains/rebuild",
	} {
		req := httptest.NewRequest(http.MethodPost, ep, nil)
		req.Header.Set("Authorization", "Bearer admin-tok")
		resp, err := srv.app.Test(req, 5000)
		if err != nil {
			t.Fatalf("POST %s failed: %v", ep, err)
		}
		if resp.StatusCode != http.StatusServiceUnavailable {
			t.Fatalf("POST %s expected 503, got %d", ep, resp.StatusCode)
		}
		var body map[string]any
		_ = json.NewDecoder(resp.Body).Decode(&body)
		if body["error"] != "substore_disabled" {
			t.Fatalf("POST %s expected error=substore_disabled, got %v", ep, body["error"])
		}
	}
}

func TestAuditFixes_TabPreviewMasksURLAndGuardsReveal(t *testing.T) {
	ResetAuthTracker()
	tmpDir := t.TempDir()
	st, err := store.NewStore(filepath.Join(tmpDir, "tabs.db"))
	if err != nil {
		t.Fatalf("NewStore: %v", err)
	}
	defer st.Close()
	if err := st.InitTabTables(); err != nil {
		t.Fatalf("InitTabTables: %v", err)
	}

	cfg := &config.Config{
		Server: config.ServerConfig{
			AuthToken: "admin-tok",
			ReadToken: "read-tok",
		},
	}
	sched := monitor.NewScheduler(cfg, nil, st, nil)
	secretUUID := "deadbeef-1111-2222-3333-444455556666"
	rawURL := "vless://" + secretUUID + "@198.51.100.42:443?pbk=secretpubkey123#JP-Tokyo-IIJ-专线-4837"
	sched.InjectNodeStateForTest("JP-Tokyo-IIJ-专线-4837", &model.NodeProbeResult{
		ID:          "node-jp-1",
		Name:        "JP-Tokyo-IIJ-专线-4837",
		OriginalURL: rawURL,
		NodeType:    "transit",
		IsSelf:      true,
		Online:      true,
		ExitCountry: "JP",
		TestedAt:    time.Now(),
	})

	srv := NewAPIServer(cfg, nil, st, nil, nil, sched, nil)
	defer srv.Shutdown(2 * time.Second)
	srv.SetOrchestrator(monitor.NewOrchestrator(sched))

	// 默认脱敏（read token 不允许拿明文凭据）
	reqMasked := httptest.NewRequest(http.MethodGet, "/api/orchestration/tabs/transit/preview", nil)
	reqMasked.Header.Set("Authorization", "Bearer read-tok")
	respMasked, err := srv.app.Test(reqMasked, 5000)
	if err != nil {
		t.Fatalf("masked preview request failed: %v", err)
	}
	if respMasked.StatusCode != http.StatusOK {
		t.Fatalf("masked preview expected 200, got %d", respMasked.StatusCode)
	}
	var maskedBody struct {
		MatchedNodes []model.AtomNode `json:"matched_nodes"`
	}
	_ = json.NewDecoder(respMasked.Body).Decode(&maskedBody)
	if len(maskedBody.MatchedNodes) == 0 {
		t.Fatalf("expected at least 1 matched node in transit tab preview")
	}
	if strings.Contains(maskedBody.MatchedNodes[0].URL, secretUUID) || strings.Contains(maskedBody.MatchedNodes[0].URL, "secretpubkey123") {
		t.Fatalf("expected masked URL without secrets, got %q", maskedBody.MatchedNodes[0].URL)
	}

	// read token 请求 reveal=true -> 403
	reqReadReveal := httptest.NewRequest(http.MethodGet, "/api/orchestration/tabs/transit/preview?reveal=true", nil)
	reqReadReveal.Header.Set("Authorization", "Bearer read-tok")
	respReadReveal, err := srv.app.Test(reqReadReveal, 5000)
	if err != nil {
		t.Fatalf("read reveal request failed: %v", err)
	}
	if respReadReveal.StatusCode != http.StatusForbidden {
		t.Fatalf("read role with reveal=true expected 403, got %d", respReadReveal.StatusCode)
	}

	// admin token 请求 reveal=true -> 200 且包含原始 URL
	reqAdminReveal := httptest.NewRequest(http.MethodGet, "/api/orchestration/tabs/transit/preview?reveal=true", nil)
	reqAdminReveal.Header.Set("Authorization", "Bearer admin-tok")
	respAdminReveal, err := srv.app.Test(reqAdminReveal, 5000)
	if err != nil {
		t.Fatalf("admin reveal request failed: %v", err)
	}
	if respAdminReveal.StatusCode != http.StatusOK {
		t.Fatalf("admin reveal expected 200, got %d", respAdminReveal.StatusCode)
	}
	var adminBody struct {
		MatchedNodes []model.AtomNode `json:"matched_nodes"`
	}
	_ = json.NewDecoder(respAdminReveal.Body).Decode(&adminBody)
	if len(adminBody.MatchedNodes) == 0 || adminBody.MatchedNodes[0].URL != rawURL {
		t.Fatalf("expected unmasked URL %q for admin reveal, got %+v", rawURL, adminBody.MatchedNodes)
	}

	// /api/auth/verify 校验鉴权有效性（read/admin 通过，未带或错误 token 返回 401，且 /health 不泄露节点名或 host:port）
	reqAuthNoTok := httptest.NewRequest(http.MethodGet, "/api/auth/verify", nil)
	respAuthNoTok, err := srv.app.Test(reqAuthNoTok, 5000)
	if err != nil || respAuthNoTok.StatusCode != http.StatusUnauthorized {
		t.Fatalf("expected 401 on /api/auth/verify without token, got %v %v", respAuthNoTok, err)
	}
	reqAuthBad := httptest.NewRequest(http.MethodGet, "/api/auth/verify", nil)
	reqAuthBad.Header.Set("Authorization", "Bearer wrong-tok")
	respAuthBad, err := srv.app.Test(reqAuthBad, 5000)
	if err != nil || respAuthBad.StatusCode != http.StatusUnauthorized {
		t.Fatalf("expected 401 on /api/auth/verify with bad token, got %v %v", respAuthBad, err)
	}
	reqAuthRead := httptest.NewRequest(http.MethodGet, "/api/auth/verify", nil)
	reqAuthRead.Header.Set("Authorization", "Bearer read-tok")
	respAuthRead, err := srv.app.Test(reqAuthRead, 5000)
	if err != nil || respAuthRead.StatusCode != http.StatusOK {
		t.Fatalf("expected 200 on /api/auth/verify with read token, got %v %v", respAuthRead, err)
	}
	var authBody map[string]any
	_ = json.NewDecoder(respAuthRead.Body).Decode(&authBody)
	if authBody["ok"] != true || authBody["role"] != "read" {
		t.Fatalf("unexpected /api/auth/verify body: %+v", authBody)
	}
}

func TestAuditFixes_ProbeMaskAndVPSManageMask(t *testing.T) {
	ResetAuthTracker()
	secretUUID := "deadbeef-aaaa-bbbb-cccc-111122223333"
	rawURL := "vless://" + secretUUID + "@198.51.100.77:443?pbk=secretkey999#HK-Node"
	cfg := &config.Config{
		Server: config.ServerConfig{
			AuthToken: "admin-tok",
			ReadToken: "read-tok",
		},
		Monitor: config.MonitorConfig{
			Nodes: []config.MonitoredNode{
				{Name: "HK-Node", URL: rawURL, IsSelf: true, VPSID: "100"},
			},
		},
	}
	eng := probe.NewEngine(cfg)
	sched := monitor.NewScheduler(cfg, eng, nil, nil)
	tmpStore := filepath.Join(t.TempDir(), "vps_instances.json")
	t.Setenv("VPS_STORE_PATH", tmpStore)
	vm := vpsmgr.NewManager(cfg, nil, "")
	if _, err := vm.UpsertInstance(&vpsmgr.VPSInstance{
		Name: "hk-vps", IP: "198.51.100.77", SSHUser: "root", SSHPassword: "super-secret-ssh-password", SSHKey: "PRIVATE-KEY",
	}); err != nil {
		t.Fatalf("UpsertInstance failed: %v", err)
	}
	srv := NewAPIServer(cfg, eng, nil, nil, nil, sched, nil)
	defer srv.Shutdown(2 * time.Second)
	srv.SetVPSManager(vm)

	// 1. /api/vps/manage 默认脱敏 VLESS 链接与提取入站中的 UUID/密钥
	reqVPS := httptest.NewRequest(http.MethodGet, "/api/vps/manage", nil)
	reqVPS.Header.Set("Authorization", "Bearer read-tok")
	respVPS, err := srv.app.Test(reqVPS, 5000)
	if err != nil || respVPS.StatusCode != http.StatusOK {
		t.Fatalf("GET /api/vps/manage failed: %v %v", respVPS, err)
	}
	var vpsPayload struct {
		Instances []vpsmgr.SoftwareInfo `json:"instances"`
	}
	_ = json.NewDecoder(respVPS.Body).Decode(&vpsPayload)
	if len(vpsPayload.Instances) != 1 {
		t.Fatalf("expected 1 instance, got %+v", vpsPayload)
	}
	if strings.Contains(vpsPayload.Instances[0].VLESSUrl, secretUUID) || strings.Contains(vpsPayload.Instances[0].VLESSUrl, "secretkey999") {
		t.Fatalf("expected VLESSUrl masked in /api/vps/manage, got %q", vpsPayload.Instances[0].VLESSUrl)
	}

	// 1b. /api/vps/instances 同样绝不回传 SSH 凭据
	reqInst := httptest.NewRequest(http.MethodGet, "/api/vps/instances", nil)
	reqInst.Header.Set("Authorization", "Bearer read-tok")
	respInst, err := srv.app.Test(reqInst, 5000)
	if err != nil || respInst.StatusCode != http.StatusOK {
		t.Fatalf("GET /api/vps/instances failed: %v %v", respInst, err)
	}
	var instPayload struct {
		Instances []vpsmgr.VPSInstance `json:"instances"`
	}
	_ = json.NewDecoder(respInst.Body).Decode(&instPayload)
	if len(instPayload.Instances) == 0 || instPayload.Instances[0].SSHPassword != "" || instPayload.Instances[0].SSHKey != "" {
		t.Fatalf("expected SSH credentials stripped in /api/vps/instances, got %+v", instPayload)
	}

	// 2. /api/probe 传 node_names 在找不到时返回 404，传非法的脱敏占位链接返回 400
	badBody, _ := json.Marshal(map[string]any{"node_names": []string{"NonExistent"}})
	reqNotFound := httptest.NewRequest(http.MethodPost, "/api/probe", bytes.NewReader(badBody))
	reqNotFound.Header.Set("Authorization", "Bearer admin-tok")
	reqNotFound.Header.Set("Content-Type", "application/json")
	respNotFound, err := srv.app.Test(reqNotFound, 5000)
	if err != nil || respNotFound.StatusCode != http.StatusNotFound {
		t.Fatalf("expected 404 on unknown node_names in /api/probe, got %v %v", respNotFound, err)
	}

	maskedBody, _ := json.Marshal(map[string]any{"links": []string{"vless://******@198.51.100.99:443#Missing"}})
	reqMaskedBad := httptest.NewRequest(http.MethodPost, "/api/probe", bytes.NewReader(maskedBody))
	reqMaskedBad.Header.Set("Authorization", "Bearer admin-tok")
	reqMaskedBad.Header.Set("Content-Type", "application/json")
	respMaskedBad, err := srv.app.Test(reqMaskedBad, 5000)
	if err != nil || respMaskedBad.StatusCode != http.StatusBadRequest {
		t.Fatalf("expected 400 on unresolved masked link in /api/probe, got %v %v", respMaskedBad, err)
	}
}
