package utils

import (
	"math"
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

	// File size score (0-100) - Optimal sizes get highest scores (codec-aware)
	sizeGB := float64(torrent.Size) / (1024 * 1024 * 1024)
	sizeScore := calculateSizeScore(titleInfo.Resolution, sizeGB, titleInfo.Codec)

	// Native torrenting: Seeders critical for smooth streaming
	// Improved logarithmic scaling for better differentiation
	seederScore := calculateSeederScore(torrent.Seeders)

	// Weighted final score optimized for streaming movies without issues
	// Prioritize: high seeders (45%), 1080p resolution (25%), source quality (18%), optimal size (12%)
	finalScore := (seederScore * 0.45) + (resolutionScore * 0.25) + (sourceScore * 0.18) + (sizeScore * 0.12)

	// Codec efficiency bonus (HEVC/x265 and AV1 are more efficient)
	finalScore = applyCodecBonus(finalScore, titleInfo.Codec)

	// Playability check: graduated penalties for better differentiation
	finalScore = applyPlayabilityPenalty(finalScore, titleInfo, torrent)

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
	// Improved with proximity scoring and multi-episode pack handling
	episodeScore := calculateEpisodeScore(titleInfo, requestedSeason, requestedEpisode)

	// Resolution score (0-120) - Visual quality with preferred resolution getting bonus
	resolutionScore := calculateResolutionScore(titleInfo.Resolution, preferredResolution)

	// Source quality score (0-100) - Encoding quality
	sourceScore := float64(GetQualityScore(titleInfo.Quality)) * 10 // Convert 1-10 to 10-100

	// File size score (0-100) - Optimal sizes get highest scores (codec-aware)
	sizeGB := float64(torrent.Size) / (1024 * 1024 * 1024)
	sizeScore := calculateSizeScore(titleInfo.Resolution, sizeGB, titleInfo.Codec)

	// Native torrenting: Seeders critical for smooth streaming
	// Improved logarithmic scaling for better differentiation
	seederScore := calculateSeederScore(torrent.Seeders)

	// Weighted final score for series (prioritize episode matching, then streaming quality)
	// episode relevance: 40%, seeders: 45% (critical for streaming), resolution: 8%, source: 4%, size: 3%
	finalScore := (episodeScore * 0.4) + (seederScore * 0.45) + (resolutionScore * 0.08) + (sourceScore * 0.04) + (sizeScore * 0.03)

	// Codec efficiency bonus (HEVC/x265 and AV1 are more efficient)
	finalScore = applyCodecBonus(finalScore, titleInfo.Codec)

	// Playability check: graduated penalties for better differentiation
	finalScore = applyPlayabilityPenalty(finalScore, titleInfo, torrent)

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

// calculateSeederScore returns a seeder score with logarithmic scaling for better differentiation
func calculateSeederScore(seeders uint) float64 {
	seederScore := float64(seeders)
	
	// Linear scaling for 0-50 seeders (0-100 score)
	if seederScore <= 50 {
		return seederScore * 2
	}
	
	// Logarithmic scaling for 50+ seeders: better differentiation
	// Formula: 100 + (20 * log10(seeders/50))
	// Results: 50→100, 100→106, 200→112, 500→120, 1000→126
	logScore := 100 + (20 * math.Log10(seederScore/50))
	
	// Cap at 130 for very high seeder counts
	if logScore > 130 {
		return 130
	}
	
	return logScore
}

// calculateEpisodeScore returns episode relevance score with proximity scoring
func calculateEpisodeScore(titleInfo *titleparser.MetaInfo, requestedSeason, requestedEpisode int) float64 {
	// Exact episode match
	if titleInfo.FromSeason == requestedSeason && titleInfo.Episode == requestedEpisode {
		return 200 // Perfect match - highest priority
	}
	
	// Same season: check episode proximity
	if titleInfo.FromSeason == requestedSeason {
		episodeDiff := titleInfo.Episode - requestedEpisode
		if episodeDiff < 0 {
			episodeDiff = -episodeDiff
		}
		
		// Proximity scoring: closer episodes score better
		if episodeDiff == 0 {
			return 200 // Shouldn't happen (already handled above), but just in case
		} else if episodeDiff <= 2 {
			// Nearby episodes: 180, 170, 160
			return 180 - (float64(episodeDiff) * 10)
		} else {
			// Same season but far episode
			return 100
		}
	}
	
	// Different season
	return 0
}

// calculateSizeScore returns a score based on file size and resolution
// Codec-aware: HEVC/x265 files are ~50% smaller for same quality, AV1 even more efficient
// Optimal sizes get highest scores (100), with ranges for acceptable (80), tolerable (60), and poor (20)
func calculateSizeScore(resolution int, sizeGB float64, codec string) float64 {
	// Get codec efficiency multiplier
	codecMultiplier := getCodecSizeMultiplier(codec)
	
	// Adjust size expectations based on codec efficiency
	// More efficient codecs can be smaller for the same quality
	adjustedSizeGB := sizeGB / codecMultiplier
	// Handle unknown resolution (0) by inferring from adjusted size
	if resolution == 0 {
		// Infer resolution from adjusted size: larger files likely higher resolution
		if adjustedSizeGB >= 15 {
			resolution = 2160 // Likely 4K
		} else if adjustedSizeGB >= 4 {
			resolution = 1080 // Likely 1080p
		} else if adjustedSizeGB >= 1 {
			resolution = 720 // Likely 720p
		} else {
			resolution = 480 // Likely 480p or lower
		}
	}

	// Use adjusted size for scoring (accounts for codec efficiency)
	// 4K
	if resolution >= 2160 {
		if adjustedSizeGB >= 15 && adjustedSizeGB <= 30 {
			return 100 // Optimal 4K size
		}
		if adjustedSizeGB >= 10 && adjustedSizeGB <= 40 {
			return 80 // Acceptable 4K size
		}
		if adjustedSizeGB >= 5 && adjustedSizeGB <= 50 {
			return 60 // Tolerable 4K size
		}
		return 20 // Too small or too large
	}
	
	// 1080p - Optimized for streaming: 1.5-4GB is ideal, but allow larger high-quality releases
	if resolution >= 1080 {
		if adjustedSizeGB >= 1.5 && adjustedSizeGB <= 4 {
			return 100 // Optimal 1080p size for streaming (best balance)
		}
		if adjustedSizeGB >= 1 && adjustedSizeGB <= 6 {
			return 90 // Excellent 1080p size
		}
		if adjustedSizeGB >= 0.8 && adjustedSizeGB <= 8 {
			return 80 // Acceptable 1080p size
		}
		if adjustedSizeGB >= 0.5 && adjustedSizeGB <= 10 {
			return 70 // Tolerable 1080p size (includes larger releases)
		}
		if adjustedSizeGB > 10 && adjustedSizeGB <= 15 {
			return 50 // Large but acceptable for high-quality releases
		}
		return 20 // Too small or too large
	}
	
	// 720p
	if resolution >= 720 {
		if adjustedSizeGB >= 1 && adjustedSizeGB <= 8 {
			return 100 // Optimal 720p size
		}
		if adjustedSizeGB >= 0.5 && adjustedSizeGB <= 12 {
			return 80 // Acceptable 720p size
		}
		if adjustedSizeGB >= 0.3 && adjustedSizeGB <= 15 {
			return 60 // Tolerable 720p size
		}
		return 20 // Too small or too large
	}
	
	// 480p and below
	if adjustedSizeGB >= 0.5 && adjustedSizeGB <= 4 {
		return 100 // Optimal 480p size
	}
	if adjustedSizeGB >= 0.2 && adjustedSizeGB <= 6 {
		return 80 // Acceptable 480p size
	}
	if adjustedSizeGB >= 0.1 && adjustedSizeGB <= 8 {
		return 60 // Tolerable 480p size
	}
	return 20 // Too small or too large
}

// getCodecSizeMultiplier returns a multiplier for size expectations based on codec efficiency
// More efficient codecs can be smaller for the same quality
func getCodecSizeMultiplier(codec string) float64 {
	if codec == "" {
		return 1.0 // Unknown codec: use standard expectations
	}
	
	codecLower := strings.ToLower(codec)
	
	// AV1: most efficient (~50% smaller than H.264)
	if strings.Contains(codecLower, "av1") {
		return 0.5
	}
	
	// HEVC/x265/H.265: ~40% smaller than H.264
	if strings.Contains(codecLower, "hevc") || 
		strings.Contains(codecLower, "x265") || 
		strings.Contains(codecLower, "h265") {
		return 0.6
	}
	
	// H.264/x264/AVC: baseline (multiplier 1.0)
	// Other codecs: assume similar efficiency to H.264
	return 1.0
}

// applyCodecBonus applies a bonus for efficient codecs
func applyCodecBonus(score float64, codec string) float64 {
	if codec == "" {
		return score
	}
	
	codecLower := strings.ToLower(codec)
	
	// AV1: 15% bonus for efficiency
	if strings.Contains(codecLower, "av1") {
		return score * 1.15
	}
	
	// HEVC/x265/H.265: 10% bonus for efficiency
	if strings.Contains(codecLower, "hevc") || 
		strings.Contains(codecLower, "x265") || 
		strings.Contains(codecLower, "h265") {
		return score * 1.1
	}
	
	return score
}

// applyPlayabilityPenalty applies graduated penalties based on playability
func applyPlayabilityPenalty(score float64, titleInfo *titleparser.MetaInfo, torrent *prowlarr.Torrent) float64 {
	if titleInfo == nil {
		return score // Assume playable if no info
	}
	
	// Check container
	container := strings.ToLower(strings.TrimSpace(titleInfo.Container))
	playableContainers := map[string]bool{"mkv": true, "mp4": true, "m4v": true, "mov": true, "avi": true}
	
	if container != "" && !playableContainers[container] {
		// Unsupported container: heavy penalty
		return score * 0.25
	}
	
	// Check codec
	codec := strings.ToLower(strings.TrimSpace(titleInfo.Codec))
	
	if codec == "" || codec == "unknown" {
		// Unknown codec: slight penalty (might still be playable)
		return score * 0.9
	}
	
	// Well-supported codecs: no penalty
	wellSupported := map[string]bool{
		"h264": true, "x264": true, "avc": true,
		"h265": true, "x265": true, "hevc": true,
		"av1": true,
		"vp9": true, "vp8": true,
	}
	
	if wellSupported[codec] {
		return score // No penalty for well-supported codecs
	}
	
	// Less common but potentially playable codecs: small penalty
	return score * 0.85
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
