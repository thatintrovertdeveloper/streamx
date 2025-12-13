package services

import (
	"fmt"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/adrg/strutil/metrics"
	log "gitlab.com/dx616b/streamx/internal/logging"
)

// SeriesService centralizes season/episode and title matching logic for series
type SeriesService struct {
	// thresholds can be extended/configured later
	diffThreshold    int
	episodeDiscovery *EpisodeDiscoveryService
	coverageService  *EpisodeCoverageService
	verboseDebug     bool
}

// NewSeriesService creates a new SeriesService with sane defaults
func NewSeriesService() *SeriesService {
	return &SeriesService{
		diffThreshold: 6,
		verboseDebug:  false,
	}
}

// NewSeriesServiceWithDiscovery creates a new SeriesService with episode discovery capabilities
func NewSeriesServiceWithDiscovery(episodeDiscovery *EpisodeDiscoveryService, coverageService *EpisodeCoverageService) *SeriesService {
	return &SeriesService{
		diffThreshold:    6,
		episodeDiscovery: episodeDiscovery,
		coverageService:  coverageService,
		verboseDebug:     false,
	}
}

var seriesNonWord = regexp.MustCompile(`[^a-zA-Z0-9]+`)

// Common regexes for season/episode extraction (case-insensitive)
var (
	reSxEy               = regexp.MustCompile(`(?i)S(\d{1,2})[ ._-]?E(\d{1,3})`)
	reSeasonEpisodeWords = regexp.MustCompile(`(?i)season[ ._-]?(\d{1,2})[\s,:;-]+episode[ ._-]?(\d{1,3})`)
	reSeasonOnly         = regexp.MustCompile(`(?i)season[ ._-]?(\d{1,2})`)
)

// tryExtractSeasonEpisode attempts to extract season/episode from raw title or filename using regex fallbacks
func tryExtractSeasonEpisode(s string) (season int, episode int, ok bool) {
	if s == "" {
		return 0, 0, false
	}

	// Try SxxExx first
	if matches := reSxEy.FindStringSubmatch(s); len(matches) >= 3 {
		ss := matches[1]
		es := matches[2]
		if sNum, err := strconv.Atoi(ss); err == nil {
			if eNum, err2 := strconv.Atoi(es); err2 == nil {
				return sNum, eNum, true
			}
		}
	}

	// Try "season X episode Y"
	if matches := reSeasonEpisodeWords.FindStringSubmatch(s); len(matches) >= 3 {
		if sNum, err := strconv.Atoi(matches[1]); err == nil {
			if eNum, err2 := strconv.Atoi(matches[2]); err2 == nil {
				return sNum, eNum, true
			}
		}
	}

	// Try season-only
	if matches := reSeasonOnly.FindStringSubmatch(s); len(matches) >= 2 {
		if sNum, err := strconv.Atoi(matches[1]); err == nil {
			return sNum, 0, true
		}
	}

	return 0, 0, false
}

// normalizeTokens lowercases, replaces non-word chars with space and splits
func normalizeTokens(s string) []string {
	s = strings.ToLower(s)
	s = seriesNonWord.ReplaceAllString(s, " ")
	return strings.Fields(s)
}

// tokenMatch returns true if tokens from meta appear in title, checking word order for short titles
// This prevents false matches like "Breaking Bad" matching "The Bad Guys Breaking In"
func tokenMatch(metaName, title string) bool {
	metaTokens := normalizeTokens(metaName)
	titleTokens := normalizeTokens(title)
	if len(metaTokens) == 0 || len(titleTokens) == 0 {
		return false
	}

	// Filter out very short tokens (1-2 chars) as they're not meaningful for matching
	filteredMetaTokens := make([]string, 0, len(metaTokens))
	for _, t := range metaTokens {
		if len(t) > 2 {
			filteredMetaTokens = append(filteredMetaTokens, t)
		}
	}

	if len(filteredMetaTokens) == 0 {
		return false
	}

	// For short titles (2-3 words), require consecutive or ordered sequence match
	if len(filteredMetaTokens) <= 3 {
		// For 2-word titles, require strict matching to avoid false positives
		// (e.g., "After Life" should not match "Life After Life")
		if len(filteredMetaTokens) == 2 {
			// Filter title tokens (exclude short tokens)
			filteredTitleTokens := make([]string, 0, len(titleTokens))
			for _, token := range titleTokens {
				if len(token) > 2 {
					filteredTitleTokens = append(filteredTitleTokens, token)
				}
			}
			// Only accept if meta tokens appear consecutively at the very start of the title
			// This prevents "After Life" from matching "Life After Life" or "The After Life"
			if len(filteredTitleTokens) >= 2 {
				if filteredTitleTokens[0] == filteredMetaTokens[0] && filteredTitleTokens[1] == filteredMetaTokens[1] {
					return true
				}
			}
			return false
		}
		// For 3-word titles, check consecutive first, then ordered
		if hasConsecutiveSequence(titleTokens, filteredMetaTokens) {
			return true
		}
		return hasOrderedSequence(titleTokens, filteredMetaTokens)
	}

	// For longer titles, use set-based matching (original behavior)
	set := make(map[string]struct{}, len(filteredMetaTokens))
	for _, t := range filteredMetaTokens {
		set[t] = struct{}{}
	}
	for _, t := range titleTokens {
		if len(t) > 2 {
			if _, ok := set[t]; ok {
				return true
			}
		}
	}
	return false
}

// hasConsecutiveSequence checks if expected tokens appear consecutively in title tokens
func hasConsecutiveSequence(titleTokens, expectedTokens []string) bool {
	if len(expectedTokens) == 0 {
		return false
	}

	// Filter title tokens (exclude short tokens)
	filteredTitleTokens := make([]string, 0, len(titleTokens))
	for _, token := range titleTokens {
		if len(token) > 2 {
			filteredTitleTokens = append(filteredTitleTokens, token)
		}
	}

	// Try to find consecutive sequence
	for i := 0; i <= len(filteredTitleTokens)-len(expectedTokens); i++ {
		match := true
		for j := 0; j < len(expectedTokens); j++ {
			if i+j >= len(filteredTitleTokens) || filteredTitleTokens[i+j] != expectedTokens[j] {
				match = false
				break
			}
		}
		if match {
			return true
		}
	}
	return false
}

// hasOrderedSequence checks if expected tokens appear in the same order in title tokens
func hasOrderedSequence(titleTokens, expectedTokens []string) bool {
	if len(expectedTokens) == 0 {
		return false
	}

	// Filter title tokens (exclude short tokens)
	filteredTitleTokens := make([]string, 0, len(titleTokens))
	for _, token := range titleTokens {
		if len(token) > 2 {
			filteredTitleTokens = append(filteredTitleTokens, token)
		}
	}

	// Check if expected tokens appear in order (not necessarily consecutive)
	expectedIdx := 0
	for _, titleToken := range filteredTitleTokens {
		if expectedIdx < len(expectedTokens) && titleToken == expectedTokens[expectedIdx] {
			expectedIdx++
		}
	}
	return expectedIdx == len(expectedTokens)
}

// MatchesRequest evaluates whether the torrent record matches the requested series/season/episode
// It expects r.TitleInfo and r.MetaInfo to be populated.
func (s *SeriesService) MatchesRequest(r *StreamRecord) (bool, string) {
	// Verbose debug controlled by env var STREAMX_SERIES_DEBUG
	verbose := s.verboseDebug
	if r.ContentType != "series" {
		return true, "not a series"
	}

	// If no metadata or title info, be conservative
	if r.MetaInfo == nil {
		if verbose {
			logDebug(r, "missing metadata")
		}
		return false, "missing metadata"
	}
	if r.TitleInfo == nil {
		if verbose {
			logDebug(r, "missing title parsing info")
		}
		return false, "missing title parsing info"
	}

	if verbose {
		logDebug(r, "start-check")
	}

	// If the request targets specific season/episode enforce stricter checks
	// Season
	if r.Season > 0 {
		// First try parser result
		if r.TitleInfo.FromSeason > 0 {
			if r.TitleInfo.FromSeason != r.Season {
				if verbose {
					logDebug(r, "parsed season mismatch")
				}
				return false, "parsed season mismatch"
			}
		} else {
			// try regex fallback on torrent title/filename
			if sNum, _, ok := tryExtractSeasonEpisode(r.Torrent.Title); ok {
				if sNum != r.Season {
					if verbose {
						logDebug(r, "regex-extracted season mismatch")
					}
					return false, "regex-extracted season mismatch"
				}
			} else if sNum, _, ok := tryExtractSeasonEpisode(r.Torrent.FileName); ok {
				if sNum != r.Season {
					if verbose {
						logDebug(r, "regex-extracted season mismatch (filename)")
					}
					return false, "regex-extracted season mismatch (filename)"
				}
			} else {
				// fallback to IMDB or token match
				if r.Torrent.Imdb != 0 && r.MetaInfo != nil && r.Torrent.Imdb == r.MetaInfo.IMDBID {
					// ok
				} else if tokenMatch(r.MetaInfo.Name, r.TitleInfo.Title) {
					// ok
				} else {
					if verbose {
						logDebug(r, "season unknown and no regex/IMDB/token match")
					}
					return false, "season unknown and no regex/IMDB/token match"
				}
			}
		}
	}

	// Episode
	if r.Episode > 0 {
		if r.TitleInfo.Episode > 0 {
			if r.TitleInfo.Episode != r.Episode {
				return false, "parsed episode mismatch"
			}
		} else {
			// try regex fallback for episode
			if _, eNum, ok := tryExtractSeasonEpisode(r.Torrent.Title); ok {
				if eNum != r.Episode {
					return false, "regex-extracted episode mismatch"
				}
			} else if _, eNum, ok := tryExtractSeasonEpisode(r.Torrent.FileName); ok {
				if eNum != r.Episode {
					return false, "regex-extracted episode mismatch (filename)"
				}
			} else {
				if r.Torrent.Imdb != 0 && r.MetaInfo != nil && r.Torrent.Imdb == r.MetaInfo.IMDBID {
					// ok (authoritative IMDB match)
				} else {
					// Do not fall back to token-only matches for episode-level requests
					return false, "episode unknown and no regex/IMDB match"
				}
			}
		}
	}

	// For torrents without IMDB, require both low Levenshtein distance and a token match
	if r.Torrent.Imdb == 0 {
		diff := metrics.NewLevenshtein().Distance(r.TitleInfo.Title, r.MetaInfo.Name)
		tok := tokenMatch(r.MetaInfo.Name, r.TitleInfo.Title)
		if verbose {
			logDebug(r, "token/diff")
		}
		if diff > s.diffThreshold {
			if verbose {
				logDebug(r, "title distance too large")
			}
			return false, "title distance too large"
		}
		if !tok {
			if verbose {
				logDebug(r, "no token overlap")
			}
			return false, "no token overlap"
		}
	}

	if verbose {
		logDebug(r, "matched")
	}

	return true, "matched"
}

// logDebug prints a concise debug line for series matching; later replace with real logger
func logDebug(r *StreamRecord, note string) {
	// Be conservative about nil pointers
	title := ""
	if r.Torrent != nil {
		title = r.Torrent.Title
	}
	meta := ""
	if r.MetaInfo != nil {
		meta = r.MetaInfo.Name
	}
	// Use fiber/logging in calling context; here we simply use Printf to ensure output
	log.Debugf("SeriesDebug: req=%d:%d meta=%s parsed=%d:%d title=%s note=%s filename=%s imdb_torrent=%d imdb_meta=%d gid=%x",
		r.Season, r.Episode, meta, r.TitleInfo.FromSeason, r.TitleInfo.Episode, title, note, r.Torrent.FileName, r.Torrent.Imdb, r.MetaInfo.IMDBID, r.Torrent.GID)
}

// GetSeriesWithEpisodeDiscovery returns series information with episode discovery data
func (s *SeriesService) GetSeriesWithEpisodeDiscovery(seriesID string, season int) (*SeriesWithEpisodeDiscovery, error) {
	if s.episodeDiscovery == nil {
		return nil, fmt.Errorf("episode discovery service not configured")
	}

	// Get episode discovery data
	discovery, err := s.episodeDiscovery.DiscoverEpisodes(seriesID, season)
	if err != nil {
		return nil, fmt.Errorf("failed to discover episodes: %w", err)
	}

	// Get coverage analysis if available
	var coverageReport *CoverageReport
	if s.coverageService != nil {
		coverageReport, err = s.coverageService.AnalyzeCoverageWithDiscovery(seriesID, season, discovery)
		if err != nil {
			log.Errorf("SeriesService: Failed to get coverage report: %v", err)
		}
	}

	return &SeriesWithEpisodeDiscovery{
		SeriesID:           seriesID,
		SeasonNumber:       season,
		DiscoveredEpisodes: discovery.DiscoveredEpisodes,
		MissingEpisodes:    discovery.MissingEpisodes,
		CoveragePercentage: discovery.CoveragePercentage,
		EpisodeDetails:     discovery.EpisodeDetails,
		CoverageReport:     coverageReport,
		LastUpdated:        discovery.LastUpdated,
	}, nil
}

// ValidateEpisodeAvailability checks if a specific episode is available
func (s *SeriesService) ValidateEpisodeAvailability(seriesID string, season, episode int) (*EpisodeAvailability, error) {
	if s.episodeDiscovery == nil {
		return nil, fmt.Errorf("episode discovery service not configured")
	}

	// Get episode discovery data
	discovery, err := s.episodeDiscovery.DiscoverEpisodes(seriesID, season)
	if err != nil {
		return nil, fmt.Errorf("failed to discover episodes: %w", err)
	}

	// Check if episode is in discovered episodes
	isAvailable := false
	var episodeInfo *EpisodeDiscoveryInfo

	for _, ep := range discovery.EpisodeDetails {
		if ep.EpisodeNumber == episode {
			isAvailable = true
			episodeInfo = &ep
			break
		}
	}

	// Check if episode is in missing episodes
	isMissing := false
	for _, missingEp := range discovery.MissingEpisodes {
		if missingEp == episode {
			isMissing = true
			break
		}
	}

	return &EpisodeAvailability{
		SeriesID:      seriesID,
		SeasonNumber:  season,
		EpisodeNumber: episode,
		IsAvailable:   isAvailable,
		IsMissing:     isMissing,
		EpisodeInfo:   episodeInfo,
		LastChecked:   discovery.LastUpdated,
	}, nil
}

// GetSeriesCoverageSummary returns comprehensive coverage information for a series
func (s *SeriesService) GetSeriesCoverageSummary(seriesID string) (*SeriesCoverageSummary, error) {
	if s.coverageService == nil {
		return nil, fmt.Errorf("coverage service not configured")
	}

	return s.coverageService.GetSeriesCoverageSummary(seriesID)
}

// GetCoverageRecommendations provides recommendations for improving series coverage
func (s *SeriesService) GetCoverageRecommendations(seriesID string, season int) ([]string, error) {
	if s.coverageService == nil {
		return nil, fmt.Errorf("coverage service not configured")
	}

	return s.coverageService.GetCoverageRecommendations(seriesID, season)
}

// SetVerboseDebug sets the verbose debug flag for the SeriesService.
func (s *SeriesService) SetVerboseDebug(enabled bool) {
	if s == nil {
		return
	}
	s.verboseDebug = enabled
}

func (s *SeriesService) SetVerboseDebugFromString(val string) {
	if s == nil {
		return
	}
	s.verboseDebug = false
	if v := strings.ToLower(strings.TrimSpace(val)); v == "1" || v == "true" || v == "yes" {
		s.verboseDebug = true
	}
}

// Episode Discovery Types
type SeriesWithEpisodeDiscovery struct {
	SeriesID           string                 `json:"series_id"`
	SeasonNumber       int                    `json:"season_number"`
	DiscoveredEpisodes []int                  `json:"discovered_episodes"`
	MissingEpisodes    []int                  `json:"missing_episodes"`
	CoveragePercentage float64                `json:"coverage_percentage"`
	EpisodeDetails     []EpisodeDiscoveryInfo `json:"episode_details"`
	CoverageReport     *CoverageReport        `json:"coverage_report,omitempty"`
	LastUpdated        time.Time              `json:"last_updated"`
}

type EpisodeAvailability struct {
	SeriesID      string                `json:"series_id"`
	SeasonNumber  int                   `json:"season_number"`
	EpisodeNumber int                   `json:"episode_number"`
	IsAvailable   bool                  `json:"is_available"`
	IsMissing     bool                  `json:"is_missing"`
	EpisodeInfo   *EpisodeDiscoveryInfo `json:"episode_info,omitempty"`
	LastChecked   time.Time             `json:"last_checked"`
}
