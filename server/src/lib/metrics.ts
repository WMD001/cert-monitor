import type { Db } from '../db/database.js';
import {
  countEventsByType,
  countMonitorsByStatus,
  countNotificationLogsByStatus,
  countUnacknowledgedEvents,
  listMonitors,
} from '../db/repositories.js';
import {
  CHANNEL_TYPES,
  EVENT_TYPES,
  MONITOR_STATUSES,
  SEVERITIES,
  type Monitor,
} from '../domain/types.js';

/**
 * Prometheus 文本曝光格式（version 0.0.4）渲染器。
 *
 * 只暴露「数值 + 低基数标签」：证书链、SAN 列表、事件详情等结构化信息
 * 仍然留在 SQLite 里，这里不做冗余复制。
 */

/** 状态标签取值：六种真实状态 + 从未检测 */
const STATUS_VALUES = [...MONITOR_STATUSES, 'unchecked'] as const;
/** 严重级别标签取值：三种级别 + 从未检测 */
const SEVERITY_VALUES = [...SEVERITIES, 'unchecked'] as const;
/** 事件类型标签取值 */
const EVENT_TYPE_VALUES = [...EVENT_TYPES] as const;
/** 渠道类型标签取值：三种渠道 + 渠道已删除的孤儿记录 */
const CHANNEL_TYPE_VALUES = [...CHANNEL_TYPES, 'unknown'] as const;
/** 推送结果标签取值 */
const NOTIFICATION_STATUS_VALUES = ['sent', 'failed'] as const;

/** 标签值转义：反斜杠、双引号、换行 */
export function escapeLabelValue(value: string): string {
  return value.replace(/\\/g, '\\\\').replace(/\n/g, '\\n').replace(/"/g, '\\"');
}

/** HELP 文本转义：反斜杠与换行（双引号在 HELP 里无需转义） */
export function escapeHelp(value: string): string {
  return value.replace(/\\/g, '\\\\').replace(/\n/g, '\\n');
}

/** 数值格式化：Prometheus 认 +Inf / -Inf / NaN，其余保留有限精度 */
export function formatNumber(value: number): string {
  if (Number.isNaN(value)) return 'NaN';
  if (value === Number.POSITIVE_INFINITY) return '+Inf';
  if (value === Number.NEGATIVE_INFINITY) return '-Inf';
  if (Number.isInteger(value)) return String(value);
  return String(Math.round(value * 1000) / 1000);
}

export interface MetricSample {
  labels: Record<string, string>;
  value: number;
}

export interface MetricFamily {
  name: string;
  help: string;
  type: 'gauge' | 'counter';
  samples: MetricSample[];
}

/** 标签序列化；空值标签直接省略（Prometheus 中等价于不存在） */
export function formatLabels(labels: Record<string, string>): string {
  const entries = Object.entries(labels).filter(([, value]) => value !== '');
  if (entries.length === 0) return '';
  const body = entries
    .map(([key, value]) => `${key}="${escapeLabelValue(value)}"`)
    .join(',');
  return `{${body}}`;
}

/** 渲染单个指标族：HELP / TYPE / 各样本行 */
export function renderFamily(family: MetricFamily): string {
  const lines: string[] = [
    `# HELP ${family.name} ${escapeHelp(family.help)}`,
    `# TYPE ${family.name} ${family.type}`,
  ];
  for (const sample of family.samples) {
    lines.push(`${family.name}${formatLabels(sample.labels)} ${formatNumber(sample.value)}`);
  }
  return lines.join('\n');
}

/** ISO 时间串转 Unix 秒；无法解析时返回 null */
export function toEpochSeconds(value: string): number | null {
  const parsed = Date.parse(value);
  if (Number.isNaN(parsed)) return null;
  return Math.floor(parsed / 1000);
}

/** 单个监控项的公共标签，作为时间序列的稳定标识 */
export function monitorLabels(monitor: Monitor): Record<string, string> {
  return {
    id: String(monitor.id),
    host: monitor.host,
    port: String(monitor.port),
    name: monitor.name,
    enabled: monitor.enabled === 1 ? 'true' : 'false',
  };
}

/**
 * 上一次检测是否成功。
 * 过期、不受信、域名不匹配都说明握手成功拿到了证书，只有无法连接才算失败；
 * 从未检测过也算不可用（up = 0）。
 */
export function isMonitorUp(monitor: Monitor): boolean {
  if (monitor.current_status === null) return false;
  return monitor.current_status !== 'unreachable';
}

/** 生成完整的 Prometheus 文本曝光内容 */
export function renderMetrics(db: Db): string {
  const monitors = listMonitors(db);
  const statusCounts = countMonitorsByStatus(db);
  const eventCounts = countEventsByType(db);
  const notificationCounts = countNotificationLogsByStatus(db);

  const families: MetricFamily[] = [];

  families.push({
    name: 'cert_monitors',
    help: '监控目标总数',
    type: 'gauge',
    samples: [{ labels: {}, value: monitors.length }],
  });

  families.push({
    name: 'cert_monitors_enabled',
    help: '已启用的监控目标数',
    type: 'gauge',
    samples: [
      { labels: {}, value: monitors.filter((monitor) => monitor.enabled === 1).length },
    ],
  });

  families.push({
    name: 'cert_monitors_by_status',
    help: '按当前状态统计的监控目标数',
    type: 'gauge',
    samples: STATUS_VALUES.map((status) => ({
      labels: { status },
      value: statusCounts[status] ?? 0,
    })),
  });

  families.push({
    name: 'cert_events',
    help: '按事件类型统计的事件数',
    type: 'gauge',
    samples: EVENT_TYPE_VALUES.map((type) => ({
      labels: { type },
      value: eventCounts[type] ?? 0,
    })),
  });

  families.push({
    name: 'cert_events_unacknowledged',
    help: '尚未确认的事件数',
    type: 'gauge',
    samples: [{ labels: {}, value: countUnacknowledgedEvents(db) }],
  });

  const notificationMap = new Map<string, number>();
  for (const row of notificationCounts) {
    notificationMap.set(`${row.status}|${row.channel_type}`, Number(row.count));
  }

  families.push({
    name: 'cert_notification_logs',
    help: '按推送结果统计的通知记录数',
    type: 'gauge',
    samples: NOTIFICATION_STATUS_VALUES.flatMap((status) =>
      CHANNEL_TYPE_VALUES.map((channelType) => ({
        labels: { status, channel_type: channelType },
        value: notificationMap.get(`${status}|${channelType}`) ?? 0,
      })),
    ),
  });

  const upSamples: MetricSample[] = [];
  const daysSamples: MetricSample[] = [];
  const expiresSamples: MetricSample[] = [];
  const checkedSamples: MetricSample[] = [];
  const statusSamples: MetricSample[] = [];
  const severitySamples: MetricSample[] = [];

  for (const monitor of monitors) {
    const labels = monitorLabels(monitor);

    upSamples.push({ labels, value: isMonitorUp(monitor) ? 1 : 0 });

    // 天数缺失（从未检测 / 无法连接）时不产出样本，
    // 让这条时间序列在 Prometheus 里自然过期，而不是写一个假的 0。
    if (monitor.days_remaining !== null) {
      daysSamples.push({ labels, value: monitor.days_remaining });
    }

    if (monitor.current_expires_at) {
      const timestamp = toEpochSeconds(monitor.current_expires_at);
      if (timestamp !== null) expiresSamples.push({ labels, value: timestamp });
    }

    if (monitor.last_checked_at) {
      const timestamp = toEpochSeconds(monitor.last_checked_at);
      if (timestamp !== null) checkedSamples.push({ labels, value: timestamp });
    }

    // 状态与级别用 one-hot 表达：当前取值记 1，其余记 0。
    // 这样 count(cert_status) by (status) 与按状态告警都能直接写。
    const currentStatus = monitor.current_status ?? 'unchecked';
    for (const candidate of STATUS_VALUES) {
      statusSamples.push({
        labels: { ...labels, status: candidate },
        value: candidate === currentStatus ? 1 : 0,
      });
    }

    const currentSeverity = monitor.current_severity ?? 'unchecked';
    for (const candidate of SEVERITY_VALUES) {
      severitySamples.push({
        labels: { ...labels, severity: candidate },
        value: candidate === currentSeverity ? 1 : 0,
      });
    }
  }

  families.push({
    name: 'cert_monitor_up',
    help: '上次检测是否成功（1 成功，0 失败或从未检测）',
    type: 'gauge',
    samples: upSamples,
  });

  families.push({
    name: 'cert_days_remaining',
    help: '证书剩余天数，负数表示已经过期',
    type: 'gauge',
    samples: daysSamples,
  });

  families.push({
    name: 'cert_expires_at_timestamp_seconds',
    help: '证书到期时间的 Unix 时间戳（秒）',
    type: 'gauge',
    samples: expiresSamples,
  });

  families.push({
    name: 'cert_last_check_timestamp_seconds',
    help: '上次检测时间的 Unix 时间戳（秒）',
    type: 'gauge',
    samples: checkedSamples,
  });

  families.push({
    name: 'cert_status',
    help: '当前证书状态，one-hot：当前状态为 1，其余为 0',
    type: 'gauge',
    samples: statusSamples,
  });

  families.push({
    name: 'cert_severity',
    help: '当前严重级别，one-hot：当前级别为 1，其余为 0',
    type: 'gauge',
    samples: severitySamples,
  });

  return `${families.map((family) => renderFamily(family)).join('\n\n')}\n`;
}
