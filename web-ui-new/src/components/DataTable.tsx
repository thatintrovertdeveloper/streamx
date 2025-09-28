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
  onSort: (column: 'title' | 'type' | 'year' | 'status') => void
  onOpenDetails: (item: any) => void
  onShowCachedContent: (item: any) => void
  working: boolean
  useInternalScroll?: boolean
}

interface TorrentRowProps {
  row: CombinedRow
  isSelected: boolean
  onToggleSelection: (row: CombinedRow, checked: boolean) => void
  onOpenDetails: (item: any) => void
  onShowCachedContent: (item: any) => void
  working: boolean
}

function TorrentRow({ row, isSelected, onToggleSelection, onOpenDetails, onShowCachedContent, working }: TorrentRowProps) {
  const { showNotification } = useNotifications()
  const [expanded, setExpanded] = useState(false)
  const [torrents, setTorrents] = useState<TorrentDetail[]>([])
  const [loadingTorrents, setLoadingTorrents] = useState(false)

  const handleExpand = async () => {
    if (expanded) {
      setExpanded(false)
      return
    }

    setLoadingTorrents(true)
    try {
      const response = await api.get(`/api/cache/item/${encodeURIComponent(row.cache_key || '')}/torrents`)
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
      setExpanded(true)
    } catch (error) {
      showNotification('error', 'Failed to load torrent details')
    } finally {
      setLoadingTorrents(false)
    }
  }

  const handleSendToDownloader = async (torrent: TorrentDetail) => {
    try {
      await api.post(`/api/cache/item/${encodeURIComponent(row.cache_key || '')}/send`, {
        magnet: torrent.magnetUrl,
        infoHash: torrent.infoHash,
        name: torrent.title
      })
      showNotification('success', `Sent "${torrent.title}" to downloader`)
    } catch (error) {
      showNotification('error', 'Failed to send torrent to downloader')
    }
  }

  const copyMagnet = (magnet: string) => {
    navigator.clipboard.writeText(magnet).then(() => {
      showNotification('success', 'Magnet URL copied to clipboard')
    }).catch(() => {
      showNotification('error', 'Failed to copy magnet URL')
    })
  }

  return (
    <>
      <tr>
        <td>
          <input
            type="checkbox"
            className="checkbox"
            checked={isSelected}
            onChange={(e) => onToggleSelection(row, e.target.checked)}
          />
        </td>
        <td>
          <div className="title-cell">
            <button
              className="title-link"
              onClick={() => {
                row.cacheItem && onOpenDetails(row.cacheItem)
              }}
            >
              <span className="content-type-badge">
                {row.content_type === 'series' ? '📺' : '🎬'}
              </span>
              {row.title}
            </button>
            {row.imdb_id && (
              <div className="imdb-id">IMDB: {row.imdb_id}</div>
            )}
            {row.is_episode && (
              <div className="episode-info">S{row.season}E{row.episode}</div>
            )}
            {row.content_type === 'series' && !row.is_episode && (
              <div className="series-episodes">
                {(() => {
                  // Extract episode count from title like "Black Rabbit (8/46 episodes)"
                  const episodeMatch = row.title.match(/\((\d+)\/(\d+)\s+episodes?\)/)
                  if (episodeMatch) {
                    const cached = episodeMatch[1]
                    const total = episodeMatch[2]
                    return `${cached}/${total} episodes`
                  }
                  return null
                })()}
              </div>
            )}
          </div>
        </td>
        <td className="year-cell">{row.year || '-'}</td>
        <td className="quality-cell">
          <div className="quality-info">
            {(() => {
              // Try to extract quality from title if best_quality is not available
              if (row.best_quality) {
                return <span className="quality-badge">{row.best_quality}</span>
              }
              
              // Extract quality from title patterns
              const title = row.title || ''
              const qualityPatterns = [
                { pattern: /\b(4K|2160p|UHD)\b/i, quality: '4K' },
                { pattern: /\b(1080p|Full HD|FHD)\b/i, quality: '1080p' },
                { pattern: /\b(720p|HD)\b/i, quality: '720p' },
                { pattern: /\b(480p|SD)\b/i, quality: '480p' },
                { pattern: /\b(BluRay|BRRip|BDRip)\b/i, quality: 'BluRay' },
                { pattern: /\b(WEB-DL|WEBRip|HDRip)\b/i, quality: 'WEB' },
                { pattern: /\b(DVD|DVDRip)\b/i, quality: 'DVD' }
              ]
              
              for (const { pattern, quality } of qualityPatterns) {
                if (pattern.test(title)) {
                  return <span className="quality-badge">{quality}</span>
                }
              }
              
              // If no quality found and has torrents, show available
              if (row.torrents && row.torrents > 0) {
                return <span className="quality-badge quality-available">Available</span>
              }
              
              return <span className="quality-badge quality-unknown">Unknown</span>
            })()}
            {row.has_magnet && <span className="magnet-indicator">🧲</span>}
          </div>
        </td>
        <td className="torrents-cell">
          <div className="torrent-count">
            <span className="count-number">{row.torrents || 0}</span>
            <span className="count-label">torrents</span>
          </div>
        </td>
        <td>
          <div className="action-buttons">
            <button
              className="btn btn-sm btn-primary"
              onClick={() => row.cacheItem && onShowCachedContent(row.cacheItem)}
              disabled={working}
              title="View cached content in modal"
            >
              📦 Cache
            </button>
            <button
              className="btn btn-sm btn-secondary"
              onClick={handleExpand}
              disabled={loadingTorrents || working}
              title="View torrent details inline"
            >
              {loadingTorrents ? 'Loading...' : expanded ? 'Hide' : 'View'} Torrents
            </button>
          </div>
        </td>
      </tr>
      {expanded && (
        <tr className="torrent-details-row">
          <td colSpan={6}>
            <div className="torrent-details">
              <h4>Torrent Details</h4>
              {torrents.length === 0 ? (
                <p>No torrents available</p>
              ) : (
                <div className="torrents-list">
                  {torrents.map((torrent) => (
                    <div key={torrent.id} className="torrent-item">
                      <div className="torrent-info">
                        <div className="torrent-title">{torrent.title}</div>
                        <div className="torrent-meta">
                          <span className="quality-badge">{torrent.quality}</span>
                          <span className="indexer-badge">{torrent.indexer}</span>
                          <span className="seeders">{torrent.seeders} seeders</span>
                          <span className="size">{(torrent.size / 1024 / 1024 / 1024).toFixed(2)} GB</span>
                        </div>
                      </div>
                      <div className="torrent-actions">
                        {torrent.magnetUrl && (
                          <>
                            <button
                              className="btn btn-sm btn-primary"
                              onClick={() => handleSendToDownloader(torrent)}
                              disabled={working}
                            >
                              Download
                            </button>
                            <button
                              className="btn btn-sm btn-secondary"
                              onClick={() => copyMagnet(torrent.magnetUrl!)}
                            >
                              Copy Magnet
                            </button>
                          </>
                        )}
                      </div>
                    </div>
                  ))}
                </div>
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
  onOpenDetails,
  onShowCachedContent,
  working,
  useInternalScroll
}: DataTableProps) {
  const selectedCount = Object.keys(selected).length
  const allSelected = rows.length > 0 && selectedCount === rows.length
  const someSelected = selectedCount > 0 && selectedCount < rows.length

  if (loading) {
    return (
      <div className="data-table-container">
        <div className="loading-state">
          <div className="loading-spinner"></div>
          <p>Loading...</p>
        </div>
      </div>
    )
  }

  return (
    <div className={`data-table-container ${useInternalScroll ? 'data-table-scroll' : ''}`}>
      <table className="data-table">
        <thead>
          <tr>
            <th className="checkbox-column">
              <input
                type="checkbox"
                className="checkbox"
                checked={allSelected}
                ref={input => {
                  if (input) input.indeterminate = someSelected
                }}
                onChange={(e) => onSelectAll(e.target.checked)}
              />
            </th>
            <th className="title-column">
              <button className="sort-button" onClick={() => onSort('title')}>
                Title & IMDB
              </button>
            </th>
            <th className="year-column">
              <button className="sort-button" onClick={() => onSort('year')}>
                Year
              </button>
            </th>
            <th className="quality-column">
              <span className="column-header">Quality</span>
            </th>
            <th className="torrents-column">
              <span className="column-header">Torrents</span>
            </th>
            <th className="actions-column">Actions</th>
          </tr>
        </thead>
        <tbody>
              {rows.map((row) => (
                <TorrentRow
                  key={row.key}
                  row={row}
                  isSelected={!!selected[row.key]}
                  onToggleSelection={onToggleSelection}
                  onOpenDetails={onOpenDetails}
                  onShowCachedContent={onShowCachedContent}
                  working={working}
                />
              ))}
        </tbody>
      </table>
      
      {rows.length === 0 && (
        <div className="empty-state">
          <p>No items found</p>
        </div>
      )}
    </div>
  )
}
