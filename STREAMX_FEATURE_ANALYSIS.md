# StreamX - Comprehensive Feature Analysis & Functionality Overview

Based on detailed codebase analysis, this document provides a complete breakdown of StreamX's features and functionality.

## 🏗️ **Core Architecture**

### **Application Type**
- **Stremio Addon**: Advanced torrent streaming addon for Stremio media player
- **Language**: Go 1.22+ with Fiber web framework
- **Deployment**: Docker containerized with Docker Compose support
- **Version**: 2.2.3-dev (as of analysis)

### **Main Components**
1. **HTTP Server** (`cmd/server/main.go`)
2. **Addon Core** (`internal/addon/`)
3. **Service Layer** (`internal/services/`)
4. **External Integrations** (`internal/prowlarr/`, `internal/trakt/`)
5. **Caching System** (`internal/cache/`, `internal/database/`)
6. **Utilities** (`internal/utils/`, `internal/pipe/`)

## 🚀 **Core Features**

### **1. Torrent Streaming**
- **Native Stremio Integration**: Direct torrent streaming to Stremio player
- **InfoHash Support**: Uses torrent InfoHash for native streaming
- **Multiple Content Types**: Supports both movies and TV series
- **Quality Scoring**: Intelligent algorithm prioritizing speed and quality
- **Result Limiting**: Returns exactly 5 optimized torrents to prevent UI overload

### **2. Prowlarr Integration**
- **Multi-Indexer Search**: Searches across multiple torrent indexers simultaneously
- **Tag-Based Filtering**: Filter indexers by custom tags (names or IDs)
- **API Integration**: Full Prowlarr API v1 support
- **Indexer Management**: Automatic indexer discovery and caching
- **Search Types**: Movie, series, and season-specific searches

### **3. Advanced Caching System**
- **Unified SQLite Database**: Single database for all caching (v3.1.0 feature)
- **Multi-Tier Architecture**: 
  - Primary cache (500MB memory + disk persistence)
  - Metadata cache (indexers, tags, CineMeta)
  - Trakt cache (trending/popular content)
- **Persistent Storage**: Cache survives container restarts
- **Performance Optimized**: WAL mode, 10,000-page cache, memory temp store

### **4. Trakt Integration**
- **Trending Content**: Automatic caching of trending movies and shows
- **Popular Content**: Pre-cached popular content for instant access
- **Smart Deduplication**: Removes duplicates based on IMDB ID
- **Background Updates**: Non-blocking nightly refresh at 2 AM
- **API Endpoints**: Direct access to trending/popular content

### **5. Transmission Integration**
- **Automatic Downloads**: Best torrents downloaded for seeding
- **Smart Seeding**: Configurable ratio limits and idle timeouts
- **Auto-Delete**: Completed torrents automatically removed after seeding
- **Settings Sync**: Environment variables automatically applied to Transmission
- **Download Tag Filtering**: Configure which torrents to download based on indexer tags

## 🎯 **Quality & Filtering System**

### **Quality Scoring Algorithm**
- **Weighted Scoring**: 40% seeders, 30% resolution, 20% source quality, 10% file size
- **Resolution Scoring**: 720p=33, 1080p=50, 4K=100 points
- **Source Quality**: Web-DL=100, BluRay=80, CAM=10 points
- **File Size Optimization**: Optimal size ranges per resolution
- **Series-Specific**: Prioritizes exact episode matches for TV shows

### **Filtering Options**
- **Resolution Range**: Min/max resolution filtering (480p-4K)
- **File Size Limits**: Min/max file size in GB
- **Seeder Requirements**: Minimum number of seeders
- **Quality Exclusions**: Block poor quality sources (cam, telesync, etc.)
- **IMDB Matching**: Title similarity and IMDB ID validation

### **Sorting Methods**
1. **Quality Score**: Optimal speed + quality balance (recommended)
2. **Resolution Diversity**: Mix of 720p/1080p/4K results

## 🔧 **Configuration & Management**

### **Environment Configuration**
- **Prowlarr Settings**: URL, API key, tags
- **Trakt Integration**: API key for trending content
- **Transmission Settings**: Download control, seeding limits
- **SSL Support**: Built-in SSL with local-ip.co certificates

### **Web Configuration Interface**
- **User-Friendly UI**: HTML configuration page at `/configure`
- **Real-time Updates**: Configuration changes applied immediately
- **Validation**: Input validation and error handling
- **Default Values**: Optimized defaults for best experience

### **API Endpoints**
- **Stream Endpoints**: `/stream/:type/:id.json`
- **Manifest**: `/manifest.json`
- **Cache Management**: `/cache-stats`, `/cache-refresh`
- **Debug Endpoints**: `/trakt/debug`, `/database/debug`
- **Configuration**: `/config/download-tags`

## 📊 **Performance Features**

### **Caching Performance**
- **Cache Hit Rates**: 85-95% for popular content
- **Response Times**: <1s for cached searches vs 34.3s fresh
- **Memory Usage**: 11.52MB total (extremely efficient)
- **Database Size**: ~260KB total (100KB main + WAL)

### **Pipeline Optimization**
- **Lazy InfoHash Enrichment**: Fetch only for final 5 streams
- **96% Less API Calls**: Reduced from 132 to 5 InfoHash requests
- **30% Faster Pipeline**: Optimized from 49.1s to 34.3s
- **Smart Processing**: Skip heavy stages for speed

### **Background Services**
- **Cache Warming**: Automatic cache population on startup
- **Nightly Pre-caching**: 2 AM scheduled content pre-caching
- **Cache Cleanup**: Daily cleanup of expired entries
- **Settings Sync**: Automatic Transmission configuration sync

## 🛠️ **Advanced Features**

### **Download Management**
- **Tag-Based Downloads**: Filter downloads by indexer tags
- **Whitelist/Blacklist**: Include or exclude based on tags
- **Automatic Seeding**: Configurable ratio and idle limits
- **Cleanup Automation**: Remove completed torrents after seeding

### **Series Handling**
- **Episode Matching**: Intelligent episode-specific matching
- **Season Packs**: Support for season and complete series torrents
- **Progressive Caching**: Multi-tier season caching strategy
- **Title Parsing**: Advanced torrent title parsing and metadata extraction

### **Error Handling & Recovery**
- **Graceful Degradation**: Partial results instead of complete failure
- **Retry Logic**: Automatic retries for failed operations
- **Fallback Mechanisms**: Multiple fallback strategies
- **Comprehensive Logging**: Detailed logging for debugging

## 🔒 **Security & Reliability**

### **SSL Support**
- **Built-in HTTPS**: Direct SSL support for Stremio
- **Certificate Management**: Automatic local-ip.co certificate handling
- **HTTP Fallback**: Optional HTTP-only mode

### **Data Integrity**
- **ACID Transactions**: SQLite with WAL mode for data consistency
- **Backup & Recovery**: Persistent cache survives restarts
- **Health Monitoring**: Database health checks and diagnostics

## 📈 **Monitoring & Debugging**

### **Debug Endpoints**
- **Cache Statistics**: `/cache-stats` - comprehensive cache metrics
- **Database Debug**: `/database/debug` - database health and statistics
- **Trakt Debug**: `/trakt/debug` - Trakt cache contents and status
- **Metadata Debug**: `/metadata/debug` - indexer and tag information

### **Manual Controls**
- **Cache Refresh**: `/cache-refresh` - clear and rebuild caches
- **Manual Cleanup**: `/cache/cleanup` - trigger cache cleanup
- **Manual Pre-cache**: `/cache/precache` - trigger content pre-caching
- **Cache Optimization**: `/cache/optimize` - optimize cache performance

## 🎬 **Content Discovery**

### **Trakt Integration Features**
- **Trending Movies**: Top trending movies with automatic caching
- **Trending Shows**: Top trending TV shows with season-based caching
- **Popular Content**: Popular movies and shows for discovery
- **Smart Rotation**: 5-day progressive season caching strategy

### **Pre-caching Strategy**
- **Popular Movies**: 20 items cached nightly
- **Popular Shows**: 12 shows with progressive seasons
- **Trending Movies**: 10 items cached nightly
- **Trending Shows**: 8 shows with progressive seasons
- **Episode-Specific**: Individual episode caching for series

## 🐳 **Deployment & Operations**

### **Docker Support**
- **Containerized**: Full Docker and Docker Compose support
- **Volume Persistence**: Cache data survives container restarts
- **Environment Variables**: All configuration via environment
- **Health Checks**: Built-in health monitoring

### **Production Ready**
- **Optimized Builds**: Minimal 45KB build context
- **Resource Efficient**: Low memory and CPU usage
- **Scalable**: Handles multiple concurrent requests
- **Maintainable**: Clean code structure and comprehensive logging

## 🧪 **Testing Recommendations**

Based on the comprehensive analysis, here are the key areas to test:

### **Core Functionality Testing**
1. **Stream Search**: Test movie and series searches with various content types
2. **Quality Filtering**: Verify resolution, size, and seeder filtering works correctly
3. **Caching System**: Test cache hits/misses and persistence across restarts
4. **Tag Filtering**: Test Prowlarr tag-based indexer filtering
5. **Download Integration**: Test Transmission integration and auto-downloads

### **Performance Testing**
1. **Response Times**: Measure search response times for cached vs fresh searches
2. **Memory Usage**: Monitor memory consumption during operation
3. **Database Performance**: Test SQLite database performance under load
4. **Concurrent Requests**: Test multiple simultaneous search requests

### **Integration Testing**
1. **Prowlarr Connectivity**: Test with various Prowlarr configurations
2. **Trakt API**: Test trending/popular content fetching
3. **Transmission RPC**: Test torrent download and management
4. **Stremio Integration**: Test addon installation and streaming

### **Edge Case Testing**
1. **Network Failures**: Test behavior when external services are unavailable
2. **Invalid Content**: Test with malformed or invalid torrent data
3. **Large Result Sets**: Test with indexers returning many results
4. **Cache Corruption**: Test recovery from corrupted cache data

## 📋 **Key Service Modules**

### **TorrentService** (`internal/services/torrent_service.go`)
- **Core Functionality**: Handles torrent search and processing operations
- **Pipeline Management**: Orchestrates the search pipeline
- **Quality Filtering**: Implements user preference filtering
- **Download Integration**: Manages Transmission integration

### **CacheService** (`internal/services/cache_service.go`)
- **Cache Management**: Handles all caching operations
- **Key Generation**: Creates cache keys for different data types
- **Statistics**: Provides comprehensive cache statistics
- **Cleanup**: Manages cache cleanup and optimization

### **TraktService** (`internal/services/trakt_service.go`)
- **Content Discovery**: Manages Trakt API integration
- **Pre-caching**: Implements nightly content pre-caching
- **Season Strategy**: Multi-tier season caching for series
- **Background Processing**: Non-blocking content updates

### **TransmissionService** (`internal/services/transmission_service.go`)
- **RPC Integration**: Handles Transmission RPC communication
- **Settings Sync**: Automatically syncs environment variables
- **Download Management**: Manages torrent downloads and seeding
- **Tag Filtering**: Implements download tag filtering

## 🔄 **Data Flow Architecture**

### **Search Pipeline**
1. **Request Processing**: Parse content type and ID
2. **Cache Check**: Look for cached results first
3. **Metadata Fetch**: Get content metadata from CineMeta
4. **Prowlarr Search**: Search across configured indexers
5. **Quality Filtering**: Apply user preferences and quality scoring
6. **Result Sorting**: Sort by quality score or resolution diversity
7. **InfoHash Enrichment**: Fetch InfoHash for final results
8. **Cache Storage**: Store results for future requests

### **Caching Strategy**
1. **Unfiltered Caching**: Cache raw search results for maximum reuse
2. **Episode-Specific**: Series episodes cached individually
3. **Metadata Caching**: Indexers, tags, and CineMeta data cached
4. **Trakt Caching**: Trending/popular content cached nightly
5. **Cleanup**: Automated cleanup of expired entries

## 🎛️ **Configuration Options**

### **Environment Variables**
```bash
# Required
PROWLARR_URL=http://prowlarr:9696
PROWLARR_API_KEY=your-api-key

# Optional
PROWLARR_TAGS=streamx,public,private
TRAKT_API_KEY=your-trakt-client-id
ENABLE_DOWNLOADS=true
SEED_RATIO_LIMIT=2.0
SEED_IDLE_LIMIT_MINUTES=30
AUTO_DELETE_COMPLETED=true
DOWNLOAD_TAGS=private,internal
SSL_ENABLED=true
```

### **Web Configuration**
- **Prowlarr Settings**: URL, API key, tags
- **Quality Preferences**: Resolution, size, seeder limits
- **Filtering Options**: Excluded qualities, search timeout
- **Sorting Method**: Quality score vs resolution diversity

## 📊 **Performance Metrics**

### **Benchmarks**
- **Cache Hit Response**: <1 second
- **Fresh Search**: 34.3 seconds (optimized from 49.1s)
- **Memory Usage**: 11.52MB total
- **Database Size**: ~260KB
- **Cache Hit Rate**: 85-95% for popular content

### **Optimization Features**
- **Lazy Loading**: InfoHash fetched only for final results
- **Smart Caching**: Multi-tier caching with intelligent invalidation
- **Background Processing**: Non-blocking operations
- **Resource Management**: Efficient memory and CPU usage

## 🔍 **Code Quality & Architecture**

### **Design Patterns**
- **Service Layer**: Clean separation of concerns
- **Dependency Injection**: Modular service architecture
- **Interface Segregation**: Well-defined interfaces
- **Error Handling**: Comprehensive error handling and recovery

### **Code Organization**
- **Modular Structure**: Clear separation of functionality
- **Consistent Naming**: Descriptive and consistent naming conventions
- **Documentation**: Comprehensive inline documentation
- **Testing**: Structured for easy testing and validation

## 🚀 **Future Enhancement Opportunities**

### **Potential Improvements**
1. **Metrics Collection**: Add Prometheus metrics for monitoring
2. **Health Checks**: Enhanced health check endpoints
3. **Rate Limiting**: API rate limiting for external services
4. **Caching Strategies**: Additional caching strategies for different content types
5. **Analytics**: User behavior analytics and optimization

### **Scalability Considerations**
1. **Horizontal Scaling**: Load balancer support
2. **Database Optimization**: Query optimization and indexing
3. **Memory Management**: Advanced memory optimization
4. **Concurrent Processing**: Enhanced concurrent request handling

---

## 📝 **Summary**

StreamX is a sophisticated, production-ready Stremio addon that provides advanced torrent streaming capabilities. With its unified SQLite caching system, intelligent quality scoring, and comprehensive integration with Prowlarr, Trakt, and Transmission, it offers a complete solution for torrent-based media streaming.

The application demonstrates excellent software engineering practices with clean architecture, comprehensive error handling, and performance optimizations that make it suitable for production use. The extensive feature set and robust caching system provide users with fast, reliable access to high-quality torrent streams through Stremio.

**Key Strengths:**
- Advanced caching system with persistent storage
- Intelligent quality scoring and filtering
- Comprehensive external service integration
- Production-ready with Docker support
- Extensive monitoring and debugging capabilities
- Clean, maintainable code architecture

The application is well-positioned for continued development and enhancement, with a solid foundation that supports both current functionality and future feature additions.

---

## 🔧 **Advanced Pipeline System**

### **Processing Pipeline Architecture**
- **Generic Pipeline Framework**: Custom-built pipeline system with stages, channels, and batch processing
- **Concurrent Processing**: Configurable concurrency levels (default 50 workers)
- **Stage Types**:
  - **Simple Stages**: Map and FanOut operations with configurable concurrency
  - **Channel Stages**: Custom channel-based processing (default 100 workers)
  - **Batch Stages**: Batch processing with configurable worker and batch sizes
- **Error Handling**: Comprehensive error reporting and pipeline stopping mechanisms
- **Timeout Management**: Configurable timeouts for pipeline operations

### **Pipeline Operations**
- **Map Operations**: Transform individual records
- **FanOut Operations**: Generate multiple outputs from single input
- **Filter Operations**: Conditional record filtering
- **Batch Operations**: Process records in batches for efficiency
- **Channel Operations**: Custom channel-based processing logic

## 🎯 **Advanced Title Parsing System**

### **Comprehensive Title Analysis**
- **50+ Parsing Rules**: Extensive regex-based title parsing for metadata extraction
- **Multi-Format Support**: Handles various naming conventions and formats
- **Extracted Metadata**:
  - Resolution (4K, 2160p, 1080p, 720p, 480p, 360p)
  - Quality (BluRay, WEB-DL, HDRip, DVDRip, BRRip, BDRip, etc.)
  - Codec (H264, H265, X264, X265, AVC, HEVC, DivX, XviD)
  - Audio (DTS, AC3, AAC, MP3, FLAC, Atmos, TrueHD, DD5.1)
  - Container (MKV, MP4, AVI)
  - 3D Detection
  - Season/Episode parsing (S01E01, Season 1 Episode 1)
  - Multi-season support (S01-S03)
  - Language detection (French, etc.)

### **Intelligent Title Processing**
- **Fallback Parsing**: Multiple parsing strategies for complex titles
- **UTF-8 Support**: Proper handling of international characters
- **Filler Word Removal**: Removes common TV series filler words
- **Title Normalization**: Consistent title formatting and cleaning

## 🧠 **Advanced Series Matching Logic**

### **Multi-Layer Series Matching**
- **IMDB ID Matching**: Authoritative matching using IMDB identifiers
- **Title Similarity**: Levenshtein distance calculation for title matching
- **Token Matching**: Word-based matching for partial matches
- **Season/Episode Validation**: Strict validation for specific episode requests
- **Regex Fallback**: Multiple regex patterns for season/episode extraction
- **Filename Analysis**: Additional parsing from torrent filenames

### **Matching Strategies**
- **Exact Episode Match**: Highest priority for specific episode requests
- **Season Match**: Medium priority for season-level requests
- **Title Match**: Fallback for general series matching
- **Debug Mode**: Configurable via `STREAMX_SERIES_DEBUG` environment variable

### **⚠️ CRITICAL LIMITATIONS - Episode Discovery System**

#### **❌ No External Episode Metadata**
- **No TVDB Integration**: System does not connect to TheTVDB or similar databases
- **No Trakt Episode Data**: Does not fetch detailed episode information from Trakt API
- **No CineMeta Episode Counts**: CineMeta only provides basic series info (name, year, IMDB ID)
- **No Episode Enumeration**: Cannot determine total episodes per season from external sources

#### **🔍 Discovery-Based Episode Detection**
- **Torrent-Driven Discovery**: Episodes are discovered by parsing available torrent titles
- **Regex Pattern Matching**: Uses 50+ regex patterns to extract episode numbers from torrent filenames
- **Availability-Dependent**: Only episodes with available torrents are discovered and cached
- **No Validation**: Cannot verify if all episodes of a season are found

#### **📊 Episode Discovery Process**
1. **Season Search**: Searches Prowlarr for "Show Name Season X"
2. **Title Parsing**: Extracts episode numbers from torrent titles using regex
3. **Episode Grouping**: Groups torrents by discovered episode numbers
4. **Cache Creation**: Creates episode-specific cache entries only for found episodes
5. **No Gap Detection**: Cannot identify missing episodes

#### **🚫 Known Limitations**
- **Incomplete Coverage**: Seasons may have gaps in cached episodes
- **Missing Episode Detection**: No way to know if episodes are missing from cache
- **Quality Dependency**: Only episodes with good torrents get cached
- **Naming Convention Dependency**: Episode discovery relies on torrent naming standards

## 🎨 **Advanced Formatting & Display**

### **Stream Title Formatting**
- **Enhanced Stream Names**: Detailed quality indicators and metadata
- **Resolution Formatting**: Human-readable resolution display
- **Quality Indicators**: Visual quality markers with emojis
- **File Size Display**: Human-readable byte conversion (B, KB, MB, GB)
- **Seeder/Peer Display**: Network health indicators (👥 seeders, 👤 peers)
- **Indexer Information**: Source tracker identification (📡)
- **Language/Subtitle Info**: Multi-language support indicators (🌐, 📝)

### **Detailed Metadata Display**
- **Codec Information**: Video and audio codec details
- **Container Format**: File container information
- **3D Indicators**: 3D content identification
- **Episode Titles**: Extracted episode names from torrent titles
- **Truncation Logic**: Smart truncation for long metadata strings

## 🔄 **Advanced Caching & Optimization**

### **Cache Optimization Service**
- **Daily Optimization**: Automated daily cache cleanup at 3 PM
- **Quality-Based Retention**: Keeps only top 5 torrents per content item
- **Size-Based Sorting**: Prioritizes larger files (typically higher quality)
- **Manual Triggers**: API endpoints for manual cache optimization
- **Performance Metrics**: Detailed optimization statistics and reporting

### **Multi-Layer Caching**
- **Torrent Cache**: SQLite-based torrent result caching
- **Metadata Cache**: CineMeta metadata caching with fallback generation
- **Trakt Cache**: 30-day persistent cache for trending/popular content
- **Indexer Cache**: Prowlarr indexer and tag caching
- **File Cache**: Primary torrent file caching system

### **⚠️ CRITICAL CACHING LIMITATIONS**

#### **❌ Episode Coverage Gaps**
- **Discovery-Only Caching**: Only episodes with available torrents are cached
- **No Completeness Validation**: Cannot verify if all episodes of a season are cached
- **Missing Episode Blindness**: System cannot detect or report missing episodes
- **Incomplete Season Coverage**: Some seasons may have significant gaps

#### **🔍 Season Count Limitations**
- **Hardcoded Popular Shows Only**: Season counts known for ~7 popular series
- **Default Assumption**: Unknown shows assumed to have max 8 seasons
- **No Dynamic Discovery**: Cannot determine actual season count from external APIs
- **Static Knowledge Base**: Season counts must be manually maintained in code

#### **📊 Caching Strategy Limitations**
- **Availability-Dependent**: Cache coverage depends entirely on torrent availability
- **Quality Filtering**: Only high-quality torrents are cached (3+ torrents minimum)
- **No Fallback Strategy**: No mechanism to cache lower-quality episodes if high-quality unavailable
- **Progressive Caching Gaps**: 5-day rotation may miss episodes if torrents unavailable on cache day

## 🛠️ **Advanced Configuration Management**

### **User Data Management**
- **Default Configuration**: Sensible defaults for all settings
- **Configuration Validation**: Input validation and sanitization
- **Dynamic Updates**: Runtime configuration updates
- **Environment Integration**: Environment variable support

### **Download Configuration**
- **Tag-Based Filtering**: Whitelist/blacklist mode for download tags
- **Indexer Integration**: Prowlarr tag-based download filtering
- **Thread-Safe Operations**: Concurrent access protection
- **JSON Serialization**: Configuration persistence and API support

## 🔍 **Advanced Magnet & Torrent Handling**

### **Magnet Link Processing**
- **Multi-Format Support**: Hex (40-char) and Base32 (32-char) info hashes
- **Multihash Support**: BEP-53 multihash support
- **Tracker Management**: Multi-tier tracker support
- **Peer Discovery**: DHT peer information extraction
- **URL Encoding**: Proper magnet link generation and parsing

### **Torrent File Processing**
- **Bencode Parsing**: Complete torrent file parsing
- **Multi-File Support**: Complex multi-file torrent handling
- **UTF-8 Support**: International character support
- **Padding Detection**: BEP-47 padding file detection
- **Piece Validation**: Torrent piece integrity checking
- **Tracker Filtering**: Supported tracker protocol filtering

## 🧪 **Enhanced Testing Recommendations**

### **Advanced Functionality Testing**
1. **Pipeline Processing**: Test concurrent pipeline operations and error handling
2. **Title Parsing**: Test complex title parsing with various naming conventions
3. **Series Matching**: Test series/episode matching with edge cases
4. **Magnet Processing**: Test various magnet link formats and edge cases
5. **Torrent File Processing**: Test complex torrent file parsing
6. **Cache Optimization**: Test daily optimization performance impact

### **⚠️ CRITICAL LIMITATION TESTING**

#### **Episode Discovery Testing**
1. **Incomplete Season Coverage**: Test with shows that have missing episodes in torrent ecosystem
2. **Naming Convention Variations**: Test with torrents using non-standard episode naming
3. **Season Gap Detection**: Verify system behavior when episodes are missing from cache
4. **Quality Filtering Impact**: Test how quality thresholds affect episode availability
5. **Progressive Caching Gaps**: Test 5-day rotation with shows having intermittent torrent availability

#### **Metadata Limitation Testing**
1. **Unknown Show Handling**: Test with shows not in hardcoded season count database
2. **Season Count Validation**: Test default 8-season assumption with shows having different counts
3. **Episode Count Blindness**: Test system behavior when episodes are missing from torrent ecosystem
4. **External API Failures**: Test behavior when CineMeta/Trakt APIs are unavailable
5. **Fallback Metadata Generation**: Test quality of generated fallback metadata

### **Edge Case Testing**
1. **Complex Titles**: Test parsing of unusual torrent naming conventions
2. **Series Edge Cases**: Test series matching with incomplete metadata
3. **Pipeline Failures**: Test pipeline error handling and recovery
4. **Magnet Edge Cases**: Test malformed or unusual magnet links
5. **Torrent Edge Cases**: Test corrupted or unusual torrent files
6. **Configuration Edge Cases**: Test invalid configuration scenarios
7. **Episode Availability Edge Cases**: Test with shows having very limited torrent availability
8. **Season Boundary Testing**: Test behavior at season transitions and final episodes

## 📊 **Updated Summary**

StreamX is a sophisticated Stremio addon that provides advanced torrent streaming capabilities with intelligent quality scoring, comprehensive caching, and seamless integration with popular media management tools. The application demonstrates excellent software engineering practices with modular architecture, robust error handling, and performance optimization.

**Enhanced Key Strengths:**
- Advanced pipeline processing system with concurrent operations
- Comprehensive title parsing with 50+ parsing rules
- Intelligent series matching with multiple fallback strategies
- Multi-layer caching system with optimization
- Advanced magnet and torrent file processing
- Sophisticated quality scoring algorithms
- Robust error handling and recovery mechanisms
- Extensive configuration management
- Professional-grade formatting and display systems
- Advanced debugging and monitoring capabilities

## ⚠️ **CRITICAL TECHNICAL LIMITATIONS**

### **🚫 Major System Limitations**
- **No External Episode Metadata**: System cannot determine exact episode counts per season
- **Discovery-Only Episode Detection**: Episodes are only found through torrent availability
- **Incomplete Season Coverage**: No validation of complete season coverage in cache
- **Limited Season Knowledge**: Only ~7 popular shows have hardcoded season counts
- **No Missing Episode Detection**: Cannot identify or report missing episodes
- **Availability-Dependent Caching**: Cache coverage entirely dependent on torrent ecosystem

### **🔧 Technical Architecture Gaps**
- **No TVDB Integration**: Missing comprehensive TV database connectivity
- **Limited Trakt Episode Data**: Does not utilize Trakt's detailed episode information
- **Static Season Database**: Season counts must be manually maintained in code
- **No Episode Enumeration**: Cannot determine total episodes from external APIs
- **Quality-Only Caching**: No fallback for episodes with limited torrent availability

### **📋 Production Considerations**
- **User Expectation Management**: Users may expect complete episode coverage
- **Cache Completeness**: No way to verify if cached content is complete
- **Season Boundary Issues**: May cache incomplete seasons without detection
- **Progressive Caching Gaps**: 5-day rotation may miss episodes if unavailable on cache day
- **Quality vs Coverage Trade-off**: High-quality filtering may reduce episode coverage

### **🛠️ Recommended Improvements**
1. **TVDB Integration**: Add comprehensive TV database connectivity for episode metadata
2. **Episode Validation**: Implement episode count validation and gap detection
3. **Fallback Caching**: Cache lower-quality episodes when high-quality unavailable
4. **Coverage Reporting**: Add cache completeness reporting and missing episode detection
5. **Dynamic Season Discovery**: Implement dynamic season count discovery from external APIs
6. **Episode Enumeration**: Add episode enumeration and validation capabilities

This documentation now provides complete technical transparency about both the system's capabilities and its significant limitations, enabling informed decision-making for deployment and usage.

---

## 🗄️ **Database Schema & Architecture**

### **SQLite Database Structure**
- **Database Path**: `/cache/streamx.db` (configurable)
- **Connection String**: `?_journal_mode=WAL&_synchronous=NORMAL&_cache_size=10000&_temp_store=memory&_foreign_keys=on`
- **Performance Optimizations**: WAL mode, 10,000-page cache, memory temp store

### **Database Tables**

#### **torrent_cache**
```sql
CREATE TABLE torrent_cache (
    cache_key TEXT PRIMARY KEY,
    imdb_id TEXT NOT NULL,
    title TEXT NOT NULL,
    content_type TEXT NOT NULL,
    torrents BLOB NOT NULL,
    created_at TIMESTAMP DEFAULT CURRENT_TIMESTAMP
)
```
- **Purpose**: Stores cached torrent search results
- **Indexes**: `created_at`, `imdb_id`, `content_type`
- **Data**: Serialized StreamRecord arrays

#### **trakt_cache**
```sql
CREATE TABLE trakt_cache (
    category TEXT PRIMARY KEY,
    content BLOB NOT NULL,
    created_at TIMESTAMP DEFAULT CURRENT_TIMESTAMP
)
```
- **Purpose**: Stores Trakt trending/popular content
- **Indexes**: `created_at`
- **Categories**: `trending_movies`, `popular_movies`, `trending_shows`, `popular_shows`

#### **metadata_cache**
```sql
CREATE TABLE metadata_cache (
    cache_key TEXT PRIMARY KEY,
    cache_type TEXT NOT NULL,
    content BLOB NOT NULL,
    created_at TIMESTAMP DEFAULT CURRENT_TIMESTAMP
)
```
- **Purpose**: Stores CineMeta metadata, indexer info, tags
- **Indexes**: `created_at`, `cache_type`
- **Types**: `cinemeta`, `indexers`, `tags`

### **Database Operations**
- **Cleanup**: 30-day retention for torrent/metadata, 90-day for Trakt
- **Optimization**: Automatic VACUUM after significant cleanup
- **Statistics**: Comprehensive stats via `GetStats()` method
- **Health Check**: Ping-based health monitoring

## ⚙️ **Environment Variables & Configuration**

### **Core Configuration (Required)**
```bash
# Prowlarr Integration
PROWLARR_URL=http://prowlarr:9696
PROWLARR_API_KEY=your_api_key_here
PROWLARR_TAGS=streamx,public,private  # Optional: comma-separated tags

# Trakt Integration (Optional)
TRAKT_API_KEY=your_trakt_client_id

# SSL Configuration
SSL_ENABLED=true
HOST_IP=192.168.1.100  # Your local IP for SSL domain
```

### **Torrent Management Configuration**
```bash
# Download Control
ENABLE_DOWNLOADS=true
DOWNLOAD_TAGS=private,internal  # Optional: filter downloads by tags

# Seeding Configuration
SEED_RATIO_LIMIT=2.0
SEED_IDLE_LIMIT_MINUTES=30
AUTO_DELETE_COMPLETED=true
CLEANUP_INTERVAL_MINUTES=10

# Transmission Integration
TRANSMISSION_USER=admin
TRANSMISSION_PASS=admin
TRANSMISSION_URL=http://transmission:9091/transmission/rpc
```

### **Development & Debug Configuration**
```bash
# Development Mode
PRODUCTION=false
STREAMX_SERIES_DEBUG=true  # Enable verbose series matching logs

# Additional Debug Options
AUTO_DELETE_TORRENTS=true
TORRENT_CLEANUP_INTERVAL=10
```

## 🌐 **API Endpoints & HTTP Routes**

### **Stremio Addon Endpoints**
```
GET  /manifest.json                    # Base manifest
GET  /:userData/manifest.json          # User-configured manifest
GET  /logo                             # Addon logo
GET  /:userData/logo                   # User-configured logo
GET  /stream/:type/:id.json            # Stream search (movies/series)
GET  /:userData/stream/:type/:id.json  # User-configured stream search
GET  /download/:infoHash/:fileID       # Torrent download
GET  /:userData/download/:infoHash/:fileID  # User-configured download
HEAD /download/:infoHash/:fileID       # Download HEAD request
```

### **Configuration Endpoints**
```
GET  /configure                        # Configuration UI
GET  /:userData/configure              # User-specific configuration UI
```

### **Management & Debug Endpoints**
```
GET  /cache-stats                      # Cache statistics
POST /cache-refresh                    # Refresh specific cache types
GET  /trakt/trending                   # Trakt trending content
GET  /trakt/debug                      # Trakt service debug info
GET  /metadata/debug                   # Metadata service debug info
GET  /database/debug                   # Database debug info
POST /cache/cleanup                    # Manual cache cleanup
POST /cache/precache                   # Manual precache trigger
POST /cache/optimize                   # Manual cache optimization
```

### **Configuration Management Endpoints**
```
GET  /config/download-tags             # Get download tag configuration
POST /config/download-tags             # Set download tag configuration
```

### **SSL/HTTPS Support**
- **HTTP Port**: 7000 (configuration)
- **HTTPS Port**: 7443 (Stremio integration)
- **SSL Domain**: Auto-generated from HOST_IP (e.g., `192-168-1-100.my.local-ip.co`)
- **Dual Server**: Runs both HTTP and HTTPS servers simultaneously

## 🔧 **Technical Implementation Details**

### **Server Architecture**
- **Framework**: Fiber v2 (Go web framework)
- **Middleware**: CORS, Logger, Recover with stack traces
- **Logging**: Custom masked path logging for user data privacy
- **Error Handling**: Comprehensive error recovery with stack traces

### **Cache Key Formats**
```
# Torrent Cache Keys
movie_tt123456_720_2160_0.5_25_10_quality
series_tt123456_720_2160_0.5_25_10_quality
precache_series_tt123456_s01e01

# Metadata Cache Keys
cinemeta_movie_tt123456
cinemeta_series_tt123456
indexers_signature_abc123
tags_signature_def456

# Trakt Cache Keys
trending_movies
popular_movies
trending_shows
popular_shows
```

### **User Data Structure**
```json
{
  "pUrl": "http://prowlarr:9696",
  "pKey": "api_key_here",
  "pTags": "streamx,public",
  "minRes": "720",
  "maxRes": "2160",
  "minSize": "0.5",
  "maxSize": "25",
  "minSeeders": "10",
  "excludedQualities": "cam,camrip,telesync",
  "searchTimeout": "60",
  "sortMethod": "quality"
}
```

### **Performance Constants**
```go
const (
    primaryCacheSize = 500 * 1024 * 1024  // 500MB primary cache
    maxTitleDistance = 5                   // Levenshtein distance threshold
    maxStreamsResult = 5                   // Maximum streams returned
    defaultConcurrency = 50                // Pipeline concurrency
    defaultChannelConcurrency = 100        // Channel stage concurrency
    defaultBatchSize = 10                  // Batch processing size
    defaultWorkerSize = 5                  // Batch worker count
)
```

### **Quality Scoring Algorithm**
```go
// Weighted scoring system
finalScore := (resolutionScore * 0.3) + 
              (sourceScore * 0.4) + 
              (sizeScore * 0.2) + 
              (seederScore * 0.1)

// Series scoring (prioritizes episode matching)
finalScore := (episodeScore * 0.5) + 
              (resolutionScore * 0.2) + 
              (sourceScore * 0.15) + 
              (sizeScore * 0.1) + 
              (seederScore * 0.05)
```

This comprehensive technical documentation now covers all major aspects of the StreamX system, including database architecture, configuration options, API endpoints, and implementation details.
