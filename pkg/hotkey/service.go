package hotkey

import (
	"sync"
	"time"

	"github.com/dixieflatline76/Spice/v3/pkg/hotkey/core/controller"
	"github.com/dixieflatline76/Spice/v3/pkg/hotkey/core/keymap"
	"github.com/dixieflatline76/Spice/v3/pkg/hotkey/native"
	"github.com/dixieflatline76/Spice/v3/util/log"
)

// ServiceConfig captures the user preferences that control active Stage 1 and Stage 2 shortcuts.
type ServiceConfig struct {
	OSName             string
	ShortcutsDisabled  bool
	PowerHUDEnabled    bool
	Stage2TriggerID    keymap.Stage2TriggerID
	DisabledStage1     map[keymap.ActionID]bool
	FocusModeAllowed   bool
	FrameToggleAllowed bool
	SingleDisplay      bool
	IdleTimeout        time.Duration
}

// Service wires a platform HostAdapter to the pure-Go Controller and manages reload/shutdown.
type Service struct {
	mu         sync.Mutex
	host       native.HostAdapter
	ctrl       *controller.Controller
	started    bool
	hasLastCfg bool
	lastCfg    ServiceConfig
}

// NewService constructs a Service around any HostAdapter, WallpaperPort, and Clock.
func NewService(host native.HostAdapter, wp native.WallpaperPort, clk native.Clock) *Service {
	return &Service{
		host: host,
		ctrl: controller.New(host, wp, clk),
	}
}

func cloneServiceConfig(cfg ServiceConfig) ServiceConfig {
	out := cfg
	if len(cfg.DisabledStage1) > 0 {
		out.DisabledStage1 = make(map[keymap.ActionID]bool, len(cfg.DisabledStage1))
		for k, v := range cfg.DisabledStage1 {
			if v {
				out.DisabledStage1[k] = true
			}
		}
	} else {
		out.DisabledStage1 = nil
	}
	return out
}

func effectiveIdleTimeout(d time.Duration) time.Duration {
	if d <= 0 {
		return controller.DefaultIdleTimeout
	}
	return d
}

func serviceConfigEqual(a, b ServiceConfig) bool {
	if a.OSName != b.OSName ||
		a.ShortcutsDisabled != b.ShortcutsDisabled ||
		a.PowerHUDEnabled != b.PowerHUDEnabled ||
		keymap.NormalizeStage2Trigger(a.OSName, a.Stage2TriggerID) != keymap.NormalizeStage2Trigger(b.OSName, b.Stage2TriggerID) ||
		a.FocusModeAllowed != b.FocusModeAllowed ||
		a.FrameToggleAllowed != b.FrameToggleAllowed ||
		a.SingleDisplay != b.SingleDisplay ||
		effectiveIdleTimeout(a.IdleTimeout) != effectiveIdleTimeout(b.IdleTimeout) {
		return false
	}
	if len(a.DisabledStage1) != len(b.DisabledStage1) {
		return false
	}
	for k, v := range a.DisabledStage1 {
		if b.DisabledStage1[k] != v {
			return false
		}
	}
	return true
}

// ApplyConfig starts (or stops) OS listeners and applies Stage 1 bindings and Stage 2 trigger settings.
// Identical consecutive configurations are skipped without churning OS hotkey registrations.
func (s *Service) ApplyConfig(cfg ServiceConfig) ([]native.BindingFailure, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	if s.host == nil {
		return nil, nil
	}

	if cfg.ShortcutsDisabled {
		return nil, s.stopLocked()
	}

	normCfg := cloneServiceConfig(cfg)
	if s.started && s.hasLastCfg && serviceConfigEqual(s.lastCfg, normCfg) {
		return nil, nil
	}

	if !s.started {
		if err := s.host.Start(s.ctrl); err != nil {
			return nil, err
		}
		s.started = true
	}

	if s.ctrl != nil {
		s.ctrl.SetIdleTimeout(normCfg.IdleTimeout)
	}

	bindings := BuildStage1Bindings(normCfg)
	failures, err := s.host.SetStage1Bindings(bindings)
	if err != nil {
		return failures, err
	}
	for _, f := range failures {
		log.Printf("[Hotkey] Stage 1 registration conflict for %s: %s", f.Action, f.Reason)
	}

	preset := keymap.NormalizeStage2Trigger(normCfg.OSName, normCfg.Stage2TriggerID)
	if err := s.host.SetStage2Trigger(normCfg.PowerHUDEnabled, preset); err != nil {
		return failures, err
	}
	s.lastCfg = normCfg
	s.hasLastCfg = true
	return failures, nil
}

// Stop closes any open HUD session and stops OS listeners cleanly.
func (s *Service) Stop() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.stopLocked()
}

func (s *Service) stopLocked() error {
	s.hasLastCfg = false
	if s.ctrl != nil {
		s.ctrl.Close()
	}
	if !s.started || s.host == nil {
		return nil
	}
	s.started = false
	return s.host.Stop()
}

// BuildStage1Bindings filters and validates the enabled Stage 1 chords for cfg.OSName.
func BuildStage1Bindings(cfg ServiceConfig) []native.Stage1Binding {
	return buildStage1BindingsFromSpecs(cfg, keymap.DefaultStage1Specs())
}

func buildStage1BindingsFromSpecs(cfg ServiceConfig, specs []keymap.Stage1Spec) []native.Stage1Binding {
	mods := keymap.ModCtrl | keymap.ModAlt
	if cfg.OSName == "darwin" {
		mods = keymap.ModCtrl | keymap.ModSuper
	}

	out := make([]native.Stage1Binding, 0, len(specs))
	for _, spec := range specs {
		if cfg.DisabledStage1[spec.Action] {
			continue
		}
		if spec.Action == keymap.ActionFocusMode && !cfg.FocusModeAllowed {
			continue
		}
		if spec.Action == keymap.ActionFrame && !cfg.FrameToggleAllowed {
			continue
		}
		if spec.SingleDisplayOnly && !cfg.SingleDisplay {
			continue
		}
		if err := keymap.ValidatePersistentChord(cfg.OSName, mods, spec.Key); err != nil {
			log.Printf("[Hotkey] Skipping invalid persistent chord for %s: %v", spec.Action, err)
			continue
		}
		out = append(out, native.Stage1Binding{
			Action:            spec.Action,
			Key:               spec.Key,
			Letter:            spec.Letter,
			WinVK:             spec.WinVK,
			DarwinFallbackKVK: spec.DarwinFallbackKVK,
		})
	}
	return out
}
