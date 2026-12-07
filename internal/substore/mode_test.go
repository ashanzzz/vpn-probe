package substore

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"vpn-probe/internal/config"
)

func TestAuditFileGroups(t *testing.T) {
	sampleYAML := `
proxies:
  - name: 节点1
    type: ss
  - name: 节点2
    type: vless

proxy-groups:
  - name: 代理组A
    type: select
    proxies:
      - 节点1
      - 节点2
      - DIRECT
  - name: 代理组B
    type: select
    proxies:
      - 节点1
      - 不存在的节点
`

	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/x-yaml")
		w.Write([]byte(sampleYAML))
	}))
	defer ts.Close()

	client := NewClient(&config.SubStoreConfig{
		Enabled: true,
		URL:     ts.URL,
	})

	audit, err := client.AuditFileGroups(context.Background(), "test-file")
	if err != nil {
		t.Fatalf("AuditFileGroups failed: %v", err)
	}

	if audit.TotalProxies != 2 {
		t.Errorf("expected 2 proxies, got %d", audit.TotalProxies)
	}
	if audit.Valid {
		t.Errorf("expected Valid=false due to dangling node, got true")
	}
	if len(audit.DanglingReferences["代理组B"]) != 1 || audit.DanglingReferences["代理组B"][0] != "不存在的节点" {
		t.Errorf("expected '不存在的节点' in dangling, got %v", audit.DanglingReferences)
	}
	if len(audit.DanglingReferences["代理组A"]) != 0 {
		t.Errorf("expected 0 dangling in 代理组A, got %v", audit.DanglingReferences["代理组A"])
	}
}

func TestModePersistence(t *testing.T) {
	tmpDir := t.TempDir()
	origModeFile := modeFile
	modeFile = filepath.Join(tmpDir, "substore_mode.json")
	defer func() { modeFile = origModeFile }()

	client := NewClient(&config.SubStoreConfig{
		Enabled: false,
	})

	// Default when file does not exist
	if m := client.GetCurrentMode(); m != ModeExternalAndSelf {
		t.Errorf("expected default ModeExternalAndSelf, got %s", m)
	}

	// Write mock mode
	state := ModeState{
		CurrentMode: ModeSelfOnly,
		UpdatedAt:   "2026-11-21T09:00:00Z",
	}
	data := `{"current_mode": "self", "updated_at": "2026-11-21T09:00:00Z"}`
	_ = os.WriteFile(modeFile, []byte(data), 0644)

	if m := client.GetCurrentMode(); m != ModeSelfOnly {
		t.Errorf("expected ModeSelfOnly, got %s", m)
	}
	_ = state
}

func TestDynamicExternalSourcesAndModes(t *testing.T) {
	tmpDir := t.TempDir()
	restore := SetExternalSourcesFileForTest(filepath.Join(tmpDir, "external_sources.json"))
	defer restore()

	client := NewClient(&config.SubStoreConfig{
		Enabled:         true,
		ExternalSources: []string{"DefaultAirport"},
	})

	// 1. 默认取配置中的 ExternalSources
	sources := client.GetExternalSources()
	if len(sources) != 1 || sources[0] != "DefaultAirport" {
		t.Fatalf("expected ['DefaultAirport'], got %v", sources)
	}

	// 2. 动态设置 external_sources
	newSources := []string{"AirportA", "AirportB"}
	if err := client.SetExternalSources(newSources); err != nil {
		t.Fatalf("SetExternalSources failed: %v", err)
	}

	sources = client.GetExternalSources()
	if len(sources) != 2 || sources[0] != "AirportA" || sources[1] != "AirportB" {
		t.Fatalf("expected ['AirportA', 'AirportB'], got %v", sources)
	}

	// 3. 测试 ModeSelfOnly: 仅自建纯净 5 组订阅，零外部机场
	selfSubs := client.GetModeSubscriptions(ModeSelfOnly)
	expectedSelf := append([]string(nil), DefaultSelfSubscriptions...)
	if len(selfSubs) != len(expectedSelf) {
		t.Fatalf("expected %v, got %v", expectedSelf, selfSubs)
	}
	for i, s := range expectedSelf {
		if selfSubs[i] != s {
			t.Fatalf("at index %d expected %s, got %s", i, s, selfSubs[i])
		}
	}

	// 4. 测试 ModeExternalOnly: 仅外部机场
	extSubs := client.GetModeSubscriptions(ModeExternalOnly)
	if len(extSubs) != 2 || extSubs[0] != "AirportA" || extSubs[1] != "AirportB" {
		t.Fatalf("expected ['AirportA', 'AirportB'], got %v", extSubs)
	}

	// 5. 测试 ModeExternalAndSelf: 外部机场 + 自建 5 组
	allSubs := client.GetModeSubscriptions(ModeExternalAndSelf)
	if len(allSubs) != 2+len(DefaultSelfSubscriptions) {
		t.Fatalf("expected %d subs in external+self, got %d: %v", 2+len(DefaultSelfSubscriptions), len(allSubs), allSubs)
	}
	// 验证绝对不能含有废弃的 ashan's vps 或递归的 Q
	for _, s := range allSubs {
		if s == "ashan's vps" || s == "Q" {
			t.Fatalf("forbidden legacy sub '%s' found in allSubs: %v", s, allSubs)
		}
	}
}

func TestUpsertAndDeleteExternalSource(t *testing.T) {
	tmpDir := t.TempDir()
	restore := SetExternalSourcesFileForTest(filepath.Join(tmpDir, "external_sources.json"))
	defer restore()

	client := NewClient(&config.SubStoreConfig{
		Enabled: false,
	})

	// 1. 动态新增外部源 (URL 级纳管，Issue #19)
	item := ExternalSourceItem{
		Name:        "TestAirport",
		DisplayName: "测试主力机场",
		URL:         "https://test.airport.com/clash",
		Enabled:     true,
	}

	if err := client.UpsertExternalSource(context.Background(), item); err != nil {
		t.Fatalf("UpsertExternalSource failed: %v", err)
	}

	sources := client.GetExternalSources()
	if len(sources) != 1 || sources[0] != "TestAirport" {
		t.Fatalf("expected ['TestAirport'], got %v", sources)
	}

	items := client.GetExternalSourceItems()
	if len(items) != 1 || items[0].URL != "https://test.airport.com/clash" {
		t.Fatalf("expected URL 'https://test.airport.com/clash', got %+v", items)
	}

	// 2. 测试禁用
	item.Enabled = false
	if err := client.UpsertExternalSource(context.Background(), item); err != nil {
		t.Fatalf("UpsertExternalSource disable failed: %v", err)
	}
	sources = client.GetExternalSources()
	if len(sources) != 0 {
		t.Fatalf("expected 0 active sources when disabled, got %v", sources)
	}

	// 3. 测试删除
	if err := client.DeleteExternalSource(context.Background(), "TestAirport", false); err != nil {
		t.Fatalf("DeleteExternalSource failed: %v", err)
	}
	items = client.GetExternalSourceItems()
	if len(items) != 0 {
		t.Fatalf("expected 0 items after deletion, got %v", items)
	}
}

func TestCleanupDeadSocks_PathEscapeAndAtomicWrite(t *testing.T) {
	t.Setenv("VPN_PROBE_SNAPSHOT_DIR", t.TempDir())
	var requestedPath string
	var patchedBody string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if r.Method == "GET" && r.URL.Path == "/api/subs" {
			w.WriteHeader(http.StatusOK)
			w.Write([]byte(`{"status":"success","data":[{"name":"test sub with spaces","content":"socks5://198.51.100.1:1080#dead\nsocks5://198.51.100.2:1080#alive\nvless://user@198.51.100.3:443#vless-keep"}]}`))
			return
		}
		if r.Method == "PATCH" {
			requestedPath = r.RequestURI
			raw, _ := io.ReadAll(r.Body)
			patchedBody = string(raw)
			w.WriteHeader(http.StatusOK)
			w.Write([]byte(`{"status":"success"}`))
			return
		}
		w.WriteHeader(http.StatusNotFound)
	}))
	defer server.Close()

	client := NewClient(&config.SubStoreConfig{
		Enabled: true,
		URL:     server.URL,
	})
	client.SetSocksLivenessChecker(func(ctx context.Context, link string) (bool, error) {
		return strings.Contains(link, "#alive"), nil
	})

	res, err := client.CleanupDeadSocks(context.Background(), "test sub with spaces")
	if err != nil {
		t.Fatalf("CleanupDeadSocks failed: %v", err)
	}
	if res.RemovedCount != 1 || res.RemainingCount != 2 {
		t.Errorf("expected 1 removed and 2 remaining, got %+v", res)
	}
	if !strings.Contains(patchedBody, "198.51.100.2:1080#alive") || !strings.Contains(patchedBody, "vless-keep") || strings.Contains(patchedBody, "198.51.100.1:1080#dead") {
		t.Errorf("unexpected patched content: %s", patchedBody)
	}
	if !strings.Contains(requestedPath, "test%20sub%20with%20spaces") {
		t.Errorf("expected URL path to be escaped with test%%20sub%%20with%%20spaces, got %s", requestedPath)
	}
	if _, err := os.Stat(res.BackupPath); err != nil {
		t.Errorf("expected backup file to exist at %s: %v", res.BackupPath, err)
	}
	defer os.Remove(res.BackupPath)
}

func TestCheckShareDomains_ReportsFailureOnErrorOr500(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusInternalServerError)
		w.Write([]byte("upstream down"))
	}))
	defer srv.Close()

	restore := SetShareDomainsForTest([]string{srv.URL, "http://127.0.0.1:1"})
	defer restore()

	statuses := CheckShareDomains(context.Background(), "Q", "test-tok")
	if len(statuses) != 2 {
		t.Fatalf("expected 2 share statuses, got %d", len(statuses))
	}
	if statuses[0].Reachable || statuses[0].StatusCode != http.StatusInternalServerError {
		t.Errorf("expected HTTP 500 domain to be unreachable, got %+v", statuses[0])
	}
	if statuses[1].Reachable || statuses[1].StatusCode != 0 {
		t.Errorf("expected dial-error domain to report Reachable=false StatusCode=0, got %+v", statuses[1])
	}
}

func TestMutationCount_TracksActualSubStoreWrites(t *testing.T) {
	patchCount := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		patchCount++
		w.WriteHeader(http.StatusOK)
		_, _ = io.WriteString(w, `{"status":"success"}`)
	}))
	defer srv.Close()

	client := NewClient(&config.SubStoreConfig{
		Enabled: true,
		URL:     srv.URL,
	})
	if err := client.UpdateSubscriptionNodes(context.Background(), "ashan-transit", []string{"vless://a@1.1.1.1:443#A"}); err != nil {
		t.Fatalf("first update failed: %v", err)
	}
	if got := client.MutationCount(); got != 1 {
		t.Fatalf("want MutationCount=1 after first write, got %d", got)
	}
	// Identical payload must skip PATCH and NOT increment MutationCount.
	if err := client.UpdateSubscriptionNodes(context.Background(), "ashan-transit", []string{"vless://a@1.1.1.1:443#A"}); err != nil {
		t.Fatalf("second update failed: %v", err)
	}
	if got := client.MutationCount(); got != 1 || patchCount != 1 {
		t.Fatalf("unchanged sync must not mutate or PATCH (mut=%d patch=%d)", got, patchCount)
	}
}
