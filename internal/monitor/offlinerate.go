package monitor

import (
	"math"
	"sort"
	"time"

	"vpn-probe/internal/config"
	"vpn-probe/internal/model"
)

// rateParams 离线率规则解析后的参数。
type rateParams struct {
	Window                   time.Duration
	SlotWidth                time.Duration
	MinSlots                 int
	MinCoverage              float64
	RemoveThreshold          float64
	WatchThreshold           float64
	RestoreThreshold         float64
	RestoreConsecutiveOnline int
	RestoreObserveRounds     int
	MinRemovedSlots          int
	EngineFreezeRatio        float64
	Enabled                  bool
}

func resolveRateParams(cfg *config.Config) rateParams {
	d := config.DefaultOfflineRateConfig()
	p := rateParams{
		Window:                   30 * time.Minute,
		SlotWidth:                2 * time.Minute,
		MinSlots:                 d.MinSlots,
		MinCoverage:              d.MinCoverage,
		RemoveThreshold:          d.RemoveThreshold,
		WatchThreshold:           d.WatchThreshold,
		RestoreThreshold:         d.RestoreThreshold,
		RestoreConsecutiveOnline: d.RestoreConsecutiveOnline,
		RestoreObserveRounds:     d.RestoreObserveRounds,
		MinRemovedSlots:          d.MinRemovedSlots,
		EngineFreezeRatio:        d.EngineFreezeRatio,
		Enabled:                  true,
	}
	if cfg == nil {
		return p
	}
	oc := cfg.Monitor.OfflineRate
	p.Enabled = oc.Enabled
	if w, err := time.ParseDuration(oc.Window); err == nil && w > 0 {
		p.Window = w
	}
	if h, err := time.ParseDuration(cfg.Monitor.HealthCheckInterval); err == nil && h > 0 {
		p.SlotWidth = h
	}
	if oc.MinSlots > 0 {
		p.MinSlots = oc.MinSlots
	}
	if oc.MinCoverage > 0 {
		p.MinCoverage = oc.MinCoverage
	}
	if oc.RemoveThreshold > 0 {
		p.RemoveThreshold = oc.RemoveThreshold
	}
	if oc.WatchThreshold > 0 {
		p.WatchThreshold = oc.WatchThreshold
	}
	if oc.RestoreThreshold > 0 {
		p.RestoreThreshold = oc.RestoreThreshold
	}
	if oc.RestoreConsecutiveOnline > 0 {
		p.RestoreConsecutiveOnline = oc.RestoreConsecutiveOnline
	}
	if oc.RestoreObserveRounds > 0 {
		p.RestoreObserveRounds = oc.RestoreObserveRounds
	}
	if oc.MinRemovedSlots > 0 {
		p.MinRemovedSlots = oc.MinRemovedSlots
	}
	if oc.EngineFreezeRatio > 0 {
		p.EngineFreezeRatio = oc.EngineFreezeRatio
	}
	slotsTotal := int(p.Window / p.SlotWidth)
	if slotsTotal < 1 {
		slotsTotal = 1
	}
	if p.MinSlots > slotsTotal {
		scaled := int(math.Ceil(float64(slotsTotal) * p.MinCoverage))
		if scaled < 1 {
			scaled = 1
		}
		if scaled > slotsTotal {
			scaled = slotsTotal
		}
		p.MinSlots = scaled
	}
	return p
}

func (p rateParams) toModelParams() model.OfflineRateRuleParams {
	return model.OfflineRateRuleParams{
		WindowMin:                int(p.Window / time.Minute),
		SlotMin:                  int(p.SlotWidth / time.Minute),
		RemoveThreshold:          p.RemoveThreshold,
		RestoreThreshold:         p.RestoreThreshold,
		WatchThreshold:           p.WatchThreshold,
		MinSlots:                 p.MinSlots,
		MinCoverage:              p.MinCoverage,
		RestoreConsecutiveOnline: p.RestoreConsecutiveOnline,
		RestoreObserveRounds:     p.RestoreObserveRounds,
		MinRemovedSlots:          p.MinRemovedSlots,
		EngineFreezeRatio:        p.EngineFreezeRatio,
	}
}

// EligibleForRateRule 离线率规则资格：仅自建节点（含线路机），外部导入永不适用。
func EligibleForRateRule(isSelf bool) bool { return isSelf }

func isEngineErrorSample(r *model.NodeProbeResult) bool {
	if r == nil {
		return false
	}
	if r.OfflineReason == "probe_engine_error" {
		return true
	}
	return r.Diagnostic != nil && r.Diagnostic.FaultType == model.FaultProbeEngineError
}

// ComputeOfflineRate 时间槽口径计算单节点离线率快照。
// samples 须为同一节点的样本（任意顺序）；采用抗边界抖动分槽（邻槽空且间距 >= SlotWidth/2 时自动归位），
// 同槽突发复测取最后裁决；引擎错误槽不计入分子分母。
func ComputeOfflineRate(samples []*model.NodeProbeResult, now time.Time, p rateParams) model.OfflineRateSnapshot {
	if p.SlotWidth <= 0 {
		p.SlotWidth = 2 * time.Minute
	}
	windowStart := now.Add(-p.Window)
	minAllowed := windowStart.Truncate(time.Second)
	maxAllowed := now.Add(time.Second)
	slotsTotal := int(p.Window / p.SlotWidth)
	if slotsTotal <= 0 {
		slotsTotal = 1
	}
	snap := model.OfflineRateSnapshot{
		WindowStart: windowStart,
		WindowEnd:   now,
		SlotsTotal:  slotsTotal,
		State:       model.RuleStateInsufficientData,
	}
	type slotVerdict struct {
		online    bool
		engineErr bool
		latency   int
		testedAt  time.Time
	}

	inWindow := make([]*model.NodeProbeResult, 0, len(samples))
	var last *model.NodeProbeResult
	for _, r := range samples {
		if r == nil || r.TestedAt.Before(minAllowed) || r.TestedAt.After(maxAllowed) {
			continue
		}
		inWindow = append(inWindow, r)
		if last == nil || r.TestedAt.After(last.TestedAt) {
			last = r
		}
	}
	sort.Slice(inWindow, func(i, j int) bool {
		return inWindow[i].TestedAt.Before(inWindow[j].TestedAt)
	})

	slots := make(map[int]slotVerdict)
	for _, r := range inWindow {
		idx := 0
		if r.TestedAt.After(windowStart) {
			idx = int(r.TestedAt.Sub(windowStart) / p.SlotWidth)
		}
		if idx < 0 {
			idx = 0
		} else if idx >= slotsTotal {
			idx = slotsTotal - 1
		}
		verdict := slotVerdict{online: r.Online, engineErr: isEngineErrorSample(r), latency: r.LatencyMs, testedAt: r.TestedAt}
		cur, ok := slots[idx]
		if !ok {
			slots[idx] = verdict
			continue
		}
		// 两个巡检周期若因执行耗时轻微抖动越过固定槽边，自动归位到紧邻空槽，避免样本吞并掉入 insufficient_data
		if r.TestedAt.Sub(cur.testedAt) >= p.SlotWidth/2 {
			if idx > 0 {
				if _, leftBusy := slots[idx-1]; !leftBusy {
					prevSlotStart := windowStart.Add(time.Duration(idx-1) * p.SlotWidth)
					if cur.testedAt.Sub(prevSlotStart) < p.SlotWidth+p.SlotWidth/2 {
						slots[idx-1] = cur
						slots[idx] = verdict
						continue
					}
				}
			}
			if idx+1 < slotsTotal {
				if _, rightBusy := slots[idx+1]; !rightBusy {
					curSlotStart := windowStart.Add(time.Duration(idx) * p.SlotWidth)
					if r.TestedAt.Sub(curSlotStart) >= p.SlotWidth/2 {
						slots[idx+1] = verdict
						continue
					}
				}
			}
		}
		if !r.TestedAt.Before(cur.testedAt) {
			slots[idx] = verdict
		}
	}
	// 按槽序统计有效槽与末尾连续在线
	validIdx := make([]int, 0, len(slots))
	for idx, v := range slots {
		if v.engineErr {
			snap.SlotsEngineErr++
			continue
		}
		validIdx = append(validIdx, idx)
		if !v.online {
			snap.SlotsOffline++
		}
	}
	snap.SlotsValid = len(validIdx)
	// 末尾连续在线：从最大槽往回数
	consecutive := 0
	for i := slotsTotal - 1; i >= 0; i-- {
		v, ok := slots[i]
		if !ok || v.engineErr {
			continue
		}
		if v.online {
			consecutive++
		} else {
			break
		}
	}
	snap.ConsecutiveOnline = consecutive
	if last != nil {
		snap.NodeID = model.StableNodeID(last)
		snap.Name = last.Name
		snap.IsSelf = last.IsSelf
		snap.NodeType = last.NodeType
		snap.LastOnline = last.Online
		snap.LastLatencyMs = last.LatencyMs
		snap.LastTestedAt = last.TestedAt
	}
	coverage := 0.0
	if slotsTotal > 0 {
		coverage = float64(snap.SlotsValid) / float64(slotsTotal)
	}
	snap.Sufficient = snap.SlotsValid >= p.MinSlots && coverage >= p.MinCoverage
	if snap.Sufficient && snap.SlotsValid > 0 {
		snap.OfflineRate = float64(snap.SlotsOffline) / float64(snap.SlotsValid)
	}
	return snap
}

// rateMachine 离线率发布资格状态机（纯逻辑，可单测）。
type rateMachine struct {
	State             model.GroupRuleState
	Published         bool // 当前发布资格（INSUFFICIENT_DATA 时保持）
	SlotsInState      int
	ObserveRoundsDone int
	RemovedAt         *time.Time
}

func newRateMachine(state model.GroupRuleState, published bool, slotsInState, observeDone int, removedAt *time.Time) *rateMachine {
	if state == "" {
		state = model.RuleStateNormal
		published = true
	}
	return &rateMachine{State: state, Published: published, SlotsInState: slotsInState, ObserveRoundsDone: observeDone, RemovedAt: removedAt}
}

// Evaluate 按一轮快照推进状态机，返回是否发生状态变更及触发原因。
func (m *rateMachine) Evaluate(snap model.OfflineRateSnapshot, p rateParams, now time.Time) (bool, string) {
	prev := m.State

	if !snap.Sufficient {
		if m.State != model.RuleStateInsufficientData {
			// 进入数据不足态时保留 SlotsInState 与 RemovedAt，防止抖动反复清零冷却计时
			m.State = model.RuleStateInsufficientData
			return true, model.ChangeReasonInsufficientData
		}
		return false, ""
	}

	m.SlotsInState++

	// 数据恢复充足时，先按进入不足前的发布资格归位再评估
	effective := m.State
	if effective == model.RuleStateInsufficientData {
		if m.Published {
			effective = model.RuleStateNormal
		} else {
			effective = model.RuleStateRemoved
		}
		m.State = effective
	}

	rate := snap.OfflineRate
	switch effective {
	case model.RuleStateNormal:
		if rate > p.RemoveThreshold {
			m.transition(model.RuleStateRemoved, now)
			return true, model.ChangeReasonRateRemove
		}
		if rate > p.WatchThreshold {
			m.transition(model.RuleStateWatch, now)
			return true, model.ChangeReasonRateWatch
		}
	case model.RuleStateWatch:
		if rate > p.RemoveThreshold {
			m.transition(model.RuleStateRemoved, now)
			return true, model.ChangeReasonRateRemove
		}
		if rate <= p.RestoreThreshold {
			m.transition(model.RuleStateNormal, now)
			return true, model.ChangeReasonRateRestore
		}
	case model.RuleStateRemoved:
		removedReady := m.SlotsInState >= p.MinRemovedSlots ||
			(m.RemovedAt != nil && p.SlotWidth > 0 && now.Sub(*m.RemovedAt) >= time.Duration(p.MinRemovedSlots)*p.SlotWidth)
		if removedReady && rate <= p.RestoreThreshold && snap.ConsecutiveOnline >= p.RestoreConsecutiveOnline {
			m.transition(model.RuleStateRecovering, now)
			return true, model.ChangeReasonRateRestore
		}
	case model.RuleStateRecovering:
		if !snap.LastOnline || rate > p.RestoreThreshold {
			m.transition(model.RuleStateRemoved, now)
			return true, model.ChangeReasonRateRemove
		}
		m.ObserveRoundsDone++
		if m.ObserveRoundsDone >= p.RestoreObserveRounds {
			m.transition(model.RuleStateNormal, now)
			return true, model.ChangeReasonRateRestore
		}
		return false, ""
	}
	_ = prev
	return false, ""
}

func (m *rateMachine) transition(to model.GroupRuleState, now time.Time) {
	m.State = to
	m.SlotsInState = 0
	m.ObserveRoundsDone = 0
	switch to {
	case model.RuleStateRemoved:
		m.Published = false
		t := now
		m.RemovedAt = &t
	case model.RuleStateNormal, model.RuleStateWatch:
		m.Published = true
		m.RemovedAt = nil
	case model.RuleStateRecovering:
		m.Published = false
	}
}

// ResolveHomeGroup 恢复归组时的归属组解析：送中优先。
// 返回五组键：china | transit | us | jp | other。
func ResolveHomeGroup(nodeType string, online, chinaExit bool, region string) string {
	if chinaExit {
		return "china"
	}
	if nodeType == "transit" {
		return "transit"
	}
	switch region {
	case "US":
		return "us"
	case "JP":
		return "jp"
	default:
		return "other"
	}
}

// ChainPublishable 链发布三条件：整链未剔除、两端未剔除、两端未送中。
func ChainPublishable(chainRemoved, transitRemoved, landingRemoved, transitChina, landingChina bool) bool {
	if chainRemoved || transitRemoved || landingRemoved {
		return false
	}
	if transitChina || landingChina {
		return false
	}
	return true
}
