package vpsmgr

import "time"

// VPSInstance VPS 节点基础配置
type VPSInstance struct {
	ID          string `json:"id"`
	Name        string `json:"name"`
	IP          string `json:"ip"`
	SSHPort     int    `json:"ssh_port"`
	SSHUser     string `json:"ssh_user"`
	SSHPassword string `json:"ssh_password"`
	SSHKey      string `json:"ssh_key,omitempty"`
	ProviderID  string `json:"provider_id"`
	IsNAT       bool   `json:"is_nat"`
	ExecMode    string `json:"exec_mode,omitempty"` // "ssh" | "hub"（hub = 经 :3338 WebSocket PTY 执行）
	NATPorts    []int  `json:"nat_ports,omitempty"`
	Status      string `json:"status"`
	Region      string `json:"region"`
	Category    string `json:"category,omitempty"` // 懒猫云分类：固定出口 | 全球家宽
	Package     string `json:"package,omitempty"`  // 套餐名（权威依据）：Global Basic / HKG-Premium 3
	Plan        string `json:"plan,omitempty"`     // 方案名（权威依据）：Global Basic / HKG-Premium Basic
	Node        string `json:"node,omitempty"`     // 宿主节点：HKG-3 / Global-JP-Entrance
	PortLimit   int    `json:"port_limit,omitempty"`
	PortCount   int    `json:"port_count,omitempty"`
	Source             string `json:"source,omitempty"`               // "manual" | "hub" | "config"
	Disabled           bool   `json:"disabled,omitempty"`             // hub 实例被用户移除时置 true，避免下次同步又冒出来
	SSHHostFingerprint string `json:"ssh_host_fingerprint,omitempty"` // 可选的 SSH 公钥 SHA256 指纹
}

// HubInstance 是控制面 /api/instances 的原始条目（已脱敏，不含密码）
type HubInstance struct {
	ProviderID string `json:"provider_id"`
	ID         string `json:"id"`
	Name       string `json:"name"`
	IP         string `json:"ip"`
	SSHPort    int    `json:"ssh_port"`
	Category   string `json:"category"`
	Package    string `json:"package"`
	Plan       string `json:"plan"`
	Node       string `json:"node"`
	Region     string `json:"region"`
	Status     string `json:"status"`
	Managed    bool   `json:"managed"`
}

// BackupSnapshot VPS 配置文件或数据库的历史快照
type BackupSnapshot struct {
	ID        string `json:"id"`
	FileName  string `json:"file_name"`
	FilePath  string `json:"file_path"`
	CreatedAt string `json:"created_at"`
	SizeBytes int64  `json:"size_bytes"`
}

// SmokeTestResult 软件升级后内置沙箱真实出网冒烟测试结果
type SmokeTestResult struct {
	Success   bool   `json:"success"`
	LatencyMs int64  `json:"latency_ms"`
	TestedAt  string `json:"tested_at"`
	ExitIP    string `json:"exit_ip,omitempty"`
	Message   string `json:"message,omitempty"`
	Error     string `json:"error,omitempty"`
}

// ManagedAppInfo 同主机上运行的单个受管组件详情（支持 sing-box / 3x-ui / xray / sub-store 共存）
type ManagedAppInfo struct {
	AppType        string `json:"app_type"` // "sing-box" | "3x-ui" | "xray" | "sub-store"
	DeployMode     string `json:"deploy_mode"`
	ContainerName  string `json:"container_name,omitempty"`
	ConfigPath     string `json:"config_path,omitempty"`
	CurrentVersion string `json:"current_version"`
	LatestVersion  string `json:"latest_version"`
	HasUpdate      bool   `json:"has_update"`
	Status         string `json:"status"` // "running" | "installed_stopped" | "stopped"
}

// ExtractedProxy 从远端主机 sing-box / xray / 3x-ui 配置抽取出的结构化入站节点信息
type ExtractedProxy struct {
	Port       int    `json:"port"`
	PublicPort int    `json:"public_port,omitempty"`
	Protocol   string `json:"protocol"`
	Security   string `json:"security,omitempty"`
	Network    string `json:"network,omitempty"`
	SNI        string `json:"sni,omitempty"`
	UUID       string `json:"uuid,omitempty"`
	PublicKey  string `json:"public_key,omitempty"`
	ShortID    string `json:"short_id,omitempty"`
	Path       string `json:"path,omitempty"`
	Flow       string `json:"flow,omitempty"`
	Remark     string `json:"remark,omitempty"`
	Method     string `json:"method,omitempty"`
	Password   string `json:"password,omitempty"`
	Link       string `json:"link,omitempty"`
}

// SoftwareInfo VPS 上运行的代理软件详情与生命周期信息
type SoftwareInfo struct {
	InstanceID     string            `json:"instance_id"`
	InstanceName   string            `json:"instance_name"`
	IP             string            `json:"ip"`
	ProviderID     string            `json:"provider_id,omitempty"`
	Category       string            `json:"category,omitempty"`
	Package        string            `json:"package,omitempty"`
	Plan           string            `json:"plan,omitempty"`
	Node           string            `json:"node,omitempty"`
	ExecMode       string            `json:"exec_mode,omitempty"`
	IsNAT          bool              `json:"is_nat,omitempty"`
	PortLimit      int               `json:"port_limit,omitempty"`
	PortCount      int               `json:"port_count,omitempty"`
	SoftwareType   string            `json:"software_type"` // "sing-box" | "3x-ui" | "xray" | "sub-store" | "none"
	DeployMode     string            `json:"deploy_mode"`   // "docker" | "native" | "none"
	ContainerName  string            `json:"container_name,omitempty"`
	ImageID        string            `json:"image_id,omitempty"`
	ConfigPath     string            `json:"config_path,omitempty"`
	CurrentVersion string            `json:"current_version"`
	LatestVersion  string            `json:"latest_version"`
	ReleaseDate    string            `json:"release_date"`
	HasUpdate      bool              `json:"has_update"`
	ActivePorts    []int             `json:"active_ports"`
	Status         string            `json:"status"`                // "running" | "stopped" | "not_installed" | "unreachable"
	InitSystem     string            `json:"init_system,omitempty"` // "openrc" | "systemd" | "unknown"
	ErrorMessage   string            `json:"error_message,omitempty"`
	LastCheckedAt  string            `json:"last_checked_at"`
	Backups        []*BackupSnapshot `json:"backups,omitempty"`
	LastSmokeTest  *SmokeTestResult  `json:"last_smoke_test,omitempty"`
	ManagedApps    []*ManagedAppInfo `json:"managed_apps,omitempty"`
	Proxies        []*ExtractedProxy `json:"proxies,omitempty"`
	// VLESSUrl 由配置抽取或 config.yaml monitor.nodes 回填，仅对线路机生效
	VLESSUrl string `json:"vless_url,omitempty"`
	// NodeName 由 config.yaml monitor.nodes 匹配得到的节点名（用于前端标识）
	NodeName string `json:"node_name,omitempty"`
}

// ReleaseInfo 上游 GitHub Release 信息
type ReleaseInfo struct {
	Repo        string    `json:"repo"`
	TagName     string    `json:"tag_name"`
	Version     string    `json:"version"`
	Name        string    `json:"name"`
	PublishedAt string    `json:"published_at"`
	HTMLURL     string    `json:"html_url"`
	CachedAt    time.Time `json:"cached_at"`
}

// BlockedAnalysisResult 节点墙况深度计算与分类诊断结果
type BlockedAnalysisResult struct {
	NodeName          string `json:"node_name"`
	ServerIP          string `json:"server_ip"`
	ServerPort        int    `json:"server_port"`
	Protocol          string `json:"protocol"`
	FaultType         string `json:"fault_type"` // "PORT_BLOCKED", "SERVER_BLOCKED", "PROTOCOL_MISMATCH", "MACHINE_DOWN", "HEALTHY"
	DomesticTCP       bool   `json:"domestic_tcp"`
	AbroadTCP         bool   `json:"abroad_tcp"`
	DomesticPing      bool   `json:"domestic_ping"`
	AbroadRTTMs       int64  `json:"abroad_rtt_ms"`
	AbroadSource      string `json:"abroad_source"`
	DiagnosticMessage string `json:"diagnostic_message"`
	RecommendedAction string `json:"recommended_action"`
	CanAutoHealPort   bool   `json:"can_auto_heal_port"`
	CanRelayRescue    bool   `json:"can_relay_rescue"`
}

// PortHealRequest 换端口请求体
type PortHealRequest struct {
	NodeName   string `json:"node_name"`
	TargetPort int    `json:"target_port,omitempty"` // 为 0 则自动在 20000-60000 生成安全随机高位端口
}

// PortHealResponse 换端口自愈响应
type PortHealResponse struct {
	Success      bool   `json:"success"`
	NodeName     string `json:"node_name"`
	OldPort      int    `json:"old_port"`
	NewPort      int    `json:"new_port"`
	NewURL       string `json:"new_url"`
	SubStoreSync bool   `json:"substore_synced"`
	ConfigSync   bool   `json:"config_synced"`
	Message      string `json:"message"`
}

// LifecycleActionRequest 容器生命周期操作请求 (start, stop, restart, backup)
type LifecycleActionRequest struct {
	VPSID         string `json:"vps_id"`
	Action        string `json:"action"` // "start" | "stop" | "restart" | "backup"
	Software      string `json:"software,omitempty"`
	ContainerName string `json:"container_name,omitempty"`
}

// LifecycleRestoreRequest 容器快照还原请求
type LifecycleRestoreRequest struct {
	VPSID         string `json:"vps_id"`
	SnapshotID    string `json:"snapshot_id"`
	Software      string `json:"software,omitempty"`
	ContainerName string `json:"container_name,omitempty"`
}

// SafeUpgradeRequest 安全升级请求
type SafeUpgradeRequest struct {
	VPSID         string `json:"vps_id"`
	Software      string `json:"software,omitempty"`
	ContainerName string `json:"container_name,omitempty"`
	NodeName      string `json:"node_name,omitempty"`
}

// SafeUpgradeResponse 安全升级响应
type SafeUpgradeResponse struct {
	Success         bool             `json:"success"`
	VPSID           string           `json:"vps_id"`
	IP              string           `json:"ip"`
	SoftwareType    string           `json:"software_type"`
	PreviousVersion string           `json:"previous_version"`
	CurrentVersion  string           `json:"current_version"`
	RolledBack      bool             `json:"rolled_back"`
	RollbackReason  string           `json:"rollback_reason,omitempty"`
	BackupCreated   string           `json:"backup_created,omitempty"`
	SmokeTest       *SmokeTestResult `json:"smoke_test,omitempty"`
	Message         string           `json:"message"`
}

// RegisterInstanceRequest 纳管/注册全新 VPS 或 NAT VPS 请求
type RegisterInstanceRequest struct {
	Name        string `json:"name"`
	IP          string `json:"ip"`
	SSHPort     int    `json:"ssh_port"`
	SSHUser     string `json:"ssh_user"`
	SSHPassword string `json:"ssh_password"`
	SSHKey      string `json:"ssh_key,omitempty"`
	ProviderID  string `json:"provider_id,omitempty"`
	IsNAT       bool   `json:"is_nat"`
	ExecMode    string `json:"exec_mode,omitempty"` // "ssh" | "hub"（hub = 经 :3338 WebSocket PTY 执行）
	NATPorts    []int  `json:"nat_ports,omitempty"`
	Region      string `json:"region,omitempty"`
}

// UninstallRequest 彻底卸载指定 VPS 代理容器请求
type UninstallRequest struct {
	VPSID         string `json:"vps_id"`
	CleanSubStore bool   `json:"clean_substore"` // 默认 true
	RemoveData    bool   `json:"remove_data"`    // 默认 true
}

// UninstallResponse 卸载响应
type UninstallResponse struct {
	Success              bool     `json:"success"`
	VPSID                string   `json:"vps_id"`
	IP                   string   `json:"ip"`
	CleanedContainers    []string `json:"cleaned_containers"`
	CleanedDirectories   []string `json:"cleaned_directories"`
	SubStoreRemovedCount int      `json:"substore_removed_count"`
	Message              string   `json:"message"`
}

// DeployVLESSRequest 一键部署 VLESS+Reality 线路机请求
type DeployVLESSRequest struct {
	VPSID      string `json:"vps_id"`
	NodeName   string `json:"node_name,omitempty"`
	ListenPort int    `json:"listen_port,omitempty"`
	SNI        string `json:"sni,omitempty"`
	SkipSmoke  bool   `json:"skip_smoke,omitempty"`
}

// DeployVLESSResponse 一键部署 VLESS+Reality 线路机响应
type DeployVLESSResponse struct {
	Success        bool             `json:"success"`
	VPSID          string           `json:"vps_id"`
	IP             string           `json:"ip"`
	NodeName       string           `json:"node_name"`
	ListenPort     int              `json:"listen_port"`
	PublicPort     int              `json:"public_port"`
	MappingID      int              `json:"mapping_id,omitempty"`
	DeployMode     string           `json:"deploy_mode"` // "hub-native" | "ssh-docker" | "ssh-native"
	VLESSURL       string           `json:"vless_url"`
	SmokeTest      *SmokeTestResult `json:"smoke_test,omitempty"`
	RetriedNAT     bool             `json:"retried_nat,omitempty"`
	ConfigSynced   bool             `json:"config_synced"`
	MonitorSynced  bool             `json:"monitor_synced"`
	SubStoreSynced bool             `json:"substore_synced"`
	Message        string           `json:"message"`
}
