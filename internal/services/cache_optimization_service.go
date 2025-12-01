package services

import (
	"encoding/json"
	"fmt"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"

	"gitlab.com/dx616b/streamx/internal/cinemeta"
	"gitlab.com/dx616b/streamx/internal/config"
	"gitlab.com/dx616b/streamx/internal/database"
	log "gitlab.com/dx616b/streamx/internal/logging"
	appmodel "gitlab.com/dx616b/streamx/internal/model"
	"gitlab.com/dx616b/streamx/internal/utils"
)

// CacheOptimizationService handles cache optimization and cleanup
type CacheOptimizationService struct {
	database          *database.Database
	cinemetaClient    *cinemeta.CineMeta
	userConfig        *config.UserConfig
	filteringService  *FilteringService
	filteringPipeline *FilteringPipeline
}

// NewCacheOptimizationService creates a new cache optimization service
func NewCacheOptimizationService(db *database.Database) *CacheOptimizationService {
	userConfig := config.DefaultUserConfig()
	return &CacheOptimizationService{
		database:          db,
		cinemetaClient:    cinemeta.NewWithDatabase(db),
		userConfig:        userConfig,
		filteringService:  GetFilteringService(),
		filteringPipeline: NewFilteringPipeline(&PipelineUserDataAdapter{Config: userConfig}),
	}
}

// SetUserConfig sets the user configuration for cache optimization
func (cos *CacheOptimizationService) SetUserConfig(userConfig *config.UserConfig) {
	if userConfig != nil {
		cos.userConfig = userConfig
		cos.filteringPipeline.SetUserData(&PipelineUserDataAdapter{Config: userConfig})
	}
}

// Use the existing StreamRecord from// StartOptimizationScheduler starts the daily cache optimization scheduler
func (cos *CacheOptimizationService) StartOptimizationScheduler() {
	log.Debug("Cache Optimization: Starting daily cache optimization scheduler")

	// Run optimization at 3 PM daily
	go func() {
		for {
			now := time.Now()
			nextRun := time.Date(now.Year(), now.Month(), now.Day(), 15, 0, 0, 0, now.Location())

			// If it's already past 3 PM today, schedule for tomorrow
			if now.After(nextRun) {
				nextRun = nextRun.Add(24 * time.Hour)
			}

			waitDuration := nextRun.Sub(now)
			log.Debugf("Cache Optimization: Next optimization scheduled for %s (in %v)",
				nextRun.Format("2006-01-02 15:04:05"), waitDuration)

			time.Sleep(waitDuration)

			// Run optimization
			cos.OptimizeCache()
		}
	}()
}

// OptimizeCache optimizes the cache by keeping only the best quality torrents
func (cos *CacheOptimizationService) OptimizeCache() {
	cos.OptimizeCacheWithTopN(0) // Use default from config
}

// OptimizeCacheWithTopN optimizes the cache by keeping only the top N best quality torrents
// If topN is 0, uses default from user configuration
func (cos *CacheOptimizationService) OptimizeCacheWithTopN(topN int) {
	log.Info("Cache Optimization: Starting cache optimization")
	startTime := time.Now()

	// First, fix any corrupted IMDB IDs in the database
	log.Info("Cache Optimization: Step 1/3 - Fixing corrupted IMDB IDs")
	cos.FixCorruptedIMDBIDs()

	// Also fix malformed IMDB IDs (non tt+digits) before proceeding
	log.Info("Cache Optimization: Step 1b - Fixing malformed IMDB IDs")
	cos.FixMalformedIMDBIDs()

	// Normalize legacy cache keys that used colons to underscores
	log.Info("Cache Optimization: Step 1c - Normalizing legacy cache keys (':' -> '_')")
	cos.NormalizeLegacyCacheKeys()

	// Second, clean up ambiguous series-level entries
	log.Info("Cache Optimization: Step 2/3 - Cleaning up ambiguous series entries")
	cos.CleanupAmbiguousSeriesEntries()

	// 2b. Remove zero-torrent and orphan series/season rows
	log.Info("Cache Optimization: Step 2b - Removing zero-torrent/orphan entries")
	cos.CleanupZeroTorrentEntries()

	// Step 0: Clean up legacy title-based cache keys (before optimization)
	cos.CleanupTitleBasedCacheKeys()

	// Third, optimize torrent entries
	log.Info("Cache Optimization: Step 3/3 - Optimizing torrent quality")

	// Get all torrent cache entries
	entries, err := cos.getAllTorrentCacheEntries()
	if err != nil {
		log.Errorf("Cache Optimization: Failed to get torrent cache entries: %v", err)
		return
	}

	log.Infof("Cache Optimization: Found %d torrent cache entries to optimize", len(entries))

	// Process in parallel with limited concurrency for better performance
	const maxWorkers = 10
	semaphore := make(chan struct{}, maxWorkers)
	var wg sync.WaitGroup
	var mu sync.Mutex

	optimizedCount := 0
	totalTorrentsBefore := 0
	totalTorrentsAfter := 0
	processedCount := 0

	// Log progress every 100 entries
	logProgress := func() {
		mu.Lock()
		current := processedCount
		mu.Unlock()
		if current%100 == 0 && current > 0 {
			log.Infof("Cache Optimization: Progress - processed %d/%d entries (%d optimized)", current, len(entries), optimizedCount)
		}
	}

	for _, entry := range entries {
		wg.Add(1)
		go func(e TorrentCacheEntry) {
			defer wg.Done()
			semaphore <- struct{}{}
			defer func() { <-semaphore }()

			beforeCount, afterCount, err := cos.optimizeEntry(e)
			if err != nil {
				log.Errorf("Cache Optimization: Failed to optimize entry %s: %v", e.CacheKey, err)
				mu.Lock()
				processedCount++
				mu.Unlock()
				logProgress()
				return
			}

			mu.Lock()
			processedCount++
			if beforeCount > 0 {
				totalTorrentsBefore += beforeCount
				totalTorrentsAfter += afterCount
				optimizedCount++
			}
			mu.Unlock()
			logProgress()
		}(entry)
	}

	wg.Wait()

	duration := time.Since(startTime)
	reduction := 0.0
	if totalTorrentsBefore > 0 {
		reduction = float64(totalTorrentsBefore-totalTorrentsAfter) / float64(totalTorrentsBefore) * 100
	}
	log.Infof("Cache Optimization: Completed in %v - optimized %d entries, reduced torrents from %d to %d (%.1f%% reduction)",
		duration, optimizedCount, totalTorrentsBefore, totalTorrentsAfter, reduction)
}

// NormalizeLegacyCacheKeys converts legacy cache_key formats using colons to underscores while preserving season/episode
func (cos *CacheOptimizationService) NormalizeLegacyCacheKeys() {
	if cos.database == nil {
		return
	}

	rows, err := cos.database.Query(`
        SELECT cache_key 
        FROM torrent_cache 
        WHERE scope = 'global' 
          AND (cache_key LIKE 'series_tt%:%' OR cache_key LIKE 'movie_tt%:%')
    `)
	if err != nil {
		log.Warnf("Cache Optimization: Failed to query legacy cache keys: %v", err)
		return
	}
	defer rows.Close()

	type rec struct{ Old string }
	var list []rec
	for rows.Next() {
		var r rec
		if err := rows.Scan(&r.Old); err == nil {
			list = append(list, r)
		}
	}

	for _, r := range list {
		newKey := strings.ReplaceAll(r.Old, ":", "_")
		if newKey == r.Old || newKey == "" {
			continue
		}

		// Check if new key already exists (migration already done or duplicate)
		var exists int
		checkErr := cos.database.QueryRow(`SELECT 1 FROM torrent_cache WHERE cache_key = $1 AND scope = 'global' LIMIT 1`, newKey).Scan(&exists)
		if checkErr == nil {
			// New key already exists - delete legacy entry to avoid duplicates
			log.Debugf("Cache Optimization: New key %s already exists, removing legacy key %s", newKey, r.Old)
			if _, delErr := cos.database.Exec(`DELETE FROM torrent_cache WHERE cache_key = $1 AND scope = 'global'`, r.Old); delErr != nil {
				log.Errorf("Cache Optimization: Failed to delete legacy key %s (new key %s exists): %v", r.Old, newKey, delErr)
			} else {
				log.Infof("Cache Optimization: Removed legacy key %s (migrated key %s already exists)", r.Old, newKey)
			}
			continue
		}

		// New key doesn't exist - try to migrate
		if _, err := cos.database.Exec(`UPDATE torrent_cache SET cache_key = $1 WHERE cache_key = $2 AND scope = 'global'`, newKey, r.Old); err != nil {
			// Migration failed - drop the legacy row to avoid duplicates
			log.Warnf("Cache Optimization: Failed to migrate key %s -> %s (%v). Attempting to remove legacy row.", r.Old, newKey, err)
			if _, delErr := cos.database.Exec(`DELETE FROM torrent_cache WHERE cache_key = $1 AND scope = 'global'`, r.Old); delErr != nil {
				log.Errorf("Cache Optimization: Failed to delete legacy key %s after migration failure: %v", r.Old, delErr)
			} else {
				log.Infof("Cache Optimization: Removed legacy key %s after migration failure", r.Old)
			}
		} else {
			log.Infof("Cache Optimization: Migrated cache key %s -> %s", r.Old, newKey)
		}
	}
}

// CleanupTitleBasedCacheKeys removes legacy cache keys that use title_year format instead of IMDB ID
// These are problematic because they don't have valid IMDB IDs and cause cache key mismatches
func (cos *CacheOptimizationService) CleanupTitleBasedCacheKeys() {
	if cos.database == nil {
		log.Error("Cache Optimization: Database unavailable for title-based cache key cleanup")
		return
	}

	log.Info("Cache Optimization: Step 0 - Cleaning up legacy title-based cache keys")

	// Find cache keys that match title-based pattern (movie_Title_Year or series_Title_Year)
	// Valid cache keys must be: movie_tt1234567 or series_tt1234567_season_episode
	// Title-based keys violate this standard by using title/year instead of IMDB ID
	// Pattern: movie_Title_Year or series_Title_Year (contains underscores but doesn't start with tt)
	query := `
		SELECT cache_key, imdb_id, title, content_type
		FROM torrent_cache 
		WHERE scope = 'global'
		  AND (
			(cache_key LIKE 'movie_%' AND cache_key !~ '^movie_tt[0-9]+$')
			OR
			(cache_key LIKE 'series_%' AND cache_key !~ '^series_tt[0-9]+(_[0-9]+){0,2}$')
		  )
	`

	rows, err := cos.database.Query(query)
	if err != nil {
		log.Errorf("Cache Optimization: Failed to query title-based cache keys: %v", err)
		return
	}
	defer rows.Close()

	type TitleBasedEntry struct {
		CacheKey    string
		IMDBID      string
		Title       string
		ContentType string
	}

	var entries []TitleBasedEntry
	for rows.Next() {
		var entry TitleBasedEntry
		if err := rows.Scan(&entry.CacheKey, &entry.IMDBID, &entry.Title, &entry.ContentType); err != nil {
			log.Errorf("Cache Optimization: Failed to scan row: %v", err)
			continue
		}
		entries = append(entries, entry)
	}

	if len(entries) == 0 {
		log.Debug("Cache Optimization: No title-based cache keys found")
		return
	}

	log.Infof("Cache Optimization: Found %d title-based cache keys to clean up", len(entries))

	deletedCount := 0
	for _, entry := range entries {
		// Delete the entry - these are legacy and should be re-cached with proper IMDB ID-based keys
		if _, err := cos.database.Exec(`DELETE FROM torrent_cache WHERE cache_key = $1 AND scope = 'global'`, entry.CacheKey); err != nil {
			log.Errorf("Cache Optimization: Failed to delete title-based cache key %s: %v", entry.CacheKey, err)
		} else {
			log.Infof("Cache Optimization: Deleted title-based cache key: %s (content_type: %s, imdb_id: %s)",
				entry.CacheKey, entry.ContentType, entry.IMDBID)
			deletedCount++
		}
	}

	if deletedCount > 0 {
		log.Infof("Cache Optimization: Cleaned up %d title-based cache keys", deletedCount)
	}
}

// CleanupZeroTorrentEntries removes cache rows with zero torrents and prunes series/season orphans
func (cos *CacheOptimizationService) CleanupZeroTorrentEntries() {
	if cos.database == nil {
		log.Error("Cache Optimization: Database unavailable for zero-torrent cleanup")
		return
	}

	// Remove any entries with torrent_count = 0
	if _, err := cos.database.Exec(`DELETE FROM torrent_cache WHERE torrent_count = 0 AND scope = 'global'`); err != nil {
		log.Warnf("Cache Optimization: Failed to delete zero-torrent entries: %v", err)
	} else {
		log.Debug("Cache Optimization: Removed zero-torrent entries")
	}

	// Remove series-level rows where episodes exist (safety duplicate of ambiguous cleanup)
	if _, err := cos.database.Exec(`
        DELETE FROM torrent_cache 
        WHERE scope = 'global' 
          AND content_type = 'series' 
          AND dimension = 'series' 
          AND EXISTS (
            SELECT 1 FROM torrent_cache t2 
            WHERE t2.imdb_id = torrent_cache.imdb_id 
              AND t2.scope = 'global' 
              AND t2.dimension = 'episode'
          )
    `); err != nil {
		log.Warnf("Cache Optimization: Failed to remove series-level rows where episodes exist: %v", err)
	}

	// Remove series-level rows where no episodes exist (orphans without any season/episode rows)
	if _, err := cos.database.Exec(`
        DELETE FROM torrent_cache 
        WHERE scope = 'global' 
          AND content_type = 'series' 
          AND dimension = 'series' 
          AND NOT EXISTS (
            SELECT 1 FROM torrent_cache t2 
            WHERE t2.imdb_id = torrent_cache.imdb_id 
              AND t2.scope = 'global' 
              AND (t2.dimension = 'episode' OR t2.dimension = 'season')
          )
    `); err != nil {
		log.Warnf("Cache Optimization: Failed to remove orphan series-level rows without seasons/episodes: %v", err)
	}

	// Remove season-level rows (dimension='season') with zero torrents (common orphan)
	if _, err := cos.database.Exec(`DELETE FROM torrent_cache WHERE scope = 'global' AND dimension = 'season' AND torrent_count = 0`); err != nil {
		log.Warnf("Cache Optimization: Failed to delete zero-torrent season rows: %v", err)
	}

	// Remove season-level rows that have no episodes for the same imdb_id + season
	if _, err := cos.database.Exec(`
        DELETE FROM torrent_cache 
        WHERE scope = 'global' 
          AND dimension = 'season' 
          AND NOT EXISTS (
            SELECT 1 FROM torrent_cache t2 
            WHERE t2.imdb_id = torrent_cache.imdb_id 
              AND t2.scope = 'global' 
              AND t2.dimension = 'episode'
              AND t2.season = torrent_cache.season
          )
    `); err != nil {
		log.Warnf("Cache Optimization: Failed to remove orphan season-level rows without episodes: %v", err)
	}

	// Remove series-level rows with zero torrents (regardless of episodes)
	if _, err := cos.database.Exec(`DELETE FROM torrent_cache WHERE scope = 'global' AND content_type = 'series' AND dimension = 'series' AND torrent_count = 0`); err != nil {
		log.Warnf("Cache Optimization: Failed to delete zero-torrent series rows: %v", err)
	}
}

// TorrentCacheEntry represents a torrent cache entry from the database
type TorrentCacheEntry struct {
	CacheKey    string
	IMDBID      string
	Title       string
	ContentType string
	Year        int
	Torrents    []byte
	CreatedAt   time.Time
}

// getAllTorrentCacheEntries retrieves all torrent cache entries from the database
func (cos *CacheOptimizationService) getAllTorrentCacheEntries() ([]TorrentCacheEntry, error) {
	query := `SELECT cache_key, imdb_id, title, content_type, year, torrents, created_at FROM torrent_cache WHERE scope = 'global' ORDER BY created_at DESC`

	if cos.database == nil {
		return nil, fmt.Errorf("database unavailable")
	}
	rows, err := cos.database.Query(query)
	if err != nil {
		return nil, fmt.Errorf("failed to query torrent cache: %v", err)
	}
	defer rows.Close()

	var entries []TorrentCacheEntry
	for rows.Next() {
		var entry TorrentCacheEntry
		err := rows.Scan(&entry.CacheKey, &entry.IMDBID, &entry.Title, &entry.ContentType, &entry.Year, &entry.Torrents, &entry.CreatedAt)
		if err != nil {
			log.Errorf("Cache Optimization: Failed to scan torrent cache entry: %v", err)
			continue
		}
		entries = append(entries, entry)
	}

	return entries, nil
}

// optimizeEntry optimizes a single cache entry by keeping only the best torrents
func (cos *CacheOptimizationService) optimizeEntry(entry TorrentCacheEntry) (int, int, error) {
	// Parse the torrent data into canonical CachedStreamRecord
	var wrapper struct {
		Records []appmodel.CachedStreamRecord `json:"records"`
	}
	var entries []appmodel.CachedStreamRecord
	if err := json.Unmarshal(entry.Torrents, &wrapper); err == nil && len(wrapper.Records) > 0 {
		entries = wrapper.Records
	} else {
		if err := json.Unmarshal(entry.Torrents, &entries); err != nil {
			log.Debugf("Cache Optimization: Skipping entry %s - unsupported data format: %v", entry.CacheKey, err)
			return 0, 0, nil
		}
	}

	beforeCount := len(entries)

	// If small, skip
	if beforeCount <= 5 {
		return beforeCount, beforeCount, nil
	}

	// Use unified filtering pipeline for consistent behavior
	options := CacheOptimizationOptions()
	options.ContentType = entry.ContentType
	options.ContentID = entry.IMDBID

	// Check for per-entry overrides in metadata
	pruneKey := fmt.Sprintf("prune_cfg_%s", entry.CacheKey)
	if md, err := cos.database.GetMetadata(pruneKey); err == nil {
		var m map[string]interface{}
		if err := json.Unmarshal(md, &m); err == nil {
			if v, ok := m["pruneTopN"]; ok {
				switch t := v.(type) {
				case float64:
					if int(t) > 0 {
						options.TopN = int(t)
					}
				case string:
					if n, err := strconv.Atoi(t); err == nil && n > 0 {
						options.TopN = n
					}
				}
			}
			if v, ok := m["minScore"]; ok {
				switch t := v.(type) {
				case float64:
					options.MinScore = t
				case string:
					if f, err := strconv.ParseFloat(t, 64); err == nil {
						options.MinScore = f
					}
				}
			}
			if v, ok := m["minSeeders"]; ok {
				switch t := v.(type) {
				case float64:
					options.MinSeeders = int(t)
				case string:
					if n, err := strconv.Atoi(t); err == nil {
						options.MinSeeders = n
					}
				}
			}
		}
	}

	// Process through unified pipeline
	pruned, result := cos.filteringPipeline.ProcessCachedStreamRecords(entries, options)

	// If no entries pass filtering, delete the cache entry
	if len(pruned) == 0 {
		if err := cos.database.ClearTorrentCache(entry.CacheKey); err != nil {
			log.Errorf("Cache Optimization: failed to delete empty cache row %s: %v", entry.CacheKey, err)
		} else {
			log.Infof("Cache Optimization: deleted empty cache row %s (all records excluded by user filtering)", entry.CacheKey)
		}
		return beforeCount, 0, nil
	}

	// Log filtering results
	log.Debugf("Cache Optimization: Pipeline processed %d → %d entries for %s (filtered: %d, final: %d)",
		beforeCount, len(pruned), entry.CacheKey, result.FilteredCount, result.FinalCount)

	out, err := json.Marshal(pruned)
	if err != nil {
		return beforeCount, beforeCount, fmt.Errorf("failed to marshal optimized data: %v", err)
	}

	if err := cos.database.SetTorrentResults(entry.CacheKey, entry.IMDBID, entry.Title, entry.ContentType, out); err != nil {
		return beforeCount, beforeCount, fmt.Errorf("failed to update database entry: %v", err)
	}

	afterCount := len(pruned)
	log.Debugf("Cache Optimization: Optimized %s - kept top %d torrents (reduced from %d)", entry.Title, afterCount, beforeCount)
	return beforeCount, afterCount, nil
}

// ManualOptimizeCache triggers manual cache optimization
func (cos *CacheOptimizationService) ManualOptimizeCache() {
	log.Debug("Cache Optimization: Manual cache optimization triggered")
	cos.OptimizeCache()

	// Also run unrelated torrent cleanup
	log.Debug("Cache Optimization: Running unrelated torrent cleanup")
	cos.CleanupUnrelatedTorrents()

	// PostgreSQL handles WAL automatically
	log.Info("Cache optimization: PostgreSQL handles WAL management automatically")
}

// FixCorruptedIMDBIDs fixes IMDB IDs that have cache key format (tt0108778_1_7) instead of just IMDB ID
func (cos *CacheOptimizationService) FixCorruptedIMDBIDs() {
	log.Debug("Cache Optimization: Fixing corrupted IMDB IDs")

	if cos.database == nil {
		log.Error("Cache Optimization: Database unavailable for IMDB ID fix")
		return
	}

	// Find all entries with corrupted IMDB IDs (containing colons or underscores - legacy data)
	// Valid IMDB IDs are just "tt" + digits, so any with colons/underscores are corrupted
	query := `
		SELECT cache_key, imdb_id, title
		FROM torrent_cache 
		WHERE scope = 'global'
		  AND (
			imdb_id LIKE '%:%'
			OR (imdb_id LIKE '%\_%' ESCAPE '\' AND imdb_id !~ '^tt[0-9]+$')
		  )
	`

	rows, err := cos.database.Query(query)
	if err != nil {
		log.Errorf("Cache Optimization: Failed to query corrupted IMDB IDs: %v", err)
		return
	}
	defer rows.Close()

	type CorruptedEntry struct {
		CacheKey string
		IMDBID   string
		Title    string
	}

	var entries []CorruptedEntry
	for rows.Next() {
		var entry CorruptedEntry
		if err := rows.Scan(&entry.CacheKey, &entry.IMDBID, &entry.Title); err != nil {
			log.Errorf("Cache Optimization: Failed to scan row: %v", err)
			continue
		}
		entries = append(entries, entry)
	}

	if len(entries) == 0 {
		log.Debug("Cache Optimization: No corrupted IMDB IDs found")
		return
	}

	log.Infof("Cache Optimization: Found %d entries with corrupted IMDB IDs", len(entries))

	// Fix each entry
	fixedCount := 0
	for _, entry := range entries {
		// Extract the actual IMDB ID (everything before the first underscore)
		// Corrupted IMDB IDs may have format like tt0108778_1_7 (from old cache key format)
		parts := strings.Split(entry.IMDBID, "_")
		correctIMDBID := parts[0]

		// Update the database
		updateQuery := `UPDATE torrent_cache SET imdb_id = $1 WHERE cache_key = $2 AND scope = 'global'`
		_, err := cos.database.Exec(updateQuery, correctIMDBID, entry.CacheKey)
		if err != nil {
			log.Errorf("Cache Optimization: Failed to fix IMDB ID for %s: %v", entry.CacheKey, err)
			continue
		}

		log.Debugf("Cache Optimization: Fixed IMDB ID for %s: %s -> %s", entry.Title, entry.IMDBID, correctIMDBID)
		fixedCount++
	}

	if fixedCount > 0 {
		log.Infof("Cache Optimization: Fixed %d corrupted IMDB IDs", fixedCount)
	}
}

// FixMalformedIMDBIDs finds and fixes malformed IMDB IDs in cache entries
func (cos *CacheOptimizationService) FixMalformedIMDBIDs() map[string]int {
	log.Infof("Cache optimization: Starting malformed IMDB ID cleanup")

	stats := map[string]int{
		"scanned_entries": 0,
		"malformed_found": 0,
		"fixed_entries":   0,
		"deleted_entries": 0,
		"failed_fixes":    0,
	}

	if cos.database == nil {
		log.Errorf("Cache optimization: Database unavailable")
		return stats
	}

	// Find all cache entries with malformed IMDB IDs
	query := `
		SELECT cache_key, imdb_id, title, content_type
		FROM torrent_cache 
		WHERE scope = 'global'
		ORDER BY created_at DESC
	`

	rows, err := cos.database.Query(query)
	if err != nil {
		log.Errorf("Cache optimization: Failed to query cache entries: %v", err)
		return stats
	}
	defer rows.Close()

	fs := cos.filteringService

	for rows.Next() {
		stats["scanned_entries"]++

		var cacheKey, imdbID, title, contentType string
		if err := rows.Scan(&cacheKey, &imdbID, &title, &contentType); err != nil {
			log.Errorf("Cache optimization: Failed to scan entry: %v", err)
			continue
		}

		// Strictly validate imdb_id column itself first: delete invalid instead of normalizing
		if !utils.IsValidIMDBID(imdbID) {
			if _, derr := cos.database.Exec(`DELETE FROM torrent_cache WHERE cache_key = $1 AND scope = 'global'`, cacheKey); derr != nil {
				log.Errorf("Cache optimization: Failed to delete entry with invalid IMDB '%s' (%s): %v", imdbID, cacheKey, derr)
				stats["failed_fixes"]++
			} else {
				log.Infof("Cache optimization: Deleted entry %s due to invalid IMDB '%s'", cacheKey, imdbID)
				stats["deleted_entries"]++
			}
			continue
		}

		// Check if this entry has a malformed IMDB ID
		if fs.IsMalformedIMDBEntry(cacheKey) {
			stats["malformed_found"]++

			// Extract the IMDB ID from the cache key (this handles series keys correctly)
			extractedIMDBID := fs.ExtractIMDBIDFromCacheKey(cacheKey)
			if extractedIMDBID == "" {
				log.Errorf("Cache optimization: Cannot extract IMDB ID from cache key %s", cacheKey)
				stats["failed_fixes"]++
				continue
			}

			// Handle legacy series keys that used colons (tt1234567:1:1) by normalizing IMDB only
			if strings.Contains(extractedIMDBID, ":") {
				base := strings.Split(extractedIMDBID, ":")[0]
				if fixed, err := utils.NormalizeIMDBID(base); err == nil {
					// Update imdb_id to normalized base
					if _, err := cos.database.Exec(`UPDATE torrent_cache SET imdb_id = $1 WHERE cache_key = $2 AND scope = 'global'`, fixed, cacheKey); err != nil {
						log.Errorf("Cache optimization: Failed to normalize (colon) IMDB for %s: %v", cacheKey, err)
						stats["failed_fixes"]++
						continue
					}
					// Also migrate cache_key colons to underscores to preserve season/episode
					newKey := strings.ReplaceAll(cacheKey, ":", "_")
					if newKey != cacheKey {
						if _, err := cos.database.Exec(`UPDATE torrent_cache SET cache_key = $1 WHERE cache_key = $2 AND scope = 'global'`, newKey, cacheKey); err != nil {
							log.Warnf("Cache optimization: Failed to migrate legacy key %s -> %s: %v", cacheKey, newKey, err)
						} else {
							cacheKey = newKey
						}
					}
					log.Infof("Cache optimization: Normalized legacy colon IMDB for %s: %s -> %s", title, extractedIMDBID, fixed)
					stats["fixed_entries"]++
					continue
				}
			}

			// Otherwise delete truly malformed entries
			deleteQuery := `DELETE FROM torrent_cache WHERE cache_key = $1 AND scope = 'global'`
			_, err := cos.database.Exec(deleteQuery, cacheKey)
			if err != nil {
				log.Errorf("Cache optimization: Failed to delete malformed cache entry %s: %v", cacheKey, err)
				stats["failed_fixes"]++
				continue
			}
			log.Infof("Cache optimization: Deleted malformed cache entry %s (IMDB from key: %s)", title, extractedIMDBID)
			stats["deleted_entries"]++
		}
	}

	log.Infof("Cache optimization: Malformed IMDB ID cleanup completed - scanned: %d, found: %d, deleted: %d, failed: %d",
		stats["scanned_entries"], stats["malformed_found"], stats["deleted_entries"], stats["failed_fixes"])

	return stats
}

// CleanupAmbiguousSeriesEntries removes series-level entries (series:imdbID) when episode-specific entries exist
func (cos *CacheOptimizationService) CleanupAmbiguousSeriesEntries() {
	log.Debug("Cache Optimization: Cleaning up ambiguous series-level entries")

	if cos.database == nil {
		log.Error("Cache Optimization: Database unavailable for cleanup")
		return
	}

	// Find all series-level entries without season/episode (cache_key pattern: series_ttXXXXXXX with only 2 parts)
	query := `
		SELECT cache_key, imdb_id, title
		FROM torrent_cache
		WHERE content_type = 'series'
		  AND dimension = 'series'
		  AND scope = 'global'
		  AND cache_key NOT LIKE 'series_%_%_%'
	`

	rows, err := cos.database.Query(query)
	if err != nil {
		log.Errorf("Cache Optimization: Failed to query ambiguous series entries: %v", err)
		return
	}
	defer rows.Close()

	var entriesToCheck []struct {
		CacheKey string
		IMDBID   string
		Title    string
	}

	for rows.Next() {
		var entry struct {
			CacheKey string
			IMDBID   string
			Title    string
		}
		if err := rows.Scan(&entry.CacheKey, &entry.IMDBID, &entry.Title); err != nil {
			log.Errorf("Cache Optimization: Failed to scan ambiguous entry: %v", err)
			continue
		}
		entriesToCheck = append(entriesToCheck, entry)
	}

	if len(entriesToCheck) == 0 {
		log.Debug("Cache Optimization: No ambiguous series-level entries found")
		return
	}

	log.Debugf("Cache Optimization: Found %d ambiguous series-level entries to check", len(entriesToCheck))

	removedCount := 0
	for _, entry := range entriesToCheck {
		// Check if episode-specific entries exist for this series
		checkQuery := `
			SELECT COUNT(*) 
			FROM torrent_cache 
			WHERE imdb_id = $1
			  AND dimension = 'episode'
			  AND scope = 'global'
		`
		var episodeCount int
		if err := cos.database.QueryRow(checkQuery, entry.IMDBID).Scan(&episodeCount); err != nil {
			log.Warnf("Cache Optimization: Failed to check episodes for %s: %v", entry.IMDBID, err)
			continue
		}

		// If episode-specific entries exist, remove the ambiguous series-level entry
		if episodeCount > 0 {
			if err := cos.database.ClearTorrentCache(entry.CacheKey); err != nil {
				log.Warnf("Cache Optimization: Failed to remove ambiguous entry %s: %v", entry.CacheKey, err)
			} else {
				log.Infof("Cache Optimization: Removed ambiguous series-level entry '%s' (%s) - %d episodes exist",
					entry.Title, entry.CacheKey, episodeCount)
				removedCount++
			}
		}
	}

	if removedCount > 0 {
		log.Infof("Cache Optimization: Cleaned up %d ambiguous series-level entries", removedCount)
	} else {
		log.Debug("Cache Optimization: No ambiguous entries needed cleanup")
	}
}

// CleanupUnrelatedTorrents removes torrents that don't match the expected movie/show using improved filtering
func (cos *CacheOptimizationService) CleanupUnrelatedTorrents() {
	log.Info("Cache Optimization: Starting cleanup of unrelated torrents using improved filtering")

	if cos.database == nil {
		log.Error("Cache Optimization: Database unavailable for unrelated torrent cleanup")
		return
	}

	startTime := time.Now()
	cleanedCount := 0
	totalTorrentsBefore := 0
	totalTorrentsAfter := 0

	// Get all torrent cache entries
	entries, err := cos.getAllTorrentCacheEntries()
	if err != nil {
		log.Errorf("Cache Optimization: Failed to get torrent cache entries: %v", err)
		return
	}

	log.Infof("Cache Optimization: Found %d torrent cache entries to validate", len(entries))

	for _, entry := range entries {
		// Parse the cached torrents - handle both array and wrapper formats
		var records []appmodel.CachedStreamRecord
		var wrapper struct {
			Records []appmodel.CachedStreamRecord `json:"records"`
		}
		if err := json.Unmarshal(entry.Torrents, &wrapper); err == nil && len(wrapper.Records) > 0 {
			records = wrapper.Records
		} else {
			if err := json.Unmarshal(entry.Torrents, &records); err != nil {
				log.Debugf("Cache Optimization: Failed to parse torrents for %s: %v", entry.CacheKey, err)
				continue
			}
		}

		if len(records) == 0 {
			continue
		}

		totalTorrentsBefore += len(records)

		// Get expected year from DB (should come from metadata/Cinemeta, not from torrent titles)
		// Movies/series year comes from metadata/Cinemeta via IMDB ID
		// Torrent year comes from parsing torrent titles - these are compared, not derived
		expectedYear := entry.Year

		// Apply year consensus filtering when year is missing (for both movies and series)
		// Only consider records with InfoHash since those are the ones that will actually be stored
		if expectedYear == 0 {
			// Filter to only records with InfoHash
			recordsWithInfoHash := make([]appmodel.CachedStreamRecord, 0, len(records))
			for _, record := range records {
				if record.Torrent != nil && record.Torrent.InfoHash != "" {
					recordsWithInfoHash = append(recordsWithInfoHash, record)
				}
			}

			if len(recordsWithInfoHash) > 0 {
				// Find year consensus from records with InfoHash
				consensusYear := findYearConsensusFromRecords(recordsWithInfoHash)
				if consensusYear > 0 {
					log.Infof("Cache Optimization: Found year consensus %d for %s '%s' (%s) from %d records with InfoHash",
						consensusYear, entry.ContentType, entry.Title, entry.IMDBID, len(recordsWithInfoHash))
					expectedYear = consensusYear

					// Filter records to only keep those matching the consensus year
					records = filterRecordsByYear(records, consensusYear)
					log.Debugf("Cache Optimization: After year consensus filtering, %d records remain (from %d original)",
						len(records), totalTorrentsBefore)
				} else {
					log.Debugf("Cache Optimization: No year consensus found for %s '%s' (%s) - year validation will be skipped",
						entry.ContentType, entry.Title, entry.IMDBID)
				}
			} else {
				log.Debugf("Cache Optimization: No records with InfoHash for %s '%s' (%s) - year consensus filtering skipped",
					entry.ContentType, entry.Title, entry.IMDBID)
			}
		}

		// Validate torrents against expected movie/show
		validRecords := cos.validateTorrentsAgainstExpected(records, entry.Title, entry.IMDBID, entry.ContentType, expectedYear)

		// Log validation results for debugging
		if expectedYear > 0 && len(validRecords) < len(records) {
			removedCount := len(records) - len(validRecords)
			log.Debugf("Cache Optimization: Year validation for %s (expected: %d) - removed %d torrents, kept %d",
				entry.Title, expectedYear, removedCount, len(validRecords))
		}

		if len(validRecords) != len(records) {
			// Some torrents were filtered out, update the cache
			cleanedCount++
			removedCount := len(records) - len(validRecords)

			// If all torrents were removed, delete the cache entry
			if len(validRecords) == 0 {
				if err := cos.database.ClearTorrentCache(entry.CacheKey); err != nil {
					log.Errorf("Cache Optimization: Failed to delete empty cache entry %s: %v", entry.CacheKey, err)
				} else {
					// Entry fully deleted - keep this at info level
					log.Infof("Cache Optimization: Deleted cache entry %s (%s) - all %d torrents were removed",
						entry.Title, entry.IMDBID, removedCount)
				}
				totalTorrentsAfter += 0
			} else {
				// Serialize the cleaned records
				cleanedData, err := json.Marshal(validRecords)
				if err != nil {
					log.Errorf("Cache Optimization: Failed to serialize cleaned torrents for %s: %v", entry.CacheKey, err)
					continue
				}

				// Update the cache with cleaned data (preserve year)
				if err := cos.database.SetTorrentResultsWithYear(entry.CacheKey, entry.IMDBID, entry.Title, entry.ContentType, expectedYear, cleanedData); err != nil {
					log.Errorf("Cache Optimization: Failed to update cache for %s: %v", entry.CacheKey, err)
					continue
				}

				totalTorrentsAfter += len(validRecords)
				log.Debugf("Cache Optimization: Cleaned %s - removed %d unrelated torrents (kept %d)",
					entry.Title, removedCount, len(validRecords))
			}
		} else {
			totalTorrentsAfter += len(records)
		}
	}

	duration := time.Since(startTime)
	reduction := 0.0
	if totalTorrentsBefore > 0 {
		reduction = float64(totalTorrentsBefore-totalTorrentsAfter) / float64(totalTorrentsBefore) * 100
	}

	log.Infof("Cache Optimization: Unrelated torrent cleanup completed in %v - cleaned %d entries, reduced torrents from %d to %d (%.1f%% reduction)",
		duration, cleanedCount, totalTorrentsBefore, totalTorrentsAfter, reduction)
}

// validateTorrentsAgainstExpected validates torrent records against expected movie/show metadata
func (cos *CacheOptimizationService) validateTorrentsAgainstExpected(records []appmodel.CachedStreamRecord, expectedTitle, expectedIMDBID, contentType string, expectedYear int) []appmodel.CachedStreamRecord {
	validRecords := make([]appmodel.CachedStreamRecord, 0, len(records))
	expectedIMDBInt := cos.parseIMDBIDToUint(expectedIMDBID)

	for _, record := range records {
		if record.Torrent == nil {
			continue
		}

		// If torrent has an IMDB ID, it must match the expected IMDB ID
		// This is the strongest validation signal
		if record.Torrent.Imdb != 0 && expectedIMDBInt != 0 {
			if record.Torrent.Imdb != expectedIMDBInt {
				// Torrent has different IMDB ID - definitely not a match
				continue
			}
			// IMDB IDs match - strong signal, but still validate year if available
			if expectedYear > 0 {
				torrentYear := cos.getTorrentYear(record)
				if torrentYear > 0 && !cos.isYearMatch(torrentYear, expectedYear, contentType) {
					continue // Year mismatch even with IMDB match
				}
			}
			validRecords = append(validRecords, record)
			continue
		}

		// If expected IMDB ID exists but torrent doesn't have one, be more strict
		// Validate year if available, or require stronger title matching
		if expectedIMDBInt != 0 && record.Torrent.Imdb == 0 {
			// Expected has IMDB but torrent doesn't - validate year strictly
			if expectedYear > 0 {
				torrentYear := cos.getTorrentYear(record)
				if torrentYear > 0 && !cos.isYearMatch(torrentYear, expectedYear, contentType) {
					continue // Year mismatch
				}
			}
		}

		// Validate year if expected year is available - this is a hard requirement
		// For movies: if both years are available and don't match, reject regardless of title similarity
		// For series: use tolerance but still validate
		if expectedYear > 0 {
			torrentYear := cos.getTorrentYear(record)
			if torrentYear > 0 {
				if !cos.isYearMatch(torrentYear, expectedYear, contentType) {
					log.Debugf("Cache Optimization: Rejecting torrent '%s' - year mismatch (torrent: %d, expected: %d, type: %s)",
						record.Torrent.Title, torrentYear, expectedYear, contentType)
					continue // Year mismatch, skip this torrent (hard requirement)
				}
			} else if contentType == "movie" {
				// For movies, if expected year is available but torrent has no year, be more strict
				// Require strong title match or IMDB match
				if expectedIMDBInt == 0 || record.Torrent.Imdb != expectedIMDBInt {
					// No IMDB match and no year - require very strong title match
					// Skip if title similarity is weak
					if record.TitleInfo == nil || !cos.isTitleSimilar(record.TitleInfo.Title, expectedTitle) {
						if !cos.isTitleSimilar(record.Torrent.Title, expectedTitle) {
							continue // Weak match, skip
						}
					}
				}
			}
		}

		// For series, check if the torrent title contains the series name
		if contentType == "series" {
			if cos.isSeriesTitleInTorrent(record.Torrent.Title, expectedTitle) {
				validRecords = append(validRecords, record)
				continue
			}
		}

		// Check title similarity (fallback)
		if record.TitleInfo != nil && record.TitleInfo.Title != "" {
			if cos.isTitleSimilar(record.TitleInfo.Title, expectedTitle) {
				validRecords = append(validRecords, record)
				continue
			}
		}

		// Check torrent title similarity (last resort)
		if cos.isTitleSimilar(record.Torrent.Title, expectedTitle) {
			validRecords = append(validRecords, record)
		}
	}

	return validRecords
}

// extractYearFromTitle extracts 4-digit year from title
// Uses improved approach: finds all year matches, filters valid years,
// skips years at the very beginning, and prefers the first valid year found
func (cos *CacheOptimizationService) extractYearFromTitle(title string) int {
	if title == "" {
		return 0
	}

	currentYear := time.Now().Year()
	yearPattern := regexp.MustCompile(`\b(19\d{2}|20\d{2})\b`)

	var bestYear *struct {
		year  int
		index int
	}

	// Find all year matches
	matches := yearPattern.FindAllStringSubmatchIndex(title, -1)
	for _, match := range matches {
		if len(match) < 4 {
			continue
		}

		yearStr := title[match[2]:match[3]]
		year, err := strconv.Atoi(yearStr)
		if err != nil {
			continue
		}

		// Filter valid years (1900 to currentYear + 1)
		if year < 1900 || year > currentYear+1 {
			continue
		}

		// Skip years at the very beginning (index 0)
		// This handles cases like "2001: A Space Odyssey" where year is part of title
		if match[0] == 0 {
			continue
		}

		// Prefer the first year found (earlier position)
		// First year is usually the actual release year
		if bestYear == nil || match[0] < bestYear.index {
			bestYear = &struct {
				year  int
				index int
			}{
				year:  year,
				index: match[0],
			}
		}
	}

	if bestYear != nil {
		return bestYear.year
	}

	return 0
}

// inferDominantYearForMovies infers a dominant year for movie cache entries when no metadata year is stored.
// It looks at all torrents in the entry, extracts their years, and if a single year accounts for a strong
// majority of the yearful torrents, that year is returned. Otherwise, 0 is returned to indicate "no consensus".
func (cos *CacheOptimizationService) inferDominantYearForMovies(records []appmodel.CachedStreamRecord) int {
	if len(records) == 0 {
		return 0
	}

	yearCounts := make(map[int]int)
	totalWithYear := 0

	for _, r := range records {
		y := cos.getTorrentYear(r)
		if y <= 0 {
			continue
		}
		yearCounts[y]++
		totalWithYear++
	}

	// Require at least a few torrents with a parseable year before inferring anything
	if totalWithYear < 3 {
		return 0
	}

	dominantYear := 0
	maxCount := 0
	for y, count := range yearCounts {
		if count > maxCount {
			maxCount = count
			dominantYear = y
		}
	}

	if dominantYear == 0 || maxCount == 0 {
		return 0
	}

	// Require a strong majority (>= 60% of all yearful torrents) to accept the inferred year.
	// This avoids overfitting to small or noisy samples.
	if float64(maxCount)/float64(totalWithYear) < 0.6 {
		return 0
	}

	return dominantYear
}

// getTorrentYear extracts year from a torrent record
// Checks Torrent.Year, then TitleInfo.Year, then extracts from torrent title
func (cos *CacheOptimizationService) getTorrentYear(record appmodel.CachedStreamRecord) int {
	// Use the same year extraction logic as precache filtering
	// This ensures consistency between precache and cleanup validation
	if record.Torrent != nil && record.Torrent.Title != "" {
		return cos.extractYearFromTitle(record.Torrent.Title)
	}

	return 0
}

// isYearMatch checks if torrent year matches expected year
// For movies: exact match required
// For series: allow ±5 years tolerance (series can span multiple years, have reboots, different regional releases)
func (cos *CacheOptimizationService) isYearMatch(torrentYear, expectedYear int, contentType string) bool {
	if torrentYear <= 0 || expectedYear <= 0 {
		return true // If either is missing, don't filter based on year
	}

	if contentType == "series" {
		// For series, allow ±5 years tolerance
		// Series can span many years, have reboots/remakes, or different regional release dates
		diff := torrentYear - expectedYear
		if diff < 0 {
			diff = -diff
		}
		return diff <= 5
	}

	// For movies, require exact match
	return torrentYear == expectedYear
}

// parseIMDBIDToUint converts IMDB ID string to unsigned integer
func (cos *CacheOptimizationService) parseIMDBIDToUint(imdbID string) uint {
	if imdbID == "" {
		return 0
	}

	// Remove "tt" prefix if present
	imdbID = strings.TrimPrefix(imdbID, "tt")

	// Parse as unsigned integer
	if id, err := strconv.ParseUint(imdbID, 10, 32); err == nil {
		return uint(id)
	}

	return 0
}

// isTitleSimilar checks if two titles are similar enough to be considered the same content
func (cos *CacheOptimizationService) isTitleSimilar(title1, title2 string) bool {
	if title1 == "" || title2 == "" {
		return false
	}

	// Normalize titles
	norm1 := strings.ToLower(strings.TrimSpace(title1))
	norm2 := strings.ToLower(strings.TrimSpace(title2))

	// Exact match
	if norm1 == norm2 {
		return true
	}

	// Calculate similarity
	similarity := cos.calculateTitleSimilarity(norm1, norm2)
	return similarity >= 0.7 // 70% similarity threshold
}

// calculateTitleSimilarity calculates similarity between two titles using simple token matching
func (cos *CacheOptimizationService) calculateTitleSimilarity(title1, title2 string) float64 {
	// Remove common words that don't affect matching
	commonWords := map[string]bool{
		"the": true, "a": true, "an": true, "and": true, "or": true, "but": true,
		"in": true, "on": true, "at": true, "to": true, "for": true, "of": true,
		"with": true, "by": true, "from": true, "up": true, "about": true, "into": true,
	}

	// Tokenize titles
	tokens1 := cos.tokenizeTitle(title1, commonWords)
	tokens2 := cos.tokenizeTitle(title2, commonWords)

	if len(tokens1) == 0 && len(tokens2) == 0 {
		return 1.0
	}
	if len(tokens1) == 0 || len(tokens2) == 0 {
		return 0.0
	}

	// Calculate Jaccard similarity
	intersection := 0
	for token := range tokens1 {
		if tokens2[token] {
			intersection++
		}
	}

	union := len(tokens1) + len(tokens2) - intersection
	if union == 0 {
		return 0.0
	}

	return float64(intersection) / float64(union)
}

// tokenizeTitle tokenizes a title into a set of meaningful words
func (cos *CacheOptimizationService) tokenizeTitle(title string, commonWords map[string]bool) map[string]bool {
	tokens := make(map[string]bool)

	// Split by common delimiters
	words := strings.FieldsFunc(title, func(r rune) bool {
		return r == ' ' || r == '-' || r == '_' || r == '.' || r == ',' || r == ':' || r == ';'
	})

	for _, word := range words {
		word = strings.TrimSpace(word)
		if len(word) > 1 && !commonWords[word] {
			tokens[word] = true
		}
	}

	return tokens
}

// isSeriesTitleInTorrent checks if a series title appears in a torrent title
func (cos *CacheOptimizationService) isSeriesTitleInTorrent(torrentTitle, seriesTitle string) bool {
	if torrentTitle == "" || seriesTitle == "" {
		return false
	}

	// Normalize both titles
	torrentLower := strings.ToLower(torrentTitle)
	seriesLower := strings.ToLower(seriesTitle)

	// Check if series title appears in torrent title
	if strings.Contains(torrentLower, seriesLower) {
		return true
	}

	// Check for common variations (remove "the", "a", etc.)
	commonWords := map[string]bool{
		"the": true, "a": true, "an": true, "and": true, "or": true, "but": true,
		"in": true, "on": true, "at": true, "to": true, "for": true, "of": true,
		"with": true, "by": true, "from": true, "up": true, "about": true, "into": true,
	}
	seriesTokens := cos.tokenizeTitle(seriesLower, commonWords)

	// Check if most series tokens appear in torrent title
	tokenCount := 0
	matchedTokens := 0
	for token := range seriesTokens {
		tokenCount++
		if strings.Contains(torrentLower, token) {
			matchedTokens++
		}
	}

	// Require at least 70% of meaningful tokens to match
	if tokenCount > 0 {
		return float64(matchedTokens)/float64(tokenCount) >= 0.7
	}

	return false
}

// cacheRecordAdapter adapts appmodel.CachedStreamRecord to StreamRecordForSorting
// NOTE: cacheRecordAdapter is defined in cache_service.go. Do not duplicate here.
