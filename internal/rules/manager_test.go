package rules

import (
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestGenerateJSSyntax(t *testing.T) {
	tmpDir, err := os.MkdirTemp("", "rules-test-*")
	if err != nil {
		t.Fatalf("create tmp dir: %v", err)
	}
	defer os.RemoveAll(tmpDir)

	rulePath := filepath.Join(tmpDir, "rules.json")
	mgr, err := NewManager(rulePath)
	if err != nil {
		t.Fatalf("new manager: %v", err)
	}
	if err := mgr.AddDirectDomain("example.com"); err != nil {
		t.Fatalf("add direct domain: %v", err)
	}

	js := mgr.GenerateJS()
	if js == "" {
		t.Fatalf("expected non-empty JS string")
	}

	// 1. 结构与关键字完整性校验
	expectedSnippets := []string{
		"function operator",
		"function transformConfig",
		"return transformConfig(config)",
		"config.dns",
		"example.com",
	}

	for _, s := range expectedSnippets {
		if !strings.Contains(js, s) {
			t.Errorf("generated JS missing expected snippet: %s", s)
		}
	}

	// 2. 括号与大括号配对校验
	openBraces := strings.Count(js, "{")
	closeBraces := strings.Count(js, "}")
	if openBraces != closeBraces {
		t.Errorf("mismatched braces: open=%d, close=%d", openBraces, closeBraces)
	}

	openParens := strings.Count(js, "(")
	closeParens := strings.Count(js, ")")
	if openParens != closeParens {
		t.Errorf("mismatched parentheses: open=%d, close=%d", openParens, closeParens)
	}

	// 3. 若系统安装了 node，执行真实语法校验 (node -c)
	if nodePath, err := exec.LookPath("node"); err == nil {
		jsFile := filepath.Join(tmpDir, "test.js")
		if err := os.WriteFile(jsFile, []byte(js), 0644); err == nil {
			cmd := exec.Command(nodePath, "-c", jsFile)
			out, err := cmd.CombinedOutput()
			if err != nil {
				t.Fatalf("node syntax check failed: %v\nOutput: %s", err, string(out))
			}
		}
	}
}

func TestManagerRuleUpdates(t *testing.T) {
	tmpDir, err := os.MkdirTemp("", "rules-test-*")
	if err != nil {
		t.Fatalf("create tmp dir: %v", err)
	}
	defer os.RemoveAll(tmpDir)

	rulePath := filepath.Join(tmpDir, "rules.json")
	mgr, err := NewManager(rulePath)
	if err != nil {
		t.Fatalf("new manager: %v", err)
	}

	if err := mgr.AddDirectDomain("test.example.com"); err != nil {
		t.Fatalf("add direct domain: %v", err)
	}

	cfg := mgr.GetConfig()
	found := false
	for _, d := range cfg.DirectDomains {
		if d == "test.example.com" {
			found = true
			break
		}
	}
	if !found {
		t.Fatalf("expected direct domain 'test.example.com' to be present")
	}

	js := mgr.GenerateJS()
	if !strings.Contains(js, "test.example.com") {
		t.Fatalf("expected generated JS to contain 'test.example.com'")
	}
}

func TestGetBridgedConvertJS(t *testing.T) {
	tmpDir := t.TempDir()
	mgr, err := NewManager(filepath.Join(tmpDir, "rules.json"))
	if err != nil {
		t.Fatalf("new manager: %v", err)
	}

	callCount := 0
	statusCode := 200
	responseBody := "// mock convert.min.js\nconst x = 1;"

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		callCount++
		w.WriteHeader(statusCode)
		_, _ = w.Write([]byte(responseBody))
	}))
	defer server.Close()

	revert := SetConvertUpstreamURLForTest(server.URL)
	defer revert()

	// 1. 测试成功拉取与桥接注入
	res := mgr.GetBridgedConvertJS()
	if !strings.Contains(res, "mock convert.min.js") || !strings.Contains(res, "function operator") {
		t.Fatalf("expected bridged JS, got: %s", res)
	}
	if callCount != 1 {
		t.Fatalf("expected 1 call, got %d", callCount)
	}

	// 2. 测试缓存命中 (不重复发起网络请求)
	resCached := mgr.GetBridgedConvertJS()
	if resCached != res {
		t.Fatalf("expected cached result to match")
	}
	if callCount != 1 {
		t.Fatalf("expected still 1 call due to cache, got %d", callCount)
	}

	// 3. 测试上游返回 500 时的优雅降级 (新 manager 无缓存)
	statusCode = 500
	responseBody = "Internal Server Error"
	mgr2, _ := NewManager(filepath.Join(tmpDir, "rules2.json"))
	resFallback := mgr2.GetBridgedConvertJS()
	if !strings.Contains(resFallback, "convert.js fetch fallback") {
		t.Fatalf("expected fallback JS when server returns 500, got: %s", resFallback)
	}
}

func TestManager_AtomicSaveAndDeepCopy(t *testing.T) {
	tmpDir := t.TempDir()
	rulesFile := filepath.Join(tmpDir, "custom_rules.json")

	mgr, err := NewManager(rulesFile)
	if err != nil {
		t.Fatalf("failed to create manager: %v", err)
	}

	// 1. 验证 GetConfig() 返回深拷贝切片，修改切片不影响内部状态
	cfg := mgr.GetConfig()
	initialLen := len(cfg.DirectDomains)
	cfg.DirectDomains = append(cfg.DirectDomains, "tampered.domain.com")
	cfg.CustomRules = append(cfg.CustomRules, "tampered,rule")

	cfg2 := mgr.GetConfig()
	if len(cfg2.DirectDomains) != initialLen {
		t.Errorf("slice leak: modifying DirectDomains affected manager internal state")
	}
	for _, d := range cfg2.DirectDomains {
		if d == "tampered.domain.com" {
			t.Errorf("found tampered domain in manager config")
		}
	}

	// 2. 验证 UpdateConfig 成功后原子写盘，且不存在残留的临时文件
	newCfg := cfg.Clone()
	newCfg.DirectDomains = append(newCfg.DirectDomains, "atomic-test.org")
	if err := mgr.UpdateConfig(newCfg); err != nil {
		t.Fatalf("UpdateConfig failed: %v", err)
	}

	// 检查目录内文件
	entries, err := os.ReadDir(tmpDir)
	if err != nil {
		t.Fatalf("read dir failed: %v", err)
	}
	var tmpFound bool
	for _, e := range entries {
		if strings.HasPrefix(e.Name(), ".custom_rules-") {
			tmpFound = true
		}
	}
	if tmpFound {
		t.Errorf("found dangling temporary file in rules directory")
	}

	// 重新加载验证落盘数据
	mgrReloaded, err := NewManager(rulesFile)
	if err != nil {
		t.Fatalf("reload failed: %v", err)
	}
	reloadedCfg := mgrReloaded.GetConfig()
	hasAtomic := false
	for _, d := range reloadedCfg.DirectDomains {
		if d == "atomic-test.org" {
			hasAtomic = true
			break
		}
	}
	if !hasAtomic {
		t.Errorf("atomic-test.org was not persisted to disk")
	}
}

func TestGenerateJS_QuoteEscapeNoHomeLanAndPausedFallback(t *testing.T) {
	tmpDir := t.TempDir()
	mgr, err := NewManager(filepath.Join(tmpDir, "rules.json"))
	if err != nil {
		t.Fatalf("new manager: %v", err)
	}

	cfg := mgr.GetConfig()
	cfg.DirectDomains = append(cfg.DirectDomains, "quote'test.example.com")
	if err := mgr.UpdateConfig(cfg); err != nil {
		t.Fatalf("update config: %v", err)
	}

	js := mgr.GenerateJS()
	for _, forbidden := range []string{"10.0.0.1", "bind-address", "0.0.0.0:9090", "0.0.0.0:7874"} {
		if strings.Contains(js, forbidden) {
			t.Errorf("generated JS unexpectedly enforces home-router directive %q", forbidden)
		}
	}

	if _, err := exec.LookPath("node"); err != nil {
		t.Skip("node not installed on PATH")
	}

	jsFile := filepath.Join(tmpDir, "custom_patch.js")
	if err := os.WriteFile(jsFile, []byte(js), 0644); err != nil {
		t.Fatalf("write js: %v", err)
	}
	if out, err := exec.Command("node", "-c", jsFile).CombinedOutput(); err != nil {
		t.Fatalf("node -c failed with quoted domain: %v, out: %s", err, string(out))
	}

	harness := js + `
const out = transformConfig({
  proxies: [{ name: "[PAUSED] NodeA" }, { name: "HealthyNode" }],
  "proxy-groups": [
    { name: "OnlyPausedGroup", type: "select", proxies: ["[PAUSED] NodeA"] },
    { name: "选择代理", type: "select", proxies: ["HealthyNode"] }
  ],
  rules: ["MATCH,选择代理"]
});
console.log(JSON.stringify(out["proxy-groups"]));
`
	out, err := exec.Command("node", "-e", harness).CombinedOutput()
	if err != nil {
		t.Fatalf("node harness failed: %v, out: %s", err, string(out))
	}
	if !strings.Contains(string(out), `"OnlyPausedGroup","type":"select","proxies":["DIRECT"]`) && !strings.Contains(string(out), `"proxies":["DIRECT"]`) {
		t.Errorf("expected paused-only group to fallback cleanly to ['DIRECT'], got: %s", string(out))
	}
	if strings.Contains(string(out), "[PAUSED] NodeA") {
		t.Errorf("paused node leaked into proxy-groups: %s", string(out))
	}
}
