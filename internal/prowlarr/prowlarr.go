package prowlarr

import (
	"bytes"
	"crypto/sha1"
	"errors"
	"fmt"
	"io"
	"strconv"
	"strings"
	"sync"

	"github.com/go-resty/resty/v2"
	log "gitlab.com/dx616b/streamx/internal/logging"
)

const (
	moviesCategory = "2000"
	tvCategory     = "5000"
)

type Prowlarr struct {
	client *resty.Client
	apiURL string
	// Global worker pool for continuous processing
	workerPool     chan struct{}
	workerPoolInit sync.Once
}

func New(apiURL string, apiKey string) *Prowlarr {
	client := resty.New().
		// SetDebug(true).
		SetBaseURL(apiURL).
		SetHeader("X-Api-Key", apiKey).
		SetRedirectPolicy(NotFollowMagnet())

	return &Prowlarr{
		client: client,
		apiURL: apiURL,
	}
}

// initWorkerPool initializes the global worker pool
func (j *Prowlarr) initWorkerPool() {
	j.workerPoolInit.Do(func() {
		j.workerPool = make(chan struct{}, 4) // 4 concurrent workers
		log.Debugf("Prowlarr: Initialized global worker pool with 4 workers")
	})
}

func (j *Prowlarr) GetAllIndexers() ([]*Indexer, error) {
	log.Infof("Getting all indexers from Prowlarr: %s", j.apiURL)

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
		log.Errorf("HTTP error %d getting indexers from Prowlarr: %s", resp.StatusCode(), string(resp.Body()))
		return nil, fmt.Errorf("HTTP error %d: %s", resp.StatusCode(), string(resp.Body()))
	}

	log.Infof("Successfully loaded %d indexers from Prowlarr", len(result))
	for i, indexer := range result {
		log.Debugf("Indexer %d: ID=%d, Name=%s, Enable=%t", i, indexer.ID, indexer.Name, indexer.Enable)
	}

	return result, nil
}

func (j *Prowlarr) GetAllTags() ([]*Tag, error) {
	log.Infof("Getting all tags from Prowlarr: %s", j.apiURL)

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
		log.Errorf("HTTP error %d getting tags from Prowlarr: %s", resp.StatusCode(), string(resp.Body()))
		return nil, fmt.Errorf("HTTP error %d: %s", resp.StatusCode(), string(resp.Body()))
	}

	log.Infof("Successfully loaded %d tags from Prowlarr", len(result))
	for i, tag := range result {
		log.Debugf("Tag %d: ID=%d, Label=%s", i, tag.ID, tag.Label)
	}

	return result, nil
}

// GetCachedIndexers returns cached indexers or fetches them if cache is expired
// SearchIndexersContinuously searches multiple indexers using a global worker pool
func (j *Prowlarr) SearchIndexersContinuously(indexers []*Indexer, searchFunc func(*Indexer) ([]*Torrent, error)) ([]*Torrent, error) {
	j.initWorkerPool()

	if len(indexers) == 0 {
		return []*Torrent{}, nil
	}

	log.Infof("Prowlarr: Starting continuous search across %d indexers using global worker pool", len(indexers))

	type searchResult struct {
		torrents []*Torrent
		indexer  string
		err      error
	}

	resultsChan := make(chan searchResult, len(indexers))

	// Process indexers using global worker pool
	for _, indexer := range indexers {
		go func(idx *Indexer) {
			// Acquire worker from pool
			j.workerPool <- struct{}{}
			defer func() { <-j.workerPool }() // Release worker back to pool

			log.Infof("Prowlarr: Worker acquired for indexer %s (ID: %d)", idx.Name, idx.ID)
			torrents, err := searchFunc(idx)
			resultsChan <- searchResult{
				torrents: torrents,
				indexer:  idx.Name,
				err:      err,
			}
			log.Infof("Prowlarr: Worker released for indexer %s", idx.Name)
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
			log.Infof("Prowlarr: Search completed on indexer %s: %d torrents", result.indexer, len(result.torrents))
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
		log.Infof("Prowlarr: Attempting to recover magnets for %d torrents", len(toRecover))
		// bounded concurrency
		workers := 8
		sem := make(chan struct{}, workers)
		var wg sync.WaitGroup
		var mu sync.Mutex

		for _, t := range toRecover {
			wg.Add(1)
			sem <- struct{}{}
			go func(tor *Torrent) {
				defer wg.Done()
				defer func() { <-sem }()
				// try to fetch and populate magnet/infohash
				if _, err := j.FetchInfoHash(tor); err == nil {
					mu.Lock()
					if tor.MagnetUri != "" && strings.HasPrefix(tor.MagnetUri, "magnet:") {
						validTorrents = append(validTorrents, tor)
					}
					mu.Unlock()
				} else {
					log.Debugf("Prowlarr: Failed to recover magnet for %s: %v", tor.Title, err)
				}
			}(t)
		}
		wg.Wait()
		log.Infof("Prowlarr: Magnet recovery completed - %d recovered", len(validTorrents))
	}

	log.Infof("Prowlarr: Continuous search completed - %d total torrents, %d with magnet links",
		len(allTorrents), len(validTorrents))

	if len(errors) > 0 {
		log.Warnf("Prowlarr: Some indexers failed: %v", errors)
	}

	return validTorrents, nil
}

func (j *Prowlarr) SearchMovieTorrents(indexer *Indexer, name string) ([]*Torrent, error) {
	log.Infof("Prowlarr: Starting movie search for '%s' on indexer %s (ID: %d)", name, indexer.Name, indexer.ID)

	result := []*Torrent{}
	resp, err := j.client.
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
		log.Errorf("Prowlarr: Network error searching for '%s' on %s: %v", name, indexer.Name, err)
		return nil, err
	}

	log.Infof("Prowlarr: Search response from %s - Status: %d, Results: %d", indexer.Name, resp.StatusCode(), len(result))

	if resp.IsError() {
		log.Errorf("Prowlarr: HTTP error %d searching for '%s' on %s: %s", resp.StatusCode(), name, indexer.Name, string(resp.Body()))
		return nil, fmt.Errorf("error response from prowlarr: %v", resp.Error())
	}

	log.Infof("Prowlarr: Processing %d torrents from %s", len(result), indexer.Name)

	for _, torrent := range result {
		torrent.Link = strings.Replace(torrent.Link, "http://prowlarr:9696", j.apiURL, 1)
		torrent.InfoHash = strings.ToLower(torrent.InfoHash)
		torrent.GID = generateGID(torrent.Guid)
	}

	log.Infof("Prowlarr: Movie search completed for '%s' on %s - returning %d torrents", name, indexer.Name, len(result))
	return result, nil
}

func (j *Prowlarr) SearchSeasonTorrents(indexer *Indexer, name string, season int) ([]*Torrent, error) {
	searchQuery := fmt.Sprintf("%s{Season:%02d}", name, season)
	log.Infof("Prowlarr: Starting season search for '%s' on indexer %s (ID: %d)", searchQuery, indexer.Name, indexer.ID)

	result := []*Torrent{}
	resp, err := j.client.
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
		log.Errorf("Prowlarr: Network error searching for season '%s' on %s: %v", searchQuery, indexer.Name, err)
		return nil, err
	}

	log.Infof("Prowlarr: Season search response from %s - Status: %d, Results: %d", indexer.Name, resp.StatusCode(), len(result))

	if resp.IsError() {
		log.Errorf("Prowlarr: HTTP error %d searching for season '%s' on %s: %s", resp.StatusCode(), searchQuery, indexer.Name, string(resp.Body()))
		return nil, fmt.Errorf("error response from prowlarr: %v", resp.Error())
	}

	log.Infof("Prowlarr: Processing %d season torrents from %s", len(result), indexer.Name)

	for _, torrent := range result {
		torrent.Link = strings.Replace(torrent.Link, "http://prowlarr:9696", j.apiURL, 1)
		torrent.InfoHash = strings.ToLower(torrent.InfoHash)
		torrent.GID = generateGID(torrent.Guid)
	}

	log.Infof("Prowlarr: Season search completed for '%s' on %s - returning %d torrents", searchQuery, indexer.Name, len(result))
	return result, nil
}

func (j *Prowlarr) SearchSeriesTorrents(indexer *Indexer, name string) ([]*Torrent, error) {
	log.Infof("Prowlarr: Starting series search for '%s' on indexer %s (ID: %d)", name, indexer.Name, indexer.ID)

	result := []*Torrent{}
	resp, err := j.client.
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
		log.Errorf("Prowlarr: Network error searching for series '%s' on %s: %v", name, indexer.Name, err)
		return nil, err
	}

	log.Infof("Prowlarr: Series search response from %s - Status: %d, Results: %d", indexer.Name, resp.StatusCode(), len(result))

	if resp.IsError() {
		log.Errorf("Prowlarr: HTTP error %d searching for series '%s' on %s: %s", resp.StatusCode(), name, indexer.Name, string(resp.Body()))
		return nil, fmt.Errorf("error response from prowlarr: %v", resp.Error())
	}

	log.Infof("Prowlarr: Processing %d series torrents from %s", len(result), indexer.Name)

	for _, torrent := range result {
		normaliseTorrent(torrent, j.apiURL)
	}

	log.Infof("Prowlarr: Series search completed for '%s' on %s - returning %d torrents", name, indexer.Name, len(result))
	return result, nil
}

// SearchMoviesByTags searches for movies across all indexers with specified tags
// SearchMoviesByTagsParallel searches for movies across multiple indexers in parallel
func (j *Prowlarr) SearchMoviesByTagsParallelWithIndexers(name string, tags []int, indexers []*Indexer) ([]*Torrent, error) {
	log.Infof("Prowlarr: Starting parallel movie search for '%s' with tags %v using %d pre-loaded indexers", name, tags, len(indexers))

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
		log.Infof("Prowlarr: Using %d enabled indexers with tags %v", len(targetIndexers), tags)
	} else {
		log.Infof("Prowlarr: Using %d enabled indexers", len(targetIndexers))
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
	log.Infof("Prowlarr: Starting parallel series search for '%s' with tags %v using %d pre-loaded indexers", name, tags, len(indexers))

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
		log.Infof("Prowlarr: Using %d enabled indexers with tags %v", len(targetIndexers), tags)
	} else {
		log.Infof("Prowlarr: Using %d enabled indexers", len(targetIndexers))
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
	log.Infof("Prowlarr: Starting parallel season search for '%s' with tags %v", searchQuery, tags)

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
		log.Infof("Prowlarr: Using %d enabled indexers with tags %v", len(targetIndexers), tags)
	} else {
		log.Infof("Prowlarr: Using %d enabled indexers (no tag filter)", len(targetIndexers))
	}

	// Log which indexers are being used for season search
	for _, idx := range targetIndexers {
		log.Infof("Prowlarr: Season search using indexer: %s (tags: %v)", idx.Name, idx.Tags)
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

	if torrent.MagnetUri == "" {
		resp, err := j.client.R().Get(torrent.Link)
		if err != nil {
			log.Errorf("Failed to fetch magnet link for %s due to: %v", torrent.Link, err)
			return torrent, err
		}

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
			torrent.MagnetUri = resp.Header().Get("location")
		}

		if torrent.MagnetUri == "" {
			log.Errorf("Unexpected magnet uri for %s, %s", torrent.Guid, torrent.Title)
			return torrent, errors.New("magnet uri is expected but not found")
		}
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
			// Not a magnet link - this is a problem for Stremio
			log.Warnf("Indexer returned download link instead of magnet link for torrent: %s", tor.Title)
			log.Warnf("Download link: %s", tor.MagnetUri)
			log.Warnf("This torrent will be skipped as Stremio requires magnet links")
			// Don't use download links for Stremio - they won't work
			tor.MagnetUri = ""
		}
	}
}
