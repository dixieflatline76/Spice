//go:build !linux

package wallpaper

import (
	"bytes"
	"context"
	"errors"
	"image"
	"image/color"
	"image/jpeg"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/dixieflatline76/Spice/v3/pkg/provider"
	"github.com/dixieflatline76/Spice/v3/util"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
)

type callbackImageProvider struct {
	MockImageProvider
	id       string
	provType provider.ProviderType
	fetchFn  func(ctx context.Context, apiURL string, page int) ([]provider.Image, error)
}

func (c *callbackImageProvider) ID() string                  { return c.id }
func (c *callbackImageProvider) Name() string                { return c.id }
func (c *callbackImageProvider) Type() provider.ProviderType { return c.provType }
func (c *callbackImageProvider) FetchImages(ctx context.Context, apiURL string, page int) ([]provider.Image, error) {
	return c.fetchFn(ctx, apiURL, page)
}

func TestFetchEpoch_TargetedFavoritesDoesNotCancelActiveFetch(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	prefs := NewMockPreferences()
	mockMgr := &MockPluginManager{}
	mockStore := &MockImageStore{}
	mockStore.On("GetByID", mock.Anything).Return(provider.Image{}, false)

	mockOS := &MockOS{}
	mockOS.On("GetMonitors").Return([]Monitor{}, nil).Maybe()

	var submittedMu sync.Mutex
	var submittedIDs []string
	mockPipe := &MockPipeline{}
	mockPipe.On("Submit", mock.Anything, mock.Anything).Run(func(args mock.Arguments) {
		job := args.Get(1).(DownloadJob)
		submittedMu.Lock()
		submittedIDs = append(submittedIDs, job.Image.ID)
		submittedMu.Unlock()
	}).Return(true)

	var slowStarted atomic.Bool
	var slowDone atomic.Bool
	var slowCtxErr atomic.Value

	slowMuseum := &callbackImageProvider{
		id:       "SlowMuseum",
		provType: provider.TypeCommunity,
		fetchFn: func(fctx context.Context, _ string, _ int) ([]provider.Image, error) {
			slowStarted.Store(true)
			select {
			case <-time.After(220 * time.Millisecond):
			case <-fctx.Done():
			}
			if err := fctx.Err(); err != nil {
				slowCtxErr.Store(err)
				slowDone.Store(true)
				return nil, err
			}
			slowDone.Store(true)
			return []provider.Image{{ID: "art_1", Path: "https://museum.example/1.jpg"}}, nil
		},
	}

	var favDone atomic.Bool
	favProvider := &callbackImageProvider{
		id:       "Favorites",
		provType: provider.TypePersonal,
		fetchFn: func(fctx context.Context, _ string, _ int) ([]provider.Image, error) {
			if err := fctx.Err(); err != nil {
				return nil, err
			}
			favDone.Store(true)
			return []provider.Image{{ID: "LocalFolder_favorite_images_art_9", Path: "http://127.0.0.1/fav.jpg", IsFavorited: true}}, nil
		},
	}

	// Only the SlowMuseum global fetch should be allowed to emit a "Wallpaper Fetch" toast;
	// Favorites targeted fetches must stay silent (the user already got "Added to favorites.").
	var fetchToastMessages []string
	var toastMu sync.Mutex
	mockMgr.On("NotifyUser", "Wallpaper Fetch", mock.Anything).Run(func(args mock.Arguments) {
		toastMu.Lock()
		fetchToastMessages = append(fetchToastMessages, args.String(1))
		toastMu.Unlock()
	}).Maybe()

	wp := &Plugin{
		cfg: &Config{
			Preferences: prefs,
			Queries: []ImageQuery{
				{ID: "q_slow", Provider: "SlowMuseum", Active: true, URL: "slow"},
				{ID: FavoritesQueryID, Provider: "Favorites", Active: true, URL: FavoritesQueryID},
			},
		},
		providers: map[string]provider.ImageProvider{
			"SlowMuseum": slowMuseum,
			"Favorites":  favProvider,
		},
		queryPages:         make(map[string]*util.SafeCounter),
		fetchingInProgress: util.NewSafeBool(),
		interrupt:          util.NewSafeBool(),
		store:              mockStore,
		ctx:                ctx,
		cancel:             cancel,
		queryContexts:      make(map[string]context.Context),
		queryCancelFuncs:   make(map[string]context.CancelFunc),
		manager:            mockMgr,
		Monitors:           make(map[int]*MonitorController),
		os:                 mockOS,
		jobSubmitter:       mockPipe,
	}

	// 1. Start a single targeted Favorites fetch FIRST to verify it emits NO "Downloading ... new images" toast
	wp.FetchNewImages(false, "Favorites")
	require.Eventually(t, func() bool { return favDone.Load() }, 2*time.Second, 10*time.Millisecond)
	time.Sleep(50 * time.Millisecond)

	toastMu.Lock()
	assert.Empty(t, fetchToastMessages, "Targeted Favorites fetch must not pop a redundant 'Wallpaper Fetch' toast")
	toastMu.Unlock()

	// 2. Now start a slow museum fetch, and mid-flight fire a targeted Favorites fetch
	favDone.Store(false)
	wp.FetchNewImages(false)
	require.Eventually(t, func() bool { return slowStarted.Load() }, 2*time.Second, 10*time.Millisecond)

	// Trigger targeted Favorites fetch while SlowMuseum is mid-flight
	wp.FetchNewImages(false, "Favorites")

	require.Eventually(t, func() bool { return favDone.Load() && slowDone.Load() }, 3*time.Second, 15*time.Millisecond)

	assert.Nil(t, slowCtxErr.Load(), "Targeted Favorites fetch must join the active fetch epoch instead of cancelling SlowMuseum's context")

	require.Eventually(t, func() bool {
		submittedMu.Lock()
		defer submittedMu.Unlock()
		hasSlow := false
		for _, id := range submittedIDs {
			if id == "SlowMuseum_art_1" {
				hasSlow = true
			}
		}
		return hasSlow
	}, 2*time.Second, 15*time.Millisecond, "SlowMuseum job must still be submitted cleanly")
}

func TestFetchEpoch_CancelFetchContextAbortsBothGlobalAndTargetedFetches(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	prefs := NewMockPreferences()
	mockMgr := &MockPluginManager{}
	mockStore := &MockImageStore{}
	mockStore.On("GetByID", mock.Anything).Return(provider.Image{}, false)
	mockOS := &MockOS{}
	mockOS.On("GetMonitors").Return([]Monitor{}, nil).Maybe()
	mockPipe := &MockPipeline{}
	mockPipe.On("Submit", mock.Anything, mock.Anything).Return(true)

	var slowStarted, favStarted atomic.Bool
	var slowErr, favErr atomic.Value

	slowMuseum := &callbackImageProvider{
		id:       "SlowMuseum",
		provType: provider.TypeCommunity,
		fetchFn: func(fctx context.Context, _ string, _ int) ([]provider.Image, error) {
			slowStarted.Store(true)
			<-fctx.Done()
			slowErr.Store(fctx.Err())
			return nil, fctx.Err()
		},
	}
	favProvider := &callbackImageProvider{
		id:       "Favorites",
		provType: provider.TypePersonal,
		fetchFn: func(fctx context.Context, _ string, _ int) ([]provider.Image, error) {
			favStarted.Store(true)
			<-fctx.Done()
			favErr.Store(fctx.Err())
			return nil, fctx.Err()
		},
	}

	wp := &Plugin{
		cfg: &Config{
			Preferences: prefs,
			Queries: []ImageQuery{
				{ID: "q_slow", Provider: "SlowMuseum", Active: true, URL: "slow"},
				{ID: FavoritesQueryID, Provider: "Favorites", Active: true, URL: FavoritesQueryID},
			},
		},
		providers: map[string]provider.ImageProvider{
			"SlowMuseum": slowMuseum,
			"Favorites":  favProvider,
		},
		queryPages:         make(map[string]*util.SafeCounter),
		fetchingInProgress: util.NewSafeBool(),
		interrupt:          util.NewSafeBool(),
		store:              mockStore,
		ctx:                ctx,
		cancel:             cancel,
		queryContexts:      make(map[string]context.Context),
		queryCancelFuncs:   make(map[string]context.CancelFunc),
		manager:            mockMgr,
		Monitors:           make(map[int]*MonitorController),
		os:                 mockOS,
		jobSubmitter:       mockPipe,
	}

	// Start only SlowMuseum via targeted or global? Start global with only SlowMuseum active first, or let's start SlowMuseum + targeted Favorites:
	wp.cfg.Queries[1].Active = false
	wp.FetchNewImages(false)
	require.Eventually(t, func() bool { return slowStarted.Load() }, 2*time.Second, 10*time.Millisecond)

	wp.cfg.mu.Lock()
	wp.cfg.Queries[1].Active = true
	wp.cfg.mu.Unlock()
	wp.FetchNewImages(false, "Favorites")
	require.Eventually(t, func() bool { return favStarted.Load() }, 2*time.Second, 10*time.Millisecond)

	// Explicit CancelFetchContext (used by Apply, Clear Cache, Deactivate) must abort BOTH immediately
	wp.CancelFetchContext()

	require.Eventually(t, func() bool {
		return slowErr.Load() != nil && favErr.Load() != nil
	}, 2*time.Second, 10*time.Millisecond)
	assert.ErrorIs(t, slowErr.Load().(error), context.Canceled)
	assert.ErrorIs(t, favErr.Load().(error), context.Canceled)

	// Next epoch allocation must return a fresh non-cancelled context (and reuse it while active)
	nextEpoch := wp.GetFetchContext()
	require.NotNil(t, nextEpoch)
	assert.NoError(t, nextEpoch.Err())
	assert.Equal(t, nextEpoch, wp.GetFetchContext())

	// Standalone Plugin with nil parent ctx falls back to context.Background()
	bare := &Plugin{}
	bareCtx := bare.GetFetchContext()
	require.NotNil(t, bareCtx)
	assert.NoError(t, bareCtx.Err())
}

func makeTestJPEGBytes(t *testing.T, w, h int) []byte {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			img.Set(x, y, color.RGBA{R: 40, G: 90, B: 140, A: 255})
		}
	}
	var buf bytes.Buffer
	require.NoError(t, jpeg.Encode(&buf, img, &jpeg.Options{Quality: 85}))
	return buf.Bytes()
}

type funcImageProcessor struct {
	checkFn func(imgW, imgH, targetW, targetH int) error
	fitFn   func(ctx context.Context, img image.Image, targetW, targetH int, opts provider.TuningOptions) (image.Image, error)
}

func (f *funcImageProcessor) DecodeImage(_ context.Context, _ []byte, _ string) (image.Image, string, error) {
	return nil, "", nil
}
func (f *funcImageProcessor) EncodeImage(_ context.Context, _ image.Image, _ string) ([]byte, error) {
	return nil, nil
}
func (f *funcImageProcessor) CheckCompatibility(imgW, imgH, targetW, targetH int) error {
	if f.checkFn != nil {
		return f.checkFn(imgW, imgH, targetW, targetH)
	}
	return nil
}
func (f *funcImageProcessor) FitImage(ctx context.Context, img image.Image, targetW, targetH int, opts provider.TuningOptions) (image.Image, error) {
	return f.fitFn(ctx, img, targetW, targetH, opts)
}

func assertNoSpiceTmpFiles(t *testing.T, root string) {
	t.Helper()
	var leftovers []string
	_ = filepath.WalkDir(root, func(p string, d os.DirEntry, err error) error {
		if err == nil && !d.IsDir() && strings.HasSuffix(p, ".spice_tmp") {
			leftovers = append(leftovers, p)
		}
		return nil
	})
	assert.Empty(t, leftovers, "No .spice_tmp files may leak after completion or cancellation")
}

func TestProcessImageJob_ContextCanceledPreservesExistingMasterAndDerivatives(t *testing.T) {
	for _, cancelPoint := range []string{"during_fit", "before_atomic_save"} {
		t.Run(cancelPoint, func(t *testing.T) {
			downloadsDir := filepath.Join(t.TempDir(), "wallpaper_downloads")
			fm := NewFileManager(downloadsDir)
			require.NoError(t, fm.EnsureDirs())

			imgID := "SMK_KMSsp710"
			masterBytes := makeTestJPEGBytes(t, 2400, 1800)
			masterPath := filepath.Join(downloadsDir, imgID+".jpg")
			require.NoError(t, os.WriteFile(masterPath, masterBytes, 0644))

			// Monitor 0's existing derivative is already valid on disk
			existingDerivDir := filepath.Join(downloadsDir, FittedRootDir, QualityDir, StandardDir, "3440x1440")
			require.NoError(t, os.MkdirAll(existingDerivDir, 0755))
			existingDerivPath := filepath.Join(existingDerivDir, imgID+".jpg")
			require.NoError(t, os.WriteFile(existingDerivPath, []byte("VALID-3440x1440-DERIVATIVE"), 0644))

			prefs := NewMockPreferences()
			prefs.SetString(SmartFitModePrefKey, "Quality")
			prefs.SetBool(FaceCropPrefKey, false)

			mockOS := &MockOS{}
			mockOS.On("GetMonitors").Return([]Monitor{
				{ID: 0, Name: "Primary", Rect: image.Rect(0, 0, 3440, 1440)},
				{ID: 1, Name: "Portrait", Rect: image.Rect(3440, 0, 5040, 2560)},
			}, nil)

			jobCtx, cancelJob := context.WithCancel(context.Background())
			defer cancelJob()

			proc := &funcImageProcessor{
				fitFn: func(_ context.Context, _ image.Image, targetW, targetH int, _ provider.TuningOptions) (image.Image, error) {
					cancelJob()
					if cancelPoint == "during_fit" {
						return nil, context.Canceled
					}
					return image.NewRGBA(image.Rect(0, 0, targetW, targetH)), nil
				},
			}

			wp := &Plugin{
				cfg: &Config{
					Preferences: prefs,
					AvoidSet:    make(map[string]bool),
				},
				fm:           fm,
				os:           mockOS,
				imgProcessor: proc,
			}

			_, err := wp.ProcessImageJob(jobCtx, DownloadJob{
				Ctx: jobCtx,
				Image: provider.Image{
					ID:       imgID,
					Provider: "SMK",
					Width:    2400,
					Height:   1800,
				},
			})
			require.ErrorIs(t, err, context.Canceled, "Cancelled job must surface context.Canceled instead of partial success")
			fm.WaitTimeout(2 * time.Second)

			// Master and Monitor 0's working derivative MUST still exist untouched!
			gotMaster, statErr := os.ReadFile(masterPath)
			require.NoError(t, statErr, "Cached master file must NOT be wiped by DeepDelete on context.Canceled")
			assert.Equal(t, masterBytes, gotMaster)

			gotDeriv, statErr := os.ReadFile(existingDerivPath)
			require.NoError(t, statErr, "Pre-existing valid derivative for Monitor 0 must NOT be wiped on context.Canceled")
			assert.Equal(t, "VALID-3440x1440-DERIVATIVE", string(gotDeriv))

			// Monitor 1's cancelled derivative must not exist as a half-written file
			cancelledDeriv := filepath.Join(downloadsDir, FittedRootDir, QualityDir, StandardDir, "1600x2560", imgID+".jpg")
			_, err = os.Stat(cancelledDeriv)
			assert.True(t, os.IsNotExist(err), "Cancelled derivative target must not be created")

			assertNoSpiceTmpFiles(t, downloadsDir)
		})
	}
}

func TestProcessImageJob_PermanentRejectionStillDeepDeletes(t *testing.T) {
	t.Run("incompatible_zero_monitors", func(t *testing.T) {
		downloadsDir := filepath.Join(t.TempDir(), "wallpaper_downloads")
		fm := NewFileManager(downloadsDir)
		require.NoError(t, fm.EnsureDirs())

		imgID := "MetMuseum_999"
		masterPath := filepath.Join(downloadsDir, imgID+".jpg")
		require.NoError(t, os.WriteFile(masterPath, makeTestJPEGBytes(t, 400, 1600), 0644))

		prefs := NewMockPreferences()
		prefs.SetString(SmartFitModePrefKey, "Quality")
		mockOS := &MockOS{}
		mockOS.On("GetMonitors").Return([]Monitor{
			{ID: 0, Name: "Primary", Rect: image.Rect(0, 0, 3440, 1440)},
		}, nil)

		wp := &Plugin{
			cfg:          &Config{Preferences: prefs, AvoidSet: make(map[string]bool)},
			fm:           fm,
			os:           mockOS,
			imgProcessor: &funcImageProcessor{checkFn: func(_, _, _, _ int) error { return assert.AnError }},
		}

		_, err := wp.ProcessImageJob(context.Background(), DownloadJob{
			Image: provider.Image{ID: imgID, Provider: "MetMuseum", Width: 400, Height: 1600},
		})
		require.Error(t, err)
		fm.WaitTimeout(2 * time.Second)
		_, statErr := os.Stat(masterPath)
		assert.True(t, os.IsNotExist(statErr), "Permanently incompatible image must still be DeepDeleted")
	})

	t.Run("corrupt_master_file", func(t *testing.T) {
		downloadsDir := filepath.Join(t.TempDir(), "wallpaper_downloads")
		fm := NewFileManager(downloadsDir)
		require.NoError(t, fm.EnsureDirs())

		imgID := "Corrupt_123"
		masterPath := filepath.Join(downloadsDir, imgID+".jpg")
		require.NoError(t, os.WriteFile(masterPath, []byte("NOT-VALID-JPEG-BYTES"), 0644))

		prefs := NewMockPreferences()
		prefs.SetString(SmartFitModePrefKey, "Quality")
		mockOS := &MockOS{}
		mockOS.On("GetMonitors").Return([]Monitor{
			{ID: 0, Name: "Primary", Rect: image.Rect(0, 0, 1920, 1080)},
		}, nil)

		wp := &Plugin{
			cfg:          &Config{Preferences: prefs, AvoidSet: make(map[string]bool)},
			fm:           fm,
			os:           mockOS,
			imgProcessor: &funcImageProcessor{},
		}

		_, err := wp.ProcessImageJob(context.Background(), DownloadJob{
			Image: provider.Image{ID: imgID, Provider: "SMK", Width: 1920, Height: 1080},
		})
		require.Error(t, err)
		fm.WaitTimeout(2 * time.Second)
		_, statErr := os.Stat(masterPath)
		assert.True(t, os.IsNotExist(statErr), "Corrupt master file must be DeepDeleted so future fetches can re-download it")
	})
}

func TestDownloadMasterAndSaveImageAtomic_CleanUpTmpOnCancelOrError(t *testing.T) {
	downloadsDir := filepath.Join(t.TempDir(), "wallpaper_downloads")
	require.NoError(t, os.MkdirAll(downloadsDir, 0755))

	// 1. Atomic master download cleans up .spice_tmp and never writes partial master on mid-stream cancel
	dlCtx, cancelDL := context.WithCancel(context.Background())
	defer cancelDL()

	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte("partial-header-bytes"))
		if f, ok := w.(http.Flusher); ok {
			f.Flush()
		}
		cancelDL()
		time.Sleep(50 * time.Millisecond)
	}))
	defer ts.Close()

	wp := &Plugin{httpClient: ts.Client()}
	masterTarget := filepath.Join(downloadsDir, "atomic_master.jpg")
	_, err := wp.downloadMasterFile(dlCtx, ts.Client(), ts.URL+"/atomic_master.jpg", masterTarget, nil)
	require.Error(t, err)

	_, statErr := os.Stat(masterTarget)
	assert.True(t, os.IsNotExist(statErr), "Aborted download must not leave a partial file at masterPath")
	assertNoSpiceTmpFiles(t, downloadsDir)

	// 2. saveImageAtomic writes .jpg and .png atomically and preserves existing file if cancelled
	sample := image.NewRGBA(image.Rect(0, 0, 64, 64))
	jpgTarget := filepath.Join(downloadsDir, "atomic_deriv.jpg")
	pngTarget := filepath.Join(downloadsDir, "atomic_deriv.png")

	require.NoError(t, saveImageAtomic(context.Background(), sample, jpgTarget))
	require.NoError(t, saveImageAtomic(context.Background(), sample, pngTarget))
	assert.FileExists(t, jpgTarget)
	assert.FileExists(t, pngTarget)

	// Seed marker bytes and verify cancelled saveImageAtomic leaves existing target intact and leaves zero .spice_tmp
	require.NoError(t, os.WriteFile(jpgTarget, []byte("INTACT-DERIVATIVE"), 0644))
	cancelledCtx, cancelNow := context.WithCancel(context.Background())
	cancelNow()
	err = saveImageAtomic(cancelledCtx, sample, jpgTarget)
	require.ErrorIs(t, err, context.Canceled)

	preserved, readErr := os.ReadFile(jpgTarget)
	require.NoError(t, readErr)
	assert.Equal(t, "INTACT-DERIVATIVE", string(preserved))
	assertNoSpiceTmpFiles(t, downloadsDir)
}

type headerTestProvider struct {
	MockImageProvider
}

func (h *headerTestProvider) ID() string { return "HeaderProv" }
func (h *headerTestProvider) GetDownloadHeaders() map[string]string {
	return map[string]string{"X-Test-Auth": "spice-token"}
}
func (h *headerTestProvider) EnrichImage(_ context.Context, img provider.Image) (provider.Image, error) {
	return img, nil
}

type cancelOnEOFTransport struct {
	onEOF func()
}

func (c *cancelOnEOFTransport) RoundTrip(_ *http.Request) (*http.Response, error) {
	return &http.Response{
		StatusCode: http.StatusOK,
		Body:       &cancelOnEOFReader{data: []byte("full-body"), onEOF: c.onEOF},
	}, nil
}

type cancelOnEOFReader struct {
	data  []byte
	done  bool
	onEOF func()
}

func (r *cancelOnEOFReader) Read(p []byte) (int, error) {
	if !r.done {
		r.done = true
		n := copy(p, r.data)
		return n, nil
	}
	r.onEOF()
	return 0, io.EOF
}

func (r *cancelOnEOFReader) Close() error { return nil }

type cancelDuringReadImage struct {
	image.Image
	onRead func()
	once   sync.Once
}

func (c *cancelDuringReadImage) At(x, y int) color.Color {
	c.once.Do(c.onRead)
	return c.Image.At(x, y)
}

func TestDownloaderFetchAndFavoriteEdgeBranches(t *testing.T) {
	// 1. shouldDeepDeleteOnFailure matrix
	assert.False(t, shouldDeepDeleteOnFailure(nil, false))
	assert.False(t, shouldDeepDeleteOnFailure(context.Canceled, false))
	assert.False(t, shouldDeepDeleteOnFailure(context.DeadlineExceeded, true))
	assert.True(t, shouldDeepDeleteOnFailure(assert.AnError, false))
	assert.False(t, shouldDeepDeleteOnFailure(assert.AnError, true))
	assert.True(t, shouldDeepDeleteOnFailure(os.ErrExist, false))

	downloadsDir := filepath.Join(t.TempDir(), "wallpaper_downloads")
	fm := NewFileManager(downloadsDir)
	require.NoError(t, fm.EnsureDirs())

	// EnsureDirs sweeps orphaned .spice_tmp files at root and 3-level macOS derivative subdirs
	macTmpDir := filepath.Join(downloadsDir, FittedRootDir, QualityDir, StandardDir, "3420x2214")
	require.NoError(t, os.MkdirAll(macTmpDir, 0755))
	orphanRootTmp := filepath.Join(downloadsDir, "interrupted.jpg.12345.spice_tmp")
	orphanMacHardlink := filepath.Join(macTmpDir, "MetMuseum_1.jpg.spice_tmp")
	require.NoError(t, os.WriteFile(orphanRootTmp, []byte("tmp"), 0644))
	require.NoError(t, os.WriteFile(orphanMacHardlink, []byte("tmp"), 0644))
	require.NoError(t, fm.EnsureDirs())
	assertNoSpiceTmpFiles(t, downloadsDir)

	// 2. downloadMasterFile happy path + HeaderProvider + 404 + bad URL + rename failure
	var gotHeader string
	statusCode := http.StatusOK
	jpgPayload := makeTestJPEGBytes(t, 1600, 1200)
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotHeader = r.Header.Get("X-Test-Auth")
		w.WriteHeader(statusCode)
		if statusCode == http.StatusOK {
			_, _ = w.Write(jpgPayload)
		}
	}))
	defer ts.Close()

	hp := &headerTestProvider{}
	wp := &Plugin{httpClient: ts.Client(), fm: fm}

	okMaster := filepath.Join(downloadsDir, "ok_master.jpg")
	gotPath, err := wp.downloadMasterFile(context.Background(), ts.Client(), ts.URL+"/ok.jpg", okMaster, hp)
	require.NoError(t, err)
	assert.Equal(t, okMaster, gotPath)
	assert.Equal(t, "spice-token", gotHeader)
	assert.FileExists(t, okMaster)

	// Rename failure when target path is an existing directory
	dirTarget := filepath.Join(downloadsDir, "dir_collision.jpg")
	require.NoError(t, os.MkdirAll(dirTarget, 0755))
	_, err = wp.downloadMasterFile(context.Background(), ts.Client(), ts.URL+"/ok.jpg", dirTarget, hp)
	require.Error(t, err)
	assertNoSpiceTmpFiles(t, downloadsDir)

	// Missing parent directory
	_, err = wp.downloadMasterFile(context.Background(), ts.Client(), ts.URL+"/ok.jpg", filepath.Join(downloadsDir, "no_such_dir", "x.jpg"), hp)
	require.Error(t, err)

	// Invalid request URL
	_, err = wp.downloadMasterFile(context.Background(), ts.Client(), "://bad-url", okMaster, hp)
	require.Error(t, err)

	// Non-200 status
	statusCode = http.StatusNotFound
	_, err = wp.downloadMasterFile(context.Background(), ts.Client(), ts.URL+"/404.jpg", filepath.Join(downloadsDir, "404.jpg"), hp)
	require.ErrorContains(t, err, "status 404")

	// 3. saveImageAtomic edge branches (unknown extension fallback, missing dir, rename collision, encode error, post-encode cancel)
	sample := image.NewRGBA(image.Rect(0, 0, 32, 32))
	unknownExtTarget := filepath.Join(downloadsDir, "fallback_ext.unknown")
	require.NoError(t, saveImageAtomic(context.Background(), sample, unknownExtTarget))
	assert.FileExists(t, unknownExtTarget)

	assert.Error(t, saveImageAtomic(context.Background(), sample, filepath.Join(downloadsDir, "missing_parent", "a.jpg")))
	assert.Error(t, saveImageAtomic(context.Background(), sample, dirTarget))
	// >65535px width triggers jpeg.Encode failure ("image is too large") and cleans up .spice_tmp
	assert.Error(t, saveImageAtomic(context.Background(), image.NewRGBA(image.Rect(0, 0, 65536, 1)), filepath.Join(downloadsDir, "too_wide_encode.jpg")))
	// Context cancelled during pixel read (after os.Create, before os.Rename) cleans up .spice_tmp
	postEncCtx, cancelPostEnc := context.WithCancel(context.Background())
	postEncImg := &cancelDuringReadImage{Image: sample, onRead: cancelPostEnc}
	assert.ErrorIs(t, saveImageAtomic(postEncCtx, postEncImg, filepath.Join(downloadsDir, "post_encode_cancel.jpg")), context.Canceled)

	// downloadMasterFile cancelled right as response body finishes (io.Copy == nil, ctx.Err() != nil)
	postCopyCtx, cancelPostCopy := context.WithCancel(context.Background())
	eofClient := &http.Client{Transport: &cancelOnEOFTransport{onEOF: cancelPostCopy}}
	_, err = wp.downloadMasterFile(postCopyCtx, eofClient, "http://example.local/cancel.jpg", filepath.Join(downloadsDir, "post_copy_cancel.jpg"), hp)
	assert.ErrorIs(t, err, context.Canceled)
	assertNoSpiceTmpFiles(t, downloadsDir)

	// 4. ProcessImageJob: AvoidSet + full happy path (dimension probing, VirtualFramed flag, rejected second monitor, non-0 monitor primary fallback, favoriter)
	prefs := NewMockPreferences()
	prefs.SetString(SmartFitModePrefKey, "Quality")
	prefs.SetBool(FaceCropPrefKey, false)
	cfg := &Config{
		Preferences: prefs,
		AvoidSet:    make(map[string]bool),
	}
	cfg.AddToAvoidSet("Avoid_1")

	mockOS := &MockOS{}
	mockOS.On("GetMonitors").Return([]Monitor{
		{ID: 1, Name: "Secondary1", Rect: image.Rect(0, 0, 1920, 1080)},
		{ID: 2, Name: "Secondary2", Rect: image.Rect(1920, 0, 2920, 2000)},
	}, nil)

	mockFav := &mockDeepDeleteFavoriter{}
	mockFav.On("IsFavorited", mock.Anything).Return(true)

	proc := &funcImageProcessor{
		fitFn: func(fctx context.Context, _ image.Image, targetW, targetH int, _ provider.TuningOptions) (image.Image, error) {
			if targetW == 1000 {
				return nil, os.ErrInvalid // non-cancel fit error
			}
			if framedPtr, ok := fctx.Value(provider.VirtualFramedKey).(*bool); ok && framedPtr != nil {
				*framedPtr = true
			}
			return image.NewRGBA(image.Rect(0, 0, targetW, targetH)), nil
		},
	}

	wpFull := &Plugin{
		cfg:          cfg,
		fm:           fm,
		os:           mockOS,
		imgProcessor: proc,
		favoriter:    mockFav,
	}

	_, err = wpFull.ProcessImageJob(context.Background(), DownloadJob{
		Image: provider.Image{ID: "Avoid_1", Provider: "SMK"},
	})
	require.ErrorContains(t, err, "in avoid set")

	happyID := "SMK_Happy1"
	require.NoError(t, os.WriteFile(filepath.Join(downloadsDir, happyID+".jpg"), jpgPayload, 0644))
	resImg, err := wpFull.ProcessImageJob(context.Background(), DownloadJob{
		Ctx: context.Background(),
		Image: provider.Image{
			ID:              happyID,
			Provider:        "SMK",
			ProcessingFlags: map[string]bool{"StaleFlag": true},
		},
	})
	require.NoError(t, err)
	assert.Equal(t, 1600, resImg.Width)
	assert.Equal(t, 1200, resImg.Height)
	assert.True(t, resImg.IsFavorited)
	assert.True(t, resImg.ProcessingFlags["VirtualFramed:1920x1080"])
	assert.NotEmpty(t, resImg.FilePath)

	// 5. ToggleFavorite guard & error branches + FetchNewImages guard branches
	wpGuard := &Plugin{
		fetchingInProgress: util.NewSafeBool(),
	}
	wpGuard.ToggleFavorite(provider.Image{})                   // empty ID
	wpGuard.ToggleFavorite(provider.Image{ID: "no_favoriter"}) // nil favoriter

	errFav := &mockDeepDeleteFavoriter{}
	errFav.On("RemoveFavorite", mock.Anything).Return(assert.AnError)
	errFav.On("AddFavorite", mock.Anything).Return(assert.AnError)
	wpGuard.favoriter = errFav
	wpGuard.ToggleFavorite(provider.Image{ID: "err_rm", IsFavorited: true})
	wpGuard.ToggleFavorite(provider.Image{ID: "err_add", IsFavorited: false})

	wpGuard.FetchNewImages(false) // nil cfg / jobSubmitter skip
	wpGuard.fetchingInProgress.Set(true)
	wpGuard.FetchNewImages(false) // already-in-progress skip

	// Exercise generateMissingDerivatives remaining branches (ctx cancelled at loop top, incompatible monitor skip, rejected fit error, non-cancel save error)
	masterForGen := filepath.Join(downloadsDir, happyID+".jpg")
	cancelledLoopCtx, cancelLoop := context.WithCancel(context.Background())
	cancelLoop()
	assert.ErrorIs(t, wpFull.generateMissingDerivatives(cancelledLoopCtx, provider.Image{ID: happyID}, masterForGen, "fitted/q/s", ".jpg", []Resolution{{Width: 800, Height: 600}}, map[string]string{}), context.Canceled)

	wpGen := &Plugin{
		cfg: cfg,
		fm:  fm,
		os:  mockOS,
		imgProcessor: &funcImageProcessor{
			checkFn: func(_, _, targetW, _ int) error {
				if targetW == 640 {
					return assert.AnError
				}
				return nil
			},
			fitFn: func(_ context.Context, _ image.Image, targetW, targetH int, _ provider.TuningOptions) (image.Image, error) {
				switch targetW {
				case 800:
					return nil, errors.New("rejected: aspect mismatch")
				case 1024:
					return image.NewRGBA(image.Rect(0, 0, 0, 0)), nil // 0x0 triggers non-cancel png.Encode error in saveImageAtomic
				default:
					return image.NewRGBA(image.Rect(0, 0, targetW, targetH)), nil
				}
			},
		},
	}
	genPaths := map[string]string{}
	require.NoError(t, wpGen.generateMissingDerivatives(
		context.Background(),
		provider.Image{ID: "GenBranches"},
		masterForGen,
		filepath.Join(FittedRootDir, QualityDir, StandardDir),
		DerivativeExt,
		[]Resolution{
			{Width: 640, Height: 480, Monitors: []int{0}},
			{Width: 800, Height: 600, Monitors: []int{1}},
			{Width: 1024, Height: 768, Monitors: []int{2}},
			{Width: 1280, Height: 720, Monitors: []int{0}},
		},
		genPaths,
	))
	assert.Contains(t, genPaths, "1280x720")

	// ProcessImageJob: ensureMaster failure with non-nil provider + probed dimensions rejected across all monitors
	_, err = wpGen.ProcessImageJob(context.Background(), DownloadJob{
		Image:    provider.Image{ID: "MissingRemote", Path: "://invalid-url", Provider: "HeaderProv"},
		Provider: hp,
	})
	assert.ErrorContains(t, err, "HeaderProv")

	probeRejectID := "ProbeReject_1"
	require.NoError(t, os.WriteFile(filepath.Join(downloadsDir, probeRejectID+".jpg"), jpgPayload, 0644))
	mockOS640 := &MockOS{}
	mockOS640.On("GetMonitors").Return([]Monitor{{ID: 0, Rect: image.Rect(0, 0, 640, 480)}}, nil)
	wpGen.os = mockOS640
	_, err = wpGen.ProcessImageJob(context.Background(), DownloadJob{
		Image: provider.Image{
			ID:              probeRejectID,
			Provider:        "SMK",
			ProcessingFlags: map[string]bool{"incompatible:640x480": true},
		},
	})
	assert.ErrorContains(t, err, "fits zero monitors")

	// FetchNewImages: ThrottledProvider skip
	throttled := &MockThrottledProvider{}
	throttled.On("ID").Return("ThrottledMuseum").Maybe()
	throttled.On("IsThrottled").Return(true)
	mockPipe := &MockPipeline{}
	mockPipe.On("Submit", mock.Anything, mock.Anything).Return(true).Maybe()
	wpThrottled := &Plugin{
		cfg: &Config{
			Preferences: prefs,
			Queries:     []ImageQuery{{ID: "qt", Provider: "ThrottledMuseum", Active: true, URL: "u"}},
		},
		providers:          map[string]provider.ImageProvider{"ThrottledMuseum": throttled},
		fetchingInProgress: util.NewSafeBool(),
		interrupt:          util.NewSafeBool(),
		jobSubmitter:       mockPipe,
	}
	wpThrottled.FetchNewImages(false)
	require.Eventually(t, func() bool { return !wpThrottled.fetchingInProgress.Value() }, 2*time.Second, 10*time.Millisecond)
}

func TestProcessImageJob_ConcurrentSameIDDoesNotCollideOrDeepDelete(t *testing.T) {
	downloadsDir := filepath.Join(t.TempDir(), "wallpaper_downloads")
	fm := NewFileManager(downloadsDir)
	require.NoError(t, fm.EnsureDirs())

	// EnsureDirs sweeps orphaned .spice_tmp files at root and 3-level macOS derivative subdirs
	macTmpDir := filepath.Join(downloadsDir, FittedRootDir, QualityDir, StandardDir, "3420x2214")
	require.NoError(t, os.MkdirAll(macTmpDir, 0755))
	orphanRootTmp := filepath.Join(downloadsDir, "interrupted.jpg.12345.spice_tmp")
	orphanMacHardlink := filepath.Join(macTmpDir, "MetMuseum_1.jpg.spice_tmp")
	require.NoError(t, os.WriteFile(orphanRootTmp, []byte("tmp"), 0644))
	require.NoError(t, os.WriteFile(orphanMacHardlink, []byte("tmp"), 0644))
	require.NoError(t, fm.EnsureDirs())
	assertNoSpiceTmpFiles(t, downloadsDir)

	imgID := "StatensMuseumForKunst_KMSr157"
	masterPath := filepath.Join(downloadsDir, imgID+".jpg")
	require.NoError(t, os.WriteFile(masterPath, makeTestJPEGBytes(t, 2400, 1800), 0644))

	prefs := NewMockPreferences()
	prefs.SetString(SmartFitModePrefKey, "Quality")
	prefs.SetBool(FaceCropPrefKey, false)

	mockOS := &MockOS{}
	mockOS.On("GetMonitors").Return([]Monitor{
		{ID: 0, Name: "Primary", Rect: image.Rect(0, 0, 1920, 1080)},
	}, nil)

	var fitCalls atomic.Int32
	proc := &funcImageProcessor{
		fitFn: func(_ context.Context, _ image.Image, targetW, targetH int, _ provider.TuningOptions) (image.Image, error) {
			fitCalls.Add(1)
			time.Sleep(40 * time.Millisecond) // Widen overlap window so concurrent workers collide without per-ID locking
			return image.NewRGBA(image.Rect(0, 0, targetW, targetH)), nil
		},
	}

	wp := &Plugin{
		cfg:          &Config{Preferences: prefs, AvoidSet: make(map[string]bool)},
		fm:           fm,
		os:           mockOS,
		imgProcessor: proc,
	}

	const workers = 4
	var wg sync.WaitGroup
	errs := make([]error, workers)
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func(idx int) {
			defer wg.Done()
			_, errs[idx] = wp.ProcessImageJob(context.Background(), DownloadJob{
				Ctx:   context.Background(),
				Image: provider.Image{ID: imgID, Provider: "StatensMuseumForKunst", Width: 2400, Height: 1800},
			})
		}(i)
	}
	wg.Wait()
	fm.WaitTimeout(2 * time.Second)

	for i, err := range errs {
		assert.NoError(t, err, "worker %d should succeed without .spice_tmp sharing collision", i)
	}
	assert.Equal(t, int32(1), fitCalls.Load(), "Per-ID serialization must avoid redundant concurrent FitImage work for the same artwork")
	assert.FileExists(t, masterPath, "Master file must never be DeepDeleted by a concurrent worker")
	assertNoSpiceTmpFiles(t, downloadsDir)

	// Verify stripSpiceTmpSuffix normalizes both legacy and os.CreateTemp names
	assert.Equal(t, "SMK_1.jpg", stripSpiceTmpSuffix("SMK_1.jpg"))
	assert.Equal(t, "SMK_1.jpg", stripSpiceTmpSuffix("SMK_1.jpg.spice_tmp"))
	assert.Equal(t, "SMK_1.jpg", stripSpiceTmpSuffix("SMK_1.jpg.987654321.spice_tmp"))
	assert.Equal(t, "SMK_1.jpg.tag", stripSpiceTmpSuffix("SMK_1.jpg.tag.spice_tmp"))

	// Verify acquireImageJobSlot unblocks immediately when waiting context is cancelled
	var nilCtx context.Context
	rel, err := wp.acquireImageJobSlot(nilCtx, "lock_test")
	require.NoError(t, err)
	waitCtx, cancelWait := context.WithCancel(context.Background())
	cancelWait()
	_, err = wp.acquireImageJobSlot(waitCtx, "lock_test")
	assert.ErrorIs(t, err, context.Canceled)
	rel()
	emptyRel, err := wp.acquireImageJobSlot(context.Background(), "")
	require.NoError(t, err)
	emptyRel()
}

func TestProcessImageJob_SaveIOErrorDoesNotDeepDeleteExistingMaster(t *testing.T) {
	downloadsDir := filepath.Join(t.TempDir(), "wallpaper_downloads")
	fm := NewFileManager(downloadsDir)
	require.NoError(t, fm.EnsureDirs())

	// EnsureDirs sweeps orphaned .spice_tmp files at root and 3-level macOS derivative subdirs
	macTmpDir := filepath.Join(downloadsDir, FittedRootDir, QualityDir, StandardDir, "3420x2214")
	require.NoError(t, os.MkdirAll(macTmpDir, 0755))
	orphanRootTmp := filepath.Join(downloadsDir, "interrupted.jpg.12345.spice_tmp")
	orphanMacHardlink := filepath.Join(macTmpDir, "MetMuseum_1.jpg.spice_tmp")
	require.NoError(t, os.WriteFile(orphanRootTmp, []byte("tmp"), 0644))
	require.NoError(t, os.WriteFile(orphanMacHardlink, []byte("tmp"), 0644))
	require.NoError(t, fm.EnsureDirs())
	assertNoSpiceTmpFiles(t, downloadsDir)

	imgID := "SMK_SaveErrPreserve"
	masterPath := filepath.Join(downloadsDir, imgID+".jpg")
	require.NoError(t, os.WriteFile(masterPath, makeTestJPEGBytes(t, 2400, 1800), 0644))

	prefs := NewMockPreferences()
	prefs.SetString(SmartFitModePrefKey, "Quality")
	prefs.SetBool(FaceCropPrefKey, false)

	mockOS := &MockOS{}
	mockOS.On("GetMonitors").Return([]Monitor{
		{ID: 0, Name: "Primary", Rect: image.Rect(0, 0, 1920, 1080)},
	}, nil)

	wp := &Plugin{
		cfg: &Config{Preferences: prefs, AvoidSet: make(map[string]bool)},
		fm:  fm,
		os:  mockOS,
		imgProcessor: &funcImageProcessor{
			fitFn: func(_ context.Context, _ image.Image, _, _ int, _ provider.TuningOptions) (image.Image, error) {
				// >65535px width causes jpeg.Encode error inside saveImageAtomic (an I/O/encode error, NOT aspect incompatibility)
				return image.NewRGBA(image.Rect(0, 0, 65536, 1)), nil
			},
		},
	}

	_, err := wp.ProcessImageJob(context.Background(), DownloadJob{
		Ctx:   context.Background(),
		Image: provider.Image{ID: imgID, Provider: "SMK", Width: 2400, Height: 1800},
	})
	require.Error(t, err)
	assert.NotContains(t, err.Error(), "incompatible", "Save/encode failure must not be mislabeled as aspect incompatibility")
	fm.WaitTimeout(2 * time.Second)
	assert.FileExists(t, masterPath, "Pre-existing cached master must survive a transient derivative save error")
	assertNoSpiceTmpFiles(t, downloadsDir)
}

func TestAllMonitorDerivativesExist_SkipsAllIncompatibleZeroDerivativeShell(t *testing.T) {
	store := NewImageStore()
	store.SetAsyncSave(false)

	// Artwork already evaluated and verified incompatible with BOTH connected monitors (0 derivatives)
	rejectedID := "NationalPalaceMuseum_1499"
	store.Add(provider.Image{
		ID:              rejectedID,
		Provider:        "NationalPalaceMuseum",
		SourceQueryID:   "q_npm",
		DerivativePaths: nil,
		ProcessingFlags: map[string]bool{
			"incompatible:3440x1440": true,
			"incompatible:1600x2560": true,
		},
	})

	// Freshly invalidated artwork (0 derivatives, NO incompatible tags — needs backlog healing!)
	invalidatedID := "NationalPalaceMuseum_374"
	store.Add(provider.Image{
		ID:              invalidatedID,
		Provider:        "NationalPalaceMuseum",
		SourceQueryID:   "q_npm",
		DerivativePaths: map[string]string{},
		ProcessingFlags: map[string]bool{"SmartFit": true},
	})

	mockOS := &MockOS{}
	mockOS.On("GetMonitors").Return([]Monitor{
		{ID: 0, Name: "UW", Rect: image.Rect(0, 0, 3440, 1440)},
		{ID: 1, Name: "Portrait", Rect: image.Rect(3440, 0, 5040, 2560)},
	}, nil)

	var submitted []string
	mockPipe := &MockPipeline{}
	mockPipe.On("Submit", mock.Anything, mock.Anything).Run(func(args mock.Arguments) {
		submitted = append(submitted, args.Get(1).(DownloadJob).Image.ID)
	}).Return(true)

	npmProv := &callbackImageProvider{
		id:       "NationalPalaceMuseum",
		provType: provider.TypeMuseum,
		fetchFn: func(_ context.Context, _ string, _ int) ([]provider.Image, error) {
			return []provider.Image{
				{ID: "1499", Path: "https://npm.example/1499.jpg"},
				{ID: "374", Path: "https://npm.example/374.jpg"},
			}, nil
		},
	}

	wp := &Plugin{
		cfg: &Config{
			Preferences: NewMockPreferences(),
			AvoidSet:    make(map[string]bool),
		},
		store:            store,
		os:               mockOS,
		jobSubmitter:     mockPipe,
		queryPages:       make(map[string]*util.SafeCounter),
		queryContexts:    make(map[string]context.Context),
		queryCancelFuncs: make(map[string]context.CancelFunc),
	}

	totalQueued := util.NewSafeInt()
	var sourcesMu sync.Mutex
	activeSources := make(map[string]bool)
	wp.fetchFromProvider(
		context.Background(),
		ImageQuery{ID: "q_npm", Provider: "NationalPalaceMuseum", Active: true, URL: "npm_masterpieces"},
		npmProv,
		false,
		&sourcesMu,
		activeSources,
		totalQueued,
		nil,
	)

	assert.Equal(t, []string{invalidatedID}, submitted,
		"Already-verified zero-monitor-compatible shells must be skipped on page wrap, while invalidated shells still heal")
	assert.Equal(t, 1, totalQueued.Value())
}

func TestFetchNotification_SilentOnBackgroundTopUpWhenPoolNonEmpty(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	store := NewImageStore()
	mockMgr := &MockPluginManager{}
	var toastMu sync.Mutex
	var toasts []string
	mockMgr.On("NotifyUser", "Wallpaper Fetch", mock.Anything).Run(func(args mock.Arguments) {
		toastMu.Lock()
		toasts = append(toasts, args.String(1))
		toastMu.Unlock()
	}).Maybe()

	mockOS := &MockOS{}
	mockOS.On("GetMonitors").Return([]Monitor{}, nil).Maybe()

	var submitted atomic.Int32
	mockPipe := &MockPipeline{}
	mockPipe.On("Submit", mock.Anything, mock.Anything).Run(func(_ mock.Arguments) {
		submitted.Add(1)
	}).Return(true)

	seq := atomic.Int32{}
	prov := &callbackImageProvider{
		id:       "TestMuseum",
		provType: provider.TypeMuseum,
		fetchFn: func(_ context.Context, _ string, _ int) ([]provider.Image, error) {
			n := seq.Add(1)
			return []provider.Image{{ID: filepath.Base(os.TempDir()) + string(rune('a'+n)), Path: "https://museum.example/x.jpg"}}, nil
		},
	}

	wp := &Plugin{
		cfg: &Config{
			Preferences: NewMockPreferences(),
			AvoidSet:    make(map[string]bool),
			Queries:     []ImageQuery{{ID: "q1", Provider: "TestMuseum", Active: true, URL: "u"}},
		},
		providers:          map[string]provider.ImageProvider{"TestMuseum": prov},
		queryPages:         make(map[string]*util.SafeCounter),
		fetchingInProgress: util.NewSafeBool(),
		interrupt:          util.NewSafeBool(),
		store:              store,
		ctx:                ctx,
		cancel:             cancel,
		queryContexts:      make(map[string]context.Context),
		queryCancelFuncs:   make(map[string]context.CancelFunc),
		manager:            mockMgr,
		Monitors:           make(map[int]*MonitorController),
		os:                 mockOS,
		jobSubmitter:       mockPipe,
	}

	// 1. Cold start (UsableCount == 0, force == false): MUST notify user
	wp.FetchNewImages(false)
	require.Eventually(t, func() bool {
		return submitted.Load() == 1 && !wp.fetchingInProgress.Value()
	}, 2*time.Second, 10*time.Millisecond)
	toastMu.Lock()
	assert.Len(t, toasts, 1, "Cold-start fetch (UsableCount == 0) must notify user")
	toastMu.Unlock()

	// Populate 1 usable wallpaper in store so pool is non-empty
	store.Add(provider.Image{
		ID:              "TestMuseum_cached",
		FilePath:        "/fitted/3440x1440/cached.jpg",
		DerivativePaths: map[string]string{"3440x1440": "/fitted/3440x1440/cached.jpg"},
	})
	require.Equal(t, 1, store.UsableCount())

	// 2. Routine background top-up (UsableCount > 0, force == false): MUST be silent!
	wp.FetchNewImages(false)
	require.Eventually(t, func() bool {
		return submitted.Load() == 2 && !wp.fetchingInProgress.Value()
	}, 2*time.Second, 10*time.Millisecond)
	time.Sleep(30 * time.Millisecond)
	toastMu.Lock()
	assert.Len(t, toasts, 1, "Background top-up fetch (force=false, UsableCount>0) must NOT pop OS toast")
	toastMu.Unlock()

	// 3. Explicit refresh (UsableCount > 0, force == true): MUST notify user
	wp.FetchNewImages(true)
	require.Eventually(t, func() bool {
		toastMu.Lock()
		defer toastMu.Unlock()
		return submitted.Load() == 3 && len(toasts) == 2
	}, 2*time.Second, 10*time.Millisecond)
}

func TestRequestFetch_ProgressiveBackoffOnDryStarvation(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	store := NewImageStore()
	for i := 0; i < 10; i++ {
		id := "valid_" + string(rune('a'+i))
		store.Add(provider.Image{
			ID:              id,
			FilePath:        "/fitted/3440x1440/" + id + ".jpg",
			DerivativePaths: map[string]string{"3440x1440": "/fitted/3440x1440/" + id + ".jpg"},
		})
	}

	var fetchRuns atomic.Int32
	dryProv := &callbackImageProvider{
		id:       "DryMuseum",
		provType: provider.TypeMuseum,
		fetchFn: func(_ context.Context, _ string, _ int) ([]provider.Image, error) {
			fetchRuns.Add(1)
			return nil, nil
		},
	}
	mockOS := &MockOS{}
	mockOS.On("GetMonitors").Return([]Monitor{}, nil).Maybe()

	wp := &Plugin{
		cfg: &Config{
			Preferences: NewMockPreferences(),
			AvoidSet:    make(map[string]bool),
			Queries:     []ImageQuery{{ID: "q_dry", Provider: "DryMuseum", Active: true, URL: "dry"}},
		},
		providers:          map[string]provider.ImageProvider{"DryMuseum": dryProv},
		queryPages:         make(map[string]*util.SafeCounter),
		queryContexts:      make(map[string]context.Context),
		queryCancelFuncs:   make(map[string]context.CancelFunc),
		ctx:                ctx,
		cancel:             cancel,
		os:                 mockOS,
		jobSubmitter:       &MockPipeline{},
		gateSuppressed:     util.NewSafeBool(),
		fetchingInProgress: util.NewSafeBool(),
		interrupt:          util.NewSafeBool(),
		store:              store,
	}

	rewindLastTrigger := func(ago time.Duration) time.Time {
		wp.downloadMutex.Lock()
		defer wp.downloadMutex.Unlock()
		past := time.Now().Add(-ago)
		wp.lastTriggerTime = past
		return past
	}
	hasInFlightQuery := func() bool {
		busy := false
		wp.inFlightQueries.Range(func(_, _ any) bool {
			busy = true
			return false
		})
		return busy
	}
	waitFetchCount := func(expected int32) {
		require.Eventually(t, func() bool {
			return fetchRuns.Load() == expected && !wp.fetchingInProgress.Value() && !hasInFlightQuery()
		}, 2*time.Second, 5*time.Millisecond)
	}

	// Trigger #1 (initial): proceeds immediately
	wp.RequestFetch()
	waitFetchCount(1)
	require.False(t, wp.lastTriggerTime.IsZero())

	// Simulate dry fetch: 3 incompatible tombstones added (Count grows 10->13, but UsableCount stays 10!)
	// and SeenCount advances as primary monitor rotates.
	for i := 0; i < 3; i++ {
		store.Add(provider.Image{
			ID:              "tomb_" + string(rune('a'+i)),
			ProcessingFlags: map[string]bool{"incompatible:1600x2560": true},
		})
	}
	store.MarkSeen("/fitted/3440x1440/valid_a.jpg")

	// Streak 0 -> 1m cooldown: blocked at 30s, allowed at 61s
	t30s := rewindLastTrigger(30 * time.Second)
	wp.RequestFetch()
	assert.Equal(t, int32(1), fetchRuns.Load(), "Must block at 30s during 1m cooldown")
	assert.Equal(t, t30s, wp.lastTriggerTime)

	t61s := rewindLastTrigger(61 * time.Second)
	wp.RequestFetch()
	waitFetchCount(2)
	assert.True(t, wp.lastTriggerTime.After(t61s), "Must allow retry after 1m cooldown")

	// Streak 1 -> 5m cooldown: blocked at 4m, allowed at 5m+1s (even if SeenCount advances again!)
	store.MarkSeen("/fitted/3440x1440/valid_b.jpg")
	t4m := rewindLastTrigger(4 * time.Minute)
	wp.RequestFetch()
	assert.Equal(t, int32(2), fetchRuns.Load(), "Second consecutive dry fetch must escalate backoff to 5m")
	assert.Equal(t, t4m, wp.lastTriggerTime)

	t5m := rewindLastTrigger(5*time.Minute + time.Second)
	wp.RequestFetch()
	waitFetchCount(3)
	assert.True(t, wp.lastTriggerTime.After(t5m), "Must allow retry after 5m cooldown")

	// Streak 2 -> 15m cooldown: blocked at 14m, allowed at 15m+1s
	store.MarkSeen("/fitted/3440x1440/valid_c.jpg")
	t14m := rewindLastTrigger(14 * time.Minute)
	wp.RequestFetch()
	assert.Equal(t, int32(3), fetchRuns.Load(), "Third consecutive dry fetch must escalate backoff to 15m")
	assert.Equal(t, t14m, wp.lastTriggerTime)

	t15m := rewindLastTrigger(15*time.Minute + time.Second)
	wp.RequestFetch()
	waitFetchCount(4)
	assert.True(t, wp.lastTriggerTime.After(t15m), "Must allow retry after 15m cooldown")

	// Streak 3 -> 60m cooldown: blocked at 59m, allowed at 60m+1s
	store.MarkSeen("/fitted/3440x1440/valid_d.jpg")
	t59m := rewindLastTrigger(59 * time.Minute)
	wp.RequestFetch()
	assert.Equal(t, int32(4), fetchRuns.Load(), "Fourth consecutive dry fetch must escalate backoff to 60m")
	assert.Equal(t, t59m, wp.lastTriggerTime)

	t60m := rewindLastTrigger(60*time.Minute + time.Second)
	wp.RequestFetch()
	waitFetchCount(5)
	assert.True(t, wp.lastTriggerTime.After(t60m), "Must allow retry after 60m cooldown")

	// Recovery A: CancelFetchContext() (Apply Changes / Disable Query / Clear Cache) resets backoff immediately!
	t2s := rewindLastTrigger(2 * time.Second)
	wp.CancelFetchContext()
	wp.RequestFetch()
	waitFetchCount(6)
	assert.True(t, wp.lastTriggerTime.After(t2s), "CancelFetchContext must reset dry-source backoff immediately")

	// Recovery B: onQueryEnabled() runs single-query FetchQueryByID AND sets starvationReset so the
	// next untargeted RequestFetch immediately bypasses the 60m dry-source backoff!
	rewindLastTrigger(2 * time.Second)
	wp.onQueryEnabled("q_dry")
	waitFetchCount(7)
	t2sAfterEnable := rewindLastTrigger(2 * time.Second)
	wp.RequestFetch()
	waitFetchCount(8)
	assert.True(t, wp.lastTriggerTime.After(t2sAfterEnable), "onQueryEnabled must reset dry-source backoff for next RequestFetch")

	// Escalate streak once more (streak 0 -> 1 -> 5m cooldown), then verify Recovery C: UsableCount growing resets dry-source backoff!
	t65s := rewindLastTrigger(65 * time.Second)
	wp.RequestFetch()
	waitFetchCount(9)
	assert.True(t, wp.lastTriggerTime.After(t65s))

	// Usable image arrives (UsableCount 10 -> 11) and user views another wallpaper
	store.Add(provider.Image{
		ID:              "valid_new",
		FilePath:        "/fitted/1600x2560/valid_new.jpg",
		DerivativePaths: map[string]string{"1600x2560": "/fitted/1600x2560/valid_new.jpg"},
	})
	store.MarkSeen("/fitted/1600x2560/valid_new.jpg")

	t20s := rewindLastTrigger(20 * time.Second) // < 5m backoff, proving streak reset when UsableCount grew!
	wp.RequestFetch()
	waitFetchCount(10)
	assert.True(t, wp.lastTriggerTime.After(t20s), "Growing UsableCount must clear dry-source backoff")

	// Burst debounce (<15s with unchanged SeenCount) still protects against simultaneous multi-monitor triggers
	store.Add(provider.Image{
		ID:              "valid_new2",
		FilePath:        "/fitted/1600x2560/valid_new2.jpg",
		DerivativePaths: map[string]string{"1600x2560": "/fitted/1600x2560/valid_new2.jpg"},
	})
	t5s := rewindLastTrigger(5 * time.Second)
	wp.RequestFetch()
	assert.Equal(t, int32(10), fetchRuns.Load(), "Simultaneous multi-monitor burst (<15s, same SeenCount) must still debounce")
	assert.Equal(t, t5s, wp.lastTriggerTime)
}
