<#
.SYNOPSIS
  前台启动证书监控服务（Windows 包装脚本）。

.DESCRIPTION
  直接启动 Go 后端 server\bin\cert-monitor.exe，额外参数原样透传。
  开机自启与异常重启由 Windows 计划任务（scripts\install-task.ps1）负责，
  日志输出由启动方重定向或收集。

.EXAMPLE
  .\scripts\run-server.ps1
.EXAMPLE
  .\scripts\run-server.ps1 help
#>
[CmdletBinding()]
param(
  [Parameter(ValueFromRemainingArguments = $true)]
  [string[]]$ServerArgs = @()
)

$ErrorActionPreference = 'Stop'

$scriptDir = $PSScriptRoot
if (-not $scriptDir) { $scriptDir = Split-Path -Parent $MyInvocation.MyCommand.Path }
$repoRoot = Split-Path -Parent $scriptDir
$bin = Join-Path $repoRoot 'server\bin\cert-monitor.exe'

if (-not (Test-Path -LiteralPath $bin)) {
  throw "找不到后端可执行文件：$bin`n请先执行 .\scripts\build-server.ps1 构建后端。"
}
if (-not (Test-Path -LiteralPath (Join-Path $repoRoot 'web\dist\index.html'))) {
  throw '缺少前端构建产物 web\dist\index.html，请先在 web\ 目录执行 npm ci && npm run build。'
}

$previousPreference = $ErrorActionPreference
$ErrorActionPreference = 'Continue'
try {
  & $bin @ServerArgs
  $exitCode = $LASTEXITCODE
} finally {
  $ErrorActionPreference = $previousPreference
}

if ($exitCode -ne 0) {
  throw "服务启动失败，退出码：$exitCode"
}
