<#
.SYNOPSIS
  证书监控 —— 一键安装并运行（Windows）。

.DESCRIPTION
  拉取源码、安装依赖、构建前端与后端、启动服务。
  在全新 Windows 机器上跑这一条就够了。

  首次运行需要安装 Node.js（>= 22.13.0）与 Git。

.EXAMPLE
  # 全新机器，一行命令拉取并跑起来
  irm https://raw.githubusercontent.com/WMD001/cert-monitor/main/install.ps1 | iex

.EXAMPLE
  # 已经 clone 下来了，在仓库目录里跑
  git clone https://github.com/WMD001/cert-monitor.git $env:USERPROFILE\cert-monitor
  cd $env:USERPROFILE\cert-monitor
  .\install.ps1

.EXAMPLE
  # 私有仓库：带 token 一行命令（脚本自己会去 clone）
  irm -Headers @{ Authorization = "token $env:GITHUB_TOKEN" } `
    https://raw.githubusercontent.com/WMD001/cert-monitor/main/install.ps1 | iex

.EXAMPLE
  # 指定安装目录与端口
  .\install.ps1 -InstallDir D:\apps\cert-monitor -Port 3100

.PARAMETER InstallDir
  安装目录，默认 %USERPROFILE%\cert-monitor

.PARAMETER Port
  服务端口，默认 3000

.PARAMETER HostAddress
  监听地址，默认 127.0.0.1（要让内网访问改成 0.0.0.0）

.PARAMETER RepoUrl
  源码仓库地址

.PARAMETER Branch
  拉取的分支，默认 main

.PARAMETER NoStart
  只安装不启动

.PARAMETER NoDaemon
  不使用守护脚本，直接前台启动
#>
[CmdletBinding()]
param(
  [string]$InstallDir = '',
  [int]$Port = 3000,
  [string]$HostAddress = '127.0.0.1',
  [string]$RepoUrl = 'https://github.com/WMD001/cert-monitor.git',
  [string]$Branch = 'main',
  [switch]$NoStart,
  [switch]$NoDaemon
)

$ErrorActionPreference = 'Stop'

function Write-Step($message) { Write-Host "==> $message" -ForegroundColor Cyan }
function Fail($message) { Write-Host "错误：$message" -ForegroundColor Red; exit 1 }

# 原生命令（git / npm）会把进度写到 stderr，
# 在 ErrorActionPreference=Stop 下会被当成致命错误，这里单独跑并看退出码
function Invoke-Native {
  param([string]$Label, [scriptblock]$Command)
  $prev = $ErrorActionPreference
  $ErrorActionPreference = 'Continue'
  $code = 0
  try {
    & $Command
    $code = $LASTEXITCODE
  }
  finally {
    $ErrorActionPreference = $prev
  }
  if ($code -ne 0) { Fail "$Label 失败（退出码 $code）" }
}

if (-not $InstallDir) {
  $InstallDir = Join-Path $env:USERPROFILE 'cert-monitor'
}

# ---------------------------------------------------------------- 环境检查
Write-Step '检查运行环境'

$nodeCmd = Get-Command node -ErrorAction SilentlyContinue
if (-not $nodeCmd) {
  Fail '未找到 node，请先安装 Node.js（要求 >= 22.13.0，node:sqlite 从该版本起无需 --experimental-sqlite 标志）'
}

$nodeVersion = node --version
$parts = $nodeVersion.TrimStart('v').Split('.')
if ([int]$parts[0] -lt 22 -or ([int]$parts[0] -eq 22 -and [int]$parts[1] -lt 13)) {
  Fail "Node 版本过低：$nodeVersion，需要 >= 22.13.0"
}
Write-Host "    Node $nodeVersion"

$npmCmd = Get-Command npm -ErrorAction SilentlyContinue
if (-not $npmCmd) { Fail '未找到 npm' }

$gitCmd = Get-Command git -ErrorAction SilentlyContinue

# ---------------------------------------------------------------- 取得源码
$isRepo = (Test-Path 'package.json') -and (Test-Path 'server') -and (Test-Path 'web')
if ($isRepo) {
  Write-Step '当前目录就是项目源码，跳过拉取'
  $projectDir = (Get-Location).Path
}
else {
  Write-Step "拉取源码到 $InstallDir"
  if (-not $gitCmd) { Fail '需要 git 才能拉取源码，请先安装 Git for Windows' }
  if (Test-Path (Join-Path $InstallDir '.git')) {
    Invoke-Native 'git pull' { git -C $InstallDir pull --ff-only }
  }
  else {
    New-Item -ItemType Directory -Force -Path $InstallDir | Out-Null
    Invoke-Native 'git clone' { git clone --depth 1 --branch $Branch $RepoUrl $InstallDir }
  }
  $projectDir = $InstallDir
}

Push-Location $projectDir
try {
  # ---------------------------------------------------------------- 安装依赖
  Write-Step '安装依赖'
  if (Test-Path 'package-lock.json') {
    Invoke-Native 'npm ci' { npm ci --no-audit --no-fund }
  }
  else {
    Invoke-Native 'npm install' { npm install --no-audit --no-fund }
  }

  # ---------------------------------------------------------------- 构建
  Write-Step '构建（前端产物必须先于后端启动，否则访问 / 会 404）'
  Invoke-Native 'npm run build' { npm run build }

  # ---------------------------------------------------------------- 启动
  if ($NoStart) {
    Write-Step '已按要求跳过启动'
    exit 0
  }

  $env:PORT = "$Port"
  $env:HOST = $HostAddress

  Write-Step '启动服务'
  if ($NoDaemon) {
    Write-Host '    前台启动，Ctrl+C 结束'
    npm start
    exit 0
  }

  $runScript = Join-Path $projectDir 'scripts\run-server.ps1'
  if (Test-Path $runScript) {
    Invoke-Native '守护脚本启动' { powershell -ExecutionPolicy Bypass -File $runScript -Detach }
  }
  else {
    $node = $nodeCmd.Source
    Start-Process -FilePath $node `
      -ArgumentList '--no-warnings=ExperimentalWarning', 'dist/index.js' `
      -WorkingDirectory (Join-Path $projectDir 'server') `
      -RedirectStandardOutput (Join-Path $projectDir 'data\server.log') `
      -RedirectStandardError (Join-Path $projectDir 'data\server-error.log') `
      -WindowStyle Hidden | Out-Null
  }

  Start-Sleep -Seconds 3
  $health = $null
  try {
    $health = Invoke-RestMethod -Uri "http://127.0.0.1:$Port/api/health" -TimeoutSec 10
  }
  catch {
    $health = $null
  }

  Write-Host ''
  Write-Host '完成。' -ForegroundColor Green
  Write-Host "  访问：http://127.0.0.1:$Port"
  Write-Host "  查看状态：$runScript -Status"
  Write-Host "  查看日志：Get-Content `"$projectDir\data\logs\server-$(Get-Date -Format yyyy-MM-dd).log`" -Encoding UTF8 -Tail 50"
  Write-Host "  停止服务：$runScript -Stop"
  if ($health) {
    Write-Host "  健康检查：$($health | ConvertTo-Json -Compress)"
  }
  else {
    Write-Host '  健康检查暂时没通过，请查看日志确认原因' -ForegroundColor Yellow
  }
}
finally {
  Pop-Location
}
