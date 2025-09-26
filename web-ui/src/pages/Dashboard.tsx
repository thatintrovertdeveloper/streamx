// @ts-nocheck
import React from 'react'
import { useQuery } from '@tanstack/react-query'
import { useNavigate } from 'react-router-dom'
import api from '../services/api'
import TorrentsModal from '../components/TorrentsModal'
import ActivityPanel from '../components/ActivityPanel'

type CacheItem = {
  cache_key: string
  imdb_id: string
  title: string
  content_type: 'movie' | 'series'
  torrent_count: number
  created_at: string
}

export default function Dashboard() {
  const navigate = useNavigate()
  const [page, setPage] = React.useState(1)
  const [limit] = React.useState(25)
  const [q, setQ] = React.useState('')
  const [type, setType] = React.useState<string>('')
  const [selected, setSelected] = React.useState<Record<string, CacheItem>>({})
  const [working, setWorking] = React.useState(false)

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
    queryKey: ['cache-content', page, limit, q, type],
    queryFn: async () => {
      const params: any = { page, limit }
      if (q) params.search = q
      if (type) params.type = type
      console.log('Dashboard: Fetching cache content with params:', params)
      const res = await api.get<any>('/api/cache/content', params)
      console.log('Dashboard: API response:', res)
      // Support both wrapped response { status, data: { content, pagination } }
      // and legacy/unwrapped response { content, pagination }
      let payload: any = res.data
      if (payload && typeof payload === 'object' && payload.data) {
        payload = payload.data
      }
      console.log('Dashboard: Normalized payload:', payload)
      // Ensure content and pagination exist
      payload.content = payload.content || []
      payload.pagination = payload.pagination || { page: page, total_pages: 1, total_count: payload.content.length }
      console.log('Dashboard: Content length:', payload.content.length)
      return payload as { content: CacheItem[]; pagination: { page: number; total_pages: number; total_count: number } }
    },
    keepPreviousData: true,
    staleTime: 0, // Always fetch fresh data
  })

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

  return (
    <div>
      <h2>Dashboard</h2>

      <div style={{ display: 'grid', gridTemplateColumns: 'repeat(4, minmax(0,1fr))', gap: 12 }}>
        <Stat label="Movies" value={statsQuery.data?.total_movies ?? 0} />
        <Stat label="Series" value={statsQuery.data?.total_series ?? 0} />
        <Stat label="Torrents" value={statsQuery.data?.total_torrents ?? 0} />
        <Stat label="DB (MB)" value={(statsQuery.data?.database_size_mb ?? 0).toFixed(1)} />
      </div>

      <div style={{ marginTop: 16, display: 'flex', gap: 8 }}>
        <input
          placeholder="Search title"
          value={q}
          onChange={e => { setPage(1); setQ(e.target.value) }}
          style={{ padding: 8, background: '#0f172a', color: '#e2e8f0', border: '1px solid #1f2937', borderRadius: 4, flex: 1 }}
        />
        <select value={type} onChange={e => { setPage(1); setType(e.target.value) }} style={{ padding: 8, background: '#0f172a', color: '#e2e8f0', border: '1px solid #1f2937', borderRadius: 4 }}>
          <option value="">All</option>
          <option value="movie">Movies</option>
          <option value="series">Series</option>
        </select>
      </div>

      {/* Bulk actions */}
      <div style={{ marginTop: 16, display: 'flex', gap: 8, alignItems: 'center' }}>
        <button
          disabled={Object.keys(selected).length === 0 || working}
          onClick={async () => {
            try {
              setWorking(true)
              const keys = Object.keys(selected)
              for (const k of keys) {
                await api.delete(`/api/cache/content/${k}`).then(r => r.data)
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
              // Refresh stats and list after optimization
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
                  checked={!!((listQuery.data as any)?.content?.length && (listQuery.data as any).content.every((i: CacheItem) => selected[i.cache_key]))}
                  onChange={e => {
                    const next: Record<string, CacheItem> = {}
                    if (e.currentTarget.checked) {
                      for (const i of ((listQuery.data as any)?.content ?? []) as CacheItem[]) {
                        next[i.cache_key] = i
                      }
                    }
                    setSelected(next)
                  }}
                />
              </Th>
              <Th>Title</Th>
              <Th>Type</Th>
              <Th>Torrents</Th>
              <Th>Created</Th>
              {/* actions column removed; use bulk actions above */}
            </tr>
          </thead>
          <tbody>
            {listQuery.isLoading && (
              <tr><td colSpan={5} style={{ padding: 12 }}>Loading…</td></tr>
            )}
            {(() => {
              console.log('Dashboard: Render - isLoading:', listQuery.isLoading, 'data:', listQuery.data)
              const content = (listQuery.data as any)?.content
              console.log('Dashboard: Render - content:', content, 'length:', content?.length ?? 0)
              if (content && content.length > 0) {
                return content.map((item: CacheItem) => (

              <tr key={item.cache_key}>
                <Td>
                  <input
                    type="checkbox"
                    checked={!!selected[item.cache_key]}
                    onChange={e => {
                      const isChecked = e.currentTarget?.checked ?? false
                      setSelected(prev => {
                        const copy = { ...prev }
                        if (isChecked) copy[item.cache_key] = item; else delete copy[item.cache_key]
                        return copy
                      })
                    }}
                  />
                </Td>
                <Td>
                  <span
                    role="link"
                    tabIndex={0}
                    onClick={() => openDetails(item)}
                    onKeyDown={(e) => { if (e.key === 'Enter' || e.key === ' ') { e.preventDefault(); openDetails(item) } }}
                    style={{ cursor: 'pointer', color: '#93c5fd', textDecoration: 'none' }}
                    onMouseEnter={(e) => { (e.currentTarget as HTMLSpanElement).style.textDecoration = 'underline' }}
                    onMouseLeave={(e) => { (e.currentTarget as HTMLSpanElement).style.textDecoration = 'none' }}
                  >
                    {item.title}
                  </span>
                </Td>
                <Td>{item.content_type}</Td>
                <Td>{item.torrent_count}</Td>
                <Td>{new Date(item.created_at).toLocaleString()}</Td>
              </tr>
              ))
              }
              return null
            })()}
            {!listQuery.isLoading && listQuery.data && (listQuery.data as any).content?.length === 0 && (
              <tr><td colSpan={5} style={{ padding: 12 }}>No results</td></tr>
            )}
          </tbody>
        </table>
      </div>

      <div style={{ marginTop: 16 }}>
        <ActivityPanel />
      </div>

      <div style={{ marginTop: 12, display: 'flex', gap: 8, alignItems: 'center' }}>
        <button disabled={page <= 1} onClick={() => setPage((p: number) => Math.max(1, p - 1))}>Prev</button>
        <div>Page {(listQuery.data as any)?.pagination?.page ?? page} / {(listQuery.data as any)?.pagination?.total_pages ?? 1}</div>
        <button disabled={((listQuery.data as any)?.pagination?.page ?? 1) >= ((listQuery.data as any)?.pagination?.total_pages ?? 1)} onClick={() => setPage((p: number) => p + 1)}>Next</button>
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

function MenuItem({ onClick, children }: { onClick: () => void; children: React.ReactNode }) {
  return (
    <div
      onClick={onClick}
      style={{ padding: '8px 12px', cursor: 'pointer', borderBottom: '1px solid #1f2937' }}
      onMouseEnter={e => ((e.currentTarget as HTMLDivElement).style.background = '#111827')}
      onMouseLeave={e => ((e.currentTarget as HTMLDivElement).style.background = 'transparent')}
    >
      {children}
    </div>
  )
}
