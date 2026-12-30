package native

import (
	"image"
	"time"

	"github.com/dixieflatline76/Spice/v3/pkg/hotkey/core/keymap"
	"github.com/dixieflatline76/Spice/v3/pkg/hotkey/core/minimap"
)

// Capabilities advertises what OS-level features a HostAdapter supports.
type Capabilities uint8

const (
	CapModifierTapGate Capabilities = 1 << iota
	CapStage2TriggerChord
	CapNonActivatingHUD
)

// MonitorSnapshot is a pure-Go value snapshot of one display's state taken once when the HUD opens.
type MonitorSnapshot struct {
	ID           int
	Name         string
	Primary      bool
	Bounds       image.Rectangle
	ImageID      string
	Paused       bool
	Favorited    bool
	ActiveAnchor int // 200..209 (keymap.AnchorAuto..AnchorBottomRight)
	FrameActive  bool
	LockFrame    bool
}

// HUDViewModel is the complete immutable view state passed to core/hudrender and native HUD blitters.
type HUDViewModel struct {
	Visible                  bool
	DarkTheme                bool
	SpawnMonitorID           int
	SpawnBounds              image.Rectangle
	TargetID                 int // -1 = All Displays, otherwise MonitorSnapshot.ID
	Monitors                 []MonitorSnapshot
	MiniMapRects             []minimap.NormRect
	GridLabels               [9]string
	ActiveAnchor             int
	FrameActive              bool
	Paused                   bool
	Favorited                bool
	FocusModeActive          bool // True while Focus Mode hides desktop wallpapers (highlights H chip & dims wallpaper controls)
	AskChilliAllowed         bool // True in Full Edition (renders [🌶 Space] Ask Chilli badge on the Quick Bar)
	ShowZoneLabels           bool // True in progressive onboarding / labeled mode (renders zone headers & ALL hint)
	ZoneHeaders              [4]string
	AllDisplaysHint          string
	SpaceLabel               string
	PerImageControlsDisabled bool // True on 2+ displays when TargetID == -1 (All Displays)
	OutOfRangeBump           bool
	Processing               bool    // True while a blocking frame/crop reprocess is running
	StatusText               string  // Localized status banner rendered over dimmed controls while Processing is true
	IdleFraction             float64 // 1.0 -> 0.0 for the 2px bottom countdown hairline
	IdleRemaining            time.Duration
}

// EventSink receives asynchronous input callbacks from a HostAdapter.
type EventSink interface {
	OnStage2Trigger()
	OnStage2Key(key keymap.PhysicalKey)
	OnOutsideClick()
	OnAppFocusChanged()
}

// HostAdapter is the thin per-OS boundary for the Quick Bar summon hotkey and non-activating HUD overlay.
type HostAdapter interface {
	Capabilities() Capabilities
	Start(sink EventSink) error
	Stop() error
	SetStage2Trigger(enabled bool, preset keymap.Stage2TriggerID) error
	ArmStage2AndShowHUD(vm HUDViewModel) error
	UpdateHUD(vm HUDViewModel) error
	DisarmStage2AndHideHUD() error
	CursorAndGridLabels() (cursor image.Point, hasCursor bool, gridLabels [9]string)
}

// WallpaperPort decouples core/controller from pkg/wallpaper.Plugin (strict Hexagonal Port).
type WallpaperPort interface {
	SnapshotHUDMonitors() []MonitorSnapshot
	IsDarkTheme() bool
	IsFocusModeActive() bool
	IsFocusModeAllowed() bool
	IsAskChilliAllowed() bool
	ShouldShowQuickBarLabels() bool
	RecordQuickBarAction()
	QuickBarLabels() (zones [4]string, allHint string, spaceLabel string)
	IsFrameToggleAllowed() bool
	IsTuningBusy() bool
	ProcessingStatusText() string
	SetNextWallpaper(monitorID int)
	SetPreviousWallpaper(monitorID int)
	TriggerFavorite(monitorID int)
	DeleteCurrentImage(monitorID int)
	TogglePauseMonitor(monitorID int)
	TriggerShuffle(monitorID int)
	ViewCurrentImageOnWeb(monitorID int)
	DispatchToggleVirtualFrame(monitorID int)
	ToggleVirtualFrameAndWait(monitorID int) bool
	SetCropAnchor(monitorID int, anchor int)
	SetCropAnchorAndWait(monitorID int, anchor int) bool
	EvictTuningCaches()
	SyncMonitors()
	ToggleFocusMode()
	OpenSettings()
	TriggerAskChilli(monitorID int, spawnBounds image.Rectangle)
}

// Timer represents a cancellable one-shot timer.
type Timer interface {
	Stop() bool
}

// Clock abstracts time for deterministic pure-Go unit tests (no time.Sleep).
type Clock interface {
	Now() time.Time
	AfterFunc(d time.Duration, f func()) Timer
}

// RealClock implements Clock using the Go standard library time package.
type RealClock struct{}

func (RealClock) Now() time.Time { return time.Now() }

func (RealClock) AfterFunc(d time.Duration, f func()) Timer {
	return time.AfterFunc(d, f)
}
