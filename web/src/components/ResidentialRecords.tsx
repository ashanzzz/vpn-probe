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
        <span key={i} className={`w-2 h-2 rounded-full ${s.online ? 'bg-emerald-500' : 'bg-red-500'}`} />
      ))}
      <span className="text-2xs text-slate-500">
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
    <div className="space-y-4">
      <div className="flex flex-wrap items-center justify-between gap-2">
        <div>
          <h3 className="text-sm font-bold text-slate-900">家宽记录</h3>
          <p className="text-2xs text-slate-500 mt-0.5">
            {ruleSummaryText(rule) || '离线率规则以后端下发为准'}
            {lastUpdated ? ` · 更新于 ${fmtTime(lastUpdated)}` : ''}
          </p>
        </div>
        <button
          type="button"
          onClick={refresh}
          className="inline-flex items-center px-2.5 py-1.5 text-xs font-medium rounded-lg text-slate-700 bg-white border border-slate-300 hover:bg-slate-50"
        >
          <RefreshCw className={`w-3.5 h-3.5 mr-1 ${refreshing ? 'animate-spin' : ''}`} />
          刷新
        </button>
      </div>

      {error && (
        <div className="p-3 bg-red-50 border border-red-200 rounded-lg text-xs text-red-800 flex items-center justify-between gap-2">
          <span>加载失败：{error}{data ? '（已保留上次成功数据）' : ''}</span>
          <button type="button" onClick={refresh} className="font-semibold underline shrink-0">重试</button>
        </div>
      )}

      {loading && records.length === 0 ? (
        <div className="space-y-3 animate-pulse">
          {[0, 1, 2].map((i) => (
            <div key={i} className="h-24 rounded-xl bg-slate-100" />
          ))}
        </div>
      ) : records.length === 0 ? (
        <div className="p-8 bg-white border border-slate-200 rounded-xl text-center space-y-2">
          <Home className="w-8 h-8 text-slate-400 mx-auto" />
          <p className="text-xs font-semibold text-slate-700">暂无家宽记录</p>
          <p className="text-2xs text-slate-400">可先在「节点与拓扑总览」的家宽池中添加家宽节点，巡检后此处将自动呈现记录。</p>
        </div>
      ) : (
        <div className="space-y-3">
          {records.map((rec) => (
            <button
              key={rec.node_id}
              type="button"
              onClick={() => onSelect(rec)}
              className="w-full text-left bg-white border border-slate-200 rounded-xl p-4 shadow-2xs hover:border-slate-300 transition"
            >
              <div className="flex flex-col lg:flex-row lg:items-center gap-3">
                <div className="flex-1 min-w-0">
                  <div className="flex items-center gap-2 flex-wrap">
                    <span className="text-lg">{flagOf(rec.exit_country || rec.region)}</span>
                    <span className="font-bold text-xs text-slate-900">{rec.name || rec.node_id}</span>
                    <span className="text-2xs font-mono px-1.5 py-0.5 rounded bg-purple-50 text-purple-700 border border-purple-200">
                      {rec.protocol || '家宽'}
                    </span>
                    <span className="text-2xs font-mono px-1.5 py-0.5 rounded bg-emerald-50 text-emerald-700 border border-emerald-200">自建</span>
                    {rec.china_exit ? (
                      <span className="text-2xs font-mono px-1.5 py-0.5 rounded bg-amber-50 text-amber-700 border border-amber-200">送中</span>
                    ) : (
                      <span className="text-2xs font-mono px-1.5 py-0.5 rounded bg-emerald-50 text-emerald-700 border border-emerald-200">不送中</span>
                    )}
                    <span className={`inline-flex items-center gap-1 text-2xs font-mono ${rec.online ? 'text-emerald-700' : 'text-red-700'}`}>
                      <span className={`w-1.5 h-1.5 rounded-full ${rec.online ? 'bg-emerald-500' : 'bg-red-500'}`} />
                      {rec.online ? '在线' : '离线'}
                    </span>
                  </div>
                  <div className="mt-2 grid grid-cols-2 md:grid-cols-4 gap-2 text-2xs text-slate-600 font-mono">
                    <span>当前延迟：<b className="text-slate-900">{rec.online ? fmtMs(rec.latency_ms) : '—'}</b></span>
                    <span>出口：<b className="text-slate-900">{rec.exit_ip || '—'}</b></span>
                    <span>{rec.exit_city || '—'}{rec.exit_country ? `, ${rec.exit_country}` : ''} · {rec.exit_isp || '—'} · {rec.exit_ip_type || '—'}</span>
                    <span>分组：<b className="text-slate-900">{rec.current_group || '—'}</b></span>
                    <span>最近离线：{fmtTime(rec.last_offline_at)}</span>
                    <span>最近恢复：{fmtTime(rec.last_recovered_at)}</span>
                    <span>
                      连续{rec.current_streak_state === 'offline' ? '离线' : '在线'}：{fmtDuration(rec.current_streak_sec)}
                    </span>
                    <span>挂载：{rec.relay_name || '—'}</span>
                  </div>
                  <div className="mt-1.5 flex items-center gap-3 text-2xs text-slate-500">
                    {chainDots(rec)}
                    {rec.removed_at && <span>剔除于 {fmtTime(rec.removed_at)}{rec.removed_reason ? `（${rec.removed_reason}）` : ''}</span>}
                  </div>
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
                    <div className="text-2xs text-slate-400 mb-1">近 6 小时延迟</div>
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
