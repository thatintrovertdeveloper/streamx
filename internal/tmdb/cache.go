package tmdb

import (
	"encoding/json"
	"fmt"

	"github.com/coocood/freecache"
	log "gitlab.com/dx616b/streamx/internal/logging"
)

const (
	tmdbCacheExpiry = 24 * 60 * 60 // 24 hours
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

	cache := freecache.NewCache(50 * 1024 * 1024) // 50MB cache (reduced from 100MB for lower idle memory)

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

func (tc *TMDBCache) cacheMovies(key string, movies []TMDBMovie, _ string) {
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

// TV Show Cache Methods

// GetPopularTVShows returns cached popular TV shows or fetches fresh data
func (tc *TMDBCache) GetPopularTVShows(page int) ([]TMDBTVShow, error) {
	if page <= 0 {
		page = 1
	}

	cacheKey := fmt.Sprintf("popular_tv_shows_page_%d", page)

	// Try cache first
	if cached := tc.getCachedTVShows(cacheKey); cached != nil {
		log.Debugf("TMDB Cache: Using cached popular TV shows for page %d", page)
		return cached, nil
	}

	// Cache miss - fetch from API
	log.Debugf("TMDB Cache: Cache miss for popular TV shows page %d, fetching from API", page)
	tvShows, err := tc.client.GetPopularTVShows(page)
	if err != nil {
		return nil, err
	}

	// Cache the results
	tc.setCachedTVShows(cacheKey, tvShows)
	log.Debugf("TMDB Cache: Cached %d popular TV shows from page %d", len(tvShows), page)
	return tvShows, nil
}

// GetTopRatedTVShows returns cached top rated TV shows or fetches fresh data
func (tc *TMDBCache) GetTopRatedTVShows(page int) ([]TMDBTVShow, error) {
	if page <= 0 {
		page = 1
	}

	cacheKey := fmt.Sprintf("top_rated_tv_shows_page_%d", page)

	// Try cache first
	if cached := tc.getCachedTVShows(cacheKey); cached != nil {
		log.Debugf("TMDB Cache: Using cached top rated TV shows for page %d", page)
		return cached, nil
	}

	// Cache miss - fetch from API
	log.Debugf("TMDB Cache: Cache miss for top rated TV shows page %d, fetching from API", page)
	tvShows, err := tc.client.GetTopRatedTVShows(page)
	if err != nil {
		return nil, err
	}

	// Cache the results
	tc.setCachedTVShows(cacheKey, tvShows)
	log.Debugf("TMDB Cache: Cached %d top rated TV shows from page %d", len(tvShows), page)
	return tvShows, nil
}

// GetOnTheAirTVShows returns cached on the air TV shows or fetches fresh data
func (tc *TMDBCache) GetOnTheAirTVShows(page int) ([]TMDBTVShow, error) {
	if page <= 0 {
		page = 1
	}

	cacheKey := fmt.Sprintf("on_the_air_tv_shows_page_%d", page)

	// Try cache first
	if cached := tc.getCachedTVShows(cacheKey); cached != nil {
		log.Debugf("TMDB Cache: Using cached on the air TV shows for page %d", page)
		return cached, nil
	}

	// Cache miss - fetch from API
	log.Debugf("TMDB Cache: Cache miss for on the air TV shows page %d, fetching from API", page)
	tvShows, err := tc.client.GetOnTheAirTVShows(page)
	if err != nil {
		return nil, err
	}

	// Cache the results
	tc.setCachedTVShows(cacheKey, tvShows)
	log.Debugf("TMDB Cache: Cached %d on the air TV shows from page %d", len(tvShows), page)
	return tvShows, nil
}

// GetAiringTodayTVShows returns cached airing today TV shows or fetches fresh data
func (tc *TMDBCache) GetAiringTodayTVShows(page int) ([]TMDBTVShow, error) {
	if page <= 0 {
		page = 1
	}

	cacheKey := fmt.Sprintf("airing_today_tv_shows_page_%d", page)

	// Try cache first
	if cached := tc.getCachedTVShows(cacheKey); cached != nil {
		log.Debugf("TMDB Cache: Using cached airing today TV shows for page %d", page)
		return cached, nil
	}

	// Cache miss - fetch from API
	log.Debugf("TMDB Cache: Cache miss for airing today TV shows page %d, fetching from API", page)
	tvShows, err := tc.client.GetAiringTodayTVShows(page)
	if err != nil {
		return nil, err
	}

	// Cache the results
	tc.setCachedTVShows(cacheKey, tvShows)
	log.Debugf("TMDB Cache: Cached %d airing today TV shows from page %d", len(tvShows), page)
	return tvShows, nil
}

// GetTVShowsByGenre returns cached TV shows by genre or fetches fresh data
func (tc *TMDBCache) GetTVShowsByGenre(genreID int, page int) ([]TMDBTVShow, error) {
	if page <= 0 {
		page = 1
	}

	cacheKey := fmt.Sprintf("tv_shows_genre_%d_page_%d", genreID, page)

	// Try cache first
	if cached := tc.getCachedTVShows(cacheKey); cached != nil {
		log.Debugf("TMDB Cache: Using cached TV shows for genre %d page %d", genreID, page)
		return cached, nil
	}

	// Cache miss - fetch from API
	log.Debugf("TMDB Cache: Cache miss for TV shows genre %d page %d, fetching from API", genreID, page)
	tvShows, err := tc.client.GetTVShowsByGenre(genreID, page)
	if err != nil {
		return nil, err
	}

	// Cache the results
	tc.setCachedTVShows(cacheKey, tvShows)
	log.Debugf("TMDB Cache: Cached %d TV shows for genre %d from page %d", len(tvShows), genreID, page)
	return tvShows, nil
}

// Helper methods for TV show caching
func (tc *TMDBCache) getCachedTVShows(key string) []TMDBTVShow {
	if tc.cache == nil {
		return nil
	}

	data, err := tc.cache.Get([]byte(key))
	if err != nil {
		return nil
	}

	var tvShows []TMDBTVShow
	if err := json.Unmarshal(data, &tvShows); err != nil {
		log.Warnf("TMDB Cache: Failed to unmarshal cached TV shows for key %s: %v", key, err)
		return nil
	}

	return tvShows
}

func (tc *TMDBCache) setCachedTVShows(key string, tvShows []TMDBTVShow) {
	if tc.cache == nil {
		return
	}

	data, err := json.Marshal(tvShows)
	if err != nil {
		log.Warnf("TMDB Cache: Failed to marshal TV shows for caching key %s: %v", key, err)
		return
	}

	if err := tc.cache.Set([]byte(key), data, tmdbCacheExpiry); err != nil {
		log.Warnf("TMDB Cache: Failed to cache TV shows for key %s: %v", key, err)
	}
}
