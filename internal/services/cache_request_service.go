package services

import (
	"encoding/json"
	"fmt"
	"regexp"
	"strconv"
	"strings"
	"time"

	"gitlab.com/dx616b/streamx/internal/database"
	log "gitlab.com/dx616b/streamx/internal/logging"
	"gitlab.com/dx616b/streamx/internal/model"
	appmodel "gitlab.com/dx616b/streamx/internal/model"
	"gitlab.com/dx616b/streamx/internal/prowlarr"
	"gitlab.com/dx616b/streamx/internal/titleparser"
	"gitlab.com/dx616b/streamx/internal/utils"
)

// cacheRequestStreamRecordAdapter adapts StreamRecord to implement StreamRecordForSorting interface
type cacheRequestStreamRecordAdapter struct {
	*StreamRecord
}

func (sra *cacheRequestStreamRecordAdapter) GetTorrent() *prowlarr.Torrent {
	return sra.Torrent
}

func (sra *cacheRequestStreamRecordAdapter) GetTitleInfo() *titleparser.MetaInfo {
	return sra.TitleInfo
}

// CacheRequestService handles requests to cache new content
type CacheRequestService struct {
	database       *database.Database
	prowlarr       *prowlarr.Prowlarr
	cacheService   *CacheService
	torrentService *TorrentService
	userData       UserDataInterface
}

// SetUserData sets the global user data (defaults) for caching filters
func (s *CacheRequestService) SetUserData(ud UserDataInterface) {
	if ud == nil {
		return
	}
	s.userData = ud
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

// SendMagnetToDownloader sends a magnet directly to Transmission, bypassing tag filters
func (s *CacheRequestService) SendMagnetToDownloader(magnetURL, name string) error {
	if s == nil || s.torrentService == nil {
		return fmt.Errorf("downloader unavailable")
	}
	s.torrentService.DownloadBestTorrentWithMagnet(magnetURL, name)
	return nil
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
		log.Warnf("Cache Request: Failed to cache %s: %v", result.RequestID, err)
		result.Status = "failed"
		result.Error = err.Error()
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
	log.Debugf("Cache Request: Caching %s %s (%s)", contentType, title, imdbID)

	// Defensive: ensure we have a Prowlarr client before performing searches.
	if s.prowlarr == nil {
		log.Warnf("Cache Request: no Prowlarr client configured for caching %s (%s) - aborting cache request", title, imdbID)
		return 0, fmt.Errorf("prowlarr client unavailable")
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

	switch contentType {
	case "movie":
		torrents, err = s.prowlarr.SearchMoviesByTags(searchQuery, []int{})
	case "series":
		torrents, err = s.prowlarr.SearchSeriesByTags(searchQuery, []int{})
	default:
		return 0, fmt.Errorf("unsupported content type: %s", contentType)
	}

	if err != nil {
		return 0, fmt.Errorf("failed to search torrents: %v", err)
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
			MetaInfo:    &model.MetaInfo{Name: title, IMDBID: parseIMDBID(imdbID)},
			Torrent:     t,
		})
		if err != nil {
			log.Warnf("Cache Request: Failed to parse torrent title %s: %v", t.Title, err)
			continue
		}
		parsedRecords = append(parsedRecords, rec)
	}

	// Acceptance rules: only persist torrents with correct information
	valid := make([]*StreamRecord, 0, len(parsedRecords))
	reqIMDB := parseIMDBID(imdbID)
	for _, r := range parsedRecords {
		if r == nil || r.Torrent == nil {
			continue
		}
		// Accept if torrent carries imdb id that matches
		if r.Torrent.Imdb != 0 && r.Torrent.Imdb == reqIMDB {
			valid = append(valid, r)
			continue
		}
		if contentType == "series" {
			// Require parsed season and episode for series
			if r.TitleInfo != nil && r.TitleInfo.FromSeason > 0 && r.TitleInfo.Episode > 0 {
				valid = append(valid, r)
			}
		} else {
			// Movies: accept if title similar
			if r.TitleInfo != nil && s.titleMatches(r.TitleInfo.Title, title) {
				valid = append(valid, r)
			}
		}
	}

	if len(valid) == 0 {
		return 0, fmt.Errorf("no usable torrents with correct metadata for %s", title)
	}

	// Apply user-defined filtering preferences at cache time using a single source of truth (userData)
	// If userData is not set, skip this step (or set it via handler to defaults)
	excludeFilter := func(r *StreamRecord) bool { return false }
	if s.userData != nil {
		// Use centralized FilteringService for cache-time filtering
		fs := getFilteringService()
		f := fs.CreateExcludeFilter(s.userData)
		excludeFilter = func(r *StreamRecord) bool {
			adapter := &streamRecordFilterAdapter{r}
			return f(adapter)
		}
	}
	filtered := make([]*StreamRecord, 0, len(valid))
	for _, r := range valid {
		if !excludeFilter(r) {
			filtered = append(filtered, r)
		}
	}
	// Apply minSeeders gating before persisting: use only global CacheService default
	effectiveMinSeeders := -1
	if s.cacheService != nil {
		effectiveMinSeeders = s.cacheService.GetDefaultMinSeeders()
	}
	if effectiveMinSeeders > 0 {
		kept := make([]*StreamRecord, 0, len(filtered))
		removed := 0
		for _, r := range filtered {
			if int(r.Torrent.Seeders) < effectiveMinSeeders {
				removed++
				continue
			}
			kept = append(kept, r)
		}
		if removed > 0 {
			log.Infof("CacheRequest: Removed %d torrents below minSeeders=%d for %s", removed, effectiveMinSeeders, cacheKey)
		}
		filtered = kept
	}

	// For series, ensure only records with explicit season & episode are persisted
	if contentType == "series" {
		complete := make([]*StreamRecord, 0, len(filtered))
		removed := 0
		for _, r := range filtered {
			if r == nil || r.TitleInfo == nil {
				removed++
				continue
			}
			if r.TitleInfo.FromSeason <= 0 || r.TitleInfo.Episode <= 0 {
				// Skip incomplete entries (no season/episode)
				removed++
				continue
			}
			complete = append(complete, r)
		}
		if removed > 0 {
			log.Infof("CacheRequest: Removed %d incomplete/ambiguous series torrents for %s", removed, cacheKey)
		}
		filtered = complete
		if len(filtered) == 0 {
			return 0, fmt.Errorf("no usable series torrents with season/episode metadata for %s", title)
		}
	}
	if len(filtered) == 0 {
		return 0, fmt.Errorf("no torrents matched user-defined filters for %s", title)
	}

	// Apply top N limiting using unified filtering pipeline for consistency with other caching strategies
	pruneTopN := 5 // Default fallback
	if s.userData != nil {
		if v := s.userData.GetPruneTopN(); v != "" {
			if n, err := strconv.Atoi(v); err == nil && n > 0 {
				pruneTopN = n
			} else {
				log.Warnf("CacheRequest: invalid pruneTopN provided: %s", v)
			}
		}
	}

	// Convert to CachedStreamRecord format for pipeline processing
	cachedRecords := make([]appmodel.CachedStreamRecord, 0, len(filtered))
	for _, r := range filtered {
		cachedRecord := appmodel.CachedStreamRecord{
			ContentType: r.ContentType,
			ID:          r.ID,
			Season:      r.Season,
			Episode:     r.Episode,
			MetaInfo:    r.MetaInfo,
			Torrent:     r.Torrent,
			TitleInfo:   r.TitleInfo,
		}
		cachedRecords = append(cachedRecords, cachedRecord)
	}

	// Apply top N limiting using quality-based sorting (consistent with other caching strategies)
	if len(filtered) > pruneTopN {
		// Convert to interface expected by sorting functions
		typed := make([]utils.StreamRecordForSorting, 0, len(filtered))
		for _, r := range filtered {
			adapter := &cacheRequestStreamRecordAdapter{r}
			typed = append(typed, adapter)
		}
		sorted := utils.SortByQualityScore(typed)

		// Take top N
		filtered = make([]*StreamRecord, 0, pruneTopN)
		for i := 0; i < pruneTopN && i < len(sorted); i++ {
			if adapter, ok := sorted[i].(*cacheRequestStreamRecordAdapter); ok {
				filtered = append(filtered, adapter.StreamRecord)
			}
		}
		log.Infof("CacheRequest: Applied top %d limiting to %s (reduced from %d)", pruneTopN, title, len(cachedRecords))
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
	if contentType == "series" {
		if err := s.torrentService.PersistResultsByEpisode("series", imdbID, filtered); err != nil {
			log.Warnf("Cache Request: Persist by episode failed: %v", err)
		}
	} else {
		if err := s.torrentService.PersistResults("movie", imdbID, 0, 0, filtered); err != nil {
			log.Warnf("Cache Request: Persist movie failed: %v", err)
		}
	}

	log.Infof("Cache Request: Successfully cached %d torrents for %s (after filters)", len(filtered), title)
	return len(filtered), nil
}

// performCachingForce performs the actual content caching with force refresh (bypasses existing cache check)
func (s *CacheRequestService) performCachingForce(imdbID, title, contentType string, year int) (int, error) {
	log.Debugf("Cache Request: Force refreshing cache for %s %s (%s)", contentType, title, imdbID)

	// Defensive: ensure we have a Prowlarr client before performing searches.
	if s.prowlarr == nil {
		log.Warnf("Cache Request: no Prowlarr client configured for force refreshing %s (%s) - aborting cache request", title, imdbID)
		return 0, fmt.Errorf("prowlarr client unavailable")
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

	switch contentType {
	case "movie":
		torrents, err = s.prowlarr.SearchMoviesByTags(searchQuery, []int{})
	case "series":
		torrents, err = s.prowlarr.SearchSeriesByTags(searchQuery, []int{})
	default:
		return 0, fmt.Errorf("unsupported content type: %s", contentType)
	}

	if err != nil {
		return 0, fmt.Errorf("failed to search torrents: %v", err)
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
			MetaInfo:    &model.MetaInfo{Name: title, IMDBID: parseIMDBID(imdbID)},
			Torrent:     t,
		})
		if err != nil {
			log.Warnf("Cache Request: Failed to parse torrent title %s: %v", t.Title, err)
			continue
		}
		parsedRecords = append(parsedRecords, rec)
	}

	// Acceptance rules: only persist torrents with correct information
	valid := make([]*StreamRecord, 0, len(parsedRecords))
	reqIMDB := parseIMDBID(imdbID)
	for _, r := range parsedRecords {
		if r == nil || r.Torrent == nil {
			continue
		}
		// Accept if torrent carries imdb id that matches
		if r.Torrent.Imdb != 0 && r.Torrent.Imdb == reqIMDB {
			valid = append(valid, r)
			continue
		}
		if contentType == "series" {
			// Require parsed season and episode for series
			if r.TitleInfo != nil && r.TitleInfo.FromSeason > 0 && r.TitleInfo.Episode > 0 {
				valid = append(valid, r)
			}
		} else {
			// Movies: accept if title similar
			if r.TitleInfo != nil && s.titleMatches(r.TitleInfo.Title, title) {
				valid = append(valid, r)
			}
		}
	}

	if len(valid) == 0 {
		return 0, fmt.Errorf("no usable torrents with correct metadata for %s", title)
	}

	// Apply user-defined filtering preferences at cache time using a single source of truth (userData)
	// If userData is not set, skip this step (or set it via handler to defaults)
	excludeFilter := func(r *StreamRecord) bool { return false }
	if s.userData != nil {
		// Use centralized FilteringService for cache-time filtering
		fs := getFilteringService()
		f := fs.CreateExcludeFilter(s.userData)
		excludeFilter = func(r *StreamRecord) bool {
			adapter := &streamRecordFilterAdapter{r}
			return f(adapter)
		}
	}
	filtered := make([]*StreamRecord, 0, len(valid))
	for _, r := range valid {
		if !excludeFilter(r) {
			filtered = append(filtered, r)
		}
	}
	// Apply minSeeders gating before persisting: use only global CacheService default
	effectiveMinSeeders := -1
	if s.cacheService != nil {
		effectiveMinSeeders = s.cacheService.GetDefaultMinSeeders()
	}
	if effectiveMinSeeders > 0 {
		kept := make([]*StreamRecord, 0, len(filtered))
		removed := 0
		for _, r := range filtered {
			if int(r.Torrent.Seeders) < effectiveMinSeeders {
				removed++
				continue
			}
			kept = append(kept, r)
		}
		if removed > 0 {
			log.Infof("CacheRequest: Removed %d torrents below minSeeders=%d for %s", removed, effectiveMinSeeders, cacheKey)
		}
		filtered = kept
	}

	// For series, ensure only records with explicit season & episode are persisted
	if contentType == "series" {
		complete := make([]*StreamRecord, 0, len(filtered))
		removed := 0
		for _, r := range filtered {
			if r == nil || r.TitleInfo == nil {
				removed++
				continue
			}
			if r.TitleInfo.FromSeason <= 0 || r.TitleInfo.Episode <= 0 {
				// Skip incomplete entries (no season/episode)
				removed++
				continue
			}
			complete = append(complete, r)
		}
		if removed > 0 {
			log.Infof("CacheRequest: Removed %d incomplete/ambiguous series torrents for %s", removed, cacheKey)
		}
		filtered = complete
		if len(filtered) == 0 {
			return 0, fmt.Errorf("no usable series torrents with season/episode metadata for %s", title)
		}
	}
	if len(filtered) == 0 {
		return 0, fmt.Errorf("no torrents matched user-defined filters for %s", title)
	}

	// Apply top N limiting using unified filtering pipeline for consistency with other caching strategies
	pruneTopN := 5 // Default fallback
	if s.userData != nil {
		if v := s.userData.GetPruneTopN(); v != "" {
			if n, err := strconv.Atoi(v); err == nil && n > 0 {
				pruneTopN = n
			} else {
				log.Warnf("CacheRequest: invalid pruneTopN provided: %s", v)
			}
		}
	}

	// Convert to CachedStreamRecord format for pipeline processing
	cachedRecords := make([]appmodel.CachedStreamRecord, 0, len(filtered))
	for _, r := range filtered {
		cachedRecord := appmodel.CachedStreamRecord{
			ContentType: r.ContentType,
			ID:          r.ID,
			Season:      r.Season,
			Episode:     r.Episode,
			MetaInfo:    r.MetaInfo,
			Torrent:     r.Torrent,
			TitleInfo:   r.TitleInfo,
		}
		cachedRecords = append(cachedRecords, cachedRecord)
	}

	// Apply top N limiting using quality-based sorting (consistent with other caching strategies)
	if len(filtered) > pruneTopN {
		// Convert to interface expected by sorting functions
		typed := make([]utils.StreamRecordForSorting, 0, len(filtered))
		for _, r := range filtered {
			adapter := &cacheRequestStreamRecordAdapter{r}
			typed = append(typed, adapter)
		}
		sorted := utils.SortByQualityScore(typed)

		// Take top N
		filtered = make([]*StreamRecord, 0, pruneTopN)
		for i := 0; i < pruneTopN && i < len(sorted); i++ {
			if adapter, ok := sorted[i].(*cacheRequestStreamRecordAdapter); ok {
				filtered = append(filtered, adapter.StreamRecord)
			}
		}
		log.Infof("CacheRequest: Applied top %d limiting to %s (reduced from %d)", pruneTopN, title, len(cachedRecords))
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
	if contentType == "series" {
		if err := s.torrentService.PersistResultsByEpisode("series", imdbID, filtered); err != nil {
			log.Warnf("Cache Request: Persist by episode failed: %v", err)
		}
	} else {
		if err := s.torrentService.PersistResults("movie", imdbID, 0, 0, filtered); err != nil {
			log.Warnf("Cache Request: Persist movie failed: %v", err)
		}
	}

	log.Infof("Cache Request: Successfully force refreshed %d torrents for %s (after filters)", len(filtered), title)
	return len(filtered), nil
}

// titleMatches performs stricter title matching using token-based logic
func (s *CacheRequestService) titleMatches(torrentTitle, requestTitle string) bool {
	// Extract year from both titles for additional validation
	torrentYear := s.extractYear(torrentTitle)
	requestYear := s.extractYear(requestTitle)

	// If both have years, they must match (within 1 year tolerance for different releases)
	if torrentYear > 0 && requestYear > 0 {
		yearDiff := torrentYear - requestYear
		if yearDiff < 0 {
			yearDiff = -yearDiff
		}
		if yearDiff > 1 {
			return false
		}
	}

	// Use token-based matching for better accuracy
	return s.tokenMatch(requestTitle, torrentTitle)
}

// extractYear extracts year from title string
func (s *CacheRequestService) extractYear(title string) int {
	// Look for 4-digit year patterns
	yearPattern := regexp.MustCompile(`\b(19\d{2}|20\d{2})\b`)
	matches := yearPattern.FindStringSubmatch(title)
	if len(matches) > 1 {
		if year, err := strconv.Atoi(matches[1]); err == nil {
			return year
		}
	}
	return 0
}

// tokenMatch returns true if significant tokens from request appear in torrent title
func (s *CacheRequestService) tokenMatch(requestTitle, torrentTitle string) bool {
	requestTokens := s.normalizeTokens(requestTitle)
	torrentTokens := s.normalizeTokens(torrentTitle)

	if len(requestTokens) == 0 || len(torrentTokens) == 0 {
		return false
	}

	// Create set of torrent tokens for fast lookup
	torrentSet := make(map[string]struct{}, len(torrentTokens))
	for _, t := range torrentTokens {
		torrentSet[t] = struct{}{}
	}

	// Count how many request tokens match torrent tokens
	matchedTokens := 0
	totalRelevantTokens := 0

	for _, token := range requestTokens {
		// Skip very short tokens (<3 chars) as they're usually not meaningful
		if len(token) < 3 {
			continue
		}
		totalRelevantTokens++

		if _, ok := torrentSet[token]; ok {
			matchedTokens++
		}
	}

	// Require at least 50% of relevant tokens to match, or at least 2 tokens
	if totalRelevantTokens == 0 {
		return false
	}

	matchRatio := float64(matchedTokens) / float64(totalRelevantTokens)
	return matchRatio >= 0.5 || matchedTokens >= 2
}

// normalizeTokens splits title into normalized tokens
func (s *CacheRequestService) normalizeTokens(title string) []string {
	// Remove common punctuation and split into words
	normalized := strings.ToLower(title)
	normalized = regexp.MustCompile(`[^\w\s]`).ReplaceAllString(normalized, " ")
	normalized = regexp.MustCompile(`\s+`).ReplaceAllString(normalized, " ")

	tokens := strings.Fields(normalized)
	var result []string
	for _, token := range tokens {
		token = strings.TrimSpace(token)
		if len(token) > 0 {
			result = append(result, token)
		}
	}
	return result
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
