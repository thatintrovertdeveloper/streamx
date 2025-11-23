export type CacheItem = {
  cache_key: string
  imdb_id: string
  title: string
  year?: number
  content_type: 'movie' | 'series'
  torrent_count: number
  created_at: string
  last_accessed?: string
  season?: number
  episode?: number
  is_episode?: boolean
  series_title?: string
  seeders?: number
  best_quality?: string
  max_seeders?: number
  has_magnet?: boolean
  dimension?: string
  tmdb_id?: number
  poster_url?: string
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
  last_accessed?: string
  status: string
  year?: number
  cache_key?: string
  cacheItem?: CacheItem
  traktItem?: TraktResult
  season?: number
  episode?: number
  is_episode?: boolean
  series_title?: string
  seeders?: number
  best_quality?: string
  max_seeders?: number
  has_magnet?: boolean
  dimension?: string
  isSeriesGroup?: boolean
  episodeCount?: number
  episodes?: CacheItem[]
  tmdb_id?: number
  poster_url?: string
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
  poster?: string
  slug?: string
  trakt_id?: number
  tmdb_id?: number
  tvdb_id?: number
  certification?: string
  network?: string
  status?: string
  first_aired?: string
  released?: string
  fanart?: string
  country?: string
  cache_status?: string
  source?: string
}

export type TraktSearchResponse = {
  query?: string
  type?: string
  page?: number
  limit?: number
  page_count?: number
  item_count?: number
  items: TraktResult[]
}

export type TorrentDetail = {
  id: string
  title: string
  size: number
  seeders: number
  leechers: number
  quality: string
  resolution?: number
  indexer: string
  magnetUrl?: string
  infoHash?: string
  downloadUrl?: string
  publishedAt: string
  season?: number
  episode?: number
  cacheKey?: string
  year?: number
}

export type DatabaseStats = {
  total_movies: number
  total_series: number
  total_torrents: number
  database_size_mb: number
  total_episodes?: number
  total_seasons?: number
  avg_quality?: string
  oldest_torrent?: string
  newest_torrent?: string
}
