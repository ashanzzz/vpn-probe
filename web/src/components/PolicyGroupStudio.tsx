import React, { useCallback, useEffect, useState, useMemo } from 'react';
import {
  Plus,
  Pencil,
  Trash2,
  Save,
  RefreshCw,
  CheckCircle2,
  AlertTriangle,
  RotateCcw,
  Check,
  Zap,
  Sliders,
  ExternalLink,
  ChevronDown,
  ChevronUp,
  Copy,
  FileCode,
  Search,
} from 'lucide-react';
import { api } from '../api/client';
import { ConfirmActionButton } from './ConfirmActionButton';
import { useFeedback } from '../context/FeedbackContext';
import type { CustomGroupDef, GroupFilter, AtomNode, PublishJob, SubStoreManifest } from '../types';

const blank = (isQ = false): CustomGroupDef => ({
  name: '',
  display_name: '',
  enabled: true,
  type: 'url-test',
  order: 100,
  add_to_entry: true,
  filter: {
    mode: 'filter',
    countries: [],
    kinds: isQ ? ['transit'] : ['transit', 'residential', 'chain'],
    clean_only: true,
  },
});

const options = ['US', 'JP', 'TW', 'HK', 'SG', 'KR', 'UK', 'DE', 'OTHER'];
const infraOptions = [
  ['nat_resi', 'NAT 家宽'],
  ['vps_resi', 'VPS 家宽'],
  ['nat_line', 'NAT 线路'],
  ['vps_line', 'VPS 线路'],
  ['commercial', '商业节点'],
];

const split = (s: string) =>
  s
    .split(',')
    .map((x) => x.trim())
    .filter(Boolean);
const asText = (s?: string[]) => (s || []).join(', ');

const BASELINE_GROUP_NAMES = new Set([
  '自建-线路机',
  '自建-顶级线路(S)',
  '自建-一般线路(A)',
  '自建-其他线路机',
  '自建-美国家宽',
  '自建-美国和美国家宽',
  '自建-日本家宽',
  '自建-日本和日本家宽',
  '自建-台湾家宽',
  '自建-台湾家宽分组',
  '自建-其他家宽',
  '自建-其他',
  '自建-家宽分组',
  '自建-不送中',
  '不送中',
  '自建-送中',
  '自建-美国线路',
  '自建-日本线路',
]);

const TRACK_LABELS: Record<string, string> = {
  ashan: '全量融合',
  q: '仅骨干直连',
  business: '仅纯自建',
};

interface PolicyGroupStudioProps {
  manifest?: SubStoreManifest | null;
}

export const PolicyGroupStudio: React.FC<PolicyGroupStudioProps> = ({ manifest: externalManifest }) => {
  const { pushActivity } = useFeedback();
  const [groups, setGroups] = useState<CustomGroupDef[]>([]);
  const [atoms, setAtoms] = useState<AtomNode[]>([]);
  const [form, setForm] = useState<CustomGroupDef | null>(null);
  const [preview, setPreview] = useState<{ count: number; nodes: { id: string; name: string }[] } | null>(null);
  const [job, setJob] = useState<PublishJob | null>(null);
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState('');
  const [notice, setNotice] = useState<{ type: 'success' | 'info' | 'error'; text: string } | null>(null);
  const [isDirty, setIsDirty] = useState(false);
  const [pendingPerspective, setPendingPerspective] = useState<string | null>(null);

  const [viewPerspective, setViewPerspective] = useState<string>('ashan');
  const [showExtMatrix, setShowExtMatrix] = useState(false);
  const [showScriptHub, setShowScriptHub] = useState(false);
  const [copiedScriptKey, setCopiedScriptKey] = useState<string | null>(null);
  const [localManifest, setLocalManifest] = useState<SubStoreManifest | null>(null);

  const manifest = externalManifest ?? localManifest;

  const [metadataNode, setMetadataNode] = useState<AtomNode | null>(null);
  const [metadataType, setMetadataType] = useState('');
  const [metadataTags, setMetadataTags] = useState('');

  const handleCopy = (text: string, key: string) => {
    navigator.clipboard.writeText(text);
    setCopiedScriptKey(key);
    setTimeout(() => setCopiedScriptKey(null), 2000);
  };

  const trackTabs = useMemo(() => {
    const shares = manifest?.share_links || [];
    const seen = new Set<string>();
    const list: Array<{ id: string; label: string; desc: string }> = [];
    for (const s of shares) {
      const raw = (s.name || '').trim();
      if (!raw) continue;
      const lower = raw.toLowerCase();
      if (lower !== 'ashan' && lower !== 'q' && lower !== 'business') continue;
      if (seen.has(lower)) continue;
      seen.add(lower);
      list.push({
        id: lower,
        label: raw,
        desc: TRACK_LABELS[lower] || s.display_name || raw,
      });
    }
    if (list.length === 0) {
      return [
        { id: 'ashan', label: 'ashan', desc: TRACK_LABELS.ashan },
        { id: 'q', label: 'Q', desc: TRACK_LABELS.q },
        { id: 'business', label: 'business', desc: TRACK_LABELS.business },
      ];
    }
    return list;
  }, [manifest]);

  const load = useCallback(
    async (prof: string = viewPerspective) => {
      try {
        const requests: [
          Promise<{ status: string; count: number; groups: CustomGroupDef[] }>,
          Promise<{ status: string; count: number; atoms: AtomNode[] }>,
          Promise<(PublishJob & { status: string }) | null>,
          Promise<SubStoreManifest | null>,
        ] = [
          api.getPolicyGroups(prof),
          api.getAtoms({}).catch(() => ({ atoms: [], count: 0, status: '' })),
          api.latestPublishJob().catch(() => null),
          externalManifest !== undefined ? Promise.resolve(null) : api.getSubStoreManifest().catch(() => null),
        ];
        const [g, a, j, m] = await Promise.all(requests);
        setGroups(g.groups || []);
        setAtoms(a.atoms || []);
        setIsDirty(false);
        if (j && j.id) setJob(j);
        if (m) setLocalManifest(m);
      } catch (e: any) {
        setError(e.message || '读取失败');
      }
    },
    [viewPerspective, externalManifest]
  );

  useEffect(() => {
    load(viewPerspective);
  }, [viewPerspective, load]);

  const switchPerspective = async (next: string, force: boolean = false) => {
    if (next === viewPerspective) return;
    if (isDirty && !force) {
      setPendingPerspective(next);
      return;
    }
    setPendingPerspective(null);
    setViewPerspective(next);
    setForm(null);
    setPreview(null);
    setError('');
    setNotice(null);
    await load(next);
  };

  useEffect(() => {
    if (!job?.id || ['succeeded', 'failed', 'superseded'].includes(job.status)) return;
    const timer = window.setInterval(() => {
      api.getPublishJob(job.id).then(setJob).catch((e: Error) => setError(e.message));
    }, 1500);
    return () => window.clearInterval(timer);
  }, [job?.id, job?.status]);

  const patchFilter = (changes: Partial<GroupFilter>) =>
    setForm((old) => (old ? { ...old, filter: { ...old.filter, ...changes } } : null));

  const toggle = (field: 'countries' | 'kinds' | 'infra_types', v: string) => {
    if (!form) return;
    const values = (form.filter[field] || []) as string[];
    patchFilter({ [field]: values.includes(v) ? values.filter((x) => x !== v) : [...values, v] });
  };

  const edit = (g?: CustomGroupDef) => {
    setForm(g ? JSON.parse(JSON.stringify(g)) : blank(viewPerspective === 'q'));
    setPreview(null);
    setError('');
  };

  const submitSingle = async (g: CustomGroupDef) => {
    if (!g.name || !g.display_name) {
      setError('请填写英文 ID 和显示名称');
      return;
    }
    setBusy(true);
    setError('');
    try {
      const existing = groups.some((x) => x.name === g.name);
      const res = existing
        ? await api.updatePolicyGroup(g.name, g, viewPerspective)
        : await api.createPolicyGroup(g, viewPerspective);
      setJob({ id: res.job_id, revision: res.revision, status: 'queued' });
      const msg = `${viewPerspective.toUpperCase()} 策略组「${g.display_name}」保存成功，任务 #${res.revision} 已排队`;
      setNotice({ type: 'success', text: msg });
      pushActivity({ level: 'success', source: '策略编排', title: msg });
      setForm(null);
      setPreview(null);
      await load(viewPerspective);
    } catch (e: any) {
      const errMsg = e.message || '保存失败';
      setError(errMsg);
      pushActivity({ level: 'error', source: '策略编排', title: '保存策略组失败', detail: errMsg });
    } finally {
      setBusy(false);
    }
  };

  const handleResetDefaults = async () => {
    setBusy(true);
    setError('');
    try {
      const res = await api.getPolicyGroupDefaults(viewPerspective);
      setGroups(res.groups || []);
      setIsDirty(true);
      const msg = `已载入 ${viewPerspective.toUpperCase()} 基准模板，点击「保存并同步」生效`;
      setNotice({ type: 'info', text: msg });
      pushActivity({
        level: 'info',
        source: '策略编排',
        title: `已重置 ${viewPerspective.toUpperCase()} 基准模板（待保存）`,
      });
    } catch (e: any) {
      setError(`获取基准模板失败: ${e.message}`);
      pushActivity({ level: 'error', source: '策略编排', title: '获取基准模板失败', detail: e.message });
    } finally {
      setBusy(false);
    }
  };

  const handleSaveAll = async () => {
    setBusy(true);
    setError('');
    try {
      const res = await api.batchSavePolicyGroups(groups, viewPerspective);
      setJob({ id: res.job_id, revision: res.revision, status: 'queued' });
      setIsDirty(false);
      const msg = `${viewPerspective.toUpperCase()} 全量策略已保存，发布任务 #${res.revision} 已排队`;
      setNotice({ type: 'success', text: msg });
      pushActivity({
        level: 'success',
        source: '策略编排',
        title: `全量策略发布排队 #${res.revision} (${viewPerspective.toUpperCase()})`,
      });
      await load(viewPerspective);
    } catch (e: any) {
      const errMsg = e.message || '全量保存失败';
      setError(errMsg);
      pushActivity({ level: 'error', source: '策略编排', title: '全量策略保存失败', detail: errMsg });
    } finally {
      setBusy(false);
    }
  };

  const remove = async (g: CustomGroupDef) => {
    if (isDirty) {
      setGroups(groups.filter((x) => x.name !== g.name));
      pushActivity({ level: 'info', source: '策略编排', title: `已从暂存列表移除「${g.display_name}」` });
      return;
    }
    setBusy(true);
    setError('');
    try {
      const res = await api.removePolicyGroup(g.name, viewPerspective);
      setJob({ id: res.job_id, revision: res.revision, status: 'queued' });
      const msg = `已删除策略组「${g.display_name}」，发布任务 #${res.revision} 已排队`;
      setNotice({ type: 'info', text: msg });
      pushActivity({ level: 'info', source: '策略编排', title: msg });
      await load(viewPerspective);
    } catch (e: any) {
      setError(e.message || '删除失败');
      pushActivity({ level: 'error', source: '策略编排', title: '删除策略组失败', detail: e.message });
    } finally {
      setBusy(false);
    }
  };

  const doPreview = async () => {
    if (!form) return;
    setBusy(true);
    setError('');
    try {
      setPreview(await api.previewPolicyGroup(form, viewPerspective));
    } catch (e: any) {
      setError(e.message || '预览失败');
    } finally {
      setBusy(false);
    }
  };

  const saveMeta = async () => {
    if (!metadataNode) return;
    setBusy(true);
    try {
      await api.saveNodeMetadata(metadataNode.id, { infra_type: metadataType, tags: split(metadataTags) });
      setMetadataNode(null);
      await load(viewPerspective);
    } catch (e: any) {
      setError(e.message || '保存节点属性失败');
    } finally {
      setBusy(false);
    }
  };

  const evaluateCount = useCallback(
    (g: CustomGroupDef, isQ: boolean) => {
      const filter = { ...g.filter };
      const matched = atoms.filter((a) => {
        if (filter.kinds && filter.kinds.length > 0 && !filter.kinds.includes(a.kind)) return false;
        if (filter.countries && filter.countries.length > 0) {
          if (!a.country || !filter.countries.includes(a.country)) return false;
        }
        const isLeaked = !!(a.china_leak || a.china_exit);
        if ((filter.clean_only || filter.exclude_china_leak) && isLeaked) return false;
        if ((filter.china_leak_only || filter.leak_only) && !isLeaked) return false;
        return true;
      });

      if (isQ) {
        const backboneOnly = matched.filter((a) => a.kind === 'transit');
        return {
          count: backboneOnly.length,
          isIsolated: matched.length > 0 && backboneOnly.length === 0,
        };
      }

      return {
        count: matched.length,
        isIsolated: false,
      };
    },
    [atoms]
  );

  // Dynamically derive script cards from manifest & local rule endpoints
  const dynamicRuleInjections = useMemo(() => {
    const enabledNames = groups.filter((g) => g.enabled).map((g) => g.display_name || g.name);
    const countryBuckets: Array<{ label: string; countries: string[]; kindHint: string }> = [
      { label: '高纯净度需求（美区）', countries: ['US'], kindHint: '美区家宽 / 落地' },
      { label: '日区出口需求', countries: ['JP'], kindHint: '日区家宽 / 骨干' },
      { label: '台区出口需求', countries: ['TW'], kindHint: '台区家宽 / 落地' },
      { label: '防送中直通', countries: [], kindHint: '非送中清洗组' },
    ];
    return countryBuckets.map((b) => {
      const matchedGroups = groups
        .filter((g) => {
          if (!g.enabled) return false;
          if (b.countries.length === 0) return !!g.filter.clean_only;
          return (g.filter.countries || []).some((c) => b.countries.includes(c));
        })
        .map((g) => g.display_name || g.name);
      return {
        ...b,
        targets: matchedGroups.length > 0 ? matchedGroups : enabledNames.slice(0, 3),
      };
    });
  }, [groups]);

  return (
    <section className="ashan-card p-3.5 space-y-3.5">
      {/* 1. Header & Actions */}
      <div className="flex flex-wrap items-center justify-between gap-2.5 pb-2.5 border-b border-slate-100">
        <div className="flex items-center space-x-2">
          <Sliders className="w-4 h-4 text-[#0f172a]" />
          <h3 className="text-[14px] font-bold text-[#0f172a]">策略组与标签编排</h3>
          <span className="ashan-badge badge-pending font-mono tabular-nums">{groups.length} 组</span>
        </div>

        <div className="flex flex-wrap items-center gap-2">
          <ConfirmActionButton
            onConfirm={handleResetDefaults}
            confirmLabel={`重置 ${viewPerspective.toUpperCase()}?`}
            disabled={busy}
            className="ashan-btn ashan-btn-secondary"
          >
            <RotateCcw className="w-3.5 h-3.5 text-slate-600" />
            <span>恢复基准模板</span>
          </ConfirmActionButton>

          <button
            type="button"
            onClick={() => edit()}
            disabled={busy}
            className={`ashan-btn ${isDirty ? 'ashan-btn-secondary' : 'ashan-btn-primary'}`}
          >
            <Plus className="w-3.5 h-3.5" />
            <span>新建策略组</span>
          </button>

          {isDirty && (
            <button
              type="button"
              onClick={handleSaveAll}
              disabled={busy}
              className="ashan-btn ashan-btn-primary"
            >
              <Save className="w-3.5 h-3.5" />
              <span>保存全量策略并同步</span>
            </button>
          )}

          <button
            type="button"
            onClick={() => load(viewPerspective)}
            disabled={busy}
            className="ashan-btn ashan-btn-secondary px-2"
            title="刷新当前策略"
          >
            <RefreshCw className={`w-3.5 h-3.5 ${busy ? 'animate-spin' : ''}`} />
          </button>
        </div>
      </div>

      {pendingPerspective && (
        <div className="flex flex-wrap items-center justify-between gap-2 bg-amber-50 border border-amber-300 rounded-md px-3 py-2 text-xs text-amber-950">
          <span>
            当前分轨 <strong>{viewPerspective.toUpperCase()}</strong> 有未保存更改，是否切换至{' '}
            <strong>{pendingPerspective.toUpperCase()}</strong>？
          </span>
          <div className="flex items-center gap-2">
            <button
              type="button"
              onClick={() => switchPerspective(pendingPerspective, true)}
              className="ashan-btn ashan-btn-danger h-7 px-2.5 text-[11px]"
            >
              丢弃并切换
            </button>
            <button
              type="button"
              onClick={() => setPendingPerspective(null)}
              className="ashan-btn ashan-btn-secondary h-7 px-2.5 text-[11px]"
            >
              留在当前
            </button>
          </div>
        </div>
      )}

      {/* 2. Perspective Switcher Bar */}
      <div className="ashan-toolbar justify-between">
        <div className="flex flex-wrap items-center gap-2">
          <span className="text-[12px] font-semibold text-slate-600">订阅分轨</span>
          <div className="ashan-segmented">
            {trackTabs.map((tab) => (
              <button
                key={tab.id}
                type="button"
                onClick={() => switchPerspective(tab.id)}
                className={`ashan-seg-option ${viewPerspective === tab.id ? 'is-active' : ''}`}
              >
                <span className="font-mono">{tab.label}</span>
                <span className="text-[11px] text-slate-500">({tab.desc})</span>
              </button>
            ))}
          </div>
        </div>

        <div className="flex flex-wrap items-center gap-2">
          <button
            type="button"
            onClick={() => setShowScriptHub(!showScriptHub)}
            className={`ashan-btn ${
              showScriptHub ? 'bg-blue-50 text-blue-700 border border-blue-300' : 'ashan-btn-secondary'
            }`}
          >
            <FileCode className="w-3.5 h-3.5 text-blue-600" />
            <span>驱动脚本与分享链接</span>
            {showScriptHub ? <ChevronUp className="w-3.5 h-3.5" /> : <ChevronDown className="w-3.5 h-3.5" />}
          </button>

          <button
            type="button"
            onClick={() => setShowExtMatrix(!showExtMatrix)}
            className={`ashan-btn ${
              showExtMatrix ? 'bg-blue-50 text-blue-700 border border-blue-300' : 'ashan-btn-secondary'
            }`}
          >
            <Zap className="w-3.5 h-3.5 text-slate-700" />
            <span>策略匹配映射</span>
            {showExtMatrix ? <ChevronUp className="w-3.5 h-3.5" /> : <ChevronDown className="w-3.5 h-3.5" />}
          </button>
        </div>
      </div>

      {/* 2.5 Scripts & Share Hub (Light Industrial Surface, 0 dark block, 0 manual token construction) */}
      {showScriptHub && (
        <div className="bg-slate-50 border border-slate-200 rounded-md p-3.5 space-y-3">
          <div className="flex flex-wrap items-center justify-between gap-2 pb-2 border-b border-slate-200">
            <span className="text-xs font-bold text-[#0f172a]">Sub-Store 算子脚本与后端下发分享链接</span>
            <span className="ashan-badge badge-draft font-mono">
              {manifest?.domains?.[0] || 'Sub-Store 未下发域名'}
            </span>
          </div>

          <div className="grid grid-cols-1 md:grid-cols-3 gap-3">
            {/* convert.js */}
            <div className="ashan-card p-3 flex flex-col justify-between space-y-2.5">
              <div className="space-y-1.5">
                <div className="flex items-center justify-between">
                  <span className="ashan-badge badge-pending">规则转换算子</span>
                  <span className="text-[11px] font-mono text-slate-500">convert.js</span>
                </div>
                <div className="bg-slate-50 border border-slate-200 rounded p-2 font-mono text-[11px] text-slate-700 break-all select-all">
                  {`${window.location.origin}/rules/convert.js`}
                </div>
              </div>
              <div className="flex items-center justify-between pt-2 border-t border-slate-100">
                <button
                  type="button"
                  onClick={() => handleCopy(`${window.location.origin}/rules/convert.js`, 'ext_script')}
                  className="ashan-btn ashan-btn-secondary h-7 px-2 text-[11px]"
                >
                  {copiedScriptKey === 'ext_script' ? <Check className="w-3 h-3 text-emerald-700" /> : <Copy className="w-3 h-3" />}
                  <span>{copiedScriptKey === 'ext_script' ? '已复制' : '复制地址'}</span>
                </button>
                <a
                  href="/rules/convert.js"
                  target="_blank"
                  rel="noreferrer"
                  className="text-[11px] text-[#2563eb] hover:underline flex items-center gap-1"
                >
                  <span>查看</span>
                  <ExternalLink className="w-3 h-3" />
                </a>
              </div>
            </div>

            {/* custom_patch.js */}
            <div className="ashan-card p-3 flex flex-col justify-between space-y-2.5">
              <div className="space-y-1.5">
                <div className="flex items-center justify-between">
                  <span className="ashan-badge badge-official">动态规则算子</span>
                  <span className="text-[11px] font-mono text-slate-500">custom_patch.js</span>
                </div>
                <div className="bg-slate-50 border border-slate-200 rounded p-2 font-mono text-[11px] text-slate-700 break-all select-all">
                  {`${window.location.origin}/rules/custom_patch.js`}
                </div>
              </div>
              <div className="flex items-center justify-between pt-2 border-t border-slate-100">
                <button
                  type="button"
                  onClick={() => handleCopy(`${window.location.origin}/rules/custom_patch.js`, 'int_script')}
                  className="ashan-btn ashan-btn-secondary h-7 px-2 text-[11px]"
                >
                  {copiedScriptKey === 'int_script' ? <Check className="w-3 h-3 text-emerald-700" /> : <Copy className="w-3 h-3" />}
                  <span>{copiedScriptKey === 'int_script' ? '已复制' : '复制地址'}</span>
                </button>
                <a
                  href="/rules/custom_patch.js"
                  target="_blank"
                  rel="noreferrer"
                  className="text-[11px] text-[#2563eb] hover:underline flex items-center gap-1"
                >
                  <span>查看</span>
                  <ExternalLink className="w-3 h-3" />
                </a>
              </div>
            </div>

            {/* Dynamic Manifest Share Links */}
            <div className="ashan-card p-3 flex flex-col justify-between space-y-2.5">
              <div className="space-y-1.5">
                <div className="flex items-center justify-between">
                  <span className="ashan-badge badge-draft">生产订阅分发</span>
                  <span className="text-[11px] font-mono text-slate-500">Manifest 下发</span>
                </div>
                <div className="space-y-1.5 text-[11px]">
                  {trackTabs.map((tab) => {
                    const matchedShare = (manifest?.share_links || []).find(
                      (s: any) => s.name?.toLowerCase() === tab.id.toLowerCase()
                    );
                    const shareLink = matchedShare?.share_url || matchedShare?.share_url_domain1 || '';
                    return (
                      <div
                        key={tab.id}
                        className="flex items-center justify-between bg-slate-50 px-2 py-1 rounded border border-slate-200"
                      >
                        <span className="font-mono font-semibold text-[#0f172a]">
                          {tab.label} ({tab.desc})
                        </span>
                        {shareLink ? (
                          <button
                            type="button"
                            onClick={() => handleCopy(shareLink, `sub_${tab.id}`)}
                            className="text-[11px] font-mono text-[#2563eb] hover:underline"
                          >
                            {copiedScriptKey === `sub_${tab.id}` ? '已复制' : '复制分享'}
                          </button>
                        ) : (
                          <span className="text-slate-400 font-mono">待服务端下发</span>
                        )}
                      </div>
                    );
                  })}
                </div>
              </div>
            </div>
          </div>
        </div>
      )}

      {/* Notice & Error */}
      {notice && (
        <div
          className={`px-3 py-2 rounded-md text-xs flex items-center justify-between border ${
            notice.type === 'success'
              ? 'bg-emerald-50 text-emerald-800 border-emerald-200'
              : notice.type === 'info'
              ? 'bg-blue-50 text-blue-800 border-blue-200'
              : 'bg-red-50 text-red-800 border-red-200'
          }`}
        >
          <span>{notice.text}</span>
          <button type="button" onClick={() => setNotice(null)} className="underline text-xs ml-2">
            关闭
          </button>
        </div>
      )}

      {error && (
        <p role="alert" className="text-xs text-red-700 bg-red-50 rounded-md p-2.5 border border-red-200">
          {error}
        </p>
      )}

      {/* Job Status */}
      {job && (
        <div
          className={`text-xs rounded-md px-3 py-2 flex items-start gap-2 border ${
            job.status === 'failed'
              ? 'bg-red-50 text-red-800 border-red-200'
              : job.status === 'succeeded'
              ? 'bg-emerald-50 text-emerald-800 border-emerald-200'
              : 'bg-slate-50 text-slate-700 border-slate-200'
          }`}
        >
          {job.status === 'succeeded' ? (
            <CheckCircle2 className="w-4 h-4 text-emerald-700 shrink-0 mt-0.5" />
          ) : (
            <AlertTriangle className="w-4 h-4 text-amber-600 shrink-0 mt-0.5" />
          )}
          <div className="flex-1">
            <span className="font-mono tabular-nums font-semibold">发布任务 #{job.revision}：</span>
            {job.status === 'queued'
              ? '排队中'
              : job.status === 'running'
              ? '正在编译脚本并同步至 Sub-Store'
              : job.status === 'verifying'
              ? '验证生成配置'
              : job.status === 'succeeded'
              ? 'Sub-Store 发布校验成功'
              : job.status === 'failed'
              ? '发布失败'
              : job.status}
            {job.error && <p className="mt-1 break-all text-[11px] font-mono">{job.error}</p>}
          </div>
          {job.status === 'failed' && (
            <button
              type="button"
              className="underline text-red-700 font-semibold"
              onClick={async () => {
                const j = await api.retryPublishJob(job.id);
                setJob({ ...j, id: j.job_id });
              }}
            >
              重试
            </button>
          )}
        </div>
      )}

      {/* 3. Dynamic Policy Group Coverage Matrix */}
      {showExtMatrix && (
        <div className="bg-slate-50 border border-slate-200 rounded-md p-3.5 space-y-2.5">
          <div className="flex items-center justify-between">
            <div className="flex items-center space-x-2">
              <Zap className="w-4 h-4 text-[#0f172a]" />
              <h4 className="text-xs font-bold text-[#0f172a]">当前启用的策略组覆盖分布</h4>
            </div>
            <span className="ashan-badge badge-draft font-mono">{viewPerspective.toUpperCase()}</span>
          </div>

          <div className="grid grid-cols-1 md:grid-cols-2 lg:grid-cols-4 gap-2.5">
            {dynamicRuleInjections.map((item) => (
              <div key={item.label} className="ashan-card p-2.5 space-y-1.5">
                <div className="font-bold text-xs text-[#0f172a]">{item.label}</div>
                <div className="flex flex-wrap gap-1">
                  {item.targets.length > 0 ? (
                    item.targets.map((p) => (
                      <span key={p} className="ashan-badge badge-official font-mono">
                        {p}
                      </span>
                    ))
                  ) : (
                    <span className="text-[11px] text-slate-400">暂无匹配启用组</span>
                  )}
                </div>
                <div className="text-[11px] text-slate-500">{item.kindHint}</div>
              </div>
            ))}
          </div>
        </div>
      )}

      {/* 4. Policy Group Grid */}
      <div className="grid grid-cols-1 md:grid-cols-2 lg:grid-cols-3 gap-3">
        {groups.map((g) => {
          const isBaseline = BASELINE_GROUP_NAMES.has(g.display_name) || BASELINE_GROUP_NAMES.has(g.name);
          const evalRes = evaluateCount(g, viewPerspective === 'q');

          return (
            <div
              key={g.name}
              className={`ashan-card p-3.5 flex flex-col justify-between space-y-2.5 transition ${
                !g.enabled ? 'bg-slate-50/70 opacity-65' : ''
              }`}
            >
              <div className="space-y-1.5">
                <div className="flex items-center justify-between gap-2">
                  <div className="flex items-center space-x-1.5 min-w-0">
                    <strong className="text-[13px] font-bold text-[#0f172a] truncate">{g.display_name}</strong>
                    <span className={`ashan-badge shrink-0 ${isBaseline ? 'badge-pending' : 'badge-official'}`}>
                      {isBaseline ? '基准' : '自定义'}
                    </span>
                  </div>
                  <span className={`ashan-badge shrink-0 ${g.enabled ? 'badge-official' : 'badge-draft'}`}>
                    {g.enabled ? '启用' : '停用'}
                  </span>
                </div>

                <div className="text-[11px] font-mono text-slate-600 space-y-1">
                  <div className="flex items-center space-x-1.5">
                    <span className="text-slate-400">ID:</span>
                    <span className="text-[#0f172a] font-semibold">{g.name}</span>
                    <span className="text-slate-300">·</span>
                    <span className="ashan-badge badge-pending">{g.type || 'select'}</span>
                  </div>

                  <div>
                    {g.filter.mode === 'manual' ? (
                      <span>手选 {g.filter.node_ids?.length || 0} 个原子节点</span>
                    ) : (
                      <span>
                        地区: {asText(g.filter.countries) || '不限'} | 种类: {asText(g.filter.kinds) || '全量'}
                        {g.filter.clean_only && ' | 防送中'}
                        {g.filter.china_leak_only && ' | 仅送中'}
                      </span>
                    )}
                  </div>
                </div>

                <div className="pt-1">
                  {evalRes.isIsolated ? (
                    <span className="ashan-badge badge-draft font-mono">Q 规范：0 住宅隔离 → DIRECT</span>
                  ) : (
                    <span className="ashan-badge badge-pending font-mono tabular-nums">
                      命中 {evalRes.count} 个节点
                    </span>
                  )}
                </div>
              </div>

              <div className="flex items-center justify-between pt-2 border-t border-slate-100 text-xs">
                <span className="text-[11px] text-slate-500 font-mono tabular-nums">顺序: {g.order ?? 100}</span>
                <div className="flex gap-2 items-center">
                  <button
                    type="button"
                    onClick={() => edit(g)}
                    className="ashan-btn ashan-btn-ghost h-7 px-2 text-[#2563eb] text-[11px]"
                  >
                    <Pencil className="w-3 h-3" />
                    <span>编辑</span>
                  </button>
                  <button
                    type="button"
                    onClick={() => submitSingle({ ...g, enabled: !g.enabled })}
                    disabled={busy}
                    className="ashan-btn ashan-btn-ghost h-7 px-2 text-[11px]"
                  >
                    {g.enabled ? '停用' : '启用'}
                  </button>
                  <ConfirmActionButton
                    onConfirm={() => remove(g)}
                    confirmLabel="删除?"
                    disabled={busy}
                    className="ashan-btn ashan-btn-ghost h-7 px-2 text-red-700 hover:bg-red-50 text-[11px]"
                  >
                    <Trash2 className="w-3 h-3" />
                    <span>删除</span>
                  </ConfirmActionButton>
                </div>
              </div>
            </div>
          );
        })}

        {groups.length === 0 && (
          <div className="col-span-full text-center text-xs text-slate-500 py-8 border border-dashed border-slate-300 rounded-md space-y-2.5">
            <p>当前分轨策略列表为空</p>
            <ConfirmActionButton
              onConfirm={handleResetDefaults}
              confirmLabel="确定载入?"
              className="ashan-btn ashan-btn-primary inline-flex"
            >
              <RotateCcw className="w-3.5 h-3.5" />
              <span>一键载入基准模板</span>
            </ConfirmActionButton>
          </div>
        )}
      </div>

      {/* 5. Policy Group Editor Form */}
      {form && (
        <div className="border border-slate-400 rounded-md p-4 space-y-3.5 bg-slate-50">
          <div className="flex items-center justify-between border-b border-slate-200 pb-2">
            <h4 className="font-bold text-xs text-[#0f172a] flex items-center space-x-2">
              <Sliders className="w-4 h-4 text-[#0f172a]" />
              <span>
                {groups.some((g) => g.name === form.name) ? `编辑策略组：${form.display_name}` : '新建策略组'}
              </span>
            </h4>
          </div>

          <div className="grid grid-cols-1 sm:grid-cols-2 md:grid-cols-4 gap-3">
            <label className="text-xs space-y-1">
              <span className="font-semibold text-slate-700 block">英文标识 ID</span>
              <input
                className="ashan-input font-mono"
                disabled={groups.some((g) => g.name === form.name)}
                value={form.name}
                onChange={(e) => setForm({ ...form, name: e.target.value })}
                placeholder="例如: self-us"
              />
            </label>

            <label className="text-xs space-y-1">
              <span className="font-semibold text-slate-700 block">显示组名</span>
              <input
                className="ashan-input"
                value={form.display_name}
                onChange={(e) => setForm({ ...form, display_name: e.target.value })}
                placeholder="例如: 自建-美国家宽"
              />
            </label>

            <label className="text-xs space-y-1">
              <span className="font-semibold text-slate-700 block">策略类型</span>
              <select
                className="ashan-select"
                value={form.type || 'url-test'}
                onChange={(e) => setForm({ ...form, type: e.target.value })}
              >
                <option value="url-test">url-test (测速优选)</option>
                <option value="select">select (手动选择)</option>
                <option value="fallback">fallback (故障转移)</option>
                <option value="load-balance">load-balance (负载均衡)</option>
              </select>
            </label>

            <label className="text-xs space-y-1">
              <span className="font-semibold text-slate-700 block">排列顺序</span>
              <input
                type="number"
                className="ashan-input font-mono tabular-nums"
                value={form.order ?? 100}
                onChange={(e) => setForm({ ...form, order: +e.target.value })}
              />
            </label>
          </div>

          <div className="flex flex-wrap items-center gap-4 text-xs pt-1">
            <label className="flex items-center gap-2 cursor-pointer font-medium text-slate-700">
              <input
                type="checkbox"
                checked={!!form.add_to_entry}
                onChange={(e) => setForm({ ...form, add_to_entry: e.target.checked })}
                className="rounded border-slate-300 text-[#0f172a]"
              />
              <span>加入全局「选择代理」入口组</span>
            </label>

            <label className="flex items-center gap-2 cursor-pointer font-medium text-slate-700">
              <input
                type="checkbox"
                checked={form.enabled}
                onChange={(e) => setForm({ ...form, enabled: e.target.checked })}
                className="rounded border-slate-300 text-[#0f172a]"
              />
              <span>启用此策略组</span>
            </label>
          </div>

          <div className="space-y-3 pt-2 border-t border-slate-200">
            <div className="flex gap-5 text-xs font-semibold text-[#0f172a]">
              <label className="flex items-center gap-1.5 cursor-pointer">
                <input
                  type="radio"
                  checked={form.filter.mode !== 'manual'}
                  onChange={() => patchFilter({ mode: 'filter' })}
                />
                <span>规则动态筛选</span>
              </label>
              <label className="flex items-center gap-1.5 cursor-pointer">
                <input
                  type="radio"
                  checked={form.filter.mode === 'manual'}
                  onChange={() => patchFilter({ mode: 'manual' })}
                />
                <span>手动勾选节点</span>
              </label>
            </div>

            {form.filter.mode === 'manual' ? (
              <div className="max-h-56 overflow-y-auto border border-slate-200 rounded-md bg-white p-3 space-y-1">
                <div className="text-[11px] font-semibold text-slate-500 mb-1">
                  勾选原子节点（共 {atoms.length} 个）：
                </div>
                {atoms.map((n) => (
                  <label
                    key={n.id}
                    className="flex items-center gap-2 text-xs py-1 hover:bg-slate-50 px-1 rounded cursor-pointer"
                  >
                    <input
                      type="checkbox"
                      checked={(form.filter.node_ids || []).includes(n.id)}
                      onChange={(e) =>
                        patchFilter({
                          node_ids: e.target.checked
                            ? [...(form.filter.node_ids || []), n.id]
                            : (form.filter.node_ids || []).filter((x) => x !== n.id),
                        })
                      }
                      className="rounded border-slate-300 text-[#0f172a]"
                    />
                    <span className="truncate font-medium text-[#0f172a]">{n.name}</span>
                    <span className="text-slate-500 text-[11px] font-mono">
                      ({n.country || 'GL'} · {n.kind})
                    </span>
                  </label>
                ))}
              </div>
            ) : (
              <div className="space-y-3 bg-white p-3 rounded-md border border-slate-200">
                <div className="text-xs">
                  <span className="font-semibold text-slate-700">国家/地区筛选（留空不限）</span>
                  <div className="flex flex-wrap gap-2 mt-1.5">
                    {options.map((c) => (
                      <label
                        key={c}
                        className="border border-slate-200 rounded-md px-2.5 py-1 text-xs cursor-pointer flex items-center gap-1.5 hover:bg-slate-50 font-mono"
                      >
                        <input
                          type="checkbox"
                          checked={(form.filter.countries || []).includes(c)}
                          onChange={() => toggle('countries', c)}
                          className="rounded text-[#0f172a]"
                        />
                        <span>{c}</span>
                      </label>
                    ))}
                  </div>
                </div>

                <div className="text-xs">
                  <span className="font-semibold text-slate-700">节点种类</span>
                  <div className="flex flex-wrap gap-2 mt-1.5">
                    {[
                      ['transit', '线路机 (骨干 VPS)'],
                      ['residential', '原生家宽直连'],
                      ['chain', '链式中继 (骨干 → 家宽)'],
                    ].map(([k, v]) => (
                      <label
                        key={k}
                        className="border border-slate-200 rounded-md px-2.5 py-1 text-xs cursor-pointer flex items-center gap-1.5 hover:bg-slate-50"
                      >
                        <input
                          type="checkbox"
                          checked={(form.filter.kinds || []).includes(k)}
                          onChange={() => toggle('kinds', k)}
                          className="rounded text-[#0f172a]"
                        />
                        <span>{v}</span>
                      </label>
                    ))}
                  </div>
                </div>

                <div className="flex flex-wrap items-center gap-5 text-xs pt-1">
                  <label className="flex items-center gap-2 cursor-pointer text-slate-700">
                    <input
                      type="checkbox"
                      checked={!!(form.filter.clean_only || form.filter.exclude_china_leak)}
                      onChange={(e) =>
                        patchFilter({ clean_only: e.target.checked, exclude_china_leak: e.target.checked })
                      }
                      className="rounded border-slate-300 text-[#0f172a]"
                    />
                    <span>排除送中节点 (只保留纯净出口)</span>
                  </label>

                  <label className="flex items-center gap-2 cursor-pointer text-slate-700">
                    <input
                      type="checkbox"
                      checked={!!form.filter.china_leak_only}
                      onChange={(e) =>
                        patchFilter({ china_leak_only: e.target.checked, clean_only: !e.target.checked })
                      }
                      className="rounded border-slate-300 text-red-600"
                    />
                    <span>仅包含送中节点 (送中隔离池)</span>
                  </label>
                </div>
              </div>
            )}
          </div>

          <div className="flex flex-wrap items-center justify-between gap-2 pt-2 border-t border-slate-200">
            <button type="button" onClick={doPreview} disabled={busy} className="ashan-btn ashan-btn-secondary">
              <Search className="w-3.5 h-3.5 text-slate-600" />
              <span>预览命中节点</span>
            </button>

            <div className="flex items-center gap-2">
              <button type="button" onClick={() => setForm(null)} className="ashan-btn ashan-btn-secondary">
                取消
              </button>
              <button
                type="button"
                onClick={() => submitSingle(form)}
                disabled={busy}
                className="ashan-btn ashan-btn-primary"
              >
                <Save className="w-3.5 h-3.5" />
                <span>保存并发布该组</span>
              </button>
            </div>
          </div>

          {preview && (
            <div className="text-xs bg-white border border-slate-200 rounded-md p-3 max-h-40 overflow-y-auto space-y-1">
              <strong className="text-[#0f172a] font-mono tabular-nums">命中 {preview.count} 个原子节点：</strong>
              <div className="grid grid-cols-1 sm:grid-cols-2 gap-1 pt-1">
                {preview.nodes.map((n) => (
                  <p className="text-slate-600 text-[11px] font-mono truncate py-0.5" key={n.id}>
                    {n.name}
                  </p>
                ))}
              </div>
            </div>
          )}
        </div>
      )}

      {/* 6. Node Metadata Maintenance */}
      <details className="border-t border-slate-200 pt-3">
        <summary className="cursor-pointer text-xs font-semibold text-slate-700 hover:text-[#0f172a] flex items-center justify-between">
          <span>节点 NAT / VPS / 标签元数据维护（{atoms.length} 个原子节点）</span>
          <span className="text-[11px] text-slate-500">展开/折叠</span>
        </summary>
        <div className="mt-2 max-h-48 overflow-auto space-y-1 bg-slate-50 p-2 rounded-md border border-slate-200">
          {atoms.map((n) => (
            <div key={n.id} className="flex items-center justify-between border-b border-slate-100 py-1 text-xs gap-2">
              <span className="truncate text-slate-700">
                {n.name} · <span className="font-mono text-[11px] text-slate-500">{n.infra_type || '未分类'}</span>
                {n.tags && n.tags.length > 0 && (
                  <span className="text-[11px] text-[#2563eb] ml-1 font-mono">[{asText(n.tags)}]</span>
                )}
              </span>
              <button
                type="button"
                className="text-[#2563eb] hover:underline shrink-0 text-[11px] font-semibold"
                onClick={() => {
                  setMetadataNode(n);
                  setMetadataType(n.infra_type || '');
                  setMetadataTags(asText(n.tags));
                }}
              >
                标记属性
              </button>
            </div>
          ))}
        </div>
      </details>

      {metadataNode && (
        <div className="border border-slate-300 rounded-md bg-slate-50 p-3.5 space-y-2.5 text-xs">
          <strong className="text-[#0f172a]">编辑节点元数据：{metadataNode.name}</strong>
          <div className="grid grid-cols-1 sm:grid-cols-2 gap-2">
            <select
              className="ashan-select"
              value={metadataType}
              onChange={(e) => setMetadataType(e.target.value)}
            >
              <option value="">未分类基础设施</option>
              {infraOptions.map(([v, label]) => (
                <option value={v} key={v}>
                  {label}
                </option>
              ))}
            </select>
            <input
              className="ashan-input"
              value={metadataTags}
              onChange={(e) => setMetadataTags(e.target.value)}
              placeholder="标签，逗号分隔"
            />
          </div>
          <div className="flex gap-2 justify-end">
            <button type="button" onClick={() => setMetadataNode(null)} className="ashan-btn ashan-btn-secondary">
              取消
            </button>
            <button type="button" onClick={saveMeta} className="ashan-btn ashan-btn-primary">
              保存元数据
            </button>
          </div>
        </div>
      )}
    </section>
  );
};
