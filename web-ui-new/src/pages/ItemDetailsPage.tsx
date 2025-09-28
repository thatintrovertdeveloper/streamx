import React, { useState, useEffect } from 'react'
import { useNavigate, useSearchParams } from 'react-router-dom'
import { api } from '../services/api'

interface ItemDetails {
  title: string
  imdbId: string
  type: 'movie' | 'series'
  tmdbId?: number
  poster?: string
}

interface TorrentData {
  Torrent?: {
    title?: string
    fileName?: string
    size?: number
    seeders?: number
    Peers?: number
    indexer?: string
  }
  TitleInfo?: {
    Quality?: string
    Resolution?: string
    Codec?: string
    Audio?: string
  }
  season?: number
  episode?: number
}

interface IMDBData {
  Title: string
  Year: string
  Rated: string
  Released: string
  Runtime: string
  Genre: string
  Director: string
  Writer: string
  Actors: string
  Plot: string
  Language: string
  Country: string
  Awards: string
  Poster: string
  Ratings: Array<{ Source: string; Value: string }>
  Metascore: string
  imdbRating: string
  imdbVotes: string
  imdbID: string
  Type: string
  totalSeasons?: string
  Response: string
}

const ItemDetailsPage: React.FC = () => {
  const navigate = useNavigate()
  const [searchParams] = useSearchParams()
  const [itemDetails, setItemDetails] = useState<ItemDetails | null>(null)
  const [imdbData, setImdbData] = useState<IMDBData | null>(null)
  const [torrents, setTorrents] = useState<TorrentData[]>([])
  const [loading, setLoading] = useState(true)
  const [error, setError] = useState<string | null>(null)
  const [currentPage, setCurrentPage] = useState(1)
  const [episodesPerPage] = useState(20) // Show 20 episodes per page for series

  useEffect(() => {
    const loadItemDetails = async () => {
      try {
        const title = searchParams.get('title')
        const imdbId = searchParams.get('imdbId')
        const type = searchParams.get('type') as 'movie' | 'series'
        const tmdbId = searchParams.get('tmdbId')

        if (!title || !imdbId || !type) {
          setError('Missing required parameters')
          return
        }

        setItemDetails({
          title: decodeURIComponent(title),
          imdbId,
          type,
          tmdbId: tmdbId ? parseInt(tmdbId) : undefined,
          poster: searchParams.get('poster') || undefined
        })

        // Load IMDB data
        await loadIMDBData(imdbId)
        
        // Load torrent data
        await loadTorrentData(type, imdbId)

      } catch (err) {
        console.error('Failed to load item details:', err)
        setError('Failed to load item details')
      } finally {
        setLoading(false)
      }
    }

    loadItemDetails()
  }, [searchParams])

  const loadIMDBData = async (imdbId: string) => {
    try {
      const response = await fetch(`https://www.omdbapi.com/?i=${imdbId}&apikey=trilogy`)
      const data = await response.json()
      
      if (data.Response === 'True') {
        setImdbData(data)
      }
    } catch (err) {
      console.error('Failed to load IMDB data:', err)
    }
  }

  const loadTorrentData = async (type: string, imdbId: string) => {
    try {
      const cacheKey = `${type}:${imdbId}`
      const response = await api.get(`/api/cache/content/${cacheKey}`)
      
      if (response.data && response.data.data && response.data.data.torrents) {
        setTorrents(response.data.data.torrents)
      } else if (response.data && response.data.episodes) {
        // For series, episodes are returned differently
        setTorrents(response.data.episodes)
      }
    } catch (err) {
      console.error('Failed to load torrent data:', err)
    }
  }

  const formatBytes = (bytes: number): string => {
    if (bytes === 0) return '0 Bytes'
    const k = 1024
    const sizes = ['Bytes', 'KB', 'MB', 'GB', 'TB']
    const i = Math.floor(Math.log(bytes) / Math.log(k))
    return parseFloat((bytes / Math.pow(k, i)).toFixed(2)) + ' ' + sizes[i]
  }

  const getPaginatedEpisodes = () => {
    if (itemDetails?.type !== 'series') return torrents
    
    const startIndex = (currentPage - 1) * episodesPerPage
    const endIndex = startIndex + episodesPerPage
    return torrents.slice(startIndex, endIndex)
  }

  const getTotalPages = () => {
    if (itemDetails?.type !== 'series') return 1
    return Math.ceil(torrents.length / episodesPerPage)
  }

  const groupEpisodesBySeason = () => {
    if (itemDetails?.type !== 'series') return {}
    
    return torrents.reduce((acc: Record<number, TorrentData[]>, torrent) => {
      const season = torrent.season || 0
      if (!acc[season]) acc[season] = []
      acc[season].push(torrent)
      return acc
    }, {})
  }

  const renderMovieTorrents = () => {
    if (torrents.length === 0) {
      return (
        <div className="no-torrents">
          <p>No cached torrents available for this movie.</p>
        </div>
      )
    }

    return (
      <div className="torrents-table-container">
        <table className="torrents-table">
          <thead>
            <tr>
              <th>Title</th>
              <th>Size</th>
              <th>Seeds</th>
              <th>Peers</th>
              <th>Quality</th>
              <th>Resolution</th>
              <th>Codec</th>
              <th>Audio</th>
              <th>Indexer</th>
            </tr>
          </thead>
          <tbody>
            {torrents.map((torrent, index) => (
              <tr key={index}>
                <td className="torrent-title">{torrent.Torrent?.title || torrent.Torrent?.fileName || 'Unknown Title'}</td>
                <td className="size">{formatBytes(torrent.Torrent?.size || 0)}</td>
                <td className="seeds">{torrent.Torrent?.seeders || 0}</td>
                <td>{torrent.Torrent?.Peers || 0}</td>
                <td className="quality">{torrent.TitleInfo?.Quality || 'Unknown'}</td>
                <td className="resolution">{torrent.TitleInfo?.Resolution || 'Unknown'}p</td>
                <td className="codec">{torrent.TitleInfo?.Codec || 'Unknown'}</td>
                <td className="audio">{torrent.TitleInfo?.Audio || 'Unknown'}</td>
                <td className="indexer">{torrent.Torrent?.indexer || 'Unknown'}</td>
              </tr>
            ))}
          </tbody>
        </table>
      </div>
    )
  }

  const renderSeriesTorrents = () => {
    if (torrents.length === 0) {
      return (
        <div className="no-torrents">
          <p>No cached episodes available for this series.</p>
        </div>
      )
    }

    const seasons = groupEpisodesBySeason()
    const seasonNumbers = Object.keys(seasons).map(Number).sort((a, b) => a - b)

    return (
      <div className="series-torrents">
        <div className="series-summary">
          <h4>Series Summary</h4>
          <p>Total Episodes Cached: <strong>{torrents.length}</strong></p>
          <p>Seasons Available: <strong>{seasonNumbers.length}</strong></p>
        </div>

        {seasonNumbers.map(seasonNum => (
          <div key={seasonNum} className="season-section">
            <h4 className="season-title">Season {seasonNum} ({seasons[seasonNum].length} episodes)</h4>
            <div className="episodes-grid">
              {seasons[seasonNum].map((episode, index) => (
                <div key={index} className="episode-card">
                  <div className="episode-header">
                    <span className="episode-number">S{seasonNum.toString().padStart(2, '0')}E{episode.episode?.toString().padStart(2, '0')}</span>
                    <span className="episode-quality">{episode.TitleInfo?.Quality || 'Unknown'}</span>
                  </div>
                  <div className="episode-title">{episode.Torrent?.title || 'Unknown Title'}</div>
                  <div className="episode-details">
                    <span className="episode-size">{formatBytes(episode.Torrent?.size || 0)}</span>
                    <span className="episode-seeds">👥 {episode.Torrent?.seeders || 0}</span>
                  </div>
                </div>
              ))}
            </div>
          </div>
        ))}
      </div>
    )
  }

  if (loading) {
    return (
      <div className="details-page loading">
        <div className="loading-spinner"></div>
        <p>Loading item details...</p>
      </div>
    )
  }

  if (error || !itemDetails) {
    return (
      <div className="details-page error">
        <h2>Error</h2>
        <p>{error || 'Item not found'}</p>
        <button onClick={() => navigate(-1)} className="btn btn-primary">
          Go Back
        </button>
      </div>
    )
  }

  return (
    <div className="details-page">
      <div className="details-header">
        <button onClick={() => navigate(-1)} className="btn btn-secondary">
          ← Back
        </button>
        <h1>{itemDetails.title}</h1>
      </div>

      <div className="details-content">
        {/* IMDB Information Section */}
        {imdbData && (
          <div className="imdb-section">
            <h2>🎬 IMDB Information</h2>
            <div className="imdb-content">
              <div className="imdb-header">
                <div className="imdb-poster">
                  {imdbData.Poster && imdbData.Poster !== 'N/A' ? (
                    <img src={imdbData.Poster} alt={imdbData.Title} />
                  ) : (
                    <div className="no-poster">
                      <span>{imdbData.Type === 'series' ? '📺' : '🎬'}</span>
                    </div>
                  )}
                </div>
                <div className="imdb-info">
                  <h3>{imdbData.Title}</h3>
                  <div className="imdb-meta">
                    <span className="imdb-year">{imdbData.Year}</span>
                    <span className="imdb-runtime">{imdbData.Runtime}</span>
                    <span className="imdb-rating">⭐ {imdbData.imdbRating}/10</span>
                    <span className="imdb-votes">({imdbData.imdbVotes} votes)</span>
                  </div>
                  <div className="imdb-genres">{imdbData.Genre}</div>
                  <div className="imdb-director">
                    <strong>Director:</strong> {imdbData.Director}
                  </div>
                  <div className="imdb-actors">
                    <strong>Actors:</strong> {imdbData.Actors}
                  </div>
                  <div className="imdb-plot">
                    <strong>Plot:</strong> {imdbData.Plot}
                  </div>
                  <div className="imdb-links">
                    <a 
                      href={`https://www.imdb.com/title/${imdbData.imdbID}`} 
                      target="_blank" 
                      rel="noreferrer"
                      className="btn btn-primary"
                    >
                      View on IMDB
                    </a>
                  </div>
                </div>
              </div>
            </div>
          </div>
        )}

        {/* Torrents Section */}
        <div className="torrents-section">
          <h2>📦 Cached Content</h2>
          {itemDetails.type === 'movie' ? renderMovieTorrents() : renderSeriesTorrents()}
        </div>
      </div>
    </div>
  )
}

export default ItemDetailsPage

