package wallpaper

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/dixieflatline76/Spice/v3/pkg/provider"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

type timeoutNetErr struct{}

func (timeoutNetErr) Error() string   { return "net/http: timeout awaiting response headers" }
func (timeoutNetErr) Timeout() bool   { return true }
func (timeoutNetErr) Temporary() bool { return true }

func TestProviderCooldownTracker_ThresholdRetryAfterAndReset(t *testing.T) {
	now := time.Date(2026, 12, 10, 12, 0, 0, 0, time.UTC)
	var mu sync.Mutex
	clock := func() time.Time {
		mu.Lock()
		defer mu.Unlock()
		return now
	}
	advance := func(d time.Duration) {
		mu.Lock()
		now = now.Add(d)
		mu.Unlock()
	}

	tracker := NewProviderCooldownTracker()
	tracker.nowFunc = clock
	tuning := DefaultTuningConfig() // Threshold: 3, Cooldown: 900s (15m)

	// 1. Two 403s followed by a 200 OK must reset the streak and never trip cooldown
	tripped, _ := tracker.RecordHTTPFailure("NationalPalaceMuseum", http.StatusForbidden, "", tuning)
	assert.False(t, tripped)
	tripped, _ = tracker.RecordHTTPFailure("NationalPalaceMuseum", http.StatusForbidden, "", tuning)
	assert.False(t, tripped)
	assert.False(t, tracker.IsOpen("NationalPalaceMuseum"))

	tracker.RecordSuccess("NationalPalaceMuseum")
	tripped, _ = tracker.RecordHTTPFailure("NationalPalaceMuseum", http.StatusForbidden, "", tuning)
	assert.False(t, tripped, "Success must reset consecutive failure streak back to 0")

	// 2. Reaching 3 consecutive 403s trips cooldown for 15 minutes
	_, _ = tracker.RecordHTTPFailure("NationalPalaceMuseum", http.StatusForbidden, "", tuning)
	tripped, cd := tracker.RecordHTTPFailure("NationalPalaceMuseum", http.StatusForbidden, "", tuning)
	assert.True(t, tripped)
	assert.Equal(t, 15*time.Minute, cd)
	assert.True(t, tracker.IsOpen("NationalPalaceMuseum"))

	advance(14 * time.Minute)
	assert.True(t, tracker.IsOpen("NationalPalaceMuseum"))
	advance(2 * time.Minute)
	assert.False(t, tracker.IsOpen("NationalPalaceMuseum"), "Cooldown must expire automatically after duration")

	// 3. Single 404 item errors must NEVER trip provider cooldown
	for i := 0; i < 10; i++ {
		tripped404, _ := tracker.RecordHTTPFailure("MetMuseum", http.StatusNotFound, "", tuning)
		assert.False(t, tripped404)
	}
	assert.False(t, tracker.IsOpen("MetMuseum"))

	// 4. Single HTTP 429 trips immediately on 1st hit and honors Retry-After header
	tripped429, cd429 := tracker.RecordHTTPFailure("Wallhaven", http.StatusTooManyRequests, "120", tuning)
	assert.True(t, tripped429)
	assert.Equal(t, 120*time.Second, cd429)
	assert.True(t, tracker.IsOpen("Wallhaven"))

	// 5. Caller context cancellation (e.g. Settings Apply / shutdown) must NOT count as provider failure
	canceledCtx, cancel := context.WithCancel(context.Background())
	cancel()
	for i := 0; i < 5; i++ {
		trippedCancel, _ := tracker.RecordFailureError("StatensMuseumForKunst", canceledCtx, context.Canceled, tuning)
		assert.False(t, trippedCancel)
	}
	assert.False(t, tracker.IsOpen("StatensMuseumForKunst"))

	// 6. Three consecutive remote network timeouts (while callerCtx is live) trip cooldown
	liveCtx := context.Background()
	_, _ = tracker.RecordFailureError("StatensMuseumForKunst", liveCtx, timeoutNetErr{}, tuning)
	_, _ = tracker.RecordFailureError("StatensMuseumForKunst", liveCtx, timeoutNetErr{}, tuning)
	trippedTimeout, _ := tracker.RecordFailureError("StatensMuseumForKunst", liveCtx, fmt.Errorf("wrapped: %w", errors.New("net/http: timeout awaiting response headers")), tuning)
	assert.True(t, trippedTimeout)
	assert.True(t, tracker.IsOpen("StatensMuseumForKunst"))
}

func TestDispatcher_DropsQueuedJobsImmediatelyWhenProviderTripsCooldown(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	globalChan := make(chan DownloadJob, 100)
	var wg sync.WaitGroup

	var smkThrottled atomic.Bool
	dispatcher := NewDispatcher(ctx, globalChan, mockLimiterFactory, nil, &wg)
	dispatcher.SetThrottleCheck(func(pr provider.ImageProvider) bool {
		return pr != nil && pr.ID() == "SMK" && smkThrottled.Load()
	})

	// SMK has slow 200ms pacing and already tripped cooldown before/during queue drain
	provSMK := &MockPacedProvider{id: "SMK", apiPacing: 200 * time.Millisecond}
	provGetty := &MockPacedProvider{id: "Getty", apiPacing: 1 * time.Millisecond}

	smkThrottled.Store(true)

	// Enqueue 25 doomed SMK jobs and 5 healthy Getty jobs
	for i := 0; i < 25; i++ {
		dispatcher.Submit(DownloadJob{Ctx: ctx, Provider: provSMK, Image: provider.Image{ID: fmt.Sprintf("SMK_%d", i)}})
	}
	for i := 0; i < 5; i++ {
		dispatcher.Submit(DownloadJob{Ctx: ctx, Provider: provGetty, Image: provider.Image{ID: fmt.Sprintf("Getty_%d", i)}})
	}

	start := time.Now()
	gettyReceived := 0
	for gettyReceived < 5 {
		select {
		case job := <-globalChan:
			require.Equal(t, "Getty", job.Provider.ID(), "Throttled SMK jobs must be dropped by Dispatcher.pump and never reach workers")
			gettyReceived++
		case <-time.After(500 * time.Millisecond):
			t.Fatalf("Timed out waiting for healthy Getty jobs (received %d/5)", gettyReceived)
		}
	}
	assert.Less(t, time.Since(start), 300*time.Millisecond)

	// Ensure no stray SMK jobs arrive afterward
	select {
	case stray := <-globalChan:
		t.Fatalf("Unexpected job leaked after cooldown trip: %s", stray.Image.ID)
	case <-time.After(60 * time.Millisecond):
	}
}

func TestDownloader_Consecutive403TripsEngineProviderCooldown(t *testing.T) {
	var hits atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		w.WriteHeader(http.StatusForbidden)
	}))
	defer srv.Close()

	ResetConfig()
	cfg := GetConfig(NewMockPreferences())
	tmpDir := t.TempDir()
	fm := NewFileManager(tmpDir)
	require.NoError(t, fm.EnsureDirs())
	store := NewImageStore()
	store.SetAsyncSave(false)
	store.SetFileManager(fm, filepath.Join(tmpDir, "cache.json"))

	wp := &Plugin{
		cfg:        cfg,
		fm:         fm,
		store:      store,
		httpClient: srv.Client(),
	}
	prov := &MockPacedProvider{id: "NationalPalaceMuseum"}

	for i := 0; i < 3; i++ {
		_, err := wp.ProcessImageJob(context.Background(), DownloadJob{
			Ctx:      context.Background(),
			Provider: prov,
			Image: provider.Image{
				ID:       fmt.Sprintf("NPM_%d", i),
				Provider: "NationalPalaceMuseum",
				Path:     fmt.Sprintf("%s/img_%d.jpg", srv.URL, i),
			},
		})
		require.Error(t, err)
	}

	assert.Equal(t, int32(3), hits.Load())
	assert.True(t, wp.isProviderThrottled(prov), "3 consecutive HTTP 403 master download failures must trip Engine provider cooldown")
}

func TestProviderCooldownTracker_BatchCatalogErrorsAndMidStreamEOF(t *testing.T) {
	tracker := NewProviderCooldownTracker()
	tuning := DefaultTuningConfig() // Threshold: 3, Cooldown: 15m
	ctx := context.Background()

	// 1. Guard clauses on nil/empty arguments and context.Canceled wrapped error with live callerCtx
	var nilTracker *ProviderCooldownTracker
	trippedNil, _ := nilTracker.RecordFailureError("NPM", ctx, errors.New("500 Internal Server Error"), tuning)
	assert.False(t, trippedNil)
	trippedEmpty, _ := tracker.RecordFailureError("", ctx, errors.New("500 Internal Server Error"), tuning)
	assert.False(t, trippedEmpty)
	trippedNilErr, _ := tracker.RecordFailureError("NPM", ctx, nil, tuning)
	assert.False(t, trippedNilErr)
	trippedWrapCancel, _ := tracker.RecordFailureError("NPM", ctx, fmt.Errorf("aborted: %w", context.Canceled), tuning)
	assert.False(t, trippedWrapCancel)

	// 2. Multi-item catalog UpstreamBatchError{Count: 3} trips cooldown immediately on 1st FetchImages return
	batch403 := &provider.UpstreamBatchError{
		Count: 3,
		Err:   errors.New("bad status from IIIF manifest: 403 Forbidden"),
	}
	tripped, cd := tracker.RecordFailureError("NationalPalaceMuseum", ctx, batch403, tuning)
	assert.True(t, tripped, "3 consecutive item 403s inside FetchImages must trip cooldown in one cycle")
	assert.Equal(t, 15*time.Minute, cd)
	assert.True(t, tracker.IsOpen("NationalPalaceMuseum"))

	// Calling again while already open returns (false, remaining > 0)
	trippedAgain, rem := tracker.RecordFailureError("NationalPalaceMuseum", ctx, batch403, tuning)
	assert.False(t, trippedAgain)
	assert.Greater(t, rem, time.Duration(0))
	assert.Greater(t, tracker.RemainingCooldown("NationalPalaceMuseum"), time.Duration(0))
	tracker.Reset("NationalPalaceMuseum")
	assert.Equal(t, time.Duration(0), tracker.RemainingCooldown("NationalPalaceMuseum"))

	// 2. Artwork ID containing "403" or "500" with a benign 404 Not Found must NEVER trip cooldown
	for i := 0; i < 6; i++ {
		tripped404, _ := tracker.RecordFailureError("ClevelandMuseum", ctx, errors.New("error fetching artwork 403: status 404 not found"), tuning)
		assert.False(t, tripped404)
	}
	assert.False(t, tracker.IsOpen("ClevelandMuseum"))

	// 3. Prefixed status codes (e.g. "unexpected status code: 500", "status 401") and 429 variants work
	tripped429, _ := tracker.RecordFailureError("Wikimedia", ctx, errors.New("api returned status code: 429"), tuning)
	assert.True(t, tripped429)

	_, _ = tracker.RecordFailureError("SMK", ctx, errors.New("unexpected status code: 500"), tuning)
	_, _ = tracker.RecordFailureError("SMK", ctx, errors.New("request failed: status 401"), tuning)
	trippedSMK, _ := tracker.RecordFailureError("SMK", ctx, errors.New("500 Internal Server Error"), tuning)
	assert.True(t, trippedSMK)

	// 4. Mid-stream io.ErrUnexpectedEOF during downloadMasterFile trips cooldown after 3 hits
	truncatedSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Length", "102400")
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte("partial-jpeg-stream"))
	}))
	defer truncatedSrv.Close()

	ResetConfig()
	cfg := GetConfig(NewMockPreferences())
	tmpDir := t.TempDir()
	fm := NewFileManager(tmpDir)
	require.NoError(t, fm.EnsureDirs())
	store := NewImageStore()
	store.SetAsyncSave(false)
	store.SetFileManager(fm, filepath.Join(tmpDir, "cache.json"))

	wp := &Plugin{
		cfg:        cfg,
		fm:         fm,
		store:      store,
		httpClient: truncatedSrv.Client(),
	}
	provGetty := &MockPacedProvider{id: "Getty"}

	for i := 0; i < 3; i++ {
		_, err := wp.ProcessImageJob(ctx, DownloadJob{
			Ctx:      ctx,
			Provider: provGetty,
			Image: provider.Image{
				ID:       fmt.Sprintf("Getty_trunc_%d", i),
				Provider: "Getty",
				Path:     fmt.Sprintf("%s/trunc_%d.jpg", truncatedSrv.URL, i),
			},
		})
		require.Error(t, err)
	}
	assert.True(t, wp.isProviderThrottled(provGetty), "3 consecutive mid-stream unexpected EOF downloads must trip cooldown")
}
