import { useState } from 'react'
import { CombinedRow, SelectedItem, TorrentDetail } from '../types'
import api from '../services/api'
import { useNotifications } from './NotificationProvider'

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

  // Helper function to format bytes
  const formatBytes = (bytes: number): string => {
    if (bytes === 0) return '0 Bytes'
    const k = 1024
    const sizes = ['Bytes', 'KB', 'MB', 'GB', 'TB']
    const i = Math.floor(Math.log(bytes) / Math.log(k))
    return parseFloat((bytes / Math.pow(k, i)).toFixed(2)) + ' ' + sizes[i]
  }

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
      const formattedTorrents: any[] = rawTorrents.map((t: any) => ({
        Torrent: {
          title: t.title || 'Unknown',
          size: t.size || 0,
          seeders: t.seeders || 0,
          Peers: t.leechers || 0,
          indexer: t.indexer || 'Unknown',
          magnetUrl: t.magnetUrl,
          infoHash: t.infoHash,
          downloadUrl: t.downloadUrl
        },
        TitleInfo: {
          Quality: t.quality || 'Unknown',
          Resolution: t.resolution,
          Codec: 'Unknown',
          Audio: 'Unknown'
        }
      }))
      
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
                    <th style={{ padding: '8px', textAlign: 'left', borderBottom: '1px solid #374151' }}>Title</th>
                    <th style={{ padding: '8px', textAlign: 'center', borderBottom: '1px solid #374151' }}>Size</th>
                    <th style={{ padding: '8px', textAlign: 'center', borderBottom: '1px solid #374151' }}>Seeds</th>
                    <th style={{ padding: '8px', textAlign: 'center', borderBottom: '1px solid #374151' }}>Quality</th>
                    <th style={{ padding: '8px', textAlign: 'center', borderBottom: '1px solid #374151' }}>Indexer</th>
                  </tr>
                </thead>
                <tbody>
                  {torrents.map((torrent: any, index: number) => (
                    <tr key={index} style={{ borderBottom: '1px solid #374151' }}>
                      <td style={{ 
                        padding: '8px', 
                        maxWidth: '200px',
                        overflow: 'hidden',
                        textOverflow: 'ellipsis',
                        whiteSpace: 'nowrap'
                      }}>
                        {torrent.Torrent?.title || 'Unknown'}
                      </td>
                      <td style={{ padding: '8px', textAlign: 'center' }}>
                        {torrent.Torrent?.size ? formatBytes(torrent.Torrent.size) : 'N/A'}
                      </td>
                      <td style={{ padding: '8px', textAlign: 'center', color: '#10b981' }}>
                        {torrent.Torrent?.seeders || 0}
                      </td>
                      <td style={{ padding: '8px', textAlign: 'center' }}>
                        {torrent.TitleInfo?.Resolution ? 
                          torrent.TitleInfo.Resolution + 'p' : 
                          torrent.TitleInfo?.Quality || 'Unknown'}
                      </td>
                      <td style={{ padding: '8px', textAlign: 'center' }}>
                        {torrent.Torrent?.indexer || 'Unknown'}
                      </td>
                    </tr>
                  ))}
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
      const formattedTorrents: TorrentDetail[] = rawTorrents.map((t: any, index: number) => ({
        id: `${row.cache_key}-${index}`,
        title: t.title || 'Unknown',
        size: t.size || 0,
        seeders: t.seeders || 0,
        leechers: t.leechers || 0,
        quality: t.quality || 'Unknown',
        resolution: t.resolution,
        indexer: t.indexer || 'Unknown',
        magnetUrl: t.magnetUrl,
        infoHash: t.infoHash,
        downloadUrl: t.downloadUrl,
        publishedAt: t.publishedAt || new Date().toISOString()
      }))
      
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
      </tr>
      {expanded && (
        <tr>
          <td colSpan={4} style={{ padding: 0 }}>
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
                    <div style={{ display: 'flex', flexDirection: 'column', gap: '8px' }}>
                      {torrents.map((torrent) => (
                        <div key={torrent.id} style={{
                          display: 'flex',
                          alignItems: 'center',
                          justifyContent: 'space-between',
                          padding: '12px 16px',
                          backgroundColor: '#1f2937',
                          border: '1px solid #374151',
                          borderRadius: '6px',
                          color: '#f9fafb'
                        }}>
                          <div style={{ display: 'flex', alignItems: 'center', gap: '12px', flex: 1 }}>
                            <div style={{ 
                              fontSize: '14px', 
                              fontWeight: '500',
                              minWidth: '200px',
                              overflow: 'hidden',
                              textOverflow: 'ellipsis',
                              whiteSpace: 'nowrap'
                            }}>
                              {torrent.title}
                            </div>
                            <span style={{
                              backgroundColor: '#3b82f6',
                              color: 'white',
                              padding: '2px 8px',
                              borderRadius: '12px',
                              fontSize: '12px',
                              fontWeight: '500'
                            }}>
                              {torrent.quality}
                            </span>
                            <span style={{
                              backgroundColor: '#6b7280',
                              color: 'white',
                              padding: '2px 8px',
                              borderRadius: '12px',
                              fontSize: '12px',
                              fontWeight: '500'
                            }}>
                              {torrent.indexer}
                            </span>
                            <span style={{ 
                              color: '#10b981', 
                              fontSize: '14px',
                              fontWeight: '500'
                            }}>
                              {torrent.seeders} seeders
                            </span>
                            <span style={{ 
                              color: '#d1d5db', 
                              fontSize: '14px',
                              fontWeight: '500'
                            }}>
                              {(torrent.size / 1024 / 1024 / 1024).toFixed(2)} GB
                            </span>
                          </div>
                        </div>
                      ))}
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
        padding: '40px', 
        textAlign: 'center',
        backgroundColor: '#1f2937',
        borderRadius: '8px',
        border: '1px solid #374151'
      }}>
        <div style={{ color: '#9ca3af', fontSize: '16px' }}>Loading...</div>
      </div>
    )
  }

  return (
    <div style={{ 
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