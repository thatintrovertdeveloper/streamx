// @ts-nocheck
import React from 'react'
import { useQuery, useMutation } from '@tanstack/react-query'
import api from '../services/api'

type TraktItem = {
  type: string
  title: string
  year?: number
  imdb_id?: string
  trakt_id?: number
  tmdb_id?: number
  tvdb_id?: number
  slug?: string
  overview?: string
  language?: string
  runtime?: number
  genres?: string[]
  certification?: string
  network?: string
  status?: string
  first_aired?: string
  released?: string
  poster?: string
  fanart?: string
  country?: string
  has_cache?: boolean
  cache_status?: string
}

type TraktSearchPanelProps = {
  selected: Record<string, any>
  onSelect: (next: Record<string, any>) => void
  addSelected: (items: Array<{ key: string; title: string; imdb_id: string; content_type: 'movie' | 'series' }>) => void
}

const DEFAULT_PAGE_SIZE = 12

export default function TraktSearchPanel({ selected, onSelect, addSelected }: TraktSearchPanelProps) {
  const [mode, setMode] = React.useState<'search' | 'trending' | 'popular' | 'anticipated'>('search')
  const [query, setQuery] = React.useState('')
  const [submittedQuery, setSubmittedQuery] = React.useState('')
  const [contentType, setContentType] = React.useState<'all' | 'movie' | 'series'>('all')
  const [page, setPage] = React.useState(1)
  const [pageSize, setPageSize] = React.useState(DEFAULT_PAGE_SIZE)
  const [message, setMessage] = React.useState<string | null>(null)
  const [error, setError] = React.useState<string | null>(null)
  const [activeId, setActiveId] = React.useState<string | null>(null)
  const [sortField, setSortField] = React.useState<'title' | 'year' | 'type'>('title')
  const [sortDir, setSortDir] = React.useState<'asc' | 'desc'>('asc')

  const searchQuery = useQuery({
    queryKey: ['trakt-search-panel', mode, submittedQuery, contentType, page, pageSize],
    enabled: mode !== 'search' || submittedQuery.length > 0,
    queryFn: async () => {
      try {
        const res = await api.traktSearch({
          scope: mode,
          query: submittedQuery,
          type: contentType === 'all' ? undefined : contentType,
          page,
          limit: pageSize,
        })
        return res.data || {}
      } catch (error) {
        console.error('Trakt search failed:', error)
        const errorMessage = error?.response?.data?.error || error?.message || 'Search failed'
        setError(errorMessage)
        return { items: [] }
      }
    },
  })

  const cacheMutation = useMutation({
    mutationFn: async (items: TraktItem[]) => {
      for (const item of items) {
        if (!item.imdb_id) {
          throw new Error(`Missing IMDB ID for ${item.title}`)
        }
        const body = {
          imdb_id: item.imdb_id,
          title: item.title,
          content_type: item.type === 'series' ? 'series' : 'movie',
          year: item.year,
        }
        await api.post('/api/cache/request', body)
      }
      return items.length
    },
    onSuccess: (count) => {
      setMessage(`Submitted cache request for ${count} item(s).`)
    },
    onError: (err: any) => {
      const apiError = err?.response?.data?.error || err?.message || 'Failed to submit cache request'
      setError(apiError)
    },
    onSettled: () => {
      setActiveId(null)
    },
  })

  const handleSearchSubmit = (e: React.FormEvent) => {
    e.preventDefault()
    if (mode !== 'search') {
      setSubmittedQuery('')
      setPage(1)
      setError(null)
      setMessage(null)
      searchQuery.refetch()
      return
    }

    const trimmed = query.trim()
    if (!trimmed) {
      setError('Enter a search term first')
      return
    }
    setError(null)
    setMessage(null)
    setSubmittedQuery(trimmed)
    setPage(1)
  }

  const toggleSelection = (item: TraktItem) => {
    const key = `${item.type}:${item.imdb_id || item.slug || item.title}`
    const next = { ...selected }
    if (next[key]) {
      delete next[key]
    } else {
      next[key] = {
        cache_key: key,
        imdb_id: item.imdb_id,
        title: item.title,
        content_type: item.type === 'series' ? 'series' : 'movie',
        meta: item,
      }
    }
    onSelect(next)
  }

  const handleBulkAdd = () => {
    const items = getResults().filter((item) => item.imdb_id).map((item) => ({
      key: `${item.type}:${item.imdb_id}`,
      imdb_id: item.imdb_id!,
      title: item.title,
      content_type: item.type === 'series' ? 'series' : 'movie',
    }))
    addSelected(items)
  }

  const handleBulkCache = () => {
    const items = getResults().filter((item) => item.imdb_id)
    if (!items.length) {
      setError('No items with IMDB IDs available to cache.')
      return
    }
    setError(null)
    setMessage(null)
    cacheMutation.mutate(items)
  }

  const data = searchQuery.data || {}
  const results: TraktItem[] = Array.isArray(data.items) ? data.items : []
  const sortedResults = [...results].sort((a, b) => {
    const dir = sortDir === 'asc' ? 1 : -1
    switch (sortField) {
      case 'year':
        return dir * ((a.year || 0) - (b.year || 0))
      case 'type':
        return dir * a.type.localeCompare(b.type)
      default:
        return dir * a.title.localeCompare(b.title)
    }
  })

  function getResults() {
    return sortedResults
  }

  const totalItems = data.item_count || sortedResults.length
  const pageCount = data.page_count || (totalItems ? Math.ceil(totalItems / pageSize) : page)

  return (
    <div style={{ marginTop: 32 }}>
      <div style={{ display: 'flex', justifyContent: 'space-between', alignItems: 'center', marginBottom: 12 }}>
        <h3 style={{ margin: 0 }}>Trakt Discovery</h3>
        <div style={{ display: 'flex', gap: 8 }}>
          <select value={mode} onChange={(e) => { setMode(e.target.value as any); setPage(1); setSubmittedQuery('') }} style={{ padding: 6, background: '#111827', color: '#e2e8f0', border: '1px solid #1f2937', borderRadius: 4 }}>
            <option value="search">Search</option>
            <option value="trending">Trending</option>
            <option value="popular">Popular</option>
            <option value="anticipated">Anticipated</option>
          </select>
          <select value={contentType} onChange={(e) => { setContentType(e.target.value as any); setPage(1) }} style={{ padding: 6, background: '#111827', color: '#e2e8f0', border: '1px solid #1f2937', borderRadius: 4 }}>
            <option value="all">All</option>
            <option value="movie">Movies</option>
            <option value="series">Series</option>
          </select>
          <select value={pageSize} onChange={(e) => { setPageSize(parseInt(e.target.value, 10)); setPage(1) }} style={{ padding: 6, background: '#111827', color: '#e2e8f0', border: '1px solid #1f2937', borderRadius: 4 }}>
            <option value={12}>12</option>
            <option value={24}>24</option>
            <option value={36}>36</option>
          </select>
        </div>
      </div>

      <form onSubmit={handleSearchSubmit} style={{ display: 'flex', gap: 8, marginBottom: 16 }}>
        <input
          placeholder={mode === 'search' ? 'Search Trakt titles' : 'Search optional (filters results)'}
          value={query}
          disabled={mode !== 'search'}
          onChange={e => setQuery(e.target.value)}
          style={{ padding: 8, background: '#0f172a', color: '#e2e8f0', border: '1px solid #1f2937', borderRadius: 4, flex: 1 }}
        />
        <button type="submit" style={{ padding: '8px 16px', background: '#1d4ed8', color: '#fff', border: 'none', borderRadius: 4 }}>
          {searchQuery.isFetching ? 'Loading…' : 'Apply'}
        </button>
      </form>

      {error && <div style={{ marginBottom: 12, color: '#f87171' }}>{error}</div>}
      {message && <div style={{ marginBottom: 12, color: '#34d399' }}>{message}</div>}

      <div style={{ display: 'flex', gap: 8, marginBottom: 12 }}>
        <button onClick={handleBulkAdd} style={{ padding: '6px 12px', background: '#0ea5e9', color: '#fff', border: 'none', borderRadius: 4 }}>Select All</button>
        <button onClick={handleBulkCache} style={{ padding: '6px 12px', background: '#22c55e', color: '#fff', border: 'none', borderRadius: 4 }} disabled={cacheMutation.isPending}>Pre-cache All</button>
        <div style={{ marginLeft: 'auto', display: 'flex', gap: 6 }}>
          <select value={sortField} onChange={(e) => setSortField(e.target.value as any)} style={{ padding: 6, background: '#111827', color: '#e2e8f0', border: '1px solid #1f2937', borderRadius: 4 }}>
            <option value="title">Title</option>
            <option value="year">Year</option>
            <option value="type">Type</option>
          </select>
          <select value={sortDir} onChange={(e) => setSortDir(e.target.value as any)} style={{ padding: 6, background: '#111827', color: '#e2e8f0', border: '1px solid #1f2937', borderRadius: 4 }}>
            <option value="asc">Asc</option>
            <option value="desc">Desc</option>
          </select>
        </div>
      </div>

      <div style={{ display: 'grid', gap: 12, gridTemplateColumns: 'repeat(auto-fill, minmax(280px, 1fr))' }}>
        {sortedResults.map((item) => {
          const key = `${item.type}:${item.imdb_id || item.slug || item.title}`
          const selectedRow = !!selected[key]
          return (
            <div key={key} style={{ border: '1px solid #1f2937', borderRadius: 6, background: '#0f172a', padding: 12, display: 'flex', gap: 12 }}>
              {item.poster && (
                <img src={item.poster} alt={item.title} style={{ width: 80, height: 120, objectFit: 'cover', borderRadius: 4 }} />
              )}
              <div style={{ flex: 1 }}>
                <div style={{ display: 'flex', justifyContent: 'space-between', alignItems: 'center' }}>
                  <h4 style={{ margin: 0, color: '#e2e8f0' }}>{item.title}</h4>
                  <label style={{ display: 'flex', alignItems: 'center', gap: 6 }}>
                    <input type="checkbox" checked={selectedRow} onChange={() => toggleSelection(item)} />
                    <span style={{ fontSize: 12, color: '#94a3b8' }}>Select</span>
                  </label>
                </div>
                <div style={{ fontSize: 13, color: '#94a3b8', margin: '4px 0' }}>
                  <span>{item.type === 'series' ? 'Series' : 'Movie'}</span>
                  {item.year ? <span> • {item.year}</span> : null}
                  {item.runtime ? <span> • {item.runtime}m</span> : null}
                  {item.language ? <span> • {item.language.toUpperCase()}</span> : null}
                </div>
                {item.genres && item.genres.length > 0 && (
                  <div style={{ fontSize: 12, color: '#cbd5f5', marginBottom: 4 }}>{item.genres.join(', ')}</div>
                )}
                {item.overview && (
                  <div style={{ fontSize: 12, color: '#94a3b8', lineHeight: 1.4, maxHeight: 60, overflow: 'hidden' }}>{item.overview}</div>
                )}
                <div style={{ display: 'flex', gap: 8, marginTop: 8 }}>
                  <button
                    onClick={() => cacheMutation.mutate([item])}
                    disabled={!item.imdb_id || cacheMutation.isPending}
                    style={{ padding: '6px 12px', background: item.has_cache ? '#4b5563' : '#22c55e', color: '#fff', border: 'none', borderRadius: 4 }}
                  >
                    {item.has_cache ? 'Already Cached' : 'Pre-cache'}
                  </button>
                  {item.imdb_id && (
                    <a href={`https://www.imdb.com/title/${item.imdb_id}`} target="_blank" rel="noreferrer" style={{ padding: '6px 12px', background: '#1d4ed8', color: '#fff', borderRadius: 4 }}>IMDB</a>
                  )}
                </div>
                {item.has_cache && (
                  <div style={{ fontSize: 11, color: '#34d399', marginTop: 6 }}>Already cached</div>
                )}
              </div>
            </div>
          )
        })}
      </div>

      {pageCount > 1 && (
        <div style={{ display: 'flex', justifyContent: 'center', gap: 12, marginTop: 16 }}>
          <button disabled={page <= 1} onClick={() => setPage((p) => Math.max(1, p - 1))} style={{ padding: '6px 12px', background: '#1f2937', color: '#e2e8f0', border: '1px solid #1f2937', borderRadius: 4 }}>Prev</button>
          <div style={{ color: '#94a3b8', alignSelf: 'center' }}>Page {page} / {pageCount}</div>
          <button disabled={page >= pageCount} onClick={() => setPage((p) => Math.min(pageCount, p + 1))} style={{ padding: '6px 12px', background: '#1f2937', color: '#e2e8f0', border: '1px solid #1f2937', borderRadius: 4 }}>Next</button>
        </div>
      )}
    </div>
  )
}

