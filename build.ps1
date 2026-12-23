# Kodkod build script
# Usage: ./build.ps1           dev build -> kodkod.exe (version: dev)
#        ./build.ps1 release   date build -> kodkod-<yyyy.MM.dd>.exe (version: yyyy.MM.dd)
param([string]$Mode)
$ErrorActionPreference = "Stop"
$exeName = "kodkod.exe"
$module = "github.com/Takamiya-reborn/kodkod"
$Release = $Mode -eq "release"

if ($Release) {
    $version = "{0:yyyy.MM.dd}" -f (Get-Date)
    $exeName = "kodkod-$version.exe"

    # Remove stale dated builds before generating
    Get-ChildItem -Path . -Filter "kodkod-*.exe" | Remove-Item -Force
}

# Kill running instance (covers dated exe too)
$running = Get-Process kodkod* -ErrorAction SilentlyContinue
if ($running) {
    Write-Host "[1/2] Stopping kodkod..."
    $running | Stop-Process -Force -ErrorAction SilentlyContinue
    Start-Sleep -Seconds 1
} else {
    Write-Host "[1/2] No running instance."
}

Write-Host "[2/2] Building $exeName ..."
if ($Release) {
    go build -tags production -ldflags "-H windowsgui -X $module/internal/ui.Version=$version" -o $exeName .
} else {
    go build -tags production -ldflags "-H windowsgui" -o $exeName .
}
if ($LASTEXITCODE -eq 0) {
    Write-Host "Build OK -> $exeName"
} else {
    Write-Host "Build FAILED"
    exit 1
}
