import { test } from 'node:test';
import assert from 'node:assert/strict';
import { Db, migrate } from '../db/database.js';
import { cleanupOldData, describeRetention, retentionCutoff } from './retention.js';

const DAY_MS = 24 * 60 * 60 * 1000;

/** n 天前的时间戳（ISO 串） */
function isoDaysAgo(days: number): string {
  return new Date(Date.now() - days * DAY_MS).toISOString();
}

/** 建一个带完整表结构的内存库 */
function createDb(): Db {
  const db = new Db(':memory:');
  migrate(db);
  return db;
}

function insertMonitor(db: Db, createdAt: string = isoDaysAgo(0)): number {
  return db.insert(
    `INSERT INTO monitors (name, host, port, check_type, frequency_minutes, enabled, created_at, updated_at)
     VALUES (?, ?, ?, ?, ?, ?, ?, ?)`,
    ['示例目标', 'example.com', 443, 'tls', 1440, 1, createdAt, createdAt],
  );
}

function insertCertificate(db: Db, monitorId: number, fetchedAt: string): number {
  return db.insert(
    'INSERT INTO certificates (monitor_id, fingerprint256, fetched_at) VALUES (?, ?, ?)',
    [monitorId, `fp-${fetchedAt}`, fetchedAt],
  );
}

function insertEvent(db: Db, monitorId: number, createdAt: string): number {
  return db.insert(
    'INSERT INTO events (monitor_id, type, severity, title, created_at) VALUES (?, ?, ?, ?, ?)',
    [monitorId, 'status_changed', 'warning', '示例事件', createdAt],
  );
}

function insertChannel(db: Db): number {
  const now = isoDaysAgo(0);
  return db.insert(
    `INSERT INTO channels (name, type, config, enabled, min_severity, created_at, updated_at)
     VALUES (?, ?, ?, ?, ?, ?, ?)`,
    ['邮件渠道', 'smtp', '{}', 1, 'info', now, now],
  );
}

function insertNotificationLog(
  db: Db,
  channelId: number,
  createdAt: string,
  eventId: number | null = null,
): number {
  return db.insert(
    'INSERT INTO notification_logs (channel_id, event_id, status, error, created_at) VALUES (?, ?, ?, ?, ?)',
    [channelId, eventId, 'sent', null, createdAt],
  );
}

function countRows(db: Db, table: string): number {
  const row = db.get<{ count: number }>(`SELECT COUNT(*) AS count FROM ${table}`);
  return Number(row?.count ?? 0);
}

test('过期行被删除', () => {
  const db = createDb();
  const monitorId = insertMonitor(db);
  insertCertificate(db, monitorId, isoDaysAgo(200));
  insertCertificate(db, monitorId, isoDaysAgo(10));

  const result = cleanupOldData(db, {
    certificatesDays: 180,
    eventsDays: 90,
    notificationLogsDays: 30,
  });

  assert.equal(result.certificates, 1);
  assert.equal(countRows(db, 'certificates'), 1);
  db.close();
});

test('未过期行被保留', () => {
  const db = createDb();
  const monitorId = insertMonitor(db);
  // 179 天，仍在 180 天保留窗口内
  insertCertificate(db, monitorId, isoDaysAgo(179));

  const result = cleanupOldData(db, {
    certificatesDays: 180,
    eventsDays: 90,
    notificationLogsDays: 30,
  });

  assert.equal(result.certificates, 0);
  assert.equal(countRows(db, 'certificates'), 1);
  db.close();
});

test('天数为 0 时不清理对应表', () => {
  const db = createDb();
  const monitorId = insertMonitor(db);
  insertCertificate(db, monitorId, isoDaysAgo(2000));
  insertEvent(db, monitorId, isoDaysAgo(2000));

  const result = cleanupOldData(db, {
    certificatesDays: 0,
    eventsDays: 0,
    notificationLogsDays: 0,
  });

  assert.equal(result.certificates, 0);
  assert.equal(result.events, 0);
  assert.equal(result.notificationLogs, 0);
  assert.equal(countRows(db, 'certificates'), 1);
  assert.equal(countRows(db, 'events'), 1);
  db.close();
});

test('天数为负数时同样不清理', () => {
  const db = createDb();
  const monitorId = insertMonitor(db);
  insertCertificate(db, monitorId, isoDaysAgo(2000));

  const result = cleanupOldData(db, {
    certificatesDays: -1,
    eventsDays: -5,
    notificationLogsDays: -30,
  });

  assert.equal(result.certificates, 0);
  assert.equal(countRows(db, 'certificates'), 1);
  db.close();
});

test('监控项被删除后遗留的事件记录也能正常清理', () => {
  const db = createDb();
  const monitorId = insertMonitor(db);
  insertEvent(db, monitorId, isoDaysAgo(120));

  // 关掉外键约束后删除监控项，模拟历史数据里出现的孤儿事件
  // （monitor_id 指向的监控项已不存在）
  db.exec('PRAGMA foreign_keys = OFF;');
  db.run('DELETE FROM monitors WHERE id = ?', [monitorId]);
  db.exec('PRAGMA foreign_keys = ON;');
  assert.equal(countRows(db, 'events'), 1);

  const result = cleanupOldData(db, {
    certificatesDays: 0,
    eventsDays: 90,
    notificationLogsDays: 0,
  });

  assert.equal(result.events, 1);
  assert.equal(countRows(db, 'events'), 0);
  db.close();
});

test('事件与推送日志分别按各自窗口清理', () => {
  const db = createDb();
  const monitorId = insertMonitor(db);
  const channelId = insertChannel(db);
  insertEvent(db, monitorId, isoDaysAgo(120));
  insertEvent(db, monitorId, isoDaysAgo(10));
  insertNotificationLog(db, channelId, isoDaysAgo(40));
  insertNotificationLog(db, channelId, isoDaysAgo(5));

  const result = cleanupOldData(db, {
    certificatesDays: 180,
    eventsDays: 90,
    notificationLogsDays: 30,
  });

  assert.equal(result.events, 1);
  assert.equal(result.notificationLogs, 1);
  assert.equal(countRows(db, 'events'), 1);
  assert.equal(countRows(db, 'notification_logs'), 1);
  db.close();
});

test('没有过期数据时删除行数为 0', () => {
  const db = createDb();
  const monitorId = insertMonitor(db);
  insertEvent(db, monitorId, isoDaysAgo(1));

  const result = cleanupOldData(db, {
    certificatesDays: 180,
    eventsDays: 90,
    notificationLogsDays: 30,
  });

  assert.deepEqual(result, { certificates: 0, events: 0, notificationLogs: 0 });
  db.close();
});

test('截止时间按天数换算', () => {
  const now = Date.parse('2026-01-01T00:00:00.000Z');
  assert.equal(retentionCutoff(1, now), '2025-12-31T00:00:00.000Z');
  assert.equal(retentionCutoff(180, now), '2025-07-05T00:00:00.000Z');
});

test('保留策略描述', () => {
  const text = describeRetention({
    certificatesDays: 180,
    eventsDays: 90,
    notificationLogsDays: 30,
    cleanupIntervalMs: 6 * 3_600_000,
  });
  assert.match(text, /证书采集记录：保留最近 180 天/);
  assert.match(text, /事件记录：保留最近 90 天/);
  assert.match(text, /推送日志：保留最近 30 天/);
  assert.match(text, /清理间隔：每 6 小时执行一次/);

  const disabled = describeRetention({
    certificatesDays: 0,
    eventsDays: 0,
    notificationLogsDays: 0,
  });
  assert.match(disabled, /不清理（永久保留）/);
});
