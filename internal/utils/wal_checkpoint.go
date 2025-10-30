package utils

import (
	"database/sql"
	"fmt"
	"sync/atomic"
	"time"

	log "gitlab.com/dx616b/streamx/internal/logging"
)

// checkpointStrategy represents a WAL checkpoint strategy
type checkpointStrategy struct {
	name string
	sql  string
}

// defaultStrategies returns strategies for basic checkpoint operations
func defaultStrategies() []checkpointStrategy {
	return []checkpointStrategy{
		{"PASSIVE", "PRAGMA wal_checkpoint(PASSIVE)"},
		{"RESTART", "PRAGMA wal_checkpoint(RESTART)"},
	}
}

// aggressiveStrategies returns strategies for aggressive checkpoint operations
func aggressiveStrategies() []checkpointStrategy {
	return []checkpointStrategy{
		{"PASSIVE", "PRAGMA wal_checkpoint(PASSIVE)"},
		{"RESTART", "PRAGMA wal_checkpoint(RESTART)"},
		{"FULL", "PRAGMA wal_checkpoint(FULL)"},
	}
}

// emergencyStrategies returns strategies for emergency checkpoint operations
func emergencyStrategies() []checkpointStrategy {
	return []checkpointStrategy{
		{"PASSIVE", "PRAGMA wal_checkpoint(PASSIVE)"},
		{"RESTART", "PRAGMA wal_checkpoint(RESTART)"},
		{"FULL", "PRAGMA wal_checkpoint(FULL)"},
		{"EXCLUSIVE_FULL", "BEGIN EXCLUSIVE; PRAGMA wal_checkpoint(FULL); COMMIT;"},
	}
}

// WALCheckpointManager manages WAL checkpoints across the application
type WALCheckpointManager struct {
	db             *sql.DB
	stopped        bool
	stopCheckpoint chan bool

	// Idle detection
	lastActivityTime int64 // Unix nanoseconds, atomic
	idleThreshold    time.Duration

	// Checkpoint tracking
	lastCheckpointTime int64 // Unix nanoseconds, atomic
	checkpointInterval time.Duration
}

// NewWALCheckpointManager creates a new WAL checkpoint manager
func NewWALCheckpointManager(db *sql.DB) *WALCheckpointManager {
	now := time.Now().UnixNano()
	return &WALCheckpointManager{
		db:                 db,
		stopCheckpoint:     make(chan bool),
		stopped:            false,
		lastActivityTime:   now,
		lastCheckpointTime: now,
		idleThreshold:      30 * time.Second, // Consider idle after 30 seconds of no activity
		checkpointInterval: 5 * time.Minute,  // Minimum interval between checkpoints
	}
}

// StartBackgroundScheduler starts the background WAL checkpoint scheduler (idle-aware)
func (wcm *WALCheckpointManager) StartBackgroundScheduler() {
	if wcm.db == nil {
		log.Warn("WAL Checkpoint Manager: Database not available, skipping scheduler")
		return
	}

	// Ensure WAL mode is enabled
	if _, err := wcm.db.Exec("PRAGMA journal_mode=WAL"); err != nil {
		log.Warnf("WAL Checkpoint Manager: Failed to ensure WAL mode: %v", err)
	}

	go func() {
		// Check for idle periods every 10 seconds
		ticker := time.NewTicker(10 * time.Second)
		defer ticker.Stop()

		for {
			select {
			case <-ticker.C:
				wcm.checkIfIdleAndCheckpoint()
			case <-wcm.stopCheckpoint:
				log.Debug("WAL Checkpoint Manager: Background scheduler stopped")
				return
			}
		}
	}()

	log.Debug("WAL Checkpoint Manager: Started background scheduler (idle-aware, triggers after 2 minutes of inactivity)")
}

// RecordActivity records that database activity occurred
func (wcm *WALCheckpointManager) RecordActivity() {
	atomic.StoreInt64(&wcm.lastActivityTime, time.Now().UnixNano())
}

// IsIdle returns whether the database has been idle for the threshold
func (wcm *WALCheckpointManager) IsIdle() bool {
	lastActivity := atomic.LoadInt64(&wcm.lastActivityTime)
	lastActivityTime := time.Unix(0, lastActivity)
	timeSinceLastActivity := time.Since(lastActivityTime)
	return timeSinceLastActivity >= wcm.idleThreshold
}

// checkIfIdleAndCheckpoint checks if DB is idle and performs checkpoint if so
func (wcm *WALCheckpointManager) checkIfIdleAndCheckpoint() {
	// Check if enough time has passed since last checkpoint
	lastCheckpoint := atomic.LoadInt64(&wcm.lastCheckpointTime)
	lastCheckpointTime := time.Unix(0, lastCheckpoint)
	if time.Since(lastCheckpointTime) < wcm.checkpointInterval {
		return // Too soon since last checkpoint
	}

	// Force checkpoint if database has been active for too long (size-based trigger)
	timeSinceLastActivity := time.Since(time.Unix(0, atomic.LoadInt64(&wcm.lastActivityTime)))
	if timeSinceLastActivity > 10*time.Minute {
		log.Info("WAL Checkpoint Manager: Forcing checkpoint due to extended activity period")
		wcm.performCheckpoint("FORCED")
		return
	}

	if !wcm.IsIdle() {
		return
	}

	log.Debug("WAL Checkpoint Manager: Database idle detected, performing checkpoint")
	wcm.performCheckpoint("IDLE")
}

// performCheckpoint performs a WAL checkpoint with the given trigger reason
func (wcm *WALCheckpointManager) performCheckpoint(trigger string) {
	strategies := defaultStrategies()

	var lastErr error
	for i, strategy := range strategies {
		result, err := wcm.db.Exec(strategy.sql)
		if err == nil {
			// Check if checkpoint actually did something
			if rowsAffected, err := result.RowsAffected(); err == nil && rowsAffected > 0 {
				log.Infof("WAL Checkpoint Manager: %s-triggered WAL checkpoint completed successfully using %s strategy", trigger, strategy.name)
				atomic.StoreInt64(&wcm.lastCheckpointTime, time.Now().UnixNano())
				wcm.RecordActivity() // Reset activity timer after successful checkpoint
				return
			} else {
				// PASSIVE checkpoint returned success but no work was done
				// Continue to next strategy (RESTART) to force checkpoint
				log.Debugf("WAL Checkpoint Manager: %s strategy completed but no pages were checkpointed, trying next strategy", strategy.name)
				if i == len(strategies)-1 {
					// This was the last strategy, consider it done even if no work
					log.Debugf("WAL Checkpoint Manager: All strategies completed but no pages were checkpointed (trigger: %s)", trigger)
					atomic.StoreInt64(&wcm.lastCheckpointTime, time.Now().UnixNano())
					return
				}
				continue // Try next strategy
			}
		}
		lastErr = err
		log.Debugf("WAL Checkpoint Manager: Checkpoint strategy %s failed: %v", strategy.name, err)
	}

	log.Debugf("WAL Checkpoint Manager: All %s checkpoint strategies failed: %v", trigger, lastErr)
}

// StopBackgroundScheduler stops the background WAL checkpoint scheduler
func (wcm *WALCheckpointManager) StopBackgroundScheduler() {
	if wcm.stopped {
		return // Already stopped, prevent double-close panic
	}
	wcm.stopped = true

	close(wcm.stopCheckpoint)
}

// CheckpointWAL performs a WAL checkpoint to reduce WAL file size
func (wcm *WALCheckpointManager) CheckpointWAL() error {
	if wcm.db == nil {
		return fmt.Errorf("database unavailable")
	}

	log.Debug("WAL Checkpoint Manager: Performing WAL checkpoint to reduce WAL file size")

	strategies := aggressiveStrategies()

	var lastErr error
	for _, strategy := range strategies {
		result, err := wcm.db.Exec(strategy.sql)
		if err == nil {
			// Log checkpoint results if available
			if rowsAffected, err := result.RowsAffected(); err == nil {
				log.Debugf("WAL Checkpoint Manager: WAL checkpoint completed using %s strategy, rows affected: %d", strategy.name, rowsAffected)
			} else {
				log.Debugf("WAL Checkpoint Manager: WAL checkpoint completed using %s strategy", strategy.name)
			}
			return nil
		}
		lastErr = err
		log.Debugf("WAL Checkpoint Manager: WAL checkpoint strategy %s failed: %v", strategy.name, err)
	}

	return fmt.Errorf("all WAL checkpoint strategies failed, last error: %v", lastErr)
}

// ForceWALCheckpoint performs an aggressive WAL checkpoint that will block until complete
func (wcm *WALCheckpointManager) ForceWALCheckpoint() error {
	if wcm.db == nil {
		return fmt.Errorf("database unavailable")
	}

	log.Info("WAL Checkpoint Manager: Performing forced WAL checkpoint (this may block briefly)")

	// Use exclusive transaction to force checkpoint
	_, err := wcm.db.Exec("BEGIN EXCLUSIVE; PRAGMA wal_checkpoint(FULL); COMMIT;")
	if err != nil {
		return fmt.Errorf("forced WAL checkpoint failed: %v", err)
	}

	log.Info("WAL Checkpoint Manager: Forced WAL checkpoint completed successfully")
	return nil
}

// EmergencyWALCheckpoint performs an immediate aggressive WAL checkpoint to reduce large WAL files
func (wcm *WALCheckpointManager) EmergencyWALCheckpoint() error {
	if wcm.db == nil {
		return fmt.Errorf("database unavailable")
	}

	log.Info("WAL Checkpoint Manager: Performing emergency WAL checkpoint to reduce large WAL file")

	strategies := emergencyStrategies()

	var lastErr error
	for _, strategy := range strategies {
		log.Infof("WAL Checkpoint Manager: Trying emergency checkpoint strategy: %s", strategy.name)
		result, err := wcm.db.Exec(strategy.sql)
		if err == nil {
			if rowsAffected, err := result.RowsAffected(); err == nil {
				log.Infof("WAL Checkpoint Manager: Emergency checkpoint using %s strategy completed, rows affected: %d", strategy.name, rowsAffected)
			} else {
				log.Infof("WAL Checkpoint Manager: Emergency checkpoint using %s strategy completed", strategy.name)
			}
			// Update checkpoint time
			atomic.StoreInt64(&wcm.lastCheckpointTime, time.Now().UnixNano())
			return nil
		}
		lastErr = err
		log.Warnf("WAL Checkpoint Manager: Emergency checkpoint strategy %s failed: %v", strategy.name, err)
	}

	return fmt.Errorf("all emergency WAL checkpoint strategies failed, last error: %v", lastErr)
}

// Global WAL checkpoint manager instance
var globalWALManager *WALCheckpointManager

// InitializeWALManager initializes the global WAL checkpoint manager
func InitializeWALManager(db *sql.DB) {
	globalWALManager = NewWALCheckpointManager(db)
	globalWALManager.StartBackgroundScheduler()
}

// GetWALManager returns the global WAL checkpoint manager
func GetWALManager() *WALCheckpointManager {
	return globalWALManager
}

// StopWALManager stops the global WAL checkpoint manager
func StopWALManager() {
	if globalWALManager != nil {
		globalWALManager.StopBackgroundScheduler()
	}
}

// Convenience functions for easy access
func CheckpointWAL() error {
	if globalWALManager == nil {
		return fmt.Errorf("WAL manager not initialized")
	}
	return globalWALManager.CheckpointWAL()
}

func ForceWALCheckpoint() error {
	log.Info("utils.ForceWALCheckpoint called")
	if globalWALManager == nil {
		return fmt.Errorf("WAL manager not initialized")
	}
	return globalWALManager.ForceWALCheckpoint()
}

// EmergencyWALCheckpoint performs an immediate aggressive WAL checkpoint to reduce large WAL files
func EmergencyWALCheckpoint() error {
	if globalWALManager == nil {
		return fmt.Errorf("WAL manager not initialized")
	}
	return globalWALManager.EmergencyWALCheckpoint()
}

// RecordActivity records database activity for idle detection
func RecordActivity() {
	if globalWALManager != nil {
		globalWALManager.RecordActivity()
	}
}

// IsIdle checks if database is currently idle
func IsIdle() bool {
	if globalWALManager == nil {
		return false
	}
	return globalWALManager.IsIdle()
}

// TrackedDB wraps sql.DB to automatically record activity
type TrackedDB struct {
	*sql.DB
}

// NewTrackedDB creates a new tracked database wrapper
func NewTrackedDB(db *sql.DB) *TrackedDB {
	return &TrackedDB{DB: db}
}

// Exec wraps sql.DB.Exec and records activity
func (tdb *TrackedDB) Exec(query string, args ...interface{}) (sql.Result, error) {
	RecordActivity()
	return tdb.DB.Exec(query, args...)
}

// Query wraps sql.DB.Query and records activity
func (tdb *TrackedDB) Query(query string, args ...interface{}) (*sql.Rows, error) {
	RecordActivity()
	return tdb.DB.Query(query, args...)
}

// QueryRow wraps sql.DB.QueryRow and records activity
func (tdb *TrackedDB) QueryRow(query string, args ...interface{}) *sql.Row {
	RecordActivity()
	return tdb.DB.QueryRow(query, args...)
}

// Prepare wraps sql.DB.Prepare and records activity
func (tdb *TrackedDB) Prepare(query string) (*sql.Stmt, error) {
	RecordActivity()
	return tdb.DB.Prepare(query)
}
