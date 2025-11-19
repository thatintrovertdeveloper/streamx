package handlers

import (
	"encoding/json"
	"fmt"
	"net/http"
	"time"

	"github.com/gofiber/fiber/v2"
	"gitlab.com/dx616b/streamx/internal/addon"
	log "gitlab.com/dx616b/streamx/internal/logging"
)

// OMDBHandler handles OMDB API proxy endpoints
type OMDBHandler struct {
	addon *addon.Addon
}

// NewOMDBHandler creates a new OMDB handler
func NewOMDBHandler(add *addon.Addon) *OMDBHandler {
	return &OMDBHandler{
		addon: add,
	}
}

// HandleGetIMDBData proxies IMDB data requests to OMDB API
func (oh *OMDBHandler) HandleGetIMDBData(c *fiber.Ctx) error {
	imdbID := c.Query("i")
	if imdbID == "" {
		return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{
			"error": "IMDB ID parameter 'i' is required",
		})
	}

	// Get OMDB API key from addon (through unified discovery service)
	uds := oh.addon.GetUnifiedDiscoveryService()
	if uds == nil {
		return c.Status(fiber.StatusInternalServerError).JSON(fiber.Map{
			"error": "Unified discovery service not available",
		})
	}

	// Get the OMDB API key (this is a private method, so we'll need to access it through the service)
	// Since we can't directly access the private field, we'll create a method to proxy the request
	// using the same logic as the existing fetchIMDBRating but for full data

	// For now, we'll implement the proxy directly here using the same approach
	omdbAPIKey := uds.GetOMDBAPIKey()
	if omdbAPIKey == "" {
		return c.Status(fiber.StatusServiceUnavailable).JSON(fiber.Map{
			"Response": "False",
			"Error":    "OMDB API key not configured",
		})
	}

	// Normalize IMDB ID (remove tt prefix if present)
	normalizedID := imdbID
	if len(normalizedID) > 2 && normalizedID[:2] == "tt" {
		normalizedID = normalizedID[2:]
	}

	url := fmt.Sprintf("http://www.omdbapi.com/?i=tt%s&apikey=%s", normalizedID, omdbAPIKey)

	log.Debugf("OMDBHandler: Fetching IMDB data for %s from OMDB API", imdbID)

	// Create HTTP client with timeout
	client := &http.Client{
		Timeout: 15 * time.Second,
	}

	resp, err := client.Get(url)
	if err != nil {
		log.Errorf("OMDBHandler: Failed to fetch IMDB data for %s: %v", imdbID, err)
		return c.Status(fiber.StatusBadGateway).JSON(fiber.Map{
			"Response": "False",
			"Error":    "Failed to connect to OMDB API",
		})
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		log.Debugf("OMDBHandler: OMDB API returned status %d for %s", resp.StatusCode, imdbID)
		return c.Status(fiber.StatusBadGateway).JSON(fiber.Map{
			"Response": "False",
			"Error":    fmt.Sprintf("OMDB API returned status %d", resp.StatusCode),
		})
	}

	var omdbResponse map[string]interface{}
	if err := json.NewDecoder(resp.Body).Decode(&omdbResponse); err != nil {
		log.Errorf("OMDBHandler: Failed to parse OMDB response for %s: %v", imdbID, err)
		return c.Status(fiber.StatusBadGateway).JSON(fiber.Map{
			"Response": "False",
			"Error":    "Failed to parse OMDB API response",
		})
	}

	// Check if OMDB returned an error
	if response, ok := omdbResponse["Response"].(string); ok && response == "False" {
		if errorMsg, ok := omdbResponse["Error"].(string); ok {
			log.Debugf("OMDBHandler: OMDB API error for %s: %s", imdbID, errorMsg)
			return c.JSON(omdbResponse)
		}
	}

	log.Debugf("OMDBHandler: Successfully fetched IMDB data for %s", imdbID)
	return c.JSON(omdbResponse)
}

