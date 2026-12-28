<#
.SYNOPSIS
  证书监控数据库备份（Windows 包装脚本）。

.DESCRIPTION
  调用 Go 后端 server\bin\cert-monitor.exe 的 backup 子命令，
  以 VACUUM INTO 生成单文件一致性快照，校验完整性并按配置清理旧备份。

.EXAMPLE
  .\scripts\backup.ps1
.EXAMPLE
  .\scripts\backup.ps1 -Keep 30
.EXAMPLE
  .\scripts\backup.ps1 -Out D:\backup\cert-monitor.db
#>
[CmdletBinding()]
param(
  # 保留最近多少份备份；不传时沿用 cert-monitor.yml / MON_BACKUP_KEEP
  [int]$Keep = -1,
  # 备份输出路径，默认 <数据目录>\backups\cert-monitor-<时间戳>.db
  [string]$Out = '',
  # 被备份的数据库文件，默认取 cert-monitor.yml / MON_DB_PATH / MON_DATA_DIR
  [string]$DbPath = ''
)

$ErrorActionPreference = 'Stop'

$scriptDir = $PSScriptRoot
if (-not $scriptDir) { $scriptDir = Split-Path -Parent $MyInvocation.MyCommand.Path }
$repoRoot = Split-Path -Parent $scriptDir
$bin = Join-Path $repoRoot 'server\bin\cert-monitor.exe'

if (-not (Test-Path -LiteralPath $bin)) {
  throw "找不到后端可执行文件：$bin`n请先执行 .\scripts\build-server.ps1 构建后端。"
}

$cmdArgs = @('backup')
if ($Keep -ge 0) { $cmdArgs += @('--keep', "$Keep") }
if ($Out) { $cmdArgs += @('--out', $Out) }
if ($DbPath) { $cmdArgs += @('--db', $DbPath) }

# 原生命令的 stderr 在 PowerShell 5.1 下会被当成错误记录，这里临时放宽再按退出码判断
$previousPreference = $ErrorActionPreference
$ErrorActionPreference = 'Continue'
try {
  & $bin @cmdArgs
  $exitCode = $LASTEXITCODE
} finally {
  $ErrorActionPreference = $previousPreference
}

if ($exitCode -ne 0) {
  throw "备份失败，退出码：$exitCode"
}
