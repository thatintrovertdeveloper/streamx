# Nightly Precache Fix - 7-Day Refresh Strategy

## 🚨 Real Problem Identified

**Issue:** Nightly precache was checking if cache exists, but **not checking cache age**. Once a movie/series was cached, it was NEVER refreshed, even if new torrents were released.

**Result:** Cache became stale, no new content added, precache kept searching the same old items.

## ✅ Solution: Age-Based Cache Refresh

### Before (Broken Logic)
```go
if cache_exists(movie) {
    skip  // ❌ NEVER refreshes, even after months
}
query_prowlarr()
```

### After (Fixed Logic)
```go
if cache_exists(movie) {
    cache_age = get_cache_age()
    if cache_age < 7 days {
        skip  // ✅ Fresh cache, no need to refresh
    } else {
        log("Cache is %d days old, refreshing...")
        query_prowlarr()  // ✅ Refresh to get new torrents
    }
}
```

## 📊 Impact

### First Night (New Installation)
- No cache exists
- Queries Prowlarr for all 5,000 items
- Takes 2-3 hours (with parallel InfoHash optimization)

### Second Night (1 Day Later)
- All 5,000 items cached < 7 days ago
- **Skips all 5,000 items** (cache fresh)
- Takes 5-10 minutes (just cache checks)

### 8th Night (7+ Days Later)
- Some items now > 7 days old
- Refreshes those ~700 items (captures new torrents)
- Skips remaining ~4,300 items (still fresh)
- Takes 30-60 minutes

### Steady State (After 2 Weeks)
- ~700 items refreshed per night (1/7 of total)
- ~4,300 items skipped (fresh)
- Takes 30-60 minutes consistently

## 🎯 Benefits

1. **New torrents captured** - 7-day refresh ensures new releases are added
2. **Faster nightly runs** - only refreshes 1/7 of cache per night
3. **Reduced Prowlarr load** - 85% fewer queries after first week
4. **Cache stays fresh** - never gets stale
5. **Automatic maintenance** - no manual intervention needed

## 🔧 Implementation

### Files Modified

**1. `internal/database/database.go`** (Added method)
```go
// GetTorrentCacheAge returns the age of cached content in hours
func (d *Database) GetTorrentCacheAge(cacheKey string) (float64, error) {
    var createdAt time.Time
    err := d.db.QueryRow(
        `SELECT created_at FROM torrent_cache WHERE cache_key = ? AND scope = 'global'`, 
        cacheKey
    ).Scan(&createdAt)
    if err != nil {
        return 0, fmt.Errorf("cache miss")
    }
    ageHours := time.Since(createdAt).Hours()
    return ageHours, nil
}
```

**2. `internal/services/trakt_service.go`** (Updated cache checks)

**Movies** (line 1252-1263):
```go
// Check cache age - refresh if older than 7 days
if cacheAge, err := ts.database.GetTorrentCacheAge(cacheKey); err == nil {
    if cacheAge < 7*24 { // Less than 7 days old
        log.Debugf("Movie %s cached %.1f hours ago, skipping (fresh)", title, cacheAge)
        return true
    }
    log.Infof("Movie %s cached %.1f days ago, refreshing to get new torrents", title, cacheAge/24)
}
```

**Series** (line 1349-1360 and line 1491-1502):
```go
// Check cache age - refresh if older than 7 days
if cacheAge, err := ts.database.GetTorrentCacheAge(cacheKey); err == nil {
    if cacheAge < 7*24 { // Less than 7 days old
        log.Debugf("Series %s cached %.1f hours ago, skipping (fresh)", title, cacheAge)
        return true
    }
    log.Infof("Series %s cached %.1f days ago, refreshing to get new episodes/torrents", title, cacheAge/24)
}
```

## 📈 Timeline Example

**Day 1 (Tonight):**
```
5,000 items total
0 cached → Query all 5,000
Takes: 2-3 hours
```

**Day 2-7:**
```
5,000 items total
5,000 cached < 7 days → Skip all 5,000
Takes: 5-10 minutes (just checks)
```

**Day 8:**
```
5,000 items total
714 cached > 7 days → Refresh those 714
4,286 cached < 7 days → Skip those
Takes: 30-60 minutes
```

**Day 9:**
```
5,000 items total
714 cached > 7 days → Refresh those 714
4,286 cached < 7 days → Skip those
Takes: 30-60 minutes
```

**Steady state:** Every night refreshes ~1/7 of the cache (rolling 7-day window)

## 🔄 Why 7 Days is Good

- **Movies:** New releases usually added within 2-7 days
- **Series:** New episodes weekly (7 days perfect)
- **Prowlarr load:** Distributed evenly (1/7 per night)
- **Cache freshness:** Always has recent torrents
- **Performance:** Predictable 30-60 minute runs

## ✅ Success Criteria

After deploying:
- [ ] First night: Queries all uncached items (2-3 hours)
- [ ] Next 6 nights: Skips all items (5-10 minutes)
- [ ] 8th night onwards: Refreshes ~1/7 of cache (30-60 minutes)
- [ ] Logs show: "cached X days ago, refreshing to get new torrents"
- [ ] Logs show: "cached X hours ago, skipping (fresh)"
- [ ] New torrents appear in cached movies/series weekly

## 🎉 Result

- **First week:** 2-3 hours first night, 5-10 minutes rest of week
- **Steady state:** 30-60 minutes per night (predictable)
- **Cache freshness:** All content refreshed weekly
- **New torrents:** Automatically captured
- **Prowlarr load:** 85% reduction vs querying everything daily

This fixes the core issue: **cache now refreshes on 7-day cycle to capture new torrents**.

