import type { Db } from './database.js';
import type {
  CertificateRecord,
  ChannelRecord,
  EventRecord,
  Monitor,
  MonitorStatus,
  Severity,
} from '../domain/types.js';

const nowIso = (): string => new Date().toISOString();

/* ---------------------------------- monitors ---------------------------------- */

export interface MonitorInput {
  name: string;
  host: string;
  port: number;
  sni: string | null;
  resolve_ip: string | null;
  check_type: 'tls';
  frequency_minutes: number;
  threshold_days: number | null;
  enabled: number;
  next_check_at: string | null;
}

export function listMonitors(db: Db): Monitor[] {
  return db.all<Monitor>('SELECT * FROM monitors ORDER BY created_at DESC');
}

export function getMonitor(db: Db, id: number): Monitor | undefined {
  return db.get<Monitor>('SELECT * FROM monitors WHERE id = ?', [id]);
}

export function insertMonitor(db: Db, input: MonitorInput): number {
  const timestamp = nowIso();
  return db.insert(
    `INSERT INTO monitors (
       name, host, port, sni, resolve_ip, check_type, frequency_minutes,
       threshold_days, enabled, next_check_at, created_at, updated_at
     ) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
    [
      input.name,
      input.host,
      input.port,
      input.sni,
      input.resolve_ip,
      input.check_type,
      input.frequency_minutes,
      input.threshold_days,
      input.enabled,
      input.next_check_at,
      timestamp,
      timestamp,
    ],
  );
}

export function updateMonitor(
  db: Db,
  id: number,
  patch: Partial<MonitorInput> & { last_checked_at?: string | null },
): void {
  const fields: string[] = [];
  const values: unknown[] = [];

  const assign = (column: string, value: unknown): void => {
    fields.push(`${column} = ?`);
    values.push(value);
  };

  if (patch.name !== undefined) assign('name', patch.name);
  if (patch.host !== undefined) assign('host', patch.host);
  if (patch.port !== undefined) assign('port', patch.port);
  if (patch.sni !== undefined) assign('sni', patch.sni);
  if (patch.resolve_ip !== undefined) assign('resolve_ip', patch.resolve_ip);
  if (patch.frequency_minutes !== undefined) assign('frequency_minutes', patch.frequency_minutes);
  if (patch.threshold_days !== undefined) assign('threshold_days', patch.threshold_days);
  if (patch.enabled !== undefined) assign('enabled', patch.enabled);
  if (patch.next_check_at !== undefined) assign('next_check_at', patch.next_check_at);
  if (patch.last_checked_at !== undefined) assign('last_checked_at', patch.last_checked_at);

  if (fields.length === 0) return;
  assign('updated_at', nowIso());
  values.push(id);
  db.run(`UPDATE monitors SET ${fields.join(', ')} WHERE id = ?`, values);
}

export function deleteMonitor(db: Db, id: number): boolean {
  const result = db.get<{ id: number }>('SELECT id FROM monitors WHERE id = ?', [id]);
  if (!result) return false;
  db.run('DELETE FROM monitors WHERE id = ?', [id]);
  return true;
}

/** 查询到期需要检测的监控项 */
export function findDueMonitors(db: Db, limit: number): Monitor[] {
  return db.all<Monitor>(
    `SELECT * FROM monitors
      WHERE enabled = 1
        AND (next_check_at IS NULL OR next_check_at <= ?)
      ORDER BY COALESCE(next_check_at, created_at) ASC
      LIMIT ?`,
    [nowIso(), limit],
  );
}

export interface CheckResultFields {
  current_status: MonitorStatus;
  current_severity: Severity;
  current_tier: number | null;
  current_expires_at: string | null;
  days_remaining: number | null;
  fingerprint256: string | null;
  last_checked_at: string;
  next_check_at: string;
  last_error: string | null;
}

export function saveCheckResult(db: Db, id: number, fields: CheckResultFields): void {
  db.run(
    `UPDATE monitors SET
       current_status = ?, current_severity = ?, current_tier = ?, current_expires_at = ?,
       days_remaining = ?, fingerprint256 = ?, last_checked_at = ?,
       next_check_at = ?, last_error = ?, updated_at = ?
     WHERE id = ?`,
    [
      fields.current_status,
      fields.current_severity,
      fields.current_tier,
      fields.current_expires_at,
      fields.days_remaining,
      fields.fingerprint256,
      fields.last_checked_at,
      fields.next_check_at,
      fields.last_error,
      nowIso(),
      id,
    ],
  );
}

export function countMonitorsByStatus(db: Db): Record<string, number> {
  const rows = db.all<{ current_status: string | null; count: number }>(
    `SELECT current_status, COUNT(*) AS count FROM monitors GROUP BY current_status`,
  );
  const result: Record<string, number> = {};
  for (const row of rows) {
    result[row.current_status ?? 'unchecked'] = Number(row.count);
  }
  return result;
}

export function countEventsByType(db: Db): Record<string, number> {
  const rows = db.all<{ type: string; count: number }>(
    'SELECT type, COUNT(*) AS count FROM events GROUP BY type',
  );
  const result: Record<string, number> = {};
  for (const row of rows) {
    result[row.type] = Number(row.count);
  }
  return result;
}

/* -------------------------------- certificates -------------------------------- */

export interface CertificateInput {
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
}

export function insertCertificate(db: Db, input: CertificateInput): number {
  return db.insert(
    `INSERT INTO certificates (
       monitor_id, fingerprint256, subject, issuer, serial_number, san,
       valid_from, valid_to, days_remaining, key_algorithm, key_size,
       signature_algorithm, protocol, chain_length, chain, self_signed,
       chain_trusted, hostname_matches, status, severity, error, fetched_at
     ) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
    [
      input.monitor_id,
      input.fingerprint256,
      input.subject,
      input.issuer,
      input.serial_number,
      input.san,
      input.valid_from,
      input.valid_to,
      input.days_remaining,
      input.key_algorithm,
      input.key_size,
      input.signature_algorithm,
      input.protocol,
      input.chain_length,
      input.chain,
      input.self_signed,
      input.chain_trusted,
      input.hostname_matches,
      input.status,
      input.severity,
      input.error,
      nowIso(),
    ],
  );
}

export function listCertificates(
  db: Db,
  monitorId: number,
  limit: number,
): CertificateRecord[] {
  return db.all<CertificateRecord>(
    'SELECT * FROM certificates WHERE monitor_id = ? ORDER BY fetched_at DESC, id DESC LIMIT ?',
    [monitorId, limit],
  );
}

export function getLatestCertificate(
  db: Db,
  monitorId: number,
): CertificateRecord | undefined {
  return db.get<CertificateRecord>(
    'SELECT * FROM certificates WHERE monitor_id = ? ORDER BY fetched_at DESC, id DESC LIMIT 1',
    [monitorId],
  );
}

/* ----------------------------------- events ---------------------------------- */

export interface EventInput {
  monitor_id: number;
  type: string;
  from_status: MonitorStatus | null;
  to_status: MonitorStatus | null;
  severity: Severity;
  title: string;
  message: string | null;
  fingerprint256: string | null;
  expires_at: string | null;
  days_remaining: number | null;
}

export function insertEvent(db: Db, input: EventInput): number {
  return db.insert(
    `INSERT INTO events (
       monitor_id, type, from_status, to_status, severity, title, message,
       fingerprint256, expires_at, days_remaining, created_at
     ) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
    [
      input.monitor_id,
      input.type,
      input.from_status,
      input.to_status,
      input.severity,
      input.title,
      input.message,
      input.fingerprint256,
      input.expires_at,
      input.days_remaining,
      nowIso(),
    ],
  );
}

export interface EventQuery {
  monitorId?: number;
  acknowledged?: boolean;
  limit?: number;
}

export function listEvents(db: Db, query: EventQuery = {}): EventRecord[] {
  const conditions: string[] = [];
  const values: unknown[] = [];

  if (query.monitorId !== undefined) {
    conditions.push('e.monitor_id = ?');
    values.push(query.monitorId);
  }
  if (query.acknowledged !== undefined) {
    conditions.push(query.acknowledged ? 'e.acknowledged_at IS NOT NULL' : 'e.acknowledged_at IS NULL');
  }

  const where = conditions.length > 0 ? `WHERE ${conditions.join(' AND ')}` : '';
  values.push(query.limit ?? 100);

  return db.all<EventRecord>(
    `SELECT e.*, m.name AS monitor_name, m.host AS monitor_host, m.port AS monitor_port
       FROM events e
       LEFT JOIN monitors m ON m.id = e.monitor_id
       ${where}
      ORDER BY e.created_at DESC, e.id DESC
      LIMIT ?`,
    values,
  );
}

export function getEvent(db: Db, id: number): EventRecord | undefined {
  return db.get<EventRecord>('SELECT * FROM events WHERE id = ?', [id]);
}

export function acknowledgeEvent(db: Db, id: number): boolean {
  const event = getEvent(db, id);
  if (!event) return false;
  db.run('UPDATE events SET acknowledged_at = ? WHERE id = ?', [nowIso(), id]);
  return true;
}

export function markEventNotified(db: Db, id: number): void {
  db.run('UPDATE events SET notified_at = ? WHERE id = ?', [nowIso(), id]);
}

export function countUnacknowledgedEvents(db: Db): number {
  const row = db.get<{ count: number }>(
    'SELECT COUNT(*) AS count FROM events WHERE acknowledged_at IS NULL',
  );
  return Number(row?.count ?? 0);
}

export interface NotificationLogCount {
  status: string;
  channel_type: string;
  count: number;
}

/** 按推送结果与渠道类型统计通知记录；渠道已删除的记录归为 unknown */
export function countNotificationLogsByStatus(db: Db): NotificationLogCount[] {
  return db.all<NotificationLogCount>(
    `SELECT n.status AS status,
            COALESCE(c.type, 'unknown') AS channel_type,
            COUNT(*) AS count
       FROM notification_logs n
       LEFT JOIN channels c ON c.id = n.channel_id
      GROUP BY n.status, c.type`,
  );
}

/* ---------------------------------- channels ---------------------------------- */

export interface ChannelInput {
  name: string;
  type: string;
  config: string;
  enabled: number;
  min_severity: Severity;
}

export function listChannels(db: Db): ChannelRecord[] {
  return db.all<ChannelRecord>('SELECT * FROM channels ORDER BY created_at DESC');
}

export function getChannel(db: Db, id: number): ChannelRecord | undefined {
  return db.get<ChannelRecord>('SELECT * FROM channels WHERE id = ?', [id]);
}

export function insertChannel(db: Db, input: ChannelInput): number {
  const timestamp = nowIso();
  return db.insert(
    `INSERT INTO channels (name, type, config, enabled, min_severity, created_at, updated_at)
     VALUES (?, ?, ?, ?, ?, ?, ?)`,
    [
      input.name,
      input.type,
      input.config,
      input.enabled,
      input.min_severity,
      timestamp,
      timestamp,
    ],
  );
}

export function updateChannel(
  db: Db,
  id: number,
  patch: Partial<ChannelInput>,
): void {
  const fields: string[] = [];
  const values: unknown[] = [];
  const assign = (column: string, value: unknown): void => {
    fields.push(`${column} = ?`);
    values.push(value);
  };

  if (patch.name !== undefined) assign('name', patch.name);
  if (patch.type !== undefined) assign('type', patch.type);
  if (patch.config !== undefined) assign('config', patch.config);
  if (patch.enabled !== undefined) assign('enabled', patch.enabled);
  if (patch.min_severity !== undefined) assign('min_severity', patch.min_severity);

  if (fields.length === 0) return;
  assign('updated_at', nowIso());
  values.push(id);
  db.run(`UPDATE channels SET ${fields.join(', ')} WHERE id = ?`, values);
}

export function deleteChannel(db: Db, id: number): boolean {
  const channel = getChannel(db, id);
  if (!channel) return false;
  db.run('DELETE FROM channels WHERE id = ?', [id]);
  return true;
}

/* ------------------------------ notification logs ------------------------------ */

export function insertNotificationLog(
  db: Db,
  channelId: number,
  eventId: number | null,
  status: 'sent' | 'failed',
  error: string | null,
): void {
  db.run(
    'INSERT INTO notification_logs (channel_id, event_id, status, error, created_at) VALUES (?, ?, ?, ?, ?)',
    [channelId, eventId, status, error, nowIso()],
  );
}
