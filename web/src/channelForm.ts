import { WECOM_DEFAULT_TEMPLATE } from './constants.js';
import type { Severity } from './types.js';
import { parseNumberField, RANGES } from './validation.js';

/**
 * 通知渠道表单。
 *
 * 表单里塞了所有渠道类型的字段（邮件的 SMTP 主机、Webhook 的地址、企业微信的 key……），
 * 界面上按类型只显示其中一部分。类型专属的字段在切换类型时必须清空，
 * 否则上一个类型残留的值会被当作当前类型的配置提交出去。
 */
export interface ChannelForm {
  name: string;
  type: 'email' | 'webhook' | 'wecom';
  enabled: boolean;
  min_severity: Severity;
  host: string;
  /** SMTP 端口，用字符串存，输入框才清得空 */
  port: string;
  secure: boolean;
  user: string;
  pass: string;
  from: string;
  to: string;
  url: string;
  method: 'POST' | 'PUT';
  secret: string;
  key: string;
  msgtype: 'markdown' | 'text';
  template: string;
}

export const emptyForm: ChannelForm = {
  name: '',
  type: 'email',
  enabled: true,
  min_severity: 'warning',
  host: '',
  port: '465',
  secure: true,
  user: '',
  pass: '',
  from: '',
  to: '',
  url: '',
  method: 'POST',
  secret: '',
  key: '',
  msgtype: 'markdown',
  template: '',
};

/**
 * 切换渠道类型时生成新表单。
 *
 * 保留与类型无关的字段（名称、启用、最低级别），其余字段一律回到默认值。
 * 特别注意 `url`：Webhook 把它当回调地址，企业微信把它当「自定义回调地址」，
 * 两者语义不同，跨类型残留会造成通知发到错误的地方。
 */
export function formForType(type: ChannelForm['type'], previous: ChannelForm): ChannelForm {
  const next: ChannelForm = {
    ...emptyForm,
    name: previous.name,
    type,
    enabled: previous.enabled,
    min_severity: previous.min_severity,
  };

  if (type === 'wecom') {
    // 选到企业微信且用 Markdown 时，直接给一份默认模板，省得手写
    next.msgtype = 'markdown';
    next.template = WECOM_DEFAULT_TEMPLATE;
  }

  return next;
}

export type ChannelConfigResult =
  | { ok: true; config: Record<string, unknown> }
  | { ok: false; error: string };

/**
 * 按渠道类型整理出要提交的配置对象。
 *
 * 校验不通过时给出可读的提示。保存与测试共用同一套规则，
 * 保证「测通了」和「保存的」是同一份配置。
 */
export function buildChannelConfig(form: ChannelForm): ChannelConfigResult {
  if (form.type === 'email') {
    if (!form.host.trim() || !form.from.trim() || !form.to.trim()) {
      return { ok: false, error: '邮件渠道需要填写 SMTP 主机、发件人与收件人' };
    }
    const port = parseNumberField(form.port, RANGES.channelPort);
    if (!port.ok) {
      return { ok: false, error: port.error };
    }
    const recipients = form.to
      .split(/[,;，；\s]+/)
      .map((item) => item.trim())
      .filter(Boolean);
    const config: Record<string, unknown> = {
      host: form.host.trim(),
      port: port.value,
      secure: form.secure,
      from: form.from.trim(),
      to: recipients,
    };
    if (form.user.trim()) config.user = form.user.trim();
    if (form.pass) config.pass = form.pass;
    return { ok: true, config };
  }

  if (form.type === 'wecom') {
    if (!form.key.trim()) {
      return { ok: false, error: '企业微信渠道需要填写机器人 webhook 地址' };
    }
    const config: Record<string, unknown> = { key: form.key.trim(), msgtype: form.msgtype };
    if (form.url.trim()) config.url = form.url.trim();
    if (form.msgtype === 'markdown' && form.template.trim()) {
      config.template = form.template;
    }
    return { ok: true, config };
  }

  if (!form.url.trim()) {
    return { ok: false, error: 'Webhook 需要填写回调地址' };
  }
  const config: Record<string, unknown> = { url: form.url.trim(), method: form.method };
  if (form.secret) config.secret = form.secret;
  return { ok: true, config };
}
