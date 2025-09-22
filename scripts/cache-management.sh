#!/bin/bash

# Cache Management Script for Stremio Prowlarr Addon
# This script provides utilities for managing the addon's cache
# Run this script INSIDE the container or use docker exec

set -e

# Configuration - detect if running inside container
if [ -f /.dockerenv ]; then
    # Running inside container
    BASE_URL="http://localhost:7000"
    CONTAINER_MODE=true
else
    # Running outside container
    CONTAINER_NAME="stremio-prowlarr-streamx-1"
    BASE_URL="http://localhost:7000"
    CONTAINER_MODE=false
fi

# Colors for output
RED='\033[0;31m'
GREEN='\033[0;32m'
YELLOW='\033[1;33m'
BLUE='\033[0;34m'
NC='\033[0m' # No Color

# Helper functions
log_info() {
    echo -e "${BLUE}[INFO]${NC} $1"
}

log_success() {
    echo -e "${GREEN}[SUCCESS]${NC} $1"
}

log_warning() {
    echo -e "${YELLOW}[WARNING]${NC} $1"
}

log_error() {
    echo -e "${RED}[ERROR]${NC} $1"
}

# Check if container is running (only when running outside container)
check_container() {
    if [ "$CONTAINER_MODE" = false ]; then
        if ! docker ps | grep -q "$CONTAINER_NAME"; then
            log_error "Container $CONTAINER_NAME is not running"
            exit 1
        fi
    fi
}

# Check cache integrity
check_integrity() {
    log_info "Checking cache integrity..."
    if [ "$CONTAINER_MODE" = true ]; then
        curl -s "$BASE_URL/debug/cache/integrity" | jq '.'
    else
        docker exec "$CONTAINER_NAME" curl -s "$BASE_URL/debug/cache/integrity" | jq '.'
    fi
}

# Sanitize cache
sanitize_cache() {
    log_info "Sanitizing cache (removing malformed entries)..."
    if [ "$CONTAINER_MODE" = true ]; then
        curl -s "$BASE_URL/debug/cache/sanitize" | jq '.'
    else
        docker exec "$CONTAINER_NAME" curl -s "$BASE_URL/debug/cache/sanitize" | jq '.'
    fi
}

# Clear specific cache type
clear_cache() {
    local cache_type=$1
    log_info "Clearing $cache_type cache..."
    if [ "$CONTAINER_MODE" = true ]; then
        curl -s "$BASE_URL/debug/cache/clear/$cache_type" | jq '.'
    else
        docker exec "$CONTAINER_NAME" curl -s "$BASE_URL/debug/cache/clear/$cache_type" | jq '.'
    fi
}

# Clean URL-encoded keys
clean_encoded_keys() {
    log_info "Cleaning URL-encoded metadata cache keys..."
    if [ "$CONTAINER_MODE" = true ]; then
        curl -s "$BASE_URL/debug/cache/clean-encoded-keys" | jq '.'
    else
        docker exec "$CONTAINER_NAME" curl -s "$BASE_URL/debug/cache/clean-encoded-keys" | jq '.'
    fi
}

# Show database debug info
show_debug() {
    log_info "Showing database debug information..."
    if [ "$CONTAINER_MODE" = true ]; then
        curl -s "$BASE_URL/debug/database" | jq '.'
    else
        docker exec "$CONTAINER_NAME" curl -s "$BASE_URL/debug/database" | jq '.'
    fi
}

# Clear all cache files (nuclear option)
clear_all_files() {
    log_warning "This will delete all cache files!"
    read -p "Are you sure? (y/N): " -n 1 -r
    echo
    if [[ $REPLY =~ ^[Yy]$ ]]; then
        log_info "Clearing all cache files..."
        if [ "$CONTAINER_MODE" = true ]; then
            rm -f /cache/streamx.db* && sync
            log_success "Cache files cleared. You may need to restart the addon."
        else
            docker exec "$CONTAINER_NAME" sh -c 'rm -f /cache/streamx.db* && sync'
            log_success "Cache files cleared. Restarting container..."
            docker restart "$CONTAINER_NAME"
            log_success "Container restarted"
        fi
    else
        log_info "Operation cancelled"
    fi
}

# Test series search
test_series_search() {
    local series_id=${1:-"tt32360916:1:1"}
    log_info "Testing series search for ID: $series_id"
    log_info "Making request to: $BASE_URL/stream/series/$series_id.json"
    
    # Make the request and capture logs
    if [ "$CONTAINER_MODE" = true ]; then
        curl -s "$BASE_URL/stream/series/$series_id.json" > /dev/null
        log_info "Request completed. Check addon logs for MetadataService/SeriesDebug messages."
    else
        curl -s "$BASE_URL/stream/series/$series_id.json" > /dev/null
        log_info "Checking recent logs for metadata service calls..."
        docker logs --since 1m "$CONTAINER_NAME" --tail 20 | grep -E "(MetadataService|SeriesDebug|SeriesDecision)" || log_warning "No relevant logs found"
    fi
}

# Show usage
show_usage() {
    echo "Cache Management Script for Stremio Prowlarr Addon"
    echo ""
    echo "Usage: $0 [COMMAND] [OPTIONS]"
    echo ""
    echo "Commands:"
    echo "  integrity              Check cache integrity"
    echo "  sanitize               Sanitize cache (remove malformed entries)"
    echo "  clear [TYPE]           Clear specific cache type (torrent|metadata|trakt|all)"
    echo "  clean-encoded          Clean URL-encoded metadata cache keys"
    echo "  debug                  Show database debug information"
    echo "  clear-files            Clear all cache files (nuclear option)"
    echo "  test-search [ID]       Test series search (default: tt32360916:1:1)"
    echo "  help                   Show this help message"
    echo ""
    echo "Usage Examples:"
    if [ "$CONTAINER_MODE" = true ]; then
        echo "  # Running inside container:"
        echo "  $0 integrity"
        echo "  $0 clear metadata"
        echo "  $0 test-search tt23055142:1:1"
    else
        echo "  # Running outside container:"
        echo "  $0 integrity"
        echo "  $0 clear metadata"
        echo "  $0 test-search tt23055142:1:1"
        echo ""
        echo "  # Or run inside container:"
        echo "  docker exec -it $CONTAINER_NAME /scripts/cache-management.sh integrity"
    fi
}

# Main script logic
main() {
    check_container
    
    case "${1:-help}" in
        "integrity")
            check_integrity
            ;;
        "sanitize")
            sanitize_cache
            ;;
        "clear")
            if [ -z "$2" ]; then
                log_error "Cache type required. Use: torrent, metadata, trakt, or all"
                exit 1
            fi
            clear_cache "$2"
            ;;
        "clean-encoded")
            clean_encoded_keys
            ;;
        "debug")
            show_debug
            ;;
        "clear-files")
            clear_all_files
            ;;
        "test-search")
            test_series_search "$2"
            ;;
        "help"|*)
            show_usage
            ;;
    esac
}

# Run main function with all arguments
main "$@"
