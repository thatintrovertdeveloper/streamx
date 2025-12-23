package services

import (
	"fmt"
	"os"
	"regexp"
	"strconv"
	"strings"

	"gitlab.com/dx616b/streamx/internal/config"
	"gitlab.com/dx616b/streamx/internal/database"
	log "gitlab.com/dx616b/streamx/internal/logging"
	"gitlab.com/dx616b/streamx/internal/prowlarr"
	"gitlab.com/dx616b/streamx/internal/titleparser"
	"gitlab.com/dx616b/streamx/internal/utils"
)

// FilteringService centralizes filtering and fallback logic for torrents.
// It is intentionally lightweight and stateless so it can be reused across
// request-time pipelines, cache-time processing, and background jobs.

// FilteringService centralizes torrent filtering logic so it can be reused by
// pipelines, caching, and database-level operations. It also handles ambiguous
// entry detection and conversion as part of content processing.
type FilteringService struct{}

// globalFilteringService is the singleton instance of FilteringService
var globalFilteringService *FilteringService

// tsQualityRegex is a compiled regex for detecting "ts" as a quality indicator
// (standalone, not part of words like "bits"). Compiled once for performance.
var tsQualityRegex = regexp.MustCompile(`\bts\b|\bts\s|\bts\d`)

// telesQualityRegex is a compiled regex for detecting "TELES" as a quality indicator
var telesQualityRegex = regexp.MustCompile(`(?i)\bteles\b`)

// tsStandaloneRegex is a compiled regex for detecting standalone "TS" (case-insensitive)
// as a quality indicator (not part of other words)
// Word boundaries (\b) ensure TS is standalone (not part of words like "bits")
// This is valid Go regex syntax - no lookahead needed
var tsStandaloneRegex = regexp.MustCompile(`(?i)\bts\b`)

// GetFilteringService returns the singleton FilteringService instance
// Since FilteringService is stateless, it's safe to share across all services
func GetFilteringService() *FilteringService {
	if globalFilteringService == nil {
		globalFilteringService = NewFilteringService()
	}
	return globalFilteringService
}

// NewFilteringService creates a new FilteringService instance
// For internal use only - external code should use GetFilteringService()
func NewFilteringService() *FilteringService {
	return &FilteringService{}
}

// No global providers - user config is the single source of truth

// DefaultUserDataAdapter adapts config.UserConfig to the interface expected by FilteringService
type DefaultUserDataAdapter struct {
	config *config.UserConfig
}

func (d *DefaultUserDataAdapter) GetMinResolution() string {
	return strconv.Itoa(d.config.MinResolution)
}

func (d *DefaultUserDataAdapter) GetMaxResolution() string {
	return strconv.Itoa(d.config.MaxResolution)
}

func (d *DefaultUserDataAdapter) GetMinSize() string {
	return strconv.FormatFloat(d.config.MinSizeGB, 'f', 1, 64)
}

func (d *DefaultUserDataAdapter) GetMaxSize() string {
	return strconv.FormatFloat(d.config.MaxSizeGB, 'f', 1, 64)
}

func (d *DefaultUserDataAdapter) GetMinSeeders() string {
	return strconv.Itoa(d.config.MinSeeders)
}

func (d *DefaultUserDataAdapter) GetExcludedQualities() string {
	return d.config.GetExcludedQualitiesString()
}
func (d *DefaultUserDataAdapter) GetPreferredResolution() string {
	return strconv.Itoa(d.config.PreferredResolution)
}

// FilterRecord minimal shape expected by filters
type FilterRecord interface {
	GetTorrent() *prowlarr.Torrent
	GetTitleInfo() *titleparser.MetaInfo
	GetContentType() string
	GetMetaInfoIMDB() uint
	// Requested season/episode for series requests (0 if not applicable)
	GetRequestedSeason() int
	GetRequestedEpisode() int
}

// CreateExcludeFilter returns a function that evaluates whether a record should be excluded
// User config is the single source of truth - no global fallbacks
func (fs *FilteringService) CreateExcludeFilter(userData interface{}) func(r FilterRecord) bool {
	return func(r FilterRecord) bool {
		// Minimal defensive checks - only reject if torrent is missing
		if r == nil || r.GetTorrent() == nil {
			return true
		}

		// Extract user preferences - REQUIRED, no fallbacks
		ud, ok := userData.(interface {
			GetMinResolution() string
			GetMaxResolution() string
			GetMinSize() string
			GetMaxSize() string
			GetMinSeeders() string
			GetExcludedQualities() string
		})
		if !ok {
			// No user data -> reject (user config is required)
			return true
		}

		minRes, _ := strconv.Atoi(ud.GetMinResolution())
		maxRes, _ := strconv.Atoi(ud.GetMaxResolution())
		minSizeGB, _ := strconv.ParseFloat(ud.GetMinSize(), 64)
		maxSizeGB, _ := strconv.ParseFloat(ud.GetMaxSize(), 64)
		minSeeders, _ := strconv.Atoi(ud.GetMinSeeders())

		// Use user config defaults from DefaultUserConfig() if not configured
		if minRes <= 0 {
			minRes = 480 // User config default
		}
		if maxRes <= 0 {
			maxRes = 2160 // User config default
		}
		if minSizeGB <= 0 {
			minSizeGB = 0.5 // User config default (from DefaultUserConfig)
		}
		if maxSizeGB <= 0 {
			maxSizeGB = 25.0 // User config default (from DefaultUserConfig)
		}
		if minSeeders < 0 {
			minSeeders = 1 // User config default
		}

		minSizeBytes := uint64(minSizeGB * 1024 * 1024 * 1024)
		maxSizeBytes := uint64(maxSizeGB * 1024 * 1024 * 1024)

		torrent := r.GetTorrent()
		titleInfo := r.GetTitleInfo()

		// Avoided qualities - use user's configured excluded qualities (single source of truth)
		titleLower := strings.ToLower(torrent.Title)
		if ud != nil && ud.GetExcludedQualities() != "" {
			// Get normalized quality from TitleInfo if available
			var torrentQualityNormalized string
			if titleInfo != nil && titleInfo.Quality != "" {
				torrentQualityNormalized = utils.NormalizeQualitySource(titleInfo.Quality)
			}

			for _, q := range strings.Split(strings.ToLower(ud.GetExcludedQualities()), ",") {
				q = strings.TrimSpace(q)
				if q == "" {
					continue
				}
				normalizedExcludedQ := utils.NormalizeQualitySource(q)

				// Check normalized quality match first (most reliable)
				if torrentQualityNormalized != "" && normalizedExcludedQ == torrentQualityNormalized {
					log.Debugf("FilteringService: Excluded torrent '%s' - matched excluded quality: '%s' (normalized match)", torrent.Title, q)
					return true
				}

				// Handle special cases for telesync variants
				if q == "telesync" || q == "ts" || q == "tsrip" || q == "hdts" {
					// Check for various telesync patterns: TELES, teles, TS, ts, TS-Rip, HDTS, TS-HC, etc.
					if telesQualityRegex.MatchString(titleLower) ||
						tsStandaloneRegex.MatchString(titleLower) ||
						tsQualityRegex.MatchString(titleLower) ||
						strings.Contains(titleLower, "telesync") ||
						strings.Contains(titleLower, "ts-rip") ||
						strings.Contains(titleLower, "tsrip") ||
						strings.Contains(titleLower, "hdts") ||
						strings.Contains(titleLower, "ts-hc") ||
						strings.Contains(titleLower, "ts hc") {
						if !strings.Contains(titleLower, "bits") {
							log.Debugf("FilteringService: Excluded torrent '%s' - matched excluded quality: '%s' (telesync variant)", torrent.Title, q)
							return true
						}
					}
				} else if q == "scr" || q == "screener" {
					// Check for screener patterns
					if strings.Contains(titleLower, "scr") || strings.Contains(titleLower, "screener") {
						log.Debugf("FilteringService: Excluded torrent '%s' - matched excluded quality: '%s'", torrent.Title, q)
						return true
					}
				} else if q == "workprint" || q == "wp" {
					// Check for workprint patterns
					if strings.Contains(titleLower, "workprint") || strings.Contains(titleLower, " wp ") || strings.Contains(titleLower, "-wp") {
						log.Debugf("FilteringService: Excluded torrent '%s' - matched excluded quality: '%s'", torrent.Title, q)
						return true
					}
				} else if strings.Contains(titleLower, q) {
					log.Debugf("FilteringService: Excluded torrent '%s' - matched excluded quality: '%s'", torrent.Title, q)
					return true
				}
			}
		}

		// Size
		if uint64(torrent.Size) < minSizeBytes || uint64(torrent.Size) > maxSizeBytes {
			sizeGB := float64(torrent.Size) / (1024 * 1024 * 1024)
			log.Debugf("FilteringService: Excluded torrent '%s' - size %.2fGB not in range [%.1f-%.1f]GB",
				torrent.Title, sizeGB, minSizeGB, maxSizeGB)
			return true
		}

		// Resolution - check if resolution is in range
		// For unknown resolution (0), allow if other quality indicators are present
		var res int
		if titleInfo != nil {
			res = titleInfo.Resolution
		}

		// Check if we have quality indicators even without explicit resolution
		hasQualityIndicator := false
		if titleInfo != nil {
			// Check for quality keywords in title (titleLower already declared above)
			qualityKeywords := []string{"1080p", "720p", "480p", "4k", "2160p", "bluray", "blu-ray", "web-dl", "webdl", "remux", "hdtv"}
			for _, keyword := range qualityKeywords {
				if strings.Contains(titleLower, keyword) {
					hasQualityIndicator = true
					break
				}
			}
			// Also check TitleInfo quality field
			if titleInfo.Quality != "" {
				hasQualityIndicator = true
			}
		}

		if res == 0 {
			// Unknown resolution - allow if we have quality indicators or good seeders
			if !hasQualityIndicator && torrent.Seeders < 10 {
				log.Debugf("FilteringService: Excluded torrent '%s' - unknown resolution and no quality indicators",
					torrent.Title)
				return true
			}
			// Allow unknown resolution if we have quality indicators or good seeders
			log.Debugf("FilteringService: Allowing torrent '%s' with unknown resolution (has quality indicators or good seeders)",
				torrent.Title)
		} else if res < minRes || res > maxRes {
			log.Debugf("FilteringService: Excluded torrent '%s' - resolution %d not in range [%d-%d]",
				torrent.Title, res, minRes, maxRes)
			return true
		}

		// Seeders
		if int(torrent.Seeders) < minSeeders {
			log.Debugf("FilteringService: Excluded torrent '%s' - seeders %d below minimum %d",
				torrent.Title, torrent.Seeders, minSeeders)
			return true
		}

		// Year tolerance – allow ±1 year (left for higher-level checks)

		// Series-specific checks are handled elsewhere (SeriesService)

		// Score-based filtering: only apply if explicitly configured (user config or env var)
		// Don't apply default minScore here - let final gating handle score filtering
		// This prevents valid records from being filtered out due to score
		var minScore float64 = -1 // -1 means don't apply score filtering here
		if udv, ok := userData.(interface{ GetMinScore() string }); ok {
			if s := strings.TrimSpace(udv.GetMinScore()); s != "" {
				if f, err := strconv.ParseFloat(s, 64); err == nil {
					// Allow negative values or 0 to disable, positive values to enable
					if f >= 0 {
						minScore = f
					} else {
						// Negative value means disabled, keep minScore = -1
						minScore = -1
					}
				}
			}
		} else if v := getenvFloat("FILTER_MIN_SCORE"); v >= 0 {
			minScore = v
		}

		// Get preferred resolution from user config
		preferredResolution := 1080 // Default
		if ud, ok := userData.(interface{ GetPreferredResolution() string }); ok {
			if v := ud.GetPreferredResolution(); v != "" {
				if n, err := strconv.Atoi(v); err == nil && n > 0 {
					preferredResolution = n
				}
			}
		}

		// Calculate score for logging (not for filtering unless explicitly configured)
		var score float64
		if r.GetContentType() == "series" {
			season := r.GetRequestedSeason()
			episode := r.GetRequestedEpisode()
			score = utils.CalculateSeriesQualityScore(r, season, episode, preferredResolution)
		} else {
			score = utils.CalculateQualityScore(r, preferredResolution)
		}

		// Only apply score filtering if explicitly configured (minScore >= 0)
		if minScore >= 0 && score < minScore {
			log.Debugf("FilteringService: excluded by score (%f < %f): %s", score, minScore, torrent.Title)
			return true
		}

		// Default: do not exclude. Log at debug level to avoid noisy output.
		log.Debugf("FilteringService: record passed preliminary checks: %s (score=%f)", torrent.Title, score)
		_ = maxSizeBytes // keep variable used for possible future extensions
		return false
	}
}

// getenvFloat reads an env var and returns float64, or -1 on parse failure/not set
func getenvFloat(key string) float64 {
	v := strings.TrimSpace(os.Getenv(key))
	if v == "" {
		return -1
	}
	f, err := strconv.ParseFloat(v, 64)
	if err != nil {
		return -1
	}
	return f
}

// FallbackTop returns up to `max` best records from the provided list when filters
// would otherwise yield no results. For series requests it prioritizes exact
// season/episode matches when `contentID` encodes them as "ttXXXX_season_episode".
// Always drops 0-seeder entries and excluded qualities even in fallback mode.
// userData is optional - if provided, excluded qualities will be respected.
func (fs *FilteringService) FallbackTop(records []FilterRecord, contentType, contentID string, max int, userData interface{}) []FilterRecord {
	if max <= 0 {
		max = 5
	}
	if len(records) == 0 {
		return records
	}

	// Filter out 0-seeder entries and excluded qualities even in fallback mode
	// This ensures fallback doesn't bypass user's quality preferences
	filteredRecords := make([]FilterRecord, 0, len(records))
	for _, r := range records {
		if r == nil || r.GetTorrent() == nil || r.GetTorrent().Seeders == 0 {
			continue
		}

		// Check for excluded qualities in fallback mode too (respect user's config)
		if userData != nil {
			ud, ok := userData.(interface{ GetExcludedQualities() string })
			if ok && ud.GetExcludedQualities() != "" {
				titleLower := strings.ToLower(r.GetTorrent().Title)
				excluded := false
				excludedQuality := ""

				// Get normalized quality from TitleInfo if available
				var torrentQualityNormalized string
				if r.GetTitleInfo() != nil && r.GetTitleInfo().Quality != "" {
					torrentQualityNormalized = utils.NormalizeQualitySource(r.GetTitleInfo().Quality)
				}

				for _, q := range strings.Split(strings.ToLower(ud.GetExcludedQualities()), ",") {
					q = strings.TrimSpace(q)
					if q == "" {
						continue
					}
					normalizedExcludedQ := utils.NormalizeQualitySource(q)

					// Check normalized quality match first (most reliable)
					if torrentQualityNormalized != "" && normalizedExcludedQ == torrentQualityNormalized {
						excluded = true
						excludedQuality = q
						break
					}

					// Handle special cases for telesync variants
					if q == "telesync" || q == "ts" || q == "tsrip" || q == "hdts" {
						// Check for various telesync patterns: TELES, teles, TS, ts, TS-Rip, HDTS, TS-HC, etc.
						if telesQualityRegex.MatchString(titleLower) ||
							tsStandaloneRegex.MatchString(titleLower) ||
							tsQualityRegex.MatchString(titleLower) ||
							strings.Contains(titleLower, "telesync") ||
							strings.Contains(titleLower, "ts-rip") ||
							strings.Contains(titleLower, "tsrip") ||
							strings.Contains(titleLower, "hdts") ||
							strings.Contains(titleLower, "ts-hc") ||
							strings.Contains(titleLower, "ts hc") {
							if !strings.Contains(titleLower, "bits") {
								excluded = true
								excludedQuality = q
								break
							}
						}
					} else if q == "scr" || q == "screener" {
						// Check for screener patterns
						if strings.Contains(titleLower, "scr") || strings.Contains(titleLower, "screener") {
							excluded = true
							excludedQuality = q
							break
						}
					} else if q == "workprint" || q == "wp" {
						// Check for workprint patterns
						if strings.Contains(titleLower, "workprint") || strings.Contains(titleLower, " wp ") || strings.Contains(titleLower, "-wp") {
							excluded = true
							excludedQuality = q
							break
						}
					} else if strings.Contains(titleLower, q) {
						excluded = true
						excludedQuality = q
						break
					}
				}
				if excluded {
					log.Debugf("FilteringService (fallback): Excluded torrent '%s' - matched excluded quality: '%s'", r.GetTorrent().Title, excludedQuality)
					continue
				}
			}
		}
		filteredRecords = append(filteredRecords, r)
	}

	if len(filteredRecords) == 0 {
		return filteredRecords
	}

	// Get preferred resolution from user config
	preferredResolution := 1080 // Default
	if userData != nil {
		if ud, ok := userData.(interface{ GetPreferredResolution() string }); ok {
			if v := ud.GetPreferredResolution(); v != "" {
				if n, err := strconv.Atoi(v); err == nil && n > 0 {
					preferredResolution = n
				}
			}
		}
	}

	if contentType == "series" {
		_, season, episode, ok := utils.ParseContentID(contentID)
		if ok {
			// Convert to interface expected by utils.SortBySeriesQualityScore
			typed := make([]utils.StreamRecordForSorting, 0, len(filteredRecords))
			for _, r := range filteredRecords {
				typed = append(typed, r)
			}
			sorted := utils.SortBySeriesQualityScore(typed, season, episode, preferredResolution)
			if len(sorted) > max {
				return convertBack(sorted[:max])
			}
			return convertBack(sorted)
		}
	}

	typed := make([]utils.StreamRecordForSorting, 0, len(filteredRecords))
	for _, r := range filteredRecords {
		typed = append(typed, r)
	}
	sorted := utils.SortByQualityScore(typed, preferredResolution)
	if len(sorted) > max {
		return convertBack(sorted[:max])
	}
	return convertBack(sorted)
}

// convertBack converts slice of StreamRecordForSorting back to FilterRecord
func convertBack(in []utils.StreamRecordForSorting) []FilterRecord {
	out := make([]FilterRecord, 0, len(in))
	for _, v := range in {
		if fr, ok := v.(FilterRecord); ok {
			out = append(out, fr)
		}
	}
	return out
}

// Ambiguous Entry Handling Methods

// IsAmbiguousEntry checks if a cache key represents an ambiguous entry (movie or series)
func (fs *FilteringService) IsAmbiguousEntry(cacheKey string) bool {
	// Check for ambiguous series entries: series_ttXXXXXXX (no season_episode)
	if fs.IsAmbiguousSeriesEntry(cacheKey) {
		return true
	}

	// Check for ambiguous movie entries: just IMDB ID without movie_ prefix
	if fs.IsAmbiguousMovieEntry(cacheKey) {
		return true
	}

	// Check for malformed IMDB ID entries
	if fs.IsMalformedIMDBEntry(cacheKey) {
		return true
	}

	return false
}

// IsAmbiguousSeriesEntry checks if a cache key represents an ambiguous series entry
func (fs *FilteringService) IsAmbiguousSeriesEntry(cacheKey string) bool {
	// Ambiguous series entries have format: series_ttXXXXXXX (no season_episode)
	// Episode-specific entries have format: series_ttXXXXXXX_season_episode
	parts := strings.Split(cacheKey, "_")
	return len(parts) == 2 && parts[0] == "series" && strings.HasPrefix(parts[1], "tt")
}

// IsAmbiguousMovieEntry checks if a cache key represents an ambiguous movie entry
func (fs *FilteringService) IsAmbiguousMovieEntry(cacheKey string) bool {
	// Ambiguous movie entries: just IMDB ID without movie_ prefix
	// Normal movie entries: movie_ttXXXXXXX
	// IMDB ID format: tt + at least 7 digits
	if strings.HasPrefix(cacheKey, "tt") && len(cacheKey) >= 9 && !strings.Contains(cacheKey, "_") {
		// Check if it's a valid IMDB ID format (tt + 7+ digits)
		if len(cacheKey) >= 9 && strings.HasPrefix(cacheKey, "tt") {
			// Check if remaining characters are all digits
			remaining := cacheKey[2:]
			for _, char := range remaining {
				if char < '0' || char > '9' {
					return false
				}
			}
			return true
		}
	}
	return false
}

// IsMalformedIMDBEntry checks if a cache key contains a malformed IMDB ID
func (fs *FilteringService) IsMalformedIMDBEntry(cacheKey string) bool {
	// Extract IMDB ID from cache key
	imdbID := fs.ExtractIMDBIDFromCacheKey(cacheKey)
	if imdbID == "" {
		return false
	}

	// Check if the IMDB ID is malformed (not tt + 7 digits)
	return utils.IsMalformedIMDBID(imdbID)
}

// IsUnfixableIMDBID checks if an IMDB ID is unfixable (contains letters or other invalid characters)
func (fs *FilteringService) IsUnfixableIMDBID(imdbID string) bool {
	if imdbID == "" {
		return true
	}

	// Extract digits to check if we have 7-8 digits
	digits := regexp.MustCompile(`\d+`).FindString(imdbID)
	if len(digits) < 7 || len(digits) > 8 {
		return true // Wrong number of digits, unfixable
	}

	// Check if it contains letters or other non-digit characters after "tt"
	if !strings.HasPrefix(imdbID, "tt") {
		return false // Let the normalizer handle missing "tt" prefix
	}

	// Check if there are any non-digit characters after "tt"
	remaining := imdbID[2:]
	for _, char := range remaining {
		if char < '0' || char > '9' {
			// Check if it's just extra characters after a valid IMDB ID
			if len(digits) >= 7 && len(digits) <= 8 {
				return false // Can be fixed by removing extra characters
			}
			return true // Contains letters or other invalid characters
		}
	}

	return false // Only digits and correct length, can be fixed
}

// FixMalformedIMDBID attempts to fix a malformed IMDB ID (only for fixable cases)
func (fs *FilteringService) FixMalformedIMDBID(imdbID string) (string, error) {
	if utils.IsValidIMDBID(imdbID) {
		return imdbID, nil // Already valid
	}

	// Don't try to fix unfixable IMDB IDs
	if fs.IsUnfixableIMDBID(imdbID) {
		return "", fmt.Errorf("IMDB ID %s is unfixable (contains letters or invalid characters)", imdbID)
	}

	// Try to normalize the malformed IMDB ID
	normalized, err := utils.NormalizeIMDBID(imdbID)
	if err != nil {
		return "", fmt.Errorf("cannot fix malformed IMDB ID %s: %w", imdbID, err)
	}

	return normalized, nil
}

// ExtractIMDBIDFromCacheKey extracts the IMDB ID from a cache key
func (fs *FilteringService) ExtractIMDBIDFromCacheKey(cacheKey string) string {
	// Handle series cache keys: series_ttXXXXXXX or series_ttXXXXXXX_season_episode
	parts := strings.Split(cacheKey, "_")
	if len(parts) >= 2 && parts[0] == "series" {
		return parts[1]
	}

	// Handle movie cache keys: movie_ttXXXXXXX
	if len(parts) >= 2 && parts[0] == "movie" {
		return parts[1]
	}

	// Handle ambiguous movie entries: just ttXXXXXXX
	if fs.IsAmbiguousMovieEntry(cacheKey) {
		return cacheKey
	}

	// Handle standalone IMDB IDs that might be malformed
	if strings.HasPrefix(cacheKey, "tt") && !strings.Contains(cacheKey, "_") {
		return cacheKey
	}

	return ""
}

// ShouldConvertAmbiguousEntry determines if an ambiguous entry should be converted
func (fs *FilteringService) ShouldConvertAmbiguousEntry(db *database.Database, imdbID string, contentType string) bool {
	if db == nil {
		return false
	}

	switch contentType {
	case "series":
		// For series: Check if episode-specific entries already exist
		var episodeCount int
		query := `SELECT COUNT(*) FROM torrent_cache WHERE imdb_id = $1 AND dimension = 'episode' AND scope = 'global'`
		err := db.QueryRow(query, imdbID).Scan(&episodeCount)
		if err != nil {
			log.Warnf("FilteringService: Failed to check episodes for %s: %v", imdbID, err)
			return false
		}
		// Only convert if no episode-specific entries exist
		return episodeCount == 0
	case "movie":
		// For movies: Check if proper movie cache entry already exists
		var movieCount int
		query := `SELECT COUNT(*) FROM torrent_cache WHERE cache_key = $1 AND scope = 'global'`
		properCacheKey := fmt.Sprintf("movie_%s", imdbID)
		err := db.QueryRow(query, properCacheKey).Scan(&movieCount)
		if err != nil {
			log.Warnf("FilteringService: Failed to check movie cache for %s: %v", imdbID, err)
			return false
		}
		// Only convert if no proper movie cache entry exists
		return movieCount == 0
	default:
		// Unknown content type
		return false
	}
}

// ProcessAmbiguousEntries processes ambiguous entries (movies and series) during cache optimization
func (fs *FilteringService) ProcessAmbiguousEntries(db *database.Database, episodeDiscoveryService *EpisodeDiscoveryService, convertLimit int) int {
	if db == nil {
		return 0
	}

	convertCount := 0

	// Find all ambiguous entries (both movies and series)
	query := `
		SELECT cache_key, imdb_id, title, content_type
		FROM torrent_cache
		WHERE scope = 'global'
		  AND (
		    (content_type = 'series' AND dimension = 'series' AND cache_key NOT LIKE 'series_%_%_%')
		    OR
		    (content_type = 'movie' AND cache_key NOT LIKE 'movie_%')
		  )
	`

	rows, err := db.Query(query)
	if err != nil {
		log.Errorf("FilteringService: Failed to query ambiguous entries: %v", err)
		return 0
	}
	defer rows.Close()

	for rows.Next() && convertCount < convertLimit {
		var cacheKey, imdbID, title, contentType string
		if err := rows.Scan(&cacheKey, &imdbID, &title, &contentType); err != nil {
			log.Errorf("FilteringService: Failed to scan ambiguous entry: %v", err)
			continue
		}

		// Check if this ambiguous entry should be converted
		if fs.ShouldConvertAmbiguousEntry(db, imdbID, contentType) {
			if contentType == "series" && episodeDiscoveryService != nil {
				log.Debugf("FilteringService: Converting ambiguous series entry %s (no episode entries exist)", imdbID)

				stats, err := episodeDiscoveryService.ConvertAmbiguousCacheEntries(imdbID)
				if err != nil {
					log.Warnf("FilteringService: ConvertAmbiguousCacheEntries failed for %s: %v", imdbID, err)
				} else {
					log.Infof("FilteringService: ConvertAmbiguousCacheEntries for %s -> %+v", imdbID, stats)
					convertCount++
				}
			} else if contentType == "movie" {
				log.Debugf("FilteringService: Converting ambiguous movie entry %s to proper format", imdbID)

				// For movies, we need to migrate the cache key from ttXXXXXXX to movie_ttXXXXXXX
				// This is a simpler operation than series conversion
				err := fs.convertAmbiguousMovieEntry(db, cacheKey, imdbID)
				if err != nil {
					log.Warnf("FilteringService: Failed to convert ambiguous movie entry %s: %v", imdbID, err)
				} else {
					log.Infof("FilteringService: Successfully converted ambiguous movie entry %s", imdbID)
					convertCount++
				}
			}
		} else {
			log.Debugf("FilteringService: Skipping ambiguous entry %s (already has proper entries)", imdbID)
		}
	}

	return convertCount
}

// convertAmbiguousMovieEntry converts an ambiguous movie entry to proper format
func (fs *FilteringService) convertAmbiguousMovieEntry(db *database.Database, oldCacheKey, imdbID string) error {
	// Get the data from the old cache key
	data, err := db.GetTorrentResults(oldCacheKey)
	if err != nil {
		return fmt.Errorf("failed to get data from old cache key %s: %w", oldCacheKey, err)
	}

	// Create the new proper cache key
	newCacheKey := fmt.Sprintf("movie_%s", imdbID)

	// Store the data under the new cache key
	err = db.SetTorrentResults(newCacheKey, imdbID, "Movie", "movie", data)
	if err != nil {
		return fmt.Errorf("failed to set data for new cache key %s: %w", newCacheKey, err)
	}

	// PostgreSQL handles WAL automatically
	log.Debug("FilteringService: PostgreSQL handles WAL management automatically")

	// Remove the old cache key
	err = db.ClearTorrentCache(oldCacheKey)
	if err != nil {
		log.Warnf("FilteringService: Failed to clear old cache key %s: %v", oldCacheKey, err)
		// Don't return error here as the conversion was successful
	}

	return nil
}
