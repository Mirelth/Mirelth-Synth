# ============================================================
# Synth Studio - One-click launcher (Windows)
#
# Studio is a pure-Go single binary since v8.0: embedded UI and HTTP API
# share one port (default :8090). No Node / npm / CDN dependency.
# Ctrl+C stops the process.
#
# Usage:
#   powershell -ExecutionPolicy Bypass -File scripts\dev-studio.ps1
#   powershell -ExecutionPolicy Bypass -File scripts\dev-studio.ps1 -Port 9000 -NoBrowser
# ============================================================

param(
    [int]$Port = 8090,
    [switch]$NoBrowser
)

$ErrorActionPreference = 'Stop'
$Root = Split-Path -Parent $PSScriptRoot
$BackendDir = Join-Path $Root 'synth'
$Url = "http://localhost:$Port"

if (-not (Get-Command go -ErrorAction SilentlyContinue)) {
    Write-Error "Missing command: go (Go 1.26+ is required)"
}

Write-Host "==> Synth Studio launcher (pure-Go embedded UI)" -ForegroundColor Cyan
Write-Host "    url      :$Url  (go run ./cmd/studio -addr :$Port)"

$studio = Start-Process -FilePath 'go' -ArgumentList @('run', './cmd/studio', '-addr', ":$Port") `
    -WorkingDirectory $BackendDir -WindowStyle Hidden -PassThru

Write-Host "==> Waiting for readiness..."
$up = $false
for ($i = 0; $i -lt 30 -and -not $up; $i++) {
    Start-Sleep -Milliseconds 1000
    try {
        Invoke-WebRequest -Uri "$Url/api/v1/cluster/status" -UseBasicParsing -TimeoutSec 1 | Out-Null
        $up = $true
    } catch {}
}

if (-not $up) {
    Write-Host "Warning: service not ready within 30s - check output." -ForegroundColor Yellow
}

Write-Host "==> Ready! Open $Url" -ForegroundColor Green
if (-not $NoBrowser) {
    try { Start-Process $Url } catch {}
}

Write-Host "Press Ctrl+C to stop..." -ForegroundColor DarkGray
try {
    Wait-Process -Id $studio.Id -ErrorAction SilentlyContinue
} finally {
    Stop-Process -Id $studio.Id -Force -ErrorAction SilentlyContinue
    Write-Host ""
    Write-Host "Studio stopped." -ForegroundColor Cyan
}
