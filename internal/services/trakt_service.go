package services

import (
	"encoding/json"
	"fmt"
	"net/http"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/gofiber/fiber/v2"
	"gitlab.com/dx616b/streamx/internal/cinemeta"
	"gitlab.com/dx616b/streamx/internal/database"
	log "gitlab.com/dx616b/streamx/internal/logging"
	appmodel "gitlab.com/dx616b/streamx/internal/model"
	"gitlab.com/dx616b/streamx/internal/prowlarr"
	"gitlab.com/dx616b/streamx/internal/titleparser"
	"gitlab.com/dx616b/streamx/internal/trakt"
	"gitlab.com/dx616b/streamx/internal/utils"
)

// (local IMDB normalizer removed; use utils.NormalizeIMDBID inline where needed)

// TraktService handles all Trakt-related functionality
type TraktService struct {
	traktClient              *trakt.Trakt
	traktCache               *database.TraktCache
	database                 *database.Database
	prowlarrClient           *prowlarr.Prowlarr
	cacheOptimizationService *CacheOptimizationService
	seriesService            *SeriesService
	episodeDiscoveryService  *EpisodeDiscoveryService
	cinemetaClient           *cinemeta.CineMeta
	backgroundOnce           sync.Once
	backgroundStopFn         func()
	precacheMutex            sync.Mutex
	precacheRunning          bool
	precacheStartTime        time.Time
	workerPool               *utils.WorkerPool
	userData                 UserDataInterface
	filteringService         *FilteringService
	moviePipeline            *MovieFilteringPipeline
	seriesPipeline           *SeriesFilteringPipeline
	torrentService           *TorrentService
}

type TraktSearchItem struct {
	Type          string   `json:"type"`
	Title         string   `json:"title"`
	Year          int      `json:"year,omitempty"`
	IMDBID        string   `json:"imdb_id,omitempty"`
	TraktID       int      `json:"trakt_id,omitempty"`
	TMDBID        int      `json:"tmdb_id,omitempty"`
	TVDBID        int      `json:"tvdb_id,omitempty"`
	Slug          string   `json:"slug,omitempty"`
	Overview      string   `json:"overview,omitempty"`
	Language      string   `json:"language,omitempty"`
	Languages     []string `json:"languages,omitempty"`
	Runtime       int      `json:"runtime,omitempty"`
	Genres        []string `json:"genres,omitempty"`
	Rating        float64  `json:"rating,omitempty"`
	Certification string   `json:"certification,omitempty"`
	Network       string   `json:"network,omitempty"`
	Status        string   `json:"status,omitempty"`
	FirstAired    string   `json:"first_aired,omitempty"`
	Released      string   `json:"released,omitempty"`
	Poster        string   `json:"poster,omitempty"`
	Fanart        string   `json:"fanart,omitempty"`
	Country       string   `json:"country,omitempty"`
	HasCache      bool     `json:"has_cache"`
	CacheStatus   string   `json:"cache_status,omitempty"`
	CacheKey      string   `json:"cache_key,omitempty"`
}

type TraktSearchResponse struct {
	Query     string            `json:"query"`
	Type      string            `json:"type"`
	Page      int               `json:"page"`
	Limit     int               `json:"limit"`
	PageCount int               `json:"page_count"`
	ItemCount int               `json:"item_count"`
	Items     []TraktSearchItem `json:"items"`
}

// HandleTraktSearch executes a unified search that handles both text search and filtered discovery
func (ts *TraktService) HandleTraktSearch(c *fiber.Ctx) error {
	query := strings.TrimSpace(c.Query("q"))
	log.Infof("TraktService.HandleTraktSearch: query=%s, path=%s", query, c.Path())
	if !ts.IsConfigured() || ts.traktClient == nil {
		return c.Status(fiber.StatusServiceUnavailable).JSON(fiber.Map{
			"error": "Trakt is not configured",
		})
	}
	years := strings.TrimSpace(c.Query("years"))
	genres := strings.TrimSpace(c.Query("genres"))
	languages := strings.TrimSpace(c.Query("languages"))
	ratings := strings.TrimSpace(c.Query("ratings"))

	// If no query and no filters, use popular content
	if query == "" && years == "" && genres == "" && languages == "" && ratings == "" {
		limit := c.QueryInt("limit", 50)
		if limit > 312 {
			limit = 312
		}
		return ts.HandleTraktPopular(c)
	}

	// If no query but has filters, use filtered popular content
	if query == "" {
		limit := c.QueryInt("limit", 50)
		if limit > 312 {
			limit = 312
		}
		return ts.HandleTraktPopular(c)
	}

	// If query is provided, use search API (with optional filters)
	normalizedQuery := strings.ToLower(query)
	rawTokens := strings.Fields(normalizedQuery)
	var filteredTokens []string
	for _, tok := range rawTokens {
		tok = strings.TrimSpace(tok)
		if len(tok) == 0 {
			continue
		}
		filteredTokens = append(filteredTokens, tok)
	}

	matchesQuery := func(title, slug string, year int) bool {
		titleLower := strings.ToLower(title)
		slugLower := strings.ToLower(slug)

		// If no tokens, do simple substring matching
		if len(filteredTokens) == 0 {
			if normalizedQuery == "" {
				return true
			}
			return strings.Contains(titleLower, normalizedQuery) || strings.Contains(slugLower, normalizedQuery)
		}

		// More flexible matching: count how many tokens match
		matchedTokens := 0
		totalRelevantTokens := 0

		for _, token := range filteredTokens {
			// Skip very short tokens (<2 chars) as they're usually not meaningful
			if len(token) < 2 {
				continue
			}

			totalRelevantTokens++

			// Handle year tokens strictly (exact match required)
			if len(token) == 4 && token[0] >= '0' && token[0] <= '9' {
				// Year matching requires exact match (strict year filtering)
				if year != 0 {
					queryYear, err := strconv.Atoi(token)
					if err == nil && year == queryYear {
						matchedTokens++
						continue
					}
				}
				// If no year specified, don't penalize for year tokens
				continue
			}

			// Check if token appears in title or slug
			if strings.Contains(titleLower, token) || strings.Contains(slugLower, token) {
				matchedTokens++
			}
		}

		// Require at least 50% of relevant tokens to match, or at least 1 token if only 1-2 tokens total
		if totalRelevantTokens == 0 {
			return true
		}

		threshold := totalRelevantTokens / 2
		if threshold == 0 {
			threshold = 1
		}

		return matchedTokens >= threshold
	}

	// Optional filters: type=movie|series|all (default all)
	filterType := strings.TrimSpace(c.Query("type"))
	var searchTypes []string
	switch filterType {
	case "movie", "movies":
		searchTypes = []string{"movie"}
	case "series", "show", "shows":
		searchTypes = []string{"show"}
	case "":
		searchTypes = []string{"movie"}
	default:
		return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{
			"error": "invalid type filter; use movie or series",
		})
	}

	limit := c.QueryInt("limit", c.QueryInt("pageSize", 50))
	if limit <= 0 {
		limit = 50
	}
	page := c.QueryInt("page", 1)
	if page <= 0 {
		page = 1
	}
	mode := strings.TrimSpace(c.Query("mode"))
	var extended string
	if mode == "compact" {
		extended = "metadata"
	} else {
		extended = "full"
	}

	// Option to disable client-side filtering for better results
	strictFiltering := c.QueryBool("strict", false)

	// Parse additional filtering parameters (already declared at function start)
	// years, genres, languages, ratings are already available from function start

	// Validate filter parameters to prevent API errors
	if years != "" && !isValidYearRange(years) {
		return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{
			"error": "invalid years filter format; use YYYY-YYYY or YYYY",
		})
	}
	if ratings != "" && !isValidRatingRange(ratings) {
		return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{
			"error": "invalid ratings filter format; use X.X-Y.Y or X.X",
		})
	}

	log.Debugf("Trakt Service: Received filter parameters - years: '%s', genres: '%s', languages: '%s', ratings: '%s'", years, genres, languages, ratings)

	// Generate cache key for this search query
	cacheKey := fmt.Sprintf("trakt_search_%s_%s_%s_%s_%s_%s_%d_%d",
		query, filterType, years, genres, languages, ratings, page, limit)

	// Check database cache first (24-hour cache duration for search results)
	if ts.database != nil {
		cachedData, createdAt, err := ts.database.GetMetadataWithTimestamp(cacheKey)
		if err == nil && cachedData != nil {
			// Check if cache is fresh (24 hours)
			cacheAge := time.Since(createdAt)
			if cacheAge < 24*time.Hour {
				log.Infof("Trakt Service: Using cached search results for '%s' (cached %v ago)", query, cacheAge)
				// Return cached response directly
				return c.Type("json").Send(cachedData)
			} else {
				log.Debugf("Trakt Service: Cached search results for '%s' are stale (%v old), fetching fresh data", query, cacheAge)
			}
		}
	}

	// Cache miss or stale - fetch from Trakt API
	log.Debugf("Trakt Service: Fetching fresh search results from API for '%s'", query)
	results, err := ts.traktClient.Search(query, searchTypes, limit, page, extended, years, genres, languages, ratings)
	if err != nil {
		log.Errorf("Trakt Service: search failed for '%s': %v", query, err)
		return c.Status(fiber.StatusBadGateway).JSON(fiber.Map{
			"error": fmt.Sprintf("Trakt search failed: %v", err),
		})
	}

	log.Debugf("Trakt Service: Got %d raw results for query '%s' (strict=%v)", len(results), query, strictFiltering)

	// Debug: Log first few results to understand the data
	for i, res := range results {
		if i >= 3 { // Only log first 3 to avoid spam
			break
		}
		if res.Show != nil {
			log.Debugf("Trakt Service: Raw result %d - Show: %s (%s) Year: %d", i, res.Show.Title, res.Show.IDs.IMDB, res.Show.Year)
		} else if res.Movie != nil {
			log.Debugf("Trakt Service: Raw result %d - Movie: %s (%s) Year: %d", i, res.Movie.Title, res.Movie.IDs.IMDB, res.Movie.Year)
		}
	}

	items := make([]TraktSearchItem, 0, len(results))
	seenItems := make(map[string]bool) // Track seen items by IMDB ID + Title combination

	for _, res := range results {
		item := TraktSearchItem{Type: res.Type}
		if res.Movie != nil {
			item.Title = res.Movie.Title
			item.Year = res.Movie.Year
			item.IMDBID = res.Movie.IDs.IMDB
			item.TraktID = res.Movie.IDs.Trakt
			item.TMDBID = res.Movie.IDs.TMDB
			item.Slug = res.Movie.IDs.Slug
			// Only apply client-side filtering if strict mode is enabled
			if strictFiltering && !matchesQuery(item.Title, item.Slug, item.Year) {
				continue
			}
			item.Overview = res.Movie.Overview
			item.Language = res.Movie.Language
			item.Runtime = res.Movie.Runtime
			item.Genres = append([]string(nil), res.Movie.Genres...)
			item.Released = res.Movie.Released
		} else if res.Show != nil {
			item.Type = "series"
			item.Title = res.Show.Title
			item.Year = res.Show.Year
			item.IMDBID = res.Show.IDs.IMDB
			item.TraktID = res.Show.IDs.Trakt
			item.TMDBID = res.Show.IDs.TMDB
			item.TVDBID = res.Show.IDs.TVDB
			item.Slug = res.Show.IDs.Slug
			// Only apply client-side filtering if strict mode is enabled
			if strictFiltering && !matchesQuery(item.Title, item.Slug, item.Year) {
				continue
			}
			item.Overview = res.Show.Overview
			item.Language = res.Show.Language
			item.Runtime = res.Show.Runtime
			item.Genres = append([]string(nil), res.Show.Genres...)
			item.FirstAired = res.Show.FirstAired
		}

		// Enrich metadata when extended info is provided
		if res.Show != nil {
			if res.Show.Overview != "" {
				item.Overview = res.Show.Overview
			}
			if res.Show.FirstAired != "" {
				item.FirstAired = res.Show.FirstAired
			}
			if res.Show.Network != "" {
				item.Network = res.Show.Network
			}
			if len(res.Show.Genres) > 0 {
				item.Genres = append([]string(nil), res.Show.Genres...)
			}
			if res.Show.Status != "" {
				item.Status = res.Show.Status
			}
			if res.Show.Country != "" {
				item.Country = res.Show.Country
			}
			if res.Show.Language != "" {
				item.Language = res.Show.Language
			}
			if res.Show.Runtime > 0 {
				item.Runtime = res.Show.Runtime
			}
			if res.Show.Certification != "" {
				item.Certification = res.Show.Certification
			}
			if res.Show.Images != nil {
				if posterURL := extractImageURL(res.Show.Images.Poster); posterURL != "" {
					item.Poster = posterURL
				}
				if fanartURL := extractImageURL(res.Show.Images.Fanart); fanartURL != "" {
					item.Fanart = fanartURL
				}
			}
		} else if res.Movie != nil {
			if res.Movie.Overview != "" {
				item.Overview = res.Movie.Overview
			}
			if res.Movie.Released != "" {
				item.Released = res.Movie.Released
			}
			if len(res.Movie.Genres) > 0 {
				item.Genres = append([]string(nil), res.Movie.Genres...)
			}
			if res.Movie.Runtime > 0 {
				item.Runtime = res.Movie.Runtime
			}
			if res.Movie.Language != "" {
				item.Language = res.Movie.Language
			}
			if res.Movie.Country != "" {
				item.Country = res.Movie.Country
			}
			if res.Movie.Certification != "" {
				item.Certification = res.Movie.Certification
			}
			if res.Movie.Images != nil {
				if posterURL := extractImageURL(res.Movie.Images.Poster); posterURL != "" {
					item.Poster = posterURL
				}
				if fanartURL := extractImageURL(res.Movie.Images.Fanart); fanartURL != "" {
					item.Fanart = fanartURL
				}
			}
		}

		if item.Title == "" {
			continue
		}

		// determine cache status - only if IMDB ID is valid
		if item.IMDBID != "" && ts.database != nil {
			// Try to normalize the IMDB ID first
			normalizedID, err := utils.NormalizeIMDBID(item.IMDBID)
			if err == nil && normalizedID != "" {
				cacheKey := ""
				if item.Type == "series" {
					cacheKey = fmt.Sprintf("series_%s", normalizedID)
				} else {
					cacheKey = fmt.Sprintf("movie_%s", normalizedID)
				}
				item.HasCache = ts.database.HasTorrentResults(cacheKey)
				log.Debugf("Trakt Service: Cache check for %s (key: %s) = %v", item.Title, cacheKey, item.HasCache)
				if item.HasCache {
					// For series, set simple cache status
					if item.Type == "series" {
						item.CacheStatus = "episodes cached"
					} else {
						// For movies, simple cached status
						item.CacheStatus = "cached"
					}
				}
			} else {
				// Invalid IMDB ID - skip cache check but still return the item
				item.HasCache = false
				log.Debugf("Trakt Service: Skipping cache check for %s - invalid/normalizable IMDB ID: %s", item.Title, item.IMDBID)
			}
		}

		// Create unique key for deduplication
		itemKey := fmt.Sprintf("%s_%s_%d", item.IMDBID, item.Title, item.Year)
		if !seenItems[itemKey] {
			seenItems[itemKey] = true
			if limit == 0 || len(items) < limit {
				items = append(items, item)
			}
		} else {
			log.Debugf("Trakt Service: Skipping duplicate item: %s (%s)", item.Title, item.IMDBID)
		}

		if limit > 0 && len(items) >= limit {
			break
		}
	}

	log.Debugf("Trakt Service: Returning %d deduplicated results for query '%s'", len(items), query)

	response := TraktSearchResponse{
		Query:     query,
		Type:      filterType,
		Page:      page,
		Limit:     limit,
		ItemCount: len(items),
		Items:     items,
	}

	// Store response in database cache for future requests
	if ts.database != nil {
		responseData, err := json.Marshal(response)
		if err == nil {
			if err := ts.database.SetMetadata(cacheKey, "trakt_search", responseData); err != nil {
				log.Warnf("Trakt Service: Failed to cache search results: %v", err)
			} else {
				log.Infof("Trakt Service: Cached search results for '%s' (%d items)", query, len(items))
			}
		}
	}

	return c.JSON(response)
}

// NewTraktService creates a new Trakt service instance
func NewTraktService(traktClient *trakt.Trakt, traktCache *database.TraktCache, database *database.Database, prowlarrClient *prowlarr.Prowlarr, cacheOptimizationService *CacheOptimizationService, cinemetaClient *cinemeta.CineMeta) *TraktService {
	// Create worker pool for background tasks (5 workers, 100 job queue)
	workerPool := utils.NewWorkerPool(5, 100)
	workerPool.Start()

	return &TraktService{
		traktClient:              traktClient,
		traktCache:               traktCache,
		database:                 database,
		prowlarrClient:           prowlarrClient,
		cacheOptimizationService: cacheOptimizationService,
		seriesService:            NewSeriesService(), // Will be updated with episode discovery services
		cinemetaClient:           cinemetaClient,
		workerPool:               workerPool,
		filteringService:         GetFilteringService(),
		moviePipeline:            nil, // Will be set when user data is available
		seriesPipeline:           nil, // Will be set when user data is available
		torrentService:           nil, // Will be set via SetTorrentService
	}
}

func (ts *TraktService) SetEpisodeDiscoveryService(eds *EpisodeDiscoveryService) {
	if ts != nil {
		ts.episodeDiscoveryService = eds
	}
}

// SetTorrentService sets the torrent service for persistence operations
func (ts *TraktService) SetTorrentService(torrentService *TorrentService) {
	ts.torrentService = torrentService
}

// SetUserData sets the user configuration for filtering
func (ts *TraktService) SetUserData(ud UserDataInterface) {
	setServiceUserData(ts, ud)
}

// setUserDataInternal is the internal implementation (implements userDataSetter interface)
func (ts *TraktService) setUserDataInternal(ud UserDataInterface) {
	ts.userData = ud
	// Create separate pipelines for movies and series
	if ud != nil {
		// Convert UserDataInterface to PipelineUserDataInterface
		var pipelineUserData PipelineUserDataInterface
		if adapter, ok := ud.(*PipelineUserDataAdapter); ok {
			pipelineUserData = adapter
		} else {
			// Create a wrapper adapter
			pipelineUserData = &UserDataToPipelineAdapter{ud}
		}
		// Create movie and series pipelines
		ts.moviePipeline = NewMovieFilteringPipeline(pipelineUserData)
		ts.seriesPipeline = NewSeriesFilteringPipeline(pipelineUserData)
	} else {
		ts.moviePipeline = nil
		ts.seriesPipeline = nil
	}
}

func (ts *TraktService) SetTraktClient(client *trakt.Trakt) {
	if ts == nil || client == nil {
		return
	}
	ts.traktClient = client
}

func (ts *TraktService) SetTraktCache(cache *database.TraktCache) {
	if ts == nil || cache == nil {
		return
	}
	ts.traktCache = cache
}

func (ts *TraktService) StopBackgroundTasks() {
	// Background tasks are managed by StopNightlyPreCaching
	// This method is kept for future extensibility
	ts.StopNightlyPreCaching()
}

func (ts *TraktService) StartBackgroundTasks() {
	// Background tasks are managed by StartNightlyPreCaching
	// This method is kept for future extensibility
	ts.StartNightlyPreCaching()
}

// SetProwlarrClient updates the Prowlarr client used by the TraktService
func (ts *TraktService) SetProwlarrClient(p *prowlarr.Prowlarr) {
	ts.prowlarrClient = p
}

// IsConfigured returns true if the underlying Trakt client has an API key
func (ts *TraktService) IsConfigured() bool {
	if ts == nil || ts.traktClient == nil {
		return false
	}
	return ts.traktClient.IsConfigured()
}

// SetSeriesService sets the series service with episode discovery capabilities
func (ts *TraktService) SetSeriesService(seriesService *SeriesService) {
	ts.seriesService = seriesService
}

// HandleTraktPopular handles the /trakt/popular endpoint
func (ts *TraktService) HandleTraktPopular(c *fiber.Ctx) error {
	contentType := c.Query("type", "movies")
	limit := c.QueryInt("limit", 50)
	page := c.QueryInt("page", 1)
	genres := strings.TrimSpace(c.Query("genres"))
	years := strings.TrimSpace(c.Query("years"))
	languages := strings.TrimSpace(c.Query("languages"))
	ratings := strings.TrimSpace(c.Query("ratings"))

	if limit > 312 {
		limit = 312 // Cap at 312 for performance
	}

	if !ts.IsConfigured() {
		return c.Status(fiber.StatusServiceUnavailable).JSON(fiber.Map{
			"error":     "Trakt is not configured",
			"timestamp": time.Now().Unix(),
		})
	}

	// Check if Trakt cache is available
	if ts.traktCache == nil || ts.database == nil {
		return c.JSON(fiber.Map{
			"error":     "Trakt cache not available - PostgreSQL database not initialized",
			"timestamp": time.Now().Unix(),
		})
	}

	switch contentType {
	case "movies":
		var movies []*trakt.TraktMovie
		var err error

		// If any filters are present, use direct Trakt API with filtering
		if genres != "" || years != "" || languages != "" || ratings != "" {
			// Use filtered popular endpoint for better results
			// Fetch a large batch to support pagination (fetch enough for multiple pages)
			fetchLimit := 1000 // Fetch up to 1000 items to have enough for pagination
			movies, err = ts.traktClient.GetPopularMoviesWithFilters(fetchLimit, genres, years, languages, ratings)
			if err != nil {
				return c.Status(500).JSON(fiber.Map{
					"error": fmt.Sprintf("Failed to fetch filtered popular movies: %v", err),
				})
			}
		} else {
			// No filters, use cached popular movies
			// For cached results, we need to fetch more and paginate manually
			fetchLimit := limit * page // Fetch enough to cover all pages up to current page
			movies, err = ts.traktCache.GetPopularMovies(fetchLimit)
			if err != nil {
				return c.Status(500).JSON(fiber.Map{
					"error": fmt.Sprintf("Failed to fetch popular movies: %v", err),
				})
			}
		}

		// Apply server-side pagination for both filtered and non-filtered results
		startIndex := (page - 1) * limit
		endIndex := startIndex + limit
		if startIndex >= len(movies) {
			movies = []*trakt.TraktMovie{} // No more results
		} else if endIndex > len(movies) {
			movies = movies[startIndex:] // Last page
		} else {
			movies = movies[startIndex:endIndex] // Middle pages
		}

		// Add cache status to each movie
		var moviesWithCache []map[string]interface{}
		for _, movie := range movies {
			movieData := map[string]interface{}{
				"title":         movie.Title,
				"year":          movie.Year,
				"ids":           movie.IDs,
				"overview":      movie.Overview,
				"released":      movie.Released,
				"runtime":       movie.Runtime,
				"country":       movie.Country,
				"trailer":       movie.Trailer,
				"homepage":      movie.Homepage,
				"language":      movie.Language,
				"genres":        movie.Genres,
				"certification": movie.Certification,
				"images":        movie.Images,
				"type":          "movie",
			}

			// Check cache status - normalize IMDB ID first
			movieData["has_cache"] = false
			if movie.IDs.IMDB != "" && ts.database != nil {
				normalizedID, err := utils.NormalizeIMDBID(movie.IDs.IMDB)
				if err == nil && normalizedID != "" {
					cacheKey := fmt.Sprintf("movie_%s", normalizedID)
					movieData["has_cache"] = ts.database.HasTorrentResults(cacheKey)
					log.Debugf("Trakt Service: Popular movies - Cache check for %s (key: %s) = %v", movie.Title, cacheKey, movieData["has_cache"])
				} else {
					log.Debugf("Trakt Service: Skipping cache check for %s - invalid/normalizable IMDB ID: %s", movie.Title, movie.IDs.IMDB)
				}
			}

			moviesWithCache = append(moviesWithCache, movieData)
		}

		// Calculate total items for pagination
		totalItems := 0
		if genres != "" || years != "" || languages != "" || ratings != "" {
			// For filtered results, use the actual number of items we fetched
			// We fetched 500 items, so use that as the total available
			totalItems = len(movies)
		} else {
			// For cached results, we can get a better estimate
			allMovies, _ := ts.traktCache.GetPopularMovies(1000) // Get a large sample
			totalItems = len(allMovies)
		}

		return c.JSON(fiber.Map{
			"query":      "",
			"type":       "movies",
			"page":       page,
			"limit":      limit,
			"item_count": totalItems,
			"page_count": (totalItems + limit - 1) / limit, // Ceiling division
			"items":      moviesWithCache,
		})
	case "shows":
		var shows []*trakt.TraktShow
		var err error

		// If any filters are present, use direct Trakt API with filtering
		if genres != "" || years != "" || languages != "" || ratings != "" {
			// Use filtered popular endpoint for better results
			// Fetch a large batch to support pagination (fetch enough for multiple pages)
			fetchLimit := 1000 // Fetch up to 1000 items to have enough for pagination
			shows, err = ts.traktClient.GetPopularShowsWithFilters(fetchLimit, genres, years, languages, ratings)
			if err != nil {
				return c.Status(500).JSON(fiber.Map{
					"error": fmt.Sprintf("Failed to fetch filtered popular shows: %v", err),
				})
			}
		} else {
			// No filters, use cached popular shows
			// For cached results, we need to fetch more and paginate manually
			fetchLimit := limit * page // Fetch enough to cover all pages up to current page
			shows, err = ts.traktCache.GetPopularShows(fetchLimit)
			if err != nil {
				return c.Status(500).JSON(fiber.Map{
					"error": fmt.Sprintf("Failed to fetch popular shows: %v", err),
				})
			}
		}

		// Apply server-side pagination for both filtered and non-filtered results
		startIndex := (page - 1) * limit
		endIndex := startIndex + limit
		if startIndex >= len(shows) {
			shows = []*trakt.TraktShow{} // No more results
		} else if endIndex > len(shows) {
			shows = shows[startIndex:] // Last page
		} else {
			shows = shows[startIndex:endIndex] // Middle pages
		}

		// Add cache status to each show
		var showsWithCache []map[string]interface{}
		for _, show := range shows {
			showData := map[string]interface{}{
				"title":         show.Title,
				"year":          show.Year,
				"ids":           show.IDs,
				"overview":      show.Overview,
				"first_aired":   show.FirstAired,
				"airs":          show.Airs,
				"runtime":       show.Runtime,
				"certification": show.Certification,
				"network":       show.Network,
				"country":       show.Country,
				"trailer":       show.Trailer,
				"homepage":      show.Homepage,
				"status":        show.Status,
				"language":      show.Language,
				"genres":        show.Genres,
				"images":        show.Images,
				"type":          "series",
			}

			// Check cache status - normalize IMDB ID first
			showData["has_cache"] = false
			if show.IDs.IMDB != "" && ts.database != nil {
				normalizedID, err := utils.NormalizeIMDBID(show.IDs.IMDB)
				if err == nil && normalizedID != "" {
					cacheKey := fmt.Sprintf("series_%s", normalizedID)
					hasCache := ts.database.HasTorrentResults(cacheKey)
					showData["has_cache"] = hasCache
					log.Debugf("Trakt Service: Popular shows - Cache check for %s (key: %s) = %v", show.Title, cacheKey, hasCache)
				} else {
					log.Debugf("Trakt Service: Skipping cache check for %s - invalid/normalizable IMDB ID: %s", show.Title, show.IDs.IMDB)
				}
			}

			showsWithCache = append(showsWithCache, showData)
		}

		// Calculate total items for pagination
		totalItems := 0
		if genres != "" || years != "" || languages != "" || ratings != "" {
			// For filtered results, use the actual number of items we fetched
			// We fetched 500 items, so use that as the total available
			totalItems = len(shows)
		} else {
			// For cached results, we can get a better estimate
			allShows, _ := ts.traktCache.GetPopularShows(1000) // Get a large sample
			totalItems = len(allShows)
		}

		return c.JSON(fiber.Map{
			"query":      "",
			"type":       "shows",
			"page":       page,
			"limit":      limit,
			"item_count": totalItems,
			"page_count": (totalItems + limit - 1) / limit, // Ceiling division
			"items":      showsWithCache,
		})
	default:
		return c.Status(400).JSON(fiber.Map{
			"error": "Invalid type. Use: movies or shows",
		})
	}
}

// HandleTraktAnticipated handles the /trakt/anticipated endpoint
func (ts *TraktService) HandleTraktAnticipated(c *fiber.Ctx) error {
	contentType := c.Query("type", "movies")
	limit := c.QueryInt("limit", 50)
	page := c.QueryInt("page", 1)

	if limit > 312 {
		limit = 312 // Cap at 312 for performance
	}
	if page <= 0 {
		page = 1
	}

	if !ts.IsConfigured() {
		return c.Status(fiber.StatusServiceUnavailable).JSON(fiber.Map{
			"error":     "Trakt is not configured",
			"timestamp": time.Now().Unix(),
		})
	}

	// Check if Trakt cache is available
	if ts.traktCache == nil || ts.database == nil {
		return c.JSON(fiber.Map{
			"error":     "Trakt cache not available - PostgreSQL database not initialized",
			"timestamp": time.Now().Unix(),
		})
	}

	switch contentType {
	case "movies":
		// Fetch a large batch to support pagination (fetch enough for multiple pages)
		fetchLimit := limit * 10 // Fetch enough for 10 pages
		if fetchLimit > 312 {
			fetchLimit = 312
		}
		movies, err := ts.traktCache.GetAnticipatedMovies(fetchLimit)
		if err != nil {
			return c.Status(500).JSON(fiber.Map{
				"error": fmt.Sprintf("Failed to fetch anticipated movies: %v", err),
			})
		}

		// Calculate pagination
		offset := (page - 1) * limit
		totalItems := len(movies)
		if offset >= totalItems {
			// Page beyond available items, return empty
			return c.JSON(fiber.Map{
				"type":    "anticipated_movies",
				"count":   0,
				"movies":  []map[string]interface{}{},
				"updated": time.Now().Unix(),
			})
		}

		// Slice the results for the requested page
		end := offset + limit
		if end > totalItems {
			end = totalItems
		}
		paginatedMovies := movies[offset:end]

		// Add cache status to each movie
		var moviesWithCache []map[string]interface{}
		for _, movie := range paginatedMovies {
			movieData := map[string]interface{}{
				"title":         movie.Title,
				"year":          movie.Year,
				"ids":           movie.IDs,
				"overview":      movie.Overview,
				"released":      movie.Released,
				"runtime":       movie.Runtime,
				"country":       movie.Country,
				"trailer":       movie.Trailer,
				"homepage":      movie.Homepage,
				"language":      movie.Language,
				"genres":        movie.Genres,
				"certification": movie.Certification,
				"images":        movie.Images,
				"type":          "movie",
			}

			// Check cache status - normalize IMDB ID first
			movieData["has_cache"] = false
			if movie.IDs.IMDB != "" && ts.database != nil {
				normalizedID, err := utils.NormalizeIMDBID(movie.IDs.IMDB)
				if err == nil && normalizedID != "" {
					cacheKey := fmt.Sprintf("movie_%s", normalizedID)
					movieData["has_cache"] = ts.database.HasTorrentResults(cacheKey)
					log.Debugf("Trakt Service: Anticipated movies - Cache check for %s (key: %s) = %v", movie.Title, cacheKey, movieData["has_cache"])
				} else {
					log.Debugf("Trakt Service: Skipping cache check for %s - invalid/normalizable IMDB ID: %s", movie.Title, movie.IDs.IMDB)
				}
			}

			moviesWithCache = append(moviesWithCache, movieData)
		}

		return c.JSON(fiber.Map{
			"type":    "anticipated_movies",
			"count":   len(moviesWithCache),
			"movies":  moviesWithCache,
			"updated": time.Now().Unix(),
		})
	case "shows":
		// Fetch a large batch to support pagination (fetch enough for multiple pages)
		fetchLimit := limit * 10 // Fetch enough for 10 pages
		if fetchLimit > 312 {
			fetchLimit = 312
		}
		shows, err := ts.traktCache.GetAnticipatedShows(fetchLimit)
		if err != nil {
			return c.Status(500).JSON(fiber.Map{
				"error": fmt.Sprintf("Failed to fetch anticipated shows: %v", err),
			})
		}

		// Calculate pagination
		offset := (page - 1) * limit
		totalItems := len(shows)
		if offset >= totalItems {
			// Page beyond available items, return empty
			return c.JSON(fiber.Map{
				"type":    "anticipated_shows",
				"count":   0,
				"shows":   []map[string]interface{}{},
				"updated": time.Now().Unix(),
			})
		}

		// Slice the results for the requested page
		end := offset + limit
		if end > totalItems {
			end = totalItems
		}
		paginatedShows := shows[offset:end]

		// Add cache status to each show
		var showsWithCache []map[string]interface{}
		for _, show := range paginatedShows {
			showData := map[string]interface{}{
				"title":         show.Title,
				"year":          show.Year,
				"ids":           show.IDs,
				"overview":      show.Overview,
				"first_aired":   show.FirstAired,
				"airs":          show.Airs,
				"runtime":       show.Runtime,
				"certification": show.Certification,
				"network":       show.Network,
				"country":       show.Country,
				"trailer":       show.Trailer,
				"homepage":      show.Homepage,
				"status":        show.Status,
				"language":      show.Language,
				"genres":        show.Genres,
				"images":        show.Images,
				"type":          "series",
			}

			// Check cache status - normalize IMDB ID first
			showData["has_cache"] = false
			if show.IDs.IMDB != "" && ts.database != nil {
				normalizedID, err := utils.NormalizeIMDBID(show.IDs.IMDB)
				if err == nil && normalizedID != "" {
					cacheKey := fmt.Sprintf("series_%s", normalizedID)
					hasCache := ts.database.HasTorrentResults(cacheKey)
					showData["has_cache"] = hasCache
					log.Debugf("Trakt Service: Anticipated shows - Cache check for %s (key: %s) = %v", show.Title, cacheKey, hasCache)
				} else {
					log.Debugf("Trakt Service: Skipping cache check for %s - invalid/normalizable IMDB ID: %s", show.Title, show.IDs.IMDB)
				}
			}

			showsWithCache = append(showsWithCache, showData)
		}

		return c.JSON(fiber.Map{
			"type":    "anticipated_shows",
			"count":   len(showsWithCache),
			"shows":   showsWithCache,
			"updated": time.Now().Unix(),
		})
	default:
		return c.Status(400).JSON(fiber.Map{
			"error": "Invalid type. Use: movies or shows",
		})
	}
}

// HandleTraktTrending handles the /trakt/trending endpoint
func (ts *TraktService) HandleTraktTrending(c *fiber.Ctx) error {
	contentType := c.Query("type", "movies")
	limit := c.QueryInt("limit", 50)
	page := c.QueryInt("page", 1)

	if limit > 312 {
		limit = 312 // Cap at 312 for performance
	}
	if page <= 0 {
		page = 1
	}

	if !ts.IsConfigured() {
		return c.Status(fiber.StatusServiceUnavailable).JSON(fiber.Map{
			"error":     "Trakt is not configured",
			"timestamp": time.Now().Unix(),
		})
	}

	// Check if Trakt cache is available
	if ts.traktCache == nil || ts.database == nil {
		return c.JSON(fiber.Map{
			"error":     "Trakt cache not available - PostgreSQL database not initialized",
			"timestamp": time.Now().Unix(),
		})
	}

	switch contentType {
	case "movies":
		// Fetch a large batch to support pagination (fetch enough for multiple pages)
		fetchLimit := limit * 10 // Fetch enough for 10 pages
		if fetchLimit > 312 {
			fetchLimit = 312
		}
		movies, err := ts.traktCache.GetTrendingMovies(fetchLimit)
		if err != nil {
			return c.Status(500).JSON(fiber.Map{
				"error": fmt.Sprintf("Failed to fetch trending movies: %v", err),
			})
		}

		// Calculate pagination
		offset := (page - 1) * limit
		totalItems := len(movies)
		if offset >= totalItems {
			// Page beyond available items, return empty
			return c.JSON(fiber.Map{
				"type":    "trending_movies",
				"count":   0,
				"movies":  []map[string]interface{}{},
				"updated": time.Now().Unix(),
			})
		}

		// Slice the results for the requested page
		end := offset + limit
		if end > totalItems {
			end = totalItems
		}
		paginatedMovies := movies[offset:end]

		// Add cache status to each movie
		var moviesWithCache []map[string]interface{}
		for _, movie := range paginatedMovies {
			movieData := map[string]interface{}{
				"title":         movie.Title,
				"year":          movie.Year,
				"ids":           movie.IDs,
				"overview":      movie.Overview,
				"released":      movie.Released,
				"runtime":       movie.Runtime,
				"country":       movie.Country,
				"trailer":       movie.Trailer,
				"homepage":      movie.Homepage,
				"language":      movie.Language,
				"genres":        movie.Genres,
				"certification": movie.Certification,
				"images":        movie.Images,
				"type":          "movie",
			}

			// Check cache status - normalize IMDB ID first
			movieData["has_cache"] = false
			if movie.IDs.IMDB != "" && ts.database != nil {
				normalizedID, err := utils.NormalizeIMDBID(movie.IDs.IMDB)
				if err == nil && normalizedID != "" {
					cacheKey := fmt.Sprintf("movie_%s", normalizedID)
					movieData["has_cache"] = ts.database.HasTorrentResults(cacheKey)
					log.Debugf("Trakt Service: Trending movies - Cache check for %s (key: %s) = %v", movie.Title, cacheKey, movieData["has_cache"])
				} else {
					log.Debugf("Trakt Service: Skipping cache check for %s - invalid/normalizable IMDB ID: %s", movie.Title, movie.IDs.IMDB)
				}
			}

			moviesWithCache = append(moviesWithCache, movieData)
		}

		return c.JSON(fiber.Map{
			"type":    "trending_movies",
			"count":   len(moviesWithCache),
			"movies":  moviesWithCache,
			"updated": time.Now().Unix(),
		})
	case "shows":
		// Fetch a large batch to support pagination (fetch enough for multiple pages)
		fetchLimit := limit * 10 // Fetch enough for 10 pages
		if fetchLimit > 312 {
			fetchLimit = 312
		}
		shows, err := ts.traktCache.GetTrendingShows(fetchLimit)
		if err != nil {
			return c.Status(500).JSON(fiber.Map{
				"error": fmt.Sprintf("Failed to fetch trending shows: %v", err),
			})
		}

		// Calculate pagination
		offset := (page - 1) * limit
		totalItems := len(shows)
		if offset >= totalItems {
			// Page beyond available items, return empty
			return c.JSON(fiber.Map{
				"type":    "trending_shows",
				"count":   0,
				"shows":   []map[string]interface{}{},
				"updated": time.Now().Unix(),
			})
		}

		// Slice the results for the requested page
		end := offset + limit
		if end > totalItems {
			end = totalItems
		}
		paginatedShows := shows[offset:end]

		// Add cache status to each show
		var showsWithCache []map[string]interface{}
		for _, show := range paginatedShows {
			showData := map[string]interface{}{
				"title":         show.Title,
				"year":          show.Year,
				"ids":           show.IDs,
				"overview":      show.Overview,
				"first_aired":   show.FirstAired,
				"airs":          show.Airs,
				"runtime":       show.Runtime,
				"certification": show.Certification,
				"network":       show.Network,
				"country":       show.Country,
				"trailer":       show.Trailer,
				"homepage":      show.Homepage,
				"status":        show.Status,
				"language":      show.Language,
				"genres":        show.Genres,
				"images":        show.Images,
				"type":          "series",
			}

			// Check cache status - normalize IMDB ID first
			showData["has_cache"] = false
			if show.IDs.IMDB != "" && ts.database != nil {
				normalizedID, err := utils.NormalizeIMDBID(show.IDs.IMDB)
				if err == nil && normalizedID != "" {
					cacheKey := fmt.Sprintf("series_%s", normalizedID)
					hasCache := ts.database.HasTorrentResults(cacheKey)
					showData["has_cache"] = hasCache
					log.Debugf("Trakt Service: Trending shows - Cache check for %s (key: %s) = %v", show.Title, cacheKey, hasCache)
				} else {
					log.Debugf("Trakt Service: Skipping cache check for %s - invalid/normalizable IMDB ID: %s", show.Title, show.IDs.IMDB)
				}
			}

			showsWithCache = append(showsWithCache, showData)
		}

		return c.JSON(fiber.Map{
			"type":    "trending_shows",
			"count":   len(showsWithCache),
			"shows":   showsWithCache,
			"updated": time.Now().Unix(),
		})
	default:
		return c.Status(400).JSON(fiber.Map{
			"error": "Invalid type. Use: movies or shows",
		})
	}
}

// HandleTraktDebug handles the /trakt/debug endpoint
func (ts *TraktService) HandleTraktDebug(c *fiber.Ctx) error {
	if !ts.IsConfigured() {
		return c.JSON(fiber.Map{
			"error":     "Trakt is not configured",
			"timestamp": time.Now().Unix(),
		})
	}

	// Check if Trakt cache is available
	if ts.traktCache == nil || ts.database == nil {
		return c.JSON(fiber.Map{
			"error":     "Trakt cache not available - PostgreSQL database not initialized",
			"timestamp": time.Now().Unix(),
		})
	}

	// Get trending movies
	trendingMovies, trendingMoviesErr := ts.traktCache.GetTrendingMovies(50)

	// Get popular movies
	popularMovies, popularMoviesErr := ts.traktCache.GetPopularMovies(50)

	// Get trending shows
	trendingShows, trendingShowsErr := ts.traktCache.GetTrendingShows(50)

	// Get popular shows
	popularShows, popularShowsErr := ts.traktCache.GetPopularShows(50)

	debugInfo := fiber.Map{
		"trakt_cache_debug": fiber.Map{
			"cache_stats": ts.traktCache.GetCacheStats(),
			"cache_info": fiber.Map{
				"ttl_days":     30,
				"ttl_hours":    720, // 30 days in hours
				"cache_size":   "50MB",
				"refresh_type": "nightly_updates_with_monthly_expiry",
			},
		},
		"configured": ts.IsConfigured(),
		"timestamp":  time.Now().Unix(),
	}

	// Add trending movies (or error info)
	if trendingMoviesErr != nil {
		debugInfo["trakt_cache_debug"].(fiber.Map)["trending_movies"] = fiber.Map{
			"error":  trendingMoviesErr.Error(),
			"status": "failed",
		}
	} else {
		debugInfo["trakt_cache_debug"].(fiber.Map)["trending_movies"] = fiber.Map{
			"count":  len(trendingMovies),
			"sample": trendingMovies,
			"status": "success",
		}
	}

	// Add popular movies (or error info)
	if popularMoviesErr != nil {
		debugInfo["trakt_cache_debug"].(fiber.Map)["popular_movies"] = fiber.Map{
			"error":  popularMoviesErr.Error(),
			"status": "failed",
		}
	} else {
		debugInfo["trakt_cache_debug"].(fiber.Map)["popular_movies"] = fiber.Map{
			"count":  len(popularMovies),
			"sample": popularMovies,
			"status": "success",
		}
	}

	// Add trending shows (or error info)
	if trendingShowsErr != nil {
		debugInfo["trakt_cache_debug"].(fiber.Map)["trending_shows"] = fiber.Map{
			"error":  trendingShowsErr.Error(),
			"status": "failed",
		}
	} else {
		debugInfo["trakt_cache_debug"].(fiber.Map)["trending_shows"] = fiber.Map{
			"count":  len(trendingShows),
			"sample": trendingShows,
			"status": "success",
		}
	}

	// Add popular shows (or error info)
	if popularShowsErr != nil {
		debugInfo["trakt_cache_debug"].(fiber.Map)["popular_shows"] = fiber.Map{
			"error":  popularShowsErr.Error(),
			"status": "failed",
		}
	} else {
		debugInfo["trakt_cache_debug"].(fiber.Map)["popular_shows"] = fiber.Map{
			"count":  len(popularShows),
			"sample": popularShows,
			"status": "success",
		}
	}

	return c.JSON(debugInfo)
}

// WarmTraktCache starts Trakt cache warming
func (ts *TraktService) WarmTraktCache() {
	log.Info("TraktService.WarmTraktCache called")
	log.Debug("Trakt Service: Starting Trakt cache warming")

	if !ts.IsConfigured() {
		log.Warn("Trakt Service: Skipping cache warming - Trakt not configured")
		return
	}

	// Skip Trakt cache warming if database is not available
	if ts.database == nil || ts.traktCache == nil || !ts.traktCache.IsAvailable() {
		log.Warn("Trakt Service: Skipping Trakt cache warming - PostgreSQL database not available")
		return
	}

	// Warm trending movies cache (request 2000, fetches 4000 from API, returns ~2000 after deduplication)
	log.Debug("Trakt Service: Loading trending movies...")
	_, err := ts.traktCache.GetTrendingMovies(2000)
	if err != nil {
		log.Errorf("Trakt Service: Failed to load trending movies: %v", err)
	}

	// Warm popular movies cache (request 2000, fetches 4000 from API, returns ~2000 after deduplication)
	log.Debug("Trakt Service: Loading popular movies...")
	_, err = ts.traktCache.GetPopularMovies(2000)
	if err != nil {
		log.Errorf("Trakt Service: Failed to load popular movies: %v", err)
	}

	// Warm trending shows cache (request 2000, fetches 4000 from API, returns ~2000 after deduplication)
	log.Debug("Trakt Service: Loading trending shows...")
	_, err = ts.traktCache.GetTrendingShows(2000)
	if err != nil {
		log.Errorf("Trakt Service: Failed to load trending shows: %v", err)
	}

	// Warm popular shows cache (request 2000, fetches 4000 from API, returns ~2000 after deduplication)
	log.Debug("Trakt Service: Loading popular shows...")
	_, err = ts.traktCache.GetPopularShows(2000)
	if err != nil {
		log.Errorf("Trakt Service: Failed to load popular shows: %v", err)
	}

	log.Debug("Trakt Service: Trakt cache warming completed")
}

// CollectMovies collects all movie titles from Trakt sources without precaching
func (ts *TraktService) CollectMovies(collection *PrecacheCollection) {
	if !ts.IsConfigured() || ts.traktCache == nil {
		return
	}

	// Collect popular movies
	if movies, err := ts.traktCache.GetPopularMovies(2000); err == nil {
		for _, movie := range movies {
			collection.AddMovie(movie)
		}
	}

	// Collect box office movies
	if boxOffice, err := ts.traktCache.GetBoxOfficeMovies(); err == nil {
		for _, movie := range boxOffice {
			collection.AddMovie(movie)
		}
	}

	// Collect anticipated movies
	if anticipated, err := ts.traktCache.GetAnticipatedMovies(200); err == nil {
		for _, movie := range anticipated {
			collection.AddMovie(movie)
		}
	}

	// Collect top rated movies
	if topRated, err := ts.traktCache.GetTopRatedMovies(200); err == nil {
		for _, movie := range topRated {
			collection.AddMovie(movie)
		}
	}

	// Collect trending movies
	if movies, err := ts.traktCache.GetTrendingMovies(2000); err == nil {
		for _, movie := range movies {
			collection.AddMovie(movie)
		}
	}

	// Collect most watched movies (weekly and monthly)
	if weekly, err := ts.traktCache.GetMostWatchedMovies("weekly", 200); err == nil {
		for _, movie := range weekly {
			collection.AddMovie(movie)
		}
	}
	if monthly, err := ts.traktCache.GetMostWatchedMovies("monthly", 200); err == nil {
		for _, movie := range monthly {
			collection.AddMovie(movie)
		}
	}

	// Collect recent years movies
	currentYear := time.Now().Year()
	for year := currentYear; year >= currentYear-2; year-- {
		if movies, err := ts.traktCache.GetMoviesByYear(year, 200); err == nil {
			for _, movie := range movies {
				collection.AddMovie(movie)
			}
		}
	}

	// Collect genre movies
	popularGenres := []string{"action", "comedy", "drama", "horror", "science-fiction", "romance", "thriller"}
	for _, genre := range popularGenres {
		if movies, err := ts.traktCache.GetMoviesByGenre(genre, 200); err == nil {
			for _, movie := range movies {
				collection.AddMovie(movie)
			}
		}
	}
}

// CollectShows collects all show titles from Trakt sources without precaching
func (ts *TraktService) CollectShows(collection *PrecacheCollection) {
	if !ts.IsConfigured() || ts.traktCache == nil {
		return
	}

	// Collect popular shows
	if shows, err := ts.traktCache.GetPopularShows(2000); err == nil {
		for _, show := range shows {
			collection.AddShow(show)
		}
	}

	// Collect anticipated shows
	if anticipated, err := ts.traktCache.GetAnticipatedShows(200); err == nil {
		for _, show := range anticipated {
			collection.AddShow(show)
		}
	}

	// Collect trending shows
	if shows, err := ts.traktCache.GetTrendingShows(2000); err == nil {
		for _, show := range shows {
			collection.AddShow(show)
		}
	}

	// Collect most watched shows (weekly and monthly)
	if weekly, err := ts.traktCache.GetMostWatchedShows("weekly", 200); err == nil {
		for _, show := range weekly {
			collection.AddShow(show)
		}
	}
	if monthly, err := ts.traktCache.GetMostWatchedShows("monthly", 200); err == nil {
		for _, show := range monthly {
			collection.AddShow(show)
		}
	}

	// Collect top rated shows
	if shows, err := ts.traktCache.GetTopRatedShows(200); err == nil {
		for _, show := range shows {
			collection.AddShow(show)
		}
	}

	// Collect genre shows
	popularGenres := []string{"action", "comedy", "drama", "horror", "science-fiction", "romance", "thriller"}
	for _, genre := range popularGenres {
		if shows, err := ts.traktCache.GetShowsByGenre(genre, 200); err == nil {
			for _, show := range shows {
				collection.AddShow(show)
			}
		}
	}
}

// PreCachePopularMovies pre-caches popular movies for better performance
func (ts *TraktService) PreCachePopularMovies() {
	log.Info("TraktService.PreCachePopularMovies called")
	ts.preCachePopularMoviesWithForce(false)
}

// PreCachePopularMoviesForce pre-caches popular movies with force refresh
func (ts *TraktService) PreCachePopularMoviesForce() {
	ts.preCachePopularMoviesWithForce(true)
}

// preCachePopularMoviesWithForce pre-caches popular movies with optional force refresh
func (ts *TraktService) preCachePopularMoviesWithForce(forceRefresh bool) {
	log.Debugf("Trakt Service: Pre-caching popular movies%s", map[bool]string{true: " (force refresh)", false: ""}[forceRefresh])

	if !ts.IsConfigured() {
		log.Warn("Trakt Service: Skipping popular movies pre-cache - Trakt not configured")
		return
	}

	// Check if Trakt cache is available
	if ts.traktCache == nil || ts.database == nil {
		log.Warn("Trakt Service: Skipping popular movies - PostgreSQL database not available")
		return
	}

	// Increase limit to cache more popular movies
	movies, err := ts.traktCache.GetPopularMovies(2000) // Top 2000 popular movies (fetches 4000, returns ~2000 after deduplication)
	if err != nil {
		log.Errorf("Trakt Service: Failed to get popular movies: %v", err)
		return
	}

	ts.preCacheMoviesFromListWithForce(movies, "popular movies", forceRefresh)

	boxOffice, err := ts.traktCache.GetBoxOfficeMovies()
	if err == nil {
		ts.preCacheMoviesFromListWithForce(boxOffice, "box office movies", forceRefresh)
	}

	// Also cache anticipated movies
	anticipated, err := ts.traktCache.GetAnticipatedMovies(200)
	if err == nil {
		ts.preCacheMoviesFromListWithForce(anticipated, "anticipated movies", forceRefresh)
	}

	// Add top rated movies
	topRated, err := ts.traktCache.GetTopRatedMovies(200)
	if err == nil {
		ts.preCacheMoviesFromListWithForce(topRated, "top rated movies", forceRefresh)
	}

	// PostgreSQL handles WAL automatically
	log.Debug("Trakt Service: PostgreSQL handles WAL management automatically")
}

// PreCacheTrendingMovies pre-caches trending movies for better performance
func (ts *TraktService) PreCacheTrendingMovies() {
	ts.preCacheTrendingMoviesWithForce(false)
}

// PreCacheTrendingMoviesForce pre-caches trending movies with force refresh
func (ts *TraktService) PreCacheTrendingMoviesForce() {
	ts.preCacheTrendingMoviesWithForce(true)
}

// preCacheTrendingMoviesWithForce pre-caches trending movies with optional force refresh
func (ts *TraktService) preCacheTrendingMoviesWithForce(forceRefresh bool) {
	log.Debugf("Trakt Service: Pre-caching trending movies%s", map[bool]string{true: " (force refresh)", false: ""}[forceRefresh])

	if !ts.IsConfigured() {
		log.Warn("Trakt Service: Skipping trending movies pre-cache - Trakt not configured")
		return
	}

	// Check if Trakt cache is available
	if ts.traktCache == nil || ts.database == nil {
		log.Warn("Trakt Service: Skipping trending movies - PostgreSQL database not available")
		return
	}

	// Increase limit to cache more trending movies
	movies, err := ts.traktCache.GetTrendingMovies(2000) // Top 2000 trending movies (fetches 4000, returns ~2000 after deduplication)
	if err != nil {
		log.Errorf("Trakt Service: Failed to get trending movies: %v", err)
		return
	}

	ts.preCacheMoviesFromListWithForce(movies, "trending movies", forceRefresh)

	// Cache most watched movies (weekly and monthly)
	mostWatchedWeekly, err := ts.traktCache.GetMostWatchedMovies("weekly", 50)
	if err == nil {
		ts.preCacheMoviesFromListWithForce(mostWatchedWeekly, "most watched movies (weekly)", forceRefresh)
	}

	mostWatchedMonthly, err := ts.traktCache.GetMostWatchedMovies("monthly", 50)
	if err == nil {
		ts.preCacheMoviesFromListWithForce(mostWatchedMonthly, "most watched movies (monthly)", forceRefresh)
	}

	// Cache top rated movies
	topRated, err := ts.traktCache.GetTopRatedMovies(100)
	if err == nil {
		ts.preCacheMoviesFromListWithForce(topRated, "top rated movies", forceRefresh)
	}

	// Add most watched movies (yearly)
	mostWatchedYearly, err := ts.traktCache.GetMostWatchedMovies("yearly", 100)
	if err == nil {
		ts.preCacheMoviesFromListWithForce(mostWatchedYearly, "most watched movies (yearly)", forceRefresh)
	}

	// PostgreSQL handles WAL automatically
	log.Debug("Trakt Service: PostgreSQL handles WAL management automatically")
}

// PreCachePopularShows pre-caches popular shows with season-based strategy
func (ts *TraktService) PreCachePopularShows() {
	log.Info("TraktService.PreCachePopularShows called")
	ts.preCachePopularShowsWithForce(false)
}

// PreCachePopularShowsForce pre-caches popular shows with force refresh
func (ts *TraktService) PreCachePopularShowsForce() {
	ts.preCachePopularShowsWithForce(true)
}

// preCachePopularShowsWithForce pre-caches popular shows with optional force refresh
func (ts *TraktService) preCachePopularShowsWithForce(forceRefresh bool) {
	log.Debugf("Trakt Service: Pre-caching popular shows with season-based strategy%s", map[bool]string{true: " (force refresh)", false: ""}[forceRefresh])

	if !ts.IsConfigured() {
		log.Warn("Trakt Service: Skipping popular shows pre-cache - Trakt not configured")
		return
	}

	// Check if Trakt cache is available
	if ts.traktCache == nil || ts.database == nil {
		log.Warn("Trakt Service: Skipping popular shows - PostgreSQL database not available")
		return
	}

	shows, err := ts.traktCache.GetPopularShows(2000) // Top 2000 popular shows (fetches 4000, returns ~2000 after deduplication)
	if err != nil {
		log.Errorf("Trakt Service: Failed to get popular shows: %v", err)
		return
	}

	ts.preCacheShowsFromListWithForce(shows, "popular", "popular shows", forceRefresh)

	// Add anticipated shows
	anticipated, err := ts.traktCache.GetAnticipatedShows(200)
	if err == nil {
		ts.preCacheShowsFromListWithForce(anticipated, "anticipated", "anticipated shows", forceRefresh)
	}

	// Add top rated shows
	topRated, err := ts.traktCache.GetTopRatedShows(200)
	if err == nil {
		ts.preCacheShowsFromListWithForce(topRated, "top-rated", "top rated shows", forceRefresh)
	}

	// PostgreSQL handles WAL automatically
	log.Debug("Trakt Service: PostgreSQL handles WAL management automatically")
}

// PreCacheTrendingShows pre-caches trending shows with season-based strategy
func (ts *TraktService) PreCacheTrendingShows() {
	ts.preCacheTrendingShowsWithForce(false)
}

// PreCacheTrendingShowsForce pre-caches trending shows with force refresh
func (ts *TraktService) PreCacheTrendingShowsForce() {
	ts.preCacheTrendingShowsWithForce(true)
}

// preCacheTrendingShowsWithForce pre-caches trending shows with optional force refresh
func (ts *TraktService) preCacheTrendingShowsWithForce(forceRefresh bool) {
	log.Debugf("Trakt Service: Pre-caching trending shows with season-based strategy%s", map[bool]string{true: " (force refresh)", false: ""}[forceRefresh])

	if !ts.IsConfigured() {
		log.Warn("Trakt Service: Skipping trending shows pre-cache - Trakt not configured")
		return
	}

	// Check if Trakt cache is available
	if ts.traktCache == nil || ts.database == nil {
		log.Warn("Trakt Service: Skipping trending shows - PostgreSQL database not available")
		return
	}

	shows, err := ts.traktCache.GetTrendingShows(2000) // Top 2000 trending shows (fetches 4000, returns ~2000 after deduplication)
	if err != nil {
		log.Errorf("Trakt Service: Failed to get trending shows: %v", err)
		return
	}

	ts.preCacheShowsFromListWithForce(shows, "trending", "trending shows", forceRefresh)

	mostWatched, err := ts.traktCache.GetMostWatchedShows("weekly", 100)
	if err == nil {
		ts.preCacheShowsFromListWithForce(mostWatched, "most_watched", "most watched shows (weekly)", forceRefresh)
	}

	// Also cache monthly most watched shows
	mostWatchedMonthly, err := ts.traktCache.GetMostWatchedShows("monthly", 100)
	if err == nil {
		ts.preCacheShowsFromListWithForce(mostWatchedMonthly, "most_watched", "most watched shows (monthly)", forceRefresh)
	}

	// Cache top rated shows
	topRated, err := ts.traktCache.GetTopRatedShows(200)
	if err == nil {
		ts.preCacheShowsFromListWithForce(topRated, "top_rated", "top rated shows", forceRefresh)
	}

	// Add yearly most watched shows
	mostWatchedYearly, err := ts.traktCache.GetMostWatchedShows("yearly", 100)
	if err == nil {
		ts.preCacheShowsFromListWithForce(mostWatchedYearly, "most_watched", "most watched shows (yearly)", forceRefresh)
	}

	// PostgreSQL handles WAL automatically
	log.Debug("Trakt Service: PostgreSQL handles WAL management automatically")
}

// preCacheMovieContentWithForce pre-caches torrents for a specific movie with optional force refresh
func (ts *TraktService) preCacheMovieContentWithForce(imdbID, title string, year int, forceRefresh bool) bool {
	if ts.prowlarrClient == nil {
		return false
	}

	if !ts.IsConfigured() {
		log.Warnf("Trakt Service: Cannot pre-cache movie %s (%s) - Trakt not configured", title, imdbID)
		return false
	}

	// Check if already cached and FRESH (unless force refresh)
	cacheKey := fmt.Sprintf("movie_%s", imdbID)
	if !forceRefresh && ts.database != nil {
		// Check cache age - refresh if older than 7 days to capture new torrents
		if cacheAge, err := ts.database.GetTorrentCacheAge(cacheKey); err == nil {
			if cacheAge < 30*24 { // Less than 30 days old
				log.Debugf("Trakt Service: Movie %s (%s) cached %.1f hours ago, skipping (fresh)", title, imdbID, cacheAge)
				return true
			}
			log.Infof("Trakt Service: Movie %s (%s) cached %.1f days ago, refreshing to get new torrents", title, imdbID, cacheAge/24)
		} else {
			// Cache doesn't exist - need to create it
			log.Debugf("Trakt Service: Movie %s (%s) not in cache, will create", title, imdbID)
		}
	}

	log.Infof("Trakt Service: Pre-caching torrents for %s (%s)%s", title, imdbID, map[bool]string{true: " (force refresh)", false: ""}[forceRefresh])

	// Note: Cache freshness check already done above (lines 1449-1460)
	// If we reach here, cache is either stale (>= 30 days) or doesn't exist, so proceed with search

	// Search for torrents using Prowlarr with improved search terms
	// Include IMDB ID and year for better precision
	searchQuery := ts.buildImprovedSearchQuery(title, year)
	if year > 0 {
		log.Infof("Trakt Service: Searching Prowlarr for '%s' with year %d in query: '%s'", title, year, searchQuery)
	} else {
		log.Warnf("Trakt Service: Searching Prowlarr for '%s' WITHOUT year (year=0) - query: '%s'. Results may include wrong years!", title, searchQuery)
	}
	// Get all indexers and search each one
	allIndexers, err := ts.prowlarrClient.GetAllIndexers()
	if err != nil {
		log.Errorf("Trakt: Failed to get indexers: %v", err)
		return false
	}

	allTorrents := make([]*prowlarr.Torrent, 0)
	for _, indexer := range allIndexers {
		indexerTorrents, searchErr := ts.prowlarrClient.SearchMoviesTorrents(indexer, searchQuery)
		if searchErr != nil {
			log.Warnf("Trakt: Failed to search indexer %s: %v", indexer.Name, searchErr)
			continue
		}
		allTorrents = append(allTorrents, indexerTorrents...)
	}
	torrents := allTorrents

	if len(torrents) == 0 {
		log.Debugf("Trakt Service: No torrents found for %s", title)
		return false
	}

	log.Debugf("Trakt Service: Found %d torrents for %s, filtering before InfoHash fetch", len(torrents), title)

	// OPTIMIZATION: Filter FIRST, then fetch InfoHash only for top torrents
	// Convert to records for filtering
	var allRecords []appmodel.CachedStreamRecord
	for _, torrent := range torrents {
		titleInfo := titleparser.Parse(torrent.Title)
		record := appmodel.CachedStreamRecord{
			ContentType: "movie",
			ID:          imdbID,
			MetaInfo: &appmodel.MetaInfo{
				Name:     title,
				FromYear: 0, // No dummy year - let proper metadata provide the year
				ToYear:   0,
			},
			Torrent:   torrent,
			TitleInfo: titleInfo,
		}
		allRecords = append(allRecords, record)
	}

	// Apply user-defined filtering (same pattern as on-demand for consistency)
	// First validate records, then apply filtering pipeline
	validRecords := ts.validateRecordsWithSmartMatching(allRecords, title, imdbID, "movie", year)

	if len(validRecords) == 0 {
		log.Warnf("Trakt Service: No valid records after validation for %s (%d input records)", title, len(allRecords))
		return false
	}

	// Apply user-defined filtering using content-type-specific pipeline (same as on-demand)
	var filteredRecords []appmodel.CachedStreamRecord
	var result FilteringResult

	options := PreCachingOptions()
	options.ContentID = imdbID
	options.LogFiltering = true

	// Ensure options.TopN uses the same value that PersistResults will use
	// This ensures consistency between filtering and persistence
	// (cacheKey already declared above at line 1418)
	if ts.torrentService != nil && ts.torrentService.cacheService != nil {
		// Get the pruneTopN that PersistResults will use
		top, _, _ := ts.torrentService.cacheService.getPruneConfigForCacheKey(cacheKey)
		if top > 0 {
			options.TopN = top
			log.Debugf("Trakt Service: Using pruneTopN=%d from CacheService for %s (to match PersistResults)", top, title)
		}
	}

	if ts.moviePipeline == nil {
		// Use the same topN from options if available, otherwise default to 5
		fallbackTopN := 5
		if options.TopN > 0 {
			fallbackTopN = options.TopN
		}
		log.Debugf("Trakt Service: No movie pipeline available, using fallback filtering (top %d)", fallbackTopN)
		filteredRecords = ts.fallbackTopRecords(validRecords, fallbackTopN)
	} else {
		filteredRecords, result = ts.moviePipeline.ProcessCachedStreamRecords(validRecords, options)
		log.Debugf("Trakt Service: Movie pipeline processed %d → %d records for %s (filtered: %d, final: %d)",
			len(validRecords), len(filteredRecords), title, result.FilteredCount, result.FinalCount)

		// Log topN value being used for debugging
		if options.TopN > 0 {
			log.Debugf("Trakt Service: Using options.TopN=%d for %s", options.TopN, title)
		} else if ts.userData != nil {
			if pruneTopN := ts.userData.GetPruneTopN(); pruneTopN != "" {
				log.Debugf("Trakt Service: Using pruneTopN=%s from user settings for %s", pruneTopN, title)
			} else {
				log.Debugf("Trakt Service: No pruneTopN in user settings, using default for %s", title)
			}
		}
	}

	log.Infof("Trakt Service: Filtered %d → %d torrents for %s using user settings", len(allRecords), len(filteredRecords), title)

	// Pipeline already filtered, sorted, and pruned to topN - use results as-is
	sortedRecords := filteredRecords

	// OPTIMIZATION: Fetch InfoHash for records that will be stored (already pruned by pipeline)
	// Use parallel fetching for pre-cache (background process, can afford more load)
	recordsWithInfoHash := make([]appmodel.CachedStreamRecord, 0, len(sortedRecords))
	log.Infof("Trakt Service: Fetching InfoHash for %d records that will be stored (pipeline already pruned to topN)", len(sortedRecords))

	// Collect records that need InfoHash fetching
	recordsToFetch := make([]*appmodel.CachedStreamRecord, 0, len(sortedRecords))
	for i := 0; i < len(sortedRecords); i++ {
		if sortedRecords[i].Torrent.InfoHash != "" {
			recordsWithInfoHash = append(recordsWithInfoHash, sortedRecords[i])
		} else {
			recordsToFetch = append(recordsToFetch, &sortedRecords[i])
		}
	}

	// Fetch InfoHash in parallel for remaining records
	if len(recordsToFetch) > 0 && ts.prowlarrClient != nil {
		var wg sync.WaitGroup
		sem := make(chan struct{}, 5) // Max 5 concurrent fetches

		for i := range recordsToFetch {
			wg.Add(1)
			go func(record *appmodel.CachedStreamRecord) {
				defer wg.Done()
				sem <- struct{}{}
				defer func() { <-sem }()

				enriched, err := ts.prowlarrClient.FetchInfoHash(record.Torrent)
				if err == nil && enriched.InfoHash != "" {
					record.Torrent.InfoHash = enriched.InfoHash
					record.Torrent.MagnetUri = enriched.MagnetUri
				}
			}(recordsToFetch[i])
		}

		wg.Wait()

		// Collect successfully fetched records
		for _, record := range recordsToFetch {
			if record.Torrent.InfoHash != "" {
				recordsWithInfoHash = append(recordsWithInfoHash, *record)
			}
		}
	}

	log.Infof("Trakt Service: InfoHash fetching completed - %d records have InfoHash (pipeline already pruned to topN)", len(recordsWithInfoHash))

	// Only store records that have InfoHash
	records := recordsWithInfoHash

	// Convert to StreamRecord format for persistence
	if ts.torrentService != nil && len(records) > 0 {
		filtered := make([]*StreamRecord, 0, len(records))
		for _, cached := range records {
			record := &StreamRecord{
				ContentType: cached.ContentType,
				ID:          cached.ID,
				Season:      cached.Season,
				Episode:     cached.Episode,
				MetaInfo:    cached.MetaInfo,
				Torrent:     cached.Torrent,
				TitleInfo:   cached.TitleInfo,
				Prowlarr:    ts.prowlarrClient,
			}
			filtered = append(filtered, record)
		}

		// Use PersistResults for movies (with InfoHash optimization)
		// Note: Trakt always provides IMDB ID, so no extraction needed
		_, err := ts.torrentService.PersistResults("movie", imdbID, 0, 0, filtered)
		if err != nil {
			log.Warnf("Trakt Service: Persist movie failed: %v", err)
			return false
		}
		log.Infof("Trakt Service: Successfully cached torrents for %s", title)
		return true
	}

	// Fallback to direct database persistence if torrentService not available
	torrentData, err := json.Marshal(records)
	if err != nil {
		log.Errorf("Trakt Service: Failed to serialize torrents for %s: %v", title, err)
		return false
	}

	// Get year from first record's MetaInfo, or fetch from Cinemeta if not available
	// Use parameter year if available, otherwise try to get from records or Cinemeta
	cachedYear := year
	if cachedYear == 0 && len(records) > 0 && records[0].MetaInfo != nil {
		cachedYear = records[0].MetaInfo.FromYear
	}
	if cachedYear == 0 && ts.cinemetaClient != nil && imdbID != "" {
		metaInfo, metaErr := ts.cinemetaClient.GetMovieById(imdbID)
		if metaErr == nil && metaInfo != nil {
			cachedYear = metaInfo.FromYear
		}
	}

	// Store in database for caching
	if ts.database != nil {
		err = ts.database.SetTorrentResultsWithYear(cacheKey, imdbID, title, "movie", cachedYear, torrentData)
	} else {
		err = fmt.Errorf("database unavailable")
	}
	if err != nil {
		log.Errorf("Trakt Service: Failed to cache torrents for %s: %v", title, err)
		return false
	}

	log.Infof("Trakt Service: Cached %d torrents for %s (fallback)", len(records), title)

	// Skip manual WAL checkpoint - handled by background scheduler every 5 minutes
	return true
}

// preCacheShowSeasons implements multi-tier season caching strategy with episode-specific caching
func (ts *TraktService) preCacheShowSeasons(imdbID, title, showType string, year int) int {
	if ts.prowlarrClient == nil {
		return 0
	}

	if !ts.IsConfigured() {
		log.Warnf("Trakt Service: Cannot pre-cache seasons for %s (%s) - Trakt not configured", title, imdbID)
		return 0
	}

	log.Infof("Trakt Service: Pre-caching seasons with episode-specific strategy for %s show: %s (%s)", showType, title, imdbID)

	seasonsToCache := ts.determineSeasonStrategyWithIMDB(imdbID, title, showType)
	successCount := 0

	// Pre-cache entire series at once - store ALL torrents, filter on-demand
	success := ts.preCacheShowEntireSeriesWithYear(imdbID, title, year)
	if success {
		successCount = len(seasonsToCache) // Count all seasons as successful
		log.Infof("Trakt Service: Successfully pre-cached entire series %s (all seasons)", title)
	} else {
		log.Warnf("Trakt Service: Failed to pre-cache series %s", title)
	}

	log.Infof("Trakt Service: Season pre-cache summary for %s - %d successful, %d failed out of %d total seasons",
		title, successCount, len(seasonsToCache)-successCount, len(seasonsToCache))
	return successCount
}

// PreCacheEntireSeries pre-caches entire series (public wrapper for on-demand caching)
func (ts *TraktService) PreCacheEntireSeries(imdbID, title string) bool {
	// Backward-compat wrapper uses unknown year
	return ts.preCacheShowEntireSeriesWithYear(imdbID, title, 0)
}

// preCacheShowEntireSeriesWithYear pre-caches entire series at once - stores ALL torrents, filters on-demand
func (ts *TraktService) preCacheShowEntireSeriesWithYear(imdbID, title string, year int) bool {
	if ts.prowlarrClient == nil {
		log.Warnf("Trakt Service: Cannot pre-cache series %s - Prowlarr not configured", title)
		return false
	}

	// Check if entire series is already cached and FRESH
	cacheKey := fmt.Sprintf("series_%s", imdbID)
	if ts.database != nil {
		// Check cache age - refresh if older than 7 days to capture new torrents/episodes
		if cacheAge, err := ts.database.GetTorrentCacheAge(cacheKey); err == nil {
			if cacheAge < 30*24 { // Less than 30 days old
				log.Debugf("Trakt Service: Series %s (%s) cached %.1f hours ago, skipping (fresh)", title, imdbID, cacheAge)
				return true
			}
			log.Infof("Trakt Service: Series %s (%s) cached %.1f days ago, refreshing to get new episodes/torrents", title, imdbID, cacheAge/24)
		}
	}

	log.Infof("Trakt Service: Pre-caching entire series %s (%s) - storing all seasons", title, imdbID)

	// Use EpisodeDiscoveryService for efficient cached search
	var allTorrents []*prowlarr.Torrent
	if ts.episodeDiscoveryService != nil {
		log.Debugf("Trakt Service: Using EpisodeDiscoveryService for series %s", title)
		torrents, err := ts.episodeDiscoveryService.GetSeriesSearchResults(imdbID)
		if err != nil {
			log.Errorf("Trakt Service: Failed to get series results from EpisodeDiscoveryService for %s: %v", title, err)
			return false
		}
		allTorrents = torrents
	} else {
		// Fallback to direct Prowlarr search if EpisodeDiscoveryService not available
		log.Debugf("Trakt Service: EpisodeDiscoveryService not available, using direct Prowlarr search for %s", title)

		// Note: Series caching uses episode-specific keys (series:imdbID:season:episode)
		// so we don't check for a single series cache key here

		// Use improved search query with year (if available) for better precision
		searchQuery := ts.buildImprovedSearchQuery(title, year)

		// Get all indexers and search each one for series
		allIndexers, err := ts.prowlarrClient.GetAllIndexers()
		if err != nil {
			log.Errorf("Trakt: Failed to get indexers: %v", err)
			return false
		}

		allSeriesTorrents := make([]*prowlarr.Torrent, 0)
		for _, indexer := range allIndexers {
			indexerTorrents, searchErr := ts.prowlarrClient.SearchSeriesTorrents(indexer, searchQuery)
			if searchErr != nil {
				log.Warnf("Trakt: Failed to search indexer %s: %v", indexer.Name, searchErr)
				continue
			}
			allSeriesTorrents = append(allSeriesTorrents, indexerTorrents...)
		}
		results := allSeriesTorrents
		allTorrents = results
	}

	if len(allTorrents) == 0 {
		log.Warnf("Trakt Service: No torrents found for series %s", title)
		return false
	}

	log.Infof("Trakt Service: Found %d total torrents for series %s, caching per-episode", len(allTorrents), title)

	// Cache ALL torrents under a single series cache key - filtering will be done on-demand
	// cacheKey already defined above for cache check
	success := ts.cacheAllSeriesTorrents(allTorrents, imdbID, title, year)

	if success {
		log.Infof("Trakt Service: Successfully cached %d torrents for entire series %s", len(allTorrents), title)
	} else {
		log.Warnf("Trakt Service: Failed to cache torrents for series %s", title)
	}

	return success
}

// cacheAllSeriesTorrents caches all torrents for a series under a single cache key
func (ts *TraktService) cacheAllSeriesTorrents(torrents []*prowlarr.Torrent, imdbID, title string, year int) bool {
	if ts.database == nil {
		log.Warnf("Trakt Service: Cannot cache torrents - database not available")
		return false
	}

	log.Debugf("Trakt Service: Caching %d torrents for series %s, filtering per episode", len(torrents), title)

	// Convert to records and group by episode
	episodeGroups := make(map[string][]appmodel.CachedStreamRecord)
	skippedSeasonPacks := 0
	for _, torrent := range torrents {
		titleInfo := titleparser.Parse(torrent.Title)
		season, episode := ts.extractSeasonEpisodeFromTitle(torrent.Title)

		// Fallback to titleInfo if extractSeasonEpisodeFromTitle failed
		if (season == 0 || episode == 0) && titleInfo != nil {
			if titleInfo.FromSeason > 0 {
				season = titleInfo.FromSeason
			}
			if titleInfo.Episode > 0 {
				episode = titleInfo.Episode
			}
		}

		// Skip season packs or torrents without episode info (episode=0)
		// These cannot be played in Stremio which requires specific episodes
		if season == 0 || episode == 0 {
			skippedSeasonPacks++
			continue
		}

		record := appmodel.CachedStreamRecord{
			ContentType: "series",
			ID:          imdbID,
			Season:      season,
			Episode:     episode,
			MetaInfo: &appmodel.MetaInfo{
				Name:     title,
				FromYear: 2000,
				ToYear:   2030,
			},
			Torrent:   torrent,
			TitleInfo: titleInfo,
		}

		episodeKey := fmt.Sprintf("S%02dE%02d", season, episode)
		episodeGroups[episodeKey] = append(episodeGroups[episodeKey], record)
	}

	if skippedSeasonPacks > 0 {
		log.Infof("Trakt Service: Skipped %d season packs/ambiguous torrents for %s (no episode info)", skippedSeasonPacks, title)
	}

	torrentsAfterGrouping := 0
	for _, records := range episodeGroups {
		torrentsAfterGrouping += len(records)
	}

	log.Debugf("Trakt Service: Grouped %d torrents into %d episodes for %s (skipped %d season packs)",
		torrentsAfterGrouping, len(episodeGroups), title, skippedSeasonPacks)

	// Apply user-defined filtering for each episode instead of hardcoded top 10 limit
	// For pre-cache, use base pipeline directly since we're already grouped by episode
	// (SeriesFilteringPipeline would re-group unnecessarily)
	episodeFilteredGroups := make(map[string][]appmodel.CachedStreamRecord)
	totalFiltered := 0
	episodesWithRecords := 0
	for episodeKey, episodeRecords := range episodeGroups {
		// Apply smart validation: IMDB match (most reliable) + less strict title matching
		// Same pattern as on-demand for consistency
		validRecords := ts.validateRecordsWithSmartMatching(episodeRecords, title, imdbID, "series", year)

		if len(validRecords) == 0 {
			log.Debugf("Trakt Service: %s - no valid records after validation (%d input)", episodeKey, len(episodeRecords))
			continue
		}

		// Use base pipeline directly (not series pipeline) since records are already grouped by episode
		var filtered []appmodel.CachedStreamRecord

		if ts.seriesPipeline != nil && ts.seriesPipeline.basePipeline != nil {
			// Extract season/episode from first record for ContentID
			season := validRecords[0].Season
			episode := validRecords[0].Episode
			if season == 0 && validRecords[0].TitleInfo != nil {
				season = validRecords[0].TitleInfo.FromSeason
			}
			if episode == 0 && validRecords[0].TitleInfo != nil {
				episode = validRecords[0].TitleInfo.Episode
			}

			options := PreCachingOptions()
			options.ContentType = "series"
			if imdbID != "" && season > 0 && episode > 0 {
				options.ContentID = fmt.Sprintf("%s_%d_%d", imdbID, season, episode)
			} else {
				options.ContentID = imdbID
			}
			options.LogFiltering = true

			// Ensure options.TopN uses the same value that PersistResultsByEpisode will use
			// This ensures consistency between filtering and persistence
			cacheKey := fmt.Sprintf("series_%s_%d_%d", imdbID, season, episode)
			if ts.torrentService != nil && ts.torrentService.cacheService != nil {
				// Get the pruneTopN that PersistResultsByEpisode will use
				top, _, _ := ts.torrentService.cacheService.getPruneConfigForCacheKey(cacheKey)
				if top > 0 {
					options.TopN = top
					log.Debugf("Trakt Service: Using pruneTopN=%d from CacheService for %s %s (to match PersistResultsByEpisode)", top, episodeKey, title)
				}
			}

			// Use base pipeline directly (skip episode grouping in SeriesFilteringPipeline)
			filtered, _ = ts.seriesPipeline.basePipeline.ProcessCachedStreamRecords(validRecords, options)

			// If all filtered out, apply fallback for pre-cache
			if len(filtered) == 0 && len(validRecords) > 0 {
				// Get pruneTopN from user settings for fallback
				topN := 5 // Default fallback
				if ts.userData != nil {
					if v := ts.userData.GetPruneTopN(); v != "" {
						if n, err := strconv.Atoi(v); err == nil && n > 0 {
							topN = n
						}
					}
				}
				log.Debugf("Trakt Service: %s - all records filtered out, using fallback (top %d)", episodeKey, topN)
				// Get top N by seeders as fallback
				sort.Slice(validRecords, func(i, j int) bool {
					if validRecords[i].Torrent != nil && validRecords[j].Torrent != nil {
						return validRecords[i].Torrent.Seeders > validRecords[j].Torrent.Seeders
					}
					return false
				})
				if len(validRecords) < topN {
					topN = len(validRecords)
				}
				filtered = validRecords[:topN]
				log.Debugf("Trakt Service: %s fallback returned %d records", episodeKey, len(filtered))
			}
		} else {
			// No pipeline available, use all valid records
			filtered = validRecords
			log.Debugf("Trakt Service: %s - no pipeline available, using all %d valid records", episodeKey, len(filtered))
		}

		episodeFilteredGroups[episodeKey] = filtered
		totalFiltered += len(filtered)
		if len(filtered) > 0 {
			episodesWithRecords++
		}
		if len(episodeRecords) > len(filtered) {
			log.Debugf("Trakt Service: %s filtered %d → %d torrents", episodeKey, len(episodeRecords), len(filtered))
		}
	}

	log.Infof("Trakt Service: Series %s: %d episodes with torrents, %d episodes cached, filtered %d → %d torrents (skipped %d season packs)",
		title, len(episodeGroups), episodesWithRecords, torrentsAfterGrouping, totalFiltered, skippedSeasonPacks)

	// Pipeline already filtered, sorted, and pruned to topN per episode - use results as-is
	episodeRecordsWithHash := make(map[string][]appmodel.CachedStreamRecord)

	for episodeKey, episodeRecords := range episodeFilteredGroups {
		if len(episodeRecords) == 0 {
			continue
		}

		// Pipeline already sorted and pruned - use episode records as-is
		sortedRecords := episodeRecords

		// Fetch InfoHash for all records (pipeline already pruned to topN)
		// Use parallel fetching for pre-cache (background process, can afford more load)
		recordsWithInfoHash := make([]appmodel.CachedStreamRecord, 0, len(sortedRecords))

		// Collect records that need InfoHash fetching
		recordsToFetch := make([]*appmodel.CachedStreamRecord, 0, len(sortedRecords))
		for i := 0; i < len(sortedRecords); i++ {
			if sortedRecords[i].Torrent.InfoHash != "" {
				recordsWithInfoHash = append(recordsWithInfoHash, sortedRecords[i])
			} else {
				recordsToFetch = append(recordsToFetch, &sortedRecords[i])
			}
		}

		// Fetch InfoHash in parallel for remaining records
		if len(recordsToFetch) > 0 && ts.prowlarrClient != nil {
			var wg sync.WaitGroup
			sem := make(chan struct{}, 5) // Max 5 concurrent fetches

			for i := range recordsToFetch {
				wg.Add(1)
				go func(record *appmodel.CachedStreamRecord) {
					defer wg.Done()
					sem <- struct{}{}
					defer func() { <-sem }()

					enriched, err := ts.prowlarrClient.FetchInfoHash(record.Torrent)
					if err == nil && enriched.InfoHash != "" {
						record.Torrent.InfoHash = enriched.InfoHash
						record.Torrent.MagnetUri = enriched.MagnetUri
					}
				}(recordsToFetch[i])
			}

			wg.Wait()

			// Collect successfully fetched records
			for _, record := range recordsToFetch {
				if record.Torrent.InfoHash != "" {
					recordsWithInfoHash = append(recordsWithInfoHash, *record)
				}
			}
		}

		if len(recordsWithInfoHash) > 0 {
			episodeRecordsWithHash[episodeKey] = recordsWithInfoHash
		}
	}

	log.Infof("Trakt Service: InfoHash fetching completed - %d episodes have records with InfoHash (pipeline already pruned to topN)",
		len(episodeRecordsWithHash))

	// Store each episode using PersistResultsByEpisode (with InfoHash optimization)
	// Convert all episodes to StreamRecord format
	if ts.torrentService != nil {
		allFilteredRecords := make([]*StreamRecord, 0)
		recordsWithSeasonEpisode := 0
		for _, episodeRecords := range episodeRecordsWithHash {
			for _, cached := range episodeRecords {
				// Ensure season/episode are properly set
				season := cached.Season
				episode := cached.Episode
				if season == 0 && cached.TitleInfo != nil {
					season = cached.TitleInfo.FromSeason
				}
				if episode == 0 && cached.TitleInfo != nil {
					episode = cached.TitleInfo.Episode
				}

				if season > 0 && episode > 0 {
					recordsWithSeasonEpisode++
				} else {
					log.Debugf("Trakt Service: Skipping record without season/episode info for %s", title)
				}

				record := &StreamRecord{
					ContentType: cached.ContentType,
					ID:          cached.ID,
					Season:      season,
					Episode:     episode,
					MetaInfo:    cached.MetaInfo,
					Torrent:     cached.Torrent,
					TitleInfo:   cached.TitleInfo,
					Prowlarr:    ts.prowlarrClient,
				}
				allFilteredRecords = append(allFilteredRecords, record)
			}
		}

		if len(allFilteredRecords) > 0 {
			log.Debugf("Trakt Service: Passing %d records to PersistResultsByEpisode for %s (%d with valid season/episode)",
				len(allFilteredRecords), title, recordsWithSeasonEpisode)

			// Use PersistResultsByEpisode for series (episode grouping + InfoHash optimization)
			// Note: Trakt always provides IMDB ID, so no extraction needed
			_, err := ts.torrentService.PersistResultsByEpisode("series", imdbID, allFilteredRecords)
			if err != nil {
				log.Warnf("Trakt Service: Persist by episode failed for %s: %v (will fallback to direct persistence)", title, err)
				// Don't return false here - fall through to fallback
			} else {
				log.Infof("Trakt Service: Successfully cached torrents for series %s using PersistResultsByEpisode", title)
				return true
			}
		} else {
			log.Warnf("Trakt Service: No filtered records to persist for %s", title)
		}
	}

	// Fallback to direct database persistence if torrentService not available
	successCount := 0
	failCount := 0

	for episodeKey, episodeRecords := range episodeRecordsWithHash {
		if len(episodeRecords) == 0 {
			continue
		}

		// Extract season/episode from first record (all in group have same season/episode)
		season := episodeRecords[0].Season
		episode := episodeRecords[0].Episode

		// Create episode-specific cache key: series_tt1234567_1_1
		episodeCacheKey := fmt.Sprintf("series_%s_%d_%d", imdbID, season, episode)

		// Get year from first record's MetaInfo, or fetch from Cinemeta if not available
		year := 0
		if len(episodeRecords) > 0 && episodeRecords[0].MetaInfo != nil {
			year = episodeRecords[0].MetaInfo.FromYear
		}
		if year == 0 && ts.cinemetaClient != nil && imdbID != "" {
			metaInfo, err := ts.cinemetaClient.GetSeriesById(imdbID)
			if err == nil && metaInfo != nil {
				year = metaInfo.FromYear
			}
		}

		// Serialize and store episode torrents
		torrentData, err := json.Marshal(episodeRecords)
		if err != nil {
			log.Errorf("Trakt Service: Failed to serialize %s torrents for %s: %v", episodeKey, title, err)
			failCount++
			continue
		}

		err = ts.database.SetTorrentResultsWithYear(episodeCacheKey, imdbID, fmt.Sprintf("%s S%02dE%02d", title, season, episode), "series", year, torrentData)
		if err != nil {
			log.Errorf("Trakt Service: Failed to cache %s torrents for %s: %v", episodeKey, title, err)
			failCount++
			continue
		}

		successCount++
		log.Debugf("Trakt Service: Cached %d torrents for %s %s (fallback)", len(episodeRecords), title, episodeKey)
	}

	log.Infof("Trakt Service: Successfully cached %d episodes for series %s (%d succeeded, %d failed) (fallback)",
		successCount+failCount, title, successCount, failCount)

	// Skip manual WAL checkpoint - handled by background scheduler every 5 minutes
	return successCount > 0
}

// extractSeasonEpisodeFromTitle extracts season and episode numbers from torrent title
func (ts *TraktService) extractSeasonEpisodeFromTitle(title string) (season int, episode int) {
	// Try SxxExx format first
	if matches := regexp.MustCompile(`(?i)S(\d{1,2})[-.]?E(\d{1,2})`).FindStringSubmatch(title); len(matches) >= 3 {
		if s, err := strconv.Atoi(matches[1]); err == nil {
			season = s
		}
		if e, err := strconv.Atoi(matches[2]); err == nil {
			episode = e
		}
		return season, episode
	}

	// Try "Season X Episode Y" format
	if matches := regexp.MustCompile(`(?i)Season\s+(\d{1,2})\s+Episode\s+(\d{1,2})`).FindStringSubmatch(title); len(matches) >= 3 {
		if s, err := strconv.Atoi(matches[1]); err == nil {
			season = s
		}
		if e, err := strconv.Atoi(matches[2]); err == nil {
			episode = e
		}
		return season, episode
	}

	// Try season-only format
	if matches := regexp.MustCompile(`(?i)S(\d{1,2})\b`).FindStringSubmatch(title); len(matches) >= 2 {
		if s, err := strconv.Atoi(matches[1]); err == nil {
			season = s
		}
		return season, 0 // Episode unknown
	}

	if matches := regexp.MustCompile(`(?i)Season\s+(\d{1,2})\b`).FindStringSubmatch(title); len(matches) >= 2 {
		if s, err := strconv.Atoi(matches[1]); err == nil {
			season = s
		}
		return season, 0 // Episode unknown
	}

	return 0, 0 // No season/episode found
}

// determineSeasonStrategyWithIMDB decides which seasons to cache using IMDB ID for dynamic season count
func (ts *TraktService) determineSeasonStrategyWithIMDB(imdbID, title, showType string) []int {
	// With whole-series caching, we cache all available seasons at once
	// No need for progressive day-based caching since we get everything in one search
	var seasons []int

	// Cache all available seasons (up to a reasonable limit)
	maxSeasons := 8 // Reasonable limit for most series
	switch showType {
	case "trending":
		maxSeasons = 5 // Trending shows get fewer seasons
	case "popular":
		maxSeasons = 10 // Popular shows get more seasons
	}

	// Add seasons 1 through maxSeasons
	for season := 1; season <= maxSeasons; season++ {
		seasons = append(seasons, season)
	}

	// Use IMDB ID to get actual season count from CineMeta and adjust
	seasons = ts.adjustForKnownSeriesWithIMDB(imdbID, title, seasons)

	log.Infof("Trakt Service: Whole-series caching strategy for %s (%s): caching %d seasons at once",
		title, showType, len(seasons))
	return seasons
}

// adjustForKnownSeriesWithIMDB adjusts season list using IMDB ID to get actual season count from CineMeta
func (ts *TraktService) adjustForKnownSeriesWithIMDB(imdbID, title string, seasons []int) []int {
	// Get actual season count from CineMeta using IMDB ID
	maxSeasons := ts.getSeriesSeasonCountFromIMDB(imdbID, title)

	// If we couldn't get season count from CineMeta, use intelligent defaults
	if maxSeasons == 0 {
		// Most shows have 1-8 seasons, with very few having more than 10
		maxSeasons = 8 // Conservative default

		// If we're requesting many seasons, allow more (for long-running series)
		if len(seasons) > 6 {
			maxSeasons = 12 // Allow up to 12 seasons for long-running series
		}
	}

	log.Debugf("Trakt Service: Adjusting seasons for %s (%s) - limiting to %d seasons (requested: %v)", title, imdbID, maxSeasons, seasons)
	return filterSeasons(seasons, maxSeasons)
}

// getSeriesSeasonCountFromIMDB gets the actual season count for a series from CineMeta using IMDB ID
func (ts *TraktService) getSeriesSeasonCountFromIMDB(imdbID, title string) int {
	if ts.cinemetaClient == nil {
		log.Debugf("Trakt Service: CineMeta client not available for season count lookup")
		return 0
	}

	if imdbID == "" {
		log.Debugf("Trakt Service: No IMDB ID provided for season count lookup")
		return 0
	}

	// Query CineMeta for series information using IMDB ID
	metaInfo, err := ts.cinemetaClient.GetSeriesById(imdbID)
	if err != nil {
		log.Debugf("Trakt Service: Failed to get series info from CineMeta for %s (%s): %v", title, imdbID, err)
		return 0
	}

	if metaInfo == nil {
		log.Debugf("Trakt Service: No metadata returned from CineMeta for %s (%s)", title, imdbID)
		return 0
	}

	// Extract season count from year range or other metadata
	// CineMeta returns year as "2011–2019" for series
	seasonCount := ts.estimateSeasonCountFromYears(metaInfo.FromYear, metaInfo.ToYear)

	log.Infof("Trakt Service: Retrieved season count for %s (%s): %d seasons (years: %d-%d)",
		title, imdbID, seasonCount, metaInfo.FromYear, metaInfo.ToYear)

	return seasonCount
}

// estimateSeasonCountFromYears estimates season count based on year range
func (ts *TraktService) estimateSeasonCountFromYears(fromYear, toYear int) int {
	if fromYear == 0 || toYear == 0 {
		return 0
	}

	// Estimate seasons based on year span
	yearSpan := toYear - fromYear + 1

	// Most shows have 1 season per year, but some have multiple seasons per year
	// Use a conservative estimate
	if yearSpan <= 1 {
		return 1
	} else if yearSpan <= 3 {
		return yearSpan // 1 season per year
	} else if yearSpan <= 6 {
		return yearSpan + 1 // Some shows have multiple seasons per year
	} else {
		// For very long-running shows, cap at reasonable number
		return minInt(yearSpan+2, 15) // Cap at 15 seasons
	}
}

// minInt returns the minimum of two integers
func minInt(a, b int) int {
	if a < b {
		return a
	}
	return b
}

// filterSeasons removes season numbers that exceed the show's total seasons
func filterSeasons(seasons []int, maxSeasons int) []int {
	var filtered []int
	for _, season := range seasons {
		if season <= maxSeasons {
			filtered = append(filtered, season)
		}
	}
	return filtered
}

// StreamRecord represents a stream record for caching

// PrecacheCollection holds collected titles from all sources before precaching
type PrecacheCollection struct {
	Movies map[string]*trakt.TraktMovie // Key: IMDB ID
	Shows  map[string]*trakt.TraktShow  // Key: IMDB ID
}

// NewPrecacheCollection creates a new empty precache collection
func NewPrecacheCollection() *PrecacheCollection {
	return &PrecacheCollection{
		Movies: make(map[string]*trakt.TraktMovie),
		Shows:  make(map[string]*trakt.TraktShow),
	}
}

// AddMovie adds a movie to the collection, deduplicating by IMDB ID
func (pc *PrecacheCollection) AddMovie(movie *trakt.TraktMovie) {
	if movie == nil || movie.IDs.IMDB == "" {
		return
	}
	pc.Movies[movie.IDs.IMDB] = movie
}

// AddShow adds a show to the collection, deduplicating by IMDB ID
func (pc *PrecacheCollection) AddShow(show *trakt.TraktShow) {
	if show == nil || show.IDs.IMDB == "" {
		return
	}
	pc.Shows[show.IDs.IMDB] = show
}

// PrecacheServices interface for services that can collect titles
type PrecacheServices interface {
	CollectMovies(*PrecacheCollection)
	CollectShows(*PrecacheCollection)
}

// RunNightlyPreCaching runs the nightly pre-caching process with improved efficiency
// It collects titles from all sources first, then precaches them (movies first, then series)
func (ts *TraktService) RunNightlyPreCaching(services ...PrecacheServices) {
	ts.precacheMutex.Lock()

	log.Infof("Trakt Service: RunNightlyPreCaching entered (running=%v, startedAt=%v)", ts.precacheRunning, ts.precacheStartTime)

	// Check if precache is actually running (not just stale lock)
	if ts.precacheRunning {
		// Check if lock is stale (held for more than 6 hours - precache should never take that long)
		if time.Since(ts.precacheStartTime) > 6*time.Hour {
			log.Warnf("Trakt Service: Detected stale precache lock (held for %v), releasing and starting new run", time.Since(ts.precacheStartTime))
			ts.precacheRunning = false
			log.Info("Trakt Service: RunNightlyPreCaching stale lock cleared, proceeding with new run")
		} else {
			ts.precacheMutex.Unlock()
			log.Warnf("Trakt Service: Nightly pre-caching already in progress, skipping this run to avoid concurrent execution (held for %v)", time.Since(ts.precacheStartTime))
			return
		}
	}

	// Mark precache as running
	ts.precacheRunning = true
	ts.precacheStartTime = time.Now()
	log.Infof("Trakt Service: RunNightlyPreCaching marked as running (startedAt=%v)", ts.precacheStartTime)

	// Ensure we clear the running flag when done - set up defer BEFORE unlocking
	defer func() {
		log.Info("Trakt Service: RunNightlyPreCaching defer executing - clearing running flag")
		ts.precacheMutex.Lock()
		ts.precacheRunning = false
		log.Info("Trakt Service: RunNightlyPreCaching running flag cleared")
		ts.precacheMutex.Unlock()
		// Add panic recovery to ensure cleanup completes even if logging fails
		if r := recover(); r != nil {
			log.Errorf("Trakt Service: Panic in precache cleanup defer: %v", r)
			// Force unlock if we panicked during unlock
			ts.precacheMutex.Unlock()
		}
	}()

	ts.precacheMutex.Unlock()

	log.Info("Trakt Service: Starting nightly pre-caching run")
	startTime := time.Now()

	if !ts.IsConfigured() {
		log.Info("Trakt Service: Skipping nightly pre-caching - Trakt not configured")
		return
	}

	// Warm Trakt cache first (trending/popular metadata) before running precache
	log.Info("Trakt Service: Warming Trakt cache before nightly precache...")
	ts.WarmTraktCache()

	// STEP 1: Collect all titles from all sources
	log.Info("Trakt Service: Step 1 - Collecting titles from all sources...")
	collection := NewPrecacheCollection()

	// Collect from Trakt
	moviesBefore := len(collection.Movies)
	showsBefore := len(collection.Shows)
	ts.CollectMovies(collection)
	ts.CollectShows(collection)
	traktMovies := len(collection.Movies) - moviesBefore
	traktShows := len(collection.Shows) - showsBefore
	log.Infof("Trakt Service: Collected %d movies and %d shows from Trakt", traktMovies, traktShows)

	// Collect from additional services
	log.Infof("Trakt Service: Processing %d additional services for collection", len(services))
	for i, svc := range services {
		if svc != nil {
			log.Infof("Trakt Service: Collecting from service %d/%d", i+1, len(services))
			moviesBefore = len(collection.Movies)
			showsBefore = len(collection.Shows)
			svc.CollectMovies(collection)
			svc.CollectShows(collection)
			addedMovies := len(collection.Movies) - moviesBefore
			addedShows := len(collection.Shows) - showsBefore
			log.Infof("Trakt Service: Collected %d movies and %d shows from additional service %d (after deduplication)", addedMovies, addedShows, i+1)
		} else {
			log.Warnf("Trakt Service: Skipping nil service %d/%d in collection", i+1, len(services))
		}
	}

	log.Infof("Trakt Service: Total collected %d unique movies and %d unique shows (after deduplication)", len(collection.Movies), len(collection.Shows))

	// STEP 2: Precache movies first
	log.Info("Trakt Service: Step 2 - Pre-caching movies...")
	movieList := make([]*trakt.TraktMovie, 0, len(collection.Movies))
	for _, movie := range collection.Movies {
		movieList = append(movieList, movie)
	}
	ts.preCacheMoviesFromListWithForce(movieList, "nightly precache movies", false)

	// STEP 3: Precache shows after movies
	log.Info("Trakt Service: Step 3 - Pre-caching shows...")
	showList := make([]*trakt.TraktShow, 0, len(collection.Shows))
	for _, show := range collection.Shows {
		showList = append(showList, show)
	}
	ts.preCacheShowsFromListWithForce(showList, "nightly", "nightly precache shows", false)

	duration := time.Since(startTime)
	log.Infof("Trakt Service: Nightly pre-caching completed in %v", duration)

	// Get and log cache statistics
	if ts.traktCache != nil {
		stats := ts.traktCache.GetCacheStats()
		log.Infof("Trakt Service: Cache statistics after pre-cache - %v", stats)
	}

	// Trigger comprehensive Full DB Prune after nightly precache completes
	// Use the same endpoint as the settings UI button (/cache/prune-apply)
	log.Info("Trakt Service: Triggering comprehensive Full DB Prune after nightly precache")

	// Create a channel to wait for the prune job to complete
	pruneDone := make(chan error, 1)

	// Use worker pool to make HTTP request to the prune endpoint
	job := utils.NewSimpleJob("full_db_prune", func() error {
		defer func() {
			if r := recover(); r != nil {
				log.Errorf("Trakt Service: Panic in Full DB Prune HTTP request: %v", r)
				pruneDone <- r.(error)
			}
		}()

		log.Info("Trakt Service: Making HTTP request to /cache/prune-apply endpoint")

		// Make HTTP request to the same endpoint the UI button uses
		// This ensures we use exactly the same logic and configuration
		resp, err := http.Post("http://localhost:7000/cache/prune-apply", "application/json", nil)
		if err != nil {
			log.Errorf("Trakt Service: Failed to call /cache/prune-apply endpoint: %v", err)
			pruneDone <- err
			return err
		}
		defer resp.Body.Close()

		if resp.StatusCode != 202 {
			err := fmt.Errorf("prune endpoint returned status %d", resp.StatusCode)
			log.Errorf("Trakt Service: %v", err)
			pruneDone <- err
			return err
		}

		log.Info("Trakt Service: Full DB Prune HTTP request completed successfully")
		pruneDone <- nil
		return nil
	}, nil)

	if err := ts.workerPool.SubmitJob(job); err != nil {
		log.Errorf("Trakt Service: Failed to submit Full DB Prune HTTP request job: %v", err)
	} else {
		log.Info("Trakt Service: Full DB Prune HTTP request job submitted successfully to worker pool")

		// Wait for the prune job to complete before declaring nightly precache as fully finished
		log.Info("Trakt Service: Waiting for Full DB Prune to complete...")
		pruneErr := <-pruneDone
		if pruneErr != nil {
			log.Errorf("Trakt Service: Full DB Prune completed with error: %v", pruneErr)
		} else {
			log.Info("Trakt Service: Full DB Prune completed successfully")
		}
	}

	log.Info("Trakt Service: Nightly precache process (including prune) fully completed")
}

// StartNightlyPreCaching starts the nightly pre-caching scheduler
func (ts *TraktService) StartNightlyPreCaching() {
	if ts.prowlarrClient == nil {
		log.Info("Trakt Service: Prowlarr client not available, skipping pre-caching")
		return
	}

	if !ts.IsConfigured() {
		log.Info("Trakt Service: Trakt not configured, skipping pre-caching")
		return
	}

	ts.backgroundOnce.Do(func() {
		stopCh := make(chan struct{})
		ts.backgroundStopFn = func() {
			close(stopCh)
		}

		log.Info("Trakt Service: Starting nightly pre-caching scheduler")

		go ts.runNightlyScheduler(stopCh)
	})
}

func (ts *TraktService) runNightlyScheduler(stopCh <-chan struct{}) {
	now := time.Now()
	next2AM := time.Date(now.Year(), now.Month(), now.Day()+1, 2, 0, 0, 0, now.Location())
	if now.Hour() < 2 {
		next2AM = time.Date(now.Year(), now.Month(), now.Day(), 2, 0, 0, 0, now.Location())
	}

	delay := time.Until(next2AM)
	log.Infof("Trakt Service: Next pre-caching scheduled for %v (in %v)", next2AM.Format("2006-01-02 15:04:05"), delay)

	select {
	case <-time.After(delay):
		ts.RunNightlyPreCaching()
	case <-stopCh:
		log.Info("Trakt Service: Nightly pre-caching scheduler stopped before first run")
		return
	}

	ticker := time.NewTicker(24 * time.Hour)
	defer ticker.Stop()

	for {
		select {
		case <-ticker.C:
			ts.RunNightlyPreCaching()
		case <-stopCh:
			log.Info("Trakt Service: Nightly pre-caching scheduler stopped")
			return
		}
	}
}

func (ts *TraktService) StopNightlyPreCaching() {
	if ts.backgroundStopFn != nil {
		ts.backgroundStopFn()
		ts.backgroundStopFn = nil
		ts.backgroundOnce = sync.Once{}
	}
}

// GetWorkerPoolStats returns worker pool statistics for monitoring
func (ts *TraktService) GetWorkerPoolStats() map[string]interface{} {
	if ts.workerPool == nil {
		return map[string]interface{}{
			"error": "worker pool not initialized",
		}
	}
	return ts.workerPool.GetStats()
}

// TraktMovie represents a movie from Trakt
type TraktMovie struct {
	IMDBID string `json:"imdb_id"`
	Title  string `json:"title"`
	Year   int    `json:"year"`
}

// TraktShow represents a show from Trakt
type TraktShow struct {
	IMDBID      string `json:"imdb_id"`
	Title       string `json:"title"`
	Year        int    `json:"year"`
	SeasonCount int    `json:"season_count"`
}

// preCacheMoviesFromListWithForce pre-caches movies from a list with optional force refresh
func (ts *TraktService) preCacheMoviesFromListWithForce(movies []*trakt.TraktMovie, label string, forceRefresh bool) {
	count := 0
	failed := 0
	skipped := 0
	refreshed := 0

	for _, movie := range movies {
		if movie.IDs.IMDB == "" {
			log.Warnf("Trakt Service: Skipping movie without IMDB ID: %s", movie.Title)
			failed++
			continue
		}

		// Check cache age before attempting precache
		cacheKey := fmt.Sprintf("movie_%s", movie.IDs.IMDB)
		if !forceRefresh && ts.database != nil {
			if cacheAge, err := ts.database.GetTorrentCacheAge(cacheKey); err == nil {
				if cacheAge < 30*24 {
					log.Debugf("Trakt Service: %s - Skipping %s (cached %.1f hours ago, fresh)", label, movie.Title, cacheAge)
					skipped++
					continue
				}
				log.Infof("Trakt Service: %s - Refreshing %s (cached %.1f days ago, stale)", label, movie.Title, cacheAge/24)
				refreshed++
			}
		}

		// If this item is stale, elevate to force refresh for this call
		effectiveForce := forceRefresh
		if !forceRefresh && ts.database != nil {
			if cacheAge, err := ts.database.GetTorrentCacheAge(cacheKey); err == nil {
				if cacheAge >= 30*24 {
					effectiveForce = true
				}
			}
		}

		if ts.preCacheMovieContentWithForce(movie.IDs.IMDB, movie.Title, movie.Year, effectiveForce) {
			count++
		} else {
			failed++
		}
		// Rate limiting: 500ms between requests
		time.Sleep(500 * time.Millisecond)
	}
	log.Infof("Trakt Service: %s pre-cache summary - %d total, %d skipped (fresh), %d refreshed (stale), %d new, %d failed",
		label, len(movies), skipped, refreshed, count-refreshed, failed)
}

// preCacheShowsFromListWithForce pre-caches shows from a list with optional force refresh
func (ts *TraktService) preCacheShowsFromListWithForce(shows []*trakt.TraktShow, showType, label string, forceRefresh bool) {
	count := 0
	failed := 0
	skipped := 0
	refreshed := 0

	for _, show := range shows {
		if show.IDs.IMDB == "" {
			log.Warnf("Trakt Service: Skipping show without IMDB ID: %s", show.Title)
			failed++
			continue
		}

		// Check cache age before attempting precache
		cacheKey := fmt.Sprintf("series_%s", show.IDs.IMDB)
		if !forceRefresh && ts.database != nil {
			if cacheAge, err := ts.database.GetTorrentCacheAge(cacheKey); err == nil {
				if cacheAge < 30*24 {
					log.Debugf("Trakt Service: %s - Skipping %s (cached %.1f hours ago, fresh)", label, show.Title, cacheAge)
					skipped++
					continue
				}
				log.Infof("Trakt Service: %s - Refreshing %s (cached %.1f days ago, stale)", label, show.Title, cacheAge/24)
				refreshed++
			}
		}

		if seasons := ts.preCacheShowSeasons(show.IDs.IMDB, show.Title, showType, show.Year); seasons > 0 {
			count++
		} else {
			failed++
		}
		// Rate limiting: 1 second between shows
		time.Sleep(1 * time.Second)
	}
	log.Infof("Trakt Service: %s pre-cache summary - %d total, %d skipped (fresh), %d refreshed (stale), %d new, %d failed",
		label, len(shows), skipped, refreshed, count-refreshed, failed)
}

// GetRealEpisodeCountForSeries gets the estimated total episode count for a series using only Trakt API
func (ts *TraktService) GetRealEpisodeCountForSeries(imdbID string) (int, error) {
	if imdbID == "" {
		return 0, fmt.Errorf("IMDB ID is required")
	}

	log.Debugf("Trakt Service: Getting estimated episode count for series %s using Trakt API", imdbID)

	// Use only Trakt API to get season count and estimate episode count
	if episodeCount, err := ts.getEpisodeCountFromTraktOnly(imdbID); err == nil && episodeCount > 0 {
		log.Debugf("Trakt Service: Got estimated episode count from Trakt for series %s: %d episodes", imdbID, episodeCount)
		return episodeCount, nil
	}

	log.Warnf("Trakt Service: Could not get episode count from Trakt for series %s", imdbID)
	return 0, fmt.Errorf("no episode count available from Trakt API")
}

// getEpisodeCountFromTraktOnly gets episode count using only Trakt API (no auth required)
func (ts *TraktService) getEpisodeCountFromTraktOnly(imdbID string) (int, error) {
	// Get season list from Trakt (works without auth)
	seasons, err := ts.getSeasonsFromTrakt(imdbID)
	if err != nil {
		return 0, fmt.Errorf("failed to get seasons from Trakt: %v", err)
	}

	if len(seasons) == 0 {
		return 0, fmt.Errorf("no seasons found for series %s", imdbID)
	}

	// Estimate episode count based on season count
	// This is a reasonable approximation since most TV shows have 8-24 episodes per season
	estimatedEpisodesPerSeason := 12 // Conservative estimate
	totalEstimatedEpisodes := len(seasons) * estimatedEpisodesPerSeason

	log.Debugf("Trakt Service: Estimated episode count for series %s: %d seasons × %d episodes = %d total episodes",
		imdbID, len(seasons), estimatedEpisodesPerSeason, totalEstimatedEpisodes)

	return totalEstimatedEpisodes, nil
}

// getSeasonsFromTrakt gets season list from Trakt API (works without authentication)
func (ts *TraktService) getSeasonsFromTrakt(imdbID string) ([]map[string]interface{}, error) {
	if ts.traktClient == nil {
		return nil, fmt.Errorf("trakt client not available")
	}

	log.Debugf("Trakt Service: Getting seasons from Trakt for IMDB ID: %s", imdbID)

	var seasons []map[string]interface{}
	resp, err := ts.traktClient.GetShowSeasons(imdbID)
	if err != nil {
		log.Errorf("Trakt Service: Failed to get seasons for %s: %v", imdbID, err)
		return nil, err
	}

	// Convert TraktSeason to map for easier processing
	for _, season := range resp {
		seasonMap := map[string]interface{}{
			"number": season.Number,
			"ids": map[string]interface{}{
				"trakt": season.IDs.Trakt,
				"tvdb":  season.IDs.TVDB,
				"tmdb":  season.IDs.TMDB,
			},
		}
		seasons = append(seasons, seasonMap)
	}

	log.Debugf("Trakt Service: Successfully fetched %d seasons for %s", len(seasons), imdbID)
	return seasons, nil
}

// PreCacheGenreMovies pre-caches movies by genre
func (ts *TraktService) PreCacheGenreMovies(genre string) {
	ts.preCacheGenreMoviesWithForce(genre, false)
}

// PreCacheGenreMoviesForce pre-caches movies by genre with force refresh
func (ts *TraktService) PreCacheGenreMoviesForce(genre string) {
	ts.preCacheGenreMoviesWithForce(genre, true)
}

// preCacheGenreMoviesWithForce pre-caches movies by genre with optional force refresh
func (ts *TraktService) preCacheGenreMoviesWithForce(genre string, forceRefresh bool) {
	log.Debugf("Trakt Service: Pre-caching %s movies%s", genre, map[bool]string{true: " (force refresh)", false: ""}[forceRefresh])

	if !ts.IsConfigured() {
		log.Warn("Trakt Service: Skipping genre movies pre-cache - Trakt not configured")
		return
	}

	if ts.traktCache == nil || ts.database == nil {
		log.Warn("Trakt Service: Skipping genre movies - PostgreSQL database not available")
		return
	}

	movies, err := ts.traktCache.GetMoviesByGenre(genre, 100)
	if err != nil {
		log.Errorf("Trakt Service: Failed to get %s movies: %v", genre, err)
		return
	}

	ts.preCacheMoviesFromListWithForce(movies, fmt.Sprintf("%s movies", genre), forceRefresh)
}

// PreCacheGenreShows pre-caches shows by genre
func (ts *TraktService) PreCacheGenreShows(genre string) {
	ts.preCacheGenreShowsWithForce(genre, false)
}

// PreCacheGenreShowsForce pre-caches shows by genre with force refresh
func (ts *TraktService) PreCacheGenreShowsForce(genre string) {
	ts.preCacheGenreShowsWithForce(genre, true)
}

// preCacheGenreShowsWithForce pre-caches shows by genre with optional force refresh
func (ts *TraktService) preCacheGenreShowsWithForce(genre string, forceRefresh bool) {
	log.Debugf("Trakt Service: Pre-caching %s shows%s", genre, map[bool]string{true: " (force refresh)", false: ""}[forceRefresh])

	if !ts.IsConfigured() {
		log.Warn("Trakt Service: Skipping genre shows pre-cache - Trakt not configured")
		return
	}

	if ts.traktCache == nil || ts.database == nil {
		log.Warn("Trakt Service: Skipping genre shows - PostgreSQL database not available")
		return
	}

	shows, err := ts.traktCache.GetShowsByGenre(genre, 100)
	if err != nil {
		log.Errorf("Trakt Service: Failed to get %s shows: %v", genre, err)
		return
	}

	ts.preCacheShowsFromListWithForce(shows, "genre", fmt.Sprintf("%s shows", genre), forceRefresh)
}

// PreCacheTopRatedMovies pre-caches top rated movies
func (ts *TraktService) PreCacheTopRatedMovies() {
	ts.preCacheTopRatedMoviesWithForce(false)
}

// PreCacheTopRatedMoviesForce pre-caches top rated movies with force refresh
func (ts *TraktService) PreCacheTopRatedMoviesForce() {
	ts.preCacheTopRatedMoviesWithForce(true)
}

// preCacheTopRatedMoviesWithForce pre-caches top rated movies with optional force refresh
func (ts *TraktService) preCacheTopRatedMoviesWithForce(forceRefresh bool) {
	log.Debugf("Trakt Service: Pre-caching top rated movies%s", map[bool]string{true: " (force refresh)", false: ""}[forceRefresh])

	if !ts.IsConfigured() {
		log.Warn("Trakt Service: Skipping top rated movies pre-cache - Trakt not configured")
		return
	}

	if ts.traktCache == nil || ts.database == nil {
		log.Warn("Trakt Service: Skipping top rated movies - PostgreSQL database not available")
		return
	}

	movies, err := ts.traktCache.GetTopRatedMovies(50)
	if err != nil {
		log.Errorf("Trakt Service: Failed to get top rated movies: %v", err)
		return
	}

	ts.preCacheMoviesFromListWithForce(movies, "top rated movies", forceRefresh)
}

// PreCacheTopRatedShows pre-caches top rated shows
func (ts *TraktService) PreCacheTopRatedShows() {
	ts.preCacheTopRatedShowsWithForce(false)
}

// PreCacheTopRatedShowsForce pre-caches top rated shows with force refresh
func (ts *TraktService) PreCacheTopRatedShowsForce() {
	ts.preCacheTopRatedShowsWithForce(true)
}

// preCacheTopRatedShowsWithForce pre-caches top rated shows with optional force refresh
func (ts *TraktService) preCacheTopRatedShowsWithForce(forceRefresh bool) {
	log.Debugf("Trakt Service: Pre-caching top rated shows%s", map[bool]string{true: " (force refresh)", false: ""}[forceRefresh])

	if !ts.IsConfigured() {
		log.Warn("Trakt Service: Skipping top rated shows pre-cache - Trakt not configured")
		return
	}

	if ts.traktCache == nil || ts.database == nil {
		log.Warn("Trakt Service: Skipping top rated shows - PostgreSQL database not available")
		return
	}

	shows, err := ts.traktCache.GetTopRatedShows(200)
	if err != nil {
		log.Errorf("Trakt Service: Failed to get top rated shows: %v", err)
		return
	}

	ts.preCacheShowsFromListWithForce(shows, "top_rated", "top rated shows", forceRefresh)
}

// PreCachePopularContent pre-caches the most popular content that users are likely to watch
func (ts *TraktService) PreCachePopularContent() {
	ts.preCachePopularContentWithForce(false)
}

// PreCachePopularContentForce pre-caches popular content with force refresh
func (ts *TraktService) PreCachePopularContentForce() {
	ts.preCachePopularContentWithForce(true)
}

// preCachePopularContentWithForce pre-caches comprehensive popular content
func (ts *TraktService) preCachePopularContentWithForce(forceRefresh bool) {
	log.Infof("Trakt Service: Starting comprehensive popular content pre-caching%s", map[bool]string{true: " (force refresh)", false: ""}[forceRefresh])

	if !ts.IsConfigured() {
		log.Warn("Trakt Service: Skipping popular content pre-cache - Trakt not configured")
		return
	}

	// Pre-cache movies from multiple sources
	log.Info("Trakt Service: Pre-caching popular movies...")
	ts.preCachePopularMoviesWithForce(forceRefresh)
	ts.preCacheTrendingMoviesWithForce(forceRefresh)
	ts.preCacheTopRatedMoviesWithForce(forceRefresh)

	// Pre-cache shows from multiple sources
	log.Info("Trakt Service: Pre-caching popular shows...")
	ts.preCachePopularShowsWithForce(forceRefresh)
	ts.preCacheTrendingShowsWithForce(forceRefresh)
	ts.preCacheTopRatedShowsWithForce(forceRefresh)

	// Pre-cache popular genres
	popularGenres := []string{"action", "comedy", "drama", "horror", "science-fiction", "romance", "thriller"}

	log.Info("Trakt Service: Pre-caching popular genre movies...")
	for _, genre := range popularGenres {
		ts.preCacheGenreMoviesWithForce(genre, forceRefresh)
	}

	log.Info("Trakt Service: Pre-caching popular genre shows...")
	for _, genre := range popularGenres {
		ts.preCacheGenreShowsWithForce(genre, forceRefresh)
	}

	log.Info("Trakt Service: Comprehensive popular content pre-caching completed")
}

// PreCacheMoviesByYear pre-caches movies from a specific year
func (ts *TraktService) PreCacheMoviesByYear(year int) {
	ts.preCacheMoviesByYearWithForce(year, false)
}

// PreCacheMoviesByYearForce pre-caches movies from a specific year with force refresh
func (ts *TraktService) PreCacheMoviesByYearForce(year int) {
	ts.preCacheMoviesByYearWithForce(year, true)
}

// preCacheMoviesByYearWithForce pre-caches movies from a specific year with optional force refresh
func (ts *TraktService) preCacheMoviesByYearWithForce(year int, forceRefresh bool) {
	log.Infof("Trakt Service: Pre-caching movies from year %d%s", year, map[bool]string{true: " (force refresh)", false: ""}[forceRefresh])

	if !ts.IsConfigured() {
		log.Warnf("Trakt Service: Skipping movies from year %d - Trakt not configured", year)
		return
	}

	// Check if Trakt cache is available
	if ts.traktCache == nil || ts.database == nil {
		log.Warnf("Trakt Service: Skipping movies from year %d - PostgreSQL database not available", year)
		return
	}

	movies, err := ts.traktCache.GetMoviesByYear(year, 200) // Top 200 movies from the year
	if err != nil {
		log.Errorf("Trakt Service: Failed to get movies from year %d: %v", year, err)
		return
	}

	ts.preCacheMoviesFromListWithForce(movies, "year", forceRefresh)
}

// PreCacheShowsByYear pre-caches shows from a specific year
func (ts *TraktService) PreCacheShowsByYear(year int) {
	ts.preCacheShowsByYearWithForce(year, false)
}

// PreCacheShowsByYearForce pre-caches shows from a specific year with force refresh
func (ts *TraktService) PreCacheShowsByYearForce(year int) {
	ts.preCacheShowsByYearWithForce(year, true)
}

// preCacheShowsByYearWithForce pre-caches shows from a specific year with optional force refresh
func (ts *TraktService) preCacheShowsByYearWithForce(year int, forceRefresh bool) {
	log.Infof("Trakt Service: Pre-caching shows from year %d%s", year, map[bool]string{true: " (force refresh)", false: ""}[forceRefresh])

	if !ts.IsConfigured() {
		log.Warnf("Trakt Service: Skipping shows from year %d - Trakt not configured", year)
		return
	}

	// Check if Trakt cache is available
	if ts.traktCache == nil || ts.database == nil {
		log.Warnf("Trakt Service: Skipping shows from year %d - PostgreSQL database not available", year)
		return
	}

	shows, err := ts.traktCache.GetShowsByYear(year, 200) // Top 200 shows from the year
	if err != nil {
		log.Errorf("Trakt Service: Failed to get shows from year %d: %v", year, err)
		return
	}

	ts.preCacheShowsFromListWithForce(shows, "year", fmt.Sprintf("shows from year %d", year), forceRefresh)
}

// PreCacheRecentYears pre-caches movies and shows from recent years
func (ts *TraktService) PreCacheRecentYears() {
	ts.preCacheRecentYearsWithForce(false)
}

// PreCacheRecentYearsForce pre-caches movies and shows from recent years with force refresh
func (ts *TraktService) PreCacheRecentYearsForce() {
	ts.preCacheRecentYearsWithForce(true)
}

// preCacheRecentYearsWithForce pre-caches content from recent years
func (ts *TraktService) preCacheRecentYearsWithForce(forceRefresh bool) {
	log.Infof("Trakt Service: Pre-caching content from recent years%s", map[bool]string{true: " (force refresh)", false: ""}[forceRefresh])

	currentYear := time.Now().Year()

	// Pre-cache movies and shows from the last 5 years
	for year := currentYear; year >= currentYear-4; year-- {
		log.Infof("Trakt Service: Pre-caching content from year %d", year)

		// Pre-cache movies from this year
		ts.preCacheMoviesByYearWithForce(year, forceRefresh)

		// Pre-cache shows from this year
		ts.preCacheShowsByYearWithForce(year, forceRefresh)
	}

	log.Info("Trakt Service: Recent years pre-caching completed")
}

// PreCacheCurrentYear pre-caches content from the current year only
func (ts *TraktService) PreCacheCurrentYear() {
	ts.preCacheCurrentYearWithForce(false)
}

// PreCacheCurrentYearForce pre-caches current year content with force refresh
func (ts *TraktService) PreCacheCurrentYearForce() {
	ts.preCacheCurrentYearWithForce(true)
}

// preCacheCurrentYearWithForce pre-caches content from the current year only
func (ts *TraktService) preCacheCurrentYearWithForce(forceRefresh bool) {
	currentYear := time.Now().Year()
	log.Infof("Trakt Service: Pre-caching content from current year %d%s", currentYear, map[bool]string{true: " (force refresh)", false: ""}[forceRefresh])

	// Pre-cache movies from current year
	ts.preCacheMoviesByYearWithForce(currentYear, forceRefresh)

	// Pre-cache shows from current year
	ts.preCacheShowsByYearWithForce(currentYear, forceRefresh)

	log.Infof("Trakt Service: Current year %d pre-caching completed", currentYear)
}

// PreCachePlayedMovies pre-caches played movies from Trakt
func (ts *TraktService) PreCachePlayedMovies() {
	ts.preCachePlayedMoviesWithForce(false)
}

// PreCachePlayedMoviesForce pre-caches played movies with force refresh
func (ts *TraktService) PreCachePlayedMoviesForce() {
	ts.preCachePlayedMoviesWithForce(true)
}

// preCachePlayedMoviesWithForce pre-caches played movies with optional force refresh
func (ts *TraktService) preCachePlayedMoviesWithForce(forceRefresh bool) {
	log.Debugf("Trakt Service: Pre-caching played movies%s", map[bool]string{true: " (force refresh)", false: ""}[forceRefresh])

	if !ts.IsConfigured() {
		log.Warn("Trakt Service: Skipping played movies pre-cache - Trakt not configured")
		return
	}

	if ts.traktCache == nil || ts.database == nil {
		log.Warn("Trakt Service: Skipping played movies - PostgreSQL database not available")
		return
	}

	// Cache played movies for different periods
	periods := []string{"weekly", "monthly", "yearly"}
	for _, period := range periods {
		movies, err := ts.traktCache.GetPlayedMovies(period, 100)
		if err != nil {
			log.Errorf("Trakt Service: Failed to get played movies (%s): %v", period, err)
			continue
		}
		ts.preCacheMoviesFromListWithForce(movies, fmt.Sprintf("played movies (%s)", period), forceRefresh)
	}
}

// PreCacheLanguageMovies pre-caches movies by language
func (ts *TraktService) PreCacheLanguageMovies() {
	ts.preCacheLanguageMoviesWithForce(false)
}

// PreCacheLanguageMoviesForce pre-caches language movies with force refresh
func (ts *TraktService) PreCacheLanguageMoviesForce() {
	ts.preCacheLanguageMoviesWithForce(true)
}

// preCacheLanguageMoviesWithForce pre-caches movies by language with optional force refresh
func (ts *TraktService) preCacheLanguageMoviesWithForce(forceRefresh bool) {
	log.Debugf("Trakt Service: Pre-caching language movies%s", map[bool]string{true: " (force refresh)", false: ""}[forceRefresh])

	if !ts.IsConfigured() {
		log.Warn("Trakt Service: Skipping language movies pre-cache - Trakt not configured")
		return
	}

	if ts.traktCache == nil || ts.database == nil {
		log.Warn("Trakt Service: Skipping language movies - PostgreSQL database not available")
		return
	}

	// English language only for movie discovery
	popularLanguages := []string{"en"}
	for _, lang := range popularLanguages {
		movies, err := ts.traktClient.Search("movie", []string{"movie"}, 100, 1, "full", "", "", lang, "")
		if err != nil {
			log.Errorf("Trakt Service: Failed to get movies for language %s: %v", lang, err)
			continue
		}

		// Convert search results to TraktMovie slice
		var traktMovies []*trakt.TraktMovie
		for _, result := range movies {
			if result.Movie != nil {
				traktMovies = append(traktMovies, result.Movie)
			}
		}

		if len(traktMovies) > 0 {
			ts.preCacheMoviesFromListWithForce(traktMovies, fmt.Sprintf("language movies (%s)", lang), forceRefresh)
		}
	}
}

// PreCacheRatingMovies pre-caches movies by rating ranges
func (ts *TraktService) PreCacheRatingMovies() {
	ts.preCacheRatingMoviesWithForce(false)
}

// PreCacheRatingMoviesForce pre-caches rating movies with force refresh
func (ts *TraktService) PreCacheRatingMoviesForce() {
	ts.preCacheRatingMoviesWithForce(true)
}

// preCacheRatingMoviesWithForce pre-caches movies by rating ranges with optional force refresh
func (ts *TraktService) preCacheRatingMoviesWithForce(forceRefresh bool) {
	log.Debugf("Trakt Service: Pre-caching rating movies%s", map[bool]string{true: " (force refresh)", false: ""}[forceRefresh])

	if !ts.IsConfigured() {
		log.Warn("Trakt Service: Skipping rating movies pre-cache - Trakt not configured")
		return
	}

	if ts.traktCache == nil || ts.database == nil {
		log.Warn("Trakt Service: Skipping rating movies - PostgreSQL database not available")
		return
	}

	// Pre-cache movies by rating ranges
	ratingRanges := []string{"8.0-10.0", "7.0-8.0", "6.0-7.0"}
	for _, rating := range ratingRanges {
		movies, err := ts.traktClient.Search("movie", []string{"movie"}, 100, 1, "full", "", "", "", rating)
		if err != nil {
			log.Errorf("Trakt Service: Failed to get movies for rating %s: %v", rating, err)
			continue
		}

		// Convert search results to TraktMovie slice
		var traktMovies []*trakt.TraktMovie
		for _, result := range movies {
			if result.Movie != nil {
				traktMovies = append(traktMovies, result.Movie)
			}
		}

		if len(traktMovies) > 0 {
			ts.preCacheMoviesFromListWithForce(traktMovies, fmt.Sprintf("rating movies (%s)", rating), forceRefresh)
		}
	}
}

// PreCacheDecadeMovies pre-caches movies by decades
func (ts *TraktService) PreCacheDecadeMovies() {
	ts.preCacheDecadeMoviesWithForce(false)
}

// PreCacheDecadeMoviesForce pre-caches decade movies with force refresh
func (ts *TraktService) PreCacheDecadeMoviesForce() {
	ts.preCacheDecadeMoviesWithForce(true)
}

// preCacheDecadeMoviesWithForce pre-caches movies by decades with optional force refresh
func (ts *TraktService) preCacheDecadeMoviesWithForce(forceRefresh bool) {
	log.Debugf("Trakt Service: Pre-caching decade movies%s", map[bool]string{true: " (force refresh)", false: ""}[forceRefresh])

	if !ts.IsConfigured() {
		log.Warn("Trakt Service: Skipping decade movies pre-cache - Trakt not configured")
		return
	}

	if ts.traktCache == nil || ts.database == nil {
		log.Warn("Trakt Service: Skipping decade movies - PostgreSQL database not available")
		return
	}

	currentYear := time.Now().Year()
	// Pre-cache movies from different decades
	decades := []int{
		currentYear - (currentYear % 10),      // Current decade (2020s)
		currentYear - (currentYear % 10) - 10, // Previous decade (2010s)
		currentYear - (currentYear % 10) - 20, // 2 decades ago (2000s)
		currentYear - (currentYear % 10) - 30, // 3 decades ago (1990s)
	}

	for _, decade := range decades {
		// Create year range for the decade
		yearRange := fmt.Sprintf("%d-%d", decade, decade+9)

		movies, err := ts.traktClient.Search("movie", []string{"movie"}, 200, 1, "full", yearRange, "", "", "")
		if err != nil {
			log.Errorf("Trakt Service: Failed to get movies for decade %s: %v", yearRange, err)
			continue
		}

		// Convert search results to TraktMovie slice
		var traktMovies []*trakt.TraktMovie
		for _, result := range movies {
			if result.Movie != nil {
				traktMovies = append(traktMovies, result.Movie)
			}
		}

		if len(traktMovies) > 0 {
			ts.preCacheMoviesFromListWithForce(traktMovies, fmt.Sprintf("decade movies (%s)", yearRange), forceRefresh)
		}
	}
}

// PreCacheSimilarMovies pre-caches similar movies based on popular movies
func (ts *TraktService) PreCacheSimilarMovies() {
	ts.preCacheSimilarMoviesWithForce(false)
}

// PreCacheSimilarMoviesForce pre-caches similar movies with force refresh
func (ts *TraktService) PreCacheSimilarMoviesForce() {
	ts.preCacheSimilarMoviesWithForce(true)
}

// preCacheSimilarMoviesWithForce pre-caches similar movies based on popular movies with optional force refresh
func (ts *TraktService) preCacheSimilarMoviesWithForce(forceRefresh bool) {
	log.Debugf("Trakt Service: Pre-caching similar movies%s", map[bool]string{true: " (force refresh)", false: ""}[forceRefresh])

	if !ts.IsConfigured() {
		log.Warn("Trakt Service: Skipping similar movies pre-cache - Trakt not configured")
		return
	}

	if ts.traktCache == nil || ts.database == nil {
		log.Warn("Trakt Service: Skipping similar movies - PostgreSQL database not available")
		return
	}

	// Get top 50 popular movies as seed for similar movie discovery
	popularMovies, err := ts.traktCache.GetPopularMovies(100)
	if err != nil {
		log.Errorf("Trakt Service: Failed to get popular movies for similar discovery: %v", err)
		return
	}

	// For each popular movie, search for similar movies by genre and year
	for _, movie := range popularMovies {
		if movie.Title == "" {
			continue
		}

		// Search for movies with similar characteristics
		// Use the movie's year and genres if available
		yearFilter := ""
		if movie.Year > 0 {
			yearFilter = fmt.Sprintf("%d", movie.Year)
		}

		// Search for movies from the same year and similar title patterns
		searchQuery := movie.Title
		if len(searchQuery) > 20 {
			// Use first part of title for broader search
			searchQuery = strings.Split(searchQuery, " ")[0]
		}

		movies, err := ts.traktClient.Search(searchQuery, []string{"movie"}, 10, 1, "full", yearFilter, "", "", "")
		if err != nil {
			log.Debugf("Trakt Service: Failed to search similar movies for '%s': %v", searchQuery, err)
			continue
		}

		// Convert search results to TraktMovie slice
		var traktMovies []*trakt.TraktMovie
		for _, result := range movies {
			if result.Movie != nil && result.Movie.IDs.IMDB != movie.IDs.IMDB {
				// Exclude the original movie
				traktMovies = append(traktMovies, result.Movie)
			}
		}

		if len(traktMovies) > 0 {
			ts.preCacheMoviesFromListWithForce(traktMovies, fmt.Sprintf("similar movies for '%s'", movie.Title), forceRefresh)
		}
	}
}

// PreCacheAdvancedFilterMovies pre-caches movies with advanced filtering combinations
func (ts *TraktService) PreCacheAdvancedFilterMovies() {
	ts.preCacheAdvancedFilterMoviesWithForce(false)
}

// PreCacheAdvancedFilterMoviesForce pre-caches advanced filter movies with force refresh
func (ts *TraktService) PreCacheAdvancedFilterMoviesForce() {
	ts.preCacheAdvancedFilterMoviesWithForce(true)
}

// preCacheAdvancedFilterMoviesWithForce pre-caches movies with advanced filtering combinations with optional force refresh
func (ts *TraktService) preCacheAdvancedFilterMoviesWithForce(forceRefresh bool) {
	log.Debugf("Trakt Service: Pre-caching advanced filter movies%s", map[bool]string{true: " (force refresh)", false: ""}[forceRefresh])

	if !ts.IsConfigured() {
		log.Warn("Trakt Service: Skipping advanced filter movies pre-cache - Trakt not configured")
		return
	}

	if ts.traktCache == nil || ts.database == nil {
		log.Warn("Trakt Service: Skipping advanced filter movies - PostgreSQL database not available")
		return
	}

	// Advanced filtering combinations
	filters := []struct {
		name      string
		genre     string
		minYear   int
		maxYear   int
		minRating string
		limit     int
	}{
		{"high-rated-action", "action", 2020, 2024, "7.0", 50},
		{"recent-comedy", "comedy", 2020, 2024, "6.0", 50},
		{"classic-drama", "drama", 1990, 2000, "8.0", 50},
		{"modern-horror", "horror", 2010, 2024, "6.5", 50},
		{"recent-sci-fi", "science-fiction", 2015, 2024, "7.0", 50},
		{"romance-recent", "romance", 2018, 2024, "6.0", 50},
		{"thriller-modern", "thriller", 2015, 2024, "6.5", 50},
	}

	for _, filter := range filters {
		yearRange := fmt.Sprintf("%d-%d", filter.minYear, filter.maxYear)

		movies, err := ts.traktClient.Search("movie", []string{"movie"}, filter.limit, 1, "full", yearRange, filter.genre, "", filter.minRating)
		if err != nil {
			log.Errorf("Trakt Service: Failed to get movies for filter %s: %v", filter.name, err)
			continue
		}

		// Convert search results to TraktMovie slice
		var traktMovies []*trakt.TraktMovie
		for _, result := range movies {
			if result.Movie != nil {
				traktMovies = append(traktMovies, result.Movie)
			}
		}

		if len(traktMovies) > 0 {
			ts.preCacheMoviesFromListWithForce(traktMovies, fmt.Sprintf("advanced filter movies (%s)", filter.name), forceRefresh)
		}
	}
}

// extractImageURL extracts image URL from interface{} that can be string or array
func extractImageURL(img interface{}) string {
	if img == nil {
		return ""
	}

	// Handle string format
	if url, ok := img.(string); ok {
		return url
	}

	// Handle array format
	if arr, ok := img.([]interface{}); ok && len(arr) > 0 {
		if firstItem, ok := arr[0].(map[string]interface{}); ok {
			if full, ok := firstItem["full"].(string); ok {
				return full
			}
		}
	}

	return ""
}

// buildImprovedSearchQuery creates a more precise search query including year (IMDB ID removed as it reduces results)
func (ts *TraktService) buildImprovedSearchQuery(title string, year int) string {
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

// validateRecordsWithSmartMatching validates torrents using IMDB match + less strict title matching
// This prevents irrelevant torrents while being more permissive than strict similarity
func (ts *TraktService) validateRecordsWithSmartMatching(records []appmodel.CachedStreamRecord, expectedTitle, expectedIMDBID, contentType string, expectedYear int) []appmodel.CachedStreamRecord {
	validRecords := make([]appmodel.CachedStreamRecord, 0, len(records))
	expectedIMDBInt := ts.parseIMDBIDToUint(expectedIMDBID)

	log.Debugf("Trakt Service: Smart validation for '%s' (IMDB: %s, year: %d, type: %s) - %d records", expectedTitle, expectedIMDBID, expectedYear, contentType, len(records))

	for i, record := range records {
		if record.Torrent == nil {
			continue
		}

		// Extract year from torrent title for comparison
		torrentYear := ts.extractYearFromTitle(record.Torrent.Title)

		// If expected year is provided, validate it strictly
		if expectedYear > 0 {
			// For movies: exact year match required (strict validation)
			if contentType == "movie" {
				// If expected year is provided but torrent has no year in title, reject it
				// This is especially important for unreleased movies (future years)
				if torrentYear == 0 {
					log.Debugf("Trakt Service: Record %d rejected - no year found in torrent title (expected: %d, type: %s)", i, expectedYear, contentType)
					continue
				}

				// Movies require exact year match
				if torrentYear != expectedYear {
					log.Debugf("Trakt Service: Record %d rejected - year mismatch (torrent: %d, expected: %d, type: %s)", i, torrentYear, expectedYear, contentType)
					continue
				}
			} else if contentType == "series" && torrentYear > 0 {
				// For series: allow torrents from start year onwards (series can span multiple years)
				// Only reject if torrent year is BEFORE the series start year (with -1 year tolerance for edge cases)
				if torrentYear < expectedYear-1 {
					log.Debugf("Trakt Service: Record %d rejected - series torrent year too old (torrent: %d, series start: %d)", i, torrentYear, expectedYear)
					continue
				}
			}
		}

		// Priority 1: IMDB ID match (most reliable)
		if record.Torrent.Imdb != 0 && expectedIMDBInt != 0 && record.Torrent.Imdb == expectedIMDBInt {
			log.Debugf("Trakt Service: Record %d passed - IMDB ID match", i)
			validRecords = append(validRecords, record)
			continue
		}

		// Priority 2: For series, accept if has parsed season/episode (indicates valid series torrent)
		if contentType == "series" {
			if record.TitleInfo != nil && record.TitleInfo.FromSeason > 0 && record.TitleInfo.Episode > 0 {
				log.Debugf("Trakt Service: Record %d passed - series with parsed season/episode", i)
				validRecords = append(validRecords, record)
				continue
			}
		}

		// Priority 3: Token-based title matching (less strict than 70% similarity)
		// Require at least 50% of relevant tokens to match, or at least 2 tokens
		if record.TitleInfo != nil && record.TitleInfo.Title != "" {
			if ts.titleMatchesTokens(record.TitleInfo.Title, expectedTitle) {
				log.Debugf("Trakt Service: Record %d passed - title token match", i)
				validRecords = append(validRecords, record)
				continue
			}
		}

		// Also check torrent title directly
		if ts.titleMatchesTokens(record.Torrent.Title, expectedTitle) {
			log.Debugf("Trakt Service: Record %d passed - torrent title token match", i)
			validRecords = append(validRecords, record)
			continue
		}

		log.Debugf("Trakt Service: Record %d rejected - no match criteria met", i)
	}

	log.Debugf("Trakt Service: Smart validation complete - %d/%d records passed", len(validRecords), len(records))
	return validRecords
}

// titleMatchesTokens checks if titles match using token-based matching (less strict than similarity)
// Validates years to avoid false positives (e.g., "Baywatch" TV series vs "Baywatch 2017" movie)
func (ts *TraktService) titleMatchesTokens(torrentTitle, expectedTitle string) bool {
	if torrentTitle == "" || expectedTitle == "" {
		return false
	}

	// Extract years from both titles first
	torrentYear := ts.extractYearFromTitle(torrentTitle)
	expectedYear := ts.extractYearFromTitle(expectedTitle)

	// If both have years, they must match exactly (strict year matching)
	if torrentYear > 0 && expectedYear > 0 {
		if torrentYear != expectedYear {
			log.Debugf("Trakt Service: Year mismatch - torrent: %d, expected: %d - rejecting", torrentYear, expectedYear)
			return false
		}
	}

	torrentTokens := ts.normalizeTokens(torrentTitle)
	expectedTokens := ts.normalizeTokens(expectedTitle)

	if len(expectedTokens) == 0 {
		return false
	}

	// Count matching tokens (excluding year tokens)
	matchedTokens := 0
	nonYearTokens := 0
	torrentSet := make(map[string]bool)

	for _, token := range torrentTokens {
		// Skip year tokens (4-digit numbers) for token matching
		if !ts.isYearToken(token) {
			torrentSet[token] = true
		}
	}

	for _, token := range expectedTokens {
		// Skip year tokens for matching count
		if ts.isYearToken(token) {
			continue
		}
		nonYearTokens++

		if len(token) > 2 && torrentSet[token] { // Ignore very short tokens
			matchedTokens++
		}
	}

	// If only year tokens, check year match
	if nonYearTokens == 0 {
		// Both must have years and they must match (already checked above)
		return torrentYear > 0 && expectedYear > 0 && torrentYear == expectedYear
	}

	// Require at least 50% of non-year tokens to match, or at least 2 tokens
	matchRatio := float64(matchedTokens) / float64(nonYearTokens)
	return matchRatio >= 0.5 || matchedTokens >= 2
}

// extractYearFromTitle extracts 4-digit year from title
func (ts *TraktService) extractYearFromTitle(title string) int {
	// Look for 4-digit year (1900-2099)
	yearPattern := regexp.MustCompile(`\b(19\d{2}|20\d{2})\b`)
	matches := yearPattern.FindStringSubmatch(title)
	if len(matches) > 1 {
		if year, err := strconv.Atoi(matches[1]); err == nil {
			return year
		}
	}
	return 0
}

// isYearToken checks if a token is a 4-digit year
func (ts *TraktService) isYearToken(token string) bool {
	if len(token) != 4 {
		return false
	}
	if year, err := strconv.Atoi(token); err == nil {
		return year >= 1900 && year <= 2099
	}
	return false
}

// normalizeTokens splits title into normalized tokens for matching
func (ts *TraktService) normalizeTokens(title string) []string {
	// Normalize: lowercase, remove punctuation, split into words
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

// fallbackTopRecords provides a fallback when user filtering removes all records
func (ts *TraktService) fallbackTopRecords(records []appmodel.CachedStreamRecord, max int) []appmodel.CachedStreamRecord {
	if len(records) <= max {
		return records
	}

	// Sort by quality score and return top N
	sort.Slice(records, func(i, j int) bool {
		if records[i].Torrent != nil && records[j].Torrent != nil {
			return records[i].Torrent.Seeders > records[j].Torrent.Seeders
		}
		return false
	})

	return records[:max]
}

// parseIMDBIDToUint converts IMDB ID string to unsigned integer
func (ts *TraktService) parseIMDBIDToUint(imdbID string) uint {
	if imdbID == "" {
		return 0
	}

	// Remove "tt" prefix if present
	imdbID = strings.TrimPrefix(imdbID, "tt")

	// Parse as unsigned integer
	if id, err := strconv.ParseUint(imdbID, 10, 32); err == nil {
		return uint(id)
	}

	return 0
}

// isValidYearRange validates year filter format (YYYY-YYYY or YYYY)
func isValidYearRange(years string) bool {
	if years == "" {
		return true
	}

	// Check for range format (YYYY-YYYY)
	if strings.Contains(years, "-") {
		parts := strings.Split(years, "-")
		if len(parts) != 2 {
			return false
		}
		start, err1 := strconv.Atoi(strings.TrimSpace(parts[0]))
		end, err2 := strconv.Atoi(strings.TrimSpace(parts[1]))
		if err1 != nil || err2 != nil {
			return false
		}
		// Basic validation: years should be reasonable
		return start >= 1900 && end >= 1900 && start <= end && end <= 2100
	}

	// Check for single year format (YYYY)
	year, err := strconv.Atoi(strings.TrimSpace(years))
	if err != nil {
		return false
	}
	return year >= 1900 && year <= 2100
}

// isValidRatingRange validates rating filter format (X.X-Y.Y or X.X)
func isValidRatingRange(ratings string) bool {
	if ratings == "" {
		return true
	}

	// Check for range format (X.X-Y.Y)
	if strings.Contains(ratings, "-") {
		parts := strings.Split(ratings, "-")
		if len(parts) != 2 {
			return false
		}
		start, err1 := strconv.ParseFloat(strings.TrimSpace(parts[0]), 64)
		end, err2 := strconv.ParseFloat(strings.TrimSpace(parts[1]), 64)
		if err1 != nil || err2 != nil {
			return false
		}
		// Basic validation: ratings should be between 0 and 10
		return start >= 0 && end >= 0 && start <= 10 && end <= 10 && start <= end
	}

	// Check for single rating format (X.X)
	rating, err := strconv.ParseFloat(strings.TrimSpace(ratings), 64)
	if err != nil {
		return false
	}
	return rating >= 0 && rating <= 10
}
