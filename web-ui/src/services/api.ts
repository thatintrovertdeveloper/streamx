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

  async delete<T = any>(url: string, config?: any): Promise<{ data: T }> {
    const res = await this.instance.delete(url, config)
    return { data: res.data }
  }
}

const api = new ApiClient()
export default api
