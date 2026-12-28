#!/usr/bin/env node
/**
 * 服务守护进程（纯 Node ESM，零依赖）。
 *
 * 职责：
 * 1. 以守护方式运行后端：子进程退出后自动重启，重启间隔至少 10 秒并逐次增大，
 *    避免崩溃循环把磁盘写满。
 *    后端是编译好的 Go 可执行文件（server/bin/cert-monitor），守护进程直接拉起它。
 * 2. 日志按天切分：stdout -> data/logs/server-YYYY-MM-DD.log，
 *    stderr -> data/logs/server-error-YYYY-MM-DD.log，
 *    并清理超过保留天数（默认 30 天）的旧日志。
 * 3. 记录 pid 文件（data/server.pid），供停止/查看状态使用。
 *
 * 用法：
 *   node scripts/run-server.mjs                 # 前台运行守护进程
 *   node scripts/run-server.mjs --detach        # 后台运行，立即返回
 *   node scripts/run-server.mjs --stop          # 停止服务
 *   node scripts/run-server.mjs --status        # 查看运行状态
 */

import fs from 'node:fs';
import path from 'node:path';
import process from 'node:process';
import { spawn } from 'node:child_process';
import { fileURLToPath } from 'node:url';
import { loadYamlConfig } from './backup.mjs';

const scriptDir = import.meta.dirname;
const repoRoot = path.resolve(scriptDir, '..');
const yamlConfig = loadYamlConfig();

/** 重启退避：首次 10 秒，之后翻倍，最大 5 分钟 */
const BACKOFF_START_MS = 10_000;
const BACKOFF_MAX_MS = 300_000;
const BACKOFF_FACTOR = 2;
/** 连续运行超过该秒数视为「跑起来了」，下次重启重新从 10 秒开始 */
const HEALTHY_RUN_SECONDS = 300;
/** 旧日志默认保留天数 */
const DEFAULT_LOG_KEEP_DAYS = 30;
/** 跨天检查日志切分的间隔 */
const DAY_CHECK_INTERVAL_MS = 60_000;

function printUsage() {
  console.log(`用法：node scripts/run-server.mjs [选项]

选项：
  --detach             后台运行守护进程并立即返回
  --stop               停止正在运行的服务
  --status             查看服务运行状态
  --log-keep-days <天> 日志保留天数，默认 ${DEFAULT_LOG_KEEP_DAYS}
  -h, --help           显示本帮助`);
}

function parseArgs(argv) {
  const options = { detach: false, stop: false, status: false, logKeepDays: null, help: false };
  for (let i = 0; i < argv.length; i += 1) {
    const arg = argv[i];
    if (arg === '--detach' || arg === '-d') {
      options.detach = true;
    } else if (arg === '--stop') {
      options.stop = true;
    } else if (arg === '--status') {
      options.status = true;
    } else if (arg === '--log-keep-days') {
      const value = Number.parseInt(argv[i + 1], 10);
      if (!Number.isFinite(value)) throw new Error(`参数 ${arg} 缺少合法取值`);
      i += 1;
      options.logKeepDays = value;
    } else if (arg === '--help' || arg === '-h') {
      options.help = true;
    } else {
      throw new Error(`未知参数：${arg}（用 --help 查看用法）`);
    }
  }
  return options;
}

/** 数据目录：MON_DATA_DIR > cert-monitor.yml > 默认 <仓库>/data */
function resolveDataDir() {
  const configured = process.env.MON_DATA_DIR || yamlConfig.mon_data_dir;
  return configured ? path.resolve(configured) : path.join(repoRoot, 'data');
}

/** 本地日期字符串 YYYY-MM-DD */
function dayString(date) {
  const pad = (value) => String(value).padStart(2, '0');
  return `${date.getFullYear()}-${pad(date.getMonth() + 1)}-${pad(date.getDate())}`;
}

function isAlive(pid) {
  if (!pid) return false;
  try {
    process.kill(pid, 0);
    return true;
  } catch (error) {
    // EPERM 说明进程存在但当前账户无权发信号
    return error?.code === 'EPERM';
  }
}

function readPidFile(pidFile) {
  try {
    const raw = fs.readFileSync(pidFile, 'utf8');
    const parsed = JSON.parse(raw);
    return typeof parsed === 'object' && parsed !== null ? parsed : null;
  } catch {
    return null;
  }
}

function writePidFile(pidFile, state) {
  fs.mkdirSync(path.dirname(pidFile), { recursive: true });
  fs.writeFileSync(pidFile, `${JSON.stringify(state, null, 2)}\n`, 'utf8');
}

/**
 * 清理超过保留天数的旧日志。
 * 文件名里带日期，按文件名判断过期，不依赖文件修改时间。
 */
function cleanupOldLogs(logsDir, keepDays) {
  if (!fs.existsSync(logsDir)) return [];
  const cutoff = new Date();
  cutoff.setHours(0, 0, 0, 0);
  cutoff.setDate(cutoff.getDate() - keepDays);
  const removed = [];
  for (const name of fs.readdirSync(logsDir)) {
    const matched = /^(?:server|server-error)-(\d{4}-\d{2}-\d{2})\.log$/.exec(name);
    if (!matched) continue;
    const fileDate = new Date(`${matched[1]}T00:00:00`);
    if (Number.isNaN(fileDate.getTime())) continue;
    if (fileDate < cutoff) {
      fs.rmSync(path.join(logsDir, name), { force: true });
      removed.push(name);
    }
  }
  return removed;
}

/** 停止指定进程 */
function stopProcess(pid, label) {
  if (!pid || !isAlive(pid)) {
    console.log(`[停止] ${label}（pid=${pid}）未在运行`);
    return false;
  }
  try {
    process.kill(pid, 'SIGTERM');
    console.log(`[停止] 已向${label}（pid=${pid}）发送终止信号`);
    return true;
  } catch (error) {
    console.log(`[停止] 终止${label}失败：${error instanceof Error ? error.message : String(error)}`);
    return false;
  }
}

function sleep(ms) {
  return new Promise((resolve) => setTimeout(resolve, ms));
}

/** 停止服务：先停守护进程（避免它把服务重启），再停服务进程 */
async function stopService(pidFile) {
  const state = readPidFile(pidFile);
  if (!state) {
    console.log('服务未在运行（未找到 pid 文件）');
    return;
  }
  stopProcess(state.pid, '守护进程');
  await sleep(800);
  if (state.childPid && state.childPid !== state.pid && isAlive(state.childPid)) {
    stopProcess(state.childPid, '服务进程');
    await sleep(500);
  }
  fs.rmSync(pidFile, { force: true });
  console.log('服务已停止');
}

function showStatus(pidFile) {
  const state = readPidFile(pidFile);
  if (!state) {
    console.log('服务未在运行（未找到 pid 文件）');
    return;
  }
  console.log(`守护进程 pid=${state.pid}：${isAlive(state.pid) ? '运行中' : '已退出'}`);
  console.log(`服务进程 pid=${state.childPid ?? '未知'}：${isAlive(state.childPid) ? '运行中' : '已退出'}`);
  console.log(`启动时间：${state.startedAt ?? '未知'}`);
  console.log(`日志目录：${state.logDir ?? '未知'}`);
}

/** 后台启动：重新拉起自己（脱离终端），等待 pid 文件出现 */
async function detachSelf(args, logKeepDays) {
  const child = spawn(process.execPath, [fileURLToPath(import.meta.url), ...args], {
    cwd: repoRoot,
    detached: true,
    stdio: 'ignore',
    windowsHide: true,
    env: { ...process.env },
  });
  child.unref();

  const pidFile = path.join(resolveDataDir(), 'server.pid');
  for (let i = 0; i < 75; i += 1) {
    const state = readPidFile(pidFile);
    if (state && isAlive(state.pid)) {
      console.log(`已在后台启动（守护进程 pid=${state.pid}）`);
      console.log(`日志目录：${state.logDir}`);
      console.log('停止服务：node scripts/run-server.mjs --stop');
      return;
    }
    await sleep(200);
  }
  throw new Error('后台启动后未能在 15 秒内读到 pid 文件，请查看 data/logs/ 下的日志');
}

/** 前台运行守护进程 */
async function runSupervisor(logKeepDays) {
  const dataDir = resolveDataDir();
  const logsDir = path.join(dataDir, 'logs');
  const pidFile = path.join(dataDir, 'server.pid');
  const webDist = path.join(repoRoot, 'web', 'dist');
  const serverBin = path.join(
    repoRoot,
    'server',
    'bin',
    process.platform === 'win32' ? 'cert-monitor.exe' : 'cert-monitor',
  );

  if (!fs.existsSync(webDist)) {
    console.error(
      `未找到前端构建产物：${webDist}\n` +
        '后端只有在存在前端产物时才会注册静态路由，访问 / 会 404。\n' +
        '请先在项目根目录执行：npm run build',
    );
    process.exit(1);
  }
  if (!fs.existsSync(serverBin)) {
    console.error(
      `未找到后端构建产物：${serverBin}\n请先在项目根目录执行：npm run build`,
    );
    process.exit(1);
  }

  fs.mkdirSync(logsDir, { recursive: true });
  const removed = cleanupOldLogs(logsDir, logKeepDays);
  if (removed.length > 0) {
    console.log(`[日志] 已清理 ${removed.length} 份过期日志：${removed.join('、')}`);
  }

  let currentDay = dayString(new Date());
  let stdoutStream = null;
  let stderrStream = null;

  const openStreams = (day) => {
    stdoutStream = fs.createWriteStream(path.join(logsDir, `server-${day}.log`), { flags: 'a' });
    stderrStream = fs.createWriteStream(path.join(logsDir, `server-error-${day}.log`), { flags: 'a' });
  };
  const closeStreams = () => {
    stdoutStream?.end();
    stderrStream?.end();
    stdoutStream = null;
    stderrStream = null;
  };
  const writeLog = (stream, chunk) => {
    if (stream && !stream.destroyed) stream.write(chunk);
  };
  /** 守护进程自身的运行日志，同时写入当天日志文件 */
  const log = (message) => {
    const line = `[守护] ${message}\n`;
    writeLog(stdoutStream, line);
    process.stdout.write(line);
  };

  openStreams(currentDay);

  let stopping = false;
  let backoffMs = BACKOFF_START_MS;
  let currentChild = null;
  let childStartedAt = 0;
  const startedAt = new Date().toISOString();

  const writeState = () => {
    writePidFile(pidFile, {
      pid: process.pid,
      childPid: currentChild?.pid ?? null,
      startedAt,
      repoRoot,
      logDir: logsDir,
      node: process.version,
    });
  };

  const spawnChild = () => {
    const child = spawn(serverBin, [], {
      cwd: repoRoot,
      env: { ...process.env },
      stdio: ['ignore', 'pipe', 'pipe'],
      windowsHide: true,
    });
    currentChild = child;
    childStartedAt = Date.now();
    writeState();

    child.stdout.on('data', (chunk) => writeLog(stdoutStream, chunk));
    child.stderr.on('data', (chunk) => writeLog(stderrStream, chunk));

    child.on('error', (error) => {
      log(`服务进程启动失败：${error instanceof Error ? error.message : String(error)}`);
    });

    child.on('exit', (code, signal) => {
      currentChild = null;
      if (stopping) {
        log('服务已停止，守护进程退出');
        closeStreams();
        fs.rmSync(pidFile, { force: true });
        process.exit(0);
      }
      const aliveSeconds = Math.round((Date.now() - childStartedAt) / 1000);
      if (aliveSeconds >= HEALTHY_RUN_SECONDS) {
        backoffMs = BACKOFF_START_MS; // 稳定运行过，退避重新从头开始
      }
      log(
        `服务进程已退出（code=${code ?? 'null'}, signal=${signal ?? 'none'}），` +
          `${Math.round(backoffMs / 1000)} 秒后重启`,
      );
      setTimeout(() => {
        if (stopping) return;
        backoffMs = Math.min(backoffMs * BACKOFF_FACTOR, BACKOFF_MAX_MS);
        spawnChild();
      }, backoffMs);
    });

    log(`服务已启动（pid=${child.pid}），日志：${logsDir}`);
  };

  const handleSignal = (signal) => {
    if (stopping) return;
    stopping = true;
    log(`收到 ${signal}，正在停止服务...`);
    if (currentChild) {
      try {
        currentChild.kill('SIGTERM');
      } catch {
        // 进程可能已经退出，忽略
      }
    }
    setTimeout(() => {
      closeStreams();
      fs.rmSync(pidFile, { force: true });
      process.exit(0);
    }, 1500);
  };
  process.on('SIGINT', () => handleSignal('SIGINT'));
  process.on('SIGTERM', () => handleSignal('SIGTERM'));

  // 跨天时切换日志文件
  setInterval(() => {
    const day = dayString(new Date());
    if (day === currentDay) return;
    log(`日志按天切分：${currentDay} -> ${day}`);
    closeStreams();
    currentDay = day;
    openStreams(day);
    const old = cleanupOldLogs(logsDir, logKeepDays);
    if (old.length > 0) {
      writeLog(stdoutStream, `[日志] 已清理 ${old.length} 份过期日志：${old.join('、')}\n`);
    }
  }, DAY_CHECK_INTERVAL_MS);

  writeState();
  spawnChild();

  // 守护进程常驻，等待子进程退出事件驱动重启
  await new Promise(() => {});
}

async function main() {
  const options = parseArgs(process.argv.slice(2));
  if (options.help) {
    printUsage();
    return;
  }

  const keepRaw =
    options.logKeepDays ??
    Number.parseInt(process.env.MON_LOG_KEEP_DAYS ?? yamlConfig.mon_log_keep_days ?? '', 10);
  const logKeepDays = Number.isFinite(keepRaw) ? keepRaw : DEFAULT_LOG_KEEP_DAYS;

  const dataDir = resolveDataDir();
  const pidFile = path.join(dataDir, 'server.pid');

  if (options.stop) {
    await stopService(pidFile);
    return;
  }
  if (options.status) {
    showStatus(pidFile);
    return;
  }
  if (options.detach) {
    const args = process.argv.slice(2).filter((arg) => arg !== '--detach' && arg !== '-d');
    await detachSelf(args, logKeepDays);
    return;
  }

  await runSupervisor(logKeepDays);
}

try {
  await main();
} catch (error) {
  console.error(`[守护] 失败：${error instanceof Error ? error.message : String(error)}`);
  process.exitCode = 1;
}
