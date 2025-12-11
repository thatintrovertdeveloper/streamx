package services

import (
	"fmt"
	"sync"

	log "gitlab.com/dx616b/streamx/internal/logging"
	appmodel "gitlab.com/dx616b/streamx/internal/model"
	"gitlab.com/dx616b/streamx/internal/prowlarr"
	"gitlab.com/dx616b/streamx/internal/titleparser"
)

// CacheChecker interface for unified cache checking
// This allows both existence and freshness checks using the same interface
type CacheChecker interface {
	GetTorrentResults(cacheKey string) ([]byte, error)
	GetTorrentCacheAge(cacheKey string) (float64, error)
}

// BuildImprovedSearchQuery creates a more precise search query including year (IMDB ID removed as it reduces results)
// This is a shared utility function used across multiple services to maintain consistency in search query formatting
func BuildImprovedSearchQuery(title string, year int) string {
	// Start with the original title
	query := title

	// Add year if available
	if year > 0 {
		query = fmt.Sprintf("%s %d", query, year)
	}

	// Note: IMDB ID removed from query as it reduces results on most indexers
	// Most indexers don't support IMDB ID search or handle it poorly

	return query
}

// ParseTorrentsToCachedRecords parses torrents and converts them to CachedStreamRecord format
// This unified function is used by both user requests and precaching to ensure consistent parsing
// It extracts season/episode information from parsed titles and creates properly structured records
func ParseTorrentsToCachedRecords(
	torrents []*prowlarr.Torrent,
	contentType, imdbID, title string,
) []appmodel.CachedStreamRecord {
	allRecords := make([]appmodel.CachedStreamRecord, 0, len(torrents))

	for _, torrent := range torrents {
		if torrent == nil {
			continue
		}

		// Parse torrent title using unified parser
		titleInfo := titleparser.Parse(torrent.Title)

		// Extract season/episode from parsed title info
		season := 0
		episode := 0
		if titleInfo != nil {
			season = titleInfo.FromSeason
			episode = titleInfo.Episode
		}

		// Parse IMDB ID to uint for MetaInfo
		imdbIDUint := ParseIMDBIDToUint(imdbID)

		// Create MetaInfo with provided title and IMDB ID
		metaInfo := &appmodel.MetaInfo{
			Name:   title,
			IMDBID: imdbIDUint,
			// FromYear and ToYear will be set from metadata if available
		}

		// Create CachedStreamRecord
		cachedRecord := appmodel.CachedStreamRecord{
			ContentType: contentType,
			ID:          imdbID,
			Season:      season,
			Episode:     episode,
			MetaInfo:    metaInfo,
			Torrent:     torrent,
			TitleInfo:   titleInfo,
		}

		allRecords = append(allRecords, cachedRecord)
	}

	return allRecords
}

// FetchInfoHashInParallel fetches InfoHash for records in parallel
// This unified function is used by both precaching flows to ensure consistent InfoHash fetching
// It separates records that already have InfoHash from those that need fetching,
// fetches missing InfoHash values in parallel with a concurrency limit,
// and returns only records that have InfoHash (original + fetched)
// maxRecords: if > 0, stops fetching when we have this many records with InfoHash
func FetchInfoHashInParallel(
	records []appmodel.CachedStreamRecord,
	prowlarrClient *prowlarr.Prowlarr,
	maxConcurrent int,
	maxRecords int, // New parameter: stop when we have this many records with InfoHash
) []appmodel.CachedStreamRecord {
	if len(records) == 0 {
		return records
	}

	if maxConcurrent <= 0 {
		maxConcurrent = 5 // Default concurrency limit
	}

	// Separate records that already have InfoHash from those that need fetching
	recordsWithInfoHash := make([]appmodel.CachedStreamRecord, 0, len(records))
	recordsToFetch := make([]*appmodel.CachedStreamRecord, 0, len(records))
	alreadyHadCount := 0

	for i := range records {
		if records[i].Torrent != nil && records[i].Torrent.InfoHash != "" {
			recordsWithInfoHash = append(recordsWithInfoHash, records[i])
			alreadyHadCount++
		} else {
			recordsToFetch = append(recordsToFetch, &records[i])
		}
	}

	// Check if we already have enough records with InfoHash
	if maxRecords > 0 && len(recordsWithInfoHash) >= maxRecords {
		log.Debugf("CachingHelpers: Already have %d records with InfoHash (target: %d), skipping fetch", len(recordsWithInfoHash), maxRecords)
		if len(recordsWithInfoHash) > maxRecords {
			return recordsWithInfoHash[:maxRecords]
		}
		return recordsWithInfoHash
	}

	// If no records need fetching, return early
	if len(recordsToFetch) == 0 {
		return recordsWithInfoHash
	}

	// If no Prowlarr client available, return only records that already have InfoHash
	if prowlarrClient == nil {
		log.Warnf("CachingHelpers: No Prowlarr client available for InfoHash fetching - returning %d records that already have InfoHash", len(recordsWithInfoHash))
		return recordsWithInfoHash
	}

	targetCount := maxRecords
	if targetCount <= 0 {
		targetCount = len(recordsToFetch) + len(recordsWithInfoHash) // Fetch all if no limit
	}

	log.Infof("CachingHelpers: Fetching InfoHash for up to %d records in parallel (max %d concurrent, %d already have InfoHash, target: %d total)",
		len(recordsToFetch), maxConcurrent, len(recordsWithInfoHash), targetCount)

	// Fetch InfoHash in parallel with concurrency limit and early stopping
	var wg sync.WaitGroup
	var mu sync.Mutex
	sem := make(chan struct{}, maxConcurrent)
	stopFetching := false

	for _, record := range recordsToFetch {
		// Check if we've reached the target before starting new fetch
		mu.Lock()
		if stopFetching || (maxRecords > 0 && len(recordsWithInfoHash) >= maxRecords) {
			mu.Unlock()
			break
		}
		mu.Unlock()

		wg.Add(1)
		go func(r *appmodel.CachedStreamRecord) {
			defer wg.Done()
			sem <- struct{}{}        // Acquire semaphore
			defer func() { <-sem }() // Release semaphore

			// Check again after acquiring semaphore (another goroutine might have reached target)
			mu.Lock()
			if stopFetching || (maxRecords > 0 && len(recordsWithInfoHash) >= maxRecords) {
				mu.Unlock()
				return
			}
			mu.Unlock()

			if r.Torrent == nil {
				return
			}

			enriched, err := prowlarrClient.FetchInfoHash(r.Torrent)
			if err == nil && enriched.InfoHash != "" {
				mu.Lock()
				// Check again before adding (another goroutine might have reached target)
				if !stopFetching && (maxRecords <= 0 || len(recordsWithInfoHash) < maxRecords) {
					r.Torrent.InfoHash = enriched.InfoHash
					r.Torrent.MagnetUri = enriched.MagnetUri
					recordsWithInfoHash = append(recordsWithInfoHash, *r)
					
					// Stop if we've reached target
					if maxRecords > 0 && len(recordsWithInfoHash) >= maxRecords {
						stopFetching = true
					}
				}
				mu.Unlock()
			}
		}(record)
	}

	wg.Wait()

	// Prune to maxRecords if we exceeded it
	if maxRecords > 0 && len(recordsWithInfoHash) > maxRecords {
		recordsWithInfoHash = recordsWithInfoHash[:maxRecords]
	}

	fetchedCount := len(recordsWithInfoHash) - alreadyHadCount
	log.Infof("CachingHelpers: InfoHash fetching completed - %d records have InfoHash (%d already had it, %d fetched successfully)",
		len(recordsWithInfoHash), alreadyHadCount, fetchedCount)

	return recordsWithInfoHash
}

// CacheCheckResult represents the result of a cache check operation
type CacheCheckResult struct {
	ShouldSkip bool    // Whether to skip caching (cache exists/fresh)
	Reason     string  // Reason for the decision (for logging)
	CacheAge   float64 // Cache age in hours (0 if not found or existence check)
}

// ShouldSkipCache checks if caching should be skipped based on cache existence or freshness
// This unified function supports both user requests (existence check) and precaching (freshness check)
//
// Parameters:
//   - checker: Interface providing cache checking methods
//   - cacheKey: The cache key to check
//   - force: If true, always proceed (skip cache check)
//   - freshnessHours: If > 0, use freshness check (skip if cache age < freshnessHours)
//     If 0 or negative, use existence check (skip if cache exists)
//
// Returns:
//   - CacheCheckResult: Contains whether to skip, reason, and cache age
//   - error: Any error during checking
func ShouldSkipCache(
	checker CacheChecker,
	cacheKey string,
	force bool,
	freshnessHours float64,
) (CacheCheckResult, error) {
	result := CacheCheckResult{
		ShouldSkip: false,
		Reason:     "",
		CacheAge:   0,
	}

	// If force refresh, always proceed
	if force {
		result.Reason = "force refresh requested"
		return result, nil
	}

	// If no checker available, proceed
	if checker == nil {
		result.Reason = "cache checker unavailable"
		return result, nil
	}

	// Freshness-based check (precache pattern)
	if freshnessHours > 0 {
		cacheAge, err := checker.GetTorrentCacheAge(cacheKey)
		if err != nil {
			// Cache doesn't exist - proceed
			result.Reason = "cache not found"
			return result, nil
		}

		result.CacheAge = cacheAge

		if cacheAge < freshnessHours {
			// Cache is fresh - skip
			days := cacheAge / 24
			result.ShouldSkip = true
			if days < 1 {
				result.Reason = fmt.Sprintf("cache is fresh (%.1f hours old)", cacheAge)
			} else {
				result.Reason = fmt.Sprintf("cache is fresh (%.1f days old)", days)
			}
			return result, nil
		}

		// Cache is stale - proceed
		days := cacheAge / 24
		result.Reason = fmt.Sprintf("cache is stale (%.1f days old, threshold: %.1f days)", days, freshnessHours/24)
		return result, nil
	}

	// Existence-based check (user request pattern)
	_, err := checker.GetTorrentResults(cacheKey)
	if err != nil {
		// Cache doesn't exist - proceed
		result.Reason = "cache not found"
		return result, nil
	}

	// Cache exists - skip
	result.ShouldSkip = true
	result.Reason = "cache already exists"
	return result, nil
}

// CachedStreamRecordToStreamRecord converts a CachedStreamRecord to a StreamRecord
// This unified function is used when converting cached records to runtime format for persistence
// The Prowlarr client is optional and can be set for InfoHash fetching during persistence
func CachedStreamRecordToStreamRecord(
	cached appmodel.CachedStreamRecord,
	prowlarrClient *prowlarr.Prowlarr,
) *StreamRecord {
	return &StreamRecord{
		ContentType:    cached.ContentType,
		ID:             cached.ID,
		Season:         cached.Season,
		Episode:        cached.Episode,
		BaseURL:        cached.BaseURL,
		RemoteAddress:  cached.RemoteAddress,
		MetaInfo:       cached.MetaInfo,
		TitleInfo:      cached.TitleInfo,
		Indexer:        cached.Indexer,
		Torrent:        cached.Torrent,
		SearchBySeason: cached.SearchBySeason,
		Prowlarr:       prowlarrClient,
		UserData:       nil, // UserData not available from cached record
	}
}

// CachedStreamRecordsToStreamRecords converts a slice of CachedStreamRecord to StreamRecord
// This unified function is used when converting cached records to runtime format for persistence
func CachedStreamRecordsToStreamRecords(
	cachedRecords []appmodel.CachedStreamRecord,
	prowlarrClient *prowlarr.Prowlarr,
) []*StreamRecord {
	streamRecords := make([]*StreamRecord, 0, len(cachedRecords))
	for _, cached := range cachedRecords {
		streamRecords = append(streamRecords, CachedStreamRecordToStreamRecord(cached, prowlarrClient))
	}
	return streamRecords
}
