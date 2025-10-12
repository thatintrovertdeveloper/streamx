package services

import (
	"encoding/json"
	"fmt"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"gitlab.com/dx616b/streamx/internal/cinemeta"
	"gitlab.com/dx616b/streamx/internal/config"
	"gitlab.com/dx616b/streamx/internal/database"
	log "gitlab.com/dx616b/streamx/internal/logging"
	appmodel "gitlab.com/dx616b/streamx/internal/model"
	"gitlab.com/dx616b/streamx/internal/prowlarr"
	"gitlab.com/dx616b/streamx/internal/titleparser"
)

type EpisodeDiscoveryService struct {
	database       *database.Database
	prowlarrClient *prowlarr.Prowlarr
	cacheService   *CacheService
	cinemetaClient *cinemeta.CineMeta
	// Number of seasons to try when forced discovery is used as a fallback
	forcedDiscoverySeasons int
	// Local indexer cache to avoid repeated GetAllIndexers calls
	indexersCached       []*prowlarr.Indexer
	indexersCachedAt     time.Time
	indexersCachedExpiry time.Time
	indexersCacheTTL     time.Duration
	indexersCacheLock    sync.RWMutex
	// Series name cache to reduce CineMeta lookups/log noise
	seriesNameCache     map[string]*cachedSeriesName
	seriesNameCacheLock sync.RWMutex
	seriesNameCacheTTL  time.Duration
	// Series search result cache to avoid redundant Prowlarr queries
	seriesSearchCache     map[string]*cachedSeriesSearch
	seriesSearchCacheLock sync.RWMutex
	seriesSearchCacheTTL  time.Duration
}

type cachedSeriesName struct {
	Name    string
	Expires time.Time
}

type cachedSeriesSearch struct {
	Results []*prowlarr.Torrent
	Expires time.Time
}

type EpisodeDiscoveryResult struct {
	SeriesID           string                 `json:"series_id"`
	SeasonNumber       int                    `json:"season_number"`
	DiscoveredEpisodes []int                  `json:"discovered_episodes"`
	MissingEpisodes    []int                  `json:"missing_episodes"`
	CoveragePercentage float64                `json:"coverage_percentage"`
	EpisodeDetails     []EpisodeDiscoveryInfo `json:"episode_details"`
	LastUpdated        time.Time              `json:"last_updated"`
}

type EpisodeDiscoveryInfo struct {
	EpisodeNumber int      `json:"episode_number"`
	TorrentTitles []string `json:"torrent_titles"`
	Qualities     []string `json:"qualities"`
	Indexers      []string `json:"indexers"`
	BestQuality   string   `json:"best_quality"`
}

type SeriesEpisodeStats struct {
	SeriesID        string               `json:"series_id"`
	TotalSeasons    int                  `json:"total_seasons"`
	SeasonStats     []SeasonEpisodeStats `json:"season_stats"`
	OverallCoverage float64              `json:"overall_coverage"`
	TotalEpisodes   int                  `json:"total_episodes"`
	TotalDiscovered int                  `json:"total_discovered"`
	LastUpdated     time.Time            `json:"last_updated"`
}

type SeasonEpisodeStats struct {
	SeasonNumber       int     `json:"season_number"`
	TotalEpisodes      int     `json:"total_episodes"`
	DiscoveredEpisodes int     `json:"discovered_episodes"`
	CoveragePercentage float64 `json:"coverage_percentage"`
	MissingEpisodes    []int   `json:"missing_episodes"`
}

func NewEpisodeDiscoveryService(db *database.Database, prowlarrClient *prowlarr.Prowlarr, cacheService *CacheService, cinemetaClient *cinemeta.CineMeta) *EpisodeDiscoveryService {
	return &EpisodeDiscoveryService{
		database:               db,
		prowlarrClient:         prowlarrClient,
		cacheService:           cacheService,
		cinemetaClient:         cinemetaClient,
		forcedDiscoverySeasons: 3,
		indexersCacheTTL:       5 * time.Minute,
		seriesNameCache:        make(map[string]*cachedSeriesName),
		seriesNameCacheTTL:     10 * time.Minute,
		seriesSearchCache:      make(map[string]*cachedSeriesSearch),
		seriesSearchCacheTTL:   48 * time.Hour, // Long cache since torrent availability doesn't change frequently
	}
}

// SetForcedDiscoverySeasons sets how many seasons to try when running forced discovery fallback
func (s *EpisodeDiscoveryService) SetForcedDiscoverySeasons(n int) {
	if s == nil {
		return
	}
	if n < 0 {
		n = 0
	}
	s.forcedDiscoverySeasons = n
}

// SetProwlarrClient sets or updates the Prowlarr client used by the service
func (s *EpisodeDiscoveryService) SetProwlarrClient(p *prowlarr.Prowlarr) {
	s.prowlarrClient = p
}

// DiscoverEpisodes searches for all available episodes in a series season
func (s *EpisodeDiscoveryService) DiscoverEpisodes(seriesID string, season int) (*EpisodeDiscoveryResult, error) {
	log.Debugf("EpisodeDiscovery: Starting episode discovery for series %s season %d", seriesID, season)
	if s.database == nil {
		return nil, fmt.Errorf("database unavailable")
	}

	// Check if we have recent discovery data (within 24 hours)
	if coverage, err := s.database.GetEpisodeCoverage(seriesID, season); err == nil {
		if time.Since(coverage.LastUpdated) < 24*time.Hour {
			log.Debugf("EpisodeDiscovery: Using cached coverage data for %s S%d (age: %v)",
				seriesID, season, time.Since(coverage.LastUpdated))
			return s.buildDiscoveryResult(seriesID, season, coverage)
		}
	}

	// Perform fresh discovery
	episodes, err := s.performEpisodeDiscovery(seriesID, season)
	if err != nil {
		return nil, fmt.Errorf("failed to perform episode discovery: %w", err)
	}

	// Calculate coverage
	coverage := s.calculateCoverage(seriesID, season, episodes)

	// Store coverage in database
	if s.database != nil {
		if err := s.database.SetEpisodeCoverage(
			seriesID, season, coverage.TotalEpisodes, coverage.DiscoveredEpisodes,
			coverage.MissingEpisodes, coverage.CoveragePercentage); err != nil {
			log.Errorf("EpisodeDiscovery: Failed to store coverage: %v", err)
		}
	} else {
		log.Warn("EpisodeDiscovery: database unavailable, skipping coverage store")
	}

	// Enqueue conversion task for background processing (worker will convert when scheduled)
	if s.database != nil {
		if err := s.database.CreateConversionTask(seriesID, season, 0, 1); err != nil {
			log.Warnf("EpisodeDiscovery: Failed to enqueue conversion task: %v", err)
		} else {
			log.Debugf("EpisodeDiscovery: Enqueued conversion task for %s S%d", seriesID, season)
		}
	}

	return s.buildDiscoveryResult(seriesID, season, coverage)
}

// DiscoverEpisodesForce performs discovery bypassing the cached coverage age check
func (s *EpisodeDiscoveryService) DiscoverEpisodesForce(seriesID string, season int) (*EpisodeDiscoveryResult, error) {
	log.Debugf("EpisodeDiscovery: Force discovery for series %s season %d", seriesID, season)
	if s.database == nil {
		return nil, fmt.Errorf("database unavailable")
	}

	episodes, err := s.performEpisodeDiscovery(seriesID, season)
	if err != nil {
		return nil, fmt.Errorf("failed to perform episode discovery: %w", err)
	}

	coverage := s.calculateCoverage(seriesID, season, episodes)
	if s.database != nil {
		if err := s.database.SetEpisodeCoverage(
			seriesID, season, coverage.TotalEpisodes, coverage.DiscoveredEpisodes,
			coverage.MissingEpisodes, coverage.CoveragePercentage); err != nil {
			log.Errorf("EpisodeDiscovery: Failed to store coverage (force): %v", err)
		}
	}

	if err := s.convertEpisodesToTorrentCache(seriesID, season); err != nil {
		log.Warnf("EpisodeDiscovery: Failed to convert episodes to torrent cache (force): %v", err)
	}

	return s.buildDiscoveryResult(seriesID, season, coverage)
}

// GetSeriesSearchResults retrieves cached or fresh series search results from Prowlarr
// This method is public to allow other services (like TraktService) to reuse the same search logic
// Results are cached for 48 hours since torrent availability is relatively stable
func (s *EpisodeDiscoveryService) GetSeriesSearchResults(seriesID string) ([]*prowlarr.Torrent, error) {
	if s.prowlarrClient == nil {
		return nil, fmt.Errorf("prowlarr client not configured")
	}

	seriesName := s.getSeriesNameFromID(seriesID)
	if seriesName == "" {
		seriesName = seriesID
	}

	// Check cache first
	s.seriesSearchCacheLock.RLock()
	cached, ok := s.seriesSearchCache[seriesID]
	if ok && cached != nil && time.Now().Before(cached.Expires) {
		results := cached.Results
		age := time.Since(cached.Expires.Add(-s.seriesSearchCacheTTL))
		s.seriesSearchCacheLock.RUnlock()
		log.Debugf("EpisodeDiscovery: Using cached series search results for %s (%d torrents, age: %v)", seriesID, len(results), age)
		return results, nil
	}
	s.seriesSearchCacheLock.RUnlock()

	// Fetch fresh results
	log.Debugf("EpisodeDiscovery: Fetching fresh series search results for %s", seriesName)
	indexers, err := s.getCachedIndexers()
	if err != nil {
		return nil, err
	}

	var allResults []*prowlarr.Torrent
	for _, indexer := range indexers {
		if !indexer.Enable {
			continue
		}

		results, err := s.prowlarrClient.SearchSeriesTorrents(indexer, seriesName)
		if err != nil {
			log.Debugf("EpisodeDiscovery: Failed to search indexer %s: %v", indexer.Name, err)
			continue
		}

		allResults = append(allResults, results...)
	}

	// Cache the results
	s.seriesSearchCacheLock.Lock()
	s.seriesSearchCache[seriesID] = &cachedSeriesSearch{
		Results: allResults,
		Expires: time.Now().Add(s.seriesSearchCacheTTL),
	}
	s.seriesSearchCacheLock.Unlock()

	log.Infof("EpisodeDiscovery: Cached %d series search results for %s (TTL: 48h)", len(allResults), seriesID)
	return allResults, nil
}

// performEpisodeDiscovery searches Prowlarr for all episodes in a season
func (s *EpisodeDiscoveryService) performEpisodeDiscovery(seriesID string, season int) ([]database.EpisodeDiscovery, error) {
	log.Debugf("EpisodeDiscovery: Starting efficient season search for %s S%d", seriesID, season)

	// Use cached series search results
	allSeriesResults, err := s.GetSeriesSearchResults(seriesID)
	if err != nil {
		return nil, err
	}

	var allEpisodes []database.EpisodeDiscovery

	// Extract episodes from the cached series results, filtering by requested season
	episodes := s.extractEpisodesFromResults(seriesID, season, allSeriesResults)
	allEpisodes = append(allEpisodes, episodes...)

	log.Debugf("EpisodeDiscovery: Found %d episodes for season %d from %d total series torrents", len(episodes), season, len(allSeriesResults))

	// If no episodes found with season search, do NOT fallback to individual
	// per-episode searches here. Season-wide queries should return available
	// torrents; per-episode SxxEyy searches are expensive and redundant when
	// season searches are available. The per-episode fallback was removed to
	// avoid extra indexer load and duplicate results.

	log.Debugf("EpisodeDiscovery: Found %d total episode discoveries for %s S%d", len(allEpisodes), seriesID, season)
	return allEpisodes, nil
}

// extractEpisodesFromResults extracts episode information from season search results
func (s *EpisodeDiscoveryService) extractEpisodesFromResults(seriesID string, season int, results []*prowlarr.Torrent) []database.EpisodeDiscovery {
	var episodes []database.EpisodeDiscovery
	episodeMap := make(map[int]*database.EpisodeDiscovery) // episode number -> best episode discovery

	for _, result := range results {
		// Parse the torrent title to extract episode information
		metaInfo := titleparser.Parse(result.Title)

		// Check if this torrent is for the season we're looking for
		if metaInfo.FromSeason == season || metaInfo.ToSeason == season {
			episodeNum := metaInfo.Episode
			if episodeNum == 0 {
				// Try to extract episode number from title using regex
				episodeNum = s.extractEpisodeNumberFromTitle(result.Title, season)
			}

			if episodeNum > 0 {
				quality := NormalizeQuality(s.extractQuality(result.Title))

				episodeDiscovery := database.EpisodeDiscovery{
					SeriesID:      seriesID,
					SeasonNumber:  season,
					EpisodeNumber: episodeNum,
					TorrentTitle:  result.Title,
					Quality:       quality,
					IndexerName:   "unknown",
					DiscoveredAt:  time.Now(),
				}

				// Keep the best quality torrent for each episode
				if existing, exists := episodeMap[episodeNum]; !exists || s.isBetterQuality(quality, existing.Quality) {
					episodeMap[episodeNum] = &episodeDiscovery
				}
			}
		}
	}

	// Convert map to slice and store in database
	for _, episode := range episodeMap {
		if err := s.database.SetEpisodeDiscovery(
			episode.SeriesID, episode.SeasonNumber, episode.EpisodeNumber,
			episode.TorrentTitle, episode.Quality, episode.IndexerName); err != nil {
			log.Errorf("EpisodeDiscovery: Failed to store episode discovery: %v", err)
		}
		episodes = append(episodes, *episode)
	}

	return episodes
}

// searchIndividualEpisodes searches for individual episodes (fallback method)
func (s *EpisodeDiscoveryService) searchIndividualEpisodes(seriesID string, season int, indexers []*prowlarr.Indexer, maxEpisodes int) []database.EpisodeDiscovery {
	var allEpisodes []database.EpisodeDiscovery

	for episode := 1; episode <= maxEpisodes; episode++ {
		searchQuery := fmt.Sprintf("%s S%02dE%02d", seriesID, season, episode)

		var results []*prowlarr.Torrent
		for _, indexer := range indexers {
			if !indexer.Enable {
				continue
			}

			// Search for this specific episode
			episodeResults, err := s.prowlarrClient.SearchSeriesTorrents(indexer, searchQuery)
			if err != nil {
				continue
			}

			results = append(results, episodeResults...)
		}

		// Process results for this episode
		for _, result := range results {
			// Parse title to check if it matches the season/episode
			metaInfo := titleparser.Parse(result.Title)
			if metaInfo.FromSeason == season && metaInfo.Episode == episode {
				quality := NormalizeQuality(s.extractQuality(result.Title))

				episodeDiscovery := database.EpisodeDiscovery{
					SeriesID:      seriesID,
					SeasonNumber:  season,
					EpisodeNumber: episode,
					TorrentTitle:  result.Title,
					Quality:       quality,
					IndexerName:   "unknown",
					DiscoveredAt:  time.Now(),
				}

				// Store in database
				if err := s.database.SetEpisodeDiscovery(
					seriesID, season, episode, result.Title, quality, "unknown"); err != nil {
					log.Errorf("EpisodeDiscovery: Failed to store episode discovery: %v", err)
				}

				allEpisodes = append(allEpisodes, episodeDiscovery)
				break // Found an episode, move to next
			}
		}
	}

	return allEpisodes
}

// extractEpisodeNumberFromTitle extracts episode number from torrent title using regex
func (s *EpisodeDiscoveryService) extractEpisodeNumberFromTitle(title string, season int) int {
	// Common episode patterns
	patterns := []string{
		fmt.Sprintf(`(?i)S%02dE(\d{1,2})`, season),                  // S01E01, S01E1
		fmt.Sprintf(`(?i)Season\s*%d.*Episode\s*(\d{1,2})`, season), // Season 1 Episode 1
		fmt.Sprintf(`(?i)%d\.(\d{1,2})`, season),                    // 1.1, 1.01
	}

	for _, pattern := range patterns {
		re := regexp.MustCompile(pattern)
		matches := re.FindStringSubmatch(title)
		if len(matches) >= 2 {
			if episodeNum, err := strconv.Atoi(matches[1]); err == nil {
				return episodeNum
			}
		}
	}

	return 0
}

// searchAlternativePatterns tries different search patterns for episode discovery
func (s *EpisodeDiscoveryService) searchAlternativePatterns(seriesID string, season, episode int) []database.EpisodeDiscovery {
	var episodes []database.EpisodeDiscovery

	// Alternative patterns to try
	patterns := []string{
		fmt.Sprintf("%s %d.%d", seriesID, season, episode),                // S01E01 -> 1.1
		fmt.Sprintf("%s Season %d Episode %d", seriesID, season, episode), // Full format
		fmt.Sprintf("%s S%d E%d", seriesID, season, episode),              // Space separated
	}

	for _, pattern := range patterns {
		// Get all indexers and search each one
		indexers, err := s.getCachedIndexers()
		if err != nil {
			continue
		}

		var results []*prowlarr.Torrent
		for _, indexer := range indexers {
			if !indexer.Enable {
				continue
			}

			// Search for series torrents
			torrents, err := s.prowlarrClient.SearchSeriesTorrents(indexer, pattern)
			if err != nil {
				continue
			}

			results = append(results, torrents...)
		}

		for _, result := range results {
			// Parse title to check if it matches the season/episode
			metaInfo := titleparser.Parse(result.Title)
			if metaInfo.FromSeason == season && metaInfo.Episode == episode {
				quality := s.extractQuality(result.Title)
				episodeDiscovery := database.EpisodeDiscovery{
					SeriesID:      seriesID,
					SeasonNumber:  season,
					EpisodeNumber: episode,
					TorrentTitle:  result.Title,
					Quality:       quality,
					IndexerName:   "unknown", // Torrent struct doesn't have indexer info
					DiscoveredAt:  time.Now(),
				}

				// Store in database
				s.database.SetEpisodeDiscovery(seriesID, season, episode, result.Title, quality, "unknown")
				episodes = append(episodes, episodeDiscovery)
			}
		}
	}

	return episodes
}

// extractQuality extracts quality information from torrent title
func (s *EpisodeDiscoveryService) extractQuality(title string) string {
	metaInfo := titleparser.Parse(title)

	// Priority order for quality
	if metaInfo.Resolution > 0 {
		return fmt.Sprintf("%dp", metaInfo.Resolution)
	}

	if metaInfo.Quality != "" {
		return metaInfo.Quality
	}

	// Fallback quality detection
	qualityPatterns := map[string]string{
		`(?i)4K|2160p`: "4K",
		`(?i)1080p`:    "1080p",
		`(?i)720p`:     "720p",
		`(?i)480p`:     "480p",
		`(?i)HD`:       "HD",
		`(?i)SD`:       "SD",
	}

	for pattern, quality := range qualityPatterns {
		matched, _ := regexp.MatchString(pattern, title)
		if matched {
			return quality
		}
	}

	return "Unknown"
}

// getLastEpisodeNumber returns the highest episode number found
func (s *EpisodeDiscoveryService) getLastEpisodeNumber(episodes []database.EpisodeDiscovery) int {
	maxEpisode := 0
	for _, ep := range episodes {
		if ep.EpisodeNumber > maxEpisode {
			maxEpisode = ep.EpisodeNumber
		}
	}
	return maxEpisode
}

// calculateCoverage calculates episode coverage statistics
func (s *EpisodeDiscoveryService) calculateCoverage(seriesID string, season int, episodes []database.EpisodeDiscovery) *database.EpisodeCoverage {
	// Get unique episode numbers
	episodeMap := make(map[int]bool)
	for _, ep := range episodes {
		episodeMap[ep.EpisodeNumber] = true
	}

	var discoveredEpisodes []int
	for episode := range episodeMap {
		discoveredEpisodes = append(discoveredEpisodes, episode)
	}

	// Estimate total episodes (assume up to highest discovered + 5)
	totalEpisodes := s.estimateTotalEpisodes(seriesID, season, discoveredEpisodes)

	// Find missing episodes
	var missingEpisodes []int
	for episode := 1; episode <= totalEpisodes; episode++ {
		if !episodeMap[episode] {
			missingEpisodes = append(missingEpisodes, episode)
		}
	}

	coveragePercentage := float64(len(discoveredEpisodes)) / float64(totalEpisodes) * 100

	return &database.EpisodeCoverage{
		SeriesID:           seriesID,
		SeasonNumber:       season,
		TotalEpisodes:      totalEpisodes,
		DiscoveredEpisodes: len(discoveredEpisodes),
		MissingEpisodes:    missingEpisodes,
		CoveragePercentage: coveragePercentage,
		LastUpdated:        time.Now(),
	}
}

// estimateTotalEpisodes estimates the total number of episodes in a season
func (s *EpisodeDiscoveryService) estimateTotalEpisodes(seriesID string, season int, discoveredEpisodes []int) int {
	if len(discoveredEpisodes) == 0 {
		return 10 // Default assumption
	}

	// Find the highest episode number
	maxEpisode := 0
	for _, ep := range discoveredEpisodes {
		if ep > maxEpisode {
			maxEpisode = ep
		}
	}

	// Add some buffer (5 episodes) to account for episodes that might not have torrents yet
	return maxEpisode + 5
}

// buildDiscoveryResult builds the discovery result from coverage data
func (s *EpisodeDiscoveryService) buildDiscoveryResult(seriesID string, season int, coverage *database.EpisodeCoverage) (*EpisodeDiscoveryResult, error) {
	if s.database == nil {
		return nil, fmt.Errorf("database unavailable")
	}
	// Get detailed episode information
	episodes, err := s.database.GetDiscoveredEpisodes(seriesID, season)
	if err != nil {
		return nil, fmt.Errorf("failed to get discovered episodes: %w", err)
	}

	// Group episodes by episode number
	episodeMap := make(map[int][]database.EpisodeDiscovery)
	for _, ep := range episodes {
		episodeMap[ep.EpisodeNumber] = append(episodeMap[ep.EpisodeNumber], ep)
	}

	// Build episode details
	var episodeDetails []EpisodeDiscoveryInfo
	for episodeNum, discoveries := range episodeMap {
		var torrentTitles, qualities, indexers []string
		bestQuality := ""

		for _, discovery := range discoveries {
			torrentTitles = append(torrentTitles, discovery.TorrentTitle)
			qualities = append(qualities, discovery.Quality)
			indexers = append(indexers, discovery.IndexerName)

			// Determine best quality
			if s.isBetterQuality(discovery.Quality, bestQuality) {
				bestQuality = discovery.Quality
			}
		}

		episodeDetails = append(episodeDetails, EpisodeDiscoveryInfo{
			EpisodeNumber: episodeNum,
			TorrentTitles: torrentTitles,
			Qualities:     qualities,
			Indexers:      indexers,
			BestQuality:   bestQuality,
		})
	}

	// Build discovered episode list from details map (keys of episodeMap)
	var discovered []int
	for episodeNum := range episodeMap {
		discovered = append(discovered, episodeNum)
	}
	// Sort discovered for stable output
	sort.Ints(discovered)

	return &EpisodeDiscoveryResult{
		SeriesID:           seriesID,
		SeasonNumber:       season,
		DiscoveredEpisodes: discovered,
		MissingEpisodes:    coverage.MissingEpisodes,
		CoveragePercentage: coverage.CoveragePercentage,
		EpisodeDetails:     episodeDetails,
		LastUpdated:        coverage.LastUpdated,
	}, nil
}

// isBetterQuality compares two quality strings and returns true if first is better
func (s *EpisodeDiscoveryService) isBetterQuality(quality1, quality2 string) bool {
	qualityRank := map[string]int{
		"4K":      5,
		"2160p":   5,
		"1080p":   4,
		"720p":    3,
		"480p":    2,
		"HD":      2,
		"SD":      1,
		"Unknown": 0,
	}

	rank1 := qualityRank[quality1]
	rank2 := qualityRank[quality2]

	return rank1 > rank2
}

// GetSeriesEpisodeStats returns comprehensive episode statistics for a series
func (s *EpisodeDiscoveryService) GetSeriesEpisodeStats(seriesID string) (*SeriesEpisodeStats, error) {
	// Get coverage stats from database
	stats, err := s.database.GetSeriesCoverageStats(seriesID)
	if err != nil {
		return nil, fmt.Errorf("failed to get series coverage stats: %w", err)
	}

	// Build season stats
	var seasonStats []SeasonEpisodeStats
	seasonsData := stats["seasons"].([]map[string]interface{})

	for _, seasonData := range seasonsData {
		seasonStats = append(seasonStats, SeasonEpisodeStats{
			SeasonNumber:       seasonData["season"].(int),
			TotalEpisodes:      seasonData["total_episodes"].(int),
			DiscoveredEpisodes: seasonData["discovered"].(int),
			CoveragePercentage: seasonData["coverage_percent"].(float64),
			MissingEpisodes:    []int{}, // Would need to be populated from database
		})
	}

	return &SeriesEpisodeStats{
		SeriesID:        seriesID,
		TotalSeasons:    len(seasonStats),
		SeasonStats:     seasonStats,
		OverallCoverage: stats["overall_coverage"].(float64),
		TotalEpisodes:   stats["total_episodes"].(int),
		TotalDiscovered: stats["total_discovered"].(int),
		LastUpdated:     time.Now(),
	}, nil
}

// ValidateEpisodeCoverage validates and updates episode coverage for a series
func (s *EpisodeDiscoveryService) ValidateEpisodeCoverage(seriesID string, season int) (*EpisodeDiscoveryResult, error) {
	log.Debugf("EpisodeDiscovery: Validating coverage for %s S%d", seriesID, season)

	// Get current coverage
	coverage, err := s.database.GetEpisodeCoverage(seriesID, season)
	if err != nil {
		// No coverage data, perform fresh discovery
		return s.DiscoverEpisodes(seriesID, season)
	}

	// Check if coverage is recent (within 6 hours)
	if time.Since(coverage.LastUpdated) > 6*time.Hour {
		log.Debugf("EpisodeDiscovery: Coverage data is stale (%v), performing fresh discovery",
			time.Since(coverage.LastUpdated))
		return s.DiscoverEpisodes(seriesID, season)
	}

	// Return cached coverage
	return s.buildDiscoveryResult(seriesID, season, coverage)
}

// CleanupOldDiscoveries performs episode discovery maintenance (keep forever strategy)
func (s *EpisodeDiscoveryService) CleanupOldDiscoveries(retentionDays int) error {
	log.Debugf("EpisodeDiscovery: Performing maintenance (keeping all discovery data forever)")
	return s.database.CleanupEpisodeDiscovery(retentionDays)
}

// StartProactiveDiscovery starts a background service for proactive episode discovery
func (s *EpisodeDiscoveryService) StartProactiveDiscovery(traktService *TraktService) {
	log.Debug("EpisodeDiscovery: Starting proactive episode discovery service")
	if s.database == nil {
		log.Warn("EpisodeDiscovery: Database unavailable, skipping proactive discovery service")
		return
	}

	// Run every 6 hours
	ticker := time.NewTicker(6 * time.Hour)
	defer ticker.Stop()

	// Run immediately on startup
	go s.runProactiveDiscovery(traktService)

	// Then run on schedule
	for range ticker.C {
		go s.runProactiveDiscovery(traktService)
	}
}

// runProactiveDiscovery performs proactive episode discovery for all series being pre-cached by Trakt
func (s *EpisodeDiscoveryService) runProactiveDiscovery(traktService *TraktService) {
	log.Debug("EpisodeDiscovery: Running proactive episode discovery for all pre-cached series")

	if traktService == nil || s.database == nil {
		log.Warn("EpisodeDiscovery: Trakt service not available for proactive discovery")
		return
	}

	// Get the exact same shows that Trakt service is pre-caching
	allShows, err := s.getAllPreCachedShows(traktService)
	if err != nil {
		log.Errorf("EpisodeDiscovery: Failed to get pre-cached shows: %v", err)
		return
	}

	log.Debugf("EpisodeDiscovery: Proactively discovering episodes for %d pre-cached shows", len(allShows))

	// Discover episodes for each show
	for _, show := range allShows {
		s.discoverEpisodesForShow(show)
	}

	log.Debug("EpisodeDiscovery: Proactive episode discovery completed")
}

// getAllPreCachedShows retrieves all shows that are being pre-cached by Trakt service
func (s *EpisodeDiscoveryService) getAllPreCachedShows(traktService *TraktService) ([]ProactiveShow, error) {
	var allShows []ProactiveShow

	// Get popular shows (50) - same as Trakt service pre-caching
	popularShows, err := traktService.traktCache.GetPopularShows(100)
	if err != nil {
		log.Errorf("EpisodeDiscovery: Failed to get popular shows: %v", err)
	} else {
		for _, show := range popularShows {
			allShows = append(allShows, ProactiveShow{
				IMDBID:      show.IDs.IMDB,
				Title:       show.Title,
				SeasonCount: 0,
				Priority:    "popular",
			})
		}
	}

	// Get trending shows (50) - same as Trakt service pre-caching
	trendingShows, err := traktService.traktCache.GetTrendingShows(100)
	if err != nil {
		log.Errorf("EpisodeDiscovery: Failed to get trending shows: %v", err)
	} else {
		for _, show := range trendingShows {
			allShows = append(allShows, ProactiveShow{
				IMDBID:      show.IDs.IMDB,
				Title:       show.Title,
				SeasonCount: 0,
				Priority:    "trending",
			})
		}
	}

	// Get most watched shows (50) - same as Trakt service pre-caching
	mostWatchedShows, err := traktService.traktCache.GetMostWatchedShows("weekly", 50)
	if err != nil {
		log.Errorf("EpisodeDiscovery: Failed to get most watched shows: %v", err)
	} else {
		for _, show := range mostWatchedShows {
			allShows = append(allShows, ProactiveShow{
				IMDBID:      show.IDs.IMDB,
				Title:       show.Title,
				SeasonCount: 0,
				Priority:    "most_watched",
			})
		}
	}

	// Deduplicate shows by IMDB ID
	seen := make(map[string]bool)
	var deduplicatedShows []ProactiveShow
	for _, show := range allShows {
		if !seen[show.IMDBID] {
			seen[show.IMDBID] = true
			deduplicatedShows = append(deduplicatedShows, show)
		}
	}

	log.Debugf("EpisodeDiscovery: Found %d unique shows from all pre-cached categories", len(deduplicatedShows))
	return deduplicatedShows, nil
}

// combineAndDeduplicateShows combines trending and popular shows, removing duplicates
func (s *EpisodeDiscoveryService) combineAndDeduplicateShows(trending, popular []ProactiveShow) []ProactiveShow {
	seen := make(map[string]bool)
	var combined []ProactiveShow

	// Add trending shows first (higher priority)
	for _, show := range trending {
		if !seen[show.IMDBID] {
			seen[show.IMDBID] = true
			combined = append(combined, show)
		}
	}

	// Add popular shows (lower priority)
	for _, show := range popular {
		if !seen[show.IMDBID] {
			seen[show.IMDBID] = true
			combined = append(combined, show)
		}
	}

	return combined
}

// discoverEpisodesForShow discovers episodes for a specific show
func (s *EpisodeDiscoveryService) discoverEpisodesForShow(show ProactiveShow) {
	log.Debugf("EpisodeDiscovery: Discovering episodes for %s (%s)", show.IMDBID, show.Title)
	if s.database == nil {
		log.Warn("EpisodeDiscovery: Database unavailable, skipping discoverEpisodesForShow")
		return
	}

	// Determine how many seasons to discover based on priority and show length
	seasonsToDiscover := s.getSeasonsToDiscover(show)

	for season := 1; season <= seasonsToDiscover; season++ {
		// Check if we already have recent discovery data
		coverage, err := s.database.GetEpisodeCoverage(show.IMDBID, season)
		if err == nil && time.Since(coverage.LastUpdated) < 12*time.Hour {
			log.Debugf("EpisodeDiscovery: Skipping %s S%d (recently discovered)", show.IMDBID, season)
			continue
		}

		// Discover episodes for this season
		_, err = s.DiscoverEpisodes(show.IMDBID, season)
		if err != nil {
			log.Warnf("EpisodeDiscovery: Failed to discover episodes for %s S%d: %v", show.IMDBID, season, err)
			continue
		}

		log.Debugf("EpisodeDiscovery: Discovered episodes for %s S%d", show.IMDBID, season)

		// Removed delay for cached or sequential discoveries to avoid latency
	}
}

// getSeasonsToDiscover determines how many seasons to discover based on show priority and length
func (s *EpisodeDiscoveryService) getSeasonsToDiscover(show ProactiveShow) int {
	// Base seasons to discover
	baseSeasons := 2

	// Adjust based on priority
	switch show.Priority {
	case "trending":
		baseSeasons = 1 // Trending shows get fewer seasons
	case "popular":
		baseSeasons = 3 // Popular shows get more seasons
	case "most_watched":
		baseSeasons = 2 // Most watched shows get moderate seasons
	default:
		baseSeasons = 2 // Default for any other priority
	}

	// Adjust based on show length
	if show.SeasonCount > 0 {
		// Don't discover more than half the total seasons or 5 seasons, whichever is smaller
		maxSeasons := min(show.SeasonCount/2, 5)
		if baseSeasons > maxSeasons {
			baseSeasons = maxSeasons
		}
	}

	return baseSeasons
}

// ProactiveShow represents a show for proactive episode discovery
type ProactiveShow struct {
	IMDBID      string `json:"imdb_id"`
	Title       string `json:"title"`
	SeasonCount int    `json:"season_count"`
	Priority    string `json:"priority"` // "trending" or "popular"
}

// getSeriesNameFromID converts IMDB ID to series name using CineMeta
func (s *EpisodeDiscoveryService) getSeriesNameFromID(seriesID string) string {
	if seriesID == "" {
		return ""
	}

	s.seriesNameCacheLock.RLock()
	entry, ok := s.seriesNameCache[seriesID]
	if ok && entry != nil && time.Now().Before(entry.Expires) {
		name := entry.Name
		s.seriesNameCacheLock.RUnlock()
		return name
	}
	s.seriesNameCacheLock.RUnlock()

	// Check if it's an IMDB ID (starts with tt)
	if len(seriesID) > 2 && seriesID[:2] == "tt" {
		// Try to get series name from CineMeta (cache the last lookup to avoid hammering CineMeta)
		if s.cinemetaClient != nil {
			// simple per-call cache via database metadata could be added; for now keep memory cache short
			metaInfo, err := s.cinemetaClient.GetSeriesById(seriesID)
			if err == nil && metaInfo != nil && metaInfo.Name != "" {
				log.Debugf("EpisodeDiscovery: Got series name from CineMeta: %s -> %s", seriesID, metaInfo.Name)
				s.seriesNameCacheLock.Lock()
				s.seriesNameCache[seriesID] = &cachedSeriesName{Name: metaInfo.Name, Expires: time.Now().Add(s.seriesNameCacheTTL)}
				s.seriesNameCacheLock.Unlock()
				return metaInfo.Name
			}
			// don't log repeatedly at Debug level
		}

		// Fallback to hardcoded mapping for common series
		if name := s.getCommonSeriesName(seriesID); name != "" {
			s.seriesNameCacheLock.Lock()
			s.seriesNameCache[seriesID] = &cachedSeriesName{Name: name, Expires: time.Now().Add(s.seriesNameCacheTTL)}
			s.seriesNameCacheLock.Unlock()
			return name
		}
	}

	return seriesID // Return as-is if not an IMDB ID
}

// getCommonSeriesName returns series name for common IMDB IDs
func (s *EpisodeDiscoveryService) getCommonSeriesName(imdbID string) string {
	// Common series mapping (this could be expanded or moved to a database)
	seriesMap := map[string]string{
		"tt0944947": "Game of Thrones",
		"tt0903747": "Breaking Bad",
		"tt2861424": "Rick and Morty",
		"tt4574334": "Stranger Things",
		"tt4154756": "The Walking Dead",
		"tt0898266": "The Big Bang Theory",
		"tt1475582": "Sherlock",
		"tt2442560": "Peaky Blinders",
		"tt2306299": "Vikings",
		"tt0904208": "Californication",
	}

	if name, exists := seriesMap[imdbID]; exists {
		return name
	}

	return "" // Return empty if not found
}

// convertEpisodesToTorrentCache converts discovered episodes to torrent cache entries (only if Prowlarr has real results)
func (s *EpisodeDiscoveryService) convertEpisodesToTorrentCache(seriesID string, season int) error {
	log.Debugf("EpisodeDiscovery: Converting discovered episodes to real torrent cache for %s S%d", seriesID, season)

	// Get discovered episodes from database
	episodes, err := s.database.GetDiscoveredEpisodes(seriesID, season)
	if err != nil {
		return fmt.Errorf("failed to get discovered episodes: %w", err)
	}

	if len(episodes) == 0 {
		log.Debugf("EpisodeDiscovery: No discovered episodes to convert for %s S%d", seriesID, season)
		return nil
	}

	// Prefer season-wide search: bucket torrents by episode and persist
	seasonBuckets := s.buildSeasonRecordsFromProwlarr(seriesID, season)
	persisted := 0
	for ep, recs := range seasonBuckets {
		if len(recs) == 0 {
			continue
		}

		// Apply user-defined filtering before persisting
		fs := getFilteringService()
		defaultUserConfig := config.DefaultUserConfig()
		defaultUserData := &DefaultUserDataAdapter{defaultUserConfig}
		f := fs.CreateExcludeFilter(defaultUserData)

		kept := make([]appmodel.CachedStreamRecord, 0, len(recs))
		for _, rec := range recs {
			// adapt to cacheRecordAdapter which exists in this package
			adapter := &cacheRecordAdapter{&rec}
			if f(adapter) {
				// excluded by filter
				continue
			}
			// minSeeders filtering is now handled by the user config filter above
			kept = append(kept, rec)
		}

		if len(kept) == 0 {
			continue
		}

		data, err := json.Marshal(kept)
		if err != nil {
			continue
		}
		title := s.getSeriesNameFromID(seriesID)
		if title == "" {
			title = seriesID
		}
		cacheKey := fmt.Sprintf("series:%s:%d:%d", seriesID, season, ep)
		if err := s.database.SetTorrentResults(cacheKey, seriesID, fmt.Sprintf("%s S%02dE%02d", title, season, ep), "series", data); err == nil {
			persisted++
		}
	}

	log.Debugf("EpisodeDiscovery: Successfully created %d torrent cache entries for %s S%d", persisted, seriesID, season)
	return nil
}

// createTorrentCacheEntry creates a torrent cache entry for a specific episode
func (s *EpisodeDiscoveryService) createTorrentCacheEntry(seriesID string, season, episode int, episodeData *database.EpisodeDiscovery) error {
	// Create episode-specific cache key (normalized)
	cacheKey := fmt.Sprintf("series:%s:%d:%d", seriesID, season, episode)

	// Check if cache entry already exists
	if _, err := s.database.GetTorrentResults(cacheKey); err == nil {
		log.Debugf("EpisodeDiscovery: Torrent cache already exists for %s S%dE%d", seriesID, season, episode)
		return nil
	}

	// Try to fetch rich torrents from Prowlarr for this episode
	records := s.buildEpisodeRecordsFromProwlarr(seriesID, season, episode, episodeData)

	// Only cache if we have real Prowlarr results
	if len(records) == 0 {
		log.Debugf("EpisodeDiscovery: No Prowlarr results for %s S%dE%d, skipping cache creation (this is normal if no torrents match this specific episode)", seriesID, season, episode)
		return nil
	}

	log.Infof("EpisodeDiscovery: Found %d real Prowlarr torrents for %s S%dE%d", len(records), seriesID, season, episode)

	// Serialize
	torrentData, err := json.Marshal(records)
	if err != nil {
		return fmt.Errorf("failed to serialize stream record: %w", err)
	}

	// Store in torrent cache
	seriesTitle := s.getSeriesNameFromID(seriesID)
	if seriesTitle == "" {
		seriesTitle = seriesID
	}

	err = s.database.SetTorrentResults(cacheKey, seriesID, fmt.Sprintf("%s S%02dE%02d", seriesTitle, season, episode), "series", torrentData)
	if err != nil {
		return fmt.Errorf("failed to store torrent cache: %w", err)
	}

	log.Debugf("EpisodeDiscovery: Created real torrent cache entry for %s S%dE%d (%d torrents)", seriesID, season, episode, len(records))
	return nil
}

// buildEpisodeRecordsFromProwlarr builds rich records by querying Prowlarr
func (s *EpisodeDiscoveryService) buildEpisodeRecordsFromProwlarr(seriesID string, season, episode int, episodeData *database.EpisodeDiscovery) []appmodel.CachedStreamRecord {
	log.Debugf("EpisodeDiscovery: Building records for %s S%dE%d", seriesID, season, episode)

	// Use cached series search results instead of searching again
	allSeriesResults, err := s.GetSeriesSearchResults(seriesID)
	if err != nil {
		log.Errorf("EpisodeDiscovery: Failed to get series results for %s S%dE%d: %v", seriesID, season, episode, err)
		return nil
	}

	title := s.getSeriesNameFromID(seriesID)
	if title == "" {
		title = seriesID
	}

	// Filter results to find only the specific episode
	var out []appmodel.CachedStreamRecord

	for _, t := range allSeriesResults {
		ti := titleparser.Parse(t.Title)
		if ti.Episode == episode && (ti.FromSeason == season || ti.ToSeason == season) {
			log.Debugf("EpisodeDiscovery: Matched torrent: %s (S%dE%d)", t.Title, ti.FromSeason, ti.Episode)
			out = append(out, appmodel.CachedStreamRecord{
				ContentType: "series",
				ID:          seriesID,
				Season:      season,
				Episode:     episode,
				MetaInfo: &appmodel.MetaInfo{
					Name:     fmt.Sprintf("%s S%02dE%02d", title, season, episode),
					FromYear: 2000,
					ToYear:   2030,
				},
				Torrent:   t,
				TitleInfo: ti,
			})
		}
	}

	log.Debugf("EpisodeDiscovery: Found %d torrents for %s S%dE%d from %d series results", len(out), seriesID, season, episode, len(allSeriesResults))
	return out
}

// buildSeasonRecordsFromProwlarr searches the whole season and returns records bucketed by episode
func (s *EpisodeDiscoveryService) buildSeasonRecordsFromProwlarr(seriesID string, season int) map[int][]appmodel.CachedStreamRecord {
	results := make(map[int][]appmodel.CachedStreamRecord)

	// Use cached series search results instead of searching again
	torrents, err := s.GetSeriesSearchResults(seriesID)
	if err != nil {
		log.Debugf("EpisodeDiscovery: Failed to get series results for %s S%d: %v", seriesID, season, err)
		return results
	}

	title := s.getSeriesNameFromID(seriesID)
	if title == "" {
		title = seriesID
	}

	// Filter torrents by the requested season
	for _, t := range torrents {
		ti := titleparser.Parse(t.Title)
		if (ti.FromSeason == season || ti.ToSeason == season) && ti.Episode > 0 {
			ep := ti.Episode
			results[ep] = append(results[ep], appmodel.CachedStreamRecord{
				ContentType: "series",
				ID:          seriesID,
				Season:      season,
				Episode:     ep,
				MetaInfo:    &appmodel.MetaInfo{Name: fmt.Sprintf("%s S%02dE%02d", title, season, ep)},
				TitleInfo:   ti,
				Torrent:     t,
			})
		}
	}
	return results
}

// Deprecated: episodeStreamRecord removed in favor of model.CachedStreamRecord

// ConvertExistingDiscoveredEpisodes converts existing discovered episodes to real torrent cache (only if Prowlarr has results)
func (s *EpisodeDiscoveryService) ConvertExistingDiscoveredEpisodes() error {
	log.Info("EpisodeDiscovery: Converting existing discovered episodes to real torrent cache")

	// Get all unique series/season combinations from episode discovery
	query := `SELECT DISTINCT series_id, season_number FROM episode_discovery ORDER BY series_id, season_number`
	rows, err := s.database.Query(query)
	if err != nil {
		return fmt.Errorf("failed to query existing episodes: %w", err)
	}
	defer rows.Close()

	var seriesSeasons []struct {
		SeriesID string
		Season   int
	}

	for rows.Next() {
		var seriesID string
		var season int
		if err := rows.Scan(&seriesID, &season); err != nil {
			log.Errorf("Failed to scan series/season: %v", err)
			continue
		}
		seriesSeasons = append(seriesSeasons, struct {
			SeriesID string
			Season   int
		}{seriesID, season})
	}

	log.Infof("EpisodeDiscovery: Found %d series/season combinations to convert", len(seriesSeasons))

	// Convert each series/season combination (only if Prowlarr has real results)
	for _, ss := range seriesSeasons {
		if err := s.convertEpisodesToTorrentCache(ss.SeriesID, ss.Season); err != nil {
			log.Errorf("EpisodeDiscovery: Failed to convert %s S%d: %v", ss.SeriesID, ss.Season, err)
			continue
		}
	}

	log.Info("EpisodeDiscovery: Completed conversion of existing discovered episodes to real torrent cache")
	return nil
}

// CleanupAllAmbiguousEntries finds and converts all ambiguous cache entries across all series
func (s *EpisodeDiscoveryService) CleanupAllAmbiguousEntries() (map[string]int, error) {
	if s.database == nil {
		return nil, fmt.Errorf("database unavailable")
	}

	log.Info("EpisodeDiscovery: Starting cleanup of all ambiguous cache entries (season>0 but episode=0)")

	// Find all unique series with ambiguous entries
	query := `SELECT DISTINCT imdb_id FROM torrent_cache WHERE content_type = 'series' AND scope = 'global' AND season > 0 AND episode = 0`
	rows, err := s.database.Query(query)
	if err != nil {
		return nil, fmt.Errorf("failed to query ambiguous series: %w", err)
	}
	defer rows.Close()

	var seriesIDs []string
	for rows.Next() {
		var seriesID string
		if err := rows.Scan(&seriesID); err != nil {
			log.Errorf("CleanupAllAmbiguousEntries: scan failed: %v", err)
			continue
		}
		seriesIDs = append(seriesIDs, seriesID)
	}

	log.Infof("EpisodeDiscovery: Found %d series with ambiguous cache entries", len(seriesIDs))

	totalStats := map[string]int{
		"series_processed":       0,
		"scanned_ambiguous_rows": 0,
		"torrents_in_ambiguous":  0,
		"new_episode_rows":       0,
		"torrents_moved":         0,
		"original_rows_deleted":  0,
		"original_rows_updated":  0,
		"skipped_no_parse":       0,
	}

	// Process each series
	for _, seriesID := range seriesIDs {
		stats, err := s.ConvertAmbiguousCacheEntries(seriesID)
		if err != nil {
			log.Errorf("CleanupAllAmbiguousEntries: failed to convert %s: %v", seriesID, err)
			continue
		}
		totalStats["series_processed"]++
		for k, v := range stats {
			totalStats[k] += v
		}
	}

	log.Infof("EpisodeDiscovery: Cleanup complete - processed %d series, deleted %d ambiguous rows, created %d episode rows",
		totalStats["series_processed"], totalStats["original_rows_deleted"], totalStats["new_episode_rows"])

	return totalStats, nil
}

// ConvertAmbiguousCacheEntries scans torrent_cache rows for the given series and
// splits any ambiguous series-level entries (season==0 or episode==0) into
// per-episode cache rows when the torrent titles contain explicit SxxEyy info.
// If all torrents from an ambiguous row are moved into episode rows the
// original row is deleted; otherwise it is updated with the remaining torrents.
func (s *EpisodeDiscoveryService) ConvertAmbiguousCacheEntries(seriesID string) (map[string]int, error) {
	// Stats we will return to caller
	stats := map[string]int{
		"scanned_ambiguous_rows": 0,
		"torrents_in_ambiguous":  0,
		"new_episode_rows":       0,
		"torrents_moved":         0,
		"original_rows_deleted":  0,
		"original_rows_updated":  0,
		"skipped_no_parse":       0,
	}

	if s.database == nil {
		return stats, fmt.Errorf("database unavailable")
	}

	// Normalize IMDB variants
	idNo := strings.TrimPrefix(seriesID, "tt")
	idWith := seriesID
	if !strings.HasPrefix(seriesID, "tt") {
		idWith = "tt" + idNo
	}

	query := `SELECT cache_key, torrents FROM torrent_cache WHERE (imdb_id = ? OR imdb_id = ? OR imdb_id = ?) AND content_type = 'series' AND scope = 'global' AND (season = 0 OR episode = 0)`
	rows, err := s.database.Query(query, seriesID, idWith, idNo)
	if err != nil {
		return stats, fmt.Errorf("failed to query ambiguous cache rows: %w", err)
	}
	defer rows.Close()

	var ambiguousCount int
	for rows.Next() {
		ambiguousCount++
		var cacheKey string
		var torrentsData []byte
		if err := rows.Scan(&cacheKey, &torrentsData); err != nil {
			log.Errorf("ConvertAmbiguousCacheEntries: scan failed: %v", err)
			continue
		}

		// Unmarshal into concrete type
		var existing []appmodel.CachedStreamRecord
		if err := json.Unmarshal(torrentsData, &existing); err != nil {
			// Try wrapper form {"records": [...]} for robustness
			var wrapper struct {
				Records []appmodel.CachedStreamRecord `json:"records"`
			}
			if err2 := json.Unmarshal(torrentsData, &wrapper); err2 != nil {
				log.Warnf("ConvertAmbiguousCacheEntries: unsupported format for %s: %v", cacheKey, err)
				continue
			}
			existing = wrapper.Records
		}

		stats["torrents_in_ambiguous"] += len(existing)

		// Bucket records by parsed season/episode
		buckets := make(map[string][]appmodel.CachedStreamRecord)
		for _, rec := range existing {
			sNum := 0
			eNum := 0
			if rec.TitleInfo != nil {
				sNum = rec.TitleInfo.FromSeason
				eNum = rec.TitleInfo.Episode
			}
			if sNum == 0 || eNum == 0 {
				// Try parsing from torrent title/filename
				s2, e2 := parseSeasonEpisodeFromString(rec.Torrent.Title)
				if s2 == 0 && e2 == 0 && rec.Torrent.FileName != "" {
					s2, e2 = parseSeasonEpisodeFromString(rec.Torrent.FileName)
				}
				sNum = s2
				eNum = e2
			}
			if sNum > 0 && eNum > 0 {
				key := fmt.Sprintf("s%02de%02d", sNum, eNum)
				buckets[key] = append(buckets[key], rec)
			} else {
				// Torrents without parseable season/episode info (e.g., season packs)
				// are intentionally discarded as they're not useful for Stremio playback
				stats["skipped_no_parse"]++
			}
		}

		// Persist buckets as episode-specific cache rows
		persistedAny := 0
		// track seasons added for discovery coverage update
		seasonAdded := map[int]bool{}
		seriesTitle := s.getSeriesNameFromID(seriesID)
		if seriesTitle == "" {
			seriesTitle = seriesID
		}
		for k, recs := range buckets {
			// parse k to season/episode
			var sn, en int
			fmt.Sscanf(k, "s%02de%02d", &sn, &en)
			if sn == 0 || en == 0 {
				continue
			}
			out, err := json.Marshal(recs)
			if err != nil {
				log.Warnf("ConvertAmbiguousCacheEntries: marshal failed for %s: %v", k, err)
				continue
			}
			cacheKey := fmt.Sprintf("series:%s:%d:%d", seriesID, sn, en)
			title := fmt.Sprintf("%s S%02dE%02d", seriesTitle, sn, en)
			if err := s.database.SetTorrentResults(cacheKey, seriesID, title, "series", out); err != nil {
				log.Warnf("ConvertAmbiguousCacheEntries: failed to persist %s: %v", cacheKey, err)
				continue
			}
			persistedAny++
			stats["new_episode_rows"]++
			stats["torrents_moved"] += len(recs)

			// Create an episode discovery entry for this episode so discovery table
			// is aware of the episode we just created.
			seasonAdded[sn] = true
			// Use first record as representative for discovery
			rep := recs[0]
			discTitle := rep.Torrent.Title
			quality := s.extractQuality(discTitle)
			indexer := "unknown"
			if rep.Indexer != nil {
				indexer = rep.Indexer.Name
			}
			if err := s.database.SetEpisodeDiscovery(seriesID, sn, en, discTitle, quality, indexer); err != nil {
				log.Warnf("ConvertAmbiguousCacheEntries: failed to set episode discovery for %s S%dE%d: %v", seriesID, sn, en, err)
			} else {
				log.Debugf("ConvertAmbiguousCacheEntries: recorded episode discovery for %s S%dE%d", seriesID, sn, en)
			}
		}

		// After persisting buckets, run a forced discovery refresh for each season
		// we created so episode_coverage and any missing episode caches are filled.
		for sn := range seasonAdded {
			if _, err := s.DiscoverEpisodesForce(seriesID, sn); err != nil {
				log.Warnf("ConvertAmbiguousCacheEntries: failed to refresh discovery for %s S%d: %v", seriesID, sn, err)
			} else {
				log.Debugf("ConvertAmbiguousCacheEntries: refreshed discovery for %s S%d", seriesID, sn)
			}
		}

		// If we didn't parse any episodes from the ambiguous row, attempt a
		// limited forced discovery sweep (heuristic) to create episode-specific
		// caches from indexers. If that produced any per-episode cache rows,
		// remove the original ambiguous row.
		if persistedAny == 0 {
			trySeasons := s.forcedDiscoverySeasons
			if trySeasons <= 0 {
				trySeasons = 3
			}
			log.Debugf("ConvertAmbiguousCacheEntries: no parsed buckets for %s, attempting forced discovery for first %d seasons", seriesID, trySeasons)
			for sSeason := 1; sSeason <= trySeasons; sSeason++ {
				// Run season-wide conversion only (avoid per-episode SxxEyy searches)
				if err := s.convertEpisodesToTorrentCache(seriesID, sSeason); err != nil {
					log.Debugf("ConvertAmbiguousCacheEntries: convertEpisodesToTorrentCache failed for %s S%d: %v", seriesID, sSeason, err)
				}
			}

			// Check whether any per-episode cache rows now exist
			var episodeRows int
			q := `SELECT COUNT(1) FROM torrent_cache WHERE (imdb_id = ? OR imdb_id = ? OR imdb_id = ?) AND content_type = 'series' AND scope = 'global' AND season > 0 AND episode > 0`
			idNo := strings.TrimPrefix(seriesID, "tt")
			idWith := seriesID
			if !strings.HasPrefix(seriesID, "tt") {
				idWith = "tt" + idNo
			}
			if err := s.database.QueryRow(q, seriesID, idWith, idNo).Scan(&episodeRows); err != nil {
				log.Debugf("ConvertAmbiguousCacheEntries: failed to query per-episode rows for %s: %v", seriesID, err)
			} else if episodeRows > 0 {
				// delete original ambiguous row
				if err := s.database.ClearTorrentCache(cacheKey); err != nil {
					log.Warnf("ConvertAmbiguousCacheEntries: failed to delete ambiguous row %s after forced discovery: %v", cacheKey, err)
				} else {
					log.Infof("ConvertAmbiguousCacheEntries: removed ambiguous row %s after forced discovery (created %d episode rows)", cacheKey, episodeRows)
					stats["original_rows_deleted"]++
				}
			}
		}

		// Remove the original ambiguous row regardless of remaining torrents.
		// Leftover ambiguous torrents (season packs / unlabeled) are not useful
		// for Stremio playback and should be removed after we extracted any
		// per-episode torrents above.
		if err := s.database.ClearTorrentCache(cacheKey); err != nil {
			log.Warnf("ConvertAmbiguousCacheEntries: failed to delete original ambiguous row %s: %v", cacheKey, err)
		} else {
			log.Infof("ConvertAmbiguousCacheEntries: removed ambiguous original row %s (moved %d buckets)", cacheKey, persistedAny)
			stats["original_rows_deleted"]++
		}
	}

	stats["scanned_ambiguous_rows"] = ambiguousCount
	return stats, nil
}

// parseSeasonEpisodeFromString tries common SxxEyy patterns in a free-form string
func parseSeasonEpisodeFromString(s string) (int, int) {
	reList := []string{`(?i)S(\d{1,2})E(\d{1,2})`, `(?i)(\d{1,2})x(\d{1,2})`, `(?i)Season\s*(\d{1,2}).*Episode\s*(\d{1,2})`, `(?i)S\s*(\d{1,2})\s*E\s*(\d{1,2})`}
	for _, pat := range reList {
		re := regexp.MustCompile(pat)
		if m := re.FindStringSubmatch(s); len(m) >= 3 {
			sn, _ := strconv.Atoi(m[1])
			ep, _ := strconv.Atoi(m[2])
			return sn, ep
		}
	}
	return 0, 0
}

// ForceRefreshTorrentCache refreshes torrent cache with real Prowlarr data for a specific series/season
// Only creates cache entries if real Prowlarr results are found
func (s *EpisodeDiscoveryService) ForceRefreshTorrentCache(seriesID string, season int) error {
	log.Infof("EpisodeDiscovery: Force refreshing torrent cache for %s S%d with real Prowlarr data", seriesID, season)

	// Get discovered episodes from database
	episodes, err := s.database.GetDiscoveredEpisodes(seriesID, season)
	if err != nil {
		return fmt.Errorf("failed to get discovered episodes: %w", err)
	}

	if len(episodes) == 0 {
		log.Debugf("EpisodeDiscovery: No discovered episodes to refresh for %s S%d", seriesID, season)
		return nil
	}

	log.Infof("EpisodeDiscovery: Refreshing %d episodes for %s S%d", len(episodes), seriesID, season)

	// Use efficient whole-series search instead of per-episode searches
	err = s.forceRefreshSeasonCache(seriesID, season, episodes)
	if err != nil {
		log.Errorf("EpisodeDiscovery: Failed to refresh season cache for %s S%d: %v", seriesID, season, err)
		return err
	}

	log.Infof("EpisodeDiscovery: Successfully refreshed torrent cache for %s S%d", seriesID, season)
	return nil
}

// forceRefreshSeasonCache efficiently refreshes cache for all episodes in a season with a single search
func (s *EpisodeDiscoveryService) forceRefreshSeasonCache(seriesID string, season int, episodes []database.EpisodeDiscovery) error {
	log.Debugf("EpisodeDiscovery: Starting efficient season cache refresh for %s S%d (%d episodes)", seriesID, season, len(episodes))

	title := s.getSeriesNameFromID(seriesID)
	if title == "" {
		title = seriesID
	}

	// Invalidate cache to force fresh search for force refresh operations
	s.seriesSearchCacheLock.Lock()
	delete(s.seriesSearchCache, seriesID)
	s.seriesSearchCacheLock.Unlock()

	// Use cached series search results (will fetch fresh since we just invalidated)
	allSeriesResults, err := s.GetSeriesSearchResults(seriesID)
	if err != nil {
		return fmt.Errorf("failed to get series results: %w", err)
	}

	// Group results by episode
	episodeGroups := make(map[int][]*prowlarr.Torrent)
	for _, torrent := range allSeriesResults {
		ti := titleparser.Parse(torrent.Title)
		if ti.FromSeason == season || ti.ToSeason == season {
			episodeGroups[ti.Episode] = append(episodeGroups[ti.Episode], torrent)
		}
	}

	// Create cache entries for each episode
	successCount := 0
	for _, episode := range episodes {
		episodeNum := episode.EpisodeNumber
		torrents := episodeGroups[episodeNum]

		if len(torrents) == 0 {
			log.Debugf("EpisodeDiscovery: No torrents found for %s S%dE%d", seriesID, season, episodeNum)
			continue
		}

		// Build records for this episode
		var records []appmodel.CachedStreamRecord
		for _, torrent := range torrents {
			ti := titleparser.Parse(torrent.Title)
			records = append(records, appmodel.CachedStreamRecord{
				ContentType: "series",
				ID:          seriesID,
				Season:      season,
				Episode:     episodeNum,
				MetaInfo: &appmodel.MetaInfo{
					Name:     fmt.Sprintf("%s S%02dE%02d", title, season, episodeNum),
					FromYear: 2000,
					ToYear:   2030,
				},
				Torrent:   torrent,
				TitleInfo: ti,
			})
		}

		// Create cache key and store
		cacheKey := fmt.Sprintf("series:%s:%d:%d", seriesID, season, episodeNum)
		s.database.ClearTorrentCache(cacheKey)

		torrentData, err := json.Marshal(records)
		if err != nil {
			log.Errorf("EpisodeDiscovery: Failed to serialize records for %s S%dE%d: %v", seriesID, season, episodeNum, err)
			continue
		}

		err = s.database.SetTorrentResults(cacheKey, seriesID, fmt.Sprintf("%s S%02dE%02d", title, season, episodeNum), "series", torrentData)
		if err != nil {
			log.Errorf("EpisodeDiscovery: Failed to store cache for %s S%dE%d: %v", seriesID, season, episodeNum, err)
			continue
		}

		successCount++
		log.Debugf("EpisodeDiscovery: Created cache entry for %s S%dE%d (%d torrents)", seriesID, season, episodeNum, len(records))
	}

	log.Infof("EpisodeDiscovery: Successfully created %d cache entries for %s S%d from %d series results",
		successCount, seriesID, season, len(allSeriesResults))
	return nil
}

// forceRefreshEpisodeCache forces a fresh search on Prowlarr and updates cache (legacy method, now uses season-wide search)
func (s *EpisodeDiscoveryService) forceRefreshEpisodeCache(seriesID string, season, episode int, episodeData *database.EpisodeDiscovery) error {
	// Get the episode from database
	episodes, err := s.database.GetDiscoveredEpisodes(seriesID, season)
	if err != nil {
		return fmt.Errorf("failed to get episode data: %w", err)
	}

	// Find the specific episode
	var targetEpisode *database.EpisodeDiscovery
	for _, ep := range episodes {
		if ep.EpisodeNumber == episode {
			targetEpisode = &ep
			break
		}
	}

	if targetEpisode == nil {
		return fmt.Errorf("episode %d not found in season %d", episode, season)
	}

	// Use the efficient season-wide method
	return s.forceRefreshSeasonCache(seriesID, season, []database.EpisodeDiscovery{*targetEpisode})
}

// min returns the minimum of two integers
func min(a, b int) int {
	if a < b {
		return a
	}
	return b
}

func (s *EpisodeDiscoveryService) getCachedIndexers() ([]*prowlarr.Indexer, error) {
	if s.prowlarrClient == nil {
		return nil, fmt.Errorf("prowlarr client not configured")
	}

	if s.indexersCacheTTL <= 0 {
		s.indexersCacheTTL = 5 * time.Minute
	}

	now := time.Now()

	// Read lock first for fast-path
	s.indexersCacheLock.RLock()
	cached := s.indexersCached
	expires := s.indexersCachedExpiry
	s.indexersCacheLock.RUnlock()

	if cached != nil && now.Before(expires) {
		return cached, nil
	}

	s.indexersCacheLock.Lock()
	defer s.indexersCacheLock.Unlock()

	// Double-check after acquiring write lock
	if s.indexersCached != nil && time.Now().Before(s.indexersCachedExpiry) {
		return s.indexersCached, nil
	}

	indexers, err := s.prowlarrClient.GetAllIndexers()
	if err != nil {
		return nil, fmt.Errorf("failed to get indexers: %w", err)
	}

	s.indexersCached = indexers
	s.indexersCachedAt = now
	s.indexersCachedExpiry = now.Add(s.indexersCacheTTL)
	return indexers, nil
}

func (s *EpisodeDiscoveryService) pruneSeriesNameCache() {
	if len(s.seriesNameCache) == 0 {
		return
	}

	now := time.Now()
	s.seriesNameCacheLock.Lock()
	for id, entry := range s.seriesNameCache {
		if entry == nil || now.After(entry.Expires) {
			delete(s.seriesNameCache, id)
		}
	}
	s.seriesNameCacheLock.Unlock()
}

func (s *EpisodeDiscoveryService) shouldRefreshIndexers() bool {
	s.indexersCacheLock.RLock()
	defer s.indexersCacheLock.RUnlock()
	return s.indexersCached == nil || time.Now().After(s.indexersCachedExpiry)
}

// InvalidateSeriesSearchCache invalidates cached search results for a specific series
func (s *EpisodeDiscoveryService) InvalidateSeriesSearchCache(seriesID string) {
	s.seriesSearchCacheLock.Lock()
	delete(s.seriesSearchCache, seriesID)
	s.seriesSearchCacheLock.Unlock()
	log.Debugf("EpisodeDiscovery: Invalidated series search cache for %s", seriesID)
}

// pruneSeriesSearchCache removes expired entries from the series search cache
func (s *EpisodeDiscoveryService) pruneSeriesSearchCache() {
	if len(s.seriesSearchCache) == 0 {
		return
	}

	now := time.Now()
	s.seriesSearchCacheLock.Lock()
	pruned := 0
	for id, entry := range s.seriesSearchCache {
		if entry == nil || now.After(entry.Expires) {
			delete(s.seriesSearchCache, id)
			pruned++
		}
	}
	s.seriesSearchCacheLock.Unlock()

	if pruned > 0 {
		log.Debugf("EpisodeDiscovery: Pruned %d expired series search cache entries", pruned)
	}
}
