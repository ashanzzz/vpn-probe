package vpsmgr

import (
	"os"
	"path/filepath"
	"testing"

	"vpn-probe/internal/logger"
	"vpn-probe/internal/substore"
)

func TestMain(m *testing.M) {
	tmpDir, tmpErr := os.MkdirTemp("", "vpn-probe-vpsmgr-test-*")
	var cleanups []func()
	if tmpErr == nil {
		_ = os.Setenv("VPN_PROBE_CONFIG_BACKUP_DIR", filepath.Join(tmpDir, "config-backups"))
		_ = os.Setenv("VPN_PROBE_SNAPSHOT_DIR", filepath.Join(tmpDir, "snapshots"))
		_ = os.Setenv("VPS_STORE_PATH", filepath.Join(tmpDir, "vps_instances.json"))
		_ = os.Setenv("VPN_PROBE_SSH_KNOWN_HOSTS", filepath.Join(tmpDir, "ssh_known_hosts.json"))
		cleanups = append(cleanups,
			substore.SetModeFileForTest(filepath.Join(tmpDir, "substore_mode.json")),
			substore.SetExternalSourcesFileForTest(filepath.Join(tmpDir, "external_sources.json")),
		)
		_, _ = logger.Init("warn", filepath.Join(tmpDir, "vpn-probe.log"))
	}

	code := m.Run()

	for i := len(cleanups) - 1; i >= 0; i-- {
		cleanups[i]()
	}
	if l := logger.Get(); l != nil {
		l.Close()
	}
	if tmpErr == nil && tmpDir != "" {
		_ = os.RemoveAll(tmpDir)
	}
	os.Exit(code)
}
