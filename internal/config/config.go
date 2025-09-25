package config

import (
    "errors"
    "fmt"
    "os"
    "io/ioutil"
    "path/filepath"

    "gopkg.in/yaml.v3"
)

// Config represents generic nested configuration loaded from YAML
type Config map[string]interface{}

// GetConfigFilePath returns configured path via env or default
func GetConfigFilePath() string {
    p := os.Getenv("CONFIG_FILE")
    if p == "" {
        p = "/etc/streamx/config.yaml"
    }
    return p
}

// LoadConfig loads YAML config from the given path. If file missing, returns nil, nil.
func LoadConfig(path string) (Config, error) {
    if path == "" {
        return nil, errors.New("config path empty")
    }
    data, err := ioutil.ReadFile(path)
    if err != nil {
        if os.IsNotExist(err) {
            return nil, nil
        }
        return nil, err
    }
    var out Config
    if err := yaml.Unmarshal(data, &out); err != nil {
        return nil, err
    }
    return out, nil
}

// SaveConfig writes YAML config to path atomically.
func SaveConfig(path string, cfg Config) error {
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


