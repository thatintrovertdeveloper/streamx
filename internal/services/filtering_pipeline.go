package services

import (
	"slices"
	"strconv"
	"strings"

	"gitlab.com/dx616b/streamx/internal/config"
	log "gitlab.com/dx616b/streamx/internal/logging"
	appmodel "gitlab.com/dx616b/streamx/internal/model"
	"gitlab.com/dx616b/streamx/internal/utils"
)

// FilteringPipeline provides a unified interface for all torrent filtering operations
// across the application. It consolidates filtering, quality scoring, sorting, and
// top N limiting into a single, consistent pipeline.
type FilteringPipeline struct {
	userData         PipelineUserDataInterface
	filteringService *FilteringService
}

// FilteringOptions configures the filtering pipeline behavior
type FilteringOptions struct {
	// ContentType: "movie" or "series"
	ContentType string
	// ContentID: IMDB ID or "ttXXXX:season:episode" for series
	ContentID string
	// TopN: Maximum number of results to return (0 = use user config)
	TopN int
	// MinScore: Minimum quality score threshold (0 = use user config)
	MinScore float64
	// MinSeeders: Minimum seeders threshold (0 = use user config)
	MinSeeders int
	// SortMethod: "quality", "size", "seeders", "resolution", "date" ("" = use user config)
	SortMethod string
	// ApplyUserFiltering: Whether to apply user-defined filtering rules
	ApplyUserFiltering bool
	// ApplyFallback: Whether to apply fallback logic if no results pass filtering
	ApplyFallback bool
	// LogFiltering: Whether to log filtering decisions
	LogFiltering bool
}

// FilteringResult contains the results of the filtering pipeline
type FilteringResult struct {
	// FilteredRecords: Records that passed all filtering criteria
	FilteredRecords []FilterRecord
	// OriginalCount: Number of records before filtering
	OriginalCount int
	// FilteredCount: Number of records after user filtering
	FilteredCount int
	// FinalCount: Number of records in final result
	FinalCount int
	// AppliedUserFiltering: Whether user filtering was applied
	AppliedUserFiltering bool
	// AppliedFallback: Whether fallback logic was used
	AppliedFallback bool
	// FilteringStats: Statistics about filtering decisions
	FilteringStats FilteringStats
}

// FilteringStats provides detailed statistics about filtering decisions
type FilteringStats struct {
	ExcludedByResolution int
	ExcludedBySize       int
	ExcludedBySeeders    int
	ExcludedByQuality    int
	ExcludedByScore      int
	ExcludedByUserRules  int
}

// NewFilteringPipeline creates a new filtering pipeline
func NewFilteringPipeline(userData PipelineUserDataInterface) *FilteringPipeline {
	return &FilteringPipeline{
		userData:         userData,
		filteringService: GetFilteringService(),
	}
}

// SetUserData updates the user data for the pipeline
func (fp *FilteringPipeline) SetUserData(userData PipelineUserDataInterface) {
	fp.userData = userData
}

// GetPreferredResolution returns the preferred resolution from user config
func (fp *FilteringPipeline) GetPreferredResolution() int {
	return fp.getPreferredResolution()
}

// ProcessTorrents is the main entry point for filtering torrents. It applies
// user-defined filtering, quality scoring, sorting, and top N limiting in a
// consistent manner across all parts of the application.
func (fp *FilteringPipeline) ProcessTorrents(
	records []FilterRecord,
	options FilteringOptions,
) FilteringResult {
	log.Debugf("FilteringPipeline.ProcessTorrents: processing %d torrents", len(records))
	result := FilteringResult{
		OriginalCount:  len(records),
		FilteringStats: FilteringStats{},
	}

	if len(records) == 0 {
		return result
	}

	// Store original records for fallback (before any filtering)
	originalRecords := make([]FilterRecord, len(records))
	copy(originalRecords, records)

	// Step 1: Apply user-defined filtering if requested
	if options.ApplyUserFiltering && fp.userData != nil {
		excludeFilter := fp.filteringService.CreateExcludeFilter(fp.userData)
		filteredRecords := make([]FilterRecord, 0, len(records))

		for _, record := range records {
			if !excludeFilter(record) {
				filteredRecords = append(filteredRecords, record)
			} else {
				// Track filtering statistics
				fp.updateFilteringStats(record, &result.FilteringStats)
			}
		}

		records = filteredRecords
		result.FilteredCount = len(records)
		result.AppliedUserFiltering = true

		if options.LogFiltering {
			log.Debugf("FilteringPipeline: User filtering reduced %d → %d records",
				result.OriginalCount, result.FilteredCount)
		}
	} else {
		result.FilteredCount = result.OriginalCount
	}

	// Step 2: Apply fallback logic if no records pass filtering
	if len(records) == 0 && options.ApplyFallback {
		if options.LogFiltering {
			log.Debugf("FilteringPipeline: No records passed filtering, applying fallback to %d original records", len(originalRecords))
		}

		// Use stored original records for fallback (pass userData to respect excluded qualities)
		records = fp.filteringService.FallbackTop(originalRecords, options.ContentType, options.ContentID, fp.getTopN(options), fp.userData)
		result.AppliedFallback = true

		if options.LogFiltering {
			log.Debugf("FilteringPipeline: Fallback returned %d records", len(records))
		}
	}

	// Step 3: Apply quality scoring and sorting
	if len(records) > 0 {
		records = fp.ApplyQualityScoringAndSorting(records, options)
	}

	// Step 4: Apply final gating (min score, min seeders) BEFORE top N limiting
	// This ensures we filter by score first, then take top N from the filtered results
	// Prevents empty results when top N torrents all fail score threshold
	records = fp.applyFinalGating(records, options)

	// Step 5: Skip top N limiting - caller will prune after fetching InfoHash
	// This allows fetching InfoHash only for records that will actually be stored
	// The caller (TraktService, CacheRequestService, etc.) will fetch InfoHash until topN,
	// then prune, which is more efficient than pruning first then fetching InfoHash for pruned records
	topN := fp.getTopN(options)
	if options.LogFiltering {
		log.Debugf("FilteringPipeline: Skipping pruning (caller will prune after InfoHash fetch), %d records remaining (topN=%d)", len(records), topN)
	}

	// Step 6: Fallback if score filtering removed all results
	if len(records) == 0 && options.ApplyFallback && len(originalRecords) > 0 {
		if options.LogFiltering {
			log.Debugf("FilteringPipeline: Score filtering removed all records, applying fallback to %d original records", len(originalRecords))
		}
		// Use fallback but still apply top N
		records = fp.filteringService.FallbackTop(originalRecords, options.ContentType, options.ContentID, topN, fp.userData)
		result.AppliedFallback = true
		if options.LogFiltering {
			log.Debugf("FilteringPipeline: Fallback returned %d records after score filtering", len(records))
		}
	}

	result.FilteredRecords = records
	result.FinalCount = len(records)

	if options.LogFiltering {
		log.Debugf("FilteringPipeline: Final result: %d records (original: %d, filtered: %d, final: %d)",
			result.FinalCount, result.OriginalCount, result.FilteredCount, result.FinalCount)
	}

	return result
}

// ProcessCachedStreamRecords processes CachedStreamRecord slices (used by cache operations)
// This is the unified pipeline that handles both movies and series based on contentType
func (fp *FilteringPipeline) ProcessCachedStreamRecords(
	records []appmodel.CachedStreamRecord,
	options FilteringOptions,
) ([]appmodel.CachedStreamRecord, FilteringResult) {
	log.Debugf("FilteringPipeline.ProcessCachedStreamRecords: processing %d records (contentType: %s)", len(records), options.ContentType)

	// Ensure contentType is set
	if options.ContentType == "" {
		log.Warn("FilteringPipeline: contentType not set, defaulting to 'movie'")
		options.ContentType = "movie"
	}

	// For series: group by episode first, then process each episode group
	if options.ContentType == "series" {
		return fp.processSeriesRecords(records, options)
	}

	// For movies: process directly
	return fp.processMovieRecords(records, options)
}

// processMovieRecords processes movie records directly (no episode grouping needed)
func (fp *FilteringPipeline) processMovieRecords(
	records []appmodel.CachedStreamRecord,
	options FilteringOptions,
) ([]appmodel.CachedStreamRecord, FilteringResult) {
	// Ensure contentType is set to movie
	options.ContentType = "movie"

	// Convert to FilterRecord interface
	filterRecords := make([]FilterRecord, 0, len(records))
	for i := range records {
		filterRecords = append(filterRecords, &cacheRecordAdapter{&records[i]})
	}

	// Process through pipeline
	result := fp.ProcessTorrents(filterRecords, options)

	// Convert back to CachedStreamRecord
	finalRecords := make([]appmodel.CachedStreamRecord, 0, len(result.FilteredRecords))
	for _, record := range result.FilteredRecords {
		if adapter, ok := record.(*cacheRecordAdapter); ok {
			finalRecords = append(finalRecords, *adapter.r)
		}
	}

	return finalRecords, result
}

// processSeriesRecords processes series records by grouping by episode first
func (fp *FilteringPipeline) processSeriesRecords(
	records []appmodel.CachedStreamRecord,
	options FilteringOptions,
) ([]appmodel.CachedStreamRecord, FilteringResult) {
	// Ensure contentType is set to series
	options.ContentType = "series"

	// Extract expected IMDB ID from ContentID
	expectedIMDBID := ExtractExpectedIMDBID(options.ContentID, records)

	// Group records by episode
	episodeGroups, skippedCount, filteredByIMDBIDCount := GroupRecordsByEpisode(
		records, expectedIMDBID, options.LogFiltering)

	// Log statistics
	if filteredByIMDBIDCount > 0 {
		log.Infof("FilteringPipeline: Filtered out %d torrents with incorrect IMDB ID", filteredByIMDBIDCount)
	}

	// Log warning if all records were skipped
	if skippedCount == len(records) && len(records) > 0 {
		log.Warnf("FilteringPipeline: ALL %d series records were skipped due to missing season/episode info! Records need Season/Episode or TitleInfo.FromSeason/Episode to be set.", len(records))
	}

	// If no episode groups, return empty result
	if len(episodeGroups) == 0 {
		log.Warnf("FilteringPipeline: No episode groups created - all %d records were skipped", len(records))
		return []appmodel.CachedStreamRecord{}, FilteringResult{
			OriginalCount:        len(records),
			FilteredCount:        0,
			FinalCount:           0,
			AppliedUserFiltering: true,
			AppliedFallback:      false,
		}
	}

	// Process each episode group separately to get best torrents per episode
	var allFilteredRecords []appmodel.CachedStreamRecord
	var totalOriginalCount int
	var totalFilteredCount int

	for episodeKey, episodeGroup := range episodeGroups {
		if len(episodeGroup.Records) == 0 {
			log.Warnf("FilteringPipeline: Empty episode group for %s, skipping", episodeKey)
			continue
		}

		// Build series ContentID format: "tt1234567_season_episode" for proper scoring
		imdbID := expectedIMDBID
		if imdbID == "" && len(episodeGroup.Records) > 0 {
			imdbID = episodeGroup.Records[0].ID
		}

		options.ContentID = BuildSeriesContentID(imdbID, episodeGroup.Season, episodeGroup.Episode)
		// Keep contentType as series for proper scoring
		options.ContentType = "series"
		totalOriginalCount += len(episodeGroup.Records)

		// Process this episode group - convert to FilterRecord and process
		filterRecords := make([]FilterRecord, 0, len(episodeGroup.Records))
		for i := range episodeGroup.Records {
			filterRecords = append(filterRecords, &cacheRecordAdapter{&episodeGroup.Records[i]})
		}

		episodeResult := fp.ProcessTorrents(filterRecords, options)

		// Convert back to CachedStreamRecord
		episodeFiltered := make([]appmodel.CachedStreamRecord, 0, len(episodeResult.FilteredRecords))
		for _, record := range episodeResult.FilteredRecords {
			if adapter, ok := record.(*cacheRecordAdapter); ok {
				episodeFiltered = append(episodeFiltered, *adapter.r)
			}
		}

		totalFilteredCount += episodeResult.FilteredCount
		allFilteredRecords = append(allFilteredRecords, episodeFiltered...)

		if options.LogFiltering {
			log.Debugf("FilteringPipeline: %s processed %d → %d records (S%02dE%02d)",
				episodeKey, len(episodeGroup.Records), len(episodeFiltered), episodeGroup.Season, episodeGroup.Episode)
		}
	}

	finalResult := FilteringResult{
		OriginalCount:        totalOriginalCount,
		FilteredCount:        totalFilteredCount,
		FinalCount:           len(allFilteredRecords),
		AppliedUserFiltering: true,
		AppliedFallback:      false,
	}

	if options.LogFiltering {
		log.Debugf("FilteringPipeline: Series final result - %d episodes, %d records (original: %d, filtered: %d, final: %d)",
			len(episodeGroups), len(allFilteredRecords), totalOriginalCount, totalFilteredCount, len(allFilteredRecords))
	}

	return allFilteredRecords, finalResult
}

// getTopN returns the top N value to use, considering user config and options
func (fp *FilteringPipeline) getTopN(options FilteringOptions) int {
	if options.TopN > 0 {
		if options.LogFiltering {
			log.Debugf("FilteringPipeline.getTopN: Using options.TopN=%d", options.TopN)
		}
		return options.TopN
	}

	if fp.userData != nil {
		if v := fp.userData.GetPruneTopN(); v != "" {
			if n, err := strconv.Atoi(v); err == nil && n > 0 {
				if options.LogFiltering {
					log.Debugf("FilteringPipeline.getTopN: Using userData.GetPruneTopN()=%s (parsed as %d)", v, n)
				}
				return n
			} else if options.LogFiltering {
				log.Debugf("FilteringPipeline.getTopN: Failed to parse GetPruneTopN()='%s': %v", v, err)
			}
		} else if options.LogFiltering {
			log.Debugf("FilteringPipeline.getTopN: userData.GetPruneTopN() returned empty string")
		}
	} else if options.LogFiltering {
		log.Debugf("FilteringPipeline.getTopN: fp.userData is nil")
	}

	// Default fallback
	if options.LogFiltering {
		log.Debugf("FilteringPipeline.getTopN: Using default fallback=5")
	}
	return 5
}

// getMinScore returns the minimum score threshold to use
// Returns -1 if score filtering is disabled (0 or negative value)
func (fp *FilteringPipeline) getMinScore(options FilteringOptions) float64 {
	if options.MinScore > 0 {
		return options.MinScore
	}
	if options.MinScore == 0 {
		return -1 // 0 means disabled
	}

	if fp.userData != nil {
		if v := fp.userData.GetMinScore(); v != "" {
			if f, err := strconv.ParseFloat(v, 64); err == nil {
				if f > 0 {
					return f
				}
				// 0 or negative means disabled
				return -1
			}
		}
	}

	// Default fallback
	return -1.0 // No minimum score
}

// getMinSeeders returns the minimum seeders threshold to use
func (fp *FilteringPipeline) getMinSeeders(options FilteringOptions) int {
	if options.MinSeeders > 0 {
		return options.MinSeeders
	}

	if fp.userData != nil {
		if v := fp.userData.GetMinSeeders(); v != "" {
			if n, err := strconv.Atoi(v); err == nil && n >= 0 {
				return n
			}
		}
	}

	// Default fallback
	return 0 // No minimum seeders
}

// getPreferredResolution returns the preferred resolution to use for quality scoring
func (fp *FilteringPipeline) getPreferredResolution() int {
	if fp.userData != nil {
		if v := fp.userData.GetPreferredResolution(); v != "" {
			if n, err := strconv.Atoi(v); err == nil && n > 0 {
				return n
			}
		}
	}

	// Default fallback
	return 1080 // Default to 1080p
}

// getSortMethod returns the sort method to use
func (fp *FilteringPipeline) getSortMethod(options FilteringOptions) string {
	if options.SortMethod != "" {
		return options.SortMethod
	}

	if fp.userData != nil {
		if v := fp.userData.GetSortMethod(); v != "" {
			return v
		}
	}

	// Default fallback
	return "quality"
}

// ApplyQualityScoringAndSorting applies quality scoring and sorting to records
// This is a public method for sorting-only operations (when filtering is already done)
func (fp *FilteringPipeline) ApplyQualityScoringAndSorting(
	records []FilterRecord,
	options FilteringOptions,
) []FilterRecord {
	if len(records) == 0 {
		return records
	}

	// Convert to interface expected by sorting functions
	typed := make([]utils.StreamRecordForSorting, 0, len(records))
	for _, r := range records {
		typed = append(typed, r)
	}

	// Sort based on method
	sortMethod := fp.getSortMethod(options)
	preferredResolution := fp.getPreferredResolution()
	var sorted []utils.StreamRecordForSorting

	if options.LogFiltering {
		log.Debugf("FilteringPipeline: Sorting %d records by method: %s (preferred resolution: %dp)", len(typed), sortMethod, preferredResolution)
	}

	switch sortMethod {
	case "size":
		sorted = pipelineSortBySize(typed)
	case "seeders":
		sorted = pipelineSortBySeeders(typed)
	case "resolution":
		sorted = pipelineSortByResolution(typed)
	case "date":
		sorted = pipelineSortByDate(typed)
	default: // "quality" or any other value
		if options.ContentType == "series" {
			// For series, use series-specific sorting if we have season/episode info
			parts := strings.Split(options.ContentID, ":")
			if len(parts) >= 3 {
				if season, err := strconv.Atoi(parts[1]); err == nil {
					if episode, err := strconv.Atoi(parts[2]); err == nil {
						sorted = utils.SortBySeriesQualityScore(typed, season, episode, preferredResolution)
						if options.LogFiltering {
							log.Debugf("FilteringPipeline: Using series quality score sorting for S%02dE%02d", season, episode)
						}
					} else {
						sorted = utils.SortByQualityScore(typed, preferredResolution)
					}
				} else {
					sorted = utils.SortByQualityScore(typed, preferredResolution)
				}
			} else {
				sorted = utils.SortByQualityScore(typed, preferredResolution)
			}
		} else {
			sorted = utils.SortByQualityScore(typed, preferredResolution)
		}
	}

	// Convert back to FilterRecord
	result := make([]FilterRecord, 0, len(sorted))
	for _, v := range sorted {
		if fr, ok := v.(FilterRecord); ok {
			result = append(result, fr)
		}
	}

	return result
}

// applyFinalGating applies final gating based on min score and min seeders
func (fp *FilteringPipeline) applyFinalGating(
	records []FilterRecord,
	options FilteringOptions,
) []FilterRecord {
	if len(records) == 0 {
		return records
	}

	minScore := fp.getMinScore(options)
	minSeeders := fp.getMinSeeders(options)

	if options.LogFiltering {
		log.Debugf("FilteringPipeline: Final gating start - records=%d, minScore=%.2f, minSeeders=%d", len(records), minScore, minSeeders)
	}

	// If no gating criteria, return as-is
	if minScore < 0 && minSeeders <= 0 {
		if options.LogFiltering {
			log.Debug("FilteringPipeline: Final gating skipped (no criteria)")
		}
		return records
	}

	filtered := make([]FilterRecord, 0, len(records))
	for _, record := range records {
		// Check min seeders
		if minSeeders > 0 && record.GetTorrent() != nil {
			if int(record.GetTorrent().Seeders) < minSeeders {
				continue
			}
		}

		// Check min score
		if minScore >= 0 {
			preferredResolution := fp.getPreferredResolution()
			var score float64
			if options.ContentType == "series" {
				parts := strings.Split(options.ContentID, ":")
				if len(parts) >= 3 {
					if season, err := strconv.Atoi(parts[1]); err == nil {
						if episode, err := strconv.Atoi(parts[2]); err == nil {
							score = utils.CalculateSeriesQualityScore(record, season, episode, preferredResolution)
						} else {
							score = utils.CalculateQualityScore(record, preferredResolution)
						}
					} else {
						score = utils.CalculateQualityScore(record, preferredResolution)
					}
				} else {
					score = utils.CalculateQualityScore(record, preferredResolution)
				}
			} else {
				score = utils.CalculateQualityScore(record, preferredResolution)
			}

			if score < minScore {
				continue
			}
		}

		filtered = append(filtered, record)
	}

	if options.LogFiltering {
		log.Debugf("FilteringPipeline: Final gating end - kept=%d, removed=%d (minSeeders=%d, minScore=%.2f)", len(filtered), len(records)-len(filtered), minSeeders, minScore)
	}

	return filtered
}

// updateFilteringStats updates filtering statistics based on why a record was excluded
func (fp *FilteringPipeline) updateFilteringStats(record FilterRecord, stats *FilteringStats) {
	if record == nil || record.GetTorrent() == nil || record.GetTitleInfo() == nil {
		return
	}

	torrent := record.GetTorrent()
	titleInfo := record.GetTitleInfo()

	// Check resolution
	if titleInfo.Resolution == 0 {
		stats.ExcludedByResolution++
		return
	}

	// Check size (if we have user data)
	if fp.userData != nil {
		if minSizeStr := fp.userData.GetMinSize(); minSizeStr != "" {
			if minSizeGB, err := strconv.ParseFloat(minSizeStr, 64); err == nil {
				minSizeBytes := uint64(minSizeGB * 1024 * 1024 * 1024)
				if uint64(torrent.Size) < minSizeBytes {
					stats.ExcludedBySize++
					return
				}
			}
		}
	}

	// Check seeders
	if fp.userData != nil {
		if minSeedersStr := fp.userData.GetMinSeeders(); minSeedersStr != "" {
			if minSeeders, err := strconv.Atoi(minSeedersStr); err == nil {
				if int(torrent.Seeders) < minSeeders {
					stats.ExcludedBySeeders++
					return
				}
			}
		}
	}

	// Default to user rules
	stats.ExcludedByUserRules++
}

// DefaultFilteringOptions returns default filtering options
func DefaultFilteringOptions() FilteringOptions {
	return FilteringOptions{
		ContentType:        "movie",
		ContentID:          "",
		TopN:               0,  // Use user config
		MinScore:           0,  // Use user config
		MinSeeders:         0,  // Use user config
		SortMethod:         "", // Use user config
		ApplyUserFiltering: true,
		ApplyFallback:      true,
		LogFiltering:       false,
	}
}

// CacheOptimizationOptions returns filtering options for cache optimization
func CacheOptimizationOptions() FilteringOptions {
	return FilteringOptions{
		ContentType:        "movie",
		ContentID:          "",
		TopN:               0,  // Use user config
		MinScore:           0,  // Use user config
		MinSeeders:         0,  // Use user config
		SortMethod:         "", // Use user config
		ApplyUserFiltering: true,
		ApplyFallback:      false, // No fallback for cache optimization
		LogFiltering:       true,
	}
}

// PreCachingOptions returns filtering options for pre-caching operations
func PreCachingOptions() FilteringOptions {
	return FilteringOptions{
		ContentType:        "movie",
		ContentID:          "",
		TopN:               0,  // Use user config
		MinScore:           0,  // Use user config
		MinSeeders:         0,  // Use user config
		SortMethod:         "", // Use user config
		ApplyUserFiltering: true,
		ApplyFallback:      false, // No fallback for pre-caching - respect user filters
		LogFiltering:       true,
	}
}

// OnDemandSearchOptions returns filtering options for on-demand searches
func OnDemandSearchOptions() FilteringOptions {
	return FilteringOptions{
		ContentType:        "movie",
		ContentID:          "",
		TopN:               0,  // Use user config
		MinScore:           0,  // Use user config
		MinSeeders:         0,  // Use user config
		SortMethod:         "", // Use user config
		ApplyUserFiltering: true,
		ApplyFallback:      true,
		LogFiltering:       false,
	}
}

// PipelineUserDataInterface defines the interface for user data access in the pipeline
type PipelineUserDataInterface interface {
	GetMinResolution() string
	GetMaxResolution() string
	GetMinSize() string
	GetMaxSize() string
	GetMinSeeders() string
	GetExcludedQualities() string
	GetPruneTopN() string
	GetMinScore() string
	GetSortMethod() string
	GetPreferredResolution() string
}

// PipelineUserDataAdapter adapts config.UserConfig to PipelineUserDataInterface
type PipelineUserDataAdapter struct {
	Config *config.UserConfig
}

func (d *PipelineUserDataAdapter) GetProwlarrURL() string {
	return d.Config.ProwlarrURL
}

func (d *PipelineUserDataAdapter) GetProwlarrAPIKey() string {
	return d.Config.ProwlarrAPIKey
}


func (d *PipelineUserDataAdapter) GetMinResolution() string {
	return strconv.Itoa(d.Config.MinResolution)
}

func (d *PipelineUserDataAdapter) GetMaxResolution() string {
	return strconv.Itoa(d.Config.MaxResolution)
}

func (d *PipelineUserDataAdapter) GetMinSize() string {
	return strconv.FormatFloat(d.Config.MinSizeGB, 'f', 1, 64)
}

func (d *PipelineUserDataAdapter) GetMaxSize() string {
	return strconv.FormatFloat(d.Config.MaxSizeGB, 'f', 1, 64)
}

func (d *PipelineUserDataAdapter) GetMinSeeders() string {
	return strconv.Itoa(d.Config.MinSeeders)
}

func (d *PipelineUserDataAdapter) GetExcludedQualities() string {
	return d.Config.GetExcludedQualitiesString()
}

func (d *PipelineUserDataAdapter) GetSearchTimeout() string {
	return strconv.Itoa(d.Config.SearchTimeout)
}

func (d *PipelineUserDataAdapter) GetPruneTopN() string {
	return strconv.Itoa(d.Config.PruneTopN)
}

func (d *PipelineUserDataAdapter) GetMinScore() string {
	return strconv.FormatFloat(d.Config.MinScore, 'f', 1, 64)
}

func (d *PipelineUserDataAdapter) GetUserConfig() *config.UserConfig {
	return d.Config
}

func (d *PipelineUserDataAdapter) GetSortMethod() string {
	return d.Config.SortMethod
}

func (d *PipelineUserDataAdapter) GetPreferredResolution() string {
	return strconv.Itoa(d.Config.PreferredResolution)
}

// UserDataToPipelineAdapter adapts UserDataInterface to PipelineUserDataInterface
type UserDataToPipelineAdapter struct {
	userData UserDataInterface
}

func (a *UserDataToPipelineAdapter) GetProwlarrURL() string {
	return a.userData.GetProwlarrURL()
}

func (a *UserDataToPipelineAdapter) GetProwlarrAPIKey() string {
	return a.userData.GetProwlarrAPIKey()
}


func (a *UserDataToPipelineAdapter) GetMinResolution() string {
	return a.userData.GetMinResolution()
}

func (a *UserDataToPipelineAdapter) GetMaxResolution() string {
	return a.userData.GetMaxResolution()
}

func (a *UserDataToPipelineAdapter) GetMinSize() string {
	return a.userData.GetMinSize()
}

func (a *UserDataToPipelineAdapter) GetMaxSize() string {
	return a.userData.GetMaxSize()
}

func (a *UserDataToPipelineAdapter) GetMinSeeders() string {
	return a.userData.GetMinSeeders()
}

func (a *UserDataToPipelineAdapter) GetExcludedQualities() string {
	return a.userData.GetExcludedQualities()
}

func (a *UserDataToPipelineAdapter) GetSearchTimeout() string {
	return a.userData.GetSearchTimeout()
}

func (a *UserDataToPipelineAdapter) GetPruneTopN() string {
	return a.userData.GetPruneTopN()
}

func (a *UserDataToPipelineAdapter) GetMinScore() string {
	return a.userData.GetMinScore()
}

func (a *UserDataToPipelineAdapter) GetUserConfig() *config.UserConfig {
	return a.userData.GetUserConfig()
}

func (a *UserDataToPipelineAdapter) GetSortMethod() string {
	if config := a.GetUserConfig(); config != nil && config.SortMethod != "" {
		return config.SortMethod
	}
	return "quality" // Default fallback
}

func (a *UserDataToPipelineAdapter) GetPreferredResolution() string {
	if ud, ok := a.userData.(interface{ GetPreferredResolution() string }); ok {
		return ud.GetPreferredResolution()
	}
	// Fallback to default if interface not implemented
	return "1080"
}

// Helper functions for sorting (these should be moved to utils package)
func pipelineSortBySize(records []utils.StreamRecordForSorting) []utils.StreamRecordForSorting {
	if len(records) == 0 {
		return records
	}

	slices.SortFunc(records, func(r1, r2 utils.StreamRecordForSorting) int {
		t1, t2 := r1.GetTorrent(), r2.GetTorrent()
		if t1 == nil || t2 == nil {
			return 0
		}

		size1 := t1.Size
		size2 := t2.Size

		// Sort by size (descending - larger files first)
		if size1 > size2 {
			return -1
		}
		if size1 < size2 {
			return 1
		}
		return 0
	})
	return records
}

func pipelineSortBySeeders(records []utils.StreamRecordForSorting) []utils.StreamRecordForSorting {
	if len(records) == 0 {
		return records
	}

	slices.SortFunc(records, func(r1, r2 utils.StreamRecordForSorting) int {
		t1, t2 := r1.GetTorrent(), r2.GetTorrent()
		if t1 == nil || t2 == nil {
			return 0
		}

		seeders1 := t1.Seeders
		seeders2 := t2.Seeders

		// Sort by seeders (descending - more seeders first)
		if seeders1 > seeders2 {
			return -1
		}
		if seeders1 < seeders2 {
			return 1
		}
		return 0
	})
	return records
}

func pipelineSortByResolution(records []utils.StreamRecordForSorting) []utils.StreamRecordForSorting {
	if len(records) == 0 {
		return records
	}

	slices.SortFunc(records, func(r1, r2 utils.StreamRecordForSorting) int {
		ti1, ti2 := r1.GetTitleInfo(), r2.GetTitleInfo()
		if ti1 == nil || ti2 == nil {
			return 0
		}

		res1 := ti1.Resolution
		res2 := ti2.Resolution

		// Sort by resolution (descending - higher resolution first)
		if res1 > res2 {
			return -1
		}
		if res1 < res2 {
			return 1
		}
		return 0
	})
	return records
}

func pipelineSortByDate(records []utils.StreamRecordForSorting) []utils.StreamRecordForSorting {
	if len(records) == 0 {
		return records
	}

	// Since no date field is available in the torrent data,
	// fall back to sorting by seeders (newer torrents typically have more seeders)
	slices.SortFunc(records, func(r1, r2 utils.StreamRecordForSorting) int {
		t1, t2 := r1.GetTorrent(), r2.GetTorrent()
		if t1 == nil || t2 == nil {
			return 0
		}

		seeders1 := t1.Seeders
		seeders2 := t2.Seeders

		// Sort by seeders (descending - more seeders first, as proxy for newer)
		if seeders1 > seeders2 {
			return -1
		}
		if seeders1 < seeders2 {
			return 1
		}
		return 0
	})
	return records
}
