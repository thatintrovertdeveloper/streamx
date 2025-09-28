// @ts-nocheck
import React from 'react'
import { useQuery } from '@tanstack/react-query'
import { useNavigate } from 'react-router-dom'
import api from '../services/api'
import TorrentsModal from '../components/TorrentsModal'
import StatsGrid from '../components/StatsGrid'
import SearchForm from '../components/SearchForm'
import BulkActions from '../components/BulkActions'
import DataTable from '../components/DataTable'
import Pagination from '../components/Pagination'
import ConfirmationDialog from '../components/ConfirmationDialog'
import { useNotifications } from '../components/NotificationProvider'
import { useQueryClient } from '@tanstack/react-query'
import { CacheItem, SelectedItem, CombinedRow, TraktResult } from '../types'

export default function Dashboard() {
  const navigate = useNavigate()
  const { showNotification } = useNotifications()
  const [page, setPage] = React.useState(1)
  const [limit] = React.useState(50)
  const [useInternalScroll, setUseInternalScroll] = React.useState<boolean | undefined>(undefined)
  const prevInternalRef = React.useRef<boolean | undefined>(undefined)
  const [q, setQ] = React.useState('')
  const [qSubmitted, setQSubmitted] = React.useState<string>('')
  const [type, setType] = React.useState<string>('')
  const [selected, setSelected] = React.useState<Record<string, SelectedItem>>({})
  const [traktResults, setTraktResults] = React.useState<TraktResult[]>([])
  const [searchMode, setSearchMode] = React.useState<'cache' | 'trakt'>('cache')
  const [newCachedCount, setNewCachedCount] = React.useState(0)
  const [working, setWorking] = React.useState(false)
  const [statusFilter, setStatusFilter] = React.useState<'all' | 'cached' | 'not_cached'>('all')
  const [sortKey, setSortKey] = React.useState<'title' | 'type' | 'year' | 'status'>('title')
  const [sortDir, setSortDir] = React.useState<'asc' | 'desc'>('asc')
  
  // Trakt filter parameters
  const [years, setYears] = React.useState('')
  const [genres, setGenres] = React.useState('')
  const [languages, setLanguages] = React.useState('')
  const [ratings, setRatings] = React.useState('')
  const [confirmationDialog, setConfirmationDialog] = React.useState<{
    isOpen: boolean
    title: string
    message: string
    onConfirm: () => void
  }>({
    isOpen: false,
    title: '',
    message: '',
    onConfirm: () => {}
  })

  const statsQuery = useQuery({
    queryKey: ['cache-stats'],
    queryFn: async () => {
      const res = await api.get<any>('/api/cache/stats')
      let payload: any = res.data
      if (payload && typeof payload === 'object' && payload.data) payload = payload.data
      return payload as any
    },
  })

  const listQuery = useQuery({
    // When trakt mode is active we fetch a large cached set and paginate client-side
    // Otherwise use server-side pagination for the current page. Use qSubmitted so cached searches run only on Submit.
    queryKey: ['cache-content', searchMode, page, limit, qSubmitted, type],
    queryFn: async () => {
      // Only fetch cached content when in cache mode
      if (searchMode === 'cache') {
        const params: any = {}
        params.page = page
        // request one extra item to detect if there is a next page when backend doesn't return total
        params.limit = limit + 1
        if (qSubmitted.trim()) params.search = qSubmitted.trim()
        if (type) params.type = type
        const res = await api.get<any>('/api/cache/content', params)
        let payload: any = res.data
        if (payload && typeof payload === 'object' && payload.data) payload = payload.data
        // normalize
        const content = payload.content || []
        const pagination = payload.pagination || {}
        const total = payload.total ?? payload.count ?? payload.total_items ?? pagination.total_count ?? null
        const total_pages = pagination.total_pages ?? null
        const server_limit = pagination.limit ?? params.limit
        const hasMore = total == null ? (content.length > params.limit) : false
        const pageContent = (content.length > params.limit) ? content.slice(0, params.limit) : content
        return { content: pageContent, total, total_pages, server_limit, hasMore } as any
      }
      // Return empty for trakt mode (trakt results are handled separately)
      return { content: [], total: 0, total_pages: 0, server_limit: limit, hasMore: false } as any
    },
    staleTime: 0,
  })

  const queryClient = useQueryClient()

  // SSE: listen for server cache updates and refresh or notify
  React.useEffect(() => {
    if (typeof window === 'undefined') return
    let es: EventSource | null = null
    try {
      es = new EventSource('/api/events')
    } catch (err) {
      return
    }

    const handleUpdate = (ev: MessageEvent) => {
      try {
        const payload = JSON.parse((ev as any).data || '{}')
        // payload: { action: 'upsert'|'delete', item: {...} }
        if (searchMode === 'trakt') {
          setNewCachedCount(n => n + 1)
        } else {
          // refresh cached list for current page
          queryClient.invalidateQueries(['cache-content'])
        }
      } catch (err) {
        // ignore
      }
    }

    es.addEventListener('cache_updated', handleUpdate)
    es.addEventListener('cache_deleted', handleUpdate)

    es.onerror = () => {
      // on error, close and let browser retry
      if (es) { try { es.close() } catch {} }
      es = null
    }

    return () => { if (es) { try { es.close() } catch {} } }
  }, [queryClient, searchMode])

  const traktQuery = useQuery({
    queryKey: ['trakt-search', q, type, years, genres, languages, ratings],
    enabled: searchMode === 'trakt' && q.trim().length > 0,
    staleTime: 0, // Always consider data stale to ensure fresh requests
    queryFn: async () => {
      try {
        const searchParams: any = {
          scope: 'search',
          query: q.trim(),
          type: type || undefined,
          limit: 100,
        }
        
        // Add filter parameters if they have values
        if (years.trim()) searchParams.years = years.trim()
        if (genres.trim()) searchParams.genres = genres.trim()
        if (languages.trim()) searchParams.languages = languages.trim()
        if (ratings.trim()) searchParams.ratings = ratings.trim()
        
        console.log('Frontend: Sending Trakt search request with params:', JSON.stringify(searchParams, null, 2))
        const res = await api.traktSearch(searchParams)
        console.log('Frontend: Received Trakt search response:', JSON.stringify(res.data, null, 2))
        return res.data || {}
      } catch (error) {
        console.error('Trakt search failed:', error)
        // Return empty results on error
        return { items: [] }
      }
    },
  })

  React.useEffect(() => {
    if (searchMode === 'trakt') {
      const items = traktQuery.data?.items
      if (Array.isArray(items)) {
        setTraktResults(items as TraktResult[])
      }
    } else {
      // Clear Trakt results when switching to cache mode
      setTraktResults([])
    }
  }, [traktQuery.data, searchMode])

  // Auto-trigger Trakt search when filters change (only if in trakt mode and query exists)
  React.useEffect(() => {
    if (searchMode === 'trakt' && q.trim()) {
      console.log('Trakt filters changed, triggering search:', JSON.stringify({ q, type, years, genres, languages, ratings }, null, 2))
      traktQuery.refetch()
    }
  }, [years, genres, languages, ratings, searchMode, q])

  // when the user types a new query, clear trakt results if not in trakt mode (debounced)
  React.useEffect(() => {
    if (!q || searchMode === 'trakt') return
    const t = setTimeout(() => {
      setTraktResults([])
      // restore previous internal scroll if we auto-enabled it for trakt
      if (prevInternalRef.current !== undefined) {
        setUseInternalScroll(prevInternalRef.current)
        prevInternalRef.current = undefined
      }
    }, 250)
    return () => clearTimeout(t)
  }, [q, searchMode])

  React.useEffect(() => {
    if (!q.trim()) {
      setTraktResults([])
      setPage(1)
      // ensure we refresh cached list when query cleared
      if (searchMode === 'cache') {
        listQuery.refetch()
      }
    }
  }, [q, searchMode])

  React.useEffect(() => {
    setPage(1)
    if (!type) {
      listQuery.refetch()
    }
  }, [type])

  const [torrentsKey, setTorrentsKey] = React.useState<string | null>(null)
  const [modalOpen, setModalOpen] = React.useState(false)
  const openModal = (key: string) => { setTorrentsKey(key); setModalOpen(true) }
  const closeModal = () => { setModalOpen(false); setTorrentsKey(null) }

  const openDetails = (item: CacheItem) => {
    const cleanTitle = item.content_type === 'series'
      ? stripSeriesSuffix(item.title)
      : item.title
    const path = item.content_type === 'series'
      ? `/series/${encodeURIComponent(`series_${item.imdb_id}_${normalizeTitle(cleanTitle)}`)}`
      : `/movies/${encodeURIComponent(`movie_${item.imdb_id}_${normalizeTitle(cleanTitle)}`)}`
    navigate(path)
  }

  const cachedContent = (listQuery.data as any)?.content ?? []
  const totalCached = (listQuery.data as any)?.total ?? null
  const hasMoreCached = (listQuery.data as any)?.hasMore ?? false
  const traktItems = searchMode === 'trakt' ? traktResults : []

  const combinedRows = React.useMemo<CombinedRow[]>(() => {
    // prefer trakt-provided year when available; fall back to extracting from title
    const traktByImdb = new Map<string, number>()
    for (const t of traktItems) {
      if (t.imdb_id && t.year) traktByImdb.set(t.imdb_id, t.year)
    }

    const extractYearFromTitle = (title: string): number | undefined => {
      if (!title) return undefined
      // look for a 4-digit year like (2020) or 2020
      const m = title.match(/(?:\(|\b)(19\d{2}|20\d{2})(?:\)|\b)/)
      if (m) return Number(m[1])
      return undefined
    }

      const cachedRows: CombinedRow[] = cachedContent.map((item: CacheItem) => {
      const imdb = item.imdb_id || ''
      const yearFromCache = (item as any).year ?? undefined
      const yearFromTrakt = imdb ? traktByImdb.get(imdb) : undefined
      const year = yearFromCache ?? yearFromTrakt ?? extractYearFromTitle(item.title)
      return {
      key: item.cache_key,
      source: 'cache',
      title: item.title,
      imdb_id: item.imdb_id,
      content_type: item.content_type,
      torrents: item.torrent_count,
      created_at: item.created_at,
      status: 'Cached',
      cache_key: item.cache_key,
      cacheItem: item,
        year,
      }
    })

    // trakt rows (only show when in trakt search mode)
    const traktRows: CombinedRow[] = (searchMode === 'trakt' ? traktItems : []).map((item: TraktResult) => {
      const imdb = item.imdb_id || ''
      const status = item.has_cache ? 'Cached' : 'Not cached'
      
      // Create enhanced TraktResult with additional fields
      const enhancedItem: TraktResult = {
        ...item,
        genres: item.genres || [],
        languages: item.languages || (item.language ? [item.language] : []),
        rating: item.rating || 0,
      }
      
      return {
        key: `trakt:${imdb || item.title}`,
        source: 'trakt',
        title: item.title,
        imdb_id: imdb,
        content_type: item.type === 'series' ? 'series' : 'movie',
        status,
        year: item.year,
        traktItem: enhancedItem,
      }
    }).filter((row) => {
      // Apply client-side filtering based on filter parameters
      
      // Language filtering
      if (languages.trim()) {
        const targetLanguages = languages.split(',').map(l => l.trim().toLowerCase())
        const itemLanguages = row.traktItem?.languages || (row.traktItem?.language ? [row.traktItem.language] : [])
        
        // Only show items where ALL languages match the filter (exclusive filtering)
        const hasOnlyTargetLanguages = itemLanguages.length > 0 && 
          itemLanguages.every(lang => targetLanguages.includes(lang.toLowerCase()))
        
        if (!hasOnlyTargetLanguages) {
          return false
        }
      }
      
      // Year filtering
      if (years.trim()) {
        const yearStr = years.trim()
        const itemYear = row.year
        
        if (itemYear) {
          if (yearStr.includes('-')) {
            // Range filtering (e.g., "2020-2023")
            const [startYear, endYear] = yearStr.split('-').map(y => parseInt(y.trim()))
            if (itemYear < startYear || itemYear > endYear) {
              return false
            }
          } else {
            // Single year filtering
            const targetYear = parseInt(yearStr)
            if (itemYear !== targetYear) {
              return false
            }
          }
        } else if (yearStr && !isNaN(parseInt(yearStr))) {
          // If filter is set but item has no year, exclude it
          return false
        }
      }
      
      // Genre filtering
      if (genres.trim()) {
        const targetGenres = genres.split(',').map(g => g.trim().toLowerCase())
        const itemGenres = row.traktItem?.genres || []
        
        // Show items where ANY genre matches (inclusive filtering)
        const hasMatchingGenre = itemGenres.some(genre => 
          targetGenres.includes(genre.toLowerCase())
        )
        
        if (!hasMatchingGenre) {
          return false
        }
      }
      
      // Rating filtering
      if (ratings.trim()) {
        const ratingStr = ratings.trim()
        const itemRating = row.traktItem?.rating
        
        if (itemRating && itemRating > 0) {
          if (ratingStr.includes('-')) {
            // Range filtering (e.g., "70-90")
            const [minRating, maxRating] = ratingStr.split('-').map(r => parseInt(r.trim()))
            if (itemRating < minRating || itemRating > maxRating) {
              return false
            }
          } else {
            // Minimum rating filtering (e.g., "80")
            const minRating = parseInt(ratingStr)
            if (itemRating < minRating) {
              return false
            }
          }
        } else if (ratingStr && !isNaN(parseInt(ratingStr))) {
          // If filter is set but item has no rating, exclude it
          return false
        }
      }
      
      return true
    })

    // Only show cached rows in cache mode, only trakt rows in trakt mode
    if (searchMode === 'cache') {
      return cachedRows
    } else if (searchMode === 'trakt') {
      return traktRows
    } else {
      // Fallback to cached rows if searchMode is undefined
      return cachedRows
    }
  }, [cachedContent, traktItems, searchMode, languages, years, genres, ratings])

  const filteredRows = React.useMemo(() => {
    // cached entries are server-filtered by `q`; here we only apply status filter
    return combinedRows.filter(row => {
      if (statusFilter === 'cached' && row.status !== 'Cached') return false
      if (statusFilter === 'not_cached' && row.status === 'Cached') return false
      return true
    })
  }, [combinedRows, statusFilter])

  const visibleRows = React.useMemo(() => {
    const dir = sortDir === 'asc' ? 1 : -1
    return [...filteredRows].sort((a, b) => {
      let primaryResult = 0
      
      switch (sortKey) {
        case 'type':
          primaryResult = a.content_type.localeCompare(b.content_type)
          break
        case 'year':
          primaryResult = (a.year || 0) - (b.year || 0)
          break
        case 'status':
          primaryResult = a.status.localeCompare(b.status)
          break
        case 'title':
        default:
          primaryResult = a.title.localeCompare(b.title)
          break
      }
      
      // Apply sort direction to primary result
      primaryResult *= dir
      
      // If primary sort is equal, use title as secondary sort for consistency
      if (primaryResult === 0 && sortKey !== 'title') {
        return a.title.localeCompare(b.title)
      }
      
      return primaryResult
    })
  }, [filteredRows, sortKey, sortDir])

  const pagedRows = React.useMemo(() => {
    if (searchMode === 'trakt') {
      // Client-side pagination for trakt results
      const start = (page - 1) * limit
      const end = start + limit
      return visibleRows.slice(start, end)
    }
    // Server-side paged content already represents the page for cache results
    return visibleRows
  }, [visibleRows, page, limit, searchMode])

  const handleHeaderSort = (column: 'title' | 'type' | 'year' | 'status') => {
    if (sortKey === column) {
      setSortDir(prev => (prev === 'asc' ? 'desc' : 'asc'))
    } else {
      setSortKey(column)
      setSortDir('asc')
    }
  }

  const toggleSelection = (row: CombinedRow, checked: boolean) => {
    setSelected((prev) => {
      const next = { ...prev }
      if (checked) {
        next[row.key] = {
          key: row.key,
          source: row.source,
          cache_key: row.cache_key,
          imdb_id: row.imdb_id,
          title: row.title,
          content_type: row.content_type,
        }
      } else {
        delete next[row.key]
      }
      return next
    })
  }

  const handlePrecache = async (row: CombinedRow) => {
    if (!row.imdb_id) {
      showNotification('error', 'IMDB ID not available for this entry.')
      return
    }
    try {
      setWorking(true)
      await api.post('/api/cache/request', {
        imdb_id: row.imdb_id,
        title: row.title,
        content_type: row.content_type,
      })
      showNotification('success', `Pre-cache requested for ${row.title}`)
    } catch (error) {
      showNotification('error', 'Failed to request pre-cache. Please try again.')
    } finally {
      setWorking(false)
    }
  }

  const handleSubmit = (e: React.FormEvent) => {
    e.preventDefault()
    setPage(1)
    setSearchMode('cache')
    setTraktResults([])
    // Clear Trakt-specific filters when switching to cache mode
    setYears('')
    setGenres('')
    setLanguages('')
    setRatings('')
    setQSubmitted(q)
    // Invalidate and refetch cache query to ensure fresh results
    queryClient.invalidateQueries(['cache-content'])
    listQuery.refetch()
  }

  const handleTraktSearch = () => {
    if (!q.trim()) {
      setTraktResults([])
      return
    }
    // Enter trakt search mode
    setSearchMode('trakt')
    setPage(1)
    // remember and enable internal scroll to avoid layout jump
    prevInternalRef.current = useInternalScroll
    setUseInternalScroll(true)
    // Invalidate and refetch trakt query to ensure fresh results
    queryClient.invalidateQueries(['trakt-search'])
    traktQuery.refetch()
  }

  const handleSelectAll = (checked: boolean) => {
    const next: Record<string, SelectedItem> = {}
    if (checked) {
      for (const row of pagedRows) {
        next[row.key] = {
          key: row.key,
          source: row.source,
          cache_key: row.cache_key,
          imdb_id: row.imdb_id,
          title: row.title,
          content_type: row.content_type,
        }
      }
    }
    setSelected(next)
  }

  const handleDeleteSelected = async () => {
            try {
              setWorking(true)
              for (const item of Object.values(selected)) {
                if (item.source === 'cache' && item.cache_key) {
                  await api.delete(`/api/cache/content/${item.cache_key}`).then(r => r.data)
                }
              }
              setSelected({})
              await listQuery.refetch()
            } finally {
              setWorking(false)
            }
  }

  const handleRequestSelected = async () => {
              try {
                setWorking(true)
                for (const item of Object.values(selected)) {
                  await api.post('/api/cache/request', {
                    imdb_id: item.imdb_id,
                    title: item.title,
                    content_type: item.content_type,
                  })
                }
              } finally {
                setWorking(false)
              }
  }

  const handleFullPrune = async () => {
    setConfirmationDialog({
      isOpen: true,
      title: 'Confirm Database Prune',
      message: 'This will run a full database prune (keep top N per entry). This action cannot be undone. Continue?',
      onConfirm: async () => {
        setConfirmationDialog({ isOpen: false, title: '', message: '', onConfirm: () => {} })
              try {
                setWorking(true)
                await api.post('/cache/prune-apply')
                await statsQuery.refetch()
                await listQuery.refetch()
          showNotification('success', 'Full DB prune triggered (runs in background).')
        } catch (error) {
          showNotification('error', 'Failed to trigger database prune. Please try again.')
              } finally {
                setWorking(false)
              }
      }
    })
  }

  const handleConvertAmbiguous = async () => {
              const imdb = prompt('IMDB ID to convert ambiguous rows for (e.g. tt5875444)')
              if (!imdb) return
              try {
                setWorking(true)
                const res = await api.post(`/cache/convert-ambiguous?imdbId=${encodeURIComponent(imdb)}`)
      showNotification('success', 'Convert ambiguous rows started successfully.')
                await statsQuery.refetch()
                await listQuery.refetch()
    } catch (error) {
      showNotification('error', 'Failed to convert ambiguous rows. Please try again.')
              } finally {
                setWorking(false)
              }
  }

  return (
    <div>
      <h2>Dashboard</h2>

      <StatsGrid
        movies={statsQuery.data?.total_movies ?? 0}
        series={statsQuery.data?.total_series ?? 0}
        torrents={statsQuery.data?.total_torrents ?? 0}
        dbSize={statsQuery.data?.database_size_mb ?? 0}
      />

      <SearchForm
        query={q}
        type={type}
        searchMode={searchMode}
        years={years}
        genres={genres}
        languages={languages}
        ratings={ratings}
        onQueryChange={(val: string) => { setQ(val) }}
        onTypeChange={setType}
        onYearsChange={setYears}
        onGenresChange={setGenres}
        onLanguagesChange={setLanguages}
        onRatingsChange={setRatings}
        onSubmit={handleSubmit}
        onTraktSearch={handleTraktSearch}
      />

      {/* Debug panel (enable by adding ?debug=1 to URL) */}
      {typeof window !== 'undefined' && new URLSearchParams(window.location.search).get('debug') === '1' && (
        <div style={{ marginTop: 12, padding: 12, border: '1px dashed #374151', borderRadius: 6 }}>
          <div style={{ color: '#cbd5e1', marginBottom: 6 }}>Debug</div>
          <div>q: {q}</div>
          <div>searchMode: {searchMode}</div>
          <div>page: {page}</div>
          <div>limit: {limit}</div>
          <div>useInternalScroll: {String(useInternalScroll)}</div>
          <div>listQuery.isFetching: {String(listQuery.isFetching)}</div>
          <div>listQuery.data: {JSON.stringify((listQuery.data as any) ?? {}, null, 2)}</div>
          <div>traktQuery.data: {JSON.stringify((traktQuery.data as any) ?? {}, null, 2)}</div>
                          </div>
                        )}

      <div style={{ display: 'flex', justifyContent: 'space-between', alignItems: 'center' }}>
        <BulkActions
        statusFilter={statusFilter}
        onStatusFilterChange={setStatusFilter}
        selectedCount={Object.keys(selected).length}
        cacheSelectedCount={Object.values(selected).filter(item => item.source === 'cache').length}
        working={working}
        onDeleteSelected={handleDeleteSelected}
        onRequestSelected={handleRequestSelected}
        onFullPrune={handleFullPrune}
        onConvertAmbiguous={handleConvertAmbiguous}
        />
        <div style={{ marginLeft: 12 }}>
          <label style={{ color: '#cbd5e1', marginRight: 8 }}>Internal table scroll</label>
          <input type="checkbox" checked={!!useInternalScroll} onChange={e => setUseInternalScroll(e.currentTarget.checked ? true : undefined)} />
                      </div>
      </div>

      {searchMode === 'trakt' && (
        <div style={{ marginTop: 8 }}>
          <div className="trakt-badge" role="status" aria-live="polite">
            <span>Trakt search active</span>
            <button className="clear-btn" onClick={() => { 
              setSearchMode('cache'); 
              setTraktResults([]); 
              setYears(''); 
              setGenres(''); 
              setLanguages(''); 
              setRatings(''); 
              setPage(1); 
              setNewCachedCount(0) 
            }} aria-label="Switch to cache search">Switch to Cache</button>
          </div>
        </div>
      )}

      {newCachedCount > 0 && (
        <div style={{ marginTop: 8 }}>
          <button className="btn btn-primary" onClick={() => { queryClient.invalidateQueries(['cache-content']); setNewCachedCount(0) }}>
            Refresh cached items ({newCachedCount})
          </button>
        </div>
      )}

      <DataTable
        rows={pagedRows}
        loading={listQuery.isLoading}
        selected={selected}
        onSelectAll={handleSelectAll}
        onToggleSelection={toggleSelection}
        onSort={handleHeaderSort}
        onOpenDetails={openDetails}
        onOpenTorrents={setTorrentsKey}
        onPrecache={handlePrecache}
        working={working}
        useInternalScroll={useInternalScroll}
      />

      {(() => {
        let totalPages
        if (searchMode === 'trakt') {
          totalPages = Math.max(1, Math.ceil(visibleRows.length / limit))
        } else if (totalCached != null) {
          totalPages = Math.max(1, Math.ceil(totalCached / limit))
        } else {
          // if backend didn't provide total, use hasMore flag to expose next page
          totalPages = page + (hasMoreCached ? 1 : 0)
        }
        return (
      <div style={{ display: 'flex', justifyContent: 'space-between', alignItems: 'center', marginTop: 12 }}>
        <div style={{ color: '#94a3b8' }}>Showing {pagedRows.length} of {searchMode === 'trakt' ? (visibleRows.length) : totalCached} entries</div>
        <Pagination
          currentPage={page}
          totalPages={totalPages}
          onPageChange={setPage}
        />
      </div>
        )
      })()}

      <TorrentsModal open={modalOpen} onClose={closeModal} cacheKey={torrentsKey} />
      <ConfirmationDialog
        isOpen={confirmationDialog.isOpen}
        title={confirmationDialog.title}
        message={confirmationDialog.message}
        onConfirm={confirmationDialog.onConfirm}
        onCancel={() => setConfirmationDialog({ isOpen: false, title: '', message: '', onConfirm: () => {} })}
      />
    </div>
  )
}

function normalizeTitle(title: string) {
  return title.toLowerCase().replace(/\s+/g, '_')
}

function stripSeriesSuffix(title: string) {
  // Remove appended episode counts like " (30/52 episodes)" or " (Series)"
  return title.replace(/\s*\((?:\d+\/\d+\s+episodes|Series)\)\s*$/i, '').trim()
}
