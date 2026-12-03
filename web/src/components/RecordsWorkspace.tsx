import React, { useMemo, useState } from 'react';
import { Activity, Gauge, History, Home, RefreshCw } from 'lucide-react';
import { api } from '../api/client';
import { usePolling } from '../hooks/usePolling';
import type { LatencyScope, LatencyWindow, NodeLatencySeries, ResidentialRecord } from '../types';
import { GroupChangeLog } from './GroupChangeLog';
import { LatencyChart } from './LatencyChart';
import { LatencyTable } from './LatencyTable';
import { OfflineRateBadge } from './OfflineRateBadge';
import { ResidentialDetailView } from './ResidentialDetail';
import { ResidentialRecords } from './ResidentialRecords';
import { fmtMsPlain, fmtTime, flagOf, groupRuleLabel, ruleSummaryText } from './records/format';

type Segment = 'latency' | 'residential' | 'offline' | 'changes';

const SEGMENTS: Array<{ id: Segment; label: string; icon: React.FC<{ className?: string }> }> = [
  { id: 'latency', label: '延迟记录', icon: Activity },
  { id: 'residential', label: '家宽记录', icon: Home },
  { id: 'offline', label: '离线率与分组状态', icon: Gauge },
  { id: 'changes', label: '分组变更日志', icon: History },
];

const WINDOWS: Array<{ id: LatencyWindow; label: string }> = [
  { id: '30m', label: '30 分钟' },
  { id: '6h', label: '6 小时' },
  { id: '24h', label: '24 小时' },
  { id: '7d', label: '7 天' },
];

const SCOPES: Array<{ id: LatencyScope; label: string }> = [
  { id: 'all', label: '全部' },
  { id: 'self', label: '自建' },
  { id: 'external', label: '外部' },
  { id: 'residential', label: '家宽' },
  { id: 'transit', label: '线路机' },
  { id: 'chain', label: '链' },
];

const LatencySegment: React.FC = () => {
  const [windowSel, setWindowSel] = useState<LatencyWindow>('6h');
  const [scope, setScope] = useState<LatencyScope>('self');
  const [search, setSearch] = useState('');
  const [autoRefresh, setAutoRefresh] = useState(true);
  const [selectedIds, setSelectedIds] = useState<Set<string> | null>(null);
  const [drillNode, setDrillNode] = useState<NodeLatencySeries | null>(null);

  const { data, error, loading, refreshing, lastUpdated, refresh } = usePolling(
    () => api.getLatencySeries({ scope, window: windowSel }),
    autoRefresh ? 30 : 0,
    [scope, windowSel]
  );

  const probePoll = usePolling(
    () => (drillNode ? api.getProbeRecords(drillNode.node_id, { limit: 50 }) : Promise.resolve({ node_id: '', records: [] })),
    drillNode ? 30 : 0,
    [drillNode?.node_id]
  );

  const allSeries = data?.series || [];
  const filtered = useMemo(() => {
    const q = search.trim().toLowerCase();
    if (!q) return allSeries;
    return allSeries.filter((s) => (s.name || '').toLowerCase().includes(q) || s.node_id.toLowerCase().includes(q));
  }, [allSeries, search]);

  const effectiveSelected = useMemo(() => {
    if (selectedIds !== null) return selectedIds;
    const onlineSelf = filtered.filter((s) => {
      const pts = s.points || [];
      const last = pts[pts.length - 1];
      return s.is_self !== false && last && last.online !== false && typeof last.latency_ms === 'number';
    });
    const pick = onlineSelf.length > 0 ? onlineSelf : filtered.slice(0, 8);
    return new Set(pick.map((s) => s.node_id));
  }, [filtered, selectedIds]);

  const chartSeries = useMemo(
    () => filtered.filter((s) => effectiveSelected.has(s.node_id)),
    [filtered, effectiveSelected]
  );

  const toggle = (id: string) => {
    setSelectedIds((prev) => {
      const base = prev !== null ? new Set(prev) : new Set(effectiveSelected);
      if (base.has(id)) base.delete(id);
      else base.add(id);
      return base;
    });
  };

  const drillRecords = probePoll.data?.records || [];
  const drillSummary = useMemo(() => {
    let onlineCount = 0;
    let sumMs = 0;
    let msCount = 0;
    for (const r of drillRecords) {
      if (r.online) {
        onlineCount += 1;
        if (typeof r.latency_ms === 'number' && Number.isFinite(r.latency_ms)) {
          sumMs += r.latency_ms;
          msCount += 1;
        }
      }
    }
    return {
      total: drillRecords.length,
      onlineCount,
      avgMs: msCount > 0 ? sumMs / msCount : null,
    };
  }, [drillRecords]);

  return (
    <div className="space-y-3">
      <div className="ashan-toolbar">
        <div className="ashan-segmented">
          {WINDOWS.map((w) => (
            <button
              key={w.id}
              type="button"
              onClick={() => setWindowSel(w.id)}
              className={`ashan-seg-option ${windowSel === w.id ? 'is-active' : ''}`}
            >
              {w.label}
            </button>
          ))}
        </div>
        <select
          value={scope}
          onChange={(e) => setScope(e.target.value as LatencyScope)}
          className="ashan-select w-auto min-w-[110px]"
          aria-label="节点类型过滤"
        >
          {SCOPES.map((s) => (
            <option key={s.id} value={s.id}>{s.label}</option>
          ))}
        </select>
        <input
          value={search}
          onChange={(e) => setSearch(e.target.value)}
          placeholder="搜索节点名/ID"
          className="ashan-input w-48"
        />
        <label className="inline-flex items-center gap-1.5 text-[12.5px] text-slate-700">
          <input type="checkbox" checked={autoRefresh} onChange={(e) => setAutoRefresh(e.target.checked)} className="rounded border-slate-300 text-[#0f172a]" />
          <span>自动刷新 (30s)</span>
        </label>
        <button type="button" onClick={refresh} className="ashan-btn ashan-btn-secondary">
          <RefreshCw className={`w-3.5 h-3.5 ${refreshing ? 'animate-spin' : ''}`} />
          <span>刷新</span>
        </button>
        {lastUpdated && (
          <span className="text-[11px] font-mono tabular-nums text-slate-500 ml-auto">
            {fmtTime(lastUpdated)}
          </span>
        )}
      </div>

      {error && (
        <div className="p-2.5 bg-red-50 border border-red-200 rounded-md text-xs text-red-800 flex items-center justify-between gap-2">
          <span>加载失败：{error}{data ? '（已保留上次数据）' : ''}</span>
          <button type="button" onClick={refresh} className="font-semibold underline shrink-0">重试</button>
        </div>
      )}

      <section className="ashan-card p-3">
        {loading && !data ? (
          <div className="h-[260px] rounded-md bg-slate-50 border border-slate-200 flex items-center justify-center text-xs text-slate-500">
            正在加载延迟曲线...
          </div>
        ) : (
          <LatencyChart series={chartSeries} height={260} />
        )}
      </section>

      <LatencyTable series={filtered} selectedIds={effectiveSelected} onToggle={toggle} onDrillDown={setDrillNode} loading={loading} />

      {drillNode && (
        <section className="ashan-card p-3 space-y-2.5">
          <div className="flex flex-wrap items-center justify-between gap-2">
            <h4 className="text-[14px] font-bold text-[#0f172a]">
              原始探测记录 · {drillNode.name || drillNode.node_id}
            </h4>
            <button type="button" onClick={() => setDrillNode(null)} className="ashan-btn ashan-btn-secondary h-7 px-2.5 text-[11px]">
              收起
            </button>
          </div>
          {probePoll.error && (
            <div className="p-2.5 bg-red-50 border border-red-200 rounded-md text-xs text-red-800 flex items-center justify-between gap-2">
              <span>加载失败：{probePoll.error}</span>
              <button type="button" onClick={probePoll.refresh} className="font-semibold underline shrink-0">重试</button>
            </div>
          )}
          <div className="ashan-table-wrap">
            <table className="ashan-table ashan-table-dense">
              <thead>
                <tr>
                  <th className="w-[156px]">时间</th>
                  <th className="w-[72px]">状态</th>
                  <th className="text-right w-[90px]">延迟 (ms)</th>
                  <th className="w-[140px]">出口 IP</th>
                  <th className="w-[68px]">国家</th>
                  <th className="w-[76px]">送中</th>
                  <th className="w-[140px]">故障类型</th>
                  <th className="min-w-[200px]">状态文本</th>
                </tr>
              </thead>
              <tbody>
                {probePoll.loading && drillRecords.length === 0 ? (
                  <tr><td colSpan={8} className="text-center text-slate-500 py-5">正在加载原始记录...</td></tr>
                ) : drillRecords.length === 0 ? (
                  <tr><td colSpan={8} className="text-center text-slate-500 py-5">暂无原始探测记录</td></tr>
                ) : (
                  drillRecords.map((r, i) => (
                    <tr key={i}>
                      <td className="font-mono tabular-nums text-[12px] text-slate-600 whitespace-nowrap">{fmtTime(r.tested_at)}</td>
                      <td>
                        <span className={`ashan-badge ${r.online ? 'badge-official' : 'badge-danger'}`}>
                          {r.online ? '在线' : '离线'}
                        </span>
                      </td>
                      <td className="ashan-num">{r.online ? fmtMsPlain(r.latency_ms) : '—'}</td>
                      <td className="font-mono tabular-nums text-[12px]">{r.exit_ip || '—'}</td>
                      <td>
                        <span className="ashan-badge badge-void font-mono">
                          {r.exit_country ? flagOf(r.exit_country) : '—'}
                        </span>
                      </td>
                      <td>
                        <span className={`ashan-badge ${r.china_exit ? 'badge-draft' : 'badge-official'}`}>
                          {r.china_exit ? '送中' : '直通'}
                        </span>
                      </td>
                      <td className="font-mono text-[12px]">{r.fault_type || r.offline_reason || '—'}</td>
                      <td className="text-slate-600">{r.status_text || '—'}</td>
                    </tr>
                  ))
                )}
              </tbody>
              <tfoot>
                <tr>
                  <td>合计 {drillSummary.total} 条</td>
                  <td className="font-mono tabular-nums">在线 {drillSummary.onlineCount}</td>
                  <td className="ashan-num">{drillSummary.avgMs !== null ? fmtMsPlain(drillSummary.avgMs) : '—'}</td>
                  <td colSpan={5} className="text-slate-500 text-[11px] font-mono">均值延迟与在线次数统计</td>
                </tr>
              </tfoot>
            </table>
          </div>
        </section>
      )}
    </div>
  );
};

const OfflineSegment: React.FC = () => {
  const [autoRefresh, setAutoRefresh] = useState(true);
  const { data, error, loading, refreshing, lastUpdated, refresh } = usePolling(
    () => api.getOfflineRate(),
    autoRefresh ? 30 : 0,
    []
  );
  const summaryPoll = usePolling(() => api.getSummary(), autoRefresh ? 30 : 0, []);
  const summaryCounts = summaryPoll.data?.summary;
  const items = useMemo(() => {
    const list = [...(data?.items || [])];
    list.sort((a, b) => (b.offline_rate_30m ?? -1) - (a.offline_rate_30m ?? -1));
    return list;
  }, [data]);
  const removedCount = items.filter((i) => i.group_rule_state === 'removed').length;
  const watchCount = items.filter((i) => i.group_rule_state === 'watch' || i.group_rule_state === 'recovering').length;

  return (
    <div className="space-y-3">
      <div className="ashan-metric-strip justify-between">
        <div className="flex flex-wrap items-center gap-4 text-[12.5px]">
          <span className="font-bold text-[#0f172a]">离线率与分组状态</span>
          <span className="font-mono tabular-nums text-slate-600">
            总计 <b className="text-[#0f172a]">{items.length}</b>
          </span>
          <span className="font-mono tabular-nums text-red-700">
            已剔除 <b>{removedCount}</b>
          </span>
          <span className="font-mono tabular-nums text-amber-700">
            观察/恢复 <b>{watchCount}</b>
          </span>
          {typeof summaryCounts?.near_threshold_nodes === 'number' && (
            <span className="font-mono tabular-nums text-slate-600">
              近阈值 <b className="text-[#0f172a]">{summaryCounts.near_threshold_nodes}</b>
            </span>
          )}
          {ruleSummaryText(data?.rule) && (
            <span className="text-[11px] font-mono text-slate-500">{ruleSummaryText(data?.rule)}</span>
          )}
        </div>
        <div className="flex items-center gap-2">
          {lastUpdated && (
            <span className="text-[11px] font-mono tabular-nums text-slate-500">{fmtTime(lastUpdated)}</span>
          )}
          <label className="inline-flex items-center gap-1.5 text-[12.5px] text-slate-700">
            <input type="checkbox" checked={autoRefresh} onChange={(e) => setAutoRefresh(e.target.checked)} className="rounded border-slate-300 text-[#0f172a]" />
            <span>自动刷新 (30s)</span>
          </label>
          <button type="button" onClick={refresh} className="ashan-btn ashan-btn-secondary">
            <RefreshCw className={`w-3.5 h-3.5 ${refreshing ? 'animate-spin' : ''}`} />
            <span>刷新</span>
          </button>
        </div>
      </div>

      {error && (
        <div className="p-2.5 bg-red-50 border border-red-200 rounded-md text-xs text-red-800 flex items-center justify-between gap-2">
          <span>加载失败：{error}{data ? '（已保留上次数据）' : ''}</span>
          <button type="button" onClick={refresh} className="font-semibold underline shrink-0">重试</button>
        </div>
      )}

      <div className="ashan-table-wrap">
        <table className="ashan-table">
          <thead>
            <tr>
              <th className="min-w-[220px]">节点</th>
              <th className="w-[180px]">30 分钟离线率</th>
              <th className="w-[110px]">规则状态</th>
              <th className="w-[180px]">当前分组</th>
              <th className="w-[164px]">剔除时间</th>
            </tr>
          </thead>
          <tbody>
            {loading && items.length === 0 ? (
              <tr><td colSpan={5} className="text-center text-slate-500 py-6">正在加载离线率状态...</td></tr>
            ) : items.length === 0 ? (
              <tr><td colSpan={5} className="text-center text-slate-500 py-6">暂无离线率数据</td></tr>
            ) : (
              items.map((i) => (
                <tr key={i.node_id}>
                  <td>
                    <div className="font-semibold text-[#0f172a]">{i.name || i.node_id}</div>
                    <div className="text-[11px] text-slate-500 font-mono">
                      {i.node_type || '—'} · {i.is_self === false ? '外部' : '自建'}
                    </div>
                  </td>
                  <td>
                    <OfflineRateBadge
                      rate={i.offline_rate_30m}
                      state={i.group_rule_state}
                      isSelf={i.is_self}
                      rule={data?.rule}
                      sampleCount={i.sample_count_30m}
                      offlineCount={i.offline_count_30m}
                    />
                  </td>
                  <td>{groupRuleLabel(i.group_rule_state)}</td>
                  <td className="font-mono text-slate-700">{i.current_group || '—'}</td>
                  <td className="font-mono tabular-nums text-[12px] text-slate-600 whitespace-nowrap">{fmtTime(i.removed_at)}</td>
                </tr>
              ))
            )}
          </tbody>
          <tfoot>
            <tr>
              <td>合计 {items.length} 节点</td>
              <td className="font-mono tabular-nums">已剔除 {removedCount}</td>
              <td className="font-mono tabular-nums">观察 {watchCount}</td>
              <td colSpan={2} className="text-slate-500 text-[11px] font-mono">
                {typeof summaryCounts?.removed_by_offline_rate_nodes === 'number'
                  ? `全局汇总已剔除 ${summaryCounts.removed_by_offline_rate_nodes}`
                  : '只读后端判定状态'}
              </td>
            </tr>
          </tfoot>
        </table>
      </div>
    </div>
  );
};

export const RecordsWorkspace: React.FC = () => {
  const [segment, setSegment] = useState<Segment>('latency');
  const [selectedResi, setSelectedResi] = useState<ResidentialRecord | null>(null);

  return (
    <div className="space-y-3">
      <div className="ashan-toolbar">
        <div className="ashan-segmented">
          {SEGMENTS.map((s) => {
            const Icon = s.icon;
            const active = segment === s.id;
            return (
              <button
                key={s.id}
                type="button"
                onClick={() => { setSegment(s.id); if (s.id !== 'residential') setSelectedResi(null); }}
                className={`ashan-seg-option ${active ? 'is-active' : ''}`}
              >
                <Icon className="w-3.5 h-3.5" />
                <span>{s.label}</span>
              </button>
            );
          })}
        </div>
      </div>

      {segment === 'latency' && <LatencySegment />}
      {segment === 'residential' &&
        (selectedResi ? (
          <ResidentialDetailView record={selectedResi} onBack={() => setSelectedResi(null)} />
        ) : (
          <ResidentialRecords onSelect={setSelectedResi} />
        ))}
      {segment === 'offline' && <OfflineSegment />}
      {segment === 'changes' && <GroupChangeLog />}
    </div>
  );
};
