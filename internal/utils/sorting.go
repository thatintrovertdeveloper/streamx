package utils

import (
	"slices"

	"strings"

	"gitlab.com/dx616b/streamx/internal/prowlarr"
	"gitlab.com/dx616b/streamx/internal/titleparser"
)

// StreamRecordForSorting interface for sorting operations
type StreamRecordForSorting interface {
	GetTorrent() *prowlarr.Torrent
	GetTitleInfo() *titleparser.MetaInfo
}

// SortByQualityScore sorts all torrents by a weighted quality score for optimal speed/quality balance
// preferredResolution: user's preferred resolution (defaults to 1080 if 0)
func SortByQualityScore[T StreamRecordForSorting](records []T, preferredResolution int) []T {
	slices.SortFunc(records, func(r1, r2 T) int {
		score1 := CalculateQualityScore(r1, preferredResolution)
		score2 := CalculateQualityScore(r2, preferredResolution)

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
// preferredResolution: user's preferred resolution (defaults to 1080 if 0)
func SortBySeriesQualityScore[T StreamRecordForSorting](records []T, requestedSeason, requestedEpisode int, preferredResolution int) []T {
	slices.SortFunc(records, func(r1, r2 T) int {
		score1 := CalculateSeriesQualityScore(r1, requestedSeason, requestedEpisode, preferredResolution)
		score2 := CalculateSeriesQualityScore(r2, requestedSeason, requestedEpisode, preferredResolution)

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
// preferredResolution: user's preferred resolution (defaults to 1080 if 0)
func CalculateQualityScore[T StreamRecordForSorting](r T, preferredResolution int) float64 {
	titleInfo := r.GetTitleInfo()
	torrent := r.GetTorrent()

	// Handle nil pointers gracefully
	if titleInfo == nil || torrent == nil {
		return 0.0 // Return lowest score for incomplete data
	}

	// Default to 1080p if preferred resolution not specified
	if preferredResolution == 0 {
		preferredResolution = 1080
	}

	// Resolution score (0-120) - Visual quality with preferred resolution getting bonus
	resolutionScore := calculateResolutionScore(titleInfo.Resolution, preferredResolution)

	// Source quality score (0-100) - Encoding quality
	sourceScore := float64(GetQualityScore(titleInfo.Quality)) * 10 // Convert 1-10 to 10-100

	// File size score (0-100) - Optimal sizes get highest scores
	sizeGB := float64(torrent.Size) / (1024 * 1024 * 1024)
	sizeScore := calculateSizeScore(titleInfo.Resolution, sizeGB)

	// Native torrenting: Seeders critical for smooth streaming
	seederScore := float64(torrent.Seeders)
	// Scale seeders: 0-50 seeders = 0-100 score, 50+ seeders = 100 score
	if seederScore > 50 {
		seederScore = 100 // Cap at 100 for 50+ seeders (excellent for streaming)
	} else {
		seederScore = seederScore * 2 // Scale 0-50 seeders to 0-100 score
	}

	// Weighted final score optimized for streaming movies without issues
	// Prioritize: 1080p resolution (30%), high seeders (35%), optimal size (15%), source quality (20%)
	finalScore := (resolutionScore * 0.30) + (seederScore * 0.35) + (sizeScore * 0.15) + (sourceScore * 0.20)

	// Playability check: penalize heavily if container/codec indicates non-playable
	if !isLikelyPlayable(titleInfo, torrent) {
		finalScore = finalScore * 0.25 // keep but heavily deprioritize
	}

	return finalScore
}

// CalculateSeriesQualityScore returns a weighted score that prioritizes episode matching for series
// preferredResolution: user's preferred resolution (defaults to 1080 if 0)
func CalculateSeriesQualityScore[T StreamRecordForSorting](r T, requestedSeason, requestedEpisode int, preferredResolution int) float64 {
	titleInfo := r.GetTitleInfo()
	torrent := r.GetTorrent()

	// Handle nil pointers gracefully
	if titleInfo == nil || torrent == nil {
		return 0.0 // Return lowest score for incomplete data
	}

	// Default to 1080p if preferred resolution not specified
	if preferredResolution == 0 {
		preferredResolution = 1080
	}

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

	// Resolution score (0-120) - Visual quality with preferred resolution getting bonus
	resolutionScore := calculateResolutionScore(titleInfo.Resolution, preferredResolution)

	// Source quality score (0-100) - Encoding quality
	sourceScore := float64(GetQualityScore(titleInfo.Quality)) * 10 // Convert 1-10 to 10-100

	// File size score (0-100) - Optimal sizes get highest scores
	sizeGB := float64(torrent.Size) / (1024 * 1024 * 1024)
	sizeScore := calculateSizeScore(titleInfo.Resolution, sizeGB)

	// Native torrenting: Seeders critical for smooth streaming
	seederScore := float64(torrent.Seeders)
	// Scale seeders: 0-50 seeders = 0-100 score, 50+ seeders = 100 score
	if seederScore > 50 {
		seederScore = 100 // Cap at 100 for 50+ seeders (excellent for streaming)
	} else {
		seederScore = seederScore * 2 // Scale 0-50 seeders to 0-100 score
	}

	// Weighted final score for series (prioritize episode matching, then streaming quality)
	// episode relevance: 40%, seeders: 25% (critical for streaming), resolution: 15%, source: 12%, size: 8%
	finalScore := (episodeScore * 0.4) + (seederScore * 0.25) + (resolutionScore * 0.15) + (sourceScore * 0.12) + (sizeScore * 0.08)

	// Playability penalty
	if !isLikelyPlayable(titleInfo, torrent) {
		finalScore = finalScore * 0.25
	}

	return finalScore
}

// calculateResolutionScore returns a score based on resolution with preferred resolution getting bonus points
// preferredResolution: user's preferred resolution (defaults to 1080 if 0)
func calculateResolutionScore(resolution int, preferredResolution int) float64 {
	// Handle unknown resolution (0) - return a neutral score instead of 0
	// This prevents valid torrents from being heavily penalized
	if resolution == 0 {
		return 50.0 // Neutral score for unknown resolution
	}
	
	// Default to 1080p if preferred resolution not specified
	if preferredResolution == 0 {
		preferredResolution = 1080
	}
	
	// Base score: linear scaling based on resolution
	// 2160p = 100, 1080p = 50, 720p = 33, 480p = 22
	score := float64(resolution) / 21.6
	
	// Give bonus points to preferred resolution (120 points max)
	if resolution == preferredResolution {
		score = 120 // Preferred resolution gets maximum bonus
	} else if score > 120 {
		score = 120 // Cap at 120 for resolutions above preferred
	}
	
	return score
}

// calculateSizeScore returns a score based on file size and resolution
// Optimal sizes get highest scores (100), with ranges for acceptable (80), tolerable (60), and poor (20)
func calculateSizeScore(resolution int, sizeGB float64) float64 {
	// Handle unknown resolution (0) by inferring from file size
	if resolution == 0 {
		// Infer resolution from size: larger files likely higher resolution
		if sizeGB >= 15 {
			resolution = 2160 // Likely 4K
		} else if sizeGB >= 4 {
			resolution = 1080 // Likely 1080p
		} else if sizeGB >= 1 {
			resolution = 720 // Likely 720p
		} else {
			resolution = 480 // Likely 480p or lower
		}
	}

	// 4K
	if resolution >= 2160 {
		if sizeGB >= 15 && sizeGB <= 30 {
			return 100 // Optimal 4K size
		}
		if sizeGB >= 10 && sizeGB <= 40 {
			return 80 // Acceptable 4K size
		}
		if sizeGB >= 5 && sizeGB <= 50 {
			return 60 // Tolerable 4K size
		}
		return 20 // Too small or too large
	}
	
	// 1080p - Optimized for streaming: 1.5-4GB is ideal for smooth playback
	if resolution >= 1080 {
		if sizeGB >= 1.5 && sizeGB <= 4 {
			return 100 // Optimal 1080p size for streaming (best balance)
		}
		if sizeGB >= 1 && sizeGB <= 6 {
			return 90 // Excellent 1080p size
		}
		if sizeGB >= 0.8 && sizeGB <= 8 {
			return 80 // Acceptable 1080p size
		}
		if sizeGB >= 0.5 && sizeGB <= 12 {
			return 60 // Tolerable 1080p size
		}
		return 20 // Too small or too large
	}
	
	// 720p
	if resolution >= 720 {
		if sizeGB >= 1 && sizeGB <= 8 {
			return 100 // Optimal 720p size
		}
		if sizeGB >= 0.5 && sizeGB <= 12 {
			return 80 // Acceptable 720p size
		}
		if sizeGB >= 0.3 && sizeGB <= 15 {
			return 60 // Tolerable 720p size
		}
		return 20 // Too small or too large
	}
	
	// 480p and below
	if sizeGB >= 0.5 && sizeGB <= 4 {
		return 100 // Optimal 480p size
	}
	if sizeGB >= 0.2 && sizeGB <= 6 {
		return 80 // Acceptable 480p size
	}
	if sizeGB >= 0.1 && sizeGB <= 8 {
		return 60 // Tolerable 480p size
	}
	return 20 // Too small or too large
}

// isLikelyPlayable returns false when container/codec indicate poor support
func isLikelyPlayable(ti *titleparser.MetaInfo, _ *prowlarr.Torrent) bool {
	if ti == nil {
		return true // Assume playable if no title info
	}
	// Known playable containers
	playable := map[string]bool{"mkv": true, "mp4": true, "m4v": true, "mov": true, "avi": true}
	c := strings.ToLower(strings.TrimSpace(ti.Container))
	if c == "" {
		// fall back to file extension presence
		return true
	}
	if !playable[c] {
		return false
	}
	// Penalize unknown codecs
	code := strings.ToLower(strings.TrimSpace(ti.Codec))
	if code == "" || code == "unknown" {
		return false
	}
	return true
}

// GroupByResolution groups torrents by resolution and takes the top N from each group
func GroupByResolution[T StreamRecordForSorting](records []T, maxPerGroup int) []T {
	if maxPerGroup <= 0 {
		maxPerGroup = 3
	}

	// Group by resolution
	resolutionGroups := make(map[int][]T)
	for _, record := range records {
		titleInfo := record.GetTitleInfo()
		resolution := 1080 // Default for unknown/nil
		if titleInfo != nil {
			resolution = titleInfo.Resolution
			if resolution == 0 {
				resolution = 1080 // Default for unknown
			}
		}
		resolutionGroups[resolution] = append(resolutionGroups[resolution], record)
	}

	// Sort each group by quality score and take top N
	var result []T
	resolutions := []int{2160, 1080, 720, 480} // Priority order
	preferredResolution := 1080 // Default preferred resolution

	for _, resolution := range resolutions {
		if group, exists := resolutionGroups[resolution]; exists {
			// Sort group by quality score
			sortedGroup := SortByQualityScore(group, preferredResolution)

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
			sortedGroup := SortByQualityScore(group, preferredResolution)
			count := len(sortedGroup)
			if count > maxPerGroup {
				count = maxPerGroup
			}
			result = append(result, sortedGroup[:count]...)
		}
	}

	return result
}
