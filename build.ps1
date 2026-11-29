# 跨平台构建脚本（Windows PowerShell 5.1+）
param(
    [string]$Version = "",
    [string]$OutDir = "dist"
)

$ErrorActionPreference = "Stop"
Set-Location $PSScriptRoot

if (-not $Version) {
    try { $Version = (git describe --tags --always --dirty 2>$null) } catch { $Version = "dev" }
    if (-not $Version) { $Version = "dev" }
}
$commit = "none"
try { $commit = (git rev-parse --short HEAD 2>$null) } catch {}
$buildTime = (Get-Date).ToUniversalTime().ToString("yyyy-MM-ddTHH:mm:ssZ")
$ldflags = "-s -w -X main.version=$Version -X main.commit=$commit -X main.buildTime=$buildTime"

New-Item -ItemType Directory -Force -Path $OutDir | Out-Null
$targets = @(
    @("linux", "amd64", ""),
    @("linux", "arm64", ""),
    @("linux", "arm", "7"),
    @("linux", "386", ""),
    @("windows", "amd64", ""),
    @("windows", "arm64", ""),
    @("darwin", "amd64", ""),
    @("darwin", "arm64", ""),
    @("freebsd", "amd64", "")
)

Write-Host "版本: $Version ($commit)"
$env:CGO_ENABLED = "0"
foreach ($t in $targets) {
    $os = $t[0]; $arch = $t[1]; $goarm = $t[2]
    $name = "cfnat_${Version}_${os}_${arch}"
    $bin = Join-Path $OutDir $name
    if ($os -eq "windows") { $bin += ".exe" }
    Write-Host "  -> $os/$arch$goarm"
    $env:GOOS = $os; $env:GOARCH = $arch
    if ($goarm) { $env:GOARM = $goarm } else { Remove-Item Env:GOARM -ErrorAction SilentlyContinue }
    & go build -trimpath -ldflags $ldflags -o $bin .
    if ($LASTEXITCODE -ne 0) { throw "构建 $os/$arch 失败" }
}

Get-ChildItem $OutDir -Filter "cfnat_*" | ForEach-Object {
    $hash = (Get-FileHash $_.FullName -Algorithm SHA256).Hash.ToLower()
    "$hash  $($_.Name)"
} | Set-Content (Join-Path $OutDir "checksums.txt") -Encoding ASCII
Write-Host "完成，输出在 $OutDir/"
