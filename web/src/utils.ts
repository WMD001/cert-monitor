import type { MonitorStatus, Severity } from './types.js';

/** 格式化 ISO 时间戳为本地可读时间 */
export function formatDateTime(iso: string | null | undefined): string {
  if (!iso) return '—';
  const date = new Date(iso);
  if (Number.isNaN(date.getTime())) return '—';
  return date.toLocaleString('zh-CN', {
    year: 'numeric',
    month: '2-digit',
    day: '2-digit',
    hour: '2-digit',
    minute: '2-digit',
  });
}

export function formatDate(iso: string | null | undefined): string {
  if (!iso) return '—';
  const date = new Date(iso);
  if (Number.isNaN(date.getTime())) return '—';
  return date.toLocaleDateString('zh-CN', { year: 'numeric', month: '2-digit', day: '2-digit' });
}

/**
 * 相对时间描述。
 *
 * 过去的时间用「x 前」，未来的时间用「x 后」——
 * 「下次检测」这类字段天然在未来，早期实现只处理过去的时间，
 * 未来时间一律显示成「刚刚」，而过期时间又会被误标成未来。
 */
export function relativeTime(iso: string | null | undefined): string {
  if (!iso) return '从未';
  const date = new Date(iso);
  if (Number.isNaN(date.getTime())) return '—';

  const diff = Date.now() - date.getTime();
  const isFuture = diff < 0;
  const unit = isFuture ? '后' : '前';
  const seconds = Math.abs(Math.floor(diff / 1000));

  if (seconds < 60) return isFuture ? '即将' : '刚刚';
  const minutes = Math.floor(seconds / 60);
  if (minutes < 60) return `${minutes} 分钟${unit}`;
  const hours = Math.floor(minutes / 60);
  if (hours < 24) return `${hours} 小时${unit}`;
  const days = Math.floor(hours / 24);
  if (days < 30) return `${days} 天${unit}`;
  return formatDate(iso);
}

export function statusColor(status: MonitorStatus | null | undefined): string {
  switch (status) {
    case 'healthy':
      return 'var(--success)';
    case 'expiring_soon':
      return 'var(--warning)';
    case 'expired':
    case 'hostname_mismatch':
    case 'unreachable':
      return 'var(--danger)';
    case 'untrusted_chain':
      return 'var(--info)';
    default:
      return 'var(--muted-2)';
  }
}

export function severityColor(severity: Severity | null | undefined): string {
  switch (severity) {
    case 'critical':
      return 'var(--danger)';
    case 'warning':
      return 'var(--warning)';
    case 'info':
      return 'var(--info)';
    default:
      return 'var(--muted-2)';
  }
}

/** 把检查周期分钟数转成人类可读描述 */
export function formatFrequency(minutes: number): string {
  if (minutes % 1440 === 0) return `${minutes / 1440} 天`;
  if (minutes % 60 === 0) return `${minutes / 60} 小时`;
  return `${minutes} 分钟`;
}
