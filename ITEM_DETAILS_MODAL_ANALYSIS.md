# Item Details Modal Analysis: Database Page vs Search Page

## Overview
The item details modal uses the same `ItemDetailsPage` component for both contexts, but there are key differences in how data is passed and what information is available.

## Key Differences

### 1. **Data Source & Availability**

#### From Search Page (TraktSearchTab)
- **Source**: Trakt/TMDB API results (`TraktResult` type)
- **Data Available**:
  - `title`, `imdb_id`, `type` (movie/series)
  - `tmdb_id` (optional, from Trakt/TMDB)
  - `poster` (optional, from Trakt/TMDB)
  - `mode` parameter (search/trending/anticipated) - **unique to search page**
  - Rich metadata: `overview`, `runtime`, `genres`, `rating`, `year`, etc.
- **Cache Status**: May or may not be cached (`has_cache` flag)

#### From Database Page (DatabaseTab)
- **Source**: Cached database entries (`CombinedRow` / `CacheItem` type)
- **Data Available**:
  - `title`, `imdb_id`, `content_type` (movie/series)
  - `tmdb_id` (optional, from cache)
  - `poster_url` (optional, from cache)
  - `cache_key` - **unique to database page** (not currently passed but available)
  - `torrent_count` - number of cached torrents
  - `created_at`, `last_accessed` timestamps
- **Cache Status**: Always cached (items are from the database)

### 2. **URL Parameters Passed**

#### Search Page Navigation
```typescript
// TraktSearchTab.tsx:465-480
const params = new URLSearchParams({
  title: encodeURIComponent(item.title),
  imdbId: item.imdb_id,
  type: item.type,
  mode: mode,  // ← UNIQUE: search/trending/anticipated
  ...(item.tmdb_id && { tmdbId: item.tmdb_id.toString() }),
  ...(item.poster && { poster: item.poster })
})
```

#### Database Page Navigation
```typescript
// DataTable.tsx:604-616
const params = new URLSearchParams(window.location.search)
params.set('title', encodeURIComponent(row.title))
params.set('imdbId', row.imdb_id)
params.set('type', row.content_type)
if (row.tmdb_id) {
  params.set('tmdbId', row.tmdb_id.toString())
}
if (row.poster_url) {
  params.set('poster', row.poster_url)
}
// Note: No 'mode' parameter, no 'cacheKey' parameter
```

### 3. **Metadata Lookup Behavior**

#### ItemDetailsPage Fallback Logic
The `ItemDetailsPage` component has fallback logic to enrich metadata:

```typescript
// ItemDetailsPage.tsx:104-131
// If TMDB ID or poster not provided, tries to fetch from cache
if ((!tmdbId || !urlPoster) && imdbId) {
  try {
    const searchResponse = await api.get('/api/cache/content', {
      params: {
        search: imdbId,
        type: type,
        page: 1,
        limit: 1
      }
    })
    // Extracts tmdb_id and poster_url from cache if available
  }
}
```

**Impact**:
- **Search Page**: May need to query cache to get TMDB ID/poster if not in Trakt results
- **Database Page**: Usually has TMDB ID/poster already from cache, but fallback still runs

### 4. **Context-Specific Features**

#### Search Page Context
- **Mode Parameter**: Preserves the search mode (search/trending/anticipated) in URL
- **Fresh Data**: Data comes from live API calls, may not be cached yet
- **Discovery Focus**: Items may not have torrents cached yet

#### Database Page Context
- **Cache-First**: All items are already in the database
- **Torrent Count**: Shows how many torrents are cached
- **Direct Access**: Can directly access cache_key for operations (though not currently used in modal)

### 5. **Missing Features**

#### Currently Not Passed from Database Page
1. **`cacheKey`**: Available in `row.cache_key` but not passed to modal
   - Could be useful for direct cache operations
   - Currently only used in URL cleanup (deleted on close)

2. **`mode`**: Not applicable to database page, but URL cleanup still removes it

### 6. **Navigation Behavior**

#### Search Page
- Uses `navigate()` with `replace: false` - adds to history
- Merges with existing search params (preserves search state)
- Preserves `mode` parameter

#### Database Page  
- Uses `navigate()` with `replace: false` - adds to history
- Merges with existing URL params (preserves database filters)
- No `mode` parameter

### 7. **Modal Close Behavior**

Both contexts use the same close logic in `ItemDetailsModal.tsx`:
- Removes: `title`, `imdbId`, `type`, `tmdbId`, `poster`, `mode`, `cacheKey`
- Preserves: All other URL parameters (search queries, filters, pagination)

## Recommendations

### Potential Improvements

1. **Pass `cacheKey` from Database Page**
   ```typescript
   // In DataTable.tsx, when opening details:
   if (row.cache_key) {
     params.set('cacheKey', row.cache_key)
   }
   ```
   - Would enable direct cache operations without lookup
   - Could optimize "View in DB" button behavior

2. **Differentiate UI Based on Source**
   - Show "Already Cached" badge when from database page
   - Show "Pre-cache" button when from search page (if not cached)
   - Currently both show the same UI

3. **Use `cacheKey` for Faster Lookups**
   - If `cacheKey` is present, skip the cache lookup fallback
   - Directly use cache_key for operations

4. **Context-Aware Actions**
   - From Database: "Delete from Cache", "Refresh Torrents"
   - From Search: "Add to Cache", "Pre-cache"

## Code Locations

- **Modal Component**: `web-ui-new/src/components/ItemDetailsModal.tsx`
- **Details Page**: `web-ui-new/src/pages/ItemDetailsPage.tsx`
- **Search Page Navigation**: `web-ui-new/src/pages/TraktSearchTab.tsx:465-480`
- **Database Page Navigation**: `web-ui-new/src/components/DataTable.tsx:600-627`
- **Types**: `web-ui-new/src/types/index.ts`

