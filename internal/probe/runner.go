package probe

import (
	"context"
	"encoding/json"
	"fmt"
	"math/rand"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"
)

var ansiRegex = regexp.MustCompile(`\x1b\[[0-9;?]*[a-zA-Z]|\x1b\][^\x07\x1b]*(\x07|\x1b\\)`)

func stripANSI(s string) string {
	return ansiRegex.ReplaceAllString(s, "")
}

// TailBuffer 保留最后固定字节的线程安全日志缓冲区
type TailBuffer struct {
	mu      sync.Mutex
	buf     []byte
	maxSize int
}

func NewTailBuffer(maxSize int) *TailBuffer {
	if maxSize <= 0 {
		maxSize = 8192
	}
	return &TailBuffer{
		buf:     make([]byte, 0, maxSize),
		maxSize: maxSize,
	}
}

func (b *TailBuffer) Write(p []byte) (n int, err error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.buf = append(b.buf, p...)
	if len(b.buf) > b.maxSize {
		cut := len(b.buf) - b.maxSize
		b.buf = b.buf[cut:]
	}
	return len(p), nil
}

func (b *TailBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return string(b.buf)
}

func (b *TailBuffer) RecentLines(n int) string {
	b.mu.Lock()
	defer b.mu.Unlock()
	trimmed := strings.TrimSpace(string(b.buf))
	if trimmed == "" {
		return ""
	}
	lines := strings.Split(trimmed, "\n")
	var cleaned []string
	for _, l := range lines {
		l = strings.TrimSpace(stripANSI(l))
		if l != "" {
			cleaned = append(cleaned, l)
		}
	}
	if len(cleaned) <= n {
		return strings.Join(cleaned, " | ")
	}
	return strings.Join(cleaned[len(cleaned)-n:], " | ")
}

// SandboxInstance 运行中的临时 sing-box 代理沙箱
type SandboxInstance struct {
	ID         string
	Port       int
	ConfigFile string
	Cmd        *exec.Cmd
	LogBuf     *TailBuffer
	Cancel     context.CancelFunc
	doneCh     chan struct{}
	mu         sync.Mutex
	closed     bool
}

func (s *SandboxInstance) GetRecentLogs(n int) string {
	if s.LogBuf != nil {
		return s.LogBuf.RecentLines(n)
	}
	return ""
}

// SandboxManager 负责分配端口、生成配置、调度临时 sing-box
type SandboxManager struct {
	singboxBin string
	portStart  int
	portEnd    int
	mu         sync.Mutex
	usedPorts  map[int]bool
}

// ResolveSingboxBinary 解析真实可用的 sing-box 可执行文件路径（Windows 下优先本地 ./bin/sing-box.exe，跳过 WindowsApps 失效存根）
func ResolveSingboxBinary(binPath string) string {
	if binPath == "" || binPath == "sing-box" {
		localCandidates := []string{"./bin/sing-box", "./bin/sing-box.exe"}
		if runtime.GOOS == "windows" {
			localCandidates = []string{"./bin/sing-box.exe", "./bin/sing-box"}
		}
		for _, cand := range localCandidates {
			if _, err := os.Stat(cand); err == nil {
				return cand
			}
		}
		if found, err := exec.LookPath("sing-box"); err == nil {
			if runtime.GOOS != "windows" || !strings.Contains(strings.ToLower(found), "windowsapps") {
				return found
			}
		}
		return "sing-box"
	}
	return binPath
}

func NewSandboxManager(binPath string, portStart, portEnd int) *SandboxManager {
	binPath = ResolveSingboxBinary(binPath)
	if portStart <= 0 || portEnd <= portStart {
		portStart = 20000
		portEnd = 28000
	}
	return &SandboxManager{
		singboxBin: binPath,
		portStart:  portStart,
		portEnd:    portEnd,
		usedPorts:  make(map[int]bool),
	}
}

// Launch 针对指定的 outbound 配置启动一个隔离的 sing-box 进程
func (m *SandboxManager) Launch(ctx context.Context, outbound map[string]any) (*SandboxInstance, error) {
	tagStr, _ := outbound["tag"].(string)
	return m.LaunchWithOutbounds(ctx, []map[string]any{outbound}, tagStr)
}

// LaunchWithOutbounds 启动包含多个 outbound（支持 detour 链式两跳拨号）的隔离 sing-box 进程。
// 高并发巡检时多台沙箱同时起停，sing-box 偶发来不及在窗口内监听端口（实测懒猫 HKG 两台实例
// 同时报 launch proxy sandbox failed），因此对「端口未就绪」这类瞬时错误换端口重试一次。
func (m *SandboxManager) LaunchWithOutbounds(ctx context.Context, outbounds []map[string]any, finalTag string) (*SandboxInstance, error) {
	const attempts = 2
	var lastErr error
	for i := 0; i < attempts; i++ {
		inst, err := m.launchOnce(ctx, outbounds, finalTag)
		if err == nil {
			return inst, nil
		}
		lastErr = err
		transient := strings.Contains(err.Error(), "wait for proxy port")
		if !transient || i == attempts-1 || ctx.Err() != nil {
			break
		}
		select {
		case <-ctx.Done():
			return nil, lastErr
		case <-time.After(300 * time.Millisecond):
		}
	}
	return nil, lastErr
}

func (m *SandboxManager) launchOnce(ctx context.Context, outbounds []map[string]any, finalTag string) (*SandboxInstance, error) {
	if len(outbounds) == 0 {
		return nil, fmt.Errorf("no outbounds provided")
	}
	if finalTag == "" {
		finalTag, _ = outbounds[0]["tag"].(string)
	}

	port, err := m.allocatePort()
	if err != nil {
		return nil, fmt.Errorf("allocate port: %w", err)
	}

	instanceID := uuid.New().String()[:8]
	tmpDir := os.TempDir()
	confPath := filepath.Join(tmpDir, fmt.Sprintf("vpn-probe-%s-%d.json", instanceID, port))

	allOutbounds := make([]any, 0, len(outbounds)+1)
	hasDirect := false
	for _, ob := range outbounds {
		if ob == nil {
			continue
		}
		if t, _ := ob["tag"].(string); t == "direct" {
			hasDirect = true
		}
		allOutbounds = append(allOutbounds, ob)
	}
	if !hasDirect {
		allOutbounds = append(allOutbounds, map[string]any{
			"type": "direct",
			"tag":  "direct",
		})
	}

	// 构建最小化 sing-box 配置 (不配置代理自身 detour 的 DNS，由系统原生直连解析 proxy host，避免域名/CDN 节点陷入死锁)
	config := map[string]any{
		"log": map[string]any{
			"level":    "debug",
			"disabled": false,
		},
		"inbounds": []any{
			map[string]any{
				"type":        "mixed",
				"tag":         "mixed-in",
				"listen":      "127.0.0.1",
				"listen_port": port,
			},
		},
		"outbounds": allOutbounds,
		"route": map[string]any{
			"final": finalTag,
		},
	}

	confBytes, err := json.MarshalIndent(config, "", "  ")
	if err != nil {
		m.releasePort(port)
		return nil, fmt.Errorf("marshal config: %w", err)
	}

	if err := os.WriteFile(confPath, confBytes, 0644); err != nil {
		m.releasePort(port)
		return nil, fmt.Errorf("write config file: %w", err)
	}

	logBuf := NewTailBuffer(8192)
	runCtx, cancel := context.WithCancel(ctx)
	cmd := exec.CommandContext(runCtx, m.singboxBin, "run", "-c", confPath)
	cmd.Stdout = logBuf
	cmd.Stderr = logBuf

	if err := cmd.Start(); err != nil {
		cancel()
		os.Remove(confPath)
		m.releasePort(port)
		return nil, fmt.Errorf("start sing-box (%s): %w", m.singboxBin, err)
	}

	doneCh := make(chan struct{})
	var waitErrMu sync.Mutex
	var waitErr error
	go func() {
		err := cmd.Wait()
		waitErrMu.Lock()
		waitErr = err
		waitErrMu.Unlock()
		close(doneCh)
	}()

	inst := &SandboxInstance{
		ID:         instanceID,
		Port:       port,
		ConfigFile: confPath,
		Cmd:        cmd,
		LogBuf:     logBuf,
		Cancel:     cancel,
		doneCh:     doneCh,
	}

	// 轮询等待入站端口处于监听状态（最高等待 6 秒，端口就绪即刻返回，兼容高并发调度与 Windows/Linux 双平台）
	if err := waitForPortWithDone(ctx, doneCh, func() error {
		waitErrMu.Lock()
		defer waitErrMu.Unlock()
		return waitErr
	}, logBuf, port, 6*time.Second); err != nil {
		outMsg := strings.TrimSpace(logBuf.String())
		inst.Close(m)
		if outMsg != "" && !strings.Contains(err.Error(), "sing-box:") {
			return nil, fmt.Errorf("wait for proxy port %d ready [sing-box: %s]: %w", port, outMsg, err)
		}
		return nil, fmt.Errorf("wait for proxy port %d ready: %w", port, err)
	}

	return inst, nil
}

func (s *SandboxInstance) Close(m *SandboxManager) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return
	}
	s.closed = true

	if s.Cancel != nil {
		s.Cancel()
	}
	if s.Cmd != nil && s.Cmd.Process != nil {
		_ = s.Cmd.Process.Kill()
		if s.doneCh != nil {
			select {
			case <-s.doneCh:
			case <-time.After(2 * time.Second):
			}
		} else {
			_ = s.Cmd.Wait()
		}
	}
	if s.ConfigFile != "" {
		_ = os.Remove(s.ConfigFile)
	}
	if m != nil {
		m.releasePort(s.Port)
	}
}

func (m *SandboxManager) allocatePort() (int, error) {
	m.mu.Lock()
	defer m.mu.Unlock()

	for tries := 0; tries < 200; tries++ {
		p := m.portStart + rand.Intn(m.portEnd-m.portStart)
		if m.usedPorts[p] {
			continue
		}
		// 校验系统当前是否空闲
		ln, err := net.Listen("tcp", fmt.Sprintf("127.0.0.1:%d", p))
		if err == nil {
			ln.Close()
			m.usedPorts[p] = true
			return p, nil
		}
	}
	return 0, fmt.Errorf("no available port in range %d-%d", m.portStart, m.portEnd)
}

func (m *SandboxManager) releasePort(port int) {
	m.mu.Lock()
	defer m.mu.Unlock()
	delete(m.usedPorts, port)
}

func waitForPort(ctx context.Context, cmd *exec.Cmd, logBuf *TailBuffer, port int, maxWait time.Duration) error {
	return waitForPortWithDone(ctx, nil, nil, logBuf, port, maxWait)
}

func waitForPortWithDone(ctx context.Context, doneCh <-chan struct{}, getWaitErr func() error, logBuf *TailBuffer, port int, maxWait time.Duration) error {
	if maxWait <= 0 {
		maxWait = 6 * time.Second
	}
	deadline := time.Now().Add(maxWait)
	if ctx != nil {
		if d, ok := ctx.Deadline(); ok && d.Before(deadline) {
			deadline = d
		}
	}

	addr := fmt.Sprintf("127.0.0.1:%d", port)
	ticker := time.NewTicker(80 * time.Millisecond)
	defer ticker.Stop()

	for {
		if ctx != nil {
			select {
			case <-ctx.Done():
				return ctx.Err()
			default:
			}
		}

		if time.Now().After(deadline) {
			break
		}

		if doneCh != nil {
			select {
			case <-doneCh:
				outMsg := ""
				if logBuf != nil {
					outMsg = strings.TrimSpace(logBuf.String())
				}
				if outMsg != "" {
					return fmt.Errorf("sing-box process exited prematurely: %s", outMsg)
				}
				if getWaitErr != nil {
					if werr := getWaitErr(); werr != nil {
						return fmt.Errorf("sing-box process exited prematurely: %w", werr)
					}
				}
				return fmt.Errorf("sing-box process exited prematurely")
			default:
			}
		}

		conn, err := net.DialTimeout("tcp", addr, 120*time.Millisecond)
		if err == nil {
			conn.Close()
			return nil
		}

		if ctx != nil {
			select {
			case <-ctx.Done():
				return ctx.Err()
			case <-ticker.C:
			}
		} else {
			time.Sleep(80 * time.Millisecond)
		}
	}

	outMsg := ""
	if logBuf != nil {
		outMsg = strings.TrimSpace(logBuf.RecentLines(3))
	}
	if outMsg != "" {
		return fmt.Errorf("timeout waiting for %s [sing-box: %s]", addr, outMsg)
	}
	return fmt.Errorf("timeout waiting for %s", addr)
}
