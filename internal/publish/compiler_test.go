package publish

import (
	"encoding/json"
	"os/exec"
	"strings"
	"testing"
	"vpn-probe/internal/model"
)

func TestCompileScriptOnlyUserGroups(t *testing.T) {
	atoms := []model.AtomNode{
		{ID: "a", Name: "US-Home", Country: "US", Kind: "residential"},
		{ID: "b", Name: "JP-Home", Country: "JP", Kind: "residential"},
	}
	g := model.CustomGroupDef{
		Name:        "self-us",
		DisplayName: "自建-美国",
		Enabled:     true,
		Type:        "select",
		Filter:      model.GroupFilter{Countries: []string{"US"}, Kinds: []string{"residential"}},
	}
	script, err := CompileScript([]model.CustomGroupDef{g}, atoms, "ashan")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(script, `"name":"自建-美国"`) || !strings.Contains(script, "US-Home") || strings.Contains(script, "JP-Home") {
		t.Fatalf("unexpected script: %s", script)
	}

	// For Q: residential nodes must be strictly excluded
	scriptQ, err := CompileScript([]model.CustomGroupDef{g}, atoms, "q")
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(scriptQ, "US-Home") {
		t.Fatalf("Q must not contain residential node US-Home: %s", scriptQ)
	}
}

func TestCompileScriptAliasResolver(t *testing.T) {
	atoms := []model.AtomNode{
		{ID: "c1", Name: "链式|JP-Tokyo-IIJ-Reality ➔ LZ-US-Pavlov-家宽", Country: "US", Kind: "chain"},
	}
	g := model.CustomGroupDef{
		Name:        "self-us-chain",
		DisplayName: "自建-美国家宽",
		Enabled:     true,
		Type:        "select",
		Filter:      model.GroupFilter{Countries: []string{"US"}, Kinds: []string{"chain"}},
	}
	script, err := CompileScript([]model.CustomGroupDef{g}, atoms, "ashan")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(script, "resolveProxyName") {
		t.Fatalf("expected resolveProxyName in script")
	}
}

func TestCompileScript_Q_StrictRejectionManualMode(t *testing.T) {
	atoms := []model.AtomNode{
		{ID: "t1", Name: "US-LAX-4837", Country: "US", Kind: "transit"},
		{ID: "r1", Name: "LZ-US-Pavlov-家宽", Country: "US", Kind: "residential"},
		{ID: "c1", Name: "链式|US-LAX-4837 ➔ LZ-US-Pavlov-家宽", Country: "US", Kind: "chain"},
	}
	// Manual selection specifying residential and chain along with transit
	g := model.CustomGroupDef{
		Name:        "manual-mixed",
		DisplayName: "手动混合组",
		Enabled:     true,
		Type:        "select",
		Filter: model.GroupFilter{
			Mode:    "manual",
			NodeIDs: []string{"t1", "r1", "c1"},
		},
	}
	// Ashan should have all 3
	scriptAshan, err := CompileScript([]model.CustomGroupDef{g}, atoms, "ashan")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(scriptAshan, "US-LAX-4837") || !strings.Contains(scriptAshan, "LZ-US-Pavlov-家宽") {
		t.Fatalf("ashan must contain all matched manual nodes: %s", scriptAshan)
	}

	// Q must ONLY contain transit (US-LAX-4837), strictly dropping residential and chain
	scriptQ, err := CompileScript([]model.CustomGroupDef{g}, atoms, "q")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(scriptQ, "US-LAX-4837") {
		t.Fatalf("q must contain transit node: %s", scriptQ)
	}
	if strings.Contains(scriptQ, "LZ-US-Pavlov-家宽") {
		t.Fatalf("q must NOT contain residential node even in manual mode: %s", scriptQ)
	}
	if strings.Contains(scriptQ, "链式|US-LAX-4837") {
		t.Fatalf("q must NOT contain chain node even in manual mode: %s", scriptQ)
	}
}

func TestMatchMemberName_Symmetric(t *testing.T) {
	raw := "链式|JP-Tokyo-IIJ-Reality ➔ LZ-US-Pavlov-家宽"
	alias := "IIJ-美宽-Pavlov"

	if !MatchMemberName(raw, alias) {
		t.Fatalf("expected MatchMemberName(raw, alias) to be true")
	}
	if !MatchMemberName(alias, raw) {
		t.Fatalf("expected MatchMemberName(alias, raw) to be true (symmetric)")
	}
	if !MatchMemberName("DIRECT", "DIRECT") {
		t.Fatalf("expected MatchMemberName(DIRECT, DIRECT) to be true")
	}
	if MatchMemberName(raw, "SB-日宽-SoftBank") {
		t.Fatalf("expected mismatch to return false")
	}
}

func TestMatchMemberName_UnicodePrefixAndChineseTransit(t *testing.T) {
	cases := []struct {
		name     string
		raw      string
		alias    string
		expected bool
	}{
		{
			name:     "Flag emoji with Chinese Softbank",
			raw:      "🇯🇵 链式|东京软银 ➔ LZ-JP-SoftBank-家宽",
			alias:    "SB-日宽-SoftBank",
			expected: true,
		},
		{
			name:     "Flag emoji with Chinese LAX 4837",
			raw:      "🇺🇸 链式|洛杉矶4837 ➔ LZ-US-Pavlov-家宽",
			alias:    "LAX-美宽-Pavlov",
			expected: true,
		},
		{
			name:     "Chinese West US transit name",
			raw:      "链式|美西洛杉矶专线线路机 — VLESS Reality ➔ LZ-US-Pavlov-家宽01",
			alias:    "LAX-美宽-Pavlov",
			expected: true,
		},
		{
			name:     "Chinese West US transit name with 4837 alias",
			raw:      "链式|美西 ACCK 洛杉矶 4837 — VLESS Reality ➔ LZ-US-Pavlov-家宽01",
			alias:    "4837-美宽-Pavlov",
			expected: true,
		},
		{
			name:     "Chinese West US transit name with LAX alias",
			raw:      "链式|美西洛杉矶 4837 — VLESS Reality ➔ LZ-US-Pavlov-家宽01",
			alias:    "LAX-美宽-Pavlov",
			expected: true,
		},
		{
			name:     "Dual compact chain aliases symmetric match",
			raw:      "IIJ-美宽-Frontier",
			alias:    "IIJ-美宽-Frontier-家宽",
			expected: true,
		},
		{
			name:     "Compact chain alias vs SB Taiwan chain",
			raw:      "链式|JP-SoftBank ➔ LZ-TW-HiNet-家宽",
			alias:    "SB-台宽-HiNet",
			expected: true,
		},
		{
			name:     "Direct node with flag emoji vs plain",
			raw:      "🇯🇵 JP-Tokyo-Softbank-Reality-Vision",
			alias:    "JP-Tokyo-Softbank-Reality-Vision",
			expected: true,
		},
		{
			name:     "Direct node with flag emoji vs lowercase plain",
			raw:      "🇯🇵 JP-Tokyo-Softbank-Reality-Vision",
			alias:    "jp-tokyo-softbank-reality-vision",
			expected: true,
		},
		{
			name:     "Direct node lowercase emoji vs uppercase plain",
			raw:      "🇯🇵 jp-tokyo-softbank-reality-vision",
			alias:    "JP-Tokyo-Softbank-Reality-Vision",
			expected: true,
		},
		{
			name:     "Case-insensitive alias matching",
			raw:      "链式|JP-Tokyo-Softbank-Reality-Vision ➔ LZ-JP-SoftBank-家宽",
			alias:    "sb-日宽-softbank",
			expected: true,
		},
		{
			name:     "Case-insensitive lowercase transit and resi chain matching",
			raw:      "链式|jp-tokyo-iij-reality ➔ lz-us-pavlov-家宽",
			alias:    "IIJ-美宽-Pavlov",
			expected: true,
		},
		{
			name:     "Unrelated mismatch",
			raw:      "链式|JP-Tokyo-IIJ-Reality ➔ LZ-US-Pavlov-家宽",
			alias:    "SB-日宽-SoftBank",
			expected: false,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			gotForward := MatchMemberName(tc.raw, tc.alias)
			if gotForward != tc.expected {
				t.Errorf("MatchMemberName(%q, %q) = %v; want %v", tc.raw, tc.alias, gotForward, tc.expected)
			}
			gotBackward := MatchMemberName(tc.alias, tc.raw)
			if gotBackward != tc.expected {
				t.Errorf("MatchMemberName(%q, %q) = %v; want %v", tc.alias, tc.raw, gotBackward, tc.expected)
			}
		})
	}
}

func TestCompileScript_EmptyProxiesFallbackInScript(t *testing.T) {
	script, err := CompileScript([]model.CustomGroupDef{
		{
			Name:        "test-group",
			DisplayName: "Test Group",
			Enabled:     true,
			Type:        "select",
		},
	}, nil)
	if err != nil {
		t.Fatalf("CompileScript: %v", err)
	}
	if !strings.Contains(script, "g.proxies.length === 0") || !strings.Contains(script, "['DIRECT']") {
		t.Fatalf("expected script to contain defensive empty proxies fallback to DIRECT")
	}
}

func TestCompileScript_PreservesUserGroupsInOtherProxyGroups(t *testing.T) {
	script, err := CompileScript([]model.CustomGroupDef{
		{
			Name:        "ashan-tw-resi",
			DisplayName: "自建-台湾家宽",
			Enabled:     true,
			Type:        "select",
			AddToEntry:  true,
		},
	}, nil)
	if err != nil {
		t.Fatalf("CompileScript: %v", err)
	}
	// Verify that the script does not strip vpnDefined from all groups' proxies
	if strings.Contains(script, "g.proxies = g.proxies.filter(n => !vpnDefined.has(n));") {
		t.Fatalf("script should not unconditionally purge user-defined groups from all existing policy groups")
	}
	if !strings.Contains(script, "allowedAdditions") {
		t.Fatalf("expected script to contain allowedAdditions logic for entry group")
	}
}

func TestCompileScript_CleanExternalAndNodePools(t *testing.T) {
	script, err := CompileScript(model.DefaultCustomGroups(), nil)
	if err != nil {
		t.Fatalf("CompileScript: %v", err)
	}
	if !strings.Contains(script, "isNodePool") {
		t.Fatalf("expected isNodePool check in script")
	}
	if !strings.Contains(script, "!isSelfName(p)") {
		t.Fatalf("expected !isSelfName(p) check in script to purge self groups from external pools")
	}
	if !strings.Contains(script, "topNames = ['选择代理', '自动选择'") {
		t.Fatalf("expected topNames to place 选择代理 and 自动选择 at topmost")
	}
}

func TestCompileScript_VpnEntryAndGroupsDefensiveFallback(t *testing.T) {
	script, err := CompileScript(model.DefaultCustomGroups(), nil)
	if err != nil {
		t.Fatalf("CompileScript: %v", err)
	}
	if !strings.Contains(script, "!Array.isArray(vpnEntry.proxies) || vpnEntry.proxies.length === 0") {
		t.Fatalf("expected defensive fallback for vpnEntry.proxies")
	}
	if !strings.Contains(script, "!Array.isArray(g.proxies) || g.proxies.length === 0") {
		t.Fatalf("expected final defensive loop over all groups")
	}
}

func TestNodeProcessConfigAcyclic(t *testing.T) {
	groups := model.DefaultCustomGroups()
	atoms := []model.AtomNode{
		{Name: "US-LAX-ACCK-4837-Reality", Kind: "transit", Country: "US"},
		{Name: "JP-Tokyo-IIJ-Reality", Kind: "transit", Country: "JP"},
		{Name: "JP-Tokyo-Softbank-Reality-Vision", Kind: "transit", Country: "JP"},
	}
	script, err := CompileScript(groups, atoms, "ashan")
	if err != nil {
		t.Fatalf("CompileScript: %v", err)
	}

	mockCfg := map[string]any{
		"proxies": []any{
			map[string]any{"name": "🇺🇸 US-LAX-ACCK-4837-Reality"},
			map[string]any{"name": "🇯🇵 JP-Tokyo-IIJ-Reality"},
			map[string]any{"name": "ExternalNode1"},
			map[string]any{"name": "UK-Node-1"},
		},
		"proxy-groups": []any{
			map[string]any{"name": "选择代理", "proxies": []any{"外部分组", "自建-线路机"}},
			map[string]any{"name": "手动选择", "proxies": []any{"自动选择", "外部分组", "自建-线路机"}},
			map[string]any{"name": "外部分组", "proxies": []any{"ExternalNode1"}},
			map[string]any{"name": "自动选择", "proxies": []any{"ExternalNode1", "UK-Node-1"}},
			map[string]any{"name": "英国节点", "proxies": []any{"自建-线路机", "自建-美国家宽", "UK-Node-1"}},
			map[string]any{"name": "AI服务", "proxies": []any{"自建-线路机", "自建-美国家宽", "ExternalNode1"}},
			map[string]any{"name": "TikTok", "proxies": []any{"自建-线路机", "ExternalNode1"}},
		},
	}
	cfgBytes, _ := json.Marshal(mockCfg)

	jsCode := script + `
const input = ` + string(cfgBytes) + `;
const processed = processConfig(input);
console.log(JSON.stringify(processed));
`
	cmd := exec.Command("node", "-e", jsCode)
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("node execution failed: %v, out: %s", err, string(out))
	}

	var processed struct {
		Groups []struct {
			Name    string   `json:"name"`
			Proxies []string `json:"proxies"`
		} `json:"proxy-groups"`
	}
	if err := json.Unmarshal(out, &processed); err != nil {
		t.Fatalf("unmarshal processed: %v", err)
	}

	// 1. Check topmost groups
	if len(processed.Groups) < 2 || processed.Groups[0].Name != "选择代理" || processed.Groups[1].Name != "自动选择" {
		t.Fatalf("expected 选择代理 and 自动选择 at index 0 and 1, got [0]=%s, [1]=%s", processed.Groups[0].Name, processed.Groups[1].Name)
	}

	// 2. Check 选择代理 inner proxies: 自动选择 first, self groups strictly trailing
	entryGroup := processed.Groups[0]
	if len(entryGroup.Proxies) == 0 || entryGroup.Proxies[0] != "自动选择" {
		t.Fatalf("expected '选择代理' first proxy to be '自动选择', got %v", entryGroup.Proxies)
	}

	// 3. Check 英国节点 (pure region pool): MUST NOT contain any self groups
	var ukGroupFound bool
	for _, g := range processed.Groups {
		if g.Name == "英国节点" {
			ukGroupFound = true
			for _, p := range g.Proxies {
				if strings.HasPrefix(p, "自建-") || p == "不送中" {
					t.Fatalf("CRITICAL BUG: '英国节点' node pool still contains self group '%s'!", p)
				}
			}
			if len(g.Proxies) != 1 || g.Proxies[0] != "UK-Node-1" {
				t.Fatalf("expected 英国节点 to only contain UK-Node-1, got: %v", g.Proxies)
			}
		}
	}
	if !ukGroupFound {
		t.Fatalf("expected 英国节点 group in processed groups")
	}

	// 4. Check external app groups (AI服务, TikTok):
	// Unified layout: ['自动选择', '选择代理', ...external members, ...self-built groups at tail]
	for _, g := range processed.Groups {
		if g.Name == "TikTok" || g.Name == "AI服务" {
			if len(g.Proxies) < 3 {
				t.Fatalf("expected external app group '%s' to have at least 3 proxies, got: %v", g.Name, g.Proxies)
			}
			if g.Proxies[0] != "选择代理" {
				t.Fatalf("expected '%s' first proxy to be '选择代理', got: %v", g.Name, g.Proxies[0])
			}
			if g.Proxies[1] != "自动选择" {
				t.Fatalf("expected '%s' second proxy to be '自动选择', got: %v", g.Name, g.Proxies[1])
			}
			// Verify that self-built groups are at the tail
			lastProxy := g.Proxies[len(g.Proxies)-1]
			if !strings.HasPrefix(lastProxy, "自建-") && lastProxy != "不送中" {
				t.Fatalf("expected '%s' tail proxy to be self group, got: %s (all: %v)", g.Name, lastProxy, g.Proxies)
			}
		}
	}

	// 5. Check self groups strictly at bottom
	var seenSelf bool
	for _, g := range processed.Groups {
		isSelf := strings.HasPrefix(g.Name, "自建-") || g.Name == "不送中"
		if isSelf {
			seenSelf = true
		} else if seenSelf {
			t.Fatalf("CRITICAL BUG: non-self group '%s' found AFTER self group! Self groups must be strictly at the end.", g.Name)
		}
	}

	for _, g := range processed.Groups {
		if g.Name == "外部分组" {
			for _, p := range g.Proxies {
				if p == "选择代理" {
					t.Fatalf("CRITICAL BUG: '外部分组' still contains '选择代理'!")
				}
			}
		}
	}
}

func TestNodeProcessConfigSanitizeUnsupportedAndLeak(t *testing.T) {
	groups := model.DefaultCustomGroups()
	atoms := []model.AtomNode{
		{Name: "US-LAX-ACCK-4837-Reality", Kind: "transit", Country: "US"},
		{Name: "JP-Tokyo-IIJ-Reality", Kind: "transit", Country: "JP"},
	}
	script, err := CompileScript(groups, atoms, "ashan")
	if err != nil {
		t.Fatalf("CompileScript: %v", err)
	}

	mockCfg := map[string]any{
		"proxies": []any{
			map[string]any{"name": "Valid-Node-1", "type": "vless", "server": "1.1.1.1"},
			map[string]any{"name": "Valid-Node-1", "type": "vless", "server": "1.1.1.1"}, // duplicate by name
			map[string]any{"name": "Bad-AnyTLS", "type": "anytls", "server": "2.2.2.2"},   // unsupported protocol
			map[string]any{"name": "到期时间: 2026-12", "type": "vmess", "server": "3.3.3.3"}, // informational
		},
		"proxy-groups": []any{
			map[string]any{"name": "选择代理", "proxies": []any{"自动选择", "Valid-Node-1", "Bad-AnyTLS", "自建-送中"}},
			map[string]any{"name": "谷歌服务", "proxies": []any{"选择代理", "Valid-Node-1", "Bad-AnyTLS", "自建-送中"}},
			map[string]any{"name": "Youtube", "proxies": []any{"选择代理", "Valid-Node-1", "自建-送中"}},
		},
	}
	cfgBytes, _ := json.Marshal(mockCfg)

	jsCode := script + `
const input = ` + string(cfgBytes) + `;
const processed = processConfig(input);
console.log(JSON.stringify(processed));
`
	cmd := exec.Command("node", "-e", jsCode)
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("node execution failed: %v, out: %s", err, string(out))
	}

	var processed struct {
		Proxies []struct {
			Name string `json:"name"`
			Type string `json:"type"`
		} `json:"proxies"`
		Groups []struct {
			Name    string   `json:"name"`
			Proxies []string `json:"proxies"`
		} `json:"proxy-groups"`
	}
	if err := json.Unmarshal(out, &processed); err != nil {
		t.Fatalf("unmarshal processed: %v", err)
	}

	// 1. Assert proxies sanitization (no anytls, no informational, no duplicate names)
	if len(processed.Proxies) != 1 {
		t.Fatalf("expected exactly 1 sanitized proxy, got %d: %+v", len(processed.Proxies), processed.Proxies)
	}
	if processed.Proxies[0].Name != "Valid-Node-1" {
		t.Fatalf("expected Valid-Node-1, got %s", processed.Proxies[0].Name)
	}

	// 2. Assert clean groups do NOT contain Bad-AnyTLS or 自建-送中
	for _, g := range processed.Groups {
		for _, p := range g.Proxies {
			if p == "Bad-AnyTLS" {
				t.Fatalf("group %s still contains purged node Bad-AnyTLS", g.Name)
			}
			if (g.Name == "选择代理" || g.Name == "谷歌服务" || g.Name == "Youtube") && (p == "自建-送中" || (strings.Contains(p, "送中") && !strings.Contains(p, "不送中"))) {
				t.Fatalf("clean group %s illegally contains dirty group %s", g.Name, p)
			}
		}
	}
}

func TestCompileScript_CleanNonLeakGroupPreserved(t *testing.T) {
	// 验证自建-不送中组设置了 add_to_entry 时，不会被 isDirtyLeakName 误判为送中脏组而剔除
	cleanGroup := model.CustomGroupDef{
		Name:        "ashan-clean",
		DisplayName: "自建-不送中",
		Enabled:     true,
		Type:        "url-test",
		Order:       70,
		AddToEntry:  true,
		Filter:      model.GroupFilter{CleanOnly: true},
	}
	leakGroup := model.CustomGroupDef{
		Name:        "ashan-china-leak",
		DisplayName: "自建-送中",
		Enabled:     true,
		Type:        "select",
		Order:       99,
		AddToEntry:  true,
		Filter:      model.GroupFilter{ChinaLeakOnly: true},
	}
	atoms := []model.AtomNode{
		{Name: "Clean-Transit-1", Kind: "transit", Country: "US", ChinaExit: false},
		{Name: "Leaked-Transit-1", Kind: "transit", Country: "US", ChinaExit: true},
	}

	script, err := CompileScript([]model.CustomGroupDef{cleanGroup, leakGroup}, atoms, "ashan")
	if err != nil {
		t.Fatalf("CompileScript failed: %v", err)
	}

	mockCfg := map[string]any{
		"proxies": []any{
			map[string]any{"name": "Clean-Transit-1"},
			map[string]any{"name": "Leaked-Transit-1"},
			map[string]any{"name": "AirportNode1"},
		},
		"proxy-groups": []any{
			map[string]any{"name": "选择代理", "proxies": []any{"自动选择", "AirportNode1"}},
			map[string]any{"name": "自动选择", "proxies": []any{"AirportNode1"}},
			map[string]any{"name": "谷歌服务", "proxies": []any{"AirportNode1"}},
		},
	}
	cfgBytes, _ := json.Marshal(mockCfg)

	jsCode := script + `
const input = ` + string(cfgBytes) + `;
const processed = processConfig(input);
console.log(JSON.stringify(processed));
`
	cmd := exec.Command("node", "-e", jsCode)
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("node execution failed: %v, out: %s", err, string(out))
	}

	var processed struct {
		Groups []struct {
			Name    string   `json:"name"`
			Proxies []string `json:"proxies"`
		} `json:"proxy-groups"`
	}
	if err := json.Unmarshal(out, &processed); err != nil {
		t.Fatalf("unmarshal processed: %v", err)
	}

	// 1. 验证 选择代理 (entry) 必须包含 自建-不送中，但绝不能包含 自建-送中
	var entryProxies []string
	for _, g := range processed.Groups {
		if g.Name == "选择代理" {
			entryProxies = g.Proxies
			break
		}
	}
	hasClean := false
	hasLeak := false
	for _, p := range entryProxies {
		if p == "自建-不送中" {
			hasClean = true
		}
		if p == "自建-送中" {
			hasLeak = true
		}
	}
	if !hasClean {
		t.Errorf("expected 选择代理 to contain clean group '自建-不送中', got: %v", entryProxies)
	}
	if hasLeak {
		t.Errorf("expected 选择代理 to EXCLUDE dirty leak group '自建-送中', got: %v", entryProxies)
	}
}

func TestCompileScript_BusinessPureSelfIsolationAndCustomGroupProtection(t *testing.T) {
	if _, err := exec.LookPath("node"); err != nil {
		t.Skip("node not installed on PATH")
	}

	customGroup := model.CustomGroupDef{
		Name:        "biz-custom",
		DisplayName: "办公专用链",
		Enabled:     true,
		Type:        "select",
		Order:       50,
		AddToEntry:  true,
		Filter:      model.GroupFilter{IncludeTransit: true},
	}
	atoms := []model.AtomNode{
		{Name: "Self-Transit-1", Kind: "transit", Country: "US", ChinaExit: false},
	}

	script, err := CompileScript([]model.CustomGroupDef{customGroup}, atoms, "business")
	if err != nil {
		t.Fatalf("CompileScript(business) failed: %v", err)
	}

	mockCfg := map[string]any{
		"proxies": []any{
			map[string]any{"name": "Self-Transit-1"},
			map[string]any{"name": "Airport-HK-01"},
		},
		"proxy-groups": []any{
			map[string]any{"name": "选择代理", "type": "select", "proxies": []any{"自动选择", "香港节点", "Airport-HK-01"}},
			map[string]any{"name": "自动选择", "type": "url-test", "proxies": []any{"Airport-HK-01"}},
			map[string]any{"name": "香港节点", "type": "select", "proxies": []any{"Airport-HK-01"}},
			map[string]any{"name": "全球直连", "type": "select", "proxies": []any{"DIRECT", "选择代理"}},
			map[string]any{"name": "Truth Social", "type": "select", "proxies": []any{"Airport-HK-01"}},
			map[string]any{"name": "静态资源", "type": "select", "proxies": []any{"DIRECT"}},
		},
		"rules": []any{
			"AND,((DST-PORT,443),(NETWORK,UDP)),REJECT",
			"DOMAIN-SUFFIX,truthsocial.com,Truth Social",
			"RULE-SET,StaticResources,静态资源",
			"MATCH,全球直连",
		},
	}
	cfgBytes, _ := json.Marshal(mockCfg)
	jsCode := script + "\nconst res = processConfig(" + string(cfgBytes) + "); console.log(JSON.stringify(res));"

	cmd := exec.Command("node", "-e", jsCode)
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("node execution failed: %v, out: %s", err, string(out))
	}

	var processed struct {
		Proxies []struct {
			Name string `json:"name"`
		} `json:"proxies"`
		Groups []struct {
			Name    string   `json:"name"`
			Proxies []string `json:"proxies"`
		} `json:"proxy-groups"`
		Rules []string `json:"rules"`
	}
	if err := json.Unmarshal(out, &processed); err != nil {
		t.Fatalf("unmarshal processed: %v", err)
	}

	// 1. Business track must strip commercial airport proxy Airport-HK-01
	hasSelf := false
	for _, p := range processed.Proxies {
		if p.Name == "Airport-HK-01" {
			t.Fatalf("business track leaked commercial proxy Airport-HK-01")
		}
		if p.Name == "Self-Transit-1" {
			hasSelf = true
		}
	}
	if !hasSelf {
		t.Fatalf("expected Self-Transit-1 in business proxies")
	}

	// 2. Custom non-自建- group must be preserved, commercial group removed, 全球直连 keeps DIRECT first
	foundCustom := false
	foundDirect := false
	for _, g := range processed.Groups {
		if g.Name == "香港节点" {
			t.Fatalf("business track failed to strip commercial group 香港节点")
		}
		if g.Name == "办公专用链" {
			foundCustom = true
			if len(g.Proxies) == 0 || g.Proxies[0] != "Self-Transit-1" {
				t.Errorf("expected 办公专用链 to contain Self-Transit-1, got %v", g.Proxies)
			}
		}
		if g.Name == "全球直连" {
			foundDirect = true
			if len(g.Proxies) == 0 || g.Proxies[0] != "DIRECT" {
				t.Errorf("expected 全球直连 to keep DIRECT first, got %v", g.Proxies)
			}
		}
	}
	if !foundCustom || !foundDirect {
		t.Fatalf("expected custom=%v and direct=%v groups", foundCustom, foundDirect)
	}

	// 3. Rules targeting stripped app groups must be rewritten to surviving groups
	if len(processed.Rules) != 4 {
		t.Fatalf("expected 4 rules, got %v", processed.Rules)
	}
	if processed.Rules[0] != "AND,((DST-PORT,443),(NETWORK,UDP)),REJECT" {
		t.Errorf("AND rule mutated unexpectedly: %s", processed.Rules[0])
	}
	if processed.Rules[1] != "DOMAIN-SUFFIX,truthsocial.com,选择代理" {
		t.Errorf("expected dangling Truth Social rule to remap to 选择代理, got: %s", processed.Rules[1])
	}
	if processed.Rules[2] != "RULE-SET,StaticResources,选择代理" {
		t.Errorf("expected dangling 静态资源 rule to remap to 选择代理, got: %s", processed.Rules[2])
	}
	if processed.Rules[3] != "MATCH,全球直连" {
		t.Errorf("MATCH rule mutated unexpectedly: %s", processed.Rules[3])
	}
}

func TestCompileScript_EnforcesDialerProxyAndNormalizesChainName(t *testing.T) {
	if _, err := exec.LookPath("node"); err != nil {
		t.Skip("node not installed on PATH")
	}

	atoms := []model.AtomNode{
		{Name: "US-ACCK-4837", Kind: "transit", Country: "US"},
		{Name: "JP-ACCK-SB", Kind: "transit", Country: "JP"},
		{Name: "US-ACCK-4837 ➔ LZ-US-Pavlov-家宽", Kind: "chain", Country: "US"},
		{Name: "JP-ACCK-SB ➔ LZ-TW-HiNet-家宽", Kind: "chain", Country: "TW"},
	}
	groups := []model.CustomGroupDef{
		{
			Name:        "ashan-us-resi",
			DisplayName: "自建-美国家宽",
			Enabled:     true,
			Type:        "select",
			Order:       20,
			Filter:      model.GroupFilter{Countries: []string{"US"}, Kinds: []string{"chain"}},
		},
	}

	script, err := CompileScript(groups, atoms, "ashan")
	if err != nil {
		t.Fatalf("CompileScript failed: %v", err)
	}

	mockCfg := map[string]any{
		"proxies": []any{
			map[string]any{"name": "🇺🇸 US-ACCK-4837", "type": "vless"},
			map[string]any{"name": "🇯🇵 JP-ACCK-SB", "type": "vless"},
			map[string]any{"name": "链式|US-ACCK-4837 ➔ LZ-US-Pavlov-家宽", "type": "vless"},
			map[string]any{"name": "JP-ACCK-SB ➔ LZ-TW-HiNet-家宽", "type": "vless", "dialer-proxy": "JP--ACCK-SB"},
		},
		"proxy-groups": []any{
			map[string]any{"name": "选择代理", "type": "select", "proxies": []any{"自动选择"}},
			map[string]any{"name": "自动选择", "type": "url-test", "proxies": []any{"🇺🇸 US-ACCK-4837"}},
		},
	}
	cfgBytes, _ := json.Marshal(mockCfg)
	jsCode := script + "\nconst res = processConfig(" + string(cfgBytes) + "); console.log(JSON.stringify(res));"

	cmd := exec.Command("node", "-e", jsCode)
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("node execution failed: %v, out: %s", err, string(out))
	}

	var processed struct {
		Proxies []struct {
			Name        string `json:"name"`
			DialerProxy string `json:"dialer-proxy"`
		} `json:"proxies"`
		Groups []struct {
			Name    string   `json:"name"`
			Proxies []string `json:"proxies"`
		} `json:"proxy-groups"`
	}
	if err := json.Unmarshal(out, &processed); err != nil {
		t.Fatalf("unmarshal processed: %v", err)
	}

	dialers := map[string]string{}
	for _, p := range processed.Proxies {
		dialers[p.Name] = p.DialerProxy
	}
	if dialers["US-ACCK-4837 ➔ LZ-US-Pavlov-家宽"] != "🇺🇸 US-ACCK-4837" {
		t.Errorf("expected normalized chain dialer-proxy '🇺🇸 US-ACCK-4837', got %q (all: %+v)", dialers["US-ACCK-4837 ➔ LZ-US-Pavlov-家宽"], dialers)
	}
	if dialers["JP-ACCK-SB ➔ LZ-TW-HiNet-家宽"] != "🇯🇵 JP-ACCK-SB" {
		t.Errorf("expected legacy dialer-proxy realigned to '🇯🇵 JP-ACCK-SB', got %q", dialers["JP-ACCK-SB ➔ LZ-TW-HiNet-家宽"])
	}
}

func TestCompileScript_GlobalGroupIncludesSelfGroupsAtEnd(t *testing.T) {
	if _, err := exec.LookPath("node"); err != nil {
		t.Skip("node not installed on PATH")
	}

	groups := model.DefaultCustomGroups("ashan")
	atoms := []model.AtomNode{
		{Name: "US-ACCK-4837", Kind: "transit", Country: "US"},
		{Name: "US-ACCK-4837 ➔ LZ-US-Pavlov-家宽", Kind: "chain", Country: "US"},
	}

	script, err := CompileScript(groups, atoms, "ashan")
	if err != nil {
		t.Fatalf("CompileScript failed: %v", err)
	}

	mockCfg := map[string]any{
		"proxies": []any{
			map[string]any{"name": "US-ACCK-4837", "type": "vless"},
			map[string]any{"name": "US-ACCK-4837 ➔ LZ-US-Pavlov-家宽", "type": "vless"},
			map[string]any{"name": "Airport-HK-01", "type": "trojan"},
		},
		"proxy-groups": []any{
			map[string]any{"name": "选择代理", "type": "select", "proxies": []any{"自动选择", "香港节点"}},
			map[string]any{"name": "手动选择", "type": "select", "proxies": []any{"Airport-HK-01"}},
			map[string]any{"name": "AI服务", "type": "select", "proxies": []any{"选择代理", "Airport-HK-01"}},
			map[string]any{"name": "自动选择", "type": "url-test", "proxies": []any{"Airport-HK-01"}},
			map[string]any{"name": "香港节点", "type": "select", "proxies": []any{"Airport-HK-01"}},
			map[string]any{"name": "GLOBAL", "type": "select", "include-all": true, "proxies": []any{"选择代理", "手动选择", "AI服务", "自动选择", "香港节点", "DIRECT"}},
		},
	}
	cfgBytes, _ := json.Marshal(mockCfg)
	jsCode := script + "\nconst res = processConfig(" + string(cfgBytes) + "); console.log(JSON.stringify(res));"

	cmd := exec.Command("node", "-e", jsCode)
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("node execution failed: %v, out: %s", err, string(out))
	}

	var processed struct {
		Groups []struct {
			Name    string   `json:"name"`
			Proxies []string `json:"proxies"`
		} `json:"proxy-groups"`
	}
	if err := json.Unmarshal(out, &processed); err != nil {
		t.Fatalf("unmarshal processed: %v", err)
	}

	var globalProxies []string
	for _, g := range processed.Groups {
		if g.Name == "GLOBAL" {
			globalProxies = g.Proxies
			break
		}
	}
	if len(globalProxies) == 0 {
		t.Fatalf("expected GLOBAL group to exist")
	}

	// Simulate MetaCubeXD sorting: a = [...GLOBAL.all, 'GLOBAL']; sort((e, t) => a.indexOf(e.name) - a.indexOf(t.name))
	indexMap := make(map[string]int, len(globalProxies)+1)
	for i, name := range globalProxies {
		indexMap[name] = i
	}
	indexMap["GLOBAL"] = len(globalProxies)

	for _, g := range processed.Groups {
		if _, ok := indexMap[g.Name]; !ok {
			t.Fatalf("group %q missing from GLOBAL.proxies (would sort to index -1 at top in MetaCubeXD!): %v", g.Name, globalProxies)
		}
	}

	if globalProxies[0] != "选择代理" || globalProxies[1] != "自动选择" {
		t.Fatalf("expected GLOBAL.proxies to start with 选择代理, 自动选择; got %v", globalProxies)
	}

	seenSelf := false
	seenExtra := false
	for _, p := range globalProxies {
		if p == "DIRECT" {
			seenExtra = true
			continue
		}
		if seenExtra {
			t.Fatalf("expected extra entry DIRECT at tail after groups, got %v", globalProxies)
		}
		isSelf := strings.HasPrefix(p, "自建-") || p == "不送中"
		if isSelf {
			seenSelf = true
		} else if seenSelf {
			t.Fatalf("expected all self groups at tail of GLOBAL.proxies, found %q after self group in %v", p, globalProxies)
		}
	}
	if !seenSelf {
		t.Fatalf("expected self groups in GLOBAL.proxies, got %v", globalProxies)
	}
}

func TestCompileScript_BusinessExcludesAirportAtoms(t *testing.T) {
	groups := []model.CustomGroupDef{
		{
			Name:        "self-jp",
			DisplayName: "自建-日本",
			Type:        "select",
			Order:       1,
			Enabled:     true,
			Filter: model.GroupFilter{
				Mode:    "manual",
				NodeIDs: []string{"jp-self-1", "airport-jp-1"},
			},
		},
	}
	atoms := []model.AtomNode{
		{ID: "jp-self-1", Name: "JP-Self-Transit", Country: "JP", Kind: "transit", IsSelf: true, Online: true},
		{ID: "airport-jp-1", Name: "Airport-JP-01", Country: "JP", Kind: "airport", IsSelf: false, Online: true},
	}
	script, err := CompileScript(groups, atoms, "business")
	if err != nil {
		t.Fatalf("CompileScript business failed: %v", err)
	}
	if !strings.Contains(script, "JP-Self-Transit") {
		t.Fatalf("expected self transit node in business script, got:\n%s", script)
	}
	if strings.Contains(script, "Airport-JP-01") {
		t.Fatalf("expected airport node excluded from business script, got:\n%s", script)
	}
}
func TestCompileScript_OfflineSBNotMatchedToSoftBankResidentialAndAutoFallback(t *testing.T) {
	groups := []model.CustomGroupDef{
		{
			Name:        "ashan-transit",
			DisplayName: "自建-线路机",
			Enabled:     true,
			Type:        "url-test",
			AddToEntry:  true,
			Filter: model.GroupFilter{
				Mode:  "filter",
				Kinds: []string{"transit"},
			},
		},
		{
			Name:        "ashan-jp-resi",
			DisplayName: "自建-日本家宽",
			Enabled:     true,
			Type:        "url-test",
			AddToEntry:  true,
			Filter: model.GroupFilter{
				Mode:      "filter",
				Countries: []string{"JP"},
				Kinds:     []string{"residential", "chain"},
			},
		},
	}
	// JP-ACCK-SB is offline (absent from proxies), while 🇯🇵 日本-SoftBank动态家宽 is online.
	atoms := []model.AtomNode{
		{Name: "JP-ACCK-SB", Kind: "transit", Country: "JP"},
		{Name: "JP-AKILE-IIJ", Kind: "transit", Country: "JP"},
		{Name: "🇯🇵 日本-SoftBank动态家宽", Kind: "residential", Country: "JP"},
	}

	script, err := CompileScript(groups, atoms, "ashan")
	if err != nil {
		t.Fatalf("CompileScript: %v", err)
	}
	inputCfg := map[string]any{
		"proxies": []map[string]any{
			{"name": "JP-AKILE-IIJ"},
			{"name": "🇯🇵 日本-SoftBank动态家宽"},
			{"name": "HK-Ext-1"},
		},
		"proxy-groups": []map[string]any{
			{"name": "选择代理", "type": "select", "proxies": []string{"自动选择", "HK-Ext-1"}},
			{"name": "自动选择", "type": "url-test", "proxies": []string{"HK-Ext-1"}},
			{"name": "AI服务", "type": "select", "proxies": []string{"选择代理", "HK-Ext-1"}},
		},
		"rules": []string{"MATCH,选择代理"},
	}
	cfgBytes, _ := json.Marshal(inputCfg)
	jsCode := script + "\nconst input = " + string(cfgBytes) + ";\nconsole.log(JSON.stringify(processConfig(input)));\n"
	out, err := exec.Command("node", "-e", jsCode).CombinedOutput()
	if err != nil {
		t.Fatalf("node execution failed: %v, out: %s", err, string(out))
	}

	var processed struct {
		Groups []struct {
			Name     string   `json:"name"`
			Type     string   `json:"type"`
			URL      string   `json:"url"`
			Interval int      `json:"interval"`
			Proxies  []string `json:"proxies"`
		} `json:"proxy-groups"`
	}
	if err := json.Unmarshal(out, &processed); err != nil {
		t.Fatalf("unmarshal processed: %v", err)
	}

	for _, g := range processed.Groups {
		if g.Name == "自建-线路机" {
			for _, p := range g.Proxies {
				if strings.Contains(p, "SoftBank") || strings.Contains(p, "家宽") {
					t.Fatalf("自建-线路机 polluted with residential node %q when JP-ACCK-SB offline: %v", p, g.Proxies)
				}
			}
			if len(g.Proxies) != 1 || g.Proxies[0] != "JP-AKILE-IIJ" {
				t.Fatalf("expected 自建-线路机 to only contain JP-AKILE-IIJ, got %v", g.Proxies)
			}
		}
		if g.Name == "选择代理" {
			if g.Type != "select" {
				t.Fatalf("expected 选择代理 to keep type=select defaulting to 自动选择, got %q", g.Type)
			}
			if len(g.Proxies) == 0 || g.Proxies[0] != "自动选择" {
				t.Fatalf("expected 选择代理 first/default proxy to be 自动选择, got %v", g.Proxies)
			}
		}
		if g.Name == "AI服务" {
			if g.Type != "select" {
				t.Fatalf("expected %q to remain type=select defaulting to 选择代理, got %q", g.Name, g.Type)
			}
			if len(g.Proxies) == 0 || g.Proxies[0] != "选择代理" {
				t.Fatalf("expected %q first/default proxy to be 选择代理, got %v", g.Name, g.Proxies)
			}
			if g.URL != "" || g.Interval != 0 {
				t.Fatalf("expected %q select group to clear fallback url/interval, got url=%q interval=%d", g.Name, g.URL, g.Interval)
			}
		}
	}
}

func TestCompileScript_QExcludesTopTierAndEntrySelectsAuto(t *testing.T) {
	atoms := []model.AtomNode{
		{Name: "HK-HKG3-NAT", Kind: "transit", Country: "HK", Tier: "S", IsSelf: true},
		{Name: "HK-HKG3-NAT-919", Kind: "transit", Country: "HK", Tier: "S", IsSelf: true},
		{Name: "JP-AKILE-IIJ", Kind: "transit", Country: "JP", Tier: "A", IsSelf: true},
		{Name: "JP-ACCK-SB", Kind: "transit", Country: "JP", Tier: "A", IsSelf: true},
		{Name: "US-ACCK-4837", Kind: "transit", Country: "US", Tier: "A", IsSelf: true},
	}

	scriptQ, err := CompileScript(model.DefaultCustomGroups("q"), atoms, "q")
	if err != nil {
		t.Fatalf("CompileScript q: %v", err)
	}

	inputCfg := map[string]any{
		"proxies": []map[string]any{
			{"name": "HK-HKG3-NAT"},
			{"name": "HK-HKG3-NAT-919"},
			{"name": "JP-AKILE-IIJ"},
			{"name": "JP-ACCK-SB"},
			{"name": "US-ACCK-4837"},
			{"name": "CDN|HK 香港01|推荐"},
			{"name": "🇺🇸 美国-Pavlov动态家宽"},
		},
		"proxy-groups": []map[string]any{
			{"name": "选择代理", "type": "fallback", "url": "http://www.gstatic.com/generate_204", "interval": 300, "proxies": []string{"香港节点", "自动选择"}},
			{"name": "自动选择", "type": "url-test", "proxies": []string{"香港节点"}},
			{"name": "手动选择", "type": "select", "proxies": []string{"HK-HKG3-NAT", "JP-AKILE-IIJ", "CDN|HK 香港01|推荐"}},
			{"name": "香港节点", "type": "url-test", "proxies": []string{"HK-HKG3-NAT", "CDN|HK 香港01|推荐"}},
		},
		"rules": []string{"MATCH,选择代理"},
	}
	cfgBytes, _ := json.Marshal(inputCfg)
	jsCode := scriptQ + "\nconsole.log(JSON.stringify(processConfig(" + string(cfgBytes) + ")));\n"
	out, err := exec.Command("node", "-e", jsCode).CombinedOutput()
	if err != nil {
		t.Fatalf("node execution failed: %v, out: %s", err, string(out))
	}

	var processed struct {
		Proxies []struct {
			Name string `json:"name"`
		} `json:"proxies"`
		Groups []struct {
			Name    string   `json:"name"`
			Type    string   `json:"type"`
			URL     string   `json:"url"`
			Proxies []string `json:"proxies"`
		} `json:"proxy-groups"`
	}
	if err := json.Unmarshal(out, &processed); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}

	seen := map[string]bool{}
	for _, p := range processed.Proxies {
		seen[p.Name] = true
		if p.Name == "HK-HKG3-NAT" || p.Name == "HK-HKG3-NAT-919" || strings.Contains(p.Name, "家宽") {
			t.Fatalf("Q must NOT include top-tier S HK transit or residential proxy, got %q", p.Name)
		}
	}
	if !seen["JP-AKILE-IIJ"] || !seen["CDN|HK 香港01|推荐"] {
		t.Fatalf("Q should retain A-tier transit & commercial HK node, got %+v", processed.Proxies)
	}

	for _, g := range processed.Groups {
		for _, m := range g.Proxies {
			if m == "HK-HKG3-NAT" || m == "HK-HKG3-NAT-919" {
				t.Fatalf("Q group %s still references top-tier HK node %q", g.Name, m)
			}
		}
		if g.Name == "选择代理" {
			if g.Type != "select" || len(g.Proxies) == 0 || g.Proxies[0] != "自动选择" {
				t.Fatalf("expected 选择代理 type=select with 自动选择 first, got type=%s proxies=%v", g.Type, g.Proxies)
			}
		}
	}

	// Verify business 自动选择 does not collapse to ['DIRECT']
	scriptBiz, err := CompileScript(model.DefaultCustomGroups("business"), atoms, "business")
	if err != nil {
		t.Fatalf("CompileScript business: %v", err)
	}
	bizInput := map[string]any{
		"proxies": []map[string]any{
			{"name": "HK-HKG3-NAT"},
			{"name": "JP-AKILE-IIJ"},
			{"name": "CDN|HK 香港01|推荐"},
		},
		"proxy-groups": []map[string]any{
			{"name": "选择代理", "type": "select", "proxies": []string{"自动选择", "香港节点"}},
			{"name": "自动选择", "type": "url-test", "proxies": []string{"香港节点"}},
			{"name": "香港节点", "type": "url-test", "proxies": []string{"CDN|HK 香港01|推荐"}},
		},
		"rules": []string{"MATCH,选择代理"},
	}
	bizBytes, _ := json.Marshal(bizInput)
	outBiz, err := exec.Command("node", "-e", scriptBiz+"\nconsole.log(JSON.stringify(processConfig("+string(bizBytes)+")));\n").CombinedOutput()
	if err != nil {
		t.Fatalf("node biz execution failed: %v, out: %s", err, string(outBiz))
	}
	var procBiz struct {
		Groups []struct {
			Name    string   `json:"name"`
			Proxies []string `json:"proxies"`
		} `json:"proxy-groups"`
	}
	_ = json.Unmarshal(outBiz, &procBiz)
	for _, g := range procBiz.Groups {
		if g.Name == "自动选择" {
			if len(g.Proxies) == 0 || g.Proxies[0] == "DIRECT" {
				t.Fatalf("business 自动选择 must populate self-built clean groups rather than DIRECT, got %v", g.Proxies)
			}
		}
	}
}

func TestCompileScript_BusinessRuleFallbacksAndStrictNonChainDialer(t *testing.T) {
	atoms := []model.AtomNode{
		{Name: "HK-HKG3-NAT", Kind: "transit", Country: "HK", Tier: "S", IsSelf: true},
		{Name: "JP-ACCK-SB", Kind: "transit", Country: "JP", Tier: "A", IsSelf: true},
	}

	scriptBiz, err := CompileScript(model.DefaultCustomGroups("business"), atoms, "business")
	if err != nil {
		t.Fatalf("CompileScript business: %v", err)
	}
	bizInput := map[string]any{
		"proxies": []map[string]any{
			{"name": "HK-HKG3-NAT"},
			{"name": "JP-ACCK-SB"},
			{"name": "机场-普通节点", "dialer-proxy": "机场-JP-SB-中转"},
			{"name": "JP-ACCK-SB ➔ 🇯🇵 日本-SoftBank动态家宽", "dialer-proxy": "SB-Relay"},
		},
		"proxy-groups": []map[string]any{
			{"name": "选择代理", "type": "select", "proxies": []string{"自动选择"}},
			{"name": "自动选择", "type": "url-test", "proxies": []string{"DIRECT"}},
			{"name": "全球直连", "type": "select", "proxies": []string{"DIRECT"}},
			{"name": "静态资源", "type": "select", "proxies": []string{"选择代理"}},
			{"name": "金融服务", "type": "select", "proxies": []string{"DIRECT"}},
		},
		"rules": []string{
			"GEOSITE,category-finance,金融服务",
			"RULE-SET,StaticResources,静态资源",
			"RULE-SET,CDNResources,静态资源",
			"GEOSITE,category-ai-!cn,AI服务",
			"MATCH,选择代理",
		},
	}
	bizBytes, _ := json.Marshal(bizInput)
	outBiz, err := exec.Command("node", "-e", scriptBiz+"\nconsole.log(JSON.stringify(processConfig("+string(bizBytes)+")));\n").CombinedOutput()
	if err != nil {
		t.Fatalf("node biz execution failed: %v, out: %s", err, string(outBiz))
	}
	var procBiz struct {
		Proxies []map[string]any `json:"proxies"`
		Rules   []string         `json:"rules"`
	}
	if err := json.Unmarshal(outBiz, &procBiz); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	ruleMap := map[string]string{}
	for _, r := range procBiz.Rules {
		parts := strings.Split(r, ",")
		if len(parts) >= 3 {
			ruleMap[parts[1]] = parts[2]
		}
	}
	if got := ruleMap["category-finance"]; got != "全球直连" && got != "DIRECT" {
		t.Fatalf("expected business category-finance -> 全球直连/DIRECT, got %q (rules=%v)", got, procBiz.Rules)
	}
	if got := ruleMap["StaticResources"]; got != "选择代理" {
		t.Fatalf("expected business StaticResources -> 选择代理, got %q (rules=%v)", got, procBiz.Rules)
	}
	if got := ruleMap["CDNResources"]; got != "选择代理" {
		t.Fatalf("expected business CDNResources -> 选择代理, got %q (rules=%v)", got, procBiz.Rules)
	}

	// Verify non-chain dialer-proxy is NOT hijacked by fuzzy transit substring match, while chain node IS aligned.
	scriptAshan, err := CompileScript(model.DefaultCustomGroups("ashan"), atoms, "ashan")
	if err != nil {
		t.Fatalf("CompileScript ashan: %v", err)
	}
	outAshan, err := exec.Command("node", "-e", scriptAshan+"\nconsole.log(JSON.stringify(processConfig("+string(bizBytes)+")));\n").CombinedOutput()
	if err != nil {
		t.Fatalf("node ashan execution failed: %v, out: %s", err, string(outAshan))
	}
	var procAshan struct {
		Proxies []map[string]any `json:"proxies"`
	}
	if err := json.Unmarshal(outAshan, &procAshan); err != nil {
		t.Fatalf("unmarshal ashan: %v", err)
	}
	for _, p := range procAshan.Proxies {
		name, _ := p["name"].(string)
		if name == "机场-普通节点" && p["dialer-proxy"] != "机场-JP-SB-中转" {
			t.Fatalf("non-chain dialer-proxy was hijacked: got %v, want 机场-JP-SB-中转", p["dialer-proxy"])
		}
		if strings.Contains(name, "➔") && p["dialer-proxy"] != "JP-ACCK-SB" {
			t.Fatalf("chain dialer-proxy was not aligned to JP-ACCK-SB: got %v", p["dialer-proxy"])
		}
	}
}

func TestCompileScript_SystemAndDomesticGroupsIncludeResidentialInAshanAndBusiness(t *testing.T) {
	atoms := []model.AtomNode{
		{Name: "HK-HKG3-NAT", Kind: "transit", Country: "HK", Tier: "S", IsSelf: true},
		{Name: "JP-ACCK-SB", Kind: "transit", Country: "JP", Tier: "A", IsSelf: true},
		{Name: "🇺🇸 美国-Verizon家宽", Kind: "residential", Country: "US", IsSelf: true},
	}

	input := map[string]any{
		"proxies": []map[string]any{
			{"name": "HK-HKG3-NAT"},
			{"name": "JP-ACCK-SB"},
			{"name": "🇺🇸 美国-Verizon家宽"},
			{"name": "CDN|HK 香港01|推荐"},
		},
		"proxy-groups": []map[string]any{
			{"name": "选择代理", "type": "select", "proxies": []string{"自动选择", "CDN|HK 香港01|推荐"}},
			{"name": "自动选择", "type": "url-test", "proxies": []string{"CDN|HK 香港01|推荐"}},
			{"name": "故障转移", "type": "fallback", "proxies": []string{"CDN|HK 香港01|推荐"}},
			{"name": "苹果服务", "type": "select", "proxies": []string{"选择代理", "CDN|HK 香港01|推荐", "DIRECT"}},
			{"name": "微软服务", "type": "select", "proxies": []string{"选择代理", "CDN|HK 香港01|推荐", "DIRECT"}},
			{"name": "Final", "type": "select", "proxies": []string{"选择代理", "DIRECT"}},
			{"name": "金融服务", "type": "select", "proxies": []string{"DIRECT", "CDN|HK 香港01|推荐"}},
			{"name": "哔哩哔哩", "type": "select", "proxies": []string{"DIRECT", "CDN|HK 香港01|推荐"}},
			{"name": "搜狗输入法", "type": "select", "proxies": []string{"DIRECT", "REJECT"}},
			{"name": "广告拦截", "type": "select", "proxies": []string{"REJECT", "DIRECT"}},
		},
		"rules": []string{"MATCH,Final"},
	}
	inBytes, _ := json.Marshal(input)

	// Check ashan
	scriptAshan, err := CompileScript(model.DefaultCustomGroups("ashan"), atoms, "ashan")
	if err != nil {
		t.Fatalf("CompileScript ashan: %v", err)
	}
	outAshan, err := exec.Command("node", "-e", scriptAshan+"\nconsole.log(JSON.stringify(processConfig("+string(inBytes)+")));\n").CombinedOutput()
	if err != nil {
		t.Fatalf("node ashan failed: %v, out: %s", err, string(outAshan))
	}
	var proc struct {
		Groups []struct {
			Name    string   `json:"name"`
			Type    string   `json:"type"`
			Proxies []string `json:"proxies"`
		} `json:"proxy-groups"`
	}
	if err := json.Unmarshal(outAshan, &proc); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	has := func(list []string, target string) bool {
		for _, x := range list {
			if x == target {
				return true
			}
		}
		return false
	}
	gmap := map[string]struct {
		Type    string
		Proxies []string
	}{}
	for _, g := range proc.Groups {
		gmap[g.Name] = struct {
			Type    string
			Proxies []string
		}{g.Type, g.Proxies}
	}
	for _, sysName := range []string{"苹果服务", "微软服务", "Final"} {
		g := gmap[sysName]
		if g.Type != "select" || len(g.Proxies) == 0 || g.Proxies[0] != "选择代理" {
			t.Fatalf("expected %s type=select p0=选择代理, got type=%s proxies=%v", sysName, g.Type, g.Proxies)
		}
		if !has(g.Proxies, "自建-美国家宽") || !has(g.Proxies, "自建-家宽分组") || !has(g.Proxies, "自建-线路机") {
			t.Fatalf("expected %s to include residential & transit groups, got %v", sysName, g.Proxies)
		}
	}
	for _, domName := range []string{"金融服务", "哔哩哔哩"} {
		g := gmap[domName]
		if g.Type != "select" || len(g.Proxies) == 0 || g.Proxies[0] != "DIRECT" {
			t.Fatalf("expected %s to keep DIRECT first, got %v", domName, g.Proxies)
		}
		if !has(g.Proxies, "自建-美国家宽") || !has(g.Proxies, "自建-家宽分组") {
			t.Fatalf("expected %s to also expose residential groups at tail, got %v", domName, g.Proxies)
		}
	}
	if has(gmap["搜狗输入法"].Proxies, "自建-家宽分组") || has(gmap["广告拦截"].Proxies, "自建-家宽分组") {
		t.Fatalf("搜狗输入法/广告拦截 should NOT contain self residential groups")
	}

	// Check business also exposes residential groups in 苹果服务, 微软服务, Final
	scriptBiz, err := CompileScript(model.DefaultCustomGroups("business"), atoms, "business")
	if err != nil {
		t.Fatalf("CompileScript business: %v", err)
	}
	outBiz, err := exec.Command("node", "-e", scriptBiz+"\nconsole.log(JSON.stringify(processConfig("+string(inBytes)+")));\n").CombinedOutput()
	if err != nil {
		t.Fatalf("node biz failed: %v, out: %s", err, string(outBiz))
	}
	var procBiz struct {
		Groups []struct {
			Name    string   `json:"name"`
			Type    string   `json:"type"`
			Proxies []string `json:"proxies"`
		} `json:"proxy-groups"`
	}
	if err := json.Unmarshal(outBiz, &procBiz); err != nil {
		t.Fatalf("unmarshal biz: %v", err)
	}
	for _, g := range procBiz.Groups {
		if g.Name == "苹果服务" || g.Name == "微软服务" || g.Name == "Final" {
			if g.Type != "select" || len(g.Proxies) == 0 || g.Proxies[0] != "选择代理" {
				t.Fatalf("business %s expected select p0=选择代理, got %s %v", g.Name, g.Type, g.Proxies)
			}
			if !has(g.Proxies, "自建-美国家宽") || !has(g.Proxies, "自建-家宽分组") {
				t.Fatalf("business %s expected residential groups, got %v", g.Name, g.Proxies)
			}
		}
	}
}

func TestCompileScript_OtherResiVsOtherTransitSeparation(t *testing.T) {
	baseAtoms := []model.AtomNode{
		{Name: "HK-HKG3-NAT", Kind: "transit", Country: "HK", Tier: "S", IsSelf: true},
		{Name: "JP-ACCK-SB", Kind: "transit", Country: "JP", Tier: "A", IsSelf: true},
		{Name: "🇭🇰 中国香港-HKT动态家宽", Kind: "residential", Country: "HK", IsSelf: true},
		{Name: "🇵🇭 菲律宾-DITO动态家宽", Kind: "residential", Country: "PH", IsSelf: true},
		{Name: "🇸🇬 新加坡-StarHub动态家宽", Kind: "residential", Country: "SG", IsSelf: true},
	}
	inputNoOtherTransit := map[string]any{
		"proxies": []map[string]any{
			{"name": "HK-HKG3-NAT"},
			{"name": "JP-ACCK-SB"},
			{"name": "🇭🇰 中国香港-HKT动态家宽"},
			{"name": "🇵🇭 菲律宾-DITO动态家宽"},
			{"name": "🇸🇬 新加坡-StarHub动态家宽"},
			{"name": "DE-Transit-01"},
		},
		"proxy-groups": []map[string]any{
			{"name": "选择代理", "type": "select", "proxies": []string{"自动选择", "HK-HKG3-NAT"}},
			{"name": "自动选择", "type": "url-test", "proxies": []string{"HK-HKG3-NAT"}},
		},
		"rules": []string{"MATCH,选择代理"},
	}
	b, _ := json.Marshal(inputNoOtherTransit)

	// 1. When 0 other-region transit nodes exist, 自建-其他线路机 is omitted (no empty DIRECT leak, no dangling ref in 选择代理),
	//    while 自建-其他家宽 collects HK, PH, SG residential nodes.
	s1, err := CompileScript(model.DefaultCustomGroups("ashan"), baseAtoms, "ashan")
	if err != nil {
		t.Fatalf("CompileScript: %v", err)
	}
	out1, err := exec.Command("node", "-e", s1+"\nconsole.log(JSON.stringify(processConfig("+string(b)+")));\n").CombinedOutput()
	if err != nil {
		t.Fatalf("node s1 failed: %v, out: %s", err, string(out1))
	}
	var p1 struct {
		Groups []struct {
			Name    string   `json:"name"`
			Proxies []string `json:"proxies"`
		} `json:"proxy-groups"`
	}
	if err := json.Unmarshal(out1, &p1); err != nil {
		t.Fatalf("unmarshal p1: %v", err)
	}
	gm1 := map[string][]string{}
	for _, g := range p1.Groups {
		gm1[g.Name] = g.Proxies
	}
	if _, exists := gm1["自建-其他线路机"]; exists {
		t.Fatalf("expected 自建-其他线路机 omitted when 0 other-region transit nodes exist, got %v", gm1["自建-其他线路机"])
	}
	for _, ref := range gm1["选择代理"] {
		if ref == "自建-其他线路机" {
			t.Fatalf("选择代理 has dangling ref 自建-其他线路机")
		}
	}
	otherResi := gm1["自建-其他家宽"]
	if len(otherResi) != 3 {
		t.Fatalf("expected 自建-其他家宽 to include HK, PH, SG residential (3), got %v", otherResi)
	}

	// 2. When a DE transit node is added, 自建-其他线路机 appears with ONLY DE-Transit-01 (no residential nodes).
	withOtherTransit := append(append([]model.AtomNode(nil), baseAtoms...), model.AtomNode{Name: "DE-Transit-01", Kind: "transit", Country: "DE", Tier: "A", IsSelf: true})
	s2, err := CompileScript(model.DefaultCustomGroups("ashan"), withOtherTransit, "ashan")
	if err != nil {
		t.Fatalf("CompileScript s2: %v", err)
	}
	out2, err := exec.Command("node", "-e", s2+"\nconsole.log(JSON.stringify(processConfig("+string(b)+")));\n").CombinedOutput()
	if err != nil {
		t.Fatalf("node s2 failed: %v, out: %s", err, string(out2))
	}
	var p2 struct {
		Groups []struct {
			Name    string   `json:"name"`
			Proxies []string `json:"proxies"`
		} `json:"proxy-groups"`
	}
	_ = json.Unmarshal(out2, &p2)
	gm2 := map[string][]string{}
	for _, g := range p2.Groups {
		gm2[g.Name] = g.Proxies
	}
	ot := gm2["自建-其他线路机"]
	if len(ot) != 1 || ot[0] != "DE-Transit-01" {
		t.Fatalf("expected 自建-其他线路机 to contain only [DE-Transit-01], got %v", ot)
	}
}
