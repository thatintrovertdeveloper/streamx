// @ts-ignore - axios types not available in this environment
import axios from 'axios'

interface AxiosResponse<T = any> {
  data: T
  status: number
  headers: Record<string, string>
}

class ApiClient {
  private instance = axios.create({
    baseURL: window.location.origin, // Use the same origin as the current page
    timeout: 15000,
    headers: { 'Content-Type': 'application/json' },
  })

  async get<T = any>(url: string, params?: Record<string, any>, config?: any): Promise<{ data: T }> {
    const res: AxiosResponse<T> = await this.instance.get(url, { params, ...(config || {}) })
    return { data: res.data }
  }

  async post<T = any>(url: string, data?: any, config?: any): Promise<{ data: T }> {
    const res: AxiosResponse<T> = await this.instance.post(url, data, config)
    return { data: res.data }
  }

  async put<T = any>(url: string, data?: any, config?: any): Promise<{ data: T }> {
    const res: AxiosResponse<T> = await this.instance.put(url, data, config)
    return { data: res.data }
  }

  async delete<T = any>(url: string, config?: any): Promise<{ data: T }> {
    const res: AxiosResponse<T> = await this.instance.delete(url, config)
    return { data: res.data }
  }

  traktSearch(opts: { scope?: string; query?: string; type?: string; page?: number; limit?: number; mode?: string; strict?: boolean; years?: string; genres?: string; languages?: string; ratings?: string } | string, type?: string, limit?: number) {
    let params: any
    if (typeof opts === 'string') {
      // Simple text search
      params = { q: opts, strict: false } // Disable strict filtering by default for better results
      if (type && type !== 'all') params.type = type
      if (limit) params.limit = limit
      return this.get('/trakt/search', params)
    } else {
      params = {}
      const scope = opts.scope || 'search'
      
      if (scope === 'search' || scope === 'discovery') {
        // Text search or discovery mode
        params.scope = scope // Add scope parameter
        if (opts.query && opts.query.trim()) {
          params.q = opts.query.trim()
        }
        // Apply type mapping for search/discovery modes too
        if (opts.type && opts.type !== 'all') {
          if (opts.type === 'series') {
            params.type = 'shows'
          } else if (opts.type === 'movie') {
            params.type = 'movies'
          } else {
            params.type = opts.type
          }
        }
        if (opts.page) params.page = opts.page
        if (opts.limit) params.limit = opts.limit
        if (opts.mode) params.mode = opts.mode
        // Default to non-strict filtering for better search results
        params.strict = opts.strict !== undefined ? opts.strict : false
        // Add new filtering parameters
        if (opts.years) params.years = opts.years
        if (opts.genres) params.genres = opts.genres
        if (opts.languages) params.languages = opts.languages
        if (opts.ratings) params.ratings = opts.ratings
        return this.get('/trakt/search', params)
      } else {
        // Scope-based endpoints (trending, popular, anticipated)
        if (opts.type) {
          if (opts.type === 'series') {
            params.type = 'shows'
          } else if (opts.type === 'movie') {
            params.type = 'movies'
          } else {
            params.type = opts.type
          }
        }
        if (opts.limit) params.limit = opts.limit
        
        switch (scope) {
          case 'trending':
            return this.get('/trakt/trending', params)
          case 'popular':
            return this.get('/trakt/popular', params)
          case 'anticipated':
            return this.get('/trakt/anticipated', params)
          default:
            // Fallback to search if unknown scope
            if (opts.query && opts.query.trim()) {
              params.q = opts.query.trim()
            }
            return this.get('/trakt/search', params)
        }
      }
    }
  }

  async getTmdbImages(tmdbId: number, type: 'movie' | 'tv' = 'movie'): Promise<{ data: any }> {
    try {
      // Call backend endpoint to get TMDB images using the configured API key
      const response = await this.get(`/api/tmdb/images/${tmdbId}?type=${type}`)
      return response
    } catch (error) {
      console.log('TMDB API not available, using placeholder')
      return { data: null }
    }
  }

  // Cache management
  async getCacheStats(): Promise<{ data: any }> {
    return this.get('/cache-stats')
  }

  async getCacheStatsByType(): Promise<{ data: any }> {
    return this.get('/cache-stats/by-type')
  }
}

const api = new ApiClient()
export default api
export { api }
