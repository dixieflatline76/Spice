package wallpaper

import (
	"fmt"
	"image"
	"os"
	"path/filepath"
	"testing"

	"github.com/dixieflatline76/Spice/v3/pkg/provider"
	"github.com/dixieflatline76/Spice/v3/pkg/ui/schema"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestStoreSync_FairShareWaterFillingEviction(t *testing.T) {
	// Direct helper edge cases
	assert.Nil(t, selectFairEvictionVictims(nil, func(provider.Image) bool { return false }, 0, RotationBalanceSource))
	assert.Equal(t, "Wallhaven", inferProviderFromID("Wallhaven_abc"))
	assert.Equal(t, "", inferProviderFromID("plainid"))
	assert.Equal(t, "Pexels", effectiveImageProviderKey(provider.Image{ID: "x", Provider: "Pexels"}))
	assert.Equal(t, "MetMuseum", effectiveImageProviderKey(provider.Image{ID: "MetMuseum_1"}))
	assert.Equal(t, "", effectiveImageProviderKey(provider.Image{ID: "plain"}))

	tmpDir := t.TempDir()
	fm := NewFileManager(tmpDir)
	require.NoError(t, fm.EnsureDirs())

	store := NewImageStore()
	defer store.Close()
	store.SetAsyncSave(false)

	addTestImg := func(id, prov, qid string, fav bool) {
		t.Helper()
		masterPath, err := fm.GetMasterPath(id, ".jpg")
		require.NoError(t, err)
		require.NoError(t, os.WriteFile(masterPath, []byte("img"), 0600))
		derivPath := filepath.Join(tmpDir, id+"_3440x1440.jpg")
		require.NoError(t, os.WriteFile(derivPath, []byte("deriv"), 0600))
		store.Add(provider.Image{
			ID:              id,
			Provider:        prov,
			SourceQueryID:   qid,
			IsFavorited:     fav,
			FilePath:        masterPath,
			DerivativePaths: map[string]string{"3440x1440": derivPath},
		})
	}

	// 1. Multi-provider flood: 10 MetMuseum first, 10 Getty second, 5 Favorites, 175 Wallhaven last (200 total)
	for i := 0; i < 10; i++ {
		addTestImg(fmt.Sprintf("MetMuseum_%03d", i), "MetMuseum", "q_met", false)
	}
	for i := 0; i < 10; i++ {
		addTestImg(fmt.Sprintf("Getty_%03d", i), "Getty", "q_getty", false)
	}
	for i := 0; i < 5; i++ {
		addTestImg(fmt.Sprintf("Fav_%03d", i), "Favorites", FavoritesQueryID, true)
	}
	for i := 0; i < 175; i++ {
		addTestImg(fmt.Sprintf("Wallhaven_%03d", i), "Wallhaven", "q_wh", false)
	}
	require.Equal(t, 200, store.Count())

	// Also verify ProvidersForIDs (empty, known, and unknown fallback)
	assert.Nil(t, store.ProvidersForIDs(nil))
	provMap := store.ProvidersForIDs([]string{"MetMuseum_000", "Getty_000", "Wallhaven_000", "Wikimedia_missing"})
	assert.Equal(t, "MetMuseum", provMap["MetMuseum_000"])
	assert.Equal(t, "Getty", provMap["Getty_000"])
	assert.Equal(t, "Wallhaven", provMap["Wallhaven_000"])
	assert.Equal(t, "Wikimedia", provMap["Wikimedia_missing"])

	// Sync to limit=65: ALL 10 MetMuseum, ALL 10 Getty, and ALL 5 Favorites must survive (0 paintings evicted!),
	// while Wallhaven is trimmed oldest-first down to 40 (Wallhaven_135..Wallhaven_174).
	store.SetFileManager(fm, filepath.Join(tmpDir, "cache.json"))
	store.Sync(65, nil, nil)
	assert.Equal(t, 65, store.Count())

	known := store.GetKnownIDs()
	for i := 0; i < 10; i++ {
		assert.True(t, known[fmt.Sprintf("MetMuseum_%03d", i)], "MetMuseum_%03d must survive water-filling eviction", i)
		assert.True(t, known[fmt.Sprintf("Getty_%03d", i)], "Getty_%03d must survive water-filling eviction", i)
	}
	for i := 0; i < 5; i++ {
		assert.True(t, known[fmt.Sprintf("Fav_%03d", i)], "Favorite Fav_%03d must survive", i)
	}
	for i := 0; i < 135; i++ {
		assert.False(t, known[fmt.Sprintf("Wallhaven_%03d", i)], "Oldest Wallhaven_%03d should be evicted", i)
	}
	for i := 135; i < 175; i++ {
		assert.True(t, known[fmt.Sprintf("Wallhaven_%03d", i)], "Newest Wallhaven_%03d should survive", i)
	}

	// 2. Tied-count eviction breaks ties oldest-first across distinct providers (4 providers x 1 image -> limit 2 keeps 2 newest)
	store2 := NewImageStore()
	store2.SetAsyncSave(false)
	store2.SetFileManager(fm, filepath.Join(tmpDir, "cache2.json"))
	for _, item := range []struct{ id, prov string }{
		{"MetMuseum_t0", "MetMuseum"},
		{"Getty_t1", "Getty"},
		{"Pexels_t2", "Pexels"},
		{"Wallhaven_t3", "Wallhaven"},
	} {
		mp, err := fm.GetMasterPath(item.id, ".jpg")
		require.NoError(t, err)
		require.NoError(t, os.WriteFile(mp, []byte("x"), 0600))
		store2.Add(provider.Image{
			ID:              item.id,
			Provider:        item.prov,
			FilePath:        mp,
			DerivativePaths: map[string]string{"3440x1440": mp},
		})
	}
	store2.Sync(2, nil, nil)
	assert.Equal(t, 2, store2.Count())
	known2 := store2.GetKnownIDs()
	assert.False(t, known2["MetMuseum_t0"])
	assert.False(t, known2["Getty_t1"])
	assert.True(t, known2["Pexels_t2"])
	assert.True(t, known2["Wallhaven_t3"])
}

func TestMonitorController_RebuildShuffle_BalancesProvidersAndPreservesO1HotPath(t *testing.T) {
	// Edge cases: empty, single item, single provider, and nil-Store fallback
	assert.Empty(t, buildProviderBalancedDeck(nil, nil))
	assert.Equal(t, []string{"only"}, buildProviderBalancedDeck([]string{"only"}, map[string]string{"only": "Wallhaven"}))
	singleProv := buildProviderBalancedDeck([]string{"w1", "w2", "w3"}, map[string]string{"w1": "Wallhaven", "w2": "Wallhaven", "w3": "Wallhaven"})
	assert.ElementsMatch(t, []string{"w1", "w2", "w3"}, singleProv)

	nilStoreMC := NewMonitorController(0, Monitor{ID: 0}, nil, nil, nil, nil, nil)
	assert.Nil(t, nilStoreMC.resolveRotationGroupsForShuffle(nil, RotationBalanceSource))
	assert.Nil(t, nilStoreMC.resolveRotationGroupsForShuffle([]string{"MetMuseum_1", "Wallhaven_1"}, RotationBalanceUnweighted))
	fallbackProvs := nilStoreMC.resolveRotationGroupsForShuffle([]string{"MetMuseum_1", "Wallhaven_1", "Getty_1"}, RotationBalanceSource)
	assert.Equal(t, map[string]string{
		"MetMuseum_1": "MetMuseum",
		"Wallhaven_1": "Wallhaven",
		"Getty_1":     "Getty",
	}, fallbackProvs)

	// Realistic 5-provider pool: 4 Wallhaven queries (160 images) vs 4 other providers (8 images each) = 192 total
	store := NewImageStore()
	store.SetAsyncSave(false)

	var bucketIDs []string
	queryByID := make(map[string]string, 192)
	provByID := make(map[string]string, 192)

	for q := 1; q <= 4; q++ {
		qid := fmt.Sprintf("wh_q%d", q)
		for i := 0; i < 40; i++ {
			id := fmt.Sprintf("Wallhaven_q%d_%02d", q, i)
			store.Add(provider.Image{
				ID:              id,
				Provider:        "Wallhaven",
				SourceQueryID:   qid,
				DerivativePaths: map[string]string{"3440x1440": "/tmp/" + id + ".jpg"},
			})
			bucketIDs = append(bucketIDs, id)
			queryByID[id] = qid
			provByID[id] = "Wallhaven"
		}
	}
	for _, prov := range []string{"MetMuseum", "Getty", "ArtInstituteChicago", "Pexels"} {
		for i := 0; i < 8; i++ {
			id := fmt.Sprintf("%s_%02d", prov, i)
			store.Add(provider.Image{
				ID:              id,
				Provider:        prov,
				SourceQueryID:   "q_" + prov,
				DerivativePaths: map[string]string{"3440x1440": "/tmp/" + id + ".jpg"},
			})
			bucketIDs = append(bucketIDs, id)
			provByID[id] = prov
		}
	}
	require.Len(t, bucketIDs, 192)

	mon := Monitor{ID: 0, Name: "Ultrawide", Rect: image.Rect(0, 0, 3440, 1440), Primary: true}
	mc := NewMonitorController(0, mon, store, nil, nil, nil, nil)
	mc.rebuildShuffle(bucketIDs)

	// 1. Exact 1-to-1 permutation of bucketIDs (preserves O(1) len(ShuffleIDs)==len(bucketIDs) fast path!)
	require.Len(t, mc.State.ShuffleIDs, 192)
	assert.ElementsMatch(t, bucketIDs, mc.State.ShuffleIDs)
	assert.Equal(t, 0, mc.State.RandomPos)
	assert.False(t, mc.State.CyclePrefetchTriggered)

	// 2. First 40 positions (8 full rounds of 5 providers): every provider appears exactly 8 times,
	//    zero adjacent back-to-back provider repeats across round seams!
	countsFirst40 := make(map[string]int)
	whQueriesSeen := make(map[string]bool)
	for i := 0; i < 40; i++ {
		id := mc.State.ShuffleIDs[i]
		p := provByID[id]
		countsFirst40[p]++
		if p == "Wallhaven" {
			whQueriesSeen[queryByID[id]] = true
		}
		if i > 0 {
			prevP := provByID[mc.State.ShuffleIDs[i-1]]
			assert.NotEqual(t, prevP, p, "Adjacent slides %d and %d in balanced rounds must not repeat provider %s", i-1, i, p)
		}
	}
	assert.Equal(t, 8, countsFirst40["Wallhaven"])
	assert.Equal(t, 8, countsFirst40["MetMuseum"])
	assert.Equal(t, 8, countsFirst40["Getty"])
	assert.Equal(t, 8, countsFirst40["ArtInstituteChicago"])
	assert.Equal(t, 8, countsFirst40["Pexels"])
	assert.GreaterOrEqual(t, len(whQueriesSeen), 2, "Wallhaven picks should mix across multiple Wallhaven queries")

	// Also verify seam de-clumping deterministically across many 2-provider rounds
	twoProvIDs := make([]string, 0, 40)
	twoProvMap := make(map[string]string, 40)
	for i := 0; i < 20; i++ {
		a := fmt.Sprintf("A_%d", i)
		b := fmt.Sprintf("B_%d", i)
		twoProvIDs = append(twoProvIDs, a, b)
		twoProvMap[a] = "A"
		twoProvMap[b] = "B"
	}
	deck2 := buildProviderBalancedDeck(twoProvIDs, twoProvMap)
	require.Len(t, deck2, 40)
	for i := 1; i < len(deck2); i++ {
		assert.NotEqual(t, twoProvMap[deck2[i-1]], twoProvMap[deck2[i]], "2-provider deck must strictly alternate without seam repeats")
	}
}

func TestConfig_RotationBalanceMode_DefaultRoundTripAndClamping(t *testing.T) {
	// Nil receiver safety
	var nilCfg *Config
	assert.Equal(t, RotationBalanceSource, nilCfg.GetRotationBalanceMode())
	nilCfg.SetRotationBalanceMode(RotationBalanceQuery)

	// Nil Preferences safety
	emptyCfg := &Config{}
	assert.Equal(t, RotationBalanceSource, emptyCfg.GetRotationBalanceMode())
	emptyCfg.SetRotationBalanceMode(RotationBalanceQuery)

	ResetConfig()
	cfg := GetConfig(NewMockPreferences())
	assert.Equal(t, RotationBalanceSource, cfg.GetRotationBalanceMode())
	assert.Equal(t, "Balance by Source", RotationBalanceSource.String())
	assert.Equal(t, "Balance by Collection", RotationBalanceQuery.String())
	assert.Equal(t, "Combined Pool", RotationBalanceUnweighted.String())
	assert.Equal(t, "Unknown", RotationBalanceMode(99).String())
	assert.Equal(t, []string{"Balance by Source", "Balance by Collection", "Combined Pool"}, GetRotationBalanceModes())

	startEpoch := cfg.GetQueryFilterEpoch()
	cfg.SetRotationBalanceMode(RotationBalanceQuery)
	assert.Equal(t, RotationBalanceQuery, cfg.GetRotationBalanceMode())
	assert.Greater(t, cfg.GetQueryFilterEpoch(), startEpoch)

	cfg.SetRotationBalanceMode(RotationBalanceUnweighted)
	assert.Equal(t, RotationBalanceUnweighted, cfg.GetRotationBalanceMode())

	// Out-of-range clamping falls back to RotationBalanceSource
	cfg.SetRotationBalanceMode(RotationBalanceMode(-1))
	assert.Equal(t, RotationBalanceSource, cfg.GetRotationBalanceMode())
	cfg.SetRotationBalanceMode(RotationBalanceMode(99))
	assert.Equal(t, RotationBalanceSource, cfg.GetRotationBalanceMode())

	// Corrupted persisted value clamps to RotationBalanceSource on read
	cfg.SetInt(RotationBalancePrefKey, 42)
	assert.Equal(t, RotationBalanceSource, cfg.GetRotationBalanceMode())
}

func TestStoreSync_RotationBalanceModes_SourceVsCollectionVsCombinedPool(t *testing.T) {
	seedStore := func(t *testing.T, mode RotationBalanceMode) (*ImageStore, []string) {
		t.Helper()
		tmpDir := t.TempDir()
		fm := NewFileManager(tmpDir)
		require.NoError(t, fm.EnsureDirs())
		store := NewImageStore()
		store.SetAsyncSave(false)
		store.SetFileManager(fm, filepath.Join(tmpDir, "cache.json"))
		store.SetRotationBalanceModeFunc(func() RotationBalanceMode { return mode })

		var order []string
		add := func(id, prov, qid string) {
			mp, err := fm.GetMasterPath(id, ".jpg")
			require.NoError(t, err)
			require.NoError(t, os.WriteFile(mp, []byte("x"), 0600))
			store.Add(provider.Image{
				ID:              id,
				Provider:        prov,
				SourceQueryID:   qid,
				FilePath:        mp,
				DerivativePaths: map[string]string{"3440x1440": mp},
			})
			order = append(order, id)
		}
		// 15 Wallhaven (q_wh_big), 4 Wallhaven (q_wh_small), 4 MetMuseum (q_met) = 23 total
		for i := 0; i < 15; i++ {
			add(fmt.Sprintf("Wallhaven_big_%02d", i), "Wallhaven", "q_wh_big")
		}
		for i := 0; i < 4; i++ {
			add(fmt.Sprintf("Wallhaven_small_%02d", i), "Wallhaven", "q_wh_small")
		}
		for i := 0; i < 4; i++ {
			add(fmt.Sprintf("MetMuseum_%02d", i), "MetMuseum", "q_met")
		}
		return store, order
	}

	// Verify RotationGroupsForIDs edge cases & modes
	sCheck, _ := seedStore(t, RotationBalanceQuery)
	assert.Nil(t, sCheck.RotationGroupsForIDs(nil, RotationBalanceQuery))
	assert.Nil(t, sCheck.RotationGroupsForIDs([]string{"MetMuseum_00"}, RotationBalanceUnweighted))
	qGroups := sCheck.RotationGroupsForIDs([]string{"Wallhaven_big_00", "Wallhaven_small_00", "MetMuseum_00", "Getty_missing"}, RotationBalanceQuery)
	assert.Equal(t, map[string]string{
		"Wallhaven_big_00":   "q_wh_big",
		"Wallhaven_small_00": "q_wh_small",
		"MetMuseum_00":       "q_met",
		"Getty_missing":      "Getty",
	}, qGroups)
	// Fallback when SourceQueryID is empty
	assert.Equal(t, "Pexels", effectiveImageRotationGroupKey(provider.Image{ID: "Pexels_1", Provider: "Pexels"}, RotationBalanceQuery))

	// 1. Balance by Source: limit 12 -> MetMuseum keeps all 4; Wallhaven trims from 19 -> 8
	sSource, _ := seedStore(t, RotationBalanceSource)
	sSource.Sync(12, nil, nil)
	assert.Equal(t, 12, sSource.Count())
	kSource := sSource.GetKnownIDs()
	metKeep, whKeep := 0, 0
	for id := range kSource {
		if len(id) >= 9 && id[:9] == "MetMuseum" {
			metKeep++
		} else {
			whKeep++
		}
	}
	assert.Equal(t, 4, metKeep)
	assert.Equal(t, 8, whKeep)

	// 2. Balance by Collection: limit 12 -> q_wh_small (4) and q_met (4) keep all 4; only q_wh_big trimmed 15 -> 4
	sQuery, _ := seedStore(t, RotationBalanceQuery)
	sQuery.Sync(12, nil, nil)
	assert.Equal(t, 12, sQuery.Count())
	kQuery := sQuery.GetKnownIDs()
	bigKeep, smallKeep, metQKeep := 0, 0, 0
	for id := range kQuery {
		switch {
		case len(id) >= 13 && id[:13] == "Wallhaven_big":
			bigKeep++
		case len(id) >= 15 && id[:15] == "Wallhaven_small":
			smallKeep++
		default:
			metQKeep++
		}
	}
	assert.Equal(t, 4, bigKeep)
	assert.Equal(t, 4, smallKeep)
	assert.Equal(t, 4, metQKeep)

	// 3. Combined Pool: limit 12 -> strictly oldest 11 added evicted regardless of source or collection
	sCombined, order := seedStore(t, RotationBalanceUnweighted)
	sCombined.Sync(12, nil, nil)
	assert.Equal(t, 12, sCombined.Count())
	kCombined := sCombined.GetKnownIDs()
	for i := 0; i < 11; i++ {
		assert.False(t, kCombined[order[i]], "Combined Pool must evict oldest entry %s", order[i])
	}
	for i := 11; i < len(order); i++ {
		assert.True(t, kCombined[order[i]], "Combined Pool must keep newest entry %s", order[i])
	}
}

func TestMonitorController_RebuildShuffle_RotationBalanceModes(t *testing.T) {
	ResetConfig()
	cfg := GetConfig(NewMockPreferences())
	store := NewImageStore()
	store.SetAsyncSave(false)

	var bucketIDs []string
	queryByID := make(map[string]string, 22)
	add := func(id, prov, qid string) {
		store.Add(provider.Image{
			ID:              id,
			Provider:        prov,
			SourceQueryID:   qid,
			DerivativePaths: map[string]string{"3440x1440": "/tmp/" + id + ".jpg"},
		})
		bucketIDs = append(bucketIDs, id)
		queryByID[id] = qid
	}
	for i := 0; i < 18; i++ {
		add(fmt.Sprintf("Wallhaven_q1_%02d", i), "Wallhaven", "q_wh1")
	}
	for i := 0; i < 2; i++ {
		add(fmt.Sprintf("Wallhaven_q2_%02d", i), "Wallhaven", "q_wh2")
	}
	for i := 0; i < 2; i++ {
		add(fmt.Sprintf("MetMuseum_%02d", i), "MetMuseum", "q_met")
	}

	mon := Monitor{ID: 0, Name: "Ultrawide", Rect: image.Rect(0, 0, 3440, 1440), Primary: true}
	mc := NewMonitorController(0, mon, store, nil, nil, cfg, nil)

	// 1. Balance by Source: 2-provider rounds surface both MetMuseum images inside first 4 slots
	cfg.SetRotationBalanceMode(RotationBalanceSource)
	mc.rebuildShuffle(bucketIDs)
	require.Len(t, mc.State.ShuffleIDs, 22)
	metFirst4 := 0
	for i := 0; i < 4; i++ {
		if queryByID[mc.State.ShuffleIDs[i]] == "q_met" {
			metFirst4++
		}
	}
	assert.Equal(t, 2, metFirst4)

	// 2. Balance by Collection: first 6 slots (two 3-collection rounds) have exactly 2 of each collection
	cfg.SetRotationBalanceMode(RotationBalanceQuery)
	mc.rebuildShuffle(bucketIDs)
	require.Len(t, mc.State.ShuffleIDs, 22)
	countsFirst6 := make(map[string]int)
	for i := 0; i < 6; i++ {
		countsFirst6[queryByID[mc.State.ShuffleIDs[i]]]++
	}
	assert.Equal(t, 2, countsFirst6["q_wh1"])
	assert.Equal(t, 2, countsFirst6["q_wh2"])
	assert.Equal(t, 2, countsFirst6["q_met"])

	// 3. Combined Pool: valid 22-element uniform permutation
	cfg.SetRotationBalanceMode(RotationBalanceUnweighted)
	mc.rebuildShuffle(bucketIDs)
	require.Len(t, mc.State.ShuffleIDs, 22)
	assert.ElementsMatch(t, bucketIDs, mc.State.ShuffleIDs)

	// Also cover non-ImageStore fallback paths in resolveRotationGroupsForShuffle
	mockStore := new(MockImageStore)
	mockStore.On("GetByID", "Wallhaven_q2_00").Return(provider.Image{ID: "Wallhaven_q2_00", Provider: "Wallhaven", SourceQueryID: "q_wh2"}, true)
	mockStore.On("GetByID", "MetMuseum_missing").Return(provider.Image{}, false)
	mcMock := NewMonitorController(0, mon, mockStore, nil, nil, cfg, nil)
	assert.Equal(t, map[string]string{
		"Wallhaven_q2_00":   "q_wh2",
		"MetMuseum_missing": "MetMuseum",
	}, mcMock.resolveRotationGroupsForShuffle([]string{"Wallhaven_q2_00", "MetMuseum_missing"}, RotationBalanceQuery))

	// Cover ProvidersForIDs-only interface fallback path for RotationBalanceSource
	mcSourceOnly := NewMonitorController(0, mon, &providersOnlyTestStore{StoreInterface: store}, nil, nil, cfg, nil)
	assert.Equal(t, map[string]string{
		"Wallhaven_q2_00": "Wallhaven",
		"MetMuseum_00":    "MetMuseum",
	}, mcSourceOnly.resolveRotationGroupsForShuffle([]string{"Wallhaven_q2_00", "MetMuseum_00"}, RotationBalanceSource))
}

type providersOnlyTestStore struct {
	StoreInterface
}

func (p *providersOnlyTestStore) ProvidersForIDs(ids []string) map[string]string {
	out := make(map[string]string, len(ids))
	for _, id := range ids {
		out[id] = inferProviderFromID(id)
	}
	return out
}

func TestBuildGeneralTabSchema_SourceMixSelectAndInstantApply(t *testing.T) {
	ResetConfig()
	prefs := NewMockPreferences()
	cfg := GetConfig(prefs)
	tmpDir := t.TempDir()
	fm := NewFileManager(tmpDir)
	require.NoError(t, fm.EnsureDirs())

	store := NewImageStore()
	store.SetAsyncSave(false)
	store.SetFileManager(fm, filepath.Join(tmpDir, "cache.json"))

	// Seed two images so ApplyFunc -> syncStoreWithConfig -> Store.Sync exercises wireStoreCompatibilityCheck's balance closure
	for i := 0; i < 2; i++ {
		id := fmt.Sprintf("Favorites_%d", i)
		mp, err := fm.GetMasterPath(id, ".jpg")
		require.NoError(t, err)
		require.NoError(t, os.WriteFile(mp, []byte("x"), 0600))
		store.Add(provider.Image{
			ID:              id,
			Provider:        "Favorites",
			SourceQueryID:   FavoritesQueryID,
			IsFavorited:     true,
			FilePath:        mp,
			DerivativePaths: map[string]string{"1920x1080": mp},
		})
	}

	mon := Monitor{ID: 0, Name: "Primary", Rect: image.Rect(0, 0, 1920, 1080), Primary: true}
	mc := NewMonitorController(0, mon, store, fm, nil, cfg, nil)

	wp := &Plugin{
		cfg:      cfg,
		store:    store,
		fm:       fm,
		Monitors: map[int]*MonitorController{0: mc},
	}
	wp.wireStoreCompatibilityCheck(nil)
	wp.wireStoreCompatibilityCheck(store)

	// Also exercise nil-cfg safety inside wireStoreCompatibilityCheck's balance callback
	nilCfgStore := NewImageStore()
	nilCfgStore.SetAsyncSave(false)
	nilCfgStore.SetFileManager(fm, filepath.Join(tmpDir, "nilcfg.json"))
	(&Plugin{}).wireStoreCompatibilityCheck(nilCfgStore)
	nilCfgStore.Sync(10, nil, nil)

	builder := NewPrefsPanelBuilder(wp, nil)
	panel := builder.BuildGeneralTabSchema()
	require.NotNil(t, panel)

	var found *schema.SelectItem
	for _, sec := range panel.Sections {
		if sec.Title != "Wallpaper Cycle & Cache" {
			continue
		}
		for _, item := range sec.Items {
			if sel, ok := item.(schema.SelectItem); ok && sel.Name == "rotationBalance" {
				s := sel
				found = &s
				break
			}
		}
	}
	require.NotNil(t, found, "rotationBalance SelectItem must exist under Wallpaper Cycle & Cache")
	assert.Equal(t, "Source Mix:", found.Label)
	assert.False(t, found.NeedsRefresh, "Source Mix must not set NeedsRefresh: true")
	assert.Equal(t, GetRotationBalanceModes(), found.Options)
	assert.Equal(t, int(RotationBalanceSource), found.InitialValue)
	assert.Contains(t, found.Help, "Balance by Source:")
	assert.Contains(t, found.Help, "Balance by Collection:")
	assert.Contains(t, found.Help, "Combined Pool:")

	found.ApplyFunc(int(RotationBalanceQuery))
	assert.Equal(t, RotationBalanceQuery, cfg.GetRotationBalanceMode())
	select {
	case cmd := <-mc.Commands:
		assert.Equal(t, CmdUpdateShuffle, cmd)
	default:
		t.Fatal("expected CmdUpdateShuffle dispatched on monitor controller")
	}

	// Verify updateShuffle synchronizes lastQueryFilterEpoch and pendingUpdate
	mc.pendingUpdate = true
	mc.handleCommand(CmdUpdateShuffle)
	assert.False(t, mc.pendingUpdate)
	assert.Equal(t, cfg.GetQueryFilterEpoch(), mc.lastQueryFilterEpoch)

	// Exercise wireStoreCompatibilityCheck's balance closure via explicit syncStoreWithConfig
	wp.syncStoreWithConfig()

	found.ApplyFunc(int(RotationBalanceUnweighted))
	assert.Equal(t, RotationBalanceUnweighted, cfg.GetRotationBalanceMode())
	select {
	case cmd := <-mc.Commands:
		assert.Equal(t, CmdUpdateShuffle, cmd)
	default:
		t.Fatal("expected CmdUpdateShuffle dispatched on monitor controller")
	}
}
