# Cache Optimization System - Complete Service Map

## Overview
This document maps all services, files, and functions involved in cache optimization, pruning, IMDB ID fixes, and cleanup operations.

---

## Core Services

### 1. CacheOptimizationService
**File:** `internal/services/cache_optimization_service.go`  
**Purpose:** Main service for cache optimization and cleanup operations

#### Key Functions:
- `OptimizeCache()` - Main optimization routine
  - Cleans up ambiguous series entries
  - Optimizes torrent quality (keeps top N per entry)
  - Applies filtering and pruning

- `ManualOptimizeCache()` - Manual trigger
  - Calls OptimizeCache()
  - Runs cleanup of unrelated torrents
  - Performs WAL checkpoint

- `FixCorruptedIMDBIDs()` - Fix IMDB IDs with colons/underscores
  - Finds entries with corrupted IMDB IDs (e.g., `tt0108778_1_7`)
  - Extracts clean IMDB ID (everything before first underscore)
  - Updates database

- `FixMalformedIMDBIDs()` - Fix malformed IMDB IDs
  - Scans all cache entries
  - Identifies malformed IMDB IDs (not tt + 7-8 digits)
  - Attempts to fix or deletes unfixable entries
  - Returns stats: scanned, fixed, deleted, failed

- `CleanupAmbiguousSeriesEntries()` - Remove series-level entries
  - Finds series-level cache entries (series_imdbID)
  - Checks if episode-specific entries exist
  - Deletes series-level entry if episodes exist

- `CleanupUnrelatedTorrents()` - Remove unrelated torrents
  - Finds torrents that don't match content metadata
  - Removes mismatched entries

---

### 2. FilteringService
**File:** `internal/services/filtering_service.go`  
**Purpose:** Core filtering and validation logic

#### Key Functions:
- `IsMalformedIMDBEntry(cacheKey)` - Check if cache key has malformed IMDB ID
- `IsUnfixableIMDBID(imdbID)` - Determine if IMDB ID can be fixed
- `FixMalformedIMDBID(imdbID)` - Attempt to fix malformed IMDB ID (using utils)
- `ExtractIMDBIDFromCacheKey(cacheKey)` - Extract IMDB ID from cache key
- `IsAmbiguousEntry(cacheKey)` - Check if entry is ambiguous
- `IsAmbiguousSeriesEntry(cacheKey)` - Check if series entry is ambiguous
- `IsAmbiguousMovieEntry(cacheKey)` - Check if movie entry is ambiguous
- `ShouldConvertAmbiguousEntry()` - Determine if ambiguous entry should be converted
- `CreateExcludeFilter()` - Create filter for excluding low-quality torrents

---

### 3. CacheService
**File:** `internal/services/cache_service.go`  
**Purpose:** Main cache management service

#### Key Functions:
- `OptimizeTorrentCache(topN)` - Prune torrent lists to top N
  - Iterates all torrent cache entries
  - Applies filtering
  - Keeps only top N torrents per entry
  - Updates database

- `CleanupCaches()` - Daily cache cleanup
  - Cleans expired files from persistent cache
  - Database cleanup (now disabled - keeps all forever)
  - Runs optimization

- `WarmCache()` - Warm up cache on startup
- `RepruneCacheKey(cacheKey)` - Prune single cache key

---

### 4. Utils Package
**File:** `internal/utils/helpers.go`  
**Purpose:** IMDB ID validation and normalization utilities

#### Key Functions:
- `IsValidIMDBID(imdbID)` - Validate IMDB ID format (tt + 7-8 digits)
- `NormalizeIMDBID(imdbID)` - Normalize IMDB ID (add tt prefix, pad to 7-8 digits)
- `IsMalformedIMDBID(imdbID)` - Check if IMDB ID is malformed
- `ExtractIMDBIDFromString(input)` - Extract and normalize IMDB ID from string

---

## HTTP Handlers

### CacheUIHandler
**File:** `internal/handlers/cache_ui_handler.go`  
**Purpose:** HTTP endpoints for cache management

#### Optimization Endpoints:
- `HandleCleanupDuplicates()` - Clean up duplicate cache entries
- `HandleFixCorruptedIMDBIDs()` - Fix corrupted IMDB IDs
- `HandleFixMalformedIMDBIDs()` - Fix malformed IMDB IDs
- `HandleCleanupAmbiguousSeriesEntries()` - Clean up ambiguous series entries
- `HandleFixAllCacheIssues()` - Run all cleanup operations in sequence
- `HandleOptimizeDatabase()` - Trigger database optimization
- `HandleClearCache()` - Clear all cache

---

### Addon Handlers
**File:** `internal/addon/addon.go`

#### Optimization Endpoints:
- `HandleApplyPruneAll()` - Full DB Prune (runs all fixes + pruning)
  - Fixes corrupted IMDB IDs
  - Fixes malformed IMDB IDs
  - Cleans up ambiguous series entries
  - Runs unified cache optimization
  - Prunes to top N torrents

- `HandleManualCacheOptimization()` - Manual cache optimization
- `HandleManualCleanup()` - Manual cleanup
- `HandleRepruneCacheKey()` - Prune single cache key

---

## HTTP Routes

**File:** `cmd/server/main.go`

### Cache Optimization Routes:
```go
POST /cache/prune-apply              // Full DB Prune (all fixes + pruning)
POST /cache/reprune                   // Prune single cache key
POST /cache/optimize                  // Manual cache optimization
POST /cache/cleanup                   // Manual cleanup
POST /cache/wal-checkpoint            // WAL checkpoint

POST /api/cache/cleanup-duplicates               // Cleanup duplicates
POST /api/cache/cleanup-ambiguous-series        // Cleanup ambiguous series
POST /api/cache/fix-corrupted-imdb-ids          // Fix corrupted IMDB IDs
POST /api/cache/fix-malformed-imdb-ids          // Fix malformed IMDB IDs
POST /api/cache/fix-all-issues                  // Comprehensive cleanup
POST /api/cache/force-precache-refresh          // Force precache refresh

DELETE /api/cache/clear                        // Clear all cache
```

---

## Operation Flow

### Full DB Prune (Full Maintenance)
```
HandleApplyPruneAll() [internal/addon/addon.go]
├── FixCorruptedIMDBIDs() [CacheOptimizationService]
├── FixMalformedIMDBIDs() [CacheOptimizationService]
│   ├── IsMalformedIMDBEntry() [FilteringService]
│   ├── ExtractIMDBIDFromCacheKey() [FilteringService]
│   ├── IsUnfixableIMDBID() [FilteringService]
│   ├── FixMalformedIMDBID() [FilteringService]
│   │   └── NormalizeIMDBID() [utils/helpers]
│   └── SetTorrentResults() / Delete [Database]
├── CleanupAmbiguousSeriesEntries() [CacheOptimizationService]
├── ManualOptimizeCache() [CacheOptimizationService]
│   ├── OptimizeCache() [CacheOptimizationService]
│   │   ├── CleanupAmbiguousSeriesEntries()
│   │   ├── optimizeEntry() [internal function]
│   │   │   ├── ApplyFiltering()
│   │   │   ├── ProcessTorrents() [FilteringPipeline]
│   │   │   └── Update database
│   │   └── CleanupUnrelatedTorrents()
│   └── WAL Checkpoint
└── OptimizeTorrentCache() [CacheService]
    ├── Iterate all cache entries
    ├── Apply filtering
    └── Keep top N torrents
```

### Individual Operations
```
FixCorruptedIMDBIDs
├── Find entries with : or _ in IMDB ID
├── Extract clean IMDB ID
└── Update database

FixMalformedIMDBIDs
├── Scan all entries
├── Check if malformed
├── Attempt fix or delete
└── Return stats

CleanupAmbiguousSeriesEntries
├── Find series-level entries
├── Check for episode-specific entries
└── Delete series-level if episodes exist
```

---

## Key Files Summary

### Service Files:
1. **internal/services/cache_optimization_service.go** - Main optimization service
2. **internal/services/filtering_service.go** - Filtering and validation logic
3. **internal/services/cache_service.go** - Cache management operations
4. **internal/services/filtering_pipeline.go** - Torrent filtering pipeline
5. **internal/utils/helpers.go** - IMDB ID utilities

### Handler Files:
1. **internal/handlers/cache_ui_handler.go** - HTTP handlers for cache operations
2. **internal/addon/addon.go** - Addon-level handlers

### Route Files:
1. **cmd/server/main.go** - HTTP route definitions

### Database Files:
1. **internal/database/database.go** - Database operations (SetTorrentResults, ClearTorrentCache, etc.)

---

## Current Configuration

- **Full DB Prune** button now runs ALL fixes before pruning
- No IMDB ID normalization (uses external IDs as-is)
- Title-based cache keys skip IMDB migration
- All operations run in background (non-blocking)
- WAL checkpoint after major operations

---

## Statistics Tracked

- `scanned_entries` - Total entries scanned
- `malformed_found` - Malformed entries found
- `fixed_entries` - Successfully fixed
- `deleted_entries` - Unfixable entries deleted
- `failed_fixes` - Errors during fix
- `optimized_count` - Entries optimized
- `total_torrents_before` - Torrents before pruning
- `total_torrents_after` - Torrents after pruning
- `reduction` - Percentage reduction

