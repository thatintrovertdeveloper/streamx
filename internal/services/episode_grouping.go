package services

import (
	"fmt"

	log "gitlab.com/dx616b/streamx/internal/logging"
	appmodel "gitlab.com/dx616b/streamx/internal/model"
	"gitlab.com/dx616b/streamx/internal/utils"
)

// EpisodeGroup represents a group of records for a specific episode
type EpisodeGroup struct {
	Season  int
	Episode int
	Records []appmodel.CachedStreamRecord
}

// GroupRecordsByEpisode groups series records by season/episode
// This is a pure function that can be used independently
func GroupRecordsByEpisode(
	records []appmodel.CachedStreamRecord,
	expectedIMDBID string,
	logFiltering bool,
) (map[string]EpisodeGroup, int, int) {
	episodeGroups := make(map[string]EpisodeGroup)
	skippedCount := 0
	filteredByIMDBIDCount := 0

	// Parse expected IMDB ID for validation
	expectedIMDBInt := ParseIMDBIDToUint(expectedIMDBID)

	for _, record := range records {
		// Validate IMDB ID if expected
		if expectedIMDBInt > 0 && record.MetaInfo != nil && record.MetaInfo.IMDBID > 0 {
			if record.MetaInfo.IMDBID != expectedIMDBInt {
				filteredByIMDBIDCount++
				torrentTitle := "unknown"
				if record.Torrent != nil {
					torrentTitle = record.Torrent.Title
				}
				if logFiltering {
					log.Debugf("EpisodeGrouping: Filtering out torrent '%s' - IMDB ID mismatch (expected: tt%d, got: tt%d)",
						torrentTitle, expectedIMDBInt, record.MetaInfo.IMDBID)
				}
				continue
			}
		}

		// Extract season/episode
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
			skippedCount++
			if logFiltering {
				log.Debugf("EpisodeGrouping: Skipping record without season/episode info - Season=%d, Episode=%d, TitleInfo=%v",
					record.Season, record.Episode, record.TitleInfo != nil)
			}
			continue
		}

		// Update record with extracted season/episode
		record.Season = season
		record.Episode = episode

		// Create episode key
		episodeKey := fmt.Sprintf("S%02dE%02d", season, episode)

		// Add to group
		group := episodeGroups[episodeKey]
		group.Season = season
		group.Episode = episode
		group.Records = append(group.Records, record)
		episodeGroups[episodeKey] = group
	}

	if filteredByIMDBIDCount > 0 {
		log.Infof("EpisodeGrouping: Filtered out %d torrents with incorrect IMDB ID (expected: %s)", filteredByIMDBIDCount, expectedIMDBID)
	}

	return episodeGroups, skippedCount, filteredByIMDBIDCount
}

// BuildSeriesContentID builds a content ID for series with season/episode
func BuildSeriesContentID(imdbID string, season, episode int) string {
	if imdbID != "" {
		return fmt.Sprintf("%s_%d_%d", imdbID, season, episode)
	}
	return fmt.Sprintf("%d_%d", season, episode)
}

// ExtractExpectedIMDBID extracts the expected IMDB ID from ContentID
func ExtractExpectedIMDBID(contentID string, records []appmodel.CachedStreamRecord) string {
	if contentID != "" {
		baseID, _, _, _ := utils.ParseContentID(contentID)
		if baseID != "" {
			return baseID
		}
	}
	// Fallback: try to extract from first record's ID
	if len(records) > 0 && records[0].ID != "" {
		return records[0].ID
	}
	return ""
}

// Note: parseIMDBIDToUint has been moved to torrent_validation.go as ParseIMDBIDToUint()

