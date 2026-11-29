package vpsmgr

import (
	"strings"
	"testing"
)

// Alpine/musl 机器绝不能走 deb-install.sh：那会装上 glibc 动态链接版本，
// 内核报 "not found"，服务直接崩溃（HKG-3 已实际踩过）。
func TestNativeUpdateScript_AlpineUsesStaticTarball(t *testing.T) {
	s := NativeUpdateScript("1.12.0", "amd64", 30021)
	if strings.Contains(s, "deb-install.sh") {
		t.Fatal("must never use deb-install.sh on musl hosts")
	}
	for _, want := range []string{
		`sing-box-${VERSION}-linux-${ARCH}.tar.gz`,
		`VERSION="1.12.0"`,
		`ARCH="amd64"`,
		`"$NEW" check -c /etc/sing-box/config.json`,
		"rc-service sing-box restart",
		"sing-box.prev",
		"UPDATED_OK",
	} {
		if !strings.Contains(s, want) {
			t.Errorf("script missing %q\n%s", want, s)
		}
	}
}

func TestNormalizeArch(t *testing.T) {
	cases := map[string]string{"x86_64": "amd64", "aarch64": "arm64", "armv7l": "armv7"}
	for in, want := range cases {
		if got := normalizeArch(in); got != want {
			t.Errorf("normalizeArch(%q)=%q want %q", in, got, want)
		}
	}
}

func TestRestartCommandFor_PrefersOpenRCOnAlpine(t *testing.T) {
	if got := restartCommandFor("openrc", "sing-box"); !strings.Contains(got, "rc-service sing-box restart") {
		t.Fatalf("got %q", got)
	}
	if got := restartCommandFor("systemd", "sing-box"); !strings.Contains(got, "systemctl restart sing-box") {
		t.Fatalf("got %q", got)
	}
}

// 修复动作必须只换二进制：脚本里不允许出现任何重写 config.json 的行为。
func TestRepairScript_DoesNotTouchConfig(t *testing.T) {
	s := NativeUpdateScript("1.11.15", "amd64", 25562)
	for _, forbidden := range []string{"> /etc/sing-box/config.json", "cat > /etc/sing-box", "cp /etc/sing-box"} {
		if strings.Contains(s, forbidden) {
			t.Fatalf("repair script must not rewrite config, found %q", forbidden)
		}
	}
}
