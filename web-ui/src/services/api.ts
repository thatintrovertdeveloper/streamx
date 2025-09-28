// @ts-ignore - axios types not available in this environment
import axios from 'axios'

interface AxiosResponse<T = any> {
  data: T
  status: number
  headers: Record<string, string>
}

class ApiClient {
  private instance = axios.create({
    baseURL: '',
    timeout: 15000,
    headers: { 'Content-Type': 'application/json' },
  })

  async get<T = any>(url: string, params?: Record<string, any>, config?: any): Promise<{ data: T }> {
    console.log('API GET request:', { url, params: JSON.stringify(params, null, 2), config })
    const res: AxiosResponse<T> = await this.instance.get(url, { params, ...(config || {}) })
    console.log('API GET response:', { status: res.status, dataLength: Array.isArray(res.data) ? res.data.length : 'not array', headers: res.headers })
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
      params = { q: opts, strict: false } // Disable strict filtering by default for better results
      if (type && type !== 'all') params.type = type
      if (limit) params.limit = limit
    } else {
      params = {}
      const scope = opts.scope || 'search'
      params.scope = scope
      if (scope === 'search') {
        if (opts.query && opts.query.trim()) {
          params.q = opts.query.trim()
        }
      } else if (opts.query && opts.query.trim()) {
        params.q = opts.query.trim()
      }
      if (opts.type && opts.type !== 'all') params.type = opts.type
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
    }
    return this.get('/trakt/search', params)
  }
}

const api = new ApiClient()
export default api
export { api }
