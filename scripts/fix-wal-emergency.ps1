# Emergency WAL Checkpoint Script
# This script performs aggressive WAL checkpoints to reduce large WAL files

$dbPath = "streamx-cache/streamx.db"
$walPath = "streamx-cache/streamx.db-wal"

Write-Host "=== Emergency WAL Checkpoint ===" -ForegroundColor Yellow
Write-Host "Database: $dbPath" -ForegroundColor Cyan

# Check if database exists
if (-not (Test-Path $dbPath)) {
    Write-Host "ERROR: Database file not found: $dbPath" -ForegroundColor Red
    exit 1
}

# Get WAL file size before
if (Test-Path $walPath) {
    $walSizeBefore = (Get-Item $walPath).Length
    $walSizeGB = [math]::Round($walSizeBefore / 1GB, 2)
    Write-Host "WAL file size before: $walSizeGB GB" -ForegroundColor Yellow
} else {
    Write-Host "No WAL file present" -ForegroundColor Green
    exit 0
}

# Check if sqlite3 is available
$sqliteCmd = "sqlite3"
if (-not (Get-Command $sqliteCmd -ErrorAction SilentlyContinue)) {
    Write-Host "ERROR: sqlite3 command not found. Please install SQLite or ensure it's in PATH" -ForegroundColor Red
    exit 1
}

Write-Host "`nPerforming emergency WAL checkpoints..." -ForegroundColor Cyan

# Emergency checkpoint strategies
$strategies = @(
    @{name="PASSIVE"; sql="PRAGMA wal_checkpoint(PASSIVE);"},
    @{name="RESTART"; sql="PRAGMA wal_checkpoint(RESTART);"},
    @{name="FULL"; sql="PRAGMA wal_checkpoint(FULL);"},
    @{name="EXCLUSIVE_FULL"; sql="BEGIN EXCLUSIVE; PRAGMA wal_checkpoint(FULL); COMMIT;"}
)

$success = $false
foreach ($strategy in $strategies) {
    Write-Host "`nTrying strategy: $($strategy.name)" -ForegroundColor Yellow
    
    $result = & $sqliteCmd $dbPath $strategy.sql 2>&1
    if ($LASTEXITCODE -eq 0) {
        Write-Host "✓ Strategy $($strategy.name) completed" -ForegroundColor Green
        
        # Check WAL file size after this strategy
        if (Test-Path $walPath) {
            $walSizeAfter = (Get-Item $walPath).Length
            $walSizeGBAfter = [math]::Round($walSizeAfter / 1GB, 2)
            Write-Host "WAL file size after $($strategy.name): $walSizeGBAfter GB" -ForegroundColor Cyan
            
            # If WAL file is small enough, we can stop
            if ($walSizeAfter -lt 100MB) {
                Write-Host "✓ WAL file reduced to acceptable size, stopping" -ForegroundColor Green
                $success = $true
                break
            }
        } else {
            Write-Host "✓ WAL file eliminated" -ForegroundColor Green
            $success = $true
            break
        }
    } else {
        Write-Host "✗ Strategy $($strategy.name) failed: $result" -ForegroundColor Red
    }
}

# Final WAL file size
if (Test-Path $walPath) {
    $walSizeFinal = (Get-Item $walPath).Length
    $walSizeGBFinal = [math]::Round($walSizeFinal / 1GB, 2)
    Write-Host "`nFinal WAL file size: $walSizeGBFinal GB" -ForegroundColor Cyan
    
    if ($walSizeFinal -lt 100MB) {
        Write-Host "✓ Emergency WAL checkpoint successful!" -ForegroundColor Green
    } else {
        Write-Host "⚠ WAL file still large - may need application restart" -ForegroundColor Yellow
    }
} else {
    Write-Host "`n✓ No WAL file present" -ForegroundColor Green
    $success = $true
}

if ($success) {
    Write-Host "`n✓ WAL checkpoint completed successfully!" -ForegroundColor Green
    exit 0
} else {
    Write-Host "`n✗ WAL checkpoint had issues - check application logs" -ForegroundColor Red
    exit 1
}