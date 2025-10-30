package services

import (
	"crypto/sha1"
	"encoding/json"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"

	"gitlab.com/dx616b/streamx/internal/cache"
	"gitlab.com/dx616b/streamx/internal/config"
	"gitlab.com/dx616b/streamx/internal/database"
	log "gitlab.com/dx616b/streamx/internal/logging"
	appmodel "gitlab.com/dx616b/streamx/internal/model"
	"gitlab.com/dx616b/streamx/internal/prowlarr"
	"gitlab.com/dx616b/streamx/internal/titleparser"
	"gitlab.com/dx616b/streamx/internal/utils"
)

const (
	// Cache expiry times
	indexerCacheExpiry = 5 * 60 // 5 minutes - indexers can change frequently
)

// CacheService handles all caching operations for the addon
type CacheService struct {
	primaryCache            *cache.PersistentCache
	database                *database.Database
	traktService            *TraktService
	tmdbService             *TMDBService
	episodeDiscoveryService *EpisodeDiscoveryService
	episodeCoverageService  *EpisodeCoverageService
	filteringPipeline       *FilteringPipeline

	// defaultPruneTopN used when no per-entry override exists
	defaultPruneTopN int
	// defaultMinSeeders used when no per-entry override exists
	defaultMinSeeders int

	// Cache hit/miss tracking
	torrentCacheHits    int64
	torrentCacheMisses  int64
	metadataCacheHits   int64
	metadataCacheMisses int64
	traktCacheHits      int64
	traktCacheMisses    int64
}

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
	GetPruneTopN() string
	GetMinScore() string
	// New unified config methods
	GetUserConfig() *config.UserConfig
}

// CacheStats represents comprehensive cache statistics
type CacheStats struct {
	// SQLite Database Overview
	DatabaseStats map[string]interface{} `json:"database_stats"`

	// Detailed Cache Breakdown
	TorrentCacheStats  map[string]interface{} `json:"torrent_cache_stats"`
	MetadataCacheStats map[string]interface{} `json:"metadata_cache_stats"`
	TraktCacheStats    map[string]interface{} `json:"trakt_cache_stats"`

	// Legacy File Cache (still in use for primary torrents)
	FileCacheStats map[string]interface{} `json:"file_cache_stats"`

	// System Performance
	CacheHitRates map[string]float64     `json:"cache_hit_rates"`
	SystemHealth  map[string]interface{} `json:"system_health"`
}

// NewCacheService creates a new cache service
func NewCacheService(primaryCache *cache.PersistentCache, database *database.Database) *CacheService {
	log.Info("services.NewCacheService called")
	return &CacheService{
		primaryCache:      primaryCache,
		database:          database,
		filteringPipeline: nil, // Will be set when user data is available
	}
}

// SetDefaultPruneTopN sets the global default number of torrents to keep per cache entry
func (cs *CacheService) SetDefaultPruneTopN(n int) {
	if n <= 0 {
		n = 5
	}
	cs.defaultPruneTopN = n
}

// SetUserPruneTopN sets the user's PruneTopN setting for consistent behavior
func (cs *CacheService) SetUserPruneTopN(pruneTopN int) {
	if pruneTopN <= 0 {
		pruneTopN = 5 // Default fallback
	}
	cs.defaultPruneTopN = pruneTopN
	log.Debugf("Cache Service: Set user PruneTopN to %d", pruneTopN)
}

// SetDefaultMinSeeders sets a global default minimum seeders requirement used during pruning
func (cs *CacheService) SetDefaultMinSeeders(n int) {
	if n < 0 {
		n = 0
	}
	cs.defaultMinSeeders = n
}

// SetUserCacheMinSeeders sets the user's CacheMinSeeders setting for consistent behavior
func (cs *CacheService) SetUserCacheMinSeeders(cacheMinSeeders int) {
	if cacheMinSeeders < 0 {
		cacheMinSeeders = 1 // Default fallback
	}
	cs.defaultMinSeeders = cacheMinSeeders
	log.Debugf("Cache Service: Set user CacheMinSeeders to %d", cacheMinSeeders)
}

// SetFilteringPipeline sets the filtering pipeline for consistent filtering behavior
func (cs *CacheService) SetFilteringPipeline(pipeline *FilteringPipeline) {
	cs.filteringPipeline = pipeline
	log.Debugf("Cache Service: Set filtering pipeline")
}

// GetDefaultMinSeeders returns the configured global default minimum seeders
func (cs *CacheService) GetDefaultMinSeeders() int {
	if cs == nil {
		return 1
	}
	return cs.defaultMinSeedersOrDefault()
}

func (cs *CacheService) defaultMinSeedersOrDefault() int {
	if cs.defaultMinSeeders > 0 {
		return cs.defaultMinSeeders
	}
	return 1
}

// SetPruneConfig stores a per-cacheKey prune configuration in metadata
func (cs *CacheService) SetPruneConfig(cacheKey string, topN int) error {
	if cs.database == nil {
		return fmt.Errorf("database unavailable")
	}
	m := map[string]int{"pruneTopN": topN}
	data, err := json.Marshal(m)
	if err != nil {
		return err
	}
	err = cs.database.SetMetadata(fmt.Sprintf("prune_cfg_%s", cacheKey), "prune_cfg", data)

	// Skip WAL checkpoint for config operations - handled by major operations

	return err
}

// getPruneConfigForCacheKey returns per-entry pruneTopN, minScore and minSeeders.
// minScore returns user's MinScore setting if unset. minSeeders returns -1 if unset.
func (cs *CacheService) getPruneConfigForCacheKey(cacheKey string) (int, float64, int) {
	// Use user's MinScore setting as default instead of -1
	defaultUserConfig := config.DefaultUserConfig()
	defaultMin := defaultUserConfig.MinScore
	if cs.database == nil {
		return cs.defaultPruneTopNOrDefault(), defaultMin, -1
	}
	key := fmt.Sprintf("prune_cfg_%s", cacheKey)
	data, err := cs.database.GetMetadata(key)
	if err != nil {
		return cs.defaultPruneTopNOrDefault(), defaultMin, -1
	}
	var m map[string]interface{}
	if err := json.Unmarshal(data, &m); err != nil {
		return cs.defaultPruneTopNOrDefault(), defaultMin, -1
	}
	top := cs.defaultPruneTopNOrDefault()
	if v, ok := m["pruneTopN"]; ok {
		switch t := v.(type) {
		case float64:
			if int(t) > 0 {
				top = int(t)
			}
		case string:
			if n, err := strconv.Atoi(t); err == nil && n > 0 {
				top = n
			}
		}
	}
	minScore := -1.0
	if v, ok := m["minScore"]; ok {
		switch t := v.(type) {
		case float64:
			minScore = t
		case string:
			if f, err := strconv.ParseFloat(t, 64); err == nil {
				minScore = f
			}
		}
	}
	// Note: Per-entry minSeeders is ignored; return -1 for per-entry value so callers
	// can rely on the CacheService global default instead.
	return top, minScore, -1
}

func (cs *CacheService) defaultPruneTopNOrDefault() int {
	if cs.defaultPruneTopN > 0 {
		return cs.defaultPruneTopN
	}
	return 5
}

// GetDefaultPruneTopN returns the configured global default prune top N
func (cs *CacheService) GetDefaultPruneTopN() int {
	if cs == nil {
		return 5
	}
	return cs.defaultPruneTopNOrDefault()
}

// SetTraktService sets the Trakt service (to avoid circular dependencies)
func (cs *CacheService) SetTraktService(traktService *TraktService) {
	cs.traktService = traktService
}

// SetTMDBService sets the TMDB service (to avoid circular dependencies)
func (cs *CacheService) SetTMDBService(tmdbService *TMDBService) {
	cs.tmdbService = tmdbService
}

// SetEpisodeDiscoveryServices sets the episode discovery services (to avoid circular dependencies)
func (cs *CacheService) SetEpisodeDiscoveryServices(episodeDiscoveryService *EpisodeDiscoveryService, episodeCoverageService *EpisodeCoverageService) {
	cs.episodeDiscoveryService = episodeDiscoveryService
	cs.episodeCoverageService = episodeCoverageService
}

// SetEpisodeDiscoveryForcedSeasons configures how many seasons the episode discovery
// service should try when running forced-discovery fallback. This provides a
// public accessor so callers outside the services package can tune the value.
func (cs *CacheService) SetEpisodeDiscoveryForcedSeasons(n int) {
	if cs == nil || cs.episodeDiscoveryService == nil {
		return
	}
	cs.episodeDiscoveryService.SetForcedDiscoverySeasons(n)
}

// Cache Hit/Miss Tracking Methods

// RecordTorrentCacheHit records a torrent cache hit
func (cs *CacheService) RecordTorrentCacheHit() {
	cs.torrentCacheHits++
}

// RecordTorrentCacheMiss records a torrent cache miss
func (cs *CacheService) RecordTorrentCacheMiss() {
	cs.torrentCacheMisses++
}

// RecordMetadataCacheHit records a metadata cache hit
func (cs *CacheService) RecordMetadataCacheHit() {
	cs.metadataCacheHits++
}

// RecordMetadataCacheMiss records a metadata cache miss
func (cs *CacheService) RecordMetadataCacheMiss() {
	cs.metadataCacheMisses++
}

// RecordTraktCacheHit records a Trakt cache hit
func (cs *CacheService) RecordTraktCacheHit() {
	cs.traktCacheHits++
}

// RecordTraktCacheMiss records a Trakt cache miss
func (cs *CacheService) RecordTraktCacheMiss() {
	cs.traktCacheMisses++
}

// GetCacheHitRates calculates and returns actual cache hit rates
func (cs *CacheService) GetCacheHitRates() map[string]float64 {
	hitRates := make(map[string]float64)

	// Calculate torrent cache hit rate
	totalTorrent := cs.torrentCacheHits + cs.torrentCacheMisses
	if totalTorrent > 0 {
		hitRates["torrent_cache"] = float64(cs.torrentCacheHits) / float64(totalTorrent)
	} else {
		hitRates["torrent_cache"] = 0.0
	}

	// Calculate metadata cache hit rate
	totalMetadata := cs.metadataCacheHits + cs.metadataCacheMisses
	if totalMetadata > 0 {
		hitRates["metadata_cache"] = float64(cs.metadataCacheHits) / float64(totalMetadata)
	} else {
		hitRates["metadata_cache"] = 0.0
	}

	// Calculate Trakt cache hit rate
	totalTrakt := cs.traktCacheHits + cs.traktCacheMisses
	if totalTrakt > 0 {
		hitRates["trakt_cache"] = float64(cs.traktCacheHits) / float64(totalTrakt)
	} else {
		hitRates["trakt_cache"] = 0.0
	}

	// Calculate overall hit rate
	totalOverall := totalTorrent + totalMetadata + totalTrakt
	if totalOverall > 0 {
		overallHits := cs.torrentCacheHits + cs.metadataCacheHits + cs.traktCacheHits
		hitRates["overall"] = float64(overallHits) / float64(totalOverall)
	} else {
		hitRates["overall"] = 0.0
	}

	return hitRates
}

// GetCacheStats returns cache statistics including actual hit rates
func (cs *CacheService) GetCacheStatsWithHits(metadataService *MetadataService, traktCache *database.TraktCache) map[string]interface{} {
	hitRates := cs.GetCacheHitRates()

	return map[string]interface{}{
		"torrent_cache_hit_rate":  hitRates["torrent_cache"],
		"metadata_cache_hit_rate": hitRates["metadata_cache"],
		"trakt_cache_hit_rate":    hitRates["trakt_cache"],
		"overall_hit_rate":        hitRates["overall"],
		"torrent_cache_hits":      cs.torrentCacheHits,
		"torrent_cache_misses":    cs.torrentCacheMisses,
		"metadata_cache_hits":     cs.metadataCacheHits,
		"metadata_cache_misses":   cs.metadataCacheMisses,
		"trakt_cache_hits":        cs.traktCacheHits,
		"trakt_cache_misses":      cs.traktCacheMisses,
	}
}

// Cache Key Generation Methods

// GetCacheKey generates a cache key for unfiltered results
func (cs *CacheService) GetCacheKey(contentType, contentID string, userData UserDataInterface) string {
	// Use underscore format for consistency with database storage
	key := fmt.Sprintf("%s_%s", contentType, contentID)
	log.Debugf("Cache: Generated cache key: %s", key)
	return key
}

// GetGlobalCacheKey generates a global cache key that all users can share
func (cs *CacheService) GetGlobalCacheKey(contentType, contentID string) string {
	// Use underscore format for consistency with database storage
	return fmt.Sprintf("%s_%s", contentType, contentID)
}

// GetUserSpecificCacheKey generates a user-specific cache key including all filtering preferences
func (cs *CacheService) GetUserSpecificCacheKey(contentType, contentID string, userData UserDataInterface) string {
	// Use underscore format for consistency with database storage
	return fmt.Sprintf("%s_%s", contentType, contentID)
}

// Torrent Results Caching Methods

// CacheUnfilteredResults stores unfiltered results in cache
func (cs *CacheService) CacheUnfilteredResults(key string, records []interface{}) {
	log.Infof("CacheService.CacheUnfilteredResults: key=%s, records=%d", key, len(records))
	if len(records) == 0 {
		return
	}
	if cs.database == nil {
		log.Warn("Cache: database unavailable, skipping CacheUnfilteredResults")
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
	// Metadata extraction: basic info from records without accessing full structure
	// Detailed metadata is stored in the torrents BLOB field

	err = cs.database.SetTorrentResults(key, imdbID, title, contentType, data)
	if err != nil {
		log.Errorf("Failed to cache unfiltered results: %v", err)
	} else {
		log.Debugf("Cached %d unfiltered results for key: %s", len(records), key)

		// Skip WAL checkpoint for individual cache operations - too frequent
		// WAL checkpoints are handled by major operations like cache optimization
	}
}

// GetCachedUnfilteredResults retrieves cached unfiltered results
func (cs *CacheService) GetCachedUnfilteredResults(key string) []interface{} {
	log.Infof("CacheService.GetCachedUnfilteredResults: key=%s", key)
	if cs.database == nil {
		cs.RecordTorrentCacheMiss()
		return nil
	}
	data, err := cs.database.GetTorrentResults(key)
	if err != nil {
		cs.RecordTorrentCacheMiss()
		return nil
	}

	var cached cachedResults
	err = json.Unmarshal(data, &cached)
	if err != nil {
		log.Errorf("Failed to unmarshal cached results: %v", err)
		cs.RecordTorrentCacheMiss()
		return nil
	}

	// Always return cached data if available - maintain persistent database
	// Cleanup service removes old entries daily, but we don't expire on read
	log.Debugf("Retrieved %d cached results from persistent database for key: %s", len(cached.Records), key)

	// Record cache hit
	cs.RecordTorrentCacheHit()
	log.Debugf("Retrieved %d cached unfiltered results for key: %s", len(cached.Records), key)
	return cached.Records
}

// Prowlarr Indexers Caching Methods

// GetCachedIndexers retrieves cached Prowlarr indexers
func (cs *CacheService) GetCachedIndexers() []*prowlarr.Indexer {
	cacheKey := "prowlarr_indexers"
	data, err := cs.database.GetMetadata(cacheKey)
	if err != nil {
		cs.RecordMetadataCacheMiss()
		return nil
	}

	var cached cachedIndexers
	err = json.Unmarshal(data, &cached)
	if err != nil {
		log.Errorf("Failed to unmarshal cached indexers: %v", err)
		cs.RecordMetadataCacheMiss()
		return nil
	}

	// Check if cache is still valid (within 5 minutes)
	if time.Now().Unix()-cached.Timestamp > indexerCacheExpiry {
		log.Debugf("Cached indexers expired")
		cs.RecordMetadataCacheMiss()
		return nil
	}

	// Record cache hit
	cs.RecordMetadataCacheHit()
	log.Debugf("Retrieved %d cached indexers with signature %s", len(cached.Indexers), cached.Signature)
	return cached.Indexers
}

// CacheIndexers stores Prowlarr indexers in cache
func (cs *CacheService) CacheIndexers(indexers []*prowlarr.Indexer) {
	log.Infof("CacheService.CacheIndexers: count=%d", len(indexers))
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
			log.Debugf("Cached %d indexers with signature %s", len(indexers), signature)

			// Skip WAL checkpoint for metadata operations - handled by major operations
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
		cs.RecordMetadataCacheMiss()
		return nil
	}

	var tags []*prowlarr.Tag
	err = json.Unmarshal(data, &tags)
	if err != nil {
		log.Errorf("Failed to unmarshal cached tags: %v", err)
		cs.RecordMetadataCacheMiss()
		return nil
	}

	// Record cache hit
	cs.RecordMetadataCacheHit()
	log.Debugf("Cache: Retrieved %d cached tags from SQLite", len(tags))
	return tags
}

// CacheTags stores Prowlarr tags in cache
func (cs *CacheService) CacheTags(tags []*prowlarr.Tag) {
	log.Infof("CacheService.CacheTags: count=%d", len(tags))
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
			log.Debugf("Cached %d tags", len(tags))

			// Skip WAL checkpoint for metadata operations - handled by major operations
		}
	} else {
		log.Warn("Database not available, skipping tags caching")
	}
}

// Cache Clearing Methods

// ClearIndexerCache clears the indexer cache
func (cs *CacheService) ClearIndexerCache() {
	log.Info("CacheService.ClearIndexerCache called")
	cacheKey := "prowlarr_indexers"
	cs.database.DeleteMetadata(cacheKey)
	log.Debugf("Cleared indexers cache")
}

// ClearTagsCache clears the tags cache
func (cs *CacheService) ClearTagsCache() {
	log.Info("CacheService.ClearTagsCache called")
	cacheKey := "prowlarr_tags"
	cs.database.DeleteMetadata(cacheKey)
	log.Debugf("Cleared tags cache")
}

// Cache Warming Methods

// WarmCache starts the cache warming process with smart pre-caching for new installations
func (cs *CacheService) WarmCache(prowlarrClient *prowlarr.Prowlarr) {
	log.Info("CacheService.WarmCache called")
	if prowlarrClient == nil {
		log.Debug("Cache warming: Prowlarr client not available, skipping cache warming")
		return
	}

	log.Debug("Cache warming: Starting background cache warming process")
	go cs.WarmProwlarrCache(prowlarrClient)
	if cs.traktService != nil {
		go cs.traktService.WarmTraktCache()
	}

	// Smart startup pre-cache: Only run full pre-cache if database is empty/new
	if cs.database != nil {
		go cs.SmartStartupPreCache()
	}
}

// SmartStartupPreCache runs full pre-cache only if database is empty or has minimal data
func (cs *CacheService) SmartStartupPreCache() {
	log.Info("Smart pre-cache: Checking if startup pre-cache is needed...")

	// Check torrent cache size
	var count int
	err := cs.database.QueryRow("SELECT COUNT(*) FROM torrent_cache").Scan(&count)
	if err != nil {
		log.Errorf("Smart pre-cache: Failed to check cache size: %v", err)
		return
	}

	// If we have more than 100 entries, assume we've already pre-cached
	if count > 100 {
		log.Infof("Smart pre-cache: Database has %d entries, skipping startup pre-cache (already populated - new content will be handled by nightly pre-cache at 2 AM)", count)
		return
	}

	log.Infof("Smart pre-cache: Database has only %d entries, running full startup pre-cache (new content will be handled by nightly pre-cache at 2 AM)", count)

	// Wait 5 seconds for services to fully initialize
	time.Sleep(5 * time.Second)

	// Pre-cache popular movies (Trakt)
	if cs.traktService != nil {
		log.Info("Smart pre-cache: Pre-caching popular movies from Trakt...")
		cs.traktService.PreCachePopularMovies()
		cs.traktService.PreCacheTrendingMovies()
		log.Info("Smart pre-cache: Trakt movies pre-caching completed")
	}

	// Pre-cache popular shows (Trakt) - just S01-S02 for speed
	if cs.traktService != nil {
		log.Info("Smart pre-cache: Pre-caching popular shows S01-S02 from Trakt...")
		// This will use the existing season-based caching with check
		cs.traktService.PreCachePopularShows()
		cs.traktService.PreCacheTrendingShows()
		log.Info("Smart pre-cache: Trakt shows pre-caching completed")
	}

	// Pre-cache TMDB movies if service is available
	if cs.tmdbService != nil {
		log.Info("Smart pre-cache: Pre-caching movies from TMDB...")
		cs.tmdbService.PreCacheTMDBMovies()
		log.Info("Smart pre-cache: TMDB movies pre-caching completed")
	}

	// Warm episode discovery for popular series only if database is empty
	// This respects the same database population check as the main cache warming
	if cs.episodeDiscoveryService != nil && cs.episodeCoverageService != nil {
		log.Info("Smart pre-cache: Warming episode discovery for popular series...")
		cs.WarmEpisodeDiscoveryCache()
		log.Info("Smart pre-cache: Episode discovery warming completed")
	}

	log.Info("Smart pre-cache: Startup pre-cache completed successfully!")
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

// OptimizeTorrentCache iterates torrent cache entries and keeps only the top N
// torrents per cache entry based on quality score. This helps limit DB size
// while retaining best streams.
func (cs *CacheService) OptimizeTorrentCache(topN int) {
	log.Infof("CacheService.OptimizeTorrentCache: topN=%d", topN)
	if cs.database == nil {
		log.Warn("Cache optimization: database unavailable, skipping optimization")
		return
	}

	log.Infof("Cache optimization: pruning torrent lists to top %d entries", topN)

	// Smart ambiguous entry conversion with limits to avoid overwhelming the system
	convertLimit := 10 // Limit conversions per maintenance run
	convertCount := 0

	// Iterate all torrent cache entries
	rows, err := cs.database.Query("SELECT cache_key, torrents FROM torrent_cache")
	if err != nil {
		log.Errorf("Cache optimization: failed to query torrent_cache: %v", err)
		return
	}
	defer rows.Close()

	for rows.Next() {
		var cacheKey string
		var data []byte
		if err := rows.Scan(&cacheKey, &data); err != nil {
			log.Warnf("Cache optimization: scan error for %s: %v", cacheKey, err)
			continue
		}

		// Unmarshal into []appmodel.CachedStreamRecord or generic wrapper
		var wrapper struct {
			Records []appmodel.CachedStreamRecord `json:"records"`
		}
		var entries []appmodel.CachedStreamRecord
		if err := json.Unmarshal(data, &wrapper); err == nil && len(wrapper.Records) > 0 {
			entries = wrapper.Records
		} else {
			// Try direct array
			if err := json.Unmarshal(data, &entries); err != nil {
				log.Debugf("Cache optimization: malformed torrents payload for %s: %v", cacheKey, err)
				continue
			}
		}

		if len(entries) == 0 {
			continue
		}

		// Use filtering service for all content processing logic
		fs := NewFilteringService()

		// Handle ambiguous entry conversion (both movies and series)
		if convertCount < convertLimit {
			if fs.IsAmbiguousEntry(cacheKey) {
				imdbID := fs.ExtractIMDBIDFromCacheKey(cacheKey)

				// Determine content type from cache key
				contentType := "unknown"
				if fs.IsAmbiguousSeriesEntry(cacheKey) {
					contentType = "series"
				} else if fs.IsAmbiguousMovieEntry(cacheKey) {
					contentType = "movie"
				}

				if fs.ShouldConvertAmbiguousEntry(cs.database, imdbID, contentType) {
					if contentType == "series" && cs.episodeDiscoveryService != nil {
						log.Debugf("Cache optimization: Converting ambiguous series entry %s (no episode entries exist)", imdbID)
						stats, err := cs.episodeDiscoveryService.ConvertAmbiguousCacheEntries(imdbID)
						if err != nil {
							log.Warnf("Cache optimization: ConvertAmbiguousCacheEntries failed for %s: %v", imdbID, err)
						} else {
							log.Infof("Cache optimization: ConvertAmbiguousCacheEntries for %s -> %+v", imdbID, stats)
						}
					} else if contentType == "movie" {
						log.Debugf("Cache optimization: Converting ambiguous movie entry %s to proper format", imdbID)
						err := fs.convertAmbiguousMovieEntry(cs.database, cacheKey, imdbID)
						if err != nil {
							log.Warnf("Cache optimization: Failed to convert ambiguous movie entry %s: %v", imdbID, err)
						} else {
							log.Infof("Cache optimization: Successfully converted ambiguous movie entry %s", imdbID)
						}
					}
					convertCount++
					continue // Skip optimization for this entry since it was converted
				}
			}
		}

		// Apply user-defined filtering per-record (resolution/size/quality/playability)
		// Use default user config for cache cleanup operations
		defaultUserConfig := config.DefaultUserConfig()
		defaultUserData := &DefaultUserDataAdapter{defaultUserConfig}
		f := fs.CreateExcludeFilter(defaultUserData)
		filteredEntries := make([]appmodel.CachedStreamRecord, 0, len(entries))
		for _, e := range entries {
			// adapt to FilterRecord by using cacheRecordAdapter
			adapter := &cacheRecordAdapter{&e}
			if f(adapter) {
				// excluded by filter
				continue
			}
			// also drop explicit zero-seeder torrents here
			if e.Torrent == nil || int(e.Torrent.Seeders) <= 0 {
				continue
			}
			filteredEntries = append(filteredEntries, e)
		}
		if len(filteredEntries) == 0 {
			// nothing left after filtering -> delete row
			if err := cs.database.ClearTorrentCache(cacheKey); err != nil {
				log.Warnf("Cache optimization: failed to delete empty cache row for %s: %v", cacheKey, err)
			} else {
				log.Infof("Cache optimization: deleted empty cache row for %s (all records excluded)", cacheKey)
			}
			continue
		}
		entries = filteredEntries

		// Use unified filtering pipeline for consistent behavior
		var pruned []appmodel.CachedStreamRecord
		var result FilteringResult
		if cs.filteringPipeline != nil {
		// Determine content type and ID from cache key
		contentType := "movie"
		contentID := ""
		if strings.HasPrefix(cacheKey, "series_") {
			contentType = "series"
			// Extract IMDB ID from series cache key
			parts := strings.Split(cacheKey, "_")
			if len(parts) >= 2 {
				contentID = parts[1]
			}
		} else if strings.HasPrefix(cacheKey, "movie_") {
			// Extract IMDB ID from movie cache key
			parts := strings.Split(cacheKey, "_")
			if len(parts) >= 2 {
				contentID = parts[1]
			}
		}

			// Get per-entry configuration
			entryTopN, entryMinScore, _ := cs.getPruneConfigForCacheKey(cacheKey)
			if entryTopN <= 0 {
				entryTopN = topN
			}

			// Configure pipeline options for cache optimization
			// Use lenient filtering during cache optimization to avoid deleting all entries
			options := CacheOptimizationOptions()
			options.ContentType = contentType
			options.ContentID = contentID
			options.TopN = entryTopN
			options.MinScore = entryMinScore
			options.MinSeeders = cs.defaultMinSeedersOrDefault()
			options.LogFiltering = false // Reduce log noise during optimization

			// Process through unified pipeline
			pruned, result = cs.filteringPipeline.ProcessCachedStreamRecords(entries, options)

			log.Debugf("Cache optimization: Pipeline processed %d → %d entries for %s (filtered: %d, final: %d)",
				len(entries), len(pruned), cacheKey, result.FilteredCount, result.FinalCount)
		} else {
			// Fallback to old logic if no pipeline available
			entryTopN, entryMinScore, _ := cs.getPruneConfigForCacheKey(cacheKey)
			if entryTopN <= 0 {
				entryTopN = topN
			}

			// Adapt to SortByQualityScore expectations
			typed := make([]utils.StreamRecordForSorting, 0, len(entries))
			for i := range entries {
				// Create lightweight adapter implementing GetTorrent/GetTitleInfo
				typed = append(typed, &cacheRecordAdapter{&entries[i]})
			}

			sorted := utils.SortByQualityScore(typed)

			// Convert back to canonical slice while applying entryMinScore and minSeeders gating
			pruned = make([]appmodel.CachedStreamRecord, 0, entryTopN)
			for i := 0; i < len(sorted) && len(pruned) < entryTopN; i++ {
				if ada, ok := sorted[i].(*cacheRecordAdapter); ok {
					// Apply global minSeeders gating enforced by CacheService
					if cs.defaultMinSeedersOrDefault() > 0 {
						if int(ada.r.Torrent.Seeders) < cs.defaultMinSeedersOrDefault() {
							continue
						}
					}
					// If entryMinScore is set, compute score and skip if below
					if entryMinScore >= 0 {
						score := utils.CalculateQualityScore(ada)
						if score < entryMinScore {
							continue
						}
					}
					pruned = append(pruned, *ada.r)
				}
			}
		}

		if len(pruned) == 0 {
			// If pruning removed all torrents for this cacheKey, delete the row to avoid keeping empty entries
			if err := cs.database.ClearTorrentCache(cacheKey); err != nil {
				log.Warnf("Cache optimization: failed to delete empty cache row for %s: %v", cacheKey, err)
			} else {
				log.Infof("Cache optimization: deleted empty cache row for %s", cacheKey)
			}
			continue
		}

		// Marshal and persist
		out, err := json.Marshal(pruned)
		if err != nil {
			log.Warnf("Cache optimization: failed to marshal pruned list for %s: %v", cacheKey, err)
			continue
		}

		// Extract metadata for SetTorrentResults
		imdbID := "0"
		title := ""
		contentType := "movie"
		if len(pruned) > 0 {
			// Extract base IMDB ID (remove season:episode suffix if present)
			baseID := pruned[0].ID
			if strings.Contains(baseID, ":") {
				parts := strings.Split(baseID, ":")
				baseID = parts[0]
			}
			imdbID = baseID
			title = pruned[0].MetaInfo.Name
			if pruned[0].ContentType == "series" {
				contentType = "series"
			}
		}

		if err := cs.database.SetTorrentResults(cacheKey, imdbID, title, contentType, out); err != nil {
			log.Warnf("Cache optimization: failed to persist pruned results for %s: %v", cacheKey, err)
			continue
		}

		log.Debugf("Cache optimization: pruned %d -> %d for %s", len(entries), len(pruned), cacheKey)
	}

	// Skip manual WAL checkpoint - handled by background scheduler every 5 minutes

	// Log summary of ambiguous entry conversions
	if convertCount > 0 {
		log.Infof("Cache optimization: Converted %d ambiguous series entries to episode-specific entries", convertCount)
	} else {
		log.Debugf("Cache optimization: No ambiguous series entries needed conversion")
	}
}

// RepruneCacheKey applies pruning to a single cache entry identified by cacheKey.
// It returns prunedCount, originalCount, error
func (cs *CacheService) RepruneCacheKey(cacheKey string) (int, int, error) {
	log.Infof("CacheService.RepruneCacheKey: cacheKey=%s", cacheKey)
	if cs.database == nil {
		return 0, 0, fmt.Errorf("database unavailable")
	}

	data, err := cs.database.GetTorrentResults(cacheKey)
	if err != nil {
		return 0, 0, fmt.Errorf("failed to load cache entry: %v", err)
	}

	var wrapper struct {
		Records []appmodel.CachedStreamRecord `json:"records"`
	}
	var entries []appmodel.CachedStreamRecord
	if err := json.Unmarshal(data, &wrapper); err == nil && len(wrapper.Records) > 0 {
		entries = wrapper.Records
	} else {
		if err := json.Unmarshal(data, &entries); err != nil {
			return 0, 0, fmt.Errorf("malformed torrents payload: %v", err)
		}
	}
	orig := len(entries)
	if orig == 0 {
		return 0, 0, nil
	}

	// Get per-entry config
	entryTopN, entryMinScore, entryMinSeeders := cs.getPruneConfigForCacheKey(cacheKey)
	if entryTopN <= 0 {
		entryTopN = cs.defaultPruneTopNOrDefault()
	}

	// Adapt and sort
	typed := make([]utils.StreamRecordForSorting, 0, len(entries))
	for i := range entries {
		typed = append(typed, &cacheRecordAdapter{&entries[i]})
	}
	sorted := utils.SortByQualityScore(typed)

	// Build pruned list
	pruned := make([]appmodel.CachedStreamRecord, 0, entryTopN)
	for i := 0; i < len(sorted) && len(pruned) < entryTopN; i++ {
		if ada, ok := sorted[i].(*cacheRecordAdapter); ok {
			if entryMinSeeders > 0 && int(ada.r.Torrent.Seeders) < entryMinSeeders {
				continue
			}
			if entryMinScore >= 0 {
				score := utils.CalculateQualityScore(ada)
				if score < entryMinScore {
					continue
				}
			}
			pruned = append(pruned, *ada.r)
		}
	}

	if len(pruned) == 0 {
		return 0, orig, nil
	}

	out, err := json.Marshal(pruned)
	if err != nil {
		return 0, orig, fmt.Errorf("failed to marshal pruned list: %v", err)
	}

	// Extract metadata
	imdbID := "0"
	title := ""
	contentType := "movie"
	if len(pruned) > 0 {
		// Extract base IMDB ID (remove season:episode suffix if present)
		baseID := pruned[0].ID
		if strings.Contains(baseID, ":") {
			parts := strings.Split(baseID, ":")
			baseID = parts[0]
		}
		imdbID = baseID
		title = pruned[0].MetaInfo.Name
		if pruned[0].ContentType == "series" {
			contentType = "series"
		}
	}

	if err := cs.database.SetTorrentResults(cacheKey, imdbID, title, contentType, out); err != nil {
		return 0, orig, fmt.Errorf("failed to persist pruned results: %v", err)
	}

	// Skip manual WAL checkpoint - handled by background scheduler every 5 minutes

	return len(pruned), orig, nil
}

// cacheRecordAdapter adapts appmodel.CachedStreamRecord to StreamRecordForSorting
type cacheRecordAdapter struct{ r *appmodel.CachedStreamRecord }

func (c *cacheRecordAdapter) GetTorrent() *prowlarr.Torrent       { return c.r.Torrent }
func (c *cacheRecordAdapter) GetTitleInfo() *titleparser.MetaInfo { return c.r.TitleInfo }
func (c *cacheRecordAdapter) GetContentType() string              { return c.r.ContentType }
func (c *cacheRecordAdapter) GetMetaInfoIMDB() uint {
	if c.r.MetaInfo == nil {
		return 0
	}
	return c.r.MetaInfo.IMDBID
}
func (c *cacheRecordAdapter) GetRequestedSeason() int  { return c.r.Season }
func (c *cacheRecordAdapter) GetRequestedEpisode() int { return c.r.Episode }

// Cache Maintenance Methods
// Note: ALL cache entries are now kept forever (refresh-only strategy)
// No automatic deletion of any cache types (torrent, metadata, trakt, episode_discovery)

// StartCacheCleanup starts periodic cache maintenance service
func (cs *CacheService) StartCacheCleanup() {
	log.Info("Cache maintenance: Starting cache maintenance service (keeping all cache forever, refresh-only strategy)")

	// Perform maintenance immediately on startup
	go func() {
		time.Sleep(30 * time.Second) // Wait for startup to complete
		cs.CleanupCaches()
	}()

	// Set up daily maintenance (performs refresh operations, no deletion)
	// All cache types are kept forever under new refresh-only strategy
	ticker := time.NewTicker(24 * time.Hour) // Daily maintenance checks
	go func() {
		for range ticker.C {
			cs.CleanupCaches()
		}
	}()
}

// CleanupCaches performs cache cleanup operations
func (cs *CacheService) CleanupCaches() {
	log.Info("CacheService.CleanupCaches called")
	log.Info("Cache cleanup: Starting daily maintenance (keeping all cache forever)")

	// Clean expired files from persistent file cache (only 30+ day old files)
	err := cs.primaryCache.CleanExpiredFiles()
	if err != nil {
		log.Errorf("Cache cleanup: Failed to clean file cache: %v", err)
	} else {
		log.Info("Cache cleanup: File cache cleanup completed")
	}

	// Database cleanup disabled - keeping all cache entries forever (refresh-only strategy)
	// All cache types (torrent, metadata, trakt) are now kept forever and only refreshed when needed
	if cs.database != nil {
		err = cs.database.Cleanup(30) // This now does nothing (all cleanup logic disabled)
		if err != nil {
			log.Errorf("Cache cleanup: Database cleanup error: %v", err)
		} else {
			log.Info("Cache cleanup: Database maintenance completed (keeping all cache forever)")
		}
	} else {
		log.Warn("Cache cleanup: database unavailable, skipping maintenance")
	}

	// Run cache optimization to prune torrent lists to top N per entry
	// Use configured defaultPruneTopN when available (keeps "up to N" best torrents)
	cs.OptimizeTorrentCache(cs.defaultPruneTopNOrDefault())

	log.Info("Cache cleanup: Daily maintenance completed (keeping all cache forever, refresh-only strategy)")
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

	// Get real cache hit rates from tracking data
	hitRates := cs.GetCacheHitRates()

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

// WarmEpisodeDiscoveryCache warms the episode discovery cache for popular series
func (cs *CacheService) WarmEpisodeDiscoveryCache() {
	log.Info("Cache warming: Starting episode discovery cache warming")

	// Get popular series from Trakt cache
	if cs.traktService == nil || cs.database == nil || cs.episodeDiscoveryService == nil {
		log.Warn("Cache warming: Trakt service not available, skipping episode discovery warming")
		return
	}

	// Get a larger set of popular shows for initial warming
	popularShows, err := cs.traktService.traktCache.GetPopularShows(200) // Start with 200 shows
	if err != nil {
		log.Warnf("Cache warming: Failed to get popular shows for episode discovery: %v", err)
		return
	}

	log.Infof("Cache warming: Warming episode discovery for %d popular shows", len(popularShows))

	for _, show := range popularShows {
		// Discover episodes for the entire series at once (much more efficient)
		log.Debugf("Cache warming: Discovering episodes for entire series %s", show.IDs.IMDB)

		// Process seasons 1-2 using efficient whole-series approach
		for season := 1; season <= 2; season++ {
			log.Debugf("Cache warming: Processing episodes for %s Season %d (from cached series data)", show.IDs.IMDB, season)

			// Trigger episode discovery (now uses whole-series search internally)
			_, err := cs.episodeDiscoveryService.DiscoverEpisodes(show.IDs.IMDB, season)
			if err != nil {
				log.Warnf("Cache warming: Failed to discover episodes for %s S%d: %v", show.IDs.IMDB, season, err)
				continue
			}

			// Also trigger coverage analysis
			_, err = cs.episodeCoverageService.AnalyzeCoverage(show.IDs.IMDB, season)
			if err != nil {
				log.Warnf("Cache warming: Failed to analyze coverage for %s S%d: %v", show.IDs.IMDB, season, err)
			}

			// Convert discovered episodes to torrent cache entries
			if err := cs.episodeDiscoveryService.convertEpisodesToTorrentCache(show.IDs.IMDB, season); err != nil {
				log.Warnf("Cache warming: Failed to convert episodes to torrent cache for %s S%d: %v", show.IDs.IMDB, season, err)
			}
		}
	}

	log.Info("Cache warming: Episode discovery cache warming completed")
}
