# StreamX Quick Setup Guide

StreamX now includes built-in SSL support, making installation much simpler!

## Requirements

- Docker Desktop installed
- 10 minutes of your time

## Installation Steps

### 1. Install Docker Desktop (One-time)

**Windows:** Download from [Docker Desktop](https://docs.docker.com/desktop/install/windows-install/)  
**Mac:** Download from [Docker Desktop](https://docs.docker.com/desktop/install/mac-install/)  
**Linux:** Follow [Docker installation guide](https://docs.docker.com/desktop/install/linux-install/)

**Important:** Restart your computer after Docker installation.

### 2. Download StreamX

**Option A:** Download ZIP from GitHub and extract to Desktop  
**Option B:** Use Git: `git clone https://github.com/dbytex91/streamx.git`

### 3. Start StreamX with SSL

Open Command Prompt (Windows) or Terminal (Mac/Linux) in the StreamX folder:

**Step 1: Find Your IP Address**

**Windows:** Run `ipconfig` and look for "IPv4 Address" (usually 192.168.x.x)  
**Mac/Linux:** Run `ifconfig | grep inet` and look for your local IP

**Step 2: Start StreamX**

**Windows:**
```cmd
set HOST_IP=192.168.1.41
docker-compose -f docker-compose.ssl.yml up -d
```

**Mac/Linux:**
```bash
export HOST_IP=192.168.1.41
docker-compose -f docker-compose.ssl.yml up -d
```

*(Replace 192.168.1.41 with your actual IP)*

### 3. Get Your Stremio URL

The container will display your HTTPS URL in the logs:

```
StreamX SSL Ready!
HTTPS Stremio: https://192-168-1-41.my.local-ip.co
```

Or manually format it:
- Your IP: `192.168.1.41`
- Replace dots with dashes: `192-168-1-41`
- Final URL: `https://192-168-1-41.my.local-ip.co`

### 4. Add to Stremio

1. Open Stremio
2. Go to Addons → Community Addons (puzzle piece icon)
3. Enter your HTTPS URL
4. Click Install

## Configuration

**StreamX Settings:** http://localhost:7000  
**Prowlarr Setup:** http://localhost:9696

## What's Different?

### Old Method (Complex):
1. Install Docker
2. Install tunnel software (Cloudflare/ngrok)
3. Run StreamX
4. Run tunnel
5. Copy dynamic URL
6. Add to Stremio

### New Method (Simple):
1. Install Docker
2. Run SSL command
3. Copy HTTPS URL  
4. Add to Stremio

## Troubleshooting

**"Docker not found":** Install Docker Desktop and restart computer  
**"Cannot connect":** Make sure Docker Desktop is running  
**"Wrong IP":** Use your actual local IP address (usually 192.168.x.x)  
**"Port conflicts":** Change 7000 to 7001 in docker-compose.ssl.yml

## Stopping StreamX

```bash
docker-compose -f docker-compose.ssl.yml down
```

## Updating StreamX

```bash
docker-compose -f docker-compose.ssl.yml down
docker-compose -f docker-compose.ssl.yml pull
docker-compose -f docker-compose.ssl.yml up -d
```

## Benefits of SSL Version

✅ **No external dependencies** (works offline)  
✅ **No tunnel software** required  
✅ **Stable HTTPS URLs** (no dynamic changes)  
✅ **Built-in SSL certificates** (automatic HTTPS)  
✅ **Local network only** (private and secure)  
✅ **Works with Stremio** (HTTPS requirement satisfied)

## Need Help?

- Check container logs: `docker-compose -f docker-compose.ssl.yml logs streamx`
- Verify services: `docker-compose -f docker-compose.ssl.yml ps`
- GitHub Issues: Report problems on the project page

Enjoy your enhanced Stremio experience with StreamX!
