package api

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"vpn-probe/internal/logger"
	"vpn-probe/internal/monitor"
)

// 策略组名单以前只在「手改组定义」时发布，节点集变化（新增线路机、救活节点提升、
// 送中状态翻转）不会触发重发，导致 Sub-Store 里的 vpnUserGroups 名单长期是旧的——
// 典型症状：线路机在线、探针正常，但「自建-线路机」组里没有它，客户端永远选不到。
// 这里按固定间隔比对「应发布组成员集合」的指纹，漂移即自动入队发布。

const policyAutoSyncInterval = 60 * time.Second

// policySyncState 记录上次成功发布/已入队的指纹，防止失败时每轮重复入队。
type policySyncState struct {
	Published string `json:"published"`
	Requested string `json:"requested"`
	UpdatedAt string `json:"updated_at"`
}

func (s *APIServer) policyStatePath() string {
	if p := os.Getenv("VPN_PROBE_POLICY_STATE"); p != "" {
		return p
	}
	return filepath.Join("data", "policy_sync_state.json")
}

// fingerprintMembers 把「profile/组名 → 成员名列表」压成稳定指纹。
// 成员顺序先排序，保证同一集合不同顺序得到同一指纹。
func fingerprintMembers(members map[string][]string) string {
	keys := make([]string, 0, len(members))
	for k := range members {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	var b strings.Builder
	for _, k := range keys {
		names := append([]string(nil), members[k]...)
		sort.Strings(names)
		b.WriteString(k)
		b.WriteString("=")
		b.WriteString(strings.Join(names, ","))
		b.WriteString("\n")
	}
	sum := sha256.Sum256([]byte(b.String()))
	return hex.EncodeToString(sum[:])
}

// collectPolicyMembers 复用发布时的同一套 filter 求值，得到当前应发布的分组名单。
//
// 指纹只统计 transit / residential 原子，**排除 chain**：链式原子每轮巡检随
// 「线路机拉家宽」的探测成败出现或消失（50 条链路逐轮抖动），把它算进指纹会让
// 集合每分钟都变一次，稳定窗口永远等不到，自动重发就退化成永不触发。
// 链式名单本来就在每次发布时按当时的真实探测结果重建，不需要靠指纹驱动。
func (s *APIServer) collectPolicyMembers() map[string][]string {
	members := map[string][]string{}
	orch := s.getOrchestrator()
	if orch == nil {
		return members
	}
	for _, profile := range []string{"ashan", "q", "business"} {
		groups, err := monitor.LoadCustomGroups(profile)
		if err != nil {
			continue
		}
		for _, g := range groups {
			if !g.Enabled {
				continue
			}
			names := make([]string, 0, 8)
			for _, a := range orch.EvaluateGroupAtoms(g.Filter) {
				if strings.TrimSpace(a.Name) == "" || a.Kind == "chain" {
					continue
				}
				names = append(names, a.Name)
			}
			members[profile+"/"+g.DisplayName] = names
		}
	}
	return members
}

func (s *APIServer) loadPolicyState() policySyncState {
	var st policySyncState
	b, err := os.ReadFile(s.policyStatePath())
	if err == nil {
		_ = json.Unmarshal(b, &st)
	}
	return st
}

func (s *APIServer) savePolicyState(st policySyncState) {
	st.UpdatedAt = time.Now().Format(time.RFC3339)
	b, err := json.MarshalIndent(st, "", "  ")
	if err != nil {
		return
	}
	path := s.policyStatePath()
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		return
	}
	_ = os.WriteFile(path, b, 0600)
}

func shortFP(fp string) string {
	if len(fp) > 8 {
		return fp[:8]
	}
	return fp
}

// startPolicyAutoSync 启动组成员集合漂移自动重发。
// 注意：不能「一发现不同就立刻发布」——刚启动或巡检进行中时，节点集每轮都在变
// （链式原子随家宽探完才出现），逐轮入队会造成发布风暴，还可能把「全是待巡检」的
// 空名单写进订阅。因此要求同一指纹连续稳定 minStableFor 秒、且当前没有在途作业才入队。
func (s *APIServer) startPolicyAutoSync() {
	if s.policyPublisher == nil || s.policyStop == nil {
		return
	}
	select {
	case <-s.policyStop:
		return
	default:
	}
	done := make(chan struct{})
	s.policyDone = done
	go func() {
		defer close(done)
		s.checkPolicyDrift("startup")
		tk := time.NewTicker(policyAutoSyncInterval)
		defer tk.Stop()
		for {
			select {
			case <-s.policyStop:
				return
			case <-tk.C:
				s.checkPolicyDrift("ticker")
			}
		}
	}()
}

func (s *APIServer) stopPolicyAutoSync() {
	if s == nil {
		return
	}
	s.policyStopOnce.Do(func() {
		if s.policyStop != nil {
			close(s.policyStop)
		}
	})
	if s.policyDone != nil {
		<-s.policyDone
	}
}

const minStableFor = 120 * time.Second

// checkPolicyDrift 计算当前指纹；只有「与已发布不同、且连续稳定 minStableFor、且无在途作业」才入队。
func (s *APIServer) checkPolicyDrift(reason string) {
	if s.policyPublisher == nil || s.getOrchestrator() == nil || !s.isSubStoreEnabled() {
		return
	}
	if s.policyStop != nil {
		select {
		case <-s.policyStop:
			return
		default:
		}
	}
	s.policyMu.Lock()
	defer s.policyMu.Unlock()
	if !s.isSubStoreEnabled() {
		return
	}
	if s.policyStop != nil {
		select {
		case <-s.policyStop:
			return
		default:
		}
	}

	fp := fingerprintMembers(s.collectPolicyMembers())
	st := s.loadPolicyState()
	if fp == st.Published {
		s.policyPendingFP, s.policyPendingSince = "", time.Time{}
		return
	}
	// 指纹在变：重新计时，等它稳定
	if fp != s.policyPendingFP {
		s.policyPendingFP, s.policyPendingSince = fp, time.Now()
		logger.Sync("[POLICY-AUTOSYNC] 组成员集合变化 (%s): 已发布=%s 当前=%s，等待稳定 %s 后再发布",
			reason, shortFP(st.Published), shortFP(fp), minStableFor)
		return
	}
	if time.Since(s.policyPendingSince) < minStableFor {
		return
	}
	// 有在途作业就别插队：Manager 会把新一轮合并成更高 revision，但排队无意义
	if job, ok := s.policyPublisher.Latest(); ok {
		switch job.Status {
		case "queued", "running", "verifying":
			return
		}
	}
	job, err := s.policyPublisher.Enqueue()
	if err != nil {
		logger.Warnf("[POLICY-AUTOSYNC] 组成员集合漂移 (%s) 但入队失败: %v", reason, err)
		return
	}
	st.Requested = fp
	s.savePolicyState(st)
	s.policyPendingFP, s.policyPendingSince = "", time.Time{}
	logger.Sync("[POLICY-AUTOSYNC] 组成员集合已稳定漂移 (%s): %s -> %s，已入队发布 job=%s rev=%d",
		reason, shortFP(st.Published), shortFP(fp), job.ID, job.Revision)
}

// markPolicyPublished 发布成功后记录指纹（由 applyPolicyGroups 调用）。
func (s *APIServer) markPolicyPublished() {
	s.policyMu.Lock()
	defer s.policyMu.Unlock()
	fp := fingerprintMembers(s.collectPolicyMembers())
	if fp == "" {
		return
	}
	st := s.loadPolicyState()
	if st.Requested == fp {
		st.Requested = ""
	}
	st.Published = fp
	s.savePolicyState(st)
	logger.Sync("[POLICY-AUTOSYNC] 发布成功，组成员指纹更新为 %s", shortFP(fp))
}
