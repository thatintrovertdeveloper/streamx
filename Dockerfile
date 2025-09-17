FROM golang:1.22-alpine AS build
WORKDIR /src

# Install wget for downloading certificates
RUN apk add --no-cache wget

COPY go.* .
RUN go mod download

COPY . .
RUN go build -o /bin/server -ldflags="-X 'main.version=$(cat VERSION.txt)'" /src/cmd/server/main.go

FROM alpine

# Install runtime dependencies
RUN apk add --no-cache ca-certificates wget curl

# Download local-ip.co SSL certificates
RUN mkdir -p /etc/ssl/local-ip-co
RUN wget -O /etc/ssl/local-ip-co/server.pem http://local-ip.co/cert/server.pem
RUN wget -O /etc/ssl/local-ip-co/server.key http://local-ip.co/cert/server.key
RUN wget -O /etc/ssl/local-ip-co/chain.pem http://local-ip.co/cert/chain.pem

# Copy application files
COPY --from=build /bin/server /bin/server
COPY --from=build /src/internal/static/logo.svg /bin/logo.svg

# Copy startup script
COPY start-streamx.sh /bin/start-streamx.sh
RUN chmod +x /bin/start-streamx.sh

# Expose both HTTP and HTTPS ports
EXPOSE 7000 7443

CMD ["/bin/start-streamx.sh"]
