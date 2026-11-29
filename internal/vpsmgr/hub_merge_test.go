package vpsmgr

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
)

// 两台懒猫云固定出口实例共用同一公网 IP，必须按 ID 各自保留，不能被 IP 覆盖。
func TestRefreshFromVPSHub_KeepsSiblingsOnSameIP(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/auth/login":
			_ = json.NewEncoder(w).Encode(map[string]string{"token": "t"})
		case "/api/instances":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"instances": []map[string]any{
					{"id": "10919", "name": "HKG3大杯0.1折", "ip": "216.236.60.76", "provider_id": "lazycat", "category": "固定出口", "status": "running"},
					{"id": "10674", "name": "HKG 0.1折", "ip": "216.236.60.76", "provider_id": "lazycat", "category": "固定出口", "status": "running"},
				},
			})
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	m := NewManager(nil, nil, t.TempDir()+"/config.yaml")
	m.SetVPSHubConfig(srv.URL, "u", "p")
	m.refreshFromVPSHub()

	insts := m.snapshotInstances()
	if len(insts) != 2 {
		t.Fatalf("want 2 instances, got %d: %+v", len(insts), insts)
	}
	ids := map[string]bool{}
	for _, i := range insts {
		ids[i.ID] = true
		if i.ExecMode != "hub" {
			t.Errorf("lazycat instance %s must exec through hub, got %q", i.ID, i.ExecMode)
		}
	}
	if !ids["10919"] || !ids["10674"] {
		t.Fatalf("both HKG ids must survive, got %v", ids)
	}
}

// hub 来源的实例必须按 ID 匹配；历史/配置实例仍允许 IP 兜底（兼容旧数据）。
func TestRefreshFromVPSHub_IPFallbackOnlyForLegacyEntries(t *testing.T) {
	if !canMergeByIP(&VPSInstance{ID: "", IP: "1.2.3.4"}, "1.2.3.4") {
		t.Fatal("empty id should allow IP fallback")
	}
	if !canMergeByIP(&VPSInstance{ID: "23881", IP: "1.2.3.4"}, "1.2.3.4") {
		t.Fatal("legacy config entry should migrate by IP")
	}
	if canMergeByIP(&VPSInstance{ID: "10674", Source: "hub", IP: "1.2.3.4"}, "1.2.3.4") {
		t.Fatal("hub-sourced instance must never match by IP")
	}
}
