package api

import (
	"strings"
	"testing"
)

const sampleConfig = `# vpn-probe 配置文件
monitor:
  nodes:
    - name: "HK-HKG3-NAT"
      url: "vless://uuid-a@216.236.60.76:25562?security=reality&sid=0e5b1408#HK-HKG3-NAT"
      is_self: true
      vps_id: "10674"
      public_port: 25562
      private_port: 30021

    - name: "HK-HKG3-NAT-919"
      url: "vless://uuid-b@216.236.60.76:58640?security=reality&sid=3df48fb4#HK-HKG3-NAT-919"
      is_self: true
      vps_id: "10919"
      public_port: 58640
      private_port: 8443
`

func TestReplaceNodePortOnlyTouchesTargetNode(t *testing.T) {
	out, err := replaceNodePortInConfig(sampleConfig, "HK-HKG3-NAT-919", 58640, 25562)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if !strings.Contains(out, "uuid-b@216.236.60.76:25562?") {
		t.Fatal("target node port was not rewritten")
	}
	if !strings.Contains(out, "uuid-a@216.236.60.76:25562?") {
		t.Fatal("sibling node must stay untouched")
	}
	// 注释与其它字段必须原样保留（用 yaml.Marshal 重写会全丢）
	if !strings.Contains(out, "# vpn-probe 配置文件") || !strings.Contains(out, "private_port: 8443") {
		t.Fatal("comments / unrelated fields must be preserved")
	}
	if strings.Count(out, "\n") != strings.Count(sampleConfig, "\n") {
		t.Fatal("line count must not change")
	}
}

func TestReplaceNodePortRejectsMissingNode(t *testing.T) {
	if _, err := replaceNodePortInConfig(sampleConfig, "NOT-EXIST", 1234, 5678); err == nil {
		t.Fatal("expected error for unknown node")
	}
}

func TestReplaceNodePortRejectsWrongOldPort(t *testing.T) {
	// 端口对不上时绝不能"顺手"改：宁可报错
	if _, err := replaceNodePortInConfig(sampleConfig, "HK-HKG3-NAT-919", 1111, 2222); err == nil {
		t.Fatal("expected error when old port does not match")
	}
}

func TestNodePortFromURL(t *testing.T) {
	if got := nodePortFromURL("vless://u@1.2.3.4:58640?x=1#n"); got != 58640 {
		t.Fatalf("got %d", got)
	}
	if got := nodePortFromURL("not-a-url"); got != 0 {
		t.Fatalf("invalid url must yield 0, got %d", got)
	}
}
