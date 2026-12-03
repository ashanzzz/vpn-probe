export type FaultType = 
  | 'PORT_BLOCKED' 
  | 'port_blocked'
  | 'SERVER_BLOCKED' 
  | 'server_blocked'
  | 'ip_blocked'
  | 'MACHINE_DOWN' 
  | 'machine_offline'
  | 'HEALTHY' 
  | 'none'
  | 'PROTOCOL_MISMATCH' 
  | 'protocol_mismatch'
  | 'RESIDENTIAL_TUNNEL_OFFLINE'
  | 'residential_tunnel_offline'
  | 'TRANSIT_RELAY_DOWN'
  | 'transit_relay_down'
  | 'RESIDENTIAL_DIRECT_BLOCKED'
  | 'residential_direct_blocked'
  | 'NETWORK_CONGESTION'
  | 'network_congestion'
  | 'UNKNOWN';

export type NodeType = 'transit' | 'residential' | 'cf_ws' | 'chain';

export interface SplitTargetResult {
  target: string;
  name: string;
  status: 'ok' | 'blocked' | 'timeout' | 'fail' | 'error';
  latency_ms: number;
  exit_ip?: string;
  exit_city?: string;
  exit_country?: string;
  ip_type?: '家宽' | '机房' | string;
  detail?: string;
}

export interface SplitResult {
  chatgpt?: string;
  claude?: string;
  gemini?: string;
  youtube?: string;
  baidu?: string;
  details?: Record<string, SplitTargetResult>;
}

export interface NodeDiagnostic {
  fault_type: FaultType;
  status_text: string;
  target_ip: string;
  exit_ip?: string;
  target_port: number;
  abroad_source?: string;
  abroad_rtt_ms?: number;
  action_type?: string;
  troubleshoot_tip?: string;
  domestic_tcp?: boolean;
  abroad_tcp?: boolean;
  google_ncr_url?: string;
  google_ncr_redirect?: string;
  cf_loc?: string;
}

export interface SpeedTestHistoryItem {
  id: string;
  tested_at: string;
  type: 'peak' | 'idle' | 'manual'; // 高峰期 | 闲时 | 手工单测
  speed_mb_s: number;
  speed_mbps: number;
  ttfb_ms: number;
  latency_ms: number;
  relay_name?: string;
  file_size_mb: number; // 10MB
}

export interface SpeedResult {
  speed_mbps?: number;
  speed_mb_s?: number;
  bandwidth_mbps?: number;
  bandwidth_mb_s?: number;
  ttfb_ms: number;
  duration_sec: number;
  total_bytes?: number;
  bytes_transferred?: number;
  score?: number;
  speed_rank?: number;
  tested_at?: string;
  method?: string; // 'vps_10m' | 'vps_30m'
}

export interface ChainInfo {
  relay_node_name: string;
  relay_protocol: string;
  relay_region: string;
  target_resi_name: string;
  target_resi_ip: string;
  target_region: string;
  is_failover_relay: boolean;
  failover_reason?: string;
  direct_latency_ms: number;
  optimized_latency_ms: number;
  latency_gain_pct: number;
  direct_speed_mb_s?: number;
  optimized_speed_mb_s?: number;
}

export interface ChainSegmentResult {
  name: string;
  role?: string; // transit | landing
  online: boolean;
  latency_ms: number;
  latency_source?: string; // measured | inherited | composite
  china_exit?: boolean;
  fault_type?: string;
  tested_at?: string;
}

export interface NodeProbeResult {
  id: string;
  node_id?: string; // 稳定节点身份键（后端 StableNodeID，记录类接口以此查询）
  probe_kind?: string; // health | split | manual | chain
  run_id?: string;
  name: string;
  protocol: string;
  online: boolean;
  latency_ms: number;
  china_exit: boolean;
  china_exit_uncertain?: boolean;
  failed_segment?: string;
  segments?: ChainSegmentResult[];
  status_text?: string;
  error_msg?: string;
  offline_reason?: string;
  score?: number;
  exit_ip?: string;
  exit_country: string;
  exit_city?: string;
  exit_isp?: string;
  exit_ip_type?: '家宽' | '机房' | string;
  category: string;
  original_url: string;
  is_self?: boolean;
  node_type?: NodeType;
  host_id?: string; // e.g. "US-LAX-4837", "JP-Tokyo-IIJ", "JP-Tokyo-Softbank"
  is_rescue?: boolean;
  rescue_status?: 'standby' | 'active'; // CF救活待命热备 vs 阻断激活接管
  chain_info?: ChainInfo;
  split?: SplitResult;
  diagnostic?: NodeDiagnostic;
  speed?: SpeedResult;
  speed_result?: SpeedResult;
  topology_trace?: TopologyHopTrace[];
  tested_at?: string;
  sandbox_logs?: string[];
  speed_history?: SpeedTestHistoryItem[];
  // 记录与日志：离线率规则字段（后端可选下发，前端容错读取）
  offline_rate_30m?: number;
  group_rule_state?: GroupRuleState;
  current_group?: string;
  last_offline_at?: string;
}

export interface TopologySummary {
  total_landings: number;
  total_nat_relays: number;
  total_transits: number;
  total_ports: number;
  online_links: number;
  fault_links: number;
}

export interface TopologyTransitNode {
  id: string;
  name: string;
  host: string;
  country: string;
  online: boolean;
  latency_ms: number;
}

export interface TopologyNATPortItem {
  port: number;
  region?: string;
  proto: string;
  target_node: string;
  online: boolean;
  latency_ms: number;
}

export interface TopologyNATRelayNode {
  id: string;
  name: string;
  region: string;
  public_ip: string;
  online: boolean;
  ports: TopologyNATPortItem[];
}

export interface TopologyLandingNode {
  id: string;
  tag: string;
  exit_ip: string;
  country: string;
  city?: string;
  isp?: string;
  ip_type?: '家宽' | '机房' | string;
  online: boolean;
  china_exit: boolean;
}

export interface TopologyLinkEdge {
  id: string;
  source_id: string;
  target_id: string;
  stage_from: number;
  stage_to: number;
  port?: number;
  proto?: string;
  latency_ms: number;
  status: 'ok' | 'fault' | 'warn';
}

export interface TopologyHopTrace {
  hop_index: number;
  title: string;
  node_host: string;
  node_port?: number;
  region: string;
  latency_ms: number;
  online: boolean;
  error_msg?: string;
}

export interface TopologyOverviewResponse {
  generated_at: number;
  summary: TopologySummary;
  transits: TopologyTransitNode[];
  nat_relays: TopologyNATRelayNode[];
  landings: TopologyLandingNode[];
  links: TopologyLinkEdge[];
}

export interface MonitoredNodeState {
  config: {
    name: string;
    url: string;
    is_self: boolean;
    node_type?: NodeType;
    vps_id?: string;
    public_port?: number;
  };
  last_result: NodeProbeResult | null;
  last_checked: string;
  last_error?: string;
  // 记录与日志：后端追加的只读字段（NodeState 层或 last_result 层，前端两处兼容）
  offline_rate_30m?: number;
  group_rule_state?: GroupRuleState;
  current_group?: string;
  last_offline_at?: string;
}

export type MonitorStatusMap = Record<string, MonitoredNodeState>;

// 线路机主机聚合组模型
export interface TransitHostGroup {
  host_id: string;
  host_name: string;
  region: string;
  region_flag: string;
  ip: string;
  status: 'healthy' | 'china' | 'port_blocked' | 'all_blocked' | 'congested';
  status_label: string;
  primary_reality: NodeProbeResult; // 仅采用 VLESS Reality (淘汰 SS2022)
  rescue_cf_ws?: NodeProbeResult;   // CF-WS 443 应急救活节点
  is_rescue_active: boolean;        // 直连阻断时自动点亮为 true
  blocked_node_name?: string;       // 若同主机任一直连线遭端口阻断，记录其节点名
  lines?: Array<{
    name: string;
    vps_id?: string;
    port?: number;
    // 同主机多实例必须逐条带自己的状态：只展示主力线路 RTT 会让另一台实例的
    // 掉线变成静默漏报。
    online?: boolean;
    latency_ms?: number | null;
    status_text?: string;
    node?: NodeProbeResult;
  }>; // 同主机多实例：实例ID + 公网端口 + 逐条状态
  line_count?: number;
}

// 家宽机直连与链式优化对比模型
export interface ResidentialPairItem {
  id: string;
  name: string;
  region: string;
  region_flag: string;
  target_ip: string;
  exit_ip?: string;
  direct_node: NodeProbeResult;
  chain_node?: NodeProbeResult;
  assigned_relay_name: string;      // 挂载的线路机 (美拉美, 日拉日, 富余匀配)
  is_failover_relay: boolean;       // 是否因线路机故障触发容灾接力
  failover_notice?: string;
  speed_history?: SpeedTestHistoryItem[];
}

export interface DailyScheduleQuota {
  speedtest_count: number;
  speedtest_max: number; // 2 次
  speedtest_last: string | null;
  speedtest_next_slot?: 'peak' | 'idle'; // 当前处于高峰期还是闲时
  split_count: number;
  split_max: number;     // 1 次
  split_last: string | null;
}

export type SubStoreMode = 'external+self' | 'self' | 'external';

export interface SubStoreConfig {
  enabled: boolean;
  url: string;
  username: string;
  password?: string;
  token?: string;
  group_self_online?: string;
  group_self_offline?: string;
  group_self_online_china?: string;
  group_self_online_clean?: string;
  group_ext_online_clean?: string;
  group_ext_online_china?: string;
}

export interface SubStoreModeInfo {
  enabled?: boolean;
  current_mode: SubStoreMode;
  allowed_modes: SubStoreMode[];
  subscriptions: string[];
}

export interface SubStoreShareLink {
  name: string;
  path: string;
  url: string;
  full_url: string;
  type: string;
  substore_managed: boolean;
  status?: string;
}

export interface SubStoreScriptInfo {
  name: string;
  path: string;
  size: number;
  content?: string;
}

export interface SubStoreManifest {
  status?: string;
  substore_url: string;
  domains?: string[];
  share_links: any[];
  scripts: Record<string, any> | SubStoreScriptInfo[];
}

export interface ManagedAppInfo {
  app_type: string;
  deploy_mode: string;
  container_name?: string;
  config_path?: string;
  current_version: string;
  latest_version: string;
  has_update: boolean;
  status: string;
}

export interface SoftwareInfo {
  instance_id: string;
  instance_name: string;
  ip: string;
  provider_id?: string;
  category?: string;
  package?: string;
  plan?: string;
  node?: string;
  exec_mode?: string;
  is_nat?: boolean;
  port_limit?: number;
  port_count?: number;
  software_type: string;
  deploy_mode: string;
  container_name?: string;
  config_path?: string;
  current_version: string;
  latest_version: string;
  has_update: boolean;
  active_ports: number[];
  status: string;
  error_message?: string;
  last_checked_at: string;
  backups?: BackupSnapshot[];
  last_smoke_test?: SmokeTestResult;
  managed_apps?: ManagedAppInfo[];
  vless_url?: string;
  node_name?: string;
}

export interface DeployVLESSRequest {
  vps_id: string;
  node_name?: string;
  listen_port?: number;
  sni?: string;
  skip_smoke?: boolean;
}

export interface DeployVLESSResponse {
  success: boolean;
  vps_id: string;
  ip: string;
  node_name: string;
  listen_port: number;
  public_port: number;
  mapping_id?: number;
  deploy_mode: string;
  vless_url: string;
  smoke_test?: SmokeTestResult;
  retried_nat?: boolean;
  config_synced: boolean;
  monitor_synced: boolean;
  substore_synced: boolean;
  message: string;
}

export interface BackupSnapshot {
  id: string;
  file_name: string;
  file_path: string;
  created_at: string;
  size_bytes: number;
}

export interface SmokeTestResult {
  success: boolean;
  latency_ms: number;
  tested_at: string;
  exit_ip?: string;
  message?: string;
  error?: string;
}

export interface SafeUpgradeResponse {
  success: boolean;
  vps_id: string;
  ip: string;
  software_type: string;
  previous_version: string;
  current_version: string;
  rolled_back: boolean;
  rollback_reason?: string;
  backup_created?: string;
  smoke_test?: SmokeTestResult;
  message: string;
}

export interface BlockedAnalysisResult {
  node_name: string;
  server_ip: string;
  server_port: number;
  protocol: string;
  fault_type: FaultType;
  domestic_tcp: boolean;
  abroad_tcp: boolean;
  domestic_ping: boolean;
  abroad_rtt_ms: number;
  abroad_source: string;
  diagnostic_message: string;
  recommended_action: string;
  can_auto_heal_port: boolean;
  can_relay_rescue: boolean;
}

export interface PortHealResponse {
  success: boolean;
  node_name: string;
  old_port: number;
  new_port: number;
  new_url: string;
  substore_synced: boolean;
  config_synced: boolean;
  message: string;
}

export interface AuditLogItem {
  timestamp: string;
  level: string;
  action: string;
  ip: string;
  target: string;
  status: string;
  detail: string;
}

// 外部机场订阅管理类型 (PR #20 / Issue #19)
export interface ExternalSubDetail {
  name: string;
  display_name: string;
  enabled: boolean;
  url?: string;
  auto_mount?: boolean;
}

export interface ExternalSubsResponse {
  status: string;
  count: number;
  sources: string[];
  details: ExternalSubDetail[];
}

// 预烘焙快照极速直出大盘类型 (PR #22 / Issue #21)
export interface SnapshotMetaInfo {
  file_name: string;
  size: number;
  size_human: string;
  updated_at_str: string;
  duration_ms: number;
  proxy_count: number;
  sha256: string;
  status: string;
}

export interface SnapshotStatusResponse {
  status: string;
  substore_enabled?: boolean;
  count: number;
  storage_dir: string;
  snapshots: Record<string, SnapshotMetaInfo>;
}

// 自定义分流规则类型
export interface CustomRulesData {
  direct_domains?: string[];
  proxy_domains?: string[];
  reject_domains?: string[];
  version?: string;
}

export interface AtomNode {
  id: string;
  name: string;
  url: string;
  protocol: string;
  country: string;
  kind: 'transit' | 'residential' | 'chain';
  infra_type?: InfraType;
  tags?: string[];
  china_exit: boolean;
  china_leak?: boolean;
  latency_ms: number;
  online: boolean;
  tested_at: string;
  // 后端 AtomNode 将增加 is_self 字段（自建/外部区分）；旧响应可能缺失，前端容错
  is_self?: boolean;
}

export type InfraType = 'nat_resi' | 'vps_resi' | 'nat_line' | 'vps_line' | 'commercial';
export interface GroupFilter {
  mode?: 'filter' | 'manual';
  node_ids?: string[];
  countries?: string[];
  kinds?: string[];
  infra_types?: string[];
  tags_any?: string[];
  tags_all?: string[];
  exclude_tags?: string[];
  online_only?: boolean;
  clean_only?: boolean;
  china_leak_only?: boolean;
  leak_only?: boolean;
  keywords?: string[];
  exclude?: string[];
  // 兼容辅助字段
  include_transit?: boolean;
  include_residential?: boolean;
  include_chain?: boolean;
  exclude_china_leak?: boolean;
  custom_match_regex?: string;
  protocols?: string[];
}

export interface CustomGroupDef {
  name: string;
  display_name: string;
  enabled: boolean;
  type?: 'select' | 'url-test' | 'fallback' | 'load-balance' | string;
  order?: number;
  add_to_entry?: boolean;
  tags?: string[];
  filter: GroupFilter;
  created_at?: string;
  updated_at?: string;
}

export interface PublishJob {
  id: string;
  revision: number;
  status: 'queued' | 'running' | 'verifying' | 'succeeded' | 'failed' | 'superseded' | string;
  attempts?: number;
  error?: string;
  created_at?: string;
  updated_at?: string;
}

export interface CustomGroupSummaryItem {
  name: string;
  display_name: string;
  enabled: boolean;
  filter: GroupFilter;
  count: number;
  created_at?: string;
  updated_at?: string;
}

export interface CategoryStat {
  country?: string;
  display_name: string;
  transit_count: number;
  residential_count: number;
  chain_count: number;
  total_clean_count: number;
  nodes: AtomNode[];
}

export interface ExternalCategoryStat {
  display_name: string;
  sources: string[];
  source_count: number;
  description: string;
}

export interface CategoriesSummary {
  status: string;
  total_atoms: number;
  categories: {
    external?: ExternalCategoryStat;
    residential?: CategoryStat;
    us_resi?: CategoryStat;
    jp_resi?: CategoryStat;
    tw_resi?: CategoryStat;
    other_resi?: CategoryStat;
    transit?: CategoryStat;
    china_leaks: AtomNode[];
    // 兼容字段
    us?: CategoryStat;
    jp?: CategoryStat;
    tw?: CategoryStat;
    other?: CategoryStat;
  };
  custom_groups?: CustomGroupSummaryItem[];
}

export interface CustomChainBind {
  id: string;
  transit_name: string;
  residential_name: string;
  chain_name: string;
  chain_url: string;
  created_at: string;
}

export interface ProxyInspectSummary {
  name: string;
  type: string;
  country?: string;
  kind?: 'transit' | 'residential' | 'chain' | 'airport' | string;
  is_self_hosted: boolean;
  latency_ms: number;
  online: boolean;
  tags?: string[];
}

export interface GroupInspectItem {
  name: string;
  display_name: string;
  type: string;
  is_external: boolean;
  category: string;
  tags: string[];
  proxies: ProxyInspectSummary[];
  proxy_count: number;
  rule_count: number;
  custom_def?: CustomGroupDef;
}

export interface RuleInspectItem {
  type: string;
  payload: string;
  target: string;
  provider?: string;
  raw: string;
}

export interface DomainCheckResult {
  domain: string;
  url: string;
  reachable: boolean;
  status_code: number;
  latency_ms: number;
  possible_gfw: boolean;
  error?: string;
}

export interface VerifySubscriptionResponse {
  status?: string;
  file_name: string;
  valid: boolean;
  total_proxies?: number;
  total_groups?: number;
  group_counts?: Record<string, number>;
  dangling_references?: Record<string, string[]>;
  domains_check?: DomainCheckResult[];
  all_domains_reachable?: boolean;
  self_nodes_count?: number;
  self_nodes_online?: number;
  self_nodes_residential_chained?: number;
  self_nodes_healthy?: boolean;
  self_nodes?: Array<{
    name: string;
    url?: string;
    original_url?: string;
    online: boolean;
    latency_ms: number;
    china_exit: boolean;
    exit_country?: string;
    node_type?: string;
    status_text?: string;
  }>;
  external_nodes_skipped?: string;
  composite_valid?: boolean;
  summary?: string;
}

export interface SubscriptionInspectResponse {
  status: string;
  subscription: string;
  total_proxies: number;
  total_groups: number;
  self_groups: number;
  ext_groups: number;
  groups: GroupInspectItem[];
  rules: RuleInspectItem[];
  rule_providers: string[];
  routing_script?: string;
  updated_at: string;
}

// ---- 托管 VPS（手动添加 / 控制面导入） ----
export interface ManagedVPS {
  id: string;
  name: string;
  ip: string;
  ssh_port: number;
  ssh_user: string;
  provider_id?: string;
  category?: string;
  package?: string;
  plan?: string;
  node?: string;
  exec_mode?: string;
  source?: string;
  status?: string;
  region?: string;
  is_nat?: boolean;
  disabled?: boolean;
}

export interface HubCandidate {
  provider_id: string;
  id: string;
  name: string;
  ip: string;
  ssh_port: number;
  category?: string;
  package?: string;
  plan?: string;
  node?: string;
  region?: string;
  status?: string;
  managed: boolean;
}

// ---- 记录与日志（延迟记录 / 家宽记录 / 离线率 / 分组变更）----
export type GroupRuleState =
  | 'normal'
  | 'watch'
  | 'removed'
  | 'recovering'
  | 'insufficient_data'
  | 'not_applicable';

export interface OfflineRateRule {
  window_min?: number;
  remove_threshold?: number;
  restore_threshold?: number;
  watch_threshold?: number;
  min_slots?: number;
  min_coverage?: number;
  restore_consecutive_online?: number;
}

export interface LatencySeriesPoint {
  t: string;
  online?: boolean;
  latency_ms?: number | null;
}

export interface LatencyStats {
  avg_ms?: number;
  p50_ms?: number;
  p95_ms?: number;
  max_ms?: number;
  sample_count?: number;
  online_count?: number;
  offline_count?: number;
  online_rate?: number;
  offline_rate_30m?: number | null;
}

export interface NodeLatencySeries {
  node_id: string;
  name: string;
  is_self?: boolean;
  node_type?: NodeType | string;
  points: LatencySeriesPoint[];
  stats?: LatencyStats;
  last_checked?: string;
}

export interface LatencySeriesResponse {
  generated_at?: string;
  window?: string;
  bucket?: string;
  scope?: string;
  series: NodeLatencySeries[];
}

// 后端 probe-records 返回的精简记录形状（非完整 NodeProbeResult）
export interface ProbeRecordItem {
  tested_at?: string;
  online: boolean;
  latency_ms: number;
  fault_type?: string;
  offline_reason?: string;
  probe_kind?: string;
  china_exit?: boolean;
  exit_ip?: string;
  exit_country?: string;
  status_text?: string;
}

export interface ProbeRecordsResponse {
  generated_at?: string;
  node_id: string;
  records: ProbeRecordItem[];
  next_before?: string | null;
}

export interface ChainSegmentState {
  name: string;
  online?: boolean;
  latency_ms?: number | null;
}

export interface ResidentialChainState {
  segments?: ChainSegmentState[];
  composite_online?: boolean;
}

export interface SparklinePoint {
  t: string;
  latency_ms?: number | null;
}

export interface ResidentialRecord {
  node_id: string;
  name: string;
  region?: string;
  protocol?: string;
  is_self?: boolean;
  online?: boolean;
  latency_ms?: number | null;
  china_exit?: boolean;
  exit_ip?: string;
  exit_country?: string;
  exit_city?: string;
  exit_isp?: string;
  exit_ip_type?: string;
  last_offline_at?: string;
  last_recovered_at?: string;
  current_streak_sec?: number;
  current_streak_state?: string;
  offline_rate_30m?: number;
  sample_count_30m?: number;
  offline_count_30m?: number;
  group_rule_state?: GroupRuleState;
  current_group?: string;
  removed_at?: string;
  removed_reason?: string;
  relay_name?: string;
  chain?: ResidentialChainState;
  sparkline?: SparklinePoint[];
}

export interface ResidentialRecordsResponse {
  generated_at?: string;
  rule?: OfflineRateRule;
  records: ResidentialRecord[];
}

export interface OfflineEvent {
  started_at: string;
  ended_at?: string | null;
  duration_sec?: number;
  fault_type?: string;
  status_text?: string;
  troubleshoot_tip?: string;
}

export interface ExitIPChange {
  changed_at: string;
  from_ip?: string;
  to_ip?: string;
  from_country?: string;
  to_country?: string;
  from_city?: string;
  to_city?: string;
  from_isp?: string;
  to_isp?: string;
  china_exit_before?: boolean;
  china_exit_after?: boolean;
}

export type GroupChangeReason =
  | 'rate_remove'
  | 'rate_restore'
  | 'rate_watch'
  | 'insufficient_data'
  | 'china_change'
  | 'online_state'
  | 'manual'
  | 'chain_rebuild'
  | 'heal';

export interface ChinaExitChange {
  changed_at: string;
  from?: boolean;
  to?: boolean;
  exit_ip?: string;
}

export interface GroupChangeItem {
  id: string | number;
  changed_at: string;
  node_id: string;
  name: string;
  is_self?: boolean;
  node_kind?: string;
  from_state?: string;
  to_state?: string;
  from_group?: string;
  to_group?: string;
  reason?: GroupChangeReason | string;
  evidence?: Record<string, unknown>;
  actor?: string;
  chain_id?: string;
  chain_segments?: ChainSegmentState[];
}

export interface GroupChangesResponse {
  generated_at?: string;
  items: GroupChangeItem[];
  next_cursor?: string | null;
}

export interface ResidentialDetail extends ResidentialRecord {
  offline_events?: OfflineEvent[];
  exit_ip_changes?: ExitIPChange[];
  china_exit_changes?: ChinaExitChange[];
  group_history?: GroupChangeItem[];
}

export interface ResidentialDetailResponse {
  generated_at?: string;
  rule?: OfflineRateRule;
  record?: ResidentialDetail;
  // 契约未明确详情信封：兼容直接返回记录字段的情况
  offline_events?: OfflineEvent[];
  exit_ip_changes?: ExitIPChange[];
  china_exit_changes?: ChinaExitChange[];
  group_history?: GroupChangeItem[];
}

export interface OfflineRateItem {
  node_id: string;
  name: string;
  is_self?: boolean;
  node_type?: NodeType | string;
  offline_rate_30m?: number;
  sample_count_30m?: number;
  offline_count_30m?: number;
  group_rule_state?: GroupRuleState;
  current_group?: string;
  removed_at?: string;
}

export interface OfflineRateResponse {
  generated_at?: string;
  rule?: OfflineRateRule;
  items: OfflineRateItem[];
}

export type LatencyScope = 'self' | 'external' | 'all' | 'residential' | 'transit' | 'chain';
export type LatencyWindow = '30m' | '6h' | '24h' | '7d';
export type LatencyBucket = 'raw' | '5m' | '1h';

// /api/summary 汇总计数（离线率看板消费）
export interface SummaryResponse {
  summary?: {
    total_nodes?: number;
    removed_by_offline_rate_nodes?: number;
    near_threshold_nodes?: number;
    healthy_nodes?: number;
    nodes_requiring_action?: number;
    [key: string]: unknown;
  };
  healthy_nodes?: unknown[];
  nodes_requiring_action?: unknown[];
}
