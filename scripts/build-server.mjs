#!/usr/bin/env node
/**
 * 构建 Go 后端。
 *
 * 把 server/cmd/cert-monitor 编译成 server/bin/cert-monitor（Windows 上带 .exe），
 * 产物路径与 systemd 单元、守护脚本保持一致。
 *
 * 用法：
 *   node scripts/build-server.mjs              # 构建
 *   node scripts/build-server.mjs --debug      # 带调试信息（不裁剪符号）
 */

import fs from 'node:fs';
import path from 'node:path';
import process from 'node:process';
import { spawnSync } from 'node:child_process';

const scriptDir = import.meta.dirname;
const repoRoot = path.resolve(scriptDir, '..');
const serverDir = path.join(repoRoot, 'server');
const outDir = path.join(serverDir, 'bin');
const outFile = path.join(outDir, process.platform === 'win32' ? 'cert-monitor.exe' : 'cert-monitor');

const debug = process.argv.includes('--debug');

/** Go 最低版本要求：与 server/go.mod 的 go 指令一致 */
const MIN_GO_VERSION = '1.23.0';

function parseVersion(raw) {
  const cleaned = String(raw).replace(/^go/, '');
  const parts = cleaned.split('.').map((part) => Number.parseInt(part, 10));
  return [parts[0] ?? 0, parts[1] ?? 0, parts[2] ?? 0];
}

/** 判断 Go 版本是否满足要求 */
function versionOk(raw) {
  const [major, minor, patch] = parseVersion(raw);
  const [wantMajor, wantMinor, wantPatch] = parseVersion(MIN_GO_VERSION);
  if (major !== wantMajor) return major > wantMajor;
  if (minor !== wantMinor) return minor > wantMinor;
  return patch >= wantPatch;
}

function findGo() {
  // `go version` 的输出带平台后缀，用 `go env GOVERSION` 拿纯版本号更稳
  const probe = spawnSync('go', ['env', 'GOVERSION'], { encoding: 'utf8' });
  if (probe.error || !probe.stdout) return null;
  return probe.stdout.trim();
}

const version = findGo();
if (!version) {
  console.error(
    '错误：未找到 go 命令。\n' +
      `后端已从 TypeScript 改为 Go 实现，构建需要 Go ${MIN_GO_VERSION} 或更高版本。\n` +
      '安装方式：https://go.dev/dl/ （Linux 下 install.sh 会自动安装）',
  );
  process.exit(1);
}

if (!versionOk(version)) {
  console.error(
    `错误：Go 版本过低（${version}），需要 >= ${MIN_GO_VERSION}。\n` +
      '请到 https://go.dev/dl/ 下载新版本后重试。',
  );
  process.exit(1);
}

fs.mkdirSync(outDir, { recursive: true });

const args = [
  '-C',
  serverDir,
  'build',
  '-trimpath',
  ...(debug ? [] : ['-ldflags', '-s -w']),
  '-o',
  outFile,
  './cmd/cert-monitor',
];

console.log(`[构建] Go ${version} -> ${path.relative(repoRoot, outFile)}`);

const result = spawnSync('go', args, { stdio: 'inherit', cwd: repoRoot });
if (result.error) {
  console.error(`[构建] 调用 go 失败：${result.error.message}`);
  process.exit(1);
}
if (result.status !== 0) {
  console.error(`[构建] 失败（退出码 ${result.status}）`);
  process.exit(result.status ?? 1);
}

console.log('[构建] 后端构建完成');
