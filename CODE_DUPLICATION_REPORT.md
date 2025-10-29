# Code Duplication Report

## Overview
This report identifies duplicated code patterns across the StreamX codebase.

## 1. Go Backend Duplication

### Duplicate Functions - Now Consolidated (Good)
The following functions have been properly consolidated into `internal/utils/common.go`:

#### ✅ `bytesConvert` / `BytesConvert`
- **Location**: `internal/utils/common.go:8` (consolidated)
- **Wrappers**: 
  - `internal/services/torrent_service.go:1401` (alias)
  - `internal/addon/bytes_convert.go` (empty file - cleanup needed)

#### ✅ `obscureAPIKey` / `ObscureAPIKey`
- **Location**: `internal/utils/common.go:22` (consolidated)
- **Wrapper**: 
  - `internal/services/torrent_service.go:1396` (alias)

#### ✅ `min` / `Min`
- **Location**: `internal/utils/common.go:33` (consolidated)
- **Aliases**:
  - `internal/addon/addon.go:2544`
  - `internal/services/episode_discovery_service.go:1377`
  - `internal/database/trakt_cache.go:832`
  - `internal/trakt/cache.go:340`

**Recommendation**: Consider removing wrapper functions and importing `utils` directly for cleaner code.

### Empty Files
- `internal/addon/bytes_convert.go` - Contains only a comment saying the code was moved to utils

**Recommendation**: Delete this file.

## 2. Frontend Code Quality

Note: `web-ui/` is being removed, focus is on `web-ui-new/` only.

## 3. Frontend Page Component Duplication

### Similar Patterns in Multiple Tabs/Pages

#### Query Pattern Duplication
Both `DashboardTab.tsx` and `DatabaseTab.tsx` in web-ui-new have nearly identical:
- Stats query setup
- Cache content list query setup
- SSE (Server-Sent Events) handling
- Pagination logic

#### Formatting Functions Duplication
Multiple files have similar `formatBytes` implementations:
- `web-ui-new/src/pages/TraktSearchTab.tsx:79-85`
- Likely duplicated in other components

**Recommendation**:
- Extract common query patterns into custom hooks
- Create a shared utility for byte formatting

## 4. Database Query Pattern Duplication

Both `DashboardTab.tsx` (web-ui-new) and `DatabaseTab.tsx` (web-ui-new) have identical:
- Cache stats query implementation
- Cache content list query implementation
- SSE event source setup and handling

**Recommendation**: Create a shared custom hook like `useCacheData()`.

## 5. Configuration and Cache Files

### Similar Cache Implementations
- `internal/tmdb/cache.go`
- `internal/trakt/cache.go`
- Both implement similar caching patterns with deduplication

**Recommendation**: Consider a generic cache interface/implementation.

## Summary

### Critical (Should Fix)
1. **Empty file** - `internal/addon/bytes_convert.go`

### Medium Priority
2. **Duplicate query patterns** - DashboardTab and DatabaseTab in web-ui-new
3. **Duplicate SSE handling** - Multiple pages implement similar SSE logic
4. **formatBytes duplication** - Exists in multiple frontend components
5. **Remove web-ui** - Delete entire `web-ui/` directory as it's no longer used

### Low Priority (Completed)
6. ✅ **min function wrappers** - Removed all wrapper functions, now using utils.Min directly
7. **Cache implementations** - Similar but appropriately separated by domain

## Action Items

1. ✅ Functions consolidated to `internal/utils/common.go` - keep as is
2. ✅ Deleted empty `internal/addon/bytes_convert.go`
3. ✅ Deleted entire `web-ui/` directory (no longer used)
4. ✅ Extracted common query patterns from DashboardTab and DatabaseTab into custom React hooks
5. ✅ Created shared utility for `formatBytes` function in web-ui-new
6. ✅ Extracted SSE handling into reusable hook

## Changes Made

### Backend
- ✅ Deleted `internal/addon/bytes_convert.go` (empty file, code already in utils)
- ✅ Removed 4 min() wrapper functions across multiple files:
  - `internal/addon/addon.go` - removed wrapper, uses utils.Min directly
  - `internal/services/episode_discovery_service.go` - removed wrapper, uses utils.Min directly
  - `internal/database/trakt_cache.go` - removed wrapper, replaced 31 occurrences with utils.Min
  - `internal/trakt/cache.go` - removed wrapper, replaced 11 occurrences with utils.Min
- ✅ Consolidated deduplication patterns - using utils.Min consistently in cache files

### Frontend (web-ui-new)
- ✅ Created `src/hooks/useCacheQueries.ts` - shared hook for cache stats and content queries
- ✅ Created `src/hooks/useCacheSSE.ts` - shared hook for SSE event handling
- ✅ Created `src/utils/format.ts` - shared utilities for `formatBytes` and `extractYearFromTitle`
- ✅ Updated `src/pages/DashboardTab.tsx` to use new hooks and utilities
- ✅ Updated `src/pages/DatabaseTab.tsx` to use new hooks and utilities
- ✅ Updated `src/pages/TraktSearchTab.tsx` to use `formatBytes` utility

### Code Reduction
- **Frontend (web-ui-new)**: Removed ~100+ lines of duplicate code
  - Consolidated 3 duplicate implementations into reusable hooks
  - Eliminated duplicate utility functions
- **Backend (Go)**:
  - Removed 4 min() wrapper functions, now using utils.Min() directly
  - Consolidated duplicate deduplication patterns across cache files
  - ✅ Created shared helper for SetUserData() to eliminate duplication in TraktService and TMDBService
  - ✅ Removed duplicate wrapper functions (obscureAPIKey, bytesConvert, getenv) from multiple services
  - ✅ Deleted entire unused UnifiedFilteringService file (235 lines)

## Additional Duplicates Fixed

### ✅ Unused UnifiedFilteringService - DELETED
Found complete duplicate filtering/sorting implementation that was never used:
- Deleted `internal/services/unified_filtering_service.go` (235 lines)
- This service duplicated functionality already in `FilteringPipeline`
- Never instantiated anywhere in the codebase

### ✅ Duplicate SetUserData() Methods - FIXED
Both `TraktService` and `TMDBService` had identical `SetUserData()` implementations. Consolidated into:
- Created `internal/services/service_helpers.go` with shared `setServiceUserData()` helper
- Updated both services to use the shared helper
- Removed ~34 lines of duplicate code

### ✅ Duplicate Wrapper Functions - FIXED  
Removed duplicate wrapper functions:
- Removed `obscureAPIKey()` from `torrent_service.go` - now uses `utils.ObscureAPIKey()` directly
- Removed `bytesConvert()` from `torrent_service.go` - now uses `utils.BytesConvert()` directly
- Removed unnecessary `getenv()` helper from `series_service.go` - now uses `os.Getenv()` directly in `filtering_service.go`
- Updated all call sites to use utils functions

### Repeated Cache Pattern
Multiple cache methods follow the same pattern across `internal/database/trakt_cache.go`:
- Try cache first
- Fetch from API with double limit for deduplication  
- Cache the results
- Deduplicate and return

**Recommendation**: Could extract into generic helper methods to reduce ~200+ lines of repeated code.

