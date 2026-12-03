package api

import (
	"os"
	"path/filepath"
	"testing"

	"vpn-probe/internal/logger"
	"vpn-probe/internal/monitor"
	"vpn-probe/internal/substore"
)

func TestMain(m *testing.M) {
	tmpDir, tmpErr := os.MkdirTemp("", "vpn-probe-api-test-*")
	var cleanups []func()
	if tmpErr == nil {
		_ = os.Setenv("VPN_PROBE_POLICY_STATE", filepath.Join(tmpDir, "policy_sync_state.json"))
		_ = os.Setenv("VPN_PROBE_PUBLISH_JOBS", filepath.Join(tmpDir, "publish_jobs.json"))
		_ = os.Setenv("VPN_PROBE_SNAPSHOT_DIR", filepath.Join(tmpDir, "snapshots"))
		_ = os.Setenv("VPN_PROBE_SPEEDTEST_CONFIG", filepath.Join(tmpDir, "speedtest_config.json"))
		_ = os.Setenv("VPN_PROBE_SUBSTORE_CONFIG", filepath.Join(tmpDir, "substore_config.json"))
		_ = os.Setenv("VPN_PROBE_RESIDENTIAL_CACHE", filepath.Join(tmpDir, "residential_nodes.json"))
		_ = os.Setenv("VPN_PROBE_CONFIG_BACKUP_DIR", filepath.Join(tmpDir, "config-backups"))
		_ = os.Setenv("VPN_PROBE_SSH_KNOWN_HOSTS", filepath.Join(tmpDir, "ssh_known_hosts.json"))
		_ = os.Setenv("VPS_STORE_PATH", filepath.Join(tmpDir, "vps_instances.json"))
		cleanups = append(cleanups,
			monitor.SetCustomGroupsFileForTest(filepath.Join(tmpDir, "custom_groups.json")),
			monitor.SetCustomChainsFileForTest(filepath.Join(tmpDir, "custom_chains.json")),
			monitor.SetNodeMetadataFileForTest(filepath.Join(tmpDir, "node_metadata.json")),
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
