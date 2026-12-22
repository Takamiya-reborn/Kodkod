# Kodkod build script
# Usage:
#   .\build.ps1           # build release -> kodkod.exe (default)
#   .\build.ps1 debug     # build debug -> kodkod_debug.exe
#
# Third-party dependencies (no binaries committed in repo):
#   dnscrypt-proxy: official source built via `go build`  (submodule dnscrypt-proxy)
#   WinDivert:      official release zip downloaded       (basil00/WinDivert)
param(
    [string]$Mode = "release"
)

$ErrorActionPreference = "Stop"
$suffix = ""
if ($Mode -ieq "debug") {
    $suffix = "_debug"
}
$exeName = "kodkod$suffix.exe"

# ---- 1. Stop running exe (avoid file locks / ~ backup files) ----
$exePath = Join-Path $PSScriptRoot $exeName
$running = Get-Process | Where-Object { $_.Path -eq $exePath } -ErrorAction SilentlyContinue
if ($running) {
    Write-Host "[1/5] Stopping $exeName (pid $($running.Id))..."
    $running | Stop-Process -Force
    Start-Sleep -Seconds 1
} else {
    Write-Host "[1/5] No running instance."
}

# ---- 2. Fetch third-party sources ----
Write-Host "[2/5] Updating submodule dnscrypt-proxy ..."
git submodule update --init

$winDivertDir = Join-Path $PSScriptRoot ".tmp\windivert"
$winDivertDll = Join-Path $winDivertDir "WinDivert.dll"
if (-not (Test-Path $winDivertDll)) {
    Write-Host "Downloading WinDivert 2.2.2 (official release)..."
    $zip = Join-Path $winDivertDir "WinDivert-2.2.2-A.zip"
    New-Item -ItemType Directory -Force -Path $winDivertDir | Out-Null
    Invoke-WebRequest -Uri "https://github.com/basil00/WinDivert/releases/download/v2.2.2/WinDivert-2.2.2-A.zip" -OutFile $zip
    Expand-Archive -Path $zip -DestinationPath $winDivertDir -Force
    Copy-Item "$winDivertDir\WinDivert-2.2.2-A\x64\WinDivert.dll" $winDivertDir
    Copy-Item "$winDivertDir\WinDivert-2.2.2-A\x64\WinDivert64.sys" $winDivertDir
    Copy-Item "$winDivertDir\WinDivert-2.2.2-A\x86\WinDivert32.sys" $winDivertDir
    Remove-Item $winDivertDir\WinDivert-2.2.2-A -Recurse -Force
    Remove-Item $zip -Force
}

# ---- 3. Build dnscrypt-proxy from official source ----
Write-Host "[3/5] Building dnscrypt-proxy ..."
$dnscryptSrc = Join-Path $PSScriptRoot "dnscrypt-proxy\dnscrypt-proxy"
$runtimeDir = Join-Path $PSScriptRoot "build\runtime\dnscrypt-proxy"
New-Item -ItemType Directory -Force -Path $runtimeDir | Out-Null
Push-Location $dnscryptSrc
go build -o "$runtimeDir\dnscrypt-proxy.exe" .
Pop-Location
if ($LASTEXITCODE -ne 0) { Write-Host "dnscrypt build FAILED"; exit 1 }
Copy-Item "$dnscryptSrc\LICENSE" $runtimeDir -ErrorAction SilentlyContinue

# official toml as runtime base
$officialToml = Join-Path $PSScriptRoot "dnscrypt-proxy\dnscrypt-proxy\dnscrypt-proxy.toml"
if (Test-Path $officialToml) {
    Copy-Item $officialToml "$runtimeDir\dnscrypt-proxy.toml" -Force
}

# ---- 4. Copy windivert to runtime dir ----
Write-Host "[4/5] Collecting runtime assets ..."
$windivertDir = Join-Path $PSScriptRoot "build\runtime\windivert"
New-Item -ItemType Directory -Force -Path $windivertDir | Out-Null
Copy-Item "$winDivertDir\WinDivert.dll" $windivertDir -Force
Copy-Item "$winDivertDir\WinDivert64.sys" $windivertDir -Force
Copy-Item "$winDivertDir\WinDivert32.sys" $windivertDir -Force
Copy-Item "$winDivertDir\LICENSE" $windivertDir -ErrorAction SilentlyContinue

# ---- 5. Build kodkod ----
Write-Host "[5/5] Building $exeName ..."
if ($Mode -ieq "debug") {
    go build -tags dev -o $exeName .
} else {
    go build -tags production -ldflags "-H windowsgui" -o $exeName .
}

if ($LASTEXITCODE -eq 0) {
    Write-Host "Build OK -> $exeName"
} else {
    Write-Host "Build FAILED"
    exit 1
}
