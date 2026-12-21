package keymap

// Stage1Spec defines one global all-displays (and single-monitor) Stage 1 chord.
type Stage1Spec struct {
	Action            ActionID
	Key               PhysicalKey
	Letter            byte   // Non-zero for printed-letter bindings (resolved per-layout on macOS & AltGr-checked on Windows)
	WinVK             uint16 // Logical Win32 VK
	DarwinFallbackKVK uint16 // Fallback Carbon kVK (used directly for arrows or when UCKeyTranslate returns non-Latin)
	DefaultEnabled    bool
	FullEditionOnly   bool
	SingleDisplayOnly bool
}

// DefaultStage1Specs returns the canonical 11 Stage 1 chords. Single-display-only
// curation/framing chords (Favorite, Block, Frame) are only registered and executed
// when exactly 1 display is connected.
func DefaultStage1Specs() []Stage1Spec {
	return []Stage1Spec{
		{Action: ActionNext, Key: KeyNext, WinVK: 0x27, DarwinFallbackKVK: 124, DefaultEnabled: true},
		{Action: ActionPrev, Key: KeyPrev, WinVK: 0x25, DarwinFallbackKVK: 123, DefaultEnabled: true},
		{Action: ActionFavorite, Key: KeyFav, WinVK: 0x26, DarwinFallbackKVK: 126, DefaultEnabled: true, SingleDisplayOnly: true},
		{Action: ActionBlock, Key: KeyBlock, WinVK: 0x28, DarwinFallbackKVK: 125, DefaultEnabled: true, SingleDisplayOnly: true},
		{Action: ActionFrame, Key: KeyFrame, Letter: 'M', WinVK: 0x4D, DarwinFallbackKVK: 46, DefaultEnabled: true, SingleDisplayOnly: true},
		{Action: ActionPause, Key: KeyPause, Letter: 'P', WinVK: 0x50, DarwinFallbackKVK: 35, DefaultEnabled: true},
		{Action: ActionShuffle, Key: KeyShuffle, Letter: 'R', WinVK: 0x52, DarwinFallbackKVK: 15, DefaultEnabled: true},
		{Action: ActionInfo, Key: KeyInfo, Letter: 'I', WinVK: 0x49, DarwinFallbackKVK: 34, DefaultEnabled: true},
		{Action: ActionFocusMode, Key: KeyBossMode, Letter: 'Z', WinVK: 0x5A, DarwinFallbackKVK: 6, DefaultEnabled: true, FullEditionOnly: true},
		{Action: ActionPreferences, Key: KeyPreferences, Letter: 'O', WinVK: 0x4F, DarwinFallbackKVK: 31, DefaultEnabled: true},
		{Action: ActionSync, Key: KeySync, Letter: 'Y', WinVK: 0x59, DarwinFallbackKVK: 16, DefaultEnabled: true},
	}
}

// Stage2TriggerID identifies a validated Stage 2 HUD summon preset.
type Stage2TriggerID string

const (
	TriggerLeftModsTap      Stage2TriggerID = "left_mods_tap"      // Windows default: tap Left Ctrl + Left Alt (0 idle wakeups)
	TriggerOptionTab        Stage2TriggerID = "option_tab"         // macOS default: Option + Tab (0 polling / 0 battery impact)
	TriggerCtrlOptSpace     Stage2TriggerID = "ctrl_opt_space"     // macOS alternate: Control + Option + Space
	TriggerCtrlCmdBackslash Stage2TriggerID = "ctrl_cmd_backslash" // macOS alternate: Control + Command + \
	TriggerCtrlAltBackslash Stage2TriggerID = "ctrl_alt_backslash" // Windows alternate: Ctrl + Alt + \
	TriggerCtrlAltSpace     Stage2TriggerID = "ctrl_alt_space"     // Windows alternate: Ctrl + Alt + Space
)

// Stage2TriggerPreset describes a user-selectable Stage 2 summon gesture.
type Stage2TriggerPreset struct {
	ID         Stage2TriggerID
	DisplayKey string
}

// Stage2TriggerPresets returns the ordered presets for osName ("darwin", "windows", "linux").
// Index 0 is always the platform default.
func Stage2TriggerPresets(osName string) []Stage2TriggerPreset {
	switch osName {
	case "darwin":
		return []Stage2TriggerPreset{
			{ID: TriggerOptionTab, DisplayKey: "Option + Tab (⌥⇥)"},
			{ID: TriggerCtrlOptSpace, DisplayKey: "Control + Option + Space (⌃⌥Space)"},
			{ID: TriggerCtrlCmdBackslash, DisplayKey: "Control + Command + \\ (⌃⌘\\)"},
		}
	case "windows":
		return []Stage2TriggerPreset{
			{ID: TriggerLeftModsTap, DisplayKey: "Tap Left Ctrl + Left Alt"},
			{ID: TriggerCtrlAltBackslash, DisplayKey: "Ctrl + Alt + \\"},
			{ID: TriggerCtrlAltSpace, DisplayKey: "Ctrl + Alt + Space"},
		}
	default:
		return []Stage2TriggerPreset{
			{ID: TriggerCtrlAltBackslash, DisplayKey: "Ctrl + Alt + \\"},
		}
	}
}

// NormalizeStage2Trigger returns a valid Stage2TriggerID for osName, falling back to its default.
func NormalizeStage2Trigger(osName string, id Stage2TriggerID) Stage2TriggerID {
	presets := Stage2TriggerPresets(osName)
	for _, p := range presets {
		if p.ID == id {
			return id
		}
	}
	return presets[0].ID
}
