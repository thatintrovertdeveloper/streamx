package config

import (
	"testing"
)

func TestDefaultUserConfig(t *testing.T) {
	config := DefaultUserConfig()

	// Test default values
	if config.MinResolution != 720 {
		t.Errorf("Expected MinResolution to be 720, got %d", config.MinResolution)
	}
	if config.MaxResolution != 2160 {
		t.Errorf("Expected MaxResolution to be 2160, got %d", config.MaxResolution)
	}
	if config.MinSizeGB != 0.5 {
		t.Errorf("Expected MinSizeGB to be 0.5, got %f", config.MinSizeGB)
	}
	if config.MaxSizeGB != 25.0 {
		t.Errorf("Expected MaxSizeGB to be 25.0, got %f", config.MaxSizeGB)
	}
	if config.MinSeeders != 10 {
		t.Errorf("Expected MinSeeders to be 10, got %d", config.MinSeeders)
	}
	if config.SortMethod != "quality" {
		t.Errorf("Expected SortMethod to be 'quality', got %s", config.SortMethod)
	}
	if config.PruneTopN != 10 {
		t.Errorf("Expected PruneTopN to be 10, got %d", config.PruneTopN)
	}
	if config.MinScore != 30.0 {
		t.Errorf("Expected MinScore to be 30.0, got %f", config.MinScore)
	}
	if config.CacheMinSeeders != 10 {
		t.Errorf("Expected CacheMinSeeders to be 10, got %d", config.CacheMinSeeders)
	}
}

func TestFromYAMLConfig(t *testing.T) {
	yamlConfig := Config{
		"prowlarr": map[string]interface{}{
			"url":    "http://localhost:9696",
			"apiKey": "test-key",
			"tags":   "public",
		},
		"search": map[string]interface{}{
			"minResolution":     "1080",
			"maxResolution":     "2160",
			"minSize":           "1.0",
			"maxSize":           "20.0",
			"minSeeders":        "5",
			"excludedQualities": "cam,tc",
			"searchTimeout":     "30",
		},
		"cache": map[string]interface{}{
			"sortMethod":      "size",
			"pruneTopN":       3,
			"minScore":        25.0,
			"cacheMinSeeders": 5,
		},
	}

	userConfig := FromYAMLConfig(yamlConfig)

	// Test converted values
	if userConfig.ProwlarrURL != "http://localhost:9696" {
		t.Errorf("Expected ProwlarrURL to be 'http://localhost:9696', got %s", userConfig.ProwlarrURL)
	}
	if userConfig.ProwlarrAPIKey != "test-key" {
		t.Errorf("Expected ProwlarrAPIKey to be 'test-key', got %s", userConfig.ProwlarrAPIKey)
	}
	if userConfig.ProwlarrTags != "public" {
		t.Errorf("Expected ProwlarrTags to be 'public', got %s", userConfig.ProwlarrTags)
	}
	if userConfig.MinResolution != 1080 {
		t.Errorf("Expected MinResolution to be 1080, got %d", userConfig.MinResolution)
	}
	if userConfig.MaxResolution != 2160 {
		t.Errorf("Expected MaxResolution to be 2160, got %d", userConfig.MaxResolution)
	}
	if userConfig.MinSizeGB != 1.0 {
		t.Errorf("Expected MinSizeGB to be 1.0, got %f", userConfig.MinSizeGB)
	}
	if userConfig.MaxSizeGB != 20.0 {
		t.Errorf("Expected MaxSizeGB to be 20.0, got %f", userConfig.MaxSizeGB)
	}
	if userConfig.MinSeeders != 5 {
		t.Errorf("Expected MinSeeders to be 5, got %d", userConfig.MinSeeders)
	}
	if len(userConfig.ExcludedQualities) != 2 {
		t.Errorf("Expected 2 excluded qualities, got %d", len(userConfig.ExcludedQualities))
	}
	if userConfig.ExcludedQualities[0] != "cam" || userConfig.ExcludedQualities[1] != "tc" {
		t.Errorf("Expected excluded qualities to be ['cam', 'tc'], got %v", userConfig.ExcludedQualities)
	}
	if userConfig.SearchTimeout != 30 {
		t.Errorf("Expected SearchTimeout to be 30, got %d", userConfig.SearchTimeout)
	}
	if userConfig.SortMethod != "size" {
		t.Errorf("Expected SortMethod to be 'size', got %s", userConfig.SortMethod)
	}
	if userConfig.PruneTopN != 3 {
		t.Errorf("Expected PruneTopN to be 3, got %d", userConfig.PruneTopN)
	}
	if userConfig.MinScore != 25.0 {
		t.Errorf("Expected MinScore to be 25.0, got %f", userConfig.MinScore)
	}
	if userConfig.CacheMinSeeders != 5 {
		t.Errorf("Expected CacheMinSeeders to be 5, got %d", userConfig.CacheMinSeeders)
	}
}

func TestValidate(t *testing.T) {
	config := DefaultUserConfig()

	// Valid config should pass
	if err := config.Validate(); err != nil {
		t.Errorf("Valid config should pass validation, got error: %v", err)
	}

	// Test invalid min resolution
	config.MinResolution = 300
	if err := config.Validate(); err == nil {
		t.Error("Invalid min resolution should fail validation")
	}
	config.MinResolution = 720 // Reset

	// Test invalid max resolution
	config.MaxResolution = 3000
	if err := config.Validate(); err == nil {
		t.Error("Invalid max resolution should fail validation")
	}
	config.MaxResolution = 2160 // Reset

	// Test min > max resolution
	config.MinResolution = 1080
	config.MaxResolution = 720
	if err := config.Validate(); err == nil {
		t.Error("Min resolution > max resolution should fail validation")
	}
	config.MinResolution = 720  // Reset
	config.MaxResolution = 2160 // Reset

	// Test invalid sort method
	config.SortMethod = "invalid"
	if err := config.Validate(); err == nil {
		t.Error("Invalid sort method should fail validation")
	}
	config.SortMethod = "quality" // Reset
}

func TestClone(t *testing.T) {
	config := DefaultUserConfig()
	config.ProwlarrURL = "http://test.com"
	config.ExcludedQualities = []string{"cam", "tc"}

	clone := config.Clone()

	// Test that clone has same values
	if clone.ProwlarrURL != config.ProwlarrURL {
		t.Error("Clone should have same ProwlarrURL")
	}
	if len(clone.ExcludedQualities) != len(config.ExcludedQualities) {
		t.Error("Clone should have same number of excluded qualities")
	}

	// Test that modifying clone doesn't affect original
	clone.ProwlarrURL = "http://different.com"
	clone.ExcludedQualities[0] = "different"

	if config.ProwlarrURL == clone.ProwlarrURL {
		t.Error("Modifying clone should not affect original")
	}
	if config.ExcludedQualities[0] == clone.ExcludedQualities[0] {
		t.Error("Modifying clone excluded qualities should not affect original")
	}
}
