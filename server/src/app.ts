import fs from 'node:fs';
import Fastify, { type FastifyInstance } from 'fastify';
import cors from '@fastify/cors';
import fastifyStatic from '@fastify/static';
import { config } from './config.js';
import type { Db } from './db/database.js';
import { registerChannelRoutes } from './routes/channels.js';
import { registerDashboardRoutes } from './routes/dashboard.js';
import { registerEventRoutes } from './routes/events.js';
import { registerMetricsRoutes } from './routes/metrics.js';
import { registerMonitorRoutes } from './routes/monitors.js';

export async function buildApp(db: Db): Promise<FastifyInstance> {
  const app = Fastify({
    logger: {
      level: process.env.LOG_LEVEL ?? 'info',
    },
  });

  // CORS 默认关闭：本机自用时前后端同源，不需要跨域。
  // 之前的 `origin: true` 等于允许任意网站的脚本读写这个接口，
  // 运营者访问的任意网页都能读走监控数据（往往含内网域名）并创建监控项。
  // 确需跨域时用 CORS_ORIGINS 指定来源白名单。
  const corsOrigins = config.security.corsOrigins;
  await app.register(cors, corsOrigins.length > 0 ? { origin: corsOrigins } : { origin: false });

  // 允许 content-type 为 JSON 但 body 为空的请求（例如无副作用的 POST 操作），
  // 默认解析器会直接以 400 拒绝，这里放宽为空对象。
  app.addContentTypeParser(
    'application/json',
    { parseAs: 'string' },
    (_request, body, done) => {
      if (typeof body !== 'string' || body.trim() === '') {
        done(null, {});
        return;
      }
      try {
        done(null, JSON.parse(body));
      } catch (error) {
        const failure = error as Error & { statusCode?: number };
        failure.statusCode = 400;
        done(failure, undefined);
      }
    },
  );

  // 其他 content-type：空 body 同样按空对象处理。
  // 一些命令行客户端（如 PowerShell 的 Invoke-RestMethod）默认会带上
  // application/x-www-form-urlencoded，这里避免把无副作用的 POST 一律判成 415。
  app.addContentTypeParser('*', { parseAs: 'string' }, (_request, body, done) => {
    if (typeof body !== 'string' || body.trim() === '') {
      done(null, {});
      return;
    }
    const failure = new Error('不支持的请求体格式，请使用 application/json');
    (failure as Error & { statusCode?: number }).statusCode = 415;
    done(failure, undefined);
  });

  app.setErrorHandler((error, request, reply) => {
    const err = error as Error & { statusCode?: number };
    const statusCode =
      typeof err.statusCode === 'number' && err.statusCode >= 400 ? err.statusCode : 500;
    if (statusCode >= 500) {
      request.log.error(err);
    }
    reply.status(statusCode).send({ error: err.message ?? '服务器内部错误' });
  });

  /**
   * 健康检查。
   *
   * 会真的探一下数据库：DB 损坏时如果还返回 ok，
   * 拿这个端点当探针的负载均衡器会把坏掉的实例留在流量里。
   */
  app.get('/api/health', async (_request, reply) => {
    let database: 'ok' | 'error' = 'ok';
    let detail: string | undefined;
    try {
      db.get<{ value: number }>('SELECT 1 AS value');
    } catch (error) {
      database = 'error';
      detail = error instanceof Error ? error.message : String(error);
    }

    const ok = database === 'ok';
    if (!ok) reply.status(503);
    return {
      ok,
      database,
      ...(detail ? { detail } : {}),
      time: new Date().toISOString(),
      version: '0.1.0',
    };
  });

  await registerDashboardRoutes(app, db);
  await registerMonitorRoutes(app, db);
  await registerEventRoutes(app, db);
  await registerChannelRoutes(app, db);
  // Prometheus 抓取端点，挂在根路径，需要早于静态资源注册
  await registerMetricsRoutes(app, db);

  // 前端构建产物存在时由后端一并托管，实现单进程部署
  if (fs.existsSync(config.webDist)) {
    await app.register(fastifyStatic, {
      root: config.webDist,
      prefix: '/',
    });

    app.setNotFoundHandler((request, reply) => {
      if (request.url.startsWith('/api/')) {
        reply.status(404).send({ error: '接口不存在' });
        return;
      }
      reply.sendFile('index.html');
    });
  }

  return app;
}
