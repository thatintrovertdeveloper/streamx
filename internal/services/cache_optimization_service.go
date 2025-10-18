package services

import (
	"encoding/json"
	"fmt"
	"strconv"
	"strings"
	"time"

	"gitlab.com/dx616b/streamx/internal/config"
	"gitlab.com/dx616b/streamx/internal/database"
	log "gitlab.com/dx616b/streamx/internal/logging"
	appmodel "gitlab.com/dx616b/streamx/internal/model"
	"gitlab.com/dx616b/streamx/internal/utils"
)

// CacheOptimizationService handles cache optimization and cleanup
type CacheOptimizationService struct {
	database         *database.Database
	userConfig       *config.UserConfig
	filteringService *FilteringService
}

// NewCacheOptimizationService creates a new cache optimization service
func NewCacheOptimizationService(db *database.Database) *CacheOptimizationService {
	return &CacheOptimizationService{
		database:         db,
		userConfig:       config.DefaultUserConfig(),
		filteringService: NewFilteringService(),
	}
}

// SetUserConfig sets the user configuration for cache optimization
func (cos *CacheOptimizationService) SetUserConfig(userConfig *config.UserConfig) {
	if userConfig != nil {
		cos.userConfig = userConfig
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
	log.Info("Cache Optimization: Starting cache optimization")
	startTime := time.Now()

	// First, fix any corrupted IMDB IDs in the database
	log.Info("Cache Optimization: Step 1/3 - Fixing corrupted IMDB IDs")
	cos.FixCorruptedIMDBIDs()

	// Second, clean up ambiguous series-level entries
	log.Info("Cache Optimization: Step 2/3 - Cleaning up ambiguous series entries")
	cos.CleanupAmbiguousSeriesEntries()

	// Third, optimize torrent entries
	log.Info("Cache Optimization: Step 3/3 - Optimizing torrent quality")

	// Get all torrent cache entries
	entries, err := cos.getAllTorrentCacheEntries()
	if err != nil {
		log.Errorf("Cache Optimization: Failed to get torrent cache entries: %v", err)
		return
	}

	log.Debugf("Cache Optimization: Found %d torrent cache entries to optimize", len(entries))

	optimizedCount := 0
	totalTorrentsBefore := 0
	totalTorrentsAfter := 0

	for _, entry := range entries {
		// Migrate cache keys to canonical IMDB format when possible (e.g. numeric -> ttNNNNNNN)
		// This helps avoid misses when code expects tt-prefixed keys.
		normalized := normalizeIMDBIDLocal(entry.IMDBID)
		if normalized != "" && normalized != entry.IMDBID {
			// Try to create a new canonical cache key if it doesn't already exist
			if !strings.Contains(entry.CacheKey, normalized) {
				newKey := strings.Replace(entry.CacheKey, entry.IMDBID, normalized, 1)
				// Also handle numeric-only replacement
				idNo := strings.TrimPrefix(entry.IMDBID, "tt")
				newKey = strings.Replace(newKey, idNo, normalized, 1)

				if _, err := cos.database.GetTorrentResults(newKey); err != nil {
					// Not existing: migrate
					if errSet := cos.database.SetTorrentResults(newKey, normalized, entry.Title, entry.ContentType, entry.Torrents); errSet == nil {
						log.Infof("Cache Optimization: Migrated cache key %s -> %s", entry.CacheKey, newKey)
						// Remove old key
						if errClr := cos.database.ClearTorrentCache(entry.CacheKey); errClr != nil {
							log.Warnf("Cache Optimization: failed to clear old cache key %s: %v", entry.CacheKey, errClr)
						}
						// Continue with the migrated entry (use newKey as entry.CacheKey)
						entry.CacheKey = newKey
						entry.IMDBID = normalized
					} else {
						log.Warnf("Cache Optimization: failed to write migrated cache key %s: %v", newKey, errSet)
					}
				}
			}
		}

		beforeCount, afterCount, err := cos.optimizeEntry(entry)
		if err != nil {
			log.Errorf("Cache Optimization: Failed to optimize entry %s: %v", entry.CacheKey, err)
			continue
		}

		// Only count entries that were actually processed (beforeCount > 0)
		if beforeCount > 0 {
			totalTorrentsBefore += beforeCount
			totalTorrentsAfter += afterCount
			optimizedCount++
		}

		// Small delay to avoid overwhelming the database
		time.Sleep(100 * time.Millisecond)
	}

	duration := time.Since(startTime)
	reduction := 0.0
	if totalTorrentsBefore > 0 {
		reduction = float64(totalTorrentsBefore-totalTorrentsAfter) / float64(totalTorrentsBefore) * 100
	}
	log.Infof("Cache Optimization: Completed in %v - optimized %d entries, reduced torrents from %d to %d (%.1f%% reduction)",
		duration, optimizedCount, totalTorrentsBefore, totalTorrentsAfter, reduction)
}

// TorrentCacheEntry represents a torrent cache entry from the database
type TorrentCacheEntry struct {
	CacheKey    string
	IMDBID      string
	Title       string
	ContentType string
	Torrents    []byte
	CreatedAt   time.Time
}

// getAllTorrentCacheEntries retrieves all torrent cache entries from the database
func (cos *CacheOptimizationService) getAllTorrentCacheEntries() ([]TorrentCacheEntry, error) {
	query := `SELECT cache_key, imdb_id, title, content_type, torrents, created_at FROM torrent_cache WHERE scope = 'global' ORDER BY created_at DESC`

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
		err := rows.Scan(&entry.CacheKey, &entry.IMDBID, &entry.Title, &entry.ContentType, &entry.Torrents, &entry.CreatedAt)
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

	// Apply user-defined filtering first (same as on-demand searches and pre-caching)
	defaultUserConfig := config.DefaultUserConfig()
	defaultUserData := &DefaultUserDataAdapter{defaultUserConfig}
	excludeFilter := cos.filteringService.CreateExcludeFilter(defaultUserData)

	filteredEntries := make([]appmodel.CachedStreamRecord, 0, len(entries))
	for _, e := range entries {
		// Adapt to FilterRecord interface
		adapter := &cacheRecordAdapter{&e}
		if !excludeFilter(adapter) {
			// Also drop explicit zero-seeder torrents
			if e.Torrent != nil && int(e.Torrent.Seeders) > 0 {
				filteredEntries = append(filteredEntries, e)
			}
		}
	}

	// If no entries pass filtering, delete the cache entry
	if len(filteredEntries) == 0 {
		if err := cos.database.ClearTorrentCache(entry.CacheKey); err != nil {
			log.Errorf("Cache Optimization: failed to delete empty cache row %s: %v", entry.CacheKey, err)
		} else {
			log.Infof("Cache Optimization: deleted empty cache row %s (all records excluded by user filtering)", entry.CacheKey)
		}
		return beforeCount, 0, nil
	}

	entries = filteredEntries
	log.Debugf("Cache Optimization: User filtering reduced %d → %d entries for %s", beforeCount, len(entries), entry.CacheKey)

	// Use user's PruneTopN setting (default 5) for consistent behavior
	entryTopN := cos.userConfig.PruneTopN
	if entryTopN <= 0 {
		entryTopN = 5 // Fallback to default
	}
	entryMinScore := cos.userConfig.MinScore
	entryMinSeeders := cos.userConfig.CacheMinSeeders

	// Check for per-entry overrides in metadata
	pruneKey := fmt.Sprintf("prune_cfg_%s", entry.CacheKey)
	if md, err := cos.database.GetMetadata(pruneKey); err == nil {
		var m map[string]interface{}
		if err := json.Unmarshal(md, &m); err == nil {
			if v, ok := m["pruneTopN"]; ok {
				switch t := v.(type) {
				case float64:
					if int(t) > 0 {
						entryTopN = int(t)
					}
				case string:
					if n, err := strconv.Atoi(t); err == nil && n > 0 {
						entryTopN = n
					}
				}
			}
			if v, ok := m["minScore"]; ok {
				switch t := v.(type) {
				case float64:
					entryMinScore = t
				case string:
					if f, err := strconv.ParseFloat(t, 64); err == nil {
						entryMinScore = f
					}
				}
			}
			if v, ok := m["minSeeders"]; ok {
				switch t := v.(type) {
				case float64:
					entryMinSeeders = int(t)
				case string:
					if n, err := strconv.Atoi(t); err == nil {
						entryMinSeeders = n
					}
				}
			}
		}
	}

	if entryTopN <= 0 {
		entryTopN = cos.userConfig.PruneTopN
	}

	// Adapt and sort using user's preferred method
	typed := make([]utils.StreamRecordForSorting, 0, len(entries))
	for i := range entries {
		typed = append(typed, &cacheRecordAdapter{&entries[i]})
	}

	// Sort based on user's preferred method
	var sorted []utils.StreamRecordForSorting
	switch cos.userConfig.SortMethod {
	case "size":
		sorted = sortBySize(typed)
	case "seeders":
		sorted = sortBySeeders(typed)
	case "resolution":
		sorted = sortByResolution(typed)
	case "date":
		sorted = sortByDate(typed)
	default: // "quality" or any other value
		sorted = utils.SortByQualityScore(typed)
	}

	// Build pruned list applying gating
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

	// If pruned empty, delete row
	if len(pruned) == 0 {
		if err := cos.database.ClearTorrentCache(entry.CacheKey); err != nil {
			log.Errorf("Cache Optimization: failed to delete empty cache row %s: %v", entry.CacheKey, err)
		} else {
			log.Debugf("Cache Optimization: deleted empty cache row %s", entry.CacheKey)
		}
		return beforeCount, 0, nil
	}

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

// normalizeIMDBIDLocal ensures an imdb id has 'tt' prefix and proper padding
func normalizeIMDBIDLocal(id string) string {
	if id == "" {
		return ""
	}
	id = strings.TrimSpace(id)
	if id == "0" || id == "tt0" {
		return ""
	}
	if strings.HasPrefix(id, "tt") {
		idPart := strings.TrimPrefix(id, "tt")
		if len(idPart) < 7 {
			idPart = strings.Repeat("0", 7-len(idPart)) + idPart
		}
		return "tt" + idPart
	}
	// numeric only
	if len(id) < 7 {
		id = strings.Repeat("0", 7-len(id)) + id
	}
	return "tt" + id
}

// ManualOptimizeCache triggers manual cache optimization
func (cos *CacheOptimizationService) ManualOptimizeCache() {
	log.Debug("Cache Optimization: Manual cache optimization triggered")
	cos.OptimizeCache()

	// Also run unrelated torrent cleanup
	log.Debug("Cache Optimization: Running unrelated torrent cleanup")
	cos.CleanupUnrelatedTorrents()

	// Perform WAL checkpoint for major optimization operation
	if err := utils.CheckpointWAL(); err != nil {
		log.Warnf("Cache optimization: WAL checkpoint failed: %v", err)
	} else {
		log.Info("Cache optimization: WAL checkpoint completed successfully")
	}
}

// FixCorruptedIMDBIDs fixes IMDB IDs that have cache key format (tt0108778:1:7) instead of just IMDB ID
func (cos *CacheOptimizationService) FixCorruptedIMDBIDs() {
	log.Debug("Cache Optimization: Fixing corrupted IMDB IDs")

	if cos.database == nil {
		log.Error("Cache Optimization: Database unavailable for IMDB ID fix")
		return
	}

	// Find all entries with corrupted IMDB IDs (containing colons)
	query := `
		SELECT cache_key, imdb_id, title
		FROM torrent_cache 
		WHERE imdb_id LIKE '%:%'
		  AND scope = 'global'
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
		// Extract the actual IMDB ID (everything before the first colon)
		parts := strings.Split(entry.IMDBID, ":")
		correctIMDBID := parts[0]

		// Update the database
		updateQuery := `UPDATE torrent_cache SET imdb_id = ? WHERE cache_key = ? AND scope = 'global'`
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

	fs := NewFilteringService()

	for rows.Next() {
		stats["scanned_entries"]++

		var cacheKey, imdbID, title, contentType string
		if err := rows.Scan(&cacheKey, &imdbID, &title, &contentType); err != nil {
			log.Errorf("Cache optimization: Failed to scan entry: %v", err)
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

			// Check if the IMDB ID contains letters or other invalid characters
			if fs.IsUnfixableIMDBID(extractedIMDBID) {
				// Delete the entire cache entry as it's unfixable
				deleteQuery := `DELETE FROM torrent_cache WHERE cache_key = ? AND scope = 'global'`
				_, err := cos.database.Exec(deleteQuery, cacheKey)
				if err != nil {
					log.Errorf("Cache optimization: Failed to delete unfixable cache entry %s: %v", cacheKey, err)
					stats["failed_fixes"]++
					continue
				}

				log.Infof("Cache optimization: Deleted unfixable cache entry %s (malformed IMDB ID: %s)", title, extractedIMDBID)
				stats["deleted_entries"]++
			} else {
				// Attempt to fix the malformed IMDB ID (only for fixable cases)
				fixedIMDBID, err := fs.FixMalformedIMDBID(extractedIMDBID)
				if err != nil {
					log.Errorf("Cache optimization: Cannot fix malformed IMDB ID %s for %s: %v", extractedIMDBID, title, err)
					stats["failed_fixes"]++
					continue
				}

				// Update the database with the fixed IMDB ID
				updateQuery := `UPDATE torrent_cache SET imdb_id = ? WHERE cache_key = ? AND scope = 'global'`
				_, err = cos.database.Exec(updateQuery, fixedIMDBID, cacheKey)
				if err != nil {
					log.Errorf("Cache optimization: Failed to update IMDB ID for %s: %v", cacheKey, err)
					stats["failed_fixes"]++
					continue
				}

				log.Infof("Cache optimization: Fixed malformed IMDB ID for %s: %s -> %s", title, extractedIMDBID, fixedIMDBID)
				stats["fixed_entries"]++
			}
		}
	}

	log.Infof("Cache optimization: Malformed IMDB ID cleanup completed - scanned: %d, found: %d, fixed: %d, deleted: %d, failed: %d",
		stats["scanned_entries"], stats["malformed_found"], stats["fixed_entries"], stats["deleted_entries"], stats["failed_fixes"])

	return stats
}

// CleanupAmbiguousSeriesEntries removes series-level entries (series:imdbID) when episode-specific entries exist
func (cos *CacheOptimizationService) CleanupAmbiguousSeriesEntries() {
	log.Debug("Cache Optimization: Cleaning up ambiguous series-level entries")

	if cos.database == nil {
		log.Error("Cache Optimization: Database unavailable for cleanup")
		return
	}

	// Find all series-level entries without season/episode (cache_key pattern: series:ttXXXXXXX with only 2 parts)
	query := `
		SELECT cache_key, imdb_id, title
		FROM torrent_cache
		WHERE content_type = 'series'
		  AND dimension = 'series'
		  AND scope = 'global'
		  AND cache_key NOT LIKE 'series:%:%:%'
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
			WHERE imdb_id = ? 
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
		// Parse the cached torrents
		var records []appmodel.CachedStreamRecord
		if err := json.Unmarshal(entry.Torrents, &records); err != nil {
			log.Debugf("Cache Optimization: Failed to parse torrents for %s: %v", entry.CacheKey, err)
			continue
		}

		if len(records) == 0 {
			continue
		}

		totalTorrentsBefore += len(records)

		// Validate torrents against expected movie/show
		validRecords := cos.validateTorrentsAgainstExpected(records, entry.Title, entry.IMDBID, entry.ContentType)

		if len(validRecords) != len(records) {
			// Some torrents were filtered out, update the cache
			cleanedCount++
			totalTorrentsAfter += len(validRecords)

			// Serialize the cleaned records
			cleanedData, err := json.Marshal(validRecords)
			if err != nil {
				log.Errorf("Cache Optimization: Failed to serialize cleaned torrents for %s: %v", entry.CacheKey, err)
				continue
			}

			// Update the cache with cleaned data
			if err := cos.database.SetTorrentResults(entry.CacheKey, entry.IMDBID, entry.Title, entry.ContentType, cleanedData); err != nil {
				log.Errorf("Cache Optimization: Failed to update cache for %s: %v", entry.CacheKey, err)
				continue
			}

			removedCount := len(records) - len(validRecords)
			log.Debugf("Cache Optimization: Cleaned %s - removed %d unrelated torrents (kept %d)",
				entry.Title, removedCount, len(validRecords))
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
func (cos *CacheOptimizationService) validateTorrentsAgainstExpected(records []appmodel.CachedStreamRecord, expectedTitle, expectedIMDBID, contentType string) []appmodel.CachedStreamRecord {
	validRecords := make([]appmodel.CachedStreamRecord, 0, len(records))

	for _, record := range records {
		if record.Torrent == nil {
			continue
		}

		// Check IMDB ID match (highest priority)
		if record.Torrent.Imdb != 0 && expectedIMDBID != "" {
			expectedIMDBInt := cos.parseIMDBIDToUint(expectedIMDBID)
			if expectedIMDBInt != 0 && record.Torrent.Imdb == expectedIMDBInt {
				validRecords = append(validRecords, record)
				continue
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

// Sorting functions for different user preferences

// sortBySize sorts records by file size (largest first)
func sortBySize(records []utils.StreamRecordForSorting) []utils.StreamRecordForSorting {
	sorted := make([]utils.StreamRecordForSorting, len(records))
	copy(sorted, records)

	// Simple bubble sort by size (largest first)
	for i := 0; i < len(sorted); i++ {
		for j := i + 1; j < len(sorted); j++ {
			size1 := int64(sorted[i].GetTorrent().Size)
			size2 := int64(sorted[j].GetTorrent().Size)
			if size1 < size2 {
				sorted[i], sorted[j] = sorted[j], sorted[i]
			}
		}
	}
	return sorted
}

// sortBySeeders sorts records by seeder count (highest first)
func sortBySeeders(records []utils.StreamRecordForSorting) []utils.StreamRecordForSorting {
	sorted := make([]utils.StreamRecordForSorting, len(records))
	copy(sorted, records)

	// Simple bubble sort by seeders (highest first)
	for i := 0; i < len(sorted); i++ {
		for j := i + 1; j < len(sorted); j++ {
			seeders1 := sorted[i].GetTorrent().Seeders
			seeders2 := sorted[j].GetTorrent().Seeders
			if seeders1 < seeders2 {
				sorted[i], sorted[j] = sorted[j], sorted[i]
			}
		}
	}
	return sorted
}

// sortByResolution sorts records by resolution (highest first)
func sortByResolution(records []utils.StreamRecordForSorting) []utils.StreamRecordForSorting {
	sorted := make([]utils.StreamRecordForSorting, len(records))
	copy(sorted, records)

	// Simple bubble sort by resolution (highest first)
	for i := 0; i < len(sorted); i++ {
		for j := i + 1; j < len(sorted); j++ {
			res1 := sorted[i].GetTitleInfo().Resolution
			res2 := sorted[j].GetTitleInfo().Resolution
			if res1 < res2 {
				sorted[i], sorted[j] = sorted[j], sorted[i]
			}
		}
	}
	return sorted
}

// sortByDate sorts records by date (newest first)
func sortByDate(records []utils.StreamRecordForSorting) []utils.StreamRecordForSorting {
	sorted := make([]utils.StreamRecordForSorting, len(records))
	copy(sorted, records)

	// Simple bubble sort by date (newest first)
	// Note: Using IndexerId as a proxy for date since PublishDate is not available
	for i := 0; i < len(sorted); i++ {
		for j := i + 1; j < len(sorted); j++ {
			// Use IndexerId as a simple ordering mechanism
			id1 := sorted[i].GetTorrent().IndexerId
			id2 := sorted[j].GetTorrent().IndexerId
			if id1 < id2 {
				sorted[i], sorted[j] = sorted[j], sorted[i]
			}
		}
	}
	return sorted
}

// cacheRecordAdapter adapts appmodel.CachedStreamRecord to StreamRecordForSorting
// NOTE: cacheRecordAdapter is defined in cache_service.go. Do not duplicate here.
