package vpsmgr

import (
	"context"
	"fmt"
	"strings"
	"time"
	"unicode"

	"vpn-probe/internal/logger"
)

const (
	// autoProvisionCooldown 同一实例两次自动部署尝试的最小间隔，
	// 避免部署失败后每轮巡检都重复装一遍（会反复消耗端口与流量）。
	autoProvisionCooldown = 30 * time.Minute
	// autoProvisionTimeout 单台实例自动上线的总预算（安装 + 冒烟）。
	autoProvisionTimeout = 10 * time.Minute
)

// EligibleForAutoProvision 判断实例是否应该走「托管即自动上线」。
// 只对懒猫云固定出口线路机生效：全球家宽网关只做出口消费，绝不部署。
func EligibleForAutoProvision(info *SoftwareInfo, inst *VPSInstance) bool {
	if info == nil || inst == nil {
		return false
	}
	if inst.ProviderID != "lazycat" || inst.Disabled {
		return false
	}
	if !IsLazyCatTransit(inst) {
		return false
	}
	// 已经装好（running/stopped）的实例不重复安装
	if info.Status != "not_installed" && info.Status != "" {
		return false
	}
	if info.IP == "" {
		return false
	}
	return true
}

// AutoTransitNodeName 为自动上线生成稳定且不重名的节点名，例如 HK-HKG3-NAT-919。
// 用宿主节点（HKG-3）而不是实例名，避免中文营销词进入节点名；
// 末尾带实例号片段，保证同一台宿主上的多台实例互不覆盖。
func AutoTransitNodeName(inst *VPSInstance) string {
	if inst == nil {
		return "VPS-TRANSIT"
	}
	cc := regionToCountryCode(inst.Region, inst.Node+" "+inst.Name)
	tag := strings.ReplaceAll(asciiTag(inst.Node), "-", "")
	if tag == "" {
		tag = strings.ReplaceAll(asciiTag(inst.Name), "-", "")
	}
	if tag == "" {
		tag = asciiTag(inst.ID)
	}
	if tag == "" {
		tag = "NODE"
	}
	short := asciiTag(inst.ID)
	if len(short) > 3 {
		short = short[len(short)-3:]
	}
	name := fmt.Sprintf("%s-%s-NAT", cc, tag)
	if short != "" && !strings.HasSuffix(name, short) {
		name = name + "-" + short
	}
	if ValidateTransitNodeName(name) != nil {
		name = fmt.Sprintf("%s-ID%s-NAT", cc, asciiTag(inst.ID))
	}
	return name
}

// asciiTag 只保留 ASCII 字母数字，其余折叠成单个短横线。
func asciiTag(raw string) string {
	var b strings.Builder
	lastDash := false
	for _, r := range raw {
		if r <= unicode.MaxASCII && (unicode.IsLetter(r) || unicode.IsDigit(r)) {
			b.WriteRune(r)
			lastDash = false
		} else if (r == '-' || r == '_' || r == ' ' || r > unicode.MaxASCII) && b.Len() > 0 && !lastDash {
			b.WriteRune('-')
			lastDash = true
		}
	}
	out := strings.Trim(b.String(), "-")
	if len(out) > 16 {
		out = strings.Trim(out[:16], "-")
	}
	return out
}

// maybeAutoProvision 扫描本轮巡检结果，对「被托管但还没装」的线路机异步触发部署。
// 规则：
//   - 只在懒猫云固定出口实例上触发；
//   - 同一实例同时只允许一个部署在跑（inflight 去重）；
//   - 失败后 30 分钟内不重试，避免把端口配额烧光；
//   - 全局开关 vps_hub.disable_auto_provision 可关闭。
func (m *Manager) maybeAutoProvision(infos []*SoftwareInfo) {
	if m == nil || m.autoProvisionDisabled || len(infos) == 0 {
		return
	}

	m.instancesMu.RLock()
	byID := make(map[string]*VPSInstance, len(m.instances))
	for _, inst := range m.instances {
		if inst != nil {
			byID[inst.ID] = inst
		}
	}
	m.instancesMu.RUnlock()

	for _, info := range infos {
		inst := byID[info.InstanceID]
		if !EligibleForAutoProvision(info, inst) {
			continue
		}
		if !m.claimAutoProvisionSlot(inst.ID) {
			continue
		}

		vpsID := inst.ID
		nodeName := AutoTransitNodeName(inst)
		logger.Infof("[AUTO-PROVISION] 实例 %s(%s) 已被托管且未安装，开始自动上线：%s", vpsID, inst.Name, nodeName)

		go func() {
			defer m.releaseAutoProvisionSlot(vpsID)
			ctx, cancel := context.WithTimeout(context.Background(), autoProvisionTimeout)
			defer cancel()

			fn := m.autoProvisionFn
			var resp *DeployVLESSResponse
			var err error
			if fn != nil {
				resp, err = fn(ctx, vpsID)
			} else {
				resp, err = m.DeployVLESS(ctx, &DeployVLESSRequest{VPSID: vpsID, NodeName: nodeName})
			}

			if err != nil {
				logger.Warnf("[AUTO-PROVISION] %s 自动上线失败: %v", vpsID, err)
				return
			}
			if resp != nil {
				logger.Infof("[AUTO-PROVISION] ✅ %s 自动上线完成: node=%s url_port=%d config=%v substore=%v",
					vpsID, resp.NodeName, resp.PublicPort, resp.ConfigSynced, resp.SubStoreSynced)
			}
		}()
	}
}

// claimAutoProvisionSlot 抢占某实例的自动部署名额：inflight 去重 + 冷却期限制。
func (m *Manager) claimAutoProvisionSlot(id string) bool {
	if id == "" {
		return false
	}
	m.autoProvisionMu.Lock()
	defer m.autoProvisionMu.Unlock()

	if m.autoProvisionInflight == nil {
		m.autoProvisionInflight = make(map[string]bool)
	}
	if m.autoProvisionLastTry == nil {
		m.autoProvisionLastTry = make(map[string]time.Time)
	}
	if m.autoProvisionInflight[id] {
		return false
	}
	if last, ok := m.autoProvisionLastTry[id]; ok && time.Since(last) < autoProvisionCooldown {
		return false
	}
	m.autoProvisionInflight[id] = true
	m.autoProvisionLastTry[id] = time.Now()
	return true
}

func (m *Manager) releaseAutoProvisionSlot(id string) {
	m.autoProvisionMu.Lock()
	defer m.autoProvisionMu.Unlock()
	delete(m.autoProvisionInflight, id)
}
