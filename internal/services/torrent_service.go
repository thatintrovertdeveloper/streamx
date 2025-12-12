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
	"gitlab.com/dx616b/streamx/internal/config"
	"gitlab.com/dx616b/streamx/internal/database"
	log "gitlab.com/dx616b/streamx/internal/logging"
	appmodel "gitlab.com/dx616b/streamx/internal/model"
	"gitlab.com/dx616b/streamx/internal/prowlarr"
	"gitlab.com/dx616b/streamx/internal/titleparser"
	"gitlab.com/dx616b/streamx/internal/utils"
)

// Size limits are now configured via user config (UserConfig.MinSizeGB / MaxSizeGB)
// Defaults: 0.5GB minimum, 25GB maximum (from config.DefaultUserConfig())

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

// getFilteringService returns the singleton FilteringService instance
func getFilteringService() *FilteringService {
	return GetFilteringService()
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
func (ts *TorrentService) SourceFromContextWithUserData(c *fiber.Ctx, userData interface{}, prowlarrClient *prowlarr.Prowlarr, prowlarrURL, prowlarrAPIKey, decodedContentID string) func() ([]*StreamRecord, error) {
	return func() ([]*StreamRecord, error) {
		// Cast userData to the interface we need
		userDataInterface, ok := userData.(interface {
			GetProwlarrURL() string
			GetProwlarrAPIKey() string
		})
		if !ok {
			return nil, errors.New("invalid user data interface")
		}

		// Use final configuration values (environment + UI overrides)
		finalProwlarrURL := userDataInterface.GetProwlarrURL()
		finalProwlarrAPIKey := userDataInterface.GetProwlarrAPIKey()

		// If UI values are empty, use environment variables
		if finalProwlarrURL == "" && prowlarrURL != "" {
			finalProwlarrURL = prowlarrURL
		}
		if finalProwlarrAPIKey == "" && prowlarrAPIKey != "" {
			finalProwlarrAPIKey = prowlarrAPIKey
		}

		var finalProwlarrClient *prowlarr.Prowlarr

		// Create Prowlarr client with final configuration
		if finalProwlarrURL != "" && finalProwlarrAPIKey != "" {
			finalProwlarrClient = prowlarr.New(finalProwlarrURL, finalProwlarrAPIKey)
			log.Debugf("Config: Using Prowlarr configuration - URL: %s, API Key: %s",
				finalProwlarrURL, utils.ObscureAPIKey(finalProwlarrAPIKey))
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
			base, s, e, ok := utils.ParseContentID(contentID)
			if base != "" {
				baseContentID = base
			}
			if s > 0 {
				season = s
				searchBySeason = true
			}
			if ok {
				episode = e
			}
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

// getYearForCaching gets the year for caching - first from MetaInfo, then from Cinemeta, then from title
func (ts *TorrentService) getYearForCaching(metaInfo *appmodel.MetaInfo, imdbID, contentType, title string, consensusYear int) int {
	// Priority 1: Metadata year (most authoritative - from Cinemeta/Trakt/TMDB)
	if metaInfo != nil && metaInfo.FromYear > 0 {
		if consensusYear > 0 && consensusYear != metaInfo.FromYear {
			log.Debugf("TorrentService: Using metadata year %d (consensus year %d differs, metadata takes priority)", metaInfo.FromYear, consensusYear)
		}
		return metaInfo.FromYear
	}

	// If MetaInfo doesn't have year, fetch from Cinemeta via metadataService
	if ts.metadataService != nil && imdbID != "" {
		meta, err := ts.metadataService.FetchMetaInfo(contentType, imdbID)
		if err == nil && meta != nil && meta.FromYear > 0 {
			if consensusYear > 0 && consensusYear != meta.FromYear {
				log.Debugf("TorrentService: Using Cinemeta year %d (consensus year %d differs, metadata takes priority)", meta.FromYear, consensusYear)
			}
			log.Debugf("TorrentService: Got year %d from Cinemeta for %s %s", meta.FromYear, contentType, imdbID)
			return meta.FromYear
		}
	}

	// Priority 2: Consensus year (from torrent titles - used for filtering)
	if consensusYear > 0 {
		log.Debugf("TorrentService: Using consensus year %d from torrent titles for %s %s", consensusYear, contentType, imdbID)
		return consensusYear
	}

	// Priority 3: Extract year from title (fallback)
	if title != "" {
		year := ExtractYearFromTitle(title)
		if year > 0 {
			log.Debugf("TorrentService: Extracted year %d from title '%s'", year, title)
			return year
		}
	}

	return 0
}

// Note: extractYearFromTitle and parseIMDBIDToUint have been moved to torrent_validation.go for DRY compliance
// Use ExtractYearFromTitle() and ParseIMDBIDToUint() from the shared module

// FetchMetaInfo fetches metadata information for a stream record
func (ts *TorrentService) FetchMetaInfo(r *StreamRecord) (*StreamRecord, error) {
	metaInfo, err := ts.metadataService.FetchMetaInfo(r.ContentType, r.ID)
	if err != nil {
		return nil, err
	}
	r.MetaInfo = metaInfo
	return r, nil
}

// SearchDirectly performs direct search
func (ts *TorrentService) SearchDirectly(r *StreamRecord) ([]*StreamRecord, error) {
	log.Debugf("Pipeline: Starting direct search for %s: %s", r.ContentType, r.MetaInfo.Name)

	log.Debugf("Pipeline: Using all enabled indexers")

	// Check cache first before querying Prowlarr
	if ts.database != nil {
		switch r.ContentType {
		case "movie":
			// Movies use single cache key - validate ID format
			// r.ID should be IMDB ID (tt1234567), not title-based
			if !strings.HasPrefix(r.ID, "tt") && strings.Contains(r.ID, "_") {
				log.Warnf("Pipeline: Movie %s has title-based ID '%s' (expected IMDB ID). This may be legacy data.", r.MetaInfo.Name, r.ID)
			}
			cacheKey := fmt.Sprintf("movie_%s", r.ID)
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
						records = append(records, record)
					}
					return records, nil
				}
			}
		case "series":
			// Series use episode-specific cache keys: series_imdbID_season_episode
			if r.Season > 0 && r.Episode > 0 {
				cacheKey := fmt.Sprintf("series_%s_%d_%d", r.ID, r.Season, r.Episode)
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

	// Search torrents using all indexers
	var torrents []*prowlarr.Torrent

	// Build improved search query with best-effort year for better precision
	// Use getYearForCaching to derive year from MetaInfo, Cinemeta, or title
	title := ""
	if r.MetaInfo != nil && r.MetaInfo.Name != "" {
		title = r.MetaInfo.Name
	} else {
		title = r.ID
	}
	year := ts.getYearForCaching(r.MetaInfo, r.ID, r.ContentType, title, 0)

	// If we inferred a year and MetaInfo doesn't have it yet, propagate it so downstream
	// validation/filtering can also use the year signal.
	if r.MetaInfo != nil && r.MetaInfo.FromYear == 0 && year > 0 {
		r.MetaInfo.FromYear = year
	}

	searchQuery := BuildImprovedSearchQuery(title, year)

	// Search all indexers at once (single API call instead of N calls)
	var err error
	if r.ContentType == "movie" {
		torrents, err = r.Prowlarr.SearchMoviesTorrentsAllIndexers(searchQuery)
	} else {
		torrents, err = r.Prowlarr.SearchSeriesTorrentsAllIndexers(searchQuery)
	}
	if err != nil {
		log.Errorf("Pipeline: Failed to search all indexers: %v", err)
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
			if attemptedLiveIndexerFetch {
				return idx
			}
		}
		if !attemptedLiveIndexerFetch && r != nil && r.Prowlarr != nil {
			attemptedLiveIndexerFetch = true
			liveIndexers, fetchErr := r.Prowlarr.GetAllIndexers()
			if fetchErr != nil {
				log.Warnf("Pipeline: Failed to refresh indexers: %v", fetchErr)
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

	// Convert torrents to stream records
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
			// Accept all torrents from enabled indexers
			newRecord.Indexer = matchedIndexer
		} else {
			log.Debugf("Pipeline: Unable to resolve indexer for torrent %s (indexerId=%d)", torrent.Title, torrent.IndexerId)
			if false {
				// Skip torrents without indexer metadata
				log.Debugf("Pipeline: Skipping torrent %s due to missing indexer metadata", torrent.Title)
				continue
			}
		}
		records = append(records, newRecord)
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

	log.Debugf("Pipeline: Found %d indexers", len(allIndexers))

	log.Debugf("Pipeline: Using all enabled indexers")

	// Filter indexers by enabled status only
	var records []*StreamRecord
	enabledCount := 0

	for _, indexer := range allIndexers {
		if !indexer.Enable {
			log.Debugf("Pipeline: Skipping disabled indexer - %s", indexer.Name)
			continue
		}
		enabledCount++

		log.Debugf("Pipeline: Adding indexer to search queue - %s", indexer.Name)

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

	log.Debugf("Pipeline: Filtering results - %d enabled indexers, %d selected for search", enabledCount, len(records))

	log.Debugf("Pipeline: Created %d search tasks from %d selected indexers", len(records), enabledCount)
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

	log.Debugf("Pipeline: Starting %s search on indexer %s for '%s'", r.ContentType, r.Indexer.Name, r.MetaInfo.Name)

	if r.ContentType == "movie" {
		torrents, err = r.Prowlarr.SearchMovieTorrents(r.Indexer, r.MetaInfo.Name)

		if err != nil {
			log.Errorf("Pipeline: Movie search failed on %s: %v", r.Indexer.Name, err)
			return err
		}

		log.Debugf("Pipeline: Movie search on %s - found %d torrents", r.Indexer.Name, len(torrents))
		sendAllRecords(torrents)
	} else {
		// Search for entire series (all seasons) - much more efficient
		torrents, err = r.Prowlarr.SearchSeriesTorrents(r.Indexer, r.MetaInfo.Name)
		if err != nil {
			log.Errorf("Pipeline: Series search failed on %s: %v", r.Indexer.Name, err)
			return err
		}

		log.Debugf("Pipeline: Series search on %s - found %d torrents", r.Indexer.Name, len(torrents))
		sendAllRecords(torrents)
	}

	log.Debugf("Pipeline: Search completed on %s - total %d torrents processed", r.Indexer.Name, totalRecords)
	return nil
}

// EnrichInfoHash enriches stream records with InfoHash information
func (ts *TorrentService) EnrichInfoHash(r *StreamRecord) ([]*StreamRecord, error) {
	var err error

	if r.Torrent.InfoHash == "" {
		infoHash, err := ts.database.GetInfoHash(r.Torrent.GID.ToString())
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

	err = ts.database.SetInfoHash(r.Torrent.GID.ToString(), r.Torrent.InfoHash)
	if err != nil {
		log.Warnf("Failed to cache InfoHash: %v", err)
	}

	return []*StreamRecord{r}, nil
}

// PersistResults stores canonical cached stream records under normalized keys
// Returns the number of torrents actually stored and any error
// consensusYear: optional consensus year found from torrent titles (0 if not available)
func (ts *TorrentService) PersistResults(contentType, imdbID string, season, episode int, records []*StreamRecord, consensusYear int) (int, error) {
	if ts.database == nil || len(records) == 0 {
		return 0, nil
	}

	// Count InfoHash availability in incoming records
	incomingWithInfoHash := 0
	for _, r := range records {
		if r != nil && r.Torrent != nil && r.Torrent.InfoHash != "" {
			incomingWithInfoHash++
		}
	}
	log.Debugf("PersistResults: Received %d records for %s %s (season=%d, episode=%d), %d already have InfoHash",
		len(records), contentType, imdbID, season, episode, incomingWithInfoHash)

	// Build normalized key
	var cacheKey string
	if contentType == "movie" {
		cacheKey = fmt.Sprintf("movie_%s", imdbID)
	} else if season > 0 && episode > 0 {
		cacheKey = fmt.Sprintf("series_%s_%d_%d", imdbID, season, episode)
	} else if season > 0 {
		cacheKey = fmt.Sprintf("series_%s_%d", imdbID, season)
	} else {
		// For series without season/episode info, skip persistence.
		// Episode-specific entries should be used instead via PersistResultsByEpisode.
		log.Debugf("PersistResults: Skipping ambiguous series-level cache for %s (use PersistResultsByEpisode instead)", imdbID)
		return 0, nil
	}

	// For movies, merge existing cached torrents (if any) with newly found ones
	// before applying filtering and pruning, so we don't lose good historical torrents
	// when indexers are offline or return worse sets.
	if contentType == "movie" && ts.database != nil {
		if existingData, err := ts.database.GetTorrentResults(cacheKey); err == nil && len(existingData) > 0 {
			var existingCanonical []appmodel.CachedStreamRecord
			if jsonErr := json.Unmarshal(existingData, &existingCanonical); jsonErr == nil && len(existingCanonical) > 0 {
				merged := make([]*StreamRecord, 0, len(existingCanonical)+len(records))
				for _, cr := range existingCanonical {
					if cr.Torrent == nil || cr.MetaInfo == nil || cr.TitleInfo == nil {
						continue
					}
					merged = append(merged, &StreamRecord{
						ContentType: contentType,
						ID:          imdbID,
						Season:      season,
						Episode:     episode,
						MetaInfo:    cr.MetaInfo,
						TitleInfo:   cr.TitleInfo,
						Torrent:     cr.Torrent,
					})
				}
				merged = append(merged, records...)

				// Deduplicate merged records by InfoHash (preferred) or GID/Guid
				// This prevents the same torrent from appearing multiple times
				seen := make(map[string]bool)
				deduplicated := make([]*StreamRecord, 0, len(merged))
				duplicateCount := 0

				for _, r := range merged {
					if r.Torrent == nil {
						continue
					}

					// Use InfoHash as primary key for deduplication (most reliable)
					key := ""
					if r.Torrent.InfoHash != "" {
						key = strings.ToLower(r.Torrent.InfoHash)
					} else if len(r.Torrent.GID) > 0 {
						// Fallback to GID if InfoHash not available
						key = r.Torrent.GID.ToString()
					} else if r.Torrent.Guid != "" {
						// Fallback to Guid if neither InfoHash nor GID available
						key = r.Torrent.Guid
					}

					if key == "" {
						// No unique identifier available, keep it (shouldn't happen often)
						deduplicated = append(deduplicated, r)
						continue
					}

					if !seen[key] {
						seen[key] = true
						deduplicated = append(deduplicated, r)
					} else {
						duplicateCount++
					}
				}

				records = deduplicated
				if duplicateCount > 0 {
					log.Debugf("PersistResults: Removed %d duplicate torrents after merging (deduplicated by InfoHash/GID/Guid)", duplicateCount)
				}
				log.Debugf("PersistResults: Merged %d existing torrents with %d new torrents for %s, deduplicated to %d unique torrents",
					len(existingCanonical), len(merged)-len(existingCanonical), cacheKey, len(records))
			}
		}
	}

	// Apply year filtering for movies when merging with existing cache
	// Prefer known year from MetaInfo (from Cinemeta/metadata) over consensus from extracted years
	// This ensures we filter out wrong-year entries from existing cache that may have been stored with incorrect years
	if contentType == "movie" && len(records) > 1 {
		// First, check if we have a known year from MetaInfo (from Cinemeta/metadata service)
		// This is more reliable than extracting from torrent titles
		knownYear := 0
		for _, r := range records {
			if r.MetaInfo != nil && r.MetaInfo.FromYear > 0 {
				if knownYear == 0 {
					knownYear = r.MetaInfo.FromYear
				} else if knownYear != r.MetaInfo.FromYear {
					// If we have conflicting known years, fall back to consensus
					knownYear = 0
					break
				}
			}
		}

		targetYear := knownYear
		cachedRecordsCount := 0
		if targetYear == 0 {
			// No known year available, use consensus from extracted years
			// Convert to CachedStreamRecord for consensus function - only consider records with InfoHash
			cachedRecords := make([]appmodel.CachedStreamRecord, 0, len(records))
			for _, r := range records {
				if r.Torrent != nil && r.Torrent.InfoHash != "" {
					cachedRecords = append(cachedRecords, appmodel.CachedStreamRecord{
						ContentType: r.ContentType,
						ID:          r.ID,
						Season:      r.Season,
						Episode:     r.Episode,
						MetaInfo:    r.MetaInfo,
						TitleInfo:   r.TitleInfo,
						Torrent:     r.Torrent,
					})
				}
			}
			cachedRecordsCount = len(cachedRecords)

			if len(cachedRecords) > 0 {
				targetYear = FindYearConsensusFromRecords(cachedRecords)
			}
		}

		if targetYear > 0 {
			originalCount := len(records)
			// Filter all records by target year (known year or consensus)
			filteredByYear := make([]*StreamRecord, 0, len(records))
			for _, r := range records {
				if r.Torrent == nil {
					continue
				}

				recordYear := 0
				// Try multiple sources for year (same priority as findYearConsensus)
				if r.Torrent.Title != "" {
					recordYear = ExtractYearFromTitle(r.Torrent.Title)
				}
				if recordYear == 0 && r.MetaInfo != nil && r.MetaInfo.FromYear > 0 {
					recordYear = r.MetaInfo.FromYear
				}
				if recordYear == 0 && r.TitleInfo != nil && r.TitleInfo.Title != "" {
					recordYear = ExtractYearFromTitle(r.TitleInfo.Title)
				}

				// Keep record if year matches, or if no year could be extracted
				if recordYear == 0 || recordYear == targetYear {
					filteredByYear = append(filteredByYear, r)
				}
			}
			records = filteredByYear
			if len(records) < originalCount {
				if knownYear > 0 {
					log.Infof("PersistResults: Year filtering - using known year %d from metadata, removed %d records with different years, keeping %d",
						knownYear, originalCount-len(records), len(records))
				} else {
					log.Infof("PersistResults: Year consensus filtering - detected year %d from %d records with InfoHash, removed %d records with different years, keeping %d",
						targetYear, cachedRecordsCount, originalCount-len(records), len(records))
				}
			}
		}
	}

	// Determine per-entry prune config (allow cache-level gating)
	var entryMinSeeders int
	var pruneTopN int
	if ts.cacheService != nil {
		// Use same cacheKey to resolve per-entry config
		// NOTE: getPruneConfigForCacheKey returns (top, minScore, minSeeders)
		top, _, ms := ts.cacheService.getPruneConfigForCacheKey(cacheKey)
		pruneTopN = top
		if ms < 0 {
			entryMinSeeders = ts.cacheService.defaultMinSeeders
		} else {
			entryMinSeeders = ms
		}
	}
	if pruneTopN <= 0 {
		pruneTopN = 5 // Default fallback
		if ts.cacheService != nil {
			pruneTopN = ts.cacheService.GetDefaultPruneTopN()
		}
	}

	// Filter records by minSeeders first
	// TitleInfo is optional - records can be stored even if title parsing failed
	// MetaInfo is required (contains IMDB ID and title from metadata)
	originalCountBeforeMinSeeders := len(records)
	validRecs := make([]*StreamRecord, 0, len(records))
	for _, r := range records {
		if r == nil || r.Torrent == nil || r.MetaInfo == nil {
			continue
		}
		if entryMinSeeders > 0 && int(r.Torrent.Seeders) < entryMinSeeders {
			// skip entries below min seeders
			continue
		}
		validRecs = append(validRecs, r)
	}

	if len(validRecs) < originalCountBeforeMinSeeders {
		log.Infof("PersistResults: MinSeeders filtering (minSeeders=%d) - removed %d records below threshold, keeping %d",
			entryMinSeeders, originalCountBeforeMinSeeders-len(validRecs), len(validRecs))
	}

	if len(validRecs) == 0 {
		return 0, nil
	}

	// For movies, apply same optimization as series: sort by quality, fetch InfoHash top-to-bottom until pruneTopN
	if contentType == "movie" {
		// Get preferred resolution from user config (if available in records)
		preferredResolution := 1080 // Default
		if len(validRecs) > 0 && validRecs[0].UserData != nil {
			if ud, ok := validRecs[0].UserData.(interface{ GetPreferredResolution() string }); ok {
				if v := ud.GetPreferredResolution(); v != "" {
					if n, err := strconv.Atoi(v); err == nil && n > 0 {
						preferredResolution = n
					}
				}
			}
		}

		// Sort movie records by quality (best first)
		adapters := make([]utils.StreamRecordForSorting, 0, len(validRecs))
		for _, r := range validRecs {
			adapters = append(adapters, &streamRecordAdapter{r})
		}
		sorted := utils.SortByQualityScore(adapters, preferredResolution)

		// Convert back to StreamRecord slice
		sortedRecs := make([]*StreamRecord, 0, len(sorted))
		for _, adapter := range sorted {
			if sa, ok := adapter.(*streamRecordAdapter); ok {
				sortedRecs = append(sortedRecs, sa.r)
			}
		}

		// OPTIMIZATION: Fetch InfoHash for movies until we have pruneTopN records WITH InfoHash
		// Process in order (best first) and stop once we have enough
		recordsWithInfoHash := make([]*StreamRecord, 0, pruneTopN)

		// Count how many already have InfoHash before fetching
		alreadyHaveInfoHash := 0
		for _, r := range sortedRecs {
			if r.Torrent != nil && r.Torrent.InfoHash != "" {
				alreadyHaveInfoHash++
			}
		}
		log.Infof("PersistResults: Starting InfoHash fetch for movie %s - %d records to process, %d already have InfoHash, target: %d",
			imdbID, len(sortedRecs), alreadyHaveInfoHash, pruneTopN)

		// Helper function to fetch InfoHash for a record
		fetchInfoHash := func(r *StreamRecord) bool {
			if r == nil || r.Torrent == nil {
				log.Debugf("PersistResults.fetchInfoHash: Record or Torrent is nil")
				return false
			}
			// Skip if already has InfoHash
			if r.Torrent.InfoHash != "" {
				return true
			}
			// Try cached InfoHash first (fast)
			if ts.database != nil {
				if cachedInfoHash, err := ts.database.GetInfoHash(r.Torrent.GID.ToString()); err == nil {
					r.Torrent.InfoHash = cachedInfoHash
					log.Debugf("PersistResults.fetchInfoHash: Found cached InfoHash for GID=%s", r.Torrent.GID)
					return true
				}
			}
			// Fetch from Prowlarr if available
			prowlarrClient := r.Prowlarr
			if prowlarrClient == nil {
				prowlarrClient = ts.prowlarrClient
			}
			if prowlarrClient != nil {
				enrichedTorrent, err := prowlarrClient.FetchInfoHash(r.Torrent)
				if err == nil && enrichedTorrent.InfoHash != "" {
					r.Torrent.InfoHash = enrichedTorrent.InfoHash
					// Cache for future use
					if ts.database != nil {
						ts.database.SetInfoHash(r.Torrent.GID.ToString(), r.Torrent.InfoHash)
					}
					log.Debugf("PersistResults.fetchInfoHash: Successfully fetched InfoHash from Prowlarr for GID=%s", r.Torrent.GID)
					return true
				} else if err != nil {
					log.Debugf("PersistResults.fetchInfoHash: Prowlarr FetchInfoHash failed for GID=%s: %v", r.Torrent.GID, err)
				} else {
					log.Debugf("PersistResults.fetchInfoHash: Prowlarr FetchInfoHash returned empty InfoHash for GID=%s", r.Torrent.GID)
				}
			} else {
				log.Debugf("PersistResults.fetchInfoHash: No Prowlarr client available for GID=%s", r.Torrent.GID)
			}
			return false
		}

		for i := 0; i < len(sortedRecs) && len(recordsWithInfoHash) < pruneTopN; i++ {
			// Skip if already has InfoHash (from normalization or cache)
			if sortedRecs[i].Torrent.InfoHash != "" {
				recordsWithInfoHash = append(recordsWithInfoHash, sortedRecs[i])
				log.Debugf("PersistResults: Record %d/%d already has InfoHash for movie %s", i+1, len(sortedRecs), imdbID)
				continue
			}

			// Fetch InfoHash for this record
			if fetchInfoHash(sortedRecs[i]) {
				recordsWithInfoHash = append(recordsWithInfoHash, sortedRecs[i])
				log.Debugf("PersistResults: Successfully fetched InfoHash for record %d/%d for movie %s", i+1, len(sortedRecs), imdbID)
			} else {
				log.Debugf("PersistResults: Failed to fetch InfoHash for record %d/%d (GID=%s, Title=%s) for movie %s",
					i+1, len(sortedRecs), sortedRecs[i].Torrent.GID, sortedRecs[i].Torrent.Title, imdbID)
			}
			// If fetch failed, continue to next record
		}

		// Log InfoHash fetch results
		fetchedCount := len(recordsWithInfoHash) - alreadyHaveInfoHash
		log.Infof("PersistResults: InfoHash fetch complete for movie %s - %d records with InfoHash (%d already had it, %d fetched, %d failed)",
			imdbID, len(recordsWithInfoHash), alreadyHaveInfoHash, fetchedCount, len(sortedRecs)-len(recordsWithInfoHash))

		if len(recordsWithInfoHash) == 0 {
			// Enhanced diagnostic logging
			prowlarrAvailable := ts.prowlarrClient != nil
			log.Warnf("PersistResults: No records with InfoHash for movie %s - tried %d records, skipping persistence", imdbID, len(sortedRecs))
			log.Warnf("PersistResults: Diagnostic - Prowlarr client available: %v, Database available: %v", prowlarrAvailable, ts.database != nil)
			if len(sortedRecs) > 0 && sortedRecs[0].Torrent != nil {
				// Check if Prowlarr client is set on records
				hasProwlarrOnRecord := false
				if sortedRecs[0].Prowlarr != nil {
					hasProwlarrOnRecord = true
				}
				log.Warnf("PersistResults: Sample record - GID: %s, Title: %s, HasInfoHash: %v, HasProwlarrClient: %v",
					sortedRecs[0].Torrent.GID, sortedRecs[0].Torrent.Title, sortedRecs[0].Torrent.InfoHash != "", hasProwlarrOnRecord)
			}
			return 0, nil
		}

		// Build canonical records from records WITH InfoHash
		canonical := make([]appmodel.CachedStreamRecord, 0, len(recordsWithInfoHash))
		for _, r := range recordsWithInfoHash {
			canonical = append(canonical, appmodel.CachedStreamRecord{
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
			})
		}

		data, err := json.Marshal(canonical)
		if err != nil {
			return 0, err
		}
		title := canonical[0].MetaInfo.Name
		// Year priority: metadata (from Cinemeta/Trakt/TMDB) > consensus (from torrent titles) > title extraction
		// Consensus year is passed from caller if found during filtering
		year := ts.getYearForCaching(canonical[0].MetaInfo, imdbID, contentType, title, consensusYear)
		if err := ts.database.SetTorrentResultsWithYear(cacheKey, imdbID, title, contentType, year, data); err != nil {
			log.Warnf("PersistResults: failed to persist %s: %v", cacheKey, err)
			return 0, err
		}
		log.Infof("PersistResults: stored %d torrents with InfoHash under %s (target was %d, had %d total)",
			len(canonical), cacheKey, pruneTopN, len(sortedRecs))

		// Skip manual WAL checkpoint - handled by background scheduler every 5 minutes
		return len(canonical), nil
	}

	// For non-movie content (series with season/episode), use original behavior
	canonical := make([]appmodel.CachedStreamRecord, 0, len(validRecs))
	for _, r := range validRecs {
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
		return 0, nil
	}
	data, err := json.Marshal(canonical)
	if err != nil {
		return 0, err
	}
	title := canonical[0].MetaInfo.Name
	// Year for movies/series comes from metadata/Cinemeta (via IMDB ID), not from torrent titles
	// Torrent year is parsed from torrent titles separately and compared during cleanup
	year := ts.getYearForCaching(canonical[0].MetaInfo, imdbID, contentType, title, 0)
	err = ts.database.SetTorrentResultsWithYear(cacheKey, imdbID, title, contentType, year, data)
	if err != nil {
		return 0, err
	}

	// Skip manual WAL checkpoint - handled by background scheduler every 5 minutes
	return len(canonical), nil
}

// PersistResultsByEpisode groups series records by parsed season/episode and persists each group under its own key.
// For movies, falls back to PersistResults.
// Returns the total number of torrents actually stored across all episodes and any error
func (ts *TorrentService) PersistResultsByEpisode(contentType, imdbID string, records []*StreamRecord) (int, error) {
	if ts.database == nil || len(records) == 0 {
		return 0, nil
	}
	if contentType == "movie" {
		return ts.PersistResults("movie", imdbID, 0, 0, records, 0) // No consensus year for PersistResultsByEpisode path
	}

	// Parse expected IMDB ID for validation
	expectedIMDBInt := ParseIMDBIDToUint(imdbID)

	// Group by (season, episode) using TitleInfo if available; fallback to record.Season/Episode or regex on titles
	type key struct{ s, e int }
	groups := make(map[key][]*StreamRecord)
	filteredCount := 0
	for _, r := range records {
		if r == nil || r.Torrent == nil || r.MetaInfo == nil {
			continue
		}

		// Validate that torrent belongs to the correct series (IMDB ID match)
		if expectedIMDBInt > 0 && r.MetaInfo.IMDBID > 0 {
			if r.MetaInfo.IMDBID != expectedIMDBInt {
				filteredCount++
				log.Debugf("PersistResultsByEpisode: Filtering out torrent '%s' - IMDB ID mismatch (expected: tt%d, got: tt%d)",
					r.Torrent.Title, expectedIMDBInt, r.MetaInfo.IMDBID)
				continue
			}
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

	if filteredCount > 0 {
		log.Infof("PersistResultsByEpisode: Filtered out %d torrents with incorrect IMDB ID for %s", filteredCount, imdbID)
	}
	// If no grouping info, or all groups are incomplete, do not persist ambiguous series-level results
	if len(groups) == 0 {
		// nothing to persist by episode
		return 0, nil
	}

	// Get pruneTopN configuration (applies per episode)
	pruneTopN := 5 // Default fallback
	if ts.cacheService != nil {
		pruneTopN = ts.cacheService.GetDefaultPruneTopN()
	}

	// Track total count of torrents stored across all episodes
	var totalStored int

	// Helper function to fetch InfoHash for a record
	fetchInfoHash := func(r *StreamRecord) bool {
		if r == nil || r.Torrent == nil {
			log.Debugf("PersistResultsByEpisode.fetchInfoHash: Record or Torrent is nil")
			return false
		}
		// Skip if already has InfoHash
		if r.Torrent.InfoHash != "" {
			return true
		}
		// Try cached InfoHash first (fast)
		if ts.database != nil {
			if cachedInfoHash, err := ts.database.GetInfoHash(r.Torrent.GID.ToString()); err == nil {
				r.Torrent.InfoHash = cachedInfoHash
				log.Debugf("PersistResultsByEpisode.fetchInfoHash: Found cached InfoHash for GID=%s", r.Torrent.GID)
				return true
			}
		}
		// Fetch from Prowlarr if available
		prowlarrClient := r.Prowlarr
		if prowlarrClient == nil {
			prowlarrClient = ts.prowlarrClient
		}
		if prowlarrClient != nil {
			enrichedTorrent, err := prowlarrClient.FetchInfoHash(r.Torrent)
			if err == nil && enrichedTorrent.InfoHash != "" {
				r.Torrent.InfoHash = enrichedTorrent.InfoHash
				// Cache for future use
				if ts.database != nil {
					ts.database.SetInfoHash(r.Torrent.GID.ToString(), r.Torrent.InfoHash)
				}
				log.Debugf("PersistResultsByEpisode.fetchInfoHash: Successfully fetched InfoHash from Prowlarr for GID=%s", r.Torrent.GID)
				return true
			} else if err != nil {
				log.Debugf("PersistResultsByEpisode.fetchInfoHash: Prowlarr FetchInfoHash failed for GID=%s: %v", r.Torrent.GID, err)
			} else {
				log.Debugf("PersistResultsByEpisode.fetchInfoHash: Prowlarr FetchInfoHash returned empty InfoHash for GID=%s", r.Torrent.GID)
			}
		} else {
			log.Debugf("PersistResultsByEpisode.fetchInfoHash: No Prowlarr client available for GID=%s", r.Torrent.GID)
		}
		return false
	}

	for k, recs := range groups {
		// Skip ambiguous groups without explicit season+episode
		if k.s <= 0 || k.e <= 0 {
			continue
		}

		cacheKey := fmt.Sprintf("series_%s_%d_%d", imdbID, k.s, k.e)

		// Merge existing cached torrents for this episode (if any) with newly found ones
		// before applying filtering/pruning, so historical good torrents are not lost
		// when indexers are offline or return worse results.
		if ts.database != nil {
			if existingData, err := ts.database.GetTorrentResults(cacheKey); err == nil && len(existingData) > 0 {
				var existingCanonical []appmodel.CachedStreamRecord
				if jsonErr := json.Unmarshal(existingData, &existingCanonical); jsonErr == nil && len(existingCanonical) > 0 {
					merged := make([]*StreamRecord, 0, len(existingCanonical)+len(recs))
					existingFilteredCount := 0
					for _, cr := range existingCanonical {
						if cr.Torrent == nil || cr.MetaInfo == nil || cr.TitleInfo == nil {
							continue
						}
						// Validate that existing cached torrent belongs to the correct series (IMDB ID match)
						if expectedIMDBInt > 0 && cr.MetaInfo.IMDBID > 0 {
							if cr.MetaInfo.IMDBID != expectedIMDBInt {
								existingFilteredCount++
								log.Debugf("PersistResultsByEpisode: Filtering out existing cached torrent '%s' - IMDB ID mismatch (expected: tt%d, got: tt%d)",
									cr.Torrent.Title, expectedIMDBInt, cr.MetaInfo.IMDBID)
								continue
							}
						}
						merged = append(merged, &StreamRecord{
							ContentType: contentType,
							ID:          imdbID,
							Season:      cr.Season,
							Episode:     cr.Episode,
							MetaInfo:    cr.MetaInfo,
							TitleInfo:   cr.TitleInfo,
							Torrent:     cr.Torrent,
						})
					}
					if existingFilteredCount > 0 {
						log.Infof("PersistResultsByEpisode: Filtered out %d existing cached torrents with incorrect IMDB ID for %s", existingFilteredCount, cacheKey)
					}
					merged = append(merged, recs...)
					recs = merged
					log.Debugf("PersistResultsByEpisode: Merged %d existing torrents with %d new torrents for %s",
						len(existingCanonical)-existingFilteredCount, len(recs)-(len(existingCanonical)-existingFilteredCount), cacheKey)
				}
			}
		}

		// Filter records for this episode (apply minSeeders)
		validRecs := make([]*StreamRecord, 0, len(recs))

		// Get per-entry minSeeders
		_, _, entryMinSeeders := 0, -1.0, -1
		if ts.cacheService != nil {
			_, _, entryMinSeeders = ts.cacheService.getPruneConfigForCacheKey(cacheKey)
			if entryMinSeeders < 0 {
				entryMinSeeders = ts.cacheService.defaultMinSeeders
			}
		}

		for _, r := range recs {
			if r == nil || r.Torrent == nil || r.MetaInfo == nil || r.TitleInfo == nil {
				continue
			}
			// Apply minSeeders gating
			if entryMinSeeders > 0 && int(r.Torrent.Seeders) < entryMinSeeders {
				continue
			}
			validRecs = append(validRecs, r)
		}

		if len(validRecs) == 0 {
			continue
		}

		// Get preferred resolution from user config (if available in records)
		preferredResolution := 1080 // Default
		if len(validRecs) > 0 && validRecs[0].UserData != nil {
			if ud, ok := validRecs[0].UserData.(interface{ GetPreferredResolution() string }); ok {
				if v := ud.GetPreferredResolution(); v != "" {
					if n, err := strconv.Atoi(v); err == nil && n > 0 {
						preferredResolution = n
					}
				}
			}
		}

		// Sort episode records by series quality score (prioritizes episode matching)
		adapters := make([]utils.StreamRecordForSorting, 0, len(validRecs))
		for _, r := range validRecs {
			adapters = append(adapters, &episodeStreamRecordAdapter{r})
		}
		// Use SortBySeriesQualityScore for series episodes to prioritize exact episode matches
		sorted := utils.SortBySeriesQualityScore(adapters, k.s, k.e, preferredResolution)

		// Convert back to StreamRecord slice
		sortedRecs := make([]*StreamRecord, 0, len(sorted))
		for _, adapter := range sorted {
			if sa, ok := adapter.(*episodeStreamRecordAdapter); ok {
				sortedRecs = append(sortedRecs, sa.r)
			}
		}

		// OPTIMIZATION: Fetch InfoHash for this episode until we have pruneTopN records WITH InfoHash
		// Process in order (best first) and stop once we have enough
		recordsWithInfoHash := make([]*StreamRecord, 0, pruneTopN)

		// Count how many already have InfoHash before fetching
		alreadyHaveInfoHash := 0
		for _, r := range sortedRecs {
			if r.Torrent != nil && r.Torrent.InfoHash != "" {
				alreadyHaveInfoHash++
			}
		}
		log.Infof("PersistResultsByEpisode: Starting InfoHash fetch for %s S%02dE%02d - %d records to process, %d already have InfoHash, target: %d",
			imdbID, k.s, k.e, len(sortedRecs), alreadyHaveInfoHash, pruneTopN)

		for i := 0; i < len(sortedRecs) && len(recordsWithInfoHash) < pruneTopN; i++ {
			// Skip if already has InfoHash (from normalization or cache)
			if sortedRecs[i].Torrent.InfoHash != "" {
				recordsWithInfoHash = append(recordsWithInfoHash, sortedRecs[i])
				log.Debugf("PersistResultsByEpisode: Record %d/%d already has InfoHash for %s S%02dE%02d", i+1, len(sortedRecs), imdbID, k.s, k.e)
				continue
			}

			// Fetch InfoHash for this record
			if fetchInfoHash(sortedRecs[i]) {
				recordsWithInfoHash = append(recordsWithInfoHash, sortedRecs[i])
				log.Debugf("PersistResultsByEpisode: Successfully fetched InfoHash for record %d/%d for %s S%02dE%02d", i+1, len(sortedRecs), imdbID, k.s, k.e)
			} else {
				log.Debugf("PersistResultsByEpisode: Failed to fetch InfoHash for record %d/%d (GID=%s, Title=%s) for %s S%02dE%02d",
					i+1, len(sortedRecs), sortedRecs[i].Torrent.GID, sortedRecs[i].Torrent.Title, imdbID, k.s, k.e)
			}
			// If fetch failed, continue to next record
		}

		// Log InfoHash fetch results
		fetchedCount := len(recordsWithInfoHash) - alreadyHaveInfoHash
		log.Infof("PersistResultsByEpisode: InfoHash fetch complete for %s S%02dE%02d - %d records with InfoHash (%d already had it, %d fetched, %d failed)",
			imdbID, k.s, k.e, len(recordsWithInfoHash), alreadyHaveInfoHash, fetchedCount, len(sortedRecs)-len(recordsWithInfoHash))

		if len(recordsWithInfoHash) == 0 {
			// Enhanced diagnostic logging
			prowlarrAvailable := ts.prowlarrClient != nil
			log.Warnf("PersistResultsByEpisode: No records with InfoHash for %s S%02dE%02d - tried %d records, skipping persistence", imdbID, k.s, k.e, len(sortedRecs))
			log.Warnf("PersistResultsByEpisode: Diagnostic - Prowlarr client available: %v, Database available: %v", prowlarrAvailable, ts.database != nil)
			if len(sortedRecs) > 0 && sortedRecs[0].Torrent != nil {
				// Check if Prowlarr client is set on records
				hasProwlarrOnRecord := false
				if sortedRecs[0].Prowlarr != nil {
					hasProwlarrOnRecord = true
				}
				log.Warnf("PersistResultsByEpisode: Sample record - GID: %s, Title: %s, HasInfoHash: %v, HasProwlarrClient: %v",
					sortedRecs[0].Torrent.GID, sortedRecs[0].Torrent.Title, sortedRecs[0].Torrent.InfoHash != "", hasProwlarrOnRecord)
			}
			continue
		}

		// Build canonical records from records WITH InfoHash
		canonical := make([]appmodel.CachedStreamRecord, 0, len(recordsWithInfoHash))
		for _, r := range recordsWithInfoHash {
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

		data, err := json.Marshal(canonical)
		if err != nil {
			log.Warnf("PersistResultsByEpisode: failed to marshal %s: %v", cacheKey, err)
			continue
		}

		// Build an episode-specific title so DB and UI can recognize episode rows
		seriesTitle := canonical[0].MetaInfo.Name
		if seriesTitle == "" {
			seriesTitle = imdbID
		}
		title := fmt.Sprintf("%s S%02dE%02d", seriesTitle, k.s, k.e)
		// Year for movies/series comes from metadata/Cinemeta (via IMDB ID), not from torrent titles
		// Torrent year is parsed from torrent titles separately and compared during cleanup
		year := ts.getYearForCaching(canonical[0].MetaInfo, imdbID, "series", title, 0)

		if err := ts.database.SetTorrentResultsWithYear(cacheKey, imdbID, title, "series", year, data); err != nil {
			log.Warnf("PersistResultsByEpisode: failed to persist %s: %v", cacheKey, err)
		} else {
			log.Infof("PersistResultsByEpisode: stored %d torrents with InfoHash under %s (target was %d, had %d total)",
				len(canonical), cacheKey, pruneTopN, len(sortedRecs))
			totalStored += len(canonical)
		}
	}
	if totalStored == 0 {
		if len(records) > 0 {
			log.Warnf("PersistResultsByEpisode: no episode-specific rows were persisted for %s (had %d input records)", imdbID, len(records))
			// Return error if we had records but nothing was persisted
			return 0, fmt.Errorf("no records persisted for %s (all filtered out or missing InfoHash)", imdbID)
		}
		log.Debugf("PersistResultsByEpisode: no episode-specific rows were persisted for %s (no input records)", imdbID)
	}
	return totalStored, nil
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

// DebugStreamRecordLogs is deprecated - verbose logging removed to reduce log bloat
// Kept for compatibility but does nothing
func (ts *TorrentService) DebugStreamRecordLogs(r *StreamRecord, note string) {
	// No-op - verbose logging removed
}

// LocateMediaFile validates media file size and type
func (ts *TorrentService) LocateMediaFile(r *StreamRecord) ([]*StreamRecord, error) {
	// Get size limits from user config (source of truth)
	var minSizeBytes, maxSizeBytes uint64

	// Try to get from UserData if available
	if r.UserData != nil {
		if ud, ok := r.UserData.(interface {
			GetMinSize() string
			GetMaxSize() string
		}); ok {
			minSizeGB, _ := strconv.ParseFloat(ud.GetMinSize(), 64)
			maxSizeGB, _ := strconv.ParseFloat(ud.GetMaxSize(), 64)

			// Use UserConfig defaults if not configured
			if minSizeGB <= 0 {
				minSizeGB = 0.5 // User config default
			}
			if maxSizeGB <= 0 {
				maxSizeGB = 25.0 // User config default
			}

			minSizeBytes = uint64(minSizeGB * 1024 * 1024 * 1024)
			maxSizeBytes = uint64(maxSizeGB * 1024 * 1024 * 1024)
		}
	}

	// Fallback to UserConfig defaults if UserData not available
	if minSizeBytes == 0 && maxSizeBytes == 0 {
		defaultConfig := config.DefaultUserConfig()
		minSizeBytes = uint64(defaultConfig.MinSizeGB * 1024 * 1024 * 1024)
		maxSizeBytes = uint64(defaultConfig.MaxSizeGB * 1024 * 1024 * 1024)
	}

	// Use torrent data directly for native streaming
	if r.Torrent.Size >= uint(maxSizeBytes) || r.Torrent.Size < uint(minSizeBytes) {
		log.Debugf("Filtered out %s due to size constraints: %s (limits: %.1fGB - %.1fGB)",
			r.Torrent.Title,
			utils.BytesConvert(uint64(r.Torrent.Size)),
			float64(minSizeBytes)/(1024*1024*1024),
			float64(maxSizeBytes)/(1024*1024*1024))
		return []*StreamRecord{}, nil
	}

	return []*StreamRecord{r}, nil
}

// streamRecordAdapter adapts StreamRecord for sorting in PersistResults (for movies)
type streamRecordAdapter struct {
	r *StreamRecord
}

func (a *streamRecordAdapter) GetTorrent() *prowlarr.Torrent       { return a.r.Torrent }
func (a *streamRecordAdapter) GetTitleInfo() *titleparser.MetaInfo { return a.r.TitleInfo }

// episodeStreamRecordAdapter adapts StreamRecord for sorting in PersistResultsByEpisode
type episodeStreamRecordAdapter struct {
	r *StreamRecord
}

func (a *episodeStreamRecordAdapter) GetTorrent() *prowlarr.Torrent       { return a.r.Torrent }
func (a *episodeStreamRecordAdapter) GetTitleInfo() *titleparser.MetaInfo { return a.r.TitleInfo }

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

// DownloadBestTorrentFromRecord sends the best torrent to Transmission for downloading
func (ts *TorrentService) DownloadBestTorrentFromRecord(record *StreamRecord) {
	if record.Torrent == nil || record.Torrent.InfoHash == "" {
		log.Warnf("Cannot download torrent - missing torrent or infoHash")
		return
	}

	magnetURL := fmt.Sprintf("magnet:?xt=urn:btih:%s&dn=%s", record.Torrent.InfoHash, record.Torrent.Title)
	log.Infof("Downloading torrent: %s", record.Torrent.Title)

	if ts.transmissionService == nil {
		log.Warnf("Transmission service not available")
		return
	}

	if err := ts.transmissionService.SendTorrent(magnetURL, record.Torrent.Title); err != nil {
		log.Errorf("Failed to send torrent to Transmission: %v", err)
	} else {
		log.Infof("Successfully sent torrent to Transmission: %s", record.Torrent.Title)
	}
}

// DownloadBestTorrentWithMagnet sends a magnet directly to Transmission
func (ts *TorrentService) DownloadBestTorrentWithMagnet(magnetURL, name string) {
	if ts.transmissionService == nil {
		log.Warnf("Transmission service not available")
		return
	}
	ts.transmissionService.SendTorrent(magnetURL, name)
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
