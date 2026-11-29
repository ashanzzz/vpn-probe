package vpsmgr

import (
	"os"
	"path/filepath"
	"testing"
)

// bind mount 的单文件无法 rename 覆盖，原地写入是唯一能落盘的路径。
func TestWriteInPlace_OverwritesBindMountTarget(t *testing.T) {
	dir := t.TempDir()
	target := filepath.Join(dir, "config.yaml")
	if err := os.WriteFile(target, []byte("monitor:\n  nodes: []\n"), 0644); err != nil {
		t.Fatal(err)
	}
	next := []byte("monitor:\n  nodes:\n    - name: HK-HKG3-NAT-919\n")
	if err := writeInPlace(target, next, 0644); err != nil {
		t.Fatalf("writeInPlace failed: %v", err)
	}
	got, err := os.ReadFile(target)
	if err != nil {
		t.Fatal(err)
	}
	if string(got) != string(next) {
		t.Fatalf("content mismatch:\n%s", got)
	}
}

func TestAtomicWriteFile_NormalPath(t *testing.T) {
	dir := t.TempDir()
	target := filepath.Join(dir, "x.yaml")
	if err := atomicWriteFile(target, []byte("a: 1\n"), 0644); err != nil {
		t.Fatalf("atomicWriteFile failed: %v", err)
	}
	got, _ := os.ReadFile(target)
	if string(got) != "a: 1\n" {
		t.Fatalf("unexpected content: %q", got)
	}
	// 不留下临时文件
	entries, _ := os.ReadDir(dir)
	if len(entries) != 1 {
		t.Fatalf("temp files leaked: %d entries", len(entries))
	}
}
