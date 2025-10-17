#!/bin/bash

# WAL Monitoring and Fix Script
# This script helps monitor and fix WAL file growth issues

DB_PATH="/config/streamx/streamx-cache/streamx.db"
WAL_PATH="/config/streamx/streamx-cache/streamx.db-wal"

echo "=== StreamX WAL Monitor ==="
echo "Database: $DB_PATH"
echo "WAL File: $WAL_PATH"
echo

# Check if files exist
if [ ! -f "$DB_PATH" ]; then
    echo "ERROR: Database file not found at $DB_PATH"
    exit 1
fi

# Get current sizes
DB_SIZE=$(du -h "$DB_PATH" | cut -f1)
if [ -f "$WAL_PATH" ]; then
    WAL_SIZE=$(du -h "$WAL_PATH" | cut -f1)
else
    WAL_SIZE="0B"
fi

echo "Current sizes:"
echo "  Database: $DB_SIZE"
echo "  WAL:      $WAL_SIZE"
echo

# Check WAL size in bytes for threshold
if [ -f "$WAL_PATH" ]; then
    WAL_BYTES=$(stat -c%s "$WAL_PATH" 2>/dev/null || echo "0")
    WAL_MB=$((WAL_BYTES / 1024 / 1024))
    
    echo "WAL size: ${WAL_MB}MB"
    
    if [ $WAL_MB -gt 100 ]; then
        echo "⚠️  WARNING: WAL file is ${WAL_MB}MB (threshold: 100MB)"
        echo
        echo "Running WAL checkpoint..."
        sqlite3 "$DB_PATH" "PRAGMA wal_checkpoint(FULL);"
        
        # Check size after checkpoint
        if [ -f "$WAL_PATH" ]; then
            NEW_WAL_BYTES=$(stat -c%s "$WAL_PATH" 2>/dev/null || echo "0")
            NEW_WAL_MB=$((NEW_WAL_BYTES / 1024 / 1024))
            echo "After checkpoint: ${NEW_WAL_MB}MB"
            
            if [ $NEW_WAL_MB -gt 50 ]; then
                echo "⚠️  WAL still large after checkpoint - application may be holding connections"
                echo "Consider stopping the application and running checkpoint again"
            else
                echo "✅ WAL checkpoint successful"
            fi
        fi
    else
        echo "✅ WAL size is normal"
    fi
else
    echo "✅ No WAL file present"
fi

echo
echo "=== Recent database activity ==="
sqlite3 "$DB_PATH" "SELECT COUNT(*) as total_entries FROM torrent_cache;" 2>/dev/null || echo "Could not query database"

echo
echo "=== Process check ==="
if command -v lsof >/dev/null 2>&1; then
    echo "Processes using database:"
    lsof "$DB_PATH" 2>/dev/null || echo "No processes found"
else
    echo "lsof not available - cannot check processes"
fi

echo
echo "=== Recommendations ==="
echo "1. If WAL keeps growing, deploy the latest code fixes"
echo "2. Set up cron job: */30 * * * * /scripts/monitor-wal.sh"
echo "3. Consider adding WAL checkpoint to cache optimization"
