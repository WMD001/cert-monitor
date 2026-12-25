/**
 * 表单数值校验。
 *
 * 输入框要能清空，所以表单里存的是原始字符串，
 * 提交时再解析并做范围校验，错误提示用中文
 * （后端 zod 的英文报错直接透出到中文界面上很难看）。
 */

export interface FieldRange {
  /** 字段中文名，用于拼错误提示 */
  label: string;
  min: number;
  max: number;
}

export type NumberFieldResult =
  | { ok: true; value: number }
  | { ok: false; error: string };

/** 必填的数值字段 */
export function parseNumberField(raw: string, range: FieldRange): NumberFieldResult {
  const text = raw.trim();
  if (!text) {
    return { ok: false, error: `${range.label}不能为空` };
  }
  const value = Number(text);
  if (!Number.isFinite(value)) {
    return { ok: false, error: `${range.label}必须是数字` };
  }
  if (!Number.isInteger(value)) {
    return { ok: false, error: `${range.label}必须是整数` };
  }
  if (value < range.min || value > range.max) {
    return { ok: false, error: `${range.label}需要在 ${range.min} 到 ${range.max} 之间` };
  }
  return { ok: true, value };
}

/** 可留空的数值字段：留空表示不设置 */
export function parseOptionalNumberField(
  raw: string,
  range: FieldRange,
): NumberFieldResult | { ok: true; value: null } {
  if (!raw.trim()) return { ok: true, value: null };
  return parseNumberField(raw, range);
}

/** 与后端 zod 校验保持一致的取值范围 */
export const RANGES = {
  port: { label: '端口', min: 1, max: 65_535 },
  frequencyMinutes: { label: '检查周期（分钟）', min: 5, max: 43_200 },
  thresholdDays: { label: '到期预警提前天数', min: 1, max: 365 },
  channelPort: { label: 'SMTP 端口', min: 1, max: 65_535 },
} as const;
