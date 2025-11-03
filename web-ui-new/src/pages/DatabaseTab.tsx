import React, { useEffect, useState } from 'react'
import { useQueryClient } from '@tanstack/react-query'
import api from '../services/api'
import { useNotifications } from '../components/NotificationProvider'
import StatsGrid from '../components/StatsGrid'
import './DatabaseTab.css'
import DataTable from '../components/DataTable'
import Pagination from '../components/Pagination'
import ConfirmationDialog from '../components/ConfirmationDialog'
import { CacheItem, SelectedItem, CombinedRow } from '../types'
import { useCacheStats, useCacheContent } from '../hooks/useCacheQueries'
import { useCacheSSE } from '../hooks/useCacheSSE'
import { extractYearFromTitle } from '../utils/format'

export default function DatabaseTab() {
  const { showNotification } = useNotifications()
  const queryClient = useQueryClient()
  
  const [page, setPage] = useState(1)
  const [limit] = useState(50)
  const [useInternalScroll, setUseInternalScroll] = useState<boolean | undefined>(undefined)
  const [useClientSidePagination, setUseClientSidePagination] = useState<boolean>(false)
  const [searchQuery, setSearchQuery] = useState('')
  const [submittedQuery, setSubmittedQuery] = useState('')
  const [isDebouncing, setIsDebouncing] = useState(false)
  const [contentType, setContentType] = useState<string>('')
  const [selected, setSelected] = useState<Record<string, SelectedItem>>({})
  const [working, setWorking] = useState(false)
  const [sortKey, setSortKey] = useState<'title' | 'type'>('title')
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

  const statsQuery = useCacheStats()
  const listQuery = useCacheContent({ page, limit, submittedQuery, contentType, useClientSidePagination })
  useCacheSSE(queryClient)

  // Debug panel flag (set VITE_ENABLE_DEBUG_UI=true to enable)
  const debugEnabled = (import.meta as any).env?.VITE_ENABLE_DEBUG_UI === 'true'

  // Limit concurrency for bulk operations to avoid overloading backend
  const runWithConcurrency = async <T,>(items: T[], worker: (item: T) => Promise<void>, maxConcurrent = 5) => {
    const queue = [...items]
    const runners: Promise<void>[] = []
    const runNext = async (): Promise<void> => {
      const next = queue.shift()
      if (next === undefined) return
      await worker(next)
      if (queue.length > 0) {
        return runNext()
      }
    }
    for (let i = 0; i < Math.min(maxConcurrent, queue.length); i++) {
      runners.push(runNext())
    }
    await Promise.allSettled(runners)
  }

  // Resolve a single canonical cache_key for the selected entry (no broad imdb search)
  const resolveCanonicalKey = async (candidateKey: string | undefined): Promise<string | null> => {
    const safeKey = candidateKey || ''
    if (!safeKey) return null
    try {
      const resp = await api.get<any>(`/api/cache/item/${encodeURIComponent(safeKey)}/torrents`)
      const data = (resp.data && resp.data.data) ? resp.data.data : resp.data
      const canonicalFromPayload = data?.cache_key
      if (canonicalFromPayload && canonicalFromPayload !== safeKey) {
        return canonicalFromPayload
      }
      return safeKey
    } catch {
      // If lookup fails, fallback to the candidate key
      return safeKey
    }
  }

  // Expand a key for deletion: if group key, fetch underlying keys; else return the key itself
  const expandKeysForDeletion = async (candidateKey: string): Promise<string[]> => {
    const safe = candidateKey || ''
    if (!safe) return []
    if (safe.startsWith('series_') || safe.startsWith('movie_')) {
      // Guard against malformed IMDB IDs (avoid accidental cross-deletes)
      const parts = safe.split('_')
      const imdbPart = parts[1] || ''
      const validImdb = /^tt\d{7,}$/.test(imdbPart)
      if (!validImdb) {
        // Do not expand if IMDB looks invalid; let backend no-op on group key
        return [safe]
      }
      try {
        const endpoint = safe.startsWith('series_') ? `/api/cache/series/${encodeURIComponent(safe)}` : `/api/cache/movies/${encodeURIComponent(safe)}`
        const details = await api.get<any>(endpoint)
        const data = details.data || {}
        const fromEpisodes = Array.isArray(data.episodes) ? data.episodes : []
        const fromItems = Array.isArray(data.items) ? data.items : []
        const fromKeys = Array.isArray(data.keys) ? data.keys : []
        const keys: string[] = []
        for (const e of fromEpisodes) { if (e?.cache_key) keys.push(e.cache_key) }
        for (const it of fromItems) { if (it?.cache_key) keys.push(it.cache_key) }
        for (const k of fromKeys) { if (k?.cache_key) keys.push(k.cache_key) }
        
        // Also query debug endpoint to ensure we get ALL cache keys for this series IMDB
        if (safe.startsWith('series_')) {
          try {
            const debugResp = await api.get<any>(`/api/cache/debug/series?imdbId=${encodeURIComponent(imdbPart)}`)
            if (debugResp.data?.keys && Array.isArray(debugResp.data.keys)) {
              for (const k32 of debugResp.data.keys) {
                if (k32?.cache_key) keys.push(k32.cache_key)
              }
            }
          } catch {}
        }
        
        // Always include the root group key so the series/movie group row is removed too
        keys.push(safe)
        const unique = Array.from(new Set(keys))
        if (unique.length > 0) return unique
      } catch {}
      // Fallback to attempt direct deletion of group key (backend may handle it in future)
      return [safe]
    }
    // Not a group key: keep as-is
    return [safe]
  }

  // Load persisted preferences on mount
  useEffect(() => {
    try {
      const savedType = localStorage.getItem('dbtab.contentType')
      const savedScroll = localStorage.getItem('dbtab.internalScroll')
      const savedPagination = localStorage.getItem('dbtab.clientPagination')
      if (savedType) setContentType(savedType)
      if (savedScroll != null) setUseInternalScroll(savedScroll === '1' ? true : undefined)
      if (savedPagination != null) setUseClientSidePagination(savedPagination === '1')
    } catch {}
  }, [])

  // Persist preferences on change
  useEffect(() => {
    try {
      localStorage.setItem('dbtab.contentType', contentType)
      localStorage.setItem('dbtab.internalScroll', useInternalScroll ? '1' : '0')
      localStorage.setItem('dbtab.clientPagination', useClientSidePagination ? '1' : '0')
    } catch {}
  }, [contentType, useInternalScroll, useClientSidePagination])

  // Debounce search input and submit automatically
  useEffect(() => {
    const id = setTimeout(() => {
      setPage(1)
      setSubmittedQuery(searchQuery.trim())
      queryClient.invalidateQueries({ queryKey: ['cache-content'] })
      setIsDebouncing(false)
    }, 350)
    return () => clearTimeout(id)
  }, [searchQuery])

  // Auto-switch to server-side pagination when backend doesn't provide total or indicates more pages
  useEffect(() => {
    const total = (listQuery.data as any)?.total ?? null
    const hasMore = (listQuery.data as any)?.hasMore ?? false
    if ((total == null || hasMore) && useClientSidePagination) {
      setUseClientSidePagination(false)
    }
  }, [listQuery.data])

  const cachedContent = (listQuery.data as any)?.content ?? []
  const totalCached = (listQuery.data as any)?.total ?? null
  const hasMoreCached = (listQuery.data as any)?.hasMore ?? false

  const combinedRows = React.useMemo<CombinedRow[]>(() => {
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

  const handleHeaderSort = (column: 'title' | 'type') => {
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
      const items = Object.values(selected).filter(i => i.source === 'cache')
      await runWithConcurrency(items, async (item) => {
        const candidateKey = item.key || item.cache_key
        if (!candidateKey) return
        const keys = await expandKeysForDeletion(candidateKey)
        for (const k of keys) {
          const keyToDelete = await resolveCanonicalKey(k)
          if (!keyToDelete) continue
          await api.delete(`/api/cache/content/${encodeURIComponent(keyToDelete)}`)
        }
      })
      setSelected({})
      // Give backend a moment to finalize before refetch to reduce flicker
      await new Promise(r => setTimeout(r, 200))
      await listQuery.refetch()
      await statsQuery.refetch()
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


  const handleRenewTorrents = async () => {
    if (Object.keys(selected).length === 0) {
      showNotification('error', 'Please select items to renew torrents for.')
      return
    }
    
    try {
      setWorking(true)
      
      // Refresh each selected item individually
      // This queries indexers for each specific IMDB ID and adds new torrents
      await runWithConcurrency(Object.values(selected), async (item) => {
        if (!item.imdb_id) return
        const row = combinedRows.find(r => r.key === item.key)
        await api.post('/api/cache/refresh', {
          imdb_id: item.imdb_id,
          title: item.title,
          content_type: item.content_type,
          year: row?.year
        })
      })
      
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
      
      await runWithConcurrency(Object.values(selected), async (item) => {
        if (item.cache_key) {
          try {
            const response = await api.post(`/api/cache/refresh/${encodeURIComponent(item.cache_key)}`)
            if (response.data?.status === 'success') successCount++; else errorCount++
          } catch (itemError) {
            console.error(`Failed to refresh ${item.title}:`, itemError)
            errorCount++
          }
          return
        }
        if (item.imdb_id) {
          try {
            const row = combinedRows.find(r => r.key === item.key)
            const response = await api.post('/api/cache/refresh', {
              imdb_id: item.imdb_id,
              title: item.title,
              content_type: item.content_type,
              year: row?.year
            })
            if (response.data?.status === 'success') successCount++; else errorCount++
          } catch (itemError) {
            console.error(`Failed to refresh ${item.title}:`, itemError)
            errorCount++
          }
        }
      })
      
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
      await runWithConcurrency(seriesItems, async (item) => {
        if (!item.imdb_id) return
        await api.post(`/api/cache/series/${item.imdb_id}/request-missing`)
      })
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
    <div className={useInternalScroll ? 'dbtab-container scroll-internal' : 'dbtab-container'}>
      <h2>Database</h2>

      <StatsGrid
        movies={statsQuery.data?.total_movies ?? 0}
        series={statsQuery.data?.total_series ?? 0}
        torrents={statsQuery.data?.total_torrents ?? 0}
        dbSize={statsQuery.data?.database_size_mb ?? 0}
      />

      {/* Debug Panel - optional */}
      {debugEnabled && (
      <div className="dbtab-debug">
        <h4 style={{ margin: '0 0 8px 0' }}>Debug Info</h4>
        <pre className="dbtab-debug-pre">{JSON.stringify(statsQuery.data, null, 2)}</pre>
        <div className="dbtab-debug-actions">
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
      </div>
      )}

      {/* Simple Search Form */}
      <form onSubmit={handleSubmit} className="dbtab-search-form">
        <input
          type="search"
          placeholder="Search cached content..."
          value={searchQuery}
          onChange={e => { setSearchQuery(e.target.value); setIsDebouncing(true) }}
          className="dbtab-input"
        />
        {(isDebouncing || listQuery.isFetching) && (
          <span className="dbtab-loading" aria-live="polite">Loading…</span>
        )}
        <select
          value={contentType}
          onChange={e => setContentType(e.target.value)}
          className="dbtab-select"
        >
          <option value="">All types</option>
          <option value="movie">Movies</option>
          <option value="series">Series</option>
        </select>
        <button 
          type="submit" 
          className="dbtab-primary-btn"
        >
          Search Cache
        </button>
      </form>

      {/* Simple Bulk Actions */}
      <div className="dbtab-toolbar">
        <div className="dbtab-toolbar-left">
          {/* Action buttons */}
          <div className="dbtab-actions">
              <button
                disabled={Object.keys(selected).length === 0 || working}
                onClick={handleRenewTorrents}
                title="Renew torrents for selected items - adds new torrents without removing existing ones"
                className={"dbtab-btn btn-blue" + ((Object.keys(selected).length === 0 || working) ? ' disabled' : '')}
              >
                Renew Torrents
              </button>

            <button
              disabled={Object.keys(selected).length === 0 || working}
              onClick={handleForceRefresh}
              title="Force refresh selected items - bypasses existing cache and queries indexers again for new torrents"
              className={"dbtab-btn btn-amber" + ((Object.keys(selected).length === 0 || working) ? ' disabled' : '')}
            >
              Force Refresh
            </button>

            <button
              disabled={Object.values(selected).filter(item => item.content_type === 'series').length === 0 || working}
              onClick={handleFindMissing}
              className={"dbtab-btn btn-purple" + ((Object.values(selected).filter(item => item.content_type === 'series').length === 0 || working) ? ' disabled' : '')}
            >
              Find Missing
              </button>

              <button
              disabled={Object.values(selected).filter(item => item.source === 'cache').length === 0 || working}
              onClick={handleDeleteSelected}
              className={"dbtab-btn btn-red" + ((Object.values(selected).filter(item => item.source === 'cache').length === 0 || working) ? ' disabled' : '')}
            >
              Delete selected
              </button>

              <button
              disabled={working}
              onClick={handleFullPrune}
              className={"dbtab-btn btn-orange" + (working ? ' disabled' : '')}
            >
              Full DB Prune
              </button>
          </div>

          {working && (
            <div className="dbtab-working">Working…</div>
          )}
            </div>

        <div className="dbtab-toolbar-right">
          <label className="dbtab-label">Internal table scroll</label>
                <input
                  type="checkbox"
                  checked={!!useInternalScroll}
            onChange={e => setUseInternalScroll(e.currentTarget.checked ? true : undefined)}
            className="dbtab-checkbox"
                />
          <div className="dbtab-divider" />
          <label className="dbtab-label">Client-side pagination</label>
          <input
            type="checkbox"
            checked={useClientSidePagination}
            onChange={e => setUseClientSidePagination(e.currentTarget.checked)}
            className="dbtab-checkbox"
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
                disableInteractions={working}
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
          <div className="dbtab-pagination">
            <div className="dbtab-pageinfo">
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
