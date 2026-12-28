import { test } from 'node:test';
import assert from 'node:assert/strict';
import http from 'node:http';
import type { AddressInfo } from 'node:net';
import { buildApp } from '../app.js';
import { Db, migrate } from '../db/database.js';
import { insertChannel } from '../db/repositories.js';

/** 起一个本地 HTTP 服务，收集收到的请求 */
async function startMockServer(): Promise<{
  url: string;
  received: Array<{ url: string; body: string }>;
  close: () => Promise<void>;
}> {
  const received: Array<{ url: string; body: string }> = [];
  const server = http.createServer((request, response) => {
    let body = '';
    request.on('data', (chunk) => {
      body += String(chunk);
    });
    request.on('end', () => {
      received.push({ url: request.url ?? '', body });
      response.writeHead(200, { 'content-type': 'application/json' });
      response.end('{"ok":true}');
    });
  });

  await new Promise<void>((resolve) => server.listen(0, '127.0.0.1', resolve));
  const port = (server.address() as AddressInfo).port;

  return {
    url: `http://127.0.0.1:${port}/hook`,
    received,
    close: () => new Promise<void>((resolve) => server.close(() => resolve())),
  };
}

function createDb(): Db {
  const db = new Db(':memory:');
  migrate(db);
  return db;
}

test('POST /api/channels/test 用未保存的配置发送测试通知', async () => {
  const mock = await startMockServer();
  const db = createDb();
  const app = await buildApp(db);
  await app.ready();

  try {
    const response = await app.inject({
      method: 'POST',
      url: '/api/channels/test',
      payload: {
        type: 'webhook',
        config: { url: mock.url, method: 'POST' },
      },
    });

    assert.equal(response.statusCode, 200);
    assert.equal(response.json().ok, true);
    assert.match(response.json().message, /测试通知已发送/);

    // 回调地址确实收到了测试报文
    assert.equal(mock.received.length, 1);
    assert.match(mock.received[0]!.body, /通知渠道测试/);
    assert.match(mock.received[0]!.body, /example\.com/);

    // 关键：未保存的配置不会写入渠道表，也不会写通知日志
    assert.equal(db.all('SELECT * FROM channels').length, 0);
    assert.equal(db.all('SELECT * FROM notification_logs').length, 0);
  } finally {
    await app.close();
    db.close();
    await mock.close();
  }
});

test('POST /api/channels/test 配置不合法时返回 400', async () => {
  const db = createDb();
  const app = await buildApp(db);
  await app.ready();

  try {
    // 地址不是合法的 http/https
    const badUrl = await app.inject({
      method: 'POST',
      url: '/api/channels/test',
      payload: { type: 'webhook', config: { url: 'not-a-url' } },
    });
    assert.equal(badUrl.statusCode, 400);
    assert.match(badUrl.json().error, /测试发送失败/);

    // 企业微信缺少 key
    const missingKey = await app.inject({
      method: 'POST',
      url: '/api/channels/test',
      payload: { type: 'wecom', config: {} },
    });
    assert.equal(missingKey.statusCode, 400);
    assert.match(missingKey.json().error, /请求参数不合法/);

    // 未知渠道类型
    const badType = await app.inject({
      method: 'POST',
      url: '/api/channels/test',
      payload: { type: 'sms', config: {} },
    });
    assert.equal(badType.statusCode, 400);
  } finally {
    await app.close();
    db.close();
  }
});

test('POST /api/channels/test 回调地址不可达时给出可读错误', async () => {
  const db = createDb();
  const app = await buildApp(db);
  await app.ready();

  try {
    // 监听一个必然无响应的地址：取一个已关闭的端口
    const mock = await startMockServer();
    const deadUrl = mock.url;
    await mock.close();

    const response = await app.inject({
      method: 'POST',
      url: '/api/channels/test',
      payload: { type: 'webhook', config: { url: deadUrl } },
    });

    assert.equal(response.statusCode, 400);
    assert.match(response.json().error, /测试发送失败/);
  } finally {
    await app.close();
    db.close();
  }
});

test('已保存渠道的测试接口仍然可用，并记录推送日志', async () => {
  const mock = await startMockServer();
  const db = createDb();
  const channelId = insertChannel(db, {
    name: '测试渠道',
    type: 'webhook',
    config: JSON.stringify({ url: mock.url, method: 'POST' }),
    enabled: 1,
    min_severity: 'info',
  });
  const app = await buildApp(db);
  await app.ready();

  try {
    const response = await app.inject({
      method: 'POST',
      url: `/api/channels/${channelId}/test`,
    });

    assert.equal(response.statusCode, 200);
    assert.equal(mock.received.length, 1);

    // 已保存渠道的测试会写通知日志
    const logs = db.all<{ status: string }>('SELECT status FROM notification_logs');
    assert.equal(logs.length, 1);
    assert.equal(logs[0]!.status, 'sent');
  } finally {
    await app.close();
    db.close();
    await mock.close();
  }
});

test('PATCH 渠道时脱敏的密钥沿用库中原值，不会被抹成 ***', async () => {
  const db = createDb();
  const channelId = insertChannel(db, {
    name: '运维机器人',
    type: 'wecom',
    config: JSON.stringify({
      key: 'REAL_SECRET_KEY_12345',
      msgtype: 'markdown',
      template: '## {{title}}',
    }),
    enabled: 1,
    min_severity: 'info',
  });
  const app = await buildApp(db);
  await app.ready();

  try {
    // GET 拿到的配置里 key 已被脱敏
    const list = await app.inject({ method: 'GET', url: '/api/channels' });
    const masked = list.json().items[0].config;
    assert.equal(masked.key, '***');

    // 按最自然的流程：GET 预填 → 原样 PATCH 回去，只改个名字
    const patched = await app.inject({
      method: 'PATCH',
      url: `/api/channels/${channelId}`,
      payload: { name: '改个名字', config: masked },
    });
    assert.equal(patched.statusCode, 200);

    // 真实密钥必须还在
    const stored = db.all<{ config: string }>('SELECT config FROM channels')[0]!.config;
    const parsed = JSON.parse(stored) as { key: string; msgtype: string; template: string };
    assert.equal(parsed.key, 'REAL_SECRET_KEY_12345');
    assert.equal(parsed.msgtype, 'markdown');
    assert.equal(parsed.template, '## {{title}}');
  } finally {
    await app.close();
    db.close();
  }
});

test('PATCH 渠道时传入新密钥会覆盖旧值', async () => {
  const db = createDb();
  const channelId = insertChannel(db, {
    name: '运维机器人',
    type: 'wecom',
    config: JSON.stringify({ key: 'OLD_KEY', msgtype: 'markdown' }),
    enabled: 1,
    min_severity: 'info',
  });
  const app = await buildApp(db);
  await app.ready();

  try {
    await app.inject({
      method: 'PATCH',
      url: `/api/channels/${channelId}`,
      payload: { config: { key: 'NEW_KEY', msgtype: 'markdown' } },
    });

    const stored = db.all<{ config: string }>('SELECT config FROM channels')[0]!.config;
    assert.equal((JSON.parse(stored) as { key: string }).key, 'NEW_KEY');
  } finally {
    await app.close();
    db.close();
  }
});

test('PATCH 更换渠道类型时不会带上旧类型的配置', async () => {
  const db = createDb();
  const channelId = insertChannel(db, {
    name: '邮件渠道',
    type: 'email',
    config: JSON.stringify({
      host: 'smtp.example.com',
      port: 465,
      secure: true,
      from: 'a@b.c',
      to: ['d@e.f'],
      pass: 'SMTP_PASSWORD',
    }),
    enabled: 1,
    min_severity: 'info',
  });
  const app = await buildApp(db);
  await app.ready();

  try {
    await app.inject({
      method: 'PATCH',
      url: `/api/channels/${channelId}`,
      payload: {
        type: 'webhook',
        config: { url: 'https://example.com/hook', method: 'POST' },
      },
    });

    const stored = JSON.parse(
      db.all<{ config: string }>('SELECT config FROM channels')[0]!.config,
    ) as Record<string, unknown>;
    assert.equal(stored.url, 'https://example.com/hook');
    assert.equal('host' in stored, false);
    assert.equal('pass' in stored, false);
  } finally {
    await app.close();
    db.close();
  }
});

test('PATCH 渠道时只改名字不会动到配置', async () => {
  const db = createDb();
  const channelId = insertChannel(db, {
    name: '旧名字',
    type: 'webhook',
    config: JSON.stringify({ url: 'https://example.com/hook', method: 'POST', secret: 'S' }),
    enabled: 1,
    min_severity: 'info',
  });
  const app = await buildApp(db);
  await app.ready();

  try {
    await app.inject({
      method: 'PATCH',
      url: `/api/channels/${channelId}`,
      payload: { name: '新名字' },
    });

    const stored = JSON.parse(
      db.all<{ config: string }>('SELECT config FROM channels')[0]!.config,
    ) as Record<string, unknown>;
    assert.equal(stored.url, 'https://example.com/hook');
    assert.equal(stored.secret, 'S');
  } finally {
    await app.close();
    db.close();
  }
});

/* --------------------------------- 导出 / 导入 --------------------------------- */

function seedChannels(db: Db): void {
  insertChannel(db, {
    name: '运维邮箱',
    type: 'email',
    config: JSON.stringify({
      host: 'smtp.example.com',
      port: 465,
      secure: true,
      from: 'cert@example.com',
      to: ['ops@example.com'],
      pass: 'SMTP_PASSWORD',
    }),
    enabled: 1,
    min_severity: 'warning',
  });
  insertChannel(db, {
    name: '群机器人',
    type: 'wecom',
    config: JSON.stringify({ key: 'REAL_KEY_123', msgtype: 'markdown' }),
    enabled: 0,
    min_severity: 'critical',
  });
}

test('GET /api/channels/export 默认剔除敏感字段', async () => {
  const db = createDb();
  seedChannels(db);
  const app = await buildApp(db);
  await app.ready();

  try {
    const response = await app.inject({ method: 'GET', url: '/api/channels/export' });
    assert.equal(response.statusCode, 200);

    const payload = response.json();
    assert.equal(payload.kind, 'cert-monitor/channels');
    assert.equal(payload.version, 1);
    assert.ok(typeof payload.exportedAt === 'string');
    assert.equal(payload.channels.length, 2);

    const email = payload.channels.find((c: { name: string }) => c.name === '运维邮箱');
    const wecom = payload.channels.find((c: { name: string }) => c.name === '群机器人');

    // 非敏感字段照常导出
    assert.equal(email.config.host, 'smtp.example.com');
    assert.deepEqual(email.config.to, ['ops@example.com']);
    assert.equal(email.enabled, true);
    assert.equal(email.min_severity, 'warning');

    // 敏感字段必须整个消失，而不是变成 ***
    assert.equal('pass' in email.config, false);
    assert.equal('key' in wecom.config, false);
    assert.equal(wecom.config.msgtype, 'markdown');
    assert.equal(wecom.enabled, false);
  } finally {
    await app.close();
    db.close();
  }
});

test('GET /api/channels/export?includeSecrets=true 带出真实密钥', async () => {
  const db = createDb();
  seedChannels(db);
  const app = await buildApp(db);
  await app.ready();

  try {
    const response = await app.inject({
      method: 'GET',
      url: '/api/channels/export?includeSecrets=true',
    });
    assert.equal(response.statusCode, 200);

    const payload = response.json();
    const email = payload.channels.find((c: { name: string }) => c.name === '运维邮箱');
    const wecom = payload.channels.find((c: { name: string }) => c.name === '群机器人');
    assert.equal(email.config.pass, 'SMTP_PASSWORD');
    assert.equal(wecom.config.key, 'REAL_KEY_123');
  } finally {
    await app.close();
    db.close();
  }
});

test('POST /api/channels/import 合并模式：同名覆盖、不同名新增', async () => {
  const db = createDb();
  seedChannels(db);
  const app = await buildApp(db);
  await app.ready();

  try {
    const response = await app.inject({
      method: 'POST',
      url: '/api/channels/import',
      payload: {
        mode: 'merge',
        channels: [
          {
            name: '运维邮箱',
            type: 'email',
            config: {
              host: 'smtp.new.example.com',
              port: 465,
              secure: true,
              from: 'cert@example.com',
              to: ['ops@example.com'],
              pass: 'NEW_PASSWORD',
            },
            enabled: true,
            min_severity: 'info',
          },
          {
            name: '新的 Webhook',
            type: 'webhook',
            config: { url: 'https://example.com/hook', method: 'POST' },
            enabled: true,
            min_severity: 'warning',
          },
        ],
      },
    });

    assert.equal(response.statusCode, 200);
    assert.equal(response.json().created, 1);
    assert.equal(response.json().updated, 1);
    assert.equal(response.json().removed, 0);

    const all = db.all<{ name: string; config: string; min_severity: string }>(
      'SELECT name, config, min_severity FROM channels',
    );
    assert.equal(all.length, 3);

    const email = all.find((c) => c.name === '运维邮箱')!;
    const config = JSON.parse(email.config) as Record<string, unknown>;
    assert.equal(config.host, 'smtp.new.example.com');
    assert.equal(config.pass, 'NEW_PASSWORD');
    assert.equal(email.min_severity, 'info');
  } finally {
    await app.close();
    db.close();
  }
});

test('POST /api/channels/import 覆盖模式：先清空再写入', async () => {
  const db = createDb();
  seedChannels(db);
  const app = await buildApp(db);
  await app.ready();

  try {
    const response = await app.inject({
      method: 'POST',
      url: '/api/channels/import',
      payload: {
        mode: 'replace',
        channels: [
          {
            name: '只剩这一个',
            type: 'webhook',
            config: { url: 'https://example.com/hook', method: 'PUT' },
            enabled: true,
            min_severity: 'info',
          },
        ],
      },
    });

    assert.equal(response.statusCode, 200);
    assert.equal(response.json().created, 1);
    assert.equal(response.json().removed, 2);

    const all = db.all<{ name: string }>('SELECT name FROM channels');
    assert.equal(all.length, 1);
    assert.equal(all[0]!.name, '只剩这一个');
  } finally {
    await app.close();
    db.close();
  }
});

test('POST /api/channels/import 遇到脱敏占位符直接拒绝', async () => {
  const db = createDb();
  const app = await buildApp(db);
  await app.ready();

  try {
    const response = await app.inject({
      method: 'POST',
      url: '/api/channels/import',
      payload: {
        channels: [
          {
            name: '群机器人',
            type: 'wecom',
            config: { key: '***', msgtype: 'markdown' },
            enabled: true,
            min_severity: 'info',
          },
        ],
      },
    });

    assert.equal(response.statusCode, 400);
    assert.match(response.json().error, /脱敏占位符/);
    assert.equal(db.all('SELECT * FROM channels').length, 0);
  } finally {
    await app.close();
    db.close();
  }
});

test('POST /api/channels/import 任一条不合法就整体不落库', async () => {
  const db = createDb();
  seedChannels(db);
  const app = await buildApp(db);
  await app.ready();

  try {
    const response = await app.inject({
      method: 'POST',
      url: '/api/channels/import',
      payload: {
        channels: [
          {
            name: '合法的一条',
            type: 'webhook',
            config: { url: 'https://example.com/hook', method: 'POST' },
            enabled: true,
            min_severity: 'info',
          },
          {
            name: '不合法的一条',
            type: 'email',
            config: { host: '', from: '', to: [] },
            enabled: true,
            min_severity: 'info',
          },
        ],
      },
    });

    assert.equal(response.statusCode, 400);
    assert.match(response.json().error, /第 2 条/);

    // 原子性：第一条也不能被写进去
    const all = db.all<{ name: string }>('SELECT name FROM channels');
    assert.equal(all.length, 2);
    assert.equal(
      all.some((c) => c.name === '合法的一条'),
      false,
    );
  } finally {
    await app.close();
    db.close();
  }
});

test('导出的内容能原样导入回去（往返一致）', async () => {
  const db = createDb();
  seedChannels(db);
  const app = await buildApp(db);
  await app.ready();

  try {
    const exported = await app.inject({
      method: 'GET',
      url: '/api/channels/export?includeSecrets=true',
    });
    const payload = exported.json();

    const imported = await app.inject({
      method: 'POST',
      url: '/api/channels/import',
      payload: { mode: 'merge', channels: payload.channels },
    });

    assert.equal(imported.statusCode, 200);
    assert.equal(imported.json().updated, 2);
    assert.equal(imported.json().created, 0);

    const stored = db.all<{ name: string; config: string }>('SELECT name, config FROM channels');
    assert.equal(stored.length, 2);

    const wecom = stored.find((c) => c.name === '群机器人')!;
    const config = JSON.parse(wecom.config) as Record<string, unknown>;
    assert.equal(config.key, 'REAL_KEY_123');
  } finally {
    await app.close();
    db.close();
  }
});
