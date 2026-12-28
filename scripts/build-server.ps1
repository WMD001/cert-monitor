<#
.SYNOPSIS
  构建 Go 后端为 server\bin\cert-monitor.exe。

.EXAMPLE
  .\scripts\build-server.ps1
.EXAMPLE
  .\scripts\build-server.ps1 -DebugBuild
#>
[CmdletBinding()]
param(
  # 带调试信息（不裁剪符号）
  [switch]$DebugBuild
)

$ErrorActionPreference = 'Stop'

$scriptDir = $PSScriptRoot
if (-not $scriptDir) { $scriptDir = Split-Path -Parent $MyInvocation.MyCommand.Path }
$repoRoot = Split-Path -Parent $scriptDir
$serverDir = Join-Path $repoRoot 'server'
$outDir = Join-Path $serverDir 'bin'
$outFile = Join-Path $outDir 'cert-monitor.exe'

$goCmd = Get-Command go -ErrorAction SilentlyContinue
if (-not $goCmd) {
  throw '未找到 go 命令。构建后端需要 Go 1.23 或更高版本，安装方式：https://go.dev/dl/'
}

$goVersion = (& go env GOVERSION).Trim()
$versionPart = $goVersion -replace '^go', ''
$parts = $versionPart -split '\.'
$major = 0
$minor = 0
if ($parts.Count -ge 1) { $major = [int]($parts[0] -replace '\D', '') }
if ($parts.Count -ge 2) { $minor = [int]($parts[1] -replace '\D', '') }
if ($major -lt 1 -or ($major -eq 1 -and $minor -lt 23)) {
  throw "Go 版本过低（$goVersion），需要 >= 1.23。"
}

New-Item -ItemType Directory -Force -Path $outDir | Out-Null
$buildArgs = @('-C', $serverDir, 'build', '-trimpath')
if (-not $DebugBuild) { $buildArgs += @('-ldflags', '-s -w') }
$buildArgs += @('-o', $outFile, './cmd/cert-monitor')

Write-Host "[构建] Go $goVersion -> server\bin\cert-monitor.exe"
& go @buildArgs
if ($LASTEXITCODE -ne 0) {
  throw "后端构建失败，退出码：$LASTEXITCODE"
}
Write-Host '[构建] 后端构建完成'
