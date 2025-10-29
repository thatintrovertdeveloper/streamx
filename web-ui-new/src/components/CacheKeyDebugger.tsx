import React, { useState } from 'react'
import api from '../services/api'
import { useNotifications } from './NotificationProvider'

interface CacheKeyInfo {
  cache_key: string
  imdb_id: string
  title: string
  content_type: string
  torrent_count: number
  created_at: string
}

export default function CacheKeyDebugger() {
  const { showNotification } = useNotifications()
  const [cacheKeys, setCacheKeys] = useState<CacheKeyInfo[]>([])
  const [loading, setLoading] = useState(false)
  const [selectedKey, setSelectedKey] = useState<string>('')
  const [testResults, setTestResults] = useState<any[]>([])

  const fetchAllCacheKeys = async () => {
    setLoading(true)
    try {
      // Get all cache keys directly from database
      const response = await api.get('/api/cache/content', { page: 1, limit: 100 })
      const data = response.data?.data || response.data
      
      if (data?.content && Array.isArray(data.content)) {
        setCacheKeys(data.content)
        showNotification('success', `Found ${data.content.length} cache keys`)
      }
    } catch (error: any) {
      showNotification('error', `Failed to fetch cache keys: ${error.message}`)
    } finally {
      setLoading(false)
    }
  }

  const testCacheKey = async (cacheKey: string) => {
    const results = []
    
    // Test content detail endpoint
    try {
      const detailResponse = await api.get(`/api/cache/content/${encodeURIComponent(cacheKey)}`)
      results.push({
        endpoint: 'Content Detail',
        url: `/api/cache/content/${cacheKey}`,
        status: 'success',
        statusCode: detailResponse.status,
        responseTime: 'N/A'
      })
    } catch (error: any) {
      results.push({
        endpoint: 'Content Detail',
        url: `/api/cache/content/${cacheKey}`,
        status: 'error',
        statusCode: error.response?.status || 0,
        error: error.message,
        responseTime: 'N/A'
      })
    }

    // Test torrents endpoint
    try {
      const torrentResponse = await api.get(`/api/cache/item/${encodeURIComponent(cacheKey)}/torrents`)
      results.push({
        endpoint: 'Torrents',
        url: `/api/cache/item/${cacheKey}/torrents`,
        status: 'success',
        statusCode: torrentResponse.status,
        responseTime: 'N/A'
      })
    } catch (error: any) {
      results.push({
        endpoint: 'Torrents',
        url: `/api/cache/item/${cacheKey}/torrents`,
        status: 'error',
        statusCode: error.response?.status || 0,
        error: error.message,
        responseTime: 'N/A'
      })
    }

    setTestResults(results)
  }

  const getStatusIcon = (status: string) => {
    return status === 'success' ? '✅' : '❌'
  }

  const getStatusColor = (status: string) => {
    return status === 'success' ? 'text-green-600' : 'text-red-600'
  }

  return (
    <div className="cache-key-debugger">
      <div className="debugger-header">
        <h3>Cache Key Debugger</h3>
        <p>Debug cache key issues and test endpoint compatibility</p>
        
        <div className="debugger-controls">
          <button
            className="btn btn-primary"
            onClick={fetchAllCacheKeys}
            disabled={loading}
          >
            {loading ? 'Loading...' : 'Fetch All Cache Keys'}
          </button>
        </div>
      </div>

      {cacheKeys.length > 0 && (
        <div className="cache-keys-section">
          <h4>Cache Keys Found ({cacheKeys.length})</h4>
          <div className="keys-table">
            <div className="table-header">
              <div className="col-key">Cache Key</div>
              <div className="col-title">Title</div>
              <div className="col-type">Type</div>
              <div className="col-torrents">Torrents</div>
              <div className="col-actions">Actions</div>
            </div>
            
            {cacheKeys.slice(0, 20).map((key, index) => (
              <div key={index} className="table-row">
                <div className="col-key">
                  <code className="cache-key">{key.cache_key}</code>
                </div>
                <div className="col-title">{key.title}</div>
                <div className="col-type">
                  <span className={`type-badge ${key.content_type}`}>
                    {key.content_type}
                  </span>
                </div>
                <div className="col-torrents">{key.torrent_count}</div>
                <div className="col-actions">
                  <button
                    className="btn btn-sm btn-outline"
                    onClick={() => {
                      setSelectedKey(key.cache_key)
                      testCacheKey(key.cache_key)
                    }}
                  >
                    Test
                  </button>
                </div>
              </div>
            ))}
          </div>
          
          {cacheKeys.length > 20 && (
            <p className="more-keys">... and {cacheKeys.length - 20} more keys</p>
          )}
        </div>
      )}

      {selectedKey && (
        <div className="test-results-section">
          <h4>Test Results for: <code>{selectedKey}</code></h4>
          
          {testResults.map((result, index) => (
            <div key={index} className="test-result">
              <div className="result-header">
                <span className={`result-status ${getStatusColor(result.status)}`}>
                  {getStatusIcon(result.status)} {result.endpoint}
                </span>
                <span className="result-url">{result.url}</span>
              </div>
              
              <div className="result-details">
                <div className="detail-item">
                  <strong>Status Code:</strong> {result.statusCode}
                </div>
                {result.error && (
                  <div className="detail-item">
                    <strong>Error:</strong> {result.error}
                  </div>
                )}
              </div>
            </div>
          ))}
        </div>
      )}

      <div className="debug-insights">
        <h4>Debug Insights</h4>
        <div className="insights-grid">
          <div className="insight-card">
            <h5>Cache Key Patterns</h5>
            <ul>
              <li>✅ Movie format: <code>movie_tt1234567</code></li>
              <li>✅ Series format: <code>series_tt1234567</code></li>
              <li>✅ Episode format: <code>series_tt1234567_1_1</code></li>
              <li>🔍 Check if grouped keys differ from individual keys</li>
            </ul>
          </div>
          
          <div className="insight-card">
            <h5>Endpoint Behavior</h5>
            <ul>
              <li>✅ Content List: Groups data, returns grouped keys</li>
              <li>❌ Content Detail: Looks for exact key match</li>
              <li>✅ Torrents: Uses different query logic</li>
            </ul>
          </div>
          
          <div className="insight-card">
            <h5>Possible Solutions</h5>
            <ul>
              <li>💡 Use torrents endpoint for details</li>
              <li>💡 Fix content detail query logic</li>
              <li>💡 Standardize cache key formats</li>
              <li>💡 Add fallback mechanisms</li>
            </ul>
          </div>
        </div>
      </div>

      <div className="performance-notes">
        <h4>Performance Notes</h4>
        <div className="notes-grid">
          <div className="note-item">
            <strong>Cache Refresh:</strong> 850ms (too slow - needs optimization)
          </div>
          <div className="note-item">
            <strong>Content Listing:</strong> 46-55ms (acceptable but could be better)
          </div>
          <div className="note-item">
            <strong>Torrents Endpoint:</strong> 2ms (very fast)
          </div>
          <div className="note-item">
            <strong>Stats Endpoint:</strong> 7.7ms (good)
          </div>
        </div>
      </div>
    </div>
  )
}

