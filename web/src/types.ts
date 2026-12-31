export type CheckType = 'tls' | 'manual';

export type MonitorStatus =
  | 'healthy'
  | 'expiring_soon'
  | 'expired'
  | 'untrusted_chain'
  | 'hostname_mismatch'
  | 'unreachable';

export type Severity = 'info' | 'warning' | 'critical';

export type EventType =
  | 'status_changed'
  | 'expiry_threshold'
  | 'certificate_renewed'
  | 'recovered'
  | 'monitor_created'
  | 'monitor_updated'
  | 'monitor_deleted';

export interface Monitor {
  id: number;
  name: string;
  host: string;
  port: number;
  sni: string | null;
  resolve_ip: string | null;
  check_type: CheckType;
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
  manual_expires_at: string | null;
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
  chain: string | null;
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
  monitor_name?: string;
  monitor_host?: string;
  monitor_port?: number;
}

export interface Channel {
  id: number;
  name: string;
  type: 'email' | 'webhook' | 'wecom';
  config: Record<string, unknown>;
  enabled: number;
  min_severity: Severity;
  created_at: string;
  updated_at: string;
}

export interface CheckOutcome {
  monitorId: number;
  status: MonitorStatus;
  severity: Severity;
  daysRemaining: number | null;
  tier: number | null;
  issues: string[];
  error: string | null;
  fingerprint256: string | null;
  expiresAt: string | null;
  eventId: number | null;
  notification: { sent: number; failed: number } | null;
}

export interface CheckJobItem {
  monitorId: number;
  name: string;
  host: string;
  port: number;
  done: boolean;
  status: MonitorStatus | null;
  error: string | null;
}

/** 批量检测任务（异步执行，前端按 id 轮询进度） */
export interface CheckJob {
  id: string;
  total: number;
  done: number;
  succeeded: number;
  failed: number;
  running: boolean;
  startedAt: string;
  finishedAt: string | null;
  items: CheckJobItem[];
}

export interface DashboardSummary {
  totals: {
    monitors: number;
    enabled: number;
    healthy: number;
    unchecked: number;
    unacknowledgedEvents: number;
  };
  counts: Record<string, number>;
  attention: Monitor[];
  expiringSoon: Monitor[];
  recentEvents: EventRecord[];
}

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

export const EVENT_TYPE_LABELS: Record<EventType, string> = {
  status_changed: '状态变更',
  expiry_threshold: '到期预警',
  certificate_renewed: '证书更新',
  recovered: '已恢复',
  monitor_created: '新增监控',
  monitor_updated: '修改监控',
  monitor_deleted: '删除监控',
};
