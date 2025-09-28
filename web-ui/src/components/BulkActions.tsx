import React from 'react'

interface BulkActionsProps {
  statusFilter: 'all' | 'cached' | 'not_cached'
  onStatusFilterChange: (filter: 'all' | 'cached' | 'not_cached') => void
  selectedCount: number
  cacheSelectedCount: number
  working: boolean
  onDeleteSelected: () => void
  onRequestSelected: () => void
  onFullPrune: () => void
  onConvertAmbiguous: () => void
}

export default function BulkActions({
  statusFilter,
  onStatusFilterChange,
  selectedCount,
  cacheSelectedCount,
  working,
  onDeleteSelected,
  onRequestSelected,
  onFullPrune,
  onConvertAmbiguous
}: BulkActionsProps) {
  return (
    <section className="bulk-actions" aria-label="Bulk actions and filters">
      {/* Status filter */}
      <fieldset className="filter-group">
        <legend className="sr-only">Content status filter</legend>
        <label htmlFor="status-filter">Status:</label>
        <select
          id="status-filter"
          value={statusFilter}
          onChange={e => onStatusFilterChange(e.target.value as 'all' | 'cached' | 'not_cached')}
          className="search-select"
          aria-describedby="status-filter-help"
        >
          <option value="all">All</option>
          <option value="cached">Cached only</option>
          <option value="not_cached">Not cached</option>
        </select>
        <div id="status-filter-help" className="sr-only">Filter content by cache status</div>
      </fieldset>

      {/* Action buttons */}
      <div role="group" aria-label="Bulk operations">
        <button
          disabled={cacheSelectedCount === 0 || working}
          onClick={onDeleteSelected}
          className="btn btn-danger btn-sm"
          aria-describedby="delete-selected-count"
        >
          Delete selected
        </button>
        <span id="delete-selected-count" className="sr-only">{cacheSelectedCount} cached items selected for deletion</span>

        <button
          disabled={selectedCount === 0 || working}
          onClick={onRequestSelected}
          className="btn btn-success btn-sm"
          aria-describedby="request-selected-count"
        >
          Request selected
        </button>
        <span id="request-selected-count" className="sr-only">{selectedCount} items selected for pre-cache request</span>

        <button
          disabled={working}
          onClick={onFullPrune}
          className="btn btn-warning btn-sm"
          aria-label="Run full database prune operation"
        >
          Full DB Prune
        </button>

        <button
          disabled={working}
          onClick={onConvertAmbiguous}
          className="btn btn-secondary btn-sm"
          aria-label="Convert ambiguous database rows"
        >
          Convert ambiguous rows
        </button>
      </div>

      {working && (
        <div aria-live="polite" className="status-info" role="status">
          Working…
        </div>
      )}
    </section>
  )
}
