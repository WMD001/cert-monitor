import type { FastifyInstance } from 'fastify';
import { z } from 'zod';
import { config as appConfig } from '../config.js';
import type { Db } from '../db/database.js';
import {
  deleteChannel,
  getChannel,
  insertChannel,
  insertNotificationLog,
  listChannels,
  updateChannel,
} from '../db/repositories.js';
import { parseBody } from '../lib/validate.js';
import { parseEmailConfig, sendEmail } from '../notifier/email.js';
import { parseWebhookConfig, sendWebhook } from '../notifier/webhook.js';
import { parseWeComConfig, sendWeCom } from '../notifier/wecom.js';
import type { NotificationPayload } from '../notifier/types.js';

const emailConfigSchema = z.object({
  host: z.string().min(1),
  port: z.number().int().min(1).max(65_535).default(465),
  secure: z.boolean().optional(),
  user: z.string().optional(),
  pass: z.string().optional(),
  from: z.string().min(1),
  to: z.array(z.string().min(3)).min(1),
});

const webhookConfigSchema = z.object({
  url: z.string().min(1),
  method: z.enum(['POST', 'PUT']).optional(),
  headers: z.record(z.string(), z.string()).optional(),
  secret: z.string().optional(),
});

const wecomConfigSchema = z.object({
  key: z.string().min(1),
  url: z.string().min(1).optional(),
  msgtype: z.enum(['text', 'markdown']).optional(),
  template: z.string().max(20_000).optional(),
});

const channelBody = z.object({
  name: z.string().min(1).max(120),
  type: z.enum(['email', 'webhook', 'wecom']),
  config: z.record(z.string(), z.unknown()),
  enabled: z.boolean().default(true),
  min_severity: z.enum(['info', 'warning', 'critical']).default('info'),
});

const channelPatch = channelBody.partial();

/** 测试未保存渠道配置的请求体：只需要类型与配置本身 */
const channelTestBody = z.object({
  type: z.enum(['email', 'webhook', 'wecom']),
  config: z.record(z.string(), z.unknown()),
});

/** 返回给前端时隐藏密码、签名密钥、机器人 key 等敏感字段 */
const SECRET_FIELDS = ['pass', 'secret', 'key'];

function sanitize(config: string): unknown {
  let parsed: unknown;
  try {
    parsed = JSON.parse(config);
  } catch {
    return {};
  }
  if (!parsed || typeof parsed !== 'object') return parsed;

  const masked: Record<string, unknown> = { ...(parsed as Record<string, unknown>) };
  for (const field of SECRET_FIELDS) {
    if (field in masked) {
      masked[field] = masked[field] ? '***' : undefined;
    }
  }
  return masked;
}

/**
 * 合并新配置与库中原有的配置。
 *
 * 前端拿到的配置里 pass/secret/key 是脱敏后的 '***'。
 * 如果直接整体覆盖，用户只是改个渠道名字，真实密钥就会被永久抹成 '***'，
 * 接口照常返回 200，直到真正推送时才失败。
 * 所以这里做合并语义：值为 '***' 的敏感字段沿用库中原值。
 */
export function mergeChannelConfig(
  existingRaw: string,
  incoming: Record<string, unknown>,
): Record<string, unknown> {
  let existing: Record<string, unknown> = {};
  try {
    const parsed: unknown = JSON.parse(existingRaw);
    if (parsed && typeof parsed === 'object') existing = parsed as Record<string, unknown>;
  } catch {
    // 库里存的不是合法 JSON，按空配置处理
  }

  const merged: Record<string, unknown> = { ...existing, ...incoming };
  for (const field of SECRET_FIELDS) {
    if (merged[field] === '***' && field in existing) {
      merged[field] = existing[field];
    }
  }
  return merged;
}

/** 按渠道类型校验各自的配置字段 */
function assertConfigByType(
  type: 'email' | 'webhook' | 'wecom',
  config: unknown,
): void {
  if (type === 'email') {
    parseBody(emailConfigSchema, config);
  } else if (type === 'wecom') {
    parseBody(wecomConfigSchema, config);
  } else {
    parseBody(webhookConfigSchema, config);
  }
}

/** 测试通知的固定内容 */
function buildTestPayload(): NotificationPayload {
  return {
    eventId: 0,
    monitorId: 0,
    monitorName: '测试目标',
    host: 'example.com',
    port: 443,
    title: '通知渠道测试',
    message: '这是一条来自证书监控的测试通知，收到即表示渠道配置正确。',
    severity: 'info',
    status: 'healthy',
    expiresAt: null,
    daysRemaining: null,
    fingerprint256: null,
    occurredAt: new Date().toISOString(),
  };
}

/** 按渠道类型发送一条测试通知 */
async function sendTestNotification(type: string, raw: unknown): Promise<void> {
  const payload = buildTestPayload();
  if (type === 'email') {
    await sendEmail(parseEmailConfig(raw), payload);
  } else if (type === 'webhook') {
    await sendWebhook(parseWebhookConfig(raw), payload);
  } else if (type === 'wecom') {
    await sendWeCom(parseWeComConfig(raw), payload, appConfig.baseUrl);
  } else {
    throw new Error(`未知渠道类型：${type}`);
  }
}

export async function registerChannelRoutes(app: FastifyInstance, db: Db): Promise<void> {
  app.get('/api/channels', async () => {
    const items = listChannels(db).map((channel) => ({
      ...channel,
      config: sanitize(channel.config),
    }));
    return { items };
  });

  app.post('/api/channels', async (request, reply) => {
    const body = parseBody(channelBody, request.body);

    // 按类型校验各自配置
    assertConfigByType(body.type, body.config);

    const channelId = insertChannel(db, {
      name: body.name,
      type: body.type,
      config: JSON.stringify(body.config),
      enabled: body.enabled ? 1 : 0,
      min_severity: body.min_severity,
    });

    reply.status(201);
    const channel = getChannel(db, channelId);
    return { channel: channel && { ...channel, config: sanitize(channel.config) } };
  });

  app.patch('/api/channels/:id', async (request) => {
    const { id } = request.params as { id: string };
    const channelId = Number(id);
    const existing = getChannel(db, channelId);
    if (!existing) {
      const error = new Error('通知渠道不存在');
      (error as Error & { statusCode: number }).statusCode = 404;
      throw error;
    }

    const body = parseBody(channelPatch, request.body);

    // 配置按合并语义处理：脱敏成 *** 的敏感字段沿用库中原值，
    // 避免「只改个名字」就把真实密钥永久抹掉
    const typeChanged = body.type !== undefined && body.type !== existing.type;
    const config =
      body.config === undefined
        ? undefined
        : typeChanged
          ? { ...body.config }
          : mergeChannelConfig(existing.config, body.config);

    // 校验合并后的最终配置，保证存下去的和校验过的是同一份
    const effectiveType = body.type ?? existing.type;
    if (config) {
      assertConfigByType(effectiveType, config);
    }

    updateChannel(db, channelId, {
      ...(body.name !== undefined ? { name: body.name } : {}),
      ...(body.type !== undefined ? { type: body.type } : {}),
      ...(config !== undefined ? { config: JSON.stringify(config) } : {}),
      ...(body.enabled !== undefined ? { enabled: body.enabled ? 1 : 0 } : {}),
      ...(body.min_severity !== undefined ? { min_severity: body.min_severity } : {}),
    });

    const channel = getChannel(db, channelId);
    return { channel: channel && { ...channel, config: sanitize(channel.config) } };
  });

  app.delete('/api/channels/:id', async (request) => {
    const { id } = request.params as { id: string };
    const removed = deleteChannel(db, Number(id));
    if (!removed) {
      const error = new Error('通知渠道不存在');
      (error as Error & { statusCode: number }).statusCode = 404;
      throw error;
    }
    return { ok: true };
  });

  /**
   * 测试尚未保存的渠道配置。
   *
   * 直接使用请求里带来的配置发一条测试通知，不落库、不写通知日志，
   * 便于用户在填写密钥的当下就确认配置是否可用。
   */
  app.post('/api/channels/test', async (request) => {
    const body = parseBody(channelTestBody, request.body);
    assertConfigByType(body.type, body.config);

    try {
      await sendTestNotification(body.type, body.config);
      return { ok: true, message: '测试通知已发送，请检查接收端是否收到' };
    } catch (error) {
      const detail = error instanceof Error ? error.message : String(error);
      const failure = new Error(`测试发送失败：${detail}`);
      (failure as Error & { statusCode: number }).statusCode = 400;
      throw failure;
    }
  });

  /** 发送测试通知（已保存的渠道） */
  app.post('/api/channels/:id/test', async (request) => {
    const { id } = request.params as { id: string };
    const channel = getChannel(db, Number(id));
    if (!channel) {
      const error = new Error('通知渠道不存在');
      (error as Error & { statusCode: number }).statusCode = 404;
      throw error;
    }

    try {
      const raw = JSON.parse(channel.config);
      await sendTestNotification(channel.type, raw);
      insertNotificationLog(db, channel.id, null, 'sent', null);
      return { ok: true, message: '测试通知已发送' };
    } catch (error) {
      const detail = error instanceof Error ? error.message : String(error);
      insertNotificationLog(db, channel.id, null, 'failed', detail);
      const failure = new Error(`测试发送失败：${detail}`);
      (failure as Error & { statusCode: number }).statusCode = 400;
      throw failure;
    }
  });
}
