import React, { useState, useEffect, useMemo, useCallback } from 'react';
import {
  X,
  RefreshCw,
  Layers,
  FileCode,
  ShieldCheck,
  Lock,
  Plus,
  Check,
  Copy,
  Search,
  ChevronDown,
  ChevronUp,
  Zap,
  Globe,
  Trash2,
  Tag,
  ArrowRight,
  Sliders,
  ExternalLink,
  AlertTriangle,
} from 'lucide-react';
import { api } from '../api/client';
import { ConfirmActionButton } from './ConfirmActionButton';
import { useFeedback } from '../context/FeedbackContext';
import { flagOf } from './records/format';
import type {
  SubscriptionInspectResponse,
  GroupInspectItem,
  AtomNode,
  CustomGroupDef,
  VerifySubscriptionResponse,
} from '../types';

interface SubscriptionTopologyDrawerProps {
  subscriptionName: string | null;
  availableSubscriptions?: string[];
  onClose: () => void;
  onSelectSubscription?: (name: string) => void;
}

export const SubscriptionTopologyDrawer: React.FC<SubscriptionTopologyDrawerProps> = ({
  subscriptionName,
  availableSubscriptions,
  onClose,
  onSelectSubscription,
}) => {
  const { pushActivity } = useFeedback();
  const [currentSub, setCurrentSub] = useState<string>(subscriptionName || '');
  const [subList, setSubList] = useState<string[]>(availableSubscriptions || []);
  const [data, setData] = useState<SubscriptionInspectResponse | null>(null);
  const [verifyData, setVerifyData] = useState<VerifySubscriptionResponse | null>(null);
  const [atoms, setAtoms] = useState<AtomNode[]>([]);
  const [loading, setLoading] = useState(false);
  const [verifyLoading, setVerifyLoading] = useState(false);
  const [error, setError] = useState<string | null>(null);

  const [activeTab, setActiveTab] = useState<'groups' | 'verify' | 'rules'>('groups');
  const [groupFilter, setGroupFilter] = useState<'all' | 'self' | 'external' | 'app'>('all');
  const [searchQuery, setSearchQuery] = useState('');
  const [expandedGroups, setExpandedGroups] = useState<Set<string>>(new Set());

  const [pickerGroupId, setPickerGroupId] = useState<string | null>(null);
  const [selectedNodeNames, setSelectedNodeNames] = useState<string[]>([]);
  const [pickerSearch, setPickerSearch] = useState('');
  const [pickerTagFilter, setPickerTagFilter] = useState<string>('all');
  const [savingGroup, setSavingGroup] = useState(false);

  const [tagInputGroupId, setTagInputGroupId] = useState<string | null>(null);
  const [newTagText, setNewTagText] = useState('');
  const [copiedScript, setCopiedScript] = useState(false);

  useEffect(() => {
    if (availableSubscriptions && availableSubscriptions.length > 0) {
      setSubList(availableSubscriptions);
    } else {
      api
        .getSubStoreManifest()
        .then((m) => {
          const names = (m.share_links || []).map((s: any) => s.name).filter(Boolean);
          if (names.length > 0) setSubList(names);
        })
        .catch(() => {});
    }
  }, [availableSubscriptions]);

  useEffect(() => {
    if (subscriptionName && subscriptionName !== currentSub) {
      setCurrentSub(subscriptionName);
    }
  }, [subscriptionName, currentSub]);

  const loadInspect = useCallback(async (name: string) => {
    if (!name) return;
    setLoading(true);
    setError(null);
    try {
      const [res, atomsRes] = await Promise.all([
        api.getSubscriptionInspect(name),
        api.getAtoms({}).catch(() => ({ atoms: [], count: 0, status: '' })),
      ]);
      setData(res);
      setAtoms(atomsRes.atoms || []);
      const firstSelf = res.groups.find((g) => !g.is_external);
      if (firstSelf) {
        setExpandedGroups(new Set([firstSelf.name]));
      }
      setLoading(false);

      setVerifyLoading(true);
      api
        .verifySubscription(name)
        .then((vRes) => {
          if (vRes) setVerifyData(vRes);
        })
        .catch(() => {})
        .finally(() => {
          setVerifyLoading(false);
        });
    } catch (err: any) {
      setError(err.message || '加载订阅拓扑失败');
      setLoading(false);
    }
  }, []);

  useEffect(() => {
    if (currentSub) {
      loadInspect(currentSub);
    }
  }, [currentSub, loadInspect]);

  useEffect(() => {
    const handleKeyDown = (e: KeyboardEvent) => {
      if (e.key === 'Escape') onClose();
    };
    window.addEventListener('keydown', handleKeyDown);
    return () => window.removeEventListener('keydown', handleKeyDown);
  }, [onClose]);

  const toggleGroup = (name: string) => {
    setExpandedGroups((prev) => {
      const next = new Set(prev);
      if (next.has(name)) next.delete(name);
      else next.add(name);
      return next;
    });
  };

  const filteredGroups = useMemo(() => {
    if (!data) return [];
    return data.groups.filter((g) => {
      if (groupFilter === 'self' && g.is_external) return false;
      if (groupFilter === 'external' && !g.is_external) return false;
      if (groupFilter === 'app' && g.category !== 'app_routing') return false;

      if (searchQuery.trim()) {
        const q = searchQuery.toLowerCase();
        const matchName =
          g.name.toLowerCase().includes(q) || (g.display_name || '').toLowerCase().includes(q);
        const matchProxy = g.proxies.some((p) => p.name.toLowerCase().includes(q));
        const matchTag = g.tags.some((t) => t.toLowerCase().includes(q));
        return matchName || matchProxy || matchTag;
      }
      return true;
    });
  }, [data, groupFilter, searchQuery]);

  const handleOpenPicker = (group: GroupInspectItem) => {
    setPickerGroupId(group.name);
    setSelectedNodeNames(group.proxies.map((p) => p.name));
    setPickerSearch('');
    setPickerTagFilter('all');
  };

  const handleTogglePickerNode = (nodeName: string) => {
    setSelectedNodeNames((prev) =>
      prev.includes(nodeName) ? prev.filter((n) => n !== nodeName) : [...prev, nodeName]
    );
  };

  const handleBatchSelectByTag = (tag: string) => {
    const matchingAtoms = atoms.filter((a) => {
      if (tag === 'us_resi') return a.country === 'US' && a.kind === 'residential';
      if (tag === 'jp_resi') return a.country === 'JP' && a.kind === 'residential';
      if (tag === 'transit') return a.kind === 'transit';
      if (tag === 'chain') return a.kind === 'chain';
      if (tag === 'tw') return a.country === 'TW';
      if (tag === 'clean') return !a.china_exit;
      return false;
    });
    const names = matchingAtoms.map((a) => a.name);
    setSelectedNodeNames((prev) => Array.from(new Set([...prev, ...names])));
  };

  const resolveProfile = (sub: string): string => {
    const s = (sub || '').toLowerCase();
    if (s === 'q') return 'q';
    if (s === 'business') return 'business';
    return 'ashan';
  };

  const resolveGroupId = (group: GroupInspectItem): string => {
    if (group.custom_def?.name) return group.custom_def.name;
    if (/^[a-zA-Z][a-zA-Z0-9_-]{0,63}$/.test(group.name)) return group.name;
    const prefix = resolveProfile(currentSub);
    return `${prefix}-custom-${Date.now().toString(36)}`;
  };

  const pickerFilteredAtoms = useMemo(() => {
    const q = pickerSearch.trim().toLowerCase();
    return atoms.filter((a) => {
      if (pickerTagFilter === 'transit' && a.kind !== 'transit') return false;
      if (pickerTagFilter === 'residential' && a.kind !== 'residential') return false;
      if (pickerTagFilter === 'chain' && a.kind !== 'chain') return false;
      if (pickerTagFilter === 'clean' && a.china_exit) return false;
      if (q) {
        return (
          a.name.toLowerCase().includes(q) ||
          a.country.toLowerCase().includes(q) ||
          (a.tags || []).some((t) => t.toLowerCase().includes(q))
        );
      }
      return true;
    });
  }, [atoms, pickerSearch, pickerTagFilter]);

  const handleSavePickerNodes = async (group: GroupInspectItem) => {
    if (selectedNodeNames.length === 0) {
      pushActivity({ level: 'warn', source: '订阅拓扑', title: '手动模式至少需要保留 1 个节点' });
      return;
    }
    setSavingGroup(true);
    try {
      const profile = resolveProfile(currentSub);
      const gid = resolveGroupId(group);
      const def: CustomGroupDef = {
        ...(group.custom_def || {}),
        name: gid,
        display_name: group.display_name || group.name,
        enabled: true,
        type: group.custom_def?.type || group.type || 'select',
        filter: {
          ...(group.custom_def?.filter || {}),
          mode: 'manual',
          node_ids: selectedNodeNames,
        },
      };
      await api.createPolicyGroup(def, profile);
      setPickerGroupId(null);
      await loadInspect(currentSub);
      pushActivity({ level: 'success', source: '订阅拓扑', title: `已保存分组「${group.display_name}」节点列表` });
    } catch (err: any) {
      pushActivity({
        level: 'error',
        source: '订阅拓扑',
        title: '保存分组节点失败',
        detail: err.message || '未知错误',
      });
    } finally {
      setSavingGroup(false);
    }
  };

  const handleRemoveNode = async (group: GroupInspectItem, proxyName: string) => {
    const remaining = group.proxies.map((p) => p.name).filter((n) => n !== proxyName);
    if (remaining.length === 0) {
      pushActivity({
        level: 'warn',
        source: '订阅拓扑',
        title: '至少需保留 1 个节点',
        detail: '如需停用整个分组，请在策略编排工坊中操作。',
      });
      return;
    }
    try {
      const profile = resolveProfile(currentSub);
      const gid = resolveGroupId(group);
      const def: CustomGroupDef = {
        ...(group.custom_def || {}),
        name: gid,
        display_name: group.display_name,
        enabled: true,
        type: group.custom_def?.type || group.type || 'select',
        filter: {
          ...(group.custom_def?.filter || {}),
          mode: 'manual',
          node_ids: remaining,
        },
      };
      await api.createPolicyGroup(def, profile);
      await loadInspect(currentSub);
      pushActivity({ level: 'info', source: '订阅拓扑', title: `已从「${group.display_name}」移除 ${proxyName}` });
    } catch (err: any) {
      pushActivity({ level: 'error', source: '订阅拓扑', title: '移除节点失败', detail: err.message });
    }
  };

  const handleAddTag = async (group: GroupInspectItem) => {
    const tagVal = newTagText.trim();
    if (!tagVal) return;
    try {
      const profile = resolveProfile(currentSub);
      const gid = resolveGroupId(group);
      const baseCustom = group.custom_def;
      const mergedTags = Array.from(new Set([...(baseCustom?.tags || []), tagVal]));
      const fallbackFilter = baseCustom?.filter || {
        mode: 'manual' as const,
        node_ids: group.proxies.map((p) => p.name).filter(Boolean),
      };
      const def: CustomGroupDef = {
        ...(baseCustom || {}),
        name: gid,
        display_name: group.display_name || group.name,
        enabled: baseCustom?.enabled ?? true,
        type: baseCustom?.type || group.type || 'select',
        tags: mergedTags,
        filter: fallbackFilter,
      };
      await api.createPolicyGroup(def, profile);
      setTagInputGroupId(null);
      setNewTagText('');
      await loadInspect(currentSub);
      pushActivity({ level: 'success', source: '订阅拓扑', title: `已添加标签 ${tagVal}` });
    } catch (err: any) {
      pushActivity({
        level: 'error',
        source: '订阅拓扑',
        title: '保存标签失败',
        detail: err.message || '未知错误',
      });
    }
  };

  const handleCopyScript = (text: string) => {
    navigator.clipboard.writeText(text);
    setCopiedScript(true);
    setTimeout(() => setCopiedScript(false), 2000);
  };

  if (!subscriptionName) return null;

  return (
    <div className="fixed inset-0 z-50 flex justify-end">
      <div className="fixed inset-0 bg-[#0f172a]/25" onClick={onClose} />

      <div className="relative w-full sm:max-w-3xl md:max-w-4xl bg-white h-full shadow-2xl flex flex-col z-10 border-l border-slate-200">
        {/* 1. Header Bar */}
        <div className="px-4 py-3 border-b border-slate-200 bg-slate-50 flex flex-col gap-2.5 shrink-0">
          <div className="flex items-center justify-between gap-2">
            <div className="flex items-center space-x-2">
              <Layers className="w-4 h-4 text-[#0f172a]" />
              <h2 className="text-[14px] font-bold text-[#0f172a]">订阅分组与分流拓扑透视</h2>
              <span className="ashan-badge badge-pending font-mono">{currentSub}</span>
            </div>

            <div className="flex items-center space-x-2">
              <button
                type="button"
                onClick={() => loadInspect(currentSub)}
                disabled={loading}
                title="刷新拓扑"
                className="ashan-btn ashan-btn-secondary px-2"
              >
                <RefreshCw className={`w-3.5 h-3.5 ${loading ? 'animate-spin' : ''}`} />
              </button>
              <button type="button" onClick={onClose} title="关闭" className="ashan-btn ashan-btn-secondary px-2">
                <X className="w-3.5 h-3.5" />
              </button>
            </div>
          </div>

          <div className="flex flex-wrap items-center justify-between gap-2 pt-2 border-t border-slate-200/70 text-xs">
            <div className="ashan-segmented">
              {subList.map((sub) => (
                <button
                  key={sub}
                  type="button"
                  onClick={() => {
                    setCurrentSub(sub);
                    if (onSelectSubscription) onSelectSubscription(sub);
                  }}
                  className={`ashan-seg-option font-mono ${currentSub === sub ? 'is-active' : ''}`}
                >
                  {sub}
                </button>
              ))}
            </div>

            {data && (
              <div className="flex items-center space-x-2 text-[11px] font-mono tabular-nums">
                <span className="ashan-badge badge-draft">总代理 {data.total_proxies}</span>
                <span className="ashan-badge badge-official">自建组 {data.self_groups}</span>
                <span className="ashan-badge badge-pending">外部组 {data.ext_groups}</span>
                <span className="ashan-badge badge-draft">规则 {data.rules.length}</span>
              </div>
            )}
          </div>
        </div>

        {/* 2. Tab Navigation */}
        <div className="flex border-b border-slate-200 bg-white px-4 overflow-x-auto shrink-0 gap-2">
          <button
            type="button"
            onClick={() => setActiveTab('groups')}
            className={`py-2.5 px-3 text-xs font-bold border-b-2 flex items-center space-x-1.5 whitespace-nowrap transition ${
              activeTab === 'groups'
                ? 'border-[#0f172a] text-[#0f172a]'
                : 'border-transparent text-slate-500 hover:text-slate-800'
            }`}
          >
            <Sliders className="w-3.5 h-3.5" />
            <span>策略分组矩阵</span>
            {data && (
              <span className="ashan-badge badge-draft font-mono tabular-nums">{data.total_groups}</span>
            )}
          </button>

          <button
            type="button"
            onClick={() => setActiveTab('verify')}
            className={`py-2.5 px-3 text-xs font-bold border-b-2 flex items-center space-x-1.5 whitespace-nowrap transition ${
              activeTab === 'verify'
                ? 'border-[#0f172a] text-[#0f172a]'
                : 'border-transparent text-slate-500 hover:text-slate-800'
            }`}
          >
            <ShieldCheck className="w-3.5 h-3.5" />
            <span>双域名与质量验证</span>
            {verifyLoading ? (
              <RefreshCw className="w-3 h-3 animate-spin text-blue-600" />
            ) : verifyData ? (
              <span className={`ashan-badge ${verifyData.all_domains_reachable ? 'badge-official' : 'badge-danger'}`}>
                {verifyData.all_domains_reachable ? '全部连通' : '存在异常'}
              </span>
            ) : null}
          </button>

          <button
            type="button"
            onClick={() => setActiveTab('rules')}
            className={`py-2.5 px-3 text-xs font-bold border-b-2 flex items-center space-x-1.5 whitespace-nowrap transition ${
              activeTab === 'rules'
                ? 'border-[#0f172a] text-[#0f172a]'
                : 'border-transparent text-slate-500 hover:text-slate-800'
            }`}
          >
            <FileCode className="w-3.5 h-3.5" />
            <span>分流规则与脚本</span>
            {data && (
              <span className="ashan-badge badge-draft font-mono tabular-nums">{data.rules.length}</span>
            )}
          </button>
        </div>

        {/* 3. Main Content */}
        <div className="flex-1 overflow-y-auto p-4 space-y-3.5 bg-[#f8fafc]">
          {loading && (
            <div className="flex flex-col items-center justify-center py-16 text-slate-500 space-y-2">
              <RefreshCw className="w-6 h-6 animate-spin text-[#0f172a]" />
              <p className="text-xs">正在解析订阅拓扑...</p>
            </div>
          )}

          {error && (
            <div className="p-3 rounded-md bg-red-50 border border-red-200 text-red-800 text-xs">
              <strong>加载出错:</strong> {error}
            </div>
          )}

          {!loading && data && activeTab === 'groups' && (
            <div className="space-y-3">
              <div className="ashan-toolbar justify-between">
                <div className="ashan-segmented">
                  {[
                    { id: 'all', label: `全部 (${data.groups.length})` },
                    { id: 'self', label: `内部自建 (${data.self_groups})` },
                    { id: 'external', label: `外部默认 (${data.ext_groups})` },
                    { id: 'app', label: '应用分流' },
                  ].map((btn) => (
                    <button
                      key={btn.id}
                      type="button"
                      onClick={() => setGroupFilter(btn.id as any)}
                      className={`ashan-seg-option ${groupFilter === btn.id ? 'is-active' : ''}`}
                    >
                      {btn.label}
                    </button>
                  ))}
                </div>

                <div className="relative w-full sm:w-64">
                  <Search className="w-3.5 h-3.5 text-slate-400 absolute left-2.5 top-2.5" />
                  <input
                    type="text"
                    placeholder="搜索策略组、节点名或标签..."
                    value={searchQuery}
                    onChange={(e) => setSearchQuery(e.target.value)}
                    className="ashan-input pl-8"
                  />
                </div>
              </div>

              <div className="space-y-2.5">
                {filteredGroups.map((group) => {
                  const isExpanded = expandedGroups.has(group.name);
                  const isPickerOpen = pickerGroupId === group.name;

                  return (
                    <div key={group.name} className="ashan-card transition">
                      <div className="p-3.5 flex flex-col md:flex-row md:items-center justify-between gap-2.5">
                        <div className="space-y-1.5 flex-1">
                          <div className="flex flex-wrap items-center gap-2">
                            <span className="font-bold text-[#0f172a] text-[13px]">{group.display_name}</span>
                            <span className="text-[11px] font-mono text-slate-500">({group.name})</span>

                            {!group.is_external ? (
                              <span className="ashan-badge badge-official">
                                <ShieldCheck className="w-3 h-3 mr-1" />
                                自建·可配置
                              </span>
                            ) : (
                              <span className="ashan-badge badge-draft">
                                <Lock className="w-3 h-3 mr-1" />
                                外部·只读
                              </span>
                            )}

                            <span className="ashan-badge badge-pending font-mono uppercase">{group.type}</span>

                            {group.rule_count > 0 && (
                              <span className="ashan-badge badge-draft font-mono tabular-nums">
                                {group.rule_count} 条规则
                              </span>
                            )}
                          </div>

                          <div className="flex flex-wrap items-center gap-1.5">
                            {group.tags.map((t, idx) => (
                              <span key={idx} className="ashan-badge badge-draft">
                                <Tag className="w-2.5 h-2.5 mr-1 text-slate-500" />
                                <span>{t}</span>
                              </span>
                            ))}

                            {!group.is_external && tagInputGroupId !== group.name && (
                              <button
                                type="button"
                                onClick={() => {
                                  setTagInputGroupId(group.name);
                                  setNewTagText('');
                                }}
                                className="text-[11px] px-1.5 py-0.5 rounded text-[#2563eb] hover:bg-blue-50 font-medium"
                              >
                                + 标签
                              </button>
                            )}

                            {tagInputGroupId === group.name && (
                              <div className="inline-flex items-center space-x-1">
                                <input
                                  type="text"
                                  placeholder="新标签"
                                  value={newTagText}
                                  onChange={(e) => setNewTagText(e.target.value)}
                                  className="ashan-input h-7 w-24 text-[11px]"
                                />
                                <button
                                  type="button"
                                  onClick={() => handleAddTag(group)}
                                  className="ashan-btn ashan-btn-primary h-7 px-2 text-[11px]"
                                >
                                  保存
                                </button>
                                <button
                                  type="button"
                                  onClick={() => setTagInputGroupId(null)}
                                  className="ashan-btn ashan-btn-secondary h-7 px-2 text-[11px]"
                                >
                                  取消
                                </button>
                              </div>
                            )}
                          </div>
                        </div>

                        <div className="flex items-center space-x-2 self-start md:self-auto">
                          {!group.is_external && (
                            <button
                              type="button"
                              onClick={() => (isPickerOpen ? setPickerGroupId(null) : handleOpenPicker(group))}
                              className="ashan-btn ashan-btn-primary h-7 px-2.5 text-[11px]"
                            >
                              <Plus className="w-3.5 h-3.5" />
                              <span>勾选节点</span>
                            </button>
                          )}

                          <button
                            type="button"
                            onClick={() => toggleGroup(group.name)}
                            className="ashan-btn ashan-btn-secondary h-7 px-2.5 text-[11px] font-mono tabular-nums"
                          >
                            <span>{group.proxy_count} 节点</span>
                            {isExpanded ? <ChevronUp className="w-3.5 h-3.5" /> : <ChevronDown className="w-3.5 h-3.5" />}
                          </button>
                        </div>
                      </div>

                      {isPickerOpen && (
                        <div className="p-3.5 bg-slate-50 border-t border-slate-200 space-y-2.5">
                          <div className="flex flex-wrap items-center justify-between gap-2">
                            <span className="text-xs font-bold text-[#0f172a]">节点快捷勾选面板</span>

                            <div className="flex flex-wrap items-center gap-1.5 text-[11px]">
                              <button
                                type="button"
                                onClick={() => handleBatchSelectByTag('us_resi')}
                                className="ashan-btn ashan-btn-secondary h-7 px-2 text-[11px]"
                              >
                                US 家宽
                              </button>
                              <button
                                type="button"
                                onClick={() => handleBatchSelectByTag('jp_resi')}
                                className="ashan-btn ashan-btn-secondary h-7 px-2 text-[11px]"
                              >
                                JP 家宽
                              </button>
                              <button
                                type="button"
                                onClick={() => handleBatchSelectByTag('transit')}
                                className="ashan-btn ashan-btn-secondary h-7 px-2 text-[11px]"
                              >
                                线路骨干
                              </button>
                              <button
                                type="button"
                                onClick={() => handleBatchSelectByTag('chain')}
                                className="ashan-btn ashan-btn-secondary h-7 px-2 text-[11px]"
                              >
                                链式中继
                              </button>
                            </div>
                          </div>

                          <div className="flex flex-wrap items-center gap-2">
                            <div className="relative flex-1 min-w-[180px]">
                              <Search className="w-3.5 h-3.5 text-slate-400 absolute left-2.5 top-2.5" />
                              <input
                                type="text"
                                placeholder="搜索节点名 / 国家 / 标签..."
                                value={pickerSearch}
                                onChange={(e) => setPickerSearch(e.target.value)}
                                className="ashan-input pl-8"
                              />
                            </div>
                            <select
                              value={pickerTagFilter}
                              onChange={(e) => setPickerTagFilter(e.target.value)}
                              className="ashan-select w-40"
                            >
                              <option value="all">全部节点 ({atoms.length})</option>
                              <option value="transit">仅骨干专线</option>
                              <option value="residential">仅原生家宽</option>
                              <option value="chain">仅链式中继</option>
                              <option value="clean">仅不送中</option>
                            </select>
                          </div>

                          <div className="max-h-52 overflow-y-auto bg-white rounded-md border border-slate-200 p-2 divide-y divide-slate-100 text-xs">
                            {pickerFilteredAtoms.map((atom) => {
                              const isChecked = selectedNodeNames.includes(atom.name);
                              return (
                                <label
                                  key={atom.id || atom.name}
                                  className="flex items-center justify-between p-1.5 hover:bg-slate-50 rounded cursor-pointer"
                                >
                                  <div className="flex items-center space-x-2">
                                    <input
                                      type="checkbox"
                                      checked={isChecked}
                                      onChange={() => handleTogglePickerNode(atom.name)}
                                      className="rounded border-slate-300 text-[#0f172a]"
                                    />
                                    <span className="font-medium text-[#0f172a]">{atom.name}</span>
                                    <span className="ashan-badge badge-draft font-mono">{atom.kind}</span>
                                  </div>
                                  <div className="flex items-center space-x-2 text-[11px] font-mono tabular-nums text-slate-500">
                                    <span className="ashan-badge badge-void font-mono">{flagOf(atom.country)}</span>
                                    <span className={atom.online ? 'text-emerald-700 font-bold' : 'text-slate-400'}>
                                      {atom.online ? `${atom.latency_ms}ms` : '离线'}
                                    </span>
                                  </div>
                                </label>
                              );
                            })}
                          </div>

                          <div className="flex items-center justify-between pt-1">
                            <span className="text-[11px] text-slate-600 font-mono tabular-nums">
                              已选 {selectedNodeNames.length} 个节点
                            </span>
                            <div className="flex items-center space-x-2">
                              <button
                                type="button"
                                onClick={() => setPickerGroupId(null)}
                                className="ashan-btn ashan-btn-secondary h-7 px-2.5 text-[11px]"
                              >
                                取消
                              </button>
                              <button
                                type="button"
                                onClick={() => handleSavePickerNodes(group)}
                                disabled={savingGroup}
                                className="ashan-btn ashan-btn-primary h-7 px-2.5 text-[11px]"
                              >
                                {savingGroup ? '保存中...' : '应用并更新'}
                              </button>
                            </div>
                          </div>
                        </div>
                      )}

                      {isExpanded && !isPickerOpen && (
                        <div className="p-3 bg-slate-50 border-t border-slate-200 space-y-2">
                          <div className="text-[11px] font-semibold text-slate-500 flex items-center justify-between font-mono tabular-nums">
                            <span>成员节点 ({group.proxies.length})</span>
                          </div>

                          <div className="grid grid-cols-1 md:grid-cols-2 gap-2 text-xs">
                            {group.proxies.map((p, idx) => (
                              <div
                                key={idx}
                                className="p-2 bg-white border border-slate-200 rounded-md flex items-center justify-between"
                              >
                                <div className="space-y-0.5 truncate pr-2">
                                  <div className="flex items-center space-x-1.5 truncate">
                                    <span
                                      className={`w-2 h-2 rounded-full shrink-0 ${
                                        p.online !== false ? 'bg-emerald-600' : 'bg-slate-300'
                                      }`}
                                    />
                                    <span className="font-medium text-[#0f172a] truncate" title={p.name}>
                                      {p.name}
                                    </span>
                                  </div>
                                  <div className="flex items-center space-x-1.5 text-[11px] text-slate-500 font-mono tabular-nums">
                                    <span className={`ashan-badge ${p.is_self_hosted ? 'badge-official' : 'badge-draft'}`}>
                                      {p.is_self_hosted ? '自建' : '外部'}
                                    </span>
                                    <span className="ashan-badge badge-void font-mono">{flagOf(p.country)}</span>
                                    {p.latency_ms > 0 && <span>{p.latency_ms}ms</span>}
                                  </div>
                                </div>

                                {!group.is_external && (
                                  <ConfirmActionButton
                                    onConfirm={() => handleRemoveNode(group, p.name)}
                                    confirmLabel="移除?"
                                    title="从分组移除"
                                    className="p-1 rounded text-slate-400 hover:text-red-600 hover:bg-red-50 transition"
                                  >
                                    <Trash2 className="w-3.5 h-3.5" />
                                  </ConfirmActionButton>
                                )}
                              </div>
                            ))}
                          </div>
                        </div>
                      )}
                    </div>
                  );
                })}
              </div>
            </div>
          )}

          {/* Tab 2: Verify */}
          {!loading && activeTab === 'verify' && (
            <div className="space-y-3.5">
              {!verifyData ? (
                <div className="ashan-card p-6 text-center space-y-2">
                  <ShieldCheck className="w-6 h-6 text-slate-500 mx-auto" />
                  <p className="text-xs font-semibold text-slate-700">正在生成双域名检验报告...</p>
                </div>
              ) : (
                <>
                  <div className="ashan-card p-3.5 space-y-3">
                    <div className="flex items-center justify-between border-b border-slate-100 pb-2">
                      <div className="flex items-center space-x-2">
                        <Globe className="w-4 h-4 text-[#0f172a]" />
                        <h3 className="text-xs font-bold text-[#0f172a]">分发域名连通性检验</h3>
                      </div>
                      <span
                        className={`ashan-badge font-mono ${
                          verifyData.all_domains_reachable ? 'badge-official' : 'badge-danger'
                        }`}
                      >
                        {verifyData.all_domains_reachable ? '全部域名连通' : '存在不可达域名'}
                      </span>
                    </div>

                    <div className="grid grid-cols-1 md:grid-cols-2 gap-3">
                      {(verifyData.domains_check || []).map((d) => (
                        <div
                          key={d.domain}
                          className={`p-3 rounded-md border space-y-2 ${
                            d.reachable ? 'bg-slate-50 border-slate-200' : 'bg-red-50 border-red-200'
                          }`}
                        >
                          <div className="flex items-center justify-between">
                            <span className="font-bold text-xs text-[#0f172a] font-mono">{d.domain}</span>
                            <span
                              className={`ashan-badge font-mono ${d.reachable ? 'badge-official' : 'badge-danger'}`}
                            >
                              {d.reachable ? `HTTP ${d.status_code || 200}` : '不可达'}
                            </span>
                          </div>

                          <div className="flex items-center justify-between text-[11px] font-mono tabular-nums text-slate-600">
                            <span>
                              时延:{' '}
                              <strong className="text-[#0f172a]">
                                {d.latency_ms > 0 ? `${d.latency_ms} ms` : '—'}
                              </strong>
                            </span>
                            <span className={d.possible_gfw ? 'text-red-700 font-semibold' : 'text-emerald-700 font-semibold'}>
                              {d.possible_gfw ? '疑似拦截' : '正常放行'}
                            </span>
                          </div>

                          <div className="pt-1.5 border-t border-slate-200/70 flex items-center justify-between text-[11px]">
                            <span className="text-slate-500 font-mono truncate max-w-xs">{d.url}</span>
                            <a
                              href={d.url}
                              target="_blank"
                              rel="noreferrer"
                              className="text-[#2563eb] hover:underline font-semibold flex items-center shrink-0 ml-2"
                            >
                              <span>验证</span>
                              <ExternalLink className="w-3 h-3 ml-0.5" />
                            </a>
                          </div>
                        </div>
                      ))}
                    </div>
                  </div>

                  <div className="ashan-card p-3.5 space-y-1.5">
                    <div className="flex items-center space-x-2">
                      <ShieldCheck className="w-4 h-4 text-[#0f172a]" />
                      <h4 className="text-xs font-bold text-[#0f172a]">订阅合成校验结论</h4>
                    </div>
                    <p className="text-[11px] text-slate-600">{verifyData.summary || '订阅拓扑校验完成'}</p>
                    <div className="flex flex-wrap items-center gap-3 text-[11px] font-mono tabular-nums pt-1 text-slate-600">
                      <span>总代理: {verifyData.total_proxies ?? 0}</span>
                      <span>骨干在线: {verifyData.self_nodes_online ?? 0}</span>
                      <span>家宽中继正常: {verifyData.self_nodes_residential_chained ?? 0}</span>
                    </div>
                  </div>

                  {verifyData.group_counts && (
                    <div className="ashan-card p-3.5 space-y-2.5">
                      <div className="flex items-center justify-between border-b border-slate-100 pb-2">
                        <h4 className="text-xs font-bold text-[#0f172a]">策略组引用完整性</h4>
                        <span className="ashan-badge badge-pending font-mono tabular-nums">
                          {Object.keys(verifyData.group_counts || {}).length} 组
                        </span>
                      </div>

                      {verifyData.dangling_references && Object.keys(verifyData.dangling_references).length > 0 && (
                        <div className="p-2.5 bg-amber-50 border border-amber-200 rounded-md text-[11px] text-amber-900 space-y-1">
                          <div className="font-bold flex items-center">
                            <AlertTriangle className="w-3.5 h-3.5 mr-1 text-amber-600" />
                            <span>发现空引用或悬空依赖:</span>
                          </div>
                          {Object.entries(verifyData.dangling_references).map(([grp, refs]) => (
                            <div key={grp} className="font-mono">
                              [{grp}]: {refs.join(', ')}
                            </div>
                          ))}
                        </div>
                      )}

                      <div className="grid grid-cols-2 sm:grid-cols-3 md:grid-cols-4 gap-2 font-mono text-[11px] tabular-nums max-h-56 overflow-y-auto">
                        {Object.entries(verifyData.group_counts || {}).map(([grpName, count]) => (
                          <div
                            key={grpName}
                            className="p-2 bg-slate-50 border border-slate-200 rounded-md flex items-center justify-between"
                          >
                            <span className="truncate pr-1 font-medium text-slate-700" title={grpName}>
                              {grpName}
                            </span>
                            <span className="ashan-badge badge-pending shrink-0">{count}</span>
                          </div>
                        ))}
                      </div>
                    </div>
                  )}

                  <div className="ashan-card p-3.5 space-y-2.5">
                    <div className="flex items-center justify-between border-b border-slate-100 pb-2">
                      <h4 className="text-xs font-bold text-[#0f172a]">自建节点状态</h4>
                      <span className="text-[11px] font-mono tabular-nums text-slate-600">
                        可用 {(verifyData.self_nodes_online || 0) + (verifyData.self_nodes_residential_chained || 0)} /{' '}
                        {verifyData.self_nodes_count || 0}
                      </span>
                    </div>

                    <div className="divide-y divide-slate-100 border border-slate-200 rounded-md overflow-hidden font-mono text-[11px] tabular-nums">
                      {(verifyData.self_nodes || []).map((node, i) => (
                        <div key={i} className="p-2.5 bg-white hover:bg-slate-50 flex items-center justify-between">
                          <div className="flex items-center space-x-2 truncate pr-2">
                            <span
                              className={`w-2 h-2 rounded-full shrink-0 ${
                                node.online ? 'bg-emerald-600' : 'bg-amber-500'
                              }`}
                            />
                            <span className="font-bold text-[#0f172a] truncate">{node.name}</span>
                            {node.node_type && <span className="ashan-badge badge-draft">{node.node_type}</span>}
                          </div>
                          <div className="flex items-center space-x-3 shrink-0">
                            <span className="text-slate-600">
                              {node.latency_ms > 0 ? `${node.latency_ms} ms` : '—'}
                            </span>
                            <span className={`ashan-badge ${!node.china_exit ? 'badge-official' : 'badge-draft'}`}>
                              {!node.china_exit ? '不送中' : '送中'}
                            </span>
                          </div>
                        </div>
                      ))}
                    </div>
                  </div>
                </>
              )}
            </div>
          )}

          {/* Tab 3: Rules & Script */}
          {!loading && data && activeTab === 'rules' && (
            <div className="space-y-3.5">
              {/* SubStore Script Source (Light Read-Only Code Box) */}
              <div className="ashan-card p-3.5 space-y-2.5">
                <div className="flex items-center justify-between border-b border-slate-100 pb-2">
                  <div className="flex items-center space-x-2">
                    <FileCode className="w-4 h-4 text-[#0f172a]" />
                    <h3 className="text-xs font-bold text-[#0f172a] font-mono">Script Operator</h3>
                  </div>

                  <button
                    type="button"
                    onClick={() => handleCopyScript(data.routing_script || '// 无脚本')}
                    className="ashan-btn ashan-btn-secondary h-7 px-2.5 text-[11px]"
                  >
                    {copiedScript ? <Check className="w-3.5 h-3.5 text-emerald-700" /> : <Copy className="w-3.5 h-3.5" />}
                    <span>{copiedScript ? '已复制' : '复制脚本'}</span>
                  </button>
                </div>

                <pre className="p-3 bg-slate-50 rounded-md font-mono text-[11px] text-[#0f172a] overflow-x-auto max-h-72 border border-slate-200 leading-relaxed select-all">
                  {data.routing_script || '// 当前订阅尚未绑定自定义驱动脚本'}
                </pre>
              </div>

              {/* Clash Rules List */}
              <div className="ashan-card p-3.5 space-y-2.5">
                <div className="flex items-center justify-between border-b border-slate-100 pb-2">
                  <h3 className="text-xs font-bold text-[#0f172a]">Clash 分流规则明细（前 50 条）</h3>
                  <span className="ashan-badge badge-draft font-mono tabular-nums">共 {data.rules.length} 条</span>
                </div>

                <div className="max-h-80 overflow-y-auto divide-y divide-slate-100 border border-slate-200 rounded-md font-mono text-[11px]">
                  {data.rules.slice(0, 50).map((rule, idx) => (
                    <div key={idx} className="p-2 flex items-center justify-between hover:bg-slate-50 bg-white">
                      <div className="flex items-center space-x-2 truncate pr-2">
                        <span className="ashan-badge badge-pending shrink-0">{rule.type}</span>
                        <span className="text-[#0f172a] font-medium truncate" title={rule.payload}>
                          {rule.payload || 'ALL'}
                        </span>
                      </div>
                      <div className="flex items-center space-x-1.5 shrink-0 text-slate-600">
                        <ArrowRight className="w-3 h-3 text-slate-400" />
                        <span className="ashan-badge badge-draft font-bold text-[#0f172a]">{rule.target}</span>
                      </div>
                    </div>
                  ))}
                </div>
              </div>
            </div>
          )}
        </div>
      </div>
    </div>
  );
};
