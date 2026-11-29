package vpsmgr

import (
	"os"
	"path/filepath"
	"testing"
)

// 同一 IP 上的多台 NAT 实例必须按 vps_id 各自回填，不能都指向同一个节点。
func TestBackfillVLESSURLs_SameHostMultipleInstances(t *testing.T) {
	dir := t.TempDir()
	cfgPath := filepath.Join(dir, "config.yaml")
	cfg := `server:
  port: 33335
monitor:
  nodes:
    - name: "HK-HKG3-NAT"
      url: "vless://uuid-10674@216.236.60.76:25562?security=reality#HK-HKG3-NAT"
      is_self: true
      vps_id: "10674"
      public_port: 25562
    - name: "HK-HKG3-NAT-919"
      url: "vless://uuid-10919@216.236.60.76:58640?security=reality#HK-HKG3-NAT-919"
      is_self: true
      vps_id: "10919"
      public_port: 58640
`
	if err := os.WriteFile(cfgPath, []byte(cfg), 0644); err != nil {
		t.Fatal(err)
	}

	m := &Manager{configPath: cfgPath}
	infos := []*SoftwareInfo{
		{InstanceID: "10674", InstanceName: "HKG 0.1折", IP: "216.236.60.76", ActivePorts: []int{30021}},
		{InstanceID: "10919", InstanceName: "HKG3大杯0.1折", IP: "216.236.60.76", ActivePorts: []int{8443}},
	}
	m.backfillVLESSURLs(infos)

	if infos[0].NodeName != "HK-HKG3-NAT" {
		t.Errorf("10674 node name = %q, want HK-HKG3-NAT", infos[0].NodeName)
	}
	if infos[1].NodeName != "HK-HKG3-NAT-919" {
		t.Errorf("10919 node name = %q, want HK-HKG3-NAT-919", infos[1].NodeName)
	}
	if infos[0].VLESSUrl == infos[1].VLESSUrl {
		t.Fatalf("two instances on the same host must not share one VLESS url")
	}
}

// 单节点主机仍可用 IP 兜底匹配（兼容历史无 vps_id 的配置）。
func TestBackfillVLESSURLs_LegacyHostOnlyFallback(t *testing.T) {
	dir := t.TempDir()
	cfgPath := filepath.Join(dir, "config.yaml")
	cfg := `monitor:
  nodes:
    - name: "JP-AKILE-IIJ"
      url: "vless://uuid-jp@156.231.113.91:33339?security=reality#JP-AKILE-IIJ"
      is_self: true
`
	if err := os.WriteFile(cfgPath, []byte(cfg), 0644); err != nil {
		t.Fatal(err)
	}
	m := &Manager{configPath: cfgPath}
	infos := []*SoftwareInfo{{InstanceID: "23712", IP: "156.231.113.91"}}
	m.backfillVLESSURLs(infos)
	if infos[0].NodeName != "JP-AKILE-IIJ" {
		t.Fatalf("legacy host fallback failed: %q", infos[0].NodeName)
	}
}
