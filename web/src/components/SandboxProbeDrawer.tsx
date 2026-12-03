import React, { useState } from 'react';
import {
  Terminal,
  Play,
  CheckCircle2,
  Loader2,
  X,
} from 'lucide-react';
import { api } from '../api/client';
import { fmtMsPlain } from './records/format';
import { NodeProbeResult } from '../types';
import { useFeedback } from '../context/FeedbackContext';

interface SandboxProbeDrawerProps {
  open: boolean;
  onClose: () => void;
}

export const SandboxProbeDrawer: React.FC<SandboxProbeDrawerProps> = ({ open, onClose }) => {
  const { pushActivity } = useFeedback();
  const [linksText, setLinksText] = useState('');
  const [isSelf, setIsSelf] = useState(true);
  const [syncSubStore, setSyncSubStore] = useState(false);
  const [checkSplit, setCheckSplit] = useState(true);
  const [timeoutSec, setTimeoutSec] = useState(8);
  const [loading, setLoading] = useState(false);
  const [results, setResults] = useState<{
    total: number;
    online: number;
    offline: number;
    china_exit: number;
    clean_exit: number;
    substore_synced: boolean;
    results: NodeProbeResult[];
  } | null>(null);

  if (!open) return null;

  const handleRunProbe = async () => {
    const links = linksText
      .split('\n')
      .map((l) => l.trim())
      .filter(Boolean);

    if (links.length === 0) {
      pushActivity({
        level: 'warn',
        source: '沙箱探针',
        title: '请输入至少一条代理链接后再测试',
      });
      return;
    }

    setLoading(true);
    try {
      const resp = await api.probeBatch(links, isSelf, syncSubStore, checkSplit, timeoutSec);
      setResults(resp);
      pushActivity({
        level: 'success',
        source: '沙箱探针',
        title: `批量沙箱测试完成（${resp.online}/${resp.total} 在线）`,
        detail: `不送中 ${resp.clean_exit} · 送中 ${resp.china_exit}`,
      });
    } catch (err: any) {
      pushActivity({
        level: 'error',
        source: '沙箱探针',
        title: '沙箱批量测试失败',
        detail: err.message || '执行超时或服务错误',
      });
    } finally {
      setLoading(false);
    }
  };

  return (
    <div className="fixed inset-0 z-50 flex justify-end">
      <div className="fixed inset-0 bg-slate-900/25" onClick={onClose} />
      <div className="relative bg-white w-full max-w-3xl h-full shadow-2xl border-l border-slate-200 flex flex-col z-10">
        <div className="h-12 px-4 border-b border-slate-200 flex items-center justify-between bg-white shrink-0">
          <div className="flex items-center space-x-2">
            <Terminal className="w-4 h-4 text-[#0f172a]" />
            <h3 className="text-[14px] font-bold text-[#0f172a]">临时沙箱批量测链接</h3>
            <span className="ashan-badge badge-void font-mono">sing-box 隔离探针</span>
          </div>
          <button
            type="button"
            onClick={onClose}
            className="p-1.5 text-slate-500 hover:text-[#0f172a] hover:bg-slate-100 rounded-md transition"
            aria-label="关闭"
          >
            <X className="w-4 h-4" />
          </button>
        </div>

        <div className="flex-1 overflow-y-auto p-4 space-y-3">
          <textarea
            rows={5}
            value={linksText}
            onChange={(e) => setLinksText(e.target.value)}
            placeholder="每行输入一条节点链接（vless://, trojan://, ss://, socks5:// ...）"
            className="ashan-input h-auto py-2.5 font-mono text-xs bg-slate-50"
          />

          <div className="ashan-toolbar justify-between">
            <div className="flex flex-wrap items-center gap-3 text-[12.5px]">
              <label className="flex items-center space-x-1.5 cursor-pointer">
                <input
                  type="checkbox"
                  checked={isSelf}
                  onChange={(e) => setIsSelf(e.target.checked)}
                  className="rounded border-slate-300 text-[#0f172a]"
                />
                <span>自有节点 (is_self)</span>
              </label>

              <label className="flex items-center space-x-1.5 cursor-pointer">
                <input
                  type="checkbox"
                  checked={syncSubStore}
                  onChange={(e) => setSyncSubStore(e.target.checked)}
                  className="rounded border-slate-300 text-[#0f172a]"
                />
                <span>同步到 Sub-Store</span>
              </label>

              <label className="flex items-center space-x-1.5 cursor-pointer">
                <input
                  type="checkbox"
                  checked={checkSplit}
                  onChange={(e) => setCheckSplit(e.target.checked)}
                  className="rounded border-slate-300 text-[#0f172a]"
                />
                <span>检测 GPT/Claude/Gemini/YT</span>
              </label>

              <select
                value={timeoutSec}
                onChange={(e) => setTimeoutSec(Number(e.target.value))}
                className="ashan-select w-auto font-mono tabular-nums"
              >
                <option value={5}>5s 超时</option>
                <option value={8}>8s 超时</option>
                <option value={15}>15s 超时</option>
                <option value={30}>30s 超时</option>
              </select>
            </div>

            <button
              type="button"
              onClick={handleRunProbe}
              disabled={loading}
              className="ashan-btn ashan-btn-primary"
            >
              {loading ? (
                <>
                  <Loader2 className="w-3.5 h-3.5 animate-spin" />
                  <span>探测中...</span>
                </>
              ) : (
                <>
                  <Play className="w-3.5 h-3.5" />
                  <span>开始沙箱探测</span>
                </>
              )}
            </button>
          </div>

          {results && (
            <div className="space-y-2.5">
              <div className="ashan-metric-strip justify-between font-mono tabular-nums text-xs">
                <div className="flex items-center gap-4">
                  <span className="font-bold text-[#0f172a]">总计 {results.total}</span>
                  <span className="font-bold text-emerald-700">在线 {results.online}</span>
                  <span className="font-bold text-red-700">离线 {results.offline}</span>
                  <span className="font-bold text-amber-700">送中 {results.china_exit}</span>
                </div>
                {results.substore_synced && (
                  <span className="inline-flex items-center text-emerald-700 font-semibold">
                    <CheckCircle2 className="w-3.5 h-3.5 mr-1" />
                    已同步 Sub-Store
                  </span>
                )}
              </div>

              <div className="ashan-table-wrap">
                <table className="ashan-table ashan-table-dense">
                  <thead>
                    <tr>
                      <th className="min-w-[180px]">节点</th>
                      <th className="text-right w-[90px]">延迟 (ms)</th>
                      <th className="w-[100px]">出口</th>
                      <th className="w-[110px]">分组</th>
                      <th className="min-w-[200px]">分流</th>
                    </tr>
                  </thead>
                  <tbody>
                    {(results.results || []).length === 0 ? (
                      <tr>
                        <td colSpan={5} className="text-center text-slate-500 py-5">暂无结果</td>
                      </tr>
                    ) : (
                      results.results?.map((res, idx) => (
                        <tr key={idx}>
                          <td className="font-semibold text-[#0f172a]">{res.name}</td>
                          <td className="ashan-num">
                            {res.online ? (
                              <span className="text-emerald-700 font-bold">{res.latency_ms}</span>
                            ) : (
                              <span className="text-red-700 font-sans">超时</span>
                            )}
                          </td>
                          <td className="text-xs">
                            {res.online
                              ? `${res.china_exit ? '送中' : '纯净'} (${res.exit_country || '—'})`
                              : '—'}
                          </td>
                          <td>{res.category || '—'}</td>
                          <td>
                            <div className="flex items-center gap-1 text-[11px] font-mono">
                              {(['chatgpt', 'claude', 'gemini', 'youtube', 'baidu'] as const).map((srv) => {
                                const val = res.split?.[srv];
                                const isOk = typeof val === 'string' && (val.includes('ok') || val.includes('200') || !val.includes('fail'));
                                return (
                                  <span
                                    key={srv}
                                    className={`px-1.5 py-0.5 rounded border ${
                                      val
                                        ? isOk
                                          ? 'bg-emerald-50 text-emerald-700 border-emerald-200'
                                          : 'bg-red-50 text-red-700 border-red-200'
                                        : 'bg-slate-100 text-slate-500 border-slate-200'
                                    }`}
                                  >
                                    {srv === 'youtube' ? 'YT' : srv === 'baidu' ? '百度' : srv}
                                  </span>
                                );
                              })}
                            </div>
                          </td>
                        </tr>
                      ))
                    )}
                  </tbody>
                  <tfoot>
                    <tr>
                      <td>
                        合计 {results.total} 条 · 在线 {results.online}
                      </td>
                      <td className="ashan-num">
                        {(() => {
                          const onlineRtts = (results.results || [])
                            .filter((r) => r.online && typeof r.latency_ms === 'number')
                            .map((r) => r.latency_ms);
                          if (onlineRtts.length === 0) return '—';
                          const avg = onlineRtts.reduce((a, b) => a + b, 0) / onlineRtts.length;
                          return `均值 ${fmtMsPlain(avg)}`;
                        })()}
                      </td>
                      <td>送中 {results.china_exit}</td>
                      <td>纯净 {results.clean_exit}</td>
                      <td className="text-slate-500 text-[11px] font-mono">单次沙箱验证结果</td>
                    </tr>
                  </tfoot>
                </table>
              </div>
            </div>
          )}
        </div>
      </div>
    </div>
  );
};
