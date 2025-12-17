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
		// For series, IMDB ID match is sufficient (don't require strict title match to avoid false rejections)
		// For movies with single-word titles, also require title match to prevent wrong IMDB IDs
		if record.Torrent.Imdb != 0 && expectedIMDBInt != 0 && record.Torrent.Imdb == expectedIMDBInt {
			// For movies with single-word titles, require title validation even with IMDB match
			// This prevents "Mad Square" from matching "(MAD)²" if torrent has wrong IMDB ID
			if contentType == "movie" {
				expectedTokens := NormalizeTokens(expectedTitle)
				expectedNonYearTokens := make([]string, 0, len(expectedTokens))
				for _, token := range expectedTokens {
					if !IsYearToken(token) && len(token) > 2 {
						expectedNonYearTokens = append(expectedNonYearTokens, token)
					}
				}
				originalNonYearTokenCount := 0
				for _, token := range expectedTokens {
					if !IsYearToken(token) {
						originalNonYearTokenCount++
					}
				}
				
				// For single-word movie titles, require strict title match even with IMDB match
				if len(expectedNonYearTokens) == 1 && originalNonYearTokenCount <= 2 {
					titleMatches := false
					if record.TitleInfo != nil && record.TitleInfo.Title != "" {
						titleMatches = TitleMatchesTokens(record.TitleInfo.Title, expectedTitle)
					}
					if !titleMatches {
						titleMatches = TitleMatchesTokens(record.Torrent.Title, expectedTitle)
					}
					if !titleMatches {
						log.Debugf("TorrentValidation: Record %d rejected - single-word movie requires title match even with IMDB match (expected: %s, torrent: '%s')", i, expectedTitle, record.Torrent.Title)
						continue
					}
					log.Debugf("TorrentValidation: Record %d passed - IMDB ID match with strict title match for single-word movie", i)
					validRecords = append(validRecords, record)
					continue
				}
			}
			
			// For series, IMDB ID match is usually sufficient, but check for obvious title mismatches
			// This prevents "30 Rock" torrents from matching "3rd Rock From The Sun" when IMDB IDs are wrong
			if contentType == "series" {
				// Check if title is obviously wrong (e.g., "30 Rock" vs "3rd Rock From The Sun")
				// Use lenient token matching to catch major mismatches while allowing episode title variations
				expectedTokens := NormalizeTokens(expectedTitle)
				torrentTitleToCheck := ""
				if record.TitleInfo != nil && record.TitleInfo.Title != "" {
					torrentTitleToCheck = record.TitleInfo.Title
				} else if record.Torrent != nil {
					torrentTitleToCheck = record.Torrent.Title
				}
				
				// Only reject if title is completely different (no significant token overlap)
				// This allows episode titles like "3rd Rock From The Sun S01E01 Brains And Eggs" to pass
				if torrentTitleToCheck != "" && len(expectedTokens) > 0 {
					// Extract key words from expected title (exclude common words like "the", "from", etc.)
					keyExpectedTokens := make([]string, 0)
					for _, token := range expectedTokens {
						if len(token) > 3 && token != "the" && token != "from" && token != "and" && !IsYearToken(token) {
							keyExpectedTokens = append(keyExpectedTokens, token)
						}
					}
					
					// Check if any key tokens from expected title appear in torrent title
					if len(keyExpectedTokens) > 0 {
						torrentLower := strings.ToLower(torrentTitleToCheck)
						foundKeyTokens := 0
						for _, keyToken := range keyExpectedTokens {
							if strings.Contains(torrentLower, keyToken) {
								foundKeyTokens++
							}
						}
						
						// Require at least 50% of key tokens to match (allows for episode titles)
						// This prevents "30 Rock" from matching "3rd Rock From The Sun" (only "rock" matches)
						if foundKeyTokens == 0 || (len(keyExpectedTokens) >= 2 && foundKeyTokens < len(keyExpectedTokens)/2) {
							log.Debugf("TorrentValidation: Record %d rejected - series IMDB match but title mismatch (expected key tokens: %v, torrent: '%s')", i, keyExpectedTokens, torrentTitleToCheck)
							continue
						}
					}
				}
				log.Debugf("TorrentValidation: Record %d passed - IMDB ID match for series with title validation", i)
			} else {
				log.Debugf("TorrentValidation: Record %d passed - IMDB ID match", i)
			}
			validRecords = append(validRecords, record)
			continue
		}

		// Priority 2: For series, accept if has parsed season/episode AND title matches (lenient)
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
			// Use lenient title matching for series (not strict) since torrents often have episode titles
			if hasSeasonEpisode {
				// Check if title matches using lenient matching (allows title to appear anywhere)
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

		// Priority 3: Token-based title matching
		// For series, use lenient matching (not strict) since torrents often have episode titles or formatting variations
		// However, add safeguards to prevent false positives
		if contentType == "series" {
			// For series, use lenient title matching but require:
			// 1. Title must match (lenient, allows episode titles)
			// 2. Title must appear in first 50% of tokens (prevents buried matches)
			// 3. Minimum token match threshold (prevents single-word false matches)

			// Check if expected title is a single-word title (requires IMDB match to prevent false positives)
			expectedTokens := NormalizeTokens(expectedTitle)
			expectedNonYearTokens := make([]string, 0, len(expectedTokens))
			for _, token := range expectedTokens {
				if !IsYearToken(token) && len(token) > 2 {
					expectedNonYearTokens = append(expectedNonYearTokens, token)
				}
			}
			originalNonYearTokenCount := 0
			for _, token := range expectedTokens {
				if !IsYearToken(token) {
					originalNonYearTokenCount++
				}
			}

			// For single-word series titles, require IMDB ID match to prevent false positives
			// This prevents "AIR" from matching "Masters of the Air", "Bel-Air", etc.
			if len(expectedNonYearTokens) == 1 && originalNonYearTokenCount <= 2 {
				if record.Torrent.Imdb == 0 || expectedIMDBInt == 0 || record.Torrent.Imdb != expectedIMDBInt {
					log.Debugf("TorrentValidation: Record %d rejected - single-word series title requires IMDB ID match (expected: %s, torrent: '%s')", i, expectedTitle, record.Torrent.Title)
					continue
				}
				// IMDB ID matches, allow through (will be caught by Priority 1 check above, but defensive)
			}

			titleMatches := false
			torrentTitleToCheck := ""
			if record.TitleInfo != nil && record.TitleInfo.Title != "" {
				torrentTitleToCheck = record.TitleInfo.Title
			} else if record.Torrent != nil {
				torrentTitleToCheck = record.Torrent.Title
			}
			
			if torrentTitleToCheck != "" {
				// Check basic token match
				titleMatches = TitleMatchesTokens(torrentTitleToCheck, expectedTitle)
				
				if titleMatches {
					// Additional safeguard: ensure title appears prominently (not buried)
					// Extract tokens from torrent title (expected tokens already computed above)
					torrentTokens := NormalizeTokens(torrentTitleToCheck)
					
					// For series, require title to appear in first 50% of tokens (prevents buried matches)
					// This prevents "Breaking Bad" from matching "The Bad Guys Breaking In" when "Breaking Bad" appears at the end
					if len(expectedNonYearTokens) > 0 {
						filteredTorrentTokens := make([]string, 0, len(torrentTokens))
						for _, token := range torrentTokens {
							if !IsYearToken(token) && len(token) > 2 {
								filteredTorrentTokens = append(filteredTorrentTokens, token)
							}
						}
						
						// Find where expected title appears
						foundAt := -1
						for i := 0; i <= len(filteredTorrentTokens)-len(expectedNonYearTokens); i++ {
							match := true
							for j := 0; j < len(expectedNonYearTokens); j++ {
								if i+j >= len(filteredTorrentTokens) || filteredTorrentTokens[i+j] != expectedNonYearTokens[j] {
									match = false
									break
								}
							}
							if match {
								foundAt = i
								break
							}
						}
						
						// Require title to appear in first 50% of tokens (or first 10 tokens, whichever is smaller)
						maxAllowedPosition := len(filteredTorrentTokens) / 2
						if maxAllowedPosition > 10 {
							maxAllowedPosition = 10
						}
						
						if foundAt == -1 || foundAt > maxAllowedPosition {
							// Title not found or found too late - reject
							log.Debugf("TorrentValidation: Record %d rejected - series title found too late (position: %d, max: %d, torrent: '%s')", i, foundAt, maxAllowedPosition, torrentTitleToCheck)
							titleMatches = false
						}
					}
				}
			}
			
			if titleMatches {
				log.Debugf("TorrentValidation: Record %d passed - series title match (lenient with safeguards)", i)
				validRecords = append(validRecords, record)
				continue
			}
		} else {
			// For movies, use regular token matching
			// However, for very short titles (single word), require IMDB ID match to prevent false positives
			// This prevents "(MAD)²" from matching "Bridget Jones Mad About the Boy"
			expectedTokens := NormalizeTokens(expectedTitle)
			expectedNonYearTokens := make([]string, 0, len(expectedTokens))
			for _, token := range expectedTokens {
				if !IsYearToken(token) && len(token) > 2 {
					expectedNonYearTokens = append(expectedNonYearTokens, token)
				}
			}
			
			// For single-word movie titles, require IMDB ID match AND strict title match (too ambiguous otherwise)
			if len(expectedNonYearTokens) == 1 {
				// First check: IMDB ID must match
				if record.Torrent.Imdb == 0 || expectedIMDBInt == 0 || record.Torrent.Imdb != expectedIMDBInt {
					log.Debugf("TorrentValidation: Record %d rejected - single-word movie title requires IMDB ID match (expected: %s, torrent: '%s')", i, expectedTitle, record.Torrent.Title)
					continue
				}
				// Second check: Even with IMDB match, title must also match strictly (prevents wrong IMDB IDs)
				titleMatches := false
				if record.TitleInfo != nil && record.TitleInfo.Title != "" {
					titleMatches = TitleMatchesTokens(record.TitleInfo.Title, expectedTitle)
				}
				if !titleMatches {
					titleMatches = TitleMatchesTokens(record.Torrent.Title, expectedTitle)
				}
				if !titleMatches {
					log.Debugf("TorrentValidation: Record %d rejected - single-word movie title requires strict title match even with IMDB match (expected: %s, torrent: '%s')", i, expectedTitle, record.Torrent.Title)
					continue
				}
				// Both IMDB and title match - allow through
				log.Debugf("TorrentValidation: Record %d passed - single-word movie title with IMDB and title match", i)
				validRecords = append(validRecords, record)
				continue
			}
			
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

	// For titles that became very short after filtering (e.g., "La Palma" -> ["palma"], "(MAD)²" -> ["mad"]),
	// require that the original title was also short and use stricter matching
	if len(expectedNonYearTokens) == 1 && originalNonYearTokenCount <= 2 {
		// For very short original titles (1-2 words) that become single token after filtering,
		// require consecutive match to prevent false positives like "La Palma" matching
		// "Detective Diaries ... The Phantom of La Palma" or "(MAD)²" matching "Bridget Jones Mad About the Boy"
		// Check if the single token appears, but also verify it's not buried in a long title
		if HasConsecutiveSequence(torrentTokens, expectedNonYearTokens) {
			// Also check that the torrent title isn't much longer (prevent false positives)
			filteredTorrentTokens := make([]string, 0, len(torrentTokens))
			for _, token := range torrentTokens {
				if !IsYearToken(token) && len(token) > 2 {
					filteredTorrentTokens = append(filteredTorrentTokens, token)
				}
			}
			// For single-word titles, be very strict: require the torrent to also be very short
			// This prevents "(MAD)²" from matching "Bridget Jones Mad About the Boy" (8 tokens)
			// or "When We Went MAD!" (4 tokens) or "Mad Square" (2 tokens)
			if originalNonYearTokenCount == 1 {
				// Single-word title: require torrent to have exactly 1 token (the expected word)
				// This allows matches like "MAD" or "MAD (2025)" (year filtered out) but rejects "Mad Square" or "Bridget Jones Mad About the Boy"
				// The year/quality tokens are already filtered out, so we only check the meaningful word tokens
				if len(filteredTorrentTokens) == 1 && filteredTorrentTokens[0] == expectedNonYearTokens[0] {
					return true
				}
				// If torrent has more than 1 word token, reject it (single-word titles are too ambiguous)
				return false
			}
			// For 2-word titles, allow slightly longer torrents but still be strict
			if len(filteredTorrentTokens) <= originalNonYearTokenCount+2 {
				return true
			}
			// If torrent is much longer, require the token to appear near the beginning
			// (first 3 tokens) to reduce false positives
			if len(filteredTorrentTokens) > originalNonYearTokenCount+2 {
				for i := 0; i < len(filteredTorrentTokens) && i < 3; i++ {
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
		// For 2-word titles, require strict matching to avoid false positives
		// (e.g., "After Life" should not match "Life After Life")
		if len(expectedNonYearTokens) == 2 {
			// Filter torrent tokens (exclude year tokens and short tokens)
			filteredTorrentTokens := make([]string, 0, len(torrentTokens))
			for _, token := range torrentTokens {
				if !IsYearToken(token) && len(token) > 2 {
					filteredTorrentTokens = append(filteredTorrentTokens, token)
				}
			}
			// Only accept if expected tokens appear consecutively at the very start of the title
			// This prevents "After Life" from matching "Life After Life" or "The After Life"
			if len(filteredTorrentTokens) >= 2 {
				if filteredTorrentTokens[0] == expectedNonYearTokens[0] && filteredTorrentTokens[1] == expectedNonYearTokens[1] {
					return true
				}
			}
			return false
		}
		// For 3-word titles, check consecutive first, then ordered
		if HasConsecutiveSequence(torrentTokens, expectedNonYearTokens) {
			return true
		}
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

// TitleMatchesTokensStrict checks if titles match using stricter rules for series
// requireStart: if true, requires expected title to appear at the beginning of torrent title
// This prevents "90 Day: Hunt For Love" from matching "90 Day Hunt For Love Between the Sheets"
func TitleMatchesTokensStrict(torrentTitle, expectedTitle string, requireStart bool) bool {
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

	filteredTorrentTokens := make([]string, 0, len(torrentTokens))
	for _, token := range torrentTokens {
		if !IsYearToken(token) && len(token) > 2 {
			filteredTorrentTokens = append(filteredTorrentTokens, token)
		}
	}

	if len(expectedNonYearTokens) == 0 {
		// If only year tokens, check year match
		return torrentYear > 0 && expectedYear > 0 && torrentYear == expectedYear
	}

	// For strict matching (series), require that expected tokens appear consecutively
	// and if requireStart is true, they must appear at the beginning
	if requireStart {
		// Check if expected tokens appear consecutively at the start of torrent title
		if len(filteredTorrentTokens) < len(expectedNonYearTokens) {
			return false
		}
		// Check if first N tokens match expected tokens consecutively
		match := true
		matchedEndIdx := -1
		for i := 0; i < len(expectedNonYearTokens); i++ {
			if i >= len(filteredTorrentTokens) || filteredTorrentTokens[i] != expectedNonYearTokens[i] {
				match = false
				break
			}
			matchedEndIdx = i
		}
		if match {
			// For series, check if there are significant additional words after the expected title
			// that might indicate a different series (like "Between the Sheets" in "90 Day Hunt For Love Between the Sheets")
			// Allow up to 2 additional short/common words (like "the", "of", "and") or quality indicators
			// but reject if there are 3+ additional significant words
			remainingTokens := len(filteredTorrentTokens) - (matchedEndIdx + 1)
			if remainingTokens > 0 {
				// Count significant words (length > 3) after the expected title
				significantWordsAfter := 0
				for i := matchedEndIdx + 1; i < len(filteredTorrentTokens); i++ {
					token := filteredTorrentTokens[i]
					// Skip common short words and quality indicators
					if len(token) > 3 && token != "the" && token != "and" && token != "for" && token != "with" {
						significantWordsAfter++
					}
				}
				// If there are 2+ significant words after expected title, likely a different series
				if significantWordsAfter >= 2 {
					return false
				}
			}
			return true
		}
		// Also allow if expected tokens appear consecutively within first few tokens (up to 2 extra tokens before)
		// This handles cases like "The 90 Day Hunt For Love" matching "90 Day: Hunt For Love"
		maxStartOffset := 2
		for offset := 1; offset <= maxStartOffset && offset < len(filteredTorrentTokens); offset++ {
			if len(filteredTorrentTokens) < offset+len(expectedNonYearTokens) {
				continue
			}
			match := true
			matchedEndIdx := -1
			for i := 0; i < len(expectedNonYearTokens); i++ {
				if filteredTorrentTokens[offset+i] != expectedNonYearTokens[i] {
					match = false
					break
				}
				matchedEndIdx = offset + i
			}
			if match {
				// Check for significant additional words after expected title
				remainingTokens := len(filteredTorrentTokens) - (matchedEndIdx + 1)
				if remainingTokens > 0 {
					significantWordsAfter := 0
					for i := matchedEndIdx + 1; i < len(filteredTorrentTokens); i++ {
						token := filteredTorrentTokens[i]
						if len(token) > 3 && token != "the" && token != "and" && token != "for" && token != "with" {
							significantWordsAfter++
						}
					}
					if significantWordsAfter >= 2 {
						return false
					}
				}
				return true
			}
		}
		return false
	}

	// If not requiring start, use consecutive sequence matching (still stricter than regular matching)
	return HasConsecutiveSequence(torrentTokens, expectedNonYearTokens)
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
