package utils

import "strings"

// NormalizeQualitySource normalizes quality source types to merge variants
// This ensures consistent handling across sorting, filtering, and statistics
// Examples: "web-dl", "web dl", "webdl" -> "web-dl"
func NormalizeQualitySource(quality string) string {
	if quality == "" {
		return quality
	}

	// Normalize: lowercase, trim spaces, remove common separators for comparison
	normalized := strings.ToLower(strings.TrimSpace(quality))
	normalized = strings.ReplaceAll(normalized, "-", "")
	normalized = strings.ReplaceAll(normalized, "_", "")
	normalized = strings.ReplaceAll(normalized, " ", "")

	// Map variants to canonical form (merge spelling variants, keep distinct types separate)
	switch normalized {
	case "webdl":
		return "web-dl"
	case "webrip":
		return "webrip"
	case "bluray":
		return "bluray"
	case "brrip":
		return "brrip"
	case "brremux", "bdremux", "blurayremux":
		return "brremux"
	case "hdtv":
		return "hdtv"
	case "xvid":
		return "xvid"
	case "hdrip":
		return "hdrip"
	case "dvdrip":
		return "dvdrip"
	case "dvd":
		return "dvd"
	case "cam":
		return "cam"
	case "telesync", "ts":
		return "telesync"
	case "tc":
		return "tc"
	case "screener", "scr":
		return "screener"
	case "predvd":
		return "predvd"
	case "dvdscr":
		return "dvdscr"
	case "tvrip":
		return "tvrip"
	case "sdtv":
		return "sdtv"
	case "pdtv":
		return "pdtv"
	default:
		// Return original if no normalization needed
		return quality
	}
}



