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

/** 构造带 HTTP 状态码的错误，由 app 的错误处理器转成 JSON 响应 */
function httpError(message: string, statusCode: number): Error {
  const error = new Error(message) as Error & { statusCode: number };
  error.statusCode = statusCode;
  return error;
}

/** 导出文件里的信封格式版本 */
export const EXPORT_VERSION = 1;

/** 渠道导出信封的类型标识 */
export const CHANNEL_EXPORT_KIND = 'cert-monitor/channels';

/** 敏感字段：密码、签名密钥、机器人 key */
const SECRET_FIELDS = ['pass', 'secret', 'key'];

/**
 * 导入请求体。
 *
 * mode=merge：同名覆盖、不同名新增；mode=replace：先清空现有渠道再全部写入。
 */
const channelImportBody = z.object({
  channels: z
    .array(
      z.object({
        name: z.string().min(1).max(120),
        type: z.enum(['email', 'webhook', 'wecom']),
        config: z.record(z.string(), z.unknown()),
        enabled: z.boolean().default(true),
        min_severity: z.enum(['info', 'warning', 'critical']).default('info'),
      }),
    )
    .min(1)
    .max(200),
  mode: z.enum(['merge', 'replace']).default('merge'),
});

/** 解析库里存的配置 JSON，坏了就当空对象 */
function parseConfig(config: string): Record<string, unknown> {
  try {
    const parsed: unknown = JSON.parse(config);
    if (parsed && typeof parsed === 'object' && !Array.isArray(parsed)) {
      return parsed as Record<string, unknown>;
    }
  } catch {
    // 库里存的不是合法 JSON，按空配置处理
  }
  return {};
}

/**
 * 生成导出用的配置。
 *
 * 默认**剔除**敏感字段（而不是替换成 ***）：
 * 脱敏占位符一旦被原样导回去，导入时无法区分它是占位符还是真密钥，
 * 只能整个拒绝。直接不写这个字段，导入时按「缺少密钥」报错，语义更清楚。
 */
export function buildExportConfig(
  raw: string,
  includeSecrets: boolean,
): Record<string, unknown> {
  const config = parseConfig(raw);
  if (includeSecrets) return config;

  const safe: Record<string, unknown> = { ...config };
  for (const field of SECRET_FIELDS) {
    delete safe[field];
  }
  return safe;
}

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

  /**
   * 导出渠道配置。
   *
   * 默认剔除敏感字段（密码 / 签名密钥 / 机器人 key），适合留档与分享；
   * includeSecrets=true 时带上真实密钥，用于换机迁移。
   *
   * 这个端点没有鉴权（项目定位是内网自用），所以默认不吐密钥——
   * 需要密钥时必须显式加参数，且调用方自己负责把导出文件保护好。
   */
  app.get('/api/channels/export', async (request) => {
    const query = request.query as { includeSecrets?: string };
    const includeSecrets = query.includeSecrets === 'true' || query.includeSecrets === '1';

    return {
      kind: CHANNEL_EXPORT_KIND,
      version: EXPORT_VERSION,
      exportedAt: new Date().toISOString(),
      channels: listChannels(db).map((channel) => ({
        name: channel.name,
        type: channel.type,
        config: buildExportConfig(channel.config, includeSecrets),
        enabled: channel.enabled === 1,
        min_severity: channel.min_severity,
      })),
    };
  });

  /**
   * 导入渠道配置。
   *
   * 所有条目先全部校验通过再落库，避免导入一半失败留下半截数据。
   * mode=merge 时同名覆盖、不同名新增；mode=replace 时先清空再全部写入。
   */
  app.post('/api/channels/import', async (request) => {
    const body = parseBody(channelImportBody, request.body);

    body.channels.forEach((item, index) => {
      const position = index + 1;
      for (const field of SECRET_FIELDS) {
        if (item.config[field] === '***') {
          throw httpError(
            `第 ${position} 条「${item.name}」的 ${field} 是脱敏占位符 ***，无法导入；` +
              '请在导出时勾选「包含敏感字段」重新导出',
            400,
          );
        }
      }
      try {
        assertConfigByType(item.type, item.config);
      } catch (error) {
        const detail = error instanceof Error ? error.message : String(error);
        throw httpError(`第 ${position} 条「${item.name}」配置不合法：${detail}`, 400);
      }
    });

    const existing = listChannels(db);
    const byName = new Map(existing.map((channel) => [channel.name, channel]));

    let created = 0;
    let updated = 0;
    let removed = 0;

    if (body.mode === 'replace') {
      for (const channel of existing) {
        if (deleteChannel(db, channel.id)) removed += 1;
      }
    }

    for (const item of body.channels) {
      const target = body.mode === 'replace' ? undefined : byName.get(item.name);
      if (target) {
        updateChannel(db, target.id, {
          name: item.name,
          type: item.type,
          config: JSON.stringify(item.config),
          enabled: item.enabled ? 1 : 0,
          min_severity: item.min_severity,
        });
        updated += 1;
      } else {
        insertChannel(db, {
          name: item.name,
          type: item.type,
          config: JSON.stringify(item.config),
          enabled: item.enabled ? 1 : 0,
          min_severity: item.min_severity,
        });
        created += 1;
      }
    }

    return {
      ok: true,
      created,
      updated,
      removed,
      total: body.channels.length,
    };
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
