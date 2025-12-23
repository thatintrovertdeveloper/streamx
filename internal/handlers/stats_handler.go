package handlers

import (
	"encoding/json"
	"strings"
	"time"

	"github.com/gofiber/fiber/v2"
	"gitlab.com/dx616b/streamx/internal/database"
	"gitlab.com/dx616b/streamx/internal/utils"
	log "gitlab.com/dx616b/streamx/internal/logging"
)

// StatsHandler handles statistics and analytics endpoints
type StatsHandler struct {
	database *database.Database
}

// NewStatsHandler creates a new stats handler
func NewStatsHandler(db *database.Database) *StatsHandler {
	return &StatsHandler{
		database: db,
	}
}

// DatabaseAnalytics represents aggregated analytics data
type DatabaseAnalytics struct {
	IndexerDistribution  []IndexerCount   `json:"indexer_distribution"`
	QualityDistribution  []QualityCount    `json:"quality_distribution"`
	ResolutionDistribution []QualityCount   `json:"resolution_distribution"`
	ContentTypeStats     ContentTypeStats  `json:"content_type_stats"`
	YearDistribution     []YearCount       `json:"year_distribution"`
	MonthlyGrowth        []MonthlyGrowth   `json:"monthly_growth"`
	QualitySeeders       []QualitySeeders  `json:"quality_seeders"`
}

type IndexerCount struct {
	IndexerName string `json:"indexer_name"`
	Count       int    `json:"count"`
	Percentage  float64 `json:"percentage"`
}

type QualityCount struct {
	Quality    string  `json:"quality"`
	Count      int     `json:"count"`
	Percentage float64 `json:"percentage"`
}

type ContentTypeStats struct {
	Movies int `json:"movies"`
	Series int `json:"series"`
}

type YearCount struct {
	Year       int     `json:"year"`
	Count      int     `json:"count"`
	Percentage float64 `json:"percentage"`
	Movies     int     `json:"movies,omitempty"`
	Series     int     `json:"series,omitempty"`
}

type MonthlyGrowth struct {
	Month string `json:"month"`
	Count int    `json:"count"`
}

type QualitySeeders struct {
	Quality      string  `json:"quality"`
	AvgSeeders   float64 `json:"avg_seeders"`
	MaxSeeders   int     `json:"max_seeders"`
	TotalTorrents int    `json:"total_torrents"`
}

// HandleGetDatabaseAnalytics returns comprehensive database analytics
func (h *StatsHandler) HandleGetDatabaseAnalytics(c *fiber.Ctx) error {
	if h == nil || h.database == nil {
		return c.Status(503).JSON(fiber.Map{
			"error": "database unavailable",
		})
	}

	// Get timeframe parameter (day, month, year)
	timeframe := c.Query("timeframe", "day")
	// Get force parameter to bypass cache
	forceRefresh := c.Query("force", "false") == "true"

	// Check cache first (unless force refresh)
	cacheKey := "analytics_" + timeframe
	if !forceRefresh {
		cachedData, cachedAt, err := h.database.GetMetadataWithTimestamp(cacheKey)
		if err == nil {
			var cachedAnalytics DatabaseAnalytics
			if json.Unmarshal(cachedData, &cachedAnalytics) == nil {
				log.Debugf("Stats: Returning cached analytics (age: %v)", time.Since(cachedAt))
				return c.JSON(fiber.Map{
					"status": "success",
					"data":   cachedAnalytics,
				})
			}
		}
	} else {
		log.Debugf("Stats: Force refresh requested, bypassing cache")
	}

	analytics := DatabaseAnalytics{}

	// Get indexer distribution from ALL torrent_cache entries
	// Parse the torrents JSON from every cache entry to get accurate counts
	indexerMap := make(map[string]int)
	var totalIndexerCount int
	
	// Get all cache entries (no limit - we need all of them for accurate stats)
	torrentRows, err := h.database.Query(`
		SELECT torrents FROM torrent_cache WHERE scope = 'global'
	`)
	if err == nil {
		defer torrentRows.Close()
		processedEntries := 0
		for torrentRows.Next() {
			var torrentsData []byte
			if err := torrentRows.Scan(&torrentsData); err == nil {
				var arr []interface{}
				// Try to unmarshal as array first
				if err := json.Unmarshal(torrentsData, &arr); err == nil {
					// It's an array of records
					for _, it := range arr {
						m, ok := it.(map[string]interface{})
						if !ok {
							continue
						}
						if t, ok := m["Torrent"].(map[string]interface{}); ok {
							if indexerName, ok := t["indexer"].(string); ok && indexerName != "" {
								indexerMap[indexerName]++
								totalIndexerCount++
							}
						}
					}
				} else {
					// Try as wrapped object with "records" key
					var wrapper map[string]interface{}
					if err2 := json.Unmarshal(torrentsData, &wrapper); err2 == nil {
						if rec, ok := wrapper["records"].([]interface{}); ok {
							for _, it := range rec {
								m, ok := it.(map[string]interface{})
								if !ok {
									continue
								}
								if t, ok := m["Torrent"].(map[string]interface{}); ok {
									if indexerName, ok := t["indexer"].(string); ok && indexerName != "" {
										indexerMap[indexerName]++
										totalIndexerCount++
									}
								}
							}
						}
					}
				}
				processedEntries++
			}
		}
		log.Debugf("Stats: Processed %d cache entries for indexer distribution", processedEntries)
	} else {
		log.Warnf("Failed to get indexer distribution from torrent_cache: %v", err)
	}

	// Convert to slice and calculate percentages
	indexerDist := make([]IndexerCount, 0, len(indexerMap))
	for name, count := range indexerMap {
		percentage := 0.0
		if totalIndexerCount > 0 {
			percentage = float64(count) / float64(totalIndexerCount) * 100
		}
		indexerDist = append(indexerDist, IndexerCount{
			IndexerName: name,
			Count:       count,
			Percentage:  percentage,
		})
	}
	// Sort by count descending
	for i := 0; i < len(indexerDist)-1; i++ {
		for j := i + 1; j < len(indexerDist); j++ {
			if indexerDist[i].Count < indexerDist[j].Count {
				indexerDist[i], indexerDist[j] = indexerDist[j], indexerDist[i]
			}
		}
	}
	analytics.IndexerDistribution = indexerDist

	// Get quality distribution (source type: BluRay, WEB-DL, HDTV, etc.) from ALL torrents
	qualityMap := make(map[string]int)
	var totalQualityCount int

	// Language codes and names to exclude from quality distribution
	excludedFromQuality := map[string]bool{
		"fr": true, "french": true, "en": true, "english": true,
		"es": true, "spanish": true, "de": true, "german": true,
		"it": true, "italian": true, "pt": true, "portuguese": true,
		"ru": true, "russian": true, "ja": true, "japanese": true,
		"ko": true, "korean": true, "zh": true, "chinese": true,
		"nl": true, "dutch": true, "pl": true, "polish": true,
		"sv": true, "swedish": true, "da": true, "danish": true,
		"no": true, "norwegian": true, "fi": true, "finnish": true,
		"tr": true, "turkish": true, "ar": true, "arabic": true,
		"he": true, "hebrew": true, "hi": true, "hindi": true,
		"th": true, "thai": true, "vi": true, "vietnamese": true,
		"cs": true, "czech": true, "hu": true, "hungarian": true,
		"ro": true, "romanian": true, "el": true, "greek": true,
		"bg": true, "bulgarian": true, "hr": true, "croatian": true,
		"sk": true, "slovak": true, "sl": true, "slovenian": true,
		"et": true, "estonian": true, "lv": true, "latvian": true,
		"lt": true, "lithuanian": true, "uk": true, "ukrainian": true,
	}

	// Get resolution distribution (720p, 1080p, 4K, etc.) from ALL torrents
	resolutionMap := make(map[string]int)
	var totalResolutionCount int

	// Parse all torrents from all cache entries to get accurate quality and resolution counts
	qualityTorrentRows, err := h.database.Query(`
		SELECT torrents FROM torrent_cache WHERE scope = 'global'
	`)
	if err == nil {
		defer qualityTorrentRows.Close()
		for qualityTorrentRows.Next() {
			var torrentsData []byte
			if err := qualityTorrentRows.Scan(&torrentsData); err == nil {
				var arr []interface{}
				// Try to unmarshal as array first
				if err := json.Unmarshal(torrentsData, &arr); err == nil {
					// It's an array of records
					for _, it := range arr {
						m, ok := it.(map[string]interface{})
						if !ok {
							continue
						}
						// Get quality and resolution separately from TitleInfo
						if ti, ok := m["TitleInfo"].(map[string]interface{}); ok {
							// Quality (source type: BluRay, WEB-DL, HDTV, etc.)
							if q, ok := ti["Quality"].(string); ok && q != "" {
								// Exclude language codes and names from quality distribution
								qLower := strings.ToLower(q)
								if !excludedFromQuality[qLower] {
									normalizedQ := utils.NormalizeQualitySource(q)
									qualityMap[normalizedQ]++
									totalQualityCount++
								}
							}
							// Resolution (720p, 1080p, 4K, etc.)
							if res, ok := ti["Resolution"].(float64); ok && res > 0 {
								resolution := utils.FormatResolution(int(res))
								if resolution != "" {
									resolutionMap[resolution]++
									totalResolutionCount++
								}
							}
						}
					}
				} else {
					// Try as wrapped object with "records" key
					var wrapper map[string]interface{}
					if err2 := json.Unmarshal(torrentsData, &wrapper); err2 == nil {
						if rec, ok := wrapper["records"].([]interface{}); ok {
							for _, it := range rec {
								m, ok := it.(map[string]interface{})
								if !ok {
									continue
								}
								// Get quality and resolution separately from TitleInfo
								if ti, ok := m["TitleInfo"].(map[string]interface{}); ok {
									// Quality (source type: BluRay, WEB-DL, HDTV, etc.)
									if q, ok := ti["Quality"].(string); ok && q != "" {
										// Exclude language codes and names from quality distribution
										qLower := strings.ToLower(q)
										if !excludedFromQuality[qLower] {
											normalizedQ := utils.NormalizeQualitySource(q)
											qualityMap[normalizedQ]++
											totalQualityCount++
										}
									}
									// Resolution (720p, 1080p, 4K, etc.)
									if res, ok := ti["Resolution"].(float64); ok && res > 0 {
										resolution := utils.FormatResolution(int(res))
										if resolution != "" {
											resolutionMap[resolution]++
											totalResolutionCount++
										}
									}
								}
							}
						}
					}
				}
			}
		}
		log.Debugf("Stats: Processed all cache entries for quality and resolution distribution")
	} else {
		log.Warnf("Failed to get quality/resolution distribution from torrent_cache: %v", err)
	}

	// Convert quality to slice and calculate percentages
	qualityDist := make([]QualityCount, 0, len(qualityMap))
	for quality, count := range qualityMap {
		percentage := 0.0
		if totalQualityCount > 0 {
			percentage = float64(count) / float64(totalQualityCount) * 100
		}
		qualityDist = append(qualityDist, QualityCount{
			Quality:    quality,
			Count:      count,
			Percentage: percentage,
		})
	}
	// Sort by count descending
	for i := 0; i < len(qualityDist)-1; i++ {
		for j := i + 1; j < len(qualityDist); j++ {
			if qualityDist[i].Count < qualityDist[j].Count {
				qualityDist[i], qualityDist[j] = qualityDist[j], qualityDist[i]
			}
		}
	}
	analytics.QualityDistribution = qualityDist

	// Convert resolution to slice and calculate percentages
	resolutionDist := make([]QualityCount, 0, len(resolutionMap))
	for resolution, count := range resolutionMap {
		percentage := 0.0
		if totalResolutionCount > 0 {
			percentage = float64(count) / float64(totalResolutionCount) * 100
		}
		resolutionDist = append(resolutionDist, QualityCount{
			Quality:    resolution,
			Count:      count,
			Percentage: percentage,
		})
	}
	// Sort by count descending
	for i := 0; i < len(resolutionDist)-1; i++ {
		for j := i + 1; j < len(resolutionDist); j++ {
			if resolutionDist[i].Count < resolutionDist[j].Count {
				resolutionDist[i], resolutionDist[j] = resolutionDist[j], resolutionDist[i]
			}
		}
	}
	analytics.ResolutionDistribution = resolutionDist

	// Get content type stats
	var movieCount, seriesCount int
	h.database.QueryRow(`
		SELECT COUNT(DISTINCT imdb_id) 
		FROM torrent_cache 
		WHERE scope = 'global' AND content_type = 'movie'
	`).Scan(&movieCount)
	h.database.QueryRow(`
		SELECT COUNT(DISTINCT imdb_id) 
		FROM torrent_cache 
		WHERE scope = 'global' AND content_type = 'series'
	`).Scan(&seriesCount)
	analytics.ContentTypeStats = ContentTypeStats{
		Movies: movieCount,
		Series: seriesCount,
	}

	// Get year distribution - separate for movies and series
	// For movies: release year
	// For series: start year (first aired year)
	movieYearMap := make(map[int]int)
	seriesYearMap := make(map[int]int)
	var totalMovieYearCount, totalSeriesYearCount int
	
	// Movies year distribution
	movieYearRows, err := h.database.Query(`
		SELECT year, COUNT(DISTINCT imdb_id) as count 
		FROM torrent_cache 
		WHERE scope = 'global' AND year > 0 AND content_type = 'movie'
		GROUP BY year 
		ORDER BY year DESC
	`)
	if err == nil {
		defer movieYearRows.Close()
		for movieYearRows.Next() {
			var year, count int
			if err := movieYearRows.Scan(&year, &count); err == nil {
				movieYearMap[year] = count
				totalMovieYearCount += count
			}
		}
	}
	
	// Series year distribution (start year)
	seriesYearRows, err := h.database.Query(`
		SELECT year, COUNT(DISTINCT imdb_id) as count 
		FROM torrent_cache 
		WHERE scope = 'global' AND year > 0 AND content_type = 'series'
		GROUP BY year 
		ORDER BY year DESC
	`)
	if err == nil {
		defer seriesYearRows.Close()
		for seriesYearRows.Next() {
			var year, count int
			if err := seriesYearRows.Scan(&year, &count); err == nil {
				seriesYearMap[year] = count
				totalSeriesYearCount += count
			}
		}
	}
	
	// Combine for overall year distribution (using distinct imdb_id counts)
	yearMap := make(map[int]int)
	var totalYearCount int
	for year, count := range movieYearMap {
		yearMap[year] += count
		totalYearCount += count
	}
	for year, count := range seriesYearMap {
		yearMap[year] += count
		totalYearCount += count
	}

	// Convert to slice and calculate percentages (limit to top 20 years)
	yearDist := make([]YearCount, 0, len(yearMap))
	for year, count := range yearMap {
		percentage := 0.0
		if totalYearCount > 0 {
			percentage = float64(count) / float64(totalYearCount) * 100
		}
		yearDist = append(yearDist, YearCount{
			Year:       year,
			Count:      count,
			Percentage: percentage,
			Movies:     movieYearMap[year],
			Series:     seriesYearMap[year],
		})
	}
	// Sort by count descending and take top 20
	for i := 0; i < len(yearDist)-1; i++ {
		for j := i + 1; j < len(yearDist); j++ {
			if yearDist[i].Count < yearDist[j].Count {
				yearDist[i], yearDist[j] = yearDist[j], yearDist[i]
			}
		}
	}
	if len(yearDist) > 20 {
		yearDist = yearDist[:20]
	}
	analytics.YearDistribution = yearDist

	// Get growth data based on timeframe
	var growthMap map[string]int
	var dateFormat string
	var interval string
	
	switch timeframe {
	case "year":
		dateFormat = "YYYY"
		interval = "10 years"
	case "month":
		dateFormat = "YYYY-MM"
		interval = "12 months"
	default: // day
		dateFormat = "YYYY-MM-DD"
		interval = "30 days"
	}
	
	growthMap = make(map[string]int)
	growthRows, err := h.database.Query(`
		SELECT TO_CHAR(created_at, $1) as period, COUNT(*) as count 
		FROM torrent_cache 
		WHERE scope = 'global' AND created_at >= NOW() - INTERVAL '`+interval+`'
		GROUP BY period 
		ORDER BY period ASC
	`, dateFormat)
	if err == nil {
		defer growthRows.Close()
		for growthRows.Next() {
			var period string
			var count int
			if err := growthRows.Scan(&period, &count); err == nil {
				growthMap[period] = count
			}
		}
	}
	growthData := make([]MonthlyGrowth, 0, len(growthMap))
	for period, count := range growthMap {
		growthData = append(growthData, MonthlyGrowth{
			Month: period,
			Count: count,
		})
	}
	// Sort by period
	for i := 0; i < len(growthData)-1; i++ {
		for j := i + 1; j < len(growthData); j++ {
			if growthData[i].Month > growthData[j].Month {
				growthData[i], growthData[j] = growthData[j], growthData[i]
			}
		}
	}
	analytics.MonthlyGrowth = growthData

	// Get average seeders by quality
	// Note: max_seeders is the maximum seeders among all torrents in a cache entry
	// We calculate: average of max_seeders per quality, weighted by number of cache entries
	qualitySeedersMap := make(map[string]struct {
		sumMaxSeeders   int
		maxSeeders      int
		entryCount      int
		totalTorrents   int
	})
	
	// Normalize quality values to merge duplicates (e.g., "2160p" -> "4K")
	normalizeQuality := func(quality string) string {
		qualityLower := strings.ToLower(strings.TrimSpace(quality))
		// Normalize resolution variations
		switch qualityLower {
		case "2160p", "2160", "4k", "uhd":
			return "4K"
		case "1080p", "1080":
			return "1080p"
		case "720p", "720":
			return "720p"
		case "480p", "480":
			return "480p"
		case "360p", "360":
			return "360p"
		default:
			// Return original if no normalization needed
			return quality
		}
	}
	
	seederRows, err := h.database.Query(`
		SELECT best_quality, max_seeders, torrent_count
		FROM torrent_cache 
		WHERE scope = 'global' AND best_quality IS NOT NULL AND best_quality != '' AND max_seeders > 0
	`)
	if err == nil {
		defer seederRows.Close()
		for seederRows.Next() {
			var quality string
			var maxSeeders, torrentCount int
			if err := seederRows.Scan(&quality, &maxSeeders, &torrentCount); err == nil {
				// Normalize quality to merge duplicates
				normalizedQuality := normalizeQuality(quality)
				entry := qualitySeedersMap[normalizedQuality]
				entry.sumMaxSeeders += maxSeeders
				if maxSeeders > entry.maxSeeders {
					entry.maxSeeders = maxSeeders
				}
				entry.entryCount++
				entry.totalTorrents += torrentCount
				qualitySeedersMap[normalizedQuality] = entry
			}
		}
	}
	qualitySeeders := make([]QualitySeeders, 0, len(qualitySeedersMap))
	for quality, data := range qualitySeedersMap {
		avgSeeders := 0.0
		if data.entryCount > 0 {
			// Average of max_seeders across all cache entries of this quality
			avgSeeders = float64(data.sumMaxSeeders) / float64(data.entryCount)
		}
		qualitySeeders = append(qualitySeeders, QualitySeeders{
			Quality:        quality,
			AvgSeeders:     avgSeeders,
			MaxSeeders:     data.maxSeeders,
			TotalTorrents: data.totalTorrents,
		})
	}
	// Sort by average seeders descending
	for i := 0; i < len(qualitySeeders)-1; i++ {
		for j := i + 1; j < len(qualitySeeders); j++ {
			if qualitySeeders[i].AvgSeeders < qualitySeeders[j].AvgSeeders {
				qualitySeeders[i], qualitySeeders[j] = qualitySeeders[j], qualitySeeders[i]
			}
		}
	}
	analytics.QualitySeeders = qualitySeeders

	// Cache the results
	analyticsData, err := json.Marshal(analytics)
	if err == nil {
		if cacheErr := h.database.SetMetadata(cacheKey, "analytics", analyticsData); cacheErr != nil {
			log.Warnf("Stats: Failed to cache analytics: %v", cacheErr)
		} else {
			log.Debugf("Stats: Cached analytics for timeframe=%s", timeframe)
		}
	}

	return c.JSON(fiber.Map{
		"status": "success",
		"data":   analytics,
	})
}

