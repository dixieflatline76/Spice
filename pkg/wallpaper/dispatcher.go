package wallpaper

import (
	"context"
	"sync"
	"time"

	"golang.org/x/time/rate"

	"github.com/dixieflatline76/Spice/v3/pkg/provider"
)

const maxPendingJobsPerProvider = 256

type providerFairQueue struct {
	slots  chan struct{}
	notify chan struct{}
	mu     sync.Mutex
	queues map[string][]DownloadJob
	rr     []string
}

func newProviderFairQueue(capacity int) *providerFairQueue {
	if capacity <= 0 {
		capacity = maxPendingJobsPerProvider
	}
	return &providerFairQueue{
		slots:  make(chan struct{}, capacity),
		notify: make(chan struct{}, 1),
		queues: make(map[string][]DownloadJob),
	}
}

func (pq *providerFairQueue) enqueue(dCtx context.Context, job DownloadJob) bool {
	if dCtx.Err() != nil || (job.Ctx != nil && job.Ctx.Err() != nil) {
		return false
	}
	var jobDone <-chan struct{}
	if job.Ctx != nil {
		jobDone = job.Ctx.Done()
	}
	select {
	case pq.slots <- struct{}{}:
	case <-dCtx.Done():
		return false
	case <-jobDone:
		return false
	}

	qid := job.Image.SourceQueryID
	pq.mu.Lock()
	if len(pq.queues[qid]) == 0 {
		pq.rr = append(pq.rr, qid)
	}
	pq.queues[qid] = append(pq.queues[qid], job)
	pq.mu.Unlock()

	select {
	case pq.notify <- struct{}{}:
	default:
	}
	return true
}

func (pq *providerFairQueue) dequeue(dCtx context.Context) (DownloadJob, bool) {
	for {
		select {
		case <-dCtx.Done():
			return DownloadJob{}, false
		case <-pq.notify:
		}

		pq.mu.Lock()
		if len(pq.rr) == 0 {
			pq.mu.Unlock()
			continue
		}
		qid := pq.rr[0]
		pq.rr = pq.rr[1:]
		qSlice := pq.queues[qid]
		job := qSlice[0]
		qSlice[0] = DownloadJob{}
		if len(qSlice) == 1 {
			delete(pq.queues, qid)
		} else {
			pq.queues[qid] = qSlice[1:]
			pq.rr = append(pq.rr, qid)
		}
		hasMore := len(pq.rr) > 0
		pq.mu.Unlock()

		<-pq.slots
		if hasMore {
			select {
			case pq.notify <- struct{}{}:
			default:
			}
		}
		return job, true
	}
}

func (pq *providerFairQueue) drain() {
	pq.mu.Lock()
	drained := 0
	for _, qSlice := range pq.queues {
		drained += len(qSlice)
	}
	if drained > 0 {
		pq.queues = make(map[string][]DownloadJob)
		pq.rr = pq.rr[:0]
	}
	pq.mu.Unlock()

	for i := 0; i < drained; i++ {
		<-pq.slots
	}
}

func waitLimiter(dCtx, jobCtx context.Context, lim *rate.Limiter) bool {
	if lim == nil {
		return true
	}
	res := lim.Reserve()
	delay := res.Delay()
	if delay <= 0 {
		return dCtx.Err() == nil && (jobCtx == nil || jobCtx.Err() == nil)
	}
	var jobDone <-chan struct{}
	if jobCtx != nil {
		jobDone = jobCtx.Done()
	}
	timer := time.NewTimer(delay)
	defer timer.Stop()
	select {
	case <-timer.C:
		return true
	case <-dCtx.Done():
		res.Cancel()
		return false
	case <-jobDone:
		res.Cancel()
		return false
	}
}

// Dispatcher manages heterogeneous jobs from different providers and natively
// prevents Head-Of-Line blocking starvation by pumping jobs through individual
// rate-limited goroutines with intra-provider per-query round-robin fairness.
type Dispatcher struct {
	ctx           context.Context
	globalJobChan chan<- DownloadJob

	apiLimiterFunc     func(provider.ImageProvider) *rate.Limiter
	processLimiterFunc func(provider.ImageProvider) *rate.Limiter
	throttleCheckFunc  func(provider.ImageProvider) bool

	mu        sync.Mutex
	providers map[string]*providerFairQueue
	wg        *sync.WaitGroup
}

// NewDispatcher initializes a Fair Queuing Dispatcher.
func NewDispatcher(
	ctx context.Context,
	outChan chan<- DownloadJob,
	apiLim func(provider.ImageProvider) *rate.Limiter,
	procLim func(provider.ImageProvider) *rate.Limiter,
	wg *sync.WaitGroup,
) *Dispatcher {
	return &Dispatcher{
		ctx:                ctx,
		globalJobChan:      outChan,
		apiLimiterFunc:     apiLim,
		processLimiterFunc: procLim,
		providers:          make(map[string]*providerFairQueue),
		wg:                 wg,
	}
}

// SetThrottleCheck registers an Engine-level cooldown predicate checked by each provider pump
// so queued jobs for a newly-throttled provider are drained immediately without occupying workers.
func (d *Dispatcher) SetThrottleCheck(fn func(provider.ImageProvider) bool) {
	d.mu.Lock()
	d.throttleCheckFunc = fn
	d.mu.Unlock()
}

func (d *Dispatcher) isProviderThrottled(pr provider.ImageProvider) bool {
	if pr == nil {
		return false
	}
	if tp, ok := pr.(provider.ThrottledProvider); ok && tp.IsThrottled() {
		return true
	}
	d.mu.Lock()
	fn := d.throttleCheckFunc
	d.mu.Unlock()
	return fn != nil && fn(pr)
}

// Submit enqueues a job into its provider-specific fair queue.
func (d *Dispatcher) Submit(job DownloadJob) bool {
	if job.Provider == nil {
		// No provider rules, dump straight into global pool
		var jobDone <-chan struct{}
		if job.Ctx != nil {
			jobDone = job.Ctx.Done()
		}
		select {
		case d.globalJobChan <- job:
			return true
		case <-d.ctx.Done():
			return false
		case <-jobDone:
			return false
		}
	}

	providerID := job.Provider.ID()

	d.mu.Lock()
	pq, exists := d.providers[providerID]
	if !exists {
		pq = newProviderFairQueue(maxPendingJobsPerProvider)
		d.providers[providerID] = pq
		d.wg.Add(1)
		go d.pump(job.Provider, pq)
	}
	d.mu.Unlock()

	return pq.enqueue(d.ctx, job)
}

// pump manages pacing and per-query round-robin fairness for exactly ONE provider.
func (d *Dispatcher) pump(pr provider.ImageProvider, pq *providerFairQueue) {
	defer d.wg.Done()

	var limiters []*rate.Limiter
	if d.apiLimiterFunc != nil {
		if lim := d.apiLimiterFunc(pr); lim != nil {
			limiters = append(limiters, lim)
		}
	}
	if d.processLimiterFunc != nil {
		if lim := d.processLimiterFunc(pr); lim != nil {
			limiters = append(limiters, lim)
		}
	}

	for {
		job, ok := pq.dequeue(d.ctx)
		if !ok {
			return
		}
		if job.Ctx != nil && job.Ctx.Err() != nil {
			continue
		}
		if d.isProviderThrottled(pr) {
			pq.drain()
			continue
		}

		aborted := false
		for _, lim := range limiters {
			if !waitLimiter(d.ctx, job.Ctx, lim) {
				if d.ctx.Err() != nil {
					return
				}
				aborted = true
				break
			}
			if d.isProviderThrottled(pr) {
				pq.drain()
				aborted = true
				break
			}
		}
		if aborted {
			continue
		}

		// Job is perfectly paced. Ready for instant generic execution.
		select {
		case d.globalJobChan <- job:
		case <-d.ctx.Done():
			return
		}
	}
}
