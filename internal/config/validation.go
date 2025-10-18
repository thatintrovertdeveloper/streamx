// Package config provides configuration management and validation for the StreamX addon.
// It handles YAML configuration loading, validation, and provides utilities for configuration management.
package config

import (
	"fmt"
	"net/url"
	"regexp"
	"strconv"
)

// ValidationResult represents the result of configuration validation
type ValidationResult struct {
	Valid    bool                `json:"valid"`
	Errors   []ValidationError   `json:"errors,omitempty"`
	Warnings []ValidationWarning `json:"warnings,omitempty"`
}

// ValidationError represents a configuration validation error
type ValidationError struct {
	Field   string `json:"field"`
	Message string `json:"message"`
	Value   string `json:"value,omitempty"`
}

// ValidationWarning represents a configuration validation warning
type ValidationWarning struct {
	Field   string `json:"field"`
	Message string `json:"message"`
	Value   string `json:"value,omitempty"`
}

// ConfigValidator provides configuration validation functionality
type ConfigValidator struct {
	config map[string]interface{}
}

// NewConfigValidator creates a new configuration validator
func NewConfigValidator(config map[string]interface{}) *ConfigValidator {
	return &ConfigValidator{
		config: config,
	}
}

// Validate validates the entire configuration
func (cv *ConfigValidator) Validate() *ValidationResult {
	result := &ValidationResult{
		Valid:    true,
		Errors:   []ValidationError{},
		Warnings: []ValidationWarning{},
	}

	// Validate each section
	cv.validateProwlarrConfig(result)
	cv.validateTransmissionConfig(result)
	cv.validateTraktConfig(result)
	cv.validateSSLConfig(result)
	cv.validateDownloadConfig(result)
	cv.validateSearchConfig(result)

	// Set overall validity
	result.Valid = len(result.Errors) == 0

	return result
}

// validateProwlarrConfig validates Prowlarr configuration
func (cv *ConfigValidator) validateProwlarrConfig(result *ValidationResult) {
	if prowlarrConfig, ok := cv.config["prowlarr"].(map[string]interface{}); ok {
		// Validate URL
		if urlStr, ok := prowlarrConfig["url"].(string); ok && urlStr != "" {
			if !cv.isValidURL(urlStr) {
				result.Errors = append(result.Errors, ValidationError{
					Field:   "prowlarr.url",
					Message: "Invalid URL format",
					Value:   urlStr,
				})
			}
		}

		// Validate API key
		if apiKey, ok := prowlarrConfig["api_key"].(string); ok && apiKey != "" {
			if len(apiKey) < 10 {
				result.Warnings = append(result.Warnings, ValidationWarning{
					Field:   "prowlarr.api_key",
					Message: "API key seems too short",
					Value:   apiKey,
				})
			}
		}
	}
}

// validateTransmissionConfig validates Transmission configuration
func (cv *ConfigValidator) validateTransmissionConfig(result *ValidationResult) {
	if transmissionConfig, ok := cv.config["transmission"].(map[string]interface{}); ok {
		// Validate URL
		if urlStr, ok := transmissionConfig["url"].(string); ok && urlStr != "" {
			if !cv.isValidURL(urlStr) {
				result.Errors = append(result.Errors, ValidationError{
					Field:   "transmission.url",
					Message: "Invalid URL format",
					Value:   urlStr,
				})
			}
		}

		// Validate seed ratio limit
		if ratioStr, ok := transmissionConfig["seedRatioLimit"].(string); ok && ratioStr != "" {
			if ratio, err := strconv.ParseFloat(ratioStr, 64); err != nil {
				result.Errors = append(result.Errors, ValidationError{
					Field:   "transmission.seedRatioLimit",
					Message: "Invalid number format",
					Value:   ratioStr,
				})
			} else if ratio < 0 || ratio > 100 {
				result.Warnings = append(result.Warnings, ValidationWarning{
					Field:   "transmission.seedRatioLimit",
					Message: "Seed ratio limit should be between 0 and 100",
					Value:   ratioStr,
				})
			}
		}

		// Validate idle limit
		if idleStr, ok := transmissionConfig["idleSeedingLimitMinutes"].(string); ok && idleStr != "" {
			if idle, err := strconv.Atoi(idleStr); err != nil {
				result.Errors = append(result.Errors, ValidationError{
					Field:   "transmission.idleSeedingLimitMinutes",
					Message: "Invalid number format",
					Value:   idleStr,
				})
			} else if idle < 0 || idle > 525600 { // Max 1 year
				result.Warnings = append(result.Warnings, ValidationWarning{
					Field:   "transmission.idleSeedingLimitMinutes",
					Message: "Idle limit should be between 0 and 525600 minutes (1 year)",
					Value:   idleStr,
				})
			}
		}
	}
}

// validateTraktConfig validates Trakt configuration
func (cv *ConfigValidator) validateTraktConfig(result *ValidationResult) {
	if traktConfig, ok := cv.config["trakt"].(map[string]interface{}); ok {
		// Validate API key
		if apiKey, ok := traktConfig["api_key"].(string); ok && apiKey != "" {
			if len(apiKey) < 10 {
				result.Warnings = append(result.Warnings, ValidationWarning{
					Field:   "trakt.api_key",
					Message: "API key seems too short",
					Value:   apiKey,
				})
			}
		}
	}
}

// validateSSLConfig validates SSL configuration
func (cv *ConfigValidator) validateSSLConfig(result *ValidationResult) {
	if sslConfig, ok := cv.config["ssl"].(map[string]interface{}); ok {
		// Validate host IP
		if hostIP, ok := sslConfig["host_ip"].(string); ok && hostIP != "" {
			if !cv.isValidIP(hostIP) {
				result.Errors = append(result.Errors, ValidationError{
					Field:   "ssl.host_ip",
					Message: "Invalid IP address format",
					Value:   hostIP,
				})
			}
		}

		// Validate domain
		if domain, ok := sslConfig["domain"].(string); ok && domain != "" {
			if !cv.isValidDomain(domain) {
				result.Errors = append(result.Errors, ValidationError{
					Field:   "ssl.domain",
					Message: "Invalid domain format",
					Value:   domain,
				})
			}
		}
	}
}

// validateDownloadConfig validates download configuration
func (cv *ConfigValidator) validateDownloadConfig(result *ValidationResult) {
	if downloadConfig, ok := cv.config["downloads"].(map[string]interface{}); ok {
		// Validate cleanup interval
		if intervalStr, ok := downloadConfig["cleanupIntervalMinutes"].(string); ok && intervalStr != "" {
			if interval, err := strconv.Atoi(intervalStr); err != nil {
				result.Errors = append(result.Errors, ValidationError{
					Field:   "downloads.cleanupIntervalMinutes",
					Message: "Invalid number format",
					Value:   intervalStr,
				})
			} else if interval < 1 || interval > 1440 { // Max 1 day
				result.Warnings = append(result.Warnings, ValidationWarning{
					Field:   "downloads.cleanupIntervalMinutes",
					Message: "Cleanup interval should be between 1 and 1440 minutes (1 day)",
					Value:   intervalStr,
				})
			}
		}
	}
}

// validateSearchConfig validates search configuration
func (cv *ConfigValidator) validateSearchConfig(result *ValidationResult) {
	if searchConfig, ok := cv.config["search"].(map[string]interface{}); ok {
		// Validate resolution limits
		if minResStr, ok := searchConfig["minResolution"].(string); ok && minResStr != "" {
			if minRes, err := strconv.Atoi(minResStr); err != nil {
				result.Errors = append(result.Errors, ValidationError{
					Field:   "search.minResolution",
					Message: "Invalid number format",
					Value:   minResStr,
				})
			} else if !cv.isValidResolution(minRes) {
				result.Errors = append(result.Errors, ValidationError{
					Field:   "search.minResolution",
					Message: "Invalid resolution. Valid values: 480, 720, 1080, 2160",
					Value:   minResStr,
				})
			}
		}

		if maxResStr, ok := searchConfig["maxResolution"].(string); ok && maxResStr != "" {
			if maxRes, err := strconv.Atoi(maxResStr); err != nil {
				result.Errors = append(result.Errors, ValidationError{
					Field:   "search.maxResolution",
					Message: "Invalid number format",
					Value:   maxResStr,
				})
			} else if !cv.isValidResolution(maxRes) {
				result.Errors = append(result.Errors, ValidationError{
					Field:   "search.maxResolution",
					Message: "Invalid resolution. Valid values: 480, 720, 1080, 2160",
					Value:   maxResStr,
				})
			}
		}

		// Validate size limits
		if minSizeStr, ok := searchConfig["minSize"].(string); ok && minSizeStr != "" {
			if minSize, err := strconv.ParseFloat(minSizeStr, 64); err != nil {
				result.Errors = append(result.Errors, ValidationError{
					Field:   "search.minSize",
					Message: "Invalid number format",
					Value:   minSizeStr,
				})
			} else if minSize < 0 || minSize > 100 {
				result.Warnings = append(result.Warnings, ValidationWarning{
					Field:   "search.minSize",
					Message: "Minimum size should be between 0 and 100 GB",
					Value:   minSizeStr,
				})
			}
		}

		if maxSizeStr, ok := searchConfig["maxSize"].(string); ok && maxSizeStr != "" {
			if maxSize, err := strconv.ParseFloat(maxSizeStr, 64); err != nil {
				result.Errors = append(result.Errors, ValidationError{
					Field:   "search.maxSize",
					Message: "Invalid number format",
					Value:   maxSizeStr,
				})
			} else if maxSize < 0 || maxSize > 1000 {
				result.Warnings = append(result.Warnings, ValidationWarning{
					Field:   "search.maxSize",
					Message: "Maximum size should be between 0 and 1000 GB",
					Value:   maxSizeStr,
				})
			}
		}

		// Validate seeder limit
		if seedersStr, ok := searchConfig["minSeeders"].(string); ok && seedersStr != "" {
			if seeders, err := strconv.Atoi(seedersStr); err != nil {
				result.Errors = append(result.Errors, ValidationError{
					Field:   "search.minSeeders",
					Message: "Invalid number format",
					Value:   seedersStr,
				})
			} else if seeders < 0 || seeders > 1000 {
				result.Warnings = append(result.Warnings, ValidationWarning{
					Field:   "search.minSeeders",
					Message: "Minimum seeders should be between 0 and 1000",
					Value:   seedersStr,
				})
			}
		}

		// Validate timeout
		if timeoutStr, ok := searchConfig["searchTimeout"].(string); ok && timeoutStr != "" {
			if timeout, err := strconv.Atoi(timeoutStr); err != nil {
				result.Errors = append(result.Errors, ValidationError{
					Field:   "search.searchTimeout",
					Message: "Invalid number format",
					Value:   timeoutStr,
				})
			} else if timeout < 1 || timeout > 300 {
				result.Warnings = append(result.Warnings, ValidationWarning{
					Field:   "search.searchTimeout",
					Message: "Search timeout should be between 1 and 300 seconds",
					Value:   timeoutStr,
				})
			}
		}
	}
}

// Helper validation methods

func (cv *ConfigValidator) isValidURL(urlStr string) bool {
	_, err := url.Parse(urlStr)
	return err == nil
}

func (cv *ConfigValidator) isValidIP(ip string) bool {
	// Simple IP validation regex
	ipRegex := regexp.MustCompile(`^(\d{1,3}\.){3}\d{1,3}$`)
	return ipRegex.MatchString(ip)
}

func (cv *ConfigValidator) isValidDomain(domain string) bool {
	// Simple domain validation regex
	domainRegex := regexp.MustCompile(`^[a-zA-Z0-9]([a-zA-Z0-9\-]{0,61}[a-zA-Z0-9])?(\.[a-zA-Z0-9]([a-zA-Z0-9\-]{0,61}[a-zA-Z0-9])?)*$`)
	return domainRegex.MatchString(domain)
}

func (cv *ConfigValidator) isValidResolution(res int) bool {
	validResolutions := []int{480, 720, 1080, 2160}
	for _, validRes := range validResolutions {
		if res == validRes {
			return true
		}
	}
	return false
}

// ValidateConfig validates a configuration map and returns a validation result
func ValidateConfig(config map[string]interface{}) *ValidationResult {
	validator := NewConfigValidator(config)
	return validator.Validate()
}

// ValidateConfigFile validates a configuration file and returns a validation result
func ValidateConfigFile(configPath string) (*ValidationResult, error) {
	config, err := LoadConfig(configPath)
	if err != nil {
		return &ValidationResult{
			Valid: false,
			Errors: []ValidationError{{
				Field:   "config_file",
				Message: fmt.Sprintf("Failed to load configuration file: %v", err),
				Value:   configPath,
			}},
		}, err
	}

	return ValidateConfig(config), nil
}
