import React, { useCallback, useEffect, useRef, useState } from 'react';
import { Download, RefreshCw } from 'lucide-react';
import { api } from '../api/client';
import type { GroupChangeItem } from '../types';
import { GROUP_CHANGE_REASON_LABELS, evidenceSummary, fmtTime, groupRuleLabel, reasonLabel } from './records/format';

const PAGE_SIZE = 50;

function toCsv(items: GroupChangeItem[]): string {
  const header = ['id', 'changed_at', 'node_id', 'name', 'is_self', 'from_state', 'to_state', 'from_group', 'to_group', 'reason', 'actor', 'chain_id', 'evidence'];
  const esc = (v: unknown) => {
    const s = v === undefined || v === null ? '' : typeof v === 'object' ? JSON.stringify(v) : String(v);
    return `"${s.replace(/"/g, '""')}"`;
  };
  const rows = items.map((i) => header.map((h) => esc((i as unknown as Record<string, unknown>)[h])).join(','));
  return [header.join(','), ...rows].join('\n');
}

function download(filename: string, content: string, type: string) {
  const blob = new Blob([content], { type });
  const url = URL.createObjectURL(blob);
  const a = document.createElement('a');
  a.href = url;
  a.download = filename;
  a.click();
  URL.revokeObjectURL(url);
}

export const GroupChangeLog: React.FC = () => {
  const [items, setItems] = useState<GroupChangeItem[]>([]);
  const [nextCursor, setNextCursor] = useState<string | null>(null);
  const [error, setError] = useState<string | null>(null);
  const [loading, setLoading] = useState(true);
  const [loadingMore, setLoadingMore] = useState(false);
  const [nodeId, setNodeId] = useState('');
  const [reason, setReason] = useState('');
  const [from, setFrom] = useState('');
  const [to, setTo] = useState('');
  const [newCount, setNewCount] = useState(0);
  const knownIdsRef = useRef<Set<string>>(new Set());
  const filterRef = useRef({ nodeId: '', reason: '', from: '', to: '' });

  const fetchPage = useCallback(async (cursor?: string, append = false) => {
    const f = filterRef.current;
    const res = await api.getGroupChanges({
      node_id: f.nodeId || undefined,
      reason: f.reason || undefined,
      from: f.from ? new Date(f.from).toISOString() : undefined,
      to: f.to ? new Date(f.to).toISOString() : undefined,
      limit: PAGE_SIZE,
      cursor: cursor || undefined,
    });
    const page = res.items || [];
    if (append) {
      setItems((prev) => [...prev, ...page]);
    } else {
      setItems(page);
      knownIdsRef.current = new Set(page.map((i) => String(i.id)));
    }
    setNextCursor(res.next_cursor || null);
    return page;
  }, []);

  const reload = useCallback(async () => {
    setLoading(true);
    setError(null);
    try {
      await fetchPage(undefined, false);
      setNewCount(0);
    } catch (e: unknown) {
      setError(e instanceof Error ? e.message : '请求失败');
    } finally {
      setLoading(false);
    }
  }, [fetchPage]);

  useEffect(() => {
    filterRef.current = { nodeId, reason, from, to };
    void reload();
  }, [nodeId, reason, from, to, reload]);

  useEffect(() => {
    const timer = window.setInterval(async () => {
      if (document.visibilityState !== 'visible') return;
      try {
        const f = filterRef.current;
        const res = await api.getGroupChanges({
          node_id: f.nodeId || undefined,
          reason: f.reason || undefined,
          from: f.from ? new Date(f.from).toISOString() : undefined,
          to: f.to ? new Date(f.to).toISOString() : undefined,
          limit: PAGE_SIZE,
        });
        const fresh = (res.items || []).filter((i) => !knownIdsRef.current.has(String(i.id)));
        if (fresh.length > 0) setNewCount(fresh.length);
      } catch {
        // Silent retry next interval
      }
    }, 60_000);
    return () => window.clearInterval(timer);
  }, []);

  const loadMore = async () => {
    if (!nextCursor || loadingMore) return;
    setLoadingMore(true);
    try {
      await fetchPage(nextCursor, true);
    } catch (e: unknown) {
      setError(e instanceof Error ? e.message : '请求失败');
    } finally {
      setLoadingMore(false);
    }
  };

  return (
    <div className="space-y-3">
      <div className="ashan-metric-strip justify-between">
        <div className="flex items-center gap-3">
          <h3 className="text-[14px] font-bold text-[#0f172a]">分组变更日志</h3>
          <span className="text-[11px] font-mono tabular-nums text-slate-500">已加载 {items.length} 条</span>
        </div>
        <div className="flex items-center gap-2">
          <button
            type="button"
            onClick={() => download('group-changes.csv', toCsv(items), 'text/csv')}
            disabled={items.length === 0}
            className="ashan-btn ashan-btn-secondary"
          >
            <Download className="w-3.5 h-3.5" />
            <span>CSV</span>
          </button>
          <button
            type="button"
            onClick={() => download('group-changes.json', JSON.stringify(items, null, 2), 'application/json')}
            disabled={items.length === 0}
            className="ashan-btn ashan-btn-secondary"
          >
            <Download className="w-3.5 h-3.5" />
            <span>JSON</span>
          </button>
          <button
            type="button"
            onClick={() => void reload()}
            className="ashan-btn ashan-btn-secondary"
          >
            <RefreshCw className={`w-3.5 h-3.5 ${loading ? 'animate-spin' : ''}`} />
            <span>刷新</span>
          </button>
        </div>
      </div>

      <div className="ashan-toolbar items-end">
        <label className="text-[11px] font-medium text-slate-600">
          节点 ID/名称
          <input
            value={nodeId}
            onChange={(e) => setNodeId(e.target.value)}
            placeholder="node_id"
            className="mt-1 block ashan-input font-mono w-44"
          />
        </label>
        <label className="text-[11px] font-medium text-slate-600">
          变更原因
          <select
            value={reason}
            onChange={(e) => setReason(e.target.value)}
            className="mt-1 block ashan-select w-44"
          >
            <option value="">全部原因</option>
            {Object.entries(GROUP_CHANGE_REASON_LABELS).map(([k, v]) => (
              <option key={k} value={k}>{v}</option>
            ))}
          </select>
        </label>
        <label className="text-[11px] font-medium text-slate-600">
          起始时间
          <input type="datetime-local" value={from} onChange={(e) => setFrom(e.target.value)} className="mt-1 block ashan-input w-auto font-mono" />
        </label>
        <label className="text-[11px] font-medium text-slate-600">
          结束时间
          <input type="datetime-local" value={to} onChange={(e) => setTo(e.target.value)} className="mt-1 block ashan-input w-auto font-mono" />
        </label>
        {(nodeId || reason || from || to) && (
          <button
            type="button"
            onClick={() => { setNodeId(''); setReason(''); setFrom(''); setTo(''); }}
            className="ashan-btn ashan-btn-ghost"
          >
            清除过滤
          </button>
        )}
      </div>

      {newCount > 0 && (
        <button
          type="button"
          onClick={() => void reload()}
          className="w-full p-2 bg-blue-50 border border-blue-200 rounded-md text-xs text-blue-700 font-semibold"
        >
          有 {newCount} 条新变更，点击刷新查看
        </button>
      )}

      {error && (
        <div className="p-2.5 bg-red-50 border border-red-200 rounded-md text-xs text-red-800 flex items-center justify-between gap-2">
          <span>加载失败：{error}{items.length ? '（已保留上次数据）' : ''}</span>
          <button type="button" onClick={() => void reload()} className="font-semibold underline shrink-0">重试</button>
        </div>
      )}

      <div className="ashan-table-wrap">
        <table className="ashan-table">
          <thead>
            <tr>
              <th className="w-[156px]">时间</th>
              <th className="min-w-[180px]">节点</th>
              <th className="min-w-[180px]">分组变化</th>
              <th className="w-[140px]">原因</th>
              <th className="min-w-[220px]">证据</th>
              <th className="w-[110px]">来源</th>
              <th className="w-[140px]">链</th>
            </tr>
          </thead>
          <tbody>
            {loading && items.length === 0 ? (
              <tr><td colSpan={7} className="text-center text-slate-500 py-6">正在加载变更日志...</td></tr>
            ) : items.length === 0 ? (
              <tr><td colSpan={7} className="text-center text-slate-500 py-6">所选条件下暂无分组变更</td></tr>
            ) : (
              items.map((i) => (
                <tr key={String(i.id)}>
                  <td className="font-mono tabular-nums text-[12px] text-slate-600 whitespace-nowrap">{fmtTime(i.changed_at)}</td>
                  <td>
                    <div className="font-semibold text-[#0f172a]">{i.name || i.node_id}</div>
                    <div className="text-[11px] text-slate-500 font-mono">{i.node_id} · {i.is_self === false ? '外部' : '自建'}</div>
                  </td>
                  <td className="font-mono text-[12px]">
                    <div>{i.from_group || '—'} → <b>{i.to_group || '—'}</b></div>
                    {(i.from_state || i.to_state) && (
                      <div className="text-[11px] text-slate-500 font-sans">{groupRuleLabel(i.from_state)} → {groupRuleLabel(i.to_state)}</div>
                    )}
                  </td>
                  <td>
                    <span className="ashan-badge badge-pending font-mono">
                      {reasonLabel(i.reason)}
                    </span>
                  </td>
                  <td className="text-slate-600 text-[12px]">{evidenceSummary(i.evidence)}</td>
                  <td className="font-mono text-slate-600 text-[12px]">{i.actor || '—'}</td>
                  <td className="font-mono text-slate-600 text-[12px]">
                    {i.chain_id ? (
                      <span title={(i.chain_segments || []).map((s) => `${s.name}: ${s.online ? '在线' : '离线'}`).join(' · ')}>
                        {i.chain_id}
                        {(i.chain_segments || []).length > 0 && (
                          <span className="inline-flex gap-0.5 ml-1.5 align-middle">
                            {(i.chain_segments || []).map((s, idx) => (
                              <span key={idx} className={`w-1.5 h-1.5 rounded-full ${s.online ? 'bg-emerald-600' : 'bg-red-600'}`} />
                            ))}
                          </span>
                        )}
                      </span>
                    ) : '—'}
                  </td>
                </tr>
              ))
            )}
          </tbody>
          <tfoot>
            <tr>
              <td className="font-mono tabular-nums">共 {items.length} 条</td>
              <td colSpan={6} className="text-slate-500 text-[11px] font-mono">
                {nextCursor ? '存在更多历史游标记录' : '已展示当前过滤全部记录'}
              </td>
            </tr>
          </tfoot>
        </table>
      </div>

      {nextCursor && (
        <div className="text-center">
          <button
            type="button"
            onClick={() => void loadMore()}
            disabled={loadingMore}
            className="ashan-btn ashan-btn-secondary"
          >
            {loadingMore ? '加载中...' : '加载更多'}
          </button>
        </div>
      )}
    </div>
  );
};
