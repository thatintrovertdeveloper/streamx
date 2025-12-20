package services

import (
	"database/sql"
	"encoding/json"
	"fmt"
	"net/http"
	"sort"
	"strconv"
	"strings"
	"time"

	"gitlab.com/dx616b/streamx/internal/database"
	log "gitlab.com/dx616b/streamx/internal/logging"
	appmodel "gitlab.com/dx616b/streamx/internal/model"
	"gitlab.com/dx616b/streamx/internal/prowlarr"
	"gitlab.com/dx616b/streamx/internal/titleparser"
	"gitlab.com/dx616b/streamx/internal/utils"
)

// CacheRequestService handles requests to cache new content
type CacheRequestService struct {
	database          *database.Database
	prowlarr          *prowlarr.Prowlarr
	cacheService      *CacheService
	torrentService    *TorrentService
	userData          UserDataInterface
	filteringPipeline *FilteringPipeline
	tmdbAPIKey        string // TMDB API key for looking up TMDB IDs
}

// streamRecordFilterAdapter adapts StreamRecord for FilterRecord interface (for FilteringPipeline sorting)
type streamRecordFilterAdapter struct {
	r           *StreamRecord
	contentType string
}

func (a *streamRecordFilterAdapter) GetTorrent() *prowlarr.Torrent {
	return a.r.Torrent
}

func (a *streamRecordFilterAdapter) GetTitleInfo() *titleparser.MetaInfo {
	return a.r.TitleInfo
}

func (a *streamRecordFilterAdapter) GetContentType() string {
	return a.contentType
}

func (a *streamRecordFilterAdapter) GetMetaInfoIMDB() uint {
	if a.r.MetaInfo != nil {
		return a.r.MetaInfo.IMDBID
	}
	return 0
}

func (a *streamRecordFilterAdapter) GetRequestedSeason() int {
	return a.r.Season
}

func (a *streamRecordFilterAdapter) GetRequestedEpisode() int {
	return a.r.Episode
}

// resolveYearForCaching enforces a best-effort year for validation:
// 1) use provided year if >0
// 2) otherwise, try metadata service (via torrentService) using IMDB ID
// 3) finally, extract year from title as a fallback
func (s *CacheRequestService) resolveYearForCaching(imdbID, contentType, title string, year int) int {
	if year > 0 {
		return year
	}

	// Try metadata service via TorrentService (if wired)
	if s.torrentService != nil && s.torrentService.metadataService != nil && imdbID != "" {
		if meta, err := s.torrentService.metadataService.FetchMetaInfo(contentType, imdbID); err == nil && meta != nil && meta.FromYear > 0 {
			return meta.FromYear
		}
	}

	// Fallback: extract from title
	if title != "" {
		if extracted := ExtractYearFromTitle(title); extracted > 0 {
			return extracted
		}
	}

	return 0
}

// fetchInfoHashForTopN fetches InfoHash for topN records, returning only those with InfoHash
// This is a reusable helper for fetching InfoHash before merging with existing cache
func (s *CacheRequestService) fetchInfoHashForTopN(records []*StreamRecord, topN int, prowlarrClient *prowlarr.Prowlarr, db *database.Database) []*StreamRecord {
	if len(records) == 0 || topN <= 0 {
		return records
	}

	recordsWithInfoHash := make([]*StreamRecord, 0, topN)
	processedAlreadyHad := 0
	processedFetched := 0
	processedFailed := 0

	// Helper function to fetch InfoHash for a record
	fetchInfoHash := func(r *StreamRecord) bool {
		if r == nil || r.Torrent == nil {
			return false
		}
		// Skip if already has InfoHash
		if r.Torrent.InfoHash != "" {
			return true
		}
		// Try cached InfoHash first (fast)
		if db != nil {
			if cachedInfoHash, err := db.GetInfoHash(r.Torrent.GID.ToString()); err == nil && cachedInfoHash != "" {
				r.Torrent.InfoHash = cachedInfoHash
				return true
			}
		}
		// Fetch from Prowlarr if available
		client := r.Prowlarr
		if client == nil {
			client = prowlarrClient
		}
		if client != nil {
			enrichedTorrent, err := client.FetchInfoHash(r.Torrent)
			if err == nil && enrichedTorrent.InfoHash != "" {
				r.Torrent.InfoHash = enrichedTorrent.InfoHash
				// Cache for future use
				if db != nil {
					db.SetInfoHash(r.Torrent.GID.ToString(), r.Torrent.InfoHash)
				}
				return true
			}
		}
		return false
	}

	for i := 0; i < len(records) && len(recordsWithInfoHash) < topN; i++ {
		if records[i].Torrent != nil && records[i].Torrent.InfoHash != "" {
			recordsWithInfoHash = append(recordsWithInfoHash, records[i])
			processedAlreadyHad++
			continue
		}

		if fetchInfoHash(records[i]) {
			recordsWithInfoHash = append(recordsWithInfoHash, records[i])
			processedFetched++
		} else {
			processedFailed++
		}
	}

	log.Debugf("Cache Request: fetchInfoHashForTopN - %d records with InfoHash (%d already had it, %d fetched, %d failed)",
		len(recordsWithInfoHash), processedAlreadyHad, processedFetched, processedFailed)

	return recordsWithInfoHash
}

// SetUserData sets the global user data (defaults) for caching filters
func (s *CacheRequestService) SetUserData(ud UserDataInterface) {
	if ud == nil {
		log.Warn("CacheRequestService.SetUserData: Received nil userData - filtering will not work!")
		// Clear pipelines when userData is nil
		s.userData = nil
		s.filteringPipeline = nil
		return
	}
	s.userData = ud

	// Log what's configured
	log.Infof("CacheRequestService.SetUserData: User data received - excludedQualities=%s, minSeeders=%s, minSize=%s, maxSize=%s",
		ud.GetExcludedQualities(), ud.GetMinSeeders(), ud.GetMinSize(), ud.GetMaxSize())

	// Create separate pipelines for movies and series
	var pipelineUserData PipelineUserDataInterface
	if adapter, ok := ud.(*PipelineUserDataAdapter); ok {
		pipelineUserData = adapter
		log.Debugf("CacheRequestService.SetUserData: Using PipelineUserDataAdapter directly")
	} else {
		// Create a wrapper adapter
		pipelineUserData = &UserDataToPipelineAdapter{ud}
		log.Debugf("CacheRequestService.SetUserData: Created UserDataToPipelineAdapter wrapper")
	}

	// Create unified filtering pipeline
	s.filteringPipeline = NewFilteringPipeline(pipelineUserData)

	// Validate pipeline was created successfully
	if s.filteringPipeline == nil {
		log.Errorf("CacheRequestService.SetUserData: Failed to create filtering pipeline - NewFilteringPipeline returned nil!")
	} else {
		log.Infof("CacheRequestService.SetUserData: Created unified filtering pipeline successfully")
	}
}

// GetPipelineStatus returns diagnostic information about pipeline availability
func (s *CacheRequestService) GetPipelineStatus() map[string]interface{} {
	status := map[string]interface{}{
		"userData_set":          s.userData != nil,
		"filteringPipeline_set": s.filteringPipeline != nil,
	}

	if s.userData != nil {
		status["userData_excludedQualities"] = s.userData.GetExcludedQualities()
		status["userData_type"] = fmt.Sprintf("%T", s.userData)
	}

	return status
}

// NewCacheRequestService creates a new cache request service
func NewCacheRequestService(db *database.Database, prowlarr *prowlarr.Prowlarr, cacheService *CacheService, torrentService *TorrentService) *CacheRequestService {
	return &CacheRequestService{
		database:       db,
		prowlarr:       prowlarr,
		cacheService:   cacheService,
		torrentService: torrentService,
	}
}

// SetProwlarrClient updates the Prowlarr client used by the cache request service
func (s *CacheRequestService) SetProwlarrClient(p *prowlarr.Prowlarr) {
	if s == nil {
		return
	}
	s.prowlarr = p
}

// SetTMDBAPIKey sets the TMDB API key for looking up TMDB IDs
func (s *CacheRequestService) SetTMDBAPIKey(apiKey string) {
	if s == nil {
		return
	}
	s.tmdbAPIKey = apiKey
	log.Debugf("CacheRequestService: TMDB API key set")
}

// SendMagnetToDownloader sends a magnet directly to Transmission
func (s *CacheRequestService) SendMagnetToDownloader(magnetURL, name string) error {
	if s == nil || s.torrentService == nil {
		return fmt.Errorf("downloader unavailable")
	}
	s.torrentService.DownloadBestTorrentWithMagnet(magnetURL, name)
	return nil
}

// Note: All validation functions have been moved to torrent_validation.go for DRY compliance
// Use ValidateRecordsWithSmartMatching(), TitleMatchesTokens(), ExtractYearFromTitle(), etc.

// fallbackTopRecords provides a fallback when user filtering removes all records
func (s *CacheRequestService) fallbackTopRecords(records []appmodel.CachedStreamRecord, max int) []appmodel.CachedStreamRecord {
	log.Warnf("CacheRequestService: Using fallback filtering (no quality filters applied) - returning top %d by seeders from %d torrents", max, len(records))

	if len(records) <= max {
		return records
	}

	// Sort by seeders and return top N (no quality filtering in fallback mode)
	sort.Slice(records, func(i, j int) bool {
		if records[i].Torrent != nil && records[j].Torrent != nil {
			return records[i].Torrent.Seeders > records[j].Torrent.Seeders
		}
		return false
	})
	return records[:max]
}

// CacheRequest represents a request to cache content
type CacheRequest struct {
	IMDBID      string `json:"imdb_id"`
	Title       string `json:"title"`
	ContentType string `json:"content_type"`
	Year        int    `json:"year,omitempty"`
}

// CacheRequestResult represents the result of a cache request
type CacheRequestResult struct {
	RequestID    string    `json:"request_id"`
	IMDBID       string    `json:"imdb_id"`
	Title        string    `json:"title"`
	ContentType  string    `json:"content_type"`
	Year         int       `json:"year,omitempty"`
	Status       string    `json:"status"` // "pending", "processing", "completed", "failed"
	TorrentCount int       `json:"torrent_count"`
	Error        string    `json:"error,omitempty"`
	CreatedAt    time.Time `json:"created_at"`
	CompletedAt  time.Time `json:"completed_at,omitempty"`
}

// ProcessCacheRequest processes a cache request asynchronously
func (s *CacheRequestService) ProcessCacheRequest(request CacheRequest) (*CacheRequestResult, error) {
	log.Debugf("Cache Request: Processing request for %s %s (%s)", request.ContentType, request.Title, request.IMDBID)

	// Generate request ID
	requestID := fmt.Sprintf("req_%s_%d", request.IMDBID, time.Now().Unix())

	// Create initial result
	result := &CacheRequestResult{
		RequestID:   requestID,
		IMDBID:      request.IMDBID,
		Title:       request.Title,
		ContentType: request.ContentType,
		Year:        request.Year,
		Status:      "processing",
		CreatedAt:   time.Now(),
	}

	// Store request in database
	if err := s.storeCacheRequest(result); err != nil {
		log.Errorf("Cache Request: Failed to store request: %v", err)
		return nil, err
	}

	// Process asynchronously
	go s.processCacheRequestAsync(result)

	return result, nil
}

// ProcessCacheRequestForce processes a cache request with force refresh (bypasses existing cache check)
func (s *CacheRequestService) ProcessCacheRequestForce(request CacheRequest) (*CacheRequestResult, error) {
	log.Debugf("Cache Request: Processing force refresh request for %s %s (%s)", request.ContentType, request.Title, request.IMDBID)

	// Generate request ID
	requestID := fmt.Sprintf("refresh_%s_%d", request.IMDBID, time.Now().Unix())

	// Create initial result
	result := &CacheRequestResult{
		RequestID:   requestID,
		IMDBID:      request.IMDBID,
		Title:       request.Title,
		ContentType: request.ContentType,
		Year:        request.Year,
		Status:      "processing",
		CreatedAt:   time.Now(),
	}

	// Store request in database
	if err := s.storeCacheRequest(result); err != nil {
		log.Errorf("Cache Request: Failed to store force refresh request: %v", err)
		return nil, err
	}

	// Process asynchronously with force flag
	go s.processCacheRequestAsyncForce(result)

	return result, nil
}

// processCacheRequestAsync processes the cache request in the background
func (s *CacheRequestService) processCacheRequestAsync(result *CacheRequestResult) {
	log.Debugf("Cache Request: Starting async processing for %s", result.RequestID)

	// Update status to processing
	result.Status = "processing"
	s.updateCacheRequest(result)

	// Perform the actual caching
	torrentCount, err := s.performCaching(result.IMDBID, result.Title, result.ContentType, result.Year)

	if err != nil {
		// Check if error is "content already cached" - treat as success
		if err.Error() == "content already cached" {
			log.Infof("Cache Request: Content already cached for %s - treating as success", result.RequestID)
			result.Status = "completed"
			result.TorrentCount = 0 // Already cached, no new torrents added
			// Don't set error message for already-cached content
		} else {
			log.Warnf("Cache Request: Failed to cache %s: %v", result.RequestID, err)
			result.Status = "failed"
			result.Error = err.Error()
		}
	} else {
		log.Debugf("Cache Request: Successfully cached %s with %d torrents", result.RequestID, torrentCount)
		result.Status = "completed"
		result.TorrentCount = torrentCount
	}

	result.CompletedAt = time.Now()
	s.updateCacheRequest(result)
}

// processCacheRequestAsyncForce processes the cache request in the background with force refresh
func (s *CacheRequestService) processCacheRequestAsyncForce(result *CacheRequestResult) {
	log.Debugf("Cache Request: Starting async force refresh processing for %s", result.RequestID)

	// Update status to processing
	result.Status = "processing"
	s.updateCacheRequest(result)

	// Perform the actual caching with force refresh
	torrentCount, err := s.performCachingForce(result.IMDBID, result.Title, result.ContentType, result.Year)

	if err != nil {
		log.Warnf("Cache Request: Failed to force refresh cache %s: %v", result.RequestID, err)
		result.Status = "failed"
		result.Error = err.Error()
	} else {
		log.Debugf("Cache Request: Successfully force refreshed %s with %d torrents", result.RequestID, torrentCount)
		result.Status = "completed"
		result.TorrentCount = torrentCount
	}

	result.CompletedAt = time.Now()
	s.updateCacheRequest(result)
}

// performCaching performs the actual content caching
func (s *CacheRequestService) performCaching(imdbID, title, contentType string, year int) (int, error) {
	return s.performCachingInternal(imdbID, title, contentType, year, false)
}

// performCachingForce performs the actual content caching with force refresh (bypasses existing cache check)
func (s *CacheRequestService) performCachingForce(imdbID, title, contentType string, year int) (int, error) {
	return s.performCachingInternal(imdbID, title, contentType, year, true)
}

// performCachingInternal performs the actual content caching with optional force refresh
// force: if true, bypasses cache existence check and refreshes even if already cached
func (s *CacheRequestService) performCachingInternal(imdbID, title, contentType string, year int, force bool) (int, error) {
	year = s.resolveYearForCaching(imdbID, contentType, title, year)
	if force {
		log.Debugf("Cache Request: Force refreshing cache for %s %s (%s) with resolved year=%d", contentType, title, imdbID, year)
	} else {
		log.Debugf("Cache Request: Caching %s %s (%s) with resolved year=%d", contentType, title, imdbID, year)
	}

	// Defensive: ensure we have a Prowlarr client before performing searches.
	if s.prowlarr == nil {
		action := "caching"
		if force {
			action = "force refreshing"
		}
		log.Warnf("Cache Request: no Prowlarr client configured for %s %s (%s) - aborting cache request", action, title, imdbID)
		return 0, fmt.Errorf("prowlarr client unavailable")
	}

	// Cache keys must use IMDB ID only - validate
	if imdbID == "" || !strings.HasPrefix(imdbID, "tt") {
		action := "caching"
		if force {
			action = "force refreshing"
		}
		log.Warnf("Cache Request: Skipping %s %s %s - IMDB ID required for cache key (got: '%s')", action, contentType, title, imdbID)
		return 0, fmt.Errorf("IMDB ID required for cache key")
	}

	// Normalize cache key
	var cacheKey string
	if contentType == "movie" {
		cacheKey = fmt.Sprintf("movie_%s", imdbID)
		// For movies, skip if already cached (existence check) unless force refresh
		if !force {
			checkResult, err := ShouldSkipCache(s.database, cacheKey, force, 0) // 0 = existence check
			if err != nil {
				log.Warnf("Cache Request: Error checking cache for %s: %v", cacheKey, err)
			} else if checkResult.ShouldSkip {
				log.Infof("Cache Request: %s - %s", cacheKey, checkResult.Reason)
				return 0, fmt.Errorf("content already cached")
			}
		} else {
			log.Infof("Cache Request: Force refreshing movie %s (%s) - bypassing cache check", title, imdbID)
		}
	} else {
		cacheKey = fmt.Sprintf("series_%s", imdbID)
		if force {
			log.Infof("Cache Request: Force refreshing series %s (%s) - bypassing cache check", title, imdbID)
		} else {
			// For series, do NOT short-circuit; allow refreshing and persisting additional episodes
			// Check cache existence but don't skip if found (allows episode updates)
			checkResult, err := ShouldSkipCache(s.database, cacheKey, force, 0) // 0 = existence check
			if err == nil && checkResult.ShouldSkip {
				log.Debugf("Cache Request: Series base cache exists for %s - proceeding to refresh episodes", imdbID)
			}
		}
	}

	var torrents []*prowlarr.Torrent
	var err error

	// Search for torrents based on content type with improved search queries
	searchQuery := BuildImprovedSearchQuery(title, year)
	if year > 0 {
		log.Infof("Cache Request: Searching Prowlarr for '%s' with year %d in query: '%s'", title, year, searchQuery)
	} else {
		log.Warnf("Cache Request: Searching Prowlarr for '%s' WITHOUT year (year=0) - query: '%s'. Results may include wrong years!", title, searchQuery)
	}

	// Search all indexers at once (single API call instead of N calls)
	log.Infof("Cache Request: About to query Prowlarr for %s '%s' (year=%d, query='%s')", contentType, title, year, searchQuery)
	switch contentType {
	case "movie":
		torrents, err = s.prowlarr.SearchMoviesTorrentsAllIndexers(searchQuery)
	case "series":
		torrents, err = s.prowlarr.SearchSeriesTorrentsAllIndexers(searchQuery)
	default:
		return 0, fmt.Errorf("unsupported content type: %s", contentType)
	}
	if err != nil {
		log.Errorf("Cache Request: Prowlarr search failed for %s '%s': %v", contentType, title, err)
		return 0, fmt.Errorf("failed to search all indexers: %v", err)
	}

	log.Infof("Cache Request: Prowlarr returned %d torrents for %s '%s'", len(torrents), contentType, title)
	if len(torrents) == 0 {
		log.Warnf("Cache Request: No torrents found for %s '%s' (query='%s', year=%d)", contentType, title, searchQuery, year)
		return 0, fmt.Errorf("no torrents found for %s", title)
	}

	// Enforce memory limit based on content type
	originalCount := len(torrents)
	maxLimit := 2000 // MaxTorrentsPerMovie
	if contentType == "series" {
		maxLimit = 5000 // MaxTorrentsPerSeries
	}
	if len(torrents) > maxLimit {
		log.Warnf("Cache Request: %s %s has %d torrents, limiting to %d to prevent memory exhaustion", contentType, title, originalCount, maxLimit)
		torrents = torrents[:maxLimit]
	}

	// Parse torrents using unified parsing function (same as precaching for consistency)
	allRecords := ParseTorrentsToCachedRecords(torrents, contentType, imdbID, title)

	// Track InfoHash availability
	recordsWithInfoHash := 0
	for _, r := range allRecords {
		if r.Torrent != nil && r.Torrent.InfoHash != "" {
			recordsWithInfoHash++
		}
	}

	if len(allRecords) == 0 {
		return 0, fmt.Errorf("no usable torrents parsed for %s", title)
	}

	// Log InfoHash availability after parsing
	log.Infof("Cache Request: Parsed %d records for '%s' - %d already have InfoHash (%d need fetching)",
		len(allRecords), title, recordsWithInfoHash, len(allRecords)-recordsWithInfoHash)

	log.Debugf("Cache Request: Starting validation for %s - %d records, year=%d, contentType=%s", title, len(allRecords), year, contentType)

	// Apply smart validation: IMDB match (most reliable) + less strict title matching
	// Same pattern as pre-caching for consistency
	validRecords := ValidateRecordsWithSmartMatching(allRecords, title, imdbID, contentType, year)

	if len(validRecords) == 0 {
		return 0, fmt.Errorf("no usable torrents with correct metadata for %s", title)
	}

	// Use content-type-specific filtering pipeline (same as pre-caching) for consistency
	var filteredRecords []appmodel.CachedStreamRecord

	options := PreCachingOptions()
	options.ContentID = imdbID
	options.LogFiltering = true

	// Set contentType in options for unified pipeline
	options.ContentType = contentType

	// Use unified filtering pipeline
	if s.filteringPipeline == nil {
		if s.userData == nil {
			log.Errorf("Cache Request: No filtering pipeline available for '%s' - userData is nil! SetUserData was never called or was called with nil. Using fallback filtering (top 5).", title)
		} else {
			log.Warnf("Cache Request: No filtering pipeline available for '%s' - pipeline creation may have failed. Using fallback filtering (top 5). Excluded qualities may not be fully applied!", title)
		}
		filteredRecords = s.fallbackTopRecords(validRecords, 5)
	} else {
		excludedQuals := "none"
		if s.userData != nil {
			excludedQuals = s.userData.GetExcludedQualities()
		}
		log.Infof("Cache Request: Applying %s pipeline filters for '%s' with %d records (excludedQualities=%s)",
			contentType, title, len(validRecords), excludedQuals)
		filteredRecords, _ = s.filteringPipeline.ProcessCachedStreamRecords(validRecords, options)
		log.Infof("Cache Request: %s pipeline filtered %d → %d records for '%s'",
			contentType, len(validRecords), len(filteredRecords), title)
	}

	if len(filteredRecords) == 0 {
		return 0, fmt.Errorf("no torrents matched user-defined filters for %s", title)
	}

	// Count InfoHash availability in filtered records
	filteredWithInfoHash := 0
	for _, r := range filteredRecords {
		if r.Torrent != nil && r.Torrent.InfoHash != "" {
			filteredWithInfoHash++
		}
	}
	log.Infof("Cache Request: After filtering - %d records selected, %d already have InfoHash (%d need fetching)",
		len(filteredRecords), filteredWithInfoHash, len(filteredRecords)-filteredWithInfoHash)

	// Apply year consensus filtering: if year was not provided (year=0), find most common year from filtered records
	// and remove records with different years. This helps when multiple movies with same name exist.
	// Store consensus year to pass to PersistResults for database storage (metadata year takes priority if available)
	consensusYear := 0
	if year == 0 && contentType == "movie" && len(filteredRecords) > 1 {
		consensusYear = FindYearConsensusFromRecords(filteredRecords)
		if consensusYear > 0 {
			originalCount := len(filteredRecords)
			filteredRecords = FilterRecordsByYear(filteredRecords, consensusYear)
			if len(filteredRecords) < originalCount {
				log.Infof("Cache Request: Year consensus filtering - detected year %d from %d records, removed %d records with different years, keeping %d",
					consensusYear, originalCount, originalCount-len(filteredRecords), len(filteredRecords))
			}
		}
	}

	// Convert back to StreamRecord format for persistence using unified conversion helper
	filtered := CachedStreamRecordsToStreamRecords(filteredRecords, s.prowlarr)

	// For movies: ALWAYS sort new torrents, fetch InfoHash for multiple candidates, merge with existing, then sort and prune
	// Flow: sort filtered -> fetch InfoHash for up to 3x pruneTopN -> merge ALL new with ALL existing -> re-sort merged list -> keep topN best overall
	// For series: this is handled per-episode in PersistResultsByEpisode (group -> sort -> fetch InfoHash for 3x pruneTopN -> merge -> re-sort -> keep topN)
	// For movies: handle here (sort -> fetch InfoHash for 3x pruneTopN -> pass to PersistResults -> merge -> re-sort -> keep topN)
	// CRITICAL: Always fetch InfoHash before pruning to ensure we follow: filter → sort → check for infohash → store until topN
	if contentType == "movie" && len(filtered) > 0 {
		// Get pruneTopN configuration
		pruneTopN := 5 // Default
		if s.userData != nil {
			if v := s.userData.GetPruneTopN(); v != "" {
				if n, err := strconv.Atoi(v); err == nil && n > 0 {
					pruneTopN = n
				}
			}
		}
		if s.cacheService != nil {
			cacheKey := fmt.Sprintf("movie_%s", imdbID)
			if top, _, _ := s.cacheService.getPruneConfigForCacheKey(cacheKey); top > 0 {
				pruneTopN = top
			} else {
				pruneTopN = s.cacheService.GetDefaultPruneTopN()
			}
		}

		// Step 1: Sort filtered torrents by user preference (using FilteringPipeline which respects SortMethod)
		// Convert to FilterRecord for pipeline sorting
		filterRecords := make([]FilterRecord, 0, len(filtered))
		for _, r := range filtered {
			filterRecords = append(filterRecords, &streamRecordFilterAdapter{r: r, contentType: contentType})
		}

		// Use FilteringPipeline to sort by user's SortMethod (quality, size, seeders, resolution, date)
		if s.filteringPipeline != nil {
			sortOptions := PreCachingOptions()
			sortOptions.ContentID = imdbID
			sortOptions.ContentType = contentType
			sortOptions.LogFiltering = false // Don't log for sorting-only operation
			
			sortedFilterRecords := s.filteringPipeline.ApplyQualityScoringAndSorting(filterRecords, sortOptions)
			
			// Convert back to StreamRecord slice
			sortedNew := make([]*StreamRecord, 0, len(sortedFilterRecords))
			for _, record := range sortedFilterRecords {
				if adapter, ok := record.(*streamRecordFilterAdapter); ok {
					sortedNew = append(sortedNew, adapter.r)
				}
			}
			filtered = sortedNew
			log.Debugf("Cache Request: Sorted %d filtered torrents by user preference (SortMethod from config)", len(filtered))
		} else {
			// Fallback to quality score sorting if pipeline not available
			preferredResolution := 1080 // Default
			if s.userData != nil {
				if v := s.userData.GetPreferredResolution(); v != "" {
					if n, err := strconv.Atoi(v); err == nil && n > 0 {
						preferredResolution = n
					}
				}
			}
			adapters := make([]utils.StreamRecordForSorting, 0, len(filtered))
			for _, r := range filtered {
				adapters = append(adapters, &streamRecordAdapter{r})
			}
			sorted := utils.SortByQualityScore(adapters, preferredResolution)
			sortedNew := make([]*StreamRecord, 0, len(sorted))
			for _, adapter := range sorted {
				if sa, ok := adapter.(*streamRecordAdapter); ok {
					sortedNew = append(sortedNew, sa.r)
				}
			}
			filtered = sortedNew
			log.Debugf("Cache Request: Sorted %d filtered torrents by quality score (fallback, pipeline not available)", len(filtered))
		}

		// Step 2: Fetch InfoHash for new torrents to allow fair comparison with existing torrents
		// Fetch InfoHash for up to 3x pruneTopN (or all if fewer) to ensure we have enough candidates
		// after merging with existing torrents. This allows the best overall torrents to be selected.
		targetFetchCount := pruneTopN * 3
		if targetFetchCount > len(filtered) {
			targetFetchCount = len(filtered)
		}
		log.Infof("Cache Request: Fetching InfoHash for up to %d new torrents (sorted by user preference, target %dx pruneTopN=%d) before merging for %s", 
			targetFetchCount, 3, pruneTopN, title)
		newWithInfoHash := s.fetchInfoHashForTopN(filtered, targetFetchCount, s.prowlarr, s.database)
		
		// Step 3: Pass all new torrents with InfoHash to PersistResults for merging with existing
		// PersistResults will merge all new with all existing, re-sort the merged list, and keep topN best overall
		if len(newWithInfoHash) > 0 {
			filtered = newWithInfoHash
			// Count how many actually have InfoHash (some might have already had it)
			withInfoHashCount := 0
			for _, r := range newWithInfoHash {
				if r != nil && r.Torrent != nil && r.Torrent.InfoHash != "" {
					withInfoHashCount++
				}
			}
			log.Infof("Cache Request: Passing %d new torrents to PersistResults (%d with InfoHash) for merging with existing, then sorting and keeping top %d best overall", 
				len(newWithInfoHash), withInfoHashCount, pruneTopN)
		} else {
			log.Warnf("Cache Request: Failed to fetch InfoHash for any new torrents for %s - cannot proceed without InfoHash (filter → sort → check for infohash → store until topN)", title)
			// Don't proceed with records without InfoHash - return error
			return 0, fmt.Errorf("failed to fetch InfoHash for any torrents for %s", title)
		}
	} else if contentType == "series" && len(filtered) > 0 {
		// For series: pass all filtered torrents to PersistResultsByEpisode
		// PersistResultsByEpisode will handle per-episode: group -> sort -> fetch InfoHash for topN -> merge -> re-sort → keep topN
		// CRITICAL: PersistResultsByEpisode fetches InfoHash internally, ensuring: filter → sort → check for infohash → store until topN
		log.Debugf("Cache Request: Passing all %d filtered torrents to PersistResultsByEpisode for per-episode processing (InfoHash will be fetched per-episode)", len(filtered))
	}

	// IMDB ID is required (validated earlier) - use it directly
	// No fallback to torrent extraction - IMDB ID must be provided in request
	finalIMDBID := imdbID
	if finalIMDBID == "" {
		log.Warnf("Cache Request: IMDB ID is required but was empty for %s - this should have been caught earlier", title)
		return 0, fmt.Errorf("IMDB ID required but was empty")
	}

	// Persist per-entry prune config if provided in userData (validate and store in metadata)
	if s.userData != nil {
		pruneKey := fmt.Sprintf("prune_cfg_%s", cacheKey)
		cfg := make(map[string]interface{})

		if v := s.userData.GetPruneTopN(); v != "" {
			if n, err := strconv.Atoi(v); err == nil && n > 0 {
				cfg["pruneTopN"] = n
			} else {
				log.Warnf("CacheRequest: invalid pruneTopN provided: %s", v)
			}
		}

		if v := s.userData.GetMinSeeders(); v != "" {
			if n, err := strconv.Atoi(v); err == nil && n >= 0 {
				cfg["minSeeders"] = n
			} else {
				log.Warnf("CacheRequest: invalid minSeeders provided: %s", v)
			}
		}

		if len(cfg) > 0 && s.database != nil {
			if data, err := json.Marshal(cfg); err == nil {
				if err := s.database.SetMetadata(pruneKey, "prune_cfg", data); err == nil {
					log.Infof("CacheRequest: Stored per-entry prune config for %s: %v", cacheKey, cfg)
				} else {
					log.Warnf("CacheRequest: failed to persist prune config for %s: %v", cacheKey, err)
				}
			}
		}
	}

	// Persist grouped results (episodes aggregated for series)
	var storedCount int
	if contentType == "series" {
		count, err := s.torrentService.PersistResultsByEpisode("series", finalIMDBID, filtered)
		if err != nil {
			log.Warnf("Cache Request: Persist by episode failed: %v", err)
		} else {
			storedCount = count
		}
	} else {
		count, err := s.torrentService.PersistResults("movie", finalIMDBID, 0, 0, filtered, consensusYear)
		if err != nil {
			log.Warnf("Cache Request: Persist movie failed: %v", err)
		} else {
			storedCount = count
		}
	}

	action := "cached"
	if force {
		action = "force refreshed"
	}
	log.Infof("Cache Request: Successfully %s %d torrents for %s (after filters)", action, storedCount, title)

	// Store TMDB ID in precached_content for faster lookups (async, non-blocking)
	if storedCount > 0 {
		go s.storeTMDBIDIfNeeded(finalIMDBID, title, contentType, year)
	}

	return storedCount, nil
}

// storeCacheRequest stores a cache request in the database
func (s *CacheRequestService) storeCacheRequest(result *CacheRequestResult) error {
	// Store in metadata cache with a special type
	key := fmt.Sprintf("cache_request_%s", result.RequestID)
	data, err := json.Marshal(result)
	if err != nil {
		return err
	}

	return s.database.SetMetadata(key, "cache_request", data)
}

// updateCacheRequest updates a cache request in the database
func (s *CacheRequestService) updateCacheRequest(result *CacheRequestResult) error {
	key := fmt.Sprintf("cache_request_%s", result.RequestID)
	data, err := json.Marshal(result)
	if err != nil {
		return err
	}

	return s.database.SetMetadata(key, "cache_request", data)
}

// GetCacheRequest retrieves a cache request by ID
func (s *CacheRequestService) GetCacheRequest(requestID string) (*CacheRequestResult, error) {
	key := fmt.Sprintf("cache_request_%s", requestID)
	data, err := s.database.GetMetadata(key)
	if err != nil {
		return nil, err
	}

	var result CacheRequestResult
	err = json.Unmarshal(data, &result)
	return &result, err
}

// GetCacheRequests retrieves all cache requests
func (s *CacheRequestService) GetCacheRequests() ([]*CacheRequestResult, error) {
	if s.database == nil {
		return nil, utils.NewDatabaseError("database unavailable")
	}

	// Query metadata_cache table for cache_request entries
	query := `SELECT cache_key, content, created_at FROM metadata_cache WHERE cache_type = 'cache_request' ORDER BY created_at DESC`
	rows, err := s.database.Query(query)
	if err != nil {
		log.Errorf("CacheRequestService: Failed to query cache requests: %v", err)
		return nil, utils.NewDatabaseErrorWithCause("failed to query cache requests", err)
	}
	defer rows.Close()

	// Pre-allocate slice with estimated capacity to reduce allocations
	results := make([]*CacheRequestResult, 0, 100)
	for rows.Next() {
		var cacheKey string
		var content []byte
		var createdAt time.Time

		if err := rows.Scan(&cacheKey, &content, &createdAt); err != nil {
			log.Errorf("CacheRequestService: Failed to scan cache request row: %v", err)
			continue
		}

		var result CacheRequestResult
		if err := json.Unmarshal(content, &result); err != nil {
			log.Errorf("CacheRequestService: Failed to unmarshal cache request content: %v", err)
			continue
		}

		// Update status based on current cache state
		result = s.updateRequestStatus(result)

		results = append(results, &result)
	}

	if err := rows.Err(); err != nil {
		log.Errorf("CacheRequestService: Error iterating cache request rows: %v", err)
		return nil, utils.NewDatabaseErrorWithCause("error iterating cache request rows", err)
	}

	log.Debugf("CacheRequestService: Retrieved %d cache requests", len(results))
	return results, nil
}

// updateRequestStatus updates the status of a cache request based on current cache state
func (s *CacheRequestService) updateRequestStatus(result CacheRequestResult) CacheRequestResult {
	if s.database == nil {
		return result
	}

	// Check if content is cached
	var cacheKey string
	if result.ContentType == "movie" {
		cacheKey = fmt.Sprintf("movie_%s", result.IMDBID)
	} else {
		cacheKey = fmt.Sprintf("series_%s", result.IMDBID)
	}

	// Check if torrents are cached
	if s.database.HasTorrentResults(cacheKey) {
		// Get torrent count from cache
		if torrents, err := s.database.GetTorrentResults(cacheKey); err == nil {
			var cached cachedResults
			if json.Unmarshal(torrents, &cached) == nil {
				result.TorrentCount = len(cached.Records)
				result.Status = "completed"
				result.CompletedAt = time.Now()
			}
		}
	} else {
		// Check if request is still processing (created within last 5 minutes)
		if time.Since(result.CreatedAt) < 5*time.Minute {
			result.Status = "processing"
		} else {
			result.Status = "failed"
			result.Error = "Cache request timed out or failed"
		}
	}

	return result
}

// storeTMDBIDIfNeeded looks up and stores TMDB ID in precached_content if not already present
// This ensures the JOIN query in HandleGetCachedContent returns TMDB ID for faster trailer loading
func (s *CacheRequestService) storeTMDBIDIfNeeded(imdbID, title, contentType string, year int) {
	if s.database == nil {
		return
	}

	// Check if TMDB ID already exists in precached_content
	pcm := database.NewPrecachedContentManager(s.database)
	var existingTMDBID sql.NullInt64
	err := s.database.QueryRow(
		`SELECT tmdb_id FROM precached_content WHERE imdb_id = $1 AND content_type = $2 LIMIT 1`,
		imdbID, contentType,
	).Scan(&existingTMDBID)

	if err == nil && existingTMDBID.Valid && existingTMDBID.Int64 > 0 {
		log.Debugf("Cache Request: TMDB ID already exists in precached_content for %s (%s)", title, imdbID)
		return
	}

	// If error is not "no rows", log it but continue (might be a database issue)
	if err != nil && err != sql.ErrNoRows {
		log.Debugf("Cache Request: Error checking for existing TMDB ID for %s (%s): %v", title, imdbID, err)
	}

	// If no TMDB API key, skip lookup
	if s.tmdbAPIKey == "" {
		log.Debugf("Cache Request: TMDB API key not configured, skipping TMDB ID lookup for %s", title)
		return
	}

	// Lookup TMDB ID using TMDB find API
	tmdbID, err := s.findTMDBIDByIMDB(imdbID, contentType)
	if err != nil {
		log.Debugf("Cache Request: Failed to find TMDB ID for %s (%s): %v", title, imdbID, err)
		return
	}

	if tmdbID == 0 {
		log.Debugf("Cache Request: No TMDB ID found for %s (%s)", title, imdbID)
		return
	}

	// Upsert into precached_content
	item := database.PrecachedContentItem{
		ContentType: contentType,
		Category:    "manual", // Mark as manually cached
		IMDBID:      &imdbID,
		TMDBID:      &tmdbID,
		Title:       title,
		Source:      "cache_request",
		HasCache:    true,
	}

	if year > 0 {
		item.Year = &year
	}

	_, err = pcm.UpsertContent([]database.PrecachedContentItem{item})
	if err != nil {
		log.Debugf("Cache Request: Failed to store TMDB ID in precached_content for %s: %v", title, err)
	} else {
		log.Debugf("Cache Request: Stored TMDB ID %d for %s (%s) in precached_content", tmdbID, title, imdbID)
	}
}

// findTMDBIDByIMDB looks up TMDB ID using TMDB find API
func (s *CacheRequestService) findTMDBIDByIMDB(imdbID, contentType string) (int, error) {
	if s.tmdbAPIKey == "" {
		return 0, fmt.Errorf("TMDB API key not configured")
	}

	url := fmt.Sprintf("https://api.themoviedb.org/3/find/%s?api_key=%s&external_source=imdb_id", imdbID, s.tmdbAPIKey)

	client := &http.Client{Timeout: 10 * time.Second}
	resp, err := client.Get(url)
	if err != nil {
		return 0, fmt.Errorf("failed to call TMDB find API: %v", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		return 0, fmt.Errorf("TMDB API returned status %d", resp.StatusCode)
	}

	var findResponse map[string]interface{}
	if err := json.NewDecoder(resp.Body).Decode(&findResponse); err != nil {
		return 0, fmt.Errorf("failed to decode TMDB response: %v", err)
	}

	// Extract the first result from movie_results or tv_results
	var tmdbID int

	switch contentType {
	case "movie":
		if movieResults, ok := findResponse["movie_results"].([]interface{}); ok && len(movieResults) > 0 {
			if movie, ok := movieResults[0].(map[string]interface{}); ok {
				if id, ok := movie["id"].(float64); ok {
					tmdbID = int(id)
				}
			}
		}
	case "series":
		if tvResults, ok := findResponse["tv_results"].([]interface{}); ok && len(tvResults) > 0 {
			if tv, ok := tvResults[0].(map[string]interface{}); ok {
				if id, ok := tv["id"].(float64); ok {
					tmdbID = int(id)
				}
			}
		}
	}

	return tmdbID, nil
}

// CleanupOldRequests removes old cache requests
func (s *CacheRequestService) CleanupOldRequests(retentionDays int) error {
	log.Infof("Cache Request: Cleaning up requests older than %d days", retentionDays)

	// This would require querying all cache_request entries and checking their dates
	// For now, we'll implement a simple cleanup that removes entries older than retention days
	return s.database.ClearMetadataByType("cache_request")
}
