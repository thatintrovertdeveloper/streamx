package services

import (
	"regexp"
	"strings"
)

// NormalizeQuality attempts to normalize either a quality token or a free-form
// title/quality string into a canonical quality label used across services.
// Examples: "1080p" -> "1080p", "2160p" or "4K" -> "4K", "HD" -> "HD".
func NormalizeQuality(s string) string {
	s = strings.TrimSpace(s)
	if s == "" {
		return "Unknown"
	}

	// direct canonical forms
	switch strings.ToLower(s) {
	case "4k", "2160p":
		return "4K"
	case "1080p":
		return "1080p"
	case "720p":
		return "720p"
	case "480p":
		return "480p"
	case "hd":
		return "HD"
	case "sd":
		return "SD"
	}

	// pattern matching inside free-form title text
	patterns := map[string]string{
		`(?i)4K|2160p`: "4K",
		`(?i)1080p`:    "1080p",
		`(?i)720p`:     "720p",
		`(?i)480p`:     "480p",
		`(?i)\bHD\b`:   "HD",
		`(?i)\bSD\b`:   "SD",
	}

	for pat, label := range patterns {
		if matched, _ := regexp.MatchString(pat, s); matched {
			return label
		}
	}

	return "Unknown"
}

// QualityRank returns an integer ranking for qualities; higher means better.
func QualityRank(q string) int {
	switch NormalizeQuality(q) {
	case "4K":
		return 5
	case "1080p":
		return 4
	case "720p":
		return 3
	case "480p", "HD":
		return 2
	case "SD":
		return 1
	default:
		return 0
	}
}

// IsHighQuality returns true for 1080p+ qualities.
func IsHighQuality(q string) bool {
	return QualityRank(q) >= 4
}

// IsMediumQuality returns true for medium quality (720p or HD).
func IsMediumQuality(q string) bool {
	r := QualityRank(q)
	return r == 3 || r == 2
}

// IsLowQuality returns true for SD or unknown.
func IsLowQuality(q string) bool {
	return QualityRank(q) <= 1
}

// IsBetterQuality compares two quality strings and returns true if the first
// represents a better quality than the second.
func IsBetterQuality(q1, q2 string) bool {
	return QualityRank(q1) > QualityRank(q2)
}

// ComputeMissingEpisodeSeverity encapsulates the severity mapping used by
// coverage analysis so rules live in one place.
func ComputeMissingEpisodeSeverity(episodeNum, totalEpisodes int) string {
	if episodeNum <= 3 {
		return "critical"
	} else if episodeNum <= 6 {
		return "high"
	} else if totalEpisodes > 0 && episodeNum <= totalEpisodes/2 {
		return "medium"
	}
	return "low"
}

