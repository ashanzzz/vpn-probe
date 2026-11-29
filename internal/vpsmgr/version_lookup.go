package vpsmgr

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"regexp"
	"strings"
	"time"
)

var releaseTagRe = regexp.MustCompile(`/releases/tag/v?([0-9][^/?#\s]*)`)

// versionFromReleaseURL 从 GitHub release 页面地址里解析版本号。
// 例：https://github.com/SagerNet/sing-box/releases/tag/v1.12.8 -> 1.12.8
func versionFromReleaseURL(raw string) string {
	m := releaseTagRe.FindStringSubmatch(raw)
	if len(m) < 2 {
		return ""
	}
	return strings.TrimSpace(m[1])
}

// fetchLatestSingBoxVersion 通过 releases/latest 的重定向拿最新版本号。
//
// 为什么不走 api.github.com：容器出口经常共享 IP，GitHub API 的匿名配额（60/h）
// 很快就被打满，返回 403。release 页面的 302 跳转不带配额限制，作为兜底更可靠。
func fetchLatestSingBoxVersion(ctx context.Context) (string, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	client := &http.Client{
		Timeout: 12 * time.Second,
		CheckRedirect: func(req *http.Request, via []*http.Request) error {
			return http.ErrUseLastResponse // 不要跟随，直接读 Location
		},
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, "https://github.com/SagerNet/sing-box/releases/latest", nil)
	if err != nil {
		return "", err
	}
	req.Header.Set("User-Agent", "vpn-probe/vpsmgr")
	resp, err := client.Do(req)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	defer io.Copy(io.Discard, resp.Body)

	if loc := resp.Header.Get("Location"); loc != "" {
		if v := versionFromReleaseURL(loc); v != "" {
			return v, nil
		}
	}
	// 极少数情况下会直接 200 返回页面，从最终 URL 再兜一次
	if v := versionFromReleaseURL(resp.Request.URL.String()); v != "" {
		return v, nil
	}
	return "", fmt.Errorf("cannot resolve latest sing-box version (HTTP %d)", resp.StatusCode)
}

// resolveTargetVersion 决定升级/修复要安装的版本：
// 已探测到的最新版 → 当前版本 → release 重定向兜底。
func (m *Manager) resolveTargetVersion(ctx context.Context, info *SoftwareInfo) (string, error) {
	if info != nil {
		if v := strings.TrimSpace(info.LatestVersion); v != "" && v != "unknown" {
			return v, nil
		}
		if v := strings.TrimSpace(info.CurrentVersion); v != "" && v != "unknown" {
			return v, nil
		}
	}
	return fetchLatestSingBoxVersion(ctx)
}
