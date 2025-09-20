package pipe

import (
	"sync"
	
	"github.com/gofiber/fiber/v2/log"
)

const (
	defaultChannelConcurrency = 100
)

type channelStage[R any] struct {
	fn          func(r *R, stopCh <-chan struct{}, outCh chan<- *R) error
	concurrency int
	reportError func(err error)
	stopped     <-chan struct{}
}

func (s *channelStage[R]) process(inCh <-chan *R, outCh chan<- *R) {
	defer close(outCh)

	log.Infof("Concurrency: Starting %d parallel workers for channel stage", s.concurrency)
	
	wg := &sync.WaitGroup{}
	for i := 0; i < s.concurrency; i++ {
		wg.Add(1)
		go func(workerID int) {
			defer wg.Done()
			processedCount := 0
			for r := range inCh {
				processedCount++
				err := s.fn(r, s.stopped, outCh)
				if err != nil {
					s.reportError(err)
					return
				}
			}
			if processedCount > 0 {
				log.Infof("Concurrency: Worker %d processed %d items", workerID, processedCount)
			}
		}(i)
	}
	wg.Wait()
	log.Infof("Concurrency: All %d channel workers completed", s.concurrency)
}

func (s *channelStage[R]) getBufSize() int {
	return 0
}
