//go:build !linux

package wallpaper

import (
	"context"
	"fmt"
	"image"
	"image/color"
	"image/jpeg"
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"

	"github.com/dixieflatline76/Spice/v3/pkg/provider"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestConfig_PerMonitorQueryPersistenceAndNormalization(t *testing.T) {
	ResetConfig()
	prefs := NewMockPreferences()
	cfg := GetConfig(prefs)
	cfg.SetEditionPolicy(EditionPolicy{Lite: false})
	cfg.Queries = nil

	qID, err := cfg.AddImageQuery("Ultrawide Space", "https://wallhaven.cc/search?q=space", true)
	require.NoError(t, err)
	assert.False(t, cfg.HasMonitorScopedQueries())
	assert.True(t, cfg.IsQueryAllowedOnMonitor(qID, `\\?\DISPLAY#DELA1#1`))
	assert.True(t, cfg.IsQueryAllowedOnMonitor(qID, `\\?\DISPLAY#LGD2#2`))

	// Set unsorted, duplicate, whitespace-padded monitor targets
	err = cfg.SetQueryTargetMonitors(qID, []string{"  mon-b ", "mon-a", "mon-b", ""})
	require.NoError(t, err)
	assert.True(t, cfg.HasMonitorScopedQueries())
	assert.Equal(t, []string{"mon-a", "mon-b"}, cfg.GetQueryTargetMonitors(qID))
	assert.True(t, cfg.IsQueryAllowedOnMonitor(qID, "mon-a"))
	assert.True(t, cfg.IsQueryAllowedOnMonitor(qID, "mon-b"))
	assert.False(t, cfg.IsQueryAllowedOnMonitor(qID, "mon-c"))

	// RecordKnownMonitors + legacy localizedName MonitorPauseStates migration
	cfg.SetMonitorPaused("LG UltraFine", true)
	cfg.RecordKnownMonitors([]Monitor{
		{ID: 0, Name: "U34G2G1", DevicePath: "mon-a", Rect: image.Rect(0, 0, 3440, 1440), Primary: true},
		{ID: 1, Name: "LG UltraFine", DevicePath: "cgdisplay-1e6d-5b11-u1", Rect: image.Rect(0, 0, 1600, 2560)},
	})
	assert.True(t, cfg.IsMonitorPaused("cgdisplay-1e6d-5b11-u1"), "Legacy localizedName pause state should migrate to hardware DeviceKey")
	assert.False(t, cfg.IsMonitorPaused("LG UltraFine"), "Legacy localizedName key should be cleaned up after migration")

	// Reload from Preferences JSON and verify full round-trip
	ResetConfig()
	reloaded := GetConfig(prefs)
	reloaded.SetEditionPolicy(EditionPolicy{Lite: false})
	assert.Equal(t, []string{"mon-a", "mon-b"}, reloaded.GetQueryTargetMonitors(qID))
	known := reloaded.GetKnownMonitors()
	assert.Contains(t, known["mon-a"], "3440x1440")
	assert.Contains(t, known["cgdisplay-1e6d-5b11-u1"], "1600x2560")

	// Reset back to All Displays
	require.NoError(t, reloaded.SetQueryTargetMonitors(qID, nil))
	assert.Nil(t, reloaded.GetQueryTargetMonitors(qID))
	assert.False(t, reloaded.HasMonitorScopedQueries())
	assert.True(t, reloaded.IsQueryAllowedOnMonitor(qID, "mon-c"))
}

func TestConfig_CuratedQueryUpsertOrderIndependence(t *testing.T) {
	ResetConfig()
	prefs := NewMockPreferences()
	cfg := GetConfig(prefs)
	cfg.SetEditionPolicy(EditionPolicy{Lite: false})
	cfg.Queries = nil

	// Order A: DisplayTargetItem ApplyFunc runs BEFORE BoolItem ApplyFunc on a brand-new museum collection
	id1, err := cfg.SetOrCreateCuratedQueryTargets("Hanging Scrolls", "hanging_scrolls", "NationalPalaceMuseum", []string{"mon-portrait"})
	require.NoError(t, err)
	require.NotEmpty(t, id1)
	q, ok := cfg.GetQuery(id1)
	require.True(t, ok)
	assert.False(t, q.Active, "Pre-assigning displays on an unchecked museum row must keep it inactive")
	assert.Equal(t, []string{"mon-portrait"}, q.TargetMonitors)

	id2, err := cfg.SetOrCreateCuratedQueryActive("Hanging Scrolls", "hanging_scrolls", "NationalPalaceMuseum", true)
	require.NoError(t, err)
	assert.Equal(t, id1, id2)
	q, ok = cfg.GetQuery(id1)
	require.True(t, ok)
	assert.True(t, q.Active)
	assert.Equal(t, []string{"mon-portrait"}, q.TargetMonitors, "Activating must preserve pre-staged TargetMonitors")

	// Order B: BoolItem ApplyFunc runs BEFORE DisplayTargetItem ApplyFunc
	id3, err := cfg.SetOrCreateCuratedQueryActive("European Paintings", "european_paintings", "MetMuseum", true)
	require.NoError(t, err)
	id4, err := cfg.SetOrCreateCuratedQueryTargets("European Paintings", "european_paintings", "MetMuseum", []string{"mon-uw"})
	require.NoError(t, err)
	assert.Equal(t, id3, id4)
	qB, ok := cfg.GetQuery(id3)
	require.True(t, ok)
	assert.True(t, qB.Active)
	assert.Equal(t, []string{"mon-uw"}, qB.TargetMonitors)
}

func TestMonitorController_SameResolutionPerDisplayIsolationAndStarvation(t *testing.T) {
	ResetConfig()
	prefs := NewMockPreferences()
	cfg := GetConfig(prefs)
	cfg.SetEditionPolicy(EditionPolicy{Lite: false})
	cfg.Queries = nil

	qLeft, err := cfg.AddImageQuery("Left Landscapes", "https://wallhaven.cc/search?q=forest", true)
	require.NoError(t, err)
	require.NoError(t, cfg.SetQueryTargetMonitors(qLeft, []string{"mon-left"}))

	qRight, err := cfg.AddMetMuseumQuery("Right Portraits", "portraits", true)
	require.NoError(t, err)
	require.NoError(t, cfg.SetQueryTargetMonitors(qRight, []string{"mon-right"}))

	tmpDir := t.TempDir()
	fm := NewFileManager(tmpDir)
	osHelper := &realStatMockSetOS{}
	store := NewImageStore()
	store.SetFileManager(fm, filepath.Join(tmpDir, "cache.json"))
	store.SetOS(osHelper)

	// Create 10 cached 2560x1440 images belonging exclusively to qLeft (well above starvation threshold 5)
	for i := 0; i < 10; i++ {
		id := fmt.Sprintf("Wallhaven_left_%d", i)
		p := filepath.Join(tmpDir, id+".jpg")
		require.NoError(t, os.WriteFile(p, []byte("jpg"), 0600))
		store.Add(provider.Image{
			ID:            id,
			Provider:      "Wallhaven",
			SourceQueryID: qLeft,
			FilePath:      p,
			DerivativePaths: map[string]string{
				"2560x1440": p,
			},
		})
	}

	monLeft := Monitor{ID: 0, Name: "Dell Left", DevicePath: "mon-left", Rect: image.Rect(0, 0, 2560, 1440), Primary: true}
	monRight := Monitor{ID: 1, Name: "Dell Right", DevicePath: "mon-right", Rect: image.Rect(0, 0, 2560, 1440)}

	mcLeft := NewMonitorController(0, monLeft, store, fm, &realStatMockSetOS{}, cfg, nil)
	mcRight := NewMonitorController(1, monRight, store, fm, &realStatMockSetOS{}, cfg, nil)

	var rightFetchCalls atomic.Int32
	mcRight.OnFetchRequest = func() {
		rightFetchCalls.Add(1)
	}

	// Even though raw "2560x1440" bucket has 10 images, mon-right has 0 eligible images -> must starve & request fetch!
	mcRight.next(true)
	assert.True(t, mcRight.State.WaitingForImages, "Monitor 1 must starve when all shared-resolution images belong to Monitor 0")
	assert.Equal(t, int32(1), rightFetchCalls.Load(), "Monitor 1 must trigger starvation fetch")
	assert.Empty(t, mcRight.State.CurrentID)

	// Now add 2 images for qRight in the exact same 2560x1440 bucket
	for i := 0; i < 2; i++ {
		id := fmt.Sprintf("MetMuseum_right_%d", i)
		p := filepath.Join(tmpDir, id+".jpg")
		require.NoError(t, os.WriteFile(p, []byte("jpg"), 0600))
		store.Add(provider.Image{
			ID:            id,
			Provider:      "MetMuseum",
			SourceQueryID: qRight,
			FilePath:      p,
			DerivativePaths: map[string]string{
				"2560x1440": p,
			},
		})
	}

	// Rotate both monitors 15 times and verify strict disjoint isolation
	for step := 0; step < 15; step++ {
		mcLeft.next(true)
		mcRight.next(true)
		assert.Contains(t, mcLeft.State.CurrentID, "Wallhaven_left_")
		assert.Contains(t, mcRight.State.CurrentID, "MetMuseum_right_")
	}

	// Widening qLeft to All Displays immediately makes Wallhaven_left_* eligible on Monitor 1 too
	require.NoError(t, cfg.SetQueryTargetMonitors(qLeft, nil))
	mcRight.updateShuffle()
	assert.Len(t, mcRight.State.ShuffleIDs, 12, "Widening qLeft to All Displays should expose all 12 images to Monitor 1")
}

func TestScopedDerivatives_HealingAndUndockedDormancy(t *testing.T) {
	ResetConfig()
	prefs := NewMockPreferences()
	cfg := GetConfig(prefs)
	cfg.SetEditionPolicy(EditionPolicy{Lite: false})
	cfg.Queries = nil
	cfg.SetSmartFitMode(SmartFitAggressive)
	cfg.SetFaceCropEnabled(false)
	cfg.SetFaceBoostEnabled(false)
	cfg.SetMuseumFraming("MetMuseum", true)

	qPortrait, err := cfg.AddMetMuseumQuery("Portraits", "portraits", true)
	require.NoError(t, err)
	require.NoError(t, cfg.SetQueryTargetMonitors(qPortrait, []string{"mon-vert"}))

	tmpDir := t.TempDir()
	fm := NewFileManager(tmpDir)

	// 1/5 scale of 3440x1440 (688x288) and 1600x2560 (320x512): identical aspect ratios, 25x faster JPEG decode under -race
	dualMonitors := []Monitor{
		{ID: 0, Name: "Ultrawide", DevicePath: "mon-uw", Rect: image.Rect(0, 0, 688, 288), Primary: true},
		{ID: 1, Name: "Vertical", DevicePath: "mon-vert", Rect: image.Rect(0, 0, 320, 512)},
	}
	osStub := &dynamicMonitorStubOS{monitors: dualMonitors}
	store := NewImageStore()
	store.SetFileManager(fm, filepath.Join(tmpDir, "cache.json"))
	store.SetOS(osStub)

	wp := &Plugin{
		cfg:          cfg,
		fm:           fm,
		os:           osStub,
		store:        store,
		imgProcessor: NewVirtualFramer(NewSmartImageProcessor(osStub, cfg, nil), cfg),
	}

	// Write a valid local cached master JPEG (720x1080 >= both 688x288 and 320x512) so ProcessImageJob runs 100% offline
	imgID := "MetMuseum_vermeer_1"
	masterPath, err := fm.GetMasterPath(imgID, ".jpg")
	require.NoError(t, err)
	require.NoError(t, os.MkdirAll(filepath.Dir(masterPath), 0755))
	writeSolidJPEG(t, masterPath, 720, 1080)

	job := DownloadJob{
		Ctx: context.Background(),
		Image: provider.Image{
			ID:            imgID,
			Provider:      "MetMuseum",
			SourceQueryID: qPortrait,
			Path:          masterPath,
		},
		Provider: nil,
	}

	// 1. Pinned to mon-vert (320x512): ONLY 320x512 derivative should be generated (not 688x288)
	processed, err := wp.ProcessImageJob(context.Background(), job)
	require.NoError(t, err)
	assert.Contains(t, processed.DerivativePaths, "320x512")
	assert.NotContains(t, processed.DerivativePaths, "688x288", "Scoped query must not waste CPU/disk generating untargeted 688x288 derivative")
	store.Add(processed)
	assert.True(t, wp.allMonitorDerivativesExist(processed))

	// 2. Simulate laptop undocking (mon-vert unplugged; only mon-uw remains connected)
	osStub.monitors = dualMonitors[:1]
	assert.False(t, wp.hasConnectedTargetMonitor([]string{"mon-vert"}))
	res, hasFilter := wp.getResolutionsForQuery(qPortrait)
	assert.True(t, hasFilter)
	assert.Empty(t, res, "Undocked target monitor must stay dormant rather than falling back to untargeted primary screen")
	assert.True(t, wp.allMonitorDerivativesExist(processed), "Dormant undocked images must be treated as satisfied (zero background churn)")

	// Store.Sync while undocked MUST preserve cached master & metadata because qPortrait is still Active!
	store.Sync(int(Cache300Images.Size()), cfg.BuildProcessingFlags(), cfg.GetActiveQueryIDs())
	_, stillCached := store.GetByID(imgID)
	assert.True(t, stillCached, "Undocking an external monitor must never evict its pinned query's cached wallpapers")
	assert.FileExists(t, masterPath)

	// 3. Re-dock both monitors AND widen qPortrait to All Displays -> local master heals 688x288 offline!
	osStub.monitors = dualMonitors
	require.NoError(t, cfg.SetQueryTargetMonitors(qPortrait, nil))
	storedImg, ok := store.GetByID(imgID)
	require.True(t, ok)
	assert.False(t, wp.allMonitorDerivativesExist(storedImg), "Widening to All Displays must detect missing 688x288 derivative")

	healed, err := wp.ProcessImageJob(context.Background(), DownloadJob{
		Ctx:      context.Background(),
		Image:    storedImg,
		Provider: nil, // Offline heal from local master
	})
	require.NoError(t, err)
	assert.Contains(t, healed.DerivativePaths, "320x512")
	assert.Contains(t, healed.DerivativePaths, "688x288", "Local master healing must generate newly targeted 688x288 derivative offline")
}

type realStatMockSetOS struct{}

func (r *realStatMockSetOS) GetDesktopDimension() (int, int, error) { return 2560, 1440, nil }
func (r *realStatMockSetOS) GetMonitors() ([]Monitor, error)        { return nil, nil }
func (r *realStatMockSetOS) SetWallpaper(_ string, _ int) error     { return nil }
func (r *realStatMockSetOS) Stat(p string) (os.FileInfo, error)     { return os.Stat(p) }

type dynamicMonitorStubOS struct {
	monitors []Monitor
}

func (d *dynamicMonitorStubOS) GetDesktopDimension() (int, int, error) {
	if len(d.monitors) > 0 {
		return d.monitors[0].Rect.Dx(), d.monitors[0].Rect.Dy(), nil
	}
	return 1920, 1080, nil
}
func (d *dynamicMonitorStubOS) GetMonitors() ([]Monitor, error)    { return d.monitors, nil }
func (d *dynamicMonitorStubOS) SetWallpaper(_ string, _ int) error { return nil }
func (d *dynamicMonitorStubOS) Stat(p string) (os.FileInfo, error) { return os.Stat(p) }

func writeSolidJPEG(t *testing.T, path string, w, h int) {
	t.Helper()
	im := image.NewRGBA(image.Rect(0, 0, w, h))
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			im.SetRGBA(x, y, color.RGBA{R: 40, G: 80, B: 130, A: 255})
		}
	}
	f, err := os.Create(path)
	require.NoError(t, err)
	defer f.Close()
	require.NoError(t, jpeg.Encode(f, im, &jpeg.Options{Quality: 80}))
}

func TestMonitorController_ScopedQueriesZeroReconcileInSteadyState(t *testing.T) {
	cfg := GetConfig(NewMockPreferences())
	cfg.SetEditionPolicy(EditionPolicy{Lite: false})
	qA, err := cfg.AddProviderQuery("Display 1 Only", "https://wallhaven.cc/search?q=a", "Wallhaven", true, false)
	require.NoError(t, err)
	require.NoError(t, cfg.SetQueryTargetMonitors(qA, []string{"mon-1"}))

	qB, err := cfg.AddProviderQuery("Display 2 Only", "https://wallhaven.cc/search?q=b", "Wallhaven", true, false)
	require.NoError(t, err)
	require.NoError(t, cfg.SetQueryTargetMonitors(qB, []string{"mon-2"}))

	epochBefore := cfg.GetQueryFilterEpoch()
	assert.Greater(t, epochBefore, uint64(0))

	scoped, disallowed1 := cfg.DisallowedQueriesForMonitor("mon-1")
	assert.True(t, scoped)
	assert.False(t, disallowed1[qA])
	assert.True(t, disallowed1[qB])

	tmpDir := t.TempDir()
	store := NewImageStore()
	imgPath := filepath.Join(tmpDir, "fitted.jpg")
	require.NoError(t, os.WriteFile(imgPath, []byte("jpeg"), 0o600))

	for i := 0; i < 10; i++ {
		store.Add(provider.Image{
			ID:              fmt.Sprintf("Wallhaven_a_%d", i),
			Provider:        "Wallhaven",
			SourceQueryID:   qA,
			FilePath:        imgPath,
			DerivativePaths: map[string]string{"2560x1440": imgPath},
		})
		store.Add(provider.Image{
			ID:              fmt.Sprintf("Wallhaven_b_%d", i),
			Provider:        "Wallhaven",
			SourceQueryID:   qB,
			FilePath:        imgPath,
			DerivativePaths: map[string]string{"2560x1440": imgPath},
		})
	}

	mon1 := Monitor{ID: 0, DevicePath: "mon-1", Rect: image.Rect(0, 0, 2560, 1440)}
	mc := NewMonitorController(0, mon1, store, nil, &realStatMockSetOS{}, cfg, nil)

	// First next() builds initial shuffle deck of 10 eligible qA images.
	mc.next(true)
	require.Len(t, mc.State.ShuffleIDs, 10)
	deckPtrBefore := &mc.State.ShuffleIDs[0]

	// Subsequent steady-state next() calls MUST NOT reallocate/reconcile ShuffleIDs!
	mc.next(true)
	mc.next(true)
	assert.Same(t, deckPtrBefore, &mc.State.ShuffleIDs[0], "Steady-state Next Wallpaper must not reconcile/reallocate ShuffleIDs when query filter epoch and store are unchanged")

	// Re-pinning qB to All Displays bumps queryFilterEpoch and expands deck to 20 on next()!
	require.NoError(t, cfg.SetQueryTargetMonitors(qB, nil))
	assert.Greater(t, cfg.GetQueryFilterEpoch(), epochBefore)
	mc.next(true)
	assert.Len(t, mc.State.ShuffleIDs, 20)
}

func BenchmarkMonitorController_NextWithScopedQueries(b *testing.B) {
	cfg := GetConfig(NewMockPreferences())
	qA, _ := cfg.AddProviderQuery("Display 1 Only", "https://wallhaven.cc/search?q=a", "Wallhaven", true, false)
	_ = cfg.SetQueryTargetMonitors(qA, []string{"mon-1"})
	qB, _ := cfg.AddProviderQuery("Display 2 Only", "https://wallhaven.cc/search?q=b", "Wallhaven", true, false)
	_ = cfg.SetQueryTargetMonitors(qB, []string{"mon-2"})

	tmpDir := b.TempDir()
	imgPath := filepath.Join(tmpDir, "fitted.jpg")
	_ = os.WriteFile(imgPath, []byte("jpeg"), 0o600)

	store := NewImageStore()
	for i := 0; i < 300; i++ {
		qid := qA
		if i%2 == 1 {
			qid = qB
		}
		store.Add(provider.Image{
			ID:              fmt.Sprintf("Wallhaven_%d", i),
			Provider:        "Wallhaven",
			SourceQueryID:   qid,
			FilePath:        imgPath,
			DerivativePaths: map[string]string{"3440x1440": imgPath},
		})
	}

	mon1 := Monitor{ID: 0, DevicePath: "mon-1", Rect: image.Rect(0, 0, 3440, 1440)}
	mc := NewMonitorController(0, mon1, store, nil, &realStatMockSetOS{}, cfg, nil)
	mc.next(true) // warmup initial shuffle

	b.ResetTimer()
	b.ReportAllocs()
	for i := 0; i < b.N; i++ {
		mc.next(true)
	}
}
