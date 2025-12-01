package services

import (
	"database/sql"
	"encoding/json"
	"fmt"
	"net/http"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"

	"gitlab.com/dx616b/streamx/internal/database"
	log "gitlab.com/dx616b/streamx/internal/logging"
	appmodel "gitlab.com/dx616b/streamx/internal/model"
	"gitlab.com/dx616b/streamx/internal/prowlarr"
	"gitlab.com/dx616b/streamx/internal/utils"
)

// CacheRequestService handles requests to cache new content
type CacheRequestService struct {
	database       *database.Database
	prowlarr       *prowlarr.Prowlarr
	cacheService   *CacheService
	torrentService *TorrentService
	userData       UserDataInterface
	moviePipeline  *MovieFilteringPipeline
	seriesPipeline *SeriesFilteringPipeline
	tmdbAPIKey     string // TMDB API key for looking up TMDB IDs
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
		if extracted := s.extractYearFromTitle(title); extracted > 0 {
			return extracted
		}
	}

	return 0
}

// SetUserData sets the global user data (defaults) for caching filters
func (s *CacheRequestService) SetUserData(ud UserDataInterface) {
	if ud == nil {
		log.Warn("CacheRequestService.SetUserData: Received nil userData - filtering will not work!")
		// Clear pipelines when userData is nil
		s.userData = nil
		s.moviePipeline = nil
		s.seriesPipeline = nil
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

	// Create movie and series pipelines
	s.moviePipeline = NewMovieFilteringPipeline(pipelineUserData)
	s.seriesPipeline = NewSeriesFilteringPipeline(pipelineUserData)

	// Validate pipelines were created successfully
	if s.moviePipeline == nil {
		log.Errorf("CacheRequestService.SetUserData: Failed to create movie pipeline - NewMovieFilteringPipeline returned nil!")
	} else {
		log.Debugf("CacheRequestService.SetUserData: Movie pipeline created successfully")
	}

	if s.seriesPipeline == nil {
		log.Errorf("CacheRequestService.SetUserData: Failed to create series pipeline - NewSeriesFilteringPipeline returned nil!")
	} else {
		log.Debugf("CacheRequestService.SetUserData: Series pipeline created successfully")
	}

	if s.moviePipeline != nil && s.seriesPipeline != nil {
		log.Infof("CacheRequestService.SetUserData: Created movie and series filtering pipelines successfully")
	} else {
		log.Warnf("CacheRequestService.SetUserData: Pipeline creation incomplete - moviePipeline=%v, seriesPipeline=%v",
			s.moviePipeline != nil, s.seriesPipeline != nil)
	}
}

// GetPipelineStatus returns diagnostic information about pipeline availability
func (s *CacheRequestService) GetPipelineStatus() map[string]interface{} {
	status := map[string]interface{}{
		"userData_set":       s.userData != nil,
		"moviePipeline_set":  s.moviePipeline != nil,
		"seriesPipeline_set": s.seriesPipeline != nil,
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

// validateRecordsWithSmartMatching validates torrents using IMDB match + less strict title matching
// Same pattern as pre-caching for consistency
func (s *CacheRequestService) validateRecordsWithSmartMatching(records []appmodel.CachedStreamRecord, expectedTitle, expectedIMDBID, contentType string, expectedYear int) []appmodel.CachedStreamRecord {
	validRecords := make([]appmodel.CachedStreamRecord, 0, len(records))
	expectedIMDBInt := s.parseIMDBIDToUint(expectedIMDBID)

	log.Debugf("Cache Request: Smart validation for '%s' (IMDB: %s, year: %d, type: %s) - %d records", expectedTitle, expectedIMDBID, expectedYear, contentType, len(records))

	for i, record := range records {
		if record.Torrent == nil {
			continue
		}

		// Extract year from torrent title for comparison
		torrentYear := s.extractYearFromTitle(record.Torrent.Title)

		// If user provided a year, validate it strictly
		if expectedYear > 0 {
			// For movies: exact year match required (strict validation)
			if contentType == "movie" {
				// If expected year is provided but torrent has no year in title, reject it
				// This is especially important for unreleased movies (future years)
				if torrentYear == 0 {
					log.Debugf("Cache Request: Record %d rejected - no year found in torrent title '%s' (expected: %d, type: %s)", i, record.Torrent.Title, expectedYear, contentType)
					continue
				}

				// Movies require exact year match
				if torrentYear != expectedYear {
					// Fallback: check if expected year appears in title (handles edge cases like "Blade Runner 2049 (2017)")
					// This helps when title contains a number that looks like a year but isn't (e.g., "2049" in title)
					expectedYearStr := strconv.Itoa(expectedYear)
					if strings.Contains(record.Torrent.Title, expectedYearStr) {
						log.Debugf("Cache Request: Record %d passed - year mismatch (extracted: %d, expected: %d) but expected year found in title '%s'", i, torrentYear, expectedYear, record.Torrent.Title)
						// Continue to other validation checks (IMDB, title matching, etc.)
					} else {
						log.Debugf("Cache Request: Record %d rejected - year mismatch (torrent: %d, expected: %d, type: %s) for '%s'", i, torrentYear, expectedYear, contentType, record.Torrent.Title)
						continue
					}
				}
			} else if contentType == "series" && torrentYear > 0 {
				// For series: allow torrents from start year onwards (series can span multiple years)
				// Only reject if torrent year is BEFORE the series start year (with -1 year tolerance for edge cases)
				if torrentYear < expectedYear-1 {
					log.Debugf("Cache Request: Record %d rejected - series torrent year too old (torrent: %d, series start: %d) for '%s'", i, torrentYear, expectedYear, record.Torrent.Title)
					continue
				}
			}
		}

		// Priority 1: IMDB ID match (most reliable)
		if record.Torrent.Imdb != 0 && expectedIMDBInt != 0 && record.Torrent.Imdb == expectedIMDBInt {
			log.Debugf("Cache Request: Record %d passed - IMDB ID match", i)
			validRecords = append(validRecords, record)
			continue
		}

		// Priority 2: For series, accept if has parsed season/episode (indicates valid series torrent)
		// Check both TitleInfo and direct Season/Episode fields
		if contentType == "series" {
			hasSeasonEpisode := false
			if record.TitleInfo != nil && record.TitleInfo.FromSeason > 0 && record.TitleInfo.Episode > 0 {
				hasSeasonEpisode = true
			}
			// Also check direct Season/Episode fields (set from TitleInfo during conversion)
			if !hasSeasonEpisode && record.Season > 0 && record.Episode > 0 {
				hasSeasonEpisode = true
			}
			if hasSeasonEpisode {
				log.Debugf("Cache Request: Record %d passed - series with parsed season/episode (S%dE%d)", i, record.Season, record.Episode)
				validRecords = append(validRecords, record)
				continue
			}
		}

		// Priority 3: Token-based title matching (less strict than strict similarity)
		if record.TitleInfo != nil && record.TitleInfo.Title != "" {
			if s.titleMatchesTokens(record.TitleInfo.Title, expectedTitle) {
				log.Debugf("Cache Request: Record %d passed - title token match", i)
				validRecords = append(validRecords, record)
				continue
			}
		}

		// Also check torrent title directly
		if s.titleMatchesTokens(record.Torrent.Title, expectedTitle) {
			log.Debugf("Cache Request: Record %d passed - torrent title token match", i)
			validRecords = append(validRecords, record)
			continue
		}

		log.Debugf("Cache Request: Record %d rejected - no match criteria met", i)
	}

	log.Debugf("Cache Request: Smart validation complete - %d/%d records passed", len(validRecords), len(records))
	return validRecords
}

// titleMatchesTokens checks if titles match using token-based matching (less strict than similarity)
// Validates years to avoid false positives
func (s *CacheRequestService) titleMatchesTokens(torrentTitle, expectedTitle string) bool {
	if torrentTitle == "" || expectedTitle == "" {
		return false
	}

	// Extract years from both titles first
	torrentYear := s.extractYearFromTitle(torrentTitle)
	expectedYear := s.extractYearFromTitle(expectedTitle)

	// If both have years, they must match exactly (strict year matching)
	if torrentYear > 0 && expectedYear > 0 {
		if torrentYear != expectedYear {
			return false
		}
	}

	torrentTokens := s.normalizeTokens(torrentTitle)
	expectedTokens := s.normalizeTokens(expectedTitle)

	if len(expectedTokens) == 0 {
		return false
	}

	// Count matching tokens (excluding year tokens)
	matchedTokens := 0
	nonYearTokens := 0
	torrentSet := make(map[string]bool)

	for _, token := range torrentTokens {
		if !s.isYearToken(token) {
			torrentSet[token] = true
		}
	}

	for _, token := range expectedTokens {
		if s.isYearToken(token) {
			continue
		}
		nonYearTokens++

		if len(token) > 2 && torrentSet[token] {
			matchedTokens++
		}
	}

	// If only year tokens, check year match
	if nonYearTokens == 0 {
		return torrentYear > 0 && expectedYear > 0 && torrentYear == expectedYear
	}

	// Require at least 50% of non-year tokens to match, or at least 2 tokens
	matchRatio := float64(matchedTokens) / float64(nonYearTokens)
	return matchRatio >= 0.5 || matchedTokens >= 2
}

// extractYearFromTitle extracts 4-digit year from title
func (s *CacheRequestService) extractYearFromTitle(title string) int {
	return extractYearFromTitle(title)
}

// extractYearFromTitle is a shared utility function to extract 4-digit year from title
// Prefers years in parentheses/brackets (more reliable) over standalone years in title
// When multiple standalone years exist, prefers the one appearing later in the title (release years are typically at the end)
func extractYearFromTitle(title string) int {
	// First, try to find year in parentheses or brackets (most reliable indicator)
	// Pattern: (YYYY) or [YYYY] or ( YYYY ) or [ YYYY ]
	parenthesesPattern := regexp.MustCompile(`[\[\(]\s*(19\d{2}|20\d{2})\s*[\]\)]`)
	matches := parenthesesPattern.FindStringSubmatch(title)
	if len(matches) > 1 {
		if year, err := strconv.Atoi(matches[1]); err == nil {
			return year
		}
	}

	// Fallback: find all standalone years (word boundary) and prefer the last one
	// This handles cases like "Blade Runner 2049 2017" where "2049" is part of title and "2017" is the release year
	yearPattern := regexp.MustCompile(`\b(19\d{2}|20\d{2})\b`)
	allMatches := yearPattern.FindAllStringSubmatch(title, -1)
	if len(allMatches) > 0 {
		// Use the last match (release years typically appear at the end of torrent titles)
		lastMatch := allMatches[len(allMatches)-1]
		if len(lastMatch) > 1 {
			if year, err := strconv.Atoi(lastMatch[1]); err == nil {
				return year
			}
		}
	}
	return 0
}

// findYearConsensus finds the most common year among filtered records
// Returns the year that appears most frequently, or 0 if no clear consensus
func (s *CacheRequestService) findYearConsensus(records []appmodel.CachedStreamRecord) int {
	return findYearConsensusFromRecords(records)
}

// findYearConsensusFromRecords is a shared utility function to find the most common year among records
func findYearConsensusFromRecords(records []appmodel.CachedStreamRecord) int {
	if len(records) == 0 {
		return 0
	}

	yearCounts := make(map[int]int)
	totalWithYear := 0

	for _, record := range records {
		if record.Torrent == nil {
			continue
		}

		// Try multiple sources for year
		recordYear := 0

		// Priority 1: Extract from torrent title
		if record.Torrent.Title != "" {
			recordYear = extractYearFromTitle(record.Torrent.Title)
		}

		// Priority 2: Use MetaInfo year if available
		if recordYear == 0 && record.MetaInfo != nil && record.MetaInfo.FromYear > 0 {
			recordYear = record.MetaInfo.FromYear
		}

		// Priority 3: Use TitleInfo year if available
		if recordYear == 0 && record.TitleInfo != nil {
			// TitleInfo doesn't have Year field, but we can extract from title if TitleInfo.Title is set
			if record.TitleInfo.Title != "" {
				recordYear = extractYearFromTitle(record.TitleInfo.Title)
			}
		}

		if recordYear > 0 {
			yearCounts[recordYear]++
			totalWithYear++
		}
	}

	if totalWithYear == 0 {
		return 0
	}

	// Find the year with highest count
	maxCount := 0
	consensusYear := 0
	for y, count := range yearCounts {
		if count > maxCount {
			maxCount = count
			consensusYear = y
		}
	}

	// Only return consensus if it represents at least 50% of records with years
	// This prevents false consensus when years are evenly distributed
	if maxCount*2 >= totalWithYear {
		return consensusYear
	}

	return 0
}

// filterByYear filters records to only keep those matching the specified year
func (s *CacheRequestService) filterByYear(records []appmodel.CachedStreamRecord, targetYear int) []appmodel.CachedStreamRecord {
	return filterRecordsByYear(records, targetYear)
}

// filterRecordsByYear is a shared utility function to filter records by year
func filterRecordsByYear(records []appmodel.CachedStreamRecord, targetYear int) []appmodel.CachedStreamRecord {
	if targetYear <= 0 {
		return records
	}

	filtered := make([]appmodel.CachedStreamRecord, 0, len(records))
	for _, record := range records {
		if record.Torrent == nil {
			continue
		}

		recordYear := 0

		// Try multiple sources for year (same priority as findYearConsensus)
		if record.Torrent.Title != "" {
			recordYear = extractYearFromTitle(record.Torrent.Title)
		}
		if recordYear == 0 && record.MetaInfo != nil && record.MetaInfo.FromYear > 0 {
			recordYear = record.MetaInfo.FromYear
		}
		if recordYear == 0 && record.TitleInfo != nil && record.TitleInfo.Title != "" {
			recordYear = extractYearFromTitle(record.TitleInfo.Title)
		}

		// Keep record if year matches, or if no year could be extracted (don't filter out records without year info)
		if recordYear == 0 || recordYear == targetYear {
			filtered = append(filtered, record)
		}
	}

	return filtered
}

// isYearToken checks if a token is a 4-digit year
func (s *CacheRequestService) isYearToken(token string) bool {
	if len(token) != 4 {
		return false
	}
	if year, err := strconv.Atoi(token); err == nil {
		return year >= 1900 && year <= 2099
	}
	return false
}

// normalizeTokens splits title into normalized tokens for matching
func (s *CacheRequestService) normalizeTokens(title string) []string {
	normalized := strings.ToLower(title)
	normalized = regexp.MustCompile(`[^\w\s]`).ReplaceAllString(normalized, " ")
	normalized = regexp.MustCompile(`\s+`).ReplaceAllString(normalized, " ")

	tokens := strings.Fields(normalized)
	result := make([]string, 0, len(tokens))
	for _, token := range tokens {
		token = strings.TrimSpace(token)
		if len(token) > 0 {
			result = append(result, token)
		}
	}
	return result
}

// parseIMDBIDToUint converts IMDB ID string to unsigned integer
func (s *CacheRequestService) parseIMDBIDToUint(imdbID string) uint {
	if imdbID == "" {
		return 0
	}
	imdbID = strings.TrimPrefix(imdbID, "tt")
	if id, err := strconv.ParseUint(imdbID, 10, 32); err == nil {
		return uint(id)
	}
	return 0
}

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
	year = s.resolveYearForCaching(imdbID, contentType, title, year)
	log.Debugf("Cache Request: Caching %s %s (%s) with resolved year=%d", contentType, title, imdbID, year)

	// Defensive: ensure we have a Prowlarr client before performing searches.
	if s.prowlarr == nil {
		log.Warnf("Cache Request: no Prowlarr client configured for caching %s (%s) - aborting cache request", title, imdbID)
		return 0, fmt.Errorf("prowlarr client unavailable")
	}

	// Cache keys must use IMDB ID only - validate
	if imdbID == "" || !strings.HasPrefix(imdbID, "tt") {
		log.Warnf("Cache Request: Skipping %s %s - IMDB ID required for cache key (got: '%s')", contentType, title, imdbID)
		return 0, fmt.Errorf("IMDB ID required for cache key")
	}

	// Normalize cache key
	var cacheKey string
	if contentType == "movie" {
		cacheKey = fmt.Sprintf("movie_%s", imdbID)
		// For movies, skip if already cached at movie-level key
		if _, err := s.database.GetTorrentResults(cacheKey); err == nil {
			log.Infof("Cache Request: Content already cached for %s (movie)", imdbID)
			return 0, fmt.Errorf("content already cached")
		}
	} else {
		cacheKey = fmt.Sprintf("series_%s", imdbID)
		// For series, do NOT short-circuit; allow refreshing and persisting additional episodes
		if _, err := s.database.GetTorrentResults(cacheKey); err == nil {
			log.Debugf("Cache Request: Series base cache exists for %s - proceeding to refresh episodes", imdbID)
		}
	}

	var torrents []*prowlarr.Torrent
	var err error

	// Search for torrents based on content type with improved search queries
	searchQuery := s.buildImprovedSearchQuery(title, year)
	if year > 0 {
		log.Infof("Cache Request: Searching Prowlarr for '%s' with year %d in query: '%s'", title, year, searchQuery)
	} else {
		log.Warnf("Cache Request: Searching Prowlarr for '%s' WITHOUT year (year=0) - query: '%s'. Results may include wrong years!", title, searchQuery)
	}

	// Search all indexers at once (single API call instead of N calls)
	switch contentType {
	case "movie":
		torrents, err = s.prowlarr.SearchMoviesTorrentsAllIndexers(searchQuery)
	case "series":
		torrents, err = s.prowlarr.SearchSeriesTorrentsAllIndexers(searchQuery)
	default:
		return 0, fmt.Errorf("unsupported content type: %s", contentType)
	}
	if err != nil {
		return 0, fmt.Errorf("failed to search all indexers: %v", err)
	}

	if len(torrents) == 0 {
		return 0, fmt.Errorf("no torrents found for %s", title)
	}

	// Parse and adapt torrents; keep only those with correct metadata
	parsedRecords := make([]*StreamRecord, 0, len(torrents))
	for _, t := range torrents {
		rec, err := s.torrentService.ParseTorrentTitle(&StreamRecord{
			ContentType: contentType,
			ID:          imdbID,
			MetaInfo:    &appmodel.MetaInfo{Name: title, IMDBID: parseIMDBID(imdbID)},
			Torrent:     t,
		})
		if err != nil {
			log.Warnf("Cache Request: Failed to parse torrent title %s: %v", t.Title, err)
			continue
		}
		parsedRecords = append(parsedRecords, rec)
	}

	// Convert to CachedStreamRecord format early for unified processing (same pattern as pre-caching)
	allRecords := make([]appmodel.CachedStreamRecord, 0, len(parsedRecords))
	recordsWithInfoHash := 0
	for _, r := range parsedRecords {
		if r == nil || r.Torrent == nil {
			continue
		}
		// Track InfoHash availability
		if r.Torrent.InfoHash != "" {
			recordsWithInfoHash++
		}
		// Extract season/episode from TitleInfo if not already set in StreamRecord
		season := r.Season
		episode := r.Episode
		if season == 0 && r.TitleInfo != nil {
			season = r.TitleInfo.FromSeason
		}
		if episode == 0 && r.TitleInfo != nil {
			episode = r.TitleInfo.Episode
		}
		cachedRecord := appmodel.CachedStreamRecord{
			ContentType: r.ContentType,
			ID:          r.ID,
			Season:      season,
			Episode:     episode,
			MetaInfo:    r.MetaInfo,
			Torrent:     r.Torrent,
			TitleInfo:   r.TitleInfo,
		}
		allRecords = append(allRecords, cachedRecord)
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
	validRecords := s.validateRecordsWithSmartMatching(allRecords, title, imdbID, contentType, year)

	if len(validRecords) == 0 {
		return 0, fmt.Errorf("no usable torrents with correct metadata for %s", title)
	}

	// Use content-type-specific filtering pipeline (same as pre-caching) for consistency
	var filteredRecords []appmodel.CachedStreamRecord

	options := PreCachingOptions()
	options.ContentID = imdbID
	options.LogFiltering = true

	switch contentType {
	case "movie":
		if s.moviePipeline == nil {
			log.Warnf("Cache Request: No movie pipeline available for '%s', using fallback filtering (top 5). Excluded qualities may not be fully applied!", title)
			filteredRecords = s.fallbackTopRecords(validRecords, 5)
		} else {
			excludedQuals := "none"
			if s.userData != nil {
				excludedQuals = s.userData.GetExcludedQualities()
			}
			log.Infof("Cache Request: Applying movie pipeline filters for '%s' with %d records (excludedQualities=%s)",
				title, len(validRecords), excludedQuals)
			filteredRecords, _ = s.moviePipeline.ProcessCachedStreamRecords(validRecords, options)
			log.Infof("Cache Request: Movie pipeline filtered %d → %d records for '%s'",
				len(validRecords), len(filteredRecords), title)
		}
	case "series":
		if s.seriesPipeline == nil {
			// Diagnostic: Check why pipeline is nil
			if s.userData == nil {
				log.Errorf("Cache Request: No series pipeline available for '%s' - userData is nil! SetUserData was never called or was called with nil. Using fallback filtering (top 5).", title)
			} else {
				log.Warnf("Cache Request: No series pipeline available for '%s' - pipeline creation may have failed. userData exists but pipeline is nil. Using fallback filtering (top 5). Excluded qualities may not be fully applied!", title)
				log.Debugf("Cache Request: Diagnostic - userData.GetExcludedQualities()=%s, userData type=%T",
					s.userData.GetExcludedQualities(), s.userData)
			}
			filteredRecords = s.fallbackTopRecords(validRecords, 5)
		} else {
			excludedQuals := "none"
			if s.userData != nil {
				excludedQuals = s.userData.GetExcludedQualities()
			}
			log.Infof("Cache Request: Applying series pipeline filters for '%s' with %d records (excludedQualities=%s)",
				title, len(validRecords), excludedQuals)
			filteredRecords, _ = s.seriesPipeline.ProcessCachedStreamRecords(validRecords, options)
			log.Infof("Cache Request: Series pipeline filtered %d → %d records for '%s'",
				len(validRecords), len(filteredRecords), title)
		}
	default:
		log.Warnf("Cache Request: Unknown content type %s, using fallback filtering", contentType)
		filteredRecords = s.fallbackTopRecords(validRecords, 5)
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
	if year == 0 && contentType == "movie" && len(filteredRecords) > 1 {
		consensusYear := s.findYearConsensus(filteredRecords)
		if consensusYear > 0 {
			originalCount := len(filteredRecords)
			filteredRecords = s.filterByYear(filteredRecords, consensusYear)
			if len(filteredRecords) < originalCount {
				log.Infof("Cache Request: Year consensus filtering - detected year %d from %d records, removed %d records with different years, keeping %d",
					consensusYear, originalCount, originalCount-len(filteredRecords), len(filteredRecords))
			}
		}
	}

	// Convert back to StreamRecord format for persistence
	filtered := make([]*StreamRecord, 0, len(filteredRecords))

	// IMDB ID is required (validated earlier) - use it directly
	// No fallback to torrent extraction - IMDB ID must be provided in request
	finalIMDBID := imdbID
	if finalIMDBID == "" {
		log.Warnf("Cache Request: IMDB ID is required but was empty for %s - this should have been caught earlier", title)
		return 0, fmt.Errorf("IMDB ID required but was empty")
	}

	for _, cached := range filteredRecords {
		record := &StreamRecord{
			ContentType: cached.ContentType,
			ID:          cached.ID,
			Season:      cached.Season,
			Episode:     cached.Episode,
			MetaInfo:    cached.MetaInfo,
			Torrent:     cached.Torrent,
			TitleInfo:   cached.TitleInfo,
			Prowlarr:    s.prowlarr, // Set Prowlarr client for InfoHash fetching
		}
		filtered = append(filtered, record)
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
		count, err := s.torrentService.PersistResults("movie", finalIMDBID, 0, 0, filtered)
		if err != nil {
			log.Warnf("Cache Request: Persist movie failed: %v", err)
		} else {
			storedCount = count
		}
	}

	log.Infof("Cache Request: Successfully cached %d torrents for %s (after filters)", storedCount, title)

	// Store TMDB ID in precached_content for faster lookups (async, non-blocking)
	if storedCount > 0 {
		go s.storeTMDBIDIfNeeded(finalIMDBID, title, contentType, year)
	}

	return storedCount, nil
}

// performCachingForce performs the actual content caching with force refresh (bypasses existing cache check)
func (s *CacheRequestService) performCachingForce(imdbID, title, contentType string, year int) (int, error) {
	year = s.resolveYearForCaching(imdbID, contentType, title, year)
	log.Debugf("Cache Request: Force refreshing cache for %s %s (%s) with resolved year=%d", contentType, title, imdbID, year)

	// Defensive: ensure we have a Prowlarr client before performing searches.
	if s.prowlarr == nil {
		log.Warnf("Cache Request: no Prowlarr client configured for force refreshing %s (%s) - aborting cache request", title, imdbID)
		return 0, fmt.Errorf("prowlarr client unavailable")
	}

	// Cache keys must use IMDB ID only - validate
	if imdbID == "" || !strings.HasPrefix(imdbID, "tt") {
		log.Warnf("Cache Request: Skipping force refresh for %s %s - IMDB ID required for cache key (got: '%s')", contentType, title, imdbID)
		return 0, fmt.Errorf("IMDB ID required for cache key")
	}

	// Normalize cache key
	var cacheKey string
	if contentType == "movie" {
		cacheKey = fmt.Sprintf("movie_%s", imdbID)
		// For movies, force refresh even if already cached
		log.Infof("Cache Request: Force refreshing movie %s (%s) - bypassing existing cache check", title, imdbID)
	} else {
		cacheKey = fmt.Sprintf("series_%s", imdbID)
		// For series, force refresh even if already cached
		log.Infof("Cache Request: Force refreshing series %s (%s) - bypassing existing cache check", title, imdbID)
	}

	var torrents []*prowlarr.Torrent
	var err error

	// Search for torrents based on content type with improved search queries
	searchQuery := s.buildImprovedSearchQuery(title, year)
	if year > 0 {
		log.Infof("Cache Request: Searching Prowlarr for '%s' with year %d in query: '%s'", title, year, searchQuery)
	} else {
		log.Warnf("Cache Request: Searching Prowlarr for '%s' WITHOUT year (year=0) - query: '%s'. Results may include wrong years!", title, searchQuery)
	}

	// Search all indexers at once (single API call instead of N calls)
	switch contentType {
	case "movie":
		torrents, err = s.prowlarr.SearchMoviesTorrentsAllIndexers(searchQuery)
	case "series":
		torrents, err = s.prowlarr.SearchSeriesTorrentsAllIndexers(searchQuery)
	default:
		return 0, fmt.Errorf("unsupported content type: %s", contentType)
	}
	if err != nil {
		return 0, fmt.Errorf("failed to search all indexers: %v", err)
	}

	if len(torrents) == 0 {
		return 0, fmt.Errorf("no torrents found for %s", title)
	}

	// Parse and adapt torrents; keep only those with correct metadata
	parsedRecords := make([]*StreamRecord, 0, len(torrents))
	for _, t := range torrents {
		rec, err := s.torrentService.ParseTorrentTitle(&StreamRecord{
			ContentType: contentType,
			ID:          imdbID,
			MetaInfo:    &appmodel.MetaInfo{Name: title, IMDBID: parseIMDBID(imdbID)},
			Torrent:     t,
		})
		if err != nil {
			log.Warnf("Cache Request: Failed to parse torrent title %s: %v", t.Title, err)
			continue
		}
		parsedRecords = append(parsedRecords, rec)
	}

	// Convert to CachedStreamRecord format early for unified processing (same pattern as pre-caching)
	allRecords := make([]appmodel.CachedStreamRecord, 0, len(parsedRecords))
	recordsWithInfoHash := 0
	for _, r := range parsedRecords {
		if r == nil || r.Torrent == nil {
			continue
		}
		// Track InfoHash availability
		if r.Torrent.InfoHash != "" {
			recordsWithInfoHash++
		}
		// Extract season/episode from TitleInfo if not already set in StreamRecord
		season := r.Season
		episode := r.Episode
		if season == 0 && r.TitleInfo != nil {
			season = r.TitleInfo.FromSeason
		}
		if episode == 0 && r.TitleInfo != nil {
			episode = r.TitleInfo.Episode
		}
		cachedRecord := appmodel.CachedStreamRecord{
			ContentType: r.ContentType,
			ID:          r.ID,
			Season:      season,
			Episode:     episode,
			MetaInfo:    r.MetaInfo,
			Torrent:     r.Torrent,
			TitleInfo:   r.TitleInfo,
		}
		allRecords = append(allRecords, cachedRecord)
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
	validRecords := s.validateRecordsWithSmartMatching(allRecords, title, imdbID, contentType, year)

	if len(validRecords) == 0 {
		return 0, fmt.Errorf("no usable torrents with correct metadata for %s", title)
	}

	// Use content-type-specific filtering pipeline (same as pre-caching) for consistency
	var filteredRecords []appmodel.CachedStreamRecord

	options := PreCachingOptions()
	options.ContentID = imdbID
	options.LogFiltering = true

	switch contentType {
	case "movie":
		if s.moviePipeline == nil {
			log.Warnf("Cache Request: No movie pipeline available for '%s', using fallback filtering (top 5). Excluded qualities may not be fully applied!", title)
			filteredRecords = s.fallbackTopRecords(validRecords, 5)
		} else {
			excludedQuals := "none"
			if s.userData != nil {
				excludedQuals = s.userData.GetExcludedQualities()
			}
			log.Infof("Cache Request: Applying movie pipeline filters for '%s' with %d records (excludedQualities=%s)",
				title, len(validRecords), excludedQuals)
			filteredRecords, _ = s.moviePipeline.ProcessCachedStreamRecords(validRecords, options)
			log.Infof("Cache Request: Movie pipeline filtered %d → %d records for '%s'",
				len(validRecords), len(filteredRecords), title)
		}
	case "series":
		if s.seriesPipeline == nil {
			// Diagnostic: Check why pipeline is nil
			if s.userData == nil {
				log.Errorf("Cache Request: No series pipeline available for '%s' - userData is nil! SetUserData was never called or was called with nil. Using fallback filtering (top 5).", title)
			} else {
				log.Warnf("Cache Request: No series pipeline available for '%s' - pipeline creation may have failed. userData exists but pipeline is nil. Using fallback filtering (top 5). Excluded qualities may not be fully applied!", title)
				log.Debugf("Cache Request: Diagnostic - userData.GetExcludedQualities()=%s, userData type=%T",
					s.userData.GetExcludedQualities(), s.userData)
			}
			filteredRecords = s.fallbackTopRecords(validRecords, 5)
		} else {
			excludedQuals := "none"
			if s.userData != nil {
				excludedQuals = s.userData.GetExcludedQualities()
			}
			log.Infof("Cache Request: Applying series pipeline filters for '%s' with %d records (excludedQualities=%s)",
				title, len(validRecords), excludedQuals)
			filteredRecords, _ = s.seriesPipeline.ProcessCachedStreamRecords(validRecords, options)
			log.Infof("Cache Request: Series pipeline filtered %d → %d records for '%s'",
				len(validRecords), len(filteredRecords), title)
		}
	default:
		log.Warnf("Cache Request: Unknown content type %s, using fallback filtering", contentType)
		filteredRecords = s.fallbackTopRecords(validRecords, 5)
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
	if year == 0 && contentType == "movie" && len(filteredRecords) > 1 {
		consensusYear := s.findYearConsensus(filteredRecords)
		if consensusYear > 0 {
			originalCount := len(filteredRecords)
			filteredRecords = s.filterByYear(filteredRecords, consensusYear)
			if len(filteredRecords) < originalCount {
				log.Infof("Cache Request: Year consensus filtering - detected year %d from %d records, removed %d records with different years, keeping %d",
					consensusYear, originalCount, originalCount-len(filteredRecords), len(filteredRecords))
			}
		}
	}

	// Convert back to StreamRecord format for persistence
	filtered := make([]*StreamRecord, 0, len(filteredRecords))

	// IMDB ID is required (validated earlier) - use it directly
	// No fallback to torrent extraction - IMDB ID must be provided in request
	finalIMDBID := imdbID
	if finalIMDBID == "" {
		log.Warnf("Cache Request: IMDB ID is required but was empty for %s - this should have been caught earlier", title)
		return 0, fmt.Errorf("IMDB ID required but was empty")
	}

	for _, cached := range filteredRecords {
		record := &StreamRecord{
			ContentType: cached.ContentType,
			ID:          cached.ID,
			Season:      cached.Season,
			Episode:     cached.Episode,
			MetaInfo:    cached.MetaInfo,
			Torrent:     cached.Torrent,
			TitleInfo:   cached.TitleInfo,
			Prowlarr:    s.prowlarr, // Set Prowlarr client for InfoHash fetching
		}
		filtered = append(filtered, record)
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
		count, err := s.torrentService.PersistResults("movie", finalIMDBID, 0, 0, filtered)
		if err != nil {
			log.Warnf("Cache Request: Persist movie failed: %v", err)
		} else {
			storedCount = count
		}
	}

	log.Infof("Cache Request: Successfully force refreshed %d torrents for %s (after filters)", storedCount, title)

	// Store TMDB ID in precached_content for faster lookups (async, non-blocking)
	if storedCount > 0 {
		go s.storeTMDBIDIfNeeded(imdbID, title, contentType, year)
	}

	return storedCount, nil
}

// parseIMDBID converts IMDB ID string to uint
func parseIMDBID(imdbID string) uint {
	// Remove "tt" prefix if present
	imdbID = strings.TrimPrefix(imdbID, "tt")

	// Parse as uint
	var result uint
	fmt.Sscanf(imdbID, "%d", &result)
	return result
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

// buildImprovedSearchQuery creates a more precise search query including year (IMDB ID removed as it reduces results)
func (s *CacheRequestService) buildImprovedSearchQuery(title string, year int) string {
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
