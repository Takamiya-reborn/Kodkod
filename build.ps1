# Kodkod build script
# Usage: .\build.ps1
#
# Third-party dependencies (no binaries committed in repo):
#   dnscrypt-proxy: official source built via `go build`  (submodule dnscrypt-proxy)
#   WinDivert:      official release zip downloaded       (basil00)

$ErrorActionPreference = "Stop"
$exeName = "kodkod.exe"
$buildDir = Join-Path $PSScriptRoot "build"

# ---- 1. Stop running exe by process name ----
# Note: .Path is not visible for elevated processes from a non-admin shell
$running = Get-Process kodkod -ErrorAction SilentlyContinue
if ($running) {
    Write-Host "[1/5] Stopping kodkod (pids $($running.Id -join ','))..."
    $running | Stop-Process -Force -ErrorAction SilentlyContinue
    Start-Sleep -Seconds 1
} else {
    Write-Host "[1/5] No running instance."
}

# Remove stale backup
if (Test-Path (Join-Path $PSScriptRoot "$exeName~")) {
    Remove-Item (Join-Path $PSScriptRoot "$exeName~") -Force -ErrorAction SilentlyContinue
}

# ---- 2. Fetch third-party sources ----
Write-Host "[2/5] Updating submodule ..."
git submodule update --init

# WinDivert official release (cached in .tmp)
$wdDir = Join-Path $PSScriptRoot ".tmp\windivert"
if (-not (Test-Path (Join-Path $wdDir "WinDivert.dll"))) {
    Write-Host "Downloading WinDivert 2.2.2 ..."
    New-Item -ItemType Directory -Force -Path $wdDir | Out-Null
    $zip = Join-Path $wdDir "WinDivert-2.2.2-A.zip"
    Invoke-WebRequest -Uri "https://github.com/basil00/WinDivert/releases/download/v2.2.2/WinDivert-2.2.2-A.zip" -OutFile $zip
    Expand-Archive -Path $zip -DestinationPath $wdDir -Force
    Copy-Item "$wdDir\WinDivert-2.2.2-A\x64\WinDivert.dll" $wdDir
    Copy-Item "$wdDir\WinDivert-2.2.2-A\x64\WinDivert64.sys" $wdDir
    Copy-Item "$wdDir\WinDivert-2.2.2-A\x86\WinDivert32.sys" $wdDir
}

# ---- 3. Build dnscrypt-proxy from official source ----
Write-Host "[3/5] Building dnscrypt-proxy ..."
Push-Location (Join-Path $PSScriptRoot "dnscrypt-proxy")
go build -o (Join-Path $buildDir "dnscrypt-proxy.exe") ./dnscrypt-proxy
Pop-Location
if ($LASTEXITCODE -ne 0) { Write-Host "dnscrypt build FAILED"; exit 1 }
Copy-Item (Join-Path $PSScriptRoot "dnscrypt-proxy\LICENSE") $buildDir -ErrorAction SilentlyContinue

# official toml as runtime base
$officialToml = Join-Path $PSScriptRoot "dnscrypt-proxy\dnscrypt-proxy\example-dnscrypt-proxy.toml"
if (Test-Path $officialToml) {
    Copy-Item $officialToml (Join-Path $buildDir "dnscrypt-proxy.toml") -Force
}

# ---- 4. Collect windivert into build dir ----
Write-Host "[4/5] Collecting assets ..."
Copy-Item (Join-Path $wdDir "WinDivert.dll") $buildDir -Force
Copy-Item (Join-Path $wdDir "WinDivert64.sys") $buildDir -Force
Copy-Item (Join-Path $wdDir "WinDivert32.sys") $buildDir -Force

# ---- 5. Build kodkod ----
Write-Host "[5/5] Building kodkod.exe ..."
go build -tags production -ldflags "-H windowsgui" -o $exeName .

if ($LASTEXITCODE -eq 0) {
    Write-Host "Build OK -> $exeName"
} else {
    Write-Host "Build FAILED"
    exit 1
}
