import React, { useEffect, useState } from 'react';
import {
  Activity,
  Wrench,
  Settings,
  LogOut,
  ShieldCheck,
  Radio,
  Layers,
  Terminal,
  History,
} from 'lucide-react';
import { WorkspaceTab, useFeedback } from '../context/FeedbackContext';
import { getVersion } from '../api/client';

export type TabType = WorkspaceTab;

interface HeaderProps {
  currentTab: TabType;
  onTabChange: (tab: TabType) => void;
  onLogout: () => void;
  isInspecting: boolean;
}

export const Header: React.FC<HeaderProps> = ({
  currentTab,
  onTabChange,
  onLogout,
  isInspecting,
}) => {
  const { consoleOpen, setConsoleOpen, unreadErrors, logs } = useFeedback();
  const [buildVersion, setBuildVersion] = useState('');

  useEffect(() => {
    let alive = true;
    getVersion()
      .then((v) => {
        if (alive) setBuildVersion(v.version || '');
      })
      .catch(() => {
        // Ignore version lookup failures
      });
    return () => {
      alive = false;
    };
  }, []);

  const tabs: Array<{ id: TabType; label: string; icon: React.FC<{ className?: string }> }> = [
    { id: 'overview', label: '节点与拓扑总览', icon: Activity },
    { id: 'pipeline', label: '订阅与策略编排', icon: Layers },
    { id: 'vps', label: 'VPS 资产与自愈', icon: Wrench },
    { id: 'records', label: '记录与日志', icon: History },
    { id: 'settings', label: '系统设置与日志', icon: Settings },
  ];

  return (
    <header className="bg-white border-b border-slate-200 sticky top-0 z-30">
      <div className="max-w-7xl mx-auto px-4 sm:px-6 lg:px-8">
        <div className="flex justify-between h-12 items-center gap-3">
          {/* Brand Logo */}
          <div className="flex items-center space-x-2.5 shrink-0">
            <div className="w-7 h-7 rounded-md bg-[#0f172a] text-white flex items-center justify-center">
              <Radio className="w-4 h-4" />
            </div>
            <div className="flex items-center space-x-2">
              <span className="font-bold text-[#0f172a] text-[15px] tracking-tight">vpn-probe</span>
              {buildVersion && (
                <span
                  className="hidden sm:inline-flex items-center px-1.5 h-5 rounded bg-slate-100 text-slate-600 border border-slate-200 text-[11px] font-mono leading-none"
                  title="构建版本"
                >
                  {buildVersion}
                </span>
              )}
              {isInspecting ? (
                <span className="ashan-badge badge-pending">
                  <span className="w-1.5 h-1.5 rounded-full bg-blue-600" />
                  巡检中
                </span>
              ) : (
                <span className="hidden sm:inline-flex ashan-badge badge-official">
                  <span className="w-1.5 h-1.5 rounded-full bg-emerald-600" />
                  监听中
                </span>
              )}
            </div>
          </div>

          {/* Unified Navigation Workspaces */}
          <nav className="hidden md:flex items-center ashan-segmented">
            {tabs.map((tab) => {
              const Icon = tab.icon;
              const active = currentTab === tab.id;
              return (
                <button
                  key={tab.id}
                  type="button"
                  onClick={() => onTabChange(tab.id)}
                  className={`ashan-seg-option ${active ? 'is-active' : ''}`}
                >
                  <Icon className={`w-3.5 h-3.5 ${active ? 'text-[#0f172a]' : 'text-slate-400'}`} />
                  <span>{tab.label}</span>
                </button>
              );
            })}
          </nav>

          {/* Right Controls: Station Console Trigger + Auth Badge + Logout */}
          <div className="flex items-center space-x-2 shrink-0">
            <button
              type="button"
              onClick={() => setConsoleOpen((o) => !o)}
              title="展开或收起底部台位操作日志"
              className={`h-8 inline-flex items-center px-2.5 rounded-md text-[11px] font-mono border transition ${
                consoleOpen
                  ? 'bg-[#0f172a] text-white border-[#0f172a]'
                  : unreadErrors > 0
                  ? 'bg-red-50 text-red-700 border-red-300'
                  : 'bg-white text-slate-700 border-slate-300 hover:bg-slate-50'
              }`}
            >
              <Terminal className="w-3.5 h-3.5 mr-1.5" />
              <span>台位日志</span>
              {unreadErrors > 0 ? (
                <span className="ml-1.5 px-1.5 rounded bg-red-600 text-white text-[11px] font-bold leading-tight">
                  {unreadErrors}
                </span>
              ) : logs.length > 0 ? (
                <span className="ml-1.5 text-[11px] opacity-75">{logs.length}</span>
              ) : null}
            </button>

            <div className="hidden lg:flex items-center space-x-1 h-8 text-[11px] text-slate-700 bg-slate-50 border border-slate-200 px-2.5 rounded-md font-mono">
              <ShieldCheck className="w-3.5 h-3.5 text-emerald-700" />
              <span>已鉴权</span>
            </div>

            <button
              type="button"
              onClick={onLogout}
              title="退出登录并清除 Token"
              className="h-8 w-8 inline-flex items-center justify-center text-slate-500 hover:text-[#0f172a] hover:bg-slate-100 rounded-md border border-transparent hover:border-slate-200 transition"
            >
              <LogOut className="w-4 h-4" />
            </button>
          </div>
        </div>

        {/* Mobile Nav */}
        <div className="md:hidden flex overflow-x-auto py-1.5 border-t border-slate-100 space-x-1">
          {tabs.map((tab) => {
            const Icon = tab.icon;
            const active = currentTab === tab.id;
            return (
              <button
                key={tab.id}
                type="button"
                onClick={() => onTabChange(tab.id)}
                className={`flex-shrink-0 inline-flex items-center h-8 px-2.5 text-[12.5px] font-medium rounded-md border ${
                  active
                    ? 'bg-white text-[#0f172a] border-[#94a3b8] font-semibold'
                    : 'text-slate-600 border-transparent hover:bg-slate-100'
                }`}
              >
                <Icon className="w-3.5 h-3.5 mr-1" />
                <span>{tab.label}</span>
              </button>
            );
          })}
        </div>
      </div>
    </header>
  );
};
