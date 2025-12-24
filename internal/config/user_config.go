package config

import (
	"encoding/json"
	"fmt"
	"strconv"
	"strings"
)

// UserConfig represents the unified user configuration for filtering and sorting
type UserConfig struct {
	// Prowlarr Configuration
	ProwlarrURL    string `json:"prowlarr_url"`
	ProwlarrAPIKey string `json:"prowlarr_api_key"`

	// Filter Configuration
	MinResolution     int      `json:"min_resolution"`     // Minimum resolution (480, 720, 1080, 2160)
	MaxResolution     int      `json:"max_resolution"`     // Maximum resolution (480, 720, 1080, 2160)
	MinSizeGB         float64  `json:"min_size_gb"`        // Minimum file size in GB
	MaxSizeGB         float64  `json:"max_size_gb"`        // Maximum file size in GB
	MinSeeders        int      `json:"min_seeders"`        // Minimum seeder count
	ExcludedQualities []string `json:"excluded_qualities"` // List of qualities to exclude
	SearchTimeout     int      `json:"search_timeout"`     // Search timeout in seconds

	// Sorting Configuration
	SortMethod         string `json:"sort_method"`          // "quality", "size", "seeders", "resolution", "date"
	PreferredResolution int   `json:"preferred_resolution"` // Preferred resolution for quality scoring (480, 720, 1080, 2160) - gets bonus points

	// Cache Optimization Configuration
	PruneTopN       int     `json:"prune_top_n"`       // Number of top torrents to keep per cache entry
	MinScore        float64 `json:"min_score"`         // Minimum quality score threshold
	CacheMinSeeders int     `json:"cache_min_seeders"` // Minimum seeders for cache optimization (can differ from filter)
}

// DefaultUserConfig returns a UserConfig with sensible defaults
func DefaultUserConfig() *UserConfig {
	return &UserConfig{
		ProwlarrURL:       "",
		ProwlarrAPIKey:    "",
		MinResolution:     720,  // 720p minimum for good quality
		MaxResolution:     2160, // 4K maximum
		MinSizeGB:         0.5,  // 0.5GB minimum to avoid low quality
		MaxSizeGB:         25.0, // 25GB maximum to avoid oversized files
		MinSeeders:        10,   // 10 seeders minimum for reliability
		ExcludedQualities: []string{"cam", "camrip", "telesync", "tsrip", "hdcam", "hdts", "tc", "telecine", "ppvrip", "r5", "vhsscr", "ts hc", "ts-hc"},
		SearchTimeout:     60,        // 60 seconds for good balance
		SortMethod:        "quality", // Quality score method
		PreferredResolution: 1080,    // 1080p preferred resolution (gets bonus points in quality scoring)
		PruneTopN:         5,         // Keep top 5 torrents per cache entry
		MinScore:          30.0,      // Minimum quality score
		CacheMinSeeders:   10,        // Minimum seeders for cache optimization
	}
}

// ApplyDefaults fills in any missing values with defaults
func (uc *UserConfig) ApplyDefaults() {
	defaults := DefaultUserConfig()

	if uc.ProwlarrURL == "" {
		uc.ProwlarrURL = defaults.ProwlarrURL
	}
	if uc.ProwlarrAPIKey == "" {
		uc.ProwlarrAPIKey = defaults.ProwlarrAPIKey
	}
	if uc.MinResolution == 0 {
		uc.MinResolution = defaults.MinResolution
	}
	if uc.MaxResolution == 0 {
		uc.MaxResolution = defaults.MaxResolution
	}
	if uc.MinSizeGB == 0 {
		uc.MinSizeGB = defaults.MinSizeGB
	}
	if uc.MaxSizeGB == 0 {
		uc.MaxSizeGB = defaults.MaxSizeGB
	}
	if uc.MinSeeders == 0 {
		uc.MinSeeders = defaults.MinSeeders
	}
	if len(uc.ExcludedQualities) == 0 {
		uc.ExcludedQualities = defaults.ExcludedQualities
	}
	if uc.SearchTimeout == 0 {
		uc.SearchTimeout = defaults.SearchTimeout
	}
	if uc.SortMethod == "" {
		uc.SortMethod = defaults.SortMethod
	}
	if uc.PreferredResolution == 0 {
		uc.PreferredResolution = defaults.PreferredResolution
	}
	if uc.PruneTopN == 0 {
		uc.PruneTopN = defaults.PruneTopN
	}
	if uc.MinScore == 0 {
		uc.MinScore = defaults.MinScore
	}
	if uc.CacheMinSeeders == 0 {
		uc.CacheMinSeeders = defaults.CacheMinSeeders
	}
}

// FromYAMLConfig creates UserConfig from YAML configuration
func FromYAMLConfig(yamlConfig Config) *UserConfig {
	config := &UserConfig{}

	// Prowlarr settings
	if prowlarr, ok := yamlConfig["prowlarr"].(map[string]interface{}); ok {
		if url, ok := prowlarr["url"].(string); ok {
			config.ProwlarrURL = url
		}
		if apiKey, ok := prowlarr["apiKey"].(string); ok {
			config.ProwlarrAPIKey = apiKey
		}
	}

	// Search settings
	if search, ok := yamlConfig["search"].(map[string]interface{}); ok {
		// Resolution settings
		if minRes, ok := search["minResolution"].(string); ok {
			if val, err := strconv.Atoi(minRes); err == nil {
				config.MinResolution = val
			}
		}
		if maxRes, ok := search["maxResolution"].(string); ok {
			if val, err := strconv.Atoi(maxRes); err == nil {
				config.MaxResolution = val
			}
		}

		// Size settings
		if minSize, ok := search["minSize"].(string); ok {
			if val, err := strconv.ParseFloat(minSize, 64); err == nil {
				config.MinSizeGB = val
			}
		}
		if maxSize, ok := search["maxSize"].(string); ok {
			if val, err := strconv.ParseFloat(maxSize, 64); err == nil {
				config.MaxSizeGB = val
			}
		}

		// Seeder settings
		if minSeeders, ok := search["minSeeders"].(string); ok {
			if val, err := strconv.Atoi(minSeeders); err == nil {
				config.MinSeeders = val
			}
		}

		// Excluded qualities
		if excluded, ok := search["excludedQualities"].(string); ok {
			config.SetExcludedQualitiesFromString(excluded)
		}

		// Timeout
		if timeout, ok := search["searchTimeout"].(string); ok {
			if val, err := strconv.Atoi(timeout); err == nil {
				config.SearchTimeout = val
			}
		}

		// PruneTopN from search section (backward compatibility)
		if pruneTopN, ok := search["pruneTopN"].(string); ok {
			if val, err := strconv.Atoi(pruneTopN); err == nil && val > 0 {
				config.PruneTopN = val
			}
		} else if pruneTopN, ok := search["pruneTopN"].(int); ok && pruneTopN > 0 {
			config.PruneTopN = pruneTopN
		}

		// MinScore from search section (backward compatibility)
		if minScore, ok := search["minScore"].(string); ok {
			if val, err := strconv.ParseFloat(minScore, 64); err == nil {
				config.MinScore = val
			}
		} else if minScore, ok := search["minScore"].(float64); ok {
			config.MinScore = minScore
		}

		// CacheMinSeeders from search section (backward compatibility - uses minSeeders if cacheMinSeeders not set)
		// Note: CacheMinSeeders defaults to MinSeeders if not explicitly set
		if cacheMinSeeders, ok := search["cacheMinSeeders"].(string); ok {
			if val, err := strconv.Atoi(cacheMinSeeders); err == nil && val >= 0 {
				config.CacheMinSeeders = val
			}
		} else if cacheMinSeeders, ok := search["cacheMinSeeders"].(int); ok && cacheMinSeeders >= 0 {
			config.CacheMinSeeders = cacheMinSeeders
		}
	}

	// Cache optimization settings
	if cache, ok := yamlConfig["cache"].(map[string]interface{}); ok {
		if sortMethod, ok := cache["sortMethod"].(string); ok {
			config.SortMethod = sortMethod
		}
		// Preferred resolution for quality scoring
		if preferredRes, ok := cache["preferredResolution"].(string); ok {
			if val, err := strconv.Atoi(preferredRes); err == nil && val > 0 {
				config.PreferredResolution = val
			}
		} else if preferredRes, ok := cache["preferredResolution"].(int); ok && preferredRes > 0 {
			config.PreferredResolution = preferredRes
		}
		// PruneTopN from cache section (takes precedence over search section)
		if pruneTopN, ok := cache["pruneTopN"].(string); ok {
			if val, err := strconv.Atoi(pruneTopN); err == nil && val > 0 {
				config.PruneTopN = val
			}
		} else if pruneTopN, ok := cache["pruneTopN"].(int); ok && pruneTopN > 0 {
			config.PruneTopN = pruneTopN
		}
		// MinScore from cache section (takes precedence over search section)
		if minScore, ok := cache["minScore"].(string); ok {
			if val, err := strconv.ParseFloat(minScore, 64); err == nil {
				config.MinScore = val
			}
		} else if minScore, ok := cache["minScore"].(float64); ok {
			config.MinScore = minScore
		}
		// CacheMinSeeders from cache section (takes precedence over search section)
		if cacheMinSeeders, ok := cache["cacheMinSeeders"].(string); ok {
			if val, err := strconv.Atoi(cacheMinSeeders); err == nil && val >= 0 {
				config.CacheMinSeeders = val
			}
		} else if cacheMinSeeders, ok := cache["cacheMinSeeders"].(int); ok && cacheMinSeeders >= 0 {
			config.CacheMinSeeders = cacheMinSeeders
		}
	}

	// Apply defaults for any missing values
	config.ApplyDefaults()

	// If CacheMinSeeders is still 0 (not set in YAML), default to MinSeeders
	if config.CacheMinSeeders == 0 && config.MinSeeders > 0 {
		config.CacheMinSeeders = config.MinSeeders
	}

	return config
}

// ToYAMLConfig converts UserConfig to YAML configuration format
func (uc *UserConfig) ToYAMLConfig() Config {
	yamlConfig := Config{
		"prowlarr": map[string]interface{}{
			"url":    uc.ProwlarrURL,
			"apiKey": uc.ProwlarrAPIKey,
		},
		"search": map[string]interface{}{
			"minResolution":     strconv.Itoa(uc.MinResolution),
			"maxResolution":     strconv.Itoa(uc.MaxResolution),
			"minSize":           strconv.FormatFloat(uc.MinSizeGB, 'f', 1, 64),
			"maxSize":           strconv.FormatFloat(uc.MaxSizeGB, 'f', 1, 64),
			"minSeeders":        strconv.Itoa(uc.MinSeeders),
			"excludedQualities": strings.Join(uc.ExcludedQualities, ","),
			"searchTimeout":     strconv.Itoa(uc.SearchTimeout),
		},
		"cache": map[string]interface{}{
			"sortMethod":         uc.SortMethod,
			"preferredResolution": strconv.Itoa(uc.PreferredResolution),
			"pruneTopN":          uc.PruneTopN,
			"minScore":        uc.MinScore,
			"cacheMinSeeders": uc.CacheMinSeeders,
		},
	}
	return yamlConfig
}

// Validate checks if the configuration is valid
func (uc *UserConfig) Validate() error {
	if uc.MinResolution < 480 || uc.MinResolution > 2160 {
		return fmt.Errorf("min_resolution must be between 480 and 2160")
	}
	if uc.MaxResolution < 480 || uc.MaxResolution > 2160 {
		return fmt.Errorf("max_resolution must be between 480 and 2160")
	}
	if uc.MinResolution > uc.MaxResolution {
		return fmt.Errorf("min_resolution cannot be greater than max_resolution")
	}
	if uc.MinSizeGB < 0 {
		return fmt.Errorf("min_size_gb cannot be negative")
	}
	if uc.MaxSizeGB < 0 {
		return fmt.Errorf("max_size_gb cannot be negative")
	}
	if uc.MinSizeGB > uc.MaxSizeGB {
		return fmt.Errorf("min_size_gb cannot be greater than max_size_gb")
	}
	if uc.MinSeeders < 0 {
		return fmt.Errorf("min_seeders cannot be negative")
	}
	if uc.SearchTimeout < 1 {
		return fmt.Errorf("search_timeout must be at least 1 second")
	}
	if uc.PruneTopN < 1 {
		return fmt.Errorf("prune_top_n must be at least 1")
	}
	if uc.MinScore < 0 {
		return fmt.Errorf("min_score cannot be negative")
	}

	validSortMethods := []string{"quality", "size", "seeders", "resolution", "date"}
	if !contains(validSortMethods, uc.SortMethod) {
		return fmt.Errorf("sort_method must be one of: %s", strings.Join(validSortMethods, ", "))
	}

	return nil
}

// GetExcludedQualitiesString returns excluded qualities as comma-separated string
func (uc *UserConfig) GetExcludedQualitiesString() string {
	return strings.Join(uc.ExcludedQualities, ",")
}

// SetExcludedQualitiesFromString sets excluded qualities from comma-separated string
func (uc *UserConfig) SetExcludedQualitiesFromString(qualities string) {
	if qualities == "" {
		uc.ExcludedQualities = []string{}
		return
	}
	uc.ExcludedQualities = strings.Split(qualities, ",")
	// Trim whitespace from each quality
	for i, quality := range uc.ExcludedQualities {
		uc.ExcludedQualities[i] = strings.TrimSpace(quality)
	}
}

// Clone creates a deep copy of the UserConfig
func (uc *UserConfig) Clone() *UserConfig {
	clone := &UserConfig{
		ProwlarrURL:        uc.ProwlarrURL,
		ProwlarrAPIKey:     uc.ProwlarrAPIKey,
		MinResolution:      uc.MinResolution,
		MaxResolution:      uc.MaxResolution,
		MinSizeGB:          uc.MinSizeGB,
		MaxSizeGB:          uc.MaxSizeGB,
		MinSeeders:         uc.MinSeeders,
		ExcludedQualities:  make([]string, len(uc.ExcludedQualities)),
		SearchTimeout:      uc.SearchTimeout,
		SortMethod:         uc.SortMethod,
		PreferredResolution: uc.PreferredResolution,
		PruneTopN:          uc.PruneTopN,
		MinScore:           uc.MinScore,
		CacheMinSeeders:    uc.CacheMinSeeders,
	}
	copy(clone.ExcludedQualities, uc.ExcludedQualities)
	return clone
}

// ToJSON returns the UserConfig as JSON
func (uc *UserConfig) ToJSON() ([]byte, error) {
	return json.MarshalIndent(uc, "", "  ")
}

// FromJSON creates UserConfig from JSON
func FromJSON(data []byte) (*UserConfig, error) {
	var config UserConfig
	if err := json.Unmarshal(data, &config); err != nil {
		return nil, err
	}
	config.ApplyDefaults()
	return &config, nil
}

// Helper function to check if slice contains string
func contains(slice []string, item string) bool {
	for _, s := range slice {
		if s == item {
			return true
		}
	}
	return false
}
