package probe

import (
	"context"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"os/exec"
	"runtime"
	"strings"
	"sync"
	"time"

	"golang.org/x/net/proxy"
	"vpn-probe/internal/config"
	"vpn-probe/internal/logger"
	"vpn-probe/internal/model"
)

// PeerProxyCandidate 自有健康候选节点信息
type PeerProxyCandidate struct {
	Name string `json:"name"`
	URL  string `json:"url"`
	Host string `json:"host"`
	Port int    `json:"port"`
}

type CheckHostInitResp struct {
	OK        int                 `json:"ok"`
	RequestID string              `json:"request_id"`
	Nodes     map[string][]string `json:"nodes"`
}

// CheckAbroadPort 通过 Check-Host.net 境外多节点 API 测试海外连通性
func CheckAbroadPort(ctx context.Context, host string, port int) (bool, string, error) {
	client := &http.Client{Timeout: 10 * time.Second}
	defer client.CloseIdleConnections()

	initURL := fmt.Sprintf("https://check-host.net/check-tcp?host=%s:%d&max_nodes=3", host, port)
	req, err := http.NewRequestWithContext(ctx, "GET", initURL, nil)
	if err != nil {
		return false, "", err
	}
	req.Header.Set("Accept", "application/json")
	req.Header.Set("User-Agent", "vpn-probe-health-checker/1.0")

	resp, err := client.Do(req)
	if err != nil {
		return false, "", fmt.Errorf("check-host init failed: %w", err)
	}

	if resp.StatusCode != http.StatusOK {
		body, _ := io.ReadAll(resp.Body)
		resp.Body.Close()
		return false, "", fmt.Errorf("check-host init status %d: %s", resp.StatusCode, string(body))
	}

	var initData CheckHostInitResp
	decodeErr := json.NewDecoder(resp.Body).Decode(&initData)
	resp.Body.Close()
	if decodeErr != nil {
		return false, "", fmt.Errorf("decode check-host init: %w", decodeErr)
	}

	if initData.RequestID == "" {
		return false, "", fmt.Errorf("empty check-host request_id")
	}

	// 等待 2.5 秒供境外多节点完成探测
	select {
	case <-ctx.Done():
		return false, "", ctx.Err()
	case <-time.After(2500 * time.Millisecond):
	}

	// 轮询查询结果
	resultURL := fmt.Sprintf("https://check-host.net/check-result/%s", initData.RequestID)
	resReq, err := http.NewRequestWithContext(ctx, "GET", resultURL, nil)
	if err != nil {
		return false, "", err
	}
	resReq.Header.Set("Accept", "application/json")

	resResp, err := client.Do(resReq)
	if err != nil {
		return false, "", fmt.Errorf("check-host poll failed: %w", err)
	}
	defer resResp.Body.Close()

	var rawResult map[string]any
	if err := json.NewDecoder(resResp.Body).Decode(&rawResult); err != nil {
		return false, "", fmt.Errorf("decode check-host result: %w", err)
	}

	successCount := 0
	totalCount := 0
	var detailParts []string

	for nodeName, nodeData := range rawResult {
		totalCount++
		if arr, ok := nodeData.([]any); ok && len(arr) > 0 {
			first := arr[0]
			// Check-Host 标准响应: [{"time": 0.12, "address": "..."}]
			if m, ok := first.(map[string]any); ok {
				if _, hasTime := m["time"]; hasTime {
					successCount++
					detailParts = append(detailParts, fmt.Sprintf("%s: Open", nodeName))
					continue
				}
			}
			// 备用格式: [[1, 0.05]]
			if innerArr, ok := first.([]any); ok && len(innerArr) > 0 {
				if code, ok := innerArr[0].(float64); ok && code == 1 {
					successCount++
					detailParts = append(detailParts, fmt.Sprintf("%s: Open", nodeName))
					continue
				}
			} else if code, ok := first.(float64); ok && code == 1 {
				successCount++
				detailParts = append(detailParts, fmt.Sprintf("%s: Open", nodeName))
				continue
			}
		}
		detailParts = append(detailParts, fmt.Sprintf("%s: Closed", nodeName))
	}

	summary := strings.Join(detailParts, ", ")
	isAbroadReachable := successCount >= 1
	return isAbroadReachable, summary, nil
}

// CheckDomesticTCPContext 测试国内本地是否能通过 TCP 握手直连目标端口 (感知 context 撤销，带 1 次瞬态丢包退避重试，抗跨境 SYN 丢包抖动)
func CheckDomesticTCPContext(ctx context.Context, host string, port int) bool {
	if ctx.Err() != nil {
		return false
	}
	target := net.JoinHostPort(host, fmt.Sprintf("%d", port))
	for attempt := 1; attempt <= 2; attempt++ {
		if ctx.Err() != nil {
			return false
		}
		timeout := 2500 * time.Millisecond
		if attempt > 1 {
			timeout = 3500 * time.Millisecond
		}
		dialer := net.Dialer{Timeout: timeout}
		conn, err := dialer.DialContext(ctx, "tcp", target)
		if err == nil {
			conn.Close()
			return true
		}
	}
	return false
}

// CheckDomesticTCP 测试国内本地是否能通过 TCP 握手直连目标端口 (带 1 次瞬态丢包退避重试，抗跨境 SYN 丢包抖动)
func CheckDomesticTCP(host string, port int) bool {
	return CheckDomesticTCPContext(context.Background(), host, port)
}

// CheckDomesticPingContext 使用系统原生 ping 命令测试国内 ICMP 连通性 (带 context 撤销与超时保护，防止进程挂死)
func CheckDomesticPingContext(ctx context.Context, host string) bool {
	if ctx.Err() != nil {
		return false
	}
	pingCtx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()

	var cmd *exec.Cmd
	if runtime.GOOS == "windows" {
		cmd = exec.CommandContext(pingCtx, "ping", "-n", "2", "-w", "1000", host)
	} else {
		cmd = exec.CommandContext(pingCtx, "ping", "-c", "2", "-W", "1", host)
	}

	out, err := cmd.CombinedOutput()
	if err != nil {
		return false
	}

	outStr := strings.ToLower(string(out))
	if strings.Contains(outStr, "ttl=") || strings.Contains(outStr, "bytes from") || strings.Contains(outStr, "0% 丢失") || strings.Contains(outStr, "0% packet loss") {
		return true
	}
	return false
}

// CheckDomesticPing 使用系统原生 ping 命令测试国内 ICMP 连通性
func CheckDomesticPing(host string) bool {
	return CheckDomesticPingContext(context.Background(), host)
}

func buildMinimalTLSClientHello(sni string) []byte {
	if sni == "" || net.ParseIP(sni) != nil {
		sni = "www.apple.com"
	}
	sniBytes := []byte(sni)
	// SNI extension payload: list_len(2) + name_type(1) + name_len(2) + sniBytes
	sniExtLen := 5 + len(sniBytes)
	totalExtsLen := 4 + sniExtLen // type(2) + len(2) + payload

	// ClientHello body: version(2) + random(32) + sidLen(1) + cipherSuites(2+4) + comp(1+1) + extsLen(2) + exts
	helloBodyLen := 2 + 32 + 1 + 6 + 2 + 2 + totalExtsLen
	handshakeLen := 4 + helloBodyLen
	totalLen := 5 + handshakeLen

	buf := make([]byte, totalLen)
	// TLS Record header
	buf[0] = 0x16
	buf[1] = 0x03
	buf[2] = 0x01
	binary.BigEndian.PutUint16(buf[3:5], uint16(handshakeLen))
	// Handshake header: ClientHello (0x01) + uint24 length
	buf[5] = 0x01
	buf[6] = byte(helloBodyLen >> 16)
	buf[7] = byte(helloBodyLen >> 8)
	buf[8] = byte(helloBodyLen)

	pos := 9
	// TLS 1.2
	buf[pos] = 0x03
	buf[pos+1] = 0x03
	pos += 2
	// 32-byte deterministic client random
	for i := 0; i < 32; i++ {
		buf[pos+i] = byte(0x41 + i)
	}
	pos += 32
	// Session ID length = 0
	buf[pos] = 0x00
	pos++
	// Cipher suites: length 4 (TLS_ECDHE_RSA_WITH_AES_128_GCM_SHA256, TLS_RSA_WITH_AES_128_CBC_SHA)
	binary.BigEndian.PutUint16(buf[pos:pos+2], 4)
	buf[pos+2], buf[pos+3] = 0xc0, 0x2f
	buf[pos+4], buf[pos+5] = 0x00, 0x2f
	pos += 6
	// Compression methods: 1 method (null)
	buf[pos] = 0x01
	buf[pos+1] = 0x00
	pos += 2
	// Extensions length
	binary.BigEndian.PutUint16(buf[pos:pos+2], uint16(totalExtsLen))
	pos += 2
	// Extension: server_name (0x0000)
	binary.BigEndian.PutUint16(buf[pos:pos+2], 0x0000)
	binary.BigEndian.PutUint16(buf[pos+2:pos+4], uint16(sniExtLen))
	binary.BigEndian.PutUint16(buf[pos+4:pos+6], uint16(len(sniBytes)+3))
	buf[pos+6] = 0x00 // host_name
	binary.BigEndian.PutUint16(buf[pos+7:pos+9], uint16(len(sniBytes)))
	copy(buf[pos+9:], sniBytes)

	return buf
}

func dialSOCKS5Target(ctx context.Context, socksAddr, target string, timeout time.Duration) (net.Conn, error) {
	dialer, err := proxy.SOCKS5("tcp", socksAddr, nil, &net.Dialer{
		Timeout: timeout,
	})
	if err != nil {
		return nil, fmt.Errorf("create socks5 dialer: %w", err)
	}

	dialCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()

	if cd, ok := dialer.(proxy.ContextDialer); ok {
		return cd.DialContext(dialCtx, "tcp", target)
	}

	connChan := make(chan net.Conn)
	errChan := make(chan error)
	done := make(chan struct{})
	defer close(done)
	go func() {
		c, e := dialer.Dial("tcp", target)
		if e != nil {
			select {
			case <-done:
			case errChan <- e:
			}
			return
		}
		select {
		case <-done:
			if c != nil {
				_ = c.Close()
			}
		case connChan <- c:
		}
	}()
	select {
	case <-dialCtx.Done():
		return nil, dialCtx.Err()
	case err = <-errChan:
		return nil, err
	case conn := <-connChan:
		return conn, nil
	}
}

func probeConnAppBytes(conn net.Conn, payload []byte, deadline time.Time, requirePrefix ...byte) (int, error) {
	if err := conn.SetDeadline(deadline); err != nil {
		return 0, err
	}
	if _, err := conn.Write(payload); err != nil {
		return 0, err
	}
	buf := make([]byte, 256)
	n, err := conn.Read(buf)
	if n == 0 {
		if err != nil {
			return 0, err
		}
		return 0, io.EOF
	}
	if len(requirePrefix) > 0 && (n < len(requirePrefix) || buf[0] != requirePrefix[0]) {
		return n, fmt.Errorf("unexpected application response prefix 0x%02x (got %d bytes)", buf[0], n)
	}
	return n, nil
}

// CheckAbroadViaProxy 通过本地健康代理沙箱端口，向海外目标端口发起真实应用层字节收发校验。
// 必须真实写入应用层探测包并读回有效响应字节，严禁仅凭 SOCKS5 拨号返回即判通（防 sing-box 延迟拨号把黑洞误判为可达）。
func CheckAbroadViaProxy(ctx context.Context, socksAddr string, targetHost string, targetPort int, timeout time.Duration) (bool, time.Duration, error) {
	return CheckAbroadViaProxyWithProtocol(ctx, socksAddr, targetHost, targetPort, "", timeout)
}

var ErrUnsupportedAppProbeProtocol = errors.New("protocol does not support unauthenticated TCP app probe")

func isOpaqueNonTLSProtocol(protocol string) bool {
	switch strings.ToLower(strings.TrimSpace(protocol)) {
	case "shadowsocks", "ss", "vmess":
		return true
	default:
		return false
	}
}

func isPlainHTTPOrWSProtocol(protocol string) bool {
	switch strings.ToLower(strings.TrimSpace(protocol)) {
	case "vless-ws", "vmess-ws", "http", "ws":
		return true
	default:
		return false
	}
}

// CheckAbroadViaProxyWithProtocol 支持按目标端口协议选择应用层探测载荷（SOCKS5 Greeting、HTTP HEAD 或 TLS ClientHello）。
func CheckAbroadViaProxyWithProtocol(ctx context.Context, socksAddr string, targetHost string, targetPort int, protocol string, timeout time.Duration) (bool, time.Duration, error) {
	if timeout <= 0 {
		timeout = 3 * time.Second
	}
	if ctx.Err() != nil {
		return false, 0, ctx.Err()
	}

	proto := strings.ToLower(strings.TrimSpace(protocol))
	if isOpaqueNonTLSProtocol(proto) {
		return false, 0, fmt.Errorf("%w: %s", ErrUnsupportedAppProbeProtocol, proto)
	}

	target := net.JoinHostPort(targetHost, fmt.Sprintf("%d", targetPort))
	start := time.Now()
	deadline := start.Add(timeout)
	if cd, ok := ctx.Deadline(); ok && cd.Before(deadline) {
		deadline = cd
	}
	remaining := func() time.Duration {
		rem := time.Until(deadline)
		if rem <= 0 {
			return time.Millisecond
		}
		return rem
	}

	isSocks := strings.HasPrefix(proto, "socks")
	socksGreeting := []byte{0x05, 0x02, 0x00, 0x02}

	conn, err := dialSOCKS5Target(ctx, socksAddr, target, remaining())
	if err != nil {
		return false, 0, err
	}

	if isSocks {
		_, probeErr := probeConnAppBytes(conn, socksGreeting, deadline, 0x05)
		_ = conn.Close()
		if probeErr != nil {
			return false, 0, fmt.Errorf("socks5 app probe failed: %w", probeErr)
		}
		return true, time.Since(start), nil
	}

	if isPlainHTTPOrWSProtocol(proto) {
		httpProbe := []byte(fmt.Sprintf("HEAD / HTTP/1.1\r\nHost: %s\r\nConnection: close\r\n\r\n", targetHost))
		_, probeErr := probeConnAppBytes(conn, httpProbe, deadline, 'H')
		_ = conn.Close()
		if probeErr == nil {
			return true, time.Since(start), nil
		}
		return false, 0, fmt.Errorf("http/ws app probe failed: %w", probeErr)
	}

	hello := buildMinimalTLSClientHello(targetHost)
	_, probeErr := probeConnAppBytes(conn, hello, deadline)
	_ = conn.Close()
	if probeErr == nil {
		return true, time.Since(start), nil
	}

	// 若未指定目标协议且对端立即返回 EOF（例如远端明文 SOCKS5 拒绝 TLS 首字节），在剩余预算内补探一次 SOCKS5 greeting
	if proto == "" && errors.Is(probeErr, io.EOF) && ctx.Err() == nil && time.Until(deadline) > 150*time.Millisecond {
		conn2, err2 := dialSOCKS5Target(ctx, socksAddr, target, remaining())
		if err2 == nil {
			_, probeErr2 := probeConnAppBytes(conn2, socksGreeting, deadline, 0x05)
			_ = conn2.Close()
			if probeErr2 == nil {
				return true, time.Since(start), nil
			}
			probeErr = probeErr2
		}
	}

	return false, 0, fmt.Errorf("abroad proxy app probe failed: %w", probeErr)
}

// CheckAbroadTiered 实施三级阶梯式海外连通性探测：自有健康节点优先，公共 API 兜底
func CheckAbroadTiered(
	ctx context.Context,
	sm *SandboxManager,
	peers []PeerProxyCandidate,
	targetHost string,
	targetPort int,
	cfg *config.Config,
) (reachable bool, source string, rttMs int, detail string) {
	return CheckAbroadTieredWithProtocol(ctx, sm, peers, targetHost, targetPort, "", cfg)
}

// CheckAbroadTieredWithProtocol 实施三级阶梯式海外连通性探测（透传目标协议以精准匹配应用层探测包）。
func CheckAbroadTieredWithProtocol(
	ctx context.Context,
	sm *SandboxManager,
	peers []PeerProxyCandidate,
	targetHost string,
	targetPort int,
	protocol string,
	cfg *config.Config,
) (reachable bool, source string, rttMs int, detail string) {
	mode := "auto"
	fallbackPublic := true
	peerConcurrency := 2
	peerTimeout := 3 * time.Second

	if cfg != nil {
		if cfg.Probe.AbroadProbe.Mode != "" {
			mode = cfg.Probe.AbroadProbe.Mode
		}
		fallbackPublic = cfg.Probe.AbroadProbe.FallbackToPublic
		if cfg.Probe.AbroadProbe.PeerConcurrency > 0 {
			peerConcurrency = cfg.Probe.AbroadProbe.PeerConcurrency
		}
		if cfg.Probe.AbroadProbe.PeerTimeoutMs > 0 {
			peerTimeout = time.Duration(cfg.Probe.AbroadProbe.PeerTimeoutMs) * time.Millisecond
		}
	}

	// 1. 若配置为 public_only，直接走公共 API
	if mode == "public_only" {
		ok, dt, err := CheckAbroadPort(ctx, targetHost, targetPort)
		if err != nil {
			return false, "public:check-host.net", 0, fmt.Sprintf("公共API探测异常: %v", err)
		}
		return ok, "public:check-host.net", 0, dt
	}

	// Shadowsocks / 非 TLS VMess 等不透明加密流无法通过无凭据首包触发服务端回包；
	// 跳过必败的自有节点 TLS Hello 尝试以省出诊断预算，直接由公共海外 TCP 探针判定。
	if isOpaqueNonTLSProtocol(protocol) {
		if fallbackPublic || mode == "auto" {
			ok, dt, err := CheckAbroadPort(ctx, targetHost, targetPort)
			if err != nil {
				return false, "public:check-host.net", 0, fmt.Sprintf("公共API探测异常: %v", err)
			}
			return ok, "public:check-host.net", 0, dt
		}
		return false, "unsupported", 0, fmt.Sprintf("协议 %s 不支持经自有节点发起无凭据应用层探测，且已禁用公共API", protocol)
	}

	// 2. 筛选可用的自有健康节点 (过滤掉目标自身，避免自测自)
	var validPeers []PeerProxyCandidate
	for _, p := range peers {
		if p.Host != targetHost || p.Port != targetPort {
			validPeers = append(validPeers, p)
		}
	}

	// 3. 尝试通过自有健康节点进行探测
	if len(validPeers) > 0 && sm != nil {
		if len(validPeers) > peerConcurrency {
			validPeers = validPeers[:peerConcurrency]
		}

		type peerResult struct {
			peerName string
			ok       bool
			rtt      time.Duration
			err      error
		}

		resCh := make(chan peerResult, len(validPeers))
		var wg sync.WaitGroup

		for _, p := range validPeers {
			wg.Add(1)
			go func(candidate PeerProxyCandidate) {
				defer wg.Done()

				parsed, err := ParseLink(candidate.URL)
				if err != nil {
					resCh <- peerResult{peerName: candidate.Name, ok: false, err: err}
					return
				}

				sbCtx, sbCancel := context.WithTimeout(ctx, peerTimeout+2*time.Second)
				defer sbCancel()

				inst, err := sm.Launch(sbCtx, parsed.RawOutbound)
				if err != nil {
					resCh <- peerResult{peerName: candidate.Name, ok: false, err: err}
					return
				}
				defer inst.Close(sm)

				socksAddr := fmt.Sprintf("127.0.0.1:%d", inst.Port)
				ok, rtt, err := CheckAbroadViaProxyWithProtocol(sbCtx, socksAddr, targetHost, targetPort, protocol, peerTimeout)
				resCh <- peerResult{peerName: candidate.Name, ok: ok, rtt: rtt, err: err}
			}(p)
		}

		wg.Wait()
		close(resCh)

		var successPeers []string
		var minRTT time.Duration = time.Hour
		var anySuccess bool

		for r := range resCh {
			if r.ok {
				anySuccess = true
				successPeers = append(successPeers, r.peerName)
				if r.rtt < minRTT {
					minRTT = r.rtt
				}
			}
		}

		if anySuccess {
			source = fmt.Sprintf("peer:%s", strings.Join(successPeers, ","))
			rttMs = int(minRTT.Milliseconds())
			detail = fmt.Sprintf("自有海外节点[%s]直连成功 (RTT: %dms)", strings.Join(successPeers, ","), rttMs)
			return true, source, rttMs, detail
		}

		logger.Warnf("[%s:%d] All %d peer proxy checks failed, checking fallback...", targetHost, targetPort, len(validPeers))
	} else {
		logger.Infof("[%s:%d] No healthy peer proxies available for abroad probe", targetHost, targetPort)
	}

	// 4. 若自有节点探测未成功 (或无可用自有节点)，且允许公共 API 兜底
	if fallbackPublic || mode == "auto" {
		logger.Probe("[%s:%d] Falling back to public Check-Host.net API...", targetHost, targetPort)
		ok, dt, err := CheckAbroadPort(ctx, targetHost, targetPort)
		if err != nil {
			return false, "public:check-host.net", 0, fmt.Sprintf("公共API探测异常: %v", err)
		}
		return ok, "public:check-host.net", 0, dt
	}

	return false, "none", 0, "无可用探针且已禁用公共API"
}

// EvaluateFault 根据四维探测结果、代理协议类型与节点角色计算故障分类与诊断指引
func EvaluateFault(
	host string,
	port int,
	protocol string,
	domesticTCPOK bool,
	abroadOK bool,
	pingOK bool,
	abroadSource string,
	options ...any,
) (faultType model.FaultType, statusText string, actionType string, tip string) {
	isResi := false
	var probeErr error
	for _, opt := range options {
		switch v := opt.(type) {
		case bool:
			isResi = v
		case error:
			probeErr = v
		}
	}

	isTimeout := false
	if probeErr != nil {
		errStr := strings.ToLower(probeErr.Error())
		if strings.Contains(errStr, "timeout") || strings.Contains(errStr, "deadline exceeded") {
			isTimeout = true
		}
	}

	// 1. 住宅家宽节点专属故障模型 (对齐 Issue #33 V2Ray 标准架构，根除旧黑话，精确区分中转机离线 vs 家庭端掉线)
	// 家宽节点物理上为境外中转承接家庭端接入；严禁对家宽下发“端口被墙换端口”的自愈逻辑
	if isResi {
		if abroadOK {
			// 如果是明文 socks5，国内 TCP 能通但应用层握手会被 GFW 阻断，确属仅境外通
			// 或者国内 TCP 端口无法握手但海外连通，确属国内直连受阻
			if !domesticTCPOK || strings.HasPrefix(strings.ToLower(protocol), "socks") {
				faultType = model.FaultResidentialDirectBlocked
				statusText = "【仅境外通】国内直连受阻/需经自建专线链式中继"
				actionType = "CHAIN_VIA_TRANSIT"
				tip = fmt.Sprintf("【家宽链路特征】住宅家宽目标 %s:%d 海外链路正常(%s)，国内直连受阻。严禁更换端口（换端口无效），请通过自建专线中转（链式代理）接入使用！", host, port, abroadSource)
				return
			}
			// 若国内外 TCP 握手均成功，但应用层探测超时 (网络抖动/高延迟拥塞/家庭端未建立连接)
			if isTimeout {
				faultType = model.FaultResidentialTunnelOffline
				statusText = "【家庭端拥堵或未就绪】家宽隧道探测超时或丢包"
				actionType = "CHECK_RESIDENTIAL_DEVICE"
				tip = fmt.Sprintf("【家宽链路特征】中转服务器 %s:%d 在线且端口开放，但家庭端应用层探测超时。家宽网络通常存在高延迟、丢包或家庭设备连接未就绪。严禁更换端口，请检查家庭端设备或经专线中转！", host, port)
				return
			}
			// 若错误为连接被拒、重置、管道破裂或 EOF (中转端口开放但家庭端反向隧道未就绪或断开)
			if probeErr != nil {
				errLower := strings.ToLower(probeErr.Error())
				if strings.Contains(errLower, "connection refused") ||
					strings.Contains(errLower, "connection reset") ||
					strings.Contains(errLower, "broken pipe") ||
					strings.Contains(errLower, "eof") ||
					strings.Contains(errLower, "socks server failure") ||
					strings.Contains(errLower, "socks failure") {
					faultType = model.FaultResidentialTunnelOffline
					statusText = "【家庭端未就绪或断开】家宽反向隧道未建立或连接被拒"
					actionType = "CHECK_RESIDENTIAL_DEVICE"
					tip = fmt.Sprintf("【家宽链路特征】中转服务器 %s:%d 在线且端口开放，但家庭端反向隧道未建立或连接被拒(%v)。严禁更换端口，请检查家庭端设备反向连接状态！", host, port, probeErr)
					return
				}
				// 针对家宽节点：若非明确 TLS/Reality 密钥证书失败，中转机端口可达下的所有代理失败均归因于家庭端隧道异常 (防止隧道抖动误判换端口或核验密钥)
				if !strings.Contains(errLower, "reality verification failed") && !strings.Contains(errLower, "handshake failure") && !strings.Contains(errLower, "bad certificate") {
					faultType = model.FaultResidentialTunnelOffline
					statusText = "【家庭端未就绪或断开】家宽反向隧道未建立或连接被拒"
					actionType = "CHECK_RESIDENTIAL_DEVICE"
					tip = fmt.Sprintf("【家宽链路特征】中转服务器 %s:%d 在线且端口开放，但家庭端反向隧道未建立或连接被拒(%v)。严禁更换端口，请检查家庭端设备反向连接状态！", host, port, probeErr)
					return
				}
			}
			// 若非超时且为加密协议 (VLESS/Reality 等)，且国内外 TCP 握手均成功，流转至下方通用协议握手诊断 (如 Reality 公钥/ShortID 校验失败)
		} else if !abroadOK && !domesticTCPOK {
			if pingOK {
				// 中转宿主机 Ping 通，但国内外端口均无响应 -> 家庭设备离线或连接中断
				faultType = model.FaultResidentialTunnelOffline
				statusText = "【家庭端掉线】家庭设备离线或连接中断"
				actionType = "CHECK_RESIDENTIAL_DEVICE"
				tip = fmt.Sprintf("【家庭端离线】中转服务器 %s 在线(Ping通)，但端口 %d 全球无响应。通常为家庭端设备断电、光猫重拨或本地客户端连接中断，严禁换端口，请检查家庭端设备！", host, port)
			} else {
				// 中转宿主机连 Ping 都不通 -> 中转服务器离线
				faultType = model.FaultTransitRelayDown
				statusText = "【中转离线】家宽中转服务器宕机或网络中断"
				actionType = "CHECK_TRANSIT_SERVER"
				tip = fmt.Sprintf("【中转服务器宕机】家宽中转服务器 %s 全球丢包不可达，请检查中转服务器或机房网络！", host)
			}
			return
		} else {
			faultType = model.FaultResidentialTunnelOffline
			statusText = "【家庭端异常】家庭设备或链路异常"
			actionType = "CHECK_RESIDENTIAL_DEVICE"
			tip = fmt.Sprintf("目标 %s:%d 状态异常，请核查家庭端设备与网络状态。", host, port)
			return
		}
	}

	// 2. 协议认证失败与网络超时判断 (自建专线/VPS线路机：境内外TCP端口握手均畅通，但应用层握手未通过)
	if domesticTCPOK && abroadOK {
		if isTimeout {
			faultType = model.FaultNetworkCongestion
			statusText = "【网络拥塞超时】国内外TCP连通但应用层请求超时"
			actionType = "CHECK_NETWORK_ROUTING"
			tip = fmt.Sprintf("【网络拥塞】目标 %s:%d 在境内与海外(%s)均能成功建立TCP握手，但应用层探测超时。通常为国际链路拥堵、丢包或回程路由劣化，非凭据配置错误，请勿盲目修改凭据或端口！", host, port, abroadSource)
			return
		}

		faultType = model.FaultProtocolMismatch
		switch strings.ToLower(protocol) {
		case "socks", "socks5":
			statusText = "【认证失败】SOCKS5账号密码错误或服务器设置了源IP白名单"
			actionType = "CHECK_SOCKS_AUTH_OR_WHITELIST"
			tip = fmt.Sprintf("【非被墙】目标 %s:%d 在境内与海外(%s)均能成功建立TCP握手，但SOCKS5代理握手失败。端口未被墙，通常为SOCKS5用户名密码不匹配，或服务器配置了源IP白名单限制！", host, port, abroadSource)
		case "vless-ws", "vmess-ws", "vless-ws-tls", "vmess-ws-tls":
			statusText = "【配置错误】WebSocket路径(path)、Host反代域名或UUID不匹配"
			actionType = "CHECK_WS_PATH_OR_UUID"
			tip = fmt.Sprintf("【非被墙】目标 %s:%d 在境内与海外(%s)均能成功建立TCP握手，但WebSocket握手失败。端口未被墙，通常是WS Path路径错误、反代Host未匹配或UUID与服务端不符！", host, port, abroadSource)
		case "vless", "vless-reality":
			statusText = "【配置错误】Reality公钥(pbk)、ShortID校验失败或缺少flow参数"
			actionType = "CHECK_REALITY_KEYS"
			tip = fmt.Sprintf("【非被墙】目标 %s:%d 在境内与海外(%s)均能成功建立TCP握手，但sing-box代理协商失败(reality verification failed)。说明端口未被墙，机器好着，纯属客户端配置的Reality公钥(pbk)、ShortID与服务端不一致，或未匹配flow参数！", host, port, abroadSource)
		case "shadowsocks", "ss":
			statusText = "【配置错误】Shadowsocks密码或加密算法不匹配"
			actionType = "CHECK_SS_PASSWORD"
			tip = fmt.Sprintf("【非被墙】目标 %s:%d 在境内与海外(%s)均能成功建立TCP握手，但Shadowsocks代理握手失败，请核对密码与加密算法！", host, port, abroadSource)
		default:
			protoUpper := strings.ToUpper(protocol)
			if protoUpper == "" {
				protoUpper = "代理"
			}
			statusText = fmt.Sprintf("【配置错误】%s 协议握手或认证失败", protoUpper)
			actionType = "CHECK_PROXY_CREDENTIALS"
			tip = fmt.Sprintf("【非被墙】目标 %s:%d 在境内与海外(%s)均能成功建立TCP握手，但代理握手失败，请核对凭据配置！", host, port, abroadSource)
		}
		return
	}

	// 3. 自建 VPS 基础设施被墙与离线诊断模型
	if abroadOK && !domesticTCPOK {
		// 海外通、国内TCP不通 -> 确认为 GFW 拦截
		if pingOK {
			faultType = model.FaultPortBlocked
			statusText = fmt.Sprintf("%d端口被墙", port)
			actionType = "AI_CHANGE_PORT"
			tip = fmt.Sprintf("【%d端口被墙】海外探针(%s)正常连通且国内可Ping通，VPS与sing-box正常在线，仅%d端口被GFW拦截封锁。可指示AI直接登录服务器更换端口。", port, abroadSource, port)
		} else {
			faultType = model.FaultIPBlocked
			statusText = "IP被墙"
			actionType = "CHANGE_IP_OR_CDN"
			tip = fmt.Sprintf("【IP被墙】海外探针(%s)可正常握手，但国内全黑洞丢包，机器与服务完好，需更换IP或配置CDN反代救活。", abroadSource)
		}
	} else if !abroadOK && domesticTCPOK {
		// 国内通、海外探针不通 -> 并非机子关机或软件崩溃！机器正常监听
		faultType = model.FaultNetworkCongestion
		statusText = "【境外阻断或单向异常】国内TCP连通但境外探测不可达"
		actionType = "CHECK_NETWORK_ROUTING"
		tip = fmt.Sprintf("【境外路由/探针异常】目标 %s:%d 在境内可正常建立TCP握手，说明机器在线且代理软件正常监听；但境外探针(%s)连接失败。通常为境外上游路由故障、探针源受限或机房上联海外阻断，严禁误判为关机或盲目重启！", host, port, abroadSource)
	} else if pingOK {
		// 海外也不通、国内也不通，但国内能 Ping 通 -> VPS 在线，但端口未开放或代理进程崩溃
		faultType = model.FaultMachineDown
		statusText = "【服务未运行】主机在线(Ping通)但端口无响应/进程异常"
		actionType = "CHECK_PROXY_PROCESS"
		tip = fmt.Sprintf("【服务未运行】目标主机 %s 在线(Ping通)，但端口 %d 全球海外(%s)与国内均无法连接。VPS未关机且网络可达，通常为代理进程(sing-box/xray)未启动、异常崩溃或监听端口不匹配，请登录主机检查进程！", host, port, abroadSource)
	} else {
		// 海外也不通、国内也不通、Ping 也不通 -> 真正离线
		faultType = model.FaultMachineDown
		statusText = "【离线】机子关机/软件崩溃/线路中断"
		actionType = "CHECK_SERVER_AND_PROCESS"
		tip = fmt.Sprintf("【真正离线】全球海外探针(%s)与国内均无法连接该端口，且国内Ping不可达。非GFW封锁，换端口无效！请单独排查：1. VPS是否关机或欠费；2. 机房宿主断网；3. 网络上游中断。", abroadSource)
	}
	return
}

// DiagnoseNode 深度故障诊断：严格切分「协议认证错误」、「端口被墙」、「IP被墙」、「真正离线」与「家宽穿透模型」
func DiagnoseNode(
	ctx context.Context,
	host string,
	port int,
	protocol string,
	domesticProxyReachable bool,
	sm *SandboxManager,
	peers []PeerProxyCandidate,
	cfg *config.Config,
	options ...any,
) *model.DiagnosticInfo {
	isResi := false
	var probeErr error
	for _, opt := range options {
		switch v := opt.(type) {
		case bool:
			isResi = v
		case error:
			probeErr = v
		}
	}

	diag := &model.DiagnosticInfo{
		TargetIP:          host,
		TargetPort:        port,
		DomesticReachable: domesticProxyReachable,
	}

	logger.Probe("[%s:%d] Starting deep diagnosis (Tiered Abroad Probe + Domestic TCP + Domestic Ping)...", host, port)

	// 1. 境外探针 (自有节点优先 -> 公共 Check-Host 兜底)
	abroadOK, abroadSource, abroadRTT, abroadDetail := CheckAbroadTieredWithProtocol(ctx, sm, peers, host, port, protocol, cfg)
	diag.AbroadReachable = abroadOK
	diag.AbroadSource = abroadSource
	diag.AbroadRTTMs = abroadRTT
	logger.Probe("[%s:%d] Abroad probe result: reachable=%v [source: %s, rtt: %dms] (%s)",
		host, port, abroadOK, abroadSource, abroadRTT, abroadDetail)

	// 2. 境内本地 TCP 连通测试
	domesticTCPOK := CheckDomesticTCPContext(ctx, host, port)
	diag.DomesticReachable = domesticTCPOK
	logger.Probe("[%s:%d] Domestic TCP connect result: open=%v", host, port, domesticTCPOK)

	// 3. 境内 ICMP Ping
	pingOK := CheckDomesticPingContext(ctx, host)
	diag.DomesticPing = pingOK
	logger.Probe("[%s] Domestic ping result: pingable=%v", host, pingOK)

	// 4. 严格四维判定矩阵 (包含住宅家宽角色感知与探测错误归因)
	diag.FaultType, diag.StatusText, diag.ActionType, diag.TroubleshootTip = EvaluateFault(
		host, port, protocol, domesticTCPOK, abroadOK, pingOK, abroadSource, isResi, probeErr,
	)

	logger.Probe("[%s:%d] Final diagnosis: %s (Action: %s)", host, port, diag.StatusText, diag.ActionType)
	return diag
}
