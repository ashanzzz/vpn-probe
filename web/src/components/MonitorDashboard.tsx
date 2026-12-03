import React, { useState, useEffect, useMemo, useCallback } from 'react';
import {
  CheckCircle2,
  AlertTriangle,
  Globe,
  Layers,
  Home,
  ShieldCheck,
  ShieldAlert,
  Plus,
  ArrowRight,
  TrendingUp,
  Radio,
  Wrench,
  RefreshCw,
  FileText,
} from 'lucide-react';
import { api } from '../api/client';
import { useFeedback } from '../context/FeedbackContext';
import type {
  MonitorStatusMap,
  MonitoredNodeState,
  NodeProbeResult,
  TransitHostGroup,
  AtomNode,
  CustomChainBind,
} from '../types';
import { flagOf } from './records/format';

interface MonitorDashboardProps {
  statusMap: MonitorStatusMap;
  onOpenReport: (node: NodeProbeResult, initialTab?: 'overview' | 'ip_intelligence' | 'history' | 'logs') => void;
  onRetestNode: (node: NodeProbeResult) => Promise<void>;
  onSpeedTestNode: (node: NodeProbeResult) => Promise<void>;
  onOpenHealingWizard: (nodeName: string) => void;
  isInspecting: boolean;
}

export const MonitorDashboard: React.FC<MonitorDashboardProps> = ({
  statusMap,
  onOpenReport,
  onOpenHealingWizard,
  isInspecting,
}) => {
  const { pushActivity } = useFeedback();
  const [residentialAtoms, setResidentialAtoms] = useState<AtomNode[]>([]);
  const [customChains, setCustomChains] = useState<CustomChainBind[]>([]);
  const [subTargets, setSubTargets] = useState<string[]>([]);
  const [loadingAtoms, setLoadingAtoms] = useState(false);

  const [showAddResiModal, setShowAddResiModal] = useState(false);
  const [newResiName, setNewResiName] = useState('');
  const [newResiURL, setNewResiURL] = useState('');
  const [targetSubGroup, setTargetSubGroup] = useState('');
  const [isSubmittingResi, setIsSubmittingResi] = useState(false);

  const fetchResiData = useCallback(async () => {
    setLoadingAtoms(true);
    try {
      const [atomsRes, chainsRes, modeRes] = await Promise.all([
        api.getAtoms({ kind: 'residential' }).catch(() => ({ status: '', count: 0, atoms: [] })),
        api.getCustomChains().catch(() => ({ status: '', count: 0, chains: [] })),
        api.getSubStoreMode().catch(() => ({ subscriptions: [] as string[] })),
      ]);
      setResidentialAtoms(atomsRes.atoms || []);
      setCustomChains(chainsRes.chains || []);
      const subs = (modeRes.subscriptions || []).filter(
        (s) => s && !s.includes('transit') && !s.includes('china-leak')
      );
      setSubTargets(subs);
      setTargetSubGroup((prev) => (prev && subs.includes(prev) ? prev : subs[0] || ''));
    } catch {
      // Graceful fallback
    } finally {
      setLoadingAtoms(false);
    }
  }, []);

  useEffect(() => {
    fetchResiData();
  }, [fetchResiData]);

  type RawNodeEntry = { node: NodeProbeResult; config: MonitoredNodeState['config'] };
  const rawNodes = useMemo<RawNodeEntry[]>(() => {
    return Object.values(statusMap)
      .filter((s) => Boolean(s?.last_result))
      .map((s) => ({ node: s.last_result as NodeProbeResult, config: s.config }));
  }, [statusMap]);

  const transitHostGroups = useMemo<TransitHostGroup[]>(() => {
    const parseHostPortFromURL = (rawUrl?: string): { host: string; port?: number } => {
      if (!rawUrl) return { host: '' };
      const atIdx = rawUrl.indexOf('@');
      if (atIdx === -1) return { host: '' };
      const rest = rawUrl.slice(atIdx + 1);
      const endMatch = rest.search(/[/?#]/);
      const hostPort = endMatch === -1 ? rest : rest.slice(0, endMatch);
      if (hostPort.startsWith('[')) {
        const closeIdx = hostPort.indexOf(']');
        if (closeIdx !== -1) {
          const host = hostPort.slice(1, closeIdx);
          const portPart = hostPort.slice(closeIdx + 1);
          const portMatch = portPart.match(/^:(\d+)/);
          return { host, port: portMatch ? Number(portMatch[1]) : undefined };
        }
      }
      const lastColon = hostPort.lastIndexOf(':');
      if (lastColon !== -1 && /^\d+$/.test(hostPort.slice(lastColon + 1))) {
        return {
          host: hostPort.slice(0, lastColon),
          port: Number(hostPort.slice(lastColon + 1)),
        };
      }
      return { host: hostPort };
    };

    const hostMap = new Map<
      string,
      {
        host_name: string;
        region: string;
        region_flag: string;
        ip: string;
        realityNode?: NodeProbeResult;
        rescueNode?: NodeProbeResult;
        directNodes: NodeProbeResult[];
        lines: Array<{
          name: string;
          vps_id?: string;
          port?: number;
          online?: boolean;
          latency_ms?: number | null;
          status_text?: string;
          node?: NodeProbeResult;
        }>;
      }
    >();

    const getRegionInfo = (name: string, country?: string) => {
      const n = name.toLowerCase();
      const c = (country || '').toUpperCase();
      if (c === 'US' || n.includes('美') || n.includes('us') || n.includes('lax')) {
        return { region: '美国', flag: 'US' };
      }
      if (c === 'JP' || n.includes('日') || n.includes('jp') || n.includes('tokyo')) {
        return { region: '日本', flag: 'JP' };
      }
      if (c === 'HK' || n.includes('港') || n.includes('hk')) {
        return { region: '中国香港', flag: 'HK' };
      }
      if (c === 'SG' || n.includes('新') || n.includes('sg')) {
        return { region: '新加坡', flag: 'SG' };
      }
      if (c === 'TW' || n.includes('台') || n.includes('tw')) {
        return { region: '中国台湾', flag: 'TW' };
      }
      return { region: country || '全球', flag: flagOf(country) };
    };

    const extractHostKey = (n: NodeProbeResult): string => {
      if (n.diagnostic?.target_ip && n.diagnostic.target_ip !== '127.0.0.1') return n.diagnostic.target_ip;
      if (n.exit_ip && n.exit_ip !== '127.0.0.1') return n.exit_ip;
      const parsed = parseHostPortFromURL(n.original_url);
      if (parsed.host) return parsed.host;
      const parts = n.name.split(/[—\-\s]/);
      return parts[0] || n.name;
    };

    rawNodes.forEach(({ node, config }) => {
      const nodeName = node.name || config?.name || '';
      const isResi =
        node.node_type === 'residential' ||
        nodeName.includes('家宽') ||
        nodeName.toLowerCase().includes('resi') ||
        node.category?.includes('家宽');
      if (isResi) return;

      const isTransit =
        node.node_type === 'transit' ||
        config?.is_self === true ||
        node.category?.includes('线路') ||
        /4837|IIJ|Softbank|软银|专线|骨干|Transit|BGP|HKG|NAT/i.test(nodeName);
      if (!isTransit) return;

      const hostKey = extractHostKey(node);
      let entry = hostMap.get(hostKey);
      if (!entry) {
        const { region, flag } = getRegionInfo(node.name, node.exit_country);
        const ipVal =
          node.diagnostic?.target_ip && node.diagnostic.target_ip !== '127.0.0.1'
            ? node.diagnostic.target_ip
            : node.exit_ip || hostKey;
        entry = {
          host_name: node.name.replace(/—.*$/, '').trim() || `Host ${hostKey}`,
          region,
          region_flag: flag,
          ip: ipVal,
          directNodes: [],
          lines: [],
        };
        hostMap.set(hostKey, entry);
      }

      // 仅结构化检查查询参数中的传输/路径参数，禁止整条 URI 裸匹配 ws/443
      const url = node.original_url || '';
      const usesWsTransport =
        /[?&](type|network|security)=ws(&|#|$)/i.test(url) ||
        (/[?&]path=\//i.test(url) && !/[?&](type|network)=(grpc|tcp|kcp|quic|http|xhttp)(&|#|$)/i.test(url));
      const isRescue =
        node.is_rescue === true || /CF-WS|CF_WS/i.test(node.name || '') || usesWsTransport;

      if (isRescue) {
        if (!entry.rescueNode) entry.rescueNode = node;
      } else {
        entry.directNodes.push(node);
        const parsedLine = parseHostPortFromURL(node.original_url);
        entry.lines.push({
          name: node.name,
          vps_id: config?.vps_id || undefined,
          port: parsedLine.port,
          online: node.online,
          latency_ms: node.latency_ms ?? null,
          status_text: node.diagnostic?.status_text,
          node,
        });
        const better =
          !entry.realityNode ||
          (!entry.realityNode.online && node.online) ||
          (entry.realityNode.china_exit && node.online && !node.china_exit);
        if (better) entry.realityNode = node;
      }
    });

    const groups: TransitHostGroup[] = [];
    hostMap.forEach((entry, key) => {
      const directNodes = entry.directNodes;
      const onlineDirect = directNodes.filter((n) => n.online);
      const primary = entry.realityNode || directNodes[0] || entry.rescueNode;
      if (!primary) return;

      const faultOf = (n?: NodeProbeResult) => (n?.diagnostic?.fault_type || '').toLowerCase();
      const blockedNode = directNodes.find((n) => faultOf(n) === 'port_blocked');
      const isPortBlocked = Boolean(blockedNode);
      const isCongested = directNodes.some((n) => faultOf(n) === 'network_congestion');
      const allDirectDown = directNodes.length > 0 && onlineDirect.length === 0;
      const rescueOnline = Boolean(entry.rescueNode?.online);
      const isRescueActive = allDirectDown && rescueOnline;

      let status: 'healthy' | 'china' | 'port_blocked' | 'all_blocked' | 'congested' = 'healthy';
      let status_label = '正常在线';

      if (!allDirectDown && directNodes.length > 0) {
        const onlineAllChinaExit = onlineDirect.every((n) => n.china_exit);
        if (onlineAllChinaExit) {
          status = 'china';
          status_label =
            onlineDirect.length < directNodes.length
              ? `部分离线 (${onlineDirect.length}/${directNodes.length}) · 送中`
              : '送中';
        } else if (onlineDirect.length < directNodes.length) {
          status = isPortBlocked ? 'port_blocked' : 'congested';
          status_label = isPortBlocked
            ? `部分端口阻断 (${onlineDirect.length}/${directNodes.length})`
            : `部分离线 (${onlineDirect.length}/${directNodes.length})`;
        }
      } else if (allDirectDown) {
        if (isRescueActive) {
          status = 'all_blocked';
          status_label = '直连全断 (CF-WS 在线)';
        } else if (isPortBlocked) {
          status = 'port_blocked';
          status_label = '端口阻断';
        } else if (isCongested) {
          status = 'congested';
          status_label = '跨境拥塞';
        } else {
          status = 'all_blocked';
          status_label = '节点离线';
        }
      } else if (primary.china_exit) {
        status = 'china';
        status_label = '送中';
      } else if (!primary.online) {
        status = 'all_blocked';
        status_label = '节点离线';
      }

      groups.push({
        host_id: key,
        host_name: entry.host_name,
        region: entry.region,
        region_flag: entry.region_flag,
        ip: entry.ip,
        status,
        status_label,
        primary_reality: primary,
        rescue_cf_ws: entry.rescueNode,
        is_rescue_active: isRescueActive,
        blocked_node_name: blockedNode?.name,
        lines: entry.lines,
        line_count: entry.lines.length,
      });
    });

    return groups;
  }, [rawNodes]);

  const macroStats = useMemo(() => {
    let transitHealthy = 0;
    let transitChina = 0;
    let transitPortBlocked = 0;
    let transitAllBlocked = 0;

    transitHostGroups.forEach((h) => {
      if (h.status === 'healthy') transitHealthy++;
      else if (h.status === 'china') transitChina++;
      else if (h.status === 'port_blocked') transitPortBlocked++;
      else if (h.status === 'all_blocked' || h.status === 'congested') transitAllBlocked++;
    });

    const resiTotal = residentialAtoms.length;
    const resiClean = residentialAtoms.filter((r) => !r.china_exit).length;
    const resiChained = customChains.length;

    const rttList = residentialAtoms
      .filter((r) => r.online && typeof r.latency_ms === 'number')
      .map((r) => r.latency_ms);
    const avgLatency =
      rttList.length > 0 ? Math.round(rttList.reduce((a, b) => a + b, 0) / rttList.length) : 0;

    return {
      transit: {
        total: transitHostGroups.length,
        healthy: transitHealthy,
        china: transitChina,
        port_blocked: transitPortBlocked,
        all_blocked: transitAllBlocked,
      },
      resi: {
        total: resiTotal,
        clean: resiClean,
        chained: resiChained,
        avg_latency: avgLatency,
      },
    };
  }, [transitHostGroups, residentialAtoms, customChains]);

  const handleAddResi = async (e: React.FormEvent) => {
    e.preventDefault();
    if (!newResiName.trim() || !newResiURL.trim() || !targetSubGroup) return;

    setIsSubmittingResi(true);
    try {
      const existing = await api.getSubStoreNodes(targetSubGroup).catch(() => ({ nodes: [] }));
      const newLink = newResiURL.includes('#')
        ? newResiURL
        : `${newResiURL}#${encodeURIComponent(newResiName)}`;
      const updatedLinks = [...(existing.nodes || []), newLink];

      await api.updateSubStoreNodes(targetSubGroup, updatedLinks);

      setNewResiName('');
      setNewResiURL('');
      setShowAddResiModal(false);
      await fetchResiData();
      pushActivity({
        level: 'success',
        source: '家宽池',
        title: `已添加家宽节点至 ${targetSubGroup}`,
        detail: '已同步至 Sub-Store',
      });
    } catch (err: any) {
      pushActivity({
        level: 'error',
        source: '家宽池',
        title: '添加家宽节点失败',
        detail: err.message,
      });
    } finally {
      setIsSubmittingResi(false);
    }
  };

  return (
    <div className="space-y-4">
      {/* 1. TOP MACRO OVERVIEW BAR */}
      <div className="grid grid-cols-1 lg:grid-cols-2 gap-3">
        {/* Transit Overview Card */}
        <div className="ashan-card p-3.5">
          <div className="flex items-center justify-between pb-2 border-b border-slate-100">
            <div className="flex items-center space-x-2">
              <Radio className="w-4 h-4 text-[#0f172a]" />
              <h3 className="font-bold text-[14px] text-[#0f172a]">骨干专线集群</h3>
            </div>
            <span className="ashan-badge badge-pending font-mono">VLESS Reality</span>
          </div>

          <div className="grid grid-cols-4 gap-2 mt-2.5 text-center">
            <div className="p-2 bg-slate-50 border border-slate-200 rounded-md">
              <div className="text-[11px] text-emerald-700 font-semibold inline-flex items-center justify-center gap-1">
                <CheckCircle2 className="w-3 h-3" />
                <span>正常在线</span>
              </div>
              <div className="text-[16px] font-bold font-mono tabular-nums text-emerald-700 mt-0.5">
                {macroStats.transit.healthy}
              </div>
              <div className="text-[11px] text-slate-500">直连优质</div>
            </div>

            <div className="p-2 bg-slate-50 border border-slate-200 rounded-md">
              <div className="text-[11px] text-amber-700 font-semibold inline-flex items-center justify-center gap-1">
                <span className="font-mono font-bold">CN</span>
                <span>送中路由</span>
              </div>
              <div className="text-[16px] font-bold font-mono tabular-nums text-amber-700 mt-0.5">
                {macroStats.transit.china}
              </div>
              <div className="text-[11px] text-slate-500">重定向 CN</div>
            </div>

            <div className="p-2 bg-slate-50 border border-slate-200 rounded-md">
              <div className="text-[11px] text-amber-800 font-semibold inline-flex items-center justify-center gap-1">
                <AlertTriangle className="w-3 h-3" />
                <span>端口阻断</span>
              </div>
              <div className="text-[16px] font-bold font-mono tabular-nums text-amber-800 mt-0.5">
                {macroStats.transit.port_blocked}
              </div>
              <div className="text-[11px] text-slate-500">可换端口自愈</div>
            </div>

            <div className="p-2 bg-slate-50 border border-slate-200 rounded-md">
              <div className="text-[11px] text-red-700 font-semibold inline-flex items-center justify-center gap-1">
                <ShieldAlert className="w-3 h-3" />
                <span>离线/待测</span>
              </div>
              <div className="text-[16px] font-bold font-mono tabular-nums text-red-700 mt-0.5">
                {macroStats.transit.all_blocked}
              </div>
              <div className="text-[11px] text-slate-500">异常节点</div>
            </div>
          </div>
        </div>

        {/* Residential Overview Card */}
        <div className="ashan-card p-3.5">
          <div className="flex items-center justify-between pb-2 border-b border-slate-100">
            <div className="flex items-center space-x-2">
              <Home className="w-4 h-4 text-[#0f172a]" />
              <h3 className="font-bold text-[14px] text-[#0f172a]">原生家宽矩阵</h3>
            </div>
            <span className="ashan-badge badge-void font-mono">原子库驱动</span>
          </div>

          <div className="grid grid-cols-4 gap-2 mt-2.5 text-center">
            <div className="p-2 bg-slate-50 border border-slate-200 rounded-md">
              <div className="text-[11px] text-slate-600 font-semibold">登记家宽</div>
              <div className="text-[16px] font-bold font-mono tabular-nums text-[#0f172a] mt-0.5">
                {macroStats.resi.total}
              </div>
              <div className="text-[11px] text-slate-500">原子节点</div>
            </div>

            <div className="p-2 bg-slate-50 border border-slate-200 rounded-md">
              <div className="text-[11px] text-emerald-700 font-semibold inline-flex items-center justify-center gap-1">
                <ShieldCheck className="w-3 h-3" />
                <span>NCR 纯净</span>
              </div>
              <div className="text-[16px] font-bold font-mono tabular-nums text-emerald-700 mt-0.5">
                {macroStats.resi.clean}
              </div>
              <div className="text-[11px] text-slate-500">未送中</div>
            </div>

            <div className="p-2 bg-slate-50 border border-slate-200 rounded-md">
              <div className="text-[11px] text-blue-700 font-semibold inline-flex items-center justify-center gap-1">
                <Layers className="w-3 h-3" />
                <span>活跃链路</span>
              </div>
              <div className="text-[16px] font-bold font-mono tabular-nums text-blue-700 mt-0.5">
                {macroStats.resi.chained}
              </div>
              <div className="text-[11px] text-slate-500">中继绑定</div>
            </div>

            <div className="p-2 bg-slate-50 border border-slate-200 rounded-md">
              <div className="text-[11px] text-slate-700 font-semibold inline-flex items-center justify-center gap-1">
                <TrendingUp className="w-3 h-3" />
                <span>平均 RTT</span>
              </div>
              <div className="text-[16px] font-bold font-mono tabular-nums text-[#0f172a] mt-0.5">
                {macroStats.resi.avg_latency > 0 ? macroStats.resi.avg_latency : '—'}
                {macroStats.resi.avg_latency > 0 && <span className="text-[11px] font-normal ml-0.5">ms</span>}
              </div>
              <div className="text-[11px] text-slate-500">端到端</div>
            </div>
          </div>
        </div>
      </div>

      {/* 2. TRANSIT HOST CARDS */}
      <div className="space-y-3">
        <div className="ashan-metric-strip justify-between">
          <div className="flex items-center space-x-2">
            <Radio className="w-4 h-4 text-[#0f172a]" />
            <h2 className="text-[14px] font-bold text-[#0f172a]">自建线路机大盘</h2>
          </div>
          <span className="text-[11px] font-mono tabular-nums text-slate-500">
            {transitHostGroups.length} 台主机 · {transitHostGroups.reduce((a, h) => a + (h.line_count || 1), 0)} 条线路
          </span>
        </div>

        {transitHostGroups.length === 0 ? (
          <div className="p-8 ashan-card text-center space-y-2">
            <Radio className="w-7 h-7 text-slate-400 mx-auto" />
            <p className="text-xs font-semibold text-slate-700">暂无已探测的骨干专线节点</p>
            <p className="text-[11px] text-slate-500">巡检完成后自动聚合呈现，或点击上方「立即巡检」触发。</p>
          </div>
        ) : (
          <div className="grid grid-cols-1 md:grid-cols-2 lg:grid-cols-3 gap-3">
            {transitHostGroups.map((host) => {
              const reality = host.primary_reality;
              const cfWs = host.rescue_cf_ws;
              const blockedTargetName =
                reality?.diagnostic?.fault_type === 'PORT_BLOCKED' ||
                reality?.diagnostic?.fault_type === 'port_blocked'
                  ? reality.name
                  : host.blocked_node_name;
              const isBlocked = Boolean(blockedTargetName);

              const speedMBs = reality?.speed?.speed_mb_s ?? reality?.speed_result?.bandwidth_mb_s ?? 0;
              const speedMbps = reality?.speed?.speed_mbps ?? reality?.speed_result?.bandwidth_mbps ?? speedMBs * 8;
              const isLowSpeed = speedMBs > 0 && speedMbps < 2.5;

              const statusBadgeCls =
                host.status === 'healthy'
                  ? 'badge-official'
                  : host.status === 'china'
                  ? 'badge-draft'
                  : host.status === 'congested'
                  ? 'badge-pending'
                  : 'badge-danger';

              return (
                <div
                  key={host.host_id}
                  className={`ashan-card overflow-hidden flex flex-col transition ${
                    host.is_rescue_active
                      ? 'border-red-500 ring-1 ring-red-200'
                      : isBlocked
                      ? 'border-amber-400'
                      : 'hover:border-slate-300'
                  }`}
                >
                  <div className="p-3 bg-slate-50 border-b border-slate-200 flex items-start justify-between gap-2">
                    <div className="flex items-start space-x-2 min-w-0">
                      <span className="ashan-badge badge-void font-mono mt-0.5 shrink-0">{host.region_flag}</span>
                      <div className="min-w-0">
                        <h3 className="font-bold text-xs text-[#0f172a] truncate">{host.host_name}</h3>
                        <div className="text-[11px] font-mono tabular-nums text-slate-500 mt-0.5">
                          IP: {host.ip}
                        </div>
                        {host.lines && host.lines.length > 0 && (
                          <div className="flex flex-wrap gap-1 mt-1.5">
                            {host.lines.map((l, idx) => {
                              const lineState = l.online === false ? 'down' : l.online ? 'up' : 'unknown';
                              return (
                                <button
                                  type="button"
                                  key={`${l.name}-${idx}`}
                                  onClick={() => l.node && onOpenReport(l.node)}
                                  className={`inline-flex items-center gap-1 px-1.5 py-0.5 rounded border text-[11px] font-mono tabular-nums transition ${
                                    l.node ? 'cursor-pointer hover:border-slate-400' : 'cursor-default'
                                  } ${
                                    lineState === 'down'
                                      ? 'bg-red-50 border-red-200 text-red-700'
                                      : lineState === 'up'
                                      ? 'bg-white border-slate-200 text-slate-700'
                                      : 'bg-white border-slate-200 text-slate-500'
                                  }`}
                                  title={`${l.name} · ${
                                    lineState === 'down'
                                      ? l.status_text
                                        ? `离线（${l.status_text}）`
                                        : '离线'
                                      : l.status_text || (lineState === 'up' ? '在线' : '待测')
                                  }`}
                                >
                                  <span
                                    className={`w-1.5 h-1.5 rounded-full ${
                                      lineState === 'down'
                                        ? 'bg-red-600'
                                        : lineState === 'up'
                                        ? 'bg-emerald-600'
                                        : 'bg-slate-400'
                                    }`}
                                  />
                                  {l.vps_id ? `#${l.vps_id}` : l.name}
                                  {l.port ? `:${l.port}` : ''}
                                  {lineState === 'up' && typeof l.latency_ms === 'number' ? ` ${l.latency_ms}ms` : ''}
                                  {lineState === 'down' ? ' 离线' : ''}
                                </button>
                              );
                            })}
                          </div>
                        )}
                      </div>
                    </div>
                    <span className={`ashan-badge shrink-0 ${statusBadgeCls}`}>{host.status_label}</span>
                  </div>

                  <div className="p-3 space-y-2.5 flex-1">
                    {reality && (
                      <div
                        onClick={() => onOpenReport(reality)}
                        className="p-2.5 bg-slate-50 hover:bg-slate-100 rounded-md border border-slate-200 transition cursor-pointer space-y-1.5"
                      >
                        <div className="flex items-center justify-between gap-2">
                          <div className="flex items-center space-x-1.5">
                            <span
                              className={`w-2 h-2 rounded-full ${reality.online ? 'bg-emerald-600' : 'bg-red-600'}`}
                            />
                            <span className="font-bold text-xs text-[#0f172a]">主力直连线路</span>
                          </div>
                          <span className="ashan-badge badge-pending font-mono">VLESS Reality</span>
                        </div>

                        <div className="flex items-center justify-between text-xs pt-0.5 font-mono tabular-nums">
                          <div className="text-slate-600">
                            RTT:{' '}
                            <span className="font-bold text-[#0f172a]">
                              {reality.latency_ms > 0
                                ? `${reality.latency_ms} ms`
                                : isInspecting
                                ? '探测中...'
                                : '待测'}
                            </span>
                          </div>
                          {speedMBs > 0 ? (
                            isLowSpeed ? (
                              <span className="ashan-badge badge-draft font-mono tabular-nums">
                                {speedMBs.toFixed(1)} MB/s · 严重限速
                              </span>
                            ) : (
                              <span className="text-blue-700 font-semibold">{speedMBs.toFixed(1)} MB/s</span>
                            )
                          ) : (
                            <span className={reality.online ? 'text-emerald-700 font-semibold' : 'text-red-700 font-semibold'}>
                              {reality.online ? '可用' : '离线'}
                            </span>
                          )}
                        </div>
                      </div>
                    )}

                    {cfWs && (() => {
                      const cfWsPortMatch = (cfWs.original_url || '').match(/@(?:\[[^\]]+\]|[^:@/?#]+):(\d+)/);
                      const cfWsPort = cfWsPortMatch ? cfWsPortMatch[1] : '443';
                      return (
                        <div
                          onClick={() => onOpenReport(cfWs)}
                          className={`p-2.5 rounded-md border transition cursor-pointer space-y-1 ${
                            host.is_rescue_active
                              ? 'bg-emerald-50 border-emerald-300'
                              : 'bg-slate-50 border-dashed border-slate-300 hover:bg-slate-100'
                          }`}
                        >
                          <div className="flex items-center justify-between gap-2">
                            <div className="flex items-center space-x-1.5">
                              <ShieldCheck
                                className={`w-3.5 h-3.5 ${host.is_rescue_active ? 'text-emerald-700' : 'text-slate-500'}`}
                              />
                              <span className="font-semibold text-xs text-slate-800">CF-WS 应急救援</span>
                            </div>
                            {host.is_rescue_active ? (
                              <span className="ashan-badge badge-draft">直连全断 · 救援在线</span>
                            ) : (
                              <span className="ashan-badge badge-void font-mono">热备待命</span>
                            )}
                          </div>

                          <div className="flex items-center justify-between text-[11px] font-mono tabular-nums text-slate-600">
                            <span>端口: {cfWsPort} (WS)</span>
                            <span>{host.is_rescue_active ? '可切至 CF-WS' : '直连正常时隐藏'}</span>
                          </div>
                        </div>
                      );
                    })()}

                    {isBlocked && blockedTargetName && (
                      <button
                        type="button"
                        onClick={() => onOpenHealingWizard(blockedTargetName)}
                        className="ashan-btn ashan-btn-danger w-full"
                      >
                        <Wrench className="w-3.5 h-3.5" />
                        <span>启动换端口自愈向导</span>
                      </button>
                    )}
                  </div>

                  <div className="px-3 py-2 bg-slate-50 border-t border-slate-200 flex items-center justify-between text-[11px]">
                    <span className="text-slate-500 font-mono">sing-box 内核</span>
                    {reality && (
                      <button
                        type="button"
                        onClick={() => onOpenReport(reality)}
                        className="text-blue-700 hover:text-blue-900 font-semibold inline-flex items-center"
                      >
                        <span>查看诊断</span>
                        <ArrowRight className="w-3 h-3 ml-1" />
                      </button>
                    )}
                  </div>
                </div>
              );
            })}
          </div>
        )}
      </div>

      {/* 3. RESIDENTIAL NODES */}
      <div className="space-y-3 pt-3 border-t border-slate-200">
        <div className="ashan-metric-strip justify-between">
          <div className="flex flex-wrap items-center gap-3">
            <div className="flex items-center space-x-2">
              <Home className="w-4 h-4 text-[#0f172a]" />
              <h2 className="text-[14px] font-bold text-[#0f172a]">原生家宽与链式网络</h2>
            </div>
            <span className="text-[11px] font-mono tabular-nums text-slate-600">
              {residentialAtoms.length} 条原生家宽 · {customChains.length} 条中继绑定
            </span>
          </div>

          <div className="flex items-center space-x-2">
            <button
              type="button"
              onClick={fetchResiData}
              disabled={loadingAtoms}
              className="ashan-btn ashan-btn-secondary"
            >
              <RefreshCw className={`w-3.5 h-3.5 ${loadingAtoms ? 'animate-spin' : ''}`} />
              <span>刷新</span>
            </button>
            <button
              type="button"
              onClick={() => setShowAddResiModal(true)}
              className="ashan-btn ashan-btn-primary"
            >
              <Plus className="w-3.5 h-3.5" />
              <span>添加家宽节点</span>
            </button>
          </div>
        </div>

        {residentialAtoms.length === 0 ? (
          <div className="p-8 ashan-card text-center space-y-2">
            <Home className="w-7 h-7 text-slate-400 mx-auto" />
            <p className="text-xs font-semibold text-slate-700">暂无原生家宽原子节点</p>
            <p className="text-[11px] text-slate-500">可点击右上角「添加家宽节点」同步录入至 Sub-Store。</p>
          </div>
        ) : (
          <div className="space-y-2.5">
            {residentialAtoms.map((atom) => {
              const matchedChain = customChains.find(
                (c) => c.residential_name === atom.name || (c.chain_name && c.chain_name.includes(atom.name))
              );
              const flag = flagOf(atom.country);

              const probeNode: NodeProbeResult =
                rawNodes.find(
                  (e) =>
                    (atom.id && (e.node.node_id === atom.id || e.node.id === atom.id)) ||
                    e.node.name === atom.name
                )?.node || {
                  id: atom.id,
                  node_id: atom.id,
                  name: atom.name,
                  protocol: atom.protocol || 'vless',
                  online: atom.online ?? false,
                  latency_ms: atom.latency_ms,
                  china_exit: atom.china_exit,
                  exit_country: atom.country,
                  category: '原生家宽',
                  original_url: atom.name,
                };

              return (
                <div
                  key={atom.id}
                  className="ashan-card p-3.5 hover:border-slate-300 transition"
                >
                  <div className="flex flex-col sm:flex-row sm:items-center justify-between pb-2.5 border-b border-slate-100 gap-2">
                    <div className="flex items-start sm:items-center space-x-2.5">
                      <span className="ashan-badge badge-void font-mono">{flag}</span>
                      <div>
                        <div className="flex items-center space-x-2 flex-wrap">
                          <span className="font-bold text-xs text-[#0f172a]">{atom.name}</span>
                          <span className="ashan-badge badge-pending font-mono uppercase">
                            {atom.infra_type || atom.protocol || '家宽'}
                          </span>
                          {!atom.china_exit ? (
                            <span className="ashan-badge badge-official font-mono">
                              <ShieldCheck className="w-3 h-3" />
                              NCR 纯净
                            </span>
                          ) : (
                            <span className="ashan-badge badge-draft font-mono">
                              <ShieldAlert className="w-3 h-3" />
                              送中出口
                            </span>
                          )}
                          {atom.tags &&
                            atom.tags.map((t) => (
                              <span key={t} className="ashan-badge badge-void font-mono">
                                #{t}
                              </span>
                            ))}
                        </div>
                      </div>
                    </div>

                    <div className="flex items-center space-x-2 self-end sm:self-auto">
                      <button
                        type="button"
                        onClick={() => onOpenReport(probeNode, 'ip_intelligence')}
                        className="ashan-btn ashan-btn-secondary h-7 px-2.5 text-[11px]"
                      >
                        <Globe className="w-3 h-3 text-blue-600" />
                        <span>IP 体检</span>
                      </button>
                      <button
                        type="button"
                        onClick={() => onOpenReport(probeNode, 'history')}
                        className="ashan-btn ashan-btn-secondary h-7 px-2.5 text-[11px]"
                      >
                        <FileText className="w-3 h-3 text-slate-600" />
                        <span>测试记录</span>
                      </button>
                    </div>
                  </div>

                  <div className="grid grid-cols-1 md:grid-cols-2 gap-2.5 mt-2.5">
                    <div
                      onClick={() => onOpenReport(probeNode)}
                      className="p-2.5 bg-slate-50 rounded-md border border-slate-200 hover:bg-slate-100 cursor-pointer transition space-y-1"
                    >
                      <div className="flex items-center justify-between">
                        <span className="text-xs font-semibold text-slate-800 flex items-center">
                          <span
                            className={`w-2 h-2 rounded-full ${atom.online ? 'bg-emerald-600' : 'bg-slate-400'} mr-1.5`}
                          />
                          原生直连通道
                        </span>
                        <span className="text-[11px] font-medium text-slate-600">
                          {atom.online ? '已连通' : '离线/待巡检'}
                        </span>
                      </div>
                      <div className="flex items-center justify-between text-xs font-mono tabular-nums text-slate-600">
                        <span>
                          直连 RTT:{' '}
                          <b className="text-[#0f172a]">
                            {atom.online && typeof atom.latency_ms === 'number' ? `${atom.latency_ms} ms` : '—'}
                          </b>
                        </span>
                        <span>
                          国家: <b className="text-[#0f172a]">{atom.country || '—'}</b>
                        </span>
                      </div>
                    </div>

                    <div
                      className={`p-2.5 rounded-md border transition space-y-1 ${
                        matchedChain
                          ? 'bg-blue-50/50 border-blue-200'
                          : 'bg-slate-50 border-dashed border-slate-200 text-slate-500'
                      }`}
                    >
                      <div className="flex items-center justify-between">
                        <span
                          className={`text-xs font-bold flex items-center ${
                            matchedChain ? 'text-[#0f172a]' : 'text-slate-500'
                          }`}
                        >
                          <span
                            className={`w-2 h-2 rounded-full ${
                              matchedChain ? 'bg-emerald-600' : 'bg-slate-300'
                            } mr-1.5`}
                          />
                          网状中继链路
                        </span>
                        {matchedChain ? (
                          <span className="ashan-badge badge-official">已绑定链路</span>
                        ) : (
                          <span className="text-[11px] text-slate-500">未绑定中转前置</span>
                        )}
                      </div>
                      <div className="flex items-center justify-between text-xs font-mono pt-0.5">
                        <span className="text-slate-700 truncate max-w-xs text-[11px]">
                          {matchedChain ? `前置: ${matchedChain.transit_name}` : '待编排中继链路'}
                        </span>
                        <span className={matchedChain ? 'text-emerald-700 font-bold' : 'text-slate-400'}>
                          {matchedChain ? '已绑定' : '—'}
                        </span>
                      </div>
                    </div>
                  </div>
                </div>
              );
            })}
          </div>
        )}
      </div>

      {/* Add Residential Node Modal */}
      {showAddResiModal && (
        <div className="fixed inset-0 z-50 flex items-center justify-center bg-slate-900/25 p-4">
          <div className="bg-white rounded-md shadow-xl max-w-md w-full border border-slate-200 p-5">
            <h3 className="font-bold text-sm text-[#0f172a] mb-1">添加家宽代理节点</h3>
            <p className="text-[11px] text-slate-500 mb-3.5">
              保存至 Sub-Store 订阅源并接入原子库。
            </p>

            <form onSubmit={handleAddResi} className="space-y-3 text-xs">
              <div>
                <label className="block text-[11px] font-semibold text-slate-700 mb-1">目标家宽订阅组</label>
                {subTargets.length > 0 ? (
                  <select
                    value={targetSubGroup}
                    onChange={(e) => setTargetSubGroup(e.target.value)}
                    className="ashan-select font-mono"
                  >
                    {subTargets.map((sub) => (
                      <option key={sub} value={sub}>
                        {sub}
                      </option>
                    ))}
                  </select>
                ) : (
                  <input
                    type="text"
                    required
                    value={targetSubGroup}
                    onChange={(e) => setTargetSubGroup(e.target.value)}
                    placeholder="输入目标订阅名"
                    className="ashan-input font-mono"
                  />
                )}
              </div>

              <div>
                <label className="block text-[11px] font-semibold text-slate-700 mb-1">家宽节点名称</label>
                <input
                  type="text"
                  required
                  value={newResiName}
                  onChange={(e) => setNewResiName(e.target.value)}
                  placeholder="例如: US-Resi-01"
                  className="ashan-input"
                />
              </div>

              <div>
                <label className="block text-[11px] font-semibold text-slate-700 mb-1">
                  节点链接 (socks5 / vless / ss)
                </label>
                <textarea
                  rows={3}
                  required
                  value={newResiURL}
                  onChange={(e) => setNewResiURL(e.target.value)}
                  placeholder="socks5://user:pass@host:port#Name"
                  className="ashan-input h-auto py-2 font-mono text-[11px]"
                />
              </div>

              <div className="flex justify-end space-x-2 pt-2">
                <button
                  type="button"
                  onClick={() => setShowAddResiModal(false)}
                  className="ashan-btn ashan-btn-secondary"
                >
                  取消
                </button>
                <button
                  type="submit"
                  disabled={isSubmittingResi}
                  className="ashan-btn ashan-btn-primary"
                >
                  {isSubmittingResi ? '保存中...' : '确认添加'}
                </button>
              </div>
            </form>
          </div>
        </div>
      )}
    </div>
  );
};
