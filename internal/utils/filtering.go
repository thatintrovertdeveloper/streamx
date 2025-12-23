package utils

import (
	"gitlab.com/dx616b/streamx/internal/prowlarr"
	"gitlab.com/dx616b/streamx/internal/titleparser"
)

// StreamRecord interface for filtering operations
type StreamRecord interface {
	GetTorrent() *prowlarr.Torrent
	GetTitleInfo() *titleparser.MetaInfo
}

// GetQualityScore returns a score for quality preference (higher = better)
// Uses normalized quality to ensure consistent scoring across variants
func GetQualityScore(quality string) int {
	normalized := NormalizeQualitySource(quality)
	switch normalized {
	case "bdremux", "brremux":
		return 10
	case "web-dl", "webrip":
		return 9
	case "bluray":
		return 8
	case "hdrip":
		return 7
	case "dvdrip":
		return 6
	case "dvd":
		return 5
	case "hdtv":
		return 4
	case "sdtv":
		return 3
	case "unknown":
		return 2
	default:
		return 1
	}
}
