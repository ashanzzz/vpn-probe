package monitor

import (
	"context"
	"fmt"
	"net/url"
	"strings"
	"time"

	"vpn-probe/internal/logger"
	"vpn-probe/internal/model"
	"vpn-probe/internal/store"
)

// RateRuleParams 返回下发给前端的离线率规则参数。
func (s *Scheduler) RateRuleParams() model.OfflineRateRuleParams {
	return resolveRateParams(s.getConfig()).toModelParams()
}

// GetRateSnapshot 返回某节点的最近一次离线率快照。
func (s *Scheduler) GetRateSnapshot(nodeID string) (model.OfflineRateSnapshot, bool) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	snap, ok := s.rateSnapshots[nodeID]
	return snap, ok
}

// GetRateSnapshots 返回全部节点离线率快照副本。
func (s *Scheduler) GetRateSnapshots() map[string]model.OfflineRateSnapshot {
	s.mu.RLock()
	defer s.mu.RUnlock()
	out := make(map[string]model.OfflineRateSnapshot, len(s.rateSnapshots))
	for k, v := range s.rateSnapshots {
		out[k] = v
	}
	return out
}

// IsNodeRemoved 判断节点当前是否被离线率规则剔除发布（优先精确匹配 node_id，其次匹配 URL/端点；不再把名称当全局唯一键）。
func (s *Scheduler) IsNodeRemoved(nodeID, name, rawURL string) bool {
	s.mu.RLock()
	defer s.mu.RUnlock()
	if nodeID != "" && s.removedNodeIDs[nodeID] {
		return true
	}
	if rawURL != "" && s.removedNodeURLs != nil && s.removedNodeURLs[rawURL] {
		return true
	}
	if ep := model.NodeEndpointKey(rawURL); ep != "" && s.removedNodeURLs != nil && s.removedNodeURLs[ep] {
		return true
	}
	if nodeID == "" && rawURL == "" && name != "" && s.removedNodeIDs[name] {
		return true
	}
	return false
}

func (s *Scheduler) currentRemovedSets() (ids, urls, names, chainURLs map[string]bool) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	ids = map[string]bool{}
	urls = map[string]bool{}
	names = map[string]bool{}
	chainURLs = map[string]bool{}
	for k := range s.removedNodeIDs {
		ids[k] = true
	}
	for k := range s.removedNodeURLs {
		urls[k] = true
	}
	for k := range s.removedChainIDs {
		chainURLs[k] = true
	}
	return ids, urls, names, chainURLs
}

// evaluateOfflineRates 每轮健康巡检后运行离线率状态机（节点 + 链），
// 持久化状态、写分组变更日志，并刷新内存中的剔除集合。
// engineHealthy 为假时全局冻结：不推进任何状态机，只沿用已有剔除集合。
func (s *Scheduler) evaluateOfflineRates(ctx context.Context, runID string, engineHealthy bool) {
	p := resolveRateParams(s.getConfig())
	if !p.Enabled || s.store == nil {
		return
	}
	if !engineHealthy {
		logger.Event(logger.LevelWarn, "offline_rate", "frozen", "reason=engine_error_ratio run="+runID)
		return
	}
	now := time.Now()
	from := now.Add(-p.Window)

	samples, err := s.store.GetSamplesInWindow(ctx, from, now, []string{model.ProbeKindHealth})
	if err != nil {
		logger.Warnf("[OFFLINE-RATE] load samples failed: %v", err)
		return
	}
	byNode := map[string][]*model.NodeProbeResult{}
	for _, r := range samples {
		byNode[r.NodeID] = append(byNode[r.NodeID], r)
	}

	// 当前自建节点池（资格以 Config.IsSelf 为准，外部节点永不进状态机）
	type nodeInfo struct {
		nodeID, name, url, nodeType string
		isSelf                      bool
		online                      bool
		chinaExit                   bool
		region                      string
	}
	s.mu.RLock()
	var nodes []nodeInfo
	for key, st := range s.nodeStates {
		if st == nil || !EligibleForRateRule(st.Config.IsSelf) {
			continue
		}
		nodeID := s.canonicalNodeIDFor(st.Config, key)
		ni := nodeInfo{nodeID: nodeID, name: st.Config.Name, url: st.Config.URL, isSelf: true}
		if st.LastResult != nil {
			if st.LastResult.NodeID != "" {
				ni.nodeID = st.LastResult.NodeID
			}
			ni.nodeType = st.LastResult.NodeType
			ni.online = st.LastResult.Online
			ni.chinaExit = st.LastResult.ChinaExit
			ni.region = model.ResolveCountry(st.LastResult.ExitCountry, st.LastResult.Name)
		}
		nodes = append(nodes, ni)
	}
	s.mu.RUnlock()

	removedIDs := map[string]bool{}
	removedURLs := map[string]bool{}
	snapshots := map[string]model.OfflineRateSnapshot{}

	for _, ni := range nodes {
		nodeSamples := byNode[ni.nodeID]
		// 兼容旧历史行仅以裸名称写入 node_id 的场景（前提：未同时存在显式不同 node_id 串台）
		if len(nodeSamples) == 0 && ni.name != "" && ni.name != ni.nodeID {
			if legacy, err := s.store.GetNodeSamples(ctx, ni.name, from, now, []string{model.ProbeKindHealth}); err == nil && len(legacy) > 0 {
				var filtered []*model.NodeProbeResult
				nh, np, _ := model.ParseNodeEndpoint(ni.url)
				for _, ls := range legacy {
					lh, lp, _ := model.ParseNodeEndpoint(ls.OriginalURL)
					if ls.NodeID != "" && ls.NodeID != ni.name && ls.NodeID != ni.nodeID {
						continue
					}
					if nh != "" && np > 0 && lh != "" && lp > 0 && (lh != nh || lp != np) {
						continue
					}
					filtered = append(filtered, ls)
				}
				nodeSamples = filtered
			}
		}
		snap := ComputeOfflineRate(nodeSamples, now, p)
		if snap.NodeID == "" {
			snap.NodeID = ni.nodeID
			snap.Name = ni.name
			snap.IsSelf = true
			snap.NodeType = ni.nodeType
		}
		row, _ := s.store.GetOfflineRateState(ctx, ni.nodeID)
		if row == nil && ni.name != "" && ni.name != ni.nodeID {
			if legacyRow, _ := s.store.GetOfflineRateState(ctx, ni.name); legacyRow != nil {
				row = legacyRow
			}
		}
		var machine *rateMachine
		var prevState model.GroupRuleState
		var stateSince time.Time
		if row != nil {
			machine = newRateMachine(row.State, row.Published, row.SlotsInState, row.ObserveRoundsDone, row.RemovedAt)
			prevState = row.State
			stateSince = row.StateSince
		} else {
			machine = newRateMachine(model.RuleStateNormal, true, 0, 0, nil)
			prevState = model.RuleStateNormal
			stateSince = now
		}
		changed, reason := machine.Evaluate(snap, p, now)
		snap.State = machine.State
		snapshots[ni.nodeID] = snap
		if !machine.Published {
			removedIDs[ni.nodeID] = true
			if ni.url != "" {
				removedURLs[ni.url] = true
				if ep := model.NodeEndpointKey(ni.url); ep != "" {
					removedURLs[ep] = true
				}
			}
		}
		if changed {
			stateSince = now
			home := ResolveHomeGroup(ni.nodeType, ni.online, ni.chinaExit, ni.region)
			// FromGroup 取上一条变更流水的 ToGroup（无历史时为空），使分组迁移可追溯（验收 M4）
			fromGroup := ""
			if prev, _, err := s.store.GetGroupChanges(ctx, store.GroupChangeFilter{NodeID: ni.nodeID, Limit: 1}); err == nil && len(prev) > 0 {
				fromGroup = prev[0].ToGroup
			}
			_ = s.store.SaveGroupChange(ctx, &model.GroupChangeLogEntry{
				ChangedAt: now,
				NodeID:    ni.nodeID,
				Name:      ni.name,
				IsSelf:    true,
				NodeKind:  ni.nodeType,
				FromState: string(prevState),
				ToState:   string(machine.State),
				FromGroup: fromGroup,
				ToGroup:   home,
				Reason:    reason,
				Actor:     "scheduler",
				RunID:     runID,
				Evidence: map[string]any{
					"offline_rate":     snap.OfflineRate,
					"slots_valid":      snap.SlotsValid,
					"slots_offline":    snap.SlotsOffline,
					"slots_total":      snap.SlotsTotal,
					"slots_engine_err": snap.SlotsEngineErr,
					"china_exit":       ni.chinaExit,
					"last_online":      snap.LastOnline,
				},
			})
		}
		_ = s.store.SaveOfflineRateState(ctx, &store.OfflineRateStateRow{
			NodeID: ni.nodeID, Name: ni.name, State: machine.State, Published: machine.Published,
			StateSince: stateSince, RemovedAt: machine.RemovedAt, SlotsInState: machine.SlotsInState,
			ObserveRoundsDone: machine.ObserveRoundsDone, LastRate: snap.OfflineRate,
			LastSlotsTotal: snap.SlotsValid, LastSlotsOffline: snap.SlotsOffline, UpdatedAt: now,
		})
	}

	// 整链离线率：链样本来自 chain_history，同一套时间槽规则
	removedChains := map[string]bool{}
	chainSamples, err := s.store.GetChainSamples(ctx, from, now)
	if err == nil {
		byChain := map[string][]*model.NodeProbeResult{}
		chainMeta := map[string]*store.ChainHistoryItem{}
		for _, cs := range chainSamples {
			byChain[cs.ChainID] = append(byChain[cs.ChainID], &model.NodeProbeResult{
				NodeID: cs.ChainID, Name: cs.ChainName, Online: cs.Online, LatencyMs: cs.LatencyMs,
				ChinaExit: cs.ChinaExit, OfflineReason: cs.OfflineReason, TestedAt: cs.TestedAt, IsSelf: true, NodeType: "chain",
			})
			chainMeta[cs.ChainID] = cs
		}
		for chainID, csamples := range byChain {
			snap := ComputeOfflineRate(csamples, now, p)
			meta := chainMeta[chainID]
			row, _ := s.store.GetOfflineRateState(ctx, chainID)
			var machine *rateMachine
			var prevState model.GroupRuleState
			var stateSince time.Time
			if row != nil {
				machine = newRateMachine(row.State, row.Published, row.SlotsInState, row.ObserveRoundsDone, row.RemovedAt)
				prevState = row.State
				stateSince = row.StateSince
			} else {
				machine = newRateMachine(model.RuleStateNormal, true, 0, 0, nil)
				prevState = model.RuleStateNormal
				stateSince = now
			}
			changed, reason := machine.Evaluate(snap, p, now)
			snap.State = machine.State
			snapshots[chainID] = snap
			if !machine.Published {
				removedChains[chainID] = true
				if meta != nil && meta.ChainName != "" {
					removedChains[meta.ChainName] = true
				}
			}
			if changed && meta != nil {
				stateSince = now
				// 链条目补 FromGroup/ToGroup（验收 M4）：FromGroup 取上一条流水 ToGroup；
				// ToGroup 按落地端家宽的地区与送中结论推导（与五组编排的链归组口径一致）。
				fromGroup := ""
				if prev, _, err := s.store.GetGroupChanges(ctx, store.GroupChangeFilter{NodeID: chainID, Limit: 1}); err == nil && len(prev) > 0 {
					fromGroup = prev[0].ToGroup
				}
				landingRegion := ""
				s.mu.RLock()
				if _, st := s.findStateByQueryLocked(meta.LandingName); st != nil && st.LastResult != nil {
					landingRegion = model.ResolveCountry(st.LastResult.ExitCountry, st.LastResult.Name)
				}
				s.mu.RUnlock()
				toGroup := ResolveHomeGroup("residential", meta.Online, meta.ChinaExit, landingRegion)
				_ = s.store.SaveGroupChange(ctx, &model.GroupChangeLogEntry{
					ChangedAt: now, NodeID: chainID, Name: meta.ChainName, IsSelf: true, NodeKind: "chain",
					FromState: string(prevState), ToState: string(machine.State), Reason: reason,
					FromGroup: fromGroup, ToGroup: toGroup,
					Actor: "scheduler", RunID: runID, ChainID: chainID,
					Evidence: map[string]any{
						"offline_rate": snap.OfflineRate, "slots_valid": snap.SlotsValid,
						"slots_offline": snap.SlotsOffline, "transit": meta.TransitName, "landing": meta.LandingName,
						"failed_segment": meta.FailedSegment,
					},
				})
			}
			name := chainID
			if meta != nil {
				name = meta.ChainName
			}
			_ = s.store.SaveOfflineRateState(ctx, &store.OfflineRateStateRow{
				NodeID: chainID, Name: name, State: machine.State, Published: machine.Published,
				StateSince: stateSince, RemovedAt: machine.RemovedAt, SlotsInState: machine.SlotsInState,
				ObserveRoundsDone: machine.ObserveRoundsDone, LastRate: snap.OfflineRate,
				LastSlotsTotal: snap.SlotsValid, LastSlotsOffline: snap.SlotsOffline, UpdatedAt: now,
			})
		}
	}

	s.mu.Lock()
	if s.rateSnapshots == nil {
		s.rateSnapshots = map[string]model.OfflineRateSnapshot{}
	}
	for k, v := range snapshots {
		s.rateSnapshots[k] = v
	}
	s.removedNodeIDs = removedIDs
	s.removedNodeURLs = removedURLs
	s.removedChainIDs = removedChains
	s.mu.Unlock()
}

// runRetentionCleanup 按 monitor.offline_rate 保留期清理历史数据。
func (s *Scheduler) runRetentionCleanup(ctx context.Context) {
	if s.store == nil {
		return
	}
	cfg := s.getConfig()
	if cfg == nil {
		return
	}
	oc := cfg.Monitor.OfflineRate
	parse := func(v string, def time.Duration) time.Duration {
		if d, err := time.ParseDuration(v); err == nil && d > 0 {
			return d
		}
		return def
	}
	rc := store.RetentionConfig{
		History:   parse(oc.HistoryRetention, 30*24*time.Hour),
		Speed:     parse(oc.SpeedRetention, 90*24*time.Hour),
		ChangeLog: parse(oc.ChangeLogRetention, 180*24*time.Hour),
		Aggregate: parse(oc.AggregateRetention, 180*24*time.Hour),
	}
	counts, err := s.store.CleanupRetention(ctx, time.Now(), rc)
	if err != nil {
		logger.Warnf("[RETENTION] cleanup failed: %v", err)
		return
	}
	logger.Infof("[RETENTION] cleanup done: %s", fmt.Sprint(counts))
}

// recordNodeEvents 对比新旧结果写节点事件（离线/恢复/出口IP变化/送中变化）。
func (s *Scheduler) recordNodeEvents(ctx context.Context, old, newRes *model.NodeProbeResult) {
	if s.store == nil || old == nil || newRes == nil || old.TestedAt.IsZero() {
		return
	}
	nodeID := model.StableNodeID(newRes)
	now := newRes.TestedAt
	if now.IsZero() {
		now = time.Now()
	}
	fault := ""
	if newRes.Diagnostic != nil {
		fault = string(newRes.Diagnostic.FaultType)
	}
	if old.Online && !newRes.Online {
		_ = s.store.SaveNodeEvent(ctx, &model.NodeEvent{
			NodeID: nodeID, Name: newRes.Name, EventType: "offline_start", StartedAt: now,
			FaultType: fault, Detail: map[string]any{"status_text": newRes.StatusText, "error_msg": newRes.ErrorMsg},
		})
	}
	if !old.Online && newRes.Online {
		// 恢复时先回填未闭合 offline_start 的 ended_at（事件配对，验收 M3），
		// 再保留 offline_end 行供最近恢复时间等既有消费方使用。
		_, _ = s.store.CloseOfflineEvent(ctx, nodeID, now)
		_ = s.store.SaveNodeEvent(ctx, &model.NodeEvent{
			NodeID: nodeID, Name: newRes.Name, EventType: "offline_end", StartedAt: now, EndedAt: &now,
			Detail: map[string]any{"latency_ms": newRes.LatencyMs},
		})
	}
	if old.ExitIP != "" && newRes.ExitIP != "" && old.ExitIP != newRes.ExitIP {
		_ = s.store.SaveNodeEvent(ctx, &model.NodeEvent{
			NodeID: nodeID, Name: newRes.Name, EventType: "exit_ip_change", StartedAt: now,
			Detail: map[string]any{
				"from_ip": old.ExitIP, "to_ip": newRes.ExitIP,
				"from_country": old.ExitCountry, "to_country": newRes.ExitCountry,
				"from_city": old.ExitCity, "to_city": newRes.ExitCity,
				"from_isp": old.ExitISP, "to_isp": newRes.ExitISP,
				"china_exit_before": old.ChinaExit, "china_exit_after": newRes.ChinaExit,
			},
		})
	}
	if !newRes.ChinaExitUncertain && old.ChinaExit != newRes.ChinaExit {
		_ = s.store.SaveNodeEvent(ctx, &model.NodeEvent{
			NodeID: nodeID, Name: newRes.Name, EventType: "china_exit_change", StartedAt: now,
			Detail: map[string]any{"from": old.ChinaExit, "to": newRes.ChinaExit, "exit_ip": newRes.ExitIP},
		})
	}
}

// ChainResultFreshness 链实测结果新鲜度上限（同时用于五组发布与 Atom 状态对齐，禁超期/缺失回退合成在线）。
const ChainResultFreshness = 10 * time.Minute

// FiveGroupPolicy 五组编排的发布资格策略（链实测 + 离线率剔除）。
type FiveGroupPolicy struct {
	ChainResults    map[string]*model.NodeProbeResult // nil 表示不校验链实测（兼容旧调用）
	RemovedIDs      map[string]bool
	RemovedURLs     map[string]bool
	RemovedNames    map[string]bool
	RemovedChainIDs map[string]bool // 按链 URL/名称/chain_id 任一匹配
	Now             time.Time
	ChainFreshness  time.Duration // 链实测结果新鲜度上限，0 表示不校验
}

func (pol FiveGroupPolicy) nodeRemoved(r *model.NodeProbeResult) bool {
	if r == nil {
		return false
	}
	if pol.RemovedIDs != nil && pol.RemovedIDs[model.StableNodeID(r)] {
		return true
	}
	if pol.RemovedURLs != nil && pol.RemovedURLs[r.OriginalURL] {
		return true
	}
	if ep := model.NodeEndpointKey(r.OriginalURL); ep != "" && pol.RemovedURLs != nil && pol.RemovedURLs[ep] {
		return true
	}
	if pol.RemovedNames != nil && pol.RemovedNames[r.Name] {
		return true
	}
	if pol.RemovedNames != nil && pol.RemovedNames[model.StableNodeID(r)] {
		return true
	}
	return false
}

func (pol FiveGroupPolicy) chainRemoved(chainURL, chainName string) bool {
	if pol.RemovedChainIDs == nil {
		return false
	}
	return pol.RemovedChainIDs[chainURL] || pol.RemovedChainIDs[chainName]
}

// ClassifyIntoFiveGroupsWithPolicy 带发布资格策略的五组编排。
// 修复点：离线家宽不进可用组；链发布查实测结果与新鲜度；离线率剔除节点/链不发布。
func ClassifyIntoFiveGroupsWithPolicy(transits []*model.NodeProbeResult, resis []*model.NodeProbeResult, chains []string, pol FiveGroupPolicy) model.FiveGroupPayload {
	var payload model.FiveGroupPayload

	activeTransitLinks := filterActiveTransitNodes(transits)
	leakURLs := make(map[string]bool)
	for _, t := range transits {
		if t != nil && t.Online && t.ChinaExit {
			leakURLs[t.OriginalURL] = true
			payload.ChinaLeakNodes = append(payload.ChinaLeakNodes, t.OriginalURL)
		}
	}
	for _, r := range resis {
		if r != nil && r.Online && r.ChinaExit {
			leakURLs[r.OriginalURL] = true
			payload.ChinaLeakNodes = append(payload.ChinaLeakNodes, r.OriginalURL)
		}
	}

	transitByURL := map[string]*model.NodeProbeResult{}
	for _, t := range transits {
		if t != nil {
			transitByURL[t.OriginalURL] = t
		}
	}
	for _, l := range activeTransitLinks {
		if leakURLs[l] {
			continue
		}
		if t := transitByURL[l]; t != nil && pol.nodeRemoved(t) {
			continue
		}
		payload.TransitNodes = append(payload.TransitNodes, l)
	}

	uniqueResis := deduplicateNodeResults(resis)
	for _, r := range uniqueResis {
		if r == nil || leakURLs[r.OriginalURL] {
			continue
		}
		// 离线家宽不进可用组（与线路机同口径；链式中继另行判定）
		if !r.Online {
			continue
		}
		if pol.nodeRemoved(r) {
			continue
		}
		country := model.ResolveCountry(r.ExitCountry, r.Name)
		switch country {
		case "US":
			payload.USResiNodes = append(payload.USResiNodes, r.OriginalURL)
		case "JP":
			payload.JPResiNodes = append(payload.JPResiNodes, r.OriginalURL)
		default:
			payload.OtherNodes = append(payload.OtherNodes, r.OriginalURL)
		}
	}

	for _, ch := range chains {
		chainName := ch
		if hashIdx := strings.Index(ch, "#"); hashIdx != -1 {
			chainName = ch[hashIdx+1:]
		}
		if uName, err := decodeChainLabel(chainName); err == nil {
			chainName = uName
		}
		transitPart, targetPart, _ := ParseChainParts(chainName)

		var transitRes, landingRes *model.NodeProbeResult
		chainLeaked := false
		if transitPart != "" {
			for _, t := range transits {
				if t == nil || strings.TrimSpace(t.Name) == "" {
					continue
				}
				if MatchTransitCandidate(t.Name, transitPart) {
					transitRes = t
					if t.ChinaExit {
						chainLeaked = true
					}
					break
				}
			}
		}
		if targetPart != "" {
			for _, r := range resis {
				if r == nil || strings.TrimSpace(r.Name) == "" {
					continue
				}
				if MatchResidentialCandidate(r.Name, targetPart) {
					landingRes = r
					if r.ChinaExit {
						chainLeaked = true
					}
					break
				}
			}
		}
		if chainLeaked {
			payload.ChinaLeakNodes = append(payload.ChinaLeakNodes, ch)
			continue
		}
		// 落地家宽隧道离线/机器宕机/中转宕机或前置中转已离线时链不可用，不发布（原子池仍可见，发布在此拦截；
		// 直连受阻 DirectBlocked 的家宽链式中继保留发布）
		if transitPart != "" && transitRes != nil && !transitRes.Online {
			continue
		}
		if landingRes != nil && !landingRes.Online && landingRes.Diagnostic != nil &&
			(landingRes.Diagnostic.FaultType == model.FaultResidentialTunnelOffline ||
				landingRes.Diagnostic.FaultType == model.FaultMachineDown ||
				landingRes.Diagnostic.FaultType == model.FaultTransitRelayDown) {
			continue
		}
		// 三条件：整链未剔除、两端未剔除（送中已在上方隔离）
		transitRemoved := transitRes != nil && pol.nodeRemoved(transitRes)
		landingRemoved := landingRes != nil && pol.nodeRemoved(landingRes)
		chainRemoved := pol.chainRemoved(ch, chainName)
		if !ChainPublishable(chainRemoved, transitRemoved, landingRemoved, false, false) {
			continue
		}
		// 链实测校验：有实测结果时以实测为准；结果过期或缺失（策略模式下）不发布
		if pol.ChainResults != nil {
			probed := pol.ChainResults[ch]
			if probed == nil {
				probed = pol.ChainResults[chainName]
			}
			if probed == nil {
				continue
			}
			if pol.ChainFreshness > 0 && !pol.Now.IsZero() && (probed.TestedAt.IsZero() || pol.Now.Sub(probed.TestedAt) > pol.ChainFreshness) {
				continue
			}
			if !probed.Online {
				continue
			}
		}

		country := model.ResolveCountry("", chainName)
		switch country {
		case "US":
			payload.USResiNodes = append(payload.USResiNodes, ch)
		case "JP":
			payload.JPResiNodes = append(payload.JPResiNodes, ch)
		default:
			payload.OtherNodes = append(payload.OtherNodes, ch)
		}
	}
	return payload
}

func decodeChainLabel(s string) (string, error) {
	return url.QueryUnescape(s)
}
