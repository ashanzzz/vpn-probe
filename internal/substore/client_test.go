package substore

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"vpn-probe/internal/config"
	"vpn-probe/internal/model"
)

func TestClient_ConcurrentConfigUpdate(t *testing.T) {
	initialCfg := &config.SubStoreConfig{
		Enabled:         true,
		URL:             "http://initial.example.com",
		GroupSelfOnline: "InitialGroup",
		Token:           "init-token",
	}

	client := NewClient(initialCfg)

	var wg sync.WaitGroup
	workers := 20
	iterations := 200

	// 1. 并发读者
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func(id int) {
			defer wg.Done()
			for j := 0; j < iterations; j++ {
				cfg := client.GetConfig()
				if cfg == nil {
					t.Errorf("worker %d got nil config", id)
					return
				}
				_ = client.getSubscriptionNameForCategory(model.CategorySelfOnline)
				_ = cfg.URL
			}
		}(i)
	}

	// 2. 并发写者 (频繁动态热重载配置)
	for i := 0; i < 5; i++ {
		wg.Add(1)
		go func(id int) {
			defer wg.Done()
			for j := 0; j < iterations; j++ {
				newCfg := &config.SubStoreConfig{
					Enabled:         true,
					URL:             fmt.Sprintf("http://update-%d-%d.example.com", id, j),
					GroupSelfOnline: fmt.Sprintf("Group-%d-%d", id, j),
					Token:           fmt.Sprintf("token-%d-%d", id, j),
				}
				client.UpdateConfig(newCfg)
			}
		}(i)
	}

	wg.Wait()

	finalCfg := client.GetConfig()
	if finalCfg == nil {
		t.Fatal("expected non-nil final config")
	}
}

func TestClient_SetAuth(t *testing.T) {
	tests := []struct {
		name         string
		cfg          *config.SubStoreConfig
		expectAuth   string
		expectKey    string
		expectNoAuth bool
	}{
		{
			name: "Basic Auth only",
			cfg: &config.SubStoreConfig{
				Username: "ashan",
				Password: "password123",
			},
			expectAuth: "Basic YXNoYW46cGFzc3dvcmQxMjM=",
			expectKey:  "",
		},
		{
			name: "Token only",
			cfg: &config.SubStoreConfig{
				Token: "my-secret-token",
			},
			expectAuth: "Bearer my-secret-token",
			expectKey:  "my-secret-token",
		},
		{
			name: "Both Basic Auth and Token",
			cfg: &config.SubStoreConfig{
				Username: "ashan",
				Password: "password123",
				Token:    "my-secret-token",
			},
			expectAuth: "Basic YXNoYW46cGFzc3dvcmQxMjM=",
			expectKey:  "my-secret-token",
		},
		{
			name: "Username with empty password but valid token uses token",
			cfg: &config.SubStoreConfig{
				Username: "ashan",
				Password: "",
				Token:    "fallback-token",
			},
			expectAuth: "Bearer fallback-token",
			expectKey:  "fallback-token",
		},
		{
			name: "Empty credentials",
			cfg: &config.SubStoreConfig{
				Username: "",
				Password: "",
				Token:    "",
			},
			expectNoAuth: true,
		},
		{
			name: "Username with empty password falls back to URL path token",
			cfg: &config.SubStoreConfig{
				URL:      "https://sub.example.org/test-path-token",
				Username: "demo-user",
				Password: "",
				Token:    "",
			},
			expectAuth: "Basic ZGVtby11c2VyOnRlc3QtcGF0aC10b2tlbg==",
			expectKey:  "test-path-token",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			c := NewClient(tc.cfg)
			req, _ := http.NewRequest("GET", "http://example.com/api", nil)
			c.setAuth(req)

			authHeader := req.Header.Get("Authorization")
			apiKeyHeader := req.Header.Get("x-api-key")

			if tc.expectNoAuth {
				if authHeader != "" || apiKeyHeader != "" {
					t.Errorf("expected no auth headers, got auth=%q key=%q", authHeader, apiKeyHeader)
				}
				return
			}

			if authHeader != tc.expectAuth {
				t.Errorf("expected Authorization %q, got %q", tc.expectAuth, authHeader)
			}
			if apiKeyHeader != tc.expectKey {
				t.Errorf("expected x-api-key %q, got %q", tc.expectKey, apiKeyHeader)
			}
		})
	}
}

func TestIsLocalOrTestEndpoint(t *testing.T) {
	localCases := []string{
		"http://127.0.0.1:8080",
		"http://127.0.0.1:3000/api",
		"http://localhost:3001",
		"http://[::1]:3001",
		"http://test.example.com",
		"https://example.com/api/file",
	}
	for _, u := range localCases {
		if !isLocalOrTestEndpoint(u) {
			t.Errorf("expected %s to be recognized as local/test endpoint", u)
		}
	}

	remoteCases := []string{
		"https://sub.example.org",
		"https://cdn.proxy-hub.test/share",
		"http://203.0.113.10:3001",
	}
	for _, u := range remoteCases {
		if isLocalOrTestEndpoint(u) {
			t.Errorf("expected %s to be recognized as remote non-test endpoint", u)
		}
	}
}

func TestClientAndSnapshot_SetHTTPClient(t *testing.T) {
	c := NewClient(&config.SubStoreConfig{Enabled: true})
	customClient := &http.Client{Timeout: 5 * time.Second}
	c.SetHTTPClient(customClient)

	c.mu.RLock()
	if c.httpClient != customClient {
		t.Errorf("SetHTTPClient did not set custom client on Client")
	}
	c.mu.RUnlock()

	// 验证 getHTTPClient 并发读安全与回退默认客户端
	if c.getHTTPClient() != customClient {
		t.Errorf("getHTTPClient did not return custom client")
	}
	c.SetHTTPClient(nil)
	if c.getHTTPClient() == nil {
		t.Errorf("getHTTPClient should return fallback client when nil")
	}
	c.SetHTTPClient(customClient)

	sm := NewSnapshotManager(c, t.TempDir())
	sm.SetHTTPClient(customClient)

	sm.mu.RLock()
	if sm.httpClient != customClient {
		t.Errorf("SetHTTPClient did not set custom client on SnapshotManager")
	}
	sm.mu.RUnlock()
}

func TestClient_SyncThreeTier_EmptyNodes(t *testing.T) {
	patchedSubs := make(map[string]string)
	var mu sync.Mutex

	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPatch && strings.HasPrefix(r.URL.Path, "/api/sub/") {
			subName := strings.TrimPrefix(r.URL.Path, "/api/sub/")
			var body map[string]any
			_ = json.NewDecoder(r.Body).Decode(&body)
			mu.Lock()
			if c, ok := body["content"].(string); ok {
				patchedSubs[subName] = c
			}
			mu.Unlock()
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte(`{"status":"ok"}`))
			return
		}
		if r.Method == http.MethodPatch && strings.HasPrefix(r.URL.Path, "/api/collection/") {
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte(`{"status":"ok"}`))
			return
		}
		w.WriteHeader(http.StatusOK)
	}))
	defer ts.Close()

	cfg := &config.SubStoreConfig{
		Enabled: true,
		URL:     ts.URL,
	}
	c := NewClient(cfg)
	c.SetHTTPClient(ts.Client())

	payload := ThreeTierPayload{
		TransitDirectNodes: []string{},
		ResidentialNodes:   []string{},
		ChainNodes:         []string{},
	}

	err := c.SyncThreeTier(context.Background(), payload)
	if err != nil {
		t.Fatalf("SyncThreeTier failed: %v", err)
	}

	expectedSubs := []string{"ashan-transit-direct", "ashan-resi-direct", "ashan-chain"}
	mu.Lock()
	defer mu.Unlock()
	for _, sub := range expectedSubs {
		content, ok := patchedSubs[sub]
		if !ok {
			t.Errorf("expected subscription %s to be patched, but was not", sub)
			continue
		}
		if content != "" {
			t.Errorf("expected empty string content for %s, got %q", sub, content)
		}
	}
}

func TestClient_DeleteSubscription_Auth(t *testing.T) {
	var receivedAuth string
	var receivedAPIKey string

	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		receivedAuth = r.Header.Get("Authorization")
		receivedAPIKey = r.Header.Get("x-api-key")
		w.WriteHeader(http.StatusOK)
	}))
	defer ts.Close()

	cfg := &config.SubStoreConfig{
		Enabled:  true,
		URL:      ts.URL,
		Username: "admin",
		Password: "secretpassword",
		Token:    "admin-token",
	}
	c := NewClient(cfg)
	c.SetHTTPClient(ts.Client())

	err := c.DeleteSubscription(context.Background(), "test-sub")
	if err != nil {
		t.Fatalf("DeleteSubscription failed: %v", err)
	}

	if !strings.HasPrefix(receivedAuth, "Basic ") {
		t.Errorf("expected Basic auth header, got %q", receivedAuth)
	}
	if receivedAPIKey != "admin-token" {
		t.Errorf("expected x-api-key header 'admin-token', got %q", receivedAPIKey)
	}
}

func TestClient_PurgeLegacyThreeTierSubs(t *testing.T) {
	deletedSubs := make(map[string]bool)
	var mu sync.Mutex

	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		defer mu.Unlock()
		if r.Method == http.MethodDelete {
			parts := strings.Split(r.URL.Path, "/")
			if len(parts) >= 4 {
				deletedSubs[parts[len(parts)-1]] = true
			}
			w.WriteHeader(http.StatusOK)
			return
		}
		w.WriteHeader(http.StatusNotFound)
	}))
	defer ts.Close()

	cfg := &config.SubStoreConfig{
		Enabled:  true,
		URL:      ts.URL,
		Username: "ashan",
		Password: "password",
	}
	c := NewClient(cfg)
	c.SetHTTPClient(ts.Client())

	count, err := c.PurgeLegacyThreeTierSubs(context.Background())
	if err != nil {
		t.Fatalf("PurgeLegacyThreeTierSubs failed: %v", err)
	}
	if count != len(LegacyThreeTierSubNames) {
		t.Errorf("expected %d purged subs, got %d", len(LegacyThreeTierSubNames), count)
	}
	for _, expected := range LegacyThreeTierSubNames {
		if !deletedSubs[expected] {
			t.Errorf("expected sub %q to be deleted, but it was not", expected)
		}
	}
}

func TestClient_PurgeLegacyThreeTierSubs_ResourceNotFoundOn500(t *testing.T) {
	// 模拟 Sub-Store 在资源不存在时返回 500 内部错误，但附带 ResourceNotFoundError
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusInternalServerError)
		_, _ = w.Write([]byte(`{"status":"failed","error":{"code":"RESOURCE_NOT_FOUND","type":"ResourceNotFoundError","message":"Subscription does not exist!"}}`))
	}))
	defer ts.Close()

	cfg := &config.SubStoreConfig{
		Enabled:  true,
		URL:      ts.URL,
		Username: "ashan",
		Password: "password",
	}
	c := NewClient(cfg)
	c.SetHTTPClient(ts.Client())

	count, err := c.PurgeLegacyThreeTierSubs(context.Background())
	if err != nil {
		t.Fatalf("expected PurgeLegacyThreeTierSubs to succeed idempotently on 500 ResourceNotFoundError, got: %v", err)
	}
	if count != len(LegacyThreeTierSubNames) {
		t.Errorf("expected count %d, got %d", len(LegacyThreeTierSubNames), count)
	}
}

func TestResolveFallbackURL(t *testing.T) {
	cases := []struct {
		name     string
		cfg      *config.SubStoreConfig
		envBase  string
		expected string
	}{
		{
			name:     "nil config without env returns empty",
			cfg:      nil,
			expected: "",
		},
		{
			name:     "nil config with env returns env base",
			cfg:      nil,
			envBase:  "http://fallback.local:3001",
			expected: "http://fallback.local:3001",
		},
		{
			name: "token explicitly set",
			cfg: &config.SubStoreConfig{
				URL:         "https://sub.example.com",
				FallbackURL: "http://fallback.local:3001",
				Token:       "mysecret",
			},
			expected: "http://fallback.local:3001/mysecret",
		},
		{
			name: "token with leading slash",
			cfg: &config.SubStoreConfig{
				URL:         "https://sub.example.com",
				FallbackURL: "http://fallback.local:3001/",
				Token:       "/mysecret/",
			},
			expected: "http://fallback.local:3001/mysecret",
		},
		{
			name: "token empty but url path contains token",
			cfg: &config.SubStoreConfig{
				URL:         "https://sub.example.com/secret-path",
				FallbackURL: "http://fallback.local:3001",
				Token:       "",
			},
			expected: "http://fallback.local:3001/secret-path",
		},
		{
			name: "token empty and url path is root",
			cfg: &config.SubStoreConfig{
				URL:         "https://sub.example.com/",
				FallbackURL: "http://fallback.local:3001",
				Token:       "",
			},
			expected: "http://fallback.local:3001",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Setenv("VPN_PROBE_SUBSTORE_FALLBACK_URL", tc.envBase)
			got := ResolveFallbackURL(tc.cfg)
			if got != tc.expected {
				t.Errorf("ResolveFallbackURL() = %q; expected %q", got, tc.expected)
			}
		})
	}
}

func TestClient_SyncFiveGroups_SuccessAndErrorPropagation(t *testing.T) {
	// 1. 成功分支：所有订阅和合集均成功更新
	successServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(`{"status":"ok"}`))
	}))
	defer successServer.Close()

	cfgSuccess := &config.SubStoreConfig{
		Enabled: true,
		URL:     successServer.URL,
	}
	cSuccess := NewClient(cfgSuccess)
	cSuccess.SetHTTPClient(successServer.Client())

	payload := model.FiveGroupPayload{
		TransitNodes: []string{"vless://transit-1"},
		USResiNodes:  []string{"vless://us-1"},
		JPResiNodes:  []string{"vless://jp-1"},
		OtherNodes:   []string{"vless://other-1"},
	}

	err := cSuccess.SyncFiveGroups(context.Background(), payload)
	if err != nil {
		t.Fatalf("expected SyncFiveGroups to succeed, got error: %v", err)
	}

	// 2. 失败分支：部分订阅更新返回 500 错误，验证错误被正确收集与传播，而非静默吞咽
	failServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.Contains(r.URL.Path, "ashan-us-resi") {
			w.WriteHeader(http.StatusInternalServerError)
			_, _ = w.Write([]byte(`{"error":"database disk full"}`))
			return
		}
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(`{"status":"ok"}`))
	}))
	defer failServer.Close()

	cfgFail := &config.SubStoreConfig{
		Enabled: true,
		URL:     failServer.URL,
	}
	cFail := NewClient(cfgFail)
	cFail.SetHTTPClient(failServer.Client())

	failErr := cFail.SyncFiveGroups(context.Background(), payload)
	if failErr == nil {
		t.Fatalf("expected SyncFiveGroups to return error on failed subscription patch, got nil")
	}
	if !strings.Contains(failErr.Error(), "ashan-us-resi") {
		t.Errorf("expected error message to mention 'ashan-us-resi', got: %v", failErr)
	}
}

func TestClient_UpdateSubscription_RetryOn5xx(t *testing.T) {
	// 模拟第一次返回 502 Bad Gateway，第二次返回 200 OK
	attempts := 0
	var mu sync.Mutex

	retryServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !strings.Contains(r.URL.Path, "test-retry-sub") {
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte(`{"status":"ok"}`))
			return
		}
		mu.Lock()
		attempts++
		current := attempts
		mu.Unlock()

		if current == 1 {
			w.WriteHeader(http.StatusBadGateway)
			_, _ = w.Write([]byte(`{"error":"bad gateway"}`))
			return
		}
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(`{"status":"ok"}`))
	}))
	defer retryServer.Close()

	cfg := &config.SubStoreConfig{
		Enabled: true,
		URL:     retryServer.URL,
	}
	c := NewClient(cfg)
	c.SetHTTPClient(retryServer.Client())

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	err := c.UpdateSubscriptionNodes(ctx, "test-retry-sub", []string{"vless://node1"})
	if err != nil {
		t.Fatalf("expected retry on 502 to succeed on second attempt, got: %v", err)
	}

	mu.Lock()
	totalAttempts := attempts
	mu.Unlock()

	if totalAttempts != 2 {
		t.Errorf("expected exactly 2 attempts, got %d", totalAttempts)
	}
}

func TestClient_SyncGroups_EmptyGroupClears(t *testing.T) {
	type patch struct {
		path    string
		content string
	}
	var mu sync.Mutex
	var patches []patch
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body struct {
			Name    string `json:"name"`
			Content string `json:"content"`
		}
		_ = json.NewDecoder(r.Body).Decode(&body)
		mu.Lock()
		patches = append(patches, patch{path: r.URL.Path, content: body.Content})
		mu.Unlock()
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(`{"status":"ok"}`))
	}))
	defer server.Close()

	cfg := &config.SubStoreConfig{
		Enabled:             true,
		URL:                 server.URL,
		GroupSelfOnline:     "sub-online",
		GroupSelfOffline:    "sub-offline",
		GroupExtOnlineClean: "sub-ext-clean",
		// GroupSelfOnlineClean 未配置时回退 GroupSelfOnline（同名合并）
	}
	c := NewClient(cfg)
	c.SetHTTPClient(server.Client())

	groups := NewFullGroupUpdateMap()
	groups[model.CategorySelfOnline] = append(groups[model.CategorySelfOnline], "vless://node-1")
	// CategorySelfOffline / CategoryExtOnlineClean 保持空切片：应显式清零
	// CategoryExtOffline 无订阅映射：应跳过不发请求
	if err := c.SyncGroups(context.Background(), groups); err != nil {
		t.Fatalf("SyncGroups: %v", err)
	}

	mu.Lock()
	defer mu.Unlock()
	byPath := map[string][]string{}
	for _, p := range patches {
		byPath[p.path] = append(byPath[p.path], p.content)
	}
	if got := byPath["/api/sub/sub-online"]; len(got) != 1 || got[0] != "vless://node-1" {
		t.Fatalf("sub-online patches = %v, want single non-empty (empty clean category must not clear merged group)", got)
	}
	if got := byPath["/api/sub/sub-offline"]; len(got) != 1 || got[0] != "" {
		t.Fatalf("sub-offline patches = %v, want single empty-content clear", got)
	}
	if got := byPath["/api/sub/sub-ext-clean"]; len(got) != 1 || got[0] != "" {
		t.Fatalf("sub-ext-clean patches = %v, want single empty-content clear", got)
	}
	if len(patches) != 3 {
		t.Fatalf("expected exactly 3 PATCH requests (unconfigured categories skipped), got %d: %+v", len(patches), patches)
	}
}

func TestClient_ConfigCopyIsolation(t *testing.T) {
	orig := &config.SubStoreConfig{
		Enabled:      true,
		URL:          "http://initial.example.com",
		ShareDomains: []string{"a.example.com"},
	}
	client := NewClient(orig)

	// Mutating caller's struct or slice after NewClient must not alias internal state.
	orig.Enabled = false
	orig.ShareDomains[0] = "mutated.example.com"

	got := client.GetConfig()
	if !got.Enabled || got.URL != "http://initial.example.com" {
		t.Fatalf("expected isolated copy after NewClient, got %+v", got)
	}
	if len(got.ShareDomains) != 1 || got.ShareDomains[0] != "a.example.com" {
		t.Fatalf("expected ShareDomains slice isolation after NewClient, got %v", got.ShareDomains)
	}

	// Mutating GetConfig() return value must not mutate internal state.
	got.Enabled = false
	got.ShareDomains[0] = "tampered.example.com"
	got2 := client.GetConfig()
	if !got2.Enabled || got2.ShareDomains[0] != "a.example.com" {
		t.Fatalf("expected GetConfig() return copy isolation, got %+v", got2)
	}

	// UpdateConfig also copies inputs.
	upd := &config.SubStoreConfig{Enabled: true, URL: "http://next.example.com", Domains: []string{"d1"}}
	client.UpdateConfig(upd)
	upd.URL = "http://tampered.example.com"
	upd.Domains[0] = "d2"
	got3 := client.GetConfig()
	if got3.URL != "http://next.example.com" || len(got3.Domains) != 1 || got3.Domains[0] != "d1" {
		t.Fatalf("expected UpdateConfig isolation, got %+v", got3)
	}
}
