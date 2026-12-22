# Kodkod build script
# Usage: .\build.ps1
$ErrorActionPreference = "Stop"
$exeName = "kodkod.exe"

# Kill running instance
$running = Get-Process kodkod -ErrorAction SilentlyContinue
if ($running) {
    Write-Host "[1/2] Stopping kodkod..."
    $running | Stop-Process -Force -ErrorAction SilentlyContinue
    Start-Sleep -Seconds 1
} else {
    Write-Host "[1/2] No running instance."
}

# Build
Write-Host "[2/2] Building kodkod.exe ..."
go build -tags production -ldflags "-H windowsgui" -o $exeName .
if ($LASTEXITCODE -eq 0) {
    Write-Host "Build OK -> $exeName"
} else {
    Write-Host "Build FAILED"
    exit 1
}
