package vpsmgr

import (
	"context"
	"fmt"
	"strings"
)

// NativeRuntime 描述目标机的 init 系统与 CPU 架构。
type NativeRuntime struct {
	Init string // "openrc" | "systemd" | "unknown"
	Arch string // "amd64" | "arm64" | "armv7"
	OS   string // /etc/os-release 的 ID，例如 "alpine"
}

func normalizeArch(m string) string {
	switch strings.TrimSpace(m) {
	case "x86_64", "amd64":
		return "amd64"
	case "aarch64", "arm64":
		return "arm64"
	case "armv7l", "armv7":
		return "armv7"
	default:
		return strings.TrimSpace(m)
	}
}

func restartCommandFor(initSystem, service string) string {
	if initSystem == "openrc" {
		return fmt.Sprintf("rc-service %s restart", service)
	}
	if initSystem == "systemd" {
		return fmt.Sprintf("systemctl restart %s", service)
	}
	return fmt.Sprintf("rc-service %s restart 2>/dev/null || systemctl restart %s 2>/dev/null", service, service)
}

// NativeUpdateScript 生成 native sing-box 的安全升级/修复脚本。
//
// 为什么不用 deb-install.sh / install.sh：官方脚本在 Debian/Ubuntu 上装的是
// glibc 动态链接构建，Alpine(musl) 上内核直接报 "not found"，服务崩溃。
// HKG-3 就是这么被搞挂的（ldd 指向 /lib64/ld-linux-x86-64.so.2）。
//
// 安全边界：
//  1. 只下载 GitHub Release 的静态 tar.gz；
//  2. 替换前跑 `version` 与 `check -c`，任何一步失败都不动现网二进制；
//  3. 原子 mv 替换，失败自动回滚 .prev；
//  4. 重启后用端口监听做真实健康校验，不信任退出码；
//  5. 全程不读写 config.json 内容，绝不轮换 UUID / Reality 密钥。
func NativeUpdateScript(version, arch string, listenPort int) string {
	return fmt.Sprintf(`set -e
VERSION="%s"; ARCH="%s"; PORT="%d"
TMP=$(mktemp -d /tmp/sbupd.XXXXXX) || exit 10
cd "$TMP" || exit 10
BASE="https://github.com/SagerNet/sing-box/releases/download/v${VERSION}"
# Alpine 是 musl：官方默认 tarball 是 glibc 动态链接（还带 libcronet.so），
# 在 musl 上 exec 直接 "not found"。必须优先取 -musl 构建，并保留 glibc 兜底。
wget -qO sb.tar.gz "${BASE}/sing-box-${VERSION}-linux-${ARCH}-musl.tar.gz" \
  || wget -qO sb.tar.gz "${BASE}/sing-box-${VERSION}-linux-${ARCH}.tar.gz" \
  || { echo "DOWNLOAD_FAILED"; exit 11; }
tar -xzf sb.tar.gz || { echo "EXTRACT_FAILED"; exit 12; }
NEW=$(find "$TMP" -type f -name sing-box | head -n1)
[ -x "$NEW" ] || { echo "BINARY_NOT_FOUND $NEW"; exit 13; }
"$NEW" version >/dev/null 2>&1 || { echo "NEW_BINARY_UNUSABLE"; exit 14; }
"$NEW" check -c /etc/sing-box/config.json >/dev/null 2>&1 || { echo "CONFIG_CHECK_FAILED"; exit 15; }
cp -f /usr/local/bin/sing-box "$TMP/sing-box.prev" 2>/dev/null || true
install -m 0755 "$NEW" /usr/local/bin/sing-box.new || exit 16
mv -f /usr/local/bin/sing-box.new /usr/local/bin/sing-box || exit 16
if ! rc-service sing-box restart >/dev/null 2>&1; then
  echo "SERVICE_RESTART_FAILED"
  [ -f "$TMP/sing-box.prev" ] && mv -f "$TMP/sing-box.prev" /usr/local/bin/sing-box && rc-service sing-box restart >/dev/null 2>&1
  exit 17
fi
i=0
while [ $i -lt 15 ]; do
  if netstat -ltn 2>/dev/null | grep -q ":%d "; then
    /usr/local/bin/sing-box version 2>/dev/null | head -1
    echo "UPDATED_OK"
    exit 0
  fi
  i=$((i+1)); sleep 1
done
echo "PORT_NOT_LISTENING"
[ -f "$TMP/sing-box.prev" ] && mv -f "$TMP/sing-box.prev" /usr/local/bin/sing-box && rc-service sing-box restart >/dev/null 2>&1
exit 18
`, version, arch, listenPort, listenPort)
}

// DetectRuntime 探测 init 系统、架构与发行版。
func (d *Detector) DetectRuntime(inst *VPSInstance) (NativeRuntime, error) {
	out, err := d.RunSSH(inst, `if command -v rc-service >/dev/null 2>&1; then echo INIT=openrc; elif command -v systemctl >/dev/null 2>&1; then echo INIT=systemd; else echo INIT=unknown; fi; echo ARCH=$(uname -m); echo OS=$(sed -n 's/^ID=//p' /etc/os-release 2>/dev/null | head -1)`)
	if err != nil && out == "" {
		return NativeRuntime{}, err
	}
	rt := NativeRuntime{Init: "unknown"}
	for _, line := range strings.Split(out, "\n") {
		line = strings.TrimSpace(line)
		switch {
		case strings.HasPrefix(line, "INIT="):
			rt.Init = strings.TrimPrefix(line, "INIT=")
		case strings.HasPrefix(line, "ARCH="):
			rt.Arch = normalizeArch(strings.TrimPrefix(line, "ARCH="))
		case strings.HasPrefix(line, "OS="):
			rt.OS = strings.Trim(strings.TrimPrefix(line, "OS="), `"`)
		}
	}
	return rt, nil
}

// RepairSoftware 只修复二进制，绝不重渲染配置、绝不轮换 UUID/Reality 密钥。
// 典型场景：升级误装了 glibc 构建到 musl 主机，二进制 exec 报 "not found"。
func (m *Manager) RepairSoftware(ctx context.Context, vpsID string) (string, error) {
	return m.RepairSoftwareWithVersion(ctx, vpsID, "")
}

// RepairSoftwareWithVersion 允许运维显式指定版本（GitHub 不可达时的兜底入口）。
func (m *Manager) RepairSoftwareWithVersion(ctx context.Context, vpsID, version string) (string, error) {
	inst := m.findInstance(vpsID)
	if inst == nil {
		return "", fmt.Errorf("VPS instance %q not found (use instance id when IP is shared)", vpsID)
	}
	info := m.detector.InspectVPS(ctx, inst)
	if info == nil {
		return "", fmt.Errorf("inspect %s returned nothing", inst.IP)
	}
	if info.SoftwareType != "sing-box" || info.DeployMode != "native" {
		return "", fmt.Errorf("repair only supports native sing-box, got %s/%s", info.SoftwareType, info.DeployMode)
	}
	rt, err := m.detector.DetectRuntime(inst)
	if err != nil {
		return "", err
	}
	if rt.Init != "openrc" {
		return "", fmt.Errorf("binary repair is implemented for OpenRC hosts, got init=%s", rt.Init)
	}

	ver := strings.TrimSpace(version)
	if ver == "" {
		resolved, verErr := m.resolveTargetVersion(ctx, info)
		if verErr != nil || resolved == "" {
			return "", fmt.Errorf("cannot determine target version for %s: %v", inst.IP, verErr)
		}
		ver = resolved
	}
	port := 30021
	if len(info.ActivePorts) > 0 {
		port = info.ActivePorts[0]
	}

	out, err := m.detector.RunSSH(inst, NativeUpdateScript(ver, rt.Arch, port))
	if err != nil {
		return out, fmt.Errorf("repair failed: %w", err)
	}
	if !strings.Contains(out, "UPDATED_OK") {
		return out, fmt.Errorf("repair did not report UPDATED_OK: %s", strings.TrimSpace(out))
	}
	m.invalidateVPSCache()
	return out, nil
}
