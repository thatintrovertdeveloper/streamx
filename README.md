# StreamX - Optimized Torrent Streaming Addon for Stremio

A high-performance Stremio addon that provides torrent streaming capabilities with intelligent caching and multiple metadata sources.

## Features

- **Multi-Source Metadata**: Integrates Trakt, TMDB, and Cinemeta for comprehensive content discovery
- **Optimized Precaching**: Efficient nightly caching of popular movies and series (3,300+ unique titles)
- **Prowlarr Integration**: Advanced torrent indexing with multiple providers
- **Transmission Support**: Built-in torrent client integration
- **Real-time Caching**: Smart cache management with automatic cleanup
- **Web UI**: Modern React-based management interface
- **Docker Support**: Easy deployment with Docker Compose

## Quick Start

### Prerequisites

- Docker and Docker Compose
- At least 4GB RAM recommended
- 50GB+ storage for torrent data

### Installation

1. **Clone the repository**
   ```bash
   git clone <repository-url>
   cd streamx
   ```

2. **Configure environment**
   ```bash
   cp config/config.yaml config/config.local.yaml
   # Edit config.local.yaml with your settings
   ```

3. **Start with Docker Compose**
   ```bash
   docker-compose up -d
   ```

4. **Access the Web UI**
   - Main UI: http://localhost:7000
   - Web Management: http://localhost:5174

## Configuration

### Required Services

1. **Trakt.tv API** - For metadata and trending content
2. **Prowlarr** - For torrent indexing
3. **PostgreSQL** - For caching and metadata storage
4. **Transmission** - For torrent downloading

### Key Settings

```yaml
# config/config.yaml
trakt:
  client_id: "your-trakt-client-id"
  client_secret: "your-trakt-client-secret"

prowlarr:
  url: "http://prowlarr:9696"
  api_key: "your-prowlarr-api-key"

database:
  host: "postgres"
  database: "streamx"
  username: "streamx"
  password: "your-password"
```

## Architecture

### Components

- **Backend (Go)**: Core streaming logic, API endpoints, cache management
- **Frontend (React/TypeScript)**: Web-based management interface
- **Services**:
  - Trakt Service: Popular/trending content discovery
  - TMDB Service: Movie/TV metadata
  - Cinemeta Service: Additional metadata source
  - Cache Service: Intelligent content caching
  - Torrent Service: Prowlarr integration

### Caching Strategy

- **Nightly Precaching**: Automatically caches popular content at 2 AM
- **Smart Deduplication**: IMDB ID-based deduplication across all sources
- **Optimized Limits**:
  - Movies: 4,200 raw → 3,500 unique
  - Series: 4,620 raw → 3,300 unique
- **30-day Cache Expiry**: Automatic cleanup of stale content

## API Endpoints

### Core Streaming
- `GET /manifest.json` - Stremio addon manifest
- `GET /stream/:type/:id` - Stream content by ID

### Management
- `GET /cache/stats` - Cache statistics
- `POST /cache/precache/all` - Manual precaching
- `GET /cache/debug/:imdbId` - Debug specific content

### Web UI
- `GET /` - Main management interface
- `GET /configure` - Configuration page

## Development

### Building from Source

```bash
# Install Go dependencies
go mod download

# Build backend
go build -o streamx cmd/server/main.go

# Build web UI
cd web-ui-new
npm install
npm run build
```

### Development Setup

```bash
# Start all services
docker-compose -f docker-compose.yml up -d

# Start backend in development mode
go run cmd/server/main.go

# Start web UI in development mode
cd web-ui-new && npm run dev
```

## Performance Optimization

This version includes several optimizations:

- **Reduced precaching**: 37% fewer raw titles, 28% fewer cached titles
- **Smart genre filtering**: Removed low-usage genres (romance, thriller)
- **Eliminated redundancy**: Removed overlapping sources (anticipated content, etc.)
- **Faster nightly runs**: ~25-35% performance improvement

## Troubleshooting

### Common Issues

1. **Database Connection Issues**
   ```bash
   docker-compose logs postgres
   ```

2. **Prowlarr Not Responding**
   ```bash
   docker-compose restart prowlarr
   ```

3. **Cache Not Updating**
   ```bash
   # Trigger manual precache
   curl -X POST http://localhost:7000/api/precache/all
   ```

### Logs

```bash
# View all logs
docker-compose logs

# View specific service logs
docker-compose logs streamx
docker-compose logs postgres
```

## Contributing

1. Fork the repository
2. Create a feature branch (`git checkout -b feature/amazing-feature`)
3. Commit your changes (`git commit -m 'Add amazing feature'`)
4. Push to the branch (`git push origin feature/amazing-feature`)
5. Open a Pull Request

## License

Licensed under the Apache License, Version 2.0. See [LICENSE](LICENSE) for details.

## Disclaimer

This software is for educational and personal use only. Please respect copyright laws and terms of service of streaming platforms. The authors are not responsible for any misuse of this software.
