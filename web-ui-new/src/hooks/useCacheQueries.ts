import { useQuery } from '@tanstack/react-query'
import api from '../services/api'

export function useCacheStats() {
  return useQuery({
    queryKey: ['cache-stats'],
    queryFn: async () => {
      const res = await api.get<any>('/api/cache/stats')
      let payload: any = res.data
      if (payload && typeof payload === 'object' && payload.data) {
        payload = payload.data
      }
      return payload as any
    },
    staleTime: 30000, // Stats update frequently, cache for 30 seconds
    gcTime: 2 * 60 * 1000, // Keep in cache for 2 minutes
  })
}

export interface UseCacheContentOptions {
  page: number
  limit: number
  submittedQuery: string
  contentType?: string
  useClientSidePagination?: boolean
}

export function useCacheContent(options: UseCacheContentOptions) {
  const { page, limit, submittedQuery, contentType, useClientSidePagination } = options

  return useQuery({
    queryKey: ['cache-content', page, limit, submittedQuery, contentType],
    queryFn: async () => {
      const params: any = { page, limit: useClientSidePagination ? limit + 1 : limit }
      if (submittedQuery.trim()) params.search = submittedQuery.trim()
      if (contentType) params.type = contentType
      
      const res = await api.get<any>('/api/cache/content', params)
      
      let payload: any = res.data
      if (payload && typeof payload === 'object' && payload.data) {
        payload = payload.data
      }
      
      const content = payload.content || []
      const pagination = payload.pagination || {}
      const total = payload.total ?? payload.count ?? payload.total_items ?? pagination.total_count ?? null
      const total_pages = pagination.total_pages ?? null
      const server_limit = pagination.limit ?? params.limit
      
      let hasMore = false
      let pageContent = content
      
      if (useClientSidePagination) {
        hasMore = total == null ? (content.length > params.limit) : false
        pageContent = (content.length > params.limit) ? content.slice(0, params.limit) : content
      } else {
        hasMore = total_pages != null ? (page < total_pages) : false
      }
      
      return { content: pageContent, total, total_pages, server_limit, hasMore } as any
    },
    staleTime: 30000, // Cache content for 30 seconds (SSE will invalidate when needed)
    gcTime: 2 * 60 * 1000, // Keep in cache for 2 minutes
  })
}




