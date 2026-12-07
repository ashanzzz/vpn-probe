package vpsmgr

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"os"
	"path"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"vpn-probe/internal/config"
	"vpn-probe/internal/logger"
	"vpn-probe/internal/model"
	"vpn-probe/internal/substore"
)

type NodeProbeFunc func(ctx context.Context, link string) *model.NodeProbeResult

type Manager struct {
	vpsHubURL         string
	vpsHubUser        string
	vpsHubPass        string
	hubMu             sync.RWMutex
	hubLastSync       time.Time
	hubLastErr        string
	testHubCache      []HubInstance
	instances         []*VPSInstance
	instancesMu       sync.RWMutex
	store             *InstanceStore
	vpsCache          []*SoftwareInfo
	vpsCacheTime      time.Time
	vpsCacheMu        sync.RWMutex
	vpsRefreshing     atomic.Bool
	detector          *Detector
	ghChecker         *GitHubChecker
	healer            *AutoHealer
	backupMgr         *BackupManager
	substoreClient    *substore.Client
	configPath        string
	probeFunc         NodeProbeFunc
	probeMu           sync.RWMutex
	onNodeAdded       func(node config.MonitoredNode)
	substoreSmokeFunc func(ctx context.Context) error

	// 托管即自动上线（默认开启，vps_hub.disable_auto_provision=true 可关闭）
	autoProvisionDisabled bool
	autoProvisionMu       sync.Mutex
	autoProvisionInflight map[string]bool
	autoProvisionLastTry  map[string]time.Time
	// 可注入的部署函数，便于单测不触达真实机器
	autoProvisionFn func(ctx context.Context, vpsID string) (*DeployVLESSResponse, error)

	// 家宽总网关异步单飞自愈状态（与线路机 AutoHealer 物理隔离）
	resiHealMu     sync.Mutex
	resiHealStatus ResidentialHealStatus
	resiHealLastAt map[string]time.Time
}

// SetSubStoreSmokeFunc 注册 Sub-Store 升级后的真实健康校验函数。
func (m *Manager) SetSubStoreSmokeFunc(fn func(ctx context.Context) error) {
	m.probeMu.Lock()
	defer m.probeMu.Unlock()
	m.substoreSmokeFunc = fn
}

func (m *Manager) getSubStoreSmokeFunc() func(ctx context.Context) error {
	m.probeMu.RLock()
	defer m.probeMu.RUnlock()
	return m.substoreSmokeFunc
}

// SetOnNodeAdded 注册新部署线路机的热上线回调（写入 Scheduler 与触发五维同步）。
func (m *Manager) SetOnNodeAdded(fn func(node config.MonitoredNode)) {
	m.hubMu.Lock()
	defer m.hubMu.Unlock()
	m.onNodeAdded = fn
}

// SetOnURLUpdated 注册换端口后的热更新回调。
func (m *Manager) SetOnURLUpdated(fn func(oldURL, newURL string)) {
	if m.healer != nil {
		m.healer.SetOnURLUpdated(fn)
	}
}

// SetProbeFunc 注入沙箱冒烟测试函数
func (m *Manager) SetProbeFunc(fn NodeProbeFunc) {
	m.probeMu.Lock()
	defer m.probeMu.Unlock()
	m.probeFunc = fn
}

// SetInstancesForTest 注入单测实例列表
func (m *Manager) SetInstancesForTest(insts []*VPSInstance) {
	m.instancesMu.Lock()
	cloned := make([]*VPSInstance, len(insts))
	for idx, inst := range insts {
		clone := *inst
		cloned[idx] = &clone
	}
	m.instances = cloned
	m.instancesMu.Unlock()

	m.vpsCacheMu.Lock()
	m.vpsCache = nil
	m.vpsCacheTime = time.Time{}
	m.vpsCacheMu.Unlock()
}

// SetDetectorForTest 注入单测探查器
func (m *Manager) SetDetectorForTest(det *Detector) {
	m.detector = det
	m.backupMgr = NewBackupManager(det)
	if m.healer != nil {
		m.healer.detector = det
	}
}

func (m *Manager) getProbeFunc() NodeProbeFunc {
	m.probeMu.RLock()
	defer m.probeMu.RUnlock()
	return m.probeFunc
}

// SetVPSHubConfig 设置 VPS Hub 访问参数 (线程安全，支持动态热修改与单测注入)
func (m *Manager) SetVPSHubConfig(url, user, pass string) {
	m.hubMu.Lock()
	m.vpsHubURL = url
	m.vpsHubUser = user
	m.vpsHubPass = pass
	m.hubMu.Unlock()

	if url != "" && m.detector != nil {
		hubClient := NewHubClient(url, user, pass)
		m.detector.SetHubClient(hubClient)
		m.detector.SetHubExecutor(func(ctx context.Context, instanceID, cmd string, timeout time.Duration) (string, error) {
			return hubClient.Exec(ctx, instanceID, cmd, timeout)
		})
	}
}

func (m *Manager) getVPSHubConfig() (string, string, string) {
	m.hubMu.RLock()
	defer m.hubMu.RUnlock()
	return m.vpsHubURL, m.vpsHubUser, m.vpsHubPass
}

func NewManager(cfg *config.Config, sc *substore.Client, configPath string) *Manager {
	gh := NewGitHubChecker()
	det := NewDetector(gh)
	heal := NewAutoHealer(det, sc, configPath)
	if cfg != nil && cfg.SubStore.SelfSubName != "" {
		heal.SetSelfSubName(cfg.SubStore.SelfSubName)
	}

	var vpsHubURL, vpsHubUser, vpsHubPass string
	if cfg != nil {
		vpsHubURL = cfg.VPSHub.URL
		vpsHubUser = cfg.VPSHub.Username
		vpsHubPass = cfg.VPSHub.Password
	}
	if env := os.Getenv("VPS_HUB_URL"); env != "" {
		vpsHubURL = env
	}
	if env := os.Getenv("VPS_HUB_USER"); env != "" {
		vpsHubUser = env
	}
	if env := os.Getenv("VPS_HUB_PASS"); env != "" {
		vpsHubPass = env
	}

	var loadedInstances []*VPSInstance
	if cfg != nil {
		for _, vc := range cfg.VPSInstances {
			sshPort := vc.SSHPort
			if sshPort <= 0 {
				sshPort = 22
			}
			sshUser := vc.SSHUser
			if sshUser == "" {
				sshUser = "root"
			}
			loadedInstances = append(loadedInstances, &VPSInstance{
				ID:          vc.ID,
				Name:        vc.Name,
				IP:          vc.IP,
				SSHPort:     sshPort,
				SSHUser:     sshUser,
				SSHPassword: vc.SSHPassword,
				SSHKey:      vc.SSHKey,
				ProviderID:  vc.ProviderID,
				Status:      vc.Status,
				Region:      vc.Region,
				IsNAT:       vc.IsNAT,
				NATPorts:    append([]int(nil), vc.NATPorts...),
			})
		}
	}

	m := &Manager{
		vpsHubURL:      vpsHubURL,
		vpsHubUser:     vpsHubUser,
		vpsHubPass:     vpsHubPass,
		instances:      loadedInstances,
		detector:       det,
		ghChecker:      gh,
		healer:         heal,
		backupMgr:      NewBackupManager(det),
		substoreClient: sc,
		configPath:     configPath,
		store:          NewInstanceStore(defaultStorePath(configPath)),
	}

	// 先加载落盘的手动/hub 实例，再让 hub 同步在其上合并，避免重启丢失用户手工添加的机器
	m.loadPersisted()

	// 若配置了 VPS Hub，注入 WebSocket PTY 执行器并异步同步实例（无任何源码硬编码凭据）
	if vpsHubURL != "" {
		hubClient := NewHubClient(vpsHubURL, vpsHubUser, vpsHubPass)
		det.SetHubClient(hubClient)
		det.SetHubExecutor(func(ctx context.Context, instanceID, cmd string, timeout time.Duration) (string, error) {
			return hubClient.Exec(ctx, instanceID, cmd, timeout)
		})
		// 先同步 Hub 实例，再预热软件巡检缓存：
		// 否则首次打开「VPS 资产」页面要走冷启动全量 SSH（实测 40s+）。
		go func() {
			m.refreshFromVPSHub()
			m.RefreshVPSInstancesAsync()
		}()
	}

	m.autoProvisionInflight = make(map[string]bool)
	m.autoProvisionLastTry = make(map[string]time.Time)
	if cfg != nil {
		m.autoProvisionDisabled = cfg.VPSHub.DisableAutoProvision
	}

	return m
}

// refreshFromVPSHub 从 Unraid VPS Hub API 同步最新实例与凭据
func (m *Manager) refreshFromVPSHub() {
	hubURL, hubUser, hubPass := m.getVPSHubConfig()
	if hubURL == "" {
		return
	}
	client := &http.Client{Timeout: 12 * time.Second}
	defer client.CloseIdleConnections()

	// 1. 登录 VPS Hub 获取 Token
	loginPayload, _ := json.Marshal(map[string]string{
		"username": hubUser,
		"password": hubPass,
	})
	req, err := http.NewRequest("POST", strings.TrimRight(hubURL, "/")+"/api/auth/login", strings.NewReader(string(loginPayload)))
	if err != nil {
		logger.Warnf("[VPS-HUB] Build login request failed: %v", err)
		return
	}
	req.Header.Set("Content-Type", "application/json")

	resp, err := client.Do(req)
	if err != nil {
		logger.Warnf("[VPS-HUB] Login failed (%s): %v", hubURL, err)
		return
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		logger.Warnf("[VPS-HUB] Login returned HTTP %d", resp.StatusCode)
		return
	}

	var loginRes struct {
		Token string `json:"token"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&loginRes); err != nil || loginRes.Token == "" {
		logger.Warnf("[VPS-HUB] Login decode empty token: %v", err)
		return
	}

	// 2. 拉取实例列表
	instReq, err := http.NewRequest("GET", strings.TrimRight(hubURL, "/")+"/api/instances", nil)
	if err != nil {
		return
	}
	instReq.Header.Set("Authorization", "Bearer "+loginRes.Token)

	instResp, err := client.Do(instReq)
	if err != nil {
		logger.Warnf("[VPS-HUB] Fetch /api/instances failed: %v", err)
		return
	}
	defer instResp.Body.Close()
	if instResp.StatusCode != http.StatusOK {
		logger.Warnf("[VPS-HUB] Fetch /api/instances HTTP %d", instResp.StatusCode)
		return
	}

	var hubData struct {
		Instances []*struct {
			ID           string `json:"id"`
			Name         string `json:"name"`
			IP           string `json:"ip"`
			SSHPort      int    `json:"ssh_port"`
			SSHUser      string `json:"ssh_user"`
			SSHPassword  string `json:"ssh_password"`
			RootPassword string `json:"root_password"`
			ProviderID   string `json:"provider_id"`
			Status       string `json:"status"`
			Region       string `json:"region"`
			Category     string `json:"category"`
			Package      string `json:"package"`
			Plan         string `json:"plan"`
			Node         string `json:"node"`
			PortLimit    int    `json:"port_limit"`
			PortCount    int    `json:"port_count"`
		} `json:"instances"`
	}
	if err := json.NewDecoder(instResp.Body).Decode(&hubData); err != nil {
		return
	}

	m.instancesMu.Lock()
	defer m.instancesMu.Unlock()

	for _, hi := range hubData.Instances {
		if hi == nil || hi.IP == "" {
			continue
		}
		probeInst := &VPSInstance{ID: hi.ID, Name: hi.Name, IP: hi.IP, ProviderID: hi.ProviderID,
			Category: hi.Category, Package: hi.Package, Plan: hi.Plan, Node: hi.Node}
		if hi.ProviderID == "lazycat" && IsLazyCatResidential(probeInst) {
			// 若历史上曾混入同 ID/IP 的非固定出口懒猫云实例（如全球家宽），立即从可托管列表剔除
			filtered := m.instances[:0]
			for _, existing := range m.instances {
				if existing != nil && existing.ProviderID == "lazycat" && ((hi.ID != "" && existing.ID == hi.ID) || (hi.IP != "" && existing.IP == hi.IP)) {
					continue
				}
				filtered = append(filtered, existing)
			}
			m.instances = filtered
			continue // 全球家宽网关不属于可托管线路机；固定出口（如 HKG-3）必须纳入
		}
		pass := hi.SSHPassword
		if pass == "" {
			pass = hi.RootPassword
		}
		sshPort := hi.SSHPort
		if sshPort <= 0 && hi.ProviderID != "lazycat" {
			sshPort = 22
		}
		sshUser := hi.SSHUser
		if sshUser == "" {
			sshUser = "root"
		}

		// 按 ID 合并：多 NAT 固定出口实例可能共用同一个公网 IP，
		// 用 IP 当键会把兄弟实例互相覆盖。
		// IP 仅在历史条目（无 ID / 无来源）上兜底，用于把老的 config 条目迁移成 hub 条目。
		idx := -1
		if hi.ID != "" {
			for j, inst := range m.instances {
				if inst.ID == hi.ID {
					idx = j
					break
				}
			}
		}
		if idx < 0 {
			for j, inst := range m.instances {
				if canMergeByIP(inst, hi.IP) {
					idx = j
					break
				}
			}
		}

		// 更新或追加 (采用 Copy-on-Write 替换指针，避免与其他并发读取的 Goroutine 发生 Data Race)
		if idx >= 0 {
			updatedInst := *m.instances[idx]
			if hi.ID != "" {
				updatedInst.ID = hi.ID
			}
			updatedInst.Name = hi.Name
			updatedInst.IP = hi.IP
			updatedInst.SSHPort = sshPort
			updatedInst.SSHUser = sshUser
			if pass != "" {
				updatedInst.SSHPassword = pass
			}
			updatedInst.ProviderID = hi.ProviderID
			updatedInst.Category = hi.Category
			updatedInst.Package = hi.Package
			updatedInst.Plan = hi.Plan
			updatedInst.Node = hi.Node
			updatedInst.Status = hi.Status
			updatedInst.Region = hi.Region
			updatedInst.PortLimit = hi.PortLimit
			updatedInst.PortCount = hi.PortCount
			updatedInst.IsNAT = hi.ProviderID == "lazycat"
			updatedInst.ExecMode = "hub"
			if updatedInst.Source == "" {
				updatedInst.Source = "hub"
			}
			m.instances[idx] = &updatedInst
			continue
		}

		m.instances = append(m.instances, &VPSInstance{
			ID:          hi.ID,
			Name:        hi.Name,
			IP:          hi.IP,
			SSHPort:     sshPort,
			SSHUser:     sshUser,
			SSHPassword: pass,
			ProviderID:  hi.ProviderID,
			Category:    hi.Category,
			Package:     hi.Package,
			Plan:        hi.Plan,
			Node:        hi.Node,
			PortLimit:   hi.PortLimit,
			PortCount:   hi.PortCount,
			IsNAT:       hi.ProviderID == "lazycat",
			ExecMode:    "hub",
			Status:      hi.Status,
			Region:      hi.Region,
			Source:      "hub",
		})
	}
}

// canMergeByIP 允许"同一台机器"的 IP 兜底合并，但只对尚未标记来源的历史/配置实例生效。
// hub 来源的实例必须严格按 ID 匹配——多个固定出口实例可能共用同一个公网 IP，
// 按 IP 合并会把同宿主的兄弟实例互相覆盖。
func canMergeByIP(inst *VPSInstance, ip string) bool {
	if inst == nil || inst.IP == "" || inst.IP != ip {
		return false
	}
	return inst.ID == "" || inst.Source == "" || inst.Source == "config"
}

// snapshotInstances 返回托管实例的深拷贝快照（测试与只读展示用）。
func (m *Manager) snapshotInstances() []*VPSInstance {
	m.instancesMu.RLock()
	defer m.instancesMu.RUnlock()
	out := make([]*VPSInstance, len(m.instances))
	for i, inst := range m.instances {
		clone := *inst
		out[i] = &clone
	}
	return out
}

// ListVPSInstances 优先返回短期缓存，避免前端/接口因逐台 SSH 阻塞超时；缓存过期时带 5s 有界超时刷新并后台异步更新
func (m *Manager) ListVPSInstances(ctx context.Context) []*SoftwareInfo {
	m.vpsCacheMu.RLock()
	hasCache := len(m.vpsCache) > 0
	cacheAge := time.Since(m.vpsCacheTime)
	if hasCache {
		// stale-while-revalidate：有缓存就立刻返回，绝不把接口卡在逐台 SSH 上。
		// 过期后由后台异步刷新，前端下次轮询自然拿到新数据。
		cached := cloneSoftwareInfos(m.vpsCache)
		m.vpsCacheMu.RUnlock()
		if cacheAge > 30*time.Second {
			m.RefreshVPSInstancesAsync()
		}
		return cached
	}
	m.vpsCacheMu.RUnlock()

	// 冷启动：还没有任何缓存时才同步等一次（首次页面加载必需数据）
	return m.RefreshVPSInstances(ctx)
}

// RefreshVPSInstancesAsync 异步触发后台 VPS 状态刷新（防重入）
func (m *Manager) RefreshVPSInstancesAsync() {
	if !m.vpsRefreshing.CompareAndSwap(false, true) {
		return
	}
	go func() {
		defer m.vpsRefreshing.Store(false)
		ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		defer cancel()
		m.inspectAndCacheVPS(ctx)
	}()
}

// RefreshVPSInstances 同步执行有界超时(<=25s) VPS 状态探查并更新缓存
func (m *Manager) RefreshVPSInstances(ctx context.Context) []*SoftwareInfo {
	if hubURL, _, _ := m.getVPSHubConfig(); hubURL != "" {
		m.refreshFromVPSHub()
	}
	if ctx == nil {
		ctx = context.Background()
	}
	boundedCtx, cancel := context.WithTimeout(ctx, 25*time.Second)
	defer cancel()
	return m.inspectAndCacheVPS(boundedCtx)
}

func (m *Manager) inspectAndCacheVPS(ctx context.Context) []*SoftwareInfo {
	m.instancesMu.RLock()
	insts := make([]*VPSInstance, len(m.instances))
	for idx, inst := range m.instances {
		clone := *inst
		insts[idx] = &clone
	}
	m.instancesMu.RUnlock()

	if len(insts) == 0 {
		return []*SoftwareInfo{}
	}

	var wg sync.WaitGroup
	results := make([]*SoftwareInfo, len(insts))

	for i, inst := range insts {
		wg.Add(1)
		go func(idx int, target *VPSInstance) {
			defer wg.Done()
			results[idx] = m.detector.InspectVPS(ctx, target)
		}(i, inst)
	}

	wg.Wait()

	// 从 config.yaml monitor.nodes 回填节点名与配置链接，并将远端最新抽取的 VLESS 参数/端口回流至节点池与 Sub-Store
	m.reconcileAndBackfillNodes(ctx, results)

	m.vpsCacheMu.Lock()
	m.vpsCache = cloneSoftwareInfos(results)
	m.vpsCacheTime = time.Now()
	m.vpsCacheMu.Unlock()

	// 同步刷新与异步后台刷新最终都汇到这里：托管即自动上线只能挂在这个唯一出口。
	m.maybeAutoProvision(results)
	return results
}

func (m *Manager) backfillVLESSURLs(infos []*SoftwareInfo) {
	m.reconcileAndBackfillNodes(context.Background(), infos)
}

// reconcileAndBackfillNodes 从 config.yaml monitor.nodes 中按 vps_id > host:port > host 匹配节点名与 URL，
// 同时当远端实时抽取到新的 VLESS 凭据（UUID / Reality pbk / sid / fp=ios / port）时回流更新配置与 Sub-Store。
func (m *Manager) reconcileAndBackfillNodes(ctx context.Context, infos []*SoftwareInfo) {
	if m.configPath == "" {
		return
	}
	cfg, err := config.LoadConfig(m.configPath)
	if err != nil || cfg == nil {
		return
	}
	// 建立多级索引：vps_id（最权威）> host:port > host（仅当该主机只有一个节点时才用）。
	// 懒猫云同一 IP 上可以有多台 NAT 实例（共用入口 IP 但端口不同），
	// 只按 IP 匹配会让两台机器都显示同一个节点名与链接。
	type nodeEntry struct {
		name        string
		url         string
		vpsID       string
		port        int
		privatePort int
	}
	byVPSID := make(map[string]nodeEntry)
	byHostPort := make(map[string]nodeEntry)
	byHostPrivPort := make(map[string]nodeEntry)
	byHost := make(map[string][]nodeEntry)
	for _, n := range cfg.Monitor.Nodes {
		host, port, _ := parseHostPortFromURL(n.URL)
		if host == "" {
			host = extractHostFromVLESS(n.URL)
		}
		if host == "" && n.VPSID == "" {
			continue
		}
		entry := nodeEntry{
			name:        n.Name,
			url:         n.URL,
			vpsID:       n.VPSID,
			port:        n.PublicPort,
			privatePort: n.PrivatePort,
		}
		if entry.port == 0 {
			entry.port = port
		}
		if n.VPSID != "" {
			byVPSID[n.VPSID] = entry
		}
		if host != "" {
			if entry.port > 0 {
				byHostPort[fmt.Sprintf("%s:%d", host, entry.port)] = entry
			}
			if port > 0 && port != entry.port {
				byHostPort[fmt.Sprintf("%s:%d", host, port)] = entry
			}
			if n.PrivatePort > 0 {
				byHostPrivPort[fmt.Sprintf("%s:%d", host, n.PrivatePort)] = entry
			}
			byHost[host] = append(byHost[host], entry)
		}
	}

	m.instancesMu.RLock()
	instByID := make(map[string]*VPSInstance, len(m.instances))
	for _, inst := range m.instances {
		if inst != nil {
			instByID[inst.ID] = inst
		}
	}
	m.instancesMu.RUnlock()

	for _, info := range infos {
		if info == nil || info.IP == "" {
			continue
		}
		var matched *nodeEntry
		if entry, ok := byVPSID[info.InstanceID]; ok {
			e := entry
			matched = &e
		}
		if matched == nil {
			for _, px := range info.Proxies {
				if px == nil {
					continue
				}
				if px.PublicPort > 0 {
					if entry, ok := byHostPort[fmt.Sprintf("%s:%d", info.IP, px.PublicPort)]; ok {
						e := entry
						matched = &e
						break
					}
				}
				if px.Port > 0 {
					if entry, ok := byHostPort[fmt.Sprintf("%s:%d", info.IP, px.Port)]; ok {
						e := entry
						matched = &e
						break
					}
					if entry, ok := byHostPrivPort[fmt.Sprintf("%s:%d", info.IP, px.Port)]; ok {
						e := entry
						matched = &e
						break
					}
				}
			}
		}
		if matched == nil {
			for _, p := range info.ActivePorts {
				if entry, ok := byHostPort[fmt.Sprintf("%s:%d", info.IP, p)]; ok {
					e := entry
					matched = &e
					break
				}
				if entry, ok := byHostPrivPort[fmt.Sprintf("%s:%d", info.IP, p)]; ok {
					e := entry
					matched = &e
					break
				}
			}
		}
		if matched == nil {
			// 兜底：只有该 IP 上确实只有一个节点时才回填，避免张冠李戴
			if list := byHost[info.IP]; len(list) == 1 {
				e := list[0]
				matched = &e
			}
		}

		if matched != nil {
			info.NodeName = matched.name
			liveURL := selectMatchingExtractedLink(info, matched.url, matched.port, matched.privatePort)
			if liveURL != "" {
				liveURL = normalizeVLESSFragment(liveURL, matched.name)
				if shouldSyncExtractedURL(matched.url, liveURL) {
					info.VLESSUrl = liveURL
					if m.healer != nil {
						_, oldPort, _ := parseHostPortFromURL(matched.url)
						_, newPort, _ := parseHostPortFromURL(liveURL)
						if matched.url != "" {
							m.healer.SyncNodeURLUpdate(ctx, oldPort, newPort, matched.url, liveURL)
						} else {
							_ = m.healer.UpsertLocalConfigNode(matched.name, liveURL, info.InstanceID, newPort, matched.privatePort)
							if m.substoreClient != nil {
								_ = m.healer.AddNodeToSubStore(ctx, liveURL)
							}
						}
					}
					continue
				}
			}
			if matched.url != "" {
				info.VLESSUrl = matched.url
			}
			continue
		}

		// 配置中尚未登记但远端已抽取到可用 VLESS 节点：仅针对明确的非家宽托管线路机回流纳入节点池
		if info.VLESSUrl != "" && m.healer != nil && !m.autoProvisionDisabled {
			inst := instByID[info.InstanceID]
			if inst != nil && inst.ProviderID == "lazycat" && IsLazyCatTransit(inst) {
				nodeName := AutoTransitNodeName(inst)
				liveURL := normalizeVLESSFragment(info.VLESSUrl, nodeName)
				_, pubPort, _ := parseHostPortFromURL(liveURL)
				privPort := 0
				for _, px := range info.Proxies {
					if px != nil && px.Link == info.VLESSUrl {
						privPort = px.Port
						if px.PublicPort > 0 {
							pubPort = px.PublicPort
						}
						break
					}
				}
				info.NodeName = nodeName
				info.VLESSUrl = liveURL
				m.onboardDeployedTransitNode(ctx, nodeName, &DeployVLESSResponse{
					VPSID:      inst.ID,
					IP:         inst.IP,
					NodeName:   nodeName,
					ListenPort: privPort,
					PublicPort: pubPort,
					VLESSURL:   liveURL,
				})
			}
		}
	}
}

func selectMatchingExtractedLink(info *SoftwareInfo, existingURL string, cfgPubPort, cfgPrivPort int) string {
	if info == nil {
		return ""
	}
	wantTransport, wantSecurity := "", ""
	if u, err := url.Parse(existingURL); err == nil {
		wantTransport = strings.ToLower(u.Query().Get("type"))
		if wantTransport == "" {
			wantTransport = "tcp"
		}
		wantSecurity = strings.ToLower(u.Query().Get("security"))
	}
	for _, px := range info.Proxies {
		if px == nil || !strings.HasPrefix(px.Link, "vless://") {
			continue
		}
		pxNet := strings.ToLower(px.Network)
		if pxNet == "" {
			pxNet = "tcp"
		}
		if wantTransport != "" && pxNet != wantTransport {
			continue
		}
		if wantSecurity != "" && px.Security != "" && !strings.EqualFold(px.Security, wantSecurity) {
			continue
		}
		if (cfgPubPort > 0 && (px.PublicPort == cfgPubPort || px.Port == cfgPubPort)) ||
			(cfgPrivPort > 0 && px.Port == cfgPrivPort) {
			return px.Link
		}
	}
	if strings.HasPrefix(info.VLESSUrl, "vless://") {
		wantPort := cfgPubPort
		if _, ep, ok := parseHostPortFromURL(existingURL); ok && ep > 0 {
			wantPort = ep
		}
		if _, lp, ok := parseHostPortFromURL(info.VLESSUrl); ok && lp > 0 && wantPort > 0 && lp != wantPort {
			// 多代理软件共存场景（例如 sing-box 与 3x-ui xray 分别监听不同端口），
			// 未匹配到现有配置端口时禁止用另一端口的回退链接覆盖现有端口。
			return ""
		}
		if wantTransport != "" || wantSecurity != "" {
			if lu, err := url.Parse(info.VLESSUrl); err == nil {
				lt := strings.ToLower(lu.Query().Get("type"))
				if lt == "" {
					lt = "tcp"
				}
				if wantTransport != "" && lt != wantTransport {
					return ""
				}
				ls := strings.ToLower(lu.Query().Get("security"))
				if wantSecurity != "" && ls != "" && ls != wantSecurity {
					return ""
				}
			}
		}
		return info.VLESSUrl
	}
	return ""
}

func shouldSyncExtractedURL(existingURL, liveURL string) bool {
	if strings.TrimSpace(liveURL) == "" {
		return false
	}
	if strings.TrimSpace(existingURL) == "" {
		return true
	}
	eu, err1 := url.Parse(existingURL)
	lu, err2 := url.Parse(liveURL)
	if err1 != nil || err2 != nil {
		return false
	}
	if !strings.EqualFold(eu.Scheme, "vless") || !strings.EqualFold(lu.Scheme, "vless") {
		return false
	}
	et := strings.ToLower(eu.Query().Get("type"))
	lt := strings.ToLower(lu.Query().Get("type"))
	if et != "" && lt != "" && et != lt {
		return false
	}
	// Reality 必须有真实 uuid 与 pbk 才允许回流覆盖
	if strings.EqualFold(lu.Query().Get("security"), "reality") {
		if lu.User == nil || lu.User.Username() == "" || lu.Query().Get("pbk") == "" {
			return false
		}
	}
	oldUser, newUser := "", ""
	if eu.User != nil {
		oldUser = eu.User.Username()
	}
	if lu.User != nil {
		newUser = lu.User.Username()
	}
	return eu.Host != lu.Host ||
		oldUser != newUser ||
		eu.Query().Get("pbk") != lu.Query().Get("pbk") ||
		eu.Query().Get("sid") != lu.Query().Get("sid") ||
		eu.Query().Get("fp") != lu.Query().Get("fp")
}

// extractHostFromVLESS 从 vless://uuid@host:port?... 格式中提取 host 部分
func extractHostFromVLESS(rawURL string) string {
	if rawURL == "" {
		return ""
	}
	// 去掉 scheme（vless:// / ss:// 等）
	s := rawURL
	if idx := strings.Index(s, "@"); idx >= 0 {
		s = s[idx+1:]
	}
	// 去掉 path/query/fragment（取 host:port 部分）
	if idx := strings.IndexAny(s, "/?#"); idx >= 0 {
		s = s[:idx]
	}
	// 去掉端口
	host := s
	if strings.Contains(s, ":") && !strings.HasPrefix(s, "[") {
		// IPv4:port 或 host:port
		if h, _, err := splitHostPort(s); err == nil {
			host = h
		}
	}
	return strings.TrimSpace(host)
}

// splitHostPort 简单拆分 host:port，不引入 net 包（避免循环依赖）
func splitHostPort(hostport string) (host, port string, err error) {
	i := strings.LastIndex(hostport, ":")
	if i < 0 {
		return hostport, "", nil
	}
	return hostport[:i], hostport[i+1:], nil
}

func cloneSoftwareInfos(in []*SoftwareInfo) []*SoftwareInfo {
	out := make([]*SoftwareInfo, len(in))
	for i, item := range in {
		if item == nil {
			continue
		}
		c := *item
		if item.ActivePorts != nil {
			c.ActivePorts = append([]int(nil), item.ActivePorts...)
		}
		if item.ManagedApps != nil {
			c.ManagedApps = make([]*ManagedAppInfo, len(item.ManagedApps))
			for j, app := range item.ManagedApps {
				if app == nil {
					continue
				}
				ac := *app
				c.ManagedApps[j] = &ac
			}
		}
		out[i] = &c
	}
	return out
}

// GetBlockedAnalysis 对所有自建节点执行四分类深度墙况计算
func (m *Manager) GetBlockedAnalysis(probeResults []*model.NodeProbeResult) []*BlockedAnalysisResult {
	analysis := make([]*BlockedAnalysisResult, 0)
	for _, res := range probeResults {
		if !res.IsSelf {
			continue // 严格限制：仅对自建节点执行墙况计算
		}
		diagRes := m.healer.DiagnoseNode(res)
		analysis = append(analysis, diagRes)
	}
	return analysis
}

// HealPort 主动或自动触发针对指定节点的换端口自愈操作
func (m *Manager) HealPort(ctx context.Context, nodeName string, targetPort int, probeResults []*model.NodeProbeResult) (*PortHealResponse, error) {
	if m == nil || m.healer == nil {
		err := fmt.Errorf("vps auto-healer is not initialized")
		return &PortHealResponse{NodeName: nodeName, Message: err.Error()}, err
	}
	target := strings.TrimSpace(nodeName)
	var exactCandidates []*model.NodeProbeResult
	for _, r := range probeResults {
		if r == nil {
			continue
		}
		if (r.NodeID != "" && r.NodeID == target) ||
			(r.ID != "" && r.ID == target) ||
			(r.OriginalURL != "" && r.OriginalURL == target) {
			exactCandidates = []*model.NodeProbeResult{r}
			break
		}
		if r.Name == target || (r.VPSID != "" && r.VPSID == target) {
			exactCandidates = append(exactCandidates, r)
		}
	}
	var targetRes *model.NodeProbeResult
	if len(exactCandidates) == 1 {
		targetRes = exactCandidates[0]
	} else if len(exactCandidates) > 1 {
		err := fmt.Errorf("ambiguous node '%s': matched %d candidates; pass node_id or vps_id", nodeName, len(exactCandidates))
		return &PortHealResponse{NodeName: nodeName, Message: err.Error()}, err
	} else if target != "" {
		var partialMatches []*model.NodeProbeResult
		for _, r := range probeResults {
			if r != nil && strings.Contains(r.OriginalURL, target) {
				partialMatches = append(partialMatches, r)
			}
		}
		if len(partialMatches) == 1 {
			targetRes = partialMatches[0]
		} else if len(partialMatches) > 1 {
			err := fmt.Errorf("ambiguous node '%s': matched %d candidates by url; pass node_id or vps_id", nodeName, len(partialMatches))
			return &PortHealResponse{NodeName: nodeName, Message: err.Error()}, err
		}
	}

	if targetRes == nil {
		err := fmt.Errorf("node '%s' not found in self-hosted probe results", nodeName)
		return &PortHealResponse{NodeName: nodeName, Message: err.Error()}, err
	}
	if !targetRes.IsSelf {
		err := fmt.Errorf("port heal forbidden on non-self node '%s'", targetRes.Name)
		return &PortHealResponse{NodeName: targetRes.Name, Message: err.Error()}, err
	}

	matchedInst, err := m.matchInstanceForHeal(ctx, targetRes)
	if err != nil {
		return &PortHealResponse{NodeName: targetRes.Name, Message: err.Error()}, err
	}

	return m.healer.ExecutePortHeal(ctx, matchedInst, targetRes.Name, targetRes.OriginalURL, targetPort)
}

func (m *Manager) matchInstanceForHeal(ctx context.Context, targetRes *model.NodeProbeResult) (*VPSInstance, error) {
	u, err := url.Parse(targetRes.OriginalURL)
	if err != nil {
		return nil, fmt.Errorf("parse node url: %w", err)
	}
	targetIP := u.Hostname()
	targetPort, _ := strconv.Atoi(u.Port())

	vpsID := strings.TrimSpace(targetRes.VPSID)
	privPort := targetRes.PrivatePort

	// 兜底从 config.yaml 中按节点名或 URL 补充 vps_id / private_port
	if (vpsID == "" || privPort <= 0) && m.configPath != "" {
		if cfg, cfgErr := config.LoadConfig(m.configPath); cfgErr == nil && cfg != nil {
			for _, n := range cfg.Monitor.Nodes {
				if n.Name == targetRes.Name || (targetRes.OriginalURL != "" && n.URL == targetRes.OriginalURL) {
					if vpsID == "" {
						vpsID = strings.TrimSpace(n.VPSID)
					}
					if privPort <= 0 {
						privPort = n.PrivatePort
					}
					break
				}
			}
		}
	}

	m.instancesMu.RLock()
	var byID *VPSInstance
	var ipMatches []*VPSInstance
	for _, inst := range m.instances {
		if inst == nil || inst.Disabled {
			continue
		}
		if vpsID != "" && inst.ID == vpsID {
			clone := *inst
			clone.NATPorts = append([]int(nil), inst.NATPorts...)
			byID = &clone
			break
		}
		if inst.IP == targetIP {
			clone := *inst
			clone.NATPorts = append([]int(nil), inst.NATPorts...)
			ipMatches = append(ipMatches, &clone)
		}
	}
	m.instancesMu.RUnlock()

	if byID != nil {
		return byID, nil
	}
	if len(ipMatches) == 0 {
		return nil, fmt.Errorf("no matching managed VPS instance found for IP %s", targetIP)
	}
	if len(ipMatches) == 1 {
		return ipMatches[0], nil
	}

	// 同一公网 IP 存在多台 NAT 实例（例如懒猫云 #10674 与 #10919）：必须通过端口映射精确消歧，绝不盲选第一台
	var portMatches []*VPSInstance
	var candIDs []string
	for _, cand := range ipMatches {
		candIDs = append(candIDs, cand.ID)
		matchedPort := false
		if (cand.ProviderID == "lazycat" || cand.IsNAT) && m.detector != nil {
			if portsResp, portErr := m.detector.ListLazyCatPortsViaHub(ctx, cand.ID); portErr == nil && portsResp != nil {
				for _, pm := range portsResp.Ports {
					if targetPort > 0 && pm.PublicPort == targetPort {
						if privPort <= 0 || pm.PrivatePort == privPort {
							matchedPort = true
							break
						}
					} else if privPort > 0 && pm.PrivatePort == privPort {
						matchedPort = true
						break
					}
				}
			}
		}
		if !matchedPort && targetPort > 0 {
			for _, np := range cand.NATPorts {
				if np == targetPort {
					matchedPort = true
					break
				}
			}
		}
		if matchedPort {
			portMatches = append(portMatches, cand)
		}
	}
	if len(portMatches) == 1 {
		return portMatches[0], nil
	}
	return nil, fmt.Errorf("ambiguous multi-NAT host %s (%d instances: %s); bind vps_id or unique NAT port mapping before healing",
		targetIP, len(ipMatches), strings.Join(candIDs, ","))
}

// findInstance 统一根据 ID, Name 或 IP 查找 VPS 实例。
// 优先级：精确 ID → 精确 Name → 唯一 IP → 唯一名称子串。
// 懒猫云存在"两台实例共用同一公网 IP"（HKG 10919/10674），因此 IP/子串命中必须唯一，
// 否则直接返回 nil，绝不随便挑一台去执行重启/修复这种破坏性操作。
func (m *Manager) findInstance(target string) *VPSInstance {
	target = strings.TrimSpace(target)
	if target == "" {
		return nil
	}
	m.instancesMu.RLock()
	defer m.instancesMu.RUnlock()

	for _, i := range m.instances {
		if i.ID == target {
			clone := *i
			return &clone
		}
	}
	for _, i := range m.instances {
		if strings.EqualFold(i.Name, target) {
			clone := *i
			return &clone
		}
	}

	var ipMatch *VPSInstance
	for _, i := range m.instances {
		if i.IP == target {
			if ipMatch != nil {
				return nil // 同一 IP 多台机器，调用方必须用 ID 指定
			}
			clone := *i
			ipMatch = &clone
		}
	}
	if ipMatch != nil {
		return ipMatch
	}

	lower := strings.ToLower(target)
	var subMatch *VPSInstance
	for _, i := range m.instances {
		if strings.Contains(strings.ToLower(i.Name), lower) {
			if subMatch != nil {
				return nil
			}
			clone := *i
			subMatch = &clone
		}
	}
	return subMatch
}

func generateRandomUUID() string {
	b := make([]byte, 16)
	_, _ = rand.Read(b)
	b[6] = (b[6] & 0x0f) | 0x40
	b[8] = (b[8] & 0x3f) | 0x80
	return fmt.Sprintf("%08x-%04x-%04x-%04x-%012x", b[0:4], b[4:6], b[6:8], b[8:10], b[10:16])
}

func generateShortID() string {
	b := make([]byte, 4)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}

// InstallSoftware 在指定 VPS 上全自动一键部署 sing-box 或 3x-ui（懒猫云 NAT 机走 :3338 原生部署，普通主机支持 Docker/原生自动适配）
func (m *Manager) InstallSoftware(ctx context.Context, vpsID string, software string) (string, error) {
	inst := m.findInstance(vpsID)
	if inst == nil {
		return "", fmt.Errorf("VPS instance '%s' not found", vpsID)
	}
	if err := ensureTransitManageable(inst); err != nil {
		return "", err
	}

	if software == "" || software == "sing-box" {
		if NeedsHub(inst) {
			res, err := m.DeployVLESS(ctx, &DeployVLESSRequest{VPSID: inst.ID})
			if err != nil {
				return "", err
			}
			return res.Message, nil
		}
		// 非懒猫云普通主机：兼容原有 Docker / 无 Docker 原生回退逻辑
		newUUID := generateRandomUUID()
		newSID := generateShortID()
		installPort := 36564
		if inst.IsNAT && len(inst.NATPorts) > 0 {
			installPort = inst.NATPorts[0]
		}
		if envOut, envErr := m.detector.RunSSH(inst, "command -v docker >/dev/null 2>&1 && echo HAS_DOCKER || echo NO_DOCKER; uname -m"); envErr == nil && strings.Contains(envOut, "NO_DOCKER") {
			arch := "x86_64"
			if strings.Contains(envOut, "aarch64") || strings.Contains(envOut, "arm64") {
				arch = "aarch64"
			}
			nativeCmd, buildErr := buildNativeSingBoxInstallCmd(installPort, newUUID, newSID, defaultRealitySNI, arch)
			if buildErr != nil {
				return "", buildErr
			}
			out, err := m.detector.RunSSH(inst, nativeCmd)
			if err != nil {
				return out, fmt.Errorf("install native sing-box failed: %w", err)
			}
			if pubKey := extractOutputKV(out, "PUBLIC_KEY"); pubKey != "" {
				nodeName := BuildSafeTransitNodeName(inst)
				vlessURL := buildVLESSLink(newUUID, inst.IP, installPort, defaultRealitySNI, pubKey, newSID, nodeName)
				m.onboardDeployedTransitNode(ctx, nodeName, &DeployVLESSResponse{VPSID: inst.ID, IP: inst.IP, NodeName: nodeName, ListenPort: installPort, PublicPort: installPort, VLESSURL: vlessURL})
			}
			return fmt.Sprintf("Successfully installed native sing-box VLESS Reality on %s (port %d)\n%s", inst.IP, installPort, strings.TrimSpace(out)), nil
		}
		installCmd := fmt.Sprintf(`
command -v docker >/dev/null 2>&1 || curl -fsSL https://get.docker.com | sh
docker pull ghcr.io/sagernet/sing-box:latest
KEYS=$(docker run --rm ghcr.io/sagernet/sing-box:latest generate reality-keypair)
PRIV_KEY=$(echo "$KEYS" | awk '/PrivateKey/{print $2}')
PUB_KEY=$(echo "$KEYS" | awk '/PublicKey/{print $2}')
if [ -z "$PRIV_KEY" ]; then echo "failed to generate reality keypair" >&2; exit 1; fi
mkdir -p /opt/sb-mgr
cat << EOF > /opt/sb-mgr/config.json
{
  "log": {"level": "warn", "timestamp": true},
  "inbounds": [
    {
      "type": "vless",
      "tag": "vless-reality",
      "listen": "::",
      "listen_port": %d,
      "users": [
        {
          "uuid": "%s",
          "flow": "xtls-rprx-vision"
        }
      ],
      "tls": {
        "enabled": true,
        "server_name": "aws.amazon.com",
        "reality": {
          "enabled": true,
          "handshake": {
            "server": "aws.amazon.com",
            "server_port": 443
          },
          "private_key": "${PRIV_KEY}",
          "short_id": ["%s"]
        }
      }
    }
  ],
  "outbounds": [{"type": "direct", "tag": "direct"}]
}
EOF
iptables -I INPUT -p tcp --dport %d -j ACCEPT 2>/dev/null || true
docker rm -f sb-mgr 2>/dev/null
docker run -d --name sb-mgr --restart always --net=host -v /opt/sb-mgr:/etc/sing-box ghcr.io/sagernet/sing-box:latest run -c /etc/sing-box/config.json
echo "UUID=%s"
echo "PUBLIC_KEY=${PUB_KEY}"
`, installPort, newUUID, newSID, installPort, newUUID)

		out, err := m.detector.RunSSH(inst, installCmd)
		if err != nil {
			return out, fmt.Errorf("install sing-box failed: %w", err)
		}
		if pubKey := extractOutputKV(out, "PUBLIC_KEY"); pubKey != "" {
			actualUUID := extractOutputKV(out, "UUID")
			if actualUUID == "" {
				actualUUID = newUUID
			}
			nodeName := BuildSafeTransitNodeName(inst)
			vlessURL := buildVLESSLink(actualUUID, inst.IP, installPort, defaultRealitySNI, pubKey, newSID, nodeName)
			m.onboardDeployedTransitNode(ctx, nodeName, &DeployVLESSResponse{
				VPSID:      inst.ID,
				IP:         inst.IP,
				NodeName:   nodeName,
				ListenPort: installPort,
				PublicPort: installPort,
				DeployMode: "ssh-docker",
				VLESSURL:   vlessURL,
			})
		}
		m.invalidateVPSCache()
		return fmt.Sprintf("Successfully installed sing-box VLESS Reality container 'sb-mgr' on %s (port %d, uuid=%s, sid=%s)\n%s", inst.IP, installPort, newUUID, newSID, strings.TrimSpace(out)), nil
	} else if software == "3x-ui" {
		cmd := "mkdir -p /etc/x-ui && docker pull ghcr.io/mhsanaei/3x-ui:latest && docker rm -f 3x-ui 2>/dev/null || true && docker run -d --name 3x-ui --restart always --net=host -v /etc/x-ui:/etc/x-ui ghcr.io/mhsanaei/3x-ui:latest"
		out, err := m.detector.RunSSH(inst, cmd)
		if err != nil {
			return out, fmt.Errorf("install 3x-ui failed: %w", err)
		}
		m.invalidateVPSCache()
		return fmt.Sprintf("Successfully installed 3x-ui on %s", inst.IP), nil
	}

	return "", fmt.Errorf("unsupported software '%s'", software)
}

// resolveTargetSoftInfo 当同主机存在多个共存组件（如 23712 上同时有 sing-box、3x-ui、sub-store）时，
// 按指定的 software / containerName 定位目标组件并返回独立 SoftInfo 视图。
func resolveTargetSoftInfo(softInfo *SoftwareInfo, software, containerName string) *SoftwareInfo {
	if softInfo == nil {
		return nil
	}
	sw := strings.ToLower(strings.TrimSpace(software))
	cn := strings.TrimSpace(containerName)
	if sw == "" && cn == "" {
		return softInfo
	}
	for _, app := range softInfo.ManagedApps {
		if app == nil {
			continue
		}
		if (cn != "" && app.ContainerName == cn) || (sw != "" && strings.EqualFold(app.AppType, sw)) {
			focused := *softInfo
			focused.SoftwareType = app.AppType
			focused.DeployMode = app.DeployMode
			focused.ContainerName = app.ContainerName
			focused.ConfigPath = app.ConfigPath
			focused.CurrentVersion = app.CurrentVersion
			focused.LatestVersion = app.LatestVersion
			focused.HasUpdate = app.HasUpdate
			if app.Status != "" {
				focused.Status = app.Status
			}
			return &focused
		}
	}
	return softInfo
}

// UpdateSoftware 升级指定 VPS 主软件至最新版本或镜像并平滑重启
func (m *Manager) UpdateSoftware(ctx context.Context, vpsID string) (string, error) {
	return m.UpdateTargetSoftware(ctx, vpsID, "", "")
}

// UpdateTargetSoftware 升级指定 VPS 上某个具体组件（sing-box / 3x-ui / xray / sub-store）
func (m *Manager) UpdateTargetSoftware(ctx context.Context, vpsID, software, containerName string) (string, error) {
	inst := m.findInstance(vpsID)
	if inst == nil {
		return "", fmt.Errorf("VPS instance '%s' not found", vpsID)
	}
	if err := ensureTransitManageable(inst); err != nil {
		return "", err
	}

	baseInfo := m.detector.InspectVPS(ctx, inst)
	softInfo := resolveTargetSoftInfo(baseInfo, software, containerName)
	if softInfo == nil || softInfo.SoftwareType == "none" || softInfo.Status == "not_installed" {
		return "", fmt.Errorf("instance %s does not have manageable proxy software installed", inst.IP)
	}

	var updateCmd string
	if softInfo.DeployMode == "docker" {
		cName := softInfo.ContainerName
		if cName == "" {
			switch softInfo.SoftwareType {
			case "3x-ui":
				cName = "3x-ui"
			case "sub-store":
				cName = "sub-store"
			default:
				cName = "sb-mgr"
			}
		}

		if softInfo.SoftwareType == "sub-store" {
			updateCmd = fmt.Sprintf(`set -e
COMPOSE_FILE=$(docker inspect %s --format '{{index .Config.Labels "com.docker.compose.project.config_files"}}' 2>/dev/null || true)
COMPOSE_SVC=$(docker inspect %s --format '{{index .Config.Labels "com.docker.compose.service"}}' 2>/dev/null || true)
if [ -n "$COMPOSE_FILE" ] && [ -f "$COMPOSE_FILE" ] && [ -n "$COMPOSE_SVC" ]; then
  docker compose -f "$COMPOSE_FILE" pull "$COMPOSE_SVC" && docker compose -f "$COMPOSE_FILE" up -d "$COMPOSE_SVC"
else
  BIND_FLAGS=$(docker inspect %s --format '{{range .Mounts}}{{if eq .Type "bind"}} -v {{.Source}}:{{.Destination}}{{end}}{{end}}' 2>/dev/null || true)
  PORT_FLAGS=$(docker inspect %s --format '{{range $p, $conf := .HostConfig.PortBindings}}{{if $conf}} -p {{(index $conf 0).HostPort}}:{{$p}}{{end}}{{end}}' 2>/dev/null || true)
  NET_MODE=$(docker inspect %s --format '{{.HostConfig.NetworkMode}}' 2>/dev/null || echo "bridge")
  NET_FLAG="--network=${NET_MODE}"
  docker pull xream/sub-store:latest && docker rm -f %s-old 2>/dev/null || true
  docker rename %s %s-old && docker stop %s-old
  (docker run -d --name %s --restart always ${NET_FLAG} ${PORT_FLAGS} ${BIND_FLAGS} xream/sub-store:latest || (docker rm -f %s 2>/dev/null; docker rename %s-old %s; docker start %s; exit 1))
  docker rm -f %s-old 2>/dev/null || true
fi`, cName, cName, cName, cName, cName, cName, cName, cName, cName, cName, cName, cName, cName, cName, cName)
		} else if softInfo.SoftwareType == "3x-ui" {
			cfgDir := "/etc/x-ui"
			if softInfo.ConfigPath != "" {
				cfgDir = path.Dir(softInfo.ConfigPath)
			}
			updateCmd = fmt.Sprintf("docker pull ghcr.io/mhsanaei/3x-ui:latest && "+
				"docker rm -f %s-old 2>/dev/null; docker rename %s %s-old && docker stop %s-old && "+
				"(docker run -d --name %s --restart always --net=host -v %s:/etc/x-ui ghcr.io/mhsanaei/3x-ui:latest || "+
				"(docker rm -f %s 2>/dev/null; docker rename %s-old %s; docker start %s; exit 1)) && "+
				"docker rm -f %s-old",
				cName, cName, cName, cName,
				cName, cfgDir,
				cName, cName, cName, cName,
				cName)
		} else if softInfo.SoftwareType == "xray" {
			cfgDir := "/etc/v2ray-agent/docker"
			if softInfo.ConfigPath != "" {
				cfgDir = path.Dir(softInfo.ConfigPath)
			}
			updateCmd = fmt.Sprintf("docker pull ghcr.io/xtls/xray-core:latest && "+
				"docker rm -f %s-old 2>/dev/null; docker rename %s %s-old && docker stop %s-old && "+
				"(docker run -d --name %s --restart always --net=host -v %s:/etc/xray ghcr.io/xtls/xray-core:latest run -c /etc/xray/config.json || "+
				"(docker rm -f %s 2>/dev/null; docker rename %s-old %s; docker start %s; exit 1)) && "+
				"docker rm -f %s-old",
				cName, cName, cName, cName,
				cName, cfgDir,
				cName, cName, cName, cName,
				cName)
		} else {
			// 默认 sing-box
			cfgDir := fmt.Sprintf("/opt/%s", cName)
			if softInfo.ConfigPath != "" {
				cfgDir = path.Dir(softInfo.ConfigPath)
			}
			updateCmd = fmt.Sprintf("docker pull ghcr.io/sagernet/sing-box:latest && "+
				"docker rm -f %s-old 2>/dev/null; docker rename %s %s-old && docker stop %s-old && "+
				"(docker run -d --name %s --restart always --net=host -v %s:/etc/sing-box ghcr.io/sagernet/sing-box:latest run -c /etc/sing-box/config.json || "+
				"(docker rm -f %s 2>/dev/null; docker rename %s-old %s; docker start %s; exit 1)) && "+
				"docker rm -f %s-old",
				cName, cName, cName, cName,
				cName, cfgDir,
				cName, cName, cName, cName,
				cName)
		}
	} else if softInfo.DeployMode == "native" {
		rt, _ := m.detector.DetectRuntime(inst)
		switch softInfo.SoftwareType {
		case "sing-box":
			if rt.Init == "openrc" || rt.Init == "systemd" {
				// 统一走 GitHub Release 静态 tar.gz（优先 -musl）安全替换 + check -c + 监听验收 + 回滚，避免官网 deb-install.sh glibc 崩溃
				ver, verErr := m.resolveTargetVersion(ctx, softInfo)
				if verErr != nil || ver == "" {
					return "", fmt.Errorf("cannot determine target sing-box version on %s: %v", inst.IP, verErr)
				}
				port := 0
				if len(softInfo.ActivePorts) > 0 {
					port = softInfo.ActivePorts[0]
				}
				updateCmd = NativeUpdateScriptWithInit(ver, rt.Arch, rt.Init, port)
			} else {
				updateCmd = "bash -c \"$(curl -fsSL https://raw.githubusercontent.com/SagerNet/sing-box/main/install.sh)\" 2>/dev/null || true; " +
					restartCommandFor(rt.Init, "sing-box")
			}
		case "3x-ui":
			updateCmd = "x-ui update 2>/dev/null || true; " + restartCommandFor(rt.Init, "x-ui")
		case "xray":
			updateCmd = "bash -c \"$(curl -L https://github.com/XTLS/Xray-install/raw/main/install-release.sh)\" @ install 2>/dev/null || true; " +
				restartCommandFor(rt.Init, "xray")
		default:
			return "", fmt.Errorf("unsupported native software type: %s", softInfo.SoftwareType)
		}
	} else {
		return "", fmt.Errorf("instance %s does not run manageable software (detected: %s/%s)", inst.IP, softInfo.SoftwareType, softInfo.DeployMode)
	}

	out, err := m.detector.RunSSH(inst, updateCmd)
	if err != nil {
		return out, fmt.Errorf("update software on %s failed: %w (output: %s)", inst.IP, err, out)
	}

	return fmt.Sprintf("Successfully updated %s (%s) on %s to latest", softInfo.SoftwareType, softInfo.DeployMode, inst.IP), nil
}

// CreateBackup 为指定 VPS 创建配置快照
func (m *Manager) CreateBackup(ctx context.Context, vpsID string, target ...string) (*BackupSnapshot, error) {
	inst := m.findInstance(vpsID)
	if inst == nil {
		return nil, fmt.Errorf("VPS instance '%s' not found", vpsID)
	}
	if err := ensureTransitManageable(inst); err != nil {
		return nil, err
	}
	sw, cn := extractTargetArgs(target)
	softInfo := resolveTargetSoftInfo(m.detector.InspectVPS(ctx, inst), sw, cn)
	return m.backupMgr.CreateBackup(inst, softInfo)
}

// ListBackups 列出指定 VPS 当前所有历史快照
func (m *Manager) ListBackups(ctx context.Context, vpsID string, target ...string) ([]*BackupSnapshot, error) {
	inst := m.findInstance(vpsID)
	if inst == nil {
		return nil, fmt.Errorf("VPS instance '%s' not found", vpsID)
	}
	if err := ensureTransitManageable(inst); err != nil {
		return nil, err
	}
	sw, cn := extractTargetArgs(target)
	softInfo := resolveTargetSoftInfo(m.detector.InspectVPS(ctx, inst), sw, cn)
	return m.backupMgr.ListBackups(inst, softInfo)
}

// RestoreBackup 从指定快照还原配置
func (m *Manager) RestoreBackup(ctx context.Context, vpsID string, snapshotID string, target ...string) error {
	inst := m.findInstance(vpsID)
	if inst == nil {
		return fmt.Errorf("VPS instance '%s' not found", vpsID)
	}
	if err := ensureTransitManageable(inst); err != nil {
		return err
	}
	sw, cn := extractTargetArgs(target)
	softInfo := resolveTargetSoftInfo(m.detector.InspectVPS(ctx, inst), sw, cn)
	return m.backupMgr.RestoreBackup(inst, softInfo, snapshotID)
}

func extractTargetArgs(args []string) (software, container string) {
	if len(args) > 0 {
		software = args[0]
	}
	if len(args) > 1 {
		container = args[1]
	}
	return software, container
}

// PerformLifecycleAction 处理容器或服务的生命周期操作 (start, stop, restart, backup)
func (m *Manager) PerformLifecycleAction(ctx context.Context, req *LifecycleActionRequest) (string, error) {
	if req == nil || req.VPSID == "" {
		return "", fmt.Errorf("vps_id is required")
	}

	inst := m.findInstance(req.VPSID)
	if inst == nil {
		return "", fmt.Errorf("VPS instance '%s' not found", req.VPSID)
	}
	if err := ensureTransitManageable(inst); err != nil {
		return "", err
	}

	softInfo := resolveTargetSoftInfo(m.detector.InspectVPS(ctx, inst), req.Software, req.ContainerName)
	action := strings.ToLower(strings.TrimSpace(req.Action))

	switch action {
	case "backup":
		snap, err := m.backupMgr.CreateBackup(inst, softInfo)
		if err != nil {
			return "", fmt.Errorf("backup failed: %w", err)
		}
		return fmt.Sprintf("Created snapshot %s (%d bytes)", snap.FileName, snap.SizeBytes), nil

	case "start", "stop", "restart":
		var cmd string
		if softInfo.DeployMode == "native" {
			svc := softInfo.SoftwareType
			if svc == "3x-ui" {
				svc = "x-ui"
			}
			cmd = fmt.Sprintf("rc-service %s %s 2>/dev/null || systemctl %s %s 2>/dev/null || service %s %s 2>/dev/null", svc, action, action, svc, svc, action)
		} else {
			cName := softInfo.ContainerName
			if cName == "" {
				switch softInfo.SoftwareType {
				case "3x-ui":
					cName = "3x-ui"
				case "sub-store":
					cName = "sub-store"
				default:
					cName = "sb-mgr"
				}
			}
			cmd = fmt.Sprintf("docker %s %s", action, cName)
		}

		out, err := m.detector.RunSSH(inst, cmd)
		if err != nil {
			return out, fmt.Errorf("execute lifecycle action '%s' on %s failed: %w", action, inst.IP, err)
		}
		return fmt.Sprintf("Successfully executed '%s' on %s", action, inst.IP), nil

	default:
		return "", fmt.Errorf("unsupported lifecycle action: %s (allowed: start, stop, restart, backup)", req.Action)
	}
}

// PerformSafeUpgrade 安全升级：升级前自动创建配置快照，升级后执行真实出网/Sub-Store冒烟测试，若冒烟失败则原子回滚！
func (m *Manager) PerformSafeUpgrade(ctx context.Context, req *SafeUpgradeRequest) (*SafeUpgradeResponse, error) {
	if req == nil || req.VPSID == "" {
		return nil, fmt.Errorf("vps_id is required")
	}

	inst := m.findInstance(req.VPSID)
	if inst == nil {
		return nil, fmt.Errorf("VPS instance '%s' not found", req.VPSID)
	}
	if err := ensureTransitManageable(inst); err != nil {
		return nil, err
	}

	softInfo := resolveTargetSoftInfo(m.detector.InspectVPS(ctx, inst), req.Software, req.ContainerName)
	prevVer := softInfo.CurrentVersion

	resp := &SafeUpgradeResponse{
		VPSID:           inst.ID,
		IP:              inst.IP,
		SoftwareType:    softInfo.SoftwareType,
		PreviousVersion: prevVer,
	}

	// 1. 升级前自动执行快照备份
	snap, err := m.backupMgr.CreateBackup(inst, softInfo)
	if err != nil {
		logger.Warnf("[SAFE-UPGRADE] Pre-upgrade backup failed on %s: %v, continuing with caution", inst.IP, err)
	} else {
		resp.BackupCreated = snap.FileName
	}

	// 2. 执行升级更新
	msg, updateErr := m.UpdateTargetSoftware(ctx, req.VPSID, req.Software, req.ContainerName)
	if updateErr != nil {
		resp.Success = false
		resp.Message = fmt.Sprintf("Update command failed: %v (output: %s)", updateErr, msg)
		return resp, updateErr
	}

	// 3. 升级后重新探查版本
	postInfo := resolveTargetSoftInfo(m.detector.InspectVPS(ctx, inst), req.Software, req.ContainerName)
	resp.CurrentVersion = postInfo.CurrentVersion

	// 4. 执行冒烟测试 (Sub-Store 校验 API 可用性；代理组件校验真实出网)
	if softInfo.SoftwareType == "sub-store" {
		if ssSmoke := m.getSubStoreSmokeFunc(); ssSmoke != nil {
			start := time.Now()
			ssErr := ssSmoke(ctx)
			smoke := &SmokeTestResult{
				Success:   ssErr == nil,
				LatencyMs: time.Since(start).Milliseconds(),
				TestedAt:  time.Now().Format("2006-01-02 15:04:05"),
				ExitIP:    "Sub-Store API",
			}
			if ssErr != nil {
				smoke.Error = ssErr.Error()
			}
			resp.SmokeTest = smoke
			if !smoke.Success {
				resp.Success = false
				if snap != nil {
					if rbErr := m.backupMgr.RestoreBackup(inst, softInfo, snap.ID); rbErr == nil {
						resp.RolledBack = true
						resp.RollbackReason = fmt.Sprintf("Sub-Store smoke check failed (%s), rolled back to %s", smoke.Error, snap.FileName)
					} else {
						resp.RollbackReason = fmt.Sprintf("Sub-Store smoke check failed (%s), rollback failed: %v", smoke.Error, rbErr)
					}
				}
				resp.Message = resp.RollbackReason
				return resp, nil
			}
		}
		resp.Success = true
		resp.Message = fmt.Sprintf("Successfully upgraded Sub-Store on %s (%s -> %s)", inst.IP, prevVer, resp.CurrentVersion)
		return resp, nil
	}

	probeFn := m.getProbeFunc()
	nodeTarget := req.NodeName
	if nodeTarget == "" {
		nodeTarget = inst.Name
	}
	if probeFn != nil && nodeTarget != "" {
		smokeRes := probeFn(ctx, nodeTarget)
		smoke := &SmokeTestResult{
			Success:  smokeRes != nil && smokeRes.Online,
			TestedAt: time.Now().Format("2006-01-02 15:04:05"),
		}
		if smokeRes != nil {
			smoke.LatencyMs = int64(smokeRes.LatencyMs)
			smoke.ExitIP = smokeRes.ExitIP
			if !smokeRes.Online {
				smoke.Error = "Smoke test probe offline or handshake failed"
				if smokeRes.Diagnostic != nil {
					smoke.Error = smokeRes.Diagnostic.StatusText
				}
			}
		} else {
			smoke.Error = "Smoke test returned nil result"
		}
		resp.SmokeTest = smoke

		// 5. 若冒烟失败，执行自动故障回滚或报告失败
		if !smoke.Success {
			resp.Success = false
			if snap != nil {
				logger.Warnf("[SAFE-UPGRADE] Smoke test failed after upgrade on %s! Initiating automatic rollback to snapshot %s...", inst.IP, snap.FileName)
				rollbackErr := m.backupMgr.RestoreBackup(inst, softInfo, snap.ID)
				if rollbackErr != nil {
					resp.RolledBack = false
					resp.RollbackReason = fmt.Sprintf("Smoke test failed (%s), but rollback also failed: %v", smoke.Error, rollbackErr)
					resp.Message = "Upgrade failed smoke test; automatic rollback failed!"
				} else {
					resp.RolledBack = true
					resp.RollbackReason = fmt.Sprintf("Smoke test failed: %s. Successfully rolled back to %s.", smoke.Error, snap.FileName)
					resp.Message = "Upgrade rolled back automatically due to failed smoke test."
				}
			} else {
				resp.RolledBack = false
				resp.RollbackReason = fmt.Sprintf("Smoke test failed: %s (no pre-upgrade backup snapshot available)", smoke.Error)
				resp.Message = "Upgrade failed smoke test and no snapshot was available for rollback!"
			}
			return resp, nil
		}
	}

	resp.Success = true
	resp.Message = fmt.Sprintf("Successfully upgraded %s from %s to %s", inst.IP, prevVer, resp.CurrentVersion)
	return resp, nil
}

// DailyCheckUpdates 每日定时巡检全量 VPS 软件是否有新版本
func (m *Manager) DailyCheckUpdates(ctx context.Context) []*SoftwareInfo {
	infos := m.ListVPSInstances(ctx)
	for _, info := range infos {
		if info.HasUpdate {
			logger.Warnf("[VPS-LIFECYCLE] Update Available on %s (%s): current=%s, latest=%s (released: %s)",
				info.InstanceName, info.IP, info.CurrentVersion, info.LatestVersion, info.ReleaseDate)
		} else {
			logger.Infof("[VPS-LIFECYCLE] %s (%s) is up-to-date: version=%s",
				info.InstanceName, info.IP, info.CurrentVersion)
		}
	}
	return infos
}

const errLazyCatResidentialForbidden = "懒猫云全球家宽网关禁止当作线路机执行部署、软件运维或生命周期操作（请通过 egress-subscriptions 消费家宽出口）"

// 懒猫云分类名。控制面（PVM）已经把套餐归一化成这两类，
// 这里按分类判定，不再靠名字里的营销词猜。
var lazyCatResidentialCategories = map[string]bool{"全球家宽": true, "家宽": true, "residential": true}
var lazyCatTransitCategories = map[string]bool{"固定出口": true, "线路机": true, "transit": true}

// IsLazyCatResidential 判断是否为懒猫云“全球家宽”多出口网关实例
// （仅作终端家宽出口消费，禁止当作线路机部署/运维）。
//
// 判定优先级（越靠前越权威）：
//  1. 套餐/方案：HKG-Premium 3 / HKG-Premium Basic 等 Premium 系列 => 固定出口线路机；
//     Global Basic / Global Residential 等 => 全球家宽。
//     实测 11433=Global Basic（家宽）；10919/10674=HKG-Premium Basic（香港线路机）。
//  2. 控制面 category：固定出口 | 全球家宽。
//  3. 兜底：宿主节点含 global，或名字含「全球家宽/家宽/residential」=> 家宽；其余按线路机。
//
// 注意：实例名里的「大杯」只是套餐规格词（HKG3大杯0.1折 是线路机），不能作为家宽特征。
func IsLazyCatResidential(inst *VPSInstance) bool {
	if inst == nil || inst.ProviderID != "lazycat" {
		return false
	}

	planish := strings.ToLower(strings.TrimSpace(inst.Package + " " + inst.Plan))
	if strings.Contains(planish, "premium") {
		return false
	}
	if strings.Contains(planish, "global") || strings.Contains(planish, "residential") {
		return true
	}

	cat := strings.TrimSpace(inst.Category)
	if lazyCatTransitCategories[cat] {
		return false
	}
	if lazyCatResidentialCategories[cat] {
		return true
	}

	if strings.Contains(strings.ToLower(inst.Node), "global") {
		return true
	}
	lowerName := strings.ToLower(inst.Name)
	for _, kw := range []string{"全球家宽", "家宽", "residential"} {
		if strings.Contains(lowerName, kw) {
			return true
		}
	}
	return false
}

// IsLazyCatTransit 判断是否为懒猫云“固定出口”NAT 线路机。
func IsLazyCatTransit(inst *VPSInstance) bool {
	return inst != nil && inst.ProviderID == "lazycat" && !IsLazyCatResidential(inst)
}

func ensureTransitManageable(inst *VPSInstance) error {
	if IsLazyCatResidential(inst) {
		return errors.New(errLazyCatResidentialForbidden)
	}
	return nil
}

func formatVPSHubError(inst *VPSInstance, err error) string {
	if err == nil {
		return ""
	}
	msg := err.Error()
	if inst != nil && inst.ProviderID == "lazycat" {
		lower := strings.ToLower(msg)
		if strings.Contains(msg, "4001") || strings.Contains(lower, "unauthorized") {
			return fmt.Sprintf("懒猫云 :3338 WS-PTY 鉴权失败（Upstream Session 已过期，通常因懒猫云需要 2FA 动态码且 Vaultwarden 尚未保存 TOTP 密钥）: %s", msg)
		}
	}
	return msg
}

// execModeFor 决定远程命令通道：无公网 SSH 映射的懒猫云 NAT 实例走 :3338 WebSocket PTY。
// execModeFor 决定远程执行通道。
// 懒猫云实例一律走 :3338 控制面 hub：PVM 持有真实凭据，而 vpn-probe 侧从 /api/instances
// 拿不到密码（列表接口按设计脱敏），直连 SSH 必然认证失败。
func execModeFor(providerID string, sshPort int) string {
	if providerID == "lazycat" {
		return "hub"
	}
	return "ssh"
}
