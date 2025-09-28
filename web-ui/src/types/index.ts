export type CacheItem = {
  cache_key: string
  imdb_id: string
  title: string
  year?: number
  content_type: 'movie' | 'series'
  torrent_count: number
  created_at: string
}

export type SelectedItem = {
  key: string
  source: 'cache' | 'trakt'
  cache_key?: string
  imdb_id?: string
  title: string
  content_type: 'movie' | 'series'
}

export type CombinedRow = {
  key: string
  source: 'cache' | 'trakt'
  title: string
  imdb_id?: string
  content_type: 'movie' | 'series'
  torrents?: number
  created_at?: string
  status: string
  year?: number
  cache_key?: string
  cacheItem?: CacheItem
  traktItem?: TraktResult
}

export type TraktResult = {
  title: string
  type: string
  imdb_id?: string
  year?: number
  has_cache?: boolean
  overview?: string
  runtime?: number
  language?: string
  genres?: string[]
  rating?: number
  languages?: string[]
}
