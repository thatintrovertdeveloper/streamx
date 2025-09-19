package trakt

import (
	"encoding/json"
	"fmt"
	"net/http"
	"time"
)

// Client represents a Trakt API client
type Client struct {
	baseURL string
	apiKey  string
	client  *http.Client
}

// Movie represents a Trakt movie
type Movie struct {
	Title string `json:"title"`
	Year  int    `json:"year"`
	IDs   struct {
		Trakt int    `json:"trakt"`
		Slug  string `json:"slug"`
		IMDB  string `json:"imdb"`
		TMDB  int    `json:"tmdb"`
	} `json:"ids"`
}

// TrendingMovie represents a trending movie response
type TrendingMovie struct {
	Watchers int   `json:"watchers"`
	Movie    Movie `json:"movie"`
}

// PopularMovie represents a popular movie response  
type PopularMovie struct {
	Movie Movie `json:"movie"`
}

// Show represents a Trakt TV show
type Show struct {
	Title string `json:"title"`
	Year  int    `json:"year"`
	IDs   struct {
		Trakt int    `json:"trakt"`
		Slug  string `json:"slug"`
		IMDB  string `json:"imdb"`
		TMDB  int    `json:"tmdb"`
	} `json:"ids"`
}

// TrendingShow represents a trending show response
type TrendingShow struct {
	Watchers int  `json:"watchers"`
	Show     Show `json:"show"`
}

// New creates a new Trakt client
func New(apiKey string) *Client {
	return &Client{
		baseURL: "https://api.trakt.tv",
		apiKey:  apiKey,
		client: &http.Client{
			Timeout: 30 * time.Second,
		},
	}
}

// GetTrendingMovies returns trending movies from Trakt
func (c *Client) GetTrendingMovies(limit int) ([]*Movie, error) {
	if limit <= 0 || limit > 100 {
		limit = 50 // Default limit
	}
	
	url := fmt.Sprintf("%s/movies/trending?limit=%d", c.baseURL, limit)
	req, err := http.NewRequest("GET", url, nil)
	if err != nil {
		return nil, err
	}
	
	// Trakt API v2 headers (no authentication required for public endpoints)
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("trakt-api-version", "2")
	req.Header.Set("trakt-api-key", c.apiKey)
	
	resp, err := c.client.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("trakt API error: %d", resp.StatusCode)
	}
	
	var trending []*TrendingMovie
	if err := json.NewDecoder(resp.Body).Decode(&trending); err != nil {
		return nil, err
	}
	
	movies := make([]*Movie, len(trending))
	for i, t := range trending {
		movies[i] = &t.Movie
	}
	
	return movies, nil
}

// GetPopularMovies returns popular movies from Trakt
func (c *Client) GetPopularMovies(limit int) ([]*Movie, error) {
	if limit <= 0 || limit > 100 {
		limit = 50 // Default limit
	}
	
	url := fmt.Sprintf("%s/movies/popular?limit=%d", c.baseURL, limit)
	req, err := http.NewRequest("GET", url, nil)
	if err != nil {
		return nil, err
	}
	
	// Trakt API v2 headers (no authentication required for public endpoints)
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("trakt-api-version", "2")
	req.Header.Set("trakt-api-key", c.apiKey)
	
	resp, err := c.client.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("trakt API error: %d", resp.StatusCode)
	}
	
	var movies []*Movie
	if err := json.NewDecoder(resp.Body).Decode(&movies); err != nil {
		return nil, err
	}
	
	return movies, nil
}

// GetTrendingShows returns trending TV shows from Trakt
func (c *Client) GetTrendingShows(limit int) ([]*Show, error) {
	if limit <= 0 || limit > 100 {
		limit = 50 // Default limit
	}
	
	url := fmt.Sprintf("%s/shows/trending?limit=%d", c.baseURL, limit)
	req, err := http.NewRequest("GET", url, nil)
	if err != nil {
		return nil, err
	}
	
	// Trakt API v2 headers (no authentication required for public endpoints)
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("trakt-api-version", "2")
	req.Header.Set("trakt-api-key", c.apiKey)
	
	resp, err := c.client.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("trakt API error: %d", resp.StatusCode)
	}
	
	var trending []*TrendingShow
	if err := json.NewDecoder(resp.Body).Decode(&trending); err != nil {
		return nil, err
	}
	
	shows := make([]*Show, len(trending))
	for i, t := range trending {
		shows[i] = &t.Show
	}
	
	return shows, nil
}
