package utils

import (
	"fmt"
	"strings"

	"gitlab.com/dx616b/streamx/internal/titleparser"
)

var (
	resolutionName = map[int]string{
		2160: "4K",
		1080: "1080p",
		720:  "720p",
		480:  "480p",
		360:  "360p",
		0:    "Unknown",
	}
)

// FormatResolution formats resolution as a string
func FormatResolution(resolution int) string {
	if name, ok := resolutionName[resolution]; ok {
		return name
	}
	return fmt.Sprintf("%dp", resolution)
}

// FormatStreamName formats the stream name from title info
func FormatStreamName(titleInfo *titleparser.MetaInfo) string {
	if titleInfo.Title == "" {
		return "Unknown"
	}
	
	name := titleInfo.Title
	if titleInfo.Year > 0 {
		name = fmt.Sprintf("%s (%d)", name, titleInfo.Year)
	}
	
	return name
}

// FormatStreamTitle formats the complete stream title with metadata
func FormatStreamTitle(titleInfo *titleparser.MetaInfo, fileSize uint64, seeders uint, indexerName string) string {
	var parts []string
	
	// Add quality info
	if titleInfo.Quality != "" {
		parts = append(parts, strings.ToUpper(titleInfo.Quality))
	}
	
	// Add resolution
	if titleInfo.Resolution > 0 {
		parts = append(parts, FormatResolution(titleInfo.Resolution))
	}
	
	// Add codec info
	if titleInfo.Codec != "" {
		parts = append(parts, strings.ToUpper(titleInfo.Codec))
	}
	
	// Add file size
	parts = append(parts, BytesConvert(fileSize))
	
	// Add seeders info
	if seeders > 0 {
		parts = append(parts, fmt.Sprintf("👥%d", seeders))
	}
	
	// Add indexer name
	if indexerName != "" {
		parts = append(parts, fmt.Sprintf("📡%s", indexerName))
	}
	
	return strings.Join(parts, " • ")
}

// BytesConvert converts bytes to human readable format
func BytesConvert(bytes uint64) string {
	const unit = 1024
	if bytes < unit {
		return fmt.Sprintf("%d B", bytes)
	}
	div, exp := uint64(unit), 0
	for n := bytes / unit; n >= unit; n /= unit {
		div *= unit
		exp++
	}
	return fmt.Sprintf("%.1f %cB", float64(bytes)/float64(div), "KMGTPE"[exp])
}
