package vpsmgr

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"time"
)

// loadPersisted 把落盘实例合并进内存：同 ID 覆盖，其余追加。
// 放在 NewManager 里、hub 同步之前调用，保证用户手工添加的机器在重启后先于同步结果存在。
func (m *Manager) loadPersisted() {
	if m.store == nil {
		return
	}
	saved, err := m.store.Load()
	if err != nil || len(saved) == 0 {
		return
	}
	m.instancesMu.Lock()
	defer m.instancesMu.Unlock()
	for _, in := range saved {
		if in == nil || in.ID == "" {
			continue
		}
		if in.Source == "" {
			in.Source = "manual"
		}
		replaced := false
		for i, cur := range m.instances {
			if cur.ID == in.ID {
				m.instances[i] = in
				replaced = true
				break
			}
		}
		if !replaced {
			m.instances = append(m.instances, in)
		}
	}
}

// UpsertInstance 新增或更新一台托管实例；ID 为空时自动生成 manual-xxxx。
func (m *Manager) UpsertInstance(in *VPSInstance) (*VPSInstance, error) {
	return m.upsertInstance(in, false)
}

// upsertInstance 内部实现。allowCreate 为 true 时允许用调用方指定的 ID 直接建条目（hub 导入）。
func (m *Manager) upsertInstance(in *VPSInstance, allowCreate bool) (*VPSInstance, error) {
	if in == nil {
		return nil, fmt.Errorf("instance is nil")
	}
	in.Name = strings.TrimSpace(in.Name)
	in.IP = strings.TrimSpace(in.IP)
	if in.Name == "" || in.IP == "" {
		return nil, fmt.Errorf("name and ip are required")
	}

	m.instancesMu.Lock()
	if in.ID == "" {
		in.ID = "manual-" + randomHex(6)
		in.Source = "manual"
	} else {
		var existing *VPSInstance
		for _, cur := range m.instances {
			if cur.ID == in.ID {
				existing = cur
				break
			}
		}
		if existing == nil && !allowCreate {
			m.instancesMu.Unlock()
			return nil, fmt.Errorf("instance %q not found", in.ID)
		}
		if existing != nil {
			if in.Source == "" {
				in.Source = existing.Source
			}
			if in.SSHPassword == "" {
				in.SSHPassword = existing.SSHPassword
			}
			if in.SSHKey == "" {
				in.SSHKey = existing.SSHKey
			}
		}
		if in.Source == "" {
			in.Source = "manual"
		}
	}
	if in.SSHPort <= 0 {
		in.SSHPort = 22
	}
	if in.SSHUser == "" {
		in.SSHUser = "root"
	}
	in.ExecMode = execModeFor(in.ProviderID, in.SSHPort)
	in.IsNAT = in.ProviderID == "lazycat"
	in.Disabled = false

	clone := *in
	replaced := false
	for i, cur := range m.instances {
		if cur.ID == in.ID {
			m.instances[i] = &clone
			replaced = true
			break
		}
	}
	if !replaced {
		m.instances = append(m.instances, &clone)
	}
	snapshot := m.snapshotLocked()
	m.instancesMu.Unlock()

	if err := m.persistLocked(snapshot); err != nil {
		return nil, err
	}
	m.invalidateVPSCache()
	return &clone, nil
}

// DeleteInstance 删除手动实例；hub 实例只置 Disabled，防止下次同步又回来。
// vpn-probe 不应有删除别人云主机的权力，所以这里绝不触碰控制面。
func (m *Manager) DeleteInstance(id string) error {
	m.instancesMu.Lock()
	idx := -1
	for i, cur := range m.instances {
		if cur.ID == id {
			idx = i
			break
		}
	}
	if idx < 0 {
		m.instancesMu.Unlock()
		return fmt.Errorf("instance %q not found", id)
	}
	if m.instances[idx].Source == "hub" {
		clone := *m.instances[idx]
		clone.Disabled = true
		m.instances[idx] = &clone
	} else {
		m.instances = append(m.instances[:idx], m.instances[idx+1:]...)
	}
	snapshot := m.snapshotLocked()
	m.instancesMu.Unlock()

	if err := m.persistLocked(snapshot); err != nil {
		return err
	}
	m.invalidateVPSCache()
	return nil
}

// ListManagedInstances 返回托管实例快照（含手动 + 已导入的 hub 实例）。
func (m *Manager) ListManagedInstances() []*VPSInstance {
	return m.snapshotInstances()
}

// HubStatus 返回控制面地址与最近一次同步状态，供 UI 显示连通性。
func (m *Manager) HubStatus() (string, time.Time, string) {
	m.hubMu.RLock()
	defer m.hubMu.RUnlock()
	return m.vpsHubURL, m.hubLastSync, m.hubLastErr
}

// HubCandidates 拉取控制面实例并与本地托管状态合并（Managed 标记）。
func (m *Manager) HubCandidates(ctx context.Context) ([]HubInstance, error) {
	m.hubMu.RLock()
	cached := m.testHubCache
	m.hubMu.RUnlock()

	var raw []HubInstance
	var err error
	if cached != nil {
		raw = cached
	} else {
		raw, err = m.fetchHubInstances(ctx)
		if err != nil {
			return nil, err
		}
	}

	m.instancesMu.RLock()
	managed := make(map[string]bool, len(m.instances))
	for _, inst := range m.instances {
		managed[inst.ID] = !inst.Disabled
	}
	m.instancesMu.RUnlock()

	out := make([]HubInstance, 0, len(raw))
	for _, hi := range raw {
		if hi.ProviderID == "lazycat" && hi.Category != "固定出口" {
			continue
		}
		hi.Managed = managed[hi.ID]
		out = append(out, hi)
	}
	return out, nil
}

// ImportFromHub 把选中的控制面实例纳入托管。
// 懒猫云：直接建 hub 执行条目（无需在 vpn-probe 侧持有密码）；
// 其他厂商：列表接口已脱敏，没有密码无法托管，必须让用户手动填。
func (m *Manager) ImportFromHub(ctx context.Context, ids []string) ([]*VPSInstance, error) {
	cands, err := m.HubCandidates(ctx)
	if err != nil {
		return nil, err
	}
	want := make(map[string]bool, len(ids))
	for _, id := range ids {
		want[strings.TrimSpace(id)] = true
	}

	var created []*VPSInstance
	var skipped []string
	for _, hi := range cands {
		if !want[hi.ID] {
			continue
		}
		if hi.ProviderID != "lazycat" {
			skipped = append(skipped, fmt.Sprintf("%s(%s) 需要密码，请手动添加", hi.ID, hi.Name))
			continue
		}
		inst := &VPSInstance{
			ID:         hi.ID,
			Name:       hi.Name,
			IP:         hi.IP,
			ProviderID: hi.ProviderID,
			Category:   hi.Category,
			Package:    hi.Package,
			Plan:       hi.Plan,
			Node:       hi.Node,
			Region:     hi.Region,
			Status:     hi.Status,
			IsNAT:      true,
			ExecMode:   "hub",
			Source:     "hub",
		}
		saved, err := m.upsertInstance(inst, true)
		if err != nil {
			return nil, err
		}
		created = append(created, saved)
	}
	if len(created) == 0 {
		if len(skipped) > 0 {
			return nil, fmt.Errorf("%s", strings.Join(skipped, "; "))
		}
		return nil, fmt.Errorf("no matching hub instance imported")
	}
	return created, nil
}

func (m *Manager) persistLocked(snapshot []*VPSInstance) error {
	if m.store == nil {
		return nil
	}
	return m.store.Save(snapshot)
}

func (m *Manager) snapshotLocked() []*VPSInstance {
	out := make([]*VPSInstance, len(m.instances))
	for i, inst := range m.instances {
		clone := *inst
		out[i] = &clone
	}
	return out
}

func (m *Manager) invalidateVPSCache() {
	m.vpsCacheMu.Lock()
	m.vpsCache = nil
	m.vpsCacheTime = time.Time{}
	m.vpsCacheMu.Unlock()
}

func randomHex(n int) string {
	b := make([]byte, n)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}

// setHubCacheForTest 仅测试使用：绕过 HTTP，直接注入候选列表。
func (m *Manager) setHubCacheForTest(list []HubInstance) {
	m.hubMu.Lock()
	defer m.hubMu.Unlock()
	m.testHubCache = list
}

// fetchHubInstances 登录 :3338 并返回原始实例列表（控制面已对密码脱敏）。
func (m *Manager) fetchHubInstances(ctx context.Context) ([]HubInstance, error) {
	hubURL, hubUser, hubPass := m.getVPSHubConfig()
	if hubURL == "" {
		return nil, fmt.Errorf("vps_hub is not configured")
	}
	client := &http.Client{Timeout: 12 * time.Second}
	defer client.CloseIdleConnections()

	loginBody := strings.NewReader(fmt.Sprintf(`{"username":%q,"password":%q}`, hubUser, hubPass))
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, strings.TrimRight(hubURL, "/")+"/api/auth/login", loginBody)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := client.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("hub login failed: HTTP %d", resp.StatusCode)
	}
	var login struct {
		Token string `json:"token"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&login); err != nil || login.Token == "" {
		return nil, fmt.Errorf("hub login returned no token")
	}

	ireq, err := http.NewRequestWithContext(ctx, http.MethodGet, strings.TrimRight(hubURL, "/")+"/api/instances?provider=all", nil)
	if err != nil {
		return nil, err
	}
	ireq.Header.Set("Authorization", "Bearer "+login.Token)
	iresp, err := client.Do(ireq)
	if err != nil {
		return nil, err
	}
	defer iresp.Body.Close()
	if iresp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("hub instances failed: HTTP %d", iresp.StatusCode)
	}
	var data struct {
		Instances []HubInstance `json:"instances"`
	}
	if err := json.NewDecoder(iresp.Body).Decode(&data); err != nil {
		return nil, err
	}
	return data.Instances, nil
}
