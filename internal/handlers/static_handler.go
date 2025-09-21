package handlers

import (
	"github.com/gofiber/fiber/v2"
)

// StaticHandler handles static file serving
type StaticHandler struct{}

// NewStaticHandler creates a new static handler
func NewStaticHandler() *StaticHandler {
	return &StaticHandler{}
}

// HandleLogo serves the static logo file
func (sh *StaticHandler) HandleLogo(c *fiber.Ctx) error {
	// Set content type for SVG
	c.Set("Content-Type", "image/svg+xml")
	c.Set("Cache-Control", "public, max-age=86400") // Cache for 24 hours
	
	// Serve the static logo file
	return c.SendFile("/bin/logo.svg")
}

// HandleDownload handles download requests (currently disabled)
func (sh *StaticHandler) HandleDownload(c *fiber.Ctx) error {
	return c.Status(400).JSON(fiber.Map{
		"error": "Download endpoint not supported in this version.",
	})
}
