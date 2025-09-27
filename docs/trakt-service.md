# Trakt integration — technical summary

This document explains how Trakt is used in the codebase, what components exist, when they run, and how Trakt data flows into discovery and caching.

## Components
- `internal/trakt` (client): a thin REST wrapper around Trakt.tv using `resty`. It sets headers (`trakt-api-key`, `trakt-api-version`, `User-Agent`) and exposes methods to fetch trending/popular lists and item lookups.
- `internal/trakt/cache.go` (memory cache): a small freecache-backed cache for quick reads inside a process (short TTL style for in-memory responses).
- `internal/database/trakt_cache.go` (SQLite-backed cache): persistent cache used by services when configured; keeps trakt lists forever and refreshes only if older than `refreshThreshold` (48h).
- `internal/services/trakt_service.go` (service): orchestrates usage of Trakt client/cache and integrates with other services (episode discovery, prowlarr, cache optimization, cinemeta).

## Purpose
- Provide authoritative, user- or global-interest sources (trending, popular, watchlist) as seeds for proactive discovery.
- Provide canonical IDs (IMDB/TMDB) and titles used to map indexer results to known series.

## When it's triggered
- Manual/Config: `addon.SetTraktAPIKey` creates `Trakt` and `TraktCache` instances when an API key is configured.
- On-demand: handlers or services ask the `TraktCache` for trending/popular shows; cache will fetch from Trakt when stale.
- Proactive discovery: `EpisodeDiscoveryService.StartProactiveDiscovery` calls into Trakt (via `TraktCache`) to get trending/popular shows and schedules discovery for those shows.

## How discovery uses Trakt data
- Trakt provides lists of candidate shows (IMDB IDs / slugs). Episode discovery consumes those lists to build `ProactiveShow` queues (priority: trending/popular/watchlist).
- Discovery uses the Trakt-provided identifiers to resolve series names (via CineMeta fallback) and to seed season-wide searches against Prowlarr.

## Caching & TTLs
- In-memory cache (`internal/trakt/cache.go`) for fast repeated calls in-process.
- SQLite-backed `TraktCache` persists lists; refresh threshold is 48 hours by default to avoid frequent API calls.

## Practical notes / recommendations
- Trakt should be treated as a prioritization signal (do not auto-convert every discovered series into `torrent_cache`).
- Use Trakt watchlist/watch-related endpoints to prioritize conversions (watchlist → high priority conversion).
- Keep Trakt cache TTLs configurable for admins who want more/less frequent refreshes.

## Primary call sites
- `EpisodeDiscoveryService.runProactiveDiscovery` — builds proactive queues from Trakt lists.
- `addon.SetTraktAPIKey` — initializes Trakt client + DB cache and propagates to services.

If you want, I can produce a short sequence diagram (Markdown/ASCII) showing: Addon -> TraktCache -> EpisodeDiscovery -> Prowlarr -> DB/torrent_cache.



