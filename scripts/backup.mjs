#!/usr/bin/env node
/**
 * 证书监控数据库备份脚本（纯 Node ESM，零依赖）。
 *
 * 关键点：数据库跑在 WAL 模式，运行时 .db 里可能还没有最新数据，
 * 真正的数据在 -wal 文件里。直接复制 .db 文件会丢掉 WAL 中已提交的内容，
 * 必须用 `VACUUM INTO`（或同时复制 .db/-wal/-shm 三个文件）才能拿到一致性快照。
 * 本脚本统一走 `VACUUM INTO`，产出单文件快照，天然自洽。
 *
 * 用法：
 *   node scripts/backup.mjs                     # 默认备份到 data/backups/，保留最近 14 份
 *   node scripts/backup.mjs --out D:\bak\x.db   # 指定备份文件路径
 *   node scripts/backup.mjs --keep 30           # 保留最近 30 份
 *   node scripts/backup.mjs --db D:\other.db    # 指定被备份的数据库文件
 */

import fs from 'node:fs';
import path from 'node:path';
import { DatabaseSync } from 'node:sqlite';

/** 脚本所在目录 -> 仓库根目录 */
const scriptDir = import.meta.dirname;
const repoRoot = path.resolve(scriptDir, '..');

/** 默认保留的备份份数 */
const DEFAULT_KEEP = 14;
/** 备份文件命名规则，同时用于识别需要清理的旧备份 */
const BACKUP_FILE_PATTERN = /^cert-monitor-\d{8}-\d{6}\.db$/;

function printUsage() {
  console.log(`用法：node scripts/backup.mjs [选项]

选项：
  --out <路径>    备份输出路径，默认 <仓库>/data/backups/cert-monitor-<YYYYMMDD-HHmmss>.db
  --keep <份数>   保留最近多少份备份，默认 ${DEFAULT_KEEP}（小于 1 表示不清理旧备份）
  --db <路径>     被备份的数据库文件，默认取 DB_PATH / DATA_DIR 环境变量，其次 <仓库>/data/cert-monitor.db
  -h, --help      显示本帮助

环境变量：
  DB_PATH         数据库文件路径
  DATA_DIR        数据目录（备份默认写到 <DATA_DIR>/backups）
  BACKUP_KEEP     等价于 --keep`);
}

function parseArgs(argv) {
  const options = { out: null, keep: null, dbPath: null, help: false };
  for (let i = 0; i < argv.length; i += 1) {
    const arg = argv[i];
    const next = () => {
      const value = argv[i + 1];
      if (value === undefined) throw new Error(`参数 ${arg} 缺少取值`);
      i += 1;
      return value;
    };
    if (arg === '--out' || arg === '-o') {
      options.out = next();
    } else if (arg === '--keep' || arg === '-k') {
      options.keep = Number.parseInt(next(), 10);
    } else if (arg === '--db') {
      options.dbPath = next();
    } else if (arg === '--help' || arg === '-h') {
      options.help = true;
    } else {
      throw new Error(`未知参数：${arg}（用 --help 查看用法）`);
    }
  }
  return options;
}

/** 时间戳：YYYYMMDD-HHmmss */
function formatStamp(date) {
  const pad = (value) => String(value).padStart(2, '0');
  const day = `${date.getFullYear()}${pad(date.getMonth() + 1)}${pad(date.getDate())}`;
  const time = `${pad(date.getHours())}${pad(date.getMinutes())}${pad(date.getSeconds())}`;
  return `${day}-${time}`;
}

/** 解析被备份的数据库文件路径 */
function resolveDbPath(explicit) {
  if (explicit) return path.resolve(explicit);
  if (process.env.DB_PATH) return path.resolve(process.env.DB_PATH);
  const dataDir = process.env.DATA_DIR
    ? path.resolve(process.env.DATA_DIR)
    : path.join(repoRoot, 'data');
  return path.join(dataDir, 'cert-monitor.db');
}

/**
 * 以只读方式打开数据库并生成一致性快照。
 *
 * 优先只读打开，确保备份过程绝不会改动线上库；
 * 只读打开失败（例如 WAL 的 -shm 文件不存在）时退回读写模式再试一次。
 */
export function createBackup(dbPath, target) {
  if (fs.existsSync(target)) {
    throw new Error(`备份目标已存在：${target}（VACUUM INTO 不允许覆盖，请换一个路径或先删除旧文件）`);
  }
  fs.mkdirSync(path.dirname(target), { recursive: true });

  const sql = `VACUUM INTO '${target.replace(/'/g, "''")}'`;
  try {
    const db = new DatabaseSync(dbPath, { readOnly: true });
    try {
      db.exec('PRAGMA busy_timeout = 10000;');
      db.exec(sql);
    } finally {
      db.close();
    }
  } catch (error) {
    if (!fs.existsSync(target)) {
      // 只读模式打不开（例如 -shm 缺失），退回报错前先试读写模式
      const db = new DatabaseSync(dbPath);
      try {
        db.exec('PRAGMA busy_timeout = 10000;');
        db.exec(sql);
      } finally {
        db.close();
      }
      return;
    }
    throw error;
  }
}

/** 打开备份文件做一次完整性校验 */
export function verifyBackup(target) {
  const db = new DatabaseSync(target, { readOnly: true });
  try {
    const integrity = db.prepare('PRAGMA integrity_check').get();
    const tables = db.prepare("SELECT COUNT(*) AS count FROM sqlite_master WHERE type = 'table'").get();
    let monitors = null;
    try {
      monitors = db.prepare('SELECT COUNT(*) AS count FROM monitors').get();
    } catch {
      // 备份来自尚未迁移的空库时没有 monitors 表，忽略
    }
    return {
      integrity: integrity?.integrity_check ?? 'unknown',
      tables: Number(tables?.count ?? 0),
      monitors: monitors === null ? null : Number(monitors.count ?? 0),
    };
  } finally {
    db.close();
  }
}

/** 只保留最近 keep 份备份，返回被删除的文件名 */
export function pruneBackups(dir, keep) {
  if (!Number.isFinite(keep) || keep < 1) return [];
  if (!fs.existsSync(dir)) return [];
  const files = fs
    .readdirSync(dir)
    .filter((name) => BACKUP_FILE_PATTERN.test(name))
    .sort(); // 文件名自带时间戳，字典序即时间序
  const excess = files.slice(0, Math.max(0, files.length - keep));
  for (const name of excess) {
    fs.rmSync(path.join(dir, name), { force: true });
  }
  return excess;
}

function main() {
  const options = parseArgs(process.argv.slice(2));
  if (options.help) {
    printUsage();
    return;
  }

  const keepRaw = options.keep ?? Number.parseInt(process.env.BACKUP_KEEP ?? '', 10);
  const keep = Number.isFinite(keepRaw) ? keepRaw : DEFAULT_KEEP;

  const dbPath = resolveDbPath(options.dbPath);
  if (!fs.existsSync(dbPath)) {
    throw new Error(
      `找不到数据库文件：${dbPath}（请检查 DB_PATH / DATA_DIR 配置，或先启动一次服务完成初始化）`,
    );
  }

  const defaultDir = path.join(path.dirname(dbPath), 'backups');
  const target = options.out
    ? path.resolve(options.out)
    : path.join(defaultDir, `cert-monitor-${formatStamp(new Date())}.db`);

  console.log(`[备份] 源数据库：${dbPath}`);
  console.log(`[备份] 输出文件：${target}`);
  createBackup(dbPath, target);

  const info = verifyBackup(target);
  if (info.integrity !== 'ok') {
    throw new Error(`备份文件完整性校验未通过：${info.integrity}`);
  }

  const size = fs.statSync(target).size;
  console.log(
    `[备份] 完成：${target}（${(size / 1024 / 1024).toFixed(2)} MB，表 ${info.tables} 张，` +
      `完整性 ${info.integrity}${info.monitors === null ? '' : `，监控项 ${info.monitors} 条`}）`,
  );

  const removed = pruneBackups(path.dirname(target), keep);
  if (removed.length > 0) {
    console.log(`[备份] 已清理 ${removed.length} 份旧备份（保留最近 ${keep} 份）：${removed.join('、')}`);
  } else {
    console.log(`[备份] 无需清理旧备份（保留最近 ${keep} 份）`);
  }
}

try {
  main();
} catch (error) {
  console.error(`[备份] 失败：${error instanceof Error ? error.message : String(error)}`);
  process.exitCode = 1;
}
