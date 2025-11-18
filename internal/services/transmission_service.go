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
}

// TransmissionConfig holds configuration for Transmission
type TransmissionConfig struct {
	URL        string
	Username   string
	Password   string
	RatioLimit string
	IdleLimit  string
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
		url:        transmissionConfig.URL,
		username:   transmissionConfig.Username,
		password:   transmissionConfig.Password,
		ratioLimit: transmissionConfig.RatioLimit,
		idleLimit:  transmissionConfig.IdleLimit,
		httpClient: &http.Client{Timeout: 30 * time.Second}, // Reuse HTTP client to prevent resource leaks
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
		log.Debugf("TransmissionService: Password updated (length: %d)", len(ts.password))
	} else if username != "" {
		log.Warnf("TransmissionService: Username set but password is empty - authentication may fail")
	}
	log.Infof("TransmissionService: Connection updated - url=%s, username=%s, password_set=%t", 
		ts.url, ts.username, ts.password != "")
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

// SendTorrentWithTags sends a magnet URL to Transmission for downloading (tag filtering removed)
// Kept for backward compatibility - now just calls SendTorrent
func (ts *TransmissionService) SendTorrentWithTags(magnetURL, name string, indexerTags []string) error {
	log.Infof("TransmissionService.SendTorrentWithTags: name=%s", name)
	// Download tag filtering removed - all downloads allowed if Transmission is configured
	return ts.SendTorrent(magnetURL, name)
}

// SendTorrent sends a magnet URL to Transmission for downloading
func (ts *TransmissionService) SendTorrent(magnetURL, name string) error {
	log.Infof("TransmissionService.SendTorrent: name=%s", name)
	
	// Only check if Transmission URL is configured
	if ts.url == "" {
		log.Debugf("Transmission URL not configured")
		return fmt.Errorf("transmission not configured")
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
		log.Debugf("Transmission sync skipped: Transmission URL not configured")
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
	
	// Log authentication status for debugging
	if ts.username == "" && ts.password == "" {
		log.Debugf("Transmission sync: No credentials configured (TRANSMISSION_USER and TRANSMISSION_PASS not set)")
	} else if ts.username != "" && ts.password == "" {
		log.Warnf("Transmission sync: Username set but password is empty - authentication may fail")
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

			// Use stored password, not environment variable (password may have been updated via UpdateConnection)
			if ts.username != "" {
				req.SetBasicAuth(ts.username, ts.password)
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
		log.Infof("Transmission settings sync service disabled (Transmission URL not configured)")
		return
	}

	log.Infof("Transmission settings sync service: Starting background sync service")

	// Use stored values (from YAML or environment) instead of reading env vars again
	ratioLimit := ts.ratioLimit
	idleLimit := ts.idleLimit

	log.Infof("Transmission settings sync service: Config - URL: %s, Username: %s, RatioLimit: %s, IdleLimit: %s",
		ts.url, ts.username, ratioLimit, idleLimit)
	
	if ts.username != "" {
		if ts.password == "" {
			log.Warnf("Transmission settings sync service: Username is set but password is empty - authentication will fail")
		} else {
			log.Debugf("Transmission settings sync service: Password is configured (length: %d)", len(ts.password))
		}
	} else {
		log.Debugf("Transmission settings sync service: No authentication configured")
	}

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

// isEnabled checks if Transmission is configured (URL is set)
func (ts *TransmissionService) isEnabled() bool {
	return ts.url != ""
}

// HandleTransmissionDebug provides debug information about Transmission
func (ts *TransmissionService) HandleTransmissionDebug(c *fiber.Ctx) error {
	if !ts.isEnabled() {
		return c.JSON(fiber.Map{
			"enabled": false,
			"message": "Transmission disabled - Transmission URL not configured",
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
