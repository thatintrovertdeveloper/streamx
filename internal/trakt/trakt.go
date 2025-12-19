package trakt

import (
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/go-resty/resty/v2"
	log "gitlab.com/dx616b/streamx/internal/logging"
	"gitlab.com/dx616b/streamx/internal/utils"
)

const (
	traktBaseURL = "https://api.trakt.tv"
	userAgent    = "StreamX/3.2.0"
)

type Trakt struct {
	client *resty.Client
	apiKey string
}

type TraktMovie struct {
	Title string `json:"title"`
	Year  int    `json:"year"`
	IDs   struct {
		Trakt int    `json:"trakt"`
		Slug  string `json:"slug"`
		IMDB  string `json:"imdb"`
		TMDB  int    `json:"tmdb"`
	} `json:"ids"`
	Overview      string   `json:"overview"`
	Released      string   `json:"released"`
	Runtime       int      `json:"runtime"`
	Country       string   `json:"country"`
	Trailer       string   `json:"trailer"`
	Homepage      string   `json:"homepage"`
	Language      string   `json:"language"`
	Genres        []string `json:"genres"`
	Certification string   `json:"certification"`
	Images        *struct {
		Poster interface{} `json:"poster"`
		Fanart interface{} `json:"fanart"`
	} `json:"images"`
}

type TraktShow struct {
	Title string `json:"title"`
	Year  int    `json:"year"`
	IDs   struct {
		Trakt int    `json:"trakt"`
		Slug  string `json:"slug"`
		IMDB  string `json:"imdb"`
		TMDB  int    `json:"tmdb"`
		TVDB  int    `json:"tvdb"`
	} `json:"ids"`
	Overview   string `json:"overview"`
	FirstAired string `json:"first_aired"`
	Airs       *struct {
		Day      string `json:"day"`
		Time     string `json:"time"`
		Timezone string `json:"timezone"`
	} `json:"airs"`
	Runtime       int      `json:"runtime"`
	Certification string   `json:"certification"`
	Network       string   `json:"network"`
	Country       string   `json:"country"`
	Trailer       string   `json:"trailer"`
	Homepage      string   `json:"homepage"`
	Status        string   `json:"status"`
	Language      string   `json:"language"`
	Genres        []string `json:"genres"`
	Images        *struct {
		Poster interface{} `json:"poster"`
		Fanart interface{} `json:"fanart"`
	} `json:"images"`
}

type TraktResponse struct {
	Movie *TraktMovie `json:"movie,omitempty"`
	Show  *TraktShow  `json:"show,omitempty"`
}

type SearchResult struct {
	Type  string      `json:"type"`
	Score float64     `json:"score"`
	Movie *TraktMovie `json:"movie,omitempty"`
	Show  *TraktShow  `json:"show,omitempty"`
}

type TraktShowDetails struct {
	Title string `json:"title"`
	Year  int    `json:"year"`
	IDs   struct {
		Trakt int    `json:"trakt"`
		Slug  string `json:"slug"`
		IMDB  string `json:"imdb"`
		TMDB  int    `json:"tmdb"`
		TVDB  int    `json:"tvdb"`
	} `json:"ids"`
	Overview   string `json:"overview"`
	FirstAired string `json:"first_aired"`
	Airs       *struct {
		Day      string `json:"day"`
		Time     string `json:"time"`
		Timezone string `json:"timezone"`
	} `json:"airs"`
	Runtime       int      `json:"runtime"`
	Certification string   `json:"certification"`
	Network       string   `json:"network"`
	Country       string   `json:"country"`
	Trailer       string   `json:"trailer"`
	Homepage      string   `json:"homepage"`
	Status        string   `json:"status"`
	Language      string   `json:"language"`
	Genres        []string `json:"genres"`
	Images        *struct {
		Poster interface{} `json:"poster"`
		Fanart interface{} `json:"fanart"`
	} `json:"images"`
}

type TraktSeason struct {
	Number   int            `json:"number"`
	Episodes []TraktEpisode `json:"episodes"`
	IDs      struct {
		Trakt  int  `json:"trakt"`
		TVDB   int  `json:"tvdb"`
		TMDB   int  `json:"tmdb"`
		TVRage *int `json:"tvrage"`
	} `json:"ids"`
}

type TraktSeasonInfo struct {
	Number int `json:"number"`
	IDs    struct {
		Trakt  int  `json:"trakt"`
		TVDB   int  `json:"tvdb"`
		TMDB   int  `json:"tmdb"`
		TVRage *int `json:"tvrage"`
	} `json:"ids"`
}

type TraktShowInfo struct {
	Title string `json:"title"`
	Year  int    `json:"year"`
	IDs   struct {
		Trakt  int    `json:"trakt"`
		Slug   string `json:"slug"`
		TVDB   int    `json:"tvdb"`
		IMDB   string `json:"imdb"`
		TMDB   int    `json:"tmdb"`
		TVRage *int   `json:"tvrage"`
	} `json:"ids"`
}

type TraktEpisode struct {
	Season int    `json:"season"`
	Number int    `json:"number"`
	Title  string `json:"title"`
	IDs    struct {
		Trakt int    `json:"trakt"`
		IMDB  string `json:"imdb"`
		TMDB  int    `json:"tmdb"`
		TVDB  int    `json:"tvdb"`
	} `json:"ids"`
	Overview   string `json:"overview"`
	FirstAired string `json:"first_aired"`
	Runtime    int    `json:"runtime"`
}

func New(clientID string) *Trakt {
	log.Infof("trakt.New called: clientID=%s", clientID)
	client := resty.New().
		SetBaseURL(traktBaseURL).
		SetHeader("Content-Type", "application/json").
		SetHeader("trakt-api-version", "2").
		SetHeader("User-Agent", userAgent).
		SetTimeout(60 * time.Second). // Increased timeout for large requests (250 items with extended=full)
		SetRetryCount(2).
		SetRetryWaitTime(1 * time.Second)

	// Set Client ID in the correct header (required for all requests)
	if clientID != "" {
		client.SetHeader("trakt-api-key", clientID)
	}

	return &Trakt{
		client: client,
		apiKey: clientID,
	}
}

// IsConfigured reports whether a Trakt client was created with an API key
func (t *Trakt) IsConfigured() bool {
	return t != nil && t.apiKey != ""
}

// GetTrendingMovies fetches trending movies from Trakt with pagination support
func (t *Trakt) GetTrendingMovies(limit int) ([]*TraktMovie, error) {
	log.Debugf("Trakt: Fetching %d trending movies", limit)

	var allMovies []*TraktMovie
	page := 1
	itemsPerPage := 250 // Trakt API limit per page

	for len(allMovies) < limit {
		remaining := limit - len(allMovies)
		currentLimit := itemsPerPage
		if remaining < itemsPerPage {
			currentLimit = remaining
		}

		// First, try to unmarshal into a generic interface to see the structure
		var rawResponse interface{}
		resp, err := t.client.R().
			SetQueryParam("limit", fmt.Sprintf("%d", currentLimit)).
			SetQueryParam("page", fmt.Sprintf("%d", page)).
			SetQueryParam("extended", "full").
			SetResult(&rawResponse).
			Get("/movies/trending")

		if err != nil {
			log.Errorf("Trakt: Network error fetching trending movies (page %d): %v", page, err)
			break
		}

		if resp.IsError() {
			if resp.StatusCode() == 403 {
				log.Warnf("Trakt: Trending movies require OAuth authentication (403), falling back to popular movies")
				return t.GetPopularMovies(limit)
			}
			log.Errorf("Trakt: HTTP error %d fetching trending movies (page %d): %s", resp.StatusCode(), page, string(resp.Body()))
			break
		}


		// Try to convert to movies array
		var movies []*TraktMovie
		if moviesArray, ok := rawResponse.([]interface{}); ok {
			for _, item := range moviesArray {
				if itemMap, ok := item.(map[string]interface{}); ok {
					// Check if this is a trending response with movie field
					if movieData, ok := itemMap["movie"].(map[string]interface{}); ok {
						movie := &TraktMovie{}
						if title, ok := movieData["title"].(string); ok {
							movie.Title = title
						}
						if year, ok := movieData["year"].(float64); ok {
							movie.Year = int(year)
						}
						// Parse IDs
						if ids, ok := movieData["ids"].(map[string]interface{}); ok {
							if trakt, ok := ids["trakt"].(float64); ok {
								movie.IDs.Trakt = int(trakt)
							}
							if slug, ok := ids["slug"].(string); ok {
								movie.IDs.Slug = slug
							}
							if imdb, ok := ids["imdb"].(string); ok {
								movie.IDs.IMDB = imdb
							}
							if tmdb, ok := ids["tmdb"].(float64); ok {
								movie.IDs.TMDB = int(tmdb)
							}
						}
						// Parse other fields
						if overview, ok := movieData["overview"].(string); ok {
							movie.Overview = overview
						}
						if released, ok := movieData["released"].(string); ok {
							movie.Released = released
						}
						if runtime, ok := movieData["runtime"].(float64); ok {
							movie.Runtime = int(runtime)
						}
						if country, ok := movieData["country"].(string); ok {
							movie.Country = country
						}
						if trailer, ok := movieData["trailer"].(string); ok {
							movie.Trailer = trailer
						}
						if homepage, ok := movieData["homepage"].(string); ok {
							movie.Homepage = homepage
						}
						if language, ok := movieData["language"].(string); ok {
							movie.Language = language
						}
						if certification, ok := movieData["certification"].(string); ok {
							movie.Certification = certification
						}
						// Parse genres array
						if genres, ok := movieData["genres"].([]interface{}); ok {
							for _, genre := range genres {
								if genreStr, ok := genre.(string); ok {
									movie.Genres = append(movie.Genres, genreStr)
								}
							}
						}
						// Parse images
						if images, ok := movieData["images"].(map[string]interface{}); ok {
							movie.Images = &struct {
								Poster interface{} `json:"poster"`
								Fanart interface{} `json:"fanart"`
							}{}
							if poster, ok := images["poster"]; ok {
								movie.Images.Poster = poster
							}
							if fanart, ok := images["fanart"]; ok {
								movie.Images.Fanart = fanart
							}
						}
						movies = append(movies, movie)
					} else {
						// Direct movie object (fallback)
						movie := &TraktMovie{}
						if title, ok := itemMap["title"].(string); ok {
							movie.Title = title
						}
						if year, ok := itemMap["year"].(float64); ok {
							movie.Year = int(year)
						}
						// Parse IDs
						if ids, ok := itemMap["ids"].(map[string]interface{}); ok {
							if trakt, ok := ids["trakt"].(float64); ok {
								movie.IDs.Trakt = int(trakt)
							}
							if slug, ok := ids["slug"].(string); ok {
								movie.IDs.Slug = slug
							}
							if imdb, ok := ids["imdb"].(string); ok {
								movie.IDs.IMDB = imdb
							}
							if tmdb, ok := ids["tmdb"].(float64); ok {
								movie.IDs.TMDB = int(tmdb)
							}
						}
						// Parse other fields
						if overview, ok := itemMap["overview"].(string); ok {
							movie.Overview = overview
						}
						if released, ok := itemMap["released"].(string); ok {
							movie.Released = released
						}
						if runtime, ok := itemMap["runtime"].(float64); ok {
							movie.Runtime = int(runtime)
						}
						if country, ok := itemMap["country"].(string); ok {
							movie.Country = country
						}
						if trailer, ok := itemMap["trailer"].(string); ok {
							movie.Trailer = trailer
						}
						if homepage, ok := itemMap["homepage"].(string); ok {
							movie.Homepage = homepage
						}
						if language, ok := itemMap["language"].(string); ok {
							movie.Language = language
						}
						if certification, ok := itemMap["certification"].(string); ok {
							movie.Certification = certification
						}
						// Parse genres array
						if genres, ok := itemMap["genres"].([]interface{}); ok {
							for _, genre := range genres {
								if genreStr, ok := genre.(string); ok {
									movie.Genres = append(movie.Genres, genreStr)
								}
							}
						}
						// Parse images
						if images, ok := itemMap["images"].(map[string]interface{}); ok {
							movie.Images = &struct {
								Poster interface{} `json:"poster"`
								Fanart interface{} `json:"fanart"`
							}{}
							if poster, ok := images["poster"]; ok {
								movie.Images.Poster = poster
							}
							if fanart, ok := images["fanart"]; ok {
								movie.Images.Fanart = fanart
							}
						}
						movies = append(movies, movie)
					}
				}
			}
		} else {
			log.Errorf("Trakt: Unexpected response format for trending movies, expected array but got %T", rawResponse)
			break
		}

		if len(movies) == 0 {
			break
		}

		allMovies = append(allMovies, movies...)
		page++

		// Rate limiting: small delay between requests
		if len(allMovies) < limit {
			time.Sleep(100 * time.Millisecond)
		}
	}

	log.Debugf("Trakt: Successfully fetched %d trending movies", len(allMovies))
	return allMovies, nil
}

// GetTrendingShows fetches trending TV shows from Trakt with pagination support
func (t *Trakt) GetTrendingShows(limit int) ([]*TraktShow, error) {
	log.Debugf("Trakt: Fetching %d trending shows", limit)

	var allShows []*TraktShow
	page := 1
	itemsPerPage := 250 // Trakt API limit per page

	for len(allShows) < limit {
		remaining := limit - len(allShows)
		currentLimit := itemsPerPage
		if remaining < itemsPerPage {
			currentLimit = remaining
		}

		var response []struct {
			Show *TraktShow `json:"show"`
		}

		resp, err := t.client.R().
			SetQueryParam("limit", fmt.Sprintf("%d", currentLimit)).
			SetQueryParam("page", fmt.Sprintf("%d", page)).
			SetQueryParam("extended", "full").
			SetResult(&response).
			Get("/shows/trending")

		if err != nil {
			log.Errorf("Trakt: Network error fetching trending shows (page %d): %v", page, err)
			break
		}

		if resp.IsError() {
			if resp.StatusCode() == 403 {
				log.Warnf("Trakt: Trending shows require OAuth authentication (403), falling back to popular shows")
				return t.GetPopularShows(limit)
			}
			log.Errorf("Trakt: HTTP error %d fetching trending shows (page %d): %s", resp.StatusCode(), page, string(resp.Body()))
			break
		}

		if len(response) == 0 {
			break
		}

		var shows []*TraktShow
		for _, item := range response {
			if item.Show != nil {
				shows = append(shows, item.Show)
			}
		}

		allShows = append(allShows, shows...)
		page++

		// Rate limiting: small delay between requests
		if len(allShows) < limit {
			time.Sleep(100 * time.Millisecond)
		}
	}

	log.Debugf("Trakt: Successfully fetched %d trending shows", len(allShows))
	return allShows, nil
}

// GetPopularMovies fetches popular movies from Trakt with pagination support
func (t *Trakt) GetPopularMovies(limit int) ([]*TraktMovie, error) {
	log.Debugf("Trakt: Fetching %d popular movies", limit)

	var allMovies []*TraktMovie
	page := 1
	itemsPerPage := 250 // Trakt API limit per page

	for len(allMovies) < limit {
		remaining := limit - len(allMovies)
		currentLimit := itemsPerPage
		if remaining < itemsPerPage {
			currentLimit = remaining
		}

		// First, try to unmarshal into a generic interface to see the structure
		var rawResponse interface{}
		resp, err := t.client.R().
			SetQueryParam("limit", fmt.Sprintf("%d", currentLimit)).
			SetQueryParam("page", fmt.Sprintf("%d", page)).
			SetQueryParam("extended", "full").
			SetResult(&rawResponse).
			Get("/movies/popular")

		if err != nil {
			log.Errorf("Trakt: Network error fetching popular movies (page %d): %v", page, err)
			break
		}

		if resp.IsError() {
			log.Errorf("Trakt: HTTP error %d fetching popular movies (page %d): %s", resp.StatusCode(), page, string(resp.Body()))
			break
		}


		// Try to convert to movies array
		var movies []*TraktMovie
		if moviesArray, ok := rawResponse.([]interface{}); ok {
			for _, item := range moviesArray {
				if itemMap, ok := item.(map[string]interface{}); ok {
					// Check if this is a popular response with movie field (same as trending)
					if movieData, ok := itemMap["movie"].(map[string]interface{}); ok {
						movie := &TraktMovie{}
						if title, ok := movieData["title"].(string); ok {
							movie.Title = title
						}
						if year, ok := movieData["year"].(float64); ok {
							movie.Year = int(year)
						}
						// Parse IDs
						if ids, ok := movieData["ids"].(map[string]interface{}); ok {
							if trakt, ok := ids["trakt"].(float64); ok {
								movie.IDs.Trakt = int(trakt)
							}
							if slug, ok := ids["slug"].(string); ok {
								movie.IDs.Slug = slug
							}
							if imdb, ok := ids["imdb"].(string); ok {
								movie.IDs.IMDB = imdb
							}
							if tmdb, ok := ids["tmdb"].(float64); ok {
								movie.IDs.TMDB = int(tmdb)
							}
						}
						// Parse other fields
						if overview, ok := movieData["overview"].(string); ok {
							movie.Overview = overview
						}
						if released, ok := movieData["released"].(string); ok {
							movie.Released = released
						}
						if runtime, ok := movieData["runtime"].(float64); ok {
							movie.Runtime = int(runtime)
						}
						if country, ok := movieData["country"].(string); ok {
							movie.Country = country
						}
						if trailer, ok := movieData["trailer"].(string); ok {
							movie.Trailer = trailer
						}
						if homepage, ok := movieData["homepage"].(string); ok {
							movie.Homepage = homepage
						}
						if language, ok := movieData["language"].(string); ok {
							movie.Language = language
						}
						if certification, ok := movieData["certification"].(string); ok {
							movie.Certification = certification
						}
						// Parse genres array
						if genres, ok := movieData["genres"].([]interface{}); ok {
							for _, genre := range genres {
								if genreStr, ok := genre.(string); ok {
									movie.Genres = append(movie.Genres, genreStr)
								}
							}
						}
						// Parse images
						if images, ok := movieData["images"].(map[string]interface{}); ok {
							movie.Images = &struct {
								Poster interface{} `json:"poster"`
								Fanart interface{} `json:"fanart"`
							}{}
							if poster, ok := images["poster"]; ok {
								movie.Images.Poster = poster
							}
							if fanart, ok := images["fanart"]; ok {
								movie.Images.Fanart = fanart
							}
						}
						movies = append(movies, movie)
					} else {
						// Direct movie object (fallback)
						movie := &TraktMovie{}
						if title, ok := itemMap["title"].(string); ok {
							movie.Title = title
						}
						if year, ok := itemMap["year"].(float64); ok {
							movie.Year = int(year)
						}
						// Parse IDs
						if ids, ok := itemMap["ids"].(map[string]interface{}); ok {
							if trakt, ok := ids["trakt"].(float64); ok {
								movie.IDs.Trakt = int(trakt)
							}
							if slug, ok := ids["slug"].(string); ok {
								movie.IDs.Slug = slug
							}
							if imdb, ok := ids["imdb"].(string); ok {
								movie.IDs.IMDB = imdb
							}
							if tmdb, ok := ids["tmdb"].(float64); ok {
								movie.IDs.TMDB = int(tmdb)
							}
						}
						// Parse other fields
						if overview, ok := itemMap["overview"].(string); ok {
							movie.Overview = overview
						}
						if released, ok := itemMap["released"].(string); ok {
							movie.Released = released
						}
						if runtime, ok := itemMap["runtime"].(float64); ok {
							movie.Runtime = int(runtime)
						}
						if country, ok := itemMap["country"].(string); ok {
							movie.Country = country
						}
						if trailer, ok := itemMap["trailer"].(string); ok {
							movie.Trailer = trailer
						}
						if homepage, ok := itemMap["homepage"].(string); ok {
							movie.Homepage = homepage
						}
						if language, ok := itemMap["language"].(string); ok {
							movie.Language = language
						}
						if certification, ok := itemMap["certification"].(string); ok {
							movie.Certification = certification
						}
						// Parse genres array
						if genres, ok := itemMap["genres"].([]interface{}); ok {
							for _, genre := range genres {
								if genreStr, ok := genre.(string); ok {
									movie.Genres = append(movie.Genres, genreStr)
								}
							}
						}
						// Parse images
						if images, ok := itemMap["images"].(map[string]interface{}); ok {
							movie.Images = &struct {
								Poster interface{} `json:"poster"`
								Fanart interface{} `json:"fanart"`
							}{}
							if poster, ok := images["poster"]; ok {
								movie.Images.Poster = poster
							}
							if fanart, ok := images["fanart"]; ok {
								movie.Images.Fanart = fanart
							}
						}
						movies = append(movies, movie)
					}
				}
			}
		} else {
			log.Errorf("Trakt: Unexpected response format for popular movies, expected array but got %T", rawResponse)
			break
		}

		if len(movies) == 0 {
			break
		}

		allMovies = append(allMovies, movies...)
		page++

		// Rate limiting: small delay between requests
		if len(allMovies) < limit {
			time.Sleep(100 * time.Millisecond)
		}
	}

	log.Debugf("Trakt: Successfully fetched %d popular movies", len(allMovies))
	return allMovies, nil
}

// GetPopularShows fetches popular TV shows from Trakt with pagination support
func (t *Trakt) GetPopularShows(limit int) ([]*TraktShow, error) {
	log.Debugf("Trakt: Fetching %d popular shows", limit)

	var allShows []*TraktShow
	page := 1
	itemsPerPage := 250 // Trakt API limit per page

	for len(allShows) < limit {
		remaining := limit - len(allShows)
		currentLimit := itemsPerPage
		if remaining < itemsPerPage {
			currentLimit = remaining
		}

		var shows []*TraktShow
		resp, err := t.client.R().
			SetQueryParam("limit", fmt.Sprintf("%d", currentLimit)).
			SetQueryParam("page", fmt.Sprintf("%d", page)).
			SetQueryParam("extended", "full").
			SetResult(&shows).
			Get("/shows/popular")

		if err != nil {
			log.Errorf("Trakt: Network error fetching popular shows (page %d): %v", page, err)
			break
		}

		if resp.IsError() {
			log.Errorf("Trakt: HTTP error %d fetching popular shows (page %d): %s", resp.StatusCode(), page, string(resp.Body()))
			break
		}

		if len(shows) == 0 {
			break
		}

		allShows = append(allShows, shows...)
		page++

		// Rate limiting: small delay between requests
		if len(allShows) < limit {
			time.Sleep(100 * time.Millisecond)
		}
	}

	log.Debugf("Trakt: Successfully fetched %d popular shows", len(allShows))
	return allShows, nil
}

// GetShowDetails fetches detailed information about a specific show including episode counts
func (t *Trakt) GetShowDetails(imdbID string) (*TraktShowDetails, error) {
	if t == nil {
		return nil, fmt.Errorf("trakt client not initialized")
	}

	if imdbID == "" {
		return nil, fmt.Errorf("IMDB ID is required")
	}

	// Remove 'tt' prefix if present
	cleanID := strings.TrimPrefix(imdbID, "tt")

	log.Debugf("Trakt: Fetching show details for IMDB ID: %s", imdbID)

	var showDetails TraktShowDetails
	resp, err := t.client.R().
		SetQueryParam("extended", "full").
		SetResult(&showDetails).
		Get(fmt.Sprintf("/shows/tt%s", cleanID))

	if err != nil {
		log.Errorf("Trakt: Network error fetching show details for %s: %v", imdbID, err)
		return nil, err
	}

	if resp.IsError() {
		log.Errorf("Trakt: HTTP error %d fetching show details for %s: %s", resp.StatusCode(), imdbID, string(resp.Body()))
		return nil, fmt.Errorf("HTTP error %d: %s", resp.StatusCode(), string(resp.Body()))
	}

	log.Debugf("Trakt: Successfully fetched show details for %s", imdbID)
	return &showDetails, nil
}

// GetShowSeasons fetches all seasons for a specific show
// NOTE: This endpoint may not be available in Trakt API - this is experimental
func (t *Trakt) GetShowSeasons(imdbID string) ([]TraktSeason, error) {
	if t == nil {
		return nil, fmt.Errorf("trakt client not initialized")
	}

	if imdbID == "" {
		return nil, fmt.Errorf("IMDB ID is required")
	}

	// Remove 'tt' prefix if present
	cleanID := strings.TrimPrefix(imdbID, "tt")

	log.Debugf("Trakt: Fetching seasons for IMDB ID: %s", imdbID)

	var seasons []TraktSeason
	resp, err := t.client.R().
		SetQueryParam("extended", "episodes").
		SetResult(&seasons).
		Get(fmt.Sprintf("/shows/tt%s/seasons", cleanID))

	if err != nil {
		log.Errorf("Trakt: Network error fetching seasons for %s: %v", imdbID, err)
		return nil, err
	}

	if resp.IsError() {
		log.Errorf("Trakt: HTTP error %d fetching seasons for %s: %s", resp.StatusCode(), imdbID, string(resp.Body()))
		return nil, fmt.Errorf("HTTP error %d: %s", resp.StatusCode(), string(resp.Body()))
	}

	log.Debugf("Trakt: Successfully fetched %d seasons for %s", len(seasons), imdbID)
	return seasons, nil
}

// Search looks up movies/shows matching the provided query.
func (t *Trakt) Search(query string, types []string, limit int, page int, extended string, years, genres, languages, ratings string) ([]SearchResult, error) {
	if t == nil {
		return nil, fmt.Errorf("trakt client not initialized")
	}

	q := strings.TrimSpace(query)
	if q == "" {
		return nil, fmt.Errorf("query is required")
	}

	if len(types) == 0 {
		types = []string{"movie", "show"}
	}

	if limit <= 0 {
		limit = 10
	}
	if limit > 100 {
		limit = 100
	}
	if page <= 0 {
		page = 1
	}
	if extended == "" {
		extended = "full"
	}

	var results []SearchResult
	path := fmt.Sprintf("/search/%s", strings.Join(types, ","))
	req := t.client.R().
		SetQueryParam("query", q).
		SetQueryParam("limit", fmt.Sprintf("%d", limit)).
		SetQueryParam("page", strconv.Itoa(page)).
		SetQueryParam("extended", extended).
		// Add fields parameter to get more comprehensive search results
		SetQueryParam("fields", "title,overview,tagline,aliases").
		SetResult(&results)

	// Add optional filtering parameters
	if years != "" {
		req.SetQueryParam("years", years)
		log.Debugf("Trakt: Added years filter: %s", years)
	}
	if genres != "" {
		req.SetQueryParam("genres", genres)
		log.Debugf("Trakt: Added genres filter: %s", genres)
	}
	if languages != "" {
		req.SetQueryParam("languages", languages)
		log.Debugf("Trakt: Added languages filter: %s", languages)
	}
	if ratings != "" {
		req.SetQueryParam("ratings", ratings)
		log.Debugf("Trakt: Added ratings filter: %s", ratings)
	}

	log.Debugf("Trakt: Making request to %s with query: %s, types: %v, limit: %d, page: %d", path, q, types, limit, page)
	resp, err := req.Get(path)

	if err != nil {
		log.Errorf("Trakt: Network error searching '%s': %v", q, err)
		return nil, err
	}

	if resp.IsError() {
		log.Errorf("Trakt: HTTP %d searching '%s': %s", resp.StatusCode(), q, string(resp.Body()))
		return nil, fmt.Errorf("HTTP error %d: %s", resp.StatusCode(), string(resp.Body()))
	}

	return results, nil
}

// GetAnticipatedMovies fetches anticipated movies from Trakt
func (t *Trakt) GetAnticipatedMovies(limit int) ([]*TraktMovie, error) {
	log.Infof("Trakt: Fetching %d anticipated movies", limit)

	var response []struct {
		Movie *TraktMovie `json:"movie"`
	}

	resp, err := t.client.R().
		SetQueryParam("limit", fmt.Sprintf("%d", limit)).
		SetQueryParam("extended", "full").
		SetResult(&response).
		Get("/movies/anticipated")

	if err != nil {
		log.Errorf("Trakt: Network error fetching anticipated movies: %v", err)
		return nil, err
	}

	if resp.IsError() {
		log.Errorf("Trakt: HTTP error %d fetching anticipated movies: %s", resp.StatusCode(), string(resp.Body()))
		return nil, fmt.Errorf("HTTP error %d: %s", resp.StatusCode(), string(resp.Body()))
	}

	var movies []*TraktMovie
	for _, item := range response {
		if item.Movie != nil {
			movies = append(movies, item.Movie)
		}
	}

	log.Infof("Trakt: Successfully fetched %d anticipated movies", len(movies))
	return movies, nil
}

// GetAnticipatedShows fetches anticipated shows from Trakt
func (t *Trakt) GetAnticipatedShows(limit int) ([]*TraktShow, error) {
	log.Infof("Trakt: Fetching %d anticipated shows", limit)

	var response []struct {
		Show *TraktShow `json:"show"`
	}

	resp, err := t.client.R().
		SetQueryParam("limit", fmt.Sprintf("%d", limit)).
		SetQueryParam("extended", "full").
		SetResult(&response).
		Get("/shows/anticipated")

	if err != nil {
		log.Errorf("Trakt: Network error fetching anticipated shows: %v", err)
		return nil, err
	}

	if resp.IsError() {
		log.Errorf("Trakt: HTTP error %d fetching anticipated shows: %s", resp.StatusCode(), string(resp.Body()))
		return nil, fmt.Errorf("HTTP error %d: %s", resp.StatusCode(), string(resp.Body()))
	}

	var shows []*TraktShow
	for _, item := range response {
		if item.Show != nil {
			shows = append(shows, item.Show)
		}
	}

	log.Infof("Trakt: Successfully fetched %d anticipated shows", len(shows))
	return shows, nil
}

// GetBoxOfficeMovies fetches weekend box office movies from Trakt
func (t *Trakt) GetBoxOfficeMovies() ([]*TraktMovie, error) {
	log.Infof("Trakt: Fetching box office movies")

	var response []struct {
		Movie   *TraktMovie `json:"movie"`
		Revenue int         `json:"revenue"`
	}

	resp, err := t.client.R().
		SetResult(&response).
		Get("/movies/boxoffice")

	if err != nil {
		log.Errorf("Trakt: Network error fetching box office movies: %v", err)
		return nil, err
	}

	if resp.IsError() {
		log.Errorf("Trakt: HTTP error %d fetching box office movies: %s", resp.StatusCode(), string(resp.Body()))
		return nil, fmt.Errorf("HTTP error %d: %s", resp.StatusCode(), string(resp.Body()))
	}

	var movies []*TraktMovie
	for _, item := range response {
		if item.Movie != nil {
			movies = append(movies, item.Movie)
		}
	}

	log.Infof("Trakt: Successfully fetched %d box office movies", len(movies))
	return movies, nil
}

// GetMostWatchedMovies fetches most-watched movies for a given period (daily, weekly, monthly, all)
func (t *Trakt) GetMostWatchedMovies(period string, limit int) ([]*TraktMovie, error) {
	if period == "" {
		period = "weekly"
	}
	log.Infof("Trakt: Fetching %d most watched movies (%s)", limit, period)

	var response []struct {
		Movie *TraktMovie `json:"movie"`
	}

	resp, err := t.client.R().
		SetQueryParam("limit", fmt.Sprintf("%d", limit)).
		SetResult(&response).
		Get(fmt.Sprintf("/movies/watched/%s", period))

	if err != nil {
		log.Errorf("Trakt: Network error fetching most watched movies: %v", err)
		return nil, err
	}

	if resp.IsError() {
		log.Errorf("Trakt: HTTP error %d fetching most watched movies: %s", resp.StatusCode(), string(resp.Body()))
		return nil, fmt.Errorf("HTTP error %d: %s", resp.StatusCode(), string(resp.Body()))
	}

	var movies []*TraktMovie
	for _, item := range response {
		if item.Movie != nil {
			movies = append(movies, item.Movie)
		}
	}

	log.Infof("Trakt: Successfully fetched %d most watched movies", len(movies))
	return movies, nil
}

// GetMostWatchedShows fetches most-watched shows for a given period
func (t *Trakt) GetMostWatchedShows(period string, limit int) ([]*TraktShow, error) {
	if period == "" {
		period = "weekly"
	}
	log.Infof("Trakt: Fetching %d most watched shows (%s)", limit, period)

	var response []struct {
		Show *TraktShow `json:"show"`
	}

	resp, err := t.client.R().
		SetQueryParam("limit", fmt.Sprintf("%d", limit)).
		SetResult(&response).
		Get(fmt.Sprintf("/shows/watched/%s", period))

	if err != nil {
		log.Errorf("Trakt: Network error fetching most watched shows: %v", err)
		return nil, err
	}

	if resp.IsError() {
		log.Errorf("Trakt: HTTP error %d fetching most watched shows: %s", resp.StatusCode(), string(resp.Body()))
		return nil, fmt.Errorf("HTTP error %d: %s", resp.StatusCode(), string(resp.Body()))
	}

	var shows []*TraktShow
	for _, item := range response {
		if item.Show != nil {
			shows = append(shows, item.Show)
		}
	}

	log.Infof("Trakt: Successfully fetched %d most watched shows", len(shows))
	return shows, nil
}

// GetMoviesByGenre fetches movies filtered by genre
func (t *Trakt) GetMoviesByGenre(genre string, limit int) ([]*TraktMovie, error) {
	if !t.IsConfigured() {
		return nil, fmt.Errorf("Trakt client not configured")
	}

	if genre == "" {
		return nil, fmt.Errorf("genre cannot be empty")
	}
	if limit <= 0 {
		limit = 50
	}

	log.Infof("Trakt: Fetching movies by genre '%s' (limit: %d)", genre, limit)

	// Use the same approach as GetPopularMovies to handle the API response structure
	var rawResponse interface{}
	resp, err := t.client.R().
		SetQueryParam("genres", genre).
		SetQueryParam("limit", strconv.Itoa(limit)).
		SetQueryParam("extended", "full").
		SetResult(&rawResponse).
		Get("/movies/popular")

	if err != nil {
		return nil, fmt.Errorf("failed to fetch movies by genre: %v", err)
	}

	if resp.IsError() {
		return nil, fmt.Errorf("HTTP error %d: %s", resp.StatusCode(), string(resp.Body()))
	}

	// Parse the response structure
	var movies []*TraktMovie
	if moviesArray, ok := rawResponse.([]interface{}); ok {
		for _, item := range moviesArray {
			if itemMap, ok := item.(map[string]interface{}); ok {
				// Check if this is a response with movie field
				if movieData, ok := itemMap["movie"].(map[string]interface{}); ok {
					movie := &TraktMovie{}
					if title, ok := movieData["title"].(string); ok {
						movie.Title = title
					}
					if year, ok := movieData["year"].(float64); ok {
						movie.Year = int(year)
					}
					// Parse IDs
					if ids, ok := movieData["ids"].(map[string]interface{}); ok {
						if trakt, ok := ids["trakt"].(float64); ok {
							movie.IDs.Trakt = int(trakt)
						}
						if slug, ok := ids["slug"].(string); ok {
							movie.IDs.Slug = slug
						}
						if imdb, ok := ids["imdb"].(string); ok {
							movie.IDs.IMDB = imdb
						}
						if tmdb, ok := ids["tmdb"].(float64); ok {
							movie.IDs.TMDB = int(tmdb)
						}
					}
					// Parse other fields
					if overview, ok := movieData["overview"].(string); ok {
						movie.Overview = overview
					}
					if released, ok := movieData["released"].(string); ok {
						movie.Released = released
					}
					if runtime, ok := movieData["runtime"].(float64); ok {
						movie.Runtime = int(runtime)
					}
					if country, ok := movieData["country"].(string); ok {
						movie.Country = country
					}
					if language, ok := movieData["language"].(string); ok {
						movie.Language = language
					}
					if genres, ok := movieData["genres"].([]interface{}); ok {
						for _, genre := range genres {
							if genreStr, ok := genre.(string); ok {
								movie.Genres = append(movie.Genres, genreStr)
							}
						}
					}
					movies = append(movies, movie)
				} else {
					// Direct movie object (fallback)
					movie := &TraktMovie{}
					if title, ok := itemMap["title"].(string); ok {
						movie.Title = title
					}
					if year, ok := itemMap["year"].(float64); ok {
						movie.Year = int(year)
					}
					// Parse IDs
					if ids, ok := itemMap["ids"].(map[string]interface{}); ok {
						if trakt, ok := ids["trakt"].(float64); ok {
							movie.IDs.Trakt = int(trakt)
						}
						if slug, ok := ids["slug"].(string); ok {
							movie.IDs.Slug = slug
						}
						if imdb, ok := ids["imdb"].(string); ok {
							movie.IDs.IMDB = imdb
						}
						if tmdb, ok := ids["tmdb"].(float64); ok {
							movie.IDs.TMDB = int(tmdb)
						}
					}
					movies = append(movies, movie)
				}
			}
		}
	}

	log.Infof("Trakt: Retrieved %d movies for genre '%s'", len(movies), genre)
	return movies, nil
}

// GetShowsByGenre fetches shows filtered by genre
func (t *Trakt) GetShowsByGenre(genre string, limit int) ([]*TraktShow, error) {
	if !t.IsConfigured() {
		return nil, fmt.Errorf("Trakt client not configured")
	}

	if genre == "" {
		return nil, fmt.Errorf("genre cannot be empty")
	}
	if limit <= 0 {
		limit = 50
	}

	log.Infof("Trakt: Fetching shows by genre '%s' (limit: %d)", genre, limit)

	// Use the same approach as GetPopularShows to handle the API response structure
	var rawResponse interface{}
	resp, err := t.client.R().
		SetQueryParam("genres", genre).
		SetQueryParam("limit", strconv.Itoa(limit)).
		SetQueryParam("extended", "full").
		SetResult(&rawResponse).
		Get("/shows/popular")

	if err != nil {
		return nil, fmt.Errorf("failed to fetch shows by genre: %v", err)
	}

	if resp.IsError() {
		return nil, fmt.Errorf("HTTP error %d: %s", resp.StatusCode(), string(resp.Body()))
	}

	// Parse the response structure
	var shows []*TraktShow
	if showsArray, ok := rawResponse.([]interface{}); ok {
		for _, item := range showsArray {
			if itemMap, ok := item.(map[string]interface{}); ok {
				// Check if this is a response with show field
				if showData, ok := itemMap["show"].(map[string]interface{}); ok {
					show := &TraktShow{}
					if title, ok := showData["title"].(string); ok {
						show.Title = title
					}
					if year, ok := showData["year"].(float64); ok {
						show.Year = int(year)
					}
					// Parse IDs
					if ids, ok := showData["ids"].(map[string]interface{}); ok {
						if trakt, ok := ids["trakt"].(float64); ok {
							show.IDs.Trakt = int(trakt)
						}
						if slug, ok := ids["slug"].(string); ok {
							show.IDs.Slug = slug
						}
						if imdb, ok := ids["imdb"].(string); ok {
							show.IDs.IMDB = imdb
						}
						if tmdb, ok := ids["tmdb"].(float64); ok {
							show.IDs.TMDB = int(tmdb)
						}
						if tvdb, ok := ids["tvdb"].(float64); ok {
							show.IDs.TVDB = int(tvdb)
						}
					}
					// Parse other fields
					if overview, ok := showData["overview"].(string); ok {
						show.Overview = overview
					}
					if firstAired, ok := showData["first_aired"].(string); ok {
						show.FirstAired = firstAired
					}
					if runtime, ok := showData["runtime"].(float64); ok {
						show.Runtime = int(runtime)
					}
					if country, ok := showData["country"].(string); ok {
						show.Country = country
					}
					if language, ok := showData["language"].(string); ok {
						show.Language = language
					}
					if status, ok := showData["status"].(string); ok {
						show.Status = status
					}
					if network, ok := showData["network"].(string); ok {
						show.Network = network
					}
					if genres, ok := showData["genres"].([]interface{}); ok {
						for _, genre := range genres {
							if genreStr, ok := genre.(string); ok {
								show.Genres = append(show.Genres, genreStr)
							}
						}
					}
					shows = append(shows, show)
				} else {
					// Direct show object (fallback)
					show := &TraktShow{}
					if title, ok := itemMap["title"].(string); ok {
						show.Title = title
					}
					if year, ok := itemMap["year"].(float64); ok {
						show.Year = int(year)
					}
					// Parse IDs
					if ids, ok := itemMap["ids"].(map[string]interface{}); ok {
						if trakt, ok := ids["trakt"].(float64); ok {
							show.IDs.Trakt = int(trakt)
						}
						if slug, ok := ids["slug"].(string); ok {
							show.IDs.Slug = slug
						}
						if imdb, ok := ids["imdb"].(string); ok {
							show.IDs.IMDB = imdb
						}
						if tmdb, ok := ids["tmdb"].(float64); ok {
							show.IDs.TMDB = int(tmdb)
						}
						if tvdb, ok := ids["tvdb"].(float64); ok {
							show.IDs.TVDB = int(tvdb)
						}
					}
					shows = append(shows, show)
				}
			}
		}
	}

	log.Infof("Trakt: Retrieved %d shows for genre '%s'", len(shows), genre)
	return shows, nil
}

// GetTopRatedMovies fetches top rated movies  
// Note: Trakt API v2 doesn't have a "/movies/rated" endpoint, so we use most watched movies as a proxy
func (t *Trakt) GetTopRatedMovies(limit int) ([]*TraktMovie, error) {
	if !t.IsConfigured() {
		return nil, fmt.Errorf("Trakt client not configured")
	}

	if limit <= 0 {
		limit = 50
	}

	log.Infof("Trakt: Fetching top rated movies (using most watched) (limit: %d)", limit)

	// Use most watched movies as there's no "rated" endpoint in Trakt API v2
	// Alternative: use /movies/recommended or /movies/watched/weekly
	var rawResponse interface{}
	resp, err := t.client.R().
		SetQueryParam("limit", strconv.Itoa(limit)).
		SetQueryParam("extended", "full").
		SetResult(&rawResponse).
		Get("/movies/watched/weekly")

	if err != nil {
		return nil, fmt.Errorf("failed to fetch top rated movies: %v", err)
	}

	if resp.IsError() {
		return nil, fmt.Errorf("HTTP error %d: %s", resp.StatusCode(), string(resp.Body()))
	}

	// Parse the response structure
	var movies []*TraktMovie
	if moviesArray, ok := rawResponse.([]interface{}); ok {
		for _, item := range moviesArray {
			if itemMap, ok := item.(map[string]interface{}); ok {
				// Check if this is a response with movie field
				if movieData, ok := itemMap["movie"].(map[string]interface{}); ok {
					movie := &TraktMovie{}
					if title, ok := movieData["title"].(string); ok {
						movie.Title = title
					}
					if year, ok := movieData["year"].(float64); ok {
						movie.Year = int(year)
					}
					// Parse IDs
					if ids, ok := movieData["ids"].(map[string]interface{}); ok {
						if trakt, ok := ids["trakt"].(float64); ok {
							movie.IDs.Trakt = int(trakt)
						}
						if slug, ok := ids["slug"].(string); ok {
							movie.IDs.Slug = slug
						}
						if imdb, ok := ids["imdb"].(string); ok {
							movie.IDs.IMDB = imdb
						}
						if tmdb, ok := ids["tmdb"].(float64); ok {
							movie.IDs.TMDB = int(tmdb)
						}
					}
					// Parse other fields
					if overview, ok := movieData["overview"].(string); ok {
						movie.Overview = overview
					}
					if released, ok := movieData["released"].(string); ok {
						movie.Released = released
					}
					if runtime, ok := movieData["runtime"].(float64); ok {
						movie.Runtime = int(runtime)
					}
					if country, ok := movieData["country"].(string); ok {
						movie.Country = country
					}
					if language, ok := movieData["language"].(string); ok {
						movie.Language = language
					}
					if genres, ok := movieData["genres"].([]interface{}); ok {
						for _, genre := range genres {
							if genreStr, ok := genre.(string); ok {
								movie.Genres = append(movie.Genres, genreStr)
							}
						}
					}
					movies = append(movies, movie)
				} else {
					// Direct movie object (fallback)
					movie := &TraktMovie{}
					if title, ok := itemMap["title"].(string); ok {
						movie.Title = title
					}
					if year, ok := itemMap["year"].(float64); ok {
						movie.Year = int(year)
					}
					// Parse IDs
					if ids, ok := itemMap["ids"].(map[string]interface{}); ok {
						if trakt, ok := ids["trakt"].(float64); ok {
							movie.IDs.Trakt = int(trakt)
						}
						if slug, ok := ids["slug"].(string); ok {
							movie.IDs.Slug = slug
						}
						if imdb, ok := ids["imdb"].(string); ok {
							movie.IDs.IMDB = imdb
						}
						if tmdb, ok := ids["tmdb"].(float64); ok {
							movie.IDs.TMDB = int(tmdb)
						}
					}
					movies = append(movies, movie)
				}
			}
		}
	}

	log.Infof("Trakt: Retrieved %d top rated movies", len(movies))
	return movies, nil
}

// GetTopRatedShows fetches top rated shows
// Note: Trakt API v2 doesn't have a "/shows/rated" endpoint, so we use most watched shows as a proxy
func (t *Trakt) GetTopRatedShows(limit int) ([]*TraktShow, error) {
	if !t.IsConfigured() {
		return nil, fmt.Errorf("Trakt client not configured")
	}

	if limit <= 0 {
		limit = 50
	}

	log.Infof("Trakt: Fetching top rated shows (using most watched) (limit: %d)", limit)

	// Use most watched shows as there's no "rated" endpoint in Trakt API v2
	// Alternative: use /shows/recommended or /shows/watched/weekly
	var rawResponse interface{}
	resp, err := t.client.R().
		SetQueryParam("limit", strconv.Itoa(limit)).
		SetQueryParam("extended", "full").
		SetResult(&rawResponse).
		Get("/shows/watched/weekly")

	if err != nil {
		return nil, fmt.Errorf("failed to fetch top rated shows: %v", err)
	}

	if resp.IsError() {
		return nil, fmt.Errorf("HTTP error %d: %s", resp.StatusCode(), string(resp.Body()))
	}

	// Parse the response structure
	var shows []*TraktShow
	if showsArray, ok := rawResponse.([]interface{}); ok {
		for _, item := range showsArray {
			if itemMap, ok := item.(map[string]interface{}); ok {
				// Check if this is a response with show field
				if showData, ok := itemMap["show"].(map[string]interface{}); ok {
					show := &TraktShow{}
					if title, ok := showData["title"].(string); ok {
						show.Title = title
					}
					if year, ok := showData["year"].(float64); ok {
						show.Year = int(year)
					}
					// Parse IDs
					if ids, ok := showData["ids"].(map[string]interface{}); ok {
						if trakt, ok := ids["trakt"].(float64); ok {
							show.IDs.Trakt = int(trakt)
						}
						if slug, ok := ids["slug"].(string); ok {
							show.IDs.Slug = slug
						}
						if imdb, ok := ids["imdb"].(string); ok {
							show.IDs.IMDB = imdb
						}
						if tmdb, ok := ids["tmdb"].(float64); ok {
							show.IDs.TMDB = int(tmdb)
						}
						if tvdb, ok := ids["tvdb"].(float64); ok {
							show.IDs.TVDB = int(tvdb)
						}
					}
					// Parse other fields
					if overview, ok := showData["overview"].(string); ok {
						show.Overview = overview
					}
					if firstAired, ok := showData["first_aired"].(string); ok {
						show.FirstAired = firstAired
					}
					if runtime, ok := showData["runtime"].(float64); ok {
						show.Runtime = int(runtime)
					}
					if country, ok := showData["country"].(string); ok {
						show.Country = country
					}
					if language, ok := showData["language"].(string); ok {
						show.Language = language
					}
					if status, ok := showData["status"].(string); ok {
						show.Status = status
					}
					if network, ok := showData["network"].(string); ok {
						show.Network = network
					}
					if genres, ok := showData["genres"].([]interface{}); ok {
						for _, genre := range genres {
							if genreStr, ok := genre.(string); ok {
								show.Genres = append(show.Genres, genreStr)
							}
						}
					}
					shows = append(shows, show)
				} else {
					// Direct show object (fallback)
					show := &TraktShow{}
					if title, ok := itemMap["title"].(string); ok {
						show.Title = title
					}
					if year, ok := itemMap["year"].(float64); ok {
						show.Year = int(year)
					}
					// Parse IDs
					if ids, ok := itemMap["ids"].(map[string]interface{}); ok {
						if trakt, ok := ids["trakt"].(float64); ok {
							show.IDs.Trakt = int(trakt)
						}
						if slug, ok := ids["slug"].(string); ok {
							show.IDs.Slug = slug
						}
						if imdb, ok := ids["imdb"].(string); ok {
							show.IDs.IMDB = imdb
						}
						if tmdb, ok := ids["tmdb"].(float64); ok {
							show.IDs.TMDB = int(tmdb)
						}
						if tvdb, ok := ids["tvdb"].(float64); ok {
							show.IDs.TVDB = int(tvdb)
						}
					}
					shows = append(shows, show)
				}
			}
		}
	}

	log.Infof("Trakt: Retrieved %d top rated shows", len(shows))
	return shows, nil
}

// GetPlayedMovies fetches most played movies for a given period (weekly, monthly, yearly, all)
func (t *Trakt) GetPlayedMovies(period string, limit int) ([]*TraktMovie, error) {
	if !t.IsConfigured() {
		return nil, fmt.Errorf("Trakt client not configured")
	}

	if limit <= 0 {
		limit = 50
	}

	log.Infof("Trakt: Fetching most played movies for period %s (limit: %d)", period, limit)

	// Use the same approach as GetPopularMovies to handle the API response structure
	var rawResponse interface{}
	resp, err := t.client.R().
		SetQueryParam("limit", strconv.Itoa(limit)).
		SetQueryParam("extended", "full").
		SetResult(&rawResponse).
		Get(fmt.Sprintf("/movies/played/%s", period))

	if err != nil {
		return nil, fmt.Errorf("failed to fetch played movies: %v", err)
	}

	if resp.IsError() {
		return nil, fmt.Errorf("HTTP error %d: %s", resp.StatusCode(), string(resp.Body()))
	}

	// Parse the response structure
	var movies []*TraktMovie
	if moviesArray, ok := rawResponse.([]interface{}); ok {
		for _, item := range moviesArray {
			if itemMap, ok := item.(map[string]interface{}); ok {
				// Check if this is a response with movie field
				if movieData, ok := itemMap["movie"].(map[string]interface{}); ok {
					movie := &TraktMovie{}
					if title, ok := movieData["title"].(string); ok {
						movie.Title = title
					}
					if year, ok := movieData["year"].(float64); ok {
						movie.Year = int(year)
					}
					// Parse IDs
					if ids, ok := movieData["ids"].(map[string]interface{}); ok {
						if trakt, ok := ids["trakt"].(float64); ok {
							movie.IDs.Trakt = int(trakt)
						}
						if slug, ok := ids["slug"].(string); ok {
							movie.IDs.Slug = slug
						}
						if imdb, ok := ids["imdb"].(string); ok {
							movie.IDs.IMDB = imdb
						}
						if tmdb, ok := ids["tmdb"].(float64); ok {
							movie.IDs.TMDB = int(tmdb)
						}
					}
					// Parse other fields
					if overview, ok := movieData["overview"].(string); ok {
						movie.Overview = overview
					}
					if released, ok := movieData["released"].(string); ok {
						movie.Released = released
					}
					if runtime, ok := movieData["runtime"].(float64); ok {
						movie.Runtime = int(runtime)
					}
					if country, ok := movieData["country"].(string); ok {
						movie.Country = country
					}
					if language, ok := movieData["language"].(string); ok {
						movie.Language = language
					}
					if genres, ok := movieData["genres"].([]interface{}); ok {
						for _, genre := range genres {
							if genreStr, ok := genre.(string); ok {
								movie.Genres = append(movie.Genres, genreStr)
							}
						}
					}
					movies = append(movies, movie)
				} else {
					// Direct movie object (fallback)
					movie := &TraktMovie{}
					if title, ok := itemMap["title"].(string); ok {
						movie.Title = title
					}
					if year, ok := itemMap["year"].(float64); ok {
						movie.Year = int(year)
					}
					// Parse IDs
					if ids, ok := itemMap["ids"].(map[string]interface{}); ok {
						if trakt, ok := ids["trakt"].(float64); ok {
							movie.IDs.Trakt = int(trakt)
						}
						if slug, ok := ids["slug"].(string); ok {
							movie.IDs.Slug = slug
						}
						if imdb, ok := ids["imdb"].(string); ok {
							movie.IDs.IMDB = imdb
						}
						if tmdb, ok := ids["tmdb"].(float64); ok {
							movie.IDs.TMDB = int(tmdb)
						}
					}
					movies = append(movies, movie)
				}
			}
		}
	}

	log.Infof("Trakt: Retrieved %d played movies for period %s", len(movies), period)
	return movies, nil
}

// GetPopularMoviesWithFilters fetches popular movies with additional filters
func (t *Trakt) GetPopularMoviesWithFilters(limit int, genres, years, languages, ratings string) ([]*TraktMovie, error) {
	if !t.IsConfigured() {
		return nil, fmt.Errorf("Trakt client not configured")
	}

	if limit <= 0 {
		limit = 50
	}

	log.Debugf("Trakt: Fetching %d popular movies with filters (genres: %s, years: %s, languages: %s, ratings: %s)",
		limit, genres, years, languages, ratings)

	var allMovies []*TraktMovie
	page := 1
	itemsPerPage := 100 // Trakt API limit per page
	time.Sleep(100 * time.Millisecond) // Rate limiting

	for len(allMovies) < limit {
		remaining := limit - len(allMovies)
		currentLimit := itemsPerPage
		if remaining < itemsPerPage {
			currentLimit = remaining
		}

		// Use the same approach as GetPopularMovies to handle the API response structure
		var rawResponse interface{}
		req := t.client.R().
			SetQueryParam("limit", strconv.Itoa(currentLimit)).
			SetQueryParam("page", strconv.Itoa(page)).
			SetQueryParam("extended", "full").
			SetResult(&rawResponse)

		// Add optional filters
		if genres != "" {
			req = req.SetQueryParam("genres", genres)
		}
		if years != "" {
			req = req.SetQueryParam("years", years)
		}
		if languages != "" {
			req = req.SetQueryParam("languages", languages)
		}
		if ratings != "" {
			req = req.SetQueryParam("ratings", ratings)
		}

		resp, err := req.Get("/movies/popular")

		if err != nil {
			log.Errorf("Trakt: Network error fetching popular movies with filters (page %d): %v", page, err)
			break
		}

		if resp.IsError() {
			log.Errorf("Trakt: HTTP error %d fetching popular movies with filters (page %d): %s", resp.StatusCode(), page, string(resp.Body()))
			break
		}

		// Parse the response similar to GetPopularMovies
		var movies []*TraktMovie
		if moviesArray, ok := rawResponse.([]interface{}); ok {
			for _, item := range moviesArray {
				if itemMap, ok := item.(map[string]interface{}); ok {
					// Check if this is a popular response with movie field (same as trending)
					if movieData, ok := itemMap["movie"].(map[string]interface{}); ok {
						movie := &TraktMovie{}
						if title, ok := movieData["title"].(string); ok {
							movie.Title = title
						}
						if year, ok := movieData["year"].(float64); ok {
							movie.Year = int(year)
						}
						// Parse IDs
						if ids, ok := movieData["ids"].(map[string]interface{}); ok {
							if trakt, ok := ids["trakt"].(float64); ok {
								movie.IDs.Trakt = int(trakt)
							}
							if slug, ok := ids["slug"].(string); ok {
								movie.IDs.Slug = slug
							}
							if imdb, ok := ids["imdb"].(string); ok {
								movie.IDs.IMDB = imdb
							}
							if tmdb, ok := ids["tmdb"].(float64); ok {
								movie.IDs.TMDB = int(tmdb)
							}
						}
						// Parse other fields
						if overview, ok := movieData["overview"].(string); ok {
							movie.Overview = overview
						}
						if released, ok := movieData["released"].(string); ok {
							movie.Released = released
						}
						if runtime, ok := movieData["runtime"].(float64); ok {
							movie.Runtime = int(runtime)
						}
						if country, ok := movieData["country"].(string); ok {
							movie.Country = country
						}
						if trailer, ok := movieData["trailer"].(string); ok {
							movie.Trailer = trailer
						}
						if homepage, ok := movieData["homepage"].(string); ok {
							movie.Homepage = homepage
						}
						if language, ok := movieData["language"].(string); ok {
							movie.Language = language
						}
						if certification, ok := movieData["certification"].(string); ok {
							movie.Certification = certification
						}
						// Parse genres
						if genres, ok := movieData["genres"].([]interface{}); ok {
							for _, genre := range genres {
								if genreStr, ok := genre.(string); ok {
									movie.Genres = append(movie.Genres, genreStr)
								}
							}
						}
						movies = append(movies, movie)
					} else {
						// Direct movie object (from popular endpoint)
						movie := &TraktMovie{}
						if title, ok := itemMap["title"].(string); ok {
							movie.Title = title
						}
						if year, ok := itemMap["year"].(float64); ok {
							movie.Year = int(year)
						}
						// Parse IDs
						if ids, ok := itemMap["ids"].(map[string]interface{}); ok {
							if trakt, ok := ids["trakt"].(float64); ok {
								movie.IDs.Trakt = int(trakt)
							}
							if slug, ok := ids["slug"].(string); ok {
								movie.IDs.Slug = slug
							}
							if imdb, ok := ids["imdb"].(string); ok {
								movie.IDs.IMDB = imdb
							}
							if tmdb, ok := ids["tmdb"].(float64); ok {
								movie.IDs.TMDB = int(tmdb)
							}
						}
						// Parse other fields
						if overview, ok := itemMap["overview"].(string); ok {
							movie.Overview = overview
						}
						if released, ok := itemMap["released"].(string); ok {
							movie.Released = released
						}
						if runtime, ok := itemMap["runtime"].(float64); ok {
							movie.Runtime = int(runtime)
						}
						if country, ok := itemMap["country"].(string); ok {
							movie.Country = country
						}
						if trailer, ok := itemMap["trailer"].(string); ok {
							movie.Trailer = trailer
						}
						if homepage, ok := itemMap["homepage"].(string); ok {
							movie.Homepage = homepage
						}
						if language, ok := itemMap["language"].(string); ok {
							movie.Language = language
						}
						if certification, ok := itemMap["certification"].(string); ok {
							movie.Certification = certification
						}
						// Parse genres
						if genres, ok := itemMap["genres"].([]interface{}); ok {
							for _, genre := range genres {
								if genreStr, ok := genre.(string); ok {
									movie.Genres = append(movie.Genres, genreStr)
								}
							}
						}
						movies = append(movies, movie)
					}
				}
			}
		}

		if len(movies) == 0 {
			break // No more results
		}

		allMovies = append(allMovies, movies...)
		page++

		// Rate limiting: small delay between requests
		if len(allMovies) < limit {
			time.Sleep(100 * time.Millisecond)
		}
	}

	log.Debugf("Trakt: Retrieved %d popular movies with filters", len(allMovies))
	return allMovies[:utils.Min(len(allMovies), limit)], nil
}

// GetPopularShowsWithFilters fetches popular shows with additional filters
func (t *Trakt) GetPopularShowsWithFilters(limit int, genres, years, languages, ratings string) ([]*TraktShow, error) {
	if !t.IsConfigured() {
		return nil, fmt.Errorf("Trakt client not configured")
	}

	if limit <= 0 {
		limit = 50
	}

	log.Debugf("Trakt: Fetching %d popular shows with filters (genres: %s, years: %s, languages: %s, ratings: %s)",
		limit, genres, years, languages, ratings)

	var allShows []*TraktShow
	page := 1
	itemsPerPage := 100 // Trakt API limit per page
	time.Sleep(100 * time.Millisecond) // Rate limiting

	for len(allShows) < limit {
		remaining := limit - len(allShows)
		currentLimit := itemsPerPage
		if remaining < itemsPerPage {
			currentLimit = remaining
		}

		// Use the same approach as GetPopularShows to handle the API response structure
		var rawResponse interface{}
		req := t.client.R().
			SetQueryParam("limit", strconv.Itoa(currentLimit)).
			SetQueryParam("page", strconv.Itoa(page)).
			SetQueryParam("extended", "full").
			SetResult(&rawResponse)

		// Add optional filters
		if genres != "" {
			req = req.SetQueryParam("genres", genres)
		}
		if years != "" {
			req = req.SetQueryParam("years", years)
		}
		if languages != "" {
			req = req.SetQueryParam("languages", languages)
		}
		if ratings != "" {
			req = req.SetQueryParam("ratings", ratings)
		}

		resp, err := req.Get("/shows/popular")

		if err != nil {
			log.Errorf("Trakt: Network error fetching popular shows with filters (page %d): %v", page, err)
			break
		}

		if resp.IsError() {
			log.Errorf("Trakt: HTTP error %d fetching popular shows with filters (page %d): %s", resp.StatusCode(), page, string(resp.Body()))
			break
		}

		// Parse the response similar to GetPopularShows
		var shows []*TraktShow
		if showsArray, ok := rawResponse.([]interface{}); ok {
			for _, item := range showsArray {
				if itemMap, ok := item.(map[string]interface{}); ok {
					// Check if this is a popular response with show field (same as trending)
					if showData, ok := itemMap["show"].(map[string]interface{}); ok {
						show := &TraktShow{}
						if title, ok := showData["title"].(string); ok {
							show.Title = title
						}
						if year, ok := showData["year"].(float64); ok {
							show.Year = int(year)
						}
						// Parse IDs
						if ids, ok := showData["ids"].(map[string]interface{}); ok {
							if trakt, ok := ids["trakt"].(float64); ok {
								show.IDs.Trakt = int(trakt)
							}
							if slug, ok := ids["slug"].(string); ok {
								show.IDs.Slug = slug
							}
							if imdb, ok := ids["imdb"].(string); ok {
								show.IDs.IMDB = imdb
							}
							if tmdb, ok := ids["tmdb"].(float64); ok {
								show.IDs.TMDB = int(tmdb)
							}
							if tvdb, ok := ids["tvdb"].(float64); ok {
								show.IDs.TVDB = int(tvdb)
							}
						}
						// Parse other fields
						if overview, ok := showData["overview"].(string); ok {
							show.Overview = overview
						}
						if firstAired, ok := showData["first_aired"].(string); ok {
							show.FirstAired = firstAired
						}
						if runtime, ok := showData["runtime"].(float64); ok {
							show.Runtime = int(runtime)
						}
						if country, ok := showData["country"].(string); ok {
							show.Country = country
						}
						if network, ok := showData["network"].(string); ok {
							show.Network = network
						}
						if status, ok := showData["status"].(string); ok {
							show.Status = status
						}
						if language, ok := showData["language"].(string); ok {
							show.Language = language
						}
						if certification, ok := showData["certification"].(string); ok {
							show.Certification = certification
						}
						// Parse genres
						if genres, ok := showData["genres"].([]interface{}); ok {
							for _, genre := range genres {
								if genreStr, ok := genre.(string); ok {
									show.Genres = append(show.Genres, genreStr)
								}
							}
						}
						shows = append(shows, show)
					} else {
						// Direct show object (from popular endpoint)
						show := &TraktShow{}
						if title, ok := itemMap["title"].(string); ok {
							show.Title = title
						}
						if year, ok := itemMap["year"].(float64); ok {
							show.Year = int(year)
						}
						// Parse IDs
						if ids, ok := itemMap["ids"].(map[string]interface{}); ok {
							if trakt, ok := ids["trakt"].(float64); ok {
								show.IDs.Trakt = int(trakt)
							}
							if slug, ok := ids["slug"].(string); ok {
								show.IDs.Slug = slug
							}
							if imdb, ok := ids["imdb"].(string); ok {
								show.IDs.IMDB = imdb
							}
							if tmdb, ok := ids["tmdb"].(float64); ok {
								show.IDs.TMDB = int(tmdb)
							}
							if tvdb, ok := ids["tvdb"].(float64); ok {
								show.IDs.TVDB = int(tvdb)
							}
						}
						// Parse other fields
						if overview, ok := itemMap["overview"].(string); ok {
							show.Overview = overview
						}
						if firstAired, ok := itemMap["first_aired"].(string); ok {
							show.FirstAired = firstAired
						}
						if runtime, ok := itemMap["runtime"].(float64); ok {
							show.Runtime = int(runtime)
						}
						if country, ok := itemMap["country"].(string); ok {
							show.Country = country
						}
						if network, ok := itemMap["network"].(string); ok {
							show.Network = network
						}
						if status, ok := itemMap["status"].(string); ok {
							show.Status = status
						}
						if language, ok := itemMap["language"].(string); ok {
							show.Language = language
						}
						if certification, ok := itemMap["certification"].(string); ok {
							show.Certification = certification
						}
						// Parse genres
						if genres, ok := itemMap["genres"].([]interface{}); ok {
							for _, genre := range genres {
								if genreStr, ok := genre.(string); ok {
									show.Genres = append(show.Genres, genreStr)
								}
							}
						}
						shows = append(shows, show)
					}
				}
			}
		}

		if len(shows) == 0 {
			break // No more results
		}

		allShows = append(allShows, shows...)
		page++

		// Rate limiting: small delay between requests
		if len(allShows) < limit {
			time.Sleep(100 * time.Millisecond)
		}
	}

	log.Debugf("Trakt: Retrieved %d popular shows with filters", len(allShows))
	return allShows[:utils.Min(len(allShows), limit)], nil
}
