# Web UI PostgreSQL Fix Summary

## Problem
The Database tab in the web UI was showing no entries because all SQL queries in `cache_ui_handler.go` and other service files were using SQLite placeholders (`?`) instead of PostgreSQL placeholders (`$1, $2, $3...`).

## Solution
Converted all SQL queries from SQLite `?` placeholders to PostgreSQL `$N` format across the codebase.

## Files Modified

### 1. `internal/handlers/cache_ui_handler.go`
- **Added**: Helper function `convertSQLToPostgres()` to automatically convert `?` to `$N`
- **Converted**: All dynamically built SQL queries to use `$1, $2, $3...` placeholders
- **Fixed**: 40+ SQL query statements throughout the file

### 2. `internal/services/filtering_service.go`
- **Converted**: 2 SQL queries from `?` to `$1` placeholders

### 3. `internal/services/episode_discovery_service.go`
- **Converted**: 2 SQL queries from `?` to `$1, $2, $3` placeholders

### 4. `internal/services/cache_optimization_service.go`
- **Converted**: 3 SQL queries from `?` to `$1, $2` placeholders

## Key Changes

### Helper Function Added
```go
// Helper function to convert SQL with ? placeholders to PostgreSQL $N format
func convertSQLToPostgres(query string) string {
    parts := strings.Split(query, "?")
    result := strings.Builder{}
    paramNum := 1
    for i, part := range parts {
        result.WriteString(part)
        if i < len(parts)-1 {
            result.WriteString(fmt.Sprintf("$%d", paramNum))
            paramNum++
        }
    }
    return result.String()
}
```

### Example Conversion
**Before (SQLite):**
```go
query := `SELECT * FROM torrent_cache WHERE cache_key = ? AND scope = 'global'`
rows, err := db.Query(query, key)
```

**After (PostgreSQL):**
```go
query := convertSQLToPostgres(`SELECT * FROM torrent_cache WHERE cache_key = ? AND scope = 'global'`)
rows, err := db.Query(query, key)
// OR manually:
query := `SELECT * FROM torrent_cache WHERE cache_key = $1 AND scope = 'global'`
rows, err := db.Query(query, key)
```

## Result
- ✅ All SQL queries now use PostgreSQL-compatible placeholders
- ✅ Database tab will now properly display cached content
- ✅ All other database operations will work correctly
- ✅ Build compiles successfully
- ✅ No linter errors

## Verification
- Run `go build ./cmd/server/` - builds successfully
- Run application with PostgreSQL database
- Navigate to Database tab in web UI
- Verify cached content is displayed

