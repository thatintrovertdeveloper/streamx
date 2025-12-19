import React from 'react'
import { useQuery } from '@tanstack/react-query'
import { BarChart, Bar, PieChart, Pie, Cell, XAxis, YAxis, CartesianGrid, Tooltip, Legend, ResponsiveContainer, LineChart, Line } from 'recharts'
import api from '../services/api'
import '../pages/StatsTab.css'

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

interface MonthlyGrowth {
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
  monthly_growth: MonthlyGrowth[]
  quality_seeders: QualitySeeders[]
}

const COLORS = ['#3b82f6', '#10b981', '#f59e0b', '#ef4444', '#8b5cf6', '#06b6d4', '#ec4899', '#84cc16']

function useDatabaseAnalytics(forceRefresh: boolean = false) {
  return useQuery({
    queryKey: ['database-analytics', forceRefresh],
    queryFn: async () => {
      const forceParam = forceRefresh ? '?force=true' : ''
      const res = await api.get<{ data?: DatabaseAnalytics }>(`/api/stats/analytics${forceParam}`)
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

export default function StatsSection() {
  const [forceRefresh, setForceRefresh] = React.useState(false)
  const analyticsQuery = useDatabaseAnalytics(forceRefresh)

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
  const yearData = analyticsQuery.data?.year_distribution || []
  const contentTypeData = analyticsQuery.data?.content_type_stats
  const monthlyGrowth = analyticsQuery.data?.monthly_growth || []
  const qualitySeeders = analyticsQuery.data?.quality_seeders || []

  const contentTypeChartData = contentTypeData ? [
    { name: 'Movies', value: contentTypeData.movies },
    { name: 'Series', value: contentTypeData.series },
  ] : []

  return (
    <div className="stats-section-container">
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
          <div className="stats-overview">
            <div className="section-header-with-actions">
              <h4 style={{ margin: 0, color: '#e2e8f0' }}>Overview</h4>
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
            <div className="charts-row" style={{ marginTop: '16px' }}>
              {/* Content Type Distribution */}
              {contentTypeChartData.length > 0 && (
                <div className="chart-container">
                  <h4 className="chart-title">Content Type</h4>
                  <ResponsiveContainer width="100%" height={250}>
                    <PieChart>
                      <Pie
                        data={contentTypeChartData}
                        cx="50%"
                        cy="50%"
                        labelLine={true}
                        label={({ name, percent }) => percent > 0.05 ? `${name}\n${(percent * 100).toFixed(0)}%` : ''}
                        outerRadius={80}
                        fill="#8884d8"
                        dataKey="value"
                      >
                        {contentTypeChartData.map((_entry, index) => (
                          <Cell key={`cell-${index}`} fill={COLORS[index % COLORS.length]} />
                        ))}
                      </Pie>
                      <Tooltip 
                        contentStyle={{ 
                          backgroundColor: '#1f2937', 
                          border: '1px solid #374151',
                          borderRadius: '6px',
                          color: '#e2e8f0'
                        }}
                        formatter={(value: any, name: string) => [`${value} (${((value / contentTypeChartData.reduce((sum, d) => sum + d.value, 0)) * 100).toFixed(1)}%)`, name]}
                      />
                      <Legend 
                        verticalAlign="bottom" 
                        height={36}
                        formatter={(value) => value}
                      />
                    </PieChart>
                  </ResponsiveContainer>
                </div>
              )}

              {/* Top Indexers Pie Chart */}
              {indexerData.length > 0 && (
                <div className="chart-container">
                  <h4 className="chart-title">Top Indexers</h4>
                  <ResponsiveContainer width="100%" height={250}>
                    <PieChart>
                      <Pie
                        data={indexerData}
                        cx="50%"
                        cy="50%"
                        labelLine={true}
                        label={({ indexer_name, percentage }) => percentage > 5 ? `${indexer_name}\n${percentage.toFixed(1)}%` : ''}
                        outerRadius={80}
                        fill="#8884d8"
                        dataKey="count"
                      >
                        {indexerData.map((_entry, index) => (
                          <Cell key={`cell-${index}`} fill={COLORS[index % COLORS.length]} />
                        ))}
                      </Pie>
                      <Tooltip 
                        contentStyle={{ 
                          backgroundColor: '#1f2937', 
                          border: '1px solid #374151',
                          borderRadius: '6px',
                          color: '#e2e8f0'
                        }}
                        formatter={(value: any, _name: string, props: any) => [
                          `${value} (${props.payload.percentage.toFixed(1)}%)`,
                          props.payload.indexer_name
                        ]}
                      />
                      <Legend 
                        verticalAlign="bottom" 
                        height={36}
                        formatter={(_value, entry: any) => `${entry.payload.indexer_name}: ${entry.payload.percentage.toFixed(1)}%`}
                      />
                    </PieChart>
                  </ResponsiveContainer>
                </div>
              )}

              {/* Quality Distribution Pie Chart */}
              {qualityData.length > 0 && (
                <div className="chart-container">
                  <h4 className="chart-title">Quality (Source Type)</h4>
                  <ResponsiveContainer width="100%" height={250}>
                    <PieChart>
                      <Pie
                        data={qualityData}
                        cx="50%"
                        cy="50%"
                        labelLine={true}
                        label={({ quality, percentage }) => percentage > 5 ? `${quality}\n${percentage.toFixed(1)}%` : ''}
                        outerRadius={80}
                        fill="#8884d8"
                        dataKey="count"
                      >
                        {qualityData.map((_entry, index) => (
                          <Cell key={`cell-${index}`} fill={COLORS[index % COLORS.length]} />
                        ))}
                      </Pie>
                      <Tooltip 
                        contentStyle={{ 
                          backgroundColor: '#1f2937', 
                          border: '1px solid #374151',
                          borderRadius: '6px',
                          color: '#e2e8f0'
                        }}
                        formatter={(value: any, _name: string, props: any) => [
                          `${value} (${props.payload.percentage.toFixed(1)}%)`,
                          props.payload.quality
                        ]}
                      />
                      <Legend 
                        verticalAlign="bottom" 
                        height={36}
                        formatter={(_value, entry: any) => `${entry.payload.quality}: ${entry.payload.percentage.toFixed(1)}%`}
                      />
                    </PieChart>
                  </ResponsiveContainer>
                </div>
              )}

              {/* Resolution Distribution Pie Chart */}
              {resolutionData.length > 0 && (
                <div className="chart-container">
                  <h4 className="chart-title">Resolution</h4>
                  <ResponsiveContainer width="100%" height={250}>
                    <PieChart>
                      <Pie
                        data={resolutionData}
                        cx="50%"
                        cy="50%"
                        labelLine={true}
                        label={({ quality, percentage }) => percentage > 5 ? `${quality}\n${percentage.toFixed(1)}%` : ''}
                        outerRadius={80}
                        fill="#8884d8"
                        dataKey="count"
                      >
                        {resolutionData.map((_entry, index) => (
                          <Cell key={`cell-${index}`} fill={COLORS[index % COLORS.length]} />
                        ))}
                      </Pie>
                      <Tooltip 
                        contentStyle={{ 
                          backgroundColor: '#1f2937', 
                          border: '1px solid #374151',
                          borderRadius: '6px',
                          color: '#e2e8f0'
                        }}
                        formatter={(value: any, _name: string, props: any) => [
                          `${value} (${props.payload.percentage.toFixed(1)}%)`,
                          props.payload.quality
                        ]}
                      />
                      <Legend 
                        verticalAlign="bottom" 
                        height={36}
                        formatter={(_value, entry: any) => `${entry.payload.quality}: ${entry.payload.percentage.toFixed(1)}%`}
                      />
                    </PieChart>
                  </ResponsiveContainer>
                </div>
              )}
            </div>
          </div>

          {/* Indexer Distribution - Detailed */}
          {indexerData.length > 0 && (
            <div className="stats-detail-section">
              <h4 style={{ marginBottom: '16px', color: '#e2e8f0' }}>Indexer Details</h4>
              <div className="chart-container">
                <ResponsiveContainer width="100%" height={300}>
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
                        backgroundColor: '#1f2937', 
                        border: '1px solid #374151',
                        borderRadius: '6px',
                        color: '#e2e8f0'
                      }}
                    />
                    <Legend />
                    <Bar dataKey="count" fill="#3b82f6" name="Torrent Count" />
                  </BarChart>
                </ResponsiveContainer>
              </div>
            </div>
          )}

          {/* Quality Distribution - Detailed */}
          {qualityData.length > 0 && (
            <div className="stats-detail-section">
              <h4 style={{ marginBottom: '16px', color: '#e2e8f0' }}>Quality (Source Type) Details</h4>
              <p className="section-note">Source types: BluRay, WEB-DL, HDTV, DVDRip, etc.</p>
              <div className="chart-container">
                <ResponsiveContainer width="100%" height={300}>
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
                        backgroundColor: '#1f2937', 
                        border: '1px solid #374151',
                        borderRadius: '6px',
                        color: '#e2e8f0'
                      }}
                    />
                    <Legend />
                    <Bar dataKey="count" fill="#10b981" name="Count" />
                  </BarChart>
                </ResponsiveContainer>
              </div>
            </div>
          )}

          {/* Resolution Distribution - Detailed */}
          {resolutionData.length > 0 && (
            <div className="stats-detail-section">
              <h4 style={{ marginBottom: '16px', color: '#e2e8f0' }}>Resolution Details</h4>
              <p className="section-note">Video resolutions: 720p, 1080p, 4K, etc.</p>
              <div className="chart-container">
                <ResponsiveContainer width="100%" height={300}>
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
                        backgroundColor: '#1f2937', 
                        border: '1px solid #374151',
                        borderRadius: '6px',
                        color: '#e2e8f0'
                      }}
                    />
                    <Legend />
                    <Bar dataKey="count" fill="#06b6d4" name="Count" />
                  </BarChart>
                </ResponsiveContainer>
              </div>
            </div>
          )}

          {/* Monthly Growth */}
          {monthlyGrowth.length > 0 && (
            <div className="stats-detail-section">
              <h4 style={{ marginBottom: '16px', color: '#e2e8f0' }}>Content Added Over Time (Last 12 Months)</h4>
              <div className="chart-container">
                <ResponsiveContainer width="100%" height={300}>
                  <LineChart data={monthlyGrowth}>
                    <CartesianGrid strokeDasharray="3 3" stroke="#374151" />
                    <XAxis 
                      dataKey="month" 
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
                    />
                    <Legend />
                    <Line type="monotone" dataKey="count" stroke="#3b82f6" strokeWidth={2} name="Items Added" />
                  </LineChart>
                </ResponsiveContainer>
              </div>
            </div>
          )}

          {/* Quality vs Seeders */}
          {qualitySeeders.length > 0 && (
            <div className="stats-detail-section">
              <h4 style={{ marginBottom: '16px', color: '#e2e8f0' }}>Average Seeders by Quality</h4>
              <p className="section-note">
                Average seeders: Average of the maximum seeders across all cached entries for each quality. 
                Higher seeders = better availability and faster downloads.
              </p>
              <div className="chart-container">
                <ResponsiveContainer width="100%" height={300}>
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
            </div>
          )}

          {/* Year Distribution */}
          {yearData.length > 0 && (
            <div className="stats-detail-section">
              <h4 style={{ marginBottom: '16px', color: '#e2e8f0' }}>Content by Year (Top 20)</h4>
              <p className="section-note">Note: For series, year represents the start year (first aired).</p>
              <div className="chart-container">
                <ResponsiveContainer width="100%" height={300}>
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
                        backgroundColor: '#1f2937', 
                        border: '1px solid #374151',
                        borderRadius: '6px',
                        color: '#e2e8f0'
                      }}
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
            </div>
          )}
        </>
      )}
    </div>
  )
}

