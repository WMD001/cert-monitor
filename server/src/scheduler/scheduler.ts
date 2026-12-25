import { config } from '../config.js';
import type { Db } from '../db/database.js';
import { findDueMonitors } from '../db/repositories.js';
import type { Monitor } from '../domain/types.js';
import { cleanupOldData } from '../lib/retention.js';
import { checkMonitor, type CheckOutcome } from '../services/monitorService.js';

/** 简单的并发池：控制同时进行的 TLS 握手数量 */
async function runPool<T, R>(
  items: T[],
  concurrency: number,
  worker: (item: T) => Promise<R>,
): Promise<R[]> {
  const results: R[] = new Array(items.length);
  let cursor = 0;

  const runners = Array.from({ length: Math.min(concurrency, items.length) }, async () => {
    for (;;) {
      const index = cursor;
      cursor += 1;
      if (index >= items.length) return;
      results[index] = await worker(items[index]!);
    }
  });

  await Promise.all(runners);
  return results;
}

export class Scheduler {
  private timer: NodeJS.Timeout | undefined;
  private cleanupTimer: NodeJS.Timeout | undefined;
  private running = false;

  constructor(private readonly db: Db) {}

  start(): void {
    if (this.timer) return;
    this.timer = setInterval(() => {
      void this.tick();
    }, config.scheduler.tickMs);
    // 启动后立即跑一轮
    void this.tick();
    this.startCleanup();
  }

  stop(): void {
    if (this.timer) {
      clearInterval(this.timer);
      this.timer = undefined;
    }
    if (this.cleanupTimer) {
      clearInterval(this.cleanupTimer);
      this.cleanupTimer = undefined;
    }
  }

  /**
   * 启动历史数据清理：启动时先跑一次，之后按配置间隔周期执行。
   * 清理是纯 SQL 操作，同步执行即可。
   */
  private startCleanup(): void {
    this.runCleanup();
    const interval = config.retention.cleanupIntervalMs;
    if (interval > 0) {
      this.cleanupTimer = setInterval(() => {
        this.runCleanup();
      }, interval);
    }
  }

  /**
   * 执行一次数据保留清理。
   * 清理失败不能影响调度：异常在这里吞掉并记录，调度器继续正常工作。
   */
  private runCleanup(): void {
    try {
      const result = cleanupOldData(this.db, config.retention);
      console.log(
        `[retention] 清理完成：证书 ${result.certificates} 行，事件 ${result.events} 行，推送日志 ${result.notificationLogs} 行`,
      );
    } catch (error) {
      console.error('[retention] 清理历史数据失败（不影响调度）:', error);
    }
  }

  /** 扫描到期目标并执行检测 */
  async tick(): Promise<CheckOutcome[]> {
    if (this.running) return [];
    this.running = true;
    try {
      const due = findDueMonitors(this.db, config.scheduler.concurrency * 3);
      if (due.length === 0) return [];
      return await runPool(due, config.scheduler.concurrency, (monitor) =>
        this.checkOne(monitor),
      );
    } finally {
      this.running = false;
    }
  }

  private async checkOne(monitor: Monitor): Promise<CheckOutcome> {
    try {
      return await checkMonitor(this.db, monitor);
    } catch (error) {
      // 单个目标失败不能影响整体调度
      console.error(`[scheduler] 检测 ${monitor.name} 失败:`, error);
      return {
        monitorId: monitor.id,
        status: 'unreachable',
        severity: 'critical',
        daysRemaining: null,
        tier: null,
        issues: [error instanceof Error ? error.message : String(error)],
        error: error instanceof Error ? error.message : String(error),
        fingerprint256: null,
        expiresAt: null,
        eventId: null,
        notification: null,
      };
    }
  }
}
