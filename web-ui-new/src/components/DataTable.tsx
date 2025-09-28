import React from 'react'
import { CombinedRow, SelectedItem } from '../types'

interface DataTableProps {
  rows: CombinedRow[]
  loading: boolean
  selected: Record<string, SelectedItem>
  onSelectAll: (checked: boolean) => void
  onToggleSelection: (row: CombinedRow, checked: boolean) => void
  onSort: (column: 'title' | 'type' | 'year' | 'status') => void
  onOpenDetails: (item: any) => void
  onOpenTorrents: (key: string) => void
  onPrecache: (row: CombinedRow) => void
  working: boolean
  useInternalScroll?: boolean
}

export default function DataTable({
  rows,
  loading,
  selected,
  onSelectAll,
  onToggleSelection,
  onSort,
  onOpenDetails,
  onOpenTorrents,
  onPrecache,
  working,
  useInternalScroll
}: DataTableProps) {
  const selectedCount = Object.keys(selected).length
  const allSelected = rows.length > 0 && selectedCount === rows.length
  const someSelected = selectedCount > 0 && selectedCount < rows.length

  if (loading) {
    return (
      <div className="data-table-container">
        <div className="loading-state">
          <div className="loading-spinner"></div>
          <p>Loading...</p>
        </div>
      </div>
    )
  }

  return (
    <div className={`data-table-container ${useInternalScroll ? 'data-table-scroll' : ''}`}>
      <table className="data-table">
        <thead>
          <tr>
            <th>
              <input
                type="checkbox"
                className="checkbox"
                checked={allSelected}
                ref={input => {
                  if (input) input.indeterminate = someSelected
                }}
                onChange={(e) => onSelectAll(e.target.checked)}
              />
            </th>
            <th>
              <button className="sort-button" onClick={() => onSort('title')}>
                Title
              </button>
            </th>
            <th>
              <button className="sort-button" onClick={() => onSort('type')}>
                Type
              </button>
            </th>
            <th>
              <button className="sort-button" onClick={() => onSort('year')}>
                Year
              </button>
            </th>
            <th>
              <button className="sort-button" onClick={() => onSort('status')}>
                Status
              </button>
            </th>
            <th>Actions</th>
          </tr>
        </thead>
        <tbody>
          {rows.map((row) => (
            <tr key={row.key}>
              <td>
                <input
                  type="checkbox"
                  className="checkbox"
                  checked={!!selected[row.key]}
                  onChange={(e) => onToggleSelection(row, e.target.checked)}
                />
              </td>
              <td>
                <button
                  className="title-link"
                  onClick={() => row.cacheItem && onOpenDetails(row.cacheItem)}
                >
                  {row.title}
                </button>
              </td>
              <td>
                <span className="content-type-badge">
                  {row.content_type === 'series' ? '📺' : '🎬'}
                </span>
                {row.content_type}
              </td>
              <td>{row.year || '-'}</td>
              <td>
                <span className={`status-badge status-${row.status.toLowerCase().replace(' ', '-')}`}>
                  {row.status}
                </span>
              </td>
              <td>
                <div className="action-buttons">
                  {row.cacheItem && (
                    <button
                      className="btn btn-sm btn-secondary"
                      onClick={() => onOpenTorrents(row.cache_key || '')}
                    >
                      Torrents
                    </button>
                  )}
                  {row.source === 'trakt' && !row.traktItem?.has_cache && (
                    <button
                      className="btn btn-sm btn-success"
                      onClick={() => onPrecache(row)}
                      disabled={working}
                    >
                      Pre-cache
                    </button>
                  )}
                </div>
              </td>
            </tr>
          ))}
        </tbody>
      </table>
      
      {rows.length === 0 && (
        <div className="empty-state">
          <p>No items found</p>
        </div>
      )}
    </div>
  )
}

