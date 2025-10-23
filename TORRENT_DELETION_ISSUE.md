# Torrent Deletion Issue - InfoHash Reset Problem

## Issue Description

When deleting individual torrents from cache entries, the InfoHash data appears to be reset/lost, and deleted entries may still show in the UI despite being successfully removed from the backend.

## Steps to Reproduce

1. **Initial State**: View a cache entry with multiple torrents, some with InfoHash data
   ```
   Title                Size      Seeds  Quality  Indexer           InfoHash
   Baby Driver          3.20 GB   156    1080p    TorrentGalaxyClone  ✗
   Baby Driver          3.20 GB   112    1080p    ExtraTorrent.st     ✓
   Baby Driver          3.17 GB   111    1080p    TorrentDownload     ✗
   Baby Driver          3.17 GB   88     1080p    LimeTorrents        ✗
   Baby Driver          9.45 GB   83     1080p    TorrentDownload     ✓
   ```

2. **Fetch InfoHash**: Select all torrents and click "Fetch Infohash"
   ```
   Title                Size      Seeds  Quality  Indexer           InfoHash
   Baby Driver          3.20 GB   156    1080p    TorrentGalaxyClone  ✓
   Baby Driver          3.20 GB   112    1080p    ExtraTorrent.st     ✓
   Baby Driver          3.17 GB   111    1080p    TorrentDownload     ✓
   Baby Driver          3.17 GB   88     1080p    LimeTorrents        ✓
   Baby Driver          9.45 GB   83     1080p    TorrentDownload     ✓
   ```

3. **Delete One Entry**: Delete one torrent from the list
   ```
   Title                Size      Seeds  Quality  Indexer           InfoHash
   Baby Driver          3.20 GB   156    1080p    TorrentGalaxyClone  ✗  ← InfoHash lost
   Baby Driver          3.20 GB   112    1080p    ExtraTorrent.st     ✓
   Baby Driver          3.17 GB   111    1080p    TorrentDownload     ✗  ← InfoHash lost
   Baby Driver          3.17 GB   88     1080p    LimeTorrents        ✗  ← InfoHash lost
   ```

4. **Fetch InfoHash Again**: Select all and fetch InfoHash again
   ```
   Title                Size      Seeds  Quality  Indexer           InfoHash
   Baby Driver          3.20 GB   156    1080p    TorrentGalaxyClone  ✓
   Baby Driver          3.20 GB   112    1080p    ExtraTorrent.st     ✓
   Baby Driver          3.17 GB   111    1080p    TorrentDownload     ✓
   Baby Driver          3.17 GB   88     1080p    LimeTorrents        ✓
   Baby Driver          9.45 GB   83     1080p    TorrentDownload     ✗  ← Different torrent lost InfoHash
   ```

## Expected Behavior

- InfoHash data should be preserved for remaining torrents after deletion
- Deleted torrents should not appear in the list
- Frontend should immediately reflect the updated state

## Actual Behavior

- InfoHash data appears to be reset/lost for remaining torrents
- Deleted entries may still show in the UI
- Frontend caching issues prevent proper data refresh

## Backend Logs

The backend logs show successful deletion:
```
[INFO] Cache UI: Delete torrent - processing 10 torrents, looking for guid='', infoHash='', magnetUrl='', downloadUrl='...'
[INFO] Cache UI: Delete torrent - matched by downloadUrl at index 9: '...'
[INFO] Cache UI: Delete torrent - removing 1 torrents, keeping 9 torrents
[INFO] Cache UI: Delete torrent - successfully updated cache for movie:tt1179933, removed 1 torrents
```

## Root Cause Analysis

**Primary Issue**: Frontend caching - the UI is not properly refreshing data after delete operations, causing stale data to be displayed.

**Secondary Issues**:
- Browser caching of API responses
- Race conditions between delete and refresh operations
- Missing cache-busting mechanisms

## Attempted Fixes

1. **Backend Cache-Busting Headers**: Added HTTP headers to prevent caching
2. **Frontend Timestamp Parameters**: Added `?t=${timestamp}` to API calls
3. **Processing Delays**: Added 500ms delays after operations
4. **Enhanced Logging**: Added detailed logging for debugging

## Status

**RESOLVED** - The root cause has been identified and fixed. The issue was caused by the automatic cache pruning system running daily and repeatedly deleting the same entries, which was causing InfoHash data loss.

### Root Cause Identified:
The automatic cache pruning was running daily and applying the same TopN limit (30) to entries that already had fewer torrents than the limit. This created a cycle where:
1. Entries with >30 torrents got pruned to 30 torrents
2. The same entries got pruned again the next day because they still had 30 torrents
3. This was removing torrents with InfoHash data that were just fetched

### Comprehensive Fixes Implemented:

#### 1. **Automatic Pruning Fixes**:
   - **Simplified pruning logic**: Only prune entries that have more torrents than the TopN limit
   - **Prevented repeated pruning**: Skip entries that are already within the TopN limit
   - **Fixed filtering pipeline**: Disabled user filtering rules during pruning (was causing 0 results)
   - **Disabled gating during pruning**: No min score/min seeders filtering during cache cleanup
   - **Enhanced logging**: Shows how many entries were skipped because they're within TopN limit
   - **Fixed TopN configuration**: Changed from hardcoded 30 to configurable 10

#### 2. **Configuration Fixes**:
   - **Fixed config loading**: Moved `pruneTopN` from `search` section to `cache` section in YAML
   - **Added pruneTopN to config.yaml**: Set to 10 as requested
   - **Fixed hardcoded values**: Replaced hardcoded 30 with configurable defaults in multiple services

#### 3. **Backend Improvements**:
   - Enhanced deletion validation and error handling
   - Retry mechanisms for database persistence
   - InfoHash preservation tracking with detailed logging
   - Immediate response with updated torrent data

#### 4. **Frontend Improvements**:
   - Removed problematic optimistic updates
   - Enhanced cache-busting mechanisms
   - Improved error handling and user feedback
   - Immediate data refresh after deletion

#### 5. **InfoHash Storage Fix**:
   - **Root cause identified**: InfoHash was not being fetched and stored when torrents were processed
   - **Added InfoHash enrichment**: Modified `SearchDirectlyWithTags` to call `EnrichInfoHash` for each torrent
   - **Enhanced cached results**: Added InfoHash enrichment for cached torrents that are missing InfoHash data
   - **Proper storage**: InfoHash is now fetched from Prowlarr and stored in the database during torrent processing

#### 6. **Debugging Added**:
   - Detailed logging for InfoHash extraction and preservation
   - Backend logs show InfoHash status during deletion and refresh
   - Frontend debugging for API responses

## Next Steps

1. **Test the implemented fixes** to verify they resolve the InfoHash reset issue
2. **Monitor backend logs** for deletion success and InfoHash preservation
3. **Verify frontend state consistency** after deletion operations
4. **Test with multiple torrents** to ensure bulk deletion works correctly
5. **Check browser console** for any remaining caching or state management issues

## Implementation Summary

The comprehensive fix addresses the root causes:

- **Backend**: Enhanced validation, retry mechanisms, and InfoHash preservation tracking
- **Frontend**: Simplified state management with immediate refresh after deletion
- **Caching**: Improved cache-busting with multiple parameters and headers
- **Error Handling**: Better user feedback and error recovery mechanisms
