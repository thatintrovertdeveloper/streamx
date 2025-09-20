package addon

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/adrg/strutil/metrics"
	"github.com/dbytex91/streamx/internal/cinemeta"
	"github.com/dbytex91/streamx/internal/model"
	"github.com/dbytex91/streamx/internal/pipe"
	"github.com/dbytex91/streamx/internal/prowlarr"
	"github.com/dbytex91/streamx/internal/titleparser"
	"github.com/coocood/freecache"
	"github.com/gofiber/fiber/v2"
	"github.com/gofiber/fiber/v2/log"
)

const (
	cacheSize           = 50 * 1024 * 1024 // 50MB
	downloadURLExpiry   = 5 * 60
	maxTitleDistance    = 5
	maxStreamsResult    = 5
	infoHashCacheExpiry = 24 * 60 * 60 // 1 day
	maxSizeInBytes      = 30 * 1 << 30 // 30GB
	minSizeInBytes      = 100 * 1 << 20 // 100MB
)

var (
	mediaContainerExtensions = []string{
		"mkv",
		"mk3d",
		"mp4",
		"m4v",
		"mov",
		"avi",
	}

	nonWordCharacter = regexp.MustCompile(`[^a-zA-Z0-9]+`)

	resolutionName = map[int]string{
		2160: "4K",
		1080: "1080p",
		720:  "720p",
		480:  "480p",
		360:  "360p",
		0:    "Unknown",
	}

	avoidQualities = []string{
		"cam", "camrip", "telesync", "tsrip", "hdcam", "tc", "ppvrip", "r5", "vhsscr",
	}
)

// obscureAPIKey obscures sensitive API keys for logging
func obscureAPIKey(key string) string {
	if key == "" {
		return ""
	}
	if len(key) <= 8 {
		return "***"
	}
	return key[:4] + "..." + key[len(key)-4:]
}

// Addon implements a Stremio addon
type Addon struct {
	id          string
	name        string
	version     string
	description string

	cinemetaClient *cinemeta.CineMeta
	prowlarrClient *prowlarr.Prowlarr
	prowlarrURL    string
	prowlarrAPIKey string
	prowlarrTags   string
	cache          *freecache.Cache
}

type Option func(*Addon)

type GetStreamsResponse struct {
	Streams []StreamItem `json:"streams"`
}

type streamRecord struct {
	ContentType    ContentType
	ID             string
	Season         int
	Episode        int
	BaseURL        string
	RemoteAddress  string
	MetaInfo       *model.MetaInfo
	TitleInfo      *titleparser.MetaInfo
	Indexer        *prowlarr.Indexer
	Torrent        *prowlarr.Torrent
	SearchBySeason bool
	Prowlarr       *prowlarr.Prowlarr
	UserData       *UserData
}

func New(opts ...Option) *Addon {
	log.Infof("Addon: Initializing StreamX addon")
	
	addon := &Addon{
		description:    "Advanced torrent streaming addon with Prowlarr integration",
		cinemetaClient: cinemeta.New(),
		cache:          freecache.NewCache(cacheSize),
	}

	log.Infof("Addon: Applying %d configuration options", len(opts))
	for _, opt := range opts {
		opt(addon)
	}

	// Prowlarr must be configured via environment variables
	// If not configured via environment, users can still configure via UI
	if addon.prowlarrClient == nil {
		log.Warn("Addon: Prowlarr not configured via environment variables. Users must configure via UI.")
	} else {
		log.Infof("Addon: Prowlarr client initialized successfully")
	}

	// Start torrent cleanup service
	log.Infof("Addon: Starting background services")
	
	// Start Transmission settings sync service (will retry until successful)
	go addon.startTransmissionSettingsSync()
	
	addon.startTorrentCleanup()

	log.Infof("Addon: StreamX addon initialization completed")
	return addon
}

func (add *Addon) HandleGetManifest(c *fiber.Ctx) error {
	// Check if this is the base route (/manifest.json) or userData route (/:userData/manifest.json)
	userDataRaw := c.Params("userData")
	
	var configRequired bool
	
	if userDataRaw == "" {
		// Base route - only require configuration if no environment clients are available
		configRequired = add.prowlarrClient == nil
	} else {
		// userData route - try to parse userData
		_, err := parseUserData(add, c)
		configRequired = err != nil
	}

	manifest := &Manifest{
		ID:          add.id,
		Name:        add.name,
		Description: add.description,
		Version:     add.version,
		ResourceItems: []ResourceItem{
			{
				Name:       ResourceStream,
				Types:      []ContentType{ContentTypeMovie, ContentTypeSeries},
				IDPrefixes: []string{"tt"},
			},
		},
		Types:      []ContentType{ContentTypeMovie, ContentTypeSeries},
		Catalogs:   []CatalogItem{},
		IDPrefixes: []string{"tt"},
		Logo:       c.BaseURL() + "/logo",
		BehaviorHints: &BehaviorHints{
			Configurable:          true,
			ConfigurationRequired: configRequired,
		},
	}

	return c.JSON(manifest)
}

func (add *Addon) HandleLogo(c *fiber.Ctx) error {
	// Set content type for SVG
	c.Set("Content-Type", "image/svg+xml")
	c.Set("Cache-Control", "public, max-age=86400") // Cache for 24 hours
	
	// Serve the static logo file
	return c.SendFile("/bin/logo.svg")
}

func (add *Addon) HandleDownload(c *fiber.Ctx) error {
	return c.Status(400).JSON(fiber.Map{
		"error": "Download endpoint not supported in this version.",
	})
}

func (add *Addon) HandleGetStreams(c *fiber.Ctx) error {
	contentType := c.Params("type")
	contentID := c.Params("id")
	userDataRaw := c.Params("userData")
	
	log.Infof("Request: Stream request for %s ID: %s (userData: %t)", contentType, contentID, userDataRaw != "")
	
	var userData *UserData
	var err error
	
	if userDataRaw == "" {
		// Base route - use environment configuration if available
		if add.prowlarrClient != nil {
			log.Infof("Config: Using environment configuration with optimized default settings")
			userData = NewUserDataWithDefaults()
		} else {
			log.Warnf("Config: No environment configuration available, requiring UI setup")
			return c.Status(400).JSON(fiber.Map{
				"error": "Configuration required. Please configure the addon.",
			})
		}
	} else {
		// userData route - parse userData
		log.Infof("Config: Parsing user-provided configuration data")
		userData, err = parseUserData(add, c)
		if err != nil {
			log.Errorf("Config: Failed to parse user data: %v", err)
			return c.Status(400).JSON(fiber.Map{
				"error": "Invalid configuration data.",
			})
		}
		log.Infof("Config: User configuration loaded successfully")
	}
	
	p := pipe.New(add.sourceFromContextWithUserData(c, userData))

	p.Map(add.fetchMetaInfo)
	p.FanOut(add.fanOutToAllIndexers, pipe.Concurrency[streamRecord](25))
	p.Channel(add.searchForTorrents)
	p.Map(add.parseTorrentTitle)
	p.Map(func(r *streamRecord) (*streamRecord, error) {
		log.Infof("Pipeline: Parsed torrent - %s [%s] Size: %s Seeders: %d", 
			r.TitleInfo.Title, formatResolution(r.TitleInfo.Resolution), 
			bytesConvert(uint64(r.Torrent.Size)), r.Torrent.Seeders)
		return r, nil
	})
	p.Filter(add.createExcludeTorrentsFilter())
	p.Map(func(r *streamRecord) (*streamRecord, error) {
		log.Infof("Pipeline: Quality filter passed - %s", r.TitleInfo.Title)
		return r, nil
	})
	// Sorting is now handled in groupByResolution
	p.FanOut(add.enrichInfoHash, pipe.Concurrency[streamRecord](100))
	p.Map(func(r *streamRecord) (*streamRecord, error) {
		if r.Torrent.InfoHash != "" {
			log.Infof("Pipeline: InfoHash enriched - %s [%s]", r.TitleInfo.Title, r.Torrent.InfoHash[:16]+"...")
		}
		return r, nil
	})
	p.Filter(deduplicateTorrent())
	p.Map(func(r *streamRecord) (*streamRecord, error) {
		log.Infof("Pipeline: Deduplication passed - %s", r.TitleInfo.Title)
		return r, nil
	})
	p.FanOut(add.locateMediaFile, pipe.Concurrency[streamRecord](50))
	p.Map(func(r *streamRecord) (*streamRecord, error) {
		log.Infof("Pipeline: Final stage completed - %s ready for streaming", r.TitleInfo.Title)
		return r, nil
	})

	// Get user-configured timeout
	timeoutSeconds, err := strconv.Atoi(userData.SearchTimeout)
	if err != nil || timeoutSeconds < 10 || timeoutSeconds > 120 {
		timeoutSeconds = 60 // Increased default fallback for better results
	}
	
	log.Infof("Pipeline: Starting pipeline execution with %ds timeout", timeoutSeconds)
	records := add.sinkResultsWithTimeout(p, time.Duration(timeoutSeconds)*time.Second)
	log.Infof("Pipeline: Pipeline execution completed - collected %d records", len(records))
	
	// Apply user-selected sorting method
	sortMethod := userData.SortMethod
	if sortMethod == "" {
		sortMethod = "quality" // Default to quality score
	}
	
	if sortMethod == "quality" {
		records = sortByQualityScore(records)
		log.Infof("Pipeline: Sorting completed - %d records sorted by quality score", len(records))
	} else {
		records = groupByResolution(records, 3)
		log.Infof("Pipeline: Sorting completed - %d records sorted by resolution diversity", len(records))
	}
	log.Infof("Pipeline: Generating stream items from %d filtered records", len(records))
	
	results := make([]StreamItem, 0, maxStreamsResult)
	for i, r := range records {
		var streamItem StreamItem
		
		// Use native Stremio torrent streaming
		streamItem = StreamItem{
			Name:      formatStreamName(r.TitleInfo),
			Title:     formatStreamTitle(r.TitleInfo, uint64(r.Torrent.Size), r.Torrent.Seeders, r.Indexer.Name),
			InfoHash:  r.Torrent.InfoHash,
			FileIndex: 0,
			BehaviorHints: &StreamBehaviorHints{
				VideoSize: uint64(r.Torrent.Size),
				FileName:  r.Torrent.FileName,
			},
		}

		log.Infof("Pipeline: Created stream %d - %s [%s] %s", 
			i+1, r.TitleInfo.Title, formatResolution(r.TitleInfo.Resolution), bytesConvert(uint64(r.Torrent.Size)))
		
		results = append(results, streamItem)

		if len(results) == maxStreamsResult {
			log.Infof("Pipeline: Reached maximum streams limit (%d), stopping", maxStreamsResult)
			break
		}
	}
	
	log.Infof("Pipeline: Final result - returning %d streams to Stremio", len(results))

	// Download the best (top) filtered torrent if downloads are enabled
	if os.Getenv("ENABLE_DOWNLOADS") == "true" && len(results) > 0 {
		bestStream := results[0]
		if bestStream.InfoHash != "" {
			log.Infof("Auto-downloading best stream: %s (InfoHash: %s)", bestStream.Name, bestStream.InfoHash)
			go add.downloadBestTorrent(bestStream.InfoHash, bestStream.Name)
		}
	}

	c.Response().Header.Add("Cache-control", "max-age=1800, public, stale-while-revalidate=604800, stale-if-error=604800")
	return c.JSON(GetStreamsResponse{
		Streams: results,
	})
}

func (add *Addon) sourceFromContext(c *fiber.Ctx) func() ([]*streamRecord, error) {
	return func() ([]*streamRecord, error) {
		userData, err := parseUserData(add, c)
		if err != nil {
			return nil, errors.New("invalid user data")
		}
		return add.sourceFromContextWithUserData(c, userData)()
	}
}

func (add *Addon) sourceFromContextWithUserData(c *fiber.Ctx, userData *UserData) func() ([]*streamRecord, error) {
	return func() ([]*streamRecord, error) {

		// Use final configuration values (environment + UI overrides)
		finalProwlarrURL := userData.ProwlarrURL
		finalProwlarrAPIKey := userData.ProwlarrAPIKey
		finalProwlarrTags := userData.ProwlarrTags
	// If UI values are empty, use environment variables
	if finalProwlarrURL == "" && add.prowlarrURL != "" {
		finalProwlarrURL = add.prowlarrURL
	}
	if finalProwlarrAPIKey == "" && add.prowlarrAPIKey != "" {
		finalProwlarrAPIKey = add.prowlarrAPIKey
	}
	if finalProwlarrTags == "" && add.prowlarrTags != "" {
		finalProwlarrTags = add.prowlarrTags
	}
		
		var prowlarrClient *prowlarr.Prowlarr
		if finalProwlarrURL != "" && finalProwlarrAPIKey != "" {
			prowlarrClient = prowlarr.New(finalProwlarrURL, finalProwlarrAPIKey)
		}

		id := c.Params("id")
		season := 0
		episode := 0
		contentType := ContentType(c.Params("type"))
		if contentType == ContentTypeSeries {
			tokens := strings.Split(id, "%3A")
			if len(tokens) != 3 {
				return nil, errors.New("invalid stremio id")
			}
			id = tokens[0]
			season, _ = strconv.Atoi(tokens[1])
			episode, _ = strconv.Atoi(tokens[2])
		}

		// Update userData with final configuration values
		finalUserData := *userData
		finalUserData.ProwlarrTags = finalProwlarrTags
		
		return []*streamRecord{{
			ContentType:   contentType,
			ID:            id,
			Season:        season,
			Episode:       episode,
			BaseURL:       c.BaseURL(),
			RemoteAddress: c.Context().RemoteIP().String(),
			Prowlarr:      prowlarrClient,
			UserData:      &finalUserData, // Add final user data to stream record
		}}, nil
	}
}

func (add *Addon) fetchMetaInfo(r *streamRecord) (*streamRecord, error) {
	log.Infof("Pipeline: Fetching metadata for %s ID: %s", r.ContentType, r.ID)
	
	switch r.ContentType {
	case ContentTypeMovie:
		resp, err := add.cinemetaClient.GetMovieById(r.ID)
		if err != nil {
			log.Warnf("Pipeline: Failed to fetch movie metadata for %s: %v", r.ID, err)
			// Create fallback metadata to allow pipeline to continue
			r.MetaInfo = &model.MetaInfo{
				Name:     "Unknown Movie",
				FromYear: 2000,
				ToYear:   2000,
			}
			log.Infof("Pipeline: Using fallback metadata for %s, continuing pipeline", r.ID)
			return r, nil
		}

		r.MetaInfo = resp
		log.Infof("Pipeline: Movie metadata loaded - %s (%d)", resp.Name, resp.FromYear)
		return r, nil
	case ContentTypeSeries:
		resp, err := add.cinemetaClient.GetSeriesById(r.ID)
		if err != nil {
			log.Warnf("Pipeline: Failed to fetch series metadata for %s: %v", r.ID, err)
			// Create fallback metadata to allow pipeline to continue
			r.MetaInfo = &model.MetaInfo{
				Name:     "Unknown Series",
				FromYear: 2000,
				ToYear:   2000,
			}
			log.Infof("Pipeline: Using fallback metadata for %s, continuing pipeline", r.ID)
			return r, nil
		}

		r.MetaInfo = resp
		log.Infof("Pipeline: Series metadata loaded - %s (%d-%d)", resp.Name, resp.FromYear, resp.ToYear)
		return r, nil
	default:
		return r, errors.New("not supported content type")
	}
}

func (add *Addon) fanOutToAllIndexers(r *streamRecord) ([]*streamRecord, error) {
	log.Infof("Pipeline: Loading indexers from Prowlarr for %s: %s", r.ContentType, r.MetaInfo.Name)
	
	allIndexers, err := r.Prowlarr.GetAllIndexers()
	if err != nil {
		log.Errorf("Pipeline: Failed to load indexers: %v", err)
		return nil, fmt.Errorf("couldn't load all indexers: %v", err)
	}

	log.Infof("Pipeline: Found %d indexers, filtering by tags and status", len(allIndexers))
	
	// Parse requested tags from user data (support both names and IDs)
	var requestedTags []int
	var hasTagFilter bool
	if r.UserData.ProwlarrTags != "" {
		hasTagFilter = true
		// Get all tags from Prowlarr to resolve names to IDs
		allTags, err := r.Prowlarr.GetAllTags()
		if err != nil {
			log.Warnf("Pipeline: Failed to load tags from Prowlarr, falling back to ID-only parsing: %v", err)
			allTags = []*prowlarr.Tag{}
		}
		
		// Create name-to-ID mapping
		tagNameToID := make(map[string]int)
		for _, tag := range allTags {
			tagNameToID[strings.ToLower(tag.Label)] = tag.ID
		}
		
		tagStrings := strings.Split(strings.TrimSpace(r.UserData.ProwlarrTags), ",")
		for _, tagStr := range tagStrings {
			tagStr = strings.TrimSpace(tagStr)
			
			// Try parsing as ID first
			if tagID, err := strconv.Atoi(tagStr); err == nil {
				requestedTags = append(requestedTags, tagID)
				log.Infof("Pipeline: Added tag by ID: %d", tagID)
			} else {
				// Try resolving as tag name
				if tagID, exists := tagNameToID[strings.ToLower(tagStr)]; exists {
					requestedTags = append(requestedTags, tagID)
					log.Infof("Pipeline: Resolved tag name '%s' to ID: %d", tagStr, tagID)
				} else {
					log.Warnf("Pipeline: Tag '%s' not found in Prowlarr (available: %v)", tagStr, func() []string {
						names := make([]string, 0, len(allTags))
						for _, tag := range allTags {
							names = append(names, tag.Label)
						}
						return names
					}())
				}
			}
		}
		
		if len(requestedTags) > 0 {
			log.Infof("Pipeline: Filtering indexers by resolved tag IDs: %v", requestedTags)
		} else {
			log.Errorf("Pipeline: No valid tags found from specified filter '%s' - returning no results", r.UserData.ProwlarrTags)
			return []*streamRecord{}, nil
		}
	} else {
		log.Infof("Pipeline: No tag filter specified, using all indexers")
	}
	
	records := make([]*streamRecord, 0, len(allIndexers))
	enabledCount := 0
	tagFilteredCount := 0
	
	for _, indexer := range allIndexers {
		if !indexer.Enable {
			log.Infof("Pipeline: Skipping disabled indexer - %s", indexer.Name)
			continue
		}
		
		// Check tag filtering
		if hasTagFilter {
			hasMatchingTag := false
			for _, requestedTag := range requestedTags {
				for _, indexerTag := range indexer.Tags {
					if requestedTag == indexerTag {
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
				tagFilteredCount++
				continue
			}
		}

		log.Infof("Pipeline: Adding indexer to search queue - %s (tags: %v)", indexer.Name, indexer.Tags)
		newR := *r
		newR.Indexer = indexer
		records = append(records, &newR)
		enabledCount++
	}

	if hasTagFilter {
		log.Infof("Pipeline: Tag filtering results - %d enabled, %d tag-filtered, %d selected", 
			enabledCount+tagFilteredCount, tagFilteredCount, enabledCount)
	}
	
	log.Infof("Pipeline: Created %d search tasks from %d selected indexers", len(records), enabledCount)
	return records, nil
}

func (add *Addon) searchForTorrents(r *streamRecord, stopCh <-chan struct{}, outCh chan<- *streamRecord) error {
	var torrents []*prowlarr.Torrent
	var err error
	totalRecords := 0

	isStopped := func() bool {
		select {
		case <-stopCh:
			return true
		default:
			return false
		}
	}

	sendAllRecords := func(torrents []*prowlarr.Torrent) {
		totalRecords += len(torrents)
		for _, torrent := range torrents {
			newRecord := *r
			newRecord.Torrent = torrent
			pipe.SendRecords([]*streamRecord{&newRecord}, outCh, stopCh)
			if isStopped() {
				return
			}
		}
	}

	log.Infof("Pipeline: Starting %s search on indexer %s for '%s'", r.ContentType, r.Indexer.Name, r.MetaInfo.Name)
	
	switch r.ContentType {
	case ContentTypeMovie:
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
	case ContentTypeSeries:
		torrents, err = r.Prowlarr.SearchSeriesTorrents(r.Indexer, r.MetaInfo.Name)
		if err != nil {
			log.Errorf("Pipeline: Series search failed on %s: %v", r.Indexer.Name, err)
			return err
		}

		log.Infof("Pipeline: Series search completed on %s - found %d torrents", r.Indexer.Name, len(torrents))
		sendAllRecords(torrents)
		if !isStopped() && len(torrents) == r.Indexer.Capabilities.LimitDefaults && r.Indexer.Capabilities.LimitDefaults > 0 {
			log.Infof("Pipeline: Searching for season-specific torrents on %s", r.Indexer.Name)
			seasonTorrents, seasonErr := r.Prowlarr.SearchSeasonTorrents(r.Indexer, r.MetaInfo.Name, r.Season)
			if seasonErr != nil {
				log.Warnf("Pipeline: Season search failed on %s: %v", r.Indexer.Name, seasonErr)
			} else {
				log.Infof("Pipeline: Season search completed on %s - found %d additional torrents", r.Indexer.Name, len(seasonTorrents))
				sendAllRecords(seasonTorrents)
			}
		}
	}

	log.Infof("Pipeline: Search completed on %s - total %d torrents processed", r.Indexer.Name, totalRecords)
	return nil
}

func (add *Addon) enrichInfoHash(r *streamRecord) ([]*streamRecord, error) {
	var err error

	if r.Torrent.InfoHash == "" {
		infoHash, err := add.cache.Get(r.Torrent.GID)
		if err == nil {
			r.Torrent.InfoHash = string(infoHash)
		}
	}

	r.Torrent, err = r.Prowlarr.FetchInfoHash(r.Torrent)
	if err != nil {
		log.Errorf("Failed to fetch InfoHash for %s due to: %v", r.Torrent.Guid, err)
		return nil, nil
	}

	if r.Torrent.InfoHash == "" {
		log.Warnf("Unable to find InfoHash for %s", r.Torrent.Guid)
		return nil, nil
	}

	err = add.cache.Set(r.Torrent.GID, []byte(r.Torrent.InfoHash), infoHashCacheExpiry)
	if err != nil {
		log.Errorf("Failed to cache the InfoHash due to: %v", err)
		return nil, nil
	}

	return []*streamRecord{r}, nil
}


func (add *Addon) sinkResults(p *pipe.Pipe[streamRecord]) []*streamRecord {
	return add.sinkResultsWithTimeout(p, 45*time.Second)
}

func (add *Addon) sinkResultsWithTimeout(p *pipe.Pipe[streamRecord], timeout time.Duration) []*streamRecord {
	log.Infof("Pipeline: Starting result collection with %.1fs timeout", timeout.Seconds())
	
	records := []*streamRecord{}
	startTime := time.Now()
	
	err := p.SinkWithTimeout(func(r *streamRecord) error {
		records = append(records, r)
		return nil
	}, timeout)

	elapsed := time.Since(startTime)
	
	if err != nil {
		log.Errorf("Pipeline: Processing error after %.1fs: %v", elapsed.Seconds(), err)
	} else {
		log.Infof("Pipeline: Result collection completed in %.1fs", elapsed.Seconds())
	}

	if elapsed >= timeout {
		log.Warnf("Pipeline: TIMEOUT REACHED (%.1fs) - some results may be incomplete", elapsed.Seconds())
	}

	return records
}

// sortByQualityScore sorts all torrents by a weighted quality score for optimal speed/quality balance
func sortByQualityScore(records []*streamRecord) []*streamRecord {
	slices.SortFunc(records, func(r1, r2 *streamRecord) int {
		score1 := calculateQualityScore(r1)
		score2 := calculateQualityScore(r2)
		
		// Sort by quality score (descending)
		if score1 > score2 {
			return -1
		}
		if score1 < score2 {
			return 1
		}
		return 0
	})
	
	return records
}

// calculateQualityScore returns a weighted score for optimal speed/quality balance
func calculateQualityScore(r *streamRecord) float64 {
	// Resolution score (0-100) - Visual quality
	resolutionScore := float64(r.TitleInfo.Resolution) / 21.6 // 2160p = 100
	if resolutionScore > 100 {
		resolutionScore = 100
	}
	
	// Source quality score (0-100) - Encoding quality
	sourceScore := float64(getQualityScore(r.TitleInfo.Quality)) * 10 // Convert 1-10 to 10-100
	
	// File size score (0-100) - Optimal sizes get highest scores
	sizeGB := float64(r.Torrent.Size) / (1024 * 1024 * 1024)
	var sizeScore float64
	
	// Optimal size ranges for different resolutions
	if r.TitleInfo.Resolution >= 2160 { // 4K
		if sizeGB >= 15 && sizeGB <= 30 {
			sizeScore = 100 // Optimal 4K size
		} else if sizeGB >= 10 && sizeGB <= 40 {
			sizeScore = 80 // Acceptable 4K size
		} else if sizeGB >= 5 && sizeGB <= 50 {
			sizeScore = 60 // Tolerable 4K size
		} else {
			sizeScore = 20 // Too small or too large
		}
	} else if r.TitleInfo.Resolution >= 1080 { // 1080p
		if sizeGB >= 4 && sizeGB <= 15 {
			sizeScore = 100 // Optimal 1080p size
		} else if sizeGB >= 2 && sizeGB <= 20 {
			sizeScore = 80 // Acceptable 1080p size
		} else if sizeGB >= 1 && sizeGB <= 25 {
			sizeScore = 60 // Tolerable 1080p size
		} else {
			sizeScore = 20 // Too small or too large
		}
	} else if r.TitleInfo.Resolution >= 720 { // 720p
		if sizeGB >= 1 && sizeGB <= 8 {
			sizeScore = 100 // Optimal 720p size
		} else if sizeGB >= 0.5 && sizeGB <= 12 {
			sizeScore = 80 // Acceptable 720p size
		} else if sizeGB >= 0.3 && sizeGB <= 15 {
			sizeScore = 60 // Tolerable 720p size
		} else {
			sizeScore = 20 // Too small or too large
		}
	} else { // 480p and below
		if sizeGB >= 0.5 && sizeGB <= 4 {
			sizeScore = 100 // Optimal 480p size
		} else if sizeGB >= 0.2 && sizeGB <= 6 {
			sizeScore = 80 // Acceptable 480p size
		} else if sizeGB >= 0.1 && sizeGB <= 8 {
			sizeScore = 60 // Tolerable 480p size
		} else {
			sizeScore = 20 // Too small or too large
		}
	}
	
	// Native torrenting: Seeders important for speed
	seederScore := float64(r.Torrent.Seeders)
	if seederScore > 100 {
		seederScore = 100 // Cap at 100 for normalization
	}
	
	// Weighted combination: Speed (40%) + Visual (30%) + Source (20%) + Size (10%)
	totalScore := (seederScore * 0.4) + (resolutionScore * 0.3) + (sourceScore * 0.2) + (sizeScore * 0.1)
	return totalScore
}

// groupByResolution groups torrents by resolution and takes the top N from each group
func groupByResolution(records []*streamRecord, maxPerGroup int) []*streamRecord {
	// Group by resolution
	groups := make(map[int][]*streamRecord)
	for _, record := range records {
		resolution := record.TitleInfo.Resolution
		groups[resolution] = append(groups[resolution], record)
	}

	// Sort each group by quality score
	for resolution, group := range groups {
		slices.SortFunc(group, func(r1, r2 *streamRecord) int {
			score1 := calculateQualityScore(r1)
			score2 := calculateQualityScore(r2)
			
			if score1 > score2 {
				return -1
			}
			if score1 < score2 {
				return 1
			}
			return 0
		})

		// Take only the top N from each group
		if len(group) > maxPerGroup {
			group = group[:maxPerGroup]
		}
		groups[resolution] = group
	}

	// Interleave groups in resolution order: 720p, 1080p, 4K, then others
	var result []*streamRecord
	resolutionOrder := []int{720, 1080, 2160, 480, 360}

	for _, resolution := range resolutionOrder {
		if group, exists := groups[resolution]; exists {
			result = append(result, group...)
		}
	}

	// Add any remaining resolutions not in the predefined order
	for resolution, group := range groups {
		found := false
		for _, orderedRes := range resolutionOrder {
			if resolution == orderedRes {
				found = true
				break
			}
		}
		if !found {
			result = append(result, group...)
		}
	}

	return result
}

func (add *Addon) parseTorrentTitle(r *streamRecord) (*streamRecord, error) {
	r.TitleInfo = titleparser.Parse(r.Torrent.Title)
	return r, nil
}

func (add *Addon) locateMediaFile(r *streamRecord) ([]*streamRecord, error) {
	// Use torrent data directly for native streaming
	if r.Torrent.Size >= uint(maxSizeInBytes) || r.Torrent.Size < uint(minSizeInBytes) {
		log.Debugf("Excluded %s due to file size: %s (outside range %s - %s)", 
			r.Torrent.Title, 
			bytesConvert(uint64(r.Torrent.Size)),
			bytesConvert(minSizeInBytes),
			bytesConvert(maxSizeInBytes))
		return nil, nil
	}

	return []*streamRecord{r}, nil
}

func deduplicateTorrent() func(r *streamRecord) bool {
	found := &sync.Map{}
	return func(r *streamRecord) bool {
		if r.Torrent.InfoHash == "" {
			log.Infof("Skipped %s due to empty hash", r.Torrent.Title)
			return false
		}

		if _, loaded := found.LoadOrStore(r.Torrent.InfoHash, struct{}{}); loaded {
			log.Infof("Skipped %s due to duplication of %s", r.Torrent.Title, r.Torrent.InfoHash)
			return false
		}

		return true
	}
}


func hasMediaExtension(fileName string) bool {
	fileName = strings.ToLower(fileName)
	for _, extension := range mediaContainerExtensions {
		if strings.HasSuffix(fileName, extension) {
			return true
		}
	}

	return false
}

func (add *Addon) createExcludeTorrentsFilter() func(r *streamRecord) bool {
	return func(r *streamRecord) bool {
		return excludeTorrents(r)
	}
}

func excludeTorrents(r *streamRecord) bool {
	// Parse user preferences with defaults
	minRes, _ := strconv.Atoi(r.UserData.MinResolution)
	maxRes, _ := strconv.Atoi(r.UserData.MaxResolution)
	minSizeGB, _ := strconv.ParseFloat(r.UserData.MinSize, 64)
	maxSizeGB, _ := strconv.ParseFloat(r.UserData.MaxSize, 64)
	minSeeders, _ := strconv.Atoi(r.UserData.MinSeeders)
	
	
	// Use defaults if not set or invalid
	if minSizeGB == 0 {
		minSizeGB = 0.1 // 100MB
	}
	if maxSizeGB == 0 {
		maxSizeGB = 30.0 // 30GB
	}
	if minSeeders == 0 {
		minSeeders = 1
	}
	
	// Convert GB to bytes
	minSizeBytes := uint64(minSizeGB * 1024 * 1024 * 1024)
	maxSizeBytes := uint64(maxSizeGB * 1024 * 1024 * 1024)
	
	// Quality filtering - use user preferences or defaults
	var excludedQualities []string
	if r.UserData.ExcludedQualities != "" {
		excludedQualities = strings.Split(strings.ToLower(r.UserData.ExcludedQualities), ",")
		for i, q := range excludedQualities {
			excludedQualities[i] = strings.TrimSpace(q)
		}
	} else {
		excludedQualities = avoidQualities
	}
	
	qualityOK := !slices.Contains(excludedQualities, r.TitleInfo.Quality) && !r.TitleInfo.ThreeD
	
	// File size filtering
	sizeOK := uint64(r.Torrent.Size) >= minSizeBytes && uint64(r.Torrent.Size) <= maxSizeBytes
	
	// Resolution filtering - use user preferences
	resolutionOK := true
	if minRes > 0 && r.TitleInfo.Resolution > 0 && r.TitleInfo.Resolution < minRes {
		resolutionOK = false
	}
	if maxRes > 0 && r.TitleInfo.Resolution > 0 && r.TitleInfo.Resolution > maxRes {
		resolutionOK = false
	}
	// If maxRes is 0 (unset), don't filter by max resolution
	
	// Content matching
	imdbOK := (r.Torrent.Imdb == 0 || r.Torrent.Imdb == r.MetaInfo.IMDBID)
	yearOK := (r.TitleInfo.Year == 0 || (r.MetaInfo.FromYear <= r.TitleInfo.Year && r.MetaInfo.ToYear >= r.TitleInfo.Year))
	seasonOK := r.ContentType != ContentTypeSeries || (r.TitleInfo.FromSeason == 0 || (r.TitleInfo.FromSeason <= r.Season && r.TitleInfo.ToSeason >= r.Season))
	episodeOK := r.ContentType != ContentTypeSeries || (r.TitleInfo.Episode == 0 || r.TitleInfo.Episode == r.Episode)
	
	// Seeders check
	seedersOK := r.Torrent.Seeders >= uint(minSeeders)
	
	torrentOK := qualityOK && sizeOK && resolutionOK && imdbOK && yearOK && seasonOK && episodeOK && seedersOK
	
	// Title similarity check for torrents without IMDB ID
	if torrentOK && r.Torrent.Imdb == 0 {
		diff := checkTitleSimilarity(r.MetaInfo.Name, r.TitleInfo.Title)
		torrentOK = torrentOK && diff < maxTitleDistance
		if !torrentOK && (diff < maxTitleDistance+3) {
			log.Infof("Excluded %s, title: %s, diff: %d", r.Torrent.Title, r.TitleInfo.Title, diff)
		}
	}

	
	return torrentOK
}

func checkTitleSimilarity(left, right string) int {
	left = nonWordCharacter.ReplaceAllString(left, "")
	right = nonWordCharacter.ReplaceAllString(right, "")
	metrics := &metrics.Levenshtein{
		CaseSensitive: false,
		InsertCost:    2,
		DeleteCost:    3,
		ReplaceCost:   3,
	}
	return metrics.Distance(left, right)
}

// downloadBestTorrent sends the best torrent to Transmission for downloading and seeding
func (add *Addon) downloadBestTorrent(infoHash, name string) {
	// Create magnet URL from InfoHash
	magnetURL := fmt.Sprintf("magnet:?xt=urn:btih:%s&dn=%s", infoHash, url.QueryEscape(name))
	
	// Retry sending to Transmission (it might be starting up)
	var err error
	for i := 0; i < 3; i++ {
		err = add.sendToTransmission(magnetURL, name)
		if err == nil {
			log.Infof("Successfully sent torrent to Transmission: %s", name)
			
			// Ensure Transmission settings are still synced (in case they were reset)
			go func() {
				if syncErr := add.syncTransmissionSettings(); syncErr != nil {
					log.Debugf("Failed to re-sync Transmission settings after torrent add: %v", syncErr)
				}
			}()
			
			return
		}
		
		if i < 2 { // Don't sleep on the last attempt
			log.Warnf("Transmission attempt %d failed, retrying in 5s: %v", i+1, err)
			time.Sleep(5 * time.Second)
		}
	}
	
	log.Errorf("Failed to send torrent to Transmission after 3 attempts: %v", err)
}

// sendToTransmission sends a magnet URL to Transmission via RPC
func (add *Addon) sendToTransmission(magnetURL, name string) error {
	transmissionURL := os.Getenv("TRANSMISSION_URL")
	if transmissionURL == "" {
		transmissionURL = "http://transmission:9091/transmission/rpc"
	}
	
	// Get seeding configuration from environment variables
	seedRatio := 2.0 // default
	if ratioStr := os.Getenv("SEED_RATIO_LIMIT"); ratioStr != "" {
		if ratio, err := strconv.ParseFloat(ratioStr, 64); err == nil {
			seedRatio = ratio
		}
	}
	
	seedIdleLimit := 30 // default 30 minutes
	if idleStr := os.Getenv("SEED_IDLE_LIMIT_MINUTES"); idleStr != "" {
		if idle, err := strconv.Atoi(idleStr); err == nil {
			seedIdleLimit = idle
		}
	}
	
	// Transmission RPC request with configurable seeding
	rpcRequest := map[string]interface{}{
		"method": "torrent-add",
		"arguments": map[string]interface{}{
			"filename": magnetURL,
			"seedRatioLimit": seedRatio,
			"seedRatioMode": 1, // 1 = use torrent-level ratio limit
			"seedIdleLimit": seedIdleLimit,
			"seedIdleMode": 1,   // 1 = use torrent-level idle limit
		},
	}
	
	requestBody, err := json.Marshal(rpcRequest)
	if err != nil {
		return fmt.Errorf("failed to marshal request: %v", err)
	}
	
	// Make HTTP request to Transmission
	client := &http.Client{Timeout: 30 * time.Second}
	req, err := http.NewRequest("POST", transmissionURL, strings.NewReader(string(requestBody)))
	if err != nil {
		return fmt.Errorf("failed to create request: %v", err)
	}
	
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Content-Length", fmt.Sprintf("%d", len(requestBody)))
	
	// Add basic authentication (admin/admin from docker-compose)
	req.SetBasicAuth("admin", "admin")
	
	resp, err := client.Do(req)
	if err != nil {
		return fmt.Errorf("failed to send request: %v", err)
	}
	defer resp.Body.Close()
	
	// Check if we need to handle session ID (Transmission CSRF protection)
	if resp.StatusCode == 409 {
		sessionID := resp.Header.Get("X-Transmission-Session-Id")
		if sessionID != "" {
			// Create a new request with session ID
			req, err = http.NewRequest("POST", transmissionURL, strings.NewReader(string(requestBody)))
			if err != nil {
				return fmt.Errorf("failed to create retry request: %v", err)
			}
			req.Header.Set("Content-Type", "application/json")
			req.Header.Set("Content-Length", fmt.Sprintf("%d", len(requestBody)))
			req.Header.Set("X-Transmission-Session-Id", sessionID)
			req.SetBasicAuth("admin", "admin")
			
			resp, err = client.Do(req)
			if err != nil {
				return fmt.Errorf("failed to send request with session ID: %v", err)
			}
			defer resp.Body.Close()
		}
	}
	
	if resp.StatusCode != 200 {
		return fmt.Errorf("transmission returned status %d", resp.StatusCode)
	}
	
	return nil
}

// syncTransmissionSettings updates Transmission settings to match environment variables
func (add *Addon) syncTransmissionSettings() error {
	if os.Getenv("ENABLE_DOWNLOADS") != "true" {
		log.Debugf("Transmission sync skipped: ENABLE_DOWNLOADS not set to true")
		return nil
	}

	transmissionURL := os.Getenv("TRANSMISSION_URL")
	if transmissionURL == "" {
		transmissionURL = "http://transmission:9091/transmission/rpc"
	}
	
	log.Infof("Transmission sync: Connecting to %s", transmissionURL)

	// Build settings from environment variables
	settings := make(map[string]interface{})
	
	// Seed ratio limit
	if ratioStr := os.Getenv("SEED_RATIO_LIMIT"); ratioStr != "" {
		if ratio, err := strconv.ParseFloat(ratioStr, 64); err == nil {
			settings["seedRatioLimit"] = ratio
			settings["seedRatioLimited"] = true
			log.Infof("Transmission sync: Setting seed ratio limit to %.1f", ratio)
		} else {
			log.Warnf("Transmission sync: Invalid SEED_RATIO_LIMIT value: %s", ratioStr)
		}
	}
	
	// Idle seeding limit
	if idleStr := os.Getenv("SEED_IDLE_LIMIT_MINUTES"); idleStr != "" {
		if idle, err := strconv.Atoi(idleStr); err == nil {
			settings["idle-seeding-limit"] = idle
			settings["idle-seeding-limit-enabled"] = true
			log.Infof("Transmission sync: Setting idle seeding limit to %d minutes", idle)
		} else {
			log.Warnf("Transmission sync: Invalid SEED_IDLE_LIMIT_MINUTES value: %s", idleStr)
		}
	}

	if len(settings) == 0 {
		log.Infof("Transmission sync: No settings to apply (no environment variables set)")
		return nil
	}
	
	log.Infof("Transmission sync: Applying %d settings: %v", len(settings), settings)

	// Transmission RPC request to update session settings
	rpcRequest := map[string]interface{}{
		"method":    "session-set",
		"arguments": settings,
	}

	requestBody, err := json.Marshal(rpcRequest)
	if err != nil {
		return fmt.Errorf("failed to marshal settings request: %v", err)
	}

	req, err := http.NewRequest("POST", transmissionURL, strings.NewReader(string(requestBody)))
	if err != nil {
		return fmt.Errorf("failed to create request: %v", err)
	}
	req.Header.Set("Content-Type", "application/json")
	
	// Add basic auth if credentials are provided
	username := os.Getenv("TRANSMISSION_USER")
	if username != "" {
		password := os.Getenv("TRANSMISSION_PASS")
		req.SetBasicAuth(username, password)
		log.Infof("Transmission sync: Using authentication for user '%s'", username)
	} else {
		log.Infof("Transmission sync: No authentication credentials provided")
	}

	client := &http.Client{Timeout: 10 * time.Second}
	log.Infof("Transmission sync: Sending session-set request...")
	resp, err := client.Do(req)
	if err != nil {
		return fmt.Errorf("network error connecting to Transmission: %v", err)
	}
	defer resp.Body.Close()
	
	log.Infof("Transmission sync: Received response with status %d", resp.StatusCode)

	// Handle Transmission CSRF protection
	if resp.StatusCode == 409 {
		sessionID := resp.Header.Get("X-Transmission-Session-Id")
		if sessionID != "" {
			log.Infof("Transmission sync: Received CSRF challenge, retrying with session ID")
			req, _ = http.NewRequest("POST", transmissionURL, strings.NewReader(string(requestBody)))
			req.Header.Set("Content-Type", "application/json")
			req.Header.Set("X-Transmission-Session-Id", sessionID)
			
			// Add basic auth again for retry
			if username != "" {
				password := os.Getenv("TRANSMISSION_PASS")
				req.SetBasicAuth(username, password)
			}
			
			resp, err = client.Do(req)
			if err != nil {
				return fmt.Errorf("failed to send settings with session ID: %v", err)
			}
			defer resp.Body.Close()
			log.Infof("Transmission sync: Retry response status %d", resp.StatusCode)
		} else {
			log.Errorf("Transmission sync: Received 409 but no session ID in response")
		}
	}

	if resp.StatusCode != 200 {
		// Read response body for more details
		body, _ := io.ReadAll(resp.Body)
		return fmt.Errorf("transmission returned status %d for session-set, body: %s", resp.StatusCode, string(body))
	}

	// Read and log the successful response
	body, err := io.ReadAll(resp.Body)
	if err == nil {
		log.Infof("Transmission sync: Response body: %s", string(body))
	}

	log.Infof("Transmission sync: Successfully applied settings: %v", settings)
	return nil
}

// startTransmissionSettingsSync continuously attempts to sync Transmission settings until successful
func (add *Addon) startTransmissionSettingsSync() {
	if os.Getenv("ENABLE_DOWNLOADS") != "true" {
		log.Infof("Transmission settings sync service disabled (ENABLE_DOWNLOADS not set to true)")
		return
	}

	log.Infof("Transmission settings sync service: Starting background sync service")
	
	// Show what environment variables we're using
	ratioLimit := os.Getenv("SEED_RATIO_LIMIT")
	idleLimit := os.Getenv("SEED_IDLE_LIMIT_MINUTES")
	transmissionURL := os.Getenv("TRANSMISSION_URL")
	if transmissionURL == "" {
		transmissionURL = "http://transmission:9091/transmission/rpc"
	}
	
	log.Infof("Transmission settings sync service: Environment config - URL: %s, SEED_RATIO_LIMIT: %s, SEED_IDLE_LIMIT_MINUTES: %s", 
		transmissionURL, ratioLimit, idleLimit)
	
	// Try immediately first
	log.Infof("Transmission settings sync service: Attempting initial sync...")
	if err := add.syncTransmissionSettings(); err == nil {
		log.Infof("Transmission settings sync service: Initial sync successful, service complete")
		return
	} else {
		log.Warnf("Transmission settings sync service: Initial sync failed, will retry: %v", err)
	}
	
	// If initial sync failed, retry every 30 seconds until successful
	ticker := time.NewTicker(30 * time.Second)
	defer ticker.Stop()
	
	retryCount := 0
	for range ticker.C {
		retryCount++
		log.Infof("Transmission settings sync service: Retry attempt %d/10...", retryCount)
		
		if err := add.syncTransmissionSettings(); err != nil {
			log.Warnf("Transmission settings sync service: Attempt %d failed: %v", retryCount, err)
			
			// Give up after 10 attempts (5 minutes)
			if retryCount >= 10 {
				log.Errorf("Transmission settings sync service: Giving up after 10 attempts (5 minutes). Please check Transmission configuration.")
				return
			}
		} else {
			log.Infof("Transmission settings sync service: Successfully synced after %d attempts, service complete", retryCount)
			return
		}
	}
}

// startTorrentCleanup starts a background service to clean up completed torrents
func (add *Addon) startTorrentCleanup() {
	if os.Getenv("ENABLE_DOWNLOADS") != "true" {
		return
	}
	
	// Check if auto-delete is enabled
	if os.Getenv("AUTO_DELETE_COMPLETED") != "true" {
		log.Infof("Auto-delete disabled - torrents will remain in Transmission after seeding")
		return
	}
	
	// Get cleanup interval from environment (default 10 minutes)
	cleanupInterval := 10 * time.Minute
	if intervalStr := os.Getenv("CLEANUP_INTERVAL_MINUTES"); intervalStr != "" {
		if interval, err := strconv.Atoi(intervalStr); err == nil {
			cleanupInterval = time.Duration(interval) * time.Minute
		}
	}
	
	log.Infof("Starting torrent cleanup service - checking every %v", cleanupInterval)
	ticker := time.NewTicker(cleanupInterval)
	go func() {
		for range ticker.C {
			add.cleanupCompletedTorrents()
		}
	}()
}

// cleanupCompletedTorrents removes torrents that have finished seeding
func (add *Addon) cleanupCompletedTorrents() {
	transmissionURL := os.Getenv("TRANSMISSION_URL")
	if transmissionURL == "" {
		transmissionURL = "http://transmission:9091/transmission/rpc"
	}
	
	// Get list of all torrents
	rpcRequest := map[string]interface{}{
		"method": "torrent-get",
		"arguments": map[string]interface{}{
			"fields": []string{"id", "name", "status", "uploadRatio", "seedRatioLimit", "seedRatioMode"},
		},
	}
	
	requestBody, err := json.Marshal(rpcRequest)
	if err != nil {
		log.Errorf("Failed to marshal torrent-get request: %v", err)
		return
	}
	
	client := &http.Client{Timeout: 30 * time.Second}
	req, err := http.NewRequest("POST", transmissionURL, strings.NewReader(string(requestBody)))
	if err != nil {
		log.Errorf("Failed to create torrent-get request: %v", err)
		return
	}
	
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Content-Length", fmt.Sprintf("%d", len(requestBody)))
	req.SetBasicAuth("admin", "admin")
	
	resp, err := client.Do(req)
	if err != nil {
		log.Errorf("Failed to get torrents from Transmission: %v", err)
		return
	}
	defer resp.Body.Close()
	
	// Handle session ID if needed
	if resp.StatusCode == 409 {
		sessionID := resp.Header.Get("X-Transmission-Session-Id")
		if sessionID != "" {
			req, _ = http.NewRequest("POST", transmissionURL, strings.NewReader(string(requestBody)))
			req.Header.Set("Content-Type", "application/json")
			req.Header.Set("Content-Length", fmt.Sprintf("%d", len(requestBody)))
			req.Header.Set("X-Transmission-Session-Id", sessionID)
			req.SetBasicAuth("admin", "admin")
			resp, err = client.Do(req)
			if err != nil {
				log.Errorf("Failed to get torrents with session ID: %v", err)
				return
			}
			defer resp.Body.Close()
		}
	}
	
	if resp.StatusCode != 200 {
		log.Errorf("Transmission returned status %d for torrent-get", resp.StatusCode)
		return
	}
	
	// Parse response to find completed torrents
	var response struct {
		Arguments struct {
			Torrents []struct {
				ID            int     `json:"id"`
				Name          string  `json:"name"`
				Status        int     `json:"status"`
				UploadRatio   float64 `json:"uploadRatio"`
				SeedRatioLimit float64 `json:"seedRatioLimit"`
				SeedRatioMode int     `json:"seedRatioMode"`
			} `json:"torrents"`
		} `json:"arguments"`
	}
	
	body, err := io.ReadAll(resp.Body)
	if err != nil {
		log.Errorf("Failed to read torrent-get response: %v", err)
		return
	}
	
	err = json.Unmarshal(body, &response)
	if err != nil {
		log.Errorf("Failed to parse torrent-get response: %v", err)
		return
	}
	
	// Find torrents that have completed seeding
	var toDelete []int
	for _, torrent := range response.Arguments.Torrents {
		// Status 6 = seeding stopped, or check if ratio limit reached
		if torrent.Status == 6 || (torrent.SeedRatioMode == 1 && torrent.UploadRatio >= torrent.SeedRatioLimit) {
			toDelete = append(toDelete, torrent.ID)
			log.Infof("Marking torrent for deletion: %s (ratio: %.2f/%.2f)", torrent.Name, torrent.UploadRatio, torrent.SeedRatioLimit)
		}
	}
	
	// Delete completed torrents
	if len(toDelete) > 0 {
		add.deleteTorrents(toDelete)
	}
}

// deleteTorrents removes torrents and their data from Transmission
func (add *Addon) deleteTorrents(torrentIDs []int) {
	transmissionURL := os.Getenv("TRANSMISSION_URL")
	if transmissionURL == "" {
		transmissionURL = "http://transmission:9091/transmission/rpc"
	}
	
	rpcRequest := map[string]interface{}{
		"method": "torrent-remove",
		"arguments": map[string]interface{}{
			"ids": torrentIDs,
			"delete-local-data": true, // Also delete the downloaded files
		},
	}
	
	requestBody, err := json.Marshal(rpcRequest)
	if err != nil {
		log.Errorf("Failed to marshal torrent-remove request: %v", err)
		return
	}
	
	client := &http.Client{Timeout: 30 * time.Second}
	req, err := http.NewRequest("POST", transmissionURL, strings.NewReader(string(requestBody)))
	if err != nil {
		log.Errorf("Failed to create torrent-remove request: %v", err)
		return
	}
	
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Content-Length", fmt.Sprintf("%d", len(requestBody)))
	req.SetBasicAuth("admin", "admin")
	
	resp, err := client.Do(req)
	if err != nil {
		log.Errorf("Failed to delete torrents from Transmission: %v", err)
		return
	}
	defer resp.Body.Close()
	
	// Handle session ID if needed
	if resp.StatusCode == 409 {
		sessionID := resp.Header.Get("X-Transmission-Session-Id")
		if sessionID != "" {
			req, _ = http.NewRequest("POST", transmissionURL, strings.NewReader(string(requestBody)))
			req.Header.Set("Content-Type", "application/json")
			req.Header.Set("Content-Length", fmt.Sprintf("%d", len(requestBody)))
			req.Header.Set("X-Transmission-Session-Id", sessionID)
			req.SetBasicAuth("admin", "admin")
			resp, err = client.Do(req)
			if err != nil {
				log.Errorf("Failed to delete torrents with session ID: %v", err)
				return
			}
			defer resp.Body.Close()
		}
	}
	
	if resp.StatusCode == 200 {
		log.Infof("Successfully deleted %d completed torrents", len(torrentIDs))
	} else {
		log.Errorf("Transmission returned status %d for torrent-remove", resp.StatusCode)
	}
}


// getQualityScore returns a score for quality preference (higher = better)
func getQualityScore(quality string) int {
	switch quality {
	case "bdremux", "brremux":
		return 10
	case "web-dl", "webrip":
		return 9
	case "bluray":
		return 8
	case "hdrip":
		return 7
	case "dvdrip":
		return 6
	case "dvd":
		return 5
	case "tvrip":
		return 4
	case "cam", "camrip", "telesync", "tsrip":
		return 1
	default:
		return 3 // Unknown quality gets medium score
	}
}


func getIPAddress(c *fiber.Ctx) string {
	ips := c.GetReqHeaders()["Cf-Connecting-Ip"]
	if len(ips) > 0 {
		return ips[0]
	}

	return ""
}

func parseUserData(add *Addon, c *fiber.Ctx) (*UserData, error) {
	userDataRaw := c.Params("userData")
	if userDataRaw == "" {
		log.Errorf("No userData parameter provided")
		return nil, errors.New("configuration is required")
	}

	userDataJson, err := url.PathUnescape(userDataRaw)
	if err != nil {
		log.Errorf("Failed URL decode userdata %s: %v", userDataRaw, err)
		return nil, errors.New("invalid userData")
	}

	log.Infof("Config: Parsing user data JSON (%d chars)", len(userDataJson))

	userData := &UserData{}
	err = json.Unmarshal([]byte(userDataJson), userData)
	if err != nil {
		log.Errorf("Failed JSON unmarshal userdata %s: %v", userDataJson, err)
		return nil, errors.New("invalid userData")
	}

	// Apply defaults for any missing values
	userData.ApplyDefaults()

	log.Infof("Parsed user data: ProwlarrURL=%s, ProwlarrAPIKey=%s", 
		userData.ProwlarrURL, 
		userData.ProwlarrAPIKey)

	// Determine final configuration (environment variables + UI overrides)
	finalProwlarrURL := userData.ProwlarrURL
	finalProwlarrAPIKey := userData.ProwlarrAPIKey
	// If UI values are empty, use environment variables
	if finalProwlarrURL == "" && add.prowlarrURL != "" {
		finalProwlarrURL = add.prowlarrURL
	}
	if finalProwlarrAPIKey == "" && add.prowlarrAPIKey != "" {
		finalProwlarrAPIKey = add.prowlarrAPIKey
	}
	
	// Validate Prowlarr configuration consistency
	// If user provides URL or API key in UI, both must be provided (or use env for missing one)
	if (userData.ProwlarrURL != "" && userData.ProwlarrAPIKey == "") ||
	   (userData.ProwlarrURL == "" && userData.ProwlarrAPIKey != "") {
		// Check if we can fill the missing value from environment
		if userData.ProwlarrURL != "" && add.prowlarrAPIKey != "" {
			log.Infof("Using UI Prowlarr URL with environment API key")
		} else if userData.ProwlarrAPIKey != "" && add.prowlarrURL != "" {
			log.Infof("Using UI Prowlarr API key with environment URL")
		} else {
			log.Errorf("Both Prowlarr URL and API key must be provided together")
			return nil, errors.New("prowlarr URL and API key must be provided together")
		}
	}

	// Validate that Prowlarr is configured
	prowlarrConfigured := (finalProwlarrURL != "" && finalProwlarrAPIKey != "")
	
	if !prowlarrConfigured {
		log.Errorf("Prowlarr configuration required")
		return nil, errors.New("prowlarr configuration is required")
	}
	
	log.Infof("Final configuration - Prowlarr: %v (URL: %v, APIKey: %v)", 
		prowlarrConfigured, finalProwlarrURL, finalProwlarrAPIKey != "")

	return userData, nil
}

func formatResolution(resolution int) string {
	if name, ok := resolutionName[resolution]; ok {
		return name
	}

	return fmt.Sprintf("%dp", resolution)
}

func formatStreamName(titleInfo *titleparser.MetaInfo) string {
	// Format: StreamX on first line, [Resolution] on second line, [Codec] on third line
	firstLine := fmt.Sprintf("StreamX")
	lines := []string{firstLine}
	
	// Always add resolution in brackets on second line
	resolution := formatResolution(titleInfo.Resolution)
	lines = append(lines, fmt.Sprintf("[%s]", resolution))
	
	// Add codec in brackets on third line only if available
	if titleInfo.Codec != "" {
		codec := strings.ToUpper(titleInfo.Codec)
		lines = append(lines, fmt.Sprintf("[%s]", codec))
	}
	
	return strings.Join(lines, "\n")
}

func formatStreamTitle(titleInfo *titleparser.MetaInfo, fileSize uint64, seeders uint, indexerName string) string {
	// Use clean parsed title instead of raw filename
	cleanTitle := titleInfo.Title
	if cleanTitle == "" {
		cleanTitle = "Unknown Title"
	} else {
		// Replace dots with spaces for better readability
		cleanTitle = strings.ReplaceAll(cleanTitle, ".", " ")
		// Clean up multiple spaces
		cleanTitle = strings.Join(strings.Fields(cleanTitle), " ")
	}
	
	// Add year if available
	if titleInfo.Year > 0 {
		cleanTitle = fmt.Sprintf("%s (%d)", cleanTitle, titleInfo.Year)
	}
	
	// Add season/episode info if available
	if titleInfo.FromSeason > 0 && titleInfo.Episode > 0 {
		cleanTitle = fmt.Sprintf("%s S%02dE%02d", cleanTitle, titleInfo.FromSeason, titleInfo.Episode)
	} else if titleInfo.FromSeason > 0 {
		if titleInfo.ToSeason > titleInfo.FromSeason {
			cleanTitle = fmt.Sprintf("%s S%02d-S%02d", cleanTitle, titleInfo.FromSeason, titleInfo.ToSeason)
		} else {
			cleanTitle = fmt.Sprintf("%s S%02d", cleanTitle, titleInfo.FromSeason)
		}
	}
	
	// Format with emojis: Seeders | Size | Quality
	info := fmt.Sprintf("👤 %d | 💾 %s", 
		seeders,
		bytesConvert(fileSize))
	
	// Add quality after size if available
	if titleInfo.Quality != "" {
		quality := strings.ToUpper(titleInfo.Quality)
		quality = strings.ReplaceAll(quality, "-", " ")
		quality = strings.ReplaceAll(quality, "_", " ")
		info = fmt.Sprintf("%s | [%s]", info, quality)
	}
	
	// Add provider as third line
	provider := fmt.Sprintf("🔍 %s", indexerName)
	
	// Add language as fourth line if available
	lines := []string{cleanTitle, info, provider}
	if titleInfo.Language != "" {
		language := strings.ToUpper(titleInfo.Language)
		lines = append(lines, fmt.Sprintf("🌍 %s", language))
	}
	
	return strings.Join(lines, "\n")
}

