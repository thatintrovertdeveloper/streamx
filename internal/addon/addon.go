package addon

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/gofiber/fiber/v2"
	"gitlab.com/dx616b/streamx/internal/cinemeta"
	cfgfile "gitlab.com/dx616b/streamx/internal/config"
	"gitlab.com/dx616b/streamx/internal/database"
	log "gitlab.com/dx616b/streamx/internal/logging"
	appmodel "gitlab.com/dx616b/streamx/internal/model"
	"gitlab.com/dx616b/streamx/internal/prowlarr"
	"gitlab.com/dx616b/streamx/internal/services"
	"gitlab.com/dx616b/streamx/internal/titleparser"
	"gitlab.com/dx616b/streamx/internal/trakt"
	"gitlab.com/dx616b/streamx/internal/utils"
)

const (
// Stream processing constants
// maxStreamsResult removed - now always uses user's pruneTopN setting
)

var (
	imdbKeyPattern    = regexp.MustCompile(`tt\d+`)
	numericIDPattern  = regexp.MustCompile(`\d+`)
	cacheKeyDelimiter = regexp.MustCompile(`[_:]`)
)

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
	traktClient    *trakt.Trakt
	tmdbAPIKey     string

	// Multi-tier caching system (PostgreSQL)
	traktCache *database.TraktCache // Trakt cache - migrated to PostgreSQL ✅

	// PostgreSQL database (unified caching)
	database *database.Database // PostgreSQL database for unified caching (metadata cache migrated ✅)

	// Services
	transmissionService      *services.TransmissionService      // Transmission integration service
	traktService             *services.TraktService             // Trakt integration service
	tmdbService              *services.TMDBService              // TMDB integration service
	cinemetaService          *services.CinemetaService          // Cinemeta catalog precaching service
	metadataService          *services.MetadataService          // Metadata integration service
	cacheService             *services.CacheService             // Cache management service
	torrentService           *services.TorrentService           // Torrent search and processing service
	cacheOptimizationService *services.CacheOptimizationService // Cache optimization service
	unifiedDiscoveryService  *services.UnifiedDiscoveryService  // Unified multi-source discovery service
	precacheService          *services.PrecacheService          // Precache service for discovery content

	// Cache request service for full pipeline caching (parse->filter->persist)
	cacheRequestService *services.CacheRequestService

	// Episode discovery and coverage services
	episodeDiscoveryService *services.EpisodeDiscoveryService
	episodeCoverageService  *services.EpisodeCoverageService
	seriesService           *services.SeriesService

	// Conversion worker for background conversion tasks
	conversionWorker *services.ConversionWorkerService

	// Hooks and callbacks
	configChangeHooks        []func(map[string]interface{})
	cacheUISetUserData       func(services.UserDataInterface)
	prowlarrPropagationHooks []func(*prowlarr.Prowlarr)

	// Default configuration
	defaultUserData *UserData // Default search settings from YAML config

	// Background lifecycle flag
	backgroundStarted bool
}

// Getter methods for handlers
func (add *Addon) GetID() string {
	return add.id
}

func (add *Addon) GetName() string {
	return add.name
}

func (add *Addon) GetVersion() string {
	return add.version
}

func (add *Addon) GetDescription() string {
	return add.description
}

func (add *Addon) GetProwlarrClient() *prowlarr.Prowlarr {
	return add.prowlarrClient
}

// HasDefaultSearchSettings reports whether default search settings were loaded from YAML
func (add *Addon) HasDefaultSearchSettings() bool {
	return add.defaultUserData != nil
}

// GetDefaultUserData returns the default user data (if set)
func (add *Addon) GetDefaultUserData() *UserData {
	return add.defaultUserData
}

// Expose internal services to other packages that wire them (e.g. main -> handlers)
func (add *Addon) GetDatabase() *database.Database             { return add.database }
func (add *Addon) GetCacheService() *services.CacheService     { return add.cacheService }
func (add *Addon) GetTorrentService() *services.TorrentService { return add.torrentService }
func (add *Addon) GetCacheOptimizationService() *services.CacheOptimizationService {
	return add.cacheOptimizationService
}

// GetTraktService exposes the Trakt service for callers that need to trigger
// immediate precache or maintenance tasks.
func (add *Addon) GetTraktService() *services.TraktService {
	return add.traktService
}

// GetTMDBService exposes the TMDB service for callers that need to trigger
// immediate precache or maintenance tasks.
func (add *Addon) GetTMDBService() *services.TMDBService {
	return add.tmdbService
}

func (add *Addon) GetUnifiedDiscoveryService() *services.UnifiedDiscoveryService {
	return add.unifiedDiscoveryService
}

func (add *Addon) GetPrecacheService() *services.PrecacheService {
	return add.precacheService
}

// GetCinemetaClient exposes the CineMeta client for fetching metadata
func (add *Addon) GetCinemetaClient() *cinemeta.CineMeta {
	return add.cinemetaClient
}

// RegisterConfigChangeHook allows external code to subscribe to config changes
func (add *Addon) RegisterConfigChangeHook(hook func(map[string]interface{})) {
	if hook == nil {
		return
	}
	add.configChangeHooks = append(add.configChangeHooks, hook)
}

// RegisterCacheUISetUserData wires a callback used by the Cache UI to inject UserData into services
func (add *Addon) RegisterCacheUISetUserData(cb func(services.UserDataInterface)) {
	add.cacheUISetUserData = cb
}

// RegisterProwlarrPropagation allows external components to receive callbacks when the Prowlarr client updates.
func (add *Addon) RegisterProwlarrPropagation(cb func(*prowlarr.Prowlarr)) {
	if cb == nil {
		return
	}
	add.prowlarrPropagationHooks = append(add.prowlarrPropagationHooks, cb)
	if add.prowlarrClient != nil {
		cb(add.prowlarrClient)
	}
}

// SetProwlarr updates the Prowlarr client and related fields
func (add *Addon) SetProwlarr(url string, apiKey string) {
	if url == "" || apiKey == "" {
		log.Warn("Addon: SetProwlarr called with empty url or apiKey; ignoring")
		return
	}

	log.Infof("Addon: Creating Prowlarr client with URL: %s", url)
	add.prowlarrClient = prowlarr.New(url, apiKey)

	if add.prowlarrClient == nil {
		log.Errorf("Addon: Failed to create Prowlarr client for URL: %s", url)
		return
	}

	add.prowlarrURL = url
	add.prowlarrAPIKey = apiKey
	log.Infof("Addon: Prowlarr updated successfully")

	// Propagate the new client to services that hold a reference
	add.PropagateProwlarr()
}

// PropagateProwlarr propagates the current prowlarr client to services that
// hold a reference to it so they can start using the configured client.
func (add *Addon) PropagateProwlarr() {
	if add.prowlarrClient == nil {
		log.Warn("Addon: PropagateProwlarr called but prowlarrClient is nil")
		return
	}

	log.Infof("Addon: Propagating Prowlarr client to services")

	// Propagate to services that use Prowlarr
	if add.episodeDiscoveryService != nil {
		add.episodeDiscoveryService.SetProwlarrClient(add.prowlarrClient)
		log.Debug("Addon: Propagated Prowlarr client to episodeDiscoveryService")
	}
	if add.torrentService != nil {
		add.torrentService.SetProwlarrClient(add.prowlarrClient)
		log.Debug("Addon: Propagated Prowlarr client to torrentService")
	}
	if add.traktService != nil {
		add.traktService.SetProwlarrClient(add.prowlarrClient)
		log.Debug("Addon: Propagated Prowlarr client to traktService")
	}
	if add.cacheService != nil {
		// Cache service warm routines accept a client param; keep for compatibility
		log.Debug("Addon: Cache service does not need Prowlarr client propagation")
	}
	if add.cacheRequestService != nil {
		add.cacheRequestService.SetProwlarrClient(add.prowlarrClient)
		log.Debug("Addon: Propagated Prowlarr client to cacheRequestService")
	}

	// Lazy initialize CinemetaService if it wasn't initialized before (prowlarrClient is optional for collection)
	if add.cinemetaService == nil && add.cinemetaClient != nil && add.database != nil {
		add.cinemetaService = services.NewCinemetaService(add.cinemetaClient, add.database, add.prowlarrClient, add.traktService)
		log.Infof("Addon: CinemetaService initialized lazily after Prowlarr client was set (prowlarrClient=%v, traktService=%v)",
			add.prowlarrClient != nil, add.traktService != nil)
	}

	for _, hook := range add.prowlarrPropagationHooks {
		hook(add.prowlarrClient)
	}

	log.Infof("Addon: Prowlarr client propagation completed")
}

// SetTraktAPIKey updates Trakt client and associated cache
func (add *Addon) SetTraktAPIKey(clientID string) {
	if clientID == "" {
		log.Warn("Addon: SetTraktAPIKey called with empty client ID; ignoring")
		return
	}
	newClient := trakt.New(clientID)
	newCache := database.NewTraktCache(add.database, clientID)

	add.traktClient = newClient
	add.traktCache = newCache

	if add.traktService != nil {
		add.traktService.SetTraktClient(newClient)
		add.traktService.SetTraktCache(newCache)
		add.traktService.StopNightlyPreCaching()
		add.traktService.StartNightlyPreCaching()
	} else {
		add.traktService = services.NewTraktService(newClient, newCache, add.database, add.prowlarrClient, add.cacheService, add.cacheOptimizationService, add.cinemetaClient)
		// Set default user data on newly created TraktService
		if add.defaultUserData != nil {
			add.traktService.SetUserData(add.defaultUserData)
			log.Infof("Addon: Set default user data on newly created TraktService")
		}
	}

	if add.cacheService != nil {
		add.cacheService.SetTraktService(add.traktService)
	}

	// Update unified discovery service with new Trakt client
	if add.unifiedDiscoveryService != nil {
		traktSource := services.NewTraktDiscoverySource(newClient, newCache, add.database)
		// Unregister old source if it exists
		oldSource := add.unifiedDiscoveryService.GetSource("trakt")
		if oldSource != nil {
			log.Debugf("Addon: Re-registering Trakt discovery source with new API key")
		}
		add.unifiedDiscoveryService.RegisterSource(traktSource)
		log.Infof("Addon: Updated Trakt discovery source with new API key")
	}

	// Update traktService on existing CinemetaService if it was nil before
	if add.cinemetaService != nil && add.traktService != nil {
		// traktService might have been nil when CinemetaService was created, update it now
		// Note: This requires a SetTraktService method on CinemetaService if needed
		log.Debugf("Addon: TraktService is now available for CinemetaService")
	}

	// Lazy initialize CinemetaService if it wasn't initialized before (prowlarrClient is optional for collection)
	if add.cinemetaService == nil && add.cinemetaClient != nil && add.database != nil {
		add.cinemetaService = services.NewCinemetaService(add.cinemetaClient, add.database, add.prowlarrClient, add.traktService)
		log.Infof("Addon: CinemetaService initialized lazily after Trakt service was set (prowlarrClient=%v, traktService=%v)",
			add.prowlarrClient != nil, add.traktService != nil)
	}

	if newCache != nil {
		newCache.ClearCache()
	}

	log.Infof("Addon: Trakt API key updated")
}

// SetTmdbAPIKey updates TMDB API key
func (add *Addon) SetTmdbAPIKey(apiKey string) {
	if apiKey == "" {
		log.Warn("Addon: SetTmdbAPIKey called with empty API key; ignoring")
		return
	}
	add.tmdbAPIKey = apiKey
	log.Infof("Addon: TMDB API key updated")

	// Ensure traktService is set on existing TMDBService if it wasn't set before
	if add.tmdbService != nil && add.traktService != nil {
		// Check if traktService needs to be set (it might have been created before traktService existed)
		add.tmdbService.SetTraktService(add.traktService)
		log.Debugf("Addon: Ensured Trakt service is set on existing TMDB service")
	}

	// Initialize TMDB service if not already done
	if add.tmdbService == nil {
		add.tmdbService = services.NewTMDBService(add.tmdbAPIKey, add.database, add.prowlarrClient, add.cacheService)
		if add.tmdbService != nil && add.cinemetaClient != nil {
			add.tmdbService.SetCinemetaClient(add.cinemetaClient)
			log.Infof("Addon: Set Cinemeta client on TMDB service for IMDB ID lookups")
		}
		if add.tmdbService != nil && add.traktService != nil {
			add.tmdbService.SetTraktService(add.traktService)
			log.Infof("Addon: Set Trakt service on TMDB service for precaching")
		}
		log.Infof("Addon: TMDB service initialized with API key")
		// Set TMDB service in cache service for smart pre-cache
		if add.cacheService != nil {
			add.cacheService.SetTMDBService(add.tmdbService)
		}
		// Set default user data on newly created TMDB service
		if add.defaultUserData != nil {
			add.tmdbService.SetUserData(add.defaultUserData)
			log.Infof("Addon: Set default user data on newly created TMDB service")
		}
	}

	// Set TMDB API key on precache service if it exists
	if add.precacheService != nil {
		add.precacheService.SetTMDBAPIKey(apiKey)
		log.Debugf("Addon: Set TMDB API key on precache service")
	}

	// Set TMDB API key on cacheRequestService for TMDB ID lookups
	if add.cacheRequestService != nil {
		add.cacheRequestService.SetTMDBAPIKey(apiKey)
		log.Debugf("Addon: Set TMDB API key on cacheRequestService")
	}

	// Update unified discovery service with TMDB source
	if add.unifiedDiscoveryService != nil && add.tmdbService != nil {
		tmdbClient := add.tmdbService.GetTMDBClient()
		tmdbCache := add.tmdbService.GetTMDBCache()
		if tmdbClient != nil && tmdbCache != nil && tmdbClient.IsConfigured() {
			tmdbSource := services.NewTMDBDiscoverySource(tmdbClient, tmdbCache, add.database, add.cinemetaClient, add.traktClient)
			if tmdbSource.IsConfigured() {
				add.unifiedDiscoveryService.RegisterSource(tmdbSource)
				log.Infof("Addon: Updated TMDB discovery source with API key")
			} else {
				log.Debugf("Addon: TMDB discovery source not properly configured")
			}
		}
	}
}

// GetTmdbAPIKey returns the TMDB API key
func (add *Addon) GetTmdbAPIKey() string {
	return add.tmdbAPIKey
}

// HandleGetTmdbImages handles requests for TMDB images with caching
func (add *Addon) HandleGetTmdbImages(c *fiber.Ctx) error {
	tmdbId := c.Params("tmdbId")
	mediaType := c.Query("type", "movie")

	if tmdbId == "" {
		return c.Status(400).JSON(fiber.Map{
			"error": "TMDB ID is required",
		})
	}

	if add.tmdbAPIKey == "" {
		return c.Status(503).JSON(fiber.Map{
			"error": "TMDB API key not configured",
		})
	}

	// Check cache first
	if add.database.HasTmdbImages(tmdbId, mediaType) {
		log.Debugf("TMDB: Using cached images for %s/%s", tmdbId, mediaType)
		cachedData, err := add.database.GetTmdbImages(tmdbId, mediaType)
		if err == nil {
			var cachedResponse map[string]interface{}
			if err := json.Unmarshal(cachedData, &cachedResponse); err == nil {
				return c.JSON(cachedResponse)
			}
			log.Warnf("TMDB: Failed to unmarshal cached data for %s/%s: %v", tmdbId, mediaType, err)
		} else {
			log.Warnf("TMDB: Failed to get cached data for %s/%s: %v", tmdbId, mediaType, err)
		}
	}

	// Cache miss or error - fetch from TMDB API
	// TMDB API uses "tv" for series, not "series"
	tmdbType := mediaType
	if mediaType == "series" {
		tmdbType = "tv"
	}
	log.Debugf("TMDB: Fetching images from API for %s/%s (TMDB type: %s)", tmdbId, mediaType, tmdbType)
	url := fmt.Sprintf("https://api.themoviedb.org/3/%s/%s/images?api_key=%s", tmdbType, tmdbId, add.tmdbAPIKey)

	client := &http.Client{Timeout: 10 * time.Second}
	resp, err := client.Get(url)
	if err != nil {
		log.Errorf("Failed to fetch TMDB images: %v", err)
		return c.Status(500).JSON(fiber.Map{
			"error": "Failed to fetch TMDB images",
		})
	}
	defer resp.Body.Close()

	if resp.StatusCode != 200 {
		log.Warnf("TMDB API returned status %d", resp.StatusCode)
		return c.Status(500).JSON(fiber.Map{
			"error": "TMDB API request failed",
		})
	}

	var tmdbResponse map[string]interface{}
	if err := json.NewDecoder(resp.Body).Decode(&tmdbResponse); err != nil {
		log.Warnf("Failed to decode TMDB response: %v", err)
		return c.Status(500).JSON(fiber.Map{
			"error": "Failed to parse TMDB response",
		})
	}

	// Cache the response for future requests
	if responseData, err := json.Marshal(tmdbResponse); err == nil {
		if cacheErr := add.database.SetTmdbImages(tmdbId, mediaType, responseData); cacheErr != nil {
			log.Warnf("TMDB: Failed to cache images for %s/%s: %v", tmdbId, mediaType, cacheErr)
		}
	} else {
		log.Warnf("TMDB: Failed to marshal response for caching %s/%s: %v", tmdbId, mediaType, err)
	}

	return c.JSON(tmdbResponse)
}

// HandleGetTmdbVideos handles requests for TMDB videos (trailers)
func (add *Addon) HandleGetTmdbVideos(c *fiber.Ctx) error {
	tmdbId := c.Params("tmdbId")
	mediaType := c.Query("type", "movie")

	if tmdbId == "" {
		return c.Status(400).JSON(fiber.Map{
			"error": "TMDB ID is required",
		})
	}

	if add.tmdbAPIKey == "" {
		return c.Status(503).JSON(fiber.Map{
			"error": "TMDB API key not configured",
		})
	}

	// TMDB API uses "tv" for series, not "series"
	tmdbType := mediaType
	if mediaType == "series" {
		tmdbType = "tv"
	}

	// Fetch from TMDB API
	log.Debugf("TMDB: Fetching videos from API for %s/%s (TMDB type: %s)", tmdbId, mediaType, tmdbType)
	url := fmt.Sprintf("https://api.themoviedb.org/3/%s/%s/videos?api_key=%s", tmdbType, tmdbId, add.tmdbAPIKey)

	client := &http.Client{Timeout: 10 * time.Second}
	resp, err := client.Get(url)
	if err != nil {
		log.Errorf("Failed to fetch TMDB videos: %v", err)
		return c.Status(500).JSON(fiber.Map{
			"error": "Failed to fetch TMDB videos",
		})
	}
	defer resp.Body.Close()

	if resp.StatusCode != 200 {
		log.Warnf("TMDB API returned status %d for videos", resp.StatusCode)
		return c.Status(500).JSON(fiber.Map{
			"error": "TMDB API request failed",
		})
	}

	var tmdbResponse map[string]interface{}
	if err := json.NewDecoder(resp.Body).Decode(&tmdbResponse); err != nil {
		log.Warnf("Failed to decode TMDB videos response: %v", err)
		return c.Status(500).JSON(fiber.Map{
			"error": "Failed to parse TMDB response",
		})
	}

	return c.JSON(tmdbResponse)
}

// HandleGetTmdbDetails handles requests for TMDB movie/TV details
func (add *Addon) HandleGetTmdbDetails(c *fiber.Ctx) error {
	tmdbType := c.Params("type") // "movie" or "tv"
	tmdbId := c.Params("tmdbId")

	if tmdbId == "" {
		return c.Status(400).JSON(fiber.Map{
			"error": "TMDB ID is required",
		})
	}

	if tmdbType != "movie" && tmdbType != "tv" {
		return c.Status(400).JSON(fiber.Map{
			"error": "Type must be 'movie' or 'tv'",
		})
	}

	// Convert tmdbId to int
	tmdbIdInt, err := strconv.Atoi(tmdbId)
	if err != nil {
		return c.Status(400).JSON(fiber.Map{
			"error": "Invalid TMDB ID",
		})
	}

	// Map "tv" to "series" for content type
	contentType := "movie"
	if tmdbType == "tv" {
		contentType = "series"
	}

	// Check cache first
	if add.precacheService != nil {
		precachedManager := add.precacheService.GetPrecachedManager()
		if precachedManager != nil {
			cachedDetails, updatedAt, err := precachedManager.GetTMDBDetails(tmdbIdInt, contentType)
			if err == nil && cachedDetails != nil && len(cachedDetails) > 0 {
				// Check if cache is fresh (less than 7 days old)
				if updatedAt != nil && time.Since(*updatedAt) < 7*24*time.Hour {
					log.Debugf("TMDB: Returning cached details for %s/%s (cached %v ago)", tmdbType, tmdbId, time.Since(*updatedAt))
					var tmdbResponse map[string]interface{}
					if err := json.Unmarshal(cachedDetails, &tmdbResponse); err == nil {
						return c.JSON(tmdbResponse)
					}
					log.Warnf("TMDB: Failed to unmarshal cached details, falling back to API")
				} else {
					log.Debugf("TMDB: Cached details for %s/%s are stale (age: %v), fetching fresh", tmdbType, tmdbId, time.Since(*updatedAt))
				}
			}
		}
	}

	if add.tmdbAPIKey == "" {
		return c.Status(503).JSON(fiber.Map{
			"error": "TMDB API key not configured",
		})
	}

	// Fetch from TMDB API with credits for cast/crew
	log.Debugf("TMDB: Fetching details from API for %s/%s", tmdbType, tmdbId)
	url := fmt.Sprintf("https://api.themoviedb.org/3/%s/%s?api_key=%s&append_to_response=credits", tmdbType, tmdbId, add.tmdbAPIKey)

	client := &http.Client{Timeout: 10 * time.Second}
	resp, err := client.Get(url)
	if err != nil {
		log.Errorf("Failed to fetch TMDB details: %v", err)
		return c.Status(500).JSON(fiber.Map{
			"error": "Failed to fetch TMDB details",
		})
	}
	defer resp.Body.Close()

	if resp.StatusCode != 200 {
		log.Warnf("TMDB API returned status %d for details", resp.StatusCode)
		return c.Status(500).JSON(fiber.Map{
			"error": "TMDB API request failed",
		})
	}

	var tmdbResponse map[string]interface{}
	if err := json.NewDecoder(resp.Body).Decode(&tmdbResponse); err != nil {
		log.Warnf("Failed to decode TMDB details response: %v", err)
		return c.Status(500).JSON(fiber.Map{
			"error": "Failed to parse TMDB response",
		})
	}

	// Store the response in precached_content table for future use
	if add.precacheService != nil {
		precachedManager := add.precacheService.GetPrecachedManager()
		if precachedManager != nil {
			detailsJSON, err := json.Marshal(tmdbResponse)
			if err == nil {
				if err := precachedManager.SetTMDBDetails(tmdbIdInt, contentType, detailsJSON); err != nil {
					log.Warnf("TMDB: Failed to store details in precached_content table: %v", err)
				} else {
					log.Infof("TMDB: Stored details in precached_content table for %s/%s (tmdb_id=%d)", tmdbType, tmdbId, tmdbIdInt)
				}
			} else {
				log.Warnf("TMDB: Failed to marshal details for storage: %v", err)
			}
		} else {
			log.Debugf("TMDB: PrecachedManager not available, details not stored in database")
		}
	} else {
		log.Debugf("TMDB: PrecacheService not available, details not stored in database")
	}

	return c.JSON(tmdbResponse)
}

// HandleFindTmdbByImdb handles requests to find TMDB content by IMDB ID
func (add *Addon) HandleFindTmdbByImdb(c *fiber.Ctx) error {
	imdbId := c.Query("imdb_id")
	contentType := c.Query("type") // "movie" or "series"

	if imdbId == "" {
		return c.Status(400).JSON(fiber.Map{
			"error": "IMDB ID is required",
		})
	}

	if add.tmdbAPIKey == "" {
		return c.Status(503).JSON(fiber.Map{
			"error": "TMDB API key not configured",
		})
	}

	// Use TMDB's find endpoint to locate content by IMDB ID
	log.Debugf("TMDB: Finding content by IMDB ID: %s", imdbId)
	url := fmt.Sprintf("https://api.themoviedb.org/3/find/%s?api_key=%s&external_source=imdb_id", imdbId, add.tmdbAPIKey)

	client := &http.Client{Timeout: 10 * time.Second}
	resp, err := client.Get(url)
	if err != nil {
		log.Errorf("Failed to find TMDB content by IMDB ID: %v", err)
		return c.Status(500).JSON(fiber.Map{
			"error": "Failed to find TMDB content",
		})
	}
	defer resp.Body.Close()

	if resp.StatusCode != 200 {
		log.Warnf("TMDB API returned status %d for find by IMDB ID", resp.StatusCode)
		return c.Status(500).JSON(fiber.Map{
			"error": "TMDB API request failed",
		})
	}

	var findResponse map[string]interface{}
	if err := json.NewDecoder(resp.Body).Decode(&findResponse); err != nil {
		log.Warnf("Failed to decode TMDB find response: %v", err)
		return c.Status(500).JSON(fiber.Map{
			"error": "Failed to parse TMDB response",
		})
	}

	// Extract the first result from movie_results or tv_results
	var tmdbId int
	var tmdbType string

	if movieResults, ok := findResponse["movie_results"].([]interface{}); ok && len(movieResults) > 0 {
		if movie, ok := movieResults[0].(map[string]interface{}); ok {
			if id, ok := movie["id"].(float64); ok {
				tmdbId = int(id)
				tmdbType = "movie"
			}
		}
	} else if tvResults, ok := findResponse["tv_results"].([]interface{}); ok && len(tvResults) > 0 {
		if tv, ok := tvResults[0].(map[string]interface{}); ok {
			if id, ok := tv["id"].(float64); ok {
				tmdbId = int(id)
				tmdbType = "tv"
			}
		}
	}

	if tmdbId == 0 {
		return c.Status(404).JSON(fiber.Map{
			"error": "No TMDB content found for this IMDB ID",
		})
	}

	// If content type was specified, validate it matches
	if contentType != "" {
		expectedType := "movie"
		if tmdbType == "tv" {
			expectedType = "series"
		}
		if contentType != expectedType {
			log.Warnf("TMDB: Content type mismatch for IMDB %s - requested %s, found %s", imdbId, contentType, expectedType)
		}
	}

	log.Infof("TMDB: Found TMDB ID %d (type: %s) for IMDB ID %s", tmdbId, tmdbType, imdbId)

	// Map TMDB type to our content type
	mappedContentType := "movie"
	if tmdbType == "tv" {
		mappedContentType = "series"
	}

	// Check database cache first (7-day cache duration)
	var tmdbDetails map[string]interface{}
	if add.precacheService != nil {
		precachedManager := add.precacheService.GetPrecachedManager()
		if precachedManager != nil {
			cachedDetails, updatedAt, err := precachedManager.GetTMDBDetails(tmdbId, mappedContentType)
			if err == nil && cachedDetails != nil && updatedAt != nil {
				// Check if cache is fresh (7 days)
				cacheAge := time.Since(*updatedAt)
				if cacheAge < 7*24*time.Hour {
					log.Infof("TMDB: Using cached details for TMDB ID %d (cached %v ago)", tmdbId, cacheAge)
					if err := json.Unmarshal(cachedDetails, &tmdbDetails); err == nil {
						return c.JSON(tmdbDetails)
					} else {
						log.Warnf("TMDB: Failed to unmarshal cached details: %v", err)
					}
				} else {
					log.Debugf("TMDB: Cached details for TMDB ID %d are stale (%v old), fetching fresh data", tmdbId, cacheAge)
				}
			}
		}
	}

	// Cache miss or stale - fetch from TMDB API
	log.Debugf("TMDB: Fetching fresh details from API for TMDB ID %d", tmdbId)
	detailsUrl := fmt.Sprintf("https://api.themoviedb.org/3/%s/%d?api_key=%s&append_to_response=credits", tmdbType, tmdbId, add.tmdbAPIKey)

	detailsResp, err := client.Get(detailsUrl)
	if err != nil {
		log.Errorf("Failed to fetch TMDB details: %v", err)
		return c.Status(500).JSON(fiber.Map{
			"error": "Failed to fetch TMDB details",
		})
	}
	defer detailsResp.Body.Close()

	if detailsResp.StatusCode != 200 {
		log.Warnf("TMDB API returned status %d for details", detailsResp.StatusCode)
		return c.Status(500).JSON(fiber.Map{
			"error": "TMDB API request failed",
		})
	}

	if err := json.NewDecoder(detailsResp.Body).Decode(&tmdbDetails); err != nil {
		log.Warnf("Failed to decode TMDB details response: %v", err)
		return c.Status(500).JSON(fiber.Map{
			"error": "Failed to parse TMDB response",
		})
	}

	// Store the freshly fetched response in precached_content table for future use
	if add.precacheService != nil {
		precachedManager := add.precacheService.GetPrecachedManager()
		if precachedManager != nil {
			detailsJSON, err := json.Marshal(tmdbDetails)
			if err == nil {
				if err := precachedManager.SetTMDBDetails(tmdbId, mappedContentType, detailsJSON); err != nil {
					log.Warnf("TMDB: Failed to store details in precached_content table: %v", err)
				} else {
					log.Infof("TMDB: Stored fresh details in cache for IMDB %s (tmdb_id=%d, type=%s)", imdbId, tmdbId, mappedContentType)
				}
			}
		}
	}

	return c.JSON(tmdbDetails)
}

// HandleSearchYouTubeTrailer handles requests for YouTube trailer search
func (add *Addon) HandleSearchYouTubeTrailer(c *fiber.Ctx) error {
	query := c.Query("q")
	if query == "" {
		return c.Status(400).JSON(fiber.Map{
			"error": "Search query is required",
		})
	}

	// Try multiple CORS proxy services as fallback
	proxies := []string{
		fmt.Sprintf("https://api.allorigins.win/get?url=%s", url.QueryEscape(fmt.Sprintf("https://www.youtube.com/results?search_query=%s", url.QueryEscape(query)))),
		fmt.Sprintf("https://corsproxy.io/?%s", url.QueryEscape(fmt.Sprintf("https://www.youtube.com/results?search_query=%s", url.QueryEscape(query)))),
		fmt.Sprintf("https://api.codetabs.com/v1/proxy?quest=%s", url.QueryEscape(fmt.Sprintf("https://www.youtube.com/results?search_query=%s", url.QueryEscape(query)))),
	}

	client := &http.Client{Timeout: 15 * time.Second}
	var videoId string

	for _, proxyUrl := range proxies {
		resp, err := client.Get(proxyUrl)
		if err != nil {
			log.Debugf("YouTube search: Proxy %s failed: %v", proxyUrl, err)
			continue
		}
		defer resp.Body.Close()

		if resp.StatusCode != 200 {
			log.Debugf("YouTube search: Proxy returned status %d", resp.StatusCode)
			continue
		}

		// Handle both JSON and HTML responses
		contentType := resp.Header.Get("content-type")
		var html string

		if strings.Contains(contentType, "application/json") {
			var data map[string]interface{}
			if err := json.NewDecoder(resp.Body).Decode(&data); err == nil {
				if contents, ok := data["contents"].(string); ok {
					html = contents
				}
			}
		} else {
			bodyBytes, err := io.ReadAll(resp.Body)
			if err == nil {
				html = string(bodyBytes)
			}
		}

		if html == "" {
			continue
		}

		// Extract video ID from YouTube search results
		patterns := []*regexp.Regexp{
			regexp.MustCompile(`"videoId":"([^"]{11})"`),
			regexp.MustCompile(`watch\?v=([^"&]{11})`),
			regexp.MustCompile(`/embed/([^"&?]{11})`),
			regexp.MustCompile(`youtube\.com/watch\?v=([a-zA-Z0-9_-]{11})`),
			regexp.MustCompile(`"videoId"\s*:\s*"([^"]{11})"`),
		}

		for _, pattern := range patterns {
			matches := pattern.FindStringSubmatch(html)
			if len(matches) > 1 && len(matches[1]) == 11 {
				videoId = matches[1]
				break
			}
		}

		if videoId != "" {
			break
		}
	}

	if videoId == "" {
		return c.Status(404).JSON(fiber.Map{
			"error": "Trailer not found",
		})
	}

	return c.JSON(fiber.Map{
		"videoId": videoId,
	})
}

// HandleClearTmdbImagesCache handles clearing TMDB images cache
func (add *Addon) HandleClearTmdbImagesCache(c *fiber.Ctx) error {
	tmdbId := c.Query("tmdb_id")
	mediaType := c.Query("type")

	if tmdbId != "" && mediaType != "" {
		// Clear specific entry
		if err := add.database.ClearTmdbImages(tmdbId, mediaType); err != nil {
			log.Errorf("Failed to clear TMDB images cache for %s/%s: %v", tmdbId, mediaType, err)
			return c.Status(500).JSON(fiber.Map{
				"error": "Failed to clear specific TMDB images cache entry",
			})
		}
		log.Infof("Cleared TMDB images cache for %s/%s", tmdbId, mediaType)
		return c.JSON(fiber.Map{
			"message": fmt.Sprintf("Cleared TMDB images cache for %s/%s", tmdbId, mediaType),
		})
	}

	// Clear all TMDB images cache
	if err := add.database.ClearAllTmdbImages(); err != nil {
		log.Errorf("Failed to clear all TMDB images cache: %v", err)
		return c.Status(500).JSON(fiber.Map{
			"error": "Failed to clear TMDB images cache",
		})
	}

	log.Infof("Cleared all TMDB images cache")
	return c.JSON(fiber.Map{
		"message": "Cleared all TMDB images cache",
	})
}

// StartBackgroundServices starts background workers if not already started
func (add *Addon) StartBackgroundServices() {
	if add.backgroundStarted {
		return
	}
	add.backgroundStarted = true
	log.Infof("Addon: Starting background services")
	go add.transmissionService.StartSettingsSync()
	go add.torrentService.StartTorrentCleanup()
	add.cacheService.WarmCache(add.prowlarrClient)
	// Start unified nightly precaching (handles Trakt, Cinemeta, and TMDB)
	log.Info("Addon: Launching nightly torrent precache scheduler (TraktService)")
	go add.traktService.StartNightlyPreCaching()
	// Note: CinemetaService and TMDBService StartNightlyPreCaching are deprecated
	// They are now handled by TraktService.RunNightlyPreCaching via the collection pattern
	go add.cacheService.StartCacheCleanup()

	// Start precache scheduler if available
	if add.precacheService != nil {
		ctx := context.Background() // TODO: Use proper context from caller
		add.precacheService.StartScheduler(ctx)
		log.Infof("Addon: Precache scheduler started")
	}

	// Start conversion worker if available
	if add.episodeDiscoveryService != nil && add.database != nil {
		// Create conversion worker with modest concurrency
		add.conversionWorker = services.NewConversionWorker(add.database, add.episodeDiscoveryService, 2, 5*time.Second)
		add.conversionWorker.Start()
		log.Infof("Addon: Conversion worker started")
	}
}

// EnsurePrecacheData checks if precache data exists and populates it if missing
// This should be called after YAML configuration and discovery sources are set up
func (add *Addon) EnsurePrecacheData() {
	if add.precacheService == nil {
		log.Warn("Addon: Precache service not available for data check")
		return
	}

	ctx := context.Background()
	if err := add.precacheService.EnsurePrecacheData(ctx); err != nil {
		log.Warnf("Addon: Failed to check/ensure precache data: %v", err)
	}
}

// StopBackgroundServices stops long-running background services
func (add *Addon) StopBackgroundServices() {
	if add.conversionWorker != nil {
		add.conversionWorker.Stop()
		log.Infof("Addon: Conversion worker stopped")
	}
}

// ReloadConfiguration triggers reload of configuration from disk/UI and notifies hooks
func (add *Addon) ReloadConfiguration() {
	log.Infof("Addon: ReloadConfiguration requested")
	// In this simplified implementation we just invoke hooks so the outer process can react
	m := map[string]interface{}{}
	for _, h := range add.configChangeHooks {
		// Guard against panics in user hooks
		func(hh func(map[string]interface{})) {
			defer func() { _ = recover() }()
			hh(m)
		}(h)
	}
}

// GetTransmissionService returns the transmission service for external access
func (add *Addon) GetTransmissionService() *services.TransmissionService {
	return add.transmissionService
}

// SetDefaultSearchSettings sets default search settings from YAML config
func (add *Addon) SetDefaultSearchSettings(searchConfig map[string]interface{}) {
	// Create YAML config structure from the search section (or empty if nil)
	yamlConfig := cfgfile.Config{}

	// Extract cache section if embedded in search config (it's merged there by applyYAMLConfiguration)
	var cacheConfig map[string]interface{}
	if cacheConfigFound, ok := searchConfig["cache"].(map[string]interface{}); ok {
		cacheConfig = cacheConfigFound
		// Remove cache from search config since it should be at top level
		searchConfigCopy := make(map[string]interface{})
		for k, v := range searchConfig {
			if k != "cache" {
				searchConfigCopy[k] = v
			}
		}
		searchConfig = searchConfigCopy
	}

	// Build yamlConfig with search and cache at top level (as FromYAMLConfig expects)
	if len(searchConfig) > 0 {
		yamlConfig["search"] = searchConfig
	}
	if len(cacheConfig) > 0 {
		yamlConfig["cache"] = cacheConfig
	}

	// Create default user data from YAML config (will use defaults if config is empty)
	defaults := NewUserDataFromYAML(yamlConfig)

	// Store as default user data (this could be used by services that need default search settings)
	add.defaultUserData = defaults
	if len(searchConfig) > 0 {
		log.Infof("Addon: Default search settings loaded from YAML config")
	} else {
		log.Infof("Addon: Default search settings initialized with defaults (no search config in YAML)")
	}

	// Update TraktService with the new user data if it exists
	if add.traktService != nil {
		add.traktService.SetUserData(defaults)
		log.Infof("Addon: Updated TraktService with YAML user data for background filtering")
	}

	// Update CacheService with the user's PruneTopN and CacheMinSeeders settings for consistent behavior
	if add.cacheService != nil {
		if v := defaults.GetPruneTopN(); v != "" {
			if n, err := strconv.Atoi(v); err == nil && n > 0 {
				add.cacheService.SetUserPruneTopN(n)
				log.Infof("Addon: Updated CacheService with user PruneTopN setting: %d", n)
			}
		}
		// Cache min seeders: prefer CacheMinSeeders, fallback to MinSeeders from search config
		cacheMinSeedersSet := false
		if v := defaults.GetCacheMinSeeders(); v != "" {
			if n, err := strconv.Atoi(v); err == nil && n >= 0 {
				add.cacheService.SetUserCacheMinSeeders(n)
				cacheMinSeedersSet = true
				log.Infof("Addon: Updated CacheService with user CacheMinSeeders setting: %d", n)
			}
		}
		if !cacheMinSeedersSet {
			if v := defaults.GetMinSeeders(); v != "" {
				if n, err := strconv.Atoi(v); err == nil && n >= 0 {
					add.cacheService.SetUserCacheMinSeeders(n)
					log.Infof("Addon: Updated CacheService with fallback MinSeeders setting: %d", n)
				}
			}
		}

		// Set filtering pipeline on CacheService for unified filtering
		if add.defaultUserData != nil {
			pipeline := services.NewFilteringPipeline(&services.PipelineUserDataAdapter{Config: add.defaultUserData.GetUserConfig()})
			add.cacheService.SetFilteringPipeline(pipeline)
			log.Infof("Addon: Set filtering pipeline on CacheService for unified filtering")
		}

		if add.episodeDiscoveryService != nil {
			add.episodeDiscoveryService.SetUserConfig(add.defaultUserData.GetUserConfig())
			log.Infof("Addon: Updated EpisodeDiscoveryService with YAML user data")
		}
	}

	// Set user data directly on addon's cacheRequestService if it exists (critical for background caching)
	if add.cacheRequestService != nil && add.defaultUserData != nil {
		add.cacheRequestService.SetUserData(add.defaultUserData)
		log.Infof("Addon: Set default user data on addon's CacheRequestService for background caching")
	}

	// Propagate user data to CacheRequestService via callback to ensure UI pre-caching uses same filtering
	if add.defaultUserData != nil && add.cacheUISetUserData != nil {
		add.cacheUISetUserData(add.defaultUserData)
		log.Infof("Addon: Propagated default user data to CacheRequestService for UI pre-caching filtering")
	}
}

// No global providers needed - user config is the single source of truth

// Log level API expected by main.go
type LogLevel int

const (
	LogLevelDebug LogLevel = iota
	LogLevelInfo
	LogLevelWarn
	LogLevelError
	LogLevelFatal
)

// SetLogLevel adapts Addon log level to the internal logging package
func SetLogLevel(level LogLevel) {
	switch level {
	case LogLevelDebug:
		log.SetLevel(log.LevelDebug)
	case LogLevelInfo:
		log.SetLevel(log.LevelInfo)
	case LogLevelWarn:
		log.SetLevel(log.LevelWarn)
	case LogLevelError:
		log.SetLevel(log.LevelError)
	case LogLevelFatal:
		log.SetLevel(log.LevelFatal)
	default:
		log.SetLevel(log.LevelInfo)
	}
	currentAddonLogLevel = level
}

// Keep track of current log level for UI responses
var currentAddonLogLevel = LogLevelInfo

func (l LogLevel) String() string {
	switch l {
	case LogLevelDebug:
		return "debug"
	case LogLevelInfo:
		return "info"
	case LogLevelWarn:
		return "warn"
	case LogLevelError:
		return "error"
	case LogLevelFatal:
		return "fatal"
	default:
		return "info"
	}
}

func parseLogLevel(s string) LogLevel {
	switch strings.ToLower(strings.TrimSpace(s)) {
	case "debug", "0":
		return LogLevelDebug
	case "info", "1":
		return LogLevelInfo
	case "warn", "warning", "2":
		return LogLevelWarn
	case "error", "3":
		return LogLevelError
	case "fatal", "4":
		return LogLevelFatal
	default:
		return LogLevelInfo
	}
}

// HTTP handlers expected by main.go
func (add *Addon) HandleGetLogLevel(c *fiber.Ctx) error {
	return c.JSON(fiber.Map{"level": currentAddonLogLevel.String()})
}

func (add *Addon) HandleSetLogLevel(c *fiber.Ctx) error {
	var body struct {
		Level string `json:"level"`
	}
	if err := c.BodyParser(&body); err != nil {
		// also allow query param fallback
		body.Level = c.Query("level", body.Level)
	}
	if body.Level == "" {
		return c.Status(400).JSON(fiber.Map{"error": "level is required"})
	}
	lvl := parseLogLevel(body.Level)
	SetLogLevel(lvl)
	currentAddonLogLevel = lvl
	return c.JSON(fiber.Map{"status": "ok", "level": lvl.String()})
}

func (add *Addon) HandleGetLogs(c *fiber.Ctx) error {
	// Get logs from centralized log buffer
	buffer := log.GetLogBuffer()
	entries := buffer.GetEntries()

	// Convert to string format for backward compatibility with pre-allocated capacity
	logs := make([]string, len(entries))
	for i, entry := range entries {
		// Use string builder for better memory efficiency
		var sb strings.Builder
		sb.Grow(len(entry.Message) + 20) // Pre-allocate estimated capacity
		sb.WriteString("[")
		sb.WriteString(entry.Timestamp.Format("15:04:05"))
		sb.WriteString("] ")
		sb.WriteString(entry.Level)
		sb.WriteString(": ")
		sb.WriteString(entry.Message)
		logs[i] = sb.String()
	}

	return c.JSON(fiber.Map{"logs": logs})
}

func (add *Addon) HandleValidateConfig(c *fiber.Ctx) error {
	// Load current configuration
	configPath := cfgfile.GetConfigFilePath()
	result, err := cfgfile.ValidateConfigFile(configPath)
	if err != nil {
		return c.Status(500).JSON(fiber.Map{
			"error":   "Failed to validate configuration",
			"details": err.Error(),
		})
	}

	return c.JSON(fiber.Map{
		"valid":       result.Valid,
		"errors":      result.Errors,
		"warnings":    result.Warnings,
		"config_path": configPath,
	})
}

func (add *Addon) HandleClearLogs(c *fiber.Ctx) error {
	// Clear the centralized log buffer
	buffer := log.GetLogBuffer()
	buffer.Clear()

	return c.JSON(fiber.Map{"status": "cleared"})
}

func (add *Addon) HandleGetHealth(c *fiber.Ctx) error {
	status := "healthy"
	if add.database != nil {
		if err := add.database.HealthCheck(); err != nil {
			status = "unhealthy"
		}
	}
	return c.JSON(fiber.Map{"status": status})
}

func (add *Addon) HandleGetSystemInfo(c *fiber.Ctx) error {
	info := fiber.Map{
		"id":      add.id,
		"name":    add.name,
		"version": add.version,
	}
	return c.JSON(fiber.Map{"status": "ok", "data": info})
}

// Config handlers (basic runtime config reflected from in-memory state)
func (add *Addon) HandleGetConfig(c *fiber.Ctx) error {
	cfg := fiber.Map{
		"prowlarr": fiber.Map{
			"url":     add.prowlarrURL,
			"apiKey":  mask(add.prowlarrAPIKey),
			"enabled": add.prowlarrClient != nil,
		},
		"trakt": fiber.Map{
			"apiKey": mask(getTraktClientID(add.traktClient)),
		},
		"logLevel": currentAddonLogLevel.String(),
	}
	return c.JSON(fiber.Map{"status": "ok", "data": cfg})
}

// HandleUpdateConfig - REMOVED: This method is no longer used
// Configuration is now handled via the YAML endpoints in main.go
// This ensures consistent configuration management and persistence

// HandleValidateConfig - REMOVED: This method is no longer used
// Validation is now handled in the YAML endpoint in main.go

// Debug config endpoints

func (add *Addon) HandleDebugConfig(c *fiber.Ctx) error {
	return c.JSON(fiber.Map{
		"prowlarr_url":        add.prowlarrURL,
		"prowlarr_configured": add.prowlarrClient != nil,
		"trakt_configured":    add.traktClient != nil,
		"log_level":           currentAddonLogLevel.String(),
	})
}

func (add *Addon) HandleReloadConfig(c *fiber.Ctx) error {
	add.ReloadConfiguration()
	return c.JSON(fiber.Map{"status": "reloaded"})
}

// Episode discovery and coverage HTTP handlers delegating to services
func (add *Addon) HandleDiscoverEpisodes(c *fiber.Ctx) error {
	seriesID := c.Params("seriesId")
	seasonStr := c.Params("season")
	season, err := strconv.Atoi(seasonStr)
	if err != nil {
		return c.Status(400).JSON(fiber.Map{"error": "invalid season"})
	}
	if add.episodeDiscoveryService == nil {
		return c.Status(503).JSON(fiber.Map{"error": "service unavailable"})
	}
	res, err := add.episodeDiscoveryService.DiscoverEpisodes(seriesID, season)
	if err != nil {
		return c.Status(500).JSON(fiber.Map{"error": err.Error()})
	}
	return c.JSON(res)
}

func (add *Addon) HandleGetEpisodeCoverage(c *fiber.Ctx) error {
	seriesID := c.Params("seriesId")
	seasonStr := c.Params("season")
	season, err := strconv.Atoi(seasonStr)
	if err != nil {
		return c.Status(400).JSON(fiber.Map{"error": "invalid season"})
	}
	if add.episodeCoverageService == nil {
		return c.Status(503).JSON(fiber.Map{"error": "service unavailable"})
	}
	res, err := add.episodeCoverageService.AnalyzeCoverage(seriesID, season)
	if err != nil {
		return c.Status(500).JSON(fiber.Map{"error": err.Error()})
	}
	return c.JSON(res)
}

func (add *Addon) HandleGetSeriesCoverageSummary(c *fiber.Ctx) error {
	seriesID := c.Params("seriesId")
	if add.episodeCoverageService == nil {
		return c.Status(503).JSON(fiber.Map{"error": "service unavailable"})
	}
	res, err := add.episodeCoverageService.GetSeriesCoverageSummary(seriesID)
	if err != nil {
		return c.Status(500).JSON(fiber.Map{"error": err.Error()})
	}
	return c.JSON(res)
}

func (add *Addon) HandleValidateEpisodeAvailability(c *fiber.Ctx) error {
	seriesID := c.Params("seriesId")
	season, err1 := strconv.Atoi(c.Params("season"))
	episode, err2 := strconv.Atoi(c.Params("episode"))
	if err1 != nil || err2 != nil {
		return c.Status(400).JSON(fiber.Map{"error": "invalid season or episode"})
	}
	if add.seriesService == nil {
		return c.Status(503).JSON(fiber.Map{"error": "service unavailable"})
	}
	res, err := add.seriesService.ValidateEpisodeAvailability(seriesID, season, episode)
	if err != nil {
		return c.Status(500).JSON(fiber.Map{"error": err.Error()})
	}
	return c.JSON(res)
}

func (add *Addon) HandleGetCoverageRecommendations(c *fiber.Ctx) error {
	seriesID := c.Params("seriesId")
	season, err := strconv.Atoi(c.Params("season"))
	if err != nil {
		return c.Status(400).JSON(fiber.Map{"error": "invalid season"})
	}
	if add.seriesService == nil {
		return c.Status(503).JSON(fiber.Map{"error": "service unavailable"})
	}
	res, err := add.seriesService.GetCoverageRecommendations(seriesID, season)
	if err != nil {
		return c.Status(500).JSON(fiber.Map{"error": err.Error()})
	}
	return c.JSON(fiber.Map{"recommendations": res})
}

func (add *Addon) HandleExportCoverageReport(c *fiber.Ctx) error {
	seriesID := c.Params("seriesId")
	format := c.Query("format", "json")
	if add.episodeCoverageService == nil {
		return c.Status(503).JSON(fiber.Map{"error": "service unavailable"})
	}
	data, err := add.episodeCoverageService.ExportCoverageReport(seriesID, format)
	if err != nil {
		return c.Status(500).JSON(fiber.Map{"error": err.Error()})
	}
	if format == "csv" {
		c.Set("Content-Type", "text/csv")
	} else {
		c.Set("Content-Type", "application/json")
	}
	return c.Send(data)
}

func (add *Addon) HandleGetSeriesWithDiscovery(c *fiber.Ctx) error {
	seriesID := c.Params("seriesId")
	season, err := strconv.Atoi(c.Params("season"))
	if err != nil {
		return c.Status(400).JSON(fiber.Map{"error": "invalid season"})
	}
	if add.seriesService == nil {
		return c.Status(503).JSON(fiber.Map{"error": "service unavailable"})
	}
	res, err := add.seriesService.GetSeriesWithEpisodeDiscovery(seriesID, season)
	if err != nil {
		return c.Status(500).JSON(fiber.Map{"error": err.Error()})
	}
	return c.JSON(res)
}

// helpers
func mask(s string) string {
	if s == "" {
		return s
	}
	if len(s) <= 8 {
		return "****"
	}
	return s[:4] + "****" + s[len(s)-4:]
}

func getTraktClientID(t *trakt.Trakt) string {
	// Trakt client stores client ID internally; not exposed, keep placeholder
	// For UI purposes we do not reveal exact value
	if t == nil {
		return ""
	}
	return "configured"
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
	MetaInfo       *appmodel.MetaInfo
	TitleInfo      *titleparser.MetaInfo
	Indexer        *prowlarr.Indexer
	Torrent        *prowlarr.Torrent
	SearchBySeason bool
	Prowlarr       *prowlarr.Prowlarr
	UserData       *UserData
}

// Interface methods for utils compatibility
func (sr *streamRecord) GetTorrent() *prowlarr.Torrent {
	return sr.Torrent
}

func (sr *streamRecord) GetTitleInfo() *titleparser.MetaInfo {
	return sr.TitleInfo
}

// addonFilterAdapter adapts addon.streamRecord to services.FilterRecord
type addonFilterAdapter struct {
	r *streamRecord
}

func (a *addonFilterAdapter) GetTorrent() *prowlarr.Torrent       { return a.r.Torrent }
func (a *addonFilterAdapter) GetTitleInfo() *titleparser.MetaInfo { return a.r.TitleInfo }
func (a *addonFilterAdapter) GetContentType() string              { return string(a.r.ContentType) }
func (a *addonFilterAdapter) GetMetaInfoIMDB() uint {
	if a.r.MetaInfo == nil {
		return 0
	}
	return a.r.MetaInfo.IMDBID
}
func (a *addonFilterAdapter) GetRequestedSeason() int  { return a.r.Season }
func (a *addonFilterAdapter) GetRequestedEpisode() int { return a.r.Episode }

// Cache adapter methods for proper type handling
func (add *Addon) getCachedStreamRecords(cacheKey string) []*streamRecord {
	log.Infof("Addon.getCachedStreamRecords: cacheKey=%s", cacheKey)
	// Get raw data from cache service
	data, err := add.database.GetTorrentResults(cacheKey)
	if err != nil {
		return nil
	}

	// Define the structure we expect from cache
	type cachedStreamResults struct {
		Records   []*streamRecord `json:"records"`
		Timestamp int64           `json:"timestamp"`
	}

	var cached cachedStreamResults
	err = json.Unmarshal(data, &cached)
	if err != nil {
		// Try canonical format FIRST: array of CachedStreamRecord (used by PersistResults)
		// This is the current format, so check it before legacy format to avoid overwriting newer data
		var canonical []appmodel.CachedStreamRecord
		if err3 := json.Unmarshal(data, &canonical); err3 == nil && len(canonical) > 0 {
			log.Infof("Retrieved %d cached stream records (canonical format) for key: %s", len(canonical), cacheKey)

			// Convert canonical format to streamRecord format
			var converted []*streamRecord
			for _, cr := range canonical {
				if cr.MetaInfo == nil || cr.Torrent == nil {
					continue
				}

				record := &streamRecord{
					ContentType:    ContentType(cr.ContentType),
					ID:             cr.ID,
					Season:         cr.Season,
					Episode:        cr.Episode,
					BaseURL:        cr.BaseURL,
					RemoteAddress:  cr.RemoteAddress,
					MetaInfo:       cr.MetaInfo,
					TitleInfo:      cr.TitleInfo,
					Torrent:        cr.Torrent,
					SearchBySeason: cr.SearchBySeason,
					Prowlarr:       add.prowlarrClient, // Set the Prowlarr client for cached records
				}
				converted = append(converted, record)
			}

			log.Infof("Converted %d canonical records to streamRecord format for key: %s", len(converted), cacheKey)
			return converted
		}

		// Try legacy format: an array of streamRecord (precaching wrote raw arrays)
		// Only check this if canonical format failed, to avoid overwriting newer canonical data
		var legacy []*streamRecord
		if err2 := json.Unmarshal(data, &legacy); err2 == nil {
			log.Infof("Retrieved %d cached stream records (legacy array format) for key: %s", len(legacy), cacheKey)

			// Ensure all legacy records have the Prowlarr client set
			for _, record := range legacy {
				if record != nil && record.Prowlarr == nil {
					record.Prowlarr = add.prowlarrClient
				}
			}

			// Migrate legacy array format into new wrapper { records, timestamp }
			wrapped := struct {
				Records   []*streamRecord `json:"records"`
				Timestamp int64           `json:"timestamp"`
			}{
				Records:   legacy,
				Timestamp: time.Now().Unix(),
			}
			if out, err3 := json.Marshal(wrapped); err3 == nil {
				// Derive metadata from first record if available
				imdbID := deriveIMDBIDFromCacheContext(cacheKey, legacy)
				title := "unknown"
				contentType := "series"
				if len(legacy) > 0 {
					if legacy[0].MetaInfo != nil && legacy[0].MetaInfo.Name != "" {
						title = legacy[0].MetaInfo.Name
					}
					if legacy[0].ContentType == ContentTypeMovie {
						contentType = "movie"
					}
				}
				if imdbID == "" {
					imdbID = "unknown"
				}

				if errSet := add.database.SetTorrentResults(cacheKey, imdbID, title, contentType, out); errSet != nil {
					log.Warnf("Cache: Legacy migration write failed for key %s: %v", cacheKey, errSet)
				} else {
					log.Infof("Cache: Migrated legacy cached entry to wrapped format for key: %s", cacheKey)
				}
			} else {
				log.Debugf("Cache: Failed to marshal migrated wrapper for key %s: %v", cacheKey, err3)
			}

			return legacy
		}

		log.Errorf("Failed to unmarshal cached stream records: %v", err)
		return nil
	}

	// Ensure all cached records have the Prowlarr client set
	// InfoHash will be fetched on-demand for top filtered results only (optimization)
	for _, record := range cached.Records {
		if record != nil && record.Prowlarr == nil {
			record.Prowlarr = add.prowlarrClient
		}
	}

	cacheAge := time.Now().Unix() - cached.Timestamp
	log.Infof("Retrieved %d cached stream records for key: %s (cached %d hours ago)", len(cached.Records), cacheKey, cacheAge/3600)
	return cached.Records
}

// getCachedStreamRecordsWithEpisodeFallback checks both standard cache and episode-specific cache for series
func (add *Addon) getCachedStreamRecordsWithEpisodeFallback(contentType, contentID, cacheKey string) []*streamRecord {
	// First try the standard cache key
	records := add.getCachedStreamRecords(cacheKey)
	if len(records) > 0 {
		log.Infof("Cache: Found %d records using standard cache key: %s", len(records), cacheKey)
		return records
	}

	// For series, also check for episode-specific cache keys
	if contentType == "series" {
		baseID, season, episode, ok := utils.ParseContentID(contentID)
		if ok && baseID != "" {
			// Try episode-specific cache keys. We support both legacy precache
			// naming and the canonical persistent keys used by PersistResultsByEpisode.
			idNo := strings.TrimPrefix(baseID, "tt")
			idWith := baseID
			if !strings.HasPrefix(baseID, "tt") {
				idWith = "tt" + baseID
			}

			candidates := []string{
				// Current format: underscore-separated numbers (series_tt1234567_1_5)
				fmt.Sprintf("series_%s_%d_%d", idWith, season, episode),
				fmt.Sprintf("series_%s_%d_%d", idNo, season, episode),
				// Legacy precache format (for reading old entries only)
				fmt.Sprintf("precache_series_%s_s%02de%02d", idWith, season, episode),
				fmt.Sprintf("precache_series_%s_s%02de%02d", idNo, season, episode),
			}
			for _, episodeCacheKey := range candidates {
				episodeRecords := add.getCachedStreamRecords(episodeCacheKey)
				if len(episodeRecords) > 0 {
					log.Infof("Cache: Found %d records using episode-specific cache key: %s", len(episodeRecords), episodeCacheKey)
					return episodeRecords
				}
				log.Debugf("Cache: No episode-specific cache found for key: %s", episodeCacheKey)
			}
		}
	}

	log.Debugf("Cache: No cached records found for key: %s", cacheKey)
	return nil
}

// streamRecordToCachedStreamRecord converts a streamRecord to CachedStreamRecord for validation
func streamRecordToCachedStreamRecord(r *streamRecord) appmodel.CachedStreamRecord {
	return appmodel.CachedStreamRecord{
		ContentType:    string(r.ContentType),
		ID:             r.ID,
		Season:         r.Season,
		Episode:        r.Episode,
		BaseURL:        r.BaseURL,
		RemoteAddress:  r.RemoteAddress,
		MetaInfo:       r.MetaInfo,
		TitleInfo:      r.TitleInfo,
		Indexer:        r.Indexer,
		Torrent:        r.Torrent,
		SearchBySeason: r.SearchBySeason,
	}
}

// cacheStreamRecords marshals and persists raw stream records. It deliberately
// avoids applying runtime filters: cached records represent the unfiltered
// dataset and filtering is applied at request-time (or during explicit cache
// requests where userData is provided).
func (add *Addon) cacheStreamRecords(cacheKey string, records []*streamRecord) {
	log.Infof("Addon.cacheStreamRecords: cacheKey=%s, records=%d", cacheKey, len(records))
	// Don't cache empty or very small result sets to avoid caching failures
	if len(records) == 0 {
		log.Infof("Cache: Skipping cache for empty results (key: %s)", cacheKey)
		return
	}

	// Cache all results, even single results (user requested change)
	// Previously skipped results < 3 to avoid partial failures, but user wants all results cached

	// Extract metadata from first record for database storage
	imdbID := deriveIMDBIDFromCacheContext(cacheKey, records)
	title := "unknown"
	contentType := "unknown"
	if len(records) > 0 {
		if records[0].MetaInfo != nil {
			title = records[0].MetaInfo.Name
		}
		if records[0].ContentType == ContentTypeMovie {
			contentType = "movie"
		} else {
			contentType = "series"
		}
	}

	if imdbID == "" {
		imdbID = "unknown"
	}

	// Store wrapped records for canonical cache format
	wrapped := struct {
		Records   []*streamRecord `json:"records"`
		Timestamp int64           `json:"timestamp"`
	}{
		Records:   records,
		Timestamp: time.Now().Unix(),
	}
	data, err := json.Marshal(wrapped)
	if err != nil {
		log.Errorf("Failed to marshal stream records: %v", err)
		return
	}

	// Log what we're about to store for debugging
	log.Infof("Cache: Storing - cacheKey=%s, imdbID=%s, title=%s, contentType=%s", cacheKey, imdbID, title, contentType)

	err = add.database.SetTorrentResults(cacheKey, imdbID, title, contentType, data)
	if err != nil {
		log.Errorf("Failed to cache stream records: %v", err)
	} else {
		log.Infof("Cached %d stream records for key: %s", len(records), cacheKey)
	}

	// If this is a series search, also enqueue a full cache request that runs the
	// full pipeline (parse -> filter -> group -> persist). This ensures series
	// searches normalize and populate episode-specific cache rows automatically.
	if contentType == "series" && add.cacheRequestService != nil {
		// Fire-and-forget: ProcessCacheRequest runs asynchronously
		go func() {
			// Ensure user data is set right before use (critical for pipeline creation)
			// This ensures user data is available even if config was reloaded or service was reset
			if add.cacheRequestService != nil {
				// Get user data - create defaults if not available
				userData := add.defaultUserData
				if userData == nil {
					log.Warnf("Cache: defaultUserData is nil, creating defaults for background cache request")
					userData = NewUserDataWithDefaults()
					add.defaultUserData = userData // Store for future use
				}
				add.cacheRequestService.SetUserData(userData)
			}
			_, err := add.cacheRequestService.ProcessCacheRequest(services.CacheRequest{
				IMDBID:      imdbID,
				Title:       title,
				ContentType: "series",
			})
			if err != nil {
				log.Warnf("Cache: failed to enqueue full pipeline cache request for %s: %v", imdbID, err)
			}
		}()
	}
}

func deriveIMDBIDFromCacheContext(cacheKey string, records []*streamRecord) string {
	var candidates []string

	if len(records) > 0 {
		if first := records[0]; first != nil {
			if first.ID != "" {
				candidates = append(candidates, first.ID)
			}
			if first.MetaInfo != nil && first.MetaInfo.IMDBID > 0 {
				candidates = append(candidates, fmt.Sprintf("tt%d", first.MetaInfo.IMDBID))
			}
		}
	}

	if cacheKey != "" {
		candidates = append(candidates, cacheKey)
		for _, part := range cacheKeyDelimiter.Split(cacheKey, -1) {
			if part != "" {
				candidates = append(candidates, part)
			}
		}
	}

	for _, candidate := range candidates {
		normalized := strings.ToLower(strings.TrimSpace(candidate))
		if normalized == "" || normalized == "unknown" || normalized == "0" {
			continue
		}

		if match := imdbKeyPattern.FindString(normalized); match != "" {
			digits := strings.TrimPrefix(match, "tt")
			if len(digits) < 7 {
				digits = strings.Repeat("0", 7-len(digits)) + digits
			}
			return "tt" + digits
		}

		if digits := numericIDPattern.FindString(normalized); digits != "" {
			if len(digits) < 7 {
				digits = strings.Repeat("0", 7-len(digits)) + digits
			}
			return "tt" + digits
		}
	}

	return ""
}

func New(opts ...Option) *Addon {
	log.Infof("Addon: Initializing StreamX addon")

	// Initialize PostgreSQL database (required)
	db, err := database.NewFromEnv()
	if err != nil {
		log.Fatalf("Addon: Failed to initialize PostgreSQL database: %v", err)
	}

	addon := &Addon{
		description:              "Advanced torrent streaming addon with Prowlarr integration",
		cinemetaClient:           cinemeta.NewWithDatabase(db),
		traktCache:               database.NewTraktCache(db, ""), // PostgreSQL-backed Trakt cache
		database:                 db,
		traktClient:              trakt.New(""),                            // Will be set via options if API key provided
		transmissionService:      services.NewTransmissionService(),        // Transmission integration service
		metadataService:          services.NewMetadataService(db),          // Metadata integration service
		cacheService:             services.NewCacheService(db),             // Cache management service (PostgreSQL-only)
		cacheOptimizationService: services.NewCacheOptimizationService(db), // Cache optimization service
	}

	log.Infof("Addon: Applying %d configuration options", len(opts))
	for _, opt := range opts {
		opt(addon)
	}

	// Initialize services after configuration is applied
	addon.traktService = services.NewTraktService(addon.traktClient, addon.traktCache, addon.database, addon.prowlarrClient, addon.cacheService, addon.cacheOptimizationService, addon.cinemetaClient)

	// Initialize CinemetaService early - for collection we only need cinemetaClient and database
	// prowlarrClient and traktService are optional (only needed for deprecated precaching methods)
	if addon.cinemetaClient != nil && addon.database != nil {
		// prowlarrClient can be nil - it's only needed for deprecated precaching, not collection
		addon.cinemetaService = services.NewCinemetaService(addon.cinemetaClient, addon.database, addon.prowlarrClient, addon.traktService)
		log.Infof("Addon: CinemetaService initialized (prowlarrClient=%v, traktService=%v - optional for collection)",
			addon.prowlarrClient != nil, addon.traktService != nil)
	} else {
		log.Warnf("Addon: CinemetaService not initialized - cinemetaClient=%v, database=%v",
			addon.cinemetaClient != nil, addon.database != nil)
	}

	// Set default user data on TraktService for background pre-caching operations
	if addon.defaultUserData != nil && addon.traktService != nil {
		addon.traktService.SetUserData(addon.defaultUserData)
		log.Infof("Addon: Set default user data on TraktService for background filtering")
	}

	// TMDB service is initialized in SetTmdbAPIKey when API key is set
	if addon.tmdbService == nil && addon.tmdbAPIKey != "" {
		addon.tmdbService = services.NewTMDBService(addon.tmdbAPIKey, addon.database, addon.prowlarrClient, addon.cacheService)
		if addon.tmdbService != nil && addon.cinemetaClient != nil {
			addon.tmdbService.SetCinemetaClient(addon.cinemetaClient)
			log.Infof("Addon: Set Cinemeta client on TMDB service for IMDB ID lookups")
		}
		if addon.tmdbService != nil && addon.traktService != nil {
			addon.tmdbService.SetTraktService(addon.traktService)
			log.Infof("Addon: Set Trakt service on TMDB service for precaching")
		}
		log.Infof("Addon: TMDB service initialized in ApplyConfig")
	}

	// Update TMDB service with the new user data if it exists
	if addon.tmdbService != nil {
		addon.tmdbService.SetUserData(addon.defaultUserData)
		log.Infof("Addon: Updated TMDB service with YAML user data for background filtering")
	}

	// Note: CinemetaService uses TraktService's precache methods, which already have user data set
	// So user settings (filtering, quality preferences, etc.) are automatically applied to Cinemeta precaching
	addon.torrentService = services.NewTorrentService(addon.database, addon.metadataService, addon.transmissionService, addon.cacheService, addon.prowlarrClient)

	// Set torrentService on TMDB and Trakt services for optimized persistence
	if addon.tmdbService != nil && addon.torrentService != nil {
		addon.tmdbService.SetTorrentService(addon.torrentService)
		log.Debugf("Addon: Set torrentService on TMDB service for optimized persistence")
	}
	if addon.traktService != nil && addon.torrentService != nil {
		addon.traktService.SetTorrentService(addon.torrentService)
		log.Debugf("Addon: Set torrentService on Trakt service for optimized persistence")
	}

	// Cache request service for full caching pipeline (uses existing services)
	addon.cacheRequestService = services.NewCacheRequestService(addon.database, addon.prowlarrClient, addon.cacheService, addon.torrentService)

	// Set CacheRequestService on TraktService for unified caching logic (DRY)
	if addon.traktService != nil && addon.cacheRequestService != nil {
		addon.traktService.SetCacheRequestService(addon.cacheRequestService)
		log.Debugf("Addon: Set cacheRequestService on Trakt service for unified caching logic")
	}

	// Ensure cacheRequestService has a valid Prowlarr client reference
	if addon.cacheRequestService != nil && addon.prowlarrClient != nil {
		addon.cacheRequestService.SetProwlarrClient(addon.prowlarrClient)
	}

	// Set TMDB API key on cacheRequestService for TMDB ID lookups
	if addon.cacheRequestService != nil && addon.tmdbAPIKey != "" {
		addon.cacheRequestService.SetTMDBAPIKey(addon.tmdbAPIKey)
		log.Debugf("Addon: Set TMDB API key on cacheRequestService")
	}

	// Note: CacheService settings (pruneTopN, CacheMinSeeders, filtering pipeline) are set
	// by SetDefaultSearchSettings() during configuration, not here. This function only
	// propagates the Prowlarr client to services.

	// Set user data directly on cacheRequestService if available (critical for filtering pipeline)
	// This must be done so TraktService can use the unified caching logic with proper filtering
	if addon.cacheRequestService != nil && addon.defaultUserData != nil {
		addon.cacheRequestService.SetUserData(addon.defaultUserData)
		log.Infof("Addon: Set default user data directly on CacheRequestService for filtering pipelines")
	}

	// Also set CacheService min seeders from user data (CacheMinSeeders or MinSeeders fallback)
	if addon.cacheService != nil && addon.defaultUserData != nil {
		cacheMinSeedersSet := false
		if v := addon.defaultUserData.GetCacheMinSeeders(); v != "" {
			if n, err := strconv.Atoi(v); err == nil && n >= 0 {
				addon.cacheService.SetUserCacheMinSeeders(n)
				cacheMinSeedersSet = true
				log.Infof("Addon: Updated CacheService (startup) with user CacheMinSeeders setting: %d", n)
			}
		}
		if !cacheMinSeedersSet {
			if v := addon.defaultUserData.GetMinSeeders(); v != "" {
				if n, err := strconv.Atoi(v); err == nil && n >= 0 {
					addon.cacheService.SetUserCacheMinSeeders(n)
					log.Infof("Addon: Updated CacheService (startup) with fallback MinSeeders setting: %d", n)
				}
			}
		}
	}

	// Propagate user data to CacheRequestService via callback to ensure UI pre-caching uses same filtering
	if addon.defaultUserData != nil && addon.cacheUISetUserData != nil {
		addon.cacheUISetUserData(addon.defaultUserData)
		log.Infof("Addon: Propagated default user data to CacheRequestService for UI pre-caching filtering")
	}

	// Initialize episode discovery/coverage services and series service
	addon.episodeDiscoveryService = services.NewEpisodeDiscoveryService(addon.database, addon.prowlarrClient, addon.cacheService, addon.cinemetaClient)
	addon.episodeCoverageService = services.NewEpisodeCoverageService(addon.database, addon.episodeDiscoveryService, addon.cacheService)
	addon.seriesService = services.NewSeriesServiceWithDiscovery(addon.episodeDiscoveryService, addon.episodeCoverageService)

	// Set up circular dependency between cache and trakt/tmdb services
	addon.cacheService.SetTraktService(addon.traktService)
	if addon.tmdbService != nil {
		addon.cacheService.SetTMDBService(addon.tmdbService)
	}
	addon.cacheService.SetEpisodeDiscoveryServices(addon.episodeDiscoveryService, addon.episodeCoverageService)

	// Connect cache optimization service to cache service
	if addon.cacheOptimizationService != nil && addon.cacheService != nil {
		addon.cacheService.SetCacheOptimizationService(addon.cacheOptimizationService)
		log.Debug("Addon: Connected CacheOptimizationService to CacheService")
	}

	// Connect TraktService to EpisodeDiscoveryService for efficient pre-caching
	if addon.traktService != nil && addon.episodeDiscoveryService != nil {
		addon.traktService.SetEpisodeDiscoveryService(addon.episodeDiscoveryService)
		log.Debug("Addon: Connected TraktService to EpisodeDiscoveryService for shared search logic")
	}

	// Initialize unified discovery service and register sources
	addon.unifiedDiscoveryService = services.NewUnifiedDiscoveryService()
	// Set database for batch cache checking
	if addon.database != nil {
		addon.unifiedDiscoveryService.SetDatabase(addon.database)
	}

	// Initialize precache service
	if addon.database != nil {
		precachedManager := database.NewPrecachedContentManager(addon.database)
		addon.precacheService = services.NewPrecacheService(
			addon.unifiedDiscoveryService,
			addon.cacheService,
			precachedManager,
		)

		// Set TMDB API key for fetching details during precaching
		if addon.tmdbAPIKey != "" {
			addon.precacheService.SetTMDBAPIKey(addon.tmdbAPIKey)
		}

		// Configure scheduling (24 hours by default, can be made configurable)
		addon.precacheService.ConfigureScheduling(true, 24*time.Hour)

		// Wire precache service to unified discovery service for caching search results
		if addon.unifiedDiscoveryService != nil {
			addon.unifiedDiscoveryService.SetPrecacheService(addon.precacheService)
			log.Debug("Addon: Wired precache service to unified discovery service for search result caching")
		}

		log.Info("Addon: Initialized precache service with 24-hour scheduling")
	}

	// Register Trakt discovery source (only if client is configured with API key)
	if addon.traktClient != nil && addon.traktClient.IsConfigured() && addon.traktCache != nil {
		traktSource := services.NewTraktDiscoverySource(addon.traktClient, addon.traktCache, addon.database)
		addon.unifiedDiscoveryService.RegisterSource(traktSource)
		log.Infof("Addon: Registered Trakt discovery source with API key")
	} else if addon.traktClient != nil || addon.traktCache != nil {
		log.Debugf("Addon: Trakt client exists but not configured with API key, skipping discovery source registration")
	}

	// Register TMDB discovery source (only if service is configured with API key)
	if addon.tmdbService != nil {
		tmdbClient := addon.tmdbService.GetTMDBClient()
		tmdbCache := addon.tmdbService.GetTMDBCache()
		if tmdbClient != nil && tmdbCache != nil && tmdbClient.IsConfigured() {
			tmdbSource := services.NewTMDBDiscoverySource(tmdbClient, tmdbCache, addon.database, addon.cinemetaClient, addon.traktClient)
			if tmdbSource.IsConfigured() {
				addon.unifiedDiscoveryService.RegisterSource(tmdbSource)
				log.Infof("Addon: Registered TMDB discovery source with API key")
			} else {
				log.Debugf("Addon: TMDB service exists but not properly configured, skipping discovery source registration")
			}
		} else {
			log.Debugf("Addon: TMDB service not available or not configured, skipping discovery source registration")
		}
	}

	// Prowlarr client may be configured via environment variables or YAML/UI later.
	// Do not log a warning here to avoid premature/contradictory messages during startup.
	if addon.prowlarrClient != nil {
		log.Infof("Addon: Prowlarr client initialized successfully (env)")
	}

	// NOTE: Do not start background services here. They must be started by
	// the outer process after YAML configuration has been applied so services
	// can pick up configured clients (Prowlarr, Transmission, Trakt, etc.).
	// Starting them here would cause services to initialize with environment
	// defaults only, then be reconfigured later which can lead to unexpected
	// behavior. The caller (main.go) should call add.StartBackgroundServices()
	// after applyYAMLConfiguration(yamlCfg, add).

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

func (add *Addon) HandleCacheStats(c *fiber.Ctx) error {
	stats := add.cacheService.GetCacheStats(add.metadataService, add.traktCache)
	return c.JSON(fiber.Map{
		"cache_stats": stats,
		"timestamp":   time.Now().Unix(),
	})
}

func (add *Addon) HandleCacheStatsByType(c *fiber.Ctx) error {
	if add.database == nil {
		return c.Status(503).JSON(fiber.Map{
			"error": "Database not available",
		})
	}

	stats, err := add.database.GetCacheStatsByType()
	if err != nil {
		return c.Status(500).JSON(fiber.Map{
			"error": fmt.Sprintf("Failed to get cache stats by type: %v", err),
		})
	}

	return c.JSON(fiber.Map{
		"cache_stats_by_type": stats,
		"timestamp":           time.Now().Unix(),
	})
}

func (add *Addon) HandleCacheRefresh(c *fiber.Ctx) error {
	cacheType := c.Query("type", "all")

	refreshed := []string{}

	switch cacheType {
	case "indexers":
		add.cacheService.ClearIndexerCache()
		refreshed = append(refreshed, "indexers")
	case "metadata":
		add.metadataService.ClearMetadataCache()
		refreshed = append(refreshed, "metadata")
	case "trakt":
		add.traktCache.ClearCache()
		refreshed = append(refreshed, "trakt")
	case "all":
		add.cacheService.ClearIndexerCache()
		add.metadataService.ClearMetadataCache()
		add.traktCache.ClearCache()
		refreshed = []string{"indexers", "metadata", "trakt"}
	default:
		return c.Status(400).JSON(fiber.Map{
			"error": "Invalid cache type. Use: indexers, metadata, trakt, or all",
		})
	}

	log.Infof("Cache refresh: Cleared %v caches via API request", refreshed)

	return c.JSON(fiber.Map{
		"message":   "Cache refreshed successfully",
		"refreshed": refreshed,
		"timestamp": time.Now().Unix(),
	})
}

func (add *Addon) HandleTraktTrending(c *fiber.Ctx) error {
	return add.traktService.HandleTraktTrending(c)
}

func (add *Addon) HandleTraktPopular(c *fiber.Ctx) error {
	return add.traktService.HandleTraktPopular(c)
}

func (add *Addon) HandleTraktAnticipated(c *fiber.Ctx) error {
	return add.traktService.HandleTraktAnticipated(c)
}

func (add *Addon) HandleTraktDebug(c *fiber.Ctx) error {
	return add.traktService.HandleTraktDebug(c)
}

func (add *Addon) HandleTraktSearch(c *fiber.Ctx) error {
	return add.traktService.HandleTraktSearch(c)
}

// HandleUnifiedSearch handles unified search across multiple discovery sources
func (add *Addon) HandleUnifiedSearch(c *fiber.Ctx) error {
	if add.unifiedDiscoveryService == nil {
		return c.Status(fiber.StatusServiceUnavailable).JSON(fiber.Map{
			"error": "Unified discovery service not available",
		})
	}

	// Ensure unified discovery service has access to precache service for caching search results
	if add.unifiedDiscoveryService != nil && add.precacheService != nil {
		add.unifiedDiscoveryService.SetPrecacheService(add.precacheService)
	}

	return add.unifiedDiscoveryService.HandleUnifiedSearch(c)
}

// HandleGetAvailableSources returns a list of configured discovery sources
func (add *Addon) HandleGetAvailableSources(c *fiber.Ctx) error {
	if add.unifiedDiscoveryService == nil {
		return c.Status(fiber.StatusServiceUnavailable).JSON(fiber.Map{
			"error": "Unified discovery service not available",
		})
	}
	sources := add.unifiedDiscoveryService.GetAvailableSources()
	return c.JSON(fiber.Map{
		"sources": sources,
	})
}

func (add *Addon) HandleMetadataDebug(c *fiber.Ctx) error {
	return add.metadataService.HandleMetadataDebug(c)
}

// HandleDatabaseDebug provides comprehensive database diagnostics
func (add *Addon) HandleDatabaseDebug(c *fiber.Ctx) error {
	// Get comprehensive database health
	err := add.database.HealthCheck()

	// Get detailed statistics
	dbStats, _ := add.database.GetStats()
	metadataStats, _ := add.metadataService.GetMetadataStats()
	traktStats, _ := add.database.GetTraktStats()

	// Table row counts
	tableCounts := make(map[string]interface{})
	if torrentEntries, ok := dbStats["torrent_cache_entries"].(int); ok {
		tableCounts["torrent_cache"] = torrentEntries
	}
	if metadataEntries, ok := metadataStats["total_entries"].(int); ok {
		tableCounts["metadata_cache"] = metadataEntries
	}
	if traktEntries, ok := traktStats["total_entries"].(int); ok {
		tableCounts["trakt_cache"] = traktEntries
	}

	// Database file info
	dbInfo := make(map[string]interface{})
	if dbPath, ok := dbStats["database_path"].(string); ok {
		dbInfo["path"] = dbPath
	}
	if dbSize, ok := dbStats["database_size_mb"].(float64); ok {
		dbInfo["size_mb"] = dbSize
	}
	if pages, ok := dbStats["pages"].(int); ok {
		dbInfo["pages"] = pages
	}
	if pageSize, ok := dbStats["page_size"].(int); ok {
		dbInfo["page_size"] = pageSize
	}

	debugInfo := fiber.Map{
		"database_debug": fiber.Map{
			"health_check": map[string]interface{}{
				"status": func() string {
					if err == nil {
						return "healthy"
					}
					return "unhealthy"
				}(),
				"error": func() interface{} {
					if err != nil {
						return err.Error()
					}
					return nil
				}(),
			},
			"database_info": dbInfo,
			"table_counts":  tableCounts,
			"detailed_stats": fiber.Map{
				"torrent_cache":  dbStats,
				"metadata_cache": metadataStats,
				"trakt_cache":    traktStats,
			},
			"migration_status": fiber.Map{
				"torrent_cache":  "migrated_to_postgresql",
				"trakt_cache":    "migrated_to_postgresql",
				"metadata_cache": "migrated_to_postgresql",
				"file_cache":     "legacy_primary_cache_only",
			},
			"performance": fiber.Map{
				"storage_engine":  "PostgreSQL",
				"connection_pool": "auto-configured",
				"wal_management":  "automatic",
				"vacuum_settings": "automatic",
			},
		},
	}

	return c.JSON(debugInfo)
}

// HandleManualCleanup triggers manual cache cleanup
func (add *Addon) HandleManualCleanup(c *fiber.Ctx) error {
	log.Info("Manual cleanup: Starting manual cache cleanup via API")

	// Run cleanup in background to avoid blocking the HTTP response
	go func() {
		add.cacheService.CleanupCaches()
		log.Info("Manual cleanup: Manual cache cleanup completed")
	}()

	return c.JSON(fiber.Map{
		"status":  "success",
		"message": "Manual cache cleanup initiated",
		"details": fiber.Map{
			"retention_days": 30,
			"targets": []string{
				"file_cache (primary torrents)",
				"postgresql_database (torrents, metadata, trakt)",
			},
			"scheduled": "background_execution",
		},
	})
}

// HandleManualPreCache triggers manual nightly precache run
func (add *Addon) HandleManualPreCache(c *fiber.Ctx) error {
	log.Info("Manual precache: Starting manual nightly precache via API")

	// Run precache in background to avoid blocking the HTTP response
	go func() {
		// Try to lazy initialize CinemetaService if it's still nil (prowlarrClient is optional for collection)
		if add.cinemetaService == nil && add.cinemetaClient != nil && add.database != nil {
			add.cinemetaService = services.NewCinemetaService(add.cinemetaClient, add.database, add.prowlarrClient, add.traktService)
			log.Infof("Manual precache: CinemetaService initialized lazily before precache (prowlarrClient=%v, traktService=%v)",
				add.prowlarrClient != nil, add.traktService != nil)
		}

		var services []services.PrecacheServices
		if add.cinemetaService != nil {
			services = append(services, add.cinemetaService)
			log.Info("Manual precache: Including CinemetaService in collection")
		} else {
			log.Warnf("Manual precache: CinemetaService is nil, skipping - cinemetaClient=%v, database=%v",
				add.cinemetaClient != nil, add.database != nil)
		}
		if add.tmdbService != nil {
			services = append(services, add.tmdbService)
			log.Info("Manual precache: Including TMDBService in collection")
		} else {
			log.Warn("Manual precache: TMDBService is nil, skipping")
		}
		log.Infof("Manual precache: Passing %d services to RunNightlyPreCaching", len(services))
		add.traktService.RunNightlyPreCaching(services...)
		log.Info("Manual precache: Manual nightly precache completed")
	}()

	return c.JSON(fiber.Map{
		"status":  "success",
		"message": "Manual nightly pre-cache initiated",
		"details": fiber.Map{
			"phases": []string{
				"Phase 1: Popular & Trending Movies (Trakt + TMDB)",
				"Phase 2: Popular & Trending Shows (entire series)",
				"Phase 3: Recent Years Content",
				"Phase 4: Genre Content (7 genres)",
				"Phase 5: Additional Endpoints (top rated, etc.)",
				"Phase 6-11: Advanced filtering",
			},
			"content_coverage": fiber.Map{
				"trakt_movies":  "~500 popular + ~500 trending + box office + anticipated",
				"tmdb_movies":   "~320 movies (popular, top rated, upcoming, now playing, genres, years)",
				"trakt_shows":   "~200 popular + ~200 trending (entire series, all seasons)",
				"total_entries": "~1400+ movies, ~400+ series",
			},
			"infohash_fetching": "All torrents have InfoHash fetched and cached",
			"cache_strategy":    "Series-level caching (one query per series, all seasons stored)",
			"estimated_time":    "20-30 minutes for full pre-cache",
			"scheduled":         "background_execution",
		},
	})
}

// HandleManualCacheOptimization triggers manual cache optimization
func (add *Addon) HandleManualCacheOptimization(c *fiber.Ctx) error {
	log.Info("Manual cache optimization: Starting manual cache optimization via API")

	// Run optimization in background to avoid blocking the HTTP response
	go func() {
		add.cacheOptimizationService.ManualOptimizeCache()
		log.Info("Manual cache optimization: Manual cache optimization completed")
	}()

	return c.JSON(fiber.Map{
		"status":  "success",
		"message": "Manual cache optimization initiated",
		"details": fiber.Map{
			"optimization_strategy": "Keep top 5 highest quality torrents per entry",
			"quality_scoring":       "Uses existing filtering and quality scoring system",
			"database_impact":       "Reduces database size while maintaining best torrents",
			"scheduled":             "background_execution",
			"daily_schedule":        "3:00 PM daily automatic optimization",
		},
	})
}

// HandleWALCheckpoint triggers manual WAL checkpoint to reduce WAL file size
func (add *Addon) HandleWALCheckpoint(c *fiber.Ctx) error {
	if add.database == nil {
		return c.Status(503).JSON(fiber.Map{
			"error": "Database not available",
		})
	}

	// Check if force parameter is provided
	force := c.Query("force", "false") == "true"

	// PostgreSQL handles WAL automatically - no manual checkpoint needed
	log.Info("Manual WAL checkpoint requested - PostgreSQL handles this automatically")

	checkpointType := "standard"
	if force {
		checkpointType = "forced"
	}

	log.Infof("PostgreSQL handles %s WAL checkpoint automatically", checkpointType)
	return c.JSON(fiber.Map{
		"status":          "success",
		"message":         "PostgreSQL handles WAL checkpoints automatically",
		"checkpoint_type": checkpointType,
	})
}

// HandleApplyPruneAll triggers the unified prune and all cache fixes
// Runs in background and returns acceptance immediately.
func (add *Addon) HandleApplyPruneAll(c *fiber.Ctx) error {
	if add.cacheService == nil {
		return c.Status(503).JSON(fiber.Map{"error": "cache service unavailable"})
	}

	// Run in background to avoid blocking the HTTP response
	go func() {
		defer func() { _ = recover() }()

		log.Infof("Admin: Starting comprehensive Full DB Prune (background)")

		// Run optimization which includes all cache fixes (Step 1/3, 1b, 2/3) plus pruning (Step 3/3)
		// No need to call fixes separately - OptimizeCacheWithTopN does everything
		topN := add.cacheService.GetDefaultPruneTopN()
		log.Infof("Admin: Starting prune with topN=%d (includes all cache fixes)", topN)

		if add.cacheOptimizationService != nil {
			// Run optimization with topN (includes all fixes: corrupted/malformed IMDB IDs, ambiguous series, normalization, and pruning)
			add.cacheOptimizationService.OptimizeCacheWithTopN(topN)
			// Also run unrelated torrent cleanup
			log.Infof("Admin: Running unrelated torrent cleanup...")
			add.cacheOptimizationService.CleanupUnrelatedTorrents()
			// Clean up single-word title entries (removes incorrectly matched torrents like "Mad Square" matching "(MAD)²")
			log.Infof("Admin: Running single-word title cleanup...")
			add.cacheOptimizationService.CleanupSingleWordTitleEntries()
			// Re-filter cached entries using current user preferences (seeders, quality, resolution, etc.)
			log.Infof("Admin: Re-filtering cached entries with current user preferences...")
			add.cacheOptimizationService.RefilterCachedEntries()
			// PostgreSQL handles WAL automatically - no manual checkpoint needed
			log.Infof("Admin: PostgreSQL handles WAL management automatically")
		} else {
			log.Warnf("Admin: CacheOptimizationService unavailable, skipping optimization")
		}

		log.Infof("Admin: Full DB Prune completed (background)")
	}()

	return c.Status(202).JSON(fiber.Map{"status": "accepted", "message": "Full DB Prune started (includes all cache fixes)"})
}

// HandleRepruneCacheKey triggers pruning for a single cache entry identified by cacheKey
// Accepts JSON body { "cacheKey": "<key>" } or query param cacheKey
func (add *Addon) HandleRepruneCacheKey(c *fiber.Ctx) error {
	var body struct {
		CacheKey string `json:"cacheKey"`
	}
	if err := c.BodyParser(&body); err != nil {
		body.CacheKey = c.Query("cacheKey", body.CacheKey)
	}
	if body.CacheKey == "" {
		return c.Status(400).JSON(fiber.Map{"error": "cacheKey is required"})
	}
	if add.cacheService == nil {
		return c.Status(503).JSON(fiber.Map{"error": "cache service unavailable"})
	}

	pruned, orig, err := add.cacheService.RepruneCacheKey(body.CacheKey)
	if err != nil {
		log.Warnf("Reprune failed for %s: %v", body.CacheKey, err)
		return c.Status(500).JSON(fiber.Map{"status": "error", "error": err.Error()})
	}

	return c.JSON(fiber.Map{"status": "ok", "cacheKey": body.CacheKey, "pruned": pruned, "original": orig})
}

func (add *Addon) HandleGetStreams(c *fiber.Ctx) error {
	contentType := c.Params("type")
	contentIDRaw := c.Params("id")
	userDataRaw := c.Params("userData")
	log.Infof("Addon.HandleGetStreams called: contentType=%s, contentIDRaw=%s, userData=%t", contentType, contentIDRaw, userDataRaw != "")

	// URL decode the contentID (handles series IDs like tt29517360%3A1%3A1)
	contentID, err := url.QueryUnescape(contentIDRaw)
	if err != nil {
		log.Errorf("Failed to URL decode contentID %s: %v", contentIDRaw, err)
		contentID = contentIDRaw // Fallback to original if decode fails
	}

	log.Infof("Request: Stream request for %s ID: %s (decoded from: %s) (userData: %t)", contentType, contentID, contentIDRaw, userDataRaw != "")

	var userData *UserData

	if userDataRaw == "" {
		// Base route - use default configuration (YAML config if available, otherwise defaults)
		if add.prowlarrClient != nil {
			// Use defaultUserData if available (has YAML config), otherwise create new defaults
			if add.defaultUserData != nil {
				userData = &UserData{
					userConfig: add.defaultUserData.GetUserConfig().Clone(),
				}
				log.Infof("Config: Using YAML configuration (defaultUserData loaded)")
			} else {
				userData = NewUserDataWithDefaults()
				log.Infof("Config: Using default settings (no YAML config found)")
			}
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

	// Get user-configured timeout
	timeoutSeconds, err := strconv.Atoi(userData.GetSearchTimeout())
	if err != nil || timeoutSeconds < 10 || timeoutSeconds > 120 {
		timeoutSeconds = 60 // Increased default fallback for better results
	}

	// Create cache key for this request
	cacheKey := add.cacheService.GetCacheKey(contentType, contentID, userData)

	// Check cache first for unfiltered results (including episode-specific cache for series)
	log.Infof("Pipeline: Checking cache for unfiltered results with key: %s", cacheKey)
	unfilteredRecords := add.getCachedStreamRecordsWithEpisodeFallback(contentType, contentID, cacheKey)

	// If no results found with specific cache key, try multiple fallback strategies
	if len(unfilteredRecords) == 0 {
		// For movies, try the exact cache key format used by pre-caching first
		if contentType == "movie" {
			movieCacheKey := fmt.Sprintf("movie_%s", contentID)
			log.Debugf("Pipeline: Trying movie-specific cache key: %s", movieCacheKey)
			unfilteredRecords = add.getCachedStreamRecords(movieCacheKey)
			if len(unfilteredRecords) > 0 {
				log.Infof("Pipeline: Found %d cached movie results using pre-cache key: %s", len(unfilteredRecords), movieCacheKey)
			}
		}

		// If still no results, try global cache key as fallback
		if len(unfilteredRecords) == 0 {
			globalCacheKey := add.cacheService.GetGlobalCacheKey(contentType, contentID)
			log.Debugf("Pipeline: Trying global cache fallback with key: %s", globalCacheKey)
			unfilteredRecords = add.getCachedStreamRecordsWithEpisodeFallback(contentType, contentID, globalCacheKey)
		}

		// If still no results, try simple cache key format (used by PersistResults)
		if len(unfilteredRecords) == 0 {
			var simpleCacheKey string
			if contentType == "movie" {
				simpleCacheKey = fmt.Sprintf("movie_%s", contentID)
			} else {
				simpleCacheKey = fmt.Sprintf("series_%s", contentID)
			}
			log.Debugf("Pipeline: Trying simple cache key fallback: %s", simpleCacheKey)
			unfilteredRecords = add.getCachedStreamRecordsWithEpisodeFallback(contentType, contentID, simpleCacheKey)
		}
	}

	// Track if this is a cached request or on-demand
	isCachedRequest := len(unfilteredRecords) > 0

	// Store enrichedRecord metadata for validation (if available from on-demand request)
	var enrichedRecordMetaInfo *appmodel.MetaInfo

	var records []*streamRecord
	if isCachedRequest {
		// Cache already contains filtered, sorted, and pruned results - use as-is
		log.Infof("Pipeline: Found %d cached results (already filtered/sorted/pruned), using cached data", len(unfilteredRecords))
		records = unfilteredRecords
	} else {
		log.Infof("Pipeline: No cached results found, running torrent service pipeline")

		// Use torrent service to execute the search pipeline
		log.Infof("Pipeline: Starting torrent service pipeline execution with %ds timeout", timeoutSeconds)

		// Execute the pipeline using torrent service methods
		sourceFunc := add.torrentService.SourceFromContextWithUserData(c, userData, add.prowlarrClient, add.prowlarrURL, add.prowlarrAPIKey, contentID)

		// Get initial stream records
		sourceRecords, err := sourceFunc()
		if err != nil {
			log.Errorf("Pipeline: Failed to create source records: %v", err)
			unfilteredRecords = []*streamRecord{}
		} else if len(sourceRecords) == 0 {
			log.Warnf("Pipeline: No source records created")
			unfilteredRecords = []*streamRecord{}
		} else {
			// Process the source record through the torrent service pipeline
			sourceRecord := sourceRecords[0]

			// Convert to torrent service format
			torrentRecord := &services.StreamRecord{
				ContentType:    string(sourceRecord.ContentType),
				ID:             sourceRecord.ID,
				Season:         sourceRecord.Season,
				Episode:        sourceRecord.Episode,
				BaseURL:        sourceRecord.BaseURL,
				RemoteAddress:  sourceRecord.RemoteAddress,
				SearchBySeason: sourceRecord.SearchBySeason,
				Prowlarr:       sourceRecord.Prowlarr,
				UserData:       sourceRecord.UserData,
			}

			// Fetch metadata
			enrichedRecord, err := add.torrentService.FetchMetaInfo(torrentRecord)
			if err == nil && enrichedRecord != nil && enrichedRecord.MetaInfo != nil {
				// Store metadata for validation
				enrichedRecordMetaInfo = enrichedRecord.MetaInfo
			}
			if err != nil {
				log.Errorf("Pipeline: Failed to fetch metadata: %v", err)
				unfilteredRecords = []*streamRecord{}
			} else {
				// Search for torrents
				searchResults, err := add.torrentService.SearchDirectly(enrichedRecord)
				if err != nil {
					log.Errorf("Pipeline: Failed to search torrents: %v", err)
					unfilteredRecords = []*streamRecord{}
				} else {
					// Convert results back to addon format and deduplicate
					seenHashes := make(map[string]bool)
					for _, result := range searchResults {
						// Parse torrent title
						parsedResult, err := add.torrentService.ParseTorrentTitle(result)
						if err != nil {
							log.Warnf("Pipeline: Failed to parse torrent title: %v", err)
							continue
						}

						// Debug logging removed to reduce log bloat

						// Skip if no torrent or empty hash
						if parsedResult.Torrent == nil {
							continue
						}

						// For deduplication, use a combination of title and size if InfoHash is empty
						dedupeKey := parsedResult.Torrent.InfoHash
						if dedupeKey == "" {
							dedupeKey = fmt.Sprintf("%s_%d", parsedResult.Torrent.Title, parsedResult.Torrent.Size)
						}

						if seenHashes[dedupeKey] {
							continue
						}
						seenHashes[dedupeKey] = true

						// Convert back to addon streamRecord format
						addonRecord := &streamRecord{
							ContentType:    ContentType(parsedResult.ContentType),
							ID:             parsedResult.ID,
							Season:         parsedResult.Season,
							Episode:        parsedResult.Episode,
							BaseURL:        parsedResult.BaseURL,
							RemoteAddress:  parsedResult.RemoteAddress,
							MetaInfo:       parsedResult.MetaInfo,
							TitleInfo:      parsedResult.TitleInfo,
							Torrent:        parsedResult.Torrent,
							SearchBySeason: parsedResult.SearchBySeason,
							Prowlarr:       parsedResult.Prowlarr,
							UserData:       userData,
						}

						// Skip InfoHash fetching here - we'll fetch only for top filtered results
						// This saves 50-100 API calls (1-5s each) when we only need 5-10 results

						unfilteredRecords = append(unfilteredRecords, addonRecord)
					}
				}
			}
		}

		// Check if we got reasonable results or if timeout may have affected quality
		if len(unfilteredRecords) == 0 {
			log.Warnf("Pipeline: No results collected - check indexer availability and configuration")
		} else if len(unfilteredRecords) < 10 {
			log.Warnf("Pipeline: Only %d results collected - consider checking indexer performance", len(unfilteredRecords))
		} else {
			log.Infof("Pipeline: Pipeline execution completed - collected %d records", len(unfilteredRecords))
		}

		records = unfilteredRecords
	}

	// Validate records to filter out unrelated movies by year and title
	// This uses the same validation logic as precaching/cache_request for consistency (DRY)
	// Note: Cached records should already be validated, but we validate defensively in case:
	// 1. Cache was created before validation was added
	// 2. Cache was created through HandleGetStreams's cacheStreamRecords (which doesn't validate)
	// 3. Cache needs revalidation due to data quality issues
	var validatedRecords []*streamRecord
	if len(records) > 0 {
		// Get expected metadata (title, year, IMDB ID) from enrichedRecord, first record, or contentID
		var expectedTitle string
		var expectedYear int
		var expectedIMDBID string

		// Priority 1: Use enrichedRecord metadata if available (most accurate)
		if enrichedRecordMetaInfo != nil {
			expectedTitle = enrichedRecordMetaInfo.Name
			expectedYear = enrichedRecordMetaInfo.FromYear
			if enrichedRecordMetaInfo.IMDBID > 0 {
				expectedIMDBID = fmt.Sprintf("tt%d", enrichedRecordMetaInfo.IMDBID)
			}
		}

		// Priority 2: Try to get from first record's MetaInfo
		if expectedTitle == "" && records[0] != nil && records[0].MetaInfo != nil {
			expectedTitle = records[0].MetaInfo.Name
			if expectedYear == 0 {
				expectedYear = records[0].MetaInfo.FromYear
			}
			if expectedIMDBID == "" && records[0].MetaInfo.IMDBID > 0 {
				expectedIMDBID = fmt.Sprintf("tt%d", records[0].MetaInfo.IMDBID)
			}
		}

		// Fallback to contentID if IMDB ID not found
		if expectedIMDBID == "" {
			expectedIMDBID = contentID
		}

		// Only validate if we have expected metadata (same pattern as precaching/cache_request)
		if expectedTitle != "" && expectedIMDBID != "" {
			// Convert streamRecord to CachedStreamRecord for validation (same format as other services)
			cachedRecords := make([]appmodel.CachedStreamRecord, 0, len(records))
			for _, r := range records {
				if r == nil {
					continue
				}
				cachedRecords = append(cachedRecords, streamRecordToCachedStreamRecord(r))
			}

			// Use same validation function as precaching/cache_request (DRY)
			validatedCachedRecords := services.ValidateRecordsWithSmartMatching(
				cachedRecords, expectedTitle, expectedIMDBID, contentType, expectedYear)

			// Convert back to streamRecord while preserving runtime data
			validatedRecords = make([]*streamRecord, 0, len(validatedCachedRecords))
			for _, cached := range validatedCachedRecords {
				// Find original record to preserve runtime data (Prowlarr, UserData, etc.)
				for _, orig := range records {
					if orig != nil && orig.Torrent != nil && cached.Torrent != nil {
						// Match by torrent title and size
						if orig.Torrent.Title == cached.Torrent.Title && orig.Torrent.Size == cached.Torrent.Size {
							validatedRecords = append(validatedRecords, orig)
							break
						}
					}
				}
			}

			if len(validatedRecords) < len(records) {
				log.Infof("Pipeline: Validation filtered out %d unrelated records (expected: %s, year: %d) - %d records remain",
					len(records)-len(validatedRecords), expectedTitle, expectedYear, len(validatedRecords))
			} else {
				log.Debugf("Pipeline: Validation passed - all %d records match expected title and year", len(records))
			}
		} else {
			// No metadata available, skip validation (same behavior as other services)
			log.Debugf("Pipeline: Skipping validation - missing metadata (title=%s, imdbID=%s)", expectedTitle, expectedIMDBID)
			validatedRecords = records
		}
	} else {
		validatedRecords = records
	}

	// Apply filtering based on content type and cache status
	// Movies: Skip filtering if cached (already filtered during caching)
	// Series: Always filter for episode matching (cache may contain multiple episodes)
	var filteredRecords []*streamRecord

	if isCachedRequest && contentType == "movie" {
		// Movies are already filtered during caching, but we still need to validate
		// Use validated records instead of raw cached records
		log.Infof("Pipeline: Using validated cached movie results - %d records", len(validatedRecords))
		filteredRecords = validatedRecords
	} else {
		// Apply filtering for on-demand requests or series (need episode matching)
		log.Infof("Pipeline: Applying filtering to %d records (cached=%v, contentType=%s)", len(validatedRecords), isCachedRequest, contentType)
		filteredRecords = make([]*streamRecord, 0, len(records))
		fs := services.GetFilteringService()
		excludeFilter := fs.CreateExcludeFilter(userData)

		for _, record := range validatedRecords {
			// Skip records with missing essential data
			if record == nil || record.Torrent == nil || record.TitleInfo == nil {
				log.Warnf("Pipeline: Skipping record with missing data")
				continue
			}

			// Adapt to FilterRecord and apply standard filtering
			adapter := &addonFilterAdapter{record}
			if !excludeFilter(adapter) {
				filteredRecords = append(filteredRecords, record)
			}
		}

		log.Infof("Pipeline: Filtering completed - %d records passed filters", len(filteredRecords))

		// If no records passed filters, fall back to best unfiltered results using the centralized service
		if len(filteredRecords) == 0 && len(validatedRecords) > 0 {
			// Get user's PruneTopN setting for consistent behavior
			pruneTopN := 5 // Default fallback
			if v := userData.GetPruneTopN(); v != "" {
				if n, err := strconv.Atoi(v); err == nil && n > 0 {
					pruneTopN = n
				}
			} else if userConfig := userData.GetUserConfig(); userConfig != nil && userConfig.PruneTopN > 0 {
				pruneTopN = userConfig.PruneTopN
			}

			// Build adapters slice
			adapters := make([]services.FilterRecord, 0, len(validatedRecords))
			for _, r := range validatedRecords {
				adapters = append(adapters, &addonFilterAdapter{r})
			}

			// Pass userData to FallbackTop to respect excluded qualities
			// Use request-specific userData if available, otherwise fall back to defaultUserData
			var fallbackUserData interface{} = userData
			if userData == nil && add.defaultUserData != nil {
				fallbackUserData = add.defaultUserData
			}
			fb := fs.FallbackTop(adapters, contentType, contentID, pruneTopN, fallbackUserData)
			// Convert back to addon records
			for _, fr := range fb {
				if ada, ok := fr.(*addonFilterAdapter); ok {
					filteredRecords = append(filteredRecords, ada.r)
				}
			}
			log.Infof("Pipeline: Returning %d fallback results from unfiltered cache", len(filteredRecords))
		}
	}

	// For series requests enforce strict same-episode-only behavior:
	// - If any filtered record explicitly matches the requested SxxEyy, return
	//   only those (lower-quality variants of that same episode are allowed).
	// - If none match the requested episode, return no results (no cross-episode fallback).
	if contentType == "series" {
		_, season, episode, ok := utils.ParseContentID(contentID)
		if ok {
			sameEpisode := make([]*streamRecord, 0)
			for _, r := range filteredRecords {
				if r == nil || r.TitleInfo == nil {
					continue
				}
				if r.TitleInfo.FromSeason == season && r.TitleInfo.Episode == episode {
					sameEpisode = append(sameEpisode, r)
				}
			}

			if len(sameEpisode) > 0 {
				records = sameEpisode
			} else {
				// No same-episode torrents after filtering — do not return other episodes.
				records = []*streamRecord{}
			}
		} else {
			// No season/episode provided in contentID: keep filtered records
			records = filteredRecords
		}
	} else {
		records = filteredRecords
	}

	// Log filtering efficiency
	if isCachedRequest && contentType == "movie" {
		log.Infof("Pipeline: Using cached movie results as-is (already filtered/sorted/pruned) - %d records", len(records))
	} else {
		log.Infof("Pipeline: User filters reduced results from %d to %d records (%.1f%% reduction)",
			len(unfilteredRecords), len(records),
			float64(len(unfilteredRecords)-len(records))/float64(len(unfilteredRecords))*100)
	}

	// Apply user-selected sorting method (skip for cached movies - already sorted)
	if !isCachedRequest || contentType == "series" {
		// Use FilteringPipeline for consistent sorting across all sort methods
		// Create adapter using user config
		var adapter services.PipelineUserDataInterface
		if userData != nil && userData.GetUserConfig() != nil {
			adapter = &services.PipelineUserDataAdapter{Config: userData.GetUserConfig()}
		} else {
			// Fallback to default config adapter
			adapter = &services.PipelineUserDataAdapter{Config: cfgfile.DefaultUserConfig()}
		}
		pipeline := services.NewFilteringPipeline(adapter)

		// Convert streamRecord to FilterRecord adapters
		filterRecords := make([]services.FilterRecord, 0, len(records))
		for _, record := range records {
			filterRecords = append(filterRecords, &addonFilterAdapter{record})
		}

		// Apply sorting using FilteringPipeline (handles all sort methods: quality, size, seeders, resolution, date)
		sortedFilterRecords := pipeline.ApplyQualityScoringAndSorting(filterRecords, services.FilteringOptions{
			ContentType:  contentType,
			ContentID:    contentID,
			SortMethod:   "", // Use user config from pipeline
			LogFiltering: true,
		})

		// Convert back to streamRecord
		sortedRecords := make([]*streamRecord, 0, len(sortedFilterRecords))
		for _, fr := range sortedFilterRecords {
			if adapter, ok := fr.(*addonFilterAdapter); ok {
				sortedRecords = append(sortedRecords, adapter.r)
			}
		}

		records = sortedRecords
		sortMethod := userData.GetUserConfig().SortMethod
		if sortMethod == "" {
			sortMethod = "quality"
		}
		preferredResolution := pipeline.GetPreferredResolution()
		log.Infof("Pipeline: Sorting completed - %d records sorted by method: %s (preferred resolution: %dp)", len(records), sortMethod, preferredResolution)
	} else {
		log.Infof("Pipeline: Skipping sorting for cached movie (already sorted) - %d records", len(records))
	}

	// Get pruneTopN configuration from user settings
	pruneTopN := 5 // Default fallback
	userConfig := userData.GetUserConfig()
	if userConfig != nil && userConfig.PruneTopN > 0 {
		pruneTopN = userConfig.PruneTopN
	} else if v := userData.GetPruneTopN(); v != "" {
		if n, err := strconv.Atoi(v); err == nil && n > 0 {
			pruneTopN = n
		}
	}
	if userConfig != nil {
		log.Infof("Pipeline: Using pruneTopN=%d (from userConfig.PruneTopN=%d)", pruneTopN, userConfig.PruneTopN)
	} else {
		log.Infof("Pipeline: Using pruneTopN=%d (userConfig is nil)", pruneTopN)
	}

	// Skip pruning here - we'll prune after fetching InfoHash until we have pruneTopN records WITH InfoHash
	// This ensures we get the requested number of usable streams even if some InfoHash fetches fail
	if !isCachedRequest {
		// On-demand: filter → sort → fetch InfoHash until topN → prune → send → cache
		log.Infof("Pipeline: Skipping pruning (will prune after InfoHash fetch), %d records available", len(records))
	} else {
		// Cached: already pruned, send as-is
		log.Infof("Pipeline: Using cached results as-is (%d records, already pruned)", len(records))
	}

	maxStreamsForStremio := len(records)
	if !isCachedRequest && len(records) > pruneTopN {
		maxStreamsForStremio = pruneTopN // Will prune after InfoHash fetch
	}
	log.Infof("Pipeline: Will send up to %d streams to Stremio", maxStreamsForStremio)

	log.Infof("Pipeline: Processing %d filtered and sorted records (target: %d with InfoHash for storage, %d for Stremio response)", len(records), pruneTopN, maxStreamsForStremio)

	// Helper function to fetch InfoHash for a record
	fetchInfoHash := func(r *streamRecord, idx int) bool {
		if r == nil || r.Torrent == nil {
			return false
		}

		// Skip if already has InfoHash
		if r.Torrent.InfoHash != "" {
			return true
		}

		// Try cached InfoHash first (fast)
		if cachedInfoHash, err := add.database.GetInfoHash(r.Torrent.GID.ToString()); err == nil && cachedInfoHash != "" {
			r.Torrent.InfoHash = cachedInfoHash
			log.Debugf("Pipeline: Using cached InfoHash for torrent %d", idx+1)
			return true
		}

		// Fetch from Prowlarr
		if r.Prowlarr != nil {
			log.Debugf("Pipeline: Fetching InfoHash for torrent %d: %s", idx+1, r.Torrent.Title)
			enrichedTorrent, err := r.Prowlarr.FetchInfoHash(r.Torrent)
			if err == nil && enrichedTorrent.InfoHash != "" {
				r.Torrent.InfoHash = enrichedTorrent.InfoHash
				// Cache for future use
				add.database.SetInfoHash(r.Torrent.GID.ToString(), r.Torrent.InfoHash)
				log.Debugf("Pipeline: Fetched and cached InfoHash for torrent %d", idx+1)
				return true
			}
			log.Warnf("Pipeline: Failed to fetch InfoHash for torrent %d: %v", idx+1, err)
		}
		return false
	}

	// Fetch InfoHash from top to bottom until we have pruneTopN UNIQUE records with InfoHash
	// Try ALL records to maximize unique finds, especially when duplicates are common
	var recordsWithInfoHash []*streamRecord
	seenInfoHashes := make(map[string]bool) // Track seen InfoHashes to avoid duplicates
	duplicateCount := 0

	if !isCachedRequest {
		// On-demand: fetch InfoHash sequentially from top to bottom until we have pruneTopN unique records
		recordsWithInfoHash = make([]*streamRecord, 0, pruneTopN)

		log.Infof("Pipeline: Fetching InfoHash for sorted records (target: %d unique with InfoHash, %d total available)",
			pruneTopN, len(records))

		// Go through sorted records from top to bottom, fetch InfoHash, check for duplicates
		// Try ALL records to maximize unique finds, especially when duplicates are common
		// Stop early only if we've reached pruneTopN AND we have more records than pruneTopN (optimization)
		for i := 0; i < len(records); i++ {
			// If we've reached pruneTopN and have more records available, we can stop early
			if len(recordsWithInfoHash) >= pruneTopN && len(records) > pruneTopN {
				break
			}

			r := records[i]
			if r == nil || r.Torrent == nil {
				continue
			}

			// Check if already has InfoHash
			if r.Torrent.InfoHash != "" {
				infoHash := strings.ToLower(r.Torrent.InfoHash)
				// Check for duplicate before adding
				if !seenInfoHashes[infoHash] {
					seenInfoHashes[infoHash] = true
					recordsWithInfoHash = append(recordsWithInfoHash, r)
				} else {
					duplicateCount++
				}
				continue
			}

			// Fetch InfoHash
			if fetchInfoHash(r, i) {
				// Validate InfoHash was actually set before adding
				if r.Torrent.InfoHash != "" {
					infoHash := strings.ToLower(r.Torrent.InfoHash)
					// Check for duplicate before adding
					if !seenInfoHashes[infoHash] {
						seenInfoHashes[infoHash] = true
						recordsWithInfoHash = append(recordsWithInfoHash, r)
					} else {
						duplicateCount++
					}
				}
			}
		}

		if duplicateCount > 0 {
			log.Infof("Pipeline: InfoHash fetching completed - %d unique records have InfoHash (target was %d, %d duplicates skipped)",
				len(recordsWithInfoHash), pruneTopN, duplicateCount)
		} else {
			log.Infof("Pipeline: InfoHash fetching completed - %d records have InfoHash (target was %d)",
				len(recordsWithInfoHash), pruneTopN)
		}
	} else {
		// Cached: fetch InfoHash for all records (they're already pruned and sorted)
		// Still check for duplicates as cached records might have duplicates
		// When duplicates are found, keep the one with more seeders (same torrent, better data)
		recordsWithInfoHash = make([]*streamRecord, 0, len(records))
		cachedDuplicateCount := 0

		log.Infof("Pipeline: Fetching InfoHash for %d cached records (already pruned)", len(records))

		// Simple sequential fetch - go through sorted list, fetch InfoHash, check for duplicates
		// Only add records that actually have InfoHash and are unique
		// When duplicates are found, keep the one with more seeders (same torrent, better data)
		recordsWithoutInfoHash := 0
		infoHashToRecord := make(map[string]*streamRecord) // Track best record per InfoHash
		infoHashInconsistencies := make(map[string][]uint) // Track seeder counts per InfoHash for summary
		for i := 0; i < len(records); i++ {
			r := records[i]
			if r == nil || r.Torrent == nil {
				continue
			}

			// Check if already has InfoHash
			if r.Torrent.InfoHash != "" {
				infoHash := strings.ToLower(r.Torrent.InfoHash)
				// Check for duplicate before adding
				if existing, exists := infoHashToRecord[infoHash]; exists {
					cachedDuplicateCount++
					// Track seeder counts for summary
					infoHashInconsistencies[infoHash] = append(infoHashInconsistencies[infoHash], r.Torrent.Seeders)
					// Same InfoHash should mean same torrent - check for data inconsistencies
					if existing.Torrent.Seeders != r.Torrent.Seeders || existing.Torrent.Size != r.Torrent.Size {
						// Keep the one with more seeders (more recent/accurate data)
						if r.Torrent.Seeders > existing.Torrent.Seeders {
							infoHashToRecord[infoHash] = r
							// Replace in recordsWithInfoHash if it was already added
							for j, rec := range recordsWithInfoHash {
								if rec == existing {
									recordsWithInfoHash[j] = r
									break
								}
							}
						}
					}
					infoHashShort := infoHash
					if len(infoHash) > 8 {
						infoHashShort = infoHash[:8] + "..."
					}
					log.Debugf("Pipeline: Skipped duplicate record %d (InfoHash=%s): seeders=%d (keeping best: %d)",
						i+1, infoHashShort, r.Torrent.Seeders, infoHashToRecord[infoHash].Torrent.Seeders)
				} else {
					infoHashToRecord[infoHash] = r
					recordsWithInfoHash = append(recordsWithInfoHash, r)
					infoHashInconsistencies[infoHash] = []uint{r.Torrent.Seeders}
					infoHashShort := infoHash
					if len(infoHash) > 8 {
						infoHashShort = infoHash[:8] + "..."
					}
					log.Debugf("Pipeline: Added unique record %d: InfoHash=%s, size=%.2fGB, seeders=%d",
						i+1, infoHashShort, float64(r.Torrent.Size)/(1024*1024*1024), r.Torrent.Seeders)
				}
				continue
			}

			// Fetch InfoHash
			if fetchInfoHash(r, i) {
				// Validate InfoHash was actually set before adding
				if r.Torrent.InfoHash != "" {
					infoHash := strings.ToLower(r.Torrent.InfoHash)
					// Check for duplicate before adding
					if existing, exists := infoHashToRecord[infoHash]; exists {
						cachedDuplicateCount++
						// Track seeder counts for summary
						infoHashInconsistencies[infoHash] = append(infoHashInconsistencies[infoHash], r.Torrent.Seeders)
						// Same InfoHash should mean same torrent - check for data inconsistencies
						if existing.Torrent.Seeders != r.Torrent.Seeders || existing.Torrent.Size != r.Torrent.Size {
							// Keep the one with more seeders (more recent/accurate data)
							if r.Torrent.Seeders > existing.Torrent.Seeders {
								infoHashToRecord[infoHash] = r
								// Replace in recordsWithInfoHash if it was already added
								for j, rec := range recordsWithInfoHash {
									if rec == existing {
										recordsWithInfoHash[j] = r
										break
									}
								}
							}
						}
						infoHashShort := infoHash
						if len(infoHash) > 8 {
							infoHashShort = infoHash[:8] + "..."
						}
						log.Debugf("Pipeline: Skipped duplicate record %d (InfoHash=%s): seeders=%d (keeping best: %d)",
							i+1, infoHashShort, r.Torrent.Seeders, infoHashToRecord[infoHash].Torrent.Seeders)
					} else {
						infoHashToRecord[infoHash] = r
						recordsWithInfoHash = append(recordsWithInfoHash, r)
						infoHashInconsistencies[infoHash] = []uint{r.Torrent.Seeders}
						infoHashShort := infoHash
						if len(infoHash) > 8 {
							infoHashShort = infoHash[:8] + "..."
						}
						log.Debugf("Pipeline: Fetched and added unique record %d: InfoHash=%s, size=%.2fGB, seeders=%d",
							i+1, infoHashShort, float64(r.Torrent.Size)/(1024*1024*1024), r.Torrent.Seeders)
					}
				}
			} else {
				recordsWithoutInfoHash++
			}
		}

		// Log summary of inconsistencies (only once per InfoHash)
		for infoHash, seederCounts := range infoHashInconsistencies {
			if len(seederCounts) > 1 {
				// Find min/max seeders
				minSeeders := seederCounts[0]
				maxSeeders := seederCounts[0]
				for _, count := range seederCounts {
					if count < minSeeders {
						minSeeders = count
					}
					if count > maxSeeders {
						maxSeeders = count
					}
				}
				if minSeeders != maxSeeders {
					keptRecord := infoHashToRecord[infoHash]
					infoHashShort := infoHash
					if len(infoHash) > 8 {
						infoHashShort = infoHash[:8] + "..."
					}
					log.Warnf("Pipeline: InfoHash=%s found %d times with varying seeders (%d-%d), kept best: %d seeders, size=%.2fGB",
						infoHashShort, len(seederCounts), minSeeders, maxSeeders, keptRecord.Torrent.Seeders, float64(keptRecord.Torrent.Size)/(1024*1024*1024))
				}
			}
		}

		if cachedDuplicateCount > 0 {
			log.Infof("Pipeline: InfoHash fetching completed - %d unique records have InfoHash (%d duplicates skipped by InfoHash, %d without InfoHash)",
				len(recordsWithInfoHash), cachedDuplicateCount, recordsWithoutInfoHash)
		} else if recordsWithoutInfoHash > 0 {
			log.Infof("Pipeline: InfoHash fetching completed - %d records have InfoHash (%d without InfoHash)",
				len(recordsWithInfoHash), recordsWithoutInfoHash)
		} else {
			log.Infof("Pipeline: InfoHash fetching completed - %d records have InfoHash", len(recordsWithInfoHash))
		}
	}

	// Final validation: Filter to only records that actually have InfoHash before storing
	// This ensures we follow the correct pipeline: filter → sort → check for infohash → store until topN
	validatedRecordsWithInfoHash := make([]*streamRecord, 0, len(recordsWithInfoHash))
	for _, r := range recordsWithInfoHash {
		if r != nil && r.Torrent != nil && r.Torrent.InfoHash != "" {
			validatedRecordsWithInfoHash = append(validatedRecordsWithInfoHash, r)
		}
	}

	if len(validatedRecordsWithInfoHash) < len(recordsWithInfoHash) {
		log.Warnf("Pipeline: Filtered out %d records without InfoHash (had %d, now %d valid)",
			len(recordsWithInfoHash)-len(validatedRecordsWithInfoHash), len(recordsWithInfoHash), len(validatedRecordsWithInfoHash))
	}

	// Use validated records with InfoHash for storage and Stremio response
	recordsToStore := validatedRecordsWithInfoHash
	maxStreamsForStremio = len(validatedRecordsWithInfoHash) // Update to actual count

	// Build results for Stremio response from validatedRecordsWithInfoHash (only records with InfoHash)
	results := make([]StreamItem, 0, maxStreamsForStremio)
	for i, r := range validatedRecordsWithInfoHash {
		// Skip records with missing essential data
		if r == nil || r.Torrent == nil || r.TitleInfo == nil {
			log.Debugf("Pipeline: Skipping torrent %d - missing essential data", i+1)
			continue
		}

		// Skip torrents without InfoHash
		if r.Torrent.InfoHash == "" {
			log.Debugf("Pipeline: Skipping torrent %d - no InfoHash available", i+1)
			continue
		}

		var streamItem StreamItem

		// Use native Stremio torrent streaming
		indexerName := "Prowlarr"
		if r.Torrent.IndexerName != "" {
			indexerName = r.Torrent.IndexerName
		} else if r.Indexer != nil {
			indexerName = r.Indexer.Name
		}

		// Sanitize file name sent to Stremio: remove trailing .torrent if present
		sanitizedFileName := r.Torrent.FileName
		if strings.HasSuffix(strings.ToLower(sanitizedFileName), ".torrent") {
			sanitizedFileName = strings.TrimSuffix(sanitizedFileName, ".torrent")
		}

		// Get preferred resolution from user config
		preferredResolution := 1080 // Default
		if v := userData.GetPreferredResolution(); v != "" {
			if n, err := strconv.Atoi(v); err == nil && n > 0 {
				preferredResolution = n
			}
		}

		// Calculate quality score for this stream
		var qualityScore float64
		if contentType == "series" {
			_, season, episode, ok := utils.ParseContentID(contentID)
			if ok {
				qualityScore = utils.CalculateSeriesQualityScore(r, season, episode, preferredResolution)
			} else {
				qualityScore = utils.CalculateQualityScore(r, preferredResolution)
			}
		} else {
			qualityScore = utils.CalculateQualityScore(r, preferredResolution)
		}

		// Create enhanced behavior hints with comprehensive metadata
		behaviorHints := &StreamBehaviorHints{
			VideoSize: uint64(r.Torrent.Size),
			FileName:  sanitizedFileName,
			// StreamX branding
			AddonName:    add.GetName(),
			AddonVersion: add.GetVersion(),
			// Enhanced metadata
			Quality:      r.TitleInfo.Quality,
			Resolution:   utils.FormatResolution(r.TitleInfo.Resolution),
			Codec:        r.TitleInfo.Codec,
			Audio:        r.TitleInfo.Audio,
			Container:    r.TitleInfo.Container,
			Languages:    r.Torrent.Languages,
			Subtitles:    r.Torrent.Subs,
			Seeders:      r.Torrent.Seeders,
			Peers:        r.Torrent.Peers,
			FileCount:    r.Torrent.Files,
			IndexerName:  indexerName,
			IndexerID:    r.Torrent.IndexerId,
			Year:         r.Torrent.Year,
			IMDBID:       r.Torrent.Imdb,
			TMDBID:       r.Torrent.TMDb,
			TVDBID:       r.Torrent.TVDBId,
			Is3D:         r.TitleInfo.ThreeD,
			QualityScore: qualityScore,
		}

		// Add series-specific information
		if contentType == "series" {
			behaviorHints.Season = r.TitleInfo.FromSeason
			behaviorHints.Episode = r.TitleInfo.Episode
			// Try to extract episode title from torrent title if available
			if r.Torrent.Title != "" {
				behaviorHints.EpisodeTitle = utils.ExtractEpisodeTitle(r.Torrent.Title, r.TitleInfo)
			}
		}

		// Create clean, simple name for Stremio display with StreamX branding, resolution, quality and seeders
		var cleanName string
		resolution := utils.FormatResolution(r.TitleInfo.Resolution)
		quality := strings.ToUpper(r.TitleInfo.Quality)

		// Build the second line with resolution, quality and seeders
		var secondLineParts []string
		if resolution != "" {
			secondLineParts = append(secondLineParts, resolution)
		}
		if quality != "" {
			secondLineParts = append(secondLineParts, quality)
		}
		if r.Torrent.Seeders > 0 {
			secondLineParts = append(secondLineParts, fmt.Sprintf("👥%d", r.Torrent.Seeders))
		}

		secondLine := strings.Join(secondLineParts, " • ")

		if contentType == "series" && behaviorHints.Season > 0 && behaviorHints.Episode > 0 {
			// For series: "▲ StreamX ▼\n4K • WEB-DL • 👥240"
			cleanName = fmt.Sprintf("▲ StreamX ▼\n%s", secondLine)
		} else {
			// For movies: "▲ StreamX ▼\n4K • WEB-DL • 👥240"
			cleanName = fmt.Sprintf("▲ StreamX ▼\n%s", secondLine)
		}

		// Create detailed title with quality information (multiline for better readability)
		enhancedTitle := utils.FormatDetailedStreamTitleMultiline(
			r.TitleInfo,
			uint64(r.Torrent.Size),
			r.Torrent.Seeders,
			r.Torrent.Peers,
			indexerName,
			r.Torrent.Languages,
			r.Torrent.Subs,
		)

		// Create detailed title with title at top, then quality details
		var detailedTitle string
		if contentType == "series" && behaviorHints.Season > 0 && behaviorHints.Episode > 0 {
			// For series: "Show Name S01E01\n[quality details]"
			detailedTitle = fmt.Sprintf("%s S%02dE%02d\n%s", r.TitleInfo.Title, behaviorHints.Season, behaviorHints.Episode, enhancedTitle)
		} else {
			// For movies: "Movie Name (Year)\n[quality details]"
			if r.TitleInfo.Year > 0 {
				detailedTitle = fmt.Sprintf("%s (%d)\n%s", r.TitleInfo.Title, r.TitleInfo.Year, enhancedTitle)
			} else {
				detailedTitle = fmt.Sprintf("%s\n%s", r.TitleInfo.Title, enhancedTitle)
			}
		}

		// Log InfoHash status before creating stream
		if r.Torrent.InfoHash == "" {
			log.Warnf("Pipeline: Stream %d missing InfoHash! GID=%s, MagnetUri present=%v", i+1, r.Torrent.GID, r.Torrent.MagnetUri != "")
		} else {
			log.Debugf("Pipeline: Stream %d has InfoHash: %s", i+1, r.Torrent.InfoHash[:16]+"...")
		}

		// Set FileIndex based on torrent file information
		// Only set FileIndex when we have reliable information:
		// - Single-file torrents (Files == 1): use index 0
		// - Multi-file torrents with known video file: use VideoFileIndex
		// - Unknown (Files == 0) or multi-file without video file info: omit FileIndex
		streamItem = StreamItem{
			Name:          cleanName,
			Title:         detailedTitle,
			InfoHash:      r.Torrent.InfoHash,
			BehaviorHints: behaviorHints,
		}
		// Set FileIndex only when we have reliable information
		// IMPORTANT: Never set FileIndex to -1 or invalid values - Stremio will error
		// FileIndex is *uint8, so we can distinguish unset (nil) from set to 0
		if r.Torrent.Files == 1 {
			// Confirmed single-file torrent - always use index 0
			fileIdx := uint8(0)
			streamItem.FileIndex = &fileIdx
		} else if r.Torrent.Files > 1 {
			// Multi-file torrent - only set FileIndex if we have a valid video file index
			// VideoFileIndex must be >= 0 and < 256 (uint8 max)
			if r.Torrent.VideoFileIndex >= 0 && r.Torrent.VideoFileIndex < 256 {
				fileIdx := uint8(r.Torrent.VideoFileIndex)
				streamItem.FileIndex = &fileIdx
				log.Debugf("Pipeline: Set FileIndex=%d for multi-file torrent (Files=%d, VideoFileIndex=%d)",
					*streamItem.FileIndex, r.Torrent.Files, r.Torrent.VideoFileIndex)
			} else {
				// Don't set FileIndex (leave as nil) - let Stremio auto-detect
				if r.Torrent.VideoFileIndex < 0 {
					log.Debugf("Pipeline: Omitting FileIndex for multi-file torrent (Files=%d, VideoFileIndex=%d unknown)",
						r.Torrent.Files, r.Torrent.VideoFileIndex)
				} else {
					log.Warnf("Pipeline: VideoFileIndex=%d out of range (0-255), omitting FileIndex for multi-file torrent (Files=%d)",
						r.Torrent.VideoFileIndex, r.Torrent.Files)
				}
			}
		} else {
			// Files == 0 (unknown) - don't set FileIndex (leave as nil)
			log.Debugf("Pipeline: Omitting FileIndex - torrent file count unknown (Files=%d)", r.Torrent.Files)
		}

		log.Infof("Pipeline: Created stream %d - %s [%s] %s",
			i+1, r.TitleInfo.Title, utils.FormatResolution(r.TitleInfo.Resolution), utils.BytesConvert(uint64(r.Torrent.Size)))

		// Log whether this returned stream is an exact SxxEyy match (helps debugging)
		requestedSeason := 0
		requestedEpisode := 0
		if contentType == "series" {
			_, requestedSeason, requestedEpisode, _ = utils.ParseContentID(contentID)
		}
		exactEpisode := false
		if contentType == "series" && requestedSeason > 0 && requestedEpisode > 0 && behaviorHints.Season == requestedSeason && behaviorHints.Episode == requestedEpisode {
			exactEpisode = true
		}
		log.Infof("Pipeline: Stream %d exact_episode=%v requested=S%02dE%02d actual=S%02dE%02d title=%s seeders=%v",
			i+1, exactEpisode, requestedSeason, requestedEpisode, behaviorHints.Season, behaviorHints.Episode, r.TitleInfo.Title, r.Torrent.Seeders)
		results = append(results, streamItem)
	}

	// Provide helpful feedback based on result count
	if len(results) == 0 {
		log.Warnf("Pipeline: No streams found - check indexer availability and timeout settings (%ds)", timeoutSeconds)
	} else if len(results) < 3 {
		log.Warnf("Pipeline: Only %d streams found - if timeout occurred, consider increasing timeout from %ds or removing slow indexers",
			len(results), timeoutSeconds)
	} else {
		log.Infof("Pipeline: Final result - returning %d streams to Stremio", len(results))
	}

	// PHASE 3: Cache records with InfoHash asynchronously (don't block response)
	// Skip caching if this is a cached request - data was already persisted by PersistResults in canonical format
	// cacheStreamRecords uses wrapped format which would overwrite the canonical data with fewer records
	if len(recordsToStore) > 0 && !isCachedRequest {
		go func() {
			defer func() {
				if r := recover(); r != nil {
					log.Errorf("Pipeline: Panic in async cache storage: %v", r)
				}
			}()

			log.Infof("Pipeline: Storing %d records with InfoHash (target was %d, reduced from %d filtered)", len(recordsToStore), pruneTopN, len(records))
			// Note: Records are already validated above before filtering, so cacheStreamRecords receives validated records
			// This ensures cached records are validated (same as precaching/cache_request services)
			add.cacheStreamRecords(cacheKey, recordsToStore)

			// For series: Also trigger full series pre-cache in background for future requests
			if contentType == "series" && add.traktService != nil {
				seriesIMDB, _, _, _ := utils.ParseContentID(contentID)
				if seriesIMDB != "" {
					// Get series title from metadata
					seriesTitle := ""
					if len(recordsToStore) > 0 && recordsToStore[0].MetaInfo != nil {
						seriesTitle = recordsToStore[0].MetaInfo.Name
					}
					if seriesTitle != "" {
						log.Infof("Pipeline: Triggering background full series cache for %s (%s)", seriesTitle, seriesIMDB)
						add.traktService.PreCacheEntireSeries(seriesIMDB, seriesTitle)
					}
				}
			}

			log.Debugf("Pipeline: Async cache storage completed")
		}()
	}

	// Auto-download removed - users can now manually download torrents via the dashboard UI

	c.Response().Header.Add("Cache-control", "max-age=1800, public, stale-while-revalidate=604800, stale-if-error=604800")
	return c.JSON(GetStreamsResponse{
		Streams: results,
	})
}

// groupByResolution groups torrents by resolution and takes the top N from each group

// downloadBestTorrent sends the best torrent to Transmission for downloading and seeding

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
	// Seed user data with YAML defaults (if available) so omitted fields inherit those values
	if add != nil && add.defaultUserData != nil && add.defaultUserData.GetUserConfig() != nil {
		userData.userConfig = add.defaultUserData.GetUserConfig().Clone()
	} else {
		userData.userConfig = cfgfile.DefaultUserConfig()
	}

	err = json.Unmarshal([]byte(userDataJson), userData)
	if err != nil {
		log.Errorf("Failed JSON unmarshal userdata %s: %v", userDataJson, err)
		return nil, errors.New("invalid userData")
	}

	// Apply defaults for any missing values
	userConfig := userData.GetUserConfig()
	userConfig.ApplyDefaults()

	log.Infof("Parsed user data: ProwlarrURL=%s, ProwlarrAPIKey=%s",
		userConfig.ProwlarrURL,
		userConfig.ProwlarrAPIKey)

	// Determine final configuration (environment variables + UI overrides)
	finalProwlarrURL := userConfig.ProwlarrURL
	finalProwlarrAPIKey := userConfig.ProwlarrAPIKey
	// If UI values are empty, use environment variables
	if finalProwlarrURL == "" && add.prowlarrURL != "" {
		finalProwlarrURL = add.prowlarrURL
	}
	if finalProwlarrAPIKey == "" && add.prowlarrAPIKey != "" {
		finalProwlarrAPIKey = add.prowlarrAPIKey
	}

	// Validate Prowlarr configuration consistency
	// If user provides URL or API key in UI, both must be provided (or use env for missing one)
	if (userConfig.ProwlarrURL != "" && userConfig.ProwlarrAPIKey == "") ||
		(userConfig.ProwlarrURL == "" && userConfig.ProwlarrAPIKey != "") {
		// Check if we can fill the missing value from environment
		if userConfig.ProwlarrURL != "" && add.prowlarrAPIKey != "" {
			log.Infof("Using UI Prowlarr URL with environment API key")
		} else if userConfig.ProwlarrAPIKey != "" && add.prowlarrURL != "" {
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

// getCacheKey generates a unique cache key for content

// Cache warming methods

// startCacheCleanup starts periodic cache cleanup service

func (add *Addon) GetSeriesService() *services.SeriesService { return add.seriesService }
