package main

import (
    "context"
    "fmt"
    "io"
    "net/http"
    "os"
    "os/exec"
    "os/signal"
    "regexp"
    "strings"
    "syscall"
    "time"

    "github.com/caarlos0/env/v11"
    "github.com/gofiber/fiber/v2"
    log "gitlab.com/dx616b/streamx/internal/logging"
    "github.com/gofiber/fiber/v2/middleware/cors"
    "github.com/gofiber/fiber/v2/middleware/logger"
    "github.com/gofiber/fiber/v2/middleware/recover"
    _ "github.com/joho/godotenv/autoload"

    "gitlab.com/dx616b/streamx/internal/addon"
    "gitlab.com/dx616b/streamx/internal/handlers"
    "gitlab.com/dx616b/streamx/internal/services"
    "gitlab.com/dx616b/streamx/internal/static"
    cfgfile "gitlab.com/dx616b/streamx/internal/config"
)

type config struct {
	ProwlarrURL    string `env:"PROWLARR_URL" envDefault:""`
	ProwlarrAPIKey string `env:"PROWLARR_API_KEY" envDefault:""`
	ProwlarrTags   string `env:"PROWLARR_TAGS" envDefault:""`
	TraktAPIKey    string `env:"TRAKT_API_KEY" envDefault:""`
	LogLevel       string `env:"LOG_LEVEL" envDefault:"info"`
}

var (
	maskedPathPattern = regexp.MustCompile(`^/([\w%]+)/(?:configure|stream|download|manifest)`)
	version           = "2.2.3-dev"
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

// maskAPIKey masks API keys for logging
func maskAPIKey(key string) string {
	if key == "" {
		return "[not configured]"
	}
	if len(key) > 8 {
		return key[:4] + "****" + key[len(key)-4:]
	}
	return "****"
}

func main() {
	// Load configuration
	cfg := config{}
	if err := env.Parse(&cfg); err != nil {
		log.Fatalf("Failed to parse configuration: %v", err)
	}


    // Load YAML config (highest precedence) before initializing addon/services
    cfgPath := cfgfile.GetConfigFilePath()
    yamlCfg, err := cfgfile.LoadConfig(cfgPath)
    if err != nil {
        log.Warnf("Failed to load YAML config %s: %v", cfgPath, err)
    } else if yamlCfg != nil {
        log.Infof("Loaded YAML config from %s", cfgPath)
    } else {
        log.Infof("No YAML config found at %s; falling back to DB/env", cfgPath)
    }

    // If YAML config exists, merge key fields into env-parsed cfg so services start with YAML values
    if yamlCfg != nil {
        // Normalize flat -> nested keys so both shapes are supported
        if pUrl, ok := yamlCfg["pUrl"].(string); ok && pUrl != "" {
            // create nested prowlarr if needed
            if _, exists := yamlCfg["prowlarr"]; !exists {
                yamlCfg["prowlarr"] = map[string]interface{}{}
            }
            if pm, ok := yamlCfg["prowlarr"].(map[string]interface{}); ok {
                pm["url"] = pUrl
            }
        }
        if pKey, ok := yamlCfg["pKey"].(string); ok && pKey != "" {
            if _, exists := yamlCfg["prowlarr"]; !exists {
                yamlCfg["prowlarr"] = map[string]interface{}{}
            }
            if pm, ok := yamlCfg["prowlarr"].(map[string]interface{}); ok {
                pm["apiKey"] = pKey
            }
        }
        if traktKey, ok := yamlCfg["traktApiKey"].(string); ok && traktKey != "" {
            yamlCfg["trakt"] = map[string]interface{}{"apiKey": traktKey}
        }

        // Now merge nested fields into cfg
        if prowlarrSection, ok := yamlCfg["prowlarr"].(map[string]interface{}); ok {
            if url, ok := prowlarrSection["url"].(string); ok && url != "" {
                cfg.ProwlarrURL = url
            }
            if key, ok := prowlarrSection["apiKey"].(string); ok && key != "" {
                cfg.ProwlarrAPIKey = key
            }
            if tags, ok := prowlarrSection["tags"].(string); ok {
                cfg.ProwlarrTags = tags
            }
        }
        if traktSection, ok := yamlCfg["trakt"].(map[string]interface{}); ok {
            if apiKey, ok := traktSection["apiKey"].(string); ok && apiKey != "" {
                cfg.TraktAPIKey = apiKey
            }
        }
        if lvl, ok := yamlCfg["logLevel"].(string); ok && lvl != "" {
            cfg.LogLevel = lvl
        }
    }

    // Configure logging level from YAML config or environment BEFORE initializing addon/services
    if yamlCfg != nil {
        if logLevel, ok := yamlCfg["logLevel"].(string); ok && logLevel != "" {
            if err := configureLogging(logLevel); err != nil {
                log.Warnf("Invalid log level '%s', using default 'info': %v", logLevel, err)
            }
        } else {
            // Fallback to environment variable
            if err := configureLogging(cfg.LogLevel); err != nil {
                log.Warnf("Invalid log level '%s', using default 'info': %v", cfg.LogLevel, err)
            }
        }
    } else {
        // Fallback to environment variable
        if err := configureLogging(cfg.LogLevel); err != nil {
            log.Warnf("Invalid log level '%s', using default 'info': %v", cfg.LogLevel, err)
        }
    }

    // Initialize addon and handlers after logging is configured
    add := initializeAddon(cfg)
    cacheUIHandler := handlers.NewCacheUIHandler(add.GetDatabase(), add.GetProwlarrClient(), add.GetCacheService(), add.GetTorrentService())

    // Register addon hook so UI-config updates can notify main process state
    add.RegisterConfigChangeHook(func(m map[string]interface{}) {
        // If logLevel changed, apply immediately
        if lvl, ok := m["logLevel"].(string); ok && lvl != "" {
            if err := configureLogging(lvl); err != nil {
                log.Warnf("Invalid log level from UI hook: %v", err)
            }
        }
        // Optionally update other main-level derived state here (e.g., sslEnabled) if needed
        // Refresh status log
        logConfigurationStatus(cfg, yamlCfg)
    })

    // Use YAML config directly (no database persistence)
    log.Infof("Using YAML configuration as active config source")

    // Apply configuration precedence: YAML > DB > Env
    // First apply YAML config if present
    if yamlCfg != nil {
        // Prowlarr
        if prowlarrSection, ok := yamlCfg["prowlarr"].(map[string]interface{}); ok {
            if url, ok := prowlarrSection["url"].(string); ok {
                if key, ok2 := prowlarrSection["apiKey"].(string); ok2 {
                    tags := ""
                    if t, ok3 := prowlarrSection["tags"].(string); ok3 { tags = t }
                    add.SetProwlarr(url, key, tags)
                }
            }
        }
        // Trakt
        if traktSection, ok := yamlCfg["trakt"].(map[string]interface{}); ok {
            if apiKey, ok := traktSection["apiKey"].(string); ok && apiKey != "" {
                add.SetTraktAPIKey(apiKey)
            }
        }
    }

    

    // Validate configuration (non-fatal - allows app to start without config)
    if err := validateConfiguration(cfg, yamlCfg); err != nil {
        log.Errorf("Configuration validation failed: %v", err)
        log.Warnf("Application will start but Prowlarr functionality will be limited")
        log.Infof("Configure via web UI at /configure or set PROWLARR_URL and PROWLARR_API_KEY environment variables")
    }

    // Log current configuration status using YAML configuration so startup logs reflect effective config
    logConfigurationStatus(cfg, yamlCfg)

    // Startup banner (after configuration merged)
    log.Infof("StreamX v%s starting - configuration is optional", version)
    log.Infof("  - Log Level: %s", GetLogLevelString())
    log.Infof("  - Configuration: Use web UI at /configure or environment variables")
    log.Infof("  - All features configurable via web interface")

    // Note: Using context for graceful shutdown is handled in the shutdown handler

    // Set up signal handling for graceful shutdown
    signalChan := make(chan os.Signal, 1)
    signal.Notify(signalChan, os.Interrupt, syscall.SIGTERM)

    // Start background services after DB config applied
    add.StartBackgroundServices()

    // HTTP server setup
    app := setupHTTPServer(cfg, add, cacheUIHandler)

    // HTTPS server setup if SSL is enabled (check YAML config first, then environment)
    var httpsApp *fiber.App
    var httpsErrChan chan error
    sslEnabled := false
    // Read SSL config from YAML first
    sslEnabled = false
    hostIP := ""
    sslDomain := ""
    if yamlCfg != nil {
        if sslSection, ok := yamlCfg["ssl"].(map[string]interface{}); ok {
            // enabled: accept bool or string and support snake_case
            if en, ok2 := sslSection["enabled"].(bool); ok2 {
                sslEnabled = en
            } else if enStr, ok2 := sslSection["enabled"].(string); ok2 {
                sslEnabled = strings.EqualFold(enStr, "true")
            } else if en2, ok3 := sslSection["enabled"].(interface{}); ok3 {
                // fallthrough - try string conversion
                if s := fmt.Sprintf("%v", en2); s != "" {
                    sslEnabled = strings.EqualFold(s, "true")
                }
            }

            // host IP: accept camelCase or snake_case
            if hip, ok := sslSection["hostIP"].(string); ok && hip != "" {
                hostIP = hip
            } else if hip2, ok := sslSection["host_ip"].(string); ok && hip2 != "" {
                hostIP = hip2
            }

            // domain
            if dom, ok := sslSection["domain"].(string); ok { sslDomain = dom }
            if dom2, ok := sslSection["domain_name"].(string); ok && sslDomain == "" { sslDomain = dom2 }
        }
        // also accept top-level HOST_IP/SSL_ENABLED keys (flat format)
        if hostIP == "" {
            if hip, ok := yamlCfg["HOST_IP"].(string); ok && hip != "" { hostIP = hip }
            if hip2, ok := yamlCfg["host_ip"].(string); ok && hip2 != "" { hostIP = hip2 }
        }
        if !sslEnabled {
            if se, ok := yamlCfg["SSL_ENABLED"].(bool); ok { sslEnabled = se }
            if se2, ok := yamlCfg["SSL_ENABLED"].(string); ok { sslEnabled = strings.EqualFold(se2, "true") }
        }
    }
    // Fallback to environment
    if !sslEnabled {
        sslEnabled = strings.EqualFold(os.Getenv("SSL_ENABLED"), "true")
    }
    if hostIP == "" {
        hostIP = os.Getenv("HOST_IP")
    }
    if sslDomain == "" {
        sslDomain = os.Getenv("SSL_DOMAIN")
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
            certDir := "/etc/ssl/local-ip-co"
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
                if st, err := os.Stat(certDir + "/server.pem"); err == nil { log.Debugf("cert file exists: %d bytes", st.Size()) } else { log.Debugf("cert file stat error: %v", err) }
                if st, err := os.Stat(certDir + "/server.key"); err == nil { log.Debugf("key file exists: %d bytes", st.Size()) } else { log.Debugf("key file stat error: %v", err) }
            }

            // Then schedule weekly refresh similar to cron in the original script (runs in background)
            go func() {
                ticker := time.NewTicker(7 * 24 * time.Hour)
                defer ticker.Stop()
                for range ticker.C {
                    if err := refreshCertsIfNeeded(certDir, 30); err != nil {
        log.Warnf("Scheduled cert refresh failed: %v", err)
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
			certFile := "/etc/ssl/local-ip-co/server.pem"
			keyFile := "/etc/ssl/local-ip-co/server.key"

			// Check if certificates exist before attempting to start HTTPS server
			if _, err := os.Stat(certFile); os.IsNotExist(err) {
        log.Errorf("HTTPS server cannot start: certificate file %s not found", certFile)
				httpsErrChan <- fmt.Errorf("SSL certificates not found - HTTPS server disabled")
				return
			}
			if _, err := os.Stat(keyFile); os.IsNotExist(err) {
        log.Errorf("HTTPS server cannot start: private key file %s not found", keyFile)
				httpsErrChan <- fmt.Errorf("SSL private key not found - HTTPS server disabled")
				return
			}

			log.Debugf("Starting HTTPS server on :7443 with SSL domain: %s", os.Getenv("SSL_DOMAIN"))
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

func validateConfiguration(cfg config, yamlCfg map[string]interface{}) error {
	// NOTE: ALL configuration is now optional - app can start with NO config
	// Users can configure EVERYTHING via web UI at /configure endpoint
	// No validation errors - app should always start successfully

	log.Debugf("Configuration validation passed - app will start with minimal config")
	return nil
}

func logConfigurationStatus(cfg config, yamlCfg map[string]interface{}) {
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
		} else if cfg.ProwlarrURL == "" || cfg.ProwlarrAPIKey == "" {
        log.Warnf("Prowlarr: NOT CONFIGURED - configure via web UI at /configure")
		} else {
        log.Infof("Prowlarr: CONFIGURED (env) - URL: %s, Tags: %s", maskURL(cfg.ProwlarrURL), cfg.ProwlarrTags)
		}

		// Check Trakt configuration
		if traktSection, ok := yamlCfg["trakt"].(map[string]interface{}); ok {
			if apiKey, ok := traktSection["apiKey"].(string); ok && apiKey != "" {
        log.Infof("Trakt: CONFIGURED (YAML)")
			}
		} else if cfg.TraktAPIKey == "" {
        log.Infof("Trakt: NOT CONFIGURED - optional feature")
		} else {
        log.Infof("Trakt: CONFIGURED (env)")
		}

		// Check log level
		if logLevel, ok := yamlCfg["logLevel"].(string); ok && logLevel != "" {
        log.Infof("Log Level: CONFIGURED (YAML) - %s", logLevel)
		} else if cfg.LogLevel != "" {
        log.Infof("Log Level: CONFIGURED (env) - %s", cfg.LogLevel)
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
			certMissing := false
			keyMissing := false

			if _, err := os.Stat("/etc/ssl/local-ip-co/server.pem"); os.IsNotExist(err) {
        log.Warnf("SSL: Certificate file /etc/ssl/local-ip-co/server.pem not found - SSL may not work")
				certMissing = true
			}
			if _, err := os.Stat("/etc/ssl/local-ip-co/server.key"); os.IsNotExist(err) {
        log.Warnf("SSL: Private key file /etc/ssl/local-ip-co/server.key not found - SSL may not work")
				keyMissing = true
			}

			if certMissing || keyMissing {
        log.Warnf("SSL: Configuration incomplete - HTTPS server may fail to start")
        log.Infof("SSL: Fix by placing certificates in /etc/ssl/local-ip-co/ or disable SSL")
			} else {
        log.Infof("SSL: Certificates found - HTTPS server should work")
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

		// Check downloads configuration
		if downloadsSection, ok := yamlCfg["downloads"].(map[string]interface{}); ok {
			if enabled, ok := downloadsSection["enabled"].(bool); ok && enabled {
				downloadTags := ""
				if tags, ok := downloadsSection["tags"].(string); ok {
					downloadTags = tags
				}
				downloadMode := "whitelist"
				if mode, ok := downloadsSection["mode"].(string); ok {
					downloadMode = mode
				}
        log.Infof("Downloads: ENABLED - Tags: %s, Mode: %s", downloadTags, downloadMode)
			} else {
        log.Infof("Downloads: DISABLED")
			}
		} else {
        log.Infof("Downloads: DISABLED")
		}

        log.Infof("Full YAML configuration loaded")
	} else {
        log.Infof("No YAML configuration found - using environment variables")
	}
}

// Configuration is now loaded directly from YAML file at startup

func initializeAddon(cfg config) *addon.Addon {
	opts := []addon.Option{
		addon.WithID("com.streamx.addon"),
		addon.WithName("StreamX"),
		addon.WithVersion(version),
	}

	// Prowlarr configuration is now optional - can be configured via web UI
	if cfg.ProwlarrURL != "" && cfg.ProwlarrAPIKey != "" {
		opts = append(opts, addon.WithProwlarr(cfg.ProwlarrURL, cfg.ProwlarrAPIKey, cfg.ProwlarrTags))
        log.Infof("Addon: Prowlarr initialized via environment variables")
	} else {
        log.Warnf("Addon: Prowlarr not configured - users must configure via web UI at /configure")
	}

	if cfg.TraktAPIKey != "" {
		opts = append(opts, addon.WithTraktAPIKey(cfg.TraktAPIKey))
        log.Infof("Addon: Trakt API key configured")
	}

	return addon.New(opts...)
}

func setupHTTPServer(cfg config, add *addon.Addon, cacheUIHandler *handlers.CacheUIHandler) *fiber.App {
	app := fiber.New(fiber.Config{
		AppName:      "StreamX",
		ReadTimeout:  30 * time.Second,
		WriteTimeout: 30 * time.Second,
		IdleTimeout:  120 * time.Second,
	})

	// Add middleware
	app.Use(cors.New())
	app.Use(recover.New(recover.Config{
		EnableStackTrace: true,
	}))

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
			Format:        "${time} | ${status} | ${latency} | ${ip} | ${method} | ${maskedPath} | ${error}\n",
			TimeFormat:    "15:04:05",
			TimeZone:      "Local",
			TimeInterval:  500 * time.Millisecond,
			Output:        os.Stdout,
			DisableColors: false,
		}))
	}

    // Provide a closure to wire userData into CacheRequestService without import cycles
    add.RegisterCacheUISetUserData(func(ud services.UserDataInterface) {
        cacheUIHandler.SetUserData(ud)
    })

    // Register all routes
	setupRoutes(app, add, cacheUIHandler)

	return app
}

func setupHTTPSServer(yamlCfg map[string]interface{}, add *addon.Addon, cacheUIHandler *handlers.CacheUIHandler) *fiber.App {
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
	httpsApp.Use(recover.New(recover.Config{
		EnableStackTrace: true,
	}))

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
			Format:        "${time} | ${status} | ${latency} | ${ip} | ${method} | ${maskedPath} | ${error} [HTTPS]\n",
			TimeFormat:    "15:04:05",
			TimeZone:      "Local",
			TimeInterval:  500 * time.Millisecond,
			Output:        os.Stdout,
			DisableColors: false,
		}))
	}

	// Register all routes
	setupRoutes(httpsApp, add, cacheUIHandler)

	return httpsApp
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
        os.Remove(tmpCert); os.Remove(tmpKey); os.Remove(tmpChain)
        return fmt.Errorf("downloaded cert empty or missing")
    }

    // atomically replace
    os.Rename(tmpCert, certFile)
    os.Rename(tmpKey, keyFile)
    os.Rename(tmpChain, chainFile)

        log.Infof("Certificates refreshed from local-ip.co")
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
    if err != nil { return err }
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
    if err != nil { return nil, err }
    if resp.StatusCode < 200 || resp.StatusCode >= 300 { resp.Body.Close(); return nil, fmt.Errorf("http error: %d", resp.StatusCode) }
    return resp.Body, nil
}

func setupRoutes(app *fiber.App, add *addon.Addon, cacheUIHandler *handlers.CacheUIHandler) {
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
    app.Get("/configure", static.HandleConfigure)
    app.Get("/:userData/configure", static.HandleConfigure)
    app.Get("/cache-stats", add.HandleCacheStats)
    app.Post("/cache-refresh", add.HandleCacheRefresh)
    app.Get("/config/download-tags", add.HandleGetDownloadTags)
    app.Post("/config/download-tags", add.HandleSetDownloadTags)
    app.Get("/debug/download-config", add.HandleDebugDownloadConfig)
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

        path := cfgfile.GetConfigFilePath()
        if err := cfgfile.SaveConfig(path, body); err != nil {
            return c.Status(500).JSON(fiber.Map{"error": err.Error()})
        }

        // Re-load addon configuration and apply changes to addon internals
        go func() {
            time.Sleep(100 * time.Millisecond)
            add.ReloadConfiguration()
        }()

        // If logLevel changed via UI, apply it immediately to process-wide logging
        if lvl, ok := body["logLevel"].(string); ok && lvl != "" {
            if err := configureLogging(lvl); err != nil {
                log.Warnf("Invalid log level '%s' from UI, ignoring: %v", lvl, err)
            }
        }

        // Update current status logs immediately using the saved YAML we just wrote
        if savedCfg, err := cfgfile.LoadConfig(path); err == nil {
            logConfigurationStatus(config{}, savedCfg)
            return c.JSON(fiber.Map{"status": "ok", "data": savedCfg})
        }

        logConfigurationStatus(config{}, nil)
        return c.JSON(fiber.Map{"status": "ok"})
    })

	// Trakt routes
	app.Get("/trakt/trending", add.HandleTraktTrending)
	app.Get("/trakt/debug", add.HandleTraktDebug)

	// Debug routes
	app.Get("/metadata/debug", add.HandleMetadataDebug)
	app.Get("/database/debug", add.HandleDatabaseDebug)

	// Cache management routes
	app.Post("/cache/cleanup", add.HandleManualCleanup)
	app.Post("/cache/precache", add.HandleManualPreCache)
	app.Post("/cache/optimize", add.HandleManualCacheOptimization)

	// Logging configuration routes
	app.Get("/api/logging/level", add.HandleGetLogLevel)
	app.Post("/api/logging/level", add.HandleSetLogLevel)

	// Logging configuration UI
	app.Get("/logging", static.HandleLoggingConfig)
	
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
	app.Get("/api/cache/content", cacheUIHandler.HandleGetCachedContent)
	app.Get("/api/cache/content/:cacheKey", cacheUIHandler.HandleGetCachedContentDetail)
	app.Get("/api/cache/series/:groupKey", cacheUIHandler.HandleGetSeriesDetails)
	app.Get("/api/cache/movies/:groupKey", cacheUIHandler.HandleGetMovieDetails)
	app.Get("/api/cache/episode/:cacheKey/torrents", cacheUIHandler.HandleGetEpisodeTorrents)
	app.Get("/api/cache/item/:cacheKey/torrents", cacheUIHandler.HandleGetCacheItemTorrents)
	app.Delete("/api/cache/item/:cacheKey/torrent", cacheUIHandler.HandleDeleteCacheItemTorrent)
	app.Post("/api/cache/item/:cacheKey/send", cacheUIHandler.HandleSendTorrentToDownloader)
	app.Get("/api/cache/debug/series", cacheUIHandler.HandleDebugSeriesData)
	app.Get("/api/cache/debug/torrents", cacheUIHandler.HandleDebugTorrentData)
	app.Post("/api/cache/series/:imdbId/request-missing", cacheUIHandler.HandleRequestSeriesMissing)
	app.Post("/api/cache/request", cacheUIHandler.HandleRequestCacheContent)
	app.Delete("/api/cache/content/:cacheKey", cacheUIHandler.HandleDeleteCachedContent)
	app.Delete("/api/cache/clear", cacheUIHandler.HandleClearCache)
	app.Post("/api/cache/cleanup-duplicates", cacheUIHandler.HandleCleanupDuplicates)

	// Debug keys for a series/movie by IMDB id
	app.Get("/api/cache/debug/keys/:imdbId", cacheUIHandler.HandleDebugKeys)

	// Requests/queue endpoints
	app.Get("/api/requests", cacheUIHandler.HandleGetRequests)
	app.Get("/api/requests/:id", cacheUIHandler.HandleGetRequest)

	// API Routes - System
	app.Get("/api/v1/system/health", add.HandleGetHealth)
	app.Get("/api/v1/system/info", add.HandleGetSystemInfo)

	// API Routes - Configuration
	app.Get("/api/v1/config", add.HandleGetConfig)
	app.Post("/api/v1/config", add.HandleUpdateConfig)
	app.Post("/api/v1/config/validate", add.HandleValidateConfig)

	// API Routes - Logging
	app.Get("/api/logging/level", add.HandleGetLogLevel)
	app.Post("/api/logging/level", add.HandleSetLogLevel)
	app.Get("/api/v1/logs", add.HandleGetLogs)
	app.Delete("/api/v1/logs", add.HandleClearLogs)

	// Web UI routes (SPA fallback - serves built React app)
	// This should come after API routes to avoid conflicts
	app.Get("/*", static.HandleWebUI)
}

// /debug/certs - reports certificate existence and expiration
func certsDebugHandler(c *fiber.Ctx) error {
    certFile := "/etc/ssl/local-ip-co/server.pem"
    keyFile := "/etc/ssl/local-ip-co/server.key"
    chainFile := "/etc/ssl/local-ip-co/chain.pem"

    info := fiber.Map{
        "cert_exists": false,
        "key_exists": false,
        "chain_exists": false,
    }

    if st, err := os.Stat(certFile); err == nil && st.Size() > 0 { info["cert_exists"] = true }
    if st, err := os.Stat(keyFile); err == nil && st.Size() > 0 { info["key_exists"] = true }
    if st, err := os.Stat(chainFile); err == nil && st.Size() > 0 { info["chain_exists"] = true }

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

