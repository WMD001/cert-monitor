import { test } from 'node:test';
import assert from 'node:assert/strict';
import { buildChannelConfig, emptyForm, formForType, type ChannelForm } from './channelForm.js';

function formWith(patch: Partial<ChannelForm>): ChannelForm {
  return { ...emptyForm, ...patch };
}

test('切换渠道类型会清空上一类型的专属字段', () => {
  // 填好一个 Webhook 渠道
  const webhook = formWith({
    type: 'webhook',
    url: 'http://127.0.0.1:3199/hook',
    method: 'PUT',
    secret: 's3cret',
  });

  // 切到企业微信：地址、密钥、方法都不能残留
  const wecom = formForType('wecom', webhook);
  assert.equal(wecom.url, '');
  assert.equal(wecom.secret, '');
  assert.equal(wecom.method, 'POST');
  assert.equal(wecom.key, '');

  // 切到邮件：SMTP 字段不能残留
  const email = formForType('email', wecom);
  assert.equal(email.host, '');
  assert.equal(email.from, '');
  assert.equal(email.to, '');
  assert.equal(email.pass, '');
  assert.equal(email.port, '465');
  assert.equal(email.secure, true);
});

test('切换渠道类型保留与类型无关的字段', () => {
  const previous = formWith({
    name: '运维通知',
    enabled: false,
    min_severity: 'critical',
    url: 'http://127.0.0.1:3199/hook',
  });

  const next = formForType('wecom', previous);
  assert.equal(next.name, '运维通知');
  assert.equal(next.enabled, false);
  assert.equal(next.min_severity, 'critical');
  assert.equal(next.type, 'wecom');
});

test('切到企业微信时自动带上默认 Markdown 模板', () => {
  const next = formForType('wecom', formWith({ type: 'webhook' }));
  assert.equal(next.msgtype, 'markdown');
  assert.match(next.template, /\{\{title\}\}/);
});

test('切换类型后残留字段不会混进配置里', () => {
  // 先填 Webhook 地址，再切成企业微信：
  // 残留的地址不能被当成企业微信的「自定义回调地址」发出去
  const webhook = formWith({ type: 'webhook', url: 'http://127.0.0.1:3199/hook' });
  const wecom = formForType('wecom', webhook);
  wecom.key = 'https://qyapi.weixin.qq.com/cgi-bin/webhook/send?key=abc';

  const result = buildChannelConfig(wecom);
  assert.equal(result.ok, true);
  assert.equal(result.ok && 'url' in result.config, false);
  assert.equal(result.ok && result.config.key, 'https://qyapi.weixin.qq.com/cgi-bin/webhook/send?key=abc');
});

test('Webhook 配置缺少地址时报错', () => {
  const result = buildChannelConfig(formWith({ type: 'webhook' }));
  assert.equal(result.ok, false);
  assert.match(result.ok ? '' : result.error, /回调地址/);
});

test('Webhook 配置带出地址、方法与签名密钥', () => {
  const result = buildChannelConfig(
    formWith({ type: 'webhook', url: ' https://example.com/hook ', method: 'PUT', secret: 'k' }),
  );
  assert.equal(result.ok, true);
  assert.equal(result.ok && result.config.url, 'https://example.com/hook');
  assert.equal(result.ok && result.config.method, 'PUT');
  assert.equal(result.ok && result.config.secret, 'k');
});

test('Webhook 不填签名密钥时不带该字段', () => {
  const result = buildChannelConfig(formWith({ type: 'webhook', url: 'https://example.com/hook' }));
  assert.equal(result.ok, true);
  assert.equal(result.ok && 'secret' in result.config, false);
});

test('企业微信缺少机器人地址时报错', () => {
  const result = buildChannelConfig(formWith({ type: 'wecom' }));
  assert.equal(result.ok, false);
  assert.match(result.ok ? '' : result.error, /机器人/);
});

test('企业微信纯文本消息不带模板', () => {
  const result = buildChannelConfig(
    formWith({ type: 'wecom', key: 'abc', msgtype: 'text', template: '## {{title}}' }),
  );
  assert.equal(result.ok, true);
  assert.equal(result.ok && result.config.msgtype, 'text');
  assert.equal(result.ok && 'template' in result.config, false);
});

test('企业微信 Markdown 消息带模板', () => {
  const result = buildChannelConfig(
    formWith({ type: 'wecom', key: 'abc', msgtype: 'markdown', template: '## {{title}}' }),
  );
  assert.equal(result.ok, true);
  assert.equal(result.ok && result.config.template, '## {{title}}');
});

test('邮件配置缺少主机、发件人或收件人时报错', () => {
  const missingHost = buildChannelConfig(formWith({ type: 'email', from: 'a@b.c', to: 'd@e.f' }));
  assert.equal(missingHost.ok, false);

  const missingFrom = buildChannelConfig(formWith({ type: 'email', host: 'smtp.x', to: 'd@e.f' }));
  assert.equal(missingFrom.ok, false);

  const missingTo = buildChannelConfig(formWith({ type: 'email', host: 'smtp.x', from: 'a@b.c' }));
  assert.equal(missingTo.ok, false);
});

test('邮件收件人按逗号、分号与空白拆分', () => {
  const result = buildChannelConfig(
    formWith({ type: 'email', host: 'smtp.x', from: 'a@b.c', to: 'x@y.z, w@u.v; q@r.s' }),
  );
  assert.equal(result.ok, true);
  assert.deepEqual(result.ok && result.config.to, ['x@y.z', 'w@u.v', 'q@r.s']);
});

test('邮件不填用户名与密码时不带这两个字段', () => {
  const result = buildChannelConfig(
    formWith({ type: 'email', host: 'smtp.x', from: 'a@b.c', to: 'd@e.f' }),
  );
  assert.equal(result.ok, true);
  assert.equal(result.ok && 'user' in result.config, false);
  assert.equal(result.ok && 'pass' in result.config, false);
});

test('邮件端口为空或超出范围时给出中文提示', () => {
  const empty = buildChannelConfig(
    formWith({ type: 'email', host: 'smtp.x', from: 'a@b.c', to: 'd@e.f', port: '' }),
  );
  assert.equal(empty.ok, false);
  assert.match(empty.ok ? '' : empty.error, /端口不能为空/);

  const tooBig = buildChannelConfig(
    formWith({ type: 'email', host: 'smtp.x', from: 'a@b.c', to: 'd@e.f', port: '70000' }),
  );
  assert.equal(tooBig.ok, false);
  assert.match(tooBig.ok ? '' : tooBig.error, /1 到 65535/);
});
