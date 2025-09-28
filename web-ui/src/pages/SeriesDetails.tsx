// @ts-nocheck
import React from 'react'
import { useParams } from 'react-router-dom'
import { useQuery } from '@tanstack/react-query'
import api from '../services/api'
// inline torrents dropdown per episode instead of modal

type Episode = {
  cache_key: string
  imdb_id: string
  title: string
  content_type: 'series' | 'movie'
  torrent_count: number
  created_at: string
  season?: number
  episode?: number
  seeders?: number
}

export default function SeriesDetails() {
  const { groupKey = '' } = useParams()
  const [selected, setSelected] = React.useState<Record<string, boolean>>({})
  const detailsQuery = useQuery({
    queryKey: ['series-details', groupKey],
    queryFn: async () => {
      // Encode groupKey to ensure spaces/special chars are safely transmitted
      const encoded = encodeURIComponent(groupKey)
      const res = await api.get<any>(`/api/cache/series/${encoded}`, undefined, { timeout: 30000 })
      // Normalize payload: backend returns { status, data: { ... } }
      let payload: any = res.data
      if (payload && typeof payload === 'object' && payload.data) payload = payload.data
      payload.seasons = payload.seasons || []
      payload.episodes = payload.episodes || []
      return payload as { series_title: string; imdb_id: string; content_type: string; seasons: any[]; episodes: Episode[] }
    },
    enabled: !!groupKey,
  })

  const handleDelete = async (cacheKey: string) => {
    await api.delete(`/api/cache/content/${cacheKey}`)
    await detailsQuery.refetch()
  }

  const handleRequest = async (imdbId: string) => {
    const encoded = encodeURIComponent(imdbId)
    await api.post(`/api/cache/series/${encoded}/request-missing`)
  }

  const bySeason = React.useMemo(() => {
    const map = new Map<number, Episode[]>()
    for (const ep of detailsQuery.data?.episodes ?? []) {
      const s = ep.season ?? 0
      if (!map.has(s)) map.set(s, [])
      map.get(s)!.push(ep)
    }
    return map
  }, [detailsQuery.data])

  const [openRows, setOpenRows] = React.useState<Record<string, boolean>>({})
  const [useInternalScroll, setUseInternalScroll] = React.useState<boolean | undefined>(undefined)

  return (
    <div className="page-inner">
      <h2>{(detailsQuery.data?.series_title ?? 'Details').replace(/\s*\((?:\d+\/\d+\s+episodes|Series)\)\s*$/i, '')}</h2>
      <div style={{ color: '#94a3b8', marginTop: -8, marginBottom: 12 }}>IMDB: {detailsQuery.data?.imdb_id}</div>

      <div style={{ marginBottom: 12, display: 'flex', gap: 8, alignItems: 'center', justifyContent: 'space-between' }}>
        <div>
          <button onClick={() => handleRequest(detailsQuery.data?.imdb_id ?? '')}>Request all missing</button>
          <button
            disabled={Object.values(selected).every(v => !v)}
            onClick={async () => {
              const keys = Object.entries(selected).filter(([,v]) => v).map(([k]) => k)
              for (const k of keys) { await api.delete(`/api/cache/content/${k}`) }
              setSelected({})
              await detailsQuery.refetch()
            }}
          >Delete selected</button>
        </div>
        <div>
          <label style={{ color: '#cbd5e1', marginRight: 8 }}>Internal table scroll</label>
          <input type="checkbox" checked={!!useInternalScroll} onChange={e => setUseInternalScroll(e.currentTarget.checked ? true : undefined)} />
        </div>
      </div>

      {[...bySeason.keys()].sort((a,b)=>a-b).map(season => (
        <div key={season} style={{ marginBottom: 16 }}>
          <div style={{ fontWeight: 600, marginBottom: 8 }}>Season {season}</div>
          <div className="data-table-container">
            <table className="data-table" style={{ width: '100%', borderCollapse: 'collapse' }}>
              <thead style={{ background: '#111827' }}>
                <tr>
                  <Th></Th>
                  <Th>Episode</Th>
                  <Th>Title</Th>
                  <Th>Torrents</Th>
                  <Th>Seeders</Th>
                  <Th>Created</Th>
                  {/* actions at top; per-row menu removed */}
                </tr>
              </thead>
              <tbody>
                {bySeason.get(season)!.map(ep => (
                  <React.Fragment key={ep.cache_key}>
                    <tr>
                      <Td>
                        <input
                          type="checkbox"
                          checked={selected[ep.cache_key] === true}
                          onChange={e => {
                            const isChecked = !!(e.currentTarget && (e.currentTarget as HTMLInputElement).checked)
                            setSelected(prev => ({ ...prev, [ep.cache_key]: isChecked }))
                          }}
                        />
                      </Td>
                      <Td>S{ep.season}E{ep.episode}</Td>
                      <Td>
                        <span
                          role="button"
                          tabIndex={0}
                          onClick={() => setOpenRows(prev => {
                            const isOpen = !prev[ep.cache_key]
                            return isOpen ? { [ep.cache_key]: true } : {}
                          })}
                          onKeyDown={(e) => { if (e.key === 'Enter' || e.key === ' ') { e.preventDefault(); setOpenRows(prev => { const isOpen = !prev[ep.cache_key]; return isOpen ? { [ep.cache_key]: true } : {} }) } }}
                          style={{ cursor: 'pointer', color: '#93c5fd' }}
                        >
                          {openRows[ep.cache_key] ? '▾ ' : '▸ '}{ep.title}
                        </span>
                      </Td>
                      <Td>{ep.torrent_count}</Td>
                      <Td>{ep.seeders ?? 0}</Td>
                      <Td>{new Date(ep.created_at).toLocaleString()}</Td>
                    </tr>
                    {openRows[ep.cache_key] && (
                      <tr>
                        <td colSpan={6} style={{ padding: 0 }}>
                          <TorrentsInline cacheKey={ep.cache_key} />
                        </td>
                      </tr>
                    )}
                  </React.Fragment>
                ))}
              </tbody>
            </table>
          </div>
        </div>
      ))}
      {/* inline torrents used; no modal */}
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
  const cacheRef = React.useRef<Record<string, any[]>>({})
  const q = useQuery({
    queryKey: ['series-torrents-inline', cacheKey],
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
function RowMenu({ onView, onDelete }: { onView: () => void; onDelete: () => void }) {
  const [open, setOpen] = React.useState(false)
  return (
    <div style={{ position: 'relative' }}>
      <button
        onClick={() => setOpen(o => !o)}
        aria-label="More"
        title="More"
        style={{
          width: 28,
          height: 28,
          display: 'inline-flex',
          alignItems: 'center',
          justifyContent: 'center',
          background: 'transparent',
          color: '#cbd5e1',
          border: '1px solid #1f2937',
          borderRadius: 4,
          cursor: 'pointer'
        }}
      >
        <span style={{ fontSize: 16, lineHeight: '16px' }}>⋮</span>
      </button>
      {open && (
        <div style={{ position: 'absolute', right: 0, marginTop: 4, background: '#0f172a', border: '1px solid #1f2937', borderRadius: 6, minWidth: 160, zIndex: 100, boxShadow: '0 4px 16px rgba(0,0,0,0.4)' }}>
          <MenuItem onClick={() => { onView(); setOpen(false) }}>View torrents</MenuItem>
          <MenuItem onClick={async () => { await onDelete(); setOpen(false) }}>Delete</MenuItem>
        </div>
      )}
    </div>
  )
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


