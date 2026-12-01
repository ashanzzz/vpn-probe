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

  // 60s 自动刷新：有新记录时只提示，不直接打断阅读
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
        /* 静默，下轮重试 */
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
    <div className="space-y-4">
      <div className="flex flex-wrap items-center justify-between gap-2">
        <div>
          <h3 className="text-sm font-bold text-slate-900">分组变更日志</h3>
          <p className="text-2xs text-slate-500 mt-0.5">结构化流水 · 游标分页 · 60 秒自动检查新变更</p>
        </div>
        <div className="flex items-center gap-2">
          <button
            type="button"
            onClick={() => download('group-changes.csv', toCsv(items), 'text/csv')}
            disabled={items.length === 0}
            className="inline-flex items-center px-2.5 py-1.5 text-xs font-medium rounded-lg text-slate-700 bg-white border border-slate-300 hover:bg-slate-50 disabled:opacity-50"
          >
            <Download className="w-3.5 h-3.5 mr-1" /> CSV
          </button>
          <button
            type="button"
            onClick={() => download('group-changes.json', JSON.stringify(items, null, 2), 'application/json')}
            disabled={items.length === 0}
            className="inline-flex items-center px-2.5 py-1.5 text-xs font-medium rounded-lg text-slate-700 bg-white border border-slate-300 hover:bg-slate-50 disabled:opacity-50"
          >
            <Download className="w-3.5 h-3.5 mr-1" /> JSON
          </button>
          <button
            type="button"
            onClick={() => void reload()}
            className="inline-flex items-center px-2.5 py-1.5 text-xs font-medium rounded-lg text-slate-700 bg-white border border-slate-300 hover:bg-slate-50"
          >
            <RefreshCw className={`w-3.5 h-3.5 mr-1 ${loading ? 'animate-spin' : ''}`} /> 刷新
          </button>
        </div>
      </div>

      <div className="bg-white border border-slate-200 rounded-xl p-3 shadow-2xs flex flex-wrap gap-2 items-end">
        <label className="text-2xs text-slate-500">
          节点 ID/名称
          <input
            value={nodeId}
            onChange={(e) => setNodeId(e.target.value)}
            placeholder="node_id"
            className="mt-1 block px-2.5 py-1.5 text-xs border border-slate-300 rounded-lg font-mono w-44"
          />
        </label>
        <label className="text-2xs text-slate-500">
          变更原因
          <select
            value={reason}
            onChange={(e) => setReason(e.target.value)}
            className="mt-1 block px-2.5 py-1.5 text-xs border border-slate-300 rounded-lg bg-white w-44"
          >
            <option value="">全部原因</option>
            {Object.entries(GROUP_CHANGE_REASON_LABELS).map(([k, v]) => (
              <option key={k} value={k}>{v}</option>
            ))}
          </select>
        </label>
        <label className="text-2xs text-slate-500">
          起始时间
          <input type="datetime-local" value={from} onChange={(e) => setFrom(e.target.value)} className="mt-1 block px-2.5 py-1.5 text-xs border border-slate-300 rounded-lg" />
        </label>
        <label className="text-2xs text-slate-500">
          结束时间
          <input type="datetime-local" value={to} onChange={(e) => setTo(e.target.value)} className="mt-1 block px-2.5 py-1.5 text-xs border border-slate-300 rounded-lg" />
        </label>
        {(nodeId || reason || from || to) && (
          <button
            type="button"
            onClick={() => { setNodeId(''); setReason(''); setFrom(''); setTo(''); }}
            className="px-2.5 py-1.5 text-xs text-slate-600 hover:text-slate-900 underline"
          >
            清除过滤
          </button>
        )}
      </div>

      {newCount > 0 && (
        <button
          type="button"
          onClick={() => void reload()}
          className="w-full p-2.5 bg-blue-50 border border-blue-200 rounded-lg text-xs text-blue-800 font-semibold"
        >
          有 {newCount} 条新变更，点击刷新查看
        </button>
      )}

      {error && (
        <div className="p-3 bg-red-50 border border-red-200 rounded-lg text-xs text-red-800 flex items-center justify-between gap-2">
          <span>加载失败：{error}{items.length ? '（已保留上次成功数据）' : ''}</span>
          <button type="button" onClick={() => void reload()} className="font-semibold underline shrink-0">重试</button>
        </div>
      )}

      <div className="bg-white border border-slate-200 rounded-xl overflow-hidden shadow-2xs">
        <div className="overflow-x-auto">
          <table className="min-w-full divide-y divide-slate-200 text-left text-xs">
            <thead className="bg-slate-50 text-slate-500 uppercase tracking-wider text-2xs font-semibold">
              <tr>
                <th className="px-3 py-2">时间</th>
                <th className="px-3 py-2">节点</th>
                <th className="px-3 py-2">分组变化</th>
                <th className="px-3 py-2">原因</th>
                <th className="px-3 py-2">证据</th>
                <th className="px-3 py-2">来源</th>
                <th className="px-3 py-2">链</th>
              </tr>
            </thead>
            <tbody className="divide-y divide-slate-100 bg-white">
              {loading && items.length === 0 ? (
                [0, 1, 2, 3].map((i) => (
                  <tr key={i}><td colSpan={7} className="px-3 py-2"><div className="h-5 rounded bg-slate-100 animate-pulse" /></td></tr>
                ))
              ) : items.length === 0 ? (
                <tr><td colSpan={7} className="px-3 py-8 text-center text-slate-400">所选条件下暂无分组变更</td></tr>
              ) : (
                items.map((i) => (
                  <tr key={String(i.id)} className="hover:bg-slate-50">
                    <td className="px-3 py-2 font-mono text-slate-600 whitespace-nowrap">{fmtTime(i.changed_at)}</td>
                    <td className="px-3 py-2">
                      <div className="font-semibold text-slate-900">{i.name || i.node_id}</div>
                      <div className="text-2xs text-slate-400 font-mono">{i.node_id} · {i.is_self === false ? '外部' : '自建'}</div>
                    </td>
                    <td className="px-3 py-2 font-mono">
                      <div>{i.from_group || '—'} → <b>{i.to_group || '—'}</b></div>
                      {(i.from_state || i.to_state) && (
                        <div className="text-2xs text-slate-400 font-sans">{groupRuleLabel(i.from_state)} → {groupRuleLabel(i.to_state)}</div>
                      )}
                    </td>
                    <td className="px-3 py-2">
                      <span className="inline-flex px-1.5 py-0.5 rounded text-2xs font-mono bg-blue-50 text-blue-700 border border-blue-200">
                        {reasonLabel(i.reason)}
                      </span>
                    </td>
                    <td className="px-3 py-2 text-slate-500">{evidenceSummary(i.evidence)}</td>
                    <td className="px-3 py-2 font-mono text-slate-500">{i.actor || '—'}</td>
                    <td className="px-3 py-2 font-mono text-slate-500">
                      {i.chain_id ? (
                        <span title={(i.chain_segments || []).map((s) => `${s.name}: ${s.online ? '在线' : '离线'}`).join(' · ')}>
                          {i.chain_id}
                          {(i.chain_segments || []).length > 0 && (
                            <span className="inline-flex gap-0.5 ml-1 align-middle">
                              {(i.chain_segments || []).map((s, idx) => (
                                <span key={idx} className={`w-1.5 h-1.5 rounded-full ${s.online ? 'bg-emerald-500' : 'bg-red-500'}`} />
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
          </table>
        </div>
        {nextCursor && (
          <div className="p-3 border-t border-slate-100 text-center">
            <button
              type="button"
              onClick={() => void loadMore()}
              disabled={loadingMore}
              className="px-4 py-1.5 text-xs font-semibold rounded-lg text-blue-700 bg-blue-50 border border-blue-200 hover:bg-blue-100 disabled:opacity-50"
            >
              {loadingMore ? '加载中...' : '加载更多'}
            </button>
          </div>
        )}
      </div>
    </div>
  );
};
