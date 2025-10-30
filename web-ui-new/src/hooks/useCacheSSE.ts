import { useEffect } from 'react'
import { QueryClient } from '@tanstack/react-query'

export function useCacheSSE(queryClient: QueryClient) {
  useEffect(() => {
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
          queryClient.invalidateQueries({ queryKey: ['cache-content'] })
          queryClient.invalidateQueries({ queryKey: ['cache-stats'] })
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
}


