package addon

type StreamItem struct {
	URL           string               `json:"url,omitempty"`
	YoutubeID     string               `json:"ytId,omitempty"`
	InfoHash      string               `json:"infoHash,omitempty"`
	ExternalURL   string               `json:"externalUrl,omitempty"`
	Name          string               `json:"name,omitempty"`
	Description   string               `json:"description,omitempty"`
	Title         string               `json:"title,omitempty"`
	FileIndex     *uint8               `json:"fileIdx,omitempty"` // Pointer to distinguish unset from 0
	BehaviorHints *StreamBehaviorHints `json:"behaviorHints,omitempty"`
}

type StreamBehaviorHints struct {
	FileName        string   `json:"filename,omitempty"`
	BingleGroup     string   `json:"bingeGroup,omitempty"`
	VideoSize       uint64   `json:"videoSize,omitempty"`
	// StreamX branding
	AddonName       string   `json:"addonName,omitempty"`
	AddonVersion    string   `json:"addonVersion,omitempty"`
	// Enhanced metadata
	Quality         string   `json:"quality,omitempty"`
	Resolution      string   `json:"resolution,omitempty"`
	Codec           string   `json:"codec,omitempty"`
	Audio           string   `json:"audio,omitempty"`
	Container       string   `json:"container,omitempty"`
	Languages       []string `json:"languages,omitempty"`
	Subtitles       []string `json:"subtitles,omitempty"`
	Seeders         uint     `json:"seeders,omitempty"`
	Peers           uint     `json:"peers,omitempty"`
	FileCount       uint     `json:"fileCount,omitempty"`
	IndexerName     string   `json:"indexerName,omitempty"`
	IndexerID       int      `json:"indexerId,omitempty"`
	Year            uint     `json:"year,omitempty"`
	IMDBID          uint     `json:"imdbId,omitempty"`
	TMDBID          uint     `json:"tmdbId,omitempty"`
	TVDBID          uint     `json:"tvdbId,omitempty"`
	Is3D            bool     `json:"is3D,omitempty"`
	// Series specific
	Season          int      `json:"season,omitempty"`
	Episode         int      `json:"episode,omitempty"`
	EpisodeTitle    string   `json:"episodeTitle,omitempty"`
	// Quality score for sorting
	QualityScore    float64  `json:"qualityScore,omitempty"`
}
