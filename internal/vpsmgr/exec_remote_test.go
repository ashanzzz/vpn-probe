package vpsmgr

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func TestHubClient_LoginRetryExecAndProxies(t *testing.T) {
	var loginCalls atomic.Int32
	var execCalls atomic.Int32

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.URL.Path == "/api/auth/login":
			n := loginCalls.Add(1)
			tok := "token-1"
			if n > 1 {
				tok = "token-2"
			}
			_ = json.NewEncoder(w).Encode(hubLoginResponse{Token: tok})
		case r.URL.Path == "/api/instances/vps-1/exec":
			c := execCalls.Add(1)
			auth := r.Header.Get("Authorization")
			if c == 1 && auth == "Bearer token-1" {
				// 第一次故意返回 401 验证自动重登刷新 token 并重试
				w.WriteHeader(http.StatusUnauthorized)
				return
			}
			if auth != "Bearer token-2" {
				w.WriteHeader(http.StatusForbidden)
				return
			}
			_ = json.NewEncoder(w).Encode(map[string]any{
				"stdout":    "ok-from-instance-exec",
				"stderr":    "",
				"exit_code": 0,
			})
		case r.URL.Path == "/api/lazycat/terminal/exec":
			_ = json.NewEncoder(w).Encode(hubExecResponse{
				Status:   "ok",
				Output:   "ok-from-lazycat-pty",
				ExitCode: 0,
			})
		case r.URL.Path == "/api/instances/10674/proxies":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"proxies": []ExtractedProxy{
					{Port: 30021, PublicPort: 25562, Protocol: "vless", Security: "reality", UUID: "u1", PublicKey: "p1"},
				},
			})
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	client := NewHubClient(srv.URL, "user", "pass")
	det := NewDetector(nil)
	det.SetHubClient(client)

	// 1. 非 lazycat 实例在 ExecMode="hub" 时走 /api/instances/{id}/exec，并自动从 401 重登恢复
	out, err := det.RunSSH(&VPSInstance{ID: "vps-1", ProviderID: "akile", ExecMode: "hub"}, "echo hi")
	if err != nil {
		t.Fatalf("RunViaHub for non-lazycat failed: %v", err)
	}
	if out != "ok-from-instance-exec" {
		t.Fatalf("unexpected output: %q", out)
	}
	if loginCalls.Load() < 2 {
		t.Fatalf("expected token refresh login retry on 401, loginCalls=%d", loginCalls.Load())
	}

	// 2. lazycat 实例走 /api/lazycat/terminal/exec（未注入 custom hubExec 时走 client.ExecByInstance）
	outLC, err := det.RunSSH(&VPSInstance{ID: "10674", ProviderID: "lazycat"}, "uname -a")
	if err != nil {
		t.Fatalf("RunViaHub for lazycat failed: %v", err)
	}
	if outLC != "ok-from-lazycat-pty" {
		t.Fatalf("unexpected lazycat output: %q", outLC)
	}

	// 3. :3338 /api/instances/{id}/proxies 结构化读取
	proxies, err := det.InspectInstanceProxiesViaHub(context.Background(), "10674")
	if err != nil || len(proxies) != 1 || proxies[0].PublicPort != 25562 {
		t.Fatalf("InspectInstanceProxiesViaHub unexpected: proxies=%+v err=%v", proxies, err)
	}

	// 4. 空 ID 与缺失 hubClient 错误保护
	if _, err := client.InspectInstanceProxies(context.Background(), ""); err == nil {
		t.Fatalf("expected error on empty instance id")
	}
	emptyDet := NewDetector(nil)
	if _, err := emptyDet.InspectInstanceProxiesViaHub(context.Background(), "10674"); err == nil || !strings.Contains(err.Error(), "not configured") {
		t.Fatalf("expected not configured error, got %v", err)
	}
	if _, err := emptyDet.RunViaHub(&VPSInstance{ID: "10674", ProviderID: "lazycat"}, "id"); err == nil {
		t.Fatalf("expected error when hub executor/client not configured")
	}

	// 5. timeout 参数下界兜底检验
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if out, err := client.Exec(ctx, "10674", "echo 1", 0); err != nil || out != "ok-from-lazycat-pty" {
		t.Fatalf("client.Exec with zero timeout failed: out=%q err=%v", out, err)
	}
}
