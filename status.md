# StreamX Services Analysis

## Overview
StreamX is a Stremio addon that provides torrent streaming capabilities with advanced caching, metadata integration, and automated downloading features. The system consists of 15 main services that work together to provide a comprehensive streaming solution.

## Service Architecture

### Core Services

#### 1. **CacheService** (`internal/services/cache_service.go`)
**Purpose**: Centralized cache management for all cached data including torrents, metadata, and indexer information.

**Dependencies**:
- `database.Database` - SQLite database for persistent storage
- `cache.PersistentCache` - File-based cache for temporary data
- `prowlarr.ProwlarrClient` - Torrent indexer API client
- `tmdb.TMDBClient` - The Movie Database API client
- `trakt.TraktClient` - Trakt.tv API client

**Functionality**:
- Manages cache keys and TTL (Time To Live) for different data types
- Handles cache invalidation and cleanup
- Provides unified cache interface for all services
- Supports both memory and persistent caching strategies

#### 2. **CacheRequestService** (`internal/services/cache_request_service.go`)
**Purpose**: Handles cache request management and optimization.

**Dependencies**:
- `CacheService` - Core caching functionality
- `database.Database` - Database operations

**Functionality**:
- Manages cache request queuing and prioritization
- Handles cache request deduplication
- Provides cache request statistics and monitoring
- Optimizes cache hit rates

#### 3. **CacheOptimizationService** (`internal/services/cache_optimization_service.go`)
**Purpose**: Optimizes cache performance and memory usage.

**Dependencies**:
- `CacheService` - Core caching functionality
- `database.Database` - Database operations

**Functionality**:
- Analyzes cache usage patterns
- Implements cache eviction strategies
- Optimizes cache size and performance
- Provides cache performance metrics

#### 4. **ConversionWorkerService** (`internal/services/conversion_worker_service.go`)
**Purpose**: Handles media file conversion and processing.

**Dependencies**:
- `CacheService` - Cache management
- `database.Database` - Database operations

**Functionality**:
- Manages media conversion workers
- Handles file format conversion (e.g., MKV to MP4)
- Provides conversion progress tracking
- Optimizes conversion performance

### Data Services

#### 5. **EpisodeCoverageService** (`internal/services/episode_coverage_service.go`)
**Purpose**: Manages episode coverage data and tracking.

**Dependencies**:
- `database.Database` - Database operations
- `CacheService` - Cache management
- `prowlarr.ProwlarrClient` - Torrent indexer access

**Functionality**:
- Tracks episode availability across different sources
- Manages episode coverage statistics
- Handles episode metadata updates
- Provides episode coverage analytics

#### 6. **EpisodeDiscoveryService** (`internal/services/episode_discovery_service.go`)
**Purpose**: Discovers and manages episode information.

**Dependencies**:
- `database.Database` - Database operations
- `CacheService` - Cache management
- `tmdb.TMDBClient` - Movie/TV database access
- `trakt.TraktClient` - Trakt.tv integration

**Functionality**:
- Discovers new episodes from various sources
- Manages episode metadata and information
- Handles episode discovery scheduling
- Provides episode discovery statistics

#### 7. **SeriesService** (`internal/services/series_service.go`)
**Purpose**: Manages TV series information and metadata.

**Dependencies**:
- `database.Database` - Database operations
- `CacheService` - Cache management
- `tmdb.TMDBClient` - Movie/TV database access
- `trakt.TraktClient` - Trakt.tv integration

**Functionality**:
- Manages series metadata and information
- Handles series updates and synchronization
- Provides series search and discovery
- Manages series-related cache data

#### 8. **MetadataService** (`internal/services/metadata_service.go`)
**Purpose**: Centralized metadata management for all media content.

**Dependencies**:
- `database.Database` - Database operations
- `CacheService` - Cache management
- `tmdb.TMDBClient` - Movie/TV database access
- `trakt.TraktClient` - Trakt.tv integration

**Functionality**:
- Manages metadata for movies, TV shows, and episodes
- Handles metadata synchronization and updates
- Provides metadata search and discovery
- Manages metadata cache and optimization

### External API Services

#### 9. **TMDBService** (`internal/services/tmdb_service.go`)
**Purpose**: Interfaces with The Movie Database (TMDB) API.

**Dependencies**:
- `tmdb.TMDBClient` - TMDB API client
- `CacheService` - Cache management

**Functionality**:
- Fetches movie and TV show metadata from TMDB
- Handles TMDB API rate limiting and authentication
- Provides TMDB data caching and optimization
- Manages TMDB API error handling

#### 10. **TraktService** (`internal/services/trakt_service.go`)
**Purpose**: Interfaces with Trakt.tv API for user data and recommendations.

**Dependencies**:
- `trakt.TraktClient` - Trakt.tv API client
- `CacheService` - Cache management

**Functionality**:
- Fetches user watch history and preferences from Trakt.tv
- Handles Trakt.tv API authentication and rate limiting
- Provides Trakt.tv data caching and optimization
- Manages Trakt.tv API error handling

#### 11. **TorrentService** (`internal/services/torrent_service.go`)
**Purpose**: Manages torrent operations and metadata.

**Dependencies**:
- `prowlarr.ProwlarrClient` - Torrent indexer access
- `CacheService` - Cache management
- `database.Database` - Database operations

**Functionality**:
- Manages torrent metadata and information
- Handles torrent search and discovery
- Provides torrent quality and format management
- Manages torrent-related cache data

#### 12. **TransmissionService** (`internal/services/transmission_service.go`)
**Purpose**: Interfaces with Transmission BitTorrent client.

**Dependencies**:
- `transmission.TransmissionClient` - Transmission API client
- `CacheService` - Cache management
- `database.Database` - Database operations

**Functionality**:
- Manages torrent downloads through Transmission
- Handles Transmission API communication
- Provides download progress tracking
- Manages Transmission configuration and settings

### Filtering and Processing Services

#### 13. **FilteringService** (`internal/services/filtering_service.go`)
**Purpose**: Provides content filtering and quality management.

**Dependencies**:
- `CacheService` - Cache management
- `database.Database` - Database operations

**Functionality**:
- Filters content based on quality, format, and other criteria
- Manages content quality preferences
- Provides content filtering rules and configuration
- Handles content filtering optimization

#### 14. **UnifiedFilteringService** (`internal/services/unified_filtering_service.go`)
**Purpose**: Unified filtering system for all content types.

**Dependencies**:
- `FilteringService` - Core filtering functionality
- `CacheService` - Cache management
- `database.Database` - Database operations

**Functionality**:
- Provides unified filtering across all content types
- Manages complex filtering rules and logic
- Handles filtering performance optimization
- Provides filtering statistics and analytics

#### 15. **CoverageRules** (`internal/services/coverage_rules.go`)
**Purpose**: Defines and manages coverage rules for content availability.

**Dependencies**:
- `database.Database` - Database operations
- `CacheService` - Cache management

**Functionality**:
- Defines coverage rules for different content types
- Manages coverage rule evaluation and application
- Provides coverage rule configuration and management
- Handles coverage rule optimization

## Detailed Service Analysis

### Core Services

#### 1. **CacheService** (`internal/services/cache_service.go`)
**Purpose**: Centralized cache management for all cached data including torrents, metadata, and indexer information.

**Key Features**:
- **Persistent SQLite Storage**: All cache data stored in SQLite database with WAL mode
- **Multi-tier Caching**: Supports both memory and persistent file-based caching
- **Cache Hit/Miss Tracking**: Real-time statistics for torrent, metadata, and Trakt cache performance
- **Smart Cache Warming**: Intelligent pre-caching for new installations based on database size
- **Cache Optimization**: Automatic pruning of torrent lists to top N entries based on quality scores
- **Per-entry Configuration**: Supports custom prune settings per cache key
- **Cache Key Management**: Generates normalized cache keys for consistent access

**Dependencies**:
- `database.Database` - SQLite database for persistent storage
- `cache.PersistentCache` - File-based cache for temporary data
- `prowlarr.ProwlarrClient` - Torrent indexer API client
- `tmdb.TMDBClient` - The Movie Database API client
- `trakt.TraktClient` - Trakt.tv API client

**Configuration**:
- `defaultPruneTopN`: Global default number of torrents to keep per cache entry (default: 5)
- `defaultMinSeeders`: Global minimum seeders requirement (default: 1)
- `indexerCacheExpiry`: Indexer cache TTL (5 minutes)

**Performance Features**:
- Cache hit rate tracking and reporting
- Automatic cache cleanup and maintenance
- Smart startup pre-caching for new installations
- Background cache warming processes

#### 2. **CacheRequestService** (`internal/services/cache_request_service.go`)
**Purpose**: Handles cache request management and optimization for manual content caching.

**Key Features**:
- **Asynchronous Processing**: Background processing of cache requests
- **Force Refresh Support**: Bypass existing cache checks for fresh data
- **User-defined Filtering**: Apply user preferences during cache-time filtering
- **Metadata Validation**: Ensure torrents have correct IMDB IDs and metadata
- **Per-entry Prune Configuration**: Store custom prune settings per cache entry
- **Request Tracking**: Store and track cache request status and results

**Dependencies**:
- `CacheService` - Core caching functionality
- `database.Database` - Database operations
- `prowlarr.Prowlarr` - Torrent search capabilities
- `TorrentService` - Torrent processing and parsing

**Request Types**:
- **Normal Cache Request**: Check existing cache before processing
- **Force Refresh Request**: Bypass cache checks for fresh data
- **Movie Caching**: Search and cache movie torrents
- **Series Caching**: Search and cache series episodes with season/episode parsing

**Quality Assurance**:
- IMDB ID validation for torrents
- Season/episode metadata validation for series
- User-defined quality and size filtering
- Minimum seeders enforcement

#### 3. **CacheOptimizationService** (`internal/services/cache_optimization_service.go`)
**Purpose**: Optimizes cache performance and memory usage through intelligent pruning and cleanup.

**Key Features**:
- **Daily Optimization Scheduler**: Runs at 3 PM daily for cache maintenance
- **Multi-step Optimization Process**:
  1. Fix corrupted IMDB IDs in database
  2. Clean up ambiguous series-level entries
  3. Optimize torrent quality and pruning
- **IMDB ID Normalization**: Convert between numeric and tt-prefixed formats
- **Ambiguous Entry Cleanup**: Remove series-level entries when episode-specific ones exist
- **Quality-based Pruning**: Keep only top N torrents based on user-defined sorting methods
- **Per-entry Configuration Support**: Respect custom prune settings per cache key

**Dependencies**:
- `database.Database` - Database operations
- `config.UserConfig` - User configuration for optimization settings

**Optimization Methods**:
- **Quality Score Sorting**: Default method using comprehensive quality scoring
- **Size-based Sorting**: Keep largest files (often higher quality)
- **Seeder-based Sorting**: Prioritize torrents with more seeders
- **Resolution-based Sorting**: Prioritize higher resolution content
- **Date-based Sorting**: Keep newest content

**Configuration**:
- `PruneTopN`: Number of torrents to keep per entry
- `MinScore`: Minimum quality score threshold
- `CacheMinSeeders`: Minimum seeders requirement
- `SortMethod`: User's preferred sorting method

#### 4. **ConversionWorkerService** (`internal/services/conversion_worker_service.go`)
**Purpose**: Handles media file conversion and processing operations.

**Key Features**:
- **Background Processing**: Asynchronous conversion of media files
- **Format Support**: Convert between various media formats (MKV, MP4, etc.)
- **Progress Tracking**: Monitor conversion progress and status
- **Worker Management**: Manage multiple conversion workers
- **Queue Management**: Handle conversion job queuing and prioritization

**Dependencies**:
- `CacheService` - Cache management
- `database.Database` - Database operations for job tracking

**Background Task Management**:
- Priority-based task scheduling
- State management (pending, in_progress, done, failed)
- Retry logic with attempt tracking

### Data Services

#### 5. **EpisodeCoverageService** (`internal/services/episode_coverage_service.go`)
**Purpose**: Manages episode coverage data and provides comprehensive coverage analysis.

**Key Features**:
- **Coverage Analysis**: Analyze episode availability and quality distribution
- **Gap Detection**: Identify missing episodes, quality gaps, and single-source episodes
- **Severity Classification**: Categorize gaps as critical, high, medium, or low priority
- **Recommendations**: Provide actionable recommendations for improving coverage
- **Export Capabilities**: Export coverage reports in JSON and CSV formats
- **Series-wide Analysis**: Comprehensive coverage summary across all seasons

**Dependencies**:
- `database.Database` - Database operations
- `CacheService` - Cache management
- `EpisodeDiscoveryService` - Episode discovery data

**Coverage Metrics**:
- **Total Episodes**: Estimated total episodes in season
- **Discovered Episodes**: Episodes with available torrents
- **Coverage Percentage**: Percentage of episodes with available content
- **Quality Distribution**: Breakdown of available qualities
- **Gap Analysis**: Detailed analysis of coverage gaps

**Gap Types**:
- **Missing Episodes**: Completely unavailable episodes
- **Low Quality**: Episodes with only low-quality options
- **Single Source**: Episodes with only one torrent source

**Severity Levels**:
- **Critical**: Early episodes (1-3) or essential content
- **High**: Important episodes (4-6) or significant gaps
- **Medium**: Mid-season episodes or moderate quality issues
- **Low**: Late episodes or minor quality concerns

#### 6. **EpisodeDiscoveryService** (`internal/services/episode_discovery_service.go`)
**Purpose**: Discovers and manages episode information from torrent sources.

**Key Features**:
- **Efficient Season-wide Search**: Search entire seasons at once instead of per-episode
- **Cached Series Results**: 48-hour cache for series search results to reduce API calls
- **Episode Parsing**: Extract season/episode information from torrent titles
- **Quality Detection**: Identify and normalize quality information
- **Proactive Discovery**: Background service for discovering episodes from popular shows
- **Ambiguous Entry Conversion**: Convert series-level cache entries to episode-specific ones
- **Force Refresh**: Bypass cache for fresh discovery data

**Dependencies**:
- `database.Database` - Database operations
- `CacheService` - Cache management
- `tmdb.TMDBClient` - Movie/TV database access
- `trakt.TraktClient` - Trakt.tv integration
- `prowlarr.Prowlarr` - Torrent indexer access

**Discovery Process**:
1. **Series Search**: Search for entire series torrents
2. **Episode Extraction**: Parse season/episode from torrent titles
3. **Quality Analysis**: Determine and normalize quality information
4. **Database Storage**: Store discovered episodes and coverage data
5. **Cache Conversion**: Convert to episode-specific torrent cache entries

**Caching Strategy**:
- **Series Search Cache**: 48-hour TTL for series search results
- **Series Name Cache**: 10-minute TTL for series name lookups
- **Indexer Cache**: 5-minute TTL for indexer information

**Proactive Discovery**:
- Runs every 6 hours
- Discovers episodes for popular, trending, and most-watched shows
- Processes 1-3 seasons based on show priority
- Skips recently discovered content (12-hour threshold)

#### 7. **SeriesService** (`internal/services/series_service.go`)
**Purpose**: Manages TV series information and provides series-specific matching logic.

**Key Features**:
- **Season/Episode Matching**: Advanced logic for matching torrents to requested episodes
- **Title Similarity**: Levenshtein distance and token matching for title comparison
- **IMDB ID Validation**: Authoritative matching using IMDB IDs
- **Regex Fallback**: Multiple regex patterns for extracting season/episode information
- **Verbose Debugging**: Detailed logging for series matching issues
- **Episode Availability**: Check if specific episodes are available
- **Coverage Integration**: Integration with episode discovery and coverage services

**Dependencies**:
- `EpisodeDiscoveryService` - Episode discovery data
- `EpisodeCoverageService` - Coverage analysis

**Matching Logic**:
1. **Metadata Validation**: Ensure required metadata is present
2. **Season Matching**: Check parsed season against requested season
3. **Episode Matching**: Check parsed episode against requested episode
4. **IMDB Validation**: Use IMDB ID for authoritative matching
5. **Title Similarity**: Fallback to title matching with distance threshold
6. **Token Matching**: Check for common words between titles

**Regex Patterns**:
- `S(\d{1,2})[ ._-]?E(\d{1,2})`: Standard S01E01 format
- `season[ ._-]?(\d{1,2})[\s,:;-]+episode[ ._-]?(\d{1,2})`: Full format
- `season[ ._-]?(\d{1,2})`: Season-only format

**Configuration**:
- `diffThreshold`: Maximum Levenshtein distance for title matching (default: 6)
- `verboseDebug`: Enable detailed debug logging

#### 8. **MetadataService** (`internal/services/metadata_service.go`)
**Purpose**: Centralized metadata management for all media content.

**Key Features**:
- **CineMeta Integration**: Fetch metadata from CineMeta API
- **URL Decoding**: Handle encoded content IDs for robust metadata retrieval
- **Persistent Caching**: Store metadata in SQLite database
- **Cache Statistics**: Track metadata cache performance
- **Debug Information**: Provide detailed metadata service status

**Dependencies**:
- `database.Database` - Database operations
- `cinemeta.CineMeta` - CineMeta API client

**Metadata Types**:
- **Movies**: Movie metadata including title, year, IMDB ID
- **Series**: TV series metadata including title, years, IMDB ID

**Caching Strategy**:
- **Cache Key Format**: `cinemeta_{contentType}_{contentID}`
- **Persistent Storage**: All metadata stored in SQLite database
- **No Expiration**: Metadata cached indefinitely (refresh-only strategy)

**Error Handling**:
- **Graceful Degradation**: Return errors instead of fake metadata
- **URL Decoding**: Attempt to decode content IDs for better matching
- **Logging**: Detailed logging for debugging metadata issues

### External API Services

#### 9. **TMDBService** (`internal/services/tmdb_service.go`)
**Purpose**: Interfaces with The Movie Database (TMDB) API for movie metadata and pre-caching.

**Key Features**:
- **Nightly Pre-caching**: Scheduled pre-caching at 2:00 AM daily
- **Multiple Movie Sources**: Popular, top-rated, upcoming, now-playing movies
- **Genre-based Caching**: Pre-cache movies by genre (Action, Comedy, Drama, Horror, Sci-Fi)
- **Year-based Caching**: Pre-cache movies from current and previous years
- **Concurrent InfoHash Fetching**: Parallel fetching of torrent InfoHashes
- **Force Refresh Support**: Bypass existing cache for fresh data

**Dependencies**:
- `tmdb.TMDBClient` - TMDB API client
- `tmdb.TMDBCache` - TMDB data caching
- `database.Database` - Database operations
- `prowlarr.Prowlarr` - Torrent search capabilities

**Pre-caching Strategy**:
- **Popular Movies**: 5 pages (100 movies)
- **Top Rated Movies**: 5 pages (100 movies)
- **Upcoming Movies**: 3 pages (60 movies)
- **Now Playing Movies**: 3 pages (60 movies)
- **Genre Movies**: 2 pages per genre (10 movies per genre)
- **Year Movies**: 2 pages per year (40 movies per year)

**Performance Optimizations**:
- **Concurrent Processing**: Up to 10 concurrent InfoHash requests
- **Cache Validation**: Check existing cache before processing
- **Error Handling**: Graceful handling of API failures

#### 10. **TraktService** (`internal/services/trakt_service.go`)
**Purpose**: Interfaces with Trakt.tv API for user data, recommendations, and pre-caching.

**Key Features**:
- **User Data Integration**: Fetch user watch history and preferences
- **Pre-caching**: Background pre-caching of popular and trending content
- **Authentication**: Handle Trakt.tv API authentication and rate limiting
- **Cache Management**: Persistent caching of Trakt.tv data
- **Background Services**: Automated background data refresh

**Dependencies**:
- `trakt.TraktClient` - Trakt.tv API client
- `database.TraktCache` - Trakt.tv data caching
- `CacheService` - Cache management
- `prowlarr.Prowlarr` - Torrent indexer access

**Pre-caching Categories**:
- **Popular Movies**: Top popular movies from Trakt
- **Trending Movies**: Currently trending movies
- **Popular Shows**: Popular TV series
- **Trending Shows**: Currently trending TV series
- **Most Watched**: Most watched content by users

**Background Services**:
- **Cache Warming**: Background warming of Trakt cache
- **Data Refresh**: Periodic refresh of user data
- **Pre-caching**: Automated pre-caching of popular content

#### 11. **TorrentService** (`internal/services/torrent_service.go`)
**Purpose**: Manages torrent operations, search, and processing.

**Key Features**:
- **Multi-indexer Search**: Search across all configured Prowlarr indexers
- **Tag-based Filtering**: Filter indexers by user-defined tags
- **Season-wide Search**: Efficient whole-season searches for series
- **InfoHash Enrichment**: Fetch and cache torrent InfoHashes
- **Quality Filtering**: Filter torrents by size, resolution, and quality
- **Auto-cleanup**: Background cleanup of completed torrents
- **Download Management**: Send torrents to Transmission for downloading

**Dependencies**:
- `prowlarr.Prowlarr` - Torrent indexer access
- `CacheService` - Cache management
- `database.Database` - Database operations
- `MetadataService` - Metadata retrieval
- `TransmissionService` - Download management

**Search Strategies**:
- **Direct Tag Search**: Search using specific indexer tags
- **Fan-out Search**: Search all enabled indexers
- **Season-wide Search**: Search entire seasons for efficiency
- **Fallback Search**: Alternative search patterns for better results

**Quality Management**:
- **Size Limits**: 100MB minimum, 30GB maximum
- **Resolution Support**: 360p to 4K resolution support
- **Quality Avoidance**: Filter out cam, telesync, and other low-quality sources
- **Seeder Requirements**: Minimum seeder count enforcement

**Auto-cleanup Features**:
- **Configurable Intervals**: Default 30-minute cleanup intervals
- **Ratio-based Cleanup**: Remove torrents that have reached seed ratio
- **Status-based Cleanup**: Remove finished torrents that are no longer seeding
- **Data Deletion**: Option to delete torrent data along with torrent

#### 12. **TransmissionService** (`internal/services/transmission_service.go`)
**Purpose**: Interfaces with Transmission BitTorrent client for download management.

**Key Features**:
- **RPC Communication**: Full Transmission RPC API support
- **Authentication**: Support for username/password authentication
- **CSRF Protection**: Handle Transmission's CSRF protection
- **Tag-based Filtering**: Filter downloads based on indexer tags
- **Settings Synchronization**: Sync seeding limits and other settings
- **Torrent Management**: Add, remove, and monitor torrents
- **Background Sync**: Continuous synchronization of settings

**Dependencies**:
- `config.DownloadConfig` - Download configuration management
- `config.UserConfig` - User configuration

**Configuration Management**:
- **Connection Settings**: URL, username, password configuration
- **Seeding Limits**: Ratio and idle time limits
- **Download Settings**: Enable/disable downloads, tag filtering
- **Persistent Storage**: Save configuration to YAML files

**Download Features**:
- **Magnet Support**: Send magnet URLs to Transmission
- **Tag Filtering**: Filter downloads based on indexer tags
- **Retry Logic**: Automatic retry on connection failures
- **Session Management**: Handle Transmission session IDs

**Settings Synchronization**:
- **Ratio Limits**: Set seed ratio limits
- **Idle Limits**: Set idle seeding time limits
- **Background Sync**: Continuous sync with exponential backoff
- **Force Sync**: Manual sync regardless of last sync time

**Torrent Management**:
- **Status Monitoring**: Track torrent status and progress
- **Cleanup Operations**: Remove completed torrents
- **Statistics**: Calculate upload ratios and seeding statistics
- **Debug Information**: Comprehensive debug and status information

### Filtering and Processing Services

#### 13. **FilteringService** (`internal/services/filtering_service.go`)
**Purpose**: Provides centralized content filtering and quality management.

**Key Features**:
- **Unified Filtering**: Single source of truth for all filtering logic
- **User Configuration**: Respect user-defined quality and size preferences
- **Quality Scoring**: Advanced quality scoring for torrents
- **Fallback Logic**: Provide fallback results when filters are too restrictive
- **Series-specific Filtering**: Special handling for series content
- **Score-based Filtering**: Filter based on calculated quality scores

**Dependencies**:
- `config.UserConfig` - User configuration
- `utils` - Quality scoring utilities

**Filtering Criteria**:
- **Resolution**: Minimum and maximum resolution limits
- **Size**: Minimum and maximum file size limits
- **Seeders**: Minimum seeder count requirements
- **Quality**: Exclude specific quality types (cam, telesync, etc.)
- **Score**: Minimum quality score threshold

**Quality Scoring**:
- **Movie Scoring**: Comprehensive scoring for movie torrents
- **Series Scoring**: Specialized scoring for series content
- **Configurable Thresholds**: User-defined minimum score requirements

**Fallback Strategy**:
- **Top N Results**: Return best N results when filters are too restrictive
- **Series Prioritization**: Prioritize exact season/episode matches for series
- **Quality Sorting**: Sort by quality score when providing fallbacks

#### 14. **UnifiedFilteringService** (`internal/services/unified_filtering_service.go`)
**Purpose**: Unified filtering system for all content types with user configuration.

**Key Features**:
- **User Configuration Integration**: Use unified user configuration
- **Multiple Sorting Methods**: Support for quality, size, seeders, resolution, and date sorting
- **Filter Application**: Apply user-defined filters consistently
- **Sorting Application**: Apply user-defined sorting methods
- **Performance Logging**: Track filtering and sorting performance

**Dependencies**:
- `config.UserConfig` - User configuration
- `utils` - Sorting utilities

**Sorting Methods**:
- **Quality**: Sort by comprehensive quality score (default)
- **Size**: Sort by file size (largest first)
- **Seeders**: Sort by seeder count (highest first)
- **Resolution**: Sort by resolution (highest first)
- **Date**: Sort by date (newest first)

**Filtering Process**:
1. **Resolution Check**: Validate against min/max resolution
2. **Size Check**: Validate against min/max file size
3. **Seeder Check**: Validate against minimum seeder count
4. **Quality Check**: Exclude specified quality types
5. **Sorting**: Apply user-defined sorting method

**Performance Features**:
- **Batch Processing**: Process multiple records efficiently
- **Logging**: Track filtering and sorting performance
- **Adapter Pattern**: Flexible interface for different record types

#### 15. **CoverageRules** (`internal/services/coverage_rules.go`)
**Purpose**: Defines and manages coverage rules for content availability and quality assessment.

**Key Features**:
- **Quality Normalization**: Standardize quality labels across the system
- **Quality Ranking**: Provide numerical rankings for quality comparison
- **Quality Classification**: Categorize qualities as high, medium, or low
- **Severity Calculation**: Calculate severity levels for missing episodes
- **Quality Comparison**: Compare quality levels for better selection

**Quality Standards**:
- **4K/2160p**: Highest quality tier
- **1080p**: High quality tier
- **720p**: Medium quality tier
- **480p/HD**: Medium-low quality tier
- **SD**: Low quality tier
- **Unknown**: Unclassified quality

**Severity Rules**:
- **Critical**: Episodes 1-3 (essential content)
- **High**: Episodes 4-6 (important content)
- **Medium**: Episodes in first half of season
- **Low**: Episodes in second half of season

**Quality Functions**:
- **NormalizeQuality**: Convert various quality strings to standard format
- **QualityRank**: Get numerical ranking for quality comparison
- **IsHighQuality**: Check if quality is 1080p or better
- **IsMediumQuality**: Check if quality is 720p or HD
- **IsLowQuality**: Check if quality is SD or unknown
- **IsBetterQuality**: Compare two quality levels

## Technical Architecture Details

### Service Initialization and Lifecycle

#### Application Bootstrap Process
The StreamX addon follows a sophisticated initialization pattern:

1. **Configuration Loading**: YAML configuration is loaded with fallback to environment variables
2. **Database Initialization**: SQLite database with WAL mode and performance optimizations
3. **Service Construction**: Services are initialized with dependency injection
4. **Background Service Startup**: Background workers are started after main initialization
5. **HTTP Server Setup**: Fiber-based HTTP server with middleware stack

#### Service Dependency Graph
```
Addon (Main Container)
├── Database (SQLite with WAL mode)
├── PrimaryCache (File-based persistent cache)
├── CacheService (Central cache coordinator)
│   ├── Database
│   ├── PersistentCache
│   ├── TraktService
│   ├── TMDBService
│   ├── EpisodeDiscoveryService
│   └── EpisodeCoverageService
├── TraktService
│   ├── TraktClient
│   ├── TraktCache
│   ├── Database
│   ├── ProwlarrClient
│   ├── CacheOptimizationService
│   ├── SeriesService
│   ├── EpisodeDiscoveryService
│   └── CineMetaClient
├── TMDBService
│   ├── TMDBClient
│   ├── TMDBCache
│   ├── Database
│   └── ProwlarrClient
├── TorrentService
│   ├── Database
│   ├── MetadataService
│   ├── TransmissionService
│   ├── CacheService
│   └── ProwlarrClient
├── TransmissionService
│   ├── DownloadConfig
│   └── UserConfig
├── MetadataService
│   ├── CineMetaClient
│   └── Database
├── EpisodeDiscoveryService
│   ├── Database
│   ├── ProwlarrClient
│   ├── CacheService
│   └── CineMetaClient
├── EpisodeCoverageService
│   ├── Database
│   ├── EpisodeDiscoveryService
│   └── CacheService
├── SeriesService
│   ├── EpisodeDiscoveryService
│   └── EpisodeCoverageService
├── CacheOptimizationService
│   └── Database
├── CacheRequestService
│   ├── Database
│   ├── ProwlarrClient
│   ├── CacheService
│   └── TorrentService
└── ConversionWorkerService
    ├── CacheService
    └── Database
```

### Database Schema Architecture

#### Core Tables
1. **torrent_cache**: Primary torrent results storage
   - Normalized columns: cache_key, scope, dimension, imdb_id, season, episode
   - Metadata: title, content_type, torrent_count, best_quality, max_seeders
   - Payload: torrents (BLOB with serialized torrent data)
   - Timestamps: created_at, last_accessed

2. **trakt_cache**: Trakt.tv content caching
   - Category-based storage for trending/popular content
   - JSON payload with content lists

3. **metadata_cache**: General metadata storage
   - Cache key-based storage for various metadata types
   - Type classification for different metadata sources

4. **tmdb_images_cache**: TMDB image data
   - TMDB ID and media type indexed storage
   - Image data caching for performance

5. **episode_discovery**: Episode discovery tracking
   - Series, season, episode tracking
   - Torrent title and quality information
   - Discovery timestamp tracking

6. **conversion_tasks**: Background task queue
   - Priority-based task scheduling
   - State management (pending, in_progress, done, failed)
   - Retry logic with attempt tracking

7. **episode_coverage**: Coverage analysis data
   - Series and season coverage statistics
   - Missing episode tracking
   - Coverage percentage calculations

8. **infohash_cache**: Torrent InfoHash storage
   - GID to InfoHash mapping
   - Quick lookup for torrent metadata

#### Performance Optimizations
- **WAL Mode**: Write-Ahead Logging for better concurrency
- **Indexes**: Comprehensive indexing on frequently queried columns
- **Memory Cache**: 256-entry LRU cache for hot data
- **Connection Pooling**: Optimized SQLite connection settings

### Configuration Management

#### Unified Configuration System
The system uses a hierarchical configuration approach:

1. **YAML Configuration**: Primary configuration source
   - Nested structure with sections for different services
   - Environment variable fallback support
   - Atomic configuration updates

2. **UserConfig**: Unified user preferences
   - Prowlarr settings (URL, API key, tags)
   - Filter configuration (resolution, size, seeders)
   - Sorting preferences (quality, size, seeders, resolution, date)
   - Cache optimization settings

3. **DownloadConfig**: Download management
   - Tag-based filtering (whitelist/blacklist modes)
   - Thread-safe configuration updates
   - Runtime configuration changes

#### Configuration Sections
```yaml
prowlarr:
  url: "http://localhost:9696"
  apiKey: "your-api-key"
  tags: "public,private"

search:
  minResolution: "720"
  maxResolution: "2160"
  minSize: "0.5"
  maxSize: "25.0"
  minSeeders: "10"
  excludedQualities: "cam,telesync,tsrip"
  searchTimeout: "60"

cache:
  sortMethod: "quality"
  pruneTopN: 5
  minScore: 30.0
  cacheMinSeeders: 10

downloads:
  enabled: true
  tags: "public"
  mode: "whitelist"

ssl:
  enabled: true
  domain: "your-domain.com"
  host_ip: "192.168.1.100"
```

### Data Models and Interfaces

#### Core Data Structures

1. **CachedStreamRecord**: Canonical torrent data structure
   ```go
   type CachedStreamRecord struct {
       ContentType    string
       ID             string
       Season         int
       Episode        int
       BaseURL        string
       RemoteAddress  string
       MetaInfo       *MetaInfo
       TitleInfo      *titleparser.MetaInfo
       Indexer        *prowlarr.Indexer
       Torrent        *prowlarr.Torrent
       SearchBySeason bool
   }
   ```

2. **MetaInfo**: Basic metadata structure
   ```go
   type MetaInfo struct {
       Name     string
       FromYear int
       ToYear   int
       IMDBID   uint
   }
   ```

3. **UserDataInterface**: Service configuration interface
   - Provides unified access to user preferences
   - Supports both legacy and new configuration systems
   - Enables service-agnostic configuration access

#### Service Interfaces
- **UserDataInterface**: Unified configuration access
- **streamRecord**: Generic stream record interface
- **MetaInfo**: Metadata interface for type safety

### Background Service Management

#### Service Startup Sequence
1. **TransmissionService**: Settings synchronization
2. **TorrentService**: Torrent cleanup workers
3. **CacheService**: Cache warming and cleanup
4. **TraktService**: Nightly pre-caching
5. **TMDBService**: Nightly pre-caching
6. **EpisodeDiscoveryService**: Proactive episode discovery

#### Background Task Scheduling
- **Daily Optimization**: 3 PM cache optimization
- **Nightly Pre-caching**: 2 AM TMDB/Trakt pre-caching
- **Episode Discovery**: Every 6 hours for popular shows
- **Cache Cleanup**: Periodic cleanup of expired entries
- **Torrent Cleanup**: 30-minute intervals for completed torrents

### Performance Characteristics

#### Caching Strategy
- **Multi-tier Caching**: Memory + Persistent + SQLite
- **Cache Hit Tracking**: Real-time statistics for all cache types
- **Smart Warming**: Intelligent pre-caching based on database size
- **Optimization**: Automatic pruning based on quality scores

#### Concurrency Model
- **Goroutine-based**: Background services run in separate goroutines
- **Channel Communication**: Inter-service communication via channels
- **Mutex Protection**: Thread-safe configuration and state management
- **Context Cancellation**: Graceful shutdown with context propagation

#### Memory Management
- **LRU Cache**: 256-entry memory cache for hot data
- **Bounded Caches**: Size-limited persistent caches
- **Garbage Collection**: Automatic cleanup of expired entries
- **Memory Monitoring**: Cache size tracking and optimization

## Step-by-Step Process Workflows

### 1. Movie Search and Streaming Workflow

#### Phase 1: Request Processing (Synchronous)
1. **Request Reception**: Stremio sends stream request to `/stream/{type}/{id}`
2. **Content ID Decoding**: URL decode content ID (handles encoded IMDB IDs)
3. **User Data Resolution**: 
   - If userData provided: Parse and validate user preferences
   - If no userData: Use environment configuration with optimized defaults
4. **Metadata Retrieval**: Fetch movie metadata from CineMeta API
5. **Cache Key Generation**: Create normalized cache key using IMDB ID and user preferences

#### Phase 2: Cache Check (Synchronous)
6. **Cache Lookup**: Check SQLite database for existing torrent results
7. **Cache Hit Path**: If found and not expired, proceed to Phase 4
8. **Cache Miss Path**: If not found or expired, proceed to Phase 3

#### Phase 3: Torrent Search (Synchronous)
9. **Indexer Retrieval**: Get enabled Prowlarr indexers with user tag filtering
10. **Parallel Search**: Search all enabled indexers concurrently for movie torrents
11. **Result Aggregation**: Collect and deduplicate torrent results from all indexers
12. **Quality Filtering**: Apply user-defined filters (resolution, size, seeders, excluded qualities)
13. **Quality Scoring**: Calculate quality scores for each torrent
14. **Sorting**: Sort torrents by user-defined method (quality, size, seeders, resolution, date)
15. **Result Limiting**: Keep top N results based on user configuration

#### Phase 4: Stream Response (Synchronous)
16. **InfoHash Enrichment**: Fetch InfoHash for top results (up to buffer limit)
17. **Stream Record Creation**: Create Stremio-compatible stream records
18. **Behavior Hints**: Add comprehensive metadata for Stremio display
19. **Response Formatting**: Format results as Stremio stream response
20. **Response Delivery**: Send response to Stremio client

#### Phase 5: Background Processing (Asynchronous)
21. **Background InfoHash Fetching**: Fetch InfoHash for remaining results (non-blocking)
22. **Cache Storage**: Store all results in SQLite database for future requests
23. **Auto-Download**: If downloads enabled, send best torrent to Transmission

### 2. Series Episode Search and Streaming Workflow

#### Phase 1: Request Processing (Synchronous)
1. **Request Reception**: Stremio sends stream request for specific episode
2. **Content ID Parsing**: Extract series IMDB ID, season, and episode numbers
3. **User Data Resolution**: Parse user preferences (same as movie workflow)
4. **Metadata Retrieval**: Fetch series metadata from CineMeta API
5. **Cache Key Generation**: Create episode-specific cache key

#### Phase 2: Cache Check (Synchronous)
6. **Episode Cache Lookup**: Check for episode-specific cached results
7. **Series Cache Fallback**: If episode not found, check for series-level cache
8. **Cache Hit Path**: If found, proceed to Phase 4
9. **Cache Miss Path**: If not found, proceed to Phase 3

#### Phase 3: Episode Discovery (Synchronous)
10. **Series Search Strategy**: Search for entire series torrents (more efficient than per-episode)
11. **Episode Parsing**: Parse season/episode information from torrent titles
12. **Episode Filtering**: Filter torrents for requested season/episode
13. **Quality Analysis**: Determine and normalize quality information
14. **Episode Matching**: Use advanced matching logic (IMDB ID, title similarity, regex patterns)
15. **Result Processing**: Apply same filtering and sorting as movie workflow

#### Phase 4: Stream Response (Synchronous)
16. **Episode-Specific Scoring**: Calculate quality scores considering episode importance
17. **Stream Record Creation**: Create episode-specific stream records
18. **Series Metadata**: Add series-specific behavior hints
19. **Response Formatting**: Format results with episode information
20. **Response Delivery**: Send response to Stremio client

#### Phase 5: Background Processing (Asynchronous)
21. **Full Series Caching**: Trigger background caching of entire series
22. **Episode Discovery**: Store discovered episodes in episode_discovery table
23. **Coverage Analysis**: Update episode coverage statistics
24. **Auto-Download**: If downloads enabled, send best episode torrent to Transmission

### 3. Content Caching and Pre-caching Workflow

#### Manual Cache Request Workflow
1. **Cache Request Initiation**: User requests caching via web UI or API
2. **Request Validation**: Validate IMDB ID, title, and content type
3. **Force Refresh Check**: Determine if existing cache should be bypassed
4. **User Filter Application**: Apply user-defined filtering during cache-time
5. **Torrent Search**: Execute same search process as streaming workflow
6. **Metadata Validation**: Ensure torrents have correct IMDB IDs and metadata
7. **Quality Assurance**: Validate season/episode metadata for series
8. **Cache Storage**: Store filtered results in SQLite database
9. **Request Tracking**: Update cache request status and results

#### Automatic Pre-caching Workflow
1. **Scheduled Trigger**: Background services trigger at configured times
2. **Content Source Selection**: 
   - TMDB: Popular, top-rated, upcoming, now-playing movies
   - Trakt: Popular, trending, most-watched content
3. **Content Prioritization**: Prioritize based on popularity and user preferences
4. **Batch Processing**: Process multiple content items concurrently
5. **Cache Warming**: Pre-populate cache with high-quality torrents
6. **Performance Monitoring**: Track cache hit rates and optimization metrics

#### Episode Discovery Pre-caching
1. **Popular Series Selection**: Identify trending and popular TV series
2. **Season Processing**: Process 1-3 seasons based on show priority
3. **Efficient Season Search**: Search entire seasons instead of individual episodes
4. **Episode Parsing**: Extract episode information from torrent titles
5. **Database Storage**: Store discovered episodes in episode_discovery table
6. **Cache Conversion**: Convert to episode-specific torrent cache entries

### 4. Torrent Download Workflow

#### Download Decision Process
1. **Download Configuration Check**: Verify downloads are enabled
2. **Tag Filtering**: Check if torrent indexer tags match download configuration
3. **Mode Evaluation**: Apply whitelist or blacklist filtering logic
4. **Download Authorization**: Determine if torrent should be downloaded

#### Download Execution Process
1. **Best Torrent Selection**: Select highest quality torrent from filtered results
2. **Transmission Connection**: Establish connection to Transmission RPC API
3. **Authentication**: Handle Transmission authentication and CSRF protection
4. **Magnet URL Processing**: Send magnet URL to Transmission
5. **Download Monitoring**: Track download progress and status
6. **Settings Synchronization**: Sync seeding limits and other settings

#### Download Management Process
1. **Status Monitoring**: Continuously monitor torrent status
2. **Progress Tracking**: Track download progress and seeding statistics
3. **Auto-cleanup**: Remove completed torrents based on ratio and idle time
4. **Data Management**: Optionally delete torrent data along with torrent
5. **Statistics Calculation**: Calculate upload ratios and seeding statistics

### 5. Cache Optimization Workflow

#### Daily Optimization Process (3 PM)
1. **Optimization Trigger**: Scheduled daily optimization at 3 PM
2. **IMDB ID Normalization**: Fix corrupted IMDB IDs in database
3. **Ambiguous Entry Cleanup**: Remove series-level entries when episode-specific ones exist
4. **Quality-based Pruning**: Keep only top N torrents based on quality scores
5. **Per-entry Configuration**: Respect custom prune settings per cache key

#### Cache Pruning Process
1. **Entry Retrieval**: Load torrent cache entry from database
2. **Configuration Application**: Apply per-entry or global prune settings
3. **Quality Scoring**: Calculate quality scores for all torrents
4. **Sorting**: Sort torrents by user-defined method
5. **Filtering**: Apply minimum seeder and quality score thresholds
6. **Pruning**: Keep only top N torrents meeting criteria
7. **Database Update**: Store pruned results back to database

#### Cache Cleanup Process
1. **Expired Entry Detection**: Identify cache entries past their TTL
2. **Memory Cache Cleanup**: Clean up in-memory LRU cache
3. **File Cache Cleanup**: Remove expired file-based cache entries
4. **Database Maintenance**: Optimize SQLite database and clean up unused data
5. **Statistics Update**: Update cache hit/miss statistics

### 6. Background Service Management Workflow

#### Service Startup Sequence
1. **TransmissionService**: Start settings synchronization goroutine
2. **TorrentService**: Start torrent cleanup workers
3. **CacheService**: Initialize cache warming and cleanup processes
4. **TraktService**: Start nightly pre-caching goroutine
5. **TMDBService**: Start nightly pre-caching goroutine
6. **EpisodeDiscoveryService**: Start proactive episode discovery

#### Background Task Scheduling
1. **Daily Optimization**: Cache optimization at 3 PM daily
2. **Nightly Pre-caching**: TMDB/Trakt pre-caching at 2 AM daily
3. **Episode Discovery**: Popular show discovery every 6 hours
4. **Cache Cleanup**: Periodic cleanup of expired entries
5. **Torrent Cleanup**: Completed torrent cleanup every 30 minutes

#### Service Lifecycle Management
1. **Graceful Startup**: Services start in dependency order
2. **Health Monitoring**: Continuous health checks and error recovery
3. **Configuration Updates**: Handle runtime configuration changes
4. **Graceful Shutdown**: Clean shutdown with context cancellation
5. **Resource Cleanup**: Proper cleanup of resources and connections

## Unused Functions Analysis

### Functions That Are Defined But Not Used

Based on analysis of the codebase, the following functions are defined but appear to be unused:

#### 1. **Utility Functions (internal/utils/)**
- **`DeduplicateTorrent()`** in `internal/utils/filtering.go` - Creates a deduplication filter function but not called anywhere
- **`HasMediaExtension()`** in `internal/utils/filtering.go` - Checks for media file extensions but not used
- **`CheckTitleSimilarity()`** in `internal/utils/filtering.go` - Calculates title similarity using Levenshtein distance but not called
- **`ObscureAPIKey()`** in `internal/utils/helpers.go` - Obscures API keys for logging but not used (duplicate of function in other files)
- **`MaskURL()`** in `internal/utils/helpers.go` - Masks URLs for logging but not used
- **`GenerateIndexerSignature()`** in `internal/utils/helpers.go` - Creates indexer signatures but not used

#### 2. **Service Functions (internal/services/)**
- **`NewUnifiedFilteringService()`** in `internal/services/unified_filtering_service.go` - Constructor for unified filtering service but not instantiated anywhere
- **`NewFilteringService()`** in `internal/services/filtering_service.go` - Constructor for filtering service but only used internally within services

#### 3. **Conversion Worker Functions**
- **`Start()`** and **`Stop()`** methods in `internal/services/conversion_worker_service.go` - The ConversionWorkerService is instantiated in the addon but the Start() method is never called, making the service effectively unused

#### 4. **Helper Functions in Services**
- **`getenvFloat()`** in `internal/services/filtering_service.go` - Reads environment variables as float64 but only used internally
- **`convertBack()`** in `internal/services/filtering_service.go` - Converts slice types but only used internally
- **`getenv()`** in `internal/services/series_service.go` - Environment variable helper but only used internally
- **`logDebug()`** in `internal/services/series_service.go` - Debug logging helper but only used internally

### Functions That Are Used But Could Be Optimized

#### 1. **Duplicate Functions**
- **`bytesConvert()`** - Defined in both `internal/addon/bytes_convert.go` and `internal/services/torrent_service.go`
- **`obscureAPIKey()`** - Defined in both `internal/services/torrent_service.go` and `internal/utils/helpers.go`
- **`min()`** - Defined in both `internal/addon/addon.go` and `internal/services/episode_discovery_service.go`

#### 2. **Functions Used Only in Tests**
- **`NewFilteringService()`** - Only used in test files and internal service initialization
- **`NewUnifiedFilteringService()`** - Not used anywhere in the main codebase

### Recommendations for Cleanup

#### 1. **Remove Unused Functions**
```go
// These functions can be safely removed:
- DeduplicateTorrent()
- HasMediaExtension() 
- CheckTitleSimilarity()
- ObscureAPIKey() (from utils/helpers.go)
- MaskURL()
- GenerateIndexerSignature()
- NewUnifiedFilteringService() (if not needed)
```

#### 2. **Consolidate Duplicate Functions**
```go
// Move to a common utility package:
- bytesConvert() - Keep one version in utils/
- obscureAPIKey() - Keep one version in utils/
- min() - Keep one version in utils/
```

#### 3. **Fix Conversion Worker Service**
```go
// The ConversionWorkerService is instantiated but never started:
// In addon.go line 407-408:
add.conversionWorker = services.NewConversionWorker(add.database, add.episodeDiscoveryService, 2, 5*time.Second)
add.conversionWorker.Start() // This line exists but may not be called in all code paths
```

#### 4. **Consider Removing Unused Service**
- **UnifiedFilteringService** - If not being used, consider removing the entire service and its associated code

### Impact Assessment

#### Low Impact Removals
- Utility functions in `internal/utils/` that are not called anywhere
- Duplicate helper functions that can be consolidated

#### Medium Impact Removals  
- `NewUnifiedFilteringService()` - May be intended for future use
- Conversion worker service - May be intended for future episode conversion features

#### High Impact Considerations
- Before removing any functions, ensure they are not used in:
  - External packages or plugins
  - Future planned features
  - Configuration or reflection-based code
  - Test files that may be run separately

### Code Quality Benefits

Removing unused functions will:
1. **Reduce Code Complexity**: Smaller codebase is easier to maintain
2. **Improve Performance**: Less code to compile and load
3. **Reduce Confusion**: Developers won't be confused by unused functions
4. **Better Documentation**: Status.md will be more accurate
5. **Easier Testing**: Fewer functions to test and maintain

## Optimization Opportunities

### Performance Optimizations

#### 1. **Database Query Optimization**

**Current Issues:**
- Full content queries taking 54ms (slow)
- Missing database indexes for frequently queried columns

**Optimization Recommendations:**
```sql
-- Add missing indexes for performance
CREATE INDEX IF NOT EXISTS idx_torrent_cache_content_type ON torrent_cache(content_type);
CREATE INDEX IF NOT EXISTS idx_torrent_cache_imdb_id_content ON torrent_cache(imdb_id, content_type);
CREATE INDEX IF NOT EXISTS idx_torrent_cache_created_at_desc ON torrent_cache(created_at DESC);
CREATE INDEX IF NOT EXISTS idx_episode_discovery_series_season_episode ON episode_discovery(series_id, season_number, episode_number);

-- Cache key format has been standardized to use underscores
```

**Implementation:**
- ✅ Cache key format standardized to use underscores instead of colons
- ✅ Composite indexes added for common query patterns
- Implement query result pagination for large datasets
- Use prepared statements for frequently executed queries

#### 2. **Memory Usage Optimization**

**Current Issues:**
- JSON marshaling/unmarshaling overhead

**Optimization Recommendations:**
```go
// Increase LRU cache size based on available memory
func (d *Database) New(dbPath string) (*Database, error) {
    // Dynamic cache size based on system memory
    cacheSize := getOptimalCacheSize() // e.g., 1024 or 2048 entries
    
    database := &Database{
        memKeys:   make([]string, cacheSize),
        memValues: make([][]byte, cacheSize),
        memPos:    0,
    }
}

// Implement memory-efficient JSON handling
func (cs *CacheService) CacheUnfilteredResults(key string, records []interface{}) {
    // Use streaming JSON encoder for large datasets
    // Implement compression for large cache entries
    // Use object pooling for frequently allocated objects
}
```

**Implementation:**
- ✅ Dynamic cache sizing implemented based on available system memory (256-4096 entries based on system memory)
- Implement object pooling for frequently allocated structs
- Use streaming JSON processing for large datasets
- Add memory monitoring and garbage collection optimization

#### 3. **Concurrency Optimization**

**Current Issues:**
- Sequential processing in some critical paths
- Blocking operations in hot paths

**Optimization Recommendations:**
```go
// Implement worker pools for background tasks
type WorkerPool struct {
    workers    int
    jobQueue   chan Job
    resultChan chan Result
    wg         sync.WaitGroup
}

// Optimize torrent search concurrency
func (ts *TorrentService) SearchForTorrents(r *StreamRecord, stopCh <-chan struct{}, outCh chan<- *StreamRecord) error {
    // Use semaphore to limit concurrent indexer searches
    sem := make(chan struct{}, 10) // Limit to 10 concurrent searches
    
    for _, indexer := range indexers {
        go func(idx *prowlarr.Indexer) {
            sem <- struct{}{}
            defer func() { <-sem }()
            
            // Perform search with timeout
            ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
            defer cancel()
            
            // Search with context cancellation
            searchWithContext(ctx, idx, r, outCh)
        }(indexer)
    }
}
```

**Implementation:**
- ✅ Worker pools implemented for background processing (5 workers, 100 job queue in TraktService)
- Add semaphores to limit concurrent operations
- Use context cancellation for long-running operations
- Implement circuit breakers for external API calls

#### 4. **Caching Strategy Optimization**

**Current Issues:**
- Cache warming takes too long (5+ seconds)
- Inefficient cache invalidation
- Missing cache hit rate optimization

**Optimization Recommendations:**
```go
// Implement intelligent cache warming
func (cs *CacheService) WarmCache(prowlarrClient *prowlarr.Prowlarr) {
    // Parallel cache warming instead of sequential
    var wg sync.WaitGroup
    
    // Warm different cache types concurrently
    wg.Add(4)
    go func() { defer wg.Done(); cs.warmProwlarrCache(prowlarrClient) }()
    go func() { defer wg.Done(); cs.warmTraktCache() }()
    go func() { defer wg.Done(); cs.warmTMDBCache() }()
    go func() { defer wg.Done(); cs.warmEpisodeDiscoveryCache() }()
    
    wg.Wait()
}

// Implement cache preloading for popular content
func (cs *CacheService) PreloadPopularContent() {
    // Preload top 100 movies and 50 series
    // Use background goroutines with rate limiting
    // Implement cache warming based on user patterns
}
```

**Implementation:**
- Parallel cache warming instead of sequential
- Implement cache preloading for popular content
- Add cache hit rate monitoring and optimization
- Use cache warming based on user access patterns

### Architectural Optimizations

#### 5. **Service Communication Optimization**

**Current Issues:**
- Circular dependencies between services
- Inefficient service-to-service communication
- Missing service isolation

**Optimization Recommendations:**
```go
// Implement event-driven architecture
type EventBus struct {
    subscribers map[string][]EventHandler
    mu          sync.RWMutex
}

type EventHandler interface {
    Handle(event Event) error
}

// Use dependency injection container
type ServiceContainer struct {
    services map[string]interface{}
    mu       sync.RWMutex
}

func (sc *ServiceContainer) Get(serviceName string) interface{} {
    sc.mu.RLock()
    defer sc.mu.RUnlock()
    return sc.services[serviceName]
}
```

**Implementation:**
- Implement event-driven architecture for service communication
- Use dependency injection container for service management
- Add service health checks and circuit breakers
- Implement service discovery and load balancing

#### 6. **API Response Optimization**

**Current Issues:**
- Large JSON responses causing slow API calls
- Missing response compression
- Inefficient data serialization

**Optimization Recommendations:**
```go
// Implement response compression
func setupHTTPServer(add *addon.Addon, cacheUIHandler *handlers.CacheUIHandler) *fiber.App {
    app := fiber.New(fiber.Config{
        AppName:      "StreamX",
        ReadTimeout:  30 * time.Second,
        WriteTimeout: 30 * time.Second,
        IdleTimeout:  120 * time.Second,
        Compress:     true, // Enable compression
    })
    
    // Add response caching middleware
    app.Use(cache.New(cache.Config{
        Expiration: 5 * time.Minute,
        KeyGenerator: func(c *fiber.Ctx) string {
            return c.Path() + ":" + c.Query("type") + ":" + c.Query("id")
        },
    }))
}

// Implement streaming responses for large datasets
func (h *CacheUIHandler) HandleGetContent(c *fiber.Ctx) error {
    // Use streaming JSON for large responses
    c.Set("Content-Type", "application/json")
    c.Set("Transfer-Encoding", "chunked")
    
    encoder := json.NewEncoder(c.Response().BodyWriter())
    // Stream results instead of loading all into memory
}
```

**Implementation:**
- Enable HTTP response compression
- Implement response caching middleware
- Use streaming JSON for large datasets
- Add API rate limiting and throttling

### Code Quality Optimizations

#### 7. **Remove Unused Code**

**Current Issues:**
- 15+ unused functions identified
- Duplicate function implementations
- Dead code paths

**Optimization Recommendations:**
```go
// Remove unused functions identified in analysis
// - DeduplicateTorrent()
// - HasMediaExtension()
// - CheckTitleSimilarity()
// - ObscureAPIKey() (duplicate)
// - MaskURL()
// - GenerateIndexerSignature()

// Consolidate duplicate functions
// Move to common utility package:
// - bytesConvert()
// - obscureAPIKey()
// - min()
```

**Implementation:**
- Remove all identified unused functions
- Consolidate duplicate implementations
- Implement code coverage analysis
- Add automated dead code detection

#### 8. **Error Handling Optimization**

**Current Issues:**
- Inconsistent error handling patterns
- Missing error context
- Poor error recovery mechanisms

**Optimization Recommendations:**
```go
// Implement structured error handling
type StreamXError struct {
    Code    string
    Message string
    Context map[string]interface{}
    Cause   error
}

func (e *StreamXError) Error() string {
    return fmt.Sprintf("[%s] %s: %v", e.Code, e.Message, e.Cause)
}

// Implement error recovery mechanisms
func (ts *TorrentService) SearchForTorrents(r *StreamRecord, stopCh <-chan struct{}, outCh chan<- *StreamRecord) error {
    defer func() {
        if r := recover(); r != nil {
            log.Errorf("Panic in torrent search: %v", r)
            // Implement graceful degradation
        }
    }()
    
    // Add retry logic with exponential backoff
    return retry.Do(func() error {
        return ts.performSearch(r, stopCh, outCh)
    }, retry.Attempts(3), retry.Delay(1*time.Second))
}
```

**Implementation:**
- Implement structured error types
- Add error context and tracing
- Implement retry mechanisms with exponential backoff
- Add circuit breakers for external service calls

### Monitoring and Observability

#### 9. **Performance Monitoring**

**Current Issues:**
- Limited performance metrics
- Missing bottleneck identification
- No performance regression detection

**Optimization Recommendations:**
```go
// Implement comprehensive metrics
type Metrics struct {
    RequestDuration    prometheus.HistogramVec
    CacheHitRate      prometheus.GaugeVec
    DatabaseQueryTime prometheus.HistogramVec
    GoroutineCount    prometheus.Gauge
    MemoryUsage       prometheus.Gauge
}

// Add performance profiling
func (cs *CacheService) GetCachedResults(key string) []interface{} {
    defer func(start time.Time) {
        duration := time.Since(start)
        metrics.CacheOperationDuration.WithLabelValues("get").Observe(duration.Seconds())
    }(time.Now())
    
    // Implementation
}
```

**Implementation:**
- Add Prometheus metrics for all critical operations
- Implement distributed tracing
- Add performance profiling endpoints
- Create performance dashboards

### Expected Performance Improvements

#### **Database Operations:**
- **Query Performance**: 50-70% improvement with proper indexing
- **Cache Lookups**: 30-40% improvement with optimized cache keys
- **Memory Usage**: 20-30% reduction with efficient data structures

#### **API Response Times:**
- **Content Listing**: 46-55ms → 15-25ms (60% improvement)
- **Cache Stats**: 7.7ms → 3-5ms (40% improvement)
- **Search Queries**: 2.1ms → 1-2ms (30% improvement)

#### **Memory Usage:**
- **LRU Cache**: 20-30% more efficient with dynamic sizing
- **Goroutine Usage**: 40-50% reduction with worker pools
- **JSON Processing**: 30-40% improvement with streaming

#### **Concurrency:**
- **Background Tasks**: 50-60% faster with parallel processing
- **Torrent Search**: 40-50% improvement with optimized concurrency
- **Cache Warming**: 70-80% faster with parallel warming

### Implementation Priority

#### **High Priority (Immediate Impact):**
1. Database indexing and query optimization
2. ✅ Cache key format standardization (COMPLETED)
3. ✅ Remove unused functions (COMPLETED)
4. ✅ Implement response compression (COMPLETED)

#### **Medium Priority (Significant Impact):**
1. ✅ Memory usage optimization (COMPLETED - Dynamic cache sizing)
2. ✅ Concurrency improvements (COMPLETED - Worker pools)
3. Error handling standardization
4. Performance monitoring

#### **Low Priority (Long-term Benefits):**
1. Architectural refactoring
2. Service communication optimization
3. Advanced caching strategies
4. Comprehensive observability

## Additional Components

### HTTP Handlers

#### 1. **CacheHandler** (`internal/handlers/cache_handler.go`)
**Purpose**: Handles cache-related HTTP requests and responses.

**Functionality**:
- Cache statistics and monitoring endpoints
- Cache management operations
- Real-time cache status reporting

#### 2. **CacheUIHandler** (`internal/handlers/cache_ui_handler.go`)
**Purpose**: Provides web UI for cache management and content administration.

**Key Features**:
- **Server-Sent Events**: Real-time cache updates via SSE
- **Content Management**: View, delete, and manage cached content
- **Cache Requests**: Manual cache request processing
- **Statistics Dashboard**: Cache performance metrics and analytics
- **Bulk Operations**: Clear cache by type (movies, series, all)

**Dependencies**:
- `database.Database` - Database operations
- `prowlarr.Prowlarr` - Torrent indexer access
- `services.CacheRequestService` - Cache request processing
- `services.EpisodeDiscoveryService` - Episode discovery
- `services.CacheOptimizationService` - Cache optimization
- `services.TraktService` - Trakt integration
- `services.TMDBService` - TMDB integration

#### 3. **EpisodeDiscoveryHandler** (`internal/handlers/episode_discovery_handler.go`)
**Purpose**: Handles episode discovery and coverage analysis requests.

**Functionality**:
- Episode discovery triggers
- Coverage analysis endpoints
- Series-specific discovery management

#### 4. **ManifestHandler** (`internal/handlers/manifest_handler.go`)
**Purpose**: Serves Stremio addon manifest and configuration.

**Functionality**:
- Addon manifest generation
- Configuration endpoint management
- Stremio protocol compliance

#### 5. **StaticHandler** (`internal/handlers/static_handler.go`)
**Purpose**: Serves static web UI files and assets.

**Functionality**:
- Web UI file serving
- Static asset management
- HTML/CSS/JS delivery

### Utility Functions

#### 1. **Common Utilities** (`internal/utils/common.go`)
**Purpose**: Consolidated common utility functions.

**Functions**:
- `BytesConvert()` - Convert bytes to human-readable format
- `ObscureAPIKey()` - Obscure sensitive API keys for logging
- `Min()` - Return minimum of two integers

#### 2. **Filtering Utilities** (`internal/utils/filtering.go`)
**Purpose**: Content filtering and quality assessment utilities.

**Functionality**:
- Quality scoring algorithms
- Content filtering logic
- Torrent deduplication
- Media extension validation

#### 3. **Formatting Utilities** (`internal/utils/formatting.go`)
**Purpose**: Data formatting and presentation utilities.

**Functionality**:
- Data format conversion
- String formatting helpers
- Display formatting functions

#### 4. **Helper Functions** (`internal/utils/helpers.go`)
**Purpose**: General-purpose helper functions.

**Functionality**:
- URL masking for logging
- Indexer signature generation
- General utility functions

#### 5. **Sorting Utilities** (`internal/utils/sorting.go`)
**Purpose**: Data sorting and comparison utilities.

**Functionality**:
- Multi-criteria sorting algorithms
- Quality-based sorting
- Performance-optimized sorting functions

### External API Clients

#### 1. **Prowlarr Client** (`internal/prowlarr/`)
**Purpose**: Interfaces with Prowlarr torrent indexer API.

**Key Features**:
- Multi-indexer search capabilities
- Torrent metadata retrieval
- Indexer management and configuration
- Search result aggregation and deduplication

**Files**:
- `prowlarr.go` - Main client implementation
- `model.go` - Data models and structures
- `magnet.go` - Magnet link handling
- `metainfo.go` - Metadata processing
- `util.go` - Utility functions

#### 2. **TMDB Client** (`internal/tmdb/`)
**Purpose**: Interfaces with The Movie Database API.

**Key Features**:
- Movie and TV show metadata retrieval
- Image and poster management
- Search and discovery functionality
- API rate limiting and caching

#### 3. **Trakt Client** (`internal/trakt/`)
**Purpose**: Interfaces with Trakt.tv API for user data and recommendations.

**Key Features**:
- User watch history and preferences
- Trending and popular content
- Authentication and rate limiting
- Persistent caching with deduplication

**Files**:
- `trakt.go` - Main client implementation
- `cache.go` - Caching layer with freecache

#### 4. **CineMeta Client** (`internal/cinemeta/`)
**Purpose**: Interfaces with CineMeta API for metadata retrieval.

**Key Features**:
- Movie and series metadata
- IMDB ID resolution
- Content type detection
- URL decoding and normalization

### Configuration Management

#### 1. **Main Configuration** (`internal/config/config.go`)
**Purpose**: Central configuration management system.

**Key Features**:
- YAML configuration loading
- Environment variable fallback
- Configuration validation
- Runtime configuration updates

#### 2. **Download Configuration** (`internal/config/download_config.go`)
**Purpose**: Download-specific configuration management.

**Key Features**:
- Tag-based filtering configuration
- Whitelist/blacklist management
- Thread-safe configuration updates
- Download settings persistence

#### 3. **User Configuration** (`internal/config/user_config.go`)
**Purpose**: User preference and settings management.

**Key Features**:
- Search preferences (resolution, size, seeders)
- Quality filtering settings
- Sorting method preferences
- Cache optimization settings

#### 4. **Configuration Tests** (`internal/config/user_config_test.go`)
**Purpose**: Configuration validation and testing.

**Functionality**:
- Configuration parsing tests
- Validation test cases
- Error handling tests

## Service Dependencies Map
