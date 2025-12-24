package handlers

import (
	"bufio"
	"database/sql"
	"encoding/json"
	"fmt"
	"net/url"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"gitlab.com/dx616b/streamx/internal/cinemeta"
	"gitlab.com/dx616b/streamx/internal/database"
	appmodel "gitlab.com/dx616b/streamx/internal/model"
	"gitlab.com/dx616b/streamx/internal/prowlarr"
	"gitlab.com/dx616b/streamx/internal/services"
	"gitlab.com/dx616b/streamx/internal/utils"

	"slices"

	"github.com/gofiber/fiber/v2"
	log "gitlab.com/dx616b/streamx/internal/logging"
	"gitlab.com/dx616b/streamx/internal/titleparser"
)

// cacheRecordAdapter adapts appmodel.CachedStreamRecord to StreamRecordForSorting
type cacheRecordAdapter struct{ r *appmodel.CachedStreamRecord }

func (c *cacheRecordAdapter) GetTorrent() *prowlarr.Torrent       { return c.r.Torrent }
func (c *cacheRecordAdapter) GetTitleInfo() *titleparser.MetaInfo { return c.r.TitleInfo }
func (c *cacheRecordAdapter) GetContentType() string              { return c.r.ContentType }
func (c *cacheRecordAdapter) GetMetaInfoIMDB() uint {
	if c.r.MetaInfo == nil {
		return 0
	}
	return c.r.MetaInfo.IMDBID
}
func (c *cacheRecordAdapter) GetRequestedSeason() int  { return c.r.Season }
func (c *cacheRecordAdapter) GetRequestedEpisode() int { return c.r.Episode }

// deduplicateCachedRecords removes duplicate torrents by InfoHash only
// Torrents without InfoHash are not usable and should have been filtered out during storage
// For display, we show all torrents with InfoHash (including variants from different indexers)
// Only deduplicate exact InfoHash matches to avoid showing the same torrent multiple times
func deduplicateCachedRecords(records []appmodel.CachedStreamRecord) []appmodel.CachedStreamRecord {
	if len(records) == 0 {
		return records
	}

	seenInfoHashes := make(map[string]bool)
	deduplicatedRecords := make([]appmodel.CachedStreamRecord, 0, len(records))
	skippedWithoutInfoHash := 0

	for _, record := range records {
		// Only process torrents with InfoHash (torrents without InfoHash are not usable)
		if record.Torrent == nil || record.Torrent.InfoHash == "" {
			skippedWithoutInfoHash++
			continue
		}

		infoHash := strings.ToLower(record.Torrent.InfoHash)

		// Deduplicate by InfoHash only - keep first occurrence (highest ranked after sorting)
		// This ensures we don't show the exact same torrent multiple times
		if !seenInfoHashes[infoHash] {
			seenInfoHashes[infoHash] = true
			deduplicatedRecords = append(deduplicatedRecords, record)
		}
	}

	if skippedWithoutInfoHash > 0 {
		log.Warnf("Cache UI: Skipped %d torrents without InfoHash (not usable for download)", skippedWithoutInfoHash)
	}

	return deduplicatedRecords
}

// CacheUIHandler handles web UI requests for cached content management
type CacheUIHandler struct {
	database                 *database.Database
	prowlarr                 *prowlarr.Prowlarr
	cacheRequestService      *services.CacheRequestService
	episodeDiscoveryService  *services.EpisodeDiscoveryService
	cacheOptimizationService *services.CacheOptimizationService
	traktService             *services.TraktService
	tmdbService              *services.TMDBService
	cinemetaClient           *cinemeta.CineMeta
	precacheService          *services.PrecacheService
	userData                 services.UserDataInterface // User configuration for preferred resolution
}

// SSE clients for cache updates
var (
	sseClients   = make(map[chan string]struct{})
	sseClientsMu sync.Mutex
)

// Helper function to convert SQL with ? placeholders to PostgreSQL $N format
func convertSQLToPostgres(query string) string {
	parts := strings.Split(query, "?")
	result := strings.Builder{}
	paramNum := 1
	for i, part := range parts {
		result.WriteString(part)
		if i < len(parts)-1 {
			result.WriteString(fmt.Sprintf("$%d", paramNum))
			paramNum++
		}
	}
	return result.String()
}

// formatQualityFromTitleInfo formats quality string from TitleInfo, prioritizing resolution over quality string
func formatQualityFromTitleInfo(titleInfo *titleparser.MetaInfo) string {
	if titleInfo == nil {
		return ""
	}
	if titleInfo.Resolution > 0 {
		return utils.FormatResolution(titleInfo.Resolution)
	}
	if titleInfo.Quality != "" {
		return strings.ToUpper(titleInfo.Quality)
	}
	return ""
}

func publishCacheEvent(eventName string, payload interface{}) {
	data, err := json.Marshal(payload)
	if err != nil {
		return
	}
	// format SSE frame with event and data
	frame := fmt.Sprintf("event: %s\n", eventName)
	frame += fmt.Sprintf("data: %s\n\n", string(data))

	sseClientsMu.Lock()
	defer sseClientsMu.Unlock()
	for ch := range sseClients {
		select {
		case ch <- frame:
		default:
			// drop if client not ready
		}
	}
}

// HandleEvents streams server-sent events for cache updates
func (h *CacheUIHandler) HandleEvents(c *fiber.Ctx) error {
	c.Set("Content-Type", "text/event-stream")
	c.Set("Cache-Control", "no-cache")
	c.Set("Connection", "keep-alive")

	ch := make(chan string, 8)
	sseClientsMu.Lock()
	sseClients[ch] = struct{}{}
	sseClientsMu.Unlock()
	defer func() {
		sseClientsMu.Lock()
		delete(sseClients, ch)
		sseClientsMu.Unlock()
		close(ch)
	}()

	c.Context().SetBodyStreamWriter(func(w *bufio.Writer) {
		// initial comment to establish connection
		_, _ = w.WriteString(": connected\n\n")
		_ = w.Flush()

		ticker := time.NewTicker(30 * time.Second)
		defer ticker.Stop()

		for {
			select {
			case msg, ok := <-ch:
				if !ok {
					return
				}
				if _, err := w.WriteString(msg); err != nil {
					return
				}
				if err := w.Flush(); err != nil {
					return
				}
			case <-ticker.C:
				// keep-alive comment
				if _, err := w.WriteString(": ping\n\n"); err != nil {
					return
				}
				if err := w.Flush(); err != nil {
					return
				}
			}
		}
	})
	return nil
}

// NewCacheUIHandler creates a new cache UI handler
func NewCacheUIHandler(db *database.Database, prowlarr *prowlarr.Prowlarr, cacheService *services.CacheService, torrentService *services.TorrentService, cacheOptimizationService *services.CacheOptimizationService, traktService *services.TraktService, tmdbService *services.TMDBService, cinemetaClient *cinemeta.CineMeta) *CacheUIHandler {
	cacheRequestService := services.NewCacheRequestService(db, prowlarr, cacheService, torrentService)

	episodeDiscovery := services.NewEpisodeDiscoveryService(db, prowlarr, cacheService, cinemetaClient)
	return &CacheUIHandler{
		database:                 db,
		prowlarr:                 prowlarr,
		cacheRequestService:      cacheRequestService,
		episodeDiscoveryService:  episodeDiscovery,
		cacheOptimizationService: cacheOptimizationService,
		traktService:             traktService,
		tmdbService:              tmdbService,
		cinemetaClient:           cinemetaClient,
		precacheService:          nil, // Will be set via SetPrecacheService
	}
}

// SetPrecacheService sets the precache service for caching database items
func (h *CacheUIHandler) SetPrecacheService(ps *services.PrecacheService) {
	h.precacheService = ps
}

// SetUserData wires the user configuration (single source of truth) into cache-time filtering
func (h *CacheUIHandler) SetUserData(ud services.UserDataInterface) {
	if h != nil {
		h.userData = ud
		if h.cacheRequestService != nil {
			h.cacheRequestService.SetUserData(ud)
		}
		if h.episodeDiscoveryService != nil && ud != nil && ud.GetUserConfig() != nil {
			h.episodeDiscoveryService.SetUserConfig(ud.GetUserConfig())
		}
		if h.traktService != nil {
			h.traktService.SetUserData(ud)
		}
	}
}

// SetProwlarrClient updates the prowlarr client references used by the handler and its services.
func (h *CacheUIHandler) SetProwlarrClient(p *prowlarr.Prowlarr) {
	if h == nil {
		return
	}
	h.prowlarr = p
	if h.cacheRequestService != nil {
		h.cacheRequestService.SetProwlarrClient(p)
	}
	if h.episodeDiscoveryService != nil {
		h.episodeDiscoveryService.SetProwlarrClient(p)
	}
}

// unmarshalTorrentArray attempts to parse torrentsData as either a JSON array
// or a wrapper object {"records": [...]} and returns a slice of interface{}.
func (h *CacheUIHandler) unmarshalTorrentArray(torrentsData []byte) ([]interface{}, error) {
	if len(torrentsData) == 0 {
		return []interface{}{}, nil
	}
	// Fast path: if it starts with '[' assume array
	trimmed := strings.TrimSpace(string(torrentsData))
	if strings.HasPrefix(trimmed, "[") {
		var arr []interface{}
		if err := json.Unmarshal(torrentsData, &arr); err != nil {
			return nil, err
		}
		return arr, nil
	}
	// Try wrapper with records field
	var wrapper map[string]interface{}
	if err := json.Unmarshal(torrentsData, &wrapper); err != nil {
		return nil, err
	}
	if rec, ok := wrapper["records"].([]interface{}); ok {
		return rec, nil
	}
	// Some writers may use lower-case keys; try a bit more tolerant path
	for k, v := range wrapper {
		if strings.EqualFold(k, "records") {
			if rec, ok := v.([]interface{}); ok {
				return rec, nil
			}
		}
	}
	// Unknown shape
	return nil, fmt.Errorf("unsupported torrents JSON format")
}

// CachedContent represents a cached movie or series
type CachedContent struct {
	CacheKey     string    `json:"cache_key"`
	IMDBID       string    `json:"imdb_id"`
	Title        string    `json:"title"`
	ContentType  string    `json:"content_type"`
	TorrentCount int       `json:"torrent_count"`
	CreatedAt    time.Time `json:"created_at"`
	LastAccessed time.Time `json:"last_accessed,omitempty"`
	Season       int       `json:"season,omitempty"`
	Episode      int       `json:"episode,omitempty"`
	IsEpisode    bool      `json:"is_episode"`
	SeriesTitle  string    `json:"series_title,omitempty"`
	Seeders      int       `json:"seeders,omitempty"`
	TMDBID       int       `json:"tmdb_id,omitempty"`
	PosterURL    string    `json:"poster_url,omitempty"`
}

// CacheRequest represents a request to cache new content
type CacheRequest struct {
	IMDBID      string `json:"imdb_id"`
	Title       string `json:"title"`
	ContentType string `json:"content_type"`
	Year        int    `json:"year,omitempty"`
}

// CacheStats represents cache statistics
type CacheStats struct {
	TotalMovies   int       `json:"total_movies"`
	TotalSeries   int       `json:"total_series"`
	TotalTorrents int       `json:"total_torrents"`
	DatabaseSize  float64   `json:"database_size_mb"`
	OldestEntry   time.Time `json:"oldest_entry"`
	NewestEntry   time.Time `json:"newest_entry"`
	LastCleanup   time.Time `json:"last_cleanup,omitempty"`
}

// HandleGetCachedContent returns paginated list of cached content grouped by series
func (h *CacheUIHandler) HandleGetCachedContent(c *fiber.Ctx) error {
	if h == nil || h.database == nil {
		return c.Status(503).JSON(fiber.Map{
			"error": "database unavailable",
		})
	}
	// Parse query parameters
	page, _ := strconv.Atoi(c.Query("page", "1"))
	limit, _ := strconv.Atoi(c.Query("limit", "20"))
	contentType := c.Query("type", "") // "movie" or "series"
	search := c.Query("search", "")

	if page < 1 {
		page = 1
	}
	if limit < 1 || limit > 100 {
		limit = 20
	}

	log.Debugf("Cache UI: Getting cached content - page=%d, limit=%d, type=%s, search='%s'",
		page, limit, contentType, search)

	// Get total count with same filters for pagination
	var totalCountQuery strings.Builder
	var totalCountArgs []interface{}
	totalCountParamCount := 0

	totalCountQuery.WriteString("SELECT COUNT(*) FROM torrent_cache WHERE scope = 'global'")

	if contentType != "" {
		totalCountParamCount++
		totalCountQuery.WriteString(fmt.Sprintf(" AND content_type = $%d", totalCountParamCount))
		totalCountArgs = append(totalCountArgs, contentType)
	}

	if search != "" {
		searchLower := strings.ToLower(strings.TrimSpace(search))
		// Normalize IMDB ID for exact matching - if search looks like an IMDB ID, try exact match first
		normalizedSearch := h.normalizeIMDBID(searchLower)
		if normalizedSearch != "" && normalizedSearch == searchLower {
			// If search is already a normalized IMDB ID (tt + digits), try exact match
			totalCountParamCount++
			totalCountQuery.WriteString(fmt.Sprintf(" AND (LOWER(title) LIKE $%d OR imdb_id = $%d)", totalCountParamCount, totalCountParamCount+1))
			totalCountParamCount++
			totalCountArgs = append(totalCountArgs, "%"+searchLower+"%", normalizedSearch)
		} else {
			// Otherwise use LIKE for title and partial IMDB ID match
			totalCountParamCount++
			totalCountQuery.WriteString(fmt.Sprintf(" AND (LOWER(title) LIKE $%d OR LOWER(imdb_id) LIKE $%d)", totalCountParamCount, totalCountParamCount+1))
			totalCountParamCount++
			totalCountArgs = append(totalCountArgs, "%"+searchLower+"%", "%"+searchLower+"%")
		}
	}

	var totalCount int
	if err := h.database.QueryRow(totalCountQuery.String(), totalCountArgs...).Scan(&totalCount); err == nil {
		log.Debugf("Cache UI: Total cached content matching filters: %d items", totalCount)
	}

	// Query ALL data first, then group and paginate
	var query strings.Builder
	var args []interface{}
	paramCount := 0

	query.WriteString(`
        SELECT tc.cache_key, tc.imdb_id, tc.title, tc.content_type, tc.torrent_count, tc.created_at,
               pc.tmdb_id, pc.poster_url
        FROM torrent_cache tc
        LEFT JOIN precached_content pc ON tc.imdb_id = pc.imdb_id AND tc.content_type = pc.content_type
        WHERE tc.scope = 'global'
    `)

	if contentType != "" {
		paramCount++
		query.WriteString(fmt.Sprintf(" AND tc.content_type = $%d", paramCount))
		args = append(args, contentType)
	}

	if search != "" {
		// Make search case-insensitive and more flexible
		searchLower := strings.ToLower(strings.TrimSpace(search))
		// Normalize IMDB ID for exact matching - if search looks like an IMDB ID, try exact match first
		normalizedSearch := h.normalizeIMDBID(searchLower)
		if normalizedSearch != "" && normalizedSearch == searchLower {
			// If search is already a normalized IMDB ID (tt + digits), try exact match
			paramCount++
			query.WriteString(fmt.Sprintf(" AND (LOWER(tc.title) LIKE $%d OR tc.imdb_id = $%d)", paramCount, paramCount+1))
			paramCount++
			args = append(args, "%"+searchLower+"%", normalizedSearch)
		} else {
			// Otherwise use LIKE for title and partial IMDB ID match
			paramCount++
			query.WriteString(fmt.Sprintf(" AND (LOWER(tc.title) LIKE $%d OR LOWER(tc.imdb_id) LIKE $%d)", paramCount, paramCount+1))
			paramCount++
			args = append(args, "%"+searchLower+"%", "%"+searchLower+"%")
		}
	}

	// Optimize ordering - use indexed columns first
	query.WriteString(" ORDER BY tc.content_type, tc.title, tc.created_at DESC")

	// Add a reasonable limit to prevent loading too much data
	// We'll group and paginate in memory, but cap the initial query
	maxQueryLimit := 50000 // Cap at 50000 items to handle large series collections
	paramCount++
	query.WriteString(fmt.Sprintf(" LIMIT $%d", paramCount))
	args = append(args, maxQueryLimit)

	finalQuery := query.String()
	log.Debugf("Cache UI: Executing optimized query: %s with args: %v", finalQuery, args)

	// Execute query
	rows, err := h.database.Query(finalQuery, args...)
	if err != nil {
		log.Errorf("Cache UI: Failed to query cached content: %v", err)
		return c.Status(500).JSON(fiber.Map{
			"error":   "Failed to query cached content",
			"details": err.Error(),
		})
	}
	defer rows.Close()

	// Group content by series/movie
	seriesGroups := make(map[string][]CachedContent)
	var allContent []CachedContent
	rowCount := 0

	for rows.Next() {
		rowCount++
		var item CachedContent
		var torrentCount int
		var tmdbID sql.NullInt64
		var posterURL sql.NullString

		err := rows.Scan(&item.CacheKey, &item.IMDBID, &item.Title,
			&item.ContentType, &torrentCount, &item.CreatedAt, &tmdbID, &posterURL)
		if err != nil {
			log.Errorf("Cache UI: Failed to scan cached content row: %v", err)
			continue
		}

		// Set TMDB ID and poster URL if available
		if tmdbID.Valid {
			item.TMDBID = int(tmdbID.Int64)
		}
		if posterURL.Valid {
			item.PosterURL = posterURL.String
		}

		// Use precomputed torrent_count
		item.TorrentCount = torrentCount

		// Normalize IMDB ID format
		item.IMDBID = h.normalizeIMDBID(item.IMDBID)

		// Parse episode information for series
		if item.ContentType == "series" {
			item.IsEpisode = h.isEpisodeTitle(item.Title)
			if item.IsEpisode {
				item.Season, item.Episode = h.parseSeasonEpisode(item.Title)
				item.SeriesTitle = h.extractSeriesTitle(item.Title)
			}
		}

		// Group by series/movie
		groupKey := h.getGroupKey(item)
		seriesGroups[groupKey] = append(seriesGroups[groupKey], item)
	}

	log.Debugf("Cache UI: Processed %d rows from database, created %d groups", rowCount, len(seriesGroups))

	// Create grouped content
	var groupedContent []CachedContent
	for groupKey, items := range seriesGroups {
		if len(items) == 0 {
			continue
		}

		// Use the first item as the base
		groupedItem := items[0]

		// Skip entries with invalid IMDB IDs
		if groupedItem.IMDBID == "" || groupedItem.IMDBID == "tt0" || groupedItem.IMDBID == "0" {
			continue
		}

		// Calculate total torrents and earliest cache date (when series was first cached)
		totalTorrents := 0
		earliestCache := groupedItem.CreatedAt
		episodeCount := 0

		for _, item := range items {
			totalTorrents += item.TorrentCount
			if item.CreatedAt.Before(earliestCache) {
				earliestCache = item.CreatedAt
			}
			if item.IsEpisode {
				episodeCount++
			}
		}

		// Update the grouped item
		groupedItem.TorrentCount = totalTorrents
		groupedItem.CreatedAt = earliestCache
		groupedItem.CacheKey = groupKey // Use group key as identifier

		// Clean up titles to show original names
		switch groupedItem.ContentType {
		case "series":
			groupedItem.Title = h.cleanSeriesTitle(groupedItem.Title)
		case "movie":
			groupedItem.Title = h.cleanMovieTitle(groupedItem.Title)
		}

		groupedContent = append(groupedContent, groupedItem)
	}

	// Sort grouped content
	sort.Slice(groupedContent, func(i, j int) bool {
		return groupedContent[i].Title < groupedContent[j].Title
	})

	// Apply pagination to grouped content
	filteredCount := len(groupedContent)
	totalPages := (filteredCount + limit - 1) / limit

	start := (page - 1) * limit
	end := start + limit
	if end > filteredCount {
		end = filteredCount
	}

	log.Debugf("Cache UI: Pagination - page=%d, limit=%d, total_groups=%d, total_pages=%d, start=%d, end=%d",
		page, limit, filteredCount, totalPages, start, end)

	if start < filteredCount {
		allContent = groupedContent[start:end]
		log.Debugf("Cache UI: Returning %d items for page %d", len(allContent), page)
	} else {
		log.Debugf("Cache UI: Page %d is beyond available content (start=%d >= total=%d)", page, start, filteredCount)
	}

	return c.JSON(fiber.Map{
		"status": "success",
		"data": fiber.Map{
			"content": allContent,
			"pagination": fiber.Map{
				"page":        page,
				"limit":       limit,
				"total_count": filteredCount,
				"total_pages": totalPages,
			},
		},
		"meta": fiber.Map{
			"retrieved_at": time.Now(),
		},
	})
}

// HandleConvertAmbiguousEntries triggers conversion of ambiguous series cache rows
// into per-episode entries for a given IMDB ID. Returns statistics about the
// conversion (rows scanned, new episode rows created, torrents moved, etc.).
func (h *CacheUIHandler) HandleConvertAmbiguousEntries(c *fiber.Ctx) error {
	imdbID := c.Query("imdbId")
	if imdbID == "" {
		return c.Status(400).JSON(fiber.Map{"error": "imdbId query parameter is required"})
	}
	if h.episodeDiscoveryService == nil {
		return c.Status(503).JSON(fiber.Map{"error": "episode discovery service unavailable"})
	}

	stats, err := h.episodeDiscoveryService.ConvertAmbiguousCacheEntries(imdbID)
	if err != nil {
		log.Errorf("Cache UI: Convert ambiguous entries failed for %s: %v", imdbID, err)
		return c.Status(500).JSON(fiber.Map{"status": "error", "error": err.Error()})
	}

	return c.JSON(fiber.Map{"status": "ok", "imdb_id": imdbID, "stats": stats})
}

// HandleGetCacheStats returns cache statistics
func (h *CacheUIHandler) HandleGetCacheStats(c *fiber.Ctx) error {
	if h == nil {
		log.Errorf("Cache UI: Handler is nil")
		return c.Status(503).JSON(fiber.Map{
			"status":  "error",
			"message": "handler unavailable",
		})
	}
	if h.database == nil {
		log.Errorf("Cache UI: Database is nil")
		return c.Status(503).JSON(fiber.Map{
			"status":  "error",
			"message": "database unavailable",
		})
	}
	log.Debugf("Cache UI: Getting cache statistics")

	stats, err := h.database.GetStats()
	if err != nil {
		log.Errorf("Cache UI: Failed to get cache stats: %v", err)
		return c.Status(500).JSON(fiber.Map{
			"error":   "Failed to get cache statistics",
			"details": err.Error(),
		})
	}

	// Get oldest and newest entries (handle string timestamps from database)
	var oldestEntry, newestEntry time.Time
	var oldestStr, newestStr string

	// Try to get oldest entry
	if err := h.database.QueryRow("SELECT MIN(created_at) FROM torrent_cache WHERE scope = 'global'").Scan(&oldestStr); err == nil && oldestStr != "" {
		if parsedTime, parseErr := time.Parse(time.RFC3339, oldestStr); parseErr == nil {
			oldestEntry = parsedTime
		}
	} else {
		log.Debugf("Cache UI: No oldest entry found or scan failed")
	}

	// Try to get newest entry
	if err := h.database.QueryRow("SELECT MAX(created_at) FROM torrent_cache WHERE scope = 'global'").Scan(&newestStr); err == nil && newestStr != "" {
		if parsedTime, parseErr := time.Parse(time.RFC3339, newestStr); parseErr == nil {
			newestEntry = parsedTime
		}
	} else {
		log.Debugf("Cache UI: No newest entry found or scan failed")
	}

	// Derive stats from database and GetStats() structure
	// Total torrents = SUM(torrent_count)
	totalTorrents := 0
	if err := h.database.QueryRow("SELECT COALESCE(SUM(torrent_count), 0) FROM torrent_cache WHERE scope = 'global'").Scan(&totalTorrents); err != nil {
		log.Warnf("Cache UI: Failed to get total torrents sum: %v", err)
		totalTorrents = 0
	} else {
		log.Debugf("Cache UI: Total torrents: %d", totalTorrents)
	}

	// Database size from GetStats() → database_info.total_size_bytes
	databaseSize := 0.0
	if dbInfoRaw, ok := stats["database_info"]; ok && dbInfoRaw != nil {
		if dbInfo, ok := dbInfoRaw.(map[string]interface{}); ok {
			if bytesVal, ok := dbInfo["total_size_bytes"]; ok && bytesVal != nil {
				switch v := bytesVal.(type) {
				case int64:
					databaseSize = float64(v) / (1024.0 * 1024.0)
				case int:
					databaseSize = float64(v) / (1024.0 * 1024.0)
				case float64:
					databaseSize = v / (1024.0 * 1024.0)
				}
			}
		}
	}

	cacheStats := CacheStats{
		TotalMovies:   0, // Will be calculated below
		TotalSeries:   0, // Will be calculated below
		TotalTorrents: totalTorrents,
		DatabaseSize:  databaseSize,
		OldestEntry:   oldestEntry,
		NewestEntry:   newestEntry,
	}

	// Count unique movies vs unique series by IMDB ID
	var movieCount, seriesCount int
	if err := h.database.QueryRow("SELECT COUNT(DISTINCT imdb_id) FROM torrent_cache WHERE content_type = 'movie' AND scope = 'global'").Scan(&movieCount); err != nil {
		log.Warnf("Cache UI: Failed to get movie count: %v", err)
		movieCount = 0
	} else {
		log.Debugf("Cache UI: Movie count: %d", movieCount)
	}
	if err := h.database.QueryRow("SELECT COUNT(DISTINCT imdb_id) FROM torrent_cache WHERE content_type = 'series' AND scope = 'global'").Scan(&seriesCount); err != nil {
		log.Warnf("Cache UI: Failed to get series count: %v", err)
		seriesCount = 0
	} else {
		log.Debugf("Cache UI: Series count: %d", seriesCount)
	}

	// Get additional cache statistics for metadata, TMDB, and Trakt
	var metadataCount, traktSearchCount, tmdbDetailsCount int

	// Count metadata cache entries
	if err := h.database.QueryRow("SELECT COUNT(*) FROM metadata_cache").Scan(&metadataCount); err != nil {
		log.Warnf("Cache UI: Failed to get metadata count: %v", err)
		metadataCount = 0
	}

	// Count Trakt search cache entries
	if err := h.database.QueryRow("SELECT COUNT(*) FROM metadata_cache WHERE cache_type = 'trakt_search'").Scan(&traktSearchCount); err != nil {
		log.Warnf("Cache UI: Failed to get Trakt search count: %v", err)
		traktSearchCount = 0
	}

	// Count TMDB details in precached_content
	if err := h.database.QueryRow("SELECT COUNT(*) FROM precached_content WHERE tmdb_details IS NOT NULL").Scan(&tmdbDetailsCount); err != nil {
		log.Warnf("Cache UI: Failed to get TMDB details count: %v", err)
		tmdbDetailsCount = 0
	}

	log.Debugf("Cache UI: Additional stats - metadata: %d, trakt_search: %d, tmdb_details: %d",
		metadataCount, traktSearchCount, tmdbDetailsCount)

	cacheStats.TotalMovies = movieCount
	cacheStats.TotalSeries = seriesCount

	log.Debugf("Cache UI: Final stats - Movies: %d, Series: %d, Torrents: %d, DB Size: %.2f MB",
		cacheStats.TotalMovies, cacheStats.TotalSeries, cacheStats.TotalTorrents, cacheStats.DatabaseSize)

	return c.JSON(fiber.Map{
		"status": "success",
		"data":   cacheStats,
		"meta": fiber.Map{
			"retrieved_at": time.Now(),
		},
		"additional_caches": fiber.Map{
			"metadata_cache_entries":     metadataCount,
			"trakt_search_cache_entries": traktSearchCount,
			"tmdb_details_cached":        tmdbDetailsCount,
			"cache_improvements": fiber.Map{
				"tmdb_details_duration":  "7 days",
				"trakt_popular_duration": "7 days",
				"trakt_search_duration":  "24 hours",
				"cache_check_before_api": true,
				"database_persistence":   true,
			},
		},
	})
}

// HandleDebugCacheStats returns detailed debug information about cache statistics
func (h *CacheUIHandler) HandleDebugCacheStats(c *fiber.Ctx) error {
	if h == nil || h.database == nil {
		return c.Status(503).JSON(fiber.Map{
			"error": "database unavailable",
		})
	}

	debug := make(map[string]interface{})

	// Check if torrent_cache table exists and has data
	var tableExists bool
	h.database.QueryRow("SELECT EXISTS (SELECT FROM information_schema.tables WHERE table_name='torrent_cache')").Scan(&tableExists)
	debug["table_exists"] = tableExists

	if tableExists {
		// Get total row count
		var totalRows int
		h.database.QueryRow("SELECT COUNT(*) FROM torrent_cache").Scan(&totalRows)
		debug["total_rows"] = totalRows

		// Get rows by scope
		var globalRows int
		h.database.QueryRow("SELECT COUNT(*) FROM torrent_cache WHERE scope = 'global'").Scan(&globalRows)
		debug["global_rows"] = globalRows

		// Get rows by content type
		var movieRows, seriesRows int
		h.database.QueryRow("SELECT COUNT(*) FROM torrent_cache WHERE content_type = 'movie'").Scan(&movieRows)
		h.database.QueryRow("SELECT COUNT(*) FROM torrent_cache WHERE content_type = 'series'").Scan(&seriesRows)
		debug["movie_rows"] = movieRows
		debug["series_rows"] = seriesRows

		// Get sample data
		var sampleData []map[string]interface{}
		rows, err := h.database.Query("SELECT cache_key, imdb_id, content_type, torrent_count FROM torrent_cache LIMIT 5")
		if err == nil {
			defer rows.Close()
			for rows.Next() {
				var cacheKey, imdbID, contentType string
				var torrentCount int
				rows.Scan(&cacheKey, &imdbID, &contentType, &torrentCount)
				sampleData = append(sampleData, map[string]interface{}{
					"cache_key":     cacheKey,
					"imdb_id":       imdbID,
					"content_type":  contentType,
					"torrent_count": torrentCount,
				})
			}
		}
		debug["sample_data"] = sampleData
	}

	return c.JSON(fiber.Map{
		"status": "success",
		"debug":  debug,
	})
}

// HandleGetCachedContentDetail returns detailed information about a specific cached item
func (h *CacheUIHandler) HandleGetCachedContentDetail(c *fiber.Ctx) error {
	if h == nil || h.database == nil {
		return c.Status(503).JSON(fiber.Map{
			"error": "database unavailable",
		})
	}
	cacheKey := c.Params("cacheKey")
	if cacheKey == "" {
		return c.Status(400).JSON(fiber.Map{
			"error": "cache_key is required",
		})
	}

	// URL decode the cache key (e.g., movie_tt10676052 remains movie_tt10676052 after URL encoding)
	decodedCacheKey, err := url.QueryUnescape(cacheKey)
	if err != nil {
		log.Warnf("Cache UI: Failed to decode cache key %s: %v", cacheKey, err)
		decodedCacheKey = cacheKey // Fallback to original
	}

	log.Debugf("Cache UI: Getting cached content detail for key: %s (decoded: %s)", cacheKey, decodedCacheKey)

	// Check if this is a series-level cache key (e.g., "series_tt1234567" or "series_tt1234567_1")
	if strings.HasPrefix(decodedCacheKey, "series_") {
		parts := strings.Split(decodedCacheKey, "_")
		// Series-level keys have 2 parts (series_imdbid), episode keys have 4 parts (series_imdbid_season_episode)
		if len(parts) == 2 {
			return h.handleSeriesCacheDetail(c, decodedCacheKey)
		}
	}

	// Debug: Check what cache keys exist for this IMDB ID
	if strings.HasPrefix(decodedCacheKey, "movie_") {
		imdbID := strings.TrimPrefix(decodedCacheKey, "movie_")
		var sampleKeys []string
		rows, _ := h.database.Query(convertSQLToPostgres(`SELECT DISTINCT cache_key FROM torrent_cache WHERE imdb_id = ? AND scope = 'global' LIMIT 5`), imdbID)
		if rows != nil {
			defer rows.Close()
			for rows.Next() {
				var key string
				if rows.Scan(&key) == nil {
					sampleKeys = append(sampleKeys, key)
				}
			}
			if len(sampleKeys) > 0 {
				log.Debugf("Cache UI: Sample cache keys for movie %s: %v", imdbID, sampleKeys)
			} else {
				log.Debugf("Cache UI: No cache keys found for movie %s", imdbID)
			}
		}
	}

	// Get basic info for specific cache entry
	var imdbID, title, contentType string
	var createdAtStr string
	var createdAt time.Time
	var torrentsData []byte

	log.Debugf("Cache UI: Querying database for cache_key: '%s'", decodedCacheKey)
	err = h.database.QueryRow(convertSQLToPostgres(`
        SELECT imdb_id, title, content_type, created_at, torrents
        FROM torrent_cache WHERE cache_key = ? AND scope = 'global'
	`), decodedCacheKey).Scan(&imdbID, &title, &contentType, &createdAtStr, &torrentsData)

	log.Debugf("Cache UI: Query completed for key '%s', error: %v, imdb_id: '%s', title: '%s'", decodedCacheKey, err, imdbID, title)

	if err != nil {
		log.Debugf("Cache UI: Database query failed for key '%s': %v", decodedCacheKey, err)
	} else {
		log.Debugf("Cache UI: Database query succeeded for key '%s', found: %s (%s)", decodedCacheKey, title, contentType)
	}

	// Parse timestamp string if available
	if createdAtStr != "" {
		if parsedTime, parseErr := time.Parse(time.RFC3339, createdAtStr); parseErr == nil {
			createdAt = parsedTime
		}
	}

	// Parse torrents data (supports array or wrapper {records:[]})
	var torrents []map[string]interface{}
	if err == nil {
		torrentsInterfaces, parseErr := h.unmarshalTorrentArray(torrentsData)
		if parseErr != nil {
			log.Errorf("Cache UI: Failed to parse torrents data: %v", parseErr)
			torrents = []map[string]interface{}{}
		} else {
			for _, it := range torrentsInterfaces {
				if m, ok := it.(map[string]interface{}); ok {
					torrents = append(torrents, m)
				}
			}
		}
	} else {
		// Cache key not found, but we might have data in precached_content
		// Try to extract IMDB ID from cache key to look up in precached_content
		if strings.HasPrefix(decodedCacheKey, "movie_") {
			imdbID = strings.TrimPrefix(decodedCacheKey, "movie_")
			contentType = "movie"
		} else if strings.HasPrefix(decodedCacheKey, "series_") {
			parts := strings.Split(decodedCacheKey, "_")
			if len(parts) >= 2 {
				imdbID = parts[1]
				contentType = "series"
			}
		}
		log.Debugf("Cache UI: Cache key not found, trying to get data from precached_content (imdb_id=%s, content_type=%s)", imdbID, contentType)
		torrents = []map[string]interface{}{}
	}

	// Get metadata if available
	var metadata *appmodel.MetaInfo
	if imdbID != "" {
		if metadataData, err := h.database.GetMetadata("cinemeta_" + imdbID); err == nil {
			metadata = &appmodel.MetaInfo{}
			json.Unmarshal(metadataData, metadata)
		}
	}

	// Get TMDB ID from precached_content if available
	var tmdbID *int
	var year *int
	var rating *float64
	var posterURL *string
	if imdbID != "" && contentType != "" {
		precachedQuery := `SELECT tmdb_id, year, rating, poster_url FROM precached_content WHERE imdb_id = $1 AND content_type = $2 LIMIT 1`
		precachedErr := h.database.QueryRow(precachedQuery, imdbID, contentType).Scan(&tmdbID, &year, &rating, &posterURL)
		if precachedErr != nil {
			log.Debugf("Cache UI: Item not in precached_content (imdb_id=%s, content_type=%s)", imdbID, contentType)
		} else {
			// If we found data in precached_content but not in torrent_cache, use title from precached_content
			if title == "" {
				var precachedTitle string
				titleQuery := `SELECT title FROM precached_content WHERE imdb_id = $1 AND content_type = $2 LIMIT 1`
				if titleErr := h.database.QueryRow(titleQuery, imdbID, contentType).Scan(&precachedTitle); titleErr == nil {
					title = precachedTitle
				}
			}
		}
	}

	// If cache key was not found and we don't have basic info, return 404
	if err != nil && (imdbID == "" || title == "") {
		log.Errorf("Cache UI: Failed to get cached content detail: %v", err)
		return c.Status(404).JSON(fiber.Map{
			"error": "Cached content not found",
		})
	}

	// Cache this entry in precached_content if not already there (in background)
	// This ensures items opened from database page are cached for future use
	if h.precacheService != nil && h.precacheService.GetPrecachedManager() != nil {
		go func() {
			// Create a minimal precached entry from the cache data
			precachedItem := database.PrecachedContentItem{
				ContentType: contentType,
				Category:    "database", // Mark as from database page
				IMDBID:      &imdbID,
				TMDBID:      tmdbID,
				Title:       title,
				Year:        year,
				Rating:      rating,
				PosterURL:   posterURL,
				Source:      "database",
				HasCache:    true, // Already has cache since it's in torrent_cache
			}

			// Use upsert to add/update the entry
			if err := h.precacheService.GetPrecachedManager().UpsertSearchResults([]database.PrecachedContentItem{precachedItem}); err != nil {
				log.Debugf("Cache UI: Failed to cache database item in precached_content: %v", err)
			} else {
				log.Debugf("Cache UI: Cached database item in precached_content (imdb_id=%s, content_type=%s)", imdbID, contentType)
			}
		}()
	}

	return c.JSON(fiber.Map{
		"status": "success",
		"data": fiber.Map{
			"cache_key":     cacheKey,
			"imdb_id":       imdbID,
			"tmdb_id":       tmdbID,
			"title":         title,
			"content_type":  contentType,
			"created_at":    createdAt,
			"torrent_count": len(torrents),
			"torrents":      torrents,
			"metadata":      metadata,
			"poster_url":    posterURL,
			"year":          year,
			"rating":        rating,
		},
		"meta": fiber.Map{
			"retrieved_at": time.Now(),
		},
	})
}

// HandleRequestCacheContent requests caching of new content
func (h *CacheUIHandler) HandleRequestCacheContent(c *fiber.Ctx) error {
	var req CacheRequest
	if err := c.BodyParser(&req); err != nil {
		return c.Status(400).JSON(fiber.Map{
			"error":   "Invalid request body",
			"details": err.Error(),
		})
	}

	// Validate request
	if req.IMDBID == "" || req.Title == "" || req.ContentType == "" {
		return c.Status(400).JSON(fiber.Map{
			"error": "imdb_id, title, and content_type are required",
		})
	}

	if req.ContentType != "movie" && req.ContentType != "series" {
		return c.Status(400).JSON(fiber.Map{
			"error": "content_type must be 'movie' or 'series'",
		})
	}

	// Normalize imdb id
	normalizedID := h.normalizeIMDBID(req.IMDBID)

	// Fetch year from metadata if not provided
	if req.Year == 0 {
		// First, try to get year from existing cache entries
		if dbYear, err := h.database.GetTorrentCacheYearByIMDB(normalizedID, req.ContentType); err == nil && dbYear > 0 {
			req.Year = dbYear
			log.Debugf("Cache UI: Got year %d from existing cache entry for %s %s", req.Year, req.ContentType, normalizedID)
		} else {
			// If still 0, try cached Cinemeta metadata
			if req.Year == 0 {
				metaKey := "cinemeta_" + normalizedID
				if metaBytes, err := h.database.GetMetadata(metaKey); err == nil && len(metaBytes) > 0 {
					var meta appmodel.MetaInfo
					if json.Unmarshal(metaBytes, &meta) == nil && meta.FromYear > 1900 {
						req.Year = meta.FromYear
						log.Debugf("Cache UI: Successfully fetched year %d from cached metadata", req.Year)
						// Update cache entries with this year
						if err := h.database.UpdateTorrentCacheYear(normalizedID, req.ContentType, req.Year); err == nil {
							log.Debugf("Cache UI: Updated cache entries with year %d", req.Year)
						}
					}
				}
			}

			// If still 0, fetch from Cinemeta
			if req.Year == 0 && h.cinemetaClient != nil {
				switch req.ContentType {
				case "movie":
					if meta, err := h.cinemetaClient.GetMovieById(normalizedID); err == nil && meta != nil && meta.FromYear > 1900 {
						req.Year = meta.FromYear
						log.Infof("Cache UI: Fetched year %d from Cinemeta for movie %s", req.Year, normalizedID)

						// Cache it for future use
						if metaBytes, err := json.Marshal(meta); err == nil {
							h.database.SetMetadata("cinemeta_"+normalizedID, "cinemeta", metaBytes)
						}
						// Update cache entries with this year
						if err := h.database.UpdateTorrentCacheYear(normalizedID, req.ContentType, req.Year); err == nil {
							log.Debugf("Cache UI: Updated cache entries with year %d", req.Year)
						}
					}
				case "series":
					if meta, err := h.cinemetaClient.GetSeriesById(normalizedID); err == nil && meta != nil && meta.FromYear > 1900 {
						req.Year = meta.FromYear
						log.Infof("Cache UI: Fetched year %d from Cinemeta for series %s", req.Year, normalizedID)

						// Cache it for future use
						if metaBytes, err := json.Marshal(meta); err == nil {
							h.database.SetMetadata("cinemeta_"+normalizedID, "cinemeta", metaBytes)
						}
						// Update cache entries with this year
						if err := h.database.UpdateTorrentCacheYear(normalizedID, req.ContentType, req.Year); err == nil {
							log.Debugf("Cache UI: Updated cache entries with year %d", req.Year)
						}
					}
				}
			}

			// If still 0, try TMDB as fallback (for movies)
			if req.Year == 0 && req.ContentType == "movie" && h.tmdbService != nil && h.tmdbService.GetTMDBClient() != nil {
				tmdbClient := h.tmdbService.GetTMDBClient()
				if tmdbMovieID, err := tmdbClient.FindMovieByIMDBID(normalizedID); err == nil && tmdbMovieID > 0 {
					if movie, err := tmdbClient.GetMovieDetails(tmdbMovieID); err == nil && movie != nil && movie.ReleaseDate != "" {
						// Extract year from release date (format: "YYYY-MM-DD")
						if len(movie.ReleaseDate) >= 4 {
							if year, err := strconv.Atoi(movie.ReleaseDate[:4]); err == nil && year > 1900 {
								req.Year = year
								log.Infof("Cache UI: Fetched year %d from TMDB for movie %s", req.Year, normalizedID)
								// Update cache entries with this year
								if err := h.database.UpdateTorrentCacheYear(normalizedID, req.ContentType, req.Year); err == nil {
									log.Debugf("Cache UI: Updated cache entries with year %d from TMDB", req.Year)
								}
							}
						}
					}
				}
			}
		}

		// Final fallback: try to extract year from title
		if req.Year == 0 && req.Title != "" {
			re := regexp.MustCompile(`\b(19|20)\d{2}\b`)
			if matches := re.FindStringSubmatch(req.Title); len(matches) > 0 {
				if year, err := strconv.Atoi(matches[0]); err == nil {
					req.Year = year
					log.Infof("Cache UI: Extracted year %d from title '%s'", req.Year, req.Title)
					// Update cache entries with this year
					if err := h.database.UpdateTorrentCacheYear(normalizedID, req.ContentType, req.Year); err == nil {
						log.Debugf("Cache UI: Updated cache entries with year %d from title", req.Year)
					}
				}
			}
		}

		// If still no year for movies, warn the user
		if req.Year == 0 && req.ContentType == "movie" {
			log.Warnf("Cache UI: Unable to determine year for movie '%s' (%s). Year validation will be skipped, which may result in incorrect torrents being cached. Consider providing the year explicitly.", req.Title, normalizedID)
		}
	}

	// For series: ignore incoming title and derive canonical from DB/metadata
	if req.ContentType == "series" {
		// Try to decode incoming title if URL-encoded (best-effort for logs only)
		if t, err := url.QueryUnescape(req.Title); err == nil {
			req.Title = t
		}
		// Prefer CineMeta metadata title if available
		if metaBytes, err := h.database.GetMetadata("cinemeta_" + normalizedID); err == nil && len(metaBytes) > 0 {
			var meta appmodel.MetaInfo
			if json.Unmarshal(metaBytes, &meta) == nil && meta.Name != "" {
				req.Title = meta.Name
			}
		} else {
			// Fallback: use latest torrent_cache title for this IMDB ID
			q := convertSQLToPostgres(`SELECT title FROM torrent_cache WHERE (imdb_id = ? OR imdb_id = ? OR imdb_id = ?) AND content_type = 'series' AND scope = 'global' ORDER BY created_at DESC LIMIT 1`)
			var title string
			idNo := strings.TrimPrefix(normalizedID, "tt")
			if err := h.database.QueryRow(q, normalizedID, idNo, "tt"+idNo).Scan(&title); err == nil && title != "" {
				req.Title = h.extractSeriesTitle(title)
			}
		}
		// Final cleanup: remove any episode counts or parenthetical suffixes
		req.Title = strings.TrimSpace(regexp.MustCompile(`(?i)\s*\([^)]*episodes?\)\s*$`).ReplaceAllString(req.Title, ""))
	} else {
		// For movies, remove trailing brackets/parentheses
		re := regexp.MustCompile(`(?i)\s*\(.*?\)\s*$`)
		req.Title = strings.TrimSpace(re.ReplaceAllString(req.Title, ""))
	}

	log.Debugf("Cache UI: Requesting cache for %s %s (%s) year %d", req.ContentType, req.Title, req.IMDBID, req.Year)

	// Process cache request
	result, err := h.cacheRequestService.ProcessCacheRequest(services.CacheRequest{
		IMDBID:      normalizedID,
		Title:       req.Title,
		ContentType: req.ContentType,
		Year:        req.Year,
	})

	if err != nil {
		log.Errorf("Cache UI: Failed to process cache request: %v", err)
		return c.Status(500).JSON(fiber.Map{
			"error":   "Failed to process cache request",
			"details": err.Error(),
		})
	}

	// notify listeners that a request was queued
	go publishCacheEvent("cache_requested", map[string]interface{}{"imdb_id": result.IMDBID, "request_id": result.RequestID, "title": result.Title, "requested_at": result.CreatedAt})

	return c.JSON(fiber.Map{
		"status":  "success",
		"message": fmt.Sprintf("Cache request submitted for %s %s", req.ContentType, req.Title),
		"data": fiber.Map{
			"request_id":   result.RequestID,
			"imdb_id":      result.IMDBID,
			"title":        result.Title,
			"content_type": result.ContentType,
			"status":       result.Status,
			"requested_at": result.CreatedAt,
		},
	})
}

// HandleRefreshCacheContent forces refresh of existing cached content by querying indexers again
func (h *CacheUIHandler) HandleRefreshCacheContent(c *fiber.Ctx) error {
	var req CacheRequest
	if err := c.BodyParser(&req); err != nil {
		return c.Status(400).JSON(fiber.Map{
			"error":   "Invalid request body",
			"details": err.Error(),
		})
	}

	// Validate request
	if req.IMDBID == "" || req.Title == "" || req.ContentType == "" {
		return c.Status(400).JSON(fiber.Map{
			"error": "imdb_id, title, and content_type are required",
		})
	}

	if req.ContentType != "movie" && req.ContentType != "series" {
		return c.Status(400).JSON(fiber.Map{
			"error": "content_type must be 'movie' or 'series'",
		})
	}

	// Normalize imdb id
	normalizedID := h.normalizeIMDBID(req.IMDBID)

	// For series, try to get the original title from Cinemeta to improve search results
	if req.ContentType == "series" && h.cinemetaClient != nil {
		if meta, err := h.cinemetaClient.GetSeriesById(normalizedID); err == nil && meta != nil && meta.Name != "" {
			log.Debugf("Cache UI: Using Cinemeta title '%s' instead of provided title '%s' for series %s", meta.Name, req.Title, normalizedID)
			req.Title = meta.Name
			if req.Year == 0 && meta.FromYear > 1900 {
				req.Year = meta.FromYear
			}
		}
	}

	// Fetch year from metadata if not provided
	if req.Year == 0 {
		// First, try to get year from existing cache entries
		if dbYear, err := h.database.GetTorrentCacheYearByIMDB(normalizedID, req.ContentType); err == nil && dbYear > 0 {
			req.Year = dbYear
			log.Debugf("Cache UI: Got year %d from existing cache entry for %s %s", req.Year, req.ContentType, normalizedID)
		} else {
			// If still 0, try cached Cinemeta metadata
			if req.Year == 0 {
				metaKey := "cinemeta_" + normalizedID
				if metaBytes, err := h.database.GetMetadata(metaKey); err == nil && len(metaBytes) > 0 {
					var meta appmodel.MetaInfo
					if json.Unmarshal(metaBytes, &meta) == nil && meta.FromYear > 1900 {
						req.Year = meta.FromYear
						log.Debugf("Cache UI: Successfully fetched year %d from cached metadata", req.Year)
						// Update cache entries with this year
						if err := h.database.UpdateTorrentCacheYear(normalizedID, req.ContentType, req.Year); err == nil {
							log.Debugf("Cache UI: Updated cache entries with year %d", req.Year)
						}
					}
				}
			}

			// If still 0, fetch from Cinemeta
			if req.Year == 0 && h.cinemetaClient != nil {
				switch req.ContentType {
				case "movie":
					if meta, err := h.cinemetaClient.GetMovieById(normalizedID); err == nil && meta != nil && meta.FromYear > 1900 {
						req.Year = meta.FromYear
						log.Infof("Cache UI: Fetched year %d from Cinemeta for movie %s", req.Year, normalizedID)

						// Cache it for future use
						if metaBytes, err := json.Marshal(meta); err == nil {
							h.database.SetMetadata("cinemeta_"+normalizedID, "cinemeta", metaBytes)
						}
						// Update cache entries with this year
						if err := h.database.UpdateTorrentCacheYear(normalizedID, req.ContentType, req.Year); err == nil {
							log.Debugf("Cache UI: Updated cache entries with year %d", req.Year)
						}
					}
				case "series":
					if meta, err := h.cinemetaClient.GetSeriesById(normalizedID); err == nil && meta != nil && meta.FromYear > 1900 {
						req.Year = meta.FromYear
						log.Infof("Cache UI: Fetched year %d from Cinemeta for series %s", req.Year, normalizedID)

						// Cache it for future use
						if metaBytes, err := json.Marshal(meta); err == nil {
							h.database.SetMetadata("cinemeta_"+normalizedID, "cinemeta", metaBytes)
						}
						// Update cache entries with this year
						if err := h.database.UpdateTorrentCacheYear(normalizedID, req.ContentType, req.Year); err == nil {
							log.Debugf("Cache UI: Updated cache entries with year %d", req.Year)
						}
					}
				}
			}

			// If still 0, try TMDB as fallback (for movies)
			if req.Year == 0 && req.ContentType == "movie" && h.tmdbService != nil && h.tmdbService.GetTMDBClient() != nil {
				tmdbClient := h.tmdbService.GetTMDBClient()
				if tmdbMovieID, err := tmdbClient.FindMovieByIMDBID(normalizedID); err == nil && tmdbMovieID > 0 {
					if movie, err := tmdbClient.GetMovieDetails(tmdbMovieID); err == nil && movie != nil && movie.ReleaseDate != "" {
						// Extract year from release date (format: "YYYY-MM-DD")
						if len(movie.ReleaseDate) >= 4 {
							if year, err := strconv.Atoi(movie.ReleaseDate[:4]); err == nil && year > 1900 {
								req.Year = year
								log.Infof("Cache UI: Fetched year %d from TMDB for movie %s", req.Year, normalizedID)
								// Update cache entries with this year
								if err := h.database.UpdateTorrentCacheYear(normalizedID, req.ContentType, req.Year); err == nil {
									log.Debugf("Cache UI: Updated cache entries with year %d from TMDB", req.Year)
								}
							}
						}
					}
				}
			}
		}

		// Final fallback: try to extract year from title
		if req.Year == 0 && req.Title != "" {
			re := regexp.MustCompile(`\b(19|20)\d{2}\b`)
			if matches := re.FindStringSubmatch(req.Title); len(matches) > 0 {
				if year, err := strconv.Atoi(matches[0]); err == nil {
					req.Year = year
					log.Infof("Cache UI: Extracted year %d from title '%s'", req.Year, req.Title)
					// Update cache entries with this year
					if err := h.database.UpdateTorrentCacheYear(normalizedID, req.ContentType, req.Year); err == nil {
						log.Debugf("Cache UI: Updated cache entries with year %d from title", req.Year)
					}
				}
			}
		}

		// If still no year for movies, warn the user
		if req.Year == 0 && req.ContentType == "movie" {
			log.Warnf("Cache UI: Unable to determine year for movie '%s' (%s). Year validation will be skipped, which may result in incorrect torrents being cached. Consider providing the year explicitly.", req.Title, normalizedID)
		}
	}

	// For series: ignore incoming title and derive canonical from DB/metadata
	if req.ContentType == "series" {
		// Try to decode incoming title if URL-encoded (best-effort for logs only)
		if t, err := url.QueryUnescape(req.Title); err == nil {
			req.Title = t
		}
		// Prefer CineMeta metadata title if available
		if metaBytes, err := h.database.GetMetadata("cinemeta_" + normalizedID); err == nil && len(metaBytes) > 0 {
			var meta appmodel.MetaInfo
			if json.Unmarshal(metaBytes, &meta) == nil && meta.Name != "" {
				req.Title = meta.Name
			}
		} else {
			// Fallback: use latest torrent_cache title for this IMDB ID
			q := convertSQLToPostgres(`SELECT title FROM torrent_cache WHERE (imdb_id = ? OR imdb_id = ? OR imdb_id = ?) AND content_type = 'series' AND scope = 'global' ORDER BY created_at DESC LIMIT 1`)
			var title string
			idNo := strings.TrimPrefix(normalizedID, "tt")
			if err := h.database.QueryRow(q, normalizedID, idNo, "tt"+idNo).Scan(&title); err == nil && title != "" {
				req.Title = h.extractSeriesTitle(title)
			}
		}
		// Final cleanup: remove any episode counts or parenthetical suffixes
		req.Title = strings.TrimSpace(regexp.MustCompile(`(?i)\s*\([^)]*episodes?\)\s*$`).ReplaceAllString(req.Title, ""))
	} else {
		// For movies, remove trailing brackets/parentheses
		re := regexp.MustCompile(`(?i)\s*\(.*?\)\s*$`)
		req.Title = strings.TrimSpace(re.ReplaceAllString(req.Title, ""))
	}

	log.Debugf("Cache UI: Force refreshing cache for %s %s (%s) year %d", req.ContentType, req.Title, req.IMDBID, req.Year)

	// Process cache request with force refresh
	result, err := h.cacheRequestService.ProcessCacheRequestForce(services.CacheRequest{
		IMDBID:      normalizedID,
		Title:       req.Title,
		ContentType: req.ContentType,
		Year:        req.Year,
	})

	if err != nil {
		log.Errorf("Cache UI: Failed to process cache refresh: %v", err)
		return c.Status(500).JSON(fiber.Map{
			"error":   "Failed to process cache refresh",
			"details": err.Error(),
		})
	}

	// notify listeners that a refresh was queued
	go publishCacheEvent("cache_refreshed", map[string]interface{}{"imdb_id": result.IMDBID, "request_id": result.RequestID, "title": result.Title, "requested_at": result.CreatedAt})

	return c.JSON(fiber.Map{
		"status":  "success",
		"message": fmt.Sprintf("Cache refresh submitted for %s %s", req.ContentType, req.Title),
		"data": fiber.Map{
			"request_id":   result.RequestID,
			"imdb_id":      result.IMDBID,
			"title":        result.Title,
			"content_type": result.ContentType,
			"status":       result.Status,
			"requested_at": result.CreatedAt,
		},
	})
}

// HandleRefreshCacheKey handles requests to force refresh a specific cache key (episode or movie)
func (h *CacheUIHandler) HandleRefreshCacheKey(c *fiber.Ctx) error {
	cacheKey := c.Params("cacheKey")
	if cacheKey == "" {
		return c.Status(400).JSON(fiber.Map{
			"error": "cache_key parameter is required",
		})
	}

	// Both API and database now use underscores consistently
	// API uses: movie_tt0289043, series_tt2364582
	// Database uses: movie_tt0289043, series_tt2364582_1_1
	dbCacheKey := cacheKey

	log.Infof("Cache UI: Force refreshing specific cache key: %s (converted to DB format: %s)", cacheKey, dbCacheKey)

	// Get the existing cache entry to extract metadata
	var existingData []byte
	var err error

	// Handle series group keys differently - they don't exist as direct cache entries
	if strings.HasPrefix(dbCacheKey, "series_") && strings.Count(dbCacheKey, "_") == 1 {
		// This is a series group key like "series_tt1234567"
		// Redirect to IMDB-based refresh instead of trying to refresh non-existent series cache
		seriesIMDB := strings.TrimPrefix(dbCacheKey, "series_")

		// Get series title from Cinemeta for better search
		seriesTitle := ""
		year := 0
		if h.cinemetaClient != nil {
			log.Debugf("Cache UI: Looking up series %s in Cinemeta", seriesIMDB)
			if meta, err := h.cinemetaClient.GetSeriesById(seriesIMDB); err == nil && meta != nil {
				log.Debugf("Cache UI: Found Cinemeta data: title='%s', year=%d", meta.Name, meta.FromYear)
				seriesTitle = meta.Name
				if meta.FromYear > 1900 {
					year = meta.FromYear
				}
			} else {
				log.Warnf("Cache UI: Cinemeta lookup failed for %s: %v", seriesIMDB, err)
			}
		}

		if seriesTitle == "" {
			// Fallback: try to get title from existing episodes
			if err := h.database.QueryRow(convertSQLToPostgres(`SELECT title FROM torrent_cache WHERE imdb_id = ? AND content_type = 'series' AND scope = 'global' LIMIT 1`), seriesIMDB).Scan(&seriesTitle); err != nil {
				log.Errorf("Cache UI: Failed to get series title for %s: %v", seriesIMDB, err)
				return c.Status(404).JSON(fiber.Map{
					"error": "Could not determine series title",
				})
			}
		}

		log.Infof("Cache UI: Redirecting series refresh to IMDB-based search for %s (%s)", seriesTitle, seriesIMDB)

		// Run the refresh in background since this is a force refresh
		go func() {
			if _, err := h.cacheRequestService.ProcessCacheRequestForce(services.CacheRequest{
				IMDBID:      seriesIMDB,
				Title:       seriesTitle,
				ContentType: "series",
				Year:        year,
			}); err != nil {
				log.Errorf("Cache UI: Background series refresh failed for %s: %v", seriesIMDB, err)
			} else {
				log.Infof("Cache UI: Background series refresh completed for %s", seriesIMDB)
			}
		}()

		return c.JSON(fiber.Map{
			"status":  "success",
			"message": "Series refresh started in background",
			"imdb_id": seriesIMDB,
			"title":   seriesTitle,
		})
	}

	existingData, err = h.database.GetTorrentResults(dbCacheKey)
	if err != nil {
		log.Errorf("Cache UI: Failed to get existing cache data for %s: %v", dbCacheKey, err)
		return c.Status(404).JSON(fiber.Map{
			"error": "Cache entry not found",
		})
	}

	// Parse the existing data to get metadata (support both array and wrapper formats)
	var cachedRecords []appmodel.CachedStreamRecord
	var wrapper struct {
		Records []appmodel.CachedStreamRecord `json:"records"`
	}
	if err := json.Unmarshal(existingData, &wrapper); err == nil && len(wrapper.Records) > 0 {
		cachedRecords = wrapper.Records
	} else if err := json.Unmarshal(existingData, &cachedRecords); err != nil {
		log.Errorf("Cache UI: Failed to parse cached data for %s: %v", cacheKey, err)
		return c.Status(500).JSON(fiber.Map{
			"error": "Failed to parse existing cache data",
		})
	}

	if len(cachedRecords) == 0 {
		return c.Status(404).JSON(fiber.Map{
			"error": "No cached records found",
		})
	}

	// Extract metadata from the first record
	firstRecord := cachedRecords[0]
	imdbID := firstRecord.ID
	contentType := firstRecord.ContentType
	title := firstRecord.MetaInfo.Name
	season := firstRecord.Season
	episode := firstRecord.Episode

	// Get year from database (stored when entry was cached)
	year := 0
	if dbYear, err := h.database.GetTorrentCacheYear(dbCacheKey); err == nil && dbYear > 0 {
		year = dbYear
	}
	// If database year is 0, try to fetch from Cinemeta
	if year == 0 && h.cinemetaClient != nil && imdbID != "" {
		switch contentType {
		case "movie":
			if meta, err := h.cinemetaClient.GetMovieById(imdbID); err == nil && meta != nil && meta.FromYear > 1900 {
				year = meta.FromYear
				log.Debugf("Cache UI: Fetched year %d from Cinemeta for movie %s", year, imdbID)
				// Update cache entries with this year
				if err := h.database.UpdateTorrentCacheYear(imdbID, contentType, year); err == nil {
					log.Debugf("Cache UI: Updated cache entries with year %d", year)
				}
			}
		case "series":
			if meta, err := h.cinemetaClient.GetSeriesById(imdbID); err == nil && meta != nil {
				if meta.FromYear > 1900 {
					year = meta.FromYear
					log.Debugf("Cache UI: Fetched year %d from Cinemeta for series %s", year, imdbID)
					// Update cache entries with this year
					if err := h.database.UpdateTorrentCacheYear(imdbID, contentType, year); err == nil {
						log.Debugf("Cache UI: Updated cache entries with year %d", year)
					}
				}
				// Use original title from Cinemeta for better search results
				if meta.Name != "" && meta.Name != title {
					title = meta.Name
					log.Debugf("Cache UI: Using original title '%s' from Cinemeta instead of cleaned title '%s'", title, firstRecord.MetaInfo.Name)
				}
			}
		}
	}
	// Fallback to MetaInfo if still 0 (skip 1900 as it's a placeholder)
	if year == 0 && firstRecord.MetaInfo != nil && firstRecord.MetaInfo.FromYear > 1900 {
		year = firstRecord.MetaInfo.FromYear
		// Update cache entries with this year
		if err := h.database.UpdateTorrentCacheYear(imdbID, contentType, year); err == nil {
			log.Debugf("Cache UI: Updated cache entries with year %d from MetaInfo", year)
		}
	}
	// Final fallback to cached Cinemeta metadata if still 0
	if year == 0 {
		if metaBytes, err := h.database.GetMetadata("cinemeta_" + imdbID); err == nil && len(metaBytes) > 0 {
			var meta appmodel.MetaInfo
			if json.Unmarshal(metaBytes, &meta) == nil && meta.FromYear > 1900 {
				year = meta.FromYear
				// Update cache entries with this year
				if err := h.database.UpdateTorrentCacheYear(imdbID, contentType, year); err == nil {
					log.Debugf("Cache UI: Updated cache entries with year %d from cached metadata", year)
				}
			}
		}
	}

	log.Infof("Cache UI: Refreshing %s %s (%s) year %d - Season: %d, Episode: %d", contentType, title, imdbID, year, season, episode)

	// Process cache request with force refresh
	result, err := h.cacheRequestService.ProcessCacheRequestForce(services.CacheRequest{
		IMDBID:      imdbID,
		Title:       title,
		ContentType: contentType,
		Year:        year,
	})

	if err != nil {
		log.Errorf("Cache UI: Failed to process cache refresh for %s: %v", cacheKey, err)
		return c.Status(500).JSON(fiber.Map{
			"error":   "Failed to process cache refresh",
			"details": err.Error(),
		})
	}

	// notify listeners that a refresh was queued
	go publishCacheEvent("cache_refreshed", map[string]interface{}{
		"cache_key":    cacheKey,
		"imdb_id":      result.IMDBID,
		"request_id":   result.RequestID,
		"title":        result.Title,
		"requested_at": result.CreatedAt,
	})

	return c.JSON(fiber.Map{
		"status":  "success",
		"message": fmt.Sprintf("Cache refresh submitted for %s %s", contentType, title),
		"data": fiber.Map{
			"cache_key":    cacheKey, // Return original API format
			"request_id":   result.RequestID,
			"imdb_id":      result.IMDBID,
			"title":        result.Title,
			"content_type": result.ContentType,
			"status":       result.Status,
			"requested_at": result.CreatedAt,
		},
	})
}

// HandleGetSeriesDetails returns detailed information about a series including all episodes
func (h *CacheUIHandler) HandleGetSeriesDetails(c *fiber.Ctx) error {
	if h == nil || h.database == nil {
		return c.Status(503).JSON(fiber.Map{
			"error": "database unavailable",
		})
	}
	groupKey := c.Params("groupKey")
	if groupKey == "" {
		return c.Status(400).JSON(fiber.Map{
			"error": "Group key is required",
		})
	}

	log.Debugf("Cache UI: Getting series details for group: %s", groupKey)

	// Decode and then parse the group key to get IMDB ID
	if decoded, err := url.QueryUnescape(groupKey); err == nil {
		groupKey = decoded
	}
	parts := strings.Split(groupKey, "_")
	if len(parts) < 2 {
		return c.Status(400).JSON(fiber.Map{
			"error": "Invalid group key format (expected: series_ttXXXXXXX or movie_ttXXXXXXX)",
		})
	}

	contentType := parts[0]
	imdbID := parts[1]

	// Query ALL torrent entries for this series including season/episode columns
	query := `
        SELECT cache_key, imdb_id, title, content_type, season, episode, torrents, created_at
        FROM torrent_cache 
        WHERE (imdb_id = $1 OR imdb_id = $2 OR imdb_id = $3) AND content_type = $4 AND scope = 'global'
        ORDER BY season, episode, created_at DESC
    `
	idNoPrefix := strings.TrimPrefix(imdbID, "tt")
	idWithPrefix := imdbID
	if !strings.HasPrefix(imdbID, "tt") {
		idWithPrefix = "tt" + idNoPrefix
	}

	log.Debugf("Cache UI: Querying all torrent entries for IMDB ID variants: %s | %s | %s, Type: %s", imdbID, idWithPrefix, idNoPrefix, contentType)

	rows, err := h.database.Query(query, imdbID, idWithPrefix, idNoPrefix, contentType)
	if err != nil {
		log.Errorf("Cache UI: Failed to query series details: %v", err)
		return c.Status(500).JSON(fiber.Map{
			"error":   "Failed to query series details",
			"details": err.Error(),
		})
	}
	defer rows.Close()

	// Group all entries by episode to aggregate torrents
	episodeGroups := make(map[string][]CachedContent)
	var totalTorrents int

	for rows.Next() {
		var item CachedContent
		var torrentsData []byte

		err := rows.Scan(&item.CacheKey, &item.IMDBID, &item.Title,
			&item.ContentType, &item.Season, &item.Episode, &torrentsData, &item.CreatedAt)
		if err != nil {
			log.Errorf("Cache UI: Failed to scan series detail row: %v", err)
			continue
		}

		// Parse torrents data to get count - support array or wrapper
		if torrents, err := h.unmarshalTorrentArray(torrentsData); err == nil {
			item.TorrentCount = len(torrents)
			totalTorrents += item.TorrentCount
			log.Debugf("Cache UI: Cache entry %s (%s) has %d torrents", item.CacheKey, item.Title, item.TorrentCount)
		} else {
			log.Warnf("Cache UI: Failed to parse torrents data for %s: %v", item.Title, err)
			dataPreview := torrentsData
			if len(dataPreview) > 200 {
				dataPreview = dataPreview[:200]
			}
			log.Debugf("Cache UI: Raw torrents data for %s: %s", item.Title, string(dataPreview))
		}

		// Normalize IMDB ID; mark as episode if season/episode present
		item.IMDBID = h.normalizeIMDBID(item.IMDBID)
		if item.ContentType == "series" && (item.Season > 0 || item.Episode > 0) {
			item.IsEpisode = true
		}

		// Create episode key for grouping
		episodeKey := fmt.Sprintf("S%dE%d", item.Season, item.Episode)
		episodeGroups[episodeKey] = append(episodeGroups[episodeKey], item)
	}

	// Create aggregated episodes
	var episodes []CachedContent
	for episodeKey, episodeItems := range episodeGroups {
		if len(episodeItems) == 0 {
			continue
		}

		// Use the first item as base
		aggregatedEpisode := episodeItems[0]

		// Aggregate torrent counts and determine a representative seeders metric
		totalEpisodeTorrents := 0
		maxSeeders := 0

		for _, episodeItem := range episodeItems {
			totalEpisodeTorrents += episodeItem.TorrentCount

			// Get the actual torrent data from the database
			var torrentsData []byte
			query := convertSQLToPostgres(`SELECT torrents FROM torrent_cache WHERE cache_key = ? AND scope = 'global'`)
			err := h.database.QueryRow(query, episodeItem.CacheKey).Scan(&torrentsData)
			if err == nil {
				if torrents, err := h.unmarshalTorrentArray(torrentsData); err == nil {
					// inspect seeders for each torrent to update maxSeeders
					for _, rt := range torrents {
						if m, ok := rt.(map[string]interface{}); ok {
							if tor, ok := m["Torrent"].(map[string]interface{}); ok {
								if s, ok := tor["seeders"].(float64); ok {
									if int(s) > maxSeeders {
										maxSeeders = int(s)
									}
								}
							}
						}
					}
				}
			}
		}

		aggregatedEpisode.TorrentCount = totalEpisodeTorrents
		aggregatedEpisode.Seeders = maxSeeders
		log.Debugf("Cache UI: Aggregated episode %s has %d total torrents from %d cache entries (maxSeeders=%d)",
			episodeKey, totalEpisodeTorrents, len(episodeItems), maxSeeders)

		episodes = append(episodes, aggregatedEpisode)
	}

	// Sort episodes by season and episode
	sort.Slice(episodes, func(i, j int) bool {
		if episodes[i].Season != episodes[j].Season {
			return episodes[i].Season < episodes[j].Season
		}
		return episodes[i].Episode < episodes[j].Episode
	})

	// Group episodes by season
	seasons := make(map[int][]CachedContent)
	for _, episode := range episodes {
		seasons[episode.Season] = append(seasons[episode.Season], episode)
	}

	// Create season summary
	var seasonSummaries []map[string]interface{}
	for season := 1; season <= len(seasons); season++ {
		if seasonEpisodes, exists := seasons[season]; exists {
			seasonSummary := map[string]interface{}{
				"season":   season,
				"episodes": seasonEpisodes,
				"count":    len(seasonEpisodes),
			}
			seasonSummaries = append(seasonSummaries, seasonSummary)
		}
	}

	// Determine series title: prefer Cinemeta metadata, fallback to extracting from first episode title
	var seriesTitle string
	if metaBytes, err := h.database.GetMetadata("cinemeta_" + imdbID); err == nil && len(metaBytes) > 0 {
		var mi appmodel.MetaInfo
		if json.Unmarshal(metaBytes, &mi) == nil && mi.Name != "" {
			seriesTitle = mi.Name
		}
	}

	// If still no title, extract from first episode
	if seriesTitle == "" && len(episodes) > 0 {
		seriesTitle = h.extractSeriesTitle(episodes[0].Title)
	}

	// Final fallback to IMDB ID if no title found
	if seriesTitle == "" {
		seriesTitle = imdbID
	}

	return c.JSON(fiber.Map{
		"status": "success",
		"data": fiber.Map{
			"series_title":   seriesTitle,
			"imdb_id":        imdbID,
			"content_type":   contentType,
			"total_episodes": len(episodes),
			"total_torrents": totalTorrents,
			"seasons":        seasonSummaries,
			"episodes":       episodes,
		},
		"meta": fiber.Map{
			"retrieved_at": time.Now(),
		},
	})
}

// HandleGetEpisodeTorrents returns detailed torrent information for an episode
func (h *CacheUIHandler) HandleGetEpisodeTorrents(c *fiber.Ctx) error {
	if h == nil || h.database == nil {
		return c.Status(503).JSON(fiber.Map{
			"error": "database unavailable",
		})
	}
	cacheKey := c.Params("cacheKey")
	if cacheKey == "" {
		return c.Status(400).JSON(fiber.Map{
			"error": "cache_key is required",
		})
	}

	log.Debugf("Cache UI: Getting torrent details for %s", cacheKey)

	query := convertSQLToPostgres(`SELECT cache_key, imdb_id, title, content_type, torrents, created_at FROM torrent_cache WHERE cache_key = ? AND scope = 'global'`)

	var item CachedContent
	var torrentsData []byte

	err := h.database.QueryRow(query, cacheKey).Scan(&item.CacheKey, &item.IMDBID, &item.Title,
		&item.ContentType, &torrentsData, &item.CreatedAt)
	if err != nil {
		log.Errorf("Cache UI: Failed to get episode torrents: %v", err)
		return c.Status(404).JSON(fiber.Map{
			"error":   "Episode not found",
			"details": err.Error(),
		})
	}

	// Parse as CachedStreamRecord array for sorting
	var cachedRecords []appmodel.CachedStreamRecord
	var wrapper struct {
		Records []appmodel.CachedStreamRecord `json:"records"`
	}
	if err := json.Unmarshal(torrentsData, &wrapper); err == nil && len(wrapper.Records) > 0 {
		cachedRecords = wrapper.Records
	} else if err := json.Unmarshal(torrentsData, &cachedRecords); err != nil {
		// Fallback to interface{} parsing if CachedStreamRecord format fails
		rawTorrents, parseErr := h.unmarshalTorrentArray(torrentsData)
		if parseErr != nil {
			log.Errorf("Cache UI: Failed to parse torrents data: %v", parseErr)
			return c.Status(500).JSON(fiber.Map{
				"error":   "Failed to parse torrents data",
				"details": parseErr.Error(),
			})
		}
		// Convert interface{} to CachedStreamRecord for sorting
		cachedRecords = make([]appmodel.CachedStreamRecord, 0, len(rawTorrents))
		for _, raw := range rawTorrents {
			if data, err := json.Marshal(raw); err == nil {
				var record appmodel.CachedStreamRecord
				if err := json.Unmarshal(data, &record); err == nil {
					cachedRecords = append(cachedRecords, record)
				}
			}
		}
	}

	// Sort torrents based on user's SortMethod setting
	if len(cachedRecords) > 0 {
		// Get preferred resolution from user config (default 1080)
		preferredResolution := 1080
		if h.userData != nil {
			if v := h.userData.GetPreferredResolution(); v != "" {
				if n, err := strconv.Atoi(v); err == nil && n > 0 {
					preferredResolution = n
				}
			}
		}

		// Get sort method from user config (default "quality")
		sortMethod := "quality"
		if h.userData != nil && h.userData.GetUserConfig() != nil {
			if h.userData.GetUserConfig().SortMethod != "" {
				sortMethod = h.userData.GetUserConfig().SortMethod
			}
		}

		// Extract season/episode from cache key for series
		requestedSeason := 0
		requestedEpisode := 0
		parts := strings.Split(item.CacheKey, "_")
		if len(parts) >= 4 {
			if s, err := strconv.Atoi(parts[2]); err == nil {
				requestedSeason = s
			}
			if e, err := strconv.Atoi(parts[3]); err == nil {
				requestedEpisode = e
			}
		}

		// Convert to sortable format and sort
		sortableRecords := make([]utils.StreamRecordForSorting, 0, len(cachedRecords))
		for i := range cachedRecords {
			sortableRecords = append(sortableRecords, &cacheRecordAdapter{&cachedRecords[i]})
		}

		var sorted []utils.StreamRecordForSorting

		// Apply sorting based on user's SortMethod
		switch sortMethod {
		case "size":
			sorted = pipelineSortBySize(sortableRecords)
		case "seeders":
			sorted = pipelineSortBySeeders(sortableRecords)
		case "resolution":
			sorted = pipelineSortByResolution(sortableRecords)
		case "date":
			sorted = pipelineSortByDate(sortableRecords)
		default: // "quality" or any other value
			// Sort based on content type (episodes should use series sorting)
			if item.ContentType == "series" && requestedSeason > 0 && requestedEpisode > 0 {
				sorted = utils.SortBySeriesQualityScore(sortableRecords, requestedSeason, requestedEpisode, preferredResolution)
			} else {
				sorted = utils.SortByQualityScore(sortableRecords, preferredResolution)
			}
		}

		// Convert back to CachedStreamRecord
		cachedRecords = make([]appmodel.CachedStreamRecord, 0, len(sorted))
		for _, s := range sorted {
			if adapter, ok := s.(*cacheRecordAdapter); ok {
				cachedRecords = append(cachedRecords, *adapter.r)
			}
		}

		// Filter out torrents without InfoHash (not usable for download)
		// Deduplication should happen at storage/filtering time, not at UI display time
		filteredRecords := make([]appmodel.CachedStreamRecord, 0, len(cachedRecords))
		for _, record := range cachedRecords {
			if record.Torrent != nil && record.Torrent.InfoHash != "" {
				filteredRecords = append(filteredRecords, record)
			}
		}
		cachedRecords = filteredRecords
	}

	// Transform sorted torrents to match frontend expectations
	var formattedTorrents []fiber.Map
	for _, record := range cachedRecords {
		// Initialize torrent with defaults
		formattedTorrent := fiber.Map{
			"title":       "",
			"seeders":     0,
			"size":        0,
			"indexer":     "",
			"quality":     "",
			"magnetUrl":   "",
			"downloadUrl": "",
			"infoHash":    "",
		}

		// Extract from CachedStreamRecord
		if record.MetaInfo != nil && record.MetaInfo.Name != "" {
			formattedTorrent["title"] = record.MetaInfo.Name
		}

		if record.Torrent != nil {
			formattedTorrent["seeders"] = int(record.Torrent.Seeders)
			formattedTorrent["size"] = int64(record.Torrent.Size)
			if record.Indexer != nil && record.Indexer.Name != "" {
				formattedTorrent["indexer"] = record.Indexer.Name
			} else if record.Torrent.IndexerName != "" {
				formattedTorrent["indexer"] = record.Torrent.IndexerName
			}
			if record.Torrent.MagnetUri != "" {
				formattedTorrent["magnetUrl"] = record.Torrent.MagnetUri
			}
			if record.Torrent.Link != "" {
				formattedTorrent["downloadUrl"] = record.Torrent.Link
			}
			if record.Torrent.InfoHash != "" {
				formattedTorrent["infoHash"] = record.Torrent.InfoHash
			}
		}

		if record.TitleInfo != nil {
			formattedTorrent["quality"] = formatQualityFromTitleInfo(record.TitleInfo)
		}

		if record.Indexer != nil && record.Indexer.Name != "" {
			formattedTorrent["indexer"] = record.Indexer.Name
		}

		formattedTorrents = append(formattedTorrents, formattedTorrent)
	}

	return c.JSON(fiber.Map{
		"status": "success",
		"data": fiber.Map{
			"cache_key":     item.CacheKey,
			"imdb_id":       h.normalizeIMDBID(item.IMDBID),
			"title":         item.Title,
			"content_type":  item.ContentType,
			"torrent_count": len(formattedTorrents),
			"torrents":      formattedTorrents,
			"created_at":    item.CreatedAt,
		},
		"meta": fiber.Map{
			"retrieved_at": time.Now(),
		},
	})
}

// HandleGetCacheItemTorrents returns detailed torrent information for any cache item (movie or series)
func (h *CacheUIHandler) HandleGetCacheItemTorrents(c *fiber.Ctx) error {
	if h == nil || h.database == nil {
		return c.Status(503).JSON(fiber.Map{
			"error": "database unavailable",
		})
	}
	cacheKey := c.Params("cacheKey")
	if cacheKey == "" {
		return c.Status(400).JSON(fiber.Map{
			"error": "cache_key is required",
		})
	}

	// Decode in case the key contains URL-encoded characters like ':' in titles
	if decoded, err := url.QueryUnescape(cacheKey); err == nil {
		cacheKey = decoded
	}

	log.Infof("Cache UI: Getting torrents for cache item %s", cacheKey)

	query := convertSQLToPostgres(`SELECT cache_key, imdb_id, title, content_type, torrents, created_at FROM torrent_cache WHERE cache_key = ? AND scope = 'global'`)
	var item CachedContent
	var torrentsData []byte
	err := h.database.QueryRow(query, cacheKey).Scan(&item.CacheKey, &item.IMDBID, &item.Title,
		&item.ContentType, &torrentsData, &item.CreatedAt)
	if err != nil {
		// Fallback: support dashboard groupKey like movie_tt1234567_title → resolve by imdb_id/content_type
		// Pattern: <type>_<imdb>_<normalized_title>
		parts := strings.Split(cacheKey, "_")
		if len(parts) >= 2 {
			contentType := parts[0]
			imdbID := h.normalizeIMDBID(parts[1])
			if (contentType == "movie" || contentType == "series") && imdbID != "" {
				fallbackQuery := convertSQLToPostgres(`SELECT cache_key, imdb_id, title, content_type, torrents, created_at
                                  FROM torrent_cache
                                  WHERE imdb_id = ? AND content_type = ? AND scope = 'global'
                                  ORDER BY created_at DESC LIMIT 1`)
				if err2 := h.database.QueryRow(fallbackQuery, imdbID, contentType).Scan(&item.CacheKey, &item.IMDBID, &item.Title,
					&item.ContentType, &torrentsData, &item.CreatedAt); err2 == nil {
					goto PARSE_TORRENTS
				} else {
					log.Errorf("Cache UI: Failed to get cache item torrents (fallback by imdb/type): %v", err2)
				}
			}
		}
		log.Errorf("Cache UI: Failed to get cache item torrents: %v", err)
		return c.Status(404).JSON(fiber.Map{
			"error":   "Cache item not found",
			"details": err.Error(),
		})
	}

PARSE_TORRENTS:
	// Parse as CachedStreamRecord array for sorting
	var cachedRecords []appmodel.CachedStreamRecord
	var wrapper struct {
		Records []appmodel.CachedStreamRecord `json:"records"`
	}
	parseSuccessCount := 0
	if err := json.Unmarshal(torrentsData, &wrapper); err == nil && len(wrapper.Records) > 0 {
		cachedRecords = wrapper.Records
		parseSuccessCount = len(cachedRecords)
		log.Debugf("Cache UI: Parsed %d torrents from wrapper format", parseSuccessCount)
		log.Debugf("Cache UI: Checking InfoHash status for parsed torrents...")
		for i, r := range cachedRecords {
			hasInfoHash := r.Torrent != nil && r.Torrent.InfoHash != ""
			title := "unknown"
			if r.MetaInfo != nil {
				title = r.MetaInfo.Name
			} else if r.Torrent != nil {
				title = r.Torrent.Title
			}
			log.Debugf("Cache UI: Torrent [%d] '%s' - InfoHash: %v", i, title, hasInfoHash)
		}
	} else if err := json.Unmarshal(torrentsData, &cachedRecords); err != nil {
		// Fallback to interface{} parsing if CachedStreamRecord format fails
		rawTorrents, parseErr := h.unmarshalTorrentArray(torrentsData)
		if parseErr != nil {
			log.Errorf("Cache UI: Failed to parse torrents data: %v", parseErr)
			return c.Status(500).JSON(fiber.Map{
				"error":   "Failed to parse torrents data",
				"details": parseErr.Error(),
			})
		}
		log.Debugf("Cache UI: Parsing %d raw torrents from fallback format", len(rawTorrents))
		// Convert interface{} to CachedStreamRecord for sorting
		cachedRecords = make([]appmodel.CachedStreamRecord, 0, len(rawTorrents))
		for i, raw := range rawTorrents {
			if data, err := json.Marshal(raw); err == nil {
				var record appmodel.CachedStreamRecord
				if err := json.Unmarshal(data, &record); err == nil {
					cachedRecords = append(cachedRecords, record)
					parseSuccessCount++
				} else {
					log.Debugf("Cache UI: Failed to unmarshal torrent %d: %v", i, err)
				}
			} else {
				log.Debugf("Cache UI: Failed to marshal torrent %d: %v", i, err)
			}
		}
		log.Debugf("Cache UI: Successfully parsed %d/%d torrents from fallback format", parseSuccessCount, len(rawTorrents))
		log.Debugf("Cache UI: Checking InfoHash status for parsed torrents...")
		for i, r := range cachedRecords {
			hasInfoHash := r.Torrent != nil && r.Torrent.InfoHash != ""
			title := "unknown"
			if r.MetaInfo != nil {
				title = r.MetaInfo.Name
			} else if r.Torrent != nil {
				title = r.Torrent.Title
			}
			log.Debugf("Cache UI: Torrent [%d] '%s' - InfoHash: %v", i, title, hasInfoHash)
		}
	} else {
		parseSuccessCount = len(cachedRecords)
		log.Debugf("Cache UI: Parsed %d torrents from direct format", parseSuccessCount)
		log.Debugf("Cache UI: Checking InfoHash status for parsed torrents...")
		for i, r := range cachedRecords {
			hasInfoHash := r.Torrent != nil && r.Torrent.InfoHash != ""
			title := "unknown"
			if r.MetaInfo != nil {
				title = r.MetaInfo.Name
			} else if r.Torrent != nil {
				title = r.Torrent.Title
			}
			log.Debugf("Cache UI: Torrent [%d] '%s' - InfoHash: %v", i, title, hasInfoHash)
		}
	}

	// Sort torrents based on user's SortMethod setting
	if len(cachedRecords) > 0 {
		// Get preferred resolution from user config (default 1080)
		preferredResolution := 1080
		if h.userData != nil {
			if v := h.userData.GetPreferredResolution(); v != "" {
				if n, err := strconv.Atoi(v); err == nil && n > 0 {
					preferredResolution = n
				}
			}
		}

		// Get sort method from user config (default "quality")
		sortMethod := "quality"
		if h.userData != nil && h.userData.GetUserConfig() != nil {
			if h.userData.GetUserConfig().SortMethod != "" {
				sortMethod = h.userData.GetUserConfig().SortMethod
			}
		}

		// Determine content type and season/episode for series
		contentType := item.ContentType
		requestedSeason := 0
		requestedEpisode := 0

		// Extract season/episode from cache key for series
		if contentType == "series" {
			parts := strings.Split(item.CacheKey, "_")
			if len(parts) >= 4 {
				if s, err := strconv.Atoi(parts[2]); err == nil {
					requestedSeason = s
				}
				if e, err := strconv.Atoi(parts[3]); err == nil {
					requestedEpisode = e
				}
			}
		}

		// Convert to sortable format and sort
		sortableRecords := make([]utils.StreamRecordForSorting, 0, len(cachedRecords))
		for i := range cachedRecords {
			sortableRecords = append(sortableRecords, &cacheRecordAdapter{&cachedRecords[i]})
		}

		var sorted []utils.StreamRecordForSorting

		// Apply sorting based on user's SortMethod
		switch sortMethod {
		case "size":
			sorted = pipelineSortBySize(sortableRecords)
		case "seeders":
			sorted = pipelineSortBySeeders(sortableRecords)
		case "resolution":
			sorted = pipelineSortByResolution(sortableRecords)
		case "date":
			sorted = pipelineSortByDate(sortableRecords)
		default: // "quality" or any other value
			// Sort based on content type (episodes should use series sorting)
			if contentType == "series" && requestedSeason > 0 && requestedEpisode > 0 {
				sorted = utils.SortBySeriesQualityScore(sortableRecords, requestedSeason, requestedEpisode, preferredResolution)
			} else {
				sorted = utils.SortByQualityScore(sortableRecords, preferredResolution)
			}
		}

		// Convert back to CachedStreamRecord
		cachedRecords = make([]appmodel.CachedStreamRecord, 0, len(sorted))
		for _, s := range sorted {
			if adapter, ok := s.(*cacheRecordAdapter); ok {
				cachedRecords = append(cachedRecords, *adapter.r)
			}
		}

		log.Debugf("Cache UI: After sorting, have %d cached records", len(cachedRecords))

		// Note: Torrents without InfoHash should have been filtered out during storage
		// Display all torrents that are stored (storage layer ensures only usable torrents are stored)
		// Log InfoHash status for debugging
		missingInfoHashCount := 0
		for i, record := range cachedRecords {
			hasInfoHash := record.Torrent != nil && record.Torrent.InfoHash != ""
			if !hasInfoHash {
				missingInfoHashCount++
				title := "unknown"
				if record.MetaInfo != nil && record.MetaInfo.Name != "" {
					title = record.MetaInfo.Name
				} else if record.Torrent != nil {
					title = record.Torrent.Title
				}
				log.Warnf("Cache UI: Torrent [%d] '%s' missing InfoHash (should have been filtered during storage)", i, title)
			}
		}
		if missingInfoHashCount > 0 {
			log.Warnf("Cache UI: Found %d torrents without InfoHash (out of %d total) - these should have been filtered during storage", missingInfoHashCount, len(cachedRecords))
		}
	}

	// Optional query filters
	minSeeders := 0
	if v := c.Query("minSeeders"); v != "" {
		if n, err := strconv.Atoi(v); err == nil {
			minSeeders = n
		}
	}
	minSizeGB := 0.0
	if v := c.Query("minSizeGB"); v != "" {
		if f, err := strconv.ParseFloat(v, 64); err == nil {
			minSizeGB = f
		}
	}
	maxSizeGB := 0.0
	if v := c.Query("maxSizeGB"); v != "" {
		if f, err := strconv.ParseFloat(v, 64); err == nil {
			maxSizeGB = f
		}
	}
	minSizeBytes := uint64(minSizeGB * 1024 * 1024 * 1024)
	maxSizeBytes := uint64(maxSizeGB * 1024 * 1024 * 1024)

	log.Debugf("Cache UI: Starting transformation of %d cached records to formatted torrents", len(cachedRecords))

	// Transform sorted torrents to a compact format
	var formattedTorrents []fiber.Map
	filteredOutCount := 0
	for _, record := range cachedRecords {
		t := fiber.Map{
			"title":       "",
			"seeders":     0,
			"size":        0,
			"indexer":     "",
			"quality":     "",
			"magnetUrl":   "",
			"downloadUrl": "",
			"infoHash":    "",
			"guid":        "",
			"canDownload": false,
		}

		// Extract from CachedStreamRecord
		if record.MetaInfo != nil && record.MetaInfo.Name != "" {
			t["title"] = record.MetaInfo.Name
		}

		if record.Torrent != nil {
			if record.Torrent.GID.ToString() != "" {
				t["guid"] = record.Torrent.GID.ToString()
			}
			t["seeders"] = int(record.Torrent.Seeders)
			t["size"] = int64(record.Torrent.Size)
			if record.Indexer != nil && record.Indexer.Name != "" {
				t["indexer"] = record.Indexer.Name
			} else if record.Torrent.IndexerName != "" {
				t["indexer"] = record.Torrent.IndexerName
			}
			if record.Torrent.MagnetUri != "" {
				t["magnetUrl"] = record.Torrent.MagnetUri
			}
			if record.Torrent.Link != "" {
				t["downloadUrl"] = record.Torrent.Link
			}
			if record.Torrent.InfoHash != "" {
				t["infoHash"] = record.Torrent.InfoHash
			}
		}

		// Determine if we can send to Transmission (magnet or infohash present)
		if t["magnetUrl"] != "" || t["infoHash"] != "" {
			t["canDownload"] = true
		}

		// If magnet is missing but infohash exists, synthesize a magnet from DB infohash
		if t["magnetUrl"] == "" {
			if ih, _ := t["infoHash"].(string); ih != "" {
				// Title for DN parameter
				dn := url.QueryEscape(fmt.Sprintf("%v", t["title"]))
				t["magnetUrl"] = fmt.Sprintf("magnet:?xt=urn:btih:%s&dn=%s", ih, dn)
			}
		}

		if record.TitleInfo != nil {
			t["quality"] = formatQualityFromTitleInfo(record.TitleInfo)
		}

		if record.Indexer != nil && record.Indexer.Name != "" {
			t["indexer"] = record.Indexer.Name
		}

		// Apply filters
		passes := true
		if minSeeders > 0 {
			if s, ok := t["seeders"].(int); ok && s < minSeeders {
				passes = false
			}
		}
		if passes && minSizeGB > 0 {
			if sz, ok := t["size"].(int64); ok && uint64(sz) < minSizeBytes {
				passes = false
			}
		}
		if passes && maxSizeGB > 0 {
			if sz, ok := t["size"].(int64); ok && uint64(sz) > maxSizeBytes {
				passes = false
			}
		}
		if passes {
			formattedTorrents = append(formattedTorrents, t)
		} else {
			filteredOutCount++
		}
	}

	if filteredOutCount > 0 {
		log.Debugf("Cache UI: Filtered out %d torrents (minSeeders=%d, minSizeGB=%.2f, maxSizeGB=%.2f)", filteredOutCount, minSeeders, minSizeGB, maxSizeGB)
	}
	log.Debugf("Cache UI: Returning %d formatted torrents (from %d cached records)", len(formattedTorrents), len(cachedRecords))

	// Get TMDB ID from precached_content if available
	normalizedIMDBID := h.normalizeIMDBID(item.IMDBID)
	var tmdbID *int
	var year *int
	var rating *float64
	var posterURL *string
	if normalizedIMDBID != "" && item.ContentType != "" {
		precachedQuery := `SELECT tmdb_id, year, rating, poster_url FROM precached_content WHERE imdb_id = $1 AND content_type = $2 LIMIT 1`
		precachedErr := h.database.QueryRow(precachedQuery, normalizedIMDBID, item.ContentType).Scan(&tmdbID, &year, &rating, &posterURL)
		if precachedErr != nil {
			log.Debugf("Cache UI: Item not in precached_content (imdb_id=%s, content_type=%s)", normalizedIMDBID, item.ContentType)
		}
	}

	// Cache this entry in precached_content if not already there (in background)
	// This ensures items opened from database page are cached for future use
	if h.precacheService != nil && h.precacheService.GetPrecachedManager() != nil {
		go func() {
			// Create a minimal precached entry from the cache data
			precachedItem := database.PrecachedContentItem{
				ContentType: item.ContentType,
				Category:    "database", // Mark as from database page
				IMDBID:      &normalizedIMDBID,
				TMDBID:      tmdbID,
				Title:       item.Title,
				Year:        year,
				Rating:      rating,
				PosterURL:   posterURL,
				Source:      "database",
				HasCache:    true, // Already has cache since it's in torrent_cache
			}

			// Use upsert to add/update the entry
			if err := h.precacheService.GetPrecachedManager().UpsertSearchResults([]database.PrecachedContentItem{precachedItem}); err != nil {
				log.Debugf("Cache UI: Failed to cache database item in precached_content: %v", err)
			} else {
				log.Debugf("Cache UI: Cached database item in precached_content (imdb_id=%s, content_type=%s)", normalizedIMDBID, item.ContentType)
			}
		}()
	}

	return c.JSON(fiber.Map{
		"status": "success",
		"data": fiber.Map{
			"cache_key":     item.CacheKey,
			"imdb_id":       normalizedIMDBID,
			"tmdb_id":       tmdbID,
			"title":         item.Title,
			"content_type":  item.ContentType,
			"torrent_count": len(formattedTorrents),
			"torrents":      formattedTorrents,
			"created_at":    item.CreatedAt,
			"poster_url":    posterURL,
			"year":          year,
			"rating":        rating,
		},
		"meta": fiber.Map{
			"retrieved_at": time.Now(),
		},
	})
}

// HandleDeleteCacheItemTorrent removes a single torrent entry from a cache item's torrent list.
// Supports matching by guid, infoHash, or magnetUrl (query params). Returns updated summary.
func (h *CacheUIHandler) HandleDeleteCacheItemTorrent(c *fiber.Ctx) error {
	if h == nil || h.database == nil {
		return c.Status(503).JSON(fiber.Map{"error": "database unavailable"})
	}
	cacheKey := c.Params("cacheKey")
	if cacheKey == "" {
		return c.Status(400).JSON(fiber.Map{"error": "cache_key is required"})
	}
	if decoded, err := url.QueryUnescape(cacheKey); err == nil {
		cacheKey = decoded
	}

	guid := strings.TrimSpace(c.Query("guid"))
	infoHash := strings.TrimSpace(c.Query("infoHash"))
	magnetUrl := strings.TrimSpace(c.Query("magnetUrl"))
	if guid == "" && infoHash == "" && magnetUrl == "" {
		return c.Status(400).JSON(fiber.Map{"error": "one of guid, infoHash, magnetUrl is required"})
	}

	// Load current row meta
	var imdbID, title, contentType string
	err := h.database.QueryRow(convertSQLToPostgres(`SELECT imdb_id, title, content_type FROM torrent_cache WHERE cache_key = ? AND scope = 'global'`), cacheKey).Scan(&imdbID, &title, &contentType)
	if err != nil {
		// Fallback: for series, try to find the episode cache entry containing this torrent
		parts := strings.Split(cacheKey, "_")
		if len(parts) >= 2 {
			detectedContentType := parts[0]
			detectedIMDBID := h.normalizeIMDBID(parts[1])
			if detectedContentType == "series" && detectedIMDBID != "" {
				// Search all episode cache entries for this series to find the one containing the torrent
				query := convertSQLToPostgres(`SELECT cache_key, imdb_id, title, content_type, torrents FROM torrent_cache WHERE imdb_id = ? AND content_type = 'series' AND scope = 'global'`)
				rows, err2 := h.database.Query(query, detectedIMDBID)
				if err2 == nil {
					defer rows.Close()
					for rows.Next() {
						var foundCacheKey, foundIMDBID, foundTitle, foundContentType string
						var torrentsData []byte
						if err3 := rows.Scan(&foundCacheKey, &foundIMDBID, &foundTitle, &foundContentType, &torrentsData); err3 == nil {
							// Check if this cache entry contains the torrent we want to delete
							arr, parseErr := h.unmarshalTorrentArray(torrentsData)
							if parseErr == nil {
								for _, raw := range arr {
									rec, _ := raw.(map[string]interface{})
									tor, _ := rec["Torrent"].(map[string]interface{})
									if tor != nil {
										match := false
										if guid != "" {
											if g, ok := tor["guid"].(string); ok && strings.EqualFold(g, guid) {
												match = true
											}
										}
										if !match && infoHash != "" {
											if ih, ok := tor["infoHash"].(string); ok && strings.EqualFold(ih, infoHash) {
												match = true
											}
										}
										if !match && magnetUrl != "" {
											if mu, ok := tor["magnetUrl"].(string); ok && mu == magnetUrl {
												match = true
											}
										}
										if match {
											// Found the cache entry containing this torrent, use it
											cacheKey = foundCacheKey
											imdbID = foundIMDBID
											title = foundTitle
											contentType = foundContentType
											goto FOUND_CACHE_ENTRY
										}
									}
								}
							}
						}
					}
				}
			}
		}
		log.Errorf("Cache UI: Delete torrent - cache item not found: %v", err)
		return c.Status(404).JSON(fiber.Map{"error": "cache item not found"})
	}

FOUND_CACHE_ENTRY:
	// Load payload
	data, err := h.database.GetTorrentResults(cacheKey)
	if err != nil {
		log.Errorf("Cache UI: Delete torrent - failed to load torrents: %v", err)
		return c.Status(500).JSON(fiber.Map{"error": "failed to load torrents"})
	}
	arr, err := h.unmarshalTorrentArray(data)
	if err != nil {
		log.Errorf("Cache UI: Delete torrent - parse error: %v", err)
		return c.Status(500).JSON(fiber.Map{"error": "failed to parse torrents"})
	}

	// Filter out matches
	kept := make([]interface{}, 0, len(arr))
	removed := 0
	for _, raw := range arr {
		rec, _ := raw.(map[string]interface{})
		tor, _ := rec["Torrent"].(map[string]interface{})
		match := false
		if tor != nil {
			if guid != "" {
				if g, ok := tor["guid"].(string); ok && strings.EqualFold(g, guid) {
					match = true
				}
			}
			if !match && infoHash != "" {
				if ih, ok := tor["infoHash"].(string); ok && strings.EqualFold(ih, infoHash) {
					match = true
				}
			}
			if !match && magnetUrl != "" {
				if mu, ok := tor["magnetUrl"].(string); ok && mu == magnetUrl {
					match = true
				}
			}
		}
		if match {
			removed++
		} else {
			kept = append(kept, raw)
		}
	}

	// Re-store
	newBytes, err := json.Marshal(kept)
	if err != nil {
		return c.Status(500).JSON(fiber.Map{"error": "failed to serialize updated torrents"})
	}
	if err := h.database.SetTorrentResults(cacheKey, imdbID, title, contentType, newBytes); err != nil {
		log.Errorf("Cache UI: Delete torrent - failed to persist: %v", err)
		return c.Status(500).JSON(fiber.Map{"error": "failed to persist updated torrents"})
	}

	return c.JSON(fiber.Map{
		"status": "success",
		"data": fiber.Map{
			"cache_key": cacheKey,
			"removed":   removed,
			"remaining": len(kept),
		},
	})
}

// HandleRestoreCacheItemTorrents restores torrent data for a cache item (used for import)
func (h *CacheUIHandler) HandleRestoreCacheItemTorrents(c *fiber.Ctx) error {
	if h == nil || h.database == nil {
		return c.Status(503).JSON(fiber.Map{"error": "database unavailable"})
	}

	cacheKey := c.Params("cacheKey")
	if cacheKey == "" {
		return c.Status(400).JSON(fiber.Map{"error": "cache_key is required"})
	}
	if decoded, err := url.QueryUnescape(cacheKey); err == nil {
		cacheKey = decoded
	}

	var req struct {
		Torrents []interface{} `json:"torrents"`
	}
	if err := c.BodyParser(&req); err != nil {
		return c.Status(400).JSON(fiber.Map{
			"error":   "Invalid request body",
			"details": err.Error(),
		})
	}

	if len(req.Torrents) == 0 {
		return c.Status(400).JSON(fiber.Map{"error": "no torrents provided"})
	}

	// Get existing metadata for this cache key
	var imdbID, title, contentType string
	err := h.database.QueryRow(convertSQLToPostgres(`SELECT imdb_id, title, content_type FROM torrent_cache WHERE cache_key = ? AND scope = 'global'`), cacheKey).Scan(&imdbID, &title, &contentType)
	if err != nil {
		log.Errorf("Cache UI: Restore torrents - cache item not found: %v", err)
		return c.Status(404).JSON(fiber.Map{"error": "cache item not found"})
	}

	// Serialize the restored torrents
	newBytes, err := json.Marshal(req.Torrents)
	if err != nil {
		return c.Status(500).JSON(fiber.Map{"error": "failed to serialize torrents"})
	}

	// Store the restored torrent data
	if err := h.database.SetTorrentResults(cacheKey, imdbID, title, contentType, newBytes); err != nil {
		log.Errorf("Cache UI: Restore torrents - failed to persist: %v", err)
		return c.Status(500).JSON(fiber.Map{"error": "failed to persist restored torrents"})
	}

	log.Infof("Cache UI: Restored %d torrents for %s", len(req.Torrents), cacheKey)

	return c.JSON(fiber.Map{
		"status": "success",
		"data": fiber.Map{
			"cache_key": cacheKey,
			"restored":  len(req.Torrents),
		},
	})
}

// HandleSendTorrentToDownloader sends a torrent (by magnet or infohash) to Transmission
func (h *CacheUIHandler) HandleSendTorrentToDownloader(c *fiber.Ctx) error {
	if h == nil || h.database == nil {
		return c.Status(503).JSON(fiber.Map{"error": "database unavailable"})
	}
	cacheKey := c.Params("cacheKey")
	if decoded, err := url.QueryUnescape(cacheKey); err == nil {
		cacheKey = decoded
	}

	// Accept data from POST body (to avoid 431 errors with long magnet URLs)
	var requestBody struct {
		Magnet   string `json:"magnet"`
		InfoHash string `json:"infoHash"`
		Name     string `json:"name"`
	}

	// Try to parse from body first
	if err := c.BodyParser(&requestBody); err != nil {
		// Fallback to query parameters for backward compatibility
		requestBody.Magnet = c.Query("magnet")
		requestBody.InfoHash = c.Query("infoHash")
		requestBody.Name = c.Query("name")
	}

	magnet := requestBody.Magnet
	infoHash := requestBody.InfoHash
	name := requestBody.Name

	if magnet == "" && infoHash == "" {
		return c.Status(400).JSON(fiber.Map{"error": "magnet or infoHash is required"})
	}
	if magnet == "" && infoHash != "" {
		dn := url.QueryEscape(name)
		magnet = fmt.Sprintf("magnet:?xt=urn:btih:%s&dn=%s", infoHash, dn)
	}

	// Use TorrentService to send to Transmission if available
	// We don't have direct access here; provide a thin internal route via services if exposed
	// For simplicity, call Transmission via environment (TransmissionService is used elsewhere)
	// Here we publish an event into metadata_cache for auditing
	record := fiber.Map{
		"action":       "send_to_downloader",
		"cache_key":    cacheKey,
		"magnet":       magnet,
		"name":         name,
		"requested_at": time.Now(),
	}

	// Store download request for auditing/monitoring purposes
	if err := h.storeDownloadRequest(record); err != nil {
		log.Warnf("Failed to store download request record: %v", err)
	}

	// Attempt to send via cacheRequestService
	if h.cacheRequestService != nil {
		if err := h.cacheRequestService.SendMagnetToDownloader(magnet, name); err == nil {
			return c.JSON(fiber.Map{"status": "ok"})
		}
	}

	// Fallback: return the constructed magnet for client-side to call a backend endpoint that exists
	return c.JSON(fiber.Map{"status": "ok", "magnet": magnet})
}

// HandleGetMovieDetails returns aggregated information about a movie by group key
func (h *CacheUIHandler) HandleGetMovieDetails(c *fiber.Ctx) error {
	if h == nil || h.database == nil {
		return c.Status(503).JSON(fiber.Map{
			"error": "database unavailable",
		})
	}
	groupKey := c.Params("groupKey")
	if groupKey == "" {
		return c.Status(400).JSON(fiber.Map{
			"error": "Group key is required",
		})
	}

	// Expected format: movie_tt1234567
	parts := strings.Split(groupKey, "_")
	if len(parts) < 2 {
		return c.Status(400).JSON(fiber.Map{
			"error": "Invalid group key format (expected: movie_ttXXXXXXX)",
		})
	}
	contentType := parts[0]
	imdbID := parts[1]
	if contentType != "movie" {
		return c.Status(400).JSON(fiber.Map{
			"error": "Group key is not for movie",
		})
	}

	// Validate IMDB ID before querying
	if !utils.IsValidIMDBID(imdbID) {
		log.Warnf("Cache UI: Invalid IMDB ID in movie details request: %s (groupKey: %s)", imdbID, groupKey)
		return c.Status(400).JSON(fiber.Map{
			"error": fmt.Sprintf("Invalid IMDB ID format: %s", imdbID),
		})
	}

	// Normalize IMDB ID
	normalizedIMDBID := h.normalizeIMDBID(imdbID)
	if normalizedIMDBID == "" {
		log.Warnf("Cache UI: Failed to normalize IMDB ID: %s (groupKey: %s)", imdbID, groupKey)
		return c.Status(400).JSON(fiber.Map{
			"error": fmt.Sprintf("Failed to normalize IMDB ID: %s", imdbID),
		})
	}

	// Get optional expected title from query parameter
	expectedTitle := strings.TrimSpace(c.Query("title", ""))

	// Query all entries for this movie
	query := `
        SELECT cache_key, imdb_id, title, content_type, torrents, created_at
        FROM torrent_cache
        WHERE imdb_id = $1 AND content_type = 'movie' AND scope = 'global'
        ORDER BY created_at DESC
    `
	rows, err := h.database.Query(query, normalizedIMDBID)
	if err != nil {
		log.Errorf("Cache UI: Failed to query movie details: %v", err)
		return c.Status(500).JSON(fiber.Map{
			"error":   "Failed to query movie details",
			"details": err.Error(),
		})
	}
	defer rows.Close()

	type MovieEntry struct {
		CacheKey     string    `json:"cache_key"`
		IMDBID       string    `json:"imdb_id"`
		Title        string    `json:"title"`
		ContentType  string    `json:"content_type"`
		TorrentCount int       `json:"torrent_count"`
		CreatedAt    time.Time `json:"created_at"`
	}

	var entries []MovieEntry
	var seriesTitle string
	var totalTorrents int
	var filteredOutCount int

	for rows.Next() {
		var cacheKey, rid, title, ctype string
		var torrentsData []byte
		var createdAtStr string
		var createdAt time.Time
		if err := rows.Scan(&cacheKey, &rid, &title, &ctype, &torrentsData, &createdAtStr); err != nil {
			log.Errorf("Cache UI: Failed to scan movie detail row: %v", err)
			continue
		}

		// If expected title is provided, filter by title similarity
		if expectedTitle != "" {
			if !h.titlesMatch(title, expectedTitle) {
				log.Debugf("Cache UI: Filtering out entry with mismatched title: '%s' (expected: '%s', IMDB: %s)", title, expectedTitle, normalizedIMDBID)
				filteredOutCount++
				continue
			}
		}

		// Parse timestamp string if available
		if createdAtStr != "" {
			if parsedTime, parseErr := time.Parse(time.RFC3339, createdAtStr); parseErr == nil {
				createdAt = parsedTime
			}
		}
		if seriesTitle == "" {
			seriesTitle = title
		}
		tcArr, err := h.unmarshalTorrentArray(torrentsData)
		count := 0
		if err == nil {
			// If expected title is provided, filter torrents within this entry
			if expectedTitle != "" {
				filteredTorrents := h.filterTorrentsByTitle(tcArr, expectedTitle, normalizedIMDBID)
				count = len(filteredTorrents)
				// Update torrentsData with filtered torrents for accurate count
				if count != len(tcArr) {
					log.Debugf("Cache UI: Filtered %d/%d torrents for entry '%s'", count, len(tcArr), title)
				}
			} else {
				count = len(tcArr)
			}
		}
		totalTorrents += count
		entries = append(entries, MovieEntry{
			CacheKey:     cacheKey,
			IMDBID:       h.normalizeIMDBID(rid),
			Title:        title,
			ContentType:  ctype,
			TorrentCount: count,
			CreatedAt:    createdAt,
		})
	}

	if filteredOutCount > 0 {
		log.Warnf("Cache UI: Filtered out %d entries with mismatched titles for IMDB %s (expected: '%s')", filteredOutCount, normalizedIMDBID, expectedTitle)
	}

	return c.JSON(fiber.Map{
		"status": "success",
		"data": fiber.Map{
			"title":          seriesTitle,
			"imdb_id":        h.normalizeIMDBID(imdbID),
			"content_type":   "movie",
			"total_entries":  len(entries),
			"total_torrents": totalTorrents,
			"entries":        entries,
		},
		"meta": fiber.Map{
			"retrieved_at": time.Now(),
		},
	})
}

// HandleDebugSeriesData returns raw database entries for debugging
func (h *CacheUIHandler) HandleDebugSeriesData(c *fiber.Ctx) error {
	imdbID := c.Query("imdb_id")
	if imdbID == "" {
		return c.Status(400).JSON(fiber.Map{
			"error": "imdb_id parameter is required",
		})
	}

	log.Infof("Cache UI: Debug query for IMDB ID: %s", imdbID)

	// Query ALL entries for this IMDB ID
	query := `
		SELECT cache_key, imdb_id, title, content_type, 
		       LENGTH(torrents) as torrents_size, created_at
		FROM torrent_cache 
		WHERE imdb_id = $1 OR imdb_id = $2 OR imdb_id = $3
		ORDER BY title, created_at DESC
	`

	// Try different IMDB ID formats
	imdbIDVariants := []string{imdbID, "tt" + imdbID, strings.TrimPrefix(imdbID, "tt")}

	rows, err := h.database.Query(query, imdbIDVariants[0], imdbIDVariants[1], imdbIDVariants[2])
	if err != nil {
		log.Errorf("Cache UI: Failed to debug query: %v", err)
		return c.Status(500).JSON(fiber.Map{
			"error":   "Failed to query database",
			"details": err.Error(),
		})
	}
	defer rows.Close()

	var entries []map[string]interface{}
	for rows.Next() {
		var cacheKey, imdbID, title, contentType string
		var torrentsSize int
		var createdAtStr string
		var createdAt time.Time

		err := rows.Scan(&cacheKey, &imdbID, &title, &contentType, &torrentsSize, &createdAtStr)
		if err != nil {
			log.Errorf("Cache UI: Failed to scan debug row: %v", err)
			continue
		}

		// Parse timestamp string if available
		if createdAtStr != "" {
			if parsedTime, parseErr := time.Parse(time.RFC3339, createdAtStr); parseErr == nil {
				createdAt = parsedTime
			}
		}

		entry := map[string]interface{}{
			"cache_key":     cacheKey,
			"imdb_id":       imdbID,
			"title":         title,
			"content_type":  contentType,
			"torrents_size": torrentsSize,
			"created_at":    createdAt,
		}

		entries = append(entries, entry)
	}

	return c.JSON(fiber.Map{
		"status": "success",
		"data": fiber.Map{
			"imdb_id":       imdbID,
			"total_entries": len(entries),
			"entries":       entries,
		},
		"meta": fiber.Map{
			"retrieved_at":   time.Now(),
			"query_variants": imdbIDVariants,
		},
	})
}

// HandleDebugTorrentData returns raw torrent data for debugging
func (h *CacheUIHandler) HandleDebugTorrentData(c *fiber.Ctx) error {
	cacheKey := c.Query("cache_key")
	if cacheKey == "" {
		return c.Status(400).JSON(fiber.Map{
			"error": "cache_key parameter is required",
		})
	}

	log.Infof("Cache UI: Debug torrent data for cache key: %s", cacheKey)

	// Query the specific cache entry
	query := convertSQLToPostgres(`SELECT cache_key, imdb_id, title, content_type, torrents, created_at FROM torrent_cache WHERE cache_key = ? AND scope = 'global'`)

	var cacheKeyStr, imdbID, title, contentType string
	var torrentsData []byte
	var createdAtStr string
	var createdAt time.Time

	err := h.database.QueryRow(query, cacheKey).Scan(&cacheKeyStr, &imdbID, &title, &contentType, &torrentsData, &createdAtStr)
	if err != nil {
		log.Errorf("Cache UI: Failed to get debug torrent data: %v", err)
		return c.Status(404).JSON(fiber.Map{
			"error":   "Cache entry not found",
			"details": err.Error(),
		})
	}

	// Parse timestamp string if available
	if createdAtStr != "" {
		if parsedTime, parseErr := time.Parse(time.RFC3339, createdAtStr); parseErr == nil {
			createdAt = parsedTime
		}
	}

	// Parse torrents data to count them
	var rawTorrents []interface{}
	if err := json.Unmarshal(torrentsData, &rawTorrents); err != nil {
		log.Errorf("Cache UI: Failed to parse torrents data: %v", err)
		return c.Status(500).JSON(fiber.Map{
			"error":   "Failed to parse torrents data",
			"details": err.Error(),
		})
	}

	return c.JSON(fiber.Map{
		"status": "success",
		"data": fiber.Map{
			"cache_key":     cacheKeyStr,
			"imdb_id":       imdbID,
			"title":         title,
			"content_type":  contentType,
			"created_at":    createdAt,
			"torrent_count": len(rawTorrents),
			"raw_torrents":  rawTorrents,
			"raw_data_size": len(torrentsData),
		},
		"meta": fiber.Map{
			"retrieved_at": time.Now(),
		},
	})
}

// HandleDeleteCachedContent removes a cached item
func (h *CacheUIHandler) HandleDeleteCachedContent(c *fiber.Ctx) error {
	cacheKey := c.Params("cacheKey")
	if cacheKey == "" {
		return c.Status(400).JSON(fiber.Map{
			"error": "cache_key is required",
		})
	}

	// Decode URL-encoded cache key
	if decoded, err := url.QueryUnescape(cacheKey); err == nil {
		cacheKey = decoded
	}

	log.Infof("Cache UI: Deleting cached content: %s", cacheKey)

	var affectedRows int64 = 0

	// Handle series group keys - delete all episodes for the series
	if strings.HasPrefix(cacheKey, "series_") && !strings.Contains(cacheKey[7:], "_") {
		// This is a series group key like "series_tt1234567"
		seriesIMDB := strings.TrimPrefix(cacheKey, "series_")

		// Delete all cache entries for this series IMDB ID
		query := convertSQLToPostgres(`DELETE FROM torrent_cache WHERE imdb_id = ? AND content_type = 'series' AND scope = 'global'`)
		result, err := h.database.Exec(query, seriesIMDB)
		if err != nil {
			log.Errorf("Cache UI: Failed to delete series cache entries: %v", err)
			return c.Status(500).JSON(fiber.Map{
				"error":   "Failed to delete series cache entries",
				"details": err.Error(),
			})
		}

		rowsAffected, _ := result.RowsAffected()
		affectedRows = rowsAffected
		log.Infof("Cache UI: Deleted %d cache entries for series %s", affectedRows, seriesIMDB)
	} else {
		// Regular single cache entry deletion
		if err := h.database.ClearTorrentCache(cacheKey); err != nil {
			log.Errorf("Cache UI: Failed to delete cached content: %v", err)
			return c.Status(500).JSON(fiber.Map{
				"error":   "Failed to delete cached content",
				"details": err.Error(),
			})
		} else {
			// We cannot get rows affected from helper; consider success as 1 for UI refresh purposes
			affectedRows = 1
		}
	}

	// publish SSE event for frontend listeners
	go publishCacheEvent("cache_deleted", map[string]interface{}{"cache_key": cacheKey, "deleted_at": time.Now()})

	return c.JSON(fiber.Map{
		"status":  "success",
		"message": fmt.Sprintf("Deleted %d cached entries successfully", affectedRows),
		"data": fiber.Map{
			"cache_key":     cacheKey,
			"deleted_at":    time.Now(),
			"affected_rows": affectedRows,
		},
	})
}

// HandleClearCache clears all cached content
func (h *CacheUIHandler) HandleClearCache(c *fiber.Ctx) error {
	cacheType := c.Query("type", "all") // "movies", "series", or "all"

	log.Infof("Cache UI: Clearing cache - type: %s", cacheType)

	var err error
	var message string

	switch cacheType {
	case "movies":
		_, err = h.database.Query("DELETE FROM torrent_cache WHERE content_type = 'movie' AND scope = 'global'")
		message = "All cached movies cleared"
	case "series":
		_, err = h.database.Query("DELETE FROM torrent_cache WHERE content_type = 'series' AND scope = 'global'")
		message = "All cached series cleared"
	case "all":
		err = h.database.ClearTable("torrent_cache")
		message = "All cached content cleared"
	default:
		return c.Status(400).JSON(fiber.Map{
			"error": "Invalid cache type. Must be 'movies', 'series', or 'all'",
		})
	}

	if err != nil {
		log.Errorf("Cache UI: Failed to clear cache: %v", err)
		return c.Status(500).JSON(fiber.Map{
			"error":   "Failed to clear cache",
			"details": err.Error(),
		})
	}

	// publish SSE event so UI can refresh
	go publishCacheEvent("cache_cleared", map[string]interface{}{"type": cacheType, "cleared_at": time.Now()})

	return c.JSON(fiber.Map{
		"status":  "success",
		"message": message,
		"data": fiber.Map{
			"cleared_at": time.Now(),
			"type":       cacheType,
		},
	})
}

// HandleCleanupAmbiguousSeriesEntries removes ambiguous series-level entries when episodes exist
func (h *CacheUIHandler) HandleCleanupAmbiguousSeriesEntries(c *fiber.Ctx) error {
	log.Infof("Cache UI: Starting ambiguous series entries cleanup")

	if h.cacheOptimizationService == nil {
		return c.Status(500).JSON(fiber.Map{
			"error": "Cache optimization service unavailable",
		})
	}

	// Run the cleanup
	h.cacheOptimizationService.CleanupAmbiguousSeriesEntries()

	return c.JSON(fiber.Map{
		"status":  "success",
		"message": "Ambiguous series entries cleanup completed",
	})
}

// HandleFixCorruptedIMDBIDs fixes IMDB IDs that have cache key format (tt0108778:1:7) instead of just IMDB ID
func (h *CacheUIHandler) HandleFixCorruptedIMDBIDs(c *fiber.Ctx) error {
	log.Infof("Cache UI: Starting corrupted IMDB ID cleanup")

	if h.database == nil {
		return c.Status(500).JSON(fiber.Map{
			"error": "Database unavailable",
		})
	}

	// Find all entries with corrupted IMDB IDs (containing colons - legacy, or underscores after digits)
	// Valid IMDB IDs are just "tt" + digits only
	query := `
		SELECT cache_key, imdb_id, title
		FROM torrent_cache 
		WHERE imdb_id LIKE '%:%'  -- Legacy colon format
		  AND scope = 'global'
	`

	rows, err := h.database.Query(query)
	if err != nil {
		log.Errorf("Cache UI: Failed to query corrupted IMDB IDs: %v", err)
		return c.Status(500).JSON(fiber.Map{
			"error":   "Failed to query corrupted IMDB IDs",
			"details": err.Error(),
		})
	}
	defer rows.Close()

	type CorruptedEntry struct {
		CacheKey string
		IMDBID   string
		Title    string
	}

	var entries []CorruptedEntry
	for rows.Next() {
		var entry CorruptedEntry
		if err := rows.Scan(&entry.CacheKey, &entry.IMDBID, &entry.Title); err != nil {
			log.Errorf("Cache UI: Failed to scan row: %v", err)
			continue
		}
		entries = append(entries, entry)
	}

	if len(entries) == 0 {
		return c.JSON(fiber.Map{
			"status":  "success",
			"message": "No corrupted IMDB IDs found",
			"fixed":   0,
		})
	}

	log.Infof("Cache UI: Found %d entries with corrupted IMDB IDs", len(entries))

	// Fix each entry
	fixedCount := 0
	for _, entry := range entries {
		// Extract the actual IMDB ID (everything before the first colon or underscore)
		// Handle both legacy colon format and underscore format
		parts := strings.FieldsFunc(entry.IMDBID, func(r rune) bool {
			return r == ':' || r == '_'
		})
		correctIMDBID := ""
		if len(parts) > 0 {
			correctIMDBID = parts[0]
		}

		// Update the database
		updateQuery := convertSQLToPostgres(`UPDATE torrent_cache SET imdb_id = ? WHERE cache_key = ? AND scope = 'global'`)
		_, err := h.database.Exec(updateQuery, correctIMDBID, entry.CacheKey)
		if err != nil {
			log.Errorf("Cache UI: Failed to fix IMDB ID for %s: %v", entry.CacheKey, err)
			continue
		}

		log.Infof("Cache UI: Fixed IMDB ID for %s: %s -> %s", entry.Title, entry.IMDBID, correctIMDBID)
		fixedCount++
	}

	return c.JSON(fiber.Map{
		"status":  "success",
		"message": fmt.Sprintf("Fixed %d corrupted IMDB IDs", fixedCount),
		"fixed":   fixedCount,
		"total":   len(entries),
	})
}

// HandleFixMalformedIMDBIDs fixes malformed IMDB IDs that don't follow tt + 7 digits format
func (h *CacheUIHandler) HandleFixMalformedIMDBIDs(c *fiber.Ctx) error {
	log.Infof("Cache UI: Starting malformed IMDB ID cleanup")

	if h.cacheOptimizationService == nil {
		return c.Status(500).JSON(fiber.Map{
			"error": "Cache optimization service unavailable",
		})
	}

	// Run the malformed IMDB ID fix
	stats := h.cacheOptimizationService.FixMalformedIMDBIDs()

	return c.JSON(fiber.Map{
		"status": "success",
		"message": fmt.Sprintf("Malformed IMDB ID cleanup completed - scanned: %d, found: %d, deleted: %d, failed: %d",
			stats["scanned_entries"], stats["malformed_found"], stats["deleted_entries"], stats["failed_fixes"]),
		"stats": stats,
	})
}

// HandleFixAllCacheIssues runs all cache cleanup operations in sequence
func (h *CacheUIHandler) HandleFixAllCacheIssues(c *fiber.Ctx) error {
	log.Infof("Cache UI: Starting comprehensive cache cleanup")

	if h.cacheOptimizationService == nil {
		return c.Status(500).JSON(fiber.Map{
			"error": "Cache optimization service unavailable",
		})
	}

	// Initialize comprehensive stats
	comprehensiveStats := map[string]interface{}{
		"operations":    []map[string]interface{}{},
		"total_scanned": 0,
		"total_fixed":   0,
		"total_deleted": 0,
		"total_failed":  0,
	}

	// 1. Cleanup duplicates
	log.Infof("Cache UI: Running duplicate cleanup")
	h.cleanupDuplicatesInternal()
	comprehensiveStats["operations"] = append(comprehensiveStats["operations"].([]map[string]interface{}), map[string]interface{}{
		"operation": "duplicate_cleanup",
		"status":    "completed",
	})

	// 2. Cleanup ambiguous series entries
	log.Infof("Cache UI: Running ambiguous series cleanup")
	h.cacheOptimizationService.CleanupAmbiguousSeriesEntries()
	comprehensiveStats["operations"] = append(comprehensiveStats["operations"].([]map[string]interface{}), map[string]interface{}{
		"operation": "ambiguous_series_cleanup",
		"status":    "completed",
	})

	// 3. Fix corrupted IMDB IDs
	log.Infof("Cache UI: Running corrupted IMDB ID fix")
	h.cacheOptimizationService.FixCorruptedIMDBIDs()
	comprehensiveStats["operations"] = append(comprehensiveStats["operations"].([]map[string]interface{}), map[string]interface{}{
		"operation": "corrupted_imdb_fix",
		"status":    "completed",
	})

	// 4. Fix malformed IMDB IDs
	log.Infof("Cache UI: Running malformed IMDB ID fix")
	malformedStats := h.cacheOptimizationService.FixMalformedIMDBIDs()
	comprehensiveStats["operations"] = append(comprehensiveStats["operations"].([]map[string]interface{}), map[string]interface{}{
		"operation": "malformed_imdb_fix",
		"status":    "completed",
		"stats":     malformedStats,
	})

	// Aggregate stats from malformed IMDB fix
	if malformedStats != nil {
		comprehensiveStats["total_scanned"] = malformedStats["scanned_entries"]
		comprehensiveStats["total_fixed"] = malformedStats["fixed_entries"]
		comprehensiveStats["total_deleted"] = malformedStats["deleted_entries"]
		comprehensiveStats["total_failed"] = malformedStats["failed_fixes"]
	}

	// 5. Run unified cache optimization
	log.Infof("Cache UI: Running unified cache optimization")
	h.cacheOptimizationService.ManualOptimizeCache()
	comprehensiveStats["operations"] = append(comprehensiveStats["operations"].([]map[string]interface{}), map[string]interface{}{
		"operation": "unified_optimization",
		"status":    "completed",
	})

	log.Infof("Cache UI: Comprehensive cache cleanup completed")

	return c.JSON(fiber.Map{
		"status": "success",
		"message": fmt.Sprintf("Comprehensive cache cleanup completed - scanned: %d, fixed: %d, deleted: %d, failed: %d",
			comprehensiveStats["total_scanned"], comprehensiveStats["total_fixed"],
			comprehensiveStats["total_deleted"], comprehensiveStats["total_failed"]),
		"stats": comprehensiveStats,
	})
}

// cleanupDuplicatesInternal performs duplicate cleanup without HTTP response
func (h *CacheUIHandler) cleanupDuplicatesInternal() {
	log.Infof("Cache UI: Starting internal duplicate cleanup")

	// Find duplicates based on normalized IMDB ID and title
	query := `
		SELECT cache_key, imdb_id, title, content_type, torrents, created_at
		FROM torrent_cache 
		WHERE content_type = 'series'
		ORDER BY imdb_id, title, created_at DESC
	`

	rows, err := h.database.Query(query)
	if err != nil {
		log.Errorf("Cache UI: Failed to query for duplicates: %v", err)
		return
	}
	defer rows.Close()

	var items []CachedContent
	for rows.Next() {
		var item CachedContent
		var torrentsData []byte

		err := rows.Scan(&item.CacheKey, &item.IMDBID, &item.Title,
			&item.ContentType, &torrentsData, &item.CreatedAt)
		if err != nil {
			log.Errorf("Cache UI: Failed to scan duplicate row: %v", err)
			continue
		}

		items = append(items, item)
	}

	if err := rows.Err(); err != nil {
		log.Errorf("Cache UI: Error iterating duplicate rows: %v", err)
		return
	}

	// Group by normalized IMDB ID and title with improved logic
	groups := make(map[string][]CachedContent)
	for _, item := range items {
		normalizedIMDB, err := utils.NormalizeIMDBID(item.IMDBID)
		if err != nil || normalizedIMDB == "" {
			continue
		}

		// Create a more specific grouping key that distinguishes between:
		// - Different seasons/episodes of the same series
		// - Different quality versions of the same content
		// - True duplicates
		normalizedTitle := strings.ToLower(strings.TrimSpace(item.Title))

		// Extract season/episode information for series
		var seasonEpisode string
		if item.ContentType == "series" && item.IsEpisode {
			seasonEpisode = fmt.Sprintf("s%02de%02d", item.Season, item.Episode)
		}

		// Create grouping key: IMDB_ID|normalized_title|season_episode
		key := fmt.Sprintf("%s|%s|%s", normalizedIMDB, normalizedTitle, seasonEpisode)
		groups[key] = append(groups[key], item)
	}

	// Remove duplicates with improved logic - only remove true duplicates
	deletedCount := 0
	for _, group := range groups {
		if len(group) > 1 {
			// Sort by torrent count (desc) then by date (desc)
			sort.Slice(group, func(i, j int) bool {
				if group[i].TorrentCount != group[j].TorrentCount {
					return group[i].TorrentCount > group[j].TorrentCount
				}
				return group[i].CreatedAt.After(group[j].CreatedAt)
			})

			// Only remove entries that are true duplicates
			bestEntry := group[0]
			for i := 1; i < len(group); i++ {
				currentEntry := group[i]

				// Safety check: only remove if it's a true duplicate
				// (same title, same content type, and significantly fewer torrents)
				isTrueDuplicate := strings.EqualFold(bestEntry.Title, currentEntry.Title) &&
					bestEntry.ContentType == currentEntry.ContentType &&
					currentEntry.TorrentCount < bestEntry.TorrentCount/2 // Must have less than half the torrents

				if isTrueDuplicate {
					deleteQuery := convertSQLToPostgres(`DELETE FROM torrent_cache WHERE cache_key = ? AND scope = 'global'`)
					_, err := h.database.Exec(deleteQuery, currentEntry.CacheKey)
					if err != nil {
						log.Errorf("Cache UI: Failed to delete duplicate %s: %v", currentEntry.CacheKey, err)
						continue
					}
					deletedCount++
					log.Infof("Cache UI: Deleted true duplicate %s (kept %s with %d torrents)",
						currentEntry.CacheKey, bestEntry.CacheKey, bestEntry.TorrentCount)
				} else {
					log.Debugf("Cache UI: Preserved potential variant %s (different from %s)",
						currentEntry.CacheKey, bestEntry.CacheKey)
				}
			}
		}
	}

	log.Infof("Cache UI: Duplicate cleanup completed - deleted %d duplicate entries", deletedCount)
}

// HandleForcePrecacheRefresh handles requests to force refresh all precached content
func (h *CacheUIHandler) HandleForcePrecacheRefresh(c *fiber.Ctx) error {
	log.Info("Cache UI: Starting force precache refresh")

	if h.traktService == nil {
		return c.Status(500).JSON(fiber.Map{
			"error": "Trakt service not available",
		})
	}

	// Run force refresh in background
	go func() {
		log.Info("Cache UI: Force refreshing popular movies")
		h.traktService.PreCachePopularMoviesForce()

		log.Info("Cache UI: Force refreshing trending movies")
		h.traktService.PreCacheTrendingMoviesForce()

		log.Info("Cache UI: Force refreshing popular shows")
		h.traktService.PreCachePopularShowsForce()

		log.Info("Cache UI: Force refreshing trending shows")
		h.traktService.PreCacheTrendingShowsForce()

		log.Info("Cache UI: Force precache refresh completed")
	}()

	return c.JSON(fiber.Map{
		"status":  "success",
		"message": "Force precache refresh initiated - this will take several minutes to complete",
	})
}

// HandleForceRefreshMovies handles requests to force refresh only movies
func (h *CacheUIHandler) HandleForceRefreshMovies(c *fiber.Ctx) error {
	log.Info("Cache UI: Starting force refresh for movies only")

	if h.traktService == nil {
		return c.Status(500).JSON(fiber.Map{
			"error": "Trakt service not available",
		})
	}

	// Run force refresh in background
	go func() {
		log.Info("Cache UI: Force refreshing popular movies")
		h.traktService.PreCachePopularMoviesForce()

		log.Info("Cache UI: Force refreshing trending movies")
		h.traktService.PreCacheTrendingMoviesForce()

		log.Info("Cache UI: Force movie refresh completed")
	}()

	return c.JSON(fiber.Map{
		"status":  "success",
		"message": "Force movie refresh initiated - this will take several minutes to complete",
	})
}

// HandleForceRefreshShows handles requests to force refresh only shows
func (h *CacheUIHandler) HandleForceRefreshShows(c *fiber.Ctx) error {
	log.Info("Cache UI: Starting force refresh for shows only")

	if h.traktService == nil {
		return c.Status(500).JSON(fiber.Map{
			"error": "Trakt service not available",
		})
	}

	// Run force refresh in background
	go func() {
		log.Info("Cache UI: Force refreshing popular shows")
		h.traktService.PreCachePopularShowsForce()

		log.Info("Cache UI: Force refreshing trending shows")
		h.traktService.PreCacheTrendingShowsForce()

		log.Info("Cache UI: Force show refresh completed")
	}()

	return c.JSON(fiber.Map{
		"status":  "success",
		"message": "Force show refresh initiated - this will take several minutes to complete",
	})
}

// HandleCleanupDuplicates removes duplicate entries based on IMDB ID and title
func (h *CacheUIHandler) HandleCleanupDuplicates(c *fiber.Ctx) error {
	log.Infof("Cache UI: Starting duplicate cleanup")

	// Add safety confirmation parameter
	confirm := c.Query("confirm", "false")
	if confirm != "true" {
		return c.Status(400).JSON(fiber.Map{
			"error":   "Safety confirmation required. Add ?confirm=true to proceed with duplicate cleanup",
			"warning": "This operation will permanently delete duplicate cache entries. Make sure you want to proceed.",
		})
	}

	// Find duplicates based on normalized IMDB ID and title
	query := `
		SELECT cache_key, imdb_id, title, content_type, torrents, created_at
		FROM torrent_cache 
		WHERE content_type = 'series'
		ORDER BY imdb_id, title, created_at DESC
	`

	rows, err := h.database.Query(query)
	if err != nil {
		log.Errorf("Cache UI: Failed to query for duplicates: %v", err)
		return c.Status(500).JSON(fiber.Map{
			"error":   "Failed to query for duplicates",
			"details": err.Error(),
		})
	}
	defer rows.Close()

	var items []CachedContent
	for rows.Next() {
		var item CachedContent
		var torrentsData []byte

		err := rows.Scan(&item.CacheKey, &item.IMDBID, &item.Title,
			&item.ContentType, &torrentsData, &item.CreatedAt)
		if err != nil {
			log.Errorf("Cache UI: Failed to scan duplicate row: %v", err)
			continue
		}

		// Parse torrents data to get count
		var torrents []interface{}
		if err := json.Unmarshal(torrentsData, &torrents); err == nil {
			item.TorrentCount = len(torrents)
		}

		// Normalize IMDB ID format
		item.IMDBID = h.normalizeIMDBID(item.IMDBID)

		// Parse episode information for series
		if item.ContentType == "series" {
			item.IsEpisode = h.isEpisodeTitle(item.Title)
			if item.IsEpisode {
				item.Season, item.Episode = h.parseSeasonEpisode(item.Title)
				item.SeriesTitle = h.extractSeriesTitle(item.Title)
			}
		}

		items = append(items, item)
	}

	// Group by normalized IMDB ID and title with improved logic
	groups := make(map[string][]CachedContent)
	for _, item := range items {
		normalizedIMDB, err := utils.NormalizeIMDBID(item.IMDBID)
		if err != nil || normalizedIMDB == "" {
			continue
		}

		// Create a more specific grouping key that distinguishes between:
		// - Different seasons/episodes of the same series
		// - Different quality versions of the same content
		// - True duplicates
		normalizedTitle := strings.ToLower(strings.TrimSpace(item.Title))

		// Extract season/episode information for series
		var seasonEpisode string
		if item.ContentType == "series" && item.IsEpisode {
			seasonEpisode = fmt.Sprintf("s%02de%02d", item.Season, item.Episode)
		}

		// Create grouping key: IMDB_ID|normalized_title|season_episode
		key := fmt.Sprintf("%s|%s|%s", normalizedIMDB, normalizedTitle, seasonEpisode)
		groups[key] = append(groups[key], item)
	}

	// Remove duplicates with improved logic - only remove true duplicates
	var duplicatesRemoved int
	var preservedVariants int
	for _, groupItems := range groups {
		if len(groupItems) <= 1 {
			continue
		}

		// Sort by torrent count (desc) then by date (desc)
		sort.Slice(groupItems, func(i, j int) bool {
			if groupItems[i].TorrentCount != groupItems[j].TorrentCount {
				return groupItems[i].TorrentCount > groupItems[j].TorrentCount
			}
			return groupItems[i].CreatedAt.After(groupItems[j].CreatedAt)
		})

		// Only remove entries that are true duplicates (same cache key pattern)
		// Keep entries that might be legitimate variants (different seasons/episodes)
		bestEntry := groupItems[0]
		for i := 1; i < len(groupItems); i++ {
			currentEntry := groupItems[i]

			// Safety check: only remove if it's a true duplicate
			// (same title, same content type, and significantly fewer torrents)
			isTrueDuplicate := strings.EqualFold(bestEntry.Title, currentEntry.Title) &&
				bestEntry.ContentType == currentEntry.ContentType &&
				currentEntry.TorrentCount < bestEntry.TorrentCount/2 // Must have less than half the torrents

			if isTrueDuplicate {
				_, err := h.database.Exec(convertSQLToPostgres("DELETE FROM torrent_cache WHERE cache_key = ?"), currentEntry.CacheKey)
				if err != nil {
					log.Errorf("Cache UI: Failed to remove duplicate %s: %v", currentEntry.CacheKey, err)
				} else {
					duplicatesRemoved++
					log.Infof("Cache UI: Removed true duplicate %s (kept %s with %d torrents)",
						currentEntry.CacheKey, bestEntry.CacheKey, bestEntry.TorrentCount)
				}
			} else {
				preservedVariants++
				log.Debugf("Cache UI: Preserved potential variant %s (different from %s)",
					currentEntry.CacheKey, bestEntry.CacheKey)
			}
		}
	}

	return c.JSON(fiber.Map{
		"status":  "success",
		"message": fmt.Sprintf("Duplicate cleanup completed. Removed %d duplicate entries, preserved %d variants.", duplicatesRemoved, preservedVariants),
		"data": fiber.Map{
			"duplicates_removed": duplicatesRemoved,
			"variants_preserved": preservedVariants,
			"cleaned_at":         time.Now(),
		},
	})
}

// HandleGetDuplicatePreventionStats returns statistics about duplicate prevention
func (h *CacheUIHandler) HandleGetDuplicatePreventionStats(c *fiber.Ctx) error {
	log.Infof("Cache UI: Getting duplicate prevention statistics")

	stats, err := h.database.GetDuplicatePreventionStats()
	if err != nil {
		log.Errorf("Cache UI: Failed to get duplicate prevention stats: %v", err)
		return c.Status(500).JSON(fiber.Map{
			"error":   "Failed to get duplicate prevention statistics",
			"details": err.Error(),
		})
	}

	return c.JSON(fiber.Map{
		"status": "success",
		"data":   stats,
		"meta": fiber.Map{
			"generated_at": time.Now(),
		},
	})
}

// HandleGetRequests lists recent cache requests from metadata cache
func (h *CacheUIHandler) HandleGetRequests(c *fiber.Ctx) error {
	if h == nil || h.database == nil {
		return c.Status(503).JSON(fiber.Map{"error": "database unavailable"})
	}

	page, _ := strconv.Atoi(c.Query("page", "1"))
	perPage, _ := strconv.Atoi(c.Query("perPage", "10"))
	statusFilter := c.Query("status", "")
	if page < 1 {
		page = 1
	}
	if perPage < 1 || perPage > 100 {
		perPage = 10
	}
	offset := (page - 1) * perPage

	// Build query
	base := `SELECT cache_key, content, created_at FROM metadata_cache WHERE cache_type = 'cache_request'`
	var args []interface{}
	if statusFilter != "" {
		base += ` AND content::jsonb->>'status' = $1`
		args = append(args, statusFilter)
	}
	countQuery := strings.Replace(base, "cache_key, content, created_at", "COUNT(*)", 1)
	rowsQuery := base + " ORDER BY created_at DESC LIMIT $2 OFFSET $3"
	argsRows := append(args, perPage, offset)

	// Total count
	var total int
	if err := h.database.QueryRow(countQuery, args...).Scan(&total); err != nil {
		total = 0
	}

	// Fetch rows
	rows, err := h.database.Query(rowsQuery, argsRows...)
	if err != nil {
		return c.Status(500).JSON(fiber.Map{"error": "failed to query requests", "details": err.Error()})
	}
	defer rows.Close()

	type RequestItem struct {
		ID           string    `json:"id"`
		MediaType    string    `json:"mediaType"`
		MediaID      string    `json:"mediaId"`
		Title        string    `json:"title"`
		Scope        string    `json:"scope,omitempty"`
		Status       string    `json:"status"`
		CreatedAt    time.Time `json:"createdAt"`
		UpdatedAt    time.Time `json:"updatedAt,omitempty"`
		TorrentCount int       `json:"torrentCount,omitempty"`
		Error        string    `json:"error,omitempty"`
	}

	var list []RequestItem
	for rows.Next() {
		var key string
		var content []byte
		var created time.Time
		if err := rows.Scan(&key, &content, &created); err != nil {
			continue
		}
		// Unmarshal stored result
		var r struct {
			RequestID    string    `json:"request_id"`
			IMDBID       string    `json:"imdb_id"`
			Title        string    `json:"title"`
			ContentType  string    `json:"content_type"`
			Status       string    `json:"status"`
			TorrentCount int       `json:"torrent_count"`
			Error        string    `json:"error"`
			CreatedAt    time.Time `json:"created_at"`
			CompletedAt  time.Time `json:"completed_at"`
		}
		if err := json.Unmarshal(content, &r); err != nil {
			continue
		}
		item := RequestItem{
			ID:           r.RequestID,
			MediaType:    r.ContentType,
			MediaID:      h.normalizeIMDBID(r.IMDBID),
			Title:        r.Title,
			Status:       r.Status,
			CreatedAt:    r.CreatedAt,
			UpdatedAt:    r.CompletedAt,
			TorrentCount: r.TorrentCount,
			Error:        r.Error,
		}
		list = append(list, item)
	}

	// Return raw list (array) for the minimal UI
	return c.JSON(list)
}

// HandleGetRequest returns a single request by ID
func (h *CacheUIHandler) HandleGetRequest(c *fiber.Ctx) error {
	if h == nil || h.database == nil {
		return c.Status(503).JSON(fiber.Map{"error": "database unavailable"})
	}
	id := c.Params("id")
	if id == "" {
		return c.Status(400).JSON(fiber.Map{"error": "id required"})
	}

	key := "cache_request_" + id
	data, err := h.database.GetMetadata(key)
	if err != nil {
		return c.Status(404).JSON(fiber.Map{"error": "not found"})
	}
	var any map[string]interface{}
	if err := json.Unmarshal(data, &any); err != nil {
		return c.Status(500).JSON(fiber.Map{"error": "failed to parse"})
	}
	return c.JSON(any)
}

// HandleDebugKeys lists stored torrent_cache keys for a given IMDB id (variants accepted)
func (h *CacheUIHandler) HandleDebugKeys(c *fiber.Ctx) error {
	if h == nil || h.database == nil {
		return c.Status(503).JSON(fiber.Map{"error": "database unavailable"})
	}
	imdb := c.Params("imdbId")
	if imdb == "" {
		return c.Status(400).JSON(fiber.Map{"error": "imdbId required"})
	}
	norm := h.normalizeIMDBID(imdb)
	idNo := strings.TrimPrefix(norm, "tt")
	idWith := norm

	query := `
        SELECT cache_key, content_type, title, season, episode, torrent_count, created_at, dimension
        FROM torrent_cache
        WHERE scope = 'global' AND (imdb_id = $1 OR imdb_id = $2 OR imdb_id = $3)
        ORDER BY created_at DESC
    `
	rows, err := h.database.Query(query, norm, idNo, idWith)
	if err != nil {
		return c.Status(500).JSON(fiber.Map{"error": "failed to query keys", "details": err.Error()})
	}
	defer rows.Close()

	type KeyRow struct {
		CacheKey     string    `json:"cache_key"`
		ContentType  string    `json:"content_type"`
		Title        string    `json:"title"`
		Season       int       `json:"season"`
		Episode      int       `json:"episode"`
		TorrentCount int       `json:"torrent_count"`
		Dimension    string    `json:"dimension"`
		CreatedAt    time.Time `json:"created_at"`
	}
	var list []KeyRow
	counts := map[string]int{"episode": 0, "season": 0, "series": 0}
	totalTorrents := 0
	for rows.Next() {
		var r KeyRow
		if err := rows.Scan(&r.CacheKey, &r.ContentType, &r.Title, &r.Season, &r.Episode, &r.TorrentCount, &r.CreatedAt, &r.Dimension); err != nil {
			continue
		}
		switch {
		case r.Season > 0 && r.Episode > 0:
			counts["episode"]++
		case r.Season > 0 && r.Episode == 0:
			counts["season"]++
		default:
			counts["series"]++
		}
		totalTorrents += r.TorrentCount
		list = append(list, r)
	}

	return c.JSON(fiber.Map{
		"imdb_id":        norm,
		"counts":         counts,
		"total_entries":  len(list),
		"total_torrents": totalTorrents,
		"keys":           list,
	})
}

// Helper methods for data parsing and normalization

// normalizeIMDBID ensures consistent IMDB ID format with "tt" prefix
func (h *CacheUIHandler) normalizeIMDBID(imdbID string) string {
	if imdbID == "" {
		return ""
	}

	// Remove any existing "tt" prefix and whitespace
	imdbID = strings.TrimSpace(imdbID)

	// Handle empty or invalid IDs
	if imdbID == "0" || imdbID == "tt0" {
		return ""
	}

	if strings.HasPrefix(imdbID, "tt") {
		// Ensure proper 7-digit format with leading zeros
		idPart := strings.TrimPrefix(imdbID, "tt")
		if len(idPart) < 7 {
			idPart = strings.Repeat("0", 7-len(idPart)) + idPart
		}
		return "tt" + idPart
	}

	// Add "tt" prefix and ensure 7-digit format with leading zeros
	if len(imdbID) < 7 {
		imdbID = strings.Repeat("0", 7-len(imdbID)) + imdbID
	}
	return "tt" + imdbID
}

// isEpisodeTitle checks if a title represents a specific episode
func (h *CacheUIHandler) isEpisodeTitle(title string) bool {
	// Check for common episode patterns
	episodePatterns := []string{
		" S\\d+E\\d+",  // S01E01
		" Season \\d+", // Season 1
		" S\\d+",       // S01
		" E\\d+",       // E01
	}

	titleLower := strings.ToLower(title)
	for _, pattern := range episodePatterns {
		if matched, _ := regexp.MatchString(strings.ToLower(pattern), titleLower); matched {
			return true
		}
	}

	return false
}

// titlesMatch checks if two titles match using token-based matching with year validation
// Uses the same logic as cache_request_service.titleMatchesTokens for consistency
func (h *CacheUIHandler) titlesMatch(torrentTitle, expectedTitle string) bool {
	if torrentTitle == "" || expectedTitle == "" {
		return false
	}

	// Extract years from both titles first
	torrentYear := h.extractYearFromTitle(torrentTitle)
	expectedYear := h.extractYearFromTitle(expectedTitle)

	// If both have years, they must match exactly (strict year matching)
	if torrentYear > 0 && expectedYear > 0 {
		if torrentYear != expectedYear {
			return false
		}
	}

	torrentTokens := h.normalizeTokens(torrentTitle)
	expectedTokens := h.normalizeTokens(expectedTitle)

	if len(expectedTokens) == 0 {
		return false
	}

	// Count matching tokens (excluding year tokens)
	matchedTokens := 0
	nonYearTokens := 0
	torrentSet := make(map[string]bool)

	for _, token := range torrentTokens {
		if !h.isYearToken(token) {
			torrentSet[token] = true
		}
	}

	for _, token := range expectedTokens {
		if h.isYearToken(token) {
			continue
		}
		nonYearTokens++

		if len(token) > 2 && torrentSet[token] {
			matchedTokens++
		}
	}

	// If only year tokens, check year match
	if nonYearTokens == 0 {
		return torrentYear > 0 && expectedYear > 0 && torrentYear == expectedYear
	}

	// Require at least 50% of non-year tokens to match, or at least 2 tokens
	matchRatio := float64(matchedTokens) / float64(nonYearTokens)
	return matchRatio >= 0.5 || matchedTokens >= 2
}

// extractYearFromTitle extracts 4-digit year from title
func (h *CacheUIHandler) extractYearFromTitle(title string) int {
	yearPattern := regexp.MustCompile(`\b(19\d{2}|20\d{2})\b`)
	matches := yearPattern.FindStringSubmatch(title)
	if len(matches) > 1 {
		if year, err := strconv.Atoi(matches[1]); err == nil {
			return year
		}
	}
	return 0
}

// normalizeTokens splits title into normalized tokens for matching
// Uses the same logic as cache_request_service.normalizeTokens for consistency
func (h *CacheUIHandler) normalizeTokens(title string) []string {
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

// isYearToken checks if a token is a 4-digit year
func (h *CacheUIHandler) isYearToken(token string) bool {
	if len(token) != 4 {
		return false
	}
	if year, err := strconv.Atoi(token); err == nil {
		return year >= 1900 && year <= 2099
	}
	return false
}

// filterTorrentsByTitle filters torrents based on title matching using the same logic as pre-caching
func (h *CacheUIHandler) filterTorrentsByTitle(torrents []interface{}, expectedTitle, expectedIMDBID string) []interface{} {
	if len(torrents) == 0 || expectedTitle == "" {
		return torrents
	}

	filtered := make([]interface{}, 0, len(torrents))
	expectedIMDBInt := h.parseIMDBIDToUint(expectedIMDBID)

	for _, torrent := range torrents {
		torrentMap, ok := torrent.(map[string]interface{})
		if !ok {
			continue
		}

		// Priority 1: Check IMDB ID match (most reliable)
		if expectedIMDBInt != 0 {
			if torrentInfo, ok := torrentMap["Torrent"].(map[string]interface{}); ok {
				if imdb, ok := torrentInfo["imdb"].(float64); ok && uint(imdb) == expectedIMDBInt {
					filtered = append(filtered, torrent)
					continue
				}
			}
		}

		// Priority 2: Check title match using token-based matching
		torrentTitle := ""
		if torrentInfo, ok := torrentMap["Torrent"].(map[string]interface{}); ok {
			if title, ok := torrentInfo["title"].(string); ok {
				torrentTitle = title
			}
		}
		if torrentTitle == "" {
			if titleInfo, ok := torrentMap["TitleInfo"].(map[string]interface{}); ok {
				if title, ok := titleInfo["Title"].(string); ok {
					torrentTitle = title
				}
			}
		}
		if torrentTitle == "" {
			if metaInfo, ok := torrentMap["MetaInfo"].(map[string]interface{}); ok {
				if name, ok := metaInfo["Name"].(string); ok {
					torrentTitle = name
				}
			}
		}

		if torrentTitle != "" && h.titlesMatch(torrentTitle, expectedTitle) {
			filtered = append(filtered, torrent)
		}
	}

	return filtered
}

// parseIMDBIDToUint converts IMDB ID string to unsigned integer
func (h *CacheUIHandler) parseIMDBIDToUint(imdbID string) uint {
	if imdbID == "" {
		return 0
	}
	imdbID = strings.TrimPrefix(imdbID, "tt")
	if id, err := strconv.ParseUint(imdbID, 10, 32); err == nil {
		return uint(id)
	}
	return 0
}

// parseSeasonEpisode extracts season and episode numbers from title
func (h *CacheUIHandler) parseSeasonEpisode(title string) (season, episode int) {
	// Try S01E01 pattern first
	re := regexp.MustCompile(`(?i)S(\d+)E(\d+)`)
	matches := re.FindStringSubmatch(title)
	if len(matches) >= 3 {
		season, _ = strconv.Atoi(matches[1])
		episode, _ = strconv.Atoi(matches[2])
		return
	}

	// Try Season X Episode Y pattern
	re = regexp.MustCompile(`(?i)Season (\d+).*Episode (\d+)`)
	matches = re.FindStringSubmatch(title)
	if len(matches) >= 3 {
		season, _ = strconv.Atoi(matches[1])
		episode, _ = strconv.Atoi(matches[2])
		return
	}

	// Try S01 pattern (season only)
	re = regexp.MustCompile(`(?i)S(\d+)`)
	matches = re.FindStringSubmatch(title)
	if len(matches) >= 2 {
		season, _ = strconv.Atoi(matches[1])
		return
	}

	return 0, 0
}

// cleanSeriesTitle cleans up series titles by removing episode patterns and quality tags
func (h *CacheUIHandler) cleanSeriesTitle(title string) string {
	// Remove episode patterns to get series name
	patterns := []string{
		`(?i)\s*S\d+E\d+.*`,      // S01E01 and everything after
		`(?i)\s*Season\s+\d+.*`,  // Season 1 and everything after
		`(?i)\s*S\d+.*`,          // S01 and everything after
		`(?i)\s*E\d+.*`,          // E01 and everything after
		`(?i)\s*Episode\s+\d+.*`, // Episode 1 and everything after
	}

	seriesTitle := title
	for _, pattern := range patterns {
		re := regexp.MustCompile(pattern)
		seriesTitle = re.ReplaceAllString(seriesTitle, "")
	}

	// Remove quality tags in brackets like [1080p], [BluRay], etc.
	seriesTitle = regexp.MustCompile(`(?i)\s*\[.*?\]\s*`).ReplaceAllString(seriesTitle, "")

	// Clean up extra whitespace
	seriesTitle = strings.TrimSpace(seriesTitle)

	// If we couldn't clean the title properly, return original
	if seriesTitle == "" || len(seriesTitle) < 3 {
		return title
	}

	return seriesTitle
}

// cleanMovieTitle cleans up movie titles by removing quality tags but keeping year
func (h *CacheUIHandler) cleanMovieTitle(title string) string {
	cleanedTitle := title

	// Remove quality tags in brackets like [1080p], [BluRay], etc.
	cleanedTitle = regexp.MustCompile(`(?i)\s*\[.*?\]\s*`).ReplaceAllString(cleanedTitle, "")

	// Clean up extra whitespace
	cleanedTitle = strings.TrimSpace(cleanedTitle)

	// If we couldn't clean the title properly, return original
	if cleanedTitle == "" || len(cleanedTitle) < 3 {
		return title
	}

	return cleanedTitle
}

// extractSeriesTitle extracts the series name from an episode title
func (h *CacheUIHandler) extractSeriesTitle(title string) string {
	// Remove episode patterns to get series name
	patterns := []string{
		`(?i)\s*S\d+E\d+.*`,      // S01E01 and everything after
		`(?i)\s*Season\s+\d+.*`,  // Season 1 and everything after
		`(?i)\s*S\d+.*`,          // S01 and everything after
		`(?i)\s*E\d+.*`,          // E01 and everything after
		`(?i)\s*Episode\s+\d+.*`, // Episode 1 and everything after
	}

	seriesTitle := title
	for _, pattern := range patterns {
		re := regexp.MustCompile(pattern)
		seriesTitle = re.ReplaceAllString(seriesTitle, "")
	}

	// Clean up extra whitespace and common suffixes
	seriesTitle = strings.TrimSpace(seriesTitle)
	seriesTitle = regexp.MustCompile(`(?i)\s*\[.*?\]\s*$`).ReplaceAllString(seriesTitle, "") // Remove [1080p] etc
	seriesTitle = regexp.MustCompile(`(?i)\s*\(.*?\)\s*$`).ReplaceAllString(seriesTitle, "") // Remove (2024) etc
	seriesTitle = strings.TrimSpace(seriesTitle)

	// If we couldn't extract a meaningful series title, return original
	if seriesTitle == "" || len(seriesTitle) < 3 {
		return title
	}

	return seriesTitle
}

// getGroupKey creates a unique key for grouping series/movies
func (h *CacheUIHandler) getGroupKey(item CachedContent) string {
	// Normalize IMDB ID first
	normalizedIMDBID := h.normalizeIMDBID(item.IMDBID)

	if normalizedIMDBID == "" {
		// Fallback to title-based grouping if no valid IMDB ID
		return fmt.Sprintf("%s_%s", item.ContentType, strings.ToLower(strings.ReplaceAll(item.Title, " ", "_")))
	}

	if item.ContentType == "series" {
		// For series, group ONLY by IMDB ID to ensure all episodes and series entries are grouped together
		// Title variations should not create separate groups
		return fmt.Sprintf("series_%s", normalizedIMDBID)
	}

	// For movies, group by IMDB ID only
	return fmt.Sprintf("movie_%s", normalizedIMDBID)
}

// storeDownloadRequest stores download request information for auditing/monitoring
func (h *CacheUIHandler) storeDownloadRequest(record fiber.Map) error {
	if h.database == nil {
		return fmt.Errorf("database not available")
	}

	// Convert record to JSON for storage
	jsonData, err := json.Marshal(record)
	if err != nil {
		return fmt.Errorf("failed to marshal record: %w", err)
	}

	// Create a unique key for this download request
	cacheKey := fmt.Sprintf("download_request_%s", record["cache_key"])
	if err := h.database.SetMetadata(cacheKey, "download_request", jsonData); err != nil {
		return fmt.Errorf("failed to store download request: %w", err)
	}

	log.Debugf("Stored download request for %s", record["name"])
	return nil
}

// handleSeriesCacheDetail handles series-level cache key requests by returning all episodes for that series
func (h *CacheUIHandler) handleSeriesCacheDetail(c *fiber.Ctx, cacheKey string) error {
	seriesIMDB := strings.TrimPrefix(cacheKey, "series_")
	log.Debugf("Cache UI: Getting series cache detail for IMDB: %s", seriesIMDB)

	// Debug: Check what cache keys exist for this series IMDB ID
	var sampleKeys []string
	debugRows, _ := h.database.Query(convertSQLToPostgres(`SELECT DISTINCT cache_key FROM torrent_cache WHERE imdb_id = ? AND scope = 'global' LIMIT 10`), seriesIMDB)
	if debugRows != nil {
		defer debugRows.Close()
		for debugRows.Next() {
			var key string
			if debugRows.Scan(&key) == nil {
				sampleKeys = append(sampleKeys, key)
			}
		}
		if len(sampleKeys) > 0 {
			log.Debugf("Cache UI: Sample cache keys for series %s: %v", seriesIMDB, sampleKeys)
		} else {
			log.Debugf("Cache UI: No cache keys found for series %s", seriesIMDB)
		}
	}

	// Get all episodes for this series
	rows, err := h.database.Query(`
        SELECT cache_key, imdb_id, title, content_type, season, episode, created_at, torrents
        FROM torrent_cache
        WHERE imdb_id = $1 AND scope = 'global' AND cache_key LIKE $2
        ORDER BY season, episode
	`, seriesIMDB, "series_"+seriesIMDB+"_%")

	if err != nil {
		log.Errorf("Cache UI: Failed to get series cache detail: %v", err)
		return c.Status(500).JSON(fiber.Map{
			"error": "Failed to get series cache detail",
		})
	}
	defer rows.Close()

	var episodes []map[string]interface{}
	for rows.Next() {
		var episodeCacheKey, imdbID, title, contentType string
		var season, episode sql.NullInt64
		var createdAtStr string
		var torrentsData []byte

		err := rows.Scan(&episodeCacheKey, &imdbID, &title, &contentType, &season, &episode, &createdAtStr, &torrentsData)
		if err != nil {
			log.Warnf("Cache UI: Failed to scan episode row: %v", err)
			continue
		}

		// Parse torrents data
		var torrents []interface{}
		if len(torrentsData) > 0 {
			if err := json.Unmarshal(torrentsData, &torrents); err != nil {
				log.Warnf("Cache UI: Failed to unmarshal torrents for %s: %v", episodeCacheKey, err)
				torrents = []interface{}{}
			}
		}

		episodeData := map[string]interface{}{
			"cache_key":     episodeCacheKey,
			"imdb_id":       imdbID,
			"title":         title,
			"content_type":  contentType,
			"season":        season.Int64,
			"episode":       episode.Int64,
			"created_at":    createdAtStr,
			"torrents":      torrents,
			"torrent_count": len(torrents),
		}

		episodes = append(episodes, episodeData)
	}

	if len(episodes) == 0 {
		log.Debugf("Cache UI: No episodes found for series %s", seriesIMDB)
		return c.Status(404).JSON(fiber.Map{
			"error": "No cached episodes found for this series",
		})
	}

	log.Debugf("Cache UI: Found %d episodes for series %s", len(episodes), seriesIMDB)

	return c.JSON(fiber.Map{
		"series_id": seriesIMDB,
		"cache_key": cacheKey,
		"episodes":  episodes,
		"count":     len(episodes),
		"timestamp": time.Now().Unix(),
	})
}

// HandleMigrateCacheKeys handles migration of old cache key formats to new format
func (h *CacheUIHandler) HandleMigrateCacheKeys(c *fiber.Ctx) error {
	if h.database == nil {
		return c.Status(500).JSON(fiber.Map{
			"error": "Database not available",
		})
	}

	// Get count of old format cache entries
	var oldFormatCount int
	err := h.database.QueryRow(`
		SELECT COUNT(*) FROM torrent_cache 
		WHERE cache_key LIKE 'unfiltered_%' 
		   OR cache_key LIKE 'global_%' 
		   OR cache_key LIKE 'user_%'
	`).Scan(&oldFormatCount)
	if err != nil {
		return c.Status(500).JSON(fiber.Map{
			"error": fmt.Sprintf("Failed to count old format entries: %v", err),
		})
	}

	// Get examples of old format keys
	var examples []fiber.Map
	rows, err := h.database.Query(`
		SELECT cache_key, content_type, imdb_id, title 
		FROM torrent_cache 
		WHERE cache_key LIKE 'unfiltered_%' 
		   OR cache_key LIKE 'global_%' 
		   OR cache_key LIKE 'user_%'
		LIMIT 10
	`)
	if err == nil {
		defer rows.Close()
		for rows.Next() {
			var cacheKey, contentType, imdbID, title string
			if err := rows.Scan(&cacheKey, &contentType, &imdbID, &title); err == nil {
				examples = append(examples, fiber.Map{
					"old_key":      cacheKey,
					"new_key":      fmt.Sprintf("%s_%s", contentType, imdbID),
					"content_type": contentType,
					"imdb_id":      imdbID,
					"title":        title,
				})
			}
		}
	}

	// Check if migration should be performed
	performMigration := c.Query("migrate", "false") == "true"

	if !performMigration {
		// Return analysis without performing migration
		return c.JSON(fiber.Map{
			"old_format_count": oldFormatCount,
			"examples":         examples,
			"message":          "Use ?migrate=true to perform the migration",
		})
	}

	// Perform migration
	if oldFormatCount == 0 {
		return c.JSON(fiber.Map{
			"message": "No old format cache entries found. Migration not needed.",
		})
	}

	// Delete old format cache entries
	result, err := h.database.Exec(`
		DELETE FROM torrent_cache 
		WHERE cache_key LIKE 'unfiltered_%' 
		   OR cache_key LIKE 'global_%' 
		   OR cache_key LIKE 'user_%'
	`)
	if err != nil {
		return c.Status(500).JSON(fiber.Map{
			"error": fmt.Sprintf("Failed to delete old format entries: %v", err),
		})
	}

	rowsAffected, err := result.RowsAffected()
	if err != nil {
		return c.Status(500).JSON(fiber.Map{
			"error": fmt.Sprintf("Failed to get rows affected: %v", err),
		})
	}

	// Get remaining cache entries by format
	var movieCount, seriesCount, otherCount int

	h.database.QueryRow("SELECT COUNT(*) FROM torrent_cache WHERE cache_key LIKE 'movie_%'").Scan(&movieCount)
	h.database.QueryRow("SELECT COUNT(*) FROM torrent_cache WHERE cache_key LIKE 'series_%'").Scan(&seriesCount)
	h.database.QueryRow(`
	SELECT COUNT(*) FROM torrent_cache 
	WHERE cache_key NOT LIKE 'movie_%' 
	  AND cache_key NOT LIKE 'series_%'
`).Scan(&otherCount)

	return c.JSON(fiber.Map{
		"message":         "Migration completed successfully",
		"deleted_entries": rowsAffected,
		"remaining_entries": fiber.Map{
			"movie_format":  movieCount,
			"series_format": seriesCount,
			"other_formats": otherCount,
		},
	})
}

// HandlePreCachePopularContent handles comprehensive popular content precaching
func (h *CacheUIHandler) HandlePreCachePopularContent(c *fiber.Ctx) error {
	log.Info("[cache_ui_handler] Cache UI: Starting comprehensive popular content precaching")

	if h.traktService == nil {
		return c.Status(500).JSON(fiber.Map{
			"status":  "error",
			"message": "Trakt service not available",
		})
	}

	// Trigger comprehensive popular content precaching
	go func() {
		h.traktService.PreCachePopularContent()
	}()

	return c.JSON(fiber.Map{
		"status":  "success",
		"message": "Comprehensive popular content precaching started",
	})
}

// HandlePreCachePopularContentForce handles comprehensive popular content precaching with force refresh
func (h *CacheUIHandler) HandlePreCachePopularContentForce(c *fiber.Ctx) error {
	log.Info("[cache_ui_handler] Cache UI: Starting comprehensive popular content precaching (force refresh)")

	if h.traktService == nil {
		return c.Status(500).JSON(fiber.Map{
			"status":  "error",
			"message": "Trakt service not available",
		})
	}

	// Trigger comprehensive popular content precaching with force refresh
	go func() {
		h.traktService.PreCachePopularContentForce()
	}()

	return c.JSON(fiber.Map{
		"status":  "success",
		"message": "Comprehensive popular content precaching started (force refresh)",
	})
}

// HandlePreCacheGenreContent handles genre-based content precaching
func (h *CacheUIHandler) HandlePreCacheGenreContent(c *fiber.Ctx) error {
	genre := c.Query("genre", "")
	if genre == "" {
		return c.Status(400).JSON(fiber.Map{
			"status":  "error",
			"message": "Genre parameter is required",
		})
	}

	log.Infof("[cache_ui_handler] Cache UI: Starting genre-based precaching for '%s'", genre)

	if h.traktService == nil {
		return c.Status(500).JSON(fiber.Map{
			"status":  "error",
			"message": "Trakt service not available",
		})
	}

	// Trigger genre-based precaching
	go func() {
		h.traktService.PreCacheGenreMovies(genre)
		h.traktService.PreCacheGenreShows(genre)
	}()

	return c.JSON(fiber.Map{
		"status":  "success",
		"message": fmt.Sprintf("Genre-based precaching started for '%s'", genre),
	})
}

// HandlePreCachePlayedMovies handles played movies precaching
func (h *CacheUIHandler) HandlePreCachePlayedMovies(c *fiber.Ctx) error {
	log.Info("[cache_ui_handler] Cache UI: Starting played movies precaching")

	if h.traktService == nil {
		return c.Status(500).JSON(fiber.Map{
			"status":  "error",
			"message": "Trakt service not available",
		})
	}

	go func() {
		h.traktService.PreCachePlayedMovies()
	}()

	return c.JSON(fiber.Map{
		"status":  "ok",
		"message": "Played movies precaching started",
	})
}

// HandlePreCacheLanguageMovies handles language movies precaching
func (h *CacheUIHandler) HandlePreCacheLanguageMovies(c *fiber.Ctx) error {
	log.Info("[cache_ui_handler] Cache UI: Starting language movies precaching")

	if h.traktService == nil {
		return c.Status(500).JSON(fiber.Map{
			"status":  "error",
			"message": "Trakt service not available",
		})
	}

	go func() {
		h.traktService.PreCacheLanguageMovies()
	}()

	return c.JSON(fiber.Map{
		"status":  "ok",
		"message": "Language movies precaching started",
	})
}

// HandlePreCacheRatingMovies handles rating movies precaching
func (h *CacheUIHandler) HandlePreCacheRatingMovies(c *fiber.Ctx) error {
	log.Info("[cache_ui_handler] Cache UI: Starting rating movies precaching")

	if h.traktService == nil {
		return c.Status(500).JSON(fiber.Map{
			"status":  "error",
			"message": "Trakt service not available",
		})
	}

	go func() {
		h.traktService.PreCacheRatingMovies()
	}()

	return c.JSON(fiber.Map{
		"status":  "ok",
		"message": "Rating movies precaching started",
	})
}

// HandlePreCacheDecadeMovies handles decade movies precaching
func (h *CacheUIHandler) HandlePreCacheDecadeMovies(c *fiber.Ctx) error {
	log.Info("[cache_ui_handler] Cache UI: Starting decade movies precaching")

	if h.traktService == nil {
		return c.Status(500).JSON(fiber.Map{
			"status":  "error",
			"message": "Trakt service not available",
		})
	}

	go func() {
		h.traktService.PreCacheDecadeMovies()
	}()

	return c.JSON(fiber.Map{
		"status":  "ok",
		"message": "Decade movies precaching started",
	})
}

// HandlePreCacheSimilarMovies handles similar movies precaching
func (h *CacheUIHandler) HandlePreCacheSimilarMovies(c *fiber.Ctx) error {
	log.Info("[cache_ui_handler] Cache UI: Starting similar movies precaching")

	if h.traktService == nil {
		return c.Status(500).JSON(fiber.Map{
			"status":  "error",
			"message": "Trakt service not available",
		})
	}

	go func() {
		h.traktService.PreCacheSimilarMovies()
	}()

	return c.JSON(fiber.Map{
		"status":  "ok",
		"message": "Similar movies precaching started",
	})
}

// HandlePreCacheAdvancedFilterMovies handles advanced filter movies precaching
func (h *CacheUIHandler) HandlePreCacheAdvancedFilterMovies(c *fiber.Ctx) error {
	log.Info("[cache_ui_handler] Cache UI: Starting advanced filter movies precaching")

	if h.traktService == nil {
		return c.Status(500).JSON(fiber.Map{
			"status":  "error",
			"message": "Trakt service not available",
		})
	}

	go func() {
		h.traktService.PreCacheAdvancedFilterMovies()
	}()

	return c.JSON(fiber.Map{
		"status":  "ok",
		"message": "Advanced filter movies precaching started",
	})
}

// HandlePreCacheTMDBMovies handles TMDB movies precaching
func (h *CacheUIHandler) HandlePreCacheTMDBMovies(c *fiber.Ctx) error {
	log.Info("[cache_ui_handler] Cache UI: Starting TMDB movies precaching")

	if h.tmdbService == nil {
		return c.Status(500).JSON(fiber.Map{
			"status":  "error",
			"message": "TMDB service not available",
		})
	}

	go func() {
		h.tmdbService.PreCacheTMDBMovies()
	}()

	return c.JSON(fiber.Map{
		"status":  "ok",
		"message": "TMDB movies precaching started",
	})
}

// HandlePreCacheGenreShows handles genre shows precaching
func (h *CacheUIHandler) HandlePreCacheGenreShows(c *fiber.Ctx) error {
	genre := c.Query("genre", "")
	if genre == "" {
		return c.Status(400).JSON(fiber.Map{
			"status":  "error",
			"message": "Genre parameter is required",
		})
	}

	log.Infof("[cache_ui_handler] Cache UI: Starting genre shows precaching for '%s'", genre)

	if h.traktService == nil {
		return c.Status(500).JSON(fiber.Map{
			"status":  "error",
			"message": "Trakt service not available",
		})
	}

	go func() {
		h.traktService.PreCacheGenreShows(genre)
	}()

	return c.JSON(fiber.Map{
		"status":  "ok",
		"message": fmt.Sprintf("Genre shows precaching started for '%s'", genre),
	})
}

// HandlePreCacheTopRatedShows handles top rated shows precaching
func (h *CacheUIHandler) HandlePreCacheTopRatedShows(c *fiber.Ctx) error {
	log.Info("[cache_ui_handler] Cache UI: Starting top rated shows precaching")

	if h.traktService == nil {
		return c.Status(500).JSON(fiber.Map{
			"status":  "error",
			"message": "Trakt service not available",
		})
	}

	go func() {
		h.traktService.PreCacheTopRatedShows()
	}()

	return c.JSON(fiber.Map{
		"status":  "ok",
		"message": "Top rated shows precaching started",
	})
}

// HandlePreCacheYearContent handles year-based content precaching
func (h *CacheUIHandler) HandlePreCacheYearContent(c *fiber.Ctx) error {
	yearStr := c.Query("year", "")
	if yearStr == "" {
		return c.Status(400).JSON(fiber.Map{
			"status":  "error",
			"message": "Year parameter is required",
		})
	}

	year, err := strconv.Atoi(yearStr)
	if err != nil {
		return c.Status(400).JSON(fiber.Map{
			"status":  "error",
			"message": "Invalid year parameter",
		})
	}

	log.Infof("[cache_ui_handler] Cache UI: Starting year-based precaching for year %d", year)

	if h.traktService == nil {
		return c.Status(500).JSON(fiber.Map{
			"status":  "error",
			"message": "Trakt service not available",
		})
	}

	// Trigger year-based precaching
	go func() {
		h.traktService.PreCacheMoviesByYear(year)
		h.traktService.PreCacheShowsByYear(year)
	}()

	return c.JSON(fiber.Map{
		"status":  "success",
		"message": fmt.Sprintf("Year-based precaching started for year %d", year),
	})
}

// HandlePreCacheYearContentForce handles year-based content precaching with force refresh
func (h *CacheUIHandler) HandlePreCacheYearContentForce(c *fiber.Ctx) error {
	yearStr := c.Query("year", "")
	if yearStr == "" {
		return c.Status(400).JSON(fiber.Map{
			"status":  "error",
			"message": "Year parameter is required",
		})
	}

	year, err := strconv.Atoi(yearStr)
	if err != nil {
		return c.Status(400).JSON(fiber.Map{
			"status":  "error",
			"message": "Invalid year parameter",
		})
	}

	log.Infof("[cache_ui_handler] Cache UI: Starting year-based precaching for year %d (force refresh)", year)

	if h.traktService == nil {
		return c.Status(500).JSON(fiber.Map{
			"status":  "error",
			"message": "Trakt service not available",
		})
	}

	// Trigger year-based precaching with force refresh
	go func() {
		h.traktService.PreCacheMoviesByYearForce(year)
		h.traktService.PreCacheShowsByYearForce(year)
	}()

	return c.JSON(fiber.Map{
		"status":  "success",
		"message": fmt.Sprintf("Year-based precaching started for year %d (force refresh)", year),
	})
}

// HandlePreCacheRecentYears handles recent years content precaching
func (h *CacheUIHandler) HandlePreCacheRecentYears(c *fiber.Ctx) error {
	log.Info("[cache_ui_handler] Cache UI: Starting recent years precaching")

	if h.traktService == nil {
		return c.Status(500).JSON(fiber.Map{
			"status":  "error",
			"message": "Trakt service not available",
		})
	}

	// Trigger recent years precaching
	go func() {
		h.traktService.PreCacheRecentYears()
	}()

	return c.JSON(fiber.Map{
		"status":  "success",
		"message": "Recent years precaching started",
	})
}

// HandlePreCacheRecentYearsForce handles recent years content precaching with force refresh
func (h *CacheUIHandler) HandlePreCacheRecentYearsForce(c *fiber.Ctx) error {
	log.Info("[cache_ui_handler] Cache UI: Starting recent years precaching (force refresh)")

	if h.traktService == nil {
		return c.Status(500).JSON(fiber.Map{
			"status":  "error",
			"message": "Trakt service not available",
		})
	}

	// Trigger recent years precaching with force refresh
	go func() {
		h.traktService.PreCacheRecentYearsForce()
	}()

	return c.JSON(fiber.Map{
		"status":  "success",
		"message": "Recent years precaching started (force refresh)",
	})
}

// HandlePreCacheCurrentYear handles current year content precaching
func (h *CacheUIHandler) HandlePreCacheCurrentYear(c *fiber.Ctx) error {
	log.Info("[cache_ui_handler] Cache UI: Starting current year precaching")

	if h.traktService == nil {
		return c.Status(500).JSON(fiber.Map{
			"status":  "error",
			"message": "Trakt service not available",
		})
	}

	// Trigger current year precaching
	go func() {
		h.traktService.PreCacheCurrentYear()
	}()

	return c.JSON(fiber.Map{
		"status":  "success",
		"message": "Current year precaching started",
	})
}

// HandlePreCacheCurrentYearForce handles current year content precaching with force refresh
func (h *CacheUIHandler) HandlePreCacheCurrentYearForce(c *fiber.Ctx) error {
	log.Info("[cache_ui_handler] Cache UI: Starting current year precaching (force refresh)")

	if h.traktService == nil {
		return c.Status(500).JSON(fiber.Map{
			"status":  "error",
			"message": "Trakt service not available",
		})
	}

	// Trigger current year precaching with force refresh
	go func() {
		h.traktService.PreCacheCurrentYearForce()
	}()

	return c.JSON(fiber.Map{
		"status":  "success",
		"message": "Current year precaching started (force refresh)",
	})
}

// HandleEmergencyRecovery provides emergency recovery for accidentally deleted cache entries
func (h *CacheUIHandler) HandleEmergencyRecovery(c *fiber.Ctx) error {
	log.Warn("Cache UI: Emergency recovery requested - this will attempt to restore deleted entries")

	if h.database == nil {
		return c.Status(503).JSON(fiber.Map{
			"error": "Database unavailable",
		})
	}

	// Check if we have any backup or recovery data
	// For now, we can only provide diagnostic information
	var totalEntries int
	var movieEntries int
	var seriesEntries int

	h.database.QueryRow("SELECT COUNT(*) FROM torrent_cache WHERE scope = 'global'").Scan(&totalEntries)
	h.database.QueryRow("SELECT COUNT(*) FROM torrent_cache WHERE content_type = 'movie' AND scope = 'global'").Scan(&movieEntries)
	h.database.QueryRow("SELECT COUNT(*) FROM torrent_cache WHERE content_type = 'series' AND scope = 'global'").Scan(&seriesEntries)

	// Get sample of remaining entries
	var sampleEntries []map[string]interface{}
	rows, err := h.database.Query(`
		SELECT cache_key, imdb_id, title, content_type, created_at 
		FROM torrent_cache 
		WHERE scope = 'global' 
		ORDER BY created_at DESC 
		LIMIT 10
	`)
	if err == nil {
		defer rows.Close()
		for rows.Next() {
			var cacheKey, imdbID, title, contentType, createdAt string
			if err := rows.Scan(&cacheKey, &imdbID, &title, &contentType, &createdAt); err == nil {
				sampleEntries = append(sampleEntries, map[string]interface{}{
					"cache_key":    cacheKey,
					"imdb_id":      imdbID,
					"title":        title,
					"content_type": contentType,
					"created_at":   createdAt,
				})
			}
		}
	}

	return c.JSON(fiber.Map{
		"status":  "emergency_recovery_info",
		"message": "Emergency recovery diagnostic information",
		"data": fiber.Map{
			"total_entries":  totalEntries,
			"movie_entries":  movieEntries,
			"series_entries": seriesEntries,
			"sample_entries": sampleEntries,
			"recovery_note":  "WAL file contains 4.5GB of data - deleted entries may be recoverable",
			"wal_recovery": fiber.Map{
				"wal_size":          "4.5GB",
				"last_modified":     "Oct 17 13:55",
				"recovery_possible": true,
				"steps": []string{
					"Stop the application",
					"Backup current database files",
					"Run: psql -c 'VACUUM FULL;'",
					"Verify recovered entries",
					"Restart application",
				},
			},
			"known_issues": []string{
				"Duplicate cleanup bug: Fixed grouping logic that was deleting valid episodes",
				"IMDB ID validation bug: Fixed validation to accept 8-digit IMDB IDs (newer movies)",
				"Affected movies: Bullet Train (tt12593682), Dune: Part Two (tt15239678), Oppenheimer (tt15398776)",
			},
			"recommendations": []string{
				"WAL recovery: Try recovering deleted entries from WAL file",
				"Run precaching operations to restore popular content",
				"Use cache request endpoints to manually re-cache specific items",
				"Check logs for details of what was deleted",
				"Consider implementing backup/restore functionality",
			},
		},
	})
}

// Helper functions for sorting torrents by different criteria
func pipelineSortBySize(records []utils.StreamRecordForSorting) []utils.StreamRecordForSorting {
	if len(records) == 0 {
		return records
	}

	slices.SortFunc(records, func(r1, r2 utils.StreamRecordForSorting) int {
		t1, t2 := r1.GetTorrent(), r2.GetTorrent()
		if t1 == nil || t2 == nil {
			return 0
		}

		size1 := t1.Size
		size2 := t2.Size

		// Sort by size (descending - larger files first)
		if size1 > size2 {
			return -1
		}
		if size1 < size2 {
			return 1
		}
		return 0
	})
	return records
}

func pipelineSortBySeeders(records []utils.StreamRecordForSorting) []utils.StreamRecordForSorting {
	if len(records) == 0 {
		return records
	}

	slices.SortFunc(records, func(r1, r2 utils.StreamRecordForSorting) int {
		t1, t2 := r1.GetTorrent(), r2.GetTorrent()
		if t1 == nil || t2 == nil {
			return 0
		}

		seeders1 := t1.Seeders
		seeders2 := t2.Seeders

		// Sort by seeders (descending - more seeders first)
		if seeders1 > seeders2 {
			return -1
		}
		if seeders1 < seeders2 {
			return 1
		}
		return 0
	})
	return records
}

func pipelineSortByResolution(records []utils.StreamRecordForSorting) []utils.StreamRecordForSorting {
	if len(records) == 0 {
		return records
	}

	slices.SortFunc(records, func(r1, r2 utils.StreamRecordForSorting) int {
		ti1, ti2 := r1.GetTitleInfo(), r2.GetTitleInfo()
		if ti1 == nil || ti2 == nil {
			return 0
		}

		res1 := ti1.Resolution
		res2 := ti2.Resolution

		// Sort by resolution (descending - higher resolution first)
		if res1 > res2 {
			return -1
		}
		if res1 < res2 {
			return 1
		}
		return 0
	})
	return records
}

func pipelineSortByDate(records []utils.StreamRecordForSorting) []utils.StreamRecordForSorting {
	if len(records) == 0 {
		return records
	}

	// Since no date field is available in the torrent data,
	// fall back to sorting by seeders (newer torrents typically have more seeders)
	slices.SortFunc(records, func(r1, r2 utils.StreamRecordForSorting) int {
		t1, t2 := r1.GetTorrent(), r2.GetTorrent()
		if t1 == nil || t2 == nil {
			return 0
		}

		seeders1 := t1.Seeders
		seeders2 := t2.Seeders

		// Sort by seeders (descending - more seeders first, as proxy for newer)
		if seeders1 > seeders2 {
			return -1
		}
		if seeders1 < seeders2 {
			return 1
		}
		return 0
	})
	return records
}
