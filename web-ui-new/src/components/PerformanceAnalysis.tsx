import React, { useState, useEffect } from 'react'
import api from '../services/api'

interface PerformanceMetrics {
  endpoint: string
  avgResponseTime: number
  successRate: number
  lastTested: Date
  issues: string[]
}

export default function PerformanceAnalysis() {
  const [metrics, setMetrics] = useState<PerformanceMetrics[]>([])
  const [isRunning, setIsRunning] = useState(false)
  const [testResults, setTestResults] = useState<any[]>([])

  const endpoints = [
    { name: 'Cache Stats', url: '/api/cache/stats', expectedTime: 10 },
    { name: 'Cache Content', url: '/api/cache/content', expectedTime: 60 },
    { name: 'Cache Content (Movies)', url: '/api/cache/content?type=movie', expectedTime: 5 },
    { name: 'Cache Content (Series)', url: '/api/cache/content?type=series', expectedTime: 5 },
    { name: 'Cache Content (Search)', url: '/api/cache/content?search=test', expectedTime: 3 },
    { name: 'Cache Content (Pagination)', url: '/api/cache/content?page=2&limit=5', expectedTime: 60 },
    { name: 'Events SSE', url: '/api/events', expectedTime: 1 }
  ]

  const runPerformanceTest = async () => {
    setIsRunning(true)
    const results: any[] = []
    
    for (const endpoint of endpoints) {
      const startTime = Date.now()
      try {
        const response = await api.get(endpoint.url)
        const responseTime = Date.now() - startTime
        
        results.push({
          endpoint: endpoint.name,
          url: endpoint.url,
          responseTime,
          status: 'success',
          statusCode: response.status,
          expectedTime: endpoint.expectedTime,
          performance: responseTime <= endpoint.expectedTime ? 'good' : 'slow',
          timestamp: new Date()
        })
      } catch (error: any) {
        const responseTime = Date.now() - startTime
        results.push({
          endpoint: endpoint.name,
          url: endpoint.url,
          responseTime,
          status: 'error',
          error: error.message,
          statusCode: error.response?.status || 0,
          expectedTime: endpoint.expectedTime,
          performance: 'error',
          timestamp: new Date()
        })
      }
    }
    
    setTestResults(results)
    setIsRunning(false)
  }

  const getPerformanceColor = (performance: string) => {
    switch (performance) {
      case 'good': return 'text-green-600'
      case 'slow': return 'text-yellow-600'
      case 'error': return 'text-red-600'
      default: return 'text-gray-600'
    }
  }

  const getPerformanceIcon = (performance: string) => {
    switch (performance) {
      case 'good': return '✅'
      case 'slow': return '⚠️'
      case 'error': return '❌'
      default: return '⏸️'
    }
  }

  const calculateSummary = () => {
    if (testResults.length === 0) return null
    
    const total = testResults.length
    const successful = testResults.filter(r => r.status === 'success').length
    const fast = testResults.filter(r => r.performance === 'good').length
    const slow = testResults.filter(r => r.performance === 'slow').length
    const errors = testResults.filter(r => r.performance === 'error').length
    
    const avgResponseTime = testResults
      .filter(r => r.status === 'success')
      .reduce((sum, r) => sum + r.responseTime, 0) / successful || 0
    
    return {
      total,
      successful,
      fast,
      slow,
      errors,
      successRate: Math.round((successful / total) * 100),
      avgResponseTime: Math.round(avgResponseTime)
    }
  }

  const summary = calculateSummary()

  return (
    <div className="performance-analysis">
      <div className="analysis-header">
        <h3>API Performance Analysis</h3>
        <p>Based on server logs and real-time testing</p>
        
        <button
          className="btn btn-primary"
          onClick={runPerformanceTest}
          disabled={isRunning}
        >
          {isRunning ? 'Running Tests...' : 'Run Performance Tests'}
        </button>
      </div>

      {summary && (
        <div className="performance-summary">
          <h4>Performance Summary</h4>
          <div className="summary-grid">
            <div className="summary-card">
              <div className="summary-value">{summary.successRate}%</div>
              <div className="summary-label">Success Rate</div>
            </div>
            <div className="summary-card">
              <div className="summary-value">{summary.avgResponseTime}ms</div>
              <div className="summary-label">Avg Response Time</div>
            </div>
            <div className="summary-card">
              <div className="summary-value">{summary.fast}</div>
              <div className="summary-label">Fast Endpoints</div>
            </div>
            <div className="summary-card">
              <div className="summary-value">{summary.slow}</div>
              <div className="summary-label">Slow Endpoints</div>
            </div>
            <div className="summary-card">
              <div className="summary-value">{summary.errors}</div>
              <div className="summary-label">Errors</div>
            </div>
          </div>
        </div>
      )}

      <div className="server-log-insights">
        <h4>Server Log Analysis</h4>
        <div className="insights-grid">
          <div className="insight-card">
            <h5>Database Performance</h5>
            <ul>
              <li>✅ Total cached content: 524 items</li>
              <li>✅ Movies: 85 rows → 78 groups</li>
              <li>✅ Series: 439 rows → 50 groups</li>
              <li>⚠️ Full content query: ~54ms (slow)</li>
            </ul>
          </div>
          
          <div className="insight-card">
            <h5>Cache Key Issues</h5>
            <ul>
              <li>❌ Colon format keys fail: <code>movie:tt1234567</code></li>
              <li>✅ Underscore format works: <code>movie_tt10548174_28_years_later</code></li>
              <li>⚠️ URL encoding issues with colons</li>
              <li>💡 Need to filter cache keys by format</li>
            </ul>
          </div>
          
          <div className="insight-card">
            <h5>Performance Issues</h5>
            <ul>
              <li>⚠️ Content listing: 53-61ms (slow)</li>
              <li>✅ Stats endpoint: 7.6ms (fast)</li>
              <li>✅ Search queries: 2.1ms (fast)</li>
              <li>✅ SSE connection: 0.1ms (very fast)</li>
            </ul>
          </div>
          
          <div className="insight-card">
            <h5>Recommendations</h5>
            <ul>
              <li>💡 Implement pagination optimization</li>
              <li>💡 Add database indexing for faster queries</li>
              <li>💡 Cache frequently accessed data</li>
              <li>💡 Use underscore format for cache keys</li>
            </ul>
          </div>
        </div>
      </div>

      {testResults.length > 0 && (
        <div className="test-results">
          <h4>Real-Time Test Results</h4>
          <div className="results-table">
            <div className="table-header">
              <div className="col-endpoint">Endpoint</div>
              <div className="col-time">Response Time</div>
              <div className="col-expected">Expected</div>
              <div className="col-performance">Performance</div>
              <div className="col-status">Status</div>
            </div>
            
            {testResults.map((result, index) => (
              <div key={index} className="table-row">
                <div className="col-endpoint">
                  <div className="endpoint-name">{result.endpoint}</div>
                  <div className="endpoint-url">{result.url}</div>
                </div>
                <div className="col-time">
                  <span className={`time-value ${getPerformanceColor(result.performance)}`}>
                    {result.responseTime}ms
                  </span>
                </div>
                <div className="col-expected">
                  <span className="expected-value">{result.expectedTime}ms</span>
                </div>
                <div className="col-performance">
                  <span className={`performance-badge ${getPerformanceColor(result.performance)}`}>
                    {getPerformanceIcon(result.performance)} {result.performance}
                  </span>
                </div>
                <div className="col-status">
                  <span className={`status-badge ${result.status === 'success' ? 'text-green-600' : 'text-red-600'}`}>
                    {result.status === 'success' ? '✅ Success' : '❌ Error'}
                  </span>
                </div>
              </div>
            ))}
          </div>
        </div>
      )}

      <div className="optimization-suggestions">
        <h4>Optimization Suggestions</h4>
        <div className="suggestions-list">
          <div className="suggestion-item">
            <h5>Database Optimization</h5>
            <p>Add indexes on frequently queried columns (title, content_type, created_at) to improve query performance from 54ms to under 20ms.</p>
          </div>
          
          <div className="suggestion-item">
            <h5>Cache Key Standardization</h5>
            <p>Standardize cache key format to use underscores instead of colons to avoid URL encoding issues and improve reliability.</p>
          </div>
          
          <div className="suggestion-item">
            <h5>Pagination Optimization</h5>
            <p>Implement cursor-based pagination instead of offset-based to improve performance for large datasets.</p>
          </div>
          
          <div className="suggestion-item">
            <h5>Response Caching</h5>
            <p>Add Redis caching for frequently accessed endpoints like stats and content lists to reduce database load.</p>
          </div>
        </div>
      </div>
    </div>
  )
}

