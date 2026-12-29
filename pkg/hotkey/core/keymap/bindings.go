package keymap

// Stage2TriggerID identifies a validated Quick Bar (Stage 2) HUD summon preset.
type Stage2TriggerID string

const (
	TriggerLeftModsTap      Stage2TriggerID = "left_mods_tap"      // Windows default: tap Left Ctrl + Left Alt (0 idle wakeups)
	TriggerOptionTab        Stage2TriggerID = "option_tab"         // macOS default: Option + Tab (0 polling / 0 battery impact)
	TriggerCtrlOptSpace     Stage2TriggerID = "ctrl_opt_space"     // macOS alternate: Control + Option + Space
	TriggerCtrlCmdBackslash Stage2TriggerID = "ctrl_cmd_backslash" // macOS alternate: Control + Command + \
	TriggerCtrlAltBackslash Stage2TriggerID = "ctrl_alt_backslash" // Windows alternate: Ctrl + Alt + \
	TriggerCtrlAltSpace     Stage2TriggerID = "ctrl_alt_space"     // Windows alternate: Ctrl + Alt + Space
)

// Stage2TriggerPreset describes a user-selectable Quick Bar summon gesture.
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
