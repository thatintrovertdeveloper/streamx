package cinemeta

import (
	"encoding/json"
	"fmt"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/go-resty/resty/v2"
	"gitlab.com/dx616b/streamx/internal/database"
	log "gitlab.com/dx616b/streamx/internal/logging"
	"gitlab.com/dx616b/streamx/internal/model"
)

type CineMeta struct {
	client       *resty.Client
	database     *database.Database
	cacheMu      sync.RWMutex
	seriesCache  map[string]*cachedSeriesEntry
	seriesTTL    time.Duration
	seriesMaxAge time.Duration
}

type cachedSeriesEntry struct {
	meta    *model.MetaInfo
	expires time.Time
}

type MovieInfoResponse struct {
	Meta MetaInfo `json:"meta"`
}

type MetaInfo struct {
	Name   string `json:"name"`
	Year   string `json:"year"`
	IMDBID string `json:"imdb_id"`
}

const (
	defaultSeriesCacheTTL       = 12 * time.Hour
	defaultSeriesMetadataMaxAge = 7 * 24 * time.Hour
)

func New() *CineMeta {
	return newCineMeta(nil, defaultSeriesCacheTTL)
}

func NewWithDatabase(db *database.Database) *CineMeta {
	return newCineMeta(db, defaultSeriesCacheTTL)
}

func newCineMeta(db *database.Database, ttl time.Duration) *CineMeta {
	client := resty.New().
		SetBaseURL("https://v3-cinemeta.strem.io").
		SetTimeout(10 * time.Second).        // 10 second timeout
		SetRetryCount(2).                    // Retry twice on failure
		SetRetryWaitTime(1 * time.Second).   // Wait 1s between retries
		SetRetryMaxWaitTime(3 * time.Second) // Max 3s wait between retries

	if ttl <= 0 {
		ttl = defaultSeriesCacheTTL
	}

	return &CineMeta{
		client:       client,
		database:     db,
		seriesCache:  make(map[string]*cachedSeriesEntry),
		seriesTTL:    ttl,
		seriesMaxAge: defaultSeriesMetadataMaxAge,
	}
}

func (c *CineMeta) SetDatabase(db *database.Database) {
	c.cacheMu.Lock()
	c.database = db
	c.cacheMu.Unlock()
}

func (c *CineMeta) SetSeriesCacheTTL(ttl time.Duration) {
	if ttl <= 0 {
		ttl = defaultSeriesCacheTTL
	}
	c.cacheMu.Lock()
	c.seriesTTL = ttl
	c.cacheMu.Unlock()
}

func (c *CineMeta) SetSeriesMetadataMaxAge(age time.Duration) {
	if age <= 0 {
		age = defaultSeriesMetadataMaxAge
	}
	c.cacheMu.Lock()
	c.seriesMaxAge = age
	c.cacheMu.Unlock()
}

func (c *CineMeta) GetMovieById(id string) (*model.MetaInfo, error) {
	log.Infof("CineMeta.GetMovieById: id=%s", id)
	resp, err := c.client.R().SetResult(&MovieInfoResponse{}).Get("/meta/movie/" + id + ".json")
	if err != nil {
		return nil, err
	}

	result := resp.Result().(*MovieInfoResponse)
	year, _ := strconv.Atoi(result.Meta.Year)
	imdbID, err := strconv.Atoi(strings.TrimPrefix(result.Meta.IMDBID, "tt"))
	if err != nil {
		return nil, fmt.Errorf("failed to parse IMDB ID: %w", err)
	}

	return &model.MetaInfo{
		Name:     result.Meta.Name,
		IMDBID:   uint(imdbID),
		FromYear: year,
		ToYear:   year,
	}, nil
}

func (c *CineMeta) GetSeriesById(id string) (*model.MetaInfo, error) {
	log.Infof("CineMeta.GetSeriesById: id=%s", id)
	if meta := c.getSeriesMetadataFromCache(id); meta != nil {
		return meta, nil
	}

	resp, err := c.client.R().SetResult(&MovieInfoResponse{}).Get("/meta/series/" + id + ".json")
	if err != nil {
		return nil, err
	}

	result := resp.Result().(*MovieInfoResponse)
	tokens := strings.Split(result.Meta.Year, "–")
	fromYear := 0
	toYear := 0
	if len(tokens) > 1 {
		fromYear, _ = strconv.Atoi(tokens[0])
		toYear, _ = strconv.Atoi(tokens[1])
	} else if len(tokens) > 0 {
		fromYear, _ = strconv.Atoi(tokens[0])
		toYear = fromYear
	}
	imdbID, err := strconv.Atoi(strings.TrimPrefix(result.Meta.IMDBID, "tt"))
	if err != nil {
		return nil, fmt.Errorf("failed to parse IMDB ID: %w", err)
	}

	meta := &model.MetaInfo{
		Name:     result.Meta.Name,
		IMDBID:   uint(imdbID),
		FromYear: fromYear,
		ToYear:   toYear,
	}

	c.cacheSeriesMetadata(id, meta)

	return meta, nil
}

func (c *CineMeta) getSeriesMetadataFromCache(id string) *model.MetaInfo {
	if id == "" {
		return nil
	}

	now := time.Now()
	c.cacheMu.RLock()
	entry, ok := c.seriesCache[id]
	if ok && entry != nil && entry.meta != nil && now.Before(entry.expires) {
		metaCopy := *entry.meta
		c.cacheMu.RUnlock()
		return &metaCopy
	}
	c.cacheMu.RUnlock()

	if ok {
		c.cacheMu.Lock()
		if existing := c.seriesCache[id]; existing != nil && now.After(existing.expires) {
			delete(c.seriesCache, id)
		}
		c.cacheMu.Unlock()
	}

	if c.database == nil {
		return nil
	}

	cacheKey := fmt.Sprintf("cinemeta_series_%s", id)
	data, createdAt, err := c.database.GetMetadataWithTimestamp(cacheKey)
	if err != nil {
		return nil
	}

	c.cacheMu.RLock()
	maxAge := c.seriesMaxAge
	c.cacheMu.RUnlock()
	if maxAge <= 0 {
		maxAge = defaultSeriesMetadataMaxAge
	}

	if time.Since(createdAt) > maxAge {
		log.Debugf("CineMeta: Cached series metadata for %s expired (%v old)", id, time.Since(createdAt))
		_ = c.database.DeleteMetadata(cacheKey)
		return nil
	}

	var meta model.MetaInfo
	if err := json.Unmarshal(data, &meta); err != nil {
		log.Warnf("CineMeta: Failed to unmarshal cached series metadata for %s: %v", id, err)
		return nil
	}

	c.cacheMu.Lock()
	if c.seriesCache == nil {
		c.seriesCache = make(map[string]*cachedSeriesEntry)
	}
	c.seriesCache[id] = &cachedSeriesEntry{
		meta:    &meta,
		expires: now.Add(c.seriesTTL),
	}
	c.cacheMu.Unlock()

	metaCopy := meta
	return &metaCopy
}

func (c *CineMeta) cacheSeriesMetadata(id string, meta *model.MetaInfo) {
	if id == "" || meta == nil {
		return
	}

	clone := *meta
	entry := &cachedSeriesEntry{
		meta:    &clone,
		expires: time.Now().Add(c.seriesTTL),
	}

	c.cacheMu.Lock()
	if c.seriesCache == nil {
		c.seriesCache = make(map[string]*cachedSeriesEntry)
	}
	c.seriesCache[id] = entry
	c.cacheMu.Unlock()

	if c.database == nil {
		return
	}

	data, err := json.Marshal(meta)
	if err != nil {
		log.Warnf("CineMeta: Failed to marshal series metadata for %s: %v", id, err)
		return
	}

	cacheKey := fmt.Sprintf("cinemeta_series_%s", id)
	if err := c.database.SetMetadata(cacheKey, "cinemeta", data); err != nil {
		log.Warnf("CineMeta: Failed to persist series metadata for %s: %v", id, err)
	}
}

// CatalogItem represents a catalog entry from Cinemeta
type CatalogItem struct {
	ID          string   `json:"id"`
	Type        string   `json:"type"`
	Name        string   `json:"name"`
	Poster      string   `json:"poster,omitempty"`
	Background  string   `json:"background,omitempty"`
	Logo        string   `json:"logo,omitempty"`
	Description string   `json:"description,omitempty"`
	ReleaseInfo string   `json:"releaseInfo,omitempty"`
	IMDBRating  string   `json:"imdbRating,omitempty"`
	Director    []string `json:"director,omitempty"`
	Cast        []string `json:"cast,omitempty"`
	Genres      []string `json:"genres,omitempty"`
	Runtime     string   `json:"runtime,omitempty"`
	Website     string   `json:"website,omitempty"`
}

// CatalogResponse represents the response from Cinemeta catalog endpoints
type CatalogResponse struct {
	Metas []CatalogItem `json:"metas"`
}

// GetCatalogMovies fetches movies from a Cinemeta catalog endpoint
func (c *CineMeta) GetCatalogMovies(catalogID string, limit int) ([]*model.MetaInfo, error) {
	if limit <= 0 {
		limit = 100
	}

	log.Infof("CineMeta: Fetching catalog movies from '%s' (limit: %d)", catalogID, limit)

	// Build catalog URL: /catalog/movie/{catalogID}.json
	url := fmt.Sprintf("/catalog/movie/%s.json", catalogID)

	var response CatalogResponse
	resp, err := c.client.R().
		SetQueryParam("limit", fmt.Sprintf("%d", limit)).
		SetResult(&response).
		Get(url)

	if err != nil {
		log.Errorf("CineMeta: Network error fetching catalog movies: %v", err)
		return nil, err
	}

	if resp.IsError() {
		log.Errorf("CineMeta: HTTP error %d fetching catalog movies: %s", resp.StatusCode(), string(resp.Body()))
		return nil, fmt.Errorf("HTTP error %d: %s", resp.StatusCode(), string(resp.Body()))
	}

	var movies []*model.MetaInfo
	for _, item := range response.Metas {
		if item.ID == "" {
			continue
		}

		// Extract IMDB ID from item.ID (format: "tt1234567")
		imdbIDStr := item.ID
		if !strings.HasPrefix(imdbIDStr, "tt") {
			log.Debugf("CineMeta: Skipping catalog item with invalid ID format: %s", item.ID)
			continue
		}

		imdbID, err := strconv.Atoi(strings.TrimPrefix(imdbIDStr, "tt"))
		if err != nil {
			log.Debugf("CineMeta: Failed to parse IMDB ID from %s: %v", item.ID, err)
			continue
		}

		// Extract year from releaseInfo or name
		year := 0
		if item.ReleaseInfo != "" {
			// Try to extract year from releaseInfo (format: "2023" or "2023-12-25")
			if len(item.ReleaseInfo) >= 4 {
				if y, err := strconv.Atoi(item.ReleaseInfo[:4]); err == nil {
					year = y
				}
			}
		}

		meta := &model.MetaInfo{
			Name:     item.Name,
			IMDBID:   uint(imdbID),
			FromYear: year,
			ToYear:   year,
		}

		movies = append(movies, meta)
	}

	log.Infof("CineMeta: Successfully fetched %d movies from catalog '%s'", len(movies), catalogID)
	return movies, nil
}

// GetCatalogSeries fetches TV series from a Cinemeta catalog endpoint
func (c *CineMeta) GetCatalogSeries(catalogID string, limit int) ([]*model.MetaInfo, error) {
	if limit <= 0 {
		limit = 100
	}

	log.Infof("CineMeta: Fetching catalog series from '%s' (limit: %d)", catalogID, limit)

	// Build catalog URL: /catalog/series/{catalogID}.json
	url := fmt.Sprintf("/catalog/series/%s.json", catalogID)

	var response CatalogResponse
	resp, err := c.client.R().
		SetQueryParam("limit", fmt.Sprintf("%d", limit)).
		SetResult(&response).
		Get(url)

	if err != nil {
		log.Errorf("CineMeta: Network error fetching catalog series: %v", err)
		return nil, err
	}

	if resp.IsError() {
		log.Errorf("CineMeta: HTTP error %d fetching catalog series: %s", resp.StatusCode(), string(resp.Body()))
		return nil, fmt.Errorf("HTTP error %d: %s", resp.StatusCode(), string(resp.Body()))
	}

	var series []*model.MetaInfo
	for _, item := range response.Metas {
		if item.ID == "" {
			continue
		}

		// Extract IMDB ID from item.ID (format: "tt1234567")
		imdbIDStr := item.ID
		if !strings.HasPrefix(imdbIDStr, "tt") {
			log.Debugf("CineMeta: Skipping catalog item with invalid ID format: %s", item.ID)
			continue
		}

		imdbID, err := strconv.Atoi(strings.TrimPrefix(imdbIDStr, "tt"))
		if err != nil {
			log.Debugf("CineMeta: Failed to parse IMDB ID from %s: %v", item.ID, err)
			continue
		}

		// Extract year from releaseInfo or name
		fromYear := 0
		toYear := 0
		if item.ReleaseInfo != "" {
			// Try to extract year range from releaseInfo (format: "2023" or "2023-2024" or "2023-12-25")
			parts := strings.Split(item.ReleaseInfo, "–")
			if len(parts) > 1 {
				// Year range format
				if y1, err := strconv.Atoi(strings.TrimSpace(parts[0])); err == nil {
					fromYear = y1
				}
				if y2, err := strconv.Atoi(strings.TrimSpace(parts[1])); err == nil {
					toYear = y2
				} else if len(parts[1]) >= 4 {
					// Try first 4 chars if full parse fails
					if y2, err := strconv.Atoi(parts[1][:4]); err == nil {
						toYear = y2
					}
				}
			} else if len(item.ReleaseInfo) >= 4 {
				// Single year format
				if y, err := strconv.Atoi(item.ReleaseInfo[:4]); err == nil {
					fromYear = y
					toYear = y
				}
			}
		}

		meta := &model.MetaInfo{
			Name:     item.Name,
			IMDBID:   uint(imdbID),
			FromYear: fromYear,
			ToYear:   toYear,
		}

		series = append(series, meta)
	}

	log.Infof("CineMeta: Successfully fetched %d series from catalog '%s'", len(series), catalogID)
	return series, nil
}
