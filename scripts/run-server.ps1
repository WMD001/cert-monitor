<#
.SYNOPSIS
  以守护方式启动证书监控服务（Windows 包装脚本）。

.DESCRIPTION
  调用 node scripts/run-server.mjs：
  - 子进程退出后自动重启（退避间隔至少 10 秒并逐次增大）
  - 日志按天切分到 data\logs\server-YYYY-MM-DD.log 与 server-error-YYYY-MM-DD.log
  - 超过保留天数的旧日志会被自动清理
  - pid 文件记录在 data\server.pid

  启动前会检查前端构建产物 web\dist 是否存在，缺失时报错提示先执行 npm run build。

.EXAMPLE
  .\scripts\run-server.ps1                # 前台运行守护进程
.EXAMPLE
  .\scripts\run-server.ps1 -Detach        # 后台运行，立即返回
.EXAMPLE
  .\scripts\run-server.ps1 -Stop          # 停止服务
.EXAMPLE
  .\scripts\run-server.ps1 -Status        # 查看运行状态
#>
[CmdletBinding()]
param(
  # 后台运行守护进程并立即返回
  [switch]$Detach,
  # 停止正在运行的服务
  [switch]$Stop,
  # 查看服务运行状态
  [switch]$Status,
  # 日志保留天数，默认 30
  [int]$LogKeepDays = 30
)

$ErrorActionPreference = 'Stop'

$scriptDir = $PSScriptRoot
if (-not $scriptDir) { $scriptDir = Split-Path -Parent $MyInvocation.MyCommand.Path }
$runScript = Join-Path $scriptDir 'run-server.mjs'

if (-not (Test-Path -LiteralPath $runScript)) {
  throw "找不到守护脚本：$runScript"
}

$nodeCmd = Get-Command node -ErrorAction SilentlyContinue
if (-not $nodeCmd) {
  throw '未找到 node 命令，请先安装 Node.js（要求 >= 22.13.0；守护脚本本身用 node 跑，服务本体是 Go 可执行文件）'
}

$nodeArgs = @($runScript, '--log-keep-days', "$LogKeepDays")
if ($Detach) { $nodeArgs += '--detach' }
if ($Stop) { $nodeArgs += '--stop' }
if ($Status) { $nodeArgs += '--status' }

# 原生命令的 stderr 在 PowerShell 5.1 下会被当成错误记录，这里临时放宽再按退出码判断
$previousPreference = $ErrorActionPreference
$ErrorActionPreference = 'Continue'
try {
  & $nodeCmd.Source @nodeArgs
  $exitCode = $LASTEXITCODE
} finally {
  $ErrorActionPreference = $previousPreference
}

if ($exitCode -ne 0) {
  throw "守护脚本执行失败，退出码：$exitCode"
}
