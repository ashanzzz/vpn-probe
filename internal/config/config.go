package config

import (
	"errors"
	"fmt"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"gopkg.in/yaml.v3"
)

type Config struct {
	Server       ServerConfig        `yaml:"server"`
	Logging      LogConfig           `yaml:"logging"`
	Monitor      MonitorConfig       `yaml:"monitor"`
	SubStore     SubStoreConfig      `yaml:"substore"`
	Probe        ProbeConfig         `yaml:"probe"`
	SpeedTest    SpeedTestConfig     `yaml:"speedtest"`
	VPSHub       VPSHubConfig        `yaml:"vps_hub,omitempty"`
	VPSInstances []VPSInstanceConfig `yaml:"vps_instances,omitempty"`
}

type VPSHubConfig struct {
	URL      string `yaml:"url" json:"url"`
	Username string `yaml:"username" json:"username"`
	Password string `yaml:"password" json:"password"`
	// DisableAutoProvision 关闭「托管即自动上线」：默认 false（开启）。
	// 开启后，懒猫云固定出口实例一旦被纳管且未安装 sing-box，
	// 会自动完成 安装 -> NAT 端口映射 -> VLESS 链接 -> 冒烟 -> 写 config/Sub-Store。
	DisableAutoProvision bool `yaml:"disable_auto_provision,omitempty" json:"disable_auto_provision,omitempty"`
}

type VPSInstanceConfig struct {
	ID          string `yaml:"id" json:"id"`
	Name        string `yaml:"name" json:"name"`
	IP          string `yaml:"ip" json:"ip"`
	SSHPort     int    `yaml:"ssh_port" json:"ssh_port"`
	SSHUser     string `yaml:"ssh_user" json:"ssh_user"`
	SSHPassword string `yaml:"ssh_password" json:"ssh_password"`
	SSHKey      string `yaml:"ssh_key,omitempty" json:"ssh_key,omitempty"`
	ProviderID  string `yaml:"provider_id,omitempty" json:"provider_id,omitempty"`
	Status      string `yaml:"status,omitempty" json:"status,omitempty"`
	Region      string `yaml:"region,omitempty" json:"region,omitempty"`
	IsNAT       bool   `yaml:"is_nat,omitempty" json:"is_nat,omitempty"`
	NATPorts    []int  `yaml:"nat_ports,omitempty" json:"nat_ports,omitempty"`
}

type SpeedTestConfig struct {
	SelfHostedURL10M string `yaml:"self_hosted_url_10m" json:"self_hosted_url_10m"`
	SelfHostedURL30M string `yaml:"self_hosted_url_30m" json:"self_hosted_url_30m"`
}

type MonitoredNode struct {
	Name   string `yaml:"name" json:"name"`
	URL    string `yaml:"url" json:"url"`
	IsSelf bool   `yaml:"is_self" json:"is_self"`
	// VPSID / PublicPort 用于区分同一台宿主上的多个 NAT 实例
	// （例如同宿主上的多个不同公网端口实例）。
	VPSID      string `yaml:"vps_id,omitempty" json:"vps_id,omitempty"`
	PublicPort int    `yaml:"public_port,omitempty" json:"public_port,omitempty"`
	// PrivatePort 是宿主侧 NAT 的私网端口。公网端口会变、vps_id 可能缺失，但
	// (host, private_port) 是实例的真实身份，可据此精确反查当前公网端口。
	PrivatePort int `yaml:"private_port,omitempty" json:"private_port,omitempty"`
}

type ResidentialSourceConfig struct {
	Enabled         bool   `yaml:"enabled" json:"enabled"`
	URL             string `yaml:"url" json:"url"`
	Token           string `yaml:"token,omitempty" json:"token,omitempty"`
	RefreshInterval string `yaml:"refresh_interval,omitempty" json:"refresh_interval,omitempty"`
	CachePath       string `yaml:"cache_path,omitempty" json:"cache_path,omitempty"`
}

type MonitorConfig struct {
	Enabled             bool                    `yaml:"enabled"`
	HealthCheckInterval string                  `yaml:"health_check_interval"` // e.g. "2m" (常规在线与延迟)
	GFWCheckInterval    string                  `yaml:"gfw_check_interval"`    // e.g. "15m" (送中检测，见 scheduler 说明：随健康巡检执行，此值仅作配置记录)
	SplitCheckInterval  string                  `yaml:"split_check_interval"`  // e.g. "30m" (ChatGPT/Claude分流探测)
	AutoSyncSubStore    bool                    `yaml:"auto_sync_substore"`
	OfflineRate         OfflineRateConfig       `yaml:"offline_rate,omitempty" json:"offline_rate,omitempty"`
	Nodes               []MonitoredNode         `yaml:"nodes"`
	ResidentialNodes    []MonitoredNode         `yaml:"residential_nodes,omitempty" json:"residential_nodes,omitempty"`
	ResidentialSource   ResidentialSourceConfig `yaml:"residential_source,omitempty" json:"residential_source,omitempty"`
}

// OfflineRateConfig 30 分钟离线率分组规则参数（monitor.offline_rate）。
// 规则仅对自建节点（含线路机）生效；时间槽宽跟随 health_check_interval。
type OfflineRateConfig struct {
	Enabled                  bool    `yaml:"enabled" json:"enabled"`
	Window                   string  `yaml:"window,omitempty" json:"window,omitempty"`                                         // 统计窗口，默认 "30m"
	MinSlots                 int     `yaml:"min_slots,omitempty" json:"min_slots,omitempty"`                                   // 最少有效槽，默认 6
	MinCoverage              float64 `yaml:"min_coverage,omitempty" json:"min_coverage,omitempty"`                             // 最低覆盖率，默认 0.4
	RemoveThreshold          float64 `yaml:"remove_threshold,omitempty" json:"remove_threshold,omitempty"`                     // 剔除阈值（严格大于），默认 0.70
	WatchThreshold           float64 `yaml:"watch_threshold,omitempty" json:"watch_threshold,omitempty"`                       // 预警阈值，默认 0.50
	RestoreThreshold         float64 `yaml:"restore_threshold,omitempty" json:"restore_threshold,omitempty"`                   // 恢复阈值（小于等于），默认 0.50
	RestoreConsecutiveOnline int     `yaml:"restore_consecutive_online,omitempty" json:"restore_consecutive_online,omitempty"` // 恢复需连续在线槽，默认 2
	RestoreObserveRounds     int     `yaml:"restore_observe_rounds,omitempty" json:"restore_observe_rounds,omitempty"`         // 恢复观察轮次，默认 1
	MinRemovedSlots          int     `yaml:"min_removed_slots,omitempty" json:"min_removed_slots,omitempty"`                   // 剔除最短停留槽数，默认 5
	EngineFreezeRatio        float64 `yaml:"engine_freeze_ratio,omitempty" json:"engine_freeze_ratio,omitempty"`               // 单轮引擎错误冻结线，默认 0.30
	HistoryRetention         string  `yaml:"history_retention,omitempty" json:"history_retention,omitempty"`                   // 原始探测保留，默认 "720h"(30天)
	SpeedRetention           string  `yaml:"speed_retention,omitempty" json:"speed_retention,omitempty"`                       // 测速历史保留，默认 "2160h"(90天)
	ChangeLogRetention       string  `yaml:"change_log_retention,omitempty" json:"change_log_retention,omitempty"`             // 变更/事件流水保留，默认 "4320h"(180天)
	AggregateRetention       string  `yaml:"aggregate_retention,omitempty" json:"aggregate_retention,omitempty"`               // 小时聚合保留，默认 "4320h"(180天)
}

// DefaultOfflineRateConfig 返回离线率规则默认参数。
func DefaultOfflineRateConfig() OfflineRateConfig {
	return OfflineRateConfig{
		Enabled:                  true,
		Window:                   "30m",
		MinSlots:                 6,
		MinCoverage:              0.4,
		RemoveThreshold:          0.70,
		WatchThreshold:           0.50,
		RestoreThreshold:         0.50,
		RestoreConsecutiveOnline: 2,
		RestoreObserveRounds:     1,
		MinRemovedSlots:          5,
		EngineFreezeRatio:        0.30,
		HistoryRetention:         "720h",
		SpeedRetention:           "2160h",
		ChangeLogRetention:       "4320h",
		AggregateRetention:       "4320h",
	}
}

type LogConfig struct {
	Level    string `yaml:"level"`     // debug, info, warn, error
	FilePath string `yaml:"file_path"` // 本地落盘路径，如 "./data/vpn-probe.log"
}

type ServerConfig struct {
	Port         int    `yaml:"port"`
	Host         string `yaml:"host"`
	AuthToken    string `yaml:"auth_token"`            // 默认主 Token (写/操作权限)
	ReadToken    string `yaml:"read_token,omitempty"`  // 只读订阅拉取 Token
	AdminToken   string `yaml:"admin_token,omitempty"` // 管理员超级权限 Token (为空时回退至 AuthToken)
	AllowOrigins string `yaml:"allow_origins,omitempty"`
}

type SubStoreConfig struct {
	Enabled     bool   `yaml:"enabled"`
	URL         string `yaml:"url"`          // e.g. "https://sub.example.com"
	Username    string `yaml:"username"`     // SubStore HTTP Basic Auth Username
	Password    string `yaml:"password"`     // SubStore HTTP Basic Auth Password
	Token       string `yaml:"token"`        // SubStore API Token
	FallbackURL string `yaml:"fallback_url"` // 可选直连兜底端点 (如 http://127.0.0.1:3001)

	// 动态全周期解耦架构字段 (Issue #18)
	ExternalSources []string `yaml:"external_sources"`                                       // 动态外部机场订阅列表 (如 ["airport-a"])
	Domains         []string `yaml:"domains"`                                                // 域名列表
	ShareDomains    []string `yaml:"share_domains,omitempty" json:"share_domains,omitempty"` // 分享链接连通性校验域名列表 (可由 VPN_PROBE_SHARE_DOMAINS 注入)
	ShareToken      string   `yaml:"share_token"`                                            // 分享 Token (由 config.yaml / VPN_PROBE_SHARE_TOKEN 注入)
	SelfSubName     string   `yaml:"self_sub_name,omitempty" json:"self_sub_name,omitempty"` // 主自建订阅名称 (默认 "ashan's vps")

	// 四大分组对应的 SubStore 订阅或集合名称
	GroupSelfOnline      string `yaml:"group_self_online"`       // 在线自有服务
	GroupSelfOffline     string `yaml:"group_self_offline"`      // 离线自有服务
	GroupSelfOnlineChina string `yaml:"group_self_online_china"` // 在线自有服务送中
	GroupSelfOnlineClean string `yaml:"group_self_online_clean"` // 在线自有服务不送中
	// 外部节点分组（可选）
	GroupExtOnlineClean string `yaml:"group_ext_online_clean"` // 不送中
	GroupExtOnlineChina string `yaml:"group_ext_online_china"` // 送中
}

type ProbeConfig struct {
	SingboxBin      string            `yaml:"singbox_bin"`       // sing-box 可执行路径，留空默认从 PATH 找
	PortStart       int               `yaml:"port_start"`        // 随机端口起始，默认 20000 (避开 Linux 临时端口 32768-60999)
	PortEnd         int               `yaml:"port_end"`          // 随机端口结束，默认 28000
	DefaultTimeout  int               `yaml:"default_timeout"`   // 默认超时(秒)，如 8
	MaxConcurrency  int               `yaml:"max_concurrency"`   // 最大并发测试数，如 10
	GoogleNCRURL    string            `yaml:"google_ncr_url"`    // https://www.google.com/ncr
	CloudflareTrace string            `yaml:"cloudflare_trace"`  // https://cloudflare.com/cdn-cgi/trace
	LatencyCheckURL string            `yaml:"latency_check_url"` // https://www.gstatic.com/generate_204
	AbroadProbe     AbroadProbeConfig `yaml:"abroad_probe"`      // 海外探针配置
}

type AbroadProbeConfig struct {
	Mode             string `yaml:"mode"`               // "auto" (自有节点优先，公共兜底), "peer_only" (仅自有), "public_only" (仅公共)
	FallbackToPublic bool   `yaml:"fallback_to_public"` // 自有不可用时是否回退公共API (如 check-host.net)
	PeerConcurrency  int    `yaml:"peer_concurrency"`   // 并发选用自有健康节点数，默认 2
	PeerTimeoutMs    int    `yaml:"peer_timeout_ms"`    // 自有节点拨号超时(毫秒)，默认 3000
}

func DefaultConfig() *Config {
	return &Config{
		Server: ServerConfig{
			Port:      8080,
			Host:      "0.0.0.0",
			AuthToken: "",
		},
		Logging: LogConfig{
			Level:    "info",
			FilePath: "./data/vpn-probe.log",
		},
		Monitor: MonitorConfig{
			Enabled:             true,
			HealthCheckInterval: "2m",
			GFWCheckInterval:    "15m",
			SplitCheckInterval:  "30m",
			AutoSyncSubStore:    true,
			OfflineRate:         DefaultOfflineRateConfig(),
			Nodes:               nil,
			ResidentialSource: ResidentialSourceConfig{
				Enabled:         false,
				RefreshInterval: "5m",
				CachePath:       "./data/residential_nodes.json",
			},
		},
		SubStore: SubStoreConfig{
			Enabled:              false,
			URL:                  "http://127.0.0.1:2999",
			Token:                "",
			ExternalSources:      []string{},
			Domains:              []string{},
			ShareToken:           "",
			SelfSubName:          "ashan's vps",
			GroupSelfOnline:      "在线自有服务",
			GroupSelfOffline:     "离线自有服务",
			GroupSelfOnlineChina: "在线自有服务送中",
			GroupSelfOnlineClean: "在线自有服务不送中",
			GroupExtOnlineClean:  "不送中",
			GroupExtOnlineChina:  "送中",
		},
		Probe: ProbeConfig{
			SingboxBin:      "sing-box",
			PortStart:       20000,
			PortEnd:         28000,
			DefaultTimeout:  8,
			MaxConcurrency:  10,
			GoogleNCRURL:    "https://www.google.com/ncr",
			CloudflareTrace: "https://cloudflare.com/cdn-cgi/trace",
			LatencyCheckURL: "https://www.gstatic.com/generate_204",
			AbroadProbe: AbroadProbeConfig{
				Mode:             "auto",
				FallbackToPublic: true,
				PeerConcurrency:  2,
				PeerTimeoutMs:    3000,
			},
		},
		SpeedTest: SpeedTestConfig{
			SelfHostedURL10M: "",
			SelfHostedURL30M: "",
		},
	}
}

func LoadConfig(path string) (*Config, error) {
	cfg := DefaultConfig()
	if path != "" {
		data, err := os.ReadFile(path)
		if err != nil {
			if !os.IsNotExist(err) {
				return nil, err
			}
		} else {
			if err := yaml.Unmarshal(data, cfg); err != nil {
				return nil, err
			}
		}
	}

	// 环境变量覆盖 (优先级: 环境变量 > 配置文件)
	if env := os.Getenv("VPN_PROBE_AUTH_TOKEN"); env != "" {
		cfg.Server.AuthToken = env
	}
	if env := os.Getenv("VPN_PROBE_READ_TOKEN"); env != "" {
		cfg.Server.ReadToken = env
	}
	if env := os.Getenv("VPN_PROBE_ADMIN_TOKEN"); env != "" {
		cfg.Server.AdminToken = env
	}
	if env := os.Getenv("VPN_PROBE_SUBSTORE_URL"); env != "" {
		cfg.SubStore.URL = env
	}
	if env := os.Getenv("VPN_PROBE_SUBSTORE_USERNAME"); env != "" {
		cfg.SubStore.Username = env
	}
	if env := os.Getenv("VPN_PROBE_SUBSTORE_PASSWORD"); env != "" {
		cfg.SubStore.Password = env
	}
	if env := os.Getenv("VPN_PROBE_SUBSTORE_TOKEN"); env != "" {
		cfg.SubStore.Token = env
	}
	if env := os.Getenv("VPN_PROBE_SHARE_TOKEN"); env != "" {
		cfg.SubStore.ShareToken = env
	}
	if env := os.Getenv("VPN_PROBE_SHARE_DOMAINS"); env != "" {
		var domains []string
		for _, part := range strings.Split(env, ",") {
			if trimmed := strings.TrimSpace(part); trimmed != "" {
				domains = append(domains, trimmed)
			}
		}
		cfg.SubStore.ShareDomains = domains
	}
	if env := os.Getenv("VPS_HUB_URL"); env != "" {
		cfg.VPSHub.URL = env
	}
	if env := os.Getenv("VPS_HUB_USER"); env != "" {
		cfg.VPSHub.Username = env
	}
	if env := os.Getenv("VPS_HUB_PASS"); env != "" {
		cfg.VPSHub.Password = env
	}
	if env := os.Getenv("VPN_PROBE_RESIDENTIAL_SOURCE_ENABLED"); env != "" {
		cfg.Monitor.ResidentialSource.Enabled = env == "true" || env == "1"
	}
	if env := os.Getenv("VPN_PROBE_RESIDENTIAL_SOURCE_URL"); env != "" {
		cfg.Monitor.ResidentialSource.URL = env
		if os.Getenv("VPN_PROBE_RESIDENTIAL_SOURCE_ENABLED") == "" {
			cfg.Monitor.ResidentialSource.Enabled = true
		}
	}
	if env := os.Getenv("VPN_PROBE_RESIDENTIAL_SOURCE_TOKEN"); env != "" {
		cfg.Monitor.ResidentialSource.Token = env
	}
	if env := os.Getenv("VPN_PROBE_RESIDENTIAL_SOURCE_INTERVAL"); env != "" {
		cfg.Monitor.ResidentialSource.RefreshInterval = env
	}
	if env := os.Getenv("VPN_PROBE_RESIDENTIAL_CACHE_PATH"); env != "" {
		cfg.Monitor.ResidentialSource.CachePath = env
	}
	if env := os.Getenv("VPN_PROBE_SPEEDTEST_10M_URL"); env != "" {
		cfg.SpeedTest.SelfHostedURL10M = env
	}
	if env := os.Getenv("VPN_PROBE_SPEEDTEST_30M_URL"); env != "" {
		cfg.SpeedTest.SelfHostedURL30M = env
	}

	// 校验 monitor.nodes 的端口自洽性
	for _, d := range cfg.CheckPortDrift() {
		fmt.Fprintf(os.Stderr, "[CONFIG-DRIFT] node %q 的 URL 端口 %d 与声明的 public_port %d 不一致，"+
			"同宿主多实例场景下会打到兄弟实例上并报 REALITY 认证失败\n", d.Name, d.URLPort, d.PublicPort)
	}
	// 校验「不同节点撞同一 host:port」：这是端口串台的另一半，public_port 本身写对时也可能发生
	for _, d := range cfg.CheckDuplicateEndpoints() {
		fmt.Fprintf(os.Stderr, "[CONFIG-DUPLICATE-ENDPOINT] 节点 %q 与 %q 指向同一个 %s 但凭据不同，"+
			"后者的握手会打到前者的 Reality 服务上并报「公钥/ShortID 校验失败」——请核对实例公网端口\n",
			d.NodeA, d.NodeB, d.HostPort)
	}

	return cfg, nil
}

// PortDrift 描述 monitor.nodes 中 URL 端口与 public_port 声明不一致的节点。
type PortDrift struct {
	Name       string
	URLPort    int
	PublicPort int
}

// DuplicateEndpoint 描述两个不同节点撞在同一 host:port（同宿主多实例端口串台）。
type DuplicateEndpoint struct {
	HostPort string
	NodeA    string
	NodeB    string
}

// CheckPortDrift 校验 monitor.nodes 的端口自洽性。
// 懒猫云同一台 NAT 主机上可以挂多台实例（HKG 就是 #10674 + #10919，端口 25562 / 58640）：
// URL 里的端口一旦写成兄弟实例的端口，握手会打到对方的 Reality 服务并返回
// REALITY authentication failed，看起来像「公钥/ShortID 坏了」而不是「端口写错了」，
// 极易误诊。因此加载配置时做硬校验，交给调用方大声告警。
func (c *Config) CheckPortDrift() []PortDrift {
	var out []PortDrift
	for _, n := range c.Monitor.Nodes {
		if n.PublicPort <= 0 {
			continue
		}
		u, err := url.Parse(n.URL)
		if err != nil {
			continue
		}
		p, err := strconv.Atoi(u.Port())
		if err != nil {
			continue
		}
		if p != n.PublicPort {
			out = append(out, PortDrift{Name: n.Name, URLPort: p, PublicPort: n.PublicPort})
		}
	}
	return out
}

// CheckDuplicateEndpoints 检测「不同节点指向同一个 host:port」——同宿主多实例场景下
// 一旦某个节点被写成兄弟实例的公网端口，握手会打到别人的 Reality 服务，报
// 「公钥/ShortID 校验失败」，看起来像密钥坏了，实际是端口串台。
// 只在不同 UUID 或不同公钥时判定，因为同一节点冗余配置是合法的。
func (c *Config) CheckDuplicateEndpoints() []DuplicateEndpoint {
	type key struct{ hostport string }
	seen := map[key][]MonitoredNode{}
	var out []DuplicateEndpoint
	for _, n := range c.Monitor.Nodes {
		u, err := url.Parse(n.URL)
		if err != nil || u.Host == "" {
			continue
		}
		user := ""
		if u.User != nil {
			user = u.User.Username()
		}
		k := key{hostport: u.Host}
		for _, prev := range seen[k] {
			pu, perr := url.Parse(prev.URL)
			if perr != nil {
				continue
			}
			puser := ""
			if pu.User != nil {
				puser = pu.User.Username()
			}
			psid := pu.Query().Get("sid")
			curSid := u.Query().Get("sid")
			if puser != user || psid != curSid {
				out = append(out, DuplicateEndpoint{
					HostPort: u.Host,
					NodeA:    prev.Name,
					NodeB:    n.Name,
				})
			}
		}
		seen[k] = append(seen[k], n)
	}
	return out
}

// ConfigBackupDir 返回持久化配置备份目录（默认 data/config-backups，避免单文件挂载目录写穿容器层）。
func ConfigBackupDir() string {
	if d := strings.TrimSpace(os.Getenv("VPN_PROBE_CONFIG_BACKUP_DIR")); d != "" {
		return d
	}
	return filepath.Join("data", "config-backups")
}

func sanitizeBackupTag(s string) string {
	out := strings.Map(func(r rune) rune {
		switch {
		case r >= 'a' && r <= 'z', r >= 'A' && r <= 'Z', r >= '0' && r <= '9', r == '-', r == '_':
			return r
		}
		return '-'
	}, s)
	out = strings.Trim(out, "-")
	if out == "" {
		out = "config"
	}
	if len(out) > 40 {
		out = out[:40]
	}
	return out
}

// BackupConfigBeforeWrite 将原配置文件字节备份至 ConfigBackupDir（仅在目标文件已存在时备份旧内容）。
func BackupConfigBeforeWrite(path, tag string) (backupPath string, oldData []byte, existed bool, err error) {
	oldData, err = os.ReadFile(path)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return "", nil, false, nil
		}
		return "", nil, false, fmt.Errorf("read existing config before backup: %w", err)
	}
	backupDir := ConfigBackupDir()
	if err := os.MkdirAll(backupDir, 0700); err != nil {
		return "", nil, true, fmt.Errorf("create config backup dir %s: %w", backupDir, err)
	}
	base := filepath.Base(path)
	if base == "" || base == "." || base == "/" {
		base = "config.yaml"
	}
	safeTag := sanitizeBackupTag(tag)
	ts := time.Now().Format("20060102_150405")
	backupPath = filepath.Join(backupDir, fmt.Sprintf("%s.bak.%s-%s", base, ts, safeTag))
	if _, statErr := os.Stat(backupPath); statErr == nil {
		backupPath = filepath.Join(backupDir, fmt.Sprintf("%s.bak.%s.%d-%s", base, ts, time.Now().UnixNano()%1e9, safeTag))
	}
	if err := os.WriteFile(backupPath, oldData, 0600); err != nil {
		return "", nil, true, fmt.Errorf("write config backup %s: %w", backupPath, err)
	}
	return backupPath, oldData, true, nil
}

// WriteConfigInPlace 就地覆写已存在配置文件（O_WRONLY|O_TRUNC + Sync）。
// 生产环境里 config.yaml 是单文件 bind mount，rename 会触发 EBUSY，必须走就地覆写并事先备份。
func WriteConfigInPlace(path string, data []byte, perm os.FileMode) error {
	if err := checkNotGitTracked(path); err != nil {
		return err
	}
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_TRUNC, perm)
	if err != nil {
		return err
	}
	if _, err := f.Write(data); err != nil {
		_ = f.Close()
		return err
	}
	if err := f.Sync(); err != nil {
		_ = f.Close()
		return err
	}
	return f.Close()
}

func checkNotGitTracked(path string) error {
	absPath, err := filepath.Abs(path)
	if err != nil {
		return nil
	}
	dir := filepath.Dir(absPath)
	cmd := exec.Command("git", "ls-files", "--error-unmatch", filepath.Base(absPath))
	cmd.Dir = dir
	if err := cmd.Run(); err == nil {
		return fmt.Errorf("security refusal: target file '%s' is tracked by git; untrack it first with 'git rm --cached' to protect credentials", path)
	}
	return nil
}

// WriteConfigSafely 先将原文件旧字节备份到持久化备份目录，再安全写入新字节（失败就地回滚）。
func WriteConfigSafely(path string, newData []byte, perm os.FileMode, tag string) (string, error) {
	if err := checkNotGitTracked(path); err != nil {
		return "", err
	}
	backupPath, oldData, existed, err := BackupConfigBeforeWrite(path, tag)
	if err != nil {
		return "", err
	}
	if existed {
		if err := WriteConfigInPlace(path, newData, perm); err != nil {
			_ = WriteConfigInPlace(path, oldData, perm)
			return backupPath, fmt.Errorf("write config in place: %w (rolled back)", err)
		}
		return backupPath, nil
	}
	dir := filepath.Dir(path)
	if dir != "" && dir != "." {
		if err := os.MkdirAll(dir, 0755); err != nil {
			return "", fmt.Errorf("create config dir: %w", err)
		}
	}
	f, err := os.OpenFile(path, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, perm)
	if err != nil {
		return "", fmt.Errorf("create config file: %w", err)
	}
	if _, err := f.Write(newData); err != nil {
		_ = f.Close()
		return "", fmt.Errorf("write config file: %w", err)
	}
	if err := f.Sync(); err != nil {
		_ = f.Close()
		return "", fmt.Errorf("sync config file: %w", err)
	}
	if err := f.Close(); err != nil {
		return "", fmt.Errorf("close config file: %w", err)
	}
	return "", nil
}

// SaveConfig 将配置写回持久化文件 (供动态修改 SubStore、节点与监控参数使用)
// 包含安全防护：
// 1. 检查目标文件是否被 Git 跟踪，如果是则拒绝写入，防止凭据意外进入版本控制
// 2. 写入前将原配置旧字节备份至 VPN_PROBE_CONFIG_BACKUP_DIR（默认 data/config-backups）
// 3. 对已有文件走 O_TRUNC 就地覆写 + fsync（兼容 Docker 单文件 bind mount），写失败自动回滚
func SaveConfig(path string, cfg *Config) error {
	if path == "" {
		path = "config.yaml"
	}

	// 安全校验：拒绝写入已被 Git 跟踪的文件
	if err := checkNotGitTracked(path); err != nil {
		return err
	}

	data, err := yaml.Marshal(cfg)
	if err != nil {
		return fmt.Errorf("marshal config: %w", err)
	}

	_, err = WriteConfigSafely(path, data, 0600, "save-config")
	return err
}

// Clone 返回 Config 的深拷贝（复制所有切片字段，供并发安全的配置持久化快照使用）。
func (c *Config) Clone() *Config {
	if c == nil {
		return nil
	}
	cp := *c
	if c.Monitor.Nodes != nil {
		cp.Monitor.Nodes = append([]MonitoredNode(nil), c.Monitor.Nodes...)
	}
	if c.Monitor.ResidentialNodes != nil {
		cp.Monitor.ResidentialNodes = append([]MonitoredNode(nil), c.Monitor.ResidentialNodes...)
	}
	if c.SubStore.ExternalSources != nil {
		cp.SubStore.ExternalSources = append([]string(nil), c.SubStore.ExternalSources...)
	}
	if c.SubStore.Domains != nil {
		cp.SubStore.Domains = append([]string(nil), c.SubStore.Domains...)
	}
	if c.SubStore.ShareDomains != nil {
		cp.SubStore.ShareDomains = append([]string(nil), c.SubStore.ShareDomains...)
	}
	if c.VPSInstances != nil {
		cp.VPSInstances = make([]VPSInstanceConfig, len(c.VPSInstances))
		for i, inst := range c.VPSInstances {
			cp.VPSInstances[i] = inst
			if inst.NATPorts != nil {
				cp.VPSInstances[i].NATPorts = append([]int(nil), inst.NATPorts...)
			}
		}
	}
	return &cp
}
