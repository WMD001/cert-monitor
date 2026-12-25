import type { FastifyInstance } from 'fastify';
import { z } from 'zod';
import { config } from '../config.js';
import type { Db } from '../db/database.js';
import {
  deleteMonitor,
  getMonitor,
  insertMonitor,
  listCertificates,
  listMonitors,
  updateMonitor,
} from '../db/repositories.js';
import { isPrivateAddress } from '../lib/network.js';
import { parseBulkInput, type BulkTarget } from '../lib/parseHosts.js';
import { clampLimit, parseBody } from '../lib/validate.js';
import { checkMonitor } from '../services/monitorService.js';

const monitorBody = z.object({
  name: z.string().min(1).max(120),
  host: z.string().min(1).max(255),
  port: z.number().int().min(1).max(65_535).default(config.defaults.port),
  sni: z.string().min(1).max(255).nullable().optional(),
  resolve_ip: z.string().min(1).max(255).nullable().optional(),
  frequency_minutes: z.number().int().min(5).max(43_200).default(config.defaults.frequencyMinutes),
  threshold_days: z.number().int().min(1).max(365).nullable().optional(),
  enabled: z.boolean().default(true),
});

const monitorPatch = monitorBody.partial();

const bulkBody = z.object({
  text: z.string().max(500_000),
  port: z.number().int().min(1).max(65_535).optional(),
  frequency_minutes: z.number().int().min(5).max(43_200).optional(),
  threshold_days: z.number().int().min(1).max(365).nullable().optional(),
  enabled: z.boolean().optional(),
  skip_existing: z.boolean().optional(),
});

/**
 * 内网地址拦截。
 *
 * host 字段本身也要检查：只看 resolve_ip 的话，
 * 直接填 host=192.168.1.1 就能绕过，这个开关近乎无效。
 */
function assertTargetAllowed(host: string, resolveIp: string | null): void {
  if (config.security.allowPrivateTargets) return;
  if (isPrivateAddress(host) || (resolveIp !== null && isPrivateAddress(resolveIp))) {
    const error = new Error('当前配置禁止监控内网地址');
    (error as Error & { statusCode: number }).statusCode = 400;
    throw error;
  }
}

export async function registerMonitorRoutes(app: FastifyInstance, db: Db): Promise<void> {
  app.get('/api/monitors', async () => {
    const monitors = listMonitors(db);
    return { items: monitors };
  });

  /** 批量导入：先解析预览，不写入任何数据 */
  app.post('/api/monitors/bulk/preview', async (request) => {
    const body = parseBody(bulkBody, request.body);
    return parseBulkInput(body.text, {
      defaultPort: body.port ?? config.defaults.port,
    });
  });

  /**
   * 批量导入：按行或逗号分隔的域名批量创建监控项，
   * 除端口外其余字段统一使用传入的默认值。
   */
  app.post('/api/monitors/bulk', async (request, reply) => {
    const body = parseBody(bulkBody, request.body);
    const parsed = parseBulkInput(body.text, {
      defaultPort: body.port ?? config.defaults.port,
    });

    // 已有目标集合，用于跳过重复项
    const existingKeys = new Set(
      listMonitors(db).map((monitor) => `${monitor.host.toLowerCase()}:${monitor.port}`),
    );

    const created: Array<BulkTarget & { id: number }> = [];
    const skipped: BulkTarget[] = [];

    for (const target of parsed.targets) {
      const key = `${target.host}:${target.port}`;
      if (body.skip_existing !== false && existingKeys.has(key)) {
        skipped.push(target);
        continue;
      }

      // 批量导入同样要过内网地址这一关
      if (!config.security.allowPrivateTargets && isPrivateAddress(target.host)) {
        parsed.invalid.push({ input: target.host, reason: '当前配置禁止监控内网地址' });
        continue;
      }

      existingKeys.add(key);

      const monitorId = insertMonitor(db, {
        name: target.name,
        host: target.host,
        port: target.port,
        sni: null,
        resolve_ip: null,
        check_type: 'tls',
        frequency_minutes: body.frequency_minutes ?? config.defaults.frequencyMinutes,
        threshold_days: body.threshold_days ?? null,
        enabled: body.enabled === false ? 0 : 1,
        next_check_at: new Date().toISOString(),
      });

      created.push({ ...target, id: monitorId });
    }

    reply.status(201);
    return {
      created,
      skipped,
      invalid: parsed.invalid,
      duplicates: parsed.duplicates,
      truncated: parsed.truncated,
    };
  });

  app.get('/api/monitors/:id', async (request) => {
    const { id } = request.params as { id: string };
    const monitor = getMonitor(db, Number(id));
    if (!monitor) {
      const error = new Error('监控项不存在');
      (error as Error & { statusCode: number }).statusCode = 404;
      throw error;
    }
    const certificates = listCertificates(db, monitor.id, 50);
    return { monitor, certificates };
  });

  app.post('/api/monitors', async (request, reply) => {
    const body = parseBody(monitorBody, request.body);
    assertTargetAllowed(body.host, body.resolve_ip ?? null);

    const monitorId = insertMonitor(db, {
      name: body.name,
      host: body.host,
      port: body.port,
      sni: body.sni ?? null,
      resolve_ip: body.resolve_ip ?? null,
      check_type: 'tls',
      frequency_minutes: body.frequency_minutes,
      threshold_days: body.threshold_days ?? null,
      enabled: body.enabled ? 1 : 0,
      // 立即纳入调度队列
      next_check_at: new Date().toISOString(),
    });

    const monitor = getMonitor(db, monitorId);
    reply.status(201);
    return { monitor };
  });

  app.patch('/api/monitors/:id', async (request) => {
    const { id } = request.params as { id: string };
    const monitorId = Number(id);
    const existing = getMonitor(db, monitorId);
    if (!existing) {
      const error = new Error('监控项不存在');
      (error as Error & { statusCode: number }).statusCode = 404;
      throw error;
    }
    const body = parseBody(monitorPatch, request.body);
    if (body.host !== undefined || body.resolve_ip !== undefined) {
      assertTargetAllowed(
        body.host ?? existing.host,
        body.resolve_ip === undefined ? existing.resolve_ip : body.resolve_ip,
      );
    }

    updateMonitor(db, monitorId, {
      ...(body.name !== undefined ? { name: body.name } : {}),
      ...(body.host !== undefined ? { host: body.host } : {}),
      ...(body.port !== undefined ? { port: body.port } : {}),
      ...(body.sni !== undefined ? { sni: body.sni ?? null } : {}),
      ...(body.resolve_ip !== undefined ? { resolve_ip: body.resolve_ip ?? null } : {}),
      ...(body.frequency_minutes !== undefined
        ? { frequency_minutes: body.frequency_minutes }
        : {}),
      ...(body.threshold_days !== undefined ? { threshold_days: body.threshold_days ?? null } : {}),
      ...(body.enabled !== undefined ? { enabled: body.enabled ? 1 : 0 } : {}),
    });

    return { monitor: getMonitor(db, monitorId) };
  });

  app.delete('/api/monitors/:id', async (request) => {
    const { id } = request.params as { id: string };
    const removed = deleteMonitor(db, Number(id));
    if (!removed) {
      const error = new Error('监控项不存在');
      (error as Error & { statusCode: number }).statusCode = 404;
      throw error;
    }
    return { ok: true };
  });

  /** 立即执行一次检测 */
  app.post('/api/monitors/:id/check', async (request) => {
    const { id } = request.params as { id: string };
    const monitor = getMonitor(db, Number(id));
    if (!monitor) {
      const error = new Error('监控项不存在');
      (error as Error & { statusCode: number }).statusCode = 404;
      throw error;
    }
    const outcome = await checkMonitor(db, monitor);
    return { outcome };
  });

  /** 证书采集历史 */
  app.get('/api/monitors/:id/certificates', async (request) => {
    const { id } = request.params as { id: string };
    const query = request.query as { limit?: string };
    const limit = clampLimit(query.limit, 50, 200);
    return { items: listCertificates(db, Number(id), limit) };
  });
}
