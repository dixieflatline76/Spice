package hotkey

import (
	"sync"
	"time"

	"github.com/dixieflatline76/Spice/v3/pkg/hotkey/core/controller"
	"github.com/dixieflatline76/Spice/v3/pkg/hotkey/core/keymap"
	"github.com/dixieflatline76/Spice/v3/pkg/hotkey/native"
)

// ServiceConfig captures the user preferences that control the floating Quick Bar shortcut.
type ServiceConfig struct {
	OSName          string
	QuickBarEnabled bool
	Stage2TriggerID keymap.Stage2TriggerID
	IdleTimeout     time.Duration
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

func effectiveIdleTimeout(d time.Duration) time.Duration {
	if d <= 0 {
		return controller.DefaultIdleTimeout
	}
	return d
}

func serviceConfigEqual(a, b ServiceConfig) bool {
	return a.OSName == b.OSName &&
		a.QuickBarEnabled == b.QuickBarEnabled &&
		keymap.NormalizeStage2Trigger(a.OSName, a.Stage2TriggerID) == keymap.NormalizeStage2Trigger(b.OSName, b.Stage2TriggerID) &&
		effectiveIdleTimeout(a.IdleTimeout) == effectiveIdleTimeout(b.IdleTimeout)
}

// ApplyConfig starts (or stops) OS listeners and applies the Quick Bar summon trigger settings.
// Identical consecutive configurations are skipped without churning OS hotkey registrations.
func (s *Service) ApplyConfig(cfg ServiceConfig) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	if s.host == nil {
		return nil
	}

	if !cfg.QuickBarEnabled {
		return s.stopLocked()
	}

	if s.started && s.hasLastCfg && serviceConfigEqual(s.lastCfg, cfg) {
		return nil
	}

	if !s.started {
		if err := s.host.Start(s.ctrl); err != nil {
			return err
		}
		s.started = true
	}

	if s.ctrl != nil {
		s.ctrl.SetIdleTimeout(cfg.IdleTimeout)
	}

	preset := keymap.NormalizeStage2Trigger(cfg.OSName, cfg.Stage2TriggerID)
	if err := s.host.SetStage2Trigger(true, preset); err != nil {
		return err
	}
	s.lastCfg = cfg
	s.hasLastCfg = true
	return nil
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
