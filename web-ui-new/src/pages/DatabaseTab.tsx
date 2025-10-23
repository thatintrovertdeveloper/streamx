import React, { useState } from 'react'
import { useQuery, useQueryClient } from '@tanstack/react-query'
import api from '../services/api'
import { useNotifications } from '../components/NotificationProvider'
import StatsGrid from '../components/StatsGrid'
import DataTable from '../components/DataTable'
import Pagination from '../components/Pagination'
import ConfirmationDialog from '../components/ConfirmationDialog'
import { CacheItem, SelectedItem, CombinedRow } from '../types'

export default function DatabaseTab() {
  const { showNotification } = useNotifications()
  const queryClient = useQueryClient()
  
  const [page, setPage] = useState(1)
  const [limit] = useState(50)
  const [useInternalScroll, setUseInternalScroll] = useState<boolean | undefined>(undefined)
  const [searchQuery, setSearchQuery] = useState('')
  const [submittedQuery, setSubmittedQuery] = useState('')
  const [contentType, setContentType] = useState<string>('')
  const [selected, setSelected] = useState<Record<string, SelectedItem>>({})
  const [working, setWorking] = useState(false)
  const [sortKey, setSortKey] = useState<'title' | 'type' | 'year' | 'torrents' | 'created_at'>('title')
  const [sortDir, setSortDir] = useState<'asc' | 'desc'>('asc')
  
  const [confirmationDialog, setConfirmationDialog] = useState<{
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
    queryKey: ['cache-content', page, limit, submittedQuery, contentType],
    queryFn: async () => {
      const params: any = { page, limit: limit + 1 }
      if (submittedQuery.trim()) params.search = submittedQuery.trim()
      if (contentType) params.type = contentType
      
      const res = await api.get<any>('/api/cache/content', params)
      let payload: any = res.data
      if (payload && typeof payload === 'object' && payload.data) payload = payload.data
      
      const content = payload.content || []
      const pagination = payload.pagination || {}
      const total = payload.total ?? payload.count ?? payload.total_items ?? pagination.total_count ?? null
      const total_pages = pagination.total_pages ?? null
      const server_limit = pagination.limit ?? params.limit
      const hasMore = total == null ? (content.length > params.limit) : false
      const pageContent = (content.length > params.limit) ? content.slice(0, params.limit) : content
      
      return { content: pageContent, total, total_pages, server_limit, hasMore } as any
    },
    staleTime: 0,
  })

  // SSE: listen for server cache updates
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
        if (payload.action === 'upsert' || payload.action === 'delete') {
          queryClient.invalidateQueries({ queryKey: ['cache-content'] })
          queryClient.invalidateQueries({ queryKey: ['cache-stats'] })
        }
      } catch (err) {
        // ignore
      }
    }

    es.addEventListener('cache_updated', handleUpdate)
    es.addEventListener('cache_deleted', handleUpdate)

    es.onerror = () => {
      if (es) { try { es.close() } catch {} }
      es = null
    }

    return () => { if (es) { try { es.close() } catch {} } }
  }, [queryClient])

  const cachedContent = (listQuery.data as any)?.content ?? []
  const totalCached = (listQuery.data as any)?.total ?? null
  const hasMoreCached = (listQuery.data as any)?.hasMore ?? false

  const combinedRows = React.useMemo<CombinedRow[]>(() => {
    const extractYearFromTitle = (title: string): number | undefined => {
      if (!title) return undefined
      // look for a 4-digit year like (2020) or 2020
      const m = title.match(/(?:\(|\b)(19\d{2}|20\d{2})(?:\)|\b)/)
      if (m) return Number(m[1])
      return undefined
    }

    // Process each item directly from the backend (backend already provides grouped series)
    const result: CombinedRow[] = []

    cachedContent.forEach((item: CacheItem) => {
      const yearFromCache = (item as any).year ?? undefined
      const year = yearFromCache ?? extractYearFromTitle(item.title)
      
      // For series, use the backend-provided data directly
      if (item.content_type === 'series') {
        result.push({
          key: item.cache_key,
          source: 'cache',
          title: item.title, // Use the backend title which already has episode count
          imdb_id: item.imdb_id,
          content_type: item.content_type,
          torrents: item.torrent_count, // Use the backend-provided torrent count
          created_at: item.created_at,
          status: 'Cached',
          cache_key: item.cache_key,
          cacheItem: item,
          year,
          isSeriesGroup: true,
          episodeCount: 0, // Will be populated when episodes are loaded
          episodes: [] // Will be populated when episodes are loaded
        })
      } else {
        // For movies, add as individual entries
        result.push({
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
        })
      }
    })

    return result
  }, [cachedContent])

  const filteredRows = React.useMemo(() => {
    // Filter by content type
    let filtered = combinedRows
    if (contentType === 'movie') {
      filtered = filtered.filter(row => row.content_type === 'movie')
    } else if (contentType === 'series') {
      filtered = filtered.filter(row => row.content_type === 'series')
    }
    return filtered
  }, [combinedRows, contentType])

  const visibleRows = React.useMemo(() => {
    const dir = sortDir === 'asc' ? 1 : -1
    return [...filteredRows].sort((a, b) => {
      let primaryResult = 0
      
      switch (sortKey) {
        case 'type':
          primaryResult = a.content_type.localeCompare(b.content_type)
          break
        case 'year':
          primaryResult = ((a.year || 0) - (b.year || 0))
          break
        case 'torrents':
          primaryResult = ((a.torrents || 0) - (b.torrents || 0))
          break
        case 'created_at':
          primaryResult = new Date(a.created_at || 0).getTime() - new Date(b.created_at || 0).getTime()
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

  const handleHeaderSort = (column: 'title' | 'type' | 'year' | 'torrents' | 'created_at') => {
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

  const handleSelectAll = (checked: boolean) => {
    const next: Record<string, SelectedItem> = {}
    if (checked) {
      for (const row of visibleRows) {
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

  const handleSubmit = (e: React.FormEvent) => {
    e.preventDefault()
    setPage(1)
    setSubmittedQuery(searchQuery)
    queryClient.invalidateQueries({ queryKey: ['cache-content'] })
    listQuery.refetch()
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

  const handlePruneSelected = async () => {
    if (Object.keys(selected).length === 0) {
      showNotification('error', 'Please select entries to prune.')
      return
    }
    try {
      setWorking(true)
      let success = 0
      let failed = 0
      for (const item of Object.values(selected)) {
        if (!item.cache_key) continue
        try {
          const res = await api.post(`/api/cache/item/${encodeURIComponent(item.cache_key)}/prune`)
          if (res.data?.status === 'success') success++
          else failed++
        } catch {
          failed++
        }
      }
      showNotification('success', `Pruned ${success} entr${success===1?'y':'ies'}${failed?`, ${failed} failed`:''}.`)
      setSelected({})
      await Promise.all([statsQuery.refetch(), listQuery.refetch()])
    } finally {
      setWorking(false)
    }
  }

  const handleFetchInfohashSelected = async () => {
    if (Object.keys(selected).length === 0) {
      showNotification('error', 'Please select entries to fetch infohashes for.')
      return
    }
    try {
      setWorking(true)
      const cacheKeys = Object.values(selected).map(s => s.cache_key).filter(Boolean)
      const res = await api.post('/api/cache/infohash/fetch', { scope: 'selected', cacheKeys })
      const data = res.data?.data || {}
      showNotification('success', `Fetched infohashes: processed ${data.processed || 0}, new ${data.fetched || 0}.`)
      await listQuery.refetch()
    } catch (e) {
      showNotification('error', 'Failed to fetch infohashes. Please try again.')
    } finally {
      setWorking(false)
    }
  }

  const handleFetchInfohashAll = async () => {
    try {
      setWorking(true)
      const res = await api.post('/api/cache/infohash/fetch', { scope: 'all' })
      const data = res.data?.data || {}
      showNotification('success', `Fetched infohashes for entire DB: processed ${data.processed || 0}, new ${data.fetched || 0}.`)
      await listQuery.refetch()
    } catch (e) {
      showNotification('error', 'Failed to fetch infohashes for entire DB.')
    } finally {
      setWorking(false)
    }
  }


  const handleRenewTorrents = async () => {
    if (Object.keys(selected).length === 0) {
      showNotification('error', 'Please select items to renew torrents for.')
      return
    }
    
    try {
      setWorking(true)
      
      // Refresh each selected item individually
      // This queries indexers for each specific IMDB ID and adds new torrents
      for (const item of Object.values(selected)) {
        if (item.imdb_id) {
          // Find the corresponding row to get the year
          const row = combinedRows.find(r => r.key === item.key)
          await api.post('/api/cache/refresh', {
            imdb_id: item.imdb_id,
            title: item.title,
            content_type: item.content_type,
            year: row?.year
          })
        }
      }
      
      showNotification('success', `Refreshed torrents for ${Object.keys(selected).length} items from indexers.`)
      setSelected({})
      await listQuery.refetch()
    } catch (error) {
      showNotification('error', 'Failed to refresh torrents. Please try again.')
    } finally {
      setWorking(false)
    }
  }

  const handleForceRefresh = async () => {
    if (Object.keys(selected).length === 0) {
      showNotification('error', 'Please select items to force refresh.')
      return
    }
    
    try {
      setWorking(true)
      
      // Force refresh each selected item using targeted cache key refresh
      let successCount = 0
      let errorCount = 0
      
      for (const item of Object.values(selected)) {
        if (item.cache_key) {
          try {
            // Use the new targeted refresh endpoint for specific cache keys
            const response = await api.post(`/api/cache/refresh/${encodeURIComponent(item.cache_key)}`)
            
            if (response.data?.status === 'success') {
              successCount++
            } else {
              errorCount++
            }
          } catch (itemError) {
            console.error(`Failed to refresh ${item.title}:`, itemError)
            errorCount++
          }
        } else if (item.imdb_id) {
          // Fallback to full refresh if no cache key available
          try {
            const row = combinedRows.find(r => r.key === item.key)
            const response = await api.post('/api/cache/refresh', {
              imdb_id: item.imdb_id,
              title: item.title,
              content_type: item.content_type,
              year: row?.year
            })
            
            if (response.data?.status === 'success') {
              successCount++
            } else {
              errorCount++
            }
          } catch (itemError) {
            console.error(`Failed to refresh ${item.title}:`, itemError)
            errorCount++
          }
        }
      }
      
      if (successCount > 0) {
        showNotification('success', `Force refreshed ${successCount} items. ${errorCount > 0 ? `${errorCount} failed.` : ''}`)
        setSelected({})
        await listQuery.refetch()
      } else {
        showNotification('error', `Failed to refresh all ${errorCount} items.`)
      }
    } catch (error) {
      showNotification('error', 'Failed to force refresh items. Please try again.')
    } finally {
      setWorking(false)
    }
  }

  const handleFindMissing = async () => {
    const seriesItems = Object.values(selected).filter(item => item.content_type === 'series')
    if (seriesItems.length === 0) {
      showNotification('error', 'Please select series items to find missing episodes.')
      return
    }
    
    try {
      setWorking(true)
      for (const item of seriesItems) {
        if (item.imdb_id) {
          // Use the correct endpoint for requesting missing episodes
          await api.post(`/api/cache/series/${item.imdb_id}/request-missing`)
        }
      }
      showNotification('success', `Finding missing episodes for ${seriesItems.length} series.`)
      setSelected({})
      await listQuery.refetch()
    } catch (error) {
      showNotification('error', 'Failed to find missing episodes. Please try again.')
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

      {/* Simple Search Form */}
      <form onSubmit={handleSubmit} style={{ 
        marginBottom: '20px', 
        display: 'flex', 
        gap: '10px', 
        alignItems: 'center',
        width: '100%'
      }}>
        <input
          type="search"
          placeholder="Search cached content..."
          value={searchQuery}
          onChange={e => setSearchQuery(e.target.value)}
          style={{ 
            padding: '8px 12px', 
            border: '1px solid #374151', 
            borderRadius: '4px', 
            backgroundColor: '#1f2937', 
            color: '#f9fafb',
            flex: '1',
            minWidth: '200px'
          }}
        />
        <select
          value={contentType}
          onChange={e => setContentType(e.target.value)}
          style={{ 
            padding: '8px 12px', 
            border: '1px solid #374151', 
            borderRadius: '4px', 
            backgroundColor: '#1f2937', 
            color: '#f9fafb',
            minWidth: '120px'
          }}
        >
          <option value="">All types</option>
          <option value="movie">Movies</option>
          <option value="series">Series</option>
        </select>
        <button 
          type="submit" 
          style={{ 
            padding: '8px 16px', 
            backgroundColor: '#3b82f6', 
            color: 'white', 
            border: 'none', 
            borderRadius: '4px',
            cursor: 'pointer',
            whiteSpace: 'nowrap'
          }}
        >
          Search Cache
        </button>
      </form>

      {/* Simple Bulk Actions */}
      <div style={{ 
        display: 'flex', 
        justifyContent: 'space-between', 
        alignItems: 'center', 
        marginBottom: '20px',
        padding: '15px',
        backgroundColor: '#1f2937',
        borderRadius: '8px',
        border: '1px solid #374151'
      }}>
        <div style={{ display: 'flex', gap: '15px', alignItems: 'center' }}>
          {/* Action buttons */}
          <div style={{ display: 'flex', gap: '10px', alignItems: 'center' }}>
              <button
                disabled={Object.keys(selected).length === 0 || working}
                onClick={handleRenewTorrents}
                title="Renew torrents for selected items - adds new torrents without removing existing ones"
                style={{ 
                  padding: '6px 12px', 
                  backgroundColor: '#3b82f6', 
                  color: 'white', 
                  border: 'none', 
                  borderRadius: '4px',
                  cursor: 'pointer',
                  fontSize: '14px',
                  opacity: (Object.keys(selected).length === 0 || working) ? 0.5 : 1
                }}
              >
                Renew Torrents
              </button>

              <button
                disabled={Object.keys(selected).length === 0 || working}
                onClick={handlePruneSelected}
                title="Prune selected entries to Top N based on current filters"
                style={{ 
                  padding: '6px 12px', 
                  backgroundColor: '#0ea5e9', 
                  color: 'white', 
                  border: 'none', 
                  borderRadius: '4px',
                  cursor: 'pointer',
                  fontSize: '14px',
                  opacity: (Object.keys(selected).length === 0 || working) ? 0.5 : 1
                }}
              >
                Prune to Top N
              </button>

            <button
              disabled={Object.keys(selected).length === 0 || working}
              onClick={handleForceRefresh}
              title="Force refresh selected items - bypasses existing cache and queries indexers again for new torrents"
              style={{ 
                padding: '6px 12px', 
                backgroundColor: '#f59e0b', 
                color: 'white', 
                border: 'none', 
                borderRadius: '4px',
                cursor: 'pointer',
                fontSize: '14px',
                opacity: (Object.keys(selected).length === 0 || working) ? 0.5 : 1
              }}
            >
              Force Refresh
            </button>

            <button
              disabled={Object.values(selected).filter(item => item.content_type === 'series').length === 0 || working}
              onClick={handleFindMissing}
              style={{ 
                padding: '6px 12px', 
                backgroundColor: '#8b5cf6', 
                color: 'white', 
                border: 'none', 
                borderRadius: '4px',
                cursor: 'pointer',
                fontSize: '14px',
                opacity: (Object.values(selected).filter(item => item.content_type === 'series').length === 0 || working) ? 0.5 : 1
              }}
            >
              Find Missing
              </button>

              <button
                disabled={Object.keys(selected).length === 0 || working}
                onClick={handleFetchInfohashSelected}
                title="Fetch infohashes for selected entries"
                style={{ 
                  padding: '6px 12px', 
                  backgroundColor: '#059669', 
                  color: 'white', 
                  border: 'none', 
                  borderRadius: '4px',
                  cursor: 'pointer',
                  fontSize: '14px',
                  opacity: (Object.keys(selected).length === 0 || working) ? 0.5 : 1
                }}
              >
                Fetch Infohashes (Selected)
              </button>

              <button
              disabled={Object.values(selected).filter(item => item.source === 'cache').length === 0 || working}
              onClick={handleDeleteSelected}
              style={{ 
                padding: '6px 12px', 
                backgroundColor: '#dc2626', 
                color: 'white', 
                border: 'none', 
                borderRadius: '4px',
                cursor: 'pointer',
                fontSize: '14px',
                opacity: (Object.values(selected).filter(item => item.source === 'cache').length === 0 || working) ? 0.5 : 1
              }}
            >
              Delete selected
              </button>

              <button
              disabled={working}
              onClick={handleFullPrune}
              style={{ 
                padding: '6px 12px', 
                backgroundColor: '#ea580c', 
                color: 'white', 
                border: 'none', 
                borderRadius: '4px',
                cursor: 'pointer',
                fontSize: '14px',
                opacity: working ? 0.5 : 1
              }}
            >
              Full DB Prune
              </button>

              <button
                disabled={working}
                onClick={handleFetchInfohashAll}
                title="Fetch infohashes for all cache entries"
                style={{ 
                  padding: '6px 12px', 
                  backgroundColor: '#10b981', 
                  color: 'white', 
                  border: 'none', 
                  borderRadius: '4px',
                  cursor: 'pointer',
                  fontSize: '14px',
                  opacity: working ? 0.5 : 1
                }}
              >
                Fetch Infohashes (All)
              </button>
          </div>

          {working && (
            <div style={{ color: '#fbbf24', fontSize: '14px' }}>
              Working…
            </div>
          )}
            </div>

        <div style={{ display: 'flex', alignItems: 'center', gap: '8px' }}>
          <label style={{ color: '#d1d5db', fontSize: '14px' }}>Internal table scroll</label>
                <input
                  type="checkbox"
                  checked={!!useInternalScroll}
            onChange={e => setUseInternalScroll(e.currentTarget.checked ? true : undefined)}
            style={{ transform: 'scale(1.2)' }}
                />
            </div>
          </div>

          {/* Data Table */}
              <DataTable
                rows={visibleRows}
                loading={listQuery.isLoading}
                selected={selected}
                onSelectAll={handleSelectAll}
                onToggleSelection={toggleSelection}
                onSort={handleHeaderSort}
              />

      {/* Simple Pagination */}
          {(() => {
            let totalPages
            if (totalCached != null) {
              totalPages = Math.max(1, Math.ceil(totalCached / limit))
            } else {
          // if backend didn't provide total, use hasMore flag to expose next page
              totalPages = page + (hasMoreCached ? 1 : 0)
            }
            return (
          <div style={{ 
            display: 'flex', 
            justifyContent: 'space-between', 
            alignItems: 'center', 
            marginTop: '20px',
            padding: '15px',
            backgroundColor: '#1f2937',
            borderRadius: '8px',
            border: '1px solid #374151'
          }}>
            <div style={{ color: '#d1d5db', fontSize: '14px' }}>
              Showing {visibleRows.length} of {totalCached || 'unknown'} entries
                </div>
                <Pagination
                  currentPage={page}
                  totalPages={totalPages}
                  onPageChange={setPage}
                />
              </div>
            )
          })()}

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
