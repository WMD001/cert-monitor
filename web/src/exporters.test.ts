import { test } from 'node:test';
import assert from 'node:assert/strict';
import {
  buildMonitorsExport,
  CHANNEL_EXPORT_KIND,
  exportFileName,
  formatExport,
  MONITOR_EXPORT_KIND,
  parseChannelsImport,
  toMonitorExportItems,
} from './exporters.js';
import type { Monitor } from './types.js';

function makeMonitor(overrides: Partial<Monitor> = {}): Monitor {
  return {
    id: 1,
    name: '官网主站',
    host: 'example.com',
    port: 443,
    sni: null,
    resolve_ip: null,
    check_type: 'tls',
    frequency_minutes: 1440,
    threshold_days: null,
    enabled: 1,
    current_status: 'healthy',
    current_severity: null,
    current_tier: null,
    current_expires_at: '2027-01-06T00:00:00.000Z',
    days_remaining: 51,
    fingerprint256: 'ABCDEF',
    last_checked_at: '2026-12-25T00:00:00.000Z',
    next_check_at: '2026-12-26T00:00:00.000Z',
    last_error: null,
    created_at: '2026-12-01T00:00:00.000Z',
    updated_at: '2026-12-01T00:00:00.000Z',
    manual_expires_at: null,
    ...overrides,
  };
}

test('监控目标导出只保留配置项，不带运行期状态', () => {
  const items = toMonitorExportItems([
    makeMonitor(),
    makeMonitor({ id: 2, name: '后台', host: 'admin.example.com', port: 8443, sni: 'a.com', enabled: 0, threshold_days: 15 }),
  ]);

  assert.equal(items.length, 2);
  assert.deepEqual(items[0], {
    name: '官网主站',
    host: 'example.com',
    port: 443,
    sni: null,
    resolve_ip: null,
    check_type: 'tls',
    manual_expires_at: null,
    frequency_minutes: 1440,
    threshold_days: null,
    enabled: true,
  });
  assert.equal(items[1]!.port, 8443);
  assert.equal(items[1]!.sni, 'a.com');
  assert.equal(items[1]!.enabled, false);
  assert.equal(items[1]!.threshold_days, 15);

  // 运行期字段不能出现
  const raw = JSON.stringify(items);
  assert.equal(raw.includes('fingerprint256'), false);
  assert.equal(raw.includes('days_remaining'), false);
  assert.equal(raw.includes('current_status'), false);
});

test('手动到期监控导出时保留到期日期与类型', () => {
  const items = toMonitorExportItems([
    makeMonitor({
      check_type: 'manual',
      manual_expires_at: '2027-03-01T00:00:00.000Z',
    }),
  ]);
  assert.equal(items[0]!.check_type, 'manual');
  assert.equal(items[0]!.manual_expires_at, '2027-03-01T00:00:00.000Z');
});

test('监控目标导出信封结构正确且可回读', () => {
  const payload = buildMonitorsExport([makeMonitor()], new Date('2026-12-28T01:30:00.000Z'));

  assert.equal(payload.kind, MONITOR_EXPORT_KIND);
  assert.equal(payload.version, 1);
  assert.equal(payload.exportedAt, '2026-12-28T01:30:00.000Z');
  assert.equal(payload.monitors.length, 1);

  const text = formatExport(payload);
  const parsed = JSON.parse(text) as { kind: string; monitors: unknown[] };
  assert.equal(parsed.kind, MONITOR_EXPORT_KIND);
  assert.equal(parsed.monitors.length, 1);
  assert.ok(text.includes('\n  "kind"'), '应该是带缩进的可读 JSON');
});

test('导出文件名带时间戳', () => {
  const name = exportFileName('monitors', new Date('2026-12-28T01:30:05.000Z'));
  // 本地时区会影响时分秒，只校验日期段与前缀后缀
  assert.match(name, /^cert-monitor-monitors-\d{8}-\d{6}\.json$/);
});

test('解析渠道导入：接受导出信封、裸数组与单个对象', () => {
  const item = {
    name: '运维邮箱',
    type: 'email',
    config: { host: 'smtp.example.com', port: 465, from: 'a@b.c', to: ['d@e.f'], pass: 'P' },
    enabled: true,
    min_severity: 'warning',
  };

  const envelope = parseChannelsImport(
    JSON.stringify({ kind: CHANNEL_EXPORT_KIND, version: 1, exportedAt: 'x', channels: [item] }),
  );
  assert.equal(envelope.ok, true);
  assert.equal(envelope.error, null);
  assert.equal(envelope.channels.length, 1);
  assert.equal(envelope.channels[0]!.name, '运维邮箱');
  assert.equal(envelope.channels[0]!.min_severity, 'warning');

  const array = parseChannelsImport(JSON.stringify([item]));
  assert.equal(array.ok, true);
  assert.equal(array.channels.length, 1);

  const single = parseChannelsImport(JSON.stringify(item));
  assert.equal(single.ok, true);
  assert.equal(single.channels.length, 1);
});

test('解析渠道导入：非法 JSON 与空内容给出明确错误', () => {
  const broken = parseChannelsImport('{ 这不是 json');
  assert.equal(broken.ok, false);
  assert.match(broken.error ?? '', /不是合法的 JSON/);

  const empty = parseChannelsImport('   ');
  assert.equal(empty.ok, false);
  assert.match(empty.error ?? '', /请粘贴 JSON/);

  const unknown = parseChannelsImport(JSON.stringify({ foo: 1 }));
  assert.equal(unknown.ok, false);
  assert.match(unknown.error ?? '', /文件格式不认识/);

  const noItems = parseChannelsImport(JSON.stringify({ channels: [] }));
  assert.equal(noItems.ok, false);
  assert.match(noItems.error ?? '', /没有任何渠道/);
});

test('解析渠道导入：结构问题逐条列出，不影响其它条目', () => {
  const preview = parseChannelsImport(
    JSON.stringify([
      { name: '好的', type: 'webhook', config: { url: 'https://a.com' } },
      { name: '', type: 'webhook', config: { url: 'https://b.com' } },
      { name: '类型不对', type: 'sms', config: {} },
      { name: '没有 config', type: 'webhook' },
      123,
    ]),
  );

  assert.equal(preview.ok, false);
  assert.equal(preview.channels.length, 1);
  assert.equal(preview.channels[0]!.name, '好的');
  assert.equal(preview.issues.length, 4);
  assert.equal(preview.issues[0]!.reason, '缺少渠道名称');
  assert.match(preview.issues[1]!.reason, /类型不认识/);
  assert.match(preview.issues[2]!.reason, /缺少 config/);
  assert.equal(preview.issues[3]!.reason, '不是对象');
});

test('解析渠道导入：脱敏占位符被拦下并说明原因', () => {
  const preview = parseChannelsImport(
    JSON.stringify([
      { name: '群机器人', type: 'wecom', config: { key: '***', msgtype: 'markdown' } },
    ]),
  );

  assert.equal(preview.ok, false);
  assert.equal(preview.channels.length, 0);
  assert.equal(preview.issues.length, 1);
  assert.match(preview.issues[0]!.reason, /脱敏占位符/);
});

test('解析渠道导入：enabled 与 min_severity 宽松兼容', () => {
  const preview = parseChannelsImport(
    JSON.stringify([
      { name: 'A', type: 'webhook', config: {}, enabled: 0 },
      { name: 'B', type: 'webhook', config: {}, enabled: 'true', min_severity: 'critical' },
      { name: 'C', type: 'webhook', config: {}, min_severity: '不存在的级别' },
    ]),
  );

  assert.equal(preview.ok, true);
  assert.equal(preview.channels[0]!.enabled, false);
  assert.equal(preview.channels[1]!.enabled, true);
  assert.equal(preview.channels[1]!.min_severity, 'critical');
  // 认不出的级别退回默认值，不让整份文件导入失败
  assert.equal(preview.channels[2]!.min_severity, 'info');
});
