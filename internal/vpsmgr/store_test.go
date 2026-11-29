package vpsmgr

import (
	"os"
	"path/filepath"
	"testing"
)

func TestInstanceStore_RoundTripAndPerms(t *testing.T) {
	dir := t.TempDir()
	p := filepath.Join(dir, "vps_instances.json")
	s := NewInstanceStore(p)

	in := []*VPSInstance{
		{ID: "manual-abc", Name: "我的香港", IP: "1.2.3.4", SSHPort: 22, SSHUser: "root", SSHPassword: "x", Source: "manual"},
		{ID: "10674", Name: "HKG 0.1折", IP: "216.236.60.76", ProviderID: "lazycat", ExecMode: "hub", Source: "hub", Disabled: true},
	}
	if err := s.Save(in); err != nil {
		t.Fatalf("save: %v", err)
	}

	st, err := os.Stat(p)
	if err != nil {
		t.Fatalf("stat: %v", err)
	}
	if st.Mode().Perm() != 0o600 {
		t.Fatalf("want 0600 perms, got %o", st.Mode().Perm())
	}

	out, err := s.Load()
	if err != nil {
		t.Fatalf("load: %v", err)
	}
	if len(out) != 2 || out[0].ID != "manual-abc" || !out[1].Disabled {
		t.Fatalf("round trip mismatch: %+v", out)
	}
}

func TestInstanceStore_MissingFileIsEmpty(t *testing.T) {
	s := NewInstanceStore(filepath.Join(t.TempDir(), "nope.json"))
	out, err := s.Load()
	if err != nil {
		t.Fatalf("missing file must not error, got %v", err)
	}
	if len(out) != 0 {
		t.Fatalf("want empty, got %v", out)
	}
}
