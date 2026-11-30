package api

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"vpn-probe/internal/config"
	"vpn-probe/internal/version"
)

// /api/version 必须免鉴权可用（顶栏徽标在登录前后都能取到版本），且不泄露配置。
func TestVersionEndpointIsPublic(t *testing.T) {
	ResetAuthTracker()
	cfg := &config.Config{Server: config.ServerConfig{AuthToken: "secret-token"}}
	srv := NewAPIServer(cfg, nil, nil, nil, nil, nil, nil)

	req := httptest.NewRequest(http.MethodGet, "/api/version", nil)
	resp, err := srv.app.Test(req, 5000)
	if err != nil {
		t.Fatalf("request failed: %v", err)
	}
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("expected 200 without token, got %d", resp.StatusCode)
	}
	var body map[string]string
	if err := json.NewDecoder(resp.Body).Decode(&body); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if body["service"] != "vpn-probe" {
		t.Fatalf("unexpected service: %q", body["service"])
	}
	if body["version"] == "" {
		t.Fatalf("version must be present (got empty)")
	}
	if _, leaked := body["auth_token"]; leaked {
		t.Fatalf("version endpoint must not leak credentials")
	}
}

func TestHealthCarriesVersion(t *testing.T) {
	ResetAuthTracker()
	version.Version = "v9.9.9-test"
	version.Commit = "abc1234"
	cfg := &config.Config{}
	srv := NewAPIServer(cfg, nil, nil, nil, nil, nil, nil)

	req := httptest.NewRequest(http.MethodGet, "/health", nil)
	resp, err := srv.app.Test(req, 5000)
	if err != nil {
		t.Fatalf("request failed: %v", err)
	}
	var body map[string]any
	if err := json.NewDecoder(resp.Body).Decode(&body); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if body["version"] != "v9.9.9-test" || body["commit"] != "abc1234" {
		t.Fatalf("health must expose build metadata, got %v", body)
	}
	// config_warnings 必须是数组（配置自洽性问题要能随健康检查暴露，而不是只进 stderr）
	if _, ok := body["config_warnings"].([]any); !ok {
		t.Fatalf("health must expose config_warnings as a list, got %T", body["config_warnings"])
	}
}
