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

interface TMDBDetails {
  id: number
  title?: string
  name?: string
  overview: string
  release_date?: string
  first_air_date?: string
  poster_path?: string
  backdrop_path?: string
  vote_average: number
  vote_count: number
  genres: Array<{ id: number; name: string }>
  runtime?: number
  episode_run_time?: number[]
  production_countries?: Array<{ iso_3166_1: string; name: string }>
  spoken_languages?: Array<{ iso_639_1: string; name: string }>
  credits?: {
    cast?: Array<{ name: string; character?: string }>
    crew?: Array<{ name: string; job?: string }>
  }
}

const ItemDetailsPage: React.FC = () => {
  const navigate = useNavigate()
  const [searchParams] = useSearchParams()
  const [itemDetails, setItemDetails] = useState<ItemDetails | null>(null)
  const [tmdbData, setTmdbData] = useState<TMDBDetails | null>(null)
  const [loading, setLoading] = useState(true)
  const [error, setError] = useState<string | null>(null)
  const [showNotification, setShowNotification] = useState<{type: 'success' | 'error', message: string} | null>(null)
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
      
      const response = await api.post('/api/cache/refresh', {
        imdb_id: item.imdb_id,
        title: item.title,
        content_type: item.type === 'series' ? 'series' : 'movie'
      })
      return response.data
    },
    onSuccess: () => {
      setShowNotification({ type: 'success', message: 'Refreshing torrents from indexers...' })
    },
    onError: () => {
      setShowNotification({ type: 'error', message: 'Failed to refresh torrents' })
    }
  })

  useEffect(() => {
    const loadItemDetails = async () => {
      setLoading(true)
      setError(null)
      
      try {
        const title = searchParams.get('title')
        const imdbId = searchParams.get('imdbId')
        const type = searchParams.get('type') as 'movie' | 'series'
        let tmdbId = searchParams.get('tmdbId')

        if (!title || !imdbId || !type) {
          setError('Missing required parameters')
          setItemDetails(null)
          setLoading(false)
          return
        }

        // Try to get additional metadata (TMDB ID, poster) from cache using IMDB ID if not provided in URL
        let cachePoster: string | undefined = undefined
        const urlPoster = searchParams.get('poster')
        if ((!tmdbId || !urlPoster) && imdbId) {
          try {
            const searchResponse = await api.get('/api/cache/content', {
              params: {
                search: imdbId,
                type: type,
                page: 1,
                limit: 1
              }
            })
            const items = searchResponse.data?.data?.content || []
            if (items.length > 0) {
              // Extract TMDB ID if not already set
              if (!tmdbId && items[0].tmdb_id) {
                tmdbId = items[0].tmdb_id.toString()
              }
              // Extract poster URL if not already set
              if (!urlPoster && items[0].poster_url) {
                cachePoster = items[0].poster_url
              }
            }
          } catch (searchErr) {
            // If lookup fails, that's okay - we'll try without additional metadata
          }
        }

        setItemDetails({
          title: decodeURIComponent(title),
          imdbId,
          type,
          tmdbId: tmdbId ? parseInt(tmdbId) : undefined,
          poster: urlPoster || cachePoster || undefined
        })
        setError(null)

      } catch (err) {
        setError('Failed to load item details')
        setItemDetails(null)
      } finally {
        setLoading(false)
      }
    }

    loadItemDetails()
  }, [searchParams])

  // Use React Query for TMDB data with caching
  const tmdbQuery = useQuery<TMDBDetails | null>({
    queryKey: ['tmdb-details', itemDetails?.tmdbId, itemDetails?.imdbId, itemDetails?.type],
    queryFn: async (): Promise<TMDBDetails | null> => {
      // Try direct TMDB ID lookup first
      if (itemDetails?.tmdbId && itemDetails?.type) {
        try {
          const tmdbType = itemDetails.type === 'series' ? 'tv' : 'movie'
          const response = await api.get(`/api/tmdb/${tmdbType}/${itemDetails.tmdbId}`)
          return response.data
        } catch (error: any) {
          // Fall through to IMDB ID lookup
        }
      }
      
      // Fallback: Try IMDB ID lookup
      if (itemDetails?.imdbId && itemDetails?.type) {
        try {
          const response = await api.get(`/api/tmdb/find?imdb_id=${itemDetails.imdbId}&type=${itemDetails.type}`)
          return response.data
        } catch (error: any) {
          return null
        }
      }
      
      return null
    },
    enabled: !!(itemDetails?.tmdbId || itemDetails?.imdbId) && !!itemDetails?.type,
    staleTime: 24 * 60 * 60 * 1000, // Cache TMDB data for 24 hours
    gcTime: 7 * 24 * 60 * 60 * 1000, // Keep in cache for 7 days
    retry: 1, // Retry only once
    retryDelay: 2000, // Wait 2 seconds between retries
  })

  // Update TMDB data state when query completes
  useEffect(() => {
    if (tmdbQuery.data) {
      setTmdbData(tmdbQuery.data)
      // Also update itemDetails.tmdbId if it wasn't set initially (e.g., from database page)
      // This ensures the TMDB ID is available for trailer loading and other operations
      if (tmdbQuery.data.id) {
        setItemDetails(prev => {
          if (prev && !prev.tmdbId) {
            return {
              ...prev,
              tmdbId: tmdbQuery.data!.id
            }
          }
          return prev
        })
      }
    }
  }, [tmdbQuery.data])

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
      // If we don't have tmdbId but tmdbQuery is loading, wait briefly for it
      // This ensures we use the fast TMDB API path when possible (especially from database page)
      if (!itemDetails.tmdbId && tmdbQuery.isLoading && !tmdbQuery.data) {
        // Wait up to 1.5 seconds for the query to complete
        let waited = 0
        while (tmdbQuery.isLoading && !tmdbQuery.data && waited < 1500) {
          await new Promise(resolve => setTimeout(resolve, 100))
          waited += 100
        }
      }
      
      // Get TMDB ID from itemDetails or from tmdbQuery (which may have fetched it by IMDB ID)
      // This is especially important when opening from database page where tmdbId might not be in URL
      const tmdbId = itemDetails.tmdbId || tmdbQuery.data?.id
      
      // First, try to get trailer from TMDB API (like IMDB and TMDB do)
      if (tmdbId) {
        try {
          // Call backend endpoint to get TMDB videos
          const response = await api.get(`/api/tmdb/videos/${tmdbId}`, { type: itemDetails.type })
          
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
          // TMDB API not available, falling back to YouTube search
        }
      }
      
      // Fallback: Use YouTube search if TMDB doesn't have trailer
      // Include year if available from TMDB data for better search accuracy
      const year = tmdbData?.release_date || tmdbData?.first_air_date 
        ? new Date(tmdbData.release_date || tmdbData.first_air_date || '').getFullYear() 
        : null
      const searchQuery = year 
        ? `${itemDetails.title} ${year} trailer`
        : `${itemDetails.title} trailer`
      
      // Use backend endpoint to avoid CORS issues
      const response = await api.get('/api/youtube/trailer', { q: searchQuery })
      if (response.data && response.data.videoId) {
        setTrailerVideoId(response.data.videoId)
      } else {
        setTrailerVideoId(null)
      }
    } catch (error) {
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
        <button 
          onClick={() => {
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
          className="btn btn-primary"
        >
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
        {/* TMDB Information Section - Show when we have TMDB data */}
        {tmdbData && (
          <div className="imdb-section">
            <div className="imdb-content">
              <div className="imdb-header">
                <div className="imdb-poster">
                  {tmdbData.poster_path ? (
                    <img src={`https://image.tmdb.org/t/p/w500${tmdbData.poster_path}`} alt={tmdbData.title || tmdbData.name} />
                  ) : itemDetails.poster ? (
                    <img src={itemDetails.poster} alt={itemDetails.title} />
                  ) : (
                    <div className="no-poster">
                      <span>{itemDetails.type === 'series' ? '📺' : '🎬'}</span>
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
                  <h3>{tmdbData.title || tmdbData.name}</h3>
                  <div className="imdb-meta">
                    {(tmdbData.release_date || tmdbData.first_air_date) && (
                      <span className="imdb-year">
                        {new Date(tmdbData.release_date || tmdbData.first_air_date || '').getFullYear()}
                      </span>
                    )}
                    {(tmdbData.runtime || (tmdbData.episode_run_time && tmdbData.episode_run_time.length > 0)) && (
                      <span className="imdb-runtime">
                        {tmdbData.runtime || tmdbData.episode_run_time?.[0]} min
                      </span>
                    )}
                    <span className="imdb-rating">⭐ {tmdbData.vote_average?.toFixed(1)}/10</span>
                    <span className="imdb-votes">({tmdbData.vote_count} votes)</span>
                  </div>
                  {tmdbData.genres && tmdbData.genres.length > 0 && (
                    <div className="imdb-genres">
                      {tmdbData.genres.map(g => g.name).join(', ')}
                    </div>
                  )}
                  {tmdbData.credits?.crew && (
                    <>
                      {tmdbData.credits.crew.filter((c: any) => c.job === 'Director').length > 0 && (
                        <div className="imdb-director">
                          <strong>Director:</strong> {tmdbData.credits.crew.filter((c: any) => c.job === 'Director').map((c: any) => c.name).join(', ')}
                        </div>
                      )}
                      {tmdbData.credits.crew.filter((c: any) => c.job === 'Writer' || c.job === 'Screenplay').length > 0 && (
                        <div className="imdb-writer">
                          <strong>Writer:</strong> {tmdbData.credits.crew.filter((c: any) => c.job === 'Writer' || c.job === 'Screenplay').slice(0, 3).map((c: any) => c.name).join(', ')}
                        </div>
                      )}
                    </>
                  )}
                  {tmdbData.credits?.cast && tmdbData.credits.cast.length > 0 && (
                    <div className="imdb-actors">
                      <strong>Cast:</strong> {tmdbData.credits.cast.slice(0, 5).map((c: any) => c.name).join(', ')}
                    </div>
                  )}
                  {tmdbData.overview && (
                    <div className="imdb-plot">
                      <strong>Overview:</strong> {tmdbData.overview}
                    </div>
                  )}
                  {tmdbData.spoken_languages && tmdbData.spoken_languages.length > 0 && (
                    <div className="imdb-language">
                      <strong>Language:</strong> {tmdbData.spoken_languages.map((l: any) => l.name).join(', ')}
                    </div>
                  )}
                  {tmdbData.production_countries && tmdbData.production_countries.length > 0 && (
                    <div className="imdb-country">
                      <strong>Country:</strong> {tmdbData.production_countries.map((c: any) => c.name).join(', ')}
                    </div>
                  )}
                </div>
              </div>
            </div>
          </div>
        )}
        
        {/* Loading state when fetching TMDB data */}
        {tmdbQuery.isLoading && !tmdbData && (
          <div className="imdb-section">
            <div className="imdb-content">
              <div className="imdb-header">
                <div className="imdb-poster">
                  <div className="no-poster" style={{ display: 'flex', alignItems: 'center', justifyContent: 'center', minHeight: '300px' }}>
                    <span style={{ fontSize: '48px' }}>{itemDetails.type === 'series' ? '📺' : '🎬'}</span>
                  </div>
                </div>
                <div className="imdb-info">
                  <div style={{ padding: '20px', textAlign: 'center', color: '#9ca3af' }}>
                    <div>Loading information...</div>
                    <div style={{ marginTop: '10px', fontSize: '12px', opacity: 0.7 }}>
                      {itemDetails.tmdbId ? `Fetching TMDB data for: ${itemDetails.tmdbId}` : `Looking up via IMDB ID: ${itemDetails.imdbId}`}
                    </div>
                  </div>
                </div>
              </div>
            </div>
          </div>
        )}
        
        {/* Error state */}
        {tmdbQuery.isError && !tmdbData && (
          <div className="imdb-section">
            <div style={{ padding: '20px', textAlign: 'center', color: '#ef4444' }}>
              Failed to load information. {tmdbQuery.error instanceof Error ? tmdbQuery.error.message : 'Unknown error'}
            </div>
          </div>
        )}
        
        {/* Fallback UI when no TMDB data could be loaded */}
        {!tmdbQuery.isLoading && !tmdbData && !tmdbQuery.isError && (
          <div className="imdb-section">
            <div className="imdb-content">
              {!itemDetails?.tmdbId && itemDetails?.imdbId && !tmdbQuery.isLoading && (
                <div style={{ padding: '16px', marginBottom: '16px', backgroundColor: '#374151', borderRadius: '8px', textAlign: 'center' }}>
                  <p style={{ color: '#3b82f6', margin: 0, fontSize: '14px' }}>
                    ℹ️ Looking up metadata using IMDB ID: {itemDetails.imdbId}
                  </p>
                  <p style={{ color: '#9ca3af', margin: '8px 0 0 0', fontSize: '12px' }}>
                    Searching TMDB database...
                  </p>
                </div>
              )}
              {!itemDetails?.tmdbId && !itemDetails?.imdbId && (
                <div style={{ padding: '16px', marginBottom: '16px', backgroundColor: '#374151', borderRadius: '8px', textAlign: 'center' }}>
                  <p style={{ color: '#fbbf24', margin: 0, fontSize: '14px' }}>
                    ⚠️ Limited information available - No TMDB or IMDB ID found
                  </p>
                  <p style={{ color: '#9ca3af', margin: '8px 0 0 0', fontSize: '12px' }}>
                    Try using the Add/Refresh button below to fetch complete metadata
                  </p>
                </div>
              )}
              <div className="imdb-header">
                <div className="imdb-poster">
                  {itemDetails.poster ? (
                    <img src={itemDetails.poster} alt={itemDetails.title} />
                  ) : (
                    <div className="no-poster" style={{ display: 'flex', alignItems: 'center', justifyContent: 'center', minHeight: '300px' }}>
                      <span style={{ fontSize: '48px' }}>{itemDetails.type === 'series' ? '📺' : '🎬'}</span>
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
                  <h3>{itemDetails.title}</h3>
                  <div className="imdb-meta">
                    <span className="imdb-type">{itemDetails.type === 'series' ? 'TV Series' : 'Movie'}</span>
                  </div>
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
                  href={`https://www.youtube.com/results?search_query=${encodeURIComponent(tmdbData?.release_date || tmdbData?.first_air_date ? `${itemDetails?.title} ${new Date(tmdbData.release_date || tmdbData.first_air_date || '').getFullYear()} trailer` : `${itemDetails?.title} trailer`)}`}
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
