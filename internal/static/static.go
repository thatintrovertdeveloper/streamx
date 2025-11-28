package static

import (
	_ "embed"
	"os"
	"path/filepath"
	"strings"

	"github.com/gofiber/fiber/v2"
)

//go:embed configure.html
var configure []byte

func HandleConfigure(c *fiber.Ctx) error {
	c.Response().Header.Add("Cache-control", "max-age=86400, public")
	c.Set(fiber.HeaderContentType, fiber.MIMETextHTML)
	return c.Send(configure)
}

// HandleWebUI serves the built React application
func HandleWebUI(c *fiber.Ctx) error {
	// Get the path from the URL
	path := c.Path()

	// Skip API routes - let them be handled by specific handlers
	if strings.HasPrefix(path, "/api") {
		return c.Next()
	}

	// Remove leading slash to get the file path
	if path == "/" {
		path = "/index.html"
	} else if !strings.HasSuffix(path, ".html") && !strings.Contains(path, ".") {
		// If it's a route without extension, serve index.html (SPA routing)
		path = "/index.html"
	}

	// Get the web UI directory from environment or default.
	// Prefer the built assets in ./web-ui/dist if present.
	webUIDir := os.Getenv("WEB_UI_DIR")
	if webUIDir == "" {
		// Check for dist output first
		distPath := filepath.Join("./web-ui", "dist")
		if stat, err := os.Stat(distPath); err == nil && stat.IsDir() {
			webUIDir = distPath
		} else {
			webUIDir = "./web-ui"
		}
	}

	// Construct the full file path
	filePath := filepath.Join(webUIDir, path)

	// Check if file exists
	if _, err := os.Stat(filePath); os.IsNotExist(err) {
		// If file doesn't exist, serve index.html (SPA fallback)
		filePath = filepath.Join(webUIDir, "index.html")
	}

	// Set appropriate headers
	if strings.HasSuffix(path, ".html") {
		c.Set(fiber.HeaderContentType, fiber.MIMETextHTML)
	} else if strings.HasSuffix(path, ".css") {
		c.Set(fiber.HeaderContentType, "text/css")
	} else if strings.HasSuffix(path, ".js") {
		c.Set(fiber.HeaderContentType, "application/javascript")
	}

	// Set cache headers
	if strings.HasSuffix(path, ".html") {
		c.Response().Header.Add("Cache-Control", "no-cache, no-store, must-revalidate")
	} else {
		c.Response().Header.Add("Cache-Control", "public, max-age=31536000") // 1 year for static assets
	}

	// Send the file
	return c.SendFile(filePath)
}

// HandleNewWebUI serves the new tab-based React application
func HandleNewWebUI(c *fiber.Ctx) error {
	// Get the path from the URL and remove the /new prefix
	path := c.Path()
	path = strings.TrimPrefix(path, "/new")

	// Allow only known SPA routes and static assets; return 404 for everything else.
	// Known SPA routes (from web-ui-new/src/App.tsx): "/", "/database", "/settings"
	isKnownSPARoute := (path == "/" || path == "" ||
		strings.HasPrefix(path, "/database") ||
		strings.HasPrefix(path, "/settings"))

	// Allow static asset requests (e.g. /assets/*.js, /assets/*.css, favicon, etc.)
	isStaticAsset := strings.Contains(path, ".") || strings.HasPrefix(path, "/assets")

	if !isKnownSPARoute && !isStaticAsset && !strings.HasPrefix(path, "/api") {
		// For non-API, non-SPA, non-asset routes, respond with 404 instead of serving the SPA.
		return c.Status(fiber.StatusNotFound).JSON(fiber.Map{
			"error": "not found",
		})
	}

	// Skip API routes - let them be handled by specific handlers
	if strings.HasPrefix(path, "/api") {
		return c.Next()
	}

	// Remove leading slash to get the file path
	if path == "/" || path == "" {
		path = "/index.html"
	} else if !strings.HasSuffix(path, ".html") && !strings.Contains(path, ".") {
		// If it's a route without extension, serve index.html (SPA routing)
		path = "/index.html"
	}

	// Get the new web UI directory from environment or default.
	webUIDir := os.Getenv("WEB_UI_NEW_DIR")
	if webUIDir == "" {
		// Check for dist output first
		distPath := filepath.Join("./web-ui-new", "dist")
		if stat, err := os.Stat(distPath); err == nil && stat.IsDir() {
			webUIDir = distPath
		} else {
			webUIDir = "./web-ui-new"
		}
	}

	// Construct the full file path
	filePath := filepath.Join(webUIDir, path)

	// Check if file exists
	if _, err := os.Stat(filePath); os.IsNotExist(err) {
		// If file doesn't exist, serve index.html (SPA fallback)
		filePath = filepath.Join(webUIDir, "index.html")
	}

	// Set appropriate headers
	if strings.HasSuffix(path, ".html") {
		c.Set(fiber.HeaderContentType, fiber.MIMETextHTML)
	} else if strings.HasSuffix(path, ".css") {
		c.Set(fiber.HeaderContentType, "text/css")
	} else if strings.HasSuffix(path, ".js") {
		c.Set(fiber.HeaderContentType, "application/javascript")
	}

	// Set cache headers
	if strings.HasSuffix(path, ".html") {
		c.Response().Header.Add("Cache-Control", "no-cache, no-store, must-revalidate")
	} else {
		c.Response().Header.Add("Cache-Control", "public, max-age=31536000") // 1 year for static assets
	}

	// Send the file
	return c.SendFile(filePath)
}
