package services

import (
	"context"
	"fmt"
	"strconv"
	"strings"

	log "gitlab.com/dx616b/streamx/internal/logging"
	"gitlab.com/dx616b/streamx/internal/cinemeta"
	"gitlab.com/dx616b/streamx/internal/database"
	"gitlab.com/dx616b/streamx/internal/trakt"
	"gitlab.com/dx616b/streamx/internal/tmdb"
	"gitlab.com/dx616b/streamx/internal/utils"
)

// TMDBDiscoverySource implements DiscoverySource for TMDB
type TMDBDiscoverySource struct {
	tmdbClient *tmdb.TMDB
	tmdbCache  *tmdb.TMDBCache
	database   *database.Database
	cinemetaClient *cinemeta.CineMeta
	traktClient *trakt.Trakt // For enriching with IMDB metadata
}

// NewTMDBDiscoverySource creates a new TMDB discovery source
func NewTMDBDiscoverySource(tmdbClient *tmdb.TMDB, tmdbCache *tmdb.TMDBCache, database *database.Database, cinemetaClient *cinemeta.CineMeta, traktClient *trakt.Trakt) *TMDBDiscoverySource {
	return &TMDBDiscoverySource{
		tmdbClient: tmdbClient,
		tmdbCache:  tmdbCache,
		database:   database,
		cinemetaClient: cinemetaClient,
		traktClient: traktClient,
	}
}

// Name returns the name of this discovery source
func (t *TMDBDiscoverySource) Name() string {
	return "tmdb"
}

// IsConfigured returns true if TMDB is properly configured
func (t *TMDBDiscoverySource) IsConfigured() bool {
	return t.tmdbClient != nil && t.tmdbCache != nil && t.tmdbClient.IsConfigured()
}

// Search performs a text search with optional filters
func (t *TMDBDiscoverySource) Search(ctx context.Context, filters SearchFilters) ([]DiscoveryItem, error) {
	if !t.IsConfigured() {
		return nil, fmt.Errorf("tmdb not configured")
	}

	if filters.Query == "" {
		return []DiscoveryItem{}, nil
	}

	var items []DiscoveryItem
	page := filters.Page
	if page <= 0 {
		page = 1
	}

	// Search movies if type is movie or empty
	if filters.Type == "" || filters.Type == "movie" {
		movies, err := t.tmdbClient.SearchMovies(filters.Query, page)
		if err != nil {
			log.Warnf("TMDBDiscoverySource: Failed to search movies: %v", err)
		} else {
			for _, movie := range movies {
				item := t.convertMovieToDiscoveryItem(movie)
				if item != nil {
					items = append(items, *item)
				}
			}
		}
	}

	// Search TV shows if type is series or empty
	if filters.Type == "" || filters.Type == "series" {
		shows, err := t.tmdbClient.SearchTVShows(filters.Query, page)
		if err != nil {
			log.Warnf("TMDBDiscoverySource: Failed to search TV shows: %v", err)
		} else {
			for _, show := range shows {
				item := t.convertShowToDiscoveryItem(show)
				if item != nil {
					items = append(items, *item)
				}
			}
		}
	}

	// Apply client-side filtering if filters are provided
	// Note: TMDB search API doesn't support server-side filtering, so we filter client-side
	if filters.Years != "" || filters.Genres != "" || filters.Languages != "" || filters.Ratings != "" {
		items = t.applyFilters(items, filters)
	}

	return items, nil
}

// applyFilters applies client-side filtering to TMDB search results
func (t *TMDBDiscoverySource) applyFilters(items []DiscoveryItem, filters SearchFilters) []DiscoveryItem {
	filtered := make([]DiscoveryItem, 0, len(items))
	
	for _, item := range items {
		// Filter by years
		if filters.Years != "" {
			if !t.matchesYearFilter(item.Year, filters.Years) {
				continue
			}
		}
		
		// Filter by languages
		if filters.Languages != "" {
			if !t.matchesLanguageFilter(item.Language, item.Languages, filters.Languages) {
				continue
			}
		}
		
		// Filter by ratings
		if filters.Ratings != "" {
			if !t.matchesRatingFilter(item.Rating, filters.Ratings) {
				continue
			}
		}
		
		// Note: Genre filtering for TMDB would require genre ID to name mapping
		// which is more complex, so we skip it for now
		
		filtered = append(filtered, item)
	}
	
	return filtered
}

// Helper methods for filtering (similar to unified service)
func (t *TMDBDiscoverySource) matchesYearFilter(year int, yearFilter string) bool {
	if year == 0 {
		return false
	}
	parts := strings.Split(yearFilter, "-")
	if len(parts) == 1 {
		if filterYear, err := strconv.Atoi(strings.TrimSpace(parts[0])); err == nil {
			return year == filterYear
		}
	} else if len(parts) == 2 {
		startYear, err1 := strconv.Atoi(strings.TrimSpace(parts[0]))
		endYearStr := strings.TrimSpace(parts[1])
		if err1 == nil {
			if endYearStr == "" {
				return year >= startYear
			} else if endYear, err2 := strconv.Atoi(endYearStr); err2 == nil {
				return year >= startYear && year <= endYear
			}
		}
	}
	return true
}

func (t *TMDBDiscoverySource) matchesLanguageFilter(itemLang string, itemLangs []string, langFilter string) bool {
	filterLangs := strings.Split(langFilter, ",")
	filterLangsMap := make(map[string]bool)
	for _, fl := range filterLangs {
		filterLangsMap[strings.ToLower(strings.TrimSpace(fl))] = true
	}
	if itemLang != "" && filterLangsMap[strings.ToLower(itemLang)] {
		return true
	}
	for _, lang := range itemLangs {
		if filterLangsMap[strings.ToLower(lang)] {
			return true
		}
	}
	return false
}

func (t *TMDBDiscoverySource) matchesRatingFilter(rating float64, ratingFilter string) bool {
	if rating == 0 {
		return false
	}
	parts := strings.Split(ratingFilter, "-")
	if len(parts) == 1 {
		if filterRating, err := strconv.ParseFloat(strings.TrimSpace(parts[0]), 64); err == nil {
			if filterRating > 10 {
				filterRating = filterRating / 10.0
			}
			return rating >= filterRating
		}
	} else if len(parts) == 2 {
		startRating, err1 := strconv.ParseFloat(strings.TrimSpace(parts[0]), 64)
		endRating, err2 := strconv.ParseFloat(strings.TrimSpace(parts[1]), 64)
		if err1 == nil && err2 == nil {
			if startRating > 10 {
				startRating = startRating / 10.0
			}
			if endRating > 10 {
				endRating = endRating / 10.0
			}
			return rating >= startRating && rating <= endRating
		}
	}
	return true
}

// GetPopular returns popular items of the specified type
func (t *TMDBDiscoverySource) GetPopular(ctx context.Context, contentType string, limit int) ([]DiscoveryItem, error) {
	if !t.IsConfigured() {
		return nil, fmt.Errorf("tmdb not configured")
	}

	var items []DiscoveryItem
	pagesNeeded := (limit + 19) / 20 // TMDB returns 20 items per page

	if contentType == "movie" || contentType == "" {
		for page := 1; page <= pagesNeeded && len(items) < limit; page++ {
			movies, err := t.tmdbCache.GetPopularMovies(page)
			if err != nil {
				log.Warnf("TMDBDiscoverySource: Failed to get popular movies page %d: %v", page, err)
				continue
			}
			for _, movie := range movies {
				if len(items) >= limit {
					break
				}
				item := t.convertMovieToDiscoveryItem(movie)
				if item != nil {
					items = append(items, *item)
				}
			}
		}
	}

	if contentType == "series" || contentType == "" {
		for page := 1; page <= pagesNeeded && len(items) < limit; page++ {
			shows, err := t.tmdbCache.GetPopularTVShows(page)
			if err != nil {
				log.Warnf("TMDBDiscoverySource: Failed to get popular shows page %d: %v", page, err)
				continue
			}
			for _, show := range shows {
				if len(items) >= limit {
					break
				}
				item := t.convertShowToDiscoveryItem(show)
				if item != nil {
					items = append(items, *item)
				}
			}
		}
	}

	return items[:min(len(items), limit)], nil
}

// GetTrending returns trending items of the specified type
// TMDB has a trending endpoint at /trending/movie/day and /trending/tv/day
func (t *TMDBDiscoverySource) GetTrending(ctx context.Context, contentType string, limit int) ([]DiscoveryItem, error) {
	if !t.IsConfigured() {
		return nil, fmt.Errorf("tmdb not configured")
	}

	var items []DiscoveryItem
	pagesNeeded := (limit + 19) / 20 // TMDB returns 20 items per page

	if contentType == "movie" || contentType == "" {
		for page := 1; page <= pagesNeeded && len(items) < limit; page++ {
			movies, err := t.tmdbClient.GetTrendingMovies(page)
			if err != nil {
				log.Warnf("TMDBDiscoverySource: Failed to get trending movies page %d: %v", page, err)
				continue
			}
			for _, movie := range movies {
				if len(items) >= limit {
					break
				}
				item := t.convertMovieToDiscoveryItem(movie)
				if item != nil {
					items = append(items, *item)
				}
			}
		}
	}

	if contentType == "series" || contentType == "" {
		for page := 1; page <= pagesNeeded && len(items) < limit; page++ {
			shows, err := t.tmdbClient.GetTrendingTVShows(page)
			if err != nil {
				log.Warnf("TMDBDiscoverySource: Failed to get trending shows page %d: %v", page, err)
				continue
			}
			for _, show := range shows {
				if len(items) >= limit {
					break
				}
				item := t.convertShowToDiscoveryItem(show)
				if item != nil {
					items = append(items, *item)
				}
			}
		}
	}

	return items[:min(len(items), limit)], nil
}

// GetAnticipated returns anticipated items (if supported)
// TMDB uses "upcoming" for movies
func (t *TMDBDiscoverySource) GetAnticipated(ctx context.Context, contentType string, limit int) ([]DiscoveryItem, error) {
	if !t.IsConfigured() {
		return nil, fmt.Errorf("tmdb not configured")
	}

	var items []DiscoveryItem
	pagesNeeded := (limit + 19) / 20 // TMDB returns 20 items per page

	if contentType == "movie" || contentType == "" {
		for page := 1; page <= pagesNeeded && len(items) < limit; page++ {
			movies, err := t.tmdbCache.GetUpcomingMovies(page)
			if err != nil {
				log.Warnf("TMDBDiscoverySource: Failed to get upcoming movies page %d: %v", page, err)
				continue
			}
			for _, movie := range movies {
				if len(items) >= limit {
					break
				}
				item := t.convertMovieToDiscoveryItem(movie)
				if item != nil {
					items = append(items, *item)
				}
			}
		}
	}

	// For series, use "on the air" as an anticipated equivalent
	if contentType == "series" || contentType == "" {
		for page := 1; page <= pagesNeeded && len(items) < limit; page++ {
			shows, err := t.tmdbCache.GetOnTheAirTVShows(page)
			if err != nil {
				log.Warnf("TMDBDiscoverySource: Failed to get on the air shows page %d: %v", page, err)
				continue
			}
			for _, show := range shows {
				if len(items) >= limit {
					break
				}
				item := t.convertShowToDiscoveryItem(show)
				if item != nil {
					items = append(items, *item)
				}
			}
		}
	}

	if len(items) == 0 {
		return []DiscoveryItem{}, nil
	}
	return items[:min(len(items), limit)], nil
}

// GetTopRated returns top rated items
func (t *TMDBDiscoverySource) GetTopRated(ctx context.Context, contentType string, limit int) ([]DiscoveryItem, error) {
	if !t.IsConfigured() {
		return nil, fmt.Errorf("tmdb not configured")
	}

	var items []DiscoveryItem
	pagesNeeded := (limit + 19) / 20 // TMDB returns 20 items per page

	if contentType == "movie" || contentType == "" {
		for page := 1; page <= pagesNeeded && len(items) < limit; page++ {
			movies, err := t.tmdbCache.GetTopRatedMovies(page)
			if err != nil {
				log.Warnf("TMDBDiscoverySource: Failed to get top rated movies page %d: %v", page, err)
				continue
			}
			for _, movie := range movies {
				if len(items) >= limit {
					break
				}
				item := t.convertMovieToDiscoveryItem(movie)
				if item != nil {
					items = append(items, *item)
				}
			}
		}
	}

	if contentType == "series" || contentType == "" {
		for page := 1; page <= pagesNeeded && len(items) < limit; page++ {
			shows, err := t.tmdbCache.GetTopRatedTVShows(page)
			if err != nil {
				log.Warnf("TMDBDiscoverySource: Failed to get top rated shows page %d: %v", page, err)
				continue
			}
			for _, show := range shows {
				if len(items) >= limit {
					break
				}
				item := t.convertShowToDiscoveryItem(show)
				if item != nil {
					items = append(items, *item)
				}
			}
		}
	}

	return items[:min(len(items), limit)], nil
}

// Helper methods to convert TMDB types to DiscoveryItem

func (t *TMDBDiscoverySource) convertMovieToDiscoveryItem(movie tmdb.TMDBMovie) *DiscoveryItem {
	// Map TMDB genre IDs to genre names
	genres := t.mapGenreIDsToNames(movie.GenreIDs)
	
	item := &DiscoveryItem{
		Type:        "movie",
		Title:       movie.Title,
		Overview:    movie.Overview,
		Language:    movie.OriginalLanguage,
		Genres:      genres,
		Rating:      movie.VoteAverage,
		TMDBID:      movie.ID,
		Source:      "tmdb",
		SourceID:    strconv.Itoa(movie.ID),
	}
	
	// Populate Languages array from Language field
	if movie.OriginalLanguage != "" {
		item.Languages = []string{movie.OriginalLanguage}
	}

	// Extract year from release date
	if len(movie.ReleaseDate) >= 4 {
		if year, err := strconv.Atoi(movie.ReleaseDate[:4]); err == nil {
			item.Year = year
		}
	}

	// Set poster and fanart URLs
	if movie.PosterPath != "" {
		item.Poster = fmt.Sprintf("https://image.tmdb.org/t/p/w500%s", movie.PosterPath)
	}
	if movie.BackdropPath != "" {
		item.Fanart = fmt.Sprintf("https://image.tmdb.org/t/p/w1280%s", movie.BackdropPath)
	}

	// Try to get IMDB ID from TMDB external IDs first (faster, no API call needed if cached)
	// Only use Cinemeta as fallback if TMDB doesn't have it
	if item.IMDBID == "" && t.tmdbClient != nil {
		if externalIDs, err := t.tmdbClient.GetMovieExternalIDs(movie.ID); err == nil && externalIDs != nil && externalIDs.IMDBID != "" {
			item.IMDBID = externalIDs.IMDBID
		}
	}

	// Fallback to Cinemeta only if TMDB didn't have IMDB ID (avoid unnecessary API calls)
	// Note: Cinemeta lookups are expensive, so we skip them during discovery to avoid rate limits
	// IMDB ID lookup can be done later when item details are needed
	if item.IMDBID == "" && t.cinemetaClient != nil {
		// Skip Cinemeta lookup during discovery to avoid excessive API calls
		// IMDB ID can be fetched later when viewing item details
		log.Debugf("TMDBDiscoverySource: Skipping Cinemeta lookup for TMDB movie %d to avoid rate limits", movie.ID)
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

func (t *TMDBDiscoverySource) convertShowToDiscoveryItem(show tmdb.TMDBTVShow) *DiscoveryItem {
	// Map TMDB genre IDs to genre names
	genres := t.mapGenreIDsToNames(show.GenreIDs)
	
	item := &DiscoveryItem{
		Type:        "series",
		Title:       show.Name,
		Overview:    show.Overview,
		Language:    show.OriginalLanguage,
		Genres:      genres,
		Rating:      show.VoteAverage,
		TMDBID:      show.ID,
		Source:      "tmdb",
		SourceID:    strconv.Itoa(show.ID),
	}
	
	// Populate Languages array from Language field
	if show.OriginalLanguage != "" {
		item.Languages = []string{show.OriginalLanguage}
	}

	// Extract year from first air date
	if len(show.FirstAirDate) >= 4 {
		if year, err := strconv.Atoi(show.FirstAirDate[:4]); err == nil {
			item.Year = year
		}
		item.FirstAired = show.FirstAirDate
	}

	// Set poster and fanart URLs
	if show.PosterPath != "" {
		item.Poster = fmt.Sprintf("https://image.tmdb.org/t/p/w500%s", show.PosterPath)
	}
	if show.BackdropPath != "" {
		item.Fanart = fmt.Sprintf("https://image.tmdb.org/t/p/w1280%s", show.BackdropPath)
	}

	// Try to get IMDB ID from TMDB external IDs first (faster, no API call needed if cached)
	// Only use Cinemeta as fallback if TMDB doesn't have it
	if item.IMDBID == "" && t.tmdbClient != nil {
		if externalIDs, err := t.tmdbClient.GetTVExternalIDs(show.ID); err == nil && externalIDs != nil && externalIDs.IMDBID != "" {
			item.IMDBID = externalIDs.IMDBID
		}
	}

	// Fallback to Cinemeta only if TMDB didn't have IMDB ID (avoid unnecessary API calls)
	// Note: Cinemeta lookups are expensive, so we skip them during discovery to avoid rate limits
	// IMDB ID lookup can be done later when item details are needed
	if item.IMDBID == "" && t.cinemetaClient != nil {
		// Skip Cinemeta lookup during discovery to avoid excessive API calls
		// IMDB ID can be fetched later when viewing item details
		log.Debugf("TMDBDiscoverySource: Skipping Cinemeta lookup for TMDB show %d to avoid rate limits", show.ID)
	}

	// Enrichment with Trakt metadata will be done in unified discovery service
	// after collecting all items to avoid per-item API calls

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

// mapGenreIDsToNames maps TMDB genre IDs to genre names
// TMDB uses numeric IDs for genres, we need to convert them to names
func (t *TMDBDiscoverySource) mapGenreIDsToNames(genreIDs []int) []string {
	if len(genreIDs) == 0 {
		return []string{}
	}

	// TMDB TV genre ID to name mapping
	// Source: https://developers.themoviedb.org/3/genres/get-tv-list
	tvGenreMap := map[int]string{
		10759: "action",
		16:    "animation",
		35:    "comedy",
		80:    "crime",
		99:    "documentary",
		18:    "drama",
		10751: "family",
		10762: "kids",
		9648:  "mystery",
		10763: "news",
		10764: "reality",
		10765: "science-fiction",
		10766: "soap",
		10767: "talk",
		10768: "war",
		37:    "western",
		10770: "tv-movie",
	}

	// TMDB Movie genre ID to name mapping (also used for some TV genres)
	// Source: https://developers.themoviedb.org/3/genres/get-movie-list
	movieGenreMap := map[int]string{
		28:    "action",
		12:    "adventure",
		16:    "animation",
		35:    "comedy",
		80:    "crime",
		99:    "documentary",
		18:    "drama",
		10751: "family",
		14:    "fantasy",
		36:    "history",
		27:    "horror",
		10402: "music",
		9648:  "mystery",
		10749: "romance",
		878:   "science-fiction",
		10770: "tv-movie",
		53:    "thriller",
		10752: "war",
		37:    "western",
	}

	// Combine both maps (TV genres take precedence for overlapping IDs)
	genreMap := make(map[int]string)
	for k, v := range movieGenreMap {
		genreMap[k] = v
	}
	for k, v := range tvGenreMap {
		genreMap[k] = v
	}

	genres := make([]string, 0, len(genreIDs))
	for _, id := range genreIDs {
		if name, ok := genreMap[id]; ok {
			genres = append(genres, name)
		}
	}

	return genres
}

// min returns the minimum of two integers
func min(a, b int) int {
	if a < b {
		return a
	}
	return b
}

