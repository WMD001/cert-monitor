import { createHmac } from 'node:crypto';
import type { NotificationPayload } from './types.js';

export interface WebhookConfig {
  url: string;
  method?: 'POST' | 'PUT';
  headers?: Record<string, string>;
  /** 启用后请求体会附带 HMAC-SHA256 签名，便于接收方验签 */
  secret?: string;
}

export function parseWebhookConfig(raw: unknown): WebhookConfig {
  const config = (raw ?? {}) as Partial<WebhookConfig>;
  if (!config.url || !/^https?:\/\//i.test(config.url)) {
    throw new Error('Webhook 配置不完整：需要合法的 http/https 地址');
  }
  return {
    url: config.url,
    method: config.method ?? 'POST',
    headers: config.headers ?? {},
    secret: config.secret,
  };
}

export async function sendWebhook(
  config: WebhookConfig,
  payload: NotificationPayload,
): Promise<void> {
  const body = JSON.stringify({
    eventId: payload.eventId,
    monitor: {
      id: payload.monitorId,
      name: payload.monitorName,
      host: payload.host,
      port: payload.port,
    },
    title: payload.title,
    message: payload.message,
    severity: payload.severity,
    status: payload.status,
    expiresAt: payload.expiresAt,
    daysRemaining: payload.daysRemaining,
    fingerprint256: payload.fingerprint256,
    occurredAt: payload.occurredAt,
  });

  const headers: Record<string, string> = {
    'content-type': 'application/json',
    'user-agent': 'cert-monitor/0.1',
    ...config.headers,
  };

  if (config.secret) {
    const signature = createHmac('sha256', config.secret).update(body).digest('hex');
    headers['x-cert-monitor-signature'] = `sha256=${signature}`;
  }

  const response = await fetch(config.url, {
    method: config.method ?? 'POST',
    headers,
    body,
    signal: AbortSignal.timeout(15_000),
  });

  if (!response.ok) {
    const detail = await response.text().catch(() => '');
    throw new Error(`Webhook 返回 ${response.status}${detail ? `: ${detail.slice(0, 200)}` : ''}`);
  }
}
