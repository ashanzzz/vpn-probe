import React from 'react';
import type { NodeLatencySeries } from '../types';
import { fmtMsPlain, fmtPct, fmtTime } from './records/format';

interface LatencyTableProps {
  series: NodeLatencySeries[];
  selectedIds: Set<string>;
  onToggle: (id: string) => void;
  onDrillDown?: (s: NodeLatencySeries) => void;
  loading?: boolean;
}

function lastPoint(s: NodeLatencySeries) {
  const pts = s.points || [];
  return pts.length ? pts[pts.length - 1] : null;
}

export const LatencyTable: React.FC<LatencyTableProps> = ({ series, selectedIds, onToggle, onDrillDown, loading }) => {
  if (loading && series.length === 0) {
    return (
      <div className="space-y-2 animate-pulse">
        {[0, 1, 2, 3].map((i) => (
          <div key={i} className="h-9 rounded bg-slate-100" />
        ))}
      </div>
    );
  }
  if (series.length === 0) {
    return <div className="p-6 text-center text-xs text-slate-400">所选范围内暂无延迟数据</div>;
  }
  return (
    <div className="overflow-x-auto">
      <table className="min-w-full divide-y divide-slate-200 text-left text-xs">
        <thead className="bg-slate-50 text-slate-500 uppercase tracking-wider text-2xs font-semibold">
          <tr>
            <th className="px-3 py-2">显示</th>
            <th className="px-3 py-2">节点</th>
            <th className="px-3 py-2">当前</th>
            <th className="px-3 py-2">平均</th>
            <th className="px-3 py-2">P50</th>
            <th className="px-3 py-2">P95</th>
            <th className="px-3 py-2">最大</th>
            <th className="px-3 py-2">样本</th>
            <th className="px-3 py-2">在线率</th>
            <th className="px-3 py-2">最近探测</th>
          </tr>
        </thead>
        <tbody className="divide-y divide-slate-100 bg-white">
          {series.map((s) => {
            const last = lastPoint(s);
            const online = last ? last.online !== false && typeof last.latency_ms === 'number' : false;
            const st = s.stats || {};
            const checked = selectedIds.has(s.node_id);
            return (
              <tr key={s.node_id} className="hover:bg-slate-50 transition">
                <td className="px-3 py-2">
                  <input
                    type="checkbox"
                    checked={checked}
                    onChange={() => onToggle(s.node_id)}
                    className="rounded border-slate-300 text-blue-600 focus:ring-blue-500"
                    aria-label={`在曲线中显示 ${s.name}`}
                  />
                </td>
                <td className="px-3 py-2">
                  <button
                    type="button"
                    onClick={() => onDrillDown && onDrillDown(s)}
                    className="font-semibold text-slate-900 hover:text-blue-700 text-left"
                  >
                    {s.name || s.node_id}
                  </button>
                  <div className="text-2xs text-slate-400 font-mono mt-0.5 flex items-center gap-1.5">
                    <span>{s.node_type || '—'}</span>
                    <span className={s.is_self === false ? 'text-slate-500' : 'text-emerald-700'}>
                      {s.is_self === false ? '外部' : '自建'}
                    </span>
                    <span className={online ? 'text-emerald-700' : 'text-red-700'}>{online ? '在线' : '离线'}</span>
                  </div>
                </td>
                <td className="px-3 py-2 font-mono">{online ? `${fmtMsPlain(last?.latency_ms)} ms` : '—'}</td>
                <td className="px-3 py-2 font-mono">{fmtMsPlain(st.avg_ms)}</td>
                <td className="px-3 py-2 font-mono">{fmtMsPlain(st.p50_ms)}</td>
                <td className="px-3 py-2 font-mono">{fmtMsPlain(st.p95_ms)}</td>
                <td className="px-3 py-2 font-mono">{fmtMsPlain(st.max_ms)}</td>
                <td className="px-3 py-2 font-mono">
                  {typeof st.sample_count === 'number' ? `${st.online_count ?? '—'}/${st.sample_count}` : '—'}
                </td>
                <td className="px-3 py-2 font-mono">{fmtPct(st.online_rate)}</td>
                <td className="px-3 py-2 font-mono text-slate-500">{fmtTime(s.last_checked)}</td>
              </tr>
            );
          })}
        </tbody>
      </table>
    </div>
  );
};
