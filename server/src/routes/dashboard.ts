import type { FastifyInstance } from 'fastify';
import type { Db } from '../db/database.js';
import {
  countMonitorsByStatus,
  countUnacknowledgedEvents,
  listEvents,
  listMonitors,
} from '../db/repositories.js';

export async function registerDashboardRoutes(app: FastifyInstance, db: Db): Promise<void> {
  app.get('/api/dashboard/summary', async () => {
    const monitors = listMonitors(db);
    const counts = countMonitorsByStatus(db);

    const attention = monitors
      .filter(
        (monitor) =>
          monitor.current_status !== null &&
          monitor.current_status !== 'healthy',
      )
      .sort((a, b) => {
        const left = a.days_remaining ?? Number.POSITIVE_INFINITY;
        const right = b.days_remaining ?? Number.POSITIVE_INFINITY;
        return left - right;
      })
      .slice(0, 10);

    const expiringSoon = monitors
      .filter(
        (monitor) =>
          monitor.current_status === 'expiring_soon' ||
          monitor.current_status === 'expired',
      )
      .sort((a, b) => (a.days_remaining ?? 0) - (b.days_remaining ?? 0));

    const recentEvents = listEvents(db, { limit: 20 });

    const enabled = monitors.filter((monitor) => monitor.enabled === 1).length;

    return {
      totals: {
        monitors: monitors.length,
        enabled,
        healthy: counts.healthy ?? 0,
        unchecked: counts.unchecked ?? 0,
        unacknowledgedEvents: countUnacknowledgedEvents(db),
      },
      counts,
      attention,
      expiringSoon,
      recentEvents,
    };
  });
}
