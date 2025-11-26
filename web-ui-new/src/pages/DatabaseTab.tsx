import React, { useEffect, useState } from 'react'
import { useLocation } from 'react-router-dom'
import { useQueryClient } from '@tanstack/react-query'
import api from '../services/api'
import { useNotifications } from '../components/NotificationProvider'
import StatsGrid from '../components/StatsGrid'
import './DatabaseTab.css'
import DataTable from '../components/DataTable'
import Pagination from '../components/Pagination'
import { CacheItem, SelectedItem, CombinedRow } from '../types'
import { useCacheStats, useCacheContent } from '../hooks/useCacheQueries'
import { useCacheSSE } from '../hooks/useCacheSSE'
import { extractYearFromTitle } from '../utils/format'

export default function DatabaseTab() {
  const { showNotification } = useNotifications()
  const queryClient = useQueryClient()
  
  const [page, setPage] = useState(1)
  const [searchQuery, setSearchQuery] = useState('')
  const [submittedQuery, setSubmittedQuery] = useState('')
  const [isDebouncing, setIsDebouncing] = useState(false)
  const [contentType, setContentType] = useState<string>('')

  const limit = React.useMemo(() => contentType === 'series' ? 200 : 100, [contentType])
  const [selected, setSelected] = useState<Record<string, SelectedItem>>({})
  const [working, setWorking] = useState(false)
  const [workingProgress, setWorkingProgress] = useState<{ current: number; total: number } | null>(null)
  const [sortKey, setSortKey] = useState<'title' | 'type' | 'torrents' | 'date'>('title')
  const [sortDir, setSortDir] = useState<'asc' | 'desc'>('asc')
  const location = useLocation()
  const navigationState = location.state as { prefillSearch?: string; prefillType?: string } | null
  const lastNavigationKeyRef = React.useRef<string | null>(null)

  useEffect(() => {
    if (!navigationState) {
      return
    }
    if (location.key && location.key === lastNavigationKeyRef.current) {
      return
    }
    lastNavigationKeyRef.current = location.key || null

    const { prefillSearch, prefillType } = navigationState
    if (prefillType) {
      setContentType(prefillType)
    }
    if (prefillSearch) {
      setSearchQuery(prefillSearch)
      setSubmittedQuery(prefillSearch)
      setPage(1)
    }
  }, [navigationState, location.key])
  

  const statsQuery = useCacheStats()
  const listQuery = useCacheContent({ page, limit, submittedQuery, contentType })
  useCacheSSE(queryClient)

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

  // Expand a key for deletion: if series episode key, convert to series group key; else return the key itself
  const expandKeysForDeletion = async (candidateKey: string): Promise<string[]> => {
    const safe = candidateKey || ''
    console.log(`expandKeysForDeletion called with: ${safe}`)
    if (!safe) return []

    if (safe.startsWith('series_') && safe.split('_').length >= 3) {
      // This is a series episode key like "series_tt18566094_1_1"
      // Extract the IMDB ID and create the series group key
      const parts = safe.split('_')
      const imdbPart = parts[1] || ''
      console.log(`Parts: ${parts.join(', ')}, imdbPart: ${imdbPart}`)
      if (imdbPart.startsWith('tt') && imdbPart.length >= 3) {
        const seriesGroupKey = `series_${imdbPart}`
        console.log(`Converting episode key ${safe} to series group key ${seriesGroupKey}`)
        return [seriesGroupKey]
      }
    }

    // For movies or other keys, just return as-is
    console.log(`Returning as-is: ${safe}`)
    return [safe]
  }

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
          tmdb_id: item.tmdb_id,
          poster_url: item.poster_url,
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
          tmdb_id: item.tmdb_id,
          poster_url: item.poster_url,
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
        case 'torrents':
          primaryResult = (a.torrents || 0) - (b.torrents || 0)
          break
        case 'date':
          const dateA = a.created_at ? new Date(a.created_at).getTime() : 0
          const dateB = b.created_at ? new Date(b.created_at).getTime() : 0
          primaryResult = dateA - dateB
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

  const handleHeaderSort = (column: 'title' | 'type' | 'torrents' | 'date') => {
    if (sortKey === column) {
      setSortDir(prev => (prev === 'asc' ? 'desc' : 'asc'))
    } else {
      setSortKey(column)
      setSortDir('asc')
    }
  }

  const handleClearSearch = () => {
    setSearchQuery('')
    setSubmittedQuery('')
    setPage(1)
    queryClient.invalidateQueries({ queryKey: ['cache-content'] })
  }

  const handleDeleteEntry = async (cacheKey: string) => {
    try {
      // Use the same logic as bulk delete - expand keys for deletion
      const keys = await expandKeysForDeletion(cacheKey)
      for (const k of keys) {
        await api.delete(`/api/cache/content/${encodeURIComponent(k)}`)
      }
      queryClient.invalidateQueries({ queryKey: ['cache-content'] })
      queryClient.invalidateQueries({ queryKey: ['cache-stats'] })
      showNotification('success', 'Entry deleted successfully')
    } catch (error: any) {
      showNotification('error', `Failed to delete entry: ${error.response?.data?.error || error.message}`)
      throw error
    }
  }

  const handleRefreshEntry = async (cacheKey: string) => {
    try {
      // Find the row to get IMDB ID and content type for series-wide refresh
      const row = combinedRows.find(r => r.key === cacheKey)
      if (!row) {
        throw new Error('Entry not found')
      }
      
      // For series, use IMDB-based refresh to refresh all episodes (like precache logic)
      // For movies, use cache key refresh
      if (row.content_type === 'series' && row.imdb_id) {
        // Use IMDB-based refresh for series-wide operation
        await api.post('/api/cache/refresh', {
          imdb_id: row.imdb_id,
          title: row.title,
          content_type: row.content_type,
          year: row.year
        })
      } else {
        // For movies or if no IMDB ID, use cache key refresh
        const encodedKey = encodeURIComponent(cacheKey)
        await api.post(`/api/cache/refresh/${encodedKey}`)
      }
      
      queryClient.invalidateQueries({ queryKey: ['cache-content'] })
      queryClient.invalidateQueries({ queryKey: ['cache-stats'] })
      showNotification('success', 'Entry refresh triggered (runs in background)')
    } catch (error: any) {
      showNotification('error', `Failed to refresh entry: ${error.response?.data?.error || error.message}`)
      throw error
    }
  }

  const handleRenewEntry = async (row: CombinedRow) => {
    try {
      if (!row.imdb_id) {
        throw new Error('IMDB ID is required for renewing torrents')
      }
      
      // Use the same logic as bulk renew (handleRenewTorrents) - refresh torrents from indexers
      // This uses ProcessCacheRequestForce which handles series-wide caching (all episodes)
      await api.post('/api/cache/refresh', {
        imdb_id: row.imdb_id,
        title: row.title,
        content_type: row.content_type,
        year: row.year
      })
      
      queryClient.invalidateQueries({ queryKey: ['cache-content'] })
      queryClient.invalidateQueries({ queryKey: ['cache-stats'] })
      showNotification('success', `Renewing torrents for ${row.title} (runs in background)`)
    } catch (error: any) {
      showNotification('error', `Failed to renew entry: ${error.response?.data?.error || error.message}`)
      throw error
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
      setWorkingProgress({ current: 0, total: items.length })
      
      let processed = 0
      await runWithConcurrency(items, async (item) => {
        const candidateKey = item.key || item.cache_key
        if (!candidateKey) return
        const keys = await expandKeysForDeletion(candidateKey)
        for (const k of keys) {
          await api.delete(`/api/cache/content/${encodeURIComponent(k)}`)
        }
        processed++
        setWorkingProgress({ current: processed, total: items.length })
      })
      setSelected({})
      setWorkingProgress(null)
      // Give backend a moment to finalize before refetch to reduce flicker
      await new Promise(r => setTimeout(r, 200))
      await listQuery.refetch()
      await statsQuery.refetch()
      showNotification('success', `Deleted ${items.length} item(s).`)
    } catch (error) {
      setWorkingProgress(null)
      showNotification('error', 'Failed to delete items. Please try again.')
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
      const items = Object.values(selected)
      setWorkingProgress({ current: 0, total: items.length })
      
      let processed = 0
      // Refresh each selected item individually
      // This queries indexers for each specific IMDB ID and adds new torrents
      await runWithConcurrency(items, async (item) => {
        if (!item.imdb_id) return
        const row = combinedRows.find(r => r.key === item.key)
        await api.post('/api/cache/refresh', {
          imdb_id: item.imdb_id,
          title: item.title,
          content_type: item.content_type,
          year: row?.year
        })
        processed++
        setWorkingProgress({ current: processed, total: items.length })
      })
      
      setWorkingProgress(null)
      showNotification('success', `Refreshed torrents for ${items.length} items from indexers.`)
      setSelected({})
      await listQuery.refetch()
    } catch (error) {
      setWorkingProgress(null)
      showNotification('error', 'Failed to refresh torrents. Please try again.')
    } finally {
      setWorking(false)
    }
  }

  const handlePageChange = (newPage: number) => {
    setPage(newPage)
    // When changing page, scroll the database container back into view
    if (typeof window !== 'undefined' && typeof document !== 'undefined') {
      const container = document.querySelector('.dbtab-container')
      if (container && 'scrollIntoView' in container) {
        ;(container as HTMLElement).scrollIntoView({ block: 'start', behavior: 'smooth' })
      } else {
        window.scrollTo({ top: 0, behavior: 'smooth' })
      }
    }
  }

  const handleForceRefresh = async () => {
    if (Object.keys(selected).length === 0) {
      showNotification('error', 'Please select items to force refresh.')
      return
    }
    
    try {
      setWorking(true)
      const items = Object.values(selected)
      setWorkingProgress({ current: 0, total: items.length })
      
      // Force refresh each selected item using targeted cache key refresh
      let successCount = 0
      let errorCount = 0
      let processed = 0
      
      await runWithConcurrency(items, async (item) => {
        if (item.cache_key) {
          try {
            const response = await api.post(`/api/cache/refresh/${encodeURIComponent(item.cache_key)}`)
            if (response.data?.status === 'success') successCount++; else errorCount++
          } catch (itemError) {
            errorCount++
          }
        } else if (item.imdb_id) {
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
            errorCount++
          }
        }
        processed++
        setWorkingProgress({ current: processed, total: items.length })
      })
      
      setWorkingProgress(null)
      if (successCount > 0) {
        showNotification('success', `Force refreshed ${successCount} items. ${errorCount > 0 ? `${errorCount} failed.` : ''}`)
        setSelected({})
        await listQuery.refetch()
      } else {
        showNotification('error', `Failed to refresh all ${errorCount} items.`)
      }
    } catch (error) {
      setWorkingProgress(null)
      showNotification('error', 'Failed to force refresh items. Please try again.')
    } finally {
      setWorking(false)
    }
  }

  return (
    <div className="dbtab-container">
      <h2>Database</h2>

      <StatsGrid
        movies={statsQuery.data?.total_movies ?? 0}
        series={statsQuery.data?.total_series ?? 0}
        torrents={statsQuery.data?.total_torrents ?? 0}
        dbSize={statsQuery.data?.database_size_mb ?? 0}
      />

      {/* Simple Search Form */}
      <form onSubmit={handleSubmit} className="dbtab-search-form">
        <div style={{ position: 'relative', flex: '1 1 auto', minWidth: 0, width: '100%' }}>
          <input
            type="search"
            placeholder="Search cached content..."
            value={searchQuery}
            onChange={e => { setSearchQuery(e.target.value); setIsDebouncing(true) }}
            className="dbtab-input"
            style={{ width: '100%' }}
          />
          {searchQuery && (
            <button
              type="button"
              onClick={handleClearSearch}
              className="dbtab-clear-btn"
              title="Clear search"
              aria-label="Clear search"
            >
              ×
            </button>
          )}
        </div>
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

      {/* Bulk Actions */}
      <div className="dbtab-toolbar">
        <div className="dbtab-toolbar-left">
          <div className="dbtab-actions">
            {/* Primary Action */}
            <button
              disabled={Object.values(selected).filter(item => item.source === 'cache').length === 0 || working}
              onClick={handleDeleteSelected}
              className={"dbtab-btn btn-red" + ((Object.values(selected).filter(item => item.source === 'cache').length === 0 || working) ? ' disabled' : '')}
              title="Delete selected cached items"
            >
              Delete Selected
            </button>

            {/* Refresh Actions */}
            <div className="dbtab-action-group" style={{ display: 'inline-flex', gap: '8px', marginLeft: '12px' }}>
              <button
                disabled={Object.keys(selected).length === 0 || working}
                onClick={handleRenewTorrents}
                title="Add new torrents without removing existing ones"
                className={"dbtab-btn btn-blue" + ((Object.keys(selected).length === 0 || working) ? ' disabled' : '')}
              >
                Renew
              </button>
              <button
                disabled={Object.keys(selected).length === 0 || working}
                onClick={handleForceRefresh}
                title="Force refresh - bypasses cache and queries indexers again"
                className={"dbtab-btn btn-amber" + ((Object.keys(selected).length === 0 || working) ? ' disabled' : '')}
              >
                Force Refresh
              </button>
            </div>
          </div>

          {working && (
            <div className="dbtab-working">
              {workingProgress ? (
                <span>
                  Working… {workingProgress.current} / {workingProgress.total}
                </span>
              ) : (
                <span>Working…</span>
              )}
            </div>
          )}
        </div>

          </div>

          {/* Top Pagination (mirrors bottom) */}
          {(() => {
            let totalPages
            if (totalCached != null) {
              totalPages = Math.max(1, Math.ceil(totalCached / limit))
            } else {
              totalPages = page + (hasMoreCached ? 1 : 0)
            }
            const showPagination = totalCached != null || hasMoreCached
            if (!showPagination) return null
            return (
              <div className="dbtab-pagination" style={{ marginBottom: '8px' }}>
                <div className="dbtab-pageinfo">
                  Page {page} {hasMoreCached && '(more available)'}
                  {submittedQuery && <span className="dbtab-search-indicator"> (filtered)</span>}
                </div>
                <Pagination
                  currentPage={page}
                  totalPages={totalPages}
                  onPageChange={handlePageChange}
                />
              </div>
            )
          })()}

          {/* Data Table */}
          {visibleRows.length === 0 && !listQuery.isLoading && submittedQuery && (
            <div className="dbtab-empty-state">
              <p>No results found for "{submittedQuery}"</p>
              <button onClick={handleClearSearch} className="dbtab-btn btn-blue" style={{ marginTop: '10px' }}>
                Clear search
              </button>
            </div>
          )}
          {visibleRows.length === 0 && !listQuery.isLoading && !submittedQuery && (
            <div className="dbtab-empty-state">
              <p>No cached content found. Start searching to populate the database.</p>
            </div>
          )}
          {visibleRows.length > 0 && (
            <DataTable
              rows={visibleRows}
              loading={listQuery.isLoading}
              selected={selected}
              onSelectAll={handleSelectAll}
              onToggleSelection={toggleSelection}
              onSort={handleHeaderSort}
              disableInteractions={working}
              sortKey={sortKey}
              sortDir={sortDir}
              onDelete={handleDeleteEntry}
              onRefresh={handleRefreshEntry}
              onRenew={handleRenewEntry}
            />
          )}

      {/* Simple Pagination */}
          {(() => {
            let totalPages
            if (totalCached != null) {
              totalPages = Math.max(1, Math.ceil(totalCached / limit))
            } else {
          // if backend didn't provide total, use hasMore flag to expose next page
              totalPages = page + (hasMoreCached ? 1 : 0)
            }
            const startItem = totalCached != null ? (page - 1) * limit + 1 : null
            const endItem = totalCached != null ? Math.min(page * limit, totalCached) : null

            // Always show pagination info if we have total count
            const showPagination = totalCached != null || hasMoreCached

            if (!showPagination) return null

            return (
          <div className="dbtab-pagination">
            <div className="dbtab-pageinfo">
              {totalCached != null && startItem != null && endItem != null ? (
                <>
                  Showing {startItem.toLocaleString()} - {endItem.toLocaleString()} of {totalCached.toLocaleString()} entries
                  {submittedQuery && <span className="dbtab-search-indicator"> (filtered)</span>}
                </>
              ) : (
                <>
                  Page {page} {hasMoreCached && '(more available)'}
                  {submittedQuery && <span className="dbtab-search-indicator"> (filtered)</span>}
                </>
              )}
                </div>
                <Pagination
                  currentPage={page}
                  totalPages={totalPages}
                  onPageChange={handlePageChange}
                />
              </div>
            )
          })()}

        </div>
      )
    }
