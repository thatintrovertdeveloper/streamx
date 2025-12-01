package addon

import (
	"encoding/json"
	"strconv"

	"gitlab.com/dx616b/streamx/internal/config"
)

type UserData struct {
	// Unified config - single source of truth
	userConfig *config.UserConfig
}

// Interface methods for torrent service compatibility
func (ud *UserData) GetProwlarrURL() string    { return ud.getUserConfig().ProwlarrURL }
func (ud *UserData) GetProwlarrAPIKey() string { return ud.getUserConfig().ProwlarrAPIKey }
func (ud *UserData) GetMinResolution() string  { return strconv.Itoa(ud.getUserConfig().MinResolution) }
func (ud *UserData) GetMaxResolution() string  { return strconv.Itoa(ud.getUserConfig().MaxResolution) }
func (ud *UserData) GetMinSize() string {
	return strconv.FormatFloat(ud.getUserConfig().MinSizeGB, 'f', 1, 64)
}
func (ud *UserData) GetMaxSize() string {
	return strconv.FormatFloat(ud.getUserConfig().MaxSizeGB, 'f', 1, 64)
}
func (ud *UserData) GetMinSeeders() string { return strconv.Itoa(ud.getUserConfig().MinSeeders) }
func (ud *UserData) GetExcludedQualities() string {
	return ud.getUserConfig().GetExcludedQualitiesString()
}
func (ud *UserData) GetSearchTimeout() string { return strconv.Itoa(ud.getUserConfig().SearchTimeout) }
func (ud *UserData) GetPruneTopN() string     { return strconv.Itoa(ud.getUserConfig().PruneTopN) }
func (ud *UserData) GetMinScore() string {
	return strconv.FormatFloat(ud.getUserConfig().MinScore, 'f', 1, 64)
}
func (ud *UserData) GetCacheMinSeeders() string {
	return strconv.Itoa(ud.getUserConfig().CacheMinSeeders)
}
func (ud *UserData) GetPreferredResolution() string {
	return strconv.Itoa(ud.getUserConfig().PreferredResolution)
}

// GetUserConfig returns the unified user configuration
func (ud *UserData) GetUserConfig() *config.UserConfig {
	if ud.userConfig == nil {
		ud.userConfig = config.DefaultUserConfig()
	}
	return ud.userConfig
}

// getUserConfig is a private helper method
func (ud *UserData) getUserConfig() *config.UserConfig {
	return ud.GetUserConfig()
}

// SetUserConfigFromYAML sets the user configuration from YAML config
func (ud *UserData) SetUserConfigFromYAML(yamlConfig config.Config) {
	ud.userConfig = config.FromYAMLConfig(yamlConfig)
}

// NewUserDataWithDefaults creates UserData with sensible defaults
func NewUserDataWithDefaults() *UserData {
	return &UserData{
		userConfig: config.DefaultUserConfig(),
	}
}

// NewUserDataFromYAML creates UserData from YAML configuration
func NewUserDataFromYAML(yamlConfig config.Config) *UserData {
	return &UserData{
		userConfig: config.FromYAMLConfig(yamlConfig),
	}
}

// MarshalJSON implements custom JSON marshaling
func (ud *UserData) MarshalJSON() ([]byte, error) {
	if ud.userConfig == nil {
		ud.userConfig = config.DefaultUserConfig()
	}
	return json.Marshal(ud.userConfig)
}

// UnmarshalJSON implements custom JSON unmarshaling
func (ud *UserData) UnmarshalJSON(data []byte) error {
	if ud.userConfig == nil {
		ud.userConfig = config.DefaultUserConfig()
	}

	// Use an alias to avoid infinite recursion on UnmarshalJSON
	type alias config.UserConfig
	return json.Unmarshal(data, (*alias)(ud.userConfig))
}
