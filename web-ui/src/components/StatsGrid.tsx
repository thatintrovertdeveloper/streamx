interface StatsGridProps {
  movies: number
  series: number
  torrents: number
  dbSize: number
}

export default function StatsGrid({ movies, series, torrents, dbSize }: StatsGridProps) {
  return (
    <div className="stats-grid">
      <Stat label="Movies" value={movies} />
      <Stat label="Series" value={series} />
      <Stat label="Torrents" value={torrents} />
      <Stat label="DB (MB)" value={dbSize.toFixed(1)} />
    </div>
  )
}

function Stat({ label, value }: { label: string; value: number | string }) {
  return (
    <div className="stat-card">
      <div className="stat-label">{label}</div>
      <div className="stat-value">{value}</div>
    </div>
  )
}
