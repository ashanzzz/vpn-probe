import React, { useState, useEffect, useMemo } from 'react';
import {
  Network,
  RefreshCw,
  Server,
  ArrowRight,
  Settings,
  ExternalLink,
  Layers,
  Radio,
  AlertTriangle,
} from 'lucide-react';
import { api } from '../api/client';
import { useFeedback } from '../context/FeedbackContext';
import { flagOf } from './records/format';
import type {
  TopologyOverviewResponse,
  TopologyNATRelayNode,
  NodeProbeResult,
} from '../types';

interface TopologyViewProps {
  onOpenReport?: (node: NodeProbeResult) => void;
}

export const TopologyView: React.FC<TopologyViewProps> = () => {
  const { navigateTo, pushActivity } = useFeedback();
  const [data, setData] = useState<TopologyOverviewResponse | null>(null);
  const [loading, setLoading] = useState(false);
  const [error, setError] = useState<string | null>(null);

  const [selectedRegion, setSelectedRegion] = useState<string>('ALL');
  const [selectedTransitId, setSelectedTransitId] = useState<string | null>(null);
  const [selectedPort, setSelectedPort] = useState<number | null>(null);
  const [selectedLandingId, setSelectedLandingId] = useState<string | null>(null);

  const fetchTopology = async () => {
    setLoading(true);
    setError(null);
    try {
      const res = await api.getTopologyOverview();
      setData(res);
    } catch (err: any) {
      const msg = err.message || '获取网络拓扑数据失败';
      setError(msg);
      pushActivity({ level: 'error', source: '拓扑', title: '加载四阶拓扑失败', detail: msg });
    } finally {
      setLoading(false);
    }
  };

  useEffect(() => {
    fetchTopology();
  }, []);

  const filteredNATRelays = useMemo(() => {
    if (!data) return [];
    if (selectedRegion === 'ALL') return data.nat_relays;
    const regUp = selectedRegion.toUpperCase();
    return data.nat_relays
      .map((nat) => {
        const matchingPorts = nat.ports.filter(
          (p) => (p.region || nat.region || '').toUpperCase() === regUp
        );
        if (matchingPorts.length > 0) {
          return { ...nat, ports: matchingPorts };
        }
        if (nat.region.toUpperCase() === regUp) {
          return nat;
        }
        return null;
      })
      .filter((n): n is TopologyNATRelayNode => n !== null);
  }, [data, selectedRegion]);

  const availableRegions = useMemo(() => {
    if (!data) return ['ALL'];
    const regs = new Set<string>();
    data.nat_relays.forEach((n) => {
      if (n.region && n.region.toUpperCase() !== 'MULTI') {
        regs.add(n.region.toUpperCase());
      }
      n.ports.forEach((p) => {
        if (p.region) regs.add(p.region.toUpperCase());
      });
    });
    return ['ALL', ...Array.from(regs).sort()];
  }, [data]);

  const { highlightedTransitIds, highlightedPorts, highlightedLandingIds, matchedChains } = useMemo(() => {
    const tSet = new Set<string>();
    const pSet = new Set<number>();
    const lSet = new Set<string>();
    const chains: Array<{
      id: string;
      transitName: string;
      transitOnline: boolean;
      natIP: string;
      port: number;
      landingTag: string;
      landingIP: string;
      status: 'ok' | 'fault' | 'warn';
      latencyMs: number;
    }> = [];

    if (!data) {
      return { highlightedTransitIds: tSet, highlightedPorts: pSet, highlightedLandingIds: lSet, matchedChains: chains };
    }

    const transitById = new Map(data.transits.map((t) => [t.id, t]));
    const natById = new Map(data.nat_relays.map((n) => [n.id, n]));
    const landingById = new Map(data.landings.map((l) => [l.id, l]));

    const t2nEdges = data.links.filter((e) => e.stage_from === 2 && e.stage_to === 3);
    const n2lEdges = data.links.filter((e) => e.stage_from === 3 && e.stage_to === 4);

    for (const t2n of t2nEdges) {
      const port = t2n.port || 0;
      const n2l = n2lEdges.find((e) => e.source_id === t2n.target_id && (e.port || 0) === port);
      const landingId = n2l?.target_id || '';

      if (selectedTransitId && t2n.source_id !== selectedTransitId) continue;
      if (selectedPort && port !== selectedPort) continue;
      if (selectedLandingId && landingId !== selectedLandingId) continue;

      tSet.add(t2n.source_id);
      if (port > 0) pSet.add(port);
      if (landingId) lSet.add(landingId);

      const transit = transitById.get(t2n.source_id);
      const nat = natById.get(t2n.target_id);
      const landing = landingId ? landingById.get(landingId) : undefined;
      chains.push({
        id: t2n.id,
        transitName: transit?.name || t2n.source_id.replace(/^transit-/, ''),
        transitOnline: transit?.online ?? true,
        natIP: nat?.public_ip || t2n.target_id.replace(/^nat-/, ''),
        port,
        landingTag: landing?.tag || nat?.ports.find((p) => p.port === port)?.target_node || '未知家宽',
        landingIP: landing?.exit_ip || '',
        status: t2n.status,
        latencyMs: t2n.latency_ms,
      });
    }

    if (selectedLandingId || selectedPort) {
      for (const n2l of n2lEdges) {
        const port = n2l.port || 0;
        if (selectedPort && port !== selectedPort) continue;
        if (selectedLandingId && n2l.target_id !== selectedLandingId) continue;
        if (port > 0) pSet.add(port);
        lSet.add(n2l.target_id);
      }
    }

    return { highlightedTransitIds: tSet, highlightedPorts: pSet, highlightedLandingIds: lSet, matchedChains: chains };
  }, [data, selectedTransitId, selectedPort, selectedLandingId]);

  const hasSelection = Boolean(selectedTransitId || selectedPort || selectedLandingId);

  return (
    <div className="space-y-4">
      {/* 1. Header & Summary Metric Strip */}
      <div className="ashan-card p-3.5 space-y-3">
        <div className="flex flex-wrap items-center justify-between gap-3 pb-2.5 border-b border-slate-100">
          <div className="flex items-center space-x-2">
            <Network className="w-4 h-4 text-[#0f172a]" />
            <h2 className="text-[14px] font-bold text-[#0f172a]">四阶网络拓扑看板</h2>
            <span className="ashan-badge badge-pending font-mono">
              客户端 → 自建线路 → NAT端口 → 家宽落地
            </span>
          </div>

          <div className="flex items-center space-x-2">
            <button
              type="button"
              onClick={() => navigateTo('settings', 'speedtest')}
              className="ashan-btn ashan-btn-secondary"
            >
              <Settings className="w-3.5 h-3.5 text-slate-600" />
              <span>配置测速源</span>
              <ExternalLink className="w-3 h-3 text-slate-400" />
            </button>
            <button
              type="button"
              onClick={fetchTopology}
              disabled={loading}
              className="ashan-btn ashan-btn-primary"
            >
              <RefreshCw className={`w-3.5 h-3.5 ${loading ? 'animate-spin' : ''}`} />
              <span>刷新拓扑</span>
            </button>
          </div>
        </div>

        {data && (
          <div className="grid grid-cols-2 sm:grid-cols-3 lg:grid-cols-6 gap-2.5">
            <div className="bg-slate-50 border border-slate-200 rounded-md p-2.5">
              <div className="text-[11px] font-medium text-slate-500">家宽落地</div>
              <div className="text-[16px] font-bold text-[#0f172a] font-mono tabular-nums mt-0.5">
                {data.summary.total_landings} <span className="text-[11px] text-slate-500 font-normal">个</span>
              </div>
            </div>

            <div className="bg-slate-50 border border-slate-200 rounded-md p-2.5">
              <div className="text-[11px] font-medium text-slate-500">NAT 中转宿主</div>
              <div className="text-[16px] font-bold text-amber-700 font-mono tabular-nums mt-0.5">
                {data.summary.total_nat_relays} <span className="text-[11px] text-slate-500 font-normal">区</span>
              </div>
            </div>

            <div className="bg-slate-50 border border-slate-200 rounded-md p-2.5">
              <div className="text-[11px] font-medium text-slate-500">自建线路机</div>
              <div className="text-[16px] font-bold text-blue-700 font-mono tabular-nums mt-0.5">
                {data.summary.total_transits} <span className="text-[11px] text-slate-500 font-normal">台</span>
              </div>
            </div>

            <div className="bg-slate-50 border border-slate-200 rounded-md p-2.5">
              <div className="text-[11px] font-medium text-slate-500">映射端口池</div>
              <div className="text-[16px] font-bold text-[#0f172a] font-mono tabular-nums mt-0.5">
                {data.summary.total_ports} <span className="text-[11px] text-slate-500 font-normal">口</span>
              </div>
            </div>

            <div className="bg-emerald-50 border border-emerald-200 rounded-md p-2.5">
              <div className="text-[11px] font-medium text-emerald-800">通畅链路</div>
              <div className="text-[16px] font-bold text-emerald-700 font-mono tabular-nums mt-0.5">
                {data.summary.online_links} <span className="text-[11px] text-emerald-700 font-normal">在线</span>
              </div>
            </div>

            <div
              className={`rounded-md p-2.5 border ${
                data.summary.fault_links > 0 ? 'bg-red-50 border-red-200' : 'bg-slate-50 border-slate-200'
              }`}
            >
              <div
                className={`text-[11px] font-medium ${
                  data.summary.fault_links > 0 ? 'text-red-700 font-bold' : 'text-slate-500'
                }`}
              >
                故障链路
              </div>
              <div
                className={`text-[16px] font-bold font-mono tabular-nums mt-0.5 ${
                  data.summary.fault_links > 0 ? 'text-red-700' : 'text-slate-600'
                }`}
              >
                {data.summary.fault_links}{' '}
                <span className="text-[11px] font-normal">
                  {data.summary.fault_links > 0 ? '中断' : '正常'}
                </span>
              </div>
            </div>
          </div>
        )}
      </div>

      {/* 2. Region Switcher Filter */}
      <div className="ashan-toolbar justify-between">
        <div className="flex flex-wrap items-center gap-2">
          <span className="text-[12.5px] font-semibold text-slate-700">中转区域</span>
          <div className="ashan-segmented">
            {availableRegions.map((reg) => (
              <button
                key={reg}
                type="button"
                onClick={() => setSelectedRegion(reg)}
                className={`ashan-seg-option ${selectedRegion === reg ? 'is-active' : ''}`}
              >
                {reg === 'ALL' ? '全部中转区' : `${reg} 区域`}
              </button>
            ))}
          </div>
        </div>

        {(selectedTransitId || selectedPort || selectedLandingId) && (
          <button
            type="button"
            onClick={() => {
              setSelectedTransitId(null);
              setSelectedPort(null);
              setSelectedLandingId(null);
            }}
            className="ashan-btn ashan-btn-ghost h-7 px-2 text-[11px] font-mono"
          >
            清除高亮选区
          </button>
        )}
      </div>

      {error && (
        <div className="bg-red-50 border border-red-200 text-red-800 text-xs p-3 rounded-md flex items-center space-x-2">
          <AlertTriangle className="w-4 h-4 shrink-0" />
          <span>{error}</span>
        </div>
      )}

      {/* 3. Four-Stage Pipeline Grid */}
      <div className="grid grid-cols-1 md:grid-cols-4 gap-3 items-start">
        {/* Stage 1: Client */}
        <div className="space-y-2.5">
          <div className="flex items-center space-x-2 pb-1.5 border-b-2 border-slate-500">
            <span className="w-5 h-5 rounded-full bg-[#0f172a] text-white text-[11px] font-bold flex items-center justify-center font-mono">
              1
            </span>
            <h3 className="text-xs font-bold text-[#0f172a]">客户端接入</h3>
          </div>

          <div className="ashan-card p-3 space-y-2.5">
            <div className="flex items-center justify-between">
              <div className="flex items-center space-x-2">
                <Radio className="w-4 h-4 text-emerald-700" />
                <span className="text-xs font-bold text-[#0f172a]">本地探针入口</span>
              </div>
              <span className="ashan-badge badge-official font-mono">就绪</span>
            </div>

            <div className="text-[11px] text-slate-600 font-mono space-y-1 bg-slate-50 p-2 rounded-md border border-slate-200">
              <div>接入协议: SOCKS5 / HTTP</div>
              <div>发起模式: 沙箱隔离进程</div>
              <div>基准时延: ~0ms (环回)</div>
            </div>
          </div>
        </div>

        {/* Stage 2: Transit Nodes */}
        <div className="space-y-2.5">
          <div className="flex items-center space-x-2 pb-1.5 border-b-2 border-blue-600">
            <span className="w-5 h-5 rounded-full bg-blue-600 text-white text-[11px] font-bold flex items-center justify-center font-mono">
              2
            </span>
            <h3 className="text-xs font-bold text-[#0f172a]">自建专线线路机</h3>
          </div>

          <div className="space-y-2 max-h-[700px] overflow-y-auto pr-1">
            {!data || data.transits.length === 0 ? (
              <div className="ashan-card p-4 text-center text-xs text-slate-500">
                暂无链式专线前置机
              </div>
            ) : (
              data.transits.map((transit) => {
                const isSelected = selectedTransitId === transit.id;
                const isHighlighted = !hasSelection || highlightedTransitIds.has(transit.id);
                return (
                  <div
                    key={transit.id}
                    onClick={() => setSelectedTransitId(isSelected ? null : transit.id)}
                    className={`ashan-card p-3 transition cursor-pointer ${
                      isSelected
                        ? 'border-blue-600 ring-1 ring-blue-300 bg-blue-50/30'
                        : transit.online
                        ? 'hover:border-slate-400'
                        : 'border-red-300 bg-red-50/30'
                    } ${!isHighlighted ? 'opacity-45' : ''}`}
                  >
                    <div className="flex items-center justify-between gap-2">
                      <span className="text-xs font-bold text-[#0f172a] truncate max-w-[140px]" title={transit.name}>
                        {transit.name}
                      </span>
                      <span className={`ashan-badge font-mono tabular-nums ${transit.online ? 'badge-pending' : 'badge-danger'}`}>
                        {transit.online ? `${transit.latency_ms}ms` : '离线'}
                      </span>
                    </div>

                    <div className="text-[11px] text-slate-600 font-mono mt-1.5 flex items-center justify-between">
                      <span className="ashan-badge badge-void font-mono">{flagOf(transit.country)}</span>
                      <span className="text-slate-500 truncate max-w-[110px]">{transit.host}</span>
                    </div>
                  </div>
                );
              })
            )}
          </div>
        </div>

        {/* Stage 3: Multi-Region NAT Relays & Ports */}
        <div className="space-y-2.5">
          <div className="flex items-center space-x-2 pb-1.5 border-b-2 border-amber-600">
            <span className="w-5 h-5 rounded-full bg-amber-600 text-white text-[11px] font-bold flex items-center justify-center font-mono">
              3
            </span>
            <h3 className="text-xs font-bold text-[#0f172a]">多区 NAT 中转与端口池</h3>
          </div>

          <div className="space-y-2.5 max-h-[700px] overflow-y-auto pr-1">
            {filteredNATRelays.length === 0 ? (
              <div className="ashan-card p-4 text-center text-xs text-slate-500">
                该区域暂无 NAT 中转实例
              </div>
            ) : (
              filteredNATRelays.map((nat) => (
                <div key={nat.id} className="ashan-card p-3 space-y-2">
                  <div className="flex items-center justify-between gap-2">
                    <div className="flex items-center space-x-1.5 min-w-0">
                      <Server className="w-3.5 h-3.5 text-amber-700 shrink-0" />
                      <span className="text-xs font-bold text-[#0f172a] truncate">{nat.name}</span>
                    </div>
                    <span className="ashan-badge badge-draft font-mono tabular-nums shrink-0">
                      {nat.region} · {nat.public_ip}
                    </span>
                  </div>

                  <div>
                    <div className="text-[11px] font-semibold text-slate-500 mb-1.5 font-mono">
                      端口池 ({nat.ports.length})
                    </div>
                    <div className="grid grid-cols-2 gap-1.5">
                      {nat.ports.map((p) => {
                        const isSelected = selectedPort === p.port;
                        const isPortMatched = !hasSelection || highlightedPorts.has(p.port);
                        return (
                          <button
                            key={p.port}
                            type="button"
                            onClick={() => setSelectedPort(isSelected ? null : p.port)}
                            className={`p-2 rounded-md text-left transition border text-[11px] font-mono tabular-nums ${
                              isSelected
                                ? 'bg-amber-100 border-amber-500 text-amber-950 ring-1 ring-amber-400'
                                : hasSelection && isPortMatched
                                ? 'bg-amber-50 border-amber-300 text-amber-900'
                                : p.online
                                ? 'bg-slate-50 border-slate-200 hover:border-slate-400 text-[#0f172a]'
                                : 'bg-red-50 border-red-200 text-red-700'
                            } ${!isPortMatched ? 'opacity-45' : ''}`}
                          >
                            <div className="font-bold flex items-center justify-between gap-1">
                              <span>:{p.port}</span>
                              <span className="text-[11px] uppercase text-slate-500 font-sans truncate">
                                {p.region ? `${p.region}·` : ''}
                                {p.proto || '—'}
                              </span>
                            </div>
                            <div className="text-[11px] text-slate-600 truncate mt-0.5" title={p.target_node}>
                              {p.online ? `${p.latency_ms}ms` : '断开'} · {p.target_node}
                            </div>
                          </button>
                        );
                      })}
                    </div>
                  </div>
                </div>
              ))
            )}
          </div>
        </div>

        {/* Stage 4: Real Residential Landings */}
        <div className="space-y-2.5">
          <div className="flex items-center space-x-2 pb-1.5 border-b-2 border-emerald-600">
            <span className="w-5 h-5 rounded-full bg-emerald-700 text-white text-[11px] font-bold flex items-center justify-center font-mono">
              4
            </span>
            <h3 className="text-xs font-bold text-[#0f172a]">真实家宽落地</h3>
          </div>

          <div className="space-y-2 max-h-[700px] overflow-y-auto pr-1">
            {!data || data.landings.length === 0 ? (
              <div className="ashan-card p-4 text-center text-xs text-slate-500">
                暂无落地节点探测数据
              </div>
            ) : (
              data.landings.map((landing) => {
                const isSelected = selectedLandingId === landing.id;
                const isHighlighted = !hasSelection || highlightedLandingIds.has(landing.id);
                return (
                  <div
                    key={landing.id}
                    onClick={() => setSelectedLandingId(isSelected ? null : landing.id)}
                    className={`ashan-card p-3 transition cursor-pointer ${
                      isSelected
                        ? 'border-emerald-600 bg-emerald-50/30 ring-1 ring-emerald-300'
                        : hasSelection && isHighlighted
                        ? 'border-emerald-400 bg-emerald-50/20'
                        : landing.online
                        ? 'hover:border-slate-400'
                        : 'border-red-300 bg-red-50/30'
                    } ${!isHighlighted ? 'opacity-45' : ''}`}
                  >
                    <div className="flex items-center justify-between gap-2">
                      <span className="text-xs font-bold text-[#0f172a] truncate max-w-[140px]" title={landing.tag}>
                        {landing.tag}
                      </span>
                      <span className={`ashan-badge font-mono ${landing.online ? 'badge-official' : 'badge-danger'}`}>
                        {landing.online ? '在线' : '离线'}
                      </span>
                    </div>

                    <div className="mt-2 text-[11px] font-mono tabular-nums text-slate-700 bg-slate-50 p-2 rounded-md border border-slate-200 space-y-0.5">
                      <div className="flex items-center justify-between">
                        <span className="text-slate-500 font-sans">落地 IP</span>
                        <span className="font-bold text-[#0f172a]">{landing.exit_ip || '未获取'}</span>
                      </div>
                      <div className="flex items-center justify-between">
                        <span className="text-slate-500 font-sans">归属地</span>
                        <span>
                          {landing.city || landing.country} ({landing.country})
                        </span>
                      </div>
                      <div className="flex items-center justify-between">
                        <span className="text-slate-500 font-sans">属性</span>
                        <span className="font-bold text-blue-700">{landing.ip_type}</span>
                      </div>
                    </div>

                    <div className="mt-2 flex items-center justify-between text-[11px]">
                      <span className={`ashan-badge font-mono ${landing.china_exit ? 'badge-draft' : 'badge-official'}`}>
                        {landing.china_exit ? '送中' : '不送中'}
                      </span>
                      <span className="text-slate-500 font-mono truncate max-w-[120px]">{landing.isp}</span>
                    </div>
                  </div>
                );
              })
            )}
          </div>
        </div>
      </div>

      {/* 4. End-to-End Chained Paths */}
      {data && matchedChains.length > 0 && (
        <div className="ashan-card p-3.5 space-y-2.5">
          <div className="flex flex-wrap items-center justify-between gap-2">
            <div className="flex items-center space-x-2">
              <Layers className="w-4 h-4 text-[#0f172a]" />
              <h3 className="text-xs font-bold text-[#0f172a] font-mono tabular-nums">
                实测四阶链式通路 ({matchedChains.filter((c) => c.status === 'ok').length}/{matchedChains.length} 条通畅)
              </h3>
            </div>
            <span className="text-[11px] text-slate-500 font-mono">点击上方节点可筛选链路</span>
          </div>

          <div className="grid grid-cols-1 lg:grid-cols-2 gap-2 max-h-[280px] overflow-y-auto pr-1">
            {matchedChains.map((c) => (
              <div
                key={c.id}
                className={`flex items-center justify-between px-2.5 py-1.5 rounded-md border text-[11px] font-mono tabular-nums ${
                  c.status === 'ok'
                    ? 'bg-emerald-50/50 border-emerald-200 text-[#0f172a]'
                    : 'bg-red-50/50 border-red-200 text-red-800'
                }`}
              >
                <div className="flex items-center space-x-1.5 min-w-0 truncate">
                  <span className="ashan-badge badge-pending shrink-0">{c.transitName}</span>
                  <ArrowRight className="w-3 h-3 text-slate-400 shrink-0" />
                  <span className="ashan-badge badge-draft shrink-0">
                    {c.natIP}:{c.port}
                  </span>
                  <ArrowRight className="w-3 h-3 text-slate-400 shrink-0" />
                  <span className="ashan-badge badge-official truncate" title={c.landingTag}>
                    {c.landingTag}
                  </span>
                </div>
                <span className={`ml-2 shrink-0 font-bold ${c.status === 'ok' ? 'text-emerald-700' : 'text-red-700'}`}>
                  {c.status === 'ok' ? `${c.latencyMs}ms` : '中断'}
                </span>
              </div>
            ))}
          </div>
        </div>
      )}
    </div>
  );
};
