package services

import (
	"context"
	"fmt"
	"strconv"

	"gitlab.com/dx616b/streamx/internal/database"
	log "gitlab.com/dx616b/streamx/internal/logging"
	"gitlab.com/dx616b/streamx/internal/trakt"
	"gitlab.com/dx616b/streamx/internal/utils"
)

// TraktDiscoverySource implements DiscoverySource for Trakt
type TraktDiscoverySource struct {
	traktClient *trakt.Trakt
	traktCache  *database.TraktCache
	database    *database.Database
}

// NewTraktDiscoverySource creates a new Trakt discovery source
func NewTraktDiscoverySource(traktClient *trakt.Trakt, traktCache *database.TraktCache, database *database.Database) *TraktDiscoverySource {
	return &TraktDiscoverySource{
		traktClient: traktClient,
		traktCache:  traktCache,
		database:    database,
	}
}

// Name returns the name of this discovery source
func (t *TraktDiscoverySource) Name() string {
	return "trakt"
}

// IsConfigured returns true if Trakt is properly configured
func (t *TraktDiscoverySource) IsConfigured() bool {
	return t.traktClient != nil && t.traktClient.IsConfigured() && t.traktCache != nil
}

// Search performs a text search with optional filters
func (t *TraktDiscoverySource) Search(ctx context.Context, filters SearchFilters) ([]DiscoveryItem, error) {
	if !t.IsConfigured() {
		return nil, fmt.Errorf("trakt not configured")
	}

	// Determine search types
	searchTypes := []string{}
	if filters.Type == "" || filters.Type == "movie" {
		searchTypes = append(searchTypes, "movie")
	}
	if filters.Type == "" || filters.Type == "series" {
		searchTypes = append(searchTypes, "show")
	}

	// Default limit
	limit := filters.Limit
	if limit <= 0 {
		limit = 50
	}

	// Default page
	page := filters.Page
	if page <= 0 {
		page = 1
	}

	// Call Trakt search
	results, err := t.traktClient.Search(filters.Query, searchTypes, limit, page, "full", filters.Years, filters.Genres, filters.Languages, filters.Ratings)
	if err != nil {
		return nil, fmt.Errorf("trakt search failed: %w", err)
	}

	// Convert to DiscoveryItem
	items := make([]DiscoveryItem, 0, len(results))
	for _, result := range results {
		item := t.convertToDiscoveryItem(result)
		if item != nil {
			items = append(items, *item)
		}
	}

	return items, nil
}

// GetPopular returns popular items of the specified type
func (t *TraktDiscoverySource) GetPopular(ctx context.Context, contentType string, limit int) ([]DiscoveryItem, error) {
	if !t.IsConfigured() {
		return nil, fmt.Errorf("trakt not configured")
	}

	var items []DiscoveryItem

	if contentType == "movie" || contentType == "" {
		movies, err := t.traktCache.GetPopularMovies(limit)
		if err != nil {
			log.Warnf("TraktDiscoverySource: Failed to get popular movies: %v", err)
		} else {
			for _, movie := range movies {
				item := t.convertMovieToDiscoveryItem(movie)
				if item != nil {
					items = append(items, *item)
				}
			}
		}
	}

	if contentType == "series" || contentType == "" {
		shows, err := t.traktCache.GetPopularShows(limit)
		if err != nil {
			log.Warnf("TraktDiscoverySource: Failed to get popular shows: %v", err)
		} else {
			for _, show := range shows {
				item := t.convertShowToDiscoveryItem(show)
				if item != nil {
					items = append(items, *item)
				}
			}
		}
	}

	return items, nil
}

// GetTrending returns trending items of the specified type
func (t *TraktDiscoverySource) GetTrending(ctx context.Context, contentType string, limit int) ([]DiscoveryItem, error) {
	if !t.IsConfigured() {
		return nil, fmt.Errorf("trakt not configured")
	}

	var items []DiscoveryItem

	if contentType == "movie" || contentType == "" {
		movies, err := t.traktCache.GetTrendingMovies(limit)
		if err != nil {
			log.Warnf("TraktDiscoverySource: Failed to get trending movies: %v", err)
		} else {
			for _, movie := range movies {
				item := t.convertMovieToDiscoveryItem(movie)
				if item != nil {
					items = append(items, *item)
				}
			}
		}
	}

	if contentType == "series" || contentType == "" {
		shows, err := t.traktCache.GetTrendingShows(limit)
		if err != nil {
			log.Warnf("TraktDiscoverySource: Failed to get trending shows: %v", err)
		} else {
			for _, show := range shows {
				item := t.convertShowToDiscoveryItem(show)
				if item != nil {
					items = append(items, *item)
				}
			}
		}
	}

	return items, nil
}

// GetAnticipated returns anticipated items (if supported)
func (t *TraktDiscoverySource) GetAnticipated(ctx context.Context, contentType string, limit int) ([]DiscoveryItem, error) {
	if !t.IsConfigured() {
		return nil, fmt.Errorf("trakt not configured")
	}

	var items []DiscoveryItem

	if contentType == "movie" || contentType == "" {
		movies, err := t.traktCache.GetAnticipatedMovies(limit)
		if err != nil {
			log.Warnf("TraktDiscoverySource: Failed to get anticipated movies: %v", err)
		} else {
			for _, movie := range movies {
				item := t.convertMovieToDiscoveryItem(movie)
				if item != nil {
					items = append(items, *item)
				}
			}
		}
	}

	if contentType == "series" || contentType == "" {
		shows, err := t.traktCache.GetAnticipatedShows(limit)
		if err != nil {
			log.Warnf("TraktDiscoverySource: Failed to get anticipated shows: %v", err)
		} else {
			for _, show := range shows {
				item := t.convertShowToDiscoveryItem(show)
				if item != nil {
					items = append(items, *item)
				}
			}
		}
	}

	return items, nil
}

// GetTopRated returns top rated items (if supported)
func (t *TraktDiscoverySource) GetTopRated(ctx context.Context, contentType string, limit int) ([]DiscoveryItem, error) {
	if !t.IsConfigured() {
		return nil, fmt.Errorf("trakt not configured")
	}

	var items []DiscoveryItem

	if contentType == "movie" || contentType == "" {
		movies, err := t.traktCache.GetTopRatedMovies(limit)
		if err != nil {
			log.Warnf("TraktDiscoverySource: Failed to get top rated movies: %v", err)
		} else {
			for _, movie := range movies {
				item := t.convertMovieToDiscoveryItem(movie)
				if item != nil {
					items = append(items, *item)
				}
			}
		}
	}

	if contentType == "series" || contentType == "" {
		shows, err := t.traktCache.GetTopRatedShows(limit)
		if err != nil {
			log.Warnf("TraktDiscoverySource: Failed to get top rated shows: %v", err)
		} else {
			for _, show := range shows {
				item := t.convertShowToDiscoveryItem(show)
				if item != nil {
					items = append(items, *item)
				}
			}
		}
	}

	return items, nil
}

// Helper methods to convert Trakt types to DiscoveryItem

func (t *TraktDiscoverySource) convertToDiscoveryItem(result trakt.SearchResult) *DiscoveryItem {
	if result.Movie != nil {
		return t.convertMovieToDiscoveryItem(result.Movie)
	}
	if result.Show != nil {
		return t.convertShowToDiscoveryItem(result.Show)
	}
	return nil
}

func (t *TraktDiscoverySource) convertMovieToDiscoveryItem(movie *trakt.TraktMovie) *DiscoveryItem {
	if movie == nil {
		return nil
	}

	item := &DiscoveryItem{
		Type:          "movie",
		Title:         movie.Title,
		Year:          movie.Year,
		IMDBID:        movie.IDs.IMDB,
		TMDBID:        movie.IDs.TMDB,
		TraktID:       movie.IDs.Trakt,
		Slug:          movie.IDs.Slug,
		Overview:      movie.Overview,
		Language:      movie.Language,
		Runtime:       movie.Runtime,
		Genres:        movie.Genres,
		Certification: movie.Certification,
		Released:      movie.Released,
		Country:       movie.Country,
		Source:        "trakt",
		SourceID:      strconv.Itoa(movie.IDs.Trakt),
	}
	
	// Populate Languages array from Language field
	if movie.Language != "" {
		item.Languages = []string{movie.Language}
	}

	// Extract poster and fanart from images
	if movie.Images != nil {
		if poster, ok := movie.Images.Poster.(map[string]interface{}); ok {
			if full, ok := poster["full"].(string); ok {
				item.Poster = full
			}
		}
		if fanart, ok := movie.Images.Fanart.(map[string]interface{}); ok {
			if full, ok := fanart["full"].(string); ok {
				item.Fanart = full
			}
		}
	}

	// Check cache status (deferred to avoid excessive DB queries - can be done in batch later)
	// For now, set cache key but don't check status to avoid N+1 query problem
	if item.IMDBID != "" {
		// Normalize IMDB ID for cache key to ensure consistency
		if normalizedID, err := utils.NormalizeIMDBID(item.IMDBID); err == nil && normalizedID != "" {
			item.CacheKey = fmt.Sprintf("movie_%s", normalizedID)
		} else {
			item.CacheKey = fmt.Sprintf("movie_%s", item.IMDBID)
		}
		// Cache status check can be done in batch after all items are collected
		item.HasCache = false // Will be set later if needed
	}

	return item
}

func (t *TraktDiscoverySource) convertShowToDiscoveryItem(show *trakt.TraktShow) *DiscoveryItem {
	if show == nil {
		return nil
	}

	item := &DiscoveryItem{
		Type:          "series",
		Title:         show.Title,
		Year:          show.Year,
		IMDBID:        show.IDs.IMDB,
		TMDBID:        show.IDs.TMDB,
		TVDBID:        show.IDs.TVDB,
		TraktID:       show.IDs.Trakt,
		Slug:          show.IDs.Slug,
		Overview:      show.Overview,
		Language:      show.Language,
		Runtime:       show.Runtime,
		Genres:        show.Genres,
		Certification: show.Certification,
		Network:       show.Network,
		Status:        show.Status,
		FirstAired:    show.FirstAired,
		Country:       show.Country,
		Source:        "trakt",
		SourceID:      strconv.Itoa(show.IDs.Trakt),
	}
	
	// Populate Languages array from Language field
	if show.Language != "" {
		item.Languages = []string{show.Language}
	}

	// Extract poster and fanart from images
	if show.Images != nil {
		if poster, ok := show.Images.Poster.(map[string]interface{}); ok {
			if full, ok := poster["full"].(string); ok {
				item.Poster = full
			}
		}
		if fanart, ok := show.Images.Fanart.(map[string]interface{}); ok {
			if full, ok := fanart["full"].(string); ok {
				item.Fanart = full
			}
		}
	}

	// Check cache status (deferred to avoid excessive DB queries - can be done in batch later)
	// For now, set cache key but don't check status to avoid N+1 query problem
	if item.IMDBID != "" {
		// Normalize IMDB ID for cache key to ensure consistency
		if normalizedID, err := utils.NormalizeIMDBID(item.IMDBID); err == nil && normalizedID != "" {
			item.CacheKey = fmt.Sprintf("series_%s", normalizedID)
		} else {
			item.CacheKey = fmt.Sprintf("series_%s", item.IMDBID)
		}
		// Cache status check can be done in batch after all items are collected
		item.HasCache = false // Will be set later if needed
	}

	return item
}
