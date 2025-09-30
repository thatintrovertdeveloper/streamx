package services

import (
    "fmt"
    "sync"
    "time"

    "gitlab.com/dx616b/streamx/internal/database"
    log "gitlab.com/dx616b/streamx/internal/logging"
)

// ConversionWorkerService processes prioritized conversion_tasks and turns
// discovered episode entries into real torrent_cache entries (via EpisodeDiscoveryService).
type ConversionWorkerService struct {
    db         *database.Database
    discovery  *EpisodeDiscoveryService
    concurrency int
    pollInterval time.Duration

    stop chan struct{}
    wg   sync.WaitGroup
}

// NewConversionWorker creates a new service. concurrency=number of parallel jobs.
func NewConversionWorker(db *database.Database, discovery *EpisodeDiscoveryService, concurrency int, pollInterval time.Duration) *ConversionWorkerService {
    if pollInterval <= 0 {
        pollInterval = 5 * time.Second
    }
    if concurrency <= 0 {
        concurrency = 2
    }
    return &ConversionWorkerService{
        db:          db,
        discovery:   discovery,
        concurrency: concurrency,
        pollInterval: pollInterval,
        stop:        make(chan struct{}),
    }
}

// Start the background workers
func (cw *ConversionWorkerService) Start() {
    log.Debugf("ConversionWorker: Starting with concurrency=%d poll=%s", cw.concurrency, cw.pollInterval)
    sem := make(chan struct{}, cw.concurrency)

    cw.wg.Add(1)
    go func() {
        defer cw.wg.Done()
        for {
            select {
            case <-cw.stop:
                log.Debug("ConversionWorker: stop received")
                return
            default:
            }

            task, err := cw.db.ClaimNextConversionTask()
            if err != nil {
                log.Errorf("ConversionWorker: claim error: %v", err)
                time.Sleep(cw.pollInterval)
                continue
            }
            if task == nil {
                log.Debugf("ConversionWorker: No tasks available, sleeping for %s", cw.pollInterval)
                time.Sleep(cw.pollInterval)
                continue
            }

            sem <- struct{}{}
            cw.wg.Add(1)
            go func(t *database.ConversionTask) {
                defer cw.wg.Done()
                defer func() { <-sem }()

                log.Infof("ConversionWorker: processing task id=%d %s S%dE%d", t.ID, t.SeriesID, t.SeasonNumber, t.EpisodeNumber)

                // Execute conversion
                var procErr error
                if t.EpisodeNumber > 0 {
                    // Try to find episode data to pass through
                    eps, err := cw.db.GetDiscoveredEpisodes(t.SeriesID, t.SeasonNumber)
                    if err != nil {
                        log.Debugf("ConversionWorker: no discovered episodes for %s S%d: %v", t.SeriesID, t.SeasonNumber, err)
                        procErr = fmt.Errorf("no discovered episodes")
                    } else {
                        var epPtr *database.EpisodeDiscovery
                        for i := range eps {
                            if eps[i].EpisodeNumber == t.EpisodeNumber {
                                epPtr = &eps[i]
                                break
                            }
                        }
                        // Use discovery.forceRefreshEpisodeCache to refresh the specific episode
                        if err := cw.discovery.forceRefreshEpisodeCache(t.SeriesID, t.SeasonNumber, t.EpisodeNumber, epPtr); err != nil {
                            procErr = fmt.Errorf("force refresh failed: %w", err)
                        }
                    }
                } else {
                    // Season-level conversion
                    if err := cw.discovery.convertEpisodesToTorrentCache(t.SeriesID, t.SeasonNumber); err != nil {
                        procErr = fmt.Errorf("season conversion failed: %w", err)
                    }
                }

                if procErr == nil {
                    if err := cw.db.MarkConversionTaskDone(t.ID); err != nil {
                        log.Errorf("ConversionWorker: failed to mark task done %d: %v", t.ID, err)
                    } else {
                        log.Debugf("ConversionWorker: task %d done", t.ID)
                    }
                } else {
                    // schedule retry with exponential backoff (simple)
                    attempts := t.Attempts
                    if attempts > 6 {
                        attempts = 6
                    }
                    nextDelay := time.Duration(1<<uint(attempts)) * time.Minute
                    nextRun := time.Now().Add(nextDelay)
                    if err := cw.db.MarkConversionTaskFailed(t.ID, procErr.Error(), nextRun); err != nil {
                        log.Errorf("ConversionWorker: failed to mark task failed %d: %v", t.ID, err)
                    } else {
                        log.Warnf("ConversionWorker: task %d failed, will retry after %s: %v", t.ID, nextDelay, procErr)
                    }
                }
            }(task)
        }
    }()
}

// Stop stops the workers and waits for currently running jobs to finish
func (cw *ConversionWorkerService) Stop() {
    close(cw.stop)
    cw.wg.Wait()
    log.Debug("ConversionWorker: stopped")
}

// no local helpers


