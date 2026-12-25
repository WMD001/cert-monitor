export const MONITOR_STATUSES = [
  'healthy',
  'expiring_soon',
  'expired',
  'untrusted_chain',
  'hostname_mismatch',
  'unreachable',
] as const;

export type MonitorStatus = (typeof MONITOR_STATUSES)[number];

export const SEVERITIES = ['info', 'warning', 'critical'] as const;

export type Severity = (typeof SEVERITIES)[number];

export const EVENT_TYPES = [
  'status_changed',
  'expiry_threshold',
  'certificate_renewed',
  'recovered',
  'monitor_created',
  'monitor_updated',
  'monitor_deleted',
] as const;

export type EventType = (typeof EVENT_TYPES)[number];

export const CHANNEL_TYPES = ['email', 'webhook', 'wecom'] as const;

export type ChannelType = (typeof CHANNEL_TYPES)[number];

export const SEVERITY_RANK: Record<Severity, number> = {
  info: 0,
  warning: 1,
  critical: 2,
};

/** 状态在 UI 与告警文案中的中文标签 */
export const STATUS_LABELS: Record<MonitorStatus, string> = {
  healthy: '正常',
  expiring_soon: '即将过期',
  expired: '已过期',
  untrusted_chain: '证书链不受信',
  hostname_mismatch: '域名不匹配',
  unreachable: '无法连接',
};

export const SEVERITY_LABELS: Record<Severity, string> = {
  info: '提示',
  warning: '警告',
  critical: '严重',
};

export interface Monitor {
  id: number;
  name: string;
  host: string;
  port: number;
  sni: string | null;
  resolve_ip: string | null;
  check_type: 'tls';
  frequency_minutes: number;
  threshold_days: number | null;
  enabled: number;
  current_status: MonitorStatus | null;
  current_severity: Severity | null;
  current_tier: number | null;
  current_expires_at: string | null;
  days_remaining: number | null;
  fingerprint256: string | null;
  last_checked_at: string | null;
  next_check_at: string | null;
  last_error: string | null;
  created_at: string;
  updated_at: string;
}

export interface CertificateRecord {
  id: number;
  monitor_id: number;
  fingerprint256: string;
  subject: string | null;
  issuer: string | null;
  serial_number: string | null;
  san: string | null;
  valid_from: string | null;
  valid_to: string | null;
  days_remaining: number | null;
  key_algorithm: string | null;
  key_size: number | null;
  signature_algorithm: string | null;
  protocol: string | null;
  chain_length: number | null;
  self_signed: number | null;
  chain_trusted: number | null;
  hostname_matches: number | null;
  status: MonitorStatus | null;
  severity: Severity | null;
  error: string | null;
  fetched_at: string;
}

export interface EventRecord {
  id: number;
  monitor_id: number;
  type: EventType;
  from_status: MonitorStatus | null;
  to_status: MonitorStatus | null;
  severity: Severity;
  title: string;
  message: string | null;
  fingerprint256: string | null;
  expires_at: string | null;
  days_remaining: number | null;
  acknowledged_at: string | null;
  notified_at: string | null;
  created_at: string;
}

export interface ChannelRecord {
  id: number;
  name: string;
  type: ChannelType;
  config: string;
  enabled: number;
  min_severity: Severity;
  created_at: string;
  updated_at: string;
}

export interface NotificationLog {
  id: number;
  channel_id: number;
  event_id: number;
  status: 'sent' | 'failed';
  error: string | null;
  created_at: string;
}
