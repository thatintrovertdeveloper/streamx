package prowlarr

import (
	"encoding/hex"
)

type TorrentID []byte

type Indexer struct {
	ID           int                 `json:"id"`
	Name         string              `json:"name"`
	SortName     string              `json:"sortName"`
	Enable       bool                `json:"enable"`
	Capabilities IndexerCapabilities `json:"capabilities"`
}

type IndexerCapabilities struct {
	LimitMax      int `json:"limitsMax"`
	LimitDefaults int `json:"limitsDefault"`
}

type Torrent struct {
	GID       TorrentID
	ID        int      `json:"id"`
	Title     string   `json:"title"`
	FileName  string   `json:"fileName"`
	Guid      string   `json:"guid"`
	Seeders   uint     `json:"seeders"`
	Size      uint     `json:"size"`
	Imdb      uint     `json:"imdbId"`
	TMDb      uint     `json:"TMDb"`
	TVDBId    uint     `json:"TVDBId"`
	Link      string   `json:"downloadUrl"`
	MagnetUri string   `json:"magnetUrl"`
	InfoHash  string   `json:"infoHash"`
	Year      uint     `json:"Year"`
	Languages []string `json:"Languages"`
	Subs      []string `json:"Subs"`
	Peers     uint     `json:"Peers"`
	Files     uint     `json:"files"`
}

type RSSItem struct {
	Channel ChannelItem `xml:"channel"`
}

type ChannelItem struct {
	Items []Torrent `xml:"item"`
}

func (t TorrentID) ToString() string {
	return hex.EncodeToString(t)
}

func TorrentIDFromString(encoded string) (TorrentID, error) {
	return hex.DecodeString(encoded)
}

// DownloadRequest represents a request to send a torrent to a download client
type DownloadRequest struct {
	DownloadURL      string `json:"downloadUrl"`
	Title           string `json:"title"`
	DownloadClientID int    `json:"downloadClientId"`
	IndexerID       int    `json:"indexerId"`
}

// DownloadResponse represents the response from sending a torrent to download client
type DownloadResponse struct {
	ID     string `json:"id"`
	Status string `json:"status"`
	Title  string `json:"title"`
}

// DownloadClient represents a configured download client in Prowlarr
type DownloadClient struct {
	ID           int    `json:"id"`
	Name         string `json:"name"`
	Enable       bool   `json:"enable"`
	Implementation string `json:"implementation"`
	ConfigContract string `json:"configContract"`
}
