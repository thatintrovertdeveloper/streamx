// @ts-nocheck
import React from 'react'
import { useParams } from 'react-router-dom'
import { useQuery } from '@tanstack/react-query'
import api from '../services/api'
// inline torrents view per entry instead of modal

type MovieEntry = {
  cache_key: string
  imdb_id: string
  title: string
  content_type: 'movie'
  torrent_count: number
  created_at: string
}

export default function MovieDetails() {
  const { groupKey = '' } = useParams()
  const [selected, setSelected] = React.useState<Record<string, boolean>>({})
  const detailsQuery = useQuery({
    queryKey: ['movie-details', groupKey],
    queryFn: async () => {
      const encoded = encodeURIComponent(groupKey)
      const res = await api.get<any>(`/api/cache/movies/${encoded}`)
      let payload: any = res.data
      if (payload && typeof payload === 'object' && payload.data) payload = payload.data
      payload.entries = payload.entries || []
      return payload as { title: string; imdb_id: string; entries: MovieEntry[]; total_torrents: number }
    },
    enabled: !!groupKey,
  })

  const handleDelete = async (cacheKey: string) => {
    await api.delete(`/api/cache/content/${cacheKey}`)
    await detailsQuery.refetch()
  }

  const handleRequest = async () => {
    if (!detailsQuery.data) return
    await api.post('/api/cache/request', { imdb_id: detailsQuery.data.imdb_id, title: detailsQuery.data.title, content_type: 'movie' })
  }

  const [openRows, setOpenRows] = React.useState<Record<string, boolean>>({})
  const [useInternalScroll, setUseInternalScroll] = React.useState<boolean | undefined>(undefined)
  // Auto open first entry once on load
  React.useEffect(() => {
    if (!detailsQuery.data?.entries || detailsQuery.data.entries.length === 0) return
    const hasOpen = Object.values(openRows).some(Boolean)
    if (!hasOpen) {
      const first = detailsQuery.data.entries[0]
      setOpenRows({ [first.cache_key]: true })
    }
  }, [detailsQuery.data])

  return (
    <div className="page-inner">
      <h2>{detailsQuery.data?.title ?? 'Movie'}</h2>
      <div style={{ color: '#94a3b8', marginTop: -8, marginBottom: 12 }}>IMDB: {detailsQuery.data?.imdb_id}</div>

      <div style={{ marginBottom: 8, display: 'flex', gap: 8, alignItems: 'center', justifyContent: 'space-between' }}>
        <div>
          <button onClick={handleRequest}>Request</button>
          <button
          onClick={async () => {
            for (const e of (detailsQuery.data?.entries ?? [])) {
              if (selected[e.cache_key]) { await api.delete(`/api/cache/content/${e.cache_key}`) }
            }
            setSelected({})
            await detailsQuery.refetch()
          }}
          disabled={Object.values(selected).every(v => !v)}
        >Delete selected</button>
        </div>
        <div>
          <label style={{ color: '#cbd5e1', marginRight: 8 }}>Internal table scroll</label>
          <input type="checkbox" checked={!!useInternalScroll} onChange={e => setUseInternalScroll(e.currentTarget.checked ? true : undefined)} />
        </div>
      </div>

      <div className="data-table-container">
        <table className="data-table" style={{ width: '100%', borderCollapse: 'collapse' }}>
          <thead style={{ background: '#111827' }}>
            <tr>
              <Th></Th>
              <Th>Title</Th>
              <Th>Torrents</Th>
              <Th>Created</Th>
            </tr>
          </thead>
          <tbody>
                {detailsQuery.data?.entries?.map((e: MovieEntry) => (
              <React.Fragment key={e.cache_key}>
                <tr>
                  <Td>
                    <input
                      type="checkbox"
                      checked={selected[e.cache_key] === true}
                      onChange={ev => {
                        const isChecked = ev.currentTarget?.checked ?? false
                        setSelected(prev => ({ ...prev, [e.cache_key]: isChecked }))
                      }}
                    />
                  </Td>
                  <Td>
                    <span
                      role="button"
                      tabIndex={0}
                      onClick={() => setOpenRows(prev => ({ ...prev, [e.cache_key]: !prev[e.cache_key] }))}
                      onKeyDown={(ev) => { if (ev.key === 'Enter' || ev.key === ' ') { ev.preventDefault(); setOpenRows(prev => ({ ...prev, [e.cache_key]: !prev[e.cache_key] })) } }}
                      style={{ cursor: 'pointer', color: '#93c5fd' }}
                    >
                      {openRows[e.cache_key] ? '▾ ' : '▸ '}{e.title}
                    </span>
                  </Td>
                  <Td>{e.torrent_count}</Td>
                  <Td>{new Date(e.created_at).toLocaleString()}</Td>
                </tr>
                {openRows[e.cache_key] && (
                  <tr>
                    <td colSpan={4} style={{ padding: 0 }}>
                      <TorrentsInline cacheKey={e.cache_key} />
                    </td>
                  </tr>
                )}
              </React.Fragment>
            ))}
          </tbody>
        </table>
      </div>
    </div>
  )
}

function Th({ children }: { children: React.ReactNode }) {
  return <th style={{ textAlign: 'left', padding: 10, borderBottom: '1px solid #1f2937', color: '#cbd5e1', fontWeight: 500 }}>{children}</th>
}

function Td({ children }: { children: React.ReactNode }) {
  return <td style={{ padding: 10, borderBottom: '1px solid #0b1220' }}>{children}</td>
}

function TorrentsInline({ cacheKey }: { cacheKey: string }) {
  // Use a simple in-memory cache to avoid repeated requests for the same cacheKey
  const cacheRef = React.useRef<Record<string, any[]>>({})
  const q = useQuery({
    queryKey: ['torrents-inline', cacheKey],
    queryFn: async () => {
      if (cacheRef.current[cacheKey]) return cacheRef.current[cacheKey]
      const encoded = encodeURIComponent(cacheKey)
      const res = await api.get<any>(`/api/cache/item/${encoded}/torrents`, undefined, { timeout: 30000 })
      const data = (res?.data?.data?.torrents ?? res?.data?.torrents ?? res?.torrents ?? []) as any[]
      cacheRef.current[cacheKey] = data
      return data
    },
    enabled: !!cacheKey,
  })
  return (
    <div style={{ padding: 8, background: '#0b0f17', borderTop: '1px solid #1f2937' }}>
      {q.isLoading ? (
        <div>Loading torrents…</div>
      ) : q.data?.length ? (
        <table style={{ width: '100%', borderCollapse: 'collapse' }}>
          <thead>
            <tr>
              <Th>Provider</Th>
              <Th>Title</Th>
              <Th>Quality</Th>
              <Th>Seeders</Th>
              <Th>Size</Th>
            </tr>
          </thead>
          <tbody>
            {q.data.map((t: any, idx: number) => (
              <tr key={idx}>
                <Td>{t.indexer ?? 'N/A'}</Td>
                <Td>{t.title ?? ''}</Td>
                <Td>{t.quality ?? ''}</Td>
                <Td>{t.seeders ?? 0}</Td>
                <Td>{formatSize(t.size)}</Td>
              </tr>
            ))}
          </tbody>
        </table>
      ) : (
        <div>No torrents</div>
      )}
    </div>
  )
}

function formatSize(size?: number) {
  if (!size || size <= 0) return ''
  const units = ['B','KB','MB','GB','TB']
  let s = size
  let i = 0
  while (s >= 1024 && i < units.length-1) { s /= 1024; i++ }
  return `${s.toFixed(1)} ${units[i]}`
}


