package publish

import (
	"os"
	"path/filepath"
	"testing"

	"vpn-probe/internal/logger"
)

func TestMain(m *testing.M) {
	tmpDir, tmpErr := os.MkdirTemp("", "vpn-probe-publish-test-*")
	if tmpErr == nil {
		_ = os.Setenv("VPN_PROBE_PUBLISH_JOBS", filepath.Join(tmpDir, "publish_jobs.json"))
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
