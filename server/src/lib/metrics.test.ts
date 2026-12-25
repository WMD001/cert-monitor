import { test } from 'node:test';
import assert from 'node:assert/strict';
import { Db, migrate } from '../db/database.js';
import type { Monitor } from '../domain/types.js';
import {
  escapeHelp,
  escapeLabelValue,
  formatLabels,
  formatNumber,
  isMonitorUp,
  renderMetrics,
  toEpochSeconds,
} from './metrics.js';

function createDb(): Db {
  const db = new Db(':memory:');
  migrate(db);
  return db;
}

interface SeedMonitor {
  name?: string;
  host?: string;
  port?: number;
  enabled?: number;
  status?: string | null;
  severity?: string | null;
  daysRemaining?: number | null;
  expiresAt?: string | null;
  lastCheckedAt?: string | null;
}

function seedMonitor(db: Db, seed: SeedMonitor = {}): number {
  const now = new Date().toISOString();
  return db.insert(
    `INSERT INTO monitors (
       name, host, port, sni, resolve_ip, check_type, frequency_minutes,
       threshold_days, enabled, current_status, current_severity, current_tier,
       current_expires_at, days_remaining, fingerprint256, last_checked_at,
       next_check_at, last_error, created_at, updated_at
     ) VALUES (?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?)`,
    [
      seed.name ?? '示例站点',
      seed.host ?? 'example.com',
      seed.port ?? 443,
      null,
      null,
      'tls',
      1440,
      null,
      seed.enabled ?? 1,
      seed.status ?? null,
      seed.severity ?? null,
      null,
      seed.expiresAt ?? null,
      seed.daysRemaining ?? null,
      null,
      seed.lastCheckedAt ?? null,
      null,
      null,
      now,
      now,
    ],
  );
}

function seedEvent(db: Db, monitorId: number, type: string, acknowledged: boolean): number {
  const now = new Date().toISOString();
  return db.insert(
    `INSERT INTO events (
       monitor_id, type, from_status, to_status, severity, title, message,
       fingerprint256, expires_at, days_remaining, acknowledged_at, created_at
     ) VALUES (?,?,?,?,?,?,?,?,?,?,?,?)`,
    [
      monitorId,
      type,
      null,
      null,
      'warning',
      '测试事件',
      null,
      null,
      null,
      null,
      acknowledged ? now : null,
      now,
    ],
  );
}

function seedChannel(db: Db, type: string): number {
  const now = new Date().toISOString();
  return db.insert(
    `INSERT INTO channels (name, type, config, enabled, min_severity, created_at, updated_at)
     VALUES (?,?,?,?,?,?,?)`,
    ['测试渠道', type, '{}', 1, 'info', now, now],
  );
}

function seedNotificationLog(
  db: Db,
  channelId: number,
  eventId: number,
  status: 'sent' | 'failed',
): void {
  db.run(
    'INSERT INTO notification_logs (channel_id, event_id, status, error, created_at) VALUES (?,?,?,?,?)',
    [channelId, eventId, status, null, new Date().toISOString()],
  );
}

test('标签值中的反斜杠、双引号与换行会被转义', () => {
  assert.equal(escapeLabelValue('a\\b'), 'a\\\\b');
  assert.equal(escapeLabelValue('say "hi"'), 'say \\"hi\\"');
  assert.equal(escapeLabelValue('line1\nline2'), 'line1\\nline2');
});

test('HELP 文本转义反斜杠与换行，但不转义双引号', () => {
  assert.equal(escapeHelp('a\\b'), 'a\\\\b');
  assert.equal(escapeHelp('a\nb'), 'a\\nb');
  assert.equal(escapeHelp('say "hi"'), 'say "hi"');
});

test('数值格式化处理特殊值与浮点精度', () => {
  assert.equal(formatNumber(3), '3');
  assert.equal(formatNumber(-12.5), '-12.5');
  assert.equal(formatNumber(0.1 + 0.2), '0.3');
  assert.equal(formatNumber(Number.POSITIVE_INFINITY), '+Inf');
  assert.equal(formatNumber(Number.NEGATIVE_INFINITY), '-Inf');
  assert.equal(formatNumber(Number.NaN), 'NaN');
});

test('标签序列化省略空值标签', () => {
  assert.equal(formatLabels({}), '');
  assert.equal(formatLabels({ a: '1', b: '' }), '{a="1"}');
  assert.equal(formatLabels({ host: 'x.com', port: '443' }), '{host="x.com",port="443"}');
});

test('ISO 时间串转 Unix 秒，无法解析时返回 null', () => {
  assert.equal(toEpochSeconds('1970-01-01T00:00:00.000Z'), 0);
  assert.equal(toEpochSeconds('2027-01-24T02:32:55.000Z'), 1800757975);
  assert.equal(toEpochSeconds('not-a-date'), null);
});

test('up 判定：从未检测与无法连接为 0，其余状态为 1', () => {
  const base = { enabled: 1 } as unknown as Monitor;
  assert.equal(isMonitorUp({ ...base, current_status: null }), false);
  assert.equal(isMonitorUp({ ...base, current_status: 'unreachable' }), false);
  assert.equal(isMonitorUp({ ...base, current_status: 'healthy' }), true);
  assert.equal(isMonitorUp({ ...base, current_status: 'expired' }), true);
  assert.equal(isMonitorUp({ ...base, current_status: 'untrusted_chain' }), true);
  assert.equal(isMonitorUp({ ...base, current_status: 'hostname_mismatch' }), true);
});

test('渲染结果包含 HELP、TYPE 与样本行', () => {
  const db = createDb();
  seedMonitor(db, {
    name: '官网',
    host: 'www.example.com',
    status: 'healthy',
    severity: 'info',
    daysRemaining: 88.5,
    expiresAt: '2027-03-24T00:00:00.000Z',
    lastCheckedAt: '2026-12-25T02:00:00.000Z',
  });

  const output = renderMetrics(db);

  assert.match(output, /# HELP cert_monitors 监控目标总数/);
  assert.match(output, /# TYPE cert_monitors gauge/);
  assert.match(output, /^cert_monitors 1$/m);
  assert.match(output, /^cert_monitors_enabled 1$/m);
  assert.match(
    output,
    /^cert_days_remaining\{id="1",host="www\.example\.com",port="443",name="官网",enabled="true"\} 88\.5$/m,
  );
  assert.match(output, /^cert_monitor_up\{[^}]*\} 1$/m);
});

test('状态与严重级别用 one-hot 表达', () => {
  const db = createDb();
  seedMonitor(db, { status: 'expiring_soon', severity: 'warning' });

  const output = renderMetrics(db);

  assert.match(output, /cert_status\{[^}]*status="expiring_soon"\} 1/);
  assert.match(output, /cert_status\{[^}]*status="healthy"\} 0/);
  assert.match(output, /cert_status\{[^}]*status="unchecked"\} 0/);
  assert.match(output, /cert_severity\{[^}]*severity="warning"\} 1/);
  assert.match(output, /cert_severity\{[^}]*severity="info"\} 0/);
});

test('从未检测的监控项 up 为 0、状态为 unchecked，且不产出天数样本', () => {
  const db = createDb();
  seedMonitor(db, { status: null, severity: null, daysRemaining: null });

  const output = renderMetrics(db);

  assert.match(output, /cert_monitor_up\{[^}]*\} 0/);
  assert.match(output, /cert_status\{[^}]*status="unchecked"\} 1/);
  assert.doesNotMatch(output, /^cert_days_remaining\{/m);
  assert.doesNotMatch(output, /^cert_expires_at_timestamp_seconds\{/m);
  assert.doesNotMatch(output, /^cert_last_check_timestamp_seconds\{/m);
});

test('已过期的证书天数以负数输出', () => {
  const db = createDb();
  seedMonitor(db, { status: 'expired', severity: 'critical', daysRemaining: -3.25 });

  const output = renderMetrics(db);

  assert.match(output, /^cert_days_remaining\{[^}]*\} -3\.25$/m);
  assert.match(output, /cert_monitor_up\{[^}]*\} 1/);
});

test('全局计数覆盖监控项、事件与未确认事件', () => {
  const db = createDb();
  const monitorId = seedMonitor(db, { status: 'healthy', severity: 'info' });
  seedEvent(db, monitorId, 'status_changed', false);
  seedEvent(db, monitorId, 'status_changed', true);
  seedEvent(db, monitorId, 'certificate_renewed', false);

  const output = renderMetrics(db);

  assert.match(output, /^cert_monitors 1$/m);
  assert.match(output, /^cert_events\{type="status_changed"\} 2$/m);
  assert.match(output, /^cert_events\{type="certificate_renewed"\} 1$/m);
  assert.match(output, /^cert_events\{type="expiry_threshold"\} 0$/m);
  assert.match(output, /^cert_events_unacknowledged 2$/m);
});

test('通知日志按结果与渠道类型统计，缺失组合记 0', () => {
  const db = createDb();
  const monitorId = seedMonitor(db, { status: 'healthy' });
  const channelId = seedChannel(db, 'wecom');
  const eventId = seedEvent(db, monitorId, 'status_changed', true);
  seedNotificationLog(db, channelId, eventId, 'sent');

  const output = renderMetrics(db);

  assert.match(output, /cert_notification_logs\{status="sent",channel_type="wecom"\} 1/);
  assert.match(output, /cert_notification_logs\{status="failed",channel_type="wecom"\} 0/);
  assert.match(output, /cert_notification_logs\{status="sent",channel_type="email"\} 0/);
});

test('监控名称里的特殊字符在输出中被正确转义', () => {
  const db = createDb();
  seedMonitor(db, { name: 'a"b\\c', status: 'healthy' });

  const output = renderMetrics(db);

  assert.match(output, /name="a\\"b\\\\c"/);
});

test('输出以换行结尾，且每个指标族都有 HELP 与 TYPE', () => {
  const db = createDb();
  seedMonitor(db, { status: 'healthy', severity: 'info', daysRemaining: 10 });

  const output = renderMetrics(db);

  assert.ok(output.endsWith('\n'));
  const families = output.split('\n\n').filter((block) => block.trim() !== '');
  assert.ok(families.length >= 12, `期望至少 12 个指标族，实际 ${families.length}`);
  for (const block of families) {
    assert.ok(block.includes('# HELP '), '指标族缺少 HELP 行');
    assert.ok(block.includes('# TYPE '), '指标族缺少 TYPE 行');
  }
});

test('空数据库也能输出完整的指标结构', () => {
  const db = createDb();

  const output = renderMetrics(db);

  assert.match(output, /^cert_monitors 0$/m);
  assert.match(output, /^cert_monitors_by_status\{status="healthy"\} 0$/m);
  assert.match(output, /^cert_events_unacknowledged 0$/m);
  assert.doesNotMatch(output, /^cert_monitor_up\{/m);
  assert.doesNotMatch(output, /^cert_days_remaining\{/m);
});
