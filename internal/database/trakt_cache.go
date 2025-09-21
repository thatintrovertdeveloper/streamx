package database

import (
	"encoding/json"
	"fmt"
	"time"

	"gitlab.com/dx616b/streamx/internal/trakt"
	"github.com/gofiber/fiber/v2/log"
)

const (
	defaultLimit = 50 // Default number of items to fetch
)

// TraktCache is a SQLite-backed implementation of Trakt caching
type TraktCache struct {
	client   *trakt.Trakt
	database *Database
}

type cachedTraktData struct {
	Movies    []*trakt.TraktMovie `json:"movies"`
	Shows     []*trakt.TraktShow  `json:"shows"`
	Timestamp int64               `json:"timestamp"`
	Type      string              `json:"type"` // "trending" or "popular"
}

// NewTraktCache creates a new SQLite-backed Trakt cache
func NewTraktCache(database *Database, apiKey string) *TraktCache {
	return &TraktCache{
		client:   trakt.New(apiKey),
		database: database,
	}
}

// IsAvailable checks if the TraktCache has a valid database connection
func (tc *TraktCache) IsAvailable() bool {
	return tc != nil && tc.database != nil
}

// GetTrendingMovies returns cached trending movies or fetches fresh data
func (tc *TraktCache) GetTrendingMovies(limit int) ([]*trakt.TraktMovie, error) {
	if limit <= 0 {
		limit = defaultLimit
	}
	
	category := "trending_movies"
	
	// Try cache first
	if movies := tc.getCachedMovies(category); movies != nil {
		log.Infof("Trakt Cache: Using %d cached trending movies", len(movies))
		deduplicated := tc.deduplicateMovies(movies)
		return deduplicated[:min(len(deduplicated), limit)], nil
	}
	
	// Fetch from API with double limit for deduplication
	fetchLimit := limit * 2
	log.Infof("Trakt Cache: Fetching %d trending movies from API", fetchLimit)
	
	movies, err := tc.client.GetTrendingMovies(fetchLimit)
	if err != nil {
		return nil, fmt.Errorf("failed to fetch trending movies: %v", err)
	}
	
	// Cache the results
	tc.cacheMovies(category, movies, "trending")
	
	// Deduplicate and return requested limit
	deduplicated := tc.deduplicateMovies(movies)
	return deduplicated[:min(len(deduplicated), limit)], nil
}

// GetPopularMovies returns cached popular movies or fetches fresh data
func (tc *TraktCache) GetPopularMovies(limit int) ([]*trakt.TraktMovie, error) {
	if limit <= 0 {
		limit = defaultLimit
	}
	
	category := "popular_movies"
	
	// Try cache first
	if movies := tc.getCachedMovies(category); movies != nil {
		log.Infof("Trakt Cache: Using %d cached popular movies", len(movies))
		deduplicated := tc.deduplicateMovies(movies)
		return deduplicated[:min(len(deduplicated), limit)], nil
	}
	
	// Fetch from API with double limit for deduplication
	fetchLimit := limit * 2
	log.Infof("Trakt Cache: Fetching %d popular movies from API", fetchLimit)
	
	movies, err := tc.client.GetPopularMovies(fetchLimit)
	if err != nil {
		return nil, fmt.Errorf("failed to fetch popular movies: %v", err)
	}
	
	// Cache the results
	tc.cacheMovies(category, movies, "popular")
	
	// Deduplicate and return requested limit
	deduplicated := tc.deduplicateMovies(movies)
	return deduplicated[:min(len(deduplicated), limit)], nil
}

// GetTrendingShows returns cached trending shows or fetches fresh data
func (tc *TraktCache) GetTrendingShows(limit int) ([]*trakt.TraktShow, error) {
	if limit <= 0 {
		limit = defaultLimit
	}
	
	category := "trending_shows"
	
	// Try cache first
	if shows := tc.getCachedShows(category); shows != nil {
		log.Infof("Trakt Cache: Using %d cached trending shows", len(shows))
		deduplicated := tc.deduplicateShows(shows)
		return deduplicated[:min(len(deduplicated), limit)], nil
	}
	
	// Fetch from API with double limit for deduplication
	fetchLimit := limit * 2
	log.Infof("Trakt Cache: Fetching %d trending shows from API", fetchLimit)
	
	shows, err := tc.client.GetTrendingShows(fetchLimit)
	if err != nil {
		return nil, fmt.Errorf("failed to fetch trending shows: %v", err)
	}
	
	// Cache the results
	tc.cacheShows(category, shows, "trending")
	
	// Deduplicate and return requested limit
	deduplicated := tc.deduplicateShows(shows)
	return deduplicated[:min(len(deduplicated), limit)], nil
}

// GetPopularShows returns cached popular shows or fetches fresh data
func (tc *TraktCache) GetPopularShows(limit int) ([]*trakt.TraktShow, error) {
	if limit <= 0 {
		limit = defaultLimit
	}
	
	category := "popular_shows"
	
	// Try cache first
	if shows := tc.getCachedShows(category); shows != nil {
		log.Infof("Trakt Cache: Using %d cached popular shows", len(shows))
		deduplicated := tc.deduplicateShows(shows)
		return deduplicated[:min(len(deduplicated), limit)], nil
	}
	
	// Fetch from API with double limit for deduplication
	fetchLimit := limit * 2
	log.Infof("Trakt Cache: Fetching %d popular shows from API", fetchLimit)
	
	shows, err := tc.client.GetPopularShows(fetchLimit)
	if err != nil {
		return nil, fmt.Errorf("failed to fetch popular shows: %v", err)
	}
	
	// Cache the results
	tc.cacheShows(category, shows, "popular")
	
	// Deduplicate and return requested limit
	deduplicated := tc.deduplicateShows(shows)
	return deduplicated[:min(len(deduplicated), limit)], nil
}

// ClearCache removes all Trakt cache entries
func (tc *TraktCache) ClearCache() error {
	log.Info("Trakt Cache: Clearing all cached data")
	return tc.database.ClearTraktCache()
}

// GetCacheStats returns cache statistics
func (tc *TraktCache) GetCacheStats() map[string]interface{} {
	stats, err := tc.database.GetTraktStats()
	if err != nil {
		log.Errorf("Failed to get Trakt cache stats: %v", err)
		return map[string]interface{}{
			"error": fmt.Sprintf("Failed to get stats: %v", err),
		}
	}
	return stats
}

// Helper methods for caching and retrieval

func (tc *TraktCache) getCachedMovies(category string) []*trakt.TraktMovie {
	data, err := tc.database.GetTraktContent(category)
	if err != nil {
		return nil
	}
	
	var cached cachedTraktData
	err = json.Unmarshal(data, &cached)
	if err != nil {
		log.Errorf("Failed to unmarshal cached movies: %v", err)
		return nil
	}
	
	log.Infof("Trakt Cache: Using persistent database of %d movies", len(cached.Movies))
	return cached.Movies
}

func (tc *TraktCache) getCachedShows(category string) []*trakt.TraktShow {
	data, err := tc.database.GetTraktContent(category)
	if err != nil {
		return nil
	}
	
	var cached cachedTraktData
	err = json.Unmarshal(data, &cached)
	if err != nil {
		log.Errorf("Failed to unmarshal cached shows: %v", err)
		return nil
	}
	
	log.Infof("Trakt Cache: Using persistent database of %d shows", len(cached.Shows))
	return cached.Shows
}

func (tc *TraktCache) cacheMovies(category string, movies []*trakt.TraktMovie, dataType string) {
	cached := cachedTraktData{
		Movies:    movies,
		Timestamp: time.Now().Unix(),
		Type:      dataType,
	}
	
	data, err := json.Marshal(cached)
	if err != nil {
		log.Errorf("Failed to marshal movies for caching: %v", err)
		return
	}
	
	err = tc.database.SetTraktContent(category, data)
	if err != nil {
		log.Errorf("Failed to cache movies: %v", err)
	} else {
		log.Infof("Trakt Cache: Cached %d %s movies", len(movies), dataType)
	}
}

func (tc *TraktCache) cacheShows(category string, shows []*trakt.TraktShow, dataType string) {
	cached := cachedTraktData{
		Shows:     shows,
		Timestamp: time.Now().Unix(),
		Type:      dataType,
	}
	
	data, err := json.Marshal(cached)
	if err != nil {
		log.Errorf("Failed to marshal shows for caching: %v", err)
		return
	}
	
	err = tc.database.SetTraktContent(category, data)
	if err != nil {
		log.Errorf("Failed to cache shows: %v", err)
	} else {
		log.Infof("Trakt Cache: Cached %d %s shows", len(shows), dataType)
	}
}

// Deduplication methods
func (tc *TraktCache) deduplicateMovies(movies []*trakt.TraktMovie) []*trakt.TraktMovie {
	seen := make(map[string]bool)
	var unique []*trakt.TraktMovie
	
	for _, movie := range movies {
		var key string
		if movie.IDs.IMDB != "" {
			key = movie.IDs.IMDB
		} else {
			key = fmt.Sprintf("trakt_%d", movie.IDs.Trakt)
		}
		
		if !seen[key] {
			seen[key] = true
			unique = append(unique, movie)
		}
	}
	
	return unique
}

func (tc *TraktCache) deduplicateShows(shows []*trakt.TraktShow) []*trakt.TraktShow {
	seen := make(map[string]bool)
	var unique []*trakt.TraktShow
	
	for _, show := range shows {
		var key string
		if show.IDs.IMDB != "" {
			key = show.IDs.IMDB
		} else {
			key = fmt.Sprintf("trakt_%d", show.IDs.Trakt)
		}
		
		if !seen[key] {
			seen[key] = true
			unique = append(unique, show)
		}
	}
	
	return unique
}

// Helper function for min
func min(a, b int) int {
	if a < b {
		return a
	}
	return b
}
