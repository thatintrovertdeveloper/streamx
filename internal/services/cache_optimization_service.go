package services

import (
	"encoding/json"
	"fmt"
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
		optCount := optimizedCount
		mu.Unlock()
		if current%100 == 0 && current > 0 {
			log.Infof("Cache Optimization: Progress - %d/%d entries (%d with torrents)", current, len(entries), optCount)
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
	mu.Lock()
	finalProcessed := processedCount
	finalOptimized := optimizedCount
	totalBefore := totalTorrentsBefore
	totalAfter := totalTorrentsAfter
	mu.Unlock()
	
	reduction := 0.0
	if totalBefore > 0 {
		reduction = float64(totalBefore-totalAfter) / float64(totalBefore) * 100
	}
	
	removed := totalBefore - totalAfter
	log.Infof("Cache Optimization: Completed in %v - %d entries processed (%d optimized), removed %d torrents (%.1f%% reduction)",
		duration, finalProcessed, finalOptimized, removed, reduction)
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

	// Track removals with reasons
	type removalReason struct {
		title    string
		reason   string
		indexer  string
	}
	removals := make([]removalReason, 0)

	// Filter out torrents without InfoHash first (torrents without InfoHash are not usable)
	// This ensures cleanup/prune removes unusable torrents
	entriesWithInfoHash := make([]appmodel.CachedStreamRecord, 0, len(entries))
	for _, e := range entries {
		if e.Torrent != nil && e.Torrent.InfoHash != "" {
			entriesWithInfoHash = append(entriesWithInfoHash, e)
		} else {
			title := "unknown"
			indexer := "unknown"
			if e.MetaInfo != nil && e.MetaInfo.Name != "" {
				title = e.MetaInfo.Name
			} else if e.Torrent != nil {
				title = e.Torrent.Title
			}
			if e.Indexer != nil && e.Indexer.Name != "" {
				indexer = e.Indexer.Name
			} else if e.Torrent != nil && e.Torrent.IndexerName != "" {
				indexer = e.Torrent.IndexerName
			}
			removals = append(removals, removalReason{
				title:   title,
				reason:  "missing InfoHash (not usable for download)",
				indexer: indexer,
			})
		}
	}
	entries = entriesWithInfoHash
	if len(removals) > 0 {
		log.Debugf("Cache Optimization: Removed %d torrents without InfoHash from %s (before: %d, after: %d)", 
			len(removals), entry.CacheKey, beforeCount, len(entries))
		for _, r := range removals {
			log.Debugf("Cache Optimization:   - Removed: '%s' [%s] - Reason: %s", r.title, r.indexer, r.reason)
		}
	}

	// If no entries remain after InfoHash filtering, delete the cache entry
	if len(entries) == 0 {
		if err := cos.database.ClearTorrentCache(entry.CacheKey); err != nil {
			log.Errorf("Cache Optimization: failed to delete empty cache row %s: %v", entry.CacheKey, err)
		} else {
			log.Infof("Cache Optimization: deleted empty cache row %s (all records missing InfoHash)", entry.CacheKey)
		}
		return beforeCount, 0, nil
	}

	// If small, skip optimization
	if len(entries) <= 5 {
		return beforeCount, len(entries), nil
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

	// Process through unified pipeline (pipeline skips pruning - we'll prune manually since records already have InfoHash)
	filtered, result := cos.filteringPipeline.ProcessCachedStreamRecords(entries, options)
	
	// Track which entries were filtered out by user preferences
	filteredOutByUserPrefs := len(entries) - len(filtered)
	if filteredOutByUserPrefs > 0 {
		// Find which entries were removed by comparing original vs filtered
		filteredMap := make(map[string]bool)
		for _, f := range filtered {
			if f.Torrent != nil && f.Torrent.InfoHash != "" {
				filteredMap[f.Torrent.InfoHash] = true
			}
		}
		for _, e := range entries {
			if e.Torrent != nil && e.Torrent.InfoHash != "" && !filteredMap[e.Torrent.InfoHash] {
				title := "unknown"
				indexer := "unknown"
				if e.MetaInfo != nil && e.MetaInfo.Name != "" {
					title = e.MetaInfo.Name
				} else if e.Torrent != nil {
					title = e.Torrent.Title
				}
				if e.Indexer != nil && e.Indexer.Name != "" {
					indexer = e.Indexer.Name
				} else if e.Torrent != nil && e.Torrent.IndexerName != "" {
					indexer = e.Torrent.IndexerName
				}
				reason := "excluded by user filtering"
				// Try to determine specific reason from filtering stats (approximate)
				if result.FilteringStats.ExcludedByQuality > 0 {
					reason += " (quality excluded)"
				} else if result.FilteringStats.ExcludedBySeeders > 0 {
					reason += " (seeders too low)"
				} else if result.FilteringStats.ExcludedBySize > 0 {
					reason += " (size out of range)"
				} else if result.FilteringStats.ExcludedByScore > 0 {
					reason += " (score too low)"
				} else if result.FilteringStats.ExcludedByResolution > 0 {
					reason += " (resolution excluded)"
				} else if result.FilteringStats.ExcludedByUserRules > 0 {
					reason += " (user rules)"
				}
				removals = append(removals, removalReason{
					title:   title,
					reason:  reason,
					indexer: indexer,
				})
			}
		}
		log.Debugf("Cache Optimization: User filtering removed %d torrents from %s", filteredOutByUserPrefs, entry.CacheKey)
	}
	
	// Prune to topN since these are cached records that already have InfoHash
	topN := options.TopN
	if topN <= 0 {
		topN = 5 // Default fallback
	}
	var pruned []appmodel.CachedStreamRecord
	if topN > 0 && len(filtered) > topN {
		// Track which entries were pruned due to topN limit
		for i := topN; i < len(filtered); i++ {
			e := filtered[i]
			title := "unknown"
			indexer := "unknown"
			if e.MetaInfo != nil && e.MetaInfo.Name != "" {
				title = e.MetaInfo.Name
			} else if e.Torrent != nil {
				title = e.Torrent.Title
			}
			if e.Indexer != nil && e.Indexer.Name != "" {
				indexer = e.Indexer.Name
			} else if e.Torrent != nil && e.Torrent.IndexerName != "" {
				indexer = e.Torrent.IndexerName
			}
			removals = append(removals, removalReason{
				title:   title,
				reason:  fmt.Sprintf("pruned to topN=%d (ranked below top %d)", topN, topN),
				indexer: indexer,
			})
		}
		pruned = filtered[:topN]
		if options.LogFiltering {
			log.Debugf("Cache Optimization: Pruned to topN=%d records (from %d filtered)", topN, len(filtered))
		}
	} else {
		pruned = filtered
	}

	// If no entries pass filtering, delete the cache entry
	if len(pruned) == 0 {
		if err := cos.database.ClearTorrentCache(entry.CacheKey); err != nil {
			log.Errorf("Cache Optimization: failed to delete empty cache row %s: %v", entry.CacheKey, err)
		} else {
			log.Infof("Cache Optimization: deleted empty cache row %s (all records excluded by user filtering)", entry.CacheKey)
		}
		return beforeCount, 0, nil
	}

	// Log filtering results with detailed removal reasons
	if len(removals) > 0 {
		log.Infof("Cache Optimization: %s (%s) - Removed %d torrents (kept %d of %d):", 
			entry.Title, entry.CacheKey, len(removals), len(pruned), beforeCount)
		for _, r := range removals {
			log.Infof("Cache Optimization:   - Removed: '%s' [%s] - Reason: %s", r.title, r.indexer, r.reason)
		}
	} else {
		log.Debugf("Cache Optimization: Pipeline processed %d → %d entries for %s (filtered: %d, final: %d)",
			beforeCount, len(pruned), entry.CacheKey, result.FilteredCount, result.FinalCount)
	}

	out, err := json.Marshal(pruned)
	if err != nil {
		return beforeCount, beforeCount, fmt.Errorf("failed to marshal optimized data: %v", err)
	}

	// Preserve the existing year when updating - don't overwrite with 0
	if err := cos.database.SetTorrentResultsWithYear(entry.CacheKey, entry.IMDBID, entry.Title, entry.ContentType, entry.Year, out); err != nil {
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

	// Clean up single-word title entries
	log.Debug("Cache Optimization: Running single-word title cleanup")
	cos.CleanupSingleWordTitleEntries()

	// Re-filter cached entries using current user preferences (seeders, quality, resolution, etc.)
	log.Debug("Cache Optimization: Re-filtering cached entries with current user preferences")
	cos.RefilterCachedEntries()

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

// processCacheEntriesWithFilter processes all cache entries using a filter function
// This is a DRY helper used by multiple cleanup methods
type cacheEntryFilter func(entry TorrentCacheEntry, records []appmodel.CachedStreamRecord) ([]appmodel.CachedStreamRecord, int, error)

func (cos *CacheOptimizationService) processCacheEntriesWithFilter(
	logPrefix string,
	filterFunc cacheEntryFilter,
) (cleanedCount, totalTorrentsBefore, totalTorrentsAfter int) {
	if cos.database == nil {
		log.Errorf("Cache Optimization: Database unavailable for %s", logPrefix)
		return 0, 0, 0
	}

	// Get all torrent cache entries
	entries, err := cos.getAllTorrentCacheEntries()
	if err != nil {
		log.Errorf("Cache Optimization: Failed to get torrent cache entries for %s: %v", logPrefix, err)
		return 0, 0, 0
	}

	log.Infof("Cache Optimization: Found %d torrent cache entries for %s", len(entries), logPrefix)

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

		// Apply filter function
		filteredRecords, expectedYear, err := filterFunc(entry, records)
		if err != nil {
			log.Errorf("Cache Optimization: Filter function failed for %s: %v", entry.CacheKey, err)
			totalTorrentsAfter += len(records) // Keep original on error
			continue
		}

		// Check if any torrents were filtered out
		if len(filteredRecords) != len(records) {
			cleanedCount++
			removedCount := len(records) - len(filteredRecords)

			// If all torrents were removed, delete the cache entry
			if len(filteredRecords) == 0 {
				if err := cos.database.ClearTorrentCache(entry.CacheKey); err != nil {
					log.Errorf("Cache Optimization: Failed to delete empty cache entry %s: %v", entry.CacheKey, err)
				} else {
					log.Infof("Cache Optimization: Deleted cache entry %s (%s) - all %d torrents were removed",
						entry.Title, entry.IMDBID, removedCount)
				}
				totalTorrentsAfter += 0
			} else {
				// Serialize the filtered records
				filteredData, err := json.Marshal(filteredRecords)
				if err != nil {
					log.Errorf("Cache Optimization: Failed to serialize filtered torrents for %s: %v", entry.CacheKey, err)
					totalTorrentsAfter += len(records) // Keep original on error
					continue
				}

				// Use expectedYear from filter function, or preserve existing year
				yearToStore := expectedYear
				if yearToStore == 0 {
					yearToStore = entry.Year
				}

				// Update the cache with filtered data
				if err := cos.database.SetTorrentResultsWithYear(entry.CacheKey, entry.IMDBID, entry.Title, entry.ContentType, yearToStore, filteredData); err != nil {
					log.Errorf("Cache Optimization: Failed to update cache for %s: %v", entry.CacheKey, err)
					totalTorrentsAfter += len(records) // Keep original on error
					continue
				}

				// Log when year is stored (especially when consensus year was found)
				if expectedYear > 0 && expectedYear != entry.Year {
					log.Infof("Cache Optimization: Stored year %d for '%s' (%s)", expectedYear, entry.Title, entry.IMDBID)
				}

				totalTorrentsAfter += len(filteredRecords)
				log.Debugf("Cache Optimization: Filtered %s - removed %d torrents (kept %d)",
					entry.Title, removedCount, len(filteredRecords))
			}
		} else {
			// No filtering occurred, but check if year needs updating (e.g., consensus year was found)
			if expectedYear > 0 && expectedYear != entry.Year {
				filteredData, err := json.Marshal(filteredRecords)
				if err == nil {
					if err := cos.database.SetTorrentResultsWithYear(entry.CacheKey, entry.IMDBID, entry.Title, entry.ContentType, expectedYear, filteredData); err == nil {
						log.Infof("Cache Optimization: Stored year %d for '%s' (%s)", expectedYear, entry.Title, entry.IMDBID)
					} else {
						log.Errorf("Cache Optimization: Failed to store year %d for %s: %v", expectedYear, entry.CacheKey, err)
					}
				}
			}
			totalTorrentsAfter += len(records)
		}
	}

	return cleanedCount, totalTorrentsBefore, totalTorrentsAfter
}

// CleanupUnrelatedTorrents removes torrents that don't match the expected movie/show using improved filtering
func (cos *CacheOptimizationService) CleanupUnrelatedTorrents() {
	log.Info("Cache Optimization: Starting cleanup of unrelated torrents using improved filtering")

	startTime := time.Now()

		filterFunc := func(entry TorrentCacheEntry, records []appmodel.CachedStreamRecord) ([]appmodel.CachedStreamRecord, int, error) {
		// Get expected year from DB (should come from metadata/Cinemeta, not from torrent titles)
		expectedYear := entry.Year

		// Apply year consensus filtering when year is missing (MOVIES ONLY)
		// Only calculate if year is not already stored to avoid recalculating every time
		if expectedYear == 0 && entry.ContentType == "movie" {
			// Filter to only records with InfoHash
			recordsWithInfoHash := make([]appmodel.CachedStreamRecord, 0, len(records))
			for _, record := range records {
				if record.Torrent != nil && record.Torrent.InfoHash != "" {
					recordsWithInfoHash = append(recordsWithInfoHash, record)
				}
			}

			if len(recordsWithInfoHash) > 0 {
				consensusYear := FindYearConsensusFromRecords(recordsWithInfoHash)
				if consensusYear > 0 {
					log.Infof("Cache Optimization: Year consensus %d for '%s' (%s)", consensusYear, entry.Title, entry.IMDBID)
					expectedYear = consensusYear
					records = FilterRecordsByYear(records, consensusYear)
				}
			}
		} else if expectedYear > 0 && entry.ContentType == "movie" {
			// Year already stored - use it for filtering without recalculating
			records = FilterRecordsByYear(records, expectedYear)
		}

		// Validate torrents against expected movie/show using shared validation
		validRecords := ValidateRecordsWithSmartMatching(records, entry.Title, entry.IMDBID, entry.ContentType, expectedYear)

		// Return filtered records, expected year, and any error
		return validRecords, expectedYear, nil
	}

	cleanedCount, totalTorrentsBefore, totalTorrentsAfter := cos.processCacheEntriesWithFilter("unrelated torrent cleanup", filterFunc)

	duration := time.Since(startTime)
	reduction := 0.0
	if totalTorrentsBefore > 0 {
		reduction = float64(totalTorrentsBefore-totalTorrentsAfter) / float64(totalTorrentsBefore) * 100
	}

	removed := totalTorrentsBefore - totalTorrentsAfter
	if removed > 0 {
		log.Infof("Cache Optimization: Unrelated torrent cleanup completed in %v - cleaned %d entries, removed %d torrents (%.1f%% reduction)",
			duration, cleanedCount, removed, reduction)
	} else {
		log.Infof("Cache Optimization: Unrelated torrent cleanup completed in %v - cleaned %d entries, no changes",
			duration, cleanedCount)
	}
}

// CleanupSingleWordTitleEntries removes incorrectly matched torrents for single-word titles (both movies and series)
// This specifically targets entries like "AIR" that may have matched longer titles like "Masters of the Air"
// or "(MAD)²" that may have matched "Mad Square"
func (cos *CacheOptimizationService) CleanupSingleWordTitleEntries() {
	log.Info("Cache Optimization: Starting cleanup of single-word title entries (movies and series)")

	if cos.database == nil {
		log.Error("Cache Optimization: Database unavailable for single-word title cleanup")
		return
	}

	startTime := time.Now()
	cleanedCount := 0
	deletedCount := 0
	totalTorrentsBefore := 0
	totalTorrentsAfter := 0

	// Get all series and movie entries from torrent cache (both can have single-word title issues)
	query := `SELECT cache_key, imdb_id, title, content_type, year, torrents, created_at FROM torrent_cache WHERE scope = 'global' AND content_type IN ('series', 'movie') ORDER BY created_at DESC`
	rows, err := cos.database.Query(query)
		if err != nil {
			log.Errorf("Cache Optimization: Failed to query entries: %v", err)
			return
		}
	defer rows.Close()

	var entriesToCheck []TorrentCacheEntry
	for rows.Next() {
		var entry TorrentCacheEntry
		err := rows.Scan(&entry.CacheKey, &entry.IMDBID, &entry.Title, &entry.ContentType, &entry.Year, &entry.Torrents, &entry.CreatedAt)
		if err != nil {
			log.Errorf("Cache Optimization: Failed to scan entry: %v", err)
			continue
		}

		// Check if title is a single word (after normalization)
		expectedTokens := NormalizeTokens(entry.Title)
		expectedNonYearTokens := make([]string, 0, len(expectedTokens))
		for _, token := range expectedTokens {
			if !IsYearToken(token) && len(token) > 2 {
				expectedNonYearTokens = append(expectedNonYearTokens, token)
			}
		}
		originalNonYearTokenCount := 0
		for _, token := range expectedTokens {
			if !IsYearToken(token) {
				originalNonYearTokenCount++
			}
		}

		// Only process single-word titles (1-2 words total)
		if len(expectedNonYearTokens) == 1 && originalNonYearTokenCount <= 2 {
			entriesToCheck = append(entriesToCheck, entry)
		}
	}

	log.Infof("Cache Optimization: Found %d single-word title entries (series and movies) to validate", len(entriesToCheck))

	for _, entry := range entriesToCheck {
		// Parse the cached torrents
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

		// Validate using ValidateRecordsWithSmartMatching (which now requires IMDB match for single-word titles)
		validRecords := ValidateRecordsWithSmartMatching(records, entry.Title, entry.IMDBID, entry.ContentType, entry.Year)

		if len(validRecords) != len(records) {
			cleanedCount++
			removedCount := len(records) - len(validRecords)

			// If all torrents were removed, delete the cache entry
			if len(validRecords) == 0 {
				if err := cos.database.ClearTorrentCache(entry.CacheKey); err != nil {
					log.Errorf("Cache Optimization: Failed to delete empty cache entry %s: %v", entry.CacheKey, err)
				} else {
					deletedCount++
					log.Infof("Cache Optimization: Deleted single-word title cache entry '%s' (%s) - all %d torrents were incorrectly matched",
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

				// Update the cache with cleaned data
				if err := cos.database.SetTorrentResultsWithYear(entry.CacheKey, entry.IMDBID, entry.Title, entry.ContentType, entry.Year, cleanedData); err != nil {
					log.Errorf("Cache Optimization: Failed to update cache for %s: %v", entry.CacheKey, err)
					continue
				}

				totalTorrentsAfter += len(validRecords)
				log.Infof("Cache Optimization: Cleaned single-word title '%s' (%s) - removed %d incorrectly matched torrents (kept %d with matching IMDB ID)",
					entry.Title, entry.IMDBID, removedCount, len(validRecords))
			}
		} else {
			totalTorrentsAfter += len(records)
		}
	}

	log.Infof("Cache Optimization: Single-word title cleanup complete - %d entries cleaned, %d entries deleted, %d→%d torrents (removed %d incorrectly matched) in %v",
		cleanedCount, deletedCount, totalTorrentsBefore, totalTorrentsAfter, totalTorrentsBefore-totalTorrentsAfter, time.Since(startTime))
}

// RefilterCachedEntries re-filters all cached entries using current user preferences
// This removes torrents that no longer meet criteria (e.g., dropped to 0 seeders, quality standards changed)
func (cos *CacheOptimizationService) RefilterCachedEntries() {
	log.Info("Cache Optimization: Starting re-filtering of cached entries with current user preferences")

	if cos.filteringPipeline == nil {
		log.Error("Cache Optimization: Filtering pipeline unavailable for re-filtering")
		return
	}

	startTime := time.Now()

	filterFunc := func(entry TorrentCacheEntry, records []appmodel.CachedStreamRecord) ([]appmodel.CachedStreamRecord, int, error) {
		// Build ContentID for filtering pipeline
		contentID := entry.IMDBID
		if entry.ContentType == "series" {
			// For series entries, try to extract season/episode from cache key
			// Format: series_tt1234567_season_episode or series_tt1234567_season
			parts := strings.Split(entry.CacheKey, "_")
			if len(parts) >= 3 {
				// Try to parse season/episode from cache key
				if season, err := strconv.Atoi(parts[2]); err == nil {
					if len(parts) >= 4 {
						if episode, err := strconv.Atoi(parts[3]); err == nil {
							contentID = fmt.Sprintf("%s:%d:%d", entry.IMDBID, season, episode)
						} else {
							contentID = fmt.Sprintf("%s:%d:0", entry.IMDBID, season)
						}
					} else {
						contentID = fmt.Sprintf("%s:%d:0", entry.IMDBID, season)
					}
				}
			}
		}

		// Apply filtering pipeline with current user preferences
		options := CacheOptimizationOptions()
		options.ContentID = contentID
		options.ContentType = entry.ContentType
		options.LogFiltering = false // Don't log for each entry to avoid spam
		options.ApplyUserFiltering = true // Apply seeders, quality, resolution filters
		options.ApplyFallback = false // Don't use fallback - if nothing passes filters, remove entry

		// Process through filtering pipeline
		filteredRecords, _ := cos.filteringPipeline.ProcessCachedStreamRecords(records, options)

		// Return filtered records, preserve existing year (0 means keep original), and no error
		return filteredRecords, 0, nil
	}

	cleanedCount, totalTorrentsBefore, totalTorrentsAfter := cos.processCacheEntriesWithFilter("re-filtering with user preferences", filterFunc)

	duration := time.Since(startTime)
	reduction := 0.0
	if totalTorrentsBefore > 0 {
		reduction = float64(totalTorrentsBefore-totalTorrentsAfter) / float64(totalTorrentsBefore) * 100
	}

	removed := totalTorrentsBefore - totalTorrentsAfter
	if removed > 0 {
		log.Infof("Cache Optimization: Re-filtering completed in %v - cleaned %d entries, removed %d torrents (%.1f%% reduction)",
			duration, cleanedCount, removed, reduction)
	} else {
		log.Infof("Cache Optimization: Re-filtering completed in %v - cleaned %d entries, no changes",
			duration, cleanedCount)
	}
}

// Note: validateTorrentsAgainstExpected has been replaced with ValidateRecordsWithSmartMatching()
// from torrent_validation.go for DRY compliance and consistency with precache validation

// Note: extractYearFromTitle has been moved to torrent_validation.go for DRY compliance
// Use ExtractYearFromTitle() from the shared module

// Note: getTorrentYear has been removed - year extraction is now handled by ValidateRecordsWithSmartMatching()
// which uses ExtractYearFromTitle() from torrent_validation.go

// Note: isYearMatch has been replaced - year matching is now handled by ValidateRecordsWithSmartMatching()

// Note: parseIMDBIDToUint has been moved to torrent_validation.go for DRY compliance
// Use ParseIMDBIDToUint() from the shared module

// Note: isTitleSimilar, calculateTitleSimilarity, tokenizeTitle, and isSeriesTitleInTorrent
// have been replaced with TitleMatchesTokens() from torrent_validation.go for DRY compliance.
// The shared validation function uses more sophisticated token-based matching with word order checking.

// cacheRecordAdapter adapts appmodel.CachedStreamRecord to StreamRecordForSorting
// NOTE: cacheRecordAdapter is defined in cache_service.go. Do not duplicate here.
