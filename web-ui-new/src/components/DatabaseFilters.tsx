import { useState } from 'react'

interface DatabaseFiltersProps {
  searchQuery: string
  setSearchQuery: (query: string) => void
  contentType: string
  setContentType: (type: string) => void
  statusFilter: 'all' | 'cached' | 'not_cached'
  setStatusFilter: (status: 'all' | 'cached' | 'not_cached') => void
  qualityFilter: string
  setQualityFilter: (quality: string) => void
  yearRange: { min: number; max: number }
  setYearRange: (range: { min: number; max: number }) => void
  sortKey: 'title' | 'type' | 'year' | 'status'
  setSortKey: (key: 'title' | 'type' | 'year' | 'status') => void
  sortDir: 'asc' | 'desc'
  setSortDir: (dir: 'asc' | 'desc') => void
  onApplyFilters: () => void
  onResetFilters: () => void
  // New advanced filters
  dimensionFilter: string
  setDimensionFilter: (dimension: string) => void
  minSeeders: number
  setMinSeeders: (seeders: number) => void
  maxSeeders: number
  setMaxSeeders: (seeders: number) => void
  hasMagnet: boolean | null
  setHasMagnet: (hasMagnet: boolean | null) => void
  minTorrents: number
  setMinTorrents: (torrents: number) => void
  maxTorrents: number
  setMaxTorrents: (torrents: number) => void
}

export default function DatabaseFilters({
  searchQuery,
  setSearchQuery,
  contentType,
  setContentType,
  statusFilter,
  setStatusFilter,
  qualityFilter,
  setQualityFilter,
  yearRange,
  setYearRange,
  sortKey,
  setSortKey,
  sortDir,
  setSortDir,
  onApplyFilters,
  onResetFilters,
  dimensionFilter,
  setDimensionFilter,
  minSeeders,
  setMinSeeders,
  maxSeeders,
  setMaxSeeders,
  hasMagnet,
  setHasMagnet,
  minTorrents,
  setMinTorrents,
  maxTorrents,
  setMaxTorrents
}: DatabaseFiltersProps) {
  const [showAdvanced, setShowAdvanced] = useState(false)
  return (
    <div className="database-filters">
      <div className="filters-container">
        {/* Search Bar */}
        <div className="search-section">
          <input
            type="text"
            placeholder="Search titles, IMDB IDs..."
            value={searchQuery}
            onChange={(e) => setSearchQuery(e.target.value)}
            className="search-input"
          />
          <button
            className="btn btn-primary"
            onClick={onApplyFilters}
          >
            Search
          </button>
        </div>

        {/* Quick Filters */}
        <div className="quick-filters">
          <div className="filter-group">
            <select
              value={contentType}
              onChange={(e) => setContentType(e.target.value)}
              className="filter-select"
            >
              <option value="">All Types</option>
              <option value="movie">Movies</option>
              <option value="series">Series</option>
            </select>
          </div>

          <div className="filter-group">
            <select
              value={statusFilter}
              onChange={(e) => setStatusFilter(e.target.value as any)}
              className="filter-select"
            >
              <option value="all">All Items</option>
              <option value="cached">Cached Only</option>
              <option value="not_cached">Not Cached</option>
            </select>
          </div>

          <div className="filter-group">
            <select
              value={`${sortKey}-${sortDir}`}
              onChange={(e) => {
                const [key, dir] = e.target.value.split('-')
                setSortKey(key as any)
                setSortDir(dir as any)
              }}
              className="filter-select"
            >
              <option value="title-asc">Title A-Z</option>
              <option value="title-desc">Title Z-A</option>
              <option value="year-desc">Newest First</option>
              <option value="year-asc">Oldest First</option>
              <option value="torrents-desc">Most Torrents</option>
              <option value="created_at-desc">Recently Added</option>
            </select>
          </div>

          <button
            className="btn btn-secondary btn-sm"
            onClick={onResetFilters}
          >
            Reset
          </button>
          
          <button
            className="btn btn-outline btn-sm"
            onClick={() => setShowAdvanced(!showAdvanced)}
          >
            {showAdvanced ? 'Hide' : 'Show'} Advanced
          </button>
        </div>

        {/* Advanced Filters */}
        {showAdvanced && (
          <div className="advanced-filters">
            <div className="advanced-section">
              <h4>Advanced Filters</h4>
              
              <div className="filter-row">
                <div className="filter-group">
                  <label>Dimension</label>
                  <select
                    value={dimensionFilter}
                    onChange={(e) => setDimensionFilter(e.target.value)}
                    className="filter-select"
                  >
                    <option value="">All Dimensions</option>
                    <option value="movie">Movie</option>
                    <option value="series">Series</option>
                    <option value="episode">Episode</option>
                    <option value="season">Season</option>
                  </select>
                </div>

                <div className="filter-group">
                  <label>Quality</label>
                  <select
                    value={qualityFilter}
                    onChange={(e) => setQualityFilter(e.target.value)}
                    className="filter-select"
                  >
                    <option value="">All Qualities</option>
                    <option value="4K">4K</option>
                    <option value="1080p">1080p</option>
                    <option value="720p">720p</option>
                    <option value="480p">480p</option>
                    <option value="BluRay">BluRay</option>
                    <option value="WEB">WEB</option>
                    <option value="DVD">DVD</option>
                  </select>
                </div>

                <div className="filter-group">
                  <label>Magnet Available</label>
                  <select
                    value={hasMagnet === null ? '' : hasMagnet.toString()}
                    onChange={(e) => setHasMagnet(e.target.value === '' ? null : e.target.value === 'true')}
                    className="filter-select"
                  >
                    <option value="">All</option>
                    <option value="true">Yes</option>
                    <option value="false">No</option>
                  </select>
                </div>
              </div>

              <div className="filter-row">
                <div className="filter-group">
                  <label>Min Seeders</label>
                  <input
                    type="number"
                    value={minSeeders}
                    onChange={(e) => setMinSeeders(parseInt(e.target.value) || 0)}
                    className="filter-input"
                    min="0"
                  />
                </div>

                <div className="filter-group">
                  <label>Max Seeders</label>
                  <input
                    type="number"
                    value={maxSeeders}
                    onChange={(e) => setMaxSeeders(parseInt(e.target.value) || 0)}
                    className="filter-input"
                    min="0"
                  />
                </div>

                <div className="filter-group">
                  <label>Min Torrents</label>
                  <input
                    type="number"
                    value={minTorrents}
                    onChange={(e) => setMinTorrents(parseInt(e.target.value) || 0)}
                    className="filter-input"
                    min="0"
                  />
                </div>

                <div className="filter-group">
                  <label>Max Torrents</label>
                  <input
                    type="number"
                    value={maxTorrents}
                    onChange={(e) => setMaxTorrents(parseInt(e.target.value) || 0)}
                    className="filter-input"
                    min="0"
                  />
                </div>
              </div>

              <div className="filter-row">
                <div className="filter-group">
                  <label>Year Range</label>
                  <div className="range-inputs">
                    <input
                      type="number"
                      value={yearRange.min}
                      onChange={(e) => setYearRange({...yearRange, min: parseInt(e.target.value) || 1900})}
                      className="filter-input"
                      min="1900"
                      max={new Date().getFullYear() + 1}
                    />
                    <span>to</span>
                    <input
                      type="number"
                      value={yearRange.max}
                      onChange={(e) => setYearRange({...yearRange, max: parseInt(e.target.value) || new Date().getFullYear() + 1})}
                      className="filter-input"
                      min="1900"
                      max={new Date().getFullYear() + 1}
                    />
                  </div>
                </div>
              </div>
            </div>
          </div>
        )}
      </div>
    </div>
  )
}
