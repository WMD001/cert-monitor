/**
 * 企业微信消息模板相关常量。
 * 与后端 server/internal/notifier/wecom.go 保持一致；后端在模板为空时会退回自己的默认模板。
 */
export const WECOM_DEFAULT_TEMPLATE = [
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

export interface WeComPlaceholder {
  name: string;
  desc: string;
}

export const WECOM_PLACEHOLDERS: WeComPlaceholder[] = [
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
];
