import { config } from '../config.js';
import type { Db } from '../db/database.js';
import {
  insertCertificate,
  insertEvent,
  saveCheckResult,
  type EventInput,
} from '../db/repositories.js';
import { collectCertificate } from '../collector/tls.js';
import { evaluate, type Evaluation } from '../domain/evaluator.js';
import { STATUS_LABELS, type EventType, type Monitor, type Severity } from '../domain/types.js';
import { dispatchEvent } from '../notifier/dispatcher.js';

export interface CheckOutcome {
  monitorId: number;
  status: Monitor['current_status'];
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

/**
 * 计算生效的到期预警档位。
 * 若监控项自定义了 threshold_days，则以它作为最高档，并保留默认档位中更紧急的几档，
 * 这样“提前 60 天开始提醒”不会导致 7 天/3 天的临界提醒消失。
 */
export function effectiveThresholds(monitor: Monitor): number[] {
  const base = [...config.defaults.thresholds];
  const custom = monitor.threshold_days;
  if (custom === null || custom === undefined) {
    return base;
  }
  const extras = base.filter((threshold) => threshold < custom);
  return [custom, ...extras].sort((a, b) => b - a);
}

/**
 * 计算下次检测时间。
 * - 越接近过期，检测越频繁（3 天内每小时，7 天内每 6 小时）
 * - 叠加随机抖动，避免所有目标在同一秒集中检测
 */
export function computeNextCheckAt(monitor: Monitor, daysRemaining: number | null): string {
  let minutes = monitor.frequency_minutes;
  if (daysRemaining !== null) {
    if (daysRemaining < 0 || daysRemaining <= 3) minutes = Math.min(minutes, 60);
    else if (daysRemaining <= 7) minutes = Math.min(minutes, 360);
  }
  const baseMs = minutes * 60_000;
  const jitterMs = Math.floor(Math.random() * baseMs * config.scheduler.jitterRatio);
  return new Date(Date.now() + baseMs + jitterMs).toISOString();
}

function buildEventText(
  monitor: Monitor,
  evaluation: Evaluation,
  type: EventType,
): { title: string; message: string } {
  const detail = evaluation.issues.length > 0 ? evaluation.issues.join('；') : '无附加问题';
  const statusLabel = STATUS_LABELS[evaluation.status];

  switch (type) {
    case 'recovered':
      return {
        title: `${monitor.name} 证书状态已恢复`,
        message: `状态从异常恢复为“${statusLabel}”。${detail}`,
      };
    case 'expiry_threshold':
      return {
        title: `${monitor.name} 进入 ${evaluation.tier} 天到期预警`,
        message: `证书剩余 ${evaluation.daysRemaining} 天，到期时间 ${evaluation.expiresAt ?? '未知'}。${detail}`,
      };
    case 'certificate_renewed':
      return {
        title: `${monitor.name} 证书已更新`,
        message: `检测到新的证书指纹，当前剩余 ${evaluation.daysRemaining} 天，到期时间 ${evaluation.expiresAt ?? '未知'}。`,
      };
    default:
      return {
        title: `${monitor.name} 证书状态变更为${statusLabel}`,
        message: `检测结论：${detail}`,
      };
  }
}

/** 带超时的等待，避免渠道卡死拖住检测流程 */
async function withTimeout<T>(promise: Promise<T>, ms: number, fallback: T): Promise<T> {
  let timer: NodeJS.Timeout | undefined;
  try {
    return await Promise.race([
      promise,
      new Promise<T>((resolve) => {
        timer = setTimeout(() => resolve(fallback), ms);
      }),
    ]);
  } finally {
    if (timer) clearTimeout(timer);
  }
}

/**
 * 对单个监控项执行一次检测：采集 → 评估 → 落库 → 产生事件 → 通知。
 */
export async function checkMonitor(db: Db, monitor: Monitor): Promise<CheckOutcome> {
  const thresholds = effectiveThresholds(monitor);
  const collected = await collectCertificate(
    {
      host: monitor.host,
      port: monitor.port,
      sni: monitor.sni,
      resolveIp: monitor.resolve_ip,
    },
    config.scheduler.timeoutMs,
  );

  const evaluation = evaluate({
    snapshot: collected.ok ? collected.snapshot : null,
    error: collected.ok ? null : collected.error,
    thresholds,
  });

  const checkedAt = new Date().toISOString();
  const nextCheckAt = computeNextCheckAt(monitor, evaluation.daysRemaining);
  const fingerprint = collected.ok ? collected.snapshot.fingerprint256 : null;

  if (collected.ok) {
    const snapshot = collected.snapshot;
    insertCertificate(db, {
      monitor_id: monitor.id,
      fingerprint256: snapshot.fingerprint256,
      subject: snapshot.subject,
      issuer: snapshot.issuer,
      serial_number: snapshot.serialNumber,
      san: snapshot.subjectAltName.length > 0 ? JSON.stringify(snapshot.subjectAltName) : null,
      valid_from: snapshot.validFrom,
      valid_to: snapshot.validTo,
      days_remaining: evaluation.daysRemaining,
      key_algorithm: snapshot.keyAlgorithm,
      key_size: snapshot.keySize,
      signature_algorithm: snapshot.signatureAlgorithm,
      protocol: snapshot.protocol,
      chain_length: snapshot.chain.length,
      chain: JSON.stringify({
        subjects: snapshot.chain.subjects,
        issuers: snapshot.chain.issuers,
        selfSigned: snapshot.chain.selfSigned,
        trusted: snapshot.chain.trusted,
        errors: snapshot.chain.errors,
      }),
      self_signed: snapshot.chain.selfSigned ? 1 : 0,
      chain_trusted: snapshot.chain.trusted ? 1 : 0,
      hostname_matches: snapshot.chain.hostnameMatches ? 1 : 0,
      status: evaluation.status,
      severity: evaluation.severity,
      error: null,
    });
  }

  const previousStatus = monitor.current_status;
  const previousTier = monitor.current_tier;
  const previousFingerprint = monitor.fingerprint256;
  const fingerprintChanged =
    collected.ok && !!previousFingerprint && fingerprint !== previousFingerprint;

  let eventType: EventType | null = null;
  if (collected.ok) {
    if (!previousStatus) {
      // 首次检测只在异常时记录，避免批量导入时刷屏
      if (evaluation.status !== 'healthy') eventType = 'status_changed';
    } else if (previousStatus !== evaluation.status) {
      eventType = evaluation.status === 'healthy' ? 'recovered' : 'status_changed';
    } else if (
      evaluation.tier !== null &&
      previousTier !== null &&
      evaluation.tier < previousTier
    ) {
      // 档位推进：30 天 -> 15 天 -> 7 天，逐级提醒
      eventType = 'expiry_threshold';
    } else if (fingerprintChanged) {
      eventType = 'certificate_renewed';
    }
  }

  saveCheckResult(db, monitor.id, {
    current_status: evaluation.status,
    current_severity: evaluation.severity,
    current_tier: evaluation.tier,
    current_expires_at: collected.ok ? collected.snapshot.expiresAt : null,
    days_remaining: evaluation.daysRemaining,
    fingerprint256: fingerprint ?? previousFingerprint,
    last_checked_at: checkedAt,
    next_check_at: nextCheckAt,
    last_error: collected.ok ? null : collected.error,
  });

  let eventId: number | null = null;
  let notification: { sent: number; failed: number } | null = null;

  if (eventType) {
    const { title, message } = buildEventText(monitor, evaluation, eventType);
    const eventInput: EventInput = {
      monitor_id: monitor.id,
      type: eventType,
      from_status: previousStatus,
      to_status: evaluation.status,
      severity: evaluation.severity,
      title,
      message,
      fingerprint256: fingerprint,
      expires_at: collected.ok ? collected.snapshot.expiresAt : null,
      days_remaining: evaluation.daysRemaining,
    };
    eventId = insertEvent(db, eventInput);

    const dispatch = await withTimeout(
      dispatchEvent(
        db,
        {
          eventId,
          monitorId: monitor.id,
          monitorName: monitor.name,
          host: monitor.host,
          port: monitor.port,
          status: evaluation.status,
          severity: evaluation.severity,
          expiresAt: collected.ok ? collected.snapshot.expiresAt : null,
          daysRemaining: evaluation.daysRemaining,
          fingerprint256: fingerprint,
        },
        title,
        message,
      ),
      15_000,
      { sent: 0, failed: 0, skipped: 0 },
    );
    notification = { sent: dispatch.sent, failed: dispatch.failed };
  }

  return {
    monitorId: monitor.id,
    status: evaluation.status,
    severity: evaluation.severity,
    daysRemaining: evaluation.daysRemaining,
    tier: evaluation.tier,
    issues: evaluation.issues,
    error: collected.ok ? null : collected.error,
    fingerprint256: fingerprint,
    expiresAt: collected.ok ? collected.snapshot.expiresAt : null,
    eventId,
    notification,
  };
}
