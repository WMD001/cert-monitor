import type {
  CertificateRecord,
  Channel,
  CheckJob,
  CheckOutcome,
  CheckType,
  DashboardSummary,
  EventRecord,
  Monitor,
} from './types.js';
import type { ChannelsExport, ChannelImportItem, ChannelImportMode } from './exporters.js';

/**
 * 接口根路径。
 *
 * 默认与前端同源；挂在子路径下时用 VITE_API_BASE 指定，
 * 例如 VITE_API_BASE=/cert-monitor/api。
 */
const BASE = import.meta.env.VITE_API_BASE ?? '/api';

async function request<T>(path: string, options: RequestInit = {}): Promise<T> {
  const headers: Record<string, string> = {
    ...((options.headers as Record<string, string> | undefined) ?? {}),
  };
  // 只有确实带 body 时才声明 content-type。
  // 否则后端按 JSON 解析空 body 时会直接拒绝（400）。
  if (options.body !== undefined && typeof options.body === 'string' && !headers['content-type']) {
    headers['content-type'] = 'application/json';
  }

  const response = await fetch(`${BASE}${path}`, {
    ...options,
    headers,
  });

  const text = await response.text();
  let data: unknown = null;
  if (text) {
    try {
      data = JSON.parse(text);
    } catch {
      data = null;
    }
  }

  if (!response.ok) {
    const message =
      data && typeof data === 'object' && 'error' in data
        ? String((data as { error: unknown }).error)
        : `请求失败（HTTP ${response.status}）`;
    throw new Error(message);
  }
  return data as T;
}

export interface MonitorPayload {
  name: string;
  host: string;
  port: number;
  sni?: string | null;
  resolve_ip?: string | null;
  check_type?: CheckType;
  manual_expires_at?: string | null;
  frequency_minutes: number;
  threshold_days?: number | null;
  enabled: boolean;
}

export interface BulkTarget {
  host: string;
  port: number;
  name: string;
}

export interface BulkInvalid {
  input: string;
  reason: string;
}

export interface BulkParseResult {
  total: number;
  targets: BulkTarget[];
  duplicates: string[];
  invalid: BulkInvalid[];
  truncated: boolean;
}

export interface BulkCreateResult {
  created: Array<BulkTarget & { id: number }>;
  skipped: BulkTarget[];
  invalid: BulkInvalid[];
  duplicates: string[];
  truncated: boolean;
  /** 导入后自动触发的后台检测任务 id */
  checkJobId?: string;
}

export const api = {
  dashboard: () => request<DashboardSummary>('/dashboard/summary'),

  listMonitors: () => request<{ items: Monitor[] }>('/monitors'),
  getMonitor: (id: number) =>
    request<{ monitor: Monitor; certificates: CertificateRecord[] }>(`/monitors/${id}`),
  createMonitor: (body: MonitorPayload) =>
    request<{ monitor: Monitor }>('/monitors', {
      method: 'POST',
      body: JSON.stringify(body),
    }),
  updateMonitor: (id: number, body: Partial<MonitorPayload>) =>
    request<{ monitor: Monitor }>(`/monitors/${id}`, {
      method: 'PATCH',
      body: JSON.stringify(body),
    }),
  deleteMonitor: (id: number) =>
    request<{ ok: boolean }>(`/monitors/${id}`, { method: 'DELETE' }),
  checkMonitor: (id: number) =>
    request<{ outcome: CheckOutcome }>(`/monitors/${id}/check`, { method: 'POST' }),

  listEvents: (params: { monitorId?: number; acknowledged?: boolean; limit?: number } = {}) => {
    const query = new URLSearchParams();
    if (params.monitorId !== undefined) query.set('monitorId', String(params.monitorId));
    if (params.acknowledged !== undefined) {
      query.set('acknowledged', params.acknowledged ? 'true' : 'false');
    }
    if (params.limit !== undefined) query.set('limit', String(params.limit));
    const suffix = query.toString();
    return request<{ items: EventRecord[] }>(`/events${suffix ? `?${suffix}` : ''}`);
  },
  ackEvent: (id: number) => request<{ ok: boolean }>(`/events/${id}/ack`, { method: 'POST' }),

  listChannels: () => request<{ items: Channel[] }>('/channels'),
  /**
   * 导出渠道配置。
   *
   * includeSecrets=true 时带上真实密钥（换机迁移用），
   * 默认剔除密码 / 签名密钥 / 机器人 key。
   */
  exportChannels: (includeSecrets = false) =>
    request<ChannelsExport>(
      includeSecrets ? '/channels/export?includeSecrets=true' : '/channels/export',
    ),
  /** 导入渠道配置：mode=merge 同名覆盖，mode=replace 先清空再写入 */
  importChannels: (payload: { channels: ChannelImportItem[]; mode: ChannelImportMode }) =>
    request<{
      ok: boolean;
      created: number;
      updated: number;
      removed: number;
      total: number;
    }>('/channels/import', {
      method: 'POST',
      body: JSON.stringify(payload),
    }),
  createChannel: (body: {
    name: string;
    type: 'email' | 'webhook' | 'wecom';
    config: Record<string, unknown>;
    enabled: boolean;
    min_severity: 'info' | 'warning' | 'critical';
  }) =>
    request<{ channel: Channel }>('/channels', {
      method: 'POST',
      body: JSON.stringify(body),
    }),
  deleteChannel: (id: number) =>
    request<{ ok: boolean }>(`/channels/${id}`, { method: 'DELETE' }),
  testChannel: (id: number) =>
    request<{ ok: boolean; message: string }>(`/channels/${id}/test`, { method: 'POST' }),
  /** 测试尚未保存的渠道配置：用表单当前填写的内容发一条测试通知 */
  testChannelConfig: (body: {
    type: 'email' | 'webhook' | 'wecom';
    config: Record<string, unknown>;
  }) =>
    request<{ ok: boolean; message: string }>('/channels/test', {
      method: 'POST',
      body: JSON.stringify(body),
    }),

  bulkPreview: (text: string, port?: number) =>
    request<BulkParseResult>('/monitors/bulk/preview', {
      method: 'POST',
      body: JSON.stringify({ text, port }),
    }),
  bulkCreate: (payload: {
    text: string;
    port?: number;
    frequency_minutes?: number;
    threshold_days?: number | null;
    enabled?: boolean;
    skip_existing?: boolean;
  }) =>
    request<BulkCreateResult>('/monitors/bulk', {
      method: 'POST',
      body: JSON.stringify(payload),
    }),
  bulkDeleteMonitors: (ids: number[]) =>
    request<{ ok: boolean; deleted: number }>('/monitors/bulk/delete', {
      method: 'POST',
      body: JSON.stringify({ ids }),
    }),
  bulkSetMonitorsEnabled: (ids: number[], enabled: boolean) =>
    request<{ ok: boolean; updated: number }>('/monitors/bulk/enabled', {
      method: 'POST',
      body: JSON.stringify({ ids, enabled }),
    }),
  /** 发起批量检测任务（异步执行），返回任务快照 */
  bulkCheckMonitors: (ids: number[]) =>
    request<{ job: CheckJob }>('/monitors/bulk/check', {
      method: 'POST',
      body: JSON.stringify({ ids }),
    }),
  /** 轮询批量检测任务进度 */
  getCheckJob: (id: string) =>
    request<{ job: CheckJob }>(`/monitors/bulk/check/${encodeURIComponent(id)}`),
};
