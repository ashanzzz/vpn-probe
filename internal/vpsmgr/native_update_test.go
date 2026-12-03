package vpsmgr

import (
	"context"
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
		`sing-box-${VERSION}-linux-${ARCH}-musl.tar.gz`,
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

// Alpine 主机上的 native 升级必须落到静态 tarball 脚本，而不是 deb-install.sh。
func TestUpdateSoftware_OpenRCUsesStaticTarball(t *testing.T) {
	m := NewManager(nil, nil, "")
	var cmds []string
	det := NewDetector(nil)
	det.SetSSHRunner(func(inst *VPSInstance, cmd string) (string, error) {
		cmds = append(cmds, cmd)
		switch {
		case strings.Contains(cmd, "docker ps"):
			return "/usr/bin/sing-box\n", nil
		case strings.Contains(cmd, "echo INIT="):
			return "INIT=openrc\nARCH=x86_64\nOS=alpine\n", nil
		case strings.Contains(cmd, "sing-box version"):
			return "sing-box version 1.12.3\n", nil
		case strings.Contains(cmd, "rc-service sing-box status"):
			return " * status: started\n", nil
		}
		return "", nil
	})
	m.SetDetectorForTest(det)
	m.SetInstancesForTest([]*VPSInstance{{ID: "10674", Name: "HKG", IP: "216.236.60.76", ProviderID: "acck", SSHPort: 22}})

	if _, err := m.UpdateSoftware(context.Background(), "10674"); err != nil {
		t.Fatalf("update failed: %v", err)
	}
	var script string
	for _, c := range cmds {
		if strings.Contains(c, "sing-box.prev") {
			script = c
		}
		if strings.Contains(c, "deb-install.sh") {
			t.Fatalf("deb-install.sh must never run on Alpine: %s", c)
		}
	}
	if script == "" {
		t.Fatalf("static tarball update script was not executed, cmds=%v", cmds)
	}
	if !strings.Contains(script, "rc-service sing-box restart") {
		t.Fatalf("Alpine update must restart via OpenRC: %s", script)
	}
}

func TestVersionFromReleaseURL(t *testing.T) {
	cases := map[string]string{
		"https://github.com/SagerNet/sing-box/releases/tag/v1.12.8":  "1.12.8",
		"https://github.com/SagerNet/sing-box/releases/tag/v1.11.15": "1.11.15",
		"https://github.com/SagerNet/sing-box/releases":              "",
	}
	for in, want := range cases {
		if got := versionFromReleaseURL(in); got != want {
			t.Errorf("versionFromReleaseURL(%q)=%q want %q", in, got, want)
		}
	}
}

func TestNativeUpdateScriptWithInit_SystemdAndZeroPort(t *testing.T) {
	s := NativeUpdateScriptWithInit("1.14.6", "amd64", "systemd", 0)
	for _, want := range []string{
		`PORT="0"`,
		`sing-box-${VERSION}-linux-${ARCH}-musl.tar.gz`,
		"systemctl restart sing-box",
		"systemctl is-active --quiet sing-box",
		"ss -ltn",
		"UPDATED_OK",
	} {
		if !strings.Contains(s, want) {
			t.Errorf("systemd script missing %q\n%s", want, s)
		}
	}
	if strings.Contains(s, "30021") {
		t.Fatalf("script must not hardcode port 30021 when listenPort=0")
	}
}
