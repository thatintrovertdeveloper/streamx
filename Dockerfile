# Multi-stage build for web UIs
FROM node:18-alpine AS web-build

# Build original web UI
WORKDIR /web
COPY web-ui/package*.json ./
RUN npm install
COPY web-ui/ ./
RUN npm run build

# Build new web UI
WORKDIR /web-new
COPY web-ui-new/package*.json ./
RUN npm install
COPY web-ui-new/ ./
RUN npm run build

FROM golang:1.22-alpine AS go-build
WORKDIR /src

# Install build dependencies for SQLite (requires CGO)
RUN apk add --no-cache wget gcc musl-dev

COPY go.* .
RUN go mod download

# Copy only necessary source files
COPY cmd/ cmd/
COPY internal/ internal/
COPY VERSION.txt .

# Update dependencies and build with CGO enabled for SQLite
RUN go mod tidy
ENV CGO_ENABLED=1
RUN go build -o /bin/server -ldflags="-X 'main.version=$(cat VERSION.txt)'" ./cmd/server

FROM alpine

# Install runtime dependencies including cron and openssl for cert validation
RUN apk add --no-cache ca-certificates wget curl dcron openssl

# Ensure certificate directory exists; certificates will be refreshed at runtime by the Go server
RUN mkdir -p /etc/ssl/local-ip-co

# Copy application files
COPY --from=go-build /bin/server /bin/server

# Copy web UI assets from web-build stage
COPY --from=web-build /web/dist /bin/web-ui
COPY --from=web-build /web-new/dist /bin/web-ui-new

# Copy logo for web UI
COPY --from=go-build /src/internal/static/logo.svg /bin/logo.svg

# Remove shell-based startup/renewal scripts; server handles cert refresh and startup
RUN rm -f /usr/local/bin/renew-certs.sh || true
RUN rm -f /bin/start-streamx.sh || true

# Set environment variables for web UI directories
ENV WEB_UI_DIR=/bin/web-ui
ENV WEB_UI_NEW_DIR=/bin/web-ui-new

# Expose both HTTP and HTTPS ports
EXPOSE 7000 7443

# Start server directly (cert refresh and scheduling handled in Go)
CMD ["/bin/server"]
