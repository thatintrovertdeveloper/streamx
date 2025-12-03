package services

import (
	"regexp"
	"strconv"
	"strings"

	log "gitlab.com/dx616b/streamx/internal/logging"
	appmodel "gitlab.com/dx616b/streamx/internal/model"
)

// ValidateRecordsWithSmartMatching validates torrents using IMDB match + less strict title matching
// This prevents irrelevant torrents while being more permissive than strict similarity
// This is a shared utility function used across multiple services to maintain consistency
func ValidateRecordsWithSmartMatching(
	records []appmodel.CachedStreamRecord,
	expectedTitle, expectedIMDBID, contentType string,
	expectedYear int,
) []appmodel.CachedStreamRecord {
	validRecords := make([]appmodel.CachedStreamRecord, 0, len(records))
	expectedIMDBInt := ParseIMDBIDToUint(expectedIMDBID)

	log.Debugf("TorrentValidation: Smart validation for '%s' (IMDB: %s, year: %d, type: %s) - %d records",
		expectedTitle, expectedIMDBID, expectedYear, contentType, len(records))

	for i, record := range records {
		if record.Torrent == nil {
			continue
		}

		// Extract year from torrent title for comparison
		torrentYear := ExtractYearFromTitle(record.Torrent.Title)

		// If expected year is provided, validate it strictly
		if expectedYear > 0 {
			// For movies: exact year match required (strict validation)
			if contentType == "movie" {
				// If expected year is provided but torrent has no year in title, reject it
				// This is especially important for unreleased movies (future years)
				if torrentYear == 0 {
					log.Debugf("TorrentValidation: Record %d rejected - no year found in torrent title (expected: %d, type: %s)", i, expectedYear, contentType)
					continue
				}

				// Movies require exact year match
				if torrentYear != expectedYear {
					// Fallback: check if expected year appears in title (handles edge cases like "Blade Runner 2049 (2017)")
					expectedYearStr := strconv.Itoa(expectedYear)
					if !strings.Contains(record.Torrent.Title, expectedYearStr) {
						log.Debugf("TorrentValidation: Record %d rejected - year mismatch (torrent: %d, expected: %d, type: %s)", i, torrentYear, expectedYear, contentType)
						continue
					}
				}
			} else if contentType == "series" && torrentYear > 0 {
				// For series: allow torrents from start year onwards (series can span multiple years)
				// Only reject if torrent year is BEFORE the series start year (with -1 year tolerance for edge cases)
				if torrentYear < expectedYear-1 {
					log.Debugf("TorrentValidation: Record %d rejected - series torrent year too old (torrent: %d, series start: %d)", i, torrentYear, expectedYear)
					continue
				}
			}
		}

		// Priority 1: IMDB ID match (most reliable)
		// For series, also require title match to prevent false positives from incorrect metadata
		if record.Torrent.Imdb != 0 && expectedIMDBInt != 0 && record.Torrent.Imdb == expectedIMDBInt {
			// For series, validate title match even when IMDB ID matches (metadata can be incorrect)
			if contentType == "series" && expectedTitle != "" {
				titleMatches := false
				if record.TitleInfo != nil && record.TitleInfo.Title != "" {
					titleMatches = TitleMatchesTokens(record.TitleInfo.Title, expectedTitle)
				}
				if !titleMatches {
					// Also check torrent title directly
					titleMatches = TitleMatchesTokens(record.Torrent.Title, expectedTitle)
				}
				if !titleMatches {
					log.Debugf("TorrentValidation: Record %d rejected - IMDB ID matches but title doesn't match expected '%s' (torrent: '%s')", i, expectedTitle, record.Torrent.Title)
					continue
				}
				log.Debugf("TorrentValidation: Record %d passed - IMDB ID match and title match for series", i)
			} else {
				log.Debugf("TorrentValidation: Record %d passed - IMDB ID match", i)
			}
			validRecords = append(validRecords, record)
			continue
		}

		// Priority 2: For series, accept if has parsed season/episode AND title matches
		// This prevents unrelated series torrents from being cached (e.g., "Hawthorne" cached under "DUPE")
		// Check both TitleInfo and direct Season/Episode fields
		if contentType == "series" {
			hasSeasonEpisode := false
			if record.TitleInfo != nil && record.TitleInfo.FromSeason > 0 && record.TitleInfo.Episode > 0 {
				hasSeasonEpisode = true
			}
			// Also check direct Season/Episode fields (set from TitleInfo during conversion)
			if !hasSeasonEpisode && record.Season > 0 && record.Episode > 0 {
				hasSeasonEpisode = true
			}
			// Require BOTH season/episode info AND title matching to prevent false positives
			if hasSeasonEpisode {
				// Check if title matches (required even with season/episode info)
				titleMatches := false
				if record.TitleInfo != nil && record.TitleInfo.Title != "" {
					titleMatches = TitleMatchesTokens(record.TitleInfo.Title, expectedTitle)
				}
				if !titleMatches {
					// Also check torrent title directly
					titleMatches = TitleMatchesTokens(record.Torrent.Title, expectedTitle)
				}
				if titleMatches {
					log.Debugf("TorrentValidation: Record %d passed - series with parsed season/episode (S%dE%d) and title match", i, record.Season, record.Episode)
					validRecords = append(validRecords, record)
					continue
				} else {
					log.Debugf("TorrentValidation: Record %d rejected - series has season/episode (S%dE%d) but title doesn't match expected '%s'", i, record.Season, record.Episode, expectedTitle)
				}
			}
		}

		// Priority 3: Token-based title matching (less strict than strict similarity)
		// Require at least 50% of relevant tokens to match, or at least 2 tokens
		if record.TitleInfo != nil && record.TitleInfo.Title != "" {
			if TitleMatchesTokens(record.TitleInfo.Title, expectedTitle) {
				log.Debugf("TorrentValidation: Record %d passed - title token match", i)
				validRecords = append(validRecords, record)
				continue
			}
		}

		// Also check torrent title directly
		if TitleMatchesTokens(record.Torrent.Title, expectedTitle) {
			log.Debugf("TorrentValidation: Record %d passed - torrent title token match", i)
			validRecords = append(validRecords, record)
			continue
		}

		log.Debugf("TorrentValidation: Record %d rejected - no match criteria met", i)
	}

	log.Debugf("TorrentValidation: Smart validation complete - %d/%d records passed", len(validRecords), len(records))
	return validRecords
}

// TitleMatchesTokens checks if titles match using token-based matching (less strict than similarity)
// Validates years to avoid false positives and checks word order/position to prevent false matches
// like "Breaking Bad" matching "The Bad Guys Breaking In"
func TitleMatchesTokens(torrentTitle, expectedTitle string) bool {
	if torrentTitle == "" || expectedTitle == "" {
		return false
	}

	// Extract years from both titles first
	torrentYear := ExtractYearFromTitle(torrentTitle)
	expectedYear := ExtractYearFromTitle(expectedTitle)

	// If both have years, they must match exactly (strict year matching)
	if torrentYear > 0 && expectedYear > 0 {
		if torrentYear != expectedYear {
			return false
		}
	}

	torrentTokens := NormalizeTokens(torrentTitle)
	expectedTokens := NormalizeTokens(expectedTitle)

	if len(expectedTokens) == 0 {
		return false
	}

	// Filter out year tokens and very short tokens (1-2 chars)
	expectedNonYearTokens := make([]string, 0, len(expectedTokens))
	for _, token := range expectedTokens {
		if !IsYearToken(token) && len(token) > 2 {
			expectedNonYearTokens = append(expectedNonYearTokens, token)
		}
	}

	// Count original non-year tokens (including short ones) to detect when filtering removed important words
	originalNonYearTokenCount := 0
	for _, token := range expectedTokens {
		if !IsYearToken(token) {
			originalNonYearTokenCount++
		}
	}

	if len(expectedNonYearTokens) == 0 {
		// If only year tokens, check year match
		return torrentYear > 0 && expectedYear > 0 && torrentYear == expectedYear
	}

	// For titles that became very short after filtering (e.g., "La Palma" -> ["palma"]),
	// require that the original title was also short and use stricter matching
	if len(expectedNonYearTokens) == 1 && originalNonYearTokenCount <= 2 {
		// For very short original titles (1-2 words) that become single token after filtering,
		// require consecutive match to prevent false positives like "La Palma" matching
		// "Detective Diaries ... The Phantom of La Palma"
		// Check if the single token appears, but also verify it's not buried in a long title
		if HasConsecutiveSequence(torrentTokens, expectedNonYearTokens) {
			// Also check that the torrent title isn't much longer (prevent false positives)
			filteredTorrentTokens := make([]string, 0, len(torrentTokens))
			for _, token := range torrentTokens {
				if !IsYearToken(token) && len(token) > 2 {
					filteredTorrentTokens = append(filteredTorrentTokens, token)
				}
			}
			// If torrent has many more tokens than expected, it's likely a false positive
			if len(filteredTorrentTokens) <= originalNonYearTokenCount+3 {
				return true
			}
			// If torrent is much longer, require the token to appear near the beginning
			// (first 5 tokens) to reduce false positives
			if len(filteredTorrentTokens) > originalNonYearTokenCount+3 {
				for i := 0; i < len(filteredTorrentTokens) && i < 5; i++ {
					if filteredTorrentTokens[i] == expectedNonYearTokens[0] {
						return true
					}
				}
				return false
			}
		}
		return false
	}

	// For short titles (2-3 words), require consecutive word sequence match
	// This prevents "Breaking Bad" from matching "The Bad Guys Breaking In"
	// For very short titles (2 words), only allow consecutive match to prevent false positives
	// like "La Palma" matching "Detective Diaries ... The Phantom of La Palma"
	if len(expectedNonYearTokens) <= 3 {
		// Check if expected tokens appear consecutively in torrent title
		if HasConsecutiveSequence(torrentTokens, expectedNonYearTokens) {
			return true
		}
		// For 2-word titles, require consecutive match only (too many false positives with ordered match)
		if len(expectedNonYearTokens) == 2 {
			return false
		}
		// For 3-word titles, also check if they appear in the same order (not necessarily consecutive)
		if HasOrderedSequence(torrentTokens, expectedNonYearTokens) {
			return true
		}
		return false
	}

	// For longer titles, use percentage-based matching but still prefer ordered sequences
	matchedTokens := 0
	torrentSet := make(map[string]bool)
	for _, token := range torrentTokens {
		if !IsYearToken(token) && len(token) > 2 {
			torrentSet[token] = true
		}
	}

	for _, token := range expectedNonYearTokens {
		if torrentSet[token] {
			matchedTokens++
		}
	}

	// Check if tokens appear in order (more reliable than just count)
	if HasOrderedSequence(torrentTokens, expectedNonYearTokens) {
		// If ordered sequence exists, require at least 50% match
		matchRatio := float64(matchedTokens) / float64(len(expectedNonYearTokens))
		return matchRatio >= 0.5
	}

	// If no ordered sequence, require higher threshold (70% match)
	matchRatio := float64(matchedTokens) / float64(len(expectedNonYearTokens))
	return matchRatio >= 0.7 || matchedTokens >= 3
}

// HasConsecutiveSequence checks if expected tokens appear consecutively in torrent tokens
func HasConsecutiveSequence(torrentTokens, expectedTokens []string) bool {
	if len(expectedTokens) == 0 {
		return false
	}

	// Filter torrent tokens (exclude year tokens and short tokens)
	filteredTorrentTokens := make([]string, 0, len(torrentTokens))
	for _, token := range torrentTokens {
		if !IsYearToken(token) && len(token) > 2 {
			filteredTorrentTokens = append(filteredTorrentTokens, token)
		}
	}

	// Try to find consecutive sequence
	for i := 0; i <= len(filteredTorrentTokens)-len(expectedTokens); i++ {
		match := true
		for j := 0; j < len(expectedTokens); j++ {
			if i+j >= len(filteredTorrentTokens) || filteredTorrentTokens[i+j] != expectedTokens[j] {
				match = false
				break
			}
		}
		if match {
			return true
		}
	}
	return false
}

// HasOrderedSequence checks if expected tokens appear in the same order in torrent tokens
func HasOrderedSequence(torrentTokens, expectedTokens []string) bool {
	if len(expectedTokens) == 0 {
		return false
	}

	// Filter torrent tokens (exclude year tokens and short tokens)
	filteredTorrentTokens := make([]string, 0, len(torrentTokens))
	for _, token := range torrentTokens {
		if !IsYearToken(token) && len(token) > 2 {
			filteredTorrentTokens = append(filteredTorrentTokens, token)
		}
	}

	// Check if expected tokens appear in order (not necessarily consecutive)
	expectedIdx := 0
	for _, torrentToken := range filteredTorrentTokens {
		if expectedIdx < len(expectedTokens) && torrentToken == expectedTokens[expectedIdx] {
			expectedIdx++
		}
	}
	return expectedIdx == len(expectedTokens)
}

// ExtractYearFromTitle extracts 4-digit year from title
// Prefers years in parentheses/brackets (more reliable) over standalone years in title
// When multiple standalone years exist, prefers the one appearing later in the title (release years are typically at the end)
func ExtractYearFromTitle(title string) int {
	// First, try to find year in parentheses or brackets (most reliable indicator)
	// Pattern: (YYYY) or [YYYY] or ( YYYY ) or [ YYYY ]
	parenthesesPattern := regexp.MustCompile(`[\[\(]\s*(19\d{2}|20\d{2})\s*[\]\)]`)
	matches := parenthesesPattern.FindStringSubmatch(title)
	if len(matches) > 1 {
		if year, err := strconv.Atoi(matches[1]); err == nil {
			return year
		}
	}

	// Fallback: find all standalone years (word boundary) and prefer the last one
	// This handles cases like "Blade Runner 2049 2017" where "2049" is part of title and "2017" is the release year
	yearPattern := regexp.MustCompile(`\b(19\d{2}|20\d{2})\b`)
	allMatches := yearPattern.FindAllStringSubmatch(title, -1)
	if len(allMatches) > 0 {
		// Use the last match (release years typically appear at the end of torrent titles)
		lastMatch := allMatches[len(allMatches)-1]
		if len(lastMatch) > 1 {
			if year, err := strconv.Atoi(lastMatch[1]); err == nil {
				return year
			}
		}
	}
	return 0
}

// IsYearToken checks if a token is a 4-digit year
func IsYearToken(token string) bool {
	if len(token) != 4 {
		return false
	}
	if year, err := strconv.Atoi(token); err == nil {
		return year >= 1900 && year <= 2099
	}
	return false
}

// NormalizeTokens splits title into normalized tokens for matching
func NormalizeTokens(title string) []string {
	normalized := strings.ToLower(title)
	normalized = regexp.MustCompile(`[^\w\s]`).ReplaceAllString(normalized, " ")
	normalized = regexp.MustCompile(`\s+`).ReplaceAllString(normalized, " ")

	tokens := strings.Fields(normalized)
	result := make([]string, 0, len(tokens))
	for _, token := range tokens {
		token = strings.TrimSpace(token)
		if len(token) > 0 {
			result = append(result, token)
		}
	}
	return result
}

// ParseIMDBIDToUint converts IMDB ID string to unsigned integer
func ParseIMDBIDToUint(imdbID string) uint {
	if imdbID == "" {
		return 0
	}
	// Remove "tt" prefix if present
	normalized := strings.TrimPrefix(imdbID, "tt")
	if normalized == "" {
		return 0
	}
	// Parse as uint
	if id, err := strconv.ParseUint(normalized, 10, 32); err == nil {
		return uint(id)
	}
	return 0
}

// FindYearConsensusFromRecords finds the most common year among records
// Returns the year that appears most frequently, or 0 if no clear consensus
func FindYearConsensusFromRecords(records []appmodel.CachedStreamRecord) int {
	if len(records) == 0 {
		return 0
	}

	yearCounts := make(map[int]int)
	totalWithYear := 0

	for _, record := range records {
		if record.Torrent == nil {
			continue
		}

		// Try multiple sources for year
		recordYear := 0

		// Priority 1: Extract from torrent title
		if record.Torrent.Title != "" {
			recordYear = ExtractYearFromTitle(record.Torrent.Title)
		}

		// Priority 2: Use MetaInfo year if available
		if recordYear == 0 && record.MetaInfo != nil && record.MetaInfo.FromYear > 0 {
			recordYear = record.MetaInfo.FromYear
		}

		// Priority 3: Use TitleInfo year if available
		if recordYear == 0 && record.TitleInfo != nil {
			// TitleInfo doesn't have Year field, but we can extract from title if TitleInfo.Title is set
			if record.TitleInfo.Title != "" {
				recordYear = ExtractYearFromTitle(record.TitleInfo.Title)
			}
		}

		if recordYear > 0 {
			yearCounts[recordYear]++
			totalWithYear++
		}
	}

	if totalWithYear == 0 {
		return 0
	}

	// Find the year with highest count
	maxCount := 0
	consensusYear := 0
	for y, count := range yearCounts {
		if count > maxCount {
			maxCount = count
			consensusYear = y
		}
	}

	// Only return consensus if it represents at least 50% of records with years
	// This prevents false consensus when years are evenly distributed
	if maxCount*2 >= totalWithYear {
		return consensusYear
	}

	return 0
}

// FilterRecordsByYear filters records to only keep those matching the specified year
func FilterRecordsByYear(records []appmodel.CachedStreamRecord, targetYear int) []appmodel.CachedStreamRecord {
	if targetYear <= 0 {
		return records
	}

	filtered := make([]appmodel.CachedStreamRecord, 0, len(records))
	for _, record := range records {
		if record.Torrent == nil {
			continue
		}

		recordYear := 0

		// Try multiple sources for year (same priority as findYearConsensus)
		if record.Torrent.Title != "" {
			recordYear = ExtractYearFromTitle(record.Torrent.Title)
		}
		if recordYear == 0 && record.MetaInfo != nil && record.MetaInfo.FromYear > 0 {
			recordYear = record.MetaInfo.FromYear
		}
		if recordYear == 0 && record.TitleInfo != nil && record.TitleInfo.Title != "" {
			recordYear = ExtractYearFromTitle(record.TitleInfo.Title)
		}

		// Keep record if year matches, or if no year could be extracted (don't filter out records without year info)
		if recordYear == 0 || recordYear == targetYear {
			filtered = append(filtered, record)
		}
	}

	return filtered
}
