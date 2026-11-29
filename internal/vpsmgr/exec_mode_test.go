package vpsmgr

import "testing"

func TestExecMode_LazycatAlwaysHub(t *testing.T) {
	cases := []struct {
		provider string
		port     int
		want     string
	}{
		{"lazycat", 0, "hub"},
		{"lazycat", 48294, "hub"}, // 10919 虽然映射了 22->48294，仍走 hub（PVM 持有真实凭据）
		{"akile", 22, "ssh"},
	}
	for _, c := range cases {
		if got := execModeFor(c.provider, c.port); got != c.want {
			t.Errorf("execModeFor(%q,%d)=%q want %q", c.provider, c.port, got, c.want)
		}
	}
}

func TestNeedsHub_LazycatWithoutExecMode(t *testing.T) {
	if !NeedsHub(&VPSInstance{ProviderID: "lazycat"}) {
		t.Fatal("lazycat must always route through :3338 hub")
	}
	if NeedsHub(&VPSInstance{ProviderID: "akile", SSHPort: 22}) {
		t.Fatal("akile should use ssh")
	}
}

func TestExtractPorts_NetstatFormat(t *testing.T) {
	out := `tcp        0      0 0.0.0.0:30021           0.0.0.0:*               LISTEN
tcp        0      0 :::30021                :::*                    LISTEN
tcp        0      0 0.0.0.0:22              0.0.0.0:*               LISTEN`
	got := extractPorts(out)
	if len(got) != 1 || got[0] != 30021 {
		t.Fatalf("want [30021], got %v", got)
	}
}
