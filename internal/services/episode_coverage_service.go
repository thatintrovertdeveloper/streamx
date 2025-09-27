package services

import (
	"encoding/json"
	"fmt"
	"sort"
	"time"

	"gitlab.com/dx616b/streamx/internal/database"
	log "gitlab.com/dx616b/streamx/internal/logging"
)

type EpisodeCoverageService struct {
	database         *database.Database
	episodeDiscovery *EpisodeDiscoveryService
	cacheService     *CacheService
}

type CoverageGap struct {
	SeriesID        string    `json:"series_id"`
	SeasonNumber    int       `json:"season_number"`
	EpisodeNumber   int       `json:"episode_number"`
	GapType         string    `json:"gap_type"` // "missing", "low_quality", "single_source"
	Severity        string    `json:"severity"` // "low", "medium", "high", "critical"
	Description     string    `json:"description"`
	Recommendations []string  `json:"recommendations"`
	DetectedAt      time.Time `json:"detected_at"`
}

type CoverageReport struct {
	SeriesID            string         `json:"series_id"`
	SeasonNumber        int            `json:"season_number"`
	TotalEpisodes       int            `json:"total_episodes"`
	DiscoveredEpisodes  int            `json:"discovered_episodes"`
	CoveragePercentage  float64        `json:"coverage_percentage"`
	QualityDistribution map[string]int `json:"quality_distribution"`
	Gaps                []CoverageGap  `json:"gaps"`
	GapCount            int            `json:"gap_count"`
	LastUpdated         time.Time      `json:"last_updated"`
}

type SeriesCoverageSummary struct {
	SeriesID         string           `json:"series_id"`
	TotalSeasons     int              `json:"total_seasons"`
	TotalEpisodes    int              `json:"total_episodes"`
	TotalDiscovered  int              `json:"total_discovered"`
	OverallCoverage  float64          `json:"overall_coverage"`
	SeasonReports    []CoverageReport `json:"season_reports"`
	CriticalGaps     int              `json:"critical_gaps"`
	HighPriorityGaps int              `json:"high_priority_gaps"`
	LastUpdated      time.Time        `json:"last_updated"`
}

func NewEpisodeCoverageService(db *database.Database, episodeDiscovery *EpisodeDiscoveryService, cacheService *CacheService) *EpisodeCoverageService {
	return &EpisodeCoverageService{
		database:         db,
		episodeDiscovery: episodeDiscovery,
		cacheService:     cacheService,
	}
}

// AnalyzeCoverage performs comprehensive coverage analysis for a series/season
// AnalyzeCoverageFromDiscovery performs coverage analysis using an existing
// EpisodeDiscoveryResult (avoids triggering network/indexer calls).
func (s *EpisodeCoverageService) AnalyzeCoverageWithDiscovery(seriesID string, season int, discovery *EpisodeDiscoveryResult) (*CoverageReport, error) {
	log.Debugf("CoverageService: Analyzing coverage (from discovery) for %s S%d", seriesID, season)
	if discovery == nil {
		return nil, fmt.Errorf("discovery result is required for AnalyzeCoverageWithDiscovery")
	}

	// Get detailed episode information
	episodes, err := s.database.GetDiscoveredEpisodes(seriesID, season)
	if err != nil {
		return nil, fmt.Errorf("failed to get discovered episodes: %v", err)
	}

	// Analyze gaps
	gaps := s.detectCoverageGaps(seriesID, season, episodes, discovery)

	// Calculate quality distribution
	qualityDistribution := s.calculateQualityDistribution(episodes)

	// Count gaps by severity
	gapCount := len(gaps)

	// Calculate total episodes from discovered and missing episodes
	totalEpisodes := len(discovery.DiscoveredEpisodes) + len(discovery.MissingEpisodes)

	return &CoverageReport{
		SeriesID:            seriesID,
		SeasonNumber:        season,
		TotalEpisodes:       totalEpisodes,
		DiscoveredEpisodes:  len(discovery.DiscoveredEpisodes),
		CoveragePercentage:  discovery.CoveragePercentage,
		QualityDistribution: qualityDistribution,
		Gaps:                gaps,
		GapCount:            gapCount,
		LastUpdated:         time.Now(),
	}, nil
}

// AnalyzeCoverageFresh performs a fresh discovery then runs coverage analysis.
// AnalyzeCoverage performs a fresh discovery then runs coverage analysis.
func (s *EpisodeCoverageService) AnalyzeCoverage(seriesID string, season int) (*CoverageReport, error) {
	log.Debugf("CoverageService: Performing fresh discovery for AnalyzeCoverage %s S%d", seriesID, season)
	if s.episodeDiscovery == nil {
		return nil, fmt.Errorf("episode discovery service not configured")
	}

	discovery, err := s.episodeDiscovery.DiscoverEpisodes(seriesID, season)
	if err != nil {
		return nil, fmt.Errorf("failed to get episode discovery data: %w", err)
	}

	return s.AnalyzeCoverageWithDiscovery(seriesID, season, discovery)
}

// detectCoverageGaps identifies various types of coverage gaps
func (s *EpisodeCoverageService) detectCoverageGaps(seriesID string, season int, episodes []database.EpisodeDiscovery, discovery *EpisodeDiscoveryResult) []CoverageGap {
	var gaps []CoverageGap

	// Group episodes by episode number
	episodeMap := make(map[int][]database.EpisodeDiscovery)
	for _, ep := range episodes {
		episodeMap[ep.EpisodeNumber] = append(episodeMap[ep.EpisodeNumber], ep)
	}

	// Check for missing episodes
	for _, missingEpisode := range discovery.MissingEpisodes {
		gap := CoverageGap{
			SeriesID:      seriesID,
			SeasonNumber:  season,
			EpisodeNumber: missingEpisode,
			GapType:       "missing",
			Severity:      ComputeMissingEpisodeSeverity(missingEpisode, len(discovery.DiscoveredEpisodes)+len(discovery.MissingEpisodes)),
			Description:   fmt.Sprintf("Episode %d is completely missing from torrent sources", missingEpisode),
			Recommendations: []string{
				"Search for alternative episode numbering formats",
				"Check for special episodes or double episodes",
				"Verify episode exists in the series",
			},
			DetectedAt: time.Now(),
		}
		gaps = append(gaps, gap)
	}

	// Check for quality gaps
	for episodeNum, episodeList := range episodeMap {
		qualityGaps := s.detectQualityGaps(seriesID, season, episodeNum, episodeList)
		gaps = append(gaps, qualityGaps...)
	}

	// Check for single source episodes (reliability risk)
	for episodeNum, episodeList := range episodeMap {
		if len(episodeList) == 1 {
			gap := CoverageGap{
				SeriesID:      seriesID,
				SeasonNumber:  season,
				EpisodeNumber: episodeNum,
				GapType:       "single_source",
				Severity:      "medium",
				Description:   fmt.Sprintf("Episode %d has only one torrent source", episodeNum),
				Recommendations: []string{
					"Monitor for additional sources",
					"Consider caching this episode for reliability",
					"Set up alerts for new torrents",
				},
				DetectedAt: time.Now(),
			}
			gaps = append(gaps, gap)
		}
	}

	// Sort gaps by severity (critical first)
	sort.Slice(gaps, func(i, j int) bool {
		severityOrder := map[string]int{"critical": 4, "high": 3, "medium": 2, "low": 1}
		return severityOrder[gaps[i].Severity] > severityOrder[gaps[j].Severity]
	})

	return gaps
}

// detectQualityGaps identifies episodes with poor quality options
func (s *EpisodeCoverageService) detectQualityGaps(seriesID string, season, episodeNum int, episodes []database.EpisodeDiscovery) []CoverageGap {
	var gaps []CoverageGap

	// Check if episode has high quality options
	hasHighQuality := false
	hasMediumQuality := false

	for _, ep := range episodes {
		quality := NormalizeQuality(ep.Quality)
		if IsHighQuality(quality) {
			hasHighQuality = true
		} else if IsMediumQuality(quality) {
			hasMediumQuality = true
		}
	}

	// Create quality gap if no high quality available
	if !hasHighQuality && hasMediumQuality {
		gap := CoverageGap{
			SeriesID:      seriesID,
			SeasonNumber:  season,
			EpisodeNumber: episodeNum,
			GapType:       "low_quality",
			Severity:      "medium",
			Description:   fmt.Sprintf("Episode %d lacks high quality (1080p+) options", episodeNum),
			Recommendations: []string{
				"Monitor for higher quality releases",
				"Consider Blu-ray or WEB-DL sources",
				"Set up quality-specific search alerts",
			},
			DetectedAt: time.Now(),
		}
		gaps = append(gaps, gap)
	} else if !hasHighQuality && !hasMediumQuality {
		gap := CoverageGap{
			SeriesID:      seriesID,
			SeasonNumber:  season,
			EpisodeNumber: episodeNum,
			GapType:       "low_quality",
			Severity:      "high",
			Description:   fmt.Sprintf("Episode %d has only low quality options", episodeNum),
			Recommendations: []string{
				"Urgent: Search for better quality sources",
				"Check for remux or proper releases",
				"Consider manual quality improvement",
			},
			DetectedAt: time.Now(),
		}
		gaps = append(gaps, gap)
	}

	return gaps
}

// determineMissingEpisodeSeverity determines severity based on episode position
// determineMissingEpisodeSeverity is deprecated in favor of ComputeMissingEpisodeSeverity
func (s *EpisodeCoverageService) determineMissingEpisodeSeverity(episodeNum, totalEpisodes int) string {
	return ComputeMissingEpisodeSeverity(episodeNum, totalEpisodes)
}

// calculateQualityDistribution calculates the distribution of quality options
func (s *EpisodeCoverageService) calculateQualityDistribution(episodes []database.EpisodeDiscovery) map[string]int {
	distribution := make(map[string]int)

	for _, ep := range episodes {
		distribution[ep.Quality]++
	}

	return distribution
}

// GetSeriesCoverageSummary provides comprehensive coverage summary for a series
func (s *EpisodeCoverageService) GetSeriesCoverageSummary(seriesID string) (*SeriesCoverageSummary, error) {
	log.Debugf("CoverageService: Generating coverage summary for series %s", seriesID)

	// Get series stats
	stats, err := s.episodeDiscovery.GetSeriesEpisodeStats(seriesID)
	if err != nil {
		return nil, fmt.Errorf("failed to get series stats: %w", err)
	}

	// Generate coverage reports for each season
	var seasonReports []CoverageReport
	criticalGaps := 0
	highPriorityGaps := 0

	for _, seasonStat := range stats.SeasonStats {
		report, err := s.AnalyzeCoverage(seriesID, seasonStat.SeasonNumber)
		if err != nil {
			log.Errorf("CoverageService: Failed to analyze season %d: %v", seasonStat.SeasonNumber, err)
			continue
		}

		seasonReports = append(seasonReports, *report)

		// Count gaps by severity
		for _, gap := range report.Gaps {
			if gap.Severity == "critical" {
				criticalGaps++
			} else if gap.Severity == "high" {
				highPriorityGaps++
			}
		}
	}

	return &SeriesCoverageSummary{
		SeriesID:         seriesID,
		TotalSeasons:     stats.TotalSeasons,
		TotalEpisodes:    stats.TotalEpisodes,
		TotalDiscovered:  stats.TotalDiscovered,
		OverallCoverage:  stats.OverallCoverage,
		SeasonReports:    seasonReports,
		CriticalGaps:     criticalGaps,
		HighPriorityGaps: highPriorityGaps,
		LastUpdated:      time.Now(),
	}, nil
}

// ValidateCoverageCompleteness checks if coverage meets quality thresholds
func (s *EpisodeCoverageService) ValidateCoverageCompleteness(seriesID string, season int, minCoveragePercent float64) (bool, *CoverageReport, error) {
	report, err := s.AnalyzeCoverage(seriesID, season)
	if err != nil {
		return false, nil, fmt.Errorf("failed to analyze coverage: %w", err)
	}

	// Check coverage percentage
	coverageMet := report.CoveragePercentage >= minCoveragePercent

	// Check for critical gaps
	hasCriticalGaps := false
	for _, gap := range report.Gaps {
		if gap.Severity == "critical" {
			hasCriticalGaps = true
			break
		}
	}

	// Coverage is complete if percentage is met and no critical gaps
	complete := coverageMet && !hasCriticalGaps

	return complete, report, nil
}

// GetCoverageRecommendations provides actionable recommendations for improving coverage
func (s *EpisodeCoverageService) GetCoverageRecommendations(seriesID string, season int) ([]string, error) {
	report, err := s.AnalyzeCoverage(seriesID, season)
	if err != nil {
		return nil, fmt.Errorf("failed to analyze coverage: %w", err)
	}

	var recommendations []string

	// Coverage percentage recommendations
	if report.CoveragePercentage < 80 {
		recommendations = append(recommendations,
			fmt.Sprintf("Coverage is low (%.1f%%). Consider expanding search criteria or adding more indexers.",
				report.CoveragePercentage))
	}

	// Quality distribution recommendations
	highQualityCount := 0
	for quality, count := range report.QualityDistribution {
		if quality == "4K" || quality == "2160p" || quality == "1080p" {
			highQualityCount += count
		}
	}

	if highQualityCount == 0 {
		recommendations = append(recommendations,
			"No high quality (1080p+) episodes found. Focus on Blu-ray and WEB-DL sources.")
	}

	// Gap-specific recommendations
	for _, gap := range report.Gaps {
		if gap.Severity == "critical" || gap.Severity == "high" {
			recommendations = append(recommendations, gap.Recommendations...)
		}
	}

	// Remove duplicates
	uniqueRecommendations := make(map[string]bool)
	var finalRecommendations []string
	for _, rec := range recommendations {
		if !uniqueRecommendations[rec] {
			uniqueRecommendations[rec] = true
			finalRecommendations = append(finalRecommendations, rec)
		}
	}

	return finalRecommendations, nil
}

// ExportCoverageReport exports coverage data in various formats
func (s *EpisodeCoverageService) ExportCoverageReport(seriesID string, format string) ([]byte, error) {
	summary, err := s.GetSeriesCoverageSummary(seriesID)
	if err != nil {
		return nil, fmt.Errorf("failed to get coverage summary: %w", err)
	}

	switch format {
	case "json":
		return json.MarshalIndent(summary, "", "  ")
	case "csv":
		return s.exportCSV(summary), nil
	default:
		return nil, fmt.Errorf("unsupported export format: %s", format)
	}
}

// exportCSV exports coverage data as CSV
func (s *EpisodeCoverageService) exportCSV(summary *SeriesCoverageSummary) []byte {
	// Simple CSV export - could be enhanced
	csv := "Series ID,Season,Total Episodes,Discovered,Coverage %,Critical Gaps,High Priority Gaps\n"

	for _, report := range summary.SeasonReports {
		criticalGaps := 0
		highGaps := 0
		for _, gap := range report.Gaps {
			if gap.Severity == "critical" {
				criticalGaps++
			} else if gap.Severity == "high" {
				highGaps++
			}
		}

		csv += fmt.Sprintf("%s,%d,%d,%d,%.1f,%d,%d\n",
			report.SeriesID, report.SeasonNumber, report.TotalEpisodes,
			report.DiscoveredEpisodes, report.CoveragePercentage, criticalGaps, highGaps)
	}

	return []byte(csv)
}
