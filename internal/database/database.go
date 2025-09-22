package database

import (
	"database/sql"
	"fmt"
	"time"

	_ "github.com/mattn/go-sqlite3"
	"github.com/gofiber/fiber/v2/log"
)

const (
	defaultDBPath = "/cache/streamx.db"
)

type Database struct {
	db   *sql.DB
	path string
}

// New creates and initializes a new SQLite database
func New(dbPath string) (*Database, error) {
	if dbPath == "" {
		dbPath = defaultDBPath
	}
	
	// SQLite connection with performance optimizations
	dsn := fmt.Sprintf("%s?_journal_mode=WAL&_synchronous=NORMAL&_cache_size=10000&_temp_store=memory&_foreign_keys=on", dbPath)
	
	db, err := sql.Open("sqlite3", dsn)
	if err != nil {
		return nil, fmt.Errorf("failed to open database: %v", err)
	}
	
	// Test connection
	if err := db.Ping(); err != nil {
		return nil, fmt.Errorf("failed to ping database: %v", err)
	}
	
	database := &Database{
		db:   db,
		path: dbPath,
	}
	
	if err := database.initialize(); err != nil {
		return nil, fmt.Errorf("failed to initialize database: %v", err)
	}
	
	log.Infof("Database: Initialized SQLite database at %s", dbPath)
	return database, nil
}

// initialize creates the database schema
func (d *Database) initialize() error {
	// Create tables with optimized schema
	schemas := []string{
		// Torrent search results
		`CREATE TABLE IF NOT EXISTS torrent_cache (
			cache_key TEXT PRIMARY KEY,
			imdb_id TEXT NOT NULL,
			title TEXT NOT NULL,
			content_type TEXT NOT NULL,
			torrents BLOB NOT NULL,
			created_at TIMESTAMP DEFAULT CURRENT_TIMESTAMP
		)`,
		
		// Trakt content (trending/popular movies/shows)
		`CREATE TABLE IF NOT EXISTS trakt_cache (
			category TEXT PRIMARY KEY,
			content BLOB NOT NULL,
			created_at TIMESTAMP DEFAULT CURRENT_TIMESTAMP
		)`,
		
		// Metadata (CineMeta, indexers, tags)
		`CREATE TABLE IF NOT EXISTS metadata_cache (
			cache_key TEXT PRIMARY KEY,
			cache_type TEXT NOT NULL,
			content BLOB NOT NULL,
			created_at TIMESTAMP DEFAULT CURRENT_TIMESTAMP
		)`,
	}
	
	// Create performance indexes
	indexes := []string{
		`CREATE INDEX IF NOT EXISTS idx_torrent_created_at ON torrent_cache(created_at)`,
		`CREATE INDEX IF NOT EXISTS idx_torrent_imdb_id ON torrent_cache(imdb_id)`,
		`CREATE INDEX IF NOT EXISTS idx_torrent_content_type ON torrent_cache(content_type)`,
		`CREATE INDEX IF NOT EXISTS idx_trakt_created_at ON trakt_cache(created_at)`,
		`CREATE INDEX IF NOT EXISTS idx_metadata_created_at ON metadata_cache(created_at)`,
		`CREATE INDEX IF NOT EXISTS idx_metadata_type ON metadata_cache(cache_type)`,
	}
	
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
	
	log.Infof("Database: Schema initialized with 3 tables and 6 indexes")
	return nil
}

// Basic database operations

// Set stores data in the specified table
func (d *Database) Set(table, key string, data []byte, metadata map[string]string) error {
	var query string
	var args []interface{}
	
	switch table {
	case "torrent_cache":
		query = `INSERT OR REPLACE INTO torrent_cache (cache_key, imdb_id, title, content_type, torrents, created_at) 
				 VALUES (?, ?, ?, ?, ?, ?)`
		args = []interface{}{
			key,
			metadata["imdb_id"],
			metadata["title"], 
			metadata["content_type"],
			data,
			time.Now(),
		}
	case "trakt_cache":
		query = `INSERT OR REPLACE INTO trakt_cache (category, content, created_at) VALUES (?, ?, ?)`
		args = []interface{}{key, data, time.Now()}
	case "metadata_cache":
		query = `INSERT OR REPLACE INTO metadata_cache (cache_key, cache_type, content, created_at) VALUES (?, ?, ?, ?)`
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
		query = `SELECT torrents FROM torrent_cache WHERE cache_key = ?`
	case "trakt_cache":
		query = `SELECT content FROM trakt_cache WHERE category = ?`
	case "metadata_cache":
		query = `SELECT content FROM metadata_cache WHERE cache_key = ?`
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
	
	return data, nil
}

// Cleanup removes entries older than specified days
func (d *Database) Cleanup(retentionDays int) error {
	log.Infof("Database: Starting cleanup (retention: %d days)", retentionDays)
	
	cutoffTime := time.Now().AddDate(0, 0, -retentionDays)
	
	// Get pre-cleanup counts for reporting
	preCleanupStats := make(map[string]int)
	tables := []string{"torrent_cache", "metadata_cache", "trakt_cache"}
	
	for _, table := range tables {
		var count int
		query := fmt.Sprintf(`SELECT COUNT(*) FROM %s`, table)
		d.db.QueryRow(query).Scan(&count)
		preCleanupStats[table] = count
	}
	
	// Cleanup torrent_cache and metadata_cache (standard retention)
	standardTables := []string{"torrent_cache", "metadata_cache"}
	totalCleaned := int64(0)
	
	for _, table := range standardTables {
		query := fmt.Sprintf(`DELETE FROM %s WHERE created_at < ?`, table)
		result, err := d.db.Exec(query, cutoffTime)
		if err != nil {
			return fmt.Errorf("failed to cleanup %s: %v", table, err)
		}
		
		cleaned, _ := result.RowsAffected()
		totalCleaned += cleaned
		
		log.Infof("Database: %s cleanup - removed %d entries (older than %d days)", 
			table, cleaned, retentionDays)
	}
	
	// Keep Trakt cache longer (90 days for trending/popular content)
	traktCutoff := time.Now().AddDate(0, 0, -90)
	traktResult, err := d.db.Exec(`DELETE FROM trakt_cache WHERE created_at < ?`, traktCutoff)
	if err != nil {
		return fmt.Errorf("failed to cleanup trakt_cache: %v", err)
	}
	
	traktCleaned, _ := traktResult.RowsAffected()
	log.Infof("Database: trakt_cache cleanup - removed %d entries (older than 90 days)", traktCleaned)
	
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
		log.Infof("Database: Optimizing database after removing %d total entries", totalRemoved)
		_, err := d.db.Exec(`VACUUM`)
		if err != nil {
			log.Errorf("Database: VACUUM failed: %v", err)
		} else {
			log.Info("Database: VACUUM completed successfully")
		}
	}
	
	// Summary report
	log.Infof("Database: Cleanup summary - torrent_cache: %d→%d, metadata_cache: %d→%d, trakt_cache: %d→%d",
		preCleanupStats["torrent_cache"], postCleanupStats["torrent_cache"],
		preCleanupStats["metadata_cache"], postCleanupStats["metadata_cache"],
		preCleanupStats["trakt_cache"], postCleanupStats["trakt_cache"])
	
	return nil
}

// GetStats returns comprehensive database statistics
func (d *Database) GetStats() (map[string]interface{}, error) {
	stats := make(map[string]interface{})
	
	// Count entries by table
	tables := []string{"torrent_cache", "trakt_cache", "metadata_cache"}
	totalEntries := 0
	
	for _, table := range tables {
		var count int
		query := fmt.Sprintf(`SELECT COUNT(*) FROM %s`, table)
		err := d.db.QueryRow(query).Scan(&count)
		if err != nil {
			return nil, fmt.Errorf("failed to count %s: %v", table, err)
		}
		stats[table+"_entries"] = count
		totalEntries += count
	}
	
	// Database size and performance info
	var pages, pageSize int
	d.db.QueryRow(`PRAGMA page_count`).Scan(&pages)
	d.db.QueryRow(`PRAGMA page_size`).Scan(&pageSize)
	dbSizeBytes := pages * pageSize
	
	stats["database_path"] = d.path
	stats["database_size_mb"] = float64(dbSizeBytes) / (1024 * 1024)
	stats["total_entries"] = totalEntries
	stats["pages"] = pages
	stats["page_size"] = pageSize
	
	return stats, nil
}

// Clear operations for cache refresh functionality
func (d *Database) ClearTable(table string) error {
	query := fmt.Sprintf(`DELETE FROM %s`, table)
	result, err := d.db.Exec(query)
	if err != nil {
		return fmt.Errorf("failed to clear %s: %v", table, err)
	}
	
	cleared, _ := result.RowsAffected()
	log.Infof("Database: Cleared %d entries from %s", cleared, table)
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
	d.db.Exec(`VACUUM`)
	log.Infof("Database: Cleared all tables and optimized database")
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

// SetTorrentResults stores torrent search results for a movie/show
func (d *Database) SetTorrentResults(cacheKey, imdbID, title, contentType string, torrents []byte) error {
	metadata := map[string]string{
		"imdb_id":      imdbID,
		"title":        title,
		"content_type": contentType,
	}
	return d.Set("torrent_cache", cacheKey, torrents, metadata)
}

// GetTorrentResults retrieves cached torrent search results
func (d *Database) GetTorrentResults(cacheKey string) ([]byte, error) {
	return d.Get("torrent_cache", cacheKey)
}

// SetInfoHash stores a torrent's info hash by GID
func (d *Database) SetInfoHash(gid, infoHash string) error {
	metadata := map[string]string{
		"imdb_id":      "infohash",
		"title":        gid,
		"content_type": "infohash",
	}
	return d.Set("torrent_cache", "infohash:"+gid, []byte(infoHash), metadata)
}

// GetInfoHash retrieves a cached info hash by GID
func (d *Database) GetInfoHash(gid string) (string, error) {
	data, err := d.Get("torrent_cache", "infohash:"+gid)
	if err != nil {
		return "", err
	}
	return string(data), nil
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

// ClearTraktCache removes all Trakt cache entries
func (d *Database) ClearTraktCache() error {
	return d.ClearTable("trakt_cache")
}

// GetTraktStats returns Trakt cache statistics
func (d *Database) GetTraktStats() (map[string]interface{}, error) {
	stats := make(map[string]interface{})
	
	// Count entries by category
	categories := []string{"trending_movies", "popular_movies", "trending_shows", "popular_shows"}
	totalEntries := 0
	
	for _, category := range categories {
		var count int
		query := `SELECT COUNT(*) FROM trakt_cache WHERE category = ?`
		err := d.db.QueryRow(query, category).Scan(&count)
		if err != nil {
			return nil, fmt.Errorf("failed to count %s: %v", category, err)
		}
		stats[category+"_entries"] = count
		totalEntries += count
	}
	
	stats["total_entries"] = totalEntries
	stats["categories"] = len(categories)
	return stats, nil
}

// Specialized methods for metadata cache operations

// SetMetadata stores metadata (CineMeta, indexers, tags)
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

// DeleteMetadata removes a specific metadata entry
func (d *Database) DeleteMetadata(cacheKey string) error {
	query := `DELETE FROM metadata_cache WHERE cache_key = ?`
	_, err := d.db.Exec(query, cacheKey)
	if err != nil {
		return fmt.Errorf("failed to delete metadata %s: %v", cacheKey, err)
	}
	log.Infof("Database: Deleted metadata entry %s", cacheKey)
	return nil
}

// ClearMetadataByType removes all metadata entries of a specific type
func (d *Database) ClearMetadataByType(cacheType string) error {
	query := `DELETE FROM metadata_cache WHERE cache_type = ?`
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
	types := []string{"cinemeta", "indexers", "tags"}
	totalEntries := 0
	
	for _, cacheType := range types {
		var count int
		query := `SELECT COUNT(*) FROM metadata_cache WHERE cache_type = ?`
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

// Query executes a query and returns the rows
func (d *Database) Query(query string, args ...interface{}) (*sql.Rows, error) {
	return d.db.Query(query, args...)
}

// Health check
func (d *Database) HealthCheck() error {
	return d.db.Ping()
}

