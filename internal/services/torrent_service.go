package services

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"regexp"
	"strconv"
	"strings"
	"time"

	// legacy metrics import left for compatibility with title similarity checks
	_ "github.com/adrg/strutil/metrics"
	"github.com/gofiber/fiber/v2"
	"gitlab.com/dx616b/streamx/internal/database"
	log "gitlab.com/dx616b/streamx/internal/logging"
	appmodel "gitlab.com/dx616b/streamx/internal/model"
	"gitlab.com/dx616b/streamx/internal/pipe"
	"gitlab.com/dx616b/streamx/internal/prowlarr"
	"gitlab.com/dx616b/streamx/internal/titleparser"
	"gitlab.com/dx616b/streamx/internal/utils"
)

const (
	// Size limits
	maxSizeInBytes = 30 * 1 << 30  // 30GB
	minSizeInBytes = 100 * 1 << 20 // 100MB
)

// StreamRecord represents a torrent search record
type StreamRecord struct {
	ContentType    string
	ID             string
	Season         int
	Episode        int
	BaseURL        string
	RemoteAddress  string
	MetaInfo       *appmodel.MetaInfo
	TitleInfo      *titleparser.MetaInfo
	Indexer        *prowlarr.Indexer
	Torrent        *prowlarr.Torrent
	SearchBySeason bool
	Prowlarr       *prowlarr.Prowlarr
	UserData       interface{} // UserData interface to avoid circular imports
}

// TorrentService handles torrent search and processing operations
type TorrentService struct {
	database            *database.Database
	metadataService     *MetadataService
	transmissionService *TransmissionService
	cacheService        *CacheService
	prowlarrClient      *prowlarr.Prowlarr
	// Auto-delete configuration
	autoDeleteEnabled bool
	cleanupInterval   time.Duration
	// Configuration from YAML
	config map[string]interface{}
}

// NewTorrentService creates a new torrent service
func NewTorrentService(database *database.Database, metadataService *MetadataService, transmissionService *TransmissionService, cacheService *CacheService, prowlarrClient *prowlarr.Prowlarr) *TorrentService {
	return &TorrentService{
		database:            database,
		metadataService:     metadataService,
		transmissionService: transmissionService,
		cacheService:        cacheService,
		prowlarrClient:      prowlarrClient,
		autoDeleteEnabled:   false,
		cleanupInterval:     30 * time.Minute,
		config:              make(map[string]interface{}),
	}
}

// SetConfig sets the YAML configuration for the torrent service
func (ts *TorrentService) SetConfig(config map[string]interface{}) {
	ts.config = config
}

// filteringSvc is a package-level filtering service used by TorrentService; initialized lazily
var filteringSvc *FilteringService

func getFilteringService() *FilteringService {
	if filteringSvc == nil {
		filteringSvc = NewFilteringService()
	}
	return filteringSvc
}

// SetProwlarrClient updates the Prowlarr client used by the TorrentService
func (ts *TorrentService) SetProwlarrClient(p *prowlarr.Prowlarr) {
	ts.prowlarrClient = p
}

// SetAutoDelete sets whether completed torrents should be auto-deleted
func (ts *TorrentService) SetAutoDelete(enabled bool) {
	ts.autoDeleteEnabled = enabled
}

// SetCleanupInterval sets the cleanup interval for completed torrents
func (ts *TorrentService) SetCleanupInterval(d time.Duration) {
	if d > 0 {
		ts.cleanupInterval = d
	}
}

// SourceFromContextWithUserData creates a source function for the pipeline
func (ts *TorrentService) SourceFromContextWithUserData(c *fiber.Ctx, userData interface{}, prowlarrClient *prowlarr.Prowlarr, prowlarrURL, prowlarrAPIKey, prowlarrTags, decodedContentID string) func() ([]*StreamRecord, error) {
	return func() ([]*StreamRecord, error) {
		// Cast userData to the interface we need
		userDataInterface, ok := userData.(interface {
			GetProwlarrURL() string
			GetProwlarrAPIKey() string
			GetProwlarrTags() string
		})
		if !ok {
			return nil, errors.New("invalid user data interface")
		}

		// Use final configuration values (environment + UI overrides)
		finalProwlarrURL := userDataInterface.GetProwlarrURL()
		finalProwlarrAPIKey := userDataInterface.GetProwlarrAPIKey()
		prowlarrTags := userDataInterface.GetProwlarrTags()

		// If UI values are empty, use environment variables
		if finalProwlarrURL == "" && prowlarrURL != "" {
			finalProwlarrURL = prowlarrURL
		}
		if finalProwlarrAPIKey == "" && prowlarrAPIKey != "" {
			finalProwlarrAPIKey = prowlarrAPIKey
		}
		// Use prowlarrTags directly if needed
		_ = prowlarrTags // Avoid unused variable warning

		var finalProwlarrClient *prowlarr.Prowlarr

		// Create Prowlarr client with final configuration
		if finalProwlarrURL != "" && finalProwlarrAPIKey != "" {
			finalProwlarrClient = prowlarr.New(finalProwlarrURL, finalProwlarrAPIKey)
			log.Debugf("Config: Using Prowlarr configuration - URL: %s, API Key: %s",
				finalProwlarrURL, obscureAPIKey(finalProwlarrAPIKey))
		} else if prowlarrClient != nil {
			finalProwlarrClient = prowlarrClient
			log.Debugf("Config: Using environment Prowlarr client")
		} else {
			return nil, errors.New("no valid Prowlarr configuration available")
		}

		contentType := c.Params("type")
		contentID := decodedContentID

		// Parse content ID for series
		season := 0
		episode := 0
		searchBySeason := false
		baseContentID := contentID // Base content ID for metadata lookup

		if contentType == "series" {
			parts := strings.Split(contentID, ":")
			if len(parts) >= 2 {
				season, _ = strconv.Atoi(parts[1])
				searchBySeason = true
			}
			if len(parts) >= 3 {
				episode, _ = strconv.Atoi(parts[2])
			}
			baseContentID = parts[0] // Use base IMDB ID for metadata lookup
		}

		record := &StreamRecord{
			ContentType:    contentType,
			ID:             baseContentID, // Use base content ID for metadata service
			Season:         season,
			Episode:        episode,
			BaseURL:        c.BaseURL(),
			RemoteAddress:  c.IP(),
			SearchBySeason: searchBySeason,
			Prowlarr:       finalProwlarrClient,
			UserData:       userData,
		}

		return []*StreamRecord{record}, nil
	}
}

// FetchMetaInfo fetches metadata information for a stream record
func (ts *TorrentService) FetchMetaInfo(r *StreamRecord) (*StreamRecord, error) {
	metaInfo, err := ts.metadataService.FetchMetaInfo(r.ContentType, r.ID)
	if err != nil {
		return nil, err
	}
	r.MetaInfo = metaInfo
	return r, nil
}

// SearchDirectlyWithTags performs direct search using tags
func (ts *TorrentService) SearchDirectlyWithTags(r *StreamRecord) ([]*StreamRecord, error) {
	log.Debugf("Pipeline: Starting direct search for %s: %s", r.ContentType, r.MetaInfo.Name)

	userDataInterface, ok := r.UserData.(interface {
		GetProwlarrTags() string
	})
	if !ok {
		return []*StreamRecord{}, errors.New("invalid user data interface")
	}

	// Parse user tags (support both names and IDs)
	var requestedTags []int
	if userDataInterface.GetProwlarrTags() != "" {
		// We still need to resolve tag names to IDs, but only fetch tags when needed
		log.Debugf("Pipeline: Resolving tags from user input: %s", userDataInterface.GetProwlarrTags())

		tagStrs := strings.Split(userDataInterface.GetProwlarrTags(), ",")
		for _, tagStr := range tagStrs {
			tagStr = strings.TrimSpace(tagStr)
			if tagStr == "" {
				continue
			}

			// Try to parse as number first
			if tagID, err := strconv.Atoi(tagStr); err == nil {
				requestedTags = append(requestedTags, tagID)
				log.Debugf("Pipeline: Added tag ID %d from user input", tagID)
			} else {
				// Need to resolve name to ID - fetch tags only when needed
				allTags := ts.cacheService.GetCachedTags()
				if allTags == nil {
					log.Debugf("Pipeline: Tag cache miss, fetching tags from Prowlarr for name resolution")
					fetchedTags, fetchErr := r.Prowlarr.GetAllTags()
					if fetchErr != nil {
						log.Warnf("Pipeline: Failed to load tags from Prowlarr: %v", fetchErr)
						continue
					}
					allTags = fetchedTags
					if ts.cacheService != nil {
						ts.cacheService.CacheTags(allTags)
					}
				}

				// Find tag by name
				found := false
				for _, tag := range allTags {
					if strings.EqualFold(tag.Label, tagStr) {
						requestedTags = append(requestedTags, tag.ID)
						log.Debugf("Pipeline: Resolved tag name '%s' to ID %d", tagStr, tag.ID)
						found = true
						break
					}
				}
				if !found {
					log.Warnf("Pipeline: Unknown tag name '%s'", tagStr)
				}
			}
		}

		if len(requestedTags) == 0 {
			log.Errorf("Pipeline: No valid tags found from user input '%s'", userDataInterface.GetProwlarrTags())
			return []*StreamRecord{}, nil
		}

		log.Debugf("Pipeline: Using tag filter with IDs: %v", requestedTags)
	} else {
		log.Debugf("Pipeline: No tags specified, using all enabled indexers")
	}

	// Check cache first before querying Prowlarr
	if ts.database != nil {
		switch r.ContentType {
		case "movie":
			// Movies use single cache key
			cacheKey := fmt.Sprintf("movie:%s", r.ID)
			if cachedData, err := ts.database.GetTorrentResults(cacheKey); err == nil {
				log.Debugf("Pipeline: Movie %s already cached, returning cached results", r.MetaInfo.Name)
				// Parse cached data and return as StreamRecords
				var cachedRecords []appmodel.CachedStreamRecord
				if err := json.Unmarshal(cachedData, &cachedRecords); err == nil {
					var records []*StreamRecord
					for _, cached := range cachedRecords {
						record := &StreamRecord{
							ContentType:    r.ContentType,
							ID:             r.ID,
							Season:         r.Season,
							Episode:        r.Episode,
							BaseURL:        r.BaseURL,
							RemoteAddress:  r.RemoteAddress,
							MetaInfo:       r.MetaInfo,
							Torrent:        cached.Torrent,
							TitleInfo:      cached.TitleInfo,
							SearchBySeason: r.SearchBySeason,
							Prowlarr:       r.Prowlarr,
							UserData:       r.UserData,
						}
						// Enrich cached torrents with InfoHash if missing
						if record.Torrent != nil && record.Torrent.InfoHash == "" {
							enrichedRecords, err := ts.EnrichInfoHash(record)
							if err == nil && len(enrichedRecords) > 0 {
								record = enrichedRecords[0]
							}
						}
						records = append(records, record)
					}
					return records, nil
				}
			}
		case "series":
			// Series use episode-specific cache keys: series:imdbID:season:episode
			if r.Season > 0 && r.Episode > 0 {
				cacheKey := fmt.Sprintf("series:%s:%d:%d", r.ID, r.Season, r.Episode)
				if cachedData, err := ts.database.GetTorrentResults(cacheKey); err == nil {
					log.Debugf("Pipeline: Series episode %s S%02dE%02d already cached, returning cached results", r.MetaInfo.Name, r.Season, r.Episode)
					// Parse cached data and return as StreamRecords
					var cachedRecords []appmodel.CachedStreamRecord
					if err := json.Unmarshal(cachedData, &cachedRecords); err == nil {
						var records []*StreamRecord
						for _, cached := range cachedRecords {
							record := &StreamRecord{
								ContentType:    r.ContentType,
								ID:             r.ID,
								Season:         r.Season,
								Episode:        r.Episode,
								BaseURL:        r.BaseURL,
								RemoteAddress:  r.RemoteAddress,
								MetaInfo:       r.MetaInfo,
								Torrent:        cached.Torrent,
								TitleInfo:      cached.TitleInfo,
								SearchBySeason: r.SearchBySeason,
								Prowlarr:       r.Prowlarr,
								UserData:       r.UserData,
							}
							// Enrich cached torrents with InfoHash if missing
							if record.Torrent != nil && record.Torrent.InfoHash == "" {
								enrichedRecords, err := ts.EnrichInfoHash(record)
								if err == nil && len(enrichedRecords) > 0 {
									record = enrichedRecords[0]
								}
							}
							records = append(records, record)
						}
						return records, nil
					}
				}
			}
			// For series without specific season/episode, we can't check cache effectively
			// as we don't know which episodes are cached
		}
	}

	// Search torrents using tags
	var torrents []*prowlarr.Torrent
	var err error

	// Build improved search query with IMDB ID and year for better precision
	searchQuery := ts.buildImprovedSearchQuery(r.MetaInfo.Name, r.MetaInfo.FromYear)

	if r.ContentType == "movie" {
		// Use single query across all indexers for movies
		torrents, err = r.Prowlarr.SearchMoviesByTags(searchQuery, requestedTags)
	} else {
		// Use single query across all indexers for series
		torrents, err = r.Prowlarr.SearchSeriesByTags(searchQuery, requestedTags)
	}

	if err != nil {
		log.Errorf("Pipeline: Failed to search torrents: %v", err)
		return []*StreamRecord{}, nil
	}

	log.Debugf("Pipeline: Found %d torrents from Prowlarr", len(torrents))

	indexersByID := make(map[int]*prowlarr.Indexer)
	if ts.cacheService != nil {
		if cached := ts.cacheService.GetCachedIndexers(); len(cached) > 0 {
			for _, idx := range cached {
				if idx != nil {
					indexersByID[idx.ID] = idx
				}
			}
		}
	}
	var attemptedLiveIndexerFetch bool
	resolveIndexer := func(indexerID int) *prowlarr.Indexer {
		if indexerID <= 0 {
			return nil
		}
		if idx, ok := indexersByID[indexerID]; ok {
			if len(idx.Tags) > 0 || attemptedLiveIndexerFetch {
				return idx
			}
		}
		if !attemptedLiveIndexerFetch && r != nil && r.Prowlarr != nil {
			attemptedLiveIndexerFetch = true
			liveIndexers, fetchErr := r.Prowlarr.GetAllIndexers()
			if fetchErr != nil {
				log.Warnf("Pipeline: Failed to refresh indexers for tag search: %v", fetchErr)
				return nil
			}
			for _, idx := range liveIndexers {
				if idx != nil {
					indexersByID[idx.ID] = idx
				}
			}
			if ts.cacheService != nil {
				ts.cacheService.CacheIndexers(liveIndexers)
			}
			if idx, ok := indexersByID[indexerID]; ok {
				return idx
			}
		}
		return nil
	}

	// Convert torrents to stream records and enrich with InfoHash
	var records []*StreamRecord
	for _, torrent := range torrents {
		newRecord := &StreamRecord{
			ContentType:    r.ContentType,
			ID:             r.ID,
			Season:         r.Season,
			Episode:        r.Episode,
			BaseURL:        r.BaseURL,
			RemoteAddress:  r.RemoteAddress,
			MetaInfo:       r.MetaInfo,
			Torrent:        torrent,
			SearchBySeason: r.SearchBySeason,
			Prowlarr:       r.Prowlarr,
			UserData:       r.UserData,
		}
		matchedIndexer := resolveIndexer(torrent.IndexerId)
		if matchedIndexer != nil {
			if len(requestedTags) > 0 {
				hasMatch := false
				for _, idxTag := range matchedIndexer.Tags {
					for _, reqTag := range requestedTags {
						if idxTag == reqTag {
							hasMatch = true
							break
						}
					}
					if hasMatch {
						break
					}
				}
				if !hasMatch {
					log.Debugf("Pipeline: Skipping torrent %s - indexer %s lacks required tags %v", torrent.Title, matchedIndexer.Name, requestedTags)
					continue
				}
			}
			newRecord.Indexer = matchedIndexer
		} else {
			log.Debugf("Pipeline: Unable to resolve indexer for torrent %s (indexerId=%d)", torrent.Title, torrent.IndexerId)
			if len(requestedTags) > 0 {
				// Without indexer metadata we cannot satisfy the tag filter, so skip
				log.Debugf("Pipeline: Skipping torrent %s due to missing indexer metadata for requested tags", torrent.Title)
				continue
			}
		}

		// Enrich with InfoHash data
		enrichedRecords, err := ts.EnrichInfoHash(newRecord)
		if err != nil {
			log.Warnf("Pipeline: Failed to enrich InfoHash for torrent %s: %v", torrent.Title, err)
			// Continue without InfoHash - let the downstream filtering handle it
			records = append(records, newRecord)
		} else if len(enrichedRecords) > 0 {
			// Use the enriched record (with InfoHash)
			records = append(records, enrichedRecords[0])
		} else {
			log.Debugf("Pipeline: No InfoHash available for torrent %s, skipping", torrent.Title)
			// Skip torrents without InfoHash - they won't work for streaming
		}
	}

	return records, nil
}

// FanOutToAllIndexers creates search tasks for all available indexers
func (ts *TorrentService) FanOutToAllIndexers(r *StreamRecord) ([]*StreamRecord, error) {
	log.Debugf("Pipeline: Loading indexers from Prowlarr for %s: %s", r.ContentType, r.MetaInfo.Name)

	// Get live indexers for signature comparison
	log.Debugf("Pipeline: Fetching current indexers from Prowlarr to validate cache")
	liveIndexers, err := r.Prowlarr.GetAllIndexers()
	if err != nil {
		log.Errorf("Pipeline: Failed to load live indexers: %v", err)
		return []*StreamRecord{}, err
	}

	liveSignature := ts.generateIndexerSignature(liveIndexers)
	log.Debugf("Pipeline: Live indexers signature: %s", liveSignature)

	// Try to get cached indexers
	cachedIndexers := ts.cacheService.GetCachedIndexers()
	var allIndexers []*prowlarr.Indexer

	if cachedIndexers != nil {
		cachedSignature := ts.generateIndexerSignature(cachedIndexers)
		log.Debugf("Pipeline: Cached indexers signature: %s", cachedSignature)

		if liveSignature == cachedSignature {
			log.Debugf("Pipeline: Indexer signatures match, using %d cached indexers", len(cachedIndexers))
			allIndexers = cachedIndexers
		} else {
			log.Debugf("Pipeline: Indexer signatures differ, cache invalid - updating with %d live indexers", len(liveIndexers))
			ts.cacheService.CacheIndexers(liveIndexers)
			allIndexers = liveIndexers
		}
	} else {
		log.Debugf("Pipeline: No cached indexers found, using %d live indexers", len(liveIndexers))
		ts.cacheService.CacheIndexers(liveIndexers)
		allIndexers = liveIndexers
	}

	log.Debugf("Pipeline: Found %d indexers, filtering by tags and status", len(allIndexers))

	userDataInterface, ok := r.UserData.(interface {
		GetProwlarrTags() string
	})
	if !ok {
		return []*StreamRecord{}, errors.New("invalid user data interface")
	}

	// Parse requested tags from user data (support both names and IDs)
	var requestedTags []int
	var hasTagFilter bool
	if userDataInterface.GetProwlarrTags() != "" {
		hasTagFilter = true
		// Get all tags from Prowlarr to resolve names to IDs (try cache first)
		allTags := ts.cacheService.GetCachedTags()
		if allTags == nil {
			log.Infof("Pipeline: No cached tags found, fetching fresh tags from Prowlarr")
			var err error
			allTags, err = r.Prowlarr.GetAllTags()
			if err != nil {
				log.Warnf("Pipeline: Failed to load tags from Prowlarr, falling back to ID-only parsing: %v", err)
				allTags = []*prowlarr.Tag{}
			} else {
				log.Infof("Pipeline: Fetched %d tags from Prowlarr, caching for future use", len(allTags))
				ts.cacheService.CacheTags(allTags)
			}
		} else {
			log.Infof("Pipeline: Using %d cached tags (performance optimization)", len(allTags))
		}

		// Parse comma-separated tags (support both names and IDs)
		tagStrs := strings.Split(userDataInterface.GetProwlarrTags(), ",")
		for _, tagStr := range tagStrs {
			tagStr = strings.TrimSpace(tagStr)
			if tagStr == "" {
				continue
			}

			// Try parsing as ID first
			if tagID, err := strconv.Atoi(tagStr); err == nil {
				requestedTags = append(requestedTags, tagID)
				log.Infof("Pipeline: Added tag by ID: %d", tagID)
			} else {
				// Try to find by name
				for _, tag := range allTags {
					if strings.EqualFold(tag.Label, tagStr) {
						requestedTags = append(requestedTags, tag.ID)
						log.Infof("Pipeline: Resolved tag name '%s' to ID: %d", tagStr, tag.ID)
						goto nextTag
					}
				}
				log.Warnf("Pipeline: Tag '%s' not found in Prowlarr (available: %v)", tagStr, func() []string {
					var names []string
					for _, t := range allTags {
						names = append(names, t.Label)
					}
					return names
				}())
			nextTag:
			}
		}

		if len(requestedTags) > 0 {
			log.Infof("Pipeline: Filtering indexers by resolved tag IDs: %v", requestedTags)
		} else {
			log.Errorf("Pipeline: No valid tags found from specified filter '%s' - returning no results", userDataInterface.GetProwlarrTags())
			return []*StreamRecord{}, nil
		}
	} else {
		log.Infof("Pipeline: No tag filter specified, using all indexers")
	}

	// Filter indexers by enabled status and tags
	var records []*StreamRecord
	enabledCount := 0
	tagFilteredCount := 0

	for _, indexer := range allIndexers {
		if !indexer.Enable {
			log.Infof("Pipeline: Skipping disabled indexer - %s", indexer.Name)
			continue
		}
		enabledCount++

		// Apply tag filtering if specified
		if hasTagFilter {
			hasMatchingTag := false
			for _, indexerTag := range indexer.Tags {
				for _, requestedTag := range requestedTags {
					if indexerTag == requestedTag {
						hasMatchingTag = true
						break
					}
				}
				if hasMatchingTag {
					break
				}
			}

			if !hasMatchingTag {
				log.Infof("Pipeline: Skipping indexer %s - no matching tags (has: %v, want: %v)",
					indexer.Name, indexer.Tags, requestedTags)
				continue
			}
		}
		tagFilteredCount++

		log.Infof("Pipeline: Adding indexer to search queue - %s (tags: %v)", indexer.Name, indexer.Tags)

		// Create a search record for this indexer
		newRecord := &StreamRecord{
			ContentType:    r.ContentType,
			ID:             r.ID,
			Season:         r.Season,
			Episode:        r.Episode,
			BaseURL:        r.BaseURL,
			RemoteAddress:  r.RemoteAddress,
			MetaInfo:       r.MetaInfo,
			Indexer:        indexer,
			SearchBySeason: r.SearchBySeason,
			Prowlarr:       r.Prowlarr,
			UserData:       r.UserData,
		}
		records = append(records, newRecord)
	}

	log.Infof("Pipeline: Tag filtering results - %d enabled, %d tag-filtered, %d selected",
		enabledCount, tagFilteredCount, len(records))

	log.Infof("Pipeline: Created %d search tasks from %d selected indexers", len(records), enabledCount)
	return records, nil
}

// SearchForTorrents performs torrent search on a specific indexer
func (ts *TorrentService) SearchForTorrents(r *StreamRecord, stopCh <-chan struct{}, outCh chan<- *StreamRecord) error {
	var torrents []*prowlarr.Torrent
	var err error
	totalRecords := 0

	// Note: Removed isStopped function since we no longer have per-season search fallback

	// Helper function to send all torrent records
	sendAllRecords := func(torrents []*prowlarr.Torrent) {
		totalRecords += len(torrents)
		for _, torrent := range torrents {
			newRecord := *r
			newRecord.Torrent = torrent

			select {
			case outCh <- &newRecord:
			case <-stopCh:
				return
			}
		}
	}

	log.Infof("Pipeline: Starting %s search on indexer %s for '%s'", r.ContentType, r.Indexer.Name, r.MetaInfo.Name)

	if r.ContentType == "movie" {
		searchStart := time.Now()
		torrents, err = r.Prowlarr.SearchMovieTorrents(r.Indexer, r.MetaInfo.Name)
		searchDuration := time.Since(searchStart)

		if err != nil {
			log.Errorf("Pipeline: Movie search failed on %s after %.1fs: %v", r.Indexer.Name, searchDuration.Seconds(), err)
			return err
		}

		log.Infof("Pipeline: Movie search completed on %s in %.1fs - found %d torrents", r.Indexer.Name, searchDuration.Seconds(), len(torrents))
		sendStart := time.Now()
		sendAllRecords(torrents)
		sendDuration := time.Since(sendStart)
		log.Infof("Pipeline: Sent %d torrents to pipeline in %.1fs", len(torrents), sendDuration.Seconds())
	} else {
		// Search for entire series (all seasons) - much more efficient
		torrents, err = r.Prowlarr.SearchSeriesTorrents(r.Indexer, r.MetaInfo.Name)
		if err != nil {
			log.Errorf("Pipeline: Series search failed on %s: %v", r.Indexer.Name, err)
			return err
		}

		log.Infof("Pipeline: Series search completed on %s - found %d torrents (all seasons)", r.Indexer.Name, len(torrents))
		sendAllRecords(torrents)
		// Note: Removed per-season search fallback - whole series search gets all seasons
	}

	log.Infof("Pipeline: Search completed on %s - total %d torrents processed", r.Indexer.Name, totalRecords)
	return nil
}

// EnrichInfoHash enriches stream records with InfoHash information
func (ts *TorrentService) EnrichInfoHash(r *StreamRecord) ([]*StreamRecord, error) {
	var err error

	if r.Torrent.InfoHash == "" {
		infoHash, err := ts.database.GetInfoHash(string(r.Torrent.GID))
		if err == nil {
			r.Torrent.InfoHash = infoHash
			return []*StreamRecord{r}, nil
		}
	}

	r.Torrent, err = r.Prowlarr.FetchInfoHash(r.Torrent)
	if err != nil {
		log.Errorf("Failed to fetch InfoHash for %s due to: %v", r.Torrent.Guid, err)
		return []*StreamRecord{}, err
	}

	if r.Torrent.InfoHash == "" {
		log.Warnf("Unable to find InfoHash for %s", r.Torrent.Guid)
		return []*StreamRecord{}, nil
	}

	err = ts.database.SetInfoHash(string(r.Torrent.GID), r.Torrent.InfoHash)
	if err != nil {
		log.Warnf("Failed to cache InfoHash: %v", err)
	}

	return []*StreamRecord{r}, nil
}

// SinkResults collects all results from a pipeline
func (ts *TorrentService) SinkResults(p *pipe.Pipe[StreamRecord]) []*StreamRecord {
	return ts.SinkResultsWithTimeout(p, 0)
}

// SinkResultsWithTimeout collects results from a pipeline with a timeout
func (ts *TorrentService) SinkResultsWithTimeout(p *pipe.Pipe[StreamRecord], timeout time.Duration) []*StreamRecord {
	results := make([]*StreamRecord, 0)

	// Use the pipe's Sink method to collect results
	err := p.SinkWithTimeout(func(r *StreamRecord) error {
		results = append(results, r)
		return nil
	}, timeout)

	if err != nil {
		log.Warnf("Pipeline sink error: %v", err)
	}

	return results
}

// PersistResults stores canonical cached stream records under normalized keys
func (ts *TorrentService) PersistResults(contentType, imdbID string, season, episode int, records []*StreamRecord) error {
	if ts.database == nil || len(records) == 0 {
		return nil
	}
	// Build normalized key
	var cacheKey string
	if contentType == "movie" {
		cacheKey = fmt.Sprintf("movie:%s", imdbID)
	} else if season > 0 && episode > 0 {
		cacheKey = fmt.Sprintf("series:%s:s%02de%02d", imdbID, season, episode)
	} else if season > 0 {
		cacheKey = fmt.Sprintf("series:%s:s%02d", imdbID, season)
	} else {
		// For series without season/episode info, skip persistence
		// Episode-specific entries should be used instead via PersistResultsByEpisode
		log.Debugf("PersistResults: Skipping ambiguous series-level cache for %s (use PersistResultsByEpisode instead)", imdbID)
		return nil
	}
	// Determine per-entry prune config (allow cache-level gating)
	var entryMinSeeders int
	if ts.cacheService != nil {
		// Use same cacheKey to resolve per-entry config
		// NOTE: getPruneConfigForCacheKey returns (top, minScore, minSeeders)
		_, _, ms := ts.cacheService.getPruneConfigForCacheKey(cacheKey)
		entryMinSeeders = ms
	}

	// Convert to canonical while applying gating (minSeeders)
	canonical := make([]appmodel.CachedStreamRecord, 0, len(records))
	for _, r := range records {
		if r == nil || r.Torrent == nil || r.TitleInfo == nil || r.MetaInfo == nil {
			continue
		}
		if entryMinSeeders > 0 && int(r.Torrent.Seeders) < entryMinSeeders {
			// skip entries below min seeders
			continue
		}
		cr := appmodel.CachedStreamRecord{
			ContentType:    contentType,
			ID:             imdbID,
			Season:         season,
			Episode:        episode,
			BaseURL:        "",
			RemoteAddress:  "",
			MetaInfo:       r.MetaInfo,
			TitleInfo:      r.TitleInfo,
			Indexer:        r.Indexer,
			Torrent:        r.Torrent,
			SearchBySeason: r.SearchBySeason,
		}
		canonical = append(canonical, cr)
	}
	if len(canonical) == 0 {
		return nil
	}
	data, err := json.Marshal(canonical)
	if err != nil {
		return err
	}
	title := canonical[0].MetaInfo.Name
	err = ts.database.SetTorrentResults(cacheKey, imdbID, title, contentType, data)

	// Skip manual WAL checkpoint - handled by background scheduler every 5 minutes
	return err
}

// PersistResultsByEpisode groups series records by parsed season/episode and persists each group under its own key.
// For movies, falls back to PersistResults.
func (ts *TorrentService) PersistResultsByEpisode(contentType, imdbID string, records []*StreamRecord) error {
	if ts.database == nil || len(records) == 0 {
		return nil
	}
	if contentType == "movie" {
		return ts.PersistResults("movie", imdbID, 0, 0, records)
	}
	// Group by (season, episode) using TitleInfo if available; fallback to record.Season/Episode or regex on titles
	type key struct{ s, e int }
	groups := make(map[key][]*StreamRecord)
	for _, r := range records {
		if r == nil || r.Torrent == nil || r.MetaInfo == nil {
			continue
		}
		s := 0
		e := 0
		if r.TitleInfo != nil {
			s = r.TitleInfo.FromSeason
			e = r.TitleInfo.Episode
		}
		if s == 0 && r.Season > 0 {
			s = r.Season
		}
		if e == 0 && r.Episode > 0 {
			e = r.Episode
		}
		if (s == 0 && e == 0) && r.Torrent != nil {
			// Fallback regex parsing on torrent title/filename
			s2, e2 := parseSeasonEpisodeFallback(r.Torrent.Title)
			if s2 == 0 && e2 == 0 && r.Torrent.FileName != "" {
				s2, e2 = parseSeasonEpisodeFallback(r.Torrent.FileName)
			}
			s = s2
			e = e2
		}
		groups[key{s, e}] = append(groups[key{s, e}], r)
	}
	// If no grouping info, or all groups are incomplete, do not persist ambiguous series-level results
	if len(groups) == 0 {
		// nothing to persist by episode
		return nil
	}

	// Track whether we persisted any episode-specific rows
	var persistedAny bool

	for k, recs := range groups {
		// Build canonical for this group
		canonical := make([]appmodel.CachedStreamRecord, 0, len(recs))
		for _, r := range recs {
			if r == nil || r.Torrent == nil || r.MetaInfo == nil || r.TitleInfo == nil {
				continue
			}
			// Skip ambiguous groups without explicit season+episode
			if k.s <= 0 || k.e <= 0 {
				continue
			}
			// Apply per-entry minSeeders gating if configured
			_, _, entryMinSeeders := 0, -1.0, -1
			if ts.cacheService != nil {
				_, _, entryMinSeeders = ts.cacheService.getPruneConfigForCacheKey(fmt.Sprintf("series:%s:s%02de%02d", imdbID, k.s, k.e))
			}
			if entryMinSeeders < 0 && ts.cacheService != nil {
				entryMinSeeders = ts.cacheService.defaultMinSeeders
			}
			if entryMinSeeders > 0 && int(r.Torrent.Seeders) < entryMinSeeders {
				continue
			}
			canonical = append(canonical, appmodel.CachedStreamRecord{
				ContentType:    "series",
				ID:             imdbID,
				Season:         k.s,
				Episode:        k.e,
				MetaInfo:       r.MetaInfo,
				TitleInfo:      r.TitleInfo,
				Indexer:        r.Indexer,
				Torrent:        r.Torrent,
				SearchBySeason: r.SearchBySeason,
			})
		}
		if len(canonical) == 0 {
			continue
		}
		data, err := json.Marshal(canonical)
		if err != nil {
			continue
		}
		// Build an episode-specific title so DB and UI can recognize episode rows
		seriesTitle := canonical[0].MetaInfo.Name
		if seriesTitle == "" {
			seriesTitle = imdbID
		}
		title := fmt.Sprintf("%s S%02dE%02d", seriesTitle, k.s, k.e)
		// Determine key based on group
		var cacheKey string
		if k.s > 0 && k.e > 0 {
			cacheKey = fmt.Sprintf("series:%s:s%02de%02d", imdbID, k.s, k.e)
		} else if k.s > 0 {
			cacheKey = fmt.Sprintf("series:%s:s%02d", imdbID, k.s)
		} else {
			// Skip ambiguous series-level entries
			log.Debugf("PersistResultsByEpisode: Skipping ambiguous series-level group for %s", imdbID)
			continue
		}
		if err := ts.database.SetTorrentResults(cacheKey, imdbID, title, "series", data); err != nil {
			log.Warnf("PersistResultsByEpisode: failed to persist %s: %v", cacheKey, err)
		} else {
			log.Infof("PersistResultsByEpisode: stored %d torrents under %s", len(canonical), cacheKey)
			persistedAny = true
		}
	}
	if !persistedAny {
		log.Debugf("PersistResultsByEpisode: no episode-specific rows were persisted for %s", imdbID)
	}
	return nil
}

// parseSeasonEpisodeFallback tries multiple common patterns to extract S/E
func parseSeasonEpisodeFallback(s string) (int, int) {
	// Patterns: S01E02, 1x02, Season 1 Episode 2, S1 E2, Ep02 S01
	reList := []string{
		`(?i)S(\d{1,2})E(\d{1,2})`,
		`(?i)(\d{1,2})x(\d{1,2})`,
		`(?i)Season\s*(\d{1,2}).*Episode\s*(\d{1,2})`,
		`(?i)S\s*(\d{1,2})\s*E\s*(\d{1,2})`,
		`(?i)Ep(?:isode)?\s*(\d{1,2}).*S(?:eason)?\s*(\d{1,2})`,
	}
	for _, pat := range reList {
		re := regexp.MustCompile(pat)
		if m := re.FindStringSubmatch(s); len(m) == 3 {
			sn, _ := strconv.Atoi(m[1])
			ep, _ := strconv.Atoi(m[2])
			// Handle pattern where episode comes first (last pattern)
			if strings.HasPrefix(pat, `(?i)Ep`) {
				// swap
				return ep, sn
			}
			return sn, ep
		}
	}
	return 0, 0
}

// ParseTorrentTitle parses torrent title for metadata
func (ts *TorrentService) ParseTorrentTitle(r *StreamRecord) (*StreamRecord, error) {
	r.TitleInfo = titleparser.Parse(r.Torrent.Title)
	return r, nil
}

// debugStreamRecordLogs logs detailed information about a stream record for series debugging
func (ts *TorrentService) DebugStreamRecordLogs(r *StreamRecord, note string) {
	if r == nil || r.Torrent == nil || r.TitleInfo == nil || r.MetaInfo == nil {
		log.Infof("SeriesDebug: incomplete record - %s", note)
		return
	}
	log.Infof("SeriesDebug: note=%s title=%s filename=%s parsed=%d:%d parsedTitle=%s meta=%s imdb_meta=%d imdb_torrent=%d gid=%x",
		note,
		r.Torrent.Title,
		r.Torrent.FileName,
		r.TitleInfo.FromSeason,
		r.TitleInfo.Episode,
		r.TitleInfo.Title,
		r.MetaInfo.Name,
		r.MetaInfo.IMDBID,
		r.Torrent.Imdb,
		r.Torrent.GID,
	)
}

// LocateMediaFile validates media file size and type
func (ts *TorrentService) LocateMediaFile(r *StreamRecord) ([]*StreamRecord, error) {
	// Use torrent data directly for native streaming
	if r.Torrent.Size >= uint(maxSizeInBytes) || r.Torrent.Size < uint(minSizeInBytes) {
		log.Debugf("Filtered out %s due to size constraints: %s",
			r.Torrent.Title,
			bytesConvert(uint64(r.Torrent.Size)))
		return []*StreamRecord{}, nil
	}

	return []*StreamRecord{r}, nil
}

// Adapter to implement FilterRecord for StreamRecord
type streamRecordFilterAdapter struct {
	r *StreamRecord
}

func (a *streamRecordFilterAdapter) GetTorrent() *prowlarr.Torrent       { return a.r.Torrent }
func (a *streamRecordFilterAdapter) GetTitleInfo() *titleparser.MetaInfo { return a.r.TitleInfo }
func (a *streamRecordFilterAdapter) GetContentType() string              { return a.r.ContentType }
func (a *streamRecordFilterAdapter) GetMetaInfoIMDB() uint {
	if a.r.MetaInfo == nil {
		return 0
	}
	return a.r.MetaInfo.IMDBID
}
func (a *streamRecordFilterAdapter) GetRequestedSeason() int  { return a.r.Season }
func (a *streamRecordFilterAdapter) GetRequestedEpisode() int { return a.r.Episode }

// DownloadBestTorrent sends the best torrent to Transmission for downloading
func (ts *TorrentService) DownloadBestTorrent(infoHash, name string) {
	magnetURL := fmt.Sprintf("magnet:?xt=urn:btih:%s&dn=%s", infoHash, name)
	log.Infof("Downloading torrent: %s", name)

	// Use the Transmission service to send the torrent (includes retry logic)
	err := ts.transmissionService.SendTorrent(magnetURL, name)
	if err != nil {
		log.Errorf("Failed to send torrent to Transmission: %v", err)
	} else {
		log.Infof("Successfully sent torrent to Transmission: %s", name)
	}
}

// DownloadBestTorrentWithTags sends the best torrent to Transmission for downloading with tag filtering
func (ts *TorrentService) DownloadBestTorrentWithTags(record *StreamRecord) {
	if record.Torrent == nil || record.Torrent.InfoHash == "" {
		log.Warnf("Cannot download torrent - missing torrent or infoHash")
		return
	}

	magnetURL := fmt.Sprintf("magnet:?xt=urn:btih:%s&dn=%s", record.Torrent.InfoHash, record.Torrent.Title)
	log.Infof("Downloading torrent: %s", record.Torrent.Title)

	// Refresh indexer tags before download eligibility check
	ts.refreshIndexerTags(record)

	// Get indexer tags as labels
	indexerTags := ts.getIndexerTagLabels(record)

	// Use the Transmission service with tag filtering
	err := ts.transmissionService.SendTorrentWithTags(magnetURL, record.Torrent.Title, indexerTags)
	if err != nil {
		// Check if it's a tag filtering skip (not a real error)
		if strings.Contains(err.Error(), "download skipped due to tag filtering") {
			log.Infof("Skipping torrent download due to tag filtering: %s", record.Torrent.Title)
		} else {
			log.Errorf("Failed to send torrent to Transmission: %v", err)
		}
	} else {
		log.Infof("Successfully sent torrent to Transmission: %s", record.Torrent.Title)
	}
}

// DownloadBestTorrentWithMagnet sends a magnet directly to Transmission (no tag filtering)
func (ts *TorrentService) DownloadBestTorrentWithMagnet(magnetURL, name string) {
	if ts.transmissionService == nil {
		log.Warnf("Transmission service not available")
		return
	}
	ts.transmissionService.SendTorrent(magnetURL, name)
}

// refreshIndexerTags ensures indexer tags are up-to-date before download eligibility check
// Since indexer tags can be changed in Prowlarr at any time, we refresh on each download
func (ts *TorrentService) refreshIndexerTags(record *StreamRecord) {
	if record == nil || record.Torrent == nil {
		return
	}

	indexerID := record.Torrent.IndexerId
	if indexerID == 0 {
		return
	}

	// Always refresh indexer tags when download is triggered to ensure latest from Prowlarr
	log.Debugf("Refreshing indexer tags for indexer ID: %d before download", indexerID)

	// Get fresh indexer data from Prowlarr
	client := record.Prowlarr
	if client == nil {
		client = ts.prowlarrClient
	}

	if client != nil {
		liveIndexers, err := client.GetAllIndexers()
		if err != nil {
			log.Warnf("Failed to refresh indexer data for tags: %v", err)
			return
		}

		// Update cache with fresh data
		if ts.cacheService != nil {
			ts.cacheService.CacheIndexers(liveIndexers)
		}

		// Find and update the record's indexer
		for _, idx := range liveIndexers {
			if idx != nil && idx.ID == indexerID {
				oldTags := []int{}
				if record.Indexer != nil {
					oldTags = record.Indexer.Tags
				}

				record.Indexer = idx
				log.Debugf("Refreshed indexer %d (%s) with tags: %v (was: %v)",
					idx.ID, idx.Name, idx.Tags, oldTags)
				break
			}
		}
	}
}

// getIndexerTagLabels converts indexer tag IDs to tag labels
func (ts *TorrentService) getIndexerTagLabels(record *StreamRecord) []string {
	if record == nil {
		return []string{}
	}
	indexer := record.Indexer
	if indexer == nil || len(indexer.Tags) == 0 {
		indexerID := 0
		if indexer != nil {
			indexerID = indexer.ID
		} else if record.Torrent != nil {
			indexerID = record.Torrent.IndexerId
		}
		if indexerID != 0 {
			if ts.cacheService != nil {
				if cached := ts.cacheService.GetCachedIndexers(); len(cached) > 0 {
					for _, idx := range cached {
						if idx != nil && idx.ID == indexerID && len(idx.Tags) > 0 {
							indexer = idx
							record.Indexer = idx
							break
						}
					}
				}
			}
			if indexer == nil || len(indexer.Tags) == 0 {
				client := record.Prowlarr
				if client == nil {
					client = ts.prowlarrClient
				}
				if client != nil {
					liveIndexers, err := client.GetAllIndexers()
					if err != nil {
						log.Warnf("Failed to refresh indexer info for tag labels: %v", err)
					} else {
						if ts.cacheService != nil {
							ts.cacheService.CacheIndexers(liveIndexers)
						}
						for _, idx := range liveIndexers {
							if idx != nil && idx.ID == indexerID {
								indexer = idx
								record.Indexer = idx
								break
							}
						}
					}
				}
			}
		}
	}
	if indexer == nil || len(indexer.Tags) == 0 {
		return []string{}
	}

	var tagSource *prowlarr.Prowlarr
	if record.Prowlarr != nil {
		tagSource = record.Prowlarr
	} else {
		tagSource = ts.prowlarrClient
	}

	if tagSource == nil {
		log.Warnf("Failed to get tags for filtering: no prowlarr client available")
		return []string{}
	}

	allTags, err := tagSource.GetAllTags()
	if err != nil {
		log.Warnf("Failed to get tags for filtering: %v", err)
		return []string{}
	}
	if ts.cacheService != nil {
		ts.cacheService.CacheTags(allTags)
	}

	// Convert tag IDs to labels
	var tagLabels []string
	for _, tagID := range indexer.Tags {
		for _, tag := range allTags {
			if tag.ID == tagID {
				tagLabels = append(tagLabels, tag.Label)
				break
			}
		}
	}

	return tagLabels
}

// StartTorrentCleanup starts a background service to clean up completed torrents
func (ts *TorrentService) StartTorrentCleanup() {
	// Determine auto-delete enabled (prefer YAML config, then runtime config, then env)
	autoDelete := ts.autoDeleteEnabled
	if !autoDelete {
		// Check YAML config first
		if transmissionConfig, ok := ts.config["transmission"].(map[string]interface{}); ok {
			if autoDeleteStr, ok := transmissionConfig["autoDeleteCompleted"].(string); ok {
				autoDelete = autoDeleteStr == "true"
			}
		}
		// Fallback to environment variables
		if !autoDelete {
			if os.Getenv("AUTO_DELETE_COMPLETED") == "true" || os.Getenv("AUTO_DELETE_TORRENTS") == "true" {
				autoDelete = true
			}
		}
	}
	if !autoDelete {
		log.Infof("Auto-delete disabled - torrents will remain in Transmission after seeding")
		return
	}

	// Determine cleanup interval (prefer YAML config, then runtime config, then env)
	cleanupInterval := ts.cleanupInterval
	if cleanupInterval == 0 {
		// Check YAML config first
		if transmissionConfig, ok := ts.config["transmission"].(map[string]interface{}); ok {
			if cleanupStr, ok := transmissionConfig["cleanupIntervalMinutes"].(string); ok {
				if mins, err := strconv.Atoi(cleanupStr); err == nil && mins > 0 {
					cleanupInterval = time.Duration(mins) * time.Minute
				}
			}
		}
		// Fallback to environment variables
		if cleanupInterval == 0 {
			// Try TORRENT_CLEANUP_INTERVAL as duration string
			if v := os.Getenv("TORRENT_CLEANUP_INTERVAL"); v != "" {
				if d, err := time.ParseDuration(v); err == nil {
					cleanupInterval = d
				}
			}
			// Try CLEANUP_INTERVAL_MINUTES as number of minutes
			if cleanupInterval == 0 {
				if v := os.Getenv("CLEANUP_INTERVAL_MINUTES"); v != "" {
					if mins, err := strconv.Atoi(v); err == nil {
						cleanupInterval = time.Duration(mins) * time.Minute
					}
				}
			}
		}
		if cleanupInterval == 0 {
			cleanupInterval = 30 * time.Minute
		}
	}

	log.Infof("Starting torrent cleanup service - checking every %v", cleanupInterval)

	go func() {
		ticker := time.NewTicker(cleanupInterval)
		defer ticker.Stop()

		for range ticker.C {
			ts.cleanupCompletedTorrents()
		}
	}()
}

// cleanupCompletedTorrents removes torrents that have finished seeding
func (ts *TorrentService) cleanupCompletedTorrents() {
	log.Infof("Starting torrent cleanup check")

	// Get list of all torrents using the service
	torrents, err := ts.transmissionService.GetTorrents()
	if err != nil {
		log.Warnf("Failed to get torrents from Transmission service: %v", err)
		return
	}

	// Get the configured seed ratio limit from Transmission service
	ratioLimit := ts.getSeedRatioLimit()

	// Find torrents that have completed seeding
	var toDelete []int
	for _, torrent := range torrents {
		shouldDelete := false
		deleteReason := ""

		// Check if torrent has reached the ratio limit
		if torrent.UploadRatio >= ratioLimit {
			shouldDelete = true
			deleteReason = fmt.Sprintf("ratio %.2f >= %.2f", torrent.UploadRatio, ratioLimit)
		}

		// Check if torrent is finished (100% downloaded) and not seeding
		if torrent.IsFinished && !isTorrentSeeding(torrent.Status) {
			shouldDelete = true
			if deleteReason != "" {
				deleteReason += " and "
			}
			deleteReason += fmt.Sprintf("finished (status: %d)", torrent.Status)
		}

		if shouldDelete {
			toDelete = append(toDelete, torrent.ID)
			log.Infof("Marking torrent for deletion: %s (%s)", torrent.Name, deleteReason)
		} else {
			log.Debugf("Skipping torrent: %s (status: %d, ratio: %.2f, finished: %t)",
				torrent.Name, torrent.Status, torrent.UploadRatio, torrent.IsFinished)
		}
	}

	// Delete completed torrents using the service
	if len(toDelete) > 0 {
		err = ts.transmissionService.DeleteTorrents(toDelete, true) // Delete data too
		if err != nil {
			log.Errorf("Failed to delete completed torrents: %v", err)
		} else {
			log.Infof("Successfully deleted %d completed torrents", len(toDelete))
		}
	} else {
		log.Infof("No torrents ready for cleanup")
	}
}

// isTorrentSeeding determines if a torrent status indicates it's actively seeding
func isTorrentSeeding(status int) bool {
	// Transmission status codes:
	// 0 = Stopped
	// 1 = Check pending
	// 2 = Checking
	// 3 = Download pending
	// 4 = Downloading
	// 5 = Seed pending
	// 6 = Seeding
	// 7 = No space (stopped)
	// 8 = Error (stopped)
	// Only status 6 (Seeding) indicates active seeding
	return status == 6
}

// getSeedRatioLimit returns the configured seed ratio limit from Transmission service
func (ts *TorrentService) getSeedRatioLimit() float64 {
	// Get the ratio limit from Transmission service
	if ts.transmissionService != nil {
		// Try to get ratio limit from transmission service settings
		// The transmission service stores this as a string, so we need to parse it
		if ratioStr := ts.transmissionService.GetRatioLimit(); ratioStr != "" {
			if ratio, err := strconv.ParseFloat(ratioStr, 64); err == nil && ratio > 0 {
				return ratio
			}
		}
	}

	// Check YAML config
	if transmissionConfig, ok := ts.config["transmission"].(map[string]interface{}); ok {
		if ratioStr, ok := transmissionConfig["seedRatioLimit"].(string); ok {
			if ratio, err := strconv.ParseFloat(ratioStr, 64); err == nil && ratio > 0 {
				return ratio
			}
		}
	}

	// Fallback to environment variable
	if ratioStr := os.Getenv("SEED_RATIO_LIMIT"); ratioStr != "" {
		if ratio, err := strconv.ParseFloat(ratioStr, 64); err == nil && ratio > 0 {
			return ratio
		}
	}

	// Default fallback
	return 2.0
}

// Helper Functions

// generateIndexerSignature creates a unique signature for indexer list
func (ts *TorrentService) generateIndexerSignature(indexers []*prowlarr.Indexer) string {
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
	// Note: Using simple sort since slices.Sort might not be available
	for i := 0; i < len(parts)-1; i++ {
		for j := i + 1; j < len(parts); j++ {
			if parts[i] > parts[j] {
				parts[i], parts[j] = parts[j], parts[i]
			}
		}
	}
	combined := strings.Join(parts, "|")

	// Create hash for compact signature
	return fmt.Sprintf("%x", combined)[:16] // Use first 16 chars
}

// obscureAPIKey is now an alias to the common utility function
func obscureAPIKey(key string) string {
	return utils.ObscureAPIKey(key)
}

// bytesConvert is now an alias to the common utility function
func bytesConvert(bytes uint64) string {
	return utils.BytesConvert(bytes)
}

// buildImprovedSearchQuery creates a more precise search query including year (IMDB ID removed as it reduces results)
func (ts *TorrentService) buildImprovedSearchQuery(title string, year int) string {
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
