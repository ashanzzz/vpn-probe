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
import { fmtMs, fmtTime, groupRuleLabel, ruleSummaryText } from './records/format';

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
    // 默认显示当前在线自建节点（无在线则显示前 8 个）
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

  return (
    <div className="space-y-4">
      <div className="bg-white border border-slate-200 rounded-xl p-3 shadow-2xs flex flex-wrap items-center gap-2">
        <div className="inline-flex rounded-lg border border-slate-200 bg-slate-50 p-0.5 text-xs">
          {WINDOWS.map((w) => (
            <button
              key={w.id}
              type="button"
              onClick={() => setWindowSel(w.id)}
              className={`px-2.5 py-1 rounded-md font-semibold ${windowSel === w.id ? 'bg-white text-blue-700 shadow-2xs' : 'text-slate-600'}`}
            >
              {w.label}
            </button>
          ))}
        </div>
        <select
          value={scope}
          onChange={(e) => setScope(e.target.value as LatencyScope)}
          className="px-2.5 py-1.5 text-xs border border-slate-300 rounded-lg bg-white"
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
          className="px-2.5 py-1.5 text-xs border border-slate-300 rounded-lg w-48"
        />
        <label className="inline-flex items-center gap-1.5 text-xs text-slate-600">
          <input type="checkbox" checked={autoRefresh} onChange={(e) => setAutoRefresh(e.target.checked)} className="rounded border-slate-300 text-blue-600" />
          自动刷新（30s）
        </label>
        <button
          type="button"
          onClick={refresh}
          className="inline-flex items-center px-2.5 py-1.5 text-xs font-medium rounded-lg text-slate-700 bg-white border border-slate-300 hover:bg-slate-50"
        >
          <RefreshCw className={`w-3.5 h-3.5 mr-1 ${refreshing ? 'animate-spin' : ''}`} /> 刷新
        </button>
        {lastUpdated && <span className="text-2xs text-slate-400">更新于 {fmtTime(lastUpdated)}</span>}
      </div>

      {error && (
        <div className="p-3 bg-red-50 border border-red-200 rounded-lg text-xs text-red-800 flex items-center justify-between gap-2">
          <span>加载失败：{error}{data ? '（已保留上次成功数据）' : ''}</span>
          <button type="button" onClick={refresh} className="font-semibold underline shrink-0">重试</button>
        </div>
      )}

      <section className="bg-white border border-slate-200 rounded-xl p-4 shadow-2xs">
        {loading && !data ? (
          <div className="h-[280px] rounded-lg bg-slate-100 animate-pulse" />
        ) : (
          <LatencyChart series={chartSeries} height={280} />
        )}
        <p className="text-2xs text-slate-400 mt-2">离线时段以断线呈现（不连 0 值）；在下方表格勾选可叠加/隐藏曲线，点击节点名下钻原始记录。</p>
      </section>

      <section className="bg-white border border-slate-200 rounded-xl overflow-hidden shadow-2xs">
        <LatencyTable series={filtered} selectedIds={effectiveSelected} onToggle={toggle} onDrillDown={setDrillNode} loading={loading} />
      </section>

      {drillNode && (
        <section className="bg-white border border-slate-200 rounded-xl p-4 shadow-2xs space-y-3">
          <div className="flex flex-wrap items-center justify-between gap-2">
            <h4 className="text-xs font-bold text-slate-900">原始探测记录 · {drillNode.name || drillNode.node_id}</h4>
            <button type="button" onClick={() => setDrillNode(null)} className="text-xs text-slate-500 hover:text-slate-800 underline">收起</button>
          </div>
          {probePoll.error && (
            <div className="p-2.5 bg-red-50 border border-red-200 rounded-lg text-xs text-red-800 flex items-center justify-between gap-2">
              <span>加载失败：{probePoll.error}</span>
              <button type="button" onClick={probePoll.refresh} className="font-semibold underline shrink-0">重试</button>
            </div>
          )}
          <div className="overflow-x-auto">
            <table className="min-w-full divide-y divide-slate-200 text-left text-xs">
              <thead className="bg-slate-50 text-slate-500 uppercase tracking-wider text-2xs font-semibold">
                <tr>
                  <th className="px-3 py-2">时间</th>
                  <th className="px-3 py-2">状态</th>
                  <th className="px-3 py-2">延迟</th>
                  <th className="px-3 py-2">出口 IP</th>
                  <th className="px-3 py-2">国家</th>
                  <th className="px-3 py-2">送中</th>
                  <th className="px-3 py-2">故障类型</th>
                  <th className="px-3 py-2">状态文本</th>
                </tr>
              </thead>
              <tbody className="divide-y divide-slate-100 bg-white font-mono">
                {probePoll.loading && (probePoll.data?.records || []).length === 0 ? (
                  <tr><td colSpan={8} className="px-3 py-6 text-center text-slate-400 font-sans">正在加载原始记录...</td></tr>
                ) : (probePoll.data?.records || []).length === 0 ? (
                  <tr><td colSpan={8} className="px-3 py-6 text-center text-slate-400 font-sans">暂无原始探测记录</td></tr>
                ) : (
                  (probePoll.data?.records || []).map((r, i) => (
                    <tr key={i} className="hover:bg-slate-50">
                      <td className="px-3 py-2 text-slate-600">{fmtTime(r.tested_at)}</td>
                      <td className="px-3 py-2">{r.online ? <span className="text-emerald-700">在线</span> : <span className="text-red-700">离线</span>}</td>
                      <td className="px-3 py-2">{r.online ? fmtMs(r.latency_ms) : '—'}</td>
                      <td className="px-3 py-2">{r.exit_ip || '—'}</td>
                      <td className="px-3 py-2">{r.exit_country || '—'}</td>
                      <td className="px-3 py-2">{r.china_exit ? '送中' : '不送中'}</td>
                      <td className="px-3 py-2">{r.fault_type || r.offline_reason || '—'}</td>
                      <td className="px-3 py-2 text-slate-500">{r.status_text || '—'}</td>
                    </tr>
                  ))
                )}
              </tbody>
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
  // summary 计数（后端 /api/summary 的离线率附加字段，验收 L3）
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
    <div className="space-y-4">
      <div className="flex flex-wrap items-center justify-between gap-2">
        <div>
          <h3 className="text-sm font-bold text-slate-900">离线率与分组状态</h3>
          <p className="text-2xs text-slate-500 mt-0.5">
            {ruleSummaryText(data?.rule) || '阈值以后端规则下发为准'} · 已剔除 {removedCount} · 观察/恢复中 {watchCount}
            {typeof summaryCounts?.removed_by_offline_rate_nodes === 'number' && ` · 汇总已剔除 ${summaryCounts.removed_by_offline_rate_nodes}`}
            {typeof summaryCounts?.near_threshold_nodes === 'number' && ` · 近阈值 ${summaryCounts.near_threshold_nodes}`}
            {lastUpdated ? ` · 更新于 ${fmtTime(lastUpdated)}` : ''}
          </p>
        </div>
        <div className="flex items-center gap-2">
          <label className="inline-flex items-center gap-1.5 text-xs text-slate-600">
            <input type="checkbox" checked={autoRefresh} onChange={(e) => setAutoRefresh(e.target.checked)} className="rounded border-slate-300 text-blue-600" />
            自动刷新（30s）
          </label>
          <button type="button" onClick={refresh} className="inline-flex items-center px-2.5 py-1.5 text-xs font-medium rounded-lg text-slate-700 bg-white border border-slate-300 hover:bg-slate-50">
            <RefreshCw className={`w-3.5 h-3.5 mr-1 ${refreshing ? 'animate-spin' : ''}`} /> 刷新
          </button>
        </div>
      </div>

      {error && (
        <div className="p-3 bg-red-50 border border-red-200 rounded-lg text-xs text-red-800 flex items-center justify-between gap-2">
          <span>加载失败：{error}{data ? '（已保留上次成功数据）' : ''}</span>
          <button type="button" onClick={refresh} className="font-semibold underline shrink-0">重试</button>
        </div>
      )}

      <div className="bg-white border border-slate-200 rounded-xl overflow-hidden shadow-2xs">
        <div className="overflow-x-auto">
          <table className="min-w-full divide-y divide-slate-200 text-left text-xs">
            <thead className="bg-slate-50 text-slate-500 uppercase tracking-wider text-2xs font-semibold">
              <tr>
                <th className="px-3 py-2">节点</th>
                <th className="px-3 py-2">30 分钟离线率</th>
                <th className="px-3 py-2">规则状态</th>
                <th className="px-3 py-2">当前分组</th>
                <th className="px-3 py-2">剔除时间</th>
              </tr>
            </thead>
            <tbody className="divide-y divide-slate-100 bg-white">
              {loading && items.length === 0 ? (
                [0, 1, 2].map((i) => (
                  <tr key={i}><td colSpan={5} className="px-3 py-2"><div className="h-6 rounded bg-slate-100 animate-pulse" /></td></tr>
                ))
              ) : items.length === 0 ? (
                <tr><td colSpan={5} className="px-3 py-8 text-center text-slate-400">暂无离线率数据</td></tr>
              ) : (
                items.map((i) => (
                  <tr key={i.node_id} className="hover:bg-slate-50">
                    <td className="px-3 py-2">
                      <div className="font-semibold text-slate-900">{i.name || i.node_id}</div>
                      <div className="text-2xs text-slate-400 font-mono">{i.node_type || '—'} · {i.is_self === false ? '外部' : '自建'}</div>
                    </td>
                    <td className="px-3 py-2">
                      <OfflineRateBadge rate={i.offline_rate_30m} state={i.group_rule_state} isSelf={i.is_self} rule={data?.rule} sampleCount={i.sample_count_30m} offlineCount={i.offline_count_30m} />
                    </td>
                    <td className="px-3 py-2">{groupRuleLabel(i.group_rule_state)}</td>
                    <td className="px-3 py-2 font-mono">{i.current_group || '—'}</td>
                    <td className="px-3 py-2 font-mono text-slate-500">{fmtTime(i.removed_at)}</td>
                  </tr>
                ))
              )}
            </tbody>
          </table>
        </div>
      </div>
      <p className="text-2xs text-slate-400">外部导入节点不适用离线率剔除规则；本页仅展示后端判定结果，不做本地判定，也不提供手动剔除/恢复。</p>
    </div>
  );
};

export const RecordsWorkspace: React.FC = () => {
  const [segment, setSegment] = useState<Segment>('latency');
  const [selectedResi, setSelectedResi] = useState<ResidentialRecord | null>(null);

  return (
    <div className="space-y-4">
      <div className="bg-white border border-slate-200 rounded-xl p-3 shadow-2xs">
        <div className="inline-flex flex-wrap rounded-lg border border-slate-200 bg-slate-50 p-0.5 text-xs">
          {SEGMENTS.map((s) => {
            const Icon = s.icon;
            const active = segment === s.id;
            return (
              <button
                key={s.id}
                type="button"
                onClick={() => { setSegment(s.id); if (s.id !== 'residential') setSelectedResi(null); }}
                className={`inline-flex items-center px-3 py-1.5 rounded-md font-semibold transition ${active ? 'bg-white text-blue-700 shadow-2xs' : 'text-slate-600 hover:text-slate-900'}`}
              >
                <Icon className="w-3.5 h-3.5 mr-1.5" />
                {s.label}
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
