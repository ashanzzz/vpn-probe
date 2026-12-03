package classifier

import (
	"os"
	"path/filepath"
	"testing"

	"vpn-probe/internal/logger"
)

func TestMain(m *testing.M) {
	tmpDir, tmpErr := os.MkdirTemp("", "vpn-probe-classifier-test-*")
	if tmpErr == nil {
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
