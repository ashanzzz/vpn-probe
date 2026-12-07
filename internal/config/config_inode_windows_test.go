//go:build windows

package config

import (
	"os"
	"testing"
)

func assertSameInodeIfSupported(t *testing.T, _, _ os.FileInfo) {
	t.Helper()
}
