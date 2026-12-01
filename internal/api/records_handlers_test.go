package api

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"path/filepath"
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
