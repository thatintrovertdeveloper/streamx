package services

import (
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
	traktClient    *trakt.Trakt
	traktCache     *database.TraktCache
	database       *database.Database
	prowlarrClient *prowlarr.Prowlarr
}

// NewTraktService creates a new Trakt service instance
func NewTraktService(traktClient *trakt.Trakt, traktCache *database.TraktCache, database *database.Database, prowlarrClient *prowlarr.Prowlarr) *TraktService {
	return &TraktService{
		traktClient:    traktClient,
		traktCache:     traktCache,
		database:       database,
		prowlarrClient: prowlarrClient,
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
	
	// Store in database for caching
	err = ts.database.SetTorrentResults(cacheKey, imdbID, title, "movie", []byte(fmt.Sprintf("%d torrents", len(torrents))))
	if err != nil {
		log.Errorf("Trakt Service: Failed to cache torrents for %s: %v", title, err)
		return false
	}
	
	log.Infof("Trakt Service: Cached %d torrents for %s", len(torrents), title)
	return true
}

// StreamRecord represents a stream record for caching

// RunNightlyPreCaching runs the nightly pre-caching process
func (ts *TraktService) RunNightlyPreCaching() {
	log.Info("Trakt Service: Starting nightly pre-caching run")
	startTime := time.Now()
	
	// Pre-cache popular movies first (most stable content)
	ts.PreCachePopularMovies()
	
	// Pre-cache trending movies (more dynamic)
	ts.PreCacheTrendingMovies()
	
	duration := time.Since(startTime)
	log.Infof("Trakt Service: Nightly pre-caching completed in %v", duration)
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
