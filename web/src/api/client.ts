import {
  MonitorStatusMap,
  NodeProbeResult,
  SubStoreModeInfo,
  SubStoreMode,
  SubStoreManifest,
  SubStoreConfig,
  SoftwareInfo,
  BlockedAnalysisResult,
  PortHealResponse,
  ExternalSubsResponse,
  ExternalSubDetail,
  SnapshotStatusResponse,
  CustomRulesData,
  AtomNode,
  GroupFilter,
  CustomGroupDef,
  PublishJob,
  CategoriesSummary,
  BackupSnapshot,
  SafeUpgradeResponse,
  DeployVLESSRequest,
  DeployVLESSResponse,
  ManagedVPS,
  HubCandidate,
  SubscriptionInspectResponse,
  VerifySubscriptionResponse,
  TopologyOverviewResponse,
  LatencySeriesResponse,
  ProbeRecordsResponse,
  ResidentialRecordsResponse,
  ResidentialDetailResponse,
  GroupChangesResponse,
  OfflineRateResponse,
  SummaryResponse,
  LatencyScope,
  LatencyWindow,
  LatencyBucket,
} from '../types';

const TOKEN_KEY = 'vpn_probe_admin_token';

export function getStoredToken(): string {
  return localStorage.getItem(TOKEN_KEY) || '';
}

export function setStoredToken(token: string): void {
  localStorage.setItem(TOKEN_KEY, token);
}

export function removeStoredToken(): void {
  localStorage.removeItem(TOKEN_KEY);
}

export interface BuildVersionInfo {
  service: string;
  version: string;
  commit: string;
  build_time: string;
}

export async function getVersion(): Promise<BuildVersionInfo> {
  return request<BuildVersionInfo>('/api/version');
}

interface RequestOptions extends RequestInit {
  reveal?: boolean;
}

async function request<T>(endpoint: string, options: RequestOptions = {}): Promise<T> {
  const token = getStoredToken();
  const headers = new Headers(options.headers || {});
  
  headers.set('Content-Type', 'application/json');
  if (token) {
    headers.set('Authorization', `Bearer ${token}`);
    headers.set('X-API-Key', token);
  }

  let url = endpoint;
  if (options.reveal) {
    const separator = endpoint.includes('?') ? '&' : '?';
    url = `${endpoint}${separator}reveal=true`;
  }

  const { reveal: _, ...fetchOptions } = options;
  const resp = await fetch(url, {
    ...fetchOptions,
    headers,
  });

  if (resp.status === 401 || resp.status === 403) {
    // If unauthorized, token might be invalid
    throw new Error('AUTH_FAILED: Token 无效或无管理员权限');
  }

  if (!resp.ok) {
    const errorBody = await resp.text().catch(() => '');
    let parsedMsg = '';
    if (errorBody) {
      try {
        const parsed = JSON.parse(errorBody);
        parsedMsg = parsed?.message || parsed?.error || '';
      } catch {
        parsedMsg = '';
      }
    }
    throw new Error(parsedMsg ? `HTTP ${resp.status}: ${parsedMsg}` : `HTTP ${resp.status}: ${errorBody || resp.statusText}`);
  }

  const contentType = resp.headers.get('content-type') || '';
  if (contentType.includes('application/json')) {
    return (await resp.json()) as T;
  }
  return (await resp.text()) as unknown as T;
}

export const api = {
  // 1. 鉴权测试
  async verifyAuth(token: string): Promise<boolean> {
    const headers = new Headers({
      'Content-Type': 'application/json',
      'Authorization': `Bearer ${token}`,
      'X-API-Key': token,
    });
    // 走专用受鉴权保护端点验 token（/api/version 为免鉴权放行路由，不能用于验证 token 有效性）
    const resp = await fetch(`/api/auth/verify`, { headers });
    return resp.ok;
  },

  // 2. 监控调度与状态
  async getMonitorStatus(): Promise<MonitorStatusMap> {
    return request<MonitorStatusMap>('/api/monitor/status');
  },

  async getBlockedPorts(): Promise<{ total: number; nodes: any[] }> {
    return request<{ total: number; nodes: any[] }>('/api/monitor/port-blocked');
  },

  async getOfflineNodes(): Promise<{ total: number; nodes: any[] }> {
    return request<{ total: number; nodes: any[] }>('/api/monitor/offline');
  },

  async triggerInspection(split: boolean = false): Promise<{ status: string; message: string }> {
    return request<{ status: string; message: string }>(`/api/monitor/trigger?split=${split}`, {
      method: 'POST',
    });
  },

  async refreshNodesFromSubStore(): Promise<{ status: string; message: string }> {
    return request<{ status: string; message: string }>('/api/monitor/refresh', {
      method: 'POST',
    });
  },

  // 3. 自研 30MB 吞吐量测速 (非开源测速库，支持指定单个节点或全量)
  async runSpeedTest(isStream: boolean = false, durationSec: number = 30, nodeName?: string): Promise<{ status: string; count: number; nodes: any[] }> {
    return request('/api/speedtest/run', {
      method: 'POST',
      body: JSON.stringify({ is_stream: isStream, duration_sec: durationSec, node_name: nodeName || undefined }),
    });
  },

  async getMonitorQuota(): Promise<{ status: string; date: string; speed_test_count: number; split_check_count: number; speed_test_limit: number; split_check_limit: number }> {
    return request('/api/monitor/quota');
  },

  async getSpeedTestRanking(): Promise<{ status: string; count: number; ranking: any[] }> {
    return request('/api/speedtest/ranking');
  },

  async getSpeedTestHistory(nodeName: string, limit: number = 50): Promise<{ status: string; count: number; history: any[] }> {
    return request(`/api/speedtest/history?node=${encodeURIComponent(nodeName)}&limit=${limit}`);
  },

  // 3.1 自建测速文件端点配置 (严格阻断一切外部测速网)
  async getSpeedTestConfig(): Promise<{ status: string; self_hosted_url_10m: string; self_hosted_url_30m: string; prohibit_public: boolean }> {
    return request('/api/speedtest/config');
  },

  async testSpeedTestConfig(url10m: string, url30m: string): Promise<{ ok: boolean; results: Array<{ slot: string; url: string; ok: boolean; status_code?: number; sampled_bytes?: number; error?: string }> }> {
    return request('/api/speedtest/config/test', {
      method: 'POST',
      body: JSON.stringify({ self_hosted_url_10m: url10m, self_hosted_url_30m: url30m }),
    });
  },

  async setSpeedTestConfig(url10m: string, url30m: string, verify: boolean = true): Promise<any> {
    return request('/api/speedtest/config', {
      method: 'POST',
      body: JSON.stringify({ self_hosted_url_10m: url10m, self_hosted_url_30m: url30m, verify }),
    });
  },

  async getRecentLogs(source: 'runtime' | 'audit' = 'runtime', lines: number = 120): Promise<{ status: string; source: string; path: string; total?: number; lines: string[] }> {
    return request(`/api/logs/recent?source=${encodeURIComponent(source)}&lines=${lines}`);
  },

  // 3.2 全局四阶网络拓扑看板
  async getTopologyOverview(): Promise<TopologyOverviewResponse> {
    return request<TopologyOverviewResponse>('/api/topology/overview');
  },

  // 4. 历史记录查询
  async getHistory(limit: number = 50): Promise<NodeProbeResult[]> {
    return request<NodeProbeResult[]>(`/api/history?limit=${limit}`);
  },

  // 5. 批量沙箱检测
  async probeBatch(
    links: string[],
    isSelf: boolean = true,
    syncSubStore: boolean = false,
    checkSplit: boolean = true,
    timeoutSec: number = 8,
    forceRefresh: boolean = false
  ): Promise<any> {
    return request('/api/probe', {
      method: 'POST',
      body: JSON.stringify({
        links,
        is_self: isSelf,
        sync_substore: syncSubStore,
        check_detailed_split: checkSplit,
        timeout_seconds: timeoutSec,
        force_refresh: forceRefresh,
      }),
    });
  },

  // 6. SubStore 拓扑中枢
  async getSubStoreMode(): Promise<SubStoreModeInfo> {
    return request<SubStoreModeInfo>('/api/substore/mode');
  },

  async setSubStoreMode(mode: SubStoreMode): Promise<any> {
    return request('/api/substore/mode', {
      method: 'POST',
      body: JSON.stringify({ mode }),
    });
  },

  async syncThreeTier(): Promise<{ status: string; message: string }> {
    return request<{ status: string; message: string }>('/api/substore/sync-threetier', {
      method: 'POST',
    });
  },

  async reconcileTopology(): Promise<{ status: string; message: string; audit: any }> {
    return request('/api/substore/reconcile', {
      method: 'POST',
    });
  },

  async cleanupDeadSocks(subscription: string = 'Q'): Promise<any> {
    return request('/api/substore/cleanup', {
      method: 'POST',
      body: JSON.stringify({ subscription }),
    });
  },

  async getSubStoreManifest(): Promise<SubStoreManifest> {
    return request<SubStoreManifest>('/api/substore/manifest');
  },

  async getSubStoreShares(): Promise<{ status: string; substore_url: string; total: number; shares: any[] }> {
    return request('/api/substore/shares');
  },

  async getSubStoreScripts(): Promise<{ status: string; total: number; scripts: any[] }> {
    return request('/api/substore/scripts');
  },

  async getScriptContent(name: string): Promise<string> {
    return request<string>(`/api/substore/scripts/${encodeURIComponent(name)}?raw=true`);
  },

  async updateScript(name: string, content: string): Promise<any> {
    return request(`/api/substore/scripts/${encodeURIComponent(name)}`, {
      method: 'PUT',
      body: JSON.stringify({ content }),
    });
  },

  async toggleOperator(shareName: string, operatorId: string, scriptFile: string, disabled: boolean): Promise<any> {
    return request(`/api/substore/shares/${encodeURIComponent(shareName)}/pipeline`, {
      method: 'PUT',
      body: JSON.stringify({ operator_id: operatorId, script_file: scriptFile, disabled }),
    });
  },

  async getSubStoreNodes(name: string = "ashan's vps"): Promise<{ status: string; subscription: string; count: number; nodes: string[]; raw_content?: string }> {
    return request(`/api/substore/nodes?name=${encodeURIComponent(name)}`);
  },

  async updateSubStoreNodes(
    name: string = "ashan's vps",
    links: string[],
    mode: 'replace' | 'append' = 'replace'
  ): Promise<any> {
    return request('/api/substore/nodes', {
      method: 'POST',
      body: JSON.stringify({ name, links, mode }),
    });
  },

  async getSubStoreConfig(): Promise<SubStoreConfig> {
    return request<SubStoreConfig>('/api/substore/config');
  },

  async updateSubStoreConfig(cfg: Partial<SubStoreConfig>): Promise<any> {
    return request('/api/substore/config', {
      method: 'PUT',
      body: JSON.stringify(cfg),
    });
  },

  async verifySubscription(file: string = 'Q'): Promise<VerifySubscriptionResponse> {
    return request<VerifySubscriptionResponse>(`/api/substore/verify?file=${encodeURIComponent(file)}`);
  },

  // 7. VPS 管理与自愈换端口
  async getVPSManagement(refresh: boolean = false): Promise<{ status?: string; total: number; count?: number; instances: SoftwareInfo[] }> {
    return request<{ status?: string; total: number; count?: number; instances: SoftwareInfo[] }>(`/api/vps/manage${refresh ? '?refresh=true' : ''}`);
  },

  async getBlockedAnalysis(): Promise<{ status?: string; total?: number; count?: number; analysis: BlockedAnalysisResult[]; results?: BlockedAnalysisResult[] }> {
    return request<{ status?: string; total?: number; count?: number; analysis: BlockedAnalysisResult[]; results?: BlockedAnalysisResult[] }>('/api/vps/blocked-analysis');
  },

  async healPort(nodeName: string, targetPort?: number): Promise<PortHealResponse> {
    return request<PortHealResponse>('/api/vps/heal/port', {
      method: 'POST',
      body: JSON.stringify({ node_name: nodeName, target_port: targetPort || 0 }),
    });
  },

  async installVPSProxy(nodeName: string, softwareType: string = 'sing-box'): Promise<any> {
    return request('/api/vps/manage/install', {
      method: 'POST',
      body: JSON.stringify({ vps_id: nodeName, node_name: nodeName, software: softwareType, software_type: softwareType }),
    });
  },

  async deployVLESS(payload: DeployVLESSRequest): Promise<DeployVLESSResponse> {
    return request<DeployVLESSResponse>('/api/vps/deploy-vless', {
      method: 'POST',
      body: JSON.stringify(payload),
    });
  },

  async updateVPSProxy(nodeName: string): Promise<any> {
    return request('/api/vps/manage/update', {
      method: 'POST',
      body: JSON.stringify({ vps_id: nodeName, node_name: nodeName }),
    });
  },

  async performVPSLifecycle(
    vpsId: string,
    action: 'start' | 'stop' | 'restart' | 'backup',
    software?: string,
    containerName?: string
  ): Promise<{ status: string; message: string }> {
    return request<{ status: string; message: string }>('/api/vps/lifecycle', {
      method: 'POST',
      body: JSON.stringify({ vps_id: vpsId, action, software, container_name: containerName }),
    });
  },

  async getVPSBackups(vpsId: string, software?: string, containerName?: string): Promise<{ status: string; total: number; backups: BackupSnapshot[] }> {
    const q = new URLSearchParams();
    if (software) q.set('software', software);
    if (containerName) q.set('container_name', containerName);
    const qs = q.toString() ? `?${q.toString()}` : '';
    return request<{ status: string; total: number; backups: BackupSnapshot[] }>(`/api/vps/backups/${encodeURIComponent(vpsId)}${qs}`);
  },

  async restoreVPSBackup(vpsId: string, snapshotId: string, software?: string, containerName?: string): Promise<{ status: string; message: string }> {
    return request<{ status: string; message: string }>('/api/vps/restore', {
      method: 'POST',
      body: JSON.stringify({ vps_id: vpsId, snapshot_id: snapshotId, software, container_name: containerName }),
    });
  },

  async safeUpgradeVPS(vpsId: string, nodeName?: string, software?: string, containerName?: string): Promise<SafeUpgradeResponse> {
    return request<SafeUpgradeResponse>('/api/vps/upgrade/safe', {
      method: 'POST',
      body: JSON.stringify({ vps_id: vpsId, node_name: nodeName, software, container_name: containerName }),
    });
  },

  // 8. 运维与环境诊断
  async getSystemEnv(): Promise<any> {
    return request('/api/utils/env');
  },

  async reloadConfig(): Promise<any> {
    return request('/api/config/reload', {
      method: 'POST',
    });
  },

  // 9. 外部商业机场订阅动态纳管 API (PR #20 / Issue #19)
  async getExternalSubs(): Promise<ExternalSubsResponse> {
    return request<ExternalSubsResponse>('/api/external/subs');
  },

  async upsertExternalSub(sub: {
    name: string;
    url: string;
    display_name?: string;
    enabled?: boolean;
    auto_mount?: boolean;
  }): Promise<any> {
    return request('/api/external/subs', {
      method: 'POST',
      body: JSON.stringify(sub),
    });
  },

  async deleteExternalSub(name: string, purge: boolean = false): Promise<any> {
    return request(`/api/external/subs/${encodeURIComponent(name)}?purge=${purge}`, {
      method: 'DELETE',
    });
  },

  // 10. 预烘焙快照极速直出大盘 API (PR #22 / Issue #21)
  async getSnapshotStatus(): Promise<SnapshotStatusResponse> {
    return request<SnapshotStatusResponse>('/api/sub/snapshot/status');
  },

  async warmupSnapshot(fileNames: string[] = ['Q', 'ashan', 'business']): Promise<any> {
    return request('/api/sub/snapshot/warmup', {
      method: 'POST',
      body: JSON.stringify({ files: fileNames }),
    });
  },

  // 11. 自定义分流规则与直连域名 API
  async getCustomRules(): Promise<CustomRulesData> {
    return request<CustomRulesData>('/api/rules/custom');
  },

  async updateCustomRules(rules: CustomRulesData): Promise<any> {
    return request('/api/rules/custom', {
      method: 'POST',
      body: JSON.stringify(rules),
    });
  },

  async addDirectDomain(domain: string): Promise<any> {
    return request('/api/rules/direct-domain', {
      method: 'POST',
      body: JSON.stringify({ domain }),
    });
  },

  // 12. 编排与原子库 API (Issue #24: 方案B网状池化、五维策略、动态公式与自建全家桶)
  async getAtoms(params?: { country?: string; kind?: string; clean_only?: boolean; reveal?: boolean }): Promise<{ status: string; count: number; atoms: AtomNode[] }> {
    const q = new URLSearchParams();
    if (params?.country) q.set('country', params.country);
    if (params?.kind) q.set('kind', params.kind);
    if (params?.clean_only) q.set('clean_only', 'true');
    if (params?.reveal) q.set('reveal', 'true');
    const qs = q.toString();
    return request(`/api/orchestration/atoms${qs ? '?' + qs : ''}`);
  },

  async getCategoriesSummary(): Promise<CategoriesSummary> {
    return request('/api/orchestration/categories');
  },

  async createPolicyGroup(def: CustomGroupDef, profile: string = 'ashan'): Promise<{status:string;job_id:string;revision:number}> {
    return request(`/api/v1/policy-groups?profile=${encodeURIComponent(profile)}`, {method:'POST',body:JSON.stringify(def)});
  },
  async getPolicyGroups(profile: string = 'ashan'): Promise<{ status: string; count: number; groups: CustomGroupDef[] }> {
    return request(`/api/v1/policy-groups?profile=${encodeURIComponent(profile)}`);
  },
  async getPolicyGroupDefaults(profile: string = 'ashan'): Promise<{ status: string; count: number; groups: CustomGroupDef[] }> {
    return request(`/api/v1/policy-groups/defaults?profile=${encodeURIComponent(profile)}`);
  },
  async batchSavePolicyGroups(groups: CustomGroupDef[], profile: string = 'ashan'): Promise<{ status: string; job_id: string; revision: number }> {
    return request(`/api/v1/policy-groups/batch?profile=${encodeURIComponent(profile)}`, {
      method: 'PUT',
      body: JSON.stringify({ profile, groups }),
    });
  },
  async updatePolicyGroup(id: string, def: CustomGroupDef, profile: string = 'ashan'): Promise<{ status: string; job_id: string; revision: number }> {
    return request(`/api/v1/policy-groups/${encodeURIComponent(id)}?profile=${encodeURIComponent(profile)}`, {
      method: 'PUT',
      body: JSON.stringify(def),
    });
  },
  async removePolicyGroup(id: string, profile: string = 'ashan'): Promise<{ status: string; job_id: string; revision: number }> {
    return request(`/api/v1/policy-groups/${encodeURIComponent(id)}?profile=${encodeURIComponent(profile)}`, {
      method: 'DELETE',
    });
  },
  async previewPolicyGroup(def: CustomGroupDef, profile: string = 'ashan'): Promise<{ count: number; nodes: { id: string; name: string }[] }> {
    return request(`/api/v1/policy-groups/preview?profile=${encodeURIComponent(profile)}`, {
      method: 'POST',
      body: JSON.stringify(def),
    });
  },
  async latestPublishJob(): Promise<PublishJob & {status:string}> {return request('/api/v1/publish-jobs/latest');},
  async getPublishJob(id:string): Promise<PublishJob> {return request(`/api/v1/publish-jobs/${encodeURIComponent(id)}`);},
  async retryPublishJob(id:string): Promise<PublishJob & {job_id:string}> {return request(`/api/v1/publish-jobs/${encodeURIComponent(id)}/retry`,{method:'POST'});},
  async saveNodeMetadata(id:string,meta:{infra_type:string;tags:string[]}): Promise<any> {
    return request(`/api/orchestration/atoms/${encodeURIComponent(id)}/metadata`,{method:'PATCH',body:JSON.stringify(meta)});
  },

  async getSubscriptionInspect(name: string): Promise<SubscriptionInspectResponse> {
    return request(`/api/v1/subscriptions/${encodeURIComponent(name)}/inspect`);
  },

  async evaluateGroup(filter: GroupFilter, reveal = false): Promise<{ status: string; count: number; nodes: string[] }> {
    return request(`/api/orchestration/evaluate${reveal ? '?reveal=true' : ''}`, {
      method: 'POST',
      body: JSON.stringify(filter),
    });
  },

  async getCustomGroups(): Promise<{ status: string; count: number; groups: CustomGroupDef[] }> {
    return request('/api/orchestration/groups');
  },

  async saveCustomGroup(def: CustomGroupDef, sync = true): Promise<{ status: string; message: string; group: CustomGroupDef }> {
    return request(`/api/orchestration/groups${sync ? '?sync=true' : '?sync=false'}`, {
      method: 'POST',
      body: JSON.stringify(def),
    });
  },

  async deleteCustomGroup(name: string, purge = false): Promise<{ status: string; deleted: string; purge: boolean }> {
    return request(`/api/orchestration/groups/${encodeURIComponent(name)}${purge ? '?purge=true' : ''}`, {
      method: 'DELETE',
    });
  },

  async syncAllCustomGroups(): Promise<{ status: string; message: string }> {
    return request('/api/orchestration/groups/sync', {
      method: 'POST',
    });
  },

  async rebuildFullMeshChains(): Promise<{ status: string; message: string }> {
    return request('/api/orchestration/chains/rebuild', {
      method: 'POST',
    });
  },

  async syncFiveGroups(): Promise<{ status: string; message: string }> {
    return request('/api/substore/sync-fivegroups', {
      method: 'POST',
    });
  },

  async getCustomChains(): Promise<{ status: string; count: number; chains: any[] }> {
    return request('/api/orchestration/chains');
  },

  async bindCustomChain(transit: string, residential: string): Promise<any> {
    return request('/api/orchestration/chains/bind', {
      method: 'POST',
      body: JSON.stringify({ transit, residential }),
    });
  },

  async unbindCustomChain(target: string): Promise<any> {
    return request('/api/orchestration/chains/unbind', {
      method: 'POST',
      body: JSON.stringify({ target }),
    });
  },
  // ---- 托管 VPS：动态增删改 + 控制面导入 ----
  async listManagedVPS(): Promise<{ status?: string; total: number; instances: ManagedVPS[] }> {
    return request('/api/vps/instances');
  },

  async createManagedVPS(payload: Partial<ManagedVPS> & { ssh_password?: string }): Promise<any> {
    return request('/api/vps/instances', { method: 'POST', body: JSON.stringify(payload) });
  },

  async updateManagedVPS(id: string, payload: Partial<ManagedVPS> & { ssh_password?: string }): Promise<any> {
    return request(`/api/vps/instances/${encodeURIComponent(id)}`, { method: 'PUT', body: JSON.stringify(payload) });
  },

  async deleteManagedVPS(id: string): Promise<any> {
    return request(`/api/vps/instances/${encodeURIComponent(id)}`, { method: 'DELETE' });
  },

  async getHubCandidates(): Promise<{ status?: string; total: number; instances: HubCandidate[] }> {
    return request('/api/vps/hub/candidates');
  },

  async importHubVPS(ids: string[]): Promise<{ status?: string; imported: number }> {
    return request('/api/vps/hub/import', { method: 'POST', body: JSON.stringify({ ids }) });
  },

  async repairVPS(vpsId: string): Promise<{ status: string; output: string }> {
    return request('/api/vps/repair', { method: 'POST', body: JSON.stringify({ vps_id: vpsId }) });
  },

  async getHubStatus(): Promise<{ status: string; url: string; configured: boolean; last_sync?: string; last_error?: string }> {
    return request('/api/vps/hub/status');
  },

  // ---- 记录与日志：延迟序列 / 探测记录 / 家宽记录 / 分组变更 / 离线率 ----
  async getLatencySeries(params?: {
    scope?: LatencyScope;
    window?: LatencyWindow;
    bucket?: LatencyBucket;
    node_ids?: string[];
  }): Promise<LatencySeriesResponse> {
    const q = new URLSearchParams();
    if (params?.scope) q.set('scope', params.scope);
    if (params?.window) q.set('window', params.window);
    if (params?.bucket) q.set('bucket', params.bucket);
    if (params?.node_ids && params.node_ids.length > 0) q.set('node_ids', params.node_ids.join(','));
    const qs = q.toString();
    return request<LatencySeriesResponse>(`/api/nodes/latency-series${qs ? '?' + qs : ''}`);
  },

  async getProbeRecords(nodeId: string, params?: { limit?: number; before?: string }): Promise<ProbeRecordsResponse> {
    const q = new URLSearchParams();
    if (params?.limit != null) q.set('limit', String(params.limit));
    if (params?.before) q.set('before', params.before);
    const qs = q.toString();
    return request<ProbeRecordsResponse>(`/api/nodes/${encodeURIComponent(nodeId)}/probe-records${qs ? '?' + qs : ''}`);
  },

  async getResidentialRecords(): Promise<ResidentialRecordsResponse> {
    return request<ResidentialRecordsResponse>('/api/residential/records');
  },

  async getResidentialDetail(id: string): Promise<ResidentialDetailResponse> {
    return request<ResidentialDetailResponse>(`/api/residential/records/${encodeURIComponent(id)}`);
  },

  async getGroupChanges(params?: {
    node_id?: string;
    reason?: string;
    from?: string;
    to?: string;
    limit?: number;
    cursor?: string;
  }): Promise<GroupChangesResponse> {
    const q = new URLSearchParams();
    if (params?.node_id) q.set('node_id', params.node_id);
    if (params?.reason) q.set('reason', params.reason);
    if (params?.from) q.set('from', params.from);
    if (params?.to) q.set('to', params.to);
    if (params?.limit != null) q.set('limit', String(params.limit));
    if (params?.cursor) q.set('cursor', params.cursor);
    const qs = q.toString();
    return request<GroupChangesResponse>(`/api/group-changes${qs ? '?' + qs : ''}`);
  },

  async getOfflineRate(): Promise<OfflineRateResponse> {
    return request<OfflineRateResponse>('/api/nodes/offline-rate');
  },

  async getSummary(): Promise<SummaryResponse> {
    return request<SummaryResponse>('/api/summary');
  },

  async downloadSnapshotYaml(name: string): Promise<string> {
    const token = getStoredToken();
    const headers = new Headers();
    if (token) {
      headers.set('Authorization', `Bearer ${token}`);
      headers.set('X-API-Key', token);
    }
    const resp = await fetch(`/api/sub/file/${encodeURIComponent(name)}`, { headers });
    if (resp.status === 401 || resp.status === 403) {
      throw new Error('AUTH_FAILED: Token 无效或无权限');
    }
    if (!resp.ok) {
      const body = await resp.text().catch(() => '');
      throw new Error(`HTTP ${resp.status}: ${body || resp.statusText}`);
    }
    return await resp.text();
  },
};

