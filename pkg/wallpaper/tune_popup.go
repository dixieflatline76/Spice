package wallpaper

import (
	"context"
	"fmt"
	"runtime"
	"time"

	"github.com/dixieflatline76/Spice/v3/pkg/provider"
	"github.com/dixieflatline76/Spice/v3/util/log"
)

const (
	tuningUIThrottle   = 4000 * time.Millisecond
	tuningApplyTimeout = 90 * time.Second
)

// anchorLabels maps each grid position to its display label.
var anchorLabels = [9]string{"↖", "↑", "↗", "←", "●", "→", "↙", "↓", "↘"}

// anchorValues maps each grid index to its provider.CropAnchor value.
var anchorValues = [9]provider.CropAnchor{
	provider.AnchorTopLeft, provider.AnchorTopCenter, provider.AnchorTopRight,
	provider.AnchorMiddleLeft, provider.AnchorMiddleCenter, provider.AnchorMiddleRight,
	provider.AnchorBottomLeft, provider.AnchorBottomCenter, provider.AnchorBottomRight,
}

// showTuneImagePopup gathers state and delegates popup creation to the PluginManager.
// The outer ring (ui/ui.go) owns window lifecycle and OpenGL error recovery.
func (wp *Plugin) showTuneImagePopup(monitorID int) {
	if wp.IsFocusModeActive() {
		return
	}

	log.Debugf("showTuneImagePopup: Preparing tune image popup for monitor %d", monitorID)

	// Determine current anchor from monitor state
	wp.monMu.RLock()
	mc, ok := wp.Monitors[monitorID]
	wp.monMu.RUnlock()
	if !ok {
		log.Printf("[WARN] showTuneImagePopup: Monitor %d not found", monitorID)
		return
	}

	// Extract strictly scalar fields and map lookups BEFORE releasing mc.mu.RLock()
	// (provider.Image contains reference maps mutated in place by MonitorController).
	mc.mu.RLock()
	mon := mc.Monitor
	imgW, imgH := mc.State.CurrentImage.Width, mc.State.CurrentImage.Height
	resKey := fmt.Sprintf("%dx%d", mon.Rect.Dx(), mon.Rect.Dy())
	currentOpts := mc.State.CurrentImage.GetTuning(resKey)
	virtualFramed := mc.State.CurrentImage.ProcessingFlags["VirtualFramed:"+resKey]
	virtualMatted := mc.State.CurrentImage.ProcessingFlags["VirtualMatted:"+resKey]
	mc.mu.RUnlock()

	mon.ID = monitorID
	displayLabel := mon.DisplayLabel()
	monBounds := mon.Bounds

	if wp.manager == nil {
		log.Printf("[WARN] showTuneImagePopup: No plugin manager available")
		return
	}

	effectiveOpts := currentOpts

	if effectiveOpts.FrameOverride == provider.FrameOverrideInherit {
		if virtualFramed {
			effectiveOpts.FrameOverride = provider.FrameOverrideForceOn
		} else {
			effectiveOpts.FrameOverride = provider.FrameOverrideForceOff
		}
	}
	if effectiveOpts.FrameSize == 0 {
		effectiveOpts.FrameSize = wp.cfg.GetVirtualFrameSize()
	}
	if effectiveOpts.Matting == provider.MattingOverrideInherit {
		if virtualFramed {
			if virtualMatted {
				effectiveOpts.Matting = provider.MattingOverrideOn
			} else {
				effectiveOpts.Matting = provider.MattingOverrideOff
			}
		} else if wp.cfg.GetVirtualPaperMatting() {
			effectiveOpts.Matting = provider.MattingOverrideOn
		} else {
			effectiveOpts.Matting = provider.MattingOverrideOff
		}
	}
	if effectiveOpts.WallColor == provider.WallColorOverrideInherit {
		if wp.cfg.GetVirtualWallColor() == WallAlgorithmic {
			effectiveOpts.WallColor = provider.WallColorOverrideAlgorithmic
		} else {
			effectiveOpts.WallColor = provider.WallColorOverrideNeutral
		}
	}
	// Determine if the frame should be locked
	lockFrame := false
	if effectiveOpts.FrameOverride == provider.FrameOverrideForceOn {
		// Only lock if the image is actually incompatible with the current SmartFit mode.
		// A perfectly 16:9 museum piece doesn't need to be locked even if framed by museum mode.
		if err := wp.imgProcessor.CheckCompatibility(imgW, imgH, mon.Rect.Dx(), mon.Rect.Dy()); err != nil {
			lockFrame = true
		}
	}

	// Send CmdTuningStart through wp.dispatch to pause the live monitor actor without blocking Fyne
	wp.dispatch(monitorID, CmdTuningStart)

	wp.manager.ShowTuneImagePopup(monitorID, displayLabel, monBounds, currentOpts, effectiveOpts, anchorLabels, anchorValues, lockFrame,
		func(opts provider.TuningOptions, onDone func()) {
			log.Debugf("showTuneImagePopup: User selected options %v for monitor %d", opts, monitorID)
			go func() {
				start := time.Now()
				ctx, cancel := context.WithTimeout(context.Background(), tuningApplyTimeout)
				applied := wp.ApplyTuningOptionsAndWait(ctx, monitorID, opts)
				if !applied && ctx.Err() != nil {
					log.Printf("[WARN] Tuning reprocessing timed out for monitor %d", monitorID)
				}
				cancel()

				// Enforce a minimum delay to prevent macOS wallpaper daemon choke and UI spam
				// macOS NSWorkspace can drop or queue transitions if called too rapidly.
				if runtime.GOOS == "darwin" && applied {
					elapsed := time.Since(start)
					if elapsed < tuningUIThrottle {
						time.Sleep(tuningUIThrottle - elapsed)
					}
				}

				if onDone != nil {
					onDone()
				}
			}()
		},
		func() {
			// Resume automatic rotation when popup closes
			wp.dispatch(monitorID, CmdTuningEnd)
		},
	)
}
