package probe

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/http"
	"strings"
	"time"

	"golang.org/x/net/proxy"
)

const (
	// maxProbeAttemptBudget 单次探测尝试的预算上限。
	// 家宽链路的 p50 常在 2-6s，单次超时过短会把「慢」误判成「断」，
	// 过长又会让一次异常吃满整个预算、失去重试机会。15s 是两者的折中，
	// 具体预算仍由调用方按节点类型传入的 timeout 决定。
	maxProbeAttemptBudget = 15 * time.Second
	// maxProbeAttempts 瞬时错误下的尝试次数（含首次）。
	maxProbeAttempts = 2
	// probeRetryBackoff 非本地端口错误的退避时间。
	probeRetryBackoff = 400 * time.Millisecond
	// localPortRetryDelay 本地沙箱端口尚未监听时的快试间隔。
	localPortRetryDelay = 100 * time.Millisecond
	// residentialProbeExtraBudget 家宽链路相对线路机的额外探测预算。
	// 家宽 p50 常在 2-6s，甚至更高，统一预算会把「慢」判成「断」。
	residentialProbeExtraBudget = 4 * time.Second
)

// effectiveProbeTimeout 按节点类型计算单轮探测预算。
func effectiveProbeTimeout(base time.Duration, isResidential bool) time.Duration {
	if isResidential {
		return base + residentialProbeExtraBudget
	}
	return base
}

// MakeProxyHTTPClient 创建一个通过指定本地端口 socks5 代理的 http.Client
func MakeProxyHTTPClient(port int, timeout time.Duration) (*http.Client, error) {
	proxyAddr := fmt.Sprintf("127.0.0.1:%d", port)
	dialer, err := proxy.SOCKS5("tcp", proxyAddr, nil, &net.Dialer{
		Timeout:   timeout,
		KeepAlive: 15 * time.Second,
	})
	if err != nil {
		return nil, fmt.Errorf("create socks5 dialer: %w", err)
	}

	transport := &http.Transport{
		DialContext: func(ctx context.Context, network, addr string) (net.Conn, error) {
			if cd, ok := dialer.(proxy.ContextDialer); ok {
				return cd.DialContext(ctx, network, addr)
			}
			return dialer.Dial(network, addr)
		},
		DisableKeepAlives:   true,
		TLSHandshakeTimeout: timeout,
	}

	return &http.Client{
		Transport: transport,
		Timeout:   timeout,
	}, nil
}

// isLocalPortRefused 判断错误是否来自本地沙箱端口尚未就绪。
func isLocalPortRefused(err error, port int) bool {
	if err == nil {
		return false
	}
	s := strings.ToLower(err.Error())
	return strings.Contains(s, fmt.Sprintf("127.0.0.1:%d", port)) &&
		strings.Contains(s, "connection refused") &&
		!strings.Contains(s, "unknown error")
}

// shouldRetryProbe 判断探测错误是否值得重试。
// 家宽隧道在家庭端拥堵时会出现 i/o timeout、EOF、连接重置等瞬时错误，
// 单次超时直接判离线会把「慢」误判成「断」。
func shouldRetryProbe(err error, port int) bool {
	if err == nil {
		return false
	}
	if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
		return false
	}
	if isLocalPortRefused(err, port) {
		return true
	}

	s := strings.ToLower(err.Error())
	for _, marker := range []string{
		"i/o timeout",
		"timeout awaiting response",
		"client.timeout",
		"connection reset",
		"broken pipe",
		"unexpected eof",
		"eof",
		"network is unreachable",
		"no route to host",
		"connection aborted",
	} {
		if strings.Contains(s, marker) {
			return true
		}
	}
	return false
}

// CheckOnline 测试节点是否在线并测量 RTT 延迟。
// 对瞬时网络错误做有限重试：家宽链路抖动时单次超时不足以判定节点离线。
func CheckOnline(ctx context.Context, port int, testURL string, timeout time.Duration) (bool, int, error) {
	if testURL == "" {
		testURL = "https://www.gstatic.com/generate_204"
	}
	if timeout <= 0 {
		timeout = maxProbeAttemptBudget
	}

	perAttempt := timeout
	if perAttempt > maxProbeAttemptBudget {
		perAttempt = maxProbeAttemptBudget
	}

	var lastErr error
	for attempt := 0; attempt < maxProbeAttempts; attempt++ {
		if err := ctx.Err(); err != nil {
			return false, 0, err
		}

		if attempt > 0 {
			delay := probeRetryBackoff
			if isLocalPortRefused(lastErr, port) {
				delay = localPortRetryDelay
			}
			select {
			case <-ctx.Done():
				return false, 0, ctx.Err()
			case <-time.After(delay):
			}
		}

		online, latency, err := checkOnce(ctx, port, testURL, perAttempt)
		if err == nil {
			return online, latency, nil
		}
		lastErr = err
		if !shouldRetryProbe(err, port) {
			break
		}
	}

	return false, 0, fmt.Errorf("request failed: %w", lastErr)
}

// checkOnce 执行一次完整的在线探测。
func checkOnce(ctx context.Context, port int, testURL string, timeout time.Duration) (bool, int, error) {
	client, err := MakeProxyHTTPClient(port, timeout)
	if err != nil {
		return false, 0, err
	}

	reqCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()

	req, err := http.NewRequestWithContext(reqCtx, "GET", testURL, nil)
	if err != nil {
		return false, 0, err
	}
	req.Header.Set("User-Agent", "Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36")

	start := time.Now()
	resp, err := client.Do(req)
	if err != nil {
		return false, 0, err
	}
	defer resp.Body.Close()

	latency := int(time.Since(start).Milliseconds())
	if resp.StatusCode == http.StatusNoContent || resp.StatusCode == http.StatusOK {
		return true, latency, nil
	}

	return false, latency, fmt.Errorf("unexpected status code: %d", resp.StatusCode)
}
