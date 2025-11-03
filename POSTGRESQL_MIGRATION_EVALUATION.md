# PostgreSQL Migration Evaluation

## Executive Summary

**Current State**: SQLite 3 with WAL mode, file-based storage (`/cache/streamx.db`)  
**Known Issue**: WAL checkpoint system is not working, causing potential database growth issues  
**Migration Feasibility**: **Moderate to High Complexity**  
**Recommendation**: **Stronger case for migration** - PostgreSQL eliminates WAL checkpoint issues entirely

**Key Insight**: The current WAL checkpoint management system (200+ lines) is problematic and can be completely removed with PostgreSQL migration, as PostgreSQL handles write-ahead logging automatically through MVCC.

## Current Architecture Analysis

### Database Usage
- **Driver**: `github.com/mattn/go-sqlite3` (CGO required)
- **Interface**: `database/sql` (portable across databases)
- **Storage**: Single file database at `/cache/streamx.db`
- **Mode**: WAL (Write-Ahead Logging) with automatic checkpoint management
- **Tables**: 8 tables (torrent_cache, trakt_cache, metadata_cache, tmdb_images_cache, episode_discovery, conversion_tasks, episode_coverage, infohash_cache)
- **Indexes**: 30+ indexes for performance optimization

### SQLite-Specific Features Identified

#### 1. **PRAGMA Statements** (SQLite-specific)
```go
// Found in: internal/database/database.go
PRAGMA table_info(torrent_cache)           // Schema introspection
PRAGMA page_count                           // Database size
PRAGMA page_size                            // Page size
PRAGMA journal_mode                         // WAL mode checking
PRAGMA cache_size                           // Cache configuration
PRAGMA wal_checkpoint(PASSIVE/RESTART/FULL) // WAL management
```

**PostgreSQL Equivalent**: Requires database-specific functions:
- `information_schema` for schema introspection
- `pg_total_relation_size()` for size calculation
- PostgreSQL uses MVCC instead of WAL mode
- Connection pool settings instead of cache_size

#### 2. **SQL Syntax Differences**
- `INSERT OR REPLACE` → PostgreSQL: `INSERT ... ON CONFLICT ... DO UPDATE`
- `AUTOINCREMENT` → PostgreSQL: `SERIAL` or `GENERATED ALWAYS AS IDENTITY`
- `GROUP_CONCAT()` → PostgreSQL: `string_agg()`
- `sqlite_version()` → PostgreSQL: `version()`

#### 3. **Connection String Parameters**
```go
// Current SQLite DSN:
"file.db?_journal_mode=WAL&_synchronous=NORMAL&_cache_size=10000&_temp_store=memory&_foreign_keys=on"
```
PostgreSQL uses different connection parameters (host, port, user, password, dbname, sslmode)

#### 4. **WAL Checkpoint Management System** ⚠️ **CURRENTLY NOT WORKING**
Entire `internal/utils/wal_checkpoint.go` system (200+ lines) is SQLite-specific:
- Background WAL checkpoint scheduler
- Idle detection and checkpoint triggers
- WAL file size monitoring
- Multiple checkpoint strategies

**Current Status**: System is not functioning properly, causing potential database growth issues

**PostgreSQL**: Uses MVCC (Multi-Version Concurrency Control) with automatic WAL management:
- No manual checkpointing required
- Automatic WAL archiving and recycling
- Built-in autovacuum for maintenance
- No equivalent code needed - eliminates 200+ lines of problematic code

#### 5. **File-Based Operations**
- Database location is a file path: `/cache/streamx.db`
- WAL files: `streamx.db-wal`, `streamx.db-shm`
- Scripts check for WAL file sizes

**PostgreSQL**: Server-based, no file system access needed

## Migration Complexity Assessment

### Low Complexity (Straightforward)
- ✅ **Standard SQL queries**: Most SELECT/INSERT/UPDATE/DELETE statements are compatible
- ✅ **Parameterized queries**: Already using `?` placeholders (need to change to `$1, $2...` for PostgreSQL)
- ✅ **BLOB storage**: PostgreSQL BYTEA is compatible
- ✅ **Primary/Foreign keys**: Same concepts
- ✅ **Indexes**: Similar CREATE INDEX syntax
- ✅ **Transactions**: `BEGIN/COMMIT/ROLLBACK` work the same

### Medium Complexity (Requires Code Changes)
- ⚠️ **INSERT OR REPLACE → ON CONFLICT**: 8 occurrences need refactoring
- ⚠️ **AUTOINCREMENT → SERIAL**: 1 table (conversion_tasks)
- ⚠️ **GROUP_CONCAT → string_agg**: 1 occurrence in duplicate stats
- ⚠️ **Placeholder syntax**: `?` → `$1, $2, $3...` (database/sql handles this with proper driver)
- ⚠️ **Connection management**: Switch from file path to connection string
- ⚠️ **Database initialization**: Schema creation needs PostgreSQL syntax validation

### High Complexity (Significant Refactoring)
- ✅ **WAL Checkpoint System**: Entire `wal_checkpoint.go` (200+ lines) can be **DELETED** (currently not working anyway)
- 🔴 **PRAGMA statements**: 6+ locations need PostgreSQL equivalents
- 🔴 **Database statistics**: `getDatabaseInfo()` uses SQLite-specific queries
- 🔴 **Health checks**: SQLite-specific checks need rewriting
- 🔴 **Deployment**: Move from file-based to server-based database
- 🔴 **Docker setup**: Add PostgreSQL container/service
- 🔴 **Migration scripts**: Need data migration from SQLite to PostgreSQL

## Benefits of PostgreSQL Migration

### 1. **Eliminates WAL Checkpoint Issues** ⭐ **Major Benefit**
- **Current Problem**: WAL checkpoint system is not working, leading to potential:
  - WAL file growth without cleanup
  - Database bloat
  - Manual intervention required
  - Multiple scripts trying to fix WAL issues
- **PostgreSQL Solution**: 
  - Automatic WAL management (no manual checkpointing)
  - Built-in maintenance (autovacuum)
  - No equivalent code needed - removes 200+ lines of broken functionality
  - Eliminates all WAL-related scripts and monitoring code
- **Impact**: Removes entire class of problems and maintenance burden

### 2. **Concurrency & Performance**
- **Current**: SQLite has database-level locking (even with WAL, limited concurrent writes)
- **PostgreSQL**: Row-level locking, better for high-concurrency workloads
- **Impact**: Better performance under load, especially with multiple cache operations

### 3. **Scalability**
- **Current**: File-based, limited to single server
- **PostgreSQL**: Can scale horizontally with read replicas, sharding options
- **Impact**: Future-proof for larger deployments

### 4. **Advanced Features**
- **Full-text search**: Built-in (vs SQLite's FTS extension)
- **JSON operators**: Advanced JSON querying capabilities
- **Array types**: Native array support
- **Window functions**: Better analytics queries
- **Impact**: More powerful querying capabilities

### 5. **Operations & Monitoring**
- **PostgreSQL**: Standard monitoring tools (pg_stat_statements, pgAdmin)
- **Better backups**: pg_dump/pg_restore, point-in-time recovery
- **Replication**: Built-in streaming replication
- **Impact**: Better operational visibility

### 6. **No CGO Dependency**
- **Current**: `go-sqlite3` requires CGO (cross-compilation complexity)
- **PostgreSQL**: Pure Go drivers available (`github.com/lib/pq` or `github.com/jackc/pgx`)
- **Impact**: Easier cross-compilation, simpler build process

## Drawbacks & Risks

### 1. **Complexity Increase**
- **Deployment**: Additional PostgreSQL container/service to manage
- **Configuration**: More complex setup (connection pooling, performance tuning)
- **Resource usage**: PostgreSQL typically uses more memory/CPU than SQLite

### 2. **Migration Effort**
- **Estimated effort**: 40-80 hours of development/testing
- **Risk areas**:
  - Data migration scripts
  - Performance regression testing
  - WAL checkpoint system removal
  - PRAGMA statement replacements

### 3. **Operational Overhead**
- **Current**: Zero configuration (file-based, works out of box)
- **PostgreSQL**: Requires database administration knowledge
- **Backups**: Need to configure and monitor backups separately
- **Updates**: PostgreSQL version management

### 4. **Performance Considerations**
- **Small deployments**: SQLite may be faster for single-user scenarios
- **Network latency**: PostgreSQL adds network overhead (even on localhost)
- **Connection pooling**: Requires careful configuration

### 5. **Docker Complexity**
- **Current**: Single container with embedded database
- **PostgreSQL**: Requires separate container, volume management, init scripts

## Required Changes

### 1. **Dependencies** (go.mod)
```go
// Remove:
github.com/mattn/go-sqlite3 v1.14.22

// Add:
github.com/lib/pq v1.10.9  // PostgreSQL driver
// OR
github.com/jackc/pgx/v5    // Alternative pure Go driver
```

### 2. **Database Connection** (internal/database/database.go)
```go
// Current:
db, err := sql.Open("sqlite3", dsn)

// PostgreSQL:
db, err := sql.Open("postgres", "host=localhost port=5432 user=streamx dbname=streamx sslmode=disable")
```

### 3. **SQL Syntax Updates**
- Replace all `INSERT OR REPLACE` with `INSERT ... ON CONFLICT ... DO UPDATE`
- Replace `AUTOINCREMENT` with `SERIAL` or `GENERATED ALWAYS AS IDENTITY`
- Replace `GROUP_CONCAT` with `string_agg`
- Update placeholder syntax if using manual queries (database/sql handles this automatically with proper driver)

### 4. **Remove WAL Checkpoint System** (Currently Broken - Safe to Delete)
- ✅ Delete `internal/utils/wal_checkpoint.go` (200+ lines - not working anyway)
- ✅ Remove WAL checkpoint initialization calls from `database.go`
- ✅ Remove WAL checkpoint manager from `utils` package
- ✅ Delete WAL-related scripts:
  - `scripts/fix-wal.bat`
  - `scripts/fix-wal-simple.ps1`
  - `scripts/fix-wal-emergency.ps1`
  - `scripts/fix-wal-emergency.go`
  - `scripts/monitor-wal.sh`
- ✅ Remove WAL checkpoint references from handlers
- **Benefit**: Eliminates entire broken subsystem - PostgreSQL handles this automatically

### 5. **Update PRAGMA Statements**
- Replace `PRAGMA table_info()` with `information_schema.columns`
- Replace `PRAGMA page_count/page_size` with `pg_total_relation_size()`
- Replace `sqlite_version()` with `version()`
- Remove journal_mode and cache_size PRAGMAs

### 6. **Docker Configuration** (docker-compose.yml)
```yaml
services:
  postgres:
    image: postgres:15-alpine
    environment:
      POSTGRES_USER: streamx
      POSTGRES_PASSWORD: streamx_password
      POSTGRES_DB: streamx
    volumes:
      - postgres-data:/var/lib/postgresql/data
    networks:
      - streamx
  
  streamx:
    depends_on:
      - postgres
    environment:
      - DATABASE_URL=postgres://streamx:streamx_password@postgres:5432/streamx?sslmode=disable
```

### 7. **Environment Variables** (env.example)
```env
# Database Configuration
DATABASE_URL=postgres://user:password@host:5432/dbname?sslmode=disable
# Or individual components:
POSTGRES_HOST=postgres
POSTGRES_PORT=5432
POSTGRES_USER=streamx
POSTGRES_PASSWORD=streamx_password
POSTGRES_DB=streamx
```

## Migration Strategy

### Phase 1: Preparation (1-2 weeks)
1. Add PostgreSQL driver alongside SQLite (dual support)
2. Create database abstraction layer
3. Write migration scripts (SQLite → PostgreSQL)
4. Set up PostgreSQL in development environment

### Phase 2: Implementation (2-3 weeks)
1. Replace SQLite-specific SQL with PostgreSQL equivalents
2. Remove WAL checkpoint system
3. Update connection management
4. Rewrite PRAGMA statements
5. Update health checks and statistics

### Phase 3: Testing (1-2 weeks)
1. Unit tests for all database operations
2. Integration tests with PostgreSQL
3. Performance benchmarking
4. Data migration validation
5. Rollback testing

### Phase 4: Deployment (1 week)
1. Update Docker configuration
2. Create migration documentation
3. Deploy to staging
4. Production deployment with data migration

## Recommendations

### ✅ **Consider Migration If:**
- **WAL checkpoint issues are problematic** (currently not working) ⭐
- You need better concurrent write performance
- You plan to scale horizontally
- You want advanced SQL features (JSON queries, full-text search)
- You have multiple services that need database access
- You want better operational tooling
- You want to eliminate the entire WAL checkpoint maintenance burden

### ❌ **Stay with SQLite If:**
- Single-server deployment is sufficient
- Current performance is acceptable
- Minimal operational overhead is preferred
- Deployment simplicity is critical
- Resource constraints (PostgreSQL uses more RAM/CPU)

### 🎯 **Alternative Approach: Hybrid Solution**
Consider keeping SQLite for local/simple deployments and adding PostgreSQL as an option:
- Use environment variable to select database backend
- Share common database interface
- Allow users to choose based on their needs

## Conclusion

**Migration Complexity**: **Medium-High**  
**Estimated Effort**: **40-80 hours** (but removes 200+ lines of broken WAL code)  
**Risk Level**: **Medium** (well-understood migration, but significant code changes)

The migration is **technically feasible** and provides multiple benefits:
1. **Eliminates broken WAL checkpoint system** - removes 200+ lines of problematic code
2. Better concurrency and scaling capabilities
3. Advanced SQL features
4. No CGO dependency

**Updated Recommendation**: 
- **Given WAL checkpoint issues**: Migration becomes more attractive - eliminates entire problematic subsystem
- **Short term**: If WAL issues are causing problems, migration provides immediate relief
- **Long term**: Better foundation for scaling and advanced features
- **Alternative**: Implement database abstraction layer to support both backends (keeps migration path open)

