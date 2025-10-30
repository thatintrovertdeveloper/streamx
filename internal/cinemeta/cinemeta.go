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
