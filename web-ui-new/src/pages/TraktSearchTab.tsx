import React, { useState, useEffect } from 'react'
import { useNavigate, useSearchParams } from 'react-router-dom'
import { useQuery, useMutation } from '@tanstack/react-query'
import api from '../services/api'
import { useNotifications } from '../components/NotificationProvider'
import { TraktResult, TraktSearchResponse } from '../types'

export default function TraktSearchTab() {
  const { showNotification } = useNotifications()
  const navigate = useNavigate()
  const [searchParams] = useSearchParams()
  const [mode, setMode] = useState<'search' | 'trending' | 'anticipated'>('search')
  const [query, setQuery] = useState('')
  const [submittedQuery, setSubmittedQuery] = useState('')
  const [contentType, setContentType] = useState<'movie' | 'series'>('movie')
  const [page, setPage] = useState(1)
  const [selectedItems, setSelectedItems] = useState<Set<string>>(new Set())

  // Restore mode from URL parameters when returning from details page
  useEffect(() => {
    const urlMode = searchParams.get('mode')
    if (urlMode && ['search', 'trending', 'anticipated'].includes(urlMode)) {
      setMode(urlMode as 'search' | 'trending' | 'anticipated')
      // Clean up the URL by removing the mode parameter
      if (urlMode !== 'search') {
        const newSearchParams = new URLSearchParams(searchParams)
        newSearchParams.delete('mode')
        const newUrl = newSearchParams.toString() ? `/?${newSearchParams.toString()}` : '/'
        navigate(newUrl, { replace: true })
      }
    }
  }, [searchParams, navigate])
  const [showFilters, setShowFilters] = useState(false)
  
  // Advanced filters
  const [years, setYears] = useState('')
  const [genres, setGenres] = useState('')
  const [languages, setLanguages] = useState('')
  const [ratings, setRatings] = useState('')
  
  // Auto-search when filters change (for filtered discovery)
  useEffect(() => {
    if (mode === 'search' && !submittedQuery) {
      const hasFilters = years.trim() || genres.trim() || languages.trim() || ratings.trim()
      if (hasFilters) {
        setSubmittedQuery('') // Trigger search with empty query but filters
        setPage(1)
      }
    }
  }, [mode, years, genres, languages, ratings, submittedQuery])

  // Reset page when search parameters change
  useEffect(() => {
    setPage(1)
  }, [submittedQuery, contentType, years, genres, languages, ratings])
  
  // Modal state for cached content
  const [cachedContentModal, setCachedContentModal] = useState<{
    isOpen: boolean
    title: string
    imdbId: string
    type: string
    torrents?: any[]
    episodes?: any[]
    totalEpisodes?: number
  }>({
    isOpen: false,
    title: '',
    imdbId: '',
    type: ''
  })

  // State for episode details modal
  const [selectedEpisode, setSelectedEpisode] = useState<any>(null)
  const [showEpisodeModal, setShowEpisodeModal] = useState(false)

  
  // Helper function to format bytes
  const formatBytes = (bytes: number): string => {
    if (bytes === 0) return '0 Bytes'
    const k = 1024
    const sizes = ['Bytes', 'KB', 'MB', 'GB', 'TB']
    const i = Math.floor(Math.log(bytes) / Math.log(k))
    return parseFloat((bytes / Math.pow(k, i)).toFixed(2)) + ' ' + sizes[i]
  }

  const searchQuery = useQuery({
    queryKey: mode === 'search'
      ? ['trakt-search-tab', mode, submittedQuery, contentType, page, years, genres, languages, ratings]
      : ['trakt-search-tab', mode, submittedQuery, contentType, page],
    enabled: true, // Always enabled to show popular content by default
    queryFn: async () => {
      try {
        const searchParams: any = {
          query: submittedQuery,
          type: contentType,
          page,
          limit: 312, // Fetch 312 total items (6 × 52)
        }
        
        // Add filter parameters for search mode (Trakt API doesn't support filters for trending/popular/anticipated)
        if (mode === 'search') {
          if (years.trim()) searchParams.years = years.trim()
          if (genres.trim()) searchParams.genres = genres.trim()
          if (languages.trim()) searchParams.languages = languages.trim()
          if (ratings.trim()) searchParams.ratings = ratings.trim()
        }
        
        let res
        if (mode === 'trending') {
          // Trending endpoint only accepts type and limit
          // Convert singular to plural for backend compatibility
          const trendingParams = {
            type: contentType === 'movie' ? 'movies' : 'shows',
            limit: searchParams.limit
          }
          res = await api.get('/trakt/trending', trendingParams)
        } else if (mode === 'anticipated') {
          // Anticipated endpoint only accepts type and limit
          // Convert singular to plural for backend compatibility
          const anticipatedParams = {
            type: contentType === 'movie' ? 'movies' : 'shows',
            limit: searchParams.limit
          }
          res = await api.get('/trakt/anticipated', anticipatedParams)
        } else {
          // Search mode - use the unified search endpoint
          res = await api.traktSearch(searchParams)
        }
        
        // Handle different response formats from different endpoints
        if (res.data) {
          let items = []
          
          // For trending/popular/anticipated endpoints, data is in movies/shows property
          if (res.data.movies) {
            items = res.data.movies
          } else if (res.data.shows) {
            items = res.data.shows
          } else if (res.data.items) {
            // For search endpoint, data is in items property
            items = res.data.items
          }
          
          // Transform the data to match expected format
          const transformedItems = items.map((item: any) => {
            const tmdbId = item.ids?.tmdb || item.tmdb_id
            // Better type detection - check for show-specific fields
            const isShow = res.data.type?.includes('show') || item.type === 'series' || 
                          item.first_aired || item.airs || item.network || item.status
            
            // Store TMDB ID for potential image fetching
            const poster = item.poster
            const fanart = item.fanart
            
            // Cache status is available in item.has_cache and item.cache_stats
            
            return {
              title: item.title,
              type: isShow ? 'series' : 'movie',
              imdb_id: item.ids?.imdb || item.imdb_id,
              year: item.year,
              has_cache: item.has_cache || false,
              overview: item.overview,
              runtime: item.runtime,
              language: item.language,
              genres: item.genres,
              rating: item.rating,
              languages: item.languages,
              poster: poster,
              slug: item.slug,
              trakt_id: item.ids?.trakt || item.trakt_id,
              tmdb_id: tmdbId,
              tvdb_id: item.ids?.tvdb || item.tvdb_id,
              certification: item.certification,
              network: item.network,
              status: item.status,
              first_aired: item.first_aired,
              released: item.released,
              fanart: fanart,
              country: item.country,
              cache_status: item.cache_status,
              cache_stats: (item as any).cache_stats, // Preserve cache stats
            }
          })
          
          return { items: transformedItems }
        }
        
        return { items: [] }
      } catch (error) {
        console.error('Trakt search failed:', error)
        showNotification('error', 'Failed to search Trakt. Please try again.')
        return { items: [] }
      }
    },
  })

  const cacheMutation = useMutation({
    mutationFn: async (item: TraktResult) => {
      if (!item.imdb_id) {
        throw new Error(`Missing IMDB ID for ${item.title}`)
      }
      const body = {
        imdb_id: item.imdb_id,
        title: item.title,
        content_type: item.type === 'series' ? 'series' : 'movie',
        year: item.year,
      }
      const result = await api.post('/api/cache/request', body)
      return result
    },
    onSuccess: () => {
      showNotification('success', `Submitted cache request successfully`)
      setSelectedItems(new Set())
    },
    onError: (error: any) => {
      const message = error?.response?.data?.error || error?.message || 'Failed to submit cache request'
      showNotification('error', message)
    },
  })

  const handleSearchSubmit = (e: React.FormEvent) => {
    e.preventDefault()
    if (mode !== 'search') {
      setSubmittedQuery('')
      setPage(1)
      searchQuery.refetch()
      return
    }

    const trimmed = query.trim()
    
    // For search mode, allow empty query if filters are provided (filtered discovery)
    if (mode === 'search') {
      const hasFilters = years.trim() || genres.trim() || languages.trim() || ratings.trim()
      if (!trimmed && !hasFilters) {
        showNotification('error', 'Enter a search term or apply filters')
        return
      }
    } else if (!trimmed) {
      showNotification('error', 'Enter a search term first')
      return
    }
    
    setSubmittedQuery(trimmed)
    setPage(1)
  }

  const toggleSelection = (item: TraktResult) => {
    const key = `${item.type}:${item.imdb_id || item.title}`
    const newSelected = new Set(selectedItems)
    if (newSelected.has(key)) {
      newSelected.delete(key)
    } else {
      newSelected.add(key)
    }
    setSelectedItems(newSelected)
  }

  const bulkCacheMutation = useMutation({
    mutationFn: async (items: TraktResult[]) => {
      const results = []
      for (const item of items) {
        if (!item.imdb_id) {
          throw new Error(`Missing IMDB ID for ${item.title}`)
        }
        const body = {
          imdb_id: item.imdb_id,
          title: item.title,
          content_type: item.type === 'series' ? 'series' : 'movie',
          year: item.year,
        }
        const result = await api.post('/api/cache/request', body)
        results.push(result)
      }
      return results.length
    },
    onSuccess: (count) => {
      showNotification('success', `Submitted cache request for ${count} item(s)`)
      setSelectedItems(new Set())
    },
    onError: (error: any) => {
      const message = error?.response?.data?.error || error?.message || 'Failed to submit cache request'
      showNotification('error', message)
    },
  })

  const handleBulkCache = () => {
    const items = getResults().filter((item) => 
      item.imdb_id && selectedItems.has(`${item.type}:${item.imdb_id || item.title}`)
    )
    if (items.length === 0) {
      showNotification('error', 'No items selected or missing IMDB IDs')
      return
    }
    bulkCacheMutation.mutate(items)
  }

  const showCachedContent = async (item: TraktResult) => {
    if (!item.imdb_id) {
      showNotification('error', 'No IMDB ID available for this item')
      return
    }

    try {
      // Construct the cache key that matches what's stored in the database
      const cacheKey = `${item.type}_${item.imdb_id}`
      
      // Try to get cached content details
      const response = await api.get(`/api/cache/content/${encodeURIComponent(cacheKey)}`)
      
      
      if (response.data && response.data.data && response.data.data.torrents) {
        // For movies - open modal with cached content
        setCachedContentModal({
          isOpen: true,
          title: item.title,
          imdbId: item.imdb_id,
          type: item.type,
          torrents: response.data.data.torrents
        })
      } else if (response.data && response.data.episodes) {
        // For series - open modal with episode summary
        setCachedContentModal({
          isOpen: true,
          title: item.title,
          imdbId: item.imdb_id,
          type: item.type,
          episodes: response.data.episodes,
          totalEpisodes: response.data.episodes.length
        })
      } else {
        showNotification('error', 'No cached content found for this item')
      }
    } catch (error) {
      console.error('Failed to get cached content:', error)
      showNotification('error', 'Failed to load cached content')
    }
  }


  const selectAllVisible = () => {
    const allKeys = getResults()
      .filter(item => item.imdb_id)
      .map(item => `${item.type}:${item.imdb_id || item.title}`)
    setSelectedItems(new Set(allKeys))
  }

  const clearSelection = () => {
    setSelectedItems(new Set())
  }

  const handleEpisodeClick = (episode: any) => {
    setSelectedEpisode(episode)
    setShowEpisodeModal(true)
  }

  const closeEpisodeModal = () => {
    setShowEpisodeModal(false)
    setSelectedEpisode(null)
  }

  const getResults = (): TraktResult[] => {
    const data = searchQuery.data as TraktSearchResponse | undefined
    const allItems = data?.items || []
    
    // Client-side pagination: show 52 items per page from the 300 fetched items
    const itemsPerPage = 52
    const startIndex = (page - 1) * itemsPerPage
    const endIndex = startIndex + itemsPerPage
    
    return allItems.slice(startIndex, endIndex)
  }

  const results = getResults()
  const movies = results.filter(item => item.type === 'movie')
  const series = results.filter(item => item.type === 'series')

  const getCacheButtonText = (item: TraktResult) => {
    if (!item.has_cache) {
      return 'Pre-cache'
    }
    
    // For series, check if it's 100% complete
    if (item.type === 'series' && (item as any).cache_stats) {
      const stats = (item as any).cache_stats
      const percentage = stats.overall_coverage_percentage || 0
      if (percentage < 100) {
        return 'Pre-cache' // Still allow pre-caching if not 100% complete
      }
    }
    
    return 'Already Cached'
  }

  const getCacheButtonClass = (item: TraktResult) => {
    if (!item.has_cache) {
      return 'btn-success' // Green for pre-cache
    }
    
    // For series, check if it's 100% complete
    if (item.type === 'series' && (item as any).cache_stats) {
      const stats = (item as any).cache_stats
      const percentage = stats.overall_coverage_percentage || 0
      if (percentage < 100) {
        return 'btn-success' // Green for partial series (still can pre-cache)
      }
    }
    
    return 'btn-secondary' // Gray for fully cached
  }

  const getCacheStatusText = (item: TraktResult) => {
    // For series, check completion percentage
    if (item.type === 'series' && (item as any).cache_stats) {
      const stats = (item as any).cache_stats
      const percentage = stats.overall_coverage_percentage || 0
      if (percentage >= 100) {
        return '✅ Fully cached'
      } else {
        return '🔄 Partially cached'
      }
    }
    
    return '✅ Already cached'
  }

  const getCacheStatusClass = (item: TraktResult) => {
    // For series, check completion percentage
    if (item.type === 'series' && (item as any).cache_stats) {
      const stats = (item as any).cache_stats
      const percentage = stats.overall_coverage_percentage || 0
      if (percentage >= 100) {
        return 'full'
      } else {
        return 'partial'
      }
    }
    
    return 'full' // Default to full for movies
  }

  const renderItemCard = (item: TraktResult) => {
    const key = `${item.type}:${item.imdb_id || item.title}`
    const isSelected = selectedItems.has(key)
    
    const handleItemClick = (e: React.MouseEvent) => {
      // Don't trigger if clicking on buttons, checkboxes, or links
      if ((e.target as HTMLElement).closest('.item-actions') || 
          (e.target as HTMLElement).closest('.item-checkbox') ||
          (e.target as HTMLElement).tagName === 'BUTTON' ||
          (e.target as HTMLElement).tagName === 'A' ||
          (e.target as HTMLElement).tagName === 'INPUT') {
        return
      }
      
      if (item.imdb_id) {
        // Navigate to details page with item information
        const params = new URLSearchParams({
          title: encodeURIComponent(item.title),
          imdbId: item.imdb_id,
          type: item.type,
          mode: mode, // Include current mode (trending/popular/anticipated/search)
          ...(item.tmdb_id && { tmdbId: item.tmdb_id.toString() }),
          ...(item.poster && { poster: item.poster })
        })
        navigate(`/details?${params.toString()}`)
      }
    }
    
    return (
      <div 
        key={key} 
        className={`item-card ${isSelected ? 'selected' : ''} ${item.imdb_id ? 'clickable' : ''}`}
        onClick={handleItemClick}
      >
        <div className="item-poster">
          <TraktImage
            src={item.poster || null}
            tmdbId={item.tmdb_id || null}
            type={item.type as 'movie' | 'series'}
            alt={item.title}
            className="item-poster-img"
          />
        </div>
        <div className="item-content">
          <div className="item-header">
            <h3 className="item-title">{item.title}</h3>
            <label className="item-checkbox">
              <input
                type="checkbox"
                checked={isSelected}
                onChange={() => toggleSelection(item)}
              />
              <span className="checkmark"></span>
            </label>
          </div>
          <div className="item-meta">
            <span className="item-type">{item.type === 'series' ? 'Series' : 'Movie'}</span>
            {item.year && <span className="item-year">• {item.year}</span>}
            {item.runtime && <span className="item-runtime">• {item.runtime}m</span>}
            {item.language && <span className="item-language">• {item.language.toUpperCase()}</span>}
          </div>
          {item.genres && item.genres.length > 0 && (
            <div className="item-genres">{item.genres.join(', ')}</div>
          )}
          {item.overview && (
            <div className="item-overview">{item.overview}</div>
          )}
          <div className="item-actions">
            <button
              onClick={() => cacheMutation.mutate(item)}
              disabled={!item.imdb_id || cacheMutation.isPending}
              className={`btn btn-sm ${getCacheButtonClass(item)}`}
            >
              {getCacheButtonText(item)}
            </button>
            {item.has_cache && item.imdb_id && (
              <button
                onClick={() => showCachedContent(item)}
                className="btn btn-sm btn-info"
              >
                Show Cached
              </button>
            )}
          </div>
          {item.has_cache && (
            <div className={`cache-status ${getCacheStatusClass(item)}`}>
              {getCacheStatusText(item)}
              {(item as any).cache_stats && item.type === 'series' && (
                <div className="series-cache-details">
                  <span className="cache-episodes">
                    {(item as any).cache_stats.total_cached_episodes || 0}/{(item as any).cache_stats.total_available_episodes || 0} episodes
                  </span>
                  {(item as any).cache_stats.overall_coverage_percentage > 0 && (
                    <span className="cache-percentage">
                      ({(item as any).cache_stats.overall_coverage_percentage.toFixed(1)}% complete)
                    </span>
                  )}
                </div>
              )}
            </div>
          )}
        </div>
      </div>
    )
  }

  return (
    <div className="trakt-search-tab">
      <div className="tab-header">
        <h2>Trakt Discovery</h2>
        <p>Search and discover content from Trakt.tv</p>
      </div>

      {/* Search Controls */}
      <div className="search-controls">
        <div className="search-mode-selector">
          <button
            className={`mode-btn ${mode === 'search' ? 'active' : ''}`}
            onClick={() => setMode('search')}
          >
            🔍 Search
          </button>
          <button
            className={`mode-btn ${mode === 'trending' ? 'active' : ''}`}
            onClick={() => setMode('trending')}
          >
            🔥 Trending
          </button>
          <button
            className={`mode-btn ${mode === 'anticipated' ? 'active' : ''}`}
            onClick={() => setMode('anticipated')}
          >
            🎯 Anticipated
          </button>
        </div>

        <form onSubmit={handleSearchSubmit} className="search-form">
          <input
            type="text"
            placeholder={
              mode === 'search' 
                ? 'Search Trakt titles or use filters below for discovery...' 
                : 'Optional filter...'
            }
            value={query}
            onChange={(e) => setQuery(e.target.value)}
            disabled={mode !== 'search'}
            className="search-input"
          />
          <select
            value={contentType}
            onChange={(e) => setContentType(e.target.value as any)}
            className="content-type-select"
          >
            <option value="movie">Movies</option>
            <option value="series">Series</option>
          </select>
          <button type="submit" className="btn btn-primary" disabled={searchQuery.isFetching}>
            {searchQuery.isFetching ? 'Loading...' : 'Search'}
          </button>
        </form>

        <div className="filter-controls">
          <button
            className={`btn btn-sm ${showFilters ? 'btn-primary' : 'btn-secondary'}`}
            onClick={() => setShowFilters(!showFilters)}
            disabled={mode === 'trending' || mode === 'anticipated'}
          >
            🔧 Filters
          </button>
          <div className="bulk-actions">
            <button
              className="btn btn-sm btn-secondary"
              onClick={selectAllVisible}
              disabled={results.length === 0}
            >
              Select All
            </button>
            <button
              className="btn btn-sm btn-secondary"
              onClick={clearSelection}
              disabled={selectedItems.size === 0}
            >
              Clear Selection
            </button>
            <button
              className="btn btn-sm btn-success"
              onClick={handleBulkCache}
              disabled={selectedItems.size === 0 || bulkCacheMutation.isPending}
            >
              Cache Selected ({selectedItems.size})
            </button>
          </div>
        </div>

        {/* Advanced Filters */}
        {showFilters && mode === 'search' && (
          <div className="advanced-filters">
            <div className="discovery-notice">
                <p>🔍 Search mode: Enter a search term or use filters below to discover content by genre, year, language, or rating.</p>
                <div className="discovery-examples">
                  <p><strong>Popular genres:</strong> action, drama, comedy, thriller, sci-fi, horror, romance, adventure, fantasy, mystery</p>
                  <p><strong>Examples:</strong> Try "sci-fi" for science fiction, "2020-2023" for recent releases, or "en" for English content</p>
                </div>
              </div>
            <div className="filter-row">
              <label>Years:</label>
              <input
                type="text"
                placeholder="2020-2023 or 2023"
                value={years}
                onChange={(e) => setYears(e.target.value)}
                className="filter-input"
                disabled={mode !== 'search'}
              />
            </div>
            <div className="filter-row">
              <label>Genres:</label>
              <input
                type="text"
                placeholder="action,drama,comedy"
                value={genres}
                onChange={(e) => setGenres(e.target.value)}
                className="filter-input"
                disabled={mode !== 'search'}
              />
              <div className="genre-suggestions">
                <span className="genre-label">Popular:</span>
                {['action', 'comedy', 'drama', 'horror', 'science-fiction', 'thriller', 'romance', 'adventure', 'animation', 'documentary'].map(genre => (
                  <button
                    key={genre}
                    type="button"
                    className={`genre-tag ${genres.includes(genre) ? 'active' : ''}`}
                    onClick={() => {
                      if (mode === 'search') {
                        const currentGenres = genres.split(',').map(g => g.trim()).filter(g => g)
                        if (currentGenres.includes(genre)) {
                          // Remove genre if already selected
                          setGenres(currentGenres.filter(g => g !== genre).join(','))
                        } else {
                          // Add genre
                          setGenres([...currentGenres, genre].join(','))
                        }
                      }
                    }}
                    disabled={mode !== 'search'}
                  >
                    {genre.replace('-', ' ')}
                  </button>
                ))}
              </div>
            </div>
            <div className="filter-row">
              <label>Languages:</label>
              <input
                type="text"
                placeholder="en,es,fr"
                value={languages}
                onChange={(e) => setLanguages(e.target.value)}
                className="filter-input"
                disabled={mode !== 'search'}
              />
            </div>
            <div className="filter-row">
              <label>Min Rating:</label>
              <input
                type="text"
                placeholder="70 or 70-90"
                value={ratings}
                onChange={(e) => setRatings(e.target.value)}
                className="filter-input"
                disabled={mode !== 'search'}
              />
            </div>
          </div>
        )}
      </div>

      {/* Results */}
      {searchQuery.isLoading && (
        <div className="loading-state">
          <div className="loading-spinner"></div>
          <p>Loading results...</p>
        </div>
      )}

      {searchQuery.isError && (
        <div className="error-state">
          <p>Failed to load results. Please try again.</p>
        </div>
      )}

      {results.length > 0 && (
        <div className="results-section">
          {movies.length > 0 && (
            <div className="results-group">
              <h3 className="group-title">Movies ({movies.length})</h3>
              <div className="items-grid">
                {movies.map(renderItemCard)}
              </div>
            </div>
          )}

          {series.length > 0 && (
            <div className="results-group">
              <h3 className="group-title">Series ({series.length})</h3>
              <div className="items-grid">
                {series.map(renderItemCard)}
              </div>
            </div>
          )}

          {/* Pagination Controls */}
          {searchQuery.data && (
            <div className="pagination-section">
              <div className="pagination-info">
                <span>
                  Page {page} of {Math.ceil(((searchQuery.data as TraktSearchResponse).items?.length || 0) / 52)}
                  {` (${(searchQuery.data as TraktSearchResponse).items?.length || 0} total results)`}
                </span>
              </div>
              <div className="pagination-controls">
                <button
                  className="pagination-btn"
                  onClick={() => setPage(Math.max(1, page - 1))}
                  disabled={page <= 1 || searchQuery.isLoading}
                >
                  ← Previous
                </button>
                <span className="pagination-page">
                  {page}
                </span>
                <button
                  className="pagination-btn"
                  onClick={() => setPage(page + 1)}
                  disabled={
                    searchQuery.isLoading || 
                    page >= Math.ceil(((searchQuery.data as TraktSearchResponse).items?.length || 0) / 52)
                  }
                >
                  Next →
                </button>
              </div>
            </div>
          )}
        </div>
      )}

      {results.length === 0 && !searchQuery.isLoading && (submittedQuery || (mode === 'search' && (years.trim() || genres.trim() || languages.trim() || ratings.trim()))) && (
        <div className="empty-state">
          <p>
            {mode === 'search' && !submittedQuery && (years.trim() || genres.trim() || languages.trim() || ratings.trim())
              ? 'No results found with the current filters. Try adjusting your filter criteria.'
              : `No results found for "${submittedQuery}"`
            }
          </p>
        </div>
      )}

      {/* Cached Content Modal */}
      {cachedContentModal.isOpen && (
        <div className="modal-overlay" onClick={() => setCachedContentModal({...cachedContentModal, isOpen: false})}>
          <div className="modal-content" onClick={(e) => e.stopPropagation()}>
            <div className="modal-header">
              <h2>📦 Cached Content: {cachedContentModal.title}</h2>
              <button 
                className="modal-close"
                onClick={() => setCachedContentModal({...cachedContentModal, isOpen: false})}
              >
                ✕
              </button>
            </div>
            <div className="modal-body">
              {cachedContentModal.torrents ? (
                // Movie torrents
                <div className="modal-table-container">
                  <table className="modal-table">
                    <thead>
                      <tr>
                        <th>Title</th>
                        <th>Size</th>
                        <th>Seeds</th>
                        <th>Peers</th>
                        <th>Quality</th>
                        <th>Resolution</th>
                        <th>Codec</th>
                        <th>Audio</th>
                        <th>Indexer</th>
                      </tr>
                    </thead>
                    <tbody>
                      {cachedContentModal.torrents.map((torrent: any, index: number) => (
                        <tr key={index}>
                          <td className="torrent-title">{torrent.Torrent?.title || torrent.Torrent?.fileName || 'Unknown Title'}</td>
                          <td className="size">{formatBytes(torrent.Torrent?.size || 0)}</td>
                          <td className="seeds">{torrent.Torrent?.seeders || 0}</td>
                          <td>{torrent.Torrent?.Peers || 0}</td>
                          <td className="quality">{torrent.TitleInfo?.Quality || 'Unknown'}</td>
                          <td className="resolution">{torrent.TitleInfo?.Resolution || 'Unknown'}p</td>
                          <td className="codec">{torrent.TitleInfo?.Codec || 'Unknown'}</td>
                          <td className="audio">{torrent.TitleInfo?.Audio || 'Unknown'}</td>
                          <td className="indexer">{torrent.Torrent?.indexer || 'Unknown'}</td>
                        </tr>
                      ))}
                    </tbody>
                  </table>
                </div>
              ) : (
                // Series episodes table
                <div className="series-table-container">
                  <h3>📺 All Episodes ({cachedContentModal.totalEpisodes} episodes)</h3>
                  <div className="modal-table-container" style={{maxHeight: '400px', overflowY: 'auto'}}>
                    <table className="modal-table">
                      <thead>
                        <tr>
                          <th>Episode</th>
                          <th>Title</th>
                          <th>Torrents</th>
                          <th>Best Size</th>
                          <th>Best Seeds</th>
                          <th>Best Quality</th>
                          <th>Best Codec</th>
                        </tr>
                      </thead>
                      <tbody>
                        {cachedContentModal.episodes?.map((episode: any, index: number) => {
                          // Find the best torrent (highest seeders)
                          const bestTorrent = episode.torrents && episode.torrents.length > 0 
                            ? episode.torrents.reduce((best: any, current: any) => 
                                (current.Torrent?.seeders || 0) > (best.Torrent?.seeders || 0) ? current : best
                              )
                            : null
                          
                          return (
                            <tr key={index} onClick={() => handleEpisodeClick(episode)} style={{cursor: 'pointer'}}>
                              <td className="episode-number">
                                S{episode.season?.toString().padStart(2, '0')}E{episode.episode?.toString().padStart(2, '0')}
                              </td>
                              <td className="episode-title">
                                {episode.title || `Episode ${episode.episode}`}
                              </td>
                              <td className="torrent-count">
                                {episode.torrent_count || (episode.torrents ? episode.torrents.length : 0)}
                              </td>
                              <td className="best-size">
                                {bestTorrent ? formatBytes(bestTorrent.Torrent?.size || 0) : 'N/A'}
                              </td>
                              <td className="best-seeds">
                                {bestTorrent ? (bestTorrent.Torrent?.seeders || 0) : 'N/A'}
                              </td>
                              <td className="best-quality">
                                {bestTorrent ? (
                                  bestTorrent.TitleInfo?.Resolution ? 
                                    bestTorrent.TitleInfo.Resolution + 'p' : 
                                    bestTorrent.TitleInfo?.Quality || 'Unknown'
                                ) : 'N/A'}
                              </td>
                              <td className="best-codec">
                                {bestTorrent ? (bestTorrent.TitleInfo?.Codec || 'Unknown') : 'N/A'}
                              </td>
                            </tr>
                          )
                        })}
                      </tbody>
                    </table>
                  </div>
                </div>
              )}
            </div>
          </div>
        </div>
      )}

      {/* Episode Details Modal */}
      {showEpisodeModal && selectedEpisode && (
        <div className="modal-overlay" onClick={closeEpisodeModal}>
          <div className="modal-content" onClick={(e) => e.stopPropagation()}>
            <div className="modal-header">
              <h2>📦 Episode Details: {selectedEpisode.title}</h2>
              <button className="modal-close" onClick={closeEpisodeModal}>✕</button>
            </div>
            <div className="modal-body">
              {selectedEpisode.torrents && selectedEpisode.torrents.length > 0 ? (
                <div className="torrents-list">
                  <div className="modal-table-container">
                    <table className="modal-table">
                      <thead>
                        <tr>
                          <th>Title</th>
                          <th>Size</th>
                          <th>Seeds</th>
                          <th>Peers</th>
                          <th>Quality</th>
                          <th>Resolution</th>
                          <th>Codec</th>
                          <th>Audio</th>
                          <th>Indexer</th>
                        </tr>
                      </thead>
                      <tbody>
                        {selectedEpisode.torrents.map((torrent: any, index: number) => (
                          <tr key={index}>
                            <td className="torrent-title">{torrent.Torrent?.title || torrent.Torrent?.fileName || 'Unknown Title'}</td>
                            <td className="size">{formatBytes(torrent.Torrent?.size || 0)}</td>
                            <td className="seeds">{torrent.Torrent?.seeders || 0}</td>
                            <td>{torrent.Torrent?.Peers || 0}</td>
                            <td className="quality">{torrent.TitleInfo?.Quality || 'Unknown'}</td>
                            <td className="resolution">{torrent.TitleInfo?.Resolution || 'Unknown'}p</td>
                            <td className="codec">{torrent.TitleInfo?.Codec || 'Unknown'}</td>
                            <td className="audio">{torrent.TitleInfo?.Audio || 'Unknown'}</td>
                            <td className="indexer">{torrent.Torrent?.indexer || 'Unknown'}</td>
                          </tr>
                        ))}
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

// Custom image component that fetches TMDB images when needed
const TraktImage: React.FC<{
  src: string | null
  tmdbId: number | null
  type: 'movie' | 'series'
  alt: string
  className?: string
}> = ({ src, tmdbId, type, alt, className }) => {
  const [imageSrc, setImageSrc] = React.useState<string | null>(src)
  const [isLoading, setIsLoading] = React.useState(!src)
  const [hasError, setHasError] = React.useState(false)

  React.useEffect(() => {
    if (src) {
      setImageSrc(src)
      setIsLoading(false)
      setHasError(false)
      return
    }

    if (!tmdbId) {
      setIsLoading(false)
      setHasError(true)
      return
    }

    // Try to fetch images from TMDB (requires API key)
    const fetchTmdbImages = async () => {
      try {
        setIsLoading(true)
        // Note: TMDB API requires an API key, so this will likely fail
        const response = await (api as any).getTmdbImages(tmdbId, type === 'series' ? 'tv' : 'movie')
        
        if (response.data && response.data.posters && response.data.posters.length > 0) {
          const posterPath = response.data.posters[0].file_path
          const imageUrl = `https://image.tmdb.org/t/p/w500${posterPath}`
          setImageSrc(imageUrl)
          setHasError(false)
        } else {
          // No images available from TMDB, show placeholder
          setHasError(true)
        }
      } catch (error) {
        console.log('TMDB API not available (requires API key), using placeholder')
        setHasError(true)
      } finally {
        setIsLoading(false)
      }
    }

    fetchTmdbImages()
  }, [src, tmdbId, type])

  if (isLoading) {
    return (
      <div className={`${className} bg-gray-800 flex items-center justify-center`}>
        <div className="text-gray-400 text-sm">Loading...</div>
      </div>
    )
  }

  if (hasError || !imageSrc) {
    // Create a nice placeholder with gradient background
    const shortTitle = alt.length > 25 ? alt.substring(0, 22) + '...' : alt
    const gradientColor = type === 'series' ? 'from-blue-600 to-purple-600' : 'from-red-600 to-orange-600'
    
    return (
      <div className={`${className} bg-gradient-to-br ${gradientColor} flex flex-col items-center justify-center text-white`}>
        <div className="text-4xl mb-2">
          {type === 'series' ? '📺' : '🎬'}
        </div>
        <div className="text-sm font-medium text-center px-3 leading-tight">
          {shortTitle}
        </div>
      </div>
    )
  }

  return (
    <img
      src={imageSrc}
      alt={alt}
      className={className}
      onError={() => setHasError(true)}
    />
  )
}
