package utils

import (
	"slices"

	"gitlab.com/dx616b/streamx/internal/prowlarr"
	"gitlab.com/dx616b/streamx/internal/titleparser"
)

// StreamRecordForSorting interface for sorting operations
type StreamRecordForSorting interface {
	GetTorrent() *prowlarr.Torrent
	GetTitleInfo() *titleparser.MetaInfo
}

// SortByQualityScore sorts all torrents by a weighted quality score for optimal speed/quality balance
func SortByQualityScore[T StreamRecordForSorting](records []T) []T {
	slices.SortFunc(records, func(r1, r2 T) int {
		score1 := CalculateQualityScore(r1)
		score2 := CalculateQualityScore(r2)
		
		// Sort by quality score (descending)
		if score1 > score2 {
			return -1
		}
		if score1 < score2 {
			return 1
		}
		return 0
	})
	
	return records
}

// SortBySeriesQualityScore sorts torrents prioritizing exact episode matches for series
func SortBySeriesQualityScore[T StreamRecordForSorting](records []T, requestedSeason, requestedEpisode int) []T {
	slices.SortFunc(records, func(r1, r2 T) int {
		score1 := CalculateSeriesQualityScore(r1, requestedSeason, requestedEpisode)
		score2 := CalculateSeriesQualityScore(r2, requestedSeason, requestedEpisode)
		
		// Sort by series quality score (descending)
		if score1 > score2 {
			return -1
		}
		if score1 < score2 {
			return 1
		}
		return 0
	})
	
	return records
}

// CalculateQualityScore returns a weighted score for optimal speed/quality balance
func CalculateQualityScore[T StreamRecordForSorting](r T) float64 {
	titleInfo := r.GetTitleInfo()
	torrent := r.GetTorrent()
	
	// Resolution score (0-100) - Visual quality
	resolutionScore := float64(titleInfo.Resolution) / 21.6 // 2160p = 100
	if resolutionScore > 100 {
		resolutionScore = 100
	}
	
	// Source quality score (0-100) - Encoding quality
	sourceScore := float64(GetQualityScore(titleInfo.Quality)) * 10 // Convert 1-10 to 10-100
	
	// File size score (0-100) - Optimal sizes get highest scores
	sizeGB := float64(torrent.Size) / (1024 * 1024 * 1024)
	var sizeScore float64
	
	// Optimal size ranges for different resolutions
	if titleInfo.Resolution >= 2160 { // 4K
		if sizeGB >= 15 && sizeGB <= 30 {
			sizeScore = 100 // Optimal 4K size
		} else if sizeGB >= 10 && sizeGB <= 40 {
			sizeScore = 80 // Acceptable 4K size
		} else if sizeGB >= 5 && sizeGB <= 50 {
			sizeScore = 60 // Tolerable 4K size
		} else {
			sizeScore = 20 // Too small or too large
		}
	} else if titleInfo.Resolution >= 1080 { // 1080p
		if sizeGB >= 4 && sizeGB <= 15 {
			sizeScore = 100 // Optimal 1080p size
		} else if sizeGB >= 2 && sizeGB <= 20 {
			sizeScore = 80 // Acceptable 1080p size
		} else if sizeGB >= 1 && sizeGB <= 25 {
			sizeScore = 60 // Tolerable 1080p size
		} else {
			sizeScore = 20 // Too small or too large
		}
	} else if titleInfo.Resolution >= 720 { // 720p
		if sizeGB >= 1 && sizeGB <= 8 {
			sizeScore = 100 // Optimal 720p size
		} else if sizeGB >= 0.5 && sizeGB <= 12 {
			sizeScore = 80 // Acceptable 720p size
		} else if sizeGB >= 0.3 && sizeGB <= 15 {
			sizeScore = 60 // Tolerable 720p size
		} else {
			sizeScore = 20 // Too small or too large
		}
	} else { // 480p and below
		if sizeGB >= 0.5 && sizeGB <= 4 {
			sizeScore = 100 // Optimal 480p size
		} else if sizeGB >= 0.2 && sizeGB <= 6 {
			sizeScore = 80 // Acceptable 480p size
		} else if sizeGB >= 0.1 && sizeGB <= 8 {
			sizeScore = 60 // Tolerable 480p size
		} else {
			sizeScore = 20 // Too small or too large
		}
	}
	
	// Native torrenting: Seeders important for speed
	seederScore := float64(torrent.Seeders)
	if seederScore > 100 {
		seederScore = 100 // Cap at 100
	}
	
	// Weighted final score (prioritize quality and size, with seeders as bonus)
	finalScore := (resolutionScore * 0.3) + (sourceScore * 0.4) + (sizeScore * 0.2) + (seederScore * 0.1)
	
	return finalScore
}

// CalculateSeriesQualityScore returns a weighted score that prioritizes episode matching for series
func CalculateSeriesQualityScore[T StreamRecordForSorting](r T, requestedSeason, requestedEpisode int) float64 {
	titleInfo := r.GetTitleInfo()
	torrent := r.GetTorrent()
	
	// Episode relevance score (0-200) - Most important for series
	var episodeScore float64 = 0
	
	// Check if this torrent matches the requested episode
	if titleInfo.FromSeason == requestedSeason && titleInfo.Episode == requestedEpisode {
		episodeScore = 200 // Perfect match - highest priority
	} else if titleInfo.FromSeason == requestedSeason {
		episodeScore = 100 // Same season - medium priority
	} else {
		episodeScore = 0 // Different season - lowest priority
	}
	
	// Resolution score (0-100) - Visual quality
	resolutionScore := float64(titleInfo.Resolution) / 21.6 // 2160p = 100
	if resolutionScore > 100 {
		resolutionScore = 100
	}
	
	// Source quality score (0-100) - Encoding quality
	sourceScore := float64(GetQualityScore(titleInfo.Quality)) * 10 // Convert 1-10 to 10-100
	
	// File size score (0-100) - Optimal sizes get highest scores
	sizeGB := float64(torrent.Size) / (1024 * 1024 * 1024)
	var sizeScore float64
	
	// Optimal size ranges for different resolutions
	if titleInfo.Resolution >= 2160 { // 4K
		if sizeGB >= 15 && sizeGB <= 30 {
			sizeScore = 100 // Optimal 4K size
		} else if sizeGB >= 10 && sizeGB <= 40 {
			sizeScore = 80 // Acceptable 4K size
		} else if sizeGB >= 5 && sizeGB <= 50 {
			sizeScore = 60 // Tolerable 4K size
		} else {
			sizeScore = 20 // Too small or too large
		}
	} else if titleInfo.Resolution >= 1080 { // 1080p
		if sizeGB >= 4 && sizeGB <= 15 {
			sizeScore = 100 // Optimal 1080p size
		} else if sizeGB >= 2 && sizeGB <= 20 {
			sizeScore = 80 // Acceptable 1080p size
		} else if sizeGB >= 1 && sizeGB <= 25 {
			sizeScore = 60 // Tolerable 1080p size
		} else {
			sizeScore = 20 // Too small or too large
		}
	} else if titleInfo.Resolution >= 720 { // 720p
		if sizeGB >= 1 && sizeGB <= 8 {
			sizeScore = 100 // Optimal 720p size
		} else if sizeGB >= 0.5 && sizeGB <= 12 {
			sizeScore = 80 // Acceptable 720p size
		} else if sizeGB >= 0.3 && sizeGB <= 15 {
			sizeScore = 60 // Tolerable 720p size
		} else {
			sizeScore = 20 // Too small or too large
		}
	} else { // 480p and below
		if sizeGB >= 0.5 && sizeGB <= 4 {
			sizeScore = 100 // Optimal 480p size
		} else if sizeGB >= 0.2 && sizeGB <= 6 {
			sizeScore = 80 // Acceptable 480p size
		} else if sizeGB >= 0.1 && sizeGB <= 8 {
			sizeScore = 60 // Tolerable 480p size
		} else {
			sizeScore = 20 // Too small or too large
		}
	}
	
	// Native torrenting: Seeders important for speed
	seederScore := float64(torrent.Seeders)
	if seederScore > 100 {
		seederScore = 100 // Cap at 100
	}
	
	// Weighted final score for series (prioritize episode matching, then quality)
	finalScore := (episodeScore * 0.5) + (resolutionScore * 0.2) + (sourceScore * 0.15) + (sizeScore * 0.1) + (seederScore * 0.05)
	
	return finalScore
}

// GroupByResolution groups torrents by resolution and takes the top N from each group
func GroupByResolution[T StreamRecordForSorting](records []T, maxPerGroup int) []T {
	if maxPerGroup <= 0 {
		maxPerGroup = 3
	}
	
	// Group by resolution
	resolutionGroups := make(map[int][]T)
	for _, record := range records {
		resolution := record.GetTitleInfo().Resolution
		if resolution == 0 {
			resolution = 1080 // Default for unknown
		}
		resolutionGroups[resolution] = append(resolutionGroups[resolution], record)
	}
	
	// Sort each group by quality score and take top N
	var result []T
	resolutions := []int{2160, 1080, 720, 480} // Priority order
	
	for _, resolution := range resolutions {
		if group, exists := resolutionGroups[resolution]; exists {
			// Sort group by quality score
			sortedGroup := SortByQualityScore(group)
			
			// Take top N from this resolution
			count := len(sortedGroup)
			if count > maxPerGroup {
				count = maxPerGroup
			}
			
			result = append(result, sortedGroup[:count]...)
		}
	}
	
	// Add any remaining resolutions not in the priority list
	for resolution, group := range resolutionGroups {
		if !slices.Contains(resolutions, resolution) {
			sortedGroup := SortByQualityScore(group)
			count := len(sortedGroup)
			if count > maxPerGroup {
				count = maxPerGroup
			}
			result = append(result, sortedGroup[:count]...)
		}
	}
	
	return result
}
