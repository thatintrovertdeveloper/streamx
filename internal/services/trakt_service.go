package services

import (
	"encoding/json"
	"fmt"
	"os"
	"strconv"
	"strings"
	"time"

	"gitlab.com/dx616b/streamx/internal/database"
	"gitlab.com/dx616b/streamx/internal/model"
	"gitlab.com/dx616b/streamx/internal/prowlarr"
	"gitlab.com/dx616b/streamx/internal/titleparser"
	"gitlab.com/dx616b/streamx/internal/trakt"
	"github.com/gofiber/fiber/v2"
	"github.com/gofiber/fiber/v2/log"
)

// TraktService handles all Trakt-related functionality
type TraktService struct {
	traktClient             *trakt.Trakt
	traktCache              *database.TraktCache
	database                *database.Database
	prowlarrClient          *prowlarr.Prowlarr
	cacheOptimizationService *CacheOptimizationService
	seriesService           *SeriesService
}

// NewTraktService creates a new Trakt service instance
func NewTraktService(traktClient *trakt.Trakt, traktCache *database.TraktCache, database *database.Database, prowlarrClient *prowlarr.Prowlarr, cacheOptimizationService *CacheOptimizationService) *TraktService {
	return &TraktService{
		traktClient:             traktClient,
		traktCache:              traktCache,
		database:                database,
		prowlarrClient:          prowlarrClient,
		cacheOptimizationService: cacheOptimizationService,
		seriesService:           NewSeriesService(),
	}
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
	log.Info("Trakt Service: Starting Trakt cache warming")
	
	// Skip Trakt cache warming if database is not available
	if ts.database == nil || ts.traktCache == nil || !ts.traktCache.IsAvailable() {
		log.Warn("Trakt Service: Skipping Trakt cache warming - SQLite database not available")
		return
	}
	
	// Warm trending movies cache
	log.Info("Trakt Service: Loading trending movies...")
	_, err := ts.traktCache.GetTrendingMovies(50)
	if err != nil {
		log.Errorf("Trakt Service: Failed to load trending movies: %v", err)
	}
	
	// Warm popular movies cache
	log.Info("Trakt Service: Loading popular movies...")
	_, err = ts.traktCache.GetPopularMovies(50)
	if err != nil {
		log.Errorf("Trakt Service: Failed to load popular movies: %v", err)
	}
	
	// Warm trending shows cache
	log.Info("Trakt Service: Loading trending shows...")
	_, err = ts.traktCache.GetTrendingShows(50)
	if err != nil {
		log.Errorf("Trakt Service: Failed to load trending shows: %v", err)
	}
	
	// Warm popular shows cache
	log.Info("Trakt Service: Loading popular shows...")
	_, err = ts.traktCache.GetPopularShows(50)
	if err != nil {
		log.Errorf("Trakt Service: Failed to load popular shows: %v", err)
	}
	
	log.Info("Trakt Service: Trakt cache warming completed")
}

// PreCachePopularMovies pre-caches popular movies for better performance
func (ts *TraktService) PreCachePopularMovies() {
	log.Info("Trakt Service: Pre-caching popular movies...")
	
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
	for _, movie := range movies {
		if movie.IDs.IMDB != "" {
			success := ts.preCacheMovieContent(movie.IDs.IMDB, movie.Title)
			if success {
				count++
			}
			// Small delay to avoid overwhelming Prowlarr
			time.Sleep(2 * time.Second)
		}
	}
	
	log.Infof("Trakt Service: Successfully pre-cached %d popular movies", count)
}

// PreCacheTrendingMovies pre-caches trending movies for better performance
func (ts *TraktService) PreCacheTrendingMovies() {
	log.Info("Trakt Service: Pre-caching trending movies...")
	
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
	for _, movie := range movies {
		if movie.IDs.IMDB != "" {
			success := ts.preCacheMovieContent(movie.IDs.IMDB, movie.Title)
			if success {
				count++
			}
			// Small delay to avoid overwhelming Prowlarr
			time.Sleep(2 * time.Second)
		}
	}
	
	log.Infof("Trakt Service: Successfully pre-cached %d trending movies", count)
}

// PreCachePopularShows pre-caches popular shows with season-based strategy
func (ts *TraktService) PreCachePopularShows() {
	log.Info("Trakt Service: Pre-caching popular shows with season-based strategy...")
	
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
	for _, show := range shows {
		if show.IDs.IMDB != "" {
			// Multi-tier season caching strategy
			seasonsCount := ts.preCacheShowSeasons(show.IDs.IMDB, show.Title, "popular")
			if seasonsCount > 0 {
				count++
			}
			// Small delay to avoid overwhelming Prowlarr
			time.Sleep(3 * time.Second) // Increased delay for multiple seasons
		}
	}
	
	log.Infof("Trakt Service: Successfully pre-cached %d popular shows with season-based strategy", count)
}

// PreCacheTrendingShows pre-caches trending shows with season-based strategy
func (ts *TraktService) PreCacheTrendingShows() {
	log.Info("Trakt Service: Pre-caching trending shows with season-based strategy...")
	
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
	for _, show := range shows {
		if show.IDs.IMDB != "" {
			// Multi-tier season caching strategy
			seasonsCount := ts.preCacheShowSeasons(show.IDs.IMDB, show.Title, "trending")
			if seasonsCount > 0 {
				count++
			}
			// Small delay to avoid overwhelming Prowlarr
			time.Sleep(3 * time.Second) // Increased delay for multiple seasons
		}
	}
	
	log.Infof("Trakt Service: Successfully pre-cached %d trending shows with season-based strategy", count)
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
	
	// Convert to stream records for caching (properly structured)
	var records []*StreamRecord
	for _, torrent := range torrents {
		// Parse torrent title to get metadata
		titleInfo := titleparser.Parse(torrent.Title)
		
		record := &StreamRecord{
			ContentType: "movie",
			ID:          imdbID,
			MetaInfo: &model.MetaInfo{
				Name:     title,
				FromYear: 2000, // Placeholder
				ToYear:   2030, // Placeholder
			},
			Torrent:  torrent,
			TitleInfo: titleInfo,
		}
		records = append(records, record)
	}
	
	// Cache the results using a cache key
	cacheKey := fmt.Sprintf("precache_movie_%s", imdbID)
	
	// Serialize torrent records for caching
	torrentData, err := json.Marshal(records)
	if err != nil {
		log.Errorf("Trakt Service: Failed to serialize torrents for %s: %v", title, err)
		return false
	}
	
	// Store in database for caching
	err = ts.database.SetTorrentResults(cacheKey, imdbID, title, "movie", torrentData)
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
	
	// Convert to stream records for caching (properly structured)
	var records []*StreamRecord
	for _, torrent := range torrents {
		// Parse torrent title to get metadata
		titleInfo := titleparser.Parse(torrent.Title)
		
		record := &StreamRecord{
			ContentType: "series",
			ID:          imdbID,
			MetaInfo: &model.MetaInfo{
				Name:     title,
				FromYear: 2000, // Placeholder
				ToYear:   2030, // Placeholder
			},
			Torrent:  torrent,
			TitleInfo: titleInfo,
		}
		records = append(records, record)
	}
	
	// Cache the results using a cache key
	cacheKey := fmt.Sprintf("precache_series_%s", imdbID)
	
	// Serialize torrent records for caching
	torrentData, err := json.Marshal(records)
	if err != nil {
		log.Errorf("Trakt Service: Failed to serialize torrents for %s: %v", title, err)
		return false
	}
	
	// Store in database for caching
	err = ts.database.SetTorrentResults(cacheKey, imdbID, title, "series", torrentData)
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
	
	seasonsToCache := ts.determineSeasonStrategy(title, showType)
	successCount := 0
	
	for _, seasonNum := range seasonsToCache {
		success := ts.preCacheShowSeasonEpisodes(imdbID, title, seasonNum)
		if success {
			successCount++
		}
		// Brief delay between seasons
		time.Sleep(1 * time.Second)
	}
	
	log.Infof("Trakt Service: Successfully pre-cached %d/%d seasons with episode-specific strategy for %s", successCount, len(seasonsToCache), title)
	return successCount
}

// determineSeasonStrategy decides which seasons to cache based on sequential progressive strategy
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

// adjustForKnownSeries adjusts season list based on known series information
func (ts *TraktService) adjustForKnownSeries(title string, seasons []int) []int {
	titleLower := strings.ToLower(title)
	
	// Filter seasons based on known series lengths
	switch {
	case strings.Contains(titleLower, "game of thrones"):
		// 8 seasons total
		return filterSeasons(seasons, 8)
		
	case strings.Contains(titleLower, "breaking bad"):
		// 5 seasons total
		return filterSeasons(seasons, 5)
		
	case strings.Contains(titleLower, "the walking dead"):
		// 11 seasons total
		return filterSeasons(seasons, 11)
		
	case strings.Contains(titleLower, "stranger things"):
		// 4 seasons total (as of 2024)
		return filterSeasons(seasons, 4)
		
	case strings.Contains(titleLower, "the big bang theory"):
		// 12 seasons total
		return filterSeasons(seasons, 12)
		
	case strings.Contains(titleLower, "friends"):
		// 10 seasons total
		return filterSeasons(seasons, 10)
		
	case strings.Contains(titleLower, "the office"):
		// 9 seasons total
		return filterSeasons(seasons, 9)
		
	default:
		// For unknown shows, assume maximum 8 seasons (covers most shows)
		return filterSeasons(seasons, 8)
	}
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
		
		// Create stream records for this episode
		var records []*StreamRecord
		for _, torrent := range episodeTorrents {
			titleInfo := titleparser.Parse(torrent.Title)
			
			record := &StreamRecord{
				ContentType: "series",
				ID:          fmt.Sprintf("%s:%d:%d", imdbID, season, episode),
				Season:      season,
				Episode:     episode,
				MetaInfo: &model.MetaInfo{
					Name:     fmt.Sprintf("%s S%02dE%02d", title, season, episode),
					FromYear: 2000, // Placeholder
					ToYear:   2030, // Placeholder
				},
				Torrent:  torrent,
				TitleInfo: titleInfo,
			}
			records = append(records, record)
		}
		
		// Apply SeriesService filtering to ensure only valid episodes are cached
		var filteredRecords []*StreamRecord
		for _, record := range records {
			// Use SeriesService to validate the torrent matches the episode request
			match, reason := ts.seriesService.MatchesRequest(record)
			if match {
				filteredRecords = append(filteredRecords, record)
				log.Debugf("Trakt Service: Episode S%02dE%02d - %s", season, episode, reason)
			} else {
				log.Debugf("Trakt Service: Episode S%02dE%02d - filtered out: %s", season, episode, reason)
			}
		}
		
		if len(filteredRecords) > 0 {
			// Cache the results using an episode-specific cache key
			cacheKey := fmt.Sprintf("precache_series_%s_s%02de%02d", imdbID, season, episode)
			
			// Serialize torrent records for caching
			torrentData, err := json.Marshal(filteredRecords)
			if err != nil {
				log.Errorf("Trakt Service: Failed to serialize torrents for %s S%02dE%02d: %v", title, season, episode, err)
				continue
			}
			
			// Store in database for caching
			err = ts.database.SetTorrentResults(cacheKey, imdbID, fmt.Sprintf("%s S%02dE%02d", title, season, episode), "series", torrentData)
			if err != nil {
				log.Errorf("Trakt Service: Failed to cache torrents for %s S%02dE%02d: %v", title, season, episode, err)
				continue
			}
			
			log.Infof("Trakt Service: Cached %d filtered torrents for %s S%02dE%02d", len(filteredRecords), title, season, episode)
			successCount++
		}
	}
	
	log.Infof("Trakt Service: Successfully cached %d episodes for %s Season %d", successCount, title, season)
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

// RunNightlyPreCaching runs the nightly pre-caching process
func (ts *TraktService) RunNightlyPreCaching() {
	log.Info("Trakt Service: Starting nightly pre-caching run")
	startTime := time.Now()
	
	// Pre-cache popular content first (most stable)
	ts.PreCachePopularMovies()   // 20 popular movies
	ts.PreCachePopularShows()    // 15 popular shows
	
	// Pre-cache trending content (more dynamic)
	ts.PreCacheTrendingMovies()  // 10 trending movies
	ts.PreCacheTrendingShows()   // 10 trending shows
	
	duration := time.Since(startTime)
	log.Infof("Trakt Service: Nightly pre-caching completed in %v", duration)
	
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
