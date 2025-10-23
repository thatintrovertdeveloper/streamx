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
}

interface TorrentRowProps {
  row: CombinedRow
  isSelected: boolean
  onToggleSelection: (row: CombinedRow, checked: boolean) => void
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
  const [selected, setSelected] = useState<Record<string, boolean>>({})
  const [sortKey, setSortKey] = useState<'title' | 'size' | 'seeders' | 'quality' | 'indexer' | 'infohash'>('seeders')
  const [sortDir, setSortDir] = useState<'asc' | 'desc'>('desc')

  const toggleSelectAllTorrents = (checked: boolean) => {
    const newSelection: Record<string, boolean> = {}
    if (checked) {
      torrents.forEach(torrent => {
        newSelection[torrent.id] = true
      })
    }
    setSelected(newSelection)
  }

  // Helper function to format bytes
  const formatBytes = (bytes: number): string => {
    if (bytes === 0) return '0 Bytes'
    const k = 1024
    const sizes = ['Bytes', 'KB', 'MB', 'GB', 'TB']
    const i = Math.floor(Math.log(bytes) / Math.log(k))
    return parseFloat((bytes / Math.pow(k, i)).toFixed(2)) + ' ' + sizes[i]
  }

  const refreshEpisodeTorrents = async () => {
    if (!isExpanded || !episode.cache_key) return
    
    try {
      setLoadingTorrents(true)
      
      // Add multiple cache-busting parameters
      const timestamp = Date.now()
      const random = Math.random().toString(36).substring(7)
      const params = new URLSearchParams({
        t: timestamp.toString(),
        r: random,
        v: '2'
      })
      
      const headers = {
        'Cache-Control': 'no-cache, no-store, must-revalidate',
        'Pragma': 'no-cache',
        'Expires': '0'
      }
      
      // Try episode-specific endpoint first
      let response
      try {
        response = await api.get(`/api/cache/episode/${encodeURIComponent(episode.cache_key || '')}/torrents?${params.toString()}`, { headers })
      } catch (error: any) {
        // If episode-specific endpoint fails (404), try the general item endpoint
        if (error.response?.status === 404) {
          response = await api.get(`/api/cache/item/${encodeURIComponent(episode.cache_key || '')}/torrents?${params.toString()}`, { headers })
        } else {
          throw error
        }
      }
      
      const data = response.data?.data || response.data
      const rawTorrents = data.torrents || []
      
      // Store the actual torrent count from the API response
      setActualTorrentCount(data.torrent_count || rawTorrents.length)
      
      // Transform raw torrents to match TraktSearchTab format
      const formattedTorrents: any[] = rawTorrents.map((t: any, index: number) => ({
        id: `${episode.cache_key}-${index}`,
        Torrent: {
          title: t.title || 'Unknown',
          size: t.size || 0,
          seeders: t.seeders || 0,
          Peers: t.leechers || 0,
          indexer: t.indexer || 'Unknown',
          magnetUrl: t.magnetUrl,
          infoHash: t.infoHash,
          downloadUrl: t.downloadUrl,
          guid: t.guid || ''
        },
        TitleInfo: {
          Quality: t.quality || 'Unknown',
          Resolution: t.resolution,
          Codec: 'Unknown',
          Audio: 'Unknown'
        }
      }))
      
      setTorrents(formattedTorrents)
      setSelected({})
    } catch (error) {
      console.error('Failed to refresh episode torrents:', error)
      showNotification('error', 'Failed to refresh episode torrent data')
    } finally {
      setLoadingTorrents(false)
    }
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
      const formattedTorrents: any[] = rawTorrents.map((t: any, index: number) => ({
        id: `${episode.cache_key}-${index}`,
        Torrent: {
          title: t.title || 'Unknown',
          size: t.size || 0,
          seeders: t.seeders || 0,
          Peers: t.leechers || 0,
          indexer: t.indexer || 'Unknown',
          magnetUrl: t.magnetUrl,
          infoHash: t.infoHash,
          downloadUrl: t.downloadUrl,
          guid: t.guid || ''
        },
        TitleInfo: {
          Quality: t.quality || 'Unknown',
          Resolution: t.resolution,
          Codec: 'Unknown',
          Audio: 'Unknown'
        }
      }))
      
      setTorrents(formattedTorrents)
      setSelected({})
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
          {/* Bulk actions for torrents */}
          <div style={{ display: 'flex', gap: '10px', marginBottom: '10px' }}>
            <button
              onClick={async () => {
                try {
                  const selectedList = torrents.filter(t => selected[t.id])
                  if (selectedList.length === 0) {
                    showNotification('error', 'Select torrents to fetch infohash for.')
                    return
                  }
                  const body = { 
                    torrents: selectedList.map(t => ({ 
                      guid: (t as any).guid || '', 
                      downloadUrl: t.downloadUrl || '', 
                      magnetUrl: t.magnetUrl || '', 
                      title: t.title 
                    })) 
                  }
                  console.log('FetchInfohash (Episode): Sending request body:', body)
                  const response = await api.post(`/api/cache/item/${encodeURIComponent(episode.cache_key || '')}/infohash/fetch`, body)
                  console.log('FetchInfohash (Episode): Received response:', response.data)
                  
                  // The API returns the actual results immediately
                  const result = response.data?.data || response.data
                  const processed = result?.processed || 0
                  const fetched = result?.fetched || 0
                  console.log('FetchInfohash (Episode): Parsed result - processed:', processed, 'fetched:', fetched)
                  
                  if (fetched > 0) {
                    showNotification('success', `Successfully fetched infohashes for ${fetched} out of ${processed} torrents.`)
                    // Refresh to show the updated infohashes
                    await refreshEpisodeTorrents()
                  } else {
                    showNotification('warning', `No infohashes were fetched. ${processed} torrents were processed but none had fetchable infohashes.`)
                    // Still refresh to show current state
                    await refreshEpisodeTorrents()
                  }
                } catch (e) {
                  console.error('FetchInfohash (Episode): Error occurred:', e)
                  showNotification('error', 'Failed to fetch infohash for selected torrents.')
                }
              }}
              style={{ padding: '6px 12px', backgroundColor: '#059669', color: 'white', border: 'none', borderRadius: '4px', cursor: 'pointer' }}
            >
              Fetch Infohash (Selected)
            </button>
            <button
              onClick={refreshEpisodeTorrents}
              style={{ padding: '6px 12px', backgroundColor: '#6b7280', color: 'white', border: 'none', borderRadius: '4px', cursor: 'pointer' }}
            >
              Refresh Data
            </button>
          </div>

          {torrents.length === 0 ? (
            <p style={{ color: '#9ca3af', textAlign: 'center', padding: '10px' }}>
              No torrents available
            </p>
          ) : (
            <div style={{ 
              maxHeight: '340px', 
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
                    <th style={{ padding: '8px', textAlign: 'center', borderBottom: '1px solid #374151', width: '40px' }}>
                      <input
                        type="checkbox"
                        checked={torrents.length > 0 && torrents.every(t => selected[t.id])}
                        onChange={(e) => toggleSelectAllTorrents(e.target.checked)}
                        style={{ cursor: 'pointer' }}
                      />
                    </th>
                    <th style={{ padding: '8px', textAlign: 'left', borderBottom: '1px solid #374151', cursor: 'pointer' }}
                        onClick={() => { setSortKey(k => (k==='title' ? k : 'title')); setSortDir(d => sortKey==='title' ? (d==='asc'?'desc':'asc') : 'asc') }}>
                      Title
                    </th>
                    <th style={{ padding: '8px', textAlign: 'center', borderBottom: '1px solid #374151', cursor: 'pointer' }}
                        onClick={() => { setSortKey(k => (k==='size' ? k : 'size')); setSortDir(d => sortKey==='size' ? (d==='asc'?'desc':'asc') : 'desc') }}>
                      Size
                    </th>
                    <th style={{ padding: '8px', textAlign: 'center', borderBottom: '1px solid #374151', cursor: 'pointer' }}
                        onClick={() => { setSortKey(k => (k==='seeders' ? k : 'seeders')); setSortDir(d => sortKey==='seeders' ? (d==='asc'?'desc':'asc') : 'desc') }}>
                      Seeds
                    </th>
                    <th style={{ padding: '8px', textAlign: 'center', borderBottom: '1px solid #374151', cursor: 'pointer' }}
                        onClick={() => { setSortKey(k => (k==='quality' ? k : 'quality')); setSortDir(d => sortKey==='quality' ? (d==='asc'?'desc':'asc') : 'asc') }}>
                      Quality
                    </th>
                    <th style={{ padding: '8px', textAlign: 'center', borderBottom: '1px solid #374151', cursor: 'pointer' }}
                        onClick={() => { setSortKey(k => (k==='indexer' ? k : 'indexer')); setSortDir(d => sortKey==='indexer' ? (d==='asc'?'desc':'asc') : 'asc') }}>
                      Indexer
                    </th>
                    <th style={{ padding: '8px', textAlign: 'center', borderBottom: '1px solid #374151', cursor: 'pointer' }}
                        onClick={() => { setSortKey(k => (k==='infohash' ? k : 'infohash')); setSortDir(d => sortKey==='infohash' ? (d==='asc'?'desc':'asc') : 'desc') }}>
                      InfoHash
                    </th>
                  </tr>
                </thead>
                <tbody>
                  {([...torrents].sort((a: any, b: any) => {
                      const dir = sortDir === 'asc' ? 1 : -1
                      const av = (sortKey==='quality'? (a.TitleInfo?.Quality||'') : sortKey==='indexer' ? (a.Torrent?.indexer||'') : sortKey==='infohash' ? (a.Torrent?.infoHash||'') : sortKey==='title' ? (a.Torrent?.title||'') : sortKey==='size' ? (a.Torrent?.size||0) : (a.Torrent?.seeders||0))
                      const bv = (sortKey==='quality'? (b.TitleInfo?.Quality||'') : sortKey==='indexer' ? (b.Torrent?.indexer||'') : sortKey==='infohash' ? (b.Torrent?.infoHash||'') : sortKey==='title' ? (b.Torrent?.title||'') : sortKey==='size' ? (b.Torrent?.size||0) : (b.Torrent?.seeders||0))
                      if (typeof av === 'number' && typeof bv === 'number') return (av-bv)*dir
                      return String(av).localeCompare(String(bv)) * dir
                    })).map((torrent: any, index: number) => (
                    <tr key={torrent.id || index} style={{ borderBottom: '1px solid #374151' }}>
                      <td style={{ padding: '8px', textAlign: 'center' }}>
                        <input type="checkbox" checked={!!selected[torrent.id || `${episode.cache_key}-${index}`]} onChange={(e) => {
                          const tid = torrent.id || `${episode.cache_key}-${index}`
                          setSelected(prev => ({ ...prev, [tid]: e.currentTarget.checked }))
                        }} />
                      </td>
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
                      <td style={{ padding: '8px', textAlign: 'center' }}>
                        {torrent.Torrent?.infoHash ? (
                          <span style={{ color: '#10b981', fontSize: '16px' }}>✓</span>
                        ) : (
                          <span style={{ color: '#ef4444', fontSize: '16px' }}>✗</span>
                        )}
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

function TorrentRow({ row, isSelected, onToggleSelection }: TorrentRowProps) {
  const { showNotification } = useNotifications()
  const [expanded, setExpanded] = useState(false)
  const [showEpisodes, setShowEpisodes] = useState(false)
  const [torrents, setTorrents] = useState<TorrentDetail[]>([])
  const [selectedTorrents, setSelectedTorrents] = useState<Record<string, boolean>>({})
  const [episodes, setEpisodes] = useState<any[]>([])
  const [loadingTorrents, setLoadingTorrents] = useState(false)
  const [loadingEpisodes, setLoadingEpisodes] = useState(false)
  const [expandedEpisode, setExpandedEpisode] = useState<any>(null)
  const [sortKey, setSortKey] = useState<'title' | 'size' | 'seeders' | 'quality' | 'indexer' | 'infohash'>('seeders')
  const [sortDir, setSortDir] = useState<'asc' | 'desc'>('desc')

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
          // Parse season and episode from cache key (format: series:imdbid:season:episode)
          const parts = ep.cache_key.split(':')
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
      const response = await api.get(`${endpoint}/${encodeURIComponent(row.cache_key || '')}/torrents`)
      const data = response.data?.data || response.data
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
      setSelectedTorrents({})
      setExpanded(true)
    } catch (error) {
      showNotification('error', 'Failed to load torrent details')
    } finally {
      setLoadingTorrents(false)
    }
  }

  const toggleTorrentSelection = (id: string, checked: boolean) => {
    setSelectedTorrents(prev => ({ ...prev, [id]: checked }))
  }

  const toggleSelectAllTorrents = (checked: boolean) => {
    const newSelection: Record<string, boolean> = {}
    if (checked) {
      torrents.forEach(torrent => {
        newSelection[torrent.id] = true
      })
    }
    setSelectedTorrents(newSelection)
  }

  const refreshTorrents = async () => {
    if (!expanded || !row.cache_key) return
    
    try {
      setLoadingTorrents(true)
      
      // Use episode endpoint for series episodes, item endpoint for movies
      const endpoint = row.content_type === 'series' ? '/api/cache/episode' : '/api/cache/item'
      
      // Add multiple cache-busting parameters
      const timestamp = Date.now()
      const random = Math.random().toString(36).substring(7)
      const params = new URLSearchParams({
        t: timestamp.toString(),
        r: random,
        v: '2' // Version parameter for API changes
      })
      
      const response = await api.get(`${endpoint}/${encodeURIComponent(row.cache_key || '')}/torrents?${params.toString()}`, {
        headers: {
          'Cache-Control': 'no-cache, no-store, must-revalidate',
          'Pragma': 'no-cache',
          'Expires': '0'
        }
      })
      
      const data = response.data?.data || response.data
      const rawTorrents = data.torrents || []
      console.log('RefreshTorrents: Raw API response:', data)
      console.log('RefreshTorrents: Raw torrents:', rawTorrents)
      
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
        guid: t.guid,
        publishedAt: t.publishedAt || new Date().toISOString()
      }))
      
      console.log('RefreshTorrents: Formatted torrents:', formattedTorrents)
      setTorrents(formattedTorrents)
      setSelectedTorrents({})
    } catch (error) {
      console.error('Failed to refresh torrents:', error)
      showNotification('error', 'Failed to refresh torrent data')
    } finally {
      setLoadingTorrents(false)
    }
  }

  const fetchInfohashForSelected = async () => {
    try {
      const chosen = torrents.filter(t => selectedTorrents[t.id])
      if (chosen.length === 0) {
        showNotification('error', 'Select torrents to fetch infohash for.')
        return
      }
      const body = {
        torrents: chosen.map(t => ({ 
          guid: (t as any).guid || '', 
          downloadUrl: t.downloadUrl || '', 
          magnetUrl: t.magnetUrl || '', 
          title: t.title 
        }))
      }
      console.log('FetchInfohash: Sending request body:', body)
      const response = await api.post(`/api/cache/item/${encodeURIComponent(row.cache_key || '')}/infohash/fetch`, body)
      console.log('FetchInfohash: Received response:', response.data)
      
      // The API returns the actual results immediately
      const result = response.data?.data || response.data
      const processed = result?.processed || 0
      const fetched = result?.fetched || 0
      console.log('FetchInfohash: Parsed result - processed:', processed, 'fetched:', fetched)
      
      if (fetched > 0) {
        showNotification('success', `Successfully fetched infohashes for ${fetched} out of ${processed} torrents.`)
        // Small delay to ensure backend processing is complete
        await new Promise(resolve => setTimeout(resolve, 500))
        // Refresh to show the updated infohashes
        await refreshTorrents()
      } else {
        showNotification('warning', `No infohashes were fetched. ${processed} torrents were processed but none had fetchable infohashes.`)
        // Still refresh to show current state
        await refreshTorrents()
      }
    } catch (e) {
      console.error('FetchInfohash: Error occurred:', e)
      showNotification('error', 'Failed to fetch infohash for selected torrents.')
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
                  <h4 style={{ color: '#f9fafb', marginBottom: '15px', fontSize: '16px', fontWeight: '600' }}>Torrent Details</h4>
                  <div style={{ display: 'flex', gap: '10px', marginBottom: '10px' }}>
                    <button onClick={fetchInfohashForSelected} style={{ padding: '6px 12px', backgroundColor: '#059669', color: 'white', border: 'none', borderRadius: '4px', cursor: 'pointer' }}>Fetch Infohash (Selected)</button>
                    <button onClick={refreshTorrents} style={{ padding: '6px 12px', backgroundColor: '#6b7280', color: 'white', border: 'none', borderRadius: '4px', cursor: 'pointer' }}>Refresh Data</button>
                    <button
                      onClick={async () => {
                        try {
                          const chosen = torrents.filter(t => selectedTorrents[t.id])
                          if (chosen.length === 0) { 
                            showNotification('error', 'Select torrents to delete.'); 
                            return 
                          }

                          // Store original state for rollback
                          const originalTorrents = [...torrents]
                          
                          // Clear selection but don't optimistically update UI yet
                          setSelectedTorrents({})
                          
                          let removed = 0
                          let errors: string[] = []
                          
                          // Process deletions with better error handling
                          const deletionPromises = chosen.map(async (t) => {
                            try {
                              const params = new URLSearchParams()
                              // Provide multiple identifiers; backend will match any of them
                              if (t.magnetUrl) params.append('magnetUrl', t.magnetUrl)
                              if (t.infoHash) params.append('infoHash', t.infoHash)
                              if (t.downloadUrl) params.append('downloadUrl', t.downloadUrl)
                              if (t.guid) params.append('guid', t.guid)
                              
                              if ([...params.keys()].length === 0) {
                                throw new Error(`No identifiers for torrent: ${t.title}`)
                              }
                              
                              const response = await api.delete(`/api/cache/item/${encodeURIComponent(row.cache_key || '')}/torrent?${params.toString()}`)
                              return { success: true, response, torrent: t }
                            } catch (error: any) {
                              console.error(`Failed to delete torrent ${t.title}:`, error)
                              return { success: false, error: error.message, torrent: t }
                            }
                          })
                          
                          // Wait for all deletions to complete
                          const results = await Promise.all(deletionPromises)
                          
                          // Process results
                          for (const result of results) {
                            if (result.success) {
                              removed++
                            } else {
                              errors.push(`Failed to delete: ${result.torrent.title}`)
                            }
                          }
                          
                          if (removed === 0) { 
                            // No torrents were successfully deleted
                            setTorrents(originalTorrents)
                            throw new Error('No torrents were deleted')
                          }
                          
                          // Show success message with any errors
                          if (errors.length > 0) {
                            showNotification('warning', `Deleted ${removed} torrents. ${errors.length} failed: ${errors.slice(0, 2).join(', ')}${errors.length > 2 ? '...' : ''}`)
                          } else {
                            showNotification('success', `Successfully deleted ${removed} torrents.`)
                          }
                          
                          // Immediately refresh to get the updated data
                          try {
                            await refreshTorrents()
                          } catch (refreshError) {
                            console.error('Failed to refresh after deletion:', refreshError)
                            showNotification('error', 'Deleted successfully but failed to refresh data. Please refresh manually.')
                          }
                          
                        } catch (e: any) {
                          console.error('Delete torrents error:', e)
                          showNotification('error', `Failed to delete torrents: ${e.message || 'Unknown error'}`)
                          // Refresh to restore correct state
                          await refreshTorrents()
                        }
                      }}
                      style={{ padding: '6px 12px', backgroundColor: '#dc2626', color: 'white', border: 'none', borderRadius: '4px', cursor: 'pointer' }}
                    >
                      Delete Selected
                    </button>
                    <button
                      onClick={async () => {
                        const topN = Number(prompt('Keep Top N (by quality):', '30') || '30')
                        if (!topN || topN < 1) return
                        try {
                          await api.post(`/api/cache/item/${encodeURIComponent(row.cache_key || '')}/prune`, { topN })
                          showNotification('success', `Pruned entry to top ${topN}.`)
                          // Refresh torrents to show pruned list
                          await refreshTorrents()
                        } catch (e) {
                          showNotification('error', 'Failed to prune entry.')
                        }
                      }}
                      style={{ padding: '6px 12px', backgroundColor: '#0ea5e9', color: 'white', border: 'none', borderRadius: '4px', cursor: 'pointer' }}
                    >
                      Keep Top N
                    </button>
                  </div>
                  {torrents.length === 0 ? (
                    <p style={{ color: '#9ca3af', textAlign: 'center', padding: '20px' }}>No torrents available</p>
                  ) : (
                    <div style={{ maxHeight: '340px', overflowY: 'auto', border: '1px solid #374151', borderRadius: '6px' }}>
                      <table style={{ width: '100%', borderCollapse: 'collapse', color: '#f9fafb', fontSize: '12px' }}>
                        <thead>
                          <tr style={{ backgroundColor: '#111827' }}>
                            <th style={{ padding: '8px', textAlign: 'center', borderBottom: '1px solid #374151', width: '40px' }}>
                              <input
                                type="checkbox"
                                checked={torrents.length > 0 && torrents.every(t => selectedTorrents[t.id])}
                                onChange={(e) => toggleSelectAllTorrents(e.target.checked)}
                                style={{ cursor: 'pointer' }}
                              />
                            </th>
                            <th style={{ padding: '8px', textAlign: 'left', borderBottom: '1px solid #374151', cursor: 'pointer' }}
                                onClick={() => { setSortKey(k => (k==='title' ? k : 'title')); setSortDir(d => sortKey==='title' ? (d==='asc'?'desc':'asc') : 'asc') }}>
                              Title
                            </th>
                            <th style={{ padding: '8px', textAlign: 'center', borderBottom: '1px solid #374151', cursor: 'pointer' }}
                                onClick={() => { setSortKey(k => (k==='size' ? k : 'size')); setSortDir(d => sortKey==='size' ? (d==='asc'?'desc':'asc') : 'desc') }}>
                              Size
                            </th>
                            <th style={{ padding: '8px', textAlign: 'center', borderBottom: '1px solid #374151', cursor: 'pointer' }}
                                onClick={() => { setSortKey(k => (k==='seeders' ? k : 'seeders')); setSortDir(d => sortKey==='seeders' ? (d==='asc'?'desc':'asc') : 'desc') }}>
                              Seeds
                            </th>
                            <th style={{ padding: '8px', textAlign: 'center', borderBottom: '1px solid #374151', cursor: 'pointer' }}
                                onClick={() => { setSortKey(k => (k==='quality' ? k : 'quality')); setSortDir(d => sortKey==='quality' ? (d==='asc'?'desc':'asc') : 'asc') }}>
                              Quality
                            </th>
                            <th style={{ padding: '8px', textAlign: 'center', borderBottom: '1px solid #374151', cursor: 'pointer' }}
                                onClick={() => { setSortKey(k => (k==='indexer' ? k : 'indexer')); setSortDir(d => sortKey==='indexer' ? (d==='asc'?'desc':'asc') : 'asc') }}>
                              Indexer
                            </th>
                            <th style={{ padding: '8px', textAlign: 'center', borderBottom: '1px solid #374151', cursor: 'pointer' }}
                                onClick={() => { setSortKey(k => (k==='infohash' ? k : 'infohash')); setSortDir(d => sortKey==='infohash' ? (d==='asc'?'desc':'asc') : 'desc') }}>
                              InfoHash
                            </th>
                          </tr>
                        </thead>
                        <tbody>
                          {([...torrents].sort((a: any, b: any) => {
                              const dir = sortDir === 'asc' ? 1 : -1
                              const av = (sortKey==='quality'? (a.resolution ? `${a.resolution}p` : a.quality||'') : sortKey==='indexer' ? (a.indexer||'') : sortKey==='infohash' ? (a.infoHash||'') : sortKey==='title' ? (a.title||'') : sortKey==='size' ? (a.size||0) : (a.seeders||0))
                              const bv = (sortKey==='quality'? (b.resolution ? `${b.resolution}p` : b.quality||'') : sortKey==='indexer' ? (b.indexer||'') : sortKey==='infohash' ? (b.infoHash||'') : sortKey==='title' ? (b.title||'') : sortKey==='size' ? (b.size||0) : (b.seeders||0))
                              if (typeof av === 'number' && typeof bv === 'number') return (av-bv)*dir
                              return String(av).localeCompare(String(bv)) * dir
                            })).map(torrent => (
                            <tr key={torrent.id} style={{ borderBottom: '1px solid #374151' }}>
                              <td style={{ padding: '8px', textAlign: 'center' }}>
                                <input type="checkbox" checked={!!selectedTorrents[torrent.id]} onChange={(e) => toggleTorrentSelection(torrent.id, e.currentTarget.checked)} />
                              </td>
                              <td style={{ padding: '8px' }}>{torrent.title}</td>
                              <td style={{ padding: '8px', textAlign: 'center' }}>{(torrent.size / 1024 / 1024 / 1024).toFixed(2)} GB</td>
                              <td style={{ padding: '8px', textAlign: 'center', color: '#10b981' }}>{torrent.seeders}</td>
                              <td style={{ padding: '8px', textAlign: 'center' }}>{torrent.resolution ? `${torrent.resolution}p` : torrent.quality}</td>
                              <td style={{ padding: '8px', textAlign: 'center' }}>{torrent.indexer}</td>
                              <td style={{ padding: '8px', textAlign: 'center' }}>
                                {torrent.infoHash ? (
                                  <span style={{ color: '#10b981', fontSize: '16px' }}>✓</span>
                                ) : (
                                  <span style={{ color: '#ef4444', fontSize: '16px' }}>✗</span>
                                )}
                              </td>
                            </tr>
                          ))}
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
  onSort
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