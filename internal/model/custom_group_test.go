package model

import "testing"

func TestCustomGroupValidate(t *testing.T) {
	g := CustomGroupDef{Name: "self-us", DisplayName: "自建-美国", Filter: GroupFilter{Mode: "filter", Kinds: []string{"residential"}}}
	if err := g.Validate(); err != nil {
		t.Fatal(err)
	}
	g.Filter.CustomMatchRegex = "["
	if err := g.Validate(); err == nil {
		t.Fatal("invalid regex should fail")
	}
	g.Filter.CustomMatchRegex = ""
	g.Filter.Mode = "manual"
	if err := g.Validate(); err == nil {
		t.Fatal("manual group needs IDs")
	}
}

func TestDefaultCustomGroups_Ashan(t *testing.T) {
	groups := DefaultCustomGroups("ashan")
	expectedNames := map[string]string{
		"ashan-transit":       "自建-线路机",
		"ashan-transit-s":     "自建-顶级线路(S)",
		"ashan-transit-a":     "自建-一般线路(A)",
		"ashan-transit-other": "自建-其他线路机",
		"ashan-us-resi":       "自建-美国家宽",
		"ashan-jp-resi":       "自建-日本家宽",
		"ashan-tw-resi":       "自建-台湾家宽",
		"ashan-other":         "自建-其他家宽",
		"ashan-residential":   "自建-家宽分组",
		"ashan-clean":         "自建-不送中",
		"ashan-china-leak":    "自建-送中",
	}

	for _, g := range groups {
		expectedDisplayName, ok := expectedNames[g.Name]
		if !ok {
			t.Errorf("unexpected group name %s", g.Name)
			continue
		}
		if g.DisplayName != expectedDisplayName {
			t.Errorf("group %s: expected DisplayName %q, got %q", g.Name, expectedDisplayName, g.DisplayName)
		}
		if g.Name == "ashan-us-resi" || g.Name == "ashan-jp-resi" || g.Name == "ashan-tw-resi" || g.Name == "ashan-other" {
			for _, kind := range g.Filter.Kinds {
				if kind == "transit" {
					t.Errorf("group %s should NOT contain 'transit' kind in kinds filter: %v", g.Name, g.Filter.Kinds)
				}
			}
		}
		if g.Name == "ashan-other" {
			want := map[string]bool{"HK": true, "PH": true, "SG": true, "KR": true}
			for _, c := range g.Filter.Countries {
				delete(want, c)
			}
			if len(want) > 0 {
				t.Errorf("ashan-other missing countries %v in %v", want, g.Filter.Countries)
			}
		}
	}
}

func TestResolveTransitTier_And_QDefaults(t *testing.T) {
	if tier := ResolveTransitTier(AtomNode{Name: "HK-HKG3-NAT", Country: "HK", Kind: "transit"}); tier != "S" {
		t.Fatalf("expected HK-HKG3-NAT -> S, got %q", tier)
	}
	if tier := ResolveTransitTier(AtomNode{Name: "JP-AKILE-IIJ", Country: "JP", Kind: "transit"}); tier != "A" {
		t.Fatalf("expected JP-AKILE-IIJ -> A, got %q", tier)
	}
	if tier := ResolveTransitTier(AtomNode{Name: "US-ACCK-4837", Country: "US", Kind: "transit"}); tier != "A" {
		t.Fatalf("expected US-ACCK-4837 -> A, got %q", tier)
	}
	if tier := ResolveTransitTier(AtomNode{Name: "JP-AKILE-IIJ", Country: "JP", Kind: "transit", Tags: []string{"顶级"}}); tier != "S" {
		t.Fatalf("expected explicit 顶级 tag override -> S, got %q", tier)
	}
	if IsTopTierTransitName("CDN|HK 香港01|推荐") || IsTopTierTransitName("IEPL|HK 香港02|通用") {
		t.Fatal("commercial HK nodes must NOT match IsTopTierTransitName")
	}
	if !IsTopTierTransitName("HK-HKG3-NAT-919") {
		t.Fatal("expected HK-HKG3-NAT-919 to match IsTopTierTransitName")
	}

	qGroups := DefaultCustomGroups("q")
	for _, g := range qGroups {
		if len(g.Filter.Tiers) != 1 || g.Filter.Tiers[0] != "A" {
			t.Errorf("Q group %s must filter Tiers=[A], got %v", g.Name, g.Filter.Tiers)
		}
	}
}
