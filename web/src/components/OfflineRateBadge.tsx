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

function stateBadgeClass(state?: GroupRuleState): string {
  switch (state) {
    case 'removed':
      return 'ashan-badge badge-danger';
    case 'watch':
      return 'ashan-badge badge-draft';
    case 'recovering':
      return 'ashan-badge badge-pending';
    case 'insufficient_data':
    case 'not_applicable':
      return 'ashan-badge badge-void';
    default:
      return 'ashan-badge badge-official';
  }
}

function barColor(rate: number, rule?: OfflineRateRule): string {
  const remove = typeof rule?.remove_threshold === 'number' ? rule.remove_threshold : 0.7;
  const watch = typeof rule?.watch_threshold === 'number' ? rule.watch_threshold : 0.5;
  if (rate >= remove) return '#dc2626';
  if (rate >= watch) return '#b45309';
  return '#15803d';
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
      <span className="ashan-badge badge-void font-mono">
        外部节点 · 不适用
      </span>
    );
  }
  const pct = typeof rate === 'number' && Number.isFinite(rate) ? rate : null;
  return (
    <div className="inline-flex flex-col gap-1 min-w-[104px]">
      <div className="inline-flex items-center gap-1.5">
        <span className="font-mono tabular-nums font-bold text-xs text-slate-900">
          {pct !== null ? fmtRate(pct) : '—'}
        </span>
        <span className={`${stateBadgeClass(state)} font-mono`}>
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
        <div className="text-[11px] text-slate-500 font-mono tabular-nums">
          {typeof offlineCount === 'number' ? `${offlineCount} 离线` : ''}
          {typeof sampleCount === 'number' ? ` / ${sampleCount} 样本` : ''}
        </div>
      )}
    </div>
  );
};
