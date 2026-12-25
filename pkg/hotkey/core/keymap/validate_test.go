package keymap

import (
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestValidatePersistentChord(t *testing.T) {
	tests := []struct {
		name    string
		osName  string
		mods    Mods
		key     PhysicalKey
		wantErr bool
	}{
		// Valid 2-modifier chords
		{"darwin ctrl+cmd+right", "darwin", ModCtrl | ModSuper, KeyNext, false},
		{"darwin ctrl+cmd+M", "darwin", ModCtrl | ModSuper, KeyFrame, false},
		{"windows ctrl+alt+right", "windows", ModCtrl | ModAlt, KeyNext, false},
		{"windows ctrl+alt+Z", "windows", ModCtrl | ModAlt, KeyBossMode, false},

		// Forbidden bare & single-modifier chords (prevents Cmd+Q / Cmd+F / Alt+Arrow hijacking)
		{"bare key forbidden", "darwin", ModNone, KeyGridTL, true},
		{"darwin cmd+Q forbidden", "darwin", ModSuper, KeyGridTL, true},
		{"darwin cmd+F forbidden", "darwin", ModSuper, KeyFrame, true},
		{"darwin cmd+right forbidden", "darwin", ModSuper, KeyNext, true},
		{"windows alt+left forbidden", "windows", ModAlt, KeyPrev, true},
		{"windows win+1 forbidden", "windows", ModSuper, KeyDigit1, true},
		{"ctrl only forbidden", "windows", ModCtrl, KeyGridMC, true},
		{"shift only forbidden", "darwin", ModShift, KeyGridTL, true},

		// Forbidden OS system traps
		{"darwin ctrl+cmd+space (emoji)", "darwin", ModCtrl | ModSuper, KeyCommitClose, true},
		{"darwin ctrl+cmd+Q (lock)", "darwin", ModCtrl | ModSuper, KeyGridTL, true},
		{"darwin ctrl+cmd+D (Look Up)", "darwin", ModCtrl | ModSuper, KeyGridMR, true},
		{"darwin ctrl+cmd+F (Full Screen)", "darwin", ModCtrl | ModSuper, KeyFrameLegacyF, true},
		{"windows ctrl+alt+del", "windows", ModCtrl | ModAlt, KeyDeleteOS, true},

		// KeyNone rejected
		{"key none rejected", "windows", ModCtrl | ModAlt, KeyNone, true},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := ValidatePersistentChord(tt.osName, tt.mods, tt.key)
			if tt.wantErr {
				assert.Error(t, err)
			} else {
				assert.NoError(t, err)
			}
		})
	}
}

func TestStage2TriggerPresets(t *testing.T) {
	macPresets := Stage2TriggerPresets("darwin")
	assert.NotEmpty(t, macPresets)
	assert.Equal(t, TriggerOptionTab, macPresets[0].ID, "macOS default Stage 2 trigger must be zero-battery Option+Tab")

	winPresets := Stage2TriggerPresets("windows")
	assert.NotEmpty(t, winPresets)
	assert.Equal(t, TriggerLeftModsTap, winPresets[0].ID, "Windows default Stage 2 trigger must be Left Ctrl+Alt tap")

	assert.Equal(t, TriggerOptionTab, NormalizeStage2Trigger("darwin", ""))
	assert.Equal(t, TriggerOptionTab, NormalizeStage2Trigger("darwin", "unknown_garbage"))
	assert.Equal(t, TriggerCtrlOptSpace, NormalizeStage2Trigger("darwin", TriggerCtrlOptSpace))
	assert.Equal(t, TriggerLeftModsTap, NormalizeStage2Trigger("windows", ""))
	assert.Equal(t, TriggerCtrlAltBackslash, NormalizeStage2Trigger("windows", TriggerCtrlAltBackslash))

	linuxPresets := Stage2TriggerPresets("linux")
	assert.NotEmpty(t, linuxPresets)
	assert.Equal(t, TriggerCtrlAltBackslash, NormalizeStage2Trigger("linux", ""))
}
