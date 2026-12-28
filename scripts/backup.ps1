<#
.SYNOPSIS
  证书监控数据库备份（Windows 包装脚本）。

.DESCRIPTION
  调用 node scripts/backup.mjs 生成单文件一致性快照，并只保留最近 N 份。
  备份走 SQLite 的 VACUUM INTO，数据库处于 WAL 模式、服务运行中也能备份。

.EXAMPLE
  .\scripts\backup.ps1
.EXAMPLE
  .\scripts\backup.ps1 -Keep 30
.EXAMPLE
  .\scripts\backup.ps1 -Out D:\backup\cert-monitor.db
#>
[CmdletBinding()]
param(
  # 保留最近多少份备份
  [int]$Keep = 14,
  # 备份输出路径，默认 <仓库>\data\backups\cert-monitor-<时间戳>.db
  [string]$Out = '',
  # 被备份的数据库文件，默认取 cert-monitor.yml / MON_DB_PATH / MON_DATA_DIR，其次 <应用目录>\data\cert-monitor.db
  [string]$DbPath = ''
)

$ErrorActionPreference = 'Stop'

$scriptDir = $PSScriptRoot
if (-not $scriptDir) { $scriptDir = Split-Path -Parent $MyInvocation.MyCommand.Path }
$backupScript = Join-Path $scriptDir 'backup.mjs'

if (-not (Test-Path -LiteralPath $backupScript)) {
  throw "找不到备份脚本：$backupScript"
}

$nodeCmd = Get-Command node -ErrorAction SilentlyContinue
if (-not $nodeCmd) {
  throw '未找到 node 命令，请先安装 Node.js（要求 >= 22.13.0，node:sqlite 从该版本起无需额外 flag）'
}

$nodeArgs = @($backupScript, '--keep', "$Keep")
if ($Out) { $nodeArgs += @('--out', $Out) }
if ($DbPath) { $nodeArgs += @('--db', $DbPath) }

# 原生命令的 stderr 在 PowerShell 5.1 下会被当成错误记录，这里临时放宽再按退出码判断
$previousPreference = $ErrorActionPreference
$ErrorActionPreference = 'Continue'
try {
  & $nodeCmd.Source --no-warnings=ExperimentalWarning @nodeArgs
  $exitCode = $LASTEXITCODE
} finally {
  $ErrorActionPreference = $previousPreference
}

if ($exitCode -ne 0) {
  throw "备份脚本执行失败，退出码：$exitCode"
}
