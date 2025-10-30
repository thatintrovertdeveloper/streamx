package cache

import (
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"time"

	"github.com/coocood/freecache"
	log "gitlab.com/dx616b/streamx/internal/logging"
)

const (
	defaultCacheDir = "/cache"
	filePermissions = 0644
	dirPermissions  = 0755
)

type PersistentCache struct {
	memoryCache *freecache.Cache
	cacheDir    string
	enabled     bool
}

type CacheEntry struct {
	Data      []byte `json:"data"`
	Timestamp int64  `json:"timestamp"`
	TTL       int    `json:"ttl"`
}

func NewPersistentCache(memorySize int, cacheDir string) *PersistentCache {
	if cacheDir == "" {
		cacheDir = defaultCacheDir
	}

	// Create cache directory if it doesn't exist
	enabled := true
	if err := os.MkdirAll(cacheDir, dirPermissions); err != nil {
		log.Errorf("Persistent Cache: Failed to create cache directory %s: %v", cacheDir, err)
		enabled = false
	}

	pc := &PersistentCache{
		memoryCache: freecache.NewCache(memorySize),
		cacheDir:    cacheDir,
		enabled:     enabled,
	}

	if enabled {
		log.Infof("Persistent Cache: Initialized with memory=%dMB, disk=%s", memorySize/(1024*1024), cacheDir)
	} else {
		log.Warnf("Persistent Cache: Falling back to memory-only cache")
	}

	return pc
}

func (pc *PersistentCache) Set(key []byte, value []byte, ttl int) error {
	log.Infof("PersistentCache.Set: key=%s, ttl=%d", string(key), ttl)
	// Always set in memory cache first
	err := pc.memoryCache.Set(key, value, ttl)
	if err != nil {
		return err
	}

	// Also persist to disk if enabled
	if pc.enabled {
		go pc.persistToDisk(key, value, ttl)
	}

	return nil
}

func (pc *PersistentCache) Get(key []byte) ([]byte, error) {
	log.Infof("PersistentCache.Get: key=%s", string(key))
	// Try memory cache first (fastest)
	data, err := pc.memoryCache.Get(key)
	if err == nil {
		return data, nil
	}

	// Try disk cache if memory miss and disk is enabled
	if pc.enabled {
		if diskData := pc.loadFromDisk(key); diskData != nil {
			// Restore to memory cache for future hits
			pc.memoryCache.Set(key, diskData, 3600) // 1 hour default TTL for restored data
			return diskData, nil
		}
	}

	return nil, fmt.Errorf("cache miss")
}

func (pc *PersistentCache) EntryCount() int64 {
	return pc.memoryCache.EntryCount()
}

func (pc *PersistentCache) Del(key []byte) {
	log.Infof("PersistentCache.Del: key=%s", string(key))
	pc.memoryCache.Del(key)

	if pc.enabled {
		go pc.deleteFromDisk(key)
	}
}

// persistToDisk saves cache entry to disk
func (pc *PersistentCache) persistToDisk(key []byte, value []byte, ttl int) {
	filename := pc.getFilePath(key)

	entry := CacheEntry{
		Data:      value,
		Timestamp: time.Now().Unix(),
		TTL:       ttl,
	}

	data, err := json.Marshal(entry)
	if err != nil {
		log.Errorf("Persistent Cache: Failed to marshal cache entry: %v", err)
		return
	}

	err = os.WriteFile(filename, data, filePermissions)
	if err != nil {
		log.Errorf("Persistent Cache: Failed to write cache file %s: %v", filename, err)
	}
}

// loadFromDisk loads cache entry from disk
func (pc *PersistentCache) loadFromDisk(key []byte) []byte {
	filename := pc.getFilePath(key)

	data, err := os.ReadFile(filename)
	if err != nil {
		return nil // File doesn't exist or can't be read
	}

	var entry CacheEntry
	err = json.Unmarshal(data, &entry)
	if err != nil {
		log.Errorf("Persistent Cache: Failed to unmarshal cache file %s: %v", filename, err)
		// Delete corrupted file
		os.Remove(filename)
		return nil
	}

	// Check if entry is still valid
	if time.Now().Unix()-entry.Timestamp > int64(entry.TTL) {
		// Entry expired, delete file
		os.Remove(filename)
		return nil
	}

	return entry.Data
}

// deleteFromDisk removes cache file from disk
func (pc *PersistentCache) deleteFromDisk(key []byte) {
	filename := pc.getFilePath(key)
	os.Remove(filename) // Ignore errors for deletion
}

// getFilePath generates a safe filename for cache key
func (pc *PersistentCache) getFilePath(key []byte) string {
	// Create a safe filename using SHA256 hash
	hash := sha256.Sum256(key)
	filename := fmt.Sprintf("%x.cache", hash)
	return filepath.Join(pc.cacheDir, filename)
}

// CleanExpiredFiles removes cache files older than 30 days (keeps last 30 days)
func (pc *PersistentCache) CleanExpiredFiles() error {
	log.Info("PersistentCache.CleanExpiredFiles called")
	if !pc.enabled {
		return nil
	}

	entries, err := os.ReadDir(pc.cacheDir)
	if err != nil {
		return err
	}

	// Calculate 30 days ago timestamp
	thirtyDaysAgo := time.Now().AddDate(0, 0, -30).Unix()

	cleaned := 0
	kept := 0
	for _, entry := range entries {
		if !entry.IsDir() && filepath.Ext(entry.Name()) == ".cache" {
			filePath := filepath.Join(pc.cacheDir, entry.Name())

			// Read and check age
			data, err := os.ReadFile(filePath)
			if err != nil {
				continue
			}

			var cacheEntry CacheEntry
			if json.Unmarshal(data, &cacheEntry) == nil {
				if cacheEntry.Timestamp < thirtyDaysAgo {
					// File is older than 30 days, remove it
					os.Remove(filePath)
					cleaned++
				} else {
					// File is within last 30 days, keep it
					kept++
				}
			}
		}
	}

	if cleaned > 0 || kept > 0 {
		log.Infof("Persistent Cache: Cleaned %d old files, kept %d recent files (last 30 days)", cleaned, kept)
	}

	return nil
}

// GetStats returns cache statistics
func (pc *PersistentCache) GetStats() map[string]interface{} {
	log.Info("PersistentCache.GetStats called")
	stats := map[string]interface{}{
		"memory_entries": pc.memoryCache.EntryCount(),
		"disk_enabled":   pc.enabled,
		"cache_dir":      pc.cacheDir,
	}

	if pc.enabled {
		// Count disk files
		entries, err := os.ReadDir(pc.cacheDir)
		if err == nil {
			diskFiles := 0
			for _, entry := range entries {
				if !entry.IsDir() && filepath.Ext(entry.Name()) == ".cache" {
					diskFiles++
				}
			}
			stats["disk_files"] = diskFiles
		}
	}

	return stats
}
