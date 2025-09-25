package model

import (
    "gitlab.com/dx616b/streamx/internal/prowlarr"
    "gitlab.com/dx616b/streamx/internal/titleparser"
)

// CachedStreamRecord is the canonical DTO stored in torrent_cache payloads
// Only serializable fields are included; runtime pointers are excluded.
type CachedStreamRecord struct {
    ContentType    string                 `json:"ContentType"`
    ID             string                 `json:"ID"`
    Season         int                    `json:"Season"`
    Episode        int                    `json:"Episode"`
    BaseURL        string                 `json:"BaseURL"`
    RemoteAddress  string                 `json:"RemoteAddress"`
    MetaInfo       *MetaInfo              `json:"MetaInfo"`
    TitleInfo      *titleparser.MetaInfo  `json:"TitleInfo"`
    Indexer        *prowlarr.Indexer      `json:"Indexer"`
    Torrent        *prowlarr.Torrent      `json:"Torrent"`
    SearchBySeason bool                   `json:"SearchBySeason"`
}


