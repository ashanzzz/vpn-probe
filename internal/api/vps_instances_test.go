package api

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"vpn-probe/internal/config"
	"vpn-probe/internal/vpsmgr"
)

func newManagedVPSApp(t *testing.T, hubURL string) (*APIServer, *vpsmgr.Manager) {
	t.Helper()
	ResetAuthTracker()
	cfg := &config.Config{Server: config.ServerConfig{AuthToken: "test-admin"}}
	vm := vpsmgr.NewManager(cfg, nil, t.TempDir()+"/config.yaml")
	vm.SetVPSHubConfig(hubURL, "u", "p")
	server := NewAPIServer(cfg, nil, nil, nil, nil, nil, nil)
	server.SetVPSManager(vm)
	return server, vm
}

func doJSON(t *testing.T, s *APIServer, method, path string, body any) (int, map[string]any) {
	t.Helper()
	var reader *bytes.Reader
	if body == nil {
		reader = bytes.NewReader(nil)
	} else {
		raw, _ := json.Marshal(body)
		reader = bytes.NewReader(raw)
	}
	req := httptest.NewRequest(method, path, reader)
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer test-admin")
	resp, err := s.app.Test(req, 10000)
	if err != nil {
		t.Fatalf("%s %s: %v", method, path, err)
	}
	var out map[string]any
	_ = json.NewDecoder(resp.Body).Decode(&out)
	return resp.StatusCode, out
}

func TestManagedVPS_CRUDViaAPI(t *testing.T) {
	server, _ := newManagedVPSApp(t, "")

	status, created := doJSON(t, server, http.MethodPost, "/api/vps/instances", map[string]any{
		"name": "手动新加坡", "ip": "5.6.7.8", "ssh_port": 22, "ssh_user": "root", "ssh_password": "pw",
	})
	if status != http.StatusOK {
		t.Fatalf("create status=%d body=%v", status, created)
	}
	inst, _ := created["instance"].(map[string]any)
	id, _ := inst["id"].(string)
	if id == "" || inst["ssh_password"] != "" {
		t.Fatalf("bad create response (id=%q pwd=%v)", id, inst["ssh_password"])
	}

	status, listed := doJSON(t, server, http.MethodGet, "/api/vps/instances", nil)
	if status != http.StatusOK || listed["total"].(float64) != 1 {
		t.Fatalf("list status=%d body=%v", status, listed)
	}

	status, updated := doJSON(t, server, http.MethodPut, "/api/vps/instances/"+id, map[string]any{
		"name": "改名新加坡", "ip": "5.6.7.8", "ssh_port": 22, "ssh_user": "root",
	})
	if status != http.StatusOK {
		t.Fatalf("update status=%d body=%v", status, updated)
	}
	if got, _ := updated["instance"].(map[string]any)["name"].(string); got != "改名新加坡" {
		t.Fatalf("update did not apply: %v", updated)
	}

	status, _ = doJSON(t, server, http.MethodDelete, "/api/vps/instances/"+id, nil)
	if status != http.StatusOK {
		t.Fatalf("delete status=%d", status)
	}
	_, listed = doJSON(t, server, http.MethodGet, "/api/vps/instances", nil)
	if listed["total"].(float64) != 0 {
		t.Fatalf("instance not deleted: %v", listed)
	}
}

func TestHubCandidates_AndImport(t *testing.T) {
	hub := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/auth/login":
			_ = json.NewEncoder(w).Encode(map[string]string{"token": "t"})
		case "/api/instances":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"instances": []map[string]any{
					{"id": "10919", "name": "HKG3大杯", "ip": "216.236.60.76", "provider_id": "lazycat", "category": "固定出口", "status": "running"},
					{"id": "10674", "name": "HKG 0.1折", "ip": "216.236.60.76", "provider_id": "lazycat", "category": "固定出口", "status": "running"},
					{"id": "11433", "name": "家宽", "ip": "167.104.167.151", "provider_id": "lazycat", "category": "全球家宽", "status": "running"},
				},
			})
		default:
			http.NotFound(w, r)
		}
	}))
	defer hub.Close()

	server, _ := newManagedVPSApp(t, hub.URL)

	status, cands := doJSON(t, server, http.MethodGet, "/api/vps/hub/candidates", nil)
	if status != http.StatusOK || cands["total"].(float64) != 2 {
		t.Fatalf("candidates status=%d body=%v", status, cands)
	}

	status, imported := doJSON(t, server, http.MethodPost, "/api/vps/hub/import", map[string]any{"ids": []string{"10919"}})
	if status != http.StatusOK || imported["imported"].(float64) != 1 {
		t.Fatalf("import status=%d body=%v", status, imported)
	}

	_, listed := doJSON(t, server, http.MethodGet, "/api/vps/instances", nil)
	if listed["total"].(float64) != 1 {
		t.Fatalf("imported instance missing: %v", listed)
	}
}
