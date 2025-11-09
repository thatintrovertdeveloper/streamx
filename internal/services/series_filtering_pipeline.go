package services

import (
	"fmt"

	log "gitlab.com/dx616b/streamx/internal/logging"
	appmodel "gitlab.com/dx616b/streamx/internal/model"
	"gitlab.com/dx616b/streamx/internal/utils"
)

// SeriesFilteringPipeline provides series-specific filtering operations
type SeriesFilteringPipeline struct {
	basePipeline *FilteringPipeline
}

// NewSeriesFilteringPipeline creates a new series filtering pipeline
func NewSeriesFilteringPipeline(userData PipelineUserDataInterface) *SeriesFilteringPipeline {
	return &SeriesFilteringPipeline{
		basePipeline: NewFilteringPipeline(userData),
	}
}

// ProcessCachedStreamRecords processes series torrents with series-specific validation and filtering
func (sfp *SeriesFilteringPipeline) ProcessCachedStreamRecords(
	records []appmodel.CachedStreamRecord,
	options FilteringOptions,
) ([]appmodel.CachedStreamRecord, FilteringResult) {
	log.Debugf("SeriesFilteringPipeline: Processing %d series records", len(records))

	// Ensure contentType is set to series
	options.ContentType = "series"

	// For series, we need to group by episode and process each episode separately
	// This ensures we get the best torrents per episode
	episodeGroups := make(map[string][]appmodel.CachedStreamRecord)

	for _, record := range records {
		// Skip records without season/episode info
		season := record.Season
		episode := record.Episode

		// Try to extract from TitleInfo if not set
		if season == 0 && record.TitleInfo != nil {
			season = record.TitleInfo.FromSeason
		}
		if episode == 0 && record.TitleInfo != nil {
			episode = record.TitleInfo.Episode
		}

		// Skip if still no season/episode
		if season == 0 || episode == 0 {
			continue
		}

		// Update record with extracted season/episode
		record.Season = season
		record.Episode = episode

		// Group by episode
		episodeKey := fmt.Sprintf("S%02dE%02d", season, episode)
		episodeGroups[episodeKey] = append(episodeGroups[episodeKey], record)
	}

	// Process each episode group separately to get best torrents per episode
	var allFilteredRecords []appmodel.CachedStreamRecord
	var totalOriginalCount int
	var totalFilteredCount int

	for episodeKey, episodeRecords := range episodeGroups {
		// Build ContentID with season/episode for series-specific scoring
		firstRecord := episodeRecords[0]
		season := firstRecord.Season
		episode := firstRecord.Episode

		// Extract IMDB ID from ContentID or record
		imdbID := ""
		if options.ContentID != "" {
			imdbID = options.ContentID
		} else if firstRecord.ID != "" {
			imdbID = firstRecord.ID
		}

		// Build series ContentID format: "tt1234567_season_episode"
		if imdbID != "" {
			options.ContentID = fmt.Sprintf("%s_%d_%d", imdbID, season, episode)
		} else {
			options.ContentID = fmt.Sprintf("%d_%d", season, episode)
		}

		totalOriginalCount += len(episodeRecords)

		// Process this episode through pipeline
		filtered, result := sfp.basePipeline.ProcessCachedStreamRecords(episodeRecords, options)

		totalFilteredCount += result.FilteredCount
		allFilteredRecords = append(allFilteredRecords, filtered...)

		if _, s, e, ok := utils.ParseContentID(options.ContentID); ok {
			log.Debugf("SeriesFilteringPipeline: %s processed %d → %d records (S%02dE%02d)", episodeKey, len(episodeRecords), len(filtered), s, e)
		} else {
			log.Debugf("SeriesFilteringPipeline: %s processed %d → %d records", episodeKey, len(episodeRecords), len(filtered))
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
		log.Debugf("SeriesFilteringPipeline: Final result - %d episodes, %d records (original: %d, filtered: %d, final: %d)",
			len(episodeGroups), len(allFilteredRecords), totalOriginalCount, totalFilteredCount, len(allFilteredRecords))
	}

	return allFilteredRecords, finalResult
}

// SetUserData updates the user data for the pipeline
func (sfp *SeriesFilteringPipeline) SetUserData(userData PipelineUserDataInterface) {
	if sfp.basePipeline != nil {
		sfp.basePipeline.SetUserData(userData)
	}
}
