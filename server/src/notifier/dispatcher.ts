import { config } from '../config.js';
import type { Db } from '../db/database.js';
import { insertNotificationLog, listChannels, markEventNotified } from '../db/repositories.js';
import { SEVERITY_RANK, type ChannelRecord } from '../domain/types.js';
import { parseEmailConfig, sendEmail } from './email.js';
import { parseWebhookConfig, sendWebhook } from './webhook.js';
import { parseWeComConfig, sendWeCom } from './wecom.js';
import type { NotificationContext, NotificationPayload } from './types.js';

export interface DispatchResult {
  sent: number;
  failed: number;
  skipped: number;
}

/**
 * 把一个事件派发到所有启用的通知渠道。
 *
 * 渠道适配器在内部按类型分派，新增渠道类型只需在此处补一个分支，
 * 调度与事件产生逻辑不受影响。
 *
 * 渠道之间是并行派发的：邮件 SMTP 卡住不会拖住同批次的企业微信与 Webhook。
 */
export async function dispatchEvent(
  db: Db,
  context: NotificationContext,
  title: string,
  message: string,
): Promise<DispatchResult> {
  const channels = listChannels(db);
  const result: DispatchResult = { sent: 0, failed: 0, skipped: 0 };

  const eligible: ChannelRecord[] = [];
  for (const channel of channels) {
    if (channel.enabled !== 1) {
      result.skipped += 1;
      continue;
    }
    if (SEVERITY_RANK[context.severity] < SEVERITY_RANK[channel.min_severity]) {
      result.skipped += 1;
      continue;
    }
    eligible.push(channel);
  }

  const payload: NotificationPayload = {
    ...context,
    title,
    message,
    occurredAt: new Date().toISOString(),
  };

  const outcomes = await Promise.all(
    eligible.map((channel) => dispatchToChannel(db, channel, payload)),
  );

  for (const outcome of outcomes) {
    if (outcome) result.sent += 1;
    else result.failed += 1;
  }

  if (result.sent > 0) {
    markEventNotified(db, context.eventId);
  }
  return result;
}

/** 派发到单个渠道，返回是否发送成功 */
async function dispatchToChannel(
  db: Db,
  channel: ChannelRecord,
  payload: NotificationPayload,
): Promise<boolean> {
  try {
    let raw: unknown;
    try {
      raw = JSON.parse(channel.config);
    } catch {
      throw new Error('渠道配置不是合法 JSON');
    }

    if (channel.type === 'email') {
      await sendEmail(parseEmailConfig(raw), payload);
    } else if (channel.type === 'webhook') {
      await sendWebhook(parseWebhookConfig(raw), payload);
    } else if (channel.type === 'wecom') {
      await sendWeCom(parseWeComConfig(raw), payload, config.baseUrl);
    } else {
      throw new Error(`未知渠道类型：${channel.type}`);
    }

    insertNotificationLog(db, channel.id, payload.eventId, 'sent', null);
    return true;
  } catch (error) {
    const detail = error instanceof Error ? error.message : String(error);
    insertNotificationLog(db, channel.id, payload.eventId, 'failed', detail);
    return false;
  }
}
