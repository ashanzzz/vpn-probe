package monitor

import (
	"context"
	"fmt"
	"net/url"
	"os"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode"

	"vpn-probe/internal/classifier"
	"vpn-probe/internal/config"
	"vpn-probe/internal/healer"
	"vpn-probe/internal/logger"
	"vpn-probe/internal/model"
	"vpn-probe/internal/probe"
	"vpn-probe/internal/speedtest"
	"vpn-probe/internal/store"
	"vpn-probe/internal/substore"
	"vpn-probe/internal/vpsmgr"
)

type NodeState struct {
	Config      config.MonitoredNode   `json:"config"`
	LastResult  *model.NodeProbeResult `json:"last_result,omitempty"`
	LastChecked time.Time              `json:"last_checked"`
}

// Clone 返回 NodeState 的深拷贝。
func (ns *NodeState) Clone() *NodeState {
	if ns == nil {
		return nil
	}
	cp := *ns
	cp.LastResult = ns.LastResult.Clone()
	return &cp
}

type Scheduler struct {
	cfgMu                 sync.RWMutex
	cfg                   *config.Config
	engine                *probe.Engine
	store                 *store.Store
	substoreClient        *substore.Client
	healer                *healer.Healer
	vpsMgr                *vpsmgr.Manager
	onSubStoreSync        func()
	quotaMu               sync.Mutex
	quotaDate             string
	speedTestCount        int
	splitCheckCount       int
	mu                    sync.RWMutex
	checkMu               sync.Mutex // 保证 RunAllChecks 串行执行，防止沙箱探针与系统资源竞争
	speedMu               sync.Mutex // 保证 RunSpeedTestAll 串行执行，避免并发测速带宽互相挤占
	syncMu                sync.Mutex // 保证五维策略组向 SubStore 同步串行化
	residentialMu         sync.Mutex // 保证动态家宽源拉取与缓存更新串行化
	nodeStates            map[string]*NodeState
	chainResults          map[string]*model.NodeProbeResult
	rateSnapshots         map[string]model.OfflineRateSnapshot
	removedNodeIDs        map[string]bool
	removedNodeURLs       map[string]bool
	removedChainIDs       map[string]bool
	residentialNodes      []config.MonitoredNode
	residentialSyncStatus ResidentialSyncStatus
	cancel                context.CancelFunc
}

func (s *Scheduler) getConfig() *config.Config {
	if s == nil {
		return nil
	}
	s.cfgMu.RLock()
	defer s.cfgMu.RUnlock()
	return s.cfg.Clone()
}

func (s *Scheduler) isSubStoreEnabled() bool {
	if s == nil {
		return false
	}
	if s.substoreClient != nil {
		if scCfg := s.substoreClient.GetConfig(); scCfg != nil {
			return scCfg.Enabled
		}
	}
	cfg := s.getConfig()
	return cfg != nil && cfg.SubStore.Enabled
}

// SetSubStoreConfig 同步热更新后的 SubStore 配置至调度器快照。
func (s *Scheduler) SetSubStoreConfig(subCfg config.SubStoreConfig) {
	if s == nil {
		return
	}
	s.cfgMu.Lock()
	defer s.cfgMu.Unlock()
	if s.cfg == nil {
		s.cfg = &config.Config{}
	}
	s.cfg.SubStore = subCfg
}

// ReloadConfig 在 /api/config/reload 后原子替换调度器配置快照并热同步节点列表。
func (s *Scheduler) ReloadConfig(newCfg *config.Config) {
	if s == nil || newCfg == nil {
		return
	}
	cloned := newCfg.Clone()
	s.cfgMu.Lock()
	s.cfg = cloned
	s.cfgMu.Unlock()
	s.ReloadMonitoredNodes(cloned.Monitor.Nodes)
}

func (s *Scheduler) SetVPSManager(m *vpsmgr.Manager) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.vpsMgr = m
}

// SetOnSubStoreSync 注册 SubStore 同步完成回调（用于自动刷新快照预热）
func (s *Scheduler) SetOnSubStoreSync(fn func()) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.onSubStoreSync = fn
}

func (s *Scheduler) incQuota(speed, split bool) {
	s.quotaMu.Lock()
	defer s.quotaMu.Unlock()
	today := time.Now().Format("2006-01-02")
	if s.quotaDate != today {
		s.quotaDate = today
		s.speedTestCount = 0
		s.splitCheckCount = 0
	}
	if speed {
		s.speedTestCount++
	}
	if split {
		s.splitCheckCount++
	}
}

// GetQuotaStats 返回当日真实测速与分流探测执行次数
func (s *Scheduler) GetQuotaStats() (date string, speedCount int, splitCount int) {
	s.quotaMu.Lock()
	defer s.quotaMu.Unlock()
	today := time.Now().Format("2006-01-02")
	if s.quotaDate != today {
		return today, 0, 0
	}
	return s.quotaDate, s.speedTestCount, s.splitCheckCount
}

func NewScheduler(
	cfg *config.Config,
	engine *probe.Engine,
	st *store.Store,
	sc *substore.Client,
) *Scheduler {
	s := &Scheduler{
		cfg:            cfg,
		engine:         engine,
		store:          st,
		substoreClient: sc,
		healer:         healer.NewHealer(cfg, sc),
		nodeStates:     make(map[string]*NodeState),
		chainResults:   make(map[string]*model.NodeProbeResult),
	}

	for _, n := range cfg.Monitor.Nodes {
		if n.IsSelf {
			nodeName := resolveNodeDisplayName(n)
			n.Name = nodeName
			stateKey := s.uniqueStateKeyLocked(n, "")
			nodeID := s.canonicalNodeIDFor(n, stateKey)
			s.nodeStates[stateKey] = &NodeState{
				Config: n,
				LastResult: &model.NodeProbeResult{
					ID:          nodeID,
					NodeID:      nodeID,
					VPSID:       n.VPSID,
					PrivatePort: n.PrivatePort,
					Name:        nodeName,
					OriginalURL: n.URL,
					NodeType:    "transit",
					IsSelf:      true,
					Online:      false,
					StatusText:  "待巡检",
					ExitCountry: model.ResolveCountry("", nodeName),
				},
			}
		}
	}

	// 载入家宽节点：若启用了动态源 (personal-vps-monitor)，优先从本地缓存文件恢复作为启动兜底，再由启动任务异步拉取刷新；
	// 未启用动态源时兼容旧配置 (config.yaml residential_nodes -> data/residential_nodes.json)。
	cachePath := s.residentialCachePath()
	var resiNodes []config.MonitoredNode
	usingCache := false
	if cfg.Monitor.ResidentialSource.Enabled && strings.TrimSpace(cfg.Monitor.ResidentialSource.URL) != "" {
		if loaded, err := loadResidentialCache(cachePath); err == nil && len(loaded) > 0 {
			resiNodes = append(resiNodes, loaded...)
			usingCache = true
		} else if len(cfg.Monitor.ResidentialNodes) > 0 {
			resiNodes = append(resiNodes, cfg.Monitor.ResidentialNodes...)
		}
	} else {
		resiNodes = append(resiNodes, cfg.Monitor.ResidentialNodes...)
		if len(resiNodes) == 0 {
			if loaded, err := loadResidentialCache(cachePath); err == nil {
				resiNodes = append(resiNodes, loaded...)
				usingCache = len(loaded) > 0
			}
		}
	}

	for i := range resiNodes {
		r := resiNodes[i]
		if r.IsSelf || r.Name != "" || r.URL != "" {
			r.IsSelf = true
			nodeName := resolveNodeDisplayName(r)
			r.Name = nodeName
			resiNodes[i] = r
			stateKey := s.uniqueStateKeyLocked(r, "")
			nodeID := s.canonicalNodeIDFor(r, stateKey)
			s.nodeStates[stateKey] = &NodeState{
				Config: r,
				LastResult: &model.NodeProbeResult{
					ID:          nodeID,
					NodeID:      nodeID,
					VPSID:       r.VPSID,
					PrivatePort: r.PrivatePort,
					Name:        nodeName,
					OriginalURL: r.URL,
					NodeType:    "residential",
					IsSelf:      true,
					Online:      false,
					StatusText:  "待巡检",
					ExitCountry: model.ResolveCountry("", nodeName),
				},
			}
		}
	}
	s.residentialNodes = append([]config.MonitoredNode(nil), resiNodes...)
	s.residentialSyncStatus = ResidentialSyncStatus{
		Enabled:            cfg.Monitor.ResidentialSource.Enabled && strings.TrimSpace(cfg.Monitor.ResidentialSource.URL) != "",
		SourceURL:          cfg.Monitor.ResidentialSource.URL,
		CachePath:          cachePath,
		RefreshInterval:    cfg.Monitor.ResidentialSource.RefreshInterval,
		NodeCount:          len(resiNodes),
		UsingCacheFallback: usingCache,
	}

	return s
}

// parseURLUser 提取代理 URL 中的用户凭据/UUID，用于区分同 IP+同端口下的多 UUID 出口节点（如懒猫单端口多出口）。
func parseURLUser(rawURL string) string {
	u, err := url.Parse(rawURL)
	if err != nil || u.User == nil {
		return ""
	}
	return u.User.String()
}

// monitoredNodeSameIdentity 判定两条节点配置是否指向同一物理/协议实体。
// 优先级：1) 双方都有 VPSID 时必须同 VPSID 且主机/协议/私网端口不冲突；
// 2) 否则按 (host, port, scheme) 复合网络端点精确匹配（禁止裸 IP 碰撞同 IP 多 NAT）；
// 3) 仅在端点不冲突时才允许名称兜底。
func monitoredNodeSameIdentity(a, b config.MonitoredNode) bool {
	ah, ap, as := parseEndpoint(a.URL)
	bh, bp, bs := parseEndpoint(b.URL)
	va := strings.TrimSpace(a.VPSID)
	vb := strings.TrimSpace(b.VPSID)

	if va != "" && vb != "" {
		if va != vb {
			return false
		}
		if a.PrivatePort > 0 && b.PrivatePort > 0 && a.PrivatePort != b.PrivatePort {
			return false
		}
		if ah != "" && bh != "" && ah != bh {
			return false
		}
		if as != "" && bs != "" && as != bs {
			return false
		}
		return true
	}

	if ah != "" && ap > 0 && bh != "" && bp > 0 {
		au, bu := parseURLUser(a.URL), parseURLUser(b.URL)
		if au != "" && bu != "" && au != bu {
			return false
		}
		return ah == bh && ap == bp && (as == "" || bs == "" || as == bs)
	}

	if a.URL != "" && b.URL != "" && a.URL == b.URL {
		return true
	}

	an := strings.TrimSpace(a.Name)
	bn := strings.TrimSpace(b.Name)
	if an != "" && an == bn {
		if ah == "" || bh == "" || ap == 0 || bp == 0 {
			return true
		}
	}
	return false
}

func resolveNodeDisplayName(n config.MonitoredNode) string {
	name := strings.TrimSpace(n.Name)
	if name == "" && strings.TrimSpace(n.URL) != "" {
		if parsed, err := probe.ParseLink(n.URL); err == nil && strings.TrimSpace(parsed.Tag) != "" {
			name = strings.TrimSpace(parsed.Tag)
		}
	}
	if name == "" {
		name = strings.TrimSpace(n.URL)
	}
	return name
}

func (s *Scheduler) findMatchingStateLocked(n config.MonitoredNode) (string, *NodeState) {
	va := strings.TrimSpace(n.VPSID)
	nh, np, ns := parseEndpoint(n.URL)

	// 1. 优先匹配同 VPSID + 同主机/协议/私网端口
	if va != "" {
		for key, st := range s.nodeStates {
			if st == nil || strings.TrimSpace(st.Config.VPSID) != va {
				continue
			}
			if monitoredNodeSameIdentity(st.Config, n) {
				return key, st
			}
		}
	}

	// 2. 精确匹配 (host, port, scheme) 复合网络端点（排除不同 VPSID 冲突）
	if nh != "" && np > 0 {
		for key, st := range s.nodeStates {
			if st == nil {
				continue
			}
			sv := strings.TrimSpace(st.Config.VPSID)
			if va != "" && sv != "" && va != sv {
				continue
			}
			sh, sp, ss := parseEndpoint(st.Config.URL)
			if sh == nh && sp == np && (ns == "" || ss == "" || ns == ss) {
				nu, su := parseURLUser(n.URL), parseURLUser(st.Config.URL)
				if nu != "" && su != "" && nu != su {
					continue
				}
				return key, st
			}
		}
	}

	// 3. 名称匹配：
	// - 若双方都没有 VPSID（或至少一方没有 VPSID）且同名称命中：先检查是否同 host 或可归并的端口变更（家宽动态换端口），
	//   只有当同 IP 上已有多个同名称候选或不同 VPSID 冲突时才拒绝合并。
	name := resolveNodeDisplayName(n)
	if name != "" {
		var nameCandidates []string
		for key, st := range s.nodeStates {
			if st == nil {
				continue
			}
			sv := strings.TrimSpace(st.Config.VPSID)
			if va != "" && sv != "" && va != sv {
				continue
			}
			if key == name || st.Config.Name == name {
				sh, sp, ss := parseEndpoint(st.Config.URL)
				if nh != "" && sh != "" && nh == sh && np > 0 && sp > 0 && np != sp && (va == "" || sv == "") && (ns == "" || ss == "" || ns == ss) {
					nameCandidates = append(nameCandidates, key)
					continue
				}
				if monitoredNodeSameIdentity(st.Config, n) {
					return key, st
				}
			}
		}
		if len(nameCandidates) == 1 {
			key := nameCandidates[0]
			return key, s.nodeStates[key]
		}
	}
	return "", nil
}

func (s *Scheduler) uniqueStateKeyLocked(n config.MonitoredNode, currentKey string) string {
	base := resolveNodeDisplayName(n)
	if base == "" {
		base = model.NodeEndpointKey(n.URL)
	}
	if base == currentKey {
		return base
	}
	if existing, ok := s.nodeStates[base]; !ok || existing == nil || monitoredNodeSameIdentity(existing.Config, n) {
		return base
	}
	// 同显示名已存在且属另一节点时，保留未冲突的原 key 或按 VPSID/端点追加后缀区分
	if currentKey != "" {
		if existing, ok := s.nodeStates[currentKey]; ok && existing != nil {
			va := strings.TrimSpace(n.VPSID)
			sv := strings.TrimSpace(existing.Config.VPSID)
			if va == "" || sv == "" || va == sv {
				return currentKey
			}
		}
	}
	ep := nodeIdentityKey(n.URL)
	if vpsID := strings.TrimSpace(n.VPSID); vpsID != "" {
		cand := base + "#vps:" + vpsID
		if existing, ok := s.nodeStates[cand]; !ok || existing == nil || cand == currentKey || monitoredNodeSameIdentity(existing.Config, n) {
			return cand
		}
		if ep != "" {
			return cand + ":" + ep
		}
		return cand
	}
	if ep != "" {
		return base + "#" + ep
	}
	return base
}

func (s *Scheduler) canonicalNodeIDFor(n config.MonitoredNode, stateKey string) string {
	tmp := &model.NodeProbeResult{
		Name:        n.Name,
		OriginalURL: n.URL,
		VPSID:       n.VPSID,
		PrivatePort: n.PrivatePort,
	}
	if strings.TrimSpace(n.VPSID) != "" {
		return model.StableNodeID(tmp)
	}
	if stateKey != "" && n.Name != "" && stateKey != n.Name {
		if ep := nodeIdentityKey(n.URL); ep != "" {
			return n.Name + "|" + ep
		}
		return stateKey
	}
	return model.StableNodeID(tmp)
}

func (s *Scheduler) findStateByProbeResultLocked(res *model.NodeProbeResult) (string, *NodeState) {
	if res == nil {
		return "", nil
	}
	if res.NodeID != "" {
		for key, st := range s.nodeStates {
			if st != nil && st.LastResult != nil && st.LastResult.NodeID == res.NodeID {
				return key, st
			}
		}
	}
	if res.OriginalURL != "" {
		for key, st := range s.nodeStates {
			if st != nil && st.Config.URL == res.OriginalURL {
				return key, st
			}
		}
		rh, rp, rs := parseEndpoint(res.OriginalURL)
		if rh != "" && rp > 0 {
			ru := parseURLUser(res.OriginalURL)
			for key, st := range s.nodeStates {
				if st == nil {
					continue
				}
				sh, sp, ss := parseEndpoint(st.Config.URL)
				if sh == rh && sp == rp && (rs == "" || ss == "" || rs == ss) {
					su := parseURLUser(st.Config.URL)
					if ru != "" && su != "" && ru != su {
						continue
					}
					return key, st
				}
			}
		}
	}
	if res.Name != "" {
		if st, ok := s.nodeStates[res.Name]; ok && st != nil {
			rh, rp, _ := parseEndpoint(res.OriginalURL)
			sh, sp, _ := parseEndpoint(st.Config.URL)
			if rh == "" || sh == "" || rp == 0 || sp == 0 || (rh == sh && rp == sp) {
				return res.Name, st
			}
		}
	}
	return "", nil
}

func (s *Scheduler) findStateByQueryLocked(target string) (string, *NodeState) {
	key, st, _ := s.findStateByQueryDetailedLocked(target)
	return key, st
}

func (s *Scheduler) findStateByQueryDetailedLocked(target string) (string, *NodeState, bool) {
	target = strings.TrimSpace(target)
	if target == "" {
		return "", nil, false
	}
	for key, st := range s.nodeStates {
		if st == nil {
			continue
		}
		if st.LastResult != nil && st.LastResult.NodeID == target {
			return key, st, false
		}
	}
	if st, ok := s.nodeStates[target]; ok && st != nil {
		return target, st, false
	}
	tu := parseURLUser(target)
	epTarget := model.NodeEndpointKey(target)
	for key, st := range s.nodeStates {
		if st == nil {
			continue
		}
		if st.Config.URL == target {
			return key, st, false
		}
		if epTarget != "" && model.NodeEndpointKey(st.Config.URL) == epTarget {
			su := parseURLUser(st.Config.URL)
			if tu != "" && su != "" && tu != su {
				continue
			}
			return key, st, false
		}
	}
	var nameMatchKey string
	var nameMatch *NodeState
	nameCount := 0
	for key, st := range s.nodeStates {
		if st == nil {
			continue
		}
		if st.Config.Name == target || (st.LastResult != nil && (st.LastResult.Name == target || st.LastResult.ID == target)) {
			nameMatchKey = key
			nameMatch = st
			nameCount++
		}
	}
	if nameCount == 1 {
		return nameMatchKey, nameMatch, false
	}
	if nameCount > 1 {
		return "", nil, true
	}
	var vpsMatchKey string
	var vpsMatch *NodeState
	vpsCount := 0
	for key, st := range s.nodeStates {
		if st != nil && st.Config.VPSID == target {
			vpsMatchKey = key
			vpsMatch = st
			vpsCount++
		}
	}
	if vpsCount == 1 {
		return vpsMatchKey, vpsMatch, false
	}
	if vpsCount > 1 {
		return "", nil, true
	}
	return "", nil, false
}

func (s *Scheduler) residentialCachePath() string {
	if cfg := s.getConfig(); cfg != nil && strings.TrimSpace(cfg.Monitor.ResidentialSource.CachePath) != "" {
		return strings.TrimSpace(cfg.Monitor.ResidentialSource.CachePath)
	}
	if p := strings.TrimSpace(os.Getenv("VPN_PROBE_RESIDENTIAL_CACHE")); p != "" {
		return p
	}
	return defaultResidentialCachePath
}

func (s *Scheduler) isKnownResidentialLocked(name, rawURL string) bool {
	if st, ok := s.nodeStates[name]; ok && st != nil && st.LastResult != nil && st.LastResult.NodeType == "residential" {
		return true
	}
	for _, r := range s.residentialNodes {
		if (name != "" && r.Name == name) || (rawURL != "" && r.URL == rawURL) {
			return true
		}
	}
	return false
}

// GetResidentialSyncStatus returns a snapshot of the dynamic residential source sync status.
func (s *Scheduler) GetResidentialSyncStatus() ResidentialSyncStatus {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.residentialSyncStatus
}

// GetResidentialNodes returns a copy of the currently active residential nodes.
func (s *Scheduler) GetResidentialNodes() []config.MonitoredNode {
	s.mu.RLock()
	defer s.mu.RUnlock()
	out := make([]config.MonitoredNode, len(s.residentialNodes))
	copy(out, s.residentialNodes)
	return out
}

// GetMonitoredNodeURL resolves a monitored node URL by exact/partial name or URL.
func (s *Scheduler) GetMonitoredNodeURL(target string) (string, bool) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	if _, st := s.findStateByQueryLocked(target); st != nil && st.Config.URL != "" {
		return st.Config.URL, true
	}
	for _, st := range s.nodeStates {
		if st == nil {
			continue
		}
		if strings.Contains(st.Config.Name, target) {
			return st.Config.URL, true
		}
	}
	return "", false
}

func (s *Scheduler) Start(ctx context.Context) {
	cfg := s.getConfig()
	if cfg == nil || !cfg.Monitor.Enabled {
		logger.Infof("Monitor scheduler is disabled in config")
		return
	}

	runCtx, cancel := context.WithCancel(ctx)
	s.cancel = cancel

	// 启动时自动对 SubStore 拓扑进行基线健康审计
	if s.substoreClient != nil && s.isSubStoreEnabled() {
		go func() {
			select {
			case <-time.After(3 * time.Second):
			case <-runCtx.Done():
				return
			}
			audit, err := s.substoreClient.AuditTopology(runCtx)
			if err != nil {
				logger.Warnf("[SUBSTORE] Initial topology audit warning: %v", err)
			} else if !audit.Healthy {
				logger.Warnf("[SUBSTORE] Topology discrepancies detected in SubStore (%d issues found). Use POST /api/substore/reconcile to auto-heal.", len(audit.Discrepancies))
				for _, d := range audit.Discrepancies {
					logger.Warnf("[SUBSTORE]   - %s", d)
				}
			} else {
				logger.Sync("[SUBSTORE] SubStore topology is healthy and verified.")
			}
		}()
	}

	healthDur, _ := time.ParseDuration(cfg.Monitor.HealthCheckInterval)
	if healthDur <= 0 {
		healthDur = 2 * time.Minute
	}

	gfwDur, _ := time.ParseDuration(cfg.Monitor.GFWCheckInterval)
	if gfwDur <= 0 {
		gfwDur = 15 * time.Minute
	}

	splitDur, _ := time.ParseDuration(cfg.Monitor.SplitCheckInterval)
	if splitDur <= 0 {
		splitDur = 30 * time.Minute
	}

	logger.Infof("Monitor Scheduler started: %d nodes monitored", len(cfg.Monitor.Nodes))
	logger.Infof("Intervals: Health/Latency=%s | GFW/送中=随健康巡检每轮执行 (gfw_check_interval=%s 仅保留兼容，不单独定时) | Split/分流=%s", healthDur, gfwDur, splitDur)

	// 启动后立即拉取一次动态家宽源（若启用），再跑第一轮巡检
	go func() {
		curCfg := s.getConfig()
		if curCfg != nil && curCfg.Monitor.ResidentialSource.Enabled && strings.TrimSpace(curCfg.Monitor.ResidentialSource.URL) != "" {
			initCtx, cancel := context.WithTimeout(runCtx, 20*time.Second)
			_, _ = s.RefreshResidentialNodes(initCtx)
			cancel()
		}
		s.RunAllChecks(runCtx, false)
	}()

	// 定时器 5: 周期性从 personal-vps-monitor 拉取懒猫云动态家宽出口订阅 (变更后原子更新缓存并触发巡检，失败则保留本地缓存)
	if cfg.Monitor.ResidentialSource.Enabled && strings.TrimSpace(cfg.Monitor.ResidentialSource.URL) != "" {
		resiDur, _ := time.ParseDuration(cfg.Monitor.ResidentialSource.RefreshInterval)
		if resiDur <= 0 {
			resiDur = 5 * time.Minute
		}
		logger.Infof("[RESIDENTIAL-SYNC] Dynamic residential source enabled: interval=%s cache=%s", resiDur, s.residentialCachePath())
		go func() {
			ticker := time.NewTicker(resiDur)
			defer ticker.Stop()
			for {
				select {
				case <-runCtx.Done():
					return
				case <-ticker.C:
					syncCtx, cancel := context.WithTimeout(runCtx, 25*time.Second)
					changed, err := s.RefreshResidentialNodes(syncCtx)
					cancel()
					if err == nil && changed {
						logger.Infof("[RESIDENTIAL-SYNC] Node list/URLs changed; triggering immediate probe check...")
						go s.RunAllChecks(runCtx, false)
					}
				}
			}
		}()
	}

	// 定时器 1: 常规在线与延迟巡检
	go func() {
		ticker := time.NewTicker(healthDur)
		defer ticker.Stop()
		for {
			select {
			case <-runCtx.Done():
				return
			case <-ticker.C:
				logger.Infof("[SCHEDULE] Triggering periodic Health & Latency check...")
				s.RunAllChecks(runCtx, false)
			}
		}
	}()

	// 定时器 2: 扩展分流业务巡检 (包含 ChatGPT/Claude/YouTube 探测)
	go func() {
		ticker := time.NewTicker(splitDur)
		defer ticker.Stop()
		for {
			select {
			case <-runCtx.Done():
				return
			case <-ticker.C:
				logger.Infof("[SCHEDULE] Triggering periodic Split Targets check...")
				s.RunAllChecks(runCtx, true)
			}
		}
	}()

	// 定时器 3: 15 分钟定时拓扑审计与自愈核对
	go func() {
		ticker := time.NewTicker(15 * time.Minute)
		defer ticker.Stop()
		for {
			select {
			case <-runCtx.Done():
				return
			case <-ticker.C:
				if s.substoreClient != nil && s.isSubStoreEnabled() {
					logger.Sync("[SCHEDULE] Triggering 15-min periodic SubStore topology reconcile & node refresh...")
					_, _ = s.substoreClient.ReconcileTopology(runCtx)
					_ = s.RefreshNodesFromSubStore(runCtx)
				}
			}
		}
	}()

	// 定时器 4: 每日凌晨 03:00 巡检 VPS 代理软件版本与 GitHub 上游更新
	go func() {
		ticker := time.NewTicker(30 * time.Minute)
		defer ticker.Stop()
		var lastCheckedDay int = -1
		for {
			select {
			case <-runCtx.Done():
				return
			case now := <-ticker.C:
				if now.Hour() == 3 && now.Day() != lastCheckedDay {
					s.mu.RLock()
					mgr := s.vpsMgr
					s.mu.RUnlock()
					if mgr != nil {
						lastCheckedDay = now.Day()
						logger.Infof("[SCHEDULE] 03:00 Daily Software Lifecycle & GitHub Release check triggered...")
						_ = mgr.DailyCheckUpdates(runCtx)
					}
				}
			}
		}
	}()

	// 定时器 5: 历史数据保留期清理（启动后 1 分钟跑一次，之后每 6 小时）
	go func() {
		select {
		case <-time.After(time.Minute):
		case <-runCtx.Done():
			return
		}
		s.runRetentionCleanup(runCtx)
		ticker := time.NewTicker(6 * time.Hour)
		defer ticker.Stop()
		for {
			select {
			case <-runCtx.Done():
				return
			case <-ticker.C:
				s.runRetentionCleanup(runCtx)
			}
		}
	}()

	// 启动 3 秒后尝试从 SubStore 动态扩展节点列表
	if s.substoreClient != nil && s.isSubStoreEnabled() {
		go func() {
			select {
			case <-time.After(3 * time.Second):
			case <-runCtx.Done():
				return
			}
			_ = s.RefreshNodesFromSubStore(runCtx)
		}()
	}
}

// RefreshResidentialNodes pulls dynamic LazyCat residential egress nodes from personal-vps-monitor,
// compares against the cached list, atomically updates residential_nodes.json & nodeStates on change,
// skips when unchanged, and preserves local cache on upstream failure.
func (s *Scheduler) RefreshResidentialNodes(ctx context.Context) (bool, error) {
	cfg := s.getConfig()
	if cfg == nil || !cfg.Monitor.ResidentialSource.Enabled || strings.TrimSpace(cfg.Monitor.ResidentialSource.URL) == "" {
		return false, nil
	}

	s.residentialMu.Lock()
	defer s.residentialMu.Unlock()

	cachePath := s.residentialCachePath()
	fetched, instanceID, hostPublicIP, err := FetchResidentialNodesWithMeta(ctx, cfg.Monitor.ResidentialSource)
	now := time.Now()
	if err != nil {
		s.mu.Lock()
		s.residentialSyncStatus.LastSyncAt = now
		s.residentialSyncStatus.LastError = err.Error()
		s.residentialSyncStatus.UsingCacheFallback = len(s.residentialNodes) > 0
		s.residentialSyncStatus.NodeCount = len(s.residentialNodes)
		cachedCount := len(s.residentialNodes)
		s.mu.Unlock()
		logger.Warnf("[RESIDENTIAL-SYNC] Pull failed (%v); preserving local cache (%d nodes at %s)", err, cachedCount, cachePath)
		return false, err
	}

	s.mu.RLock()
	prevNodes := append([]config.MonitoredNode(nil), s.residentialNodes...)
	statesInSync := true
	for _, n := range fetched {
		_, st := s.findMatchingStateLocked(n)
		if st == nil || st.Config.URL != n.URL || st.Config.Name != resolveNodeDisplayName(n) || !st.Config.IsSelf {
			statesInSync = false
			break
		}
	}
	s.mu.RUnlock()

	_, statErr := os.Stat(cachePath)
	cacheMissing := statErr != nil
	listEqual := monitoredNodesEqual(prevNodes, fetched)

	if listEqual && statesInSync && !cacheMissing {
		s.mu.Lock()
		s.residentialSyncStatus.LastSyncAt = now
		s.residentialSyncStatus.LastSuccessAt = now
		s.residentialSyncStatus.LastError = ""
		s.residentialSyncStatus.UsingCacheFallback = false
		s.residentialSyncStatus.NodeCount = len(fetched)
		if instanceID != "" {
			s.residentialSyncStatus.InstanceID = instanceID
		}
		if hostPublicIP != "" {
			s.residentialSyncStatus.HostPublicIP = hostPublicIP
		}
		s.mu.Unlock()
		logger.Debugf("[RESIDENTIAL-SYNC] No changes in residential_nodes (%d nodes), skipping update", len(fetched))
		return false, nil
	}

	if err := saveResidentialCacheAtomic(cachePath, fetched); err != nil {
		logger.Warnf("[RESIDENTIAL-SYNC] Failed to write atomic cache %s: %v", cachePath, err)
	}

	s.mu.Lock()
	defer s.mu.Unlock()

	prevResiKeys := make(map[string]bool, len(s.residentialNodes))
	for _, r := range s.residentialNodes {
		if key, _ := s.findMatchingStateLocked(r); key != "" {
			prevResiKeys[key] = true
		}
	}
	staticResiKeys := make(map[string]bool, len(cfg.Monitor.ResidentialNodes))
	for _, r := range cfg.Monitor.ResidentialNodes {
		if key, _ := s.findMatchingStateLocked(r); key != "" {
			staticResiKeys[key] = true
		}
	}
	staticTransitKeys := make(map[string]bool, len(cfg.Monitor.Nodes))
	for _, n := range cfg.Monitor.Nodes {
		if key, _ := s.findMatchingStateLocked(n); key != "" {
			staticTransitKeys[key] = true
		}
	}

	fetchedKeys := make(map[string]bool, len(fetched))
	for i := range fetched {
		n := fetched[i]
		n.IsSelf = true
		n.Name = resolveNodeDisplayName(n)
		fetched[i] = n

		matchedKey, st := s.findMatchingStateLocked(n)
		if matchedKey != "" && st != nil {
			targetKey := s.uniqueStateKeyLocked(n, matchedKey)
			if matchedKey != targetKey {
				delete(s.nodeStates, matchedKey)
				s.nodeStates[targetKey] = st
				matchedKey = targetKey
			}
			fetchedKeys[matchedKey] = true
			urlChanged := st.Config.URL != n.URL
			st.Config = n
			nodeID := s.canonicalNodeIDFor(n, matchedKey)
			if st.LastResult == nil {
				st.LastResult = &model.NodeProbeResult{
					ID:          nodeID,
					NodeID:      nodeID,
					VPSID:       n.VPSID,
					PrivatePort: n.PrivatePort,
					Name:        n.Name,
					OriginalURL: n.URL,
					NodeType:    "residential",
					IsSelf:      true,
					Online:      false,
					StatusText:  "待巡检",
					ExitCountry: model.ResolveCountry("", n.Name),
				}
			} else {
				st.LastResult.ID = nodeID
				st.LastResult.NodeID = nodeID
				st.LastResult.VPSID = n.VPSID
				st.LastResult.PrivatePort = n.PrivatePort
				st.LastResult.Name = n.Name
				st.LastResult.OriginalURL = n.URL
				st.LastResult.NodeType = "residential"
				st.LastResult.IsSelf = true
				st.LastResult.ExitCountry = model.ResolveCountry(st.LastResult.ExitCountry, n.Name)
				if urlChanged {
					st.LastResult.StatusText = "待巡检(配置已更新)"
					st.LastChecked = time.Time{}
				}
			}
		} else {
			stateKey := s.uniqueStateKeyLocked(n, "")
			nodeID := s.canonicalNodeIDFor(n, stateKey)
			fetchedKeys[stateKey] = true
			s.nodeStates[stateKey] = &NodeState{
				Config: n,
				LastResult: &model.NodeProbeResult{
					ID:          nodeID,
					NodeID:      nodeID,
					VPSID:       n.VPSID,
					PrivatePort: n.PrivatePort,
					Name:        n.Name,
					OriginalURL: n.URL,
					NodeType:    "residential",
					IsSelf:      true,
					Online:      false,
					StatusText:  "待巡检",
					ExitCountry: model.ResolveCountry("", n.Name),
				},
			}
		}
	}

	pruned := 0
	for key, st := range s.nodeStates {
		if st == nil {
			delete(s.nodeStates, key)
			continue
		}
		if fetchedKeys[key] || staticResiKeys[key] || staticTransitKeys[key] {
			continue
		}
		isResiState := (st.LastResult != nil && st.LastResult.NodeType == "residential") || prevResiKeys[key] || model.IsResidentialNode(st.Config.Name, st.Config.URL, "")
		if isResiState {
			delete(s.nodeStates, key)
			pruned++
		}
	}

	s.residentialNodes = append([]config.MonitoredNode(nil), fetched...)
	s.residentialSyncStatus.Enabled = true
	s.residentialSyncStatus.SourceURL = cfg.Monitor.ResidentialSource.URL
	if instanceID != "" {
		s.residentialSyncStatus.InstanceID = instanceID
	}
	if hostPublicIP != "" {
		s.residentialSyncStatus.HostPublicIP = hostPublicIP
	}
	s.residentialSyncStatus.CachePath = cachePath
	s.residentialSyncStatus.RefreshInterval = cfg.Monitor.ResidentialSource.RefreshInterval
	s.residentialSyncStatus.UsingCacheFallback = false
	s.residentialSyncStatus.NodeCount = len(fetched)
	s.residentialSyncStatus.LastSyncAt = now
	s.residentialSyncStatus.LastSuccessAt = now
	s.residentialSyncStatus.LastChangedAt = now
	s.residentialSyncStatus.LastError = ""

	logger.Sync("[RESIDENTIAL-SYNC] Atomically updated %d dynamic residential nodes (pruned=%d, cache=%s)", len(fetched), pruned, cachePath)
	return true, nil
}

// RefreshNodesFromSubStore 从 SubStore 动态同步待监控的自建节点 (核心原则：外部连接绝不检测，仅检测自有服务)
func (s *Scheduler) RefreshNodesFromSubStore(ctx context.Context) error {
	if s.substoreClient == nil || !s.isSubStoreEnabled() {
		return nil
	}
	cfg := s.getConfig()
	if cfg == nil {
		cfg = &config.Config{}
	}

	subs, err := s.substoreClient.GetSubscriptions(ctx)
	if err != nil {
		logger.Warnf("[MONITOR] Dynamic pull from SubStore failed: %v (falling back to static)", err)
		return err
	}

	subMap := make(map[string]string)
	for _, sub := range subs {
		subMap[sub.Name] = sub.Content
	}

	// 方案B五维自建策略组优先：自建线路机 (ashan-transit) 与 自建全家桶 (ashan-us-resi, ashan-jp-resi, ashan-other, ashan-china-leak)
	fiveGroups := []string{
		"ashan-transit",
		"ashan-us-resi",
		"ashan-jp-resi",
		"ashan-other",
		"ashan-china-leak",
	}

	var targetSubs []string
	hasFiveGroup := false
	for _, name := range fiveGroups {
		if _, exists := subMap[name]; exists {
			targetSubs = append(targetSubs, name)
			hasFiveGroup = true
		}
	}

	// 若未发现任何 5 组订阅，尝试向后兼容回退旧三层独立订阅
	if !hasFiveGroup {
		legacySubs := []string{"ashan-transit-direct", "ashan-resi-direct"}
		for _, name := range legacySubs {
			if _, exists := subMap[name]; exists {
				targetSubs = append(targetSubs, name)
			}
		}
	}

	if len(targetSubs) == 0 {
		s.mu.RLock()
		existingCount := len(s.nodeStates)
		s.mu.RUnlock()
		logger.Warnf("[MONITOR] SubStore has no self-hosted subscriptions, preserving existing %d nodes", existingCount)
		return nil
	}

	var dynamicNodes []config.MonitoredNode
	seenEndpoints := make(map[string]bool)

	for _, subName := range targetSubs {
		content := subMap[subName]
		lines := strings.Split(content, "\n")
		for _, line := range lines {
			trimmed := strings.TrimSpace(line)
			if trimmed == "" || strings.HasPrefix(trimmed, "#") {
				continue
			}

			// 彻底过滤链式中继（链式代理为运行时中转池动态组装，不作为基础原子直连探针）
			lower := strings.ToLower(trimmed)
			if strings.Contains(lower, "dialerproxy=") || strings.Contains(lower, "dialer-proxy=") ||
				strings.Contains(trimmed, "➔") || strings.Contains(trimmed, "链式") {
				continue
			}

			parsed, parseErr := probe.ParseLink(trimmed)
			if parseErr != nil {
				continue
			}

			ep := nodeIdentityKey(trimmed)
			if seenEndpoints[ep] {
				continue
			}
			seenEndpoints[ep] = true

			dynamicNodes = append(dynamicNodes, config.MonitoredNode{
				Name:   parsed.Tag,
				URL:    trimmed,
				IsSelf: true,
			})
		}
	}

	if len(dynamicNodes) == 0 {
		s.mu.RLock()
		existingCount := len(s.nodeStates)
		s.mu.RUnlock()
		logger.Warnf("[MONITOR] Dynamic pull returned 0 nodes, preserving existing %d nodes", existingCount)
		return nil
	}

	s.mu.Lock()
	defer s.mu.Unlock()

	getEndpoint := nodeIdentityKey

	dynamicResiByName := make(map[string]bool, len(s.residentialNodes))
	dynamicResiByEndpoint := make(map[string]bool, len(s.residentialNodes))
	if cfg.Monitor.ResidentialSource.Enabled {
		for _, r := range s.residentialNodes {
			if r.Name != "" {
				dynamicResiByName[r.Name] = true
			}
			if r.URL != "" {
				dynamicResiByEndpoint[getEndpoint(r.URL)] = true
			}
		}
	}

	staticNodeURLSet := make(map[string]bool, len(cfg.Monitor.Nodes))
	for _, sn := range cfg.Monitor.Nodes {
		if sn.IsSelf && strings.TrimSpace(sn.URL) != "" {
			if sep := getEndpoint(sn.URL); sep != "" {
				staticNodeURLSet[sep] = true
			}
		}
	}

	validSelfSet := make(map[string]bool)
	for _, n := range dynamicNodes {
		n.Name = resolveNodeDisplayName(n)
		ep := getEndpoint(n.URL)
		if cfg.Monitor.ResidentialSource.Enabled && (dynamicResiByName[n.Name] || dynamicResiByEndpoint[ep]) {
			// 动态家宽源启用时，以 personal-vps-monitor 同步结果为准，不被 SubStore 旧副本覆盖
			continue
		}
		matchedKey, st := s.findMatchingStateLocked(n)

		isResi := model.IsResidentialNode(n.Name, n.URL, "") || s.isKnownResidentialLocked(n.Name, n.URL)
		nodeType := "transit"
		if isResi {
			nodeType = "residential"
		}

		if matchedKey != "" && st != nil {
			// 静态 config.yaml 中显式配置的主力线路机以其本地配置端口/凭据为准，
			// 禁止启动后被 SubStore 中的历史旧端口副本反向覆盖。
			if stSep := getEndpoint(st.Config.URL); stSep != "" && staticNodeURLSet[stSep] && ep != "" && ep != stSep {
				logger.Warnf("[MONITOR] Preserving static config URL for %s (%s), ignoring stale SubStore URL (%s)", st.Config.Name, stSep, ep)
				validSelfSet[matchedKey] = true
				continue
			}
			targetKey := s.uniqueStateKeyLocked(n, matchedKey)
			if matchedKey != targetKey {
				delete(s.nodeStates, matchedKey)
				s.nodeStates[targetKey] = st
				matchedKey = targetKey
			}
			validSelfSet[matchedKey] = true
			// 保留已配置的 VPSID / PublicPort / PrivatePort，避免 SubStore 纯文本链接冲掉实例元数据
			n.VPSID = st.Config.VPSID
			n.PublicPort = st.Config.PublicPort
			n.PrivatePort = st.Config.PrivatePort
			st.Config.URL = n.URL
			st.Config.Name = n.Name
			st.Config.IsSelf = true
			nodeID := s.canonicalNodeIDFor(st.Config, matchedKey)
			if st.LastResult != nil {
				st.LastResult.ID = nodeID
				st.LastResult.NodeID = nodeID
				st.LastResult.VPSID = st.Config.VPSID
				st.LastResult.PrivatePort = st.Config.PrivatePort
				st.LastResult.Name = n.Name
				st.LastResult.OriginalURL = n.URL
				st.LastResult.NodeType = nodeType
			}
		} else {
			stateKey := s.uniqueStateKeyLocked(n, "")
			nodeID := s.canonicalNodeIDFor(n, stateKey)
			validSelfSet[stateKey] = true
			s.nodeStates[stateKey] = &NodeState{
				Config: n,
				LastResult: &model.NodeProbeResult{
					ID:          nodeID,
					NodeID:      nodeID,
					Name:        n.Name,
					OriginalURL: n.URL,
					NodeType:    nodeType,
					IsSelf:      true,
					Online:      true,
					ExitCountry: model.ResolveCountry("", n.Name),
				},
			}
		}
	}

	// 静态配置文件中显式标记为 is_self 的也保留 (含线路机与家宽机)
	for _, n := range cfg.Monitor.Nodes {
		if n.IsSelf {
			if key, _ := s.findMatchingStateLocked(n); key != "" {
				validSelfSet[key] = true
			} else if n.Name != "" {
				validSelfSet[n.Name] = true
			}
		}
	}
	for _, n := range cfg.Monitor.ResidentialNodes {
		if n.IsSelf {
			if key, _ := s.findMatchingStateLocked(n); key != "" {
				validSelfSet[key] = true
			} else if n.Name != "" {
				validSelfSet[n.Name] = true
			}
		}
	}
	for _, n := range s.residentialNodes {
		if n.IsSelf && (n.Name != "" || n.URL != "") {
			if key, _ := s.findMatchingStateLocked(n); key != "" {
				validSelfSet[key] = true
			} else if n.Name != "" {
				validSelfSet[n.Name] = true
			}
		}
	}

	// 彻底清理掉非自建的外部节点 (外部连接不检测)
	removedCount := 0
	for key, state := range s.nodeStates {
		if !validSelfSet[key] || !state.Config.IsSelf {
			delete(s.nodeStates, key)
			removedCount++
		}
	}

	if removedCount > 0 {
		logger.Infof("[MONITOR] Pruned %d external/non-self nodes from monitor. Only self-hosted nodes remain.", removedCount)
	}

	logger.Sync("[MONITOR] Dynamically synchronized %d self-hosted monitor nodes (total monitored: %d)", len(dynamicNodes), len(s.nodeStates))
	return nil
}

func (s *Scheduler) Stop() {
	if s.cancel != nil {
		s.cancel()
	}
}

// RunAllChecks 对已配置的监控节点全量执行检测并分类落盘 (仅探测自建节点)
func (s *Scheduler) RunAllChecks(ctx context.Context, checkSplit bool) *model.BatchProbeResponse {
	s.checkMu.Lock()
	defer s.checkMu.Unlock()

	s.mu.RLock()
	var links []string
	for _, state := range s.nodeStates {
		if !state.Config.IsSelf {
			continue
		}
		links = append(links, state.Config.URL)
		// 预热上一次已知健康的海外节点作为候选探针
		if state.LastResult != nil && state.LastResult.Online && !state.LastResult.ChinaExit {
			if s.engine != nil && state.LastResult.Diagnostic != nil {
				s.engine.UpdateHealthyPeer(probe.PeerProxyCandidate{
					Name: state.LastResult.Name,
					URL:  state.Config.URL,
					Host: state.LastResult.Diagnostic.TargetIP,
					Port: state.LastResult.Diagnostic.TargetPort,
				})
			}
		}
	}
	s.mu.RUnlock()

	if len(links) == 0 {
		return nil
	}

	if s.engine == nil {
		logger.Warnf("[MONITOR] Probe engine is nil, skipping checks")
		return nil
	}

	cfg := s.getConfig()
	if cfg == nil {
		cfg = &config.Config{}
	}

	req := &model.BatchProbeRequest{
		Links:              links,
		IsSelf:             true,
		SyncSubStore:       cfg.Monitor.AutoSyncSubStore,
		CheckDetailedSplit: checkSplit,
		TimeoutSeconds:     cfg.Probe.DefaultTimeout,
	}

	resp := s.engine.ProbeBatch(ctx, req)
	if resp == nil {
		return nil
	}

	runID := fmt.Sprintf("run-%d", time.Now().UnixNano())
	probeKind := model.ProbeKindHealth
	if checkSplit {
		probeKind = model.ProbeKindSplit
	}
	for _, res := range resp.Results {
		if res == nil {
			continue
		}
		res.ProbeKind = probeKind
		res.RunID = runID
		res.EnsureNodeID()
	}

	// 1. 结构化分类与自愈编排 (区分线路机、家宽机)
	var transitNodes []*model.NodeProbeResult
	var resiNodes []*model.NodeProbeResult
	var healthyTransits []*model.NodeProbeResult

	s.mu.RLock()
	knownResi := make(map[string]bool, len(s.residentialNodes))
	for _, r := range s.residentialNodes {
		if r.Name != "" {
			knownResi[r.Name] = true
		}
		if r.URL != "" {
			knownResi[r.URL] = true
		}
	}
	s.mu.RUnlock()

	for _, res := range resp.Results {
		isResi := model.IsResidentialNode(res.Name, res.OriginalURL, res.Protocol) || knownResi[res.Name] || knownResi[res.OriginalURL]
		if isResi {
			res.NodeType = "residential"
			resiNodes = append(resiNodes, res)
		} else {
			res.NodeType = "transit"
			transitNodes = append(transitNodes, res)
			if res.Online {
				healthyTransits = append(healthyTransits, res)
				// 若尚未测速，先依延迟赋予基础评分
				if res.Score <= 0 {
					res.Score = speedtest.CalculateScore(&model.SpeedResult{SpeedMbps: 50}, res.LatencyMs, true)
				}
			}
		}

		// 自愈判定 1: 端口被墙 (设置诊断动作供具备权限的 VPS 执行方/MCP/AI处置，不单方面静默覆盖原生产URL)
		if res.Diagnostic != nil && res.Diagnostic.FaultType == model.FaultPortBlocked && !isResi {
			res.Diagnostic.ActionType = "AI_CHANGE_PORT"
			res.StatusText = fmt.Sprintf("端口%d被墙(待自愈换端口)", res.Diagnostic.TargetPort)
			if healedURL, err := s.healer.HealPortBlocked(ctx, res); err == nil && healedURL != "" {
				res.HealedURL = healedURL
			}
		}

		// 自愈判定 2: 整机 IP 被墙借道扶持
		if res.Diagnostic != nil && res.Diagnostic.FaultType == model.FaultIPBlocked && !isResi {
			healedURL := s.healer.HealIPBlocked(res, healthyTransits)
			res.HealedURL = healedURL
			res.StatusText = "整墙借道扶持"
		}
	}

	// 2. 对线路机按综合得分排序，并注册到 ProbeEngine 供两跳链式拨号解析
	rankedTransits := speedtest.RankNodes(transitNodes)
	if s.engine != nil {
		transitMap := make(map[string]string, len(transitNodes))
		for _, t := range transitNodes {
			if t != nil && t.Name != "" && t.OriginalURL != "" {
				transitMap[t.Name] = t.OriginalURL
			}
		}
		s.engine.RegisterTransitNodes(transitMap)
	}

	// 3. 组装智能链式与全网状中继代理
	uniqueResis := deduplicateNodeResults(resiNodes)
	chainLinks := s.healer.BuildSmartChains(rankedTransits, uniqueResis)
	if fullMeshChains := s.healer.BuildFullMeshRegionalChains(rankedTransits, uniqueResis); len(fullMeshChains) > 0 {
		chainLinks = fullMeshChains
	}
	chainLinks = mergeCustomChains(chainLinks)

	// 4. 更新状态与持久化 (优先按 NodeID -> OriginalURL -> (host,port,scheme) 精准匹配，保留实例身份元数据与既有测速结果)
	var events [][2]*model.NodeProbeResult
	s.mu.Lock()
	for _, res := range resp.Results {
		_, matched := s.findStateByProbeResultLocked(res)
		if matched != nil {
			res.VPSID = matched.Config.VPSID
			res.PrivatePort = matched.Config.PrivatePort
			if res.Name == "" {
				res.Name = matched.Config.Name
			}
			if matched.LastResult != nil && matched.LastResult.NodeID != "" {
				res.NodeID = matched.LastResult.NodeID
			} else {
				res.EnsureNodeID()
			}
			res.ID = res.NodeID
			if res.Speed == nil && matched.LastResult != nil && matched.LastResult.Speed != nil {
				res.Speed = matched.LastResult.Speed.Clone()
				res.Score = speedtest.CalculateScore(res.Speed, res.LatencyMs, res.Online)
			}
			// 送中判定不确定时保持上一轮结论，不默认不送中污染干净组
			if res.ChinaExitUncertain && matched.LastResult != nil && !matched.LastResult.TestedAt.IsZero() {
				res.ChinaExit = matched.LastResult.ChinaExit
				res.Category = classifier.Classify(res.IsSelf, res.Online, res.ChinaExit)
			}
			prevResult := matched.LastResult.Clone()
			matched.LastResult = res.Clone()
			matched.LastChecked = time.Now()
			if prevResult != nil {
				events = append(events, [2]*model.NodeProbeResult{prevResult, matched.LastResult.Clone()})
			}
		} else {
			res.EnsureNodeID()
		}
	}
	s.mu.Unlock()

	if s.store != nil {
		for _, res := range resp.Results {
			_ = s.store.SaveResult(ctx, res)
		}
		for _, ev := range events {
			s.recordNodeEvents(ctx, ev[0], ev[1])
		}
	}

	// 4.5 真实两跳探测「线路机 ➔ 中转服务器 ➔ 家宽机」端到端连通性与延迟
	total := len(resp.Results)
	engineHealthy := total == 0 || float64(resp.EngineErrors)/float64(total) < 0.30
	if engineHealthy && len(chainLinks) > 0 {
		probedChains := s.probeChains(ctx, chainLinks, rankedTransits, uniqueResis)
		s.mu.Lock()
		newChainMap := make(map[string]*model.NodeProbeResult, len(probedChains))
		for _, cr := range probedChains {
			if cr != nil && cr.OriginalURL != "" {
				newChainMap[cr.OriginalURL] = cr
			}
		}
		s.chainResults = newChainMap
		s.mu.Unlock()
	}

	// 4.6 离线率状态机（仅健康轮计入样本；分流轮不推进状态机）
	if !checkSplit {
		s.evaluateOfflineRates(ctx, runID, engineHealthy)
	}

	// 5. 三层独立订阅与总集合原子推送至 Sub-Store (带开关控制与引擎故障熔断保护)
	if s.substoreClient != nil && s.isSubStoreEnabled() && cfg.Monitor.AutoSyncSubStore {
		if !engineHealthy {
			ratio := float64(resp.EngineErrors) / float64(total)
			logger.Event(logger.LevelWarn, "substore", "sync_skipped",
				fmt.Sprintf("reason=engine_error_ratio ratio=%.2f threshold=0.30 total=%d engine_err=%d",
					ratio, total, resp.EngineErrors))
		} else {
			// 方案B：五维智能策略组分类 (线路机、美区全家桶、日区全家桶、其他、送中隔离)
			removedIDs, removedURLs, removedNames, removedChains := s.currentRemovedSets()
			fiveGroups := ClassifyIntoFiveGroupsWithPolicy(rankedTransits, uniqueResis, chainLinks, FiveGroupPolicy{
				ChainResults:    s.GetChainResultMap(),
				RemovedIDs:      removedIDs,
				RemovedURLs:     removedURLs,
				RemovedNames:    removedNames,
				RemovedChainIDs: removedChains,
				Now:             time.Now(),
				ChainFreshness:  ChainResultFreshness,
			})
			prevMut := s.substoreClient.MutationCount()
			s.syncMu.Lock()
			err := s.substoreClient.SyncFiveGroups(ctx, fiveGroups)
			s.syncMu.Unlock()
			if err != nil {
				logger.Event(logger.LevelWarn, "substore", "sync_failed", fmt.Sprintf("error=%v", err))
			} else {
				mutated := s.substoreClient.MutationCount() > prevMut
				logger.Event(logger.LevelInfo, "substore", "sync_done",
					fmt.Sprintf("transit=%d resi=%d chains=%d five_groups=synced mutated=%v", len(fiveGroups.TransitNodes), len(uniqueResis), len(chainLinks), mutated))
				if mutated {
					s.mu.RLock()
					hook := s.onSubStoreSync
					s.mu.RUnlock()
					if hook != nil {
						go hook()
					}
				}
			}
		}
	}
	if checkSplit {
		s.incQuota(false, true)
	}

	s.maybeScheduleResidentialGatewayHeal(resp.Results, len(healthyTransits))

	return resp
}

// maybeScheduleResidentialGatewayHeal schedules residential shared-gateway NAT port healing asynchronously
// outside s.checkMu so RunAllChecks never blocks on SSH/hub calls and AutoHealer remains isolated.
func (s *Scheduler) maybeScheduleResidentialGatewayHeal(results []*model.NodeProbeResult, healthyTransits int) {
	if s == nil || len(results) == 0 || healthyTransits < 1 {
		return
	}
	s.mu.RLock()
	mgr := s.vpsMgr
	instID := s.residentialSyncStatus.InstanceID
	s.mu.RUnlock()
	if mgr == nil {
		return
	}

	snapshot := make([]*model.NodeProbeResult, 0, len(results))
	for _, r := range results {
		if r != nil {
			snapshot = append(snapshot, r.Clone())
		}
	}

	go func(m *vpsmgr.Manager, instanceID string, resSnap []*model.NodeProbeResult, transits int) {
		ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
		defer cancel()

		var probeFn func(context.Context, string) *model.NodeProbeResult
		if s.engine != nil {
			probeFn = func(pctx context.Context, link string) *model.NodeProbeResult {
				return s.engine.ProbeOne(pctx, link, true, false, 8)
			}
		}

		m.EvaluateResidentialGatewayHeal(ctx, vpsmgr.ResidentialGatewayHealInput{
			InstanceID:          instanceID,
			Results:             resSnap,
			HealthyTransitCount: transits,
		}, probeFn, func(hctx context.Context) {
			refreshCtx, rCancel := context.WithTimeout(hctx, 25*time.Second)
			_, _ = s.RefreshResidentialNodes(refreshCtx)
			rCancel()
			s.RunAllChecks(hctx, false)
		})
	}(mgr, instID, snapshot, healthyTransits)
}

// RunSpeedTestOne 仅对指定的单个节点执行测速，避免全局重测浪费带宽与配额
func (s *Scheduler) RunSpeedTestOne(ctx context.Context, nodeName string, isStream bool, durationSec int) (*model.NodeProbeResult, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	if s.engine == nil {
		return nil, fmt.Errorf("probe engine is nil")
	}

	s.mu.RLock()
	preKey, preState, preAmbiguous := s.findStateByQueryDetailedLocked(nodeName)
	preURL := ""
	if preState != nil {
		preURL = preState.Config.URL
		if preState.LastResult != nil && preState.LastResult.OriginalURL != "" {
			preURL = preState.LastResult.OriginalURL
		}
	}
	s.mu.RUnlock()
	if preAmbiguous {
		return nil, fmt.Errorf("ambiguous node query '%s': multiple nodes matched; specify node_id, vps_id, or endpoint", nodeName)
	}
	if preKey == "" || preURL == "" {
		return nil, fmt.Errorf("node '%s' not found", nodeName)
	}

	s.speedMu.Lock()
	defer s.speedMu.Unlock()

	if err := ctx.Err(); err != nil {
		return nil, err
	}

	s.mu.RLock()
	targetKey, state, ambiguous := s.findStateByQueryDetailedLocked(nodeName)
	var targetURL string
	if state != nil {
		targetURL = state.Config.URL
		if state.LastResult != nil && state.LastResult.OriginalURL != "" {
			targetURL = state.LastResult.OriginalURL
		}
	}
	s.mu.RUnlock()

	if ambiguous {
		return nil, fmt.Errorf("ambiguous node query '%s': multiple nodes matched", nodeName)
	}
	if targetKey == "" || targetURL == "" {
		return nil, fmt.Errorf("node '%s' not found", nodeName)
	}

	res, err := s.engine.SpeedTestOne(ctx, targetURL, isStream, durationSec)
	if err != nil {
		return nil, err
	}
	s.incQuota(true, false)

	now := time.Now()
	var updated *model.NodeProbeResult
	s.mu.Lock()
	if state, ok := s.nodeStates[targetKey]; ok && state != nil {
		displayName := resolveNodeDisplayName(state.Config)
		if displayName == "" {
			displayName = targetKey
		}
		nodeID := s.canonicalNodeIDFor(state.Config, targetKey)
		nodeType := "transit"
		if model.IsResidentialNode(displayName, targetURL, "") {
			nodeType = "residential"
		}
		var base *model.NodeProbeResult
		wasOnline := false
		if state.LastResult != nil {
			base = state.LastResult.Clone()
			wasOnline = base.Online
			if base.ID == "" {
				base.ID = nodeID
			}
			if base.NodeID == "" {
				base.NodeID = nodeID
			}
			if base.Name == "" {
				base.Name = displayName
			}
			if base.VPSID == "" {
				base.VPSID = state.Config.VPSID
			}
			if base.PrivatePort == 0 {
				base.PrivatePort = state.Config.PrivatePort
			}
			if base.NodeType == "" {
				base.NodeType = nodeType
			}
			if base.OriginalURL == "" {
				base.OriginalURL = targetURL
			}
			if base.ExitCountry == "" {
				base.ExitCountry = model.ResolveCountry("", base.Name)
			}
		} else {
			base = &model.NodeProbeResult{
				ID:          nodeID,
				NodeID:      nodeID,
				VPSID:       state.Config.VPSID,
				PrivatePort: state.Config.PrivatePort,
				Name:        displayName,
				OriginalURL: targetURL,
				NodeType:    nodeType,
				IsSelf:      state.Config.IsSelf,
				ExitCountry: model.ResolveCountry("", displayName),
			}
		}
		base.Online = true
		base.TestedAt = now
		if base.StatusText == "" || base.StatusText == "待巡检" || !wasOnline {
			base.StatusText = "测速在线"
		}
		base.Category = classifier.Classify(base.IsSelf, base.Online, base.ChinaExit)
		base.Speed = res.Clone()
		if base.LatencyMs > 0 {
			base.Score = speedtest.CalculateScore(base.Speed, base.LatencyMs, true)
		} else {
			base.Score = res.Score
		}
		state.LastResult = base
		state.LastChecked = now
		updated = base.Clone()
	}
	s.mu.Unlock()

	if updated != nil && s.store != nil {
		_ = s.store.SaveResult(ctx, updated)
		if updated.Speed != nil {
			_ = s.store.SaveSpeedHistory(ctx, updated.Name, "manual", updated.Speed, updated.LatencyMs)
		}
	}
	return updated, nil
}

// RunSpeedTestAll 对所有在线线路机执行测速并按得分重排
func (s *Scheduler) RunSpeedTestAll(ctx context.Context, isStream bool, durationSec int) []*model.NodeProbeResult {
	s.speedMu.Lock()
	defer s.speedMu.Unlock()

	if s.engine == nil {
		logger.Warnf("[SPEEDTEST] Probe engine is nil, skipping speed test")
		return nil
	}

	type targetInfo struct {
		key         string
		name        string
		originalURL string
	}

	s.mu.RLock()
	var targets []targetInfo
	for k, state := range s.nodeStates {
		if state.LastResult != nil && state.LastResult.Online && state.LastResult.NodeType == "transit" {
			targets = append(targets, targetInfo{
				key:         k,
				name:        state.LastResult.Name,
				originalURL: state.LastResult.OriginalURL,
			})
		}
	}
	s.mu.RUnlock()

	if len(targets) == 0 {
		return nil
	}

	logger.Infof("[SPEEDTEST] Launching speed tests for %d active transit nodes...", len(targets))
	s.incQuota(true, false)
	for _, t := range targets {
		res, err := s.engine.SpeedTestOne(ctx, t.originalURL, isStream, durationSec)
		if err == nil && res != nil {
			var toSave *model.NodeProbeResult
			s.mu.Lock()
			if state, ok := s.nodeStates[t.key]; ok && state.LastResult != nil {
				cloned := state.LastResult.Clone()
				cloned.Speed = res.Clone()
				cloned.Score = res.Score
				state.LastResult = cloned
				toSave = cloned.Clone()
			}
			s.mu.Unlock()
			if toSave != nil && s.store != nil {
				_ = s.store.SaveResult(ctx, toSave)
				if toSave.Speed != nil {
					speedType := "manual"
					hr := time.Now().Hour()
					if hr >= 19 && hr <= 22 {
						speedType = "peak"
					} else if hr >= 3 && hr <= 6 {
						speedType = "idle"
					}
					_ = s.store.SaveSpeedHistory(ctx, toSave.Name, speedType, toSave.Speed, toSave.LatencyMs)
				}
			}
		} else {
			logger.Warnf("[SPEEDTEST] Speed test for %s failed: %v", t.name, err)
		}
	}

	// 重新聚合排序并同步 Sub-Store
	var allTransits []*model.NodeProbeResult
	var allResis []*model.NodeProbeResult
	s.mu.RLock()
	for _, state := range s.nodeStates {
		if state != nil && state.LastResult != nil {
			cloned := state.LastResult.Clone()
			if cloned.NodeType == "transit" {
				allTransits = append(allTransits, cloned)
			} else {
				allResis = append(allResis, cloned)
			}
		}
	}
	s.mu.RUnlock()

	ranked := speedtest.RankNodes(allTransits)
	uniqueResis := deduplicateNodeResults(allResis)
	chains := s.healer.BuildSmartChains(ranked, uniqueResis)

	if s.substoreClient != nil && s.isSubStoreEnabled() {
		fullMeshChains := s.healer.BuildFullMeshRegionalChains(ranked, uniqueResis)
		if len(fullMeshChains) == 0 {
			fullMeshChains = chains
		}
		fullMeshChains = mergeCustomChains(fullMeshChains)
		removedIDs, removedURLs, removedNames, removedChains := s.currentRemovedSets()
		fiveGroups := ClassifyIntoFiveGroupsWithPolicy(ranked, uniqueResis, fullMeshChains, FiveGroupPolicy{
			ChainResults:    s.GetChainResultMap(),
			RemovedIDs:      removedIDs,
			RemovedURLs:     removedURLs,
			RemovedNames:    removedNames,
			RemovedChainIDs: removedChains,
			Now:             time.Now(),
			ChainFreshness:  ChainResultFreshness,
		})
		s.syncMu.Lock()
		err := s.substoreClient.SyncFiveGroups(ctx, fiveGroups)
		s.syncMu.Unlock()
		if err != nil {
			logger.Event(logger.LevelWarn, "substore", "sync_failed", fmt.Sprintf("speedtest sync error=%v", err))
		}
	}

	return ranked
}

// SyncThreeTierNow 已废弃旧三层架构，自动平滑重定向至方案B五维策略组全量同步 (防旧订阅死灰复燃)
func (s *Scheduler) SyncThreeTierNow(ctx context.Context) error {
	logger.Sync("[SCHEDULER] SyncThreeTierNow invoked; redirecting to SyncFiveGroupsNow to ensure Plan B 5-group integrity")
	return s.SyncFiveGroupsNow(ctx)
}

// SyncFiveGroupsNow 立即执行一次自建五维策略组全量同步 (方案B全网状中继池)
func (s *Scheduler) SyncFiveGroupsNow(ctx context.Context) error {
	s.syncMu.Lock()
	defer s.syncMu.Unlock()

	if s.substoreClient == nil || !s.isSubStoreEnabled() {
		return fmt.Errorf("substore integration is not enabled")
	}

	var allTransits []*model.NodeProbeResult
	var allResis []*model.NodeProbeResult
	s.mu.RLock()
	for _, state := range s.nodeStates {
		if state != nil && state.LastResult != nil {
			cloned := state.LastResult.Clone()
			if cloned.NodeType == "transit" {
				allTransits = append(allTransits, cloned)
			} else {
				allResis = append(allResis, cloned)
			}
		}
	}
	s.mu.RUnlock()

	ranked := speedtest.RankNodes(allTransits)
	uniqueResis := deduplicateNodeResults(allResis)
	fullMeshChains := s.healer.BuildFullMeshRegionalChains(ranked, uniqueResis)
	fullMeshChains = mergeCustomChains(fullMeshChains)

	removedIDs, removedURLs, removedNames, removedChains := s.currentRemovedSets()
	fiveGroups := ClassifyIntoFiveGroupsWithPolicy(ranked, uniqueResis, fullMeshChains, FiveGroupPolicy{
		ChainResults:    s.GetChainResultMap(),
		RemovedIDs:      removedIDs,
		RemovedURLs:     removedURLs,
		RemovedNames:    removedNames,
		RemovedChainIDs: removedChains,
		Now:             time.Now(),
		ChainFreshness:  ChainResultFreshness,
	})
	return s.substoreClient.SyncFiveGroups(ctx, fiveGroups)
}

// mergeCustomChains 合并全网状中继与用户显式定制的动态链式绑定，按 URL 与规范化链式标签去重
func mergeCustomChains(baseChains []string) []string {
	customChains, _ := LoadCustomChains()
	if len(customChains) == 0 {
		return baseChains
	}
	normChainKey := func(raw string) string {
		label := raw
		if idx := strings.Index(raw, "#"); idx != -1 {
			label = raw[idx+1:]
		}
		if uLabel, err := url.QueryUnescape(label); err == nil && uLabel != "" {
			label = uLabel
		}
		tPart, rPart, isChain := ParseChainParts(label)
		if isChain && tPart != "" && rPart != "" {
			return strings.ToLower(strings.TrimSpace(tPart) + "->" + strings.TrimSpace(rPart))
		}
		return ""
	}

	chainSet := make(map[string]bool, len(baseChains)+len(customChains))
	nameSet := make(map[string]bool, len(baseChains)+len(customChains))
	var merged []string
	for _, ch := range baseChains {
		if !chainSet[ch] {
			chainSet[ch] = true
			if nk := normChainKey(ch); nk != "" {
				nameSet[nk] = true
			}
			merged = append(merged, ch)
		}
	}
	for _, cc := range customChains {
		if cc.ChainURL == "" || chainSet[cc.ChainURL] {
			continue
		}
		if nk := normChainKey(cc.ChainURL); nk != "" && nameSet[nk] {
			continue
		}
		chainSet[cc.ChainURL] = true
		if nk := normChainKey(cc.ChainURL); nk != "" {
			nameSet[nk] = true
		}
		merged = append(merged, cc.ChainURL)
	}
	return merged
}

// filterActiveTransitNodes 对线路机节点进行去重、主机分组与灾备热备联动过滤 (CF救活原则: 直连健康时热备隐藏，直连全军覆没时自动提升)
func filterActiveTransitNodes(transits []*model.NodeProbeResult) []string {
	uniqueTransits := deduplicateNodeResults(transits)

	type HostGroup struct {
		HostID      string
		DirectNodes []*model.NodeProbeResult
		RescueNodes []*model.NodeProbeResult
	}
	groups := make(map[string]*HostGroup)
	hostToGroup := make(map[string]string)
	var groupOrder []string

	for _, t := range uniqueTransits {
		gid := getHostGroupKey(t)
		host, _, _ := parseEndpoint(t.OriginalURL)
		if host == "" && t.Diagnostic != nil {
			host = t.Diagnostic.TargetIP
		}
		// 若同直连宿主机未指定冲突 VPSID 且已有分组，按直连 host 归并同机多协议节点；
		// 若节点通过 query/label 显式归属同一 host_group，同时反补 hostToGroup 供救活节点复用
		if isCFRescueNode(t) {
			if existingGID, ok := hostToGroup[gid]; ok && existingGID != "" {
				gid = existingGID
			}
		} else if strings.TrimSpace(t.VPSID) == "" && host != "" {
			if existingGID, ok := hostToGroup[host]; ok {
				gid = existingGID
			} else {
				hostToGroup[host] = gid
			}
		}
		if _, ok := groups[gid]; !ok {
			groups[gid] = &HostGroup{HostID: gid}
			groupOrder = append(groupOrder, gid)
		}
		if isCFRescueNode(t) {
			groups[gid].RescueNodes = append(groups[gid].RescueNodes, t)
		} else {
			groups[gid].DirectNodes = append(groups[gid].DirectNodes, t)
		}
	}

	var activeTransitLinks []string
	for _, gid := range groupOrder {
		grp := groups[gid]
		hasDirectOnline := false
		for _, d := range grp.DirectNodes {
			activeTransitLinks = append(activeTransitLinks, d.OriginalURL)
			if d.Online {
				hasDirectOnline = true
			}
		}

		if hasDirectOnline {
			// 主力直连节点健康！CF 救活节点保持在待命池 (Standby)，从活跃推送订阅中剔除
			for _, r := range grp.RescueNodes {
				logger.Sync("[RESCUE-STANDBY] VPS主机 [%s] 主力直连节点健康在线，CF救活应急节点 [%s] 保持待命 (已从活跃订阅隐藏)", gid, r.Name)
			}
		} else {
			// 主力直连节点全部离线/被墙！自动激活/提升 CF 救活节点塞入订阅
			promoted := 0
			for _, r := range grp.RescueNodes {
				if r.Online {
					activeTransitLinks = append(activeTransitLinks, r.OriginalURL)
					promoted++
					logger.Sync("[RESCUE-ACTIVE] VPS主机 [%s] 直连全部离线！自动激活并提升 CF救活应急节点 [%s] 进入活跃订阅！", gid, r.Name)
				}
			}
			if promoted == 0 {
				// 启动初期或本轮探测尚未完成时，节点结果还是零值（TestedAt 为空），
				// 不能据此判定「直连全离线」，否则每次重启都会误报一轮 TRANSIT-OFFLINE。
				probed := false
				for _, d := range grp.DirectNodes {
					if !d.TestedAt.IsZero() {
						probed = true
						break
					}
				}
				if !probed {
					continue
				}

				if len(grp.RescueNodes) == 0 {
					logger.Debugf("[TRANSIT-OFFLINE] ⚠️ VPS主机 [%s] 主力直连节点当前离线且未配置CF救活备用节点（已保留直连节点由 Clash 原生切换）", gid)
				} else {
					logger.Debugf("[RESCUE-FAILED] ⚠️ VPS主机 [%s] 直连与CF救活节点均不可用（已保留直连节点由 Clash 原生切换）", gid)
				}
			}
		}
	}
	return activeTransitLinks
}

// parseEndpoint 从代理链接中安全提取 (Host, Port, Scheme)
func parseEndpoint(rawURL string) (string, int, string) {
	u, err := url.Parse(rawURL)
	if err != nil {
		return "", 0, ""
	}
	host := u.Hostname()
	portStr := u.Port()
	port := 0
	if p, err := strconv.Atoi(portStr); err == nil {
		port = p
	}
	return host, port, u.Scheme
}

// nodeIdentityKey 提取包含用户凭据/UUID 在内的节点唯一端点标识 (host:port:scheme:user)，
// 避免单端口多 UUID（如懒猫云单端口多出口）被误判为同一节点。
func nodeIdentityKey(rawURL string) string {
	u, err := url.Parse(rawURL)
	if err != nil {
		return rawURL
	}
	host := u.Hostname()
	if host == "" {
		return rawURL
	}
	port := u.Port()
	if port == "" {
		port = "0"
	}
	user := ""
	if u.User != nil {
		user = u.User.String()
	}
	return fmt.Sprintf("%s:%s:%s:%s", host, port, u.Scheme, user)
}

// deduplicateNodeResults 按节点唯一标识 (host:port:scheme:user) 剔除重复节点，同时保留单端口多 UUID 节点。
func deduplicateNodeResults(nodes []*model.NodeProbeResult) []*model.NodeProbeResult {
	seen := make(map[string]bool)
	var unique []*model.NodeProbeResult
	for _, n := range nodes {
		if n == nil {
			continue
		}
		endpoint := nodeIdentityKey(n.OriginalURL)
		if seen[endpoint] {
			continue
		}
		seen[endpoint] = true
		unique = append(unique, n)
	}
	return unique
}

// isCFRescueNode 判定是否为 Cloudflare CDN WS 救活逃生备用节点
func isCFRescueNode(res *model.NodeProbeResult) bool {
	if res == nil {
		return false
	}
	name := strings.ToLower(res.Name)
	rawURL := strings.ToLower(res.OriginalURL)
	if strings.Contains(name, "cf救活") ||
		strings.Contains(name, "救活") ||
		strings.Contains(name, "cf-ws") ||
		strings.Contains(name, "cf/openresty") ||
		strings.Contains(name, "cf-rescue") ||
		strings.Contains(rawURL, "cf-vless") ||
		strings.Contains(rawURL, "%2fcf-") {
		return true
	}
	if u, err := url.Parse(res.OriginalURL); err == nil {
		q := u.Query()
		netType := strings.ToLower(q.Get("type"))
		wsPath := strings.ToLower(q.Get("path"))
		if netType == "ws" && (strings.Contains(wsPath, "/cf") || strings.Contains(strings.ToLower(u.Fragment), "cf-ws")) {
			return true
		}
	}
	return false
}

// normalizeHostStem 从节点显示名中剥离协议、传输方式、救活与描述后缀，提取通用逻辑主机标识。
// second bool 返回是否识别到结构化后缀/集群标签，用于决定是优先按逻辑名合并（如 LAX-Reality + LAX-CF-WS）
// 还是回退到节点真实 host 地址。
func normalizeHostStem(name string) (string, bool) {
	s := strings.TrimSpace(name)
	if s == "" {
		return "", false
	}
	structured := false
	for _, sep := range []string{"—", "-- ", "（", "("} {
		if idx := strings.Index(s, sep); idx > 0 {
			s = strings.TrimSpace(s[:idx])
			structured = true
		}
	}
	s = strings.Trim(s, " -_")
	suffixes := []string{
		"-cf-ws", "-cf-rescue", "-cf", "-rescue", "-standby",
		"-reality-vision", "-reality", "-vision",
		"-ss2022", "-ss", "-vless", "-trojan", "-hysteria2", "-hy2", "-tuic",
		"-ws", "-grpc", "-tls", "-direct", "-duplicate", "-dup", "-nat",
	}
	for {
		lower := strings.ToLower(s)
		trimmed := false
		for _, suf := range suffixes {
			if strings.HasSuffix(lower, suf) && len(s) > len(suf) {
				s = strings.TrimSpace(s[:len(s)-len(suf)])
				s = strings.TrimRight(s, " -_")
				structured = true
				trimmed = true
				break
			}
		}
		if !trimmed {
			break
		}
	}
	// 3. 识别以国家/渠道开头且带显式集群代号的节点名（如 HK-HKG3-NAT / HK-HKG-3-NAT / 香港-HKG3-NAT）
	//    若前缀包含已知厂商标识也仅作通用模式切分；同时兼容独立 cluster code（如 HKG3 -> HKG-3）
	for _, prefix := range []string{"hk-", "jp-", "us-", "sg-", "tw-", "kr-", "de-", "uk-", "香港-", "日本-", "美国-", "新加坡-", "台湾-"} {
		lower := strings.ToLower(s)
		if strings.HasPrefix(lower, prefix) && len(s) > len(prefix) {
			candidate := strings.TrimSpace(s[len(prefix):])
			if cluster, ok := normalizeClusterCode(candidate); ok {
				return cluster, true
			}
		}
	}
	if cluster, ok := normalizeClusterCode(s); ok {
		return cluster, true
	}
	return s, structured
}

// normalizeClusterCode 将标准机房/节点集群编号（如 HKG3 / HKG-3）统一格式化为 ABC-N。
func normalizeClusterCode(raw string) (string, bool) {
	raw = strings.TrimSpace(strings.ToUpper(raw))
	if raw == "" {
		return "", false
	}
	compact := strings.ReplaceAll(raw, "-", "")
	if len(compact) < 3 || len(compact) > 6 {
		return "", false
	}
	splitIdx := -1
	for i, r := range compact {
		if r >= '0' && r <= '9' {
			splitIdx = i
			break
		}
		if r < 'A' || r > 'Z' {
			return "", false
		}
	}
	if splitIdx < 2 || splitIdx >= len(compact) {
		return "", false
	}
	letters := compact[:splitIdx]
	digits := compact[splitIdx:]
	if len(digits) > 2 {
		return "", false
	}
	for _, r := range digits {
		if r < '0' || r > '9' {
			return "", false
		}
	}
	return letters + "-" + digits, true
}

// getHostGroupKey 根据节点标签、VPSID、URL 查询 group 参数与连接端点动态归属主机分组（零硬编码 IP/域名）。
func getHostGroupKey(res *model.NodeProbeResult) string {
	if res == nil {
		return "unknown"
	}
	host, _, _ := parseEndpoint(res.OriginalURL)
	if host == "" && res.Diagnostic != nil {
		host = res.Diagnostic.TargetIP
	}
	if u, err := url.Parse(res.OriginalURL); err == nil {
		q := u.Query()
		if g := strings.TrimSpace(q.Get("host_group")); g != "" {
			return g
		}
		if g := strings.TrimSpace(q.Get("group")); g != "" {
			return g
		}
	}
	if strings.TrimSpace(res.VPSID) != "" {
		return "vps:" + strings.TrimSpace(res.VPSID)
	}
	if model.IsResidentialNode(res.Name, res.OriginalURL, res.Protocol) {
		if host != "" {
			return host
		}
		if res.Name != "" {
			return res.Name
		}
		return "unknown"
	}
	stem, structured := normalizeHostStem(res.Name)
	if (structured || isCFRescueNode(res)) && stem != "" {
		return stem
	}
	if host != "" {
		return host
	}
	if stem != "" {
		return stem
	}
	return res.Name
}

// GetStatus 返回当前所有监控节点的实时健康度与分组 (返回深拷贝，彻底隔离并发读写冲突)
func (s *Scheduler) GetStatus() map[string]*NodeState {
	s.mu.RLock()
	defer s.mu.RUnlock()

	copyMap := make(map[string]*NodeState, len(s.nodeStates))
	for k, v := range s.nodeStates {
		if v == nil {
			continue
		}
		copyMap[k] = v.Clone()
	}
	return copyMap
}

// GetChainResults 返回最近一次真实两跳探测的所有链式链路结果深拷贝副本
func (s *Scheduler) GetChainResults() []*model.NodeProbeResult {
	s.mu.RLock()
	defer s.mu.RUnlock()
	out := make([]*model.NodeProbeResult, 0, len(s.chainResults))
	for _, r := range s.chainResults {
		if r != nil {
			out = append(out, r.Clone())
		}
	}
	return out
}

// GetChainResultMap 返回按 URL 和 Name 索引的真实链式探测结果深拷贝副本
func (s *Scheduler) GetChainResultMap() map[string]*model.NodeProbeResult {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.chainResultMapLocked()
}

func (s *Scheduler) chainResultMapLocked() map[string]*model.NodeProbeResult {
	out := make(map[string]*model.NodeProbeResult, len(s.chainResults)*2)
	for _, r := range s.chainResults {
		if r != nil {
			cp := r.Clone()
			if cp.OriginalURL != "" {
				out[cp.OriginalURL] = cp
			}
			if cp.Name != "" {
				out[cp.Name] = cp
			}
		}
	}
	return out
}

// OrchestratorSnapshot 供编排器无锁消费的原子状态深拷贝快照，杜绝持锁重入与跨 goroutine 竞态。
type OrchestratorSnapshot struct {
	AllTransits    []*model.NodeProbeResult
	ActiveTransits []*model.NodeProbeResult
	Resis          []*model.NodeProbeResult
	ChainProbedMap map[string]*model.NodeProbeResult
	RateSnapshots  map[string]model.OfflineRateSnapshot
}

// SnapshotForOrchestrator 在单次读锁内完成节点结果、链式探测结果与离线率快照的完整深拷贝。
func (s *Scheduler) SnapshotForOrchestrator() OrchestratorSnapshot {
	snap := OrchestratorSnapshot{}
	s.mu.RLock()
	defer s.mu.RUnlock()

	for _, state := range s.nodeStates {
		if state == nil || state.LastResult == nil {
			continue
		}
		res := state.LastResult.Clone()
		if res.NodeType == "residential" {
			snap.Resis = append(snap.Resis, res)
		} else {
			snap.AllTransits = append(snap.AllTransits, res)
			if res.Online {
				snap.ActiveTransits = append(snap.ActiveTransits, res)
			}
		}
	}

	snap.ChainProbedMap = s.chainResultMapLocked()
	if len(s.rateSnapshots) > 0 {
		snap.RateSnapshots = make(map[string]model.OfflineRateSnapshot, len(s.rateSnapshots))
		for k, v := range s.rateSnapshots {
			snap.RateSnapshots[k] = v
		}
	}
	return snap
}

func (s *Scheduler) probeChains(ctx context.Context, chainLinks []string, transits []*model.NodeProbeResult, resis []*model.NodeProbeResult) []*model.NodeProbeResult {
	if s.engine == nil || len(chainLinks) == 0 {
		return nil
	}
	cfg := s.getConfig()
	concurrency := 0
	timeoutSec := 0
	if cfg != nil {
		concurrency = cfg.Probe.MaxConcurrency
		timeoutSec = cfg.Probe.DefaultTimeout
	}
	if concurrency <= 0 {
		concurrency = 6
	}
	if concurrency > 10 {
		concurrency = 10
	}
	if timeoutSec <= 0 {
		timeoutSec = 8
	}

	results := make([]*model.NodeProbeResult, len(chainLinks))
	sem := make(chan struct{}, concurrency)
	var wg sync.WaitGroup

	for i, ch := range chainLinks {
		wg.Add(1)
		go func(idx int, link string) {
			defer wg.Done()
			sem <- struct{}{}
			defer func() { <-sem }()

			if idx > 0 {
				time.Sleep(time.Duration((idx%4)*25) * time.Millisecond)
			}

			label := link
			if hashIdx := strings.Index(link, "#"); hashIdx != -1 {
				label = link[hashIdx+1:]
			}
			if uLabel, err := url.QueryUnescape(label); err == nil {
				label = uLabel
			}
			transitPart, targetPart, _ := ParseChainParts(label)

			var transitChina bool
			var transitRes *model.NodeProbeResult
			for _, t := range transits {
				if t != nil && MatchTransitCandidate(t.Name, transitPart) {
					transitRes = t
					if t.ChinaExit {
						transitChina = true
					}
					break
				}
			}
			var inheritResi *model.NodeProbeResult
			for _, r := range resis {
				if r != nil && MatchResidentialCandidate(r.Name, targetPart) {
					inheritResi = r
					break
				}
			}

			cr := s.engine.ProbeChainFast(ctx, link, inheritResi, transitChina, timeoutSec)
			if cr != nil {
				cr.ProbeKind = model.ProbeKindChain
				cr.EnsureNodeID()
				// 分段记录：段延迟取各段直连实测值，来源标明 measured，不冒充合成值
				if transitRes != nil {
					ft := model.FaultType("")
					if transitRes.Diagnostic != nil {
						ft = transitRes.Diagnostic.FaultType
					}
					cr.Segments = append(cr.Segments, model.ChainSegmentResult{
						Name: transitRes.Name, Role: "transit", Online: transitRes.Online,
						LatencyMs: transitRes.LatencyMs, LatencySource: "measured",
						ChinaExit: transitRes.ChinaExit, FaultType: ft, TestedAt: transitRes.TestedAt,
					})
				}
				if inheritResi != nil {
					ft := model.FaultType("")
					if inheritResi.Diagnostic != nil {
						ft = inheritResi.Diagnostic.FaultType
					}
					cr.Segments = append(cr.Segments, model.ChainSegmentResult{
						Name: inheritResi.Name, Role: "landing", Online: inheritResi.Online,
						LatencyMs: inheritResi.LatencyMs, LatencySource: "measured",
						ChinaExit: inheritResi.ChinaExit, FaultType: ft, TestedAt: inheritResi.TestedAt,
					})
				}
				// 失败段定位
				if !cr.Online && cr.OfflineReason != "probe_engine_error" {
					switch {
					case transitRes != nil && !transitRes.Online:
						cr.FailedSegment = "transit"
					case inheritResi != nil && !inheritResi.Online && !(inheritResi.Diagnostic != nil && inheritResi.Diagnostic.FaultType == model.FaultResidentialDirectBlocked):
						cr.FailedSegment = "landing"
					default:
						cr.FailedSegment = "exit"
					}
				}
				// 链结果落盘（整链离线率与分段回溯的数据基础）
				if s.store != nil {
					tName, lName := "", ""
					if transitRes != nil {
						tName = transitRes.Name
					}
					if inheritResi != nil {
						lName = inheritResi.Name
					}
					_ = s.store.SaveChainResult(ctx, cr, tName, lName)
				}
			}
			results[idx] = cr
		}(i, ch)
	}
	wg.Wait()

	onlineCnt := 0
	for _, r := range results {
		if r != nil && r.Online {
			onlineCnt++
		}
	}
	logger.Infof("[CHAIN-PROBE] Probed %d chained links via sing-box detour: online=%d offline=%d", len(results), onlineCnt, len(results)-onlineCnt)
	return results
}

// ClassifyIntoFiveGroups 将自建线路机、家宽机与链式代理编排为五维自建策略组 (方案B)
func ClassifyIntoFiveGroups(transits []*model.NodeProbeResult, resis []*model.NodeProbeResult, chains []string) model.FiveGroupPayload {
	return ClassifyIntoFiveGroupsWithPolicy(transits, resis, chains, FiveGroupPolicy{})
}

// SetHealerForTest 测试钩子
func (s *Scheduler) SetHealerForTest(h *healer.Healer) {
	s.healer = h
}

// InjectNodeStateForTest 测试注入节点状态钩子（存入深拷贝，隔离外部并发写）。
func (s *Scheduler) InjectNodeStateForTest(key string, res *model.NodeProbeResult) {
	s.mu.Lock()
	defer s.mu.Unlock()
	isSelf := true
	origURL := ""
	if res != nil {
		isSelf = res.IsSelf
		origURL = res.OriginalURL
	}
	s.nodeStates[key] = &NodeState{
		Config:     config.MonitoredNode{Name: key, URL: origURL, IsSelf: isSelf},
		LastResult: res.Clone(),
	}
}

// InjectChainResultForTest 测试注入两跳链式实测结果钩子（存入深拷贝，隔离外部并发写）。
func (s *Scheduler) InjectChainResultForTest(res *model.NodeProbeResult) {
	if res == nil {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.chainResults == nil {
		s.chainResults = make(map[string]*model.NodeProbeResult)
	}
	key := res.OriginalURL
	if key == "" {
		key = res.Name
	}
	if key == "" {
		return
	}
	s.chainResults[key] = res.Clone()
}

// UpsertTransitNode 运行时热注册或更新自建线路机监控节点（并同步内存配置列表）。
// 按 VPSID / (host, port, scheme) 复合键识别实体，杜绝同 IP 多 NAT 实例（如 #10674 与 #10919）互相覆盖或误删。
func (s *Scheduler) UpsertTransitNode(node config.MonitoredNode) {
	if strings.TrimSpace(node.URL) == "" {
		return
	}
	node.IsSelf = true
	node.Name = resolveNodeDisplayName(node)

	s.mu.Lock()
	defer s.mu.Unlock()

	s.cfgMu.Lock()
	if s.cfg == nil {
		s.cfg = &config.Config{}
	}
	replacedCfg := false
	for idx, n := range s.cfg.Monitor.Nodes {
		if monitoredNodeSameIdentity(n, node) {
			if node.VPSID == "" {
				node.VPSID = n.VPSID
			}
			if node.PublicPort == 0 {
				node.PublicPort = n.PublicPort
			}
			if node.PrivatePort == 0 {
				node.PrivatePort = n.PrivatePort
			}
			s.cfg.Monitor.Nodes[idx] = node
			replacedCfg = true
			break
		}
	}
	if !replacedCfg {
		s.cfg.Monitor.Nodes = append(s.cfg.Monitor.Nodes, node)
	}
	s.cfgMu.Unlock()

	matchedKey, st := s.findMatchingStateLocked(node)
	if matchedKey != "" && st != nil {
		if node.VPSID == "" {
			node.VPSID = st.Config.VPSID
		}
		if node.PublicPort == 0 {
			node.PublicPort = st.Config.PublicPort
		}
		if node.PrivatePort == 0 {
			node.PrivatePort = st.Config.PrivatePort
		}
		targetKey := s.uniqueStateKeyLocked(node, matchedKey)
		if matchedKey != targetKey {
			delete(s.nodeStates, matchedKey)
			s.nodeStates[targetKey] = st
			matchedKey = targetKey
		}
		nodeID := s.canonicalNodeIDFor(node, matchedKey)
		st.Config = node
		if st.LastResult != nil {
			st.LastResult.ID = nodeID
			st.LastResult.NodeID = nodeID
			st.LastResult.VPSID = node.VPSID
			st.LastResult.PrivatePort = node.PrivatePort
			st.LastResult.Name = node.Name
			st.LastResult.OriginalURL = node.URL
			st.LastResult.NodeType = "transit"
			st.LastResult.IsSelf = true
			st.LastResult.ExitCountry = model.ResolveCountry(st.LastResult.ExitCountry, node.Name)
		}
	} else {
		stateKey := s.uniqueStateKeyLocked(node, "")
		nodeID := s.canonicalNodeIDFor(node, stateKey)
		s.nodeStates[stateKey] = &NodeState{
			Config: node,
			LastResult: &model.NodeProbeResult{
				ID:          nodeID,
				NodeID:      nodeID,
				VPSID:       node.VPSID,
				PrivatePort: node.PrivatePort,
				Name:        node.Name,
				OriginalURL: node.URL,
				NodeType:    "transit",
				IsSelf:      true,
				Online:      false,
				StatusText:  "待巡检",
				ExitCountry: model.ResolveCountry("", node.Name),
			},
		}
	}
}

// UpdateNodeURL 在端口自愈后热更新调度器内存中的节点链接。
func (s *Scheduler) UpdateNodeURL(oldURL, newURL string) {
	if oldURL == "" || newURL == "" || oldURL == newURL {
		return
	}
	_, newPort, _ := parseEndpoint(newURL)
	s.mu.Lock()
	defer s.mu.Unlock()
	s.cfgMu.Lock()
	if s.cfg != nil {
		for idx, n := range s.cfg.Monitor.Nodes {
			if n.URL == oldURL {
				s.cfg.Monitor.Nodes[idx].URL = newURL
				if newPort > 0 {
					s.cfg.Monitor.Nodes[idx].PublicPort = newPort
				}
			}
		}
	}
	s.cfgMu.Unlock()
	for _, st := range s.nodeStates {
		if st != nil && st.Config.URL == oldURL {
			st.Config.URL = newURL
			if newPort > 0 {
				st.Config.PublicPort = newPort
			}
			if st.LastResult != nil {
				st.LastResult.OriginalURL = newURL
			}
		}
	}
}

// ReloadMonitoredNodes 在 /api/config/reload 后将最新配置中的节点列表热同步至调度器内存。
func (s *Scheduler) ReloadMonitoredNodes(nodes []config.MonitoredNode) {
	s.mu.Lock()
	defer s.mu.Unlock()

	s.cfgMu.Lock()
	if s.cfg == nil {
		s.cfg = &config.Config{}
	}
	s.cfg.Monitor.Nodes = append([]config.MonitoredNode(nil), nodes...)
	s.cfgMu.Unlock()
	for _, n := range nodes {
		n.Name = resolveNodeDisplayName(n)
		matchedKey, st := s.findMatchingStateLocked(n)
		if matchedKey != "" && st != nil {
			targetKey := s.uniqueStateKeyLocked(n, matchedKey)
			if matchedKey != targetKey {
				delete(s.nodeStates, matchedKey)
				s.nodeStates[targetKey] = st
				matchedKey = targetKey
			}
			st.Config = n
			nodeID := s.canonicalNodeIDFor(n, matchedKey)
			if st.LastResult != nil && n.URL != "" {
				st.LastResult.ID = nodeID
				st.LastResult.NodeID = nodeID
				st.LastResult.VPSID = n.VPSID
				st.LastResult.PrivatePort = n.PrivatePort
				st.LastResult.Name = n.Name
				st.LastResult.OriginalURL = n.URL
				st.LastResult.IsSelf = n.IsSelf
			}
		} else {
			nodeType := "transit"
			if model.IsResidentialNode(n.Name, n.URL, "") {
				nodeType = "residential"
			}
			stateKey := s.uniqueStateKeyLocked(n, "")
			nodeID := s.canonicalNodeIDFor(n, stateKey)
			s.nodeStates[stateKey] = &NodeState{
				Config: n,
				LastResult: &model.NodeProbeResult{
					ID:          nodeID,
					NodeID:      nodeID,
					VPSID:       n.VPSID,
					PrivatePort: n.PrivatePort,
					Name:        n.Name,
					OriginalURL: n.URL,
					NodeType:    nodeType,
					IsSelf:      n.IsSelf,
					Online:      false,
					StatusText:  "待巡检",
					ExitCountry: model.ResolveCountry("", n.Name),
				},
			}
		}
	}
}

// MatchNodeName 精确匹配节点名称，安全兼容带有国旗/emoji 前缀的变体，杜绝子串碰撞误杀
func MatchNodeName(a, b string) bool {
	a = strings.TrimSpace(a)
	b = strings.TrimSpace(b)
	if a == "" || b == "" {
		return false
	}
	if a == b || strings.EqualFold(a, b) {
		return true
	}
	lowerA := strings.ToLower(a)
	lowerB := strings.ToLower(b)
	if strings.HasSuffix(lowerA, lowerB) {
		prefix := strings.TrimSpace(lowerA[:len(lowerA)-len(lowerB)])
		if isEmojiOrSymbolPrefix(prefix) {
			return true
		}
	}
	if strings.HasSuffix(lowerB, lowerA) {
		prefix := strings.TrimSpace(lowerB[:len(lowerB)-len(lowerA)])
		if isEmojiOrSymbolPrefix(prefix) {
			return true
		}
	}
	return false
}

func isEmojiOrSymbolPrefix(prefix string) bool {
	prefix = strings.TrimSpace(prefix)
	if prefix == "" {
		return true
	}
	for _, r := range prefix {
		if unicode.IsLetter(r) || unicode.IsDigit(r) {
			return false
		}
	}
	return true
}
