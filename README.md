# StreamX

An advanced torrent streaming addon that requires either Prowlarr (for torrent indexing) or Real Debrid (for cached downloads). Features smart filtering, quality scoring, and debrid-aware optimization. Built with Go and designed for seamless integration with Stremio.

## 🚀 Features

- **Smart Quality Scoring**: Weighted algorithm prioritizing speed (seeders) and quality (resolution, source, file size)
- **Configurable Sorting**: Choose between Quality Score optimization or Resolution Diversity
- **Advanced Filtering**: Filter by resolution, file size, seeders, and excluded qualities
- **Optional Real Debrid**: Works with or without Real Debrid integration
- **Native Torrent Streaming**: Direct streaming to Stremio when debrid is unavailable
- **Configurable Timeouts**: Adjustable search timeout (10-120 seconds)
- **Prowlarr Integration**: Search across multiple indexers simultaneously
- **Docker Support**: Easy deployment with Docker Compose

## 📋 Prerequisites

### Required Software
- **Docker** and **Docker Compose** - For containerized deployment
- **Prowlarr** - Torrent indexer management (self-hosted or cloud instance)
- **Stremio** - Media streaming client

### Required Services
- **Prowlarr Instance** - Configured with torrent indexers
- **Real Debrid Account** (Optional) - For cached torrent downloads

## 🛠️ Installation

### 1. Clone the Repository
```bash
git clone https://github.com/dbytex91/streamx.git
cd streamx
```

### 2. Configure Environment
Copy the example environment file and edit as needed:
```bash
cp .env.example .env
```

Edit `.env` with your configuration:
```env
# Prowlarr Configuration (Required)
PROWLARR_URL=http://your-prowlarr-instance:9696
PROWLARR_API_KEY=your-prowlarr-api-key

# Real Debrid Configuration (Optional)
RD_API_KEY=your-real-debrid-api-key

# Application Settings
PORT=7000
```

### 3. Run with Docker (Recommended)
```bash
# Start the services using pre-built Docker Hub image
docker-compose up -d

# View logs
docker-compose logs -f streamx
```

### 4. Build from Source (Alternative)
If you prefer to build from source instead of using the Docker Hub image:
```bash
# Use the build-specific compose file
docker-compose -f docker-compose.build.yml up -d

# View logs
docker-compose logs -f streamx
```

### 5. Alternative: Build from Source (Go)
If you prefer to build and run locally without Docker:

```bash
# Install Go 1.22 or later
go version

# Download dependencies
go mod download

# Build the application
go build -o bin/server cmd/server/main.go

# Run the application
./bin/server
```

## ⚙️ Configuration

### Web Configuration Interface
1. Open your browser and navigate to: `http://localhost:7000/configure`
2. Fill in the required fields:
   - **Prowlarr URL**: Your Prowlarr instance URL
   - **Prowlarr API Key**: Your Prowlarr API key
   - **Real Debrid API Token** (Optional): For cached downloads

### Advanced Configuration Options

#### Filtering Options
- **Min/Max Resolution**: Set resolution range (480p, 720p, 1080p, 4K)
- **Min/Max File Size**: Filter by file size in GB
- **Min Seeders**: Minimum number of seeders required
- **Excluded Qualities**: Comma-separated list of qualities to exclude (e.g., "cam,ts,scr")

#### Performance Options
- **Search Timeout**: How long to wait for indexers (10-120 seconds)
- **Sort Method**: 
  - **Quality Score**: Optimal speed + quality balance (recommended)
  - **Resolution Diversity**: Mix of 720p/1080p/4K results

### Quality Score Algorithm
The smart quality scoring uses a weighted combination:
- **Seeders (40%)**: Download speed and availability
- **Resolution (30%)**: Visual quality (720p=33, 1080p=50, 4K=100)
- **Source Quality (20%)**: Encoding quality (Web-DL=100, BluRay=80, CAM=10)
- **File Size (10%)**: Larger files usually mean better quality

## 🔗 Stremio Integration

### Adding the Addon
1. Open Stremio
2. Go to **Addons** → **Add addon**
3. Enter the addon URL: `http://your-server-ip:7000/manifest.json`
4. Click **Install**

### Using the Addon
1. Browse your library in Stremio
2. Click on any movie or TV show
3. The addon will automatically search for torrents
4. Select your preferred quality and stream directly

## 🏗️ Architecture

### Components
- **Go Backend**: Handles torrent searching and filtering
- **Prowlarr Integration**: Searches across multiple indexers
- **Real Debrid Client**: Optional cached torrent downloads
- **Docker Container**: Isolated deployment environment

### Data Flow
1. Stremio requests streams for content
2. Addon searches Prowlarr indexers
3. Filters and sorts results by quality score
4. Returns stream URLs or torrent info hashes
5. Stremio plays content directly

## 📊 Performance

### Recommended Settings
- **Search Timeout**: 45 seconds (balance between completeness and speed)
- **Sort Method**: Quality Score for best overall results
- **Min Seeders**: 5-10 for reliable downloads
- **Max File Size**: 30GB to avoid oversized files

### Indexer Performance
- **Fast Indexers**: YTS, RARBG (1-2 seconds)
- **Medium Indexers**: 1337x, The Pirate Bay (3-5 seconds)
- **Slow Indexers**: Private trackers (5-10 seconds)

## 🐳 Docker Deployment

### Using Docker Hub Image (Recommended)
```yaml
version: '3.8'
services:
  streamx:
    image: dbytex91/streamx:latest
    ports:
      - "7000:7000"
    environment:
      - PROWLARR_URL=${PROWLARR_URL}
      - PROWLARR_API_KEY=${PROWLARR_API_KEY}
      - RD_API_KEY=${RD_API_KEY}
    restart: unless-stopped
```

### Building from Source
```yaml
version: '3.8'
services:
  streamx:
    build: .
    ports:
      - "7000:7000"
    environment:
      - PROWLARR_URL=${PROWLARR_URL}
      - PROWLARR_API_KEY=${PROWLARR_API_KEY}
      - RD_API_KEY=${RD_API_KEY}
    restart: unless-stopped
```

### Docker Run
```bash
docker run -d \
  --name streamx \
  -p 7000:7000 \
  -e PROWLARR_URL=http://your-prowlarr:9696 \
  -e PROWLARR_API_KEY=your-key \
  -e RD_API_KEY=your-rd-key \
  dbytex91/streamx:latest
```

## 🔧 Troubleshooting

### Common Issues

#### "Configure" Loop in Stremio
- Ensure Prowlarr URL and API key are correct
- Check that Prowlarr is accessible from the addon server
- Verify API key has proper permissions

#### No Results Found
- Check Prowlarr indexer status
- Verify search timeout isn't too short
- Ensure indexers are returning results for your content

#### Slow Performance
- Reduce search timeout to 30-45 seconds
- Use Quality Score sorting method
- Increase min seeders to filter out slow torrents

#### Real Debrid Issues
- Verify API key is valid and active
- Check Real Debrid service status
- Ensure torrents are cached (green checkmark)

### Logs and Debugging
```bash
# View application logs
docker-compose logs -f streamx

# Check Prowlarr connectivity
curl -H "X-Api-Key: your-key" http://your-prowlarr:9696/api/v1/system/status

# Test Real Debrid API
curl -H "Authorization: Bearer your-token" https://api.real-debrid.com/rest/1.0/user
```

## 🤝 Contributing

Contributions are welcome! Please feel free to submit a Pull Request.

### Development Setup
1. Fork the repository
2. Create a feature branch
3. Make your changes
4. Add tests if applicable
5. Submit a pull request

## 📄 License

This project is licensed under the MIT License - see the [LICENSE](LICENSE) file for details.

## 🙏 Acknowledgments

- Original Prowlarr-Stremio addon by [XCraftCoder](https://github.com/XCraftCoder/stremio-prowlarr
- Built with Go and Fiber framework

## 📞 Support

- **Issues**: [GitHub Issues](https://github.com/dbytex91/streamx/issues)
- **Discussions**: [GitHub Discussions](https://github.com/dbytex91/streamx/discussions)

---

**Note**: This addon is for educational and personal use only. Please respect copyright laws and terms of service of indexers and streaming platforms.