package model

import (
	"fmt"
	"regexp"
	"strings"
	"time"
)

// InfraType describes the actual hosting network, independent of the proxy role.
type InfraType string

const (
	InfraNATResidential InfraType = "nat_resi"
	InfraVPSResidential InfraType = "vps_resi"
	InfraNATLine        InfraType = "nat_line"
	InfraVPSLine        InfraType = "vps_line"
	InfraCommercial     InfraType = "commercial"
)

// NodeMetadata is intentionally user-maintained: a port or ASN does not prove NAT/ISP ownership.
type NodeMetadata struct {
	InfraType InfraType `json:"infra_type,omitempty"`
	Tags      []string  `json:"tags,omitempty"`
}

// AtomNode is a probe result with editable, non-secret classification metadata.
type AtomNode struct {
	ID       string `json:"id"`
	Name     string `json:"name"`
	URL      string `json:"url"`
	Protocol string `json:"protocol"`
	Country  string `json:"country"`
	Kind     string `json:"kind"`
	Tier     string `json:"tier,omitempty"` // S (顶级线路, e.g. HK) | A (一般线路, e.g. IIJ/SB/4837)
	// IsSelf 显式区分自建/外部导入，不再靠命名前缀猜测。
	IsSelf    bool      `json:"is_self"`
	InfraType InfraType `json:"infra_type,omitempty"`
	Tags      []string  `json:"tags,omitempty"`
	ChinaExit   bool      `json:"china_exit"`
	LatencyMs   int       `json:"latency_ms"`
	Online      bool      `json:"online"`
	ProbeStatus string    `json:"probe_status,omitempty"` // measured | stale | unknown
	TestedAt    time.Time `json:"tested_at"`
	// 离线率发布资格（仅自建节点适用；外部节点 GroupRuleState=not_applicable）
	OfflineRate30m *float64   `json:"offline_rate_30m,omitempty"`
	SampleCount30m int        `json:"sample_count_30m,omitempty"`
	GroupRuleState string     `json:"group_rule_state,omitempty"`
	CurrentGroup   string     `json:"current_group,omitempty"`
	LastOfflineAt  *time.Time `json:"last_offline_at,omitempty"`
}

// GroupFilter supports the former three-kind API as well as a single canonical new contract.
// mode = manual selects stable node IDs; mode = filter matches user-chosen rules.
type GroupFilter struct {
	Mode               string      `json:"mode,omitempty"`
	NodeIDs            []string    `json:"node_ids,omitempty"`
	Countries          []string    `json:"countries,omitempty"`
	Kinds              []string    `json:"kinds,omitempty"`
	Tiers              []string    `json:"tiers,omitempty"` // S | A
	InfraTypes         []InfraType `json:"infra_types,omitempty"`
	TagsAny            []string    `json:"tags_any,omitempty"`
	TagsAll            []string    `json:"tags_all,omitempty"`
	ExcludeTags        []string    `json:"exclude_tags,omitempty"`
	Keywords           []string    `json:"keywords,omitempty"`
	Exclude            []string    `json:"exclude,omitempty"`
	OnlineOnly         bool        `json:"online_only,omitempty"`
	CleanOnly          bool        `json:"clean_only,omitempty"`
	ChinaLeakOnly      bool        `json:"china_leak_only,omitempty"`
	LeakOnly           bool        `json:"leak_only,omitempty"`
	IncludeTransit     bool        `json:"include_transit"`
	IncludeResidential bool        `json:"include_residential"`
	IncludeChain       bool        `json:"include_chain"`
	ExcludeChinaLeak   bool        `json:"exclude_china_leak"`
	CustomMatchRegex   string      `json:"custom_match_regex,omitempty"`
}

// CustomGroupDef is a USER-created visible Clash group, not a Sub-Store source pool.
type CustomGroupDef struct {
	Name        string      `json:"name"` // immutable stable ID; used by old APIs
	DisplayName string      `json:"display_name"`
	Enabled     bool        `json:"enabled"`
	Type        string      `json:"type,omitempty"` // select | url-test | fallback | load-balance
	Order       int         `json:"order,omitempty"`
	AddToEntry  bool        `json:"add_to_entry,omitempty"`
	Tags        []string    `json:"tags,omitempty"`
	Filter      GroupFilter `json:"filter"`
	CreatedAt   string      `json:"created_at"`
	UpdatedAt   string      `json:"updated_at"`
}

func (g CustomGroupDef) Validate() error {
	if !regexp.MustCompile(`^[a-zA-Z][a-zA-Z0-9_-]{0,63}$`).MatchString(g.Name) {
		return fmt.Errorf("group ID must be 1-64 letters/digits/_/- and start with a letter")
	}
	if strings.TrimSpace(g.DisplayName) == "" || len([]rune(g.DisplayName)) > 80 {
		return fmt.Errorf("display_name must be 1-80 characters")
	}
	switch g.Type {
	case "", "select", "url-test", "fallback", "load-balance":
	default:
		return fmt.Errorf("unsupported group type %q", g.Type)
	}
	f := g.Filter
	if f.Mode != "" && f.Mode != "filter" && f.Mode != "manual" {
		return fmt.Errorf("mode must be filter or manual")
	}
	if f.Mode == "manual" && len(f.NodeIDs) == 0 {
		return fmt.Errorf("manual selection needs node_ids")
	}
	for _, k := range f.Kinds {
		if k != "transit" && k != "residential" && k != "chain" {
			return fmt.Errorf("unsupported kind %q", k)
		}
	}
	for _, tier := range f.Tiers {
		if !strings.EqualFold(tier, "S") && !strings.EqualFold(tier, "A") {
			return fmt.Errorf("unsupported tier %q (expected S or A)", tier)
		}
	}
	for _, it := range f.InfraTypes {
		switch it {
		case InfraNATResidential, InfraVPSResidential, InfraNATLine, InfraVPSLine, InfraCommercial:
		default:
			return fmt.Errorf("unsupported infra_type %q", it)
		}
	}
	if f.CustomMatchRegex != "" {
		if _, err := regexp.Compile(f.CustomMatchRegex); err != nil {
			return fmt.Errorf("invalid custom_match_regex: %w", err)
		}
	}
	return nil
}

// Existing internal pools remain independent from user-visible custom groups.
type FiveGroupPayload struct {
	TransitNodes   []string `json:"transit_nodes"`
	USResiNodes    []string `json:"us_resi_nodes"`
	JPResiNodes    []string `json:"jp_resi_nodes"`
	OtherNodes     []string `json:"other_nodes"`
	ChinaLeakNodes []string `json:"china_leak_nodes"`
}

// IsTopTierTransitName reports whether a self-built transit node name represents an S-tier (顶级) line (HK/HKG NAT, etc.).
// It intentionally excludes external commercial airport names (e.g. "CDN|HK 香港01", "IEPL|HK 香港02").
func IsTopTierTransitName(name string) bool {
	trimmed := strings.TrimSpace(name)
	if trimmed == "" {
		return false
	}
	upper := strings.ToUpper(trimmed)
	if strings.Contains(upper, "CDN|") || strings.Contains(upper, "IEPL|") || strings.Contains(trimmed, "推荐") || strings.Contains(trimmed, "通用") {
		return false
	}
	if strings.Contains(upper, "HK-HKG") || strings.Contains(upper, "HKG3") || strings.HasPrefix(upper, "HK-") || strings.HasPrefix(upper, "HK_") {
		return true
	}
	return regexp.MustCompile(`(^|[^A-Z0-9])HK[-_]?HKG\d*`).MatchString(upper)
}

// ResolveTransitTier classifies a transit node into "S" (顶级线路: HK) or "A" (一般线路: IIJ/SB/4837).
// Explicit user tags ("S"/"S级"/"顶级" or "A"/"A级"/"一般") override heuristic matching.
func ResolveTransitTier(a AtomNode) string {
	for _, t := range a.Tags {
		u := strings.ToUpper(strings.TrimSpace(t))
		switch u {
		case "S", "S级", "顶级":
			return "S"
		case "A", "A级", "一般":
			return "A"
		}
	}
	if strings.EqualFold(strings.TrimSpace(a.Country), "HK") || IsTopTierTransitName(a.Name) {
		return "S"
	}
	return "A"
}

// DefaultCustomGroups returns canonical baseline system policy groups for ashan, q, or business.
func DefaultCustomGroups(profile ...string) []CustomGroupDef {
	if len(profile) > 0 && strings.EqualFold(profile[0], "q") {
		return []CustomGroupDef{
			{
				Name:        "q-transit",
				DisplayName: "自建-线路机",
				Enabled:     true,
				Type:        "select",
				Order:       10,
				AddToEntry:  true,
				Filter: GroupFilter{
					Mode:      "filter",
					Kinds:     []string{"transit"},
					Tiers:     []string{"A"},
					CleanOnly: false,
				},
			},
			{
				Name:        "q-us-line",
				DisplayName: "自建-美国线路",
				Enabled:     true,
				Type:        "select",
				Order:       20,
				AddToEntry:  true,
				Filter: GroupFilter{
					Mode:      "filter",
					Countries: []string{"US"},
					Kinds:     []string{"transit"},
					Tiers:     []string{"A"},
					CleanOnly: true,
				},
			},
			{
				Name:        "q-jp-line",
				DisplayName: "自建-日本线路",
				Enabled:     true,
				Type:        "select",
				Order:       30,
				AddToEntry:  true,
				Filter: GroupFilter{
					Mode:      "filter",
					Countries: []string{"JP"},
					Kinds:     []string{"transit"},
					Tiers:     []string{"A"},
					CleanOnly: true,
				},
			},
			{
				Name:        "q-transit-other",
				DisplayName: "自建-其他线路机",
				Enabled:     true,
				Type:        "url-test",
				Order:       35,
				AddToEntry:  true,
				Filter: GroupFilter{
					Mode:      "filter",
					Countries: []string{"TW", "SG", "KR", "PH", "UK", "DE", "OTHER"},
					Kinds:     []string{"transit"},
					Tiers:     []string{"A"},
					CleanOnly: true,
				},
			},
			{
				Name:        "q-clean",
				DisplayName: "自建-不送中",
				Enabled:     true,
				Type:        "url-test",
				Order:       40,
				AddToEntry:  true,
				Filter: GroupFilter{
					Mode:      "filter",
					Kinds:     []string{"transit"},
					Tiers:     []string{"A"},
					CleanOnly: true,
				},
			},
			{
				Name:        "q-china-leak",
				DisplayName: "自建-送中",
				Enabled:     true,
				Type:        "url-test",
				Order:       50,
				AddToEntry:  false,
				Filter: GroupFilter{
					Mode:          "filter",
					Kinds:         []string{"transit"},
					Tiers:         []string{"A"},
					ChinaLeakOnly: true,
				},
			},
		}
	}

	if len(profile) > 0 && strings.EqualFold(profile[0], "business") {
		return []CustomGroupDef{
			{
				Name:        "business-transit",
				DisplayName: "自建-线路机",
				Enabled:     true,
				Type:        "select",
				Order:       10,
				AddToEntry:  true,
				Filter: GroupFilter{
					Mode:      "filter",
					Kinds:     []string{"transit"},
					CleanOnly: false,
				},
			},
			{
				Name:        "business-transit-s",
				DisplayName: "自建-顶级线路(S)",
				Enabled:     true,
				Type:        "url-test",
				Order:       11,
				AddToEntry:  true,
				Filter: GroupFilter{
					Mode:      "filter",
					Kinds:     []string{"transit"},
					Tiers:     []string{"S"},
					CleanOnly: true,
				},
			},
			{
				Name:        "business-transit-a",
				DisplayName: "自建-一般线路(A)",
				Enabled:     true,
				Type:        "url-test",
				Order:       12,
				AddToEntry:  true,
				Filter: GroupFilter{
					Mode:      "filter",
					Kinds:     []string{"transit"},
					Tiers:     []string{"A"},
					CleanOnly: true,
				},
			},
			{
				Name:        "business-transit-other",
				DisplayName: "自建-其他线路机",
				Enabled:     true,
				Type:        "url-test",
				Order:       13,
				AddToEntry:  true,
				Filter: GroupFilter{
					Mode:      "filter",
					Countries: []string{"TW", "SG", "KR", "PH", "UK", "DE", "OTHER"},
					Kinds:     []string{"transit"},
					CleanOnly: true,
				},
			},
			{
				Name:        "business-us-resi",
				DisplayName: "自建-美国家宽",
				Enabled:     true,
				Type:        "select",
				Order:       20,
				AddToEntry:  true,
				Filter: GroupFilter{
					Mode:      "filter",
					Countries: []string{"US"},
					Kinds:     []string{"residential", "chain"},
					CleanOnly: true,
				},
			},
			{
				Name:        "business-jp-resi",
				DisplayName: "自建-日本家宽",
				Enabled:     true,
				Type:        "select",
				Order:       30,
				AddToEntry:  true,
				Filter: GroupFilter{
					Mode:      "filter",
					Countries: []string{"JP"},
					Kinds:     []string{"residential", "chain"},
					CleanOnly: true,
				},
			},
			{
				Name:        "business-tw-resi",
				DisplayName: "自建-台湾家宽",
				Enabled:     true,
				Type:        "select",
				Order:       40,
				AddToEntry:  true,
				Filter: GroupFilter{
					Mode:      "filter",
					Countries: []string{"TW"},
					Kinds:     []string{"residential", "chain"},
					CleanOnly: true,
				},
			},
			{
				Name:        "business-other",
				DisplayName: "自建-其他家宽",
				Enabled:     true,
				Type:        "select",
				Order:       50,
				AddToEntry:  true,
				Filter: GroupFilter{
					Mode:      "filter",
					Countries: []string{"HK", "PH", "SG", "KR", "UK", "DE", "OTHER"},
					Kinds:     []string{"residential", "chain"},
					CleanOnly: true,
				},
			},
			{
				Name:        "business-residential",
				DisplayName: "自建-家宽分组",
				Enabled:     true,
				Type:        "url-test",
				Order:       60,
				AddToEntry:  true,
				Filter: GroupFilter{
					Mode:      "filter",
					Kinds:     []string{"residential", "chain"},
					CleanOnly: true,
				},
			},
			{
				Name:        "business-clean",
				DisplayName: "自建-不送中",
				Enabled:     true,
				Type:        "url-test",
				Order:       70,
				AddToEntry:  true,
				Filter: GroupFilter{
					Mode:      "filter",
					Kinds:     []string{"transit", "residential", "chain"},
					CleanOnly: true,
				},
			},
			{
				Name:        "business-china-leak",
				DisplayName: "自建-送中",
				Enabled:     true,
				Type:        "url-test",
				Order:       80,
				AddToEntry:  false,
				Filter: GroupFilter{
					Mode:          "filter",
					Kinds:         []string{"transit", "residential", "chain"},
					ChinaLeakOnly: true,
				},
			},
		}
	}

	return []CustomGroupDef{
		{
			Name:        "ashan-transit",
			DisplayName: "自建-线路机",
			Enabled:     true,
			Type:        "select",
			Order:       10,
			AddToEntry:  true,
			Filter: GroupFilter{
				Mode:      "filter",
				Kinds:     []string{"transit"},
				CleanOnly: false,
			},
		},
		{
			Name:        "ashan-transit-s",
			DisplayName: "自建-顶级线路(S)",
			Enabled:     true,
			Type:        "url-test",
			Order:       11,
			AddToEntry:  true,
			Filter: GroupFilter{
				Mode:      "filter",
				Kinds:     []string{"transit"},
				Tiers:     []string{"S"},
				CleanOnly: true,
			},
		},
		{
			Name:        "ashan-transit-a",
			DisplayName: "自建-一般线路(A)",
			Enabled:     true,
			Type:        "url-test",
			Order:       12,
			AddToEntry:  true,
			Filter: GroupFilter{
				Mode:      "filter",
				Kinds:     []string{"transit"},
				Tiers:     []string{"A"},
				CleanOnly: true,
			},
		},
		{
			Name:        "ashan-transit-other",
			DisplayName: "自建-其他线路机",
			Enabled:     true,
			Type:        "url-test",
			Order:       13,
			AddToEntry:  true,
			Filter: GroupFilter{
				Mode:      "filter",
				Countries: []string{"TW", "SG", "KR", "PH", "UK", "DE", "OTHER"},
				Kinds:     []string{"transit"},
				CleanOnly: true,
			},
		},
		{
			Name:        "ashan-us-resi",
			DisplayName: "自建-美国家宽",
			Enabled:     true,
			Type:        "select",
			Order:       20,
			AddToEntry:  true,
			Filter: GroupFilter{
				Mode:      "filter",
				Countries: []string{"US"},
				Kinds:     []string{"residential", "chain"},
				CleanOnly: true,
			},
		},
		{
			Name:        "ashan-jp-resi",
			DisplayName: "自建-日本家宽",
			Enabled:     true,
			Type:        "select",
			Order:       30,
			AddToEntry:  true,
			Filter: GroupFilter{
				Mode:      "filter",
				Countries: []string{"JP"},
				Kinds:     []string{"residential", "chain"},
				CleanOnly: true,
			},
		},
		{
			Name:        "ashan-tw-resi",
			DisplayName: "自建-台湾家宽",
			Enabled:     true,
			Type:        "select",
			Order:       40,
			AddToEntry:  true,
			Filter: GroupFilter{
				Mode:      "filter",
				Countries: []string{"TW"},
				Kinds:     []string{"residential", "chain"},
				CleanOnly: true,
			},
		},
		{
			Name:        "ashan-other",
			DisplayName: "自建-其他家宽",
			Enabled:     true,
			Type:        "select",
			Order:       50,
			AddToEntry:  true,
			Filter: GroupFilter{
				Mode:      "filter",
				Countries: []string{"HK", "PH", "SG", "KR", "UK", "DE", "OTHER"},
				Kinds:     []string{"residential", "chain"},
				CleanOnly: true,
			},
		},
		{
			Name:        "ashan-residential",
			DisplayName: "自建-家宽分组",
			Enabled:     true,
			Type:        "url-test",
			Order:       60,
			AddToEntry:  true,
			Filter: GroupFilter{
				Mode:      "filter",
				Kinds:     []string{"residential", "chain"},
				CleanOnly: true,
			},
		},
		{
			Name:        "ashan-clean",
			DisplayName: "自建-不送中",
			Enabled:     true,
			Type:        "url-test",
			Order:       70,
			AddToEntry:  true,
			Filter: GroupFilter{
				Mode:      "filter",
				Kinds:     []string{"transit", "residential", "chain"},
				CleanOnly: true,
			},
		},
		{
			Name:        "ashan-china-leak",
			DisplayName: "自建-送中",
			Enabled:     true,
			Type:        "url-test",
			Order:       80,
			AddToEntry:  false,
			Filter: GroupFilter{
				Mode:          "filter",
				Kinds:         []string{"transit", "residential", "chain"},
				ChinaLeakOnly: true,
			},
		},
	}
}
