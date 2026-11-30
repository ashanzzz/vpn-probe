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
func (s *APIServer) collectPolicyMembers() map[string][]string {
	members := map[string][]string{}
	if s.orchestrator == nil {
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
			for _, a := range s.orchestrator.EvaluateGroupAtoms(g.Filter) {
				if strings.TrimSpace(a.Name) == "" {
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
func (s *APIServer) startPolicyAutoSync() {
	if s.policyPublisher == nil {
		return
	}
	go func() {
		// 启动先比对一次：覆盖「发布之后节点集变化但没人再手改组」的历史欠账。
		s.checkPolicyDrift("startup")
		tk := time.NewTicker(policyAutoSyncInterval)
		defer tk.Stop()
		for range tk.C {
			s.checkPolicyDrift("ticker")
		}
	}()
}

// checkPolicyDrift 计算当前指纹，与上次成功发布/已入队的指纹比对，漂移则入队发布。
func (s *APIServer) checkPolicyDrift(reason string) {
	if s.policyPublisher == nil || s.orchestrator == nil {
		return
	}
	s.policyMu.Lock()
	defer s.policyMu.Unlock()

	fp := fingerprintMembers(s.collectPolicyMembers())
	if fp == "" {
		return
	}
	st := s.loadPolicyState()
	if fp == st.Published || fp == st.Requested {
		return
	}
	job, err := s.policyPublisher.Enqueue()
	if err != nil {
		logger.Warnf("[POLICY-AUTOSYNC] 组成员集合漂移 (%s) 但入队失败: %v", reason, err)
		return
	}
	st.Requested = fp
	s.savePolicyState(st)
	logger.Sync("[POLICY-AUTOSYNC] 组成员集合与上次发布不一致 (%s): %s -> %s，已入队发布 job=%s rev=%d",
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
