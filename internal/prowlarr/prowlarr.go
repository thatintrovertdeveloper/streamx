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

func (j *Prowlarr) GetAllTags() ([]*Tag, error) {
	log.Info("Prowlarr.GetAllTags called")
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

	if resp.IsError() {
		log.Errorf("HTTP error %d getting tags from Prowlarr: %s", resp.StatusCode(), string(resp.Body()))
		return nil, fmt.Errorf("HTTP error %d: %s", resp.StatusCode(), string(resp.Body()))
	}

	log.Infof("Successfully loaded %d tags from Prowlarr", len(result))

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
		SetQueryParam("limit", "100").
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

	for i, torrent := range result {
		infoHashBefore := torrent.InfoHash != ""
		normaliseTorrent(torrent, j.apiURL)
		// Log InfoHash status - only log if it changed or if we need FetchInfoHash
		if torrent.InfoHash != "" {
			if !infoHashBefore {
				log.Infof("Prowlarr: Torrent %d/%d '%s' - InfoHash extracted during normalization: %s", i+1, len(result), torrent.Title, torrent.InfoHash)
			} else {
				log.Debugf("Prowlarr: Torrent %d/%d '%s' - InfoHash from search response: %s", i+1, len(result), torrent.Title, torrent.InfoHash)
			}
		} else {
			log.Infof("Prowlarr: Torrent %d/%d '%s' - InfoHash NOT available (will need FetchInfoHash)", i+1, len(result), torrent.Title)
		}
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

	for i, torrent := range result {
		infoHashBefore := torrent.InfoHash != ""
		normaliseTorrent(torrent, j.apiURL)
		// Log InfoHash status - only log if it changed or if we need FetchInfoHash
		if torrent.InfoHash != "" {
			if !infoHashBefore {
				log.Infof("Prowlarr: Torrent %d/%d '%s' - InfoHash extracted during normalization: %s", i+1, len(result), torrent.Title, torrent.InfoHash)
			} else {
				log.Debugf("Prowlarr: Torrent %d/%d '%s' - InfoHash from search response: %s", i+1, len(result), torrent.Title, torrent.InfoHash)
			}
		} else {
			log.Infof("Prowlarr: Torrent %d/%d '%s' - InfoHash NOT available (will need FetchInfoHash)", i+1, len(result), torrent.Title)
		}
	}

	log.Infof("Prowlarr: Season search completed for '%s' on %s - returning %d torrents", searchQuery, indexer.Name, len(result))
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
		SetQueryParam("limit", "100").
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

	for i, torrent := range result {
		infoHashBefore := torrent.InfoHash != ""
		normaliseTorrent(torrent, j.apiURL)
		// Log InfoHash status - only log if it changed or if we need FetchInfoHash
		if torrent.InfoHash != "" {
			if !infoHashBefore {
				log.Infof("Prowlarr: Torrent %d/%d '%s' - InfoHash extracted during normalization: %s", i+1, len(result), torrent.Title, torrent.InfoHash)
			} else {
				log.Debugf("Prowlarr: Torrent %d/%d '%s' - InfoHash from search response: %s", i+1, len(result), torrent.Title, torrent.InfoHash)
			}
		} else {
			log.Infof("Prowlarr: Torrent %d/%d '%s' - InfoHash NOT available (will need FetchInfoHash)", i+1, len(result), torrent.Title)
		}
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
		SetQueryParam("limit", "100").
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

	for i, torrent := range result {
		infoHashBefore := torrent.InfoHash != ""
		normaliseTorrent(torrent, j.apiURL)
		// Log InfoHash status - only log if it changed or if we need FetchInfoHash
		if torrent.InfoHash != "" {
			if !infoHashBefore {
				log.Infof("Prowlarr: Torrent %d/%d '%s' - InfoHash extracted during normalization: %s", i+1, len(result), torrent.Title, torrent.InfoHash)
			} else {
				log.Debugf("Prowlarr: Torrent %d/%d '%s' - InfoHash from search response: %s", i+1, len(result), torrent.Title, torrent.InfoHash)
			}
		} else {
			log.Infof("Prowlarr: Torrent %d/%d '%s' - InfoHash NOT available (will need FetchInfoHash)", i+1, len(result), torrent.Title)
		}
	}

	log.Infof("Prowlarr: Series search completed for '%s' on %s - returning %d torrents", name, indexer.Name, len(result))
	return result, nil
}

// SearchMoviesByTags searches for movies across all indexers with specified tags
func (j *Prowlarr) SearchMoviesByTags(name string, tags []int) ([]*Torrent, error) {
	log.Infof("Prowlarr: Starting movie search for '%s' with tags %v", name, tags)

	result := []*Torrent{}
	req := j.client.R().
		SetQueryParam("query", name).
		SetQueryParam("categories", moviesCategory).
		SetQueryParam("type", "movie").
		SetQueryParam("limit", "1000"). // Increase limit to get more results, filtering will handle quality
		SetResult(&result)

	// Add tags if specified
	if len(tags) > 0 {
		var tagStrings []string
		for _, tag := range tags {
			tagStrings = append(tagStrings, strconv.Itoa(tag))
		}
		req.SetQueryParam("tags", strings.Join(tagStrings, ","))
		log.Infof("Prowlarr: Using tags filter: %v", tags)
	} else {
		log.Infof("Prowlarr: No tags specified, searching all enabled indexers")
	}

	resp, err := req.Get("/api/v1/search")
	if err != nil {
		log.Errorf("Prowlarr: Network error searching for '%s': %v", name, err)
		return nil, err
	}

	log.Infof("Prowlarr: Search response - Status: %d, Results: %d", resp.StatusCode(), len(result))

	if resp.IsError() {
		log.Errorf("Prowlarr: HTTP error %d searching for '%s': %s", resp.StatusCode(), name, string(resp.Body()))
		return nil, fmt.Errorf("error response from prowlarr: %v", resp.Error())
	}

	log.Infof("Prowlarr: Processing %d torrents from tag-filtered search", len(result))

	for i, torrent := range result {
		infoHashBefore := torrent.InfoHash != ""
		normaliseTorrent(torrent, j.apiURL)
		// Log InfoHash status - only log if it changed or if we need FetchInfoHash
		if torrent.InfoHash != "" {
			if !infoHashBefore {
				log.Infof("Prowlarr: Torrent %d/%d '%s' - InfoHash extracted during normalization: %s", i+1, len(result), torrent.Title, torrent.InfoHash)
			} else {
				log.Debugf("Prowlarr: Torrent %d/%d '%s' - InfoHash from search response: %s", i+1, len(result), torrent.Title, torrent.InfoHash)
			}
		} else {
			log.Infof("Prowlarr: Torrent %d/%d '%s' - InfoHash NOT available (will need FetchInfoHash)", i+1, len(result), torrent.Title)
		}
	}

	log.Infof("Prowlarr: Movie search completed for '%s' - returning %d torrents", name, len(result))
	return result, nil
}

// SearchSeriesByTags searches for series across all indexers with specified tags
func (j *Prowlarr) SearchSeriesByTags(name string, tags []int) ([]*Torrent, error) {
	log.Infof("Prowlarr: Starting series search for '%s' with tags %v", name, tags)

	result := []*Torrent{}
	req := j.client.R().
		SetQueryParam("query", name).
		SetQueryParam("categories", tvCategory).
		SetQueryParam("type", "tvsearch").
		SetQueryParam("limit", "1000"). // Increase limit to get more results, filtering will handle quality
		SetResult(&result)

	// Add tags if specified
	if len(tags) > 0 {
		var tagStrings []string
		for _, tag := range tags {
			tagStrings = append(tagStrings, strconv.Itoa(tag))
		}
		req.SetQueryParam("tags", strings.Join(tagStrings, ","))
		log.Infof("Prowlarr: Using tags filter: %v", tags)
	} else {
		log.Infof("Prowlarr: No tags specified, searching all enabled indexers")
	}

	resp, err := req.Get("/api/v1/search")
	if err != nil {
		log.Errorf("Prowlarr: Network error searching for '%s': %v", name, err)
		return nil, err
	}

	log.Infof("Prowlarr: Search response - Status: %d, Results: %d", resp.StatusCode(), len(result))

	if resp.IsError() {
		log.Errorf("Prowlarr: HTTP error %d searching for '%s': %s", resp.StatusCode(), name, string(resp.Body()))
		return nil, fmt.Errorf("error response from prowlarr: %v", resp.Error())
	}

	log.Infof("Prowlarr: Processing %d torrents from tag-filtered search", len(result))

	for i, torrent := range result {
		infoHashBefore := torrent.InfoHash != ""
		normaliseTorrent(torrent, j.apiURL)
		// Log InfoHash status - only log if it changed or if we need FetchInfoHash
		if torrent.InfoHash != "" {
			if !infoHashBefore {
				log.Infof("Prowlarr: Torrent %d/%d '%s' - InfoHash extracted during normalization: %s", i+1, len(result), torrent.Title, torrent.InfoHash)
			} else {
				log.Debugf("Prowlarr: Torrent %d/%d '%s' - InfoHash from search response: %s", i+1, len(result), torrent.Title, torrent.InfoHash)
			}
		} else {
			log.Infof("Prowlarr: Torrent %d/%d '%s' - InfoHash NOT available (will need FetchInfoHash)", i+1, len(result), torrent.Title)
		}
	}

	log.Infof("Prowlarr: Series search completed for '%s' - returning %d torrents", name, len(result))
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
