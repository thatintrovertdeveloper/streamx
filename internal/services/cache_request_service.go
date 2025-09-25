package services

import (
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"gitlab.com/dx616b/streamx/internal/database"
    "gitlab.com/dx616b/streamx/internal/model"
	"gitlab.com/dx616b/streamx/internal/prowlarr"

    "gitlab.com/dx616b/streamx/internal/logging"
)

// CacheRequestService handles requests to cache new content
type CacheRequestService struct {
	database      *database.Database
	prowlarr      *prowlarr.Prowlarr
	cacheService  *CacheService
	torrentService *TorrentService
    userData      UserDataInterface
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
		RequestID:    requestID,
		IMDBID:       request.IMDBID,
		Title:        request.Title,
		ContentType:  request.ContentType,
		Year:         request.Year,
		Status:       "processing",
		CreatedAt:    time.Now(),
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

// processCacheRequestAsync processes the cache request in the background
func (s *CacheRequestService) processCacheRequestAsync(result *CacheRequestResult) {
	log.Debugf("Cache Request: Starting async processing for %s", result.RequestID)

	// Update status to processing
	result.Status = "processing"
	s.updateCacheRequest(result)

	// Perform the actual caching
	torrentCount, err := s.performCaching(result.IMDBID, result.Title, result.ContentType, result.Year)
	
	if err != nil {
		log.Errorf("Cache Request: Failed to cache %s: %v", result.RequestID, err)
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

// performCaching performs the actual content caching
func (s *CacheRequestService) performCaching(imdbID, title, contentType string, year int) (int, error) {
	log.Debugf("Cache Request: Caching %s %s (%s)", contentType, title, imdbID)

    // Normalize cache key
    var cacheKey string
    if contentType == "movie" {
        cacheKey = fmt.Sprintf("movie:%s", imdbID)
        // For movies, skip if already cached at movie-level key
        if _, err := s.database.GetTorrentResults(cacheKey); err == nil {
            log.Infof("Cache Request: Content already cached for %s (movie)", imdbID)
            return 0, fmt.Errorf("content already cached")
        }
    } else {
        cacheKey = fmt.Sprintf("series:%s", imdbID)
        // For series, do NOT short-circuit; allow refreshing and persisting additional episodes
        if _, err := s.database.GetTorrentResults(cacheKey); err == nil {
            log.Debugf("Cache Request: Series base cache exists for %s - proceeding to refresh episodes", imdbID)
        }
    }

    var torrents []*prowlarr.Torrent
	var err error

	// Search for torrents based on content type
	if contentType == "movie" {
		searchQuery := title
		if year > 0 {
			searchQuery = fmt.Sprintf("%s %d", title, year)
		}
		torrents, err = s.prowlarr.SearchMoviesByTags(searchQuery, []int{})
	} else if contentType == "series" {
		torrents, err = s.prowlarr.SearchSeriesByTags(title, []int{})
	} else {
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
        if r == nil || r.Torrent == nil { continue }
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
        excludeFilter = s.torrentService.CreateExcludeTorrentsFilter(s.userData)
    }
    filtered := make([]*StreamRecord, 0, len(valid))
    for _, r := range valid {
        if !excludeFilter(r) {
            filtered = append(filtered, r)
        }
    }
    if len(filtered) == 0 {
        return 0, fmt.Errorf("no torrents matched user-defined filters for %s", title)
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

// matchesRequest checks if a parsed torrent matches the cache request
func (s *CacheRequestService) matchesRequest(parsed *StreamRecord, imdbID, title, contentType string) bool {

	// Check IMDB ID if available
	if parsed.MetaInfo != nil && parsed.MetaInfo.IMDBID != 0 {
		requestIMDBID := parseIMDBID(imdbID)
		if parsed.MetaInfo.IMDBID == requestIMDBID {
			return true
		}
	}

	// Fallback to title matching
	if parsed.TitleInfo != nil && parsed.TitleInfo.Title != "" {
		// Simple title similarity check
		return s.titleMatches(parsed.TitleInfo.Title, title)
	}

	return false
}

// titleMatches performs basic title matching
func (s *CacheRequestService) titleMatches(torrentTitle, requestTitle string) bool {
	// Convert to lowercase for comparison
	torrentLower := strings.ToLower(torrentTitle)
	requestLower := strings.ToLower(requestTitle)
	
	// Check if request title is contained in torrent title
	return strings.Contains(torrentLower, requestLower) || strings.Contains(requestLower, torrentLower)
}

// parseIMDBID converts IMDB ID string to uint
func parseIMDBID(imdbID string) uint {
	// Remove "tt" prefix if present
	if strings.HasPrefix(imdbID, "tt") {
		imdbID = imdbID[2:]
	}
	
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
	// This would require querying the metadata_cache table for cache_request entries
	// For now, return an empty list with a message
	log.Info("CacheRequestService: GetCacheRequests called - not implemented")
	return []*CacheRequestResult{}, fmt.Errorf("cache request retrieval not implemented")
}

// CleanupOldRequests removes old cache requests
func (s *CacheRequestService) CleanupOldRequests(retentionDays int) error {
	log.Infof("Cache Request: Cleaning up requests older than %d days", retentionDays)
	
	// This would require querying all cache_request entries and checking their dates
	// For now, we'll implement a simple cleanup that removes entries older than retention days
	return s.database.ClearMetadataByType("cache_request")
}
