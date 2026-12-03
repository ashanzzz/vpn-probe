import React from 'react';
import { Home, RefreshCw } from 'lucide-react';
import { api } from '../api/client';
import { usePolling } from '../hooks/usePolling';
import type { ResidentialRecord } from '../types';
import { OfflineRateBadge } from './OfflineRateBadge';
import { Sparkline } from './Sparkline';
import { fmtDuration, fmtMs, fmtTime, flagOf, ruleSummaryText } from './records/format';

interface ResidentialRecordsProps {
  onSelect: (rec: ResidentialRecord) => void;
  autoRefresh?: boolean;
}

function chainDots(rec: ResidentialRecord) {
  const segs = rec.chain?.segments || [];
  if (segs.length === 0) return null;
  return (
    <span className="inline-flex items-center gap-1" title={segs.map((s) => `${s.name}: ${s.online ? '在线' : '离线'}`).join(' · ')}>
      {segs.map((s, i) => (
        <span key={i} className={`w-2 h-2 rounded-full ${s.online ? 'bg-emerald-600' : 'bg-red-600'}`} />
      ))}
      <span className="text-[11px] text-slate-600">
        {rec.chain?.composite_online === undefined ? '' : rec.chain.composite_online ? '综合在线' : '综合离线'}
      </span>
    </span>
  );
}

export const ResidentialRecords: React.FC<ResidentialRecordsProps> = ({ onSelect, autoRefresh = true }) => {
  const { data, error, loading, refreshing, lastUpdated, refresh } = usePolling(
    () => api.getResidentialRecords(),
    autoRefresh ? 30 : 0,
    []
  );
  const records = data?.records || [];
  const rule = data?.rule;

  return (
    <div className="space-y-3">
      <div className="ashan-metric-strip justify-between">
        <div className="flex flex-wrap items-center gap-3">
          <h3 className="text-[14px] font-bold text-[#0f172a]">家宽记录</h3>
          <span className="text-[11px] font-mono tabular-nums text-slate-600">共 {records.length} 台</span>
          {ruleSummaryText(rule) && (
            <span className="text-[11px] font-mono text-slate-500">{ruleSummaryText(rule)}</span>
          )}
        </div>
        <div className="flex items-center gap-2">
          {lastUpdated && (
            <span className="text-[11px] font-mono tabular-nums text-slate-500">{fmtTime(lastUpdated)}</span>
          )}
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

      {loading && records.length === 0 ? (
        <div className="ashan-card p-6 text-center text-xs text-slate-500">
          正在加载家宽记录...
        </div>
      ) : records.length === 0 ? (
        <div className="p-8 ashan-card text-center space-y-2">
          <Home className="w-7 h-7 text-slate-400 mx-auto" />
          <p className="text-xs font-semibold text-slate-700">暂无家宽记录</p>
        </div>
      ) : (
        <div className="space-y-2.5">
          {records.map((rec) => (
            <button
              key={rec.node_id}
              type="button"
              onClick={() => onSelect(rec)}
              className="w-full text-left ashan-card p-3.5 hover:border-slate-400 transition"
            >
              <div className="flex flex-col lg:flex-row lg:items-center gap-3">
                <div className="flex-1 min-w-0">
                  <div className="flex items-center gap-2 flex-wrap">
                    <span className="ashan-badge badge-void font-mono">{flagOf(rec.exit_country || rec.region)}</span>
                    <span className="font-bold text-[13px] text-[#0f172a]">{rec.name || rec.node_id}</span>
                    <span className="ashan-badge badge-pending font-mono">
                      {rec.protocol || '家宽'}
                    </span>
                    <span className="ashan-badge badge-official">自建</span>
                    <span className={`ashan-badge ${rec.china_exit ? 'badge-draft' : 'badge-official'}`}>
                      {rec.china_exit ? '送中' : '直通'}
                    </span>
                    <span className={`ashan-badge font-mono ${rec.online ? 'badge-official' : 'badge-danger'}`}>
                      <span className={`w-1.5 h-1.5 rounded-full ${rec.online ? 'bg-emerald-600' : 'bg-red-600'}`} />
                      {rec.online ? '在线' : '离线'}
                    </span>
                  </div>
                  <div className="mt-2 grid grid-cols-2 md:grid-cols-4 gap-2 text-[11px] text-slate-600 font-mono tabular-nums">
                    <span>当前延迟：<b className="text-[#0f172a]">{rec.online ? fmtMs(rec.latency_ms) : '—'}</b></span>
                    <span>出口：<b className="text-[#0f172a]">{rec.exit_ip || '—'}</b></span>
                    <span>{rec.exit_city || '—'}{rec.exit_country ? `, ${rec.exit_country}` : ''} · {rec.exit_isp || '—'} · {rec.exit_ip_type || '—'}</span>
                    <span>分组：<b className="text-[#0f172a]">{rec.current_group || '—'}</b></span>
                    <span>最近离线：{fmtTime(rec.last_offline_at)}</span>
                    <span>最近恢复：{fmtTime(rec.last_recovered_at)}</span>
                    <span>
                      连续{rec.current_streak_state === 'offline' ? '离线' : '在线'}：{fmtDuration(rec.current_streak_sec)}
                    </span>
                    <span>挂载：{rec.relay_name || '—'}</span>
                  </div>
                  {(rec.chain?.segments?.length || rec.removed_at) && (
                    <div className="mt-1.5 flex items-center gap-3 text-[11px] text-slate-500 font-mono tabular-nums">
                      {chainDots(rec)}
                      {rec.removed_at && <span>剔除于 {fmtTime(rec.removed_at)}{rec.removed_reason ? `（${rec.removed_reason}）` : ''}</span>}
                    </div>
                  )}
                </div>
                <div className="flex items-center gap-4 shrink-0">
                  <OfflineRateBadge
                    rate={rec.offline_rate_30m}
                    state={rec.group_rule_state}
                    isSelf={rec.is_self}
                    rule={rule}
                    sampleCount={rec.sample_count_30m}
                    offlineCount={rec.offline_count_30m}
                  />
                  <div className="text-right">
                    <div className="text-[11px] text-slate-500 mb-1">近 6 小时延迟</div>
                    <Sparkline points={rec.sparkline} />
                  </div>
                </div>
              </div>
            </button>
          ))}
        </div>
      )}
    </div>
  );
};
