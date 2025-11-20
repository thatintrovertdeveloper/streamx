import { useState } from 'react'
import { useNavigate } from 'react-router-dom'
import { CombinedRow, SelectedItem, TorrentDetail } from '../types'
import api from '../services/api'
import { useNotifications } from './NotificationProvider'
import { formatBytes, parseTorrentTitle } from '../utils/format'
import LoadingSkeleton from './LoadingSkeleton'

interface DataTableProps {
  rows: CombinedRow[]
  loading: boolean
  selected: Record<string, SelectedItem>
  onSelectAll: (checked: boolean) => void
  onToggleSelection: (row: CombinedRow, checked: boolean) => void
  onSort: (column: 'title' | 'type') => void
  disableInteractions?: boolean
}

interface TorrentRowProps {
  row: CombinedRow
  isSelected: boolean
  onToggleSelection: (row: CombinedRow, checked: boolean) => void
  disableInteractions?: boolean
}

interface EpisodeRowProps {
  episode: any
  isExpanded: boolean
  onToggle: (episode: any) => void
}

function EpisodeRow({ episode, isExpanded, onToggle }: EpisodeRowProps) {
  const { showNotification } = useNotifications()
  const [torrents, setTorrents] = useState<TorrentDetail[]>([])
  const [loadingTorrents, setLoadingTorrents] = useState(false)
  const [actualTorrentCount, setActualTorrentCount] = useState<number | null>(null)

  const handleEpisodeClick = async () => {
    onToggle(episode)
    
    if (isExpanded) {
      setTorrents([])
      return
    }

    setLoadingTorrents(true)
    try {
      // Try episode-specific endpoint first
      let response
      try {
        response = await api.get(`/api/cache/episode/${encodeURIComponent(episode.cache_key || '')}/torrents`)
      } catch (error: any) {
        // If episode-specific endpoint fails (404), try the general item endpoint
        if (error.response?.status === 404) {
          response = await api.get(`/api/cache/item/${encodeURIComponent(episode.cache_key || '')}/torrents`)
        } else {
          throw error
        }
      }
      
      const data = response.data?.data || response.data
      const rawTorrents = data.torrents || []
      
      // Store the actual torrent count from the API response
      setActualTorrentCount(data.torrent_count || rawTorrents.length)
      
      // Transform raw torrents to match TraktSearchTab format
      // Handle both formats: direct format and Torrent/TitleInfo format
      const formattedTorrents: any[] = rawTorrents.map((t: any) => {
        const torrentTitle = t.Torrent?.title || t.title || 'Unknown'
        const torrentSeeders = t.Torrent?.seeders || t.seeders || 0
        const torrentSize = t.Torrent?.size || t.size || 0
        const torrentIndexer = t.Torrent?.indexer || t.indexer || 'Unknown'
        const titleInfo = t.TitleInfo || {}
        
        return {
          Torrent: {
            title: torrentTitle,
            size: torrentSize,
            seeders: torrentSeeders,
            Peers: t.Torrent?.Peers || t.leechers || 0,
            indexer: torrentIndexer,
            magnetUrl: t.Torrent?.magnetUrl || t.magnetUrl,
            infoHash: t.Torrent?.infoHash || t.infoHash,
            downloadUrl: t.Torrent?.downloadUrl || t.downloadUrl
          },
          TitleInfo: {
            Quality: titleInfo.Quality || t.quality || 'Unknown',
            Resolution: titleInfo.Resolution || t.resolution,
            Codec: titleInfo.Codec || 'Unknown',
            Audio: titleInfo.Audio || 'Unknown'
          }
        }
      })
      
      setTorrents(formattedTorrents)
    } catch (error) {
      showNotification('error', 'Failed to load episode torrent details')
    } finally {
      setLoadingTorrents(false)
    }
  }

  return (
    <>
      <div style={{
        display: 'flex',
        alignItems: 'center',
        justifyContent: 'space-between',
        padding: '12px 16px',
        backgroundColor: isExpanded ? '#1e3a8a' : '#1f2937',
        border: isExpanded ? '2px solid #3b82f6' : '1px solid #374151',
        borderRadius: '6px',
        cursor: 'pointer',
        transition: 'all 0.2s ease',
        color: '#f9fafb'
      }}>
        <button
          onClick={handleEpisodeClick}
          disabled={loadingTorrents}
          style={{
            background: 'none',
            border: 'none',
            padding: 0,
            cursor: 'pointer',
            textAlign: 'left',
            width: '100%',
            opacity: loadingTorrents ? 0.5 : 1
          }}
        >
          <div style={{ display: 'flex', alignItems: 'center', gap: '12px', flex: 1 }}>
            <div style={{ 
              fontSize: '14px', 
              fontWeight: '500',
              minWidth: '300px',
              overflow: 'hidden',
              textOverflow: 'ellipsis',
              whiteSpace: 'nowrap',
              color: '#3b82f6',
              textDecoration: 'underline'
            }}>
              {loadingTorrents ? 'Loading...' : episode.title}
            </div>
            <span style={{
              backgroundColor: '#8b5cf6',
              color: 'white',
              padding: '2px 8px',
              borderRadius: '12px',
              fontSize: '12px',
              fontWeight: '500'
            }}>
              {actualTorrentCount !== null ? actualTorrentCount : episode.torrent_count} torrents
            </span>
            {episode.season && episode.episode && (
              <span style={{
                backgroundColor: '#6b7280',
                color: 'white',
                padding: '2px 8px',
                borderRadius: '12px',
                fontSize: '12px',
                fontWeight: '500'
              }}>
                S{episode.season}E{episode.episode}
              </span>
            )}
          </div>
        </button>
      </div>
      {isExpanded && (
        <div style={{ 
          marginTop: '8px',
          padding: '16px', 
          backgroundColor: '#111827', 
          border: '1px solid #374151', 
          borderRadius: '6px'
        }}>
          <h5 style={{ 
            color: '#f9fafb', 
            marginBottom: '12px', 
            fontSize: '14px',
            fontWeight: '600'
          }}>
            Episode Torrents
          </h5>
          {torrents.length === 0 ? (
            <p style={{ color: '#9ca3af', textAlign: 'center', padding: '10px' }}>
              No torrents available
            </p>
          ) : (
            <div style={{ 
              maxHeight: '300px', 
              overflowY: 'auto',
              border: '1px solid #374151',
              borderRadius: '6px'
            }}>
              <table style={{ 
                width: '100%', 
                borderCollapse: 'collapse',
                color: '#f9fafb',
                fontSize: '12px'
              }}>
                <thead>
                  <tr style={{ backgroundColor: '#111827' }}>
                    <th style={{ padding: '10px', textAlign: 'left', borderBottom: '1px solid #374151' }}>Title</th>
                    <th style={{ padding: '10px', textAlign: 'center', borderBottom: '1px solid #374151' }}>Size</th>
                    <th style={{ padding: '10px', textAlign: 'center', borderBottom: '1px solid #374151' }}>Seeds</th>
                    <th style={{ padding: '10px', textAlign: 'center', borderBottom: '1px solid #374151' }}>Year</th>
                    <th style={{ padding: '10px', textAlign: 'center', borderBottom: '1px solid #374151' }}>Resolution</th>
                    <th style={{ padding: '10px', textAlign: 'center', borderBottom: '1px solid #374151' }}>Indexer</th>
                    <th style={{ padding: '10px', textAlign: 'center', borderBottom: '1px solid #374151' }}>Actions</th>
                  </tr>
                </thead>
                <tbody>
                  {torrents.map((torrent: any, index: number) => {
                    let fullTitle = torrent.Torrent?.title || 'Unknown'
                    
                    // Try to get full title from magnet URL (dn parameter) or downloadUrl file parameter
                    if (torrent.Torrent?.magnetUrl) {
                      try {
                        const dnMatch = torrent.Torrent.magnetUrl.match(/dn=([^&]+)/)
                        if (dnMatch) {
                          const decodedTitle = decodeURIComponent(dnMatch[1])
                          if (decodedTitle && decodedTitle.length > fullTitle.length) {
                            fullTitle = decodedTitle
                          }
                        }
                      } catch (e) {
                        // If decoding fails, use original title
                      }
                    }
                    
                    // Fallback to downloadUrl file parameter
                    if (torrent.Torrent?.downloadUrl && fullTitle === (torrent.Torrent?.title || 'Unknown')) {
                      try {
                        const fileMatch = torrent.Torrent.downloadUrl.match(/file=([^&]+)/)
                        if (fileMatch) {
                          const decodedFile = decodeURIComponent(fileMatch[1])
                          if (decodedFile && decodedFile.length > fullTitle.length) {
                            fullTitle = decodedFile.replace(/\+/g, ' ')
                          }
                        }
                      } catch (e) {
                        // If decoding fails, use original title
                      }
                    }
                    
                    const parsed = parseTorrentTitle(fullTitle)
                    
                    // Use backend-provided quality/resolution if available, otherwise use parsed values
                    const titleInfo = torrent.TitleInfo || {}
                    const backendQuality = titleInfo.Quality
                    const backendResolution = titleInfo.Resolution
                    
                    // Check if backend quality is actually a resolution (e.g., "1080p", "2160p")
                    const isBackendQualityResolution = backendQuality && /^\d+p$|^4k$/i.test(backendQuality)
                    
                    // Use backend resolution if available, otherwise check if quality is actually resolution
                    let displayResolution = backendResolution || parsed.resolution
                    if (!displayResolution && isBackendQualityResolution) {
                      // Extract resolution from backend quality (e.g., "1080p" -> 1080)
                      const resMatch = backendQuality.match(/(\d+)p/i)
                      if (resMatch) {
                        displayResolution = parseInt(resMatch[1], 10)
                      } else if (/4k/i.test(backendQuality)) {
                        displayResolution = 2160
                      }
                    }
                    
                    // Use backend quality only if it's not a resolution pattern, otherwise use parsed quality
                    const displayQuality = (backendQuality && !isBackendQualityResolution && backendQuality !== 'Unknown')
                      ? backendQuality
                      : parsed.quality
                    
                    const handleDownload = async () => {
                      try {
                        const cacheKey = episode.cache_key || ''
                        if (!cacheKey) {
                          showNotification('error', 'Cache key not available')
                          return
                        }
                        
                        const magnet = torrent.Torrent?.magnetUrl || ''
                        const infoHash = torrent.Torrent?.infoHash || ''
                        const name = fullTitle
                        
                        if (!magnet && !infoHash) {
                          showNotification('error', 'No magnet link or InfoHash available')
                          return
                        }
                        
                        // Send in POST body to avoid 431 errors with long magnet URLs
                        await api.post(`/api/cache/item/${encodeURIComponent(cacheKey)}/send`, {
                          magnet: magnet || undefined,
                          infoHash: infoHash || undefined,
                          name: name || undefined
                        })
                        showNotification('success', `Download started: ${parsed.parsedTitle}`)
                      } catch (error: any) {
                        console.error('Download failed:', error)
                        showNotification('error', `Failed to start download: ${error.response?.data?.error || error.message}`)
                      }
                    }
                    
                    return (
                      <tr key={index} style={{ borderBottom: '1px solid #374151' }}>
                        <td style={{ 
                          padding: '10px', 
                          maxWidth: '400px',
                          overflow: 'hidden',
                          textOverflow: 'ellipsis',
                          whiteSpace: 'nowrap'
                        }}>
                          {parsed.parsedTitle}
                        </td>
                        <td style={{ padding: '10px', textAlign: 'center' }}>
                          {formatBytes(torrent.Torrent?.size || 0)}
                        </td>
                        <td style={{ padding: '10px', textAlign: 'center', color: '#10b981' }}>
                          {torrent.Torrent?.seeders || 0}
                        </td>
                        <td style={{ padding: '10px', textAlign: 'center' }}>
                          {parsed.year || '-'}
                        </td>
                        <td style={{ padding: '10px', textAlign: 'center' }}>
                          {displayResolution ? `${displayResolution}p` : 'Unknown'}
                        </td>
                        <td style={{ padding: '10px', textAlign: 'center' }}>
                          {torrent.Torrent?.indexer}
                        </td>
                        <td style={{ padding: '10px', textAlign: 'center' }}>
                          <button
                            onClick={handleDownload}
                            disabled={!torrent.Torrent?.magnetUrl && !torrent.Torrent?.infoHash}
                            style={{
                              padding: '6px 12px',
                              backgroundColor: '#3b82f6',
                              color: 'white',
                              border: 'none',
                              borderRadius: '4px',
                              cursor: (!torrent.Torrent?.magnetUrl && !torrent.Torrent?.infoHash) ? 'not-allowed' : 'pointer',
                              opacity: (!torrent.Torrent?.magnetUrl && !torrent.Torrent?.infoHash) ? 0.5 : 1,
                              fontSize: '12px',
                              fontWeight: '500'
                            }}
                            title="Download to Transmission"
                          >
                            <i className="fas fa-download" style={{ marginRight: '4px' }}></i>
                            Download
                          </button>
                        </td>
                      </tr>
                    )
                  })}
                </tbody>
              </table>
            </div>
          )}
        </div>
      )}
    </>
  )
}

function TorrentRow({ row, isSelected, onToggleSelection, disableInteractions }: TorrentRowProps) {
  const { showNotification } = useNotifications()
  const navigate = useNavigate()
  const [expanded, setExpanded] = useState(false)
  const [showEpisodes, setShowEpisodes] = useState(false)
  const [torrents, setTorrents] = useState<TorrentDetail[]>([])
  const [episodes, setEpisodes] = useState<any[]>([])
  const [loadingTorrents, setLoadingTorrents] = useState(false)
  const [loadingEpisodes, setLoadingEpisodes] = useState(false)
  const [expandedEpisode, setExpandedEpisode] = useState<any>(null)

  const handleEpisodeToggle = (episode: any) => {
    if (expandedEpisode && expandedEpisode.cache_key === episode.cache_key) {
      setExpandedEpisode(null)
    } else {
      setExpandedEpisode(episode)
    }
  }

  const handleExpand = async () => {
    if (expanded) {
      setExpanded(false)
      setShowEpisodes(false)
      setTorrents([])
      setEpisodes([])
      return
    }

    // For series groups, fetch individual episodes first
    if (row.isSeriesGroup && row.imdb_id) {
      setLoadingEpisodes(true)
      try {
        // Fetch individual episodes for this series
        const response = await api.get(`/api/cache/debug/series?imdb_id=${row.imdb_id}`)
        const data = response.data?.data || response.data
        const episodeEntries = data.entries || []
        
        // Transform to the format expected by EpisodeRow
        const formattedEpisodes = episodeEntries.map((ep: any) => {
          // Parse season and episode from cache key (format: series_imdbid_season_episode)
          const parts = ep.cache_key.split('_')
          const season = parts.length >= 4 ? parseInt(parts[2] || '0') : 0
          const episode = parts.length >= 4 ? parseInt(parts[3] || '0') : 0

          return {
            cache_key: ep.cache_key,
            title: ep.title,
            torrent_count: Math.floor(ep.torrents_size / 1000000000), // Approximate count (assuming ~1GB per torrent)
            season: season,
            episode: episode,
            created_at: ep.created_at,
            imdb_id: ep.imdb_id,
            content_type: ep.content_type,
            torrents_size: ep.torrents_size // Keep original size for reference
          }
        })
        
        setEpisodes(formattedEpisodes)
        setShowEpisodes(true)
        setExpanded(true)
      } catch (error) {
        showNotification('error', 'Failed to load episodes')
      } finally {
        setLoadingEpisodes(false)
      }
      return
    }

    // For movies or individual episodes, load torrents
    setLoadingTorrents(true)
    try {
      // Use episode endpoint for series episodes, item endpoint for movies
      const endpoint = row.content_type === 'series' ? '/api/cache/episode' : '/api/cache/item'
      let response = await api.get(`${endpoint}/${encodeURIComponent(row.cache_key || '')}/torrents`)
      let data = response.data?.data || response.data

      // If backend returned mismatched imdb/title, resolve by imdb_id -> content -> cache_key
      if (row.imdb_id && data?.imdb_id && data.imdb_id !== row.imdb_id) {
        try {
          const lookup = await api.get('/api/cache/content', { search: row.imdb_id, type: row.content_type, page: 1, limit: 50 })
          const payload = lookup.data?.data || lookup.data
          const entries = payload?.content || []
          const match = entries.find((e: any) => e?.imdb_id === row.imdb_id && e?.content_type === row.content_type)
          if (match?.cache_key) {
            response = await api.get(`${endpoint}/${encodeURIComponent(match.cache_key)}/torrents`)
            data = response.data?.data || response.data
          }
        } catch {}
      }
      const rawTorrents = data.torrents || []
      
      // Transform raw torrents to TorrentDetail format
      // Handle both formats: direct format and Torrent/TitleInfo format
      const formattedTorrents: TorrentDetail[] = rawTorrents.map((t: any, index: number) => {
        // Extract title from either direct format or Torrent.TitleInfo format
        let torrentTitle = t.Torrent?.title || t.title || 'Unknown'
        
        // Try to get full title from magnet URL (dn parameter) or downloadUrl file parameter
        // The title field might be shortened, but magnet/downloadUrl has the full title with year/quality
        if (t.magnetUrl) {
          try {
            const dnMatch = t.magnetUrl.match(/dn=([^&]+)/)
            if (dnMatch) {
              const decodedTitle = decodeURIComponent(dnMatch[1])
              if (decodedTitle && decodedTitle.length > torrentTitle.length) {
                torrentTitle = decodedTitle
              }
            }
          } catch (e) {
            // If decoding fails, use original title
          }
        }
        
        // Fallback to downloadUrl file parameter
        if (t.downloadUrl && torrentTitle === (t.Torrent?.title || t.title || 'Unknown')) {
          try {
            const fileMatch = t.downloadUrl.match(/file=([^&]+)/)
            if (fileMatch) {
              const decodedFile = decodeURIComponent(fileMatch[1])
              if (decodedFile && decodedFile.length > torrentTitle.length) {
                torrentTitle = decodedFile.replace(/\+/g, ' ')
              }
            }
          } catch (e) {
            // If decoding fails, use original title
          }
        }
        
        const torrentSeeders = t.Torrent?.seeders || t.seeders || 0
        const torrentSize = t.Torrent?.size || t.size || 0
        const torrentIndexer = t.Torrent?.indexer || t.indexer || 'Unknown'
        
        // Extract quality/resolution from TitleInfo if available
        const titleInfo = t.TitleInfo || {}
        const quality = titleInfo.Quality || t.quality || 'Unknown'
        const resolution = titleInfo.Resolution || t.resolution || null
        
        return {
          id: `${row.cache_key}-${index}`,
          title: torrentTitle,
          size: torrentSize,
          seeders: torrentSeeders,
          leechers: t.Torrent?.Peers || t.leechers || 0,
          quality: quality,
          resolution: resolution,
          indexer: torrentIndexer,
          magnetUrl: t.Torrent?.magnetUrl || t.magnetUrl,
          infoHash: t.Torrent?.infoHash || t.infoHash,
          downloadUrl: t.Torrent?.downloadUrl || t.downloadUrl,
          publishedAt: t.publishedAt || new Date().toISOString()
        }
      })
      
      setTorrents(formattedTorrents)
      setExpanded(true)
    } catch (error) {
      showNotification('error', 'Failed to load torrent details')
    } finally {
      setLoadingTorrents(false)
    }
  }

  return (
    <>
      <tr style={{ 
        backgroundColor: isSelected ? '#1e3a8a' : 'transparent',
        borderBottom: '1px solid #374151'
      }}>
        <td style={{ padding: '12px', textAlign: 'center' }}>
          <input
            type="checkbox"
            checked={isSelected}
            onChange={(e) => onToggleSelection(row, e.target.checked)}
            style={{ transform: 'scale(1.2)' }}
          />
        </td>
        <td style={{ padding: '12px' }}>
          <div style={{ display: 'flex', alignItems: 'center', gap: '8px' }}>
            <span style={{ fontSize: '16px' }}>
              {row.content_type === 'series' ? '📺' : '🎬'}
            </span>
            <div style={{ flex: 1 }}>
            <button
                onClick={handleExpand}
                disabled={loadingTorrents || !!disableInteractions}
                style={{
                  background: 'none',
                  border: 'none',
                  padding: 0,
                  cursor: 'pointer',
                  textAlign: 'left',
                  width: '100%',
                  opacity: (loadingTorrents || !!disableInteractions) ? 0.5 : 1
                }}
              >
                <div style={{ 
                  fontSize: '14px', 
                  fontWeight: '500',
                  color: '#3b82f6',
                  marginBottom: '2px',
                  textDecoration: 'underline'
                }}>
                  {loadingTorrents ? 'Loading...' : row.title}
                </div>
            </button>
            {row.imdb_id && (
                <div style={{ 
                  fontSize: '12px', 
                  color: '#9ca3af' 
                }}>
                  IMDB: {row.imdb_id}
              </div>
            )}
          </div>
          </div>
        </td>
        <td style={{ padding: '12px', textAlign: 'center' }}>
          <span style={{ 
            fontSize: '14px', 
            color: '#d1d5db',
            fontWeight: '500'
          }}>
            {row.torrents || 0}
          </span>
        </td>
        <td style={{ padding: '12px', textAlign: 'center' }}>
          <span style={{ 
            fontSize: '12px', 
            color: '#6b7280',
            textTransform: 'uppercase',
            fontWeight: '500'
          }}>
            {row.content_type}
          </span>
        </td>
        <td style={{ padding: '12px', textAlign: 'center' }}>
          {row.imdb_id && (
            <button
              onClick={(e) => {
                e.stopPropagation()
                // Open details modal on current page (database tab)
                const params = new URLSearchParams(window.location.search)
                params.set('title', encodeURIComponent(row.title))
                params.set('imdbId', row.imdb_id)
                params.set('type', row.content_type)
                // Use TMDB ID from row (from cache) or traktItem (from search)
                if (row.tmdb_id) {
                  params.set('tmdbId', row.tmdb_id.toString())
                }
                // Use poster from row (from cache) or traktItem (from search)
                if (row.poster_url) {
                  params.set('poster', row.poster_url)
                }
                navigate(`${window.location.pathname}?${params.toString()}`, { replace: false })
              }}
              className="btn btn-sm btn-primary"
              style={{ 
                fontSize: '11px', 
                padding: '4px 8px',
                whiteSpace: 'nowrap'
              }}
              title="View Details"
            >
              Details
            </button>
          )}
        </td>
      </tr>
      {expanded && (
        <tr>
          <td colSpan={5} style={{ padding: 0 }}>
            <div style={{ 
              padding: '20px', 
              backgroundColor: '#111827', 
              border: '1px solid #374151', 
              borderRadius: '8px',
              margin: '10px'
            }}>
              {showEpisodes ? (
                <>
                  <h4 style={{ 
                    color: '#f9fafb', 
                    marginBottom: '15px', 
                    fontSize: '16px',
                    fontWeight: '600'
                  }}>
                    Episodes ({loadingEpisodes ? 'Loading...' : episodes.length})
                  </h4>
                  {loadingEpisodes ? (
                    <div style={{ color: '#9ca3af', textAlign: 'center', padding: '20px' }}>
                      Loading episodes...
                    </div>
                  ) : (
                    <div style={{ display: 'flex', flexDirection: 'column', gap: '8px' }}>
                      {episodes.map((episode) => (
                        <EpisodeRow 
                          key={episode.cache_key} 
                          episode={episode}
                          isExpanded={expandedEpisode && expandedEpisode.cache_key === episode.cache_key}
                          onToggle={handleEpisodeToggle}
                        />
                      ))}
                    </div>
                  )}
                </>
              ) : (
                <>
                  <h4 style={{ 
                    color: '#f9fafb', 
                    marginBottom: '15px', 
                    fontSize: '16px',
                    fontWeight: '600'
                  }}>
                    Torrent Details
                  </h4>
                  {torrents.length === 0 ? (
                    <p style={{ color: '#9ca3af', textAlign: 'center', padding: '20px' }}>
                      No torrents available
                    </p>
                  ) : (
                    <div style={{ 
                      maxHeight: '500px', 
                      overflowY: 'auto',
                      border: '1px solid #374151',
                      borderRadius: '6px'
                    }}>
                      <table style={{ 
                        width: '100%', 
                        borderCollapse: 'collapse',
                        color: '#f9fafb',
                        fontSize: '12px'
                      }}>
                        <thead>
                          <tr style={{ backgroundColor: '#111827' }}>
                            <th style={{ padding: '10px', textAlign: 'left', borderBottom: '1px solid #374151' }}>Title</th>
                            <th style={{ padding: '10px', textAlign: 'center', borderBottom: '1px solid #374151' }}>Size</th>
                            <th style={{ padding: '10px', textAlign: 'center', borderBottom: '1px solid #374151' }}>Seeds</th>
                            <th style={{ padding: '10px', textAlign: 'center', borderBottom: '1px solid #374151' }}>Year</th>
                            <th style={{ padding: '10px', textAlign: 'center', borderBottom: '1px solid #374151' }}>Resolution</th>
                            <th style={{ padding: '10px', textAlign: 'center', borderBottom: '1px solid #374151' }}>Indexer</th>
                            <th style={{ padding: '10px', textAlign: 'center', borderBottom: '1px solid #374151' }}>Actions</th>
                          </tr>
                        </thead>
                        <tbody>
                          {torrents.map((torrent) => {
                            // Get full title from torrent
                            let fullTitle = torrent.title || 'Unknown'
                            
                            // Try to get full title from magnet URL (dn parameter) or downloadUrl file parameter
                            if (torrent.magnetUrl) {
                              try {
                                const dnMatch = torrent.magnetUrl.match(/dn=([^&]+)/)
                                if (dnMatch) {
                                  const decodedTitle = decodeURIComponent(dnMatch[1])
                                  if (decodedTitle && decodedTitle.length > fullTitle.length) {
                                    fullTitle = decodedTitle
                                  }
                                }
                              } catch (e) {
                                // If decoding fails, use original title
                              }
                            }
                            
                            // Fallback to downloadUrl file parameter
                            if (torrent.downloadUrl && fullTitle === (torrent.title || 'Unknown')) {
                              try {
                                const fileMatch = torrent.downloadUrl.match(/file=([^&]+)/)
                                if (fileMatch) {
                                  const decodedFile = decodeURIComponent(fileMatch[1])
                                  if (decodedFile && decodedFile.length > fullTitle.length) {
                                    fullTitle = decodedFile.replace(/\+/g, ' ')
                                  }
                                }
                              } catch (e) {
                                // If decoding fails, use original title
                              }
                            }
                            
                            const parsed = parseTorrentTitle(fullTitle)
                            
                            // Use backend-provided quality/resolution if available, otherwise use parsed values
                            const titleInfo = torrent.TitleInfo || {}
                            const backendQuality = titleInfo.Quality || torrent.quality
                            const backendResolution = titleInfo.Resolution || torrent.resolution
                            
                            // Check if backend quality is actually a resolution (e.g., "1080p", "2160p")
                            const isBackendQualityResolution = backendQuality && /^\d+p$|^4k$/i.test(backendQuality)
                            
                            // Use backend resolution if available, otherwise check if quality is actually resolution
                            let displayResolution = backendResolution || parsed.resolution
                            if (!displayResolution && isBackendQualityResolution) {
                              // Extract resolution from backend quality (e.g., "1080p" -> 1080)
                              const resMatch = backendQuality.match(/(\d+)p/i)
                              if (resMatch) {
                                displayResolution = parseInt(resMatch[1], 10)
                              } else if (/4k/i.test(backendQuality)) {
                                displayResolution = 2160
                              }
                            }
                            
                            // Use backend quality only if it's not a resolution pattern, otherwise use parsed quality
                            const displayQuality = (backendQuality && !isBackendQualityResolution && backendQuality !== 'Unknown')
                              ? backendQuality
                              : parsed.quality
                            
                            const handleTorrentDownload = async () => {
                              try {
                                const cacheKey = row.cache_key || ''
                                if (!cacheKey) {
                                  showNotification('error', 'Cache key not available')
                                  return
                                }
                                
                                const magnet = torrent.magnetUrl || ''
                                const infoHash = torrent.infoHash || ''
                                const name = fullTitle
                                
                                if (!magnet && !infoHash) {
                                  showNotification('error', 'No magnet link or InfoHash available')
                                  return
                                }
                                
                                // Send in POST body to avoid 431 errors with long magnet URLs
                                await api.post(`/api/cache/item/${encodeURIComponent(cacheKey)}/send`, {
                                  magnet: magnet || undefined,
                                  infoHash: infoHash || undefined,
                                  name: name || undefined
                                })
                                showNotification('success', `Download started: ${parsed.parsedTitle}`)
                              } catch (error: any) {
                                console.error('Download failed:', error)
                                showNotification('error', `Failed to start download: ${error.response?.data?.error || error.message}`)
                              }
                            }
                            
                            return (
                              <tr key={torrent.id} style={{ borderBottom: '1px solid #374151' }}>
                                <td style={{ 
                                  padding: '10px', 
                                  maxWidth: '400px',
                                  overflow: 'hidden',
                                  textOverflow: 'ellipsis',
                                  whiteSpace: 'nowrap'
                                }}>
                                  {parsed.parsedTitle}
                                </td>
                                <td style={{ padding: '10px', textAlign: 'center' }}>
                                  {formatBytes(torrent.size || 0)}
                                </td>
                                <td style={{ padding: '10px', textAlign: 'center', color: '#10b981' }}>
                                  {torrent.seeders || 0}
                                </td>
                                <td style={{ padding: '10px', textAlign: 'center' }}>
                                  {parsed.year || '-'}
                                </td>
                                <td style={{ padding: '10px', textAlign: 'center' }}>
                                  {displayResolution ? `${displayResolution}p` : 'Unknown'}
                                </td>
                                <td style={{ padding: '10px', textAlign: 'center' }}>
                                  {torrent.indexer}
                                </td>
                                <td style={{ padding: '10px', textAlign: 'center' }}>
                                  <button
                                    onClick={handleTorrentDownload}
                                    disabled={!torrent.magnetUrl && !torrent.infoHash}
                                    style={{
                                      padding: '6px 12px',
                                      backgroundColor: '#3b82f6',
                                      color: 'white',
                                      border: 'none',
                                      borderRadius: '4px',
                                      cursor: (!torrent.magnetUrl && !torrent.infoHash) ? 'not-allowed' : 'pointer',
                                      opacity: (!torrent.magnetUrl && !torrent.infoHash) ? 0.5 : 1,
                                      fontSize: '12px',
                                      fontWeight: '500'
                                    }}
                                    title="Download to Transmission"
                                  >
                                    <i className="fas fa-download" style={{ marginRight: '4px' }}></i>
                                    Download
                                  </button>
                                </td>
                              </tr>
                            )
                          })}
                        </tbody>
                      </table>
                    </div>
                  )}
                </>
              )}
            </div>
          </td>
        </tr>
      )}
    </>
  )
}

export default function DataTable({
  rows,
  loading,
  selected,
  onSelectAll,
  onToggleSelection,
  onSort,
  disableInteractions
}: DataTableProps) {
  const selectedCount = Object.keys(selected).length
  const allSelected = rows.length > 0 && selectedCount === rows.length
  const someSelected = selectedCount > 0 && selectedCount < rows.length

  if (loading) {
    return (
      <div style={{ 
        padding: '20px',
        backgroundColor: '#1f2937',
        borderRadius: '8px',
        border: '1px solid #374151'
      }}>
        <LoadingSkeleton type="table" count={10} />
      </div>
    )
  }

  return (
    <div className="data-table-container" style={{ 
      backgroundColor: '#1f2937',
      borderRadius: '8px',
      border: '1px solid #374151',
      overflow: 'hidden'
    }}>
      <table style={{ 
        width: '100%', 
        borderCollapse: 'collapse',
        color: '#f9fafb'
      }}>
        <thead>
          <tr style={{ 
            backgroundColor: '#111827',
            borderBottom: '2px solid #374151'
          }}>
            <th style={{ 
              padding: '16px 12px', 
              textAlign: 'center',
              width: '50px'
            }}>
              <input
                type="checkbox"
                checked={allSelected}
                ref={input => {
                  if (input) input.indeterminate = someSelected
                }}
                onChange={(e) => onSelectAll(e.target.checked)}
                style={{ transform: 'scale(1.2)' }}
              />
            </th>
            <th style={{ 
              padding: '16px 12px', 
              textAlign: 'left',
              fontSize: '14px',
              fontWeight: '600',
              color: '#f9fafb'
            }}>
              <button 
                onClick={() => onSort('title')}
                style={{
                  background: 'none',
                  border: 'none',
                  color: '#f9fafb',
                  cursor: 'pointer',
                  fontSize: '14px',
                  fontWeight: '600'
                }}
              >
                Title & IMDB
              </button>
            </th>
            <th style={{ 
              padding: '16px 12px', 
              textAlign: 'center',
              fontSize: '14px',
              fontWeight: '600',
              color: '#f9fafb',
              width: '100px'
            }}>
              Torrents
            </th>
            <th style={{ 
              padding: '16px 12px', 
              textAlign: 'center',
              fontSize: '14px',
              fontWeight: '600',
              color: '#f9fafb',
              width: '100px'
            }}>
              <button 
                onClick={() => onSort('type')}
                style={{
                  background: 'none',
                  border: 'none',
                  color: '#f9fafb',
                  cursor: 'pointer',
                  fontSize: '14px',
                  fontWeight: '600'
                }}
              >
                Type
              </button>
            </th>
            <th style={{ 
              padding: '16px 12px', 
              textAlign: 'center',
              fontSize: '14px',
              fontWeight: '600',
              color: '#f9fafb',
              width: '150px'
            }}>
              Actions
            </th>
          </tr>
        </thead>
        <tbody>
              {rows.map((row) => (
                <TorrentRow
                  key={row.key}
                  row={row}
                  isSelected={!!selected[row.key]}
                  onToggleSelection={onToggleSelection}
                  disableInteractions={disableInteractions}
                />
              ))}
        </tbody>
      </table>
      
      {rows.length === 0 && (
        <div style={{ 
          padding: '40px', 
          textAlign: 'center',
          color: '#9ca3af'
        }}>
          <div style={{ fontSize: '16px' }}>No items found</div>
        </div>
      )}
    </div>
  )
}