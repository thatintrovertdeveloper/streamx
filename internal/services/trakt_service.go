package services

import (
	"encoding/json"
	"fmt"
	"math"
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
	defaultProwlarrTags      []int
	precacheMutex            sync.Mutex
	workerPool               *utils.WorkerPool
	userData                 UserDataInterface
	filteringService         *FilteringService
	filteringPipeline        *FilteringPipeline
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
	if !ts.IsConfigured() || ts.traktClient == nil {
		return c.Status(fiber.StatusServiceUnavailable).JSON(fiber.Map{
			"error": "Trakt is not configured",
		})
	}

	query := strings.TrimSpace(c.Query("q"))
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

			// Handle year tokens more flexibly
			if len(token) == 4 && token[0] >= '0' && token[0] <= '9' {
				// Allow year matching with some tolerance (±1 year)
				if year != 0 {
					queryYear, err := strconv.Atoi(token)
					if err == nil && math.Abs(float64(year-queryYear)) <= 1 {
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
			item.IMDBID = normalizeIMDBIDLocal(res.Movie.IDs.IMDB)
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
			item.IMDBID = normalizeIMDBIDLocal(res.Show.IDs.IMDB)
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

		// determine cache status
		cacheKey := ""
		if item.Type == "series" {
			cacheKey = fmt.Sprintf("series:%s", item.IMDBID)
		} else {
			cacheKey = fmt.Sprintf("movie:%s", item.IMDBID)
		}
		if item.IMDBID != "" && ts.database != nil {
			item.HasCache = ts.database.HasTorrentResults(cacheKey)
			log.Debugf("Trakt Service: Cache check for %s (key: %s) = %v", item.Title, cacheKey, item.HasCache)
			if item.HasCache {
				item.CacheStatus = "cached"
			}
		}

		// Create unique key for deduplication
		itemKey := fmt.Sprintf("%s:%s:%d", item.IMDBID, item.Title, item.Year)
		if !seenItems[itemKey] {
			seenItems[itemKey] = true
			items = append(items, item)
		} else {
			log.Debugf("Trakt Service: Skipping duplicate item: %s (%s)", item.Title, item.IMDBID)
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
		defaultProwlarrTags:      []int{},
		workerPool:               workerPool,
		filteringService:         NewFilteringService(),
		filteringPipeline:        nil, // Will be set when user data is available
	}
}

func (ts *TraktService) SetEpisodeDiscoveryService(eds *EpisodeDiscoveryService) {
	if ts != nil {
		ts.episodeDiscoveryService = eds
	}
}

// SetUserData sets the user configuration for filtering
func (ts *TraktService) SetUserData(ud UserDataInterface) {
	if ts != nil {
		ts.userData = ud
		// Create pipeline adapter for the user data
		if ud != nil {
			// Convert UserDataInterface to PipelineUserDataInterface
			if adapter, ok := ud.(*PipelineUserDataAdapter); ok {
				ts.filteringPipeline = NewFilteringPipeline(adapter)
			} else {
				// Create a wrapper adapter
				ts.filteringPipeline = NewFilteringPipeline(&UserDataToPipelineAdapter{ud})
			}
		}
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

func (ts *TraktService) SetDefaultProwlarrTags(tags []int) {
	if ts == nil {
		return
	}
	ts.defaultProwlarrTags = tags
}

func (ts *TraktService) resolveProwlarrTags() []int {
	if len(ts.defaultProwlarrTags) > 0 {
		return append([]int(nil), ts.defaultProwlarrTags...)
	}

	log.Debugf("Trakt Service: No default Prowlarr tags configured")
	return []int{}
}

func (ts *TraktService) StopBackgroundTasks() {
	// TODO: implement background task shutdown when runners are introduced
}

func (ts *TraktService) StartBackgroundTasks() {
	// TODO: implement background task spin up when runners are introduced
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
			"error":     "Trakt cache not available - SQLite database not initialized",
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
			// For filtered results, fetch a reasonable amount and paginate
			fetchLimit := 500 // Fetch up to 500 items to have enough for pagination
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

		// Apply pagination only for non-filtered results
		// For filtered results, return all items for client-side pagination
		if genres == "" && years == "" && languages == "" && ratings == "" {
			// No filters - apply server-side pagination
			startIndex := (page - 1) * limit
			endIndex := startIndex + limit
			if startIndex >= len(movies) {
				movies = []*trakt.TraktMovie{} // No more results
			} else if endIndex > len(movies) {
				movies = movies[startIndex:] // Last page
			} else {
				movies = movies[startIndex:endIndex] // Middle pages
			}
		}
		// For filtered results, keep all movies for client-side pagination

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

			// Check cache status
			if movie.IDs.IMDB != "" && ts.database != nil {
				cacheKey := fmt.Sprintf("movie:%s", movie.IDs.IMDB)
				movieData["has_cache"] = ts.database.HasTorrentResults(cacheKey)
				log.Debugf("Trakt Service: Popular movies - Cache check for %s (key: %s) = %v", movie.Title, cacheKey, movieData["has_cache"])
			} else {
				movieData["has_cache"] = false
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
			// For filtered results, fetch a reasonable amount and paginate
			fetchLimit := 500 // Fetch up to 500 items to have enough for pagination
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

		// Apply pagination only for non-filtered results
		// For filtered results, return all items for client-side pagination
		if genres == "" && years == "" && languages == "" && ratings == "" {
			// No filters - apply server-side pagination
			startIndex := (page - 1) * limit
			endIndex := startIndex + limit
			if startIndex >= len(shows) {
				shows = []*trakt.TraktShow{} // No more results
			} else if endIndex > len(shows) {
				shows = shows[startIndex:] // Last page
			} else {
				shows = shows[startIndex:endIndex] // Middle pages
			}
		}
		// For filtered results, keep all shows for client-side pagination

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

			// Check cache status and get detailed series cache stats
			if show.IDs.IMDB != "" && ts.database != nil {
				cacheKey := fmt.Sprintf("series:%s", show.IDs.IMDB)
				hasCache := ts.database.HasTorrentResults(cacheKey)
				showData["has_cache"] = hasCache

				// Get detailed cache statistics for series
				if hasCache {
					seriesStats, err := ts.database.GetSeriesCacheStatsWithTraktService(show.IDs.IMDB, ts)
					if err == nil {
						showData["cache_stats"] = seriesStats
						log.Debugf("Trakt Service: Popular shows - Detailed cache stats for %s: %d/%d episodes cached (%.1f%%)",
							show.Title, seriesStats["total_cached_episodes"], seriesStats["total_available_episodes"], seriesStats["overall_coverage_percentage"])
					} else {
						log.Debugf("Trakt Service: Popular shows - Failed to get cache stats for %s: %v", show.Title, err)
					}
				}

				log.Debugf("Trakt Service: Popular shows - Cache check for %s (key: %s) = %v", show.Title, cacheKey, hasCache)
			} else {
				showData["has_cache"] = false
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
			"error":     "Trakt cache not available - SQLite database not initialized",
			"timestamp": time.Now().Unix(),
		})
	}

	switch contentType {
	case "movies":
		movies, err := ts.traktCache.GetAnticipatedMovies(limit)
		if err != nil {
			return c.Status(500).JSON(fiber.Map{
				"error": fmt.Sprintf("Failed to fetch anticipated movies: %v", err),
			})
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

			// Check cache status
			if movie.IDs.IMDB != "" && ts.database != nil {
				cacheKey := fmt.Sprintf("movie:%s", movie.IDs.IMDB)
				movieData["has_cache"] = ts.database.HasTorrentResults(cacheKey)
				log.Debugf("Trakt Service: Anticipated movies - Cache check for %s (key: %s) = %v", movie.Title, cacheKey, movieData["has_cache"])
			} else {
				movieData["has_cache"] = false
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
		shows, err := ts.traktCache.GetAnticipatedShows(limit)
		if err != nil {
			return c.Status(500).JSON(fiber.Map{
				"error": fmt.Sprintf("Failed to fetch anticipated shows: %v", err),
			})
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

			// Check cache status and get detailed series cache stats
			if show.IDs.IMDB != "" && ts.database != nil {
				cacheKey := fmt.Sprintf("series:%s", show.IDs.IMDB)
				hasCache := ts.database.HasTorrentResults(cacheKey)
				showData["has_cache"] = hasCache

				// Get detailed cache statistics for series
				if hasCache {
					seriesStats, err := ts.database.GetSeriesCacheStatsWithTraktService(show.IDs.IMDB, ts)
					if err == nil {
						showData["cache_stats"] = seriesStats
						log.Debugf("Trakt Service: Anticipated shows - Detailed cache stats for %s: %d/%d episodes cached (%.1f%%)",
							show.Title, seriesStats["total_cached_episodes"], seriesStats["total_available_episodes"], seriesStats["overall_coverage_percentage"])
					}
				}

				log.Debugf("Trakt Service: Anticipated shows - Cache check for %s (key: %s) = %v", show.Title, cacheKey, hasCache)
			} else {
				showData["has_cache"] = false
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
			"error":     "Trakt cache not available - SQLite database not initialized",
			"timestamp": time.Now().Unix(),
		})
	}

	switch contentType {
	case "movies":
		movies, err := ts.traktCache.GetTrendingMovies(limit)
		if err != nil {
			return c.Status(500).JSON(fiber.Map{
				"error": fmt.Sprintf("Failed to fetch trending movies: %v", err),
			})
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

			// Check cache status
			if movie.IDs.IMDB != "" && ts.database != nil {
				cacheKey := fmt.Sprintf("movie:%s", movie.IDs.IMDB)
				movieData["has_cache"] = ts.database.HasTorrentResults(cacheKey)
				log.Debugf("Trakt Service: Trending movies - Cache check for %s (key: %s) = %v", movie.Title, cacheKey, movieData["has_cache"])
			} else {
				movieData["has_cache"] = false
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
		shows, err := ts.traktCache.GetTrendingShows(limit)
		if err != nil {
			return c.Status(500).JSON(fiber.Map{
				"error": fmt.Sprintf("Failed to fetch trending shows: %v", err),
			})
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

			// Check cache status and get detailed series cache stats
			if show.IDs.IMDB != "" && ts.database != nil {
				cacheKey := fmt.Sprintf("series:%s", show.IDs.IMDB)
				hasCache := ts.database.HasTorrentResults(cacheKey)
				showData["has_cache"] = hasCache

				// Get detailed cache statistics for series
				if hasCache {
					seriesStats, err := ts.database.GetSeriesCacheStatsWithTraktService(show.IDs.IMDB, ts)
					if err == nil {
						showData["cache_stats"] = seriesStats
						log.Debugf("Trakt Service: Trending shows - Detailed cache stats for %s: %d/%d episodes cached (%.1f%%)",
							show.Title, seriesStats["total_cached_episodes"], seriesStats["total_available_episodes"], seriesStats["overall_coverage_percentage"])
					}
				}

				log.Debugf("Trakt Service: Trending shows - Cache check for %s (key: %s) = %v", show.Title, cacheKey, hasCache)
			} else {
				showData["has_cache"] = false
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
			"error":     "Trakt cache not available - SQLite database not initialized",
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
	log.Debug("Trakt Service: Starting Trakt cache warming")

	if !ts.IsConfigured() {
		log.Warn("Trakt Service: Skipping cache warming - Trakt not configured")
		return
	}

	// Skip Trakt cache warming if database is not available
	if ts.database == nil || ts.traktCache == nil || !ts.traktCache.IsAvailable() {
		log.Warn("Trakt Service: Skipping Trakt cache warming - SQLite database not available")
		return
	}

	// Warm trending movies cache
	log.Debug("Trakt Service: Loading trending movies...")
	_, err := ts.traktCache.GetTrendingMovies(500)
	if err != nil {
		log.Errorf("Trakt Service: Failed to load trending movies: %v", err)
	}

	// Warm popular movies cache
	log.Debug("Trakt Service: Loading popular movies...")
	_, err = ts.traktCache.GetPopularMovies(500)
	if err != nil {
		log.Errorf("Trakt Service: Failed to load popular movies: %v", err)
	}

	// Warm trending shows cache
	log.Debug("Trakt Service: Loading trending shows...")
	_, err = ts.traktCache.GetTrendingShows(500)
	if err != nil {
		log.Errorf("Trakt Service: Failed to load trending shows: %v", err)
	}

	// Warm popular shows cache
	log.Debug("Trakt Service: Loading popular shows...")
	_, err = ts.traktCache.GetPopularShows(500)
	if err != nil {
		log.Errorf("Trakt Service: Failed to load popular shows: %v", err)
	}

	log.Debug("Trakt Service: Trakt cache warming completed")
}

// PreCachePopularMovies pre-caches popular movies for better performance
func (ts *TraktService) PreCachePopularMovies() {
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
		log.Warn("Trakt Service: Skipping popular movies - SQLite database not available")
		return
	}

	// Increase limit to cache more popular movies
	movies, err := ts.traktCache.GetPopularMovies(500) // Top 500 popular movies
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

	// Perform WAL checkpoint after major movie batch operation
	if err := utils.CheckpointWAL(); err != nil {
		log.Warnf("Trakt Service: WAL checkpoint failed after popular movies batch: %v", err)
	} else {
		log.Debug("Trakt Service: WAL checkpoint completed after popular movies batch")
	}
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
		log.Warn("Trakt Service: Skipping trending movies - SQLite database not available")
		return
	}

	// Increase limit to cache more trending movies
	movies, err := ts.traktCache.GetTrendingMovies(500) // Top 500 trending movies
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

	// Perform WAL checkpoint after major trending movies batch operation
	if err := utils.CheckpointWAL(); err != nil {
		log.Warnf("Trakt Service: WAL checkpoint failed after trending movies batch: %v", err)
	} else {
		log.Debug("Trakt Service: WAL checkpoint completed after trending movies batch")
	}
}

// PreCachePopularShows pre-caches popular shows with season-based strategy
func (ts *TraktService) PreCachePopularShows() {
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
		log.Warn("Trakt Service: Skipping popular shows - SQLite database not available")
		return
	}

	shows, err := ts.traktCache.GetPopularShows(500) // Top 500 popular shows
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

	// Perform WAL checkpoint after major popular shows batch operation
	if err := utils.CheckpointWAL(); err != nil {
		log.Warnf("Trakt Service: WAL checkpoint failed after popular shows batch: %v", err)
	} else {
		log.Debug("Trakt Service: WAL checkpoint completed after popular shows batch")
	}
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
		log.Warn("Trakt Service: Skipping trending shows - SQLite database not available")
		return
	}

	shows, err := ts.traktCache.GetTrendingShows(500) // Top 500 trending shows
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

	// Perform WAL checkpoint after major trending shows batch operation
	if err := utils.CheckpointWAL(); err != nil {
		log.Warnf("Trakt Service: WAL checkpoint failed after trending shows batch: %v", err)
	} else {
		log.Debug("Trakt Service: WAL checkpoint completed after trending shows batch")
	}
}

// preCacheMovieContentWithForce pre-caches torrents for a specific movie with optional force refresh
func (ts *TraktService) preCacheMovieContentWithForce(imdbID, title string, forceRefresh bool) bool {
	if ts.prowlarrClient == nil {
		return false
	}

	if !ts.IsConfigured() {
		log.Warnf("Trakt Service: Cannot pre-cache movie %s (%s) - Trakt not configured", title, imdbID)
		return false
	}

	// Check if already cached and FRESH (unless force refresh)
	cacheKey := fmt.Sprintf("movie:%s", imdbID)
	if !forceRefresh && ts.database != nil {
		// Check cache age - refresh if older than 7 days to capture new torrents
		if cacheAge, err := ts.database.GetTorrentCacheAge(cacheKey); err == nil {
			if cacheAge < 7*24 { // Less than 7 days old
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

	requestedTags := ts.resolveProwlarrTags()

	// Check cache first before querying Prowlarr
	movieCacheKey := fmt.Sprintf("movie:%s", imdbID)
	if ts.database != nil {
		if _, err := ts.database.GetTorrentResults(movieCacheKey); err == nil {
			log.Debugf("Trakt Service: Movie %s already cached, skipping Prowlarr search", title)
			return true
		}
	}

	// Search for torrents using Prowlarr with improved search terms
	// Include IMDB ID and year for better precision
	searchQuery := ts.buildImprovedSearchQuery(title, 0) // Year not available from Trakt movie
	torrents, err := ts.prowlarrClient.SearchMoviesByTags(searchQuery, requestedTags)
	if err != nil {
		log.Warnf("Trakt Service: Failed to search torrents for %s: %v", title, err)
		return false
	}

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
				FromYear: 1900,
				ToYear:   2100,
			},
			Torrent:   torrent,
			TitleInfo: titleInfo,
		}
		allRecords = append(allRecords, record)
	}

	// Apply user-defined filtering instead of hardcoded top 50 limit
	filteredRecords := ts.filterTorrentsWithUserSettings(allRecords, "movie", title, imdbID)
	log.Infof("Trakt Service: Filtered %d → %d torrents for %s using user settings", len(allRecords), len(filteredRecords), title)

	// SKIP InfoHash fetching during precache - background enrichment will handle it
	// This makes precache 10x faster - just caching torrent metadata
	records := filteredRecords

	// Serialize torrent records for caching (WITHOUT InfoHash for speed)
	torrentData, err := json.Marshal(records)
	if err != nil {
		log.Errorf("Trakt Service: Failed to serialize torrents for %s: %v", title, err)
		return false
	}

	// Store in database for caching
	if ts.database != nil {
		err = ts.database.SetTorrentResults(cacheKey, imdbID, title, "movie", torrentData)
	} else {
		err = fmt.Errorf("database unavailable")
	}
	if err != nil {
		log.Errorf("Trakt Service: Failed to cache torrents for %s: %v", title, err)
		return false
	}

	log.Infof("Trakt Service: Cached %d torrents for %s", len(records), title)

	// Skip manual WAL checkpoint - handled by background scheduler every 5 minutes
	return true
}

// preCacheShowSeasons implements multi-tier season caching strategy with episode-specific caching
func (ts *TraktService) preCacheShowSeasons(imdbID, title, showType string) int {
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
	success := ts.preCacheShowEntireSeries(imdbID, title)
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
	return ts.preCacheShowEntireSeries(imdbID, title)
}

// preCacheShowEntireSeries pre-caches entire series at once - stores ALL torrents, filters on-demand
func (ts *TraktService) preCacheShowEntireSeries(imdbID, title string) bool {
	if ts.prowlarrClient == nil {
		log.Warnf("Trakt Service: Cannot pre-cache series %s - Prowlarr not configured", title)
		return false
	}

	// Check if entire series is already cached and FRESH
	cacheKey := fmt.Sprintf("series:%s", imdbID)
	if ts.database != nil {
		// Check cache age - refresh if older than 7 days to capture new torrents/episodes
		if cacheAge, err := ts.database.GetTorrentCacheAge(cacheKey); err == nil {
			if cacheAge < 7*24 { // Less than 7 days old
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

		// Use improved search query with IMDB ID for better precision
		searchQuery := ts.buildImprovedSearchQuery(title, 0) // Year not available from Trakt show
		requestedTags := ts.resolveProwlarrTags()

		results, err := ts.prowlarrClient.SearchSeriesByTags(searchQuery, requestedTags)
		if err != nil {
			log.Errorf("Trakt Service: Failed to search series torrents for %s: %v", title, err)
			return false
		}
		allTorrents = results
	}

	if len(allTorrents) == 0 {
		log.Warnf("Trakt Service: No torrents found for series %s", title)
		return false
	}

	log.Infof("Trakt Service: Found %d total torrents for series %s, caching per-episode", len(allTorrents), title)

	// Cache ALL torrents under a single series cache key - filtering will be done on-demand
	// cacheKey already defined above for cache check
	success := ts.cacheAllSeriesTorrents(allTorrents, imdbID, title)

	if success {
		log.Infof("Trakt Service: Successfully cached %d torrents for entire series %s", len(allTorrents), title)
	} else {
		log.Errorf("Trakt Service: Failed to cache torrents for series %s", title)
	}

	return success
}

// cacheAllSeriesTorrents caches all torrents for a series under a single cache key
func (ts *TraktService) cacheAllSeriesTorrents(torrents []*prowlarr.Torrent, imdbID, title string) bool {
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
		log.Debugf("Trakt Service: Skipped %d season packs/ambiguous torrents for %s (no episode info)", skippedSeasonPacks, title)
	}

	// Apply user-defined filtering for each episode instead of hardcoded top 10 limit
	episodeFilteredGroups := make(map[string][]appmodel.CachedStreamRecord)
	totalFiltered := 0
	for episodeKey, episodeRecords := range episodeGroups {
		filtered := ts.filterTorrentsWithUserSettings(episodeRecords, "series", title, imdbID)
		episodeFilteredGroups[episodeKey] = filtered
		totalFiltered += len(filtered)
		if len(episodeRecords) > len(filtered) {
			log.Debugf("Trakt Service: %s filtered %d → %d torrents using user settings", episodeKey, len(episodeRecords), len(filtered))
		}
	}

	log.Infof("Trakt Service: Series %s: %d episodes, filtered %d → %d torrents (saving %d InfoHash fetches)",
		title, len(episodeGroups), len(torrents), totalFiltered, len(torrents)-totalFiltered)

	// Fetch InfoHash for all filtered torrents concurrently
	if ts.prowlarrClient != nil {
		var wg sync.WaitGroup
		semaphore := make(chan struct{}, 10)

		for _, episodeRecords := range episodeFilteredGroups {
			for i := range episodeRecords {
				torrent := episodeRecords[i].Torrent
				if torrent.InfoHash == "" {
					wg.Add(1)
					go func(t *prowlarr.Torrent) {
						defer wg.Done()
						semaphore <- struct{}{}
						defer func() { <-semaphore }()

						enriched, err := ts.prowlarrClient.FetchInfoHash(t)
						if err == nil && enriched.InfoHash != "" {
							t.InfoHash = enriched.InfoHash
							t.MagnetUri = enriched.MagnetUri
						}
					}(torrent)
				}
			}
		}
		wg.Wait()
		log.Debugf("Trakt Service: Fetched InfoHash for %d series torrents", totalFiltered)
	}

	// Store each episode separately with its own cache key
	successCount := 0
	failCount := 0

	for episodeKey, episodeRecords := range episodeFilteredGroups {
		if len(episodeRecords) == 0 {
			continue
		}

		// Extract season/episode from first record (all in group have same season/episode)
		season := episodeRecords[0].Season
		episode := episodeRecords[0].Episode

		// Create episode-specific cache key: series:tt1234567:1:1
		episodeCacheKey := fmt.Sprintf("series:%s:%d:%d", imdbID, season, episode)

		// Serialize and store episode torrents
		torrentData, err := json.Marshal(episodeRecords)
		if err != nil {
			log.Errorf("Trakt Service: Failed to serialize %s torrents for %s: %v", episodeKey, title, err)
			failCount++
			continue
		}

		err = ts.database.SetTorrentResults(episodeCacheKey, imdbID, fmt.Sprintf("%s S%02dE%02d", title, season, episode), "series", torrentData)
		if err != nil {
			log.Errorf("Trakt Service: Failed to cache %s torrents for %s: %v", episodeKey, title, err)
			failCount++
			continue
		}

		successCount++
		log.Debugf("Trakt Service: Cached %d torrents for %s %s", len(episodeRecords), title, episodeKey)
	}

	log.Infof("Trakt Service: Successfully cached %d episodes for series %s (%d succeeded, %d failed)",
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

// RunNightlyPreCaching runs the nightly pre-caching process with improved efficiency
func (ts *TraktService) RunNightlyPreCaching() {
	// Attempt to acquire precache lock
	if !ts.precacheMutex.TryLock() {
		log.Warn("Trakt Service: Nightly pre-caching already in progress, skipping this run to avoid concurrent execution")
		return
	}
	defer ts.precacheMutex.Unlock()

	log.Info("Trakt Service: Starting nightly pre-caching run")
	startTime := time.Now()

	if !ts.IsConfigured() {
		log.Info("Trakt Service: Skipping nightly pre-caching - Trakt not configured")
		return
	}

	// OPTIMIZED NIGHTLY PRECACHE: Cache metadata without InfoHash (fast)
	// InfoHash enrichment happens in background after precache completes

	// Phase 1: Movies (fast, stable content)
	log.Info("Trakt Service: Phase 1 - Pre-caching movies...")
	ts.PreCachePopularMovies()  // includes box office & anticipated
	ts.PreCacheTrendingMovies() // includes most watched

	// Phase 2: Shows (slower, dynamic content with progressive caching)
	log.Info("Trakt Service: Phase 2 - Pre-caching shows with progressive season strategy...")
	ts.PreCachePopularShows()  // includes anticipated
	ts.PreCacheTrendingShows() // includes most watched

	// Phase 3: Recent years content (automated year-based precaching)
	log.Info("Trakt Service: Phase 3 - Pre-caching recent years content...")
	ts.PreCacheRecentYears()

	// Phase 4: Genre-based content
	log.Info("Trakt Service: Phase 4 - Pre-caching genre movies and shows...")
	popularGenres := []string{"action", "comedy", "drama", "horror", "sci-fi", "romance", "thriller"}
	for _, genre := range popularGenres {
		ts.PreCacheGenreMovies(genre)
		ts.PreCacheGenreShows(genre)
	}

	// Phase 5: Additional Trakt endpoints
	log.Info("Trakt Service: Phase 5 - Pre-caching additional Trakt movies and shows...")
	ts.PreCacheTopRatedShows()

	// Phase 6: Language-based content
	log.Info("Trakt Service: Phase 6 - Pre-caching language movies...")
	ts.PreCacheLanguageMovies()

	// Phase 7: Rating-based content
	log.Info("Trakt Service: Phase 7 - Pre-caching rating movies...")
	ts.PreCacheRatingMovies()

	// Phase 8: Decade-based content
	log.Info("Trakt Service: Phase 8 - Pre-caching decade movies...")
	ts.PreCacheDecadeMovies()

	// Phase 9: Similar movies content
	log.Info("Trakt Service: Phase 9 - Pre-caching similar movies...")
	ts.PreCacheSimilarMovies()

	// Phase 10: Advanced filtering combinations
	log.Info("Trakt Service: Phase 10 - Pre-caching advanced filter movies...")
	ts.PreCacheAdvancedFilterMovies()

	// Phase 11: TMDB integration (handled by TMDBService)
	log.Info("Trakt Service: Phase 11 - TMDB pre-caching handled by TMDBService")

	duration := time.Since(startTime)
	log.Infof("Trakt Service: Nightly pre-caching completed in %v", duration)

	// Get and log cache statistics
	if ts.traktCache != nil {
		stats := ts.traktCache.GetCacheStats()
		log.Infof("Trakt Service: Cache statistics after pre-cache - %v", stats)
	}

	// Trigger cache optimization immediately after precache completes
	if ts.cacheOptimizationService != nil {
		log.Info("Trakt Service: Triggering cache optimization after nightly precache")

		// Check if worker pool is still running before submitting job
		if ts.IsWorkerPoolRunning() {
			// Use worker pool instead of unbounded goroutine
			job := utils.NewSimpleJob("cache_optimization", func() error {
				ts.cacheOptimizationService.ManualOptimizeCache()
				log.Info("Trakt Service: Cache optimization completed after nightly precache")
				return nil
			}, nil)

			if err := ts.workerPool.SubmitJob(job); err != nil {
				// If worker pool is stopped, run optimization directly in current goroutine
				if err == utils.ErrWorkerPoolStopped {
					log.Warn("Trakt Service: Worker pool stopped, running cache optimization directly")
					go func() {
						ts.cacheOptimizationService.ManualOptimizeCache()
						log.Info("Trakt Service: Cache optimization completed after nightly precache (direct execution)")
					}()
				} else {
					log.Errorf("Trakt Service: Failed to submit cache optimization job: %v", err)
				}
			}
		} else {
			// Worker pool not available or stopped, run optimization directly
			log.Warn("Trakt Service: Worker pool not available, running cache optimization directly")
			go func() {
				ts.cacheOptimizationService.ManualOptimizeCache()
				log.Info("Trakt Service: Cache optimization completed after nightly precache (direct execution)")
			}()
		}
	} else {
		log.Warn("Trakt Service: Cache optimization service not available")
	}

	// Perform final WAL checkpoint after entire nightly pre-caching run
	if err := utils.CheckpointWAL(); err != nil {
		log.Warnf("Trakt Service: Final WAL checkpoint failed after nightly pre-caching: %v", err)
	} else {
		log.Info("Trakt Service: Final WAL checkpoint completed after nightly pre-caching")
	}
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
		log.Debug("Trakt Service: Stopping nightly pre-caching scheduler")
		ts.backgroundStopFn()
		ts.backgroundStopFn = nil
		ts.backgroundOnce = sync.Once{}
	}

	// Give a brief moment for any ongoing operations to complete
	// before stopping the worker pool
	time.Sleep(2 * time.Second)

	// Stop worker pool
	if ts.workerPool != nil {
		log.Debug("Trakt Service: Stopping worker pool")
		ts.workerPool.Stop()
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

// IsWorkerPoolRunning checks if the worker pool is running and available for job submission
func (ts *TraktService) IsWorkerPoolRunning() bool {
	if ts.workerPool == nil {
		return false
	}
	stats := ts.workerPool.GetStats()
	if isRunning, ok := stats["is_running"].(bool); ok {
		return isRunning
	}
	return false
}

// ForceRestartNightlyPreCaching forcefully restarts the nightly pre-caching scheduler
// This is useful when the scheduler gets stuck or doesn't restart properly after configuration changes
func (ts *TraktService) ForceRestartNightlyPreCaching() {
	log.Info("Trakt Service: Force restarting nightly pre-caching scheduler")

	// Stop the current scheduler
	ts.StopNightlyPreCaching()

	// Wait a bit longer to ensure everything is stopped
	time.Sleep(3 * time.Second)

	// Start the scheduler again
	ts.StartNightlyPreCaching()

	log.Info("Trakt Service: Nightly pre-caching scheduler force restart completed")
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
		cacheKey := fmt.Sprintf("movie:%s", movie.IDs.IMDB)
		if !forceRefresh && ts.database != nil {
			if cacheAge, err := ts.database.GetTorrentCacheAge(cacheKey); err == nil {
				if cacheAge < 7*24 {
					log.Debugf("Trakt Service: %s - Skipping %s (cached %.1f hours ago, fresh)", label, movie.Title, cacheAge)
					skipped++
					continue
				}
				log.Infof("Trakt Service: %s - Refreshing %s (cached %.1f days ago, stale)", label, movie.Title, cacheAge/24)
				refreshed++
			}
		}

		if ts.preCacheMovieContentWithForce(movie.IDs.IMDB, movie.Title, forceRefresh) {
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
		cacheKey := fmt.Sprintf("series:%s", show.IDs.IMDB)
		if !forceRefresh && ts.database != nil {
			if cacheAge, err := ts.database.GetTorrentCacheAge(cacheKey); err == nil {
				if cacheAge < 7*24 {
					log.Debugf("Trakt Service: %s - Skipping %s (cached %.1f hours ago, fresh)", label, show.Title, cacheAge)
					skipped++
					continue
				}
				log.Infof("Trakt Service: %s - Refreshing %s (cached %.1f days ago, stale)", label, show.Title, cacheAge/24)
				refreshed++
			}
		}

		if seasons := ts.preCacheShowSeasons(show.IDs.IMDB, show.Title, showType); seasons > 0 {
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
		log.Warn("Trakt Service: Skipping genre movies - SQLite database not available")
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
		log.Warn("Trakt Service: Skipping genre shows - SQLite database not available")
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
		log.Warn("Trakt Service: Skipping top rated movies - SQLite database not available")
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
		log.Warn("Trakt Service: Skipping top rated shows - SQLite database not available")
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
	popularGenres := []string{"action", "comedy", "drama", "horror", "sci-fi", "romance", "thriller"}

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
		log.Warnf("Trakt Service: Skipping movies from year %d - SQLite database not available", year)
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
		log.Warnf("Trakt Service: Skipping shows from year %d - SQLite database not available", year)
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
		log.Warn("Trakt Service: Skipping played movies - SQLite database not available")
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
		log.Warn("Trakt Service: Skipping language movies - SQLite database not available")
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
		log.Warn("Trakt Service: Skipping rating movies - SQLite database not available")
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
		log.Warn("Trakt Service: Skipping decade movies - SQLite database not available")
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
		log.Warn("Trakt Service: Skipping similar movies - SQLite database not available")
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
		log.Warn("Trakt Service: Skipping advanced filter movies - SQLite database not available")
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
		{"recent-sci-fi", "sci-fi", 2015, 2024, "7.0", 50},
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

// filterTorrentsWithUserSettings applies user-defined filtering using unified pipeline
func (ts *TraktService) filterTorrentsWithUserSettings(records []appmodel.CachedStreamRecord, contentType, expectedTitle, expectedIMDBID string) []appmodel.CachedStreamRecord {
	if len(records) == 0 {
		return records
	}

	// First, validate and filter records for quality
	validRecords := ts.validateAndFilterRecords(records, expectedTitle, expectedIMDBID)
	if len(validRecords) == 0 {
		return validRecords
	}

	// If no filtering pipeline is available, fall back to simple top 5
	if ts.filteringPipeline == nil {
		log.Debugf("Trakt Service: No filtering pipeline available, using fallback filtering (top 5)")
		return ts.fallbackTopRecords(validRecords, 5)
	}

	// Use unified filtering pipeline
	options := PreCachingOptions()
	options.ContentType = contentType
	options.ContentID = expectedIMDBID
	options.LogFiltering = true

	// Process through unified pipeline
	filteredRecords, result := ts.filteringPipeline.ProcessCachedStreamRecords(validRecords, options)

	// Log results
	log.Debugf("Trakt Service: Pipeline processed %d → %d records for %s (filtered: %d, final: %d)",
		len(validRecords), len(filteredRecords), expectedTitle, result.FilteredCount, result.FinalCount)

	return filteredRecords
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

// validateAndFilterRecords validates torrent records against expected movie/show metadata
func (ts *TraktService) validateAndFilterRecords(records []appmodel.CachedStreamRecord, expectedTitle, expectedIMDBID string) []appmodel.CachedStreamRecord {
	validRecords := make([]appmodel.CachedStreamRecord, 0, len(records))

	log.Debugf("Trakt Service: Validating %d torrents for '%s' (IMDB: %s)", len(records), expectedTitle, expectedIMDBID)

	for i, record := range records {
		if record.Torrent == nil {
			log.Debugf("Trakt Service: Record %d skipped - no torrent data", i)
			continue
		}

		torrentTitle := record.Torrent.Title
		log.Debugf("Trakt Service: Checking torrent %d: '%s'", i, torrentTitle)

		// Check IMDB ID match (highest priority) - works for both movies and series
		if record.Torrent.Imdb != 0 && expectedIMDBID != "" {
			expectedIMDBInt := ts.parseIMDBIDToUint(expectedIMDBID)
			if expectedIMDBInt != 0 && record.Torrent.Imdb == expectedIMDBInt {
				log.Debugf("Trakt Service: Torrent %d passed - IMDB ID match", i)
				validRecords = append(validRecords, record)
				continue
			}
		}

		// For series, also check if the torrent title contains the series name
		if record.ContentType == "series" {
			if ts.isSeriesTitleInTorrent(torrentTitle, expectedTitle) {
				log.Debugf("Trakt Service: Torrent %d passed - series title match", i)
				validRecords = append(validRecords, record)
				continue
			}
		}

		// Check title similarity (fallback)
		if record.TitleInfo != nil && record.TitleInfo.Title != "" {
			if ts.isTitleSimilar(record.TitleInfo.Title, expectedTitle) {
				log.Debugf("Trakt Service: Torrent %d passed - title info similarity", i)
				validRecords = append(validRecords, record)
				continue
			}
		}

		// Check torrent title similarity (last resort)
		if ts.isTitleSimilar(torrentTitle, expectedTitle) {
			log.Debugf("Trakt Service: Torrent %d passed - torrent title similarity", i)
			validRecords = append(validRecords, record)
		} else {
			log.Debugf("Trakt Service: Torrent %d rejected - no match criteria met", i)
		}
	}

	log.Debugf("Trakt Service: Validation complete - %d/%d torrents passed", len(validRecords), len(records))
	return validRecords
}

// isTitleSimilar checks if two titles are similar enough to be considered the same content
func (ts *TraktService) isTitleSimilar(title1, title2 string) bool {
	if title1 == "" || title2 == "" {
		return false
	}

	// Normalize titles
	norm1 := strings.ToLower(strings.TrimSpace(title1))
	norm2 := strings.ToLower(strings.TrimSpace(title2))

	// Exact match
	if norm1 == norm2 {
		return true
	}

	// Calculate similarity
	similarity := ts.calculateTitleSimilarity(norm1, norm2)
	return similarity >= 0.7 // 70% similarity threshold
}

// calculateTitleSimilarity calculates similarity between two titles using simple token matching
func (ts *TraktService) calculateTitleSimilarity(title1, title2 string) float64 {
	// Remove common words that don't affect matching
	commonWords := map[string]bool{
		"the": true, "a": true, "an": true, "and": true, "or": true, "but": true,
		"in": true, "on": true, "at": true, "to": true, "for": true, "of": true,
		"with": true, "by": true, "from": true, "up": true, "about": true, "into": true,
	}

	log.Debugf("Trakt Service: Calculating similarity between '%s' and '%s'", title1, title2)

	// Tokenize titles
	tokens1 := ts.tokenizeTitle(title1, commonWords)
	tokens2 := ts.tokenizeTitle(title2, commonWords)

	if len(tokens1) == 0 && len(tokens2) == 0 {
		return 1.0
	}
	if len(tokens1) == 0 || len(tokens2) == 0 {
		return 0.0
	}

	// Calculate Jaccard similarity
	intersection := 0
	for token := range tokens1 {
		if tokens2[token] {
			intersection++
		}
	}

	union := len(tokens1) + len(tokens2) - intersection
	if union == 0 {
		log.Debugf("Trakt Service: Similarity = 0.0 (empty union)")
		return 0.0
	}

	similarity := float64(intersection) / float64(union)
	log.Debugf("Trakt Service: Similarity = %.2f (intersection: %d, union: %d)", similarity, intersection, union)
	return similarity
}

// tokenizeTitle tokenizes a title into a set of meaningful words
func (ts *TraktService) tokenizeTitle(title string, commonWords map[string]bool) map[string]bool {
	tokens := make(map[string]bool)
	log.Debugf("Trakt Service: Tokenizing title: '%s'", title)

	// Split by common delimiters
	words := strings.FieldsFunc(title, func(r rune) bool {
		return r == ' ' || r == '-' || r == '_' || r == '.' || r == ',' || r == ':' || r == ';'
	})

	for _, word := range words {
		word = strings.TrimSpace(word)
		if len(word) > 1 && !commonWords[word] {
			tokens[word] = true
		}
	}

	var tokenList []string
	for token := range tokens {
		tokenList = append(tokenList, token)
	}
	log.Debugf("Trakt Service: Extracted tokens: %v", tokenList)

	return tokens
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

// isSeriesTitleInTorrent checks if a series title appears in a torrent title
func (ts *TraktService) isSeriesTitleInTorrent(torrentTitle, seriesTitle string) bool {
	if torrentTitle == "" || seriesTitle == "" {
		return false
	}

	// Normalize both titles
	torrentLower := strings.ToLower(torrentTitle)
	seriesLower := strings.ToLower(seriesTitle)

	// Check if series title appears in torrent title
	if strings.Contains(torrentLower, seriesLower) {
		return true
	}

	// Check for common variations (remove "the", "a", etc.)
	seriesTokens := ts.tokenizeTitle(seriesLower, map[string]bool{
		"the": true, "a": true, "an": true, "and": true, "or": true, "but": true,
		"in": true, "on": true, "at": true, "to": true, "for": true, "of": true,
		"with": true, "by": true, "from": true, "up": true, "about": true, "into": true,
	})

	// Check if most series tokens appear in torrent title
	tokenCount := 0
	matchedTokens := 0
	for token := range seriesTokens {
		tokenCount++
		if strings.Contains(torrentLower, token) {
			matchedTokens++
		}
	}

	// Require at least 70% of meaningful tokens to match
	if tokenCount > 0 {
		return float64(matchedTokens)/float64(tokenCount) >= 0.7
	}

	return false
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
