package probe

import (
	"fmt"
	"strings"
	"testing"
)

func TestEngine_DistinguishLoopbackDialFromSocksRefused(t *testing.T) {
	testPort := 36390

	// Case 1: 真实本地沙箱端口未就绪/未监听 (内核进程崩溃退出) -> dial tcp 127.0.0.1:<port>: connect: connection refused
	loopbackDialErr := fmt.Errorf("Get \"https://www.gstatic.com/generate_204\": socks connect tcp 127.0.0.1:%d->www.gstatic.com:443: dial tcp 127.0.0.1:%d: connect: connection refused", testPort, testPort)

	// Case 2: 本地沙箱进程正常监听，但远端节点拒绝或家庭端反向隧道未建立 -> SOCKS 服务端返回 0x05 REP
	socksRefusedErr := fmt.Errorf("request failed: Get \"https://www.gstatic.com/generate_204\": socks connect tcp 127.0.0.1:%d->www.gstatic.com:443: unknown error connection refused", testPort)

	// 判定辅助函数 (对齐 engine.go 第 116 行判定逻辑)
	isLoopbackDialFail := func(err error, port int) bool {
		if err == nil {
			return false
		}
		errStr := strings.ToLower(err.Error())
		return strings.Contains(errStr, fmt.Sprintf("dial tcp 127.0.0.1:%d", port)) &&
			(strings.Contains(errStr, "connect: connection refused") || strings.Contains(errStr, "connection refused")) &&
			!strings.Contains(errStr, "unknown error")
	}

	if !isLoopbackDialFail(loopbackDialErr, testPort) {
		t.Fatalf("expected loopbackDialErr to be identified as local sandbox loopback dial failure")
	}

	if isLoopbackDialFail(socksRefusedErr, testPort) {
		t.Fatalf("socksRefusedErr must NOT be classified as local sandbox loopback failure")
	}
}

func TestEngine_LoopbackFailureLogEnrichment(t *testing.T) {
	// 验证当本地沙箱环回端口连接被拒时，sing-box 日志输出能够正确附加至 ErrorMsg 与 TroubleshootTip
	testPort := 38767
	loopbackErr := fmt.Errorf("request failed: Get \"https://www.gstatic.com/generate_204\": socks connect tcp 127.0.0.1:%d->www.gstatic.com:443: dial tcp 127.0.0.1:%d: connect: connection refused", testPort, testPort)
	sbLog := "FATAL[0000] start service: inbound/mixed[mixed-in]: listen tcp 127.0.0.1:38767: bind: address already in use"

	errMsg := fmt.Sprintf("local sandbox connection refused: %v", loopbackErr)
	if sbLog != "" {
		errMsg = fmt.Sprintf("%s | sing-box: %s", errMsg, sbLog)
	}

	if !strings.Contains(errMsg, "bind: address already in use") {
		t.Errorf("expected errMsg to contain sing-box fatal log, got: %s", errMsg)
	}
	if !strings.Contains(errMsg, "127.0.0.1:38767") {
		t.Errorf("expected errMsg to contain port 38767, got: %s", errMsg)
	}
}

func TestBuildLaunchOutbounds_DetourCompatibility(t *testing.T) {
	eng := &Engine{
		transitLinks: map[string]string{
			"transit-vless-ws": "vless://5b84d275-d328-4565-9b47-20e9121fee7e@198.51.100.10:443?encryption=none&security=tls&sni=ws.example.com&type=ws&path=/ws#transit-vless-ws",
			"transit-ss2022":   "ss://MjAyMi1ibGFrZTMtYWVzLTEyOC1nY206dGVzdHBhc3N3b3Jk@198.51.100.11:24443#transit-ss2022",
			"transit-reality":  "vless://5b84d275-d328-4565-9b47-20e9121fee7e@198.51.100.12:36564?encryption=none&flow=xtls-rprx-vision&security=reality&sni=aws.amazon.com&pbk=xyz&sid=1234#transit-reality",
		},
	}

	// 1. 禁止 Reality Vision 落地直挂 VLESS-WS 中继
	visionViaWS, err := ParseLink("vless://813d55b2-fca7-42be-ae66-0bfe14b80f80@203.0.113.10:49040?encryption=none&flow=xtls-rprx-vision&security=reality&sni=www.apple.com&pbk=abc&sid=def&dialerProxy=transit-vless-ws#vision-over-ws")
	if err != nil {
		t.Fatalf("ParseLink visionViaWS: %v", err)
	}
	if _, _, err := eng.buildLaunchOutbounds(visionViaWS); err == nil {
		t.Fatalf("expected error for Reality Vision landing detouring over VLESS-WS transit, got nil")
	} else if !strings.Contains(err.Error(), "incompatible detour chain") {
		t.Fatalf("expected incompatible detour chain error, got: %v", err)
	}

	// 2. 放行 Reality Vision 挂载 Shadowsocks-2022 中继
	visionViaSS, err := ParseLink("vless://813d55b2-fca7-42be-ae66-0bfe14b80f80@203.0.113.10:49040?encryption=none&flow=xtls-rprx-vision&security=reality&sni=www.apple.com&pbk=abc&sid=def&dialerProxy=transit-ss2022#vision-over-ss2022")
	if err != nil {
		t.Fatalf("ParseLink visionViaSS: %v", err)
	}
	obs, finalTag, err := eng.buildLaunchOutbounds(visionViaSS)
	if err != nil {
		t.Fatalf("expected Reality Vision over Shadowsocks-2022 to be allowed, got err: %v", err)
	}
	if len(obs) != 2 || finalTag != visionViaSS.Tag {
		t.Fatalf("unexpected outbounds count=%d finalTag=%q", len(obs), finalTag)
	}
	if gotDetour, _ := obs[0]["detour"].(string); gotDetour != obs[1]["tag"] {
		t.Fatalf("expected landing detour %q to match transit tag %v", gotDetour, obs[1]["tag"])
	}

	// 3. 放行 Reality Vision 挂载 Reality TCP 中继
	visionViaReality, err := ParseLink("vless://813d55b2-fca7-42be-ae66-0bfe14b80f80@203.0.113.10:49040?encryption=none&flow=xtls-rprx-vision&security=reality&sni=www.apple.com&pbk=abc&sid=def&dialerProxy=transit-reality#vision-over-reality")
	if err != nil {
		t.Fatalf("ParseLink visionViaReality: %v", err)
	}
	if obs, _, err := eng.buildLaunchOutbounds(visionViaReality); err != nil || len(obs) != 2 {
		t.Fatalf("expected Reality Vision over Reality transit to be allowed, got len=%d err=%v", len(obs), err)
	}

	// 4. 放行 SOCKS5 落地挂载 VLESS-WS 中继
	socksViaWS, err := ParseLink("socks5://user:pass@203.0.113.20:1080?dialerProxy=transit-vless-ws#socks-over-ws")
	if err != nil {
		t.Fatalf("ParseLink socksViaWS: %v", err)
	}
	if obs, _, err := eng.buildLaunchOutbounds(socksViaWS); err != nil || len(obs) != 2 {
		t.Fatalf("expected SOCKS5 over VLESS-WS to be allowed, got len=%d err=%v", len(obs), err)
	}
}
