package database

import (
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"github.com/lib/pq"
	log "gitlab.com/dx616b/streamx/internal/logging"
)

// PrecachedContentItem represents a single item in the precached content table
type PrecachedContentItem struct {
	ID                    int            `json:"id" db:"id"`
	ContentType           string         `json:"content_type" db:"content_type"`
	Category              string         `json:"category" db:"category"`
	IMDBID                *string        `json:"imdb_id,omitempty" db:"imdb_id"`
	TMDBID                *int           `json:"tmdb_id,omitempty" db:"tmdb_id"`
	TraktID               *int           `json:"trakt_id,omitempty" db:"trakt_id"`
	TVDBID                *int           `json:"tvdb_id,omitempty" db:"tvdb_id"`
	Title                 string         `json:"title" db:"title"`
	Year                  *int           `json:"year,omitempty" db:"year"`
	Genres                pq.StringArray `json:"genres,omitempty" db:"genres"`
	Languages             pq.StringArray `json:"languages,omitempty" db:"languages"`
	Rating                *float64       `json:"rating,omitempty" db:"rating"`
	Runtime               *int           `json:"runtime,omitempty" db:"runtime"`
	Overview              *string        `json:"overview,omitempty" db:"overview"`
	PosterURL             *string        `json:"poster_url,omitempty" db:"poster_url"`
	FanartURL             *string        `json:"fanart_url,omitempty" db:"fanart_url"`
	Certification         *string        `json:"certification,omitempty" db:"certification"`
	Network               *string        `json:"network,omitempty" db:"network"`
	Status                *string        `json:"status,omitempty" db:"status"`
	FirstAired            *time.Time     `json:"first_aired,omitempty" db:"first_aired"`
	Released              *time.Time     `json:"released,omitempty" db:"released"`
	Source                string         `json:"source" db:"source"`
	HasCache              bool           `json:"has_cache" db:"has_cache"`
	CacheStatus           *string        `json:"cache_status,omitempty" db:"cache_status"`
	TMDBDetails           json.RawMessage `json:"tmdb_details,omitempty" db:"tmdb_details"`
	TMDBDetailsUpdatedAt  *time.Time     `json:"tmdb_details_updated_at,omitempty" db:"tmdb_details_updated_at"`
	CreatedAt             time.Time      `json:"created_at" db:"created_at"`
	UpdatedAt             time.Time      `json:"updated_at" db:"updated_at"`
}

// PrecachedContentFilter represents filters for querying precached content
type PrecachedContentFilter struct {
	ContentType *string   `json:"content_type,omitempty"`
	Category    *string   `json:"category,omitempty"`
	Query       *string   `json:"query,omitempty"`       // Text search in title
	Years       *string   `json:"years,omitempty"`       // Year range like "2020-2023" or "2020"
	Genres      []string  `json:"genres,omitempty"`      // Array of genres to match (OR)
	Languages   []string  `json:"languages,omitempty"`   // Array of languages to match (OR)
	MinRating   *float64  `json:"min_rating,omitempty"`  // Minimum rating 0.0-10.0
	MaxRating   *float64  `json:"max_rating,omitempty"`  // Maximum rating 0.0-10.0
	HasCache    *bool     `json:"has_cache,omitempty"`   // Filter by cache status
	Sources     []string  `json:"sources,omitempty"`     // Array of sources to include
	Limit       int       `json:"limit,omitempty"`       // Max results (default 100)
	Offset      int       `json:"offset,omitempty"`      // Pagination offset
	SortBy      *string   `json:"sort_by,omitempty"`     // Sort field: "rating", "year", "title", "created_at"
	SortOrder   *string   `json:"sort_order,omitempty"`  // Sort order: "asc", "desc" (default "desc")
}

// PrecachedContentManager handles database operations for precached content
type PrecachedContentManager struct {
	db *Database
}

// NewPrecachedContentManager creates a new precached content manager
func NewPrecachedContentManager(db *Database) *PrecachedContentManager {
	return &PrecachedContentManager{db: db}
}

// UpsertContent inserts or updates precached content items
// For precache operations, we first delete existing items for the same category/type,
// then insert fresh data. This ensures clean updates.
func (pcm *PrecachedContentManager) UpsertContent(items []PrecachedContentItem) error {
	if len(items) == 0 {
		return nil
	}

	// Group items by content_type and category for batch operations
	categoryGroups := make(map[string][]PrecachedContentItem)
	for _, item := range items {
		key := fmt.Sprintf("%s_%s", item.ContentType, item.Category)
		categoryGroups[key] = append(categoryGroups[key], item)
	}

	// Process each category group
	for categoryKey, groupItems := range categoryGroups {
		// Parse the key back to content type and category
		parts := strings.Split(categoryKey, "_")
		if len(parts) != 2 {
			continue
		}
		contentType := parts[0]
		category := parts[1]

		// Delete existing items for this category
		deleteQuery := `DELETE FROM precached_content WHERE content_type = $1 AND category = $2`
		_, err := pcm.db.Exec(deleteQuery, contentType, category)
		if err != nil {
			return fmt.Errorf("failed to delete existing items for %s %s: %w", contentType, category, err)
		}

		// Insert new items
		for _, item := range groupItems {
			// Convert string arrays to JSON
			genresJSON, err := stringArrayToJSON(item.Genres)
			if err != nil {
				log.Warnf("Failed to convert genres to JSON for item %s: %v", item.Title, err)
				genresJSON = []byte("[]")
			}

			languagesJSON, err := stringArrayToJSON(item.Languages)
			if err != nil {
				log.Warnf("Failed to convert languages to JSON for item %s: %v", item.Title, err)
				languagesJSON = []byte("[]")
			}

			insertStmt := `INSERT INTO precached_content (
				content_type, category, imdb_id, tmdb_id, trakt_id, tvdb_id, title, year,
				genres, languages, rating, runtime, overview, poster_url, fanart_url,
				certification, network, status, first_aired, released, source,
				has_cache, cache_status, tmdb_details, tmdb_details_updated_at, created_at, updated_at
			) VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12, $13, $14, $15,
			          $16, $17, $18, $19, $20, $21, $22, $23, $24, $25, CURRENT_TIMESTAMP, CURRENT_TIMESTAMP)`

			_, err = pcm.db.Exec(insertStmt,
				item.ContentType, item.Category, item.IMDBID, item.TMDBID, item.TraktID, item.TVDBID,
				item.Title, item.Year, genresJSON, languagesJSON, item.Rating,
				item.Runtime, item.Overview, item.PosterURL, item.FanartURL, item.Certification,
				item.Network, item.Status, item.FirstAired, item.Released, item.Source,
				item.HasCache, item.CacheStatus, item.TMDBDetails, item.TMDBDetailsUpdatedAt,
			)
			if err != nil {
				return fmt.Errorf("failed to insert item %s: %w", item.Title, err)
			}
		}

		log.Infof("Upserted %d items for %s %s", len(groupItems), contentType, category)
	}

	return nil
}

// UpsertSearchResults upserts search results by IMDB ID without deleting existing items
// This is used to cache items found during user searches
func (pcm *PrecachedContentManager) UpsertSearchResults(items []PrecachedContentItem) error {
	if len(items) == 0 {
		return nil
	}

	inserted := 0
	updated := 0

	for _, item := range items {
		if item.IMDBID == nil || *item.IMDBID == "" {
			continue
		}

		// Convert string arrays to JSON
		genresJSON, err := stringArrayToJSON(item.Genres)
		if err != nil {
			log.Warnf("Failed to convert genres to JSON for item %s: %v", item.Title, err)
			genresJSON = []byte("[]")
		}

		languagesJSON, err := stringArrayToJSON(item.Languages)
		if err != nil {
			log.Warnf("Failed to convert languages to JSON for item %s: %v", item.Title, err)
			languagesJSON = []byte("[]")
		}

		// Check if item already exists
		var existingID int
		checkQuery := `SELECT id FROM precached_content WHERE imdb_id = $1 AND content_type = $2 LIMIT 1`
		err = pcm.db.QueryRow(checkQuery, item.IMDBID, item.ContentType).Scan(&existingID)
		
		if err == nil && existingID > 0 {
			// Update existing item
			updateStmt := `UPDATE precached_content SET
				tmdb_id = $1,
				trakt_id = $2,
				tvdb_id = $3,
				title = $4,
				year = $5,
				genres = $6,
				languages = $7,
				rating = $8,
				runtime = $9,
				overview = $10,
				poster_url = $11,
				fanart_url = $12,
				certification = $13,
				network = $14,
				status = $15,
				first_aired = $16,
				released = $17,
				source = $18,
				has_cache = $19,
				cache_status = $20,
				updated_at = CURRENT_TIMESTAMP
			WHERE imdb_id = $21 AND content_type = $22`
			
			_, err = pcm.db.Exec(updateStmt,
				item.TMDBID, item.TraktID, item.TVDBID, item.Title, item.Year,
				genresJSON, languagesJSON, item.Rating, item.Runtime, item.Overview,
				item.PosterURL, item.FanartURL, item.Certification, item.Network,
				item.Status, item.FirstAired, item.Released, item.Source,
				item.HasCache, item.CacheStatus, item.IMDBID, item.ContentType,
			)
			if err == nil {
				updated++
			}
		} else {
			// Insert new item
			insertStmt := `INSERT INTO precached_content (
				content_type, category, imdb_id, tmdb_id, trakt_id, tvdb_id, title, year,
				genres, languages, rating, runtime, overview, poster_url, fanart_url,
				certification, network, status, first_aired, released, source,
				has_cache, cache_status, created_at, updated_at
			) VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12, $13, $14, $15,
			          $16, $17, $18, $19, $20, $21, $22, $23, CURRENT_TIMESTAMP, CURRENT_TIMESTAMP)`
			
			_, err = pcm.db.Exec(insertStmt,
				item.ContentType, item.Category, item.IMDBID, item.TMDBID, item.TraktID, item.TVDBID,
				item.Title, item.Year, genresJSON, languagesJSON, item.Rating,
				item.Runtime, item.Overview, item.PosterURL, item.FanartURL, item.Certification,
				item.Network, item.Status, item.FirstAired, item.Released, item.Source,
				item.HasCache, item.CacheStatus,
			)
			if err == nil {
				inserted++
			}
		}
		
		if err != nil {
			log.Debugf("Failed to upsert search result %s: %v", item.Title, err)
		}
	}

	if inserted > 0 || updated > 0 {
		log.Debugf("Upserted %d search results in precached_content table (%d inserted, %d updated)", inserted+updated, inserted, updated)
	}

	return nil
}

// QueryContent queries precached content with filters
func (pcm *PrecachedContentManager) QueryContent(filter PrecachedContentFilter) ([]PrecachedContentItem, int, error) {
	// Set defaults
	if filter.Limit <= 0 {
		filter.Limit = 100
	}
	if filter.Limit > 1000 {
		filter.Limit = 1000 // Max limit
	}

	// Build query
	query := `SELECT
		id, content_type, category, imdb_id, tmdb_id, trakt_id, tvdb_id, title, year,
		genres, languages, rating, runtime, overview, poster_url, fanart_url,
		certification, network, status, first_aired, released, source,
		has_cache, cache_status, tmdb_details, tmdb_details_updated_at, created_at, updated_at,
		COUNT(*) OVER() as total_count
	FROM precached_content WHERE 1=1`

	args := []interface{}{}
	argCount := 0

	// Add filters
	if filter.ContentType != nil {
		argCount++
		query += fmt.Sprintf(" AND content_type = $%d", argCount)
		args = append(args, *filter.ContentType)
	}

	if filter.Category != nil {
		argCount++
		query += fmt.Sprintf(" AND category = $%d", argCount)
		args = append(args, *filter.Category)
	}

	if filter.Query != nil && *filter.Query != "" {
		argCount++
		query += fmt.Sprintf(" AND title ILIKE $%d", argCount)
		args = append(args, "%"+*filter.Query+"%")
	}

	if filter.Years != nil && *filter.Years != "" {
		// Parse year range (e.g., "2020-2023" or "2020")
		years := parseYearRange(*filter.Years)
		if years.min > 0 {
			argCount++
			query += fmt.Sprintf(" AND year >= $%d", argCount)
			args = append(args, years.min)
		}
		if years.max > 0 {
			argCount++
			query += fmt.Sprintf(" AND year <= $%d", argCount)
			args = append(args, years.max)
		}
	}

	if len(filter.Genres) > 0 {
		argCount++
		query += fmt.Sprintf(" AND genres && $%d", argCount)
		args = append(args, pq.Array(filter.Genres))
	}

	if len(filter.Languages) > 0 {
		argCount++
		query += fmt.Sprintf(" AND languages && $%d", argCount)
		args = append(args, pq.Array(filter.Languages))
	}

	if filter.MinRating != nil {
		argCount++
		query += fmt.Sprintf(" AND rating >= $%d", argCount)
		args = append(args, *filter.MinRating)
	}

	if filter.MaxRating != nil {
		argCount++
		query += fmt.Sprintf(" AND rating <= $%d", argCount)
		args = append(args, *filter.MaxRating)
	}

	if filter.HasCache != nil {
		argCount++
		query += fmt.Sprintf(" AND has_cache = $%d", argCount)
		args = append(args, *filter.HasCache)
	}

	if len(filter.Sources) > 0 {
		argCount++
		query += fmt.Sprintf(" AND source = ANY($%d)", argCount)
		args = append(args, pq.Array(filter.Sources))
	}

	// Add sorting
	sortBy := "rating"
	if filter.SortBy != nil {
		sortBy = *filter.SortBy
	}
	sortOrder := "DESC"
	if filter.SortOrder != nil {
		sortOrder = *filter.SortOrder
	}

	// Validate sort field to prevent SQL injection
	validSortFields := map[string]bool{
		"rating": true, "year": true, "title": true, "created_at": true,
		"updated_at": true,
	}
	if !validSortFields[sortBy] {
		sortBy = "rating"
	}

	query += fmt.Sprintf(" ORDER BY %s %s", sortBy, sortOrder)

	// Add pagination
	if filter.Offset > 0 {
		argCount++
		query += fmt.Sprintf(" OFFSET $%d", argCount)
		args = append(args, filter.Offset)
	}

	argCount++
	query += fmt.Sprintf(" LIMIT $%d", argCount)
	args = append(args, filter.Limit)

	// Execute query
	rows, err := pcm.db.Query(query, args...)
	if err != nil {
		return nil, 0, fmt.Errorf("failed to query precached content: %w", err)
	}
	defer rows.Close()

	var items []PrecachedContentItem
	var totalCount int

	for rows.Next() {
		var item PrecachedContentItem
		err := rows.Scan(
			&item.ID, &item.ContentType, &item.Category, &item.IMDBID, &item.TMDBID,
			&item.TraktID, &item.TVDBID, &item.Title, &item.Year, pq.Array(&item.Genres),
			pq.Array(&item.Languages), &item.Rating, &item.Runtime, &item.Overview,
			&item.PosterURL, &item.FanartURL, &item.Certification, &item.Network,
			&item.Status, &item.FirstAired, &item.Released, &item.Source,
			&item.HasCache, &item.CacheStatus, &item.TMDBDetails, &item.TMDBDetailsUpdatedAt,
			&item.CreatedAt, &item.UpdatedAt, &totalCount,
		)
		if err != nil {
			return nil, 0, fmt.Errorf("failed to scan row: %w", err)
		}
		items = append(items, item)
	}

	if err = rows.Err(); err != nil {
		return nil, 0, fmt.Errorf("error iterating rows: %w", err)
	}

	return items, totalCount, nil
}

// DeleteOldContent removes content older than the specified duration
func (pcm *PrecachedContentManager) DeleteOldContent(olderThan time.Duration) error {
	query := `DELETE FROM precached_content WHERE updated_at < $1`
	result, err := pcm.db.Exec(query, time.Now().Add(-olderThan))
	if err != nil {
		return fmt.Errorf("failed to delete old content: %w", err)
	}

	rowsAffected, err := result.RowsAffected()
	if err != nil {
		return fmt.Errorf("failed to get rows affected: %w", err)
	}

	log.Infof("Deleted %d old precached content items", rowsAffected)
	return nil
}

// GetStats returns statistics about precached content
func (pcm *PrecachedContentManager) GetStats() (map[string]interface{}, error) {
	query := `
		SELECT
			content_type,
			category,
			COUNT(*) as count,
			AVG(rating) as avg_rating,
			MIN(year) as min_year,
			MAX(year) as max_year
		FROM precached_content
		GROUP BY content_type, category
		ORDER BY content_type, category`

	rows, err := pcm.db.Query(query)
	if err != nil {
		return nil, fmt.Errorf("failed to get stats: %w", err)
	}
	defer rows.Close()

	stats := make(map[string]interface{})
	totalCount := 0

	for rows.Next() {
		var contentType, category string
		var count int
		var avgRating, minYear, maxYear *float64

		err := rows.Scan(&contentType, &category, &count, &avgRating, &minYear, &maxYear)
		if err != nil {
			return nil, fmt.Errorf("failed to scan stats row: %w", err)
		}

		totalCount += count

		key := fmt.Sprintf("%s_%s", contentType, category)
		stats[key] = map[string]interface{}{
			"count":       count,
			"avg_rating":  avgRating,
			"year_range":  fmt.Sprintf("%v-%v", minYear, maxYear),
		}
	}

	stats["total_count"] = totalCount
	return stats, nil
}

// HasTorrentResults checks if content is cached using the database
func (pcm *PrecachedContentManager) HasTorrentResults(cacheKey string) bool {
	// We need to access the database's HasTorrentResults method
	// Since pcm.db is *Database, we can call it directly
	return pcm.db.HasTorrentResults(cacheKey)
}

// GetTMDBDetails retrieves cached TMDB details by TMDB ID and content type
func (pcm *PrecachedContentManager) GetTMDBDetails(tmdbID int, contentType string) (json.RawMessage, *time.Time, error) {
	var details json.RawMessage
	var updatedAt *time.Time

	query := `SELECT tmdb_details, tmdb_details_updated_at 
	          FROM precached_content 
	          WHERE tmdb_id = $1 AND content_type = $2 AND tmdb_details IS NOT NULL
	          ORDER BY tmdb_details_updated_at DESC
	          LIMIT 1`

	err := pcm.db.QueryRow(query, tmdbID, contentType).Scan(&details, &updatedAt)
	if err != nil {
		return nil, nil, err
	}

	return details, updatedAt, nil
}

// SetTMDBDetails updates or inserts TMDB details for items with matching TMDB ID and content type
// If no matching item exists, it will update any item with the same TMDB ID, or log a warning
func (pcm *PrecachedContentManager) SetTMDBDetails(tmdbID int, contentType string, details json.RawMessage) error {
	// First, try to update existing items with matching TMDB ID and content type
	updateQuery := `UPDATE precached_content 
	                SET tmdb_details = $1, tmdb_details_updated_at = CURRENT_TIMESTAMP, updated_at = CURRENT_TIMESTAMP
	                WHERE tmdb_id = $2 AND content_type = $3`

	result, err := pcm.db.Exec(updateQuery, details, tmdbID, contentType)
	if err != nil {
		return fmt.Errorf("failed to update TMDB details: %w", err)
	}

	rowsAffected, err := result.RowsAffected()
	if err != nil {
		return fmt.Errorf("failed to get rows affected: %w", err)
	}

	if rowsAffected > 0 {
		log.Debugf("Updated TMDB details in precached_content for %d items (tmdb_id=%d, content_type=%s)", rowsAffected, tmdbID, contentType)
		return nil
	}

	// If no rows were updated, try to find any item with this TMDB ID (different content type or category)
	// and update it anyway, so the details are stored in the database
	// Note: PostgreSQL doesn't support LIMIT in UPDATE, so we update all matching items
	fallbackQuery := `UPDATE precached_content 
	                  SET tmdb_details = $1, tmdb_details_updated_at = CURRENT_TIMESTAMP, updated_at = CURRENT_TIMESTAMP
	                  WHERE tmdb_id = $2`

	result, err = pcm.db.Exec(fallbackQuery, details, tmdbID)
	if err != nil {
		return fmt.Errorf("failed to update TMDB details (fallback): %w", err)
	}

	rowsAffected, err = result.RowsAffected()
	if err != nil {
		return fmt.Errorf("failed to get rows affected (fallback): %w", err)
	}

	if rowsAffected > 0 {
		log.Debugf("Updated TMDB details in precached_content (fallback) for tmdb_id=%d", tmdbID)
		return nil
	}

	// If still no rows updated, the item doesn't exist in precached_content
	// Log a warning but don't fail - the details will be cached on next precache run
	log.Debugf("TMDB details not stored: no matching item in precached_content (tmdb_id=%d, content_type=%s). Will be cached during next precache run.", tmdbID, contentType)
	return nil
}

// stringArrayToJSON converts a string array to JSON bytes
func stringArrayToJSON(arr pq.StringArray) ([]byte, error) {
	if len(arr) == 0 {
		return []byte("[]"), nil
	}
	return json.Marshal(arr)
}

// yearRange represents a year range for filtering
type yearRange struct {
	min, max int
}

// parseYearRange parses year range strings like "2020-2023" or "2020"
func parseYearRange(years string) yearRange {
	// Simple parsing - can be enhanced
	if years == "" {
		return yearRange{}
	}

	// Check if it's a range
	if len(years) == 9 && years[4] == '-' {
		// Format: "2020-2023"
		var min, max int
		fmt.Sscanf(years, "%d-%d", &min, &max)
		return yearRange{min: min, max: max}
	}

	// Single year
	var year int
	fmt.Sscanf(years, "%d", &year)
	return yearRange{min: year, max: year}
}
