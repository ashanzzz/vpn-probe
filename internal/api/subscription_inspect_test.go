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
	"vpn-probe/internal/healer"
	"vpn-probe/internal/model"
	"vpn-probe/internal/monitor"
	"vpn-probe/internal/substore"
)

func TestSubscriptionInspectEndpoint(t *testing.T) {
	// Setup test SnapshotManager with mock YAML
	tmpDir := t.TempDir()
	mockYAML := `
proxies:
  - name: "LZ-US-Pavlov-家宽"
    type: socks5
    server: 1.2.3.4
    port: 1080
  - name: "美西 ACCK 洛杉矶 4837 — VLESS Reality"
    type: vless
    server: 2.3.4.5
    port: 443
  - name: "ext-provider-a-us01"
    type: vless
    server: 3.4.5.6
    port: 443
  - name: "LAX-US-Pavlov-家宽"
    type: vless
    server: 2.3.4.5
    port: 443
  - name: "链式|东京软银 ➔ 未知家宽01"
    type: socks5
    server: 2.3.4.5
    port: 1080
  - name: "JP--ACCK-SB"
    type: vless
    server: 4.5.6.7
    port: 443

proxy-groups:
  - name: "选择代理"
    type: select
    proxies: ["自建-美国家宽", "外部-节点"]
  - name: "自建-美国家宽"
    type: select
    proxies: ["LZ-US-Pavlov-家宽", "美西 ACCK 洛杉矶 4837 — VLESS Reality", "LAX-US-Pavlov-家宽", "链式|东京软银 ➔ 未知家宽01"]
  - name: "自建-不送中"
    type: select
    proxies: ["JP--ACCK-SB"]
  - name: "自建-其他家宽"
    type: select
    proxies: ["LZ-US-Pavlov-家宽"]
  - name: "自建-其他线路机"
    type: url-test
    proxies: ["SG-Transit-01"]
  - name: "外部-节点"
    type: select
    proxies: ["ext-provider-a-us01"]

rules:
  - GEOSITE,youtube,自建-美国家宽
  - GEOIP,US,自建-美国家宽
  - MATCH,选择代理

rule-providers:
  provider_b:
    type: http
  provider_a:
    type: http
  provider_c:
    type: http
`

	snapDir := filepath.Join(tmpDir, "snapshots")
	_ = os.MkdirAll(snapDir, 0755)
	_ = os.WriteFile(filepath.Join(snapDir, "test-sub.yaml"), []byte(mockYAML), 0644)

	cfg := &config.Config{
		Server: config.ServerConfig{
			AuthToken: "test-auth-token",
		},
		SubStore: config.SubStoreConfig{
			Enabled: true,
			URL:     "http://127.0.0.1:3001",
		},
	}
	sc := substore.NewClient(&cfg.SubStore)
	sch := monitor.NewScheduler(cfg, nil, nil, sc)
	h := healer.NewHealer(nil, nil)
	sch.SetHealerForTest(h)

	sch.InjectNodeStateForTest("US-Transit", &model.NodeProbeResult{
		ID:          "1",
		Name:        "美西 ACCK 洛杉矶 4837 — VLESS Reality",
		OriginalURL: "vless://u1@38.175.222.44:36564#US-LAX-4837",
		ExitCountry: "US",
		Online:      true,
		NodeType:    "transit",
		LatencyMs:   120,
		TestedAt:    time.Now(),
	})
	sch.InjectNodeStateForTest("US-Resi", &model.NodeProbeResult{
		ID:          "2",
		Name:        "LZ-US-Pavlov-家宽",
		OriginalURL: "socks5://u:***@1.2.3.4:1001#LZ-US-Pavlov-家宽",
		ExitCountry: "US",
		Online:      true,
		NodeType:    "residential",
		LatencyMs:   250,
		TestedAt:    time.Now(),
	})

	server := NewAPIServer(cfg, nil, nil, sc, nil, sch, nil)
	sm := substore.NewSnapshotManager(substore.NewClient(&cfg.SubStore), snapDir)
	server.snapshotMgr = sm

	// 1. Missing name returns 404/400
	reqMissing := httptest.NewRequest(http.MethodGet, "/api/v1/subscriptions//inspect", nil)
	reqMissing.Header.Set("Authorization", "Bearer test-auth-token")
	respMissing, _ := server.app.Test(reqMissing)
	if respMissing.StatusCode != http.StatusNotFound && respMissing.StatusCode != http.StatusBadRequest {
		t.Errorf("expected 400 or 404, got %d", respMissing.StatusCode)
	}

	// 2. Query valid inspect
	req := httptest.NewRequest(http.MethodGet, "/api/v1/subscriptions/test-sub/inspect", nil)
	req.Header.Set("Authorization", "Bearer test-auth-token")
	resp, err := server.app.Test(req)
	if err != nil {
		t.Fatalf("request failed: %v", err)
	}
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("expected 200, got %d", resp.StatusCode)
	}

	var out SubscriptionInspectResponse
	if err := json.NewDecoder(resp.Body).Decode(&out); err != nil {
		t.Fatalf("failed to decode response: %v", err)
	}

	if out.Subscription != "test-sub" {
		t.Errorf("expected subscription 'test-sub', got %s", out.Subscription)
	}
	if out.TotalProxies != 6 {
		t.Errorf("expected 6 proxies, got %d", out.TotalProxies)
	}
	if out.TotalGroups != 6 {
		t.Errorf("expected 6 groups, got %d", out.TotalGroups)
	}
	if len(out.Rules) != 3 {
		t.Errorf("expected 3 rules, got %d", len(out.Rules))
	}

	// Verify rule-providers deterministic sorting
	if len(out.RuleProviders) != 3 || out.RuleProviders[0] != "provider_a" || out.RuleProviders[1] != "provider_b" || out.RuleProviders[2] != "provider_c" {
		t.Errorf("expected sorted rule-providers [provider_a, provider_b, provider_c], got %v", out.RuleProviders)
	}

	// Verify group classification and proxy alias resolution
	var foundSelf, foundExt, foundOther, foundClean bool
	for _, g := range out.Groups {
		if g.Name == "自建-不送中" {
			foundClean = true
			if g.IsExternal {
				t.Errorf("expected 自建-不送中 to have IsExternal=false")
			}
			if g.Category != "self_clean" {
				t.Errorf("expected 自建-不送中 to have Category='self_clean', got %q", g.Category)
			}
			hasTag := false
			for _, tag := range g.Tags {
				if tag == "自建·防送中直通" {
					hasTag = true
					break
				}
			}
			if !hasTag {
				t.Errorf("expected 自建-不送中 to have tag '自建·防送中直通', got %v", g.Tags)
			}
			for _, p := range g.Proxies {
				if p.Name == "JP--ACCK-SB" {
					if p.Kind != "transit" {
						t.Errorf("expected JP--ACCK-SB to fallback to transit kind, got %q", p.Kind)
					}
					if !p.IsSelfHosted {
						t.Errorf("expected JP--ACCK-SB to have IsSelfHosted=true")
					}
				}
			}
		}
		if g.Name == "自建-其他家宽" {
			foundOther = true
			if g.IsExternal {
				t.Errorf("expected 自建-其他家宽 to have IsExternal=false")
			}
			if g.Category != "self_resi" {
				t.Errorf("expected 自建-其他家宽 to have Category='self_resi', got %q", g.Category)
			}
			hasTag := false
			for _, tag := range g.Tags {
				if tag == "自建·其他家宽" {
					hasTag = true
					break
				}
			}
			if !hasTag {
				t.Errorf("expected 自建-其他家宽 to have tag '自建·其他家宽', got %v", g.Tags)
			}
		}
		if g.Name == "自建-其他线路机" {
			if g.IsExternal || g.Category != "self_backbone" {
				t.Errorf("expected 自建-其他线路机 to be self_backbone, got ext=%v cat=%q", g.IsExternal, g.Category)
			}
		}
		if g.Name == "自建-美国家宽" {
			foundSelf = true
			if g.IsExternal {
				t.Errorf("expected 自建-美国家宽 to have IsExternal=false")
			}
			if g.RuleCount != 2 {
				t.Errorf("expected 2 rules targeting 自建-美国家宽, got %d", g.RuleCount)
			}
			// Verify alias matching for chain node LAX-US-Pavlov-家宽
			for _, p := range g.Proxies {
				if p.Name == "LAX-US-Pavlov-家宽" {
					if p.Kind != "chain" {
						t.Errorf("expected LAX-US-Pavlov-家宽 to be resolved as chain kind, got %q", p.Kind)
					}
					if !p.IsSelfHosted {
						t.Errorf("expected LAX-US-Pavlov-家宽 to have IsSelfHosted=true")
					}
					if p.Country != "US" {
						t.Errorf("expected LAX-US-Pavlov-家宽 country to be 'US', got %q", p.Country)
					}
				}
				if p.Name == "链式|东京软银 ➔ 未知家宽01" {
					if p.Kind != "chain" {
						t.Errorf("expected 链式|东京软银 ➔ 未知家宽01 to fallback to chain kind, got %q", p.Kind)
					}
					if !p.IsSelfHosted {
						t.Errorf("expected 链式|东京软银 ➔ 未知家宽01 to have IsSelfHosted=true")
					}
					if p.Country != "JP" {
						t.Errorf("expected 链式|东京软银 ➔ 未知家宽01 country to be 'JP', got %q", p.Country)
					}
				}
			}
		}
		if g.Name == "外部-节点" {
			foundExt = true
			if !g.IsExternal {
				t.Errorf("expected 外部-节点 to have IsExternal=true")
			}
			// Verify fallback raw type resolution for airport proxies
			for _, p := range g.Proxies {
				if p.Name == "ext-provider-a-us01" {
					if p.Type != "vless" {
						t.Errorf("expected ext-provider-a-us01 to preserve raw type 'vless', got %q", p.Type)
					}
					if p.Kind != "airport" {
						t.Errorf("expected ext-provider-a-us01 to be airport kind, got %q", p.Kind)
					}
				}
			}
		}
	}
	if !foundSelf || !foundExt || !foundOther || !foundClean {
		t.Errorf("missing expected groups: foundSelf=%v, foundExt=%v, foundOther=%v, foundClean=%v", foundSelf, foundExt, foundOther, foundClean)
	}
	if out.RoutingScript == "" {
		t.Errorf("expected non-empty RoutingScript in inspection response")
	}

	// 3. Test route aliases (/api/subscription/:name/inspect, /api/subscriptions/:name/inspect, /api/v1/subscription/:name/inspect)
	aliases := []string{
		"/api/subscription/test-sub/inspect",
		"/api/subscriptions/test-sub/inspect",
		"/api/v1/subscription/test-sub/inspect",
	}
	for _, aliasPath := range aliases {
		reqAlias := httptest.NewRequest(http.MethodGet, aliasPath, nil)
		reqAlias.Header.Set("Authorization", "Bearer test-auth-token")
		respAlias, err := server.app.Test(reqAlias)
		if err != nil {
			t.Fatalf("alias request %s failed: %v", aliasPath, err)
		}
		if respAlias.StatusCode != http.StatusOK {
			t.Errorf("expected 200 for alias %s, got %d", aliasPath, respAlias.StatusCode)
		}
	}
}

func TestSubscriptionInspectEndpoint_BusinessProfile(t *testing.T) {
	tmpDir := t.TempDir()
	mockYAML := `
proxies:
  - name: "美西 ACCK 洛杉矶 4837 — VLESS Reality"
    type: vless
    server: 38.175.222.44
    port: 36564
  - name: "LZ-US-Pavlov-家宽"
    type: socks5
    server: 167.104.167.151
    port: 49040
  - name: "LZ-JP-KDDI-家宽"
    type: socks5
    server: 167.104.167.151
    port: 20640

proxy-groups:
  - name: "选择代理"
    type: select
    proxies: ["自建-线路机", "自建-美国家宽", "自建-日本家宽", "自建-不送中"]
  - name: "自建-线路机"
    type: select
    proxies: ["美西 ACCK 洛杉矶 4837 — VLESS Reality"]
  - name: "自建-美国家宽"
    type: select
    proxies: ["LZ-US-Pavlov-家宽"]
  - name: "自建-日本家宽"
    type: select
    proxies: ["LZ-JP-KDDI-家宽"]
  - name: "自建-不送中"
    type: url-test
    proxies: ["美西 ACCK 洛杉矶 4837 — VLESS Reality", "LZ-US-Pavlov-家宽", "LZ-JP-KDDI-家宽"]

rules:
  - MATCH,选择代理
`

	snapDir := filepath.Join(tmpDir, "snapshots")
	_ = os.MkdirAll(snapDir, 0755)
	_ = os.WriteFile(filepath.Join(snapDir, "business.yaml"), []byte(mockYAML), 0644)

	cfg := &config.Config{
		Server: config.ServerConfig{
			AuthToken: "test-auth-token",
		},
		SubStore: config.SubStoreConfig{
			Enabled: true,
			URL:     "http://127.0.0.1:3001",
		},
	}
	sc := substore.NewClient(&cfg.SubStore)
	sch := monitor.NewScheduler(cfg, nil, nil, sc)
	server := NewAPIServer(cfg, nil, nil, sc, nil, sch, nil)
	server.snapshotMgr = substore.NewSnapshotManager(sc, snapDir)

	req := httptest.NewRequest(http.MethodGet, "/api/v1/subscriptions/business/inspect", nil)
	req.Header.Set("Authorization", "Bearer test-auth-token")
	resp, err := server.app.Test(req)
	if err != nil {
		t.Fatalf("request failed: %v", err)
	}
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("expected 200, got %d", resp.StatusCode)
	}

	var out SubscriptionInspectResponse
	if err := json.NewDecoder(resp.Body).Decode(&out); err != nil {
		t.Fatalf("decode failed: %v", err)
	}

	if out.Subscription != "business" {
		t.Errorf("expected subscription 'business', got %s", out.Subscription)
	}
	if out.TotalProxies != 3 {
		t.Errorf("expected 3 proxies, got %d", out.TotalProxies)
	}
	if out.TotalGroups != 5 {
		t.Errorf("expected 5 groups, got %d", out.TotalGroups)
	}

	// Verify that self-hosted groups in business profile are classified correctly
	for _, g := range out.Groups {
		if strings.HasPrefix(g.Name, "自建-") {
			if g.IsExternal {
				t.Errorf("expected %s to have IsExternal=false", g.Name)
			}
			if g.Category == "external_default" {
				t.Errorf("expected %s to have self_ category, got %s", g.Name, g.Category)
			}
		}
	}
}

func TestDeleteSubStoreItem_InvalidTypeReturns400(t *testing.T) {
	cfg := &config.Config{
		Server: config.ServerConfig{
			AuthToken: "test-auth-token",
		},
		SubStore: config.SubStoreConfig{
			Enabled: true,
			URL:     "http://127.0.0.1:3001",
		},
	}
	sc := substore.NewClient(&cfg.SubStore)
	server := NewAPIServer(cfg, nil, nil, sc, nil, nil, nil)

	req := httptest.NewRequest(http.MethodDelete, "/api/substore/invalid-type/some-name", nil)
	req.Header.Set("Authorization", "Bearer test-auth-token")
	resp, err := server.app.Test(req)
	if err != nil {
		t.Fatalf("request failed: %v", err)
	}
	if resp.StatusCode != http.StatusBadRequest {
		t.Fatalf("expected HTTP 400 for invalid item type, got %d", resp.StatusCode)
	}
}

func TestSubscriptionInspect_UnmatchedSelfHostedProxyDefaultsOffline(t *testing.T) {
	yamlData := `
proxies:
  - name: 链式|Ghost-Transit ➔ Ghost-Resi
    type: vless
    server: 1.2.3.4
    port: 443
  - name: Unknown-家宽-Node
    type: vless
    server: 1.2.3.4
    port: 443
  - name: Unknown-IIJ-Node
    type: vless
    server: 1.2.3.4
    port: 443
proxy-groups:
  - name: 手动选择
    type: select
    proxies:
      - 链式|Ghost-Transit ➔ Ghost-Resi
      - Unknown-家宽-Node
      - Unknown-IIJ-Node
`
	tmpDir := t.TempDir()
	snapDir := filepath.Join(tmpDir, "snapshots")
	_ = os.MkdirAll(snapDir, 0o755)
	_ = os.WriteFile(filepath.Join(snapDir, "ashan.yaml"), []byte(yamlData), 0o644)

	cfg := &config.Config{
		Server: config.ServerConfig{
			AuthToken: "test-token",
		},
		SubStore: config.SubStoreConfig{
			Enabled: true,
			URL:     "http://127.0.0.1:3001",
		},
	}
	sc := substore.NewClient(&cfg.SubStore)
	server := NewAPIServer(cfg, nil, nil, sc, nil, nil, nil)
	sm := substore.NewSnapshotManager(sc, snapDir)
	server.snapshotMgr = sm

	req := httptest.NewRequest(http.MethodGet, "/api/v1/subscription/ashan/inspect", nil)
	req.Header.Set("Authorization", "Bearer test-token")
	resp, err := server.app.Test(req)
	if err != nil {
		t.Fatalf("request failed: %v", err)
	}
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("expected 200, got %d", resp.StatusCode)
	}

	var res SubscriptionInspectResponse
	if err := json.NewDecoder(resp.Body).Decode(&res); err != nil {
		t.Fatalf("decode failed: %v", err)
	}

	for _, g := range res.Groups {
	if g.Name == "手动选择" {
		for _, p := range g.Proxies {
			if p.Online {
				t.Errorf("expected unmatched self-hosted proxy %q to have Online=false in inspect fallback, got true", p.Name)
			}
		}
	}
	}
	}

func TestSubscriptionInspect_CompactChainFallback(t *testing.T) {
	yamlData := `
proxies:
  - name: IIJ-美宽-Frontier
    type: vless
    server: 1.2.3.4
    port: 443
  - name: SB-日宽-SoftBank
    type: shadowsocks
    server: 1.2.3.4
    port: 24443
  - name: LZ-US-Pavlov
    type: socks5
    server: 1.2.3.4
    port: 10001
proxy-groups:
  - name: 手动选择
    type: select
    proxies:
      - IIJ-美宽-Frontier
      - SB-日宽-SoftBank
      - LZ-US-Pavlov
`
	tmpDir := t.TempDir()
	snapDir := filepath.Join(tmpDir, "snapshots")
	_ = os.MkdirAll(snapDir, 0o755)
	_ = os.WriteFile(filepath.Join(snapDir, "ashan.yaml"), []byte(yamlData), 0o644)

	cfg := &config.Config{
		Server: config.ServerConfig{
			AuthToken: "test-token",
		},
		SubStore: config.SubStoreConfig{
			Enabled: true,
			URL:     "http://127.0.0.1:3001",
		},
	}
	sc := substore.NewClient(&cfg.SubStore)
	server := NewAPIServer(cfg, nil, nil, sc, nil, nil, nil)
	sm := substore.NewSnapshotManager(sc, snapDir)
	server.snapshotMgr = sm

	req := httptest.NewRequest(http.MethodGet, "/api/v1/subscription/ashan/inspect", nil)
	req.Header.Set("Authorization", "Bearer test-token")
	resp, err := server.app.Test(req)
	if err != nil {
		t.Fatalf("request failed: %v", err)
	}
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("expected 200, got %d", resp.StatusCode)
	}

	var res SubscriptionInspectResponse
	if err := json.NewDecoder(resp.Body).Decode(&res); err != nil {
		t.Fatalf("decode failed: %v", err)
	}

	for _, g := range res.Groups {
		if g.Name == "手动选择" {
			for _, p := range g.Proxies {
				switch p.Name {
				case "IIJ-美宽-Frontier":
					if p.Kind != "chain" {
						t.Errorf("expected IIJ-美宽-Frontier Kind=chain, got %q", p.Kind)
					}
					if !p.IsSelfHosted {
						t.Errorf("expected IIJ-美宽-Frontier IsSelfHosted=true, got false")
					}
					if p.Country != "US" {
						t.Errorf("expected IIJ-美宽-Frontier Country=US, got %q", p.Country)
					}
					if p.Online {
						t.Errorf("expected IIJ-美宽-Frontier Online=false in unmatched fallback, got true")
					}
				case "SB-日宽-SoftBank":
					if p.Kind != "chain" {
						t.Errorf("expected SB-日宽-SoftBank Kind=chain, got %q", p.Kind)
					}
					if !p.IsSelfHosted {
						t.Errorf("expected SB-日宽-SoftBank IsSelfHosted=true, got false")
					}
					if p.Country != "JP" {
						t.Errorf("expected SB-日宽-SoftBank Country=JP, got %q", p.Country)
					}
					if p.Online {
						t.Errorf("expected SB-日宽-SoftBank Online=false in unmatched fallback, got true")
					}
				case "LZ-US-Pavlov":
					if p.Kind != "residential" {
						t.Errorf("expected LZ-US-Pavlov Kind=residential, got %q", p.Kind)
					}
					if !p.IsSelfHosted {
						t.Errorf("expected LZ-US-Pavlov IsSelfHosted=true, got false")
					}
					if p.Country != "US" {
						t.Errorf("expected LZ-US-Pavlov Country=US, got %q", p.Country)
					}
					if p.Online {
						t.Errorf("expected LZ-US-Pavlov Online=false in unmatched fallback, got true")
					}
				}
			}
		}
	}
}

func TestSubscriptionInspect_BusinessAndPolicyGroupClassification(t *testing.T) {
	tmpDir := t.TempDir()
	mockYAML := `
proxies:
  - name: "Self-US-1"
    type: vless
    server: 2.3.4.5
    port: 443

proxy-groups:
  - name: "选择代理"
    type: select
    proxies: ["自建-线路机", "DIRECT"]
  - name: "自建-线路机"
    type: select
    proxies: ["Self-US-1"]

rules:
  - MATCH,选择代理
`
	snapDir := filepath.Join(tmpDir, "snapshots")
	_ = os.MkdirAll(snapDir, 0755)
	_ = os.WriteFile(filepath.Join(snapDir, "business.yaml"), []byte(mockYAML), 0644)

	cfg := &config.Config{
		Server: config.ServerConfig{AuthToken: "test-auth-token"},
		SubStore: config.SubStoreConfig{
			Enabled: true,
			URL:     "http://127.0.0.1:3001",
		},
	}
	sc := substore.NewClient(&cfg.SubStore)
	sch := monitor.NewScheduler(cfg, nil, nil, sc)
	server := NewAPIServer(cfg, nil, nil, sc, nil, sch, nil)
	server.snapshotMgr = substore.NewSnapshotManager(substore.NewClient(&cfg.SubStore), snapDir)

	req := httptest.NewRequest(http.MethodGet, "/api/v1/subscriptions/business/inspect", nil)
	req.Header.Set("Authorization", "Bearer test-auth-token")
	resp, err := server.app.Test(req)
	if err != nil {
		t.Fatalf("inspect business failed: %v", err)
	}
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("expected 200, got %d", resp.StatusCode)
	}

	var out SubscriptionInspectResponse
	if err := json.NewDecoder(resp.Body).Decode(&out); err != nil {
		t.Fatalf("decode inspect: %v", err)
	}

	var checkedGroupRef, checkedDirectRef bool
	for _, g := range out.Groups {
		if g.Name == "选择代理" {
			for _, p := range g.Proxies {
				if p.Name == "自建-线路机" {
					checkedGroupRef = true
					if p.Kind != "policy_group" {
						t.Errorf("expected nested group reference 自建-线路机 to have kind 'policy_group', got %q", p.Kind)
					}
				}
				if p.Name == "DIRECT" {
					checkedDirectRef = true
					if p.Kind != "policy_group" {
						t.Errorf("expected DIRECT reference to have kind 'policy_group', got %q", p.Kind)
					}
				}
			}
		}
	}
	if !checkedGroupRef || !checkedDirectRef {
		t.Fatalf("missing group references: groupRef=%v directRef=%v", checkedGroupRef, checkedDirectRef)
	}
}

func TestManifestMasking_WarmupAlias_And_MonitorQuota(t *testing.T) {
	subSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusOK)
		w.Write([]byte(`{"status":"success","data":[]}`))
	}))
	defer subSrv.Close()

	cfg := &config.Config{
		Server: config.ServerConfig{
			AuthToken:  "write-tok",
			AdminToken: "admin-tok",
		},
		SubStore: config.SubStoreConfig{
			Enabled:    true,
			URL:        subSrv.URL,
			ShareToken: "plain-share-secret",
		},
	}
	sc := substore.NewClient(&cfg.SubStore)
	sch := monitor.NewScheduler(cfg, nil, nil, sc)
	server := NewAPIServer(cfg, nil, nil, sc, nil, sch, nil)
	server.snapshotMgr = substore.NewSnapshotManager(sc, t.TempDir())

	// 1. /api/substore/manifest must hide plaintext share token for non-admin
	reqWrite := httptest.NewRequest(http.MethodGet, "/api/substore/manifest", nil)
	reqWrite.Header.Set("Authorization", "Bearer write-tok")
	respWrite, err := server.app.Test(reqWrite)
	if err != nil {
		t.Fatalf("manifest write req failed: %v", err)
	}
	if respWrite.StatusCode != http.StatusOK {
		t.Fatalf("expected 200, got %d", respWrite.StatusCode)
	}
	var writeBuf bytes.Buffer
	_, _ = writeBuf.ReadFrom(respWrite.Body)
	if strings.Contains(writeBuf.String(), "plain-share-secret") {
		t.Errorf("manifest leaked plaintext share_token to RoleWrite caller: %s", writeBuf.String())
	}

	reqAdmin := httptest.NewRequest(http.MethodGet, "/api/substore/manifest", nil)
	reqAdmin.Header.Set("Authorization", "Bearer admin-tok")
	respAdmin, err := server.app.Test(reqAdmin)
	if err != nil {
		t.Fatalf("manifest admin req failed: %v", err)
	}
	var adminBuf bytes.Buffer
	_, _ = adminBuf.ReadFrom(respAdmin.Body)
	if !strings.Contains(adminBuf.String(), "plain-share-secret") {
		t.Errorf("expected admin manifest response to include share_token, got: %s", adminBuf.String())
	}

	// 2. /api/monitor/quota returns structured daily quota fields
	reqQuota := httptest.NewRequest(http.MethodGet, "/api/monitor/quota", nil)
	reqQuota.Header.Set("Authorization", "Bearer write-tok")
	respQuota, err := server.app.Test(reqQuota)
	if err != nil || respQuota.StatusCode != http.StatusOK {
		t.Fatalf("quota endpoint failed: status=%v err=%v", respQuota.StatusCode, err)
	}
	var qBody map[string]any
	if err := json.NewDecoder(respQuota.Body).Decode(&qBody); err != nil {
		t.Fatalf("decode quota response: %v", err)
	}
	if _, ok := qBody["speed_test_count"]; !ok {
		t.Errorf("expected speed_test_count in quota response, got %+v", qBody)
	}
	if _, ok := qBody["split_check_count"]; !ok {
		t.Errorf("expected split_check_count in quota response, got %+v", qBody)
	}

	// 3. /api/sub/snapshot/warmup accepts file_names and defaults to Q/ashan/business/Business
	reqWarmup := httptest.NewRequest(http.MethodPost, "/api/sub/snapshot/warmup", strings.NewReader(`{"file_names":["Q","business"]}`))
	reqWarmup.Header.Set("Content-Type", "application/json")
	reqWarmup.Header.Set("Authorization", "Bearer write-tok")
	respWarmup, err := server.app.Test(reqWarmup)
	if err != nil {
		t.Fatalf("warmup req failed: %v", err)
	}
	if respWarmup.StatusCode != http.StatusOK {
		t.Fatalf("expected 200 on warmup, got %d", respWarmup.StatusCode)
	}
	var wBody struct {
		Files []string `json:"files"`
	}
	if err := json.NewDecoder(respWarmup.Body).Decode(&wBody); err != nil {
		t.Fatalf("decode warmup: %v", err)
	}
	if len(wBody.Files) != 2 || wBody.Files[0] != "Q" || wBody.Files[1] != "business" {
		t.Errorf("expected warmup files [Q, business], got %v", wBody.Files)
	}
}
