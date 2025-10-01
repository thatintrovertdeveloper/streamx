package prowlarr

import (
	"bytes"
	"context"
	"crypto/sha1"
	"errors"
	"fmt"
	"hash/fnv"
	"io"
	"math"
	"math/rand"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/go-resty/resty/v2"
	log "gitlab.com/dx616b/streamx/internal/logging"
)

// rng is a package-local PRNG used for jittered backoff.
var rng = rand.New(rand.NewSource(time.Now().UnixNano()))

// package-level non-magnet counter when Prowlarr instance isn't available
var globalNonMagnetMu sync.Mutex
var globalNonMagnetCounts = make(map[int]int)

func incrementGlobalNonMagnetCount(indexerID int) {
	if indexerID <= 0 {
		return
	}
	globalNonMagnetMu.Lock()
	defer globalNonMagnetMu.Unlock()
	globalNonMagnetCounts[indexerID]++
}

// GetGlobalNonMagnetCounts returns package-level non-magnet counters (for debug/metrics).
func GetGlobalNonMagnetCounts() map[int]int {
	globalNonMagnetMu.Lock()
	defer globalNonMagnetMu.Unlock()
	out := make(map[int]int, len(globalNonMagnetCounts))
	for k, v := range globalNonMagnetCounts {
		out[k] = v
	}
	return out
}

const (
	moviesCategory = "2000"
	tvCategory     = "5000"
	// Magnet recovery tuning
	magnetRecoveryWorkers = 16
	magnetRecoveryTimeout = 8 * time.Second
)

type Prowlarr struct {
	client *resty.Client
	apiURL string
	// Global worker pool for continuous processing
	workerPool     chan struct{}
	workerPoolInit sync.Once
	// per-indexer cooldowns to avoid hammering upstream when rate-limited
	cooldownMu sync.Mutex
	cooldowns  map[int]time.Time
	// per-indexer last request timestamp to enforce minimum interval between requests
	lastReqMu          sync.Mutex
	lastRequest        map[int]time.Time
	MinIndexerInterval time.Duration
	// non-magnet counters per indexer (silent metrics)
	nonMagnetMu     sync.Mutex
	nonMagnetCounts map[int]int
}

func New(apiURL string, apiKey string) *Prowlarr {
	client := resty.New().
		// SetDebug(true).
		SetBaseURL(apiURL).
		SetHeader("X-Api-Key", apiKey).
		SetRedirectPolicy(NotFollowMagnet())

	return &Prowlarr{
		client:             client,
		apiURL:             apiURL,
		cooldowns:          make(map[int]time.Time),
		lastRequest:        make(map[int]time.Time),
		MinIndexerInterval: 800 * time.Millisecond,
		nonMagnetCounts:    make(map[int]int),
	}
}

// incrementNonMagnet increments the non-magnet counter for an indexer.
func (j *Prowlarr) incrementNonMagnet(indexerID int) {
	if indexerID <= 0 {
		return
	}
	j.nonMagnetMu.Lock()
	defer j.nonMagnetMu.Unlock()
	j.nonMagnetCounts[indexerID]++
}

// GetNonMagnetCounts returns a snapshot copy of non-magnet counts per indexer.
func (j *Prowlarr) GetNonMagnetCounts() map[int]int {
	j.nonMagnetMu.Lock()
	defer j.nonMagnetMu.Unlock()
	out := make(map[int]int, len(j.nonMagnetCounts))
	for k, v := range j.nonMagnetCounts {
		out[k] = v
	}
	return out
}

// waitForIndexerInterval ensures at least MinIndexerInterval has passed since the last
// start of a request to the given indexer. It blocks the caller as needed and updates
// the lastRequest timestamp to now before returning.
func (j *Prowlarr) waitForIndexerInterval(indexerID int) {
	if j.MinIndexerInterval <= 0 {
		return
	}
	j.lastReqMu.Lock()
	defer j.lastReqMu.Unlock()
	last, ok := j.lastRequest[indexerID]
	if !ok {
		j.lastRequest[indexerID] = time.Now()
		return
	}
	elapsed := time.Since(last)
	if elapsed < j.MinIndexerInterval {
		sleep := j.MinIndexerInterval - elapsed
		j.lastRequest[indexerID] = time.Now().Add(sleep)
		j.lastReqMu.Unlock()
		time.Sleep(sleep)
		j.lastReqMu.Lock()
		return
	}
	j.lastRequest[indexerID] = time.Now()
}

// isOnCooldown returns whether the given indexer is currently on cooldown and remaining duration.
func (j *Prowlarr) isOnCooldown(indexerID int) (bool, time.Duration) {
	j.cooldownMu.Lock()
	defer j.cooldownMu.Unlock()
	if j.cooldowns == nil {
		return false, 0
	}
	t, ok := j.cooldowns[indexerID]
	if !ok {
		return false, 0
	}
	if time.Now().Before(t) {
		return true, time.Until(t)
	}
	delete(j.cooldowns, indexerID)
	return false, 0
}

func (j *Prowlarr) setCooldown(indexerID int, d time.Duration) {
	j.cooldownMu.Lock()
	defer j.cooldownMu.Unlock()
	if j.cooldowns == nil {
		j.cooldowns = make(map[int]time.Time)
	}
	j.cooldowns[indexerID] = time.Now().Add(d)
}

// parseRetryAfter parses a Retry-After header value. It supports seconds or
// an HTTP-date. Returns 0 on parse failure.
func parseRetryAfter(ra string) time.Duration {
	if ra == "" {
		return 0
	}
	// Try integer seconds first
	if secs, err := strconv.Atoi(strings.TrimSpace(ra)); err == nil {
		return time.Duration(secs) * time.Second
	}
	// Try HTTP-date
	if t, err := http.ParseTime(ra); err == nil {
		d := time.Until(t)
		if d < 0 {
			return 0
		}
		return d
	}
	return 0
}

// initWorkerPool initializes the global worker pool
func (j *Prowlarr) initWorkerPool() {
	j.workerPoolInit.Do(func() {
		j.workerPool = make(chan struct{}, 2) // 2 concurrent workers
		log.Debugf("Prowlarr: Initialized global worker pool with 2 workers")
	})
}

func (j *Prowlarr) GetAllIndexers() ([]*Indexer, error) {
	log.Debugf("Getting all indexers from Prowlarr: %s", j.apiURL)

	result := []*Indexer{}
	resp, err := j.client.
		R().
		SetResult(&result).
		Get("/api/v1/indexer")

	if err != nil {
		log.Errorf("Network error getting indexers from Prowlarr: %v", err)
		return nil, fmt.Errorf("network error: %v", err)
	}

	log.Debugf("Prowlarr indexers response: status=%d, body_length=%d", resp.StatusCode(), len(resp.Body()))

	if resp.IsError() {
		log.Errorf("Prowlarr: HTTP %d fetching indexers", resp.StatusCode())
		return nil, fmt.Errorf("prowlarr HTTP %d fetching indexers", resp.StatusCode())
	}

	log.Debugf("Successfully loaded %d indexers from Prowlarr", len(result))
	for i, indexer := range result {
		log.Debugf("Indexer %d: ID=%d, Name=%s, Enable=%t", i, indexer.ID, indexer.Name, indexer.Enable)
	}

	return result, nil
}

func (j *Prowlarr) GetAllTags() ([]*Tag, error) {
	log.Debugf("Getting all tags from Prowlarr: %s", j.apiURL)

	result := []*Tag{}
	resp, err := j.client.
		R().
		SetResult(&result).
		Get("/api/v1/tag")

	if err != nil {
		log.Errorf("Network error getting tags from Prowlarr: %v", err)
		return nil, fmt.Errorf("network error: %v", err)
	}

	log.Debugf("Prowlarr tags response: status=%d, body_length=%d", resp.StatusCode(), len(resp.Body()))

	if resp.IsError() {
		log.Errorf("Prowlarr: HTTP %d fetching tags", resp.StatusCode())
		return nil, fmt.Errorf("prowlarr HTTP %d fetching tags", resp.StatusCode())
	}

	log.Debugf("Successfully loaded %d tags from Prowlarr", len(result))
	for i, tag := range result {
		log.Debugf("Tag %d: ID=%d, Label=%s", i, tag.ID, tag.Label)
	}

	return result, nil
}

// GetCachedIndexers returns cached indexers or fetches them if cache is expired
// SearchIndexersContinuously searches multiple indexers using a global worker pool
func (j *Prowlarr) SearchIndexersContinuously(indexers []*Indexer, searchFunc func(*Indexer) ([]*Torrent, error)) ([]*Torrent, error) {
	// Use a local worker semaphore sized to the number of enabled indexers so
	// we run one worker per indexer by default. Keep global pool initialization
	// for backward compatibility but prefer local sizing here.
	j.initWorkerPool()

	if len(indexers) == 0 {
		return []*Torrent{}, nil
	}

	// Cap concurrent per-indexer workers to avoid overwhelming Prowlarr or
	// upstream indexers. Use a small default (4) which is a safe balance
	// between concurrency and causing upstream 502s / rate-limits.
	workers := len(indexers)
	if workers > 2 {
		workers = 2
	}
	if workers < 1 {
		workers = 1
	}
	sem := make(chan struct{}, workers)

	log.Debugf("Prowlarr: Starting continuous search across %d indexers using %d workers", len(indexers), workers)

	type searchResult struct {
		torrents []*Torrent
		indexer  string
		err      error
	}

	resultsChan := make(chan searchResult, len(indexers))

	// Process indexers using global worker pool
	for _, indexer := range indexers {
		go func(idx *Indexer) {
			// Acquire worker from local semaphore
			sem <- struct{}{}
			defer func() { <-sem }() // Release worker back to semaphore

			log.Debugf("Prowlarr: Worker acquired for indexer %s (ID: %d)", idx.Name, idx.ID)
			torrents, err := searchFunc(idx)
			resultsChan <- searchResult{
				torrents: torrents,
				indexer:  idx.Name,
				err:      err,
			}
			log.Debugf("Prowlarr: Worker released for indexer %s", idx.Name)
		}(indexer)
	}

	// Collect results as they come in
	var allTorrents []*Torrent
	var errors []string

	for i := 0; i < len(indexers); i++ {
		result := <-resultsChan
		if result.err != nil {
			log.Errorf("Prowlarr: Search failed on indexer %s: %v", result.indexer, result.err)
			errors = append(errors, fmt.Sprintf("%s: %v", result.indexer, result.err))
		} else {
			log.Debugf("Prowlarr: Search completed on indexer %s: %d torrents", result.indexer, len(result.torrents))
			allTorrents = append(allTorrents, result.torrents...)
		}
	}

	// Attempt to recover missing magnet URIs by fetching info from indexer links.
	// Use a bounded worker pool to avoid overwhelming network.
	var toRecover []*Torrent
	var validTorrents []*Torrent
	for _, torrent := range allTorrents {
		if torrent.MagnetUri != "" && strings.HasPrefix(torrent.MagnetUri, "magnet:") {
			validTorrents = append(validTorrents, torrent)
		} else {
			toRecover = append(toRecover, torrent)
		}
	}

	if len(toRecover) > 0 {
		log.Debugf("Prowlarr: Attempting to recover magnets for %d torrents", len(toRecover))
		// bounded concurrency
		workers := magnetRecoveryWorkers
		sem := make(chan struct{}, workers)
		var wg sync.WaitGroup
		var mu sync.Mutex
		recovered := 0
		failed := 0

		for _, t := range toRecover {
			wg.Add(1)
			sem <- struct{}{}
			go func(tor *Torrent) {
				defer wg.Done()
				defer func() { <-sem }()

				// try to fetch and populate magnet/infohash with timeout
				done := make(chan error, 1)
				go func() {
					_, err := j.FetchInfoHash(tor)
					done <- err
				}()

				select {
				case err := <-done:
					if err == nil && tor.MagnetUri != "" && strings.HasPrefix(tor.MagnetUri, "magnet:") {
						mu.Lock()
						validTorrents = append(validTorrents, tor)
						recovered++
						mu.Unlock()
					} else {
						mu.Lock()
						failed++
						mu.Unlock()
						log.Debugf("Prowlarr: Failed to recover magnet for %s: %v", tor.Title, err)
					}
				case <-time.After(magnetRecoveryTimeout):
					mu.Lock()
					failed++
					mu.Unlock()
					log.Debugf("Prowlarr: Magnet recovery timed out for %s", tor.Title)
				}
			}(t)
		}
		wg.Wait()
		log.Debugf("Prowlarr: Magnet recovery completed - %d recovered, %d failed", recovered, failed)
	}

	log.Debugf("Prowlarr: Continuous search completed - %d total torrents, %d with magnet links",
		len(allTorrents), len(validTorrents))

	if len(errors) > 0 {
		log.Warnf("Prowlarr: Some indexers failed: %v", errors)
	}

	return validTorrents, nil
}

func (j *Prowlarr) SearchMovieTorrents(indexer *Indexer, name string) ([]*Torrent, error) {
	log.Debugf("Prowlarr: Starting movie search for '%s' on indexer %s (ID: %d)", name, indexer.Name, indexer.ID)

	result := []*Torrent{}
	var resp *resty.Response
	var err error

	// Skip if this indexer is on cooldown due to recent rate-limiting
	if on, rem := j.isOnCooldown(indexer.ID); on {
		log.Debugf("Prowlarr: Skipping search on %s (ID:%d) - on cooldown for %s", indexer.Name, indexer.ID, rem)
		return []*Torrent{}, nil
	}

	// Perform up to 3 attempts with exponential backoff on 5xx responses
	for attempt := 0; attempt < 3; attempt++ {
		// Ensure we respect per-indexer minimum interval
		j.waitForIndexerInterval(indexer.ID)

		resp, err = j.client.
			R().
			SetQueryParam("query", name).
			SetQueryParam("categories", moviesCategory).
			SetQueryParam("type", "movie").
			SetQueryParam("limit", "100").
			SetQueryParam("extended", "1"). // Get extended information
			SetQueryParam("indexerIds", strconv.Itoa(indexer.ID)).
			SetResult(&result).
			Get("/api/v1/search")

		if err != nil {
			log.Errorf("Prowlarr: Network error searching for '%s' on %s (attempt %d): %v", name, indexer.Name, attempt+1, err)
			// fallthrough to retry
		} else if resp != nil && resp.StatusCode() == http.StatusTooManyRequests {
			// Respect Retry-After if provided and put indexer on cooldown
			ra := resp.Header().Get("Retry-After")
			dur := parseRetryAfter(ra)
			if dur == 0 {
				dur = 30 * time.Second
			}
			j.setCooldown(indexer.ID, dur)
			log.Warnf("Prowlarr: Rate limited (429) searching for '%s' on %s - cooldown %s", name, indexer.Name, dur)
			err = fmt.Errorf("rate limited: %s", dur)
			break
		} else if resp != nil && resp.StatusCode() >= 500 && resp.StatusCode() < 600 {
			log.Warnf("Prowlarr: HTTP %d searching for '%s' on %s (attempt %d) - will retry", resp.StatusCode(), name, indexer.Name, attempt+1)
			err = fmt.Errorf("server error %d", resp.StatusCode())
		} else {
			// success or 4xx
			break
		}

		// logarithmic backoff with small base (>100ms) and jitter to avoid
		// synchronized retry storms. base = 100ms * (1 + log(attempt+2)).
		ms := int64(100 * (1.0 + math.Log(float64(attempt+2))))
		// +/-30% jitter using package-local PRNG
		jitter := int64(float64(ms) * 0.3)
		delta := rng.Int63n(2*jitter+1) - jitter
		sleepMs := ms + delta
		if sleepMs < 50 {
			sleepMs = 50
		}
		time.Sleep(time.Duration(sleepMs) * time.Millisecond)
	}

	if err != nil {
		// Put indexer on a short cooldown to avoid hammering after repeated failures
		cd := 10 * time.Second
		if resp == nil {
			cd = 5 * time.Second
		}
		j.setCooldown(indexer.ID, cd)
		return nil, err
	}

	log.Debugf("Prowlarr: Search response from %s - Status: %d, Results: %d", indexer.Name, resp.StatusCode(), len(result))

	if resp.IsError() {
		log.Errorf("Prowlarr: HTTP %d searching for '%s' on %s", resp.StatusCode(), name, indexer.Name)
		return nil, fmt.Errorf("prowlarr HTTP %d", resp.StatusCode())
	}

	log.Debugf("Prowlarr: Processing %d torrents from %s", len(result), indexer.Name)

	for _, torrent := range result {
		torrent.Link = strings.Replace(torrent.Link, "http://prowlarr:9696", j.apiURL, 1)
		torrent.InfoHash = strings.ToLower(torrent.InfoHash)
		torrent.GID = generateGID(torrent.Guid)
	}

	log.Debugf("Prowlarr: Movie search completed for '%s' on %s - returning %d torrents", name, indexer.Name, len(result))
	return result, nil
}

func (j *Prowlarr) SearchSeasonTorrents(indexer *Indexer, name string, season int) ([]*Torrent, error) {
	searchQuery := fmt.Sprintf("%s{Season:%02d}", name, season)
	log.Debugf("Prowlarr: Starting season search for '%s' on indexer %s (ID: %d)", searchQuery, indexer.Name, indexer.ID)

	result := []*Torrent{}
	var resp *resty.Response
	var err error
	for attempt := 0; attempt < 3; attempt++ {
		resp, err = j.client.
			R().
			SetQueryParam("query", searchQuery).
			SetQueryParam("categories", tvCategory).
			SetQueryParam("type", "tvsearch").
			SetQueryParam("limit", "100").
			SetQueryParam("extended", "1"). // Get extended information
			SetQueryParam("indexerIds", strconv.Itoa(indexer.ID)).
			SetResult(&result).
			Get("/api/v1/search")

		if err != nil {
			log.Errorf("Prowlarr: Network error searching for season '%s' on %s (attempt %d): %v", searchQuery, indexer.Name, attempt+1, err)
		} else if resp.StatusCode() >= 500 && resp.StatusCode() < 600 {
			log.Warnf("Prowlarr: HTTP %d searching for season '%s' on %s (attempt %d) - will retry", resp.StatusCode(), searchQuery, indexer.Name, attempt+1)
			err = fmt.Errorf("server error %d", resp.StatusCode())
		} else {
			break
		}

		// logarithmic backoff with small base (>100ms) and jitter
		ms := int64(300 * (1.0 + math.Log(float64(attempt+2))))
		jitter := int64(float64(ms) * 0.3)
		delta := rng.Int63n(2*jitter+1) - jitter
		sleepMs := ms + delta
		if sleepMs < 50 {
			sleepMs = 50
		}
		time.Sleep(time.Duration(sleepMs) * time.Millisecond)
	}

	if err != nil {
		return nil, err
	}

	log.Debugf("Prowlarr: Season search response from %s - Status: %d, Results: %d", indexer.Name, resp.StatusCode(), len(result))

	if resp.IsError() {
		log.Errorf("Prowlarr: HTTP %d searching for season '%s' on %s", resp.StatusCode(), searchQuery, indexer.Name)
		return nil, fmt.Errorf("prowlarr HTTP %d", resp.StatusCode())
	}

	log.Debugf("Prowlarr: Processing %d season torrents from %s", len(result), indexer.Name)

	for _, torrent := range result {
		torrent.Link = strings.Replace(torrent.Link, "http://prowlarr:9696", j.apiURL, 1)
		torrent.InfoHash = strings.ToLower(torrent.InfoHash)
		torrent.GID = generateGID(torrent.Guid)
	}

	log.Debugf("Prowlarr: Season search completed for '%s' on %s - returning %d torrents", searchQuery, indexer.Name, len(result))
	return result, nil
}

func (j *Prowlarr) SearchSeriesTorrents(indexer *Indexer, name string) ([]*Torrent, error) {
	log.Debugf("Prowlarr: Starting series search for '%s' on indexer %s (ID: %d)", name, indexer.Name, indexer.ID)

	result := []*Torrent{}
	var resp *resty.Response
	var err error
	for attempt := 0; attempt < 3; attempt++ {
		resp, err = j.client.
			R().
			SetQueryParam("query", name).
			SetQueryParam("categories", tvCategory).
			SetQueryParam("type", "tvsearch").
			SetQueryParam("limit", "100").
			SetQueryParam("extended", "1"). // Get extended information
			SetQueryParam("indexerIds", strconv.Itoa(indexer.ID)).
			SetResult(&result).
			Get("/api/v1/search")

		if err != nil {
			log.Errorf("Prowlarr: Network error searching for series '%s' on %s (attempt %d): %v", name, indexer.Name, attempt+1, err)
		} else if resp.StatusCode() >= 500 && resp.StatusCode() < 600 {
			log.Warnf("Prowlarr: HTTP %d searching for series '%s' on %s (attempt %d) - will retry", resp.StatusCode(), name, indexer.Name, attempt+1)
			err = fmt.Errorf("server error %d", resp.StatusCode())
		} else {
			break
		}

		// logarithmic backoff with small base (>100ms) and jitter
		ms := int64(100 * (1.0 + math.Log(float64(attempt+2))))
		jitter := int64(float64(ms) * 0.3)
		delta := rng.Int63n(2*jitter+1) - jitter
		sleepMs := ms + delta
		if sleepMs < 50 {
			sleepMs = 50
		}
		time.Sleep(time.Duration(sleepMs) * time.Millisecond)
	}

	if err != nil {
		return nil, err
	}

	log.Debugf("Prowlarr: Series search response from %s - Status: %d, Results: %d", indexer.Name, resp.StatusCode(), len(result))

	if resp.IsError() {
		log.Errorf("Prowlarr: HTTP %d searching for series '%s' on %s", resp.StatusCode(), name, indexer.Name)
		return nil, fmt.Errorf("prowlarr HTTP %d", resp.StatusCode())
	}

	log.Debugf("Prowlarr: Processing %d series torrents from %s", len(result), indexer.Name)

	for _, torrent := range result {
		normaliseTorrent(torrent, j.apiURL)
	}

	log.Debugf("Prowlarr: Series search completed for '%s' on %s - returning %d torrents", name, indexer.Name, len(result))
	return result, nil
}

// SearchMoviesByTags searches for movies across all indexers with specified tags
// SearchMoviesByTagsParallel searches for movies across multiple indexers in parallel
func (j *Prowlarr) SearchMoviesByTagsParallelWithIndexers(name string, tags []int, indexers []*Indexer) ([]*Torrent, error) {
	log.Debugf("Prowlarr: Starting parallel movie search for '%s' with tags %v using %d pre-loaded indexers", name, tags, len(indexers))

	// Filter indexers by enabled status and tags if specified
	var targetIndexers []*Indexer
	for _, indexer := range indexers {
		// Only use enabled indexers
		if !indexer.Enable {
			continue
		}

		// Filter by tags if specified
		if len(tags) > 0 {
			found := false
			for _, tag := range tags {
				if indexer.Tags != nil {
					for _, indexerTag := range indexer.Tags {
						if indexerTag == tag {
							found = true
							break
						}
					}
				}
				if found {
					break
				}
			}
			if found {
				targetIndexers = append(targetIndexers, indexer)
			}
		} else {
			targetIndexers = append(targetIndexers, indexer)
		}
	}

	if len(tags) > 0 {
		log.Debugf("Prowlarr: Using %d enabled indexers with tags %v", len(targetIndexers), tags)
	} else {
		log.Debugf("Prowlarr: Using %d enabled indexers", len(targetIndexers))
	}

	if len(targetIndexers) == 0 {
		log.Warnf("Prowlarr: No indexers found for search")
		return []*Torrent{}, nil
	}

	// Use continuous search with global worker pool
	return j.SearchIndexersContinuously(targetIndexers, func(indexer *Indexer) ([]*Torrent, error) {
		return j.SearchMovieTorrents(indexer, name)
	})
}

// SearchSeriesByTagsParallel searches for series across multiple indexers in parallel
func (j *Prowlarr) SearchSeriesByTagsParallelWithIndexers(name string, tags []int, indexers []*Indexer) ([]*Torrent, error) {
	log.Debugf("Prowlarr: Starting parallel series search for '%s' with tags %v using %d pre-loaded indexers", name, tags, len(indexers))

	// Filter indexers by enabled status and tags if specified
	var targetIndexers []*Indexer
	for _, indexer := range indexers {
		// Only use enabled indexers
		if !indexer.Enable {
			continue
		}

		// Filter by tags if specified
		if len(tags) > 0 {
			found := false
			for _, tag := range tags {
				if indexer.Tags != nil {
					for _, indexerTag := range indexer.Tags {
						if indexerTag == tag {
							found = true
							break
						}
					}
				}
				if found {
					break
				}
			}
			if found {
				targetIndexers = append(targetIndexers, indexer)
			}
		} else {
			targetIndexers = append(targetIndexers, indexer)
		}
	}

	if len(tags) > 0 {
		log.Debugf("Prowlarr: Using %d enabled indexers with tags %v", len(targetIndexers), tags)
	} else {
		log.Debugf("Prowlarr: Using %d enabled indexers", len(targetIndexers))
	}

	if len(targetIndexers) == 0 {
		log.Warnf("Prowlarr: No indexers found for search")
		return []*Torrent{}, nil
	}

	// Use continuous search with global worker pool
	return j.SearchIndexersContinuously(targetIndexers, func(indexer *Indexer) ([]*Torrent, error) {
		return j.SearchSeriesTorrents(indexer, name)
	})
}

// SearchSeasonByTagsParallel searches for season torrents across multiple indexers in parallel
func (j *Prowlarr) SearchSeasonByTagsParallelWithIndexers(name string, season int, tags []int, indexers []*Indexer) ([]*Torrent, error) {
	searchQuery := fmt.Sprintf("%s{Season:%02d}", name, season)
	log.Debugf("Prowlarr: Starting parallel season search for '%s' with tags %v", searchQuery, tags)

	// Filter indexers by enabled status and tags if specified
	var targetIndexers []*Indexer
	for _, indexer := range indexers {
		// Only use enabled indexers
		if !indexer.Enable {
			continue
		}

		// Filter by tags if specified
		if len(tags) > 0 {
			found := false
			for _, tag := range tags {
				if indexer.Tags != nil {
					for _, indexerTag := range indexer.Tags {
						if indexerTag == tag {
							found = true
							break
						}
					}
				}
				if found {
					break
				}
			}
			if found {
				targetIndexers = append(targetIndexers, indexer)
			}
		} else {
			targetIndexers = append(targetIndexers, indexer)
		}
	}

	if len(tags) > 0 {
		log.Debugf("Prowlarr: Using %d enabled indexers with tags %v", len(targetIndexers), tags)
	} else {
		log.Debugf("Prowlarr: Using %d enabled indexers (no tag filter)", len(targetIndexers))
	}

	// Log which indexers are being used for season search
	for _, idx := range targetIndexers {
		log.Debugf("Prowlarr: Season search using indexer: %s (tags: %v)", idx.Name, idx.Tags)
	}

	if len(targetIndexers) == 0 {
		log.Warnf("Prowlarr: No indexers found for season search")
		return []*Torrent{}, nil
	}

	// Use continuous search with global worker pool
	return j.SearchIndexersContinuously(targetIndexers, func(indexer *Indexer) ([]*Torrent, error) {
		return j.SearchSeasonTorrents(indexer, name, season)
	})
}

// Convenience wrapper: fetches all indexers then calls WithIndexers variant for movies
func (j *Prowlarr) SearchMoviesByTagsParallel(name string, tags []int) ([]*Torrent, error) {
	indexers, err := j.GetAllIndexers()
	if err != nil {
		log.Warnf("Prowlarr: Failed to fetch indexers for movie search: %v", err)
		return []*Torrent{}, err
	}
	return j.SearchMoviesByTagsParallelWithIndexers(name, tags, indexers)
}

// Convenience wrapper: fetches all indexers then calls WithIndexers variant for series
func (j *Prowlarr) SearchSeriesByTagsParallel(name string, tags []int) ([]*Torrent, error) {
	indexers, err := j.GetAllIndexers()
	if err != nil {
		log.Warnf("Prowlarr: Failed to fetch indexers for series search: %v", err)
		return []*Torrent{}, err
	}
	return j.SearchSeriesByTagsParallelWithIndexers(name, tags, indexers)
}

// Convenience wrapper: fetches all indexers then calls WithIndexers variant for season
func (j *Prowlarr) SearchSeasonByTagsParallel(name string, season int, tags []int) ([]*Torrent, error) {
	indexers, err := j.GetAllIndexers()
	if err != nil {
		log.Warnf("Prowlarr: Failed to fetch indexers for season search: %v", err)
		return []*Torrent{}, err
	}
	return j.SearchSeasonByTagsParallelWithIndexers(name, season, tags, indexers)
}

// IsReady checks if the Prowlarr client is properly initialized and ready
func (j *Prowlarr) IsReady() bool {
	return j.client != nil
}

func (j *Prowlarr) FetchInfoHash(torrent *Torrent) (*Torrent, error) {
	if torrent.InfoHash != "" {
		return torrent, nil
	}

	if !j.IsReady() {
		log.Errorf("Prowlarr client is not ready, cannot fetch info hash for %s", torrent.Link)
		return torrent, fmt.Errorf("prowlarr client not ready")
	}

	// If GUID contains a magnet, prefer it and avoid fetching the link
	if strings.Contains(torrent.Guid, "magnet:") {
		// extract magnet substring if GUID contains extra data
		reAny := regexp.MustCompile(`(?i)(magnet:\?xt=urn:btih:[A-Fa-f0-9]{40}|magnet:\?xt=urn:btih:[A-Z2-7]{32,})`)
		if m := reAny.FindString(torrent.Guid); m != "" {
			torrent.MagnetUri = m
		} else {
			// fallback: use entire GUID if it looks like a magnet
			if strings.HasPrefix(torrent.Guid, "magnet:") {
				torrent.MagnetUri = torrent.Guid
			}
		}
	}

	if torrent.MagnetUri == "" {
		resp, err := j.client.R().Get(torrent.Link)
		if err != nil {
			// Log concise error: title + summarized URL to avoid dumping long query strings
			log.Errorf("Failed to fetch magnet link for %s (%s): %v", torrent.Title, summarizeURL(torrent.Link), err)
			return torrent, err
		}

		// Some indexers return a direct .torrent file, others redirect to a download page
		// that contains a magnet link. Try to parse both common cases.
		if resp.Header().Get("Content-Type") == "application/x-bittorrent" {
			torFile, err := parseTorrentFile(bytes.NewReader(resp.Body()))
			if err != nil {
				log.Errorf("Invalid torrent file for %s with: %v", torrent.Link, err)
				return torrent, err
			}

			magnet := &Magnet{
				Name:     torrent.Title,
				InfoHash: torFile.Info.Hash,
				Trackers: torFile.AnnounceList,
			}
			torrent.MagnetUri = magnet.String()
			torrent.InfoHash = strings.ToLower(magnet.InfoHashStr())
		} else {
			// Try Location header first (redirect to magnet or download)
			loc := resp.Header().Get("location")
			if loc != "" {
				torrent.MagnetUri = loc
			} else {
				// Fallback: attempt to extract magnet from body HTML using several
				// patterns. Many indexers embed the magnet link in an anchor href,
				// a JS redirect, or as a plain magnet fragment.
				body := string(resp.Body())

				// Try common href/js patterns first (case-insensitive)
				// Capture magnet:... up to any quote, whitespace or <
				reHref := regexp.MustCompile(`(?i)href=["'](magnet:\?xt=urn:btih:[A-Za-z0-9:;&?=._\-+,%]+)["']`)
				if m := reHref.FindStringSubmatch(body); len(m) >= 2 {
					torrent.MagnetUri = m[1]
				}

				// If not found, try any inline magnet: occurrence (more permissive)
				if torrent.MagnetUri == "" {
					reAny := regexp.MustCompile(`(?i)(magnet:\?xt=urn:btih:[A-Fa-f0-9]{40}|magnet:\?xt=urn:btih:[A-Z2-7]{32,})`)
					if m := reAny.FindString(body); m != "" {
						torrent.MagnetUri = m
					}
				}

				// As a last resort, try to find a JS redirect like window.location or similar
				if torrent.MagnetUri == "" {
					reJS := regexp.MustCompile(`(?i)location\.href\s*=\s*["'](magnet:[^"']+)["']`)
					if m := reJS.FindStringSubmatch(body); len(m) >= 2 {
						torrent.MagnetUri = m[1]
					}
				}

				// If still empty, log a short body excerpt to help debugging
				if torrent.MagnetUri == "" {
					// Try extracting an encoded 'link=' parameter from the proxy URL and fetch that target
					if u, perr := url.Parse(torrent.Link); perr == nil {
						enc := u.Query().Get("link")
						if enc != "" {
							if decoded, derr := url.QueryUnescape(enc); derr == nil {
								// before fetching, check proxy host cooldown
								if uProxy, perr2 := url.Parse(torrent.Link); perr2 == nil {
									proxyHost := uProxy.Host
									// if proxyHost is on cooldown, skip attempting
									j.cooldownMu.Lock()
									if until, ok := j.cooldowns[int(hashHostToID(proxyHost))]; ok && time.Now().Before(until) {
										j.cooldownMu.Unlock()
										// record non-magnet and skip
										incrementGlobalNonMagnetCount(torrent.IndexerId)
									}
									j.cooldownMu.Unlock()
								}

								// attempt to fetch decoded target with multiple retries and headers
								var r2 *resty.Response
								var e2 error
								for try := 0; try < 5; try++ {
									ctx, cancel := context.WithTimeout(context.Background(), 6*time.Second)
									r2, e2 = j.client.R().SetContext(ctx).SetHeader("User-Agent", "Mozilla/5.0 (compatible; StreamX/1.0)").SetHeader("Accept", "text/html,application/xhtml+xml,application/xml;q=0.9,*/*;q=0.8").Get(decoded)
									cancel()
									if e2 == nil {
										break
									}
									if strings.Contains(e2.Error(), "EOF") {
										time.Sleep(time.Duration(200*(1<<try)) * time.Millisecond)
										continue
									}
									break
								}
								if e2 == nil {
									// compile local regexes for this fetched target
									reHrefLocal := regexp.MustCompile(`(?i)href=["'](magnet:\?xt=urn:btih:[A-Za-z0-9:;&?=._\-+,%]+)["']`)
									reAnyLocal := regexp.MustCompile(`(?i)(magnet:\?xt=urn:btih:[A-Fa-f0-9]{40}|magnet:\?xt=urn:btih:[A-Z2-7]{32,})`)
									// process r2 similar to above
									if r2.Header().Get("Content-Type") == "application/x-bittorrent" {
										torFile, err := parseTorrentFile(bytes.NewReader(r2.Body()))
										if err == nil {
											mag := &Magnet{
												Name:     torrent.Title,
												InfoHash: torFile.Info.Hash,
												Trackers: torFile.AnnounceList,
											}
											torrent.MagnetUri = mag.String()
											torrent.InfoHash = strings.ToLower(mag.InfoHashStr())
										}
									} else if loc2 := r2.Header().Get("location"); loc2 != "" {
										torrent.MagnetUri = loc2
									} else {
										b2 := string(r2.Body())
										if m2 := reHrefLocal.FindStringSubmatch(b2); len(m2) >= 2 {
											torrent.MagnetUri = m2[1]
										} else if m2 := reAnyLocal.FindString(b2); m2 != "" {
											torrent.MagnetUri = m2
										} else if m2 := regexp.MustCompile(`(?i)location\.href\s*=\s*["'](magnet:[^"']+)["']`).FindStringSubmatch(b2); len(m2) >= 2 {
											torrent.MagnetUri = m2[1]
										}
									}
								} else {
									// failed all attempts; if EOF-heavy, put proxy host on cooldown
									if strings.Contains(e2.Error(), "EOF") {
										if uProxy, perr3 := url.Parse(torrent.Link); perr3 == nil {
											proxyHost := uProxy.Host
											j.setCooldown(int(hashHostToID(proxyHost)), 60*time.Second)
										}
									}
									incrementGlobalNonMagnetCount(torrent.IndexerId)
								}
							}
						}
					}
					// label target for earlier short-circuit when proxy host is on cooldown

					// if still empty, log concise fallback (silent)
					if torrent.MagnetUri == "" {
						incrementGlobalNonMagnetCount(torrent.IndexerId)
					}
				}
				// final concise fallback log if still empty
				if torrent.MagnetUri == "" {
					log.Debugf("Prowlarr: Magnet fallback gave no magnet for %s", torrent.Title)
				}
			}
		}
	}

	if torrent.MagnetUri == "" {
		log.Errorf("Unexpected magnet uri for %s, %s", torrent.Guid, torrent.Title)
		return torrent, errors.New("magnet uri is expected but not found")
	}

	magnet, err := ParseMagnetUri(torrent.MagnetUri)
	if err != nil {
		return torrent, err
	}
	torrent.InfoHash = strings.ToLower(magnet.InfoHashStr())

	return torrent, nil
}

func generateGID(content string) []byte {
	h := sha1.New()
	io.WriteString(h, content)
	return h.Sum(nil)
}

func normaliseTorrent(tor *Torrent, prowlarURL string) {
	tor.Link = strings.Replace(tor.Link, "http://prowlarr:9696", prowlarURL, 1)
	tor.InfoHash = strings.ToLower(tor.InfoHash)
	tor.GID = generateGID(tor.Guid)

	// Handle magnet URI normalization
	if strings.HasPrefix(tor.Guid, "magnet") {
		// ThePirateBay has magnet link in Guid
		tor.MagnetUri = tor.Guid
	} else if tor.MagnetUri != "" {
		if strings.HasPrefix(tor.MagnetUri, "magnet:") {
			// Valid magnet link, keep it
			log.Debugf("Valid magnet URI found: %s", tor.MagnetUri)
		} else {
			// Not a magnet link - demote to debug to reduce log noise
			// Include indexer name/id when available to help debugging which indexer
			// returns download links instead of magnet URIs. Increment silent counter.
			// increment non-magnet counter (we don't log indexer name here to keep output compact)
			incrementGlobalNonMagnetCount(tor.IndexerId)
			// Don't use download links for Stremio - they won't work
			tor.MagnetUri = ""
		}
	}
}

// summarizeURL returns a short, human-readable summary of a URL (host + truncated path)
func summarizeURL(raw string) string {
	if raw == "" {
		return "<empty>"
	}
	if u, err := url.Parse(raw); err == nil {
		host := u.Host
		path := u.Path
		if path == "" {
			return host
		}
		if len(path) > 60 {
			path = path[:60] + "..."
		}
		return host + path
	}
	if len(raw) > 120 {
		return raw[:120] + "..."
	}
	return raw
}

// hashHostToID returns a stable 32-bit hash of a host string as int.
func hashHostToID(host string) uint32 {
	h := fnv.New32a()
	h.Write([]byte(host))
	return h.Sum32()
}
