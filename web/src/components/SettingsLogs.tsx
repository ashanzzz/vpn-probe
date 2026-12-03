import React, { useState, useEffect } from 'react';
import {
  Settings,
  RotateCw,
  Save,
  CheckCircle2,
  Loader2,
  HardDrive,
  Globe,
  Plus,
  Gauge,
  Activity,
  AlertTriangle,
  FileText,
} from 'lucide-react';
import { api } from '../api/client';
import { SubStoreConfig, CustomRulesData } from '../types';
import { useFeedback } from '../context/FeedbackContext';

interface SettingsLogsProps {
  focusSection?: string | null;
}

export const SettingsLogs: React.FC<SettingsLogsProps> = ({ focusSection }) => {
  const { pushActivity, setConsoleOpen } = useFeedback();

  // Speedtest Source Config
  const [url10m, setUrl10m] = useState('');
  const [url30m, setUrl30m] = useState('');
  const [testingSpeed, setTestingSpeed] = useState(false);
  const [savingSpeed, setSavingSpeed] = useState(false);
  const [speedProbeResults, setSpeedProbeResults] = useState<
    Array<{ slot: string; url: string; ok: boolean; status_code?: number; sampled_bytes?: number; error?: string }>
  >([]);

  // SubStore & Rules
  const [subCfg, setSubCfg] = useState<SubStoreConfig | null>(null);
  const [sysEnv, setSysEnv] = useState<any>(null);
  const [rules, setRules] = useState<CustomRulesData | null>(null);
  const [newDomain, setNewDomain] = useState('');
  const [loading, setLoading] = useState(true);
  const [saving, setSaving] = useState(false);
  const [addingDomain, setAddingDomain] = useState(false);

  // Recent Backend Logs Viewer
  const [logSource, setLogSource] = useState<'runtime' | 'audit'>('runtime');
  const [logLines, setLogLines] = useState<string[]>([]);
  const [loadingLogs, setLoadingLogs] = useState(false);

  const fetchData = async () => {
    setLoading(true);
    try {
      const [cfg, env, rData, spCfg] = await Promise.all([
        api.getSubStoreConfig().catch(() => null),
        api.getSystemEnv().catch(() => null),
        api.getCustomRules().catch(() => null),
        api.getSpeedTestConfig().catch(() => null),
      ]);
      if (cfg) {
        setSubCfg({
          ...cfg,
          password: '',
          token: '',
        });
      }
      if (env) setSysEnv(env);
      if (rData) setRules(rData);
      if (spCfg) {
        setUrl10m(spCfg.self_hosted_url_10m || '');
        setUrl30m(spCfg.self_hosted_url_30m || '');
      }
    } catch (err: any) {
      pushActivity({
        level: 'error',
        source: '设置',
        title: '加载系统设置失败',
        detail: err.message,
      });
    } finally {
      setLoading(false);
    }
  };

  const fetchRecentLogs = async (src: 'runtime' | 'audit' = logSource) => {
    setLoadingLogs(true);
    try {
      const res = await api.getRecentLogs(src, 120);
      setLogLines(res.lines || []);
    } catch (err: any) {
      pushActivity({
        level: 'error',
        source: '日志',
        title: '拉取后端日志失败',
        detail: err.message,
      });
    } finally {
      setLoadingLogs(false);
    }
  };

  useEffect(() => {
    fetchData();
    fetchRecentLogs('runtime');
  }, []);

  const handleTestSpeedEndpoints = async () => {
    if (!url10m.trim() && !url30m.trim()) {
      pushActivity({
        level: 'warn',
        source: '测速设置',
        title: '请先填写至少一个自建测速 URL',
        detail: '例如 https://speedtest.example.com/10m.bin（需免 Basic Auth 访问）',
      });
      return;
    }
    setTestingSpeed(true);
    try {
      const res = await api.testSpeedTestConfig(url10m.trim(), url30m.trim());
      setSpeedProbeResults(res.results || []);
      if (res.ok) {
        pushActivity({
          level: 'success',
          source: '测速设置',
          title: '自建测速端点连通性预检通过',
          detail: (res.results || []).map((r) => `${r.slot.toUpperCase()} HTTP ${r.status_code} (${r.sampled_bytes}B)`).join(' · '),
        });
      } else {
        const failed = (res.results || []).filter((r) => !r.ok);
        pushActivity({
          level: 'error',
          source: '测速设置',
          title: '测速端点连通性预检未通过',
          detail: failed.map((f) => `[${f.slot.toUpperCase()}] ${f.error}`).join('；'),
        });
      }
    } catch (err: any) {
      pushActivity({
        level: 'error',
        source: '测速设置',
        title: '测速端点预检请求失败',
        detail: err.message,
      });
    } finally {
      setTestingSpeed(false);
    }
  };

  const handleSaveSpeedConfig = async (verify: boolean = true) => {
    setSavingSpeed(true);
    try {
      const res = await api.setSpeedTestConfig(url10m.trim(), url30m.trim(), verify);
      setSpeedProbeResults([]);
      pushActivity({
        level: 'success',
        source: '测速设置',
        title: '自建测速配置已持久化保存',
        detail: `${res.message || ''}（已同步至 data/speedtest_config.json${res.persisted_yaml ? ' 与 config.yaml' : ''}）`,
      });
    } catch (err: any) {
      pushActivity({
        level: 'error',
        source: '测速设置',
        title: '保存自建测速配置被拦截',
        detail: err.message,
      });
    } finally {
      setSavingSpeed(false);
    }
  };

  const handleAddDirectDomain = async (e: React.FormEvent) => {
    e.preventDefault();
    const d = newDomain.trim();
    if (!d) return;
    setAddingDomain(true);
    try {
      await api.addDirectDomain(d);
      pushActivity({
        level: 'success',
        source: '分流规则',
        title: `直连域名【${d}】已加入白名单并热重载`,
      });
      setNewDomain('');
      const rData = await api.getCustomRules().catch(() => null);
      if (rData) setRules(rData);
    } catch (err: any) {
      pushActivity({
        level: 'error',
        source: '分流规则',
        title: '添加直连域名失败',
        detail: err.message,
      });
    } finally {
      setAddingDomain(false);
    }
  };

  const handleSaveSubStore = async (e: React.FormEvent) => {
    e.preventDefault();
    if (!subCfg) return;
    setSaving(true);
    try {
      await api.updateSubStoreConfig(subCfg);
      pushActivity({
        level: 'success',
        source: 'Sub-Store',
        title: 'Sub-Store 连接参数已持久化并热重载',
      });
    } catch (err: any) {
      pushActivity({
        level: 'error',
        source: 'Sub-Store',
        title: '保存 Sub-Store 配置失败',
        detail: err.message,
      });
    } finally {
      setSaving(false);
    }
  };

  const handleReloadConfig = async () => {
    setSaving(true);
    try {
      const res = await api.reloadConfig();
      pushActivity({
        level: 'success',
        source: '系统配置',
        title: '磁盘配置已全量重载',
        detail: res.message,
      });
      await fetchData();
    } catch (err: any) {
      pushActivity({
        level: 'error',
        source: '系统配置',
        title: '磁盘配置重载失败',
        detail: err.message,
      });
    } finally {
      setSaving(false);
    }
  };

  return (
    <div className="space-y-4">
      {/* 1. Self-Hosted Speedtest Config */}
      <div
        id="settings-speedtest-section"
        className={`ashan-card p-4 space-y-3 transition ${
          focusSection === 'speedtest' ? 'border-blue-600 ring-1 ring-blue-200' : ''
        }`}
      >
        <div className="flex flex-col sm:flex-row sm:items-center sm:justify-between gap-2 pb-2.5 border-b border-slate-100">
          <div className="flex items-center space-x-2">
            <Gauge className="w-4 h-4 text-[#0f172a]" />
            <h2 className="text-[14px] font-bold text-[#0f172a]">
              自建 10M / 30M 测速文件端点
            </h2>
          </div>
          <span
            className={`ashan-badge font-mono shrink-0 ${
              url10m.trim() ? 'badge-official' : 'badge-draft'
            }`}
          >
            {url10m.trim() ? '10M 端点已配置' : '10M 端点未配置'}
          </span>
        </div>

        <div className="grid grid-cols-1 md:grid-cols-2 gap-3 text-xs">
          <div>
            <label className="block text-[11px] font-semibold text-slate-700 mb-1">
              10MB 自建测速文件 URL
            </label>
            <input
              type="url"
              value={url10m}
              onChange={(e) => setUrl10m(e.target.value)}
              placeholder="https://speedtest.example.com/10m.bin"
              className="ashan-input font-mono"
            />
          </div>
          <div>
            <label className="block text-[11px] font-semibold text-slate-700 mb-1">
              30MB 自建测速文件 URL（可选）
            </label>
            <input
              type="url"
              value={url30m}
              onChange={(e) => setUrl30m(e.target.value)}
              placeholder="https://speedtest.example.com/30m.bin"
              className="ashan-input font-mono"
            />
          </div>
        </div>

        {speedProbeResults.length > 0 && (
          <div className="space-y-1.5 bg-slate-50 border border-slate-200 rounded-md p-2.5 text-xs font-mono tabular-nums">
            {speedProbeResults.map((r) => (
              <div key={r.slot} className="flex items-center justify-between gap-2">
                <div className="flex items-center gap-2 min-w-0">
                  {r.ok ? (
                    <CheckCircle2 className="w-3.5 h-3.5 text-emerald-700 shrink-0" />
                  ) : (
                    <AlertTriangle className="w-3.5 h-3.5 text-red-600 shrink-0" />
                  )}
                  <span className="uppercase font-bold text-slate-700">{r.slot}:</span>
                  <span className="truncate text-slate-600">{r.url}</span>
                </div>
                <span className={r.ok ? 'text-emerald-700 shrink-0' : 'text-red-700 shrink-0'}>
                  {r.ok ? `HTTP ${r.status_code} · ${r.sampled_bytes}B` : r.error}
                </span>
              </div>
            ))}
          </div>
        )}

        <div className="flex flex-wrap items-center justify-end gap-2 pt-1">
          <button
            type="button"
            onClick={handleTestSpeedEndpoints}
            disabled={testingSpeed || savingSpeed}
            className="ashan-btn ashan-btn-secondary"
          >
            {testingSpeed ? <Loader2 className="w-3.5 h-3.5 animate-spin" /> : <Activity className="w-3.5 h-3.5 text-blue-600" />}
            <span>连通性预检</span>
          </button>
          <button
            type="button"
            onClick={() => handleSaveSpeedConfig(true)}
            disabled={savingSpeed || testingSpeed}
            className="ashan-btn ashan-btn-primary"
          >
            {savingSpeed ? <Loader2 className="w-3.5 h-3.5 animate-spin" /> : <Save className="w-3.5 h-3.5" />}
            <span>预检并持久化保存</span>
          </button>
        </div>
      </div>

      {/* 2. Sub-Store Connection Settings */}
      <div className="ashan-card p-4 space-y-3">
        <div className="flex items-center justify-between pb-2.5 border-b border-slate-100">
          <div className="flex items-center space-x-2">
            <Settings className="w-4 h-4 text-[#0f172a]" />
            <h2 className="text-[14px] font-bold text-[#0f172a]">Sub-Store 连接参数</h2>
          </div>

          <button
            type="button"
            onClick={handleReloadConfig}
            disabled={saving || loading}
            className="ashan-btn ashan-btn-secondary"
          >
            <RotateCw className={`w-3.5 h-3.5 ${saving ? 'animate-spin' : ''}`} />
            <span>从磁盘重载</span>
          </button>
        </div>

        {subCfg ? (
          <form onSubmit={handleSaveSubStore} className="space-y-3 text-xs">
            <div className="grid grid-cols-1 md:grid-cols-2 gap-3">
              <div>
                <label className="block text-[11px] font-semibold text-slate-700 mb-1">Sub-Store 服务端 URL</label>
                <input
                  type="text"
                  value={subCfg.url || ''}
                  onChange={(e) => setSubCfg({ ...subCfg, url: e.target.value })}
                  className="ashan-input font-mono"
                />
              </div>

              <div>
                <label className="block text-[11px] font-semibold text-slate-700 mb-1">登录用户名</label>
                <input
                  type="text"
                  value={subCfg.username || ''}
                  onChange={(e) => setSubCfg({ ...subCfg, username: e.target.value })}
                  className="ashan-input"
                />
              </div>

              <div>
                <label className="block text-[11px] font-semibold text-slate-700 mb-1">密码 / Secret</label>
                <input
                  type="password"
                  value={subCfg.password || ''}
                  onChange={(e) => setSubCfg({ ...subCfg, password: e.target.value })}
                  placeholder="留空则保持原密码"
                  className="ashan-input font-mono"
                />
              </div>

              <div>
                <label className="block text-[11px] font-semibold text-slate-700 mb-1">自有节点主订阅名称</label>
                <input
                  type="text"
                  value={subCfg.group_self_online || ''}
                  onChange={(e) => setSubCfg({ ...subCfg, group_self_online: e.target.value })}
                  className="ashan-input font-mono"
                />
              </div>
            </div>

            <div className="flex justify-end pt-1">
              <button
                type="submit"
                disabled={saving}
                className="ashan-btn ashan-btn-primary"
              >
                {saving ? <Loader2 className="w-3.5 h-3.5 animate-spin" /> : <Save className="w-3.5 h-3.5" />}
                <span>保存并热重载 Sub-Store</span>
              </button>
            </div>
          </form>
        ) : (
          <div className="text-slate-500 text-xs py-4 text-center">加载 Sub-Store 配置中...</div>
        )}
      </div>

      {/* 3. Custom Direct Domains & Runtime Environment */}
      <div className="grid grid-cols-1 lg:grid-cols-2 gap-4">
        <div className="ashan-card p-4 space-y-3">
          <div className="pb-2 border-b border-slate-100 flex items-center space-x-2">
            <Globe className="w-4 h-4 text-[#0f172a]" />
            <h3 className="text-[14px] font-bold text-[#0f172a]">国内直连域名白名单</h3>
          </div>

          <form onSubmit={handleAddDirectDomain} className="flex gap-2">
            <input
              type="text"
              required
              placeholder="例如: oa.company.com 或 .edu.cn"
              value={newDomain}
              onChange={(e) => setNewDomain(e.target.value)}
              className="ashan-input flex-1 font-mono"
            />
            <button
              type="submit"
              disabled={addingDomain}
              className="ashan-btn ashan-btn-primary"
            >
              {addingDomain ? <Loader2 className="w-3.5 h-3.5 animate-spin" /> : <Plus className="w-3.5 h-3.5" />}
              <span>添加</span>
            </button>
          </form>

          {rules?.direct_domains && rules.direct_domains.length > 0 ? (
            <div className="flex flex-wrap gap-1.5">
              {rules.direct_domains.map((dom) => (
                <span
                  key={dom}
                  className="ashan-badge badge-void font-mono"
                >
                  {dom}
                </span>
              ))}
            </div>
          ) : (
            <div className="text-slate-500 text-[11px]">尚未配置额外直连域名</div>
          )}
        </div>

        <div className="ashan-card p-4 space-y-3">
          <h3 className="text-[14px] font-bold text-[#0f172a] flex items-center pb-2 border-b border-slate-100">
            <HardDrive className="w-4 h-4 mr-2 text-[#0f172a]" />
            探针运行时环境
          </h3>
          <div className="grid grid-cols-2 gap-2.5 text-xs font-mono">
            <div className="p-2.5 bg-slate-50 border border-slate-200 rounded-md">
              <div className="text-[11px] text-slate-500 font-sans">运行架构</div>
              <div className="font-semibold text-[#0f172a] mt-0.5 tabular-nums">{sysEnv ? `${sysEnv.os} / ${sysEnv.arch}` : '—'}</div>
            </div>
            <div className="p-2.5 bg-slate-50 border border-slate-200 rounded-md">
              <div className="text-[11px] text-slate-500 font-sans">Go 版本</div>
              <div className="font-semibold text-[#0f172a] mt-0.5 tabular-nums">{sysEnv ? sysEnv.go_version : '—'}</div>
            </div>
            <div className="p-2.5 bg-slate-50 border border-slate-200 rounded-md truncate">
              <div className="text-[11px] text-slate-500 font-sans">sing-box 核心</div>
              <div className="font-semibold text-[#0f172a] mt-0.5 truncate">{sysEnv ? sysEnv.singbox_bin : 'sing-box'}</div>
            </div>
            <div className="p-2.5 bg-slate-50 border border-slate-200 rounded-md">
              <div className="text-[11px] text-slate-500 font-sans">核心状态</div>
              {!sysEnv ? (
                <div className="font-semibold text-slate-500 mt-0.5 font-sans">—</div>
              ) : sysEnv.singbox_available ? (
                <div className="font-semibold text-emerald-700 mt-0.5 flex items-center font-sans">
                  <CheckCircle2 className="w-3.5 h-3.5 mr-1" />
                  就绪
                </div>
              ) : (
                <div className="font-semibold text-red-700 mt-0.5 flex items-center font-sans">
                  <AlertTriangle className="w-3.5 h-3.5 mr-1" />
                  核心不可用
                </div>
              )}
            </div>
          </div>
        </div>
      </div>

      {/* 4. Backend Logs & Audit Trail */}
      <div className="ashan-card p-4 space-y-3">
        <div className="flex flex-wrap items-center justify-between gap-2 pb-2.5 border-b border-slate-100">
          <div className="flex items-center space-x-2">
            <FileText className="w-4 h-4 text-[#0f172a]" />
            <h3 className="text-[14px] font-bold text-[#0f172a]">服务端运行日志与操作审计</h3>
          </div>

          <div className="flex flex-wrap items-center gap-2">
            <button
              type="button"
              onClick={() => setConsoleOpen(true)}
              className="ashan-btn ashan-btn-secondary"
            >
              <span>展开底部台位日志</span>
            </button>
            <div className="ashan-segmented">
              <button
                type="button"
                onClick={() => {
                  setLogSource('runtime');
                  fetchRecentLogs('runtime');
                }}
                className={`ashan-seg-option ${logSource === 'runtime' ? 'is-active' : ''}`}
              >
                运行日志
              </button>
              <button
                type="button"
                onClick={() => {
                  setLogSource('audit');
                  fetchRecentLogs('audit');
                }}
                className={`ashan-seg-option ${logSource === 'audit' ? 'is-active' : ''}`}
              >
                审计日志
              </button>
            </div>
            <button
              type="button"
              onClick={() => fetchRecentLogs(logSource)}
              disabled={loadingLogs}
              className="ashan-btn ashan-btn-secondary"
            >
              <RotateCw className={`w-3.5 h-3.5 ${loadingLogs ? 'animate-spin' : ''}`} />
              <span>刷新</span>
            </button>
          </div>
        </div>

        <div className="bg-slate-50 text-slate-800 rounded-md p-3 font-mono text-[11px] h-64 overflow-y-auto space-y-1 border border-slate-200">
          {logLines.length === 0 ? (
            <div className="text-slate-500 text-center py-10">暂无日志记录</div>
          ) : (
            logLines.map((line, i) => (
              <div
                key={i}
                className={`whitespace-pre-wrap break-all tabular-nums ${
                  line.includes('ERROR') || line.includes('FAIL')
                    ? 'text-red-700 font-semibold'
                    : line.includes('WARN')
                    ? 'text-amber-700'
                    : 'text-slate-700'
                }`}
              >
                {line}
              </div>
            ))
          )}
        </div>
      </div>
    </div>
  );
};
