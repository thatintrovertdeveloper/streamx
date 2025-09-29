package services

import (
	"strings"

	"gitlab.com/dx616b/streamx/internal/config"
	"gitlab.com/dx616b/streamx/internal/prowlarr"
	"gitlab.com/dx616b/streamx/internal/titleparser"
	"gitlab.com/dx616b/streamx/internal/utils"
	log "gitlab.com/dx616b/streamx/internal/logging"
)

// UnifiedFilteringService provides filtering and sorting using unified user configuration
type UnifiedFilteringService struct {
	userConfig *config.UserConfig
}

// NewUnifiedFilteringService creates a new unified filtering service
func NewUnifiedFilteringService(userConfig *config.UserConfig) *UnifiedFilteringService {
	if userConfig == nil {
		userConfig = config.DefaultUserConfig()
	}
	return &UnifiedFilteringService{
		userConfig: userConfig,
	}
}

// SetUserConfig updates the user configuration
func (ufs *UnifiedFilteringService) SetUserConfig(userConfig *config.UserConfig) {
	if userConfig != nil {
		ufs.userConfig = userConfig
	}
}

// FilterableStreamRecord interface for filtering operations
type FilterableStreamRecord interface {
	GetTorrent() *prowlarr.Torrent
	GetTitleInfo() *titleparser.MetaInfo
}

// FilterAndSort applies user-defined filters and sorting to torrent records
func (ufs *UnifiedFilteringService) FilterAndSort(records []FilterableStreamRecord) []FilterableStreamRecord {
	if len(records) == 0 {
		return records
	}

	// Apply filters
	filtered := ufs.ApplyFilters(records)
	
	// Apply sorting
	sorted := ufs.ApplySorting(filtered)
	
	log.Debugf("UnifiedFiltering: Filtered %d records to %d, sorted by %s", 
		len(records), len(sorted), ufs.userConfig.SortMethod)
	
	return sorted
}

// ApplyFilters applies user-defined filters to torrent records
func (ufs *UnifiedFilteringService) ApplyFilters(records []FilterableStreamRecord) []FilterableStreamRecord {
	var filtered []FilterableStreamRecord
	
	for _, record := range records {
		if ufs.passesFilters(record) {
			filtered = append(filtered, record)
		}
	}
	
	return filtered
}

// ApplySorting applies user-defined sorting to torrent records
func (ufs *UnifiedFilteringService) ApplySorting(records []FilterableStreamRecord) []FilterableStreamRecord {
	if len(records) <= 1 {
		return records
	}
	
	// Convert to StreamRecordForSorting interface
	typed := make([]utils.StreamRecordForSorting, 0, len(records))
	for _, record := range records {
		typed = append(typed, &streamRecordAdapter{record})
	}
	
	// Sort based on user's preferred method
	var sorted []utils.StreamRecordForSorting
	switch ufs.userConfig.SortMethod {
	case "size":
		sorted = ufs.sortBySize(typed)
	case "seeders":
		sorted = ufs.sortBySeeders(typed)
	case "resolution":
		sorted = ufs.sortByResolution(typed)
	case "date":
		sorted = ufs.sortByDate(typed)
	default: // "quality" or any other value
		sorted = utils.SortByQualityScore(typed)
	}
	
	// Convert back to FilterableStreamRecord
	result := make([]FilterableStreamRecord, 0, len(sorted))
	for _, record := range sorted {
		if adapter, ok := record.(*streamRecordAdapter); ok {
			result = append(result, adapter.record)
		}
	}
	
	return result
}

// passesFilters checks if a record passes all user-defined filters
func (ufs *UnifiedFilteringService) passesFilters(record FilterableStreamRecord) bool {
	torrent := record.GetTorrent()
	titleInfo := record.GetTitleInfo()
	
	if torrent == nil || titleInfo == nil {
		return false
	}
	
	// Resolution filter
	if titleInfo.Resolution < ufs.userConfig.MinResolution || 
	   titleInfo.Resolution > ufs.userConfig.MaxResolution {
		return false
	}
	
	// Size filter (convert bytes to GB)
	sizeGB := float64(torrent.Size) / (1024 * 1024 * 1024)
	if sizeGB < ufs.userConfig.MinSizeGB || sizeGB > ufs.userConfig.MaxSizeGB {
		return false
	}
	
	// Seeder filter
	if torrent.Seeders < uint(ufs.userConfig.MinSeeders) {
		return false
	}
	
	// Excluded qualities filter
	quality := strings.ToLower(titleInfo.Quality)
	for _, excluded := range ufs.userConfig.ExcludedQualities {
		if strings.Contains(quality, strings.ToLower(excluded)) {
			return false
		}
	}
	
	return true
}

// Sorting methods

// sortBySize sorts records by file size (largest first)
func (ufs *UnifiedFilteringService) sortBySize(records []utils.StreamRecordForSorting) []utils.StreamRecordForSorting {
	sorted := make([]utils.StreamRecordForSorting, len(records))
	copy(sorted, records)
	
	// Simple bubble sort by size (largest first)
	for i := 0; i < len(sorted); i++ {
		for j := i + 1; j < len(sorted); j++ {
			size1 := int64(sorted[i].GetTorrent().Size)
			size2 := int64(sorted[j].GetTorrent().Size)
			if size1 < size2 {
				sorted[i], sorted[j] = sorted[j], sorted[i]
			}
		}
	}
	return sorted
}

// sortBySeeders sorts records by seeder count (highest first)
func (ufs *UnifiedFilteringService) sortBySeeders(records []utils.StreamRecordForSorting) []utils.StreamRecordForSorting {
	sorted := make([]utils.StreamRecordForSorting, len(records))
	copy(sorted, records)
	
	// Simple bubble sort by seeders (highest first)
	for i := 0; i < len(sorted); i++ {
		for j := i + 1; j < len(sorted); j++ {
			seeders1 := sorted[i].GetTorrent().Seeders
			seeders2 := sorted[j].GetTorrent().Seeders
			if seeders1 < seeders2 {
				sorted[i], sorted[j] = sorted[j], sorted[i]
			}
		}
	}
	return sorted
}

// sortByResolution sorts records by resolution (highest first)
func (ufs *UnifiedFilteringService) sortByResolution(records []utils.StreamRecordForSorting) []utils.StreamRecordForSorting {
	sorted := make([]utils.StreamRecordForSorting, len(records))
	copy(sorted, records)
	
	// Simple bubble sort by resolution (highest first)
	for i := 0; i < len(sorted); i++ {
		for j := i + 1; j < len(sorted); j++ {
			res1 := sorted[i].GetTitleInfo().Resolution
			res2 := sorted[j].GetTitleInfo().Resolution
			if res1 < res2 {
				sorted[i], sorted[j] = sorted[j], sorted[i]
			}
		}
	}
	return sorted
}

// sortByDate sorts records by date (newest first)
func (ufs *UnifiedFilteringService) sortByDate(records []utils.StreamRecordForSorting) []utils.StreamRecordForSorting {
	sorted := make([]utils.StreamRecordForSorting, len(records))
	copy(sorted, records)
	
	// Simple bubble sort by date (newest first)
	// Note: Using IndexerId as a proxy for date since PublishDate is not available
	for i := 0; i < len(sorted); i++ {
		for j := i + 1; j < len(sorted); j++ {
			// Use IndexerId as a simple ordering mechanism
			id1 := sorted[i].GetTorrent().IndexerId
			id2 := sorted[j].GetTorrent().IndexerId
			if id1 < id2 {
				sorted[i], sorted[j] = sorted[j], sorted[i]
			}
		}
	}
	return sorted
}

// streamRecordAdapter adapts FilterableStreamRecord to StreamRecordForSorting interface
type streamRecordAdapter struct {
	record FilterableStreamRecord
}

func (sra *streamRecordAdapter) GetTorrent() *prowlarr.Torrent {
	return sra.record.GetTorrent()
}

func (sra *streamRecordAdapter) GetTitleInfo() *titleparser.MetaInfo {
	return sra.record.GetTitleInfo()
}
