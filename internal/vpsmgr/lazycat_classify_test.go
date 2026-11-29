package vpsmgr

import "testing"

// 回归：懒猫云「大杯」只是套餐规格词，不代表全球家宽。
// 线上 10919「HKG3大杯0.1折」是 HKG-Premium 固定出口线路机，曾被误判为家宽网关而拒绝部署。
func TestIsLazyCatResidential_RealInstances(t *testing.T) {
	cases := []struct {
		name string
		inst *VPSInstance
		want bool
	}{
		{
			name: "11433 全球家宽（分类明确）",
			inst: &VPSInstance{ID: "11433", Name: "0.1折 全球家宽 大杯02", ProviderID: "lazycat", Category: "全球家宽"},
			want: true,
		},
		{
			name: "11433 无分类时按名字兜底",
			inst: &VPSInstance{ID: "11433", Name: "0.1折 全球家宽 大杯02", ProviderID: "lazycat"},
			want: true,
		},
		{
			name: "10919 HKG3大杯0.1折（固定出口）",
			inst: &VPSInstance{ID: "10919", Name: "HKG3大杯0.1折", ProviderID: "lazycat", Category: "固定出口"},
			want: false,
		},
		{
			name: "10919 无分类时不得因「大杯」误判",
			inst: &VPSInstance{ID: "10919", Name: "HKG3大杯0.1折", ProviderID: "lazycat"},
			want: false,
		},
		{
			name: "10674 HKG 0.1折（固定出口）",
			inst: &VPSInstance{ID: "10674", Name: "HKG 0.1折", ProviderID: "lazycat", Category: "固定出口"},
			want: false,
		},
		{
			name: "非懒猫云供应商一律不算家宽",
			inst: &VPSInstance{ID: "x", Name: "家宽节点", ProviderID: "akile", Category: "全球家宽"},
			want: false,
		},
		{
			name: "nil 安全",
			inst: nil,
			want: false,
		},
	}

	for _, c := range cases {
		if got := IsLazyCatResidential(c.inst); got != c.want {
			t.Errorf("%s: IsLazyCatResidential=%v want %v", c.name, got, c.want)
		}
		if c.inst != nil && c.inst.ProviderID == "lazycat" {
			if transit := IsLazyCatTransit(c.inst); transit == c.want {
				t.Errorf("%s: IsLazyCatTransit=%v should be inverse of residential", c.name, transit)
			}
		}
	}
}

// 家宽网关仍然必须拒绝任何线路机操作。
func TestEnsureTransitManageable_BlocksResidentialOnly(t *testing.T) {
	resi := &VPSInstance{ID: "11433", Name: "0.1折 全球家宽 大杯02", ProviderID: "lazycat", Category: "全球家宽"}
	if err := ensureTransitManageable(resi); err == nil {
		t.Fatalf("residential gateway must be blocked")
	}
	hkg := &VPSInstance{ID: "10919", Name: "HKG3大杯0.1折", ProviderID: "lazycat", Category: "固定出口"}
	if err := ensureTransitManageable(hkg); err != nil {
		t.Fatalf("HKG premium transit must be manageable, got: %v", err)
	}
}

// 权威识别：套餐/方案优先于分类标签与实例名。
func TestIsLazyCatResidential_ByPackageAndPlan(t *testing.T) {
	cases := []struct {
		desc string
		inst *VPSInstance
		want bool
	}{
		{"11433 Global Basic -> 家宽", &VPSInstance{ID: "11433", Name: "0.1折 全球家宽 大杯02", ProviderID: "lazycat", Package: "Global Basic", Plan: "Global Basic", Node: "Global-JP-Entrance"}, true},
		{"10919 HKG-Premium -> 线路机", &VPSInstance{ID: "10919", Name: "HKG3大杯0.1折", ProviderID: "lazycat", Package: "HKG-Premium 3", Plan: "HKG-Premium Basic", Node: "HKG-3"}, false},
		{"10674 HKG-Premium -> 线路机", &VPSInstance{ID: "10674", Name: "HKG 0.1折", ProviderID: "lazycat", Package: "HKG-Premium 3", Plan: "HKG-Premium Basic", Node: "HKG-3"}, false},
		{"套餐为权威：分类写错也不改判", &VPSInstance{ID: "10919", Name: "HKG3大杯0.1折", ProviderID: "lazycat", Category: "全球家宽", Package: "HKG-Premium 3", Plan: "HKG-Premium Basic"}, false},
		{"只有节点 Global-* 时判家宽", &VPSInstance{ID: "x", Name: "家宽大杯02", ProviderID: "lazycat", Node: "Global-JP-Entrance"}, true},
	}
	for _, c := range cases {
		if got := IsLazyCatResidential(c.inst); got != c.want {
			t.Errorf("%s: got %v want %v", c.desc, got, c.want)
		}
	}
}
