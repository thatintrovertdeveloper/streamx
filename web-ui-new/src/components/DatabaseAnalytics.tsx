import { useMemo } from 'react'
import { CombinedRow } from '../types'

interface DatabaseAnalyticsProps {
  rows: CombinedRow[]
  loading: boolean
}

export default function DatabaseAnalytics({ rows, loading }: DatabaseAnalyticsProps) {
  const analytics = useMemo(() => {
    if (loading || rows.length === 0) {
      return {
        totalItems: 0,
        movies: 0,
        series: 0,
        episodes: 0,
        avgTorrentsPerItem: 0,
        oldestYear: null,
        newestYear: null,
        totalTorrents: 0,
        qualityDistribution: {},
        indexerDistribution: {},
        dimensionDistribution: {},
        magnetAvailability: 0,
        avgSeeders: 0
      }
    }

    const movies = rows.filter(row => row.content_type === 'movie').length
    const series = rows.filter(row => row.content_type === 'series').length
    const episodes = rows.filter(row => row.is_episode).length
    const totalTorrents = rows.reduce((sum, row) => sum + (row.torrents || 0), 0)
    
    // Year distribution
    const yearDistribution: Record<number, number> = {}
    rows.forEach(row => {
      if (row.year) {
        yearDistribution[row.year] = (yearDistribution[row.year] || 0) + 1
      }
    })

    // Quality distribution
    const qualityDistribution: Record<string, number> = {}
    rows.forEach(row => {
      const quality = row.best_quality || 'Unknown'
      qualityDistribution[quality] = (qualityDistribution[quality] || 0) + 1
    })

    // Dimension distribution
    const dimensionDistribution: Record<string, number> = {}
    rows.forEach(row => {
      const dimension = row.dimension || 'unknown'
      dimensionDistribution[dimension] = (dimensionDistribution[dimension] || 0) + 1
    })

    // Magnet availability
    const itemsWithMagnets = rows.filter(row => row.has_magnet).length
    const magnetAvailability = rows.length > 0 ? (itemsWithMagnets / rows.length) * 100 : 0

    // Average seeders
    const totalSeeders = rows.reduce((sum, row) => sum + (row.max_seeders || 0), 0)
    const avgSeeders = rows.length > 0 ? totalSeeders / rows.length : 0

    const years = Object.keys(yearDistribution).map(Number).filter(year => year > 1900)
    const avgTorrentsPerItem = totalTorrents / rows.length

    return {
      totalItems: rows.length,
      movies,
      series,
      episodes,
      totalTorrents,
      avgTorrentsPerItem: Math.round(avgTorrentsPerItem * 10) / 10,
      oldestYear: years.length > 0 ? Math.min(...years) : null,
      newestYear: years.length > 0 ? Math.max(...years) : null,
      qualityDistribution,
      dimensionDistribution,
      magnetAvailability: Math.round(magnetAvailability * 10) / 10,
      avgSeeders: Math.round(avgSeeders * 10) / 10
    }
  }, [rows, loading])

  if (loading) {
    return (
      <div className="database-analytics">
        <div className="analytics-header">
          <h3>Database Analytics</h3>
          <p>Analyzing your torrent database...</p>
        </div>
        <div className="loading-state">
          <div className="loading-spinner"></div>
          <p>Loading analytics...</p>
        </div>
      </div>
    )
  }

  return (
    <div className="database-analytics">
      <div className="analytics-header">
        <h3>Database Analytics</h3>
        <p>Insights into your torrent collection</p>
      </div>

      {/* Analytics Grid */}
      <div className="analytics-grid">
        {/* Overview Cards */}
        <div className="analytics-card overview-card">
          <div className="card-header">
            <h4>Collection Overview</h4>
            <span className="card-icon">📊</span>
          </div>
          <div className="card-content">
            <div className="metric-row">
              <span className="metric-label">Total Items</span>
              <span className="metric-value">{analytics.totalItems}</span>
            </div>
            <div className="metric-row">
              <span className="metric-label">Movies</span>
              <span className="metric-value">{analytics.movies}</span>
            </div>
            <div className="metric-row">
              <span className="metric-label">Series</span>
              <span className="metric-value">{analytics.series}</span>
            </div>
            <div className="metric-row">
              <span className="metric-label">Episodes</span>
              <span className="metric-value">{analytics.episodes}</span>
            </div>
            <div className="metric-row">
              <span className="metric-label">Total Torrents</span>
              <span className="metric-value">{analytics.totalTorrents}</span>
            </div>
            <div className="metric-row">
              <span className="metric-label">Avg Seeders</span>
              <span className="metric-value">{analytics.avgSeeders}</span>
            </div>
          </div>
        </div>

        {/* Quality Distribution */}
        <div className="analytics-card quality-card">
          <div className="card-header">
            <h4>Quality Distribution</h4>
            <span className="card-icon">🎯</span>
          </div>
          <div className="card-content">
            <div className="quality-bars">
              {Object.entries(analytics.qualityDistribution)
                .sort(([,a], [,b]) => b - a)
                .slice(0, 6)
                .map(([quality, count]) => {
                  const percentage = analytics.totalItems > 0 ? (count / analytics.totalItems) * 100 : 0
                  return (
                    <div key={quality} className="quality-bar">
                      <span className="quality-label">{quality}</span>
                      <div className="bar-container">
                        <div className="bar-fill" style={{ width: `${percentage}%` }}></div>
                      </div>
                      <span className="quality-percentage">{Math.round(percentage)}%</span>
                    </div>
                  )
                })}
              {Object.keys(analytics.qualityDistribution).length === 0 && (
                <div className="no-data">No quality data available</div>
              )}
            </div>
          </div>
        </div>

        {/* Content Type Distribution */}
        <div className="analytics-card dimension-card">
          <div className="card-header">
            <h4>Content Types</h4>
            <span className="card-icon">📊</span>
          </div>
          <div className="card-content">
            <div className="dimension-stats">
              {Object.entries(analytics.dimensionDistribution)
                .sort(([,a], [,b]) => b - a)
                .map(([dimension, count]) => {
                  const percentage = analytics.totalItems > 0 ? (count / analytics.totalItems) * 100 : 0
                  return (
                    <div key={dimension} className="dimension-stat">
                      <span className="dimension-name">{dimension}</span>
                      <span className="dimension-count">{count}</span>
                      <span className="dimension-percentage">{Math.round(percentage)}%</span>
                    </div>
                  )
                })}
              {Object.keys(analytics.dimensionDistribution).length === 0 && (
                <div className="no-data">No dimension data available</div>
              )}
            </div>
          </div>
        </div>

        {/* Trends */}
        <div className="analytics-card trends-card">
          <div className="card-header">
            <h4>Collection Trends</h4>
            <span className="card-icon">📈</span>
          </div>
          <div className="card-content">
            <div className="trend-stats">
              <div className="trend-stat">
                <span className="trend-label">Magnet Availability</span>
                <span className="trend-value positive">{analytics.magnetAvailability}%</span>
                <span className="trend-description">items have magnets</span>
              </div>
              <div className="trend-stat">
                <span className="trend-label">Avg Torrents/Item</span>
                <span className="trend-value">{analytics.avgTorrentsPerItem}</span>
                <span className="trend-description">per cached item</span>
              </div>
              <div className="trend-stat">
                <span className="trend-label">Avg Seeders</span>
                <span className="trend-value">{analytics.avgSeeders}</span>
                <span className="trend-description">per item</span>
              </div>
            </div>
          </div>
        </div>

        {/* Year Range */}
        <div className="analytics-card year-card">
          <div className="card-header">
            <h4>Year Coverage</h4>
            <span className="card-icon">📅</span>
          </div>
          <div className="card-content">
            <div className="year-coverage">
              {analytics.oldestYear && analytics.newestYear ? (
                <>
                  <div className="year-range-display">
                    <span className="year-oldest">{analytics.oldestYear}</span>
                    <span className="year-separator">to</span>
                    <span className="year-newest">{analytics.newestYear}</span>
                  </div>
                  <div className="year-span">
                    <span className="span-value">{analytics.newestYear - analytics.oldestYear}</span>
                    <span className="span-label">year span</span>
                  </div>
                </>
              ) : (
                <div className="no-data">No year data available</div>
              )}
            </div>
          </div>
        </div>

        {/* Storage Efficiency */}
        <div className="analytics-card storage-card">
          <div className="card-header">
            <h4>Collection Health</h4>
            <span className="card-icon">💾</span>
          </div>
          <div className="card-content">
            <div className="efficiency-stats">
              <div className="efficiency-stat">
                <span className="efficiency-label">Magnet Coverage</span>
                <span className="efficiency-value">{analytics.magnetAvailability}%</span>
              </div>
              <div className="efficiency-stat">
                <span className="efficiency-label">Avg Quality</span>
                <span className="efficiency-value">
                  {Object.keys(analytics.qualityDistribution).length > 0 
                    ? Object.entries(analytics.qualityDistribution).sort(([,a], [,b]) => b - a)[0][0]
                    : 'Unknown'
                  }
                </span>
              </div>
              <div className="efficiency-stat">
                <span className="efficiency-label">Content Diversity</span>
                <span className="efficiency-value">{Object.keys(analytics.dimensionDistribution).length}</span>
              </div>
            </div>
          </div>
        </div>
      </div>
    </div>
  )
}
