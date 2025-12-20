import React, { useState } from 'react'
import { useNavigate } from 'react-router-dom'
import { useQueryClient } from '@tanstack/react-query'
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
  onSort: (column: 'title' | 'type' | 'torrents' | 'date') => void
  disableInteractions?: boolean
  sortKey?: 'title' | 'type' | 'torrents' | 'date'
  sortDir?: 'asc' | 'desc'
  onDelete?: (cacheKey: string) => Promise<void>
  onRenew?: (row: CombinedRow) => Promise<void>
}

interface TorrentRowProps {
  row: CombinedRow
  isSelected: boolean
  onToggleSelection: (row: CombinedRow, checked: boolean) => void
  disableInteractions?: boolean
  onDelete?: (cacheKey: string) => Promise<void>
  onRenew?: (row: CombinedRow) => Promise<void>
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
      
      
      // Transform raw torrents to match TraktSearchTab format
      // Handle both formats: direct format and Torrent/TitleInfo format
      const formattedTorrents: any[] = rawTorrents.map((t: any) => {
        const torrentTitle = t.Torrent?.title || t.title || ''
        const torrentSeeders = t.Torrent?.seeders || t.seeders || 0
        const torrentSize = t.Torrent?.size || t.size || 0
        const torrentIndexer = t.Torrent?.indexer || t.indexer || ''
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
            Quality: titleInfo.Quality || t.quality || '',
            Resolution: titleInfo.Resolution || t.resolution,
            Codec: titleInfo.Codec || '',
            Audio: titleInfo.Audio || ''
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
                    <th style={{ padding: '10px', textAlign: 'left', borderBottom: '1px solid #374151' }}>
                      Title {episode.season && episode.episode ? `(S${episode.season}E${episode.episode})` : ''}
                    </th>
                    <th style={{ padding: '10px', textAlign: 'center', borderBottom: '1px solid #374151' }}>Size</th>
                    <th style={{ padding: '10px', textAlign: 'center', borderBottom: '1px solid #374151' }}>Seeds</th>
                    <th style={{ padding: '10px', textAlign: 'center', borderBottom: '1px solid #374151' }}>Resolution</th>
                    <th style={{ padding: '10px', textAlign: 'center', borderBottom: '1px solid #374151' }}>Indexer</th>
                    <th style={{ padding: '10px', textAlign: 'center', borderBottom: '1px solid #374151' }}>Actions</th>
                  </tr>
                </thead>
                <tbody>
                  {torrents.map((torrent: any, index: number) => {
                    let fullTitle = torrent.Torrent?.title || ''
                    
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
                    if (torrent.Torrent?.downloadUrl && fullTitle === (torrent.Torrent?.title || '')) {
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
                    
                    // Clean up common torrent naming patterns for display
                    fullTitle = fullTitle
                      .replace(/\+/g, ' ')  // Replace + with spaces
                      .replace(/\./g, ' ')  // Replace dots with spaces
                      .replace(/\s+/g, ' ') // Replace multiple spaces with single space
                      .trim()               // Trim whitespace

                    // Use full title for display
                    let displayTitle = fullTitle
                    let displayResolution = null

                    // Use backend-provided info if available
                    const titleInfo = torrent.TitleInfo || {}
                    const backendQuality = titleInfo.Quality
                    const backendResolution = titleInfo.Resolution
                    
                    // Check if backend quality is actually a resolution (e.g., "1080p", "2160p")
                    const isBackendQualityResolution = backendQuality && /^\d+p$|^4k$/i.test(backendQuality)
                    
                    // Use backend resolution if available, otherwise check if quality is actually resolution
                    displayResolution = backendResolution
                    if (!displayResolution && isBackendQualityResolution) {
                      // Extract resolution from backend quality (e.g., "1080p" -> 1080)
                      const resMatch = backendQuality.match(/(\d+)p/i)
                      if (resMatch) {
                        displayResolution = parseInt(resMatch[1], 10)
                      } else if (/4k/i.test(backendQuality)) {
                        displayResolution = 2160
                      }
                    }
                    
                    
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
                        showNotification('success', `Download started: ${displayTitle}`)
                      } catch (error: any) {
                        showNotification('error', `Failed to start download: ${error.response?.data?.error || error.message}`)
                      }
                    }

                    const handleDelete = async () => {
                      if (!confirm(`Are you sure you want to delete this torrent?\n\n${displayTitle}`)) {
                        return
                      }

                      try {
                        const cacheKey = episode.cache_key || ''
                        if (!cacheKey) {
                          showNotification('error', 'Cache key not available')
                          return
                        }

                        const infoHash = torrent.Torrent?.infoHash || ''
                        const magnet = torrent.Torrent?.magnetUrl || ''

                        if (!infoHash && !magnet) {
                          showNotification('error', 'No InfoHash or magnet URL available for deletion')
                          return
                        }

                        // Delete the torrent - only send infoHash if available (magnetUrl is too long for query string)
                        const params = new URLSearchParams()
                        if (infoHash) {
                          params.append('infoHash', infoHash)
                        } else if (magnet) {
                          // Only use magnetUrl if infoHash is not available
                          params.append('magnetUrl', magnet)
                        }

                        await api.delete(`/api/cache/item/${encodeURIComponent(cacheKey)}/torrent?${params.toString()}`)

                        showNotification('success', `Torrent deleted: ${displayTitle}`)
                      } catch (error: any) {
                        showNotification('error', `Failed to delete torrent: ${error.response?.data?.error || error.message}`)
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
                          {displayTitle}
                        </td>
                        <td style={{ padding: '10px', textAlign: 'center' }}>
                          {formatBytes(torrent.Torrent?.size || 0)}
                        </td>
                        <td style={{ padding: '10px', textAlign: 'center', color: '#10b981' }}>
                          {torrent.Torrent?.seeders || 0}
                        </td>
                        <td style={{ padding: '10px', textAlign: 'center' }}>
                          {displayResolution ? `${displayResolution}p` : ''}
                        </td>
                        <td style={{ padding: '10px', textAlign: 'center' }}>
                          {torrent.Torrent?.indexer}
                        </td>
                        <td style={{ padding: '10px', textAlign: 'center' }}>
                          <div style={{ display: 'flex', gap: '6px', justifyContent: 'center' }}>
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
                            <button
                              onClick={handleDelete}
                              style={{
                                padding: '6px 12px',
                                backgroundColor: '#dc2626',
                                color: 'white',
                                border: 'none',
                                borderRadius: '4px',
                                cursor: 'pointer',
                                fontSize: '12px',
                                fontWeight: '500'
                              }}
                              title="Delete torrent from cache"
                            >
                              <i className="fas fa-trash" style={{ marginRight: '4px' }}></i>
                              Delete
                            </button>
                          </div>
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

function TorrentRow({ row, isSelected, onToggleSelection, disableInteractions, onDelete, onRenew }: TorrentRowProps) {
  const { showNotification } = useNotifications()
  const navigate = useNavigate()
  const queryClient = useQueryClient()
  const [expanded, setExpanded] = useState(false)
  const [showEpisodes, setShowEpisodes] = useState(false)
  const [torrents, setTorrents] = useState<TorrentDetail[]>([])
  const [episodes, setEpisodes] = useState<any[]>([])
  const [loadingTorrents, setLoadingTorrents] = useState(false)
  const [expandedEpisode, setExpandedEpisode] = useState<any>(null)
  const [seasonFilter, setSeasonFilter] = useState<string>('')

  const handleEpisodeToggle = (episode: any) => {
    if (expandedEpisode && expandedEpisode.cache_key === episode.cache_key) {
      setExpandedEpisode(null)
    } else {
      setExpandedEpisode(episode)
    }
  }

  // Filter torrents by season
  const filteredTorrents = React.useMemo(() => {
    if (!seasonFilter) {
      // If no season is selected, show all torrents (fallback)
      return torrents
    }
    const seasonNum = parseInt(seasonFilter, 10)
    return torrents.filter(torrent => torrent.season === seasonNum)
  }, [torrents, seasonFilter])

  // Get available seasons for filter dropdown
  const availableSeasons = React.useMemo(() => {
    const seasons = new Set<number>()
    torrents.forEach(torrent => {
      if (torrent.season) {
        seasons.add(torrent.season)
      }
    })
    return Array.from(seasons).sort((a, b) => a - b)
  }, [torrents])

  // Auto-select first season when torrents are loaded
  React.useEffect(() => {
    if (availableSeasons.length > 0 && (!seasonFilter || seasonFilter === 'all')) {
      setSeasonFilter(availableSeasons[0].toString())
    }
  }, [availableSeasons, seasonFilter])

  const handleExpand = async () => {
    if (expanded) {
      setExpanded(false)
      setShowEpisodes(false)
      setTorrents([])
      setEpisodes([])
      return
    }

    // For series groups, fetch all torrents directly
    if (row.isSeriesGroup && row.imdb_id) {
      setLoadingTorrents(true)
      try {
        // Fetch individual episodes for this series
        const response = await api.get(`/api/cache/debug/series?imdb_id=${row.imdb_id}`)
        const data = response.data?.data || response.data
        const episodeEntries = data.entries || []
        
        if (episodeEntries.length === 0) {
          setTorrents([])
          setExpanded(true)
          return
        }

        // Fetch torrents for all episodes concurrently
        const torrentPromises = episodeEntries.map(async (ep: any) => {
          try {
            // Try episode-specific endpoint first
            let torrentResponse
            try {
              torrentResponse = await api.get(`/api/cache/episode/${encodeURIComponent(ep.cache_key || '')}/torrents`)
            } catch (error: any) {
              // If episode-specific endpoint fails, try the general item endpoint
              if (error.response?.status === 404) {
                torrentResponse = await api.get(`/api/cache/item/${encodeURIComponent(ep.cache_key || '')}/torrents`)
              } else {
                throw error
              }
            }

            const torrentData = torrentResponse.data?.data || torrentResponse.data
            const rawTorrents = torrentData.torrents || []

            // Transform raw torrents to TorrentDetail format with episode info
            const formattedTorrents: TorrentDetail[] = rawTorrents.map((t: any, index: number) => {
              // Extract episode info from cache key (format: series_imdbid_season_episode)
          const parts = ep.cache_key.split('_')
          const season = parts.length >= 4 ? parseInt(parts[2] || '0') : 0
          const episode = parts.length >= 4 ? parseInt(parts[3] || '0') : 0

              // Extract title from either direct format or Torrent.TitleInfo format
              let torrentTitle = t.Torrent?.title || t.title || ''

              // Try to get full title from magnet URL (dn parameter) or downloadUrl file parameter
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
              if (t.downloadUrl && torrentTitle === (t.Torrent?.title || t.title || '')) {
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

              // Clean up common torrent naming patterns for display
              torrentTitle = torrentTitle
                .replace(/\+/g, ' ')
                .replace(/\./g, ' ')
                .replace(/\s+/g, ' ')
                .trim()

              const torrentSeeders = t.Torrent?.seeders || t.seeders || 0
              const torrentSize = t.Torrent?.size || t.size || 0
              const torrentIndexer = t.Torrent?.indexer || t.indexer || ''

          return {
                id: `${ep.cache_key}-${index}`,
                title: torrentTitle,
                size: torrentSize,
                seeders: torrentSeeders,
                leechers: t.Torrent?.Peers || t.leechers || 0,
                quality: '', // Will be parsed below
                resolution: null, // Will be parsed below
                indexer: torrentIndexer,
                magnetUrl: t.Torrent?.magnetUrl || t.magnetUrl,
                infoHash: t.Torrent?.infoHash || t.infoHash,
                downloadUrl: t.Torrent?.downloadUrl || t.downloadUrl,
                publishedAt: t.publishedAt || new Date().toISOString(),
            season: season,
            episode: episode,
                cacheKey: ep.cache_key // Store the episode cache key directly
              }
            })

            return formattedTorrents
          } catch (error) {
            console.warn(`Failed to load torrents for episode ${ep.cache_key}:`, error)
            return []
          }
        })

        // Wait for all torrent fetches to complete
        const allTorrentsArrays = await Promise.all(torrentPromises)
        const allTorrents = allTorrentsArrays.flat()

        // Parse quality/resolution for each torrent
        const processedTorrents = allTorrents.map((torrent) => {
          const parsed = parseTorrentTitle(torrent.title)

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
          const displayQuality = (backendQuality && !isBackendQualityResolution && backendQuality !== '')
            ? backendQuality
            : parsed.quality

          return {
            ...torrent,
            quality: displayQuality,
            resolution: displayResolution
          }
        })
        
        // Sort torrents by season, then episode for better organization
        processedTorrents.sort((a, b) => {
          if (a.season !== b.season) {
            return (a.season || 0) - (b.season || 0)
          }
          return (a.episode || 0) - (b.episode || 0)
        })

        setTorrents(processedTorrents)
        setExpanded(true)
      } catch (error) {
        showNotification('error', 'Failed to load series torrents')
      } finally {
        setLoadingTorrents(false)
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
        let torrentTitle = t.Torrent?.title || t.title || ''
        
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
        if (t.downloadUrl && torrentTitle === (t.Torrent?.title || t.title || '')) {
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
        const torrentIndexer = t.Torrent?.indexer || t.indexer || ''
        
        // Extract quality/resolution from TitleInfo if available
        const titleInfo = t.TitleInfo || {}
        const quality = titleInfo.Quality || t.quality || ''
        const resolution = titleInfo.Resolution || t.resolution || null

        // Parse year from torrent title
        const parsedTitle = parseTorrentTitle(t.title || '')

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
          publishedAt: t.publishedAt || new Date().toISOString(),
          cacheKey: row.cache_key,
          year: parsedTitle.year || undefined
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
          {row.created_at ? (
            <div style={{ display: 'flex', flexDirection: 'column', gap: '2px' }}>
              <span style={{ 
                fontSize: '12px', 
                color: '#9ca3af',
                fontWeight: '500'
              }}>
                {new Date(row.created_at).toLocaleDateString()}
              </span>
              <span style={{ 
                fontSize: '11px', 
                color: '#6b7280'
              }}>
                {new Date(row.created_at).toLocaleTimeString([], { hour: '2-digit', minute: '2-digit' })}
              </span>
            </div>
          ) : (
            <span style={{ 
              fontSize: '12px', 
              color: '#6b7280'
            }}>
              -
            </span>
          )}
        </td>
        <td style={{ padding: '12px', textAlign: 'center' }}>
          <div style={{ display: 'flex', gap: '4px', justifyContent: 'center', flexWrap: 'wrap' }}>
            {row.imdb_id && (
              <button
                onClick={(e) => {
                  e.stopPropagation()
                  // Navigate to details page with item information (same pattern as search page)
                  const params = new URLSearchParams()
                  params.set('title', encodeURIComponent(row.title))
                  if (row.imdb_id) params.set('imdbId', row.imdb_id)
                  params.set('type', row.content_type)
                  if (row.tmdb_id) params.set('tmdbId', row.tmdb_id.toString())
                  if (row.poster_url) params.set('poster', row.poster_url)
                  // Use search params instead of navigation to show modal
                  const currentParams = new URLSearchParams(window.location.search)
                  params.forEach((value, key) => {
                    currentParams.set(key, value)
                  })
                  navigate(`${window.location.pathname}?${currentParams.toString()}`, { replace: false })
                }}
                className="btn btn-sm btn-primary"
                style={{ 
                  fontSize: '13px', 
                  padding: '6px 12px',
                  whiteSpace: 'nowrap'
                }}
                title="View Details"
              >
                Details
              </button>
            )}
            {onDelete && row.key && (
              <button
                onClick={async (e) => {
                  e.stopPropagation()
                  if (window.confirm(`Delete cache entry "${row.title}"?`)) {
                    try {
                      await onDelete(row.key)
                      showNotification('success', `Deleted ${row.title}`)
                    } catch (error: any) {
                      showNotification('error', `Failed to delete: ${error.message || 'Unknown error'}`)
                    }
                  }
                }}
                className="btn btn-sm btn-danger"
                style={{ 
                  fontSize: '13px', 
                  padding: '6px 12px',
                  whiteSpace: 'nowrap'
                }}
                title="Delete Entry"
                disabled={disableInteractions}
              >
                Delete
              </button>
            )}
            {onRenew && row.imdb_id && (
              <button
                onClick={async (e) => {
                  e.stopPropagation()
                  try {
                    await onRenew(row)
                  } catch (error: any) {
                    // Error already handled in handler
                  }
                }}
                className="btn btn-sm btn-info"
                style={{ 
                  fontSize: '13px', 
                  padding: '6px 12px',
                  whiteSpace: 'nowrap'
                }}
                title="Renew torrents: Query indexers for new torrents, merge with existing, re-filter/re-sort, keep best"
                disabled={disableInteractions}
              >
                Renew
              </button>
            )}
          </div>
        </td>
      </tr>
      {expanded && (
        <tr>
          <td colSpan={6} style={{ padding: 0 }}>
            <div style={{ 
              padding: '20px', 
              backgroundColor: '#111827', 
              border: '1px solid #374151', 
              borderRadius: '8px',
              margin: '10px'
            }}>
              {/* Season Filter for Series */}
              {row.content_type === 'series' && availableSeasons.length > 1 && (
                <div style={{ marginBottom: '15px', display: 'flex', alignItems: 'center', gap: '10px' }}>
                  <label style={{ color: '#f9fafb', fontSize: '14px', fontWeight: '500' }}>
                    Filter by Season:
                  </label>
                  <select
                    value={seasonFilter}
                    onChange={(e) => setSeasonFilter(e.target.value)}
                    style={{
                      padding: '6px 12px',
                      backgroundColor: '#1f2937',
                      color: '#f9fafb',
                      border: '1px solid #374151',
                      borderRadius: '4px',
                      fontSize: '14px',
                      minWidth: '120px'
                    }}
                  >
                    {availableSeasons.map(season => {
                      const seasonTorrents = torrents.filter(t => t.season === season)
                      return (
                        <option key={season} value={season.toString()}>
                          Season {season} ({seasonTorrents.length})
                        </option>
                      )
                    })}
                  </select>
                </div>
              )}

              {showEpisodes ? (
                <>
                  <h4 style={{ 
                    color: '#f9fafb', 
                    marginBottom: '15px', 
                    fontSize: '16px',
                    fontWeight: '600'
                  }}>
                    Episodes ({episodes.length})
                  </h4>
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
                  {filteredTorrents.length === 0 ? (
                    <p style={{ color: '#9ca3af', textAlign: 'center', padding: '20px' }}>
                      {`No torrents available for Season ${seasonFilter}`}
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
                            {!row.isSeriesGroup && <th style={{ padding: '10px', textAlign: 'center', borderBottom: '1px solid #374151' }}>Year</th>}
                            {row.isSeriesGroup && <th style={{ padding: '10px', textAlign: 'center', borderBottom: '1px solid #374151' }}>S/E</th>}
                            <th style={{ padding: '10px', textAlign: 'center', borderBottom: '1px solid #374151' }}>Quality</th>
                            <th style={{ padding: '10px', textAlign: 'center', borderBottom: '1px solid #374151' }}>Resolution</th>
                            <th style={{ padding: '10px', textAlign: 'center', borderBottom: '1px solid #374151' }}>Indexer</th>
                            <th style={{ padding: '10px', textAlign: 'center', borderBottom: '1px solid #374151' }}>Actions</th>
                          </tr>
                        </thead>
                        <tbody>
                          {filteredTorrents.map((torrent, index) => {
                            // Get previous torrent for season/episode change detection
                            const prevTorrent = index > 0 ? filteredTorrents[index - 1] : null
                            const isNewSeason = prevTorrent && prevTorrent.season !== torrent.season
                            const isNewEpisode = row.isSeriesGroup && (!prevTorrent || prevTorrent.season !== torrent.season || prevTorrent.episode !== torrent.episode)

                            // Subtle color coding based on resolution
                            const getResolutionColor = (resolution?: number) => {
                              if (!resolution) return '#9ca3af'
                              if (resolution >= 2160) return '#d97706' // 4K - darker orange
                              if (resolution >= 1080) return '#059669' // 1080p - darker green
                              if (resolution >= 720) return '#2563eb' // 720p - darker blue
                              return '#9ca3af' // SD - lighter gray
                            }

                            // Subtle color coding based on quality source
                            const getQualityColor = (quality: string) => {
                              if (quality.includes('BluRay') || quality.includes('BD')) return '#7c3aed' // Purple for BluRay
                              if (quality.includes('WEB')) return '#0891b2' // Cyan for WEB
                              if (quality.includes('HDRip') || quality.includes('HD')) return '#d97706' // Orange for HD
                              return '#9ca3af' // Default lighter gray
                            }

                            // Get full title from torrent
                            let fullTitle = torrent.title || ''
                            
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
                            if (torrent.downloadUrl && fullTitle === (torrent.title || '')) {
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
                            
                            // Clean up common torrent naming patterns for display
                            fullTitle = fullTitle
                              .replace(/\+/g, ' ')  // Replace + with spaces
                              .replace(/\./g, ' ')  // Replace dots with spaces
                              .replace(/\s+/g, ' ') // Replace multiple spaces with single space
                              .trim()               // Trim whitespace

                            // Parse quality from torrent title as fallback
                            const parsed = parseTorrentTitle(torrent.title)

                            // Use full title for display, add year for movies if available
                            let displayTitle = fullTitle
                            if (parsed.year && parsed.year > 1900) {
                              displayTitle = `${fullTitle} (${parsed.year})`
                            }
                            let displayResolution = null
                            let displayQuality = ''

                            // Use torrent quality and resolution info
                            const backendQuality = torrent.quality
                            const backendResolution = torrent.resolution
                            
                            // Check if backend quality is actually a resolution (e.g., "1080p", "2160p")
                            const isBackendQualityResolution = backendQuality && /^\d+p$|^4k$/i.test(backendQuality)
                            
                            // Use backend resolution if available, otherwise check if quality is actually resolution
                            displayResolution = backendResolution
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
                            displayQuality = (backendQuality && !isBackendQualityResolution && backendQuality !== '')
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
                                showNotification('success', `Download started: ${displayTitle}`)
                              } catch (error: any) {
                                showNotification('error', `Failed to start download: ${error.response?.data?.error || error.message}`)
                              }
                            }

                            const handleTorrentDelete = async () => {
                              if (!confirm(`Are you sure you want to delete this torrent?\n\n${displayTitle}`)) {
                                return
                              }

                              try {
                                const cacheKey = row.cache_key || ''
                                if (!cacheKey) {
                                  showNotification('error', 'Cache key not available')
                                  return
                                }

                                const infoHash = torrent.infoHash || ''
                                const magnet = torrent.magnetUrl || ''

                                if (!infoHash && !magnet) {
                                  showNotification('error', 'No InfoHash or magnet URL available for deletion')
                                  return
                                }

                                // Delete the torrent - only send infoHash if available (magnetUrl is too long for query string)
                                const params = new URLSearchParams()
                                if (infoHash) {
                                  params.append('infoHash', infoHash)
                                } else if (magnet) {
                                  // Only use magnetUrl if infoHash is not available
                                  params.append('magnetUrl', magnet)
                                }

                                await api.delete(`/api/cache/item/${encodeURIComponent(cacheKey)}/torrent?${params.toString()}`)

                                // Refresh the torrents list
                                queryClient.invalidateQueries({ queryKey: ['cache-content'] })
                                showNotification('success', `Torrent deleted: ${displayTitle}`)
                              } catch (error: any) {
                                showNotification('error', `Failed to delete torrent: ${error.response?.data?.error || error.message}`)
                              }
                            }
                            
                            return (
                              <React.Fragment key={torrent.id}>
                                {isNewSeason && (
                                  <tr style={{
                                    backgroundColor: '#1f2937',
                                    borderLeft: '4px solid #f59e0b',
                                    borderBottom: '1px solid #374151'
                                  }}>
                                    <td colSpan={8} style={{
                                      padding: '8px 16px',
                                      fontSize: '14px',
                                      fontWeight: '600',
                                      color: '#f59e0b',
                                      letterSpacing: '0.5px'
                                    }}>
                                      <span style={{ marginRight: '8px' }}>📺</span>
                                      Season {torrent.season}
                                    </td>
                                  </tr>
                                )}
                                {isNewEpisode && (
                                  <tr style={{
                                    backgroundColor: '#0f172a',
                                    borderLeft: '3px solid #3b82f6',
                                    borderBottom: '1px solid #1e293b'
                                  }}>
                                    <td colSpan={8} style={{
                                      padding: '6px 16px',
                                      fontSize: '12px',
                                      fontWeight: '500',
                                      color: '#93c5fd',
                                      letterSpacing: '0.3px'
                                    }}>
                                      <span style={{ marginRight: '6px' }}>🎞️</span>
                                      Episode {torrent.episode}
                                    </td>
                                  </tr>
                                )}
                                <tr style={{
                                  borderBottom: '1px solid #374151',
                                  backgroundColor: '#0f172a'
                                }}>
                                <td style={{ 
                                  padding: '10px', 
                                  maxWidth: '400px',
                                  overflow: 'hidden',
                                  textOverflow: 'ellipsis',
                                  whiteSpace: 'nowrap'
                                }}>
                                  {displayTitle}
                                </td>
                                <td style={{ padding: '10px', textAlign: 'center' }}>
                                  {formatBytes(torrent.size || 0)}
                                </td>
                                <td style={{ padding: '10px', textAlign: 'center', color: '#10b981' }}>
                                  {torrent.seeders || 0}
                                </td>
                                {!row.isSeriesGroup && <td style={{ padding: '10px', textAlign: 'center', color: '#fbbf24' }}>
                                  {parseTorrentTitle(torrent.title).year || '-'}
                                </td>}
                                {row.isSeriesGroup && <td style={{ padding: '10px', textAlign: 'center' }}>
                                  {torrent.season && torrent.episode ? `S${torrent.season}E${torrent.episode}` : '-'}
                                </td>}
                                <td style={{ padding: '10px', textAlign: 'center', color: getQualityColor(displayQuality) }}>
                                  {displayQuality}
                                </td>
                                <td style={{ padding: '10px', textAlign: 'center', color: getResolutionColor(displayResolution) }}>
                                  {displayResolution ? `${displayResolution}p` : ''}
                                </td>
                                <td style={{ padding: '10px', textAlign: 'center' }}>
                                  {torrent.indexer}
                                </td>
                                <td style={{ padding: '10px', textAlign: 'center' }}>
                                  <div style={{ display: 'flex', gap: '6px', justifyContent: 'center' }}>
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
                                    <button
                                      onClick={handleTorrentDelete}
                                      style={{
                                        padding: '6px 12px',
                                        backgroundColor: '#dc2626',
                                        color: 'white',
                                        border: 'none',
                                        borderRadius: '4px',
                                        cursor: 'pointer',
                                        fontSize: '12px',
                                        fontWeight: '500'
                                      }}
                                      title="Delete torrent from cache"
                                    >
                                      <i className="fas fa-trash" style={{ marginRight: '4px' }}></i>
                                      Delete
                                    </button>
                                  </div>
                                </td>
                              </tr>
                              </React.Fragment>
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
  disableInteractions,
  sortKey,
  sortDir,
  onDelete,
  onRenew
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
                  fontWeight: '600',
                  display: 'flex',
                  alignItems: 'center',
                  gap: '6px'
                }}
              >
                Title & IMDB
                {sortKey === 'title' && (
                  <span style={{ fontSize: '10px', color: '#3b82f6' }}>
                    {sortDir === 'asc' ? '▲' : '▼'}
                  </span>
                )}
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
              <button 
                onClick={() => onSort('torrents')}
                style={{
                  background: 'none',
                  border: 'none',
                  color: '#f9fafb',
                  cursor: 'pointer',
                  fontSize: '14px',
                  fontWeight: '600',
                  display: 'flex',
                  alignItems: 'center',
                  gap: '6px',
                  justifyContent: 'center',
                  width: '100%'
                }}
              >
                Torrents
                {sortKey === 'torrents' && (
                  <span style={{ fontSize: '10px', color: '#3b82f6' }}>
                    {sortDir === 'asc' ? '▲' : '▼'}
                  </span>
                )}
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
              <button 
                onClick={() => onSort('type')}
                style={{
                  background: 'none',
                  border: 'none',
                  color: '#f9fafb',
                  cursor: 'pointer',
                  fontSize: '14px',
                  fontWeight: '600',
                  display: 'flex',
                  alignItems: 'center',
                  gap: '6px',
                  justifyContent: 'center',
                  width: '100%'
                }}
              >
                Type
                {sortKey === 'type' && (
                  <span style={{ fontSize: '10px', color: '#3b82f6' }}>
                    {sortDir === 'asc' ? '▲' : '▼'}
                  </span>
                )}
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
              <button 
                onClick={() => onSort('date')}
                style={{
                  background: 'none',
                  border: 'none',
                  color: '#f9fafb',
                  cursor: 'pointer',
                  fontSize: '14px',
                  fontWeight: '600',
                  display: 'flex',
                  alignItems: 'center',
                  gap: '6px',
                  justifyContent: 'center',
                  width: '100%'
                }}
              >
                Cached
                {sortKey === 'date' && (
                  <span style={{ fontSize: '10px', color: '#3b82f6' }}>
                    {sortDir === 'asc' ? '▲' : '▼'}
                  </span>
                )}
              </button>
            </th>
            <th style={{ 
              padding: '16px 12px', 
              textAlign: 'center',
              fontSize: '14px',
              fontWeight: '600',
              color: '#f9fafb',
              width: '300px'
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
                  onDelete={onDelete}
                  onRenew={onRenew}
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