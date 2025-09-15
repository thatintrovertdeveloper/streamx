package addon

type UserData struct {
	RDAPIKey          string `json:"rd"`
	ProwlarrURL       string `json:"pUrl"`
	ProwlarrAPIKey    string `json:"pKey"`
	MinResolution     string `json:"minRes"`
	MaxResolution     string `json:"maxRes"`
	MinSize           string `json:"minSize"`
	MaxSize           string `json:"maxSize"`
	MinSeeders        string `json:"minSeeders"`
	ExcludedQualities string `json:"excludedQualities"`
	SearchTimeout     string `json:"searchTimeout"`
	SortMethod        string `json:"sortMethod"`
}
