// @ts-nocheck
import React from 'react'
import { useQuery } from '@tanstack/react-query'
import api from '../services/api'

type RequestItem = {
  id: string
  mediaType: string
  mediaId: string
  title?: string
  scope?: string
  status: string
  createdAt: string
  updatedAt?: string
}

export default function ActivityPanel() {
  const reqs = useQuery({
    queryKey: ['requests'],
    queryFn: async () => {
      // Try /api/requests; accept either array payload or { data: [...] }
      try {
        const res = await api.get<any>('/api/requests', { page: 1, perPage: 10 })
        if (Array.isArray(res)) return res as RequestItem[]
        if (res && Array.isArray(res.data)) return res.data as RequestItem[]
        return []
      } catch {
        return []
      }
    },
    refetchInterval: 10000,
  })

  return (
    <div style={{ border: '1px solid #1f2937', borderRadius: 6, padding: 12 }}>
      <div style={{ fontWeight: 600, marginBottom: 8 }}>Activity / Queue</div>
      {Array.isArray(reqs.data) && reqs.data.length ? (
        <ul style={{ listStyle: 'none', padding: 0, margin: 0 }}>
          {reqs.data.map(r => (
            <li key={r.id} style={{ display: 'flex', justifyContent: 'space-between', padding: '6px 0', borderBottom: '1px solid #0b1220' }}>
              <span>{r.title ?? r.mediaId}</span>
              <span style={{ color: '#94a3b8' }}>{r.status}</span>
            </li>
          ))}
        </ul>
      ) : (
        <div style={{ color: '#94a3b8' }}>No recent requests</div>
      )}
    </div>
  )
}
