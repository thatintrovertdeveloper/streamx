package database

import (
	"database/sql"
	"encoding/json"
	"fmt"
	"os"
	"regexp"
	"runtime"
	"strconv"
	"strings"
	"time"

	_ "github.com/jackc/pgx/v5/stdlib"
	_ "github.com/lib/pq"
	log "gitlab.com/dx616b/streamx/internal/logging"
	"gitlab.com/dx616b/streamx/internal/utils"
)

const (
	// Cache size constants - reduced for lower idle memory usage
	minCacheSize = 128  // Reduced from 256
	maxCacheSize = 1024 // Reduced from 4096
	// Memory thresholds for cache sizing (in MB)
	lowMemoryThreshold  = 512  // Reduced from 1024 (512MB)
	highMemoryThreshold = 2048 // Reduced from 8192 (2GB)
)

type Database struct {
	db   *sql.DB
	path string
	// simple in-memory LRU-ish cache (fixed size ring)
	memKeys   []string
	memValues [][]byte
	memPos    int
}

// NewWithDSN creates and initializes a PostgreSQL database using a DSN (connection string)
func NewWithDSN(dsn string) (*Database, error) {
	log.Infof("database.NewWithDSN: dsn=%s", dsn)

	db, err := sql.Open("postgres", dsn)
	if err != nil {
		return nil, fmt.Errorf("failed to open database: %v", err)
	}

	// Test connection
	if err := db.Ping(); err != nil {
		return nil, fmt.Errorf("failed to ping database: %v", err)
	}

	// Configure connection pool to prevent "too many clients" errors
	// PostgreSQL default max_connections is typically 100
	// Set max open connections to a safe limit (leave room for other connections)
	db.SetMaxOpenConns(25)                 // Maximum number of open connections to the database
	db.SetMaxIdleConns(5)                  // Maximum number of connections in the idle connection pool
	db.SetConnMaxLifetime(5 * time.Minute) // Maximum amount of time a connection may be reused
	db.SetConnMaxIdleTime(1 * time.Minute) // Maximum amount of time a connection may be idle

	log.Infof("Database: Connection pool configured - MaxOpen: 25, MaxIdle: 5, MaxLifetime: 5m, MaxIdleTime: 1m")

	// Calculate optimal cache size based on available memory
	cacheSize := getOptimalCacheSize()

	database := &Database{
		db:        db,
		path:      dsn,
		memKeys:   make([]string, cacheSize),
		memValues: make([][]byte, cacheSize),
		memPos:    0,
	}

	if err := database.initialize(); err != nil {
		return nil, fmt.Errorf("failed to initialize database: %v", err)
	}

	log.Debugf("Database: Initialized PostgreSQL database with cache size %d", cacheSize)
	return database, nil
}

// New creates and initializes a PostgreSQL database (using defaults if dbPath is not a DSN)
func New(dbPath string) (*Database, error) {
	// If dbPath is a PostgreSQL DSN, use it; otherwise use default connection
	if dbPath == "" || strings.HasPrefix(dbPath, "postgres://") || strings.HasPrefix(dbPath, "postgresql://") {
		return NewFromEnv()
	}

	// For non-DSN paths, use environment defaults
	return NewFromEnv()
}

// NewFromEnv creates a PostgreSQL database connection from environment variables
func NewFromEnv() (*Database, error) {
	// Check for PostgreSQL connection string
	if postgresDSN := os.Getenv("DATABASE_URL"); postgresDSN != "" {
		return NewWithDSN(postgresDSN)
	}

	// Check for individual PostgreSQL settings
	postgresHost := os.Getenv("POSTGRES_HOST")
	postgresUser := os.Getenv("POSTGRES_USER")
	postgresPassword := os.Getenv("POSTGRES_PASSWORD")
	postgresDB := os.Getenv("POSTGRES_DB")
	postgresPort := os.Getenv("POSTGRES_PORT")

	// Set defaults if not provided
	if postgresHost == "" {
		postgresHost = "postgres"
	}
	if postgresUser == "" {
		postgresUser = "streamx"
	}
	if postgresPassword == "" {
		postgresPassword = "streamx_password"
	}
	if postgresDB == "" {
		postgresDB = "streamx"
	}
	if postgresPort == "" {
		postgresPort = "5432"
	}

	dsn := fmt.Sprintf("host=%s port=%s user=%s password=%s dbname=%s sslmode=disable",
		postgresHost, postgresPort, postgresUser, postgresPassword, postgresDB)
	return NewWithDSN(dsn)
}

// getOptimalCacheSize calculates the optimal cache size based on available system memory
// Uses a more conservative approach to reduce idle memory usage in containers
func getOptimalCacheSize() int {
	var m runtime.MemStats
	runtime.ReadMemStats(&m)

	// Use Alloc (currently allocated) instead of Sys (total system memory)
	// This gives a better estimate of actual memory available to the process
	// In containers, Sys might report host memory, not container limits
	allocatedMB := int(m.Alloc / 1024 / 1024)

	// Also check Sys but cap it at a reasonable maximum for container environments
	sysMB := int(m.Sys / 1024 / 1024)

	// Use the smaller of allocated memory or capped system memory
	// Cap system memory at 4GB to prevent huge caches in container environments
	// where Sys might report host memory
	maxSysMB := 4096
	if sysMB > maxSysMB {
		sysMB = maxSysMB
	}

	// Use allocated memory as primary indicator, but don't go below a minimum
	// If allocated is very low (just started), use a conservative estimate
	availableMemoryMB := allocatedMB
	if availableMemoryMB < 100 {
		// Process just started, use conservative estimate based on Sys (capped)
		availableMemoryMB = sysMB / 4 // Use 25% of (capped) system memory as estimate
	}

	// Calculate cache size based on available memory - more conservative scaling
	var cacheSize int
	if availableMemoryMB < lowMemoryThreshold {
		// Low memory system - use minimum cache
		cacheSize = minCacheSize
	} else if availableMemoryMB < highMemoryThreshold {
		// Medium memory system - scale cache size (more conservative)
		cacheSize = minCacheSize + (availableMemoryMB-lowMemoryThreshold)*(maxCacheSize-minCacheSize)/(highMemoryThreshold-lowMemoryThreshold)
	} else {
		// High memory system - use maximum cache (but max is now lower)
		cacheSize = maxCacheSize
	}

	// Ensure cache size is within bounds
	if cacheSize < minCacheSize {
		cacheSize = minCacheSize
	} else if cacheSize > maxCacheSize {
		cacheSize = maxCacheSize
	}

	log.Infof("Database: Memory stats - Alloc: %d MB, Sys: %d MB (capped at %d), calculated cache size: %d entries",
		allocatedMB, int(m.Sys/1024/1024), sysMB, cacheSize)
	return cacheSize
}

// initialize creates the database schema

func (d *Database) initialize() error {
	// Create tables with PostgreSQL-specific schema
	schemas := getPostgreSQLSchemas()

	// Create performance indexes
	indexes := getPostgreSQLIndexes()

	// Execute schema creation
	for _, schema := range schemas {
		if _, err := d.db.Exec(schema); err != nil {
			return fmt.Errorf("failed to create table: %v", err)
		}
	}

	// Execute index creation
	for _, index := range indexes {
		if _, err := d.db.Exec(index); err != nil {
			return fmt.Errorf("failed to create index: %v", err)
		}
	}

	// Run migrations for existing tables
	if err := d.migrate(); err != nil {
		return fmt.Errorf("failed to run migrations: %v", err)
	}

	log.Debugf("Database: Schema initialized with %d tables and %d indexes", len(schemas), len(indexes))
	return nil
}

// migrate runs database migrations for existing tables
func (d *Database) migrate() error {
	// Create conversion_tasks table if it doesn't exist (for databases created before this table was added)
	_, err := d.db.Exec(`
		CREATE TABLE IF NOT EXISTS conversion_tasks (
			id SERIAL PRIMARY KEY,
			series_id VARCHAR(20) NOT NULL,
			season_number INTEGER NOT NULL,
			episode_number INTEGER DEFAULT 0,
			priority INTEGER NOT NULL DEFAULT 0,
			state VARCHAR(20) NOT NULL DEFAULT 'pending',
			attempts INTEGER NOT NULL DEFAULT 0,
			last_error TEXT,
			run_after TIMESTAMP DEFAULT CURRENT_TIMESTAMP,
			created_at TIMESTAMP DEFAULT CURRENT_TIMESTAMP,
			updated_at TIMESTAMP DEFAULT CURRENT_TIMESTAMP
		)
	`)
	if err != nil {
		log.Warnf("Database: Failed to create conversion_tasks table: %v", err)
	} else {
		log.Debugf("Database: Migration completed - conversion_tasks table created")
	}

	// Create indexes for conversion_tasks if they don't exist
	indexes := []string{
		`CREATE INDEX IF NOT EXISTS idx_conversion_tasks_state ON conversion_tasks(state)`,
		`CREATE INDEX IF NOT EXISTS idx_conversion_tasks_run_after ON conversion_tasks(run_after)`,
		`CREATE INDEX IF NOT EXISTS idx_conversion_tasks_priority ON conversion_tasks(priority DESC)`,
		`CREATE INDEX IF NOT EXISTS idx_conversion_tasks_series_season ON conversion_tasks(series_id, season_number)`,
	}
	for _, idx := range indexes {
		if _, err := d.db.Exec(idx); err != nil {
			log.Warnf("Database: Failed to create conversion_tasks index: %v", err)
		}
	}

	// Add tmdb_details column to precached_content if it doesn't exist
	_, err = d.db.Exec(`
		DO $$ 
		BEGIN
			IF NOT EXISTS (
				SELECT 1 FROM information_schema.columns 
				WHERE table_name = 'precached_content' AND column_name = 'tmdb_details'
			) THEN
				ALTER TABLE precached_content ADD COLUMN tmdb_details JSONB;
				ALTER TABLE precached_content ADD COLUMN tmdb_details_updated_at TIMESTAMP;
			END IF;
		END $$;
	`)
	if err != nil {
		log.Warnf("Database: Failed to add tmdb_details columns to precached_content: %v", err)
	} else {
		log.Debugf("Database: Migration completed - tmdb_details columns added to precached_content")
	}
	// Add year column to torrent_cache if it doesn't exist
	_, err = d.db.Exec(`ALTER TABLE torrent_cache ADD COLUMN IF NOT EXISTS year INTEGER DEFAULT 0`)
	if err != nil {
		return fmt.Errorf("failed to add year column to torrent_cache: %v", err)
	}
	log.Debugf("Database: Migration completed - year column added to torrent_cache")
	return nil
}

// Basic database operations

// Set stores data in the specified table
func (d *Database) Set(table, key string, data []byte, metadata map[string]string) error {
	var query string
	var args []interface{}

	switch table {
	case "torrent_cache":
		query = `INSERT INTO torrent_cache (cache_key, scope, imdb_id, title, content_type, torrents, created_at) 
				 VALUES ($1, 'global', $2, $3, $4, $5, $6)
				 ON CONFLICT (cache_key, scope) DO UPDATE SET
				 imdb_id = $2, title = $3, content_type = $4, torrents = $5, created_at = $6`
		args = []interface{}{
			key,
			metadata["imdb_id"],
			metadata["title"],
			metadata["content_type"],
			data,
			time.Now(),
		}
	case "trakt_cache":
		query = `INSERT INTO trakt_cache (category, content, created_at) VALUES ($1, $2, $3)
				 ON CONFLICT (category) DO UPDATE SET content = $2, created_at = $3`
		args = []interface{}{key, data, time.Now()}
	case "metadata_cache":
		query = `INSERT INTO metadata_cache (cache_key, cache_type, content, created_at) VALUES ($1, $2, $3, $4)
				 ON CONFLICT (cache_key) DO UPDATE SET cache_type = $2, content = $3, created_at = $4`
		args = []interface{}{key, metadata["cache_type"], data, time.Now()}
	default:
		return fmt.Errorf("unknown table: %s", table)
	}

	_, err := d.db.Exec(query, args...)
	if err != nil {
		return fmt.Errorf("failed to set data in %s: %v", table, err)
	}

	return nil
}

// Get retrieves data from the specified table
func (d *Database) Get(table, key string) ([]byte, error) {
	var query string
	var data []byte

	switch table {
	case "torrent_cache":
		// Try memory cache first
		if v := d.memGet(key); v != nil {
			return v, nil
		}
		query = `SELECT torrents FROM torrent_cache WHERE cache_key = $1 AND scope = 'global'`
	case "trakt_cache":
		query = `SELECT content FROM trakt_cache WHERE category = $1`
	case "metadata_cache":
		query = `SELECT content FROM metadata_cache WHERE cache_key = $1`
	default:
		return nil, fmt.Errorf("unknown table: %s", table)
	}

	err := d.db.QueryRow(query, key).Scan(&data)
	if err != nil {
		if err == sql.ErrNoRows {
			return nil, fmt.Errorf("cache miss")
		}
		return nil, fmt.Errorf("failed to get data from %s: %v", table, err)
	}

	if table == "torrent_cache" {
		d.memSet(key, data)
	}
	return data, nil
}

// Cleanup performs database maintenance (refresh-only strategy, no deletion)
func (d *Database) Cleanup(retentionDays int) error {
	log.Info("Database.Cleanup called")
	log.Debugf("Database: Starting maintenance (keeping all cache forever, refresh-only strategy)", retentionDays)

	// Get pre-cleanup counts for reporting
	preCleanupStats := make(map[string]int)
	tables := []string{"torrent_cache", "metadata_cache", "trakt_cache"}

	for _, table := range tables {
		var count int
		query := fmt.Sprintf(`SELECT COUNT(*) FROM %s`, table)
		d.db.QueryRow(query).Scan(&count)
		preCleanupStats[table] = count
	}

	// Cache Strategy: Keep ALL cache forever, just refresh (never delete)
	// Comment out all automatic cleanup logic - we now keep all cache entries forever

	// // Old torrent_cache and metadata_cache cleanup (disabled)
	// standardTables := []string{"torrent_cache", "metadata_cache"}
	// for _, table := range standardTables {
	// 	query := fmt.Sprintf(`DELETE FROM %s WHERE created_at < ?`, table)
	// 	result, err := d.db.Exec(query, cutoffTime)
	// 	if err != nil {
	// 		return fmt.Errorf("failed to cleanup %s: %v", table, err)
	// 	}
	// 	cleaned, _ := result.RowsAffected()
	// 	totalCleaned += cleaned
	// 	log.Debugf("Database: %s cleanup - removed %d entries (older than %d days)", table, cleaned, retentionDays)
	// }

	// // Old Trakt cache cleanup (disabled)
	// traktCutoff := time.Now().AddDate(0, 0, -90)
	// traktResult, err := d.db.Exec(`DELETE FROM trakt_cache WHERE created_at < ?`, traktCutoff)
	// if err != nil {
	// 	return fmt.Errorf("failed to cleanup trakt_cache: %v", err)
	// }
	// traktCleaned, _ := traktResult.RowsAffected()
	// log.Debugf("Database: trakt_cache cleanup - removed %d entries (older than 90 days)", traktCleaned)

	totalCleaned := int64(0) // No entries cleaned under new strategy
	traktCleaned := int64(0) // No Trakt entries cleaned under new strategy
	log.Debugf("Database: Cache strategy changed - keeping ALL entries forever (refresh only), skipped cleanup")

	// Get post-cleanup counts
	postCleanupStats := make(map[string]int)
	for _, table := range tables {
		var count int
		query := fmt.Sprintf(`SELECT COUNT(*) FROM %s`, table)
		d.db.QueryRow(query).Scan(&count)
		postCleanupStats[table] = count
	}

	// Optimize database if significant cleanup occurred
	totalRemoved := totalCleaned + traktCleaned
	if totalRemoved > 0 {
		log.Debugf("Database: Optimizing database after removing %d total entries", totalRemoved)
		_, err := d.db.Exec(`VACUUM`)
		if err != nil {
			log.Errorf("Database: VACUUM failed: %v", err)
		} else {
			log.Debug("Database: VACUUM completed successfully")
		}
	}

	// Summary report
	log.Debugf("Database: Cleanup summary - torrent_cache: %d→%d, metadata_cache: %d→%d, trakt_cache: %d→%d (no automatic cleanup)",
		preCleanupStats["torrent_cache"], postCleanupStats["torrent_cache"],
		preCleanupStats["metadata_cache"], postCleanupStats["metadata_cache"],
		preCleanupStats["trakt_cache"], postCleanupStats["trakt_cache"])

	return nil
}

// Clear operations for cache refresh functionality
func (d *Database) ClearTable(table string) error {
	query := fmt.Sprintf(`DELETE FROM %s`, table)
	result, err := d.db.Exec(query)
	if err != nil {
		return fmt.Errorf("failed to clear %s: %v", table, err)
	}

	cleared, _ := result.RowsAffected()
	log.Debugf("Database: Cleared %d entries from %s", cleared, table)
	return nil
}

func (d *Database) ClearAll() error {
	tables := []string{"torrent_cache", "trakt_cache", "metadata_cache"}

	for _, table := range tables {
		if err := d.ClearTable(table); err != nil {
			return err
		}
	}

	// Optimize after clearing
	_, err := d.db.Exec(`VACUUM`)
	if err != nil {
		log.Warnf("Database: VACUUM after clear failed: %v", err)
	}
	// Reset memory cache
	d.memKeys = make([]string, len(d.memKeys))
	d.memValues = make([][]byte, len(d.memValues))
	d.memPos = 0
	log.Debugf("Database: Cleared all tables and optimized database")
	return nil
}

// Close closes the database connection
func (d *Database) Close() error {
	if d.db != nil {
		return d.db.Close()
	}
	return nil
}

// Specialized methods for torrent cache operations

// SetTorrentResults stores torrent search results for a movie/show with duplicate detection
func (d *Database) SetTorrentResults(cacheKey, imdbID, title, contentType string, torrents []byte) error {
	return d.SetTorrentResultsWithYear(cacheKey, imdbID, title, contentType, 0, torrents)
}

// SetTorrentResultsWithYear stores torrent search results with year information
func (d *Database) SetTorrentResultsWithYear(cacheKey, imdbID, title, contentType string, year int, torrents []byte) error {
	log.Debugf("Database.SetTorrentResults: cacheKey=%s, contentType=%s", cacheKey, contentType)
	if d.db == nil {
		return fmt.Errorf("database unavailable")
	}

	// LOG: Check if imdbID has corruption before normalization
	if strings.Contains(imdbID, ":") {
		log.Warnf("Database: SetTorrentResults received corrupted imdbID='%s' for cacheKey='%s', title='%s'", imdbID, cacheKey, title)
		// Extract stack trace to see who called this
		// Split to get just the base IMDB ID
		parts := strings.Split(imdbID, ":")
		imdbID = parts[0]
		log.Warnf("Database: Corrected to imdbID='%s'", imdbID)
	}

	normalizedIMDBID := d.normalizeIMDBID(imdbID)
	if normalizedIMDBID == "" {
		log.Warnf("Database: Skipping SetTorrentResults due to invalid imdbID='%s' for cacheKey='%s', title='%s'", imdbID, cacheKey, title)
		return nil
	}
	season, episode := d.extractSeasonEpisode(cacheKey, title)
	dimension := "series"
	if contentType == "movie" {
		dimension = "movie"
	} else if season > 0 && episode > 0 {
		dimension = "episode"
	} else if season > 0 {
		dimension = "season"
	}
	count, bestQuality, maxSeeders, hasMagnet := d.summarizeTorrents(torrents)

	// Skip storing entries with 0 torrents to prevent empty cache entries
	if count == 0 {
		log.Debugf("Database: Skipping storage of cache entry with 0 torrents for key: %s", cacheKey)
		return nil
	}

	scope := "global"
	// First check if record exists to preserve created_at
	var existingCreatedAt sql.NullString
	err := d.db.QueryRow(`SELECT created_at FROM torrent_cache WHERE cache_key = $1 AND scope = $2`, cacheKey, scope).Scan(&existingCreatedAt)

	var createdAt string
	if err == nil && existingCreatedAt.Valid {
		createdAt = existingCreatedAt.String
	} else {
		createdAt = time.Now().Format("2006-01-02 15:04:05")
	}

	query := `INSERT INTO torrent_cache (
        cache_key, scope, dimension, imdb_id, season, episode, title, content_type, year,
        torrent_count, best_quality, max_seeders, has_magnet, torrents, created_at, last_accessed
    ) VALUES (
        $1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12, $13, $14, $15, CURRENT_TIMESTAMP
    )
    ON CONFLICT (cache_key, scope) DO UPDATE SET
        dimension = $3, imdb_id = $4, season = $5, episode = $6, title = $7, content_type = $8, year = $9,
        torrent_count = $10, best_quality = $11, max_seeders = $12, has_magnet = $13,
        torrents = $14, created_at = $15, last_accessed = CURRENT_TIMESTAMP`
	result, err := d.db.Exec(query,
		cacheKey, scope, dimension, normalizedIMDBID, season, episode, title, contentType, year,
		count, bestQuality, maxSeeders, boolToInt(hasMagnet), torrents, createdAt,
	)
	if err != nil {
		return fmt.Errorf("failed to set torrent results: %v", err)
	}
	// Verify year was actually stored
	if year > 0 {
		var storedYear int
		if verifyErr := d.db.QueryRow(`SELECT year FROM torrent_cache WHERE cache_key = $1 AND scope = $2`, cacheKey, scope).Scan(&storedYear); verifyErr == nil {
			if storedYear != year {
				log.Warnf("Database: Year mismatch after storage - expected %d, got %d for cacheKey=%s", year, storedYear, cacheKey)
			} else {
				log.Debugf("Database: Verified year %d stored successfully for cacheKey=%s", year, cacheKey)
			}
		}
		// Also verify rows affected
		if rowsAffected, err := result.RowsAffected(); err == nil {
			if rowsAffected == 0 {
				log.Warnf("Database: No rows affected when storing year %d for cacheKey=%s", year, cacheKey)
			}
		}
	}
	// Clear any existing memory cache entry for this key before setting new data
	// This ensures we don't serve stale data from the ring buffer
	d.memDelete(cacheKey)
	d.memSet(cacheKey, torrents)
	return nil
}

// GetTorrentResults retrieves cached torrent search results
func (d *Database) GetTorrentResults(cacheKey string) ([]byte, error) {
	log.Infof("Database.GetTorrentResults: cacheKey=%s", cacheKey)
	if d.db == nil {
		return nil, fmt.Errorf("database unavailable")
	}
	if v := d.memGet(cacheKey); v != nil {
		return v, nil
	}
	var data []byte
	err := d.db.QueryRow(`SELECT torrents FROM torrent_cache WHERE cache_key = $1 AND scope = 'global'`, cacheKey).Scan(&data)
	if err != nil {
		if err == sql.ErrNoRows {
			return nil, fmt.Errorf("cache miss")
		}
		return nil, fmt.Errorf("failed to get data from torrent_cache: %v", err)
	}
	// Update last accessed time asynchronously with proper error handling
	go func() {
		if d.db != nil {
			_, updateErr := d.db.Exec(`UPDATE torrent_cache SET last_accessed = CURRENT_TIMESTAMP WHERE cache_key = $1 AND scope = 'global'`, cacheKey)
			if updateErr != nil {
				log.Debugf("Database: Failed to update last_accessed for %s: %v", cacheKey, updateErr)
			}
		}
	}()
	d.memSet(cacheKey, data)
	return data, nil
}

// GetTorrentCacheYear retrieves the year from a torrent cache entry
func (d *Database) GetTorrentCacheYear(cacheKey string) (int, error) {
	if d.db == nil {
		return 0, fmt.Errorf("database unavailable")
	}
	var year int
	err := d.db.QueryRow(`SELECT year FROM torrent_cache WHERE cache_key = $1 AND scope = 'global'`, cacheKey).Scan(&year)
	if err != nil {
		if err == sql.ErrNoRows {
			return 0, fmt.Errorf("cache entry not found")
		}
		return 0, fmt.Errorf("failed to get year from torrent_cache: %v", err)
	}
	return year, nil
}

// GetTorrentCacheYearByIMDB retrieves the year from an existing torrent cache entry by IMDB ID
func (d *Database) GetTorrentCacheYearByIMDB(imdbID, contentType string) (int, error) {
	if d.db == nil {
		return 0, fmt.Errorf("database unavailable")
	}
	var year int
	err := d.db.QueryRow(`SELECT year FROM torrent_cache WHERE imdb_id = $1 AND content_type = $2 AND scope = 'global' AND year > 0 ORDER BY created_at DESC LIMIT 1`, imdbID, contentType).Scan(&year)
	if err != nil {
		if err == sql.ErrNoRows {
			return 0, fmt.Errorf("cache entry not found")
		}
		return 0, fmt.Errorf("failed to get year from torrent_cache: %v", err)
	}
	return year, nil
}

// UpdateTorrentCacheYear updates the year for all cache entries matching the IMDB ID and content type
func (d *Database) UpdateTorrentCacheYear(imdbID, contentType string, year int) error {
	if d.db == nil {
		return fmt.Errorf("database unavailable")
	}
	if year <= 0 {
		return nil // Don't update with invalid year
	}
	_, err := d.db.Exec(`UPDATE torrent_cache SET year = $1 WHERE imdb_id = $2 AND content_type = $3 AND scope = 'global' AND (year = 0 OR year IS NULL)`, year, imdbID, contentType)
	if err != nil {
		return fmt.Errorf("failed to update year in torrent_cache: %v", err)
	}
	return nil
}

// GetTorrentCacheAge returns the age of cached content in hours (0 if not found)
func (d *Database) GetTorrentCacheAge(cacheKey string) (float64, error) {
	if d.db == nil {
		return 0, fmt.Errorf("database unavailable")
	}

	// First check for exact cache key match
	var createdAt time.Time
	err := d.db.QueryRow(`SELECT created_at FROM torrent_cache WHERE cache_key = $1 AND scope = 'global'`, cacheKey).Scan(&createdAt)
	if err == nil {
		ageHours := time.Since(createdAt).Hours()
		return ageHours, nil
	}

	if err != sql.ErrNoRows {
		return 0, fmt.Errorf("failed to get cache age: %v", err)
	}

	// For series cache keys, also check if there are any episodes cached for this series
	if strings.HasPrefix(cacheKey, "series_") {
		seriesIMDB := strings.TrimPrefix(cacheKey, "series_")

		// Get the most recent episode cache entry for this series
		var recentCreatedAt time.Time
		seriesErr := d.db.QueryRow(`SELECT created_at FROM torrent_cache WHERE imdb_id = $1 AND scope = 'global' AND cache_key LIKE $2 ORDER BY created_at DESC LIMIT 1`,
			seriesIMDB, "series_"+seriesIMDB+"_%").Scan(&recentCreatedAt)
		if seriesErr == nil {
			ageHours := time.Since(recentCreatedAt).Hours()
			log.Debugf("Database: GetTorrentCacheAge - Found series cache via episodes for %s (age: %.1f hours)", cacheKey, ageHours)
			return ageHours, nil
		}
	}

	return 0, fmt.Errorf("cache miss")
}

// HasTorrentResults reports whether a cache entry exists for the given key.
func (d *Database) HasTorrentResults(cacheKey string) bool {
	if d.db == nil {
		log.Debugf("Database: HasTorrentResults - database unavailable for key: %s", cacheKey)
		return false
	}
	if v := d.memGet(cacheKey); v != nil {
		log.Debugf("Database: HasTorrentResults - found in memory cache for key: %s", cacheKey)
		return true
	}
	var exists int
	err := d.db.QueryRow(`SELECT 1 FROM torrent_cache WHERE cache_key = $1 AND scope = 'global' LIMIT 1`, cacheKey).Scan(&exists)
	if err == nil {
		// Exact cache key match found
		log.Debugf("Database: HasTorrentResults - found exact cache key: %s", cacheKey)
		return true
	}

	// No exact match found - for series, check if there are any episodes cached
	if strings.HasPrefix(cacheKey, "series_") {
		seriesIMDB := strings.TrimPrefix(cacheKey, "series_")

		// Check if there are any episodes cached for this series
		var episodeCount int
		countErr := d.db.QueryRow(`SELECT COUNT(*) FROM torrent_cache WHERE imdb_id = $1 AND scope = 'global' AND cache_key LIKE $2`,
			seriesIMDB, "series_"+seriesIMDB+"_%").Scan(&episodeCount)
		if countErr == nil && episodeCount > 0 {
			log.Debugf("Database: HasTorrentResults - Found %d episode entries for series %s", episodeCount, seriesIMDB)
			return true
		}

		// Debug: Show what cache keys actually exist for this series
		var sampleKeys []string
		rows, _ := d.db.Query(`SELECT DISTINCT cache_key FROM torrent_cache WHERE imdb_id = $1 AND scope = 'global' LIMIT 5`, seriesIMDB)
		if rows != nil {
			defer rows.Close()
			for rows.Next() {
				var key string
				if rows.Scan(&key) == nil {
					sampleKeys = append(sampleKeys, key)
				}
			}
			if len(sampleKeys) > 0 {
				log.Debugf("Database: HasTorrentResults - Sample cache keys for series %s: %v", seriesIMDB, sampleKeys)
			} else {
				log.Debugf("Database: HasTorrentResults - No cache entries found for series %s", seriesIMDB)
			}
		}
	}

	// For movie cache keys, debug what cache keys actually exist for this IMDB ID
	if strings.HasPrefix(cacheKey, "movie_") {
		movieIMDB := strings.TrimPrefix(cacheKey, "movie_")

		// Debug: Show what cache keys actually exist for this movie
		var sampleKeys []string
		rows, _ := d.db.Query(`SELECT DISTINCT cache_key FROM torrent_cache WHERE imdb_id = $1 AND scope = 'global' LIMIT 5`, movieIMDB)
		if rows != nil {
			defer rows.Close()
			for rows.Next() {
				var key string
				if rows.Scan(&key) == nil {
					sampleKeys = append(sampleKeys, key)
				}
			}
			if len(sampleKeys) > 0 {
				log.Debugf("Database: HasTorrentResults - Sample cache keys for movie %s: %v", movieIMDB, sampleKeys)
			} else {
				log.Debugf("Database: HasTorrentResults - No cache entries found for movie %s", movieIMDB)
			}
		}
	}

	return false
}

// ClearTorrentCache removes a specific cache entry
func (d *Database) ClearTorrentCache(cacheKey string) error {
	if d.db == nil {
		return fmt.Errorf("database unavailable")
	}
	query := `DELETE FROM torrent_cache WHERE cache_key = $1 AND scope = 'global'`
	result, err := d.db.Exec(query, cacheKey)
	if err != nil {
		return fmt.Errorf("failed to clear cache: %v", err)
	}

	// Also clear from memory cache
	d.memDelete(cacheKey)

	if rows, err := result.RowsAffected(); err == nil && rows > 0 {
		log.Infof("Database: Cleared %d cache entries for %s", rows, cacheKey)
	}

	return nil
}

// normalizeIMDBID ensures consistent IMDB ID format and validates strictly as tt+digits
func (d *Database) normalizeIMDBID(imdbID string) string {
	if imdbID == "" {
		return ""
	}

	// Remove any existing "tt" prefix and whitespace
	imdbID = strings.TrimSpace(imdbID)

	// Handle empty or invalid IDs
	if imdbID == "0" || imdbID == "tt0" {
		return ""
	}

	if strings.HasPrefix(imdbID, "tt") {
		idPart := strings.TrimPrefix(imdbID, "tt")
		// Must be all digits
		if !regexp.MustCompile(`^\d+$`).MatchString(idPart) {
			return ""
		}
		// Ensure proper 7+ digit format with leading zeros
		if len(idPart) < 7 {
			idPart = strings.Repeat("0", 7-len(idPart)) + idPart
		}
		return "tt" + idPart
	}

	// Without prefix, only accept pure digits
	if !regexp.MustCompile(`^\d+$`).MatchString(imdbID) {
		return ""
	}
	// Add "tt" prefix and ensure 7+ digits with leading zeros
	if len(imdbID) < 7 {
		imdbID = strings.Repeat("0", 7-len(imdbID)) + imdbID
	}
	return "tt" + imdbID
}

// summarizeTorrents parses torrent JSON and extracts summary fields
func (d *Database) summarizeTorrents(torrents []byte) (count int, bestQuality string, maxSeeders int, hasMagnet bool) {
	var arr []interface{}
	if err := json.Unmarshal(torrents, &arr); err != nil {
		var wrapper map[string]interface{}
		if err2 := json.Unmarshal(torrents, &wrapper); err2 == nil {
			if rec, ok := wrapper["records"].([]interface{}); ok {
				arr = rec
			}
		}
	}
	count = len(arr)
	bestQ := 0
	qualityName := ""
	for _, it := range arr {
		m, ok := it.(map[string]interface{})
		if !ok {
			continue
		}
		if t, ok := m["Torrent"].(map[string]interface{}); ok {
			if s, ok := t["seeders"].(float64); ok {
				if int(s) > maxSeeders {
					maxSeeders = int(s)
				}
			}
			if mu, ok := t["magnetUrl"].(string); ok && mu != "" {
				hasMagnet = true
			}
		}
		if ti, ok := m["TitleInfo"].(map[string]interface{}); ok {
			if res, ok := ti["Resolution"].(float64); ok {
				if int(res) > bestQ {
					bestQ = int(res)
				}
			} else if q, ok := ti["Quality"].(string); ok {
				qualityName = q
			}
		}
	}
	if bestQ > 0 {
		bestQuality = utils.FormatResolution(bestQ)
	} else if qualityName != "" {
		bestQuality = qualityName
	} else {
		bestQuality = "Unknown"
	}
	return
}

// extractSeasonEpisode tries to parse season/episode from cacheKey or title
func (d *Database) extractSeasonEpisode(cacheKey, title string) (int, int) {
	// First try to parse underscore format from cacheKey: series_tt1234567_1_5 or series_tt1234567_s01e05
	// Pattern: series_ttXXXXXXX_season_episode or series_ttXXXXXXX_s01e05
	if strings.HasPrefix(cacheKey, "series_") {
		// Extract the part after series_ttXXXXXXX_
		parts := strings.Split(cacheKey, "_")
		if len(parts) >= 4 {
			// Format: series_tt1234567_season_episode
			if season, err := strconv.Atoi(parts[len(parts)-2]); err == nil {
				if episode, err := strconv.Atoi(parts[len(parts)-1]); err == nil {
					return season, episode
				}
			}
			// Try parsing s01e05 format from last part
			lastPart := parts[len(parts)-1]
			re := regexp.MustCompile(`(?i)s(\d{1,2})e(\d{1,2})`)
			if m := re.FindStringSubmatch(lastPart); len(m) == 3 {
				if sn, err := strconv.Atoi(m[1]); err == nil {
					if ep, err := strconv.Atoi(m[2]); err == nil {
						return sn, ep
					}
				}
			}
		}
	}

	// Fallback to parsing SxxEyy format from cacheKey or title
	parse := func(s string) (int, int) {
		re := regexp.MustCompile(`(?i)S(\d{1,2})E(\d{1,3})`)
		if m := re.FindStringSubmatch(s); len(m) == 3 {
			sn, _ := strconv.Atoi(m[1])
			ep, _ := strconv.Atoi(m[2])
			return sn, ep
		}
		return 0, 0
	}
	if sn, ep := parse(cacheKey); sn > 0 || ep > 0 {
		return sn, ep
	}
	return parse(title)
}

func boolToInt(b bool) int {
	if b {
		return 1
	}
	return 0
}

// GetDuplicatePreventionStats returns statistics about duplicate prevention
func (d *Database) GetDuplicatePreventionStats() (map[string]interface{}, error) {
	// Count total entries
	var totalEntries int
	err := d.db.QueryRow("SELECT COUNT(*) FROM torrent_cache").Scan(&totalEntries)
	if err != nil {
		return nil, fmt.Errorf("failed to count total entries: %v", err)
	}

	// Count unique IMDB IDs
	var uniqueIMDBIDs int
	err = d.db.QueryRow("SELECT COUNT(DISTINCT imdb_id) FROM torrent_cache WHERE imdb_id != ''").Scan(&uniqueIMDBIDs)
	if err != nil {
		return nil, fmt.Errorf("failed to count unique IMDB IDs: %v", err)
	}

	// Count potential duplicates (same IMDB ID, different cache keys)
	var potentialDuplicates int
	err = d.db.QueryRow(`
		SELECT COUNT(*) FROM (
			SELECT imdb_id, COUNT(*) as count 
			FROM torrent_cache 
			WHERE imdb_id != '' 
			GROUP BY imdb_id 
			HAVING COUNT(*) > 1
		)
	`).Scan(&potentialDuplicates)
	if err != nil {
		return nil, fmt.Errorf("failed to count potential duplicates: %v", err)
	}

	// Get sample of potential duplicates
	rows, err := d.db.Query(`
		SELECT imdb_id, title, COUNT(*) as count, GROUP_CONCAT(cache_key) as cache_keys
		FROM torrent_cache 
		WHERE imdb_id != '' 
		GROUP BY imdb_id 
		HAVING COUNT(*) > 1
		ORDER BY count DESC
		LIMIT 5
	`)
	if err != nil {
		return nil, fmt.Errorf("failed to query sample duplicates: %v", err)
	}
	defer rows.Close()

	var sampleDuplicates []map[string]interface{}
	for rows.Next() {
		var imdbID, title, cacheKeys string
		var count int

		err := rows.Scan(&imdbID, &title, &count, &cacheKeys)
		if err != nil {
			continue
		}

		sampleDuplicates = append(sampleDuplicates, map[string]interface{}{
			"imdb_id":    imdbID,
			"title":      title,
			"count":      count,
			"cache_keys": cacheKeys,
		})
	}

	return map[string]interface{}{
		"total_entries":        totalEntries,
		"unique_imdb_ids":      uniqueIMDBIDs,
		"potential_duplicates": potentialDuplicates,
		"duplicate_ratio":      float64(potentialDuplicates) / float64(uniqueIMDBIDs) * 100,
		"sample_duplicates":    sampleDuplicates,
		"prevention_enabled":   true,
	}, nil
}

// SetInfoHash stores a torrent's info hash by GID
func (d *Database) SetInfoHash(gid, infoHash string) error {
	if d.db == nil {
		return fmt.Errorf("database unavailable")
	}
	_, err := d.db.Exec(`INSERT INTO infohash_cache (gid, info_hash, created_at) VALUES ($1, $2, CURRENT_TIMESTAMP)
		ON CONFLICT (gid) DO UPDATE SET info_hash = $2, created_at = CURRENT_TIMESTAMP`, gid, infoHash)
	if err != nil {
		return fmt.Errorf("failed to set infohash: %v", err)
	}
	return nil
}

// GetInfoHash retrieves a cached info hash by GID
func (d *Database) GetInfoHash(gid string) (string, error) {
	if d.db == nil {
		return "", fmt.Errorf("database unavailable")
	}
	var infoHash string
	err := d.db.QueryRow(`SELECT info_hash FROM infohash_cache WHERE gid = $1`, gid).Scan(&infoHash)
	if err != nil {
		if err == sql.ErrNoRows {
			return "", fmt.Errorf("cache miss")
		}
		return "", fmt.Errorf("failed to get infohash: %v", err)
	}
	return infoHash, nil
}

// Specialized methods for Trakt cache operations

// SetTraktContent stores Trakt content (trending/popular movies/shows)
func (d *Database) SetTraktContent(category string, content []byte) error {
	metadata := map[string]string{
		"cache_type": "trakt",
	}
	return d.Set("trakt_cache", category, content, metadata)
}

// GetTraktContent retrieves cached Trakt content
func (d *Database) GetTraktContent(category string) ([]byte, error) {
	return d.Get("trakt_cache", category)
}

// Specialized methods for TMDB images cache operations

// SetTmdbImages stores TMDB images data for a movie/show
func (d *Database) SetTmdbImages(tmdbId, mediaType string, imagesData []byte) error {
	if d.db == nil {
		return fmt.Errorf("database unavailable")
	}

	query := `INSERT INTO tmdb_images_cache (tmdb_id, media_type, images_data, created_at) VALUES ($1, $2, $3, CURRENT_TIMESTAMP)
		ON CONFLICT (tmdb_id, media_type) DO UPDATE SET images_data = $3, created_at = CURRENT_TIMESTAMP`
	_, err := d.db.Exec(query, tmdbId, mediaType, imagesData)
	if err != nil {
		return fmt.Errorf("failed to set TMDB images: %v", err)
	}

	log.Debugf("Database: Cached TMDB images for %s/%s", tmdbId, mediaType)
	return nil
}

// GetTmdbImages retrieves cached TMDB images data
func (d *Database) GetTmdbImages(tmdbId, mediaType string) ([]byte, error) {
	if d.db == nil {
		return nil, fmt.Errorf("database unavailable")
	}

	var imagesData []byte
	err := d.db.QueryRow(`SELECT images_data FROM tmdb_images_cache WHERE tmdb_id = $1 AND media_type = $2`, tmdbId, mediaType).Scan(&imagesData)
	if err != nil {
		if err == sql.ErrNoRows {
			return nil, fmt.Errorf("cache miss")
		}
		return nil, fmt.Errorf("failed to get TMDB images: %v", err)
	}

	log.Debugf("Database: Retrieved cached TMDB images for %s/%s", tmdbId, mediaType)
	return imagesData, nil
}

// HasTmdbImages reports whether TMDB images are cached for the given tmdbId and mediaType
func (d *Database) HasTmdbImages(tmdbId, mediaType string) bool {
	if d.db == nil {
		return false
	}

	var exists int
	err := d.db.QueryRow(`SELECT 1 FROM tmdb_images_cache WHERE tmdb_id = $1 AND media_type = $2 LIMIT 1`, tmdbId, mediaType).Scan(&exists)
	if err != nil {
		return false
	}
	return exists == 1
}

// ClearTmdbImages removes cached TMDB images for a specific tmdbId and mediaType
func (d *Database) ClearTmdbImages(tmdbId, mediaType string) error {
	if d.db == nil {
		return fmt.Errorf("database unavailable")
	}

	query := `DELETE FROM tmdb_images_cache WHERE tmdb_id = $1 AND media_type = $2`
	result, err := d.db.Exec(query, tmdbId, mediaType)
	if err != nil {
		return fmt.Errorf("failed to clear TMDB images cache: %v", err)
	}

	if rows, err := result.RowsAffected(); err == nil && rows > 0 {
		log.Infof("Database: Cleared TMDB images cache for %s/%s", tmdbId, mediaType)
	}

	return nil
}

// ClearAllTmdbImages removes all TMDB images cache entries
func (d *Database) ClearAllTmdbImages() error {
	if d.db == nil {
		return fmt.Errorf("database unavailable")
	}

	query := `DELETE FROM tmdb_images_cache`
	result, err := d.db.Exec(query)
	if err != nil {
		return fmt.Errorf("failed to clear all TMDB images cache: %v", err)
	}

	if rows, err := result.RowsAffected(); err == nil && rows > 0 {
		log.Infof("Database: Cleared %d TMDB images cache entries", rows)
	}

	return nil
}

// ClearTraktCache removes all Trakt cache entries (for manual refresh operations)
// Note: Automatic cleanup no longer deletes Trakt cache entries - they are kept forever and only refreshed
func (d *Database) ClearTraktCache() error {
	log.Debugf("Database: Clearing all Trakt cache entries for manual refresh")
	return d.ClearTable("trakt_cache")
}

// GetTraktStats returns Trakt cache statistics
func (d *Database) GetTraktStats() (map[string]interface{}, error) {
	stats := make(map[string]interface{})

	// Match categories generated by cache keys (e.g. trending_movies_50)
	categoryPatterns := map[string]string{
		"trending_movies": "trending_movies%",
		"popular_movies":  "popular_movies%",
		"trending_shows":  "trending_shows%",
		"popular_shows":   "popular_shows%",
	}

	totalEntries := 0

	for category, pattern := range categoryPatterns {
		var count int
		query := `SELECT COUNT(*) FROM trakt_cache WHERE category LIKE $1`
		if err := d.db.QueryRow(query, pattern).Scan(&count); err != nil {
			return nil, fmt.Errorf("failed to count %s: %v", category, err)
		}
		stats[category+"_entries"] = count
		totalEntries += count
	}

	stats["total_entries"] = totalEntries
	stats["categories"] = len(categoryPatterns)
	return stats, nil
}

// Specialized methods for metadata cache operations

// SetMetadata stores metadata (CineMeta, indexers)
func (d *Database) SetMetadata(cacheKey, cacheType string, content []byte) error {
	metadata := map[string]string{
		"cache_type": cacheType,
	}
	return d.Set("metadata_cache", cacheKey, content, metadata)
}

// GetMetadata retrieves cached metadata
func (d *Database) GetMetadata(cacheKey string) ([]byte, error) {
	return d.Get("metadata_cache", cacheKey)
}

// GetMetadataWithTimestamp retrieves cached metadata along with its creation time.
func (d *Database) GetMetadataWithTimestamp(cacheKey string) ([]byte, time.Time, error) {
	if d.db == nil {
		return nil, time.Time{}, fmt.Errorf("database unavailable")
	}
	var content []byte
	var createdAt time.Time
	err := d.db.QueryRow(`SELECT content, created_at FROM metadata_cache WHERE cache_key = $1`, cacheKey).Scan(&content, &createdAt)
	if err != nil {
		if err == sql.ErrNoRows {
			return nil, time.Time{}, fmt.Errorf("cache miss")
		}
		return nil, time.Time{}, fmt.Errorf("failed to get metadata %s: %v", cacheKey, err)
	}
	return content, createdAt, nil
}

// DeleteMetadata removes a specific metadata entry
func (d *Database) DeleteMetadata(cacheKey string) error {
	query := `DELETE FROM metadata_cache WHERE cache_key = $1`
	_, err := d.db.Exec(query, cacheKey)
	if err != nil {
		return fmt.Errorf("failed to delete metadata %s: %v", cacheKey, err)
	}
	log.Infof("Database: Deleted metadata entry %s", cacheKey)
	return nil
}

// simple ring-buffer cache helpers (best-effort, not strict LRU)
func (d *Database) memGet(key string) []byte {
	if d.memKeys == nil {
		return nil
	}
	for i := 0; i < len(d.memKeys); i++ {
		if d.memKeys[i] == key && d.memValues[i] != nil {
			return d.memValues[i]
		}
	}
	return nil
}

func (d *Database) memSet(key string, val []byte) {
	if len(d.memKeys) == 0 {
		return
	}
	d.memKeys[d.memPos] = key
	d.memValues[d.memPos] = val
	d.memPos = (d.memPos + 1) % len(d.memKeys)
}

func (d *Database) memDelete(key string) {
	if d.memKeys == nil {
		return
	}
	for i := 0; i < len(d.memKeys); i++ {
		if d.memKeys[i] == key {
			d.memKeys[i] = ""
			d.memValues[i] = nil
		}
	}
}

// ClearMetadataByType removes all metadata entries of a specific type
func (d *Database) ClearMetadataByType(cacheType string) error {
	query := `DELETE FROM metadata_cache WHERE cache_type = $1`
	result, err := d.db.Exec(query, cacheType)
	if err != nil {
		return fmt.Errorf("failed to clear metadata type %s: %v", cacheType, err)
	}

	cleared, _ := result.RowsAffected()
	log.Infof("Database: Cleared %d entries of type %s", cleared, cacheType)
	return nil
}

// ClearAllMetadata removes all metadata cache entries
func (d *Database) ClearAllMetadata() error {
	return d.ClearTable("metadata_cache")
}

// GetMetadataStats returns metadata cache statistics
func (d *Database) GetMetadataStats() (map[string]interface{}, error) {
	stats := make(map[string]interface{})

	// Count entries by type
	types := []string{"cinemeta", "indexers"}
	totalEntries := 0

	for _, cacheType := range types {
		var count int
		query := `SELECT COUNT(*) FROM metadata_cache WHERE cache_type = $1`
		err := d.db.QueryRow(query, cacheType).Scan(&count)
		if err != nil {
			return nil, fmt.Errorf("failed to count %s metadata: %v", cacheType, err)
		}
		stats[cacheType+"_entries"] = count
		totalEntries += count
	}

	stats["total_entries"] = totalEntries
	stats["types"] = len(types)
	return stats, nil
}

// Query executes a query and returns the rows with performance monitoring
func (d *Database) Query(query string, args ...interface{}) (*sql.Rows, error) {
	start := time.Now()
	rows, err := d.db.Query(query, args...)
	duration := time.Since(start)

	// Log slow queries (>10ms) for performance monitoring
	if duration > 10*time.Millisecond {
		log.Debugf("Database: Slow query (%.2fms): %s", float64(duration.Nanoseconds())/1e6, query)
	}

	return rows, err
}

// QueryRow executes a query and returns a single row with performance monitoring
func (d *Database) QueryRow(query string, args ...interface{}) *sql.Row {
	start := time.Now()
	row := d.db.QueryRow(query, args...)
	duration := time.Since(start)

	// Log slow queries (>10ms) for performance monitoring
	if duration > 10*time.Millisecond {
		log.Debugf("Database: Slow query (%.2fms): %s", float64(duration.Nanoseconds())/1e6, query)
	}

	return row
}

// Exec executes a query without returning any rows with performance monitoring
func (d *Database) Exec(query string, args ...interface{}) (sql.Result, error) {
	start := time.Now()
	result, err := d.db.Exec(query, args...)
	duration := time.Since(start)

	// Log slow queries (>10ms) for performance monitoring
	if duration > 10*time.Millisecond {
		log.Debugf("Database: Slow query (%.2fms): %s", float64(duration.Nanoseconds())/1e6, query)
	}

	return result, err
}

// Episode Discovery Methods

// SetEpisodeDiscovery stores discovered episode information
func (d *Database) SetEpisodeDiscovery(seriesID string, season, episode int, torrentTitle, quality, indexerName string) error {
	query := `INSERT INTO episode_discovery 
		(series_id, season_number, episode_number, torrent_title, quality, indexer_name, discovered_at) 
		VALUES ($1, $2, $3, $4, $5, $6, $7)
		ON CONFLICT (series_id, season_number, episode_number, torrent_title) DO UPDATE SET
		quality = $5, indexer_name = $6, discovered_at = $7`

	_, err := d.db.Exec(query, seriesID, season, episode, torrentTitle, quality, indexerName, time.Now())
	if err != nil {
		return fmt.Errorf("failed to set episode discovery: %v", err)
	}

	return nil
}

// GetDiscoveredEpisodes retrieves all discovered episodes for a series/season
func (d *Database) GetDiscoveredEpisodes(seriesID string, season int) ([]EpisodeDiscovery, error) {
	query := `SELECT series_id, season_number, episode_number, torrent_title, quality, indexer_name, discovered_at 
		FROM episode_discovery 
		WHERE series_id = $1 AND season_number = $2 
		ORDER BY episode_number, discovered_at DESC`

	rows, err := d.db.Query(query, seriesID, season)
	if err != nil {
		return nil, fmt.Errorf("failed to get discovered episodes: %v", err)
	}
	defer rows.Close()

	var episodes []EpisodeDiscovery
	for rows.Next() {
		var ep EpisodeDiscovery
		err := rows.Scan(&ep.SeriesID, &ep.SeasonNumber, &ep.EpisodeNumber,
			&ep.TorrentTitle, &ep.Quality, &ep.IndexerName, &ep.DiscoveredAt)
		if err != nil {
			return nil, fmt.Errorf("failed to scan episode discovery: %v", err)
		}
		episodes = append(episodes, ep)
	}

	return episodes, nil
}

// GetUniqueEpisodeNumbers returns unique episode numbers for a series/season
func (d *Database) GetUniqueEpisodeNumbers(seriesID string, season int) ([]int, error) {
	query := `SELECT DISTINCT episode_number 
		FROM episode_discovery 
		WHERE series_id = $1 AND season_number = $2 
		ORDER BY episode_number`

	rows, err := d.db.Query(query, seriesID, season)
	if err != nil {
		return nil, fmt.Errorf("failed to get unique episode numbers: %v", err)
	}
	defer rows.Close()

	var episodes []int
	for rows.Next() {
		var episode int
		if err := rows.Scan(&episode); err != nil {
			return nil, fmt.Errorf("failed to scan episode number: %v", err)
		}
		episodes = append(episodes, episode)
	}

	return episodes, nil
}

// SetEpisodeCoverage stores episode coverage report
func (d *Database) SetEpisodeCoverage(seriesID string, season, totalEpisodes, discoveredEpisodes int, missingEpisodes []int, coveragePercentage float64) error {
	missingJSON, _ := json.Marshal(missingEpisodes)

	query := `INSERT INTO episode_coverage 
		(series_id, season_number, total_episodes, discovered_episodes, missing_episodes, coverage_percentage, last_updated) 
		VALUES ($1, $2, $3, $4, $5, $6, $7)
		ON CONFLICT (series_id, season_number) DO UPDATE SET
		total_episodes = $3, discovered_episodes = $4, missing_episodes = $5,
		coverage_percentage = $6, last_updated = $7`

	_, err := d.db.Exec(query, seriesID, season, totalEpisodes, discoveredEpisodes,
		string(missingJSON), coveragePercentage, time.Now())
	if err != nil {
		return fmt.Errorf("failed to set episode coverage: %v", err)
	}

	return nil
}

// GetEpisodeCoverage retrieves coverage report for a series/season
func (d *Database) GetEpisodeCoverage(seriesID string, season int) (*EpisodeCoverage, error) {
	query := `SELECT series_id, season_number, total_episodes, discovered_episodes, 
		missing_episodes, coverage_percentage, last_updated 
		FROM episode_coverage 
		WHERE series_id = $1 AND season_number = $2`

	var coverage EpisodeCoverage
	var missingJSON string

	err := d.db.QueryRow(query, seriesID, season).Scan(
		&coverage.SeriesID, &coverage.SeasonNumber, &coverage.TotalEpisodes,
		&coverage.DiscoveredEpisodes, &missingJSON, &coverage.CoveragePercentage, &coverage.LastUpdated)

	if err != nil {
		if err == sql.ErrNoRows {
			return nil, fmt.Errorf("coverage report not found")
		}
		return nil, fmt.Errorf("failed to get episode coverage: %v", err)
	}

	// Parse missing episodes JSON
	if missingJSON != "" {
		json.Unmarshal([]byte(missingJSON), &coverage.MissingEpisodes)
	}

	return &coverage, nil
}

// GetEpisodeCoverageCount returns the total number of episode coverage entries
func (d *Database) GetEpisodeCoverageCount() (int, error) {
	query := `SELECT COUNT(*) FROM episode_coverage`
	var count int
	err := d.db.QueryRow(query).Scan(&count)
	if err != nil {
		return 0, fmt.Errorf("failed to get episode coverage count: %v", err)
	}
	return count, nil
}

// GetSeriesCoverageStats returns coverage statistics for a series
func (d *Database) GetSeriesCoverageStats(seriesID string) (map[string]interface{}, error) {
	query := `SELECT season_number, total_episodes, discovered_episodes, coverage_percentage 
		FROM episode_coverage 
		WHERE series_id = $1 
		ORDER BY season_number`

	rows, err := d.db.Query(query, seriesID)
	if err != nil {
		return nil, fmt.Errorf("failed to get series coverage stats: %v", err)
	}
	defer rows.Close()

	stats := make(map[string]interface{})
	var seasons []map[string]interface{}
	totalEpisodes := 0
	totalDiscovered := 0

	for rows.Next() {
		var season, total, discovered int
		var coverage float64

		if err := rows.Scan(&season, &total, &discovered, &coverage); err != nil {
			return nil, fmt.Errorf("failed to scan coverage stats: %v", err)
		}

		seasonStats := map[string]interface{}{
			"season":           season,
			"total_episodes":   total,
			"discovered":       discovered,
			"coverage_percent": coverage,
		}
		seasons = append(seasons, seasonStats)

		totalEpisodes += total
		totalDiscovered += discovered
	}

	stats["series_id"] = seriesID
	stats["seasons"] = seasons
	stats["total_episodes"] = totalEpisodes
	stats["total_discovered"] = totalDiscovered
	stats["overall_coverage"] = 0.0
	if totalEpisodes > 0 {
		stats["overall_coverage"] = float64(totalDiscovered) / float64(totalEpisodes) * 100
	}

	return stats, nil
}

// CleanupEpisodeDiscovery performs episode discovery maintenance (keep forever strategy)
func (d *Database) CleanupEpisodeDiscovery(retentionDays int) error {
	// Episode discovery strategy: Keep forever, just refresh (never delete)
	// Comment out old cleanup logic - we now keep episode discovery entries forever

	// // Old cleanup logic (disabled)
	// cutoffTime := time.Now().AddDate(0, 0, -retentionDays)
	// query := `DELETE FROM episode_discovery WHERE discovered_at < ?`
	// result, err := d.db.Exec(query, cutoffTime)
	// if err != nil {
	// 	return fmt.Errorf("failed to cleanup episode discovery: %v", err)
	// }
	// cleaned, _ := result.RowsAffected()
	// Infof("Database: Episode discovery cleanup - removed %d entries (older than %d days)", cleaned, retentionDays)

	log.Infof("Database: Episode discovery maintenance - keeping all entries forever (refresh-only strategy)")
	return nil
}

// Episode Discovery Types
type EpisodeDiscovery struct {
	SeriesID      string    `json:"series_id"`
	SeasonNumber  int       `json:"season_number"`
	EpisodeNumber int       `json:"episode_number"`
	TorrentTitle  string    `json:"torrent_title"`
	Quality       string    `json:"quality"`
	IndexerName   string    `json:"indexer_name"`
	DiscoveredAt  time.Time `json:"discovered_at"`
}

// ConversionTask represents a queued conversion job
type ConversionTask struct {
	ID            int       `json:"id"`
	SeriesID      string    `json:"series_id"`
	SeasonNumber  int       `json:"season_number"`
	EpisodeNumber int       `json:"episode_number"`
	Priority      int       `json:"priority"`
	State         string    `json:"state"`
	Attempts      int       `json:"attempts"`
	LastError     string    `json:"last_error"`
	RunAfter      time.Time `json:"run_after"`
	CreatedAt     time.Time `json:"created_at"`
	UpdatedAt     time.Time `json:"updated_at"`
}

// CreateConversionTask inserts a new conversion task (idempotent check not performed)
func (d *Database) CreateConversionTask(seriesID string, season, episode, priority int) error {
	if d.db == nil {
		return fmt.Errorf("database unavailable")
	}
	query := `INSERT INTO conversion_tasks (series_id, season_number, episode_number, priority, state, attempts, created_at, updated_at) VALUES ($1, $2, $3, $4, 'pending', 0, CURRENT_TIMESTAMP, CURRENT_TIMESTAMP)`
	_, err := d.db.Exec(query, seriesID, season, episode, priority)
	if err != nil {
		return fmt.Errorf("failed to create conversion task: %v", err)
	}
	return nil
}

// ClaimNextConversionTask atomically claims the next pending task and returns it.
func (d *Database) ClaimNextConversionTask() (*ConversionTask, error) {
	if d.db == nil {
		return nil, fmt.Errorf("database unavailable")
	}

	// Find id of next pending task
	var id int
	row := d.db.QueryRow(`SELECT id FROM conversion_tasks WHERE state = 'pending' AND run_after <= CURRENT_TIMESTAMP ORDER BY priority DESC, created_at ASC LIMIT 1`)
	if err := row.Scan(&id); err != nil {
		if err == sql.ErrNoRows {
			return nil, nil
		}
		return nil, fmt.Errorf("failed to query next conversion task: %v", err)
	}

	// Claim it by setting state=in_progress and increment attempts
	if _, err := d.db.Exec(`UPDATE conversion_tasks SET state = 'in_progress', attempts = attempts + 1, updated_at = CURRENT_TIMESTAMP WHERE id = $1 AND state = 'pending'`, id); err != nil {
		return nil, fmt.Errorf("failed to claim conversion task: %v", err)
	}

	// Read full task
	var t ConversionTask
	var lastError sql.NullString
	var runAfterStr sql.NullString
	err := d.db.QueryRow(`SELECT id, series_id, season_number, episode_number, priority, state, attempts, last_error, run_after, created_at, updated_at FROM conversion_tasks WHERE id = $1`, id).
		Scan(&t.ID, &t.SeriesID, &t.SeasonNumber, &t.EpisodeNumber, &t.Priority, &t.State, &t.Attempts, &lastError, &runAfterStr, &t.CreatedAt, &t.UpdatedAt)
	if err != nil {
		return nil, fmt.Errorf("failed to fetch claimed task: %v", err)
	}
	if lastError.Valid {
		t.LastError = lastError.String
	}
	if runAfterStr.Valid {
		if ts, err := time.Parse("2006-01-02 15:04:05", runAfterStr.String); err == nil {
			t.RunAfter = ts
		}
	}
	return &t, nil
}

// MarkConversionTaskDone marks a task as done and sets updated_at
func (d *Database) MarkConversionTaskDone(id int) error {
	if d.db == nil {
		return fmt.Errorf("database unavailable")
	}
	_, err := d.db.Exec(`UPDATE conversion_tasks SET state = 'done', updated_at = CURRENT_TIMESTAMP WHERE id = $1`, id)
	if err != nil {
		return fmt.Errorf("failed to mark conversion task done: %v", err)
	}
	return nil
}

// MarkConversionTaskFailed marks a task failed, records the error and schedules retry
func (d *Database) MarkConversionTaskFailed(id int, errMsg string, nextRunAfter time.Time) error {
	if d.db == nil {
		return fmt.Errorf("database unavailable")
	}
	_, err := d.db.Exec(`UPDATE conversion_tasks SET state = 'failed', last_error = $1, run_after = $2, updated_at = CURRENT_TIMESTAMP WHERE id = $3`, errMsg, nextRunAfter, id)
	if err != nil {
		return fmt.Errorf("failed to mark conversion task failed: %v", err)
	}
	return nil
}

// RequeueConversionTask sets task back to pending with optional delay
func (d *Database) RequeueConversionTask(id int, delay time.Duration) error {
	if d.db == nil {
		return fmt.Errorf("database unavailable")
	}
	runAfter := time.Now().Add(delay)
	_, err := d.db.Exec(`UPDATE conversion_tasks SET state = 'pending', run_after = $1, updated_at = CURRENT_TIMESTAMP WHERE id = $2`, runAfter, id)
	if err != nil {
		return fmt.Errorf("failed to requeue conversion task: %v", err)
	}
	return nil
}

type EpisodeCoverage struct {
	SeriesID           string    `json:"series_id"`
	SeasonNumber       int       `json:"season_number"`
	TotalEpisodes      int       `json:"total_episodes"`
	DiscoveredEpisodes int       `json:"discovered_episodes"`
	MissingEpisodes    []int     `json:"missing_episodes"`
	CoveragePercentage float64   `json:"coverage_percentage"`
	LastUpdated        time.Time `json:"last_updated"`
}

// HealthCheck performs comprehensive database health checks
func (d *Database) HealthCheck() error {
	if d.db == nil {
		return fmt.Errorf("database connection is nil")
	}

	// Test basic connectivity
	if err := d.db.Ping(); err != nil {
		return fmt.Errorf("database ping failed: %w", err)
	}

	// Test read access to critical tables
	if err := d.checkTableAccess(); err != nil {
		return fmt.Errorf("table access check failed: %w", err)
	}

	// Test write access
	if err := d.testWriteAccess(); err != nil {
		return fmt.Errorf("write access check failed: %w", err)
	}

	return nil
}

// checkTableAccess tests read access to all critical tables
func (d *Database) checkTableAccess() error {
	tables := []string{"torrent_cache", "episode_discovery", "episode_coverage", "trakt_cache", "metadata_cache"}

	for _, table := range tables {
		var count int
		query := fmt.Sprintf("SELECT COUNT(*) FROM %s LIMIT 1", table)
		if err := d.db.QueryRow(query).Scan(&count); err != nil {
			return fmt.Errorf("failed to access table %s: %w", table, err)
		}
	}

	return nil
}

// testWriteAccess tests write access by attempting to update last_accessed
func (d *Database) testWriteAccess() error {
	// Use a lightweight test that doesn't require actual data
	query := `UPDATE torrent_cache SET last_accessed = CURRENT_TIMESTAMP WHERE cache_key = $1`
	result, err := d.db.Exec(query, "health_check_test")
	if err != nil {
		return fmt.Errorf("write test failed: %w", err)
	}

	// If no rows were affected, that's fine - just means the key doesn't exist
	// The important thing is that the query executed without error
	rowsAffected, err := result.RowsAffected()
	if err != nil {
		log.Debugf("Could not get rows affected for health check write test: %v", err)
	}

	log.Debugf("Database health check write test completed (affected %d rows)", rowsAffected)
	return nil
}

// GetStats returns comprehensive database statistics
func (d *Database) GetStats() (map[string]interface{}, error) {
	if d.db == nil {
		return nil, fmt.Errorf("database unavailable")
	}

	stats := make(map[string]interface{})

	// Get table sizes
	tableStats := make(map[string]int)
	tables := []string{
		"torrent_cache",
		"episode_discovery",
		"episode_coverage",
		"trakt_cache",
		"metadata_cache",
		"infohash_cache",
	}

	for _, table := range tables {
		var count int
		query := fmt.Sprintf("SELECT COUNT(*) FROM %s", table)
		if err := d.db.QueryRow(query).Scan(&count); err != nil {
			log.Warnf("Failed to get count for table %s: %v", table, err)
			count = -1 // Indicate error
		}
		tableStats[table] = count
	}

	stats["table_counts"] = tableStats

	// Get database info
	var dbInfo map[string]interface{}
	dbInfo, err := d.getDatabaseInfo()
	if err != nil {
		log.Warnf("Failed to get database info: %v", err)
	} else {
		stats["database_info"] = dbInfo
	}

	// Get memory cache stats
	stats["memory_cache"] = map[string]interface{}{
		"keys_count":   len(d.memKeys),
		"values_count": len(d.memValues),
		"current_pos":  d.memPos,
		"capacity":     cap(d.memKeys),
	}

	return stats, nil
}

// GetCacheStatsByType returns cache statistics broken down by content type (movies vs series)
func (d *Database) GetCacheStatsByType() (map[string]interface{}, error) {
	if d.db == nil {
		return nil, fmt.Errorf("database unavailable")
	}

	stats := make(map[string]interface{})

	// Get movie cache stats
	var movieCount int
	err := d.db.QueryRow(`SELECT COUNT(*) FROM torrent_cache WHERE cache_key LIKE 'movie_%' AND scope = 'global'`).Scan(&movieCount)
	if err != nil {
		log.Warnf("Failed to get movie cache count: %v", err)
		movieCount = -1
	}

	// Get series cache stats
	var seriesCount int
	err = d.db.QueryRow(`SELECT COUNT(*) FROM torrent_cache WHERE cache_key LIKE 'series_%' AND scope = 'global'`).Scan(&seriesCount)
	if err != nil {
		log.Warnf("Failed to get series cache count: %v", err)
		seriesCount = -1
	}

	// Get total cache stats
	var totalCount int
	err = d.db.QueryRow(`SELECT COUNT(*) FROM torrent_cache WHERE scope = 'global'`).Scan(&totalCount)
	if err != nil {
		log.Warnf("Failed to get total cache count: %v", err)
		totalCount = -1
	}

	stats["movies"] = map[string]interface{}{
		"cached_count": movieCount,
		"type":         "movies",
	}

	stats["series"] = map[string]interface{}{
		"cached_count": seriesCount,
		"type":         "series",
	}

	stats["total"] = map[string]interface{}{
		"cached_count": totalCount,
		"type":         "all",
	}

	// Calculate percentages
	if totalCount > 0 {
		moviePercentage := float64(movieCount) / float64(totalCount) * 100
		seriesPercentage := float64(seriesCount) / float64(totalCount) * 100

		stats["movies"].(map[string]interface{})["percentage"] = moviePercentage
		stats["series"].(map[string]interface{})["percentage"] = seriesPercentage
	}

	return stats, nil
}

// GetSeriesCacheStats returns detailed cache statistics for a specific series
func (d *Database) GetSeriesCacheStats(seriesIMDBID string) (map[string]interface{}, error) {
	if d.db == nil {
		return nil, fmt.Errorf("database unavailable")
	}

	stats := make(map[string]interface{})
	normalizedIMDBID := d.normalizeIMDBID(seriesIMDBID)
	log.Debugf("Database: GetSeriesCacheStats for series %s (normalized: %s)", seriesIMDBID, normalizedIMDBID)

	// Get cached seasons for this series
	var cachedSeasons []int
	seasonQuery := `SELECT DISTINCT season FROM torrent_cache WHERE imdb_id = $1 AND season > 0 ORDER BY season`
	rows, err := d.db.Query(seasonQuery, normalizedIMDBID)
	if err != nil {
		log.Warnf("Failed to get cached seasons for series %s: %v", seriesIMDBID, err)
	} else {
		defer rows.Close()
		for rows.Next() {
			var season int
			if err := rows.Scan(&season); err == nil {
				cachedSeasons = append(cachedSeasons, season)
			}
		}
		log.Debugf("Database: Found %d cached seasons for series %s: %v", len(cachedSeasons), seriesIMDBID, cachedSeasons)
	}

	// Get cached episodes count per season
	seasonStats := make(map[int]map[string]interface{})
	for _, season := range cachedSeasons {
		var episodeCount int
		err := d.db.QueryRow(`SELECT COUNT(DISTINCT episode) FROM torrent_cache WHERE imdb_id = $1 AND season = $2 AND episode > 0`, normalizedIMDBID, season).Scan(&episodeCount)
		if err != nil {
			log.Warnf("Failed to get episode count for series %s season %d: %v", seriesIMDBID, season, err)
			episodeCount = 0
		}

		seasonStats[season] = map[string]interface{}{
			"season":          season,
			"cached_episodes": episodeCount,
		}
	}

	// Get total episodes per season from episode_coverage if available
	totalEpisodesQuery := `SELECT season_number, total_episodes FROM episode_coverage WHERE series_id = $1 ORDER BY season_number`
	rows, err = d.db.Query(totalEpisodesQuery, normalizedIMDBID)
	if err == nil {
		defer rows.Close()
		for rows.Next() {
			var season, totalEpisodes int
			if err := rows.Scan(&season, &totalEpisodes); err == nil {
				if seasonData, exists := seasonStats[season]; exists {
					seasonData["total_episodes"] = totalEpisodes
					seasonData["coverage_percentage"] = 0
					if totalEpisodes > 0 {
						cachedEpisodes := seasonData["cached_episodes"].(int)
						seasonData["coverage_percentage"] = float64(cachedEpisodes) / float64(totalEpisodes) * 100
					}
				}
			}
		}
	}

	// Calculate overall statistics
	totalCachedSeasons := len(cachedSeasons)
	totalCachedEpisodes := 0
	totalAvailableEpisodes := 0

	for _, seasonData := range seasonStats {
		totalCachedEpisodes += seasonData["cached_episodes"].(int)
		if totalEpisodes, exists := seasonData["total_episodes"]; exists {
			totalAvailableEpisodes += totalEpisodes.(int)
		}
	}

	// If we have cached episodes but incomplete coverage data, use intelligent fallback
	if totalAvailableEpisodes == 0 && totalCachedEpisodes > 0 {
		// No coverage data at all - use cached episodes as baseline
		totalAvailableEpisodes = totalCachedEpisodes
		log.Debugf("Database: No coverage data for series %s, using cached episodes as baseline: %d episodes", seriesIMDBID, totalCachedEpisodes)
	} else if totalAvailableEpisodes > 0 && totalCachedEpisodes > totalAvailableEpisodes {
		// We have coverage data but cached episodes exceed it - this means coverage data is incomplete
		// Use cached episodes as the more accurate baseline
		log.Debugf("Database: Coverage data incomplete for series %s (cached: %d, coverage: %d), using cached as baseline",
			seriesIMDBID, totalCachedEpisodes, totalAvailableEpisodes)
		totalAvailableEpisodes = totalCachedEpisodes
	}

	stats["series_id"] = seriesIMDBID
	stats["cached_seasons"] = cachedSeasons
	stats["total_cached_seasons"] = totalCachedSeasons
	stats["total_cached_episodes"] = totalCachedEpisodes
	stats["total_available_episodes"] = totalAvailableEpisodes
	stats["season_details"] = seasonStats

	// Calculate overall coverage percentage
	if totalAvailableEpisodes > 0 {
		stats["overall_coverage_percentage"] = float64(totalCachedEpisodes) / float64(totalAvailableEpisodes) * 100
	} else {
		stats["overall_coverage_percentage"] = 0.0
	}

	log.Debugf("Database: Returning cache stats for series %s: %d seasons, %d/%d episodes (%.1f%%)",
		seriesIMDBID, totalCachedSeasons, totalCachedEpisodes, totalAvailableEpisodes, stats["overall_coverage_percentage"])

	return stats, nil
}

// GetSeriesCacheStatsWithTraktService returns detailed cache statistics for a specific series with real episode count from Trakt
func (d *Database) GetSeriesCacheStatsWithTraktService(seriesIMDBID string, traktService interface{}) (map[string]interface{}, error) {
	// Get the basic stats first
	stats, err := d.GetSeriesCacheStats(seriesIMDBID)
	if err != nil {
		return nil, err
	}

	// Try to get real episode count from Trakt if we have a TraktService
	if traktService != nil {
		// Use reflection or type assertion to call the method
		// This is a bit hacky but allows us to avoid circular dependencies
		if ts, ok := traktService.(interface {
			GetRealEpisodeCountForSeries(imdbID string) (int, error)
		}); ok {
			if realEpisodeCount, err := ts.GetRealEpisodeCountForSeries(seriesIMDBID); err == nil && realEpisodeCount > 0 {
				cachedEpisodes := stats["total_cached_episodes"].(int)
				if realEpisodeCount >= cachedEpisodes {
					stats["total_available_episodes"] = realEpisodeCount
					stats["overall_coverage_percentage"] = float64(cachedEpisodes) / float64(realEpisodeCount) * 100
					log.Debugf("Database: Updated stats with real episode count from Trakt for series %s: %d/%d episodes (%.1f%%)",
						seriesIMDBID, cachedEpisodes, realEpisodeCount, stats["overall_coverage_percentage"])
				}
			}
		}
	}

	return stats, nil
}

// getDatabaseInfo retrieves PostgreSQL database metadata
func (d *Database) getDatabaseInfo() (map[string]interface{}, error) {
	info := make(map[string]interface{})

	// Get database size
	var totalSize int64
	query := "SELECT pg_database_size(current_database())"
	if err := d.db.QueryRow(query).Scan(&totalSize); err != nil {
		return nil, fmt.Errorf("failed to get database size: %w", err)
	}
	info["total_size_bytes"] = totalSize

	// Get PostgreSQL version
	var version string
	query = "SELECT version()"
	if err := d.db.QueryRow(query).Scan(&version); err != nil {
		return nil, fmt.Errorf("failed to get PostgreSQL version: %w", err)
	}
	info["postgres_version"] = version

	// PostgreSQL uses MVCC - no journal mode
	info["journal_mode"] = "MVCC"
	info["cache_size"] = "managed by shared_buffers"

	return info, nil
}
