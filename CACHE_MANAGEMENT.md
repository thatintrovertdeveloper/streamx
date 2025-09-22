# Cache Management Tools

This document describes the cache management tools implemented to address the metadata service URL decoding issue and cache integrity problems.

## Overview

The metadata service issue was caused by URL-encoded content IDs being passed to the metadata service, leading to:
- Empty series names in search results
- Incorrect metadata lookups
- Malformed cache entries
- Wrong search results being returned

## Implemented Solutions

### 1. URL Decoding in Metadata Service ✅

**File**: `internal/services/metadata_service.go`

The metadata service now automatically decodes URL-encoded content IDs:
- Decodes incoming `contentID` parameters
- Uses decoded IDs for cache lookups and CineMeta requests
- Stores cache entries with decoded keys
- Provides fallback metadata when CineMeta requests fail

### 2. Series Service Integration ✅

**File**: `internal/services/series_service.go`

New centralized series matching logic:
- Regex fallbacks for season/episode extraction (SxxExx, "season X episode Y")
- Token matching with Levenshtein distance
- Stricter episode-level validation
- Debug logging controlled by `STREAMX_SERIES_DEBUG` environment variable

### 3. Cache Sanitization Tools ✅

**File**: `internal/database/sanitization.go`

Comprehensive cache validation and cleaning:
- Detects malformed torrent cache entries (arrays instead of objects)
- Identifies malformed metadata cache entries
- Finds URL-encoded cache keys
- Auto-cleanup during startup
- Manual sanitization via API endpoints

### 4. Startup Cache Validation ✅

**File**: `internal/database/database.go`

Automatic cache validation during database initialization:
- Validates cache integrity on startup
- Auto-cleans malformed entries
- Logs integrity statistics
- Non-blocking (warnings only, doesn't fail startup)

### 5. Cache Management API Endpoints ✅

**Files**: `internal/handlers/database_handler.go`, `internal/addon/addon.go`, `cmd/server/main.go`

New debug endpoints:
- `GET /debug/cache/integrity` - Check cache integrity
- `POST /debug/cache/sanitize` - Sanitize malformed entries
- `POST /debug/cache/clear/:type` - Clear specific cache types
- `POST /debug/cache/clean-encoded-keys` - Clean URL-encoded keys

### 6. Cache Management Script ✅

**File**: `scripts/cache-management.sh`

Command-line tool for cache management:
- Works both inside and outside containers
- Comprehensive cache operations
- Series search testing
- Log analysis

## Usage

### Using the Cache Management Script

#### From Outside Container:
```bash
# Check cache integrity
./scripts/cache-management.sh integrity

# Sanitize malformed entries
./scripts/cache-management.sh sanitize

# Clear metadata cache
./scripts/cache-management.sh clear metadata

# Test series search
./scripts/cache-management.sh test-search tt32360916:1:1

# Clear all cache files (nuclear option)
./scripts/cache-management.sh clear-files
```

#### From Inside Container:
```bash
# Copy script to container
docker cp scripts/cache-management.sh stremio-prowlarr-streamx-1:/tmp/

# Run inside container
docker exec -it stremio-prowlarr-streamx-1 /tmp/cache-management.sh integrity
```

### Using API Endpoints Directly

```bash
# Check cache integrity
curl -s http://localhost:7000/debug/cache/integrity | jq '.'

# Sanitize cache
curl -s -X POST http://localhost:7000/debug/cache/sanitize | jq '.'

# Clear metadata cache
curl -s -X POST http://localhost:7000/debug/cache/clear/metadata | jq '.'

# Clean URL-encoded keys
curl -s -X POST http://localhost:7000/debug/cache/clean-encoded-keys | jq '.'
```

## Environment Variables

- `STREAMX_SERIES_DEBUG=true` - Enables verbose series matching debug logs
- Set in `docker-compose.dev.yml` for development

## Validation

After implementing these changes, verify the fix by:

1. **Check logs for decoded IDs**:
   ```
   MetadataService: Decoded contentID from 'tt32360916%3A1%3A1' to 'tt32360916:1:1'
   MetadataService: Using cached metadata - <Series Name> (<from>-<to>)
   Prowlarr: Starting series search for '<Series Name>' with tags []
   ```

2. **Test series search**:
   ```bash
   curl -s "http://localhost:7000/stream/series/tt32360916:1:1.json"
   ```

3. **Check cache integrity**:
   ```bash
   ./scripts/cache-management.sh integrity
   ```

## Expected Behavior

When searching for series `tt32360916:1:1`:
1. ✅ Metadata service receives decoded ID `tt32360916:1:1`
2. ✅ Retrieves proper series metadata (name, year, etc.)
3. ✅ Searches for actual series name instead of empty string
4. ✅ Returns relevant torrents for the requested series

## Troubleshooting

### If issues persist:

1. **Clear all caches**:
   ```bash
   ./scripts/cache-management.sh clear-files
   ```

2. **Check for malformed entries**:
   ```bash
   ./scripts/cache-management.sh integrity
   ```

3. **Sanitize cache**:
   ```bash
   ./scripts/cache-management.sh sanitize
   ```

4. **Enable debug logging**:
   Set `STREAMX_SERIES_DEBUG=true` in environment

5. **Check container logs**:
   ```bash
   docker logs stremio-prowlarr-streamx-1 --tail 50
   ```

## Files Modified

- `internal/services/metadata_service.go` - URL decoding implementation
- `internal/services/series_service.go` - New series matching service
- `internal/services/torrent_service.go` - Series service integration
- `internal/database/sanitization.go` - Cache sanitization tools
- `internal/database/database.go` - Startup validation
- `internal/handlers/database_handler.go` - Cache management handlers
- `internal/addon/addon.go` - Handler integration
- `cmd/server/main.go` - Route definitions
- `scripts/cache-management.sh` - Management script
- `docker-compose.dev.yml` - Debug environment variable

## Next Steps

The core URL decoding issue has been resolved. Additional improvements can be made:

1. **Unit Tests**: Add tests for SeriesService parsing/matching
2. **Indexer Normalizers**: Add indexer-specific title normalizers
3. **TVDB Integration**: Implement fallback to Sonarr/TVDB for episode mapping
4. **Cache Monitoring**: Add periodic cache health checks
5. **Performance Optimization**: Optimize cache operations for large datasets
