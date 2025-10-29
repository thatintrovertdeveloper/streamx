@echo off
echo === Emergency WAL Checkpoint ===
echo Database: streamx-cache\streamx.db

if not exist "streamx-cache\streamx.db" (
    echo ERROR: Database file not found
    exit /b 1
)

if not exist "streamx-cache\streamx.db-wal" (
    echo No WAL file present
    exit /b 0
)

echo.
echo Performing WAL checkpoints...

echo.
echo Trying PASSIVE checkpoint...
sqlite3 streamx-cache\streamx.db "PRAGMA wal_checkpoint(PASSIVE);"

echo.
echo Trying RESTART checkpoint...
sqlite3 streamx-cache\streamx.db "PRAGMA wal_checkpoint(RESTART);"

echo.
echo Trying FULL checkpoint...
sqlite3 streamx-cache\streamx.db "PRAGMA wal_checkpoint(FULL);"

echo.
echo Trying EXCLUSIVE FULL checkpoint...
sqlite3 streamx-cache\streamx.db "BEGIN EXCLUSIVE; PRAGMA wal_checkpoint(FULL); COMMIT;"

echo.
echo Done!
