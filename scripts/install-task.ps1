<#
.SYNOPSIS
  把证书监控服务注册为 Windows 登录时自动启动的计划任务。

.DESCRIPTION
  用任务计划程序（Register-ScheduledTask）注册登录触发的任务，
  任务执行 scripts\run-server.ps1，即以守护方式运行后端服务。

  本脚本可重复执行：已存在同名任务时会被覆盖（-Force）。

  卸载任务：
    powershell -ExecutionPolicy Bypass -File scripts\install-task.ps1 -Uninstall

.EXAMPLE
  .\scripts\install-task.ps1
.EXAMPLE
  .\scripts\install-task.ps1 -TaskName CertMonitorServer
.EXAMPLE
  .\scripts\install-task.ps1 -Uninstall
#>
[CmdletBinding()]
param(
  # 计划任务名称
  [string]$TaskName = 'CertMonitorServer',
  # 卸载已注册的任务
  [switch]$Uninstall
)

$ErrorActionPreference = 'Stop'

$scriptDir = $PSScriptRoot
if (-not $scriptDir) { $scriptDir = Split-Path -Parent $MyInvocation.MyCommand.Path }
$repoRoot = Split-Path -Parent $scriptDir
$runScript = Join-Path $scriptDir 'run-server.ps1'

function Write-Info([string]$Message) {
  Write-Host "[安装] $Message"
}

function Write-Fail([string]$Message) {
  Write-Host "[安装] 失败：$Message" -ForegroundColor Red
}

# ---------------------------------------------------------------- 卸载 ----
if ($Uninstall) {
  $existing = Get-ScheduledTask -TaskName $TaskName -ErrorAction SilentlyContinue
  if (-not $existing) {
    Write-Info "计划任务「$TaskName」不存在，无需卸载"
    return
  }
  try {
    Unregister-ScheduledTask -TaskName $TaskName -Confirm:$false
    Write-Info "计划任务「$TaskName」已卸载"
  } catch {
    Write-Fail "卸载计划任务时出错：$($_.Exception.Message)"
    Write-Host "请以管理员身份重试，或在「任务计划程序」里手动删除该任务。"
    exit 1
  }
  return
}

# ------------------------------------------------------------ 前置检查 ----
if (-not (Get-Command Register-ScheduledTask -ErrorAction SilentlyContinue)) {
  Write-Fail '当前系统缺少任务计划程序命令（ScheduledTasks 模块），请在 Windows 8 以上系统上执行。'
  exit 1
}

if (-not (Test-Path -LiteralPath $runScript)) {
  Write-Fail "找不到启动脚本：$runScript"
  exit 1
}

$nodeCmd = Get-Command node -ErrorAction SilentlyContinue
if (-not $nodeCmd) {
  Write-Fail '未找到 node 命令，请先安装 Node.js（要求 >= 22.13.0）后再注册自启动任务。'
  exit 1
}

$webDist = Join-Path $repoRoot 'web\dist'
if (-not (Test-Path -LiteralPath $webDist)) {
  Write-Fail "未找到前端构建产物：$webDist"
  Write-Host '请先在项目根目录执行 npm run build，再重新注册自启动任务（否则服务启动后访问 / 会 404）。'
  exit 1
}

$serverBin = Join-Path $repoRoot 'server\bin\cert-monitor.exe'
if (-not (Test-Path -LiteralPath $serverBin)) {
  Write-Fail "未找到后端构建产物：$serverBin"
  Write-Host '请先在项目根目录执行 npm run build，再重新注册自启动任务。'
  exit 1
}

# ------------------------------------------------------------ 注册任务 ----
$user = if ($env:USERDOMAIN) { "$env:USERDOMAIN\$env:USERNAME" } else { $env:USERNAME }
$taskDescription = '证书监控服务：登录后自动以守护方式启动（logs 见 data\logs）'

try {
  $action = New-ScheduledTaskAction `
    -Execute 'powershell.exe' `
    -Argument "-NoProfile -ExecutionPolicy Bypass -WindowStyle Hidden -File `"$runScript`"" `
    -WorkingDirectory $repoRoot

  $trigger = New-ScheduledTaskTrigger -AtLogOn -User $user

  $principal = New-ScheduledTaskPrincipal -UserId $user -LogonType Interactive -RunLevel Limited

  $settings = New-ScheduledTaskSettingsSet `
    -AllowStartIfOnBatteries `
    -DontStopIfGoingOnBatteries `
    -StartWhenAvailable `
    -RestartCount 3 `
    -RestartInterval (New-TimeSpan -Minutes 1) `
    -ExecutionTimeLimit ([TimeSpan]::Zero) `
    -MultipleInstances IgnoreNew

  Register-ScheduledTask `
    -TaskName $TaskName `
    -Action $action `
    -Trigger $trigger `
    -Principal $principal `
    -Settings $settings `
    -Description $taskDescription `
    -Force | Out-Null
} catch {
  Write-Fail "注册计划任务时出错：$($_.Exception.Message)"
  Write-Host '请确认当前终端具备管理员权限，且任务计划程序服务（Schedule）已启动。'
  exit 1
}

Write-Info "计划任务「$TaskName」已注册（登录时自动启动，用户：$user）"
Write-Host ''
Write-Host '后续操作：'
Write-Host "  立即启动：powershell -ExecutionPolicy Bypass -File `"$runScript`""
Write-Host "  停止服务：powershell -ExecutionPolicy Bypass -File `"$runScript`" -Stop"
Write-Host "  查看状态：powershell -ExecutionPolicy Bypass -File `"$runScript`" -Status"
Write-Host "  卸载任务：powershell -ExecutionPolicy Bypass -File `"$runScript`" -Uninstall"
Write-Host ''
Write-Host "日志目录：$(Join-Path $repoRoot 'data\logs')"
