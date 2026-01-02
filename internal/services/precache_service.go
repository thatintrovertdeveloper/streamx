package services

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"sync"
	"time"

	"gitlab.com/dx616b/streamx/internal/database"
	log "gitlab.com/dx616b/streamx/internal/logging"
)

// PrecacheService handles precaching of discovery content for fast filtering
type PrecacheService struct {
	unifiedDiscoveryService *UnifiedDiscoveryService
	cacheService           *CacheService
	precachedManager       *database.PrecachedContentManager
	maxItemsPerCategory    int // Maximum items to fetch per category
	tmdbAPIKey             string // TMDB API key for fetching details

	// Scheduling configuration
	enableScheduling       bool
	scheduleInterval       time.Duration
	lastScheduledRun       time.Time
}

// NewPrecacheService creates a new precache service
func NewPrecacheService(
	unifiedDiscoveryService *UnifiedDiscoveryService,
	cacheService *CacheService,
	precachedManager *database.PrecachedContentManager,
) *PrecacheService {
	return &PrecacheService{
		unifiedDiscoveryService: unifiedDiscoveryService,
		cacheService:           cacheService,
		precachedManager:       precachedManager,
		// Increase per-category cap so a full nightly run can push us well past 10k entries
		// 4 categories * 2 types * 3000 ~= 24k max, minus duplicates
		maxItemsPerCategory:    3000, // Fetch up to 3000 items per category
	}
}

// SetTMDBAPIKey sets the TMDB API key for fetching details
func (ps *PrecacheService) SetTMDBAPIKey(apiKey string) {
	ps.tmdbAPIKey = apiKey
}

// GetPrecachedManager returns the precached content manager
func (ps *PrecacheService) GetPrecachedManager() *database.PrecachedContentManager {
	return ps.precachedManager
}

// ConfigureScheduling sets up the scheduling configuration
func (ps *PrecacheService) ConfigureScheduling(enable bool, interval time.Duration) {
	ps.enableScheduling = enable
	ps.scheduleInterval = interval
	log.Infof("Precache scheduling configured: enabled=%v, interval=%v", enable, interval)
}

// StartScheduler starts the background scheduler if enabled
func (ps *PrecacheService) StartScheduler(ctx context.Context) {
	if !ps.enableScheduling {
		log.Info("Precache scheduler disabled")
		return
	}

	log.Info("Starting precache scheduler (daily at 00:00)")
	go ps.schedulerLoop(ctx)
}

// schedulerLoop runs the periodic precache operations once per day at 00:00 (server local time)
func (ps *PrecacheService) schedulerLoop(ctx context.Context) {
	// Align first run to the next midnight (00:00) in server local time
	now := time.Now()
	nextMidnight := time.Date(now.Year(), now.Month(), now.Day()+1, 0, 0, 0, 0, now.Location())
	if now.Hour() == 0 && now.Minute() == 0 {
		// If we happen to start exactly at midnight, run today
		nextMidnight = now
	}

	delay := time.Until(nextMidnight)
	log.Infof("Precache scheduler: next run scheduled for %v (in %v)", nextMidnight.Format("2006-01-02 15:04:05"), delay)

	select {
	case <-ctx.Done():
		log.Info("Precache scheduler stopped before first run")
		return
	case <-time.After(delay):
		// fall through to first run
	}

	// Perform the first daily run
	ps.runScheduledPrecache(ctx)

	// Then repeat every 24 hours
	ticker := time.NewTicker(24 * time.Hour)
	defer ticker.Stop()

	for {
		select {
		case <-ctx.Done():
			log.Info("Precache scheduler stopped")
			return
		case <-ticker.C:
			ps.runScheduledPrecache(ctx)
		}
	}
}

// runScheduledPrecache performs one scheduled precache + cache-status refresh
func (ps *PrecacheService) runScheduledPrecache(ctx context.Context) {
	// Simple guard using lastScheduledRun to avoid accidental double-runs
	if !ps.lastScheduledRun.IsZero() && time.Since(ps.lastScheduledRun) < 12*time.Hour {
		log.Infof("Precache scheduler: last run was %v ago (<12h), skipping duplicate run", time.Since(ps.lastScheduledRun))
		return
	}

	log.Info("Running scheduled precache (UI discovery entries)")
	if err := ps.PrecacheAllContent(ctx); err != nil {
		log.Errorf("Scheduled precache failed: %v", err)
	} else {
		ps.lastScheduledRun = time.Now()
	}

	// Also refresh cache status after precache
	if err := ps.RefreshCacheStatus(); err != nil {
		log.Errorf("Scheduled cache status refresh failed: %v", err)
	}
}

// PrecacheAllContent fetches and caches all discovery content
func (ps *PrecacheService) PrecacheAllContent(ctx context.Context) error {
	log.Info("Starting precache of all discovery content")

	startTime := time.Now()
	defer func() {
		duration := time.Since(startTime)
		log.Infof("Precache completed in %v", duration)
	}()

	// Define all categories and content types to precache
	categories := []string{"popular", "trending", "anticipated", "top_rated"}
	contentTypes := []string{"movie", "series"}
	
	// Only use sources that are actually configured
	sources := []string{}
	if ps.unifiedDiscoveryService != nil {
		// Check which sources are available
		testItems, _ := ps.unifiedDiscoveryService.GetPopular(ctx, "movie", 1, []string{})
		if len(testItems) > 0 {
			// If we got items without specifying sources, both are configured
			sources = []string{"trakt", "tmdb"}
		} else {
			// Try each source individually to see which are configured
			if items, _ := ps.unifiedDiscoveryService.GetPopular(ctx, "movie", 1, []string{"trakt"}); len(items) > 0 {
				sources = append(sources, "trakt")
			}
			if items, _ := ps.unifiedDiscoveryService.GetPopular(ctx, "movie", 1, []string{"tmdb"}); len(items) > 0 {
				sources = append(sources, "tmdb")
			}
		}
	}
	
	// Fallback to both if detection failed
	if len(sources) == 0 {
		sources = []string{"trakt", "tmdb"}
	}
	
	log.Infof("Precaching from sources: %v", sources)

	var wg sync.WaitGroup
	errorChan := make(chan error, len(categories)*len(contentTypes))

	// Precache each combination in parallel
	for _, contentType := range contentTypes {
		for _, category := range categories {
			wg.Add(1)
			go func(ct, cat string) {
				defer wg.Done()
				if err := ps.precacheCategory(ctx, ct, cat, sources); err != nil {
					log.Errorf("Failed to precache %s %s: %v", ct, cat, err)
					errorChan <- fmt.Errorf("failed to precache %s %s: %w", ct, cat, err)
				}
			}(contentType, category)
		}
	}

	wg.Wait()
	close(errorChan)

	// Collect any errors
	var errors []error
	for err := range errorChan {
		errors = append(errors, err)
	}

	if len(errors) > 0 {
		return fmt.Errorf("precache completed with %d errors: %v", len(errors), errors)
	}

	log.Info("Precache completed successfully")
	return nil
}

// precacheCategory fetches and caches content for a specific category
func (ps *PrecacheService) PrecacheCategory(ctx context.Context, contentType, category string, sources []string) error {
	return ps.precacheCategory(ctx, contentType, category, sources)
}

// precacheCategory fetches and caches content for a specific category
func (ps *PrecacheService) precacheCategory(ctx context.Context, contentType, category string, sources []string) error {
	log.Infof("Precaching %s %s content", contentType, category)

	// Fetch content based on category
	var items []DiscoveryItem
	var err error

	switch category {
	case "popular":
		items, err = ps.unifiedDiscoveryService.GetPopular(ctx, contentType, ps.maxItemsPerCategory, sources)
	case "trending":
		items, err = ps.unifiedDiscoveryService.GetTrending(ctx, contentType, ps.maxItemsPerCategory, sources)
	case "anticipated":
		items, err = ps.unifiedDiscoveryService.GetAnticipated(ctx, contentType, ps.maxItemsPerCategory, sources)
	case "top_rated":
		items, err = ps.unifiedDiscoveryService.GetTopRated(ctx, contentType, ps.maxItemsPerCategory, sources)
	default:
		return fmt.Errorf("unknown category: %s", category)
	}

	if err != nil {
		return fmt.Errorf("failed to fetch %s %s content: %w", contentType, category, err)
	}

	log.Infof("Fetched %d items for %s %s", len(items), contentType, category)

	if len(items) == 0 {
		log.Warnf("No items found for %s %s", contentType, category)
		return nil
	}

	// Convert to precached content items
	precachedItems := ps.convertToPrecachedItems(items, contentType, category)

	// Store in database and get list of successfully inserted TMDB IDs
	successfulTMDBIDs, err := ps.precachedManager.UpsertContent(precachedItems)
	if err != nil {
		return fmt.Errorf("failed to store precached content: %w", err)
	}

	log.Infof("Successfully precached %d items for %s %s", len(precachedItems), contentType, category)

	// Fetch and cache TMDB details only for items that were successfully inserted
	// This prevents trying to store details for items that failed to insert (JSON errors, etc.)
	if ps.tmdbAPIKey != "" && len(successfulTMDBIDs) > 0 {
		// Add small delay to ensure database writes are fully committed
		time.Sleep(100 * time.Millisecond)
		
		// Filter precachedItems to only include successfully inserted items
		successfulItems := make([]database.PrecachedContentItem, 0, len(successfulTMDBIDs))
		successMap := make(map[int]bool)
		for _, tmdbID := range successfulTMDBIDs {
			successMap[tmdbID] = true
		}
		
		for _, item := range precachedItems {
			if item.TMDBID != nil && successMap[*item.TMDBID] {
				successfulItems = append(successfulItems, item)
			}
		}
		
		log.Debugf("Fetching TMDB details for %d successfully inserted items (skipping %d failed items)", 
			len(successfulItems), len(precachedItems)-len(successfulItems))
		ps.fetchAndCacheTMDBDetails(successfulItems, contentType)
	}

	return nil
}

// convertToPrecachedItems converts DiscoveryItems to PrecachedContentItems
func (ps *PrecacheService) convertToPrecachedItems(items []DiscoveryItem, contentType, category string) []database.PrecachedContentItem {
	precachedItems := make([]database.PrecachedContentItem, 0, len(items))

	for _, item := range items {
		// Determine source (this is a simplification - in reality we'd track per item)
		source := "trakt" // Default
		if item.Source != "" {
			source = item.Source
		}

		// Cache status will be checked separately via RefreshCacheStatus
		precachedItem := database.PrecachedContentItem{
			ContentType:   contentType,
			Category:      category,
			IMDBID:        stringPtr(item.IMDBID),
			TMDBID:        intPtr(item.TMDBID),
			TraktID:       intPtr(item.TraktID),
			TVDBID:        intPtr(item.TVDBID),
			Title:         item.Title,
			Year:          intPtr(item.Year),
			Genres:        item.Genres,
			Languages:     item.Languages,
			Rating:        float64Ptr(item.Rating),
			Runtime:       intPtr(item.Runtime),
			Overview:      stringPtr(item.Overview),
			PosterURL:     stringPtr(item.Poster),
			FanartURL:     stringPtr(item.Fanart),
			Certification: stringPtr(item.Certification),
			Network:       stringPtr(item.Network),
			Status:        stringPtr(item.Status),
			Source:        source,
			HasCache:      false, // Will be updated by RefreshCacheStatus
			CacheStatus:   nil,
		}

		// Handle date fields
		if item.FirstAired != "" {
			if t, err := time.Parse("2006-01-02", item.FirstAired); err == nil {
				precachedItem.FirstAired = &t
			}
		}
		if item.Released != "" {
			if t, err := time.Parse("2006-01-02", item.Released); err == nil {
				precachedItem.Released = &t
			}
		}

		precachedItems = append(precachedItems, precachedItem)
	}

	return precachedItems
}

// QueryPrecachedContent queries precached content with filters
func (ps *PrecacheService) QueryPrecachedContent(filter database.PrecachedContentFilter) ([]database.PrecachedContentItem, int, error) {
	return ps.precachedManager.QueryContent(filter)
}

// GetPrecacheStats returns statistics about precached content
func (ps *PrecacheService) GetPrecacheStats() (map[string]interface{}, error) {
	return ps.precachedManager.GetStats()
}

// CleanupOldContent removes old precached content
// RefreshPrecachedEntries refreshes existing precached entries by re-fetching from discovery sources
// This updates metadata like languages for existing entries
func (ps *PrecacheService) RefreshPrecachedEntries(ctx context.Context, contentType string, limit int) error {
	log.Infof("Refreshing precached entries (type=%s, limit=%d)", contentType, limit)

	// Define all categories to refresh
	categories := []string{"popular", "trending", "anticipated", "top_rated"}
	
	// Determine content types to refresh
	contentTypes := []string{}
	if contentType != "" {
		contentTypes = append(contentTypes, contentType)
	} else {
		contentTypes = []string{"movie", "series"}
	}

	// Refresh all categories for the specified content types
	sources := []string{"trakt", "tmdb"}
	for _, ct := range contentTypes {
		for _, category := range categories {
			log.Infof("Refreshing %s/%s category", ct, category)
			if err := ps.precacheCategory(ctx, ct, category, sources); err != nil {
				log.Errorf("Failed to refresh category %s/%s: %v", ct, category, err)
				continue
			}
		}
	}

	log.Infof("Completed refreshing precached entries")
	return nil
}

func (ps *PrecacheService) CleanupOldContent(olderThanDays int) error {
	duration := time.Duration(olderThanDays) * 24 * time.Hour
	return ps.precachedManager.DeleteOldContent(duration)
}

// EnsurePrecacheData checks if precache data exists and populates it if missing
func (ps *PrecacheService) EnsurePrecacheData(ctx context.Context) error {
	log.Info("Checking if precache data exists...")

	// Check if we have any precached data
	stats, err := ps.precachedManager.GetStats()
	if err != nil {
		return fmt.Errorf("failed to check precache stats: %w", err)
	}

	totalItems := 0
	if total, ok := stats["total_count"]; ok {
		if totalFloat, ok := total.(float64); ok {
			totalItems = int(totalFloat)
		} else if totalInt, ok := total.(int); ok {
			totalItems = totalInt
		}
	}

	// If we have less than 100 items total, consider it empty and precache
	minItemsThreshold := 100
	if totalItems < minItemsThreshold {
		log.Infof("Precache data missing or insufficient (%d items < %d threshold), starting initial precache...",
			totalItems, minItemsThreshold)

		// Start precache in background
		go func() {
			if err := ps.PrecacheAllContent(ctx); err != nil {
				log.Errorf("Initial precache failed: %v", err)
			} else {
				log.Info("Initial precache completed successfully")
			}
		}()

		return nil
	}

	log.Infof("Precache data exists (%d items), skipping initial precache", totalItems)
	return nil
}

// RefreshCacheStatus updates cache status for all precached items
func (ps *PrecacheService) RefreshCacheStatus() error {
	log.Info("Refreshing cache status for all precached items")

	// Get all precached items with IMDB IDs
	filter := database.PrecachedContentFilter{
		Limit: 10000, // Process in batches
	}
	items, _, err := ps.precachedManager.QueryContent(filter)
	if err != nil {
		return fmt.Errorf("failed to query precached items: %w", err)
	}

	updated := 0
	batchSize := 100
	batches := (len(items) + batchSize - 1) / batchSize

	for i := 0; i < batches; i++ {
		start := i * batchSize
		end := start + batchSize
		if end > len(items) {
			end = len(items)
		}

		batch := items[start:end]
		batchUpdates := make([]database.PrecachedContentItem, 0, len(batch))

		for _, item := range batch {
			if item.IMDBID == nil {
				continue
			}

			// Check cache status using database.HasTorrentResults
			contentType := item.ContentType
			contentID := *item.IMDBID
			cacheKey := ps.cacheService.GetGlobalCacheKey(contentType, contentID)
			hasCache := ps.precachedManager.HasTorrentResults(cacheKey)
			cacheStatus := ""
			// For now, we don't have detailed cache status, just boolean

			// Only update if cache status changed
			if item.HasCache != hasCache || (item.CacheStatus == nil && cacheStatus != "") || (item.CacheStatus != nil && *item.CacheStatus != cacheStatus) {
				updatedItem := item
				updatedItem.HasCache = hasCache
				updatedItem.CacheStatus = stringPtr(cacheStatus)
				batchUpdates = append(batchUpdates, updatedItem)
			}
		}

		// Update batch
		if len(batchUpdates) > 0 {
			_, err := ps.precachedManager.UpsertContent(batchUpdates)
			if err != nil {
				log.Warnf("Failed to update batch cache status: %v", err)
			} else {
				updated += len(batchUpdates)
			}
		}
	}

	log.Infof("Updated cache status for %d precached items", updated)
	return nil
}

// Helper functions for pointer conversion
func stringPtr(s string) *string {
	if s == "" {
		return nil
	}
	return &s
}

func intPtr(i int) *int {
	if i == 0 {
		return nil
	}
	return &i
}

func float64Ptr(f float64) *float64 {
	if f == 0.0 {
		return nil
	}
	return &f
}

// fetchAndCacheTMDBDetails fetches TMDB details for items with TMDB IDs and caches them
func (ps *PrecacheService) fetchAndCacheTMDBDetails(items []database.PrecachedContentItem, contentType string) {
	if ps.tmdbAPIKey == "" {
		return
	}

	tmdbType := "movie"
	if contentType == "series" {
		tmdbType = "tv"
	}

	fetched := 0
	skipped := 0
	errors := 0

	// Process items in batches to avoid rate limiting
	batchSize := 10
	for i := 0; i < len(items); i += batchSize {
		end := i + batchSize
		if end > len(items) {
			end = len(items)
		}

		batch := items[i:end]
		for _, item := range batch {
			if item.TMDBID == nil || *item.TMDBID == 0 {
				skipped++
				continue
			}

			// Check if already cached and fresh
			cachedDetails, updatedAt, err := ps.precachedManager.GetTMDBDetails(*item.TMDBID, contentType)
			if err == nil && cachedDetails != nil && len(cachedDetails) > 0 {
				if updatedAt != nil && time.Since(*updatedAt) < 7*24*time.Hour {
					skipped++
					continue
				}
			}

			// Fetch from TMDB API
			url := fmt.Sprintf("https://api.themoviedb.org/3/%s/%d?api_key=%s&append_to_response=credits", tmdbType, *item.TMDBID, ps.tmdbAPIKey)
			client := &http.Client{Timeout: 10 * time.Second}
			resp, err := client.Get(url)
			if err != nil {
				log.Debugf("Precache: Failed to fetch TMDB details for %s %d: %v", contentType, *item.TMDBID, err)
				errors++
				continue
			}

			if resp.StatusCode != 200 {
				resp.Body.Close()
				log.Debugf("Precache: TMDB API returned status %d for %s %d", resp.StatusCode, contentType, *item.TMDBID)
				errors++
				continue
			}

			var tmdbResponse map[string]interface{}
			if err := json.NewDecoder(resp.Body).Decode(&tmdbResponse); err != nil {
				resp.Body.Close()
				log.Debugf("Precache: Failed to decode TMDB response for %s %d: %v", contentType, *item.TMDBID, err)
				errors++
				continue
			}
			resp.Body.Close()

			// Cache the response
			detailsJSON, err := json.Marshal(tmdbResponse)
			if err != nil {
				log.Debugf("Precache: Failed to marshal TMDB details for %s %d: %v", contentType, *item.TMDBID, err)
				errors++
				continue
			}

			if err := ps.precachedManager.SetTMDBDetails(*item.TMDBID, contentType, detailsJSON); err != nil {
				log.Debugf("Precache: Failed to cache TMDB details for %s %d: %v", contentType, *item.TMDBID, err)
				errors++
				continue
			}

			fetched++
		}

		// Rate limiting: wait between batches
		if i+batchSize < len(items) {
			time.Sleep(1 * time.Second)
		}
	}

	log.Infof("Precache: TMDB details - fetched: %d, skipped (cached): %d, errors: %d", fetched, skipped, errors)
}
