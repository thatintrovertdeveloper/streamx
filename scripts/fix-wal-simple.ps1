# Simple WAL Checkpoint Script
$dbPath = "streamx-cache/streamx.db"
$walPath = "streamx-cache/streamx.db-wal"

Write-Host "=== Emergency WAL Checkpoint ===" -ForegroundColor Yellow
Write-Host "Database: $dbPath" -ForegroundColor Cyan

if (-not (Test-Path $dbPath)) {
    Write-Host "ERROR: Database file not found: $dbPath" -ForegroundColor Red
    exit 1
}

if (Test-Path $walPath) {
    $walSizeBefore = (Get-Item $walPath).Length
    $walSizeGB = [math]::Round($walSizeBefore / 1GB, 2)
    Write-Host "WAL file size before: $walSizeGB GB" -ForegroundColor Yellow
} else {
    Write-Host "No WAL file present" -ForegroundColor Green
    exit 0
}

Write-Host "`nPerforming WAL checkpoints..." -ForegroundColor Cyan

# Try different checkpoint strategies
$commands = @(
    "PRAGMA wal_checkpoint(PASSIVE);",
    "PRAGMA wal_checkpoint(RESTART);", 
    "PRAGMA wal_checkpoint(FULL);",
    "BEGIN EXCLUSIVE; PRAGMA wal_checkpoint(FULL); COMMIT;"
)

foreach ($cmd in $commands) {
    Write-Host "`nExecuting: $cmd" -ForegroundColor Yellow
    $result = sqlite3 $dbPath $cmd 2>&1
    if ($LASTEXITCODE -eq 0) {
        Write-Host "✓ Command completed" -ForegroundColor Green
        if (Test-Path $walPath) {
            $walSizeAfter = (Get-Item $walPath).Length
            $walSizeGBAfter = [math]::Round($walSizeAfter / 1GB, 2)
            Write-Host "WAL file size now: $walSizeGBAfter GB" -ForegroundColor Cyan
        } else {
            Write-Host "✓ WAL file eliminated!" -ForegroundColor Green
            break
        }
    } else {
        Write-Host "✗ Command failed: $result" -ForegroundColor Red
    }
}

if (Test-Path $walPath) {
    $walSizeFinal = (Get-Item $walPath).Length
    $walSizeGBFinal = [math]::Round($walSizeFinal / 1GB, 2)
    Write-Host "`nFinal WAL file size: $walSizeGBFinal GB" -ForegroundColor Cyan
} else {
    Write-Host "`n✓ WAL file eliminated!" -ForegroundColor Green
}

Write-Host "`nDone!" -ForegroundColor Green
