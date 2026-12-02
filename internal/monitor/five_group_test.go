package monitor

import (
	"strings"
	"testing"

	"vpn-probe/internal/model"
)

func TestClassifyIntoFiveGroups(t *testing.T) {
	// 1. 模拟各类线路机
	transits := []*model.NodeProbeResult{
		{
			Name:        "美西 ACCK 洛杉矶 4837 — VLESS Reality",
			OriginalURL: "vless://u1@38.175.222.44:36564#US-LAX-ACCK-4837-Reality",
			ExitCountry: "US",
			Online:      true,
			NodeType:    "transit",
			ChinaExit:   false,
		},
		{
			Name:        "美西 LAX — VLESS WS（CF/OpenResty 443 救活）",
			OriginalURL: "vless://u2@lax-free.1992004.xyz:443?host_group=38.175.222.44#US-LAX-CF-WS",
			ExitCountry: "US",
			Online:      true,
			NodeType:    "transit",
			ChinaExit:   false, // 待命救活节点，直连存活时不应进入活跃线路
		},
		{
			Name:        "东京软银 — VLESS Reality Vision",
			OriginalURL: "vless://u3@45.192.242.72:24444#JP-Tokyo-Softbank-Reality-Vision",
			ExitCountry: "JP",
			Online:      true,
			NodeType:    "transit",
			ChinaExit:   false,
		},
		{
			Name:        "东京 IIJ — VLESS Reality",
			OriginalURL: "vless://u4@156.231.113.91:33339#JP-Tokyo-IIJ-Reality",
			ExitCountry: "JP",
			Online:      true,
			NodeType:    "transit",
			ChinaExit:   false,
		},
		{
			Name:        "新加坡自建 — VLESS Reality",
			OriginalURL: "vless://u5@1.2.3.4:443#SG-Direct",
			ExitCountry: "SG",
			Online:      true,
			NodeType:    "transit",
			ChinaExit:   false,
		},
		{
			Name:        "某送中测试自建机",
			OriginalURL: "vless://u6@5.6.7.8:443#Leaked-CN",
			ExitCountry: "CN",
			Online:      true,
			NodeType:    "transit",
			ChinaExit:   true, // 送中节点！必须隔离！
		},
	}

	// 2. 模拟家宽机
	resis := []*model.NodeProbeResult{
		{
			Name:        "LZ-US-Pavlov-家宽01",
			OriginalURL: "socks5://u:p@1.2.3.4:1001#LZ-US-Pavlov-家宽01",
			ExitCountry: "US",
			Online:      true,
			NodeType:    "residential",
			ChinaExit:   false,
		},
		{
			Name:        "LZ-JP-SoftBank-家宽01",
			OriginalURL: "socks5://u:p@1.2.3.4:2001#LZ-JP-SoftBank-家宽01",
			ExitCountry: "JP",
			Online:      true,
			NodeType:    "residential",
			ChinaExit:   false,
		},
	}

	// 3. 模拟链式中继代理 (美区 + 日区)
	chains := []string{
		"socks5://u:p@1.2.3.4:1001?dialerProxy=美西+ACCK+洛杉矶+4837#链式|美西4837 ➔ LZ-US-Pavlov-家宽01",
		"socks5://u:p@1.2.3.4:2001?dialerProxy=东京软银#链式|东京软银 ➔ LZ-JP-SoftBank-家宽01",
	}

	payload := ClassifyIntoFiveGroups(transits, resis, chains)

	// 1. 验证送中隔离
	if len(payload.ChinaLeakNodes) != 1 || !strings.Contains(payload.ChinaLeakNodes[0], "Leaked-CN") {
		t.Fatalf("expected 1 leak node in ChinaLeakNodes, got: %v", payload.ChinaLeakNodes)
	}

	// 2. 送中节点绝不应出现在任何干净组
	for _, n := range append(payload.TransitNodes, append(payload.USResiNodes, payload.JPResiNodes...)...) {
		if strings.Contains(n, "Leaked-CN") {
			t.Fatalf("china leak node leaked into clean groups: %s", n)
		}
	}

	// 3. 验证线路机 (美西4837, 东京软银, 东京IIJ, 新加坡自建) 共 4 个，CF-WS 待命被隐藏
	if len(payload.TransitNodes) != 4 {
		t.Errorf("expected 4 transit nodes, got %d: %v", len(payload.TransitNodes), payload.TransitNodes)
	}
	for _, n := range payload.TransitNodes {
		if strings.Contains(n, "CF-WS") {
			t.Errorf("standby CF-WS node should be hidden from transit nodes: %s", n)
		}
	}

	// 4. 验证美国家宽分组 (LZ-US家宽直连 + 链式美西拉家宽，纯家宽不混入线路机，杜绝同名冲突)
	if len(payload.USResiNodes) != 2 {
		t.Errorf("expected 2 US nodes (resi + chain), got %d: %v", len(payload.USResiNodes), payload.USResiNodes)
	}

	// 5. 验证日本家宽分组 (LZ-JP家宽直连 + 链式软银拉家宽，纯家宽不混入线路机)
	if len(payload.JPResiNodes) != 2 {
		t.Errorf("expected 2 JP nodes (resi + chain), got %d: %v", len(payload.JPResiNodes), payload.JPResiNodes)
	}

	// 6. 验证其他家宽组 (无其他家宽)
	if len(payload.OtherNodes) != 0 {
		t.Errorf("expected 0 other resi nodes, got: %v", payload.OtherNodes)
	}
}

func TestMergeCustomChains(t *testing.T) {
	tmpDir := t.TempDir()
	customPath := tmpDir + "/custom_chains.json"
	revert := SetCustomChainsFileForTest(customPath)
	defer revert()

	base := []string{
		"socks5://u:p@1.1.1.1:1001#链式|4837 ➔ LZ-US-Frontier",
		"socks5://u:p@1.1.1.1:1002#链式|4837 ➔ LZ-JP-SoftBank",
	}

	// 1. 无自定义链式时原样返回
	merged := mergeCustomChains(base)
	if len(merged) != 2 {
		t.Fatalf("expected 2 chains when custom empty, got %d", len(merged))
	}

	// 2. 写入自定义链式 (一条重复，一条全新)
	customChains := []CustomChainBind{
		{
			ID:          "c1",
			ChainURL:    "socks5://u:p@1.1.1.1:1001#链式|4837 ➔ LZ-US-Frontier", // 重复
			TransitName: "4837",
		},
		{
			ID:          "c2",
			ChainURL:    "socks5://u:p@1.1.1.1:1003#链式|IIJ ➔ LZ-SG-StarHub", // 全新
			TransitName: "IIJ",
		},
	}
	if err := SaveCustomChains(customChains); err != nil {
		t.Fatalf("save custom chains: %v", err)
	}

	merged = mergeCustomChains(base)
	if len(merged) != 3 {
		t.Fatalf("expected 3 chains after merging without duplicate, got %d: %v", len(merged), merged)
	}

	foundNew := false
	for _, ch := range merged {
		if strings.Contains(ch, "LZ-SG-StarHub") {
			foundNew = true
			break
		}
	}
	if !foundNew {
		t.Fatalf("expected merged custom chain 'LZ-SG-StarHub' to be present")
	}
}

func TestClassifyIntoFiveGroups_ChainChinaExitQuarantine(t *testing.T) {
	// 验证：当链式节点的中继或落地家宽端任一端送中，该链必须被送中隔离箱拦截，严禁漏入干净分组
	transits := []*model.NodeProbeResult{
		{
			Name:        "US-Clean-Transit",
			OriginalURL: "vless://u1@1.1.1.1:443#US-Clean-Transit",
			ExitCountry: "US",
			Online:      true,
			NodeType:    "transit",
			ChinaExit:   false,
		},
		{
			Name:        "US-Leaked-Transit",
			OriginalURL: "vless://u2@2.2.2.2:443#US-Leaked-Transit",
			ExitCountry: "CN",
			Online:      true,
			NodeType:    "transit",
			ChinaExit:   true, // 送中中继
		},
	}
	resis := []*model.NodeProbeResult{
		{
			Name:        "LZ-US-Clean-家宽",
			OriginalURL: "socks5://u:***@167.104.167.151:1001#LZ-US-Clean-家宽",
			ExitCountry: "US",
			Online:      true,
			NodeType:    "residential",
			ChinaExit:   false,
		},
		{
			Name:        "LZ-US-Leaked-家宽",
			OriginalURL: "socks5://u:***@167.104.167.151:1002#LZ-US-Leaked-家宽",
			ExitCountry: "CN",
			Online:      true,
			NodeType:    "residential",
			ChinaExit:   true, // 送中落地家宽
		},
	}

	chains := []string{
		// 1. 全干净链式
		"socks5://u:***@167.104.167.151:1001?dialerProxy=US-Clean-Transit#链式|US-Clean-Transit ➔ LZ-US-Clean-家宽",
		// 2. 落地送中链式
		"socks5://u:***@167.104.167.151:1002?dialerProxy=US-Clean-Transit#链式|US-Clean-Transit ➔ LZ-US-Leaked-家宽",
		// 3. 中继送中链式
		"socks5://u:***@167.104.167.151:1001?dialerProxy=US-Leaked-Transit#链式|US-Leaked-Transit ➔ LZ-US-Clean-家宽",
	}

	payload := ClassifyIntoFiveGroups(transits, resis, chains)

	// 验证 ChinaLeakNodes 应收拢：1 个送中线路机 + 1 个送中家宽 + 2 个送中链式 = 共 4 个送中项
	if len(payload.ChinaLeakNodes) != 4 {
		t.Fatalf("expected 4 nodes in ChinaLeakNodes, got %d: %v", len(payload.ChinaLeakNodes), payload.ChinaLeakNodes)
	}

	// 验证干净美区组只能包含干净节点，绝不能包含送中链
	for _, n := range payload.USResiNodes {
		if strings.Contains(n, "Leaked") {
			t.Fatalf("leaking chain contaminated USResiNodes: %s", n)
		}
	}
	// 验证唯一存活的干净链式进入了 USResiNodes
	foundCleanChain := false
	for _, n := range payload.USResiNodes {
		if strings.Contains(n, "US-Clean-Transit ➔ LZ-US-Clean-家宽") {
			foundCleanChain = true
			break
		}
	}
	if !foundCleanChain {
		t.Fatalf("expected clean chain to be present in USResiNodes")
	}
}

func TestClassifyIntoFiveGroups_ChainURLParameterSafety(t *testing.T) {
	transits := []*model.NodeProbeResult{
		{
			Name:        "JP-SoftBank",
			OriginalURL: "vless://u1@45.192.242.72:24444#JP-SoftBank",
			ExitCountry: "JP",
			Online:      true,
			NodeType:    "transit",
			ChinaExit:   false,
		},
	}
	resis := []*model.NodeProbeResult{
		{
			Name:        "LZ-JP-KDDI-家宽",
			OriginalURL: "socks5://u:***@167.104.167.151:20640#LZ-JP-KDDI-家宽",
			ExitCountry: "JP",
			Online:      true,
			NodeType:    "residential",
			ChinaExit:   false,
		},
	}

	// URL query 参数中包含特殊字符 | 与复杂的 Reality 参数
	chains := []string{
		"vless://uuid@167.104.167.151:20640?encryption=none&pbk=key|split&sni=apple.com&dialerProxy=JP-SoftBank#链式|JP-SoftBank ➔ LZ-JP-KDDI-家宽",
	}

	payload := ClassifyIntoFiveGroups(transits, resis, chains)

	if len(payload.JPResiNodes) != 2 { // 1 resi + 1 chain (纯家宽分组不混入线路机，杜绝同名冲突)
		t.Fatalf("expected 3 nodes in JPResiNodes, got %d: %v", len(payload.JPResiNodes), payload.JPResiNodes)
	}
	foundChain := false
	for _, n := range payload.JPResiNodes {
		if strings.Contains(n, "JP-SoftBank ➔ LZ-JP-KDDI-家宽") {
			foundChain = true
			break
		}
	}
	if !foundChain {
		t.Fatalf("expected complex URL chain to be safely resolved into JPResiNodes")
	}
}

func TestClassifyIntoFiveGroups_NilAndEmptyNameEdgeCases(t *testing.T) {
	// 验证：包含 nil 节点、包含空 Name 送中节点、包含短名称送中节点时，不会引发 panic 或误判隔离
	transits := []*model.NodeProbeResult{
		nil, // nil 节点防护
		{
			ID:          "1", // 短 ID 不得污染名字包含 "1" 的干净节点
			Name:        "",  // 空 Name 送中节点防护
			OriginalURL: "vless://u1@1.1.1.1:443#EmptyName",
			ExitCountry: "CN",
			Online:      true,
			NodeType:    "transit",
			ChinaExit:   true,
		},
		{
			ID:          "leak-transit",
			Name:        "US-Leaked-Transit-Extra",
			OriginalURL: "vless://u2@2.2.2.2:443#US-Leaked-Transit-Extra",
			ExitCountry: "CN",
			Online:      true,
			NodeType:    "transit",
			ChinaExit:   true,
		},
		{
			ID:          "clean-transit",
			Name:        "Transit", // 名字为 "Transit"，恰为送中节点的子串，但不得被误杀
			OriginalURL: "vless://u3@3.3.3.3:443#Transit",
			ExitCountry: "US",
			Online:      true,
			NodeType:    "transit",
			ChinaExit:   false,
		},
	}
	resis := []*model.NodeProbeResult{
		nil, // nil 节点防护
		{
			ID:          "resi-01",
			Name:        "LZ-US-Resi-01", // 含有 "1"，不得被 ID="1" 误杀
			OriginalURL: "socks5://u:***@167.104.167.151:1001#LZ-US-Resi-01",
			ExitCountry: "US",
			Online:      true,
			NodeType:    "residential",
			ChinaExit:   false,
		},
	}

	chains := []string{
		"socks5://u:***@167.104.167.151:1001?dialerProxy=Transit#链式|Transit ➔ LZ-US-Resi-01",
	}

	payload := ClassifyIntoFiveGroups(transits, resis, chains)

	// 验证干净链进入 USResiNodes，没有发生误杀
	foundCleanChain := false
	for _, n := range payload.USResiNodes {
		if strings.Contains(n, "Transit ➔ LZ-US-Resi-01") {
			foundCleanChain = true
			break
		}
	}
	if !foundCleanChain {
		t.Fatalf("clean chain was falsely quarantined due to substring collision or empty name! USResiNodes: %v, ChinaLeakNodes: %v", payload.USResiNodes, payload.ChinaLeakNodes)
	}
}

func TestClassifyIntoFiveGroups_EmojiAndPrefixDualContainmentLeak(t *testing.T) {
	// 测试当 transit 节点名称包含 emoji 前缀（如 🇯🇵 JP-Tokyo-Softbank），而链式标签不带 emoji（或反过来）时，
	// 双向包含送中核验能够精准阻断送中中继，并隔离至 ChinaLeakNodes
	transits := []*model.NodeProbeResult{
		{
			ID:          "jp-sb",
			Name:        "🇯🇵 JP-Tokyo-Softbank", // 真实节点带有国旗 emoji
			OriginalURL: "vless://u1@1.1.1.1:443#%F0%9F%87%AF%F0%9F%87%B5%20JP-Tokyo-Softbank",
			ExitCountry: "JP",
			Online:      true,
			NodeType:    "transit",
			ChinaExit:   true, // 中继送中！
		},
		{
			ID:          "us-lax",
			Name:        "US-LAX-4837",
			OriginalURL: "vless://u2@2.2.2.2:443#US-LAX-4837",
			ExitCountry: "US",
			Online:      true,
			NodeType:    "transit",
			ChinaExit:   false,
		},
	}

	resis := []*model.NodeProbeResult{
		{
			ID:          "us-pavlov",
			Name:        "LZ-US-Pavlov-家宽",
			OriginalURL: "socks5://u:***@167.104.167.151:1001#LZ-US-Pavlov-家宽",
			ExitCountry: "US",
			Online:      true,
			NodeType:    "residential",
			ChinaExit:   false,
		},
		{
			ID:          "tw-hinet",
			Name:        "🇹🇼 LZ-TW-HiNet-家宽", // 落地家宽带有 emoji
			OriginalURL: "socks5://u:***@167.104.167.151:1002#LZ-TW-HiNet-家宽",
			ExitCountry: "TW",
			Online:      true,
			NodeType:    "residential",
			ChinaExit:   true, // 落地家宽送中！
		},
	}

	chains := []string{
		// 链式 1: 中继带有 emoji 差异 (标签无 emoji，节点有 emoji) -> 必须被识别送中
		"socks5://u:***@167.104.167.151:1001?dialerProxy=JP-Tokyo-Softbank#链式|JP-Tokyo-Softbank ➔ LZ-US-Pavlov-家宽",
		// 链式 2: 落地带有 emoji 差异 (标签无 emoji，节点有 emoji) -> 必须被识别送中
		"socks5://u:***@167.104.167.151:1002?dialerProxy=US-LAX-4837#链式|US-LAX-4837 ➔ LZ-TW-HiNet-家宽",
		// 链式 3: 纯洁链式 (美西中继拉美国家宽) -> 必须正常进入 USResiNodes
		"socks5://u:***@167.104.167.151:1001?dialerProxy=US-LAX-4837#链式|US-LAX-4837 ➔ LZ-US-Pavlov-家宽",
	}

	payload := ClassifyIntoFiveGroups(transits, resis, chains)

	// 验证链式 1 与链式 2 被精准隔离进 ChinaLeakNodes
	leakedChain1Found := false
	leakedChain2Found := false
	for _, n := range payload.ChinaLeakNodes {
		if strings.Contains(n, "JP-Tokyo-Softbank ➔ LZ-US-Pavlov-家宽") {
			leakedChain1Found = true
		}
		if strings.Contains(n, "US-LAX-4837 ➔ LZ-TW-HiNet-家宽") {
			leakedChain2Found = true
		}
	}
	if !leakedChain1Found {
		t.Fatalf("chain 1 with relay ChinaExit failed to be quarantined! ChinaLeakNodes: %v", payload.ChinaLeakNodes)
	}
	if !leakedChain2Found {
		t.Fatalf("chain 2 with residential ChinaExit failed to be quarantined! ChinaLeakNodes: %v", payload.ChinaLeakNodes)
	}

	// 验证链式 1 与链式 2 没有泄漏至正常分组
	for _, n := range payload.USResiNodes {
		if strings.Contains(n, "JP-Tokyo-Softbank ➔ LZ-US-Pavlov-家宽") {
			t.Fatalf("chain 1 leaked into USResiNodes!")
		}
	}
	for _, n := range payload.OtherNodes {
		if strings.Contains(n, "US-LAX-4837 ➔ LZ-TW-HiNet-家宽") {
			t.Fatalf("chain 2 leaked into OtherNodes!")
		}
	}

	// 验证干净链式 3 正常存在于 USResiNodes
	cleanFound := false
	for _, n := range payload.USResiNodes {
		if strings.Contains(n, "US-LAX-4837 ➔ LZ-US-Pavlov-家宽") {
			cleanFound = true
			break
		}
	}
	if !cleanFound {
		t.Fatalf("clean chain 3 was not found in USResiNodes: %v", payload.USResiNodes)
	}
}

func TestMatchNodeName_NonASCIICollisionProtection(t *testing.T) {
	// 1. 验证 Emoji 与常见装饰符号前缀能正常匹配
	emojiCases := [][2]string{
		{"JP-Tokyo", "🇯🇵 JP-Tokyo"},
		{"🇯🇵 JP-Tokyo", "JP-Tokyo"},
		{"jp-tokyo", "🇯🇵 JP-Tokyo"},
		{"🇯🇵 JP-Tokyo", "jp-tokyo"},
		{"lz-tw-hinet-家宽", "🇹🇼 LZ-TW-HiNet-家宽"},
		{"LZ-TW-HiNet-家宽", "🇹🇼 LZ-TW-HiNet-家宽"},
		{"US-LAX", "🚀 US-LAX"},
		{"Node-01", "✨ | Node-01"},
		{"ExactMatch", "ExactMatch"},
		{"case_insensitive", "CASE_INSENSITIVE"},
	}
	for _, pair := range emojiCases {
		if !MatchNodeName(pair[0], pair[1]) {
			t.Errorf("expected MatchNodeName(%q, %q) = true, got false", pair[0], pair[1])
		}
	}

	// 2. 验证人类语言（如中文、英文、数字等）前缀绝不能被误判为 Emoji，杜绝子串碰撞误杀
	textCollisionCases := [][2]string{
		{"专线", "送中-专线"},
		{"送中-专线", "专线"},
		{"家宽", "美国家宽"},
		{"东京软银", "香港-东京软银"},
		{"BGP", "上海-BGP"},
		{"Transit", "US-Leaked-Transit"},
		{"Node-1", "Node-11"},
		{"", "Node"},
		{"Node", ""},
	}
	for _, pair := range textCollisionCases {
		if MatchNodeName(pair[0], pair[1]) {
			t.Errorf("expected MatchNodeName(%q, %q) = false (non-ASCII text prefix must not be treated as emoji), got true", pair[0], pair[1])
		}
	}
}

func TestClassifyIntoFiveGroups_CompactChainQuarantineAndClassification(t *testing.T) {
	transits := []*model.NodeProbeResult{
		{
			Name:        "JP-Tokyo-IIJ-Reality",
			OriginalURL: "vless://u1@1.1.1.1:443#JP-Tokyo-IIJ-Reality",
			ExitCountry: "JP",
			Online:      true,
			NodeType:    "transit",
			ChinaExit:   false,
		},
		{
			Name:        "JP--ACCK-SB",
			OriginalURL: "ss://m:p@2.2.2.2:24443#JP--ACCK-SB",
			ExitCountry: "JP",
			Online:      true,
			NodeType:    "transit",
			ChinaExit:   false,
		},
		{
			Name:        "US-LAX-ACCK-4837-Reality",
			OriginalURL: "vless://u3@3.3.3.3:443#US-LAX-ACCK-4837-Reality",
			ExitCountry: "CN",
			Online:      true,
			NodeType:    "transit",
			ChinaExit:   true, // 送中线路机
		},
	}

	resis := []*model.NodeProbeResult{
		{
			Name:        "LZ-US-Frontier-家宽",
			OriginalURL: "vless://u4@4.4.4.4:443#LZ-US-Frontier-家宽",
			ExitCountry: "US",
			Online:      true,
			NodeType:    "residential",
			ChinaExit:   false,
		},
		{
			Name:        "LZ-JP-SoftBank-家宽",
			OriginalURL: "vless://u5@5.5.5.5:443#LZ-JP-SoftBank-家宽",
			ExitCountry: "JP",
			Online:      true,
			NodeType:    "residential",
			ChinaExit:   false,
		},
		{
			Name:        "LZ-TW-HiNet-家宽",
			OriginalURL: "vless://u6@6.6.6.6:443#LZ-TW-HiNet-家宽",
			ExitCountry: "TW",
			Online:      true,
			NodeType:    "residential",
			ChinaExit:   false,
		},
		{
			Name:        "LZ-US-Pavlov-家宽",
			OriginalURL: "vless://u7@7.7.7.7:443#LZ-US-Pavlov-家宽",
			ExitCountry: "CN",
			Online:      true,
			NodeType:    "residential",
			ChinaExit:   true, // 送中家宽
		},
	}

	chains := []string{
		"vless://u4@4.4.4.4:443?dialerProxy=JP-Tokyo-IIJ-Reality#IIJ-美宽-Frontier", // 洁净美区中继
		"ss://u5@5.5.5.5:443?dialerProxy=JP--ACCK-SB#SB-日宽-SoftBank",              // 洁净日区中继
		"vless://u6@6.6.6.6:443?dialerProxy=JP--ACCK-SB#SB-台宽-HiNet",               // 洁净其他(台湾)中继
		"vless://u4@4.4.4.4:443?dialerProxy=US-LAX-ACCK-4837-Reality#LAX-美宽-Frontier", // 前置送中
		"vless://u7@7.7.7.7:443?dialerProxy=JP-Tokyo-IIJ-Reality#IIJ-美宽-Pavlov",     // 落地送中
	}

	payload := ClassifyIntoFiveGroups(transits, resis, chains)

	// 1. 验证洁净紧凑链式中继分别落入对应区域全家桶
	assertContains(t, payload.USResiNodes, chains[0], "IIJ-美宽-Frontier must be in USResiNodes")
	assertContains(t, payload.JPResiNodes, chains[1], "SB-日宽-SoftBank must be in JPResiNodes")
	assertContains(t, payload.OtherNodes, chains[2], "SB-台宽-HiNet must be in OtherNodes")

	// 2. 验证前置送中或落地送中的紧凑链式中继被送入 ChinaLeakNodes 隔离箱
	assertContains(t, payload.ChinaLeakNodes, chains[3], "LAX-美宽-Frontier (transit leaked) must be in ChinaLeakNodes")
	assertContains(t, payload.ChinaLeakNodes, chains[4], "IIJ-美宽-Pavlov (landing leaked) must be in ChinaLeakNodes")

	// 3. 验证纯净组绝对未混入任何送中链式中继
	for _, n := range payload.USResiNodes {
		if n == chains[3] || n == chains[4] {
			t.Errorf("USResiNodes illegally contains leaked compact chain: %s", n)
		}
	}
}

func assertContains(t *testing.T, slice []string, item string, msg string) {
	t.Helper()
	for _, s := range slice {
		if s == item {
			return
		}
	}
	t.Fatalf("%s (not found in slice: %v)", msg, slice)
}
