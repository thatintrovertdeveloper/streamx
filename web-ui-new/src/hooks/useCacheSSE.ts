import { useEffect } from 'react'
import { QueryClient } from '@tanstack/react-query'

export function useCacheSSE(queryClient: QueryClient) {
  useEffect(() => {
    if (typeof window === 'undefined') return
    let es: EventSource | null = null
    let retries = 0
    let closed = false

    const connect = () => {
      if (closed) return
      try {
        es = new EventSource('/api/events')
      } catch (err) {
        scheduleReconnect()
        return
      }

      const handleUpdate = (ev: MessageEvent) => {
        try {
          const payload = JSON.parse((ev as any).data || '{}')
          if (payload.action === 'upsert' || payload.action === 'delete') {
            queryClient.invalidateQueries({ queryKey: ['cache-content'] })
            queryClient.invalidateQueries({ queryKey: ['cache-stats'] })
          }
        } catch {
          // ignore
        }
      }

      es.addEventListener('cache_updated', handleUpdate)
      es.addEventListener('cache_deleted', handleUpdate)

      es.onerror = () => {
        try { es?.close() } catch {}
        es = null
        scheduleReconnect()
      }
    }

    const scheduleReconnect = () => {
      if (closed) return
      const delay = Math.min(30000, 1000 * Math.pow(2, retries))
      retries += 1
      setTimeout(() => {
        connect()
      }, delay)
    }

    connect()

    return () => {
      closed = true
      try { es?.close() } catch {}
      es = null
    }
  }, [queryClient])
}


