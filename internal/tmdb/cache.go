package tmdb

import (
	"encoding/json"
	"fmt"

	"github.com/coocood/freecache"
	log "gitlab.com/dx616b/streamx/internal/logging"
)

const (
	tmdbCacheExpiry = 24 * 60 * 60 // 24 hours
	defaultLimit    = 500          // Default number of items to fetch
)

type TMDBCache struct {
	client *TMDB
	cache  *freecache.Cache
}

// NewTMDBCache creates a new TMDB cache
func NewTMDBCache(client *TMDB) *TMDBCache {
	if client == nil {
		return nil
	}

	cache := freecache.NewCache(100 * 1024 * 1024) // 100MB cache

	return &TMDBCache{
		client: client,
		cache:  cache,
	}
}

// GetPopularMovies returns cached popular movies or fetches fresh data
func (tc *TMDBCache) GetPopularMovies(page int) ([]TMDBMovie, error) {
	if page <= 0 {
		page = 1
	}

	cacheKey := fmt.Sprintf("tmdb_popular_movies_%d", page)

	// Try cache first
	if movies := tc.getCachedMovies(cacheKey); movies != nil {
		log.Debugf("TMDB Cache: Using %d cached popular movies from page %d", len(movies), page)
		return movies, nil
	}

	// Fetch fresh data
	log.Debugf("TMDB Cache: No cached data, fetching popular movies from TMDB page %d", page)
	movies, err := tc.client.GetPopularMovies(page)
	if err != nil {
		return nil, err
	}

	// Cache the results
	tc.cacheMovies(cacheKey, movies, "popular")
	log.Debugf("TMDB Cache: Cached %d popular movies from page %d", len(movies), page)
	return movies, nil
}

// GetTopRatedMovies returns cached top rated movies or fetches fresh data
func (tc *TMDBCache) GetTopRatedMovies(page int) ([]TMDBMovie, error) {
	if page <= 0 {
		page = 1
	}

	cacheKey := fmt.Sprintf("tmdb_top_rated_movies_%d", page)

	// Try cache first
	if movies := tc.getCachedMovies(cacheKey); movies != nil {
		log.Debugf("TMDB Cache: Using %d cached top rated movies from page %d", len(movies), page)
		return movies, nil
	}

	// Fetch fresh data
	log.Debugf("TMDB Cache: No cached data, fetching top rated movies from TMDB page %d", page)
	movies, err := tc.client.GetTopRatedMovies(page)
	if err != nil {
		return nil, err
	}

	// Cache the results
	tc.cacheMovies(cacheKey, movies, "top_rated")
	log.Debugf("TMDB Cache: Cached %d top rated movies from page %d", len(movies), page)
	return movies, nil
}

// GetUpcomingMovies returns cached upcoming movies or fetches fresh data
func (tc *TMDBCache) GetUpcomingMovies(page int) ([]TMDBMovie, error) {
	if page <= 0 {
		page = 1
	}

	cacheKey := fmt.Sprintf("tmdb_upcoming_movies_%d", page)

	// Try cache first
	if movies := tc.getCachedMovies(cacheKey); movies != nil {
		log.Debugf("TMDB Cache: Using %d cached upcoming movies from page %d", len(movies), page)
		return movies, nil
	}

	// Fetch fresh data
	log.Debugf("TMDB Cache: No cached data, fetching upcoming movies from TMDB page %d", page)
	movies, err := tc.client.GetUpcomingMovies(page)
	if err != nil {
		return nil, err
	}

	// Cache the results
	tc.cacheMovies(cacheKey, movies, "upcoming")
	log.Debugf("TMDB Cache: Cached %d upcoming movies from page %d", len(movies), page)
	return movies, nil
}

// GetNowPlayingMovies returns cached now playing movies or fetches fresh data
func (tc *TMDBCache) GetNowPlayingMovies(page int) ([]TMDBMovie, error) {
	if page <= 0 {
		page = 1
	}

	cacheKey := fmt.Sprintf("tmdb_now_playing_movies_%d", page)

	// Try cache first
	if movies := tc.getCachedMovies(cacheKey); movies != nil {
		log.Debugf("TMDB Cache: Using %d cached now playing movies from page %d", len(movies), page)
		return movies, nil
	}

	// Fetch fresh data
	log.Debugf("TMDB Cache: No cached data, fetching now playing movies from TMDB page %d", page)
	movies, err := tc.client.GetNowPlayingMovies(page)
	if err != nil {
		return nil, err
	}

	// Cache the results
	tc.cacheMovies(cacheKey, movies, "now_playing")
	log.Debugf("TMDB Cache: Cached %d now playing movies from page %d", len(movies), page)
	return movies, nil
}

// GetMoviesByGenre returns cached movies by genre or fetches fresh data
func (tc *TMDBCache) GetMoviesByGenre(genreID int, page int) ([]TMDBMovie, error) {
	if page <= 0 {
		page = 1
	}

	cacheKey := fmt.Sprintf("tmdb_genre_movies_%d_%d", genreID, page)

	// Try cache first
	if movies := tc.getCachedMovies(cacheKey); movies != nil {
		log.Debugf("TMDB Cache: Using %d cached movies for genre %d from page %d", len(movies), genreID, page)
		return movies, nil
	}

	// Fetch fresh data
	log.Debugf("TMDB Cache: No cached data, fetching movies for genre %d from TMDB page %d", genreID, page)
	movies, err := tc.client.GetMoviesByGenre(genreID, page)
	if err != nil {
		return nil, err
	}

	// Cache the results
	tc.cacheMovies(cacheKey, movies, "genre")
	log.Debugf("TMDB Cache: Cached %d movies for genre %d from page %d", len(movies), genreID, page)
	return movies, nil
}

// GetMoviesByYear returns cached movies by year or fetches fresh data
func (tc *TMDBCache) GetMoviesByYear(year int, page int) ([]TMDBMovie, error) {
	if page <= 0 {
		page = 1
	}

	cacheKey := fmt.Sprintf("tmdb_year_movies_%d_%d", year, page)

	// Try cache first
	if movies := tc.getCachedMovies(cacheKey); movies != nil {
		log.Debugf("TMDB Cache: Using %d cached movies for year %d from page %d", len(movies), year, page)
		return movies, nil
	}

	// Fetch fresh data
	log.Debugf("TMDB Cache: No cached data, fetching movies for year %d from TMDB page %d", year, page)
	movies, err := tc.client.GetMoviesByYear(year, page)
	if err != nil {
		return nil, err
	}

	// Cache the results
	tc.cacheMovies(cacheKey, movies, "year")
	log.Debugf("TMDB Cache: Cached %d movies for year %d from page %d", len(movies), year, page)
	return movies, nil
}

// GetSimilarMovies returns cached similar movies or fetches fresh data
func (tc *TMDBCache) GetSimilarMovies(movieID int, page int) ([]TMDBMovie, error) {
	if page <= 0 {
		page = 1
	}

	cacheKey := fmt.Sprintf("tmdb_similar_movies_%d_%d", movieID, page)

	// Try cache first
	if movies := tc.getCachedMovies(cacheKey); movies != nil {
		log.Debugf("TMDB Cache: Using %d cached similar movies for movie %d from page %d", len(movies), movieID, page)
		return movies, nil
	}

	// Fetch fresh data
	log.Debugf("TMDB Cache: No cached data, fetching similar movies for movie %d from TMDB page %d", movieID, page)
	movies, err := tc.client.GetSimilarMovies(movieID, page)
	if err != nil {
		return nil, err
	}

	// Cache the results
	tc.cacheMovies(cacheKey, movies, "similar")
	log.Debugf("TMDB Cache: Cached %d similar movies for movie %d from page %d", len(movies), movieID, page)
	return movies, nil
}

// Helper methods for caching
func (tc *TMDBCache) getCachedMovies(key string) []TMDBMovie {
	if tc.cache == nil {
		return nil
	}

	data, err := tc.cache.Get([]byte(key))
	if err != nil {
		return nil
	}

	var movies []TMDBMovie
	if err := json.Unmarshal(data, &movies); err != nil {
		log.Warnf("TMDB Cache: Failed to unmarshal cached movies for key %s: %v", key, err)
		return nil
	}

	return movies
}

func (tc *TMDBCache) cacheMovies(key string, movies []TMDBMovie, category string) {
	if tc.cache == nil {
		return
	}

	data, err := json.Marshal(movies)
	if err != nil {
		log.Warnf("TMDB Cache: Failed to marshal movies for caching: %v", err)
		return
	}

	err = tc.cache.Set([]byte(key), data, tmdbCacheExpiry)
	if err != nil {
		log.Warnf("TMDB Cache: Failed to cache movies for key %s: %v", key, err)
	}
}

// ClearCache clears the TMDB cache
func (tc *TMDBCache) ClearCache() {
	if tc.cache != nil {
		tc.cache.Clear()
		log.Info("TMDB Cache: Cache cleared")
	}
}
