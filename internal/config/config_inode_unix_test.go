//go:build !windows

package config

import (
	"os"
	"syscall"
	"testing"
)

func assertSameInodeIfSupported(t *testing.T, before, after os.FileInfo) {
	t.Helper()
	st1, ok1 := before.Sys().(*syscall.Stat_t)
	st2, ok2 := after.Sys().(*syscall.Stat_t)
	if ok1 && ok2 && st1.Ino != st2.Ino {
		t.Errorf("expected in-place write to preserve inode (bind-mount compatibility), before=%d after=%d", st1.Ino, st2.Ino)
	}
}
