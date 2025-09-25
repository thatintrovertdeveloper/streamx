// @ts-nocheck
import React from 'react'
import { useQuery } from '@tanstack/react-query'
import api from '../services/api'

type Props = { open: boolean; onClose: () => void; cacheKey: string | null }

export default function TorrentsModal({ open, onClose, cacheKey }: Props) {
  const enabled = open && !!cacheKey
  const q = useQuery({
    queryKey: ['torrents', cacheKey],
    queryFn: async () => {
      if (!cacheKey) return []
      const encoded = encodeURIComponent(cacheKey)
      const res = await api.get<any>(`/api/cache/item/${encoded}/torrents`)
      const data = (res?.data?.data?.torrents ?? res?.data?.torrents ?? res?.torrents ?? []) as any[]
      return data
    },
    enabled,
  })

  if (!open) return null

  return (
    <div style={{ position: 'fixed', inset: 0, background: 'rgba(0,0,0,0.6)', display: 'flex', alignItems: 'center', justifyContent: 'center', zIndex: 1000 }} onClick={onClose}>
      <div style={{ width: '90%', maxWidth: 900, maxHeight: '80%', overflow: 'auto', background: '#0b0f17', border: '1px solid #1f2937', borderRadius: 8, padding: 16 }} onClick={e => e.stopPropagation()}>
        <div style={{ display: 'flex', justifyContent: 'space-between', alignItems: 'center', marginBottom: 8 }}>
          <div style={{ fontWeight: 600 }}>Torrents</div>
          <button onClick={onClose}>Close</button>
        </div>
        {q.isLoading ? (
          <div>Loading…</div>
        ) : q.data?.length ? (
          <table style={{ width: '100%', borderCollapse: 'collapse' }}>
            <thead style={{ background: '#111827' }}>
              <tr>
                <Th>Provider</Th>
                <Th>Title</Th>
                <Th>Quality</Th>
                <Th>Seeders</Th>
                <Th>Size</Th>
                <Th>Magnet</Th>
                <Th></Th>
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
                  <Td>{t.magnetUrl ? <a href={t.magnetUrl}>Magnet</a> : ''}</Td>
                  <Td>
                    <button onClick={async () => {
                      if (!cacheKey) return
                      const encoded = encodeURIComponent(cacheKey)
                      const qp = new URLSearchParams()
                      if (t.guid) qp.set('guid', t.guid)
                      else if (t.infoHash) qp.set('infoHash', t.infoHash)
                      else if (t.magnetUrl) qp.set('magnetUrl', t.magnetUrl)
                      if (![...qp.keys()].length) return
                      await api.delete(`/api/cache/item/${encoded}/torrent?${qp.toString()}`)
                      q.refetch()
                    }}>Delete</button>
                  </Td>
                </tr>
              ))}
            </tbody>
          </table>
        ) : (
          <div>No torrents</div>
        )}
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

function formatSize(size?: number) {
  if (!size || size <= 0) return ''
  const units = ['B','KB','MB','GB','TB']
  let s = size
  let i = 0
  while (s >= 1024 && i < units.length-1) { s /= 1024; i++ }
  return `${s.toFixed(1)} ${units[i]}`
}


