//go:build !linux

package wallpaper

import (
	"fmt"
	"testing"

	"github.com/dixieflatline76/Spice/v2/pkg/provider"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
)

func TestGrowShuffle_PreservesPosition(t *testing.T) {
	mc := NewMonitorController(0, Monitor{ID: 0}, nil, nil, nil, nil, nil)

	// Start with 5 images, played through 3
	mc.State.ShuffleIDs = []string{"a", "b", "c", "d", "e"}
	mc.State.RandomPos = 3 // played: a, b, c; unplayed: d, e

	// Pool grows with 3 new images
	bucketIDs := []string{"a", "b", "c", "d", "e", "new1", "new2", "new3"}
	mc.growShuffle(bucketIDs)

	// Position must be preserved
	assert.Equal(t, 3, mc.State.RandomPos, "Position should not change after grow")
	// Total deck should have all 8 images
	assert.Equal(t, 8, len(mc.State.ShuffleIDs), "Deck should contain all images")
}

func TestGrowShuffle_PlayedImagesStayIntact(t *testing.T) {
	mc := NewMonitorController(0, Monitor{ID: 0}, nil, nil, nil, nil, nil)

	// Start with 5 images, played through 3
	mc.State.ShuffleIDs = []string{"a", "b", "c", "d", "e"}
	mc.State.RandomPos = 3

	bucketIDs := []string{"a", "b", "c", "d", "e", "new1", "new2"}
	mc.growShuffle(bucketIDs)

	// Played portion (first 3) must be unchanged
	assert.Equal(t, "a", mc.State.ShuffleIDs[0])
	assert.Equal(t, "b", mc.State.ShuffleIDs[1])
	assert.Equal(t, "c", mc.State.ShuffleIDs[2])
}

func TestGrowShuffle_NewIDsAppearInUnplayed(t *testing.T) {
	mc := NewMonitorController(0, Monitor{ID: 0}, nil, nil, nil, nil, nil)

	mc.State.ShuffleIDs = []string{"a", "b", "c"}
	mc.State.RandomPos = 2 // played: a, b; unplayed: c

	bucketIDs := []string{"a", "b", "c", "new1", "new2"}
	mc.growShuffle(bucketIDs)

	// All new IDs must be in the deck
	deckSet := make(map[string]bool)
	for _, id := range mc.State.ShuffleIDs {
		deckSet[id] = true
	}
	assert.True(t, deckSet["new1"], "new1 should be in deck")
	assert.True(t, deckSet["new2"], "new2 should be in deck")

	// New IDs must be in unplayed portion (index 2+)
	unplayed := mc.State.ShuffleIDs[mc.State.RandomPos:]
	unplayedSet := make(map[string]bool)
	for _, id := range unplayed {
		unplayedSet[id] = true
	}
	assert.True(t, unplayedSet["new1"], "new1 should be in unplayed portion")
	assert.True(t, unplayedSet["new2"], "new2 should be in unplayed portion")
}

func TestGrowShuffle_NoNewIDs_NoOp(t *testing.T) {
	mc := NewMonitorController(0, Monitor{ID: 0}, nil, nil, nil, nil, nil)

	mc.State.ShuffleIDs = []string{"a", "b", "c"}
	mc.State.RandomPos = 1

	// Bucket has same IDs — no growth
	bucketIDs := []string{"a", "b", "c"}
	mc.growShuffle(bucketIDs)

	assert.Equal(t, 3, len(mc.State.ShuffleIDs))
	assert.Equal(t, 1, mc.State.RandomPos)
}

func TestGrowShuffle_PoolShrinkTriggersFullRebuild(t *testing.T) {
	mockStore := new(MockImageStore)
	mockOS := new(MockOS)
	mockIP := new(MockImageProcessor)
	cfg := GetConfig(NewMockPreferences())
	mc := NewMonitorController(0, Monitor{ID: 0}, mockStore, nil, mockOS, cfg, mockIP)

	mockStore.On("GetUpdateChannel").Return((<-chan struct{})(nil))
	resKey := "0x0"

	// Start with 5 images, played through 2
	mc.State.ShuffleIDs = []string{"a", "b", "c", "d", "e"}
	mc.State.RandomPos = 2

	// Pool shrinks to 3
	shrunkIDs := []string{"a", "b", "c"}
	mockStore.On("GetIDsForResolution", resKey).Return(shrunkIDs).Once()
	mockStore.On("GetByID", mock.Anything).Return(provider.Image{ID: "a", FilePath: "a.jpg"}, true).Once()
	mockStore.On("MarkSeen", "a.jpg").Return().Once()
	mockOS.On("Stat", "a.jpg").Return(nil, nil).Once()
	mockOS.On("SetWallpaper", "a.jpg", 0).Return(nil).Once()

	mc.next(true)

	// Full rebuild should reset position to 0
	assert.Equal(t, 3, len(mc.State.ShuffleIDs), "Deck should match shrunk pool")
	// Position should be 1 (after picking one image from rebuilt deck starting at 0)
	assert.Equal(t, 1, mc.State.RandomPos)
}

func TestGrowShuffle_ProviderInterleaving(t *testing.T) {
	// Simulate the real-world scenario: AIC images arrive first, then CMA
	mockStore := new(MockImageStore)
	mockOS := new(MockOS)
	mockIP := new(MockImageProcessor)
	cfg := GetConfig(NewMockPreferences())
	mc := NewMonitorController(0, Monitor{ID: 0}, mockStore, nil, mockOS, cfg, mockIP)

	mockStore.On("GetUpdateChannel").Return((<-chan struct{})(nil))
	resKey := "0x0"

	// Phase 1: AIC batch arrives (10 images)
	aicIDs := make([]string, 10)
	for i := 0; i < 10; i++ {
		aicIDs[i] = fmt.Sprintf("AIC_%d", i)
	}
	mc.State.ShuffleIDs = aicIDs
	mc.State.RandomPos = 0

	// View 3 AIC images
	for i := 0; i < 3; i++ {
		mockStore.On("GetIDsForResolution", resKey).Return(aicIDs).Once()
		img := provider.Image{ID: aicIDs[i], FilePath: aicIDs[i] + ".jpg"}
		mockStore.On("GetByID", mock.Anything).Return(img, true).Once()
		mockStore.On("MarkSeen", mock.Anything).Return().Once()
		mockOS.On("Stat", mock.Anything).Return(nil, nil).Once()
		mockOS.On("SetWallpaper", mock.Anything, 0).Return(nil).Once()
		mc.next(true)
	}
	assert.Equal(t, 3, mc.State.RandomPos)

	// Phase 2: CMA batch arrives (10 more images)
	allIDs := make([]string, 20)
	copy(allIDs, aicIDs)
	for i := 0; i < 10; i++ {
		allIDs[10+i] = fmt.Sprintf("CMA_%d", i)
	}

	// Next call should trigger growShuffle (bucket 10→20)
	mockStore.On("GetIDsForResolution", resKey).Return(allIDs).Once()
	mockStore.On("GetByID", mock.Anything).Return(provider.Image{ID: "mixed", FilePath: "mixed.jpg"}, true).Once()
	mockStore.On("MarkSeen", mock.Anything).Return().Once()
	mockOS.On("Stat", mock.Anything).Return(nil, nil).Once()
	mockOS.On("SetWallpaper", mock.Anything, 0).Return(nil).Once()

	mc.next(true)

	// Position should be 4 (was 3, picked one more)
	assert.Equal(t, 4, mc.State.RandomPos)
	// Deck should have all 20 images
	assert.Equal(t, 20, len(mc.State.ShuffleIDs))

	// Played portion (first 3) should still be AIC (preserved)
	for i := 0; i < 3; i++ {
		assert.Contains(t, mc.State.ShuffleIDs[i], "AIC_",
			"Played portion should preserve original AIC images at index %d", i)
	}

	// Unplayed portion should contain BOTH AIC and CMA images (mixed)
	unplayed := mc.State.ShuffleIDs[3:]
	hasCMA := false
	hasAIC := false
	for _, id := range unplayed {
		if len(id) > 4 && id[:4] == "CMA_" {
			hasCMA = true
		}
		if len(id) > 4 && id[:4] == "AIC_" {
			hasAIC = true
		}
	}
	assert.True(t, hasCMA, "Unplayed portion should contain CMA images")
	assert.True(t, hasAIC, "Unplayed portion should contain remaining AIC images")
}

func extractSubsequence(slice []string, keep map[string]bool) []string {
	var out []string
	for _, s := range slice {
		if keep[s] {
			out = append(out, s)
		}
	}
	return out
}

func TestGrowShuffle_PreservesRelativeOrderOfExistingUnplayedItems(t *testing.T) {
	expectedUnplayed := []string{"u0", "u1", "u2", "u3", "u4", "u5", "u6", "u7"}
	keepSet := make(map[string]bool, len(expectedUnplayed))
	for _, id := range expectedUnplayed {
		keepSet[id] = true
	}

	// Run 25 trials so an accidental full-reshuffle cannot pass by 1/(8!) luck
	for trial := 0; trial < 25; trial++ {
		mc := NewMonitorController(0, Monitor{ID: 0}, nil, nil, nil, nil, nil)
		mc.State.ShuffleIDs = []string{"p0", "p1", "u0", "u1", "u2", "u3", "u4", "u5", "u6", "u7"}
		mc.State.RandomPos = 2

		bucketIDs := append([]string{}, mc.State.ShuffleIDs...)
		bucketIDs = append(bucketIDs, "LocalFolder_favorite_images_p1")

		mc.growShuffle(bucketIDs)

		assert.Equal(t, []string{"p0", "p1"}, mc.State.ShuffleIDs[:2])
		gotSubseq := extractSubsequence(mc.State.ShuffleIDs[2:], keepSet)
		if !assert.Equal(t, expectedUnplayed, gotSubseq, "growShuffle must preserve exact relative order of existing unplayed items on trial %d", trial) {
			return
		}
	}

	// Also verify reconcileShuffle's swap branch (simultaneous eviction + new arrival at cache cap)
	expectedSwap := []string{"u0", "u2", "u3", "u4", "u5", "u6", "u7"}
	swapKeep := make(map[string]bool, len(expectedSwap))
	for _, id := range expectedSwap {
		swapKeep[id] = true
	}
	for trial := 0; trial < 25; trial++ {
		mc := NewMonitorController(0, Monitor{ID: 0}, nil, nil, nil, nil, nil)
		mc.State.ShuffleIDs = []string{"p0", "p1", "u0", "u1", "u2", "u3", "u4", "u5", "u6", "u7"}
		mc.State.RandomPos = 2

		// "u1" was evicted while "fav_new" arrived
		swapBucket := []string{"p0", "p1", "u0", "u2", "u3", "u4", "u5", "u6", "u7", "fav_new"}
		mc.reconcileShuffle(swapBucket)

		assert.Equal(t, 2, mc.State.RandomPos)
		gotSubseq := extractSubsequence(mc.State.ShuffleIDs[2:], swapKeep)
		if !assert.Equal(t, expectedSwap, gotSubseq, "reconcileShuffle swap branch must preserve relative order of surviving unplayed items on trial %d", trial) {
			return
		}
	}
}

func TestNext_CyclePrefetchFiresOncePerCycleEvenWhenPinnedAbove80Percent(t *testing.T) {
	mockStore := new(MockImageStore)
	mockOS := new(MockOS)
	mockIP := new(MockImageProcessor)
	ResetConfig()
	cfg := GetConfig(NewMockPreferences())
	mc := NewMonitorController(0, Monitor{ID: 0}, mockStore, nil, mockOS, cfg, mockIP)

	fetchCount := 0
	mc.OnFetchRequest = func() { fetchCount++ }

	mockStore.On("GetUpdateChannel").Return((<-chan struct{})(nil)).Maybe()
	mockStore.On("MarkSeen", mock.Anything).Return().Maybe()
	mockOS.On("Stat", mock.Anything).Return(nil, nil).Maybe()
	mockOS.On("SetWallpaper", mock.Anything, 0).Return(nil).Maybe()

	deck := make([]string, 20)
	for i := range deck {
		id := fmt.Sprintf("art_%d", i)
		deck[i] = id
		mockStore.On("GetByID", id).Return(provider.Image{ID: id, FilePath: id + ".jpg"}, true).Maybe()
	}
	mockStore.On("GetByID", "art_new").Return(provider.Image{ID: "art_new", FilePath: "art_new.jpg"}, true).Maybe()

	mc.State.ShuffleIDs = append([]string{}, deck...)
	mc.State.RandomPos = 17 // 17/20 = 85% (> 80% threshold)

	// Step through 17 -> 18 -> 19 -> 20 (even with a 1-image growth keeping RandomPos > 80%)
	mockStore.On("GetIDsForResolution", "0x0").Return(deck).Once()
	mc.next(false) // Pos was 17 (85%): triggers the single 80% cycle pre-fetch
	assert.Equal(t, 1, fetchCount, "First tick past 80% must trigger background pre-fetch")

	grownDeck := append(append([]string{}, deck...), "art_new") // 21 items; Pos=18 -> 18/21 = 85.7% (> 80%)
	mockStore.On("GetIDsForResolution", "0x0").Return(grownDeck).Times(3)
	mc.next(false)
	mc.next(false)
	mc.next(false)

	assert.Equal(t, 1, fetchCount,
		"Remaining ticks in the >80%% tail must NOT spam duplicate fetches on every 10-minute wallpaper tick")

	// Exhausting and wrapping the deck resets CyclePrefetchTriggered for the next cycle
	mc.rebuildShuffle(grownDeck)
	mc.State.RandomPos = 18 // >80% of the new cycle
	mockStore.On("GetIDsForResolution", "0x0").Return(grownDeck).Once()
	mc.next(false)
	assert.Equal(t, 2, fetchCount, "New shuffle cycle must re-arm the 80% pre-fetch trigger")
}

func TestNext_PrefetchDoesNotReArmMidCycleAfterGrowShuffle(t *testing.T) {
	mockStore := new(MockImageStore)
	mockOS := new(MockOS)
	mockIP := new(MockImageProcessor)
	ResetConfig()
	cfg := GetConfig(NewMockPreferences())
	mc := NewMonitorController(0, Monitor{ID: 0}, mockStore, nil, mockOS, cfg, mockIP)

	fetchCount := 0
	mc.OnFetchRequest = func() { fetchCount++ }

	mockStore.On("GetUpdateChannel").Return((<-chan struct{})(nil)).Maybe()
	mockStore.On("MarkSeen", mock.Anything).Return().Maybe()
	mockOS.On("Stat", mock.Anything).Return(nil, nil).Maybe()
	mockOS.On("SetWallpaper", mock.Anything, 0).Return(nil).Maybe()

	initial := make([]string, 25)
	for i := range initial {
		id := fmt.Sprintf("init_%d", i)
		initial[i] = id
		mockStore.On("GetByID", id).Return(provider.Image{ID: id, FilePath: id + ".jpg"}, true).Maybe()
	}
	grown := append([]string{}, initial...)
	for i := 0; i < 25; i++ {
		id := fmt.Sprintf("batch2_%d", i)
		grown = append(grown, id)
		mockStore.On("GetByID", id).Return(provider.Image{ID: id, FilePath: id + ".jpg"}, true).Maybe()
	}

	mc.State.ShuffleIDs = append([]string{}, initial...)
	mc.State.RandomPos = 21 // 21/25 = 84%, 4 unplayed left -> triggers Cycle 1 prefetch

	mockStore.On("GetIDsForResolution", "0x0").Return(initial).Once()
	mc.next(false)
	assert.Equal(t, 1, fetchCount, "Crossing 80% in Cycle 1 triggers 1 prefetch")

	// Now 25 new images arrive via growShuffle -> deck grows to 50 (Pos=22 -> 44% < 80%!).
	// Advancing through the rest of Cycle 1 (even past 40/50 = 80%!) must NOT re-arm mid-cycle!
	mockStore.On("GetIDsForResolution", "0x0").Return(grown).Times(27)
	for step := 0; step < 27; step++ {
		mc.next(false)
	}
	assert.Equal(t, 1, fetchCount,
		"growShuffle dropping RandomPos/len below 80% must NOT re-arm CyclePrefetchTriggered mid-cycle (Zeno's paradox)")
	assert.Equal(t, 49, mc.State.RandomPos)

	// Playing the 50th and final item wraps RandomPos to 0 and re-arms CyclePrefetchTriggered for Cycle 2.
	mockStore.On("GetIDsForResolution", "0x0").Return(grown).Once()
	mc.next(false)
	assert.Equal(t, 0, mc.State.RandomPos)
	assert.False(t, mc.State.CyclePrefetchTriggered, "Completing full pass must re-arm prefetch for Cycle 2")
	assert.Equal(t, 1, fetchCount)

	// Backtracking across the seam (0 -> 49) via prev() must NOT re-fire Cycle 1's prefetch on Next.
	mc.prev()
	assert.Equal(t, 49, mc.State.RandomPos)
	assert.True(t, mc.State.CyclePrefetchTriggered)
	mockStore.On("GetIDsForResolution", "0x0").Return(grown).Once()
	mc.next(false)
	assert.Equal(t, 0, mc.State.RandomPos)
	assert.Equal(t, 1, fetchCount, "Prev -> Next at cycle seam must not double-trigger prefetch")

	// Reaching 40/50 (80%, 10 unplayed <= 20) in Cycle 2 triggers Cycle 2's single prefetch.
	mc.State.RandomPos = 40
	mockStore.On("GetIDsForResolution", "0x0").Return(grown).Once()
	mc.next(false)
	assert.Equal(t, 2, fetchCount, "Cycle 2 must trigger its single 80% prefetch once")
}

func TestNext_ReconcilesBucketBeforeEvaluatingPrefetch(t *testing.T) {
	mockStore := new(MockImageStore)
	mockOS := new(MockOS)
	mockIP := new(MockImageProcessor)
	ResetConfig()
	cfg := GetConfig(NewMockPreferences())
	mc := NewMonitorController(0, Monitor{ID: 0}, mockStore, nil, mockOS, cfg, mockIP)

	fetchCount := 0
	mc.OnFetchRequest = func() { fetchCount++ }

	mockStore.On("GetUpdateChannel").Return((<-chan struct{})(nil)).Maybe()
	mockStore.On("MarkSeen", mock.Anything).Return().Maybe()
	mockOS.On("Stat", mock.Anything).Return(nil, nil).Maybe()
	mockOS.On("SetWallpaper", mock.Anything, 0).Return(nil).Maybe()

	smallDeck := make([]string, 10)
	alreadyGrownBucket := make([]string, 30)
	for i := 0; i < 30; i++ {
		id := fmt.Sprintf("img_%d", i)
		if i < 10 {
			smallDeck[i] = id
		}
		alreadyGrownBucket[i] = id
		mockStore.On("GetByID", id).Return(provider.Image{ID: id, FilePath: id + ".jpg"}, true).Maybe()
	}

	// ShuffleIDs looks like 9/10 (90%), BUT bucketIDs already has 30 images ready!
	mc.State.ShuffleIDs = smallDeck
	mc.State.RandomPos = 9
	mc.pendingUpdate = true

	mockStore.On("GetIDsForResolution", "0x0").Return(alreadyGrownBucket).Once()
	mc.next(false)

	assert.Equal(t, 0, fetchCount,
		"mc.next must reconcile ShuffleIDs with bucketIDs BEFORE checking 80% prefetch (9/30 = 30% needs no fetch)")
}

func TestNext_LargeDeckWaitsUntilUnplayedRunwayIsLow(t *testing.T) {
	mockStore := new(MockImageStore)
	mockOS := new(MockOS)
	mockIP := new(MockImageProcessor)
	ResetConfig()
	cfg := GetConfig(NewMockPreferences())
	mc := NewMonitorController(0, Monitor{ID: 0}, mockStore, nil, mockOS, cfg, mockIP)

	fetchCount := 0
	mc.OnFetchRequest = func() { fetchCount++ }

	mockStore.On("GetUpdateChannel").Return((<-chan struct{})(nil)).Maybe()
	mockStore.On("MarkSeen", mock.Anything).Return().Maybe()
	mockOS.On("Stat", mock.Anything).Return(nil, nil).Maybe()
	mockOS.On("SetWallpaper", mock.Anything, 0).Return(nil).Maybe()

	largeDeck := make([]string, 200)
	for i := range largeDeck {
		id := fmt.Sprintf("big_%d", i)
		largeDeck[i] = id
		mockStore.On("GetByID", id).Return(provider.Image{ID: id, FilePath: id + ".jpg"}, true).Maybe()
	}

	mc.State.ShuffleIDs = largeDeck
	mc.State.RandomPos = 165 // 82.5%, BUT 35 unplayed images still remain (> MaxUnplayedBeforePrefetch = 20)

	mockStore.On("GetIDsForResolution", "0x0").Return(largeDeck).Once()
	mc.next(false)
	assert.Equal(t, 0, fetchCount, "35 unseen wallpapers remaining should not prematurely trigger prefetch")

	// Once unplayed runway reaches <= 20 (Pos = 180 -> 20 remaining), prefetch triggers once
	mc.State.RandomPos = 180
	mockStore.On("GetIDsForResolution", "0x0").Return(largeDeck).Once()
	mc.next(false)
	assert.Equal(t, 1, fetchCount, "Prefetch must fire once unplayed runway reaches <= 20")
}
