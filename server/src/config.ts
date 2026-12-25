import fs from 'node:fs';
import path from 'node:path';

/**
 * 定位 server 包根目录：
 * - 开发态 (tsx src/index.ts) -> <repo>/server/src
 * - 生产态 (node dist/index.js) -> <repo>/server/dist
 */
const here = import.meta.dirname;
const serverRoot = fs.existsSync(path.join(here, 'package.json')) ? here : path.resolve(here, '..');
export const repoRoot = path.resolve(serverRoot, '..');

function envInt(name: string, fallback: number): number {
  const raw = process.env[name];
  if (raw === undefined || raw === '') return fallback;
  const parsed = Number.parseInt(raw, 10);
  return Number.isFinite(parsed) ? parsed : fallback;
}

function envBool(name: string, fallback: boolean): boolean {
  const raw = process.env[name];
  if (raw === undefined || raw === '') return fallback;
  return raw === '1' || raw.toLowerCase() === 'true';
}

const dataDir = process.env.DATA_DIR
  ? path.resolve(process.env.DATA_DIR)
  : path.join(repoRoot, 'data');

export const config = {
  /** 监听地址：默认仅本机；如需内网访问设为 0.0.0.0 */
  host: process.env.HOST ?? '127.0.0.1',
  port: envInt('PORT', 3000),
  dataDir,
  dbPath: process.env.DB_PATH ? path.resolve(process.env.DB_PATH) : path.join(dataDir, 'cert-monitor.db'),
  /** 前端构建产物目录，存在时由后端直接托管 */
  webDist: path.join(repoRoot, 'web', 'dist'),
  /**
   * 对外可访问的站点根地址，用于在通知消息里附带回到监控面板的链接。
   * 例如 http://127.0.0.1:3000 ；留空则不附带链接。
   */
  baseUrl: process.env.BASE_URL ?? '',
  scheduler: {
    /** 调度器扫描间隔 */
    tickMs: envInt('SCHEDULER_TICK_MS', 30_000),
    /** 单次并发检测上限 */
    concurrency: envInt('CHECK_CONCURRENCY', 10),
    /** 单个目标 TLS 握手超时 */
    timeoutMs: envInt('CHECK_TIMEOUT_MS', 10_000),
    /** 抖动比例：避免所有目标在同一秒集中检测 */
    jitterRatio: 0.1,
  },
  defaults: {
    port: envInt('DEFAULT_PORT', 443),
    /** 默认检查周期（分钟），1440 = 每天一次 */
    frequencyMinutes: envInt('DEFAULT_FREQUENCY_MINUTES', 1440),
    /** 默认到期预警档位（天），从大到小 */
    thresholds: [30, 15, 7, 3],
  },
  security: {
    /**
     * 是否允许检测内网/私网地址。
     * 自用内网场景默认开启（需要监控内网证书）；若未来开放给外部用户应关闭。
     */
    allowPrivateTargets: envBool('ALLOW_PRIVATE_TARGETS', true),
    /**
     * 允许跨域访问的来源白名单，默认留空即完全关闭 CORS。
     *
     * 本机自用时前后端同源，不需要 CORS。
     * 之前用的是 `origin: true`，等于允许任意网站的脚本读写这个接口——
     * 运营者访问的任意网页都能读走监控数据（往往含内网域名）并创建监控项。
     * 确需跨域时用 CORS_ORIGINS 指定来源，多个用逗号分隔。
     */
    corsOrigins: (process.env.CORS_ORIGINS ?? '')
      .split(',')
      .map((item) => item.trim())
      .filter(Boolean),
  },
  retention: {
    /** 证书采集记录保留天数 */
    certificatesDays: envInt('RETENTION_CERTIFICATES_DAYS', 180),
    /** 事件记录保留天数 */
    eventsDays: envInt('RETENTION_EVENTS_DAYS', 90),
    /** 推送日志保留天数 */
    notificationLogsDays: envInt('RETENTION_NOTIFICATION_LOGS_DAYS', 30),
    /** 清理任务的执行间隔（毫秒） */
    cleanupIntervalMs: envInt('RETENTION_CLEANUP_INTERVAL_MS', 6 * 3_600_000),
  },
  notifier: {
    /**
     * 邮件渠道的超时（毫秒）。
     * nodemailer 默认 connectionTimeout 是 120 秒，
     * SMTP 服务卡住时会长时间占住派发流程。
     */
    emailTimeoutMs: envInt('EMAIL_TIMEOUT_MS', 15_000),
  },
} as const;

export type AppConfig = typeof config;
