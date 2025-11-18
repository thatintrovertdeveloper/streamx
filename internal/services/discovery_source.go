package services

import (
	"context"
)

// DiscoveryItem represents a unified item from any discovery source
type DiscoveryItem struct {
	// Core identifiers
	IMDBID  string `json:"imdb_id"`
	TMDBID  int    `json:"tmdb_id,omitempty"`
	TVDBID  int    `json:"tvdb_id,omitempty"`
	TraktID int    `json:"trakt_id,omitempty"`

	// Basic info
	Type        string `json:"type"` // "movie" or "series"
	Title       string `json:"title"`
	Year        int    `json:"year,omitempty"`
	Slug        string `json:"slug,omitempty"`
	Overview    string `json:"overview,omitempty"`
	Language    string `json:"language,omitempty"`
	Languages   []string `json:"languages,omitempty"`
	Runtime     int    `json:"runtime,omitempty"`
	Genres      []string `json:"genres,omitempty"`
	Rating      float64 `json:"rating,omitempty"`
	Certification string `json:"certification,omitempty"`
	Network     string `json:"network,omitempty"`
	Status      string `json:"status,omitempty"`
	FirstAired  string `json:"first_aired,omitempty"`
	Released    string `json:"released,omitempty"`
	Poster      string `json:"poster,omitempty"`
	Fanart      string `json:"fanart,omitempty"`
	Country     string `json:"country,omitempty"`

	// Source metadata
	Source      string `json:"source"` // "trakt", "tmdb", etc.
	SourceID    string `json:"source_id,omitempty"` // Original ID from source

	// Cache status
	HasCache    bool   `json:"has_cache"`
	CacheStatus string `json:"cache_status,omitempty"`
	CacheKey    string `json:"cache_key,omitempty"`
}

// SearchFilters represents filters for discovery search
type SearchFilters struct {
	Query     string
	Type      string // "movie", "series", or "" for both
	Years     string // "2020" or "2020-2023"
	Genres    string // comma-separated
	Languages string // comma-separated
	Ratings   string // "7.0-10.0" or "7.0"
	Page      int
	Limit     int
}

// DiscoverySource is the interface that all discovery sources must implement
type DiscoverySource interface {
	// Name returns the name of the discovery source (e.g., "trakt", "tmdb")
	Name() string

	// IsConfigured returns true if the source is properly configured
	IsConfigured() bool

	// Search performs a text search with optional filters
	Search(ctx context.Context, filters SearchFilters) ([]DiscoveryItem, error)

	// GetPopular returns popular items of the specified type
	GetPopular(ctx context.Context, contentType string, limit int) ([]DiscoveryItem, error)

	// GetTrending returns trending items of the specified type
	GetTrending(ctx context.Context, contentType string, limit int) ([]DiscoveryItem, error)

	// GetAnticipated returns anticipated items (if supported)
	GetAnticipated(ctx context.Context, contentType string, limit int) ([]DiscoveryItem, error)

	// GetTopRated returns top rated items (if supported)
	GetTopRated(ctx context.Context, contentType string, limit int) ([]DiscoveryItem, error)
}

