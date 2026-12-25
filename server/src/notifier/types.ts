import type { MonitorStatus, Severity } from '../domain/types.js';

/** 通知渠道统一负载，各适配器只负责投递格式 */
export interface NotificationPayload {
  eventId: number;
  monitorId: number;
  monitorName: string;
  host: string;
  port: number;
  title: string;
  message: string;
  severity: Severity;
  status: MonitorStatus;
  expiresAt: string | null;
  daysRemaining: number | null;
  fingerprint256: string | null;
  occurredAt: string;
}

export interface NotificationContext {
  eventId: number;
  monitorId: number;
  monitorName: string;
  host: string;
  port: number;
  status: MonitorStatus;
  severity: Severity;
  expiresAt: string | null;
  daysRemaining: number | null;
  fingerprint256: string | null;
}

/** 渠道适配器接口：新增渠道只需实现该接口，核心调度逻辑无需改动 */
export interface ChannelAdapter {
  readonly type: string;
  send(config: unknown, payload: NotificationPayload): Promise<void>;
}
