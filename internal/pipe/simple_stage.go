package pipe

import (
	"sync"
	
	"github.com/gofiber/fiber/v2/log"
)

type simpleStage[R any] struct {
	fn          func(r *R) ([]*R, error)
	concurrency int
	reportError func(err error)
	stopped     <-chan struct{}
}

type SimpleStageOption[R any] func(p *simpleStage[R])

func Concurrency[R any](concurrency int) SimpleStageOption[R] {
	return func(p *simpleStage[R]) {
		p.concurrency = concurrency
	}
}

func (s *simpleStage[R]) process(inCh <-chan *R, outCh chan<- *R) {
	defer close(outCh)

	log.Infof("Concurrency: Starting %d parallel workers for simple stage", s.concurrency)

	wg := &sync.WaitGroup{}
	for i := 0; i < s.concurrency; i++ {
		wg.Add(1)
		go func(workerID int) {
			defer wg.Done()
			processedCount := 0
			for r := range inCh {
				processedCount++
				outs, err := s.fn(r)
				if err != nil {
					s.reportError(err)
					return
				} else {
					SendRecords(outs, outCh, s.stopped)
				}
			}
			if processedCount > 0 {
				log.Infof("Concurrency: Worker %d processed %d items", workerID, processedCount)
			}
		}(i)
	}
	wg.Wait()
	log.Infof("Concurrency: All %d simple workers completed", s.concurrency)
}

func (s *simpleStage[R]) getBufSize() int {
	return 0
}
