package config

import (
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
)

func TestLoadConfigEnvOverride(t *testing.T) {
	os.Setenv("VPN_PROBE_AUTH_TOKEN", "env-auth-token")
	os.Setenv("VPN_PROBE_READ_TOKEN", "env-read-token")
	os.Setenv("VPN_PROBE_ADMIN_TOKEN", "env-admin-token")
	defer func() {
		os.Unsetenv("VPN_PROBE_AUTH_TOKEN")
		os.Unsetenv("VPN_PROBE_READ_TOKEN")
		os.Unsetenv("VPN_PROBE_ADMIN_TOKEN")
	}()

	cfg, err := LoadConfig("")
	if err != nil {
		t.Fatalf("load config: %v", err)
	}

	if cfg.Server.AuthToken != "env-auth-token" {
		t.Errorf("expected AuthToken 'env-auth-token', got '%s'", cfg.Server.AuthToken)
	}
	if cfg.Server.ReadToken != "env-read-token" {
		t.Errorf("expected ReadToken 'env-read-token', got '%s'", cfg.Server.ReadToken)
	}
	if cfg.Server.AdminToken != "env-admin-token" {
		t.Errorf("expected AdminToken 'env-admin-token', got '%s'", cfg.Server.AdminToken)
	}
}

func TestLoadConfigResidentialSourceEnvAndYAML(t *testing.T) {
	tmpDir := t.TempDir()
	cfgPath := filepath.Join(tmpDir, "config.yaml")
	yamlContent := `
monitor:
  enabled: true
  residential_source:
    enabled: true
    url: "http://192.168.8.11:3338/api/lazycat/egress-subscriptions?instance_id=11433&format=json&only_mapped=true"
    token: "yaml-token"
    refresh_interval: "3m"
    cache_path: "/tmp/resi.json"
`
	if err := os.WriteFile(cfgPath, []byte(yamlContent), 0600); err != nil {
		t.Fatalf("write yaml: %v", err)
	}

	cfg, err := LoadConfig(cfgPath)
	if err != nil {
		t.Fatalf("load config: %v", err)
	}
	if !cfg.Monitor.ResidentialSource.Enabled {
		t.Fatalf("expected residential_source.enabled=true")
	}
	if cfg.Monitor.ResidentialSource.Token != "yaml-token" {
		t.Fatalf("expected token 'yaml-token', got %q", cfg.Monitor.ResidentialSource.Token)
	}
	if cfg.Monitor.ResidentialSource.RefreshInterval != "3m" {
		t.Fatalf("expected refresh_interval '3m', got %q", cfg.Monitor.ResidentialSource.RefreshInterval)
	}

	os.Setenv("VPN_PROBE_RESIDENTIAL_SOURCE_TOKEN", "env-resi-token")
	os.Setenv("VPN_PROBE_RESIDENTIAL_SOURCE_INTERVAL", "10m")
	defer func() {
		os.Unsetenv("VPN_PROBE_RESIDENTIAL_SOURCE_TOKEN")
		os.Unsetenv("VPN_PROBE_RESIDENTIAL_SOURCE_INTERVAL")
	}()

	cfg2, err := LoadConfig(cfgPath)
	if err != nil {
		t.Fatalf("load config with env: %v", err)
	}
	if cfg2.Monitor.ResidentialSource.Token != "env-resi-token" {
		t.Fatalf("expected env override token 'env-resi-token', got %q", cfg2.Monitor.ResidentialSource.Token)
	}
	if cfg2.Monitor.ResidentialSource.RefreshInterval != "10m" {
		t.Fatalf("expected env override interval '10m', got %q", cfg2.Monitor.ResidentialSource.RefreshInterval)
	}
}

func TestSaveConfigAtomicAndBackup(t *testing.T) {
	tmpDir := t.TempDir()
	backupDir := filepath.Join(tmpDir, "backups")
	t.Setenv("VPN_PROBE_CONFIG_BACKUP_DIR", backupDir)

	cfgPath := filepath.Join(tmpDir, "test-config.yaml")
	cfg := DefaultConfig()
	cfg.Server.Port = 9999

	// 首次保存
	if err := SaveConfig(cfgPath, cfg); err != nil {
		t.Fatalf("first save failed: %v", err)
	}
	statBefore, err := os.Stat(cfgPath)
	if err != nil {
		t.Fatalf("stat before failed: %v", err)
	}

	// 验证文件存在且内容正确
	loaded, err := LoadConfig(cfgPath)
	if err != nil {
		t.Fatalf("load saved config: %v", err)
	}
	if loaded.Server.Port != 9999 {
		t.Errorf("expected port 9999, got %d", loaded.Server.Port)
	}

	// 二次修改保存 (应在 VPN_PROBE_CONFIG_BACKUP_DIR 生成包含旧内容 Port=9999 的备份，不得在旁边落 .bak，且保持 inode)
	cfg.Server.Port = 8888
	if err := SaveConfig(cfgPath, cfg); err != nil {
		t.Fatalf("second save failed: %v", err)
	}

	if _, err := os.Stat(cfgPath + ".bak"); !os.IsNotExist(err) {
		t.Errorf("must NOT leave sidecar .bak beside config file: %s.bak", cfgPath)
	}
	entries, err := os.ReadDir(backupDir)
	if err != nil || len(entries) != 1 {
		t.Fatalf("expected 1 backup file in %s, got %d (err=%v)", backupDir, len(entries), err)
	}
	bakBytes, err := os.ReadFile(filepath.Join(backupDir, entries[0].Name()))
	if err != nil {
		t.Fatalf("read backup file: %v", err)
	}
	if !strings.Contains(string(bakBytes), "port: 9999") || strings.Contains(string(bakBytes), "port: 8888") {
		t.Errorf("backup must hold OLD config (port 9999), not new config! got:\n%s", string(bakBytes))
	}

	statAfter, err := os.Stat(cfgPath)
	if err != nil {
		t.Fatalf("stat after failed: %v", err)
	}
	if st1, ok1 := statBefore.Sys().(*syscall.Stat_t); ok1 {
		if st2, ok2 := statAfter.Sys().(*syscall.Stat_t); ok2 && st1.Ino != st2.Ino {
			t.Errorf("expected in-place write to preserve inode (bind-mount compatibility), before=%d after=%d", st1.Ino, st2.Ino)
		}
	}
	reloaded, err := LoadConfig(cfgPath)
	if err != nil || reloaded.Server.Port != 8888 {
		t.Fatalf("expected updated port 8888, got %+v (err=%v)", reloaded, err)
	}
}

// 同宿主多实例（懒猫 HKG #10674/#10919）URL 端口写错时必须被抓出来，
// 否则握手会打到兄弟实例上、报成 REALITY 公钥校验失败，被误诊为密钥损坏。
func TestCheckPortDrift(t *testing.T) {
	cfg := DefaultConfig()
	cfg.Monitor.Nodes = []MonitoredNode{
		{
			Name:       "HK-HKG3-NAT",
			URL:        "vless://uuid-1@216.236.60.76:25562?security=reality&type=tcp#HK-HKG3-NAT",
			PublicPort: 25562,
		},
		{
			Name:       "HK-HKG3-NAT-919",
			URL:        "vless://uuid-2@216.236.60.76:25562?security=reality&type=tcp#HK-HKG3-NAT-919",
			PublicPort: 58640,
		},
		{
			Name: "JP-ACCK-SB",
			URL:  "vless://uuid-3@45.192.242.72:24444?security=reality&type=tcp#JP-ACCK-SB",
		},
	}

	drift := cfg.CheckPortDrift()
	if len(drift) != 1 {
		t.Fatalf("expected exactly 1 drift, got %d: %+v", len(drift), drift)
	}
	if drift[0].Name != "HK-HKG3-NAT-919" || drift[0].URLPort != 25562 || drift[0].PublicPort != 58640 {
		t.Errorf("unexpected drift entry: %+v", drift[0])
	}
}

func TestCheckDuplicateEndpoints(t *testing.T) {
	cfg := &Config{}
	cfg.Monitor.Nodes = []MonitoredNode{
		{Name: "HK-A", URL: "vless://uuid-a@216.236.60.76:25562?security=reality&sid=0e5b1408"},
		{Name: "HK-B", URL: "vless://uuid-b@216.236.60.76:58640?security=reality&sid=3df48fb4"},
	}
	if got := cfg.CheckDuplicateEndpoints(); len(got) != 0 {
		t.Fatalf("different ports must not be flagged: %+v", got)
	}
	// 端口串台：B 被写成兄弟实例的端口，凭据却不同
	cfg.Monitor.Nodes[1].URL = "vless://uuid-b@216.236.60.76:25562?security=reality&sid=3df48fb4"
	got := cfg.CheckDuplicateEndpoints()
	if len(got) != 1 || got[0].HostPort != "216.236.60.76:25562" {
		t.Fatalf("expected one duplicate-endpoint finding, got %+v", got)
	}
	// 同一节点重复配置（凭据相同）不算串台
	cfg.Monitor.Nodes[1].URL = "vless://uuid-a@216.236.60.76:25562?security=reality&sid=0e5b1408"
	if got := cfg.CheckDuplicateEndpoints(); len(got) != 0 {
		t.Fatalf("identical credentials must not be flagged: %+v", got)
	}
}
