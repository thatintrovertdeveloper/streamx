package tmdb

import (
	"encoding/json"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/go-resty/resty/v2"
	log "gitlab.com/dx616b/streamx/internal/logging"
)

// TMDB represents the TMDB API client
type TMDB struct {
	client *resty.Client
	apiKey string
	db     DatabaseInterface
}

// DatabaseInterface defines the minimal database interface needed by TMDB client
type DatabaseInterface interface {
	GetMetadata(cacheKey string) ([]byte, error)
	SetMetadata(cacheKey, cacheType string, content []byte) error
}

// TMDBMovie represents a movie from TMDB
type TMDBMovie struct {
	ID               int     `json:"id"`
	Title            string  `json:"title"`
	OriginalTitle    string  `json:"original_title"`
	Overview         string  `json:"overview"`
	ReleaseDate      string  `json:"release_date"`
	PosterPath       string  `json:"poster_path"`
	BackdropPath     string  `json:"backdrop_path"`
	GenreIDs         []int   `json:"genre_ids"`
	Popularity       float64 `json:"popularity"`
	VoteAverage      float64 `json:"vote_average"`
	VoteCount        int     `json:"vote_count"`
	Adult            bool    `json:"adult"`
	OriginalLanguage string  `json:"original_language"`
}

// TMDBTVShow represents a TV show from TMDB
type TMDBTVShow struct {
	ID               int     `json:"id"`
	Name             string  `json:"name"`
	OriginalName     string  `json:"original_name"`
	Overview         string  `json:"overview"`
	FirstAirDate     string  `json:"first_air_date"`
	PosterPath       string  `json:"poster_path"`
	BackdropPath     string  `json:"backdrop_path"`
	GenreIDs         []int   `json:"genre_ids"`
	Popularity       float64 `json:"popularity"`
	VoteAverage      float64 `json:"vote_average"`
	VoteCount        int     `json:"vote_count"`
	Adult            bool    `json:"adult"`
	OriginalLanguage string  `json:"original_language"`
	OriginCountry    []string `json:"origin_country"`
}

// TMDBMovieExternalIDs represents external IDs for a movie
type TMDBMovieExternalIDs struct {
	IMDBID string `json:"imdb_id"`
}

// TMDBTVExternalIDs represents external IDs for a TV show
type TMDBTVExternalIDs struct {
	IMDBID string `json:"imdb_id"`
}

// TMDBResponse represents a paginated response from TMDB for movies
type TMDBResponse struct {
	Page         int         `json:"page"`
	Results      []TMDBMovie `json:"results"`
	TotalPages   int         `json:"total_pages"`
	TotalResults int         `json:"total_results"`
}

// TMDBTVResponse represents a paginated response from TMDB for TV shows
type TMDBTVResponse struct {
	Page         int          `json:"page"`
	Results      []TMDBTVShow `json:"results"`
	TotalPages   int          `json:"total_pages"`
	TotalResults int          `json:"total_results"`
}

// NewTMDB creates a new TMDB client with database caching support
func NewTMDB(apiKey string, db DatabaseInterface) *TMDB {
	log.Infof("tmdb.NewTMDB called: apiKey=%s", apiKey)
	if apiKey == "" {
		return nil
	}

	client := resty.New().
		SetTimeout(30*time.Second).
		SetHeader("Accept", "application/json").
		SetBaseURL("https://api.themoviedb.org/3")

	return &TMDB{
		client: client,
		apiKey: apiKey,
		db:     db,
	}
}

// IsConfigured returns true if the TMDB client is properly configured
func (t *TMDB) IsConfigured() bool {
	return t != nil && t.apiKey != ""
}

// GetPopularMovies fetches popular movies from TMDB
func (t *TMDB) GetPopularMovies(page int) ([]TMDBMovie, error) {
	if !t.IsConfigured() {
		return nil, fmt.Errorf("tmdb client not configured")
	}

	log.Debugf("TMDB: Fetching popular movies (page: %d)", page)

	var response TMDBResponse
	resp, err := t.client.R().
		SetQueryParam("api_key", t.apiKey).
		SetQueryParam("page", strconv.Itoa(page)).
		SetResult(&response).
		Get("/movie/popular")

	if err != nil {
		return nil, fmt.Errorf("failed to fetch popular movies: %v", err)
	}

	if resp.IsError() {
		return nil, fmt.Errorf("HTTP error %d: %s", resp.StatusCode(), string(resp.Body()))
	}

	log.Debugf("TMDB: Retrieved %d popular movies from page %d", len(response.Results), page)
	return response.Results, nil
}

// GetTopRatedMovies fetches top rated movies from TMDB
func (t *TMDB) GetTopRatedMovies(page int) ([]TMDBMovie, error) {
	if !t.IsConfigured() {
		return nil, fmt.Errorf("tmdb client not configured")
	}

	log.Infof("TMDB: Fetching top rated movies (page: %d)", page)

	var response TMDBResponse
	resp, err := t.client.R().
		SetQueryParam("api_key", t.apiKey).
		SetQueryParam("page", strconv.Itoa(page)).
		SetResult(&response).
		Get("/movie/top_rated")

	if err != nil {
		return nil, fmt.Errorf("failed to fetch top rated movies: %v", err)
	}

	if resp.IsError() {
		return nil, fmt.Errorf("HTTP error %d: %s", resp.StatusCode(), string(resp.Body()))
	}

	log.Infof("TMDB: Retrieved %d top rated movies from page %d", len(response.Results), page)
	return response.Results, nil
}

// GetUpcomingMovies fetches upcoming movies from TMDB
func (t *TMDB) GetUpcomingMovies(page int) ([]TMDBMovie, error) {
	if !t.IsConfigured() {
		return nil, fmt.Errorf("tmdb client not configured")
	}

	log.Debugf("TMDB: Fetching upcoming movies (page: %d)", page)

	var response TMDBResponse
	resp, err := t.client.R().
		SetQueryParam("api_key", t.apiKey).
		SetQueryParam("page", strconv.Itoa(page)).
		SetResult(&response).
		Get("/movie/upcoming")

	if err != nil {
		return nil, fmt.Errorf("failed to fetch upcoming movies: %v", err)
	}

	if resp.IsError() {
		return nil, fmt.Errorf("HTTP error %d: %s", resp.StatusCode(), string(resp.Body()))
	}

	log.Debugf("TMDB: Retrieved %d upcoming movies from page %d", len(response.Results), page)
	return response.Results, nil
}

// GetNowPlayingMovies fetches now playing movies from TMDB
func (t *TMDB) GetNowPlayingMovies(page int) ([]TMDBMovie, error) {
	if !t.IsConfigured() {
		return nil, fmt.Errorf("tmdb client not configured")
	}

	log.Infof("TMDB: Fetching now playing movies (page: %d)", page)

	var response TMDBResponse
	resp, err := t.client.R().
		SetQueryParam("api_key", t.apiKey).
		SetQueryParam("page", strconv.Itoa(page)).
		SetResult(&response).
		Get("/movie/now_playing")

	if err != nil {
		return nil, fmt.Errorf("failed to fetch now playing movies: %v", err)
	}

	if resp.IsError() {
		return nil, fmt.Errorf("HTTP error %d: %s", resp.StatusCode(), string(resp.Body()))
	}

	log.Infof("TMDB: Retrieved %d now playing movies from page %d", len(response.Results), page)
	return response.Results, nil
}

// GetTrendingMovies fetches trending movies from TMDB
func (t *TMDB) GetTrendingMovies(page int) ([]TMDBMovie, error) {
	if !t.IsConfigured() {
		return nil, fmt.Errorf("tmdb client not configured")
	}

	log.Debugf("TMDB: Fetching trending movies (page: %d)", page)

	var response TMDBResponse
	resp, err := t.client.R().
		SetQueryParam("api_key", t.apiKey).
		SetQueryParam("page", strconv.Itoa(page)).
		SetResult(&response).
		Get("/trending/movie/day")

	if err != nil {
		return nil, fmt.Errorf("failed to fetch trending movies: %v", err)
	}

	if resp.IsError() {
		return nil, fmt.Errorf("HTTP error %d: %s", resp.StatusCode(), string(resp.Body()))
	}

	log.Debugf("TMDB: Retrieved %d trending movies from page %d", len(response.Results), page)
	return response.Results, nil
}

// GetMoviesByGenre fetches movies by genre from TMDB
func (t *TMDB) GetMoviesByGenre(genreID int, page int) ([]TMDBMovie, error) {
	if !t.IsConfigured() {
		return nil, fmt.Errorf("tmdb client not configured")
	}

	log.Infof("TMDB: Fetching movies by genre %d (page: %d)", genreID, page)

	var response TMDBResponse
	resp, err := t.client.R().
		SetQueryParam("api_key", t.apiKey).
		SetQueryParam("with_genres", strconv.Itoa(genreID)).
		SetQueryParam("page", strconv.Itoa(page)).
		SetResult(&response).
		Get("/discover/movie")

	if err != nil {
		return nil, fmt.Errorf("failed to fetch movies by genre: %v", err)
	}

	if resp.IsError() {
		return nil, fmt.Errorf("HTTP error %d: %s", resp.StatusCode(), string(resp.Body()))
	}

	log.Infof("TMDB: Retrieved %d movies for genre %d from page %d", len(response.Results), genreID, page)
	return response.Results, nil
}

// GetMoviesByYear fetches movies by year from TMDB
func (t *TMDB) GetMoviesByYear(year int, page int) ([]TMDBMovie, error) {
	if !t.IsConfigured() {
		return nil, fmt.Errorf("tmdb client not configured")
	}

	log.Infof("TMDB: Fetching movies by year %d (page: %d)", year, page)

	var response TMDBResponse
	resp, err := t.client.R().
		SetQueryParam("api_key", t.apiKey).
		SetQueryParam("primary_release_year", strconv.Itoa(year)).
		SetQueryParam("page", strconv.Itoa(page)).
		SetResult(&response).
		Get("/discover/movie")

	if err != nil {
		return nil, fmt.Errorf("failed to fetch movies by year: %v", err)
	}

	if resp.IsError() {
		return nil, fmt.Errorf("HTTP error %d: %s", resp.StatusCode(), string(resp.Body()))
	}

	log.Infof("TMDB: Retrieved %d movies for year %d from page %d", len(response.Results), year, page)
	return response.Results, nil
}

// GetSimilarMovies fetches similar movies based on a movie ID
func (t *TMDB) GetSimilarMovies(movieID int, page int) ([]TMDBMovie, error) {
	if !t.IsConfigured() {
		return nil, fmt.Errorf("tmdb client not configured")
	}

	log.Infof("TMDB: Fetching similar movies for movie %d (page: %d)", movieID, page)

	var response TMDBResponse
	resp, err := t.client.R().
		SetQueryParam("api_key", t.apiKey).
		SetQueryParam("page", strconv.Itoa(page)).
		SetResult(&response).
		Get(fmt.Sprintf("/movie/%d/similar", movieID))

	if err != nil {
		return nil, fmt.Errorf("failed to fetch similar movies: %v", err)
	}

	if resp.IsError() {
		return nil, fmt.Errorf("HTTP error %d: %s", resp.StatusCode(), string(resp.Body()))
	}

	log.Infof("TMDB: Retrieved %d similar movies for movie %d from page %d", len(response.Results), movieID, page)
	return response.Results, nil
}

// TV Show Methods

// GetPopularTVShows fetches popular TV shows from TMDB
func (t *TMDB) GetPopularTVShows(page int) ([]TMDBTVShow, error) {
	if !t.IsConfigured() {
		return nil, fmt.Errorf("tmdb client not configured")
	}

	log.Debugf("TMDB: Fetching popular TV shows (page: %d)", page)

	var response TMDBTVResponse
	resp, err := t.client.R().
		SetQueryParam("api_key", t.apiKey).
		SetQueryParam("page", strconv.Itoa(page)).
		SetResult(&response).
		Get("/tv/popular")

	if err != nil {
		return nil, fmt.Errorf("failed to fetch popular TV shows: %v", err)
	}

	if resp.IsError() {
		return nil, fmt.Errorf("HTTP error %d: %s", resp.StatusCode(), string(resp.Body()))
	}

	log.Debugf("TMDB: Retrieved %d popular TV shows from page %d", len(response.Results), page)
	return response.Results, nil
}

// GetTopRatedTVShows fetches top rated TV shows from TMDB
func (t *TMDB) GetTopRatedTVShows(page int) ([]TMDBTVShow, error) {
	if !t.IsConfigured() {
		return nil, fmt.Errorf("tmdb client not configured")
	}

	log.Infof("TMDB: Fetching top rated TV shows (page: %d)", page)

	var response TMDBTVResponse
	resp, err := t.client.R().
		SetQueryParam("api_key", t.apiKey).
		SetQueryParam("page", strconv.Itoa(page)).
		SetResult(&response).
		Get("/tv/top_rated")

	if err != nil {
		return nil, fmt.Errorf("failed to fetch top rated TV shows: %v", err)
	}

	if resp.IsError() {
		return nil, fmt.Errorf("HTTP error %d: %s", resp.StatusCode(), string(resp.Body()))
	}

	log.Infof("TMDB: Retrieved %d top rated TV shows from page %d", len(response.Results), page)
	return response.Results, nil
}

// GetTrendingTVShows fetches trending TV shows from TMDB
func (t *TMDB) GetTrendingTVShows(page int) ([]TMDBTVShow, error) {
	if !t.IsConfigured() {
		return nil, fmt.Errorf("tmdb client not configured")
	}

	log.Debugf("TMDB: Fetching trending TV shows (page: %d)", page)

	var response TMDBTVResponse
	resp, err := t.client.R().
		SetQueryParam("api_key", t.apiKey).
		SetQueryParam("page", strconv.Itoa(page)).
		SetResult(&response).
		Get("/trending/tv/day")

	if err != nil {
		return nil, fmt.Errorf("failed to fetch trending TV shows: %v", err)
	}

	if resp.IsError() {
		return nil, fmt.Errorf("HTTP error %d: %s", resp.StatusCode(), string(resp.Body()))
	}

	log.Debugf("TMDB: Retrieved %d trending TV shows from page %d", len(response.Results), page)
	return response.Results, nil
}

// GetOnTheAirTVShows fetches currently airing TV shows from TMDB
func (t *TMDB) GetOnTheAirTVShows(page int) ([]TMDBTVShow, error) {
	if !t.IsConfigured() {
		return nil, fmt.Errorf("tmdb client not configured")
	}

	log.Debugf("TMDB: Fetching on the air TV shows (page: %d)", page)

	var response TMDBTVResponse
	resp, err := t.client.R().
		SetQueryParam("api_key", t.apiKey).
		SetQueryParam("page", strconv.Itoa(page)).
		SetResult(&response).
		Get("/tv/on_the_air")

	if err != nil {
		return nil, fmt.Errorf("failed to fetch on the air TV shows: %v", err)
	}

	if resp.IsError() {
		return nil, fmt.Errorf("HTTP error %d: %s", resp.StatusCode(), string(resp.Body()))
	}

	log.Debugf("TMDB: Retrieved %d on the air TV shows from page %d", len(response.Results), page)
	return response.Results, nil
}

// GetAiringTodayTVShows fetches TV shows airing today from TMDB
func (t *TMDB) GetAiringTodayTVShows(page int) ([]TMDBTVShow, error) {
	if !t.IsConfigured() {
		return nil, fmt.Errorf("tmdb client not configured")
	}

	log.Infof("TMDB: Fetching airing today TV shows (page: %d)", page)

	var response TMDBTVResponse
	resp, err := t.client.R().
		SetQueryParam("api_key", t.apiKey).
		SetQueryParam("page", strconv.Itoa(page)).
		SetResult(&response).
		Get("/tv/airing_today")

	if err != nil {
		return nil, fmt.Errorf("failed to fetch airing today TV shows: %v", err)
	}

	if resp.IsError() {
		return nil, fmt.Errorf("HTTP error %d: %s", resp.StatusCode(), string(resp.Body()))
	}

	log.Infof("TMDB: Retrieved %d airing today TV shows from page %d", len(response.Results), page)
	return response.Results, nil
}

// GetTVShowsByGenre fetches TV shows by genre from TMDB
func (t *TMDB) GetTVShowsByGenre(genreID int, page int) ([]TMDBTVShow, error) {
	if !t.IsConfigured() {
		return nil, fmt.Errorf("tmdb client not configured")
	}

	log.Infof("TMDB: Fetching TV shows by genre %d (page: %d)", genreID, page)

	var response TMDBTVResponse
	resp, err := t.client.R().
		SetQueryParam("api_key", t.apiKey).
		SetQueryParam("with_genres", strconv.Itoa(genreID)).
		SetQueryParam("page", strconv.Itoa(page)).
		SetResult(&response).
		Get("/discover/tv")

	if err != nil {
		return nil, fmt.Errorf("failed to fetch TV shows by genre: %v", err)
	}

	if resp.IsError() {
		return nil, fmt.Errorf("HTTP error %d: %s", resp.StatusCode(), string(resp.Body()))
	}

	log.Infof("TMDB: Retrieved %d TV shows for genre %d from page %d", len(response.Results), genreID, page)
	return response.Results, nil
}

// GetMovieExternalIDs fetches the external IDs (including IMDB ID) for a movie
// Results are cached in database for 30 days to avoid repeated API calls
func (t *TMDB) GetMovieExternalIDs(movieID int) (*TMDBMovieExternalIDs, error) {
	if !t.IsConfigured() {
		return nil, fmt.Errorf("tmdb client not configured")
	}

	// Check cache first
	cacheKey := fmt.Sprintf("tmdb_external_movie_%d", movieID)
	if t.db != nil {
		if cachedData, err := t.db.GetMetadata(cacheKey); err == nil && len(cachedData) > 0 {
			var response TMDBMovieExternalIDs
			if err := json.Unmarshal(cachedData, &response); err == nil {
				log.Debugf("TMDB: Using cached external IDs for movie %d", movieID)
				return &response, nil
			}
		}
	}

	log.Debugf("TMDB: Fetching external IDs for movie %d from API", movieID)

	var response TMDBMovieExternalIDs
	resp, err := t.client.R().
		SetQueryParam("api_key", t.apiKey).
		SetResult(&response).
		Get(fmt.Sprintf("/movie/%d/external_ids", movieID))

	if err != nil {
		return nil, fmt.Errorf("failed to fetch external IDs for movie %d: %v", movieID, err)
	}

	if resp.IsError() {
		return nil, fmt.Errorf("HTTP error %d: %s", resp.StatusCode(), string(resp.Body()))
	}

	// Cache the response (30 days TTL)
	if t.db != nil {
		if data, err := json.Marshal(response); err == nil {
			t.db.SetMetadata(cacheKey, "tmdb_external", data)
		}
	}

	return &response, nil
}

// GetTVExternalIDs fetches the external IDs (including IMDB ID) for a TV show
// Results are cached in database for 30 days to avoid repeated API calls
func (t *TMDB) GetTVExternalIDs(tvID int) (*TMDBTVExternalIDs, error) {
	if !t.IsConfigured() {
		return nil, fmt.Errorf("tmdb client not configured")
	}

	// Check cache first
	cacheKey := fmt.Sprintf("tmdb_external_tv_%d", tvID)
	if t.db != nil {
		if cachedData, err := t.db.GetMetadata(cacheKey); err == nil && len(cachedData) > 0 {
			var response TMDBTVExternalIDs
			if err := json.Unmarshal(cachedData, &response); err == nil {
				log.Debugf("TMDB: Using cached external IDs for TV show %d", tvID)
				return &response, nil
			}
		}
	}

	log.Debugf("TMDB: Fetching external IDs for TV show %d from API", tvID)

	var response TMDBTVExternalIDs
	resp, err := t.client.R().
		SetQueryParam("api_key", t.apiKey).
		SetResult(&response).
		Get(fmt.Sprintf("/tv/%d/external_ids", tvID))

	if err != nil {
		return nil, fmt.Errorf("failed to fetch external IDs for TV show %d: %v", tvID, err)
	}

	if resp.IsError() {
		return nil, fmt.Errorf("HTTP error %d: %s", resp.StatusCode(), string(resp.Body()))
	}

	// Cache the response (30 days TTL)
	if t.db != nil {
		if data, err := json.Marshal(response); err == nil {
			t.db.SetMetadata(cacheKey, "tmdb_external", data)
		}
	}

	return &response, nil
}

// SearchMovies searches for movies by query
func (t *TMDB) SearchMovies(query string, page int) ([]TMDBMovie, error) {
	if !t.IsConfigured() {
		return nil, fmt.Errorf("tmdb client not configured")
	}

	if page <= 0 {
		page = 1
	}

	log.Infof("TMDB: Searching movies with query '%s' (page: %d)", query, page)

	var response TMDBResponse
	resp, err := t.client.R().
		SetQueryParam("api_key", t.apiKey).
		SetQueryParam("query", query).
		SetQueryParam("page", strconv.Itoa(page)).
		SetResult(&response).
		Get("/search/movie")

	if err != nil {
		return nil, fmt.Errorf("failed to search movies: %v", err)
	}

	if resp.IsError() {
		return nil, fmt.Errorf("HTTP error %d: %s", resp.StatusCode(), string(resp.Body()))
	}

	log.Infof("TMDB: Found %d movies for query '%s'", len(response.Results), query)
	return response.Results, nil
}

// SearchTVShows searches for TV shows by query
func (t *TMDB) SearchTVShows(query string, page int) ([]TMDBTVShow, error) {
	if !t.IsConfigured() {
		return nil, fmt.Errorf("tmdb client not configured")
	}

	if page <= 0 {
		page = 1
	}

	log.Infof("TMDB: Searching TV shows with query '%s' (page: %d)", query, page)

	var response TMDBTVResponse
	resp, err := t.client.R().
		SetQueryParam("api_key", t.apiKey).
		SetQueryParam("query", query).
		SetQueryParam("page", strconv.Itoa(page)).
		SetResult(&response).
		Get("/search/tv")

	if err != nil {
		return nil, fmt.Errorf("failed to search TV shows: %v", err)
	}

	if resp.IsError() {
		return nil, fmt.Errorf("HTTP error %d: %s", resp.StatusCode(), string(resp.Body()))
	}

	log.Infof("TMDB: Found %d TV shows for query '%s'", len(response.Results), query)
	return response.Results, nil
}

// TMDBFindResponse represents the response from TMDB Find API
type TMDBFindResponse struct {
	MovieResults []TMDBMovie `json:"movie_results"`
	TVResults    []TMDBTVShow `json:"tv_results"`
}

// FindMovieByIMDBID finds a movie by IMDB ID using TMDB's Find API
// Returns the TMDB movie ID if found
func (t *TMDB) FindMovieByIMDBID(imdbID string) (int, error) {
	if !t.IsConfigured() {
		return 0, fmt.Errorf("tmdb client not configured")
	}

	// Remove 'tt' prefix if present
	externalID := strings.TrimPrefix(imdbID, "tt")

	// Check cache first
	cacheKey := fmt.Sprintf("tmdb_find_movie_%s", externalID)
	if t.db != nil {
		if cachedData, err := t.db.GetMetadata(cacheKey); err == nil && len(cachedData) > 0 {
			var cachedID int
			if err := json.Unmarshal(cachedData, &cachedID); err == nil && cachedID > 0 {
				log.Debugf("TMDB: Using cached TMDB ID %d for IMDB ID %s", cachedID, imdbID)
				return cachedID, nil
			}
		}
	}

	log.Debugf("TMDB: Finding movie by IMDB ID %s", imdbID)

	var response TMDBFindResponse
	resp, err := t.client.R().
		SetQueryParam("api_key", t.apiKey).
		SetQueryParam("external_source", "imdb_id").
		SetResult(&response).
		Get(fmt.Sprintf("/find/%s", externalID))

	if err != nil {
		return 0, fmt.Errorf("failed to find movie by IMDB ID %s: %v", imdbID, err)
	}

	if resp.IsError() {
		return 0, fmt.Errorf("HTTP error %d: %s", resp.StatusCode(), string(resp.Body()))
	}

	if len(response.MovieResults) == 0 {
		return 0, fmt.Errorf("no movie found for IMDB ID %s", imdbID)
	}

	movieID := response.MovieResults[0].ID
	log.Debugf("TMDB: Found TMDB ID %d for IMDB ID %s", movieID, imdbID)

	// Cache the result
	if t.db != nil {
		if data, err := json.Marshal(movieID); err == nil {
			t.db.SetMetadata(cacheKey, "tmdb_find", data)
		}
	}

	return movieID, nil
}

// GetMovieDetails fetches detailed movie information by TMDB movie ID
func (t *TMDB) GetMovieDetails(movieID int) (*TMDBMovie, error) {
	if !t.IsConfigured() {
		return nil, fmt.Errorf("tmdb client not configured")
	}

	// Check cache first
	cacheKey := fmt.Sprintf("tmdb_movie_details_%d", movieID)
	if t.db != nil {
		if cachedData, err := t.db.GetMetadata(cacheKey); err == nil && len(cachedData) > 0 {
			var movie TMDBMovie
			if err := json.Unmarshal(cachedData, &movie); err == nil && movie.ID > 0 {
				log.Debugf("TMDB: Using cached movie details for TMDB ID %d", movieID)
				return &movie, nil
			}
		}
	}

	log.Debugf("TMDB: Fetching movie details for TMDB ID %d", movieID)

	var movie TMDBMovie
	resp, err := t.client.R().
		SetQueryParam("api_key", t.apiKey).
		SetResult(&movie).
		Get(fmt.Sprintf("/movie/%d", movieID))

	if err != nil {
		return nil, fmt.Errorf("failed to fetch movie details for TMDB ID %d: %v", movieID, err)
	}

	if resp.IsError() {
		return nil, fmt.Errorf("HTTP error %d: %s", resp.StatusCode(), string(resp.Body()))
	}

	// Cache the result
	if t.db != nil {
		if data, err := json.Marshal(movie); err == nil {
			t.db.SetMetadata(cacheKey, "tmdb_movie", data)
		}
	}

	return &movie, nil
}
