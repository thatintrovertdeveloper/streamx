package handlers

import (
	"gitlab.com/dx616b/streamx/internal/services"
	"gitlab.com/dx616b/streamx/internal/database"
	"github.com/gofiber/fiber/v2"
)

// DatabaseHandler handles database debug endpoints
type DatabaseHandler struct {
	database        *database.Database
	metadataService *services.MetadataService
	traktCache      *database.TraktCache
}

// NewDatabaseHandler creates a new database handler
func NewDatabaseHandler(
	db *database.Database,
	metadataService *services.MetadataService,
	traktCache *database.TraktCache,
) *DatabaseHandler {
	return &DatabaseHandler{
		database:        db,
		metadataService: metadataService,
		traktCache:      traktCache,
	}
}

// HandleDatabaseDebug provides comprehensive database diagnostics
func (dh *DatabaseHandler) HandleDatabaseDebug(c *fiber.Ctx) error {
	// Get comprehensive database health
	err := dh.database.HealthCheck()
	
	// Get detailed statistics
	dbStats, _ := dh.database.GetStats()
	metadataStats, _ := dh.metadataService.GetMetadataStats()
	traktStats, _ := dh.database.GetTraktStats()
	
	// Table row counts
	tableCounts := make(map[string]interface{})
	if torrentEntries, ok := dbStats["torrent_cache_entries"].(int); ok {
		tableCounts["torrent_cache"] = torrentEntries
	}
	if metadataEntries, ok := metadataStats["total_entries"].(int); ok {
		tableCounts["metadata_cache"] = metadataEntries
	}
	if traktEntries, ok := traktStats["total_entries"].(int); ok {
		tableCounts["trakt_cache"] = traktEntries
	}
	
	// Database file info
	dbInfo := make(map[string]interface{})
	if dbPath, ok := dbStats["database_path"].(string); ok {
		dbInfo["path"] = dbPath
	}
	if dbSize, ok := dbStats["database_size_mb"].(float64); ok {
		dbInfo["size_mb"] = dbSize
	}
	if pages, ok := dbStats["pages"].(int); ok {
		dbInfo["pages"] = pages
	}
	if pageSize, ok := dbStats["page_size"].(int); ok {
		dbInfo["page_size"] = pageSize
	}
	
	debugInfo := fiber.Map{
		"database_debug": fiber.Map{
			"health_check": map[string]interface{}{
				"status": func() string {
					if err == nil {
						return "healthy"
					}
					return "unhealthy"
				}(),
				"error": func() interface{} {
					if err != nil {
						return err.Error()
					}
					return nil
				}(),
			},
			"database_info": dbInfo,
			"table_counts": tableCounts,
			"detailed_stats": fiber.Map{
				"torrent_cache":  dbStats,
				"metadata_cache": metadataStats,
				"trakt_cache":    traktStats,
			},
			"migration_status": fiber.Map{
				"torrent_cache":  "migrated_to_sqlite",
				"trakt_cache":    "migrated_to_sqlite", 
				"metadata_cache": "migrated_to_sqlite",
				"file_cache":     "legacy_primary_cache_only",
			},
			"performance": fiber.Map{
				"storage_engine": "SQLite with WAL mode",
				"journal_mode":   "WAL",
				"synchronous":    "NORMAL",
				"cache_size":     "10000 pages",
				"temp_store":     "memory",
			},
		},
	}
	
	return c.JSON(debugInfo)
}
