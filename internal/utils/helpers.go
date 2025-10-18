package utils

import (
	"fmt"
	"regexp"
	"strings"
)

// IMDB ID validation and normalization

// IsValidIMDBID checks if a string is a valid IMDB ID format (tt + 7-8 digits)
func IsValidIMDBID(imdbID string) bool {
	if imdbID == "" {
		return false
	}

	// Must start with "tt" and be 9-10 characters (tt + 7-8 digits)
	if len(imdbID) < 9 || len(imdbID) > 10 || !strings.HasPrefix(imdbID, "tt") {
		return false
	}

	// Check if remaining characters are all digits
	remaining := imdbID[2:]
	for _, char := range remaining {
		if char < '0' || char > '9' {
			return false
		}
	}

	return true
}

// NormalizeIMDBID normalizes an IMDB ID to the correct format (tt + 7-8 digits)
func NormalizeIMDBID(imdbID string) (string, error) {
	if imdbID == "" {
		return "", fmt.Errorf("empty IMDB ID")
	}

	// Remove any whitespace
	imdbID = strings.TrimSpace(imdbID)

	// Extract digits only (ignore any letters or other characters)
	digits := regexp.MustCompile(`\d+`).FindString(imdbID)
	if digits == "" {
		return "", fmt.Errorf("no digits found in IMDB ID: %s", imdbID)
	}

	// Accept 7-8 digits (IMDB IDs can be either length)
	if len(digits) < 7 || len(digits) > 8 {
		return "", fmt.Errorf("IMDB ID must have 7-8 digits, found %d: %s", len(digits), imdbID)
	}

	// Return normalized format
	return "tt" + digits, nil
}

// IsMalformedIMDBID checks if an IMDB ID is malformed (not in tt + 7-8 digits format)
func IsMalformedIMDBID(imdbID string) bool {
	return !IsValidIMDBID(imdbID)
}

// ExtractIMDBIDFromString extracts and normalizes IMDB ID from a string
func ExtractIMDBIDFromString(input string) (string, error) {
	if input == "" {
		return "", fmt.Errorf("empty input")
	}

	// Look for tt followed by digits pattern
	re := regexp.MustCompile(`tt\d+`)
	matches := re.FindAllString(input, -1)

	if len(matches) == 0 {
		return "", fmt.Errorf("no IMDB ID pattern found in: %s", input)
	}

	// Use the first match and normalize it
	return NormalizeIMDBID(matches[0])
}
