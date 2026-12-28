package wallpaper

import (
	"context"
	"fmt"
	"strings"
	"sync"
	"time"

	"github.com/dixieflatline76/Spice/v3/pkg/i18n"
	"github.com/dixieflatline76/Spice/v3/pkg/provider"
	"github.com/dixieflatline76/Spice/v3/util"
	"github.com/dixieflatline76/Spice/v3/util/log"
)

// FetchNewImages iterates over active queries and submits new image jobs to the pipeline.
// If force is true, it proceeds even if another fetch is in progress (ignoring the debounce lock).
// If providerID is specified, only queries for that provider are fetched.
func (wp *Plugin) FetchNewImages(force bool, providerID ...string) {
	targetProvider := ""
	if len(providerID) > 0 {
		targetProvider = providerID[0]
	}

	// Special-case Favorites for on-the-fly responsiveness
	isFavRequest := targetProvider == "Favorites"

	if force || isFavRequest || wp.fetchingInProgress.CompareAndSwap(false, true) {
		go func() {
			if !isFavRequest && !force {
				defer wp.fetchingInProgress.Set(false)
			}
			log.Debugf("Starting image fetch (Target: %s)...", func() string {
				if targetProvider == "" {
					return "ALL"
				}
				return targetProvider
			}())

			wp.downloadMutex.RLock()
			if wp.cfg == nil || wp.jobSubmitter == nil {
				wp.downloadMutex.RUnlock()
				log.Println("Fetch skipped - plugin not fully activated yet (pipeline not ready).")
				return
			}
			provTypes := wp.providerTypeMap()
			wp.downloadMutex.RUnlock()

			queries := wp.cfg.GetEffectiveQueries(provTypes)

			wasColdStart := wp.store == nil || wp.store.UsableCount() == 0

			totalQueued := util.NewSafeInt()
			activeSources := make(map[string]bool)
			var sourcesMutex sync.Mutex

			// Join the active fetch epoch (or start a fresh one if idle/cancelled) without aborting in-flight work
			fetchCtx := wp.GetFetchContext()

			var queuedMu sync.Mutex
			queuedIDs := make(map[string]bool)
			claimJobID := func(id string) bool {
				queuedMu.Lock()
				defer queuedMu.Unlock()
				if queuedIDs[id] {
					return false
				}
				queuedIDs[id] = true
				return true
			}

			// Semaphore to limit concurrent fetches
			sem := make(chan struct{}, 5)
			var wg sync.WaitGroup

			// Re-queue existing cached master images missing derivatives for connected monitors
			// (e.g. after Settings Apply invalidation or monitor hot-plug/rotation) without network I/O.
			if targetProvider == "" && wp.fm != nil {
				if imgStore, ok := wp.store.(*ImageStore); ok {
					wg.Add(1)
					go func() {
						defer wg.Done()
						wp.healMissingStoreDerivatives(fetchCtx, imgStore, claimJobID)
					}()
				}
			}

			for _, q := range queries {
				if !q.Active {
					continue
				}

				// Targeted Fetch filter
				if targetProvider != "" && q.Provider != targetProvider {
					continue
				}

				// Strict per-display pinning: keep query dormant when all targeted displays are unplugged
				if len(q.TargetMonitors) > 0 && !wp.hasConnectedTargetMonitor(q.TargetMonitors) {
					log.Debugf("[Fetch] Skipping query %s (%s): target display(s) currently disconnected.", q.ID, q.Description)
					continue
				}

				p, ok := wp.providers[q.Provider]
				if !ok {
					log.Printf("Provider %s not found for query %s", q.Provider, q.ID)
					continue
				}

				wg.Add(1)
				go func(q ImageQuery, p provider.ImageProvider) {
					defer wg.Done()

					// Pattern: Early Exit (Engine Cooldown & Provider Circuit Breaker)
					if wp.isProviderThrottled(p) {
						log.Printf("Provider %s is currently throttled/in cooldown. Skipping fetch for query %s.", p.ID(), q.ID)
						return
					}

					// Pattern: Pacing Penalty OUTSIDE of CPU semaphore
					// Wait freely without holding any execution lock so we don't starve fast providers!
					if limiter := wp.getAPILimiter(p); limiter != nil {
						log.Debugf("[Pacing] Waiting for API rate limiter slot for provider %s...", p.ID())
						if err := limiter.Wait(fetchCtx); err != nil {
							log.Printf("Provider %s fetch aborted due to context cancellation during pacing: %v", p.ID(), err)
							return
						}
					}

					log.Debugf("[Fetch] %s Waiting for slot... (Lane Load: %d/%d)", p.ID(), len(sem), cap(sem))
					select {
					case sem <- struct{}{}:
						defer func() { <-sem }()
					case <-fetchCtx.Done():
						return
					}

					wp.fetchFromProvider(fetchCtx, q, p, isFavRequest, &sourcesMutex, activeSources, totalQueued, claimJobID)
				}(q, p)
			}

			wg.Wait()

			// Notify user once the batch has been queued; monitors reconcile new arrivals
			// incrementally via reconcileShuffle/growShuffle without resetting RandomPos.
			if totalQueued.Value() > 0 {
				log.Debugf("[Fetch] Queued %d new images for download.", totalQueued.Value())

				if !isFavRequest && (force || wasColdStart) && (wp.interrupt == nil || !wp.interrupt.Value()) {
					sources := []string{}
					for s := range activeSources {
						sources = append(sources, s)
					}
					sourceStr := strings.Join(sources, ", ")
					if sourceStr != "" {
						wp.manager.NotifyUser(i18n.T("Wallpaper Fetch"), i18n.Tf("Downloading {{.Count}} new images from {{.Sources}}...", map[string]any{"Count": totalQueued.Value(), "Sources": sourceStr}))
					} else {
						wp.manager.NotifyUser(i18n.T("Wallpaper Fetch"), i18n.Tf("Downloading {{.Count}} new images...", map[string]any{"Count": totalQueued.Value()}))
					}
				}
			} else {
				log.Println("Fetch returned 0 new images from all active queries.")
			}

			log.Println("Fetch cycle completed.")
		}()
	} else {
		log.Println("Fetch skipped - already in progress.")
	}
}

// RefreshImagesAndPulse triggers a fetch and then updates the wallpaper.
func (wp *Plugin) RefreshImagesAndPulse() {
	go func() {
		if wp.cfg != nil {
			wp.cfg.ReloadTuning()
		}
		// Optimization: Removed Master Reset (Page 1) to prevent cache churn on Settings Apply.
		// Pages are now persistent per session or until Nightly Refresh.

		// Ensure any blocked fetches are aborted so the new cycle can begin
		wp.CancelFetchContext()

		// Robust Sync: Reconcile store and invalidate stale derivatives
		wp.syncStoreWithConfig()
		if wp.hudSnapCache.Load() != nil {
			wp.refreshHUDSnapshotCache()
		}

		// Rebuild per-monitor shuffle decks immediately against updated query display targets
		wp.dispatch(-1, CmdUpdateShuffle)

		// Drain async derivative deletions before regenerating at the same file paths
		if waiter, ok := wp.store.(interface{ WaitTimeout(time.Duration) bool }); ok {
			waiter.WaitTimeout(10 * time.Second)
		} else if wp.fm != nil {
			wp.fm.WaitTimeout(10 * time.Second)
		}

		// Ensure tray menu is rebuilt (e.g. if Favorites was toggled)
		if wp.manager != nil {
			wp.manager.RebuildTrayMenu()
		}

		// Trigger immediate fetch (Forced because we just applied settings)
		wp.FetchNewImages(true)

		// Wait for images using event driven notification (up to 60s to account for large slow fetches)
		ctx, cancel := context.WithTimeout(wp.ctx, 60*time.Second)
		defer cancel()

		log.Debugf("[Init] Waiting for images before initial pulse...")
		if err := wp.store.WaitForImages(ctx); err == nil {
			log.Debugf("[Init] Images available. Triggering initial pulse.")
			// Use dispatch directly to bypass Stagger logic (Force Immediate)
			wp.dispatch(-1, CmdNext)
		} else {
			log.Println("[Init] Initial pulse timeout. Triggering anyway.")
			wp.dispatch(-1, CmdNext)
		}
	}()
}

func (wp *Plugin) healMissingStoreDerivatives(fetchCtx context.Context, imgStore *ImageStore, claimJobID func(string) bool) {
	wp.downloadMutex.RLock()
	submitter := wp.jobSubmitter
	wp.downloadMutex.RUnlock()
	if submitter == nil {
		return
	}

	candidates := imgStore.List()
	healed := 0
	for _, img := range candidates {
		if fetchCtx.Err() != nil {
			return
		}
		if !img.IsFavorited && wp.cfg != nil && wp.cfg.IsImageAvoided(img) {
			continue
		}
		if wp.allMonitorDerivativesExist(img) {
			continue
		}
		if !imgStore.masterFileExists(img.ID) {
			continue
		}
		if claimJobID != nil && !claimJobID(img.ID) {
			continue
		}

		job := DownloadJob{
			Ctx:      fetchCtx,
			Image:    img,
			Provider: nil, // Local master already on disk; bypass remote API rate limiters
		}
		if !submitter.Submit(fetchCtx, job) {
			return
		}
		healed++
	}
	if healed > 0 {
		log.Debugf("[Heal] Re-queued %d cached master images for derivative regeneration.", healed)
	}
}

// FetchQueryByID fetches a single active query immediately without re-fetching all other
// active queries or dropping the request when an unrelated global fetch is in flight.
func (wp *Plugin) FetchQueryByID(queryID string) {
	if wp == nil || strings.TrimSpace(queryID) == "" {
		return
	}
	if (wp.gateSuppressed != nil && wp.gateSuppressed.Value()) || wp.IsFocusModeActive() {
		log.Debugf("[Fetch] Single-query fetch skipped for %s: ActivityGate or Focus Mode active.", queryID)
		return
	}

	wp.downloadMutex.RLock()
	if wp.cfg == nil || wp.jobSubmitter == nil {
		wp.downloadMutex.RUnlock()
		return
	}
	provTypes := wp.providerTypeMap()
	wp.downloadMutex.RUnlock()

	var target *ImageQuery
	for _, candidate := range wp.cfg.GetEffectiveQueries(provTypes) {
		if candidate.ID == queryID && candidate.Active {
			c := candidate
			target = &c
			break
		}
	}
	if target == nil {
		return
	}
	if len(target.TargetMonitors) > 0 && !wp.hasConnectedTargetMonitor(target.TargetMonitors) {
		return
	}
	p, ok := wp.providers[target.Provider]
	if !ok || p == nil || wp.isProviderThrottled(p) {
		return
	}

	fetchCtx := wp.GetFetchContext()
	isFav := target.Provider == "Favorites"
	if !isFav {
		if limiter := wp.getAPILimiter(p); limiter != nil {
			if err := limiter.Wait(fetchCtx); err != nil {
				return
			}
		}
	}

	var sourcesMu sync.Mutex
	activeSources := make(map[string]bool, 1)
	totalQueued := util.NewSafeInt()
	wp.fetchFromProvider(fetchCtx, *target, p, isFav, &sourcesMu, activeSources, totalQueued, nil)
}

func (wp *Plugin) fetchFromProvider(fetchCtx context.Context, q ImageQuery, p provider.ImageProvider, isFavRequest bool, sourcesMutex *sync.Mutex, activeSources map[string]bool, totalQueued *util.SafeCounter, claimJobID func(string) bool) {
	if _, loaded := wp.inFlightQueries.LoadOrStore(q.ID, struct{}{}); loaded {
		log.Debugf("[Fetch] Query %s already has a fetch in flight; skipping duplicate concurrent fetch.", q.ID)
		return
	}
	defer wp.inFlightQueries.Delete(q.ID)

	// Get or create per-query page counter
	wp.downloadMutex.Lock()
	pg, ok := wp.queryPages[q.ID]
	if !ok {
		pg = util.NewSafeIntWithValue(1)
		wp.queryPages[q.ID] = pg
	}
	wp.downloadMutex.Unlock()

	page := pg.Value()
	log.Debugf("Fetching from provider: %s (Query: %s, Page: %d)", q.Provider, q.Description, page)

	// Add timeout to prevent hangs (increased to 60s to allow sequential API scraping loops to complete)
	ctx, cancel := context.WithTimeout(fetchCtx, 60*time.Second)
	defer cancel()

	// Rate limit API calls via PacedProvider interface
	// Pattern updated: Pacing penalty is now paid BEFORE grabbing the global semaphore in FetchNewImages.

	// Constrain search queries at the top of the funnel using the query's targeted display floor.
	fetchURL := q.URL
	if rap, ok := p.(provider.ResolutionAwareProvider); ok {
		if minW, minH := wp.queryResolutionFloor(q.ID); minW > 0 && minH > 0 {
			fetchURL = rap.WithResolution(fetchURL, minW, minH)
		}
	}

	images, err := p.FetchImages(ctx, fetchURL, page)
	if err != nil {
		wp.recordProviderError(p, fetchCtx, err)
		log.Printf("Provider %s fetch failed: %v", q.Provider, err)
		return
	}
	if len(images) == 0 {
		log.Printf("Provider %s returned no new images for query %s.", q.Provider, q.ID)
		// Safe Page Wrapping: Auto-reset to page 1 for all providers to ensure they cycle through content correctly.
		// This ensures that "Nightly Refresh" and "Starvation Fetches" eventually see new content or loop back to favorites.
		if page > 1 {
			pg.Set(1)
			wp.saveQueryPages()
			log.Debugf("Query %s: End of content reached on page %d. Wrapping back to page 1.", q.ID, page)
		}
		return
	}

	log.Debugf("[Fetch] Provider %s returned %d images. Submitting to pipeline.", q.Provider, len(images))
	wp.recordProviderSuccess(p)

	// Track source
	sourcesMutex.Lock()
	activeSources[p.ID()] = true
	sourcesMutex.Unlock()

	queuedForThisQuery := 0

	// Defense in depth: the pipeline may not be ready yet (pre-Activate window) or may
	// have been torn down by a concurrent Deactivate. Bail out without advancing pagination
	// instead of dereferencing a nil jobSubmitter interface.
	wp.downloadMutex.RLock()
	submitter := wp.jobSubmitter
	wp.downloadMutex.RUnlock()
	if submitter == nil {
		log.Printf("Fetch aborted for query %s: pipeline not available (plugin activating or deactivating).", q.ID)
		return
	}

	// Instantiate the background cancellation context for this specific query
	queryCtx := wp.GetOrCreateQueryContext(q.ID)

	for _, img := range images {
		// Critical Fix: Tag image with its source query ID so Sync knows it's active.
		img.SourceQueryID = q.ID

		// *** NAMESPACING Middleware ***
		// Ensure ID is unique across providers by prefixing it.
		// Local providers use filesystem paths (already unique), all others need namespacing.
		if p.Type() != provider.TypePersonal {
			prefix := p.ID() + "_"
			if !strings.HasPrefix(img.ID, prefix) {
				img.ID = prefix + img.ID
			}
		}

		if !isFavRequest && wp.cfg.IsImageAvoided(img) {
			log.Debugf("Skipping blocked image: %s", img.ID)
			continue
		}

		// Pattern: Deduplication (At-the-Gate)
		// Deadlock Break: We only skip an image if it exists AND already has derivatives for your current monitors.
		// This allow "Backlog Healing": if you have 1000 images but 0 derivatives, this allows them back into the pipeline.
		if existing, exists := wp.store.GetByID(img.ID); exists {
			if wp.allMonitorDerivativesExist(existing) {
				log.Debugf("Skipping image already in store with all derivatives: %s", img.ID)
				continue
			}
			log.Debugf("Image %s exists but is missing derivatives. Allowing re-processing for backlog healing.", img.ID)
			// Merge existing metadata (like already probed dimensions) into the fetch-result image
			img.MergeExistingMetadata(existing)
		}
		if claimJobID != nil && !claimJobID(img.ID) {
			log.Debugf("Skipping image already queued in current fetch cycle: %s", img.ID)
			continue
		}
		job := DownloadJob{
			Ctx:      queryCtx,
			Image:    img,
			Provider: p,
		}
		// Submit blocking (until buffer clears or fetchCtx aborts)
		if submitter.Submit(fetchCtx, job) {
			totalQueued.Increment()
			queuedForThisQuery++
		} else {
			// If submit returns false, the pipeline stopped or the fetch cycle was aborted via fetchCtx.
			// Do not attempt to process the rest of the images, and do NOT advance the pagination!
			log.Printf("Fetch aborted or pipeline full. Dropping job and pausing fetch for query %s.", q.ID)
			break
		}
	}

	if len(images) > 0 {
		pg.Increment()
		wp.saveQueryPages() // Persist pagination state
		log.Debugf("Query %s: Successfully processed page %d (Found: %d, Queued: %d). Incrementing to page %d", q.ID, page, len(images), queuedForThisQuery, pg.Value())
	}
}

// allMonitorDerivativesExist checks if the image has a processed file for every unique
// connected monitor resolution targeted by its source query.
func (wp *Plugin) allMonitorDerivativesExist(img provider.Image) bool {
	resolutions, hasTargetFilter := wp.getResolutionsForQuery(img.SourceQueryID)
	if hasTargetFilter && len(resolutions) == 0 {
		// All targeted displays are currently unplugged; treat as satisfied while dormant.
		return true
	}
	if len(resolutions) == 0 {
		return len(img.DerivativePaths) > 0
	}
	if len(img.DerivativePaths) == 0 && len(img.ProcessingFlags) == 0 {
		return false
	}

	for _, res := range resolutions {
		resKey := fmt.Sprintf("%dx%d", res.Width, res.Height)
		if _, ok := img.DerivativePaths[resKey]; !ok {
			// Also check incompatibility tag correctly
			tagKey := "incompatible:" + resKey
			if img.ProcessingFlags[tagKey] {
				continue // Already verified incompatible for this resolution
			}
			return false
		}
	}

	return true
}
