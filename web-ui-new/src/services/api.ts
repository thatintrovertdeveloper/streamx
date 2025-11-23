import axios, { AxiosResponse } from 'axios'

// Using Axios' built-in types

class ApiClient {
  private instance = axios.create({
    baseURL: window.location.origin, // Use the same origin as the current page
    timeout: 60000, // 60 seconds - increased for unified discovery with multiple sources and enrichment
    headers: { 'Content-Type': 'application/json' },
  })

  constructor() {
    // Add request interceptor to log requests
    this.instance.interceptors.request.use(
      (config) => {
        if (config.url?.includes('/api/precache/query')) {
          console.log('DEBUG: Axios request interceptor - URL:', config.url)
          console.log('DEBUG: Axios request interceptor - params:', config.params)
          console.log('DEBUG: Axios request interceptor - full config:', JSON.stringify(config, null, 2))
        }
        return config
      },
      (error) => {
        return Promise.reject(error)
      }
    )
  }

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
      // Unified search mode (no scope parameter needed)
      // Both text search and filtered discovery use the same endpoint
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
    }
  }

  async getTmdbImages(tmdbId: number, type: 'movie' | 'tv' = 'movie'): Promise<{ data: any }> {
    try {
      // Call backend endpoint to get TMDB images using the configured API key
      const response = await this.get(`/api/tmdb/images/${tmdbId}?type=${type}`)
      return response
    } catch (error) {
      return { data: null }
    }
  }

  unifiedSearch(opts: { query?: string; type?: string; mode?: string; page?: number; limit?: number; sources?: string[]; years?: string; genres?: string; languages?: string; ratings?: string }) {
    const params: any = {}
    if (opts.query && opts.query.trim()) {
      params.q = opts.query.trim()
    }
    if (opts.type && opts.type !== 'all') {
      params.type = opts.type
    }
    if (opts.mode) {
      params.mode = opts.mode
    }
    if (opts.page) params.page = opts.page
    if (opts.limit) params.limit = opts.limit
    if (opts.sources && opts.sources.length > 0) {
      params.sources = opts.sources.join(',')
    }
    if (opts.years) params.years = opts.years
    if (opts.genres) params.genres = opts.genres
    if (opts.languages) params.languages = opts.languages
    if (opts.ratings) params.ratings = opts.ratings
    return this.get('/api/discover/search', params)
  }

}

const api = new ApiClient()
export default api
export { api }
