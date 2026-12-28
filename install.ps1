<#
.SYNOPSIS
  证书监控 —— 一键安装并运行（Windows）。

.DESCRIPTION
  拉取源码、安装依赖、构建前端与后端、启动服务。
  在全新 Windows 机器上跑这一条就够了。

  首次运行需要安装 Node.js（>= 22.13.0）、Go（>= 1.23）与 Git。
  缺 Go 时脚本会自动下载官方压缩包装到用户目录。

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

# ---------------------------------------------------------------- Go 工具链
# 后端已改为 Go 实现，构建需要一个 >= 1.23 的工具链。
$MinGoMajor = 1
$MinGoMinor = 23

function Get-GoVersion {
  $cmd = Get-Command go -ErrorAction SilentlyContinue
  if (-not $cmd) { return $null }
  $prev = $ErrorActionPreference
  $ErrorActionPreference = 'Continue'
  try {
    $raw = & $cmd.Source env GOVERSION 2>$null
  } catch {
    return $null
  } finally {
    $ErrorActionPreference = $prev
  }
  if (-not $raw) { return $null }
  return ([string]($raw | Select-Object -First 1)).Trim()
}

function Test-GoVersion([string]$version) {
  if (-not $version) { return $false }
  $clean = $version -replace '^go', ''
  $parts = $clean.Split('.')
  if ($parts.Count -lt 2) { return $false }
  $major = [int]$parts[0]
  $minor = [int]$parts[1]
  if ($major -ne $MinGoMajor) { return $major -gt $MinGoMajor }
  return $minor -ge $MinGoMinor
}

function Install-Go {
  Write-Host "    正在下载 Go 工具链..." -ForegroundColor Cyan
  $arch = if ([System.Environment]::Is64BitOperatingSystem) { 'amd64' } else { '386' }
  $targetRoot = Join-Path $env:USERPROFILE '.local'
  $zipPath = Join-Path $env:TEMP 'go-toolchain.zip'

  try {
    $versionText = Invoke-RestMethod -Uri 'https://go.dev/VERSION?m=text' -TimeoutSec 30
    $version = (([string]$versionText) -split "`r?`n")[0].Trim()
  } catch {
    Fail "获取 Go 最新版本失败：$($_.Exception.Message)"
  }

  $archive = "$version.windows-$arch.zip"
  Write-Host "    下载 $archive" -ForegroundColor Cyan
  try {
    Invoke-WebRequest -Uri "https://go.dev/dl/$archive" -OutFile $zipPath -UseBasicParsing -TimeoutSec 600
  } catch {
    Fail "Go 下载失败：$($_.Exception.Message)"
  }

  New-Item -ItemType Directory -Force -Path $targetRoot | Out-Null
  Expand-Archive -LiteralPath $zipPath -DestinationPath $targetRoot -Force
  if (Test-Path -LiteralPath $zipPath) { [System.IO.File]::Delete($zipPath) }

  $goBin = Join-Path $targetRoot 'go\bin'
  if (-not (Test-Path (Join-Path $goBin 'go.exe'))) {
    Fail 'Go 解压后未找到 go.exe，请手动安装 Go 后重试'
  }
  $env:PATH = "$goBin;$env:PATH"
  Write-Host "    Go 已安装到 $goBin" -ForegroundColor Green
}

$goVersion = Get-GoVersion
if (-not (Test-GoVersion $goVersion)) {
  if ($goVersion) {
    Write-Host "    当前 Go 版本过低：$goVersion，需要 >= $MinGoMajor.$MinGoMinor" -ForegroundColor Yellow
  } else {
    Write-Host '    未找到 Go 工具链' -ForegroundColor Yellow
  }
  Install-Go
  $goVersion = Get-GoVersion
  if (-not (Test-GoVersion $goVersion)) {
    Fail "Go 安装后仍不满足要求（当前：$goVersion，需要 >= $MinGoMajor.$MinGoMinor）"
  }
}
Write-Host "    Go $goVersion"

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
    # 没有守护脚本时直接拉起编译好的 Go 可执行文件
    $serverBin = Join-Path $projectDir 'server\bin\cert-monitor.exe'
    if (-not (Test-Path -LiteralPath $serverBin)) {
      Fail "未找到后端构建产物：$serverBin"
    }
    Start-Process -FilePath $serverBin `
      -WorkingDirectory $projectDir `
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
