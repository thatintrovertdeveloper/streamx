import React, { useEffect } from 'react'
import { useQuery } from '@tanstack/react-query'
import { BarChart, Bar, PieChart, Pie, Cell, XAxis, YAxis, CartesianGrid, Tooltip, Legend, ResponsiveContainer, LineChart, Line } from 'recharts'
import api from '../services/api'
import './StatsTab.css'

interface IndexerCount {
  indexer_name: string
  count: number
  percentage: number
}

interface QualityCount {
  quality: string
  count: number
  percentage: number
}

interface YearCount {
  year: number
  count: number
  percentage: number
  movies?: number
  series?: number
}

interface DailyGrowth {
  month: string
  count: number
}

interface QualitySeeders {
  quality: string
  avg_seeders: number
  max_seeders: number
  total_torrents: number
}

interface ContentTypeStats {
  movies: number
  series: number
}

interface DatabaseAnalytics {
  indexer_distribution: IndexerCount[]
  quality_distribution: QualityCount[]
  resolution_distribution: QualityCount[]
  content_type_stats: ContentTypeStats
  year_distribution: YearCount[]
  monthly_growth: DailyGrowth[]
  quality_seeders: QualitySeeders[]
}

const COLORS = ['#3b82f6', '#10b981', '#f59e0b', '#ef4444', '#8b5cf6', '#06b6d4', '#ec4899', '#84cc16']

function useDatabaseAnalytics(timeframe: 'day' | 'month' | 'year' = 'day', forceRefresh: boolean = false) {
  return useQuery({
    queryKey: ['database-analytics', timeframe, forceRefresh],
    queryFn: async () => {
      const forceParam = forceRefresh ? '&force=true' : ''
      const res = await api.get<{ data?: DatabaseAnalytics }>(`/api/stats/analytics?timeframe=${timeframe}${forceParam}`)
      let payload: any = res.data
      if (payload && typeof payload === 'object' && payload.data) {
        payload = payload.data
      }
      return payload as DatabaseAnalytics
    },
    staleTime: Infinity, // Cache forever - only refresh manually
    gcTime: 5 * 60 * 1000,
    refetchInterval: false, // No auto-refresh - manual refresh only
  })
}

interface StatsTabProps {
  hideHeader?: boolean
}

export default function StatsTab({ hideHeader = false }: StatsTabProps = {}) {
  const [timeframe, setTimeframe] = React.useState<'day' | 'month' | 'year'>('day')
  const [forceRefresh, setForceRefresh] = React.useState(false)
  const analyticsQuery = useDatabaseAnalytics(timeframe, forceRefresh)
  const [activeIndexContentType, setActiveIndexContentType] = React.useState<number | undefined>(undefined)
  const [activeIndexIndexers, setActiveIndexIndexers] = React.useState<number | undefined>(undefined)
  const [activeIndexQuality, setActiveIndexQuality] = React.useState<number | undefined>(undefined)
  const [activeIndexResolution, setActiveIndexResolution] = React.useState<number | undefined>(undefined)

  useEffect(() => {
    setForceRefresh(false) // Reset force refresh when timeframe changes
  }, [timeframe])

  const handleRefresh = () => {
    setForceRefresh(true)
    analyticsQuery.refetch()
  }

  const indexerData = analyticsQuery.data?.indexer_distribution?.slice(0, 10) || []
  const qualityData = [...(analyticsQuery.data?.quality_distribution || [])]
    .sort((a, b) => b.count - a.count)
    .slice(0, 10)
  const resolutionData = [...(analyticsQuery.data?.resolution_distribution || [])]
    .sort((a, b) => b.count - a.count)
    .slice(0, 10)
  const yearData = [...(analyticsQuery.data?.year_distribution || [])].sort((a, b) => a.year - b.year)
  const contentTypeData = analyticsQuery.data?.content_type_stats
  const dailyGrowth = analyticsQuery.data?.monthly_growth || []
  const qualitySeeders = analyticsQuery.data?.quality_seeders || []

  const contentTypeChartData = contentTypeData ? [
    { name: 'Movies', value: contentTypeData.movies },
    { name: 'Series', value: contentTypeData.series },
  ] : []

  return (
    <div className="stats-tab-container">
      {!hideHeader && (
        <div className="tab-header">
          <h2>Database Analytics</h2>
        </div>
      )}

      {analyticsQuery.isLoading && (
        <div className="stats-loading">Loading analytics...</div>
      )}

      {analyticsQuery.isError && (
        <div className="stats-error">
          Failed to load analytics. Please try again.
        </div>
      )}

      {analyticsQuery.data && (
        <>
          {/* Main Overview - Pie Charts */}
          <section className="stats-section">
            <div className="section-header-with-actions">
              <h3>Overview</h3>
              <div className="section-header-actions">
                <button
                  onClick={handleRefresh}
                  disabled={analyticsQuery.isFetching}
                  className="btn btn-secondary"
                  style={{ fontSize: '12px', padding: '6px 12px' }}
                >
                  {analyticsQuery.isFetching ? 'Refreshing...' : 'Refresh'}
                </button>
                {analyticsQuery.dataUpdatedAt && (
                  <span className="stats-last-updated">
                    Last updated: {new Date(analyticsQuery.dataUpdatedAt).toLocaleTimeString()}
                  </span>
                )}
              </div>
            </div>
            <div className="charts-row">
              {/* Content Type Distribution */}
              {contentTypeChartData.length > 0 && (
                <div className="chart-container">
                  <h4 className="chart-title">Content Type</h4>
                  <ResponsiveContainer width="100%" height={contentTypeChartData.length > 4 ? 250 : 300}>
                    <PieChart>
                      <Pie
                        data={contentTypeChartData}
                        cx="50%"
                        cy="50%"
                        outerRadius={contentTypeChartData.length > 4 ? 80 : 100}
                        fill="#8884d8"
                        dataKey="value"
                        activeIndex={activeIndexContentType}
                        onMouseEnter={(_: any, index: number) => setActiveIndexContentType(index)}
                        onMouseLeave={() => setActiveIndexContentType(undefined)}
                      >
                        {contentTypeChartData.map((_entry, index) => (
                          <Cell key={`cell-${index}`} fill={COLORS[index % COLORS.length]} />
                        ))}
                      </Pie>
                      <Tooltip 
                        contentStyle={{ 
                          backgroundColor: '#ffffff', 
                          border: '1px solid #3b82f6',
                          borderRadius: '6px',
                          color: '#111827',
                          boxShadow: '0 4px 6px rgba(0, 0, 0, 0.3)'
                        }}
                        labelStyle={{ color: '#111827', fontWeight: 600 }}
                        formatter={(value: any, name: string) => [`${value} (${((value / contentTypeChartData.reduce((sum, d) => sum + d.value, 0)) * 100).toFixed(1)}%)`, name]}
                      />
                      {contentTypeChartData.length <= 4 && (
                        <Legend 
                          verticalAlign="bottom" 
                          height={36}
                          formatter={(value: any, entry: any) => {
                            const total = contentTypeChartData.reduce((sum, d) => sum + d.value, 0)
                            const percent = ((entry.payload.value / total) * 100).toFixed(1)
                            return `${value}: ${percent}%`
                          }}
                          onMouseEnter={(_: any, index: number) => setActiveIndexContentType(index)}
                          onMouseLeave={() => setActiveIndexContentType(undefined)}
                        />
                      )}
                    </PieChart>
                  </ResponsiveContainer>
                  {contentTypeChartData.length > 4 && (
                    <div className="pie-legend-container">
                      {contentTypeChartData.map((entry, index) => {
                        const total = contentTypeChartData.reduce((sum, d) => sum + d.value, 0)
                        const percent = ((entry.value / total) * 100).toFixed(1)
                        return (
                          <div 
                            key={index}
                            className="pie-legend-item"
                            onMouseEnter={() => setActiveIndexContentType(index)}
                            onMouseLeave={() => setActiveIndexContentType(undefined)}
                            style={{ 
                              opacity: activeIndexContentType === index ? 0.7 : 1,
                              cursor: 'pointer'
                            }}
                          >
                            <span 
                              className="pie-legend-color" 
                              style={{ backgroundColor: COLORS[index % COLORS.length] }}
                            />
                            <span className="pie-legend-text">
                              {entry.name}: {percent}%
                            </span>
                          </div>
                        )
                      })}
                    </div>
                  )}
                  <div className="stats-summary">
                    <div className="summary-item">
                      <span className="summary-label">Movies:</span>
                      <span className="summary-value">{contentTypeData?.movies.toLocaleString() || 0}</span>
                    </div>
                    <div className="summary-item">
                      <span className="summary-label">Series:</span>
                      <span className="summary-value">{contentTypeData?.series.toLocaleString() || 0}</span>
                    </div>
                  </div>
                </div>
              )}

              {/* Top Indexers Pie Chart */}
              {indexerData.length > 0 && (
                <div className="chart-container">
                  <h4 className="chart-title">Top Indexers</h4>
                  <ResponsiveContainer width="100%" height={indexerData.length > 4 ? 250 : 300}>
                    <PieChart>
                      <Pie
                        data={indexerData}
                        cx="50%"
                        cy="50%"
                        outerRadius={indexerData.length > 4 ? 80 : 100}
                        fill="#8884d8"
                        dataKey="count"
                        activeIndex={activeIndexIndexers}
                        onMouseEnter={(_: any, index: number) => setActiveIndexIndexers(index)}
                        onMouseLeave={() => setActiveIndexIndexers(undefined)}
                      >
                        {indexerData.map((_entry, index) => (
                          <Cell key={`cell-${index}`} fill={COLORS[index % COLORS.length]} />
                        ))}
                      </Pie>
                      <Tooltip 
                        contentStyle={{ 
                          backgroundColor: '#ffffff', 
                          border: '1px solid #3b82f6',
                          borderRadius: '6px',
                          color: '#111827',
                          boxShadow: '0 4px 6px rgba(0, 0, 0, 0.3)'
                        }}
                        labelStyle={{ color: '#111827', fontWeight: 600 }}
                        formatter={(value: any, _name: string, props: any) => [
                          `${value} (${props.payload.percentage.toFixed(1)}%)`,
                          props.payload.indexer_name
                        ]}
                      />
                      {indexerData.length <= 4 && (
                        <Legend 
                          verticalAlign="bottom" 
                          height={36}
                          formatter={(value: any, entry: any) => {
                            if (entry && entry.payload) {
                              return `${entry.payload.indexer_name}: ${entry.payload.percentage.toFixed(1)}%`
                            }
                            return value
                          }}
                          onMouseEnter={(_: any, index: number) => setActiveIndexIndexers(index)}
                          onMouseLeave={() => setActiveIndexIndexers(undefined)}
                        />
                      )}
                    </PieChart>
                  </ResponsiveContainer>
                  {indexerData.length > 4 && (
                    <div className="pie-legend-container">
                      {indexerData.map((entry, index) => (
                        <div 
                          key={index}
                          className="pie-legend-item"
                          onMouseEnter={() => setActiveIndexIndexers(index)}
                          onMouseLeave={() => setActiveIndexIndexers(undefined)}
                          style={{ 
                            opacity: activeIndexIndexers === index ? 0.7 : 1,
                            cursor: 'pointer'
                          }}
                        >
                          <span 
                            className="pie-legend-color" 
                            style={{ backgroundColor: COLORS[index % COLORS.length] }}
                          />
                          <span className="pie-legend-text">
                            {entry.indexer_name}: {entry.percentage.toFixed(1)}%
                          </span>
                        </div>
                      ))}
                    </div>
                  )}
                </div>
              )}

              {/* Quality Distribution Pie Chart */}
              {qualityData.length > 0 && (
                <div className="chart-container">
                  <h4 className="chart-title">Quality (Source Type)</h4>
                  <ResponsiveContainer width="100%" height={qualityData.length > 4 ? 250 : 300}>
                    <PieChart>
                      <Pie
                        data={qualityData}
                        cx="50%"
                        cy="50%"
                        outerRadius={qualityData.length > 4 ? 80 : 100}
                        fill="#8884d8"
                        dataKey="count"
                        activeIndex={activeIndexQuality}
                        onMouseEnter={(_: any, index: number) => setActiveIndexQuality(index)}
                        onMouseLeave={() => setActiveIndexQuality(undefined)}
                      >
                        {qualityData.map((_entry, index) => (
                          <Cell key={`cell-${index}`} fill={COLORS[index % COLORS.length]} />
                        ))}
                      </Pie>
                      <Tooltip 
                        contentStyle={{ 
                          backgroundColor: '#ffffff', 
                          border: '1px solid #3b82f6',
                          borderRadius: '6px',
                          color: '#111827',
                          boxShadow: '0 4px 6px rgba(0, 0, 0, 0.3)'
                        }}
                        labelStyle={{ color: '#111827', fontWeight: 600 }}
                        formatter={(value: any, _name: string, props: any) => [
                          `${value} (${props.payload.percentage.toFixed(1)}%)`,
                          props.payload.quality
                        ]}
                      />
                      {qualityData.length <= 4 && (
                        <Legend 
                          verticalAlign="bottom" 
                          height={36}
                          formatter={(_value: any, entry: any) => `${entry.payload.quality}: ${entry.payload.percentage.toFixed(1)}%`}
                          onMouseEnter={(_: any, index: number) => setActiveIndexQuality(index)}
                          onMouseLeave={() => setActiveIndexQuality(undefined)}
                        />
                      )}
                    </PieChart>
                  </ResponsiveContainer>
                  {qualityData.length > 4 && (
                    <div className="pie-legend-container">
                      {qualityData.map((entry, index) => (
                        <div 
                          key={index}
                          className="pie-legend-item"
                          onMouseEnter={() => setActiveIndexQuality(index)}
                          onMouseLeave={() => setActiveIndexQuality(undefined)}
                          style={{ 
                            opacity: activeIndexQuality === index ? 0.7 : 1,
                            cursor: 'pointer'
                          }}
                        >
                          <span 
                            className="pie-legend-color" 
                            style={{ backgroundColor: COLORS[index % COLORS.length] }}
                          />
                          <span className="pie-legend-text">
                            {entry.quality}: {entry.percentage.toFixed(1)}%
                          </span>
                        </div>
                      ))}
                    </div>
                  )}
                </div>
              )}

              {/* Resolution Distribution Pie Chart */}
              {resolutionData.length > 0 && (
                <div className="chart-container">
                  <h4 className="chart-title">Resolution</h4>
                  <ResponsiveContainer width="100%" height={resolutionData.length > 4 ? 250 : 300}>
                    <PieChart>
                      <Pie
                        data={resolutionData}
                        cx="50%"
                        cy="50%"
                        outerRadius={resolutionData.length > 4 ? 80 : 100}
                        fill="#8884d8"
                        dataKey="count"
                        activeIndex={activeIndexResolution}
                        onMouseEnter={(_: any, index: number) => setActiveIndexResolution(index)}
                        onMouseLeave={() => setActiveIndexResolution(undefined)}
                      >
                        {resolutionData.map((_entry, index) => (
                          <Cell key={`cell-${index}`} fill={COLORS[index % COLORS.length]} />
                        ))}
                      </Pie>
                      <Tooltip 
                        contentStyle={{ 
                          backgroundColor: '#ffffff', 
                          border: '1px solid #3b82f6',
                          borderRadius: '6px',
                          color: '#111827',
                          boxShadow: '0 4px 6px rgba(0, 0, 0, 0.3)'
                        }}
                        labelStyle={{ color: '#111827', fontWeight: 600 }}
                        formatter={(value: any, _name: string, props: any) => [
                          `${value} (${props.payload.percentage.toFixed(1)}%)`,
                          props.payload.quality
                        ]}
                      />
                    </PieChart>
                  </ResponsiveContainer>
                  <div className="pie-legend-container">
                    {resolutionData.map((entry, index) => (
                      <div 
                        key={index}
                        className="pie-legend-item"
                        onMouseEnter={() => setActiveIndexResolution(index)}
                        onMouseLeave={() => setActiveIndexResolution(undefined)}
                        style={{ 
                          opacity: activeIndexResolution === index ? 0.7 : 1,
                          cursor: 'pointer'
                        }}
                      >
                        <span 
                          className="pie-legend-color" 
                          style={{ backgroundColor: COLORS[index % COLORS.length] }}
                        />
                        <span className="pie-legend-text">
                          {entry.quality}: {entry.percentage.toFixed(1)}%
                        </span>
                      </div>
                    ))}
                  </div>
                </div>
              )}
            </div>
          </section>

          {/* Indexer Distribution - Detailed */}
          {indexerData.length > 0 && (
            <section className="stats-section">
              <h3>Indexer Details</h3>
              <div className="chart-container">
                <ResponsiveContainer width="100%" height={400}>
                  <BarChart data={indexerData}>
                    <CartesianGrid strokeDasharray="3 3" stroke="#374151" />
                    <XAxis 
                      dataKey="indexer_name" 
                      angle={-45}
                      textAnchor="end"
                      height={100}
                      stroke="#9ca3af"
                      tick={{ fill: '#9ca3af', fontSize: 12 }}
                    />
                    <YAxis stroke="#9ca3af" tick={{ fill: '#9ca3af' }} />
                    <Tooltip 
                      contentStyle={{ 
                        backgroundColor: '#0f172a', 
                        border: '1px solid #3b82f6',
                        borderRadius: '6px',
                        color: '#e2e8f0',
                        boxShadow: '0 4px 6px rgba(0, 0, 0, 0.3)'
                      }}
                      labelStyle={{ color: '#e2e8f0', fontWeight: 600 }}
                    />
                    <Legend />
                    <Bar dataKey="count" fill="#3b82f6" name="Torrent Count" />
                  </BarChart>
                </ResponsiveContainer>
              </div>
            </section>
          )}

          {/* Quality Distribution - Detailed */}
          {qualityData.length > 0 && (
            <section className="stats-section">
              <h3>Quality (Source Type) Details</h3>
              <p className="section-note">Source types: BluRay, WEB-DL, HDTV, DVDRip, etc.</p>
              <div className="chart-container">
                <ResponsiveContainer width="100%" height={400}>
                  <BarChart data={qualityData}>
                    <CartesianGrid strokeDasharray="3 3" stroke="#374151" />
                    <XAxis 
                      dataKey="quality" 
                      stroke="#9ca3af"
                      tick={{ fill: '#9ca3af' }}
                    />
                    <YAxis stroke="#9ca3af" tick={{ fill: '#9ca3af' }} />
                    <Tooltip 
                      contentStyle={{ 
                        backgroundColor: '#0f172a', 
                        border: '1px solid #3b82f6',
                        borderRadius: '6px',
                        color: '#e2e8f0',
                        boxShadow: '0 4px 6px rgba(0, 0, 0, 0.3)'
                      }}
                      labelStyle={{ color: '#e2e8f0', fontWeight: 600 }}
                    />
                    <Legend />
                    <Bar dataKey="count" fill="#10b981" name="Count" />
                  </BarChart>
                </ResponsiveContainer>
              </div>
            </section>
          )}

          {/* Resolution Distribution - Detailed */}
          {resolutionData.length > 0 && (
            <section className="stats-section">
              <h3>Resolution Details</h3>
              <p className="section-note">Video resolutions: 720p, 1080p, 4K, etc.</p>
              <div className="chart-container">
                <ResponsiveContainer width="100%" height={400}>
                  <BarChart data={resolutionData}>
                    <CartesianGrid strokeDasharray="3 3" stroke="#374151" />
                    <XAxis 
                      dataKey="quality" 
                      stroke="#9ca3af"
                      tick={{ fill: '#9ca3af' }}
                    />
                    <YAxis stroke="#9ca3af" tick={{ fill: '#9ca3af' }} />
                    <Tooltip 
                      contentStyle={{ 
                        backgroundColor: '#0f172a', 
                        border: '1px solid #3b82f6',
                        borderRadius: '6px',
                        color: '#e2e8f0',
                        boxShadow: '0 4px 6px rgba(0, 0, 0, 0.3)'
                      }}
                      labelStyle={{ color: '#e2e8f0', fontWeight: 600 }}
                    />
                    <Legend />
                    <Bar dataKey="count" fill="#06b6d4" name="Count" />
                  </BarChart>
                </ResponsiveContainer>
              </div>
            </section>
          )}

          {/* Growth Over Time */}
          {dailyGrowth.length > 0 && (
            <section className="stats-section">
              <div style={{ display: 'flex', justifyContent: 'space-between', alignItems: 'center', marginBottom: '16px' }}>
                <h3>Content Added Over Time</h3>
                <div style={{ display: 'flex', gap: '8px' }}>
                  <button
                    onClick={() => setTimeframe('day')}
                    className={`btn ${timeframe === 'day' ? 'btn-primary' : 'btn-secondary'}`}
                    style={{ padding: '6px 12px', fontSize: '12px' }}
                  >
                    Day
                  </button>
                  <button
                    onClick={() => setTimeframe('month')}
                    className={`btn ${timeframe === 'month' ? 'btn-primary' : 'btn-secondary'}`}
                    style={{ padding: '6px 12px', fontSize: '12px' }}
                  >
                    Month
                  </button>
                  <button
                    onClick={() => setTimeframe('year')}
                    className={`btn ${timeframe === 'year' ? 'btn-primary' : 'btn-secondary'}`}
                    style={{ padding: '6px 12px', fontSize: '12px' }}
                  >
                    Year
                  </button>
                </div>
              </div>
              <div className="chart-container">
                <ResponsiveContainer width="100%" height={400}>
                  <LineChart data={dailyGrowth}>
                    <CartesianGrid strokeDasharray="3 3" stroke="#374151" />
                    <XAxis 
                      dataKey="month" 
                      stroke="#9ca3af"
                      tick={{ fill: '#9ca3af', fontSize: timeframe === 'day' ? 11 : 12 }}
                      angle={timeframe === 'day' ? -45 : 0}
                      textAnchor={timeframe === 'day' ? 'end' : 'middle'}
                      height={timeframe === 'day' ? 80 : 40}
                    />
                    <YAxis stroke="#9ca3af" tick={{ fill: '#9ca3af' }} />
                    <Tooltip 
                      contentStyle={{ 
                        backgroundColor: '#0f172a', 
                        border: '1px solid #3b82f6',
                        borderRadius: '6px',
                        color: '#e2e8f0',
                        boxShadow: '0 4px 6px rgba(0, 0, 0, 0.3)'
                      }}
                      labelStyle={{ color: '#e2e8f0', fontWeight: 600 }}
                      formatter={(value: any) => [`${value} items`, '']}
                      labelFormatter={(label: string) => `${timeframe === 'day' ? 'Date' : timeframe === 'month' ? 'Month' : 'Year'}: ${label}`}
                    />
                    <Legend />
                    <Line type="monotone" dataKey="count" stroke="#3b82f6" strokeWidth={2} name="Items Added" />
                  </LineChart>
                </ResponsiveContainer>
              </div>
            </section>
          )}

          {/* Quality vs Seeders */}
          {qualitySeeders.length > 0 && (
            <section className="stats-section">
              <h3>Torrent Health by Quality</h3>
              <p className="section-note">
                Average seeders: Average of the maximum seeders across all cached entries for each quality. 
                Higher seeders = better availability and faster downloads.
              </p>
              <div className="chart-container">
                <ResponsiveContainer width="100%" height={400}>
                  <BarChart data={qualitySeeders}>
                    <CartesianGrid strokeDasharray="3 3" stroke="#374151" />
                    <XAxis 
                      dataKey="quality" 
                      stroke="#9ca3af"
                      tick={{ fill: '#9ca3af' }}
                    />
                    <YAxis stroke="#9ca3af" tick={{ fill: '#9ca3af' }} />
                    <Tooltip 
                      contentStyle={{ 
                        backgroundColor: '#1f2937', 
                        border: '1px solid #374151',
                        borderRadius: '6px',
                        color: '#e2e8f0'
                      }}
                      formatter={(value: any) => `${Number(value).toFixed(1)} seeders`}
                    />
                    <Legend />
                    <Bar dataKey="avg_seeders" fill="#8b5cf6" name="Avg Seeders" />
                  </BarChart>
                </ResponsiveContainer>
              </div>
            </section>
          )}

          {/* Year Distribution */}
          {yearData.length > 0 && (
            <section className="stats-section">
              <h3>Content by Year (Top 20)</h3>
              <p className="section-note">Note: For series, year represents the start year (first aired).</p>
              <div className="chart-container">
                <ResponsiveContainer width="100%" height={400}>
                  <BarChart data={yearData}>
                    <CartesianGrid strokeDasharray="3 3" stroke="#374151" />
                    <XAxis 
                      dataKey="year" 
                      stroke="#9ca3af"
                      tick={{ fill: '#9ca3af' }}
                    />
                    <YAxis stroke="#9ca3af" tick={{ fill: '#9ca3af' }} />
                    <Tooltip 
                      contentStyle={{ 
                        backgroundColor: '#0f172a', 
                        border: '1px solid #3b82f6',
                        borderRadius: '6px',
                        color: '#e2e8f0',
                        boxShadow: '0 4px 6px rgba(0, 0, 0, 0.3)'
                      }}
                      labelStyle={{ color: '#e2e8f0', fontWeight: 600 }}
                    />
                    <Legend />
                    <Bar dataKey="count" fill="#f59e0b" name="Total" />
                    {yearData.some(d => d.movies !== undefined && d.movies > 0) && (
                      <Bar dataKey="movies" fill="#3b82f6" name="Movies" />
                    )}
                    {yearData.some(d => d.series !== undefined && d.series > 0) && (
                      <Bar dataKey="series" fill="#10b981" name="Series" />
                    )}
                  </BarChart>
                </ResponsiveContainer>
              </div>
            </section>
          )}
        </>
      )}
    </div>
  )
}
