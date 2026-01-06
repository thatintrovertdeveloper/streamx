import React, { useState, useEffect, useRef, useMemo } from 'react'
import { useNavigate, useSearchParams } from 'react-router-dom'
import { useQuery, useMutation } from '@tanstack/react-query'
import api from '../services/api'
import { useNotifications } from '../components/NotificationProvider'
import { TraktResult, TraktSearchResponse } from '../types'
import { useKeyboardShortcuts } from '../hooks/useKeyboardShortcuts'
import LoadingSkeleton from '../components/LoadingSkeleton'

export default function TraktSearchTab() {
  const { showNotification } = useNotifications()
  const navigate = useNavigate()
  const [searchParams] = useSearchParams()
  const [mode, setMode] = useState<'search' | 'trending' | 'top_rated'>('search')
  const [query, setQuery] = useState('')
  const [submittedQuery, setSubmittedQuery] = useState('')
  const [contentType, setContentType] = useState<'movie' | 'series'>('movie')
  const [page, setPage] = useState(1)
  const [selectedItems, setSelectedItems] = useState<Set<string>>(new Set())

  // Restore mode from URL parameters when returning from details page
  useEffect(() => {
    const urlMode = searchParams.get('mode')
    if (urlMode && ['search', 'trending', 'top_rated'].includes(urlMode)) {
      setMode(urlMode as 'search' | 'trending' | 'top_rated')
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
  
  // Fetch available sources from backend
  const { data: availableSourcesData } = useQuery<{ sources: string[] }>({
    queryKey: ['available-sources'],
    queryFn: async () => {
      const res = await api.get('/api/discover/sources')
      return res.data as { sources: string[] }
    },
    staleTime: 5 * 60 * 1000, // Cache for 5 minutes
  })

  // Source selection - automatically set based on available sources
  const availableSources = availableSourcesData?.sources || []
  const selectedSources = useMemo(() => {
    // Only include sources that are available and configured
    return availableSources.filter((source: string) => 
      source.toLowerCase() === 'trakt' || source.toLowerCase() === 'tmdb'
    )
  }, [availableSources])
  
  // Advanced filters
  const [years, setYears] = useState('')
  const [genres, setGenres] = useState('')
  const [languages, setLanguages] = useState('')
  const [ratings, setRatings] = useState('')

  const hasActiveFilters = useMemo(
    () => !!(years.trim() || genres.trim() || languages.trim() || ratings.trim()),
    [years, genres, languages, ratings]
  )

  // Debug logging for filter states
  useEffect(() => {
    console.log('DEBUG: Filter states - years:', years, 'genres:', genres, 'languages:', languages, 'ratings:', ratings, 'hasActiveFilters:', hasActiveFilters)
  }, [years, genres, languages, ratings, hasActiveFilters])
  
  // Reset page when search parameters change (but not when page itself changes)
  useEffect(() => {
    setPage(1)
  }, [submittedQuery, contentType, mode, years, genres, languages, ratings, selectedSources.join(',')])
  
  // Reset filters when mode changes
  useEffect(() => {
    setYears('')
    setGenres('')
    setLanguages('')
    setRatings('')
    setQuery('')
    setSubmittedQuery('')
    setPage(1)
  }, [mode])

  // Clear submittedQuery when filters are added without a query (to ensure we use database)
  useEffect(() => {
    if (hasActiveFilters && !query.trim()) {
      // If filters are active but no query in input, clear submittedQuery to use database
      if (submittedQuery) {
        console.log('DEBUG: Clearing submittedQuery because filters are active without query')
        setSubmittedQuery('')
      }
    }
  }, [hasActiveFilters, query, submittedQuery])
  
  // Auto-search when filters change (for filtered discovery) - works for all modes
  useEffect(() => {
    if (hasActiveFilters && !submittedQuery) {
      // Filters are active but no query - trigger search with empty query
      // This will be handled by the queryKey which includes filters
    }
  }, [mode, hasActiveFilters, submittedQuery])
  
  const searchInputRef = useRef<HTMLInputElement>(null)

  // Keyboard shortcuts
  useKeyboardShortcuts({
    'ctrl+k': () => {
      if (searchInputRef.current) {
        searchInputRef.current.focus()
        searchInputRef.current.select()
      }
    },
  })

  const cacheStorageKey = useMemo(() => {
    const baseKey = ['trakt', mode, contentType, page, submittedQuery || '', years || '', genres || '', languages || '', ratings || ''].join(':')
    return `trakt-search-cache:${baseKey}`
  }, [mode, contentType, page, submittedQuery, years, genres, languages, ratings])

  const cachedInitialData = useMemo(() => {
    if (typeof window === 'undefined') return undefined
    try {
      const raw = sessionStorage.getItem(cacheStorageKey)
      if (!raw) return undefined
      const parsed = JSON.parse(raw)
      if (!parsed || typeof parsed !== 'object') return undefined
      const ttl = 5 * 60 * 1000 // 5 minutes
      if (!parsed.timestamp || Date.now() - parsed.timestamp > ttl) {
        sessionStorage.removeItem(cacheStorageKey)
        return undefined
      }
      return parsed.data as TraktSearchResponse
    } catch {
      sessionStorage.removeItem(cacheStorageKey)
      return undefined
    }
  }, [cacheStorageKey])

  const searchQuery = useQuery<TraktSearchResponse>({
    queryKey: ['trakt-search-tab', mode, submittedQuery, contentType, page, years, genres, languages, ratings, selectedSources.join(',')],
    enabled: selectedSources.length > 0, // Only enable if at least one source is available
    staleTime: 0, // Don't cache - always fetch fresh data to avoid showing same entries
    gcTime: 0, // Don't keep in cache
    queryFn: async ({ queryKey }: { queryKey: unknown }): Promise<TraktSearchResponse> => {
      try {
        // Extract values from queryKey to ensure we use the latest values (avoid closure issues)
        console.log('DEBUG: queryFn queryKey:', queryKey)
        const [, currentMode, currentSubmittedQuery, currentContentType, currentPage, currentYears, currentGenres, currentLanguages, currentRatings, currentSelectedSources] =
          queryKey as [string, string, string, string, number, string, string, string, string, string]
        
        // Log all state values at the start of queryFn
        console.log('DEBUG: queryFn extracted values - years:', currentYears, 'genres:', currentGenres, 'languages:', currentLanguages, 'ratings:', currentRatings, 'contentType:', currentContentType, 'mode:', currentMode, 'submittedQuery:', currentSubmittedQuery)
        console.log('DEBUG: queryFn value types - years:', typeof currentYears, 'genres:', typeof currentGenres, 'genres value:', JSON.stringify(currentGenres))
        
        // Compute hasActiveFilters from queryKey values
        const currentHasActiveFilters = !!(currentYears?.trim() || currentGenres?.trim() || currentLanguages?.trim() || currentRatings?.trim())
        
        const searchParams: any = {
          query: currentSubmittedQuery,
          type: currentContentType,
          mode: currentMode, // Pass mode to backend: 'search', 'trending', or empty for popular
          page: currentPage,
          limit: 36, // Fetch only current page items
          sources: currentSelectedSources ? currentSelectedSources.split(',').filter(Boolean) : selectedSources,
        }
        
        // Add filter parameters for all modes (filters are applied client-side to popular/trending)
        if (currentYears?.trim()) searchParams.years = currentYears.trim()
        if (currentGenres?.trim()) searchParams.genres = currentGenres.trim()
        if (currentLanguages?.trim()) searchParams.languages = currentLanguages.trim()
        if (currentRatings?.trim()) searchParams.ratings = currentRatings.trim()
        
        let res
        const PAGE_SIZE = 36
        // Architecture: 
        // - When searching with query, use live APIs for fresh results
        // - When no query (search mode): use precached database with category='popular' (shows daily-collected popular content)
        // - When no query (trending mode): use precached database with category='trending' (shows daily-collected trending content)
        // - When no query (top_rated mode): use precached database with category='top_rated' (shows daily-collected top rated content)
        // - When filtering without query, use cached database for fast results
        const shouldUseDatabase = !currentSubmittedQuery // Use database when there's no search query (shows daily-collected content by category)
        console.log('DEBUG: Filter decision - hasActiveFilters:', currentHasActiveFilters, 'submittedQuery:', currentSubmittedQuery, 'shouldUseDatabase:', shouldUseDatabase, 'years:', currentYears, 'genres:', currentGenres)
        
        if (shouldUseDatabase) {
          // Use precached database for filtering (fast, lots of entries, same format)
          // Use server-side pagination to avoid showing the same entries every time
          console.log('DEBUG: Using precached database for filtering')
          console.log('DEBUG: Filter values - years:', currentYears, 'genres:', currentGenres, 'languages:', currentLanguages, 'ratings:', currentRatings, 'contentType:', currentContentType)
          const precacheParams: any = {
            // Use server-side pagination with proper offset/limit
            limit: PAGE_SIZE,
            offset: (currentPage - 1) * PAGE_SIZE
          }
          // Set sorting based on mode
          if (currentMode === 'trending' || currentMode === 'top_rated') {
            // For trending and top_rated, sort by rating (highest rated first)
            precacheParams.sort_by = 'rating'
            precacheParams.sort_order = 'desc'
          } else {
            // For search/popular mode, sort by year (newest releases first)
            precacheParams.sort_by = 'year'
            precacheParams.sort_order = 'desc'
          }
          // Only add parameters if they have values (don't use || undefined as it strips empty strings)
          if (currentContentType) precacheParams.type = currentContentType
          // Set category based on mode to use daily-collected content from precache
          if (currentMode === 'search') {
            precacheParams.category = 'popular' // Search mode shows popular content by default
          } else {
            precacheParams.category = currentMode // Trending/top_rated mode shows corresponding content
          }
          if (currentYears && currentYears.trim()) precacheParams.years = currentYears.trim()
          // Always check if genres exists and is not empty
          const genresValue = currentGenres ? String(currentGenres).trim() : ''
          if (genresValue) {
            precacheParams.genres = genresValue
            console.log('DEBUG: Adding genres param:', genresValue, 'original value:', currentGenres, 'type:', typeof currentGenres)
          } else {
            console.log('DEBUG: NOT adding genres param - value is empty or falsy. currentGenres:', currentGenres, 'type:', typeof currentGenres)
          }
          if (currentLanguages && currentLanguages.trim()) precacheParams.languages = currentLanguages.trim()
          if (currentRatings && currentRatings.trim()) precacheParams.ratings = currentRatings.trim()
          console.log('DEBUG: Precache params object:', precacheParams)
          console.log('DEBUG: Precache params JSON:', JSON.stringify(precacheParams, null, 2))
          console.log('DEBUG: About to call api.get with params:', precacheParams)
          // Pass params directly as second argument, not wrapped in { params: ... }
          res = await api.get('/api/precache/query', precacheParams)
          console.log('DEBUG: API call completed, response received')
          console.log('DEBUG: Precache response - items count:', res.data?.items?.length, 'total:', res.data?.total)
          
          // If precache returns empty results for discovery modes, fall back to live API
          // This handles cases where precache hasn't run yet
          if ((!res.data?.items || res.data.items.length === 0) && currentMode !== 'search') {
            console.log('DEBUG: Precache returned empty results, falling back to live API for', currentMode)
            res = await api.unifiedSearch(searchParams)
            console.log('DEBUG: Live API response - items count:', res.data?.items?.length)
          }
        } else {
          // Use live discovery for search queries (fresh results from APIs)
          console.log('DEBUG: Using live APIs (unifiedSearch)')
          res = await api.unifiedSearch(searchParams)
          console.log('DEBUG: UnifiedSearch response - items count:', res.data?.items?.length)
        }
        
        // Handle different response formats (precache vs unifiedSearch)
        if (res.data) {
          let items = []
          let skipTransformation = false
          let totalFromApi: number | undefined

          // Precache endpoint returns items in TraktResult format (already compatible)
          // unifiedSearch returns items in DiscoveryItem format (also compatible)
          if (res.data.items && Array.isArray(res.data.items)) {
            items = res.data.items
            skipTransformation = true // Both formats are already compatible
            totalFromApi = typeof res.data.total === 'number' ? res.data.total : res.data.items.length
          } else if (res.data.movies) {
            items = res.data.movies
            totalFromApi = typeof res.data.total === 'number' ? res.data.total : res.data.movies.length
          } else if (res.data.shows) {
            items = res.data.shows
            totalFromApi = typeof res.data.total === 'number' ? res.data.total : res.data.shows.length
          }

          // Transform the data to match expected format (skip if already in correct format)
          let transformedItems
          if (skipTransformation) {
            transformedItems = items
          } else {
            transformedItems = items.map((item: any) => {
              const tmdbId = item.ids?.tmdb || item.tmdb_id
              // Better type detection - check for show-specific fields
              const isShow = res.data.type?.includes('show') || item.type === 'series' ||
                            item.first_aired || item.airs || item.network || item.status

              // Store TMDB ID for potential image fetching
              const poster = item.poster
              const fanart = item.fanart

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
                source: item.source || res.data.sources?.[0] || 'unknown', // Add source indicator
              }
            })
          }

          // Only keep items that have BOTH TMDB and IMDB IDs (required for proper artwork / metadata and precache)
          transformedItems = transformedItems.filter(
            (item: any) => !!item.tmdb_id && !!item.imdb_id
          )

          const total = typeof totalFromApi === 'number' ? totalFromApi : transformedItems.length

          // When using the precache (database) flow, pagination is handled server-side
          // so we return the items directly without client-side slicing
          if (shouldUseDatabase) {
            console.log(
              'DEBUG: Returning server-side paginated precache items',
              'page:', currentPage,
              'pageSize:', PAGE_SIZE,
              'total:', total,
              'itemsOnPage:', transformedItems.length
            )
            return { ...(res.data as any), items: transformedItems, total }
          }

          console.log('DEBUG: Returning transformed items with tmdb_id+imdb_id only, count:', transformedItems.length, 'total:', total)
          return { ...(res.data as any), items: transformedItems }
        } else {
          // Handle case when res.data is falsy
          return { items: [] } as any
        }
      } catch (error) {
        showNotification('error', 'Failed to search Trakt. Please try again.')
        return { items: [] }
      }
    },
    ...(cachedInitialData ? { initialData: cachedInitialData } : {}),
  })

  useEffect(() => {
    if (typeof window === 'undefined') return
    const data = searchQuery.data
    if (!data) return
    try {
      const payload = {
        timestamp: Date.now(),
        data,
      }
      sessionStorage.setItem(cacheStorageKey, JSON.stringify(payload))
      const indexKey = 'trakt-search-cache:index'
      const rawIndex = sessionStorage.getItem(indexKey)
      let keys: string[] = []
      if (rawIndex) {
        try {
          const parsed = JSON.parse(rawIndex)
          if (Array.isArray(parsed)) keys = parsed
        } catch {
          keys = []
        }
      }
      keys = keys.filter((key) => key !== cacheStorageKey)
      keys.unshift(cacheStorageKey)
      const maxEntries = 10
      if (keys.length > maxEntries) {
        const removed = keys.splice(maxEntries)
        removed.forEach((key) => sessionStorage.removeItem(key))
      }
      sessionStorage.setItem(indexKey, JSON.stringify(keys))
    } catch (err) {
      // Failed to persist cache
    }
  }, [searchQuery.data, cacheStorageKey])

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
      const result = await api.post('/api/cache/refresh', body)
      return result
    },
    onSuccess: () => {
      showNotification('success', `Renewing torrents: querying indexers, merging with existing, and keeping best (runs in background)`)
      setSelectedItems(new Set())
    },
    onError: (error: any) => {
      const message = error?.response?.data?.error || error?.message || 'Failed to renew torrents'
      showNotification('error', message)
    },
  })

  const handleSearchSubmit = (e: React.FormEvent) => {
    e.preventDefault()
    const trimmed = query.trim()

    // For all modes, allow query to be used as a filter
    // For search mode, empty query without filters resets to popular
    if (mode === 'search') {
      if (!trimmed && !hasActiveFilters) {
        if (submittedQuery) {
          setSubmittedQuery('')
        } else {
          searchQuery.refetch()
        }
        setPage(1)
        return
      }
    }
    
    // For trending/popular modes, query is used as a filter
    // Empty query is allowed (just shows all results for that mode)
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
        const result = await api.post('/api/cache/refresh', body)
        results.push(result)
      }
      return results.length
    },
    onSuccess: (count: number) => {
      showNotification('success', `Renewing torrents for ${count} item(s): querying indexers, merging with existing, and keeping best (runs in background)`)
      setSelectedItems(new Set())
    },
    onError: (error: any) => {
      const message = error?.response?.data?.error || error?.message || 'Failed to renew torrents'
      showNotification('error', message)
    },
  })

  const handleBulkCache = () => {
    const items = results.filter((item) => 
      item.imdb_id && selectedItems.has(`${item.type}:${item.imdb_id || item.title}`)
    )
    if (items.length === 0) {
      showNotification('error', 'No items selected or missing IMDB IDs')
      return
    }
    bulkCacheMutation.mutate(items)
  }

  const showCachedContent = (item: TraktResult) => {
    if (!item.imdb_id) {
      showNotification('error', 'No IMDB ID available for this item')
      return
    }

    const navigationState: Record<string, any> = {
      prefillSearch: item.imdb_id,
      source: 'trakt',
    }
    if (item.type === 'series') {
      navigationState.prefillType = 'series'
    }
    navigate('/database', { state: navigationState })
  }

  // Use items directly from API response (server-side pagination), but only keep entries that have BOTH TMDB and IMDB IDs
  const results = ((searchQuery.data as TraktSearchResponse | undefined)?.items || []).filter(
    (item) => !!item.tmdb_id && !!item.imdb_id
  )
  const PAGE_SIZE = 36
  const totalItems = (searchQuery.data as any)?.total as number | undefined
  const hasNextPage = totalItems != null ? page * PAGE_SIZE < totalItems : results.length === PAGE_SIZE
  const movies = results.filter(item => item.type === 'movie')
  const series = results.filter(item => item.type === 'series')

  const selectableKeys = useMemo(
    () =>
      results
        .filter(item => item.imdb_id)
        .map(item => `${item.type}:${item.imdb_id || item.title}`),
    [results]
  )

  const isAllVisibleSelected = selectableKeys.length > 0 && selectableKeys.every((key: string) => selectedItems.has(key))

  const toggleSelectAllVisible = () => {
    if (isAllVisibleSelected) {
      setSelectedItems(new Set())
      return
    }
    setSelectedItems(new Set(selectableKeys))
  }

  const resetSearch = () => {
    setMode('search')
    setQuery('')
    setSubmittedQuery('')
    setYears('')
    setGenres('')
    setLanguages('')
    setRatings('')
    setSelectedItems(new Set())
    setPage(1)
    searchQuery.refetch()
    if (searchInputRef.current) {
      searchInputRef.current.focus()
    }
  }

  const handlePageChange = (nextPage: number) => {
    setPage(nextPage)
    // When changing page, scroll the discovery view back to the top
    if (typeof window !== 'undefined' && typeof document !== 'undefined') {
      const container = document.querySelector('.trakt-search-tab')
      if (container && 'scrollIntoView' in container) {
        ;(container as HTMLElement).scrollIntoView({ block: 'start', behavior: 'smooth' })
      } else {
        window.scrollTo({ top: 0, behavior: 'smooth' })
      }
    }
  }

  const getCacheButtonText = (item: TraktResult) => {
    return item.has_cache ? 'Renew' : 'Pre-cache'
  }

  const getCacheButtonClass = (item: TraktResult) => {
    return item.has_cache ? 'btn-soft-green' : 'btn-success' // Soft green for Renew (cached), Green for Pre-cache (not cached)
  }

  // Cache status badges are no longer shown in the UI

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
          mode: mode, // Include current mode (trending/popular/search)
          ...(item.tmdb_id && { tmdbId: item.tmdb_id.toString() }),
          ...(item.poster && { poster: item.poster })
        })
        // Use search params instead of navigation to show modal
        const currentParams = new URLSearchParams(window.location.search)
        params.forEach((value, key) => {
          currentParams.set(key, value)
        })
        navigate(`${window.location.pathname}?${currentParams.toString()}`, { replace: false })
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
            {item.source && <span className="item-source" style={{ fontSize: '11px', opacity: 0.7, textTransform: 'uppercase' }}>• {item.source}</span>}
          </div>
          {item.genres && item.genres.length > 0 && (
            <div className="item-genres">{item.genres.join(', ')}</div>
          )}
          {item.overview && (
            <div className="item-overview">{item.overview}</div>
          )}
          <div className="item-actions">
            <button
              type="button"
              onClick={() => cacheMutation.mutate(item)}
              disabled={!item.imdb_id || cacheMutation.isPending}
              className={`btn btn-sm ${getCacheButtonClass(item)}`}
            >
              {getCacheButtonText(item)}
            </button>
            {item.has_cache && item.imdb_id && (
              <button
                type="button"
                onClick={() => showCachedContent(item)}
                className="btn btn-sm btn-info"
              >
                View in Database
              </button>
            )}
          </div>
        </div>
      </div>
    )
  }

  return (
    <div className="trakt-search-tab">
      <div className="tab-header">
        <h2>Discovery</h2>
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
            className={`mode-btn ${mode === 'top_rated' ? 'active' : ''}`}
            onClick={() => setMode('top_rated')}
          >
            ⭐ Top Rated
          </button>
        </div>

        <form onSubmit={handleSearchSubmit} className="search-form">
          <input
            ref={searchInputRef}
            type="text"
            placeholder={
              mode === 'search' 
                ? 'Search titles or use filters below for discovery... (Ctrl+K to focus)' 
                : 'Optional filter...'
            }
            value={query}
            onChange={(e: React.ChangeEvent<HTMLInputElement>) => setQuery(e.target.value)}
            className="search-input"
          />
          <select
            value={contentType}
            onChange={(e: React.ChangeEvent<HTMLSelectElement>) => setContentType(e.target.value as any)}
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
          {selectedSources.length > 0 && (
            <div className="source-selector" style={{ marginRight: '10px', display: 'inline-flex', alignItems: 'center' }}>
              <label style={{ marginRight: '8px', fontSize: '14px' }}>Sources:</label>
              <span style={{ fontSize: '14px', color: '#888' }}>
                {selectedSources.map((s: string) => s.toUpperCase()).join(', ')}
              </span>
            </div>
          )}
          <button
            className={`btn btn-sm ${showFilters ? 'btn-primary' : 'btn-secondary'}`}
            onClick={() => setShowFilters(!showFilters)}
          >
            🔧 Filters
          </button>
          <div className="bulk-actions">
            <button
              className="btn btn-sm btn-secondary"
              onClick={toggleSelectAllVisible}
              disabled={results.length === 0}
            >
              {isAllVisibleSelected ? 'Deselect All' : 'Select All'}
            </button>
            <button
              className="btn btn-sm btn-secondary"
              onClick={resetSearch}
            >
              Reset Search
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
        {showFilters && (
          <div className="advanced-filters">
            <div className="filter-row">
              <label>Years:</label>
              <input
                type="text"
                placeholder="2020-2023"
                value={years}
                onChange={(e: React.ChangeEvent<HTMLInputElement>) => setYears(e.target.value)}
                className="filter-input"
              />
            </div>
            <div className="filter-row">
              <label>Genres:</label>
              <input
                type="text"
                placeholder="action,drama,comedy"
                value={genres}
                onChange={(e: React.ChangeEvent<HTMLInputElement>) => setGenres(e.target.value)}
                className="filter-input"
              />
              <div className="genre-suggestions">
                {['action', 'comedy', 'drama', 'horror', 'thriller', 'romance', 'science-fiction', 'fantasy', 'adventure', 'animation'].map(genre => (
                  <button
                    key={genre}
                    type="button"
                    className={`genre-tag ${genres.includes(genre) ? 'active' : ''}`}
                    onClick={() => {
                      const currentGenres = genres.split(',').map((g: string) => g.trim()).filter((g: string) => g)
                      if (currentGenres.includes(genre)) {
                        setGenres(currentGenres.filter((g: string) => g !== genre).join(','))
                      } else {
                        setGenres([...currentGenres, genre].join(','))
                      }
                    }}
                  >
                    {genre}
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
                onChange={(e: React.ChangeEvent<HTMLInputElement>) => setLanguages(e.target.value)}
                className="filter-input"
              />
            </div>
            <div className="filter-row">
              <label>Min Rating:</label>
              <input
                type="text"
                placeholder="70"
                value={ratings}
                onChange={(e: React.ChangeEvent<HTMLInputElement>) => setRatings(e.target.value)}
                className="filter-input"
              />
            </div>
          </div>
        )}
      </div>

      {/* Results */}
      {searchQuery.isLoading && (
        <div className="loading-state">
          <LoadingSkeleton type="grid" count={12} />
        </div>
      )}

      {searchQuery.isError && (
        <div className="error-state">
          <p>Failed to load results. Please try again.</p>
        </div>
      )}

      {results.length > 0 && (
        <div className="results-section">
          {typeof totalItems === 'number' && (
            <div className="results-summary">
              <span>
                Total matches: <strong>{totalItems}</strong>
              </span>
            </div>
          )}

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

          {/* Pagination (bottom only) */}
          {searchQuery.data && (
            <div className="pagination-section">
              <div className="pagination-info">
                <span>
                  Page {page}
                  {` (${results.length} items on this page${typeof totalItems === 'number' ? ` of ${totalItems} total` : ''})`}
                </span>
              </div>
              <div className="pagination-controls">
                <button
                  className="pagination-btn"
                  onClick={() => handlePageChange(Math.max(1, page - 1))}
                  disabled={page <= 1 || searchQuery.isLoading}
                >
                  ← Previous
                </button>
                <span className="pagination-page">
                  {page}
                </span>
                <button
                  className="pagination-btn"
                  onClick={() => handlePageChange(page + 1)}
                  disabled={searchQuery.isLoading || !hasNextPage}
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

    </div>
  )
}

// Custom image component that fetches TMDB images when needed
interface TraktImageProps {
  src: string | null
  tmdbId: number | null
  type: 'movie' | 'series'
  alt: string
  className?: string
}

const TraktImage = ({ src, tmdbId, type, alt, className }: TraktImageProps) => {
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
