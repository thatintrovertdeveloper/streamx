package config

import (
	"errors"
	"fmt"
	"io/ioutil"
	"os"
	"path/filepath"
	"strings"

	"gopkg.in/yaml.v3"
	log "gitlab.com/dx616b/streamx/internal/logging"
)

// Config represents generic nested configuration loaded from YAML
// Use a type alias so callers receive concrete map[string]interface{} values
// when unmarshalling, avoiding type assertion issues across packages.
type Config = map[string]interface{}

// GetConfigFilePath returns configured path via env or a sensible default.
// Preference order:
// 1) $CONFIG_FILE
// 2) ./config/config.yaml (project-local)
// 3) /etc/streamx/config.yaml (system-wide)
func GetConfigFilePath() string {
	if p := os.Getenv("CONFIG_FILE"); p != "" {
		return p
	}
	// Prefer a local config file inside the project if present
	local := "config/config.yaml"
	if _, err := os.Stat(local); err == nil {
		return local
	}
	// Fallback to system-wide path
	return "/etc/streamx/config.yaml"
}

// LoadConfig loads YAML config from the given path. If the file is missing,
// it returns an empty Config (not nil) to simplify callers.
func LoadConfig(path string) (Config, error) {
	log.Infof("config.LoadConfig: path=%s", path)
	if path == "" {
		return nil, errors.New("config path empty")
	}
	data, err := ioutil.ReadFile(path)
	if err != nil {
		if os.IsNotExist(err) {
			// Return empty config when file does not exist to avoid nil checks
			return Config{}, nil
		}
		return nil, err
	}
	var out Config
	if err := yaml.Unmarshal(data, &out); err != nil {
		return nil, err
	}
	if out == nil {
		// Ensure callers always receive a non-nil map
		out = Config{}
	}
	return out, nil
}

// SaveConfig writes YAML config to path atomically.
func SaveConfig(path string, cfg Config) error {
	log.Infof("config.SaveConfig: path=%s", path)
	if path == "" {
		return errors.New("config path empty")
	}
	data, err := yaml.Marshal(cfg)
	if err != nil {
		return err
	}
	// Ensure directory exists
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0755); err != nil {
		return err
	}

	tmp := path + ".new"
	if err := ioutil.WriteFile(tmp, data, 0644); err != nil {
		return err
	}
	// Try atomic rename first
	if err := os.Rename(tmp, path); err != nil {
		// If rename fails (e.g., cross-device or busy), fallback to direct write
		if writeErr := ioutil.WriteFile(path, data, 0644); writeErr != nil {
			// cleanup tmp
			_ = os.Remove(tmp)
			return fmt.Errorf("rename failed: %v; fallback write failed: %v", err, writeErr)
		}
		// remove temporary file if still present
		_ = os.Remove(tmp)
	}
	return nil
}

// parseCommaSeparatedString splits a comma-separated string and trims whitespace from each element.
// Returns an empty slice if the input string is empty.
func parseCommaSeparatedString(s string) []string {
	if s == "" {
		return []string{}
	}
	parts := strings.Split(s, ",")
	for i := range parts {
		parts[i] = strings.TrimSpace(parts[i])
	}
	return parts
}
