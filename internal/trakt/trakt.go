package trakt

import (
	"fmt"
	"time"

	"github.com/go-resty/resty/v2"
	log "gitlab.com/dx616b/streamx/internal/logging"
)

const (
	traktBaseURL = "https://api.trakt.tv"
	userAgent    = "StreamX/2.2.3"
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
}

type TraktResponse struct {
	Movie *TraktMovie `json:"movie,omitempty"`
	Show  *TraktShow  `json:"show,omitempty"`
}

func New(clientID string) *Trakt {
	client := resty.New().
		SetBaseURL(traktBaseURL).
		SetHeader("Content-Type", "application/json").
		SetHeader("trakt-api-version", "2").
		SetHeader("User-Agent", userAgent).
		SetTimeout(10 * time.Second).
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

// GetTrendingMovies fetches trending movies from Trakt
func (t *Trakt) GetTrendingMovies(limit int) ([]*TraktMovie, error) {
	log.Infof("Trakt: Fetching %d trending movies", limit)

	var response []struct {
		Movie *TraktMovie `json:"movie"`
	}

	resp, err := t.client.R().
		SetQueryParam("limit", fmt.Sprintf("%d", limit)).
		SetResult(&response).
		Get("/movies/trending")

	if err != nil {
		log.Errorf("Trakt: Network error fetching trending movies: %v", err)
		return nil, err
	}

	if resp.IsError() {
		if resp.StatusCode() == 403 {
			log.Warnf("Trakt: Trending movies require OAuth authentication (403), falling back to popular movies")
			return t.GetPopularMovies(limit)
		}
		log.Errorf("Trakt: HTTP error %d fetching trending movies: %s", resp.StatusCode(), string(resp.Body()))
		return nil, fmt.Errorf("HTTP error %d: %s", resp.StatusCode(), string(resp.Body()))
	}

	var movies []*TraktMovie
	for _, item := range response {
		if item.Movie != nil {
			movies = append(movies, item.Movie)
		}
	}

	log.Infof("Trakt: Successfully fetched %d trending movies", len(movies))
	return movies, nil
}

// GetTrendingShows fetches trending TV shows from Trakt
func (t *Trakt) GetTrendingShows(limit int) ([]*TraktShow, error) {
	log.Infof("Trakt: Fetching %d trending shows", limit)

	var response []struct {
		Show *TraktShow `json:"show"`
	}

	resp, err := t.client.R().
		SetQueryParam("limit", fmt.Sprintf("%d", limit)).
		SetResult(&response).
		Get("/shows/trending")

	if err != nil {
		log.Errorf("Trakt: Network error fetching trending shows: %v", err)
		return nil, err
	}

	if resp.IsError() {
		if resp.StatusCode() == 403 {
			log.Warnf("Trakt: Trending shows require OAuth authentication (403), falling back to popular shows")
			return t.GetPopularShows(limit)
		}
		log.Errorf("Trakt: HTTP error %d fetching trending shows: %s", resp.StatusCode(), string(resp.Body()))
		return nil, fmt.Errorf("HTTP error %d: %s", resp.StatusCode(), string(resp.Body()))
	}

	var shows []*TraktShow
	for _, item := range response {
		if item.Show != nil {
			shows = append(shows, item.Show)
		}
	}

	log.Infof("Trakt: Successfully fetched %d trending shows", len(shows))
	return shows, nil
}

// GetPopularMovies fetches popular movies from Trakt
func (t *Trakt) GetPopularMovies(limit int) ([]*TraktMovie, error) {
	log.Infof("Trakt: Fetching %d popular movies", limit)

	var movies []*TraktMovie

	resp, err := t.client.R().
		SetQueryParam("limit", fmt.Sprintf("%d", limit)).
		SetResult(&movies).
		Get("/movies/popular")

	if err != nil {
		log.Errorf("Trakt: Network error fetching popular movies: %v", err)
		return nil, err
	}

	if resp.IsError() {
		log.Errorf("Trakt: HTTP error %d fetching popular movies: %s", resp.StatusCode(), string(resp.Body()))
		return nil, fmt.Errorf("HTTP error %d: %s", resp.StatusCode(), string(resp.Body()))
	}

	log.Infof("Trakt: Successfully fetched %d popular movies", len(movies))
	return movies, nil
}

// GetPopularShows fetches popular TV shows from Trakt
func (t *Trakt) GetPopularShows(limit int) ([]*TraktShow, error) {
	log.Infof("Trakt: Fetching %d popular shows", limit)

	var shows []*TraktShow

	resp, err := t.client.R().
		SetQueryParam("limit", fmt.Sprintf("%d", limit)).
		SetResult(&shows).
		Get("/shows/popular")

	if err != nil {
		log.Errorf("Trakt: Network error fetching popular shows: %v", err)
		return nil, err
	}

	if resp.IsError() {
		log.Errorf("Trakt: HTTP error %d fetching popular shows: %s", resp.StatusCode(), string(resp.Body()))
		return nil, fmt.Errorf("HTTP error %d: %s", resp.StatusCode(), string(resp.Body()))
	}

	log.Infof("Trakt: Successfully fetched %d popular shows", len(shows))
	return shows, nil
}
