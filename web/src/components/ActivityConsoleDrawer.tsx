import React, { useState, useEffect } from 'react';
import {
  Terminal,
  ChevronUp,
  ChevronDown,
  Trash2,
  ArrowRight,
  RefreshCw,
} from 'lucide-react';
import { api } from '../api/client';
import { ActivityLevel, useFeedback } from '../context/FeedbackContext';

export const ActivityConsoleDrawer: React.FC = () => {
  const {
    logs,
    unreadErrors,
    consoleOpen,
    setConsoleOpen,
    clearLogs,
    navigateTo,
  } = useFeedback();

  const [viewMode, setViewMode] = useState<'station' | 'backend'>('station');
  const [levelFilter, setLevelFilter] = useState<'all' | ActivityLevel>('all');
  const [backendLines, setBackendLines] = useState<string[]>([]);
  const [loadingBackend, setLoadingBackend] = useState(false);

  const latest = logs[0];
  const filteredLogs = logs.filter(
    (l) => levelFilter === 'all' || l.level === levelFilter
  );

  const loadBackendLogs = async () => {
    setLoadingBackend(true);
    try {
      const res = await api.getRecentLogs('runtime', 100);
      setBackendLines(res.lines || []);
    } catch {
      setBackendLines(['[获取后端日志失败，请检查网络连接或鉴权状态]']);
    } finally {
      setLoadingBackend(false);
    }
  };

  useEffect(() => {
    if (consoleOpen && viewMode === 'backend') {
      loadBackendLogs();
    }
  }, [consoleOpen, viewMode]);

  const badgeClass = (lvl: ActivityLevel) => {
    switch (lvl) {
      case 'success':
        return 'ashan-badge badge-official';
      case 'warn':
        return 'ashan-badge badge-draft';
      case 'error':
        return 'ashan-badge badge-danger';
      default:
        return 'ashan-badge badge-pending';
    }
  };

  return (
    <div className="fixed bottom-0 inset-x-0 z-40 bg-white text-slate-900 border-t border-slate-200 shadow-lg">
      {/* Compact Slim Bar */}
      <div
        onClick={() => setConsoleOpen((o) => !o)}
        className="max-w-7xl mx-auto px-4 sm:px-6 lg:px-8 h-9 flex items-center justify-between cursor-pointer select-none hover:bg-slate-50 transition"
      >
        <div className="flex items-center gap-2.5 min-w-0 flex-1">
          <div className="flex items-center gap-1.5 text-xs font-mono font-semibold text-[#0f172a] shrink-0">
            <Terminal className="w-3.5 h-3.5 text-slate-700" />
            <span>台位操作日志</span>
            <span className="text-[11px] px-1.5 py-0.5 rounded bg-slate-100 border border-slate-200 text-slate-600 tabular-nums">
              {logs.length}
            </span>
          </div>

          {unreadErrors > 0 && (
            <span className="ashan-badge badge-danger shrink-0 tabular-nums">
              {unreadErrors} 异常
            </span>
          )}

          {latest ? (
            <div className="flex items-center gap-2 min-w-0 text-[11px] font-mono truncate">
              <span className="text-slate-500 shrink-0 tabular-nums">[{latest.timestamp}]</span>
              <span className={`${badgeClass(latest.level)} shrink-0`}>
                {latest.source}
              </span>
              <span
                className={`truncate ${
                  latest.level === 'error'
                    ? 'text-red-700 font-medium'
                    : latest.level === 'warn'
                    ? 'text-amber-700 font-medium'
                    : 'text-slate-700'
                }`}
              >
                {latest.title}
                {latest.detail ? ` — ${latest.detail}` : ''}
              </span>
            </div>
          ) : (
            <span className="text-[11px] font-mono text-slate-500 truncate">
              等待操作事件 · 测速/巡检/自愈/发布状态实时记录
            </span>
          )}
        </div>

        <div
          className="flex items-center gap-2 shrink-0 ml-3"
          onClick={(e) => e.stopPropagation()}
        >
          {latest?.action && (
            <button
              type="button"
              onClick={() => navigateTo(latest.action!.tab, latest.action!.focusSection)}
              className="ashan-btn ashan-btn-primary h-7 px-2.5 text-[11px]"
            >
              <span>{latest.action.label}</span>
              <ArrowRight className="w-3 h-3" />
            </button>
          )}
          <button
            type="button"
            onClick={() => setConsoleOpen((o) => !o)}
            className="ashan-btn ashan-btn-secondary h-7 px-2.5 text-[11px] font-mono"
          >
            {consoleOpen ? (
              <>
                <span>收起</span>
                <ChevronDown className="w-3.5 h-3.5" />
              </>
            ) : (
              <>
                <span>展开</span>
                <ChevronUp className="w-3.5 h-3.5" />
              </>
            )}
          </button>
        </div>
      </div>

      {/* Expanded Industrial Console Drawer */}
      {consoleOpen && (
        <div className="border-t border-slate-200 bg-[#f8fafc]">
          <div className="max-w-7xl mx-auto px-4 sm:px-6 lg:px-8 py-2 flex flex-wrap items-center justify-between gap-2 border-b border-slate-200 bg-white">
            <div className="ashan-segmented">
              <button
                type="button"
                onClick={() => setViewMode('station')}
                className={`ashan-seg-option ${viewMode === 'station' ? 'is-active' : ''}`}
              >
                前端台位事件流 ({logs.length})
              </button>
              <button
                type="button"
                onClick={() => setViewMode('backend')}
                className={`ashan-seg-option ${viewMode === 'backend' ? 'is-active' : ''}`}
              >
                服务端运行日志
              </button>
            </div>

            <div className="flex items-center gap-1.5 text-[11px]">
              {viewMode === 'station' ? (
                <>
                  {(['all', 'error', 'warn', 'success', 'info'] as const).map((lvl) => (
                    <button
                      key={lvl}
                      type="button"
                      onClick={() => setLevelFilter(lvl)}
                      className={`h-7 px-2 rounded-md font-mono uppercase border text-[11px] font-semibold transition ${
                        levelFilter === lvl
                          ? 'bg-[#0f172a] text-white border-[#0f172a]'
                          : 'bg-white text-slate-600 border-slate-300 hover:text-[#0f172a] hover:bg-slate-50'
                      }`}
                    >
                      {lvl}
                    </button>
                  ))}
                  <button
                    type="button"
                    onClick={clearLogs}
                    className="ashan-btn ashan-btn-secondary h-7 px-2 text-[11px] ml-1 hover:text-red-700"
                  >
                    <Trash2 className="w-3 h-3" />
                    <span>清空</span>
                  </button>
                </>
              ) : (
                <button
                  type="button"
                  onClick={loadBackendLogs}
                  disabled={loadingBackend}
                  className="ashan-btn ashan-btn-secondary h-7 px-2.5 text-[11px]"
                >
                  <RefreshCw className={`w-3 h-3 ${loadingBackend ? 'animate-spin' : ''}`} />
                  <span>刷新后端日志</span>
                </button>
              )}
            </div>
          </div>

          <div className="max-w-7xl mx-auto px-4 sm:px-6 lg:px-8 h-56 overflow-y-auto py-2 font-mono text-xs space-y-1">
            {viewMode === 'station' ? (
              filteredLogs.length === 0 ? (
                <div className="text-slate-500 py-8 text-center text-xs">
                  当前筛选条件下暂无台位操作记录。
                </div>
              ) : (
                filteredLogs.map((entry) => (
                  <div
                    key={entry.id}
                    className="flex items-start justify-between gap-3 py-1 px-2 rounded-md bg-white border border-slate-200/80 hover:border-slate-300"
                  >
                    <div className="flex items-start gap-2 min-w-0">
                      <span className="text-slate-500 shrink-0 tabular-nums text-[11px] mt-0.5">
                        {entry.timestamp}
                      </span>
                      <span className={`${badgeClass(entry.level)} shrink-0`}>
                        {entry.source}
                      </span>
                      <div className="min-w-0 break-all">
                        <span
                          className={
                            entry.level === 'error'
                              ? 'text-red-700 font-semibold'
                              : entry.level === 'warn'
                              ? 'text-amber-700 font-semibold'
                              : entry.level === 'success'
                              ? 'text-emerald-700 font-semibold'
                              : 'text-slate-900 font-semibold'
                          }
                        >
                          {entry.title}
                        </span>
                        {entry.detail && (
                          <span className="text-slate-600 ml-2">{entry.detail}</span>
                        )}
                      </div>
                    </div>
                    {entry.action && (
                      <button
                        type="button"
                        onClick={() => navigateTo(entry.action!.tab, entry.action!.focusSection)}
                        className="ashan-btn ashan-btn-ghost h-6 px-2 text-[11px] shrink-0"
                      >
                        <span>{entry.action.label}</span>
                        <ArrowRight className="w-3 h-3" />
                      </button>
                    )}
                  </div>
                ))
              )
            ) : backendLines.length === 0 ? (
              <div className="text-slate-500 py-8 text-center text-xs">暂无后端日志文件记录。</div>
            ) : (
              backendLines.map((line, idx) => (
                <div
                  key={idx}
                  className={`whitespace-pre-wrap break-all leading-relaxed px-2 py-0.5 rounded text-[11px] ${
                    line.includes('ERROR') || line.includes('FAIL')
                      ? 'bg-red-50/70 text-red-800'
                      : line.includes('WARN')
                      ? 'bg-amber-50/70 text-amber-800'
                      : 'text-slate-700'
                  }`}
                >
                  {line}
                </div>
              ))
            )}
          </div>
        </div>
      )}
    </div>
  );
};
