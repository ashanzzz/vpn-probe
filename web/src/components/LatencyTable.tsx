import React, { useMemo } from 'react';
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
  const summary = useMemo(() => {
    let onlineCount = 0;
    let avgSum = 0;
    let avgN = 0;
    let totalSamples = 0;
    let totalOnlineSamples = 0;
    let maxPeak: number | null = null;
    for (const s of series) {
      const last = lastPoint(s);
      const isOn = last ? last.online !== false && typeof last.latency_ms === 'number' : false;
      if (isOn) onlineCount += 1;
      const st = s.stats || {};
      if (typeof st.avg_ms === 'number' && Number.isFinite(st.avg_ms)) {
        avgSum += st.avg_ms;
        avgN += 1;
      }
      if (typeof st.max_ms === 'number' && Number.isFinite(st.max_ms)) {
        maxPeak = maxPeak === null ? st.max_ms : Math.max(maxPeak, st.max_ms);
      }
      if (typeof st.sample_count === 'number') totalSamples += st.sample_count;
      if (typeof st.online_count === 'number') totalOnlineSamples += st.online_count;
    }
    return {
      total: series.length,
      onlineCount,
      meanAvg: avgN > 0 ? avgSum / avgN : null,
      maxPeak,
      totalSamples,
      totalOnlineSamples,
      overallOnlineRate: totalSamples > 0 ? totalOnlineSamples / totalSamples : null,
    };
  }, [series]);

  return (
    <div className="ashan-table-wrap">
      <table className="ashan-table ashan-table-dense">
        <thead>
          <tr>
            <th className="w-11 text-center">显示</th>
            <th className="min-w-[220px]">节点</th>
            <th className="text-right">当前 (ms)</th>
            <th className="text-right">平均 (ms)</th>
            <th className="text-right">P50 (ms)</th>
            <th className="text-right">P95 (ms)</th>
            <th className="text-right">最大 (ms)</th>
            <th className="text-right">样本</th>
            <th className="text-right">在线率</th>
            <th className="w-[156px]">最近探测</th>
          </tr>
        </thead>
        <tbody>
          {loading && series.length === 0 ? (
            <tr>
              <td colSpan={10} className="text-center text-slate-500 py-6">
                正在加载延迟数据...
              </td>
            </tr>
          ) : series.length === 0 ? (
            <tr>
              <td colSpan={10} className="text-center text-slate-500 py-6">
                所选范围内暂无延迟数据
              </td>
            </tr>
          ) : (
            series.map((s) => {
              const last = lastPoint(s);
              const online = last ? last.online !== false && typeof last.latency_ms === 'number' : false;
              const st = s.stats || {};
              const checked = selectedIds.has(s.node_id);
              return (
                <tr key={s.node_id}>
                  <td className="text-center">
                    <input
                      type="checkbox"
                      checked={checked}
                      onChange={() => onToggle(s.node_id)}
                      className="rounded border-slate-300 text-[#0f172a] focus:ring-blue-600"
                      aria-label={`在曲线中显示 ${s.name}`}
                    />
                  </td>
                  <td>
                    <button
                      type="button"
                      onClick={() => onDrillDown && onDrillDown(s)}
                      className="font-semibold text-[#0f172a] hover:text-blue-600 text-left"
                    >
                      {s.name || s.node_id}
                    </button>
                    <div className="text-[11px] text-slate-500 font-mono flex items-center gap-1.5">
                      <span>{s.node_type || '—'}</span>
                      <span>·</span>
                      <span className={s.is_self === false ? 'text-slate-600' : 'text-emerald-700'}>
                        {s.is_self === false ? '外部' : '自建'}
                      </span>
                      <span>·</span>
                      <span className={online ? 'text-emerald-700 font-semibold' : 'text-red-700 font-semibold'}>
                        {online ? '在线' : '离线'}
                      </span>
                    </div>
                  </td>
                  <td className="ashan-num">{online ? fmtMsPlain(last?.latency_ms) : '—'}</td>
                  <td className="ashan-num">{fmtMsPlain(st.avg_ms)}</td>
                  <td className="ashan-num">{fmtMsPlain(st.p50_ms)}</td>
                  <td className="ashan-num">{fmtMsPlain(st.p95_ms)}</td>
                  <td className="ashan-num">{fmtMsPlain(st.max_ms)}</td>
                  <td className="ashan-num">
                    {typeof st.sample_count === 'number' ? `${st.online_count ?? '—'}/${st.sample_count}` : '—'}
                  </td>
                  <td className="ashan-num">{fmtPct(st.online_rate)}</td>
                  <td className="font-mono tabular-nums text-[12px] text-slate-600 whitespace-nowrap">
                    {fmtTime(s.last_checked)}
                  </td>
                </tr>
              );
            })
          )}
        </tbody>
        <tfoot>
          <tr>
            <td className="text-center font-mono tabular-nums">{selectedIds.size}</td>
            <td>
              合计 {summary.total} 节点（在线 {summary.onlineCount}）
            </td>
            <td className="ashan-num">—</td>
            <td className="ashan-num">{summary.meanAvg !== null ? fmtMsPlain(summary.meanAvg) : '—'}</td>
            <td className="ashan-num">—</td>
            <td className="ashan-num">—</td>
            <td className="ashan-num">{summary.maxPeak !== null ? fmtMsPlain(summary.maxPeak) : '—'}</td>
            <td className="ashan-num">
              {summary.totalSamples > 0 ? `${summary.totalOnlineSamples}/${summary.totalSamples}` : '—'}
            </td>
            <td className="ashan-num">{fmtPct(summary.overallOnlineRate)}</td>
            <td className="text-slate-500 text-[11px] font-mono">汇总核对</td>
          </tr>
        </tfoot>
      </table>
    </div>
  );
};
