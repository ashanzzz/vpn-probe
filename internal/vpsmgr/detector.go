package vpsmgr

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"net"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"

	"golang.org/x/crypto/curve25519"
	"golang.org/x/crypto/ssh"
	"vpn-probe/internal/logger"
)

// SSHRunnerFunc 自定义 SSH 命令执行器 (支持单测 Mock 与沙箱隔离)
type SSHRunnerFunc func(inst *VPSInstance, cmd string) (string, error)

type Detector struct {
	ghChecker *GitHubChecker
	sshRunner SSHRunnerFunc
	hubExec   HubExecutor
	hubClient *HubClient
	mu        sync.RWMutex
}

func NewDetector(gh *GitHubChecker) *Detector {
	return &Detector{
		ghChecker: gh,
	}
}

// SetSSHRunner 注入自定义 SSH 执行器 (单测/Mock 专用)
func (d *Detector) SetSSHRunner(runner SSHRunnerFunc) {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.sshRunner = runner
}

func (d *Detector) getSSHRunner() SSHRunnerFunc {
	d.mu.RLock()
	defer d.mu.RUnlock()
	return d.sshRunner
}

// RunSSH 执行远程命令并返回标准输出。
// 懒猫云 NAT 实例（无公网 22 映射）自动改走 :3338 WebSocket PTY 通道。
func (d *Detector) RunSSH(inst *VPSInstance, cmd string) (string, error) {
	if NeedsHub(inst) {
		return d.RunViaHub(inst, cmd)
	}
	if runner := d.getSSHRunner(); runner != nil {
		return runner(inst, cmd)
	}
	return d.runSSHDirect(inst, cmd)
}

func buildSSHClientConfig(inst *VPSInstance) (*ssh.ClientConfig, string, error) {
	if inst == nil || strings.TrimSpace(inst.IP) == "" {
		return nil, "", fmt.Errorf("ssh target instance or ip is empty")
	}
	user := strings.TrimSpace(inst.SSHUser)
	if user == "" {
		user = "root"
	}
	port := inst.SSHPort
	if port <= 0 {
		port = 22
	}

	var auths []ssh.AuthMethod
	if rawKey := strings.TrimSpace(inst.SSHKey); rawKey != "" {
		var pemBytes []byte
		if strings.Contains(rawKey, "-----BEGIN") {
			pemBytes = []byte(rawKey)
		} else {
			keyPath := rawKey
			if strings.HasPrefix(keyPath, "~/") {
				if home, err := os.UserHomeDir(); err == nil && home != "" {
					keyPath = filepath.Join(home, keyPath[2:])
				}
			}
			b, err := os.ReadFile(keyPath)
			if err != nil {
				return nil, "", fmt.Errorf("read ssh_key %s: %w", rawKey, err)
			}
			pemBytes = b
		}
		signer, err := ssh.ParsePrivateKey(pemBytes)
		if err != nil && inst.SSHPassword != "" {
			signer, err = ssh.ParsePrivateKeyWithPassphrase(pemBytes, []byte(inst.SSHPassword))
		}
		if err != nil {
			return nil, "", fmt.Errorf("parse ssh_key: %w", err)
		}
		auths = append(auths, ssh.PublicKeys(signer))
	}

	if inst.SSHPassword != "" {
		pw := inst.SSHPassword
		auths = append(auths, ssh.Password(pw))
		auths = append(auths, ssh.KeyboardInteractive(func(u, instruction string, questions []string, echos []bool) ([]string, error) {
			answers := make([]string, len(questions))
			for i := range answers {
				answers[i] = pw
			}
			return answers, nil
		}))
	}

	if len(auths) == 0 {
		return nil, "", fmt.Errorf("no SSH authentication configured for %s (missing ssh_key and ssh_password)", net.JoinHostPort(inst.IP, strconv.Itoa(port)))
	}

	addr := net.JoinHostPort(inst.IP, strconv.Itoa(port))
	hostKeyCB, err := buildVPSHostKeyCallback(addr, inst.SSHHostFingerprint)
	if err != nil {
		return nil, "", err
	}

	return &ssh.ClientConfig{
		User:            user,
		Auth:            auths,
		HostKeyCallback: hostKeyCB,
		Timeout:         7 * time.Second,
	}, addr, nil
}

var sshKnownHostsMu sync.Mutex

func sshKnownHostsPath() string {
	if p := strings.TrimSpace(os.Getenv("VPN_PROBE_SSH_KNOWN_HOSTS")); p != "" {
		return p
	}
	return filepath.Join("data", "ssh_known_hosts.json")
}

// buildVPSHostKeyCallback 校验 VPS SSH 主机公钥指纹：
// 1. 显式配置了 SSHHostFingerprint 时强制精确匹配；
// 2. 否则默认使用本地 TOFU (Trust On First Use) 钉扎至 ssh_known_hosts.json，防首次后中间人劫持；
// 3. 当 VPN_PROBE_SSH_STRICT_HOSTKEY=true 且未命中已知主机时拒绝连接；
// 4. 仅当显式设置 VPN_PROBE_SSH_INSECURE_HOSTKEY=true 时才放行跳过校验。
func buildVPSHostKeyCallback(addr, expectedFingerprint string) (ssh.HostKeyCallback, error) {
	if os.Getenv("VPN_PROBE_SSH_INSECURE_HOSTKEY") == "true" {
		return ssh.InsecureIgnoreHostKey(), nil
	}
	expected := strings.TrimSpace(expectedFingerprint)
	if expected != "" {
		return func(hostname string, remote net.Addr, key ssh.PublicKey) error {
			actual := ssh.FingerprintSHA256(key)
			if actual != expected {
				return fmt.Errorf("ssh host key mismatch for %s: expected %s, got %s", addr, expected, actual)
			}
			return nil
		}, nil
	}

	strict := os.Getenv("VPN_PROBE_SSH_STRICT_HOSTKEY") == "true"
	return func(hostname string, remote net.Addr, key ssh.PublicKey) error {
		actual := ssh.FingerprintSHA256(key)
		hostKey := strings.TrimSpace(addr)
		if hostKey == "" {
			hostKey = hostname
		}

		sshKnownHostsMu.Lock()
		defer sshKnownHostsMu.Unlock()

		khPath := sshKnownHostsPath()
		known := make(map[string]string)
		if raw, err := os.ReadFile(khPath); err == nil {
			_ = json.Unmarshal(raw, &known)
		}

		if pinned, exists := known[hostKey]; exists && strings.TrimSpace(pinned) != "" {
			if pinned != actual {
				return fmt.Errorf("ssh host key changed for %s: pinned %s, got %s", hostKey, pinned, actual)
			}
			return nil
		}

		if strict {
			return fmt.Errorf("ssh host key for %s is not pinned (fingerprint=%s) and VPN_PROBE_SSH_STRICT_HOSTKEY=true", hostKey, actual)
		}

		known[hostKey] = actual
		_ = os.MkdirAll(filepath.Dir(khPath), 0755)
		if data, err := json.MarshalIndent(known, "", "  "); err == nil {
			_ = os.WriteFile(khPath, data, 0600)
		}
		logger.Infof("[SSH-TOFU] Pinned SSH host key for %s: %s", hostKey, actual)
		return nil
	}, nil
}

func (d *Detector) runSSHDirect(inst *VPSInstance, cmd string) (string, error) {
	config, addr, err := buildSSHClientConfig(inst)
	if err != nil {
		return "", err
	}

	client, err := ssh.Dial("tcp", addr, config)
	if err != nil {
		return "", fmt.Errorf("ssh dial to %s: %w", addr, err)
	}
	defer client.Close()

	session, err := client.NewSession()
	if err != nil {
		return "", fmt.Errorf("ssh new session: %w", err)
	}
	defer session.Close()

	var stdout, stderr bytes.Buffer
	session.Stdout = &stdout
	session.Stderr = &stderr

	if err := session.Run(cmd); err != nil {
		return stdout.String(), fmt.Errorf("ssh run cmd '%s': %w, stderr: %s", cmd, err, stderr.String())
	}

	return stdout.String(), nil
}

// InspectVPS 探查单个 VPS 节点的软件形态、版本与生命周期
func (d *Detector) InspectVPS(ctx context.Context, inst *VPSInstance) *SoftwareInfo {
	execMode := inst.ExecMode
	if execMode == "" {
		if NeedsHub(inst) {
			execMode = "hub"
		} else {
			execMode = "ssh"
		}
	}
	info := &SoftwareInfo{
		InstanceID:    inst.ID,
		InstanceName:  inst.Name,
		IP:            inst.IP,
		ProviderID:    inst.ProviderID,
		Category:      inst.Category,
		Package:       inst.Package,
		Plan:          inst.Plan,
		Node:          inst.Node,
		ExecMode:      execMode,
		IsNAT:         inst.IsNAT,
		PortLimit:     inst.PortLimit,
		PortCount:     inst.PortCount,
		SoftwareType:  "none",
		DeployMode:    "none",
		Status:        "stopped",
		LastCheckedAt: time.Now().Format("2006-01-02 15:04:05"),
	}

	if IsLazyCatResidential(inst) {
		info.Status = "forbidden"
		info.ErrorMessage = errLazyCatResidentialForbidden
		return info
	}

	// 1. 测试 SSH 连通性并获取容器列表（Alpine 常无 ss，回退 netstat）
	out, err := d.RunSSH(inst, "docker ps --format '{{.Names}}|{{.Image}}|{{.Status}}' 2>/dev/null; which sing-box xray 2>/dev/null; ss -tulpn 2>/dev/null || netstat -tlnp 2>/dev/null")
	if err != nil && len(out) == 0 {
		info.Status = "unreachable"
		info.ErrorMessage = formatVPSHubError(inst, err)
		return info
	}

	// 2. 解析 Docker 容器（支持同主机多组件共存：sing-box / 3x-ui / xray / sub-store）
	var specs []*proxyProbeSpec
	seenType := make(map[string]bool)

	lines := strings.Split(out, "\n")
	for _, line := range lines {
		line = strings.TrimSpace(line)
		if !strings.Contains(line, "|") {
			continue // 仅解析带管道符的 docker ps 输出行，避免被下方的 ss/netstat 进程行干扰
		}
		parts := strings.Split(line, "|")
		cName := parts[0]
		cImage := ""
		if len(parts) > 1 {
			cImage = parts[1]
		}

		if strings.Contains(cImage, "sing-box") || strings.HasPrefix(cName, "sb-") || cName == "sing-box" {
			seenType["sing-box"] = true
			specs = append(specs, &proxyProbeSpec{
				appType:       "sing-box",
				deployMode:    "docker",
				containerName: cName,
				configPath:    fmt.Sprintf("/opt/%s/config.json", cName),
				repoName:      "SagerNet/sing-box",
				verCmd:        fmt.Sprintf("docker exec %s sing-box version 2>/dev/null", cName),
			})
		} else if strings.Contains(cImage, "3x-ui") || cName == "3x-ui" {
			seenType["3x-ui"] = true
			// 多路径探测 3x-ui 版本（优先级：VERSION 文件 → x-ui -v → xray version → docker 镜像 tag）
			xui3VerCmd := fmt.Sprintf(
				"(docker exec %s cat /app/VERSION 2>/dev/null || docker exec %s /app/x-ui -v 2>/dev/null || docker exec %s /app/bin/xray-linux-amd64 version 2>/dev/null | head -1 || docker inspect --format '{{index .Config.Image}}' %s 2>/dev/null | grep -oP '(?<=:)[^:]+$' || echo unknown)",
				cName, cName, cName, cName,
			)
			specs = append(specs, &proxyProbeSpec{
				appType:       "3x-ui",
				deployMode:    "docker",
				containerName: cName,
				configPath:    "/etc/x-ui/x-ui.db",
				repoName:      "MHSanaei/3x-ui",
				verCmd:        xui3VerCmd,
			})
		} else if strings.Contains(cImage, "xray") || cName == "v2ray-agent-docker" {
			seenType["xray"] = true
			specs = append(specs, &proxyProbeSpec{
				appType:       "xray",
				deployMode:    "docker",
				containerName: cName,
				configPath:    "/etc/v2ray-agent/docker/config.json",
				repoName:      "XTLS/Xray-core",
				verCmd:        fmt.Sprintf("docker exec %s xray version 2>/dev/null", cName),
			})
		} else if strings.Contains(cImage, "sub-store") || cName == "sub-store" {
			seenType["sub-store"] = true
			specs = append(specs, &proxyProbeSpec{
				appType:       "sub-store",
				deployMode:    "docker",
				containerName: cName,
				configPath:    "/opt/1panel/apps/sub-store/sub-store.json",
				repoName:      "sub-store-org/Sub-Store",
				verCmd:        fmt.Sprintf("docker exec %s node -e \"try{console.log(require('/opt/app/package.json').version)}catch(e){try{console.log(require('/app/package.json').version)}catch(e2){}}\" 2>/dev/null || true", cName),
			})
		}
	}

	// 检查 native 二进制（仅当同类型无 Docker 容器时补充，兼容混合主机）
	if !seenType["sing-box"] && strings.Contains(out, "/sing-box") {
		specs = append(specs, &proxyProbeSpec{
			appType:    "sing-box",
			deployMode: "native",
			configPath: "/etc/sing-box/config.json",
			repoName:   "SagerNet/sing-box",
			verCmd:     "sing-box version 2>/dev/null",
		})
	}
	if !seenType["xray"] && strings.Contains(out, "/xray") {
		specs = append(specs, &proxyProbeSpec{
			appType:    "xray",
			deployMode: "native",
			configPath: "/etc/xray/config.json",
			repoName:   "XTLS/Xray-core",
			verCmd:     "xray version 2>/dev/null",
		})
	}

	if len(specs) == 0 {
		info.SoftwareType = "none"
		info.DeployMode = "none"
		info.Status = "not_installed"
		return info
	}

	// 3. 选择主展示软件: sing-box > 3x-ui > xray > sub-store（同类多容器优先选择 sb-* 业务容器而非 ss1 临时转发容器）
	priority := map[string]int{"sing-box": 1, "3x-ui": 2, "xray": 3, "sub-store": 4}
	primarySpec := specs[0]
	for _, sp := range specs[1:] {
		if priority[sp.appType] < priority[primarySpec.appType] ||
			(priority[sp.appType] == priority[primarySpec.appType] &&
				strings.HasPrefix(sp.containerName, "sb-") && !strings.HasPrefix(primarySpec.containerName, "sb-")) {
			primarySpec = sp
		}
	}

	info.SoftwareType = primarySpec.appType
	info.DeployMode = primarySpec.deployMode
	info.ContainerName = primarySpec.containerName
	info.ConfigPath = primarySpec.configPath
	if primarySpec.deployMode == "docker" {
		info.Status = "running"
	} else {
		info.Status = "installed_stopped"
	}

	// 4. 读取主软件运行版本（保持单命令兼容性，不破坏旧测试 mock）
	if primarySpec.verCmd != "" {
		if verOut, err := d.RunSSH(inst, primarySpec.verCmd); err == nil {
			info.CurrentVersion = extractVersion(verOut)
		}
	}

	// 5. 提取监听端口
	info.ActivePorts = extractPorts(out)

	// 5.1 native 部署必须校验真实存活（服务状态 + 端口监听），不能仅凭 which 结果判定 running
	if info.DeployMode == "native" && info.SoftwareType != "none" {
		svcCmd := fmt.Sprintf("(rc-service %s status 2>&1 | head -n1 || true; systemctl is-active %s 2>/dev/null || true)", info.SoftwareType, info.SoftwareType)
		if svcOut, _ := d.RunSSH(inst, svcCmd); serviceRunningFromStatus(svcOut) {
			info.Status = "running"
		}
		if rt, err := d.DetectRuntime(inst); err == nil {
			info.InitSystem = rt.Init
		}
	}

	// 6. 对比 GitHub 最新版本（限制 8s 子超时：3s 对 api.github.com 的 DNS + TLS 握手偏紧，
	// 冷启动或并发拉多个仓库时会稳定超时，导致版本对比永远拿不到数据）
	fetchLatest := func(repo string) *ReleaseInfo {
		if repo == "" || d.ghChecker == nil {
			return nil
		}
		ghCtx, ghCancel := context.WithTimeout(ctx, 8*time.Second)
		rel, err := d.ghChecker.GetLatestRelease(ghCtx, repo)
		ghCancel()
		if err != nil {
			logger.Warnf("[VPSMGR-DETECTOR] Failed to fetch latest release for %s: %v", repo, err)
			return nil
		}
		return rel
	}

	if rel := fetchLatest(primarySpec.repoName); rel != nil {
		info.LatestVersion = rel.Version
		info.ReleaseDate = rel.PublishedAt
		if info.CurrentVersion != "" && info.LatestVersion != "" {
			info.HasUpdate = (normalizeVer(info.CurrentVersion) != normalizeVer(info.LatestVersion))
		}
	}

	// 7. 组装全部共存组件清单（若存在多个组件，一次性合并脚本抓取其余组件版本）
	var extraCmds []string
	extraIdxMap := make(map[int]*ManagedAppInfo)
	info.ManagedApps = make([]*ManagedAppInfo, 0, len(specs))
	for idx, sp := range specs {
		app := &ManagedAppInfo{
			AppType:       sp.appType,
			DeployMode:    sp.deployMode,
			ContainerName: sp.containerName,
			ConfigPath:    sp.configPath,
			Status:        "running",
		}
		if sp.deployMode == "native" {
			app.Status = "installed_stopped"
			if sp == primarySpec {
				app.Status = info.Status
			}
		}
		if sp == primarySpec {
			app.CurrentVersion = info.CurrentVersion
			app.LatestVersion = info.LatestVersion
			app.HasUpdate = info.HasUpdate
		} else if sp.verCmd != "" {
			extraCmds = append(extraCmds, fmt.Sprintf("echo \"APP_VER_%d:$( (%s) | head -n1 )\"", idx, sp.verCmd))
			extraIdxMap[idx] = app
		}
		info.ManagedApps = append(info.ManagedApps, app)
	}

	if len(extraCmds) > 0 {
		if extraOut, err := d.RunSSH(inst, strings.Join(extraCmds, "; ")); err == nil {
			for idx, app := range extraIdxMap {
				prefix := fmt.Sprintf("APP_VER_%d:", idx)
				for _, line := range strings.Split(extraOut, "\n") {
					line = strings.TrimSpace(line)
					if strings.HasPrefix(line, prefix) {
						val := strings.TrimSpace(strings.TrimPrefix(line, prefix))
						if val != "" {
							app.CurrentVersion = extractVersion(val)
						}
						break
					}
				}
			}
		}
	}
	for idx, sp := range specs {
		if sp == primarySpec {
			continue
		}
		app := info.ManagedApps[idx]
		if rel := fetchLatest(sp.repoName); rel != nil {
			app.LatestVersion = rel.Version
			if app.CurrentVersion != "" && app.LatestVersion != "" {
				app.HasUpdate = (normalizeVer(app.CurrentVersion) != normalizeVer(app.LatestVersion))
			}
		}
	}

	// 8. 抽取 sing-box / 3x-ui / xray 入站配置与最新分享链接（NAT 实例自动做 priv->pub 映射，Reality 固定 fp=ios）
	d.extractProxyInbounds(ctx, inst, specs, info)

	return info
}

type proxyProbeSpec struct {
	appType       string
	deployMode    string
	containerName string
	configPath    string
	repoName      string
	verCmd        string
}

func (d *Detector) extractProxyInbounds(ctx context.Context, inst *VPSInstance, specs []*proxyProbeSpec, info *SoftwareInfo) {
	if inst == nil || info == nil || len(specs) == 0 {
		return
	}
	var cmdParts []string
	for _, sp := range specs {
		switch sp.appType {
		case "sing-box":
			if sp.deployMode == "docker" && sp.containerName != "" {
				cmdParts = append(cmdParts, fmt.Sprintf(
					`echo ""; echo "=== SB_CFG ==="; (cat /opt/%s/config.json 2>/dev/null || docker exec %s cat /etc/sing-box/config.json 2>/dev/null || docker exec %s cat /cfg.json 2>/dev/null || true); echo ""`,
					sp.containerName, sp.containerName, sp.containerName,
				))
			} else {
				cmdParts = append(cmdParts, `echo ""; echo "=== SB_CFG ==="; (cat /etc/sing-box/config.json 2>/dev/null || true); echo ""`)
			}
		case "3x-ui":
			cName := sp.containerName
			if cName == "" {
				cName = "3x-ui"
			}
			cmdParts = append(cmdParts, fmt.Sprintf(
				`echo ""; echo "=== XUI_DB ==="; DB_PATH=""; for p in /opt/1panel/apps/3x-ui/db/x-ui.db /etc/x-ui/x-ui.db /usr/local/x-ui/db/x-ui.db; do if [ -f "$p" ]; then DB_PATH="$p"; break; fi; done; if [ -n "$DB_PATH" ]; then sqlite3 -json "$DB_PATH" "SELECT id, port, protocol, settings, stream_settings, enable, remark FROM inbounds WHERE enable=1;" 2>/dev/null || sqlite3 "$DB_PATH" "SELECT id, port, protocol, replace(replace(settings, char(10), ''), char(13), ''), replace(replace(stream_settings, char(10), ''), char(13), ''), enable, remark FROM inbounds WHERE enable=1;" 2>/dev/null || true; fi; if command -v docker >/dev/null 2>&1; then docker exec %s sqlite3 -json /etc/x-ui/x-ui.db "SELECT id, port, protocol, settings, stream_settings, enable, remark FROM inbounds WHERE enable=1;" 2>/dev/null || true; fi; echo ""`,
				cName,
			))
		case "xray":
			if sp.deployMode == "docker" && sp.containerName != "" {
				cmdParts = append(cmdParts, fmt.Sprintf(
					`echo ""; echo "=== XRAY_CFG ==="; (cat /etc/v2ray-agent/docker/config.json 2>/dev/null || docker exec %s cat /etc/xray/config.json 2>/dev/null || true); echo ""`,
					sp.containerName,
				))
			} else {
				cmdParts = append(cmdParts, `echo ""; echo "=== XRAY_CFG ==="; (for xp in /etc/xray/config.json /usr/local/etc/xray/config.json /etc/v2ray-agent/docker/config.json /etc/xray/sb-relay.json; do if [ -f "$xp" ]; then cat "$xp"; break; fi; done || true); echo ""`)
			}
		}
	}
	if len(cmdParts) == 0 {
		return
	}

	rawOut, err := d.RunSSH(inst, strings.Join(cmdParts, "; "))
	if err != nil && strings.TrimSpace(rawOut) == "" {
		return
	}

	sections := splitConfigSections(rawOut)
	var proxies []*ExtractedProxy
	seenPortProto := make(map[string]bool)
	addProxy := func(p *ExtractedProxy) {
		if p == nil || p.Port <= 0 {
			return
		}
		key := fmt.Sprintf("%s:%d", strings.ToLower(p.Protocol), p.Port)
		if seenPortProto[key] {
			return
		}
		seenPortProto[key] = true
		proxies = append(proxies, p)
	}

	for _, block := range sections["XUI_DB"] {
		for _, p := range parse3xUIExtractedProxies(block) {
			addProxy(p)
		}
	}
	for _, block := range sections["SB_CFG"] {
		for _, p := range parseSingBoxExtractedProxies(block) {
			addProxy(p)
		}
	}
	for _, block := range sections["XRAY_CFG"] {
		for _, p := range parseXrayExtractedProxies(block) {
			addProxy(p)
		}
	}
	if len(proxies) == 0 && d.hubClient != nil && inst.ID != "" {
		if hubProxies, hubErr := d.InspectInstanceProxiesViaHub(ctx, inst.ID); hubErr == nil {
			for _, hp := range hubProxies {
				addProxy(hp)
			}
		}
	}
	if len(proxies) == 0 {
		return
	}

	var privToPub map[int]int
	if (inst.ProviderID == "lazycat" || inst.IsNAT) && d.hubClient != nil {
		if portsResp, portErr := d.ListLazyCatPortsViaHub(ctx, inst.ID); portErr == nil && portsResp != nil {
			privToPub = make(map[int]int, len(portsResp.Ports))
			for _, m := range portsResp.Ports {
				if m.PrivatePort > 0 && m.PublicPort > 0 {
					if _, exists := privToPub[m.PrivatePort]; !exists || strings.EqualFold(m.Protocol, "tcp") {
						privToPub[m.PrivatePort] = m.PublicPort
					}
				}
			}
		}
	}

	activeSet := make(map[int]bool, len(info.ActivePorts))
	for _, p := range info.ActivePorts {
		activeSet[p] = true
	}

	var primaryVLESS string
	var listeningVLESS string
	for _, p := range proxies {
		linkPort := p.Port
		if pub, ok := privToPub[p.Port]; ok && pub > 0 {
			p.PublicPort = pub
			linkPort = pub
		} else if inst.ProviderID == "lazycat" {
			// 懒猫 NAT 实例未映射公网端口的服务不生成不可达的私网链接
			continue
		}
		if inst.IP == "" {
			continue
		}
		p.Link = buildExtractedProxyLink(p, inst.IP, linkPort, inst.Name)
		if strings.HasPrefix(p.Link, "vless://") {
			if primaryVLESS == "" {
				primaryVLESS = p.Link
			}
			if activeSet[p.Port] && listeningVLESS == "" {
				listeningVLESS = p.Link
			}
		}
	}

	info.Proxies = proxies
	if info.VLESSUrl == "" {
		if listeningVLESS != "" {
			info.VLESSUrl = listeningVLESS
		} else if primaryVLESS != "" {
			info.VLESSUrl = primaryVLESS
		}
	}
}

func splitConfigSections(output string) map[string][]string {
	sections := make(map[string][]string)
	var currentName string
	var currentLines []string
	flush := func() {
		if currentName != "" {
			body := strings.TrimSpace(strings.Join(currentLines, "\n"))
			if body != "" {
				sections[currentName] = append(sections[currentName], body)
			}
		}
	}
	for _, line := range strings.Split(strings.ReplaceAll(output, "\r", ""), "\n") {
		trimmed := strings.TrimSpace(line)
		// 即使前一段 JSON 文件缺少结尾换行（例如 "}=== XUI_DB ==="），也要拆分出分隔标记，避免吞并后续区块。
		if !strings.HasPrefix(trimmed, "=== ") && strings.Contains(trimmed, "=== ") && strings.HasSuffix(trimmed, " ===") {
			if idx := strings.LastIndex(line, "=== "); idx > 0 {
				if currentName != "" && strings.TrimSpace(line[:idx]) != "" {
					currentLines = append(currentLines, line[:idx])
				}
				flush()
				currentName = strings.Trim(strings.TrimSpace(line[idx:]), "= ")
				currentLines = nil
				continue
			}
		}
		if strings.HasPrefix(trimmed, "=== ") && strings.HasSuffix(trimmed, " ===") {
			flush()
			currentName = strings.Trim(trimmed, "= ")
			currentLines = nil
			continue
		}
		if currentName != "" {
			currentLines = append(currentLines, line)
		}
	}
	flush()
	return sections
}

// deriveRealityPublicKey 根据 Reality 服务端私钥（32字节 Curve25519 X25519 scalar）本地推导客户端 pbk。
func deriveRealityPublicKey(privateKey string) string {
	privStr := strings.TrimSpace(privateKey)
	if privStr == "" {
		return ""
	}
	var priv []byte
	for _, enc := range []*base64.Encoding{
		base64.RawURLEncoding,
		base64.URLEncoding,
		base64.RawStdEncoding,
		base64.StdEncoding,
	} {
		if b, err := enc.DecodeString(privStr); err == nil && len(b) == curve25519.ScalarSize {
			priv = b
			break
		}
	}
	if len(priv) != curve25519.ScalarSize {
		return ""
	}
	pub, err := curve25519.X25519(priv, curve25519.Basepoint)
	if err != nil || len(pub) == 0 {
		return ""
	}
	return base64.RawURLEncoding.EncodeToString(pub)
}

func parseFirstStringOrSlice(raw json.RawMessage) string {
	trimmed := strings.TrimSpace(string(raw))
	if trimmed == "" || trimmed == "null" {
		return ""
	}
	if strings.HasPrefix(trimmed, `"`) {
		var s string
		if err := json.Unmarshal([]byte(trimmed), &s); err == nil {
			return strings.TrimSpace(s)
		}
		return ""
	}
	if strings.HasPrefix(trimmed, "[") {
		var arr []string
		if err := json.Unmarshal([]byte(trimmed), &arr); err == nil {
			for _, item := range arr {
				if strings.TrimSpace(item) != "" {
					return strings.TrimSpace(item)
				}
			}
		}
	}
	return ""
}

func parseSingBoxExtractedProxies(block string) []*ExtractedProxy {
	start := strings.Index(block, "{")
	end := strings.LastIndex(block, "}")
	if start < 0 || end <= start {
		return nil
	}
	var cfg struct {
		Inbounds []struct {
			Type       string `json:"type"`
			Tag        string `json:"tag"`
			Listen     string `json:"listen"`
			ListenPort int    `json:"listen_port"`
			Port       int    `json:"port"`
			Method     string `json:"method"`
			Password   string `json:"password"`
			Users      []struct {
				UUID string `json:"uuid"`
				Flow string `json:"flow"`
			} `json:"users"`
			TLS struct {
				Enabled    bool   `json:"enabled"`
				ServerName string `json:"server_name"`
				Reality    struct {
					Enabled    bool            `json:"enabled"`
					PrivateKey string          `json:"private_key"`
					PublicKey  string          `json:"public_key"`
					ShortID    json.RawMessage `json:"short_id"`
					Handshake  struct {
						Server string `json:"server"`
					} `json:"handshake"`
				} `json:"reality"`
			} `json:"tls"`
			Transport struct {
				Type string `json:"type"`
				Path string `json:"path"`
			} `json:"transport"`
		} `json:"inbounds"`
	}
	if err := json.Unmarshal([]byte(block[start:end+1]), &cfg); err != nil {
		return nil
	}
	var out []*ExtractedProxy
	for _, in := range cfg.Inbounds {
		if in.Listen == "127.0.0.1" || in.Listen == "::1" || in.Listen == "localhost" {
			continue
		}
		p := in.ListenPort
		if p <= 0 {
			p = in.Port
		}
		if p <= 0 {
			continue
		}
		proxy := &ExtractedProxy{
			Port:     p,
			Protocol: strings.ToLower(strings.TrimSpace(in.Type)),
			Remark:   in.Tag,
			Method:   in.Method,
			Password: in.Password,
			Network:  "tcp",
		}
		if len(in.Users) > 0 {
			proxy.UUID = in.Users[0].UUID
			proxy.Flow = in.Users[0].Flow
		}
		if in.TLS.Reality.Enabled {
			proxy.Security = "reality"
			proxy.SNI = in.TLS.ServerName
			if proxy.SNI == "" {
				proxy.SNI = in.TLS.Reality.Handshake.Server
			}
			proxy.PublicKey = strings.TrimSpace(in.TLS.Reality.PublicKey)
			if proxy.PublicKey == "" && in.TLS.Reality.PrivateKey != "" {
				proxy.PublicKey = deriveRealityPublicKey(in.TLS.Reality.PrivateKey)
			}
			proxy.ShortID = parseFirstStringOrSlice(in.TLS.Reality.ShortID)
		} else if in.TLS.Enabled {
			proxy.Security = "tls"
			proxy.SNI = in.TLS.ServerName
		}
		if in.Transport.Type != "" {
			proxy.Network = strings.ToLower(in.Transport.Type)
			proxy.Path = in.Transport.Path
		}
		out = append(out, proxy)
	}
	return out
}

func parse3xUIExtractedProxies(block string) []*ExtractedProxy {
	var out []*ExtractedProxy
	startIdx := strings.Index(block, "[")
	endIdx := strings.LastIndex(block, "]")
	if startIdx >= 0 && endIdx > startIdx {
		var rawList []struct {
			ID             int    `json:"id"`
			Port           int    `json:"port"`
			Protocol       string `json:"protocol"`
			Settings       string `json:"settings"`
			StreamSettings string `json:"stream_settings"`
			Enable         int    `json:"enable"`
			Remark         string `json:"remark"`
		}
		if err := json.Unmarshal([]byte(block[startIdx:endIdx+1]), &rawList); err == nil && len(rawList) > 0 {
			for _, item := range rawList {
				if item.Port <= 0 || item.Enable == 0 {
					continue
				}
				if p := buildExtractedFrom3xUI(item.Port, item.Protocol, item.Settings, item.StreamSettings, item.Remark); p != nil {
					out = append(out, p)
				}
			}
			return out
		}
	}
	for _, line := range strings.Split(block, "\n") {
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		parts := strings.Split(line, "|")
		if len(parts) < 7 {
			continue
		}
		port, err := strconv.Atoi(strings.TrimSpace(parts[1]))
		if err != nil || port <= 0 {
			continue
		}
		if enable, _ := strconv.Atoi(strings.TrimSpace(parts[5])); enable == 0 {
			continue
		}
		if p := buildExtractedFrom3xUI(port, parts[2], parts[3], parts[4], parts[6]); p != nil {
			out = append(out, p)
		}
	}
	return out
}

func buildExtractedFrom3xUI(port int, protocol, rawSettings, rawStream, remark string) *ExtractedProxy {
	proxy := &ExtractedProxy{
		Port:     port,
		Protocol: strings.ToLower(strings.TrimSpace(protocol)),
		Remark:   strings.TrimSpace(remark),
		Network:  "tcp",
	}
	var settingsMap struct {
		Method   string `json:"method"`
		Password string `json:"password"`
		Clients  []struct {
			ID       string `json:"id"`
			Password string `json:"password"`
			Flow     string `json:"flow"`
		} `json:"clients"`
	}
	if err := json.Unmarshal([]byte(rawSettings), &settingsMap); err == nil {
		proxy.Method = settingsMap.Method
		proxy.Password = settingsMap.Password
		if len(settingsMap.Clients) > 0 {
			proxy.UUID = settingsMap.Clients[0].ID
			proxy.Flow = settingsMap.Clients[0].Flow
			if proxy.Password == "" {
				proxy.Password = settingsMap.Clients[0].Password
			}
		}
	}
	var streamMap struct {
		Network         string `json:"network"`
		Security        string `json:"security"`
		RealitySettings struct {
			ServerNames []string `json:"serverNames"`
			ShortIDs    []string `json:"shortIds"`
			PrivateKey  string   `json:"privateKey"`
			PublicKey   string   `json:"publicKey"`
			Settings    struct {
				PublicKey string `json:"publicKey"`
			} `json:"settings"`
		} `json:"realitySettings"`
		TLSSettings struct {
			ServerName string `json:"serverName"`
		} `json:"tlsSettings"`
		WSSettings struct {
			Path string `json:"path"`
		} `json:"wsSettings"`
	}
	if err := json.Unmarshal([]byte(rawStream), &streamMap); err == nil {
		if streamMap.Network != "" {
			proxy.Network = strings.ToLower(streamMap.Network)
		}
		proxy.Security = strings.ToLower(streamMap.Security)
		if proxy.Security == "reality" {
			if len(streamMap.RealitySettings.ServerNames) > 0 {
				proxy.SNI = streamMap.RealitySettings.ServerNames[0]
			}
			proxy.PublicKey = strings.TrimSpace(streamMap.RealitySettings.PublicKey)
			if proxy.PublicKey == "" {
				proxy.PublicKey = strings.TrimSpace(streamMap.RealitySettings.Settings.PublicKey)
			}
			if proxy.PublicKey == "" && streamMap.RealitySettings.PrivateKey != "" {
				proxy.PublicKey = deriveRealityPublicKey(streamMap.RealitySettings.PrivateKey)
			}
			for _, sid := range streamMap.RealitySettings.ShortIDs {
				if strings.TrimSpace(sid) != "" {
					proxy.ShortID = strings.TrimSpace(sid)
					break
				}
			}
		} else if proxy.Security == "tls" {
			proxy.SNI = streamMap.TLSSettings.ServerName
		}
		if proxy.Network == "ws" {
			proxy.Path = streamMap.WSSettings.Path
		}
	}
	return proxy
}

func parseXrayExtractedProxies(block string) []*ExtractedProxy {
	start := strings.Index(block, "{")
	end := strings.LastIndex(block, "}")
	if start < 0 || end <= start {
		return nil
	}
	var cfg struct {
		Inbounds []struct {
			Listen         string          `json:"listen"`
			Port           int             `json:"port"`
			Protocol       string          `json:"protocol"`
			Tag            string          `json:"tag"`
			Settings       json.RawMessage `json:"settings"`
			StreamSettings struct {
				Network         string `json:"network"`
				Security        string `json:"security"`
				RealitySettings struct {
					ServerName  string   `json:"serverName"`
					ServerNames []string `json:"serverNames"`
					PrivateKey  string   `json:"privateKey"`
					PublicKey   string   `json:"publicKey"`
					ShortId     string   `json:"shortId"`
					ShortIds    []string `json:"shortIds"`
				} `json:"realitySettings"`
				TLSSettings struct {
					ServerName string `json:"serverName"`
				} `json:"tlsSettings"`
				WsSettings struct {
					Path string `json:"path"`
				} `json:"wsSettings"`
			} `json:"streamSettings"`
		} `json:"inbounds"`
	}
	if err := json.Unmarshal([]byte(block[start:end+1]), &cfg); err != nil {
		return nil
	}
	var out []*ExtractedProxy
	for _, in := range cfg.Inbounds {
		if in.Listen == "127.0.0.1" || in.Listen == "::1" || in.Listen == "localhost" {
			continue
		}
		if in.Port <= 0 {
			continue
		}
		proxy := &ExtractedProxy{
			Port:     in.Port,
			Protocol: strings.ToLower(strings.TrimSpace(in.Protocol)),
			Remark:   in.Tag,
			Network:  "tcp",
		}
		var settingsWrap struct {
			Method   string `json:"method"`
			Password string `json:"password"`
			Clients  []struct {
				ID   string `json:"id"`
				Flow string `json:"flow"`
			} `json:"clients"`
		}
		if err := json.Unmarshal(in.Settings, &settingsWrap); err == nil {
			proxy.Method = settingsWrap.Method
			proxy.Password = settingsWrap.Password
			if len(settingsWrap.Clients) > 0 {
				proxy.UUID = settingsWrap.Clients[0].ID
				proxy.Flow = settingsWrap.Clients[0].Flow
			}
		}
		if in.StreamSettings.Network != "" {
			proxy.Network = strings.ToLower(in.StreamSettings.Network)
		}
		proxy.Security = strings.ToLower(in.StreamSettings.Security)
		if proxy.Security == "reality" {
			proxy.SNI = in.StreamSettings.RealitySettings.ServerName
			if proxy.SNI == "" && len(in.StreamSettings.RealitySettings.ServerNames) > 0 {
				proxy.SNI = in.StreamSettings.RealitySettings.ServerNames[0]
			}
			proxy.PublicKey = strings.TrimSpace(in.StreamSettings.RealitySettings.PublicKey)
			if proxy.PublicKey == "" && in.StreamSettings.RealitySettings.PrivateKey != "" {
				proxy.PublicKey = deriveRealityPublicKey(in.StreamSettings.RealitySettings.PrivateKey)
			}
			if in.StreamSettings.RealitySettings.ShortId != "" {
				proxy.ShortID = in.StreamSettings.RealitySettings.ShortId
			} else {
				for _, sid := range in.StreamSettings.RealitySettings.ShortIds {
					if strings.TrimSpace(sid) != "" {
						proxy.ShortID = strings.TrimSpace(sid)
						break
					}
				}
			}
		} else if proxy.Security == "tls" {
			proxy.SNI = in.StreamSettings.TLSSettings.ServerName
		}
		if proxy.Network == "ws" {
			proxy.Path = in.StreamSettings.WsSettings.Path
		}
		out = append(out, proxy)
	}
	return out
}

func buildExtractedProxyLink(p *ExtractedProxy, ip string, port int, hostName string) string {
	if p == nil || ip == "" || port <= 0 {
		return ""
	}
	remark := strings.TrimSpace(p.Remark)
	if remark == "" || remark == "vless-reality" || remark == "inbound" {
		remark = hostName
	}
	if remark == "" {
		remark = fmt.Sprintf("%s-%d", ip, port)
	}

	switch strings.ToLower(p.Protocol) {
	case "vless":
		if p.UUID == "" {
			return ""
		}
		if p.Security == "reality" {
			q := url.Values{}
			q.Set("encryption", "none")
			q.Set("security", "reality")
			if p.SNI != "" {
				q.Set("sni", p.SNI)
			}
			// 严守 Reality 指纹 fp=ios，防止 Chrome X25519MLKEM768 ClientHello 握手失败
			q.Set("fp", "ios")
			if p.PublicKey != "" {
				q.Set("pbk", p.PublicKey)
			}
			if p.ShortID != "" {
				q.Set("sid", p.ShortID)
			}
			netType := p.Network
			if netType == "" {
				netType = "tcp"
			}
			q.Set("type", netType)
			flow := p.Flow
			if flow == "" && netType == "tcp" {
				flow = "xtls-rprx-vision"
			}
			if flow != "" {
				q.Set("flow", flow)
			}
			return fmt.Sprintf("vless://%s@%s:%d?%s#%s", p.UUID, ip, port, q.Encode(), url.PathEscape(remark))
		}
		if p.Network == "ws" {
			q := url.Values{}
			q.Set("encryption", "none")
			q.Set("type", "ws")
			if p.Path != "" {
				q.Set("path", p.Path)
			}
			if p.Security != "" {
				q.Set("security", p.Security)
			}
			if p.SNI != "" {
				q.Set("sni", p.SNI)
			}
			return fmt.Sprintf("vless://%s@%s:%d?%s#%s", p.UUID, ip, port, q.Encode(), url.PathEscape(remark))
		}
	case "shadowsocks", "ss":
		if p.Method != "" && p.Password != "" {
			userinfo := base64.StdEncoding.EncodeToString([]byte(fmt.Sprintf("%s:%s", p.Method, p.Password)))
			return fmt.Sprintf("ss://%s@%s:%d#%s", userinfo, ip, port, url.PathEscape(remark))
		}
	}
	return ""
}

var verRegex = regexp.MustCompile(`(?:version|Xray)\s+([vV]?\d+\.\d+\.\d+(?:-[\w.]+)?)|(\d+\.\d+\.\d+)`)

func extractVersion(output string) string {
	matches := verRegex.FindStringSubmatch(output)
	if len(matches) > 1 && matches[1] != "" {
		return strings.TrimPrefix(strings.TrimPrefix(matches[1], "v"), "V")
	}
	if len(matches) > 2 && matches[2] != "" {
		return matches[2]
	}
	// 简单按行首寻找数字版本
	for _, line := range strings.Split(output, "\n") {
		fields := strings.Fields(line)
		for _, f := range fields {
			if strings.Count(f, ".") >= 2 && (strings.HasPrefix(f, "v") || (f[0] >= '0' && f[0] <= '9')) {
				return strings.TrimPrefix(f, "v")
			}
		}
	}
	return "unknown"
}

var portRegex = regexp.MustCompile(`:(\d{2,5})\s+`)

func extractPorts(output string) []int {
	portMap := make(map[int]bool)
	matches := portRegex.FindAllStringSubmatch(output, -1)
	for _, m := range matches {
		if len(m) > 1 {
			if p, err := strconv.Atoi(m[1]); err == nil {
				if p > 1024 && p < 65535 && p != 22 { // 排除常用非代理端口
					portMap[p] = true
				}
			}
		}
	}
	ports := make([]int, 0, len(portMap))
	for p := range portMap {
		ports = append(ports, p)
	}
	return ports
}

func normalizeVer(v string) string {
	v = strings.TrimSpace(v)
	v = strings.TrimPrefix(v, "v")
	v = strings.TrimPrefix(v, "V")
	return v
}

// serviceRunningFromStatus 精确判定服务是否运行中。
// 注意必须整行匹配 "active"，否则 systemctl 的 "inactive" 会被 Contains 误判为运行。
func serviceRunningFromStatus(out string) bool {
	for _, line := range strings.Split(out, "\n") {
		l := strings.ToLower(strings.TrimSpace(line))
		if l == "active" || strings.Contains(l, "status: started") || strings.HasSuffix(l, "started") {
			return true
		}
	}
	return false
}
