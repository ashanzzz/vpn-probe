import React, { useState, useEffect, useMemo } from 'react';
import {
  X,
  Copy,
  Check,
  RotateCw,
  Zap,
  Wrench,
  Terminal,
  CheckCircle2,
  XCircle,
  ShieldAlert,
  Layers,
  ArrowRight,
  TrendingUp,
  Clock,
  Globe,
  Radio,
  Activity,
  Compass,
  AlertTriangle,
} from 'lucide-react';
import { NodeProbeResult, SpeedTestHistoryItem, NodeLatencySeries, LatencyWindow } from '../types';
import { api } from '../api/client';
import { LatencyChart } from './LatencyChart';
import { fmtTime, flagOf } from './records/format';

interface ReportDrawerProps {
  node: NodeProbeResult | null;
  onClose: () => void;
  onRetest: (node: NodeProbeResult) => Promise<void>;
  onSpeedTest: (node: NodeProbeResult) => Promise<void>;
  onHealPort: (nodeName: string) => void;
  isTestingThisNode?: boolean;
  initialTab?: 'overview' | 'ip_intelligence' | 'history' | 'logs';
}

export const ReportDrawer: React.FC<ReportDrawerProps> = ({
  node,
  onClose,
  onRetest,
  onSpeedTest,
  onHealPort,
  isTestingThisNode = false,
  initialTab = 'overview',
}) => {
  const [copied, setCopied] = useState(false);
  const [copiedIP, setCopiedIP] = useState<string | null>(null);
  const [activeSubTab, setActiveSubTab] = useState<'overview' | 'history' | 'logs'>('overview');
  const [remoteHistory, setRemoteHistory] = useState<SpeedTestHistoryItem[]>([]);
  const [isLoadingHistory, setIsLoadingHistory] = useState(false);
  const [isSpeedTestingLocal, setIsSpeedTestingLocal] = useState(false);
  const [latencyWindow, setLatencyWindow] = useState<LatencyWindow>('6h');
  const [latencySeries, setLatencySeries] = useState<NodeLatencySeries[]>([]);
  const [isLoadingLatency, setIsLoadingLatency] = useState(false);
  const [latencyError, setLatencyError] = useState<string | null>(null);

  const nodeKey = node?.id || node?.name || '';
  const latestSpeed = node?.speed ?? node?.speed_result;
  const latestSpeedMBs = latestSpeed?.speed_mb_s ?? latestSpeed?.bandwidth_mb_s ?? 0;
  const latestSpeedMbps = latestSpeed?.speed_mbps ?? latestSpeed?.bandwidth_mbps ?? latestSpeedMBs * 8;

  useEffect(() => {
    if (initialTab) {
      setActiveSubTab(initialTab === 'ip_intelligence' ? 'overview' : (initialTab as 'overview' | 'history' | 'logs'));
    }
  }, [initialTab, nodeKey]);

  useEffect(() => {
    const targetName = node?.name || node?.id;
    if (!targetName) {
      setRemoteHistory([]);
      return;
    }
    let cancelled = false;
    setIsLoadingHistory(true);
    api
      .getSpeedTestHistory(targetName, 50)
      .then((res) => {
        if (!cancelled && Array.isArray(res.history)) {
          setRemoteHistory(res.history);
        }
      })
      .catch(() => {
        if (!cancelled) setRemoteHistory([]);
      })
      .finally(() => {
        if (!cancelled) setIsLoadingHistory(false);
      });
    return () => {
      cancelled = true;
    };
  }, [node?.name, node?.id, latestSpeed?.tested_at]);

  useEffect(() => {
    if (activeSubTab !== 'history') return;
    const targetId = node?.node_id || node?.name;
    if (!targetId) {
      setLatencySeries([]);
      return;
    }
    let cancelled = false;
    setIsLoadingLatency(true);
    api
      .getLatencySeries({ window: latencyWindow, node_ids: [targetId] })
      .then((res) => {
        if (cancelled) return;
        const list = res.series || [];
        const allEmpty = list.length === 0 || list.every((s) => !s.points || s.points.length === 0);
        if (allEmpty && node?.name && node.name !== targetId) {
          return api.getLatencySeries({ window: latencyWindow, node_ids: [node.name] }).then((r2) => {
            if (!cancelled) setLatencySeries(r2.series || []);
          });
        }
        setLatencySeries(list);
        setLatencyError(null);
      })
      .catch((e: unknown) => {
        if (!cancelled) {
          setLatencyError(e instanceof Error ? e.message : '加载失败');
          setLatencySeries([]);
        }
      })
      .finally(() => {
        if (!cancelled) setIsLoadingLatency(false);
      });
    return () => {
      cancelled = true;
    };
  }, [activeSubTab, node?.node_id, node?.name, latencyWindow]);

  const handleRunSpeedTest = async () => {
    if (!node || isSpeedTestingLocal) return;
    setIsSpeedTestingLocal(true);
    try {
      await onSpeedTest(node);
    } finally {
      setIsSpeedTestingLocal(false);
    }
  };

  useEffect(() => {
    const onKeyDown = (e: KeyboardEvent) => {
      if (e.key === 'Escape') onClose();
    };
    window.addEventListener('keydown', onKeyDown);
    return () => window.removeEventListener('keydown', onKeyDown);
  }, [onClose]);

  const baseHistory: SpeedTestHistoryItem[] =
    remoteHistory.length > 0
      ? remoteHistory
      : node?.speed_history && node.speed_history.length > 0
      ? node.speed_history
      : [];

  const hasLatestInBase = !!(
    latestSpeed?.tested_at &&
    baseHistory.some((h) => {
      if (h.tested_at === latestSpeed.tested_at) return true;
      const t1 = Date.parse(h.tested_at);
      const t2 = Date.parse(latestSpeed.tested_at!);
      return !Number.isNaN(t1) && !Number.isNaN(t2) && Math.abs(t1 - t2) < 2000;
    })
  );

  const historyList: SpeedTestHistoryItem[] =
    latestSpeedMBs > 0 && !hasLatestInBase
      ? [
          {
            id: 'latest-real',
            tested_at: latestSpeed?.tested_at || node?.tested_at || new Date().toISOString(),
            type: 'manual',
            speed_mb_s: latestSpeedMBs,
            speed_mbps: latestSpeedMbps,
            ttfb_ms: latestSpeed?.ttfb_ms || 0,
            latency_ms: node?.latency_ms || 0,
            file_size_mb: 10,
            relay_name: node?.chain_info?.relay_node_name,
          },
          ...baseHistory,
        ]
      : baseHistory;

  const historySummary = useMemo(() => {
    if (historyList.length === 0) return { count: 0, avgMBs: 0, avgTtfb: 0, avgRtt: 0 };
    let sumMBs = 0;
    let sumTtfb = 0;
    let sumRtt = 0;
    for (const item of historyList) {
      sumMBs += item.speed_mb_s ?? 0;
      sumTtfb += item.ttfb_ms ?? 0;
      sumRtt += item.latency_ms ?? 0;
    }
    return {
      count: historyList.length,
      avgMBs: sumMBs / historyList.length,
      avgTtfb: Math.round(sumTtfb / historyList.length),
      avgRtt: Math.round(sumRtt / historyList.length),
    };
  }, [historyList]);

  if (!node) return null;

  const nodeName = node.name || '未命名节点';
  const nodeProtocol = node.protocol || 'VLESS';
  const nodeExitCountry = node.exit_country || 'GL';
  const nodeExitCity = node.exit_city || '';
  const nodeExitISP = node.exit_isp || '';
  const nodeExitIPType = node.exit_ip_type || (nodeName.includes('家宽') || node.node_type === 'residential' ? '家宽' : '机房');
  const landingIP = node.exit_ip || node.diagnostic?.target_ip || '—';

  const isTransitBlocked =
    !nodeName.includes('家宽') &&
    node.node_type !== 'residential' &&
    (node.diagnostic?.fault_type === 'PORT_BLOCKED' || node.diagnostic?.fault_type === 'port_blocked');
  const isResi = node.node_type === 'residential' || nodeName.includes('家宽');
  const resiFault = node.diagnostic?.fault_type;

  const parseHostPort = (url?: string) => {
    if (!url) return { host: '', port: '' };
    try {
      const atIdx = url.indexOf('@');
      if (atIdx !== -1) {
        const rest = url.slice(atIdx + 1);
        const slashIdx = rest.indexOf('/');
        const qIdx = rest.indexOf('?');
        const hashIdx = rest.indexOf('#');
        let endIdx = rest.length;
        if (slashIdx !== -1 && slashIdx < endIdx) endIdx = slashIdx;
        if (qIdx !== -1 && qIdx < endIdx) endIdx = qIdx;
        if (hashIdx !== -1 && hashIdx < endIdx) endIdx = hashIdx;
        const hostPort = rest.slice(0, endIdx);
        const lastColon = hostPort.lastIndexOf(':');
        if (lastColon !== -1) {
          return { host: hostPort.slice(0, lastColon), port: hostPort.slice(lastColon + 1) };
        }
        return { host: hostPort, port: '' };
      }
    } catch {
      // ignore parse errors
    }
    return { host: '', port: '' };
  };

  const parsedHP = parseHostPort(node.original_url);
  const accessHost = parsedHP.host || node.diagnostic?.target_ip || (landingIP !== '—' ? landingIP : '—');
  const accessPort = parsedHP.port || (node.diagnostic?.target_port ? String(node.diagnostic.target_port) : '—');
  const isChain = nodeName.includes('➔') || Boolean(node.chain_info?.relay_node_name);
  const portNum = Number(accessPort);
  const isNatPort = portNum > 10000;
  const topologyType = isChain
    ? '链式专线中转 (Transit → Target)'
    : isNatPort
    ? 'NAT 端口映射直连 (NAT Port → VLESS Reality)'
    : '独立公网 VPS 直连';

  const getCountryName = (cc?: string) => {
    if (!cc) return '全球出口';
    const code = cc.toUpperCase();
    if (code === 'US') return '美国 (US)';
    if (code === 'JP') return '日本 (JP)';
    if (code === 'HK') return '中国香港 (HK)';
    if (code === 'TW') return '中国台湾 (TW)';
    if (code === 'SG') return '新加坡 (SG)';
    if (code === 'CN') return '中国大陆 (CN)';
    if (code === 'KR') return '韩国 (KR)';
    if (code === 'GB' || code === 'UK') return '英国 (UK)';
    if (code === 'DE') return '德国 (DE)';
    return `${code} 出口`;
  };

  const handleCopy = () => {
    if (node.original_url) {
      navigator.clipboard.writeText(node.original_url);
      setCopied(true);
      setTimeout(() => setCopied(false), 2000);
    }
  };

  const handleCopyIP = (ipText: string) => {
    navigator.clipboard.writeText(ipText);
    setCopiedIP(ipText);
    setTimeout(() => setCopiedIP(null), 2000);
  };

  const overviewSpeedMBs = latestSpeedMBs > 0 ? latestSpeedMBs : historyList[0]?.speed_mb_s ?? 0;
  const overviewSpeedMbps =
    latestSpeedMbps > 0 ? latestSpeedMbps : historyList[0]?.speed_mbps ?? overviewSpeedMBs * 8;
  const isOverviewLowSpeed = overviewSpeedMBs > 0 && overviewSpeedMbps < 2.5;

  const hasTestedAt = Boolean(node.tested_at && !node.tested_at.startsWith('0001-'));
  const isProbed = hasTestedAt || node.online || node.latency_ms > 0;
  const ncrPending = !isProbed || !node.online;

  return (
    <div className="fixed inset-0 z-50 overflow-hidden bg-slate-900/25 flex justify-end" onClick={onClose}>
      <div
        className="w-full max-w-2xl bg-white shadow-2xl h-full flex flex-col border-l border-slate-200"
        onClick={(e) => e.stopPropagation()}
      >
        {/* Drawer Header */}
        <div className="px-5 py-3 border-b border-slate-200 flex items-center justify-between bg-white shrink-0">
          <div className="flex items-center space-x-2.5 overflow-hidden">
            <div className="w-8 h-8 rounded-md bg-slate-100 border border-slate-200 text-[#0f172a] flex items-center justify-center flex-shrink-0 font-bold text-[11px] font-mono uppercase">
              {isResi ? '家宽' : nodeProtocol || 'VPN'}
            </div>
            <div className="truncate">
              <div className="flex items-center space-x-1.5">
                <h3 className="font-bold text-[#0f172a] text-[14px] truncate">{nodeName}</h3>
                <span className="ashan-badge badge-void font-mono">{flagOf(nodeExitCountry)}</span>
                <span className={`ashan-badge ${nodeExitIPType === '家宽' ? 'badge-pending' : 'badge-void'}`}>
                  {nodeExitIPType}
                </span>
              </div>
              <p className="text-[11px] text-slate-500 font-mono truncate">
                {node.host_id ? `主机: ${node.host_id}` : `ID: ${node.id || nodeName}`}
              </p>
            </div>
          </div>

          <div className="flex items-center space-x-2 flex-shrink-0">
            <button
              type="button"
              onClick={handleCopy}
              className="ashan-btn ashan-btn-secondary h-7 px-2.5 text-[11px]"
              title="复制节点链接"
            >
              {copied ? (
                <>
                  <Check className="w-3.5 h-3.5 text-emerald-700" />
                  <span className="text-emerald-700">已复制</span>
                </>
              ) : (
                <>
                  <Copy className="w-3.5 h-3.5 text-slate-500" />
                  <span>复制链接</span>
                </>
              )}
            </button>
            <button
              type="button"
              onClick={onClose}
              className="p-1.5 text-slate-500 hover:text-[#0f172a] hover:bg-slate-100 rounded-md transition"
              aria-label="关闭"
            >
              <X className="w-4 h-4" />
            </button>
          </div>
        </div>

        {/* Sub-Tabs Nav */}
        <div className="px-5 py-2 border-b border-slate-200 bg-slate-50 flex items-center justify-between shrink-0">
          <div className="ashan-segmented">
            <button
              type="button"
              onClick={() => setActiveSubTab('overview')}
              className={`ashan-seg-option ${activeSubTab === 'overview' ? 'is-active' : ''}`}
            >
              <Activity className="w-3.5 h-3.5" />
              <span>全景指标与落地审计</span>
            </button>
            <button
              type="button"
              onClick={() => setActiveSubTab('history')}
              className={`ashan-seg-option ${activeSubTab === 'history' ? 'is-active' : ''}`}
            >
              <Clock className="w-3.5 h-3.5" />
              <span>延迟与 10MB 测速</span>
            </button>
            <button
              type="button"
              onClick={() => setActiveSubTab('logs')}
              className={`ashan-seg-option ${activeSubTab === 'logs' ? 'is-active' : ''}`}
            >
              <Terminal className="w-3.5 h-3.5" />
              <span>沙箱日志</span>
            </button>
          </div>
        </div>

        {/* Drawer Scrollable Content */}
        <div className="flex-1 overflow-y-auto p-5 space-y-4">
          {isTransitBlocked && (
            <div className="p-3.5 bg-red-50 border border-red-200 rounded-md flex items-start space-x-2.5 text-red-800">
              <ShieldAlert className="w-4 h-4 text-red-600 flex-shrink-0 mt-0.5" />
              <div className="flex-1 text-xs space-y-2">
                <div className="font-semibold text-red-900">
                  检测到骨干机端口阻断 ({node.diagnostic?.status_text || '端口阻断'})
                </div>
                <p className="text-red-700">
                  海外多点拨号正常但国内 TCP 不可达，可通过自愈向导迁移高位端口。
                </p>
                <button
                  type="button"
                  onClick={() => onHealPort(nodeName)}
                  className="ashan-btn ashan-btn-danger h-7 px-2.5 text-[11px]"
                >
                  <Wrench className="w-3.5 h-3.5" />
                  <span>启动端口换新自愈</span>
                </button>
              </div>
            </div>
          )}

          {isResi && (resiFault === 'RESIDENTIAL_DIRECT_BLOCKED' || resiFault === 'residential_direct_blocked') && (
            <div className="p-3.5 bg-amber-50 border border-amber-200 rounded-md flex items-start space-x-2.5 text-amber-900">
              <Compass className="w-4 h-4 text-amber-700 flex-shrink-0 mt-0.5" />
              <div className="flex-1 text-xs space-y-1">
                <div className="font-bold text-amber-950">直连受阻 · 仅境外通（需经专线链式中继）</div>
                <p className="text-amber-800">
                  国内直连受阻但海外专线可达，请使用链式策略组中继转发，切勿更换落地端口。
                </p>
              </div>
            </div>
          )}

          {isResi && (resiFault === 'RESIDENTIAL_TUNNEL_OFFLINE' || resiFault === 'residential_tunnel_offline') && (
            <div className="p-3.5 bg-amber-50 border border-amber-200 rounded-md flex items-start space-x-2.5 text-amber-900">
              <AlertTriangle className="w-4 h-4 text-amber-700 flex-shrink-0 mt-0.5" />
              <div className="flex-1 text-xs space-y-1">
                <div className="font-bold text-amber-950">目标节点离线 · 远端设备或服务未响应</div>
                <p className="text-amber-800">落地端网络或代理进程离线，请检查落地主机运行状态。</p>
              </div>
            </div>
          )}

          {isResi && (resiFault === 'TRANSIT_RELAY_DOWN' || resiFault === 'transit_relay_down') && (
            <div className="p-3.5 bg-red-50 border border-red-200 rounded-md flex items-start space-x-2.5 text-red-900">
              <XCircle className="w-4 h-4 text-red-600 flex-shrink-0 mt-0.5" />
              <div className="flex-1 text-xs space-y-1">
                <div className="font-bold text-red-950">中转机故障 · 前置中转宿主机不可达</div>
                <p className="text-red-800">前置中转宿主机 Ping 与端口无响应，请登录中转机检查连通性与服务。</p>
              </div>
            </div>
          )}

          {(node.diagnostic?.fault_type === 'NETWORK_CONGESTION' ||
            node.diagnostic?.fault_type === 'network_congestion') && (
            <div className="p-3.5 bg-amber-50 border border-amber-200 rounded-md flex items-start space-x-2.5 text-amber-900">
              <AlertTriangle className="w-4 h-4 text-amber-700 flex-shrink-0 mt-0.5" />
              <div className="flex-1 text-xs space-y-1">
                <div className="font-bold text-amber-950">网络拥塞超时 · TCP 畅通但跨境握手超时</div>
                <p className="text-amber-800">机器与端口正常，勿盲目更换端口或重置配置。</p>
              </div>
            </div>
          )}

          {/* TAB 1: OVERVIEW */}
          {activeSubTab === 'overview' && (
            <div className="space-y-4">
              {/* 1. Landing Egress Card (Bright Ashan Card) */}
              <div className="ashan-card p-4 space-y-3">
                <div className="flex items-center justify-between gap-2 pb-2 border-b border-slate-100">
                  <span className="text-[11px] font-mono font-semibold text-slate-600 inline-flex items-center gap-1.5">
                    <span
                      className={`w-2 h-2 rounded-full ${node.online ? 'bg-emerald-600' : 'bg-red-600'}`}
                    />
                    <span>真实落地出口 IP 与地理位置</span>
                  </span>
                  <div className="flex items-center space-x-1.5">
                    <span className="ashan-badge badge-void font-mono">
                      [{nodeExitCountry}] {getCountryName(nodeExitCountry)}
                    </span>
                    <span className={`ashan-badge ${nodeExitIPType === '家宽' ? 'badge-pending' : 'badge-void'}`}>
                      {nodeExitIPType}
                    </span>
                  </div>
                </div>

                <div className="flex flex-wrap items-baseline gap-2.5">
                  <span className="text-xl font-bold font-mono tabular-nums text-[#0f172a] select-all">
                    {landingIP}
                  </span>
                  {landingIP !== '—' && (
                    <button
                      type="button"
                      onClick={() => handleCopyIP(landingIP)}
                      className="ashan-btn ashan-btn-secondary h-7 px-2 text-[11px]"
                      title="复制落地出口 IP"
                    >
                      {copiedIP === landingIP ? (
                        <Check className="w-3.5 h-3.5 text-emerald-700" />
                      ) : (
                        <Copy className="w-3.5 h-3.5" />
                      )}
                    </button>
                  )}
                  <span className="text-xs text-slate-600 font-mono">
                    {nodeExitCity ? `${nodeExitCity}, ` : ''}
                    {nodeExitCountry} · {nodeExitISP || '—'}
                  </span>
                </div>

                <div className="pt-2.5 border-t border-slate-100 grid grid-cols-2 sm:grid-cols-4 gap-2 text-[11px] font-mono">
                  <div>
                    <span className="text-slate-500 block font-sans">接入宿主</span>
                    <span className="text-[#0f172a] font-semibold tabular-nums">{accessHost}</span>
                  </div>
                  <div>
                    <span className="text-slate-500 block font-sans">接入端口</span>
                    <span className="text-[#0f172a] font-semibold tabular-nums">{accessPort}</span>
                  </div>
                  <div>
                    <span className="text-slate-500 block font-sans">接入协议</span>
                    <span className="text-[#0f172a] font-semibold uppercase">{nodeProtocol}</span>
                  </div>
                  <div>
                    <span className="text-slate-500 block font-sans">拓扑形态</span>
                    <span className="text-emerald-700 font-semibold truncate block">{topologyType}</span>
                  </div>
                </div>

                <div className="pt-2.5 border-t border-slate-100">
                  <div className="text-[11px] text-slate-500 font-mono mb-1.5">分段链路追踪与时延</div>
                  <div className="flex flex-wrap items-center gap-1.5 font-mono tabular-nums text-[11px]">
                    {node.topology_trace && node.topology_trace.length > 0 ? (
                      node.topology_trace.map((hop, idx) => (
                        <React.Fragment key={hop.hop_index}>
                          <div
                            className={`px-2 py-1 rounded-md border flex items-center space-x-1.5 ${
                              hop.online
                                ? 'bg-slate-50 border-slate-200 text-[#0f172a]'
                                : 'bg-red-50 border-red-200 text-red-700'
                            }`}
                          >
                            <span className="w-4 h-4 rounded-full bg-slate-200 text-[#0f172a] text-[11px] flex items-center justify-center font-bold">
                              {hop.hop_index}
                            </span>
                            <span className="font-semibold">{hop.title}</span>
                            <span className={hop.online ? 'text-emerald-700 font-semibold' : 'text-red-700 font-bold'}>
                              {hop.online ? `${hop.latency_ms}ms` : '中断'}
                            </span>
                          </div>
                          {idx < node.topology_trace!.length - 1 && (
                            <ArrowRight className="w-3 h-3 text-slate-400 shrink-0" />
                          )}
                        </React.Fragment>
                      ))
                    ) : !isProbed ? (
                      <>
                        <div className="px-2 py-1 rounded-md bg-slate-50 border border-slate-200 text-[#0f172a] flex items-center space-x-1">
                          <span className="font-semibold">客户端</span>
                          <span className="text-slate-500">待测</span>
                        </div>
                        <ArrowRight className="w-3 h-3 text-slate-400 shrink-0" />
                        <div className="px-2 py-1 rounded-md bg-slate-50 border border-slate-200 text-[#0f172a] flex items-center space-x-1">
                          <span className="font-semibold">
                            入口 ({accessHost}:{accessPort})
                          </span>
                          <span className="text-slate-500">待测</span>
                        </div>
                        <ArrowRight className="w-3 h-3 text-slate-400 shrink-0" />
                        <div className="px-2 py-1 rounded-md bg-slate-50 border border-slate-200 text-[#0f172a] flex items-center space-x-1">
                          <span className="font-semibold">落地 ({landingIP})</span>
                          <span className="text-slate-500">待测</span>
                        </div>
                      </>
                    ) : (
                      <>
                        <div className="px-2 py-1 rounded-md bg-slate-50 border border-slate-200 text-[#0f172a] flex items-center space-x-1">
                          <span className="font-semibold">客户端</span>
                          <span className="text-emerald-700">0ms</span>
                        </div>
                        <ArrowRight className="w-3 h-3 text-slate-400 shrink-0" />
                        <div
                          className={`px-2 py-1 rounded-md border flex items-center space-x-1 ${
                            node.online
                              ? 'bg-slate-50 border-slate-200 text-[#0f172a]'
                              : 'bg-red-50 border-red-200 text-red-700'
                          }`}
                        >
                          <span className="font-semibold">
                            入口 ({accessHost}:{accessPort})
                          </span>
                          <span className={node.online ? 'text-emerald-700' : 'text-red-700 font-bold'}>
                            {node.online ? `${node.latency_ms ? Math.round(node.latency_ms * 0.7) : 0}ms` : '中断'}
                          </span>
                        </div>
                        <ArrowRight className="w-3 h-3 text-slate-400 shrink-0" />
                        <div
                          className={`px-2 py-1 rounded-md border flex items-center space-x-1 ${
                            node.online
                              ? 'bg-slate-50 border-slate-200 text-[#0f172a]'
                              : 'bg-red-50 border-red-200 text-red-700'
                          }`}
                        >
                          <span className="font-semibold">落地 ({landingIP})</span>
                          <span className={node.online ? 'text-emerald-700' : 'text-red-700 font-bold'}>
                            {node.online ? `${node.latency_ms || 0}ms` : '中断'}
                          </span>
                        </div>
                      </>
                    )}
                  </div>
                </div>
              </div>

              {/* 2. Google NCR & CF Trace */}
              <div className="ashan-card p-4 space-y-3">
                <div className="flex items-center justify-between border-b border-slate-100 pb-2">
                  <div className="flex items-center space-x-2">
                    <Compass className="w-4 h-4 text-[#0f172a]" />
                    <h4 className="text-xs font-bold text-[#0f172a]">Google NCR 与出口归属核验</h4>
                  </div>
                  <span
                    className={`ashan-badge font-mono ${
                      ncrPending
                        ? 'badge-void'
                        : node.china_exit_uncertain
                        ? 'badge-draft'
                        : !node.china_exit
                        ? 'badge-official'
                        : 'badge-danger'
                    }`}
                  >
                    {ncrPending
                      ? isProbed
                        ? '离线未检'
                        : '待测'
                      : node.china_exit_uncertain
                      ? '待复核'
                      : !node.china_exit
                      ? '纯净出口 (未送中)'
                      : '送中重定向'}
                  </span>
                </div>

                <div className="grid grid-cols-1 sm:grid-cols-2 gap-2.5 text-xs">
                  <div
                    className={`p-3 rounded-md border space-y-1 ${
                      ncrPending
                        ? 'bg-slate-50 border-slate-200'
                        : node.china_exit_uncertain
                        ? 'bg-amber-50/50 border-amber-200'
                        : !node.china_exit
                        ? 'bg-emerald-50/50 border-emerald-200'
                        : 'bg-red-50/50 border-red-200'
                    }`}
                  >
                    <div className="flex items-center justify-between">
                      <span className="font-bold text-[#0f172a] flex items-center">
                        <Globe className="w-3.5 h-3.5 mr-1 text-slate-500" />
                        Google NCR
                      </span>
                      <span
                        className={`ashan-badge font-mono ${
                          ncrPending
                            ? 'badge-void'
                            : node.china_exit_uncertain
                            ? 'badge-draft'
                            : !node.china_exit
                            ? 'badge-official'
                            : 'badge-danger'
                        }`}
                      >
                        {ncrPending ? (isProbed ? '未检' : '待测') : node.china_exit_uncertain ? '待复核' : !node.china_exit ? '未跳转' : '重定向'}
                      </span>
                    </div>
                    <p className="text-[11px] text-slate-600 font-mono">
                      {ncrPending
                        ? isProbed
                          ? '节点当前离线，无法校验 Google NCR 重定向。'
                          : '尚未完成探测，暂无 Google NCR 核验结果。'
                        : node.china_exit_uncertain
                        ? 'Google NCR 状态待复核，建议稍后重测。'
                        : !node.china_exit
                        ? 'google.com/ncr 返回 200 OK，无重定向。'
                        : `重定向至 ${node.diagnostic?.google_ncr_redirect || 'google.com.hk / google.cn'}`}
                    </p>
                  </div>

                  <div className="p-3 rounded-md border border-slate-200 bg-slate-50 space-y-1">
                    <div className="flex items-center justify-between">
                      <span className="font-bold text-[#0f172a] flex items-center">
                        <Radio className="w-3.5 h-3.5 mr-1 text-slate-500" />
                        Cloudflare Trace
                      </span>
                      <span className="ashan-badge badge-pending font-mono">{flagOf(nodeExitCountry)}</span>
                    </div>
                    <p className="text-[11px] text-slate-600 font-mono">
                      机房: <b className="text-[#0f172a]">{nodeExitCity || '—'}</b> · 归属:{' '}
                      <b className="text-[#0f172a]">{getCountryName(nodeExitCountry)}</b> · {nodeExitIPType}
                    </p>
                  </div>
                </div>
              </div>

              {/* 3. Core Metrics */}
              <div className="grid grid-cols-2 sm:grid-cols-4 gap-2.5">
                <div className="p-3 bg-slate-50 border border-slate-200 rounded-md">
                  <div className="text-[11px] text-slate-500 mb-1">连通状态</div>
                  <div className="flex items-center space-x-1.5">
                    {!isProbed ? (
                      <>
                        <Clock className="w-4 h-4 text-slate-500" />
                        <span className="font-semibold text-sm text-slate-600">待测</span>
                      </>
                    ) : node.online ? (
                      <>
                        <CheckCircle2 className="w-4 h-4 text-emerald-700" />
                        <span className="font-semibold text-sm text-emerald-700">在线</span>
                      </>
                    ) : (
                      <>
                        <XCircle className="w-4 h-4 text-red-700" />
                        <span className="font-semibold text-sm text-red-700">离线</span>
                      </>
                    )}
                  </div>
                </div>

                <div className="p-3 bg-slate-50 border border-slate-200 rounded-md">
                  <div className="text-[11px] text-slate-500 mb-1">RTT 握手时延</div>
                  <div className="font-mono tabular-nums font-bold text-sm text-[#0f172a]">
                    {!isProbed ? (
                      <span className="text-slate-400">待测</span>
                    ) : node.online ? (
                      <span
                        className={
                          node.latency_ms < 150
                            ? 'text-emerald-700'
                            : node.latency_ms < 300
                            ? 'text-amber-700'
                            : 'text-red-700'
                        }
                      >
                        {node.latency_ms} <span className="text-xs font-normal text-slate-500">ms</span>
                      </span>
                    ) : (
                      <span className="text-red-700">超时</span>
                    )}
                  </div>
                </div>

                <div className="p-3 bg-slate-50 border border-slate-200 rounded-md">
                  <div className="text-[11px] text-slate-500 mb-1">协议架构</div>
                  <div className="font-mono font-bold text-sm text-[#0f172a] uppercase">{nodeProtocol}</div>
                </div>

                <div className="p-3 bg-slate-50 border border-slate-200 rounded-md">
                  <div className="text-[11px] text-slate-500 mb-1">自研 10M 吞吐</div>
                  <div className="font-mono tabular-nums font-bold text-sm">
                    {overviewSpeedMBs > 0 ? (
                      <span className={isOverviewLowSpeed ? 'text-amber-700' : 'text-blue-700'}>
                        {overviewSpeedMBs.toFixed(1)}{' '}
                        <span className="text-xs font-normal text-slate-500">
                          MB/s{isOverviewLowSpeed ? ' (低速)' : ''}
                        </span>
                      </span>
                    ) : (
                      <span className="text-xs font-normal text-slate-500">未测速</span>
                    )}
                  </div>
                </div>
              </div>

              {/* Residential Smart Chain Card */}
              {isResi && node.chain_info && (
                <div className="ashan-card p-3.5 space-y-2.5">
                  <div className="flex items-center justify-between">
                    <div className="flex items-center space-x-2">
                      <Layers className="w-4 h-4 text-[#0f172a]" />
                      <h4 className="text-xs font-bold text-[#0f172a]">中转链式配置</h4>
                    </div>
                    {node.chain_info.is_failover_relay ? (
                      <span className="ashan-badge badge-draft">容灾中</span>
                    ) : (
                      <span className="ashan-badge badge-official">地域亲和挂载</span>
                    )}
                  </div>
                  <div className="grid grid-cols-2 gap-2 text-xs bg-slate-50 p-2.5 rounded-md border border-slate-200 font-mono">
                    <div>
                      <span className="text-slate-500 text-[11px] block font-sans">前置线路机</span>
                      <span className="font-semibold text-[#0f172a]">{node.chain_info.relay_node_name}</span>
                    </div>
                    <div>
                      <span className="text-slate-500 text-[11px] block font-sans">优化后延迟</span>
                      <span className="font-bold text-emerald-700 tabular-nums">
                        {node.chain_info.optimized_latency_ms} ms
                        <span className="text-[11px] font-normal ml-1">
                          (提速 {node.chain_info.latency_gain_pct}%)
                        </span>
                      </span>
                    </div>
                  </div>
                </div>
              )}

              {/* 4. Egress Split Matrix */}
              <div>
                <div className="flex items-center justify-between mb-2">
                  <h4 className="text-xs font-bold text-[#0f172a]">业务分流与落地属性</h4>
                  <span className="text-[11px] text-slate-500 font-mono">独立落地 IP 与属性</span>
                </div>
                <div className="grid grid-cols-1 sm:grid-cols-2 gap-2.5 text-xs">
                  {[
                    { name: 'ChatGPT', key: 'chatgpt' as const },
                    { name: 'Claude', key: 'claude' as const },
                    { name: 'Gemini', key: 'gemini' as const },
                    { name: 'YouTube', key: 'youtube' as const },
                    { name: '百度直连', key: 'baidu' as const },
                  ].map((item) => {
                    const val = node.split?.[item.key];
                    const detail = node.split?.details?.[item.key];
                    const is403 = typeof val === 'string' && val.includes('403');
                    const isBlocked =
                      typeof val === 'string' && /fail|err|timeout|block|403|denied|5\d\d/i.test(val);
                    const isOk = typeof val === 'string' && val.trim() !== '' && !is403 && !isBlocked;

                    const egressIP = detail?.exit_ip || (isOk ? landingIP : '');
                    const egressCity = detail?.exit_city || (isOk ? nodeExitCity : '');
                    const egressCountry = detail?.exit_country || (isOk ? nodeExitCountry : '');
                    const egressIPType = detail?.ip_type || (egressIP === landingIP ? nodeExitIPType : '机房');

                    return (
                      <div key={item.key} className="ashan-card p-3 space-y-2">
                        <div className="flex items-center justify-between">
                          <span className="font-bold text-[#0f172a]">{item.name}</span>
                          {val ? (
                            isOk ? (
                              <span className="ashan-badge badge-official font-mono tabular-nums">
                                通过 {detail?.latency_ms ? `${detail.latency_ms}ms` : val}
                              </span>
                            ) : is403 ? (
                              <span className="ashan-badge badge-draft font-mono">受限 403</span>
                            ) : (
                              <span className="ashan-badge badge-danger font-mono">未通过</span>
                            )
                          ) : (
                            <span className="text-[11px] text-slate-500">未测试</span>
                          )}
                        </div>

                        {egressIP && egressIP !== '—' ? (
                          <div className="pt-2 border-t border-slate-100 flex items-center justify-between text-[11px] font-mono tabular-nums text-slate-600">
                            <div className="flex items-center space-x-1 truncate max-w-[190px]">
                              <span>落地:</span>
                              <b className="text-[#0f172a] select-all">{egressIP}</b>
                            </div>
                            <div className="flex items-center space-x-1 flex-shrink-0">
                              <span>
                                {egressCity ? `${egressCity}, ` : ''}
                                {egressCountry}
                              </span>
                              <span className={`ashan-badge ${egressIPType === '家宽' ? 'badge-pending' : 'badge-void'}`}>
                                {egressIPType}
                              </span>
                            </div>
                          </div>
                        ) : (
                          <div className="pt-2 border-t border-slate-100 text-[11px] font-mono text-slate-500">
                            {item.key === 'baidu' ? '直连对照' : '落地不可达'}
                          </div>
                        )}
                      </div>
                    );
                  })}
                </div>
              </div>
            </div>
          )}

          {/* TAB 2: SPEED & LATENCY HISTORY */}
          {activeSubTab === 'history' && (
            <div className="space-y-4">
              <div className="ashan-card p-3.5 space-y-3">
                <div className="flex flex-wrap items-center justify-between gap-2">
                  <h4 className="text-xs font-bold text-[#0f172a] flex items-center">
                    <Activity className="w-4 h-4 mr-1.5 text-[#0f172a]" />
                    延迟历史（探测）
                  </h4>
                  <div className="ashan-segmented">
                    {(['30m', '6h', '24h', '7d'] as LatencyWindow[]).map((w) => (
                      <button
                        key={w}
                        type="button"
                        onClick={() => setLatencyWindow(w)}
                        className={`ashan-seg-option ${latencyWindow === w ? 'is-active' : ''}`}
                      >
                        {w === '30m' ? '30 分钟' : w === '6h' ? '6 小时' : w === '24h' ? '24 小时' : '7 天'}
                      </button>
                    ))}
                  </div>
                </div>
                {latencySeries[0]?.stats && (
                  <div className="grid grid-cols-2 sm:grid-cols-5 gap-2 text-center">
                    {[
                      {
                        label: '平均',
                        value:
                          typeof latencySeries[0].stats.avg_ms === 'number'
                            ? `${Math.round(latencySeries[0].stats.avg_ms)} ms`
                            : '—',
                      },
                      {
                        label: 'P50',
                        value:
                          typeof latencySeries[0].stats.p50_ms === 'number'
                            ? `${Math.round(latencySeries[0].stats.p50_ms)} ms`
                            : '—',
                      },
                      {
                        label: 'P95',
                        value:
                          typeof latencySeries[0].stats.p95_ms === 'number'
                            ? `${Math.round(latencySeries[0].stats.p95_ms)} ms`
                            : '—',
                      },
                      {
                        label: '最大',
                        value:
                          typeof latencySeries[0].stats.max_ms === 'number'
                            ? `${Math.round(latencySeries[0].stats.max_ms)} ms`
                            : '—',
                      },
                      {
                        label: '在线率',
                        value:
                          typeof latencySeries[0].stats.online_rate === 'number'
                            ? `${(latencySeries[0].stats.online_rate * 100).toFixed(1)}%`
                            : '—',
                      },
                    ].map((c) => (
                      <div key={c.label} className="p-2 bg-slate-50 border border-slate-200 rounded-md">
                        <div className="text-[11px] text-slate-500">{c.label}</div>
                        <div className="font-mono tabular-nums font-bold text-xs text-[#0f172a] mt-0.5">{c.value}</div>
                      </div>
                    ))}
                  </div>
                )}
                {latencyError ? (
                  <div className="p-3 bg-red-50 border border-red-200 rounded-md text-xs text-red-800">
                    延迟历史加载失败：{latencyError}
                  </div>
                ) : isLoadingLatency && latencySeries.length === 0 ? (
                  <div className="h-[200px] rounded-md bg-slate-50 border border-slate-200 flex items-center justify-center text-xs text-slate-500">
                    正在加载延迟样本...
                  </div>
                ) : (
                  <LatencyChart series={latencySeries} height={200} emptyText="该节点在所选窗口内暂无延迟样本" />
                )}
              </div>

              <div className="ashan-metric-strip justify-between">
                <h4 className="text-xs font-bold text-[#0f172a] flex items-center">
                  <TrendingUp className="w-4 h-4 mr-1.5 text-[#0f172a]" />
                  10MB 历史测速记录
                </h4>
                <button
                  type="button"
                  onClick={handleRunSpeedTest}
                  disabled={isSpeedTestingLocal}
                  className="ashan-btn ashan-btn-primary h-7 px-2.5 text-[11px]"
                >
                  <Zap className={`w-3.5 h-3.5 ${isSpeedTestingLocal ? 'animate-spin' : ''}`} />
                  <span>{isSpeedTestingLocal ? '正在实测 10M...' : '即时单测 10M'}</span>
                </button>
              </div>

              <div className="ashan-table-wrap">
                <table className="ashan-table ashan-table-dense">
                  <thead>
                    <tr>
                      <th className="w-[156px]">测试时间</th>
                      <th className="w-[88px]">调度时段</th>
                      <th className="text-right w-[120px]">10MB 吞吐 (MB/s)</th>
                      <th className="text-right w-[90px]">TTFB (ms)</th>
                      <th className="text-right w-[90px]">RTT (ms)</th>
                      <th className="min-w-[140px]">前置中继</th>
                    </tr>
                  </thead>
                  <tbody>
                    {isLoadingHistory && historyList.length === 0 ? (
                      <tr>
                        <td colSpan={6} className="text-center text-slate-500 py-6">
                          正在加载历史测速记录...
                        </td>
                      </tr>
                    ) : historyList.length === 0 ? (
                      <tr>
                        <td colSpan={6} className="text-center text-slate-500 py-6">
                          暂无真实 10MB 测速记录
                        </td>
                      </tr>
                    ) : (
                      historyList.map((item) => {
                        const mbs = item.speed_mb_s ?? 0;
                        const mbps = item.speed_mbps ?? mbs * 8;
                        const low = mbs > 0 && mbps < 2.5;
                        return (
                          <tr key={item.id}>
                            <td className="font-mono tabular-nums text-[12px] text-slate-600 whitespace-nowrap">
                              {fmtTime(item.tested_at)}
                            </td>
                            <td>
                              {item.type === 'peak' ? (
                                <span className="ashan-badge badge-draft">高峰期</span>
                              ) : item.type === 'idle' ? (
                                <span className="ashan-badge badge-pending">闲时</span>
                              ) : (
                                <span className="ashan-badge badge-void">实测</span>
                              )}
                            </td>
                            <td className={`ashan-num font-bold ${low ? 'text-amber-700' : 'text-blue-700'}`}>
                              {mbs.toFixed(2)}
                              {low ? ' (低速)' : ''}
                            </td>
                            <td className="ashan-num text-slate-700">{item.ttfb_ms}</td>
                            <td className="ashan-num text-emerald-700 font-semibold">{item.latency_ms}</td>
                            <td className="text-slate-600 font-mono text-[12px]">
                              {item.relay_name || '直连落地'}
                            </td>
                          </tr>
                        );
                      })
                    )}
                  </tbody>
                  <tfoot>
                    <tr>
                      <td>合计 {historySummary.count} 次</td>
                      <td className="text-slate-500 text-[11px] font-mono">均值统计</td>
                      <td className="ashan-num">
                        {historySummary.count > 0 ? historySummary.avgMBs.toFixed(2) : '—'}
                      </td>
                      <td className="ashan-num">{historySummary.count > 0 ? historySummary.avgTtfb : '—'}</td>
                      <td className="ashan-num">{historySummary.count > 0 ? historySummary.avgRtt : '—'}</td>
                      <td className="text-slate-500 text-[11px] font-mono">10MB 采样</td>
                    </tr>
                  </tfoot>
                </table>
              </div>
            </div>
          )}

          {/* TAB 3: PROBE LOGS */}
          {activeSubTab === 'logs' && (
            <div className="space-y-3">
              <div className="flex items-center space-x-2">
                <Terminal className="w-4 h-4 text-[#0f172a]" />
                <h4 className="text-xs font-bold text-[#0f172a]">单进程隔离沙箱运行回溯</h4>
              </div>

              <div className="bg-slate-50 text-slate-800 rounded-md p-3 font-mono text-[11px] overflow-x-auto border border-slate-200 leading-relaxed max-h-[400px]">
                {node.sandbox_logs && node.sandbox_logs.length > 0 ? (
                  node.sandbox_logs.map((log, idx) => (
                    <div key={idx} className="whitespace-pre-wrap hover:bg-slate-100 px-1 py-0.5 rounded tabular-nums">
                      <span className="text-slate-400 mr-2 select-none">[{idx + 1}]</span>
                      <span>{log}</span>
                    </div>
                  ))
                ) : (
                  <div className="text-slate-500 p-4 text-center">
                    暂无沙箱运行日志，可点击右下角「重新测试此节点」采样。
                  </div>
                )}
              </div>
            </div>
          )}

          {/* Raw URL Display */}
          <div>
            <h4 className="text-[11px] font-semibold text-slate-500 mb-1.5">完整协议链接</h4>
            <div className="p-2.5 bg-slate-50 border border-slate-200 rounded-md text-[11px] font-mono text-slate-700 break-all select-all">
              {node.original_url || '无有效 URL'}
            </div>
          </div>
        </div>

        {/* Drawer Bottom Actions */}
        <div className="px-5 py-3 border-t border-slate-200 bg-slate-50 flex items-center justify-between shrink-0">
          <div className="text-[11px] font-mono tabular-nums text-slate-500">
            检测时间: {fmtTime(node.tested_at)}
          </div>

          <div className="flex items-center space-x-2">
            <button
              type="button"
              onClick={() => onRetest(node)}
              disabled={isTestingThisNode}
              className="ashan-btn ashan-btn-secondary"
            >
              <RotateCw className={`w-3.5 h-3.5 ${isTestingThisNode ? 'animate-spin text-blue-600' : ''}`} />
              <span>{isTestingThisNode ? '正在重测...' : '重新测试'}</span>
            </button>

            <button
              type="button"
              onClick={handleRunSpeedTest}
              disabled={isSpeedTestingLocal}
              className="ashan-btn ashan-btn-primary"
            >
              <Zap className={`w-3.5 h-3.5 ${isSpeedTestingLocal ? 'animate-spin' : ''}`} />
              <span>{isSpeedTestingLocal ? '测速中...' : '自建 10M 测速'}</span>
            </button>
          </div>
        </div>
      </div>
    </div>
  );
};
