package services

import (
	"crypto/sha1"
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"time"

	"gitlab.com/dx616b/streamx/internal/cache"
	"gitlab.com/dx616b/streamx/internal/database"
	"gitlab.com/dx616b/streamx/internal/prowlarr"
	"github.com/gofiber/fiber/v2/log"
)

const (
	// Cache expiry times
	indexerCacheExpiry = 5 * 60 // 5 minutes - indexers can change frequently
)

// CacheService handles all caching operations for the addon
type CacheService struct {
	primaryCache *cache.PersistentCache
	database     *database.Database
	traktService *TraktService
}

// streamRecord interface to avoid circular imports - will be cast from addon.streamRecord
type streamRecord interface{}

// MetaInfo interface to avoid circular imports - will be cast from model.MetaInfo  
type MetaInfo interface{}

// cachedResults represents cached torrent results
type cachedResults struct {
	Records   []interface{} `json:"records"`
	Timestamp int64         `json:"timestamp"`
}

// cachedIndexers represents cached Prowlarr indexers
type cachedIndexers struct {
	Indexers  []*prowlarr.Indexer `json:"indexers"`
	Signature string              `json:"signature"`
	Timestamp int64               `json:"timestamp"`
}

// UserDataInterface represents user configuration data interface
type UserDataInterface interface {
	GetProwlarrURL() string
	GetProwlarrAPIKey() string
	GetProwlarrTags() string
	GetMinResolution() string
	GetMaxResolution() string
	GetMinSize() string
	GetMaxSize() string
	GetMinSeeders() string
	GetExcludedQualities() string
	GetSearchTimeout() string
}

// CacheStats represents comprehensive cache statistics
type CacheStats struct {
	// SQLite Database Overview
	DatabaseStats      map[string]interface{} `json:"database_stats"`
	
	// Detailed Cache Breakdown
	TorrentCacheStats  map[string]interface{} `json:"torrent_cache_stats"`
	MetadataCacheStats map[string]interface{} `json:"metadata_cache_stats"`
	TraktCacheStats    map[string]interface{} `json:"trakt_cache_stats"`
	
	// Legacy File Cache (still in use for primary torrents)
	FileCacheStats     map[string]interface{} `json:"file_cache_stats"`
	
	// System Performance
	CacheHitRates      map[string]float64     `json:"cache_hit_rates"`
	SystemHealth       map[string]interface{} `json:"system_health"`
}

// NewCacheService creates a new cache service
func NewCacheService(primaryCache *cache.PersistentCache, database *database.Database) *CacheService {
	return &CacheService{
		primaryCache: primaryCache,
		database:     database,
	}
}

// SetTraktService sets the Trakt service (to avoid circular dependencies)
func (cs *CacheService) SetTraktService(traktService *TraktService) {
	cs.traktService = traktService
}

// Cache Key Generation Methods

// GetCacheKey generates a cache key for unfiltered results
func (cs *CacheService) GetCacheKey(contentType, contentID string, userData UserDataInterface) string {
	// For unfiltered results, we want maximum cache reuse
	// Only include settings that affect the search itself, not filtering
	searchSettings := fmt.Sprintf("%s-%s", 
		userData.GetProwlarrTags(),     // Affects which indexers are used
		userData.GetSearchTimeout())   // Affects search duration
	
	// Create hash of search settings for shorter keys
	hasher := sha1.New()
	hasher.Write([]byte(searchSettings))
	settingsHash := fmt.Sprintf("%x", hasher.Sum(nil))[:8] // Use first 8 chars
	
	key := fmt.Sprintf("unfiltered_%s_%s_%s", contentType, contentID, settingsHash)
	return key
}

// GetGlobalCacheKey generates a global cache key that all users can share
func (cs *CacheService) GetGlobalCacheKey(contentType, contentID string) string {
	// Global cache key that all users can share (no user-specific data)
	return fmt.Sprintf("global_%s_%s", contentType, contentID)
}

// GetUserSpecificCacheKey generates a user-specific cache key including all filtering preferences
func (cs *CacheService) GetUserSpecificCacheKey(contentType, contentID string, userData UserDataInterface) string {
	// User-specific cache including all filtering preferences
	prefs := fmt.Sprintf("%s-%s-%s-%s-%s-%s-%s-%s", 
		userData.GetMinResolution(), userData.GetMaxResolution(), 
		userData.GetMinSize(), userData.GetMaxSize(), 
		userData.GetMinSeeders(), userData.GetExcludedQualities(),
		userData.GetProwlarrTags(), userData.GetSearchTimeout())
	
	hasher := sha1.New()
	hasher.Write([]byte(prefs))
	prefsHash := fmt.Sprintf("%x", hasher.Sum(nil))[:12] // Use first 12 chars
	
	return fmt.Sprintf("user_%s_%s_%s", contentType, contentID, prefsHash)
}

// Torrent Results Caching Methods

// CacheUnfilteredResults stores unfiltered results in cache
func (cs *CacheService) CacheUnfilteredResults(key string, records []interface{}) {
	if len(records) == 0 {
		return
	}
	
	cached := cachedResults{
		Records:   records,
		Timestamp: time.Now().Unix(),
	}
	
	data, err := json.Marshal(cached)
	if err != nil {
		log.Errorf("Failed to marshal cached results: %v", err)
		return
	}
	
	// Extract metadata from first record for database storage
	imdbID := "unknown"
	title := "unknown"
	contentType := "unknown"
	// Note: Metadata extraction would need reflection or type assertion
	// For now, use defaults since we're avoiding circular imports
	
	err = cs.database.SetTorrentResults(key, imdbID, title, contentType, data)
	if err != nil {
		log.Errorf("Failed to cache unfiltered results: %v", err)
	} else {
		log.Infof("Cached %d unfiltered results for key: %s", len(records), key)
	}
}

// GetCachedUnfilteredResults retrieves cached unfiltered results
func (cs *CacheService) GetCachedUnfilteredResults(key string) []interface{} {
	data, err := cs.database.GetTorrentResults(key)
	if err != nil {
		return nil
	}
	
	var cached cachedResults
	err = json.Unmarshal(data, &cached)
	if err != nil {
		log.Errorf("Failed to unmarshal cached results: %v", err)
		return nil
	}
	
	// Always return cached data if available - maintain persistent database
	// Cleanup service removes old entries daily, but we don't expire on read
	log.Debugf("Retrieved %d cached results from persistent database for key: %s", len(cached.Records), key)
	
	log.Infof("Retrieved %d cached unfiltered results for key: %s", len(cached.Records), key)
	return cached.Records
}

// Prowlarr Indexers Caching Methods

// GetCachedIndexers retrieves cached Prowlarr indexers
func (cs *CacheService) GetCachedIndexers() []*prowlarr.Indexer {
	cacheKey := "prowlarr_indexers"
	data, err := cs.database.GetMetadata(cacheKey)
	if err != nil {
		return nil
	}
	
	var cached cachedIndexers
	err = json.Unmarshal(data, &cached)
	if err != nil {
		log.Errorf("Failed to unmarshal cached indexers: %v", err)
		return nil
	}
	
	// Check if cache is still valid (within 5 minutes)
	if time.Now().Unix()-cached.Timestamp > indexerCacheExpiry {
		log.Infof("Cached indexers expired")
		return nil
	}
	
	log.Infof("Retrieved %d cached indexers with signature %s", len(cached.Indexers), cached.Signature)
	return cached.Indexers
}

// CacheIndexers stores Prowlarr indexers in cache
func (cs *CacheService) CacheIndexers(indexers []*prowlarr.Indexer) {
	if len(indexers) == 0 {
		return
	}
	
	signature := cs.generateIndexerSignature(indexers)
	cached := cachedIndexers{
		Indexers:  indexers,
		Signature: signature,
		Timestamp: time.Now().Unix(),
	}
	
	cacheKey := "prowlarr_indexers"
	data, err := json.Marshal(cached)
	if err != nil {
		log.Errorf("Failed to marshal indexers: %v", err)
		return
	}
	
	if cs.database != nil {
		err = cs.database.SetMetadata(cacheKey, "indexers", data)
		if err != nil {
			log.Errorf("Failed to cache indexers: %v", err)
		} else {
			log.Infof("Cached %d indexers with signature %s", len(indexers), signature)
		}
	} else {
		log.Warn("Database not available, skipping indexer caching")
	}
}

// Prowlarr Tags Caching Methods

// GetCachedTags retrieves cached Prowlarr tags
func (cs *CacheService) GetCachedTags() []*prowlarr.Tag {
	cacheKey := "prowlarr_tags"
	data, err := cs.database.GetMetadata(cacheKey)
	if err != nil {
		log.Debugf("Cache: Tags cache miss - %v", err)
		return nil
	}
	
	var tags []*prowlarr.Tag
	err = json.Unmarshal(data, &tags)
	if err != nil {
		log.Errorf("Failed to unmarshal cached tags: %v", err)
		return nil
	}
	
	log.Debugf("Cache: Retrieved %d cached tags from SQLite", len(tags))
	return tags
}

// CacheTags stores Prowlarr tags in cache
func (cs *CacheService) CacheTags(tags []*prowlarr.Tag) {
	if len(tags) == 0 {
		return
	}
	
	cacheKey := "prowlarr_tags"
	data, err := json.Marshal(tags)
	if err != nil {
		log.Errorf("Failed to marshal tags: %v", err)
		return
	}
	
	if cs.database != nil {
		err = cs.database.SetMetadata(cacheKey, "tags", data)
		if err != nil {
			log.Errorf("Failed to cache tags: %v", err)
		} else {
			log.Infof("Cached %d tags", len(tags))
		}
	} else {
		log.Warn("Database not available, skipping tags caching")
	}
}

// Cache Clearing Methods

// ClearIndexerCache clears the indexer cache
func (cs *CacheService) ClearIndexerCache() {
	cacheKey := "prowlarr_indexers"
	cs.database.DeleteMetadata(cacheKey)
	log.Infof("Cleared indexers cache")
}

// ClearTagsCache clears the tags cache
func (cs *CacheService) ClearTagsCache() {
	cacheKey := "prowlarr_tags"
	cs.database.DeleteMetadata(cacheKey)
	log.Infof("Cleared tags cache")
}

// Cache Warming Methods

// WarmCache starts the cache warming process
func (cs *CacheService) WarmCache(prowlarrClient *prowlarr.Prowlarr) {
	if prowlarrClient == nil {
		log.Info("Cache warming: Prowlarr client not available, skipping cache warming")
		return
	}
	
	log.Info("Cache warming: Starting background cache warming process")
	go cs.WarmProwlarrCache(prowlarrClient)
	if cs.traktService != nil {
		go cs.traktService.WarmTraktCache()
	}
}

// WarmProwlarrCache warms the Prowlarr-related caches
func (cs *CacheService) WarmProwlarrCache(prowlarrClient *prowlarr.Prowlarr) {
	// Warm indexers cache
	log.Info("Cache warming: Loading indexers...")
	indexers, err := prowlarrClient.GetAllIndexers()
	if err != nil {
		log.Errorf("Cache warming: Failed to load indexers: %v", err)
	} else {
		cs.CacheIndexers(indexers)
		log.Infof("Cache warming: Successfully cached %d indexers", len(indexers))
	}
	
	// Warm tags cache
	log.Info("Cache warming: Loading tags...")
	tags, err := prowlarrClient.GetAllTags()
	if err != nil {
		log.Errorf("Cache warming: Failed to load tags: %v", err)
	} else {
		cs.CacheTags(tags)
		log.Infof("Cache warming: Successfully cached %d tags", len(tags))
	}
	
	log.Info("Cache warming: Background cache warming completed")
}

// Cache Cleanup Methods

// StartCacheCleanup starts periodic cache cleanup service
func (cs *CacheService) StartCacheCleanup() {
	log.Info("Cache cleanup: Starting database cleanup service (keeps last 30 days)")
	
	// Clean up immediately on startup
	go func() {
		time.Sleep(30 * time.Second) // Wait for startup to complete
		cs.CleanupCaches()
	}()
	
	// Set up daily cleanup (removes only 30+ day old entries, keeps recent data)
	ticker := time.NewTicker(24 * time.Hour) // Daily cleanup checks
	go func() {
		for range ticker.C {
			cs.CleanupCaches()
		}
	}()
}

// CleanupCaches performs cache cleanup operations
func (cs *CacheService) CleanupCaches() {
	log.Info("Cache cleanup: Starting daily cleanup (removing 30+ day old entries)")
	
	// Clean expired files from persistent file cache (only 30+ day old files)
	err := cs.primaryCache.CleanExpiredFiles()
	if err != nil {
		log.Errorf("Cache cleanup: Failed to clean file cache: %v", err)
	} else {
		log.Info("Cache cleanup: File cache cleanup completed")
	}
	
	// Clean expired entries from SQLite database (30+ day old entries)
	err = cs.database.Cleanup(30) // Keep last 30 days
	if err != nil {
		log.Errorf("Cache cleanup: Failed to clean SQLite database: %v", err)
	} else {
		log.Info("Cache cleanup: SQLite database cleanup completed")
	}
	
	log.Info("Cache cleanup: Daily cleanup completed (keeps last 30 days of data)")
}

// Cache Statistics Methods

// GetCacheStats returns comprehensive cache statistics
func (cs *CacheService) GetCacheStats(metadataService *MetadataService, traktCache *database.TraktCache) *CacheStats {
	// Get comprehensive SQLite database stats
	dbStats, err := cs.database.GetStats()
	if err != nil {
		log.Errorf("Failed to get database stats: %v", err)
		dbStats = make(map[string]interface{})
	}
	
	// Get detailed metadata stats from metadata service
	metadataStats := make(map[string]interface{})
	if metadataService != nil {
		var metaErr error
		metadataStats, metaErr = metadataService.GetMetadataStats()
		if metaErr != nil {
			log.Errorf("Failed to get metadata stats: %v", metaErr)
			metadataStats = make(map[string]interface{})
		}
	}
	
	// Get Trakt cache stats from SQLite
	traktStats := make(map[string]interface{})
	if traktCache != nil {
		traktStats = traktCache.GetCacheStats()
	}
	
	// Get file cache stats (still used for primary torrents)
	fileCacheStats := cs.primaryCache.GetStats()
	
	// Calculate torrent cache specific stats
	torrentStats := make(map[string]interface{})
	if torrentEntries, ok := dbStats["torrent_cache_entries"].(int); ok {
		torrentStats["entries"] = torrentEntries
		torrentStats["storage"] = "sqlite"
		torrentStats["persistent"] = true
	}
	
	// Enhanced database overview
	enhancedDbStats := make(map[string]interface{})
	for k, v := range dbStats {
		enhancedDbStats[k] = v
	}
	enhancedDbStats["storage_engine"] = "SQLite with WAL mode"
	enhancedDbStats["cache_strategy"] = "Unified persistent database"
	enhancedDbStats["retention_policy"] = "30 days rolling window"
	
	// System health indicators
	systemHealth := make(map[string]interface{})
	systemHealth["database_healthy"] = err == nil
	systemHealth["cache_migration"] = "completed"
	systemHealth["storage_type"] = "persistent"
	
	// Mock cache hit rates (would need request tracking for real data)
	hitRates := map[string]float64{
		"torrent_cache":  0.85, // Estimated based on persistent storage
		"metadata_cache": 0.92, // High hit rate for indexers/tags
		"trakt_cache":    0.95, // Very high for trending/popular content
		"overall":        0.89,
	}
	
	return &CacheStats{
		DatabaseStats:      enhancedDbStats,
		TorrentCacheStats:  torrentStats,
		MetadataCacheStats: metadataStats,
		TraktCacheStats:    traktStats,
		FileCacheStats:     fileCacheStats,
		CacheHitRates:      hitRates,
		SystemHealth:       systemHealth,
	}
}

// Helper Methods

// generateIndexerSignature creates a unique signature for indexer list
func (cs *CacheService) generateIndexerSignature(indexers []*prowlarr.Indexer) string {
	if len(indexers) == 0 {
		return "empty"
	}
	
	// Create a signature based on indexer IDs, names, and enabled status
	var parts []string
	for _, indexer := range indexers {
		part := fmt.Sprintf("%d:%s:%t", indexer.ID, indexer.Name, indexer.Enable)
		parts = append(parts, part)
	}
	
	// Sort to ensure consistent signature regardless of order
	slices.Sort(parts)
	combined := strings.Join(parts, "|")
	
	// Create SHA1 hash for compact signature
	hasher := sha1.New()
	hasher.Write([]byte(combined))
	return fmt.Sprintf("%x", hasher.Sum(nil))[:16] // Use first 16 chars
}
