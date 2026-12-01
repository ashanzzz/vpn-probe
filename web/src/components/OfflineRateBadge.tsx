import React from 'react';
import type { GroupRuleState, OfflineRateRule } from '../types';
import { fmtRate, groupRuleLabel } from './records/format';

interface OfflineRateBadgeProps {
  rate?: number;
  state?: GroupRuleState;
  isSelf?: boolean;
  rule?: OfflineRateRule;
  sampleCount?: number;
  offlineCount?: number;
  showBar?: boolean;
}

function stateStyle(state?: GroupRuleState): string {
  switch (state) {
    case 'removed':
      return 'bg-red-100 text-red-800 border-red-200';
    case 'watch':
      return 'bg-amber-100 text-amber-800 border-amber-200';
    case 'recovering':
      return 'bg-blue-100 text-blue-800 border-blue-200';
    case 'insufficient_data':
      return 'bg-slate-100 text-slate-600 border-slate-200';
    case 'not_applicable':
      return 'bg-slate-100 text-slate-500 border-slate-200';
    default:
      return 'bg-emerald-100 text-emerald-800 border-emerald-200';
  }
}

function barColor(rate: number, rule?: OfflineRateRule): string {
  const remove = typeof rule?.remove_threshold === 'number' ? rule.remove_threshold : 0.7;
  const watch = typeof rule?.watch_threshold === 'number' ? rule.watch_threshold : 0.5;
  if (rate >= remove) return '#cf222e';
  if (rate >= watch) return '#9a6700';
  return '#1a7f37';
}

/** 离线率徽章 + 横向条。阈值文案以后端 rule 为准，不硬编码判定。 */
export const OfflineRateBadge: React.FC<OfflineRateBadgeProps> = ({
  rate,
  state,
  isSelf,
  rule,
  sampleCount,
  offlineCount,
  showBar = true,
}) => {
  if (state === 'not_applicable' || isSelf === false) {
    return (
      <span className="inline-flex items-center px-1.5 py-0.5 rounded text-2xs font-mono bg-slate-100 text-slate-500 border border-slate-200">
        外部节点，不适用
      </span>
    );
  }
  const pct = typeof rate === 'number' && Number.isFinite(rate) ? rate : null;
  return (
    <div className="inline-flex flex-col gap-1 min-w-[96px]">
      <div className="inline-flex items-center gap-1.5">
        <span className="font-mono font-bold text-xs text-slate-900">{pct !== null ? fmtRate(pct) : '—'}</span>
        <span className={`inline-flex items-center px-1.5 py-0.5 rounded text-2xs font-mono border ${stateStyle(state)}`}>
          {groupRuleLabel(state)}
        </span>
      </div>
      {showBar && pct !== null && (
        <div className="h-1.5 w-full rounded bg-slate-100 overflow-hidden" title={`离线率 ${fmtRate(pct)}`}>
          <div
            className="h-full rounded"
            style={{ width: `${Math.min(100, Math.max(0, pct * 100))}%`, backgroundColor: barColor(pct, rule) }}
          />
        </div>
      )}
      {(typeof sampleCount === 'number' || typeof offlineCount === 'number') && (
        <div className="text-2xs text-slate-400 font-mono">
          {typeof offlineCount === 'number' ? `${offlineCount} 离线` : ''}
          {typeof sampleCount === 'number' ? ` / ${sampleCount} 样本` : ''}
        </div>
      )}
    </div>
  );
};
