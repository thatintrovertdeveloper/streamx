package main

import (
	"os"
	"regexp"
	"time"

	"github.com/caarlos0/env/v11"
	"github.com/gofiber/fiber/v2"
	"github.com/gofiber/fiber/v2/log"
	"github.com/gofiber/fiber/v2/middleware/cors"
	"github.com/gofiber/fiber/v2/middleware/logger"
	"github.com/gofiber/fiber/v2/middleware/recover"
	_ "github.com/joho/godotenv/autoload"

	"github.com/dbytex91/streamx/internal/addon"
	"github.com/dbytex91/streamx/internal/static"
)

type config struct {
	ProwlarrURL    string `env:"PROWLARR_URL"`
	ProwlarrAPIKey string `env:"PROWLARR_API_KEY"`
	RealDebridKey  string `env:"REAL_DEBRID_API_KEY"`
}

var (
	maskedPathPattern = regexp.MustCompile(`^/([\w%]+)/(?:configure|stream|download|manifest)`)
	version           = "2.0.0"
)

func main() {
	cfg := config{}
	_ = env.Parse(&cfg)

	app := fiber.New()
	app.Use(cors.New())
	app.Use(recover.New(recover.Config{
		EnableStackTrace: true,
	}))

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

	opts := []addon.Option{
		addon.WithID("com.streamx.addon"),
		addon.WithName("StreamX"),
		addon.WithVersion(version),
	}
	
	// Only add Prowlarr client if both URL and API key are provided
	if cfg.ProwlarrURL != "" && cfg.ProwlarrAPIKey != "" {
		opts = append(opts, addon.WithProwlarr(cfg.ProwlarrURL, cfg.ProwlarrAPIKey))
	}
	
	// Only add Real Debrid client if API key is provided
	if cfg.RealDebridKey != "" {
		opts = append(opts, addon.WithRealDebrid(cfg.RealDebridKey))
	}
	
	add := addon.New(opts...)

	app.Get("/manifest.json", add.HandleGetManifest)
	app.Get("/:userData/manifest.json", add.HandleGetManifest)
	app.Get("/logo", add.HandleLogo)
	app.Get("/:userData/logo", add.HandleLogo)
	app.Get("/stream/:type/:id.json", add.HandleGetStreams)
	app.Get("/:userData/stream/:type/:id.json", add.HandleGetStreams)
	app.Get("/download/:infoHash/:fileID", add.HandleDownload)
	app.Get("/:userData/download/:infoHash/:fileID", add.HandleDownload)
	app.Head("/download/:infoHash/:fileID", add.HandleDownload)
	app.Head("/:userData/download/:infoHash/:fileID", add.HandleDownload)
	app.Post("/trigger-download/:infoHash", add.HandleTriggerDownload)
	app.Post("/:userData/trigger-download/:infoHash", add.HandleTriggerDownload)
	
	// Prowlarr App Integration endpoints (masquerading as Radarr)
	// v1 endpoints
	app.Get("/api/v1/system/status", add.HandleSystemStatus)
	app.Get("/api/v1/health", add.HandleHealth)
	app.Post("/api/v1/indexer", add.HandleIndexerSync)
	app.Put("/api/v1/indexer/:id", add.HandleIndexerUpdate)
	app.Delete("/api/v1/indexer/:id", add.HandleIndexerDelete)
	app.Get("/api/v1/movie", add.HandleMovieList)
	app.Get("/api/v1/rootfolder", add.HandleRootFolders)
	app.Get("/api/v1/profile", add.HandleProfiles)
	app.Get("/api/v1/qualityprofile", add.HandleQualityProfiles)
	app.Get("/api/v1/indexer/schema", add.HandleIndexerSchema)
	
	// v3 endpoints that Prowlarr expects
	app.Get("/api/v3/system/status", add.HandleSystemStatus)
	app.Get("/api/v3/health", add.HandleHealth)
	app.Get("/api/v3/indexer/schema", add.HandleIndexerSchema)
	app.Post("/api/v3/indexer", add.HandleIndexerSync)
	app.Post("/api/v3/indexer/test", add.HandleIndexerTest)
	app.Put("/api/v3/indexer/:id", add.HandleIndexerUpdate)
	app.Delete("/api/v3/indexer/:id", add.HandleIndexerDelete)
	app.Get("/api/v3/movie", add.HandleMovieList)
	app.Get("/api/v3/rootfolder", add.HandleRootFolders)
	app.Get("/api/v3/profile", add.HandleProfiles)
	app.Get("/api/v3/qualityprofile", add.HandleQualityProfiles)
	
	app.Get("/configure", static.HandleConfigure)
	app.Get("/:userData/configure", static.HandleConfigure)

	// Check if SSL is enabled
	sslEnabled := os.Getenv("SSL_ENABLED") == "true"
	
	if sslEnabled {
		// Start HTTPS server in a goroutine
		go func() {
			httpsApp := fiber.New(fiber.Config{
				AppName: "StreamX SSL",
			})
			
			// Add same middleware as HTTP server
			httpsApp.Use(cors.New())
			httpsApp.Use(recover.New(recover.Config{
				EnableStackTrace: true,
			}))
			
			// Copy all routes to HTTPS app
			httpsApp.Get("/manifest.json", add.HandleGetManifest)
			httpsApp.Get("/:userData/manifest.json", add.HandleGetManifest)
			httpsApp.Get("/logo", add.HandleLogo)
			httpsApp.Get("/:userData/logo", add.HandleLogo)
			httpsApp.Get("/stream/:type/:id.json", add.HandleGetStreams)
			httpsApp.Get("/:userData/stream/:type/:id.json", add.HandleGetStreams)
			httpsApp.Get("/download/:infoHash/:fileID", add.HandleDownload)
			httpsApp.Get("/:userData/download/:infoHash/:fileID", add.HandleDownload)
			httpsApp.Head("/download/:infoHash/:fileID", add.HandleDownload)
			httpsApp.Head("/:userData/download/:infoHash/:fileID", add.HandleDownload)
			httpsApp.Post("/trigger-download/:infoHash", add.HandleTriggerDownload)
			httpsApp.Post("/:userData/trigger-download/:infoHash", add.HandleTriggerDownload)
			
			// Prowlarr App Integration endpoints (masquerading as Radarr)
			// v1 endpoints
			httpsApp.Get("/api/v1/system/status", add.HandleSystemStatus)
			httpsApp.Get("/api/v1/health", add.HandleHealth)
			httpsApp.Post("/api/v1/indexer", add.HandleIndexerSync)
			httpsApp.Put("/api/v1/indexer/:id", add.HandleIndexerUpdate)
			httpsApp.Delete("/api/v1/indexer/:id", add.HandleIndexerDelete)
			httpsApp.Get("/api/v1/movie", add.HandleMovieList)
			httpsApp.Get("/api/v1/rootfolder", add.HandleRootFolders)
			httpsApp.Get("/api/v1/profile", add.HandleProfiles)
			httpsApp.Get("/api/v1/qualityprofile", add.HandleQualityProfiles)
			httpsApp.Get("/api/v1/indexer/schema", add.HandleIndexerSchema)
			
			// v3 endpoints that Prowlarr expects
			httpsApp.Get("/api/v3/system/status", add.HandleSystemStatus)
			httpsApp.Get("/api/v3/health", add.HandleHealth)
			httpsApp.Get("/api/v3/indexer/schema", add.HandleIndexerSchema)
			httpsApp.Post("/api/v3/indexer", add.HandleIndexerSync)
			httpsApp.Post("/api/v3/indexer/test", add.HandleIndexerTest)
			httpsApp.Put("/api/v3/indexer/:id", add.HandleIndexerUpdate)
			httpsApp.Delete("/api/v3/indexer/:id", add.HandleIndexerDelete)
			httpsApp.Get("/api/v3/movie", add.HandleMovieList)
			httpsApp.Get("/api/v3/rootfolder", add.HandleRootFolders)
			httpsApp.Get("/api/v3/profile", add.HandleProfiles)
			httpsApp.Get("/api/v3/qualityprofile", add.HandleQualityProfiles)
			
			httpsApp.Get("/configure", static.HandleConfigure)
			httpsApp.Get("/:userData/configure", static.HandleConfigure)
			
			// SSL certificate paths
			certFile := "/etc/ssl/local-ip-co/server.pem"
			keyFile := "/etc/ssl/local-ip-co/server.key"
			
			log.Infof("Starting HTTPS server on :7443 with SSL domain: %s", os.Getenv("SSL_DOMAIN"))
			log.Fatal(httpsApp.ListenTLS(":7443", certFile, keyFile))
		}()
	}
	
	log.Infof("Starting HTTP server on :7000")
	log.Fatal(app.Listen(":7000"))
}
