import React, { useState, useEffect, useCallback, useMemo } from 'react';
import {
  Layers,
  RotateCw,
  CheckCircle2,
  AlertTriangle,
  ExternalLink,
  ChevronDown,
  ChevronUp,
  Trash2,
  Plus,
  FileCode,
  Check,
  Copy,
  Terminal,
  Flame,
  ArrowRight,
  X,
} from 'lucide-react';
import { api } from '../api/client';
import { PolicyGroupStudio } from './PolicyGroupStudio';
import { SubscriptionTopologyDrawer } from './SubscriptionTopologyDrawer';
import { ConfirmActionButton } from './ConfirmActionButton';
import type {
  SubStoreMode,
  SubStoreModeInfo,
  ExternalSubDetail,
  SnapshotStatusResponse,
  SubStoreManifest,
  AtomNode,
  CustomChainBind,
} from '../types';

interface PipelineHubProps {
  onRefreshGlobal?: () => void;
}

const TRACK_DESC: Record<string, string> = {
  q: '仅骨干专线与外部商业，排除住宅与链式节点',
  ashan: '商业机场与全部自建骨干、家宽、链式中继',
  business: '仅自建骨干、原生家宽与链式，不含外部机场',
};

export const PipelineHub: React.FC<PipelineHubProps> = ({ onRefreshGlobal }) => {
  const [notice, setNotice] = useState<{ type: 'success' | 'error'; text: string } | null>(null);
  const [actionLoading, setActionLoading] = useState<string | null>(null);

  const [modeInfo, setModeInfo] = useState<SubStoreModeInfo | null>(null);
  const [externalSubs, setExternalSubs] = useState<ExternalSubDetail[]>([]);
  const [atoms, setAtoms] = useState<AtomNode[]>([]);
  const [customChains, setCustomChains] = useState<CustomChainBind[]>([]);

  const [snapshotStatus, setSnapshotStatus] = useState<SnapshotStatusResponse | null>(null);
  const [drawerSubName, setDrawerSubName] = useState<string | null>(null);

  const [manifest, setManifest] = useState<SubStoreManifest | null>(null);
  const [showAdvancedOps, setShowAdvancedOps] = useState(false);
  const [selectedScript, setSelectedScript] = useState<string>('custom_patch.js');
  const [scriptContent, setScriptContent] = useState<string>('');
  const [savingScript, setSavingScript] = useState(false);

  const [showAddExtModal, setShowAddExtModal] = useState(false);
  const [extSubName, setExtSubName] = useState('');
  const [extSubURL, setExtSubURL] = useState('');
  const [extSubEnabled, setExtSubEnabled] = useState(true);
  const [copiedSub, setCopiedSub] = useState<string | null>(null);

  const loadPipelineData = useCallback(async () => {
    try {
      const [mMode, extData, atomsRes, chainsRes, snapRes] = await Promise.all([
        api.getSubStoreMode().catch(() => null),
        api.getExternalSubs().catch(() => null),
        api.getAtoms({}).catch(() => ({ atoms: [], count: 0, status: '' })),
        api.getCustomChains().catch(() => ({ chains: [], count: 0, status: '' })),
        api.getSnapshotStatus().catch(() => null),
      ]);

      if (mMode) setModeInfo(mMode);
      if (extData && extData.details) setExternalSubs(extData.details);
      if (atomsRes) setAtoms(atomsRes.atoms || []);
      if (chainsRes) setCustomChains(chainsRes.chains || []);
      if (snapRes) setSnapshotStatus(snapRes);

      if (mMode?.enabled !== false) {
        api
          .getSubStoreManifest()
          .then((mani) => {
            if (mani) setManifest(mani);
          })
          .catch(() => {});
      } else {
        setManifest(null);
      }
    } catch (err: any) {
      setNotice({ type: 'error', text: `加载编排数据失败: ${err.message}` });
    }
  }, []);

  useEffect(() => {
    loadPipelineData();
  }, [loadPipelineData]);

  useEffect(() => {
    if (selectedScript && showAdvancedOps) {
      api
        .getScriptContent(selectedScript)
        .then(setScriptContent)
        .catch((err: any) => setScriptContent(`// 无法加载脚本内容: ${err?.message || '请求失败'}`));
    }
  }, [selectedScript, showAdvancedOps]);

  const deliverableTracks = useMemo(() => {
    const shares = manifest?.share_links || [];
    const seen = new Set<string>();
    const tracks: Array<{
      name: string;
      displayName: string;
      shareUrl: string;
      fastPath: string;
    }> = [];

    for (const s of shares) {
      const name = (s.name || '').trim();
      if (!name) continue;
      const lower = name.toLowerCase();
      if (seen.has(lower)) continue;
      seen.add(lower);
      tracks.push({
        name,
        displayName: s.display_name || name,
        shareUrl: s.share_url || s.share_url_domain1 || '',
        fastPath: s.fast_snapshot_path || '',
      });
    }

    if (tracks.length === 0) {
      return ['Q', 'ashan', 'business'].map((name) => ({
        name,
        displayName: name,
        shareUrl: '',
        fastPath: '',
      }));
    }
    return tracks;
  }, [manifest]);

  const handleCopyShareUrl = (trackName: string, url: string) => {
    if (!url) return;
    const full = url.startsWith('http') ? url : `${window.location.origin}${url}`;
    navigator.clipboard.writeText(full);
    setCopiedSub(trackName);
    setTimeout(() => setCopiedSub(null), 2000);
  };

  const handleDownloadYaml = async (subName: string) => {
    try {
      const content = await api.downloadSnapshotYaml(subName);
      const blob = new Blob([content], { type: 'text/yaml;charset=utf-8' });
      const blobUrl = URL.createObjectURL(blob);
      const a = document.createElement('a');
      a.href = blobUrl;
      a.download = `${subName}.yaml`;
      document.body.appendChild(a);
      a.click();
      document.body.removeChild(a);
      URL.revokeObjectURL(blobUrl);
    } catch (err: any) {
      setNotice({ type: 'error', text: `下载 ${subName}.yaml 失败: ${err.message}` });
    }
  };

  const handleSwitchMode = async (newMode: SubStoreMode) => {
    setActionLoading('switch_mode');
    try {
      await api.setSubStoreMode(newMode);
      setNotice({ type: 'success', text: `订阅合成模式已切换至: ${newMode}` });
      await loadPipelineData();
      onRefreshGlobal?.();
    } catch (err: any) {
      setNotice({ type: 'error', text: `切换模式失败: ${err.message}` });
    } finally {
      setActionLoading(null);
    }
  };

  const handleWarmup = async () => {
    const files = deliverableTracks.map((t) => t.name);
    setActionLoading('warmup');
    try {
      await api.warmupSnapshot(files);
      setNotice({ type: 'success', text: `已触发 ${files.join(' / ')} 快照预热` });
      setTimeout(async () => {
        const snap = await api.getSnapshotStatus().catch(() => null);
        if (snap) setSnapshotStatus(snap);
      }, 2500);
    } catch (err: any) {
      setNotice({ type: 'error', text: `预热快照失败: ${err.message}` });
    } finally {
      setActionLoading(null);
    }
  };

  const handleRebuildMesh = async () => {
    setActionLoading('rebuild_mesh');
    try {
      const res = await api.rebuildFullMeshChains();
      setNotice({ type: 'success', text: res.message || '网状中继重建完成' });
      await loadPipelineData();
    } catch (err: any) {
      setNotice({ type: 'error', text: `重建失败: ${err.message}` });
    } finally {
      setActionLoading(null);
    }
  };

  const handleSyncFiveGroups = async () => {
    setActionLoading('sync_five');
    try {
      const res = await api.syncFiveGroups();
      setNotice({ type: 'success', text: res.message || '五维策略组同步完成' });
      await loadPipelineData();
    } catch (err: any) {
      setNotice({ type: 'error', text: `同步失败: ${err.message}` });
    } finally {
      setActionLoading(null);
    }
  };

  const handleSaveExtSub = async (e: React.FormEvent) => {
    e.preventDefault();
    if (!extSubName.trim() || !extSubURL.trim()) return;

    setActionLoading('save_ext');
    try {
      await api.upsertExternalSub({
        name: extSubName.trim(),
        display_name: extSubName.trim(),
        url: extSubURL.trim(),
        enabled: extSubEnabled,
        auto_mount: true,
      });
      setNotice({ type: 'success', text: `已挂载外部订阅: ${extSubName}` });
      setShowAddExtModal(false);
      setExtSubName('');
      setExtSubURL('');
      await loadPipelineData();
    } catch (err: any) {
      setNotice({ type: 'error', text: `保存外部订阅失败: ${err.message}` });
    } finally {
      setActionLoading(null);
    }
  };

  const handleDeleteExtSub = async (name: string) => {
    try {
      await api.deleteExternalSub(name, true);
      setNotice({ type: 'success', text: `已移除外部订阅: ${name}` });
      await loadPipelineData();
    } catch (err: any) {
      setNotice({ type: 'error', text: `删除失败: ${err.message}` });
    }
  };

  const handleToggleExtSub = async (sub: ExternalSubDetail) => {
    try {
      await api.upsertExternalSub({
        name: sub.name,
        display_name: sub.display_name,
        url: sub.url || '',
        enabled: !sub.enabled,
      });
      await loadPipelineData();
    } catch (err: any) {
      setNotice({ type: 'error', text: `更新状态失败: ${err.message}` });
    }
  };

  const handleUpdateScript = async () => {
    setSavingScript(true);
    try {
      await api.updateScript(selectedScript, scriptContent);
      setNotice({ type: 'success', text: `脚本 ${selectedScript} 已更新` });
    } catch (err: any) {
      setNotice({ type: 'error', text: `更新脚本失败: ${err.message}` });
    } finally {
      setSavingScript(false);
    }
  };

  const selfTransitCount = useMemo(() => atoms.filter((a) => a.kind === 'transit').length, [atoms]);
  const selfResiCount = useMemo(() => atoms.filter((a) => a.kind === 'residential').length, [atoms]);
  const chainCount = useMemo(() => customChains.length, [customChains]);

  return (
    <div className="space-y-4">
      {notice && (
        <div
          className={`px-3 py-2 rounded-md border flex items-center justify-between text-xs ${
            notice.type === 'success'
              ? 'bg-emerald-50 border-emerald-200 text-emerald-800'
              : 'bg-red-50 border-red-200 text-red-800'
          }`}
        >
          <div className="flex items-center space-x-2">
            {notice.type === 'success' ? (
              <CheckCircle2 className="w-4 h-4 text-emerald-700" />
            ) : (
              <AlertTriangle className="w-4 h-4 text-red-700" />
            )}
            <span className="font-semibold">{notice.text}</span>
          </div>
          <button type="button" onClick={() => setNotice(null)} className="p-1 hover:opacity-75">
            <X className="w-3.5 h-3.5" />
          </button>
        </div>
      )}

      {/* Top Bar: Pipeline Mode Selector */}
      <div className="ashan-card p-3.5 flex flex-wrap items-center justify-between gap-3">
        <div className="flex items-center space-x-2">
          <Layers className="w-4 h-4 text-[#0f172a]" />
          <h1 className="text-[14px] font-bold text-[#0f172a]">订阅与策略编排枢纽</h1>
          {modeInfo?.enabled === false && (
            <span className="ashan-badge badge-draft">Sub-Store 已禁用</span>
          )}
        </div>

        <div className="ashan-segmented">
          {(
            [
              { id: 'external+self', label: '融合双轨 (自建+商业)' },
              { id: 'self', label: '仅自建节点' },
              { id: 'external', label: '仅外部商业' },
            ] as const
          ).map((m) => (
            <button
              key={m.id}
              type="button"
              onClick={() => handleSwitchMode(m.id)}
              disabled={actionLoading === 'switch_mode'}
              className={`ashan-seg-option ${modeInfo?.current_mode === m.id ? 'is-active' : ''}`}
            >
              {m.label}
            </button>
          ))}
        </div>
      </div>

      {/* Stage 1: Input Pools */}
      <section className="space-y-3">
        <div className="flex items-center justify-between">
          <div className="flex items-center space-x-2">
            <span className="w-5 h-5 rounded-full bg-[#0f172a] text-white text-[11px] font-bold flex items-center justify-center font-mono">
              1
            </span>
            <h2 className="text-[13px] font-bold text-[#0f172a]">输入源节点池</h2>
          </div>
          <button type="button" onClick={() => setShowAddExtModal(true)} className="ashan-btn ashan-btn-primary">
            <Plus className="w-3.5 h-3.5" />
            <span>添加外部机场</span>
          </button>
        </div>

        <div className="ashan-metric-strip justify-between">
          <div className="flex flex-wrap items-center gap-4 text-xs">
            <span className="font-mono tabular-nums">
              自建骨干 <strong className="text-[#0f172a]">{selfTransitCount}</strong> 条
            </span>
            <span className="text-slate-300">|</span>
            <span className="font-mono tabular-nums">
              原生家宽 <strong className="text-[#0f172a]">{selfResiCount}</strong> 台 · 网状绑定{' '}
              <strong className="text-[#0f172a]">{chainCount}</strong> 条
            </span>
            <span className="text-slate-300">|</span>
            <span className="font-mono tabular-nums">
              外部机场 <strong className="text-[#0f172a]">{externalSubs.length}</strong> 个
            </span>
          </div>
          <span className="text-[11px] font-mono text-slate-500">外部源仅按需引入</span>
        </div>

        {externalSubs.length > 0 && (
          <div className="ashan-card p-3 space-y-2.5">
            <div className="flex items-center justify-between border-b border-slate-100 pb-2">
              <span className="font-bold text-xs text-[#0f172a]">已纳管外部订阅</span>
              <span className="text-[11px] font-mono text-slate-500">{externalSubs.length} 个</span>
            </div>
            <div className="grid grid-cols-1 md:grid-cols-2 lg:grid-cols-3 gap-2.5">
              {externalSubs.map((sub) => (
                <div
                  key={sub.name}
                  className={`p-2.5 rounded-md border flex items-center justify-between ${
                    sub.enabled ? 'bg-slate-50 border-slate-200' : 'bg-slate-100/60 border-slate-200 opacity-65'
                  }`}
                >
                  <div className="min-w-0 flex-1 pr-2">
                    <div className="flex items-center space-x-2">
                      <span className="font-bold text-xs text-[#0f172a] truncate">{sub.display_name || sub.name}</span>
                      <span className={`ashan-badge ${sub.enabled ? 'badge-official' : 'badge-draft'}`}>
                        {sub.enabled ? '启用' : '禁用'}
                      </span>
                    </div>
                    <div className="text-[11px] text-slate-500 font-mono truncate mt-0.5" title={sub.url}>
                      {sub.url}
                    </div>
                  </div>

                  <div className="flex items-center space-x-1.5">
                    <button
                      type="button"
                      onClick={() => handleToggleExtSub(sub)}
                      className="ashan-btn ashan-btn-secondary h-7 px-2 text-[11px]"
                    >
                      {sub.enabled ? '禁用' : '启用'}
                    </button>
                    <ConfirmActionButton
                      onConfirm={() => handleDeleteExtSub(sub.name)}
                      confirmLabel="删除?"
                      className="p-1 text-slate-400 hover:text-red-600 rounded transition"
                      title="删除"
                    >
                      <Trash2 className="w-3.5 h-3.5" />
                    </ConfirmActionButton>
                  </div>
                </div>
              ))}
            </div>
          </div>
        )}
      </section>

      {/* Stage 2: Policy Group Studio */}
      <section className="space-y-3 pt-2 border-t border-slate-200">
        <div className="flex flex-wrap items-center justify-between gap-2.5">
          <div className="flex items-center space-x-2">
            <span className="w-5 h-5 rounded-full bg-[#0f172a] text-white text-[11px] font-bold flex items-center justify-center font-mono">
              2
            </span>
            <h2 className="text-[13px] font-bold text-[#0f172a]">策略组与标签编排</h2>
          </div>

          <div className="flex items-center space-x-2">
            <ConfirmActionButton
              onConfirm={handleRebuildMesh}
              confirmLabel="全网重建?"
              disabled={actionLoading === 'rebuild_mesh'}
              className="ashan-btn ashan-btn-secondary"
            >
              <RotateCw className={`w-3.5 h-3.5 ${actionLoading === 'rebuild_mesh' ? 'animate-spin' : ''}`} />
              <span>网状中继重建</span>
            </ConfirmActionButton>
            <button
              type="button"
              onClick={handleSyncFiveGroups}
              disabled={actionLoading === 'sync_five'}
              className="ashan-btn ashan-btn-primary"
            >
              <CheckCircle2 className="w-3.5 h-3.5" />
              <span>五维策略同步</span>
            </button>
          </div>
        </div>

        <PolicyGroupStudio manifest={manifest} />
      </section>

      {/* Stage 3: Subscription Deliverables (Dynamic from Manifest) */}
      <section className="space-y-3 pt-2 border-t border-slate-200">
        <div className="flex flex-wrap items-center justify-between gap-2.5">
          <div className="flex items-center space-x-2">
            <span className="w-5 h-5 rounded-full bg-[#0f172a] text-white text-[11px] font-bold flex items-center justify-center font-mono">
              3
            </span>
            <h2 className="text-[13px] font-bold text-[#0f172a]">订阅交付产物与双域名检验</h2>
          </div>

          <button
            type="button"
            onClick={handleWarmup}
            disabled={actionLoading === 'warmup'}
            className="ashan-btn ashan-btn-secondary"
          >
            <Flame className="w-3.5 h-3.5 text-slate-700" />
            <span>{actionLoading === 'warmup' ? '预热中...' : '异步快照预热'}</span>
          </button>
        </div>

        <div className="grid grid-cols-1 lg:grid-cols-3 gap-3">
          {deliverableTracks.map((track) => {
            const lower = track.name.toLowerCase();
            const snap =
              snapshotStatus?.snapshots?.[track.name] ||
              snapshotStatus?.snapshots?.[lower] ||
              snapshotStatus?.snapshots?.[track.name.toUpperCase()];
            const transitCnt = selfTransitCount;
            const resiAndChainCnt = atoms.filter((a) => a.kind === 'residential' || a.kind === 'chain').length;
            const shareCopyTarget = track.shareUrl || track.fastPath || '';

            return (
              <div key={track.name} className="ashan-card p-3.5 flex flex-col justify-between space-y-3">
                <div className="space-y-2.5">
                  <div className="flex items-center justify-between gap-2">
                    <div className="flex items-center space-x-2">
                      <span className="w-7 h-7 rounded-md bg-[#0f172a] text-white font-bold flex items-center justify-center text-xs font-mono">
                        {track.name.slice(0, 2).toUpperCase()}
                      </span>
                      <div>
                        <h3 className="font-bold text-[13px] text-[#0f172a] font-mono">{track.displayName}</h3>
                        <p className="text-[11px] text-slate-500">
                          {TRACK_DESC[lower] || `订阅输出 (${track.name})`}
                        </p>
                      </div>
                    </div>
                    {snap?.proxy_count ? (
                      <span className="ashan-badge badge-pending font-mono tabular-nums">{snap.proxy_count} 节点</span>
                    ) : null}
                  </div>

                  <div className="grid grid-cols-3 gap-2 text-center py-2 bg-slate-50 rounded-md border border-slate-200 font-mono text-[11px] tabular-nums">
                    <div>
                      <div className="text-slate-500">自建骨干</div>
                      <div className="font-bold text-[#0f172a] mt-0.5">{transitCnt}</div>
                    </div>
                    <div>
                      <div className="text-slate-500">外部机场</div>
                      <div className="font-bold text-[#0f172a] mt-0.5">
                        {lower === 'business' ? 0 : externalSubs.filter((s) => s.enabled).length}
                      </div>
                    </div>
                    <div>
                      <div className="text-slate-500">家宽/链</div>
                      <div className="font-bold text-[#0f172a] mt-0.5">{lower === 'q' ? 0 : resiAndChainCnt}</div>
                    </div>
                  </div>

                  <div className="flex flex-wrap items-center gap-1.5 text-[11px] font-mono tabular-nums">
                    <span className="ashan-badge badge-draft">
                      {manifest?.domains?.length ? manifest.domains[0] : 'Sub-Store 已挂载'}
                    </span>
                    {snap && (
                      <span className="ashan-badge badge-official">
                        快照 {snap.sha256?.substring(0, 7)} ({snap.duration_ms}ms)
                      </span>
                    )}
                  </div>
                </div>

                <div className="pt-2.5 border-t border-slate-100 flex flex-wrap items-center justify-between gap-2">
                  <div className="flex items-center space-x-1.5">
                    <button
                      type="button"
                      onClick={() => handleDownloadYaml(track.name)}
                      className="ashan-btn ashan-btn-secondary h-7 px-2 text-[11px]"
                    >
                      <span>下载 YAML</span>
                      <ExternalLink className="w-3 h-3" />
                    </button>

                    <button
                      type="button"
                      disabled={!shareCopyTarget}
                      onClick={() => handleCopyShareUrl(track.name, shareCopyTarget)}
                      className="ashan-btn ashan-btn-secondary h-7 px-2 text-[11px]"
                      title={shareCopyTarget ? '复制后端下发订阅链接' : '请先在 Manifest 配置分发域名'}
                    >
                      {copiedSub === track.name ? (
                        <>
                          <Check className="w-3 h-3 text-emerald-700" />
                          <span>已复制</span>
                        </>
                      ) : (
                        <>
                          <Copy className="w-3 h-3" />
                          <span>复制订阅链接</span>
                        </>
                      )}
                    </button>
                  </div>

                  <button
                    type="button"
                    onClick={() => setDrawerSubName(track.name)}
                    className="ashan-btn ashan-btn-primary h-7 px-2.5 text-[11px]"
                  >
                    <span>拓扑透视</span>
                    <ArrowRight className="w-3 h-3" />
                  </button>
                </div>
              </div>
            );
          })}
        </div>
      </section>

      {/* Stage 4: Script Operator Editor */}
      <section className="ashan-card overflow-hidden">
        <button
          type="button"
          onClick={() => setShowAdvancedOps(!showAdvancedOps)}
          className="w-full px-3.5 py-2.5 flex items-center justify-between hover:bg-slate-50 transition text-left"
        >
          <div className="flex items-center space-x-2">
            <Terminal className="w-4 h-4 text-[#0f172a]" />
            <span className="font-bold text-xs text-[#0f172a]">高级运维与 Sub-Store 脚本管理</span>
          </div>
          <div className="flex items-center space-x-1.5 text-[11px] text-slate-500">
            <span>{showAdvancedOps ? '收起' : '展开'}</span>
            {showAdvancedOps ? <ChevronUp className="w-4 h-4" /> : <ChevronDown className="w-4 h-4" />}
          </div>
        </button>

        {showAdvancedOps && (
          <div className="p-3.5 border-t border-slate-200 space-y-3 bg-slate-50">
            <div className="flex flex-wrap items-center gap-2">
              <button
                type="button"
                onClick={async () => {
                  try {
                    const res = await api.reconcileTopology();
                    setNotice({ type: 'success', text: res.message || 'Sub-Store 拓扑整理完毕' });
                  } catch (e: any) {
                    setNotice({ type: 'error', text: e.message });
                  }
                }}
                className="ashan-btn ashan-btn-secondary"
              >
                拓扑自主整理 (Reconcile)
              </button>

              <button
                type="button"
                onClick={async () => {
                  try {
                    const res = await api.cleanupDeadSocks('Q');
                    setNotice({ type: 'success', text: `已清理 ${res.removed_count || 0} 个失效 Socks5 节点` });
                  } catch (e: any) {
                    setNotice({ type: 'error', text: e.message });
                  }
                }}
                className="ashan-btn ashan-btn-secondary"
              >
                清理 Q 订阅失效 Socks
              </button>
            </div>

            <div className="space-y-2.5">
              <div className="flex flex-wrap items-center justify-between gap-2">
                <div className="flex items-center space-x-2">
                  <FileCode className="w-4 h-4 text-[#0f172a]" />
                  <span className="font-bold text-xs text-[#0f172a]">算子脚本编辑</span>
                </div>
                <div className="flex items-center space-x-2">
                  <select
                    value={selectedScript}
                    onChange={(e) => setSelectedScript(e.target.value)}
                    className="ashan-select w-56"
                  >
                    <option value="custom_patch.js">custom_patch.js</option>
                    <option value="convert.js">convert.js</option>
                  </select>
                  <button
                    type="button"
                    onClick={handleUpdateScript}
                    disabled={savingScript}
                    className="ashan-btn ashan-btn-primary"
                  >
                    <span>{savingScript ? '保存中...' : '保存并发布'}</span>
                  </button>
                </div>
              </div>

              <textarea
                value={scriptContent}
                onChange={(e) => setScriptContent(e.target.value)}
                rows={12}
                className="w-full p-3 font-mono text-[11px] bg-white text-[#0f172a] rounded-md border border-slate-300 focus:outline-none focus:border-[#0f172a]"
              />
            </div>
          </div>
        )}
      </section>

      {drawerSubName && (
        <SubscriptionTopologyDrawer
          subscriptionName={drawerSubName}
          availableSubscriptions={deliverableTracks.map((t) => t.name)}
          onClose={() => setDrawerSubName(null)}
          onSelectSubscription={(name) => setDrawerSubName(name)}
        />
      )}

      {/* Add External Sub Modal */}
      {showAddExtModal && (
        <div className="fixed inset-0 z-50 flex items-center justify-center bg-[#0f172a]/25 p-4">
          <div className="ashan-card max-w-md w-full p-4 space-y-3 shadow-xl">
            <h3 className="font-bold text-sm text-[#0f172a]">添加外部商业订阅</h3>

            <form onSubmit={handleSaveExtSub} className="space-y-3 text-xs">
              <div>
                <label className="block font-semibold text-slate-700 mb-1">订阅名称</label>
                <input
                  type="text"
                  required
                  value={extSubName}
                  onChange={(e) => setExtSubName(e.target.value)}
                  placeholder="例如: external-sub-01"
                  className="ashan-input"
                />
              </div>

              <div>
                <label className="block font-semibold text-slate-700 mb-1">订阅 URL</label>
                <textarea
                  rows={3}
                  required
                  value={extSubURL}
                  onChange={(e) => setExtSubURL(e.target.value)}
                  placeholder="https://example.com/sub"
                  className="ashan-input h-auto py-2 font-mono text-[11px]"
                />
              </div>

              <label className="flex items-center space-x-2 text-xs text-slate-700">
                <input
                  type="checkbox"
                  checked={extSubEnabled}
                  onChange={(e) => setExtSubEnabled(e.target.checked)}
                  className="rounded border-slate-300 text-[#0f172a]"
                />
                <span>立即启用并挂载</span>
              </label>

              <div className="flex justify-end space-x-2 pt-2">
                <button type="button" onClick={() => setShowAddExtModal(false)} className="ashan-btn ashan-btn-secondary">
                  取消
                </button>
                <button type="submit" disabled={actionLoading === 'save_ext'} className="ashan-btn ashan-btn-primary">
                  {actionLoading === 'save_ext' ? '保存中...' : '确认添加'}
                </button>
              </div>
            </form>
          </div>
        </div>
      )}
    </div>
  );
};
