package config

import (
	"encoding/json"
	"os"
	"strings"
	"sync"
)

// DownloadConfig manages download tag configuration
type DownloadConfig struct {
	Enabled bool     `json:"enabled"`
	Tags    []string `json:"tags"`
	Mode    string   `json:"mode"` // "whitelist" or "blacklist"
	mu      sync.RWMutex
}

// NewDownloadConfig creates a new download configuration
func NewDownloadConfig() *DownloadConfig {
	config := &DownloadConfig{
		Enabled: false, // Default: download all torrents
		Tags:    []string{},
		Mode:    "whitelist",
	}
	
	// Load from environment variable if set
	if envTags := os.Getenv("DOWNLOAD_TAGS"); envTags != "" {
		config.Enabled = true
		config.Tags = strings.Split(envTags, ",")
		// Trim whitespace
		for i, tag := range config.Tags {
			config.Tags[i] = strings.TrimSpace(tag)
		}
	}
	
	return config
}

// ShouldDownload checks if a torrent should be downloaded based on its indexer tags
func (dc *DownloadConfig) ShouldDownload(indexerTags []string) bool {
	dc.mu.RLock()
	defer dc.mu.RUnlock()
	
	// If download filtering is disabled, download all torrents
	if !dc.Enabled {
		return true
	}
	
	// If no tags configured, download all torrents
	if len(dc.Tags) == 0 {
		return true
	}
	
	// Check if any of the indexer tags match the configured download tags
	hasMatchingTag := false
	for _, indexerTag := range indexerTags {
		for _, downloadTag := range dc.Tags {
			if strings.EqualFold(indexerTag, downloadTag) {
				hasMatchingTag = true
				break
			}
		}
		if hasMatchingTag {
			break
		}
	}
	
	// Return based on mode
	if dc.Mode == "whitelist" {
		return hasMatchingTag // Only download if has matching tag
	} else {
		return !hasMatchingTag // Download if doesn't have matching tag (blacklist)
	}
}

// UpdateConfig updates the download configuration
func (dc *DownloadConfig) UpdateConfig(enabled bool, tags []string, mode string) {
	dc.mu.Lock()
	defer dc.mu.Unlock()
	
	dc.Enabled = enabled
	dc.Tags = tags
	dc.Mode = mode
}

// GetConfig returns the current configuration
func (dc *DownloadConfig) GetConfig() (bool, []string, string) {
	dc.mu.RLock()
	defer dc.mu.RUnlock()
	
	return dc.Enabled, dc.Tags, dc.Mode
}

// ToJSON returns the configuration as JSON
func (dc *DownloadConfig) ToJSON() ([]byte, error) {
	dc.mu.RLock()
	defer dc.mu.RUnlock()
	
	return json.Marshal(map[string]interface{}{
		"enabled": dc.Enabled,
		"tags":    dc.Tags,
		"mode":    dc.Mode,
	})
}
