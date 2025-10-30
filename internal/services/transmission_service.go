package services

import (
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/gofiber/fiber/v2"
	"gitlab.com/dx616b/streamx/internal/config"
	log "gitlab.com/dx616b/streamx/internal/logging"
)

// TransmissionService handles all Transmission RPC interactions
type TransmissionService struct {
	// Settings sync state
	syncMutex  sync.RWMutex
	lastSync   time.Time
	synced     bool
	url        string
	username   string
	password   string
	ratioLimit string
	idleLimit  string

	// HTTP client for requests (reused to prevent resource leaks)
	httpClient *http.Client

	// Download configuration
	downloadConfig *config.DownloadConfig

	// persistence
	persistMutex sync.Mutex
}

// TransmissionConfig holds configuration for Transmission
type TransmissionConfig struct {
	URL             string
	Username        string
	Password        string
	RatioLimit      string
	IdleLimit       string
	EnableDownloads bool
}

// TransmissionTorrent represents a torrent in Transmission
type TransmissionTorrent struct {
	ID          int     `json:"id"`
	Name        string  `json:"name"`
	Status      int     `json:"status"`
	DoneDate    int64   `json:"doneDate"`
	DownloadDir string  `json:"downloadDir"`
	HashString  string  `json:"hashString"`
	IsFinished  bool    `json:"isFinished"`
	PercentDone float64 `json:"percentDone"`
	UploadRatio float64 `json:"uploadRatio"`
}

// TransmissionResponse represents a Transmission RPC response
type TransmissionResponse struct {
	Arguments map[string]interface{} `json:"arguments"`
	Result    string                 `json:"result"`
	Tag       int                    `json:"tag"`
}

// NewTransmissionService creates a new Transmission service instance
func NewTransmissionService() *TransmissionService {
	transmissionConfig := &TransmissionConfig{
		URL:        getEnvOrDefault("TRANSMISSION_URL", "http://transmission:9091/transmission/rpc"),
		Username:   os.Getenv("TRANSMISSION_USER"),
		Password:   os.Getenv("TRANSMISSION_PASS"),
		RatioLimit: os.Getenv("SEED_RATIO_LIMIT"),
		IdleLimit:  os.Getenv("SEED_IDLE_LIMIT_MINUTES"),
	}

	return &TransmissionService{
		url:            transmissionConfig.URL,
		username:       transmissionConfig.Username,
		password:       transmissionConfig.Password,
		ratioLimit:     transmissionConfig.RatioLimit,
		idleLimit:      transmissionConfig.IdleLimit,
		httpClient:     &http.Client{Timeout: 30 * time.Second}, // Reuse HTTP client to prevent resource leaks
		downloadConfig: config.NewDownloadConfig(),
	}
}

// UpdateConnection updates the Transmission RPC connection parameters at runtime
func (ts *TransmissionService) UpdateConnection(url, username, password string) {
	if url != "" {
		ts.url = url
	}
	if username != "" {
		ts.username = username
	}
	if password != "" {
		ts.password = password
	}
	log.Infof("TransmissionService: Connection updated - url=%s, username_set=%t", ts.url, ts.username != "")
}

// GetURL returns the configured Transmission URL
func (ts *TransmissionService) GetURL() string {
	return ts.url
}

// SetSeedingLimits updates seed ratio and idle seeding limits (as strings) and does not immediately sync
func (ts *TransmissionService) SetSeedingLimits(ratioLimit, idleLimit string) {
	if ratioLimit != "" {
		ts.ratioLimit = ratioLimit
	}
	if idleLimit != "" {
		ts.idleLimit = idleLimit
	}
	log.Infof("TransmissionService: Seeding limits updated (ratio=%s, idle=%s)", ts.ratioLimit, ts.idleLimit)
}

// GetRatioLimit returns the current seed ratio limit as a string
func (ts *TransmissionService) GetRatioLimit() string {
	return ts.ratioLimit
}

// GetIdleLimit returns the current idle seeding limit as a string
func (ts *TransmissionService) GetIdleLimit() string {
	return ts.idleLimit
}

// getEnvOrDefault returns environment variable value or default
func getEnvOrDefault(key, defaultValue string) string {
	if value := os.Getenv(key); value != "" {
		return value
	}
	return defaultValue
}

// SendTorrentWithTags sends a magnet URL to Transmission for downloading if it matches download tags
func (ts *TransmissionService) SendTorrentWithTags(magnetURL, name string, indexerTags []string) error {
	log.Infof("TransmissionService.SendTorrentWithTags: name=%s, indexerTags=%v", name, indexerTags)
	// Check if torrent should be downloaded based on tags
	log.Debugf("TransmissionService: Checking download eligibility for %s with indexer tags: %v", name, indexerTags)

	if !ts.downloadConfig.ShouldDownload(indexerTags) {
		log.Debugf("Skipping download of %s - doesn't match download tags (indexer tags: %v)", name, indexerTags)
		log.Infof("TransmissionService: Download SKIPPED for %s - tag filtering rejected it", name)
		return fmt.Errorf("download skipped due to tag filtering")
	}

	log.Infof("TransmissionService: Download APPROVED for %s - proceeding with download", name)
	// Proceed with download
	return ts.SendTorrent(magnetURL, name)
}

// SendTorrent sends a magnet URL to Transmission for downloading
func (ts *TransmissionService) SendTorrent(magnetURL, name string) error {
	log.Infof("TransmissionService.SendTorrent: name=%s", name)
	if !ts.isEnabled() {
		log.Debugf("Transmission disabled: ENABLE_DOWNLOADS not set to true")
		return fmt.Errorf("transmission disabled")
	}

	// Retry sending to Transmission (it might be starting up)
	for i := 0; i < 3; i++ {
		err := ts.sendToTransmission(magnetURL)
		if err == nil {
			log.Debugf("Successfully sent torrent to Transmission: %s", name)
			return nil
		}

		log.Warnf("Transmission attempt %d failed, retrying in 5s: %v", i+1, err)
		time.Sleep(5 * time.Second)
	}

	log.Errorf("Failed to send torrent to Transmission after 3 attempts")
	return fmt.Errorf("failed to send torrent to transmission after 3 attempts")
}

// UpdateDownloadConfig updates the download tag configuration
func (ts *TransmissionService) UpdateDownloadConfig(enabled bool, tags []string, mode string) {
	ts.downloadConfig.UpdateConfig(enabled, tags, mode)
	log.Debugf("Updated download config: enabled=%v, tags=%v, mode=%s", enabled, tags, mode)
	// Persist to YAML
	ts.persistDownloadConfig()
}

// GetDownloadConfig returns the current download configuration
func (ts *TransmissionService) GetDownloadConfig() (bool, []string, string) {
	return ts.downloadConfig.GetConfig()
}

// GetDownloadConfigJSON returns the download configuration as JSON
func (ts *TransmissionService) GetDownloadConfigJSON() ([]byte, error) {
	return ts.downloadConfig.ToJSON()
}

// IsTagFilteringEnabled checks if tag filtering is currently enabled
func (ts *TransmissionService) IsTagFilteringEnabled() bool {
	enabled, _, _ := ts.downloadConfig.GetConfig()
	return enabled
}

// DownloadsEnabled reports whether downloads are allowed through Transmission.
func (ts *TransmissionService) DownloadsEnabled() bool {
	return ts.isEnabled()
}

// persistDownloadConfig writes the current download config to YAML downloads section
func (ts *TransmissionService) persistDownloadConfig() {
	ts.persistMutex.Lock()
	defer ts.persistMutex.Unlock()
	path := config.GetConfigFilePath()
	cfg, err := config.LoadConfig(path)
	if err != nil {
		log.Warnf("TransmissionService: failed to load config for persisting downloads: %v", err)
		cfg = config.Config{}
	}
	if cfg == nil {
		cfg = config.Config{}
	}
	// ensure downloads section
	downloads, _ := cfg["downloads"].(map[string]interface{})
	if downloads == nil {
		downloads = map[string]interface{}{}
	}
	enabled, tags, mode := ts.downloadConfig.GetConfig()
	downloads["enabled"] = enabled
	downloads["mode"] = mode
	// join tags as comma string for compact YAML
	if len(tags) > 0 {
		// sanitize and dedupe lightly
		var clean []string
		seen := map[string]bool{}
		for _, t := range tags {
			t = strings.TrimSpace(t)
			if t == "" || seen[strings.ToLower(t)] {
				continue
			}
			seen[strings.ToLower(t)] = true
			clean = append(clean, t)
		}
		downloads["tags"] = strings.Join(clean, ",")
	} else {
		downloads["tags"] = ""
	}
	cfg["downloads"] = downloads
	if err := config.SaveConfig(path, cfg); err != nil {
		log.Warnf("TransmissionService: failed to persist downloads config: %v", err)
	} else {
		log.Infof("TransmissionService: persisted downloads config to %s", path)
	}
}

// GetDownloadTags returns the current download tags
func (ts *TransmissionService) GetDownloadTags() []string {
	_, tags, _ := ts.downloadConfig.GetConfig()
	return tags
}

// sendToTransmission sends a magnet URL to Transmission via RPC
func (ts *TransmissionService) sendToTransmission(magnetURL string) error {
	// Transmission RPC request with configurable seeding
	requestBody := map[string]interface{}{
		"method": "torrent-add",
		"arguments": map[string]interface{}{
			"filename": magnetURL,
			"paused":   false,
		},
		"tag": 1,
	}

	jsonData, err := json.Marshal(requestBody)
	if err != nil {
		return fmt.Errorf("failed to marshal transmission request: %w", err)
	}

	// Make HTTP request to Transmission
	req, err := http.NewRequest("POST", ts.url, strings.NewReader(string(jsonData)))
	if err != nil {
		return fmt.Errorf("failed to create transmission request: %w", err)
	}

	req.Header.Set("Content-Type", "application/json")

	// Add authentication if configured
	if ts.username != "" {
		req.SetBasicAuth(ts.username, ts.password)
	}

	resp, err := ts.httpClient.Do(req)
	if err != nil {
		return fmt.Errorf("failed to send request to transmission: %w", err)
	}
	defer resp.Body.Close()

	// Check if we need to handle session ID (Transmission CSRF protection)
	if resp.StatusCode == 409 {
		sessionID := resp.Header.Get("X-Transmission-Session-Id")
		if sessionID != "" {
			// Retry with session ID
			req, err = http.NewRequest("POST", ts.url, strings.NewReader(string(jsonData)))
			if err != nil {
				return fmt.Errorf("failed to create retry request: %w", err)
			}
			req.Header.Set("Content-Type", "application/json")
			req.Header.Set("X-Transmission-Session-Id", sessionID)

			if ts.username != "" {
				req.SetBasicAuth(ts.username, ts.password)
			}

			resp, err = ts.httpClient.Do(req)
			if err != nil {
				return fmt.Errorf("failed to send retry request: %w", err)
			}
			defer resp.Body.Close()
		}
	}

	if resp.StatusCode != 200 {
		return fmt.Errorf("transmission returned status %d", resp.StatusCode)
	}

	return nil
}

// SyncSettings updates Transmission settings to match environment variables
func (ts *TransmissionService) SyncSettings() error {
	if !ts.isEnabled() {
		log.Debugf("Transmission sync skipped: ENABLE_DOWNLOADS not set to true")
		return nil
	}

	// Check if we need to sync (avoid frequent syncing)
	ts.syncMutex.RLock()
	if ts.synced && time.Since(ts.lastSync) < time.Hour {
		ts.syncMutex.RUnlock()
		log.Debugf("Transmission sync skipped: Settings were synced %v ago", time.Since(ts.lastSync))
		return nil
	}
	ts.syncMutex.RUnlock()

	log.Debugf("Transmission sync: Connecting to %s", ts.url)

	// Build settings map from environment variables
	settings := make(map[string]interface{})

	// Handle seed ratio limit
	if ts.ratioLimit != "" {
		if ratio, err := strconv.ParseFloat(ts.ratioLimit, 64); err == nil {
			settings["seedRatioLimit"] = ratio
			settings["seedRatioLimited"] = true
			log.Infof("Transmission sync: Setting seed ratio limit to %.1f", ratio)
		} else {
			log.Warnf("Transmission sync: Invalid SEED_RATIO_LIMIT value: %s", ts.ratioLimit)
		}
	}

	// Handle idle seeding limit
	if ts.idleLimit != "" {
		if idle, err := strconv.Atoi(ts.idleLimit); err == nil {
			settings["idle-seeding-limit"] = idle
			settings["idle-seeding-limit-enabled"] = true
			log.Infof("Transmission sync: Setting idle seeding limit to %d minutes", idle)
		} else {
			log.Warnf("Transmission sync: Invalid SEED_IDLE_LIMIT_MINUTES value: %s", ts.idleLimit)
		}
	}

	if len(settings) == 0 {
		log.Infof("Transmission sync: No settings to apply (no environment variables set)")
		return nil
	}

	log.Infof("Transmission sync: Applying %d settings: %v", len(settings), settings)

	// Transmission RPC request to update session settings
	requestBody := map[string]interface{}{
		"method":    "session-set",
		"arguments": settings,
		"tag":       2,
	}

	jsonData, err := json.Marshal(requestBody)
	if err != nil {
		return fmt.Errorf("failed to marshal transmission settings request: %w", err)
	}

	req, err := http.NewRequest("POST", ts.url, strings.NewReader(string(jsonData)))
	if err != nil {
		return fmt.Errorf("failed to create transmission settings request: %w", err)
	}

	req.Header.Set("Content-Type", "application/json")

	// Add authentication if configured
	if ts.username != "" {
		log.Infof("Transmission sync: Using authentication for user '%s'", ts.username)
		req.SetBasicAuth(ts.username, ts.password)
	} else {
		log.Infof("Transmission sync: No authentication credentials provided")
	}

	log.Infof("Transmission sync: Sending session-set request...")

	resp, err := ts.httpClient.Do(req)
	if err != nil {
		return fmt.Errorf("network error connecting to Transmission: %w", err)
	}
	defer resp.Body.Close()

	log.Infof("Transmission sync: Received response with status %d", resp.StatusCode)

	// Handle Transmission CSRF protection
	if resp.StatusCode == 409 {
		sessionID := resp.Header.Get("X-Transmission-Session-Id")
		if sessionID != "" {
			log.Infof("Transmission sync: Received CSRF challenge, retrying with session ID")
			req, _ = http.NewRequest("POST", ts.url, strings.NewReader(string(jsonData)))
			req.Header.Set("Content-Type", "application/json")
			req.Header.Set("X-Transmission-Session-Id", sessionID)

			if ts.username != "" {
				password := os.Getenv("TRANSMISSION_PASS")
				req.SetBasicAuth(ts.username, password)
			}

			resp, err = ts.httpClient.Do(req)
			if err != nil {
				return fmt.Errorf("failed to retry transmission settings request: %w", err)
			}
			defer resp.Body.Close()

			log.Infof("Transmission sync: Retry response status %d", resp.StatusCode)
		} else {
			log.Errorf("Transmission sync: Received 409 but no session ID in response")
		}
	}

	if resp.StatusCode != 200 {
		body := make([]byte, 1024)
		resp.Body.Read(body)
		return fmt.Errorf("transmission returned status %d for session-set, body: %s", resp.StatusCode, string(body))
	}

	// Log successful response
	body := make([]byte, 1024)
	resp.Body.Read(body)
	log.Infof("Transmission sync: Response body: %s", string(body))

	log.Infof("Transmission sync: Successfully applied settings: %v", settings)

	// Update sync state
	ts.syncMutex.Lock()
	ts.synced = true
	ts.lastSync = time.Now()
	ts.syncMutex.Unlock()

	return nil
}

// ForceSyncSettings forces a sync regardless of last sync time
func (ts *TransmissionService) ForceSyncSettings() error {
	ts.syncMutex.Lock()
	ts.synced = false // Reset sync state to force sync
	ts.syncMutex.Unlock()

	return ts.SyncSettings()
}

// StartSettingsSync continuously attempts to sync Transmission settings until successful
func (ts *TransmissionService) StartSettingsSync() {
	if !ts.isEnabled() {
		log.Infof("Transmission settings sync service disabled (ENABLE_DOWNLOADS not set to true)")
		return
	}

	log.Infof("Transmission settings sync service: Starting background sync service")

	ratioLimit := os.Getenv("SEED_RATIO_LIMIT")
	idleLimit := os.Getenv("SEED_IDLE_LIMIT_MINUTES")

	log.Infof("Transmission settings sync service: Environment config - URL: %s, SEED_RATIO_LIMIT: %s, SEED_IDLE_LIMIT_MINUTES: %s",
		ts.url, ratioLimit, idleLimit)

	// Try initial sync
	log.Infof("Transmission settings sync service: Attempting initial sync...")
	if err := ts.SyncSettings(); err == nil {
		log.Infof("Transmission settings sync service: Initial sync successful, service complete")
		return
	} else {
		log.Warnf("Transmission settings sync service: Initial sync failed, will retry: %v", err)
	}

	// Retry with exponential backoff
	retryCount := 0
	maxRetries := 10
	retryDelay := 30 * time.Second

	for retryCount < maxRetries {
		retryCount++
		log.Infof("Transmission settings sync service: Retry attempt %d/10...", retryCount)

		if err := ts.SyncSettings(); err != nil {
			log.Warnf("Transmission settings sync service: Attempt %d failed: %v", retryCount, err)
		} else {
			log.Infof("Transmission settings sync service: Successfully synced after %d attempts, service complete", retryCount)
			return
		}

		if retryCount == maxRetries {
			log.Errorf("Transmission settings sync service: Giving up after 10 attempts (5 minutes). Please check Transmission configuration.")
			return
		}

		time.Sleep(retryDelay)
	}
}

// GetTorrents retrieves all torrents from Transmission
func (ts *TransmissionService) GetTorrents() ([]TransmissionTorrent, error) {
	log.Info("TransmissionService.GetTorrents called")
	if !ts.isEnabled() {
		return nil, fmt.Errorf("transmission disabled")
	}

	requestBody := map[string]interface{}{
		"method": "torrent-get",
		"arguments": map[string]interface{}{
			"fields": []string{"id", "name", "status", "doneDate", "downloadDir", "hashString", "isFinished", "percentDone", "uploadRatio"},
		},
		"tag": 3,
	}

	jsonData, err := json.Marshal(requestBody)
	if err != nil {
		return nil, fmt.Errorf("failed to marshal transmission request: %w", err)
	}

	req, err := http.NewRequest("POST", ts.url, strings.NewReader(string(jsonData)))
	if err != nil {
		return nil, fmt.Errorf("failed to create transmission request: %w", err)
	}

	req.Header.Set("Content-Type", "application/json")

	if ts.username != "" {
		req.SetBasicAuth(ts.username, ts.password)
	}

	resp, err := ts.httpClient.Do(req)
	if err != nil {
		log.Errorf("Failed to get torrents from Transmission: %v", err)
		return nil, fmt.Errorf("failed to get torrents from transmission: %w", err)
	}
	defer resp.Body.Close()

	// Handle CSRF protection
	if resp.StatusCode == 409 {
		sessionID := resp.Header.Get("X-Transmission-Session-Id")
		if sessionID != "" {
			req, _ = http.NewRequest("POST", ts.url, strings.NewReader(string(jsonData)))
			req.Header.Set("Content-Type", "application/json")
			req.Header.Set("X-Transmission-Session-Id", sessionID)

			if ts.username != "" {
				req.SetBasicAuth(ts.username, ts.password)
			}

			resp, err = ts.httpClient.Do(req)
			if err != nil {
				return nil, fmt.Errorf("failed to retry transmission request: %w", err)
			}
			defer resp.Body.Close()
		}
	}

	if resp.StatusCode != 200 {
		return nil, fmt.Errorf("transmission returned status %d for torrent-get", resp.StatusCode)
	}

	var response TransmissionResponse
	if err := json.NewDecoder(resp.Body).Decode(&response); err != nil {
		return nil, fmt.Errorf("failed to decode transmission response: %w", err)
	}

	if response.Result != "success" {
		return nil, fmt.Errorf("transmission returned error: %s", response.Result)
	}

	torrents := make([]TransmissionTorrent, 0)
	if torrentsData, ok := response.Arguments["torrents"].([]interface{}); ok {
		for _, torrentData := range torrentsData {
			if torrentMap, ok := torrentData.(map[string]interface{}); ok {
				torrent := TransmissionTorrent{}

				if id, ok := torrentMap["id"].(float64); ok {
					torrent.ID = int(id)
				}
				if name, ok := torrentMap["name"].(string); ok {
					torrent.Name = name
				}
				if status, ok := torrentMap["status"].(float64); ok {
					torrent.Status = int(status)
				}
				if doneDate, ok := torrentMap["doneDate"].(float64); ok {
					torrent.DoneDate = int64(doneDate)
				}
				if downloadDir, ok := torrentMap["downloadDir"].(string); ok {
					torrent.DownloadDir = downloadDir
				}
				if hashString, ok := torrentMap["hashString"].(string); ok {
					torrent.HashString = hashString
				}
				if isFinished, ok := torrentMap["isFinished"].(bool); ok {
					torrent.IsFinished = isFinished
				}
				if percentDone, ok := torrentMap["percentDone"].(float64); ok {
					torrent.PercentDone = percentDone
				}
				if uploadRatio, ok := torrentMap["uploadRatio"].(float64); ok {
					torrent.UploadRatio = uploadRatio
				}

				torrents = append(torrents, torrent)
			}
		}
	}

	return torrents, nil
}

// DeleteTorrents removes torrents and their data from Transmission
func (ts *TransmissionService) DeleteTorrents(torrentIDs []int, deleteData bool) error {
	if !ts.isEnabled() {
		return fmt.Errorf("transmission disabled")
	}

	requestBody := map[string]interface{}{
		"method": "torrent-remove",
		"arguments": map[string]interface{}{
			"ids":               torrentIDs,
			"delete-local-data": deleteData,
		},
		"tag": 4,
	}

	jsonData, err := json.Marshal(requestBody)
	if err != nil {
		return fmt.Errorf("failed to marshal transmission request: %w", err)
	}

	req, err := http.NewRequest("POST", ts.url, strings.NewReader(string(jsonData)))
	if err != nil {
		return fmt.Errorf("failed to create transmission request: %w", err)
	}

	req.Header.Set("Content-Type", "application/json")

	if ts.username != "" {
		req.SetBasicAuth(ts.username, ts.password)
	}

	resp, err := ts.httpClient.Do(req)
	if err != nil {
		log.Errorf("Failed to delete torrents from Transmission: %v", err)
		return fmt.Errorf("failed to delete torrents from transmission: %w", err)
	}
	defer resp.Body.Close()

	// Handle CSRF protection
	if resp.StatusCode == 409 {
		sessionID := resp.Header.Get("X-Transmission-Session-Id")
		if sessionID != "" {
			req, _ = http.NewRequest("POST", ts.url, strings.NewReader(string(jsonData)))
			req.Header.Set("Content-Type", "application/json")
			req.Header.Set("X-Transmission-Session-Id", sessionID)

			if ts.username != "" {
				req.SetBasicAuth(ts.username, ts.password)
			}

			resp, err = ts.httpClient.Do(req)
			if err != nil {
				return fmt.Errorf("failed to retry transmission request: %w", err)
			}
			defer resp.Body.Close()
		}
	}

	if resp.StatusCode != 200 {
		body := make([]byte, 1024)
		resp.Body.Read(body)
		log.Errorf("Transmission returned status %d for torrent-remove", resp.StatusCode)
		return fmt.Errorf("transmission returned status %d for torrent-remove, body: %s", resp.StatusCode, string(body))
	}

	return nil
}

// isEnabled checks if Transmission is enabled
func (ts *TransmissionService) isEnabled() bool {
	// Prefer runtime persisted download config (from YAML/UI). Fallback to env var for startup.
	enabled, _, _ := ts.downloadConfig.GetConfig()
	if enabled {
		return true
	}
	return os.Getenv("ENABLE_DOWNLOADS") == "true"
}

// HandleTransmissionDebug provides debug information about Transmission
func (ts *TransmissionService) HandleTransmissionDebug(c *fiber.Ctx) error {
	if !ts.isEnabled() {
		return c.JSON(fiber.Map{
			"enabled": false,
			"message": "Transmission disabled - ENABLE_DOWNLOADS not set to true",
		})
	}

	// Get torrents from Transmission
	torrents, err := ts.GetTorrents()
	if err != nil {
		return c.Status(500).JSON(fiber.Map{
			"enabled": true,
			"error":   fmt.Sprintf("Failed to get torrents: %v", err),
		})
	}

	// Calculate statistics
	var totalTorrents, finishedTorrents, seedingTorrents int
	var totalUploadRatio float64

	for _, torrent := range torrents {
		totalTorrents++
		if torrent.IsFinished {
			finishedTorrents++
		}
		if torrent.Status == 6 { // Seeding status
			seedingTorrents++
		}
		totalUploadRatio += torrent.UploadRatio
	}

	avgUploadRatio := 0.0
	if totalTorrents > 0 {
		avgUploadRatio = totalUploadRatio / float64(totalTorrents)
	}

	return c.JSON(fiber.Map{
		"enabled":       true,
		"url":           ts.url,
		"authenticated": ts.username != "",
		"username":      ts.username,
		"ratio_limit":   ts.ratioLimit,
		"idle_limit":    ts.idleLimit,
		"last_sync":     ts.lastSync,
		"synced":        ts.synced,
		"statistics": fiber.Map{
			"total_torrents":    totalTorrents,
			"finished_torrents": finishedTorrents,
			"seeding_torrents":  seedingTorrents,
			"avg_upload_ratio":  avgUploadRatio,
		},
		"torrents":  torrents,
		"timestamp": time.Now().Unix(),
	})
}
