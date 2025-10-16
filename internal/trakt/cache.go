package trakt

import (
	"encoding/json"
	"fmt"
	"time"

	"github.com/coocood/freecache"
	log "gitlab.com/dx616b/streamx/internal/logging"
	"gitlab.com/dx616b/streamx/internal/utils"
)

const (
	traktCacheExpiry = 30 * 24 * 60 * 60 // 30 days - build a persistent database of content
	defaultLimit     = 500               // Default number of items to fetch (increased from 100)
)

type TraktCache struct {
	client *Trakt
	cache  *freecache.Cache
}

type cachedTraktData struct {
	Movies    []*TraktMovie `json:"movies"`
	Shows     []*TraktShow  `json:"shows"`
	Timestamp int64         `json:"timestamp"`
	Type      string        `json:"type"` // "trending" or "popular"
}

func NewCache(cacheSize int, apiKey string) *TraktCache {
	return &TraktCache{
		client: New(apiKey),
		cache:  freecache.NewCache(cacheSize),
	}
}

// GetTrendingMovies returns cached trending movies or fetches fresh data
func (tc *TraktCache) GetTrendingMovies(limit int) ([]*TraktMovie, error) {
	if limit <= 0 {
		limit = defaultLimit
	}

	cacheKey := fmt.Sprintf("trakt_trending_movies_%d", limit)

	// Try cache first
	if movies := tc.getCachedMovies(cacheKey); movies != nil {
		log.Infof("Trakt Cache: Using %d cached trending movies", len(movies))
		deduplicated := tc.deduplicateMovies(movies)
		return deduplicated[:min(len(deduplicated), limit)], nil
	}

	// Fetch fresh data
	log.Infof("Trakt Cache: No cached data, fetching trending movies from Trakt")
	movies, err := tc.client.GetTrendingMovies(limit * 2) // Fetch more to account for deduplication
	if err != nil {
		return nil, err
	}

	// Deduplicate and cache
	deduplicated := tc.deduplicateMovies(movies)
	tc.cacheMovies(cacheKey, deduplicated, "trending")
	log.Infof("Trakt Cache: Cached %d trending movies", len(deduplicated))
	return deduplicated[:min(len(deduplicated), limit)], nil
}

// GetPopularMovies returns cached popular movies or fetches fresh data
func (tc *TraktCache) GetPopularMovies(limit int) ([]*TraktMovie, error) {
	if limit <= 0 {
		limit = defaultLimit
	}

	cacheKey := fmt.Sprintf("trakt_popular_movies_%d", limit)

	// Try cache first
	if movies := tc.getCachedMovies(cacheKey); movies != nil {
		log.Infof("Trakt Cache: Using %d cached popular movies", len(movies))
		deduplicated := tc.deduplicateMovies(movies)
		return deduplicated[:min(len(deduplicated), limit)], nil
	}

	// Fetch fresh data
	log.Infof("Trakt Cache: No cached data, fetching popular movies from Trakt")
	movies, err := tc.client.GetPopularMovies(limit * 2) // Fetch more to account for deduplication
	if err != nil {
		return nil, err
	}

	// Deduplicate and cache
	deduplicated := tc.deduplicateMovies(movies)
	tc.cacheMovies(cacheKey, deduplicated, "popular")
	return deduplicated[:min(len(deduplicated), limit)], nil
}

// GetTrendingShows returns cached trending shows or fetches fresh data
func (tc *TraktCache) GetTrendingShows(limit int) ([]*TraktShow, error) {
	if limit <= 0 {
		limit = defaultLimit
	}

	cacheKey := fmt.Sprintf("trakt_trending_shows_%d", limit)

	// Try cache first
	if shows := tc.getCachedShows(cacheKey); shows != nil {
		log.Infof("Trakt Cache: Using %d cached trending shows", len(shows))
		deduplicated := tc.deduplicateShows(shows)
		return deduplicated[:min(len(deduplicated), limit)], nil
	}

	// Fetch fresh data
	log.Infof("Trakt Cache: No cached data, fetching trending shows from Trakt")
	shows, err := tc.client.GetTrendingShows(limit * 2) // Fetch more to account for deduplication
	if err != nil {
		return nil, err
	}

	// Deduplicate and cache
	deduplicated := tc.deduplicateShows(shows)
	tc.cacheShows(cacheKey, deduplicated, "trending")
	log.Infof("Trakt Cache: Cached %d trending shows", len(deduplicated))
	return deduplicated[:min(len(deduplicated), limit)], nil
}

// GetPopularShows returns cached popular shows or fetches fresh data
func (tc *TraktCache) GetPopularShows(limit int) ([]*TraktShow, error) {
	if limit <= 0 {
		limit = defaultLimit
	}

	cacheKey := fmt.Sprintf("trakt_popular_shows_%d", limit)

	// Try cache first
	if shows := tc.getCachedShows(cacheKey); shows != nil {
		log.Infof("Trakt Cache: Using %d cached popular shows (limit: %d)", len(shows), limit)
		deduplicated := tc.deduplicateShows(shows)
		return deduplicated[:min(len(deduplicated), limit)], nil
	}

	// Fetch fresh data
	log.Infof("Trakt Cache: No cached data, fetching popular shows from Trakt")
	shows, err := tc.client.GetPopularShows(limit * 2) // Fetch more to account for deduplication
	if err != nil {
		return nil, err
	}

	// Deduplicate and cache
	deduplicated := tc.deduplicateShows(shows)
	tc.cacheShows(cacheKey, deduplicated, "popular")
	return deduplicated[:min(len(deduplicated), limit)], nil
}

// Helper methods for caching
func (tc *TraktCache) getCachedMovies(key string) []*TraktMovie {
	data, err := tc.cache.Get([]byte(key))
	if err != nil {
		return nil
	}

	var cached cachedTraktData
	err = json.Unmarshal(data, &cached)
	if err != nil {
		log.Errorf("Trakt Cache: Failed to unmarshal cached movies: %v", err)
		return nil
	}

	// Always return cached data - maintain persistent database of 100 entries
	// Cache is refreshed nightly with latest data, no expiry needed
	log.Debugf("Trakt Cache: Using persistent database of %d movies", len(cached.Movies))

	return cached.Movies
}

func (tc *TraktCache) getCachedShows(key string) []*TraktShow {
	data, err := tc.cache.Get([]byte(key))
	if err != nil {
		return nil
	}

	var cached cachedTraktData
	err = json.Unmarshal(data, &cached)
	if err != nil {
		log.Errorf("Trakt Cache: Failed to unmarshal cached shows: %v", err)
		return nil
	}

	// Always return cached data - maintain persistent database of 100 entries
	// Cache is refreshed nightly with latest data, no expiry needed
	log.Debugf("Trakt Cache: Using persistent database of %d shows", len(cached.Shows))

	return cached.Shows
}

func (tc *TraktCache) cacheMovies(key string, movies []*TraktMovie, dataType string) {
	if len(movies) == 0 {
		return
	}

	cached := cachedTraktData{
		Movies:    movies,
		Timestamp: time.Now().Unix(),
		Type:      dataType,
	}

	data, err := json.Marshal(cached)
	if err != nil {
		log.Errorf("Trakt Cache: Failed to marshal movies: %v", err)
		return
	}

	err = tc.cache.Set([]byte(key), data, traktCacheExpiry)
	if err != nil {
		log.Errorf("Trakt Cache: Failed to cache movies: %v", err)
	} else {
		log.Infof("Trakt Cache: Cached %d %s movies", len(movies), dataType)
	}
}

func (tc *TraktCache) cacheShows(key string, shows []*TraktShow, dataType string) {
	if len(shows) == 0 {
		return
	}

	cached := cachedTraktData{
		Shows:     shows,
		Timestamp: time.Now().Unix(),
		Type:      dataType,
	}

	data, err := json.Marshal(cached)
	if err != nil {
		log.Errorf("Trakt Cache: Failed to marshal shows: %v", err)
		return
	}

	err = tc.cache.Set([]byte(key), data, traktCacheExpiry)
	if err != nil {
		log.Errorf("Trakt Cache: Failed to cache shows: %v", err)
	} else {
		log.Infof("Trakt Cache: Cached %d %s shows", len(shows), dataType)
	}
}

// ClearCache clears all Trakt cached data
func (tc *TraktCache) ClearCache() {
	// Since freecache doesn't support prefix deletion, we recreate the cache
	cacheSize := 50 * 1024 * 1024 // Use the same size as initialization
	tc.cache = freecache.NewCache(cacheSize)
	log.Infof("Trakt Cache: Cleared all cached data")
}

// GetCacheStats returns cache statistics
func (tc *TraktCache) GetCacheStats() map[string]interface{} {
	return map[string]interface{}{
		"entry_count": int64(tc.cache.EntryCount()),
	}
}

// deduplicateMovies removes duplicate movies based on IMDB ID
func (tc *TraktCache) deduplicateMovies(movies []*TraktMovie) []*TraktMovie {
	seen := make(map[string]bool)
	var deduplicated []*TraktMovie

	for _, movie := range movies {
		// Use IMDB ID as primary deduplication key
		key := movie.IDs.IMDB
		if key == "" {
			// Fallback to Trakt ID if no IMDB ID
			key = fmt.Sprintf("trakt_%d", movie.IDs.Trakt)
		}

		if !seen[key] {
			seen[key] = true
			deduplicated = append(deduplicated, movie)
		}
	}

	if len(deduplicated) != len(movies) {
		log.Infof("Trakt Cache: Deduplicated %d movies to %d unique entries", len(movies), len(deduplicated))
	}

	return deduplicated
}

// deduplicateShows removes duplicate shows based on IMDB ID
func (tc *TraktCache) deduplicateShows(shows []*TraktShow) []*TraktShow {
	seen := make(map[string]bool)
	var deduplicated []*TraktShow

	for _, show := range shows {
		// Use IMDB ID as primary deduplication key
		key := show.IDs.IMDB
		if key == "" {
			// Fallback to Trakt ID if no IMDB ID
			key = fmt.Sprintf("trakt_%d", show.IDs.Trakt)
		}

		if !seen[key] {
			seen[key] = true
			deduplicated = append(deduplicated, show)
		}
	}

	if len(deduplicated) != len(shows) {
		log.Infof("Trakt Cache: Deduplicated %d shows to %d unique entries", len(shows), len(deduplicated))
	}

	return deduplicated
}

// GetPlayedMovies returns cached played movies or fetches fresh data
func (tc *TraktCache) GetPlayedMovies(period string, limit int) ([]*TraktMovie, error) {
	if limit <= 0 {
		limit = defaultLimit
	}

	cacheKey := fmt.Sprintf("trakt_played_movies_%s_%d", period, limit)

	// Try cache first
	if movies := tc.getCachedMovies(cacheKey); movies != nil {
		log.Infof("Trakt Cache: Using %d cached played movies for period %s", len(movies), period)
		deduplicated := tc.deduplicateMovies(movies)
		return deduplicated[:min(len(deduplicated), limit)], nil
	}

	// Fetch fresh data
	log.Infof("Trakt Cache: No cached data, fetching played movies from Trakt for period %s", period)
	movies, err := tc.client.GetPlayedMovies(period, limit*2) // Fetch more to account for deduplication
	if err != nil {
		return nil, err
	}

	// Deduplicate and cache
	deduplicated := tc.deduplicateMovies(movies)
	tc.cacheMovies(cacheKey, deduplicated, "played")
	log.Infof("Trakt Cache: Cached %d played movies for period %s", len(deduplicated), period)
	return deduplicated[:min(len(deduplicated), limit)], nil
}

// Helper function for min
// min is now an alias to the common utility function
func min(a, b int) int {
	return utils.Min(a, b)
}
