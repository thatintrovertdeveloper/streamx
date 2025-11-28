package prowlarr

import (
	"bytes"
	"crypto/sha1"
	"errors"
	"fmt"
	"io"
	"strconv"
	"strings"

	"github.com/go-resty/resty/v2"
	log "gitlab.com/dx616b/streamx/internal/logging"
)

const (
	moviesCategory = "2000"
	tvCategory     = "5000"
	// DefaultSearchLimit is the default number of results to fetch per search
	DefaultSearchLimit = 1000
	// MaxSearchLimit is the maximum limit supported by Prowlarr API per request
	MaxSearchLimit = 1000
)

// maskAPIKey masks API keys for logging
func maskAPIKey(key string) string {
	if key == "" {
		return "[not configured]"
	}
	if len(key) > 8 {
		return key[:4] + "****" + key[len(key)-4:]
	}
	return "****"
}

type Prowlarr struct {
	client *resty.Client
	apiURL string
	apiKey string
}

func New(apiURL string, apiKey string) *Prowlarr {
	log.Infof("Prowlarr.New called: apiURL=%s, apiKey=%s", apiURL, maskAPIKey(apiKey))
	if apiURL == "" || apiKey == "" {
		log.Errorf("Prowlarr: New() called with empty parameters - apiURL: '%s', apiKey: '%s'", apiURL, maskAPIKey(apiKey))
		return nil
	}

	client := resty.New().
		// SetDebug(true).
		SetBaseURL(apiURL).
		SetHeader("X-Api-Key", apiKey).
		SetRedirectPolicy(NotFollowMagnet())

	if client == nil {
		log.Errorf("Prowlarr: Failed to create resty client for URL: %s", apiURL)
		return nil
	}

	prowlarr := &Prowlarr{
		client: client,
		apiURL: apiURL,
		apiKey: apiKey,
	}

	log.Infof("Prowlarr: Successfully created client for URL: %s", apiURL)
	return prowlarr
}

func (j *Prowlarr) GetAllIndexers() ([]*Indexer, error) {
	log.Info("Prowlarr.GetAllIndexers called")
	if j == nil {
		return nil, errors.New("Prowlarr client is nil")
	}
	if j.client == nil {
		return nil, errors.New("Prowlarr HTTP client is nil")
	}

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

	if resp.IsError() {
		log.Errorf("HTTP error %d getting indexers from Prowlarr: %s", resp.StatusCode(), string(resp.Body()))
		return nil, fmt.Errorf("HTTP error %d: %s", resp.StatusCode(), string(resp.Body()))
	}

	log.Infof("Successfully loaded %d indexers from Prowlarr", len(result))

	return result, nil
}

func (j *Prowlarr) SearchMovieTorrents(indexer *Indexer, name string) ([]*Torrent, error) {
	log.Infof("Prowlarr: Starting movie search for '%s' on indexer %s (ID: %d)", name, indexer.Name, indexer.ID)

	result := []*Torrent{}
	resp, err := j.client.
		R().
		SetQueryParam("query", name).
		SetQueryParam("categories", moviesCategory).
		SetQueryParam("type", "movie").
		SetQueryParam("limit", strconv.Itoa(DefaultSearchLimit)).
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

	missingInfoHash := 0
	for _, torrent := range result {
		normaliseTorrent(torrent, j.apiURL)
		if torrent.InfoHash == "" {
			missingInfoHash++
		}
	}

	// Log InfoHash summary at debug level (normal occurrence, will be fetched if needed)
	if missingInfoHash > 0 {
		log.Debugf("Prowlarr: %d of %d torrents missing InfoHash (will be fetched if needed)", missingInfoHash, len(result))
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
		SetQueryParam("limit", strconv.Itoa(DefaultSearchLimit)).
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

	missingInfoHash := 0
	for _, torrent := range result {
		normaliseTorrent(torrent, j.apiURL)
		if torrent.InfoHash == "" {
			missingInfoHash++
		}
	}

	// Log InfoHash summary at debug level (normal occurrence, will be fetched if needed)
	if missingInfoHash > 0 {
		log.Debugf("Prowlarr: %d of %d torrents missing InfoHash (will be fetched if needed)", missingInfoHash, len(result))
	}

	log.Infof("Prowlarr: Season search completed for '%s' on %s - returning %d torrents", searchQuery, indexer.Name, len(result))
	return result, nil
}

// SearchMoviesTorrentsAllIndexers searches for movies across all enabled indexers in one API call
func (j *Prowlarr) SearchMoviesTorrentsAllIndexers(name string) ([]*Torrent, error) {
	return j.SearchMoviesTorrentsAllIndexersWithLimit(name, DefaultSearchLimit)
}

// SearchMoviesTorrentsAllIndexersWithLimit searches for movies across all enabled indexers with a custom limit
func (j *Prowlarr) SearchMoviesTorrentsAllIndexersWithLimit(name string, limit int) ([]*Torrent, error) {
	if limit <= 0 {
		limit = DefaultSearchLimit
	}
	if limit > MaxSearchLimit {
		limit = MaxSearchLimit
	}

	log.Infof("Prowlarr: Starting movie search for '%s' across all indexers (limit: %d)", name, limit)

	result := []*Torrent{}
	resp, err := j.client.
		R().
		SetQueryParam("query", name).
		SetQueryParam("categories", moviesCategory).
		SetQueryParam("type", "movie").
		SetQueryParam("limit", strconv.Itoa(limit)).
		// Omit indexerIds to search all enabled indexers
		SetResult(&result).
		Get("/api/v1/search")

	if err != nil {
		log.Errorf("Prowlarr: Network error searching for movie '%s' across all indexers: %v", name, err)
		return nil, err
	}

	log.Infof("Prowlarr: Movie search response - Status: %d, Results: %d", resp.StatusCode(), len(result))

	if resp.IsError() {
		log.Errorf("Prowlarr: HTTP error %d searching for movie '%s' across all indexers: %s", resp.StatusCode(), name, string(resp.Body()))
		return nil, fmt.Errorf("error response from prowlarr: %v", resp.Error())
	}

	log.Infof("Prowlarr: Processing %d movie torrents from all indexers", len(result))

	missingInfoHash := 0
	for _, torrent := range result {
		normaliseTorrent(torrent, j.apiURL)
		if torrent.InfoHash == "" {
			missingInfoHash++
		}
	}

	if missingInfoHash > 0 {
		log.Debugf("Prowlarr: %d of %d torrents missing InfoHash (will be fetched if needed)", missingInfoHash, len(result))
	}

	log.Infof("Prowlarr: Movie search completed for '%s' across all indexers - returning %d torrents", name, len(result))
	return result, nil
}

// SearchSeriesTorrentsAllIndexers searches for series across all enabled indexers in one API call
func (j *Prowlarr) SearchSeriesTorrentsAllIndexers(name string) ([]*Torrent, error) {
	return j.SearchSeriesTorrentsAllIndexersWithLimit(name, DefaultSearchLimit)
}

// SearchSeriesTorrentsAllIndexersWithLimit searches for series across all enabled indexers with a custom limit
func (j *Prowlarr) SearchSeriesTorrentsAllIndexersWithLimit(name string, limit int) ([]*Torrent, error) {
	if limit <= 0 {
		limit = DefaultSearchLimit
	}
	if limit > MaxSearchLimit {
		limit = MaxSearchLimit
	}

	log.Infof("Prowlarr: Starting series search for '%s' across all indexers (limit: %d)", name, limit)

	result := []*Torrent{}
	resp, err := j.client.
		R().
		SetQueryParam("query", name).
		SetQueryParam("categories", tvCategory).
		SetQueryParam("type", "tvsearch").
		SetQueryParam("limit", strconv.Itoa(limit)).
		// Omit indexerIds to search all enabled indexers
		SetResult(&result).
		Get("/api/v1/search")

	if err != nil {
		log.Errorf("Prowlarr: Network error searching for series '%s' across all indexers: %v", name, err)
		return nil, err
	}

	log.Infof("Prowlarr: Series search response - Status: %d, Results: %d", resp.StatusCode(), len(result))

	if resp.IsError() {
		log.Errorf("Prowlarr: HTTP error %d searching for series '%s' across all indexers: %s", resp.StatusCode(), name, string(resp.Body()))
		return nil, fmt.Errorf("error response from prowlarr: %v", resp.Error())
	}

	log.Infof("Prowlarr: Processing %d series torrents from all indexers", len(result))

	missingInfoHash := 0
	for _, torrent := range result {
		normaliseTorrent(torrent, j.apiURL)
		if torrent.InfoHash == "" {
			missingInfoHash++
		}
	}

	if missingInfoHash > 0 {
		log.Debugf("Prowlarr: %d of %d torrents missing InfoHash (will be fetched if needed)", missingInfoHash, len(result))
	}

	log.Infof("Prowlarr: Series search completed for '%s' across all indexers - returning %d torrents", name, len(result))
	return result, nil
}

func (j *Prowlarr) SearchMoviesTorrents(indexer *Indexer, name string) ([]*Torrent, error) {
	log.Infof("Prowlarr: Starting movie search for '%s' on indexer %s (ID: %d)", name, indexer.Name, indexer.ID)

	result := []*Torrent{}
	resp, err := j.client.
		R().
		SetQueryParam("query", name).
		SetQueryParam("categories", moviesCategory).
		SetQueryParam("type", "movie").
		SetQueryParam("limit", strconv.Itoa(DefaultSearchLimit)).
		SetQueryParam("indexerIds", strconv.Itoa(indexer.ID)).
		SetResult(&result).
		Get("/api/v1/search")

	if err != nil {
		log.Errorf("Prowlarr: Network error searching for movie '%s' on %s: %v", name, indexer.Name, err)
		return nil, err
	}

	log.Infof("Prowlarr: Movie search response from %s - Status: %d, Results: %d", indexer.Name, resp.StatusCode(), len(result))

	if resp.IsError() {
		log.Errorf("Prowlarr: HTTP error %d searching for movie '%s' on %s: %s", resp.StatusCode(), name, indexer.Name, string(resp.Body()))
		return nil, fmt.Errorf("error response from prowlarr: %v", resp.Error())
	}

	log.Infof("Prowlarr: Processing %d movie torrents from %s", len(result), indexer.Name)

	missingInfoHash := 0
	for _, torrent := range result {
		normaliseTorrent(torrent, j.apiURL)
		if torrent.InfoHash == "" {
			missingInfoHash++
		}
	}

	// Log InfoHash summary at debug level (normal occurrence, will be fetched if needed)
	if missingInfoHash > 0 {
		log.Debugf("Prowlarr: %d of %d torrents missing InfoHash (will be fetched if needed)", missingInfoHash, len(result))
	}

	log.Infof("Prowlarr: Movie search completed for '%s' on %s - returning %d torrents", name, indexer.Name, len(result))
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
		SetQueryParam("limit", strconv.Itoa(DefaultSearchLimit)).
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

	missingInfoHash := 0
	for _, torrent := range result {
		normaliseTorrent(torrent, j.apiURL)
		if torrent.InfoHash == "" {
			missingInfoHash++
		}
	}

	// Log InfoHash summary at debug level (normal occurrence, will be fetched if needed)
	if missingInfoHash > 0 {
		log.Debugf("Prowlarr: %d of %d torrents missing InfoHash (will be fetched if needed)", missingInfoHash, len(result))
	}

	log.Infof("Prowlarr: Series search completed for '%s' on %s - returning %d torrents", name, indexer.Name, len(result))
	return result, nil
}

func (j *Prowlarr) FetchInfoHash(torrent *Torrent) (*Torrent, error) {
	log.Debugf("Prowlarr.FetchInfoHash: title=%s, guid=%s", torrent.Title, torrent.Guid)
	if torrent.InfoHash != "" {
		log.Debugf("Prowlarr.FetchInfoHash: InfoHash already present: %s (skipping fetch)", torrent.InfoHash)
		return torrent, nil
	}
	log.Debugf("Prowlarr.FetchInfoHash: InfoHash missing, will fetch from magnetUri=%s or link=%s", torrent.MagnetUri, torrent.Link)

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
			log.Debugf("Prowlarr.FetchInfoHash: Extracted InfoHash from torrent file for '%s': %s", torrent.Title, torrent.InfoHash)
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
		log.Errorf("Prowlarr.FetchInfoHash: Failed to parse magnet URI for '%s': %v", torrent.Title, err)
		return torrent, err
	}
	torrent.InfoHash = strings.ToLower(magnet.InfoHashStr())
	log.Debugf("Prowlarr.FetchInfoHash: Successfully fetched InfoHash for '%s': %s", torrent.Title, torrent.InfoHash)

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

	// Handle ThePirateBay case where magnet link is in Guid
	if strings.HasPrefix(tor.Guid, "magnet") {
		tor.MagnetUri = tor.Guid
	}

	// Extract InfoHash from MagnetUri if missing but MagnetUri exists
	if tor.InfoHash == "" && tor.MagnetUri != "" && strings.HasPrefix(tor.MagnetUri, "magnet") {
		magnet, err := ParseMagnetUri(tor.MagnetUri)
		if err == nil {
			tor.InfoHash = strings.ToLower(magnet.InfoHashStr())
			log.Debugf("Prowlarr: Extracted InfoHash from MagnetUri for '%s': %s", tor.Title, tor.InfoHash)
		}
	}

	// Validate and fix MagnetUri format
	if !strings.HasPrefix(tor.MagnetUri, "magnet") {
		if tor.Link == "" {
			tor.Link = tor.MagnetUri
		} else if tor.MagnetUri != "" {
			log.Debugf("Prowlarr: Invalid magnet URI format for '%s', clearing: %v", tor.Title, tor.MagnetUri)
			tor.MagnetUri = ""
		}
	}
}
