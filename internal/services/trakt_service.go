package services

import (
	"encoding/json"
	"fmt"
	"os"
	"strconv"
	"strings"
	"time"

	"gitlab.com/dx616b/streamx/internal/cinemeta"
    appmodel "gitlab.com/dx616b/streamx/internal/model"
	"gitlab.com/dx616b/streamx/internal/database"
	"gitlab.com/dx616b/streamx/internal/model"
	"gitlab.com/dx616b/streamx/internal/prowlarr"
	"gitlab.com/dx616b/streamx/internal/titleparser"
	"gitlab.com/dx616b/streamx/internal/trakt"
	"github.com/gofiber/fiber/v2"
    "gitlab.com/dx616b/streamx/internal/logging"
)

// TraktService handles all Trakt-related functionality
type TraktService struct {
	traktClient             *trakt.Trakt
	traktCache              *database.TraktCache
	database                *database.Database
	prowlarrClient          *prowlarr.Prowlarr
	cacheOptimizationService *CacheOptimizationService
	seriesService           *SeriesService
	cinemetaClient          *cinemeta.CineMeta
}

// NewTraktService creates a new Trakt service instance
func NewTraktService(traktClient *trakt.Trakt, traktCache *database.TraktCache, database *database.Database, prowlarrClient *prowlarr.Prowlarr, cacheOptimizationService *CacheOptimizationService, cinemetaClient *cinemeta.CineMeta) *TraktService {
	return &TraktService{
		traktClient:             traktClient,
		traktCache:              traktCache,
		database:                database,
		prowlarrClient:          prowlarrClient,
		cacheOptimizationService: cacheOptimizationService,
		seriesService:           NewSeriesService(), // Will be updated with episode discovery services
		cinemetaClient:          cinemetaClient,
	}
}

// SetSeriesService sets the series service with episode discovery capabilities
func (ts *TraktService) SetSeriesService(seriesService *SeriesService) {
	ts.seriesService = seriesService
}

// HandleTraktTrending handles the /trakt/trending endpoint
func (ts *TraktService) HandleTraktTrending(c *fiber.Ctx) error {
	contentType := c.Query("type", "movies")
	limit := c.QueryInt("limit", 20)
	
	if limit > 100 {
		limit = 100 // Cap at 100 for performance
	}
	
	// Check if Trakt cache is available
	if ts.traktCache == nil || ts.database == nil {
		return c.JSON(fiber.Map{
			"error": "Trakt cache not available - SQLite database not initialized",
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
		return c.JSON(fiber.Map{
			"type":    "trending_movies",
			"count":   len(movies),
			"movies":  movies,
			"updated": time.Now().Unix(),
		})
	case "shows":
		shows, err := ts.traktCache.GetTrendingShows(limit)
		if err != nil {
			return c.Status(500).JSON(fiber.Map{
				"error": fmt.Sprintf("Failed to fetch trending shows: %v", err),
			})
		}
		return c.JSON(fiber.Map{
			"type":    "trending_shows",
			"count":   len(shows),
			"shows":   shows,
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
	// Check if Trakt cache is available
	if ts.traktCache == nil || ts.database == nil {
		return c.JSON(fiber.Map{
			"error": "Trakt cache not available - SQLite database not initialized",
			"timestamp": time.Now().Unix(),
		})
	}
	
	// Get trending movies
	trendingMovies, trendingMoviesErr := ts.traktCache.GetTrendingMovies(5)
	
	// Get popular movies
	popularMovies, popularMoviesErr := ts.traktCache.GetPopularMovies(5)
	
	// Get trending shows
	trendingShows, trendingShowsErr := ts.traktCache.GetTrendingShows(5)
	
	// Get popular shows
	popularShows, popularShowsErr := ts.traktCache.GetPopularShows(5)
	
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
		"timestamp": time.Now().Unix(),
	}
	
	// Add trending movies (or error info)
	if trendingMoviesErr != nil {
		debugInfo["trakt_cache_debug"].(fiber.Map)["trending_movies"] = fiber.Map{
			"error": trendingMoviesErr.Error(),
			"status": "failed",
		}
	} else {
		debugInfo["trakt_cache_debug"].(fiber.Map)["trending_movies"] = fiber.Map{
			"count": len(trendingMovies),
			"sample": trendingMovies,
			"status": "success",
		}
	}
	
	// Add popular movies (or error info)
	if popularMoviesErr != nil {
		debugInfo["trakt_cache_debug"].(fiber.Map)["popular_movies"] = fiber.Map{
			"error": popularMoviesErr.Error(),
			"status": "failed",
		}
	} else {
		debugInfo["trakt_cache_debug"].(fiber.Map)["popular_movies"] = fiber.Map{
			"count": len(popularMovies),
			"sample": popularMovies,
			"status": "success",
		}
	}
	
	// Add trending shows (or error info)
	if trendingShowsErr != nil {
		debugInfo["trakt_cache_debug"].(fiber.Map)["trending_shows"] = fiber.Map{
			"error": trendingShowsErr.Error(),
			"status": "failed",
		}
	} else {
		debugInfo["trakt_cache_debug"].(fiber.Map)["trending_shows"] = fiber.Map{
			"count": len(trendingShows),
			"sample": trendingShows,
			"status": "success",
		}
	}
	
	// Add popular shows (or error info)
	if popularShowsErr != nil {
		debugInfo["trakt_cache_debug"].(fiber.Map)["popular_shows"] = fiber.Map{
			"error": popularShowsErr.Error(),
			"status": "failed",
		}
	} else {
		debugInfo["trakt_cache_debug"].(fiber.Map)["popular_shows"] = fiber.Map{
			"count": len(popularShows),
			"sample": popularShows,
			"status": "success",
		}
	}
	
	return c.JSON(debugInfo)
}

// WarmTraktCache starts Trakt cache warming
func (ts *TraktService) WarmTraktCache() {
	log.Debug("Trakt Service: Starting Trakt cache warming")
	
	// Skip Trakt cache warming if database is not available
	if ts.database == nil || ts.traktCache == nil || !ts.traktCache.IsAvailable() {
		log.Warn("Trakt Service: Skipping Trakt cache warming - SQLite database not available")
		return
	}
	
	// Warm trending movies cache
	log.Debug("Trakt Service: Loading trending movies...")
	_, err := ts.traktCache.GetTrendingMovies(50)
	if err != nil {
		log.Errorf("Trakt Service: Failed to load trending movies: %v", err)
	}
	
	// Warm popular movies cache
	log.Debug("Trakt Service: Loading popular movies...")
	_, err = ts.traktCache.GetPopularMovies(50)
	if err != nil {
		log.Errorf("Trakt Service: Failed to load popular movies: %v", err)
	}
	
	// Warm trending shows cache
	log.Debug("Trakt Service: Loading trending shows...")
	_, err = ts.traktCache.GetTrendingShows(50)
	if err != nil {
		log.Errorf("Trakt Service: Failed to load trending shows: %v", err)
	}
	
	// Warm popular shows cache
	log.Debug("Trakt Service: Loading popular shows...")
	_, err = ts.traktCache.GetPopularShows(50)
	if err != nil {
		log.Errorf("Trakt Service: Failed to load popular shows: %v", err)
	}
	
	log.Debug("Trakt Service: Trakt cache warming completed")
}

// PreCachePopularMovies pre-caches popular movies for better performance
func (ts *TraktService) PreCachePopularMovies() {
	log.Debug("Trakt Service: Pre-caching popular movies...")
	
	// Check if Trakt cache is available
	if ts.traktCache == nil || ts.database == nil {
		log.Warn("Trakt Service: Skipping popular movies - SQLite database not available")
		return
	}
	
	movies, err := ts.traktCache.GetPopularMovies(20) // Top 20 popular movies
	if err != nil {
		log.Errorf("Trakt Service: Failed to get popular movies: %v", err)
		return
	}

	count := 0
	failed := 0
	for _, movie := range movies {
		if movie.IDs.IMDB != "" {
			success := ts.preCacheMovieContent(movie.IDs.IMDB, movie.Title)
			if success {
				count++
			} else {
				failed++
			}
			// Rate limiting: 500ms delay between requests to avoid overwhelming Prowlarr
			time.Sleep(500 * time.Millisecond)
		} else {
			log.Warnf("Trakt Service: Skipping movie without IMDB ID: %s", movie.Title)
			failed++
		}
	}

	log.Infof("Trakt Service: Popular movies pre-cache summary - %d successful, %d failed out of %d total", count, failed, len(movies))
}

// PreCacheTrendingMovies pre-caches trending movies for better performance
func (ts *TraktService) PreCacheTrendingMovies() {
	log.Debug("Trakt Service: Pre-caching trending movies...")
	
	// Check if Trakt cache is available
	if ts.traktCache == nil || ts.database == nil {
		log.Warn("Trakt Service: Skipping trending movies - SQLite database not available")
		return
	}
	
	movies, err := ts.traktCache.GetTrendingMovies(10) // Top 10 trending movies
	if err != nil {
		log.Errorf("Trakt Service: Failed to get trending movies: %v", err)
		return
	}

	count := 0
	failed := 0
	for _, movie := range movies {
		if movie.IDs.IMDB != "" {
			success := ts.preCacheMovieContent(movie.IDs.IMDB, movie.Title)
			if success {
				count++
			} else {
				failed++
			}
			// Rate limiting: 500ms delay between requests
			time.Sleep(500 * time.Millisecond)
		} else {
			log.Warnf("Trakt Service: Skipping movie without IMDB ID: %s", movie.Title)
			failed++
		}
	}

	log.Infof("Trakt Service: Trending movies pre-cache summary - %d successful, %d failed out of %d total", count, failed, len(movies))
}

// PreCachePopularShows pre-caches popular shows with season-based strategy
func (ts *TraktService) PreCachePopularShows() {
	log.Debug("Trakt Service: Pre-caching popular shows with season-based strategy...")
	
	// Check if Trakt cache is available
	if ts.traktCache == nil || ts.database == nil {
		log.Warn("Trakt Service: Skipping popular shows - SQLite database not available")
		return
	}
	
	shows, err := ts.traktCache.GetPopularShows(12) // Top 12 popular shows (reduced for season caching)
	if err != nil {
        log.Errorf("Trakt Service: Failed to get popular shows: %v", err)
		return
	}
	
	count := 0
	failed := 0
	for _, show := range shows {
		if show.IDs.IMDB != "" {
			// Multi-tier season caching strategy
			seasonsCount := ts.preCacheShowSeasons(show.IDs.IMDB, show.Title, "popular")
			if seasonsCount > 0 {
				count++
			} else {
				failed++
			}
			// Rate limiting: 1 second between shows for season processing
			time.Sleep(1 * time.Second)
		} else {
        log.Warnf("Trakt Service: Skipping show without IMDB ID: %s", show.Title)
			failed++
		}
	}

        log.Infof("Trakt Service: Popular shows pre-cache summary - %d successful, %d failed out of %d total", count, failed, len(shows))
}

// PreCacheTrendingShows pre-caches trending shows with season-based strategy
func (ts *TraktService) PreCacheTrendingShows() {
	log.Debug("Trakt Service: Pre-caching trending shows with season-based strategy...")
	
	// Check if Trakt cache is available
	if ts.traktCache == nil || ts.database == nil {
		log.Warn("Trakt Service: Skipping trending shows - SQLite database not available")
		return
	}
	
	shows, err := ts.traktCache.GetTrendingShows(8) // Top 8 trending shows (reduced for season caching)
	if err != nil {
        log.Errorf("Trakt Service: Failed to get trending shows: %v", err)
		return
	}
	
	count := 0
	failed := 0
	for _, show := range shows {
		if show.IDs.IMDB != "" {
			// Multi-tier season caching strategy
			seasonsCount := ts.preCacheShowSeasons(show.IDs.IMDB, show.Title, "trending")
			if seasonsCount > 0 {
				count++
			} else {
				failed++
			}
			// Rate limiting: 1 second between shows
			time.Sleep(1 * time.Second)
		} else {
        log.Warnf("Trakt Service: Skipping show without IMDB ID: %s", show.Title)
			failed++
		}
	}

        log.Infof("Trakt Service: Trending shows pre-cache summary - %d successful, %d failed out of %d total", count, failed, len(shows))
}

// preCacheMovieContent pre-caches torrents for a specific movie
func (ts *TraktService) preCacheMovieContent(imdbID, title string) bool {
	if ts.prowlarrClient == nil {
		return false
	}
	
        log.Infof("Trakt Service: Pre-caching torrents for %s (%s)", title, imdbID)
	
	// Get environment tags for pre-caching
	prowlarrTags := os.Getenv("PROWLARR_TAGS")
	if prowlarrTags == "" {
		log.Debugf("Trakt Service: No PROWLARR_TAGS environment variable set")
	}
	
	// Parse user tags for Prowlarr search
	var requestedTags []int
	if prowlarrTags != "" {
		tagStrings := strings.Split(prowlarrTags, ",")
		for _, tagStr := range tagStrings {
			tagStr = strings.TrimSpace(tagStr)
			if tagStr == "" {
				continue
			}
			
			// Try to parse as number first
			if tagID, err := strconv.Atoi(tagStr); err == nil {
				requestedTags = append(requestedTags, tagID)
			} else {
				// Resolve tag name to ID
				allTags, err := ts.prowlarrClient.GetAllTags()
				if err == nil {
					for _, tag := range allTags {
						if strings.EqualFold(tag.Label, tagStr) {
							requestedTags = append(requestedTags, tag.ID)
							break
						}
					}
				}
			}
		}
	}
	
	// Search for torrents using Prowlarr
	torrents, err := ts.prowlarrClient.SearchMoviesByTags(title, requestedTags)
	if err != nil {
        log.Warnf("Trakt Service: Failed to search torrents for %s: %v", title, err)
		return false
	}
	
	if len(torrents) == 0 {
		log.Debugf("Trakt Service: No torrents found for %s", title)
		return false
	}
	
    // Convert to canonical cached stream records
    var records []appmodel.CachedStreamRecord
	for _, torrent := range torrents {
		// Parse torrent title to get metadata
		titleInfo := titleparser.Parse(torrent.Title)
		
        record := appmodel.CachedStreamRecord{
            ContentType: "movie",
            ID:          imdbID,
            MetaInfo: &model.MetaInfo{
                Name:     title,
                FromYear: 2000,
                ToYear:   2030,
            },
            Torrent:  torrent,
            TitleInfo: titleInfo,
        }
        records = append(records, record)
	}
	
	// Cache the results using a cache key
    cacheKey := fmt.Sprintf("movie:%s", imdbID)
	
	// Serialize torrent records for caching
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
	
        log.Infof("Trakt Service: Cached %d torrents for %s", len(torrents), title)
	return true
}

// preCacheShowContent pre-caches torrents for a specific show
func (ts *TraktService) preCacheShowContent(imdbID, title string) bool {
	if ts.prowlarrClient == nil {
		return false
	}
	
        log.Infof("Trakt Service: Pre-caching torrents for %s (%s)", title, imdbID)
	
	// Get environment tags for pre-caching
	prowlarrTags := os.Getenv("PROWLARR_TAGS")
	if prowlarrTags == "" {
		log.Debugf("Trakt Service: No PROWLARR_TAGS environment variable set")
	}
	
	// Parse user tags for Prowlarr search
	var requestedTags []int
	if prowlarrTags != "" {
		tagStrings := strings.Split(prowlarrTags, ",")
		for _, tagStr := range tagStrings {
			tagStr = strings.TrimSpace(tagStr)
			if tagStr == "" {
				continue
			}
			
			// Try to parse as number first
			if tagID, err := strconv.Atoi(tagStr); err == nil {
				requestedTags = append(requestedTags, tagID)
			} else {
				// Resolve tag name to ID
				allTags, err := ts.prowlarrClient.GetAllTags()
				if err == nil {
					for _, tag := range allTags {
						if strings.EqualFold(tag.Label, tagStr) {
							requestedTags = append(requestedTags, tag.ID)
							break
						}
					}
				}
			}
		}
	}
	
	// Search for show torrents using Prowlarr
	torrents, err := ts.prowlarrClient.SearchSeriesByTags(title, requestedTags)
	if err != nil {
        log.Errorf("Trakt Service: Failed to search torrents for %s: %v", title, err)
		return false
	}
	
	if len(torrents) == 0 {
        log.Infof("Trakt Service: No torrents found for %s", title)
		return false
	}
	
    // Convert to canonical cached stream records
    var records []appmodel.CachedStreamRecord
	for _, torrent := range torrents {
		// Parse torrent title to get metadata
		titleInfo := titleparser.Parse(torrent.Title)
		
        record := appmodel.CachedStreamRecord{
            ContentType: "series",
            ID:          imdbID,
            MetaInfo: &model.MetaInfo{
                Name:     title,
                FromYear: 2000,
                ToYear:   2030,
            },
            Torrent:  torrent,
            TitleInfo: titleInfo,
        }
        records = append(records, record)
	}
	
	// Cache the results using a cache key
    cacheKey := fmt.Sprintf("series:%s", imdbID)
	
	// Serialize torrent records for caching
	torrentData, err := json.Marshal(records)
	if err != nil {
        log.Errorf("Trakt Service: Failed to serialize torrents for %s: %v", title, err)
		return false
	}
	
	// Store in database for caching
    if ts.database != nil {
        err = ts.database.SetTorrentResults(cacheKey, imdbID, title, "series", torrentData)
    } else {
        err = fmt.Errorf("database unavailable")
    }
	if err != nil {
        log.Errorf("Trakt Service: Failed to cache torrents for %s: %v", title, err)
		return false
	}
	
        log.Infof("Trakt Service: Cached %d torrents for %s", len(torrents), title)
	return true
}

// preCacheShowSeasons implements multi-tier season caching strategy with episode-specific caching
func (ts *TraktService) preCacheShowSeasons(imdbID, title, showType string) int {
	if ts.prowlarrClient == nil {
		return 0
	}
	
        log.Infof("Trakt Service: Pre-caching seasons with episode-specific strategy for %s show: %s (%s)", showType, title, imdbID)
	
	seasonsToCache := ts.determineSeasonStrategyWithIMDB(imdbID, title, showType)
	successCount := 0
	
	for _, seasonNum := range seasonsToCache {
		if seasonNum <= 0 {
        log.Warnf("Trakt Service: Skipping invalid season %d for %s", seasonNum, title)
			continue
		}

		success := ts.preCacheShowSeasonEpisodes(imdbID, title, seasonNum)
		if success {
			successCount++
		} else {
        log.Warnf("Trakt Service: Failed to pre-cache season %d for %s", seasonNum, title)
		}

		// Brief delay between seasons to avoid overwhelming Prowlarr
		time.Sleep(1 * time.Second)
	}

        log.Infof("Trakt Service: Season pre-cache summary for %s - %d successful, %d failed out of %d total seasons",
		title, successCount, len(seasonsToCache)-successCount, len(seasonsToCache))
	return successCount
}

// determineSeasonStrategyWithIMDB decides which seasons to cache using IMDB ID for dynamic season count
func (ts *TraktService) determineSeasonStrategyWithIMDB(imdbID, title, showType string) []int {
	// Get current day of month for progressive caching rotation
	currentDay := time.Now().Day()
	
	// Sequential progressive caching strategy (respects chronological order)
	var seasons []int
	
	// Always start with Season 1 (mandatory first watch)
	seasons = append(seasons, 1)
	
	// Sequential progression based on day groups (5-day cycles)
	dayGroup := (currentDay - 1) % 5 // 5-day rotation groups (0-4)
	
	switch dayGroup {
	case 0: // Days 1, 6, 11, 16, 21, 26, 31
		// Early seasons: 1, 2 (most common viewing pattern)
		seasons = append(seasons, 2)
		
	case 1: // Days 2, 7, 12, 17, 22, 27
		// Early-mid seasons: 1, 2, 3 (common binge pattern)
		seasons = append(seasons, 2, 3)
		
	case 2: // Days 3, 8, 13, 18, 23, 28
		// Mid seasons: 1, 2, 3, 4 (established series)
		seasons = append(seasons, 2, 3, 4)
		
	case 3: // Days 4, 9, 14, 19, 24, 29
		// Extended seasons: 1, 2, 3, 4, 5 (long series)
		seasons = append(seasons, 2, 3, 4, 5)
		
	case 4: // Days 5, 10, 15, 20, 25, 30
		// Full seasons: 1, 2, 3, 4, 5, 6+ (complete series)
		seasons = append(seasons, 2, 3, 4, 5, 6)
		if showType == "popular" {
			seasons = append(seasons, 7, 8) // Extra seasons for popular shows
		}
		
	default:
		// Fallback: early seasons
		seasons = append(seasons, 2)
	}
	
	// Use IMDB ID to get actual season count from CineMeta
	seasons = ts.adjustForKnownSeriesWithIMDB(imdbID, title, seasons)
	
        log.Infof("Trakt Service: Sequential progressive strategy for %s (%s) on day %d (group %d): %v", 
		title, showType, currentDay, dayGroup, seasons)
	return seasons
}

// determineSeasonStrategy decides which seasons to cache based on sequential progressive strategy (legacy)
func (ts *TraktService) determineSeasonStrategy(title, showType string) []int {
	// Get current day of month for progressive caching rotation
	currentDay := time.Now().Day()
	
	// Sequential progressive caching strategy (respects chronological order)
	var seasons []int
	
	// Always start with Season 1 (mandatory first watch)
	seasons = append(seasons, 1)
	
	// Sequential progression based on day groups (5-day cycles)
	dayGroup := (currentDay - 1) % 5 // 5-day rotation groups (0-4)
	
	switch dayGroup {
	case 0: // Days 1, 6, 11, 16, 21, 26, 31
		// Early seasons: 1, 2 (most common viewing pattern)
		seasons = append(seasons, 2)
		
	case 1: // Days 2, 7, 12, 17, 22, 27
		// Early-mid seasons: 1, 2, 3 (common binge pattern)
		seasons = append(seasons, 2, 3)
		
	case 2: // Days 3, 8, 13, 18, 23, 28
		// Mid seasons: 1, 2, 3, 4 (established series)
		seasons = append(seasons, 2, 3, 4)
		
	case 3: // Days 4, 9, 14, 19, 24, 29
		// Extended seasons: 1, 2, 3, 4, 5 (long series)
		seasons = append(seasons, 2, 3, 4, 5)
		
	case 4: // Days 5, 10, 15, 20, 25, 30
		// Full seasons: 1, 2, 3, 4, 5, 6+ (complete series)
		seasons = append(seasons, 2, 3, 4, 5, 6)
		if showType == "popular" {
			seasons = append(seasons, 7, 8) // Extra seasons for popular shows
		}
		
	default:
		// Fallback: early seasons
		seasons = append(seasons, 2)
	}
	
	// Show-specific adjustments for known series (filter out non-existent seasons)
	seasons = ts.adjustForKnownSeries(title, seasons)
	
        log.Infof("Trakt Service: Sequential progressive strategy for %s (%s) on day %d (group %d): %v", 
		title, showType, currentDay, dayGroup, seasons)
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

// adjustForKnownSeries adjusts season list based on dynamic series information from CineMeta (legacy)
func (ts *TraktService) adjustForKnownSeries(title string, seasons []int) []int {
	// Try to get actual season count from CineMeta for dynamic adjustment
	maxSeasons := ts.getSeriesSeasonCount(title)
	
	// If we couldn't get season count from CineMeta, use intelligent defaults
	if maxSeasons == 0 {
		// Most shows have 1-8 seasons, with very few having more than 10
		maxSeasons = 8 // Conservative default
		
		// If we're requesting many seasons, allow more (for long-running series)
		if len(seasons) > 6 {
			maxSeasons = 12 // Allow up to 12 seasons for long-running series
		}
	}
	
	log.Debugf("Trakt Service: Adjusting seasons for %s - limiting to %d seasons (requested: %v)", title, maxSeasons, seasons)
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

// getSeriesSeasonCount attempts to get the actual season count for a series from CineMeta (legacy)
func (ts *TraktService) getSeriesSeasonCount(title string) int {
	if ts.cinemetaClient == nil {
		log.Debugf("Trakt Service: CineMeta client not available for season count lookup")
		return 0
	}
	
	// Try to extract IMDB ID from title or use title directly
	// This is a simplified approach - in a real implementation, you'd want to
	// match the title to an IMDB ID first
	imdbID := ts.extractIMDBIDFromTitle(title)
	if imdbID == "" {
		log.Debugf("Trakt Service: Could not extract IMDB ID from title: %s", title)
		return 0
	}
	
	// Query CineMeta for series information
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

// extractIMDBIDFromTitle attempts to extract IMDB ID from title (simplified implementation)
func (ts *TraktService) extractIMDBIDFromTitle(title string) string {
	// This is a simplified implementation
	// In a real scenario, you'd want to use the actual IMDB ID from the Trakt data
	// For now, we'll return empty string to indicate we need the IMDB ID from elsewhere
	return ""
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

// preCacheShowSeasonEpisodes pre-caches torrents for specific episodes in a season using SeriesService filtering
func (ts *TraktService) preCacheShowSeasonEpisodes(imdbID, title string, season int) bool {
	if ts.prowlarrClient == nil {
		return false
	}
	
        log.Infof("Trakt Service: Pre-caching episode-specific torrents for %s Season %d (%s)", title, season, imdbID)
	
	// Get environment tags for pre-caching
	prowlarrTags := os.Getenv("PROWLARR_TAGS")
	if prowlarrTags == "" {
		log.Debugf("Trakt Service: No PROWLARR_TAGS environment variable set")
	}
	
	// Parse user tags for Prowlarr search
	var requestedTags []int
	if prowlarrTags != "" {
		tagStrings := strings.Split(prowlarrTags, ",")
		for _, tagStr := range tagStrings {
			tagStr = strings.TrimSpace(tagStr)
			if tagStr == "" {
				continue
			}
			
			// Try to parse as number first
			if tagID, err := strconv.Atoi(tagStr); err == nil {
				requestedTags = append(requestedTags, tagID)
			} else {
				// Resolve tag name to ID
				allTags, err := ts.prowlarrClient.GetAllTags()
				if err == nil {
					for _, tag := range allTags {
						if strings.EqualFold(tag.Label, tagStr) {
							requestedTags = append(requestedTags, tag.ID)
							break
						}
					}
				}
			}
		}
	}
	
	// Search for season-specific torrents using Prowlarr
	seasonQuery := fmt.Sprintf("%s Season %d", title, season)
	torrents, err := ts.prowlarrClient.SearchSeriesByTags(seasonQuery, requestedTags)
	if err != nil {
        log.Errorf("Trakt Service: Failed to search torrents for %s: %v", seasonQuery, err)
		return false
	}
	
	if len(torrents) == 0 {
        log.Infof("Trakt Service: No torrents found for %s", seasonQuery)
		return false
	}
	
    // Group torrents by episode and cache each episode separately
	episodeGroups := make(map[int][]*prowlarr.Torrent)
	
	for _, torrent := range torrents {
		// Parse torrent title to get metadata
		titleInfo := titleparser.Parse(torrent.Title)
		
		// Only cache torrents that have valid episode information
		if titleInfo.Episode > 0 && titleInfo.FromSeason == season {
			episodeGroups[titleInfo.Episode] = append(episodeGroups[titleInfo.Episode], torrent)
		}
	}
	
	// Cache each episode separately using SeriesService filtering
	successCount := 0
	for episode, episodeTorrents := range episodeGroups {
		if len(episodeTorrents) == 0 {
			continue
		}
		
        // Create canonical records for this episode
        var records []appmodel.CachedStreamRecord
		for _, torrent := range episodeTorrents {
			titleInfo := titleparser.Parse(torrent.Title)
			
            record := appmodel.CachedStreamRecord{
                ContentType: "series",
                ID:          fmt.Sprintf("%s:%d:%d", imdbID, season, episode),
                Season:      season,
                Episode:     episode,
                MetaInfo: &model.MetaInfo{
                    Name:     fmt.Sprintf("%s S%02dE%02d", title, season, episode),
                    FromYear: 2000,
                    ToYear:   2030,
                },
                Torrent:  torrent,
                TitleInfo: titleInfo,
            }
            records = append(records, record)
		}
		
		// Apply SeriesService filtering to ensure only valid episodes are cached
        var filteredRecords []appmodel.CachedStreamRecord
		for _, record := range records {
			// Use SeriesService to validate the torrent matches the episode request
            // Adapt for MatchesRequest using a lightweight conversion
            adapted := &StreamRecord{
                ContentType: "series",
                ID:          imdbID,
                Season:      season,
                Episode:     episode,
                MetaInfo:    record.MetaInfo,
                TitleInfo:   record.TitleInfo,
                Torrent:     record.Torrent,
            }
            match, reason := ts.seriesService.MatchesRequest(adapted)
			if match {
                filteredRecords = append(filteredRecords, record)
				log.Debugf("Trakt Service: Episode S%02dE%02d - %s", season, episode, reason)
			} else {
				log.Debugf("Trakt Service: Episode S%02dE%02d - filtered out: %s", season, episode, reason)
			}
		}
		
		if len(filteredRecords) > 0 {
			// Cache the results using an episode-specific cache key
            cacheKey := fmt.Sprintf("series:%s:s%02de%02d", imdbID, season, episode)
			
			// Serialize torrent records for caching
            torrentData, err := json.Marshal(filteredRecords)
			if err != nil {
        log.Errorf("Trakt Service: Failed to serialize torrents for %s S%02dE%02d: %v", title, season, episode, err)
				continue
			}
			
			// Store in database for caching
            if ts.database != nil {
                err = ts.database.SetTorrentResults(cacheKey, imdbID, fmt.Sprintf("%s S%02dE%02d", title, season, episode), "series", torrentData)
            } else {
                err = fmt.Errorf("database unavailable")
            }
			if err != nil {
        log.Errorf("Trakt Service: Failed to cache torrents for %s S%02dE%02d: %v", title, season, episode, err)
				continue
			}
			
        log.Infof("Trakt Service: Cached %d filtered torrents for %s S%02dE%02d", len(filteredRecords), title, season, episode)
			successCount++
		}
	}
	
        log.Infof("Trakt Service: Episode pre-cache summary for %s Season %d - %d successful, %d failed out of %d episodes",
		title, season, successCount, len(episodeGroups)-successCount, len(episodeGroups))

	// Return true if at least one episode was successfully cached
	return successCount > 0
}

// Helper function to check if title contains any of the given strings
func contains(title string, shows []string) bool {
	titleLower := strings.ToLower(title)
	for _, show := range shows {
		if strings.Contains(titleLower, strings.ToLower(show)) {
			return true
		}
	}
	return false
}

// StreamRecord represents a stream record for caching

// RunNightlyPreCaching runs the nightly pre-caching process with improved efficiency
func (ts *TraktService) RunNightlyPreCaching() {
	log.Info("Trakt Service: Starting nightly pre-caching run")
	startTime := time.Now()

	// Phase 1: Movies (fast, stable content)
	log.Info("Trakt Service: Phase 1 - Pre-caching movies...")
	ts.PreCachePopularMovies()   // 20 popular movies (refresh after 48h, never delete)
	ts.PreCacheTrendingMovies()  // 10 trending movies (refresh after 48h, never delete)

	// Phase 2: Shows (slower, dynamic content with progressive caching)
	log.Info("Trakt Service: Phase 2 - Pre-caching shows with progressive season strategy...")
	ts.PreCachePopularShows()    // 12 popular shows with season progression
	ts.PreCacheTrendingShows()   // 8 trending shows with season progression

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
		go func() {
			ts.cacheOptimizationService.ManualOptimizeCache()
			log.Info("Trakt Service: Cache optimization completed after nightly precache")
		}()
	} else {
		log.Warn("Trakt Service: Cache optimization service not available")
	}
}

// StartNightlyPreCaching starts the nightly pre-caching scheduler
func (ts *TraktService) StartNightlyPreCaching() {
	if ts.prowlarrClient == nil {
		log.Info("Trakt Service: Prowlarr client not available, skipping pre-caching")
		return
	}
	
	log.Info("Trakt Service: Starting nightly pre-caching scheduler")
	
	// Calculate time until next 2 AM
	now := time.Now()
	next2AM := time.Date(now.Year(), now.Month(), now.Day()+1, 2, 0, 0, 0, now.Location())
	if now.Hour() < 2 {
		// If it's before 2 AM today, schedule for today
		next2AM = time.Date(now.Year(), now.Month(), now.Day(), 2, 0, 0, 0, now.Location())
	}
	
	durationUntil2AM := time.Until(next2AM)
        log.Infof("Trakt Service: Next pre-caching scheduled for %v (in %v)", next2AM.Format("2006-01-02 15:04:05"), durationUntil2AM)
	
	// Wait until 2 AM, then run nightly
	time.AfterFunc(durationUntil2AM, func() {
		ts.RunNightlyPreCaching()
		
		// Set up daily ticker for 2 AM
		ticker := time.NewTicker(24 * time.Hour)
		go func() {
			for range ticker.C {
				ts.RunNightlyPreCaching()
			}
		}()
	})
}


// getPopularContent retrieves popular and trending content from Trakt
func (ts *TraktService) getPopularContent() ([]*trakt.TraktMovie, []*trakt.TraktShow, []*trakt.TraktMovie, []*trakt.TraktShow, error) {
	var popularMovies, trendingMovies []*trakt.TraktMovie
	var popularShows, trendingShows []*trakt.TraktShow
	
	// Get popular movies (20 items)
	if popularMoviesData, err := ts.traktCache.GetPopularMovies(20); err == nil {
		popularMovies = popularMoviesData
	} else {
        log.Warnf("TraktService: Failed to get popular movies: %v", err)
	}
	
	// Get trending movies (10 items)
	if trendingMoviesData, err := ts.traktCache.GetTrendingMovies(10); err == nil {
		trendingMovies = trendingMoviesData
	} else {
        log.Warnf("TraktService: Failed to get trending movies: %v", err)
	}
	
	// Get popular shows (12 shows)
	if popularShowsData, err := ts.traktCache.GetPopularShows(12); err == nil {
		popularShows = popularShowsData
	} else {
        log.Warnf("TraktService: Failed to get popular shows: %v", err)
	}
	
	// Get trending shows (8 shows)
	if trendingShowsData, err := ts.traktCache.GetTrendingShows(8); err == nil {
		trendingShows = trendingShowsData
	} else {
        log.Warnf("TraktService: Failed to get trending shows: %v", err)
	}
	
	return popularMovies, popularShows, trendingMovies, trendingShows, nil
}

// preCacheMovies pre-caches movies
func (ts *TraktService) preCacheMovies(movies []TraktMovie, category string) {
        log.Infof("TraktService: Pre-caching %d %s movies", len(movies), category)
	
	for _, movie := range movies {
		// Create cache key for movie
		cacheKey := fmt.Sprintf("precache_movie_%s_%s", category, movie.IMDBID)
		
		// Check if already cached
		if _, err := ts.database.GetTorrentResults(cacheKey); err == nil {
			log.Debugf("TraktService: Movie %s already cached, skipping", movie.IMDBID)
			continue
		}
		
		// Pre-cache movie (this would trigger the torrent service pipeline)
		log.Debugf("TraktService: Pre-caching movie %s (%s)", movie.IMDBID, movie.Title)
		// Note: Actual pre-caching would require calling the torrent service pipeline
		// TODO: Implement movie pre-caching via torrent service
	}
}

// preCacheShowsWithEpisodeDiscovery pre-caches shows and discovers episodes
func (ts *TraktService) preCacheShowsWithEpisodeDiscovery(shows []TraktShow, category string) {
        log.Infof("TraktService: Pre-caching %d %s shows with episode discovery", len(shows), category)
	
	for _, show := range shows {
        log.Infof("TraktService: Processing show %s (%s)", show.IMDBID, show.Title)
		
		// Determine how many seasons to pre-cache based on category and show length
		seasonsToCache := ts.getSeasonsToCache(show, category)
		
		for season := 1; season <= seasonsToCache; season++ {
			// Discover episodes for this season
			if ts.seriesService != nil {
        log.Infof("TraktService: Discovering episodes for %s Season %d", show.IMDBID, season)
				
				// Trigger episode discovery
				discoveryResult, err := ts.seriesService.GetSeriesWithEpisodeDiscovery(show.IMDBID, season)
				if err != nil {
        log.Warnf("TraktService: Failed to discover episodes for %s S%d: %v", show.IMDBID, season, err)
					continue
				}
				
				// Log discovery results
				if discoveryResult != nil && discoveryResult.EpisodeDetails != nil {
        log.Infof("TraktService: Discovered %d episodes for %s S%d", 
						len(discoveryResult.EpisodeDetails), show.IMDBID, season)
				}
			}
			
			// Pre-cache the season (this would trigger the torrent service pipeline)
			cacheKey := fmt.Sprintf("precache_series_%s_%s_s%02d", category, show.IMDBID, season)
			
			// Check if already cached
			if _, err := ts.database.GetTorrentResults(cacheKey); err == nil {
				log.Debugf("TraktService: Season %s S%d already cached, skipping", show.IMDBID, season)
				continue
			}
			
			log.Debugf("TraktService: Pre-caching season %s S%d", show.IMDBID, season)
			// Note: Actual pre-caching would require calling the torrent service pipeline
			// TODO: Implement season pre-caching via torrent service
		}
	}
}

// getSeasonsToCache determines how many seasons to cache based on show and category
func (ts *TraktService) getSeasonsToCache(show TraktShow, category string) int {
	// Progressive season caching strategy
	dayOfMonth := time.Now().Day()
	
	// Base seasons to cache
	baseSeasons := 2
	
	// Adjust based on category
	if category == "trending" {
		baseSeasons = 1 // Trending shows get fewer seasons
	} else if category == "popular" {
		baseSeasons = 3 // Popular shows get more seasons
	}
	
	// Progressive rotation based on day of month
	rotationDay := (dayOfMonth - 1) % 5
	switch rotationDay {
	case 0: // Days 1,6,11,16,21,26,31
		return baseSeasons // Early viewing
	case 1: // Days 2,7,12,17,22,27
		return baseSeasons + 1 // Binge pattern
	case 2: // Days 3,8,13,18,23,28
		return baseSeasons + 2 // Established series
	case 3: // Days 4,9,14,19,24,29
		return baseSeasons + 3 // Long series
	case 4: // Days 5,10,15,20,25,30
		return baseSeasons + 4 // Complete series
	}
	
	return baseSeasons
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
