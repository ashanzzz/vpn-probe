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
    <div className="space-y-4">
      <div className="flex flex-wrap items-center justify-between gap-2">
        <button
          type="button"
          onClick={onBack}
          className="inline-flex items-center px-2.5 py-1.5 text-xs font-medium rounded-lg text-slate-700 bg-white border border-slate-300 hover:bg-slate-50"
        >
          <ArrowLeft className="w-3.5 h-3.5 mr-1" />
          返回家宽列表
        </button>
        <div className="flex items-center gap-2">
          <span className="font-bold text-sm text-slate-900">{detail.name || detail.node_id}</span>
          <OfflineRateBadge rate={detail.offline_rate_30m} state={detail.group_rule_state} isSelf={detail.is_self} rule={rule} showBar={false} />
          <button
            type="button"
            onClick={() => { detailPoll.refresh(); latencyPoll.refresh(); }}
            className="inline-flex items-center px-2.5 py-1.5 text-xs font-medium rounded-lg text-slate-700 bg-white border border-slate-300 hover:bg-slate-50"
          >
            <RefreshCw className={`w-3.5 h-3.5 mr-1 ${detailPoll.refreshing || latencyPoll.refreshing ? 'animate-spin' : ''}`} />
            刷新
          </button>
        </div>
      </div>

      {(detailPoll.error || latencyPoll.error) && (
        <div className="p-3 bg-red-50 border border-red-200 rounded-lg text-xs text-red-800 flex items-center justify-between gap-2">
          <span>加载失败：{detailPoll.error || latencyPoll.error}（已保留上次成功数据）</span>
          <button type="button" onClick={() => { detailPoll.refresh(); latencyPoll.refresh(); }} className="font-semibold underline shrink-0">重试</button>
        </div>
      )}

      {/* 区块 1：延迟历史 */}
      <section className="bg-white border border-slate-200 rounded-xl p-4 shadow-2xs space-y-3">
        <div className="flex flex-wrap items-center justify-between gap-2">
          <h4 className="text-xs font-bold text-slate-900">延迟历史</h4>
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
        </div>
        <div className="grid grid-cols-2 sm:grid-cols-5 gap-2 text-center">
          {[
            { label: '平均', value: fmtMs(st?.avg_ms) },
            { label: 'P50', value: fmtMs(st?.p50_ms) },
            { label: 'P95', value: fmtMs(st?.p95_ms) },
            { label: '最大', value: fmtMs(st?.max_ms) },
            { label: '样本', value: typeof st?.sample_count === 'number' ? `${st.online_count ?? '—'}/${st.sample_count}` : '—' },
          ].map((c) => (
            <div key={c.label} className="p-2 bg-slate-50 border border-slate-200 rounded-lg">
              <div className="text-2xs text-slate-500">{c.label}</div>
              <div className="font-mono font-bold text-xs text-slate-900 mt-0.5">{c.value}</div>
            </div>
          ))}
        </div>
        <LatencyChart series={series} height={240} emptyText="该家宽在所选窗口内暂无延迟样本" />
      </section>

      {/* 区块 2：离线事件时间线 */}
      <section className="bg-white border border-slate-200 rounded-xl p-4 shadow-2xs space-y-3">
        <h4 className="text-xs font-bold text-slate-900">离线事件时间线</h4>
        {detailPoll.loading && events.length === 0 ? (
          <div className="h-16 rounded bg-slate-100 animate-pulse" />
        ) : events.length === 0 ? (
          <p className="text-xs text-slate-400">暂无离线事件</p>
        ) : (
          <ol className="relative border-l border-slate-200 ml-2 space-y-3">
            {events.map((e, i) => (
              <li key={i} className="pl-4 relative">
                <span className={`absolute -left-[5px] top-1 w-2.5 h-2.5 rounded-full border-2 border-white ${e.ended_at ? 'bg-slate-400' : 'bg-red-500'}`} />
                <div className="text-xs text-slate-800">
                  <span className="font-mono">{fmtTime(e.started_at)}</span>
                  <span className="text-slate-400 mx-1">→</span>
                  <span className="font-mono">{e.ended_at ? fmtTime(e.ended_at) : '仍离线'}</span>
                  <span className="ml-2 text-slate-500">持续 {fmtDuration(e.duration_sec)}</span>
                </div>
                <div className="text-2xs text-slate-500 mt-0.5">
                  {e.fault_type || '—'}{e.status_text ? ` · ${e.status_text}` : ''}
                </div>
                {e.troubleshoot_tip && <div className="text-2xs text-amber-700 mt-0.5">{e.troubleshoot_tip}</div>}
              </li>
            ))}
          </ol>
        )}
      </section>

      {/* 区块 3：出口 IP 变化 */}
      <section className="bg-white border border-slate-200 rounded-xl p-4 shadow-2xs space-y-3">
        <h4 className="text-xs font-bold text-slate-900">出口 IP 变化</h4>
        {detailPoll.loading && ipChanges.length === 0 ? (
          <div className="h-16 rounded bg-slate-100 animate-pulse" />
        ) : ipChanges.length === 0 ? (
          <p className="text-xs text-slate-400">出口 IP 未变化</p>
        ) : (
          <div className="overflow-x-auto">
            <table className="min-w-full divide-y divide-slate-200 text-left text-xs">
              <thead className="bg-slate-50 text-slate-500 uppercase tracking-wider text-2xs font-semibold">
                <tr>
                  <th className="px-3 py-2">时间</th>
                  <th className="px-3 py-2">IP</th>
                  <th className="px-3 py-2">国家/城市/ISP</th>
                  <th className="px-3 py-2">送中</th>
                </tr>
              </thead>
              <tbody className="divide-y divide-slate-100 bg-white font-mono">
                {ipChanges.map((c, i) => (
                  <tr key={i} className="hover:bg-slate-50">
                    <td className="px-3 py-2 text-slate-600">{fmtTime(c.changed_at)}</td>
                    <td className="px-3 py-2">{c.from_ip || '—'} → <b>{c.to_ip || '—'}</b></td>
                    <td className="px-3 py-2">
                      {c.from_country || '—'}/{c.from_city || '—'}/{c.from_isp || '—'} → {c.to_country || '—'}/{c.to_city || '—'}/{c.to_isp || '—'}
                    </td>
                    <td className="px-3 py-2">
                      {c.china_exit_before === undefined && c.china_exit_after === undefined
                        ? '—'
                        : `${c.china_exit_before ? '送中' : '不送中'} → ${c.china_exit_after ? '送中' : '不送中'}`}
                    </td>
                  </tr>
                ))}
              </tbody>
            </table>
          </div>
        )}
      </section>

      {/* 区块 4：分组状态 */}
      <section className="bg-white border border-slate-200 rounded-xl p-4 shadow-2xs space-y-3">
        <h4 className="text-xs font-bold text-slate-900">分组状态</h4>
        <div className="grid grid-cols-2 md:grid-cols-4 gap-2 text-xs">
          <div className="p-2.5 bg-slate-50 border border-slate-200 rounded-lg">
            <div className="text-2xs text-slate-500">当前分组</div>
            <div className="font-mono font-bold mt-0.5">{detail.current_group || '—'}</div>
          </div>
          <div className="p-2.5 bg-slate-50 border border-slate-200 rounded-lg">
            <div className="text-2xs text-slate-500">规则状态</div>
            <div className="mt-1"><OfflineRateBadge rate={detail.offline_rate_30m} state={detail.group_rule_state} isSelf={detail.is_self} rule={rule} /></div>
          </div>
          <div className="p-2.5 bg-slate-50 border border-slate-200 rounded-lg">
            <div className="text-2xs text-slate-500">剔除时间</div>
            <div className="font-mono mt-0.5">{fmtTime(detail.removed_at)}</div>
          </div>
          <div className="p-2.5 bg-slate-50 border border-slate-200 rounded-lg">
            <div className="text-2xs text-slate-500">剔除原因</div>
            <div className="mt-0.5">{detail.removed_reason || '—'}</div>
          </div>
        </div>
        <p className="text-2xs text-slate-500">{ruleSummaryText(rule) || '恢复条件以后端规则下发为准'}</p>
        {history.length > 0 && (
          <div className="overflow-x-auto">
            <table className="min-w-full divide-y divide-slate-200 text-left text-xs">
              <thead className="bg-slate-50 text-slate-500 uppercase tracking-wider text-2xs font-semibold">
                <tr>
                  <th className="px-3 py-2">时间</th>
                  <th className="px-3 py-2">分组变化</th>
                  <th className="px-3 py-2">原因</th>
                  <th className="px-3 py-2">证据</th>
                </tr>
              </thead>
              <tbody className="divide-y divide-slate-100 bg-white">
                {history.map((h) => (
                  <tr key={String(h.id)} className="hover:bg-slate-50">
                    <td className="px-3 py-2 font-mono text-slate-600">{fmtTime(h.changed_at)}</td>
                    <td className="px-3 py-2 font-mono">{h.from_group || '—'} → <b>{h.to_group || '—'}</b></td>
                    <td className="px-3 py-2">{reasonLabel(h.reason)}</td>
                    <td className="px-3 py-2 text-slate-500">{evidenceSummary(h.evidence)}</td>
                  </tr>
                ))}
              </tbody>
            </table>
          </div>
        )}
      </section>
    </div>
  );
};
