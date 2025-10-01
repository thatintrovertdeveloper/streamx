package services

import (
	"crypto/sha1"
	"encoding/json"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"sync"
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
	episodeDiscoveryService *EpisodeDiscoveryService
	episodeCoverageService  *EpisodeCoverageService
	cacheRequestService     *CacheRequestService
	prowlarrClient          *prowlarr.Prowlarr

	// cacheWarmedCh is closed once initial cache warming completes
	cacheWarmedCh   chan struct{}
	cacheWarmedOnce sync.Once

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

// optimization state
var (
	optimizeMu      sync.Mutex
	optimizeRunning bool
	optimizeLastRun time.Time
	optimizeLastErr string
)

// StartOptimizeAsync starts OptimizeTorrentCache in a background goroutine.
// Returns an error if an optimization is already running.
func (cs *CacheService) StartOptimizeAsync(topN int) error {
	optimizeMu.Lock()
	if optimizeRunning {
		optimizeMu.Unlock()
		return fmt.Errorf("optimization already running")
	}
	optimizeRunning = true
	optimizeLastErr = ""
	optimizeMu.Unlock()

	go func() {
		defer func() {
			optimizeMu.Lock()
			optimizeRunning = false
			optimizeLastRun = time.Now()
			optimizeMu.Unlock()
		}()

		log.Infof("Cache optimization: async run started (topN=%d)", topN)
		// Run the synchronous optimizer
		cs.OptimizeTorrentCache(topN)
		log.Infof("Cache optimization: async run finished (topN=%d)", topN)
	}()

	return nil
}

// GetOptimizeStatus returns whether an optimization run is active and the last run time and error.
func (cs *CacheService) GetOptimizeStatus() (bool, time.Time, string) {
	optimizeMu.Lock()
	defer optimizeMu.Unlock()
	return optimizeRunning, optimizeLastRun, optimizeLastErr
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
	// Initialize defaults from YAML/user config so global behaviors (like minSeeders)
	// follow the configured values instead of hard-coded defaults.
	uc := config.DefaultUserConfig()
	return &CacheService{
		primaryCache:      primaryCache,
		database:          database,
		cacheWarmedCh:     make(chan struct{}),
		defaultMinSeeders: uc.CacheMinSeeders,
	}
}

// SetDefaultPruneTopN sets the global default number of torrents to keep per cache entry
func (cs *CacheService) SetDefaultPruneTopN(n int) {
	if n <= 0 {
		n = 5
	}
	cs.defaultPruneTopN = n
}

// SetDefaultMinSeeders sets a global default minimum seeders requirement used during pruning
func (cs *CacheService) SetDefaultMinSeeders(n int) {
	if n < 0 {
		n = 0
	}
	cs.defaultMinSeeders = n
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
	return cs.database.SetMetadata(fmt.Sprintf("prune_cfg_%s", cacheKey), "prune_cfg", data)
}

// getPruneTopNForCacheKey returns per-entry pruneTopN if present, otherwise default
func (cs *CacheService) getPruneTopNForCacheKey(cacheKey string) int {
	// Backwards compatible helper that reads per-entry prune config
	if cs.database == nil {
		return cs.defaultPruneTopNOrDefault()
	}
	key := fmt.Sprintf("prune_cfg_%s", cacheKey)
	data, err := cs.database.GetMetadata(key)
	if err != nil {
		return cs.defaultPruneTopNOrDefault()
	}
	// Support flexible JSON shape: { "pruneTopN": 5 } or strings
	var m map[string]interface{}
	if err := json.Unmarshal(data, &m); err != nil {
		return cs.defaultPruneTopNOrDefault()
	}
	if v, ok := m["pruneTopN"]; ok {
		switch t := v.(type) {
		case float64:
			if int(t) > 0 {
				return int(t)
			}
		case string:
			if n, err := strconv.Atoi(t); err == nil && n > 0 {
				return n
			}
		}
	}
	return cs.defaultPruneTopNOrDefault()
}

// getPruneConfigForCacheKey returns per-entry pruneTopN, minScore and minSeeders.
// minScore returns -1 if unset. minSeeders returns -1 if unset.
func (cs *CacheService) getPruneConfigForCacheKey(cacheKey string) (int, float64, int) {
	defaultMin := -1.0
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

// SetEpisodeDiscoveryServices sets the episode discovery services (to avoid circular dependencies)
func (cs *CacheService) SetEpisodeDiscoveryServices(episodeDiscoveryService *EpisodeDiscoveryService, episodeCoverageService *EpisodeCoverageService) {
	cs.episodeDiscoveryService = episodeDiscoveryService
	cs.episodeCoverageService = episodeCoverageService
}

// PersistSeasonLevelCache persists season-level torrent results for a series.
// This creates a cache row with episode=0 so ambiguous/season-pack results
// are stored and can later be converted into per-episode rows.
func (cs *CacheService) PersistSeasonLevelCache(imdbID, title string, season int, torrents []*prowlarr.Torrent) error {
	if cs == nil || cs.database == nil {
		return fmt.Errorf("cache service or database unavailable")
	}

	var records []appmodel.CachedStreamRecord
	for _, t := range torrents {
		ti := titleparser.Parse(t.Title)
		rec := appmodel.CachedStreamRecord{
			ContentType: "series",
			ID:          fmt.Sprintf("%s:s%02d", imdbID, season),
			Season:      season,
			Episode:     0,
			MetaInfo: &appmodel.MetaInfo{
				Name:     fmt.Sprintf("%s S%02d", title, season),
				FromYear: 2000,
				ToYear:   2030,
			},
			Torrent:   t,
			TitleInfo: ti,
		}
		records = append(records, rec)
	}

	if len(records) == 0 {
		return fmt.Errorf("no season records to persist")
	}

	out, err := json.Marshal(records)
	if err != nil {
		return fmt.Errorf("failed to marshal season records: %w", err)
	}

	cacheKey := fmt.Sprintf("series:%s:s%02d", imdbID, season)
	if err := cs.database.SetTorrentResults(cacheKey, imdbID, fmt.Sprintf("%s S%02d", title, season), "series", out); err != nil {
		return fmt.Errorf("failed to persist season cache: %w", err)
	}
	log.Debugf("CacheService: Persisted season-level cache for %s S%02d (%d torrents)", title, season, len(records))
	return nil
}

// RequestAmbiguousConversion asks the episode discovery service to convert
// ambiguous/season-level cache rows into per-episode rows for the given imdbID.
// Runs asynchronously and returns immediately with any immediate error.
func (cs *CacheService) RequestAmbiguousConversion(imdbID string) error {
	if cs == nil || cs.episodeDiscoveryService == nil {
		return fmt.Errorf("episode discovery service unavailable")
	}
	go func(id string) {
		defer func() { _ = recover() }()
		if stats, err := cs.episodeDiscoveryService.ConvertAmbiguousCacheEntries(id); err != nil {
			log.Warnf("CacheService: ConvertAmbiguousCacheEntries failed for %s: %v", id, err)
		} else {
			log.Debugf("CacheService: ConvertAmbiguousCacheEntries completed for %s: %v", id, stats)
		}
	}(imdbID)
	return nil
}

// SetCacheRequestService sets the cache request service (to avoid circular dependencies)
func (cs *CacheService) SetCacheRequestService(cacheRequestService *CacheRequestService) {
	cs.cacheRequestService = cacheRequestService
}

// SetProwlarrClient sets the Prowlarr client (to avoid circular dependencies)
func (cs *CacheService) SetProwlarrClient(prowlarrClient *prowlarr.Prowlarr) {
	cs.prowlarrClient = prowlarrClient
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
	// Use simple format for consistency with other services
	key := fmt.Sprintf("%s:%s", contentType, contentID)
	log.Debugf("Cache: Generated cache key: %s", key)
	return key
}

// GetGlobalCacheKey generates a global cache key that all users can share
func (cs *CacheService) GetGlobalCacheKey(contentType, contentID string) string {
	// Use simple format for consistency with other services
	return fmt.Sprintf("%s:%s", contentType, contentID)
}

// GetUserSpecificCacheKey generates a user-specific cache key including all filtering preferences
func (cs *CacheService) GetUserSpecificCacheKey(contentType, contentID string, userData UserDataInterface) string {
	// Since this is a single user app, use simple format for consistency
	return fmt.Sprintf("%s:%s", contentType, contentID)
}

// Torrent Results Caching Methods

// CacheUnfilteredResults stores unfiltered results in cache
func (cs *CacheService) CacheUnfilteredResults(key string, records []interface{}) {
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
	// TODO: Implement proper metadata extraction without circular imports

	err = cs.database.SetTorrentResults(key, imdbID, title, contentType, data)
	if err != nil {
		log.Errorf("Failed to cache unfiltered results: %v", err)
	} else {
		log.Debugf("Cached %d unfiltered results for key: %s", len(records), key)
	}
}

// GetCachedUnfilteredResults retrieves cached unfiltered results
func (cs *CacheService) GetCachedUnfilteredResults(key string) []interface{} {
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
	age := time.Now().Unix() - cached.Timestamp
	if age > indexerCacheExpiry {
		// Instead of forcing callers to fail on transient expiry windows,
		// return the stale indexers immediately and trigger a background
		// refresh so the cache is repopulated without blocking the caller.
		log.Warnf("Cached indexers expired (age=%ds) - returning stale indexers and refreshing in background", age)

		// Trigger background refresh if we have a Prowlarr client available
		if cs.prowlarrClient != nil {
			go func(client *prowlarr.Prowlarr) {
				log.Debug("Cache warming: background refresh triggered from GetCachedIndexers")
				if idxs, err := client.GetAllIndexers(); err != nil {
					log.Warnf("Cache warming: background refresh failed: %v", err)
				} else {
					cs.CacheIndexers(idxs)
					log.Debugf("Cache warming: background refresh cached %d indexers", len(idxs))
				}
			}(cs.prowlarrClient)
		}

		// Record a cache hit because we are returning usable (if stale) data
		cs.RecordMetadataCacheHit()
		log.Debugf("Retrieved %d (stale) cached indexers with signature %s", len(cached.Indexers), cached.Signature)
		return cached.Indexers
	}

	// Record cache hit
	cs.RecordMetadataCacheHit()
	log.Debugf("Retrieved %d cached indexers with signature %s", len(cached.Indexers), cached.Signature)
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
			log.Debugf("Cached %d indexers with signature %s", len(indexers), signature)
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
	log.Debugf("Cleared indexers cache")
}

// ClearTagsCache clears the tags cache
func (cs *CacheService) ClearTagsCache() {
	cacheKey := "prowlarr_tags"
	cs.database.DeleteMetadata(cacheKey)
	log.Debugf("Cleared tags cache")
}

// Cache Warming Methods

// WarmCache starts the cache warming process
func (cs *CacheService) WarmCache(prowlarrClient *prowlarr.Prowlarr) {
	if prowlarrClient == nil {
		log.Debug("Cache warming: Prowlarr client not available, skipping cache warming")
		return
	}

	log.Debug("Cache warming: Starting background cache warming process")
	go cs.WarmProwlarrCache(prowlarrClient)
	if cs.traktService != nil {
		go cs.traktService.WarmTraktCache()
	}

	// Episode discovery warming is intentionally NOT started automatically here.
	// It can be triggered on-demand via the UI to avoid heavy startup work.
}

// WarmProwlarrCache warms the Prowlarr-related caches
func (cs *CacheService) WarmProwlarrCache(prowlarrClient *prowlarr.Prowlarr) {
	refresh := func() {
		log.Info("Cache warming: Loading indexers...")
		indexers, err := prowlarrClient.GetAllIndexers()
		if err != nil {
			log.Errorf("Cache warming: Failed to load indexers: %v", err)
		} else {
			cs.CacheIndexers(indexers)
			log.Debugf("Cache warming: Successfully cached %d indexers", len(indexers))
		}

		log.Info("Cache warming: Loading tags...")
		tags, err := prowlarrClient.GetAllTags()
		if err != nil {
			log.Errorf("Cache warming: Failed to load tags: %v", err)
		} else {
			cs.CacheTags(tags)
			log.Debugf("Cache warming: Successfully cached %d tags", len(tags))
		}

		log.Info("Cache warming: Background cache warming completed")
	}

	refresh()

	// Signal that initial cache warming completed so callers can run DB cleanup afterwards
	cs.cacheWarmedOnce.Do(func() { close(cs.cacheWarmedCh) })

	ticker := time.NewTicker(5 * time.Minute)
	for range ticker.C {
		refresh()
	}
}

// OptimizeTorrentCache iterates torrent cache entries and keeps only the top N
// torrents per cache entry based on quality score. This helps limit DB size
// while retaining best streams.
func (cs *CacheService) OptimizeTorrentCache(topN int) {
	if cs.database == nil {
		log.Warn("Cache optimization: database unavailable, skipping optimization")
		return
	}

	// Ensure initial cache warming (indexers/tags) has completed before running
	// filtering and optimization logic which relies on cached indexer/tag data.
	if cs.cacheWarmedCh != nil {
		log.Debug("Cache optimization: waiting for initial cache warming to complete")
		<-cs.cacheWarmedCh
		log.Debug("Cache optimization: cache warming completed, proceeding with optimization")
	}

	log.Debugf("Cache optimization: pruning torrent lists to top %d entries", topN)

	// Limit how many ambiguous-series conversions we perform per run to avoid
	// overwhelming the DB on large deployments. This can be made configurable.
	convertLimit := 50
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

		// Detect ambiguous series-level cache rows (season==0 && episode==0)
		// and attempt to convert them into per-episode rows using the
		// EpisodeDiscoveryService. Run only a limited number per optimize pass.
		if cs.episodeDiscoveryService != nil && convertCount < convertLimit {
			var season, episode int
			var imdbID, contentType string
			if err := cs.database.QueryRow("SELECT season, episode, imdb_id, content_type FROM torrent_cache WHERE cache_key = ? LIMIT 1", cacheKey).Scan(&season, &episode, &imdbID, &contentType); err == nil {
				if contentType == "series" && season == 0 && episode == 0 && imdbID != "" {
					// Convert ambiguous entries for this series; this may delete or
					// create per-episode rows. We continue so the optimizer will
					// pick up the new rows on the next run rather than race with
					// current mutation.
					// Run ambiguous-to-episode conversion as part of cache optimization
					// but disable forced discovery to avoid launching expensive
					// season-wide Prowlarr searches during maintenance.
					if cs.episodeDiscoveryService != nil {
						cs.episodeDiscoveryService.SetDisableForcedDiscovery(true)
						stats, err := cs.episodeDiscoveryService.ConvertAmbiguousCacheEntries(imdbID)
						cs.episodeDiscoveryService.SetDisableForcedDiscovery(false)
						if err != nil {
							log.Warnf("Cache optimization: ConvertAmbiguousCacheEntries failed for %s: %v", imdbID, err)
						} else {
							log.Debugf("Cache optimization: ConvertAmbiguousCacheEntries for %s -> %+v", imdbID, stats)
						}
					}
					convertCount++
					// Skip further processing of this original ambiguous row in this pass
					continue
				}
			}
		}

		// Apply user-defined filtering per-record (resolution/size/quality/playability)
		// Use default user config for cache cleanup operations
		fs := NewFilteringService()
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
				log.Debugf("Cache optimization: deleted empty cache row for %s (all records excluded)", cacheKey)
			}
			continue
		}
		entries = filteredEntries

		// Determine per-entry pruneTopN and per-entry minScore.
		// NOTE: minSeeders is intentionally ignored here; the system uses a single
		// global minSeeders configured via YAML/UI and available at runtime via
		// CacheService.GetDefaultMinSeeders().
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
		pruned := make([]appmodel.CachedStreamRecord, 0, entryTopN)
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

		if len(pruned) == 0 {
			// If pruning removed all torrents for this cacheKey, delete the row to avoid keeping empty entries
			if err := cs.database.ClearTorrentCache(cacheKey); err != nil {
				log.Warnf("Cache optimization: failed to delete empty cache row for %s: %v", cacheKey, err)
			} else {
				log.Debugf("Cache optimization: deleted empty cache row for %s", cacheKey)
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
			imdbID = pruned[0].ID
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
}

// RepruneCacheKey applies pruning to a single cache entry identified by cacheKey.
// It returns prunedCount, originalCount, error
func (cs *CacheService) RepruneCacheKey(cacheKey string) (int, int, error) {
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
		imdbID = pruned[0].ID
		title = pruned[0].MetaInfo.Name
		if pruned[0].ContentType == "series" {
			contentType = "series"
		}
	}

	if err := cs.database.SetTorrentResults(cacheKey, imdbID, title, contentType, out); err != nil {
		return 0, orig, fmt.Errorf("failed to persist pruned results: %v", err)
	}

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

	// Perform maintenance once initial cache warming completes (or timeout)
	go func() {
		// Wait for cache warming to complete (block until WarmProwlarrCache signals completion)
		<-cs.cacheWarmedCh
		log.Info("Cache maintenance: initial run after cache warming")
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

	defer func() {
		log.Info("Cache warming: Episode discovery cache warming completed")
	}()

	// Get popular series from Trakt cache
	if cs.traktService == nil || cs.database == nil || cs.episodeDiscoveryService == nil {
		log.Warn("Cache warming: Trakt service not available, skipping episode discovery warming")
		return
	}

	// Get popular shows for cache warming - use cached indexers so no need to worry about overwhelming
	popularShows, err := cs.traktService.traktCache.GetPopularShows(50) // Use more shows since we have cached indexers
	if err != nil {
		log.Warnf("Cache warming: Failed to get popular shows for episode discovery: %v", err)
		return
	}

	log.Debugf("Cache warming: Warming episode discovery for %d popular shows", len(popularShows))

	// Indexers are already loaded by WarmProwlarrCache - no need to pre-load

	// Process shows sequentially to use cached indexers efficiently
	// For each show we enqueue/process a single cache request for the series
	// which avoids per-season DiscoverEpisodes calls and relies on the
	// CacheRequestService to populate episode-specific rows when possible.
	for i, show := range popularShows {
		log.Debugf("Cache warming: Processing show %d/%d: %s", i+1, len(popularShows), show.Title)

		if cs.cacheRequestService != nil {
			if _, err := cs.cacheRequestService.ProcessCacheRequest(CacheRequest{
				IMDBID:      show.IDs.IMDB,
				Title:       show.Title,
				ContentType: "series",
				Year:        0,
			}); err != nil {
				log.Warnf("Cache warming: Failed to process cache request for %s: %v", show.IDs.IMDB, err)
			} else {
				log.Debugf("Cache warming: Successfully queued/processed cache request for %s", show.IDs.IMDB)
			}
		} else {
			log.Warnf("Cache warming: CacheRequestService not available, skipping torrent caching for %s", show.IDs.IMDB)
		}
	}
}
