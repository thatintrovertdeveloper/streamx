package handlers

import (
	"fmt"
	"strconv"
	"time"

	"github.com/gofiber/fiber/v2"
	log "gitlab.com/dx616b/streamx/internal/logging"
	"gitlab.com/dx616b/streamx/internal/services"
)

// validateSeriesID validates that seriesID is not empty
func validateSeriesID(seriesID string) error {
	if seriesID == "" {
		return fmt.Errorf("series_id is required")
	}
	return nil
}

// parseSeasonNumber parses and validates season number from string
func parseSeasonNumber(seasonStr string) (int, error) {
	season, err := strconv.Atoi(seasonStr)
	if err != nil {
		return 0, fmt.Errorf("invalid season number")
	}
	return season, nil
}

// parseEpisodeNumber parses and validates episode number from string
func parseEpisodeNumber(episodeStr string) (int, error) {
	episode, err := strconv.Atoi(episodeStr)
	if err != nil {
		return 0, fmt.Errorf("invalid episode number")
	}
	return episode, nil
}

type EpisodeDiscoveryHandler struct {
	episodeDiscovery *services.EpisodeDiscoveryService
	coverageService  *services.EpisodeCoverageService
	seriesService    *services.SeriesService
}

func NewEpisodeDiscoveryHandler(
	episodeDiscovery *services.EpisodeDiscoveryService,
	coverageService *services.EpisodeCoverageService,
	seriesService *services.SeriesService,
) *EpisodeDiscoveryHandler {
	return &EpisodeDiscoveryHandler{
		episodeDiscovery: episodeDiscovery,
		coverageService:  coverageService,
		seriesService:    seriesService,
	}
}

// HandleDiscoverEpisodes discovers episodes for a series/season
func (h *EpisodeDiscoveryHandler) HandleDiscoverEpisodes(c *fiber.Ctx) error {
	seriesID := c.Params("seriesId")
	seasonStr := c.Params("season")
	log.Infof("EpisodeDiscoveryHandler.HandleDiscoverEpisodes: seriesID=%s, season=%s", seriesID, seasonStr)

	if err := validateSeriesID(seriesID); err != nil {
		return c.Status(400).JSON(fiber.Map{"error": err.Error()})
	}

	season, err := parseSeasonNumber(seasonStr)
	if err != nil {
		return c.Status(400).JSON(fiber.Map{"error": err.Error()})
	}

	log.Debugf("EpisodeDiscovery: API request for series %s season %d", seriesID, season)

	// Discover episodes
	result, err := h.episodeDiscovery.DiscoverEpisodes(seriesID, season)
	if err != nil {
		log.Errorf("EpisodeDiscovery: Failed to discover episodes: %v", err)
		return c.Status(500).JSON(fiber.Map{
			"error":   "failed to discover episodes",
			"details": err.Error(),
		})
	}

	return c.JSON(fiber.Map{
		"status": "success",
		"data":   result,
		"meta": fiber.Map{
			"discovered_at": time.Now(),
			"series_id":     seriesID,
			"season":        season,
		},
	})
}

// HandleGetEpisodeCoverage returns coverage analysis for a series/season
func (h *EpisodeDiscoveryHandler) HandleGetEpisodeCoverage(c *fiber.Ctx) error {
	seriesID := c.Params("seriesId")
	seasonStr := c.Params("season")
	log.Infof("EpisodeDiscoveryHandler.HandleGetEpisodeCoverage: seriesID=%s, season=%s", seriesID, seasonStr)

	if err := validateSeriesID(seriesID); err != nil {
		return c.Status(400).JSON(fiber.Map{"error": err.Error()})
	}

	season, err := parseSeasonNumber(seasonStr)
	if err != nil {
		return c.Status(400).JSON(fiber.Map{"error": err.Error()})
	}

	log.Debugf("EpisodeDiscovery: Coverage request for series %s season %d", seriesID, season)

	// Get coverage analysis (reuse discovery to avoid extra indexer calls)
	discovery, _ := h.episodeDiscovery.DiscoverEpisodes(seriesID, season)
	report, err := h.coverageService.AnalyzeCoverageWithDiscovery(seriesID, season, discovery)
	if err != nil {
		log.Errorf("EpisodeDiscovery: Failed to analyze coverage: %v", err)
		return c.Status(500).JSON(fiber.Map{
			"error":   "failed to analyze coverage",
			"details": err.Error(),
		})
	}

	return c.JSON(fiber.Map{
		"status": "success",
		"data":   report,
		"meta": fiber.Map{
			"analyzed_at": time.Now(),
			"series_id":   seriesID,
			"season":      season,
		},
	})
}

// HandleGetSeriesCoverageSummary returns comprehensive coverage summary for a series
func (h *EpisodeDiscoveryHandler) HandleGetSeriesCoverageSummary(c *fiber.Ctx) error {
	seriesID := c.Params("seriesId")

	if err := validateSeriesID(seriesID); err != nil {
		return c.Status(400).JSON(fiber.Map{"error": err.Error()})
	}

	log.Debugf("EpisodeDiscovery: Series coverage summary request for %s", seriesID)

	// Get series coverage summary
	summary, err := h.coverageService.GetSeriesCoverageSummary(seriesID)
	if err != nil {
		log.Errorf("EpisodeDiscovery: Failed to get series coverage summary: %v", err)
		return c.Status(500).JSON(fiber.Map{
			"error":   "failed to get series coverage summary",
			"details": err.Error(),
		})
	}

	return c.JSON(fiber.Map{
		"status": "success",
		"data":   summary,
		"meta": fiber.Map{
			"generated_at": time.Now(),
			"series_id":    seriesID,
		},
	})
}

// HandleValidateEpisodeAvailability checks if a specific episode is available
func (h *EpisodeDiscoveryHandler) HandleValidateEpisodeAvailability(c *fiber.Ctx) error {
	seriesID := c.Params("seriesId")
	seasonStr := c.Params("season")
	episodeStr := c.Params("episode")

	if err := validateSeriesID(seriesID); err != nil {
		return c.Status(400).JSON(fiber.Map{"error": err.Error()})
	}

	season, err := parseSeasonNumber(seasonStr)
	if err != nil {
		return c.Status(400).JSON(fiber.Map{"error": err.Error()})
	}

	episode, err := parseEpisodeNumber(episodeStr)
	if err != nil {
		return c.Status(400).JSON(fiber.Map{"error": err.Error()})
	}

	log.Debugf("EpisodeDiscovery: Episode availability check for %s S%dE%d", seriesID, season, episode)

	// Validate episode availability
	availability, err := h.seriesService.ValidateEpisodeAvailability(seriesID, season, episode)
	if err != nil {
		log.Errorf("EpisodeDiscovery: Failed to validate episode availability: %v", err)
		return c.Status(500).JSON(fiber.Map{
			"error":   "failed to validate episode availability",
			"details": err.Error(),
		})
	}

	return c.JSON(fiber.Map{
		"status": "success",
		"data":   availability,
		"meta": fiber.Map{
			"checked_at": time.Now(),
			"series_id":  seriesID,
			"season":     season,
			"episode":    episode,
		},
	})
}

// HandleGetCoverageRecommendations returns recommendations for improving coverage
func (h *EpisodeDiscoveryHandler) HandleGetCoverageRecommendations(c *fiber.Ctx) error {
	seriesID := c.Params("seriesId")
	seasonStr := c.Params("season")

	if err := validateSeriesID(seriesID); err != nil {
		return c.Status(400).JSON(fiber.Map{"error": err.Error()})
	}

	season, err := parseSeasonNumber(seasonStr)
	if err != nil {
		return c.Status(400).JSON(fiber.Map{"error": err.Error()})
	}

	log.Infof("EpisodeDiscovery: Coverage recommendations request for %s S%d", seriesID, season)

	// Get coverage recommendations
	recommendations, err := h.coverageService.GetCoverageRecommendations(seriesID, season)
	if err != nil {
		log.Errorf("EpisodeDiscovery: Failed to get coverage recommendations: %v", err)
		return c.Status(500).JSON(fiber.Map{
			"error":   "failed to get coverage recommendations",
			"details": err.Error(),
		})
	}

	return c.JSON(fiber.Map{
		"status": "success",
		"data": fiber.Map{
			"recommendations": recommendations,
			"count":           len(recommendations),
		},
		"meta": fiber.Map{
			"generated_at": time.Now(),
			"series_id":    seriesID,
			"season":       season,
		},
	})
}

// HandleExportCoverageReport exports coverage data in various formats
func (h *EpisodeDiscoveryHandler) HandleExportCoverageReport(c *fiber.Ctx) error {
	seriesID := c.Params("seriesId")
	format := c.Query("format", "json")

	if err := validateSeriesID(seriesID); err != nil {
		return c.Status(400).JSON(fiber.Map{"error": err.Error()})
	}

	// Validate format
	validFormats := []string{"json", "csv"}
	validFormat := false
	for _, f := range validFormats {
		if format == f {
			validFormat = true
			break
		}
	}

	if !validFormat {
		return c.Status(400).JSON(fiber.Map{
			"error":         "invalid format",
			"valid_formats": validFormats,
		})
	}

	log.Infof("EpisodeDiscovery: Export coverage report request for %s (format: %s)", seriesID, format)

	// Export coverage report
	data, err := h.coverageService.ExportCoverageReport(seriesID, format)
	if err != nil {
		log.Errorf("EpisodeDiscovery: Failed to export coverage report: %v", err)
		return c.Status(500).JSON(fiber.Map{
			"error":   "failed to export coverage report",
			"details": err.Error(),
		})
	}

	// Set appropriate content type
	contentType := "application/json"
	if format == "csv" {
		contentType = "text/csv"
	}

	c.Set("Content-Type", contentType)
	c.Set("Content-Disposition", "attachment; filename="+seriesID+"_coverage_report."+format)

	return c.Send(data)
}

// HandleGetSeriesWithDiscovery returns series information with episode discovery data
func (h *EpisodeDiscoveryHandler) HandleGetSeriesWithDiscovery(c *fiber.Ctx) error {
	seriesID := c.Params("seriesId")
	seasonStr := c.Params("season")

	if err := validateSeriesID(seriesID); err != nil {
		return c.Status(400).JSON(fiber.Map{"error": err.Error()})
	}

	season, err := parseSeasonNumber(seasonStr)
	if err != nil {
		return c.Status(400).JSON(fiber.Map{"error": err.Error()})
	}

	log.Infof("EpisodeDiscovery: Series with discovery request for %s S%d", seriesID, season)

	// Get series with episode discovery
	result, err := h.seriesService.GetSeriesWithEpisodeDiscovery(seriesID, season)
	if err != nil {
		log.Errorf("EpisodeDiscovery: Failed to get series with discovery: %v", err)
		return c.Status(500).JSON(fiber.Map{
			"error":   "failed to get series with discovery",
			"details": err.Error(),
		})
	}

	return c.JSON(fiber.Map{
		"status": "success",
		"data":   result,
		"meta": fiber.Map{
			"retrieved_at": time.Now(),
			"series_id":    seriesID,
			"season":       season,
		},
	})
}
