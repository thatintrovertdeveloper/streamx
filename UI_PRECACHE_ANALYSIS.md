# UI Precaching Analysis

## Overview
The UI precaching system stores discovery content metadata (movies/series) in a database to enable fast filtering and display without hitting external APIs (Trakt, TMDB) on every request. This is purely about the **metadata shown to users** in the discovery/search UI.

## What Data is Precached

### Metadata Stored in `precached_content` Table

**Core Identifiers**:
- `imdb_id`, `tmdb_id`, `trakt_id`, `tvdb_id` - External service IDs
- `title`, `year` - Basic identification
- `content_type` - "movie" or "series"
- `category` - "popular", "trending", "anticipated", "top_rated"

**Display Metadata**:
- `overview` - Description/synopsis
- `rating` - User rating (0.0-10.0)
- `runtime` - Duration in minutes
- `genres` - Array of genre strings
- `languages` - Array of language codes
- `poster_url` - Poster image URL
- `fanart_url` - Background/fanart image URL

**Series-Specific**:
- `network` - Broadcasting network
- `status` - "returning series", "ended", etc.
- `first_aired` - First air date
- `certification` - Content rating (PG-13, TV-MA, etc.)

**Movies-Specific**:
- `released` - Release date
- `certification` - MPAA rating

**Metadata**:
- `source` - "trakt" or "tmdb" (where data came from)
- `has_cache` - Boolean indicating if torrents are available (separate system)
- `created_at`, `updated_at` - Timestamps

## Data Flow

### 1. Precaching Process

#### Sources
- **Trakt API**: Popular, trending, anticipated, top-rated content
- **TMDB API**: Movies and TV shows by genre, year, popularity

#### Precache Service (`internal/services/precache_service.go`)
- Fetches up to **1000 items per category** (popular, trending, anticipated, top_rated)
- Processes movies and series in parallel
- Stores metadata in `precached_content` table

#### Storage Strategy
- **Upsert by category**: When precaching, deletes all items for a category, then inserts fresh data
- Ensures clean updates without duplicates per category
- Each category/type combination is independent

### 2. Data Retrieval for UI

#### API Endpoint: `/api/precache/query`
**Handler**: `internal/handlers/precache_handler.go:91`

**Query Parameters**:
- `type`: "movie" | "series"
- `category`: "popular" | "trending" | "anticipated" | "top_rated"
- `q`: Search query (title search via ILIKE)
- `years`: Year range (e.g., "2020-2023" or "2020")
- `genres`: Array of genres (OR matching)
- `languages`: Array of languages (OR matching)
- `min_rating`, `max_rating`: Rating filters (0.0-10.0)
- `has_cache`: Filter by torrent availability
- `sources`: Filter by source ("trakt", "tmdb")
- `limit`: Max results (default 100, max 1000)
- `offset`: Pagination offset
- `sort_by`: "rating", "year", "title", "created_at"
- `sort_order`: "asc" | "desc" (default "desc")

**Response Format** (`internal/handlers/precache_handler.go:188-262`):
```json
{
  "items": [
    {
      "title": "Movie Title",
      "type": "movie",
      "imdb_id": "tt1234567",
      "year": 2023,
      "has_cache": true,
      "source": "trakt",
      "overview": "Movie description...",
      "runtime": 120,
      "rating": 8.5,
      "poster": "https://...",
      "fanart": "https://...",
      "genres": ["Action", "Drama"],
      "languages": ["en"],
      "tmdb_id": 123,
      "trakt_id": 456,
      "tvdb_id": 789,
      "certification": "PG-13",
      "network": null,
      "status": null,
      "first_aired": null,
      "released": "2023-01-01"
    }
  ],
  "total": 1000,
  "limit": 100,
  "offset": 0
}
```

### 3. Frontend Display

#### TraktSearchTab (`web-ui-new/src/pages/TraktSearchTab.tsx`)

**When Precached Data is Used**:
- When **filters are active** (years, genres, languages, ratings) AND **no search query**
- Enables instant filtering through 1000+ items without API pagination limits
- Falls back to live API for search queries

**Code Flow** (`TraktSearchTab.tsx:136-151`):
```typescript
if (hasActiveFilters && !submittedQuery) {
  // Use precached data for filtering
  const precacheParams = {
    type: contentType,
    category: mode === 'search' ? 'popular' : mode, // trending, anticipated, etc.
    years, genres, languages, min_rating,
    limit: 100,
    offset: (page - 1) * 100,
    sort_by: 'rating',
    sort_order: 'desc'
  }
  res = await api.get('/api/precache/query', { params: precacheParams })
}
```

**Data Display**:
- Precached data is already in `TraktResult` format
- No transformation needed (skipTransformation = true)
- Displayed directly in UI cards with:
  - Poster image
  - Title and year
  - Rating
  - Overview (on hover/click)
  - Cache indicator (if `has_cache` is true)

## Key Components

### Backend Services

1. **PrecacheService** (`internal/services/precache_service.go`)
   - Orchestrates precaching from multiple sources
   - Fetches up to 1000 items per category
   - Manages scheduled precaching
   - Converts discovery items to `PrecachedContentItem` format

2. **UnifiedDiscoveryService**
   - Fetches content from Trakt/TMDB APIs
   - Normalizes data format across sources
   - Returns `DiscoveryItem` objects

3. **PrecachedContentManager** (`internal/database/precached_content.go`)
   - Database operations for `precached_content` table
   - Query with complex filters (years, genres, languages, ratings)
   - Upsert operations (delete old category data, insert fresh)
   - Statistics and cleanup operations

### Frontend Components

1. **TraktSearchTab** (`web-ui-new/src/pages/TraktSearchTab.tsx`)
   - Main UI component that displays precached data
   - Uses precached data when filters are active
   - Falls back to live API for search queries
   - Session storage caching (5 min TTL) for faster navigation

2. **TraktImage Component** (`TraktSearchTab.tsx:828`)
   - Handles poster/fanart image display
   - Falls back to TMDB API if precached URL fails
   - Loading and error states

## Scheduling & Updates

### Automatic Precaching

**Initialization** (`internal/addon/addon.go:1684`):
- PrecacheService is configured with **24-hour scheduling** on startup
- `ConfigureScheduling(true, 24*time.Hour)` - Runs every 24 hours

**Startup Check** (`cmd/server/main.go:203`):
- `EnsurePrecacheData()` is called at startup
- Checks if `precached_content` table has < 100 items
- If insufficient, triggers initial precache in background
- If sufficient, skips initial precache (relies on scheduled refresh)

**Daily Refresh** (`internal/services/precache_service.go:59-84`):
- Scheduler loop runs every 24 hours
- Calls `PrecacheAllContent()` which fetches:
  - All categories: popular, trending, anticipated, top_rated
  - Both content types: movie, series
  - From all sources: trakt, tmdb
- After precaching, automatically calls `RefreshCacheStatus()` to update `has_cache` flags
- Runs in background (non-blocking)

**Scheduler Start** (`internal/addon/addon.go:715-718`):
- Started in `StartBackgroundServices()`
- Uses background context
- Logs: "Precache scheduler started"

### Manual Triggers
- `POST /api/precache/all` - Full precache of all categories
- `POST /api/precache/category?type=movie&category=popular` - Specific category
- `POST /api/cache/precache-popular-content` - Popular content only

### Data Freshness
- **Updated daily**: Full refresh every 24 hours via scheduler
- **Old content cleanup**: Content older than 7 days is deleted (`DeleteOldContent`)
- **Full replacement**: Entire category replaced on each precache (not incremental)
- **Cache status**: Refreshed after each precache run

## Database Schema

### `precached_content` Table
- Primary key: `id` (auto-increment)
- Indexed fields: `content_type`, `category`, `imdb_id`
- Array fields: `genres`, `languages` (PostgreSQL arrays)
- JSON fields: None (all structured columns)

### Query Performance
- Database-level filtering (WHERE clauses)
- Indexed lookups on content_type, category
- Pagination via LIMIT/OFFSET
- Sorting on indexed fields (rating, year, title)

## Performance Optimizations

1. **Database Indexing**: Queries use indexed fields (content_type, category, imdb_id)
2. **Batch Processing**: Updates processed in batches of 100
3. **Parallel Fetching**: Multiple categories fetched concurrently
4. **Frontend Caching**: Session storage with 5-minute TTL
5. **Filtered Queries**: Database-level filtering instead of client-side
6. **Direct Format**: Precached data matches frontend format (no transformation)

## Status Check

### Is It Fully Working?

**List View Precaching: YES** ✅
1. ✅ **Service Initialized**: PrecacheService is created in `addon.go:1677`
2. ✅ **Scheduling Configured**: 24-hour interval set at `addon.go:1684`
3. ✅ **Scheduler Started**: Started in `StartBackgroundServices()` at `addon.go:717`
4. ✅ **Startup Check**: `EnsurePrecacheData()` called at startup (`main.go:203`)
5. ✅ **Daily Refresh**: Scheduler loop runs every 24 hours

**Details View Precaching: NO** ❌
- **TMDB Details NOT Cached**: The `/api/tmdb/:type/:tmdbId` endpoint (`addon.go:524`) makes live API calls every time
- **No Database Caching**: Details are fetched directly from TMDB API with no caching layer
- **Client-Side Only**: React Query caches in browser (24 hours), but this is per-user, not server-side
- **Impact**: Every item details page view triggers a live TMDB API call

### Verification Steps

To verify it's working, check logs for:
- `"Addon: Initialized precache service with 24-hour scheduling"`
- `"Addon: Precache scheduler started"`
- `"Running scheduled precache"` (every 24 hours)
- `"Precache completed in ..."` (after each run)

Check database:
```sql
SELECT COUNT(*) FROM precached_content;
SELECT content_type, category, COUNT(*) 
FROM precached_content 
GROUP BY content_type, category;
```

### Potential Issues

1. **Scheduler Not Running**: If context is cancelled, scheduler stops
2. **Discovery Sources Not Configured**: If Trakt/TMDB not configured, precaching will fail
3. **Database Issues**: If database unavailable, precaching fails silently
4. **API Rate Limits**: Trakt/TMDB rate limits may cause partial failures

## Missing: Details View Caching

### Current Behavior

**Item Details Page** (`ItemDetailsPage.tsx:128`):
- Fetches from `/api/tmdb/:type/:tmdbId` endpoint
- Handler (`addon.go:524-576`) makes **direct TMDB API call** every time
- No database caching
- No server-side cache layer

**What's NOT Cached**:
- Full TMDB details (cast, crew, full overview, genres, production companies, etc.)
- TMDB videos/trailers
- Extended metadata beyond basic discovery info

**What IS Cached**:
- Basic discovery metadata in `precached_content` (title, year, rating, poster URL, overview snippet)
- Client-side React Query cache (24 hours, per-user browser)

### Impact

- **Performance**: Every details page view = 1+ TMDB API calls
- **Rate Limits**: Risk of hitting TMDB rate limits with heavy usage
- **Offline**: Details unavailable if TMDB API is down
- **Consistency**: Different users may see different data if API changes

### Recommendation

Implement server-side caching for TMDB details:
1. Store full TMDB details in database (new table or extend `precached_content`)
2. Cache details when precaching discovery content
3. Check cache before making API calls
4. Refresh cache periodically (e.g., weekly for details)

## Limitations

1. **Max Items**: 1000 items per category (configurable via `maxItemsPerCategory`)
2. **Update Frequency**: Daily (24-hour interval, not real-time)
3. **Full Replacement**: Entire category replaced on update (not incremental)
4. **Source Duplication**: Items from multiple sources may duplicate (no deduplication by IMDB ID)
5. **Filter Limitations**: Year range parsing is simple (single year or "YYYY-YYYY" format)
6. **No Failure Recovery**: If precache fails, scheduler continues but data may be stale
7. **No Details Caching**: TMDB details fetched live on every request (not precached)

## Data Shown to Users

### In UI Cards
- **Poster image** (from `poster_url`)
- **Title** and **Year**
- **Rating** (star display)
- **Overview** (on hover/click)
- **Cache indicator** (if `has_cache` is true)
- **Source badge** (trakt/tmdb)

### Filtering Capabilities
- By year range
- By genres (multiple selection)
- By languages
- By rating range
- By cache availability
- By source (trakt/tmdb)

### Sorting Options
- By rating (default: descending)
- By year
- By title
- By creation date

