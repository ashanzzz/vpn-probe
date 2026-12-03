import type { GroupRuleState, OfflineRateRule } from '../../types';

export const DASH = '—';

function pad2(n: number): string {
  return n < 10 ? `0${n}` : String(n);
}

export function fmtNum(v: unknown): string {
  if (typeof v !== 'number' || !Number.isFinite(v)) return DASH;
  return String(v);
}

export function fmtMs(v: unknown): string {
  if (typeof v !== 'number' || !Number.isFinite(v)) return DASH;
  return `${Math.round(v)} ms`;
}

export function fmtMsPlain(v: unknown): string {
  if (typeof v !== 'number' || !Number.isFinite(v)) return DASH;
  return String(Math.round(v));
}

export function fmtPct(v: unknown): string {
  if (typeof v !== 'number' || !Number.isFinite(v)) return DASH;
  return `${(v * 100).toFixed(1)}%`;
}

export function fmtRate(v: unknown): string {
  if (typeof v !== 'number' || !Number.isFinite(v)) return DASH;
  return `${(v * 100).toFixed(1)}%`;
}

export function fmtTime(v: unknown): string {
  if (typeof v !== 'string' || !v) return DASH;
  if (v.startsWith('0001-')) return DASH;
  const d = new Date(v);
  if (Number.isNaN(d.getTime()) || d.getFullYear() < 1970) return DASH;
  return `${d.getFullYear()}-${pad2(d.getMonth() + 1)}-${pad2(d.getDate())} ${pad2(d.getHours())}:${pad2(d.getMinutes())}:${pad2(d.getSeconds())}`;
}

export function fmtTimeFull(v: unknown): string {
  return fmtTime(v);
}

export function fmtDuration(sec: unknown): string {
  if (typeof sec !== 'number' || !Number.isFinite(sec) || sec < 0) return DASH;
  const s = Math.floor(sec);
  if (s < 60) return `${s} 秒`;
  const m = Math.floor(s / 60);
  if (m < 60) return `${m} 分 ${s % 60} 秒`;
  const h = Math.floor(m / 60);
  if (h < 24) return `${h} 小时 ${m % 60} 分`;
  const d = Math.floor(h / 24);
  return `${d} 天 ${h % 24} 小时`;
}

export const GROUP_RULE_LABELS: Record<GroupRuleState, string> = {
  normal: '正常',
  watch: '观察中',
  removed: '已剔除',
  recovering: '恢复观察中',
  insufficient_data: '样本不足',
  not_applicable: '不适用',
};

export function groupRuleLabel(state: unknown): string {
  if (typeof state !== 'string') return DASH;
  return (GROUP_RULE_LABELS as Record<string, string>)[state] || state;
}

export const GROUP_CHANGE_REASON_LABELS: Record<string, string> = {
  rate_remove: '离线率超阈剔除',
  rate_restore: '离线率恢复',
  rate_watch: '进入观察',
  insufficient_data: '样本不足',
  china_change: '送中判定变化',
  online_state: '在线状态变化',
  manual: '手动',
  chain_rebuild: '链重建',
  heal: '自愈',
};

export function reasonLabel(reason: unknown): string {
  if (typeof reason !== 'string' || !reason) return DASH;
  return GROUP_CHANGE_REASON_LABELS[reason] || reason;
}

export function ruleSummaryText(rule: OfflineRateRule | undefined): string {
  if (!rule) return '';
  const parts: string[] = [];
  if (typeof rule.window_min === 'number') parts.push(`窗口 ${rule.window_min} 分钟`);
  if (typeof rule.remove_threshold === 'number') parts.push(`剔除阈值 ${fmtRate(rule.remove_threshold)}`);
  if (typeof rule.restore_threshold === 'number') parts.push(`恢复阈值 ${fmtRate(rule.restore_threshold)}`);
  if (typeof rule.watch_threshold === 'number') parts.push(`观察阈值 ${fmtRate(rule.watch_threshold)}`);
  if (typeof rule.min_slots === 'number') parts.push(`最少样本 ${rule.min_slots}`);
  if (typeof rule.restore_consecutive_online === 'number') parts.push(`恢复需连续在线 ${rule.restore_consecutive_online} 次`);
  return parts.join(' · ');
}

export function evidenceSummary(evidence: unknown): string {
  if (!evidence || typeof evidence !== 'object') return DASH;
  const e = evidence as Record<string, unknown>;
  const parts: string[] = [];
  if (typeof e.offline_rate === 'number') parts.push(`离线率 ${fmtRate(e.offline_rate)}`);
  else if (typeof e.offline_rate_30m === 'number') parts.push(`离线率 ${fmtRate(e.offline_rate_30m)}`);
  if (typeof e.slots_valid === 'number') parts.push(`样本 ${e.slots_valid}`);
  else if (typeof e.sample_count === 'number') parts.push(`样本 ${e.sample_count}`);
  else if (typeof e.sample_count_30m === 'number') parts.push(`样本 ${e.sample_count_30m}`);
  if (typeof e.slots_offline === 'number') parts.push(`离线槽 ${e.slots_offline}`);
  if (typeof e.slots_engine_err === 'number' && e.slots_engine_err > 0) parts.push(`引擎错误槽 ${e.slots_engine_err}`);
  if (typeof e.exit_ip === 'string' && e.exit_ip) parts.push(`出口 ${e.exit_ip}`);
  if (typeof e.china_exit === 'boolean') parts.push(e.china_exit ? '送中' : '不送中');
  if (typeof e.last_online === 'boolean') parts.push(e.last_online ? '最近在线' : '最近离线');
  else if (typeof e.online === 'boolean') parts.push(e.online ? '在线' : '离线');
  if (typeof e.latency_ms === 'number') parts.push(`${e.latency_ms}ms`);
  if (parts.length === 0) {
    const keys = Object.keys(e).slice(0, 3);
    return keys.length ? keys.map((k) => `${k}: ${String(e[k])}`).join(' · ') : DASH;
  }
  return parts.join(' · ');
}

const REGION_ALIAS_TO_ISO: Record<string, string> = {
  GLOBAL: 'GL',
  UNKNOWN: 'GL',
  US: 'US',
  USA: 'US',
  AMERICA: 'US',
  '美国': 'US',
  JP: 'JP',
  JPN: 'JP',
  JAPAN: 'JP',
  '日本': 'JP',
  HK: 'HK',
  HKG: 'HK',
  HONGKONG: 'HK',
  '香港': 'HK',
  '中国香港': 'HK',
  SG: 'SG',
  SGP: 'SG',
  SINGAPORE: 'SG',
  '新加坡': 'SG',
  TW: 'TW',
  TWN: 'TW',
  TAIWAN: 'TW',
  '台湾': 'TW',
  '中国台湾': 'TW',
  GB: 'GB',
  GBR: 'GB',
  UK: 'GB',
  '英国': 'GB',
  DE: 'DE',
  DEU: 'DE',
  GERMANY: 'DE',
  '德国': 'DE',
  KR: 'KR',
  KOR: 'KR',
  KOREA: 'KR',
  '韩国': 'KR',
  CA: 'CA',
  CAN: 'CA',
  CANADA: 'CA',
  '加拿大': 'CA',
  FR: 'FR',
  FRA: 'FR',
  NL: 'NL',
  NLD: 'NL',
  AU: 'AU',
  AUS: 'AU',
};

export function flagOf(country?: string): string {
  const raw = (country || '').trim().toUpperCase();
  if (!raw) return 'GL';
  const compact = raw.replace(/[\s_-]+/g, '');
  if (REGION_ALIAS_TO_ISO[compact]) return REGION_ALIAS_TO_ISO[compact];
  if (REGION_ALIAS_TO_ISO[raw]) return REGION_ALIAS_TO_ISO[raw];
  if (/^[A-Z]{2}$/.test(raw)) return raw;
  const isoMatch = raw.match(/\b([A-Z]{2})\b/);
  if (isoMatch) return isoMatch[1];
  const letters = raw.replace(/[^A-Z]/g, '');
  return letters.length >= 2 ? letters.slice(0, 2) : 'GL';
}
