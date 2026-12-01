package api

import (
	"os"
	"strings"
	"testing"
)

// Business 并不是 Sub-Store 里真实存在的 share，只有小写的 business。
// 把它放进 warmup 列表会让每轮预烘焙都请求一个不存在的文件。
func TestDefaultSnapshotFilesExcludePhantomShares(t *testing.T) {
	for _, f := range defaultSnapshotFiles {
		if f == "Business" {
			t.Fatalf("defaultSnapshotFiles must not contain phantom share %q", f)
		}
	}

	raw, err := os.ReadFile("policy_publish.go")
	if err != nil {
		t.Fatalf("read policy_publish.go: %v", err)
	}
	if strings.Contains(string(raw), `"Business"`) {
		t.Fatalf("policy_publish.go must not trigger warmup for phantom share \"Business\"")
	}
}

func TestIsDefaultSnapshotFile(t *testing.T) {
	for _, name := range []string{"ashan", "Ashan", "Q", "q", "business"} {
		if !isDefaultSnapshotFile(name) {
			t.Fatalf("expected %q to be a default snapshot file", name)
		}
	}

	for _, name := range []string{"Business", "ashan-transit-priority", ""} {
		if isDefaultSnapshotFile(name) {
			t.Fatalf("expected %q NOT to be a default snapshot file", name)
		}
	}
}
