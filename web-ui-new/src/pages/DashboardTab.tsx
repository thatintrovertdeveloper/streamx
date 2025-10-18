import React, { useState } from 'react'
import { useQuery, useQueryClient } from '@tanstack/react-query'
import api from '../services/api'
import { useNotifications } from '../components/NotificationProvider'
import StatsGrid from '../components/StatsGrid'
import DataTable from '../components/DataTable'
import Pagination from '../components/Pagination'
import ConfirmationDialog from '../components/ConfirmationDialog'
import { CacheItem, SelectedItem, CombinedRow } from '../types'

export default function DashboardTab() {
  const { showNotification } = useNotifications()
  const queryClient = useQueryClient()
  
  const [page, setPage] = useState(1)
  const [limit] = useState(50)
  const [searchQuery, setSearchQuery] = useState('')
  const [submittedQuery, setSubmittedQuery] = useState('')
  const [contentType, setContentType] = useState<string>('')
  const [selected, setSelected] = useState<Record<string, SelectedItem>>({})
  const [working, setWorking] = useState(false)
  const [statusFilter, setStatusFilter] = useState<'all' | 'cached' | 'not_cached'>('all')
  const [sortKey, setSortKey] = useState<'title' | 'type' | 'year' | 'status'>('title')
  const [sortDir, setSortDir] = useState<'asc' | 'desc'>('asc')
  const [useInternalScroll, setUseInternalScroll] = useState<boolean | undefined>(undefined)
  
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
      if (payload && typeof payload === 'object' && payload.data) {
        payload = payload.data
      }
      return payload as any
    },
  })

  const listQuery = useQuery({
    queryKey: ['cache-content', page, limit, submittedQuery, contentType],
    queryFn: async () => {
      const params: any = { page, limit }
      if (submittedQuery.trim()) params.search = submittedQuery.trim()
      if (contentType) params.type = contentType
      
      const res = await api.get<any>('/api/cache/content', params)
      
      let payload: any = res.data
      if (payload && typeof payload === 'object' && payload.data) {
        payload = payload.data
      }
      
      const content = payload.content || []
      const pagination = payload.pagination || {}
      const total = payload.total ?? payload.count ?? payload.total_items ?? pagination.total_count ?? null
      const total_pages = pagination.total_pages ?? null
      const server_limit = pagination.limit ?? params.limit
      const hasMore = total_pages != null ? (page < total_pages) : false
      
      return { content, total, total_pages, server_limit, hasMore } as any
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
      const m = title.match(/(?:\(|\b)(19\d{2}|20\d{2})(?:\)|\b)/)
      if (m) return Number(m[1])
      return undefined
    }

    return cachedContent.map((item: CacheItem) => {
      const yearFromCache = (item as any).year ?? undefined
      const year = yearFromCache ?? extractYearFromTitle(item.title)
      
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
  }, [cachedContent])

  const filteredRows = React.useMemo(() => {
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
      
      primaryResult *= dir
      
      if (primaryResult === 0 && sortKey !== 'title') {
        return a.title.localeCompare(b.title)
      }
      
      return primaryResult
    })
  }, [filteredRows, sortKey, sortDir])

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
    setConfirmationDialog({
      isOpen: true,
      title: 'Confirm Deletion',
      message: `Are you sure you want to delete ${Object.keys(selected).length} selected items? This action cannot be undone.`,
      onConfirm: async () => {
        setConfirmationDialog({ isOpen: false, title: '', message: '', onConfirm: () => {} })
        try {
          setWorking(true)
          for (const item of Object.values(selected)) {
            if (item.source === 'cache' && item.cache_key) {
              await api.delete(`/api/cache/content/${item.cache_key}`)
            }
          }
          setSelected({})
          await listQuery.refetch()
          await statsQuery.refetch()
          showNotification('success', 'Selected items deleted successfully')
        } catch (error) {
          showNotification('error', 'Failed to delete some items')
        } finally {
          setWorking(false)
        }
      }
    })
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
          showNotification('success', 'Full DB prune triggered (runs in background)')
        } catch (error) {
          showNotification('error', 'Failed to trigger database prune')
        } finally {
          setWorking(false)
        }
      }
    })
  }

  return (
    <div className="dashboard-tab">
      <div className="tab-header">
        <h2>Dashboard</h2>
        <p>Overview of cached content and database statistics</p>
      </div>

      {/* Stats */}
      {statsQuery.isLoading && (
        <div className="loading-state">
          <div className="loading-spinner"></div>
          <p>Loading statistics...</p>
        </div>
      )}
      
      {statsQuery.isError && (
        <div className="error-state">
          <p>Failed to load statistics: {statsQuery.error?.message}</p>
        </div>
      )}
      
      {statsQuery.data && (
        <>
          <StatsGrid
            movies={statsQuery.data?.total_movies ?? 0}
            series={statsQuery.data?.total_series ?? 0}
            torrents={statsQuery.data?.total_torrents ?? 0}
            dbSize={statsQuery.data?.database_size_mb ?? 0}
          />
          
          {/* Debug Panel - Remove in production */}
          <div className="debug-panel" style={{ marginTop: '20px', padding: '10px', backgroundColor: '#1f2937', borderRadius: '4px', fontSize: '12px' }}>
            <h4>Debug Info:</h4>
            <pre>{JSON.stringify(statsQuery.data, null, 2)}</pre>
            <button 
              className="btn btn-sm btn-secondary" 
              onClick={async () => {
                try {
                  const response = await api.get('/api/cache/debug')
                  console.log('Debug response:', response.data)
                  alert('Debug info logged to console')
                } catch (error) {
                  console.error('Debug error:', error)
                  alert('Debug failed: ' + error)
                }
              }}
            >
              Debug Database
            </button>
            <button 
              className="btn btn-sm btn-secondary" 
              onClick={async () => {
                try {
                  console.log('Testing pagination...')
                  const page1 = await api.get('/api/cache/content', { page: 1, limit: 5 })
                  const page2 = await api.get('/api/cache/content', { page: 2, limit: 5 })
                  console.log('Page 1:', page1.data)
                  console.log('Page 2:', page2.data)
                  alert('Pagination test logged to console')
                } catch (error) {
                  console.error('Pagination test error:', error)
                  alert('Pagination test failed: ' + error)
                }
              }}
            >
              Test Pagination
            </button>
          </div>
        </>
      )}

      {/* Search Controls */}
      <div className="search-controls">
        <form onSubmit={handleSubmit} className="search-form">
          <input
            type="text"
            placeholder="Search cached content..."
            value={searchQuery}
            onChange={(e) => setSearchQuery(e.target.value)}
            className="search-input"
          />
          <select
            value={contentType}
            onChange={(e) => setContentType(e.target.value)}
            className="content-type-select"
          >
            <option value="">All Types</option>
            <option value="movie">Movies</option>
            <option value="series">Series</option>
          </select>
          <button type="submit" className="btn btn-primary" disabled={listQuery.isFetching}>
            {listQuery.isFetching ? 'Searching...' : 'Search'}
          </button>
        </form>
      </div>

      {/* Bulk Actions */}
      <div className="bulk-actions-bar">
        <div className="filter-group">
          <label>Filter:</label>
          <select
            value={statusFilter}
            onChange={(e) => setStatusFilter(e.target.value as any)}
            className="filter-select"
          >
            <option value="all">All Items</option>
            <option value="cached">Cached Only</option>
            <option value="not_cached">Not Cached</option>
          </select>
        </div>

        <div className="bulk-actions">
          <span className="selection-count">
            {Object.keys(selected).length} selected
          </span>
          <button
            className="btn btn-sm btn-danger"
            onClick={handleDeleteSelected}
            disabled={Object.keys(selected).length === 0 || working}
          >
            Delete Selected
          </button>
          <button
            className="btn btn-sm btn-warning"
            onClick={handleFullPrune}
            disabled={working}
          >
            Full DB Prune
          </button>
        </div>

        <div className="view-controls">
          <label>
            <input
              type="checkbox"
              checked={!!useInternalScroll}
              onChange={(e) => setUseInternalScroll(e.currentTarget.checked ? true : undefined)}
            />
            Internal Scroll
          </label>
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

      {/* Pagination */}
      {(() => {
        let totalPages
        if (totalCached != null) {
          totalPages = Math.max(1, Math.ceil(totalCached / limit))
        } else {
          totalPages = page + (hasMoreCached ? 1 : 0)
        }
        return (
          <div className="pagination-section">
            <div className="page-info">
              Showing {visibleRows.length} of {totalCached} entries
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
