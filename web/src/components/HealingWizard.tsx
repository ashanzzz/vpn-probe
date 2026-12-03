import React, { useState } from 'react';
import {
  X,
  Wrench,
  ArrowRight,
  CheckCircle2,
  AlertTriangle,
  Loader2,
  Copy,
  Check,
  RefreshCw,
  Terminal,
} from 'lucide-react';
import { api } from '../api/client';
import { PortHealResponse } from '../types';

interface HealingWizardProps {
  initialNodeName?: string;
  availableNodes: string[];
  onClose: () => void;
  onSuccess: (res: PortHealResponse) => void;
}

export const HealingWizard: React.FC<HealingWizardProps> = ({
  initialNodeName,
  availableNodes,
  onClose,
  onSuccess,
}) => {
  const [selectedNode, setSelectedNode] = useState(initialNodeName || availableNodes[0] || '');
  const [customPort, setCustomPort] = useState(() => Math.floor(20000 + Math.random() * 40000));
  const [loading, setLoading] = useState(false);
  const [error, setError] = useState<string | null>(null);
  const [result, setResult] = useState<PortHealResponse | null>(null);
  const [copied, setCopied] = useState(false);

  const handleRandomizePort = () => {
    setCustomPort(Math.floor(20000 + Math.random() * 40000));
  };

  const handleStartHeal = async () => {
    if (!selectedNode) {
      setError('请选择需要换端口自愈的目标节点');
      return;
    }

    setLoading(true);
    setError(null);

    try {
      const resp = await api.healPort(selectedNode, customPort);
      setResult(resp);
      onSuccess(resp);
    } catch (err: any) {
      setError(`换端口自愈失败: ${err.message || 'SSH 执行超时或远端拒绝'}`);
    } finally {
      setLoading(false);
    }
  };

  const handleCopyNewURL = () => {
    if (result?.new_url) {
      navigator.clipboard.writeText(result.new_url);
      setCopied(true);
      setTimeout(() => setCopied(false), 2000);
    }
  };

  return (
    <div className="fixed inset-0 z-50 flex items-center justify-center bg-slate-900/25 p-4">
      <div className="bg-white rounded-md shadow-xl max-w-lg w-full border border-slate-200 overflow-hidden flex flex-col">
        {/* Header */}
        <div className="px-5 py-3 border-b border-slate-200 flex items-center justify-between bg-slate-50">
          <div className="flex items-center space-x-2.5">
            <div className="w-7 h-7 rounded-md bg-red-50 border border-red-200 text-red-700 flex items-center justify-center">
              <Wrench className="w-3.5 h-3.5" />
            </div>
            <div>
              <h3 className="font-bold text-[#0f172a] text-[14px]">VPS 换端口自愈向导</h3>
              <p className="text-[11px] text-slate-500">SSH 改写配置 · 重启服务 · 同步 Sub-Store</p>
            </div>
          </div>
          <button
            type="button"
            onClick={onClose}
            className="p-1 text-slate-500 hover:text-[#0f172a] hover:bg-slate-200 rounded-md transition"
            aria-label="关闭"
          >
            <X className="w-4 h-4" />
          </button>
        </div>

        {/* Content Body */}
        <div className="p-5 space-y-4">
          {!result ? (
            <>
              <div>
                <label className="block text-xs font-semibold text-slate-700 mb-1.5">
                  1. 选择发生阻断的目标节点
                </label>
                <select
                  value={selectedNode}
                  onChange={(e) => setSelectedNode(e.target.value)}
                  disabled={loading}
                  className="ashan-select"
                >
                  {availableNodes.map((name) => (
                    <option key={name} value={name}>
                      {name}
                    </option>
                  ))}
                </select>
              </div>

              <div>
                <div className="flex justify-between items-center mb-1.5">
                  <label className="block text-xs font-semibold text-slate-700">
                    2. 指定迁移后的高位目标端口
                  </label>
                  <button
                    type="button"
                    onClick={handleRandomizePort}
                    disabled={loading}
                    className="text-[11px] text-blue-600 hover:text-blue-800 inline-flex items-center font-medium"
                  >
                    <RefreshCw className="w-3 h-3 mr-1" />
                    重新随机生成
                  </button>
                </div>
                <div className="relative">
                  <input
                    type="number"
                    min="10000"
                    max="65535"
                    value={customPort}
                    onChange={(e) => setCustomPort(parseInt(e.target.value) || 0)}
                    disabled={loading}
                    className="ashan-input h-9 px-3 text-sm font-mono tabular-nums"
                  />
                  <div className="absolute inset-y-0 right-0 pr-3 flex items-center pointer-events-none text-[11px] text-slate-400 font-mono tabular-nums">
                    10000-65535
                  </div>
                </div>
              </div>

              <div className="p-3 bg-slate-50 border border-slate-200 rounded-md space-y-1.5 text-[11px] text-slate-600">
                <div className="font-semibold text-slate-700 flex items-center">
                  <Terminal className="w-3.5 h-3.5 mr-1.5 text-slate-500" />
                  自动执行步骤
                </div>
                <div className="space-y-1 pl-4 font-mono tabular-nums">
                  <div>1. SSH 连接目标实例并备份原配置</div>
                  <div>2. 原地更新 inbound port 为 {customPort}</div>
                  <div>3. 重载远端服务并沙箱复测</div>
                  <div>4. 同步配置与 Sub-Store 订阅源</div>
                </div>
              </div>

              {error && (
                <div className="p-2.5 bg-red-50 border border-red-200 rounded-md text-xs text-red-700 flex items-start space-x-2">
                  <AlertTriangle className="w-4 h-4 text-red-600 flex-shrink-0 mt-0.5" />
                  <span>{error}</span>
                </div>
              )}
            </>
          ) : (
            <div className="space-y-3.5">
              <div className="p-3.5 bg-emerald-50 border border-emerald-200 rounded-md text-center space-y-1.5">
                <CheckCircle2 className="w-8 h-8 text-emerald-700 mx-auto" />
                <h4 className="text-sm font-bold text-emerald-900">换端口自愈完成</h4>
                <p className="text-xs text-emerald-800">{result.message}</p>
              </div>

              <div className="p-3 bg-slate-50 border border-slate-200 rounded-md space-y-1.5 text-xs">
                <div className="flex justify-between items-center py-1 border-b border-slate-200">
                  <span className="text-slate-500">原阻断端口</span>
                  <span className="font-mono tabular-nums text-red-700 line-through">{result.old_port}</span>
                </div>
                <div className="flex justify-between items-center py-1 border-b border-slate-200">
                  <span className="text-slate-500">新迁移端口</span>
                  <span className="font-mono tabular-nums font-bold text-emerald-700">{result.new_port}</span>
                </div>
                <div className="flex justify-between items-center py-1 border-b border-slate-200">
                  <span className="text-slate-500">Sub-Store 同步</span>
                  <span className={`ashan-badge ${result.substore_synced ? 'badge-official' : 'badge-void'}`}>
                    {result.substore_synced ? '已更新' : '跳过'}
                  </span>
                </div>
                <div className="flex justify-between items-center py-1">
                  <span className="text-slate-500">本地配置更新</span>
                  <span className={`ashan-badge ${result.config_synced ? 'badge-official' : 'badge-void'}`}>
                    {result.config_synced ? '已持久化' : '跳过'}
                  </span>
                </div>
              </div>

              {result.new_url && (
                <div>
                  <div className="text-xs font-semibold text-slate-700 mb-1">新节点链接</div>
                  <div className="p-2.5 bg-slate-100 rounded-md text-[11px] font-mono break-all text-slate-800 select-all border border-slate-200 flex items-center justify-between gap-2">
                    <span className="truncate">{result.new_url}</span>
                    <button
                      type="button"
                      onClick={handleCopyNewURL}
                      className="flex-shrink-0 text-blue-600 hover:text-blue-800 text-xs font-medium"
                      aria-label="复制新链接"
                    >
                      {copied ? <Check className="w-4 h-4 text-emerald-600" /> : <Copy className="w-4 h-4" />}
                    </button>
                  </div>
                </div>
              )}
            </div>
          )}
        </div>

        {/* Footer Actions */}
        <div className="px-5 py-3 bg-slate-50 border-t border-slate-200 flex justify-end space-x-2">
          {!result ? (
            <>
              <button
                type="button"
                onClick={onClose}
                disabled={loading}
                className="ashan-btn ashan-btn-secondary"
              >
                取消
              </button>
              <button
                type="button"
                onClick={handleStartHeal}
                disabled={loading}
                className="ashan-btn ashan-btn-danger"
              >
                {loading ? (
                  <>
                    <Loader2 className="w-3.5 h-3.5 animate-spin" />
                    <span>正在远程 SSH 自愈...</span>
                  </>
                ) : (
                  <>
                    <span>启动换端口自愈</span>
                    <ArrowRight className="w-3.5 h-3.5" />
                  </>
                )}
              </button>
            </>
          ) : (
            <button
              type="button"
              onClick={onClose}
              className="ashan-btn ashan-btn-primary"
            >
              完成并关闭
            </button>
          )}
        </div>
      </div>
    </div>
  );
};
