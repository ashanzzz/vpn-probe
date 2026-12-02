package logger

import (
	"os"
	"path/filepath"
	"testing"
)

func TestMain(m *testing.M) {
	tmpDir, tmpErr := os.MkdirTemp("", "vpn-probe-logger-test-*")
	if tmpErr == nil {
		_, _ = Init("warn", filepath.Join(tmpDir, "vpn-probe.log"))
	}
	code := m.Run()
	if globalLogger != nil {
		globalLogger.Close()
	}
	if tmpErr == nil && tmpDir != "" {
		_ = os.RemoveAll(tmpDir)
	}
	os.Exit(code)
}
