package database

// getPostgreSQLSchemas returns PostgreSQL-specific CREATE TABLE statements
func getPostgreSQLSchemas() []string {
	return []string{
		// Torrent search results (normalized columns + payload)
		`CREATE TABLE IF NOT EXISTS torrent_cache (
            cache_key VARCHAR(255) NOT NULL,
            scope VARCHAR(50) NOT NULL DEFAULT 'global',
            dimension VARCHAR(50) NOT NULL,
            imdb_id VARCHAR(20) NOT NULL,
            season INTEGER NOT NULL DEFAULT 0,
            episode INTEGER NOT NULL DEFAULT 0,
            title TEXT NOT NULL,
            content_type VARCHAR(20) NOT NULL,
            year INTEGER DEFAULT 0,
            torrent_count INTEGER NOT NULL DEFAULT 0,
            best_quality VARCHAR(20),
            max_seeders INTEGER,
            has_magnet INTEGER NOT NULL DEFAULT 0,
            torrents BYTEA NOT NULL,
            created_at TIMESTAMP DEFAULT CURRENT_TIMESTAMP,
            last_accessed TIMESTAMP DEFAULT CURRENT_TIMESTAMP,
            PRIMARY KEY (cache_key, scope)
        )`,

		// Trakt content (trending/popular movies/shows)
		`CREATE TABLE IF NOT EXISTS trakt_cache (
			category VARCHAR(50) PRIMARY KEY,
			content BYTEA NOT NULL,
			created_at TIMESTAMP DEFAULT CURRENT_TIMESTAMP
		)`,

		// Metadata (CineMeta, indexers)
		`CREATE TABLE IF NOT EXISTS metadata_cache (
			cache_key VARCHAR(255) PRIMARY KEY,
			cache_type VARCHAR(50) NOT NULL,
			content BYTEA NOT NULL,
			created_at TIMESTAMP DEFAULT CURRENT_TIMESTAMP
		)`,

		// TMDB images cache
		`CREATE TABLE IF NOT EXISTS tmdb_images_cache (
			tmdb_id VARCHAR(20) NOT NULL,
			media_type VARCHAR(20) NOT NULL,
			images_data BYTEA NOT NULL,
			created_at TIMESTAMP DEFAULT CURRENT_TIMESTAMP,
			PRIMARY KEY (tmdb_id, media_type)
		)`,

		// Episode discovery tracking
		`CREATE TABLE IF NOT EXISTS episode_discovery (
            series_id VARCHAR(20) NOT NULL,
            season_number INTEGER NOT NULL,
            episode_number INTEGER NOT NULL,
            torrent_title TEXT NOT NULL,
            quality VARCHAR(20),
            indexer_name VARCHAR(100),
            discovered_at TIMESTAMP DEFAULT CURRENT_TIMESTAMP,
            PRIMARY KEY (series_id, season_number, episode_number, torrent_title)
        )`,

		// Conversion task queue for prioritized conversion of discoveries to torrent_cache
		`CREATE TABLE IF NOT EXISTS conversion_tasks (
            id SERIAL PRIMARY KEY,
            series_id VARCHAR(20) NOT NULL,
            season_number INTEGER NOT NULL,
            episode_number INTEGER DEFAULT 0,
            priority INTEGER NOT NULL DEFAULT 0,
            state VARCHAR(20) NOT NULL DEFAULT 'pending',
            attempts INTEGER NOT NULL DEFAULT 0,
            last_error TEXT,
            run_after TIMESTAMP DEFAULT CURRENT_TIMESTAMP,
            created_at TIMESTAMP DEFAULT CURRENT_TIMESTAMP,
            updated_at TIMESTAMP DEFAULT CURRENT_TIMESTAMP
        )`,

		// Episode coverage reports
		`CREATE TABLE IF NOT EXISTS episode_coverage (
			series_id VARCHAR(20) NOT NULL,
			season_number INTEGER NOT NULL,
			total_episodes INTEGER NOT NULL,
			discovered_episodes INTEGER NOT NULL,
			missing_episodes TEXT,
			coverage_percentage REAL NOT NULL,
			last_updated TIMESTAMP DEFAULT CURRENT_TIMESTAMP,
			PRIMARY KEY (series_id, season_number)
		)`,

		// Infohash cache
		`CREATE TABLE IF NOT EXISTS infohash_cache (
            gid VARCHAR(255) PRIMARY KEY,
            info_hash VARCHAR(40) NOT NULL,
            created_at TIMESTAMP DEFAULT CURRENT_TIMESTAMP
        )`,

		// Precached discovery content for fast filtering
		`CREATE TABLE IF NOT EXISTS precached_content (
            id SERIAL PRIMARY KEY,
            content_type VARCHAR(20) NOT NULL, -- 'movie', 'series'
            category VARCHAR(50) NOT NULL, -- 'popular', 'trending', 'anticipated', 'top_rated'
            imdb_id VARCHAR(20),
            tmdb_id INTEGER,
            trakt_id INTEGER,
            tvdb_id INTEGER,
            title TEXT NOT NULL,
            year INTEGER,
            genres JSONB, -- Array of genre strings
            languages JSONB, -- Array of language codes
            rating REAL, -- IMDB rating 0.0-10.0
            runtime INTEGER, -- Runtime in minutes
            overview TEXT,
            poster_url TEXT,
            fanart_url TEXT,
            certification VARCHAR(20),
            network VARCHAR(100), -- For series
            status VARCHAR(50), -- For series
            first_aired DATE, -- For series
            released DATE, -- For movies
            source VARCHAR(50) NOT NULL, -- 'trakt', 'tmdb'
            has_cache BOOLEAN DEFAULT FALSE,
            cache_status VARCHAR(20),
            tmdb_details JSONB, -- Full TMDB details with cast, crew, etc.
            tmdb_details_updated_at TIMESTAMP, -- When TMDB details were last fetched
            created_at TIMESTAMP DEFAULT CURRENT_TIMESTAMP,
            updated_at TIMESTAMP DEFAULT CURRENT_TIMESTAMP
        )`,
	}
}

// getPostgreSQLIndexes returns PostgreSQL-specific indexes
func getPostgreSQLIndexes() []string {
	return []string{
		// CRITICAL: Index on cache_key for O(1) lookups instead of O(n) table scans
		`CREATE UNIQUE INDEX IF NOT EXISTS idx_torrent_cache_key ON torrent_cache(cache_key, scope, dimension)`,
		`CREATE INDEX IF NOT EXISTS idx_torrent_created_at ON torrent_cache(created_at)`,
		`CREATE INDEX IF NOT EXISTS idx_torrent_last_accessed ON torrent_cache(last_accessed)`,
		`CREATE INDEX IF NOT EXISTS idx_torrent_imdb_id ON torrent_cache(imdb_id)`,
		`CREATE INDEX IF NOT EXISTS idx_torrent_dimension ON torrent_cache(dimension)`,
		`CREATE INDEX IF NOT EXISTS idx_torrent_counts ON torrent_cache(torrent_count)`,
		`CREATE INDEX IF NOT EXISTS idx_torrent_cache_content_type ON torrent_cache(content_type)`,
		`CREATE INDEX IF NOT EXISTS idx_torrent_cache_imdb_id_content ON torrent_cache(imdb_id, content_type)`,
		`CREATE INDEX IF NOT EXISTS idx_torrent_cache_created_at_desc ON torrent_cache(created_at DESC)`,
		`CREATE INDEX IF NOT EXISTS idx_episode_discovery_series_season_episode ON episode_discovery(series_id, season_number, episode_number)`,
		`CREATE INDEX IF NOT EXISTS idx_trakt_created_at ON trakt_cache(created_at)`,
		`CREATE INDEX IF NOT EXISTS idx_metadata_created_at ON metadata_cache(created_at)`,
		`CREATE INDEX IF NOT EXISTS idx_metadata_type ON metadata_cache(cache_type)`,
		`CREATE INDEX IF NOT EXISTS idx_episode_discovery_series_season ON episode_discovery(series_id, season_number)`,
		`CREATE INDEX IF NOT EXISTS idx_episode_discovery_discovered_at ON episode_discovery(discovered_at)`,
		`CREATE INDEX IF NOT EXISTS idx_episode_coverage_series ON episode_coverage(series_id)`,
		`CREATE INDEX IF NOT EXISTS idx_episode_coverage_updated ON episode_coverage(last_updated)`,
		`CREATE INDEX IF NOT EXISTS idx_torrent_cache_scope_dimension ON torrent_cache(scope, dimension)`,
		`CREATE INDEX IF NOT EXISTS idx_torrent_cache_season_episode ON torrent_cache(season, episode)`,
		`CREATE INDEX IF NOT EXISTS idx_torrent_cache_has_magnet ON torrent_cache(has_magnet)`,
		`CREATE INDEX IF NOT EXISTS idx_torrent_cache_best_quality ON torrent_cache(best_quality)`,
		`CREATE INDEX IF NOT EXISTS idx_torrent_cache_max_seeders ON torrent_cache(max_seeders)`,
		`CREATE INDEX IF NOT EXISTS idx_torrent_cache_key_scope ON torrent_cache(cache_key, scope)`,
		`CREATE INDEX IF NOT EXISTS idx_torrent_cache_imdb_scope ON torrent_cache(imdb_id, scope)`,
		`CREATE INDEX IF NOT EXISTS idx_torrent_cache_series_lookup ON torrent_cache(imdb_id, season, episode, scope)`,
		`CREATE INDEX IF NOT EXISTS idx_torrent_cache_content_scope ON torrent_cache(content_type, scope)`,
		`CREATE INDEX IF NOT EXISTS idx_torrent_cache_key_pattern ON torrent_cache(cache_key)`,
		`CREATE INDEX IF NOT EXISTS idx_torrent_cache_dimension_scope ON torrent_cache(dimension, scope)`,
		`CREATE INDEX IF NOT EXISTS idx_metadata_cache_key ON metadata_cache(cache_key)`,
		`CREATE INDEX IF NOT EXISTS idx_trakt_cache_category ON trakt_cache(category)`,
		`CREATE INDEX IF NOT EXISTS idx_episode_discovery_series ON episode_discovery(series_id)`,
		`CREATE INDEX IF NOT EXISTS idx_episode_coverage_series_updated ON episode_coverage(series_id, last_updated)`,

		// Precached content indexes for fast filtering
		`CREATE INDEX IF NOT EXISTS idx_precached_content_type_category ON precached_content(content_type, category)`,
		`CREATE INDEX IF NOT EXISTS idx_precached_imdb_id ON precached_content(imdb_id)`,
		`CREATE INDEX IF NOT EXISTS idx_precached_title ON precached_content(title)`,
		`CREATE INDEX IF NOT EXISTS idx_precached_year ON precached_content(year)`,
		`CREATE INDEX IF NOT EXISTS idx_precached_rating ON precached_content(rating)`,
		`CREATE INDEX IF NOT EXISTS idx_precached_genres ON precached_content USING GIN(genres)`,
		`CREATE INDEX IF NOT EXISTS idx_precached_languages ON precached_content USING GIN(languages)`,
		`CREATE INDEX IF NOT EXISTS idx_precached_has_cache ON precached_content(has_cache)`,
		`CREATE INDEX IF NOT EXISTS idx_precached_source ON precached_content(source)`,
		`CREATE INDEX IF NOT EXISTS idx_precached_created_at ON precached_content(created_at)`,
		`CREATE INDEX IF NOT EXISTS idx_precached_updated_at ON precached_content(updated_at)`,
		`CREATE INDEX IF NOT EXISTS idx_precached_type_category_year ON precached_content(content_type, category, year)`,
		`CREATE INDEX IF NOT EXISTS idx_precached_type_category_rating ON precached_content(content_type, category, rating)`,

		// Conversion tasks indexes for efficient task processing
		`CREATE INDEX IF NOT EXISTS idx_conversion_tasks_state ON conversion_tasks(state)`,
		`CREATE INDEX IF NOT EXISTS idx_conversion_tasks_run_after ON conversion_tasks(run_after)`,
		`CREATE INDEX IF NOT EXISTS idx_conversion_tasks_priority ON conversion_tasks(priority DESC)`,
		`CREATE INDEX IF NOT EXISTS idx_conversion_tasks_series_season ON conversion_tasks(series_id, season_number)`,
	}
}
