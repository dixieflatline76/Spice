package wallpaper

import (
	"fmt"
	"image"
	"os"
	"path/filepath"
	"testing"

	"github.com/dixieflatline76/Spice/v3/pkg/provider"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestStoreSync_FairShareWaterFillingEviction(t *testing.T) {
	// Direct helper edge cases
	assert.Nil(t, selectFairEvictionVictims(nil, func(provider.Image) bool { return false }, 0))
	assert.Equal(t, "Wallhaven", inferProviderFromID("Wallhaven_abc"))
	assert.Equal(t, "", inferProviderFromID("plainid"))
	assert.Equal(t, "Pexels", effectiveImageProviderKey(provider.Image{ID: "x", Provider: "Pexels"}))
	assert.Equal(t, "MetMuseum", effectiveImageProviderKey(provider.Image{ID: "MetMuseum_1"}))
	assert.Equal(t, "", effectiveImageProviderKey(provider.Image{ID: "plain"}))

	tmpDir := t.TempDir()
	fm := NewFileManager(tmpDir)
	require.NoError(t, fm.EnsureDirs())

	store := NewImageStore()
	store.SetAsyncSave(false)
	store.SetFileManager(fm, filepath.Join(tmpDir, "cache.json"))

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
	assert.Nil(t, nilStoreMC.resolveProvidersForShuffle(nil))
	fallbackProvs := nilStoreMC.resolveProvidersForShuffle([]string{"MetMuseum_1", "Wallhaven_1", "Getty_1"})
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
