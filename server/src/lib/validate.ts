import { z } from 'zod';

/**
 * 统一的请求体校验入口。
 * 校验失败时直接抛出让 Fastify 返回 400。
 */
export function parseBody<T extends z.ZodType>(schema: T, payload: unknown): z.infer<T> {
  const result = schema.safeParse(payload);
  if (!result.success) {
    const detail = result.error.issues
      .map((issue) => `${issue.path.join('.') || '(root)'}: ${issue.message}`)
      .join('; ');
    const error = new Error(`请求参数不合法：${detail}`);
    (error as Error & { statusCode: number }).statusCode = 400;
    throw error;
  }
  return result.data;
}

/**
 * 归一化分页参数。
 *
 * 必须夹在 1..max 之间：SQLite 里 `LIMIT -1` 表示「不限制」，
 * 直接把请求参数透传给 LIMIT 会让 ?limit=-1 返回全表。
 */
export function clampLimit(raw: string | number | undefined, fallback: number, max: number): number {
  const parsed = typeof raw === 'number' ? raw : Number.parseInt(String(raw ?? ''), 10);
  if (!Number.isFinite(parsed)) return fallback;
  const truncated = Math.trunc(parsed);
  if (truncated < 1) return fallback;
  return Math.min(truncated, max);
}
