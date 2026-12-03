package healer

import (
	"os"
	"path/filepath"
	"testing"

	"vpn-probe/internal/logger"
)

func TestMain(m *testing.M) {
	tmpDir, tmpErr := os.MkdirTemp("", "vpn-probe-healer-test-*")
	if tmpErr == nil {
		_ = os.Setenv("VPN_PROBE_CONFIG_BACKUP_DIR", filepath.Join(tmpDir, "config-backups"))
		_, _ = logger.Init("warn", filepath.Join(tmpDir, "vpn-probe.log"))
	}

	code := m.Run()

	if l := logger.Get(); l != nil {
		l.Close()
	}
	if tmpErr == nil && tmpDir != "" {
		_ = os.RemoveAll(tmpDir)
	}
	os.Exit(code)
}
