package database

import (
	"encoding/json"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/lib/pq"
	log "gitlab.com/dx616b/streamx/internal/logging"
)

// PrecachedContentItem represents a single item in the precached content table
type PrecachedContentItem struct {
	ID                   int             `json:"id" db:"id"`
	ContentType          string          `json:"content_type" db:"content_type"`
	Category             string          `json:"category" db:"category"`
	IMDBID               *string         `json:"imdb_id,omitempty" db:"imdb_id"`
	TMDBID               *int            `json:"tmdb_id,omitempty" db:"tmdb_id"`
	TraktID              *int            `json:"trakt_id,omitempty" db:"trakt_id"`
	TVDBID               *int            `json:"tvdb_id,omitempty" db:"tvdb_id"`
	Title                string          `json:"title" db:"title"`
	Year                 *int            `json:"year,omitempty" db:"year"`
	Genres               pq.StringArray  `json:"genres,omitempty" db:"genres"`
	Languages            pq.StringArray  `json:"languages,omitempty" db:"languages"`
	Rating               *float64        `json:"rating,omitempty" db:"rating"`
	Runtime              *int            `json:"runtime,omitempty" db:"runtime"`
	Overview             *string         `json:"overview,omitempty" db:"overview"`
	PosterURL            *string         `json:"poster_url,omitempty" db:"poster_url"`
	FanartURL            *string         `json:"fanart_url,omitempty" db:"fanart_url"`
	Certification        *string         `json:"certification,omitempty" db:"certification"`
	Network              *string         `json:"network,omitempty" db:"network"`
	Status               *string         `json:"status,omitempty" db:"status"`
	FirstAired           *time.Time      `json:"first_aired,omitempty" db:"first_aired"`
	Released             *time.Time      `json:"released,omitempty" db:"released"`
	Source               string          `json:"source" db:"source"`
	HasCache             bool            `json:"has_cache" db:"has_cache"`
	CacheStatus          *string         `json:"cache_status,omitempty" db:"cache_status"`
	TMDBDetails          json.RawMessage `json:"tmdb_details,omitempty" db:"tmdb_details"`
	TMDBDetailsUpdatedAt *time.Time      `json:"tmdb_details_updated_at,omitempty" db:"tmdb_details_updated_at"`
	CreatedAt            time.Time       `json:"created_at" db:"created_at"`
	UpdatedAt            time.Time       `json:"updated_at" db:"updated_at"`
}

// PrecachedContentFilter represents filters for querying precached content
type PrecachedContentFilter struct {
	ContentType *string  `json:"content_type,omitempty"`
	Category    *string  `json:"category,omitempty"`
	Query       *string  `json:"query,omitempty"`      // Text search in title
	Years       *string  `json:"years,omitempty"`      // Year range like "2020-2023" or "2020"
	Genres      []string `json:"genres,omitempty"`     // Array of genres to match (AND - all must match)
	Languages   []string `json:"languages,omitempty"`  // Array of languages to match (OR)
	MinRating   *float64 `json:"min_rating,omitempty"` // Minimum rating 0.0-10.0
	MaxRating   *float64 `json:"max_rating,omitempty"` // Maximum rating 0.0-10.0
	HasCache    *bool    `json:"has_cache,omitempty"`  // Filter by cache status
	Sources     []string `json:"sources,omitempty"`    // Array of sources to include
	Limit       int      `json:"limit,omitempty"`      // Max results (default 100)
	Offset      int      `json:"offset,omitempty"`     // Pagination offset
	SortBy      *string  `json:"sort_by,omitempty"`    // Sort field: "rating", "year", "title", "created_at"
	SortOrder   *string  `json:"sort_order,omitempty"` // Sort order: "asc", "desc" (default "desc")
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
// Returns a list of TMDB IDs that were successfully inserted/updated
// This allows callers to only fetch TMDB details for items that actually exist in the database
func (pcm *PrecachedContentManager) UpsertContent(items []PrecachedContentItem) ([]int, error) {
	if len(items) == 0 {
		return nil, nil
	}

	successfulTMDBIDs := make([]int, 0, len(items))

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

		// First, mark all existing items in this category for potential deletion
		// We'll track which ones we update/insert, then delete only the ones not touched
		existingIDs := make(map[string]int) // imdb_id -> id
		rows, err := pcm.db.Query(`SELECT id, imdb_id FROM precached_content WHERE content_type = $1 AND category = $2`, contentType, category)
		if err == nil {
			defer rows.Close()
			for rows.Next() {
				var id int
				var imdbID *string
				if err := rows.Scan(&id, &imdbID); err == nil && imdbID != nil && *imdbID != "" {
					existingIDs[*imdbID] = id
				}
			}
		}

		upsertedIDs := make(map[string]bool)

		// Upsert items (update if exists with IMDB ID, insert if new)
		for _, item := range groupItems {
			// Convert string arrays to JSON with validation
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

			// Validate JSON before insertion
			if !json.Valid(genresJSON) {
				log.Warnf("Invalid genres JSON for item %s, using empty array", item.Title)
				genresJSON = []byte("[]")
			}
			if !json.Valid(languagesJSON) {
				log.Warnf("Invalid languages JSON for item %s, using empty array", item.Title)
				languagesJSON = []byte("[]")
			}

			// Use PostgreSQL UPSERT with ON CONFLICT to preserve tmdb_details
			// If item exists (by IMDB ID + content type + category), update it
			// If item is new, insert it
			// This allows the same item to exist in multiple categories (e.g., popular AND trending)
			// This prevents losing TMDB details during refresh
			var affectedID int
			if item.IMDBID != nil && *item.IMDBID != "" {
				// Try to update existing item first (match by imdb_id + content_type + category)
				updateStmt := `UPDATE precached_content SET
					tmdb_id = $1, trakt_id = $2, tvdb_id = $3, title = $4, year = $5,
					genres = $6, languages = $7, rating = $8, runtime = $9, overview = $10,
					poster_url = $11, fanart_url = $12, certification = $13, network = $14, status = $15,
					first_aired = $16, released = $17, source = $18, has_cache = $19, cache_status = $20,
					updated_at = CURRENT_TIMESTAMP
					WHERE imdb_id = $21 AND content_type = $22 AND category = $23
					RETURNING id`

				err = pcm.db.QueryRow(updateStmt,
					item.TMDBID, item.TraktID, item.TVDBID, item.Title, item.Year,
					genresJSON, languagesJSON, item.Rating, item.Runtime, item.Overview,
					item.PosterURL, item.FanartURL, item.Certification, item.Network, item.Status,
					item.FirstAired, item.Released, item.Source, item.HasCache, item.CacheStatus,
					item.IMDBID, item.ContentType, item.Category,
				).Scan(&affectedID)

				if err == nil {
					// Successfully updated
					upsertedIDs[*item.IMDBID] = true
					continue
				}
			}

			// Item doesn't exist or has no IMDB ID - insert new
			insertStmt := `INSERT INTO precached_content (
				content_type, category, imdb_id, tmdb_id, trakt_id, tvdb_id, title, year,
				genres, languages, rating, runtime, overview, poster_url, fanart_url,
				certification, network, status, first_aired, released, source,
				has_cache, cache_status, created_at, updated_at
			) VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12, $13, $14, $15,
			          $16, $17, $18, $19, $20, $21, $22, $23, CURRENT_TIMESTAMP, CURRENT_TIMESTAMP)
			RETURNING id`

			err = pcm.db.QueryRow(insertStmt,
				item.ContentType, item.Category, item.IMDBID, item.TMDBID, item.TraktID, item.TVDBID,
				item.Title, item.Year, genresJSON, languagesJSON, item.Rating,
				item.Runtime, item.Overview, item.PosterURL, item.FanartURL, item.Certification,
				item.Network, item.Status, item.FirstAired, item.Released, item.Source,
				item.HasCache, item.CacheStatus,
			).Scan(&affectedID)

			if err != nil {
				log.Errorf("Failed to upsert item %s (genres=%s, languages=%s): %v",
					item.Title, string(genresJSON), string(languagesJSON), err)
				// Continue with other items instead of failing the entire batch
				continue
			}

			// Track successfully inserted items by IMDB ID and TMDB ID
			if item.IMDBID != nil && *item.IMDBID != "" {
				upsertedIDs[*item.IMDBID] = true
			}
			if item.TMDBID != nil && *item.TMDBID != 0 {
				successfulTMDBIDs = append(successfulTMDBIDs, *item.TMDBID)
			}
		}

		// Keep existing items instead of deleting anything that is not in the latest batch.
		// This allows nightly precache runs to accumulate entries over time up to the global target (e.g. 10k+).

		log.Infof("Upserted %d items for %s %s (updated: %d, new: %d, failed: %d)",
			len(groupItems), contentType, category,
			len(upsertedIDs), len(groupItems)-len(upsertedIDs),
			len(groupItems)-len(upsertedIDs))
	}

	log.Debugf("Successfully upserted %d items with TMDB IDs", len(successfulTMDBIDs))
	return successfulTMDBIDs, nil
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

		// Check if item already exists in this specific category
		var existingID int
		checkQuery := `SELECT id FROM precached_content WHERE imdb_id = $1 AND content_type = $2 AND category = $3 LIMIT 1`
		err = pcm.db.QueryRow(checkQuery, item.IMDBID, item.ContentType, item.Category).Scan(&existingID)

		if err == nil && existingID > 0 {
			// Update existing item in this category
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
			WHERE imdb_id = $21 AND content_type = $22 AND category = $23`

			_, err = pcm.db.Exec(updateStmt,
				item.TMDBID, item.TraktID, item.TVDBID, item.Title, item.Year,
				genresJSON, languagesJSON, item.Rating, item.Runtime, item.Overview,
				item.PosterURL, item.FanartURL, item.Certification, item.Network,
				item.Status, item.FirstAired, item.Released, item.Source,
				item.HasCache, item.CacheStatus, item.IMDBID, item.ContentType, item.Category,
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
	// Only include items that have both IMDB and TMDB IDs (required for proper artwork/metadata)
	query := `SELECT
		id, content_type, category, imdb_id, tmdb_id, trakt_id, tvdb_id, title, year,
		genres, languages, rating, runtime, overview, poster_url, fanart_url,
		certification, network, status, first_aired, released, source,
		has_cache, cache_status, tmdb_details, tmdb_details_updated_at, created_at, updated_at,
		COUNT(*) OVER() as total_count
	FROM precached_content WHERE imdb_id IS NOT NULL AND imdb_id != '' AND tmdb_id IS NOT NULL`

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

	// Exclude future releases by default (unless years filter explicitly includes future years)
	// This prevents showing movies/shows that haven't been released yet
	currentYear := time.Now().Year()
	// Only apply this filter if:
	// 1. No explicit years filter is set, OR
	// 2. Years filter doesn't explicitly include future years
	shouldExcludeFuture := true
	if filter.Years != nil && *filter.Years != "" {
		years := parseYearRange(*filter.Years)
		// If user explicitly requests future years, don't filter them out
		if years.max > currentYear {
			shouldExcludeFuture = false
		}
	}
	if shouldExcludeFuture {
		argCount++
		query += fmt.Sprintf(" AND (year IS NULL OR year <= $%d)", argCount)
		args = append(args, currentYear)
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
		// Use case-insensitive AND logic - check if ALL of the filter genres match item genres
		// Normalize genre names for comparison (handle hyphens, spaces, variations)
		// If user selects "action,drama", show items that have BOTH action AND drama
		for _, genre := range filter.Genres {
			argCount++
			genreNormalized := normalizeGenreNameForDB(genre)
			// Use jsonb_array_elements_text to extract genres and compare case-insensitively
			// Also normalize the stored genre by replacing hyphens with spaces for comparison
			// Each genre condition is ANDed together (all must match)
			// Normalize stored genre: lowercase, replace hyphens with spaces, trim, normalize multiple spaces
			// Use regexp_replace to normalize multiple spaces to single space, then compare
			query += fmt.Sprintf(" AND EXISTS (SELECT 1 FROM jsonb_array_elements_text(genres) AS g WHERE LOWER(TRIM(REGEXP_REPLACE(REPLACE(g, '-', ' '), '\\s+', ' ', 'g'))) = LOWER($%d))", argCount)
			args = append(args, genreNormalized)
		}
	}

	if len(filter.Languages) > 0 {
		// Use case-insensitive OR logic - check if any of the filter languages match any item languages
		// Normalize language codes for comparison (e.g., "en-US" -> "en", "English" -> "en")
		// Languages is stored as JSONB array, so use jsonb_array_elements_text to expand it
		// Handle NULL languages by checking if languages IS NOT NULL before expanding
		languageConditions := []string{}
		for _, lang := range filter.Languages {
			argCount++
			langNormalized := normalizeLanguageCode(lang)
			// Use jsonb_array_elements_text to expand the JSONB array, then normalize each language code
			// Extract base code: SPLIT_PART(l, '-', 1) gets part before hyphen, SPLIT_PART(..., '_', 1) gets part before underscore
			// Then use LEFT to get first 2 characters (base language code like "en", "es", etc.)
			// Also check exact match for full language codes
			// jsonb_array_elements_text returns text, so we can use it directly
			// Only check if languages is not NULL and not empty
			baseCodeExpr := "LOWER(LEFT(SPLIT_PART(SPLIT_PART(TRIM(l), '-', 1), '_', 1), 2))"
			languageConditions = append(languageConditions, fmt.Sprintf("(languages IS NOT NULL AND jsonb_array_length(languages) > 0 AND EXISTS (SELECT 1 FROM jsonb_array_elements_text(languages) AS l WHERE %s = LOWER($%d) OR LOWER(TRIM(l)) = LOWER($%d)))", baseCodeExpr, argCount, argCount))
			args = append(args, langNormalized)
		}
		if len(languageConditions) > 0 {
			query += " AND (" + strings.Join(languageConditions, " OR ") + ")"
		}
	}

	if filter.MinRating != nil {
		argCount++
		// Only include items with non-NULL ratings that meet the minimum threshold
		// Items with NULL ratings are excluded when a rating filter is applied
		query += fmt.Sprintf(" AND rating IS NOT NULL AND rating >= $%d", argCount)
		args = append(args, *filter.MinRating)
	}

	if filter.MaxRating != nil {
		argCount++
		// Only include items with non-NULL ratings that meet the maximum threshold
		// Items with NULL ratings are excluded when a rating filter is applied
		query += fmt.Sprintf(" AND rating IS NOT NULL AND rating <= $%d", argCount)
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

	// Apply sorting if specified
	if filter.SortBy != nil && *filter.SortBy != "" {
		sortField := *filter.SortBy
		// Validate sort field to prevent SQL injection
		validSortFields := map[string]string{
			"created_at": "created_at",
			"updated_at": "updated_at",
			"rating":     "rating",
			"year":       "year",
			"title":      "title",
		}
		if dbField, ok := validSortFields[sortField]; ok {
			sortOrder := "DESC"
			if filter.SortOrder != nil && *filter.SortOrder == "asc" {
				sortOrder = "ASC"
			}
			// For rating, year, and other nullable fields, put NULLs last
			if dbField == "rating" || dbField == "year" {
				query += fmt.Sprintf(" ORDER BY %s %s NULLS LAST", dbField, sortOrder)
			} else {
				query += fmt.Sprintf(" ORDER BY %s %s", dbField, sortOrder)
			}
		} else {
			// Default to created_at DESC if invalid sort field
			query += " ORDER BY created_at DESC"
		}
	} else {
		// Default sorting: newest first (created_at DESC)
		query += " ORDER BY created_at DESC"
	}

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
	var itemsToUpdate []PrecachedContentItem // Items with changed cache status
	var totalCount int

	for rows.Next() {
		var item PrecachedContentItem
		var genresJSON, languagesJSON []byte
		var tmdbDetailsBytes []byte // Scan as []byte to handle NULL

		err := rows.Scan(
			&item.ID, &item.ContentType, &item.Category, &item.IMDBID, &item.TMDBID,
			&item.TraktID, &item.TVDBID, &item.Title, &item.Year, &genresJSON,
			&languagesJSON, &item.Rating, &item.Runtime, &item.Overview,
			&item.PosterURL, &item.FanartURL, &item.Certification, &item.Network,
			&item.Status, &item.FirstAired, &item.Released, &item.Source,
			&item.HasCache, &item.CacheStatus, &tmdbDetailsBytes, &item.TMDBDetailsUpdatedAt,
			&item.CreatedAt, &item.UpdatedAt, &totalCount,
		)
		if err != nil {
			return nil, 0, fmt.Errorf("failed to scan row: %w", err)
		}

		// Convert tmdb_details bytes to json.RawMessage (handles NULL)
		if len(tmdbDetailsBytes) > 0 {
			item.TMDBDetails = json.RawMessage(tmdbDetailsBytes)
		}

		// Unmarshal JSONB arrays to string slices
		if len(genresJSON) > 0 {
			if err := json.Unmarshal(genresJSON, &item.Genres); err != nil {
				log.Warnf("Failed to unmarshal genres for item %d: %v", item.ID, err)
				item.Genres = pq.StringArray{}
			}
		}
		if len(languagesJSON) > 0 {
			if err := json.Unmarshal(languagesJSON, &item.Languages); err != nil {
				log.Warnf("Failed to unmarshal languages for item %d: %v", item.ID, err)
				item.Languages = pq.StringArray{}
			}
		}

		// Store original cache status from database before checking
		originalHasCache := item.HasCache

		// Check cache status in real-time if IMDB ID is available
		// This ensures cache status is always up-to-date when querying with filters
		if item.IMDBID != nil && *item.IMDBID != "" {
			// Normalize IMDB ID to ensure consistent format (tt + digits)
			normalizedIMDBID := pcm.db.normalizeIMDBID(*item.IMDBID)
			if normalizedIMDBID != "" {
				cacheKey := ""
				if item.ContentType == "series" {
					cacheKey = fmt.Sprintf("series_%s", normalizedIMDBID)
				} else {
					cacheKey = fmt.Sprintf("movie_%s", normalizedIMDBID)
				}
				item.HasCache = pcm.HasTorrentResults(cacheKey)
			} else {
				// Invalid IMDB ID, set has_cache to false
				item.HasCache = false
			}
		}

		// Track items that need database update (cache status changed)
		if item.HasCache != originalHasCache {
			itemsToUpdate = append(itemsToUpdate, item)
		}

		items = append(items, item)
	}

	if err = rows.Err(); err != nil {
		return nil, 0, fmt.Errorf("error iterating rows: %w", err)
	}

	// Asynchronously update database for items with changed cache status
	if len(itemsToUpdate) > 0 {
		go pcm.updateCacheStatusAsync(itemsToUpdate)
	}

	return items, totalCount, nil
}

// updateCacheStatusAsync asynchronously updates cache status for items in the database
func (pcm *PrecachedContentManager) updateCacheStatusAsync(items []PrecachedContentItem) {
	if len(items) == 0 {
		return
	}

	// Process in batches to avoid overwhelming the database
	batchSize := 50
	batches := (len(items) + batchSize - 1) / batchSize

	for i := 0; i < batches; i++ {
		start := i * batchSize
		end := start + batchSize
		if end > len(items) {
			end = len(items)
		}

		batch := items[start:end]
		for _, item := range batch {
			// Update only has_cache field for this item
			updateQuery := `UPDATE precached_content 
			                SET has_cache = $1, updated_at = CURRENT_TIMESTAMP
			                WHERE id = $2`
			_, err := pcm.db.Exec(updateQuery, item.HasCache, item.ID)
			if err != nil {
				log.Debugf("Failed to update cache status for item %d: %v", item.ID, err)
			}
		}
	}

	log.Debugf("Updated cache status for %d precached content items", len(items))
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
			"count":      count,
			"avg_rating": avgRating,
			"year_range": fmt.Sprintf("%v-%v", minYear, maxYear),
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

	// Sanitize array items to remove any problematic characters
	sanitized := make([]string, len(arr))
	for i, s := range arr {
		// Remove any null bytes or other problematic characters
		sanitized[i] = strings.Map(func(r rune) rune {
			if r == 0 || r == '\x00' {
				return -1 // Remove null bytes
			}
			return r
		}, s)
	}

	return json.Marshal(sanitized)
}

// normalizeGenreNameForDB normalizes genre names for database comparison
// Handles variations like "science-fiction" vs "science fiction" vs "sci-fi"
func normalizeGenreNameForDB(genre string) string {
	genre = strings.ToLower(strings.TrimSpace(genre))
	// Replace hyphens with spaces for consistent comparison
	genre = strings.ReplaceAll(genre, "-", " ")
	// Normalize multiple spaces to single space
	genre = strings.Join(strings.Fields(genre), " ")

	// Handle common genre variations
	genreMap := map[string]string{
		"sci fi":     "science fiction",
		"scifi":      "science fiction",
		"sci-fi":     "science fiction",
		"science fi": "science fiction",
	}
	if normalized, ok := genreMap[genre]; ok {
		return normalized
	}
	return genre
}

// yearRange represents a year range for filtering
type yearRange struct {
	min, max int
}

// parseYearRange parses year range strings like "2020-2023", "2020-", or "2020"
func parseYearRange(years string) yearRange {
	if years == "" {
		return yearRange{}
	}

	years = strings.TrimSpace(years)

	// Check if it's a range (contains a dash)
	if strings.Contains(years, "-") {
		parts := strings.Split(years, "-")
		if len(parts) == 2 {
			startYearStr := strings.TrimSpace(parts[0])
			endYearStr := strings.TrimSpace(parts[1])

			if startYear, err := strconv.Atoi(startYearStr); err == nil && startYear > 0 {
				if endYearStr == "" {
					// Open-ended range: "2020-"
					return yearRange{min: startYear, max: 0}
				} else if endYear, err := strconv.Atoi(endYearStr); err == nil && endYear > 0 {
					// Closed range: "2020-2023"
					return yearRange{min: startYear, max: endYear}
				}
			}
		}
	}

	// Single year
	if year, err := strconv.Atoi(years); err == nil && year > 0 {
		return yearRange{min: year, max: year}
	}

	return yearRange{}
}

// normalizeLanguageCode normalizes language codes for database comparison
// Handles variations like "en-US" -> "en", "English" -> "en", etc.
func normalizeLanguageCode(lang string) string {
	lang = strings.ToLower(strings.TrimSpace(lang))
	if lang == "" {
		return lang
	}

	// Map common language names to ISO 639-1 codes
	languageNameMap := map[string]string{
		"english":    "en",
		"spanish":    "es",
		"french":     "fr",
		"german":     "de",
		"italian":    "it",
		"portuguese": "pt",
		"russian":    "ru",
		"japanese":   "ja",
		"korean":     "ko",
		"chinese":    "zh",
		"hindi":      "hi",
		"arabic":     "ar",
		"dutch":      "nl",
		"polish":     "pl",
		"turkish":    "tr",
		"swedish":    "sv",
		"norwegian":  "no",
		"danish":     "da",
		"finnish":    "fi",
		"greek":      "el",
		"czech":      "cs",
		"hungarian":  "hu",
		"romanian":   "ro",
		"thai":       "th",
		"vietnamese": "vi",
		"indonesian": "id",
		"malay":      "ms",
		"hebrew":     "he",
		"ukrainian":  "uk",
	}

	// Check if it's a language name
	if code, ok := languageNameMap[lang]; ok {
		return code
	}

	// Extract base language code from locale codes (e.g., "en-US" -> "en", "en_GB" -> "en")
	// Handle both hyphen and underscore separators
	if idx := strings.IndexAny(lang, "-_"); idx > 0 {
		return lang[:idx]
	}

	return lang
}
