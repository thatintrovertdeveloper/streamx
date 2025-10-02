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

// FormatEnhancedStreamName creates a more detailed stream name with quality indicators
func FormatEnhancedStreamName(titleInfo *titleparser.MetaInfo, quality string, resolution int) string {
	if titleInfo.Title == "" {
		return "Unknown"
	}

	name := titleInfo.Title

	// Add year if available
	if titleInfo.Year > 0 {
		name = fmt.Sprintf("%s (%d)", name, titleInfo.Year)
	}

	// Add quality/resolution suffix for better identification
	var qualityParts []string
	if quality != "" {
		qualityParts = append(qualityParts, strings.ToUpper(quality))
	}
	if resolution > 0 {
		qualityParts = append(qualityParts, FormatResolution(resolution))
	}

	if len(qualityParts) > 0 {
		name = fmt.Sprintf("%s [%s]", name, strings.Join(qualityParts, " "))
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

	// Add audio info if available
	if titleInfo.Audio != "" {
		parts = append(parts, strings.ToUpper(titleInfo.Audio))
	}

	// Add 3D indicator
	if titleInfo.ThreeD {
		parts = append(parts, "3D")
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

// FormatDetailedStreamTitle creates a more detailed title with additional metadata
func FormatDetailedStreamTitle(titleInfo *titleparser.MetaInfo, fileSize uint64, seeders uint, peers uint, indexerName string, languages []string, subtitles []string) string {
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

	// Add audio info if available
	if titleInfo.Audio != "" {
		parts = append(parts, strings.ToUpper(titleInfo.Audio))
	}

	// Add container info
	if titleInfo.Container != "" {
		parts = append(parts, strings.ToUpper(titleInfo.Container))
	}

	// Add 3D indicator
	if titleInfo.ThreeD {
		parts = append(parts, "3D")
	}

	// Add file size
	parts = append(parts, BytesConvert(fileSize))

	// Add seeders info only
	if seeders > 0 {
		parts = append(parts, fmt.Sprintf("👥%d", seeders))
	}

	// Add languages if available
	if len(languages) > 0 {
		langStr := strings.Join(languages, ",")
		if len(langStr) > 20 {
			langStr = langStr[:17] + "..."
		}
		parts = append(parts, fmt.Sprintf("🌐%s", langStr))
	}

	// Add subtitles if available
	if len(subtitles) > 0 {
		subStr := strings.Join(subtitles, ",")
		if len(subStr) > 20 {
			subStr = subStr[:17] + "..."
		}
		parts = append(parts, fmt.Sprintf("📝%s", subStr))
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

// ExtractEpisodeTitle attempts to extract episode title from torrent title
func ExtractEpisodeTitle(torrentTitle string, titleInfo *titleparser.MetaInfo) string {
	// Remove common patterns to isolate potential episode title
	title := torrentTitle

	// Remove season/episode patterns
	title = strings.ReplaceAll(title, fmt.Sprintf("S%02dE%02d", titleInfo.FromSeason, titleInfo.Episode), "")
	title = strings.ReplaceAll(title, fmt.Sprintf("S%dE%d", titleInfo.FromSeason, titleInfo.Episode), "")

	// Remove quality indicators
	qualityPatterns := []string{
		"1080p", "720p", "480p", "4K", "2160p",
		"BluRay", "WEB-DL", "HDTV", "DVDRip", "BRRip",
		"H264", "H265", "X264", "X265", "AVC", "HEVC",
		"DTS", "AC3", "AAC", "MP3", "FLAC",
		"MKV", "MP4", "AVI",
	}

	for _, pattern := range qualityPatterns {
		title = strings.ReplaceAll(title, pattern, "")
	}

	// Clean up extra spaces and separators
	title = strings.TrimSpace(title)
	title = strings.Trim(title, ".-_()[]{}")
	title = strings.TrimSpace(title)

	// If we have a reasonable length title, return it
	if len(title) > 3 && len(title) < 100 {
		return title
	}

	return ""
}

// FormatDetailedStreamTitleMultiline creates a detailed title with new lines for better readability
func FormatDetailedStreamTitleMultiline(titleInfo *titleparser.MetaInfo, fileSize uint64, seeders uint, peers uint, indexerName string, languages []string, subtitles []string) string {
	var lines []string

	// First line: Technical specs (excluding resolution and quality - shown on left side)
	var qualityParts []string
	if titleInfo.Codec != "" {
		qualityParts = append(qualityParts, strings.ToUpper(titleInfo.Codec))
	}
	if titleInfo.Audio != "" {
		qualityParts = append(qualityParts, strings.ToUpper(titleInfo.Audio))
	}
	if titleInfo.Container != "" {
		qualityParts = append(qualityParts, strings.ToUpper(titleInfo.Container))
	}
	if titleInfo.ThreeD {
		qualityParts = append(qualityParts, "3D")
	}

	if len(qualityParts) > 0 {
		lines = append(lines, strings.Join(qualityParts, " • "))
	}

	// Second line: File info only (seeders moved to left side)
	var infoParts []string
	infoParts = append(infoParts, BytesConvert(fileSize))
	if len(infoParts) > 0 {
		lines = append(lines, strings.Join(infoParts, " • "))
	}

	// Third line: Languages and subtitles
	var langSubParts []string
	if len(languages) > 0 {
		langStr := strings.Join(languages, ",")
		if len(langStr) > 20 {
			langStr = langStr[:17] + "..."
		}
		langSubParts = append(langSubParts, fmt.Sprintf("🌐%s", langStr))
	}
	if len(subtitles) > 0 {
		subStr := strings.Join(subtitles, ",")
		if len(subStr) > 20 {
			subStr = subStr[:17] + "..."
		}
		langSubParts = append(langSubParts, fmt.Sprintf("📝%s", subStr))
	}
	if len(langSubParts) > 0 {
		lines = append(lines, strings.Join(langSubParts, " • "))
	}

	// Fourth line: Indexer
	if indexerName != "" {
		lines = append(lines, fmt.Sprintf("📡%s", indexerName))
	}

	return strings.Join(lines, "\n")
}
