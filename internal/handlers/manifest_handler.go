package handlers

import (
	"github.com/gofiber/fiber/v2"
	"gitlab.com/dx616b/streamx/internal/addon"
	log "gitlab.com/dx616b/streamx/internal/logging"
)

// ManifestHandler handles manifest generation
type ManifestHandler struct {
	id              string
	name            string
	version         string
	description     string
	prowlarrClient  interface{} // *prowlarr.Prowlarr
	parseUserData   func(c *fiber.Ctx) (*addon.UserData, error)
}

// NewManifestHandler creates a new manifest handler
func NewManifestHandler(
	id, name, version, description string,
	prowlarrClient interface{},
	parseUserData func(c *fiber.Ctx) (*addon.UserData, error),
) *ManifestHandler {
	return &ManifestHandler{
		id:             id,
		name:           name,
		version:        version,
		description:    description,
		prowlarrClient: prowlarrClient,
		parseUserData:  parseUserData,
	}
}

// HandleGetManifest generates the addon manifest
func (mh *ManifestHandler) HandleGetManifest(c *fiber.Ctx) error {
	log.Info("ManifestHandler.HandleGetManifest called")
	// Check if this is the base route (/manifest.json) or userData route (/:userData/manifest.json)
	userDataRaw := c.Params("userData")
	
	var configRequired bool
	
	if userDataRaw == "" {
		// Base route - only require configuration if no environment clients are available
		configRequired = mh.prowlarrClient == nil
	} else {
		// userData route - try to parse userData
		_, err := mh.parseUserData(c)
		configRequired = err != nil
	}

	manifest := &addon.Manifest{
		ID:          mh.id,
		Name:        mh.name,
		Description: mh.description,
		Version:     mh.version,
		ResourceItems: []addon.ResourceItem{
			{
				Name:       addon.ResourceStream,
				Types:      []addon.ContentType{addon.ContentTypeMovie, addon.ContentTypeSeries},
				IDPrefixes: []string{"tt"},
			},
		},
		Types:      []addon.ContentType{addon.ContentTypeMovie, addon.ContentTypeSeries},
		Catalogs:   []addon.CatalogItem{},
		IDPrefixes: []string{"tt"},
		Logo:       c.BaseURL() + "/logo",
		BehaviorHints: &addon.BehaviorHints{
			Configurable:          true,
			ConfigurationRequired: configRequired,
		},
	}

	return c.JSON(manifest)
}
