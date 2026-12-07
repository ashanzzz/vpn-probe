package vpsmgr

import (
	"context"
	"fmt"
	"net/url"
	"strconv"
	"strings"
	"time"

	"vpn-probe/internal/logger"
	"vpn-probe/internal/model"
)

const residentialHealCooldown = 15 * time.Minute

// ResidentialHealStatus records the latest async residential gateway NAT port heal attempt.
type ResidentialHealStatus struct {
	Inflight          bool      `json:"inflight"`
	InstanceID        string    `json:"instance_id,omitempty"`
	LastEvaluatedAt   time.Time `json:"last_evaluated_at,omitempty"`
	LastHealedAt      time.Time `json:"last_healed_at,omitempty"`
	CooldownUntil     time.Time `json:"cooldown_until,omitempty"`
	LastAction        string    `json:"last_action,omitempty"`
	LastError         string    `json:"last_error,omitempty"`
	LastHostIP        string    `json:"last_host_ip,omitempty"`
	LastPrivatePort   int       `json:"last_private_port,omitempty"`
	LastOldPublicPort int       `json:"last_old_public_port,omitempty"`
	LastNewPublicPort int       `json:"last_new_public_port,omitempty"`
}

// ResidentialGatewayHealInput captures a single check-cycle snapshot for residential gateway triage.
type ResidentialGatewayHealInput struct {
	InstanceID          string
	Results             []*model.NodeProbeResult
	HealthyTransitCount int
}

// GetResidentialHealStatus returns a snapshot of the latest residential gateway heal state.
func (m *Manager) GetResidentialHealStatus() ResidentialHealStatus {
	if m == nil {
		return ResidentialHealStatus{}
	}
	m.resiHealMu.Lock()
	defer m.resiHealMu.Unlock()
	return m.resiHealStatus
}

// GetLazyCatGatewayHealth queries read-only sing-box health and NAT port mappings via vps-hub (:3338).
func (m *Manager) GetLazyCatGatewayHealth(ctx context.Context, instanceID string) (*HubSingBoxHealth, *HubPortsResponse, error) {
	if m == nil || m.detector == nil {
		return nil, nil, fmt.Errorf("vps detector not initialized")
	}
	instID := m.resolveResidentialInstanceID(instanceID, "")
	if instID == "" {
		instID = "11433"
	}
	ports, portsErr := m.detector.ListLazyCatPortsViaHub(ctx, instID)
	health, healthErr := m.detector.GetLazyCatSingBoxHealthViaHub(ctx, instID)
	if portsErr != nil && healthErr != nil {
		return nil, nil, fmt.Errorf("ports: %v; health: %v", portsErr, healthErr)
	}
	if healthErr != nil {
		return nil, ports, healthErr
	}
	return health, ports, portsErr
}

// EvaluateResidentialGatewayHeal decides whether a shared LazyCat multi-egress residential gateway
// has its NAT public port blocked in mainland China and heals it asynchronously outside checkMu.
// Returns true only when NAT port republish + new-port probe verification succeeded.
func (m *Manager) EvaluateResidentialGatewayHeal(
	ctx context.Context,
	input ResidentialGatewayHealInput,
	probeOne func(ctx context.Context, link string) *model.NodeProbeResult,
	onHealed func(ctx context.Context),
) bool {
	if m == nil || m.detector == nil || input.HealthyTransitCount < 1 || len(input.Results) == 0 {
		return false
	}

	hostIP, oldPublicPort, sampleURL, ok := detectBlockedResidentialGateway(input.Results)
	if !ok {
		return false
	}

	instID := m.resolveResidentialInstanceID(input.InstanceID, hostIP)
	if instID == "" {
		return false
	}

	now := time.Now()
	m.resiHealMu.Lock()
	if m.resiHealStatus.Inflight {
		m.resiHealMu.Unlock()
		return false
	}
	if m.resiHealLastAt != nil {
		if lastAt, exists := m.resiHealLastAt[instID]; exists && now.Sub(lastAt) < residentialHealCooldown {
			m.resiHealStatus.LastEvaluatedAt = now
			m.resiHealStatus.CooldownUntil = lastAt.Add(residentialHealCooldown)
			m.resiHealStatus.LastAction = "cooldown_skipped"
			m.resiHealMu.Unlock()
			return false
		}
	} else {
		m.resiHealLastAt = make(map[string]time.Time)
	}
	m.resiHealStatus.Inflight = true
	m.resiHealStatus.InstanceID = instID
	m.resiHealStatus.LastEvaluatedAt = now
	m.resiHealStatus.LastHostIP = hostIP
	m.resiHealStatus.LastOldPublicPort = oldPublicPort
	m.resiHealStatus.LastError = ""
	m.resiHealMu.Unlock()

	defer func() {
		m.resiHealMu.Lock()
		m.resiHealStatus.Inflight = false
		m.resiHealMu.Unlock()
	}()

	// 1. 查询宿主机 NAT 映射反查真实的私网端口与 remark
	portsResp, err := m.detector.ListLazyCatPortsViaHub(ctx, instID)
	if err != nil || portsResp == nil {
		m.recordResiHealOutcome(instID, "list_ports_failed", fmt.Sprintf("list ports failed: %v", err), 0, oldPublicPort, 0, false)
		return false
	}
	privatePort := 0
	remark := "lazycat-multi-egress"
	for _, p := range portsResp.Ports {
		if p.PublicPort == oldPublicPort && p.PrivatePort > 0 {
			privatePort = p.PrivatePort
			if strings.TrimSpace(p.Remark) != "" {
				remark = p.Remark
			}
			break
		}
	}
	if privatePort <= 0 {
		m.recordResiHealOutcome(instID, "mapping_not_found", fmt.Sprintf("no NAT mapping found for public_port=%d", oldPublicPort), 0, oldPublicPort, 0, false)
		return false
	}

	// 2. 入站服务与本地监听预检：确认容器内 sing-box 确实存活并在 privatePort 监听，避免假阳性换端口
	listenCount, svcStatus, checkErr := m.checkResidentialGatewayListener(ctx, instID, privatePort)
	if checkErr != nil {
		m.recordResiHealOutcome(instID, "listener_precheck_failed", checkErr.Error(), privatePort, oldPublicPort, 0, false)
		return false
	}
	if listenCount == 0 {
		logger.Warnf("[RESI-HEAL] instance=%s private_port=%d not listening (svc=%q); attempting service restart instead of NAT republish", instID, privatePort, svcStatus)
		restartCmd := `SVC=$(rc-service -l 2>/dev/null | grep -E 'lazycat-multi-egress|sing-box' | head -n1); SVC=${SVC:-lazycat-multi-egress}; rc-service "$SVC" restart >/dev/null 2>&1; sleep 2; ss -tlnH 2>/dev/null | grep -E "[:.]` + strconv.Itoa(privatePort) + `([[:space:]]|$)" | wc -l`
		out, rerr := m.detector.ExecInstanceViaHub(ctx, instID, restartCmd, 25*time.Second)
		restartedListen := parseTrailingInt(out)
		if rerr != nil || restartedListen == 0 {
			m.recordResiHealOutcome(instID, "service_restart_failed", fmt.Sprintf("restart err=%v listen=%d", rerr, restartedListen), privatePort, oldPublicPort, 0, false)
			return false
		}
		m.recordResiHealOutcome(instID, "service_restarted", "", privatePort, oldPublicPort, 0, true)
		if onHealed != nil {
			onHealed(ctx)
		}
		return false
	}

	// 3. 确认容器内监听正常且全国直连阻断+海外放通：仅在 cooldown 允许范围内重发布 NAT 公网端口
	logger.Warnf("[RESI-HEAL] Shared gateway blocked (%s:%d -> private=%d), republishing NAT port on instance=%s...", hostIP, oldPublicPort, privatePort, instID)
	newPublicPort, newMappingID, repErr := m.detector.RepublishNATPortViaHub(ctx, instID, privatePort, oldPublicPort, remark)
	if repErr != nil {
		m.recordResiHealOutcome(instID, "republish_failed", repErr.Error(), privatePort, oldPublicPort, 0, true)
		return false
	}
	if newPublicPort <= 0 || newPublicPort == oldPublicPort {
		m.recordResiHealOutcome(instID, "republish_unchanged", fmt.Sprintf("invalid new_public_port=%d (old=%d)", newPublicPort, oldPublicPort), privatePort, oldPublicPort, newPublicPort, true)
		return false
	}

	// 4. 探活验证：至少 1 条通过新公网端口出站的节点 ProbeOne 在线后，再触发外部全量刷新与 Sub-Store 推送
	if probeOne != nil && sampleURL != "" {
		newURL := replaceURLPort(sampleURL, newPublicPort)
		probeRes := probeOne(ctx, newURL)
		if probeRes == nil || !probeRes.Online {
			errMsg := fmt.Sprintf("new public port %d (mapping=%d) failed live ProbeOne verification", newPublicPort, newMappingID)
			if probeRes != nil && probeRes.StatusText != "" {
				errMsg += ": " + probeRes.StatusText
			}
			logger.Warnf("[RESI-HEAL] %s", errMsg)
			m.recordResiHealOutcome(instID, "new_port_probe_failed", errMsg, privatePort, oldPublicPort, newPublicPort, true)
			return false
		}
	}

	logger.Infof("[RESI-HEAL] Successfully healed residential gateway %s NAT port %d -> %d (private=%d, mapping=%d)", instID, oldPublicPort, newPublicPort, privatePort, newMappingID)
	m.recordResiHealOutcome(instID, "nat_port_republished", "", privatePort, oldPublicPort, newPublicPort, true)
	if onHealed != nil {
		onHealed(ctx)
	}
	return true
}

func (m *Manager) recordResiHealOutcome(instanceID, action, errMsg string, privPort, oldPub, newPub int, setCooldown bool) {
	now := time.Now()
	m.resiHealMu.Lock()
	defer m.resiHealMu.Unlock()
	if m.resiHealLastAt == nil {
		m.resiHealLastAt = make(map[string]time.Time)
	}
	if setCooldown {
		m.resiHealLastAt[instanceID] = now
		m.resiHealStatus.LastHealedAt = now
		m.resiHealStatus.CooldownUntil = now.Add(residentialHealCooldown)
	}
	m.resiHealStatus.InstanceID = instanceID
	m.resiHealStatus.LastAction = action
	m.resiHealStatus.LastError = errMsg
	m.resiHealStatus.LastPrivatePort = privPort
	m.resiHealStatus.LastOldPublicPort = oldPub
	m.resiHealStatus.LastNewPublicPort = newPub
}

func (m *Manager) resolveResidentialInstanceID(explicitID, hostIP string) string {
	if trimmed := strings.TrimSpace(explicitID); trimmed != "" {
		return trimmed
	}
	m.instancesMu.RLock()
	defer m.instancesMu.RUnlock()
	firstLZ := ""
	for _, inst := range m.instances {
		if inst == nil || inst.ProviderID != "lazycat" {
			continue
		}
		if firstLZ == "" {
			firstLZ = inst.ID
		}
		if hostIP != "" && inst.IP == hostIP {
			return inst.ID
		}
	}
	if firstLZ != "" {
		return firstLZ
	}
	return ""
}

func (m *Manager) checkResidentialGatewayListener(ctx context.Context, instanceID string, privatePort int) (int, string, error) {
	script := fmt.Sprintf(
		`SVC=$(rc-service -l 2>/dev/null | grep -E 'lazycat-multi-egress|sing-box' | head -n1); SVC=${SVC:-lazycat-multi-egress}; SVC_ST=$(rc-service "$SVC" status 2>/dev/null | tr '\n' ' '); LISTEN=$(ss -tlnH 2>/dev/null | grep -E "[:.]%d([[:space:]]|$)" | wc -l); echo "SVC:${SVC}:${SVC_ST}"; echo "LISTEN:${LISTEN}"`,
		privatePort,
	)
	out, err := m.detector.ExecInstanceViaHub(ctx, instanceID, script, 15*time.Second)
	if err != nil {
		return 0, "", fmt.Errorf("exec listener precheck failed: %w", err)
	}
	listenCount := -1
	svcStatus := ""
	for _, line := range strings.Split(out, "\n") {
		line = strings.TrimSpace(line)
		if strings.HasPrefix(line, "SVC:") {
			svcStatus = strings.TrimPrefix(line, "SVC:")
		} else if strings.HasPrefix(line, "LISTEN:") {
			if n, convErr := strconv.Atoi(strings.TrimSpace(strings.TrimPrefix(line, "LISTEN:"))); convErr == nil {
				listenCount = n
			}
		}
	}
	if listenCount < 0 {
		return 0, svcStatus, fmt.Errorf("unexpected listener precheck output: %q", truncateStr(out, 160))
	}
	return listenCount, svcStatus, nil
}

func parseTrailingInt(out string) int {
	lines := strings.Split(strings.TrimSpace(out), "\n")
	for i := len(lines) - 1; i >= 0; i-- {
		t := strings.TrimSpace(lines[i])
		if t == "" {
			continue
		}
		if n, err := strconv.Atoi(t); err == nil {
			return n
		}
	}
	return 0
}

type gatewayGroupStats struct {
	hostIP       string
	port         int
	total        int
	onlineCount  int
	blockedCount int
	sampleURL    string
}

// detectBlockedResidentialGateway finds a shared (host_ip, public_port) gateway whose residential
// exits overwhelmingly exhibit FaultResidentialDirectBlocked (DomesticPing && !DomesticReachable && AbroadReachable)
// while zero exits on that port remain directly online.
func detectBlockedResidentialGateway(results []*model.NodeProbeResult) (hostIP string, publicPort int, sampleURL string, ok bool) {
	groups := make(map[string]*gatewayGroupStats)
	for _, res := range results {
		if res == nil || strings.TrimSpace(res.OriginalURL) == "" {
			continue
		}
		isResi := res.NodeType == "residential" || model.IsResidentialNode(res.Name, res.OriginalURL, res.Protocol)
		if !isResi {
			continue
		}
		u, err := url.Parse(res.OriginalURL)
		if err != nil || u.Hostname() == "" {
			continue
		}
		port, _ := strconv.Atoi(u.Port())
		if port <= 0 {
			continue
		}
		key := fmt.Sprintf("%s:%d", u.Hostname(), port)
		st, exists := groups[key]
		if !exists {
			st = &gatewayGroupStats{
				hostIP:    u.Hostname(),
				port:      port,
				sampleURL: res.OriginalURL,
			}
			groups[key] = st
		}
		st.total++
		if res.Online {
			st.onlineCount++
			continue
		}
		d := res.Diagnostic
		if d != nil &&
			d.FaultType == model.FaultResidentialDirectBlocked &&
			d.DomesticPing &&
			!d.DomesticReachable &&
			d.AbroadReachable {
			st.blockedCount++
			if st.sampleURL == "" {
				st.sampleURL = res.OriginalURL
			}
		}
	}

	var best *gatewayGroupStats
	for _, st := range groups {
		if st.total < 2 || st.onlineCount > 0 {
			continue
		}
		threshold := (st.total*8 + 9) / 10 // ceil(80% of total)
		if st.total >= 12 && threshold < 10 {
			threshold = 10
		}
		if st.blockedCount < threshold {
			continue
		}
		if best == nil || st.blockedCount > best.blockedCount {
			best = st
		}
	}
	if best == nil {
		return "", 0, "", false
	}
	return best.hostIP, best.port, best.sampleURL, true
}
