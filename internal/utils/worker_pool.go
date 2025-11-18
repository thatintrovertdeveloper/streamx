package utils

import (
	"context"
	"fmt"
	"sync"
	"time"

	log "gitlab.com/dx616b/streamx/internal/logging"
)

// Job represents a task to be executed by a worker
type Job interface {
	Execute() error
	GetID() string
}

// Result represents the result of a job execution
type Result struct {
	JobID string
	Error error
	Data  interface{}
}

// WorkerPool manages a pool of workers for background task processing
type WorkerPool struct {
	workers        int
	jobQueue       chan Job
	resultChan     chan Result
	ctx            context.Context
	cancel         context.CancelFunc
	wg             sync.WaitGroup
	mu             sync.RWMutex
	isRunning      bool
	jobCount       int64
	completedCount int64
	errorCount     int64
}

// NewWorkerPool creates a new worker pool with the specified number of workers
func NewWorkerPool(workers int, queueSize int) *WorkerPool {
	log.Infof("utils.NewWorkerPool: workers=%d, queueSize=%d", workers, queueSize)
	if workers <= 0 {
		workers = 1
	}
	if queueSize <= 0 {
		queueSize = 100
	}

	ctx, cancel := context.WithCancel(context.Background())

	return &WorkerPool{
		workers:    workers,
		jobQueue:   make(chan Job, queueSize),
		resultChan: make(chan Result, queueSize),
		ctx:        ctx,
		cancel:     cancel,
	}
}

// Start starts the worker pool
func (wp *WorkerPool) Start() {
	wp.mu.Lock()
	defer wp.mu.Unlock()

	if wp.isRunning {
		log.Warn("WorkerPool: Already running")
		return
	}

	wp.isRunning = true
	log.Infof("WorkerPool: Starting %d workers", wp.workers)

	// Start workers
	for i := 0; i < wp.workers; i++ {
		wp.wg.Add(1)
		go wp.worker(i)
	}

	// Start result processor
	wp.wg.Add(1)
	go wp.resultProcessor()
}

// Stop stops the worker pool gracefully
func (wp *WorkerPool) Stop() {
	wp.mu.Lock()
	defer wp.mu.Unlock()

	if !wp.isRunning {
		return
	}

	log.Info("WorkerPool: Stopping worker pool")
	wp.cancel()
	close(wp.jobQueue)
	close(wp.resultChan)
	wp.wg.Wait()
	wp.isRunning = false
	log.Info("WorkerPool: Stopped")
}

// SubmitJob submits a job to the worker pool
func (wp *WorkerPool) SubmitJob(job Job) error {
	wp.mu.RLock()
	defer wp.mu.RUnlock()

	if !wp.isRunning {
		return ErrWorkerPoolStopped
	}

	select {
	case wp.jobQueue <- job:
		wp.mu.Lock()
		wp.jobCount++
		wp.mu.Unlock()
		return nil
	case <-wp.ctx.Done():
		return ErrWorkerPoolStopped
	default:
		return ErrJobQueueFull
	}
}

// SubmitJobWithTimeout submits a job with a timeout
func (wp *WorkerPool) SubmitJobWithTimeout(job Job, timeout time.Duration) error {
	wp.mu.RLock()
	defer wp.mu.RUnlock()

	if !wp.isRunning {
		return ErrWorkerPoolStopped
	}

	select {
	case wp.jobQueue <- job:
		wp.mu.Lock()
		wp.jobCount++
		wp.mu.Unlock()
		return nil
	case <-time.After(timeout):
		return ErrJobSubmissionTimeout
	case <-wp.ctx.Done():
		return ErrWorkerPoolStopped
	}
}

// GetStats returns worker pool statistics
func (wp *WorkerPool) GetStats() map[string]interface{} {
	wp.mu.RLock()
	defer wp.mu.RUnlock()

	return map[string]interface{}{
		"workers":        wp.workers,
		"is_running":     wp.isRunning,
		"queue_size":     len(wp.jobQueue),
		"queue_capacity": cap(wp.jobQueue),
		"jobs_submitted": wp.jobCount,
		"jobs_completed": wp.completedCount,
		"jobs_failed":    wp.errorCount,
		"success_rate":   wp.getSuccessRate(),
	}
}

// worker processes jobs from the job queue
func (wp *WorkerPool) worker(id int) {
	defer wp.wg.Done()

	log.Debugf("WorkerPool: Worker %d started", id)

	for {
		select {
		case job, ok := <-wp.jobQueue:
			if !ok {
				log.Debugf("WorkerPool: Worker %d stopping (queue closed)", id)
				return
			}

			wp.processJob(job)

		case <-wp.ctx.Done():
			log.Debugf("WorkerPool: Worker %d stopping (context cancelled)", id)
			return
		}
	}
}

// processJob executes a job and sends the result
func (wp *WorkerPool) processJob(job Job) {
	startTime := time.Now()

	result := Result{
		JobID: job.GetID(),
	}

	// Add panic recovery to catch any panics in job execution
	defer func() {
		if r := recover(); r != nil {
			result.Error = fmt.Errorf("panic: %v", r)
			wp.mu.Lock()
			wp.errorCount++
			wp.mu.Unlock()
			log.Errorf("WorkerPool: Job %s panicked: %v", job.GetID(), r)
		}
	}()

	log.Infof("WorkerPool: Starting job %s", job.GetID())

	// Execute the job
	if err := job.Execute(); err != nil {
		result.Error = err
		wp.mu.Lock()
		wp.errorCount++
		wp.mu.Unlock()
		log.Errorf("WorkerPool: Job %s failed: %v", job.GetID(), err)
	} else {
		wp.mu.Lock()
		wp.completedCount++
		wp.mu.Unlock()
		log.Infof("WorkerPool: Job %s completed successfully in %v", job.GetID(), time.Since(startTime))
	}

	// Send result
	select {
	case wp.resultChan <- result:
	case <-wp.ctx.Done():
		return
	}
}

// resultProcessor processes results from workers
func (wp *WorkerPool) resultProcessor() {
	defer wp.wg.Done()

	log.Debug("WorkerPool: Result processor started")

	for {
		select {
		case result, ok := <-wp.resultChan:
			if !ok {
				log.Debug("WorkerPool: Result processor stopping (channel closed)")
				return
			}

			// Process result (could be extended to call callbacks, etc.)
			if result.Error != nil {
				log.Debugf("WorkerPool: Job %s failed: %v", result.JobID, result.Error)
			} else {
				log.Debugf("WorkerPool: Job %s completed successfully", result.JobID)
			}

		case <-wp.ctx.Done():
			log.Debug("WorkerPool: Result processor stopping (context cancelled)")
			return
		}
	}
}

// getSuccessRate calculates the success rate of completed jobs
func (wp *WorkerPool) getSuccessRate() float64 {
	if wp.completedCount+wp.errorCount == 0 {
		return 0.0
	}
	return float64(wp.completedCount) / float64(wp.completedCount+wp.errorCount) * 100.0
}

// Errors
var (
	ErrWorkerPoolStopped    = fmt.Errorf("worker pool is stopped")
	ErrJobQueueFull         = fmt.Errorf("job queue is full")
	ErrJobSubmissionTimeout = fmt.Errorf("job submission timeout")
)

// SimpleJob is a basic implementation of the Job interface
type SimpleJob struct {
	ID   string
	Task func() error
	Data interface{}
}

func (j *SimpleJob) Execute() error {
	return j.Task()
}

func (j *SimpleJob) GetID() string {
	return j.ID
}

// NewSimpleJob creates a new simple job
func NewSimpleJob(id string, task func() error, data interface{}) *SimpleJob {
	return &SimpleJob{
		ID:   id,
		Task: task,
		Data: data,
	}
}
