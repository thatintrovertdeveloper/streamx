package services

import (
	"strconv"
	"strings"

	log "gitlab.com/dx616b/streamx/internal/logging"
	"gitlab.com/dx616b/streamx/internal/prowlarr"
	"gitlab.com/dx616b/streamx/internal/titleparser"
	"gitlab.com/dx616b/streamx/internal/utils"
)

// FilteringService centralizes filtering and fallback logic for torrents.
// It is intentionally lightweight and stateless so it can be reused across
// request-time pipelines, cache-time processing, and background jobs.

// FilteringService centralizes torrent filtering logic so it can be reused by
// pipelines, caching, and database-level operations.
type FilteringService struct{}

// NewFilteringService creates a new FilteringService instance
func NewFilteringService() *FilteringService {
	return &FilteringService{}
}

// globalMinSeedersProvider returns the current global min seeders when set.
// It is set at startup by the caller (Addon) to avoid coupling FilteringService
// to environment variables and to use the CacheService runtime default.
var globalMinSeedersProvider func() int

// SetGlobalMinSeedersProvider registers a provider function that returns the
// global min seeders value. This allows FilteringService to use CacheService
// runtime default without reading environment variables directly.
func SetGlobalMinSeedersProvider(fn func() int) {
	globalMinSeedersProvider = fn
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
// It replicates the behavior of the previous excludeTorrents helper but as a reusable service.
func (fs *FilteringService) CreateExcludeFilter(userData interface{}) func(r FilterRecord) bool {
	return func(r FilterRecord) bool {
		// Minimal defensive checks
		if r == nil || r.GetTorrent() == nil || r.GetTitleInfo() == nil {
			return true
		}

		// Extract user preferences (best-effort)
		ud, ok := userData.(interface {
			GetMinResolution() string
			GetMaxResolution() string
			GetMinSize() string
			GetMaxSize() string
			GetExcludedQualities() string
		})
		if !ok {
			// No user data -> do not exclude
			return false
		}

		minRes, _ := strconv.Atoi(ud.GetMinResolution())
		maxRes, _ := strconv.Atoi(ud.GetMaxResolution())
		minSizeGB, _ := strconv.ParseFloat(ud.GetMinSize(), 64)
		maxSizeGB, _ := strconv.ParseFloat(ud.GetMaxSize(), 64)
		// Determine minSeeders using the registered global provider only.
		// If no provider is registered, fall back to a safe default of 1.
		minSeeders := 1
		if globalMinSeedersProvider != nil {
			if g := globalMinSeedersProvider(); g >= 0 {
				minSeeders = g
			}
		}

		if minRes <= 0 {
			minRes = 480
		}
		if maxRes <= 0 {
			maxRes = 2160
		}
		if minSizeGB <= 0 {
			minSizeGB = 0.1
		}
		if maxSizeGB <= 0 {
			maxSizeGB = 30.0
		}
		if minSeeders < 0 {
			minSeeders = 1
		}

		minSizeBytes := uint64(minSizeGB * 1024 * 1024 * 1024)
		maxSizeBytes := uint64(maxSizeGB * 1024 * 1024 * 1024)

		torrent := r.GetTorrent()
		titleInfo := r.GetTitleInfo()

		// Avoided qualities
		titleLower := strings.ToLower(torrent.Title)
		for _, q := range []string{"cam", "camrip", "telesync", "tsrip", "hdcam", "tc", "ppvrip", "r5", "vhsscr"} {
			if strings.Contains(titleLower, q) {
				return true
			}
		}
		if ud != nil && ud.GetExcludedQualities() != "" {
			for _, q := range strings.Split(strings.ToLower(ud.GetExcludedQualities()), ",") {
				q = strings.TrimSpace(q)
				if q != "" && strings.Contains(titleLower, q) {
					return true
				}
			}
		}

		// Size
		if uint64(torrent.Size) < minSizeBytes || uint64(torrent.Size) > maxSizeBytes {
			return true
		}

		// Resolution
		res := titleInfo.Resolution
		if res == 0 {
			res = 1080 // default assumption for unknown
		}
		if res < minRes || res > maxRes {
			return true
		}

		// Seeders
		if int(torrent.Seeders) < minSeeders {
			return true
		}

		// Year tolerance – allow ±1 year (left for higher-level checks)

		// Series-specific checks are handled elsewhere (SeriesService)

		// Score-based filtering: allow configuration via env var FILTER_MIN_SCORE
		// When set, records with quality score below this threshold are excluded.
		// Prefer user-level MinScore if provided
		minScore := 30.0
		if udv, ok := userData.(interface{ GetMinScore() string }); ok {
			if s := strings.TrimSpace(udv.GetMinScore()); s != "" {
				if f, err := strconv.ParseFloat(s, 64); err == nil {
					minScore = f
				}
			}
		} else if v := getenvFloat("FILTER_MIN_SCORE"); v >= 0 {
			minScore = v
		}

		var score float64
		if r.GetContentType() == "series" {
			season := r.GetRequestedSeason()
			episode := r.GetRequestedEpisode()
			score = utils.CalculateSeriesQualityScore(r, season, episode)
		} else {
			score = utils.CalculateQualityScore(r)
		}

		if score < minScore {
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
	v := strings.TrimSpace(getenv(key))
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
// season/episode matches when `contentID` encodes them as "ttXXXX:season:episode".
func (fs *FilteringService) FallbackTop(records []FilterRecord, contentType, contentID string, max int) []FilterRecord {
	if max <= 0 {
		max = 5
	}
	if len(records) == 0 {
		return records
	}

	if contentType == "series" {
		parts := strings.Split(contentID, ":")
		if len(parts) >= 3 {
			if season, err := strconv.Atoi(parts[1]); err == nil {
				if episode, err := strconv.Atoi(parts[2]); err == nil {
					// Convert to interface expected by utils.SortBySeriesQualityScore
					typed := make([]utils.StreamRecordForSorting, 0, len(records))
					for _, r := range records {
						typed = append(typed, r)
					}
					sorted := utils.SortBySeriesQualityScore(typed, season, episode)
					if len(sorted) > max {
						return convertBack(sorted[:max])
					}
					return convertBack(sorted)
				}
			}
		}
	}

	typed := make([]utils.StreamRecordForSorting, 0, len(records))
	for _, r := range records {
		typed = append(typed, r)
	}
	sorted := utils.SortByQualityScore(typed)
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
