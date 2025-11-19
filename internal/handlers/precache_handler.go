package handlers

import (
	"strconv"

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
		// Simple parsing - could be enhanced
		filter.Genres = []string{genres} // For now, treat as single genre
	} else {
		filter.Genres = []string{}
	}

	if languages := c.Query("languages"); languages != "" {
		// Parse comma-separated languages
		filter.Languages = []string{languages} // For now, treat as single language
	} else {
		filter.Languages = []string{}
	}

	if minRatingStr := c.Query("min_rating"); minRatingStr != "" {
		if minRating, err := strconv.ParseFloat(minRatingStr, 64); err == nil {
			filter.MinRating = &minRating
		}
	}

	if maxRatingStr := c.Query("max_rating"); maxRatingStr != "" {
		if maxRating, err := strconv.ParseFloat(maxRatingStr, 64); err == nil {
			filter.MaxRating = &maxRating
		}
	}

	if hasCacheStr := c.Query("has_cache"); hasCacheStr != "" {
		if hasCache, err := strconv.ParseBool(hasCacheStr); err == nil {
			filter.HasCache = &hasCache
		}
	}

	if sources := c.Query("sources"); sources != "" {
		// Parse comma-separated sources
		filter.Sources = []string{sources} // For now, treat as single source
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
			"title":         item.Title,
			"type":          item.ContentType, // "movie" or "series"
			"has_cache":     item.HasCache,
			"source":        item.Source,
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
			for j, genre := range item.Genres {
				genres[j] = genre
			}
			result["genres"] = genres
		}
		if len(item.Languages) > 0 {
			languages := make([]string, len(item.Languages))
			for j, lang := range item.Languages {
				languages[j] = lang
			}
			result["languages"] = languages
		}

		items[i] = result
	}

	return c.JSON(fiber.Map{
		"items": items,
		"total": total,
		"limit": filter.Limit,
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

// HandleGetOMDBStatus returns the current OMDB API status
func (ph *PrecacheHandler) HandleGetOMDBStatus(c *fiber.Ctx) error {
	uds := ph.addon.GetUnifiedDiscoveryService()
	if uds == nil {
		return c.Status(fiber.StatusServiceUnavailable).JSON(fiber.Map{
			"error": "Unified discovery service not available",
		})
	}

	status := uds.GetOMDBStatus()
	return c.JSON(status)
}

// HandleResetOMDBRateLimit resets the OMDB rate limit flag
func (ph *PrecacheHandler) HandleResetOMDBRateLimit(c *fiber.Ctx) error {
	uds := ph.addon.GetUnifiedDiscoveryService()
	if uds == nil {
		return c.Status(fiber.StatusServiceUnavailable).JSON(fiber.Map{
			"error": "Unified discovery service not available",
		})
	}

	uds.ResetOMDBRateLimit()
	return c.JSON(fiber.Map{
		"message": "OMDB rate limit flag reset",
	})
}
