package services

import "fmt"

// BuildImprovedSearchQuery creates a more precise search query including year (IMDB ID removed as it reduces results)
// This is a shared utility function used across multiple services to maintain consistency in search query formatting
func BuildImprovedSearchQuery(title string, year int) string {
	// Start with the original title
	query := title

	// Add year if available
	if year > 0 {
		query = fmt.Sprintf("%s %d", query, year)
	}

	// Note: IMDB ID removed from query as it reduces results on most indexers
	// Most indexers don't support IMDB ID search or handle it poorly

	return query
}

