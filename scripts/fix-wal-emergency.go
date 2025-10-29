package main

import (
	"database/sql"
	"fmt"
	"log"
	"os"

	_ "github.com/mattn/go-sqlite3"
)

func main() {
	// Database path - adjust as needed
	dbPath := "streamx-cache/streamx.db"

	// Check if database exists
	if _, err := os.Stat(dbPath); os.IsNotExist(err) {
		log.Fatalf("Database file not found: %s", dbPath)
	}

	// Open database connection
	dsn := fmt.Sprintf("%s?_journal_mode=WAL&_synchronous=NORMAL&_cache_size=10000&_temp_store=memory&_foreign_keys=on", dbPath)
	db, err := sql.Open("sqlite3", dsn)
	if err != nil {
		log.Fatalf("Failed to open database: %v", err)
	}
	defer db.Close()

	// Test connection
	if err := db.Ping(); err != nil {
		log.Fatalf("Failed to ping database: %v", err)
	}

	fmt.Println("=== Emergency WAL Checkpoint ===")
	fmt.Printf("Database: %s\n", dbPath)

	// Get WAL file size before
	walPath := dbPath + "-wal"
	if stat, err := os.Stat(walPath); err == nil {
		fmt.Printf("WAL file size before: %.2f GB\n", float64(stat.Size())/1024/1024/1024)
	}

	// Emergency checkpoint strategies
	strategies := []struct {
		name string
		sql  string
	}{
		{"PASSIVE", "PRAGMA wal_checkpoint(PASSIVE)"},
		{"RESTART", "PRAGMA wal_checkpoint(RESTART)"},
		{"FULL", "PRAGMA wal_checkpoint(FULL)"},
		{"EXCLUSIVE_FULL", "BEGIN EXCLUSIVE; PRAGMA wal_checkpoint(FULL); COMMIT;"},
	}

	var lastErr error
	for i, strategy := range strategies {
		fmt.Printf("\nTrying strategy %d: %s\n", i+1, strategy.name)
		result, err := db.Exec(strategy.sql)
		if err == nil {
			if rowsAffected, err := result.RowsAffected(); err == nil {
				fmt.Printf("✓ Strategy %s completed, rows affected: %d\n", strategy.name, rowsAffected)
			} else {
				fmt.Printf("✓ Strategy %s completed\n", strategy.name)
			}

			// Check WAL file size after this strategy
			if stat, err := os.Stat(walPath); err == nil {
				fmt.Printf("WAL file size after %s: %.2f GB\n", strategy.name, float64(stat.Size())/1024/1024/1024)
			}

			// If WAL file is small enough, we can stop
			if stat, err := os.Stat(walPath); err == nil && stat.Size() < 100*1024*1024 { // Less than 100MB
				fmt.Printf("✓ WAL file reduced to acceptable size, stopping\n")
				break
			}
		} else {
			lastErr = err
			fmt.Printf("✗ Strategy %s failed: %v\n", strategy.name, err)
		}
	}

	// Final WAL file size
	if stat, err := os.Stat(walPath); err == nil {
		fmt.Printf("\nFinal WAL file size: %.2f GB\n", float64(stat.Size())/1024/1024/1024)
		if stat.Size() < 100*1024*1024 {
			fmt.Println("✓ Emergency WAL checkpoint successful!")
		} else {
			fmt.Println("⚠ WAL file still large - may need application restart")
		}
	} else {
		fmt.Println("✓ No WAL file present")
	}

	if lastErr != nil {
		fmt.Printf("\nSome strategies failed, last error: %v\n", lastErr)
		os.Exit(1)
	}
}
