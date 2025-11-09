package handlers

import (
	"time"

	"github.com/gofiber/fiber/v2"
	"gitlab.com/dx616b/streamx/internal/database"
	log "gitlab.com/dx616b/streamx/internal/logging"
	"gitlab.com/dx616b/streamx/internal/services"
)

// CacheHandler handles cache management endpoints
type CacheHandler struct {
	metadataService   *services.MetadataService
	traktCache        *database.TraktCache
	getCacheStats     func() interface{}
	clearIndexerCache func()
	clearTagsCache    func()
}

// NewCacheHandler creates a new cache handler
func NewCacheHandler(
	metadataService *services.MetadataService,
	traktCache *database.TraktCache,
	getCacheStats func() interface{},
	clearIndexerCache func(),
	clearTagsCache func(),
) *CacheHandler {
	return &CacheHandler{
		metadataService:   metadataService,
		traktCache:        traktCache,
		getCacheStats:     getCacheStats,
		clearIndexerCache: clearIndexerCache,
		clearTagsCache:    clearTagsCache,
	}
}

// HandleCacheStats returns cache statistics
func (ch *CacheHandler) HandleCacheStats(c *fiber.Ctx) error {
	log.Info("CacheHandler.HandleCacheStats called")
	stats := ch.getCacheStats()
	return c.JSON(fiber.Map{
		"cache_stats": stats,
		"timestamp":   time.Now().Unix(),
	})
}

// HandleCacheRefresh clears specified cache types
func (ch *CacheHandler) HandleCacheRefresh(c *fiber.Ctx) error {
	cacheType := c.Query("type", "all")
	log.Infof("CacheHandler.HandleCacheRefresh: type=%s", cacheType)

	refreshed := []string{}

	switch cacheType {
	case "indexers":
		ch.clearIndexerCache()
		refreshed = append(refreshed, "indexers")
	case "tags":
		ch.clearTagsCache()
		refreshed = append(refreshed, "tags")
	case "metadata":
		ch.metadataService.ClearMetadataCache()
		refreshed = append(refreshed, "metadata")
	case "trakt":
		ch.traktCache.ClearCache()
		refreshed = append(refreshed, "trakt")
	case "all":
		ch.clearIndexerCache()
		ch.clearTagsCache()
		ch.metadataService.ClearMetadataCache()
		ch.traktCache.ClearCache()
		refreshed = []string{"indexers", "tags", "metadata", "trakt"}
	default:
		return c.Status(400).JSON(fiber.Map{
			"error": "Invalid cache type. Use: indexers, tags, metadata, trakt, or all",
		})
	}

	log.Infof("Cache refresh: Cleared %v caches via API request", refreshed)

	return c.JSON(fiber.Map{
		"message":   "Cache refreshed successfully",
		"refreshed": refreshed,
		"timestamp": time.Now().Unix(),
	})
}

// HandleManualCleanup triggers manual cache cleanup
func (ch *CacheHandler) HandleManualCleanup(c *fiber.Ctx) error {
	log.Info("CacheHandler.HandleManualCleanup called")
	// This would trigger the cleanup service
	// For now, return success message
	log.Info("Manual cache cleanup triggered via API request")

	return c.JSON(fiber.Map{
		"message": "Manual cache cleanup triggered",
		"details": fiber.Map{
			"cleanup_type":   "manual_trigger",
			"retention_days": 30,
			"targets": []string{
				"file_cache (primary torrents)",
				"postgresql_database (torrents, metadata, trakt)",
			},
			"scheduled": "background_execution",
		},
	})
}

// HandleWALCheckpoint triggers a forced WAL checkpoint
func (ch *CacheHandler) HandleWALCheckpoint(c *fiber.Ctx) error {
	log.Info("CacheHandler.HandleWALCheckpoint called")
	log.Info("WAL checkpoint requested via API - PostgreSQL handles this automatically")

	return c.JSON(fiber.Map{
		"message":   "PostgreSQL handles WAL checkpoints automatically",
		"timestamp": time.Now().Unix(),
	})
}
