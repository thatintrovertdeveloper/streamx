package main

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/gofiber/fiber/v2"
	"github.com/gofiber/fiber/v2/middleware/compress"
	"github.com/gofiber/fiber/v2/middleware/cors"
	"github.com/gofiber/fiber/v2/middleware/logger"
	"github.com/gofiber/fiber/v2/middleware/recover"
	_ "github.com/joho/godotenv/autoload"
	log "gitlab.com/dx616b/streamx/internal/logging"
	"gitlab.com/dx616b/streamx/internal/prowlarr"

	"gitlab.com/dx616b/streamx/internal/addon"
	cfgfile "gitlab.com/dx616b/streamx/internal/config"
	"gitlab.com/dx616b/streamx/internal/handlers"
	"gitlab.com/dx616b/streamx/internal/services"
	"gitlab.com/dx616b/streamx/internal/static"
)

// Simple config - just use YAML directly

// getMapKeys returns the keys of a map for debugging
func getMapKeys(m map[string]interface{}) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	return keys
}

var (
	maskedPathPattern = regexp.MustCompile(`^/([\w%]+)/(?:configure|stream|download|manifest)`)
	version           = "2.2.3-dev"
	// current in-memory YAML configuration; updated when UI saves new config
	yamlCfg map[string]interface{}

	// runtime HTTP/S server state for dynamic SSL handling
	httpsApp        *fiber.App
	httpsErrChan    chan error
	sslEnabled      bool
	hostIP          string
	sslDomain       string
	httpsStartMutex sync.Mutex
	// Global cert directory chosen at startup (persisted config dir preferred)
	certDirGlobal string
)

// LogLevel represents different logging levels
type LogLevel int

const (
	LogLevelDebug LogLevel = iota
	LogLevelInfo
	LogLevelWarn
	LogLevelError
	LogLevelFatal
)

// Global log level variable
var currentLogLevel LogLevel = LogLevelInfo

// configureLogging sets up the logging level based on configuration
func configureLogging(level string) error {
	// Normalize log level string
	level = strings.ToLower(strings.TrimSpace(level))

	var logLevel LogLevel
	switch level {
	case "debug":
		logLevel = LogLevelDebug
	case "info":
		logLevel = LogLevelInfo
	case "warn", "warning":
		logLevel = LogLevelWarn
	case "error":
		logLevel = LogLevelError
	case "fatal":
		logLevel = LogLevelFatal
	default:
		// Try to parse numeric level
		switch level {
		case "0":
			logLevel = LogLevelDebug
		case "1":
			logLevel = LogLevelInfo
		case "2":
			logLevel = LogLevelWarn
		case "3":
			logLevel = LogLevelError
		case "4":
			logLevel = LogLevelFatal
		default:
			return fmt.Errorf("invalid log level: %s (valid options: debug, info, warn, error, fatal)", level)
		}
	}

	// Set the global log level
	currentLogLevel = logLevel

	// Configure Fiber's log level
	switch logLevel {
	case LogLevelDebug:
		log.SetLevel(log.LevelDebug)
	case LogLevelInfo:
		log.SetLevel(log.LevelInfo)
	case LogLevelWarn:
		log.SetLevel(log.LevelWarn)
	case LogLevelError:
		log.SetLevel(log.LevelError)
	case LogLevelFatal:
		log.SetLevel(log.LevelFatal)
	}

	// Set the log level in the addon package as well
	addon.SetLogLevel(addon.LogLevel(logLevel))

	// Log the configuration
	log.Infof("Logging configured to %s level", strings.ToUpper(level))

	return nil
}

// GetLogLevelString returns the current log level as a string
func GetLogLevelString() string {
	switch currentLogLevel {
	case LogLevelDebug:
		return "debug"
	case LogLevelInfo:
		return "info"
	case LogLevelWarn:
		return "warn"
	case LogLevelError:
		return "error"
	case LogLevelFatal:
		return "fatal"
	default:
		return "info"
	}
}

// maskURL masks sensitive parts of URLs for logging
func maskURL(url string) string {
	if url == "" {
		return "[not configured]"
	}
	// Simple URL masking - replace middle part with asterisks
	if len(url) > 10 {
		return url[:4] + "****" + url[len(url)-4:]
	}
	return "****"
}

func main() {
	// Load YAML config
	cfgPath := cfgfile.GetConfigFilePath()
	yamlCfg, err := cfgfile.LoadConfig(cfgPath)
	if err != nil {
		log.Warnf("Failed to load YAML config: %v", err)
		yamlCfg = make(map[string]interface{})
	}

	// Configure logging
	if logLevel, ok := yamlCfg["logLevel"].(string); ok && logLevel != "" {
		configureLogging(logLevel)
	} else {
		configureLogging("info")
	}

	// Initialize centralized log buffer
	log.InitializeLogBuffer(1000) // Keep last 1000 log entries

	// Initialize addon
	add := initializeAddon()

	// Startup banner
	log.Infof("StreamX v%s starting", version)
	log.Infof("  - Log Level: %s", GetLogLevelString())
	log.Infof("  - Configuration: Use web UI at /configure")

	// Set up signal handling for graceful shutdown
	signalChan := make(chan os.Signal, 1)
	signal.Notify(signalChan, os.Interrupt, syscall.SIGTERM)

	// Apply YAML configuration to addon
	applyYAMLConfiguration(yamlCfg, add, "startup")

	// Check if precache data exists and populate if missing (after discovery sources are registered)
	add.EnsurePrecacheData()

	// Initialize cache UI handler after configuration is applied
	// Ensure database is available before creating handler
	db := add.GetDatabase()
	if db == nil {
		log.Fatalf("Fatal: Database is nil when initializing CacheUIHandler - this should never happen")
	}
	cacheUIHandler := handlers.NewCacheUIHandler(db, add.GetProwlarrClient(), add.GetCacheService(), add.GetTorrentService(), add.GetCacheOptimizationService(), add.GetTraktService(), add.GetTMDBService(), add.GetCinemetaClient())
	// Wire precache service to cache UI handler for caching database items
	if add.GetPrecacheService() != nil {
		cacheUIHandler.SetPrecacheService(add.GetPrecacheService())
		log.Debug("Server: Wired precache service to cache UI handler")
	}

	// After applying YAML, log final consolidated configuration status so only
	// the final state (env + YAML) is reported to avoid contradictions.
	logConfigurationStatus(yamlCfg)

	// Final-stage consolidated logs for all main configurable services
	// Prowlarr
	if add.GetProwlarrClient() != nil {
		log.Infof("Final: Prowlarr configured (client available), tags=%s", add.GetProwlarrTags())
	} else {
		log.Infof("Final: Prowlarr not configured")
	}

	// Trakt
	if add.GetTraktService() != nil && add.GetTraktService().IsConfigured() {
		log.Infof("Final: Trakt configured")
	} else {
		log.Infof("Final: Trakt not configured")
	}

	// Transmission (presence is based on TransmissionService URL/auth)
	if ts := add.GetTransmissionService(); ts != nil {
		log.Infof("Final: Transmission: url=%s", ts.GetURL())
	} else {
		log.Infof("Final: Transmission service not initialized")
	}

	// Default search settings
	if add.HasDefaultSearchSettings() {
		log.Infof("Final: Default search settings loaded from YAML")
	} else {
		log.Infof("Final: No default search settings configured in YAML")
	}

	// Cache service
	if cs := add.GetCacheService(); cs != nil {
		log.Infof("Final: Cache service initialized")
	} else {
		log.Infof("Final: Cache service not initialized")
	}

	// Torrent service
	if add.GetTorrentService() != nil {
		log.Infof("Final: Torrent service initialized")
	} else {
		log.Infof("Final: Torrent service not initialized")
	}

	// Database health
	if db := add.GetDatabase(); db != nil {
		if err := db.HealthCheck(); err == nil {
			log.Infof("Final: Database healthy (PostgreSQL)")
		} else {
			log.Warnf("Final: Database health check failed: %v", err)
		}
	} else {
		log.Infof("Final: No database initialized - using legacy cache")
	}

	// SSL/certs diagnostic
	certDirToCheck := certDirGlobal
	if certDirToCheck == "" {
		certDirToCheck = "/etc/streamx/ssl"
	}
	certFile := certDirToCheck + "/server.pem"
	keyFile := certDirToCheck + "/server.key"
	if st, err := os.Stat(certFile); err == nil && st.Size() > 0 {
		log.Infof("Final: SSL cert found at %s (%d bytes)", certFile, st.Size())
	} else {
		log.Infof("Final: SSL cert not found at %s", certFile)
	}
	if st, err := os.Stat(keyFile); err == nil && st.Size() > 0 {
		log.Infof("Final: SSL key found at %s (%d bytes)", keyFile, st.Size())
	} else {
		log.Infof("Final: SSL key not found at %s", keyFile)
	}

	// Start background services
	add.StartBackgroundServices()

	// HTTP server setup
	app := setupHTTPServer(add, cacheUIHandler)

	// HTTPS server setup if SSL is enabled
	// Use package-level variables (avoid shadowing) so shutdown/start operate
	// on the same httpsApp and httpsErrChan instances across goroutines.
	httpsErrChan = nil
	sslEnabled = false
	hostIP = ""
	sslDomain = ""

	// Get SSL config from YAML
	if ssl, ok := yamlCfg["ssl"].(map[string]interface{}); ok {
		if enabled, _ := ssl["enabled"].(bool); enabled {
			sslEnabled = true
		}
		if hip, _ := ssl["host_ip"].(string); hip != "" {
			hostIP = hip
		}
		if dom, _ := ssl["domain"].(string); dom != "" {
			sslDomain = dom
		}
	}

	// Ensure SSL_DOMAIN is derived if not explicitly set (matches start-streamx.sh behavior)
	if sslDomain == "" && hostIP != "" {
		formattedIP := strings.ReplaceAll(hostIP, ".", "-")
		sslDomain = formattedIP + ".my.local-ip.co"
		// export into environment for any subprocesses or scripts
		os.Setenv("SSL_DOMAIN", sslDomain)
		log.Infof("Derived SSL domain from HOST_IP: %s", sslDomain)
	}

	// Attempt to refresh certificates from remote provider (replicates renew-certs.sh using wget)
	// Only run refresh logic if SSL is enabled and we have a host/IP or SSL_DOMAIN to request certs for
	log.Debugf("SSL diagnostics before refresh: sslEnabled=%t, sslDomain=%s, hostIP=%s, cfgPath=%s, yamlCfgPresent=%t",
		sslEnabled, sslDomain, hostIP, cfgPath, yamlCfg != nil)

	if sslEnabled {
		if sslDomain == "" && hostIP == "" {
			log.Warnf("SSL is enabled but neither SSL_DOMAIN nor HOST_IP are set; skipping cert refresh and disabling HTTPS")
			sslEnabled = false
		} else {
			// Use a single persisted certificate directory: /etc/streamx/ssl
			// Ensure it exists so cert downloads and checks can read/write there.
			certDir := "/etc/streamx/ssl"
			_ = os.MkdirAll(certDir, 0755)
			// persist global choice
			certDirGlobal = certDir
			// Startup-only retry loop: try a few times synchronously before proceeding
			startupAttempts := 3
			startupDelay := 5 * time.Second
			var startupErr error
			for i := 1; i <= startupAttempts; i++ {
				startupErr = refreshCertsIfNeeded(certDir, 30)
				if startupErr == nil {
					log.Infof("Initial cert refresh successful on attempt %d", i)
					break
				}
				log.Warnf("Initial cert refresh attempt %d/%d failed: %v", i, startupAttempts, startupErr)
				if i < startupAttempts {
					time.Sleep(startupDelay)
				}
			}
			if startupErr != nil {
				log.Warnf("Initial cert refresh did not succeed after %d attempts: %v", startupAttempts, startupErr)
				// attach diagnostic to log: check cert files
				if st, err := os.Stat(certDir + "/server.pem"); err == nil {
					log.Debugf("cert file exists: %d bytes", st.Size())
				} else {
					log.Debugf("cert file stat error: %v", err)
				}
				if st, err := os.Stat(certDir + "/server.key"); err == nil {
					log.Debugf("key file exists: %d bytes", st.Size())
				} else {
					log.Debugf("key file stat error: %v", err)
				}
			}

			// Then schedule weekly refresh similar to cron in the original script (runs in background)
			go func() {
				ticker := time.NewTicker(7 * 24 * time.Hour)
				defer ticker.Stop()
				for range ticker.C {
					if err := refreshCertsIfNeeded(certDir, 30); err != nil {
						log.Warnf("Scheduled cert refresh failed: %v", err)
					} else {
						log.Infof("Scheduled cert refresh: certificates refreshed in %s", certDir)
						// If HTTPS is running, restart it to pick up new certs
						restartHTTPSIfRunning(certDir, yamlCfg, add, cacheUIHandler)
					}
				}
			}()
		}
	} else {
		log.Infof("SSL disabled by configuration; skipping cert refresh")
	}
	if sslEnabled {
		httpsApp = setupHTTPSServer(yamlCfg, add, cacheUIHandler)
		httpsErrChan = make(chan error, 1)

		// Start HTTPS server in goroutine - graceful handling of SSL certificate issues
		go func() {
			// use the certDir determined during startup refresh attempts (persisted directory)
			useDir := certDirGlobal
			if useDir == "" {
				useDir = "/etc/streamx/ssl"
			}
			certFile := useDir + "/server.pem"
			keyFile := useDir + "/server.key"

			// Check if certificates exist before attempting to start HTTPS server
			if _, err := os.Stat(certFile); os.IsNotExist(err) {
				log.Errorf("HTTPS server cannot start: certificate file %s not found (checked in %s)", certFile, useDir)
				httpsErrChan <- fmt.Errorf("SSL certificates not found - HTTPS server disabled")
				return
			}
			if _, err := os.Stat(keyFile); os.IsNotExist(err) {
				log.Errorf("HTTPS server cannot start: private key file %s not found (checked in %s)", keyFile, useDir)
				httpsErrChan <- fmt.Errorf("SSL private key not found - HTTPS server disabled")
				return
			}

			log.Debugf("Starting HTTPS server on :7443 with SSL domain: %s (certs from %s)", os.Getenv("SSL_DOMAIN"), useDir)
			if err := httpsApp.ListenTLS(":7443", certFile, keyFile); err != nil {
				log.Errorf("HTTPS server failed to start: %v", err)
				httpsErrChan <- err
			} else {
				log.Infof("HTTPS server started successfully on :7443")
			}
		}()
	}

	// HTTP server error channel
	httpErrChan := make(chan error, 1)

	// Start HTTP server in goroutine
	go func() {
		log.Debugf("Starting HTTP server on :7000")
		if err := app.Listen(":7000"); err != nil {
			httpErrChan <- err
		}
	}()

	// Wait for shutdown signal or server error
	select {
	case sig := <-signalChan:
		log.Debugf("Received signal: %v, initiating graceful shutdown...", sig)

		// Create shutdown context with timeout
		shutdownCtx, shutdownCancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer shutdownCancel()

		// PostgreSQL handles WAL automatically
		log.Debug("Shutting down gracefully...")

		// Shutdown HTTP server
		log.Debug("Shutting down HTTP server...")
		if err := app.ShutdownWithContext(shutdownCtx); err != nil {
			log.Errorf("HTTP server shutdown error: %v", err)
		}

		// Shutdown HTTPS server if running
		if httpsApp != nil {
			log.Debug("Shutting down HTTPS server...")
			if err := httpsApp.ShutdownWithContext(shutdownCtx); err != nil {
				log.Errorf("HTTPS server shutdown error: %v", err)
			}
		}

		log.Debug("Graceful shutdown completed")

	case err := <-httpErrChan:
		log.Errorf("HTTP server error: %v", err)

	case err := <-httpsErrChan:
		// HTTPS server errors are non-fatal - log but don't exit
		log.Errorf("HTTPS server error: %v", err)
		log.Infof("Continuing with HTTP server only - HTTPS is disabled")
		httpsApp = nil // Mark HTTPS as disabled
	}
}

func logConfigurationStatus(yamlCfg map[string]interface{}) {
	// Log all configuration status for user awareness
	if yamlCfg != nil {
		// Check Prowlarr configuration
		if prowlarrSection, ok := yamlCfg["prowlarr"].(map[string]interface{}); ok {
			if url, ok := prowlarrSection["url"].(string); ok && url != "" {
				if apiKey, ok := prowlarrSection["apiKey"].(string); ok && apiKey != "" {
					tags := ""
					if t, ok := prowlarrSection["tags"].(string); ok {
						tags = t
					}
					log.Infof("Prowlarr: CONFIGURED (YAML) - URL: %s, Tags: %s", maskURL(url), tags)
				}
			}
		} else {
			log.Warnf("Prowlarr: NOT CONFIGURED - configure via web UI at /configure")
		}

		// Check Trakt configuration
		if traktSection, ok := yamlCfg["trakt"].(map[string]interface{}); ok {
			if apiKey, ok := traktSection["apiKey"].(string); ok && apiKey != "" {
				log.Infof("Trakt: CONFIGURED")
			}
		} else {
			log.Infof("Trakt: NOT CONFIGURED - optional feature")
		}

		// Check TMDB configuration
		if tmdbSection, ok := yamlCfg["tmdb"].(map[string]interface{}); ok {
			if apiKey, ok := tmdbSection["apiKey"].(string); ok && apiKey != "" {
				log.Infof("TMDB: CONFIGURED (key length: %d)", len(apiKey))
			} else {
				log.Warnf("TMDB: CONFIG SECTION FOUND but apiKey is empty")
			}
		} else {
			log.Infof("TMDB: NOT CONFIGURED - optional feature")
		}

		// Check log level
		if logLevel, ok := yamlCfg["logLevel"].(string); ok && logLevel != "" {
			log.Infof("Log Level: CONFIGURED - %s", logLevel)
		} else {
			log.Infof("Log Level: DEFAULT - info")
		}

		// Check SSL configuration
		sslEnabled := false
		if sslSection, ok := yamlCfg["ssl"].(map[string]interface{}); ok {
			if enabled, ok := sslSection["enabled"].(bool); ok {
				sslEnabled = enabled
			}
		}
		if !sslEnabled {
			sslEnabled = os.Getenv("SSL_ENABLED") == "true"
		}
		if sslEnabled {
			log.Infof("SSL: ENABLED - checking certificates...")
			certFound := false
			keyFound := false

			// Prefer persisted config directory, then certDirGlobal (if set), then legacy path
			candidateDirs := []string{}
			if cfgPath := cfgfile.GetConfigFilePath(); cfgPath != "" {
				if cfgDir := filepath.Dir(cfgPath); cfgDir != "" {
					if st, err := os.Stat(cfgDir); err == nil && st.IsDir() {
						candidateDirs = append(candidateDirs, cfgDir)
					}
				}
			}
			if certDirGlobal != "" {
				candidateDirs = append(candidateDirs, certDirGlobal)
			}
			candidateDirs = append(candidateDirs, "/etc/streamx/ssl")

			var foundDir string
			for _, d := range candidateDirs {
				cf := d + "/server.pem"
				kf := d + "/server.key"
				if st, err := os.Stat(cf); err == nil && st.Size() > 0 {
					if sk, err2 := os.Stat(kf); err2 == nil && sk.Size() > 0 {
						certFound = true
						keyFound = true
						foundDir = d
						break
					}
				}
			}

			if !certFound || !keyFound {
				// Log which candidate dirs were checked to aid debugging
				log.Warnf("SSL: Certificate or key not found in candidate dirs: %v", candidateDirs)
				log.Warnf("SSL: Configuration incomplete - HTTPS server may fail to start")
				log.Infof("SSL: Fix by placing certificates in one of the above dirs (persisted config dir preferred) or disable SSL")
			} else {
				log.Infof("SSL: Certificates found in %s - HTTPS server should work", foundDir)
			}
		} else {
			log.Infof("SSL: DISABLED - using HTTP only")
		}

		// Check host IP
		hostIP := ""
		if sslSection, ok := yamlCfg["ssl"].(map[string]interface{}); ok {
			if hip, ok := sslSection["host_ip"].(string); ok {
				hostIP = hip
			}
		}
		if hostIP == "" {
			hostIP = os.Getenv("HOST_IP")
		}
		if hostIP == "" {
			log.Infof("Host IP: NOT SET - optional for HTTP-only mode")
		} else {
			log.Infof("Host IP: %s - will be used for SSL certificates if available", hostIP)
		}

		// Downloads configuration (tag filtering removed - all downloads allowed if Transmission configured)
		log.Infof("Downloads: Enabled (all downloads allowed if Transmission configured)")

		log.Infof("Full YAML configuration loaded")
	} else {
		log.Infof("No YAML configuration found - using environment variables")
	}
}

// Configuration is now loaded directly from YAML file at startup

func initializeAddon() *addon.Addon {
	log.Info("initializeAddon called")
	opts := []addon.Option{
		addon.WithID("com.streamx.addon"),
		addon.WithName("StreamX"),
		addon.WithVersion(version),
	}

	return addon.New(opts...)
}

func applyYAMLConfiguration(yamlCfg map[string]interface{}, add *addon.Addon, origin string) {
	log.Infof("applyYAMLConfiguration called: origin=%s", origin)
	if yamlCfg == nil {
		log.Debugf("YAML config is nil, skipping application (source=%s)", origin)
		return
	}

	log.Debugf("Applying YAML configuration (source=%s), keys: %v", origin, getMapKeys(yamlCfg))

	// Apply Prowlarr configuration
	prowlarrConfigured := false
	if prowlarrValue, exists := yamlCfg["prowlarr"]; exists {
		log.Debugf("Prowlarr section exists, type: %T, value: %+v", prowlarrValue, prowlarrValue)
		if prowlarr, ok := prowlarrValue.(map[string]interface{}); ok {
			log.Debugf("Found Prowlarr section: %+v", prowlarr)
			if url, _ := prowlarr["url"].(string); url != "" {
				if apiKey, _ := prowlarr["apiKey"].(string); apiKey != "" {
					tags := ""
					if t, _ := prowlarr["tags"].(string); t != "" {
						tags = t
					}
					add.SetProwlarr(url, apiKey, tags)
					// Propagate the new client to services that hold a reference
					add.PropagateProwlarr()
					log.Infof("Applied Prowlarr configuration from YAML")
					prowlarrConfigured = true
				}
			}
		} else {
			log.Debugf("Prowlarr section is not map[string]interface{}, it's %T", prowlarrValue)
		}
	} else {
		log.Debugf("No Prowlarr section found in YAML")
	}

	// Fallback to environment variables if not configured via YAML
	if !prowlarrConfigured {
		if prowlarrURL := os.Getenv("PROWLARR_URL"); prowlarrURL != "" {
			if prowlarrAPIKey := os.Getenv("PROWLARR_API_KEY"); prowlarrAPIKey != "" {
				prowlarrTags := os.Getenv("PROWLARR_TAGS")
				add.SetProwlarr(prowlarrURL, prowlarrAPIKey, prowlarrTags)
				// Propagate the new client to services that hold a reference
				add.PropagateProwlarr()
				log.Infof("Applied Prowlarr configuration from environment variables")
			}
		}
	}

	// Apply Trakt configuration
	if trakt, ok := yamlCfg["trakt"].(map[string]interface{}); ok {
		if apiKey, _ := trakt["apiKey"].(string); apiKey != "" {
			add.SetTraktAPIKey(apiKey)
			log.Infof("Applied Trakt configuration from YAML")
		}
	}

	// Apply TMDB configuration
	if tmdb, ok := yamlCfg["tmdb"].(map[string]interface{}); ok {
		log.Debugf("TMDB config section found: %+v", tmdb)
		if apiKey, _ := tmdb["apiKey"].(string); apiKey != "" {
			add.SetTmdbAPIKey(apiKey)
			log.Infof("Applied TMDB configuration from YAML (key length: %d)", len(apiKey))
		} else {
			log.Warn("TMDB config section found but apiKey is empty or not a string")
		}
	} else {
		log.Debug("No TMDB config section found in YAML")
	}

	// Apply OMDB configuration
	if omdb, ok := yamlCfg["omdb"].(map[string]interface{}); ok {
		log.Debugf("OMDB config section found: %+v", omdb)
		if apiKey, _ := omdb["apiKey"].(string); apiKey != "" {
			add.SetOMDBAPIKey(apiKey)
			log.Infof("Applied OMDB configuration from YAML (key length: %d)", len(apiKey))
		} else {
			log.Warn("OMDB config section found but apiKey is empty or not a string")
		}
	} else {
		log.Debug("No OMDB config section found in YAML")
	}

	// Apply Transmission configuration
	if transmission, ok := yamlCfg["transmission"].(map[string]interface{}); ok {
		transmissionService := add.GetTransmissionService()
		if url, _ := transmission["url"].(string); url != "" {
			user, _ := transmission["username"].(string)
			pass, _ := transmission["password"].(string)
			transmissionService.UpdateConnection(url, user, pass)
		}
		// Seeding limits
		if rl, _ := transmission["seedRatioLimit"].(string); rl != "" {
			transmissionService.SetSeedingLimits(rl, "")
		}
		if il, _ := transmission["idleSeedingLimitMinutes"].(string); il != "" {
			transmissionService.SetSeedingLimits("", il)
		}
		log.Infof("Applied Transmission configuration from YAML")
	}

	// Apply Downloads configuration
	if downloads, ok := yamlCfg["downloads"].(map[string]interface{}); ok {
		// Download tag filtering removed - downloads work if Transmission is configured
		log.Infof("Downloads: All downloads allowed if Transmission configured")

		if torrentSvc := add.GetTorrentService(); torrentSvc != nil {
			// Set the YAML configuration for unified config access
			torrentSvc.SetConfig(yamlCfg)

			if v, ok := downloads["autoDeleteCompleted"].(bool); ok {
				torrentSvc.SetAutoDelete(v)
			}
			if v, ok := downloads["cleanupIntervalMinutes"].(string); ok && v != "" {
				if mins, err := strconv.Atoi(v); err == nil && mins > 0 {
					torrentSvc.SetCleanupInterval(time.Duration(mins) * time.Minute)
				}
			}
		}
		if v, ok := downloads["seriesDebug"].(bool); ok {
			if seriesSvc := add.GetSeriesService(); seriesSvc != nil {
				seriesSvc.SetVerboseDebug(v)
			}
		}
		if traktSvc := add.GetTraktService(); traktSvc != nil {
			if tagsValue, ok := downloads["tags"].(string); ok && tagsValue != "" {
				ids := resolveProwlarrTagIDs(tagsValue, add.GetProwlarrClient())
				if len(ids) > 0 {
					traktSvc.SetDefaultProwlarrTags(ids)
				}
			}
		}
	}

	// Apply Search configuration
	if search, ok := yamlCfg["search"].(map[string]interface{}); ok {
		// Include cache section in search config if available (for pruneTopN, minScore, etc.)
		// This allows SetDefaultSearchSettings to read cache settings
		if cache, ok := yamlCfg["cache"].(map[string]interface{}); ok {
			search["cache"] = cache
		} else {
			// If no cache section exists, create one from search section for backward compatibility
			// (pruneTopN might be in search section)
			search["cache"] = map[string]interface{}{}
		}
		add.SetDefaultSearchSettings(search)
		// If pruneTopN provided in YAML, set cache service default
		// Check cache section first, then search section for backward compatibility
		pruneTopNFound := false
		if cache, ok := yamlCfg["cache"].(map[string]interface{}); ok {
			if v, ok := cache["pruneTopN"].(int); ok && v > 0 {
				if add.GetCacheService() != nil {
					add.GetCacheService().SetDefaultPruneTopN(v)
					log.Infof("Applied pruneTopN=%d from YAML cache section to CacheService", v)
					pruneTopNFound = true
				}
			} else if v, ok := cache["pruneTopN"].(string); ok && v != "" {
				if n, err := strconv.Atoi(v); err == nil && add.GetCacheService() != nil {
					add.GetCacheService().SetDefaultPruneTopN(n)
					log.Infof("Applied pruneTopN=%d from YAML cache section to CacheService", n)
					pruneTopNFound = true
				}
			}
		}
		// Backward compatibility: also check search section
		if !pruneTopNFound {
			if v, ok := search["pruneTopN"].(string); ok && v != "" {
				if n, err := strconv.Atoi(v); err == nil && add.GetCacheService() != nil {
					add.GetCacheService().SetDefaultPruneTopN(n)
					log.Infof("Applied pruneTopN=%d from YAML search section to CacheService (backward compatibility)", n)
				}
			}
		}
		// If minScore provided in YAML, export to env as fallback for filtering
		if v, ok := search["minScore"].(string); ok && v != "" {
			os.Setenv("FILTER_MIN_SCORE", v)
			log.Infof("Applied minScore=%s from YAML (env FILTER_MIN_SCORE)", v)
		}

		// If minSeeders provided in YAML, set cache service default min seeders
		if v, ok := search["minSeeders"].(string); ok && v != "" {
			if n, err := strconv.Atoi(v); err == nil && add.GetCacheService() != nil {
				add.GetCacheService().SetDefaultMinSeeders(n)
				log.Infof("Applied minSeeders=%d from YAML to CacheService", n)
			}
		}

		// If forcedDiscoverySeasons provided in YAML, apply to episode discovery service
		if v, ok := search["forcedDiscoverySeasons"].(string); ok && v != "" {
			if n, err := strconv.Atoi(v); err == nil {
				// Try to reach the episode discovery service via CacheService to avoid
				// referencing unexported addon fields directly.
				if cs := add.GetCacheService(); cs != nil {
					cs.SetEpisodeDiscoveryForcedSeasons(n)
					log.Infof("Applied forcedDiscoverySeasons=%d from YAML to EpisodeDiscoveryService", n)
				}
			}
		}

		// Register FilteringService provider for global minSeeders to ensure
		// request-time filtering reads the same runtime default as CacheService.
		// No global providers needed - user config is the single source of truth
		log.Infof("Applied Search configuration from YAML")
	}

	log.Debugf("Finished applying YAML configuration (source=%s)", origin)
}

func setupHTTPServer(add *addon.Addon, cacheUIHandler *handlers.CacheUIHandler) *fiber.App {
	log.Info("setupHTTPServer called")
	app := fiber.New(fiber.Config{
		AppName:      "StreamX",
		ReadTimeout:  30 * time.Second,
		WriteTimeout: 30 * time.Second,
		IdleTimeout:  120 * time.Second,
	})

	// Add middleware
	app.Use(cors.New())
	app.Use(compress.New(compress.Config{
		Level: compress.LevelBestSpeed, // Use fastest compression for better performance
	}))
	app.Use(recover.New(recover.Config{
		EnableStackTrace: true,
	}))

	// Add HTTP caching headers for better performance
	app.Use(func(c *fiber.Ctx) error {
		// Add cache headers for static responses
		if c.Path() == "/manifest.json" || c.Path() == "/configure" {
			c.Set("Cache-Control", "public, max-age=300") // 5 minutes
		}
		return c.Next()
	})

	// Only enable HTTP request logging for debug level
	if currentLogLevel <= LogLevelDebug {
		app.Use(logger.New(logger.Config{
			CustomTags: map[string]logger.LogFunc{
				"maskedPath": func(output logger.Buffer, c *fiber.Ctx, data *logger.Data, extraParam string) (int, error) {
					urlPath := c.Path()
					loc := maskedPathPattern.FindStringSubmatchIndex(urlPath)
					if len(loc) > 3 {
						return output.WriteString(urlPath[:loc[2]] + "***" + urlPath[loc[3]:])
					} else {
						return output.WriteString(urlPath)
					}
				},
			},
			// Minimal format: omit time/level so central logger controls the level token
			Format: "${status} | ${latency} | ${ip} | ${method} | ${maskedPath} | ${error}\n",
			// Keep time formatting options but not included in output
			TimeFormat:   "15:04:05",
			TimeZone:     "Local",
			TimeInterval: 500 * time.Millisecond,
			Output:       os.Stdout,
			// Disable fiber's own colors so our central logger handles colorization
			DisableColors: true,
		}))
	}

	// Provide a closure to wire userData into CacheRequestService without import cycles
	add.RegisterCacheUISetUserData(func(ud services.UserDataInterface) {
		cacheUIHandler.SetUserData(ud)
	})

	// Allow addon to propagate updated Prowlarr clients to the cache UI handler services
	add.RegisterProwlarrPropagation(func(p *prowlarr.Prowlarr) {
		cacheUIHandler.SetProwlarrClient(p)
	})

	// Initialize OMDB handler
	omdbHandler := handlers.NewOMDBHandler(add)

	// Initialize precache handler
	precacheHandler := handlers.NewPrecacheHandler(add)

	// Register all routes
	setupRoutes(app, add, cacheUIHandler, omdbHandler, precacheHandler)

	return app
}

func setupHTTPSServer(yamlCfg map[string]interface{}, add *addon.Addon, cacheUIHandler *handlers.CacheUIHandler) *fiber.App {
	log.Info("setupHTTPSServer called")
	// Get HOST_IP from YAML config or environment
	hostIP := ""
	if yamlCfg != nil {
		if sslSection, ok := yamlCfg["ssl"].(map[string]interface{}); ok {
			if hip, ok := sslSection["host_ip"].(string); ok {
				hostIP = hip
			}
		}
	}
	if hostIP == "" {
		hostIP = os.Getenv("HOST_IP")
	}

	// Log the SSL configuration being used
	log.Infof("SSL Configuration - Enabled: %t, Host IP: %s", true, hostIP)
	httpsApp := fiber.New(fiber.Config{
		AppName:      "StreamX SSL",
		ReadTimeout:  30 * time.Second,
		WriteTimeout: 30 * time.Second,
		IdleTimeout:  120 * time.Second,
	})

	// Add same middleware as HTTP server
	httpsApp.Use(cors.New())
	httpsApp.Use(compress.New(compress.Config{
		Level: compress.LevelBestSpeed, // Use fastest compression for better performance
	}))
	httpsApp.Use(recover.New(recover.Config{
		EnableStackTrace: true,
	}))

	// Add HTTP caching headers for HTTPS server
	httpsApp.Use(func(c *fiber.Ctx) error {
		// Add cache headers for static responses
		if c.Path() == "/manifest.json" || c.Path() == "/configure" {
			c.Set("Cache-Control", "public, max-age=300") // 5 minutes
		}
		return c.Next()
	})

	// Add logging middleware for HTTPS server (only for debug level)
	if currentLogLevel <= LogLevelDebug {
		httpsApp.Use(logger.New(logger.Config{
			CustomTags: map[string]logger.LogFunc{
				"maskedPath": func(output logger.Buffer, c *fiber.Ctx, data *logger.Data, extraParam string) (int, error) {
					urlPath := c.Path()
					loc := maskedPathPattern.FindStringSubmatchIndex(urlPath)
					if len(loc) > 3 {
						return output.WriteString(urlPath[:loc[2]] + "***" + urlPath[loc[3]:])
					} else {
						return output.WriteString(urlPath)
					}
				},
			},
			// Minimal format for HTTPS: omit time/level so central logger controls the level token
			Format:       "${status} | ${latency} | ${ip} | ${method} | ${maskedPath} | ${error} [HTTPS]\n",
			TimeFormat:   "15:04:05",
			TimeZone:     "Local",
			TimeInterval: 500 * time.Millisecond,
			Output:       os.Stdout,
			// Disable fiber's own colors to avoid double-coloring
			DisableColors: true,
		}))
	}

	// Initialize OMDB handler
	omdbHandler := handlers.NewOMDBHandler(add)

	// Initialize precache handler
	precacheHandler := handlers.NewPrecacheHandler(add)

	// Register all routes
	setupRoutes(httpsApp, add, cacheUIHandler, omdbHandler, precacheHandler)

	return httpsApp
}

// restartHTTPSIfRunning attempts to gracefully restart the HTTPS server if it's
// currently running so renewed certificates are picked up.
func restartHTTPSIfRunning(certDir string, yamlCfg map[string]interface{}, add *addon.Addon, cacheUIHandler *handlers.CacheUIHandler) {
	go func() {
		httpsStartMutex.Lock()
		defer httpsStartMutex.Unlock()

		if httpsApp == nil {
			log.Debug("restartHTTPSIfRunning: HTTPS not running, nothing to restart")
			return
		}

		log.Infof("restartHTTPSIfRunning: restarting HTTPS server to pick up renewed certs from %s", certDir)

		// shutdown existing
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		if err := httpsApp.ShutdownWithContext(ctx); err != nil {
			log.Warnf("restartHTTPSIfRunning: failed to shutdown HTTPS server: %v", err)
		}
		httpsApp = nil

		// create new app and start
		httpsApp = setupHTTPSServer(yamlCfg, add, cacheUIHandler)
		httpsErrChan = make(chan error, 1)

		certFile := certDir + "/server.pem"
		keyFile := certDir + "/server.key"

		// start listener (blocking in goroutine)
		go func() {
			if err := httpsApp.ListenTLS(":7443", certFile, keyFile); err != nil {
				log.Errorf("restartHTTPSIfRunning: HTTPS server failed to start: %v", err)
				httpsErrChan <- err
			} else {
				log.Infof("restartHTTPSIfRunning: HTTPS server started successfully on :7443")
			}
		}()
	}()
}

// refreshCertsIfNeeded downloads certs from local-ip.co if current cert is missing or expires within 'renewDays'.
func refreshCertsIfNeeded(certDir string, renewDays int) error {
	certFile := certDir + "/server.pem"
	keyFile := certDir + "/server.key"
	chainFile := certDir + "/chain.pem"

	need := false
	if _, err := os.Stat(certFile); os.IsNotExist(err) {
		need = true
	} else {
		// check expiration
		out, err := runCommandOutput("openssl", "x509", "-enddate", "-noout", "-in", certFile)
		if err != nil {
			need = true
		} else {
			// output like: notAfter=May  5 12:00:00 2025 GMT
			parts := strings.SplitN(string(out), "=", 2)
			if len(parts) == 2 {
				expires := strings.TrimSpace(parts[1])
				// Try parse using time package with common formats
				if t, parseErr := time.Parse("Jan 2 15:04:05 2006 MST", expires); parseErr == nil {
					if time.Now().Add(time.Duration(renewDays) * 24 * time.Hour).After(t) {
						need = true
					}
				} else {
					need = true
				}
			}
		}
	}

	if !need {
		return nil
	}

	// ensure dir
	if err := os.MkdirAll(certDir, 0700); err != nil {
		return err
	}

	// Mirror behavior of renew-certs.sh using HTTP downloads
	tmpCert := certFile + ".new"
	tmpKey := keyFile + ".new"
	tmpChain := chainFile + ".new"

	urls := map[string]string{
		tmpCert:  "http://local-ip.co/cert/server.pem",
		tmpKey:   "http://local-ip.co/cert/server.key",
		tmpChain: "http://local-ip.co/cert/chain.pem",
	}

	for outPath, url := range urls {
		if err := wgetToFile(url, outPath); err != nil {
			// cleanup
			os.Remove(tmpCert)
			os.Remove(tmpKey)
			os.Remove(tmpChain)
			return err
		}
	}

	// verify files non-empty
	if stat, err := os.Stat(tmpCert); err != nil || stat.Size() == 0 {
		os.Remove(tmpCert)
		os.Remove(tmpKey)
		os.Remove(tmpChain)
		return fmt.Errorf("downloaded cert empty or missing")
	}

	// atomically replace
	os.Rename(tmpCert, certFile)
	os.Rename(tmpKey, keyFile)
	os.Rename(tmpChain, chainFile)

	// Also mirror certs to system-wide path for backward compatibility
	fallbackDir := "/etc/ssl/local-ip-co"
	if certDir != fallbackDir {
		_ = os.MkdirAll(fallbackDir, 0700)
		// best-effort copy
		copyFile := func(src, dst string) {
			in, err := os.Open(src)
			if err != nil {
				return
			}
			defer in.Close()
			out, err := os.Create(dst)
			if err != nil {
				return
			}
			defer out.Close()
			io.Copy(out, in)
			out.Chmod(0644)
		}
		copyFile(certFile, fallbackDir+"/server.pem")
		copyFile(keyFile, fallbackDir+"/server.key")
		copyFile(chainFile, fallbackDir+"/chain.pem")
	}

	log.Infof("Certificates refreshed from local-ip.co (written to %s)", certDir)
	return nil
}

// Simple wget implementation using curl/wget fallback to http GET
func wgetToFile(url, dest string) error {
	// prefer wget command if available
	if _, err := runCommandOutput("which", "wget"); err == nil {
		_, err := runCommandOutput("wget", "-O", dest, url)
		return err
	}
	// try curl
	if _, err := runCommandOutput("which", "curl"); err == nil {
		_, err := runCommandOutput("curl", "-sSfL", url, "-o", dest)
		return err
	}
	// fallback to Go http
	resp, err := httpGet(url)
	if err != nil {
		return err
	}
	defer resp.Close()
	f, err := os.Create(dest)
	if err != nil {
		return err
	}
	defer f.Close()
	_, err = io.Copy(f, resp)
	return err
}

// runCommandOutput runs a command and returns stdout bytes or error
func runCommandOutput(name string, args ...string) ([]byte, error) {
	cmd := exec.Command(name, args...)
	return cmd.CombinedOutput()
}

// httpGet returns ReadCloser for GET response body
func httpGet(url string) (io.ReadCloser, error) {
	resp, err := http.Get(url)
	if err != nil {
		return nil, err
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		resp.Body.Close()
		return nil, fmt.Errorf("http error: %d", resp.StatusCode)
	}
	return resp.Body, nil
}

func setupRoutes(app *fiber.App, add *addon.Addon, cacheUIHandler *handlers.CacheUIHandler, omdbHandler *handlers.OMDBHandler, precacheHandler *handlers.PrecacheHandler) {
	log.Info("setupRoutes called")
	// Basic routes
	app.Get("/manifest.json", add.HandleGetManifest)
	app.Get("/:userData/manifest.json", add.HandleGetManifest)
	app.Get("/logo", add.HandleLogo)
	app.Get("/:userData/logo", add.HandleLogo)

	// Stream and download routes
	app.Get("/stream/:type/:id.json", add.HandleGetStreams)
	app.Get("/:userData/stream/:type/:id.json", add.HandleGetStreams)
	app.Get("/download/:infoHash/:fileID", add.HandleDownload)
	app.Get("/:userData/download/:infoHash/:fileID", add.HandleDownload)
	app.Head("/download/:infoHash/:fileID", add.HandleDownload)
	app.Head("/:userData/download/:infoHash/:fileID", add.HandleDownload)

	// Configuration routes (UI persists config to YAML via new endpoints)
	app.Get("/configure", func(c *fiber.Ctx) error {
		return c.Redirect("/settings", 302)
	})
	app.Get("/:userData/configure", func(c *fiber.Ctx) error {
		userData := c.Params("userData")
		return c.Redirect("/settings?userData="+userData, 302)
	})
	app.Get("/cache-stats", add.HandleCacheStats)
	app.Get("/cache-stats/by-type", add.HandleCacheStatsByType)
	app.Post("/cache-refresh", add.HandleCacheRefresh)
	// Download tag endpoints removed - tag filtering for downloads is no longer supported
	app.Get("/debug/config", add.HandleDebugConfig)
	app.Get("/debug/certs", certsDebugHandler)
	app.Post("/config/reload", add.HandleReloadConfig)

	// New endpoints to persist/reload YAML config from UI
	// YAML config endpoints with validation
	app.Get("/api/v1/config/yaml", func(c *fiber.Ctx) error {
		path := cfgfile.GetConfigFilePath()
		cfg, err := cfgfile.LoadConfig(path)
		if err != nil {
			return c.Status(500).JSON(fiber.Map{"error": err.Error()})
		}
		if cfg == nil {
			return c.JSON(fiber.Map{"status": "ok", "data": fiber.Map{}})
		}
		return c.JSON(fiber.Map{"status": "ok", "data": cfg})
	})

	app.Post("/api/v1/config/yaml", func(c *fiber.Ctx) error {
		var body map[string]interface{}
		if err := c.BodyParser(&body); err != nil {
			return c.Status(400).JSON(fiber.Map{"error": "invalid body"})
		}

		// Basic validation: if prowlarr present, require url+apiKey
		if p, ok := body["prowlarr"].(map[string]interface{}); ok {
			urlStr, _ := p["url"].(string)
			keyStr, _ := p["apiKey"].(string)
			if (urlStr != "" || keyStr != "") && (urlStr == "" || keyStr == "") {
				return c.Status(400).JSON(fiber.Map{"error": "prowlarr requires both url and apiKey"})
			}
		}

		// Save to YAML file
		path := cfgfile.GetConfigFilePath()
		if err := cfgfile.SaveConfig(path, body); err != nil {
			return c.Status(500).JSON(fiber.Map{"error": err.Error()})
		}

		// Reload the config from disk to ensure canonical structure and apply immediately
		// Also log the persisted YAML for debugging external overwrites
		newCfg, err := cfgfile.LoadConfig(path)
		if err != nil {
			// Saved but failed to reload - surface error to client
			return c.Status(500).JSON(fiber.Map{"error": fmt.Sprintf("saved but failed to reload config: %v", err)})
		}
		if newCfg == nil {
			newCfg = make(map[string]interface{})
		}
		// Update in-memory reference used at startup
		yamlCfg = newCfg
		// Dump the canonical persisted config to logs (debug) to help diagnose reverts
		log.Debugf("Persisted YAML (canonical): %+v", yamlCfg)
		// Apply new configuration to running addon and log status
		applyYAMLConfiguration(yamlCfg, add, "ui-save")
		logConfigurationStatus(yamlCfg)
		// Ensure background services are started (idempotent)
		add.StartBackgroundServices()
		// Trigger immediate reloads for services that can pick up new config
		// Transmission: force apply session settings (safe, non-blocking)
		if ts := add.GetTransmissionService(); ts != nil {
			_ = ts.ForceSyncSettings()
		}

		// Apply dynamic logging level if provided in YAML
		if ll, ok := yamlCfg["logLevel"].(string); ok && ll != "" {
			_ = configureLogging(ll)
		}

		// Apply Prowlarr changes: clear indexer cache so new client is used on next access
		if _, ok := yamlCfg["prowlarr"]; ok {
			if cs := add.GetCacheService(); cs != nil {
				// clear indexer cache; do not warm automatically
				go cs.ClearIndexerCache()
			}
		}

		// Apply SSL changes: derive SSL_DOMAIN and start/stop HTTPS server as needed
		if sslSection, ok := yamlCfg["ssl"].(map[string]interface{}); ok {
			prevSslEnabled := sslEnabled
			// Determine new SSL enabled flag
			newSslEnabled := false
			if v, ok := sslSection["enabled"].(bool); ok && v {
				newSslEnabled = true
			}
			// Determine hostIP and domain
			newHostIP := ""
			if hip, _ := sslSection["host_ip"].(string); hip != "" {
				newHostIP = hip
			}
			newSslDomain := ""
			if dom, _ := sslSection["domain"].(string); dom != "" {
				newSslDomain = dom
			}
			// If domain empty but hostIP set, derive domain
			if newSslDomain == "" && newHostIP != "" {
				newSslDomain = strings.ReplaceAll(newHostIP, ".", "-") + ".my.local-ip.co"
			}
			// Export SSL_DOMAIN for subprocesses
			if newSslDomain != "" {
				os.Setenv("SSL_DOMAIN", newSslDomain)
			}
			// Update in-memory variables used by main
			hostIP = newHostIP
			sslDomain = newSslDomain
			sslEnabled = newSslEnabled
			// Start or restart HTTPS server if enabled
			if sslEnabled {
				// If already running, shutdown first to avoid address-in-use
				if httpsApp != nil {
					ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
					if err := httpsApp.ShutdownWithContext(ctx); err != nil {
						log.Warnf("Failed to shutdown existing HTTPS server before restart: %v", err)
					} else {
						log.Infof("Previous HTTPS server shut down for restart")
					}
					cancel()
					// ensure previous ListenTLS has returned by waiting briefly for error channel
					select {
					case e := <-httpsErrChan:
						log.Debugf("Previous HTTPS server error (post-shutdown): %v", e)
					case <-time.After(500 * time.Millisecond):
						// allow ListenTLS to exit
					}
					httpsApp = nil
				}
				// Create and start new HTTPS app
				httpsApp = setupHTTPSServer(yamlCfg, add, cacheUIHandler)
				httpsErrChan = make(chan error, 1)
				go func() {
					// Serialize start/shutdown to avoid bind races
					httpsStartMutex.Lock()
					defer httpsStartMutex.Unlock()

					// prefer persisted config dir first (mounted volume), then system dir
					candidateDirs := []string{"/etc/streamx", "/etc/ssl/local-ip-co"}
					var certDir string
					// Try refreshing certs in each candidate dir and pick the first valid pair
					for _, d := range candidateDirs {
						if err := refreshCertsIfNeeded(d, 30); err != nil {
							log.Debugf("Cert refresh attempt for %s failed: %v", d, err)
						}
						cf := d + "/server.pem"
						kf := d + "/server.key"
						if st, err := os.Stat(cf); err == nil && st.Size() > 0 {
							if sk, err2 := os.Stat(kf); err2 == nil && sk.Size() > 0 {
								certDir = d
								break
							}
						}
					}

					if certDir == "" {
						log.Warnf("HTTPS server will not start: no valid cert/key pair found in candidate dirs")
						httpsErrChan <- fmt.Errorf("SSL certificates not available - HTTPS disabled")
						return
					}

					certFile := certDir + "/server.pem"
					keyFile := certDir + "/server.key"

					// If already running, shutdown first to avoid address-in-use
					if httpsApp != nil {
						ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
						if err := httpsApp.ShutdownWithContext(ctx); err != nil {
							log.Warnf("Failed to shutdown existing HTTPS server before restart: %v", err)
						} else {
							log.Infof("Previous HTTPS server shut down for restart")
						}
						cancel()
						httpsApp = nil
					}

					// Create and start new HTTPS app only after validation
					httpsApp = setupHTTPSServer(yamlCfg, add, cacheUIHandler)
					httpsErrChan = make(chan error, 1)

					log.Debugf("Starting HTTPS server on :7443 with SSL domain: %s using certs from %s", os.Getenv("SSL_DOMAIN"), certDir)

					// Retry loop for bind errors
					maxAttempts := 3
					for attempt := 1; attempt <= maxAttempts; attempt++ {
						if err := httpsApp.ListenTLS(":7443", certFile, keyFile); err != nil {
							if strings.Contains(err.Error(), "address already in use") && attempt < maxAttempts {
								log.Warnf("HTTPS bind attempt %d failed (address in use), retrying...", attempt)
								time.Sleep(1 * time.Second)
								continue
							}
							log.Errorf("HTTPS server failed to start: %v", err)
							httpsErrChan <- err
							break
						} else {
							log.Infof("HTTPS server started successfully on :7443")
							break
						}
					}
				}()
			}
			// If SSL disabled but we have a running HTTPS server, shut it down
			if !sslEnabled && httpsApp != nil {
				go func(appToStop *fiber.App) {
					ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
					defer cancel()
					if err := appToStop.ShutdownWithContext(ctx); err != nil {
						log.Warnf("Failed to shutdown HTTPS server: %v", err)
					}
				}(httpsApp)
				httpsApp = nil
			}
			// Log change
			if prevSslEnabled != sslEnabled {
				log.Infof("SSL enabled state changed: %t -> %t", prevSslEnabled, sslEnabled)
			}
		}

		// Return the saved configuration (include canonical form read back from disk)
		return c.JSON(fiber.Map{"status": "ok", "data": newCfg})
	})

	// Manual cert refresh endpoint for admins/debugging
	app.Post("/api/v1/certs/refresh", func(c *fiber.Ctx) error {
		// Determine preferred cert dir (persisted config dir preferred)
		cfgPath := cfgfile.GetConfigFilePath()
		certDir := "/etc/streamx"
		if cfgPath == "" {
			certDir = "/etc/ssl/local-ip-co"
		} else {
			if st, err := os.Stat(filepath.Dir(cfgPath)); err == nil && st.IsDir() {
				certDir = filepath.Dir(cfgPath)
			}
		}

		// Run refresh (returns error if download failed)
		var refreshErr error
		if err := refreshCertsIfNeeded(certDir, 30); err != nil {
			log.Warnf("Manual cert refresh failed for %s: %v", certDir, err)
			refreshErr = err
		}

		// Return diagnostic info about files
		info := fiber.Map{}
		if st, err := os.Stat(certDir + "/server.pem"); err == nil {
			info["cert"] = map[string]interface{}{"path": certDir + "/server.pem", "size": st.Size()}
		} else {
			info["cert"] = nil
		}
		if st, err := os.Stat(certDir + "/server.key"); err == nil {
			info["key"] = map[string]interface{}{"path": certDir + "/server.key", "size": st.Size()}
		} else {
			info["key"] = nil
		}

		// Apply YAML configuration to ensure HTTPS picks up new certs if necessary
		yamlCfgNow, _ := cfgfile.LoadConfig(cfgfile.GetConfigFilePath())
		if yamlCfgNow != nil {
			yamlCfg = yamlCfgNow
			applyYAMLConfiguration(yamlCfg, add, "cert-refresh-endpoint")
			logConfigurationStatus(yamlCfg)
		}

		// Always return OK with diagnostics; do not fail the app if certs cannot be refreshed —
		// user can fix via config and retry.
		resp := fiber.Map{"status": "ok", "data": info}
		if refreshErr != nil {
			resp["warning"] = refreshErr.Error()
		}
		return c.JSON(resp)
	})

	// Trakt routes (kept for backward compatibility)
	app.Get("/trakt/trending", add.HandleTraktTrending)
	app.Get("/trakt/popular", add.HandleTraktPopular)
	app.Get("/trakt/anticipated", add.HandleTraktAnticipated)
	app.Get("/trakt/debug", add.HandleTraktDebug)
	app.Get("/trakt/search", add.HandleTraktSearch)

	// Unified discovery routes (multi-source)
	app.Get("/discover/search", add.HandleUnifiedSearch)
	app.Get("/api/discover/search", add.HandleUnifiedSearch) // Also available under /api prefix
	app.Get("/api/discover/sources", add.HandleGetAvailableSources) // Get available discovery sources

	// Debug routes
	app.Get("/metadata/debug", add.HandleMetadataDebug)
	app.Get("/database/debug", add.HandleDatabaseDebug)

	// Cache management routes
	app.Post("/cache/cleanup", add.HandleManualCleanup)
	app.Post("/cache/precache", add.HandleManualPreCache)
	app.Post("/cache/optimize", add.HandleManualCacheOptimization)
	app.Post("/cache/wal-checkpoint", add.HandleWALCheckpoint)

	// Admin endpoint: reprune single cache key
	app.Post("/cache/reprune", add.HandleRepruneCacheKey)

	// Admin endpoint: run unified prune across all DB entries (uses CacheService pruning)
	app.Post("/cache/prune-apply", add.HandleApplyPruneAll)

	// Admin endpoint: convert ambiguous series cache entries into per-episode rows
	// Example: POST /cache/convert-ambiguous?imdbId=tt5875444
	// Note: This endpoint is duplicated at /api/cache/convert-ambiguous - keeping both for backward compatibility
	app.Post("/cache/convert-ambiguous", func(c *fiber.Ctx) error {
		imdb := c.Query("imdbId")
		if imdb == "" {
			return c.Status(400).JSON(fiber.Map{"error": "imdbId query parameter is required"})
		}
		if add == nil || add.GetDatabase() == nil {
			return c.Status(503).JSON(fiber.Map{"error": "addon or database unavailable"})
		}

		// Create an EpisodeDiscoveryService instance (use DB + Prowlarr + CacheService)
		eds := services.NewEpisodeDiscoveryService(add.GetDatabase(), add.GetProwlarrClient(), add.GetCacheService(), nil)

		stats, err := eds.ConvertAmbiguousCacheEntries(imdb)
		if err != nil {
			log.Warnf("Convert ambiguous failed for %s: %v", imdb, err)
			return c.Status(500).JSON(fiber.Map{"status": "error", "error": err.Error()})
		}

		return c.JSON(fiber.Map{"status": "ok", "imdb_id": imdb, "stats": stats})
	})

	// Admin endpoint: cleanup all ambiguous series cache entries (season>0 but episode=0)
	// Example: POST /cache/cleanup-all-ambiguous
	app.Post("/cache/cleanup-all-ambiguous", func(c *fiber.Ctx) error {
		if add == nil || add.GetDatabase() == nil {
			return c.Status(503).JSON(fiber.Map{"error": "addon or database unavailable"})
		}

		// Create an EpisodeDiscoveryService instance (use DB + Prowlarr + CacheService)
		eds := services.NewEpisodeDiscoveryService(add.GetDatabase(), add.GetProwlarrClient(), add.GetCacheService(), nil)

		stats, err := eds.CleanupAllAmbiguousEntries()
		if err != nil {
			log.Warnf("Cleanup all ambiguous entries failed: %v", err)
			return c.Status(500).JSON(fiber.Map{"status": "error", "error": err.Error()})
		}

		log.Infof("Cleanup all ambiguous entries completed: %+v", stats)
		return c.JSON(fiber.Map{"status": "ok", "stats": stats})
	})

	// Logging configuration UI
	app.Get("/logging", static.HandleLoggingConfig)

	// Missing cache UI handler routes
	app.Post("/api/cache/convert-ambiguous", cacheUIHandler.HandleConvertAmbiguousEntries)
	app.Post("/api/cache/request", cacheUIHandler.HandleRequestCacheContent)
	app.Get("/api/cache/duplicate-prevention-stats", cacheUIHandler.HandleGetDuplicatePreventionStats)

	// Episode Discovery API routes
	app.Get("/api/episodes/discover/:seriesId/:season", add.HandleDiscoverEpisodes)
	app.Get("/api/episodes/coverage/:seriesId/:season", add.HandleGetEpisodeCoverage)
	app.Get("/api/episodes/summary/:seriesId", add.HandleGetSeriesCoverageSummary)
	app.Get("/api/episodes/availability/:seriesId/:season/:episode", add.HandleValidateEpisodeAvailability)
	app.Get("/api/episodes/recommendations/:seriesId/:season", add.HandleGetCoverageRecommendations)
	app.Get("/api/episodes/export/:seriesId", add.HandleExportCoverageReport)
	app.Get("/api/episodes/series/:seriesId/:season", add.HandleGetSeriesWithDiscovery)

	// Cache UI routes
	app.Get("/cache-ui", static.HandleCacheUI)

	// API Routes - Cache Management
	app.Get("/api/cache/stats", cacheUIHandler.HandleGetCacheStats)
	app.Get("/api/cache/debug", cacheUIHandler.HandleDebugCacheStats)
	app.Get("/api/cache/content", cacheUIHandler.HandleGetCachedContent)
	app.Get("/api/events", cacheUIHandler.HandleEvents)
	app.Get("/api/cache/content/:cacheKey", cacheUIHandler.HandleGetCachedContentDetail)
	app.Get("/api/cache/series/:groupKey", cacheUIHandler.HandleGetSeriesDetails)
	app.Get("/api/cache/movies/:groupKey", cacheUIHandler.HandleGetMovieDetails)
	app.Get("/api/cache/episode/:cacheKey/torrents", cacheUIHandler.HandleGetEpisodeTorrents)
	app.Get("/api/cache/item/:cacheKey/torrents", cacheUIHandler.HandleGetCacheItemTorrents)
	app.Delete("/api/cache/item/:cacheKey/torrent", cacheUIHandler.HandleDeleteCacheItemTorrent)
	app.Post("/api/cache/item/:cacheKey/send", cacheUIHandler.HandleSendTorrentToDownloader)
	app.Get("/api/cache/debug/series", cacheUIHandler.HandleDebugSeriesData)
	app.Get("/api/cache/debug/torrents", cacheUIHandler.HandleDebugTorrentData)
	app.Post("/api/cache/refresh", cacheUIHandler.HandleRefreshCacheContent)
	app.Post("/api/cache/refresh/:cacheKey", cacheUIHandler.HandleRefreshCacheKey)
	app.Delete("/api/cache/content/:cacheKey", cacheUIHandler.HandleDeleteCachedContent)
	app.Delete("/api/cache/clear", cacheUIHandler.HandleClearCache)
	app.Post("/api/cache/cleanup-duplicates", cacheUIHandler.HandleCleanupDuplicates)
	app.Post("/api/cache/cleanup-ambiguous-series", cacheUIHandler.HandleCleanupAmbiguousSeriesEntries)
	app.Post("/api/cache/fix-corrupted-imdb-ids", cacheUIHandler.HandleFixCorruptedIMDBIDs)
	app.Post("/api/cache/fix-malformed-imdb-ids", cacheUIHandler.HandleFixMalformedIMDBIDs)
	app.Post("/api/cache/fix-all-issues", cacheUIHandler.HandleFixAllCacheIssues)
	app.Post("/api/cache/force-precache-refresh", cacheUIHandler.HandleForcePrecacheRefresh)
	app.Post("/api/cache/force-refresh-movies", cacheUIHandler.HandleForceRefreshMovies)
	app.Post("/api/cache/force-refresh-shows", cacheUIHandler.HandleForceRefreshShows)

	// Comprehensive precaching endpoints
	app.Post("/api/cache/precache-popular-content", cacheUIHandler.HandlePreCachePopularContent)
	app.Post("/api/cache/precache-popular-content-force", cacheUIHandler.HandlePreCachePopularContentForce)
	app.Post("/api/cache/precache-genre-content", cacheUIHandler.HandlePreCacheGenreContent)

	// Year-based precaching endpoints
	app.Post("/api/cache/precache-year-content", cacheUIHandler.HandlePreCacheYearContent)
	app.Post("/api/cache/precache-year-content-force", cacheUIHandler.HandlePreCacheYearContentForce)
	app.Post("/api/cache/precache-recent-years", cacheUIHandler.HandlePreCacheRecentYears)
	app.Post("/api/cache/precache-recent-years-force", cacheUIHandler.HandlePreCacheRecentYearsForce)
	app.Post("/api/cache/precache-current-year", cacheUIHandler.HandlePreCacheCurrentYear)
	app.Post("/api/cache/precache-current-year-force", cacheUIHandler.HandlePreCacheCurrentYearForce)

	// Additional precaching endpoints
	app.Post("/api/cache/precache-played-movies", cacheUIHandler.HandlePreCachePlayedMovies)
	app.Post("/api/cache/precache-language-movies", cacheUIHandler.HandlePreCacheLanguageMovies)
	app.Post("/api/cache/precache-rating-movies", cacheUIHandler.HandlePreCacheRatingMovies)
	app.Post("/api/cache/precache-decade-movies", cacheUIHandler.HandlePreCacheDecadeMovies)
	app.Post("/api/cache/precache-similar-movies", cacheUIHandler.HandlePreCacheSimilarMovies)
	app.Post("/api/cache/precache-advanced-filter-movies", cacheUIHandler.HandlePreCacheAdvancedFilterMovies)
	app.Post("/api/cache/precache-tmdb-movies", cacheUIHandler.HandlePreCacheTMDBMovies)
	app.Post("/api/cache/precache-genre-shows", cacheUIHandler.HandlePreCacheGenreShows)
	app.Post("/api/cache/precache-top-rated-shows", cacheUIHandler.HandlePreCacheTopRatedShows)

	// Debug keys for a series/movie by IMDB id
	app.Get("/api/cache/debug/keys/:imdbId", cacheUIHandler.HandleDebugKeys)

	// Cache migration endpoint
	app.Get("/api/cache/migrate", cacheUIHandler.HandleMigrateCacheKeys)

	// Requests/queue endpoints
	app.Get("/api/requests", cacheUIHandler.HandleGetRequests)
	app.Get("/api/requests/:id", cacheUIHandler.HandleGetRequest)
	app.Get("/api/cache/emergency-recovery", cacheUIHandler.HandleEmergencyRecovery)

	// API Routes - System
	app.Get("/api/v1/system/health", add.HandleGetHealth)
	app.Get("/api/v1/system/info", add.HandleGetSystemInfo)

	// API Routes - External APIs
	app.Get("/api/omdb", omdbHandler.HandleGetIMDBData)

	// API Routes - Precache Management
	app.Post("/api/precache/all", precacheHandler.HandlePrecacheAll)
	app.Post("/api/precache/category", precacheHandler.HandlePrecacheCategory)
	app.Get("/api/precache/query", precacheHandler.HandleQueryPrecached)
	app.Get("/api/precache/stats", precacheHandler.HandlePrecacheStats)
	app.Post("/api/precache/refresh-cache-status", precacheHandler.HandleRefreshCacheStatus)
	app.Post("/api/precache/cleanup", precacheHandler.HandleCleanupOldContent)

	// API Routes - OMDB Status Management
	app.Get("/api/omdb/status", precacheHandler.HandleGetOMDBStatus)
	app.Post("/api/omdb/reset-rate-limit", precacheHandler.HandleResetOMDBRateLimit)

	// API Routes - Configuration (legacy endpoints removed - using YAML endpoints instead)
	// app.Get("/api/v1/config", add.HandleGetConfig) - REMOVED: use /api/v1/config/yaml
	// app.Post("/api/v1/config", add.HandleUpdateConfig) - REMOVED: use /api/v1/config/yaml
	// app.Post("/api/v1/config/validate", add.HandleValidateConfig) - REMOVED: validation now in YAML endpoint

	// API Routes - Logging
	app.Get("/api/logging/level", add.HandleGetLogLevel)
	app.Post("/api/logging/level", add.HandleSetLogLevel)
	app.Get("/api/v1/logs", add.HandleGetLogs)
	app.Delete("/api/v1/logs", add.HandleClearLogs)
	app.Get("/api/v1/config/validate", add.HandleValidateConfig)

	// TMDB API endpoints
	app.Get("/api/tmdb/images/:tmdbId", add.HandleGetTmdbImages)
	app.Get("/api/tmdb/videos/:tmdbId", add.HandleGetTmdbVideos)
	app.Get("/api/tmdb/:type/:tmdbId", add.HandleGetTmdbDetails)
	app.Get("/api/tmdb/find", add.HandleFindTmdbByImdb)
	app.Delete("/api/tmdb/images/cache", add.HandleClearTmdbImagesCache)
	
	// YouTube trailer search endpoint
	app.Get("/api/youtube/trailer", add.HandleSearchYouTubeTrailer)

	// Web UI routes (SPA fallback - serves built React app)
	// This should come after API routes to avoid conflicts
	// Serve only the new UI for all web routes
	app.Get("/*", static.HandleNewWebUI)
}

// /debug/certs - reports certificate existence and expiration
func certsDebugHandler(c *fiber.Ctx) error {
	certFile := "/etc/streamx/ssl/server.pem"
	keyFile := "/etc/streamx/ssl/server.key"
	chainFile := "/etc/streamx/ssl/chain.pem"

	info := fiber.Map{
		"cert_exists":  false,
		"key_exists":   false,
		"chain_exists": false,
	}

	if st, err := os.Stat(certFile); err == nil && st.Size() > 0 {
		info["cert_exists"] = true
	}
	if st, err := os.Stat(keyFile); err == nil && st.Size() > 0 {
		info["key_exists"] = true
	}
	if st, err := os.Stat(chainFile); err == nil && st.Size() > 0 {
		info["chain_exists"] = true
	}

	if info["cert_exists"].(bool) {
		out, err := runCommandOutput("openssl", "x509", "-noout", "-in", certFile, "-subject", "-dates")
		if err == nil {
			info["cert_details"] = strings.TrimSpace(string(out))
		} else {
			info["cert_details_error"] = err.Error()
		}
	}

	return c.JSON(fiber.Map{"status": "success", "data": info})
}

func resolveProwlarrTagIDs(tagString string, client *prowlarr.Prowlarr) []int {
	if client == nil {
		return []int{}
	}
	var ids []int
	parts := strings.Split(tagString, ",")
	for _, raw := range parts {
		value := strings.TrimSpace(raw)
		if value == "" {
			continue
		}
		if tagID, err := strconv.Atoi(value); err == nil {
			ids = append(ids, tagID)
			continue
		}
	}
	if len(ids) > 0 {
		return ids
	}
	tags, err := client.GetAllTags()
	if err != nil {
		log.Warnf("Failed to resolve Prowlarr tags from YAML: %v", err)
		return []int{}
	}
	for _, raw := range parts {
		value := strings.TrimSpace(raw)
		if value == "" {
			continue
		}
		for _, tag := range tags {
			if strings.EqualFold(tag.Label, value) {
				ids = append(ids, tag.ID)
				break
			}
		}
	}
	return ids
}
