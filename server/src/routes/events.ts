import type { FastifyInstance } from 'fastify';
import type { Db } from '../db/database.js';
import { acknowledgeEvent, listEvents } from '../db/repositories.js';
import { clampLimit } from '../lib/validate.js';

export async function registerEventRoutes(app: FastifyInstance, db: Db): Promise<void> {
  app.get('/api/events', async (request) => {
    const query = request.query as {
      monitorId?: string;
      acknowledged?: string;
      limit?: string;
    };

    const acknowledged =
      query.acknowledged === undefined
        ? undefined
        : query.acknowledged === 'true'
          ? true
          : query.acknowledged === 'false'
            ? false
            : undefined;

    const items = listEvents(db, {
      ...(query.monitorId ? { monitorId: Number(query.monitorId) } : {}),
      ...(acknowledged !== undefined ? { acknowledged } : {}),
      limit: clampLimit(query.limit, 100, 500),
    });

    return { items };
  });

  app.post('/api/events/:id/ack', async (request) => {
    const { id } = request.params as { id: string };
    const ok = acknowledgeEvent(db, Number(id));
    if (!ok) {
      const error = new Error('事件不存在');
      (error as Error & { statusCode: number }).statusCode = 404;
      throw error;
    }
    return { ok: true };
  });
}
