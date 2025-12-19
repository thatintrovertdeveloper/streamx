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

	// Get pruneTopN configuration
	var pruneTopN int
	if ts.cacheService != nil {
		top, _, _ := ts.cacheService.getPruneConfigForCacheKey(cacheKey)
		pruneTopN = top
	}
	if pruneTopN <= 0 {
		pruneTopN = 5 // Default fallback
		if ts.cacheService != nil {
			pruneTopN = ts.cacheService.GetDefaultPruneTopN()
		}
	}

	// Step 1: Merge topN new torrents (with InfoHash) with existing cached torrents
	// Records passed to PersistResults are already sorted and have InfoHash for topN
	validRecs := records // New torrents (already sorted, topN with InfoHash)
	existingRecordsKept := 0 // Track how many existing records were kept after merge
	
	if contentType == "movie" && ts.database != nil {
		if existingData, err := ts.database.GetTorrentResults(cacheKey); err == nil && len(existingData) > 0 {
			var existingCanonical []appmodel.CachedStreamRecord
			if jsonErr := json.Unmarshal(existingData, &existingCanonical); jsonErr == nil && len(existingCanonical) > 0 {
				// Add existing torrents
				merged := make([]*StreamRecord, 0, len(existingCanonical)+len(validRecs))
				existingWithInfoHash := 0
				for _, cr := range existingCanonical {
					if cr.Torrent == nil || cr.MetaInfo == nil || cr.TitleInfo == nil {
						continue
					}
					// Only merge existing records that have InfoHash (filter → sort → check for infohash → store until topN)
					if cr.Torrent.InfoHash == "" {
						continue
					}
					existingWithInfoHash++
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
				existingCount := len(merged)
				merged = append(merged, validRecs...)

				// Deduplicate merged records by InfoHash (preferred) or GID/Guid
				// Prefer new records over existing ones by keeping the last occurrence of each key
				// This ensures newly fetched data takes precedence during cache updates
				keyToRecord := make(map[string]*StreamRecord)
				recordsWithoutKey := make([]*StreamRecord, 0)
				duplicateCount := 0

				// Build map keeping last occurrence of each key (new records come after existing)
				for _, r := range merged {
					if r == nil || r.Torrent == nil {
						continue
					}

					// Use InfoHash as primary key for deduplication (most reliable)
					key := ""
					if r.Torrent.InfoHash != "" {
						key = strings.ToLower(r.Torrent.InfoHash)
					} else if len(r.Torrent.GID) > 0 {
						key = r.Torrent.GID.ToString()
					} else if r.Torrent.Guid != "" {
						key = r.Torrent.Guid
					}

					if key == "" {
						// No key - add to separate list
						recordsWithoutKey = append(recordsWithoutKey, r)
						continue
					}

					if _, exists := keyToRecord[key]; exists {
						// Duplicate found - replace with newer record (last occurrence wins)
						duplicateCount++
					}
					// Always update to keep the last occurrence
					keyToRecord[key] = r
				}

				// Build deduplicated list in original order (existing first, then new)
				deduplicated := make([]*StreamRecord, 0, len(keyToRecord)+len(recordsWithoutKey))
				newRecordsKept := 0
				existingRecordsKept = 0
				seenKeys := make(map[string]bool)

				// Add existing records first (only if not replaced by new ones)
				for i := 0; i < existingCount && i < len(merged); i++ {
					r := merged[i]
					if r == nil || r.Torrent == nil {
						continue
					}
					key := ""
					if r.Torrent.InfoHash != "" {
						key = strings.ToLower(r.Torrent.InfoHash)
					} else if len(r.Torrent.GID) > 0 {
						key = r.Torrent.GID.ToString()
					} else if r.Torrent.Guid != "" {
						key = r.Torrent.Guid
					}
					if key != "" {
						// Only add if this is the record we kept (last occurrence)
						if keptRecord := keyToRecord[key]; keptRecord == r {
							if !seenKeys[key] {
								deduplicated = append(deduplicated, r)
								existingRecordsKept++
								seenKeys[key] = true
							}
						}
					}
				}

				// Add new records (these replace any existing duplicates)
				for i := existingCount; i < len(merged); i++ {
					r := merged[i]
					if r == nil || r.Torrent == nil {
						continue
					}
					key := ""
					if r.Torrent.InfoHash != "" {
						key = strings.ToLower(r.Torrent.InfoHash)
					} else if len(r.Torrent.GID) > 0 {
						key = r.Torrent.GID.ToString()
					} else if r.Torrent.Guid != "" {
						key = r.Torrent.Guid
					}
					if key != "" {
						// Only add if this is the record we kept (last occurrence)
						if keptRecord := keyToRecord[key]; keptRecord == r {
							if !seenKeys[key] {
								deduplicated = append(deduplicated, r)
								newRecordsKept++
								seenKeys[key] = true
							}
						}
					}
				}

				// Add records without keys at the end
				deduplicated = append(deduplicated, recordsWithoutKey...)
				for _, r := range recordsWithoutKey {
					// Determine if it's existing or new by checking position in original merged array
					for i, orig := range merged {
						if orig == r {
							if i < existingCount {
								existingRecordsKept++
							} else {
								newRecordsKept++
							}
							break
						}
					}
				}

				validRecs = deduplicated
				if duplicateCount > 0 {
					log.Infof("PersistResults: Merged %d existing torrents (%d with InfoHash) with %d new torrents for %s, removed %d duplicates, kept %d existing + %d new = %d total unique",
						len(existingCanonical), existingWithInfoHash, len(records), cacheKey, duplicateCount, existingRecordsKept, newRecordsKept, len(validRecs))
				} else {
					log.Infof("PersistResults: Merged %d existing torrents (%d with InfoHash) with %d new torrents for %s, no duplicates, total unique: %d",
						len(existingCanonical), existingWithInfoHash, len(records), cacheKey, len(validRecs))
				}
			}
		} else {
			log.Infof("PersistResults: No existing torrents found in cache for %s, using %d new torrents", cacheKey, len(records))
		}
	}

	if len(validRecs) == 0 {
		return 0, nil
	}

	// Step 2: Re-sort the merged list using user's SortMethod
	if contentType == "movie" && ts.cacheService != nil {
		pipeline := ts.cacheService.GetFilteringPipeline()
		if pipeline != nil {
			// Convert to FilterRecord for sorting
			filterRecords := make([]FilterRecord, 0, len(validRecs))
			for _, r := range validRecs {
				filterRecords = append(filterRecords, &streamRecordFilterAdapter{r: r, contentType: contentType})
			}

			// Re-sort using pipeline (respects user's SortMethod)
			options := PreCachingOptions()
			options.ContentID = imdbID
			options.ContentType = contentType
			options.LogFiltering = false

			beforeSortCount := len(validRecs)
			sortedRecords := pipeline.ApplyQualityScoringAndSorting(filterRecords, options)

			// Convert back to StreamRecord
			validRecs = make([]*StreamRecord, 0, len(sortedRecords))
			typeConversionFailures := 0
			for _, record := range sortedRecords {
				if adapter, ok := record.(*streamRecordFilterAdapter); ok {
					validRecs = append(validRecs, adapter.r)
				} else {
					typeConversionFailures++
				}
			}
			if typeConversionFailures > 0 {
				log.Warnf("PersistResults: Failed to convert %d records back to StreamRecord after re-sorting for %s (type assertion failed)", typeConversionFailures, imdbID)
			}
			if len(validRecs) != beforeSortCount {
				log.Infof("PersistResults: Re-sorted %d records for %s, result: %d records (%d type conversion failures)", 
					beforeSortCount, imdbID, len(validRecs), typeConversionFailures)
			}
			if len(validRecs) == 0 {
				log.Warnf("PersistResults: Re-sorting removed all records for %s (input had %d records, %d type conversion failures)", imdbID, len(sortedRecords), typeConversionFailures)
				return 0, nil
			}
			if len(validRecs) < len(sortedRecords) {
				log.Warnf("PersistResults: Re-sorting reduced record count from %d to %d for %s (%d type conversion failures)", len(sortedRecords), len(validRecs), imdbID, typeConversionFailures)
			}
		}
	}

	// Step 3: Prune the merged and sorted list to topN (keeping the best overall torrents)
	// After merging existing + new torrents and re-sorting, we keep only the topN best regardless of origin
	beforePruneCount := len(validRecs)
	if len(validRecs) > pruneTopN {
		validRecs = validRecs[:pruneTopN]
		log.Infof("PersistResults: Pruned merged and sorted list from %d to top %d best records for %s (existing kept=%d before merge, now keeping top %d overall)", 
			beforePruneCount, pruneTopN, imdbID, existingRecordsKept, pruneTopN)
	} else if len(validRecs) < pruneTopN {
		log.Infof("PersistResults: Only %d records available after merge and sort (less than target %d) for %s", len(validRecs), pruneTopN, imdbID)
	}

	// Build canonical records from topN best overall (InfoHash already fetched before merging)
	// Final validation: Filter to only records that actually have InfoHash before storing
	// This ensures we follow the correct pipeline: filter → sort → check for infohash → store until topN
	validatedRecs := make([]*StreamRecord, 0, len(validRecs))
	for _, r := range validRecs {
		if r != nil && r.Torrent != nil && r.Torrent.InfoHash != "" {
			validatedRecs = append(validatedRecs, r)
		}
	}
	
	if len(validatedRecs) < len(validRecs) {
		log.Warnf("PersistResults: Filtered out %d records without InfoHash for %s (had %d, now %d valid)", 
			len(validRecs)-len(validatedRecs), cacheKey, len(validRecs), len(validatedRecs))
	}
	
	canonical := make([]appmodel.CachedStreamRecord, 0, len(validatedRecs))
	for _, r := range validatedRecs {
		// Double-check InfoHash is present before adding to canonical (defensive check)
		if r == nil || r.Torrent == nil || r.Torrent.InfoHash == "" {
			log.Warnf("PersistResults: Skipping record without InfoHash during canonical build (should not happen after validation)")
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
		log.Warnf("PersistResults: No records with InfoHash to store for %s after validation", cacheKey)
		return 0, nil
	}
	data, err := json.Marshal(canonical)
	if err != nil {
		return 0, err
	}
	title := canonical[0].MetaInfo.Name
	// Year for movies/series comes from metadata/Cinemeta (via IMDB ID), not from torrent titles
	// Torrent year is parsed from torrent titles separately and compared during cleanup
	year := ts.getYearForCaching(canonical[0].MetaInfo, imdbID, contentType, title, consensusYear)
	err = ts.database.SetTorrentResultsWithYear(cacheKey, imdbID, title, contentType, year, data)
	if err != nil {
		return 0, err
	}
	// Final verification: all canonical records should have InfoHash (defensive check)
	withInfoHashCount := 0
	for _, cr := range canonical {
		if cr.Torrent != nil && cr.Torrent.InfoHash != "" {
			withInfoHashCount++
		}
	}
	if withInfoHashCount < len(canonical) {
		log.Errorf("PersistResults: CRITICAL - stored %d torrents under %s but only %d have InfoHash (missing: %d) - this should not happen!",
			len(canonical), cacheKey, withInfoHashCount, len(canonical)-withInfoHashCount)
	} else {
		log.Infof("PersistResults: stored %d torrents with InfoHash under %s (target was %d)",
			len(canonical), cacheKey, pruneTopN)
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

	for k, recs := range groups {
		// Skip ambiguous groups without explicit season+episode
		if k.s <= 0 || k.e <= 0 {
			continue
		}

		cacheKey := fmt.Sprintf("series_%s_%d_%d", imdbID, k.s, k.e)

		// Get pruneTopN configuration (applies per episode)
		episodePruneTopN := pruneTopN
		if ts.cacheService != nil {
			if top, _, _ := ts.cacheService.getPruneConfigForCacheKey(cacheKey); top > 0 {
				episodePruneTopN = top
			}
		}

		// Step 1: Filter and sort new torrents by user preference (before merging with existing)
		// This ensures we fetch InfoHash only for torrents that pass user filters (seeders, quality, etc.)
		newRecsSorted := recs
		if ts.cacheService != nil {
			pipeline := ts.cacheService.GetFilteringPipeline()
			if pipeline != nil {
				// Convert to FilterRecord for pipeline processing
				filterRecords := make([]FilterRecord, 0, len(recs))
				for _, r := range recs {
					if r == nil || r.Torrent == nil || r.MetaInfo == nil || r.TitleInfo == nil {
						continue
					}
					filterRecords = append(filterRecords, &streamRecordFilterAdapter{r: r, contentType: contentType})
				}

				// Apply filtering AND sorting (ProcessTorrents applies filters, then sorts)
				options := PreCachingOptions()
				options.ContentID = BuildSeriesContentID(imdbID, k.s, k.e) // Use proper series ContentID format
				options.ContentType = "series"
				options.LogFiltering = true // Log filtering to see what's being filtered out
				options.ApplyUserFiltering = true // Apply seeders, quality, resolution filters
				options.ApplyFallback = false // Don't use fallback - if nothing passes filters, return empty

				beforeFilterCount := len(filterRecords)
				result := pipeline.ProcessTorrents(filterRecords, options)
				filteredAndSortedRecords := result.FilteredRecords

				// Convert back to StreamRecord slice
				newRecsSorted = make([]*StreamRecord, 0, len(filteredAndSortedRecords))
				for _, record := range filteredAndSortedRecords {
					if adapter, ok := record.(*streamRecordFilterAdapter); ok {
						newRecsSorted = append(newRecsSorted, adapter.r)
					}
				}
				log.Infof("PersistResultsByEpisode: Filtered and sorted %d → %d new torrents for %s S%02dE%02d (filtered out: %d)", 
					beforeFilterCount, len(newRecsSorted), imdbID, k.s, k.e, beforeFilterCount-len(newRecsSorted))
			}
		}

		// Step 2: Fetch InfoHash for topN new torrents (starting from top, going down)
		// Use the helper function from CacheRequestService pattern
		newRecsWithInfoHash := make([]*StreamRecord, 0, episodePruneTopN)
		processedAlreadyHad := 0
		processedFetched := 0
		processedFailed := 0

		fetchInfoHash := func(r *StreamRecord) bool {
			if r == nil || r.Torrent == nil {
				return false
			}
			if r.Torrent.InfoHash != "" {
				return true
			}
			if ts.database != nil {
				if cachedInfoHash, err := ts.database.GetInfoHash(r.Torrent.GID.ToString()); err == nil && cachedInfoHash != "" {
					r.Torrent.InfoHash = cachedInfoHash
					return true
				}
			}
			prowlarrClient := r.Prowlarr
			if prowlarrClient == nil {
				prowlarrClient = ts.prowlarrClient
			}
			if prowlarrClient != nil {
				enrichedTorrent, err := prowlarrClient.FetchInfoHash(r.Torrent)
				if err == nil && enrichedTorrent.InfoHash != "" {
					r.Torrent.InfoHash = enrichedTorrent.InfoHash
					if ts.database != nil {
						ts.database.SetInfoHash(r.Torrent.GID.ToString(), r.Torrent.InfoHash)
					}
					return true
				}
			}
			return false
		}

		// Fetch InfoHash for up to 3x episodePruneTopN (or all if fewer) to allow fair comparison with existing
		// After merging with existing and re-sorting, we'll keep only the topN best overall
		targetFetchCount := episodePruneTopN * 3
		if targetFetchCount > len(newRecsSorted) {
			targetFetchCount = len(newRecsSorted)
		}
		
		for i := 0; i < len(newRecsSorted) && len(newRecsWithInfoHash) < targetFetchCount; i++ {
			if newRecsSorted[i].Torrent != nil && newRecsSorted[i].Torrent.InfoHash != "" {
				newRecsWithInfoHash = append(newRecsWithInfoHash, newRecsSorted[i])
				processedAlreadyHad++
				continue
			}

			if fetchInfoHash(newRecsSorted[i]) {
				// Validate InfoHash was actually set before adding (filter → sort → check for infohash → store until topN)
				if newRecsSorted[i].Torrent != nil && newRecsSorted[i].Torrent.InfoHash != "" {
					newRecsWithInfoHash = append(newRecsWithInfoHash, newRecsSorted[i])
					processedFetched++
				} else {
					processedFailed++
				}
			} else {
				processedFailed++
			}
		}

		log.Infof("PersistResultsByEpisode: Fetched InfoHash for up to %d new torrents (target %dx pruneTopN=%d) for %s S%02dE%02d - %d records with InfoHash (%d already had it, %d fetched, %d failed)",
			targetFetchCount, 3, episodePruneTopN, imdbID, k.s, k.e, len(newRecsWithInfoHash), processedAlreadyHad, processedFetched, processedFailed)

		// Step 3: Merge all new torrents (with InfoHash) with existing cached torrents
		// We'll merge all new with all existing, then sort and keep topN best overall
		recs = newRecsWithInfoHash // Use all new torrents with InfoHash for merging
		existingRecordsKept := 0 // Track how many existing records were kept after merge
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
						// Only merge existing records that have InfoHash (filter → sort → check for infohash → store until topN)
						if cr.Torrent.InfoHash == "" {
							continue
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
					existingCount := len(merged)
					existingWithInfoHash := 0
					for _, cr := range existingCanonical {
						if cr.Torrent != nil && cr.Torrent.InfoHash != "" {
							existingWithInfoHash++
						}
					}
					merged = append(merged, recs...)

					// Deduplicate merged records by InfoHash (preferred) or GID/Guid
					// Prefer new records over existing ones by keeping the last occurrence of each key
					// This ensures newly fetched data takes precedence during cache updates
					keyToRecord := make(map[string]*StreamRecord)
					recordsWithoutKey := make([]*StreamRecord, 0)
					duplicateCount := 0

					// Build map keeping last occurrence of each key (new records come after existing)
					for _, r := range merged {
						if r == nil || r.Torrent == nil {
							continue
						}

						// Use InfoHash as primary key for deduplication (most reliable)
						key := ""
						if r.Torrent.InfoHash != "" {
							key = strings.ToLower(r.Torrent.InfoHash)
						} else if len(r.Torrent.GID) > 0 {
							key = r.Torrent.GID.ToString()
						} else if r.Torrent.Guid != "" {
							key = r.Torrent.Guid
						}

						if key == "" {
							// No key - add to separate list
							recordsWithoutKey = append(recordsWithoutKey, r)
							continue
						}

						if _, exists := keyToRecord[key]; exists {
							// Duplicate found - replace with newer record (last occurrence wins)
							duplicateCount++
						}
						// Always update to keep the last occurrence
						keyToRecord[key] = r
					}

					// Build deduplicated list in original order (existing first, then new)
					deduplicated := make([]*StreamRecord, 0, len(keyToRecord)+len(recordsWithoutKey))
					newRecordsKept := 0
					existingRecordsKept = 0
					seenKeys := make(map[string]bool)

					// Add existing records first (only if not replaced by new ones)
					for i := 0; i < existingCount && i < len(merged); i++ {
						r := merged[i]
						if r == nil || r.Torrent == nil {
							continue
						}
						key := ""
						if r.Torrent.InfoHash != "" {
							key = strings.ToLower(r.Torrent.InfoHash)
						} else if len(r.Torrent.GID) > 0 {
							key = r.Torrent.GID.ToString()
						} else if r.Torrent.Guid != "" {
							key = r.Torrent.Guid
						}
						if key != "" {
							// Only add if this is the record we kept (last occurrence)
							if keptRecord := keyToRecord[key]; keptRecord == r {
								if !seenKeys[key] {
									deduplicated = append(deduplicated, r)
									existingRecordsKept++
									seenKeys[key] = true
								}
							}
						}
					}

					// Add new records (these replace any existing duplicates)
					for i := existingCount; i < len(merged); i++ {
						r := merged[i]
						if r == nil || r.Torrent == nil {
							continue
						}
						key := ""
						if r.Torrent.InfoHash != "" {
							key = strings.ToLower(r.Torrent.InfoHash)
						} else if len(r.Torrent.GID) > 0 {
							key = r.Torrent.GID.ToString()
						} else if r.Torrent.Guid != "" {
							key = r.Torrent.Guid
						}
						if key != "" {
							// Only add if this is the record we kept (last occurrence)
							if keptRecord := keyToRecord[key]; keptRecord == r {
								if !seenKeys[key] {
									deduplicated = append(deduplicated, r)
									newRecordsKept++
									seenKeys[key] = true
								}
							}
						}
					}

					// Add records without keys at the end
					deduplicated = append(deduplicated, recordsWithoutKey...)
					for _, r := range recordsWithoutKey {
						// Determine if it's existing or new by checking position in original merged array
						for i, orig := range merged {
							if orig == r {
								if i < existingCount {
									existingRecordsKept++
								} else {
									newRecordsKept++
								}
								break
							}
						}
					}

					recs = deduplicated
					if duplicateCount > 0 {
						log.Infof("PersistResultsByEpisode: Merged %d existing torrents (%d with InfoHash) with %d new torrents for %s S%02dE%02d, removed %d duplicates, kept %d existing + %d new = %d total unique",
							len(existingCanonical)-existingFilteredCount, existingWithInfoHash, len(newRecsWithInfoHash), imdbID, k.s, k.e, duplicateCount, existingRecordsKept, newRecordsKept, len(recs))
					} else {
						log.Infof("PersistResultsByEpisode: Merged %d existing torrents (%d with InfoHash) with %d new torrents for %s S%02dE%02d, no duplicates, total unique: %d",
							len(existingCanonical)-existingFilteredCount, existingWithInfoHash, len(newRecsWithInfoHash), imdbID, k.s, k.e, len(recs))
					}
				} else {
					log.Infof("PersistResultsByEpisode: No existing torrents found in cache for %s S%02dE%02d, using %d new torrents", cacheKey, k.s, k.e, len(recs))
				}
			}
		}

		// Step 4: Re-filter and re-sort the merged list (existing + new) using user's filters and SortMethod
		// This ensures existing cached torrents that no longer meet criteria (e.g., dropped to 0 seeders) are removed
		validRecs := recs
		if ts.cacheService != nil {
			pipeline := ts.cacheService.GetFilteringPipeline()
			if pipeline != nil {
				// Convert to FilterRecord for pipeline processing
				filterRecords := make([]FilterRecord, 0, len(validRecs))
				for _, r := range validRecs {
					if r == nil || r.Torrent == nil || r.MetaInfo == nil || r.TitleInfo == nil {
						continue
					}
					filterRecords = append(filterRecords, &streamRecordFilterAdapter{r: r, contentType: contentType})
				}

				// Re-filter and re-sort merged list (applies current user filters to both existing and new torrents)
				options := PreCachingOptions()
				options.ContentID = BuildSeriesContentID(imdbID, k.s, k.e) // Use proper series ContentID format
				options.ContentType = "series"
				options.LogFiltering = true // Log to see what's being filtered out
				options.ApplyUserFiltering = true // Apply seeders, quality, resolution filters
				options.ApplyFallback = false // Don't use fallback - if nothing passes filters, return empty

				beforeFilterCount := len(validRecs)
				result := pipeline.ProcessTorrents(filterRecords, options)
				sortedRecords := result.FilteredRecords

				// Convert back to StreamRecord
				validRecs = make([]*StreamRecord, 0, len(sortedRecords))
				typeConversionFailures := 0
				for _, record := range sortedRecords {
					if adapter, ok := record.(*streamRecordFilterAdapter); ok {
						validRecs = append(validRecs, adapter.r)
					} else {
						typeConversionFailures++
					}
				}
				if typeConversionFailures > 0 {
					log.Warnf("PersistResultsByEpisode: Failed to convert %d records back to StreamRecord after re-sorting for %s S%02dE%02d (type assertion failed)", typeConversionFailures, imdbID, k.s, k.e)
				}
				if len(validRecs) != beforeFilterCount {
					log.Infof("PersistResultsByEpisode: Re-filtered and re-sorted %d → %d records for %s S%02dE%02d (filtered out: %d, type conversion failures: %d)", 
						beforeFilterCount, len(validRecs), imdbID, k.s, k.e, beforeFilterCount-len(validRecs), typeConversionFailures)
				}
				if len(validRecs) == 0 {
					log.Warnf("PersistResultsByEpisode: Re-filtering removed all records for %s S%02dE%02d (input had %d records, %d type conversion failures)", imdbID, k.s, k.e, len(sortedRecords), typeConversionFailures)
					continue
				}
				if len(validRecs) < len(sortedRecords) {
					log.Warnf("PersistResultsByEpisode: Re-filtering reduced record count from %d to %d for %s S%02dE%02d (%d type conversion failures)", len(sortedRecords), len(validRecs), imdbID, k.s, k.e, typeConversionFailures)
				}
			}
		}

		// Step 5: Prune the merged and sorted list to topN (keeping the best overall torrents)
		// After merging existing + new torrents and re-sorting, we keep only the topN best regardless of origin
		beforePruneCount := len(validRecs)
		if len(validRecs) > episodePruneTopN {
			validRecs = validRecs[:episodePruneTopN]
			log.Infof("PersistResultsByEpisode: Pruned merged and sorted list from %d to top %d best records for %s S%02dE%02d (existing kept=%d before merge, now keeping top %d overall)", 
				beforePruneCount, episodePruneTopN, imdbID, k.s, k.e, existingRecordsKept, episodePruneTopN)
		} else if len(validRecs) < episodePruneTopN {
			log.Infof("PersistResultsByEpisode: Only %d records available after merge and sort (less than target %d) for %s S%02dE%02d", len(validRecs), episodePruneTopN, imdbID, k.s, k.e)
		}

		// Build canonical records from topN best overall (InfoHash already fetched earlier for new torrents)
		// Final validation: Filter to only records that actually have InfoHash before storing
		// This ensures we follow the correct pipeline: filter → sort → check for infohash → store until topN
		recordsWithInfoHash := make([]*StreamRecord, 0, len(validRecs))
		for _, r := range validRecs {
			if r != nil && r.Torrent != nil && r.Torrent.InfoHash != "" {
				recordsWithInfoHash = append(recordsWithInfoHash, r)
			}
		}
		
		if len(recordsWithInfoHash) < len(validRecs) {
			log.Warnf("PersistResultsByEpisode: Filtered out %d records without InfoHash for %s S%02dE%02d (had %d, now %d valid)", 
				len(validRecs)-len(recordsWithInfoHash), imdbID, k.s, k.e, len(validRecs), len(recordsWithInfoHash))
		}

		if len(recordsWithInfoHash) == 0 {
			log.Warnf("PersistResultsByEpisode: No records to persist for %s S%02dE%02d after filtering and merging", imdbID, k.s, k.e)
			continue
		}

		// Build canonical records from records WITH InfoHash
		canonical := make([]appmodel.CachedStreamRecord, 0, len(recordsWithInfoHash))
		for _, r := range recordsWithInfoHash {
			// Double-check InfoHash is present before adding to canonical (defensive check)
			if r == nil || r.Torrent == nil || r.Torrent.InfoHash == "" {
				log.Warnf("PersistResultsByEpisode: Skipping record without InfoHash during canonical build for %s S%02dE%02d (should not happen after validation)", imdbID, k.s, k.e)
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
			// Final verification: all canonical records should have InfoHash (defensive check)
			withInfoHashCount := 0
			for _, cr := range canonical {
				if cr.Torrent != nil && cr.Torrent.InfoHash != "" {
					withInfoHashCount++
				}
			}
			if withInfoHashCount < len(canonical) {
				log.Errorf("PersistResultsByEpisode: CRITICAL - stored %d torrents under %s but only %d have InfoHash (missing: %d) - this should not happen!",
					len(canonical), cacheKey, withInfoHashCount, len(canonical)-withInfoHashCount)
			} else {
				log.Infof("PersistResultsByEpisode: stored %d torrents with InfoHash under %s (target was %d)",
					len(canonical), cacheKey, episodePruneTopN)
			}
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
		`(?i)S(\d{1,2})E(\d{1,3})`,
		`(?i)(\d{1,2})x(\d{1,3})`,
		`(?i)Season\s*(\d{1,2}).*Episode\s*(\d{1,3})`,
		`(?i)S\s*(\d{1,2})\s*E\s*(\d{1,3})`,
		`(?i)Ep(?:isode)?\s*(\d{1,3}).*S(?:eason)?\s*(\d{1,2})`,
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

