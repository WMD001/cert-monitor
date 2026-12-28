import type { CheckType, Monitor, Severity } from './types.js';

/**
 * 导入 / 导出用的文件格式。
 *
 * 信封长这样：
 * {
 *   "kind": "cert-monitor/monitors",
 *   "version": 1,
 *   "exportedAt": "2026-12-28T09:30:00.000Z",
 *   "monitors": [ ... ]      // 或 "channels": [ ... ]
 * }
 *
 * 只导出**配置项**，不导出运行期状态（当前状态、剩余天数、指纹等）：
 * 那些是检测出来的结果，不是配置，导出去既没法回灌也没法备份。
 */

export const EXPORT_VERSION = 1;
export const MONITOR_EXPORT_KIND = 'cert-monitor/monitors';
export const CHANNEL_EXPORT_KIND = 'cert-monitor/channels';

/** 监控目标导出条目：与新建监控时的入参一一对应 */
export interface MonitorExportItem {
  name: string;
  host: string;
  port: number;
  sni: string | null;
  resolve_ip: string | null;
  check_type: CheckType;
  manual_expires_at: string | null;
  frequency_minutes: number;
  threshold_days: number | null;
  enabled: boolean;
}

export interface MonitorsExport {
  kind: typeof MONITOR_EXPORT_KIND;
  version: number;
  exportedAt: string;
  monitors: MonitorExportItem[];
}

export interface ChannelsExportItem {
  name: string;
  type: 'email' | 'webhook' | 'wecom';
  config: Record<string, unknown>;
  enabled: boolean;
  min_severity: Severity;
}

export interface ChannelsExport {
  kind: typeof CHANNEL_EXPORT_KIND;
  version: number;
  exportedAt: string;
  channels: ChannelsExportItem[];
}

/** 把监控目标列表转成导出条目 */
export function toMonitorExportItems(monitors: Monitor[]): MonitorExportItem[] {
  return monitors.map((monitor) => ({
    name: monitor.name,
    host: monitor.host,
    port: monitor.port,
    sni: monitor.sni ?? null,
    resolve_ip: monitor.resolve_ip ?? null,
    check_type: monitor.check_type,
    manual_expires_at: monitor.manual_expires_at,
    frequency_minutes: monitor.frequency_minutes,
    threshold_days: monitor.threshold_days ?? null,
    enabled: monitor.enabled === 1,
  }));
}

/** 组装监控目标的导出信封 */
export function buildMonitorsExport(monitors: Monitor[], now: Date = new Date()): MonitorsExport {
  return {
    kind: MONITOR_EXPORT_KIND,
    version: EXPORT_VERSION,
    exportedAt: now.toISOString(),
    monitors: toMonitorExportItems(monitors),
  };
}

/** 序列化成给人看的 JSON（两空格缩进） */
export function formatExport(payload: unknown): string {
  return JSON.stringify(payload, null, 2);
}

/** 生成文件名：cert-monitor-monitors-20261228-093000.json */
export function exportFileName(prefix: string, now: Date = new Date()): string {
  const pad = (value: number): string => String(value).padStart(2, '0');
  const stamp =
    `${now.getFullYear()}${pad(now.getMonth() + 1)}${pad(now.getDate())}` +
    `-${pad(now.getHours())}${pad(now.getMinutes())}${pad(now.getSeconds())}`;
  return `cert-monitor-${prefix}-${stamp}.json`;
}

/* ------------------------------- 渠道导入解析 ------------------------------- */

export type ChannelImportMode = 'merge' | 'replace';

export interface ChannelImportItem {
  name: string;
  type: 'email' | 'webhook' | 'wecom';
  config: Record<string, unknown>;
  enabled: boolean;
  min_severity: Severity;
}

export interface ImportIssue {
  /** 从 0 开始的序号，与提示里「第 N 条」对应 */
  index: number;
  name: string;
  reason: string;
}

export interface ImportPreview {
  /** 是否可以提交导入 */
  ok: boolean;
  /** 整体性错误（文件不是合法 JSON、格式不认识等） */
  error: string | null;
  /** 结构合法的条目 */
  channels: ChannelImportItem[];
  /** 有问题的条目 */
  issues: ImportIssue[];
}

const CHANNEL_TYPES = ['email', 'webhook', 'wecom'] as const;
const SEVERITIES = ['info', 'warning', 'critical'] as const;
/** 导出时脱敏掉的敏感字段 */
const SECRET_FIELDS = ['pass', 'secret', 'key'];

function isPlainObject(value: unknown): value is Record<string, unknown> {
  return typeof value === 'object' && value !== null && !Array.isArray(value);
}

/** 宽松地把 enabled 解析成布尔：true/1/"true" 都算开 */
function toBoolean(value: unknown, fallback: boolean): boolean {
  if (typeof value === 'boolean') return value;
  if (typeof value === 'number') return value !== 0;
  if (typeof value === 'string') {
    if (value.toLowerCase() === 'true') return true;
    if (value.toLowerCase() === 'false') return false;
  }
  return fallback;
}

/**
 * 解析待导入的渠道 JSON。
 *
 * 这里只做**文件格式**层面的校验：JSON 能不能解析、信封结构对不对、
 * 每条有没有 name/type/config、type 是不是认识的类型。
 *
 * 渠道各自的业务字段（邮件的 SMTP 主机、企业微信的 key……）由后端校验，
 * 避免前后端两套规则各说各话——后端拒绝时会把「第 N 条」指出来。
 */
export function parseChannelsImport(text: string): ImportPreview {
  const trimmed = text.trim();
  if (!trimmed) {
    return { ok: false, error: '请粘贴 JSON 内容，或选择一个导出的 JSON 文件', channels: [], issues: [] };
  }

  let parsed: unknown;
  try {
    parsed = JSON.parse(trimmed);
  } catch (error) {
    const detail = error instanceof Error ? error.message : String(error);
    return { ok: false, error: `不是合法的 JSON：${detail}`, channels: [], issues: [] };
  }

  let rawItems: unknown[];
  if (Array.isArray(parsed)) {
    rawItems = parsed;
  } else if (isPlainObject(parsed) && Array.isArray(parsed.channels)) {
    rawItems = parsed.channels;
  } else if (isPlainObject(parsed) && typeof parsed.type === 'string') {
    rawItems = [parsed];
  } else {
    return {
      ok: false,
      error: '文件格式不认识：应当是导出的 JSON（含 channels 数组），或直接是一个渠道数组',
      channels: [],
      issues: [],
    };
  }

  if (rawItems.length === 0) {
    return { ok: false, error: '文件里没有任何渠道', channels: [], issues: [] };
  }

  const channels: ChannelImportItem[] = [];
  const issues: ImportIssue[] = [];

  rawItems.forEach((raw, index) => {
    const position = index + 1;
    if (!isPlainObject(raw)) {
      issues.push({ index, name: `第 ${position} 条`, reason: '不是对象' });
      return;
    }

    const name = typeof raw.name === 'string' ? raw.name.trim() : '';
    if (!name) {
      issues.push({ index, name: `第 ${position} 条`, reason: '缺少渠道名称' });
      return;
    }

    const type = raw.type;
    if (typeof type !== 'string' || !CHANNEL_TYPES.includes(type as ChannelImportItem['type'])) {
      issues.push({ index, name, reason: `渠道类型不认识：${String(type)}` });
      return;
    }

    if (!isPlainObject(raw.config)) {
      issues.push({ index, name, reason: '缺少 config 配置对象' });
      return;
    }
    const config = raw.config;

    // 脱敏导出的文件带不出真密钥，原样导回去只会得到一个不能用的渠道
    const placeholder = SECRET_FIELDS.find((field) => config[field] === '***');
    if (placeholder) {
      issues.push({
        index,
        name,
        reason: `${placeholder} 是脱敏占位符 ***，请用「包含敏感字段」重新导出`,
      });
      return;
    }

    const severity = raw.min_severity;
    channels.push({
      name,
      type: type as ChannelImportItem['type'],
      config,
      enabled: toBoolean(raw.enabled, true),
      min_severity:
        typeof severity === 'string' && SEVERITIES.includes(severity as Severity)
          ? (severity as Severity)
          : 'info',
    });
  });

  return {
    ok: issues.length === 0 && channels.length > 0,
    error: null,
    channels,
    issues,
  };
}
