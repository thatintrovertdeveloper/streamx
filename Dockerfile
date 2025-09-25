# Multi-stage build for web UI
FROM node:18-alpine AS web-build
WORKDIR /web

# Install dependencies (generates package-lock.json if missing)
COPY web-ui/package*.json ./
RUN npm install

# Copy source files and build
COPY web-ui/ ./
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
RUN go build -o /bin/server -ldflags="-X 'main.version=$(cat VERSION.txt)'" /src/cmd/server/main.go

FROM alpine

# Install runtime dependencies including cron and openssl for cert validation
RUN apk add --no-cache ca-certificates wget curl dcron openssl

# Ensure certificate directory exists; certificates will be refreshed at runtime by the Go server
RUN mkdir -p /etc/ssl/local-ip-co

# Copy application files
COPY --from=go-build /bin/server /bin/server

# Copy web UI assets from web-build stage
COPY --from=web-build /web/dist /bin/web-ui

# Copy logo for web UI
COPY --from=go-build /src/internal/static/logo.svg /bin/logo.svg

# Remove shell-based startup/renewal scripts; server handles cert refresh and startup
RUN rm -f /usr/local/bin/renew-certs.sh || true
RUN rm -f /bin/start-streamx.sh || true

# Set environment variable for web UI directory
ENV WEB_UI_DIR=/bin/web-ui

# Expose both HTTP and HTTPS ports
EXPOSE 7000 7443

# Start server directly (cert refresh and scheduling handled in Go)
CMD ["/bin/server"]
