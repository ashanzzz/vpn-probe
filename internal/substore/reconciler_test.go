package substore

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"

	"vpn-probe/internal/config"
)

func TestAuditTopology(t *testing.T) {
	mockServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/api/subs":
			w.WriteHeader(http.StatusOK)
			w.Write([]byte(`{"status":"success","data":[
				{"name":"ashan's vps","displayName":"Ashan VPS","source":"local","content":"vless://1\nvless://2"},
				{"name":"Q","displayName":"Q VPS","source":"local","content":"vless://3"},
				{"name":"TestAirport","displayName":"TestAirport","source":"remote","url":"https://example.com"}
			]}`))
		case "/api/collections":
			w.WriteHeader(http.StatusOK)
			// 模拟错配：ashan-纯净 混入 TestAirport，Q-汇总 漏掉 Q
			w.Write([]byte(`{"status":"success","data":[
				{"name":"ashan-纯净","displayName":"Ashan 纯自建VPS","subscriptions":["ashan's vps","TestAirport"]},
				{"name":"Q-汇总","displayName":"Q 组合订阅","subscriptions":["TestAirport"]}
			]}`))
		case "/api/files":
			w.WriteHeader(http.StatusOK)
			w.Write([]byte(`{"status":"success","data":[
				{"name":"ashan","displayName":"ashan","sourceName":"ashan-纯净"},
				{"name":"Q","displayName":"Q","sourceName":"Q-汇总"}
			]}`))
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer mockServer.Close()

	cfg := &config.SubStoreConfig{
		Enabled:         true,
		URL:             mockServer.URL,
		ExternalSources: []string{"TestAirport"},
	}
	client := NewClient(cfg)

	audit, err := client.AuditTopology(context.Background())
	if err != nil {
		t.Fatalf("AuditTopology failed: %v", err)
	}

	if audit.Healthy {
		t.Errorf("Expected topology to be unhealthy due to discrepancies, got healthy")
	}

	if len(audit.Discrepancies) == 0 {
		t.Errorf("Expected discrepancies to be detected, got 0")
	}

	hasAshanIssue := false
	hasQIssue := false
	hasOrphanIssue := false

	for _, d := range audit.Discrepancies {
		if contains(d, "ashan-纯净") {
			hasAshanIssue = true
		}
		if contains(d, "Q-汇总") {
			hasQIssue = true
		}
		if contains(d, "孤儿状态") {
			hasOrphanIssue = true
		}
	}

	if !hasAshanIssue {
		t.Errorf("Expected discrepancy for ashan-纯净 pollution, none found")
	}
	if !hasQIssue {
		t.Errorf("Expected discrepancy for Q-汇总 missing Q, none found")
	}
	if !hasOrphanIssue {
		t.Errorf("Expected discrepancy for orphaned Q subscription, none found")
	}
}

func contains(s, substr string) bool {
	return len(s) >= len(substr) && (s == substr || len(substr) > 0 && containsSubstr(s, substr))
}

func containsSubstr(s, substr string) bool {
	for i := 0; i+len(substr) <= len(s); i++ {
		if s[i:i+len(substr)] == substr {
			return true
		}
	}
	return false
}

func TestReconcileTopology_FileBindings(t *testing.T) {
	updatedFiles := make(map[string]map[string]any)
	updatedCollections := make(map[string]map[string]any)

	mockServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch {
		case r.URL.Path == "/api/subs":
			w.WriteHeader(http.StatusOK)
			w.Write([]byte(`{"status":"success","data":[
				{"name":"ashan-transit","displayName":"Transit","source":"local","content":"vless://1"},
				{"name":"ashan-us-resi","displayName":"US Resi","source":"local","content":"socks5://2"},
				{"name":"ashan-jp-resi","displayName":"JP Resi","source":"local","content":"socks5://3"},
				{"name":"ashan-other","displayName":"Other","source":"local","content":"socks5://4"},
				{"name":"ashan-china-leak","displayName":"Leak","source":"local","content":"vless://5"},
				{"name":"TestAirport","displayName":"TestAirport","source":"remote","url":"https://example.com"}
			]}`))
		case r.URL.Path == "/api/collections":
			w.WriteHeader(http.StatusOK)
			w.Write([]byte(`{"status":"success","data":[
				{"name":"ashan-master","displayName":"Ashan 全量全家桶","subscriptions":["ashan-transit","ashan-us-resi","ashan-jp-resi","ashan-other","ashan-china-leak","TestAirport"]},
				{"name":"Q-汇总","displayName":"Q 组合订阅","subscriptions":["ashan-transit","ashan-us-resi","ashan-jp-resi","ashan-other","ashan-china-leak","TestAirport"]}
			]}`))
		case r.URL.Path == "/api/files":
			w.WriteHeader(http.StatusOK)
			// 模拟文件错配：ashan/Ashan 错误绑定了 Q-汇总，q 错误绑定了 ashan-纯净
			w.Write([]byte(`{"status":"success","data":[
				{"name":"ashan","displayName":"ashan","sourceName":"Q-汇总"},
				{"name":"Ashan","displayName":"Ashan","sourceName":"Q-汇总"},
				{"name":"Q","displayName":"Q","sourceName":"Q-汇总"},
				{"name":"q","displayName":"q","sourceName":"ashan-纯净"}
			]}`))
		case strings.HasPrefix(r.URL.Path, "/api/file/"):
			fName := strings.TrimPrefix(r.URL.Path, "/api/file/")
			var payload map[string]any
			_ = json.NewDecoder(r.Body).Decode(&payload)
			updatedFiles[fName] = payload
			w.WriteHeader(http.StatusOK)
			w.Write([]byte(`{"status":"success"}`))
		case strings.HasPrefix(r.URL.Path, "/api/collection/"):
			cName := strings.TrimPrefix(r.URL.Path, "/api/collection/")
			var payload map[string]any
			_ = json.NewDecoder(r.Body).Decode(&payload)
			updatedCollections[cName] = payload
			w.WriteHeader(http.StatusOK)
			w.Write([]byte(`{"status":"success"}`))
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer mockServer.Close()

	cfg := &config.SubStoreConfig{
		Enabled:         true,
		URL:             mockServer.URL,
		ExternalSources: []string{"TestAirport"},
	}
	client := NewClient(cfg)

	audit, err := client.ReconcileTopology(context.Background())
	if err != nil {
		t.Fatalf("ReconcileTopology failed: %v", err)
	}

	// 验证 ashan 和 Ashan 是否被自动修复并绑定回 ashan-master 全量全家桶集合
	if updatedFiles["ashan"]["sourceName"] != "ashan-master" {
		t.Errorf("Expected ashan to be reconciled to ashan-master, got %v", updatedFiles["ashan"])
	}
	if updatedFiles["Ashan"]["sourceName"] != "ashan-master" {
		t.Errorf("Expected Ashan to be reconciled to ashan-master, got %v", updatedFiles["Ashan"])
	}
	// 验证 q 是否被自动修复并绑定回 Q-汇总
	if updatedFiles["q"]["sourceName"] != "Q-汇总" {
		t.Errorf("Expected q to be reconciled to Q-汇总, got %v", updatedFiles["q"])
	}

	// 验证 Q-汇总 混入的家宽节点是否被彻底剔除净化
	if qCol, ok := updatedCollections["Q-汇总"]; ok {
		subs, _ := qCol["subscriptions"].([]string)
		for _, s := range subs {
			if strings.Contains(s, "resi") || strings.Contains(s, "china-leak") {
				t.Errorf("Expected residential subs to be purged from Q-汇总, found: %s", s)
			}
		}
	} else {
		t.Errorf("Expected Q-汇总 to be updated and cleansed")
	}

	if len(audit.ActionsTaken) < 3 {
		t.Errorf("Expected at least 3 actions taken, got %d: %v", len(audit.ActionsTaken), audit.ActionsTaken)
	}
}

func TestAuditTopology_FiveGroupQSummary(t *testing.T) {
	mockServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/api/subs":
			w.WriteHeader(http.StatusOK)
			w.Write([]byte(`{"status":"success","data":[
				{"name":"ashan-transit","displayName":"Transit","source":"local","content":"vless://1"},
				{"name":"ashan-us-resi","displayName":"US Resi","source":"local","content":"socks5://2"},
				{"name":"ashan-jp-resi","displayName":"JP Resi","source":"local","content":"socks5://3"},
				{"name":"ashan-other","displayName":"Other","source":"local","content":"socks5://4"},
				{"name":"ashan-china-leak","displayName":"Leak","source":"local","content":"vless://5"},
				{"name":"TestAirport","displayName":"TestAirport","source":"remote","url":"https://example.com"}
			]}`))
		case "/api/collections":
			w.WriteHeader(http.StatusOK)
			w.Write([]byte(`{"status":"success","data":[
				{"name":"ashan-master","displayName":"Ashan 全量全家桶","subscriptions":["ashan-transit","ashan-us-resi","ashan-jp-resi","ashan-other","ashan-china-leak","TestAirport"]},
				{"name":"Q-汇总","displayName":"Q 骨干轻量组","subscriptions":["ashan-transit","TestAirport"]}
			]}`))
		case "/api/files":
			w.WriteHeader(http.StatusOK)
			w.Write([]byte(`{"status":"success","data":[
				{"name":"ashan","displayName":"ashan","sourceName":"ashan-master"},
				{"name":"Ashan","displayName":"Ashan","sourceName":"ashan-master"},
				{"name":"Q","displayName":"Q","sourceName":"Q-汇总"},
				{"name":"q","displayName":"q","sourceName":"Q-汇总"}
			]}`))
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer mockServer.Close()

	cfg := &config.SubStoreConfig{
		Enabled:         true,
		URL:             mockServer.URL,
		ExternalSources: []string{"TestAirport"},
	}
	client := NewClient(cfg)

	audit, err := client.AuditTopology(context.Background())
	if err != nil {
		t.Fatalf("AuditTopology failed: %v", err)
	}

	if !audit.Healthy {
		t.Errorf("Expected topology with five-group Q-汇总 to be healthy, got discrepancies: %v", audit.Discrepancies)
	}
	if len(audit.Discrepancies) != 0 {
		t.Errorf("Expected 0 discrepancies, got %d: %v", len(audit.Discrepancies), audit.Discrepancies)
	}
}

func TestDeleteItem_IdempotentOn404(t *testing.T) {
	mockServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodDelete {
			w.WriteHeader(http.StatusMethodNotAllowed)
			return
		}
		switch r.URL.Path {
		case "/api/sub/existing-sub":
			w.WriteHeader(http.StatusOK)
		case "/api/sub/non-existing-sub":
			w.WriteHeader(http.StatusNotFound)
			w.Write([]byte(`{"status":"error","message":"subscription not found"}`))
		case "/api/sub/broken-sub":
			w.WriteHeader(http.StatusInternalServerError)
			w.Write([]byte(`{"status":"error","message":"database crash"}`))
		case "/api/sub/notfound-500-sub":
			w.WriteHeader(http.StatusInternalServerError)
			w.Write([]byte(`{"status":"failed","error":{"code":"RESOURCE_NOT_FOUND","type":"ResourceNotFoundError","message":"Subscription does not exist!"}}`))
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer mockServer.Close()

	client := NewClient(&config.SubStoreConfig{
		Enabled: true,
		URL:     mockServer.URL,
	})

	// 1. 200 OK should succeed
	if err := client.DeleteItem(context.Background(), "subs", "existing-sub"); err != nil {
		t.Fatalf("expected nil for 200 OK delete, got: %v", err)
	}

	// 2. 404 Not Found should be treated as success (idempotent delete)
	if err := client.DeleteItem(context.Background(), "subs", "non-existing-sub"); err != nil {
		t.Fatalf("expected nil (idempotent) for 404 Not Found delete, got: %v", err)
	}

	// 3. 500 with ResourceNotFoundError should also be treated as success (idempotent delete)
	if err := client.DeleteItem(context.Background(), "subs", "notfound-500-sub"); err != nil {
		t.Fatalf("expected nil (idempotent) for 500 ResourceNotFoundError delete, got: %v", err)
	}

	// 4. 500 Internal Server Error with general crash should still return an error
	if err := client.DeleteItem(context.Background(), "subs", "broken-sub"); err == nil {
		t.Fatalf("expected error for 500 error, got nil")
	}
}

func TestReconcileTopology_DynamicExternalAirports(t *testing.T) {
	tmpDir := t.TempDir()
	extFile := filepath.Join(tmpDir, "external_sources.json")
	restore := SetExternalSourcesFileForTest(extFile)
	defer restore()

	updatedCollections := make(map[string]map[string]any)

	mockServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch {
		case r.URL.Path == "/api/subs":
			w.WriteHeader(http.StatusOK)
			w.Write([]byte(`{"status":"success","data":[
				{"name":"ashan-transit","content":"vless://1"},
				{"name":"my-custom-airport","content":"vless://custom"}
			]}`))
		case r.URL.Path == "/api/collections":
			w.WriteHeader(http.StatusOK)
			// ashan-纯净 mistakenly has my-custom-airport
			w.Write([]byte(`{"status":"success","data":[
				{"name":"ashan-纯净","subscriptions":["ashan-transit","my-custom-airport"]},
				{"name":"col-q","subscriptions":["ashan-transit","ashan-us-resi"]},
				{"name":"col-ashan","subscriptions":["ashan-transit"]}
			]}`))
		case r.URL.Path == "/api/files":
			w.WriteHeader(http.StatusOK)
			w.Write([]byte(`{"status":"success","data":[]}`))
		case strings.HasPrefix(r.URL.Path, "/api/collection/"):
			cName := strings.TrimPrefix(r.URL.Path, "/api/collection/")
			var payload map[string]any
			_ = json.NewDecoder(r.Body).Decode(&payload)
			updatedCollections[cName] = payload
			w.WriteHeader(http.StatusOK)
			w.Write([]byte(`{"status":"success"}`))
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer mockServer.Close()

	client := NewClient(&config.SubStoreConfig{
		Enabled: true,
		URL:     mockServer.URL,
	})

	// Configure dynamic external airport
	if err := client.SetExternalSources([]string{"my-custom-airport"}); err != nil {
		t.Fatalf("SetExternalSources failed: %v", err)
	}

	audit, err := client.AuditTopology(context.Background())
	if err != nil {
		t.Fatalf("AuditTopology failed: %v", err)
	}
	if audit.Healthy {
		t.Errorf("expected audit to be unhealthy because ashan-纯净 contains my-custom-airport")
	}

	_, err = client.ReconcileTopology(context.Background())
	if err != nil {
		t.Fatalf("ReconcileTopology failed: %v", err)
	}

	// 1. ashan-纯净 must have my-custom-airport removed
	pureCol := updatedCollections["ashan-纯净"]
	if subs, ok := pureCol["subscriptions"].([]string); ok {
		for _, s := range subs {
			if s == "my-custom-airport" || s == "TestAirport" {
				t.Errorf("ashan-纯净 should not contain airport %s", s)
			}
		}
	}

	// 2. col-q should contain my-custom-airport and not resi
	qCol := updatedCollections["col-q"]
	if subs, ok := qCol["subscriptions"].([]string); ok {
		hasCustom := false
		for _, s := range subs {
			if s == "my-custom-airport" {
				hasCustom = true
			}
			if strings.Contains(s, "resi") {
				t.Errorf("col-q should not contain resi %s", s)
			}
		}
		if !hasCustom {
			t.Errorf("col-q should contain dynamic airport my-custom-airport, got %v", subs)
		}
	}
}

func TestUpdateFile_FallbackOn403(t *testing.T) {
	var fallbackHit bool
	primaryServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusForbidden)
		w.Write([]byte("WAF 403 Forbidden"))
	}))
	defer primaryServer.Close()

	fallbackServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		fallbackHit = true
		w.WriteHeader(http.StatusOK)
		w.Write([]byte(`{"status":"success"}`))
	}))
	defer fallbackServer.Close()

	cfg := &config.SubStoreConfig{
		Enabled:     true,
		URL:         primaryServer.URL,
		FallbackURL: fallbackServer.URL,
	}
	client := NewClient(cfg)

	err := client.UpdateFile(context.Background(), "test-file", map[string]any{"key": "value"})
	if err != nil {
		t.Fatalf("expected UpdateFile to succeed via fallback, got error: %v", err)
	}
	if !fallbackHit {
		t.Errorf("expected fallbackServer to be hit on 403 from primary")
	}
}

func TestAuditTopology_BusinessCollectionAndFileValidation(t *testing.T) {
	mockServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/api/subs":
			w.WriteHeader(http.StatusOK)
			w.Write([]byte(`{"status":"success","data":[
				{"name":"ashan-transit","displayName":"Transit","source":"local","content":"vless://1"},
				{"name":"ashan-us-resi","displayName":"US Resi","source":"local","content":"socks5://2"},
				{"name":"ashan-jp-resi","displayName":"JP Resi","source":"local","content":"socks5://3"},
				{"name":"ashan-other","displayName":"Other","source":"local","content":"socks5://4"},
				{"name":"ashan-china-leak","displayName":"Leak","source":"local","content":"vless://5"},
				{"name":"TestAirport","displayName":"TestAirport","source":"remote","url":"https://example.com"}
			]}`))
		case "/api/collections":
			w.WriteHeader(http.StatusOK)
			// 模拟错配：col-business 混入了外部商业机场 "TestAirport"
			w.Write([]byte(`{"status":"success","data":[
				{"name":"col-ashan","displayName":"Ashan 全量全家桶","subscriptions":["ashan-transit","ashan-us-resi","ashan-jp-resi","ashan-other","ashan-china-leak","TestAirport"]},
				{"name":"col-q","displayName":"Q 骨干轻量组","subscriptions":["ashan-transit","TestAirport"]},
				{"name":"col-business","displayName":"Business 纯自建商务合集","subscriptions":["ashan-transit","ashan-us-resi","ashan-jp-resi","ashan-other","TestAirport"]}
			]}`))
		case "/api/files":
			w.WriteHeader(http.StatusOK)
			// 模拟文件缺失与错配：只有 ashan 和 Q，缺少 business 文件
			w.Write([]byte(`{"status":"success","data":[
				{"name":"ashan","displayName":"ashan","sourceName":"col-ashan"},
				{"name":"Q","displayName":"Q","sourceName":"col-q"}
			]}`))
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer mockServer.Close()

	cfg := &config.SubStoreConfig{
		Enabled:         true,
		URL:             mockServer.URL,
		ExternalSources: []string{"TestAirport"},
	}
	client := NewClient(cfg)

	audit, err := client.AuditTopology(context.Background())
	if err != nil {
		t.Fatalf("AuditTopology failed: %v", err)
	}

	if audit.Healthy {
		t.Errorf("Expected topology to be unhealthy due to business discrepancies, got healthy")
	}

	hasBizAirportPollution := false
	hasBizFileMissing := false
	for _, d := range audit.Discrepancies {
		if strings.Contains(d, "col-business") && strings.Contains(d, "商业机场") {
			hasBizAirportPollution = true
		}
		if strings.Contains(d, "business") && strings.Contains(d, "缺少核心") {
			hasBizFileMissing = true
		}
	}

	if !hasBizAirportPollution {
		t.Errorf("Expected discrepancy for col-business airport pollution, got: %v", audit.Discrepancies)
	}
	if !hasBizFileMissing {
		t.Errorf("Expected discrepancy for missing business file, got: %v", audit.Discrepancies)
	}
}

func TestReconcileTopology_AutoCreateMissingCoreCollectionsAndFiles(t *testing.T) {
	createdCollections := make(map[string]map[string]any)
	createdFiles := make(map[string]map[string]any)

	mockServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch {
		case r.URL.Path == "/api/subs":
			w.WriteHeader(http.StatusOK)
			w.Write([]byte(`{"status":"success","data":[
				{"name":"ashan-transit","displayName":"Transit","source":"local","content":"vless://1"},
				{"name":"ashan-us-resi","displayName":"US Resi","source":"local","content":"socks5://2"},
				{"name":"ashan-jp-resi","displayName":"JP Resi","source":"local","content":"socks5://3"},
				{"name":"ashan-other","displayName":"Other","source":"local","content":"socks5://4"},
				{"name":"ashan-china-leak","displayName":"Leak","source":"local","content":"vless://5"},
				{"name":"TestAirport","displayName":"TestAirport","source":"remote","url":"https://example.com"}
			]}`))
		case r.URL.Path == "/api/collections":
			w.WriteHeader(http.StatusOK)
			// Return initially empty or updated collections
			colList := make([]map[string]any, 0)
			for name, payload := range createdCollections {
				colList = append(colList, map[string]any{
					"name":          name,
					"subscriptions": payload["subscriptions"],
				})
			}
			data, _ := json.Marshal(map[string]any{
				"status": "success",
				"data":   colList,
			})
			w.Write(data)
		case r.URL.Path == "/api/files":
			w.WriteHeader(http.StatusOK)
			fileList := make([]map[string]any, 0)
			for name, payload := range createdFiles {
				fileList = append(fileList, map[string]any{
					"name":       name,
					"sourceName": payload["sourceName"],
				})
			}
			data, _ := json.Marshal(map[string]any{
				"status": "success",
				"data":   fileList,
			})
			w.Write(data)
		case strings.HasPrefix(r.URL.Path, "/api/collection/"):
			cName := strings.TrimPrefix(r.URL.Path, "/api/collection/")
			var payload map[string]any
			_ = json.NewDecoder(r.Body).Decode(&payload)
			createdCollections[cName] = payload
			w.WriteHeader(http.StatusOK)
			w.Write([]byte(`{"status":"success"}`))
		case strings.HasPrefix(r.URL.Path, "/api/file/"):
			fName := strings.TrimPrefix(r.URL.Path, "/api/file/")
			var payload map[string]any
			_ = json.NewDecoder(r.Body).Decode(&payload)
			createdFiles[fName] = payload
			w.WriteHeader(http.StatusOK)
			w.Write([]byte(`{"status":"success"}`))
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer mockServer.Close()

	cfg := &config.SubStoreConfig{
		Enabled:         true,
		URL:             mockServer.URL,
		ExternalSources: []string{"TestAirport"},
	}
	client := NewClient(cfg)

	finalAudit, err := client.ReconcileTopology(context.Background())
	if err != nil {
		t.Fatalf("ReconcileTopology failed: %v", err)
	}

	// 1. Verify collections were created
	if _, ok := createdCollections["col-q"]; !ok {
		t.Errorf("Expected col-q collection to be created, created collections: %v", createdCollections)
	}
	if _, ok := createdCollections["col-ashan"]; !ok {
		t.Errorf("Expected col-ashan collection to be created, created collections: %v", createdCollections)
	}
	if _, ok := createdCollections["col-business"]; !ok {
		t.Errorf("Expected col-business collection to be created, created collections: %v", createdCollections)
	}

	// 2. Verify files were created
	if _, ok := createdFiles["Q"]; !ok {
		t.Errorf("Expected Q file to be created, created files: %v", createdFiles)
	}
	if _, ok := createdFiles["ashan"]; !ok {
		t.Errorf("Expected ashan file to be created, created files: %v", createdFiles)
	}
	if _, ok := createdFiles["business"]; !ok {
		t.Errorf("Expected business file to be created, created files: %v", createdFiles)
	}

	// 3. Verify final audit is fully healthy
	if !finalAudit.Healthy {
		t.Errorf("Expected final audit to be healthy after auto-reconciliation, got discrepancies: %v", finalAudit.Discrepancies)
	}
}

func TestReconcileTopology_AutoPurgeLegacyAndConflictingSubscriptions(t *testing.T) {
	deletedSubs := make(map[string]bool)

	// Mock collections & files
	collections := []CollectionItem{
		{Name: "col-q", DisplayName: "Q", Subscriptions: []string{"ashan-transit", "TestAirport"}},
		{Name: "col-ashan", DisplayName: "Ashan", Subscriptions: []string{"ashan-transit", "ashan-us-resi", "ashan-jp-resi", "ashan-other", "ashan-china-leak", "TestAirport"}},
		{Name: "col-business", DisplayName: "Business", Subscriptions: []string{"ashan-transit", "ashan-us-resi", "ashan-jp-resi", "ashan-other", "ashan-china-leak"}},
	}
	files := []FileItem{
		{Name: "Q", SourceName: "col-q"},
		{Name: "ashan", SourceName: "col-ashan"},
		{Name: "business", SourceName: "col-business"},
	}

	mockServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/api/subs":
			// Return active subs plus legacy and conflicting orphan subs
			subs := []SubscriptionItem{
				{Name: "ashan-transit"},
				{Name: "ashan-us-resi"},
				{Name: "ashan-jp-resi"},
				{Name: "ashan-other"},
				{Name: "ashan-china-leak"},
				{Name: "TestAirport"},
			}
			if !deletedSubs["ashan-residential"] {
				subs = append(subs, SubscriptionItem{Name: "ashan-residential"})
			}
			if !deletedSubs["ashan-clean"] {
				subs = append(subs, SubscriptionItem{Name: "ashan-clean"})
			}
			if !deletedSubs["Q"] {
				subs = append(subs, SubscriptionItem{Name: "Q"})
			}
			data, _ := json.Marshal(map[string]any{"status": "success", "data": subs})
			w.Write(data)
		case r.Method == http.MethodGet && r.URL.Path == "/api/collections":
			data, _ := json.Marshal(map[string]any{"status": "success", "data": collections})
			w.Write(data)
		case r.Method == http.MethodGet && r.URL.Path == "/api/files":
			data, _ := json.Marshal(map[string]any{"status": "success", "data": files})
			w.Write(data)
		case r.Method == http.MethodDelete && strings.HasPrefix(r.URL.Path, "/api/sub/"):
			subName := strings.TrimPrefix(r.URL.Path, "/api/sub/")
			deletedSubs[subName] = true
			w.WriteHeader(http.StatusOK)
			w.Write([]byte(`{"status":"success"}`))
		default:
			w.WriteHeader(http.StatusOK)
			w.Write([]byte(`{"status":"success"}`))
		}
	}))
	defer mockServer.Close()

	cfg := &config.SubStoreConfig{
		Enabled:         true,
		URL:             mockServer.URL,
		ExternalSources: []string{"TestAirport"},
	}
	client := NewClient(cfg)

	// 1. Initial audit should be unhealthy and identify legacy / conflict discrepancies
	initialAudit, err := client.AuditTopology(context.Background())
	if err != nil {
		t.Fatalf("AuditTopology failed: %v", err)
	}
	if initialAudit.Healthy {
		t.Errorf("Expected initial audit to be unhealthy due to legacy & conflict subs, got healthy")
	}

	foundLegacy := false
	foundConflict := false
	for _, d := range initialAudit.Discrepancies {
		if strings.Contains(d, "ashan-residential") && strings.Contains(d, "历史三层架构遗留订阅") {
			foundLegacy = true
		}
		if strings.Contains(d, "Q") && strings.Contains(d, "与核心输出文件名冲突") {
			foundConflict = true
		}
	}
	if !foundLegacy {
		t.Errorf("Expected discrepancy identifying ashan-residential as legacy sub, got: %v", initialAudit.Discrepancies)
	}
	if !foundConflict {
		t.Errorf("Expected discrepancy identifying Q as file conflict orphan, got: %v", initialAudit.Discrepancies)
	}

	// 2. Run ReconcileTopology - it must auto-purge the legacy and conflict subs
	finalAudit, err := client.ReconcileTopology(context.Background())
	if err != nil {
		t.Fatalf("ReconcileTopology failed: %v", err)
	}

	if !deletedSubs["ashan-residential"] {
		t.Errorf("Expected ashan-residential to be deleted during reconciliation")
	}
	if !deletedSubs["ashan-clean"] {
		t.Errorf("Expected ashan-clean to be deleted during reconciliation")
	}
	if !deletedSubs["Q"] {
		t.Errorf("Expected conflicting orphan sub Q to be deleted during reconciliation")
	}

	// 3. Final audit after reconciliation must be 100% healthy
	if !finalAudit.Healthy {
		t.Errorf("Expected final audit to be healthy after auto-reconciliation, got discrepancies: %v", finalAudit.Discrepancies)
	}
}
