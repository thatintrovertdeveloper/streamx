import React from 'react'
import { CacheItem, TraktResult, CombinedRow } from '../types'

interface DataTableProps {
  rows: CombinedRow[]
  loading: boolean
  selected: Record<string, any>
  onSelectAll: (checked: boolean) => void
  onToggleSelection: (row: CombinedRow, checked: boolean) => void
  onSort: (column: 'title' | 'type' | 'year' | 'status') => void
  onOpenDetails: (item: CacheItem) => void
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
  const allSelected = rows.length > 0 && rows.every(row => !!selected[row.key])

  const enableInternalScroll = useInternalScroll === undefined ? rows.length > 100 : useInternalScroll

  return (
    <div className={`data-table-container${enableInternalScroll ? ' data-table-scroll' : ''}`}>
      <table className="data-table" role="table" aria-label="Content library with caching status">
        <thead>
          <tr>
            <Th scope="col">
              <label className="sr-only">Select all items</label>
              <input
                type="checkbox"
                className="checkbox"
                checked={allSelected}
                onChange={e => onSelectAll(e.currentTarget.checked)}
                aria-label={`Select all ${rows.length} items`}
              />
            </Th>
            <Th scope="col">
              <button
                onClick={() => onSort('title')}
                className="sort-button"
                aria-label="Sort by title"
              >
                Title
              </button>
            </Th>
            <Th scope="col">
              <button
                onClick={() => onSort('type')}
                className="sort-button"
                aria-label="Sort by content type"
              >
                Type
              </button>
            </Th>
            <Th scope="col">
              <button
                onClick={() => onSort('year')}
                className="sort-button"
                aria-label="Sort by year"
              >
                Year
              </button>
            </Th>
            <Th scope="col">
              <button
                onClick={() => onSort('status')}
                className="sort-button"
                aria-label="Sort by cache status"
              >
                Status
              </button>
            </Th>
            <Th scope="col">Genres</Th>
            <Th scope="col">Languages</Th>
            <Th scope="col">Rating</Th>
            <Th scope="col">Actions</Th>
          </tr>
        </thead>
        <tbody>
          {loading && (
            <tr><td colSpan={9} className="text-center">Loading…</td></tr>
          )}
          {rows.map((row) => {
            const isSelected = !!selected[row.key]
            const traktItem = row.traktItem
            const itemId = `item-${row.key}`
            return (
              <tr key={row.key} aria-labelledby={itemId}>
                <Td>
                  <label className="sr-only">Select {row.title}</label>
                  <input
                    type="checkbox"
                    className="checkbox"
                    checked={isSelected}
                    onChange={e => onToggleSelection(row, e.currentTarget.checked)}
                    disabled={row.source === 'trakt' && !row.imdb_id}
                    aria-describedby={isSelected ? `${itemId}-selected` : undefined}
                  />
                  {isSelected && <span id={`${itemId}-selected`} className="sr-only">Selected</span>}
                </Td>
                <Td id={itemId}>
                  {row.source === 'cache' ? (
                    <span
                      role="link"
                      tabIndex={0}
                      onClick={() => onOpenDetails(row.cacheItem!)}
                      onKeyDown={(e) => { if (e.key === 'Enter' || e.key === ' ') { e.preventDefault(); onOpenDetails(row.cacheItem!) } }}
                      className="title-link"
                      aria-label={`View details for ${row.title}`}
                    >
                      {row.title}
                    </span>
                  ) : (
                    <div>
                      <div>{row.title}</div>
                      {traktItem?.overview && (
                        <div className="status-info" style={{ fontSize: '12px', marginTop: '4px' }}>
                          {traktItem.overview.slice(0, 120)}{(traktItem.overview?.length ?? 0) > 120 ? '…' : ''}
                        </div>
                      )}
                    </div>
                  )}
                </Td>
                <Td>{row.content_type}</Td>
                <Td>{row.year ?? '-'}</Td>
                <Td>
                  <span className={row.status === 'Cached' ? 'status-success' : 'status-warning'}>
                    {row.status}
                  </span>
                </Td>
                <Td>
                  {row.source === 'trakt' && traktItem?.genres ? (
                    <span className="genres-cell">
                      {traktItem.genres.slice(0, 2).join(', ')}
                      {traktItem.genres.length > 2 && '...'}
                    </span>
                  ) : (
                    <span className="text-muted">-</span>
                  )}
                </Td>
                <Td>
                  {row.source === 'trakt' && traktItem?.languages ? (
                    <span className="languages-cell">
                      {traktItem.languages.slice(0, 2).join(', ')}
                      {traktItem.languages.length > 2 && '...'}
                    </span>
                  ) : row.source === 'trakt' && traktItem?.language ? (
                    <span className="languages-cell">{traktItem.language}</span>
                  ) : (
                    <span className="text-muted">-</span>
                  )}
                </Td>
                <Td>
                  {row.source === 'trakt' && traktItem?.rating ? (
                    <span className="rating-cell">
                      {traktItem.rating.toFixed(1)}/10
                    </span>
                  ) : (
                    <span className="text-muted">-</span>
                  )}
                </Td>
                <Td>
                  {row.source === 'cache' ? (
                    <button
                      onClick={() => onOpenDetails(row.cacheItem!)}
                      className="btn btn-primary btn-sm"
                      aria-label={`View torrent details for ${row.title}`}
                    >
                      Details
                    </button>
                  ) : (
                    <div className="action-buttons">
                      <button
                        onClick={() => onPrecache(row)}
                        disabled={!row.imdb_id || working}
                        className={`btn btn-sm ${row.status === 'Cached' ? 'btn-secondary' : 'btn-success'}`}
                        aria-label={row.status === 'Cached' ? `${row.title} is already cached` : `Request pre-cache for ${row.title}`}
                      >
                        {row.status === 'Cached' ? 'Cached' : 'Pre-cache'}
                      </button>
                      {row.imdb_id && (
                        <a
                          href={`https://www.imdb.com/title/${row.imdb_id}`}
                          target="_blank"
                          rel="noreferrer"
                          className="btn btn-sm"
                          style={{ background: '#0ea5e9' }}
                          aria-label={`View ${row.title} on IMDb`}
                        >
                          IMDB
                        </a>
                      )}
                    </div>
                  )}
                </Td>
              </tr>
            )
          })}
          {rows.length === 0 && !loading && (
            <tr><td colSpan={9} className="text-center">No results</td></tr>
          )}
        </tbody>
      </table>
    </div>
  )
}

function Th({ children, ...props }: { children: React.ReactNode; [key: string]: any }) {
  return <th {...props}>{children}</th>
}

function Td({ children }: { children: React.ReactNode }) {
  return <td>{children}</td>
}
