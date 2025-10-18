package services

import (
	"encoding/json"
	"fmt"
	"strconv"
	"sync"
	"time"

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
	tmdbClient       *tmdb.TMDB
	tmdbCache        *tmdb.TMDBCache
	database         *database.Database
	prowlarrClient   *prowlarr.Prowlarr
	userData         UserDataInterface
	filteringService *FilteringService
}

// NewTMDBService creates a new TMDB service instance
func NewTMDBService(tmdbAPIKey string, database *database.Database, prowlarrClient *prowlarr.Prowlarr) *TMDBService {
	tmdbClient := tmdb.NewTMDB(tmdbAPIKey)
	var tmdbCache *tmdb.TMDBCache
	if tmdbClient != nil {
		tmdbCache = tmdb.NewTMDBCache(tmdbClient)
		log.Infof("TMDB Service: TMDB client initialized successfully")
	} else {
		log.Warnf("TMDB Service: TMDB client not initialized - API key: %s", map[bool]string{true: "provided", false: "missing"}[tmdbAPIKey != ""])
	}

	return &TMDBService{
		tmdbClient:       tmdbClient,
		tmdbCache:        tmdbCache,
		database:         database,
		prowlarrClient:   prowlarrClient,
		filteringService: NewFilteringService(),
	}
}

// IsAvailable returns true if TMDB service is properly initialized
func (ts *TMDBService) IsAvailable() bool {
	return ts.tmdbClient != nil && ts.tmdbCache != nil && ts.database != nil
}

// SetUserData sets the user configuration for filtering
func (ts *TMDBService) SetUserData(ud UserDataInterface) {
	if ts != nil {
		ts.userData = ud
	}
}

// StartNightlyPreCaching starts the nightly TMDB pre-caching routine
func (ts *TMDBService) StartNightlyPreCaching() {
	if !ts.IsAvailable() {
		log.Warn("TMDB Service: Nightly pre-caching not started - service not available")
		return
	}

	log.Info("TMDB Service: Starting nightly pre-caching routine")

	// Calculate time until 2:00 AM
	now := time.Now()
	targetTime := time.Date(now.Year(), now.Month(), now.Day(), 2, 0, 0, 0, now.Location())
	if targetTime.Before(now) {
		targetTime = targetTime.Add(24 * time.Hour)
	}
	duration := targetTime.Sub(now)

	log.Infof("TMDB Service: Next TMDB pre-caching scheduled in %v at %v", duration, targetTime.Format("2006-01-02 15:04:05"))

	// Wait until 2:00 AM
	time.Sleep(duration)

	// Run pre-caching every 24 hours
	ticker := time.NewTicker(24 * time.Hour)
	defer ticker.Stop()

	for {
		log.Info("TMDB Service: Starting scheduled TMDB pre-caching")
		ts.PreCacheTMDBMovies()
		ts.PreCacheTMDBShows()
		log.Info("TMDB Service: Scheduled TMDB pre-caching completed")

		// Wait for next tick
		<-ticker.C
	}
}

// PreCacheTMDBMovies pre-caches movies from TMDB
func (ts *TMDBService) PreCacheTMDBMovies() {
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
		"Action": 28,
		"Comedy": 35,
		"Drama":  18,
		"Horror": 27,
		"Sci-Fi": 878,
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

		// Create MetaInfo for torrent search
		metaInfo := &appmodel.MetaInfo{
			Name:     movie.Title,
			FromYear: traktMovie.Year,
			ToYear:   traktMovie.Year,
			IMDBID:   0, // TMDB doesn't provide IMDB ID directly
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

		// Create MetaInfo for torrent search
		metaInfo := &appmodel.MetaInfo{
			Name:     show.Name,
			FromYear: traktShow.Year,
			ToYear:   traktShow.Year,
			IMDBID:   0, // TMDB doesn't provide IMDB ID directly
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

	// Create cache key for TV show
	cacheKey := fmt.Sprintf("series:%s_%d", metaInfo.Name, metaInfo.FromYear)

	// Check if already cached (unless force refresh)
	if !forceRefresh && ts.database != nil {
		if _, err := ts.database.GetTorrentResults(cacheKey); err == nil {
			log.Debugf("TMDB Service: TV show %s (%d) already cached, skipping", metaInfo.Name, metaInfo.FromYear)
			return
		}
	}

	log.Debugf("TMDB Service: Pre-caching torrents for TV show %s (%d) from %s", metaInfo.Name, metaInfo.FromYear, source)

	// Search for torrents with improved search terms
	searchQuery := ts.buildImprovedSearchQuery(metaInfo.Name, metaInfo.FromYear)
	log.Debugf("TMDB Service: Searching torrents for: %s (source: %s)", searchQuery, source)

	// Search for torrents using Prowlarr (no tag filtering for TMDB)
	torrents, err := ts.prowlarrClient.SearchSeriesByTags(searchQuery, []int{})
	if err != nil {
		log.Warnf("TMDB Service: Failed to search torrents for %s: %v", searchQuery, err)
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

		record := appmodel.CachedStreamRecord{
			ContentType: "series",
			ID:          fmt.Sprintf("series:%s_%d", metaInfo.Name, metaInfo.FromYear),
			MetaInfo:    metaInfo,
			Torrent:     torrent,
			TitleInfo:   titleInfo,
		}
		allRecords = append(allRecords, record)
	}

	// Apply user-defined filtering
	var filteredRecords []appmodel.CachedStreamRecord
	if ts.userData != nil && ts.filteringService != nil {
		// Convert records to FilterRecord interface for FilteringService
		filterRecords := make([]FilterRecord, 0, len(allRecords))
		for _, record := range allRecords {
			filterRecords = append(filterRecords, &tmdbFilterRecord{
				record:      record,
				contentType: "series",
			})
		}

		// Apply user-defined filtering
		excludeFilter := ts.filteringService.CreateExcludeFilter(ts.userData)
		for _, record := range filterRecords {
			if !excludeFilter(record) {
				if tr, ok := record.(*tmdbFilterRecord); ok {
					filteredRecords = append(filteredRecords, tr.record)
				}
			}
		}

		log.Infof("TMDB Service: Filtered %d → %d torrents for TV show %s using user settings", len(allRecords), len(filteredRecords), metaInfo.Name)
	} else {
		// No user data available, use all records
		filteredRecords = allRecords
		log.Debugf("TMDB Service: No user data available, caching all %d torrents for TV show %s", len(allRecords), metaInfo.Name)
	}

	// Cache the filtered results
	if ts.database != nil && len(filteredRecords) > 0 {
		data, err := json.Marshal(filteredRecords)
		if err != nil {
			log.Errorf("TMDB Service: Failed to marshal torrent records for %s: %v", searchQuery, err)
			return
		}

		err = ts.database.SetTorrentResults(
			cacheKey,
			"", // IMDB ID not available from TMDB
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

	// Create cache key for movie
	cacheKey := fmt.Sprintf("movie:%s_%d", metaInfo.Name, metaInfo.FromYear)

	// Check if already cached (unless force refresh)
	if !forceRefresh && ts.database != nil {
		if _, err := ts.database.GetTorrentResults(cacheKey); err == nil {
			log.Debugf("TMDB Service: Movie %s (%d) already cached, skipping", metaInfo.Name, metaInfo.FromYear)
			return
		}
	}

	// Search for torrents with improved search query
	searchQuery := ts.buildImprovedSearchQuery(metaInfo.Name, metaInfo.FromYear)
	log.Debugf("TMDB Service: Searching torrents for: %s (source: %s)", searchQuery, source)

	// Search for torrents using Prowlarr (no tag filtering for TMDB)
	torrents, err := ts.prowlarrClient.SearchMoviesByTags(searchQuery, []int{})
	if err != nil {
		log.Warnf("TMDB Service: Failed to search torrents for %s: %v", searchQuery, err)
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

		record := appmodel.CachedStreamRecord{
			ContentType: "movie",
			ID:          fmt.Sprintf("movie:%s_%d", metaInfo.Name, metaInfo.FromYear),
			MetaInfo:    metaInfo,
			Torrent:     torrent,
			TitleInfo:   titleInfo,
		}
		allRecords = append(allRecords, record)
	}

	// Apply user-defined filtering
	var filteredRecords []appmodel.CachedStreamRecord
	if ts.userData != nil && ts.filteringService != nil {
		// Convert records to FilterRecord interface for FilteringService
		filterRecords := make([]FilterRecord, 0, len(allRecords))
		for _, record := range allRecords {
			filterRecords = append(filterRecords, &tmdbFilterRecord{
				record:      record,
				contentType: "movie",
			})
		}

		// Apply user-defined filtering
		excludeFilter := ts.filteringService.CreateExcludeFilter(ts.userData)
		for _, record := range filterRecords {
			if !excludeFilter(record) {
				if tr, ok := record.(*tmdbFilterRecord); ok {
					filteredRecords = append(filteredRecords, tr.record)
				}
			}
		}

		log.Infof("TMDB Service: Filtered %d → %d torrents for %s using user settings", len(allRecords), len(filteredRecords), metaInfo.Name)
	} else {
		// No user data available, use all records
		filteredRecords = allRecords
		log.Debugf("TMDB Service: No user data available, caching all %d torrents for %s", len(allRecords), metaInfo.Name)
	}

	// Cache the filtered results
	if ts.database != nil && len(filteredRecords) > 0 {
		data, err := json.Marshal(filteredRecords)
		if err != nil {
			log.Errorf("TMDB Service: Failed to marshal torrent records for %s: %v", searchQuery, err)
			return
		}

		err = ts.database.SetTorrentResults(
			cacheKey,
			"", // IMDB ID not available from TMDB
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

// buildImprovedSearchQuery creates a more precise search query including year (IMDB ID removed as it reduces results)
func (ts *TMDBService) buildImprovedSearchQuery(title string, year int) string {
	// Start with the original title
	query := title

	// Add year if available (TMDB always has year)
	if year > 0 {
		query = fmt.Sprintf("%s %d", query, year)
	}

	// Note: IMDB ID removed from query as it reduces results on most indexers
	// Most indexers don't support IMDB ID search or handle it poorly

	return query
}

// tmdbFilterRecord adapter to implement FilterRecord interface for TMDB service
type tmdbFilterRecord struct {
	record      appmodel.CachedStreamRecord
	contentType string
}

func (tfr *tmdbFilterRecord) GetTorrent() *prowlarr.Torrent {
	return tfr.record.Torrent
}

func (tfr *tmdbFilterRecord) GetTitleInfo() *titleparser.MetaInfo {
	return tfr.record.TitleInfo
}

func (tfr *tmdbFilterRecord) GetContentType() string {
	return tfr.contentType
}

func (tfr *tmdbFilterRecord) GetMetaInfoIMDB() uint {
	if tfr.record.MetaInfo != nil {
		return tfr.record.MetaInfo.IMDBID
	}
	return 0
}

func (tfr *tmdbFilterRecord) GetRequestedSeason() int {
	if tfr.record.TitleInfo != nil {
		return tfr.record.TitleInfo.FromSeason
	}
	return 0
}

func (tfr *tmdbFilterRecord) GetRequestedEpisode() int {
	if tfr.record.TitleInfo != nil {
		return tfr.record.TitleInfo.Episode
	}
	return 0
}
