import React, { useState, useEffect } from 'react'
import { useNavigate, useSearchParams } from 'react-router-dom'
import { useMutation, useQuery } from '@tanstack/react-query'
import api from '../services/api'
import { useKeyboardShortcuts } from '../hooks/useKeyboardShortcuts'
import LoadingSkeleton from '../components/LoadingSkeleton'

interface ItemDetails {
  title: string
  imdbId: string
  type: 'movie' | 'series'
  tmdbId?: number
  poster?: string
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
  const [loading, setLoading] = useState(true)
  const [error, setError] = useState<string | null>(null)
  const [returnMode, setReturnMode] = useState<string>('search')
  const [showNotification, setShowNotification] = useState<{type: 'success' | 'error', message: string} | null>(null)
  const [imdbIdForQuery, setImdbIdForQuery] = useState<string | null>(null)
  const [showTrailer, setShowTrailer] = useState(false)
  const [trailerVideoId, setTrailerVideoId] = useState<string | null>(null)

  // Keyboard shortcuts
  useKeyboardShortcuts({
    'escape': () => {
      // Remove details params from URL to close modal
      const newParams = new URLSearchParams(searchParams)
      newParams.delete('title')
      newParams.delete('imdbId')
      newParams.delete('type')
      newParams.delete('tmdbId')
      newParams.delete('poster')
      newParams.delete('mode')
      newParams.delete('cacheKey')
      
      const newSearch = newParams.toString()
      navigate(`${window.location.pathname}${newSearch ? `?${newSearch}` : ''}`, { replace: true })
    },
  })

  // Refresh mutation - queries indexers to refresh/add torrents
  const refreshMutation = useMutation({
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
      
      const response = await api.post('/api/cache/refresh', {
        imdb_id: item.imdb_id,
        title: item.title,
        content_type: item.type === 'series' ? 'series' : 'movie',
        year: year  // Include year from IMDB data
      })
      return response.data
    },
    onSuccess: () => {
      setShowNotification({ type: 'success', message: 'Refreshing torrents from indexers...' })
    },
    onError: (error: any) => {
      console.error('Refresh failed:', error)
      setShowNotification({ type: 'error', message: 'Failed to refresh torrents' })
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
      if (!imdbIdForQuery) {
        console.log('IMDB query: No IMDB ID provided')
        return null
      }
      console.log('IMDB query: Fetching data for', imdbIdForQuery)
      try {
        const controller = new AbortController()
        const timeoutId = setTimeout(() => {
          controller.abort()
          console.log('IMDB query: Request timeout after 15 seconds')
        }, 15000) // 15 second timeout
        
        try {
          const response = await fetch(`https://www.omdbapi.com/?i=${imdbIdForQuery}&apikey=trilogy`, {
            signal: controller.signal
          })
          clearTimeout(timeoutId)
          
          if (!response.ok) {
            throw new Error(`HTTP error! status: ${response.status}`)
          }
          
          const data = await response.json()
          console.log('IMDB query: Response received', data)
          
          if (data.Response === 'False') {
            console.error('IMDB query: API returned error', data.Error)
            throw new Error(data.Error || 'Failed to fetch IMDB data')
          }
          
          return data.Response === 'True' ? data : null
        } catch (fetchError: any) {
          clearTimeout(timeoutId)
          if (fetchError.name === 'AbortError' || controller.signal.aborted) {
            throw new Error('Request timeout - IMDB API took too long to respond')
          }
          throw fetchError
        }
      } catch (error: any) {
        console.error('IMDB query: Fetch error', error)
        throw error
      }
    },
    enabled: !!imdbIdForQuery,
    staleTime: 24 * 60 * 60 * 1000, // Cache IMDB data for 24 hours (rarely changes)
    gcTime: 7 * 24 * 60 * 60 * 1000, // Keep in cache for 7 days
    retry: 1, // Retry only once
    retryDelay: 2000, // Wait 2 seconds between retries
  })

  // Update IMDB data state when query completes
  useEffect(() => {
    if (imdbQuery.data) {
      setImdbData(imdbQuery.data)
    } else if (imdbQuery.isError) {
      console.error('IMDB query error:', imdbQuery.error)
    }
  }, [imdbQuery.data, imdbQuery.isError, imdbQuery.error])
  
  // Debug: Log when imdbIdForQuery changes
  useEffect(() => {
    if (imdbIdForQuery) {
      console.log('IMDB ID for query set:', imdbIdForQuery)
    }
  }, [imdbIdForQuery])


  const handleRefresh = () => {
    if (!itemDetails) return
    
    const item = {
      type: itemDetails.type,
      imdb_id: itemDetails.imdbId,
      title: itemDetails.title
    }
    
    refreshMutation.mutate(item)
  }

  const handleTrailerClick = async () => {
    if (!itemDetails) return
    
    setShowTrailer(true)
    setTrailerVideoId(null) // Reset video ID
    
    try {
      // First, try to get trailer from TMDB API (like IMDB and TMDB do)
      if (itemDetails.tmdbId) {
        try {
          // Call backend endpoint to get TMDB videos
          const response = await api.get(`/api/tmdb/videos/${itemDetails.tmdbId}`, { type: itemDetails.type })
          
          if (response.data && response.data.results && Array.isArray(response.data.results)) {
            // Find trailer video (prefer official trailer, then any trailer)
            const trailers = response.data.results.filter((v: any) => 
              v.type === 'Trailer' && v.site === 'YouTube'
            )
            
            if (trailers.length > 0) {
              // Prefer official trailer, otherwise use first one
              const officialTrailer = trailers.find((v: any) => v.name?.toLowerCase().includes('official'))
              const trailer = officialTrailer || trailers[0]
              
              if (trailer && trailer.key) {
                setTrailerVideoId(trailer.key)
                return
              }
            }
          }
        } catch (tmdbError) {
          console.log('TMDB API not available, falling back to YouTube search', tmdbError)
        }
      }
      
      // Fallback: Use YouTube search if TMDB doesn't have trailer
      const searchQuery = imdbData?.Year 
        ? `${itemDetails.title} ${imdbData.Year.split('-')[0]} trailer`
        : `${itemDetails.title} trailer`
      
      // Try multiple CORS proxy services as fallback
      const proxies = [
        `https://api.allorigins.win/get?url=${encodeURIComponent(`https://www.youtube.com/results?search_query=${encodeURIComponent(searchQuery)}`)}`,
        `https://corsproxy.io/?${encodeURIComponent(`https://www.youtube.com/results?search_query=${encodeURIComponent(searchQuery)}`)}`,
        `https://api.codetabs.com/v1/proxy?quest=${encodeURIComponent(`https://www.youtube.com/results?search_query=${encodeURIComponent(searchQuery)}`)}`
      ]
      
      let videoId: string | null = null
      
      for (const proxyUrl of proxies) {
        try {
          const response = await fetch(proxyUrl, {
            method: 'GET',
            headers: {
              'Accept': 'text/html,application/xhtml+xml,application/xml;q=0.9,*/*;q=0.8'
            }
          })
          
          if (!response.ok) continue
          
          // Handle both JSON and HTML responses
          const contentType = response.headers.get('content-type') || ''
          let html = ''
          
          if (contentType.includes('application/json')) {
            const data = await response.json()
            html = data.contents || data || ''
          } else {
            html = await response.text()
          }
          
          if (!html) continue
          
          // Extract video ID from YouTube search results
          const patterns = [
            /"videoId":"([^"]{11})"/,
            /watch\?v=([^"&]{11})/,
            /\/embed\/([^"&?]{11})/,
            /youtube\.com\/watch\?v=([a-zA-Z0-9_-]{11})/,
            /"videoId"\s*:\s*"([^"]{11})"/
          ]
          
          for (const pattern of patterns) {
            const match = html.match(pattern)
            if (match && match[1] && match[1].length === 11) {
              videoId = match[1]
              break
            }
          }
          
          if (videoId) break
        } catch (err) {
          console.log('Proxy attempt failed, trying next...', err)
          continue
        }
      }
      
      if (videoId) {
        setTrailerVideoId(videoId)
      } else {
        setTrailerVideoId(null)
      }
    } catch (error) {
      console.error('Failed to fetch trailer:', error)
      setTrailerVideoId(null)
    }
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
        <button 
          onClick={() => {
            // Remove details params from URL to close modal
            const newParams = new URLSearchParams(searchParams)
            newParams.delete('title')
            newParams.delete('imdbId')
            newParams.delete('type')
            newParams.delete('tmdbId')
            newParams.delete('poster')
            newParams.delete('mode')
            newParams.delete('cacheKey')
            
            const newSearch = newParams.toString()
            navigate(`${window.location.pathname}${newSearch ? `?${newSearch}` : ''}`, { replace: true })
          }} 
          className="btn btn-sm btn-secondary"
          style={{ 
            padding: '6px 12px', 
            fontSize: '14px',
            background: 'rgba(31, 41, 55, 0.8)',
            border: '1px solid #374151',
            borderRadius: '6px',
            cursor: 'pointer'
          }}
        >
          ✕
        </button>
      </div>

      <div className="details-content">
        {/* IMDB Information Section */}
        {imdbQuery.isLoading && (
          <div className="imdb-section">
            <div className="imdb-content">
              <div className="imdb-header">
                <div className="imdb-poster">
                  <div className="no-poster" style={{ display: 'flex', alignItems: 'center', justifyContent: 'center', minHeight: '300px' }}>
                    <span style={{ fontSize: '48px' }}>{itemDetails.type === 'series' ? '📺' : '🎬'}</span>
                  </div>
                  {/* Buttons under image - vertical stack */}
                  <div style={{ 
                    display: 'flex', 
                    flexDirection: 'column', 
                    gap: '0.4rem', 
                    marginTop: '0.75rem',
                    width: '100%'
                  }}>
                    {itemDetails.imdbId && (
                      <a 
                        href={`https://www.imdb.com/title/${itemDetails.imdbId}`} 
                        target="_blank" 
                        rel="noreferrer"
                        className="btn btn-primary"
                        style={{ fontSize: '11px', padding: '5px 10px', width: '100%', textAlign: 'center' }}
                      >
                        <i className="fab fa-imdb" style={{ marginRight: '4px' }}></i>
                        View on IMDB
                      </a>
                    )}
                    {itemDetails.tmdbId && (
                      <a 
                        href={`https://www.themoviedb.org/${itemDetails.type}/${itemDetails.tmdbId}`} 
                        target="_blank" 
                        rel="noreferrer"
                        className="btn btn-primary"
                        style={{ fontSize: '11px', padding: '5px 10px', width: '100%', textAlign: 'center' }}
                      >
                        <i className="fas fa-film" style={{ marginRight: '4px' }}></i>
                        View on TMDB
                      </a>
                    )}
                    <button
                      onClick={() => {
                        const searchQuery = itemDetails.imdbId.replace(/:/g, '_')
                        navigate('/database', { 
                          state: { 
                            prefillSearch: searchQuery,
                            prefillType: itemDetails.type
                          } 
                        })
                      }}
                      className="btn btn-primary"
                      style={{ fontSize: '11px', padding: '5px 10px', width: '100%', textAlign: 'center' }}
                    >
                      <i className="fas fa-database" style={{ marginRight: '4px' }}></i>
                      View in DB
                    </button>
                    <button
                      onClick={handleRefresh}
                      disabled={refreshMutation.isPending}
                      className="btn btn-primary"
                      style={{ fontSize: '11px', padding: '5px 10px', width: '100%', textAlign: 'center' }}
                    >
                      <i className={`fas ${refreshMutation.isPending ? 'fa-spinner fa-spin' : 'fa-sync-alt'}`} style={{ marginRight: '4px' }}></i>
                      {refreshMutation.isPending ? 'Refreshing...' : 'Add/Refresh'}
                    </button>
                    <button
                      onClick={handleTrailerClick}
                      className="btn btn-success"
                      style={{ fontSize: '11px', padding: '5px 10px', width: '100%', textAlign: 'center', backgroundColor: '#10b981', borderColor: '#10b981' }}
                    >
                      <i className="fab fa-youtube" style={{ marginRight: '4px' }}></i>
                      Trailer
                    </button>
                  </div>
                </div>
                <div className="imdb-info">
                  <div style={{ padding: '20px', textAlign: 'center', color: '#9ca3af' }}>
                    <div>Loading IMDB information...</div>
                    {imdbIdForQuery && (
                      <div style={{ marginTop: '10px', fontSize: '12px', opacity: 0.7 }}>
                        Fetching data for: {imdbIdForQuery}
                      </div>
                    )}
                    {!imdbIdForQuery && (
                      <div style={{ marginTop: '10px', fontSize: '12px', color: '#ef4444' }}>
                        No IMDB ID available
                      </div>
                    )}
                  </div>
                </div>
              </div>
            </div>
          </div>
        )}
        {imdbQuery.isError && (
          <div className="imdb-section">
            <div style={{ padding: '20px', textAlign: 'center', color: '#ef4444' }}>
              Failed to load IMDB information. {imdbQuery.error instanceof Error ? imdbQuery.error.message : 'Unknown error'}
            </div>
          </div>
        )}
        {imdbData && (
          <div className="imdb-section">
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
                  {/* Buttons under image - vertical stack */}
                  <div style={{ 
                    display: 'flex', 
                    flexDirection: 'column', 
                    gap: '0.4rem', 
                    marginTop: '0.75rem',
                    width: '100%'
                  }}>
                    {itemDetails.imdbId && (
                      <a 
                        href={`https://www.imdb.com/title/${itemDetails.imdbId}`} 
                        target="_blank" 
                        rel="noreferrer"
                        className="btn btn-primary"
                        style={{ fontSize: '11px', padding: '5px 10px', width: '100%', textAlign: 'center' }}
                      >
                        <i className="fab fa-imdb" style={{ marginRight: '4px' }}></i>
                        View on IMDB
                      </a>
                    )}
                    {itemDetails.tmdbId && (
                      <a 
                        href={`https://www.themoviedb.org/${itemDetails.type}/${itemDetails.tmdbId}`} 
                        target="_blank" 
                        rel="noreferrer"
                        className="btn btn-primary"
                        style={{ fontSize: '11px', padding: '5px 10px', width: '100%', textAlign: 'center' }}
                      >
                        <i className="fas fa-film" style={{ marginRight: '4px' }}></i>
                        View on TMDB
                      </a>
                    )}
                    <button
                      onClick={() => {
                        const searchQuery = itemDetails.imdbId.replace(/:/g, '_')
                        navigate('/database', { 
                          state: { 
                            prefillSearch: searchQuery,
                            prefillType: itemDetails.type
                          } 
                        })
                      }}
                      className="btn btn-primary"
                      style={{ fontSize: '11px', padding: '5px 10px', width: '100%', textAlign: 'center' }}
                    >
                      <i className="fas fa-database" style={{ marginRight: '4px' }}></i>
                      View in DB
                    </button>
                    <button
                      onClick={handleRefresh}
                      disabled={refreshMutation.isPending}
                      className="btn btn-primary"
                      style={{ fontSize: '11px', padding: '5px 10px', width: '100%', textAlign: 'center' }}
                    >
                      <i className={`fas ${refreshMutation.isPending ? 'fa-spinner fa-spin' : 'fa-sync-alt'}`} style={{ marginRight: '4px' }}></i>
                      {refreshMutation.isPending ? 'Refreshing...' : 'Add/Refresh'}
                    </button>
                    <button
                      onClick={handleTrailerClick}
                      className="btn btn-success"
                      style={{ fontSize: '11px', padding: '5px 10px', width: '100%', textAlign: 'center', backgroundColor: '#10b981', borderColor: '#10b981' }}
                    >
                      <i className="fab fa-youtube" style={{ marginRight: '4px' }}></i>
                      Trailer
                    </button>
                  </div>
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
                  {imdbData.Writer && imdbData.Writer !== 'N/A' && (
                    <div className="imdb-writer">
                      <strong>Writer:</strong> {imdbData.Writer}
                    </div>
                  )}
                  {imdbData.Language && imdbData.Language !== 'N/A' && (
                    <div className="imdb-language">
                      <strong>Language:</strong> {imdbData.Language}
                    </div>
                  )}
                  {imdbData.Country && imdbData.Country !== 'N/A' && (
                    <div className="imdb-country">
                      <strong>Country:</strong> {imdbData.Country}
                    </div>
                  )}
                  {imdbData.Awards && imdbData.Awards !== 'N/A' && (
                    <div className="imdb-awards">
                      <strong>Awards:</strong> {imdbData.Awards}
                    </div>
                  )}
                  {imdbData.Metascore && imdbData.Metascore !== 'N/A' && (
                    <div className="imdb-metascore">
                      <strong>Metascore:</strong> {imdbData.Metascore}
                    </div>
                  )}
                  {imdbData.Ratings && imdbData.Ratings.length > 0 && (
                    <div className="imdb-ratings">
                      <strong>Ratings:</strong>
                      <div style={{ marginTop: '0.5rem', display: 'flex', flexDirection: 'column', gap: '0.25rem' }}>
                        {imdbData.Ratings.map((rating, idx) => (
                          <span key={idx} style={{ fontSize: '0.9rem' }}>
                            {rating.Source}: {rating.Value}
                          </span>
                        ))}
                      </div>
                    </div>
                  )}
                </div>
              </div>
            </div>
          </div>
        )}

        {/* Trailer Player */}
        {showTrailer && (
          <div className="trailer-section" style={{ marginTop: '20px' }}>
            <div style={{ display: 'flex', justifyContent: 'space-between', alignItems: 'center', marginBottom: '12px' }}>
              <h3 style={{ margin: 0, color: '#e2e8f0', fontSize: '18px' }}>Trailer</h3>
              <button
                onClick={() => {
                  setShowTrailer(false)
                  setTrailerVideoId(null)
                }}
                className="btn btn-sm btn-secondary"
                style={{ 
                  padding: '4px 8px', 
                  fontSize: '12px',
                  background: 'rgba(31, 41, 55, 0.8)',
                  border: '1px solid #374151',
                  borderRadius: '4px',
                  cursor: 'pointer'
                }}
              >
                ✕ Close
              </button>
            </div>
            {trailerVideoId ? (
              <div style={{ position: 'relative', paddingBottom: '56.25%', height: 0, overflow: 'hidden', borderRadius: '8px' }}>
                <iframe
                  src={`https://www.youtube.com/embed/${trailerVideoId}?autoplay=1&rel=0`}
                  style={{
                    position: 'absolute',
                    top: 0,
                    left: 0,
                    width: '100%',
                    height: '100%',
                    border: 'none',
                    borderRadius: '8px'
                  }}
                  allow="accelerometer; autoplay; clipboard-write; encrypted-media; gyroscope; picture-in-picture"
                  allowFullScreen
                  title="Trailer"
                />
              </div>
            ) : (
              <div style={{ 
                padding: '40px', 
                textAlign: 'center', 
                background: 'rgba(31, 41, 55, 0.5)',
                borderRadius: '8px',
                border: '1px solid #374151'
              }}>
                <p style={{ color: '#94a3b8', marginBottom: '16px' }}>Searching for trailer...</p>
                <a
                  href={`https://www.youtube.com/results?search_query=${encodeURIComponent(imdbData?.Year ? `${itemDetails?.title} ${imdbData.Year.split('-')[0]} trailer` : `${itemDetails?.title} trailer`)}`}
                  target="_blank"
                  rel="noopener noreferrer"
                  className="btn btn-success"
                  style={{ 
                    fontSize: '12px', 
                    padding: '8px 16px',
                    backgroundColor: '#10b981',
                    borderColor: '#10b981',
                    textDecoration: 'none',
                    display: 'inline-block'
                  }}
                >
                  Open YouTube Search
                </a>
              </div>
            )}
          </div>
        )}

      </div>
    </div>
  )
}

export default ItemDetailsPage
