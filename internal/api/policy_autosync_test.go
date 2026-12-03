package api

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"
	"time"

	"vpn-probe/internal/config"
	"vpn-probe/internal/model"
	"vpn-probe/internal/monitor"
	"vpn-probe/internal/substore"
)

func TestFingerprintMembersStableUnderOrder(t *testing.T) {
	a := map[string][]string{
		"q/自建-线路机": {"HK-HKG3-NAT", "US-ACCK-4837"},
		"q/自建-送中":  {},
	}
	b := map[string][]string{
		"q/自建-送中":  {},
		"q/自建-线路机": {"US-ACCK-4837", "HK-HKG3-NAT"},
	}
	if fingerprintMembers(a) != fingerprintMembers(b) {
		t.Fatalf("fingerprint must not depend on member order: %s vs %s", fingerprintMembers(a), fingerprintMembers(b))
	}
}

func TestFingerprintMembersChangesWhenNodeAdded(t *testing.T) {
	before := map[string][]string{
		"q/自建-线路机": {"HK-HKG3-NAT", "US-ACCK-4837", "JP-AKILE-IIJ", "JP-ACCK-SB"},
	}
	after := map[string][]string{
		"q/自建-线路机": {"HK-HKG3-NAT", "HK-HKG3-NAT-919", "US-ACCK-4837", "JP-AKILE-IIJ", "JP-ACCK-SB"},
	}
	if fingerprintMembers(before) == fingerprintMembers(after) {
		t.Fatal("adding a node to a group must change the fingerprint, otherwise drift is never detected")
	}
}

func TestFingerprintMembersDistinguishesGroupsAndProfiles(t *testing.T) {
	base := map[string][]string{"q/自建-线路机": {"A"}}
	moved := map[string][]string{"q/自建-不送中": {"A"}}
	if fingerprintMembers(base) == fingerprintMembers(moved) {
		t.Fatal("same members under a different group name must not collide")
	}
	otherProfile := map[string][]string{"ashan/自建-线路机": {"A"}}
	if fingerprintMembers(base) == fingerprintMembers(otherProfile) {
		t.Fatal("same members under a different profile must not collide")
	}
}

func TestFingerprintEmpty(t *testing.T) {
	if fingerprintMembers(nil) != fingerprintMembers(map[string][]string{}) {
		t.Fatal("nil and empty maps must produce the same fingerprint")
	}
}

func TestPolicyStateRoundTrip(t *testing.T) {
	t.Setenv("VPN_PROBE_POLICY_STATE", t.TempDir()+"/state.json")
	s := &APIServer{}
	if got := s.loadPolicyState(); got.Published != "" || got.Requested != "" {
		t.Fatalf("expected empty state for missing file, got %+v", got)
	}
	s.savePolicyState(policySyncState{Published: "abc", Requested: "def"})
	got := s.loadPolicyState()
	if got.Published != "abc" || got.Requested != "def" || got.UpdatedAt == "" {
		t.Fatalf("state did not round-trip: %+v", got)
	}
}

func TestFingerprintIgnoresChainKind(t *testing.T) {
	// 链式原子逐轮抖动，不能进指纹；这里只验证指纹函数本身对「同名不同 kind」不敏感的前提假设：
	// collectPolicyMembers 已过滤 chain，故两个集合只由 transit/residential 构成。
	a := map[string][]string{"q/自建-线路机": {"HK-HKG3-NAT", "HK-HKG3-NAT-919"}}
	b := map[string][]string{"q/自建-线路机": {"HK-HKG3-NAT-919", "HK-HKG3-NAT"}}
	if fingerprintMembers(a) != fingerprintMembers(b) {
		t.Fatal("transit set is order-insensitive; chain flapping must not change this")
	}
}

func TestPolicyAutoSync_ConcurrentVerifyAndIdempotentShutdown(t *testing.T) {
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
				{"name": "ashan", "content": "vless://u@1.1.1.1:443#Transit"},
			},
		})
	}))
	defer mockSubStore.Close()

	cfg := &config.Config{
		Server:   config.ServerConfig{AuthToken: "admin-token-123"},
		SubStore: config.SubStoreConfig{Enabled: true, URL: mockSubStore.URL},
	}
	sc := substore.NewClient(&cfg.SubStore)
	sch := monitor.NewScheduler(cfg, nil, nil, sc)
	baseRes := &model.NodeProbeResult{
		ID:          "resi-1",
		Name:        "LZ-JP-Resi-01",
		OriginalURL: "socks5://u:p@2.2.2.2:1080#LZ-JP-Resi-01",
		NodeType:    "residential",
		IsSelf:      true,
		TestedAt:    time.Now(),
		Diagnostic: &model.DiagnosticInfo{
			FaultType:       model.FaultResidentialDirectBlocked,
			AbroadReachable: true,
		},
	}
	sch.InjectNodeStateForTest("LZ-JP-Resi-01", baseRes)

	srv := NewAPIServer(cfg, nil, nil, sc, nil, sch, nil)
	var wg sync.WaitGroup

	// 并发高频读取 Atoms / Status / /api/substore/verify 同时高频突变诊断与触发漂移检测
	for w := 0; w < 8; w++ {
		wg.Add(1)
		go func(id int) {
			defer wg.Done()
			for i := 0; i < 15; i++ {
				if id%3 == 0 {
					updated := baseRes.Clone()
					if i%2 == 0 {
						updated.Diagnostic.FaultType = model.FaultResidentialTunnelOffline
						updated.Diagnostic.AbroadReachable = true
					} else {
						updated.Diagnostic.FaultType = model.FaultResidentialDirectBlocked
						updated.Diagnostic.AbroadReachable = true
					}
					sch.InjectNodeStateForTest("LZ-JP-Resi-01", updated)
				} else if id%3 == 1 {
					_ = srv.getOrchestrator().CollectAtoms()
					srv.checkPolicyDrift("stress")
				} else {
					req := httptest.NewRequest(http.MethodGet, "/api/substore/verify?file=ashan", nil)
					req.Header.Set("Authorization", "Bearer admin-token-123")
					resp, err := srv.app.Test(req, 5000)
					if err == nil && resp != nil {
						_ = resp.Body.Close()
					}
				}
			}
		}(w)
	}
	wg.Wait()

	// 多次调用 Shutdown 必须幂等，绝不 panic
	for i := 0; i < 3; i++ {
		if err := srv.Shutdown(2 * time.Second); err != nil {
			t.Fatalf("Shutdown #%d failed: %v", i+1, err)
		}
	}
}
