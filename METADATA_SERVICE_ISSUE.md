# Metadata Service URL Decoding Issue

## Problem Description

The metadata service is still being called with URL-encoded content IDs instead of decoded ones, causing metadata lookup failures and incorrect search results.

## Current Status

### ✅ What's Working
1. **URL Decoding in addon.go**: The `contentID` is correctly decoded from `tt32360916%3A1%3A1` to `tt32360916:1:1`
2. **Filtering Logic**: Fixed the inverted filtering logic - now correctly keeps non-excluded torrents
3. **Download Tag Filtering**: Working correctly with proper skip messages
4. **Cache Key Generation**: Using decoded contentID for cache keys

### ❌ What's Still Broken
1. **Metadata Service Call**: Still receiving URL-encoded ID (`tt32360916%3A1%3A1`)
2. **Empty Series Name**: Search shows `Starting series search for ''` instead of actual series name
3. **Wrong Search Results**: Returns unrelated content (e.g., "Billionaires Bunker", "Haunted Hotel") instead of the requested series

## Evidence from Logs

```
2025/09/22 12:31:59.494915 addon.go:609: [Info] Request: Stream request for series ID: tt32360916:1:1 (decoded from: tt32360916%3A1%3A1) (userData: false)
2025/09/22 12:31:59.519593 metadata_service.go:30: [Info] MetadataService: Fetching metadata for series ID: tt32360916%3A1%3A1
2025/09/22 12:31:59.521018 metadata_service.go:86: [Debug] MetadataService: Retrieved cached CineMeta data for series:tt32360916%3A1%3A1
2025/09/22 12:31:59.521084 metadata_service.go:35: [Info] MetadataService: Using cached metadata -  (0-0)
2025/09/22 12:31:59.521096 torrent_service.go:180: [Info] Pipeline: Starting direct search for series:
2025/09/22 12:31:59.521111 prowlarr.go:261: [Info] Prowlarr: Starting series search for '' with tags []
```

## Root Cause Analysis

The issue appears to be that the metadata service is being called with the URL-encoded ID from a cached metadata entry, even though:

1. The `StreamRecord` is created with the decoded contentID
2. The cache key uses the decoded contentID
3. The database was cleared to remove old cached data

## Potential Causes

1. **Cached Metadata Entry**: There might be a persistent metadata cache entry with the URL-encoded ID
2. **Multiple Call Paths**: The metadata service might be called from a different path that still uses URL-encoded IDs
3. **StreamRecord ID Field**: The `StreamRecord.ID` field might still contain the URL-encoded ID despite the fix

## Code Changes Made

### ✅ Fixed in `torrent_service.go`
```go
// Before
func (ts *TorrentService) SourceFromContextWithUserData(c *fiber.Ctx, userData interface{}, prowlarrClient *prowlarr.Prowlarr, prowlarrURL, prowlarrAPIKey, prowlarrTags string) func() ([]*StreamRecord, error) {
    contentID := c.Params("id") // URL-encoded
    // ...
}

// After  
func (ts *TorrentService) SourceFromContextWithUserData(c *fiber.Ctx, userData interface{}, prowlarrClient *prowlarr.Prowlarr, prowlarrURL, prowlarrAPIKey, prowlarrTags, decodedContentID string) func() ([]*StreamRecord, error) {
    contentID := decodedContentID // Decoded
    // ...
}
```

### ✅ Fixed in `addon.go`
```go
// Before
sourceFunc := add.torrentService.SourceFromContextWithUserData(c, userData, add.prowlarrClient, add.prowlarrURL, add.prowlarrAPIKey, add.prowlarrTags)

// After
sourceFunc := add.torrentService.SourceFromContextWithUserData(c, userData, add.prowlarrClient, add.prowlarrURL, add.prowlarrAPIKey, add.prowlarrTags, contentID)
```

## Next Steps (actions applied)

1. **Applied code fix**: `internal/services/metadata_service.go` now decodes incoming `contentID`, uses the decoded ID for cache lookups, CineMeta fetches, and cache storage. This avoids using URL-encoded IDs from any callers.
2. **Investigate Metadata Cache**: Clear `metadata_cache` via the API or call `Database.ClearMetadataByType("cinemeta")` to remove any legacy encoded keys.
3. **Trace Metadata Service Calls**: Confirm other call sites pass decoded IDs (we updated `torrent_service.SourceFromContextWithUserData` and `addon.HandleGetStreams` earlier).
4. **Verify StreamRecord Creation**: Ensure `StreamRecord.ID` is the decoded IMDB base ID (e.g., `tt32360916`).
5. **Test with Fresh Database**: Restart the addon and run a series request (e.g., `/stream/series/tt32360916:1:1`) to confirm metadata logs show decoded ID and Prowlarr search prints the series name.

## Validation

After applying the change, verify logs show lines similar to:

```
MetadataService: Decoded contentID from 'tt32360916%3A1%3A1' to 'tt32360916:1:1'
MetadataService: Using cached metadata - <name> (<from>-<to>)
Prowlarr: Starting series search for '<Series Name>' with tags []
```

If any encoded keys remain in the DB, run the cache clear step and retest.

## Expected Behavior

When searching for series `tt32360916:1:1`:
1. Metadata service should be called with `tt32360916:1:1` (decoded)
2. Should retrieve proper series metadata (name, year, etc.)
3. Should search for the actual series name instead of empty string
4. Should return relevant torrents for the requested series

## Current Behavior

When searching for series `tt32360916:1:1`:
1. Metadata service is called with `tt32360916%3A1%3A1` (URL-encoded)
2. Returns empty metadata `(0-0)`
3. Searches for empty string `''`
4. Returns unrelated torrents from general search

## Impact

- Users get incorrect search results
- Series searches return unrelated content
- Metadata lookup fails for URL-encoded series IDs
- Poor user experience with wrong content being suggested

## Comprehensive investigation & current status

### Root findings
- The original bug was that the **metadata service** sometimes received URL-encoded content IDs. I fixed this by decoding IDs in `addon.HandleGetStreams` and making `MetadataService.FetchMetaInfo` accept and use decoded IDs for cache lookups and CineMeta requests.
- While debugging series mismatches (wrong episodes showing for exact SxxExx queries) we discovered **stale/incorrect cached torrent results** in the addon database. Logs showed: `Failed to unmarshal cached stream records: json: cannot unmarshal array into Go value of type addon.cachedStreamResults` — indicating a stored cache blob is in an unexpected format and may be causing stale/incorrect streams to be returned.
- Prowlarr responses vary by environment (sometimes empty when queried from the container, sometimes returning many results when queried externally). This, combined with stale cache entries, led to different results being served to clients vs what the addon fetches live.

### Code changes applied
1. `internal/services/metadata_service.go`
   - Now decodes incoming `contentID`, uses the decoded ID for cache lookup and for CineMeta fetches, and caches using the decoded key.

2. `internal/services/series_service.go` (new)
   - Added `SeriesService` to centralize series matching logic (season/episode extraction, regex fallbacks, token matching, IMDB verification, Levenshtein thresholds).
   - Implements regex fallbacks: SxxExx, `season N episode M`, and season-only extraction from title/fileName.
   - Added `STREAMX_SERIES_DEBUG` verbose logging (SeriesDebug) for decision tracing.

3. `internal/services/torrent_service.go`
   - Integrated `SeriesService` into the search pipeline and added `SeriesDecision` logs for every series torrent processed (requested vs parsed vs IMDB vs reason).
   - Added a debug output function to print parsed records.

4. `internal/addon/addon.go`
   - Ensure torrent parser results are logged (parsedResult) before caching and conversion.
   - Use decoded content IDs when creating the torrent pipeline source function.

5. Episode-level policy tightened
   - For exact episode searches (SxxEyy) we now only accept a torrent if one of:
     - Parser extracted the exact episode (TitleInfo.Episode)
     - Regex fallback extracted the exact episode from title or filename
     - Torrent contains an authoritative IMDB match equal to the metadata IMDB (rare)
   - **We removed the token-only fallback for episode-level requests.** Token overlap is still used for looser/season searches and combined with fuzzy distance for non-episode-level validation.

6. Cache handling
   - Implemented tools/logs to inspect cache keys and (manual) commands to clear problem cache entries. During debugging I deleted the local SQLite cache ( `/cache/streamx.db` + WAL/SHM ) and showed the behavior changed (no stale streams returned when cache cleared).

### Reproduction steps used
1. Triggered the addon endpoint inside the container to ensure logs and cache are the same runtime:

```
docker exec stremio-prowlarr-streamx-1 sh -c 'curl -sS "http://localhost:7000/stream/series/tt23055142:1:1.json" >/dev/null'
docker logs --since 1m stremio-prowlarr-streamx-1 --tail 500
```

2. Queried Prowlarr from inside the container to compare responses.
3. Cleared SQLite cache files in `/cache/` to remove stale entries (`rm -f /cache/streamx.db*`) and restarted the container, then re-ran the series request to confirm changed behavior.

### Current runtime status
- New image pushed: `dx616b/streamx:refactor` (contains SeriesService and episode tightening + debug logs).
- Container has been redeployed with `STREAMX_SERIES_DEBUG=true` in dev compose; verbose logs available (SeriesDebug / SeriesDecision).
- After clearing the DB cache, a previously mismatched request returned no streams (container Prowlarr returned zero results in that environment). The addon returned live results only when Prowlarr returned items.

### Observed root causes summary
- Inconsistent indexer/API responses (Prowlarr) across environments.
- Stale/legacy or malformed cache entries in the SQLite metadata/torrent cache produced unexpected/incorrect results for clients.
- The earlier permissive token-fallback allowed some false positives for episode-level exact requests; this is now removed.

### Immediate recommended actions
1. Clear the deployed instance cache (if acceptable) to remove malformed/stale cached entries:

```
docker exec -it stremio-prowlarr-streamx-1 sh -c 'rm -f /cache/streamx.db /cache/streamx.db-shm /cache/streamx.db-wal && sync'
docker restart stremio-prowlarr-streamx-1
```

2. Re-run your SxxEyy search in Stremio and check addon logs for `SeriesDecision` and `SeriesDebug` lines to verify acceptance/rejection reasons.

3. If you want to retain cache but repair entries, I can write a short DB script to locate and delete cache rows where the `content` blob is not the expected JSON object structure (e.g., arrays stored where object expected), or to migrate legacy formats.

4. Consider periodic cache validation (a startup check to detect and drop malformed cache entries) to prevent re-occurrence.

### Next dev tasks I can do (pick any)
- Write a DB migration to sanitize malformed `torrent_cache` blobs (non-blocking).  
- Add unit tests for `SeriesService` parsing/matching with real-world title samples.  
- Add indexer-specific normalizers (rarbg, torrentgalaxy) to reduce ambiguity.  
- Implement a lightweight fallback mapping to Sonarr/TVDB where available for authoritative episode mapping.

If you want, I can now either (A) run the cache-clear and retest live endpoints (I'll gather logs), or (B) implement the DB sanitization script so we don't need to wipe the whole cache. Which do you prefer?
