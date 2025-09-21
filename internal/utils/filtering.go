package utils

import (
	"regexp"
	"strings"
	"sync"

	"github.com/adrg/strutil/metrics"
	"gitlab.com/dx616b/streamx/internal/prowlarr"
	"gitlab.com/dx616b/streamx/internal/titleparser"
	"github.com/gofiber/fiber/v2/log"
)

const (
	maxTitleDistance = 5
)

var (
	mediaContainerExtensions = []string{
		"mkv", "mk3d", "mp4", "m4v", "mov", "avi",
	}

	nonWordCharacter = regexp.MustCompile(`[^a-zA-Z0-9]+`)

	avoidQualities = []string{
		"cam", "camrip", "telesync", "tsrip", "hdcam", "tc", "ppvrip", "r5", "vhsscr",
	}
)

// StreamRecord interface for filtering operations
type StreamRecord interface {
	GetTorrent() *prowlarr.Torrent
	GetTitleInfo() *titleparser.MetaInfo
}

// DeduplicateTorrent creates a deduplication filter function
func DeduplicateTorrent() func(r StreamRecord) bool {
	found := &sync.Map{}
	return func(r StreamRecord) bool {
		torrent := r.GetTorrent()
		if torrent.InfoHash == "" {
			log.Infof("Skipped %s due to empty hash", torrent.Title)
			return false
		}

		if _, loaded := found.LoadOrStore(torrent.InfoHash, struct{}{}); loaded {
			log.Infof("Skipped %s due to duplication of %s", torrent.Title, torrent.InfoHash)
			return false
		}

		return true
	}
}

// HasMediaExtension checks if filename has a media extension
func HasMediaExtension(fileName string) bool {
	fileName = strings.ToLower(fileName)
	for _, extension := range mediaContainerExtensions {
		if strings.HasSuffix(fileName, "."+extension) {
			return true
		}
	}
	return false
}

// CheckTitleSimilarity calculates title similarity using Levenshtein distance
func CheckTitleSimilarity(left, right string) int {
	left = nonWordCharacter.ReplaceAllString(left, "")
	right = nonWordCharacter.ReplaceAllString(right, "")
	metricsCalc := &metrics.Levenshtein{
		CaseSensitive: false,
		InsertCost:    2,
		DeleteCost:    3,
		ReplaceCost:   3,
	}
	return metricsCalc.Distance(left, right)
}

// GetQualityScore returns a score for quality preference (higher = better)
func GetQualityScore(quality string) int {
	switch quality {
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
