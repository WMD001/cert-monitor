import { config } from '../config.js';
import type { Db } from '../db/database.js';

/**
 * 历史数据保留策略。
 *
 * certificates / events / notification_logs 三张表只增不减，
 * 长期运行会把 SQLite 文件撑大、拖慢查询，这里按天清理过期行。
 */

/** 保留策略的天数配置 */
export interface RetentionOptions {
  /** 证书采集记录保留天数（按 fetched_at 判断），<= 0 表示不清理 */
  certificatesDays: number;
  /** 事件记录保留天数（按 created_at 判断），<= 0 表示不清理 */
  eventsDays: number;
  /** 推送日志保留天数（按 created_at 判断），<= 0 表示不清理 */
  notificationLogsDays: number;
  /** 清理间隔（毫秒），仅用于描述，可选 */
  cleanupIntervalMs?: number;
}

/** 每张表实际删除的行数 */
export interface CleanupResult {
  certificates: number;
  events: number;
  notificationLogs: number;
}

/** 一天的毫秒数 */
const DAY_MS = 24 * 60 * 60 * 1000;

/** 默认策略取自全局配置 */
export function defaultRetentionOptions(): RetentionOptions {
  return {
    certificatesDays: config.retention.certificatesDays,
    eventsDays: config.retention.eventsDays,
    notificationLogsDays: config.retention.notificationLogsDays,
    cleanupIntervalMs: config.retention.cleanupIntervalMs,
  };
}

/**
 * 计算过期截止时间：早于该时间戳的行视为过期。
 * 统一用 ISO 串比较，与库内写入的时间格式一致。
 */
export function retentionCutoff(days: number, now: number = Date.now()): string {
  return new Date(now - days * DAY_MS).toISOString();
}

/**
 * 删除指定表中早于截止时间的行，返回删除行数。
 *
 * 先数后删并包在事务里，避免统计值与实际删除量对不上。
 * 清理失败由调用方兜底（不影响调度）。
 */
function deleteExpiredRows(
  db: Db,
  selectSql: string,
  deleteSql: string,
  days: number,
): number {
  const cutoff = retentionCutoff(days);
  return db.transaction(() => {
    const row = db.get<{ count: number }>(selectSql, [cutoff]);
    const count = Number(row?.count ?? 0);
    if (count > 0) {
      db.run(deleteSql, [cutoff]);
    }
    return count;
  });
}

/**
 * 按保留策略清理过期数据。
 *
 * 天数为 0 或负数时跳过对应表（保留全部历史）。
 * 删除顺序：证书记录 -> 推送日志 -> 事件，
 * 先删子表再删父表，避免事件被删除时级联带走的推送日志影响统计。
 */
export function cleanupOldData(
  db: Db,
  options: RetentionOptions = defaultRetentionOptions(),
): CleanupResult {
  const result: CleanupResult = { certificates: 0, events: 0, notificationLogs: 0 };

  if (options.certificatesDays > 0) {
    result.certificates = deleteExpiredRows(
      db,
      'SELECT COUNT(*) AS count FROM certificates WHERE fetched_at < ?',
      'DELETE FROM certificates WHERE fetched_at < ?',
      options.certificatesDays,
    );
  }

  if (options.notificationLogsDays > 0) {
    result.notificationLogs = deleteExpiredRows(
      db,
      'SELECT COUNT(*) AS count FROM notification_logs WHERE created_at < ?',
      'DELETE FROM notification_logs WHERE created_at < ?',
      options.notificationLogsDays,
    );
  }

  if (options.eventsDays > 0) {
    result.events = deleteExpiredRows(
      db,
      'SELECT COUNT(*) AS count FROM events WHERE created_at < ?',
      'DELETE FROM events WHERE created_at < ?',
      options.eventsDays,
    );
  }

  return result;
}

/** 把天数描述成中文 */
function describeDays(days: number): string {
  return days > 0 ? `保留最近 ${days} 天` : '不清理（永久保留）';
}

/**
 * 生成保留策略的中文描述，用于启动日志与部署文档。
 */
export function describeRetention(options: RetentionOptions = defaultRetentionOptions()): string {
  const lines = [
    `证书采集记录：${describeDays(options.certificatesDays)}`,
    `事件记录：${describeDays(options.eventsDays)}`,
    `推送日志：${describeDays(options.notificationLogsDays)}`,
  ];
  if (options.cleanupIntervalMs !== undefined && options.cleanupIntervalMs > 0) {
    const hours = options.cleanupIntervalMs / 3_600_000;
    lines.push(`清理间隔：每 ${hours} 小时执行一次`);
  }
  return lines.join('\n');
}
