import type { FastifyInstance } from 'fastify';
import type { Db } from '../db/database.js';
import { renderMetrics } from '../lib/metrics.js';

/**
 * Prometheus 抓取端点。
 * 路径放在根目录而不是 /api 下，是为了让 Prometheus 的 scrape_config 可以直接写 /metrics。
 */
export async function registerMetricsRoutes(app: FastifyInstance, db: Db): Promise<void> {
  app.get('/metrics', async (_request, reply) => {
    reply.type('text/plain; version=0.0.4; charset=utf-8');
    return renderMetrics(db);
  });
}
