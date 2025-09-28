import React from 'react'

interface SearchFormProps {
  query: string
  type: string
  searchMode: 'cache' | 'trakt'
  years: string
  genres: string
  languages: string
  ratings: string
  onQueryChange: (query: string) => void
  onTypeChange: (type: string) => void
  onYearsChange: (years: string) => void
  onGenresChange: (genres: string) => void
  onLanguagesChange: (languages: string) => void
  onRatingsChange: (ratings: string) => void
  onSubmit: (e: React.FormEvent) => void
  onTraktSearch: () => void
}

export default function SearchForm({
  query,
  type,
  searchMode,
  years,
  genres,
  languages,
  ratings,
  onQueryChange,
  onTypeChange,
  onYearsChange,
  onGenresChange,
  onLanguagesChange,
  onRatingsChange,
  onSubmit,
  onTraktSearch
}: SearchFormProps) {
  return (
    <form onSubmit={onSubmit} className="search-form" role="search" aria-label="Search and filter content">
      <label htmlFor="search-query" className="sr-only">Search title</label>
      <input
        id="search-query"
        type="search"
        placeholder={searchMode === 'cache' ? 'Search cached content...' : 'Search Trakt database...'}
        value={query}
        onChange={e => onQueryChange(e.target.value)}
        className="search-input"
        aria-describedby="search-help"
      />
      <label htmlFor="content-type" className="sr-only">Content type</label>
      <select
        id="content-type"
        value={type}
        onChange={e => onTypeChange(e.target.value)}
        className="search-select"
        aria-describedby="type-help"
      >
        <option value="">All types</option>
        <option value="movie">Movies</option>
        <option value="series">Series</option>
      </select>
      <button 
        type="submit" 
        className={`btn ${searchMode === 'cache' ? 'btn-primary' : 'btn-secondary'}`}
        aria-label="Search cache database"
      >
        Search Cache
      </button>
      <button
        type="button"
        onClick={onTraktSearch}
        className={`btn ${searchMode === 'trakt' ? 'btn-primary' : 'btn-secondary'}`}
        aria-label="Search Trakt API"
      >
        Search Trakt
      </button>
      
      {/* Advanced filters - only show for Trakt search */}
      {searchMode === 'trakt' && (
        <div className="advanced-filters">
          <div className="filter-row">
            <label htmlFor="years-filter" className="filter-label">Years:</label>
            <input
              id="years-filter"
              type="text"
              placeholder="2020 or 2020-2023"
              value={years}
              onChange={e => onYearsChange(e.target.value)}
              className="filter-input"
              title="Filter by release year (e.g., 2020) or range (e.g., 2020-2023)"
            />
            
            <label htmlFor="genres-filter" className="filter-label">Genres:</label>
            <input
              id="genres-filter"
              type="text"
              placeholder="action,drama"
              value={genres}
              onChange={e => onGenresChange(e.target.value)}
              className="filter-input"
              title="Filter by genres (comma-separated, e.g., action,drama,comedy)"
            />
          </div>
          
          <div className="filter-row">
            <label htmlFor="languages-filter" className="filter-label">Languages:</label>
            <input
              id="languages-filter"
              type="text"
              placeholder="en,es"
              value={languages}
              onChange={e => onLanguagesChange(e.target.value)}
              className="filter-input"
              title="Filter by language codes (comma-separated, e.g., en,es,fr)"
            />
            
            <label htmlFor="ratings-filter" className="filter-label">Ratings:</label>
            <input
              id="ratings-filter"
              type="text"
              placeholder="80 or 70-90"
              value={ratings}
              onChange={e => onRatingsChange(e.target.value)}
              className="filter-input"
              title="Filter by user ratings 0-100 (e.g., 80 or 70-90)"
            />
          </div>
        </div>
      )}
      
      <div id="search-help" className="sr-only">Search for movies and series in the local cache database</div>
      <div id="type-help" className="sr-only">Filter search results by content type</div>
    </form>
  )
}
