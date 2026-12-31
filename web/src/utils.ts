import type { CheckJob, MonitorStatus, Severity } from './types.js';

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

/**
 * 复制文本到剪贴板，返回是否成功。
 *
 * navigator.clipboard 只在安全上下文（https 或 localhost）里可用。
 * 用内网 IP 以 http 访问面板时拿不到这个 API，必须留一条退路，
 * 否则「复制」按钮会在用户最需要它的时候毫无反应。
 */
export async function copyText(text: string): Promise<boolean> {
  try {
    if (typeof navigator !== 'undefined' && navigator.clipboard?.writeText) {
      await navigator.clipboard.writeText(text);
      return true;
    }
  } catch {
    // 权限被拒或不在安全上下文，继续走兜底方案
  }

  try {
    const area = document.createElement('textarea');
    area.value = text;
    area.setAttribute('readonly', '');
    area.style.position = 'fixed';
    area.style.top = '-1000px';
    area.style.opacity = '0';
    document.body.appendChild(area);
    area.select();
    const ok = document.execCommand('copy');
    document.body.removeChild(area);
    return ok;
  } catch {
    return false;
  }
}

/**
 * 触发浏览器下载一段文本内容。
 *
 * 用 Blob + objectURL，避免把内容拼到 a[href] 上——那会让超长 JSON
 * 撑爆地址栏长度限制，而且内容会出现在浏览器历史里。
 */
export function downloadTextFile(
  fileName: string,
  content: string,
  mimeType = 'application/json',
): void {
  const blob = new Blob([content], { type: `${mimeType};charset=utf-8` });
  const url = URL.createObjectURL(blob);
  const link = document.createElement('a');
  link.href = url;
  link.download = fileName;
  link.style.display = 'none';
  document.body.appendChild(link);
  link.click();
  document.body.removeChild(link);
  // 立刻 revoke 有些浏览器会来不及取数据，延后释放
  setTimeout(() => URL.revokeObjectURL(url), 1000);
}

/** 批量检测任务的结论汇总 */
export interface CheckJobSummary {
  total: number;
  done: number;
  pending: number;
  healthy: number;
  unhealthy: number;
  failed: number;
  percent: number;
  running: boolean;
}

export function summarizeCheckJob(job: CheckJob): CheckJobSummary {
  let healthy = 0;
  let unhealthy = 0;
  let failed = 0;
  for (const item of job.items) {
    if (item.error) {
      failed += 1;
    } else if (item.status === 'healthy') {
      healthy += 1;
    } else if (item.status) {
      unhealthy += 1;
    }
  }
  const percent = job.total > 0 ? Math.min(100, Math.round((job.done / job.total) * 100)) : 100;
  return {
    total: job.total,
    done: job.done,
    pending: Math.max(0, job.total - job.done),
    healthy,
    unhealthy,
    failed,
    percent,
    running: job.running,
  };
}

/** 生成「检测完成：x 个正常，y 个需关注」这样的中文摘要 */
export function describeCheckJob(job: CheckJob): string {
  const summary = summarizeCheckJob(job);
  const parts: string[] = [];
  if (summary.healthy > 0) parts.push(`${summary.healthy} 个正常`);
  if (summary.unhealthy > 0) parts.push(`${summary.unhealthy} 个需关注`);
  if (summary.failed > 0) parts.push(`${summary.failed} 个失败`);
  if (parts.length === 0) return `共检测 ${summary.total} 个目标`;
  return parts.join('，');
}
