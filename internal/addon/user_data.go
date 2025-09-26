package addon

type UserData struct {
	ProwlarrURL       string `json:"pUrl"`
	ProwlarrAPIKey    string `json:"pKey"`
	ProwlarrTags      string `json:"pTags"`
	MinResolution     string `json:"minRes"`
	MaxResolution     string `json:"maxRes"`
	MinSize           string `json:"minSize"`
	MaxSize           string `json:"maxSize"`
	MinSeeders        string `json:"minSeeders"`
	ExcludedQualities string `json:"excludedQualities"`
	SearchTimeout     string `json:"searchTimeout"`
	SortMethod        string `json:"sortMethod"`
	PruneTopN         string `json:"pruneTopN"`
	MinScore          string `json:"minScore"`
}

// Interface methods for torrent service compatibility
func (ud *UserData) GetProwlarrURL() string       { return ud.ProwlarrURL }
func (ud *UserData) GetProwlarrAPIKey() string    { return ud.ProwlarrAPIKey }
func (ud *UserData) GetProwlarrTags() string      { return ud.ProwlarrTags }
func (ud *UserData) GetMinResolution() string     { return ud.MinResolution }
func (ud *UserData) GetMaxResolution() string     { return ud.MaxResolution }
func (ud *UserData) GetMinSize() string           { return ud.MinSize }
func (ud *UserData) GetMaxSize() string           { return ud.MaxSize }
func (ud *UserData) GetMinSeeders() string        { return ud.MinSeeders }
func (ud *UserData) GetExcludedQualities() string { return ud.ExcludedQualities }
func (ud *UserData) GetSearchTimeout() string     { return ud.SearchTimeout }
func (ud *UserData) GetPruneTopN() string         { return ud.PruneTopN }
func (ud *UserData) GetMinScore() string          { return ud.MinScore }

// NewUserDataWithDefaults creates UserData with sensible defaults
func NewUserDataWithDefaults() *UserData {
	return &UserData{
		ProwlarrTags:      "",                                                    // Empty = use all indexers
		MinResolution:     "720",                                                 // 720p minimum for good quality
		MaxResolution:     "2160",                                                // 4K maximum
		MinSize:           "0.5",                                                 // 0.5GB minimum to avoid low quality
		MaxSize:           "25",                                                  // 25GB maximum to avoid oversized files
		MinSeeders:        "10",                                                  // 5 seeders minimum for reliability
		ExcludedQualities: "cam,camrip,telesync,tsrip,hdcam,tc,ppvrip,r5,vhsscr", // Exclude poor quality
		SearchTimeout:     "60",                                                  // 45 seconds for good balance
		SortMethod:        "quality",                                             // Quality score method
		PruneTopN:         "5",
		MinScore:          "30",
	}
}

// ApplyDefaults fills in any missing values with defaults
func (u *UserData) ApplyDefaults() {
	defaults := NewUserDataWithDefaults()

	if u.ProwlarrTags == "" {
		u.ProwlarrTags = defaults.ProwlarrTags
	}
	if u.MinResolution == "" {
		u.MinResolution = defaults.MinResolution
	}
	if u.MaxResolution == "" {
		u.MaxResolution = defaults.MaxResolution
	}
	if u.MinSize == "" {
		u.MinSize = defaults.MinSize
	}
	if u.MaxSize == "" {
		u.MaxSize = defaults.MaxSize
	}
	if u.MinSeeders == "" {
		u.MinSeeders = defaults.MinSeeders
	}
	if u.ExcludedQualities == "" {
		u.ExcludedQualities = defaults.ExcludedQualities
	}
	if u.SearchTimeout == "" {
		u.SearchTimeout = defaults.SearchTimeout
	}
	if u.SortMethod == "" {
		u.SortMethod = defaults.SortMethod
	}
	if u.PruneTopN == "" {
		u.PruneTopN = defaults.PruneTopN
	}
	if u.MinScore == "" {
		u.MinScore = defaults.MinScore
	}
}
