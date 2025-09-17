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
- **Real Debrid Account** (Optional) - For cached torrent streaming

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

## 🔒 Easy SSL Version (No Tunnel Setup Required)

**Tired of setting up tunnels?** We have an SSL version that works directly with Stremio!

### Why Use SSL Version?
- ✅ **No tunnel software** (Cloudflare, ngrok) required
- ✅ **No external dependencies** - works offline
- ✅ **Stable HTTPS URLs** - no dynamic tunnel URLs
- ✅ **Built-in SSL certificates** - automatic HTTPS
- ✅ **Standard port 443** - works with Stremio directly

### SSL Version Setup:
```bash
# Download the standalone SSL compose file
curl -O https://raw.githubusercontent.com/dbytex91/streamx/ssl-support/docker-compose-ssl-standalone.yml

# Find your local IP address
ipconfig                    # Windows
ifconfig | grep inet       # Mac/Linux

# Start with your IP (replace 192.168.1.41 with yours)
export HOST_IP=192.168.1.41                           # Mac/Linux
set HOST_IP=192.168.1.41                              # Windows
docker-compose -f docker-compose-ssl-standalone.yml up -d

# Add to Stremio: https://192-168-1-41.my.local-ip.co
```

**Even Simpler - One Command:**
```bash
# Windows
set HOST_IP=192.168.1.41 && docker run -d --name streamx-ssl -p 7000:7000 -p 443:7443 -e HOST_IP=%HOST_IP% -e SSL_ENABLED=true dbytex91/streamx:ssl

# Mac/Linux  
HOST_IP=192.168.1.41 docker run -d --name streamx-ssl -p 7000:7000 -p 443:7443 -e HOST_IP=$HOST_IP -e SSL_ENABLED=true dbytex91/streamx:ssl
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

### Environment Variables Only (Recommended)
StreamX supports configuration entirely through environment variables, eliminating the need for web UI configuration.

#### Environment Variable Setup
Create a `.env` file in your project root:

```bash
# Required: At least one service must be configured
PROWLARR_URL=http://prowlarr:9696
PROWLARR_API_KEY=your_prowlarr_api_key_here

# Optional: Real Debrid Configuration  
REAL_DEBRID_API_KEY=your_real_debrid_api_key_here
```

#### Installation with Environment Variables
1. Set up your `.env` file with the required API keys
2. Start services: `docker-compose up -d`
3. Go to `http://localhost:7000/configure`
4. **Leave all fields empty** - environment variables will be used automatically
5. Click "Install" to get your Stremio addon URL

#### Benefits of Environment-Only Configuration
- **Security**: API keys stored in environment, not exposed in URLs
- **Simplicity**: No need to fill out forms
- **Consistency**: Same configuration across all requests
- **Automation**: Perfect for automated deployments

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

StreamX uses an intelligent scoring system to rank torrents for optimal streaming experience. The algorithm adapts based on whether you're using Real Debrid or native torrent streaming.

#### Result Limiting
- **Maximum Results**: StreamX returns exactly **5 torrents** to prevent UI overload
- **Smart Filtering**: Automatically removes duplicates, bad quality, and mismatched content
- **Two Sorting Methods**: Choose between overall quality optimization or resolution diversity

#### Scoring Without Real Debrid (Native Torrent Streaming)
When using direct torrent streaming, download speed is crucial:

| Factor | Weight | Score Range | Example |
|--------|--------|-------------|---------|
| **Seeders** | 40% | 0-100 | 100+ seeders = 100 points |
| **Resolution** | 30% | 0-100 | 720p=33, 1080p=50, 4K=100 |
| **Source Quality** | 20% | 10-100 | Web-DL=100, BluRay=80, CAM=10 |
| **File Size** | 10% | 0-100 | Optimal size ranges per resolution |

**Example Calculation:**
```
1080p Web-DL with 150 seeders, 8GB file:
- Seeders: 100 points (capped) × 0.4 = 40
- Resolution: 50 points × 0.3 = 15  
- Source: 100 points × 0.2 = 20
- Size: 16 points × 0.1 = 1.6
Total Score: 76.6 points
```

#### Scoring With Real Debrid (Cached Downloads)
When using Real Debrid, seeders become irrelevant since downloads are instant:

| Factor | Weight | Score Range | Example |
|--------|--------|-------------|---------|
| **Resolution** | 50% | 0-100 | 720p=33, 1080p=50, 4K=100 |
| **Source Quality** | 35% | 10-100 | Web-DL=100, BluRay=80, CAM=10 |
| **File Size** | 15% | 0-100 | Optimal size ranges per resolution |

**Example Calculation:**
```
4K BluRay with Real Debrid, 25GB file:
- Resolution: 100 points × 0.5 = 50
- Source: 80 points × 0.35 = 28
- Size: 50 points × 0.15 = 7.5
Total Score: 85.5 points
```

#### Source Quality Scoring
Different encoding sources receive different quality scores:

| Quality | Score | Description |
|---------|-------|-------------|
| **Web-DL** | 100 | Direct web rip, excellent quality |
| **BluRay** | 80 | High-quality disc rip |
| **HDTV** | 60 | TV broadcast recording |
| **WEBRip** | 70 | Web-based rip |
| **HDCAM** | 30 | Camcorder recording |
| **CAM** | 10 | Camera recording, lowest quality |

#### Resolution Scoring Formula
```
Resolution Score = (Resolution in pixels) ÷ 21.6
```
- 720p (1280×720): 33 points
- 1080p (1920×1080): 50 points  
- 1440p (2560×1440): 67 points
- 4K (3840×2160): 100 points

#### File Size Scoring System
File size scoring uses optimal size ranges per resolution instead of "bigger is better":

| Resolution | Optimal Range | Acceptable Range | Score |
|------------|---------------|------------------|-------|
| **4K** | 15-30GB | 10-40GB | 100 points |
| **1080p** | 4-15GB | 2-20GB | 100 points |
| **720p** | 1-8GB | 0.5-12GB | 100 points |
| **480p** | 0.5-4GB | 0.2-6GB | 100 points |

Files outside acceptable ranges receive significantly lower scores (20-60 points) to prioritize practical file sizes.

#### Sorting Methods

**1. Quality Score Method (Recommended)**
- Sorts all torrents by total weighted score
- Returns top 5 overall best torrents
- Best for: Optimal speed + quality balance

**2. Resolution Diversity Method**
- Groups torrents by resolution (720p, 1080p, 4K)
- Takes best 3 from each group
- Interleaves results: 720p → 1080p → 4K → others
- Best for: Variety of quality options

#### Why Only 5 Results?
- **UI Performance**: Prevents Stremio from becoming sluggish
- **Decision Fatigue**: Too many options can be overwhelming
- **Smart Selection**: Algorithm ensures the 5 best options are presented
- **Stremio Compatibility**: Optimized for Stremio's interface design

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

- Original Prowlarr-Stremio addon by [XCraftCoder](https://github.com/XCraftCoder/stremio-prowlarr)
- Built with Go and Fiber framework

## 📞 Support

- **Issues**: [GitHub Issues](https://github.com/dbytex91/streamx/issues)
- **Discussions**: [GitHub Discussions](https://github.com/dbytex91/streamx/discussions)

---

**Note**: This addon is for educational and personal use only. Please respect copyright laws and terms of service of indexers and streaming platforms.