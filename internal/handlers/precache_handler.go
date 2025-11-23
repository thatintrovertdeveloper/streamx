package handlers

import (
	"strconv"
	"strings"

	"github.com/gofiber/fiber/v2"
	"gitlab.com/dx616b/streamx/internal/addon"
	"gitlab.com/dx616b/streamx/internal/database"
	log "gitlab.com/dx616b/streamx/internal/logging"
)

// PrecacheHandler handles precache management endpoints
type PrecacheHandler struct {
	addon *addon.Addon
}

// NewPrecacheHandler creates a new precache handler
func NewPrecacheHandler(add *addon.Addon) *PrecacheHandler {
	return &PrecacheHandler{
		addon: add,
	}
}

// HandlePrecacheAll triggers full precache of all discovery content
func (ph *PrecacheHandler) HandlePrecacheAll(c *fiber.Ctx) error {
	precacheService := ph.addon.GetPrecacheService()
	if precacheService == nil {
		return c.Status(fiber.StatusServiceUnavailable).JSON(fiber.Map{
			"error": "Precache service not available",
		})
	}

	// Run precache in background
	go func() {
		ctx := c.Context()
		if err := precacheService.PrecacheAllContent(ctx); err != nil {
			log.Errorf("Background precache failed: %v", err)
		}
	}()

	return c.JSON(fiber.Map{
		"message": "Precache started in background",
		"status":  "running",
	})
}

// HandlePrecacheCategory triggers precache for a specific category
func (ph *PrecacheHandler) HandlePrecacheCategory(c *fiber.Ctx) error {
	precacheService := ph.addon.GetPrecacheService()
	if precacheService == nil {
		return c.Status(fiber.StatusServiceUnavailable).JSON(fiber.Map{
			"error": "Precache service not available",
		})
	}

	contentType := c.Query("type", "movie")
	category := c.Query("category", "popular")
	sourcesStr := c.Query("sources", "trakt,tmdb")

	// Parse sources
	sources := []string{}
	if sourcesStr != "" {
		// Simple comma-separated parsing
		for _, s := range []string{"trakt", "tmdb"} {
			if len(sourcesStr) >= len(s) && (sourcesStr[:len(s)] == s || sourcesStr[len(sourcesStr)-len(s):] == s || sourcesStr == s) {
				sources = append(sources, s)
			}
		}
	}
	if len(sources) == 0 {
		sources = []string{"trakt", "tmdb"}
	}

	// Run precache in background
	go func() {
		ctx := c.Context()
		if err := precacheService.PrecacheCategory(ctx, contentType, category, sources); err != nil {
			log.Errorf("Background precache for %s %s failed: %v", contentType, category, err)
		}
	}()

	return c.JSON(fiber.Map{
		"message":  "Category precache started in background",
		"category": category,
		"type":     contentType,
		"sources":  sources,
		"status":   "running",
	})
}

// HandleQueryPrecached queries precached content with filters
func (ph *PrecacheHandler) HandleQueryPrecached(c *fiber.Ctx) error {
	precacheService := ph.addon.GetPrecacheService()
	if precacheService == nil {
		return c.Status(fiber.StatusServiceUnavailable).JSON(fiber.Map{
			"error": "Precache service not available",
		})
	}

	// Parse query parameters
	filter := database.PrecachedContentFilter{}

	// Debug logging
	log.Infof("DEBUG: Received precache query params: type=%s, category=%s, q=%s, years=%s, genres=%s, languages=%s, min_rating=%s, has_cache=%s",
		c.Query("type"), c.Query("category"), c.Query("q"), c.Query("years"), c.Query("genres"), c.Query("languages"), c.Query("min_rating"), c.Query("has_cache"))

	if contentType := c.Query("type"); contentType != "" {
		filter.ContentType = &contentType
	}

	if category := c.Query("category"); category != "" {
		filter.Category = &category
	}

	if query := c.Query("q"); query != "" {
		filter.Query = &query
	}

	if years := c.Query("years"); years != "" {
		filter.Years = &years
	}

	if genres := c.Query("genres"); genres != "" {
		// Parse comma-separated genres
		genreList := []string{}
		for _, genre := range strings.Split(genres, ",") {
			if trimmed := strings.TrimSpace(genre); trimmed != "" {
				genreList = append(genreList, trimmed)
			}
		}
		filter.Genres = genreList
	} else {
		filter.Genres = []string{}
	}

	if languages := c.Query("languages"); languages != "" {
		// Parse comma-separated languages
		languageList := []string{}
		for _, lang := range strings.Split(languages, ",") {
			if trimmed := strings.TrimSpace(lang); trimmed != "" {
				languageList = append(languageList, trimmed)
			}
		}
		filter.Languages = languageList
	} else {
		filter.Languages = []string{}
	}

	if minRatingStr := c.Query("min_rating"); minRatingStr != "" {
		if minRating, err := strconv.ParseFloat(minRatingStr, 64); err == nil {
			// Convert from percentage (0-100) to 0-10 scale if needed
			// If value is > 10, assume it's a percentage and convert
			if minRating > 10 {
				minRating = minRating / 10.0
			}
			filter.MinRating = &minRating
		}
	}

	if maxRatingStr := c.Query("max_rating"); maxRatingStr != "" {
		if maxRating, err := strconv.ParseFloat(maxRatingStr, 64); err == nil {
			// Convert from percentage (0-100) to 0-10 scale if needed
			// If value is > 10, assume it's a percentage and convert
			if maxRating > 10 {
				maxRating = maxRating / 10.0
			}
			filter.MaxRating = &maxRating
		}
	}

	if hasCacheStr := c.Query("has_cache"); hasCacheStr != "" {
		if hasCache, err := strconv.ParseBool(hasCacheStr); err == nil {
			filter.HasCache = &hasCache
			log.Infof("DEBUG: Filtering by has_cache=%v", hasCache)
		} else {
			log.Warnf("DEBUG: Failed to parse has_cache parameter '%s': %v", hasCacheStr, err)
		}
	} else {
		log.Infof("DEBUG: No has_cache filter specified - will return all entries (cached and non-cached)")
	}

	if sources := c.Query("sources"); sources != "" {
		// Parse comma-separated sources
		sourceList := []string{}
		for _, source := range strings.Split(sources, ",") {
			if trimmed := strings.TrimSpace(source); trimmed != "" {
				sourceList = append(sourceList, trimmed)
			}
		}
		filter.Sources = sourceList
	} else {
		filter.Sources = []string{}
	}

	if limitStr := c.Query("limit"); limitStr != "" {
		if limit, err := strconv.Atoi(limitStr); err == nil && limit > 0 {
			filter.Limit = limit
		}
	}

	if offsetStr := c.Query("offset"); offsetStr != "" {
		if offset, err := strconv.Atoi(offsetStr); err == nil && offset >= 0 {
			filter.Offset = offset
		}
	}

	if sortBy := c.Query("sort_by"); sortBy != "" {
		filter.SortBy = &sortBy
	}

	if sortOrder := c.Query("sort_order"); sortOrder != "" {
		filter.SortOrder = &sortOrder
	}

	// Query precached content
	precachedItems, total, err := precacheService.QueryPrecachedContent(filter)
	if err != nil {
		log.Errorf("Failed to query precached content: %v", err)
		return c.Status(fiber.StatusInternalServerError).JSON(fiber.Map{
			"error": "Failed to query precached content",
		})
	}

	// Transform precached items to match frontend TraktResult format
	items := make([]map[string]interface{}, len(precachedItems))
	for i, item := range precachedItems {
		result := map[string]interface{}{
			"title":     item.Title,
			"type":      item.ContentType, // "movie" or "series"
			"has_cache": item.HasCache,
			"source":    item.Source,
		}

		// Handle optional fields
		if item.IMDBID != nil {
			result["imdb_id"] = *item.IMDBID
		}
		if item.Year != nil {
			result["year"] = *item.Year
		}
		if item.Overview != nil {
			result["overview"] = *item.Overview
		}
		if item.Runtime != nil {
			result["runtime"] = *item.Runtime
		}
		if item.Rating != nil {
			result["rating"] = *item.Rating
		}
		if item.PosterURL != nil {
			result["poster"] = *item.PosterURL
		}
		if item.FanartURL != nil {
			result["fanart"] = *item.FanartURL
		}
		if item.Certification != nil {
			result["certification"] = *item.Certification
		}
		if item.Network != nil {
			result["network"] = *item.Network
		}
		if item.Status != nil {
			result["status"] = *item.Status
		}
		if item.TMDBID != nil {
			result["tmdb_id"] = *item.TMDBID
		}
		if item.TraktID != nil {
			result["trakt_id"] = *item.TraktID
		}
		if item.TVDBID != nil {
			result["tvdb_id"] = *item.TVDBID
		}
		if item.FirstAired != nil {
			result["first_aired"] = item.FirstAired.Format("2006-01-02")
		}
		if item.Released != nil {
			result["released"] = item.Released.Format("2006-01-02")
		}

		// Convert pq.StringArray to []string for genres and languages
		if len(item.Genres) > 0 {
			genres := make([]string, len(item.Genres))
			copy(genres, item.Genres)
			result["genres"] = genres
		}
		if len(item.Languages) > 0 {
			languages := make([]string, len(item.Languages))
			copy(languages, item.Languages)
			result["languages"] = languages
		}

		items[i] = result
	}

	return c.JSON(fiber.Map{
		"items":  items,
		"total":  total,
		"limit":  filter.Limit,
		"offset": filter.Offset,
	})
}

// HandlePrecacheStats returns statistics about precached content
func (ph *PrecacheHandler) HandlePrecacheStats(c *fiber.Ctx) error {
	precacheService := ph.addon.GetPrecacheService()
	if precacheService == nil {
		return c.Status(fiber.StatusServiceUnavailable).JSON(fiber.Map{
			"error": "Precache service not available",
		})
	}

	stats, err := precacheService.GetPrecacheStats()
	if err != nil {
		log.Errorf("Failed to get precache stats: %v", err)
		return c.Status(fiber.StatusInternalServerError).JSON(fiber.Map{
			"error": "Failed to get precache statistics",
		})
	}

	return c.JSON(stats)
}

// HandleRefreshCacheStatus refreshes cache status for all precached items
func (ph *PrecacheHandler) HandleRefreshCacheStatus(c *fiber.Ctx) error {
	precacheService := ph.addon.GetPrecacheService()
	if precacheService == nil {
		return c.Status(fiber.StatusServiceUnavailable).JSON(fiber.Map{
			"error": "Precache service not available",
		})
	}

	// Run cache status refresh in background
	go func() {
		if err := precacheService.RefreshCacheStatus(); err != nil {
			log.Errorf("Background cache status refresh failed: %v", err)
		}
	}()

	return c.JSON(fiber.Map{
		"message": "Cache status refresh started in background",
		"status":  "running",
	})
}

// HandleCleanupOldContent removes old precached content
func (ph *PrecacheHandler) HandleCleanupOldContent(c *fiber.Ctx) error {
	precacheService := ph.addon.GetPrecacheService()
	if precacheService == nil {
		return c.Status(fiber.StatusServiceUnavailable).JSON(fiber.Map{
			"error": "Precache service not available",
		})
	}

	// Default to 7 days if not specified
	days := 7
	if daysStr := c.Query("days"); daysStr != "" {
		if d, err := strconv.Atoi(daysStr); err == nil && d > 0 {
			days = d
		}
	}

	// Use the precache service's CleanupOldContent method
	if err := precacheService.CleanupOldContent(days); err != nil {
		return c.Status(fiber.StatusInternalServerError).JSON(fiber.Map{
			"error": "Failed to cleanup old content",
		})
	}

	return c.JSON(fiber.Map{
		"message": "Old precached content cleaned up",
		"days":    days,
	})
}
