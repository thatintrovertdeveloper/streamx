package addon

import (
	"github.com/dbytex91/streamx/internal/prowlarr"
	"github.com/dbytex91/streamx/internal/trakt"
)

func WithID(id string) Option {
	return func(a *Addon) {
		a.id = id
	}
}

func WithName(name string) Option {
	return func(a *Addon) {
		a.name = name
	}
}

func WithProwlarr(prowlarrUrl string, prowlarrApiKey string, prowlarrTags string) Option {
	return func(a *Addon) {
		a.prowlarrClient = prowlarr.New(prowlarrUrl, prowlarrApiKey)
		a.prowlarrURL = prowlarrUrl
		a.prowlarrAPIKey = prowlarrApiKey
		a.prowlarrTags = prowlarrTags
	}
}



func WithVersion(version string) Option {
	return func(a *Addon) {
		a.version = version
	}
}

func WithTraktAPIKey(apiKey string) Option {
	return func(a *Addon) {
		// Recreate Trakt cache with API key
		if apiKey != "" {
			a.traktCache = trakt.NewCache(traktCacheSize, apiKey)
		}
	}
}
