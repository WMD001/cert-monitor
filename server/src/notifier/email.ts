import nodemailer from 'nodemailer';
import { config as appConfig } from '../config.js';
import type { NotificationPayload } from './types.js';

export interface EmailConfig {
  host: string;
  port: number;
  secure?: boolean;
  user?: string;
  pass?: string;
  from: string;
  to: string[];
}

export function parseEmailConfig(raw: unknown): EmailConfig {
  const config = (raw ?? {}) as Partial<EmailConfig>;
  if (!config.host || !config.from || !Array.isArray(config.to) || config.to.length === 0) {
    throw new Error('邮件渠道配置不完整：需要 host、from、to');
  }
  return {
    host: config.host,
    port: config.port ?? 465,
    secure: config.secure ?? (config.port ?? 465) === 465,
    user: config.user,
    pass: config.pass,
    from: config.from,
    to: config.to,
  };
}

function buildBody(payload: NotificationPayload): string {
  const lines = [
    payload.message,
    '',
    `监控目标：${payload.monitorName} (${payload.host}:${payload.port})`,
    `当前状态：${payload.status}`,
    payload.expiresAt ? `证书到期：${payload.expiresAt}` : '',
    payload.daysRemaining !== null ? `剩余天数：${payload.daysRemaining}` : '',
    payload.fingerprint256 ? `指纹(SHA-256)：${payload.fingerprint256}` : '',
    `事件编号：#${payload.eventId}`,
    `发生时间：${payload.occurredAt}`,
  ];
  return lines.filter((line) => line !== undefined).join('\n');
}

export async function sendEmail(
  config: EmailConfig,
  payload: NotificationPayload,
): Promise<void> {
  const timeout = appConfig.notifier.emailTimeoutMs;
  const transport = nodemailer.createTransport({
    host: config.host,
    port: config.port,
    secure: config.secure,
    // nodemailer 默认 connectionTimeout 是 120 秒，
    // SMTP 服务卡住时会长时间占住派发流程，这里统一收紧
    connectionTimeout: timeout,
    greetingTimeout: timeout,
    socketTimeout: timeout,
    ...(config.user && config.pass ? { auth: { user: config.user, pass: config.pass } } : {}),
  });

  try {
    await transport.sendMail({
      from: config.from,
      to: config.to.join(', '),
      subject: `[证书监控][${payload.severity.toUpperCase()}] ${payload.title}`,
      text: buildBody(payload),
    });
  } finally {
    // 用完即关，避免连接与池子一直挂着
    transport.close();
  }
}
