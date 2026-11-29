package vpsmgr

import (
	"context"
	"strings"
	"testing"
)

func TestManager_AddUpdateDeletePersists(t *testing.T) {
	dir := t.TempDir()
	m := NewManager(nil, nil, dir+"/config.yaml")

	got, err := m.UpsertInstance(&VPSInstance{Name: "手动东京", IP: "9.9.9.9", SSHPort: 22, SSHUser: "root", SSHPassword: "pw"})
	if err != nil {
		t.Fatalf("create: %v", err)
	}
	if !strings.HasPrefix(got.ID, "manual-") || got.Source != "manual" || got.ExecMode != "ssh" {
		t.Fatalf("bad created instance: %+v", got)
	}

	got.Name = "改名东京"
	if _, err := m.UpsertInstance(got); err != nil {
		t.Fatalf("update: %v", err)
	}

	m2 := NewManager(nil, nil, dir+"/config.yaml")
	insts := m2.snapshotInstances()
	if len(insts) != 1 || insts[0].Name != "改名东京" {
		t.Fatalf("persist/reload mismatch: %+v", insts)
	}

	if err := m2.DeleteInstance(got.ID); err != nil {
		t.Fatalf("delete: %v", err)
	}
	if len(m2.snapshotInstances()) != 0 {
		t.Fatal("manual instance should be gone")
	}

	m3 := NewManager(nil, nil, dir+"/config.yaml")
	if len(m3.snapshotInstances()) != 0 {
		t.Fatal("deleted manual instance must not come back after restart")
	}
}

func TestManager_DeleteHubInstanceMarksDisabled(t *testing.T) {
	dir := t.TempDir()
	m := NewManager(nil, nil, dir+"/config.yaml")
	m.SetInstancesForTest([]*VPSInstance{{
		ID: "10674", Name: "HKG", IP: "216.236.60.76", ProviderID: "lazycat", ExecMode: "hub", Source: "hub",
	}})

	if err := m.DeleteInstance("10674"); err != nil {
		t.Fatalf("delete: %v", err)
	}
	insts := m.snapshotInstances()
	if len(insts) != 1 || !insts[0].Disabled {
		t.Fatalf("hub instance should be kept but disabled: %+v", insts)
	}
}

func TestManager_ImportFromHub_CreatesLazycatHubEntries(t *testing.T) {
	m := NewManager(nil, nil, t.TempDir()+"/config.yaml")
	m.setHubCacheForTest([]HubInstance{
		{ProviderID: "lazycat", ID: "10919", Name: "HKG3大杯", IP: "216.236.60.76", Category: "固定出口", Status: "running"},
		{ProviderID: "akile", ID: "23712", Name: "JP IIJ", IP: "156.231.113.91", SSHPort: 22},
	})

	created, err := m.ImportFromHub(context.Background(), []string{"10919"})
	if err != nil {
		t.Fatalf("import: %v", err)
	}
	if len(created) != 1 || created[0].ExecMode != "hub" || created[0].ID != "10919" {
		t.Fatalf("bad import: %+v", created)
	}

	// akile 没有密码，导入必须报错而不是生成一台永远连不上的实例
	if _, err := m.ImportFromHub(context.Background(), []string{"23712"}); err == nil {
		t.Fatal("importing akile without password must fail")
	}
}

func TestManager_FindInstance_PrefersExactMatch(t *testing.T) {
	m := NewManager(nil, nil, t.TempDir()+"/config.yaml")
	m.SetInstancesForTest([]*VPSInstance{
		{ID: "10919", Name: "HKG3大杯0.1折", IP: "216.236.60.76", ProviderID: "lazycat"},
		{ID: "10674", Name: "HKG 0.1折", IP: "216.236.60.76", ProviderID: "lazycat"},
	})

	if got := m.findInstance("10674"); got == nil || got.ID != "10674" {
		t.Fatalf("exact id lookup failed: %+v", got)
	}
	if got := m.findInstance("HKG 0.1折"); got == nil || got.ID != "10674" {
		t.Fatalf("exact name lookup failed: %+v", got)
	}
	// 两台机器同名 IP 时，IP 查询不能随便挑一台就返回
	if got := m.findInstance("216.236.60.76"); got != nil {
		t.Fatalf("ambiguous IP must not resolve silently, got %s", got.ID)
	}
}
