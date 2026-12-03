import React, { useState } from 'react';
import {
  Activity,
  Network,
  Gauge,
  Globe,
  RotateCw,
  Play,
  ShieldAlert,
  Terminal,
  ArrowRight,
  Pause,
} from 'lucide-react';
import { MonitorStatusMap, NodeProbeResult } from '../types';
import { MonitorDashboard } from './MonitorDashboard';
import { TopologyView } from './TopologyView';
import { SandboxProbeDrawer } from './SandboxProbeDrawer';
import { useFeedback } from '../context/FeedbackContext';

interface BlockedNodeInfo {
  name: string;
  blocked_port: number;
  status_text?: string;
  target_ip?: string;
}

interface OverviewWorkspaceProps {
  statusMap: MonitorStatusMap;
  blockedNodes: BlockedNodeInfo[];
  speedTestCount: number;
  lastSpeedTestTime: string | null;
  splitCheckCount: number;
  lastSplitCheckTime: string | null;
  pollingInterval: number;
  onPollingIntervalChange: (sec: number) => void;
  onTriggerInspection: (split: boolean) => Promise<void>;
  onTriggerSpeedTest: () => Promise<void>;
  isSpeedTesting: boolean;
  isInspecting: boolean;
  onOpenReport: (node: NodeProbeResult, initialTab?: 'overview' | 'ip_intelligence' | 'history' | 'logs') => void;
  onRetestNode: (node: NodeProbeResult) => Promise<void>;
  onSpeedTestNode: (node: NodeProbeResult) => Promise<void>;
  onOpenHealingWizard: (nodeName?: string) => void;
}

export const OverviewWorkspace: React.FC<OverviewWorkspaceProps> = ({
  statusMap,
  blockedNodes,
  speedTestCount,
  lastSpeedTestTime,
  splitCheckCount,
  lastSplitCheckTime,
  pollingInterval,
  onPollingIntervalChange,
  onTriggerInspection,
  onTriggerSpeedTest,
  isSpeedTesting,
  isInspecting,
  onOpenReport,
  onRetestNode,
  onSpeedTestNode,
  onOpenHealingWizard,
}) => {
  const { nodeErrors, navigateTo } = useFeedback();
  const [subView, setSubView] = useState<'nodes' | 'topology'>('nodes');
  const [sandboxOpen, setSandboxOpen] = useState(false);

  const errorList = Object.entries(nodeErrors);

  return (
    <div className="space-y-3">
      <div className="ashan-card p-2.5 flex flex-col gap-2.5">
        <div className="flex flex-wrap items-center justify-between gap-2.5">
          {/* Left: Sub-view switcher + Quota indicators */}
          <div className="flex flex-wrap items-center gap-2">
            <div className="ashan-segmented">
              <button
                type="button"
                onClick={() => setSubView('nodes')}
                className={`ashan-seg-option ${subView === 'nodes' ? 'is-active' : ''}`}
              >
                <Activity className="w-3.5 h-3.5" />
                <span>节点明细与家宽池</span>
              </button>
              <button
                type="button"
                onClick={() => setSubView('topology')}
                className={`ashan-seg-option ${subView === 'topology' ? 'is-active' : ''}`}
              >
                <Network className="w-3.5 h-3.5" />
                <span>四阶网络拓扑图</span>
              </button>
            </div>

            <div className="h-8 inline-flex items-center gap-1.5 bg-slate-50 border border-slate-200 px-2.5 rounded-md text-[11px]">
              <Gauge className="w-3.5 h-3.5 text-slate-600" />
              <span className="text-slate-500">10M 测速</span>
              <span className="font-mono tabular-nums font-semibold text-[#0f172a]">{Math.min(speedTestCount, 2)}/2</span>
              {lastSpeedTestTime && (
                <span className="font-mono tabular-nums text-slate-500">{lastSpeedTestTime}</span>
              )}
            </div>

            <div className="h-8 inline-flex items-center gap-1.5 bg-slate-50 border border-slate-200 px-2.5 rounded-md text-[11px]">
              <Globe className="w-3.5 h-3.5 text-slate-600" />
              <span className="text-slate-500">分流探测</span>
              <span className="font-mono tabular-nums font-semibold text-[#0f172a]">{Math.min(splitCheckCount, 1)}/1</span>
              {lastSplitCheckTime && (
                <span className="font-mono tabular-nums text-slate-500">{lastSplitCheckTime}</span>
              )}
            </div>
          </div>

          {/* Right: Polling & Action Buttons */}
          <div className="flex flex-wrap items-center gap-2">
            <div className="ashan-segmented" role="group" aria-label="自动刷新间隔">
              {[2, 10, 30].map((sec) => (
                <button
                  key={sec}
                  type="button"
                  onClick={() => onPollingIntervalChange(sec)}
                  className={`ashan-seg-option font-mono tabular-nums ${
                    pollingInterval === sec ? 'is-active' : ''
                  }`}
                >
                  {sec}s
                </button>
              ))}
              <button
                type="button"
                onClick={() => onPollingIntervalChange(0)}
                className={`ashan-seg-option ${pollingInterval === 0 ? 'is-active' : ''}`}
                title="暂停自动刷新"
                aria-label="暂停自动刷新"
              >
                <Pause className="w-3 h-3" />
              </button>
            </div>

            <button
              type="button"
              onClick={() => onTriggerInspection(false)}
              disabled={isInspecting}
              className="ashan-btn ashan-btn-secondary"
            >
              <RotateCw className={`w-3.5 h-3.5 ${isInspecting ? 'animate-spin text-blue-600' : 'text-slate-600'}`} />
              <span>立即巡检</span>
            </button>

            <button
              type="button"
              onClick={() => onTriggerInspection(true)}
              disabled={isInspecting}
              className="ashan-btn ashan-btn-secondary"
            >
              <Play className="w-3 h-3 text-slate-700" />
              <span>含分流巡检</span>
            </button>

            <button
              type="button"
              onClick={onTriggerSpeedTest}
              disabled={isSpeedTesting}
              className="ashan-btn ashan-btn-primary"
            >
              <Gauge className={`w-3.5 h-3.5 ${isSpeedTesting ? 'animate-spin' : ''}`} />
              <span>{isSpeedTesting ? '测速队列中...' : '全量 10M 测速'}</span>
            </button>

            <button
              type="button"
              onClick={() => setSandboxOpen(true)}
              className="ashan-btn ashan-btn-secondary"
            >
              <Terminal className="w-3.5 h-3.5 text-slate-600" />
              <span>沙箱测链接</span>
            </button>
          </div>
        </div>

        {/* Inline Port-Blocked Alert Strip */}
        {blockedNodes.length > 0 && (
          <div className="flex flex-wrap items-center justify-between gap-2 bg-red-50 border border-red-200 rounded-md px-3 py-2 text-xs">
            <div className="flex items-center gap-2 text-red-800">
              <ShieldAlert className="w-4 h-4 text-red-600 shrink-0" />
              <span className="font-semibold">
                {blockedNodes.length} 个节点端口疑似遭阻断：
              </span>
              <span className="font-mono tabular-nums">
                {blockedNodes.map((n) => `${n.name}:${n.blocked_port}`).join(' · ')}
              </span>
            </div>
            <button
              type="button"
              onClick={() => onOpenHealingWizard(blockedNodes[0]?.name)}
              className="ashan-btn ashan-btn-danger h-7 px-2.5 text-[11px]"
            >
              <span>启动自愈向导</span>
              <ArrowRight className="w-3 h-3" />
            </button>
          </div>
        )}

        {/* Inline Active Node Action Errors */}
        {errorList.length > 0 && (
          <div className="bg-amber-50 border border-amber-200 rounded-md px-3 py-2 text-xs space-y-1">
            {errorList.slice(0, 3).map(([nodeName, errInfo]) => (
              <div key={nodeName} className="flex flex-wrap items-center justify-between gap-2">
                <div className="font-mono text-amber-950 truncate">
                  <span className="font-bold">[{nodeName}]</span>{' '}
                  <span>{errInfo.message}</span>
                </div>
                {errInfo.action && (
                  <button
                    type="button"
                    onClick={() => navigateTo(errInfo.action!.tab, errInfo.action!.focusSection)}
                    className="inline-flex items-center text-blue-700 hover:text-blue-900 font-semibold shrink-0"
                  >
                    {errInfo.action.label}
                    <ArrowRight className="w-3 h-3 ml-0.5" />
                  </button>
                )}
              </div>
            ))}
          </div>
        )}
      </div>

      {subView === 'nodes' ? (
        <MonitorDashboard
          statusMap={statusMap}
          onOpenReport={onOpenReport}
          onRetestNode={onRetestNode}
          onSpeedTestNode={onSpeedTestNode}
          onOpenHealingWizard={onOpenHealingWizard}
          isInspecting={isInspecting}
        />
      ) : (
        <TopologyView onOpenReport={(node) => onOpenReport(node)} />
      )}

      <SandboxProbeDrawer open={sandboxOpen} onClose={() => setSandboxOpen(false)} />
    </div>
  );
};
