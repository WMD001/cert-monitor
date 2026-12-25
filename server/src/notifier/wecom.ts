import { STATUS_LABELS, type Severity } from '../domain/types.js';
import { formatLocalDateTime } from '../lib/datetime.js';
import type { NotificationPayload } from './types.js';

export interface WeComConfig {
  /** 群机器人 key */
  key: string;
  /** 完整回调地址，走企业内部代理时使用 */
  url?: string;
  /** 消息类型，默认 markdown */
  msgtype?: 'text' | 'markdown';
  /** 自定义 Markdown 模板，留空使用默认模板 */
  template?: string;
}

const DEFAULT_ENDPOINT = 'https://qyapi.weixin.qq.com/cgi-bin/webhook/send';

/** 企业微信常见错误码，便于直接看出问题原因 */
const ERROR_HINTS: Record<number, string> = {
  40001: '密钥不正确，请检查机器人 key',
  40007: '无效的 webhook key',
  41001: '缺少 access_token',
  45009: '接口调用超过限制（每个机器人每分钟 20 条）',
  45011: 'API 调用太频繁，请稍后再试',
  93000: '无效的 webhook url，请确认 key 是否填错',
};

const SEVERITY_TEXT: Record<Severity, string> = {
  info: '提示',
  warning: '警告',
  critical: '严重',
};

/** 企业微信 markdown 支持的字体颜色只有 info / comment / warn */
const SEVERITY_COLOR: Record<Severity, string> = {
  info: 'info',
  warning: 'warn',
  critical: 'warn',
};

/**
 * 默认的 Markdown 消息模板。
 * 占位符语法 {{name}}，字段为空时该行整体不显示。
 */
export const DEFAULT_WECOM_TEMPLATE = [
  '## {{title}}',
  '',
  '> **监控目标**：{{monitor_name}}',
  '> **地址**：{{host}}:{{port}}',
  '> **状态**：<font color="{{status_color}}">{{status}} · {{severity}}</font>',
  '> **到期时间**：{{expires_at}}',
  '> **剩余天数**：{{days_remaining}}',
  '> **证书指纹**：{{fingerprint}}',
  '> **发生时间**：{{occurred_at}}',
  '',
  '{{message}}',
  '',
  '[查看监控详情]({{link}})',
].join('\n');

/** 模板中可用的占位符 */
export const WECOM_PLACEHOLDERS = [
  { name: 'title', desc: '事件标题' },
  { name: 'monitor_name', desc: '监控名称' },
  { name: 'host', desc: '域名或 IP' },
  { name: 'port', desc: '端口' },
  { name: 'status', desc: '状态（中文）' },
  { name: 'status_raw', desc: '状态（英文标识）' },
  { name: 'severity', desc: '严重级别（中文）' },
  { name: 'severity_raw', desc: '严重级别（英文标识）' },
  { name: 'status_color', desc: '企业微信字体颜色' },
  { name: 'expires_at', desc: '证书到期时间' },
  { name: 'days_remaining', desc: '剩余天数' },
  { name: 'fingerprint', desc: '证书指纹' },
  { name: 'occurred_at', desc: '事件发生时间' },
  { name: 'message', desc: '检测结论' },
  { name: 'link', desc: '监控详情页链接' },
] as const;

const PLACEHOLDER_PATTERN = /\{\{\s*([a-z_]+)\s*\}\}/g;

/**
 * 从用户粘贴的内容里取出机器人 key。
 * 支持三种写法：
 * - 完整地址 https://qyapi.weixin.qq.com/cgi-bin/webhook/send?key=xxxx
 * - 带查询串的任意地址 ?key=xxxx
 * - 纯 key xxxx
 */
export function extractWeComKey(input: string): string {
  const value = input.trim();
  if (!value) return '';
  const matched = value.match(/[?&]key=([^&#\s]+)/);
  if (matched?.[1]) return matched[1];
  return value;
}

export function parseWeComConfig(raw: unknown): WeComConfig {
  const config = (raw ?? {}) as Partial<WeComConfig>;
  const pasted = typeof config.key === 'string' ? config.key.trim() : '';
  const configuredUrl = typeof config.url === 'string' ? config.url.trim() : '';
  const template = typeof config.template === 'string' ? config.template : '';

  const key = extractWeComKey(pasted);
  // 粘贴的是完整地址时，直接沿用该地址作为回调地址
  const url = configuredUrl || (pasted.startsWith('http') ? pasted : '');

  if (!key) {
    throw new Error('企业微信配置不完整：需要机器人 webhook 地址或 key');
  }

  return {
    key,
    ...(url ? { url } : {}),
    msgtype: config.msgtype === 'text' ? 'text' : 'markdown',
    ...(template.trim() ? { template } : {}),
  };
}

/** 面板详情页地址；未配置 BASE_URL 时为空 */
function detailUrl(payload: NotificationPayload, baseUrl?: string): string {
  const root = baseUrl?.trim();
  if (!root) return '';
  return `${root.replace(/\/+$/, '')}/monitors/${payload.monitorId}`;
}

function buildValues(
  payload: NotificationPayload,
  baseUrl?: string,
): Record<string, string> {
  return {
    title: payload.title,
    monitor_name: payload.monitorName,
    host: payload.host,
    port: String(payload.port),
    status: STATUS_LABELS[payload.status],
    status_raw: payload.status,
    severity: SEVERITY_TEXT[payload.severity],
    severity_raw: payload.severity,
    status_color: SEVERITY_COLOR[payload.severity],
    expires_at: payload.expiresAt ? formatLocalDateTime(payload.expiresAt) : '',
    days_remaining:
      payload.daysRemaining === null ? '' : String(payload.daysRemaining),
    fingerprint: payload.fingerprint256 ?? '',
    occurred_at: formatLocalDateTime(payload.occurredAt),
    message: payload.message ?? '',
    link: detailUrl(payload, baseUrl),
  };
}

/**
 * 渲染模板。
 *
 * 规则：某一行的占位符取到空值时，整行不显示。
 * 这样 `> **到期时间**：{{expires_at}}` 在证书没有到期时间时会自然消失，
 * 而不是留下一行空标签。未知占位符原样保留，避免拼错时静默丢内容。
 */
export function renderTemplate(
  template: string,
  values: Record<string, string>,
): string {
  const output: string[] = [];

  for (const line of template.split('\n')) {
    let dropLine = false;
    const rendered = line.replace(PLACEHOLDER_PATTERN, (match, name: string) => {
      if (!(name in values)) return match;
      const value = values[name] ?? '';
      if (value === '') dropLine = true;
      return value;
    });
    if (dropLine) continue;
    output.push(rendered);
  }

  return output.join('\n').trim();
}

export function buildWeComMarkdown(
  payload: NotificationPayload,
  baseUrl?: string,
  template?: string,
): string {
  const source = template?.trim() ? template : DEFAULT_WECOM_TEMPLATE;
  return renderTemplate(source, buildValues(payload, baseUrl));
}

export function buildWeComText(payload: NotificationPayload, baseUrl?: string): string {
  const values = buildValues(payload, baseUrl);
  const lines: string[] = [
    payload.title,
    '',
    `监控目标：${payload.monitorName} (${payload.host}:${payload.port})`,
    `状态：${values.status} · ${values.severity}`,
  ];

  if (values.expires_at) lines.push(`到期时间：${values.expires_at}`);
  if (values.days_remaining) lines.push(`剩余天数：${values.days_remaining}`);
  if (values.fingerprint) lines.push(`证书指纹：${values.fingerprint}`);
  lines.push(`发生时间：${values.occurred_at}`);

  if (payload.message) lines.push('', payload.message);
  if (values.link) lines.push('', values.link);

  return lines.join('\n');
}

/**
 * 推送到企业微信群机器人。
 *
 * 关键点：企业微信在业务失败时同样返回 HTTP 200，错误信息在响应体的 errcode 里。
 * 只判断 HTTP 状态码会把失败当成功，所以这里必须解析 errcode。
 */
export async function sendWeCom(
  config: WeComConfig,
  payload: NotificationPayload,
  baseUrl?: string,
): Promise<void> {
  const endpoint = config.url ?? `${DEFAULT_ENDPOINT}?key=${encodeURIComponent(config.key)}`;
  const useText = config.msgtype === 'text';

  const body = useText
    ? { msgtype: 'text', text: { content: buildWeComText(payload, baseUrl) } }
    : {
        msgtype: 'markdown',
        markdown: { content: buildWeComMarkdown(payload, baseUrl, config.template) },
      };

  const response = await fetch(endpoint, {
    method: 'POST',
    headers: { 'content-type': 'application/json' },
    body: JSON.stringify(body),
    signal: AbortSignal.timeout(10_000),
  });

  if (!response.ok) {
    const detail = await response.text().catch(() => '');
    throw new Error(
      `企业微信返回 HTTP ${response.status}${detail ? `：${detail.slice(0, 200)}` : ''}`,
    );
  }

  let result: { errcode?: number; errmsg?: string } | null = null;
  try {
    result = (await response.json()) as { errcode?: number; errmsg?: string };
  } catch {
    throw new Error('企业微信返回了无法解析的响应体');
  }

  if (typeof result.errcode === 'number' && result.errcode !== 0) {
    const hint = ERROR_HINTS[result.errcode];
    throw new Error(
      `企业微信返回错误 ${result.errcode}：${result.errmsg ?? '未知错误'}` +
        `${hint ? `（${hint}）` : ''}`,
    );
  }
}
