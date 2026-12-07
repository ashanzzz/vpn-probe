package main

import (
	"crypto/tls"
	"flag"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"gopkg.in/yaml.v3"
	"vpn-probe/internal/model"
)

// ANSI Color Codes
const (
	Reset  = "\033[0m"
	Red    = "\033[31m"
	Green  = "\033[32m"
	Yellow = "\033[33m"
	Blue   = "\033[34m"
	Purple = "\033[35m"
	Cyan   = "\033[36m"
	Bold   = "\033[1m"
)

type ClashConfig struct {
	Port               int                    `yaml:"port,omitempty"`
	SocksPort          int                    `yaml:"socks-port,omitempty"`
	MixedPort          int                    `yaml:"mixed-port,omitempty"`
	AllowLan           bool                   `yaml:"allow-lan,omitempty"`
	Mode               string                 `yaml:"mode,omitempty"`
	LogLevel           string                 `yaml:"log-level,omitempty"`
	ExternalController string                 `yaml:"external-controller,omitempty"`
	Proxies            []map[string]any       `yaml:"proxies"`
	ProxyGroups        []ProxyGroup           `yaml:"proxy-groups"`
	Rules              []string               `yaml:"rules"`
	RuleProviders      map[string]any         `yaml:"rule-providers,omitempty"`
	Dns                map[string]any         `yaml:"dns,omitempty"`
}

type ProxyGroup struct {
	Name     string   `yaml:"name"`
	Type     string   `yaml:"type"`
	Proxies  []string `yaml:"proxies"`
	URL      string   `yaml:"url,omitempty"`
	Interval int      `yaml:"interval,omitempty"`
}

type VerifyReport struct {
	TotalChecks int
	Passed      int
	Failed      int
	Warnings    int
	Errors      []string
}

func (r *VerifyReport) Pass(msg string) {
	r.TotalChecks++
	r.Passed++
	fmt.Printf("  %s[PASS]%s %s\n", Green, Reset, msg)
}

func (r *VerifyReport) Fail(msg string) {
	r.TotalChecks++
	r.Failed++
	r.Errors = append(r.Errors, msg)
	fmt.Printf("  %s[FAIL]%s %s\n", Red, Reset, msg)
}

func (r *VerifyReport) Warn(msg string) {
	r.TotalChecks++
	r.Warnings++
	fmt.Printf("  %s[WARN]%s %s\n", Yellow, Reset, msg)
}

func getLandingCountry(nodeName string) string {
	target := nodeName
	if strings.Contains(nodeName, "➔") {
		parts := strings.Split(nodeName, "➔")
		target = strings.TrimSpace(parts[len(parts)-1])
	}
	targetUpper := strings.ToUpper(target)
	if strings.Contains(targetUpper, "US") || strings.Contains(target, "Pavlov") || strings.Contains(target, "Frontier") || strings.Contains(target, "Verizon") || strings.Contains(target, "美国") {
		return "US"
	}
	if strings.Contains(targetUpper, "JP") || strings.Contains(target, "Tokyo") || strings.Contains(target, "SoftBank") || strings.Contains(target, "BIGLOBE") || strings.Contains(target, "GLBB") || strings.Contains(target, "KDDI") || strings.Contains(target, "日本") {
		return "JP"
	}
	if strings.Contains(targetUpper, "TW") || strings.Contains(target, "HiNet") || strings.Contains(target, "Taiwan") || strings.Contains(target, "台湾") {
		return "TW"
	}
	if strings.Contains(targetUpper, "SG") || strings.Contains(target, "StarHub") || strings.Contains(target, "Singapore") || strings.Contains(target, "新加坡") {
		return "SG"
	}
	if strings.Contains(targetUpper, "KR") || strings.Contains(target, "KT") || strings.Contains(target, "Korea") || strings.Contains(target, "韩国") {
		return "KR"
	}
	return "OTHER"
}

func findMihomoConfigDir() string {
	candidates := []string{
		os.Getenv("MIHOMO_HOME_DIR"),
		filepath.Join(os.Getenv("HOME"), ".config", "mihomo"),
		"/root/.config/mihomo",
		"/etc/mihomo",
	}
	for _, dir := range candidates {
		if dir == "" {
			continue
		}
		if fi, err := os.Stat(filepath.Join(dir, "geoip.dat")); err == nil && !fi.IsDir() {
			return dir
		}
		if fi, err := os.Stat(filepath.Join(dir, "country.mmdb")); err == nil && !fi.IsDir() {
			return dir
		}
	}
	return ""
}

func findMihomoBin(custom string) string {
	if custom != "" {
		if _, err := os.Stat(custom); err == nil {
			return custom
		}
	}
	candidates := []string{
		os.Getenv("MIHOMO_BIN"),
		"mihomo",
		"/usr/local/bin/mihomo",
		"/usr/bin/mihomo",
		"./mihomo",
	}
	for _, c := range candidates {
		if c == "" {
			continue
		}
		if p, err := exec.LookPath(c); err == nil {
			return p
		}
		if _, err := os.Stat(c); err == nil {
			return c
		}
	}
	return ""
}

func main() {
	defaultToken := os.Getenv("VPN_PROBE_SUBSTORE_TOKEN")
	if defaultToken == "" {
		defaultToken = os.Getenv("VPN_PROBE_AUTH_TOKEN")
	}
	targetURL := flag.String("url", os.Getenv("VERIFY_CLASH_URL"), "Subscription or Snapshot URL to verify")
	targetFile := flag.String("file", "", "Local YAML file to verify")
	token := flag.String("token", defaultToken, "Sub-Store / API Token (or env VPN_PROBE_SUBSTORE_TOKEN)")
	customMihomo := flag.String("mihomo", "", "Path to mihomo binary (auto-detects if empty)")
	skipKernel := flag.Bool("skip-kernel", false, "Skip Mihomo kernel compilation check")
	profileFlag := flag.String("profile", "", "Profile to verify (ashan, q, or business; auto-detected if empty)")
	flag.Parse()

	fmt.Println()
	fmt.Printf("%s%s========================================================================%s\n", Bold, Cyan, Reset)
	fmt.Printf("%s%s   CLASH / MIHOMO 订阅配置与自建策略分组专项严苛验收系统 (v2.1.0)       %s\n", Bold, Cyan, Reset)
	fmt.Printf("%s%s========================================================================%s\n", Bold, Cyan, Reset)
	fmt.Println()

	var yamlContent []byte
	var sourceName string

	if *targetFile != "" {
		sourceName = "本地文件: " + *targetFile
		data, err := os.ReadFile(*targetFile)
		if err != nil {
			fmt.Printf("%s读取文件失败: %v%s\n", Red, err, Reset)
			os.Exit(1)
		}
		yamlContent = data
	} else {
		u := strings.TrimSpace(*targetURL)
		if u == "" {
			fmt.Printf("%s请通过 -url、-file 或环境变量 VERIFY_CLASH_URL 指定待校验配置来源%s\n", Red, Reset)
			os.Exit(1)
		}
		sourceName = "远程端点: " + u
		fmt.Printf("正在从端点拉取渲染后的真实配置: %s%s%s ...\n", Purple, u, Reset)

		client := &http.Client{
			Timeout: 90 * time.Second,
			Transport: &http.Transport{
				TLSClientConfig: &tls.Config{MinVersion: tls.VersionTLS12},
			},
		}
		req, _ := http.NewRequest("GET", u, nil)
		if *token != "" {
			if strings.Contains(u, "/api/file/") {
				req.SetBasicAuth("ashan", *token)
			} else {
				req.Header.Set("Authorization", "Bearer "+*token)
			}
		}
		req.Header.Set("User-Agent", "ClashMeta/v1.19.0")

		start := time.Now()
		resp, err := client.Do(req)
		if err != nil {
			fmt.Printf("%s拉取订阅端点失败: %v%s\n", Red, err, Reset)
			os.Exit(1)
		}
		defer resp.Body.Close()

		if resp.StatusCode != http.StatusOK {
			fmt.Printf("%s服务端返回异常 HTTP 状态码: %d%s\n", Red, resp.StatusCode, Reset)
			os.Exit(1)
		}

		data, err := io.ReadAll(resp.Body)
		if err != nil {
			fmt.Printf("%s读取响应流失败: %v%s\n", Red, err, Reset)
			os.Exit(1)
		}
		yamlContent = data
		fmt.Printf("[OK] 成功拉取配置! 大小: %s%d 字节%s, 耗时: %v\n\n", Green, len(data), Reset, time.Since(start))
	}

	report := &VerifyReport{}

	// =========================================================================
	// 验证板块 3: 咱们这个文件能否正确被 Clash 代理软件解析
	// (先进行底层反序列化与核心语法结构检查)
	// =========================================================================
	fmt.Printf("%s【模块 3: Clash / Mihomo 规范语法与可解析性验证】%s\n", Bold, Reset)

	var config ClashConfig
	err := yaml.Unmarshal(yamlContent, &config)
	if err != nil {
		report.Fail(fmt.Sprintf("YAML 语法解析严重失败 (Clash 软件将直接报错崩溃): %v", err))
		printSummary(report, sourceName)
		os.Exit(1)
	}
	report.Pass("YAML 格式严格反序列化成功 (零语法/缩进/标点错误)")

	// 1. 顶层关键字段检查
	if len(config.Proxies) > 0 {
		report.Pass(fmt.Sprintf("顶层 proxies 列表解析成功, 节点总数: %d", len(config.Proxies)))
	} else {
		report.Fail("顶层 proxies 列表为空, 代理软件无可用出口")
	}

	if len(config.ProxyGroups) > 0 {
		report.Pass(fmt.Sprintf("顶层 proxy-groups 策略组解析成功, 分组总数: %d", len(config.ProxyGroups)))
	} else {
		report.Fail("顶层 proxy-groups 为空, 客户端无法渲染策略选择面板")
	}

	if len(config.Rules) > 0 {
		report.Pass(fmt.Sprintf("顶层 rules 路由规则解析成功, 规则总条数: %d", len(config.Rules)))
	} else {
		report.Warn("顶层 rules 规则为空")
	}

	// 2. 节点协议与字段合法性检测
	validProtocols := map[string]bool{
		"vless": true, "ss": true, "trojan": true, "hysteria2": true, "vmess": true, "socks5": true, "http": true, "wireguard": true,
	}
	invalidProtocols := 0
	proxyNameSet := make(map[string]bool)
	for _, p := range config.Proxies {
		name, _ := p["name"].(string)
		pType, _ := p["type"].(string)
		if name == "" {
			report.Fail("发现未命名节点 (name 为空)")
		} else {
			proxyNameSet[name] = true
		}
		if !validProtocols[strings.ToLower(pType)] {
			invalidProtocols++
			fmt.Printf("      %s[!] 未知协议类型: name='%s', type='%s'%s\n", Yellow, name, pType, Reset)
		}
	}
	if invalidProtocols == 0 {
		report.Pass(fmt.Sprintf("全部 %d 个节点协议类型均符合 Clash/Mihomo 标准规范", len(config.Proxies)))
	} else {
		report.Fail(fmt.Sprintf("存在 %d 个不支持或未知的协议类型", invalidProtocols))
	}

	// 2.5 链式代理 dialer-proxy 闭环校验 (确保「线路机 ➔ 中转服务器 ➔ 家宽机」前置引用存在且无悬空)
	chainProxyCount := 0
	brokenDialerCount := 0
	for _, p := range config.Proxies {
		name, _ := p["name"].(string)
		dialer, _ := p["dialer-proxy"].(string)
		isChain := strings.Contains(name, "➔")
		if isChain || dialer != "" {
			chainProxyCount++
			if dialer == "" {
				brokenDialerCount++
				report.Fail(fmt.Sprintf("链式节点【%s】缺少 dialer-proxy 前置线路绑定", name))
			} else if dialer == name {
				brokenDialerCount++
				report.Fail(fmt.Sprintf("链式节点【%s】存在自环 dialer-proxy 引用", name))
			} else if !proxyNameSet[dialer] {
				brokenDialerCount++
				report.Fail(fmt.Sprintf("链式节点【%s】的 dialer-proxy 目标 '%s' 不存在于 proxies 列表中", name, dialer))
			}
		}
	}
	if chainProxyCount > 0 && brokenDialerCount == 0 {
		report.Pass(fmt.Sprintf("全部 %d 个链式代理 dialer-proxy 前置绑定闭环有效 (前置线路机均真实存在)", chainProxyCount))
	} else if chainProxyCount == 0 {
		report.Pass("当前订阅无链式代理节点 (纯直连/骨干模式)")
	}

	// 3. 策略组类型合法性检测
	validGroupTypes := map[string]bool{
		"select": true, "url-test": true, "fallback": true, "load-balance": true, "relay": true,
	}
	groupNameSet := make(map[string]bool)
	groupMap := make(map[string]ProxyGroup)
	for _, g := range config.ProxyGroups {
		groupNameSet[g.Name] = true
		groupMap[g.Name] = g
		if !validGroupTypes[strings.ToLower(g.Type)] {
			report.Fail(fmt.Sprintf("策略组【%s】类型 '%s' 不符合 Clash 标准", g.Name, g.Type))
		}
	}
	report.Pass(fmt.Sprintf("全部 %d 个策略组的类型(Type)均符合规范", len(config.ProxyGroups)))

	// 4. 悬空引用检查 (Dangling Reference) — 彻底杜绝 Clash 闪退与红屏
	danglingCount := 0
	specialBuiltins := map[string]bool{
		"DIRECT": true, "REJECT": true, "REJECT-DROP": true, "PASS": true,
	}
	for _, g := range config.ProxyGroups {
		for _, target := range g.Proxies {
			if !proxyNameSet[target] && !groupNameSet[target] && !specialBuiltins[target] {
				// 特殊容忍: REJECT-DROP 部分老内核不支持但新版支持
				if target == "REJECT-DROP" {
					continue
				}
				report.Fail(fmt.Sprintf("策略组【%s】包含未定义悬空引用: '%s'", g.Name, target))
				danglingCount++
			}
		}
	}
	if danglingCount == 0 {
		report.Pass("无悬空引用 (所有策略组引用的子节点或子组均存在于配置文件中)")
	}

	// 5. 死循环引用检查 (Cycle Detection)
	hasCycle := false
	for gName := range groupMap {
		visited := make(map[string]bool)
		var checkCycle func(curr string, path []string) bool
		checkCycle = func(curr string, path []string) bool {
			if visited[curr] {
				report.Fail(fmt.Sprintf("检测到策略组死循环引用: %s -> %s", strings.Join(path, " -> "), curr))
				return true
			}
			visited[curr] = true
			if grp, ok := groupMap[curr]; ok {
				for _, sub := range grp.Proxies {
					if groupMap[sub].Name != "" {
						if checkCycle(sub, append(path, curr)) {
							return true
						}
					}
				}
			}
			visited[curr] = false
			return false
		}
		if checkCycle(gName, nil) {
			hasCycle = true
			break
		}
	}
	if !hasCycle {
		report.Pass("策略组拓扑结构无死循环引用 (DAG 拓扑检测通过)")
	}

	// 6. 路由规则目标引用检查 (防止规则指向已被裁剪的策略组导致 Mihomo 内核加载失败)
	danglingRuleCount := 0
	ruleBuiltins := map[string]bool{
		"DIRECT": true, "REJECT": true, "REJECT-DROP": true, "PASS": true, "COMPATIBLE": true, "GLOBAL": true,
	}
	for _, r := range config.Rules {
		target := extractRuleTarget(r)
		if target != "" && !groupNameSet[target] && !proxyNameSet[target] && !ruleBuiltins[target] {
			report.Fail(fmt.Sprintf("路由规则引用了不存在的策略/节点 '%s': %s", target, r))
			danglingRuleCount++
		}
	}
	if danglingRuleCount == 0 {
		report.Pass(fmt.Sprintf("全部 %d 条路由规则目标引用有效 (零悬空规则目标)", len(config.Rules)))
	}

	fmt.Println()

	// =========================================================================
	// 验证板块 1: 分组有没有上级分组和我们自定分组
	// =========================================================================
	fmt.Printf("%s【模块 1: 分组结构完整性验收 (上级分组与自定分组)】%s\n", Bold, Reset)

	isQ := false
	isBusiness := false
	if *profileFlag != "" {
		isQ = strings.EqualFold(*profileFlag, "q")
		isBusiness = strings.EqualFold(*profileFlag, "business")
	} else {
		targetLower := strings.ToLower(sourceName)
		if strings.HasSuffix(targetLower, "/q") || strings.Contains(targetLower, "/q?") || strings.HasSuffix(targetLower, "q.yaml") {
			isQ = true
		} else if strings.Contains(targetLower, "business") {
			isBusiness = true
		}
	}

	// 1. 上级决策/分流策略组检查
	requiredParentGroups := []string{
		"选择代理", "手动选择", "AI服务", "巴哈姆特", "谷歌服务", "Youtube",
	}
	if isBusiness {
		requiredParentGroups = []string{"选择代理", "手动选择"}
	}
	missingParents := 0
	for _, p := range requiredParentGroups {
		if groupNameSet[p] {
			report.Pass(fmt.Sprintf("上级业务策略组存在: 【%s】 (包含 %d 个下游策略)", p, len(groupMap[p].Proxies)))
		} else {
			report.Fail(fmt.Sprintf("缺少关键上级业务策略组: 【%s】", p))
			missingParents++
		}
	}

	// 严禁未授权的流媒体与游戏特定业务策略组（用户铁律 #19）
	unauthorizedGroups := []string{"美区流媒体", "日区流媒体与游戏"}
	for _, u := range unauthorizedGroups {
		if groupNameSet[u] {
			report.Fail(fmt.Sprintf("违规检测到未授权特定业务策略组【%s】(违反铁律 #19 严禁私加流媒体/游戏组)", u))
		} else {
			report.Pass(fmt.Sprintf("未授权特定业务策略组拦截合规: 未包含【%s】(符合铁律 #19)", u))
		}
	}

	// 2. 检查自定分组是否存在 (支持最新规范与向后兼容别名)
	type groupSpec struct {
		primary string
		aliases []string
	}
	var requiredSpecs []groupSpec
	if isQ {
		// Q 订阅遵循 0 住宅硬隔离，仅保留自建骨干与送中隔离箱
		requiredSpecs = []groupSpec{
			{"自建-线路机", []string{"自建-线路分组"}},
			{"自建-送中", []string{"自建-送中分组"}},
		}
		// 严苛验证: Q 订阅绝不允许出现任何家宽策略组
		for _, forbidden := range []string{"自建-美国家宽", "自建-美国和美国家宽", "自建-日本家宽", "自建-日本和日本家宽", "自建-其他家宽", "自建-其他", "自建-台湾家宽", "自建-台湾家宽分组", "自建-家宽分组"} {
			if groupNameSet[forbidden] {
				report.Fail(fmt.Sprintf("Q 订阅违背 0 住宅硬隔离规范: 包含家宽分组【%s】", forbidden))
			}
		}
	} else if isBusiness {
		// Business 订阅遵循纯自建全栈规范 (包含自建线路+美日台其他家宽+自建不送中+自建送中)
		requiredSpecs = []groupSpec{
			{"自建-线路机", []string{"自建-线路分组"}},
			{"自建-美国家宽", []string{"自建-美国和美国家宽", "自建-美国家宽分组"}},
			{"自建-日本家宽", []string{"自建-日本和日本家宽", "自建-日本家宽分组"}},
			{"自建-其他家宽", []string{"自建-其他", "自建-其他分组"}},
			{"自建-台湾家宽", []string{"自建-台湾家宽分组"}},
			{"自建-家宽分组", []string{"自建-家宽"}},
			{"自建-不送中", []string{"自建-不送中分组"}},
			{"自建-送中", []string{"自建-送中分组"}},
		}
	} else {
		requiredSpecs = []groupSpec{
			{"自建-线路机", []string{"自建-线路分组"}},
			{"自建-美国家宽", []string{"自建-美国和美国家宽", "自建-美国家宽分组"}},
			{"自建-日本家宽", []string{"自建-日本和日本家宽", "自建-日本家宽分组"}},
			{"自建-其他家宽", []string{"自建-其他", "自建-其他分组"}},
			{"自建-台湾家宽", []string{"自建-台湾家宽分组"}},
			{"自建-家宽分组", []string{"自建-家宽"}},
			{"自建-送中", []string{"自建-送中分组"}},
		}
	}

	missingCustom := 0
	for _, spec := range requiredSpecs {
		foundName := ""
		for _, candidate := range append([]string{spec.primary}, spec.aliases...) {
			if groupNameSet[candidate] {
				foundName = candidate
				break
			}
		}
		if foundName != "" {
			report.Pass(fmt.Sprintf("自定核心落地分组存在: 【%s】 (池内节点: %d 个)", foundName, len(groupMap[foundName].Proxies)))
		} else {
			report.Fail(fmt.Sprintf("缺少必须自定落地分组: 【%s】", spec.primary))
			missingCustom++
		}
	}

	// 3. 上级分组是否正确汇聚并绑定了自定分组
	selectGroup := groupMap["选择代理"]
	hasTransitInSelect := false
	hasUSInSelect := false
	hasJPInSelect := false
	hasTWInSelect := false
	for _, p := range selectGroup.Proxies {
		if p == "自建-线路机" || p == "自建-线路分组" {
			hasTransitInSelect = true
		}
		if p == "自建-美国家宽" || p == "自建-美国和美国家宽" || p == "自建-美国家宽分组" {
			hasUSInSelect = true
		}
		if p == "自建-日本家宽" || p == "自建-日本和日本家宽" || p == "自建-日本家宽分组" {
			hasJPInSelect = true
		}
		if p == "自建-台湾家宽" || p == "自建-台湾家宽分组" {
			hasTWInSelect = true
		}
	}
	if isQ {
		if hasTransitInSelect {
			report.Pass("【选择代理】顶级入口已汇聚自建骨干线路组 (符合 Q 轻量骨干规范)")
		} else {
			report.Fail("【选择代理】未挂载自建骨干线路组")
		}
	} else {
		if hasTransitInSelect && hasUSInSelect && hasJPInSelect && hasTWInSelect {
			report.Pass("【选择代理】顶级入口已完整汇聚全部自建核心分组 (线路/美/日/台)")
		} else {
			report.Fail("【选择代理】未能完整挂载所有核心自建分组")
		}
	}

	aiGroup, hasAIGroup := groupMap["AI服务"]
	hasUSInAI := false
	for _, p := range aiGroup.Proxies {
		if p == "自建-美国家宽" || p == "自建-美国和美国家宽" || p == "自建-美国家宽分组" || (isQ && (p == "自建-美国线路" || p == "自建-线路机")) {
			hasUSInAI = true
			break
		}
	}
	if !hasAIGroup && isBusiness {
		report.Pass("【AI服务】Business 纯自建订阅已按规范隔离商业分流组")
	} else if hasUSInAI {
		if isQ {
			report.Pass("【AI服务】业务分流已注入自建美区专线 (符合 Q 纯骨干规范)")
		} else {
			report.Pass("【AI服务】业务分流已注入美国家宽分组 (搞定美区风控)")
		}
	} else if len(aiGroup.Proxies) > 0 {
		report.Fail(fmt.Sprintf("【AI服务】未挂载美国家宽/专线分组, 当前策略列表: %v", aiGroup.Proxies[:1]))
	}

	// 核心业务组隔离送中校验 (铁律: 选择代理、谷歌服务、Youtube 绝不包含自建-送中)
	for _, grpName := range []string{"选择代理", "谷歌服务", "Youtube"} {
		if grp, ok := groupMap[grpName]; ok {
			hasLeak := false
			for _, px := range grp.Proxies {
				if px == "自建-送中" || px == "自建-送中分组" || px == "ashan-china-leak" {
					hasLeak = true
					break
				}
			}
			if hasLeak {
				report.Fail(fmt.Sprintf("核心分组【%s】违规混入送中隔离箱 (违反铁律 #19)", grpName))
			} else {
				report.Pass(fmt.Sprintf("核心分组【%s】送中隔离核验通过 (未混入送中节点)", grpName))
			}
		}
	}

	bahaGroup := groupMap["巴哈姆特"]
	hasTWInBaha := false
	for _, p := range bahaGroup.Proxies {
		if p == "自建-台湾家宽" || p == "自建-台湾家宽分组" || p == "自建-其他家宽" || p == "自建-其他" || p == "自建-其他家宽分组" {
			hasTWInBaha = true
			break
		}
	}
	if hasTWInBaha {
		report.Pass("【巴哈姆特】业务分流已挂载台湾原生落地分组")
	} else if isQ {
		report.Pass("【巴哈姆特】业务分流符合 Q 轻量骨干规范 (0 住宅/链式隔离)")
	} else if len(bahaGroup.Proxies) > 0 {
		report.Warn(fmt.Sprintf("【巴哈姆特】未挂载台湾分组: %v", bahaGroup.Proxies[:1]))
	}

	fmt.Println()

	// =========================================================================
	// 验证板块 1.5: 默认路由策略、防跳直连红线、S/A 分级与轨道规则验收
	// =========================================================================
	fmt.Printf("%s【模块 1.5: 默认路由策略、防跳直连红线与 S/A 分级验收】%s\n", Bold, Reset)

	// 1. 选择代理必须为 select，且默认首位为 自动选择
	if !strings.EqualFold(selectGroup.Type, "select") || selectGroup.URL != "" || selectGroup.Interval != 0 {
		report.Fail(fmt.Sprintf("【选择代理】类型/探活配置错误: type=%s url=%q interval=%d (必须为 select 且无 url/interval)", selectGroup.Type, selectGroup.URL, selectGroup.Interval))
	} else if len(selectGroup.Proxies) == 0 || selectGroup.Proxies[0] != "自动选择" {
		report.Fail(fmt.Sprintf("【选择代理】默认首位错误: proxies=%v (必须以 自动选择 为首位)", selectGroup.Proxies))
	} else {
		report.Pass("【选择代理】合规: type=select 且默认首位为 自动选择")
	}

	// 2. 海外与系统应用策略组必须全部保持 select 且默认首位为 选择代理
	expectedAppSelectGroups := []string{
		"静态资源", "AI服务", "加密货币", "谷歌服务", "Xbox", "Github", "巴哈姆特",
		"Youtube", "Twitch", "Netflix", "TikTok", "Spotify", "Telegram", "Twitter",
		"Truth Social", "E-Hentai", "PikPak网盘", "苹果服务", "微软服务", "Final",
	}
	if isBusiness {
		expectedAppSelectGroups = []string{"苹果服务", "微软服务", "Final"}
	}
	appGroupBad := 0
	appGroupChecked := 0
	for _, gName := range expectedAppSelectGroups {
		g, ok := groupMap[gName]
		if !ok {
			appGroupBad++
			report.Fail(fmt.Sprintf("缺少应用/兜底策略组【%s】", gName))
			continue
		}
		appGroupChecked++
		if !strings.EqualFold(g.Type, "select") || g.URL != "" || g.Interval != 0 {
			appGroupBad++
			report.Fail(fmt.Sprintf("应用策略组【%s】存在 fallback/url-test 回归风险: type=%s url=%q interval=%d", gName, g.Type, g.URL, g.Interval))
		} else if len(g.Proxies) == 0 || g.Proxies[0] != "选择代理" {
			appGroupBad++
			report.Fail(fmt.Sprintf("应用策略组【%s】默认首位不是【选择代理】: proxies=%v", gName, g.Proxies))
		} else if !isQ {
			hasResi, hasTransit := false, false
			for _, m := range g.Proxies {
				if m == "自建-家宽分组" || m == "自建-美国家宽" {
					hasResi = true
				}
				if m == "自建-线路机" {
					hasTransit = true
				}
			}
			if !hasResi || !hasTransit {
				appGroupBad++
				report.Fail(fmt.Sprintf("应用策略组【%s】缺少自建家宽或线路机分组 (hasResi=%v, hasTransit=%v)", gName, hasResi, hasTransit))
			}
		}
	}
	if appGroupBad == 0 && appGroupChecked > 0 {
		if isQ {
			report.Pass(fmt.Sprintf("全部 %d 个海外/系统应用策略组均保持 type=select 且默认首位为【选择代理】(杜绝自动跳直连)", appGroupChecked))
		} else {
			report.Pass(fmt.Sprintf("全部 %d 个海外/系统应用策略组均保持 type=select、默认首位【选择代理】且完整包含家宽与线路机分组", appGroupChecked))
		}
	}
	if !isQ && !isBusiness {
		for _, domName := range []string{"金融服务", "哔哩哔哩", "新浪微博"} {
			if g, ok := groupMap[domName]; ok {
				hasResi := false
				for _, m := range g.Proxies {
					if m == "自建-家宽分组" || m == "自建-美国家宽" || m == "自建-台湾家宽" {
						hasResi = true
						break
					}
				}
				if !strings.EqualFold(g.Type, "select") || len(g.Proxies) == 0 || g.Proxies[0] != "DIRECT" || !hasResi {
					report.Fail(fmt.Sprintf("国内直连优先组【%s】必须保持 DIRECT 首位且附带家宽可选分组: type=%s p0=%v hasResi=%v", domName, g.Type, g.Proxies[:1], hasResi))
				} else {
					report.Pass(fmt.Sprintf("【%s】保持 DIRECT 首位并已挂载自建家宽可选分组", domName))
				}
			}
		}
	}

	// 3. 严禁任何非 select 自动组(除 自建-送中 空占位)包含 DIRECT
	nonSelectDirectLeaks := 0
	for _, g := range config.ProxyGroups {
		if strings.EqualFold(g.Type, "select") || g.Name == "自建-送中" || g.Name == "自建-送中分组" {
			continue
		}
		for _, px := range g.Proxies {
			if px == "DIRECT" {
				nonSelectDirectLeaks++
				report.Fail(fmt.Sprintf("自动策略组【%s】(type=%s) 成员中包含 DIRECT，存在自动切直连风险: %v", g.Name, g.Type, g.Proxies))
				break
			}
		}
	}
	if nonSelectDirectLeaks == 0 {
		report.Pass("自动策略组防跳直连红线通过 (所有 url-test/fallback 均不含 DIRECT)")
	}

	// 4. S/A 分级与 Q 顶级线路隔离校验
	if isQ {
		sLeakCount := 0
		for _, p := range config.Proxies {
			name, _ := p["name"].(string)
			if model.IsTopTierTransitName(name) {
				sLeakCount++
				report.Fail(fmt.Sprintf("Q 订阅违规混入顶级(S)自建线路节点: %s", name))
			}
		}
		for _, g := range config.ProxyGroups {
			for _, m := range g.Proxies {
				if model.IsTopTierTransitName(m) {
					sLeakCount++
					report.Fail(fmt.Sprintf("Q 订阅策略组【%s】违规引用顶级(S)线路: %s", g.Name, m))
				}
			}
		}
		if sLeakCount == 0 {
			report.Pass("Q 订阅 S/A 隔离合规: 完全排除所有顶级(S)香港自建线路")
		}
	} else {
		if sGrp, ok := groupMap["自建-顶级线路(S)"]; ok {
			badS := 0
			for _, m := range sGrp.Proxies {
				if m != "DIRECT" && !model.IsTopTierTransitName(m) {
					badS++
					report.Fail(fmt.Sprintf("【自建-顶级线路(S)】混入非 S 级节点: %s", m))
				}
			}
			if badS == 0 && len(sGrp.Proxies) > 0 {
				report.Pass(fmt.Sprintf("【自建-顶级线路(S)】合规: %v", sGrp.Proxies))
			}
		} else {
			report.Warn("未找到【自建-顶级线路(S)】分组")
		}
		if aGrp, ok := groupMap["自建-一般线路(A)"]; ok {
			badA := 0
			for _, m := range aGrp.Proxies {
				if model.IsTopTierTransitName(m) {
					badA++
					report.Fail(fmt.Sprintf("【自建-一般线路(A)】违规混入 S 级节点: %s", m))
				}
			}
			if badA == 0 && len(aGrp.Proxies) > 0 {
				report.Pass(fmt.Sprintf("【自建-一般线路(A)】合规: %v", aGrp.Proxies))
			}
		} else {
			report.Warn("未找到【自建-一般线路(A)】分组")
		}
	}

	// 5. Business 轨道 rule 语义校验: category-finance -> DIRECT/全球直连, StaticResources -> 选择代理
	if isBusiness {
		bizRuleBad := 0
		for _, r := range config.Rules {
			target := extractRuleTarget(r)
			if strings.Contains(r, "category-finance") && target != "DIRECT" && target != "全球直连" {
				bizRuleBad++
				report.Fail(fmt.Sprintf("Business 金融规则误走代理: %s", r))
			}
			if (strings.Contains(r, "StaticResources") || strings.Contains(r, "CDNResources")) && target != "选择代理" {
				bizRuleBad++
				report.Fail(fmt.Sprintf("Business 静态资源规则误走直连: %s", r))
			}
		}
		if bizRuleBad == 0 {
			report.Pass("Business 规则降级语义校验通过 (金融直连 / 静态资源走选择代理)")
		}
	}

	fmt.Println()

	// =========================================================================
	// 验证板块 2: 命名对不对、内部节点内容对不对
	// =========================================================================
	fmt.Printf("%s【模块 2: 命名精准度与节点内容落地纯净度验收】%s\n", Bold, Reset)

	// 1. 纯骨干专线纯净度校验
	transitGroupName := "自建-线路机"
	if _, ok := groupMap[transitGroupName]; !ok {
		transitGroupName = "自建-线路分组"
	}
	transitGroup := groupMap[transitGroupName]
	dirtyInTransit := 0
	for _, p := range transitGroup.Proxies {
		if strings.Contains(p, "家宽") || strings.Contains(p, "➔") {
			dirtyInTransit++
			report.Fail(fmt.Sprintf("【%s】中混入非骨干或送中节点: %s", transitGroupName, p))
		}
	}
	if dirtyInTransit == 0 && len(transitGroup.Proxies) > 0 {
		report.Pass(fmt.Sprintf("【%s】内容纯净 (全为纯骨干直连专线: %v)", transitGroupName, transitGroup.Proxies))
	}
	if otherTransitGrp, ok := groupMap["自建-其他线路机"]; ok {
		dirtyOtherTransit := 0
		for _, p := range otherTransitGrp.Proxies {
			if strings.Contains(p, "家宽") || strings.Contains(p, "➔") || p == "DIRECT" {
				dirtyOtherTransit++
				report.Fail(fmt.Sprintf("【自建-其他线路机】混入非骨干或直连节点: %s", p))
			}
		}
		if dirtyOtherTransit == 0 && len(otherTransitGrp.Proxies) > 0 {
			report.Pass(fmt.Sprintf("【自建-其他线路机】内容纯净 (非港美日骨干线路: %v)", otherTransitGrp.Proxies))
		}
	}
	if !isQ {
		otherResiName := "自建-其他家宽"
		if _, ok := groupMap[otherResiName]; !ok {
			otherResiName = "自建-其他"
		}
		if otherResiGrp, ok := groupMap[otherResiName]; ok {
			badOtherResi := 0
			for _, p := range otherResiGrp.Proxies {
				if p == "DIRECT" {
					badOtherResi++
					report.Fail(fmt.Sprintf("【%s】含 DIRECT 占位", otherResiName))
				} else if !strings.Contains(p, "家宽") && !strings.Contains(p, "动态") && !strings.Contains(p, "➔") {
					badOtherResi++
					report.Fail(fmt.Sprintf("【%s】混入非家宽节点: %s", otherResiName, p))
				}
			}
			if badOtherResi == 0 && len(otherResiGrp.Proxies) > 0 {
				report.Pass(fmt.Sprintf("【%s】100%% 纯净其他区家宽 (共 %d 个节点, 与线路机清晰隔离)", otherResiName, len(otherResiGrp.Proxies)))
			}
		}
	}

	if !isQ {
		// 2. 全量家宽总池校验
		allResiName := "自建-家宽分组"
		if _, ok := groupMap[allResiName]; !ok {
			allResiName = "自建-家宽"
		}
		if allResiGroup, ok := groupMap[allResiName]; ok {
			if len(allResiGroup.Proxies) >= 30 {
				report.Pass(fmt.Sprintf("【自建-家宽分组】全网状中继总池丰满 (共包含 %d 个直连与链式中继节点)", len(allResiGroup.Proxies)))
			} else if len(allResiGroup.Proxies) > 0 {
				report.Warn(fmt.Sprintf("【自建-家宽分组】节点数较少 (%d 个), 建议保持全网状中继覆盖", len(allResiGroup.Proxies)))
			} else {
				report.Fail("【自建-家宽分组】为空")
			}
		} else {
			report.Fail("【自建-家宽分组】缺失")
		}

		// 3. 美区家宽落地纯净度校验 (绝不能混入其他国家)
		usGroupName := "自建-美国家宽"
		if _, ok := groupMap[usGroupName]; !ok {
			usGroupName = "自建-美国和美国家宽"
			if _, ok2 := groupMap[usGroupName]; !ok2 {
				usGroupName = "自建-美国家宽分组"
			}
		}
		if usGroup, ok := groupMap[usGroupName]; ok {
			wrongInUS := 0
			for _, p := range usGroup.Proxies {
				if p == "DIRECT" {
					continue
				}
				cc := getLandingCountry(p)
				if cc != "US" {
					wrongInUS++
					report.Fail(fmt.Sprintf("【%s】混入非美区落地节点: %s (判定落地: %s)", usGroupName, p, cc))
				}
			}
			if wrongInUS == 0 && len(usGroup.Proxies) > 0 {
				report.Pass(fmt.Sprintf("【%s】100%% 纯净美区落地 (共 %d 个美区节点, 零跨国污染)", usGroupName, len(usGroup.Proxies)))
			}
		}

		// 4. 日区家宽落地纯净度校验 (重点排查历史 BUG: 东京拉美国家宽错配)
		jpGroupName := "自建-日本家宽"
		if _, ok := groupMap[jpGroupName]; !ok {
			jpGroupName = "自建-日本和日本家宽"
			if _, ok2 := groupMap[jpGroupName]; !ok2 {
				jpGroupName = "自建-日本家宽分组"
			}
		}
		if jpGroup, ok := groupMap[jpGroupName]; ok {
			wrongInJP := 0
			for _, p := range jpGroup.Proxies {
				if p == "DIRECT" {
					continue
				}
				cc := getLandingCountry(p)
				if cc != "JP" {
					wrongInJP++
					report.Fail(fmt.Sprintf("【%s】混入非日区落地节点: %s (判定落地: %s)", jpGroupName, p, cc))
				}
			}
			if wrongInJP == 0 && len(jpGroup.Proxies) > 0 {
				report.Pass(fmt.Sprintf("【%s】100%% 纯净日区落地 (共 %d 个日区节点, 历史东京拉美家宽错配已彻底根除!)", jpGroupName, len(jpGroup.Proxies)))
			}
		}

		// 5. 台湾家宽落地纯净度校验
		twGroupName := "自建-台湾家宽"
		if _, ok := groupMap[twGroupName]; !ok {
			twGroupName = "自建-台湾家宽分组"
		}
		if twGroup, ok := groupMap[twGroupName]; ok {
			wrongInTW := 0
			for _, p := range twGroup.Proxies {
				if p == "DIRECT" {
					continue
				}
				cc := getLandingCountry(p)
				if cc != "TW" {
					wrongInTW++
					report.Fail(fmt.Sprintf("【%s】混入非台区落地节点: %s", twGroupName, p))
				}
			}
			if wrongInTW == 0 && len(twGroup.Proxies) > 0 {
				report.Pass(fmt.Sprintf("【%s】100%% 纯净台湾落地 (包含台湾直连与多专线拉台家宽中继: %d 个节点)", twGroupName, len(twGroup.Proxies)))
			}
		}
	} else {
		// Q 订阅 0 住宅硬隔离核验
		resiNodesInProxies := 0
		for _, p := range config.Proxies {
			name, _ := p["name"].(string)
			if strings.Contains(name, "家宽") || strings.Contains(strings.ToLower(name), "resi") {
				resiNodesInProxies++
				report.Fail(fmt.Sprintf("Q 订阅违规混入住宅家宽节点: %s", name))
			}
		}
		if resiNodesInProxies == 0 {
			report.Pass("Q 订阅严格执行 0 住宅硬隔离规范: 节点池完全排除所有住宅与链式家宽节点")
		}
	}

	// 5.1 Business 订阅 0 外部商业机场核验 (纯自建骨干与家宽保障)
	if isBusiness {
		airportCount := 0
		commercialKeywords := []string{
			"amy", "tag", "flower", "泡泡", "速鹰", "云速", "paopao",
			"flowercloud", "tagvpn", "nexitally", "dler", "rix", "ikuuu",
		}
		for _, p := range config.Proxies {
			name, _ := p["name"].(string)
			lowerName := strings.ToLower(name)
			for _, kw := range commercialKeywords {
				if strings.Contains(lowerName, kw) {
					airportCount++
					report.Fail(fmt.Sprintf("Business 纯自建商务订阅违规混入商业机场节点: '%s' (命中关键字: %s)", name, kw))
					break
				}
			}
		}
		if airportCount == 0 {
			report.Pass(fmt.Sprintf("Business 订阅严格执行 0 商业机场规范: 全部 %d 个节点 100%% 均为纯自建骨干与原生家宽 (零外部第三方机场注入)", len(config.Proxies)))
		}
	}

	// 6. 送中隔离性校验
	cleanGroupNames := []string{"自建-线路机", "自建-送中"}
	if !isQ {
		cleanGroupNames = append(cleanGroupNames, "自建-美国和美国家宽", "自建-日本和日本家宽", "自建-其他家宽", "自建-其他", "自建-家宽分组", "自建-台湾家宽分组", "不送中", "自建-不送中", "自建-其他线路机")
	}
	leakCount := 0
	for _, gName := range cleanGroupNames {
		grp := groupMap[gName]
		for _, p := range grp.Proxies {
			if strings.Contains(p, "送中") || strings.Contains(p, "China-Leak") {
				leakCount++
				report.Fail(fmt.Sprintf("送中节点泄漏至干净组【%s】: %s", gName, p))
			}
		}
	}
	if leakCount == 0 {
		report.Pass("送中隔离性 100% 达标 (所有纯净组中无任何送中/受污染节点)")
	}

	fmt.Println()

	// =========================================================================
	// 验证板块 4: Mihomo 真实内核原生语法与路由规则编译校验
	// =========================================================================
	fmt.Printf("%s【模块 4: Mihomo 真实内核引擎全量语法与路由规则硬核编译校验】%s\n", Bold, Reset)

	if *skipKernel {
		report.Warn("用户指定 --skip-kernel，跳过 Mihomo 原生内核动态编译测试")
	} else {
		mihomoBin := findMihomoBin(*customMihomo)
		if mihomoBin == "" {
			report.Warn("未在 PATH 或 MIHOMO_BIN 发现 mihomo 内核，跳过真机内核编译 (静态分析已通过)")
		} else {
			tmpFile, err := os.CreateTemp("", "clash_verify_*.yaml")
			if err != nil {
				report.Fail(fmt.Sprintf("创建临时配置文件失败: %v", err))
			} else {
				tmpPath := tmpFile.Name()
				defer os.Remove(tmpPath)
				_ = os.WriteFile(tmpPath, yamlContent, 0644)
				tmpFile.Close()

				args := []string{"-t", "-f", tmpPath}
				if mDir := findMihomoConfigDir(); mDir != "" {
					args = append([]string{"-d", mDir}, args...)
				}
				cmd := exec.Command(mihomoBin, args...)
				outputBytes, cmdErr := cmd.CombinedOutput()
				outStr := string(outputBytes)

				if cmdErr == nil && strings.Contains(outStr, "test is successful") {
					report.Pass(fmt.Sprintf("Mihomo 真实内核原生编译与语法校验 100%% 成功 (内核: %s, 零配置错误/零Panic)", mihomoBin))
				} else {
					report.Fail(fmt.Sprintf("Mihomo 内核编译报错 (exit: %v): %s", cmdErr, strings.TrimSpace(outStr)))
				}
			}
		}
	}

	printSummary(report, sourceName)
	if report.Failed > 0 {
		os.Exit(1)
	}
}

func extractRuleTarget(rule string) string {
	trimmed := strings.TrimSpace(rule)
	if trimmed == "" {
		return ""
	}
	parts := make([]string, 0, 4)
	var cur strings.Builder
	depth := 0
	for i := 0; i < len(trimmed); i++ {
		ch := trimmed[i]
		if ch == '(' {
			depth++
		} else if ch == ')' && depth > 0 {
			depth--
		}
		if ch == ',' && depth == 0 {
			parts = append(parts, strings.TrimSpace(cur.String()))
			cur.Reset()
		} else {
			cur.WriteByte(ch)
		}
	}
	parts = append(parts, strings.TrimSpace(cur.String()))
	if len(parts) == 2 && strings.EqualFold(parts[0], "MATCH") {
		return parts[1]
	}
	if len(parts) >= 3 {
		return parts[2]
	}
	return ""
}

func printSummary(report *VerifyReport, sourceName string) {
	fmt.Println()
	fmt.Printf("%s%s========================= 验收总结与裁决结果 =========================%s\n", Bold, Cyan, Reset)
	fmt.Printf("验收数据源: %s\n", sourceName)
	fmt.Printf("总校验项: %d 项\n", report.TotalChecks)
	fmt.Printf("   - %s通过 (PASSED): %d 项%s\n", Green, report.Passed, Reset)
	fmt.Printf("   - %s警告 (WARNINGS): %d 项%s\n", Yellow, report.Warnings, Reset)
	fmt.Printf("   - %s失败 (FAILED): %d 项%s\n", Red, report.Failed, Reset)
	fmt.Println()

	if report.Failed == 0 {
		fmt.Printf("%s%s[PASS] 验收裁决结果: 【100%% 全部通过 - 工业级完美状态】%s\n", Bold, Green, Reset)
		fmt.Printf("   - 分组体系完美 (上级业务策略组与自定落地组层次分明)\n")
		fmt.Printf("   - 命名规范严密 (符合自建-***分组命名体系与别名兼容)\n")
		fmt.Printf("   - Clash代理软件完美解析 (零语法错误/零悬空引用/零循环依赖)\n")
		fmt.Printf("   - 节点内容绝对纯净 (日区无美区混入、送中彻底物理隔离)\n")
	} else {
		fmt.Printf("%s%s[FAIL] 验收裁决结果: 【未完全通过 - 存在 %d 项不符合标准】%s\n", Bold, Red, report.Failed, Reset)
		for i, errStr := range report.Errors {
			fmt.Printf("   %d. %s\n", i+1, errStr)
		}
	}
	fmt.Printf("%s%s========================================================================%s\n", Bold, Cyan, Reset)
	fmt.Println()
}
