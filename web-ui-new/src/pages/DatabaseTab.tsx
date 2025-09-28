import React, { useState } from 'react'
import { useNavigate } from 'react-router-dom'
import { useQuery, useMutation, useQueryClient } from '@tanstack/react-query'
import api from '../services/api'
import { useNotifications } from '../components/NotificationProvider'
import StatsGrid from '../components/StatsGrid'
import DataTable from '../components/DataTable'
import Pagination from '../components/Pagination'
import ConfirmationDialog from '../components/ConfirmationDialog'
import DatabaseMaintenancePanel from '../components/DatabaseMaintenancePanel'
import DatabaseAnalytics from '../components/DatabaseAnalytics'
import DatabaseFilters from '../components/DatabaseFilters'
import DatabaseTestSuite from '../components/DatabaseTestSuite'
import { CacheItem, SelectedItem, CombinedRow } from '../types'

export default function DatabaseTab() {
  const { showNotification } = useNotifications()
  const queryClient = useQueryClient()
  const navigate = useNavigate()
  
  // Helper function to format bytes
  const formatBytes = (bytes: number): string => {
    if (bytes === 0) return '0 Bytes'
    const k = 1024
    const sizes = ['Bytes', 'KB', 'MB', 'GB', 'TB']
    const i = Math.floor(Math.log(bytes) / Math.log(k))
    return parseFloat((bytes / Math.pow(k, i)).toFixed(2)) + ' ' + sizes[i]
  }
  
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
  
  // Enhanced filters
  const [qualityFilter, setQualityFilter] = useState<string>('')
  const [yearRange, setYearRange] = useState<{ min: number; max: number }>({ min: 1900, max: new Date().getFullYear() + 1 })
  const [activeView, setActiveView] = useState<'table' | 'analytics' | 'maintenance' | 'testing'>('table')
  
  // Advanced filters
  const [dimensionFilter, setDimensionFilter] = useState<string>('')
  const [minSeeders, setMinSeeders] = useState<number>(0)
  const [maxSeeders, setMaxSeeders] = useState<number>(0)
  const [hasMagnet, setHasMagnet] = useState<boolean | null>(null)
  const [minTorrents, setMinTorrents] = useState<number>(0)
  const [maxTorrents, setMaxTorrents] = useState<number>(0)

  // Modal state for cached content
  const [cachedContentModal, setCachedContentModal] = useState<{
    isOpen: boolean
    title: string
    imdbId: string
    type: string
    cacheKey: string
    torrents: any[]
  }>({
    isOpen: false,
    title: '',
    imdbId: '',
    type: '',
    cacheKey: '',
    torrents: []
  })
  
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
          queryClient.invalidateQueries(['cache-content'])
          queryClient.invalidateQueries(['cache-stats'])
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
      // Try multiple patterns for year extraction
      const patterns = [
        /\((\d{4})\)/,           // (2023)
        /\[(\d{4})\]/,           // [2023]
        /\b(\d{4})\b/,           // 2023
        /(\d{4})\s*$/,           // 2023 at end
        /(\d{4})\s*:/,           // 2023: at start
        /\((\d{4})\s*-\s*\d{4}\)/, // (2023-2024)
      ]
      
      for (const pattern of patterns) {
        const match = title.match(pattern)
        if (match) {
          const year = Number(match[1])
          // Validate year range
          if (year >= 1900 && year <= new Date().getFullYear() + 5) {
            return year
          }
        }
      }
      return undefined
    }

    return cachedContent.map((item: any) => {
      const yearFromCache = item.year ?? undefined
      const year = yearFromCache ?? extractYearFromTitle(item.title)
      
      return {
        key: item.cache_key,
        source: 'cache',
        title: item.title,
        imdb_id: item.imdb_id,
        content_type: item.content_type,
        torrents: item.torrent_count,
        created_at: item.created_at,
        last_accessed: item.last_accessed,
        status: 'Cached',
        cache_key: item.cache_key,
        cacheItem: item,
        year,
        season: item.season,
        episode: item.episode,
        is_episode: item.is_episode,
        series_title: item.series_title,
        seeders: item.seeders,
        best_quality: item.best_quality,
        max_seeders: item.max_seeders,
        has_magnet: item.has_magnet,
        dimension: item.dimension,
      }
    })
  }, [cachedContent])

  const filteredRows = React.useMemo(() => {
    return combinedRows.filter(row => {
      // Status filter
      if (statusFilter === 'cached' && row.status !== 'Cached') return false
      if (statusFilter === 'not_cached' && row.status === 'Cached') return false
      
      // Content type filter
      if (contentType && row.content_type !== contentType) return false
      
      // Quality filter
      if (qualityFilter && row.best_quality !== qualityFilter) return false
      
      // Dimension filter
      if (dimensionFilter && row.dimension !== dimensionFilter) return false
      
      // Year range filter
      if (row.year && (row.year < yearRange.min || row.year > yearRange.max)) return false
      
      // Seeders filter
      if (minSeeders > 0 && (row.max_seeders || 0) < minSeeders) return false
      if (maxSeeders > 0 && (row.max_seeders || 0) > maxSeeders) return false
      
      // Torrent count filter
      if (minTorrents > 0 && (row.torrents || 0) < minTorrents) return false
      if (maxTorrents > 0 && (row.torrents || 0) > maxTorrents) return false
      
      // Magnet availability filter
      if (hasMagnet !== null && row.has_magnet !== hasMagnet) return false
      
      return true
    })
  }, [combinedRows, statusFilter, contentType, qualityFilter, dimensionFilter, yearRange, minSeeders, maxSeeders, minTorrents, maxTorrents, hasMagnet])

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
    queryClient.invalidateQueries(['cache-content'])
    listQuery.refetch()
  }

  const handleApplyFilters = () => {
    setPage(1)
    setSubmittedQuery(searchQuery)
    queryClient.invalidateQueries(['cache-content'])
    listQuery.refetch()
  }

  const handleResetFilters = () => {
    setSearchQuery('')
    setSubmittedQuery('')
    setContentType('')
    setStatusFilter('all')
    setQualityFilter('')
    setYearRange({ min: 1900, max: new Date().getFullYear() + 1 })
    setSortKey('title')
    setSortDir('asc')
    setPage(1)
    // Reset advanced filters
    setDimensionFilter('')
    setMinSeeders(0)
    setMaxSeeders(0)
    setHasMagnet(null)
    setMinTorrents(0)
    setMaxTorrents(0)
    queryClient.invalidateQueries(['cache-content'])
    listQuery.refetch()
  }

  const showCachedContent = async (item: CacheItem) => {
    if (!item.imdb_id) {
      showNotification('error', 'No IMDB ID available for this item')
      return
    }

    try {
      // Use the working torrents endpoint instead of the broken content detail endpoint
      const response = await api.get(`/api/cache/item/${encodeURIComponent(item.cache_key)}/torrents`)
      
      if (response.data && response.data.data && response.data.data.torrents) {
        // Open modal with cached content
        setCachedContentModal({
          isOpen: true,
          title: response.data.data.title || item.title,
          imdbId: response.data.data.imdb_id || item.imdb_id,
          type: response.data.data.content_type || item.content_type,
          cacheKey: response.data.data.cache_key || item.cache_key,
          torrents: response.data.data.torrents
        })
      } else {
        showNotification('error', 'No cached content found for this item')
      }
    } catch (error) {
      console.error('Failed to get cached content:', error)
      showNotification('error', 'Failed to load cached content')
    }
  }

  const openDetails = (item: CacheItem) => {
    if (item.imdb_id) {
      // Navigate to details page with item information
      const params = new URLSearchParams({
        title: encodeURIComponent(item.title),
        imdbId: item.imdb_id,
        type: item.content_type,
        cacheKey: encodeURIComponent(item.cache_key), // Properly encode the cache key
        fromDatabase: 'true' // Indicate this came from database tab
      })
      navigate(`/details?${params.toString()}`)
    } else {
      showNotification('error', 'No IMDB ID available for this item')
    }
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

  const handleBulkRefresh = async () => {
    setConfirmationDialog({
      isOpen: true,
      title: 'Confirm Refresh',
      message: `Are you sure you want to refresh ${Object.keys(selected).length} selected items? This will re-fetch torrent data.`,
      onConfirm: async () => {
        setConfirmationDialog({ isOpen: false, title: '', message: '', onConfirm: () => {} })
        try {
          setWorking(true)
          for (const item of Object.values(selected)) {
            if (item.source === 'cache' && item.cache_key) {
              // Trigger cache refresh for each item
              await api.post('/cache-refresh', { cache_key: item.cache_key })
            }
          }
          setSelected({})
          await listQuery.refetch()
          await statsQuery.refetch()
          showNotification('success', 'Selected items refreshed successfully')
        } catch (error) {
          showNotification('error', 'Failed to refresh some items')
        } finally {
          setWorking(false)
        }
      }
    })
  }

  const handleBulkExport = async () => {
    try {
      const selectedItems = Object.values(selected)
      const exportData = selectedItems.map(item => ({
        title: item.title,
        imdb_id: item.imdb_id,
        content_type: item.content_type,
        cache_key: item.cache_key
      }))
      
      const blob = new Blob([JSON.stringify(exportData, null, 2)], { type: 'application/json' })
      const url = URL.createObjectURL(blob)
      const a = document.createElement('a')
      a.href = url
      a.download = `torrent-cache-export-${new Date().toISOString().split('T')[0]}.json`
      document.body.appendChild(a)
      a.click()
      document.body.removeChild(a)
      URL.revokeObjectURL(url)
      
      showNotification('success', `Exported ${selectedItems.length} items successfully`)
    } catch (error) {
      showNotification('error', 'Failed to export selected items')
    }
  }

  const handleExportAll = async () => {
    try {
      const exportData = visibleRows.map(row => ({
        title: row.title,
        imdb_id: row.imdb_id,
        content_type: row.content_type,
        cache_key: row.cache_key,
        year: row.year,
        torrents: row.torrents,
        best_quality: row.best_quality,
        max_seeders: row.max_seeders,
        has_magnet: row.has_magnet,
        dimension: row.dimension,
        created_at: row.created_at
      }))
      
      const blob = new Blob([JSON.stringify(exportData, null, 2)], { type: 'application/json' })
      const url = URL.createObjectURL(blob)
      const a = document.createElement('a')
      a.href = url
      a.download = `torrent-cache-all-export-${new Date().toISOString().split('T')[0]}.json`
      document.body.appendChild(a)
      a.click()
      document.body.removeChild(a)
      URL.revokeObjectURL(url)
      
      showNotification('success', `Exported ${visibleRows.length} items successfully`)
    } catch (error) {
      showNotification('error', 'Failed to export all items')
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
    <div className="database-tab">
      <div className="tab-header">
        <h2>Database</h2>
        <p>Manage torrent database and cached content</p>
      </div>

      {/* View Navigation */}
      <div className="view-navigation">
        <div className="view-tabs">
          <button
            className={`view-tab ${activeView === 'table' ? 'active' : ''}`}
            onClick={() => setActiveView('table')}
          >
            <span className="tab-icon">📋</span>
            <span className="tab-label">Data Table</span>
          </button>
          <button
            className={`view-tab ${activeView === 'analytics' ? 'active' : ''}`}
            onClick={() => setActiveView('analytics')}
          >
            <span className="tab-icon">📊</span>
            <span className="tab-label">Analytics</span>
          </button>
          <button
            className={`view-tab ${activeView === 'maintenance' ? 'active' : ''}`}
            onClick={() => setActiveView('maintenance')}
          >
            <span className="tab-icon">🔧</span>
            <span className="tab-label">Maintenance</span>
          </button>
          <button
            className={`view-tab ${activeView === 'testing' ? 'active' : ''}`}
            onClick={() => setActiveView('testing')}
          >
            <span className="tab-icon">🧪</span>
            <span className="tab-label">Testing</span>
          </button>
        </div>
      </div>

      {/* Stats */}
      <StatsGrid
        movies={statsQuery.data?.total_movies ?? 0}
        series={statsQuery.data?.total_series ?? 0}
        torrents={statsQuery.data?.total_torrents ?? 0}
        dbSize={statsQuery.data?.database_size_mb ?? 0}
      />

      {/* Content based on active view */}
      {activeView === 'table' && (
        <>
          {/* Enhanced Filters */}
          <DatabaseFilters
            searchQuery={searchQuery}
            setSearchQuery={setSearchQuery}
            contentType={contentType}
            setContentType={setContentType}
            statusFilter={statusFilter}
            setStatusFilter={setStatusFilter}
            qualityFilter={qualityFilter}
            setQualityFilter={setQualityFilter}
            yearRange={yearRange}
            setYearRange={setYearRange}
            sortKey={sortKey}
            setSortKey={setSortKey}
            sortDir={sortDir}
            setSortDir={setSortDir}
            onApplyFilters={handleApplyFilters}
            onResetFilters={handleResetFilters}
            dimensionFilter={dimensionFilter}
            setDimensionFilter={setDimensionFilter}
            minSeeders={minSeeders}
            setMinSeeders={setMinSeeders}
            maxSeeders={maxSeeders}
            setMaxSeeders={setMaxSeeders}
            hasMagnet={hasMagnet}
            setHasMagnet={setHasMagnet}
            minTorrents={minTorrents}
            setMinTorrents={setMinTorrents}
            maxTorrents={maxTorrents}
            setMaxTorrents={setMaxTorrents}
          />

          {/* Bulk Actions */}
          <div className="bulk-actions-bar">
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
                onClick={handleBulkRefresh}
                disabled={Object.keys(selected).length === 0 || working}
              >
                Refresh Selected
              </button>
              <button
                className="btn btn-sm btn-info"
                onClick={handleBulkExport}
                disabled={Object.keys(selected).length === 0 || working}
              >
                Export Selected
              </button>
            </div>

            <div className="view-controls">
              <button
                className="btn btn-sm btn-outline"
                onClick={handleExportAll}
                disabled={working || visibleRows.length === 0}
              >
                Export All ({visibleRows.length})
              </button>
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
                onOpenDetails={openDetails}
                onShowCachedContent={showCachedContent}
                working={working}
                useInternalScroll={useInternalScroll}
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
        </>
      )}

      {activeView === 'analytics' && (
        <DatabaseAnalytics
          rows={combinedRows}
          loading={listQuery.isLoading}
        />
      )}

      {activeView === 'maintenance' && (
        <DatabaseMaintenancePanel
          onRefresh={() => {
            queryClient.invalidateQueries(['cache-content'])
            queryClient.invalidateQueries(['cache-stats'])
            listQuery.refetch()
            statsQuery.refetch()
          }}
        />
      )}

      {activeView === 'testing' && (
        <DatabaseTestSuite />
      )}

          <ConfirmationDialog
            isOpen={confirmationDialog.isOpen}
            title={confirmationDialog.title}
            message={confirmationDialog.message}
            onConfirm={confirmationDialog.onConfirm}
            onCancel={() => setConfirmationDialog({ isOpen: false, title: '', message: '', onConfirm: () => {} })}
          />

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
                  <div className="modal-info">
                    <p><strong>IMDB:</strong> {cachedContentModal.imdbId} | <strong>Type:</strong> {cachedContentModal.type} | <strong>Torrents:</strong> {cachedContentModal.torrents.length}</p>
                  </div>
                  <div className="modal-stats">
                    <strong>Cache Stats:</strong> {cachedContentModal.torrents.length} torrents found
                  </div>
                  <div className="modal-actions">
                    <button
                      className="btn btn-primary"
                      onClick={() => {
                        setCachedContentModal({...cachedContentModal, isOpen: false})
                        openDetails({
                          imdb_id: cachedContentModal.imdbId,
                          title: cachedContentModal.title,
                          content_type: cachedContentModal.type,
                          cache_key: cachedContentModal.cacheKey
                        })
                      }}
                    >
                      Open Full Details
                    </button>
                  </div>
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
                            <td className="torrent-title">{torrent.title || 'Unknown Title'}</td>
                            <td className="size">{formatBytes(torrent.size || 0)}</td>
                            <td className="seeds">{torrent.seeders || 0}</td>
                            <td>{torrent.leechers || 0}</td>
                            <td className="quality">{torrent.quality || 'Unknown'}</td>
                            <td className="resolution">{torrent.resolution || 'Unknown'}</td>
                            <td className="codec">{torrent.codec || 'Unknown'}</td>
                            <td className="audio">{torrent.audio || 'Unknown'}</td>
                            <td className="indexer">{torrent.indexer || 'Unknown'}</td>
                          </tr>
                        ))}
                      </tbody>
                    </table>
                  </div>
                </div>
              </div>
            </div>
          )}
        </div>
      )
    }
