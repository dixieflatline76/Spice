package wallpaper

import (
	"context"
	"image"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/dixieflatline76/Spice/v3/pkg/provider"
	"github.com/dixieflatline76/Spice/v3/util"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

type singleQueryStubProvider struct {
	*mcpStubQueryProvider
	throttled bool
	apiPacing time.Duration
	fetchHook func(ctx context.Context, apiURL string, page int) ([]provider.Image, error)
}

func (p *singleQueryStubProvider) IsThrottled() bool               { return p.throttled }
func (p *singleQueryStubProvider) GetAPIPacing() time.Duration     { return p.apiPacing }
func (p *singleQueryStubProvider) GetProcessPacing() time.Duration { return 0 }
func (p *singleQueryStubProvider) FetchImages(ctx context.Context, apiURL string, page int) ([]provider.Image, error) {
	if p.fetchHook != nil {
		return p.fetchHook(ctx, apiURL, page)
	}
	return nil, nil
}

type recordingSubmitter struct {
	mu   sync.Mutex
	jobs []DownloadJob
}

func (r *recordingSubmitter) Submit(_ context.Context, job DownloadJob) bool {
	r.mu.Lock()
	r.jobs = append(r.jobs, job)
	r.mu.Unlock()
	return true
}

func (r *recordingSubmitter) count() int {
	r.mu.Lock()
	defer r.mu.Unlock()
	return len(r.jobs)
}

func TestFetchQueryByID_FetchesOnlyTargetQueryEvenDuringActiveGlobalFetch(t *testing.T) {
	cfg := newConfig(NewMockPreferences(), EditionPolicy{Lite: false})
	qExisting, err := cfg.AddProviderQuery("Existing", "https://wallhaven.cc/api/v1/search?q=existing", "Wallhaven", true, false)
	require.NoError(t, err)
	qNew, err := cfg.AddProviderQuery("Waterfall", "https://wallhaven.cc/api/v1/search?q=waterfall", "Wallhaven", true, false)
	require.NoError(t, err)

	var existingCalls atomic.Int32
	var newCalls atomic.Int32
	prov := &singleQueryStubProvider{
		mcpStubQueryProvider: &mcpStubQueryProvider{
			id: "Wallhaven", title: "Wallhaven", supportsUser: true,
			parseFn: func(s string) (string, error) { return s, nil },
		},
		fetchHook: func(_ context.Context, apiURL string, _ int) ([]provider.Image, error) {
			if apiURL == "https://wallhaven.cc/api/v1/search?q=existing" {
				existingCalls.Add(1)
				return []provider.Image{{ID: "ex1", Provider: "Wallhaven"}}, nil
			}
			newCalls.Add(1)
			return []provider.Image{{ID: "wf1", Provider: "Wallhaven"}}, nil
		},
	}

	mon0 := Monitor{ID: 0, Name: "Primary", DevicePath: "dev-0", Rect: image.Rect(0, 0, 3440, 1440), Primary: true}
	recOS := newRecordingOS([]Monitor{mon0})
	store := NewImageStore()
	sub := &recordingSubmitter{}

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	wp := &Plugin{
		cfg:                cfg,
		os:                 recOS,
		store:              store,
		ctx:                ctx,
		cancel:             cancel,
		jobSubmitter:       sub,
		providers:          map[string]provider.ImageProvider{"Wallhaven": prov},
		Monitors:           map[int]*MonitorController{0: NewMonitorController(0, mon0, store, nil, recOS, cfg, nil)},
		queryPages:         make(map[string]*util.SafeCounter),
		queryContexts:      make(map[string]context.Context),
		queryCancelFuncs:   make(map[string]context.CancelFunc),
		fetchingInProgress: util.NewSafeBoolWithValue(true), // Simulate active startup fetch!
		gateSuppressed:     util.NewSafeBoolWithValue(false),
		interrupt:          util.NewSafeBoolWithValue(false),
	}

	wp.FetchQueryByID(qNew)

	assert.Equal(t, int32(1), newCalls.Load(), "Target query must fetch even while fetchingInProgress is true")
	assert.Equal(t, int32(0), existingCalls.Load(), "Unrelated active query must NOT be re-fetched")
	assert.Equal(t, 1, sub.count(), "Target query job must be submitted to pipeline")

	// Also verify onQueryEnabled sets starvationReset and triggers single-query fetch for qNew only
	wp.starvationReset.Store(false)
	wp.onQueryEnabled(qNew)
	assert.True(t, wp.starvationReset.Load())
	assert.Eventually(t, func() bool {
		_, busy := wp.inFlightQueries.Load(qNew)
		return newCalls.Load() == 2 && !busy
	}, time.Second, 10*time.Millisecond)
	assert.Equal(t, int32(0), existingCalls.Load(), "onQueryEnabled must only fetch the enabled query")
	_ = qExisting
}

func TestFetchQueryByID_ConcurrentSameQueryDeduplicatedByInFlightGuard(t *testing.T) {
	cfg := newConfig(NewMockPreferences(), EditionPolicy{Lite: false})
	qSlow, err := cfg.AddProviderQuery("Slow", "https://wallhaven.cc/api/v1/search?q=slow", "Wallhaven", true, false)
	require.NoError(t, err)

	entered := make(chan struct{})
	release := make(chan struct{})
	var calls atomic.Int32

	prov := &singleQueryStubProvider{
		mcpStubQueryProvider: &mcpStubQueryProvider{
			id: "Wallhaven", title: "Wallhaven", supportsUser: true,
			parseFn: func(s string) (string, error) { return s, nil },
		},
		fetchHook: func(_ context.Context, _ string, _ int) ([]provider.Image, error) {
			if calls.Add(1) == 1 {
				close(entered)
				<-release
			}
			return []provider.Image{{ID: "slow1", Provider: "Wallhaven"}}, nil
		},
	}

	store := NewImageStore()
	sub := &recordingSubmitter{}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	wp := &Plugin{
		cfg:                cfg,
		store:              store,
		ctx:                ctx,
		cancel:             cancel,
		jobSubmitter:       sub,
		providers:          map[string]provider.ImageProvider{"Wallhaven": prov},
		queryPages:         make(map[string]*util.SafeCounter),
		queryContexts:      make(map[string]context.Context),
		queryCancelFuncs:   make(map[string]context.CancelFunc),
		fetchingInProgress: util.NewSafeBool(),
		gateSuppressed:     util.NewSafeBool(),
		interrupt:          util.NewSafeBool(),
	}

	var wg sync.WaitGroup
	wg.Add(1)
	go func() {
		defer wg.Done()
		wp.FetchQueryByID(qSlow)
	}()

	<-entered
	// Concurrent second fetch for the exact same query must immediately no-op via inFlightQueries
	wp.FetchQueryByID(qSlow)
	close(release)
	wg.Wait()

	assert.Equal(t, int32(1), calls.Load(), "inFlightQueries must prevent concurrent duplicate fetch of the same query")
	wp.downloadMutex.RLock()
	pg := wp.queryPages[qSlow].Value()
	wp.downloadMutex.RUnlock()
	assert.Equal(t, 2, pg, "Page counter must increment exactly once (1 -> 2), never skipping page 2")
}

func TestFetchQueryByID_Guards(t *testing.T) {
	// 1. Nil plugin & blank queryID
	var nilWP *Plugin
	nilWP.FetchQueryByID("q1")

	cfg := newConfig(NewMockPreferences(), EditionPolicy{Lite: false})
	qActive, err := cfg.AddProviderQuery("Active", "https://wallhaven.cc/api/v1/search?q=active", "Wallhaven", true, false)
	require.NoError(t, err)
	qInactive, err := cfg.AddProviderQuery("Inactive", "https://wallhaven.cc/api/v1/search?q=inactive", "Wallhaven", false, false)
	require.NoError(t, err)

	var fetchCalls atomic.Int32
	prov := &singleQueryStubProvider{
		mcpStubQueryProvider: &mcpStubQueryProvider{
			id: "Wallhaven", title: "Wallhaven", supportsUser: true,
			parseFn: func(s string) (string, error) { return s, nil },
		},
		apiPacing: 2 * time.Second,
		fetchHook: func(_ context.Context, _ string, _ int) ([]provider.Image, error) {
			fetchCalls.Add(1)
			return nil, nil
		},
	}

	mon0 := Monitor{ID: 0, Name: "Primary", DevicePath: "dev-0", Rect: image.Rect(0, 0, 3440, 1440), Primary: true}
	recOS := newRecordingOS([]Monitor{mon0})
	sub := &recordingSubmitter{}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	wp := &Plugin{
		cfg:                cfg,
		os:                 recOS,
		store:              NewImageStore(),
		ctx:                ctx,
		cancel:             cancel,
		jobSubmitter:       sub,
		providers:          map[string]provider.ImageProvider{"Wallhaven": prov},
		Monitors:           map[int]*MonitorController{0: NewMonitorController(0, mon0, nil, nil, recOS, cfg, nil)},
		queryPages:         make(map[string]*util.SafeCounter),
		queryContexts:      make(map[string]context.Context),
		queryCancelFuncs:   make(map[string]context.CancelFunc),
		fetchingInProgress: util.NewSafeBool(),
		gateSuppressed:     util.NewSafeBool(),
		interrupt:          util.NewSafeBool(),
	}

	// Blank queryID
	wp.FetchQueryByID("   ")
	// Gate suppressed & Focus Mode
	wp.gateSuppressed.Set(true)
	wp.FetchQueryByID(qActive)
	wp.gateSuppressed.Set(false)
	wp.focusModeActive.Store(true)
	wp.FetchQueryByID(qActive)
	wp.focusModeActive.Store(false)

	// Nil jobSubmitter
	wp.jobSubmitter = nil
	wp.FetchQueryByID(qActive)
	wp.jobSubmitter = sub

	// Unknown & inactive queryID
	wp.FetchQueryByID("missing-id")
	wp.FetchQueryByID(qInactive)

	// Target monitor offline (dormant pinned query)
	require.NoError(t, cfg.SetQueryTargetMonitors(qActive, []string{"disconnected-monitor"}))
	wp.FetchQueryByID(qActive)
	require.NoError(t, cfg.SetQueryTargetMonitors(qActive, nil))

	// Throttled provider
	prov.throttled = true
	wp.FetchQueryByID(qActive)
	prov.throttled = false

	// Missing provider entry
	delete(wp.providers, "Wallhaven")
	wp.FetchQueryByID(qActive)
	wp.providers["Wallhaven"] = prov

	assert.Equal(t, int32(0), fetchCalls.Load(), "All guard branches must prevent FetchImages calls")

	// Limiter wait cancellation: burn burst token first, then cancel fetchCtx before limiter completes
	lim := wp.getAPILimiter(prov)
	require.NotNil(t, lim)
	require.NoError(t, lim.Wait(context.Background())) // consume initial burst token

	done := make(chan struct{})
	go func() {
		defer close(done)
		wp.FetchQueryByID(qActive)
	}()
	time.Sleep(20 * time.Millisecond)
	wp.CancelFetchContext()
	select {
	case <-done:
	case <-time.After(time.Second):
		t.Fatal("FetchQueryByID must abort cleanly when fetchCtx is cancelled during apiLimiter.Wait")
	}
	assert.Equal(t, int32(0), fetchCalls.Load())
}
