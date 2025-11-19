package utils

import (
	"strconv"
	"strings"
)

// ParseContentID normalizes a content identifier and extracts the base ID,
// season, and episode. Accepts both legacy colon-separated (tt1234567:1:2)
// and current underscore-separated (tt1234567_1_2) formats.
func ParseContentID(contentID string) (baseID string, season int, episode int, ok bool) {
	normalized := strings.TrimSpace(contentID)
	if normalized == "" {
		return "", 0, 0, false
	}

	normalized = strings.ReplaceAll(normalized, ":", "_")
	normalized = strings.Trim(normalized, "_")
	if normalized == "" {
		return "", 0, 0, false
	}

	rawParts := strings.Split(normalized, "_")
	parts := make([]string, 0, len(rawParts))
	for _, part := range rawParts {
		part = strings.TrimSpace(part)
		if part != "" {
			parts = append(parts, part)
		}
	}

	if len(parts) == 0 {
		return "", 0, 0, false
	}

	baseID = parts[0]
	if len(parts) >= 2 {
		if s, err := strconv.Atoi(parts[1]); err == nil {
			season = s
		}
	}
	if len(parts) >= 3 {
		if e, err := strconv.Atoi(parts[2]); err == nil {
			episode = e
		}
	}

	ok = season > 0 && episode > 0
	return baseID, season, episode, ok
}








