import React, { useState } from 'react'
import api from '../services/api'
import { useNotifications } from './NotificationProvider'

export default function PerformanceOptimizer() {
  const { showNotification } = useNotifications()
  const [isOptimizing, setIsOptimizing] = useState(false)
  const [optimizationResults, setOptimizationResults] = useState<any[]>([])

  const optimizations = [
    {
      name: 'Database Indexing',
      description: 'Add indexes on frequently queried columns',
      impact: 'High',
      effort: 'Medium',
      estimatedImprovement: '50-70% faster queries'
    },
    {
      name: 'Query Optimization',
      description: 'Optimize slow database queries',
      impact: 'High',
      effort: 'High',
      estimatedImprovement: '30-50% faster queries'
    },
    {
      name: 'Pagination Optimization',
      description: 'Implement cursor-based pagination',
      impact: 'Medium',
      effort: 'High',
      estimatedImprovement: '20-30% faster for large datasets'
    },
    {
      name: 'Response Caching',
      description: 'Add Redis caching for frequent requests',
      impact: 'High',
      effort: 'Medium',
      estimatedImprovement: '80-90% faster for cached data'
    },
    {
      name: 'Cache Refresh Optimization',
      description: 'Optimize 850ms cache refresh time',
      impact: 'Medium',
      effort: 'Medium',
      estimatedImprovement: '850ms → &lt;100ms'
    }
  ]

  const runPerformanceTest = async () => {
    setIsOptimizing(true)
    const results = []
    
    // Test current performance
    const endpoints = [
      { name: 'Content List', url: '/api/cache/content', expectedTime: 60 },
      { name: 'Cache Stats', url: '/api/cache/stats', expectedTime: 10 },
      { name: 'Cache Refresh', url: '/cache-refresh', expectedTime: 1000 }
    ]
    
    for (const endpoint of endpoints) {
      const startTime = Date.now()
      try {
        const response = await api.get(endpoint.url)
        const responseTime = Date.now() - startTime
        
        results.push({
          endpoint: endpoint.name,
          currentTime: responseTime,
          expectedTime: endpoint.expectedTime,
          status: responseTime <= endpoint.expectedTime ? 'good' : 'needs_optimization',
          improvement: responseTime > endpoint.expectedTime ? 
            Math.round(((responseTime - endpoint.expectedTime) / responseTime) * 100) : 0
        })
      } catch (error: any) {
        results.push({
          endpoint: endpoint.name,
          currentTime: 0,
          expectedTime: endpoint.expectedTime,
          status: 'error',
          error: error.message
        })
      }
    }
    
    setOptimizationResults(results)
    setIsOptimizing(false)
    
    showNotification('success', 'Performance test completed')
  }

  const getStatusColor = (status: string) => {
    switch (status) {
      case 'good': return 'text-green-600'
      case 'needs_optimization': return 'text-yellow-600'
      case 'error': return 'text-red-600'
      default: return 'text-gray-600'
    }
  }

  const getStatusIcon = (status: string) => {
    switch (status) {
      case 'good': return '✅'
      case 'needs_optimization': return '⚠️'
      case 'error': return '❌'
      default: return '⏸️'
    }
  }

  return (
    <div className="performance-optimizer">
      <div className="optimizer-header">
        <h3>Performance Optimizer</h3>
        <p>Identify and fix performance bottlenecks in the database UI</p>
        
        <button
          className="btn btn-primary"
          onClick={runPerformanceTest}
          disabled={isOptimizing}
        >
          {isOptimizing ? 'Testing Performance...' : 'Run Performance Test'}
        </button>
      </div>

      {optimizationResults.length > 0 && (
        <div className="performance-results">
          <h4>Current Performance Analysis</h4>
          <div className="results-grid">
            {optimizationResults.map((result, index) => (
              <div key={index} className="result-card">
                <div className="result-header">
                  <h5>{result.endpoint}</h5>
                  <span className={`status-badge ${getStatusColor(result.status)}`}>
                    {getStatusIcon(result.status)} {result.status.replace('_', ' ')}
                  </span>
                </div>
                
                <div className="result-details">
                  <div className="detail-item">
                    <strong>Current Time:</strong> {result.currentTime}ms
                  </div>
                  <div className="detail-item">
                    <strong>Expected Time:</strong> {result.expectedTime}ms
                  </div>
                  {result.improvement > 0 && (
                    <div className="detail-item">
                      <strong>Improvement Needed:</strong> {result.improvement}%
                    </div>
                  )}
                  {result.error && (
                    <div className="detail-item error">
                      <strong>Error:</strong> {result.error}
                    </div>
                  )}
                </div>
              </div>
            ))}
          </div>
        </div>
      )}

      <div className="optimization-plan">
        <h4>Optimization Plan</h4>
        <div className="plan-grid">
          {optimizations.map((opt, index) => (
            <div key={index} className="optimization-card">
              <div className="opt-header">
                <h5>{opt.name}</h5>
                <div className="opt-badges">
                  <span className={`impact-badge ${opt.impact.toLowerCase()}`}>
                    {opt.impact} Impact
                  </span>
                  <span className={`effort-badge ${opt.effort.toLowerCase()}`}>
                    {opt.effort} Effort
                  </span>
                </div>
              </div>
              
              <p className="opt-description">{opt.description}</p>
              <p className="opt-improvement">
                <strong>Expected Improvement:</strong> {opt.estimatedImprovement}
              </p>
            </div>
          ))}
        </div>
      </div>

      <div className="implementation-guide">
        <h4>Implementation Guide</h4>
        
        <div className="guide-sections">
          <div className="guide-section">
            <h5>1. Database Indexing (High Impact, Medium Effort)</h5>
            <div className="code-block">
              <pre>{`-- Add indexes for frequently queried columns
CREATE INDEX idx_torrent_cache_scope ON torrent_cache(scope);
CREATE INDEX idx_torrent_cache_content_type ON torrent_cache(content_type);
CREATE INDEX idx_torrent_cache_title ON torrent_cache(title);
CREATE INDEX idx_torrent_cache_created_at ON torrent_cache(created_at);
CREATE INDEX idx_torrent_cache_cache_key ON torrent_cache(cache_key);`}</pre>
            </div>
            <p><strong>Expected Result:</strong> 50-70% faster queries</p>
          </div>
          
          <div className="guide-section">
            <h5>2. Query Optimization (High Impact, High Effort)</h5>
            <div className="code-block">
              <pre>{`-- Optimize the main content query
-- Current: SELECT * FROM torrent_cache WHERE scope = 'global' ORDER BY title, created_at DESC
-- Optimized: Use indexed columns and limit results

-- Add composite index
CREATE INDEX idx_torrent_cache_scope_title_created ON torrent_cache(scope, title, created_at);

-- Use LIMIT and OFFSET more efficiently
-- Consider cursor-based pagination for better performance`}</pre>
            </div>
            <p><strong>Expected Result:</strong> 30-50% faster queries</p>
          </div>
          
          <div className="guide-section">
            <h5>3. Response Caching (High Impact, Medium Effort)</h5>
            <div className="code-block">
              <pre>{`// Add Redis caching for frequently accessed endpoints
// Cache stats for 5 minutes
// Cache content lists for 2 minutes
// Cache individual items for 10 minutes

const cacheKey = \`cache:content:\${page}:\${limit}:\${type}:\${search}\`;
const cached = await redis.get(cacheKey);
if (cached) return JSON.parse(cached);

// ... fetch from database ...
await redis.setex(cacheKey, 120, JSON.stringify(data));`}</pre>
            </div>
            <p><strong>Expected Result:</strong> 80-90% faster for cached data</p>
          </div>
          
          <div className="guide-section">
            <h5>4. Cache Refresh Optimization (Medium Impact, Medium Effort)</h5>
            <div className="code-block">
              <pre>{`// Optimize cache refresh from 850ms to &lt;100ms
// Current: Sequential cache clearing
// Optimized: Parallel cache clearing

async function optimizedCacheRefresh() {
  const clearPromises = [
    clearIndexersCache(),
    clearTagsCache(),
    clearMetadataCache(),
    clearTraktCache()
  ];
  
  await Promise.all(clearPromises);
  // Should reduce from 850ms to &lt;100ms
}`}</pre>
            </div>
              <p><strong>Expected Result:</strong> 850ms → &lt;100ms</p>
          </div>
        </div>
      </div>

      <div className="monitoring">
        <h4>Performance Monitoring</h4>
        <div className="monitoring-tips">
          <ul>
            <li>✅ Monitor response times for all endpoints</li>
            <li>✅ Track database query performance</li>
            <li>✅ Monitor cache hit rates</li>
            <li>✅ Set up alerts for slow queries (&gt;100ms)</li>
            <li>✅ Regular performance testing</li>
          </ul>
        </div>
      </div>
    </div>
  )
}
