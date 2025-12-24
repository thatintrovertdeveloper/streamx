# Multi-stage build for web UIs
FROM node:18-alpine AS web-build

# Build new web UI
WORKDIR /web-new
# Copy package files first for better layer caching
COPY web-ui-new/package.json ./
COPY web-ui-new/package-lock.json ./
RUN npm install
# Copy rest of the web UI source
COPY web-ui-new/ ./
RUN npm run build

FROM golang:1.23-alpine AS go-build
WORKDIR /src

# Install build dependencies
RUN apk add --no-cache wget

# Configure Go proxy with fallback: try proxy first, then direct if proxy fails
# This handles network issues gracefully
ENV GOPROXY=https://proxy.golang.org,direct
ENV GOSUMDB=sum.golang.org

COPY go.* .
RUN go mod download

# Copy only necessary source files
COPY cmd/ cmd/
COPY internal/ internal/
COPY VERSION.txt .

# Update dependencies
# go mod tidy may download test dependencies - if it fails due to network, 
# we can continue since go mod download already fetched main dependencies
RUN go mod tidy || (echo "Warning: go mod tidy failed (likely network issue), continuing..." && go mod verify)

RUN go build -o /bin/server -ldflags="-X 'main.version=$(cat VERSION.txt)'" ./cmd/server

FROM alpine

# Install runtime dependencies including cron, openssl for cert validation, and tzdata for timezone
RUN apk add --no-cache ca-certificates wget curl dcron openssl tzdata coreutils

# Set timezone to Europe/Tirana
ENV TZ=Europe/Tirana
RUN ln -sf /usr/share/zoneinfo/Europe/Tirana /etc/localtime && \
    echo "Europe/Tirana" > /etc/timezone

# Ensure certificate directory exists; certificates will be refreshed at runtime by the Go server
RUN mkdir -p /etc/ssl/local-ip-co

# Copy application files
COPY --from=go-build /bin/server /bin/server

# Copy web UI assets from web-build stage
COPY --from=web-build /web-new/dist /bin/web-ui-new

# Copy logo for web UI
COPY --from=go-build /src/internal/static/logo.svg /bin/logo.svg

# Set environment variables for web UI directories
ENV WEB_UI_NEW_DIR=/bin/web-ui-new

# Expose both HTTP and HTTPS ports
EXPOSE 7000 7443

# Start server directly (cert refresh and scheduling handled in Go)
CMD ["/bin/server"]
