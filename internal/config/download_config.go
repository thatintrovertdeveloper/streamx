package config

import (
	"encoding/json"
	"os"
	"strings"
	"sync"

    log "gitlab.com/dx616b/streamx/internal/logging"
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

    // Load from YAML file if present (overrides env)
    if path := GetConfigFilePath(); path != "" {
        if cfg, err := LoadConfig(path); err == nil && cfg != nil {
            // Prefer nested downloads section
            if downloads, ok := cfg["downloads"].(map[string]interface{}); ok {
                if e, ok := downloads["enabled"].(bool); ok { config.Enabled = e }
                if t, ok := downloads["tags"].(string); ok && t != "" {
                    parts := strings.Split(t, ",")
                    for i := range parts { parts[i] = strings.TrimSpace(parts[i]) }
                    config.Tags = parts
                }
                if m, ok := downloads["mode"].(string); ok && m != "" { config.Mode = m }
            } else {
                // Support flat keys for backward compatibility
                if v, ok := cfg["ENABLE_DOWNLOADS"]; ok {
                    switch vv := v.(type) {
                    case bool:
                        config.Enabled = vv
                    case string:
                        if strings.EqualFold(vv, "true") { config.Enabled = true }
                    }
                }
                if v, ok := cfg["DOWNLOAD_TAGS"].(string); ok && v != "" {
                    parts := strings.Split(v, ",")
                    for i := range parts { parts[i] = strings.TrimSpace(parts[i]) }
                    config.Tags = parts
                }
                if v, ok := cfg["DOWNLOAD_MODE"].(string); ok && v != "" {
                    config.Mode = v
                }
            }
        } else {
            // Fallback to environment variable if file missing or error
            if envTags := os.Getenv("DOWNLOAD_TAGS"); envTags != "" {
                config.Enabled = true
                config.Tags = strings.Split(envTags, ",")
                for i, tag := range config.Tags { config.Tags[i] = strings.TrimSpace(tag) }
            }
        }
    } else {
        if envTags := os.Getenv("DOWNLOAD_TAGS"); envTags != "" {
            config.Enabled = true
            config.Tags = strings.Split(envTags, ",")
            for i, tag := range config.Tags { config.Tags[i] = strings.TrimSpace(tag) }
        }
    }

	// Log the current configuration state
	log.Infof("DownloadConfig initialized: Enabled=%t, Tags=%v, Mode=%s",
		config.Enabled, config.Tags, config.Mode)

	return config
}

// ShouldDownload checks if a torrent should be downloaded based on its indexer tags
func (dc *DownloadConfig) ShouldDownload(indexerTags []string) bool {
	dc.mu.RLock()
	defer dc.mu.RUnlock()

	// If download filtering is disabled, download all torrents
	if !dc.Enabled {
		log.Debugf("DownloadConfig: Filtering DISABLED - allowing all downloads (indexer tags: %v)", indexerTags)
		return true
	}

	// If no tags configured, download all torrents
	if len(dc.Tags) == 0 {
		log.Debugf("DownloadConfig: No tags configured - allowing all downloads (indexer tags: %v)", indexerTags)
		return true
	}

	// Check if any of the indexer tags match the configured download tags
	hasMatchingTag := false
	for _, indexerTag := range indexerTags {
		for _, downloadTag := range dc.Tags {
			if strings.EqualFold(indexerTag, downloadTag) {
				log.Debugf("DownloadConfig: Tag match found - indexer tag '%s' matches download tag '%s'", indexerTag, downloadTag)
				hasMatchingTag = true
				break
			}
		}
		if hasMatchingTag {
			break
		}
	}

	// Log the decision
	if dc.Mode == "whitelist" {
		decision := hasMatchingTag
		log.Debugf("DownloadConfig: WHITELIST mode - hasMatchingTag=%t, indexerTags=%v, downloadTags=%v -> %t",
			hasMatchingTag, indexerTags, dc.Tags, decision)
		return decision // Only download if has matching tag
	} else {
		decision := !hasMatchingTag
		log.Debugf("DownloadConfig: BLACKLIST mode - hasMatchingTag=%t, indexerTags=%v, downloadTags=%v -> %t",
			hasMatchingTag, indexerTags, dc.Tags, decision)
		return decision // Download if doesn't have matching tag (blacklist)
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
