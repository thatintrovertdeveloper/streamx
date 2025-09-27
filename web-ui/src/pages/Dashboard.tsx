// @ts-nocheck
import React from 'react'
import { useQuery } from '@tanstack/react-query'
import { useNavigate } from 'react-router-dom'
import api from '../services/api'
import TorrentsModal from '../components/TorrentsModal'

type CacheItem = {
  cache_key: string
  imdb_id: string
  title: string
  content_type: 'movie' | 'series'
  torrent_count: number
  created_at: string
}

type SelectedItem = {
  key: string
  source: 'cache' | 'trakt'
  cache_key?: string
  imdb_id?: string
  title: string
  content_type: 'movie' | 'series'
}

type CombinedRow = {
  key: string
  source: 'cache' | 'trakt'
  title: string
  imdb_id?: string
  content_type: 'movie' | 'series'
  torrents?: number
  created_at?: string
  status: string
  year?: number
  cache_key?: string
  cacheItem?: CacheItem
  traktItem?: TraktResult
}

type TraktResult = {
  title: string
  type: string
  imdb_id?: string
  year?: number
  has_cache?: boolean
  overview?: string
  runtime?: number
  language?: string
  genres?: string[]
}

export default function Dashboard() {
  const navigate = useNavigate()
  const [page, setPage] = React.useState(1)
  const [limit] = React.useState(25)
  const [q, setQ] = React.useState('')
  const [type, setType] = React.useState<string>('')
  const [selected, setSelected] = React.useState<Record<string, SelectedItem>>({})
  const [traktResults, setTraktResults] = React.useState<TraktResult[]>([])
  const [working, setWorking] = React.useState(false)
  const [statusFilter, setStatusFilter] = React.useState<'all' | 'cached' | 'not_cached'>('all')
  const [sortKey, setSortKey] = React.useState<'title' | 'type' | 'year' | 'status'>('title')
  const [sortDir, setSortDir] = React.useState<'asc' | 'desc'>('asc')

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
    queryKey: ['cache-content'],
    queryFn: async () => {
      const res = await api.get<any>('/api/cache/content', { page: 1, limit: 1000 })
      let payload: any = res.data
      if (payload && typeof payload === 'object' && payload.data) payload = payload.data
      payload.content = payload.content || []
      return payload as { content: CacheItem[] }
    },
    staleTime: 0,
  })

  const traktQuery = useQuery({
    queryKey: ['trakt-search', q, type],
    enabled: false,
    queryFn: async () => {
      const res = await api.traktSearch({
        scope: 'search',
        query: q.trim(),
        type: type || undefined,
        limit: 24,
      })
      return res.data || {}
    },
  })

  React.useEffect(() => {
    const items = traktQuery.data?.items
    if (Array.isArray(items)) {
      setTraktResults(items as TraktResult[])
    }
  }, [traktQuery.data])

  React.useEffect(() => {
    if (!q.trim()) {
      setTraktResults([])
      setPage(1)
      listQuery.refetch()
    }
  }, [q])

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
  const traktItems = traktResults

  const combinedRows = React.useMemo<CombinedRow[]>(() => {
    const cachedRows: CombinedRow[] = cachedContent.map((item: CacheItem) => ({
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
    }))

    const traktRows: CombinedRow[] = traktItems.map((item: TraktResult) => {
      const imdb = item.imdb_id || ''
      const status = item.has_cache ? 'Cached' : 'Not cached'
      return {
        key: `trakt:${imdb || item.title}`,
        source: 'trakt',
        title: item.title,
        imdb_id: imdb,
        content_type: item.type === 'series' ? 'series' : 'movie',
        status,
        year: item.year,
        traktItem: item,
      }
    })

    return [...cachedRows, ...traktRows]
  }, [cachedContent, traktItems])

  const filteredRows = React.useMemo(() => {
    const statusFiltered = combinedRows.filter(row => {
      if (statusFilter === 'cached' && row.status !== 'Cached') return false
      if (statusFilter === 'not_cached' && row.status === 'Cached') return false
      return true
    })

    if (!q.trim()) {
      return statusFiltered
    }

    const queryLower = q.toLowerCase()
    return statusFiltered.filter(row => {
      const inTitle = row.title.toLowerCase().includes(queryLower)
      const inImdb = row.imdb_id?.toLowerCase().includes(queryLower)
      return inTitle || inImdb
    })
  }, [combinedRows, statusFilter, q])

  const visibleRows = React.useMemo(() => {
    const dir = sortDir === 'asc' ? 1 : -1
    return [...filteredRows].sort((a, b) => {
      switch (sortKey) {
        case 'type':
          return dir * a.content_type.localeCompare(b.content_type)
        case 'year':
          return dir * ((a.year || 0) - (b.year || 0))
        case 'status':
          return dir * a.status.localeCompare(b.status)
        case 'title':
        default:
          return dir * a.title.localeCompare(b.title)
      }
    })
  }, [filteredRows, sortKey, sortDir])

  const pagedRows = React.useMemo(() => {
    const start = (page - 1) * limit
    const end = start + limit
    return visibleRows.slice(start, end)
  }, [visibleRows, page, limit])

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
      alert('IMDB ID not available for this entry.')
      return
    }
    try {
      setWorking(true)
      await api.post('/api/cache/request', {
        imdb_id: row.imdb_id,
        title: row.title,
        content_type: row.content_type,
      })
      alert(`Pre-cache requested for ${row.title}`)
    } finally {
      setWorking(false)
    }
  }

  const handleSubmit = (e: React.FormEvent) => {
    e.preventDefault()
    setPage(1)
    setTraktResults([])
    listQuery.refetch()
  }

  const handleTraktSearch = () => {
    if (!q.trim()) {
      setTraktResults([])
      return
    }
    traktQuery.refetch()
  }

  return (
    <div>
      <h2>Dashboard</h2>

      <div style={{ display: 'grid', gridTemplateColumns: 'repeat(4, minmax(0,1fr))', gap: 12 }}>
        <Stat label="Movies" value={statsQuery.data?.total_movies ?? 0} />
        <Stat label="Series" value={statsQuery.data?.total_series ?? 0} />
        <Stat label="Torrents" value={statsQuery.data?.total_torrents ?? 0} />
        <Stat label="DB (MB)" value={(statsQuery.data?.database_size_mb ?? 0).toFixed(1)} />
      </div>

      <form onSubmit={handleSubmit} style={{ marginTop: 16, display: 'flex', gap: 8, alignItems: 'center' }}>
        <input
          placeholder="Search title"
          value={q}
          onChange={e => setQ(e.target.value)}
          style={{ padding: 8, background: '#0f172a', color: '#e2e8f0', border: '1px solid #1f2937', borderRadius: 4, flex: 1 }}
        />
        <select value={type} onChange={e => setType(e.target.value)} style={{ padding: 8, background: '#0f172a', color: '#e2e8f0', border: '1px solid #1f2937', borderRadius: 4 }}>
          <option value="">All</option>
          <option value="movie">Movies</option>
          <option value="series">Series</option>
        </select>
        <button type="submit" style={{ padding: '8px 16px', background: '#1d4ed8', color: '#fff', border: 'none', borderRadius: 4 }}>
          Search
        </button>
        <button
          type="button"
          onClick={handleTraktSearch}
          style={{ padding: '8px 16px', background: '#10b981', color: '#fff', border: 'none', borderRadius: 4 }}
        >
          Trakt search
        </button>
      </form>

        {/* Bulk actions */}
      <div style={{ marginTop: 16, display: 'flex', gap: 8, alignItems: 'center' }}>
        <label style={{ display: 'flex', alignItems: 'center', gap: 6, color: '#cbd5e1' }}>
          <span>Status:</span>
          <select value={statusFilter} onChange={e => setStatusFilter(e.target.value as 'all' | 'cached' | 'not_cached')} style={{ padding: 6, background: '#0f172a', color: '#e2e8f0', border: '1px solid #1f2937', borderRadius: 4 }}>
            <option value="all">All</option>
            <option value="cached">Cached only</option>
            <option value="not_cached">Not cached</option>
          </select>
        </label>
        <button
          disabled={Object.values(selected).filter(item => item.source === 'cache').length === 0 || working}
          onClick={async () => {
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
          }}
        >Delete selected</button>
          <button
            disabled={Object.keys(selected).length === 0 || working}
            onClick={async () => {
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
            }}
          >Request selected</button>
          <button
            disabled={working}
            onClick={async () => {
              if (!window.confirm('This will run a full database prune (keep top N per entry). Continue?')) return
              try {
                setWorking(true)
                await api.post('/cache/prune-apply')
                await statsQuery.refetch()
                await listQuery.refetch()
                alert('Full DB prune triggered (runs in background).')
              } finally {
                setWorking(false)
              }
            }}
          >Full DB Prune</button>
          <button
            disabled={working}
            onClick={async () => {
              const imdb = prompt('IMDB ID to convert ambiguous rows for (e.g. tt5875444)')
              if (!imdb) return
              try {
                setWorking(true)
                const res = await api.post(`/cache/convert-ambiguous?imdbId=${encodeURIComponent(imdb)}`)
                alert('Convert ambiguous rows started: ' + JSON.stringify(res.data))
                await statsQuery.refetch()
                await listQuery.refetch()
              } finally {
                setWorking(false)
              }
            }}
          >Convert ambiguous rows</button>
          {working && <span style={{ color: '#94a3b8' }}>Working…</span>}
        </div>

      <div style={{ marginTop: 8, border: '1px solid #1f2937', borderRadius: 6, overflow: 'visible' }}>
        <table style={{ width: '100%', borderCollapse: 'collapse' }}>
          <thead style={{ background: '#111827' }}>
            <tr>
              <Th>
                <input
                  type="checkbox"
                  checked={pagedRows.length > 0 && pagedRows.every(row => !!selected[row.key])}
                  onChange={e => {
                    const next: Record<string, SelectedItem> = {}
                    if (e.currentTarget.checked) {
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
                  }}
                />
              </Th>
              <Th onClick={() => handleHeaderSort('title')} style={{ cursor: 'pointer' }}>Title</Th>
              <Th onClick={() => handleHeaderSort('type')} style={{ cursor: 'pointer' }}>Type</Th>
              <Th onClick={() => handleHeaderSort('year')} style={{ cursor: 'pointer' }}>Year</Th>
              <Th onClick={() => handleHeaderSort('status')} style={{ cursor: 'pointer' }}>Status</Th>
              <Th>Actions</Th>
            </tr>
          </thead>
          <tbody>
            {listQuery.isLoading && (
              <tr><td colSpan={6} style={{ padding: 12 }}>Loading…</td></tr>
            )}
            {pagedRows.map((row) => {
              const isSelected = !!selected[row.key]
              const traktItem = row.traktItem
              return (
                <tr key={row.key}>
                  <Td>
                    <input
                      type="checkbox"
                      checked={isSelected}
                      onChange={e => toggleSelection(row, e.currentTarget.checked)}
                      disabled={row.source === 'trakt' && !row.imdb_id}
                    />
                  </Td>
                  <Td>
                    {row.source === 'cache' ? (
                      <span
                        role="link"
                        tabIndex={0}
                        onClick={() => openDetails(row.cacheItem!)}
                        onKeyDown={(e) => { if (e.key === 'Enter' || e.key === ' ') { e.preventDefault(); openDetails(row.cacheItem!) } }}
                        style={{ cursor: 'pointer', color: '#93c5fd', textDecoration: 'none' }}
                        onMouseEnter={(e) => { (e.currentTarget as HTMLSpanElement).style.textDecoration = 'underline' }}
                        onMouseLeave={(e) => { (e.currentTarget as HTMLSpanElement).style.textDecoration = 'none' }}
                      >
                        {row.title}
                      </span>
                    ) : (
                      <div>
                        <div style={{ color: '#e2e8f0' }}>{row.title}</div>
                        {traktItem?.overview && (
                          <div style={{ fontSize: 12, color: '#94a3b8', marginTop: 4 }}>
                            {traktItem.overview.slice(0, 120)}{(traktItem.overview?.length ?? 0) > 120 ? '…' : ''}
                          </div>
                        )}
                      </div>
                    )}
                  </Td>
                  <Td>{row.content_type}</Td>
                  <Td>{row.year ?? '-'}</Td>
                  <Td>{row.status}</Td>
                  <Td>
                    {row.source === 'cache' ? (
                      <button onClick={() => openDetails(row.cacheItem!)} style={{ padding: '6px 12px', background: '#1d4ed8', color: '#fff', border: 'none', borderRadius: 4 }}>
                        Details
                      </button>
                    ) : (
                      <div style={{ display: 'flex', gap: 6 }}>
                        <button
                          onClick={() => handlePrecache(row)}
                          disabled={!row.imdb_id || working}
                          style={{ padding: '6px 12px', background: row.status === 'Cached' ? '#4b5563' : '#22c55e', color: '#fff', border: 'none', borderRadius: 4 }}
                        >
                          {row.status === 'Cached' ? 'Cached' : 'Pre-cache'}
                        </button>
                        {row.imdb_id && (
                          <a href={`https://www.imdb.com/title/${row.imdb_id}`} target="_blank" rel="noreferrer" style={{ padding: '6px 12px', background: '#0ea5e9', color: '#fff', borderRadius: 4 }}>
                            IMDB
                          </a>
                        )}
                      </div>
                    )}
                  </Td>
                </tr>
              )
            })}
            {visibleRows.length === 0 && !listQuery.isLoading && !traktQuery.isLoading && (
              <tr><td colSpan={6} style={{ padding: 12 }}>No results</td></tr>
            )}
          </tbody>
        </table>
      </div>

      <div style={{ marginTop: 16 }}></div>

      <div style={{ marginTop: 12, display: 'flex', gap: 8, alignItems: 'center' }}>
        <button disabled={page <= 1} onClick={() => setPage((p: number) => Math.max(1, p - 1))}>Prev</button>
        <div>Page {page} / {Math.max(1, Math.ceil(visibleRows.length / limit))}</div>
        <button disabled={page >= Math.max(1, Math.ceil(visibleRows.length / limit))} onClick={() => setPage((p: number) => p + 1)}>Next</button>
      </div>

      <TorrentsModal open={modalOpen} onClose={closeModal} cacheKey={torrentsKey} />
    </div>
  )
}

function Stat({ label, value }: { label: string; value: number | string }) {
  return (
    <div style={{ background: '#0f172a', border: '1px solid #1f2937', borderRadius: 6, padding: 12 }}>
      <div style={{ color: '#94a3b8', fontSize: 12 }}>{label}</div>
      <div style={{ fontSize: 20, fontWeight: 600 }}>{value}</div>
    </div>
  )
}

function Th({ children }: { children: React.ReactNode }) {
  return <th style={{ textAlign: 'left', padding: 10, borderBottom: '1px solid #1f2937', color: '#cbd5e1', fontWeight: 500 }}>{children}</th>
}

function Td({ children }: { children: React.ReactNode }) {
  return <td style={{ padding: 10, borderBottom: '1px solid #0b1220' }}>{children}</td>
}

function normalizeTitle(title: string) {
  return title.toLowerCase().replace(/\s+/g, '_')
}

function stripSeriesSuffix(title: string) {
  // Remove appended episode counts like " (30/52 episodes)" or " (Series)"
  return title.replace(/\s*\((?:\d+\/\d+\s+episodes|Series)\)\s*$/i, '').trim()
}
