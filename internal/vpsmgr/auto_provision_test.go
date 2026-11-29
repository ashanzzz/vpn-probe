package vpsmgr

import (
	"context"
	"sync/atomic"
	"testing"
	"time"
)

func transitInst(id, name string) *VPSInstance {
	return &VPSInstance{
		ID: id, Name: name, IP: "216.236.60.76", ProviderID: "lazycat",
		Package: "HKG-Premium 3", Plan: "HKG-Premium Basic", Node: "HKG-3",
		Category: "固定出口", IsNAT: true, ExecMode: "hub", Status: "running",
	}
}

func infoFor(id, status string) *SoftwareInfo {
	return &SoftwareInfo{InstanceID: id, InstanceName: id, IP: "216.236.60.76", Status: status}
}

func TestEligibleForAutoProvision(t *testing.T) {
	hkg := transitInst("10919", "HKG3大杯0.1折")
	resi := &VPSInstance{ID: "11433", Name: "0.1折 全球家宽 大杯02", ProviderID: "lazycat",
		Package: "Global-Residential", Plan: "Global Basic", Category: "全球家宽", IsNAT: true}
	disabled := transitInst("10674", "HKG 0.1折")
	disabled.Disabled = true

	cases := []struct {
		desc string
		info *SoftwareInfo
		inst *VPSInstance
		want bool
	}{
		{"未安装的 HKG 线路机", infoFor("10919", "not_installed"), hkg, true},
		{"已运行的实例不重装", infoFor("10919", "running"), hkg, false},
		{"家宽网关绝不部署", infoFor("11433", "not_installed"), resi, false},
		{"已禁用实例跳过", infoFor("10674", "not_installed"), disabled, false},
		{"没有 IP 不部署", &SoftwareInfo{InstanceID: "10919", Status: "not_installed"}, hkg, false},
		{"nil 安全", nil, nil, false},
	}
	for _, c := range cases {
		if got := EligibleForAutoProvision(c.info, c.inst); got != c.want {
			t.Errorf("%s: got %v want %v", c.desc, got, c.want)
		}
	}
}

func TestMaybeAutoProvision_FiresOnceAndCoolsDown(t *testing.T) {
	var calls int32
	m := &Manager{
		instances:             []*VPSInstance{transitInst("10919", "HKG3大杯0.1折")},
		autoProvisionInflight: map[string]bool{},
		autoProvisionLastTry:  map[string]time.Time{},
	}
	m.autoProvisionFn = func(ctx context.Context, id string) (*DeployVLESSResponse, error) {
		atomic.AddInt32(&calls, 1)
		return &DeployVLESSResponse{VPSID: id, NodeName: "HK-HKG3-2", PublicPort: 25563, Success: true}, nil
	}

	infos := []*SoftwareInfo{infoFor("10919", "not_installed")}
	m.maybeAutoProvision(infos)

	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) && atomic.LoadInt32(&calls) == 0 {
		time.Sleep(20 * time.Millisecond)
	}
	if got := atomic.LoadInt32(&calls); got != 1 {
		t.Fatalf("expected exactly 1 provision call, got %d", got)
	}

	// 冷却期内再次巡检不应重复部署
	m.maybeAutoProvision(infos)
	time.Sleep(150 * time.Millisecond)
	if got := atomic.LoadInt32(&calls); got != 1 {
		t.Fatalf("cooldown must suppress repeat provisioning, calls=%d", got)
	}
}

func TestMaybeAutoProvision_GlobalSwitchAndResidential(t *testing.T) {
	var calls int32
	m := &Manager{
		instances: []*VPSInstance{
			transitInst("10919", "HKG3大杯0.1折"),
			{ID: "11433", Name: "0.1折 全球家宽 大杯02", ProviderID: "lazycat",
				Package: "Global-Residential", Plan: "Global Basic", Category: "全球家宽"},
		},
		autoProvisionInflight: map[string]bool{},
		autoProvisionLastTry:  map[string]time.Time{},
		autoProvisionFn: func(ctx context.Context, id string) (*DeployVLESSResponse, error) {
			atomic.AddInt32(&calls, 1)
			return &DeployVLESSResponse{VPSID: id}, nil
		},
	}

	// 家宽实例混在结果里也不该被部署
	m.maybeAutoProvision([]*SoftwareInfo{infoFor("11433", "not_installed")})
	time.Sleep(120 * time.Millisecond)
	if got := atomic.LoadInt32(&calls); got != 0 {
		t.Fatalf("residential must never be auto-provisioned, calls=%d", got)
	}

	// 全局开关关闭后，连线路机也不部署
	m.autoProvisionDisabled = true
	m.maybeAutoProvision([]*SoftwareInfo{infoFor("10919", "not_installed")})
	time.Sleep(120 * time.Millisecond)
	if got := atomic.LoadInt32(&calls); got != 0 {
		t.Fatalf("disabled switch must block provisioning, calls=%d", got)
	}
}

func TestAutoTransitNodeName(t *testing.T) {
	inst := transitInst("10919", "HKG3大杯0.1折")
	inst.Node = "HKG-3"
	inst.Region = "香港"
	name := AutoTransitNodeName(inst)
	if name != "HK-HKG3-NAT-919" {
		t.Fatalf("unexpected node name: %q", name)
	}
	if err := ValidateTransitNodeName(name); err != nil {
		t.Fatalf("generated name must be deployable: %v", err)
	}
	// 同宿主的另一台实例必须得到不同的名字
	other := transitInst("10674", "HKG 0.1折")
	other.Node = "HKG-3"
	other.Region = "香港"
	if AutoTransitNodeName(other) == name {
		t.Fatalf("different instances on same host must not share a node name")
	}
}

func TestClaimAutoProvisionSlot_DedupAndCooldown(t *testing.T) {
	m := &Manager{autoProvisionInflight: map[string]bool{}, autoProvisionLastTry: map[string]time.Time{}}
	if !m.claimAutoProvisionSlot("10919") {
		t.Fatal("first claim should succeed")
	}
	if m.claimAutoProvisionSlot("10919") {
		t.Fatal("inflight instance must not be claimed twice")
	}
	m.releaseAutoProvisionSlot("10919")
	if m.claimAutoProvisionSlot("10919") {
		t.Fatal("cooldown must block immediate re-claim")
	}
}
