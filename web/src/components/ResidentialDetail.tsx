import React, { useMemo, useState } from 'react';
import { ArrowLeft, RefreshCw } from 'lucide-react';
import { api } from '../api/client';
import { usePolling } from '../hooks/usePolling';
import type { LatencyWindow, ResidentialDetail as Detail, ResidentialRecord } from '../types';
import { LatencyChart } from './LatencyChart';
import { OfflineRateBadge } from './OfflineRateBadge';
import { evidenceSummary, fmtDuration, fmtMs, fmtTime, reasonLabel, ruleSummaryText } from './records/format';

interface ResidentialDetailProps {
  record: ResidentialRecord;
  onBack: () => void;
}

const WINDOWS: Array<{ id: LatencyWindow; label: string }> = [
  { id: '30m', label: '30 分钟' },
  { id: '6h', label: '6 小时' },
  { id: '24h', label: '24 小时' },
  { id: '7d', label: '7 天' },
];

export const ResidentialDetailView: React.FC<ResidentialDetailProps> = ({ record, onBack }) => {
  const [windowSel, setWindowSel] = useState<LatencyWindow>('6h');

  const detailPoll = usePolling(() => api.getResidentialDetail(record.node_id), 60, [record.node_id]);
  const latencyPoll = usePolling(
    () => api.getLatencySeries({ window: windowSel, node_ids: [record.node_id] }),
    30,
    [record.node_id, windowSel]
  );

  const detail: Detail = useMemo(() => {
    const d = detailPoll.data;
    if (!d) return record;
    const base = d.record || (d as unknown as Detail);
    return {
      ...record,
      ...base,
      offline_events: d.offline_events || base.offline_events || [],
      exit_ip_changes: d.exit_ip_changes || base.exit_ip_changes || [],
      china_exit_changes: d.china_exit_changes || base.china_exit_changes || [],
      group_history: d.group_history || base.group_history || [],
    };
  }, [detailPoll.data, record]);

  const rule = detailPoll.data?.rule;
  const series = latencyPoll.data?.series || [];
  const st = series[0]?.stats;
  const events = detail.offline_events || [];
  const ipChanges = detail.exit_ip_changes || [];
  const history = detail.group_history || [];

  return (
    <div className="space-y-3">
      <div className="ashan-metric-strip justify-between">
        <button type="button" onClick={onBack} className="ashan-btn ashan-btn-secondary">
          <ArrowLeft className="w-3.5 h-3.5" />
          <span>返回家宽列表</span>
        </button>
        <div className="flex items-center gap-2.5">
          <span className="font-bold text-[14px] text-[#0f172a]">{detail.name || detail.node_id}</span>
          <OfflineRateBadge rate={detail.offline_rate_30m} state={detail.group_rule_state} isSelf={detail.is_self} rule={rule} showBar={false} />
          <button
            type="button"
            onClick={() => { detailPoll.refresh(); latencyPoll.refresh(); }}
            className="ashan-btn ashan-btn-secondary"
          >
            <RefreshCw className={`w-3.5 h-3.5 ${detailPoll.refreshing || latencyPoll.refreshing ? 'animate-spin' : ''}`} />
            <span>刷新</span>
          </button>
        </div>
      </div>

      {(detailPoll.error || latencyPoll.error) && (
        <div className="p-2.5 bg-red-50 border border-red-200 rounded-md text-xs text-red-800 flex items-center justify-between gap-2">
          <span>加载失败：{detailPoll.error || latencyPoll.error}（已保留上次数据）</span>
          <button type="button" onClick={() => { detailPoll.refresh(); latencyPoll.refresh(); }} className="font-semibold underline shrink-0">重试</button>
        </div>
      )}

      {/* 区块 1：延迟历史 */}
      <section className="ashan-card p-3.5 space-y-3">
        <div className="flex flex-wrap items-center justify-between gap-2">
          <h4 className="text-[14px] font-bold text-[#0f172a]">延迟历史</h4>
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
        </div>
        <div className="grid grid-cols-2 sm:grid-cols-5 gap-2 text-center">
          {[
            { label: '平均', value: fmtMs(st?.avg_ms) },
            { label: 'P50', value: fmtMs(st?.p50_ms) },
            { label: 'P95', value: fmtMs(st?.p95_ms) },
            { label: '最大', value: fmtMs(st?.max_ms) },
            { label: '样本', value: typeof st?.sample_count === 'number' ? `${st.online_count ?? '—'}/${st.sample_count}` : '—' },
          ].map((c) => (
            <div key={c.label} className="p-2 bg-slate-50 border border-slate-200 rounded-md">
              <div className="text-[11px] text-slate-500">{c.label}</div>
              <div className="font-mono tabular-nums font-bold text-xs text-[#0f172a] mt-0.5">{c.value}</div>
            </div>
          ))}
        </div>
        <LatencyChart series={series} height={240} emptyText="该家宽在所选窗口内暂无延迟样本" />
      </section>

      {/* 区块 2：离线事件时间线 */}
      <section className="ashan-card p-3.5 space-y-2.5">
        <h4 className="text-[14px] font-bold text-[#0f172a]">离线事件时间线</h4>
        {detailPoll.loading && events.length === 0 ? (
          <div className="py-4 text-xs text-slate-500">正在加载离线事件...</div>
        ) : events.length === 0 ? (
          <p className="text-xs text-slate-500">暂无离线事件</p>
        ) : (
          <ol className="relative border-l border-slate-200 ml-2 space-y-2.5">
            {events.map((e, i) => (
              <li key={i} className="pl-4 relative">
                <span className={`absolute -left-[5px] top-1 w-2.5 h-2.5 rounded-full border-2 border-white ${e.ended_at ? 'bg-slate-400' : 'bg-red-600'}`} />
                <div className="text-xs text-slate-800">
                  <span className="font-mono tabular-nums">{fmtTime(e.started_at)}</span>
                  <span className="text-slate-400 mx-1">→</span>
                  <span className="font-mono tabular-nums">{e.ended_at ? fmtTime(e.ended_at) : '仍离线'}</span>
                  <span className="ml-2 text-slate-500 font-mono tabular-nums">持续 {fmtDuration(e.duration_sec)}</span>
                </div>
                <div className="text-[11px] text-slate-600 mt-0.5">
                  {e.fault_type || '—'}{e.status_text ? ` · ${e.status_text}` : ''}
                </div>
                {e.troubleshoot_tip && <div className="text-[11px] text-amber-700 mt-0.5">{e.troubleshoot_tip}</div>}
              </li>
            ))}
          </ol>
        )}
      </section>

      {/* 区块 3：出口 IP 变化 */}
      <section className="ashan-card p-3.5 space-y-2.5">
        <h4 className="text-[14px] font-bold text-[#0f172a]">出口 IP 变化</h4>
        <div className="ashan-table-wrap">
          <table className="ashan-table ashan-table-dense">
            <thead>
              <tr>
                <th className="w-[156px]">时间</th>
                <th className="min-w-[220px]">IP 变更</th>
                <th className="min-w-[240px]">国家/城市/ISP</th>
                <th className="w-[120px]">送中状态</th>
                <th className="w-[90px]">来源</th>
              </tr>
            </thead>
            <tbody>
              {detailPoll.loading && ipChanges.length === 0 ? (
                <tr><td colSpan={5} className="text-center text-slate-500 py-5">正在加载 IP 变更记录...</td></tr>
              ) : ipChanges.length === 0 ? (
                <tr><td colSpan={5} className="text-center text-slate-500 py-5">出口 IP 未变化</td></tr>
              ) : (
                ipChanges.map((c, i) => (
                  <tr key={i}>
                    <td className="font-mono tabular-nums text-[12px] text-slate-600 whitespace-nowrap">{fmtTime(c.changed_at)}</td>
                    <td className="font-mono tabular-nums text-[12px]">{c.from_ip || '—'} → <b>{c.to_ip || '—'}</b></td>
                    <td className="font-mono text-[12px]">
                      {c.from_country || '—'}/{c.from_city || '—'}/{c.from_isp || '—'} → {c.to_country || '—'}/{c.to_city || '—'}/{c.to_isp || '—'}
                    </td>
                    <td className="text-[12px]">
                      {c.china_exit_before === undefined && c.china_exit_after === undefined
                        ? '—'
                        : `${c.china_exit_before ? '送中' : '直通'} → ${c.china_exit_after ? '送中' : '直通'}`}
                    </td>
                    <td className="font-mono text-[11px] text-slate-500">探测</td>
                  </tr>
                ))
              )}
            </tbody>
            <tfoot>
              <tr>
                <td colSpan={5} className="text-slate-500 text-[11px] font-mono">共 {ipChanges.length} 次出口变更</td>
              </tr>
            </tfoot>
          </table>
        </div>
      </section>

      {/* 区块 4：分组状态 */}
      <section className="ashan-card p-3.5 space-y-3">
        <div className="flex flex-wrap items-center justify-between gap-2">
          <h4 className="text-[14px] font-bold text-[#0f172a]">分组状态</h4>
          {ruleSummaryText(rule) && (
            <span className="text-[11px] font-mono text-slate-500">{ruleSummaryText(rule)}</span>
          )}
        </div>
        <div className="grid grid-cols-2 md:grid-cols-4 gap-2 text-xs">
          <div className="p-2.5 bg-slate-50 border border-slate-200 rounded-md">
            <div className="text-[11px] text-slate-500">当前分组</div>
            <div className="font-mono font-bold text-[#0f172a] mt-0.5">{detail.current_group || '—'}</div>
          </div>
          <div className="p-2.5 bg-slate-50 border border-slate-200 rounded-md">
            <div className="text-[11px] text-slate-500">规则状态</div>
            <div className="mt-1"><OfflineRateBadge rate={detail.offline_rate_30m} state={detail.group_rule_state} isSelf={detail.is_self} rule={rule} /></div>
          </div>
          <div className="p-2.5 bg-slate-50 border border-slate-200 rounded-md">
            <div className="text-[11px] text-slate-500">剔除时间</div>
            <div className="font-mono tabular-nums mt-0.5 text-[#0f172a]">{fmtTime(detail.removed_at)}</div>
          </div>
          <div className="p-2.5 bg-slate-50 border border-slate-200 rounded-md">
            <div className="text-[11px] text-slate-500">剔除原因</div>
            <div className="mt-0.5 text-[#0f172a]">{detail.removed_reason || '—'}</div>
          </div>
        </div>
        {history.length > 0 && (
          <div className="ashan-table-wrap">
            <table className="ashan-table ashan-table-dense">
              <thead>
                <tr>
                  <th className="w-[156px]">时间</th>
                  <th className="min-w-[180px]">分组变化</th>
                  <th className="w-[140px]">原因</th>
                  <th className="min-w-[220px]">证据</th>
                  <th className="w-[100px]">来源</th>
                </tr>
              </thead>
              <tbody>
                {history.map((h) => (
                  <tr key={String(h.id)}>
                    <td className="font-mono tabular-nums text-[12px] text-slate-600 whitespace-nowrap">{fmtTime(h.changed_at)}</td>
                    <td className="font-mono text-[12px]">{h.from_group || '—'} → <b>{h.to_group || '—'}</b></td>
                    <td><span className="ashan-badge badge-pending font-mono">{reasonLabel(h.reason)}</span></td>
                    <td className="text-slate-600 text-[12px]">{evidenceSummary(h.evidence)}</td>
                    <td className="font-mono text-[12px] text-slate-500">{h.actor || '—'}</td>
                  </tr>
                ))}
              </tbody>
              <tfoot>
                <tr>
                  <td colSpan={5} className="text-slate-500 text-[11px] font-mono">共 {history.length} 条分组历史</td>
                </tr>
              </tfoot>
            </table>
          </div>
        )}
      </section>
    </div>
  );
};
