// @ts-nocheck
import axios from 'axios'

class ApiClient {
  private instance = axios.create({
    baseURL: '',
    timeout: 15000,
    headers: { 'Content-Type': 'application/json' },
  })

  async get<T = any>(url: string, params?: Record<string, any>, config?: any): Promise<{ data: T }> {
    console.log('API GET request:', { url, params, config })
    const res = await this.instance.get(url, { params, ...(config || {}) })
    console.log('API GET response:', { status: res.status, data: res.data, headers: res.headers })
    return { data: res.data }
  }

  async post<T = any>(url: string, data?: any, config?: any): Promise<{ data: T }> {
    const res = await this.instance.post(url, data, config)
    return { data: res.data }
  }

  async put<T = any>(url: string, data?: any, config?: any): Promise<{ data: T }> {
    const res = await this.instance.put(url, data, config)
    return { data: res.data }
  }

  async delete<T = any>(url: string, config?: any): Promise<{ data: T }> {
    const res = await this.instance.delete(url, config)
    return { data: res.data }
  }
  traktSearch(opts: { scope?: string; query?: string; type?: string; page?: number; limit?: number; mode?: string } | string, type?: string, limit?: number) {
    let params: any
    if (typeof opts === 'string') {
      params = { q: opts }
      if (type && type !== 'all') params.type = type
      if (limit) params.limit = limit
    } else {
      params = {}
      const scope = opts.scope || 'search'
      params.scope = scope
      if (scope === 'search') {
        params.q = opts.query || ''
      } else if (opts.query) {
        params.q = opts.query
      }
      if (opts.type && opts.type !== 'all') params.type = opts.type
      if (opts.page) params.page = opts.page
      if (opts.limit) params.limit = opts.limit
      if (opts.mode) params.mode = opts.mode
    }
    return this.get('/trakt/search', params)
  }
}

const api = new ApiClient()
export default api
export { api }
