package substore

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"

	"vpn-probe/internal/config"
)

func TestSnapshotManagerRemove(t *testing.T) {
	mockYAML := `proxies:
  - name: "Node-1"
    type: ss
    server: 1.1.1.1
    port: 8388
`

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api/file/ashan-transit-priority" {
			w.Header().Set("Content-Type", "text/yaml")
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte(mockYAML))
			return
		}
		w.WriteHeader(http.StatusNotFound)
	}))
	defer server.Close()

	tmpDir := t.TempDir()
	client := NewClient(&config.SubStoreConfig{Enabled: true, URL: server.URL})
	sm := NewSnapshotManager(client, tmpDir)

	const name = "ashan-transit-priority"
	if _, err := sm.WarmupOne(context.Background(), name); err != nil {
		t.Fatalf("WarmupOne failed: %v", err)
	}

	if _, _, ok := sm.GetSnapshot(name); !ok {
		t.Fatal("expected snapshot to exist after warmup")
	}

	sm.Remove(name)

	if _, _, ok := sm.GetSnapshot(name); ok {
		t.Fatal("expected snapshot to be gone from cache after Remove")
	}
	if metas := sm.GetMetas(); len(metas) != 0 {
		t.Fatalf("expected empty metas after Remove, got %d entries", len(metas))
	}

	targetPath := filepath.Join(tmpDir, name+".yaml")
	if _, err := os.Stat(targetPath); !os.IsNotExist(err) {
		t.Fatalf("expected snapshot file to be removed, stat err = %v", err)
	}
}
