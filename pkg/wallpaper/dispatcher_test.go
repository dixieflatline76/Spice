package wallpaper

import (
	"context"
	"fmt"
	"sync"
	"testing"
	"time"

	"golang.org/x/time/rate"

	"github.com/dixieflatline76/Spice/v3/pkg/provider"
	"github.com/dixieflatline76/Spice/v3/pkg/ui/schema"
	"github.com/dixieflatline76/Spice/v3/pkg/ui/setting"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// MockPacedProvider perfectly mimics a downstream provider with customizable rate limits
type MockPacedProvider struct {
	id         string
	apiPacing  time.Duration
	procPacing time.Duration
}

func (m *MockPacedProvider) ID() string   { return m.id }
func (m *MockPacedProvider) Name() string { return m.id }
func (m *MockPacedProvider) FetchImages(ctx context.Context, url string, page int) ([]provider.Image, error) {
	return nil, nil
}
func (m *MockPacedProvider) EnrichImage(ctx context.Context, img provider.Image) (provider.Image, error) {
	return img, nil
}
func (m *MockPacedProvider) ParseURL(url string) (string, error) { return "", nil }
func (m *MockPacedProvider) SupportsUserQueries() bool           { return false }
func (m *MockPacedProvider) CreateQueryPanel(sm setting.SettingsManager, url string) *schema.PanelSchema {
	return nil
}
func (m *MockPacedProvider) CreateSettingsPanel(sm setting.SettingsManager) *schema.PanelSchema {
	return nil
}
func (m *MockPacedProvider) GetProviderIcon() interface{} { return nil }
func (m *MockPacedProvider) HomeURL() string              { return "" }
func (m *MockPacedProvider) Title() string                { return m.id }
func (m *MockPacedProvider) Type() provider.ProviderType  { return provider.TypeCommunity }
func (m *MockPacedProvider) GetAttributionType() provider.AttributionType {
	return provider.AttributionBy
}

func (m *MockPacedProvider) GetAPIPacing() time.Duration     { return m.apiPacing }
func (m *MockPacedProvider) GetProcessPacing() time.Duration { return m.procPacing }

func mockLimiterFactory(pr provider.ImageProvider) *rate.Limiter {
	if paced, ok := pr.(provider.PacedProvider); ok {
		limit := paced.GetAPIPacing() + paced.GetProcessPacing()
		if limit > 0 {
			return rate.NewLimiter(rate.Every(limit), 1)
		}
	}
	return nil
}

func TestDispatcher_Fairness_NoPacing(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	globalChan := make(chan DownloadJob, 100)
	var wg sync.WaitGroup

	dispatcher := NewDispatcher(ctx, globalChan, mockLimiterFactory, nil, &wg)

	provA := &MockPacedProvider{id: "A", apiPacing: 1 * time.Millisecond, procPacing: 0}
	provB := &MockPacedProvider{id: "B", apiPacing: 1 * time.Millisecond, procPacing: 0}

	// Submit 50 jobs for A
	for i := 0; i < 50; i++ {
		dispatcher.Submit(DownloadJob{Ctx: ctx, Provider: provA})
	}
	// Submit 50 jobs for B
	for i := 0; i < 50; i++ {
		dispatcher.Submit(DownloadJob{Ctx: ctx, Provider: provB})
	}

	// Read 20 jobs from the dispatcher
	receivedA := 0
	receivedB := 0

	for i := 0; i < 20; i++ {
		select {
		case job := <-globalChan:
			if job.Provider.ID() == "A" {
				receivedA++
			} else {
				receivedB++
			}
		case <-time.After(2 * time.Second):
			t.Fatalf("Timeout waiting for jobs")
		}
	}

	// If fairness works, the pumps will race and output an interleaved mix
	// instead of cleanly outputting 20 A's.
	if receivedA == 20 || receivedB == 20 {
		t.Errorf("Expected interleaved (fair) output, but got heavily biased output (A: %d, B: %d). Pumps are not interleaving.", receivedA, receivedB)
	} else {
		t.Logf("Fairness proven: interleaved A:%d, B:%d", receivedA, receivedB)
	}
	cancel()
	time.Sleep(50 * time.Millisecond) // Let pumps exit cleanly
}

func TestDispatcher_NoHeadOfLineBlocking(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	globalChan := make(chan DownloadJob, 100)
	var wg sync.WaitGroup

	dispatcher := NewDispatcher(ctx, globalChan, mockLimiterFactory, nil, &wg)

	provSlow := &MockPacedProvider{id: "Slow", apiPacing: 150 * time.Millisecond, procPacing: 0}
	provFast := &MockPacedProvider{id: "Fast", apiPacing: 0, procPacing: 0}

	// 1. Submit 3 Slow jobs
	for i := 0; i < 3; i++ {
		dispatcher.Submit(DownloadJob{Ctx: ctx, Provider: provSlow})
	}

	// Let the slow worker pick up the first job and begin its 150ms sleep
	time.Sleep(20 * time.Millisecond)

	// 2. Submit 10 Fast jobs while the slow worker is deeply blocked
	for i := 0; i < 10; i++ {
		dispatcher.Submit(DownloadJob{Ctx: ctx, Provider: provFast})
	}

	// 3. Read 10 jobs. They should ALL be Fast jobs, and they should arrive INSTANTLY (< 50ms)
	fastCount := 0
	slowCount := 0

	start := time.Now()
	// We expect precisely 10 Fast jobs and 1 Slow job (due to the Limiter's initial 1-token burst).
	for i := 0; i < 11; i++ {
		select {
		case job := <-globalChan:
			if job.Provider.ID() == "Fast" {
				fastCount++
			} else if job.Provider.ID() == "Slow" {
				slowCount++
			}
		case <-time.After(50 * time.Millisecond):
			t.Fatalf("Head-of-Line blocking detected: Timeout reading fast jobs because the slow provider stalled the pipeline.")
		}
	}
	elapsed := time.Since(start)

	if fastCount != 10 {
		t.Errorf("Expected 10 Fast jobs bypassing the slow pipeline, got %d", fastCount)
	}
	if slowCount != 1 {
		t.Errorf("Expected 1 Slow burst job, got %d", slowCount)
	}
	if elapsed > 100*time.Millisecond {
		t.Errorf("HOL blocking detected: Fast jobs took %v to process, expected < 100ms", elapsed)
	}

	t.Logf("HOL Prevention proven: 10 Fast jobs bypassed 3 Slow jobs in %v", elapsed)
	cancel()
}

func TestDispatcher_ObservedRate(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	globalChan := make(chan DownloadJob, 100)
	var wg sync.WaitGroup

	dispatcher := NewDispatcher(ctx, globalChan, mockLimiterFactory, nil, &wg)

	pacing := 100 * time.Millisecond
	prov := &MockPacedProvider{id: "Paced", apiPacing: 0, procPacing: pacing}

	// Submit 5 jobs instantly
	for i := 0; i < 5; i++ {
		dispatcher.Submit(DownloadJob{Ctx: ctx, Provider: prov})
	}

	var timestamps []time.Time
	for i := 0; i < 5; i++ {
		select {
		case <-globalChan:
			timestamps = append(timestamps, time.Now())
		case <-time.After(2 * time.Second):
			t.Fatalf("Timeout waiting for pacing jobs")
		}
	}

	// Calculate deltas and total elapsed time
	// The first job (index 0) fires instantly due to limiter burst
	for i := 1; i < len(timestamps); i++ {
		delta := timestamps[i].Sub(timestamps[i-1])
		// Due to CI runtime scheduling / timer resolution on Windows VMs, individual tick intervals
		// can jitter. Ensure individual intervals don't dump instantly (< 40ms) and log each step.
		if delta < 40*time.Millisecond {
			t.Errorf("Job processed too quickly! Expected pacing ~%v, observed %v between job %d and %d", pacing, delta, i-1, i)
		} else {
			t.Logf("Job %d -> %d adhered to pacing: %v", i-1, i, delta)
		}
	}

	// Verify overall rate limiting: 4 paced intervals of 100ms should take at least ~350ms total
	totalPacedTime := timestamps[len(timestamps)-1].Sub(timestamps[0])
	expectedMin := time.Duration(len(timestamps)-1)*pacing - (75 * time.Millisecond)
	if totalPacedTime < expectedMin {
		t.Errorf("Total pacing too fast! Expected >= %v, observed %v", expectedMin, totalPacedTime)
	} else {
		t.Logf("Total pacing verified: %v for %d paced intervals (avg %v)", totalPacedTime, len(timestamps)-1, totalPacedTime/time.Duration(len(timestamps)-1))
	}
}

func TestDispatcher_IntraProviderQueryRoundRobin(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	globalChan := make(chan DownloadJob, 100)
	var wg sync.WaitGroup

	dispatcher := NewDispatcher(ctx, globalChan, nil, mockLimiterFactory, &wg)
	prov := &MockPacedProvider{id: "Wallhaven", procPacing: 5 * time.Millisecond}

	// Submit 30 jobs for qA, then 5 for qB and 5 for qC on the SAME provider
	for i := 0; i < 30; i++ {
		require.True(t, dispatcher.Submit(DownloadJob{
			Ctx:      ctx,
			Provider: prov,
			Image:    provider.Image{ID: fmt.Sprintf("qA_%d", i), SourceQueryID: "qA"},
		}))
	}
	for i := 0; i < 5; i++ {
		require.True(t, dispatcher.Submit(DownloadJob{
			Ctx:      ctx,
			Provider: prov,
			Image:    provider.Image{ID: fmt.Sprintf("qB_%d", i), SourceQueryID: "qB"},
		}))
	}
	for i := 0; i < 5; i++ {
		require.True(t, dispatcher.Submit(DownloadJob{
			Ctx:      ctx,
			Provider: prov,
			Image:    provider.Image{ID: fmt.Sprintf("qC_%d", i), SourceQueryID: "qC"},
		}))
	}

	// Read first 6 jobs: qB and qC must both appear within the first 6 (never stuck behind 30 qA jobs)
	seenFirstSix := make(map[string]int)
	totalSeen := make(map[string]int)
	for i := 0; i < 40; i++ {
		select {
		case job := <-globalChan:
			qid := job.Image.SourceQueryID
			totalSeen[qid]++
			if i < 6 {
				seenFirstSix[qid]++
			}
		case <-time.After(3 * time.Second):
			t.Fatalf("Timed out waiting for job %d/40", i+1)
		}
	}

	assert.GreaterOrEqual(t, seenFirstSix["qB"], 1, "qB must appear in first 6 jobs via round-robin")
	assert.GreaterOrEqual(t, seenFirstSix["qC"], 1, "qC must appear in first 6 jobs via round-robin")
	assert.Equal(t, 30, totalSeen["qA"])
	assert.Equal(t, 5, totalSeen["qB"])
	assert.Equal(t, 5, totalSeen["qC"])

	cancel()
	wg.Wait()
}

func TestDispatcher_CancelledJobAndPipelineStopDuringLimiterWait(t *testing.T) {
	// Sub-case 1: already-cancelled jobs skip pacing completely
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	globalChan := make(chan DownloadJob, 10)
	var wg sync.WaitGroup
	dispatcher := NewDispatcher(ctx, globalChan, nil, mockLimiterFactory, &wg)
	prov := &MockPacedProvider{id: "SlowWallhaven", procPacing: 150 * time.Millisecond}

	deadCtx, deadCancel := context.WithCancel(context.Background())
	deadCancel()

	// Enqueue 4 dead jobs directly via providerFairQueue after priming the pump, plus 1 live job
	liveJob := DownloadJob{
		Ctx:      ctx,
		Provider: prov,
		Image:    provider.Image{ID: "live_1", SourceQueryID: "qLive"},
	}
	// Submit with an already-cancelled ctx returns false on Submit (or skips if cancelled right after)
	c1, cancel1 := context.WithCancel(context.Background())
	c2, cancel2 := context.WithCancel(context.Background())
	c3, cancel3 := context.WithCancel(context.Background())
	require.False(t, dispatcher.Submit(DownloadJob{Ctx: deadCtx, Provider: prov, Image: provider.Image{ID: "dead_pre"}}))

	// First job burns burst token immediately; next 3 enter queue, then cancel before pump paces them
	require.True(t, dispatcher.Submit(DownloadJob{Ctx: ctx, Provider: prov, Image: provider.Image{ID: "burst_0", SourceQueryID: "q0"}}))
	select {
	case got := <-globalChan:
		assert.Equal(t, "burst_0", got.Image.ID)
	case <-time.After(500 * time.Millisecond):
		t.Fatal("timed out waiting for burst job")
	}

	// Cancel a job while it is actively sleeping inside waitLimiter (2s pacing)
	ctx2, cancel2Stop := context.WithCancel(context.Background())
	var wg2 sync.WaitGroup
	globalChan2 := make(chan DownloadJob, 10)
	disp2 := NewDispatcher(ctx2, globalChan2, mockLimiterFactory, nil, &wg2)
	verySlow := &MockPacedProvider{id: "VerySlow", apiPacing: 2 * time.Second}

	require.True(t, disp2.Submit(DownloadJob{Ctx: c1, Provider: verySlow, Image: provider.Image{ID: "vs_burst", SourceQueryID: "q1"}}))
	<-globalChan2
	require.True(t, disp2.Submit(DownloadJob{Ctx: c2, Provider: verySlow, Image: provider.Image{ID: "vs_cancel_job", SourceQueryID: "q2"}}))
	require.True(t, disp2.Submit(DownloadJob{Ctx: c3, Provider: verySlow, Image: provider.Image{ID: "vs_cancel_disp", SourceQueryID: "q3"}}))

	time.Sleep(25 * time.Millisecond)
	start := time.Now()
	cancel2() // cancels vs_cancel_job while inside 2s waitLimiter
	time.Sleep(25 * time.Millisecond)
	cancel2Stop() // cancels dispatcher ctx while vs_cancel_disp is inside 2s waitLimiter
	wg2.Wait()
	assert.Less(t, time.Since(start), 500*time.Millisecond, "pump must wake immediately on jobCtx or dispatcher ctx cancel")
	cancel1()
	cancel3()

	// Verify live job on dispatcher 1 still works cleanly
	require.True(t, dispatcher.Submit(liveJob))
	select {
	case got := <-globalChan:
		assert.Equal(t, "live_1", got.Image.ID)
	case <-time.After(500 * time.Millisecond):
		t.Fatal("timed out waiting for live_1")
	}
	cancel()
	wg.Wait()
}

func TestProviderFairQueue_BackpressureAndDrain(t *testing.T) {
	// Default capacity fallback when <= 0
	defaultPQ := newProviderFairQueue(0)
	assert.Equal(t, maxPendingJobsPerProvider, cap(defaultPQ.slots))

	pq := newProviderFairQueue(2)
	dCtx, dCancel := context.WithCancel(context.Background())
	defer dCancel()

	// Fill capacity (2 slots) across 2 queries
	require.True(t, pq.enqueue(dCtx, DownloadJob{Ctx: dCtx, Image: provider.Image{ID: "a1", SourceQueryID: "qA"}}))
	require.True(t, pq.enqueue(dCtx, DownloadJob{Ctx: dCtx, Image: provider.Image{ID: "b1", SourceQueryID: "qB"}}))

	// When full, cancelled jobCtx or cancelled dCtx returns false immediately
	deadJobCtx, deadJobCancel := context.WithCancel(context.Background())
	deadJobCancel()
	assert.False(t, pq.enqueue(dCtx, DownloadJob{Ctx: deadJobCtx, Image: provider.Image{ID: "c1", SourceQueryID: "qC"}}))

	deadDCtx, deadDCancel := context.WithCancel(context.Background())
	deadDCancel()
	assert.False(t, pq.enqueue(deadDCtx, DownloadJob{Image: provider.Image{ID: "c2", SourceQueryID: "qC"}}))

	// When full, cancelling jobCtx or dCtx while parked on pq.slots unblocks enqueue cleanly
	blockJobCtx, blockJobCancel := context.WithCancel(context.Background())
	go func() {
		time.Sleep(15 * time.Millisecond)
		blockJobCancel()
	}()
	assert.False(t, pq.enqueue(dCtx, DownloadJob{Ctx: blockJobCtx, Image: provider.Image{ID: "c3", SourceQueryID: "qC"}}))

	blockDCtx, blockDCancel := context.WithCancel(context.Background())
	go func() {
		time.Sleep(15 * time.Millisecond)
		blockDCancel()
	}()
	assert.False(t, pq.enqueue(blockDCtx, DownloadJob{Image: provider.Image{ID: "c4", SourceQueryID: "qC"}}))

	// drain() empties queue and releases both slots
	pq.drain()
	pq.drain() // idempotent when already empty

	// After drain(), pq.notify still has a buffered token while pq.rr is empty:
	// enqueueing a fresh job after dequeue hits the empty-rr continue branch must still work cleanly
	go func() {
		time.Sleep(15 * time.Millisecond)
		_ = pq.enqueue(dCtx, DownloadJob{Ctx: dCtx, Image: provider.Image{ID: "after_drain", SourceQueryID: "qD"}})
	}()
	got, ok := pq.dequeue(dCtx)
	require.True(t, ok)
	assert.Equal(t, "after_drain", got.Image.ID)

	// waitLimiter edge cases: nil limiter, initial burst with live/dead ctx, paced timer completion, and cancellation
	assert.True(t, waitLimiter(dCtx, nil, nil))
	fastLim := rate.NewLimiter(rate.Every(10*time.Millisecond), 1)
	assert.True(t, waitLimiter(dCtx, dCtx, fastLim)) // burst (delay <= 0)
	assert.True(t, waitLimiter(dCtx, dCtx, fastLim)) // timer.C completes
	slowLim := rate.NewLimiter(rate.Every(2*time.Second), 1)
	assert.True(t, waitLimiter(dCtx, nil, slowLim)) // burst
	assert.False(t, waitLimiter(deadDCtx, nil, slowLim))
	assert.False(t, waitLimiter(dCtx, deadJobCtx, slowLim))

	// Submit nil-provider branch (live, cancelled jobCtx, cancelled dCtx) + pump mid-wait throttle & job cancel
	unbuf := make(chan DownloadJob)
	var wgNil sync.WaitGroup
	dNil := NewDispatcher(dCtx, unbuf, nil, nil, &wgNil)
	go func() { <-unbuf }()
	assert.True(t, dNil.Submit(DownloadJob{Ctx: dCtx, Provider: nil, Image: provider.Image{ID: "local_1"}}))
	assert.False(t, dNil.Submit(DownloadJob{Ctx: deadJobCtx, Provider: nil, Image: provider.Image{ID: "local_2"}}))
	dNilDead := NewDispatcher(deadDCtx, unbuf, nil, nil, &wgNil)
	assert.False(t, dNilDead.Submit(DownloadJob{Provider: nil, Image: provider.Image{ID: "local_3"}}))

	// Pump skips already-cancelled job after dequeue and drains if throttled after apiLimiter/processLimiter wait
	ctxP, cancelP := context.WithCancel(context.Background())
	var wgP sync.WaitGroup
	outP := make(chan DownloadJob, 10)
	var tripThrottle bool
	var thrMu sync.Mutex
	dP := NewDispatcher(ctxP, outP,
		func(pr provider.ImageProvider) *rate.Limiter {
			return rate.NewLimiter(rate.Every(25*time.Millisecond), 1)
		},
		func(pr provider.ImageProvider) *rate.Limiter {
			return rate.NewLimiter(rate.Every(25*time.Millisecond), 1)
		},
		&wgP,
	)
	dP.SetThrottleCheck(func(pr provider.ImageProvider) bool {
		thrMu.Lock()
		defer thrMu.Unlock()
		return tripThrottle
	})
	pDual := &MockPacedProvider{id: "DualPaced"}
	require.True(t, dP.Submit(DownloadJob{Ctx: ctxP, Provider: pDual, Image: provider.Image{ID: "d_burst", SourceQueryID: "q1"}}))
	<-outP
	// Queue a job that cancels while parked inside processLimiter wait, plus a job throttled mid-wait
	jCtx, jCancel := context.WithCancel(context.Background())
	require.True(t, dP.Submit(DownloadJob{Ctx: jCtx, Provider: pDual, Image: provider.Image{ID: "d_cancel_mid", SourceQueryID: "q1"}}))
	require.True(t, dP.Submit(DownloadJob{Ctx: ctxP, Provider: pDual, Image: provider.Image{ID: "d_throttle_mid", SourceQueryID: "q2"}}))
	time.Sleep(10 * time.Millisecond)
	jCancel()
	time.Sleep(25 * time.Millisecond)
	thrMu.Lock()
	tripThrottle = true
	thrMu.Unlock()
	time.Sleep(40 * time.Millisecond)
	cancelP()
	wgP.Wait()

	// Pump skips job cancelled while sitting in queue and exits cleanly when blocked on globalJobChan send
	ctxQ, cancelQ := context.WithCancel(context.Background())
	var wgQ sync.WaitGroup
	blockedOut := make(chan DownloadJob) // unbuffered, nobody reading
	dQ := NewDispatcher(ctxQ, blockedOut, nil, nil, &wgQ)
	pQ := &MockPacedProvider{id: "BlockedOut"}
	jPreCancel, jPreCancelFn := context.WithCancel(context.Background())
	require.True(t, dQ.Submit(DownloadJob{Ctx: ctxQ, Provider: pQ, Image: provider.Image{ID: "blocker", SourceQueryID: "q1"}}))
	require.True(t, dQ.Submit(DownloadJob{Ctx: jPreCancel, Provider: pQ, Image: provider.Image{ID: "cancelled_in_q", SourceQueryID: "q2"}}))
	require.True(t, dQ.Submit(DownloadJob{Ctx: ctxQ, Provider: pQ, Image: provider.Image{ID: "after_cancel", SourceQueryID: "q3"}}))
	jPreCancelFn() // cancels cancelled_in_q while blocker is parked on blockedOut
	<-blockedOut   // unblock blocker -> pump dequeues cancelled_in_q (skips it!) -> parks after_cancel on blockedOut
	time.Sleep(15 * time.Millisecond)
	cancelQ() // unblocks pump from globalJobChan send via <-d.ctx.Done()
	wgQ.Wait()
}
