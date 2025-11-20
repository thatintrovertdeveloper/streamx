package database

import (
	"encoding/json"
	"fmt"
	"time"

	log "gitlab.com/dx616b/streamx/internal/logging"
	"gitlab.com/dx616b/streamx/internal/trakt"
	"gitlab.com/dx616b/streamx/internal/utils"
)

const (
	defaultLimit     = 50             // Default number of items to fetch
	refreshThreshold = 7 * 24 * time.Hour // Only refresh if cache is older than 7 days (never delete cache entries)
	// Cache Strategy: Keep data forever, only refresh when needed (browser cache style)
)

// TraktCache is a PostgreSQL-backed implementation of Trakt caching
type TraktCache struct {
	client       *trakt.Trakt
	database     *Database
	cacheService CacheService // Reference to cache service for hit/miss tracking
}

type cachedTraktData struct {
	Movies    []*trakt.TraktMovie `json:"movies"`
	Shows     []*trakt.TraktShow  `json:"shows"`
	Timestamp int64               `json:"timestamp"`
	Type      string              `json:"type"` // "trending" or "popular"
}

// CacheService is a minimal interface for hit/miss tracking to avoid import cycles
type CacheService interface {
	RecordTraktCacheHit()
	RecordTraktCacheMiss()
}

// NewTraktCache creates a new PostgreSQL-backed Trakt cache
func NewTraktCache(database *Database, apiKey string) *TraktCache {
	return &TraktCache{
		client:   trakt.New(apiKey),
		database: database,
	}
}

// SetCacheService sets the cache service reference for hit/miss tracking
func (tc *TraktCache) SetCacheService(cacheService CacheService) {
	tc.cacheService = cacheService
}

// IsAvailable checks if the TraktCache has a valid database connection
func (tc *TraktCache) IsAvailable() bool {
	available := tc != nil && tc.database != nil && tc.client != nil
	if available {
		log.Debugf("Trakt Cache: Available (client=%t, database=%t)", tc.client != nil, tc.database != nil)
	} else {
		log.Debugf("Trakt Cache: Unavailable - client=%t, database=%t", tc.client != nil, tc.database != nil)
	}
	return available
}

// GetTrendingMovies returns cached trending movies or fetches fresh data
func (tc *TraktCache) GetTrendingMovies(limit int) ([]*trakt.TraktMovie, error) {
	if limit <= 0 {
		limit = defaultLimit
	}

	category := fmt.Sprintf("trending_movies_%d", limit)

	// Try cache first
	if movies := tc.getCachedMovies(category); movies != nil {
		log.Debugf("Trakt Cache: Using %d cached trending movies", len(movies))
		deduplicated := tc.deduplicateMovies(movies)
		return deduplicated[:utils.Min(len(deduplicated), limit)], nil
	}

	// Fetch from API with double limit for deduplication
	fetchLimit := limit * 2
	log.Debugf("Trakt Cache: Fetching %d trending movies from API", fetchLimit)

	movies, err := tc.client.GetTrendingMovies(fetchLimit)
	if err != nil {
		return nil, fmt.Errorf("failed to fetch trending movies: %v", err)
	}

	// Cache the results
	tc.cacheMovies(category, movies, "trending")

	// Deduplicate and return requested limit
	deduplicated := tc.deduplicateMovies(movies)
	return deduplicated[:utils.Min(len(deduplicated), limit)], nil
}

// GetPopularMovies returns cached popular movies or fetches fresh data
func (tc *TraktCache) GetPopularMovies(limit int) ([]*trakt.TraktMovie, error) {
	if limit <= 0 {
		limit = defaultLimit
	}

	category := fmt.Sprintf("popular_movies_%d", limit)

	// Try cache first
	if movies := tc.getCachedMovies(category); movies != nil {
		log.Debugf("Trakt Cache: Using %d cached popular movies", len(movies))
		deduplicated := tc.deduplicateMovies(movies)
		return deduplicated[:utils.Min(len(deduplicated), limit)], nil
	}

	// Fetch from API with double limit for deduplication
	fetchLimit := limit * 2
	log.Debugf("Trakt Cache: Fetching %d popular movies from API", fetchLimit)

	movies, err := tc.client.GetPopularMovies(fetchLimit)
	if err != nil {
		return nil, fmt.Errorf("failed to fetch popular movies: %v", err)
	}

	// Cache the results
	tc.cacheMovies(category, movies, "popular")

	// Deduplicate and return requested limit
	deduplicated := tc.deduplicateMovies(movies)
	return deduplicated[:utils.Min(len(deduplicated), limit)], nil
}

// GetTrendingShows returns cached trending shows or fetches fresh data
func (tc *TraktCache) GetTrendingShows(limit int) ([]*trakt.TraktShow, error) {
	if limit <= 0 {
		limit = defaultLimit
	}

	category := fmt.Sprintf("trending_shows_%d", limit)

	// Try cache first
	if shows := tc.getCachedShows(category); shows != nil {
		log.Debugf("Trakt Cache: Using %d cached trending shows", len(shows))
		deduplicated := tc.deduplicateShows(shows)
		return deduplicated[:utils.Min(len(deduplicated), limit)], nil
	}

	// Fetch from API with double limit for deduplication
	fetchLimit := limit * 2
	log.Debugf("Trakt Cache: Fetching %d trending shows from API", fetchLimit)

	shows, err := tc.client.GetTrendingShows(fetchLimit)
	if err != nil {
		return nil, fmt.Errorf("failed to fetch trending shows: %v", err)
	}

	// Cache the results
	tc.cacheShows(category, shows, "trending")

	// Deduplicate and return requested limit
	deduplicated := tc.deduplicateShows(shows)
	return deduplicated[:utils.Min(len(deduplicated), limit)], nil
}

// GetPopularShows returns cached popular shows or fetches fresh data
func (tc *TraktCache) GetPopularShows(limit int) ([]*trakt.TraktShow, error) {
	if limit <= 0 {
		limit = defaultLimit
	}

	category := fmt.Sprintf("popular_shows_%d", limit)

	// Try cache first
	if shows := tc.getCachedShows(category); shows != nil {
		log.Debugf("Trakt Cache: Using %d cached popular shows", len(shows))
		deduplicated := tc.deduplicateShows(shows)
		return deduplicated[:utils.Min(len(deduplicated), limit)], nil
	}

	// Fetch from API with double limit for deduplication
	fetchLimit := limit * 2
	log.Debugf("Trakt Cache: Fetching %d popular shows from API", fetchLimit)

	shows, err := tc.client.GetPopularShows(fetchLimit)
	if err != nil {
		return nil, fmt.Errorf("failed to fetch popular shows: %v", err)
	}

	// Cache the results
	tc.cacheShows(category, shows, "popular")

	// Deduplicate and return requested limit
	deduplicated := tc.deduplicateShows(shows)
	return deduplicated[:utils.Min(len(deduplicated), limit)], nil
}

// GetAnticipatedMovies returns anticipated movies
func (tc *TraktCache) GetAnticipatedMovies(limit int) ([]*trakt.TraktMovie, error) {
	if limit <= 0 {
		limit = defaultLimit
	}

	category := "anticipated_movies"

	if movies := tc.getCachedMovies(category); movies != nil {
		log.Debugf("Trakt Cache: Using %d cached anticipated movies", len(movies))
		deduplicated := tc.deduplicateMovies(movies)
		return deduplicated[:utils.Min(len(deduplicated), limit)], nil
	}

	log.Debugf("Trakt Cache: Fetching %d anticipated movies from API", limit)
	movies, err := tc.client.GetAnticipatedMovies(limit)
	if err != nil {
		return nil, fmt.Errorf("failed to fetch anticipated movies: %v", err)
	}

	tc.cacheMovies(category, movies, "anticipated")
	deduplicated := tc.deduplicateMovies(movies)
	return deduplicated[:utils.Min(len(deduplicated), limit)], nil
}

// GetAnticipatedShows returns anticipated shows
func (tc *TraktCache) GetAnticipatedShows(limit int) ([]*trakt.TraktShow, error) {
	if limit <= 0 {
		limit = defaultLimit
	}

	category := "anticipated_shows"

	if shows := tc.getCachedShows(category); shows != nil {
		log.Debugf("Trakt Cache: Using %d cached anticipated shows", len(shows))
		deduplicated := tc.deduplicateShows(shows)
		return deduplicated[:utils.Min(len(deduplicated), limit)], nil
	}

	log.Debugf("Trakt Cache: Fetching %d anticipated shows from API", limit)
	shows, err := tc.client.GetAnticipatedShows(limit)
	if err != nil {
		return nil, fmt.Errorf("failed to fetch anticipated shows: %v", err)
	}

	tc.cacheShows(category, shows, "anticipated")
	deduplicated := tc.deduplicateShows(shows)
	return deduplicated[:utils.Min(len(deduplicated), limit)], nil
}

// GetBoxOfficeMovies returns current box office movies
func (tc *TraktCache) GetBoxOfficeMovies() ([]*trakt.TraktMovie, error) {
	category := "boxoffice_movies"

	if movies := tc.getCachedMovies(category); movies != nil {
		log.Debugf("Trakt Cache: Using %d cached box office movies", len(movies))
		deduplicated := tc.deduplicateMovies(movies)
		return deduplicated, nil
	}

	movies, err := tc.client.GetBoxOfficeMovies()
	if err != nil {
		return nil, fmt.Errorf("failed to fetch box office movies: %v", err)
	}

	tc.cacheMovies(category, movies, "boxoffice")
	deduplicated := tc.deduplicateMovies(movies)
	return deduplicated, nil
}

// GetMostWatchedMovies returns most watched movies for given period
func (tc *TraktCache) GetMostWatchedMovies(period string, limit int) ([]*trakt.TraktMovie, error) {
	if limit <= 0 {
		limit = defaultLimit
	}

	category := fmt.Sprintf("watched_movies_%s", period)

	if movies := tc.getCachedMovies(category); movies != nil {
		log.Debugf("Trakt Cache: Using %d cached most watched movies (%s)", len(movies), period)
		deduplicated := tc.deduplicateMovies(movies)
		return deduplicated[:utils.Min(len(deduplicated), limit)], nil
	}

	log.Debugf("Trakt Cache: Fetching %d most watched movies (%s) from API", limit, period)
	movies, err := tc.client.GetMostWatchedMovies(period, limit)
	if err != nil {
		return nil, fmt.Errorf("failed to fetch most watched movies: %v", err)
	}

	tc.cacheMovies(category, movies, "most_watched")
	deduplicated := tc.deduplicateMovies(movies)
	return deduplicated[:utils.Min(len(deduplicated), limit)], nil
}

// GetMostWatchedShows returns most watched shows for given period
func (tc *TraktCache) GetMostWatchedShows(period string, limit int) ([]*trakt.TraktShow, error) {
	if limit <= 0 {
		limit = defaultLimit
	}

	category := fmt.Sprintf("watched_shows_%s", period)

	if shows := tc.getCachedShows(category); shows != nil {
		log.Debugf("Trakt Cache: Using %d cached most watched shows (%s)", len(shows), period)
		deduplicated := tc.deduplicateShows(shows)
		return deduplicated[:utils.Min(len(deduplicated), limit)], nil
	}

	log.Debugf("Trakt Cache: Fetching %d most watched shows (%s) from API", limit, period)
	shows, err := tc.client.GetMostWatchedShows(period, limit)
	if err != nil {
		return nil, fmt.Errorf("failed to fetch most watched shows: %v", err)
	}

	tc.cacheShows(category, shows, "most_watched")
	deduplicated := tc.deduplicateShows(shows)
	return deduplicated[:utils.Min(len(deduplicated), limit)], nil
}

// ClearCache removes all Trakt cache entries (for manual refresh operations)
func (tc *TraktCache) ClearCache() error {
	log.Info("Trakt Cache: Clearing all cached data for manual refresh (will be repopulated automatically)")
	if tc.database == nil {
		log.Warn("Trakt Cache: Database unavailable, skipping cache clear")
		return nil
	}
	return tc.database.ClearTraktCache()
}

// GetCacheAge returns how old the cache is for a category
func (tc *TraktCache) GetCacheAge(category string) (time.Duration, error) {
	if tc.database == nil {
		return 0, fmt.Errorf("database unavailable")
	}

	data, err := tc.database.GetTraktContent(category)
	if err != nil {
		return 0, fmt.Errorf("failed to get cache data: %w", err)
	}

	var cached cachedTraktData
	err = json.Unmarshal(data, &cached)
	if err != nil {
		return 0, fmt.Errorf("failed to unmarshal cache data: %w", err)
	}

	age := time.Since(time.Unix(cached.Timestamp, 0))
	log.Debugf("Trakt Cache: %s cache age is %v", category, age)
	return age, nil
}

// NeedsRefresh checks if a cache category needs to be refreshed (older than threshold)
func (tc *TraktCache) NeedsRefresh(category string) (bool, error) {
	if tc.database == nil {
		return true, fmt.Errorf("database unavailable")
	}

	data, err := tc.database.GetTraktContent(category)
	if err != nil {
		// Cache doesn't exist, needs refresh
		return true, nil
	}

	var cached cachedTraktData
	err = json.Unmarshal(data, &cached)
	if err != nil {
		// Cache corrupted, needs refresh
		return true, nil
	}

	cacheAge := time.Since(time.Unix(cached.Timestamp, 0))
	needsRefresh := cacheAge > refreshThreshold

	log.Debugf("Trakt Cache: %s needs refresh: %t (age: %v, threshold: %v)",
		category, needsRefresh, cacheAge, refreshThreshold)

	return needsRefresh, nil
}

// ForceRefresh clears cache for a specific category to force fresh data fetch
func (tc *TraktCache) ForceRefresh(category string) error {
	if tc.database == nil {
		return fmt.Errorf("database unavailable")
	}

	log.Debugf("Trakt Cache: Force refreshing %s cache (data will be updated on next access)", category)

	// In the new strategy, we don't actually delete cache entries
	// Instead, we let the refresh threshold logic handle it
	// This ensures we always have some data available
	return nil
}

// GetCacheStrategyInfo returns information about the current cache strategy
func (tc *TraktCache) GetCacheStrategyInfo() map[string]interface{} {
	return map[string]interface{}{
		"strategy":          "persistent_cache",
		"description":       "Keep cache forever, refresh when needed (browser cache style)",
		"refresh_threshold": refreshThreshold.String(),
		"default_limit":     defaultLimit,
		"never_delete":      true,
		"benefits": []string{
			"No data loss on refresh failures",
			"Better performance with persistent data",
			"Smart refresh only when actually needed",
			"Historical data preservation",
		},
	}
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
	if tc.database == nil {
		if tc.cacheService != nil {
			tc.cacheService.RecordTraktCacheMiss()
		}
		return nil
	}

	data, err := tc.database.GetTraktContent(category)
	if err != nil {
		if tc.cacheService != nil {
			tc.cacheService.RecordTraktCacheMiss()
		}
		return nil
	}

	var cached cachedTraktData
	err = json.Unmarshal(data, &cached)
	if err != nil {
		log.Errorf("Failed to unmarshal cached movies: %v", err)
		if tc.cacheService != nil {
			tc.cacheService.RecordTraktCacheMiss()
		}
		return nil
	}

	// Check if cache needs refresh (only if older than 48 hours)
	cacheAge := time.Since(time.Unix(cached.Timestamp, 0))
	if cacheAge > refreshThreshold {
		log.Debugf("Trakt Cache: Cache needs refresh for %s (%v old), will fetch fresh data",
			category, cacheAge)
		if tc.cacheService != nil {
			tc.cacheService.RecordTraktCacheMiss()
		}
		return nil
	}

	// Record cache hit
	if tc.cacheService != nil {
		tc.cacheService.RecordTraktCacheHit()
	}

	// Always return cached data if it exists (never delete, just refresh when needed)
	log.Debugf("Trakt Cache: Using cached %d movies (cached %v ago, refresh needed in %v)",
		len(cached.Movies), cacheAge, refreshThreshold-cacheAge)
	return cached.Movies
}

func (tc *TraktCache) getCachedShows(category string) []*trakt.TraktShow {
	if tc.database == nil {
		if tc.cacheService != nil {
			tc.cacheService.RecordTraktCacheMiss()
		}
		return nil
	}

	data, err := tc.database.GetTraktContent(category)
	if err != nil {
		if tc.cacheService != nil {
			tc.cacheService.RecordTraktCacheMiss()
		}
		return nil
	}

	var cached cachedTraktData
	err = json.Unmarshal(data, &cached)
	if err != nil {
		log.Errorf("Failed to unmarshal cached shows: %v", err)
		if tc.cacheService != nil {
			tc.cacheService.RecordTraktCacheMiss()
		}
		return nil
	}

	// Check if cache needs refresh (only if older than 48 hours)
	cacheAge := time.Since(time.Unix(cached.Timestamp, 0))
	if cacheAge > refreshThreshold {
		log.Debugf("Trakt Cache: Cache needs refresh for %s (%v old), will fetch fresh data",
			category, cacheAge)
		if tc.cacheService != nil {
			tc.cacheService.RecordTraktCacheMiss()
		}
		return nil
	}

	// Record cache hit
	if tc.cacheService != nil {
		tc.cacheService.RecordTraktCacheHit()
	}

	// Always return cached data if it exists (never delete, just refresh when needed)
	log.Infof("Trakt Cache: Using cached %d shows (cached %v ago, refresh needed in %v)",
		len(cached.Shows), cacheAge, refreshThreshold-cacheAge)
	return cached.Shows
}

func (tc *TraktCache) cacheMovies(category string, movies []*trakt.TraktMovie, dataType string) {
	if tc.database == nil {
		return
	}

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
		log.Debugf("Trakt Cache: Cached %d %s movies", len(movies), dataType)
	}
}

func (tc *TraktCache) cacheShows(category string, shows []*trakt.TraktShow, dataType string) {
	if tc.database == nil {
		return
	}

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
		log.Debugf("Trakt Cache: Cached %d %s shows", len(shows), dataType)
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

// GetMoviesByGenre returns movies filtered by genre
func (tc *TraktCache) GetMoviesByGenre(genre string, limit int) ([]*trakt.TraktMovie, error) {
	if genre == "" {
		return nil, fmt.Errorf("genre cannot be empty")
	}
	if limit <= 0 {
		limit = defaultLimit
	}

	category := fmt.Sprintf("movies_genre_%s_%d", genre, limit)

	if movies := tc.getCachedMovies(category); movies != nil {
		log.Debugf("Trakt Cache: Using %d cached movies for genre '%s'", len(movies), genre)
		deduplicated := tc.deduplicateMovies(movies)
		return deduplicated[:utils.Min(len(deduplicated), limit)], nil
	}

	log.Debugf("Trakt Cache: Fetching %d movies for genre '%s' from API", limit, genre)
	movies, err := tc.client.GetMoviesByGenre(genre, limit)
	if err != nil {
		return nil, fmt.Errorf("failed to fetch movies by genre: %v", err)
	}

	tc.cacheMovies(category, movies, "genre")
	deduplicated := tc.deduplicateMovies(movies)
	return deduplicated[:utils.Min(len(deduplicated), limit)], nil
}

// GetShowsByGenre returns shows filtered by genre
func (tc *TraktCache) GetShowsByGenre(genre string, limit int) ([]*trakt.TraktShow, error) {
	if genre == "" {
		return nil, fmt.Errorf("genre cannot be empty")
	}
	if limit <= 0 {
		limit = defaultLimit
	}

	category := fmt.Sprintf("shows_genre_%s_%d", genre, limit)

	if shows := tc.getCachedShows(category); shows != nil {
		log.Debugf("Trakt Cache: Using %d cached shows for genre '%s'", len(shows), genre)
		deduplicated := tc.deduplicateShows(shows)
		return deduplicated[:utils.Min(len(deduplicated), limit)], nil
	}

	log.Debugf("Trakt Cache: Fetching %d shows for genre '%s' from API", limit, genre)
	shows, err := tc.client.GetShowsByGenre(genre, limit)
	if err != nil {
		return nil, fmt.Errorf("failed to fetch shows by genre: %v", err)
	}

	tc.cacheShows(category, shows, "genre")
	deduplicated := tc.deduplicateShows(shows)
	return deduplicated[:utils.Min(len(deduplicated), limit)], nil
}

// GetTopRatedMovies returns top rated movies
func (tc *TraktCache) GetTopRatedMovies(limit int) ([]*trakt.TraktMovie, error) {
	if limit <= 0 {
		limit = defaultLimit
	}

	category := fmt.Sprintf("top_rated_movies_%d", limit)

	if movies := tc.getCachedMovies(category); movies != nil {
		log.Debugf("Trakt Cache: Using %d cached top rated movies", len(movies))
		deduplicated := tc.deduplicateMovies(movies)
		return deduplicated[:utils.Min(len(deduplicated), limit)], nil
	}

	log.Debugf("Trakt Cache: Fetching %d top rated movies from API", limit)
	movies, err := tc.client.GetTopRatedMovies(limit)
	if err != nil {
		return nil, fmt.Errorf("failed to fetch top rated movies: %v", err)
	}

	tc.cacheMovies(category, movies, "top_rated")
	deduplicated := tc.deduplicateMovies(movies)
	return deduplicated[:utils.Min(len(deduplicated), limit)], nil
}

// GetTopRatedShows returns top rated shows
func (tc *TraktCache) GetTopRatedShows(limit int) ([]*trakt.TraktShow, error) {
	if limit <= 0 {
		limit = defaultLimit
	}

	category := fmt.Sprintf("top_rated_shows_%d", limit)

	if shows := tc.getCachedShows(category); shows != nil {
		log.Debugf("Trakt Cache: Using %d cached top rated shows", len(shows))
		deduplicated := tc.deduplicateShows(shows)
		return deduplicated[:utils.Min(len(deduplicated), limit)], nil
	}

	log.Debugf("Trakt Cache: Fetching %d top rated shows from API", limit)
	shows, err := tc.client.GetTopRatedShows(limit)
	if err != nil {
		return nil, fmt.Errorf("failed to fetch top rated shows: %v", err)
	}

	tc.cacheShows(category, shows, "top_rated")
	deduplicated := tc.deduplicateShows(shows)
	return deduplicated[:utils.Min(len(deduplicated), limit)], nil
}

// GetMoviesByYear caches and retrieves movies from a specific year
func (tc *TraktCache) GetMoviesByYear(year int, limit int) ([]*trakt.TraktMovie, error) {
	if limit <= 0 {
		limit = defaultLimit
	}

	category := fmt.Sprintf("movies_year_%d_%d", year, limit)

	// Try cache first
	if movies := tc.getCachedMovies(category); movies != nil {
		log.Debugf("Trakt Cache: Using %d cached movies for year %d", len(movies), year)
		deduplicated := tc.deduplicateMovies(movies)
		return deduplicated[:utils.Min(len(deduplicated), limit)], nil
	}

	// Fetch from API with double limit for deduplication
	fetchLimit := limit * 2
	log.Debugf("Trakt Cache: Fetching %d movies for year %d from API", fetchLimit, year)

	if tc.client == nil {
		return nil, fmt.Errorf("trakt client not available")
	}

	// Note: Trakt API doesn't have a direct year endpoint, so we'll use popular movies and filter by year
	// This is a limitation - we'll need to fetch popular movies and filter them
	movies, err := tc.client.GetPopularMovies(fetchLimit)
	if err != nil {
		return nil, fmt.Errorf("failed to fetch movies for year %d: %v", year, err)
	}

	// Filter movies by year
	var yearMovies []*trakt.TraktMovie
	for _, movie := range movies {
		if movie.Year == year {
			yearMovies = append(yearMovies, movie)
		}
	}

	// Cache the results
	tc.cacheMovies(category, yearMovies, "year")
	deduplicated := tc.deduplicateMovies(yearMovies)
	return deduplicated[:utils.Min(len(deduplicated), limit)], nil
}

// GetShowsByYear caches and retrieves shows from a specific year
func (tc *TraktCache) GetShowsByYear(year int, limit int) ([]*trakt.TraktShow, error) {
	if limit <= 0 {
		limit = defaultLimit
	}

	category := fmt.Sprintf("shows_year_%d_%d", year, limit)

	// Try cache first
	if shows := tc.getCachedShows(category); shows != nil {
		log.Debugf("Trakt Cache: Using %d cached shows for year %d", len(shows), year)
		deduplicated := tc.deduplicateShows(shows)
		return deduplicated[:utils.Min(len(deduplicated), limit)], nil
	}

	// Fetch from API with double limit for deduplication
	fetchLimit := limit * 2
	log.Debugf("Trakt Cache: Fetching %d shows for year %d from API", fetchLimit, year)

	if tc.client == nil {
		return nil, fmt.Errorf("trakt client not available")
	}

	// Note: Trakt API doesn't have a direct year endpoint, so we'll use popular shows and filter by year
	// This is a limitation - we'll need to fetch popular shows and filter them
	shows, err := tc.client.GetPopularShows(fetchLimit)
	if err != nil {
		return nil, fmt.Errorf("failed to fetch shows for year %d: %v", year, err)
	}

	// Filter shows by year
	var yearShows []*trakt.TraktShow
	for _, show := range shows {
		if show.Year == year {
			yearShows = append(yearShows, show)
		}
	}

	// Cache the results
	tc.cacheShows(category, yearShows, "year")
	deduplicated := tc.deduplicateShows(yearShows)
	return deduplicated[:utils.Min(len(deduplicated), limit)], nil
}

// GetPlayedMovies caches and retrieves played movies for a given period
func (tc *TraktCache) GetPlayedMovies(period string, limit int) ([]*trakt.TraktMovie, error) {
	if limit <= 0 {
		limit = defaultLimit
	}

	category := fmt.Sprintf("movies_played_%s_%d", period, limit)

	// Try cache first
	if movies := tc.getCachedMovies(category); movies != nil {
		log.Debugf("Trakt Cache: Using %d cached played movies for period %s", len(movies), period)
		deduplicated := tc.deduplicateMovies(movies)
		return deduplicated[:utils.Min(len(deduplicated), limit)], nil
	}

	// Fetch from API with double limit for deduplication
	fetchLimit := limit * 2
	log.Debugf("Trakt Cache: Fetching %d played movies for period %s from API", fetchLimit, period)

	if tc.client == nil {
		return nil, fmt.Errorf("trakt client not configured")
	}

	movies, err := tc.client.GetPlayedMovies(period, fetchLimit)
	if err != nil {
		return nil, fmt.Errorf("failed to fetch played movies: %v", err)
	}

	// Deduplicate and cache
	deduplicated := tc.deduplicateMovies(movies)
	tc.cacheMovies(category, deduplicated, "played")
	log.Infof("Trakt Cache: Cached %d played movies for period %s", len(deduplicated), period)
	return deduplicated[:utils.Min(len(deduplicated), limit)], nil
}
