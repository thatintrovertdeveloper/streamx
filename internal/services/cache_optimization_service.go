package services

import (
	"encoding/json"
	"fmt"
	"time"

	"gitlab.com/dx616b/streamx/internal/database"
    "gitlab.com/dx616b/streamx/internal/logging"
)

// CacheOptimizationService handles cache optimization and cleanup
type CacheOptimizationService struct {
	database *database.Database
}

// NewCacheOptimizationService creates a new cache optimization service
func NewCacheOptimizationService(db *database.Database) *CacheOptimizationService {
	return &CacheOptimizationService{
		database: db,
	}
}

// Use the existing StreamRecord from torrent_service.go
// StreamRecord is already defined in torrent_service.go

// StartOptimizationScheduler starts the daily cache optimization scheduler
func (cos *CacheOptimizationService) StartOptimizationScheduler() {
	log.Debug("Cache Optimization: Starting daily cache optimization scheduler")
	
	// Run optimization at 3 PM daily
	go func() {
		for {
			now := time.Now()
			nextRun := time.Date(now.Year(), now.Month(), now.Day(), 15, 0, 0, 0, now.Location())
			
			// If it's already past 3 PM today, schedule for tomorrow
			if now.After(nextRun) {
				nextRun = nextRun.Add(24 * time.Hour)
			}
			
			waitDuration := nextRun.Sub(now)
			log.Debugf("Cache Optimization: Next optimization scheduled for %s (in %v)", 
				nextRun.Format("2006-01-02 15:04:05"), waitDuration)
			
			time.Sleep(waitDuration)
			
			// Run optimization
			cos.OptimizeCache()
		}
	}()
}

// OptimizeCache optimizes the cache by keeping only the best quality torrents
func (cos *CacheOptimizationService) OptimizeCache() {
	log.Debug("Cache Optimization: Starting daily cache optimization")
	startTime := time.Now()
	
	// Get all torrent cache entries
	entries, err := cos.getAllTorrentCacheEntries()
	if err != nil {
		log.Errorf("Cache Optimization: Failed to get torrent cache entries: %v", err)
		return
	}
	
	log.Debugf("Cache Optimization: Found %d torrent cache entries to optimize", len(entries))
	
	optimizedCount := 0
	totalTorrentsBefore := 0
	totalTorrentsAfter := 0
	
	for _, entry := range entries {
		beforeCount, afterCount, err := cos.optimizeEntry(entry)
		if err != nil {
			log.Errorf("Cache Optimization: Failed to optimize entry %s: %v", entry.CacheKey, err)
			continue
		}
		
		// Only count entries that were actually processed (beforeCount > 0)
		if beforeCount > 0 {
			totalTorrentsBefore += beforeCount
			totalTorrentsAfter += afterCount
			optimizedCount++
		}
		
		// Small delay to avoid overwhelming the database
		time.Sleep(100 * time.Millisecond)
	}
	
	duration := time.Since(startTime)
	log.Debugf("Cache Optimization: Completed in %v - optimized %d entries, reduced torrents from %d to %d (%.1f%% reduction)", 
		duration, optimizedCount, totalTorrentsBefore, totalTorrentsAfter, 
		float64(totalTorrentsBefore-totalTorrentsAfter)/float64(totalTorrentsBefore)*100)
}

// TorrentCacheEntry represents a torrent cache entry from the database
type TorrentCacheEntry struct {
	CacheKey    string
	IMDBID      string
	Title       string
	ContentType string
	Torrents    []byte
	CreatedAt   time.Time
}

// getAllTorrentCacheEntries retrieves all torrent cache entries from the database
func (cos *CacheOptimizationService) getAllTorrentCacheEntries() ([]TorrentCacheEntry, error) {
    query := `SELECT cache_key, imdb_id, title, content_type, torrents, created_at FROM torrent_cache WHERE scope = 'global' ORDER BY created_at DESC`
	
    if cos.database == nil {
        return nil, fmt.Errorf("database unavailable")
    }
    rows, err := cos.database.Query(query)
	if err != nil {
		return nil, fmt.Errorf("failed to query torrent cache: %v", err)
	}
	defer rows.Close()
	
	var entries []TorrentCacheEntry
	for rows.Next() {
		var entry TorrentCacheEntry
		err := rows.Scan(&entry.CacheKey, &entry.IMDBID, &entry.Title, &entry.ContentType, &entry.Torrents, &entry.CreatedAt)
		if err != nil {
			log.Errorf("Cache Optimization: Failed to scan torrent cache entry: %v", err)
			continue
		}
		entries = append(entries, entry)
	}
	
	return entries, nil
}

// optimizeEntry optimizes a single cache entry by keeping only the best torrents
func (cos *CacheOptimizationService) optimizeEntry(entry TorrentCacheEntry) (int, int, error) {
	// Parse the torrent data - handle different data structures
	var records []StreamRecord
	err := json.Unmarshal(entry.Torrents, &records)
	if err != nil {
		// Try to handle different data structures
		log.Debugf("Cache Optimization: Failed to unmarshal as StreamRecord array for %s, trying alternative formats", entry.CacheKey)
		
		// Check if it's a single object or different structure
		var singleRecord StreamRecord
		if err2 := json.Unmarshal(entry.Torrents, &singleRecord); err2 == nil {
			records = []StreamRecord{singleRecord}
		} else {
			// If it's neither array nor single record, skip this entry
			log.Debugf("Cache Optimization: Skipping entry %s - unsupported data format", entry.CacheKey)
			return 0, 0, nil
		}
	}
	
	beforeCount := len(records)
	
	// If we have 5 or fewer torrents, no need to optimize
	if beforeCount <= 5 {
		return beforeCount, beforeCount, nil
	}
	
	// Sort by quality score (using the same logic as the main application)
	sortedRecords := cos.sortByQualityScore(records)
	
	// Keep only the top 5 torrents (best quality only)
	maxKeep := 5
	if len(sortedRecords) < maxKeep {
		maxKeep = len(sortedRecords)
	}
	
	optimizedRecords := sortedRecords[:maxKeep]
	
	// Serialize the optimized data
	optimizedData, err := json.Marshal(optimizedRecords)
	if err != nil {
		return beforeCount, beforeCount, fmt.Errorf("failed to marshal optimized data: %v", err)
	}
	
	// Update the database entry
	err = cos.database.SetTorrentResults(entry.CacheKey, entry.IMDBID, entry.Title, entry.ContentType, optimizedData)
	if err != nil {
		return beforeCount, beforeCount, fmt.Errorf("failed to update database entry: %v", err)
	}
	
	afterCount := len(optimizedRecords)
	
	log.Debugf("Cache Optimization: Optimized %s - kept top %d torrents (reduced from %d)", 
		entry.Title, afterCount, beforeCount)
	
	return beforeCount, afterCount, nil
}

// sortByQualityScore sorts records by quality score (simplified version for cache optimization)
func (cos *CacheOptimizationService) sortByQualityScore(records []StreamRecord) []StreamRecord {
	// Simple sorting based on torrent size (larger files are usually higher quality)
	// This is a simplified approach for cache optimization
	sorted := make([]StreamRecord, len(records))
	copy(sorted, records)
	
	// Sort by size (descending) - larger files are typically higher quality
	for i := 0; i < len(sorted); i++ {
		for j := i + 1; j < len(sorted); j++ {
			size1 := cos.getTorrentSize(sorted[i])
			size2 := cos.getTorrentSize(sorted[j])
			if size1 < size2 {
				sorted[i], sorted[j] = sorted[j], sorted[i]
			}
		}
	}
	
	return sorted
}

// getTorrentSize extracts size from torrent data
func (cos *CacheOptimizationService) getTorrentSize(record StreamRecord) int64 {
	if record.Torrent == nil {
		return 0
	}
	
	// Access the Size field directly from the Torrent struct (convert uint to int64)
	return int64(record.Torrent.Size)
}

// ManualOptimizeCache triggers manual cache optimization
func (cos *CacheOptimizationService) ManualOptimizeCache() {
	log.Debug("Cache Optimization: Manual cache optimization triggered")
	cos.OptimizeCache()
}
