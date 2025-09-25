package utils

import (
	"crypto/sha1"
	"fmt"
	"slices"
	"strings"

	"gitlab.com/dx616b/streamx/internal/prowlarr"
)


// ObscureAPIKey obscures sensitive API keys for logging
func ObscureAPIKey(key string) string {
	if key == "" {
		return ""
	}
	if len(key) <= 8 {
		return "***"
	}
	return key[:4] + "..." + key[len(key)-4:]
}

// MaskURL obscures sensitive URLs for logging by showing protocol and domain only
func MaskURL(url string) string {
	if url == "" {
		return ""
	}

	if strings.Contains(url, "://") {
		parts := strings.SplitN(url, "://", 2)
		protocol := parts[0]
		rest := parts[1]

		if strings.Contains(rest, "/") {
			domain := strings.SplitN(rest, "/", 2)[0]
			return fmt.Sprintf("%s://%s/***", protocol, domain)
		} else if strings.Contains(rest, "@") {
			// Handle URLs with credentials (e.g., http://user:pass@domain.com)
			domain := strings.SplitN(rest, "@", 2)[1]
			return fmt.Sprintf("%s://***@%s", protocol, domain)
		} else {
			return fmt.Sprintf("%s://%s", protocol, rest)
		}
	}

	return "***"
}

// GenerateIndexerSignature creates a unique signature for indexer list
func GenerateIndexerSignature(indexers []*prowlarr.Indexer) string {
	if len(indexers) == 0 {
		return "empty"
	}
	
	// Create a signature based on indexer IDs, names, and enabled status
	var parts []string
	for _, indexer := range indexers {
		part := fmt.Sprintf("%d:%s:%t", indexer.ID, indexer.Name, indexer.Enable)
		parts = append(parts, part)
	}
	
	// Sort to ensure consistent signature regardless of order
	slices.Sort(parts)
	combined := strings.Join(parts, "|")
	
	// Create SHA1 hash for compact signature
	hasher := sha1.New()
	hasher.Write([]byte(combined))
	return fmt.Sprintf("%x", hasher.Sum(nil))[:16] // Use first 16 chars
}

