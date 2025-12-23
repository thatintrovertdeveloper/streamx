package services

import (
	"encoding/json"
	"fmt"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"gitlab.com/dx616b/streamx/internal/cinemeta"
	"gitlab.com/dx616b/streamx/internal/database"
	log "gitlab.com/dx616b/streamx/internal/logging"
	appmodel "gitlab.com/dx616b/streamx/internal/model"
	"gitlab.com/dx616b/streamx/internal/prowlarr"
	"gitlab.com/dx616b/streamx/internal/titleparser"
	"gitlab.com/dx616b/streamx/internal/tmdb"
	"gitlab.com/dx616b/streamx/internal/trakt"
)

// TMDBService handles TMDB-related operations
type TMDBService struct {
	tmdbClient        *tmdb.TMDB
	tmdbCache         *tmdb.TMDBCache
	database          *database.Database
	prowlarrClient    *prowlarr.Prowlarr
	cacheService      *CacheService
	cinemetaClient    *cinemeta.CineMeta
	traktService      *TraktService // Reuse TraktService precache methods (which uses user settings)
	userData          UserDataInterface
	filteringService  *FilteringService
	filteringPipeline *FilteringPipeline
	torrentService    *TorrentService
}

// NewTMDBService creates a new TMDB service instance
func NewTMDBService(tmdbAPIKey string, database *database.Database, prowlarrClient *prowlarr.Prowlarr, cacheService *CacheService) *TMDBService {
	tmdbClient := tmdb.NewTMDB(tmdbAPIKey, database)
	var tmdbCache *tmdb.TMDBCache
	if tmdbClient != nil {
		tmdbCache = tmdb.NewTMDBCache(tmdbClient)
		log.Infof("TMDB Service: TMDB client initialized successfully with database caching")
	} else {
		log.Warnf("TMDB Service: TMDB client not initialized - API key: %s", map[bool]string{true: "provided", false: "missing"}[tmdbAPIKey != ""])
	}

	return &TMDBService{
		tmdbClient:        tmdbClient,
		tmdbCache:         tmdbCache,
		database:          database,
		prowlarrClient:    prowlarrClient,
		cacheService:      cacheService,
		filteringService:  GetFilteringService(),
		filteringPipeline: nil, // Will be set when user data is available
		torrentService:    nil, // Will be set via SetTorrentService
	}
}

// IsAvailable returns true if TMDB service is properly initialized
func (ts *TMDBService) IsAvailable() bool {
	return ts.tmdbClient != nil && ts.tmdbCache != nil && ts.database != nil
}

// GetTMDBClient returns the TMDB client
func (ts *TMDBService) GetTMDBClient() *tmdb.TMDB {
	return ts.tmdbClient
}

// GetTMDBCache returns the TMDB cache
func (ts *TMDBService) GetTMDBCache() *tmdb.TMDBCache {
	return ts.tmdbCache
}

// SetUserData sets the user configuration for filtering
func (ts *TMDBService) SetUserData(ud UserDataInterface) {
	setServiceUserData(ts, ud)
}

// setUserDataInternal is the internal implementation (implements userDataSetter interface)
func (ts *TMDBService) setUserDataInternal(ud UserDataInterface) {
	ts.userData = ud
	// Create movie and series pipelines for the user data
	if ud != nil {
		var pipelineUserData PipelineUserDataInterface
		if adapter, ok := ud.(*PipelineUserDataAdapter); ok {
			pipelineUserData = adapter
		} else {
			// Create a wrapper adapter
			pipelineUserData = &UserDataToPipelineAdapter{ud}
		}
		// Create movie and series pipelines
		ts.filteringPipeline = NewFilteringPipeline(pipelineUserData)
	} else {
		ts.filteringPipeline = nil
	}
}

// SetTorrentService sets the torrent service for persistence operations
func (ts *TMDBService) SetTorrentService(torrentService *TorrentService) {
	ts.torrentService = torrentService
}

// SetCinemetaClient sets the Cinemeta client for IMDB ID lookups
func (ts *TMDBService) SetCinemetaClient(cinemetaClient *cinemeta.CineMeta) {
	ts.cinemetaClient = cinemetaClient
}

// SetTraktService sets the Trakt service for precaching (similar to CinemetaService)
func (ts *TMDBService) SetTraktService(traktService *TraktService) {
	ts.traktService = traktService
}

// StartNightlyPreCaching is deprecated - TMDB precaching is now handled by TraktService.RunNightlyPreCaching
// This method is kept for backward compatibility but does nothing
func (ts *TMDBService) StartNightlyPreCaching() {
	log.Info("TMDB Service: StartNightlyPreCaching is deprecated - precaching is now handled by TraktService.RunNightlyPreCaching")
}

// CollectMovies collects all movie titles from TMDB sources without precaching
func (ts *TMDBService) CollectMovies(collection *PrecacheCollection) {
	if !ts.IsAvailable() {
		log.Warnf("TMDB Service: Skipping CollectMovies - service not available (tmdbClient=%v, tmdbCache=%v, database=%v)",
			ts.tmdbClient != nil, ts.tmdbCache != nil, ts.database != nil)
		return
	}
	if ts.traktService == nil {
		log.Warn("TMDB Service: Skipping CollectMovies - traktService not set")
		return
	}
	log.Info("TMDB Service: Collecting movies...")

	// Step 1: Collect all TMDB movies into a slice (without converting yet)
	var allMovies []tmdb.TMDBMovie

	// Collect popular movies
	for page := 1; page <= 15; page++ {
		if movies, err := ts.tmdbCache.GetPopularMovies(page); err == nil {
			allMovies = append(allMovies, movies...)
		}
	}

	// Collect top rated movies
	for page := 1; page <= 8; page++ {
		if movies, err := ts.tmdbCache.GetTopRatedMovies(page); err == nil {
			allMovies = append(allMovies, movies...)
		}
	}

	// Collect movies by genre (expanded genres)
	genres := map[string]int{
		"Action":    28,
		"Comedy":    35,
		"Drama":     18,
		"Horror":    27,
		"Sci-Fi":    878,
		"Adventure": 12,
		"Fantasy":   14,
		"Crime":     80,
		"Thriller":  53,
		"Romance":   10749,
	}
	for _, genreID := range genres {
		for page := 1; page <= 5; page++ {
			if movies, err := ts.tmdbCache.GetMoviesByGenre(genreID, page); err == nil {
				allMovies = append(allMovies, movies...)
			}
		}
	}

	// Collect movies by year (extended to 5 years)
	currentYear := time.Now().Year()
	for year := currentYear; year >= currentYear-4; year-- {
		for page := 1; page <= 5; page++ {
			if movies, err := ts.tmdbCache.GetMoviesByYear(year, page); err == nil {
				allMovies = append(allMovies, movies...)
			}
		}
	}

	log.Infof("TMDB Service: Collected %d raw movies, processing in parallel batches...", len(allMovies))

	// Step 2: Process movies in parallel batches with rate limiting
	ts.processMoviesInParallel(allMovies, collection)
}

// CollectShows collects all show titles from TMDB sources without precaching
func (ts *TMDBService) CollectShows(collection *PrecacheCollection) {
	if !ts.IsAvailable() {
		log.Warnf("TMDB Service: Skipping CollectShows - service not available (tmdbClient=%v, tmdbCache=%v, database=%v)",
			ts.tmdbClient != nil, ts.tmdbCache != nil, ts.database != nil)
		return
	}
	if ts.traktService == nil {
		log.Warn("TMDB Service: Skipping CollectShows - traktService not set")
		return
	}
	log.Info("TMDB Service: Collecting shows...")

	// Step 1: Collect all TMDB shows into a slice (without converting yet)
	var allShows []tmdb.TMDBTVShow

	// Collect popular TV shows
	for page := 1; page <= 10; page++ {
		if shows, err := ts.tmdbCache.GetPopularTVShows(page); err == nil {
			allShows = append(allShows, shows...)
		}
	}

	// Collect TV shows by genre
	genres := map[string]int{
		"Action":   10759,
		"Comedy":   35,
		"Drama":    18,
		"Horror":   9648,
		"Sci-Fi":   10765,
		"Thriller": 53,
	}
	for _, genreID := range genres {
		for page := 1; page <= 4; page++ {
			if shows, err := ts.tmdbCache.GetTVShowsByGenre(genreID, page); err == nil {
				allShows = append(allShows, shows...)
			}
		}
	}

	log.Infof("TMDB Service: Collected %d raw shows, processing in parallel batches...", len(allShows))

	// Step 2: Process shows in parallel batches with rate limiting
	ts.processShowsInParallel(allShows, collection)
}

// processMoviesInParallel processes movies in parallel batches with rate limiting
func (ts *TMDBService) processMoviesInParallel(movies []tmdb.TMDBMovie, collection *PrecacheCollection) {
	if len(movies) == 0 {
		return
	}

	const (
		maxConcurrency = 10  // Max concurrent workers
		rateLimit      = 40  // Max requests per second
		batchSize      = 100 // Process in batches of 100
	)

	startTime := time.Now()
	// Shared rate limiter: tick every 1/rateLimit seconds (25ms for 40 req/sec)
	rateLimiter := time.NewTicker(time.Second / rateLimit)
	defer rateLimiter.Stop()

	semaphore := make(chan struct{}, maxConcurrency)
	var wg sync.WaitGroup
	var mu sync.Mutex
	processedCount := 0
	successCount := 0

	// Process in batches to show progress
	for batchStart := 0; batchStart < len(movies); batchStart += batchSize {
		batchEnd := batchStart + batchSize
		if batchEnd > len(movies) {
			batchEnd = len(movies)
		}
		batch := movies[batchStart:batchEnd]

		for _, movie := range batch {
			wg.Add(1)
			semaphore <- struct{}{} // Acquire semaphore

			go func(m tmdb.TMDBMovie) {
				defer wg.Done()
				defer func() { <-semaphore }() // Release semaphore

				// Rate limiting: wait for next tick (shared across all workers)
				<-rateLimiter.C

				traktMovie := ts.convertTMDBMovieToTrakt(m)
				if traktMovie != nil && traktMovie.IDs.IMDB != "" {
					mu.Lock()
					collection.AddMovie(traktMovie)
					successCount++
					mu.Unlock()
				}

				mu.Lock()
				processedCount++
				if processedCount%50 == 0 {
					log.Infof("TMDB Service: Processed %d/%d movies (%d with IMDB IDs)", processedCount, len(movies), successCount)
				}
				mu.Unlock()
			}(movie)
		}

		// Wait for batch to complete before starting next batch
		wg.Wait()
	}

	duration := time.Since(startTime)
	log.Infof("TMDB Service: Completed processing %d movies in %v (%d with IMDB IDs, %.1f req/sec)",
		len(movies), duration, successCount, float64(len(movies))/duration.Seconds())
}

// processShowsInParallel processes shows in parallel batches with rate limiting
func (ts *TMDBService) processShowsInParallel(shows []tmdb.TMDBTVShow, collection *PrecacheCollection) {
	if len(shows) == 0 {
		return
	}

	const (
		maxConcurrency = 10  // Max concurrent workers
		rateLimit      = 40  // Max requests per second
		batchSize      = 100 // Process in batches of 100
	)

	startTime := time.Now()
	// Shared rate limiter: tick every 1/rateLimit seconds (25ms for 40 req/sec)
	rateLimiter := time.NewTicker(time.Second / rateLimit)
	defer rateLimiter.Stop()

	semaphore := make(chan struct{}, maxConcurrency)
	var wg sync.WaitGroup
	var mu sync.Mutex
	processedCount := 0
	successCount := 0

	// Process in batches to show progress
	for batchStart := 0; batchStart < len(shows); batchStart += batchSize {
		batchEnd := batchStart + batchSize
		if batchEnd > len(shows) {
			batchEnd = len(shows)
		}
		batch := shows[batchStart:batchEnd]

		for _, show := range batch {
			wg.Add(1)
			semaphore <- struct{}{} // Acquire semaphore

			go func(s tmdb.TMDBTVShow) {
				defer wg.Done()
				defer func() { <-semaphore }() // Release semaphore

				// Rate limiting: wait for next tick (shared across all workers)
				<-rateLimiter.C

				traktShow := ts.convertTMDBShowToTrakt(s)
				if traktShow != nil && traktShow.IDs.IMDB != "" {
					mu.Lock()
					collection.AddShow(traktShow)
					successCount++
					mu.Unlock()
				}

				mu.Lock()
				processedCount++
				if processedCount%50 == 0 {
					log.Infof("TMDB Service: Processed %d/%d shows (%d with IMDB IDs)", processedCount, len(shows), successCount)
				}
				mu.Unlock()
			}(show)
		}

		// Wait for batch to complete before starting next batch
		wg.Wait()
	}

	duration := time.Since(startTime)
	log.Infof("TMDB Service: Completed processing %d shows in %v (%d with IMDB IDs, %.1f req/sec)",
		len(shows), duration, successCount, float64(len(shows))/duration.Seconds())
}

// convertTMDBMovieToTrakt converts a TMDB movie to TraktMovie format and resolves IMDB ID
func (ts *TMDBService) convertTMDBMovieToTrakt(movie tmdb.TMDBMovie) *trakt.TraktMovie {
	traktMovie := &trakt.TraktMovie{
		Title: movie.Title,
		Year:  ts.extractYearFromDate(movie.ReleaseDate),
		IDs: struct {
			Trakt int    `json:"trakt"`
			Slug  string `json:"slug"`
			IMDB  string `json:"imdb"`
			TMDB  int    `json:"tmdb"`
		}{
			TMDB: movie.ID,
		},
	}

	// Try to get IMDB ID from TMDB external IDs first (faster, direct API call)
	if ts.tmdbClient != nil {
		if externalIDs, err := ts.tmdbClient.GetMovieExternalIDs(movie.ID); err == nil && externalIDs != nil && externalIDs.IMDBID != "" {
			traktMovie.IDs.IMDB = externalIDs.IMDBID
			return traktMovie
		}
	}

	// Fallback to Cinemeta if TMDB external IDs don't have IMDB ID
	if ts.cinemetaClient != nil {
		tmdbIDStr := strconv.Itoa(movie.ID)
		if metaInfoFromCine, err := ts.cinemetaClient.GetMovieById(tmdbIDStr); err == nil && metaInfoFromCine != nil {
			traktMovie.IDs.IMDB = fmt.Sprintf("tt%d", metaInfoFromCine.IMDBID)
		}
	}

	return traktMovie
}

// convertTMDBShowToTrakt converts a TMDB TV show to TraktShow format and resolves IMDB ID
func (ts *TMDBService) convertTMDBShowToTrakt(show tmdb.TMDBTVShow) *trakt.TraktShow {
	traktShow := &trakt.TraktShow{
		Title: show.Name,
		Year:  ts.extractYearFromDate(show.FirstAirDate),
		IDs: struct {
			Trakt int    `json:"trakt"`
			Slug  string `json:"slug"`
			IMDB  string `json:"imdb"`
			TMDB  int    `json:"tmdb"`
			TVDB  int    `json:"tvdb"`
		}{
			TMDB: show.ID,
		},
	}

	// Try to get IMDB ID from Cinemeta using TMDB ID
	if ts.cinemetaClient != nil {
		tmdbIDStr := strconv.Itoa(show.ID)
		if metaInfoFromCine, err := ts.cinemetaClient.GetSeriesById(tmdbIDStr); err == nil && metaInfoFromCine != nil {
			traktShow.IDs.IMDB = fmt.Sprintf("tt%d", metaInfoFromCine.IMDBID)
		}
	}

	// Fallback to TMDB external IDs if Cinemeta does not provide an IMDB ID
	if traktShow.IDs.IMDB == "" && ts.tmdbClient != nil {
		if externalIDs, err := ts.tmdbClient.GetTVExternalIDs(show.ID); err == nil && externalIDs != nil && externalIDs.IMDBID != "" {
			traktShow.IDs.IMDB = externalIDs.IMDBID
		}
	}

	return traktShow
}

// PreCacheTMDBMovies pre-caches movies from TMDB
func (ts *TMDBService) PreCacheTMDBMovies() {
	log.Info("TMDBService.PreCacheTMDBMovies called")
	ts.preCacheTMDBMoviesWithForce(false)
}

// PreCacheTMDBMoviesForce pre-caches TMDB movies with force refresh
func (ts *TMDBService) PreCacheTMDBMoviesForce() {
	ts.preCacheTMDBMoviesWithForce(true)
}

// preCacheTMDBMoviesWithForce pre-caches movies from TMDB with optional force refresh
func (ts *TMDBService) preCacheTMDBMoviesWithForce(forceRefresh bool) {
	log.Debugf("TMDB Service: Pre-caching TMDB movies%s", map[bool]string{true: " (force refresh)", false: ""}[forceRefresh])

	if !ts.IsAvailable() {
		log.Warn("TMDB Service: Skipping TMDB movies - service not available")
		return
	}

	log.Info("TMDB Service: TMDB pre-caching starting...")

	// Pre-cache popular movies (5 pages = 100 movies)
	for page := 1; page <= 5; page++ {
		movies, err := ts.tmdbCache.GetPopularMovies(page)
		if err != nil {
			log.Errorf("TMDB Service: Failed to get TMDB popular movies (page %d): %v", page, err)
			continue
		}
		ts.preCacheTMDBMoviesFromList(movies, fmt.Sprintf("TMDB popular movies (page %d)", page), forceRefresh)
	}

	// Pre-cache top rated movies (5 pages = 100 movies)
	for page := 1; page <= 5; page++ {
		movies, err := ts.tmdbCache.GetTopRatedMovies(page)
		if err != nil {
			log.Errorf("TMDB Service: Failed to get TMDB top rated movies (page %d): %v", page, err)
			continue
		}
		ts.preCacheTMDBMoviesFromList(movies, fmt.Sprintf("TMDB top rated movies (page %d)", page), forceRefresh)
	}

	// Pre-cache upcoming movies (3 pages = 60 movies)
	for page := 1; page <= 3; page++ {
		movies, err := ts.tmdbCache.GetUpcomingMovies(page)
		if err != nil {
			log.Errorf("TMDB Service: Failed to get TMDB upcoming movies (page %d): %v", page, err)
			continue
		}
		ts.preCacheTMDBMoviesFromList(movies, fmt.Sprintf("TMDB upcoming movies (page %d)", page), forceRefresh)
	}

	// Pre-cache now playing movies (3 pages = 60 movies)
	for page := 1; page <= 3; page++ {
		movies, err := ts.tmdbCache.GetNowPlayingMovies(page)
		if err != nil {
			log.Errorf("TMDB Service: Failed to get TMDB now playing movies (page %d): %v", page, err)
			continue
		}
		ts.preCacheTMDBMoviesFromList(movies, fmt.Sprintf("TMDB now playing movies (page %d)", page), forceRefresh)
	}

	// Pre-cache movies by genre (Action, Comedy, Drama, Horror, Sci-Fi)
	genres := map[string]int{
		"Action": 10759, // Action & Adventure
		"Comedy": 35,
		"Drama":  18,
		"Horror": 9648,  // Mystery (closest available to horror for TV)
		"Sci-Fi": 10765, // Sci-Fi & Fantasy
	}

	for genreName, genreID := range genres {
		for page := 1; page <= 2; page++ {
			movies, err := ts.tmdbCache.GetMoviesByGenre(genreID, page)
			if err != nil {
				log.Errorf("TMDB Service: Failed to get TMDB %s movies (page %d): %v", genreName, page, err)
				continue
			}
			ts.preCacheTMDBMoviesFromList(movies, fmt.Sprintf("TMDB %s movies (page %d)", genreName, page), forceRefresh)
		}
	}

	// Pre-cache movies by year (current year and previous 2 years)
	currentYear := time.Now().Year()
	for year := currentYear; year >= currentYear-2; year-- {
		for page := 1; page <= 2; page++ {
			movies, err := ts.tmdbCache.GetMoviesByYear(year, page)
			if err != nil {
				log.Errorf("TMDB Service: Failed to get TMDB movies for year %d (page %d): %v", year, page, err)
				continue
			}
			ts.preCacheTMDBMoviesFromList(movies, fmt.Sprintf("TMDB movies %d (page %d)", year, page), forceRefresh)
		}
	}

	log.Info("TMDB Service: TMDB pre-caching completed")
}

// PreCacheTMDBShows pre-caches TV shows from TMDB
func (ts *TMDBService) PreCacheTMDBShows() {
	log.Info("TMDBService.PreCacheTMDBShows called")
	ts.preCacheTMDBShowsWithForce(false)
}

// PreCacheTMDBShowsForce pre-caches TMDB TV shows with force refresh
func (ts *TMDBService) PreCacheTMDBShowsForce() {
	ts.preCacheTMDBShowsWithForce(true)
}

// preCacheTMDBShowsWithForce pre-caches TV shows from TMDB with optional force refresh
func (ts *TMDBService) preCacheTMDBShowsWithForce(forceRefresh bool) {
	log.Debugf("TMDB Service: Pre-caching TMDB TV shows%s", map[bool]string{true: " (force refresh)", false: ""}[forceRefresh])

	if !ts.IsAvailable() {
		log.Warn("TMDB Service: Skipping TMDB TV shows - service not available")
		return
	}

	log.Info("TMDB Service: TMDB TV shows pre-caching starting...")

	// Pre-cache popular TV shows (5 pages = 100 shows)
	for page := 1; page <= 5; page++ {
		shows, err := ts.tmdbCache.GetPopularTVShows(page)
		if err != nil {
			log.Errorf("TMDB Service: Failed to get TMDB popular TV shows (page %d): %v", page, err)
			continue
		}
		ts.preCacheTMDBShowsFromList(shows, fmt.Sprintf("TMDB popular TV shows (page %d)", page), forceRefresh)
	}

	// Pre-cache top rated TV shows (5 pages = 100 shows)
	for page := 1; page <= 5; page++ {
		shows, err := ts.tmdbCache.GetTopRatedTVShows(page)
		if err != nil {
			log.Errorf("TMDB Service: Failed to get TMDB top rated TV shows (page %d): %v", page, err)
			continue
		}
		ts.preCacheTMDBShowsFromList(shows, fmt.Sprintf("TMDB top rated TV shows (page %d)", page), forceRefresh)
	}

	// Pre-cache on the air TV shows (3 pages = 60 shows)
	for page := 1; page <= 3; page++ {
		shows, err := ts.tmdbCache.GetOnTheAirTVShows(page)
		if err != nil {
			log.Errorf("TMDB Service: Failed to get TMDB on the air TV shows (page %d): %v", page, err)
			continue
		}
		ts.preCacheTMDBShowsFromList(shows, fmt.Sprintf("TMDB on the air TV shows (page %d)", page), forceRefresh)
	}

	// Pre-cache airing today TV shows (3 pages = 60 shows)
	for page := 1; page <= 3; page++ {
		shows, err := ts.tmdbCache.GetAiringTodayTVShows(page)
		if err != nil {
			log.Errorf("TMDB Service: Failed to get TMDB airing today TV shows (page %d): %v", page, err)
			continue
		}
		ts.preCacheTMDBShowsFromList(shows, fmt.Sprintf("TMDB airing today TV shows (page %d)", page), forceRefresh)
	}

	// Pre-cache TV shows by genre (Action, Comedy, Drama, Horror, Sci-Fi)
	genres := map[string]int{
		"Action": 28,
		"Comedy": 35,
		"Drama":  18,
		"Horror": 27,
		"Sci-Fi": 878,
	}

	for genreName, genreID := range genres {
		for page := 1; page <= 2; page++ {
			shows, err := ts.tmdbCache.GetTVShowsByGenre(genreID, page)
			if err != nil {
				log.Errorf("TMDB Service: Failed to get TMDB %s TV shows (page %d): %v", genreName, page, err)
				continue
			}
			ts.preCacheTMDBShowsFromList(shows, fmt.Sprintf("TMDB %s TV shows (page %d)", genreName, page), forceRefresh)
		}
	}

	log.Info("TMDB Service: TMDB TV shows pre-caching completed")
}

// preCacheTMDBMoviesFromList pre-caches a list of TMDB movies
func (ts *TMDBService) preCacheTMDBMoviesFromList(movies []tmdb.TMDBMovie, source string, forceRefresh bool) {
	if len(movies) == 0 {
		return
	}

	log.Infof("TMDB Service: Pre-caching %d movies from %s", len(movies), source)

	for _, movie := range movies {
		// Convert TMDB movie to TraktMovie format for consistency
		traktMovie := &trakt.TraktMovie{
			Year: ts.extractYearFromDate(movie.ReleaseDate),
			IDs: struct {
				Trakt int    `json:"trakt"`
				Slug  string `json:"slug"`
				IMDB  string `json:"imdb"`
				TMDB  int    `json:"tmdb"`
			}{
				TMDB: movie.ID,
			},
		}

		// Try to get IMDB ID from Cinemeta using TMDB ID
		imdbID := uint(0)
		if ts.cinemetaClient != nil {
			tmdbIDStr := strconv.Itoa(movie.ID)
			if metaInfoFromCine, err := ts.cinemetaClient.GetMovieById(tmdbIDStr); err == nil && metaInfoFromCine != nil {
				imdbID = metaInfoFromCine.IMDBID
				log.Debugf("TMDB Service: Got IMDB ID %s for TMDB movie %d (%s) from Cinemeta",
					fmt.Sprintf("tt%d", imdbID), movie.ID, movie.Title)
			} else {
				log.Debugf("TMDB Service: Failed to get IMDB ID from Cinemeta for TMDB movie %d (%s): %v",
					movie.ID, movie.Title, err)
			}
		}

		// Create MetaInfo for torrent search
		metaInfo := &appmodel.MetaInfo{
			Name:     movie.Title,
			FromYear: traktMovie.Year,
			ToYear:   traktMovie.Year,
			IMDBID:   imdbID,
		}

		// Pre-cache torrents for this movie
		ts.preCacheMovieTorrents(metaInfo, source, forceRefresh)
	}
}

// extractYearFromDate extracts year from date string
func (ts *TMDBService) extractYearFromDate(dateStr string) int {
	if dateStr == "" {
		return 0
	}

	// Parse date string (format: "2023-12-25")
	if len(dateStr) >= 4 {
		if year, err := strconv.Atoi(dateStr[:4]); err == nil {
			return year
		}
	}
	return 0
}

// preCacheTMDBShowsFromList pre-caches a list of TMDB TV shows
func (ts *TMDBService) preCacheTMDBShowsFromList(shows []tmdb.TMDBTVShow, source string, forceRefresh bool) {
	if len(shows) == 0 {
		return
	}

	log.Infof("TMDB Service: Pre-caching %d TV shows from %s", len(shows), source)

	for _, show := range shows {
		// Convert TMDB TV show to TraktShow format for consistency
		traktShow := &trakt.TraktShow{
			Year: ts.extractYearFromDate(show.FirstAirDate),
			IDs: struct {
				Trakt int    `json:"trakt"`
				Slug  string `json:"slug"`
				IMDB  string `json:"imdb"`
				TMDB  int    `json:"tmdb"`
				TVDB  int    `json:"tvdb"`
			}{
				TMDB: show.ID,
			},
		}

		// Try to get IMDB ID from Cinemeta using TMDB ID
		imdbID := uint(0)
		if ts.cinemetaClient != nil {
			tmdbIDStr := strconv.Itoa(show.ID)
			if metaInfoFromCine, err := ts.cinemetaClient.GetSeriesById(tmdbIDStr); err == nil && metaInfoFromCine != nil {
				imdbID = metaInfoFromCine.IMDBID
				log.Debugf("TMDB Service: Got IMDB ID %s for TMDB series %d (%s) from Cinemeta",
					fmt.Sprintf("tt%d", imdbID), show.ID, show.Name)
			} else {
				log.Debugf("TMDB Service: Failed to get IMDB ID from Cinemeta for TMDB series %d (%s): %v",
					show.ID, show.Name, err)
			}
		}

		// Fallback to TMDB external IDs if Cinemeta does not provide an IMDB ID
		if imdbID == 0 && ts.tmdbClient != nil {
			if externalIDs, err := ts.tmdbClient.GetTVExternalIDs(show.ID); err == nil && externalIDs != nil && externalIDs.IMDBID != "" {
				normalized := strings.TrimPrefix(externalIDs.IMDBID, "tt")
				if parsed, parseErr := strconv.ParseUint(normalized, 10, 32); parseErr == nil {
					imdbID = uint(parsed)
					log.Debugf("TMDB Service: Derived IMDB ID %s for TMDB series %d (%s) via TMDB external IDs",
						externalIDs.IMDBID, show.ID, show.Name)
				} else {
					log.Debugf("TMDB Service: Failed to parse IMDB ID %s for TMDB series %d (%s): %v",
						externalIDs.IMDBID, show.ID, show.Name, parseErr)
				}
			} else if err != nil {
				log.Debugf("TMDB Service: Failed to fetch external IDs for TMDB series %d (%s): %v", show.ID, show.Name, err)
			}
		}

		// Create MetaInfo for torrent search
		metaInfo := &appmodel.MetaInfo{
			Name:     show.Name,
			FromYear: traktShow.Year,
			ToYear:   traktShow.Year,
			IMDBID:   imdbID,
		}

		// Pre-cache torrents for this TV show
		ts.preCacheShowTorrents(metaInfo, source, forceRefresh)
	}
}

// preCacheShowTorrents pre-caches torrents for a TV show
func (ts *TMDBService) preCacheShowTorrents(metaInfo *appmodel.MetaInfo, source string, forceRefresh bool) {
	if metaInfo.Name == "" || metaInfo.FromYear == 0 {
		return
	}

	if ts.prowlarrClient == nil {
		log.Warnf("TMDB Service: Cannot pre-cache TV show %s (%d) - Prowlarr client not available", metaInfo.Name, metaInfo.FromYear)
		return
	}

	// Cache keys must use IMDB ID only - skip if not available
	if metaInfo.IMDBID == 0 {
		log.Debugf("TMDB Service: Skipping TV show %s (%d) - no IMDB ID available (required for cache key)", metaInfo.Name, metaInfo.FromYear)
		return
	}

	// Check if entire series is already cached and FRESH (unless force refresh)
	cacheKey := fmt.Sprintf("series_tt%d", metaInfo.IMDBID)
	if !forceRefresh && ts.database != nil {
		// Check cache age - refresh if older than 30 days to capture new torrents/episodes
		// GetTorrentCacheAge handles series by checking episode entries
		if cacheAge, err := ts.database.GetTorrentCacheAge(cacheKey); err == nil {
			if cacheAge < 30*24 { // Less than 30 days old
				log.Debugf("TMDB Service: TV show %s (%d) cached %.1f hours ago, skipping (fresh)", metaInfo.Name, metaInfo.FromYear, cacheAge)
				return
			}
			log.Infof("TMDB Service: TV show %s (%d) cached %.1f days ago, refreshing to get new episodes/torrents", metaInfo.Name, metaInfo.FromYear, cacheAge/24)
		}
	} else if forceRefresh {
		log.Debugf("TMDB Service: Force refresh requested for %s (%d)", metaInfo.Name, metaInfo.FromYear)
	}

	log.Infof("TMDB Service: Pre-caching entire series %s (%d) - storing all episodes", metaInfo.Name, metaInfo.FromYear)

	// Search for torrents with improved search terms
	searchQuery := BuildImprovedSearchQuery(metaInfo.Name, metaInfo.FromYear)
	log.Debugf("TMDB Service: Searching torrents for: %s (source: %s)", searchQuery, source)

	// Search all indexers at once (single API call instead of N calls)
	torrents, err := ts.prowlarrClient.SearchSeriesTorrentsAllIndexers(searchQuery)
	if err != nil {
		log.Errorf("TMDB: Failed to search all indexers: %v", err)
		return
	}

	if len(torrents) == 0 {
		log.Debugf("TMDB Service: No torrents found for TV show %s", metaInfo.Name)
		return
	}

	log.Debugf("TMDB Service: Found %d torrents for TV show %s, filtering before InfoHash fetch", len(torrents), metaInfo.Name)

	// Convert to canonical cached stream records
	var allRecords []appmodel.CachedStreamRecord
	for _, torrent := range torrents {
		// Parse torrent title to get metadata
		titleInfo := titleparser.Parse(torrent.Title)

		// ID field must use IMDB ID only
		if metaInfo.IMDBID == 0 {
			log.Debugf("TMDB Service: Skipping torrent record for TV show %s - no IMDB ID", metaInfo.Name)
			continue
		}
		recordID := fmt.Sprintf("series_tt%d", metaInfo.IMDBID)
		record := appmodel.CachedStreamRecord{
			ContentType: "series",
			ID:          recordID,
			MetaInfo:    metaInfo,
			Torrent:     torrent,
			TitleInfo:   titleInfo,
		}
		allRecords = append(allRecords, record)
	}

	// Use series-specific filtering pipeline
	var filteredRecords []appmodel.CachedStreamRecord
	var result FilteringResult
	if ts.filteringPipeline != nil {
		options := PreCachingOptions()
		options.ContentType = "series"
		// Use IMDB ID from metaInfo if available (from Cinemeta lookup)
		if metaInfo.IMDBID != 0 {
			options.ContentID = fmt.Sprintf("tt%d", metaInfo.IMDBID)
		} else {
			options.ContentID = "" // No IMDB ID available
		}
		options.LogFiltering = true

		// Process through unified pipeline (it will group by episode internally)
		filteredRecords, result = ts.filteringPipeline.ProcessCachedStreamRecords(allRecords, options)

		log.Infof("TMDB Service: Series pipeline processed %d → %d torrents for TV show %s (filtered: %d, final: %d)",
			len(allRecords), len(filteredRecords), metaInfo.Name, result.FilteredCount, result.FinalCount)

		// If all filtered out, apply fallback for pre-cache (should always cache something)
		if len(filteredRecords) == 0 && len(allRecords) > 0 {
			log.Warnf("TMDB Service: All %d torrents filtered out for %s, applying fallback (top 10)", len(allRecords), metaInfo.Name)
			// Sort by seeders and take top N as fallback
			sort.Slice(allRecords, func(i, j int) bool {
				if allRecords[i].Torrent != nil && allRecords[j].Torrent != nil {
					return allRecords[i].Torrent.Seeders > allRecords[j].Torrent.Seeders
				}
				return false
			})
			topN := 10
			if len(allRecords) < topN {
				topN = len(allRecords)
			}
			filteredRecords = allRecords[:topN]
			log.Debugf("TMDB Service: Fallback returned %d records for %s", len(filteredRecords), metaInfo.Name)
		}
	} else {
		// No filtering pipeline available, use all records
		filteredRecords = allRecords
		log.Debugf("TMDB Service: No series pipeline available, caching all %d torrents for TV show %s", len(allRecords), metaInfo.Name)
	}

	// Convert to StreamRecord format for persistence
	if ts.torrentService != nil && len(filteredRecords) > 0 {
		filtered := make([]*StreamRecord, 0, len(filteredRecords))

		// IMDB ID must come from Cinemeta (already in metaInfo from TMDB->Cinemeta lookup)
		// No fallback to torrent extraction - Cinemeta is the authoritative source
		if metaInfo.IMDBID == 0 {
			log.Warnf("TMDB Service: Skipping persistence for TV show %s - no IMDB ID from Cinemeta (required for cache key)", metaInfo.Name)
			return
		}
		extractedIMDBID := fmt.Sprintf("tt%d", metaInfo.IMDBID)
		log.Debugf("TMDB Service: Using IMDB ID %s from Cinemeta for TV show %s", extractedIMDBID, metaInfo.Name)

		for _, cached := range filteredRecords {
			record := &StreamRecord{
				ContentType: cached.ContentType,
				ID:          cached.ID,
				Season:      cached.Season,
				Episode:     cached.Episode,
				MetaInfo:    cached.MetaInfo,
				Torrent:     cached.Torrent,
				TitleInfo:   cached.TitleInfo,
				Prowlarr:    ts.prowlarrClient,
			}
			filtered = append(filtered, record)
		}

		// Use PersistResultsByEpisode for series (episode grouping + InfoHash optimization)
		// Use extracted IMDB ID if found
		_, err := ts.torrentService.PersistResultsByEpisode("series", extractedIMDBID, filtered)
		if err != nil {
			log.Warnf("TMDB Service: Persist by episode failed: %v", err)
		} else {
			if extractedIMDBID != "" {
				log.Infof("TMDB Service: Successfully cached torrents for TV show %s (%s) with IMDB ID %s", metaInfo.Name, source, extractedIMDBID)
			} else {
				log.Infof("TMDB Service: Successfully cached torrents for TV show %s (%s) (no IMDB ID found in torrents)", metaInfo.Name, source)
			}
		}
	} else if len(filteredRecords) > 0 {
		// Fallback to direct database persistence if torrentService not available
		// IMDB ID must come from Cinemeta - no fallback to torrent extraction
		if metaInfo.IMDBID == 0 {
			log.Warnf("TMDB Service: Skipping fallback persistence for TV show %s - no IMDB ID from Cinemeta", metaInfo.Name)
			return
		}
		fallbackIMDBID := fmt.Sprintf("tt%d", metaInfo.IMDBID)

		data, err := json.Marshal(filteredRecords)
		if err != nil {
			log.Errorf("TMDB Service: Failed to marshal torrent records for %s: %v", searchQuery, err)
			return
		}

		// Use base cache key for fallback persistence (though episodes should be persisted via PersistResultsByEpisode)
		fallbackCacheKey := fmt.Sprintf("series_tt%d", metaInfo.IMDBID)
		err = ts.database.SetTorrentResults(
			fallbackCacheKey,
			fallbackIMDBID,
			metaInfo.Name,
			"series",
			data,
		)
		if err != nil {
			log.Errorf("TMDB Service: Failed to cache torrent results for %s: %v", searchQuery, err)
		} else {
			log.Infof("TMDB Service: Cached %d torrents for TV show %s (%s)", len(filteredRecords), metaInfo.Name, source)
		}
	}

	// Skip manual WAL checkpoint - handled by background scheduler every 5 minutes
}

// preCacheMovieTorrents pre-caches torrents for a movie
func (ts *TMDBService) preCacheMovieTorrents(metaInfo *appmodel.MetaInfo, source string, forceRefresh bool) {
	if metaInfo.Name == "" || metaInfo.FromYear == 0 {
		return
	}

	if ts.prowlarrClient == nil {
		log.Debug("TMDB Service: Prowlarr client not available, skipping torrent search")
		return
	}

	// Cache keys must use IMDB ID only - skip if not available
	if metaInfo.IMDBID == 0 {
		log.Debugf("TMDB Service: Skipping movie %s (%d) - no IMDB ID available (required for cache key)", metaInfo.Name, metaInfo.FromYear)
		return
	}

	// Check if already cached and FRESH (unless force refresh)
	cacheKey := fmt.Sprintf("movie_tt%d", metaInfo.IMDBID)
	if !forceRefresh && ts.database != nil {
		// Check cache age - refresh if older than 30 days to capture new torrents
		if cacheAge, err := ts.database.GetTorrentCacheAge(cacheKey); err == nil {
			if cacheAge < 30*24 { // Less than 30 days old
				log.Debugf("TMDB Service: Movie %s (%d) cached %.1f hours ago, skipping (fresh)", metaInfo.Name, metaInfo.FromYear, cacheAge)
				return
			}
			log.Infof("TMDB Service: Movie %s (%d) cached %.1f days ago, refreshing to get new torrents", metaInfo.Name, metaInfo.FromYear, cacheAge/24)
		} else {
			// Cache doesn't exist - need to create it
			log.Debugf("TMDB Service: Movie %s (%d) not in cache, will create", metaInfo.Name, metaInfo.FromYear)
		}
	}

	log.Infof("TMDB Service: Pre-caching torrents for %s (%d)%s", metaInfo.Name, metaInfo.FromYear, map[bool]string{true: " (force refresh)", false: ""}[forceRefresh])

	// Search for torrents with improved search query
	searchQuery := BuildImprovedSearchQuery(metaInfo.Name, metaInfo.FromYear)
	log.Debugf("TMDB Service: Searching torrents for: %s (source: %s)", searchQuery, source)

	// Search all indexers at once (single API call instead of N calls)
	torrents, err := ts.prowlarrClient.SearchMoviesTorrentsAllIndexers(searchQuery)
	if err != nil {
		log.Errorf("TMDB: Failed to search all indexers: %v", err)
		return
	}

	if len(torrents) == 0 {
		log.Debugf("TMDB Service: No torrents found for %s", searchQuery)
		return
	}

	// Fetch InfoHash concurrently for all torrents (parallel for speed)
	if ts.prowlarrClient != nil {
		var wg sync.WaitGroup
		semaphore := make(chan struct{}, 10) // Limit concurrent requests

		for i := range torrents {
			torrent := torrents[i]
			if torrent.InfoHash == "" {
				wg.Add(1)
				go func(t *prowlarr.Torrent) {
					defer wg.Done()
					semaphore <- struct{}{}
					defer func() { <-semaphore }()

					enriched, err := ts.prowlarrClient.FetchInfoHash(t)
					if err == nil && enriched.InfoHash != "" {
						t.InfoHash = enriched.InfoHash
						t.MagnetUri = enriched.MagnetUri
					}
				}(torrent)
			}
		}
		wg.Wait()
		log.Debugf("TMDB Service: Fetched InfoHash for %d torrents", len(torrents))
	}

	// Convert to canonical cached stream records
	var allRecords []appmodel.CachedStreamRecord
	for _, torrent := range torrents {
		// Parse torrent title to get metadata
		titleInfo := titleparser.Parse(torrent.Title)

		// ID field must use IMDB ID only
		if metaInfo.IMDBID == 0 {
			log.Debugf("TMDB Service: Skipping torrent record for movie %s - no IMDB ID", metaInfo.Name)
			continue
		}
		recordID := fmt.Sprintf("movie_tt%d", metaInfo.IMDBID)
		record := appmodel.CachedStreamRecord{
			ContentType: "movie",
			ID:          recordID,
			MetaInfo:    metaInfo,
			Torrent:     torrent,
			TitleInfo:   titleInfo,
		}
		allRecords = append(allRecords, record)
	}

	// Use movie-specific filtering pipeline
	var filteredRecords []appmodel.CachedStreamRecord
	var result FilteringResult
	if ts.filteringPipeline != nil {
		options := PreCachingOptions()
		options.ContentType = "movie"
		// Use IMDB ID from metaInfo if available (from Cinemeta lookup)
		if metaInfo.IMDBID != 0 {
			options.ContentID = fmt.Sprintf("tt%d", metaInfo.IMDBID)
		} else {
			options.ContentID = "" // No IMDB ID available
		}
		options.LogFiltering = true

		// Process through unified pipeline
		filteredRecords, result = ts.filteringPipeline.ProcessCachedStreamRecords(allRecords, options)

		log.Infof("TMDB Service: Movie pipeline processed %d → %d torrents for %s (filtered: %d, final: %d)",
			len(allRecords), len(filteredRecords), metaInfo.Name, result.FilteredCount, result.FinalCount)
	} else {
		// No filtering pipeline available, use all records
		filteredRecords = allRecords
		log.Debugf("TMDB Service: No movie pipeline available, caching all %d torrents for %s", len(allRecords), metaInfo.Name)
	}

	// Apply year consensus filtering: if year was not provided or differs from consensus, find most common year
	// and remove records with different years. This helps when multiple movies with same name exist.
	// Note: metaInfo.FromYear might be set from TMDB, but torrents might have different years
	// First, try to get stored year from existing cache entry to avoid recalculating
	storedYear := 0
	if ts.database != nil && metaInfo.IMDBID != 0 {
		extractedIMDBID := fmt.Sprintf("tt%d", metaInfo.IMDBID)
		if cachedYear, err := ts.database.GetTorrentCacheYearByIMDB(extractedIMDBID, "movie"); err == nil && cachedYear > 0 {
			storedYear = cachedYear
			log.Debugf("TMDB Service: Using stored year %d from existing cache entry for %s", storedYear, extractedIMDBID)
		}
	}
	
	// Store consensus year to pass to PersistResults for database storage (metadata year takes priority if available)
	consensusYear := storedYear
	if consensusYear == 0 && len(filteredRecords) > 1 {
		// Only calculate consensus if we don't have a stored year
		calculatedConsensus := FindYearConsensusFromRecords(filteredRecords)
		if calculatedConsensus > 0 {
			consensusYear = calculatedConsensus
			// Apply consensus even if metaInfo.FromYear is set, as torrents might have different years
			originalCount := len(filteredRecords)
			filteredRecords = FilterRecordsByYear(filteredRecords, consensusYear)
			if len(filteredRecords) < originalCount {
				log.Infof("TMDB Service: Year consensus filtering - detected year %d from %d records, removed %d records with different years, keeping %d",
					consensusYear, originalCount, originalCount-len(filteredRecords), len(filteredRecords))
			}
		}
	} else if storedYear > 0 {
		// Use stored year for filtering even if we have it
		originalCount := len(filteredRecords)
		filteredRecords = FilterRecordsByYear(filteredRecords, storedYear)
		if len(filteredRecords) < originalCount {
			log.Debugf("TMDB Service: Using stored year %d for filtering - removed %d records with different years, keeping %d",
				storedYear, originalCount-len(filteredRecords), len(filteredRecords))
		}
	}

	// Convert to StreamRecord format for persistence
	if ts.torrentService != nil && len(filteredRecords) > 0 {
		filtered := make([]*StreamRecord, 0, len(filteredRecords))

		// IMDB ID must come from Cinemeta (already in metaInfo from TMDB->Cinemeta lookup)
		// No fallback to torrent extraction - Cinemeta is the authoritative source
		if metaInfo.IMDBID == 0 {
			log.Warnf("TMDB Service: Skipping persistence for movie %s - no IMDB ID from Cinemeta (required for cache key)", metaInfo.Name)
			return
		}
		extractedIMDBID := fmt.Sprintf("tt%d", metaInfo.IMDBID)
		log.Debugf("TMDB Service: Using IMDB ID %s from Cinemeta for movie %s", extractedIMDBID, metaInfo.Name)

		for _, cached := range filteredRecords {
			record := &StreamRecord{
				ContentType: cached.ContentType,
				ID:          cached.ID,
				Season:      cached.Season,
				Episode:     cached.Episode,
				MetaInfo:    cached.MetaInfo,
				Torrent:     cached.Torrent,
				TitleInfo:   cached.TitleInfo,
				Prowlarr:    ts.prowlarrClient,
			}
			filtered = append(filtered, record)
		}

		// CRITICAL: Sort filtered records, then fetch InfoHash with deduplication
		// Flow: filter → sort → get infohash → check for duplicate → store until topN is reached
		// Get pruneTopN configuration
		cacheKey := fmt.Sprintf("movie_%s", extractedIMDBID)
		pruneTopN := GetPruneTopNForCacheKey(cacheKey, ts.cacheService, 5)

		// Step 1: Sort filtered records by user preference (if not already sorted by pipeline)
		// ProcessCachedStreamRecords may have sorted, but we ensure sorting here
		if ts.filteringPipeline != nil {
			filtered = SortStreamRecordsByUserPreference(filtered, "movie", extractedIMDBID, ts.filteringPipeline)
		}

		// Step 2: Fetch InfoHash with deduplication, stopping at topN unique torrents
		// Flow: filter → sort → get infohash → check for duplicate → store until topN is reached
		if ts.prowlarrClient != nil && ts.database != nil {
			filteredWithInfoHash := FetchInfoHashForTopNWithDeduplication(filtered, pruneTopN, ts.prowlarrClient, ts.database)
			if len(filteredWithInfoHash) > 0 {
				filtered = filteredWithInfoHash
				log.Debugf("TMDB Service: Fetched InfoHash for %d unique movie torrents (target pruneTopN=%d) before persistence", len(filteredWithInfoHash), pruneTopN)
			} else {
				log.Warnf("TMDB Service: Failed to fetch InfoHash for any movie torrents for %s - cannot proceed", metaInfo.Name)
				return
			}
		}

		// Use PersistResults for movies (InfoHash already fetched above)
		// Use extracted IMDB ID if found, otherwise empty string (will use cacheKey as fallback)
		// Pass consensus year - metadata year will take priority if available
		_, err := ts.torrentService.PersistResults("movie", extractedIMDBID, 0, 0, filtered, consensusYear)
		if err != nil {
			log.Warnf("TMDB Service: Persist movie failed: %v", err)
		} else {
			if extractedIMDBID != "" {
				log.Infof("TMDB Service: Successfully cached torrents for %s (%s) with IMDB ID %s", metaInfo.Name, source, extractedIMDBID)
			} else {
				log.Infof("TMDB Service: Successfully cached torrents for %s (%s) (no IMDB ID found in torrents)", metaInfo.Name, source)
			}
		}
	} else if len(filteredRecords) > 0 {
		// Fallback to direct database persistence if torrentService not available
		// IMDB ID must come from Cinemeta - no fallback to torrent extraction
		if metaInfo.IMDBID == 0 {
			log.Warnf("TMDB Service: Skipping fallback persistence for movie %s - no IMDB ID from Cinemeta", metaInfo.Name)
			return
		}
		fallbackIMDBID := fmt.Sprintf("tt%d", metaInfo.IMDBID)

		data, err := json.Marshal(filteredRecords)
		if err != nil {
			log.Errorf("TMDB Service: Failed to marshal torrent records for %s: %v", searchQuery, err)
			return
		}

		err = ts.database.SetTorrentResults(
			cacheKey,
			fallbackIMDBID,
			metaInfo.Name,
			"movie",
			data,
		)
		if err != nil {
			log.Errorf("TMDB Service: Failed to cache torrent results for %s: %v", searchQuery, err)
		} else {
			log.Infof("TMDB Service: Cached %d torrents for %s (%s)", len(filteredRecords), metaInfo.Name, source)
		}
	}

	// Skip manual WAL checkpoint - handled by background scheduler every 5 minutes
}
