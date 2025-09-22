package services

import (
    "encoding/json"
    "fmt"
    "net/url"

    "gitlab.com/dx616b/streamx/internal/cinemeta"
    "gitlab.com/dx616b/streamx/internal/database"
    "gitlab.com/dx616b/streamx/internal/model"
    "github.com/gofiber/fiber/v2"
    "github.com/gofiber/fiber/v2/log"
)

// MetadataService handles CineMeta integration and metadata processing
type MetadataService struct {
	cinemetaClient *cinemeta.CineMeta
	database       *database.Database
}

// NewMetadataService creates a new metadata service instance
func NewMetadataService(db *database.Database) *MetadataService {
	return &MetadataService{
		cinemetaClient: cinemeta.New(),
		database:       db,
	}
}

// FetchMetaInfo retrieves metadata for a content item, checking cache first
func (ms *MetadataService) FetchMetaInfo(contentType, contentID string) (*model.MetaInfo, error) {
    // Ensure we always attempt to use a decoded contentID when accessing CineMeta and cache
    log.Infof("MetadataService: Fetching metadata for %s ID: %s", contentType, contentID)

    // Attempt to URL-decode the provided contentID to be resilient against encoded IDs
    decodedID := contentID
    if u, err := url.QueryUnescape(contentID); err == nil {
        decodedID = u
        if decodedID != contentID {
            log.Debugf("MetadataService: Decoded contentID from '%s' to '%s'", contentID, decodedID)
        }
    } else {
        log.Debugf("MetadataService: Failed to decode contentID '%s': %v", contentID, err)
    }

    // Check cache first using the decoded ID
    cachedMeta := ms.getCachedCineMeta(contentType, decodedID)
    if cachedMeta != nil {
        log.Infof("MetadataService: Using cached metadata - %s (%d-%d)", cachedMeta.Name, cachedMeta.FromYear, cachedMeta.ToYear)
        return cachedMeta, nil
    }
	
	var metaInfo *model.MetaInfo
	var err error
	
	// Fetch from CineMeta based on content type
    // Use decoded ID when fetching from CineMeta
    switch contentType {
    case "movie":
        metaInfo, err = ms.cinemetaClient.GetMovieById(decodedID)
    case "series":
        metaInfo, err = ms.cinemetaClient.GetSeriesById(decodedID)
    default:
        return nil, fmt.Errorf("unsupported content type: %s", contentType)
    }
	
	if err != nil {
		log.Warnf("MetadataService: Failed to fetch %s metadata for %s: %v", contentType, contentID, err)
		// Create fallback metadata to allow pipeline to continue
		fallbackMeta := &model.MetaInfo{
			Name:     fmt.Sprintf("Unknown %s", contentType),
			FromYear: 2000,
			ToYear:   2000,
		}
		log.Infof("MetadataService: Using fallback metadata for %s, continuing pipeline", contentID)
		return fallbackMeta, nil
	}

    // Cache the fetched metadata using the decoded ID to avoid storing encoded keys
    ms.cacheCineMeta(contentType, decodedID, metaInfo)
	log.Infof("MetadataService: %s metadata loaded - %s (%d-%d)", contentType, metaInfo.Name, metaInfo.FromYear, metaInfo.ToYear)
	
	return metaInfo, nil
}

// getCachedCineMeta retrieves cached metadata from the database
func (ms *MetadataService) getCachedCineMeta(contentType, contentID string) *model.MetaInfo {
	cacheKey := fmt.Sprintf("cinemeta_%s_%s", contentType, contentID)
	data, err := ms.database.GetMetadata(cacheKey)
	if err != nil {
		return nil
	}
	
	var metaInfo model.MetaInfo
	err = json.Unmarshal(data, &metaInfo)
	if err != nil {
		log.Errorf("MetadataService: Failed to unmarshal cached CineMeta data: %v", err)
		return nil
	}
	
	log.Debugf("MetadataService: Retrieved cached CineMeta data for %s:%s", contentType, contentID)
	return &metaInfo
}

// cacheCineMeta stores metadata in the database cache
func (ms *MetadataService) cacheCineMeta(contentType, contentID string, metaInfo *model.MetaInfo) {
	if metaInfo == nil {
		return
	}
	
	cacheKey := fmt.Sprintf("cinemeta_%s_%s", contentType, contentID)
	data, err := json.Marshal(metaInfo)
	if err != nil {
		log.Errorf("MetadataService: Failed to marshal CineMeta data: %v", err)
		return
	}
	
	err = ms.database.SetMetadata(cacheKey, "cinemeta", data)
	if err != nil {
		log.Errorf("MetadataService: Failed to cache CineMeta data: %v", err)
	} else {
		log.Debugf("MetadataService: Cached CineMeta data for %s:%s", contentType, contentID)
	}
}

// ClearMetadataCache clears all CineMeta entries from the database
func (ms *MetadataService) ClearMetadataCache() {
	ms.database.ClearMetadataByType("cinemeta")
	log.Infof("MetadataService: Cleared CineMeta metadata cache")
}

// GetMetadataStats returns statistics about the metadata cache
func (ms *MetadataService) GetMetadataStats() (map[string]interface{}, error) {
	return ms.database.GetMetadataStats()
}

// HandleMetadataDebug provides debug information about metadata service
func (ms *MetadataService) HandleMetadataDebug(c *fiber.Ctx) error {
	stats, err := ms.GetMetadataStats()
	if err != nil {
		log.Errorf("MetadataService: Failed to get metadata stats: %v", err)
		stats = make(map[string]interface{})
	}
	
	debugInfo := fiber.Map{
		"metadata_service_debug": fiber.Map{
			"service_status": "active",
			"cinemeta_client": fiber.Map{
				"base_url": "https://v3-cinemeta.strem.io",
				"timeout":  "10 seconds",
				"retry_count": 2,
			},
			"cache_stats": stats,
			"cache_type": "cinemeta",
			"features": []string{
				"movie_metadata_fetch",
				"series_metadata_fetch", 
				"fallback_metadata_generation",
				"persistent_sqlite_caching",
				"cache_statistics",
			},
			"supported_content_types": []string{"movie", "series"},
		},
	}
	
	return c.JSON(debugInfo)
}
