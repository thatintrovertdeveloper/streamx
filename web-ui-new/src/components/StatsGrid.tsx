import React from 'react'

interface StatsGridProps {
  movies: number
  series: number
  torrents: number
  dbSize: number
}

export default function StatsGrid({ movies, series, torrents, dbSize }: StatsGridProps) {
  return (
    <div className="stats-grid">
      <div className="stat-card">
        <div className="stat-label">Movies</div>
        <div className="stat-value">{movies.toLocaleString()}</div>
      </div>
      <div className="stat-card">
        <div className="stat-label">Series</div>
        <div className="stat-value">{series.toLocaleString()}</div>
      </div>
      <div className="stat-card">
        <div className="stat-label">Torrents</div>
        <div className="stat-value">{torrents.toLocaleString()}</div>
      </div>
      <div className="stat-card">
        <div className="stat-label">DB Size</div>
        <div className="stat-value">{dbSize.toFixed(1)} MB</div>
      </div>
    </div>
  )
}

