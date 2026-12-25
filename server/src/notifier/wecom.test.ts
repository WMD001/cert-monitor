import { test } from 'node:test';
import assert from 'node:assert/strict';
import {
  buildWeComMarkdown,
  buildWeComText,
  extractWeComKey,
  parseWeComConfig,
  renderTemplate,
} from './wecom.js';
import type { NotificationPayload } from './types.js';

const payload: NotificationPayload = {
  eventId: 12,
  monitorId: 7,
  monitorName: '官网主站',
  host: 'www.example.com',
  port: 443,
  title: '官网主站 证书状态变更为即将过期',
  message: '检测结论：证书将在 30 天后到期',
  severity: 'warning',
  status: 'expiring_soon',
  expiresAt: '2027-01-24T02:32:55.000Z',
  daysRemaining: 30,
  fingerprint256: 'CA:56:88:C5',
  occurredAt: '2026-12-25T02:30:00.000Z',
};

test('markdown 消息包含关键字段', () => {
  const content = buildWeComMarkdown(payload);
  assert.match(content, /^## 官网主站 证书状态变更为即将过期/);
  assert.match(content, /\*\*监控目标\*\*：官网主站/);
  assert.match(content, /\*\*地址\*\*：www\.example\.com:443/);
  assert.match(content, /即将过期 · 警告/);
  assert.match(content, /\*\*到期时间\*\*：\d{4}-\d{2}-\d{2} \d{2}:\d{2}:\d{2}/);
  assert.match(content, /\*\*剩余天数\*\*：30/);
  assert.match(content, /\*\*证书指纹\*\*：CA:56:88:C5/);
  assert.match(content, /检测结论：证书将在 30 天后到期/);
});

test('引用块字段必须连续，避免企业微信把引用拆散', () => {
  const content = buildWeComMarkdown(payload);
  const quoteLines = content.split('\n').filter((line) => line.startsWith('> '));
  assert.ok(quoteLines.length >= 5, `期望至少 5 行引用，实际 ${quoteLines.length}`);
  const firstQuote = content.indexOf('> ');
  const secondQuote = content.indexOf('> ', firstQuote + 1);
  assert.ok(
    !content.slice(firstQuote, secondQuote).includes('\n\n'),
    '引用行之间不能有空行',
  );
});

test('配置了 baseUrl 时附带详情链接', () => {
  const content = buildWeComMarkdown(payload, 'http://127.0.0.1:3000');
  assert.match(content, /\[查看监控详情\]\(http:\/\/127\.0\.0\.1:3000\/monitors\/7\)/);
});

test('未配置 baseUrl 时不附带链接', () => {
  const content = buildWeComMarkdown(payload);
  assert.doesNotMatch(content, /查看监控详情/);
  assert.doesNotMatch(content, /monitors\//);
});

test('baseUrl 末尾斜杠不会产生双斜杠', () => {
  const content = buildWeComMarkdown(payload, 'http://127.0.0.1:3000/');
  assert.match(content, /\/monitors\/7\)/);
  assert.doesNotMatch(content, /\/\/monitors/);
});

test('text 消息内容完整', () => {
  const content = buildWeComText(payload);
  assert.match(content, /监控目标：官网主站 \(www\.example\.com:443\)/);
  assert.match(content, /状态：即将过期 · 警告/);
  assert.match(content, /剩余天数：30/);
  assert.match(content, /证书指纹：CA:56:88:C5/);
  assert.doesNotMatch(content, /##/);
});

test('严重级别使用 warn 字体颜色', () => {
  const content = buildWeComMarkdown({
    ...payload,
    severity: 'critical',
    status: 'expired',
  });
  assert.match(content, /<font color="warn">已过期 · 严重<\/font>/);
});

test('配置解析：缺少 key 时报错', () => {
  assert.throws(() => parseWeComConfig({}), /需要机器人 webhook 地址或 key/);
});

test('配置解析：默认使用 markdown', () => {
  const config = parseWeComConfig({ key: 'abc-123' });
  assert.equal(config.key, 'abc-123');
  assert.equal(config.msgtype, 'markdown');
});

test('配置解析：支持指定 text 与自定义地址', () => {
  const config = parseWeComConfig({
    key: 'abc-123',
    msgtype: 'text',
    url: 'https://proxy.internal/wecom',
  });
  assert.equal(config.msgtype, 'text');
  assert.equal(config.url, 'https://proxy.internal/wecom');
});

test('可以从完整 webhook 地址里取出 key', () => {
  assert.equal(
    extractWeComKey('https://qyapi.weixin.qq.com/cgi-bin/webhook/send?key=abc-123'),
    'abc-123',
  );
  assert.equal(extractWeComKey('https://proxy.internal/send?key=xyz&foo=1'), 'xyz');
  assert.equal(extractWeComKey('abc-123'), 'abc-123');
  assert.equal(extractWeComKey('  '), '');
});

test('配置解析：粘贴完整地址时自动提取 key 并沿用该地址', () => {
  const fullUrl = 'https://qyapi.weixin.qq.com/cgi-bin/webhook/send?key=abc-123';
  const config = parseWeComConfig({ key: fullUrl });
  assert.equal(config.key, 'abc-123');
  assert.equal(config.url, fullUrl);
});

test('配置解析：显式配置的 url 优先于粘贴地址', () => {
  const config = parseWeComConfig({
    key: 'https://qyapi.weixin.qq.com/cgi-bin/webhook/send?key=abc-123',
    url: 'https://proxy.internal/wecom',
  });
  assert.equal(config.url, 'https://proxy.internal/wecom');
  assert.equal(config.key, 'abc-123');
});

test('模板渲染：字段为空时整行不显示', () => {
  const rendered = renderTemplate('A{{x}}B\nC{{y}}D', { x: '1', y: '' });
  assert.equal(rendered, 'A1B');
});

test('模板渲染：未知占位符原样保留', () => {
  const rendered = renderTemplate('值 {{known}} / {{unknown}}', { known: 'x' });
  assert.equal(rendered, '值 x / {{unknown}}');
});

test('自定义模板会生效', () => {
  const content = buildWeComMarkdown(
    payload,
    undefined,
    '## {{title}}\n\n目标：{{monitor_name}}',
  );
  assert.equal(content, '## 官网主站 证书状态变更为即将过期\n\n目标：官网主站');
});

test('自定义模板中字段为空时对应行被丢弃', () => {
  const content = buildWeComMarkdown(
    { ...payload, expiresAt: null, daysRemaining: null },
    undefined,
    '到期：{{expires_at}}\n剩余：{{days_remaining}}\n标题：{{title}}',
  );
  assert.equal(content, '标题：官网主站 证书状态变更为即将过期');
});

test('空模板退回默认模板', () => {
  const content = buildWeComMarkdown(payload, undefined, '   ');
  assert.match(content, /## 官网主站 证书状态变更为即将过期/);
  assert.match(content, /\*\*剩余天数\*\*：30/);
});
