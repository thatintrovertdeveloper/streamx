import React, { useState } from 'react'
import { useQuery } from '@tanstack/react-query'
import api from '../services/api'
import { useNotifications } from './NotificationProvider'

interface APITest {
  name: string
  endpoint: string
  method: 'GET' | 'POST' | 'DELETE'
  params?: Record<string, any>
  body?: any
  expectedStatus?: number
  description: string
}

interface TestResult {
  test: APITest
  status: 'pending' | 'running' | 'passed' | 'failed'
  response?: any
  error?: string
  duration?: number
  statusCode?: number
}

export default function APIDiagnostics() {
  const { showNotification } = useNotifications()
  const [testResults, setTestResults] = useState<TestResult[]>([])
  const [isRunning, setIsRunning] = useState(false)
  const [selectedTest, setSelectedTest] = useState<APITest | null>(null)
  const [realCacheKeys, setRealCacheKeys] = useState<string[]>([])

  // Get real cache keys for testing
  const getRealCacheKeys = async () => {
    try {
      const response = await api.get('/api/cache/content', { page: 1, limit: 5 })
      const data = response.data?.data || response.data
      if (data?.content && Array.isArray(data.content) && data.content.length > 0) {
        return data.content.map((item: any) => item.cache_key).slice(0, 2)
      }
    } catch (error) {
      console.warn('Failed to get real cache keys:', error)
    }
    return []
  }

  // Load real cache keys on component mount
  React.useEffect(() => {
    getRealCacheKeys().then(setRealCacheKeys)
  }, [])

  const apiTests: APITest[] = [
    {
      name: 'Cache Stats',
      endpoint: '/api/cache/stats',
      method: 'GET',
      description: 'Get database statistics and cache metrics'
    },
    {
      name: 'Cache Content - Basic',
      endpoint: '/api/cache/content',
      method: 'GET',
      params: { page: 1, limit: 10 },
      description: 'Get basic cached content list'
    },
    {
      name: 'Cache Content - With Search',
      endpoint: '/api/cache/content',
      method: 'GET',
      params: { page: 1, limit: 10, search: 'test' },
      description: 'Get cached content with search filter'
    },
    {
      name: 'Cache Content - Movie Filter',
      endpoint: '/api/cache/content',
      method: 'GET',
      params: { page: 1, limit: 10, type: 'movie' },
      description: 'Get cached content filtered by movie type'
    },
    {
      name: 'Cache Content - Series Filter',
      endpoint: '/api/cache/content',
      method: 'GET',
      params: { page: 1, limit: 10, type: 'series' },
      description: 'Get cached content filtered by series type'
    },
    {
      name: 'Cache Content - Large Page',
      endpoint: '/api/cache/content',
      method: 'GET',
      params: { page: 1, limit: 50 },
      description: 'Test pagination with larger page size'
    },
    {
      name: 'Cache Content - Page 2',
      endpoint: '/api/cache/content',
      method: 'GET',
      params: { page: 2, limit: 10 },
      description: 'Test pagination to second page'
    },
    {
      name: 'Cache Content Detail - Sample (BROKEN)',
      endpoint: realCacheKeys.length > 0 ? `/api/cache/content/${encodeURIComponent(realCacheKeys[0])}` : '/api/cache/content/movie:tt1234567',
      method: 'GET',
      description: 'Get detailed information for a specific cache item (KNOWN TO FAIL)'
    },
    {
      name: 'Cache Item Torrents - Sample (WORKING)',
      endpoint: realCacheKeys.length > 0 ? `/api/cache/item/${encodeURIComponent(realCacheKeys[0])}/torrents` : '/api/cache/item/movie:tt1234567/torrents',
      method: 'GET',
      description: 'Get torrent details for a specific cache item (USE THIS FOR DETAILS)'
    },
    {
      name: 'Cache Refresh',
      endpoint: '/cache-refresh',
      method: 'POST',
      body: { type: 'test' },
      description: 'Test cache refresh endpoint'
    },
    {
      name: 'Cache Prune',
      endpoint: '/cache/prune-apply',
      method: 'POST',
      description: 'Test database prune endpoint'
    },
    {
      name: 'Events SSE',
      endpoint: '/api/events',
      method: 'GET',
      description: 'Test Server-Sent Events connection'
    }
  ]

  const runSingleTest = async (test: APITest): Promise<TestResult> => {
    const startTime = Date.now()
    
    try {
      let response
      
      switch (test.method) {
        case 'GET':
          response = await api.get(test.endpoint, test.params)
          break
        case 'POST':
          response = await api.post(test.endpoint, test.body)
          break
        case 'DELETE':
          response = await api.delete(test.endpoint)
          break
        default:
          throw new Error(`Unsupported method: ${test.method}`)
      }
      
      const duration = Date.now() - startTime
      
      return {
        test,
        status: 'passed',
        response: response.data,
        duration,
        statusCode: 200
      }
    } catch (error: any) {
      const duration = Date.now() - startTime
      
      return {
        test,
        status: 'failed',
        error: error.message || 'Unknown error',
        duration,
        statusCode: error.response?.status || 0,
        response: error.response?.data
      }
    }
  }

  const runAllTests = async () => {
    setIsRunning(true)
    setTestResults([])
    
    for (const test of apiTests) {
      // Update test status to running
      setTestResults(prev => [...prev, {
        test,
        status: 'running'
      }])
      
      const result = await runSingleTest(test)
      
      setTestResults(prev => 
        prev.map(r => r.test.name === test.name ? result : r)
      )
    }
    
    setIsRunning(false)
    
    const passed = testResults.filter(r => r.status === 'passed').length
    const failed = testResults.filter(r => r.status === 'failed').length
    
    showNotification(
      'info',
      `API tests completed: ${passed} passed, ${failed} failed`
    )
  }

  const runTest = async (test: APITest) => {
    setSelectedTest(test)
    
    // Update or add test result
    setTestResults(prev => {
      const existing = prev.find(r => r.test.name === test.name)
      if (existing) {
        return prev.map(r => r.test.name === test.name ? { ...r, status: 'running' } : r)
      } else {
        return [...prev, { test, status: 'running' }]
      }
    })
    
    const result = await runSingleTest(test)
    
    setTestResults(prev => 
      prev.map(r => r.test.name === test.name ? result : r)
    )
  }

  const getStatusIcon = (status: string) => {
    switch (status) {
      case 'passed': return '✅'
      case 'failed': return '❌'
      case 'running': return '⏳'
      default: return '⏸️'
    }
  }

  const getStatusColor = (status: string) => {
    switch (status) {
      case 'passed': return 'text-green-600'
      case 'failed': return 'text-red-600'
      case 'running': return 'text-blue-600'
      default: return 'text-gray-600'
    }
  }

  const formatResponse = (response: any) => {
    if (!response) return 'No response data'
    
    try {
      return JSON.stringify(response, null, 2)
    } catch {
      return String(response)
    }
  }

  return (
    <div className="api-diagnostics">
      <div className="diagnostics-header">
        <h2>API Diagnostics</h2>
        <p>Test all database API endpoints and validate responses</p>
        
        <div className="diagnostics-controls">
          <button
            className="btn btn-primary"
            onClick={runAllTests}
            disabled={isRunning}
          >
            {isRunning ? 'Running Tests...' : 'Run All API Tests'}
          </button>
        </div>
      </div>

      <div className="api-tests">
        {apiTests.map((test, index) => {
          const result = testResults.find(r => r.test.name === test.name)
          
          return (
            <div key={index} className="api-test">
              <div className="test-header">
                <div className="test-info">
                  <h4>{test.name}</h4>
                  <p className="test-description">{test.description}</p>
                  <div className="test-details">
                    <span className="test-method">{test.method}</span>
                    <span className="test-endpoint">{test.endpoint}</span>
                    {test.params && (
                      <span className="test-params">
                        Params: {JSON.stringify(test.params)}
                      </span>
                    )}
                  </div>
                </div>
                
                <div className="test-actions">
                  <button
                    className="btn btn-sm btn-outline"
                    onClick={() => runTest(test)}
                    disabled={result?.status === 'running'}
                  >
                    {result?.status === 'running' ? 'Running...' : 'Test'}
                  </button>
                  
                  {result && (
                    <span className={`test-status ${getStatusColor(result.status)}`}>
                      {getStatusIcon(result.status)}
                    </span>
                  )}
                </div>
              </div>
              
              {result && (
                <div className="test-result">
                  <div className="result-summary">
                    <span className={`status ${getStatusColor(result.status)}`}>
                      {result.status.toUpperCase()}
                    </span>
                    {result.duration && (
                      <span className="duration">{result.duration}ms</span>
                    )}
                    {result.statusCode && (
                      <span className="status-code">HTTP {result.statusCode}</span>
                    )}
                  </div>
                  
                  {result.error && (
                    <div className="error-details">
                      <strong>Error:</strong> {result.error}
                    </div>
                  )}
                  
                  {result.response && (
                    <div className="response-details">
                      <details>
                        <summary>Response Data</summary>
                        <pre className="response-json">
                          {formatResponse(result.response)}
                        </pre>
                      </details>
                    </div>
                  )}
                </div>
              )}
            </div>
          )
        })}
      </div>

      {testResults.length > 0 && (
        <div className="test-summary">
          <h3>Test Summary</h3>
          <div className="summary-stats">
            <div className="stat">
              <span className="stat-label">Total Tests:</span>
              <span className="stat-value">{testResults.length}</span>
            </div>
            <div className="stat">
              <span className="stat-label">Passed:</span>
              <span className="stat-value text-green-600">
                {testResults.filter(r => r.status === 'passed').length}
              </span>
            </div>
            <div className="stat">
              <span className="stat-label">Failed:</span>
              <span className="stat-value text-red-600">
                {testResults.filter(r => r.status === 'failed').length}
              </span>
            </div>
            <div className="stat">
              <span className="stat-label">Success Rate:</span>
              <span className="stat-value">
                {Math.round((testResults.filter(r => r.status === 'passed').length / testResults.length) * 100)}%
              </span>
            </div>
          </div>
        </div>
      )}
    </div>
  )
}
