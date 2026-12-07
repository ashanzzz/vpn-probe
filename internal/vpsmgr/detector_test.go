package vpsmgr

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"encoding/pem"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"golang.org/x/crypto/curve25519"
	"golang.org/x/crypto/ssh"
)

func TestBuildSSHClientConfig_KeysAndErrors(t *testing.T) {
	_, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatalf("generate ed25519 key: %v", err)
	}
	block, err := ssh.MarshalPrivateKey(priv, "")
	if err != nil {
		t.Fatalf("marshal private key: %v", err)
	}
	pemBytes := pem.EncodeToMemory(block)

	// 1. 直接传 PEM 字符串
	cfg, addr, err := buildSSHClientConfig(&VPSInstance{
		IP:      "10.0.0.2",
		SSHPort: 2222,
		SSHUser: "ops",
		SSHKey:  string(pemBytes),
	})
	if err != nil {
		t.Fatalf("inline PEM SSHKey failed: %v", err)
	}
	if addr != "10.0.0.2:2222" || cfg.User != "ops" || len(cfg.Auth) != 1 {
		t.Fatalf("unexpected ssh client config: user=%q addr=%q auths=%d", cfg.User, addr, len(cfg.Auth))
	}

	// 2. 传私钥文件路径 + 兜底默认端口/用户
	keyFile := filepath.Join(t.TempDir(), "id_ed25519")
	if err := os.WriteFile(keyFile, pemBytes, 0600); err != nil {
		t.Fatal(err)
	}
	cfg2, addr2, err := buildSSHClientConfig(&VPSInstance{
		IP:          "10.0.0.3",
		SSHKey:      keyFile,
		SSHPassword: "fallback-pw",
	})
	if err != nil {
		t.Fatalf("file path SSHKey failed: %v", err)
	}
	if addr2 != "10.0.0.3:22" || cfg2.User != "root" || len(cfg2.Auth) != 3 {
		t.Fatalf("unexpected file-key config: user=%q addr=%q auths=%d", cfg2.User, addr2, len(cfg2.Auth))
	}

	// 3. 缺失认证或不存在的 key 文件必须显式报错
	if _, _, err := buildSSHClientConfig(&VPSInstance{IP: "10.0.0.4"}); err == nil {
		t.Fatalf("expected error when both ssh_key and ssh_password are empty")
	}
	if _, _, err := buildSSHClientConfig(&VPSInstance{IP: "10.0.0.4", SSHKey: "/nonexistent/id_key"}); err == nil {
		t.Fatalf("expected error when ssh_key file does not exist")
	}
}

func TestDeriveRealityPublicKey_Curve25519(t *testing.T) {
	priv := make([]byte, curve25519.ScalarSize)
	if _, err := rand.Read(priv); err != nil {
		t.Fatal(err)
	}
	wantPub, err := curve25519.X25519(priv, curve25519.Basepoint)
	if err != nil {
		t.Fatal(err)
	}
	want := base64.RawURLEncoding.EncodeToString(wantPub)

	for _, encoded := range []string{
		base64.RawURLEncoding.EncodeToString(priv),
		base64.URLEncoding.EncodeToString(priv),
		base64.RawStdEncoding.EncodeToString(priv),
		base64.StdEncoding.EncodeToString(priv),
	} {
		if got := deriveRealityPublicKey(encoded); got != want {
			t.Fatalf("deriveRealityPublicKey(%q) = %q, want %q", encoded, got, want)
		}
	}

	if got := deriveRealityPublicKey(""); got != "" {
		t.Fatalf("expected empty output for empty key, got %q", got)
	}
	if got := deriveRealityPublicKey("not-a-valid-32-byte-key"); got != "" {
		t.Fatalf("expected empty output for invalid key, got %q", got)
	}
}

func TestParseExtractedProxies_AllEnginesAndFPIOS(t *testing.T) {
	priv := make([]byte, curve25519.ScalarSize)
	for i := range priv {
		priv[i] = byte(i + 1)
	}
	privB64 := base64.RawURLEncoding.EncodeToString(priv)
	wantPub := deriveRealityPublicKey(privB64)

	// 1. sing-box: 忽略 loopback，缺失 public_key 时根据 private_key 推导，short_id 兼容切片与字符串
	sbCfg := `{
		"inbounds": [
			{"type": "socks", "tag": "local-socks", "listen": "127.0.0.1", "listen_port": 1080},
			{
				"type": "vless",
				"tag": "vless-reality",
				"listen": "::",
				"listen_port": 30021,
				"users": [{"uuid": "11111111-1111-1111-1111-111111111111", "flow": "xtls-rprx-vision"}],
				"tls": {
					"enabled": true,
					"server_name": "aws.amazon.com",
					"reality": {
						"enabled": true,
						"private_key": "` + privB64 + `",
						"short_id": ["ab12cd"]
					}
				}
			}
		]
	}`
	sbProxies := parseSingBoxExtractedProxies(sbCfg)
	if len(sbProxies) != 1 {
		t.Fatalf("expected 1 sing-box proxy (loopback skipped), got %d", len(sbProxies))
	}
	if sbProxies[0].PublicKey != wantPub || sbProxies[0].ShortID != "ab12cd" || sbProxies[0].SNI != "aws.amazon.com" {
		t.Fatalf("unexpected sing-box proxy: %+v", sbProxies[0])
	}
	link := buildExtractedProxyLink(sbProxies[0], "198.51.100.10", 25562, "HKG-NAT")
	u, err := url.Parse(link)
	if err != nil {
		t.Fatalf("parse generated link %q: %v", link, err)
	}
	if u.Query().Get("fp") != "ios" {
		t.Fatalf("reality link MUST enforce fp=ios, got %q (%s)", u.Query().Get("fp"), link)
	}
	if u.Query().Get("pbk") != wantPub || u.Query().Get("sid") != "ab12cd" {
		t.Fatalf("missing pbk/sid in link: %s", link)
	}

	// 2. 3x-ui JSON & 管道行两种输出，跳过 enable=0
	xuiJSON := `[
		{"id":1,"port":443,"protocol":"vless","enable":1,"remark":"jp-reality",
		 "settings":"{\"clients\":[{\"id\":\"22222222-2222-2222-2222-222222222222\",\"flow\":\"xtls-rprx-vision\"}]}",
		 "stream_settings":"{\"network\":\"tcp\",\"security\":\"reality\",\"realitySettings\":{\"serverNames\":[\"itunes.apple.com\"],\"shortIds\":[\"ff01\"],\"settings\":{\"publicKey\":\"PUBKEY_XUI\"}}}"},
		{"id":2,"port":8443,"protocol":"vless","enable":0,"remark":"disabled","settings":"{}","stream_settings":"{}"}
	]`
	xuiProxies := parse3xUIExtractedProxies(xuiJSON)
	if len(xuiProxies) != 1 || xuiProxies[0].Port != 443 || xuiProxies[0].PublicKey != "PUBKEY_XUI" {
		t.Fatalf("unexpected 3x-ui json parse result: %+v", xuiProxies)
	}

	// 3. xray inbound
	xrayCfg := `{
		"inbounds": [
			{
				"listen": "0.0.0.0",
				"port": 50001,
				"protocol": "vless",
				"tag": "xray-ws",
				"settings": {"clients": [{"id": "33333333-3333-3333-3333-333333333333"}]},
				"streamSettings": {"network": "ws", "security": "tls", "tlsSettings": {"serverName": "cdn.example.com"}, "wsSettings": {"path": "/ws"}}
			}
		]
	}`
	xrayProxies := parseXrayExtractedProxies(xrayCfg)
	if len(xrayProxies) != 1 || xrayProxies[0].Network != "ws" || xrayProxies[0].Path != "/ws" {
		t.Fatalf("unexpected xray parse result: %+v", xrayProxies)
	}
}

func TestDetector_InspectVPS_HubProxiesFallbackAndLazyCatNAT(t *testing.T) {
	// 模拟 :3338 Hub：返回 NAT 映射（私网 30021 -> 公网 25562，私网 40000 无映射）与 /api/instances/{id}/proxies
	// Hub 故意返回一个带 fp=chrome 的旧链接，验证 vpn-probe 重新规范化为 fp=ios 且丢弃未映射公网端口的私网节点
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.URL.Path == "/api/auth/login":
			_ = json.NewEncoder(w).Encode(map[string]string{"token": "tok-1"})
		case r.URL.Path == "/api/lazycat/ports":
			_ = json.NewEncoder(w).Encode(HubPortsResponse{
				PortLimit: 5,
				PortCount: 1,
				Ports: []HubPortMapping{
					{ID: 1, Protocol: "tcp", PrivatePort: 30021, PublicPort: 25562},
				},
			})
		case r.URL.Path == "/api/instances/10674/proxies":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"instance_id": "10674",
				"proxies": []ExtractedProxy{
					{
						Port:      30021,
						Protocol:  "vless",
						Security:  "reality",
						Network:   "tcp",
						SNI:       "aws.amazon.com",
						UUID:      "aaaaaaaa-aaaa-aaaa-aaaa-aaaaaaaaaaaa",
						PublicKey: "REALITY_PBK_XYZ",
						ShortID:   "a1b2",
						Flow:      "xtls-rprx-vision",
						Link:      "vless://aaaaaaaa-aaaa-aaaa-aaaa-aaaaaaaaaaaa@216.236.60.76:25562?fp=chrome&security=reality",
					},
					{
						Port:      40000, // 懒猫云未映射公网端口
						Protocol:  "vless",
						Security:  "reality",
						Network:   "tcp",
						SNI:       "aws.amazon.com",
						UUID:      "bbbbbbbb-bbbb-bbbb-bbbb-bbbbbbbbbbbb",
						PublicKey: "UNMAPPED_PBK",
					},
				},
			})
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	det := NewDetector(nil)
	det.SetHubClient(NewHubClient(srv.URL, "admin", "secret"))
	det.SetHubExecutor(func(ctx context.Context, instanceID, cmd string, timeout time.Duration) (string, error) {
		switch {
		case strings.Contains(cmd, "docker ps"):
			return "/usr/local/bin/sing-box\nss-tulpn LISTEN 0 128 *:30021 *:*\n", nil
		case strings.Contains(cmd, "sing-box version"):
			return "sing-box version 1.14.6\n", nil
		case strings.Contains(cmd, "rc-service sing-box status"):
			return " * status: started\n", nil
		case strings.Contains(cmd, "=== SB_CFG ==="):
			// 模拟远端配置文件读取为空，触发 :3338 /api/instances/{id}/proxies 结构化回退抽取
			return "=== SB_CFG ===\n", nil
		default:
			return "", nil
		}
	})

	info := det.InspectVPS(context.Background(), &VPSInstance{
		ID:         "10674",
		Name:       "HKG-3 0.1折",
		IP:         "216.236.60.76",
		ProviderID: "lazycat",
		Category:   "固定出口",
		IsNAT:      true,
		ExecMode:   "hub",
	})
	if info.Status != "running" || info.SoftwareType != "sing-box" {
		t.Fatalf("unexpected info status=%q type=%q err=%q", info.Status, info.SoftwareType, info.ErrorMessage)
	}
	if !strings.Contains(info.VLESSUrl, ":25562") {
		t.Fatalf("expected mapped public port 25562 in VLESSUrl, got %q", info.VLESSUrl)
	}
	if !strings.Contains(info.VLESSUrl, "fp=ios") || strings.Contains(info.VLESSUrl, "fp=chrome") {
		t.Fatalf("extracted Reality link MUST enforce fp=ios (not chrome), got %q", info.VLESSUrl)
	}
	// 确认未映射的 40000 绝不能生成不可达私网链接
	for _, px := range info.Proxies {
		if px.Port == 40000 && px.Link != "" {
			t.Fatalf("unmapped LazyCat private port 40000 must not emit link, got %q", px.Link)
		}
	}
}

func TestSplitConfigSections_HandlesMissingTrailingNewline(t *testing.T) {
	raw := "=== SB_CFG ===\n{\"inbounds\":[{\"type\":\"vless\",\"listen\":\"::\",\"listen_port\":36564,\"users\":[{\"uuid\":\"11111111-1111-1111-1111-111111111111\"}]}]}=== XUI_DB ===\n[]"
	sections := splitConfigSections(raw)
	if len(sections["SB_CFG"]) != 1 || len(sections["XUI_DB"]) != 1 {
		t.Fatalf("expected 1 SB_CFG and 1 XUI_DB block, got %+v", sections)
	}
	proxies := parseSingBoxExtractedProxies(sections["SB_CFG"][0])
	if len(proxies) != 1 || proxies[0].Port != 36564 {
		t.Fatalf("expected port 36564 from SB_CFG, got %+v", proxies)
	}
}
