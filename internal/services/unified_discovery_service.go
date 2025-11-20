package services

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/coocood/freecache"
	"github.com/gofiber/fiber/v2"
	"gitlab.com/dx616b/streamx/internal/database"
	log "gitlab.com/dx616b/streamx/internal/logging"
	"gitlab.com/dx616b/streamx/internal/utils"
)

const (
	discoveryCacheExpiry = 24 * 60 * 60 // 24 hours in seconds
)

// UnifiedDiscoveryService aggregates results from multiple discovery sources
type UnifiedDiscoveryService struct {
	sources map[string]DiscoverySource
	mu      sync.RWMutex
	database *database.Database // For batch cache checking
	omdbAPIKey string // Optional OMDB API key for fetching IMDB ratings
	omdbKeyInvalid bool // Flag to track if OMDB API key is permanently invalid
	omdbRateLimited bool // Flag to track if OMDB API is temporarily rate limited
	omdbLastRateLimit time.Time // When rate limiting was last detected
	omdbRateLimitType string // "daily" or "hourly" to track backoff duration
	cache   *freecache.Cache // Cache for popular/trending/anticipated results
	precacheService *PrecacheService // Optional precache service for caching search results
}

// NewUnifiedDiscoveryService creates a new unified discovery service
func NewUnifiedDiscoveryService() *UnifiedDiscoveryService {
	return &UnifiedDiscoveryService{
		sources: make(map[string]DiscoverySource),
		cache:   freecache.NewCache(50 * 1024 * 1024), // 50MB cache for discovery results
	}
}

// SetDatabase sets the database for batch cache checking
func (uds *UnifiedDiscoveryService) SetDatabase(db *database.Database) {
	uds.mu.Lock()
	defer uds.mu.Unlock()
	uds.database = db
}

// SetPrecacheService sets the precache service for caching search results
func (uds *UnifiedDiscoveryService) SetPrecacheService(ps *PrecacheService) {
	uds.mu.Lock()
	defer uds.mu.Unlock()
	uds.precacheService = ps
}

// SetOMDBAPIKey sets the OMDB API key for fetching IMDB ratings
func (uds *UnifiedDiscoveryService) SetOMDBAPIKey(apiKey string) {
	uds.mu.Lock()
	defer uds.mu.Unlock()
	uds.omdbAPIKey = apiKey
	uds.omdbKeyInvalid = false // Reset invalid flag when new key is set
	uds.omdbRateLimited = false // Reset rate limit flag when new key is set
	uds.omdbRateLimitType = "" // Reset rate limit type when new key is set
}

// GetOMDBAPIKey returns the OMDB API key
func (uds *UnifiedDiscoveryService) GetOMDBAPIKey() string {
	uds.mu.RLock()
	defer uds.mu.RUnlock()
	return uds.omdbAPIKey
}

// GetOMDBStatus returns the current status of OMDB API access
func (uds *UnifiedDiscoveryService) GetOMDBStatus() map[string]interface{} {
	uds.mu.RLock()
	defer uds.mu.RUnlock()

	status := map[string]interface{}{
		"has_key":           uds.omdbAPIKey != "",
		"key_invalid":       uds.omdbKeyInvalid,
		"rate_limited":      uds.omdbRateLimited,
		"last_rate_limit":   uds.omdbLastRateLimit,
		"time_since_limit":  time.Since(uds.omdbLastRateLimit),
		"limit_type":        uds.omdbRateLimitType,
	}

	if uds.omdbRateLimited {
		timeSinceLimit := time.Since(uds.omdbLastRateLimit)

		// Use the correct backoff duration based on rate limit type
		var backoffDuration time.Duration
		if uds.omdbRateLimitType == "daily" {
			backoffDuration = 24 * time.Hour
		} else {
			backoffDuration = time.Hour
		}

		if timeSinceLimit < backoffDuration {
			status["retry_in"] = backoffDuration - timeSinceLimit
		} else {
			status["retry_in"] = time.Duration(0)
		}
		status["backoff_duration"] = backoffDuration.String()
	}

	return status
}

// ResetOMDBRateLimit manually resets the rate limit flag (for testing/admin purposes)
func (uds *UnifiedDiscoveryService) ResetOMDBRateLimit() {
	uds.mu.Lock()
	defer uds.mu.Unlock()
	uds.omdbRateLimited = false
	log.Infof("UnifiedDiscoveryService: OMDB rate limit manually reset")
}

// RegisterSource registers a discovery source
func (uds *UnifiedDiscoveryService) RegisterSource(source DiscoverySource) {
	uds.mu.Lock()
	defer uds.mu.Unlock()
	uds.sources[source.Name()] = source
	log.Infof("UnifiedDiscoveryService: Registered discovery source: %s", source.Name())
}

// GetSource returns a registered source by name
func (uds *UnifiedDiscoveryService) GetSource(name string) DiscoverySource {
	uds.mu.RLock()
	defer uds.mu.RUnlock()
	return uds.sources[name]
}

// GetAvailableSources returns a list of configured source names
func (uds *UnifiedDiscoveryService) GetAvailableSources() []string {
	uds.mu.RLock()
	defer uds.mu.RUnlock()
	
	sources := make([]string, 0, len(uds.sources))
	for name, source := range uds.sources {
		if source.IsConfigured() {
			sources = append(sources, name)
		}
	}
	sort.Strings(sources)
	return sources
}

// Search performs a unified search across multiple sources
func (uds *UnifiedDiscoveryService) Search(ctx context.Context, filters SearchFilters, sourceNames []string) ([]DiscoveryItem, error) {
	uds.mu.RLock()
	sourcesToQuery := uds.selectSources(sourceNames)
	uds.mu.RUnlock()

	if len(sourcesToQuery) == 0 {
		return nil, fmt.Errorf("no configured discovery sources available")
	}

	// Query all sources in parallel
	type result struct {
		items []DiscoveryItem
		err   error
		source string
	}
	resultsChan := make(chan result, len(sourcesToQuery))

	var wg sync.WaitGroup
	for _, source := range sourcesToQuery {
		wg.Add(1)
		go func(s DiscoverySource) {
			defer wg.Done()
			items, err := s.Search(ctx, filters)
			resultsChan <- result{items: items, err: err, source: s.Name()}
		}(source)
	}

	go func() {
		wg.Wait()
		close(resultsChan)
	}()

	// Collect results
	allItems := make([]DiscoveryItem, 0)
	for res := range resultsChan {
		if res.err != nil {
			log.Warnf("UnifiedDiscoveryService: Source %s search failed: %v", res.source, res.err)
			continue
		}
		log.Debugf("UnifiedDiscoveryService: Source %s returned %d items", res.source, len(res.items))
		allItems = append(allItems, res.items...)
	}
	log.Debugf("UnifiedDiscoveryService: Collected %d total items from %d sources", len(allItems), len(sourcesToQuery))

	// Deduplicate by IMDB ID (preferring items with more metadata)
	deduplicated := uds.deduplicateItems(allItems)

	// Enrich items with cross-source metadata (genres, language, rating, etc.) by matching IMDB IDs
	// Do this BEFORE cache checking so items have complete metadata for cache lookup
	uds.enrichItemsWithCrossSourceMetadata(deduplicated)

	// Batch check cache status for all items (more efficient than per-item checks)
	// This must happen after enrichment so TMDB items have IMDB IDs
	uds.batchCheckCacheStatus(deduplicated)

	// Batch fetch IMDB ratings for items that need them
	uds.batchFetchIMDBRatings(deduplicated)

	// Balance sources - interleave items from different sources to ensure fair representation
	balanced := uds.balanceSources(deduplicated, sourcesToQuery)

	// Sort by relevance (items with cache first, then by rating)
	sort.Slice(balanced, func(i, j int) bool {
		// Items with cache come first
		if balanced[i].HasCache != balanced[j].HasCache {
			return balanced[i].HasCache
		}
		// Then by rating (higher is better)
		if balanced[i].Rating != balanced[j].Rating {
			return balanced[i].Rating > balanced[j].Rating
		}
		// Finally by title
		return balanced[i].Title < balanced[j].Title
	})

	// Apply pagination
	start := (filters.Page - 1) * filters.Limit
	end := start + filters.Limit
	if start > len(balanced) {
		return []DiscoveryItem{}, nil
	}
	if end > len(balanced) {
		end = len(balanced)
	}

	return balanced[start:end], nil
}

// GetPopular returns popular items from multiple sources
func (uds *UnifiedDiscoveryService) GetPopular(ctx context.Context, contentType string, limit int, sourceNames []string) ([]DiscoveryItem, error) {
	return uds.GetPopularWithPage(ctx, contentType, limit, 1, sourceNames, nil)
}

// GetPopularWithPage returns popular items with pagination
func (uds *UnifiedDiscoveryService) GetPopularWithPage(ctx context.Context, contentType string, limit int, page int, sourceNames []string, filters *SearchFilters) ([]DiscoveryItem, error) {
	// Only cache if no filters or query are applied (filters/query indicate search, not discovery)
	if filters == nil || (filters.Query == "" && filters.Genres == "" && filters.Years == "" && filters.Languages == "" && filters.Ratings == "") {
		cacheKey := fmt.Sprintf("popular_%s_%d_%d_%s", contentType, limit, page, strings.Join(sourceNames, ","))
		
		// Try cache first
		if cached := uds.getCachedItems(cacheKey); cached != nil {
			log.Debugf("UnifiedDiscovery: Using cached popular %s (page %d)", contentType, page)
			return cached, nil
		}
		
		// Fetch fresh data
		items, err := uds.aggregateListWithPageAndFilters(ctx, contentType, limit, page, sourceNames, filters, func(s DiscoverySource, ctx context.Context, contentType string, limit int) ([]DiscoveryItem, error) {
			return s.GetPopular(ctx, contentType, limit)
		})
		
		if err == nil {
			uds.cacheItems(cacheKey, items)
		}
		
		return items, err
	}
	
	// For filtered results, don't cache (treat as search)
	return uds.aggregateListWithPageAndFilters(ctx, contentType, limit, page, sourceNames, filters, func(s DiscoverySource, ctx context.Context, contentType string, limit int) ([]DiscoveryItem, error) {
		return s.GetPopular(ctx, contentType, limit)
	})
}

// GetTrending returns trending items from multiple sources
func (uds *UnifiedDiscoveryService) GetTrending(ctx context.Context, contentType string, limit int, sourceNames []string) ([]DiscoveryItem, error) {
	return uds.GetTrendingWithPage(ctx, contentType, limit, 1, sourceNames, nil)
}

// GetTrendingWithPage returns trending items with pagination
func (uds *UnifiedDiscoveryService) GetTrendingWithPage(ctx context.Context, contentType string, limit int, page int, sourceNames []string, filters *SearchFilters) ([]DiscoveryItem, error) {
	// Only cache if no filters or query are applied (filters/query indicate search, not discovery)
	if filters == nil || (filters.Query == "" && filters.Genres == "" && filters.Years == "" && filters.Languages == "" && filters.Ratings == "") {
		cacheKey := fmt.Sprintf("trending_%s_%d_%d_%s", contentType, limit, page, strings.Join(sourceNames, ","))
		
		// Try cache first
		if cached := uds.getCachedItems(cacheKey); cached != nil {
			log.Debugf("UnifiedDiscovery: Using cached trending %s (page %d)", contentType, page)
			return cached, nil
		}
		
		// Fetch fresh data
		items, err := uds.aggregateListWithPageAndFilters(ctx, contentType, limit, page, sourceNames, filters, func(s DiscoverySource, ctx context.Context, contentType string, limit int) ([]DiscoveryItem, error) {
			return s.GetTrending(ctx, contentType, limit)
		})
		
		if err == nil {
			uds.cacheItems(cacheKey, items)
		}
		
		return items, err
	}
	
	// For filtered results, don't cache (treat as search)
	return uds.aggregateListWithPageAndFilters(ctx, contentType, limit, page, sourceNames, filters, func(s DiscoverySource, ctx context.Context, contentType string, limit int) ([]DiscoveryItem, error) {
		return s.GetTrending(ctx, contentType, limit)
	})
}

// GetAnticipated returns anticipated items from multiple sources
func (uds *UnifiedDiscoveryService) GetAnticipated(ctx context.Context, contentType string, limit int, sourceNames []string) ([]DiscoveryItem, error) {
	return uds.GetAnticipatedWithPage(ctx, contentType, limit, 1, sourceNames, nil)
}

// GetAnticipatedWithPage returns anticipated items with pagination
func (uds *UnifiedDiscoveryService) GetAnticipatedWithPage(ctx context.Context, contentType string, limit int, page int, sourceNames []string, filters *SearchFilters) ([]DiscoveryItem, error) {
	// Only cache if no filters or query are applied (filters/query indicate search, not discovery)
	if filters == nil || (filters.Query == "" && filters.Genres == "" && filters.Years == "" && filters.Languages == "" && filters.Ratings == "") {
		cacheKey := fmt.Sprintf("anticipated_%s_%d_%d_%s", contentType, limit, page, strings.Join(sourceNames, ","))
		
		// Try cache first
		if cached := uds.getCachedItems(cacheKey); cached != nil {
			log.Debugf("UnifiedDiscovery: Using cached anticipated %s (page %d)", contentType, page)
			return cached, nil
		}
		
		// Fetch fresh data
		items, err := uds.aggregateListWithPageAndFilters(ctx, contentType, limit, page, sourceNames, filters, func(s DiscoverySource, ctx context.Context, contentType string, limit int) ([]DiscoveryItem, error) {
			return s.GetAnticipated(ctx, contentType, limit)
		})
		
		if err == nil {
			uds.cacheItems(cacheKey, items)
		}
		
		return items, err
	}
	
	// For filtered results, don't cache (treat as search)
	return uds.aggregateListWithPageAndFilters(ctx, contentType, limit, page, sourceNames, filters, func(s DiscoverySource, ctx context.Context, contentType string, limit int) ([]DiscoveryItem, error) {
		return s.GetAnticipated(ctx, contentType, limit)
	})
}

// GetTopRated returns top rated items from multiple sources
func (uds *UnifiedDiscoveryService) GetTopRated(ctx context.Context, contentType string, limit int, sourceNames []string) ([]DiscoveryItem, error) {
	return uds.aggregateList(ctx, contentType, limit, sourceNames, func(s DiscoverySource, ctx context.Context, contentType string, limit int) ([]DiscoveryItem, error) {
		return s.GetTopRated(ctx, contentType, limit)
	})
}

// aggregateList is a helper to aggregate list results from multiple sources
type listFunc func(DiscoverySource, context.Context, string, int) ([]DiscoveryItem, error)

func (uds *UnifiedDiscoveryService) aggregateList(ctx context.Context, contentType string, limit int, sourceNames []string, fn listFunc) ([]DiscoveryItem, error) {
	return uds.aggregateListWithPage(ctx, contentType, limit, 1, sourceNames, fn)
}

// aggregateListWithPage aggregates list results with pagination support
// For pagination, we fetch enough items to cover the requested page
func (uds *UnifiedDiscoveryService) aggregateListWithPage(ctx context.Context, contentType string, limit int, page int, sourceNames []string, fn listFunc) ([]DiscoveryItem, error) {
	return uds.aggregateListWithPageAndFilters(ctx, contentType, limit, page, sourceNames, nil, fn)
}

// aggregateListWithPageAndFilters aggregates list results with pagination and filtering support
// Filters are applied BEFORE pagination to ensure correct pagination of filtered results
func (uds *UnifiedDiscoveryService) aggregateListWithPageAndFilters(ctx context.Context, contentType string, limit int, page int, sourceNames []string, filters *SearchFilters, fn listFunc) ([]DiscoveryItem, error) {
	uds.mu.RLock()
	sourcesToQuery := uds.selectSources(sourceNames)
	uds.mu.RUnlock()

	if len(sourcesToQuery) == 0 {
		return nil, fmt.Errorf("no configured discovery sources available")
	}

	// For pagination with filters, we need to fetch more items to account for filtering
	// Calculate how many items we need to fetch
	fetchLimit := limit * page
	if filters != nil && (filters.Query != "" || filters.Years != "" || filters.Genres != "" || filters.Languages != "" || filters.Ratings != "") {
		// If filters are present, fetch more items to account for items that will be filtered out
		fetchLimit = limit * page * 3 // Fetch 3x to account for filtering
	}
	if fetchLimit > 500 {
		fetchLimit = 500 // Cap at 500 to avoid excessive API calls
	}

	// Query all sources in parallel
	type result struct {
		items []DiscoveryItem
		err   error
	}
	resultsChan := make(chan result, len(sourcesToQuery))

	var wg sync.WaitGroup
	for _, source := range sourcesToQuery {
		wg.Add(1)
		go func(s DiscoverySource) {
			defer wg.Done()
			items, err := fn(s, ctx, contentType, fetchLimit)
			resultsChan <- result{items: items, err: err}
		}(source)
	}

	go func() {
		wg.Wait()
		close(resultsChan)
	}()

	// Collect results
	allItems := make([]DiscoveryItem, 0)
	successfulSources := 0
	failedSources := 0
	for res := range resultsChan {
		if res.err != nil {
			failedSources++
			log.Debugf("UnifiedDiscoveryService: Source aggregation failed: %v", res.err)
			continue
		}
		successfulSources++
		log.Debugf("UnifiedDiscoveryService: Source returned %d items for %s", len(res.items), contentType)
		allItems = append(allItems, res.items...)
	}
	
	// Only log warning if ALL sources failed
	if successfulSources == 0 && failedSources > 0 {
		log.Warnf("UnifiedDiscoveryService: All sources failed for %s", contentType)
	}
	log.Debugf("UnifiedDiscoveryService: Collected %d total items from %d sources for %s", len(allItems), len(sourcesToQuery), contentType)

	// Enrich items with cross-source metadata (genres, language, rating, etc.) by matching IMDB IDs
	uds.enrichItemsWithCrossSourceMetadata(allItems)

	// Deduplicate by IMDB ID
	deduplicated := uds.deduplicateItems(allItems)

	// Batch check cache status for all items (more efficient than per-item checks)
	uds.batchCheckCacheStatus(deduplicated)

	// Batch fetch IMDB ratings for items that need them
	uds.batchFetchIMDBRatings(deduplicated)

	// Balance sources - interleave items from different sources to ensure fair representation
	balanced := uds.balanceSources(deduplicated, sourcesToQuery)

	// Apply filters BEFORE pagination (if filters are provided)
	filtered := balanced
	if filters != nil && (filters.Query != "" || filters.Years != "" || filters.Genres != "" || filters.Languages != "" || filters.Ratings != "") {
		filtered = uds.applyFilters(balanced, *filters)
	}

	// Sort by relevance (items with cache first, then by rating)
	sort.Slice(filtered, func(i, j int) bool {
		// Items with cache come first
		if filtered[i].HasCache != filtered[j].HasCache {
			return filtered[i].HasCache
		}
		// Then by rating (higher is better)
		if filtered[i].Rating != filtered[j].Rating {
			return filtered[i].Rating > filtered[j].Rating
		}
		// Finally by title
		return filtered[i].Title < filtered[j].Title
	})

	// Apply pagination AFTER filtering
	start := (page - 1) * limit
	end := start + limit
	if start > len(filtered) {
		return []DiscoveryItem{}, nil
	}
	if end > len(filtered) {
		end = len(filtered)
	}

	return filtered[start:end], nil
}

// selectSources selects which sources to query based on sourceNames
// If sourceNames is empty, uses all configured sources
func (uds *UnifiedDiscoveryService) selectSources(sourceNames []string) []DiscoverySource {
	if len(sourceNames) == 0 {
		// Use all configured sources
		sources := make([]DiscoverySource, 0, len(uds.sources))
		for _, source := range uds.sources {
			if source.IsConfigured() {
				sources = append(sources, source)
			}
		}
		return sources
	}

	// Use specified sources
	sources := make([]DiscoverySource, 0, len(sourceNames))
	for _, name := range sourceNames {
		if source, ok := uds.sources[strings.ToLower(name)]; ok && source.IsConfigured() {
			sources = append(sources, source)
		}
	}
	return sources
}

// deduplicateItems removes duplicate items based on IMDB ID
// When duplicates are found, keeps the item with more complete metadata
func (uds *UnifiedDiscoveryService) deduplicateItems(items []DiscoveryItem) []DiscoveryItem {
	seen := make(map[string]*DiscoveryItem)

	for i := range items {
		item := &items[i]
		key := item.IMDBID
		if key == "" {
			// If no IMDB ID, use TMDB ID or source-specific ID
			if item.TMDBID != 0 {
				key = fmt.Sprintf("tmdb:%d", item.TMDBID)
			} else {
				key = fmt.Sprintf("%s:%s", item.Source, item.SourceID)
			}
		}

		if existing, exists := seen[key]; exists {
			// Keep the item with more complete metadata
			if uds.itemCompleteness(item) > uds.itemCompleteness(existing) {
				seen[key] = item
			}
		} else {
			seen[key] = item
		}
	}

	// Convert map back to slice
	result := make([]DiscoveryItem, 0, len(seen))
	for _, item := range seen {
		result = append(result, *item)
	}

	return result
}

// itemCompleteness returns a score indicating how complete an item's metadata is
func (uds *UnifiedDiscoveryService) itemCompleteness(item *DiscoveryItem) int {
	score := 0
	if item.IMDBID != "" {
		score += 10
	}
	if item.Overview != "" {
		score += 5
	}
	if item.Poster != "" {
		score += 3
	}
	if item.Fanart != "" {
		score += 2
	}
	if len(item.Genres) > 0 {
		score += 2
	}
	if item.Rating > 0 {
		score += 1
	}
	return score
}

// applyFilters applies client-side filtering to items based on filter criteria
func (uds *UnifiedDiscoveryService) applyFilters(items []DiscoveryItem, filters SearchFilters) []DiscoveryItem {
	filtered := make([]DiscoveryItem, 0, len(items))
	
	for _, item := range items {
		// Filter by query/title (case-insensitive substring match)
		if filters.Query != "" {
			queryLower := strings.ToLower(strings.TrimSpace(filters.Query))
			titleLower := strings.ToLower(item.Title)
			if !strings.Contains(titleLower, queryLower) {
				continue
			}
		}
		
		// Filter by years
		if filters.Years != "" {
			if !uds.matchesYearFilter(item.Year, filters.Years) {
				continue
			}
		}
		
		// Filter by genres
		if filters.Genres != "" {
			// Only apply genre filter if item has genres
			// Items without genres should be filtered out when a genre filter is specified
			if len(item.Genres) == 0 {
				// Item has no genres but filter is specified - filter it out
				continue
			}
			// Item has genres - check if it matches the filter
			if !uds.matchesGenreFilter(item.Genres, filters.Genres) {
				continue
			}
		}
		
		// Filter by languages
		if filters.Languages != "" {
			if !uds.matchesLanguageFilter(item.Language, item.Languages, filters.Languages) {
				continue
			}
		}
		
		// Filter by ratings
		if filters.Ratings != "" {
			// Only apply rating filter if item has a valid rating (> 0)
			// Items with no rating (0) should be filtered out when a rating filter is specified
			if item.Rating == 0 {
				// Item has no rating but filter is specified - filter it out
				continue
			}
			// Item has rating - check if it matches the filter
			if !uds.matchesRatingFilter(item.Rating, filters.Ratings) {
				continue
			}
		}
		
		filtered = append(filtered, item)
	}
	
	return filtered
}

// matchesYearFilter checks if item year matches the year filter
func (uds *UnifiedDiscoveryService) matchesYearFilter(year int, yearFilter string) bool {
	if year == 0 {
		// If item has no year, don't filter it out (be lenient)
		return true
	}
	
	// Support formats: "2020", "2020-2023", "2020-"
	parts := strings.Split(yearFilter, "-")
	if len(parts) == 1 {
		// Single year
		if filterYear, err := strconv.Atoi(strings.TrimSpace(parts[0])); err == nil {
			return year == filterYear
		}
	} else if len(parts) == 2 {
		// Year range
		startYear, err1 := strconv.Atoi(strings.TrimSpace(parts[0]))
		endYearStr := strings.TrimSpace(parts[1])
		
		if err1 == nil {
			if endYearStr == "" {
				// Open-ended range: "2020-"
				return year >= startYear
			} else if endYear, err2 := strconv.Atoi(endYearStr); err2 == nil {
				// Closed range: "2020-2023"
				return year >= startYear && year <= endYear
			}
		}
	}
	
	return true // If filter is invalid, don't filter out
}

// matchesGenreFilter checks if item genres match the genre filter
func (uds *UnifiedDiscoveryService) matchesGenreFilter(itemGenres []string, genreFilter string) bool {
	if len(itemGenres) == 0 {
		return false
	}
	
	// Split filter genres (comma-separated)
	filterGenres := strings.Split(genreFilter, ",")
	itemGenresLower := make(map[string]bool)
	for _, g := range itemGenres {
		itemGenresLower[strings.ToLower(strings.TrimSpace(g))] = true
	}
	
	// Check if any filter genre matches any item genre
	for _, fg := range filterGenres {
		fgLower := strings.ToLower(strings.TrimSpace(fg))
		if itemGenresLower[fgLower] {
			return true
		}
	}
	
	return false
}

// matchesLanguageFilter checks if item language matches the language filter
func (uds *UnifiedDiscoveryService) matchesLanguageFilter(itemLang string, itemLangs []string, langFilter string) bool {
	if itemLang == "" && len(itemLangs) == 0 {
		// If item has no language info, don't filter it out (be lenient)
		return true
	}
	
	filterLangs := strings.Split(langFilter, ",")
	filterLangsMap := make(map[string]bool)
	for _, fl := range filterLangs {
		filterLangsMap[strings.ToLower(strings.TrimSpace(fl))] = true
	}
	
	// Check primary language
	if itemLang != "" && filterLangsMap[strings.ToLower(itemLang)] {
		return true
	}
	
	// Check additional languages
	for _, lang := range itemLangs {
		if filterLangsMap[strings.ToLower(lang)] {
			return true
		}
	}
	
	return false
}

// matchesRatingFilter checks if item rating matches the rating filter
func (uds *UnifiedDiscoveryService) matchesRatingFilter(rating float64, ratingFilter string) bool {
	if rating == 0 {
		// If item has no rating, don't filter it out (be lenient)
		return true
	}
	
	// Support formats: "7.0", "7.0-10.0", "70" (percentage), "70-100"
	parts := strings.Split(ratingFilter, "-")
	if len(parts) == 1 {
		// Single rating
		if filterRating, err := strconv.ParseFloat(strings.TrimSpace(parts[0]), 64); err == nil {
			// If filter is > 10, assume it's a percentage (0-100), convert to 0-10 scale
			if filterRating > 10 {
				filterRating = filterRating / 10.0
			}
			return rating >= filterRating
		}
	} else if len(parts) == 2 {
		// Rating range
		startRating, err1 := strconv.ParseFloat(strings.TrimSpace(parts[0]), 64)
		endRating, err2 := strconv.ParseFloat(strings.TrimSpace(parts[1]), 64)
		
		if err1 == nil && err2 == nil {
			// If values are > 10, assume percentage scale, convert to 0-10
			if startRating > 10 {
				startRating = startRating / 10.0
			}
			if endRating > 10 {
				endRating = endRating / 10.0
			}
			return rating >= startRating && rating <= endRating
		}
	}
	
	return true // If filter is invalid, don't filter out
}

// balanceSources interleaves items from different sources to ensure fair representation
// This prevents one source from dominating the results
func (uds *UnifiedDiscoveryService) balanceSources(items []DiscoveryItem, sources []DiscoverySource) []DiscoveryItem {
	if len(sources) <= 1 || len(items) == 0 {
		return items // No balancing needed if only one source or no items
	}

	// Group items by source
	sourceGroups := make(map[string][]DiscoveryItem)
	for _, item := range items {
		sourceGroups[item.Source] = append(sourceGroups[item.Source], item)
	}

	// If only one source has items, return as-is
	if len(sourceGroups) <= 1 {
		return items
	}

	// Create iterators for each source
	iterators := make(map[string]int)
	for source := range sourceGroups {
		iterators[source] = 0
	}

	// Interleave items from different sources
	balanced := make([]DiscoveryItem, 0, len(items))
	maxLen := 0
	for _, group := range sourceGroups {
		if len(group) > maxLen {
			maxLen = len(group)
		}
	}

	// Round-robin through sources, taking one item from each source per round
	for i := 0; i < maxLen; i++ {
		// Iterate through sources in a consistent order
		sourceNames := make([]string, 0, len(sourceGroups))
		for source := range sourceGroups {
			sourceNames = append(sourceNames, source)
		}
		sort.Strings(sourceNames) // Consistent ordering

		for _, sourceName := range sourceNames {
			if iterators[sourceName] < len(sourceGroups[sourceName]) {
				balanced = append(balanced, sourceGroups[sourceName][iterators[sourceName]])
				iterators[sourceName]++
			}
		}
	}

	return balanced
}

// enrichItemsWithCrossSourceMetadata enriches items with metadata from other sources by matching IMDB IDs
// This populates missing fields like genres, language, rating, etc. from complementary sources
func (uds *UnifiedDiscoveryService) enrichItemsWithCrossSourceMetadata(items []DiscoveryItem) {
	// Build maps of IMDB ID -> items from different sources
	traktItemsByIMDB := make(map[string]*DiscoveryItem)
	tmdbItemsByIMDB := make(map[string]*DiscoveryItem)

	// First pass: collect items by source and IMDB ID
	for i := range items {
		if items[i].IMDBID != "" {
			switch items[i].Source {
			case "trakt":
				traktItemsByIMDB[items[i].IMDBID] = &items[i]
			case "tmdb":
				tmdbItemsByIMDB[items[i].IMDBID] = &items[i]
			}
		}
	}

	// Second pass: enrich TMDB items with Trakt metadata
	for i := range items {
		if items[i].Source == "tmdb" && items[i].IMDBID != "" {
			if traktItem, found := traktItemsByIMDB[items[i].IMDBID]; found {
				// Enrich missing fields from Trakt item
				if len(items[i].Genres) == 0 && len(traktItem.Genres) > 0 {
					items[i].Genres = traktItem.Genres
				}
				if items[i].Language == "" && traktItem.Language != "" {
					items[i].Language = traktItem.Language
				}
				// Enrich rating if TMDB rating is missing or very low (likely unrated)
				// Use Trakt rating if it's available and TMDB rating is 0 or very low (< 1.0)
				if (items[i].Rating == 0 || items[i].Rating < 1.0) && traktItem.Rating > 0 {
					items[i].Rating = traktItem.Rating
				}
				if items[i].Year == 0 && traktItem.Year > 0 {
					items[i].Year = traktItem.Year
				}
				if items[i].Runtime == 0 && traktItem.Runtime > 0 {
					items[i].Runtime = traktItem.Runtime
				}
				if len(items[i].Languages) == 0 && len(traktItem.Languages) > 0 {
					items[i].Languages = traktItem.Languages
				}
			}
			// Ensure cache key is set with normalized IMDB ID
			if items[i].CacheKey == "" {
				if normalizedID, err := utils.NormalizeIMDBID(items[i].IMDBID); err == nil && normalizedID != "" {
					if items[i].Type == "series" {
						items[i].CacheKey = fmt.Sprintf("series_%s", normalizedID)
					} else {
						items[i].CacheKey = fmt.Sprintf("movie_%s", normalizedID)
					}
				}
			}
		}
	}

	// Third pass: enrich Trakt items with TMDB metadata (especially ratings)
	for i := range items {
		if items[i].Source == "trakt" && items[i].IMDBID != "" {
			if tmdbItem, found := tmdbItemsByIMDB[items[i].IMDBID]; found {
				// Enrich missing fields from TMDB item
				if len(items[i].Genres) == 0 && len(tmdbItem.Genres) > 0 {
					items[i].Genres = tmdbItem.Genres
				}
				if items[i].Language == "" && tmdbItem.Language != "" {
					items[i].Language = tmdbItem.Language
				}
				// Enrich rating from TMDB (IMDb-style rating)
				if items[i].Rating == 0 && tmdbItem.Rating > 0 {
					items[i].Rating = tmdbItem.Rating
				}
				if items[i].Year == 0 && tmdbItem.Year > 0 {
					items[i].Year = tmdbItem.Year
				}
				if items[i].Runtime == 0 && tmdbItem.Runtime > 0 {
					items[i].Runtime = tmdbItem.Runtime
				}
				if len(items[i].Languages) == 0 && len(tmdbItem.Languages) > 0 {
					items[i].Languages = tmdbItem.Languages
				}
				// Copy TMDB ID if not set
				if items[i].TMDBID == 0 && tmdbItem.TMDBID != 0 {
					items[i].TMDBID = tmdbItem.TMDBID
				}
			}
			// Ensure cache key is set with normalized IMDB ID
			if items[i].CacheKey == "" {
				if normalizedID, err := utils.NormalizeIMDBID(items[i].IMDBID); err == nil && normalizedID != "" {
					if items[i].Type == "series" {
						items[i].CacheKey = fmt.Sprintf("series_%s", normalizedID)
					} else {
						items[i].CacheKey = fmt.Sprintf("movie_%s", normalizedID)
					}
				}
			}
		}
	}
}

// batchCheckCacheStatus efficiently checks cache status for multiple items in batch
func (uds *UnifiedDiscoveryService) batchCheckCacheStatus(items []DiscoveryItem) {
	if uds.database == nil || len(items) == 0 {
		return
	}

	// Collect all cache keys that need checking
	cacheKeys := make([]string, 0, len(items))
	keyToIndex := make(map[string][]int) // Map cache key to item indices
	
	for i := range items {
		if items[i].CacheKey != "" {
			cacheKeys = append(cacheKeys, items[i].CacheKey)
			keyToIndex[items[i].CacheKey] = append(keyToIndex[items[i].CacheKey], i)
		}
	}

	if len(cacheKeys) == 0 {
		return
	}

	// Batch check cache status using a single query
	// Use IN clause for efficient batch checking
	placeholders := make([]string, len(cacheKeys))
	args := make([]interface{}, len(cacheKeys))
	for i, key := range cacheKeys {
		placeholders[i] = fmt.Sprintf("$%d", i+1)
		args[i] = key
	}

	query := fmt.Sprintf(`SELECT cache_key FROM torrent_cache WHERE cache_key IN (%s) AND scope = 'global'`, strings.Join(placeholders, ","))
	rows, err := uds.database.Query(query, args...)
	if err != nil {
		log.Debugf("UnifiedDiscoveryService: Batch cache check failed: %v", err)
		return
	}
	defer rows.Close()

	// Mark items as cached
	cachedKeys := make(map[string]bool)
	for rows.Next() {
		var key string
		if err := rows.Scan(&key); err == nil {
			cachedKeys[key] = true
		}
	}

	// For series, also check for episode entries by querying imdb_id directly
	// Collect series IMDB IDs that need checking
	seriesIMDBs := make(map[string]string) // map[imdb_id]cache_key
	for key, indices := range keyToIndex {
		if !cachedKeys[key] {
			for _, idx := range indices {
				if items[idx].Type == "series" && items[idx].IMDBID != "" {
					if normalizedID, err := utils.NormalizeIMDBID(items[idx].IMDBID); err == nil && normalizedID != "" {
						seriesIMDBs[normalizedID] = key
					}
				}
			}
		}
	}

	// Batch check for series episodes
	if len(seriesIMDBs) > 0 {
		seriesPlaceholders := make([]string, 0, len(seriesIMDBs))
		seriesArgs := make([]interface{}, 0, len(seriesIMDBs))
		imdbToKey := make(map[string]string)
		argIdx := 1
		for imdbID, cacheKey := range seriesIMDBs {
			seriesPlaceholders = append(seriesPlaceholders, fmt.Sprintf("$%d", argIdx))
			seriesArgs = append(seriesArgs, imdbID)
			imdbToKey[imdbID] = cacheKey
			argIdx++
		}

		// Check if any episodes exist for these series
		seriesQuery := fmt.Sprintf(`SELECT DISTINCT imdb_id FROM torrent_cache WHERE imdb_id IN (%s) AND scope = 'global' AND content_type = 'series' AND (season > 0 OR episode > 0)`, strings.Join(seriesPlaceholders, ","))
		seriesRows, err := uds.database.Query(seriesQuery, seriesArgs...)
		if err == nil {
			defer seriesRows.Close()
			for seriesRows.Next() {
				var imdbID string
				if err := seriesRows.Scan(&imdbID); err == nil {
					if cacheKey, exists := imdbToKey[imdbID]; exists {
						cachedKeys[cacheKey] = true
					}
				}
			}
		}
	}

	// Update items with cache status
	for key, indices := range keyToIndex {
		found := cachedKeys[key]
		
		if found {
			for _, idx := range indices {
				items[idx].HasCache = true
				// For series, set simple cache status
				if items[idx].Type == "series" {
					items[idx].CacheStatus = "episodes cached"
				} else {
					// For movies, simple cached status
					items[idx].CacheStatus = "cached"
				}
			}
		}
	}
}

// batchFetchIMDBRatings fetches IMDB ratings for items that have IMDB IDs but no rating
// This ensures consistent rating filtering using IMDB ratings
// For discovery/popular/trending/anticipated lists, we skip OMDB calls since TMDB provides sufficient ratings
func (uds *UnifiedDiscoveryService) batchFetchIMDBRatings(items []DiscoveryItem) {
	uds.mu.RLock()
	omdbAPIKey := uds.omdbAPIKey
	uds.mu.RUnlock()

	// If no OMDB API key, skip rating fetching
	if omdbAPIKey == "" {
		return
	}

	// Collect items that need IMDB ratings (have IMDB ID but no rating or rating is 0)
	// Skip TMDB-sourced items since TMDB VoteAverage is already an IMDb-style rating
	// Skip Trakt-sourced items to avoid OMDB rate limits for discovery/popular/trending lists
	itemsToFetch := make([]*DiscoveryItem, 0)
	for i := range items {
		if items[i].IMDBID != "" && items[i].Rating == 0 && items[i].Source != "tmdb" && items[i].Source != "trakt" {
			itemsToFetch = append(itemsToFetch, &items[i])
		}
	}

	if len(itemsToFetch) == 0 {
		return
	}

	// Limit concurrent requests to avoid rate limiting (OMDB has rate limits)
	const maxConcurrent = 5
	semaphore := make(chan struct{}, maxConcurrent)
	var wg sync.WaitGroup

	// Fetch ratings with rate limiting
	for _, item := range itemsToFetch {
		wg.Add(1)
		semaphore <- struct{}{} // Acquire semaphore

		go func(it *DiscoveryItem) {
			defer wg.Done()
			defer func() { <-semaphore }() // Release semaphore

			rating := uds.fetchIMDBRating(it.IMDBID, omdbAPIKey)
			if rating > 0 {
				it.Rating = rating
				log.Debugf("UnifiedDiscoveryService: Fetched IMDB rating %.1f for %s (%s)", rating, it.Title, it.IMDBID)
			}

			// Small delay between requests to be more respectful to OMDB API
			time.Sleep(100 * time.Millisecond)
		}(item)
	}

	wg.Wait()
}

// fetchIMDBRating fetches IMDB rating from OMDB API
func (uds *UnifiedDiscoveryService) fetchIMDBRating(imdbID string, apiKey string) float64 {
	if imdbID == "" || apiKey == "" {
		return 0
	}

	// Check if API key is marked as invalid
	uds.mu.RLock()
	keyInvalid := uds.omdbKeyInvalid
	rateLimited := uds.omdbRateLimited
	lastRateLimit := uds.omdbLastRateLimit
	rateLimitType := uds.omdbRateLimitType
	uds.mu.RUnlock()

	if keyInvalid {
		log.Debugf("UnifiedDiscoveryService: Skipping OMDB request for %s - API key marked as invalid", imdbID)
		return 0
	}

	// Check if we're rate limited and if we should retry
	if rateLimited {
		// Check the appropriate backoff period based on rate limit type
		backoffDuration := time.Hour // Default to 1 hour
		if rateLimitType == "daily" {
			backoffDuration = 24 * time.Hour
		}

		if time.Since(lastRateLimit) > backoffDuration {
			log.Debugf("UnifiedDiscoveryService: Rate limit period expired, retrying OMDB request for %s", imdbID)
			uds.mu.Lock()
			uds.omdbRateLimited = false
			uds.omdbRateLimitType = ""
			uds.mu.Unlock()
		} else {
			log.Debugf("UnifiedDiscoveryService: Skipping OMDB request for %s - rate limited (%s)", imdbID, rateLimitType)
			return 0
		}
	}

	// Normalize IMDB ID (ensure it starts with 'tt')
	normalizedID := imdbID
	if !strings.HasPrefix(normalizedID, "tt") {
		normalizedID = "tt" + normalizedID
	}

	url := fmt.Sprintf("http://www.omdbapi.com/?i=%s&apikey=%s", normalizedID, apiKey)

	client := &http.Client{
		Timeout: 10 * time.Second, // Increased timeout for OMDB API
	}

	resp, err := client.Get(url)
	if err != nil {
		log.Debugf("UnifiedDiscoveryService: Failed to fetch IMDB rating for %s: %v", imdbID, err)
		return 0
	}
	defer resp.Body.Close()

	if resp.StatusCode == http.StatusUnauthorized {
		// Parse response body to check for specific error messages
		body, readErr := io.ReadAll(resp.Body)
		if readErr != nil {
			log.Debugf("UnifiedDiscoveryService: Failed to read OMDB error response: %v", readErr)
			body = []byte{}
		}

		var omdbError struct {
			Response string `json:"Response"`
			Error    string `json:"Error"`
		}

		if err := json.Unmarshal(body, &omdbError); err == nil && omdbError.Error == "Request limit reached!" {
			// Daily request limit reached - back off for 24 hours
			uds.mu.Lock()
			uds.omdbRateLimited = true
			uds.omdbLastRateLimit = time.Now()
			uds.omdbRateLimitType = "daily"
			uds.mu.Unlock()
			log.Warnf("UnifiedDiscoveryService: OMDB daily request limit reached - backing off for 24 hours")
			return 0
		}

		// Could be invalid key OR other rate limiting. For now, assume rate limiting first
		// If we've seen this multiple times, mark as invalid key
		uds.mu.Lock()
		if uds.omdbRateLimited {
			// Already rate limited before, this might be invalid key
			uds.omdbKeyInvalid = true
			uds.omdbRateLimited = false
			log.Warnf("UnifiedDiscoveryService: OMDB API key appears invalid (repeated 401) - disabling OMDB requests")
		} else {
			// First time, assume rate limiting
			uds.omdbRateLimited = true
			uds.omdbLastRateLimit = time.Now()
			uds.omdbRateLimitType = "hourly"
			log.Warnf("UnifiedDiscoveryService: OMDB API rate limited (401) - backing off for 1 hour")
		}
		uds.mu.Unlock()
		return 0
	}

	// Reset rate limit flag on successful response
	if resp.StatusCode == http.StatusOK {
		uds.mu.Lock()
		uds.omdbRateLimited = false
		uds.mu.Unlock()
	}

	if resp.StatusCode != http.StatusOK {
		log.Debugf("UnifiedDiscoveryService: OMDB API returned status %d for %s", resp.StatusCode, imdbID)
		return 0
	}

	body, err := io.ReadAll(resp.Body)
	if err != nil {
		log.Debugf("UnifiedDiscoveryService: Failed to read OMDB response for %s: %v", imdbID, err)
		return 0
	}

	var omdbResponse struct {
		Response   string `json:"Response"`
		IMDBRating string `json:"imdbRating"`
		Error      string `json:"Error"`
	}

	if err := json.Unmarshal(body, &omdbResponse); err != nil {
		log.Debugf("UnifiedDiscoveryService: Failed to parse OMDB response for %s: %v", imdbID, err)
		return 0
	}

	if omdbResponse.Response == "False" || omdbResponse.Error != "" {
		log.Debugf("UnifiedDiscoveryService: OMDB API error for %s: %s", imdbID, omdbResponse.Error)
		return 0
	}

	// Parse IMDB rating (format: "7.5" or "N/A")
	if omdbResponse.IMDBRating == "" || omdbResponse.IMDBRating == "N/A" {
		return 0
	}

	rating, err := strconv.ParseFloat(omdbResponse.IMDBRating, 64)
	if err != nil {
		log.Debugf("UnifiedDiscoveryService: Failed to parse IMDB rating '%s' for %s: %v", omdbResponse.IMDBRating, imdbID, err)
		return 0
	}

	return rating
}

// HandleUnifiedSearch handles HTTP requests for unified search
func (uds *UnifiedDiscoveryService) HandleUnifiedSearch(c *fiber.Ctx) error {
	query := strings.TrimSpace(c.Query("q"))
	contentType := strings.TrimSpace(c.Query("type"))
	mode := strings.TrimSpace(c.Query("mode")) // "search", "trending", "anticipated", or empty (defaults to popular)
	sourcesParam := strings.TrimSpace(c.Query("sources"))
	
	// Parse sources
	var sourceNames []string
	if sourcesParam != "" {
		sourceNames = strings.Split(sourcesParam, ",")
		for i := range sourceNames {
			sourceNames[i] = strings.TrimSpace(strings.ToLower(sourceNames[i]))
		}
	}

	// Parse filters
	filters := SearchFilters{
		Query:     query,
		Type:      contentType,
		Years:     strings.TrimSpace(c.Query("years")),
		Genres:    strings.TrimSpace(c.Query("genres")),
		Languages: strings.TrimSpace(c.Query("languages")),
		Ratings:   strings.TrimSpace(c.Query("ratings")),
		Page:      c.QueryInt("page", 1),
		Limit:     c.QueryInt("limit", c.QueryInt("pageSize", 50)),
	}

	if filters.Limit <= 0 {
		filters.Limit = 50
	}
	if filters.Limit > 500 {
		filters.Limit = 500
	}

	// Handle different modes
	var items []DiscoveryItem
	var err error
	var responseMode string

	// If mode is "search" and query is provided, use search API
	// Otherwise, use the specified mode (trending/anticipated/popular) and apply query as a filter
	if mode == "search" && query != "" {
		// Has query and mode is search - perform search
		items, err = uds.Search(c.Context(), filters, sourceNames)
		responseMode = "search"
		if err != nil {
			return c.Status(fiber.StatusBadGateway).JSON(fiber.Map{
				"error": fmt.Sprintf("Search failed: %v", err),
			})
		}
	} else {
		// Use mode to determine what to fetch (trending/anticipated/popular)
		// Query is applied as a filter if provided
		// Pass filters to the aggregation function so filtering happens before pagination
		page := filters.Page
		
		switch mode {
		case "trending":
			items, err = uds.GetTrendingWithPage(c.Context(), contentType, filters.Limit, page, sourceNames, &filters)
			responseMode = "trending"
		case "anticipated":
			items, err = uds.GetAnticipatedWithPage(c.Context(), contentType, filters.Limit, page, sourceNames, &filters)
			responseMode = "anticipated"
		default:
			// Default to popular (matches old Trakt behavior)
			items, err = uds.GetPopularWithPage(c.Context(), contentType, filters.Limit, page, sourceNames, &filters)
			responseMode = "popular"
		}
		
		if err != nil {
			return c.Status(fiber.StatusBadGateway).JSON(fiber.Map{
				"error": fmt.Sprintf("Failed to get %s content: %v", responseMode, err),
			})
		}
	}

	// Cache results in precached_content table (in background)
	// Cache for: search (with query), popular, trending, and anticipated modes
	// This ensures user-discovered content is stored in the database
	shouldCache := false
	cacheCategory := ""
	
	if responseMode == "search" && query != "" {
		shouldCache = true
		cacheCategory = "search"
	} else if responseMode == "popular" {
		shouldCache = true
		cacheCategory = "popular"
	} else if responseMode == "trending" {
		shouldCache = true
		cacheCategory = "trending"
	} else if responseMode == "anticipated" {
		shouldCache = true
		cacheCategory = "anticipated"
	}
	
	if shouldCache && len(items) > 0 {
		uds.mu.RLock()
		precacheService := uds.precacheService
		uds.mu.RUnlock()
		
		if precacheService != nil {
			go uds.cacheDiscoveryResults(items, contentType, cacheCategory)
		}
	}

	return c.JSON(fiber.Map{
		"query":      query,
		"type":       contentType,
		"mode":       responseMode,
		"page":       filters.Page,
		"limit":      filters.Limit,
		"item_count": len(items),
		"items":      items,
		"sources":    sourceNames,
	})
}

// getCachedItems retrieves cached discovery items from the cache
func (uds *UnifiedDiscoveryService) getCachedItems(cacheKey string) []DiscoveryItem {
	if uds.cache == nil {
		return nil
	}
	
	data, err := uds.cache.Get([]byte(cacheKey))
	if err != nil {
		return nil
	}
	
	var items []DiscoveryItem
	if err := json.Unmarshal(data, &items); err != nil {
		log.Debugf("UnifiedDiscovery: Failed to unmarshal cached items: %v", err)
		return nil
	}
	
	return items
}

// cacheItems stores discovery items in the cache with 24h expiry
func (uds *UnifiedDiscoveryService) cacheItems(cacheKey string, items []DiscoveryItem) {
	if uds.cache == nil {
		return
	}
	
	data, err := json.Marshal(items)
	if err != nil {
		log.Debugf("UnifiedDiscovery: Failed to marshal items for caching: %v", err)
		return
	}
	
	if err := uds.cache.Set([]byte(cacheKey), data, discoveryCacheExpiry); err != nil {
		log.Debugf("UnifiedDiscovery: Failed to cache items: %v", err)
	}
}

// cacheDiscoveryResults caches discovery results (search/trending/anticipated) in the precached_content table
// This ensures items found during user discovery are stored in the database
func (uds *UnifiedDiscoveryService) cacheDiscoveryResults(items []DiscoveryItem, contentType string, category string) {
	uds.mu.RLock()
	precacheService := uds.precacheService
	uds.mu.RUnlock()
	
	if precacheService == nil {
		return
	}
	
	// Convert DiscoveryItems to PrecachedContentItems
	// Use "search" as the category to distinguish from regular precached content
	precachedItems := make([]database.PrecachedContentItem, 0, len(items))
	
	for _, item := range items {
		// Skip items without IMDB ID (can't cache them properly)
		if item.IMDBID == "" {
			continue
		}
		
		// Determine source
		source := "trakt" // Default
		if item.Source != "" {
			source = item.Source
		}
		
		precachedItem := database.PrecachedContentItem{
			ContentType:   contentType,
			Category:      category, // Mark with the discovery category (search/trending/anticipated)
			IMDBID:        stringPtr(item.IMDBID),
			TMDBID:        intPtr(item.TMDBID),
			TraktID:       intPtr(item.TraktID),
			TVDBID:        intPtr(item.TVDBID),
			Title:         item.Title,
			Year:          intPtr(item.Year),
			Genres:        item.Genres,
			Languages:     item.Languages,
			Rating:        float64Ptr(item.Rating),
			Runtime:       intPtr(item.Runtime),
			Overview:      stringPtr(item.Overview),
			PosterURL:     stringPtr(item.Poster),
			FanartURL:     stringPtr(item.Fanart),
			Certification: stringPtr(item.Certification),
			Network:       stringPtr(item.Network),
			Status:        stringPtr(item.Status),
			Source:        source,
			HasCache:      item.HasCache,
			CacheStatus:   stringPtr(item.CacheStatus),
		}
		
		// Handle date fields
		if item.FirstAired != "" {
			if t, err := time.Parse("2006-01-02", item.FirstAired); err == nil {
				precachedItem.FirstAired = &t
			}
		}
		if item.Released != "" {
			if t, err := time.Parse("2006-01-02", item.Released); err == nil {
				precachedItem.Released = &t
			}
		}
		
		precachedItems = append(precachedItems, precachedItem)
	}
	
	if len(precachedItems) == 0 {
		return
	}
	
	// Store in database using upsert (will update if exists, insert if new)
	precachedManager := precacheService.GetPrecachedManager()
	if precachedManager != nil {
		if err := precachedManager.UpsertSearchResults(precachedItems); err != nil {
			log.Debugf("UnifiedDiscovery: Failed to cache %s results: %v", category, err)
		} else {
			log.Debugf("UnifiedDiscovery: Cached %d %s results in precached_content table (%s)", len(precachedItems), category, contentType)
			
			// Also fetch TMDB details for items with TMDB IDs (in background)
			if precacheService.GetPrecachedManager() != nil {
				// Check if TMDB API key is available
				uds.mu.RLock()
				hasTMDBKey := precacheService.tmdbAPIKey != ""
				uds.mu.RUnlock()
				
				if hasTMDBKey {
					go precacheService.fetchAndCacheTMDBDetails(precachedItems, contentType)
				}
			}
		}
	}
}

