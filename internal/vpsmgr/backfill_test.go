package vpsmgr

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"

	"vpn-probe/internal/config"
	"vpn-probe/internal/model"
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

func TestManager_HealPort_MultiNATDisambiguation(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("VPN_PROBE_CONFIG_BACKUP_DIR", filepath.Join(dir, "backups"))
	cfgPath := filepath.Join(dir, "config.yaml")
	cfgYAML := `monitor:
  nodes:
    - name: "HK-HKG3-NAT"
      url: "vless://uuid-10674@216.236.60.76:25562?security=reality&fp=ios#HK-HKG3-NAT"
      is_self: true
      vps_id: "10674"
      public_port: 25562
      private_port: 30021
    - name: "HK-HKG3-NAT-919"
      url: "vless://uuid-10919@216.236.60.76:58640?security=reality&fp=ios#HK-HKG3-NAT-919"
      is_self: true
      vps_id: "10919"
      public_port: 58640
      private_port: 8443
`
	if err := os.WriteFile(cfgPath, []byte(cfgYAML), 0644); err != nil {
		t.Fatal(err)
	}

	var republishCalls atomic.Int32
	var lastRepublishedInstance atomic.Value
	hubSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/auth/login":
			_ = json.NewEncoder(w).Encode(map[string]string{"token": "tok"})
		case "/api/lazycat/ports":
			id := r.URL.Query().Get("instance_id")
			if id == "10674" {
				_ = json.NewEncoder(w).Encode(HubPortsResponse{
					Ports: []HubPortMapping{{ID: 1, Protocol: "tcp", PrivatePort: 30021, PublicPort: 25562}},
				})
				return
			}
			_ = json.NewEncoder(w).Encode(HubPortsResponse{
				Ports: []HubPortMapping{{ID: 2, Protocol: "tcp", PrivatePort: 8443, PublicPort: 58640}},
			})
		case "/api/lazycat/ports/republish":
			republishCalls.Add(1)
			var body struct {
				InstanceID string `json:"instance_id"`
			}
			_ = json.NewDecoder(r.Body).Decode(&body)
			lastRepublishedInstance.Store(body.InstanceID)
			_ = json.NewEncoder(w).Encode(map[string]any{
				"new_public_port": 59999,
				"new_mapping_id":  99,
			})
		default:
			http.NotFound(w, r)
		}
	}))
	defer hubSrv.Close()

	cfg, err := config.LoadConfig(cfgPath)
	if err != nil {
		t.Fatal(err)
	}
	m := NewManager(cfg, nil, cfgPath)
	m.SetVPSHubConfig(hubSrv.URL, "admin", "pass")
	m.SetInstancesForTest([]*VPSInstance{
		{ID: "10674", Name: "HKG 0.1折", IP: "216.236.60.76", ProviderID: "lazycat", Category: "固定出口", IsNAT: true, ExecMode: "hub"},
		{ID: "10919", Name: "HKG3大杯0.1折", IP: "216.236.60.76", ProviderID: "lazycat", Category: "固定出口", IsNAT: true, ExecMode: "hub"},
	})

	// 1. 无 VPSID 时必须通过公网端口 58640 精确消歧到 10919（绝不盲选第一台 10674）
	resp, err := m.HealPort(context.Background(), "HK-HKG3-NAT-919", 0, []*model.NodeProbeResult{
		{
			Name:        "HK-HKG3-NAT-919",
			OriginalURL: "vless://uuid-10919@216.236.60.76:58640?security=reality&fp=ios#HK-HKG3-NAT-919",
			IsSelf:      true,
		},
	})
	if err != nil || resp == nil || !resp.Success || resp.NewPort != 59999 {
		t.Fatalf("expected 10919 heal success, resp=%+v err=%v", resp, err)
	}
	if got, _ := lastRepublishedInstance.Load().(string); got != "10919" {
		t.Fatalf("expected republish target instance 10919, got %q", got)
	}

	// 2. 当端口映射也无法消歧时必须拒绝并报错，绝不盲猜第一台
	before := republishCalls.Load()
	_, err = m.HealPort(context.Background(), "UNKNOWN-NAT", 0, []*model.NodeProbeResult{
		{
			Name:        "UNKNOWN-NAT",
			OriginalURL: "vless://uuid-x@216.236.60.76:44444?security=reality&fp=ios#UNKNOWN-NAT",
			IsSelf:      true,
		},
	})
	if err == nil || !strings.Contains(err.Error(), "ambiguous multi-NAT") {
		t.Fatalf("expected ambiguous multi-NAT error, got %v", err)
	}
	if republishCalls.Load() != before {
		t.Fatalf("ambiguous multi-NAT must not execute republish")
	}
}

func TestManager_ReconcileAndBackfill_SyncsUpdatedCredentials(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("VPN_PROBE_CONFIG_BACKUP_DIR", filepath.Join(dir, "backups"))
	cfgPath := filepath.Join(dir, "config.yaml")
	cfgYAML := `monitor:
  nodes:
    - name: "JP-AKILE-IIJ"
      url: "vless://old-uuid@156.231.113.91:33339?encryption=none&fp=chrome&pbk=OLD_PBK&security=reality&sid=0011&sni=aws.amazon.com&type=tcp#JP-AKILE-IIJ"
      is_self: true
      vps_id: "23712"
      public_port: 33339
`
	if err := os.WriteFile(cfgPath, []byte(cfgYAML), 0644); err != nil {
		t.Fatal(err)
	}
	t.Setenv("VPS_STORE_PATH", filepath.Join(dir, "vps_instances.json"))
	cfg, err := config.LoadConfig(cfgPath)
	if err != nil {
		t.Fatal(err)
	}
	m := NewManager(cfg, nil, cfgPath)
	var callbackOld, callbackNew string
	m.SetOnURLUpdated(func(oldURL, newURL string) {
		callbackOld = oldURL
		callbackNew = newURL
	})

	newLink := "vless://new-uuid@156.231.113.91:33339?encryption=none&flow=xtls-rprx-vision&fp=ios&pbk=NEW_PBK&security=reality&sid=ab12&sni=aws.amazon.com&type=tcp#JP-AKILE-IIJ"
	infos := []*SoftwareInfo{
		{
			InstanceID: "23712",
			IP:         "156.231.113.91",
			Proxies: []*ExtractedProxy{
				{Port: 33339, PublicPort: 33339, Protocol: "vless", Security: "reality", Network: "tcp", Link: newLink},
			},
			VLESSUrl: newLink,
		},
	}
	m.reconcileAndBackfillNodes(context.Background(), infos)

	if !strings.Contains(infos[0].VLESSUrl, "new-uuid") || !strings.Contains(infos[0].VLESSUrl, "fp=ios") {
		t.Fatalf("expected updated credentials with fp=ios, got %q", infos[0].VLESSUrl)
	}
	if callbackOld == "" || callbackNew != infos[0].VLESSUrl {
		t.Fatalf("expected scheduler URL update callback, got old=%q new=%q", callbackOld, callbackNew)
	}
	updatedCfg, err := config.LoadConfig(cfgPath)
	if err != nil {
		t.Fatal(err)
	}
	if updatedCfg.Monitor.Nodes[0].URL != infos[0].VLESSUrl {
		t.Fatalf("config.yaml not synced with extracted VLESS URL: got %q, want %q", updatedCfg.Monitor.Nodes[0].URL, infos[0].VLESSUrl)
	}
}

func TestSelectMatchingExtractedLink_PreservesExplicitPortAgainstFallback(t *testing.T) {
	info := &SoftwareInfo{
		IP: "38.175.222.44",
		Proxies: []*ExtractedProxy{
			{Port: 36563, PublicPort: 36563, Protocol: "vless", Security: "reality", Network: "tcp", Link: "vless://u@38.175.222.44:36563?security=reality&pbk=BAD#US-ACCK-4837"},
		},
		VLESSUrl: "vless://u@38.175.222.44:36563?security=reality&pbk=BAD#US-ACCK-4837",
	}
	existing := "vless://u@38.175.222.44:36564?security=reality&pbk=GOOD#US-ACCK-4837"
	if got := selectMatchingExtractedLink(info, existing, 36564, 0); got != "" {
		t.Fatalf("expected mismatching fallback port 36563 not to overwrite explicit port 36564, got %q", got)
	}
}
