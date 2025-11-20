# TMDB ID Storage Fix Proposal

## Current Problem

1. **TMDB ID is only in `precached_content` table**, not in `torrent_cache`
2. Items cached directly (not via precaching) may not have TMDB ID
3. Modal has to do slow fallback lookups when TMDB ID is missing
4. Trailer loading is slower from database page

## Proposed Solution

### Option 1: Simple Fix (Recommended)
**Store TMDB ID in `precached_content` when items are cached**

- When caching items, lookup TMDB ID via TMDB find API (using IMDB ID)
- Upsert into `precached_content` with TMDB ID
- No schema changes needed
- Works with existing JOIN query

**Pros:**
- Minimal code changes
- No database migration
- Works immediately for new items
- Backward compatible

**Cons:**
- Requires TMDB API call during caching (adds small delay)
- Existing cached items still need backfill

### Option 2: Full Fix (More Complete)
**Add `tmdb_id` column to `torrent_cache` table**

- Add `tmdb_id INTEGER` column to `torrent_cache` schema
- Modify `SetTorrentResults` to accept and store TMDB ID
- Update all callers to pass TMDB ID when available
- Add migration to backfill existing data from `precached_content`

**Pros:**
- Direct storage, no JOIN needed
- Faster queries
- More complete solution

**Cons:**
- Requires database migration
- More code changes
- Need to update all callers

## Recommendation

**Start with Option 1** - it's simpler and solves the immediate problem. We can always add Option 2 later if needed.

## Implementation Plan (Option 1)

1. **Add TMDB lookup in cache request service**
   - When caching items, lookup TMDB ID using IMDB ID
   - Upsert into `precached_content` with TMDB ID

2. **Backfill existing data** (optional)
   - One-time script to lookup TMDB IDs for existing cached items
   - Populate `precached_content` for items missing TMDB ID

3. **Improve modal fallback** (already done)
   - Use `tmdbQuery.data?.id` as fallback
   - Wait for query completion

