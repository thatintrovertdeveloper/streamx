import React, { useState, useEffect } from 'react'
import { useNavigate, useSearchParams } from 'react-router-dom'
import { useMutation, useQuery } from '@tanstack/react-query'
import api from '../services/api'
import { formatBytes, parseTorrentTitle } from '../utils/format'
import { useKeyboardShortcuts } from '../hooks/useKeyboardShortcuts'
import LoadingSkeleton from '../components/LoadingSkeleton'

interface ItemDetails {
  title: string
  imdbId: string
  type: 'movie' | 'series'
  tmdbId?: number
  poster?: string
}

interface TorrentData {
  Torrent?: {
    title?: string
    fileName?: string
    size?: number
    seeders?: number
    Peers?: number
    indexer?: string
  }
  TitleInfo?: {
    Quality?: string
    Resolution?: string
    Codec?: string
    Audio?: string
  }
  season?: number
  episode?: number
  title?: string
  cache_key?: string
  imdb_id?: string
  content_type?: string
  torrents?: any[]
  torrent_count?: number
}

interface IMDBData {
  Title: string
  Year: string
  Rated: string
  Released: string
  Runtime: string
  Genre: string
  Director: string
  Writer: string
  Actors: string
  Plot: string
  Language: string
  Country: string
  Awards: string
  Poster: string
  Ratings: Array<{ Source: string; Value: string }>
  Metascore: string
  imdbRating: string
  imdbVotes: string
  imdbID: string
  Type: string
  totalSeasons?: string
  Response: string
}

const ItemDetailsPage: React.FC = () => {
  const navigate = useNavigate()
  const [searchParams] = useSearchParams()
  const [itemDetails, setItemDetails] = useState<ItemDetails | null>(null)
  const [imdbData, setImdbData] = useState<IMDBData | null>(null)
  const [torrents, setTorrents] = useState<TorrentData[]>([])
  const [loading, setLoading] = useState(true)
  const [error, setError] = useState<string | null>(null)
  const [returnMode, setReturnMode] = useState<string>('search')
  const [showNotification, setShowNotification] = useState<{type: 'success' | 'error', message: string} | null>(null)
  const [selectedEpisode, setSelectedEpisode] = useState<TorrentData | null>(null)
  const [showTorrentModal, setShowTorrentModal] = useState(false)
  const [imdbIdForQuery, setImdbIdForQuery] = useState<string | null>(null)

  // Keyboard shortcuts
  useKeyboardShortcuts({
    'escape': () => {
      if (showTorrentModal) {
        closeTorrentModal()
      } else {
        navigate(getReturnUrl())
      }
    },
  })

  // Pre-cache mutation
  const cacheMutation = useMutation({
    mutationFn: async (item: {type: string, imdb_id: string, title: string}) => {
      // Extract year from imdbData if available
      let year: number | undefined
      if (imdbData?.Year) {
        // Parse year - could be "2025" or "2019-2023" for series
        const yearMatch = imdbData.Year.match(/\d{4}/)
        if (yearMatch) {
          year = parseInt(yearMatch[0], 10)
        }
      }
      
      const response = await api.post('/api/cache/request', {
        imdb_id: item.imdb_id,
        title: item.title,
        content_type: item.type === 'series' ? 'series' : 'movie',
        year: year  // Include year from IMDB data
      })
      return response.data
    },
    onSuccess: () => {
      setShowNotification({ type: 'success', message: 'Pre-caching started successfully!' })
      // Reload torrent data after a short delay to show new cached content
      setTimeout(() => {
        if (itemDetails) {
          loadTorrentData(itemDetails.type, itemDetails.imdbId)
        }
      }, 2000)
    },
    onError: (error: any) => {
      console.error('Pre-cache failed:', error)
      setShowNotification({ type: 'error', message: 'Failed to start pre-caching' })
    }
  })

  useEffect(() => {
    const loadItemDetails = async () => {
      try {
        const title = searchParams.get('title')
        const imdbId = searchParams.get('imdbId')
        const type = searchParams.get('type') as 'movie' | 'series'
        const tmdbId = searchParams.get('tmdbId')
        const mode = searchParams.get('mode') || 'search'
        const cacheKey = searchParams.get('cacheKey')

        if (!title || !imdbId || !type) {
          setError('Missing required parameters')
          return
        }

        setItemDetails({
          title: decodeURIComponent(title),
          imdbId,
          type,
          tmdbId: tmdbId ? parseInt(tmdbId) : undefined,
          poster: searchParams.get('poster') || undefined
        })

        setReturnMode(mode)

        // Set IMDB ID for React Query (will load automatically)
        setImdbIdForQuery(imdbId)
        
        // Load torrent data
        await loadTorrentData(type, imdbId, cacheKey || undefined)

      } catch (err) {
        console.error('Failed to load item details:', err)
        setError('Failed to load item details')
      } finally {
        setLoading(false)
      }
    }

    loadItemDetails()
  }, [searchParams])

  // Use React Query for IMDB data with caching
  const imdbQuery = useQuery({
    queryKey: ['imdb-data', imdbIdForQuery],
    queryFn: async () => {
      if (!imdbIdForQuery) return null
      const response = await fetch(`https://www.omdbapi.com/?i=${imdbIdForQuery}&apikey=trilogy`)
      const data = await response.json()
      return data.Response === 'True' ? data : null
    },
    enabled: !!imdbIdForQuery,
    staleTime: 24 * 60 * 60 * 1000, // Cache IMDB data for 24 hours (rarely changes)
    gcTime: 7 * 24 * 60 * 60 * 1000, // Keep in cache for 7 days
  })

  // Update IMDB data state when query completes
  useEffect(() => {
    if (imdbQuery.data) {
      setImdbData(imdbQuery.data)
    }
  }, [imdbQuery.data])

  const loadTorrentData = async (type: string, imdbId: string, providedCacheKey?: string) => {
    try {
      let cacheKey: string
      
      if (providedCacheKey) {
        // Use the provided cache key (properly decoded)
        cacheKey = decodeURIComponent(providedCacheKey)
      } else {
        // Fallback to constructing cache key
        cacheKey = `${type}_${imdbId}`
      }
      
      // Include title as query parameter for title-based filtering
      const title = itemDetails?.title || ''
      const params: any = {}
      if (title) {
        params.title = encodeURIComponent(title)
      }
      
      const response = await api.get(`/api/cache/content/${encodeURIComponent(cacheKey)}`, params)
      
      if (response.data && response.data.data && response.data.data.torrents) {
        setTorrents(response.data.data.torrents)
      } else if (response.data && response.data.episodes) {
        // For series, episodes are returned differently
        setTorrents(response.data.episodes)
      } else if (response.data && response.data.data && response.data.data.episodes) {
        // Alternative structure for series episodes
        setTorrents(response.data.data.episodes)
      } else {
        // No torrent data found in response
      }
    } catch (err) {
      console.error('Failed to load torrent data:', err)
    }
  }

  const getReturnUrl = () => {
    // For non-search modes, add the mode as a query parameter to restore the state
    if (returnMode === 'search') {
      return '/'
    } else {
      return `/?mode=${returnMode}`
    }
  }

  const handlePreCache = () => {
    if (!itemDetails) return
    
    const item = {
      type: itemDetails.type,
      imdb_id: itemDetails.imdbId,
      title: itemDetails.title
    }
    
    cacheMutation.mutate(item)
  }

  const handleEpisodeClick = (episode: TorrentData) => {
    setSelectedEpisode(episode)
    setShowTorrentModal(true)
  }

  const closeTorrentModal = () => {
    setShowTorrentModal(false)
    setSelectedEpisode(null)
  }

  const groupEpisodesBySeason = () => {
    if (itemDetails?.type !== 'series') return {}
    
    return torrents.reduce((acc: Record<number, TorrentData[]>, torrent) => {
      const season = torrent.season || 0
      if (!acc[season]) acc[season] = []
      acc[season].push(torrent)
      return acc
    }, {})
  }

  const renderMovieTorrents = () => {
    if (torrents.length === 0) {
      return (
        <div className="no-torrents">
          <p>No cached torrents available for this movie.</p>
          <button
            onClick={handlePreCache}
            disabled={cacheMutation.isPending}
            className="btn btn-success"
          >
            {cacheMutation.isPending ? 'Pre-caching...' : 'Pre-cache Movie'}
          </button>
        </div>
      )
    }

    return (
      <div className="torrents-table-container">
        <table className="torrents-table">
          <thead>
            <tr>
              <th>Title</th>
              <th>Size</th>
              <th>Seeds</th>
              <th>Year</th>
              <th>Resolution</th>
              <th>Indexer</th>
            </tr>
          </thead>
          <tbody>
            {torrents.map((torrent, index) => {
              // Get full title from torrent
              let fullTitle = torrent.Torrent?.title || torrent.Torrent?.fileName || 'Unknown'
              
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
              if (torrent.Torrent?.downloadUrl && fullTitle === (torrent.Torrent?.title || torrent.Torrent?.fileName || 'Unknown')) {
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
              
              return (
                <tr key={index}>
                  <td className="torrent-title">{parsed.parsedTitle}</td>
                  <td className="size">{formatBytes(torrent.Torrent?.size || 0)}</td>
                  <td className="seeds">{torrent.Torrent?.seeders || 0}</td>
                  <td>{parsed.year || '-'}</td>
                  <td className="resolution">{displayResolution ? `${displayResolution}p` : 'Unknown'}</td>
                  <td className="indexer">{torrent.Torrent?.indexer}</td>
                </tr>
              )
            })}
          </tbody>
        </table>
      </div>
    )
  }

  const renderSeriesTorrents = () => {
    if (torrents.length === 0) {
      return (
        <div className="no-torrents">
          <p>No cached episodes available for this series.</p>
          <button
            onClick={handlePreCache}
            disabled={cacheMutation.isPending}
            className="btn btn-success"
          >
            {cacheMutation.isPending ? 'Pre-caching...' : 'Pre-cache Series'}
          </button>
        </div>
      )
    }

    const seasons = groupEpisodesBySeason()
    const seasonNumbers = Object.keys(seasons).map(Number).sort((a, b) => a - b)

    return (
      <div className="series-torrents">
        <div className="series-summary">
          <h4>Series Summary</h4>
          <p>Total Episodes Cached: <strong>{torrents.length}</strong></p>
          <p>Seasons Available: <strong>{seasonNumbers.length}</strong></p>
        </div>

        {seasonNumbers.map(seasonNum => (
          <div key={seasonNum} className="season-section">
            <h4 className="season-title">Season {seasonNum} ({seasons[seasonNum].length} episodes)</h4>
            <div className="episodes-grid">
              {seasons[seasonNum].map((episode, index) => (
                <div key={index} className="episode-card" onClick={() => handleEpisodeClick(episode)} style={{cursor: 'pointer'}}>
                  <div className="episode-header">
                    <span className="episode-number">S{seasonNum.toString().padStart(2, '0')}E{episode.episode?.toString().padStart(2, '0')}</span>
                    <span className="episode-quality">
                      {episode.torrents && episode.torrents.length > 0 
                        ? (episode.torrents[0]?.TitleInfo?.Resolution ? episode.torrents[0].TitleInfo.Resolution + 'p' : episode.torrents[0]?.TitleInfo?.Quality || 'Unknown')
                        : 'Unknown'
                      }
                    </span>
                  </div>
                  <div className="episode-title">
                    {episode.torrents && episode.torrents.length > 0 
                      ? (episode.torrents[0]?.Torrent?.title || episode.torrents[0]?.Torrent?.fileName || episode.title || 'Unknown Title')
                      : (episode.title || 'Unknown Title')
                    }
                  </div>
                  <div className="episode-details">
                    <span className="episode-size">
                      {episode.torrents && episode.torrents.length > 0 
                        ? formatBytes(episode.torrents[0]?.Torrent?.size || 0)
                        : '0 Bytes'
                      }
                    </span>
                    <span className="episode-seeds">
                      👥 {episode.torrents && episode.torrents.length > 0 
                        ? (episode.torrents[0]?.Torrent?.seeders || 0)
                        : 0
                      }
                    </span>
                    <span className="episode-codec">
                      {episode.torrents && episode.torrents.length > 0 
                        ? (episode.torrents[0]?.TitleInfo?.Codec || 'Unknown')
                        : 'Unknown'
                      }
                    </span>
                    <span className="episode-audio">
                      {episode.torrents && episode.torrents.length > 0 
                        ? (episode.torrents[0]?.TitleInfo?.Audio || 'Unknown')
                        : 'Unknown'
                      }
                    </span>
                    <span className="episode-indexer">
                      {episode.torrents && episode.torrents.length > 0 
                        ? (episode.torrents[0]?.Torrent?.indexer || 'Unknown')
                        : 'Unknown'
                      }
                    </span>
                    <span className="episode-count">
                      {episode.torrent_count || (episode.torrents ? episode.torrents.length : 0)} torrents
                    </span>
                  </div>
                </div>
              ))}
            </div>
          </div>
        ))}
      </div>
    )
  }

  if (loading) {
    return (
      <div className="details-page loading">
        <LoadingSkeleton type="card" count={3} />
      </div>
    )
  }

  if (error || !itemDetails) {
    return (
      <div className="details-page error">
        <h2>Error</h2>
        <p>{error || 'Item not found'}</p>
        <button onClick={() => navigate(getReturnUrl())} className="btn btn-primary">
          Close
        </button>
      </div>
    )
  }

  return (
    <div className="details-page">
      {/* Notification */}
      {showNotification && (
        <div className={`notification ${showNotification.type}`}>
          <span>{showNotification.message}</span>
          <button onClick={() => setShowNotification(null)} className="notification-close">
            ✕
          </button>
        </div>
      )}

      <div className="details-header">
        <button onClick={() => navigate(getReturnUrl())} className="btn btn-secondary">
          ✕ Close
        </button>
        <h1>{itemDetails.title}</h1>
      </div>

      <div className="details-content">
        {/* IMDB Information Section */}
        {imdbData && (
          <div className="imdb-section">
            <h2>🎬 IMDB Information</h2>
            <div className="imdb-content">
              <div className="imdb-header">
                <div className="imdb-poster">
                  {imdbData.Poster && imdbData.Poster !== 'N/A' ? (
                    <img src={imdbData.Poster} alt={imdbData.Title} />
                  ) : (
                    <div className="no-poster">
                      <span>{imdbData.Type === 'series' ? '📺' : '🎬'}</span>
                    </div>
                  )}
                </div>
                <div className="imdb-info">
                  <h3>{imdbData.Title}</h3>
                  <div className="imdb-meta">
                    <span className="imdb-year">{imdbData.Year}</span>
                    <span className="imdb-runtime">{imdbData.Runtime}</span>
                    <span className="imdb-rating">⭐ {imdbData.imdbRating}/10</span>
                    <span className="imdb-votes">({imdbData.imdbVotes} votes)</span>
                  </div>
                  <div className="imdb-genres">{imdbData.Genre}</div>
                  <div className="imdb-director">
                    <strong>Director:</strong> {imdbData.Director}
                  </div>
                  <div className="imdb-actors">
                    <strong>Actors:</strong> {imdbData.Actors}
                  </div>
                  <div className="imdb-plot">
                    <strong>Plot:</strong> {imdbData.Plot}
                  </div>
                  <div className="imdb-links">
                    <a 
                      href={`https://www.imdb.com/title/${imdbData.imdbID}`} 
                      target="_blank" 
                      rel="noreferrer"
                      className="btn btn-primary"
                    >
                      View on IMDB
                    </a>
                  </div>
                </div>
              </div>
            </div>
          </div>
        )}

        {/* Torrents Section */}
        <div className="torrents-section">
          <h2>📦 Cached Content</h2>
          {itemDetails.type === 'movie' ? renderMovieTorrents() : renderSeriesTorrents()}
        </div>
      </div>

      {/* Torrent Details Modal */}
      {showTorrentModal && selectedEpisode && (
        <div 
          className="modal-overlay" 
          onClick={closeTorrentModal}
          onKeyDown={(e) => {
            if (e.key === 'Escape') {
              closeTorrentModal()
            }
          }}
        >
          <div className="modal-content" onClick={(e) => e.stopPropagation()}>
            <div className="modal-header">
              <h2>📦 Torrent Details: {selectedEpisode.title}</h2>
              <button className="modal-close" onClick={closeTorrentModal} title="Close (Esc)">✕</button>
            </div>
            <div className="modal-body">
              {selectedEpisode.torrents && selectedEpisode.torrents.length > 0 ? (
                <div className="torrents-list">
                  <div className="torrents-table-container">
                    <table className="torrents-table">
                      <thead>
                        <tr>
                          <th>Title</th>
                          <th>Size</th>
                          <th>Seeds</th>
                          <th>Year</th>
                          <th>Resolution</th>
                          <th>Indexer</th>
                        </tr>
                      </thead>
                      <tbody>
                        {selectedEpisode.torrents.map((torrent, index) => {
                          // Get full title from torrent
                          let fullTitle = torrent.Torrent?.title || torrent.Torrent?.fileName || 'Unknown'
                          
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
                          if (torrent.Torrent?.downloadUrl && fullTitle === (torrent.Torrent?.title || torrent.Torrent?.fileName || 'Unknown')) {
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
                          
                          return (
                            <tr key={index}>
                              <td className="torrent-title">{parsed.parsedTitle}</td>
                              <td className="size">{formatBytes(torrent.Torrent?.size || 0)}</td>
                              <td className="seeds">{torrent.Torrent?.seeders || 0}</td>
                              <td>{parsed.year || '-'}</td>
                              <td className="resolution">{displayResolution ? `${displayResolution}p` : 'Unknown'}</td>
                              <td className="indexer">{torrent.Torrent?.indexer}</td>
                            </tr>
                          )
                        })}
                      </tbody>
                    </table>
                  </div>
                </div>
              ) : (
                <p>No torrents available for this episode.</p>
              )}
            </div>
          </div>
        </div>
      )}
    </div>
  )
}

export default ItemDetailsPage
