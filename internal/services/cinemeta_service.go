package services

import (
	"fmt"

	"gitlab.com/dx616b/streamx/internal/cinemeta"
	"gitlab.com/dx616b/streamx/internal/database"
	log "gitlab.com/dx616b/streamx/internal/logging"
	appmodel "gitlab.com/dx616b/streamx/internal/model"
	"gitlab.com/dx616b/streamx/internal/prowlarr"
	"gitlab.com/dx616b/streamx/internal/trakt"
)

// CinemetaService handles Cinemeta catalog precaching
type CinemetaService struct {
	cinemetaClient *cinemeta.CineMeta
	database       *database.Database
	prowlarrClient *prowlarr.Prowlarr
	traktService   *TraktService // Reuse TraktService precache methods (which uses user settings)
}

// NewCinemetaService creates a new Cinemeta service instance
func NewCinemetaService(cinemetaClient *cinemeta.CineMeta, database *database.Database, prowlarrClient *prowlarr.Prowlarr, traktService *TraktService) *CinemetaService {
	return &CinemetaService{
		cinemetaClient: cinemetaClient,
		database:       database,
		prowlarrClient: prowlarrClient,
		traktService:   traktService,
	}
}

// IsAvailable returns true if Cinemeta service is properly initialized
func (cs *CinemetaService) IsAvailable() bool {
	return cs.cinemetaClient != nil && cs.database != nil && cs.prowlarrClient != nil && cs.traktService != nil
}

// StartNightlyPreCaching is deprecated - Cinemeta precaching is now handled by TraktService.RunNightlyPreCaching
// This method is kept for backward compatibility but does nothing
func (cs *CinemetaService) StartNightlyPreCaching() {
	log.Info("Cinemeta Service: StartNightlyPreCaching is deprecated - precaching is now handled by TraktService.RunNightlyPreCaching")
}

// CollectMovies collects all movie titles from Cinemeta sources without precaching
func (cs *CinemetaService) CollectMovies(collection *PrecacheCollection) {
	// For collection, we only need cinemetaClient (traktService is only needed for precaching)
	if cs.cinemetaClient == nil {
		log.Warn("Cinemeta Service: Skipping CollectMovies - cinemetaClient not available")
		return
	}
	log.Info("Cinemeta Service: Collecting movies...")

	// Collect popular movies
	if movies, err := cs.cinemetaClient.GetCatalogMovies("popular", 200); err == nil {
		for _, movie := range movies {
			if movie.IMDBID == 0 {
				continue
			}
			traktMovie := &trakt.TraktMovie{
				Title: movie.Name,
				Year:  movie.FromYear,
				IDs: struct {
					Trakt int    `json:"trakt"`
					Slug  string `json:"slug"`
					IMDB  string `json:"imdb"`
					TMDB  int    `json:"tmdb"`
				}{
					IMDB: fmt.Sprintf("tt%d", movie.IMDBID),
				},
			}
			collection.AddMovie(traktMovie)
		}
	}

	// Collect top movies
	if movies, err := cs.cinemetaClient.GetCatalogMovies("top", 200); err == nil {
		for _, movie := range movies {
			if movie.IMDBID == 0 {
				continue
			}
			traktMovie := &trakt.TraktMovie{
				Title: movie.Name,
				Year:  movie.FromYear,
				IDs: struct {
					Trakt int    `json:"trakt"`
					Slug  string `json:"slug"`
					IMDB  string `json:"imdb"`
					TMDB  int    `json:"tmdb"`
				}{
					IMDB: fmt.Sprintf("tt%d", movie.IMDBID),
				},
			}
			collection.AddMovie(traktMovie)
		}
	}

	// Collect trending movies
	if movies, err := cs.cinemetaClient.GetCatalogMovies("trending", 200); err == nil {
		for _, movie := range movies {
			if movie.IMDBID == 0 {
				continue
			}
			traktMovie := &trakt.TraktMovie{
				Title: movie.Name,
				Year:  movie.FromYear,
				IDs: struct {
					Trakt int    `json:"trakt"`
					Slug  string `json:"slug"`
					IMDB  string `json:"imdb"`
					TMDB  int    `json:"tmdb"`
				}{
					IMDB: fmt.Sprintf("tt%d", movie.IMDBID),
				},
			}
			collection.AddMovie(traktMovie)
		}
	}

	// Collect IMDb top movies
	if movies, err := cs.cinemetaClient.GetCatalogMovies("imdb_top", 250); err == nil {
		for _, movie := range movies {
			if movie.IMDBID == 0 {
				continue
			}
			traktMovie := &trakt.TraktMovie{
				Title: movie.Name,
				Year:  movie.FromYear,
				IDs: struct {
					Trakt int    `json:"trakt"`
					Slug  string `json:"slug"`
					IMDB  string `json:"imdb"`
					TMDB  int    `json:"tmdb"`
				}{
					IMDB: fmt.Sprintf("tt%d", movie.IMDBID),
				},
			}
			collection.AddMovie(traktMovie)
		}
	}
}

// CollectShows collects all show titles from Cinemeta sources without precaching
func (cs *CinemetaService) CollectShows(collection *PrecacheCollection) {
	// For collection, we only need cinemetaClient (traktService is only needed for precaching)
	if cs.cinemetaClient == nil {
		log.Warn("Cinemeta Service: Skipping CollectShows - cinemetaClient not available")
		return
	}
	log.Info("Cinemeta Service: Collecting shows...")

	// Collect popular series
	if series, err := cs.cinemetaClient.GetCatalogSeries("popular", 200); err == nil {
		for _, show := range series {
			if show.IMDBID == 0 {
				continue
			}
			traktShow := &trakt.TraktShow{
				Title: show.Name,
				Year:  show.FromYear,
				IDs: struct {
					Trakt int    `json:"trakt"`
					Slug  string `json:"slug"`
					IMDB  string `json:"imdb"`
					TMDB  int    `json:"tmdb"`
					TVDB  int    `json:"tvdb"`
				}{
					IMDB: fmt.Sprintf("tt%d", show.IMDBID),
				},
			}
			collection.AddShow(traktShow)
		}
	}

	// Collect top series
	if series, err := cs.cinemetaClient.GetCatalogSeries("top", 200); err == nil {
		for _, show := range series {
			if show.IMDBID == 0 {
				continue
			}
			traktShow := &trakt.TraktShow{
				Title: show.Name,
				Year:  show.FromYear,
				IDs: struct {
					Trakt int    `json:"trakt"`
					Slug  string `json:"slug"`
					IMDB  string `json:"imdb"`
					TMDB  int    `json:"tmdb"`
					TVDB  int    `json:"tvdb"`
				}{
					IMDB: fmt.Sprintf("tt%d", show.IMDBID),
				},
			}
			collection.AddShow(traktShow)
		}
	}

	// Collect trending series
	if series, err := cs.cinemetaClient.GetCatalogSeries("trending", 200); err == nil {
		for _, show := range series {
			if show.IMDBID == 0 {
				continue
			}
			traktShow := &trakt.TraktShow{
				Title: show.Name,
				Year:  show.FromYear,
				IDs: struct {
					Trakt int    `json:"trakt"`
					Slug  string `json:"slug"`
					IMDB  string `json:"imdb"`
					TMDB  int    `json:"tmdb"`
					TVDB  int    `json:"tvdb"`
				}{
					IMDB: fmt.Sprintf("tt%d", show.IMDBID),
				},
			}
			collection.AddShow(traktShow)
		}
	}

	// Collect IMDb top series
	if series, err := cs.cinemetaClient.GetCatalogSeries("imdb_top", 250); err == nil {
		for _, show := range series {
			if show.IMDBID == 0 {
				continue
			}
			traktShow := &trakt.TraktShow{
				Title: show.Name,
				Year:  show.FromYear,
				IDs: struct {
					Trakt int    `json:"trakt"`
					Slug  string `json:"slug"`
					IMDB  string `json:"imdb"`
					TMDB  int    `json:"tmdb"`
					TVDB  int    `json:"tvdb"`
				}{
					IMDB: fmt.Sprintf("tt%d", show.IMDBID),
				},
			}
			collection.AddShow(traktShow)
		}
	}
}

// PreCacheCinemetaMovies pre-caches movies from Cinemeta catalogs
func (cs *CinemetaService) PreCacheCinemetaMovies() {
	cs.preCacheCinemetaMoviesWithForce(false)
}

// PreCacheCinemetaMoviesForce pre-caches Cinemeta movies with force refresh
func (cs *CinemetaService) PreCacheCinemetaMoviesForce() {
	cs.preCacheCinemetaMoviesWithForce(true)
}

// preCacheCinemetaMoviesWithForce pre-caches movies from Cinemeta catalogs with optional force refresh
func (cs *CinemetaService) preCacheCinemetaMoviesWithForce(forceRefresh bool) {
	log.Debugf("Cinemeta Service: Pre-caching Cinemeta movies%s", map[bool]string{true: " (force refresh)", false: ""}[forceRefresh])

	if !cs.IsAvailable() {
		log.Warn("Cinemeta Service: Skipping Cinemeta movies - service not available")
		return
	}

	log.Info("Cinemeta Service: Cinemeta movies pre-caching starting...")

	// Pre-cache popular movies (200 movies)
	movies, err := cs.cinemetaClient.GetCatalogMovies("popular", 200)
	if err != nil {
		log.Errorf("Cinemeta Service: Failed to get Cinemeta popular movies: %v", err)
	} else {
		cs.preCacheMoviesFromList(movies, "Cinemeta popular movies", forceRefresh)
	}

	// Pre-cache top movies (200 movies)
	movies, err = cs.cinemetaClient.GetCatalogMovies("top", 200)
	if err != nil {
		log.Errorf("Cinemeta Service: Failed to get Cinemeta top movies: %v", err)
	} else {
		cs.preCacheMoviesFromList(movies, "Cinemeta top movies", forceRefresh)
	}

	// Pre-cache trending movies (200 movies)
	movies, err = cs.cinemetaClient.GetCatalogMovies("trending", 200)
	if err != nil {
		log.Debugf("Cinemeta Service: Trending movies catalog not available (this is normal if endpoint doesn't exist): %v", err)
	} else {
		cs.preCacheMoviesFromList(movies, "Cinemeta trending movies", forceRefresh)
	}

	// Pre-cache IMDb top movies (250 movies - IMDb Top 250)
	movies, err = cs.cinemetaClient.GetCatalogMovies("imdb_top", 250)
	if err != nil {
		log.Errorf("Cinemeta Service: Failed to get Cinemeta IMDb top movies: %v", err)
	} else {
		cs.preCacheMoviesFromList(movies, "Cinemeta IMDb top movies", forceRefresh)
	}

	log.Info("Cinemeta Service: Cinemeta movies pre-caching completed")
}

// PreCacheCinemetaSeries pre-caches TV series from Cinemeta catalogs
func (cs *CinemetaService) PreCacheCinemetaSeries() {
	cs.preCacheCinemetaSeriesWithForce(false)
}

// PreCacheCinemetaSeriesForce pre-caches Cinemeta TV series with force refresh
func (cs *CinemetaService) PreCacheCinemetaSeriesForce() {
	cs.preCacheCinemetaSeriesWithForce(true)
}

// preCacheCinemetaSeriesWithForce pre-caches TV series from Cinemeta catalogs with optional force refresh
func (cs *CinemetaService) preCacheCinemetaSeriesWithForce(forceRefresh bool) {
	log.Debugf("Cinemeta Service: Pre-caching Cinemeta TV series%s", map[bool]string{true: " (force refresh)", false: ""}[forceRefresh])

	if !cs.IsAvailable() {
		log.Warn("Cinemeta Service: Skipping Cinemeta TV series - service not available")
		return
	}

	log.Info("Cinemeta Service: Cinemeta TV series pre-caching starting...")

	// Pre-cache popular series (200 series)
	series, err := cs.cinemetaClient.GetCatalogSeries("popular", 200)
	if err != nil {
		log.Errorf("Cinemeta Service: Failed to get Cinemeta popular series: %v", err)
	} else {
		cs.preCacheSeriesFromList(series, "Cinemeta popular series", forceRefresh)
	}

	// Pre-cache top series (200 series)
	series, err = cs.cinemetaClient.GetCatalogSeries("top", 200)
	if err != nil {
		log.Errorf("Cinemeta Service: Failed to get Cinemeta top series: %v", err)
	} else {
		cs.preCacheSeriesFromList(series, "Cinemeta top series", forceRefresh)
	}

	// Pre-cache trending series (200 series)
	series, err = cs.cinemetaClient.GetCatalogSeries("trending", 200)
	if err != nil {
		log.Debugf("Cinemeta Service: Trending series catalog not available (this is normal if endpoint doesn't exist): %v", err)
	} else {
		cs.preCacheSeriesFromList(series, "Cinemeta trending series", forceRefresh)
	}

	// Pre-cache IMDb top series (250 series - IMDb Top 250)
	series, err = cs.cinemetaClient.GetCatalogSeries("imdb_top", 250)
	if err != nil {
		log.Errorf("Cinemeta Service: Failed to get Cinemeta IMDb top series: %v", err)
	} else {
		cs.preCacheSeriesFromList(series, "Cinemeta IMDb top series", forceRefresh)
	}

	log.Info("Cinemeta Service: Cinemeta TV series pre-caching completed")
}

// preCacheMoviesFromList pre-caches movies from a list of MetaInfo
func (cs *CinemetaService) preCacheMoviesFromList(movies []*appmodel.MetaInfo, label string, forceRefresh bool) {
	if len(movies) == 0 {
		return
	}

	log.Infof("Cinemeta Service: Pre-caching %d movies from %s", len(movies), label)

	// Convert MetaInfo to TraktMovie format for compatibility with TraktService
	var traktMovies []*trakt.TraktMovie
	for _, movie := range movies {
		if movie.IMDBID == 0 {
			log.Warnf("Cinemeta Service: Skipping movie without IMDB ID: %s", movie.Name)
			continue
		}

		traktMovie := &trakt.TraktMovie{
			Title: movie.Name,
			Year:  movie.FromYear,
			IDs: struct {
				Trakt int    `json:"trakt"`
				Slug  string `json:"slug"`
				IMDB  string `json:"imdb"`
				TMDB  int    `json:"tmdb"`
			}{
				IMDB: fmt.Sprintf("tt%d", movie.IMDBID),
			},
		}
		traktMovies = append(traktMovies, traktMovie)
	}

	// Use TraktService's precache method which handles all the logic
	cs.traktService.preCacheMoviesFromListWithForce(traktMovies, label, forceRefresh)
}

// preCacheSeriesFromList pre-caches series from a list of MetaInfo
func (cs *CinemetaService) preCacheSeriesFromList(series []*appmodel.MetaInfo, label string, forceRefresh bool) {
	if len(series) == 0 {
		return
	}

	log.Infof("Cinemeta Service: Pre-caching %d series from %s", len(series), label)

	// Convert MetaInfo to TraktShow format for compatibility with TraktService
	var traktShows []*trakt.TraktShow
	for _, show := range series {
		if show.IMDBID == 0 {
			log.Warnf("Cinemeta Service: Skipping series without IMDB ID: %s", show.Name)
			continue
		}

		traktShow := &trakt.TraktShow{
			Title: show.Name,
			Year:  show.FromYear,
			IDs: struct {
				Trakt int    `json:"trakt"`
				Slug  string `json:"slug"`
				IMDB  string `json:"imdb"`
				TMDB  int    `json:"tmdb"`
				TVDB  int    `json:"tvdb"`
			}{
				IMDB: fmt.Sprintf("tt%d", show.IMDBID),
			},
		}
		traktShows = append(traktShows, traktShow)
	}

	// Use TraktService's precache method which handles all the logic
	cs.traktService.preCacheShowsFromListWithForce(traktShows, "cinemeta", label, forceRefresh)
}
