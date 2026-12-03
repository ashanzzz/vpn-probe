import React, { useState, useEffect } from 'react';
import {
  Server,
  Wrench,
  Download,
  RotateCw,
  CheckCircle2,
  AlertTriangle,
  Loader2,
  ShieldAlert,
  ArrowUpCircle,
  Cpu,
  History,
  ShieldCheck,
  Undo2,
  HardDrive,
  X,
  Play,
  Copy,
  Plus,
  Pencil,
  Trash2,
  Link2,
} from 'lucide-react';
import { api } from '../api/client';
import { ConfirmActionButton } from './ConfirmActionButton';
import { useFeedback } from '../context/FeedbackContext';
import {
  SoftwareInfo,
  BlockedAnalysisResult,
  BackupSnapshot,
  SafeUpgradeResponse,
  DeployVLESSResponse,
  ManagedVPS,
  HubCandidate,
} from '../types';

interface VPSCenterProps {
  onOpenHealingWizard: (nodeName: string) => void;
}

export const VPSCenter: React.FC<VPSCenterProps> = ({ onOpenHealingWizard }) => {
  const { pushActivity } = useFeedback();
  const [instances, setInstances] = useState<SoftwareInfo[]>([]);
  const [blockedAnalysis, setBlockedAnalysis] = useState<BlockedAnalysisResult[]>([]);
  const [loading, setLoading] = useState(true);
  const [updatingNode, setUpdatingNode] = useState<string | null>(null);
  const [operatingNode, setOperatingNode] = useState<string | null>(null);
  const [message, setMessage] = useState<{ type: 'success' | 'error' | 'warning'; text: string } | null>(null);

  const [safeUpgradeResult, setSafeUpgradeResult] = useState<SafeUpgradeResponse | null>(null);

  const [deployTarget, setDeployTarget] = useState<SoftwareInfo | null>(null);
  const [deployNodeName, setDeployNodeName] = useState('');
  const [deployPort, setDeployPort] = useState('');
  const [deploySNI, setDeploySNI] = useState('');
  const [deploying, setDeploying] = useState(false);
  const [deployResult, setDeployResult] = useState<DeployVLESSResponse | null>(null);

  const [copiedVless, setCopiedVless] = useState<string | null>(null);
  const [installTarget, setInstallTarget] = useState<SoftwareInfo | null>(null);
  const [installSoftware, setInstallSoftware] = useState<'sing-box' | '3x-ui'>('sing-box');
  const [installing, setInstalling] = useState(false);

  const [activeBackupVPS, setActiveBackupVPS] = useState<SoftwareInfo | null>(null);
  const [activeBackupTarget, setActiveBackupTarget] = useState<{ software?: string; container_name?: string }>({});
  const [backups, setBackups] = useState<BackupSnapshot[]>([]);
  const [loadingBackups, setLoadingBackups] = useState(false);
  const [restoringSnapshotId, setRestoringSnapshotId] = useState<string | null>(null);
  const [creatingBackup, setCreatingBackup] = useState(false);

  const [managed, setManaged] = useState<ManagedVPS[]>([]);
  const [showForm, setShowForm] = useState(false);
  const [editingId, setEditingId] = useState<string | null>(null);
  const [showImport, setShowImport] = useState(false);
  const [hubCandidates, setHubCandidates] = useState<HubCandidate[]>([]);
  const [selectedIds, setSelectedIds] = useState<string[]>([]);
  const [savingInstance, setSavingInstance] = useState(false);
  const emptyForm = { name: '', ip: '', ssh_port: 22, ssh_user: 'root', ssh_password: '' };
  const [form, setForm] = useState(emptyForm);

  const refreshManaged = async () => {
    try {
      const res = await api.listManagedVPS();
      setManaged(res.instances || []);
    } catch {
      setManaged([]);
    }
  };

  const openCreate = () => {
    setEditingId(null);
    setForm(emptyForm);
    setShowForm(true);
  };

  const openEdit = (inst: ManagedVPS) => {
    setEditingId(inst.id);
    setForm({
      name: inst.name,
      ip: inst.ip,
      ssh_port: inst.ssh_port || 22,
      ssh_user: inst.ssh_user || 'root',
      ssh_password: '',
    });
    setShowForm(true);
  };

  const submitForm = async () => {
    setSavingInstance(true);
    setMessage(null);
    try {
      if (editingId) {
        await api.updateManagedVPS(editingId, form);
      } else {
        await api.createManagedVPS(form);
      }
      setShowForm(false);
      setEditingId(null);
      setForm(emptyForm);
      await Promise.all([refreshManaged(), fetchData(true)]);
      setMessage({ type: 'success', text: editingId ? '实例已更新' : '实例已添加' });
    } catch (err: any) {
      setMessage({ type: 'error', text: err.message || '保存失败' });
    } finally {
      setSavingInstance(false);
    }
  };

  const removeInstance = async (inst: ManagedVPS) => {
    try {
      await api.deleteManagedVPS(inst.id);
      await Promise.all([refreshManaged(), fetchData(true)]);
      setMessage({ type: 'success', text: `已移除 ${inst.name}` });
    } catch (err: any) {
      setMessage({ type: 'error', text: err.message || '移除失败' });
    }
  };

  const openImport = async () => {
    setShowImport(true);
    setSelectedIds([]);
    try {
      const res = await api.getHubCandidates();
      setHubCandidates(res.instances || []);
    } catch (err: any) {
      setHubCandidates([]);
      setMessage({ type: 'error', text: `拉取控制面实例失败: ${err.message}` });
    }
  };

  const submitImport = async () => {
    if (selectedIds.length === 0) return;
    setSavingInstance(true);
    try {
      const res = await api.importHubVPS(selectedIds);
      setShowImport(false);
      setSelectedIds([]);
      await Promise.all([refreshManaged(), fetchData(true)]);
      setMessage({ type: 'success', text: `已导入 ${res.imported} 台实例` });
    } catch (err: any) {
      setMessage({ type: 'error', text: err.message || '导入失败' });
    } finally {
      setSavingInstance(false);
    }
  };

  const handleRepair = async (inst: SoftwareInfo) => {
    const targetKey = inst.ip || inst.instance_name;
    setUpdatingNode(targetKey);
    setMessage(null);
    try {
      const res = await api.repairVPS(inst.instance_id);
      const tail = (res.output || '').trim().split('\n').slice(-2).join(' ');
      setMessage({ type: 'success', text: `二进制修复完成: ${tail}` });
      pushActivity({ level: 'success', source: 'VPS修复', title: '二进制修复完成', detail: `${inst.ip} ${tail}` });
      await fetchData(true);
    } catch (err: any) {
      setMessage({ type: 'error', text: `修复失败: ${err.message}` });
    } finally {
      setUpdatingNode(null);
    }
  };

  const fetchData = async (forceRefresh: boolean = false) => {
    setLoading(true);
    try {
      const [vpsData, analysisData] = await Promise.all([
        api.getVPSManagement(forceRefresh).catch(() => ({ total: 0, instances: [] })),
        api.getBlockedAnalysis().catch(() => ({ analysis: [], results: [] })),
      ]);
      setInstances(vpsData.instances || []);
      setBlockedAnalysis(analysisData.analysis || analysisData.results || []);
      void refreshManaged();
    } catch (err: any) {
      setMessage({ type: 'error', text: err.message || '获取 VPS 运维数据失败' });
    } finally {
      setLoading(false);
    }
  };

  useEffect(() => {
    fetchData();
  }, []);

  const appTargetKey = (inst: SoftwareInfo, software?: string, containerName?: string) => {
    const hostKey = inst.ip || inst.instance_name;
    if (!software) return hostKey;
    return `${hostKey}:${software}:${containerName || ''}`;
  };

  const handleSafeUpgrade = async (inst: SoftwareInfo, software?: string, containerName?: string) => {
    const targetKey = appTargetKey(inst, software, containerName);
    const label = software
      ? `${inst.instance_name} [${software}${containerName ? `/${containerName}` : ''}]`
      : inst.instance_name;
    setUpdatingNode(targetKey);
    setMessage(null);
    setSafeUpgradeResult(null);

    try {
      const res = await api.safeUpgradeVPS(inst.ip, inst.instance_name, software, containerName);
      setSafeUpgradeResult(res);
      if (res.success) {
        setMessage({
          type: 'success',
          text: `节点 ${label} (${inst.ip}) 安全升级成功：${res.previous_version} -> ${res.current_version}`,
        });
      } else if (res.rolled_back) {
        setMessage({
          type: 'warning',
          text: `节点 ${label} 冒烟失败已原子回滚：${res.rollback_reason || res.message}`,
        });
      } else {
        setMessage({
          type: 'error',
          text: `节点 ${label} 升级失败: ${res.message}`,
        });
      }
      await fetchData();
    } catch (err: any) {
      setMessage({ type: 'error', text: `安全升级异常: ${err.message}` });
    } finally {
      setUpdatingNode(null);
    }
  };

  const handleLifecycle = async (
    inst: SoftwareInfo,
    action: 'restart' | 'backup',
    software?: string,
    containerName?: string
  ) => {
    const targetKey = `${appTargetKey(inst, software, containerName)}:${action}`;
    setOperatingNode(targetKey);
    try {
      const res = await api.performVPSLifecycle(inst.ip, action, software, containerName);
      setMessage({ type: 'success', text: `操作成功: ${res.message || 'OK'}` });
      if (action === 'backup' && activeBackupVPS?.ip === inst.ip) {
        await loadBackups(inst.ip, software, containerName);
      }
      await fetchData();
    } catch (err: any) {
      setMessage({ type: 'error', text: `操作失败: ${err.message}` });
    } finally {
      setOperatingNode(null);
    }
  };

  const loadBackups = async (vpsId: string, software?: string, containerName?: string) => {
    setLoadingBackups(true);
    try {
      const res = await api.getVPSBackups(vpsId, software, containerName);
      setBackups(res.backups || []);
    } catch (err: any) {
      setMessage({ type: 'error', text: `读取快照失败: ${err.message}` });
    } finally {
      setLoadingBackups(false);
    }
  };

  const handleOpenBackups = async (inst: SoftwareInfo, software?: string, containerName?: string) => {
    setActiveBackupVPS(inst);
    setActiveBackupTarget({ software, container_name: containerName });
    await loadBackups(inst.ip, software, containerName);
  };

  const handleRestore = async (snapshotId: string) => {
    if (!activeBackupVPS) return;
    setRestoringSnapshotId(snapshotId);
    try {
      const res = await api.restoreVPSBackup(
        activeBackupVPS.ip,
        snapshotId,
        activeBackupTarget.software,
        activeBackupTarget.container_name
      );
      setMessage({ type: 'success', text: `快照还原成功: ${res.message || 'OK'}` });
      pushActivity({
        level: 'success',
        source: 'VPS快照',
        title: `${activeBackupVPS.ip} 快照还原成功`,
        detail: snapshotId,
      });
      await loadBackups(activeBackupVPS.ip, activeBackupTarget.software, activeBackupTarget.container_name);
      await fetchData();
    } catch (err: any) {
      setMessage({ type: 'error', text: `快照还原失败: ${err.message}` });
      pushActivity({
        level: 'error',
        source: 'VPS快照',
        title: `${activeBackupVPS.ip} 快照还原失败`,
        detail: err.message,
      });
    } finally {
      setRestoringSnapshotId(null);
    }
  };

  const handleCreateSnapshot = async () => {
    if (!activeBackupVPS) return;
    setCreatingBackup(true);
    try {
      const res = await api.performVPSLifecycle(
        activeBackupVPS.ip,
        'backup',
        activeBackupTarget.software,
        activeBackupTarget.container_name
      );
      setMessage({ type: 'success', text: `快照创建完成: ${res.message}` });
      await loadBackups(activeBackupVPS.ip, activeBackupTarget.software, activeBackupTarget.container_name);
    } catch (err: any) {
      setMessage({ type: 'error', text: `创建快照失败: ${err.message}` });
    } finally {
      setCreatingBackup(false);
    }
  };

  const suggestSafeNodeName = (inst: SoftwareInfo): string => {
    const raw =
      (inst.instance_name || inst.instance_id || 'NODE')
        .replace(/0\.1折|全球家宽|固定出口/gi, '')
        .replace(/[^a-zA-Z0-9\u4e00-\u9fa5]+/g, '-')
        .replace(/^-+|-+$/g, '')
        .slice(0, 18) || inst.instance_id;
    const upper = (inst.instance_name || '').toUpperCase();
    let cc = 'VPS';
    if (upper.includes('HK') || upper.includes('香港')) cc = 'HK';
    else if (upper.includes('JP') || upper.includes('日本') || upper.includes('东京')) cc = 'JP';
    else if (upper.includes('US') || upper.includes('美') || upper.includes('LAX')) cc = 'US';
    else if (upper.includes('SG') || upper.includes('新')) cc = 'SG';
    else if (upper.includes('TW') || upper.includes('台')) cc = 'TW';
    return `${cc}-${raw}${inst.is_nat ? '-NAT' : ''}`;
  };

  const handleOpenDeploy = (inst: SoftwareInfo) => {
    setDeployTarget(inst);
    setDeployNodeName(suggestSafeNodeName(inst));
    setDeployPort('');
    setDeploySNI('');
  };

  const handleConfirmDeploy = async (e: React.FormEvent) => {
    e.preventDefault();
    if (!deployTarget) return;
    const trimmedName = deployNodeName.trim();
    const lower = trimmedName.toLowerCase();
    if (!trimmedName) {
      setMessage({ type: 'error', text: '请填写线路机节点名称' });
      return;
    }
    if (['家宽', '动态', 'residential', 'resi', 'global'].some((kw) => lower.includes(kw))) {
      setMessage({ type: 'error', text: '线路机节点名禁止包含家宽/动态/residential/global 等关键字' });
      return;
    }

    const parsedPort = deployPort.trim() ? Number(deployPort.trim()) : 0;
    if (deployPort.trim() && (!Number.isInteger(parsedPort) || parsedPort <= 0 || parsedPort > 65535)) {
      setMessage({ type: 'error', text: '私网端口必须在 1-65535 之间，或留空自动分配' });
      return;
    }

    setDeploying(true);
    setMessage(null);
    setDeployResult(null);
    try {
      const res = await api.deployVLESS({
        vps_id: deployTarget.instance_id || deployTarget.ip,
        node_name: trimmedName,
        listen_port: parsedPort,
        sni: deploySNI.trim() || undefined,
      });
      setDeployResult(res);
      setMessage({ type: 'success', text: res.message || `已部署并接入线路机 ${res.node_name}` });
      setDeployTarget(null);
      await fetchData(true);
    } catch (err: any) {
      setMessage({ type: 'error', text: `部署 VLESS 失败: ${err.message}` });
    } finally {
      setDeploying(false);
    }
  };

  const handleCopyVless = (vlessUrl: string, ip: string) => {
    navigator.clipboard
      .writeText(vlessUrl)
      .then(() => {
        setCopiedVless(ip);
        setTimeout(() => setCopiedVless(null), 2000);
        pushActivity({ level: 'success', source: 'VPSCenter', title: '已复制 VLESS 链接', detail: ip });
      })
      .catch((err) => {
        setMessage({ type: 'error', text: `复制失败: ${err?.message || '剪贴板权限受限'}` });
      });
  };

  const handleInstall = async () => {
    if (!installTarget) return;
    setInstalling(true);
    setMessage(null);
    try {
      const res = await api.installVPSProxy(installTarget.instance_id || installTarget.ip, installSoftware);
      setMessage({ type: 'success', text: res.message || `${installSoftware} 安装成功` });
      pushActivity({ level: 'success', source: 'VPSCenter', title: `已安装 ${installSoftware}`, detail: installTarget.ip });
      setInstallTarget(null);
      await fetchData(true);
    } catch (err: any) {
      setMessage({ type: 'error', text: `安装失败: ${err.message}` });
    } finally {
      setInstalling(false);
    }
  };

  const isResidentialInstance = (inst: SoftwareInfo) => {
    const catLower = (inst.category || '').trim().toLowerCase();
    return (
      catLower === '全球家宽' ||
      catLower === '家宽' ||
      catLower === 'residential' ||
      (!catLower && /全球家宽|家宽|residential/i.test(inst.instance_name || ''))
    );
  };

  return (
    <div className="space-y-4">
      {/* Header bar */}
      <div className="ashan-card p-3.5 flex flex-wrap items-center justify-between gap-2.5">
        <div className="flex items-center space-x-2">
          <Cpu className="w-4 h-4 text-[#0f172a]" />
          <h2 className="text-[14px] font-bold text-[#0f172a]">VPS 资产与生命周期中心</h2>
          <span className="ashan-badge badge-pending font-mono tabular-nums">
            托管 {managed.length} / 运行实例 {instances.length}
          </span>
        </div>

        <div className="flex flex-wrap items-center gap-2">
          <button type="button" onClick={openCreate} className="ashan-btn ashan-btn-primary">
            <Plus className="w-3.5 h-3.5" />
            <span>添加 VPS</span>
          </button>
          <button type="button" onClick={openImport} className="ashan-btn ashan-btn-secondary">
            <Link2 className="w-3.5 h-3.5 text-slate-600" />
            <span>从控制面导入</span>
          </button>
          <button
            type="button"
            onClick={() => fetchData(true)}
            disabled={loading}
            className="ashan-btn ashan-btn-secondary"
          >
            <RotateCw className={`w-3.5 h-3.5 ${loading ? 'animate-spin text-blue-600' : 'text-slate-600'}`} />
            <span>刷新状态</span>
          </button>
        </div>
      </div>

      {message && (
        <div
          className={`px-3 py-2 rounded-md text-xs flex items-center justify-between border ${
            message.type === 'success'
              ? 'bg-emerald-50 text-emerald-800 border-emerald-200'
              : message.type === 'warning'
              ? 'bg-amber-50 text-amber-800 border-amber-200'
              : 'bg-red-50 text-red-800 border-red-200'
          }`}
        >
          <span>{message.text}</span>
          <button type="button" onClick={() => setMessage(null)} className="text-xs underline ml-2">
            关闭
          </button>
        </div>
      )}

      {/* 1. Managed Instances Table */}
      <div className="ashan-card overflow-hidden">
        <div className="px-3.5 py-2.5 border-b border-slate-200 flex items-center justify-between bg-slate-50">
          <div className="flex items-center space-x-2">
            <Server className="w-4 h-4 text-[#0f172a]" />
            <h3 className="text-xs font-bold text-[#0f172a]">托管实例清单</h3>
            <span className="ashan-badge badge-draft font-mono tabular-nums">{managed.length}</span>
          </div>
          <span className="text-[11px] font-mono text-slate-500">Hub 实例走控制面执行，免存密码</span>
        </div>

        <div className="ashan-table-wrap max-h-[380px] border-0 rounded-none">
          <table className="ashan-table">
            <thead>
              <tr>
                <th style={{ width: '200px' }}>名称</th>
                <th style={{ width: '160px' }}>实例 ID</th>
                <th style={{ width: '180px' }}>地址与端口</th>
                <th style={{ width: '100px' }}>执行通道</th>
                <th>来源</th>
                <th className="ashan-col-sticky-right text-right" style={{ width: '170px' }}>
                  操作
                </th>
              </tr>
            </thead>
            <tbody>
              {managed.length > 0 ? (
                managed.map((inst) => (
                  <tr key={inst.id} className={inst.disabled ? 'opacity-55' : ''}>
                    <td className="font-semibold text-[#0f172a]">{inst.name}</td>
                    <td className="font-mono tabular-nums text-[11px] text-slate-500">{inst.id}</td>
                    <td className="font-mono tabular-nums text-slate-700">
                      {inst.ip}
                      {inst.ssh_port && inst.exec_mode !== 'hub' ? `:${inst.ssh_port}` : ''}
                    </td>
                    <td>
                      <span
                        className={`ashan-badge font-mono ${
                          inst.exec_mode === 'hub' ? 'badge-pending' : 'badge-draft'
                        }`}
                      >
                        {inst.exec_mode === 'hub' ? 'HUB' : 'SSH'}
                      </span>
                    </td>
                    <td className="text-slate-600 text-[11px]">
                      {inst.source === 'hub' ? '控制面' : '手动'}
                      {inst.disabled ? ' · 已隐藏' : ''}
                    </td>
                    <td className="ashan-col-sticky-right text-right whitespace-nowrap">
                      <div className="inline-flex items-center space-x-1.5">
                        <button
                          type="button"
                          onClick={() => openEdit(inst)}
                          className="ashan-btn ashan-btn-secondary h-7 px-2 text-[11px]"
                        >
                          <Pencil className="w-3 h-3" />
                          <span>编辑</span>
                        </button>
                        <ConfirmActionButton
                          onConfirm={() => removeInstance(inst)}
                          confirmLabel="移除?"
                          className="ashan-btn ashan-btn-secondary h-7 px-2 text-[11px] text-red-700 hover:bg-red-50"
                        >
                          <Trash2 className="w-3 h-3" />
                          <span>移除</span>
                        </ConfirmActionButton>
                      </div>
                    </td>
                  </tr>
                ))
              ) : (
                <tr>
                  <td colSpan={6} className="text-center text-slate-500 py-6">
                    暂无托管实例，可点击「添加 VPS」或「从控制面导入」
                  </td>
                </tr>
              )}
            </tbody>
            <tfoot>
              <tr>
                <td colSpan={5} className="font-mono tabular-nums text-[11px] text-slate-600">
                  合计托管：{managed.length} 台（HUB {managed.filter((m) => m.exec_mode === 'hub').length} / SSH{' '}
                  {managed.filter((m) => m.exec_mode !== 'hub').length}）
                </td>
                <td className="ashan-col-sticky-right" />
              </tr>
            </tfoot>
          </table>
        </div>
      </div>

      {/* Safe Upgrade Smoke Result */}
      {safeUpgradeResult && (
        <div
          className={`p-3.5 rounded-md border ${
            safeUpgradeResult.success
              ? 'bg-emerald-50 border-emerald-200'
              : safeUpgradeResult.rolled_back
              ? 'bg-amber-50 border-amber-300'
              : 'bg-red-50 border-red-200'
          }`}
        >
          <div className="flex items-center justify-between pb-2 border-b border-slate-200">
            <div className="flex items-center space-x-2">
              {safeUpgradeResult.success ? (
                <ShieldCheck className="w-4 h-4 text-emerald-700" />
              ) : safeUpgradeResult.rolled_back ? (
                <Undo2 className="w-4 h-4 text-amber-700" />
              ) : (
                <AlertTriangle className="w-4 h-4 text-red-700" />
              )}
              <h3 className="text-xs font-bold text-[#0f172a]">
                {safeUpgradeResult.success
                  ? '安全升级与出网冒烟通过'
                  : safeUpgradeResult.rolled_back
                  ? '冒烟失败 · 已自动原子回滚'
                  : '升级执行异常'}
              </h3>
            </div>
            <button type="button" onClick={() => setSafeUpgradeResult(null)} className="text-slate-500 hover:text-slate-700">
              <X className="w-4 h-4" />
            </button>
          </div>

          <div className="grid grid-cols-1 md:grid-cols-4 gap-2.5 mt-2.5 text-xs">
            <div className="bg-white p-2.5 rounded-md border border-slate-200">
              <span className="text-slate-500 block text-[11px]">目标实例</span>
              <span className="font-mono font-semibold text-[#0f172a]">
                {safeUpgradeResult.ip} ({safeUpgradeResult.software_type})
              </span>
            </div>
            <div className="bg-white p-2.5 rounded-md border border-slate-200">
              <span className="text-slate-500 block text-[11px]">版本变更</span>
              <span className="font-mono tabular-nums text-[#0f172a]">
                {safeUpgradeResult.previous_version} → <strong>{safeUpgradeResult.current_version}</strong>
              </span>
            </div>
            <div className="bg-white p-2.5 rounded-md border border-slate-200">
              <span className="text-slate-500 block text-[11px]">预置备份</span>
              <span className="font-mono text-slate-700 truncate block" title={safeUpgradeResult.backup_created || '无'}>
                {safeUpgradeResult.backup_created || '未生成'}
              </span>
            </div>
            <div className="bg-white p-2.5 rounded-md border border-slate-200">
              <span className="text-slate-500 block text-[11px]">冒烟测试</span>
              {safeUpgradeResult.smoke_test ? (
                safeUpgradeResult.smoke_test.success ? (
                  <span className="text-emerald-700 font-semibold font-mono tabular-nums flex items-center">
                    <CheckCircle2 className="w-3.5 h-3.5 mr-1" />
                    通畅 ({safeUpgradeResult.smoke_test.latency_ms}ms)
                  </span>
                ) : (
                  <span className="text-red-700 font-semibold flex items-center">
                    <AlertTriangle className="w-3.5 h-3.5 mr-1" />
                    失败 ({safeUpgradeResult.smoke_test.error || '超时'})
                  </span>
                )
              ) : (
                <span className="text-slate-500">无关联节点</span>
              )}
            </div>
          </div>

          {safeUpgradeResult.rollback_reason && (
            <div className="mt-2 text-xs text-amber-900 bg-amber-100 p-2 rounded-md border border-amber-200">
              <strong>回滚原因：</strong>
              {safeUpgradeResult.rollback_reason}
            </div>
          )}
        </div>
      )}

      {/* Deploy VLESS Result */}
      {deployResult && (
        <div
          className={`p-3.5 rounded-md border ${
            deployResult.success ? 'bg-blue-50 border-blue-200' : 'bg-red-50 border-red-200'
          }`}
        >
          <div className="flex items-center justify-between pb-2 border-b border-slate-200">
            <div className="flex items-center space-x-2">
              <CheckCircle2 className="w-4 h-4 text-blue-700" />
              <h3 className="text-xs font-bold text-[#0f172a]">
                VLESS Reality 部署结果 · {deployResult.node_name}
              </h3>
            </div>
            <button type="button" onClick={() => setDeployResult(null)} className="text-slate-500 hover:text-slate-700">
              <X className="w-4 h-4" />
            </button>
          </div>
          <div className="grid grid-cols-1 md:grid-cols-4 gap-2.5 mt-2.5 text-xs">
            <div className="bg-white p-2.5 rounded-md border border-slate-200">
              <span className="text-slate-500 block text-[11px]">公网入口</span>
              <span className="font-mono font-semibold text-[#0f172a]">
                {deployResult.ip}:{deployResult.public_port} ({deployResult.deploy_mode})
              </span>
            </div>
            <div className="bg-white p-2.5 rounded-md border border-slate-200">
              <span className="text-slate-500 block text-[11px]">端口映射</span>
              <span className="font-mono tabular-nums text-[#0f172a]">
                私网 {deployResult.listen_port} → 公网 {deployResult.public_port}
              </span>
            </div>
            <div className="bg-white p-2.5 rounded-md border border-slate-200">
              <span className="text-slate-500 block text-[11px]">真机冒烟</span>
              <span className="font-mono tabular-nums font-semibold text-emerald-700">
                {deployResult.smoke_test?.success
                  ? `通畅 (${deployResult.smoke_test.latency_ms}ms)`
                  : deployResult.smoke_test?.error || '已跳过'}
              </span>
            </div>
            <div className="bg-white p-2.5 rounded-md border border-slate-200">
              <span className="text-slate-500 block text-[11px]">同步状态</span>
              <span className="font-mono text-[#0f172a]">
                配置:{deployResult.config_synced ? '已写' : '未写'} · 监控:{deployResult.monitor_synced ? '已写' : '未写'} ·
                订阅:{deployResult.substore_synced ? '已同步' : '待同步'}
              </span>
            </div>
          </div>
          {deployResult.vless_url && (
            <div className="mt-2.5 bg-white px-3 py-2 rounded-md border border-slate-200 flex items-center justify-between gap-3 text-xs">
              <div className="font-mono text-slate-700 truncate flex-1" title={deployResult.vless_url}>
                <span className="text-slate-400 mr-2">VLESS:</span>
                {deployResult.vless_url}
              </div>
              <button
                type="button"
                onClick={() => handleCopyVless(deployResult.vless_url, deployResult.ip)}
                className="ashan-btn ashan-btn-secondary h-7 px-2.5 text-[11px] shrink-0"
              >
                {copiedVless === deployResult.ip ? (
                  <>
                    <CheckCircle2 className="w-3 h-3 text-emerald-700" />
                    <span>已复制</span>
                  </>
                ) : (
                  <>
                    <Copy className="w-3 h-3" />
                    <span>复制 VLESS</span>
                  </>
                )}
              </button>
            </div>
          )}
        </div>
      )}

      {/* 2. Deep Blocked Analysis Table */}
      <div className="ashan-card overflow-hidden">
        <div className="px-3.5 py-2.5 border-b border-slate-200 bg-slate-50 flex items-center justify-between">
          <div className="flex items-center space-x-2">
            <ShieldAlert className="w-4 h-4 text-red-600" />
            <h3 className="text-xs font-bold text-[#0f172a]">墙况研判与自愈诊断矩阵</h3>
          </div>
          <span className="text-[11px] font-mono text-slate-500">国内/海外双向比对</span>
        </div>

        <div className="ashan-table-wrap max-h-[420px] border-0 rounded-none">
          <table className="ashan-table">
            <thead>
              <tr>
                <th style={{ width: '200px' }}>节点名称</th>
                <th style={{ width: '175px' }}>IP 与端口</th>
                <th style={{ width: '95px' }}>国内 TCP</th>
                <th className="text-right" style={{ width: '140px' }}>
                  海外拨号
                </th>
                <th style={{ width: '220px' }}>故障分类</th>
                <th>诊断建议</th>
                <th className="ashan-col-sticky-right text-right" style={{ width: '130px' }}>
                  操作
                </th>
              </tr>
            </thead>
            <tbody>
              {blockedAnalysis.length > 0 ? (
                blockedAnalysis.map((item, idx) => {
                  const isBlocked = item.fault_type === 'PORT_BLOCKED' || item.fault_type === 'port_blocked';
                  const isServerBlocked =
                    item.fault_type === 'SERVER_BLOCKED' ||
                    item.fault_type === 'server_blocked' ||
                    item.fault_type === 'ip_blocked';
                  const isProtocolMismatch =
                    item.fault_type === 'PROTOCOL_MISMATCH' || item.fault_type === 'protocol_mismatch';
                  const isCongestion =
                    item.fault_type === 'NETWORK_CONGESTION' || item.fault_type === 'network_congestion';
                  const isDirectBlocked =
                    item.fault_type === 'RESIDENTIAL_DIRECT_BLOCKED' ||
                    item.fault_type === 'residential_direct_blocked';
                  const isTunnelOffline =
                    item.fault_type === 'RESIDENTIAL_TUNNEL_OFFLINE' ||
                    item.fault_type === 'residential_tunnel_offline';
                  const isRelayDown =
                    item.fault_type === 'TRANSIT_RELAY_DOWN' || item.fault_type === 'transit_relay_down';
                  const isDown = item.fault_type === 'MACHINE_DOWN' || item.fault_type === 'machine_offline';
                  const isHealthy = item.fault_type === 'HEALTHY' || item.fault_type === 'none';

                  return (
                    <tr key={idx}>
                      <td className="font-semibold text-[#0f172a]">{item.node_name}</td>
                      <td className="font-mono tabular-nums text-slate-700">
                        {item.server_ip}:{item.server_port}
                      </td>
                      <td>
                        {item.domestic_tcp ? (
                          <span className="ashan-badge badge-official">连通</span>
                        ) : (
                          <span className="ashan-badge badge-danger">阻断</span>
                        )}
                      </td>
                      <td className="ashan-num">
                        {item.abroad_tcp ? (
                          <span className="text-emerald-700 font-semibold">
                            {item.abroad_rtt_ms}ms ({item.abroad_source || 'OK'})
                          </span>
                        ) : (
                          <span className="text-slate-400">失败</span>
                        )}
                      </td>
                      <td>
                        <span
                          className={`ashan-badge font-mono ${
                            isHealthy
                              ? 'badge-official'
                              : isBlocked || isServerBlocked
                              ? 'badge-danger'
                              : isDirectBlocked
                              ? 'badge-pending'
                              : 'badge-draft'
                          }`}
                        >
                          {isBlocked
                            ? 'PORT_BLOCKED (端口被墙)'
                            : isServerBlocked
                            ? 'SERVER_BLOCKED (整机被墙)'
                            : isProtocolMismatch
                            ? 'PROTOCOL_MISMATCH (配置错误)'
                            : isCongestion
                            ? 'CONGESTION (拥塞)'
                            : isDirectBlocked
                            ? 'DIRECT_BLOCKED (需链式)'
                            : isTunnelOffline
                            ? 'TUNNEL_OFFLINE (隧道断)'
                            : isRelayDown
                            ? 'RELAY_DOWN (中转宕机)'
                            : isDown
                            ? 'MACHINE_DOWN (关机)'
                            : isHealthy
                            ? 'HEALTHY (正常)'
                            : 'UNKNOWN'}
                        </span>
                      </td>
                      <td className="text-slate-600 ashan-cell-truncate" title={item.diagnostic_message}>
                        {item.recommended_action || item.diagnostic_message}
                      </td>
                      <td className="ashan-col-sticky-right text-right">
                        {item.can_auto_heal_port ? (
                          <button
                            type="button"
                            onClick={() => onOpenHealingWizard(item.node_name)}
                            className="ashan-btn ashan-btn-danger h-7 px-2.5 text-[11px]"
                          >
                            <Wrench className="w-3 h-3" />
                            <span>换端口自愈</span>
                          </button>
                        ) : (
                          <span className="text-slate-400 text-[11px]">无需自愈</span>
                        )}
                      </td>
                    </tr>
                  );
                })
              ) : (
                <tr>
                  <td colSpan={7} className="text-center text-slate-500 py-6">
                    暂无阻断分析数据
                  </td>
                </tr>
              )}
            </tbody>
            <tfoot>
              <tr>
                <td colSpan={6} className="font-mono tabular-nums text-[11px] text-slate-600">
                  合计检测：{blockedAnalysis.length} 条 · 可自愈换端口：
                  {blockedAnalysis.filter((b) => b.can_auto_heal_port).length}
                </td>
                <td className="ashan-col-sticky-right" />
              </tr>
            </tfoot>
          </table>
        </div>
      </div>

      {/* 3. VPS Instances & Software Lifecycle Table */}
      <div className="ashan-card overflow-hidden">
        <div className="px-3.5 py-2.5 border-b border-slate-200 bg-slate-50 flex items-center justify-between">
          <div className="flex items-center space-x-2">
            <Server className="w-4 h-4 text-[#0f172a]" />
            <h3 className="text-xs font-bold text-[#0f172a]">VPS 运行实例与软件生命周期</h3>
          </div>
          <span className="text-[11px] font-mono text-slate-500">SSH / Hub Lifecycle</span>
        </div>

        <div className="ashan-table-wrap max-h-[560px] border-0 rounded-none">
          <table className="ashan-table">
            <thead>
              <tr>
                <th style={{ width: '240px' }}>主机实例</th>
                <th style={{ width: '135px' }}>公网 IP</th>
                <th style={{ width: '110px' }}>代理软件</th>
                <th style={{ width: '95px' }}>部署模式</th>
                <th style={{ width: '170px' }}>版本 / 上游</th>
                <th style={{ width: '110px' }}>活跃端口</th>
                <th style={{ width: '150px' }}>VLESS 链接</th>
                <th style={{ width: '110px' }}>状态</th>
                <th className="ashan-col-sticky-right text-right" style={{ width: '320px' }}>
                  生命周期与安全升级
                </th>
              </tr>
            </thead>
            <tbody>
              {instances.length > 0 ? (
                instances.map((inst, idx) => {
                  const apps = inst.managed_apps && inst.managed_apps.length > 0 ? inst.managed_apps : [];
                  const primaryApp = apps.length === 1 ? apps[0] : undefined;
                  const targetKey = appTargetKey(inst, primaryApp?.app_type, primaryApp?.container_name);
                  const isUpdating = updatingNode === targetKey;
                  const isRestarting = operatingNode === `${targetKey}:restart`;
                  const isResidential = isResidentialInstance(inst);
                  const isUninstalled = (inst.software_type === 'none' || inst.status === 'not_installed') && apps.length === 0;

                  return (
                    <React.Fragment key={idx}>
                      <tr>
                        <td className="font-semibold text-[#0f172a]">
                          <div className="flex items-center gap-1.5">
                            <span>{inst.instance_name || inst.instance_id}</span>
                            {inst.instance_id && (
                              <span className="text-[11px] font-mono font-normal text-slate-500">
                                #{inst.instance_id}
                              </span>
                            )}
                          </div>
                          <div className="flex flex-wrap items-center gap-1 mt-1">
                            {inst.is_nat && (
                              <span className="ashan-badge badge-pending font-mono tabular-nums">
                                NAT{inst.port_limit ? ` ${inst.port_count || 0}/${inst.port_limit}` : ''}
                              </span>
                            )}
                            {inst.exec_mode === 'hub' && (
                              <span className="ashan-badge badge-draft font-mono">Hub</span>
                            )}
                            {isResidential && <span className="ashan-badge badge-draft">家宽只读</span>}
                            {inst.plan && <span className="ashan-badge badge-draft font-mono">{inst.plan}</span>}
                            {apps.length > 1 && (
                              <span className="ashan-badge badge-pending font-mono tabular-nums">
                                {apps.length} 组件
                              </span>
                            )}
                          </div>
                        </td>
                        <td className="font-mono tabular-nums text-slate-700">{inst.ip}</td>
                        <td className="font-mono">
                          <span className={`ashan-badge uppercase ${isUninstalled ? 'badge-draft' : 'badge-pending'}`}>
                            {inst.software_type}
                          </span>
                          {inst.container_name && (
                            <div className="text-[11px] text-slate-500 mt-0.5">{inst.container_name}</div>
                          )}
                        </td>
                        <td className="text-slate-600 font-mono">{inst.deploy_mode || 'none'}</td>
                        <td>
                          <div className="flex items-center space-x-1.5 font-mono tabular-nums">
                            <span className="font-semibold text-[#0f172a]">{inst.current_version || '-'}</span>
                            {inst.has_update && (
                              <span className="ashan-badge badge-draft">
                                <ArrowUpCircle className="w-3 h-3 mr-0.5 text-amber-600" />
                                {inst.latest_version}
                              </span>
                            )}
                          </div>
                        </td>
                        <td className="font-mono tabular-nums text-[11px] text-slate-700">
                          {inst.active_ports && inst.active_ports.length > 0 ? inst.active_ports.join(', ') : '-'}
                        </td>
                        <td>
                          {inst.vless_url ? (
                            <button
                              type="button"
                              onClick={() => handleCopyVless(inst.vless_url!, inst.ip)}
                              title={inst.vless_url}
                              className="ashan-btn ashan-btn-secondary h-7 px-2 text-[11px] font-mono max-w-[140px]"
                            >
                              {copiedVless === inst.ip ? (
                                <>
                                  <CheckCircle2 className="w-3 h-3 text-emerald-700 shrink-0" />
                                  <span>已复制</span>
                                </>
                              ) : (
                                <>
                                  <Copy className="w-3 h-3 shrink-0" />
                                  <span className="truncate">{inst.node_name || '复制链接'}</span>
                                </>
                              )}
                            </button>
                          ) : (
                            <span className="text-slate-400 text-[11px]">—</span>
                          )}
                        </td>
                        <td>
                          {inst.status === 'running' ? (
                            <span className="ashan-badge badge-official">running</span>
                          ) : inst.status === 'unreachable' ? (
                            <span className="ashan-badge badge-danger" title={inst.error_message}>
                              unreachable
                            </span>
                          ) : (
                            <span className="ashan-badge badge-draft">{inst.status || 'stopped'}</span>
                          )}
                        </td>
                        <td className="ashan-col-sticky-right text-right">
                          <div className="inline-flex items-center space-x-1.5">
                            {!isResidential && (
                              <>
                                <button
                                  type="button"
                                  onClick={() => handleOpenDeploy(inst)}
                                  disabled={deploying}
                                  className={`ashan-btn h-7 px-2 text-[11px] ${
                                    isUninstalled ? 'ashan-btn-primary' : 'ashan-btn-secondary'
                                  }`}
                                >
                                  <Play className="w-3 h-3" />
                                  <span>{isUninstalled ? '部署 VLESS' : '重装 VLESS'}</span>
                                </button>
                                {isUninstalled && (
                                  <button
                                    type="button"
                                    onClick={() => {
                                      setInstallTarget(inst);
                                      setInstallSoftware('sing-box');
                                    }}
                                    disabled={installing}
                                    className="ashan-btn ashan-btn-secondary h-7 px-2 text-[11px]"
                                  >
                                    <Download className="w-3 h-3" />
                                    <span>安装</span>
                                  </button>
                                )}
                              </>
                            )}

                            {isResidential && <span className="ashan-badge badge-draft">家宽只读</span>}

                            {!isResidential && !isUninstalled && apps.length <= 1 && (
                              <>
                                <button
                                  type="button"
                                  onClick={() =>
                                    handleLifecycle(inst, 'restart', primaryApp?.app_type, primaryApp?.container_name)
                                  }
                                  disabled={isRestarting || isUpdating}
                                  className="ashan-btn ashan-btn-secondary h-7 px-2 text-[11px]"
                                >
                                  <RotateCw className={`w-3 h-3 ${isRestarting ? 'animate-spin text-blue-600' : ''}`} />
                                  <span>重启</span>
                                </button>

                                <button
                                  type="button"
                                  onClick={() =>
                                    handleOpenBackups(inst, primaryApp?.app_type, primaryApp?.container_name)
                                  }
                                  className="ashan-btn ashan-btn-secondary h-7 px-2 text-[11px]"
                                >
                                  <History className="w-3 h-3" />
                                  <span>快照</span>
                                </button>

                                {inst.deploy_mode === 'native' && inst.software_type === 'sing-box' && (
                                  <button
                                    type="button"
                                    onClick={() => handleRepair(inst)}
                                    disabled={updatingNode === (inst.ip || inst.instance_name)}
                                    className="ashan-btn ashan-btn-secondary h-7 px-2 text-[11px]"
                                  >
                                    <Wrench className="w-3 h-3" />
                                    <span>修复</span>
                                  </button>
                                )}

                                <button
                                  type="button"
                                  onClick={() =>
                                    handleSafeUpgrade(inst, primaryApp?.app_type, primaryApp?.container_name)
                                  }
                                  disabled={isUpdating}
                                  className={`ashan-btn h-7 px-2 text-[11px] ${
                                    inst.has_update ? 'ashan-btn-primary' : 'ashan-btn-secondary'
                                  }`}
                                >
                                  {isUpdating ? (
                                    <>
                                      <Loader2 className="w-3 h-3 animate-spin" />
                                      <span>升级中</span>
                                    </>
                                  ) : (
                                    <>
                                      <ShieldCheck className="w-3 h-3" />
                                      <span>安全升级</span>
                                    </>
                                  )}
                                </button>
                              </>
                            )}
                          </div>
                        </td>
                      </tr>

                      {apps.length > 1 &&
                        apps.map((app, appIdx) => {
                          const appKey = appTargetKey(inst, app.app_type, app.container_name);
                          const appUpdating = updatingNode === appKey;
                          const appRestarting = operatingNode === `${appKey}:restart`;
                          return (
                            <tr key={`${idx}-app-${appIdx}`} className="bg-slate-50/70">
                              <td className="pl-7 font-mono text-[11px] text-slate-600">组件 #{appIdx + 1}</td>
                              <td className="font-mono text-[11px] text-slate-500">
                                {app.container_name || 'native'}
                              </td>
                              <td className="font-mono">
                                <span className="ashan-badge badge-pending uppercase">{app.app_type}</span>
                              </td>
                              <td className="text-slate-600 font-mono text-[11px]">{app.deploy_mode}</td>
                              <td className="font-mono tabular-nums text-[11px]">
                                <span className="font-semibold text-[#0f172a]">{app.current_version || '-'}</span>
                                {app.has_update && (
                                  <span className="ashan-badge badge-draft ml-1.5">{app.latest_version}</span>
                                )}
                              </td>
                              <td className="font-mono text-[11px] text-slate-500">{app.config_path || '-'}</td>
                              <td className="text-slate-400">—</td>
                              <td>
                                <span className={`ashan-badge ${app.status === 'running' ? 'badge-official' : 'badge-draft'}`}>
                                  {app.status || 'unknown'}
                                </span>
                              </td>
                              <td className="ashan-col-sticky-right text-right">
                                <div className="inline-flex items-center space-x-1.5">
                                  <button
                                    type="button"
                                    onClick={() => handleLifecycle(inst, 'restart', app.app_type, app.container_name)}
                                    disabled={appRestarting || appUpdating}
                                    className="ashan-btn ashan-btn-secondary h-7 px-2 text-[11px]"
                                  >
                                    <RotateCw className={`w-3 h-3 ${appRestarting ? 'animate-spin text-blue-600' : ''}`} />
                                    <span>重启</span>
                                  </button>
                                  <button
                                    type="button"
                                    onClick={() => handleOpenBackups(inst, app.app_type, app.container_name)}
                                    className="ashan-btn ashan-btn-secondary h-7 px-2 text-[11px]"
                                  >
                                    <History className="w-3 h-3" />
                                    <span>快照</span>
                                  </button>
                                  <button
                                    type="button"
                                    onClick={() => handleSafeUpgrade(inst, app.app_type, app.container_name)}
                                    disabled={appUpdating}
                                    className={`ashan-btn h-7 px-2 text-[11px] ${
                                      app.has_update ? 'ashan-btn-primary' : 'ashan-btn-secondary'
                                    }`}
                                  >
                                    {appUpdating ? '升级中' : '安全升级'}
                                  </button>
                                </div>
                              </td>
                            </tr>
                          );
                        })}
                    </React.Fragment>
                  );
                })
              ) : (
                <tr>
                  <td colSpan={9} className="text-center text-slate-500 py-8">
                    暂无 VPS 实例运行数据
                  </td>
                </tr>
              )}
            </tbody>
            <tfoot>
              <tr>
                <td colSpan={8} className="font-mono tabular-nums text-[11px] text-slate-600">
                  合计实例：{instances.length} 台 · 运行中：{instances.filter((i) => i.status === 'running').length} ·
                  可升级：{instances.filter((i) => i.has_update).length}
                </td>
                <td className="ashan-col-sticky-right" />
              </tr>
            </tfoot>
          </table>
        </div>
      </div>

      {/* 4. Snapshot Modal */}
      {activeBackupVPS && (
        <div className="fixed inset-0 z-50 flex items-center justify-center bg-[#0f172a]/25 p-4">
          <div className="ashan-card max-w-2xl w-full overflow-hidden flex flex-col max-h-[85vh] shadow-xl">
            <div className="px-4 py-3 border-b border-slate-200 bg-slate-50 flex items-center justify-between">
              <div className="flex items-center space-x-2">
                <HardDrive className="w-4 h-4 text-[#0f172a]" />
                <h3 className="text-sm font-bold text-[#0f172a]">
                  配置快照 · {activeBackupVPS.instance_name || activeBackupVPS.ip}
                  {activeBackupTarget.software
                    ? ` · ${activeBackupTarget.software}${
                        activeBackupTarget.container_name ? ` (${activeBackupTarget.container_name})` : ''
                      }`
                    : ''}
                </h3>
              </div>
              <button
                type="button"
                onClick={() => setActiveBackupVPS(null)}
                className="text-slate-500 hover:text-slate-700 p-1"
              >
                <X className="w-4 h-4" />
              </button>
            </div>

            <div className="p-4 overflow-y-auto space-y-3 flex-1">
              <div className="flex items-center justify-between">
                <p className="text-xs text-slate-600 font-mono">节点 IP: {activeBackupVPS.ip}</p>
                <button
                  type="button"
                  onClick={handleCreateSnapshot}
                  disabled={creatingBackup}
                  className="ashan-btn ashan-btn-primary"
                >
                  {creatingBackup ? (
                    <>
                      <Loader2 className="w-3.5 h-3.5 animate-spin" />
                      <span>创建中...</span>
                    </>
                  ) : (
                    <>
                      <HardDrive className="w-3.5 h-3.5" />
                      <span>创建快照</span>
                    </>
                  )}
                </button>
              </div>

              {loadingBackups ? (
                <div className="py-10 text-center text-xs text-slate-500 flex flex-col items-center">
                  <Loader2 className="w-5 h-5 animate-spin text-[#0f172a] mb-2" />
                  <span>正在读取远程快照列表...</span>
                </div>
              ) : backups.length > 0 ? (
                <div className="border border-slate-200 rounded-md overflow-hidden divide-y divide-slate-200">
                  {backups.map((snap) => (
                    <div key={snap.id} className="p-3 bg-white hover:bg-slate-50 flex items-center justify-between text-xs">
                      <div className="space-y-0.5">
                        <div className="font-mono font-semibold text-[#0f172a]">{snap.file_name}</div>
                        <div className="text-slate-500 font-mono tabular-nums text-[11px]">
                          {snap.created_at} · {snap.size_bytes} B
                        </div>
                      </div>

                      <ConfirmActionButton
                        onConfirm={() => handleRestore(snap.id)}
                        confirmLabel="确定还原?"
                        disabled={restoringSnapshotId === snap.id}
                        className="ashan-btn ashan-btn-secondary h-7 px-2.5 text-[11px]"
                      >
                        <Undo2 className="w-3 h-3" />
                        <span>{restoringSnapshotId === snap.id ? '还原中...' : '还原'}</span>
                      </ConfirmActionButton>
                    </div>
                  ))}
                </div>
              ) : (
                <div className="py-8 text-center text-xs text-slate-500 border border-dashed border-slate-200 rounded-md">
                  暂无历史快照
                </div>
              )}
            </div>

            <div className="px-4 py-2.5 border-t border-slate-200 bg-slate-50 flex justify-end">
              <button type="button" onClick={() => setActiveBackupVPS(null)} className="ashan-btn ashan-btn-secondary">
                关闭
              </button>
            </div>
          </div>
        </div>
      )}

      {/* 5. Deploy VLESS Modal */}
      {deployTarget && (
        <div className="fixed inset-0 z-50 flex items-center justify-center bg-[#0f172a]/25 p-4">
          <div className="ashan-card max-w-lg w-full overflow-hidden shadow-xl">
            <div className="px-4 py-3 border-b border-slate-200 bg-slate-50 flex items-center justify-between">
              <div className="flex items-center space-x-2">
                <Download className="w-4 h-4 text-[#0f172a]" />
                <h3 className="text-sm font-bold text-[#0f172a]">
                  部署 VLESS+Reality · {deployTarget.instance_name || deployTarget.ip}
                </h3>
              </div>
              <button
                type="button"
                onClick={() => setDeployTarget(null)}
                disabled={deploying}
                className="text-slate-500 hover:text-slate-700 p-1"
              >
                <X className="w-4 h-4" />
              </button>
            </div>

            <form onSubmit={handleConfirmDeploy} className="p-4 space-y-3 text-xs">
              <div className="bg-slate-50 border border-slate-200 rounded-md p-2.5 text-slate-600 space-y-1 font-mono tabular-nums">
                <div>
                  目标主机：<strong className="text-[#0f172a]">{deployTarget.ip}</strong>
                  {deployTarget.is_nat ? ' (NAT 端口映射)' : ' (直连 VPS)'}
                </div>
                {deployTarget.port_limit ? (
                  <div>
                    NAT 配额：{deployTarget.port_count || 0} / {deployTarget.port_limit}
                  </div>
                ) : null}
              </div>

              <div>
                <label className="block font-semibold text-slate-700 mb-1">线路机节点名称</label>
                <input
                  type="text"
                  value={deployNodeName}
                  onChange={(e) => setDeployNodeName(e.target.value)}
                  placeholder="例如 HK-Node-01"
                  className="ashan-input font-mono"
                  required
                />
              </div>

              <div className="grid grid-cols-2 gap-3">
                <div>
                  <label className="block font-semibold text-slate-700 mb-1">私网端口（留空自动分配）</label>
                  <input
                    type="number"
                    min={1}
                    max={65535}
                    value={deployPort}
                    onChange={(e) => setDeployPort(e.target.value)}
                    placeholder="自动分配"
                    className="ashan-input font-mono tabular-nums"
                  />
                </div>
                <div>
                  <label className="block font-semibold text-slate-700 mb-1">Reality SNI（留空使用服务端默认）</label>
                  <input
                    type="text"
                    value={deploySNI}
                    onChange={(e) => setDeploySNI(e.target.value)}
                    placeholder="服务端默认 SNI"
                    className="ashan-input font-mono"
                  />
                </div>
              </div>

              <div className="pt-2 flex justify-end space-x-2">
                <button
                  type="button"
                  onClick={() => setDeployTarget(null)}
                  disabled={deploying}
                  className="ashan-btn ashan-btn-secondary"
                >
                  取消
                </button>
                <button type="submit" disabled={deploying} className="ashan-btn ashan-btn-primary">
                  {deploying ? (
                    <>
                      <Loader2 className="w-3.5 h-3.5 animate-spin" />
                      <span>部署中...</span>
                    </>
                  ) : (
                    <>
                      <Play className="w-3.5 h-3.5" />
                      <span>部署并接入</span>
                    </>
                  )}
                </button>
              </div>
            </form>
          </div>
        </div>
      )}

      {/* 6. Install Proxy Software Modal */}
      {installTarget && (
        <div className="fixed inset-0 z-50 flex items-center justify-center bg-[#0f172a]/25 p-4">
          <div className="ashan-card max-w-sm w-full overflow-hidden shadow-xl">
            <div className="px-4 py-3 border-b border-slate-200 bg-slate-50 flex items-center justify-between">
              <div className="flex items-center space-x-2">
                <Download className="w-4 h-4 text-[#0f172a]" />
                <h3 className="text-sm font-bold text-[#0f172a]">
                  安装代理软件 · {installTarget.instance_name || installTarget.ip}
                </h3>
              </div>
              <button
                type="button"
                onClick={() => setInstallTarget(null)}
                disabled={installing}
                className="text-slate-500 hover:text-slate-700 p-1"
              >
                <X className="w-4 h-4" />
              </button>
            </div>
            <div className="p-4 space-y-3 text-xs">
              <div>
                <label className="block font-semibold text-slate-700 mb-2">选择代理软件</label>
                <div className="grid grid-cols-2 gap-2">
                  {(['sing-box', '3x-ui'] as const).map((sw) => (
                    <button
                      key={sw}
                      type="button"
                      onClick={() => setInstallSoftware(sw)}
                      className={`ashan-btn justify-center ${
                        installSoftware === sw ? 'ashan-btn-primary' : 'ashan-btn-secondary'
                      }`}
                    >
                      {sw === 'sing-box' ? 'sing-box' : '3x-ui'}
                    </button>
                  ))}
                </div>
              </div>
              <div className="pt-2 flex justify-end space-x-2">
                <button
                  type="button"
                  onClick={() => setInstallTarget(null)}
                  disabled={installing}
                  className="ashan-btn ashan-btn-secondary"
                >
                  取消
                </button>
                <button
                  type="button"
                  onClick={handleInstall}
                  disabled={installing}
                  className="ashan-btn ashan-btn-primary"
                >
                  {installing ? '安装中...' : '开始安装'}
                </button>
              </div>
            </div>
          </div>
        </div>
      )}

      {/* 7. Create / Edit VPS Modal */}
      {showForm && (
        <div className="fixed inset-0 z-50 bg-[#0f172a]/25 flex items-center justify-center p-4">
          <div className="w-full max-w-md ashan-card shadow-xl overflow-hidden">
            <div className="px-4 py-3 border-b border-slate-200 bg-slate-50 flex items-center justify-between">
              <h3 className="text-sm font-bold text-[#0f172a]">{editingId ? '编辑 VPS' : '添加 VPS'}</h3>
              <button type="button" onClick={() => setShowForm(false)} className="text-slate-500 hover:text-slate-700">
                <X className="w-4 h-4" />
              </button>
            </div>
            <div className="px-4 py-3.5 space-y-3">
              <div>
                <label className="block text-[11px] font-semibold text-slate-600 mb-1">名称</label>
                <input
                  value={form.name}
                  onChange={(e) => setForm({ ...form, name: e.target.value })}
                  placeholder="例如：JP-Node-01"
                  className="ashan-input"
                />
              </div>
              <div className="grid grid-cols-3 gap-2">
                <div className="col-span-2">
                  <label className="block text-[11px] font-semibold text-slate-600 mb-1">IP / 主机名</label>
                  <input
                    value={form.ip}
                    onChange={(e) => setForm({ ...form, ip: e.target.value })}
                    placeholder="192.0.2.1"
                    className="ashan-input font-mono"
                  />
                </div>
                <div>
                  <label className="block text-[11px] font-semibold text-slate-600 mb-1">SSH 端口</label>
                  <input
                    type="number"
                    value={form.ssh_port}
                    onChange={(e) => setForm({ ...form, ssh_port: Number(e.target.value) })}
                    className="ashan-input font-mono tabular-nums"
                  />
                </div>
              </div>
              <div className="grid grid-cols-2 gap-2">
                <div>
                  <label className="block text-[11px] font-semibold text-slate-600 mb-1">用户名</label>
                  <input
                    value={form.ssh_user}
                    onChange={(e) => setForm({ ...form, ssh_user: e.target.value })}
                    className="ashan-input font-mono"
                  />
                </div>
                <div>
                  <label className="block text-[11px] font-semibold text-slate-600 mb-1">
                    密码 {editingId && <span className="text-slate-400 font-normal">(留空不修改)</span>}
                  </label>
                  <input
                    type="password"
                    value={form.ssh_password}
                    onChange={(e) => setForm({ ...form, ssh_password: e.target.value })}
                    className="ashan-input font-mono"
                  />
                </div>
              </div>
            </div>
            <div className="px-4 py-2.5 border-t border-slate-200 bg-slate-50 flex justify-end gap-2">
              <button type="button" onClick={() => setShowForm(false)} className="ashan-btn ashan-btn-secondary">
                取消
              </button>
              <button
                type="button"
                onClick={submitForm}
                disabled={savingInstance || !form.name || !form.ip}
                className="ashan-btn ashan-btn-primary"
              >
                {savingInstance ? '保存中...' : '保存'}
              </button>
            </div>
          </div>
        </div>
      )}

      {/* 8. Hub Import Modal */}
      {showImport && (
        <div className="fixed inset-0 z-50 bg-[#0f172a]/25 flex items-center justify-center p-4">
          <div className="w-full max-w-2xl ashan-card shadow-xl overflow-hidden">
            <div className="px-4 py-3 border-b border-slate-200 bg-slate-50 flex items-center justify-between">
              <h3 className="text-sm font-bold text-[#0f172a]">从控制面导入实例</h3>
              <button type="button" onClick={() => setShowImport(false)} className="text-slate-500 hover:text-slate-700">
                <X className="w-4 h-4" />
              </button>
            </div>
            <div className="max-h-96 overflow-y-auto divide-y divide-slate-100">
              {hubCandidates.length === 0 ? (
                <div className="px-4 py-8 text-center text-xs text-slate-500">
                  控制面暂无可导入实例
                </div>
              ) : (
                hubCandidates.map((cand) => {
                  const checked = selectedIds.includes(cand.id);
                  return (
                    <label
                      key={`${cand.provider_id}-${cand.id}`}
                      className={`flex items-center px-4 py-2.5 text-xs ${
                        cand.managed ? 'opacity-55' : 'hover:bg-slate-50 cursor-pointer'
                      }`}
                    >
                      <input
                        type="checkbox"
                        disabled={cand.managed}
                        checked={cand.managed || checked}
                        onChange={(e) =>
                          setSelectedIds((prev) =>
                            e.target.checked ? [...prev, cand.id] : prev.filter((id) => id !== cand.id)
                          )
                        }
                        className="mr-3 rounded border-slate-300 text-[#0f172a]"
                      />
                      <div className="flex-1">
                        <div className="font-semibold text-[#0f172a] flex items-center flex-wrap gap-1.5">
                          <span>{cand.name}</span>
                          <span className="ashan-badge badge-draft font-mono">
                            {cand.provider_id} / {cand.id}
                          </span>
                          {cand.category && <span className="ashan-badge badge-pending">{cand.category}</span>}
                        </div>
                        <div className="text-[11px] text-slate-500 font-mono tabular-nums mt-0.5">
                          {cand.ip}
                          {cand.ssh_port ? `:${cand.ssh_port}` : ''} · {cand.status || 'unknown'}
                        </div>
                      </div>
                      {cand.managed && <span className="ashan-badge badge-official">已托管</span>}
                    </label>
                  );
                })
              )}
            </div>
            <div className="px-4 py-2.5 border-t border-slate-200 bg-slate-50 flex items-center justify-between">
              <span className="text-[11px] font-mono tabular-nums text-slate-600">已选 {selectedIds.length} 台</span>
              <div className="flex gap-2">
                <button type="button" onClick={() => setShowImport(false)} className="ashan-btn ashan-btn-secondary">
                  取消
                </button>
                <button
                  type="button"
                  onClick={submitImport}
                  disabled={savingInstance || selectedIds.length === 0}
                  className="ashan-btn ashan-btn-primary"
                >
                  {savingInstance ? '导入中...' : '导入选中'}
                </button>
              </div>
            </div>
          </div>
        </div>
      )}
    </div>
  );
};
