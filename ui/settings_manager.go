package ui

import (
	"context"
	"fmt"
	"net/url"
	"sort"
	"strings"
	"time"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/canvas"
	"fyne.io/fyne/v2/container"
	"fyne.io/fyne/v2/data/validation"
	"fyne.io/fyne/v2/dialog"
	"fyne.io/fyne/v2/layout"
	"fyne.io/fyne/v2/theme"
	"fyne.io/fyne/v2/widget"
	"github.com/dixieflatline76/Spice/v3/asset"
	"github.com/dixieflatline76/Spice/v3/pkg/i18n"
	"github.com/dixieflatline76/Spice/v3/pkg/ui/schema"
	"github.com/dixieflatline76/Spice/v3/pkg/ui/setting"
	utilLog "github.com/dixieflatline76/Spice/v3/util/log"
)

// SettingsManager handles UI elements for settings.
type SettingsManager struct {
	chgPrefsCallbacks   map[string]func()
	refreshFlags        map[string]bool
	refreshFuncs        []func()
	uiRefreshFuncs      []func()
	registry            map[string]interface{}
	valueGetters        map[string]func() interface{}
	checkAndEnableApply func()
	applyButton         *widget.Button
	prefsWindow         fyne.Window
	onSettingsSaved     []func()
	managedWidgets      []managedWidget // Track widgets with EnabledIf conditions
	allWidgets          map[string]fyne.CanvasObject
	statusLabels        map[string]*widget.Label     // NEW: Maps setting names to their status labels
	validationErrors    map[string]bool              // Active validation failures on staged settings
	applyFuncs          map[string]func(interface{}) // Type-safe wrappers for native apply functions
	isRenderingCompact  bool                         // Tracks if the current section being rendered is compact
	assetMgr            *asset.Manager

	// queueDialogs holds back dialogs requested while a brand-new preferences window is still
	// being built (no content/size yet). Fyne permanently clamps an overlay shown on a not-yet-sized
	// canvas to that tiny size, so CreatePreferencesWindow shows them via showQueuedDialogs() after Show().
	queueDialogs            bool
	queuedDialogs           []func()
	cachedDisplayBadgeWidth float32
}

type managedWidget struct {
	widget    fyne.CanvasObject
	enabledIf func() bool
	visibleIf func() bool
}

type selectConfig struct {
	Name         string
	Options      []string
	InitialValue interface{}
	Label        fyne.CanvasObject
	HelpContent  fyne.CanvasObject
	OnChanged    func(string, interface{})
	ApplyFunc    func(interface{})
	NeedsRefresh bool
	EnabledIf    func() bool
	VisibleIf    func() bool
}

type boolConfig struct {
	Name         string
	InitialValue bool
	LabelText    string
	Label        fyne.CanvasObject
	HelpContent  fyne.CanvasObject
	OnChanged    func(bool)
	ApplyFunc    func(bool)
	NeedsRefresh bool
	EnabledIf    func() bool
	VisibleIf    func() bool
}

type textEntrySettingConfig struct {
	Name               string
	InitialValue       string
	PlaceHolder        string
	Label              fyne.CanvasObject
	HelpContent        fyne.CanvasObject
	Validator          fyne.StringValidator
	OnChanged          func(string)
	PostValidateCheck  func(string) error
	ApplyFunc          func(string)
	NeedsRefresh       bool
	SkipApply          bool
	DisplayStatus      bool
	IsPassword         bool
	IsNumeric          bool
	EnabledIf          func() bool
	VisibleIf          func() bool
	ValidationDebounce time.Duration
}

type buttonWithConfirmationConfig struct {
	Name           string
	Label          fyne.CanvasObject
	HelpContent    fyne.CanvasObject
	ButtonText     string
	ConfirmTitle   string
	ConfirmMessage string
	Importance     widget.Importance
	OnPressed      func()
	IconName       string
	EnabledIf      func() bool
	VisibleIf      func() bool
}

type asyncButtonConfig struct {
	Name            string
	ButtonText      string
	LoadingText     string
	Importance      widget.Importance
	OnPressed       func() error
	OnCompleted     func(error)
	TargetStatusKey string
	NeedsRefresh    bool
	IconName        string
	EnabledIf       func() bool
	VisibleIf       func() bool
}

type buttonConfig struct {
	Name        string
	Label       fyne.CanvasObject
	HelpContent fyne.CanvasObject
	ButtonText  string
	Importance  widget.Importance
	OnPressed   func()
	IconName    string
	EnabledIf   func() bool
	VisibleIf   func() bool
}

// NewSettingsManager creates a new SettingsManager.
func NewSettingsManager(window fyne.Window) setting.SettingsManager {
	cpcs := make(map[string]func())
	rns := make(map[string]bool)
	rfs := make([]func(), 0)

	sm := &SettingsManager{
		chgPrefsCallbacks:   cpcs,
		refreshFlags:        rns,
		refreshFuncs:        rfs,
		registry:            make(map[string]interface{}),
		valueGetters:        make(map[string]func() interface{}),
		checkAndEnableApply: nil,
		applyButton:         nil,
		prefsWindow:         window,
		onSettingsSaved:     make([]func(), 0),
		managedWidgets:      make([]managedWidget, 0),
		allWidgets:          make(map[string]fyne.CanvasObject),
		statusLabels:        make(map[string]*widget.Label),
		validationErrors:    make(map[string]bool),
		applyFuncs:          make(map[string]func(interface{})),
		assetMgr:            asset.NewManager(),
	}

	sm.applyButton = createApplyButton(sm)
	sm.checkAndEnableApply = func() {
		// Evaluate UI dependencies first
		sm.refreshWidgetStates()

		if !sm.hasActiveVisibleValidationError() && (len(sm.refreshFlags) > 0 || len(sm.chgPrefsCallbacks) > 0) {
			sm.applyButton.Enable() // Enable if changes or refresh needed and no visible invalid input
		} else {
			sm.applyButton.Disable() // Otherwise, disable
		}
		sm.applyButton.Refresh()
	}

	return sm
}

func (sm *SettingsManager) hasActiveVisibleValidationError() bool {
	for name := range sm.validationErrors {
		w, ok := sm.allWidgets[name]
		if !ok || w.Visible() {
			return true
		}
	}
	return false
}

// SeedBaseline seeds the initial state for a setting to track changes.
func (sm *SettingsManager) SeedBaseline(name string, val interface{}) {
	sm.registry[name] = val
}

// OpenURL opens the specified URL in the system's default browser.
func (sm *SettingsManager) OpenURL(u string) {
	if parsed, err := url.Parse(u); err == nil {
		_ = fyne.CurrentApp().OpenURL(parsed)
	}
}

// refreshWidgetStates evaluates all EnabledIf and VisibleIf conditions and updates widget states.
func (sm *SettingsManager) refreshWidgetStates() {
	visibilityChanged := false
	for _, mw := range sm.managedWidgets {
		// Handle Visibility
		if mw.visibleIf != nil {
			shouldShow := mw.visibleIf()
			if mw.widget.Visible() != shouldShow {
				visibilityChanged = true
			}
			if shouldShow {
				mw.widget.Show()
			} else {
				mw.widget.Hide()
			}
		}

		// Handle Enabling (requires fyne.Disableable)
		if mw.enabledIf != nil {
			if d, ok := mw.widget.(fyne.Disableable); ok {
				if mw.enabledIf() {
					d.Enable()
				} else {
					d.Disable()
				}
			}
		}
	}
	if visibilityChanged && sm.prefsWindow != nil && sm.prefsWindow.Content() != nil {
		sm.prefsWindow.Content().Refresh()
	}
}

// GetValue returns the live/current value for a setting from its valueGetter.
func (sm *SettingsManager) GetValue(name string) interface{} {
	val, ok := sm.valueGetters[name]
	if !ok || val == nil {
		return nil
	}
	return val()
}

// SetValue programmatically updates the live value of a setting.
func (sm *SettingsManager) SetValue(name string, val interface{}) {
	w, ok := sm.allWidgets[name]
	if !ok {
		return
	}

	fyne.Do(func() {
		switch v := w.(type) {
		case *widget.Check:
			if b, ok := val.(bool); ok {
				v.SetChecked(b)
				v.Refresh()
			}
		case *widget.Entry:
			if s, ok := val.(string); ok {
				v.SetText(s)
				v.Refresh()
			}
		case *widget.Select:
			if i, ok := val.(int); ok {
				v.SetSelectedIndex(i)
				v.Refresh()
			} else if s, ok := val.(string); ok {
				v.SetSelected(s)
				v.Refresh()
			}
		case *widget.Slider:
			if f, ok := val.(float64); ok {
				v.SetValue(f)
				v.Refresh()
			}
		}

		sm.refreshWidgetStates()
	})
}

// GetBaseline returns the initial state for a setting.
func (sm *SettingsManager) GetBaseline(name string) interface{} {
	return sm.registry[name]
}

// HasPendingChange returns true if the user has toggled a setting but not yet applied.
func (sm *SettingsManager) HasPendingChange(name string) bool {
	_, exists := sm.chgPrefsCallbacks[name]
	return exists
}

// CreateApplyButton is a helper function that creates and sets up the Apply Changes button.
func createApplyButton(sm *SettingsManager) *widget.Button {
	var applyButton *widget.Button
	applyButton = widget.NewButton(i18n.T("Apply Changes"), func() {
		originalText := applyButton.Text
		sm.applyButton.Disable()
		sm.applyButton.SetText(i18n.T("Applying changes, please wait..."))
		sm.applyButton.Refresh()
		fyne.Do(func() {
			defer func() {

				// Notify listeners that settings have been saved (e.g. refresh UI counters)
				for _, cb := range sm.onSettingsSaved {
					cb()
				}

				// Disable the Apply button after saving
				if sm.applyButton != nil {
					sm.applyButton.Disable()
				}
				sm.applyButton.SetText(originalText)
				sm.applyButton.Refresh()
			}()

			if len(sm.chgPrefsCallbacks) > 0 {
				var deactivateNames []string
				var otherNames []string
				for name := range sm.chgPrefsCallbacks {
					if baseline, isBool := sm.registry[name].(bool); isBool && baseline {
						deactivateNames = append(deactivateNames, name)
					} else {
						otherNames = append(otherNames, name)
					}
				}
				sort.Strings(deactivateNames)
				sort.Strings(otherNames)
				orderedNames := append(deactivateNames, otherNames...)
				for _, name := range orderedNames {
					callback := sm.chgPrefsCallbacks[name]
					if callback != nil {
						callback()
					}
					// Update registry baseline so subsequent changes are compared to NEW state
					if getter, ok := sm.valueGetters[name]; ok {
						sm.registry[name] = getter()
					}
				}
				sm.chgPrefsCallbacks = make(map[string]func())
			}

			// Conditional refresh based on dirty flags (evaluated during ApplyFuncs above)
			if len(sm.refreshFlags) > 0 {
				sm.fullRefresh()
				sm.refreshFlags = make(map[string]bool)
			}
		})
	})
	applyButton.Disable()
	return applyButton
}

// GetApplySettingsButton returns the Apply Changes button from the SettingsManager to be used in the UI.
func (sm *SettingsManager) GetApplySettingsButton() *widget.Button {
	return sm.applyButton
}

// renderSelectSetting creates a reusable select widget.
func (sm *SettingsManager) renderSliderSetting(cfg *schema.SliderItem, header *fyne.Container) {
	slider := widget.NewSlider(cfg.Min, cfg.Max)
	slider.Step = cfg.Step
	slider.SetValue(cfg.InitialValue)

	valLabel := widget.NewLabel(fmt.Sprintf(cfg.Format, cfg.InitialValue))

	slider.OnChanged = func(f float64) {
		valLabel.SetText(fmt.Sprintf(cfg.Format, f))
	}

	sm.registry[cfg.Name] = cfg.InitialValue

	if cfg.ApplyFunc != nil {
		sm.applyFuncs[cfg.Name] = func(val interface{}) {
			cfg.ApplyFunc(val.(float64))
		}
	}

	slider.OnChangeEnded = func(f float64) {
		if f != sm.registry[cfg.Name].(float64) {
			applyFunc := cfg.ApplyFunc
			needsRefresh := cfg.NeedsRefresh
			settingName := cfg.Name
			sm.chgPrefsCallbacks[settingName] = func() {
				if applyFunc != nil {
					applyFunc(f)
				}
				if needsRefresh {
					sm.refreshFlags[settingName] = true
				}
			}
		} else {
			delete(sm.chgPrefsCallbacks, cfg.Name)
		}
		if cfg.OnChanged != nil {
			cfg.OnChanged(f)
		}
		sm.checkAndEnableApply()
	}

	sm.valueGetters[cfg.Name] = func() interface{} {
		return slider.Value
	}

	container := container.NewBorder(nil, nil, nil, valLabel, slider)

	var labelRow fyne.CanvasObject
	if cfg.Label != "" && !sm.isRenderingCompact {
		labelRow = NewSplitRow(sm.CreateSettingTitleLabel(cfg.Label), container, SplitProportion.OneThird)
	} else {
		labelRow = container
	}
	header.Add(labelRow)

	var helpContent fyne.CanvasObject
	if cfg.Help != "" {
		helpContent = sm.CreateSettingDescriptionLabel(cfg.Help)
		header.Add(helpContent)
	}

	if cfg.EnabledIf != nil || cfg.VisibleIf != nil {
		sm.managedWidgets = append(sm.managedWidgets, managedWidget{
			widget:    slider,
			enabledIf: cfg.EnabledIf,
			visibleIf: cfg.VisibleIf,
		})
		if cfg.VisibleIf != nil {
			sm.managedWidgets = append(sm.managedWidgets, managedWidget{
				widget:    labelRow,
				visibleIf: cfg.VisibleIf,
			})
			if helpContent != nil {
				sm.managedWidgets = append(sm.managedWidgets, managedWidget{
					widget:    helpContent,
					visibleIf: cfg.VisibleIf,
				})
			}
		}
	}
	sm.allWidgets[cfg.Name] = slider
}

func (sm *SettingsManager) renderSelectSetting(cfg *selectConfig, header *fyne.Container) {
	selectWidget := widget.NewSelect(cfg.Options, func(selected string) {})
	selectWidget.SetSelectedIndex(cfg.InitialValue.(int))
	sm.registry[cfg.Name] = cfg.InitialValue.(int)
	sm.applyFuncs[cfg.Name] = func(val interface{}) {
		switch v := val.(type) {
		case int:
			cfg.ApplyFunc(v)
		case string:
			for i, opt := range cfg.Options {
				if opt == v {
					cfg.ApplyFunc(i)
					return
				}
			}
		}
	}
	sm.valueGetters[cfg.Name] = func() interface{} {
		return selectWidget.SelectedIndex()
	}

	label := cfg.Label
	labelIsEmpty := true
	if label != nil {
		if l, ok := label.(*widget.Label); ok {
			if l.Text != "" {
				labelIsEmpty = false
			}
		} else {
			labelIsEmpty = false
		}
	}

	var labelRow fyne.CanvasObject
	if !labelIsEmpty {
		labelRow = NewSplitRow(cfg.Label, selectWidget, SplitProportion.OneThird)
		header.Add(labelRow)
	} else {
		header.Add(selectWidget)
	}

	if cfg.HelpContent != nil {
		header.Add(cfg.HelpContent)
	}

	selectWidget.OnChanged = func(s string) {
		options := cfg.Options
		selectedIndex := -1
		for i, opt := range options {
			if opt == s { // Assuming cfg.Options are strings
				selectedIndex = i
				break
			}
		}

		if selectedIndex != sm.registry[cfg.Name].(int) {
			sm.chgPrefsCallbacks[cfg.Name] = func() {
				cfg.ApplyFunc(selectedIndex)
				if cfg.NeedsRefresh {
					sm.refreshFlags[cfg.Name] = true
				}
			}
		} else {
			delete(sm.chgPrefsCallbacks, cfg.Name)
		}

		if cfg.OnChanged != nil {
			cfg.OnChanged(s, selectedIndex)
		}

		sm.checkAndEnableApply()
	}

	// Register value getter for dependency tracking
	sm.valueGetters[cfg.Name] = func() interface{} {
		s := selectWidget.Selected
		options := cfg.Options
		for i, opt := range options {
			if opt == s { // Assuming cfg.Options are strings
				return i
			}
		}
		return -1
	}

	// Track if it has an EnabledIf or VisibleIf condition.
	// When VisibleIf is set, also register the label row and help text
	// so they are hidden/shown together with the dropdown.
	if cfg.EnabledIf != nil || cfg.VisibleIf != nil {
		sm.managedWidgets = append(sm.managedWidgets, managedWidget{
			widget:    selectWidget,
			enabledIf: cfg.EnabledIf,
			visibleIf: cfg.VisibleIf,
		})
		if cfg.VisibleIf != nil {
			if labelRow != nil {
				sm.managedWidgets = append(sm.managedWidgets, managedWidget{
					widget:    labelRow,
					visibleIf: cfg.VisibleIf,
				})
			}
			if cfg.HelpContent != nil {
				sm.managedWidgets = append(sm.managedWidgets, managedWidget{
					widget:    cfg.HelpContent,
					visibleIf: cfg.VisibleIf,
				})
			}
		}
	}

	sm.allWidgets[cfg.Name] = selectWidget
}

// renderBoolSetting creates a reusable boolean check setting.
func (sm *SettingsManager) renderBoolSetting(cfg *boolConfig, header *fyne.Container) *widget.Check {
	label := cfg.Label
	labelIsEmpty := true
	if label != nil {
		if l, ok := label.(*widget.Label); ok {
			if l.Text != "" {
				labelIsEmpty = false
			}
		} else {
			labelIsEmpty = false
		}
	}

	checkText := ""
	if labelIsEmpty {
		checkText = cfg.LabelText
	}

	check := widget.NewCheck(checkText, nil)
	check.SetChecked(cfg.InitialValue)
	sm.registry[cfg.Name] = cfg.InitialValue
	sm.applyFuncs[cfg.Name] = func(val interface{}) {
		cfg.ApplyFunc(val.(bool))
	}

	// Keep a reference to the label row so we can manage its visibility
	var labelRow fyne.CanvasObject
	if labelIsEmpty {
		header.Add(check)
	} else {
		labelRow = NewSplitRow(label, check, SplitProportion.OneThird)
		header.Add(labelRow)
	}
	if cfg.HelpContent != nil {
		header.Add(cfg.HelpContent)
	}

	check.OnChanged = func(b bool) {
		if b != sm.registry[cfg.Name].(bool) {
			sm.chgPrefsCallbacks[cfg.Name] = func() {
				cfg.ApplyFunc(b)
				if cfg.NeedsRefresh {
					sm.refreshFlags[cfg.Name] = true
				}
			}
		} else {
			delete(sm.chgPrefsCallbacks, cfg.Name)
		}

		if cfg.OnChanged != nil {
			cfg.OnChanged(b)
		}

		sm.checkAndEnableApply()
	}

	// Register value getter for dependency tracking
	sm.valueGetters[cfg.Name] = func() interface{} {
		return check.Checked
	}

	// Track if it has an EnabledIf or VisibleIf condition.
	// When VisibleIf is set, also register the label row and help text
	// so they are hidden/shown together with the checkbox.
	if cfg.EnabledIf != nil || cfg.VisibleIf != nil {
		sm.managedWidgets = append(sm.managedWidgets, managedWidget{
			widget:    check,
			enabledIf: cfg.EnabledIf,
			visibleIf: cfg.VisibleIf,
		})
		if cfg.VisibleIf != nil {
			if labelRow != nil {
				sm.managedWidgets = append(sm.managedWidgets, managedWidget{
					widget:    labelRow,
					visibleIf: cfg.VisibleIf,
				})
			}
			if cfg.HelpContent != nil {
				sm.managedWidgets = append(sm.managedWidgets, managedWidget{
					widget:    cfg.HelpContent,
					visibleIf: cfg.VisibleIf,
				})
			}
		}
	}

	sm.allWidgets[cfg.Name] = check
	return check
}

// renderTextEntrySetting creates a reusable text entry setting.
func (sm *SettingsManager) renderTextEntrySetting(cfg *textEntrySettingConfig, header *fyne.Container) *widget.Entry {
	entry := widget.NewEntry()
	entry.SetPlaceHolder(cfg.PlaceHolder)
	entry.SetText(cfg.InitialValue)
	sm.registry[cfg.Name] = cfg.InitialValue
	sm.applyFuncs[cfg.Name] = func(val interface{}) {
		cfg.ApplyFunc(val.(string))
	}
	sm.valueGetters[cfg.Name] = func() interface{} {
		return entry.Text
	}
	sm.allWidgets[cfg.Name] = entry

	if cfg.IsPassword {
		entry.Password = true
	}

	if cfg.Validator != nil {
		entry.Validator = cfg.Validator
	}

	label := cfg.Label
	// Density Optimization: If label is nil or a label with empty text, skip the SplitRow for the input.
	// We check for *widget.Label specifically to see if it's the standard label we created.
	labelIsEmpty := true
	if label != nil {
		if l, ok := label.(*widget.Label); ok {
			if l.Text != "" {
				labelIsEmpty = false
			}
		} else {
			labelIsEmpty = false
		}
	}

	statusLabel := widget.NewLabel("")
	sm.statusLabels[cfg.Name] = statusLabel

	var labelRow fyne.CanvasObject
	if labelIsEmpty {
		header.Add(entry)
	} else {
		labelRow = NewSplitRow(label, entry, SplitProportion.OneThird)
		header.Add(labelRow)
	}

	var helpRow fyne.CanvasObject
	if cfg.HelpContent != nil {
		helpRow = NewSplitRowWithAlignment(cfg.HelpContent, statusLabel, SplitProportion.TwoThirds, SplitAlign.Opposed)
		header.Add(helpRow)
	} else if !labelIsEmpty {
		// Only add empty status row if we have a label (to keep alignment)
		helpRow = NewSplitRow(widget.NewLabel(""), statusLabel, SplitProportion.TwoThirds)
		header.Add(helpRow)
	}

	var debounceTimer *time.Timer
	entry.OnChanged = func(s string) {
		if cfg.IsNumeric {
			var clean []rune
			for _, r := range s {
				if r >= '0' && r <= '9' {
					clean = append(clean, r)
				}
			}
			for len(clean) > 1 && clean[0] == '0' {
				clean = clean[1:]
			}
			cleanStr := string(clean)
			if s != cleanStr {
				entry.SetText(cleanStr)
				return
			}
		}

		sm.handleTextEntryChanged(s, cfg, entry, statusLabel, &debounceTimer)
	}

	// Track if it has an EnabledIf or VisibleIf condition.
	// When VisibleIf is set, also register label and help rows so hidden entries leave no orphan labels.
	if cfg.EnabledIf != nil || cfg.VisibleIf != nil {
		sm.managedWidgets = append(sm.managedWidgets, managedWidget{
			widget:    entry,
			enabledIf: cfg.EnabledIf,
			visibleIf: cfg.VisibleIf,
		})
		if cfg.VisibleIf != nil {
			if labelRow != nil {
				sm.managedWidgets = append(sm.managedWidgets, managedWidget{
					widget:    labelRow,
					visibleIf: cfg.VisibleIf,
				})
			}
			if helpRow != nil {
				sm.managedWidgets = append(sm.managedWidgets, managedWidget{
					widget:    helpRow,
					visibleIf: cfg.VisibleIf,
				})
			}
		}
	}

	return entry
}

func (sm *SettingsManager) handleTextEntryChanged(s string, cfg *textEntrySettingConfig, entry *widget.Entry, statusLabel *widget.Label, debounceTimer **time.Timer) {
	if *debounceTimer != nil {
		(*debounceTimer).Stop()
	}

	var entryErr error
	if cfg.Validator != nil {
		entryErr = entry.Validate()
	}

	if entryErr != nil {
		statusLabel.SetText(entryErr.Error())
		statusLabel.Importance = widget.DangerImportance
		if !cfg.SkipApply {
			sm.validationErrors[cfg.Name] = true
		}
		sm.RemoveSettingChangedCallback(cfg.Name)
		if cfg.NeedsRefresh {
			sm.UnsetRefreshFlag(cfg.Name)
		}
		sm.GetCheckAndEnableApplyFunc()()
		statusLabel.Refresh()
		if cfg.OnChanged != nil {
			cfg.OnChanged(s)
		}
		return
	}

	delete(sm.validationErrors, cfg.Name)
	// Validation passed (or none), clear status and importance while waiting/running post-check
	statusLabel.SetText("")
	statusLabel.Importance = widget.LowImportance
	statusLabel.Refresh()

	runPostCheck := func(val string) {
		sm.runTextEntryPostCheck(val, cfg, entry, statusLabel)
	}

	if cfg.ValidationDebounce > 0 {
		*debounceTimer = time.AfterFunc(cfg.ValidationDebounce, func() {
			runPostCheck(s)
		})
	} else {
		runPostCheck(s)
	}

	if cfg.OnChanged != nil {
		cfg.OnChanged(s)
	}
}

func (sm *SettingsManager) runTextEntryPostCheck(val string, cfg *textEntrySettingConfig, entry *widget.Entry, statusLabel *widget.Label) {
	var postErr error
	if cfg.PostValidateCheck != nil {
		postErr = cfg.PostValidateCheck(val)
	}

	fyne.Do(func() {
		// Ensure the value hasn't changed since we started this check
		if entry.Text != val {
			return
		}

		if postErr != nil {
			statusLabel.SetText(postErr.Error())
			statusLabel.Importance = widget.DangerImportance
			if !cfg.SkipApply {
				sm.validationErrors[cfg.Name] = true
			}
			sm.RemoveSettingChangedCallback(cfg.Name)
			if cfg.NeedsRefresh {
				sm.UnsetRefreshFlag(cfg.Name)
			}
		} else {
			delete(sm.validationErrors, cfg.Name)
			if cfg.DisplayStatus && val != "" {
				statusLabel.SetText(fmt.Sprintf("%s OK", cfg.Name))
				statusLabel.Importance = widget.SuccessImportance
			} else {
				statusLabel.SetText("")
				statusLabel.Importance = widget.LowImportance
			}

			baseline, _ := sm.registry[cfg.Name].(string)
			if val != baseline && !cfg.SkipApply {
				sm.SetSettingChangedCallback(cfg.Name, func() {
					enteredTxt := entry.Text
					if enteredTxt != sm.registry[cfg.Name].(string) {
						cfg.ApplyFunc(enteredTxt)
					}
				})
				if cfg.NeedsRefresh {
					sm.SetRefreshFlag(cfg.Name)
				}
			} else {
				sm.RemoveSettingChangedCallback(cfg.Name)
				if cfg.NeedsRefresh {
					sm.UnsetRefreshFlag(cfg.Name)
				}
			}
		}
		statusLabel.Refresh()
		sm.GetCheckAndEnableApplyFunc()()
	})
}

// renderButtonWithConfirmationSetting creates a reusable button setting with confirmation dialog.
func (sm *SettingsManager) renderButtonWithConfirmationSetting(cfg *buttonWithConfirmationConfig, header *fyne.Container) {
	var button *widget.Button
	icon := sm.getIconResource(cfg.IconName)

	button = widget.NewButtonWithIcon(cfg.ButtonText, icon, func() {
		if cfg.ConfirmTitle != "" && cfg.ConfirmMessage != "" {
			d := dialog.NewConfirm(cfg.ConfirmTitle, cfg.ConfirmMessage, func(b bool) {
				if b {
					cfg.OnPressed()
				}
			}, sm.prefsWindow)
			d.Show()
		} else {
			cfg.OnPressed()
		}
	})
	button.Importance = cfg.Importance

	label := cfg.Label
	labelIsEmpty := true
	if label != nil {
		if l, ok := label.(*widget.Label); ok {
			if l.Text != "" {
				labelIsEmpty = false
			}
		} else {
			labelIsEmpty = false
		}
	}

	if !labelIsEmpty {
		header.Add(NewSplitRow(cfg.Label, button, SplitProportion.OneThird))
	} else {
		header.Add(button)
	}

	if cfg.HelpContent != nil {
		header.Add(cfg.HelpContent)
	}

	// Track if it has an EnabledIf or VisibleIf condition
	if cfg.EnabledIf != nil || cfg.VisibleIf != nil {
		sm.managedWidgets = append(sm.managedWidgets, managedWidget{
			widget:    button,
			enabledIf: cfg.EnabledIf,
			visibleIf: cfg.VisibleIf,
		})
	}
}

// renderButtonSetting creates a standard button setting widget.
func (sm *SettingsManager) renderButtonSetting(cfg *buttonConfig, header *fyne.Container) {
	icon := sm.getIconResource(cfg.IconName)
	button := widget.NewButtonWithIcon(cfg.ButtonText, icon, cfg.OnPressed)
	button.Importance = cfg.Importance

	label := cfg.Label
	labelIsEmpty := true
	if label != nil {
		if l, ok := label.(*widget.Label); ok {
			if l.Text != "" {
				labelIsEmpty = false
			}
		} else {
			labelIsEmpty = false
		}
	}

	// Keep a reference to the label row so we can manage its visibility
	var labelRow fyne.CanvasObject

	if !labelIsEmpty {
		labelRow = NewSplitRow(cfg.Label, button, SplitProportion.OneThird)
		header.Add(labelRow)
	} else {
		header.Add(button)
	}

	if cfg.HelpContent != nil {
		header.Add(cfg.HelpContent)
	}

	// Track if it has an EnabledIf or VisibleIf condition.
	// When VisibleIf is set, also register the label row and help text
	// so they are hidden/shown together with the button.
	if cfg.EnabledIf != nil || cfg.VisibleIf != nil {
		sm.managedWidgets = append(sm.managedWidgets, managedWidget{
			widget:    button,
			enabledIf: cfg.EnabledIf,
			visibleIf: cfg.VisibleIf,
		})
		if cfg.VisibleIf != nil {
			if labelRow != nil {
				sm.managedWidgets = append(sm.managedWidgets, managedWidget{
					widget:    labelRow,
					visibleIf: cfg.VisibleIf,
				})
			}
			if cfg.HelpContent != nil {
				sm.managedWidgets = append(sm.managedWidgets, managedWidget{
					widget:    cfg.HelpContent,
					visibleIf: cfg.VisibleIf,
				})
			}
		}
	}

	if cfg.Name != "" {
		sm.allWidgets[cfg.Name] = button
	}
}

// SetSettingChangedCallback sets a callback function to be called when a setting changes.
func (sm *SettingsManager) SetSettingChangedCallback(settingName string, callback func()) {
	sm.chgPrefsCallbacks[settingName] = callback
}

// RemoveSettingChangedCallback removes a callback function associated with a specific setting.
func (sm *SettingsManager) RemoveSettingChangedCallback(settingName string) {
	delete(sm.chgPrefsCallbacks, settingName)
}

// SetRefreshFlag sets a flag to indicate that a specific setting needs a refresh.
func (sm *SettingsManager) SetRefreshFlag(settingName string) {
	sm.refreshFlags[settingName] = true
}

// UnsetRefreshFlag removes the refresh flag for a specific setting.
func (sm *SettingsManager) UnsetRefreshFlag(settingName string) {
	delete(sm.refreshFlags, settingName)
}

// RegisterOnSettingsSaved registers a function to be called after settings are applied.
func (sm *SettingsManager) RegisterOnSettingsSaved(callback func()) {
	sm.onSettingsSaved = append(sm.onSettingsSaved, callback)
}

// RegisterRefreshFunc registers a function to be called when the settings need to be refreshed.
// This should be done by each plugin that needs to perform some action after settings changes.
// Like refreshing all wallpaper images for example.
func (sm *SettingsManager) RegisterRefreshFunc(refreshFunc func()) {
	sm.refreshFuncs = append(sm.refreshFuncs, refreshFunc)
}

// GetSettingsWindow returns the window associated with the SettingsManager.
func (sm *SettingsManager) GetSettingsWindow() fyne.Window {
	return sm.prefsWindow
}

// GetCheckAndEnableApplyFunc returns the check and enable apply function for the SettingsManager.
func (sm *SettingsManager) GetCheckAndEnableApplyFunc() func() {
	return sm.checkAndEnableApply
}

// Refresh performs a FULL refresh cycle: UI state evaluation, registered callbacks, and widget repaints.
//
// Steps:
//  1. Evaluates all EnabledIf/VisibleIf predicates on managed widgets.
//  2. Runs ALL registered refresh functions (via RegisterRefreshFunc). These may include
//     wallpaper rotation triggers, collection sync operations, accordion title recalculations,
//     and other engine-level side effects.
//  3. Calls .Refresh() on every widget in the allWidgets registry.
//
// Use Refresh() when a state change has been COMMITTED (e.g., after Apply, after sync completes,
// after a username verification resets state). Do NOT use it for pending/uncommitted user interactions
// like checkbox toggles — use RefreshUI() instead to avoid triggering wallpaper changes.
func (sm *SettingsManager) fullRefresh() {
	// 1. Evaluate all UI dependencies (EnabledIf/VisibleIf)
	sm.refreshWidgetStates()

	// 2. Run registered refresh callbacks (may have engine-level side effects)
	for _, rf := range sm.refreshFuncs {
		rf()
	}

	// 3. Repaint all managed widgets
	for _, w := range sm.allWidgets {
		w.Refresh()
	}
}

// RefreshUI performs a UI-ONLY refresh: state evaluation and widget repaints,
// WITHOUT running registered refresh callbacks.
//
// Steps:
//  1. Evaluates all EnabledIf/VisibleIf predicates on managed widgets.
//  2. Calls .Refresh() on every widget in the allWidgets registry.
//
// This is safe to call from interactive handlers (checkbox toggles, text edits)
// because it will NOT trigger engine-level side effects like wallpaper rotation or
// collection syncs. It only updates the visual state of the UI (e.g., enabling/disabling
// dependent fields, updating accordion titles).
//
// Thread-safety: RefreshUI may be called from any goroutine (e.g., a provider's background
// sync goroutine). The work is always marshalled onto the Fyne main thread via fyne.Do,
// because the query list rebuilds its rows (mutating container objects) during Refresh.
func (sm *SettingsManager) RefreshUI() {
	fyne.Do(func() {
		// 1. Evaluate all UI dependencies (EnabledIf/VisibleIf)
		sm.refreshWidgetStates()

		// 2. Refresh pure-UI dynamic labels (such as accordion "(N active)" badges)
		for _, fn := range sm.uiRefreshFuncs {
			fn()
		}

		// 3. Repaint all managed widgets (no registered engine callbacks)
		for _, w := range sm.allWidgets {
			w.Refresh()
		}
	})
}

// renderAsyncButton creates a button that handles background tasks and UI thread transitions.
func (sm *SettingsManager) renderAsyncButton(cfg *asyncButtonConfig, header *fyne.Container) *widget.Button {
	icon := sm.getIconResource(cfg.IconName)
	btn := widget.NewButtonWithIcon(cfg.ButtonText, icon, nil)
	btn.Importance = cfg.Importance

	// Define the handler to capture 'btn' properly
	btn.OnTapped = func() {
		originalText := btn.Text
		btn.Disable()
		sm.applyButton.Disable()
		btn.SetText(cfg.LoadingText)
		btn.Refresh()

		go func() {
			err := cfg.OnPressed()
			fyne.Do(func() {
				btn.Enable()
				btn.SetText(originalText)
				sm.applyButton.Enable()

				// NEW: Automatic framework-managed status update
				if cfg.TargetStatusKey != "" {
					if err != nil {
						sm.SetSettingStatus(cfg.TargetStatusKey, err.Error(), schema.ImportanceDanger)
					} else {
						sm.SetSettingStatus(cfg.TargetStatusKey, i18n.T("Success"), schema.ImportanceSuccess)
					}
				}

				cfg.OnCompleted(err)
				if cfg.NeedsRefresh {
					sm.fullRefresh()
				} else {
					sm.refreshWidgetStates()
				}
				sm.checkAndEnableApply()
			})
		}()
	}

	header.Add(btn)
	sm.allWidgets[cfg.Name] = btn

	// Track if it has an EnabledIf or VisibleIf condition
	if cfg.EnabledIf != nil || cfg.VisibleIf != nil {
		sm.managedWidgets = append(sm.managedWidgets, managedWidget{
			widget:    btn,
			enabledIf: cfg.EnabledIf,
			visibleIf: cfg.VisibleIf,
		})
	}

	return btn
}

// CommitSetting atomically reads the current UI value, applies it to the native setter, and updates the baseline.
func (sm *SettingsManager) CommitSetting(name string) {
	val := sm.GetValue(name)
	if val == nil {
		return
	}

	if apply, ok := sm.applyFuncs[name]; ok {
		apply(val)
	}

	sm.SeedBaseline(name, val)
	sm.RemoveSettingChangedCallback(name)

	// Since Commit is usually triggered by a successful verification/on-press,
	// we always refresh to catch the visibility state change.
	sm.fullRefresh()
	sm.checkAndEnableApply()
}

// ResetSettings atomically clears multiple settings, updates native getters, and resyncs baselines.
func (sm *SettingsManager) ResetSettings(resets ...setting.SettingReset) {
	for _, r := range resets {
		// 1. Update native Fyne preference
		if apply, ok := sm.applyFuncs[r.Name]; ok {
			apply(r.Value)
		}
		// 2. Update Baseline
		sm.SeedBaseline(r.Name, r.Value)
		// 3. Update UI
		sm.SetValue(r.Name, r.Value)
		// 4. Remove pending
		delete(sm.validationErrors, r.Name)
		sm.RemoveSettingChangedCallback(r.Name)
	}

	sm.fullRefresh()
	sm.checkAndEnableApply()
}

// SetSettingStatus programmatically updates a setting's status label (thread-safe).
func (sm *SettingsManager) SetSettingStatus(name string, message string, importance schema.Importance) {
	fyneImportance := widget.LowImportance
	switch importance {
	case schema.ImportanceHigh:
		fyneImportance = widget.HighImportance
	case schema.ImportanceMedium:
		fyneImportance = widget.MediumImportance
	case schema.ImportanceLow:
		fyneImportance = widget.LowImportance
	case schema.ImportanceSuccess:
		fyneImportance = widget.SuccessImportance
	case schema.ImportanceDanger:
		fyneImportance = widget.DangerImportance
	}

	fyne.Do(func() {
		label, ok := sm.statusLabels[name]
		if !ok || label == nil {
			return
		}
		label.SetText(message)
		label.Importance = fyneImportance
		label.Refresh()
	})
}

// RenderSchema takes a pure Go UI definition and renders it to a Fyne container.
func (sm *SettingsManager) RenderSchema(p schema.PanelSchema) fyne.CanvasObject {
	var topItems []fyne.CanvasObject

	createLabel := func(text string) fyne.CanvasObject {
		if text == "" || sm.isRenderingCompact {
			return nil
		}
		return sm.CreateSettingTitleLabel(text)
	}
	createHelp := func(text string) fyne.CanvasObject {
		if text == "" {
			return nil
		}
		return sm.CreateSettingDescriptionLabel(text)
	}

	for _, section := range p.Sections {
		sm.isRenderingCompact = section.Compact
		sectionContainer := container.NewVBox()
		sectionRowGroup := newTabularRowGroup(nil, func() {
			sectionContainer.Refresh()
		})
		sectionHasItems := false

		if section.Title != "" {
			sectionContainer.Add(sm.CreateSectionTitleLabel(section.Title))
			sectionHasItems = true
		}
		if section.Description != "" {
			sectionContainer.Add(sm.CreateSettingDescriptionLabel(section.Description))
			sectionHasItems = true
		}

		for _, item := range section.Items {
			switch v := item.(type) {
			case *schema.OAuthPickerItem:
				val := *v
				if lbl := createLabel(val.Label); lbl != nil {
					sectionContainer.Add(lbl)
				}
				if hlp := createHelp(val.Help); hlp != nil {
					sectionContainer.Add(hlp)
				}
				sectionContainer.Add(sm.renderOAuthPickerInline(val))
				sectionHasItems = true

			case schema.OAuthPickerItem:
				if lbl := createLabel(v.Label); lbl != nil {
					sectionContainer.Add(lbl)
				}
				if hlp := createHelp(v.Help); hlp != nil {
					sectionContainer.Add(hlp)
				}
				sectionContainer.Add(sm.renderOAuthPickerInline(v))
				sectionHasItems = true

			case schema.BoolItem:
				if v.Help == "" {
					check := widget.NewCheck(v.Label, nil)
					check.SetChecked(v.InitialValue)
					sm.registry[v.Name] = v.InitialValue
					if v.ApplyFunc != nil {
						sm.applyFuncs[v.Name] = func(val interface{}) {
							v.ApplyFunc(val.(bool))
						}
					}
					check.OnChanged = func(b bool) {
						if b != sm.registry[v.Name].(bool) {
							applyFunc := v.ApplyFunc
							needsRefresh := v.NeedsRefresh
							settingName := v.Name
							sm.chgPrefsCallbacks[settingName] = func() {
								if applyFunc != nil {
									applyFunc(b)
								}
								if needsRefresh {
									sm.refreshFlags[settingName] = true
								}
							}
						} else {
							delete(sm.chgPrefsCallbacks, v.Name)
						}
						if v.OnChanged != nil {
							v.OnChanged(b)
						}
						sm.checkAndEnableApply()
					}
					sm.valueGetters[v.Name] = func() interface{} {
						return check.Checked
					}
					if v.EnabledIf != nil || v.VisibleIf != nil {
						sm.managedWidgets = append(sm.managedWidgets, managedWidget{
							widget:    check,
							enabledIf: v.EnabledIf,
							visibleIf: v.VisibleIf,
						})
					}
					sm.allWidgets[v.Name] = check

					if v.ActionText != "" && v.ActionFunc != nil {
						link := widget.NewHyperlink(v.ActionText, nil)
						link.OnTapped = v.ActionFunc
						hbox := container.NewHBox(check, layout.NewSpacer(), link)
						sectionContainer.Add(hbox)
					} else {
						sectionContainer.Add(check)
					}
				} else {
					sm.renderBoolSetting(&boolConfig{
						Name:         v.Name,
						InitialValue: v.InitialValue,
						LabelText:    v.Label,
						Label:        createLabel(v.Label),
						HelpContent:  createHelp(v.Help),
						OnChanged:    v.OnChanged,
						ApplyFunc:    v.ApplyFunc,
						NeedsRefresh: v.NeedsRefresh,
						EnabledIf:    v.EnabledIf,
						VisibleIf:    v.VisibleIf,
					}, sectionContainer)
				}
				sectionHasItems = true

			case schema.TextItem:
				var fyneValidator fyne.StringValidator
				if v.Validator != nil {
					fyneValidator = v.Validator
				}

				sm.renderTextEntrySetting(&textEntrySettingConfig{
					Name:               v.Name,
					InitialValue:       v.InitialValue,
					PlaceHolder:        v.PlaceHolder,
					Label:              createLabel(v.Label),
					HelpContent:        createHelp(v.Help),
					Validator:          fyneValidator,
					OnChanged:          v.OnChanged,
					PostValidateCheck:  v.PostValidateCheck,
					ApplyFunc:          v.ApplyFunc,
					NeedsRefresh:       v.NeedsRefresh,
					SkipApply:          v.SkipApply,
					DisplayStatus:      v.DisplayStatus,
					IsPassword:         v.IsPassword,
					IsNumeric:          v.IsNumeric,
					EnabledIf:          v.EnabledIf,
					VisibleIf:          v.VisibleIf,
					ValidationDebounce: v.ValidationDebounce,
				}, sectionContainer)
				sectionHasItems = true

			case schema.SelectItem:
				sm.renderSelectSetting(&selectConfig{
					Name:         v.Name,
					Options:      v.Options,
					InitialValue: v.InitialValue,
					Label:        createLabel(v.Label),
					HelpContent:  createHelp(v.Help),
					OnChanged:    v.OnChanged,
					ApplyFunc:    v.ApplyFunc,
					NeedsRefresh: v.NeedsRefresh,
					EnabledIf:    v.EnabledIf,
					VisibleIf:    v.VisibleIf,
				}, sectionContainer)
				sectionHasItems = true

			case schema.SliderItem:
				sm.renderSliderSetting(&v, sectionContainer)
				sectionHasItems = true

			case schema.AsyncButtonItem:
				importance := widget.LowImportance
				switch v.Style {
				case schema.ButtonStylePrimary:
					importance = widget.HighImportance
				case schema.ButtonStyleDanger:
					importance = widget.DangerImportance
				case schema.ButtonStyleSuccess:
					importance = widget.SuccessImportance
				}

				sm.renderAsyncButton(&asyncButtonConfig{
					Name:            v.Name,
					ButtonText:      v.ButtonText,
					LoadingText:     v.LoadingText,
					Importance:      importance,
					OnPressed:       v.OnPressed,
					OnCompleted:     v.OnCompleted,
					TargetStatusKey: v.TargetStatusKey,
					NeedsRefresh:    v.NeedsRefresh,
					IconName:        v.IconName,
					EnabledIf:       v.EnabledIf,
					VisibleIf:       v.VisibleIf,
				}, sectionContainer)
				sectionHasItems = true

			case schema.ConfirmButtonItem:
				fyneImportance := widget.LowImportance
				switch v.Importance {
				case schema.ImportanceHigh:
					fyneImportance = widget.HighImportance
				case schema.ImportanceMedium:
					fyneImportance = widget.MediumImportance
				case schema.ImportanceLow:
					fyneImportance = widget.LowImportance
				case schema.ImportanceSuccess:
					fyneImportance = widget.SuccessImportance
				case schema.ImportanceDanger:
					fyneImportance = widget.DangerImportance
				}

				sm.renderButtonWithConfirmationSetting(&buttonWithConfirmationConfig{
					Name:           v.Name,
					ButtonText:     v.ButtonText,
					ConfirmTitle:   v.ConfirmTitle,
					ConfirmMessage: v.ConfirmMessage,
					Importance:     fyneImportance,
					OnPressed:      v.OnPressed,
					IconName:       v.IconName,
					EnabledIf:      v.EnabledIf,
					VisibleIf:      v.VisibleIf,
					Label:          createLabel(v.Label),
					HelpContent:    createHelp(v.Help),
				}, sectionContainer)
				sectionHasItems = true

			case schema.ButtonItem:
				fyneImportance := widget.MediumImportance
				switch v.Importance {
				case schema.ImportanceHigh:
					fyneImportance = widget.HighImportance
				case schema.ImportanceMedium:
					fyneImportance = widget.MediumImportance
				case schema.ImportanceLow:
					fyneImportance = widget.LowImportance
				case schema.ImportanceSuccess:
					fyneImportance = widget.SuccessImportance
				case schema.ImportanceDanger:
					fyneImportance = widget.DangerImportance
				}

				sm.renderButtonSetting(&buttonConfig{
					Name:        v.Name,
					ButtonText:  v.ButtonText,
					Importance:  fyneImportance,
					OnPressed:   v.OnPressed,
					IconName:    v.IconName,
					EnabledIf:   v.EnabledIf,
					VisibleIf:   v.VisibleIf,
					Label:       createLabel(v.Label),
					HelpContent: createHelp(v.Help),
				}, sectionContainer)
				sectionHasItems = true

			case schema.HyperlinkItem:
				u, err := url.Parse(v.URL)
				var hl fyne.CanvasObject
				if err == nil {
					hl = widget.NewHyperlink(v.Text, u)
				} else {
					hl = widget.NewLabel(v.Text + " (" + v.URL + ")")
				}
				if v.ID != "" {
					sm.allWidgets[v.ID] = hl
				}
				sectionContainer.Add(hl)
				sectionHasItems = true

			case schema.LabelItem:
				var labelObj fyne.CanvasObject
				if v.IsTitle {
					labelObj = sm.CreateSectionTitleLabel(v.Text)
				} else {
					var content fyne.CanvasObject
					if v.Importance == schema.ImportanceLow {
						rich := widget.NewRichTextWithText(v.Text)
						rich.Segments[0].(*widget.TextSegment).Style.ColorName = theme.ColorNamePlaceHolder
						rich.Wrapping = fyne.TextWrapWord
						content = rich
					} else {
						lbl := widget.NewLabel(v.Text)
						lbl.Wrapping = fyne.TextWrapWord
						content = lbl
					}
					padding := theme.Padding()
					spacer := canvas.NewRectangle(nil)
					spacer.SetMinSize(fyne.NewSize(padding, 0))
					labelObj = container.NewBorder(nil, nil, spacer, nil, content)
				}
				if v.ID != "" {
					sm.allWidgets[v.ID] = labelObj
				}
				sectionContainer.Add(labelObj)
				sectionHasItems = true

			case schema.QueryListItem:
				list := sm.renderQueryList(v)
				sm.RegisterRefreshFunc(func() { list.Refresh() })
				sectionContainer.Add(list)
				sectionHasItems = true
				// Always register in allWidgets so RefreshUI() can repaint the list
				// (e.g., after an async sync operation completes in a provider goroutine).
				widgetID := v.ID
				if widgetID == "" {
					widgetID = fmt.Sprintf("__querylist_%d", len(sm.allWidgets))
				}
				sm.allWidgets[widgetID] = list

			case schema.FolderPickerItem:
				btn := widget.NewButtonWithIcon(v.ButtonText, theme.FolderOpenIcon(), func() {
					showOSFolderPicker(sm.GetSettingsWindow(), func(path string, err error) {
						if err != nil || path == "" {
							return
						}
						queryID, err := v.OnFolderSelected(path)
						if err != nil || queryID == "" {
							return
						}
						fyne.Do(func() {
							// Seed baseline as inactive so the pending change shows as checked.
							sm.SeedBaseline(queryID, false)
							// Register a pending callback to enable the query when Apply is clicked.
							enableQuery := v.EnableQuery
							sm.SetSettingChangedCallback(queryID, func() {
								if enableQuery != nil {
									_ = enableQuery(queryID)
								}
								sm.SeedBaseline(queryID, true)
							})
							sm.SetRefreshFlag(queryID)
							sm.fullRefresh()
							sm.checkAndEnableApply()
						})
					})
				})
				sectionContainer.Add(btn)
				if v.EnabledIf != nil || v.VisibleIf != nil {
					sm.managedWidgets = append(sm.managedWidgets, managedWidget{
						widget:    btn,
						enabledIf: v.EnabledIf,
						visibleIf: v.VisibleIf,
					})
				}
				sm.allWidgets[v.Name] = btn
				sectionHasItems = true

			case schema.AppPickerItem:
				sm.renderAppPickerSetting(v, sectionContainer, createLabel, createHelp)
				sectionHasItems = true

			case schema.DisplayTargetItem:
				sectionContainer.Add(sm.renderDisplayTargetSetting(v))
				sectionHasItems = true

			case *schema.HorizontalRowItem:
				val := *v
				row := sm.renderHorizontalRowWithGroup(val, sectionRowGroup)
				if val.ID != "" {
					sm.allWidgets[val.ID] = row
				}
				sectionContainer.Add(row)
				sectionHasItems = true

			case schema.HorizontalRowItem:
				row := sm.renderHorizontalRowWithGroup(v, sectionRowGroup)
				if v.ID != "" {
					sm.allWidgets[v.ID] = row
				}
				sectionContainer.Add(row)
				sectionHasItems = true

			case schema.SecretItem:
				sectionContainer.Add(sm.renderSecretItem(v))
				sectionHasItems = true
			}
		}

		if sectionHasItems {
			topItems = append(topItems, sectionContainer)
		}
	}

	topContainer := container.NewVBox(topItems...)

	// Wrap panels in VScroll so the entire section (including provider settings + query rows)
	// scrolls smoothly as a single cohesive view without crushing query lists on small screens.
	return container.NewVScroll(topContainer)
}

func stringSlicesEqual(a, b []string) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if !strings.EqualFold(a[i], b[i]) {
			return false
		}
	}
	return true
}

// renderAppPickerSetting renders a declarative executable/application picker and per-item list
// fully integrated with SettingsManager's baseline registry and Apply Changes workflow.
func (sm *SettingsManager) renderAppPickerSetting(
	v schema.AppPickerItem,
	sectionContainer *fyne.Container,
	createLabel func(string) fyne.CanvasObject,
	createHelp func(string) fyne.CanvasObject,
) {
	items := append([]string{}, v.InitialValue...)
	sm.registry[v.Name] = append([]string{}, items...)
	sm.valueGetters[v.Name] = func() interface{} {
		return append([]string{}, items...)
	}
	if v.ApplyFunc != nil {
		sm.applyFuncs[v.Name] = func(val interface{}) {
			if s, ok := val.([]string); ok {
				v.ApplyFunc(s)
			}
		}
	}

	syncDirtyState := func() {
		baseline, _ := sm.registry[v.Name].([]string)
		if !stringSlicesEqual(items, baseline) {
			sm.SetSettingChangedCallback(v.Name, func() {
				if v.ApplyFunc != nil {
					cp := append([]string{}, items...)
					v.ApplyFunc(cp)
				}
			})
		} else {
			sm.RemoveSettingChangedCallback(v.Name)
		}
		if sm.checkAndEnableApply != nil {
			sm.checkAndEnableApply()
		}
	}

	listContainer := container.NewVBox()
	var rebuildList func()
	rebuildList = func() {
		listContainer.RemoveAll()
		for _, appName := range items {
			currentApp := appName
			lbl := widget.NewLabel(currentApp)
			delBtn := widget.NewButton(i18n.T("Delete"), func() {
				kept := make([]string, 0, len(items))
				for _, existing := range items {
					if !strings.EqualFold(existing, currentApp) {
						kept = append(kept, existing)
					}
				}
				items = kept
				rebuildList()
				syncDirtyState()
			})
			row := container.NewHBox(lbl, layout.NewSpacer(), delBtn)
			listContainer.Add(row)
		}
		listContainer.Refresh()
	}
	rebuildList()

	btn := widget.NewButtonWithIcon(v.ButtonText, theme.FolderOpenIcon(), func() {
		showOSAppPicker(sm.GetSettingsWindow(), func(appName string, err error) {
			if err != nil || appName == "" {
				return
			}
			appName = strings.TrimSpace(appName)
			if appName == "" {
				return
			}
			fyne.Do(func() {
				for _, existing := range items {
					if strings.EqualFold(existing, appName) {
						return
					}
				}
				items = append(items, appName)
				rebuildList()
				syncDirtyState()
			})
		})
	})

	var labelRow fyne.CanvasObject
	if v.Label != "" {
		labelRow = NewSplitRow(createLabel(v.Label), btn, SplitProportion.OneThird)
		sectionContainer.Add(labelRow)
	} else {
		sectionContainer.Add(btn)
	}
	var helpObj fyne.CanvasObject
	if v.Help != "" {
		helpObj = createHelp(v.Help)
		sectionContainer.Add(helpObj)
	}
	listRow := NewSplitRow(widget.NewLabel(""), listContainer, SplitProportion.OneThird)
	sectionContainer.Add(listRow)

	if v.EnabledIf != nil || v.VisibleIf != nil {
		sm.managedWidgets = append(sm.managedWidgets, managedWidget{
			widget:    btn,
			enabledIf: v.EnabledIf,
			visibleIf: v.VisibleIf,
		})
		if v.VisibleIf != nil {
			if labelRow != nil {
				sm.managedWidgets = append(sm.managedWidgets, managedWidget{
					widget:    labelRow,
					visibleIf: v.VisibleIf,
				})
			}
			if helpObj != nil {
				sm.managedWidgets = append(sm.managedWidgets, managedWidget{
					widget:    helpObj,
					visibleIf: v.VisibleIf,
				})
			}
			sm.managedWidgets = append(sm.managedWidgets, managedWidget{
				widget:    listRow,
				visibleIf: v.VisibleIf,
			})
		}
	}

	sm.allWidgets[v.Name] = btn
}

// renderSecretItem renders a high-density API key/credential item.
func (sm *SettingsManager) renderSecretItem(v schema.SecretItem) fyne.CanvasObject {
	if sm.GetBaseline(v.Name) == nil {
		sm.SeedBaseline(v.Name, v.InitialValue)
	}

	// Register a value getter immediately so cross-item dependencies
	// (e.g. Wallhaven username verification needing the API key) can
	// read the current value via sm.GetValue(). The getter returns the
	// live registry value which is kept in sync by CommitSetting/SeedBaseline.
	sm.valueGetters[v.Name] = func() interface{} {
		return sm.registry[v.Name]
	}

	if v.ApplyFunc != nil {
		sm.applyFuncs[v.Name] = func(val interface{}) {
			v.ApplyFunc(val.(string))
		}
	}

	// --- Empty State: Label + Entry + Save Button ---
	entry := widget.NewEntry()
	entry.Password = true
	entry.SetPlaceHolder(v.Placeholder)

	saveBtn := widget.NewButtonWithIcon(i18n.T("Verify & Save"), theme.ConfirmIcon(), nil)
	saveBtn.Importance = widget.HighImportance
	saveBtn.OnTapped = func() {
		saveBtn.Disable()
		err := v.OnVerify(entry.Text)
		if err != nil {
			dialog.ShowError(err, sm.GetSettingsWindow())
			saveBtn.Enable()
		} else {
			// Temporarily override the value getter so CommitSetting picks up the
			// fresh entry text. After commit, restore the registry-based getter
			// so cross-item reads (e.g. Wallhaven username needing API key) work.
			sm.valueGetters[v.Name] = func() interface{} {
				return entry.Text
			}
			sm.CommitSetting(v.Name) // Writes entry.Text → applyFunc → registry
			sm.valueGetters[v.Name] = func() interface{} {
				return sm.registry[v.Name]
			}
		}
	}

	// Build empty state: SplitRow with label + entry on top, save button full-width below
	var emptyRows []fyne.CanvasObject
	if v.Label != "" {
		label := sm.CreateSettingTitleLabel(v.Label)
		emptyRows = append(emptyRows, NewSplitRow(label, entry, SplitProportion.OneThird))
	} else {
		emptyRows = append(emptyRows, entry)
	}
	emptyRows = append(emptyRows, saveBtn)
	emptyState := container.NewVBox(emptyRows...)

	// --- Saved State: Masked display + full-width Clear button ---
	display := widget.NewEntry()
	display.SetText("********************************")
	display.Disable()

	clearBtn := widget.NewButtonWithIcon(i18n.T("Clear API Key"), theme.DeleteIcon(), func() {
		v.OnClear() // OnClear implementations call ResetSettings which already calls Refresh()
	})
	clearBtn.Importance = widget.DangerImportance

	var savedRows []fyne.CanvasObject
	if v.Label != "" {
		label := sm.CreateSettingTitleLabel(v.Label)
		savedRows = append(savedRows, NewSplitRow(label, display, SplitProportion.OneThird))
	} else {
		savedRows = append(savedRows, display)
	}
	savedRows = append(savedRows, clearBtn)
	savedState := container.NewVBox(savedRows...)

	// Stack them so we can toggle visibility easily
	stack := container.NewStack(emptyState, savedState)

	refresh := func() {
		baseline, _ := sm.registry[v.Name].(string)
		if baseline == "" {
			emptyState.Show()
			savedState.Hide()
			entry.SetText("") // Clear sensitive input when returning to empty state
			saveBtn.Enable()
		} else {
			emptyState.Hide()
			savedState.Show()
		}
		stack.Refresh()
	}

	sm.RegisterRefreshFunc(refresh)
	refresh() // Initial state trigger

	sm.allWidgets[v.Name] = stack
	return stack
}

// renderOAuthPickerInline renders the full OAuth authorize/disconnect + picker UI for a provider.
func (sm *SettingsManager) renderOAuthPickerInline(v schema.OAuthPickerItem) fyne.CanvasObject {
	statusLabel := widget.NewLabel(i18n.T("Status: Checking..."))
	var connectBtn *widget.Button
	authCancelBtn := widget.NewButton(i18n.T("Cancel"), nil)
	authCancelBtn.Importance = widget.LowImportance
	authCancelBtn.Hide()
	var authCancelFunc context.CancelFunc
	var safeFullRefresh func()

	authCancelBtn.OnTapped = func() {
		cancel := authCancelFunc
		authCancelFunc = nil
		authCancelBtn.Hide()
		connectBtn.Show()
		connectBtn.Enable()
		if safeFullRefresh != nil {
			safeFullRefresh()
		}
		if cancel != nil {
			cancel()
		}
	}

	updateUI := func() {
		isAuth, _ := v.CheckAuthStatus()
		if isAuth {
			statusLabel.SetText(i18n.T("Status: Authorized (Ready to Select)"))
			connectBtn.SetText(i18n.T("Disconnect Authorisation"))
			connectBtn.Importance = widget.DangerImportance
			connectBtn.OnTapped = func() {
				err := v.OnDisconnect()
				if err != nil {
					dialog.ShowError(err, sm.GetSettingsWindow())
				}
				if safeFullRefresh != nil {
					safeFullRefresh()
				}
			}
		} else {
			statusLabel.SetText(i18n.T("Status: Not Authorized"))
			connectBtn.SetText(i18n.T("Authorize Application"))
			connectBtn.Importance = widget.MediumImportance
			connectBtn.OnTapped = func() {
				connectBtn.Disable()
				connectBtn.Hide()
				authCancelBtn.Show()

				ctx, cancel := context.WithCancel(context.Background())
				authCancelFunc = cancel

				go func() {
					defer cancel()
					var err error
					if v.OnAuthorizeContext != nil {
						err = v.OnAuthorizeContext(ctx)
					} else if v.OnAuthorize != nil {
						err = v.OnAuthorize()
					}
					if ctx.Err() == context.Canceled {
						return
					}

					fyne.Do(func() {
						authCancelFunc = nil
						authCancelBtn.Hide()
						connectBtn.Show()
						connectBtn.Enable()

						if err != nil {
							dialog.ShowError(err, sm.GetSettingsWindow())
						} else {
							dialog.ShowInformation(i18n.T("Success"), i18n.T("Authorized!"), sm.GetSettingsWindow())
						}
						if safeFullRefresh != nil {
							safeFullRefresh()
						}
					})
				}()
			}
		}
		connectBtn.Refresh()
	}

	connectBtn = widget.NewButton("", nil)

	authContainer := container.NewVBox(
		statusLabel,
		container.NewStack(connectBtn, authCancelBtn),
		widget.NewSeparator(),
	)

	pickerContainer := container.NewVBox()

	progressBar := widget.NewProgressBarInfinite()
	progressBar.Hide()
	pickerStatus := widget.NewLabel("")

	addBtn := widget.NewButton(i18n.T("Select Photos via Web Picker"), nil)
	cancelBtn := widget.NewButton(i18n.T("Cancel"), nil)
	cancelBtn.Importance = widget.LowImportance
	cancelBtn.Hide()

	var cancelFunc context.CancelFunc

	updateAddBtn := func() {
		isAuth, _ := v.CheckAuthStatus()
		if isAuth {
			addBtn.Enable()
			pickerStatus.SetText("")
		} else {
			addBtn.Disable()
			pickerStatus.SetText(i18n.T("Please Authorize above first."))
		}
	}

	safeFullRefresh = func() {
		updateUI()
		updateAddBtn()
	}
	safeFullRefresh()

	cancelBtn.OnTapped = func() {
		cancel := cancelFunc
		cancelFunc = nil
		if cancel != nil {
			pickerStatus.SetText(i18n.T("Operation cancelled."))
		}
		cancelBtn.Hide()
		progressBar.Hide()
		addBtn.Show()
		addBtn.Enable()
		if cancel != nil {
			cancel()
		}
	}

	addBtn.OnTapped = func() {
		isAuth, _ := v.CheckAuthStatus()
		if !isAuth {
			dialog.ShowError(fmt.Errorf("please authorize first"), sm.GetSettingsWindow())
			return
		}

		addBtn.Disable()
		addBtn.Hide()
		cancelBtn.Show()
		progressBar.Show()

		updateStatus := func(msg string) {
			fyne.Do(func() {
				pickerStatus.SetText(msg)
			})
		}
		updateStatus(i18n.T("Creating Web Session..."))

		ctx, cancel := context.WithCancel(context.Background())
		cancelFunc = cancel

		go func() {
			defer cancel()
			count, guid, err := v.OnLaunchPicker(ctx, updateStatus)
			if ctx.Err() == context.Canceled {
				return
			}

			fyne.Do(func() {
				cancelBtn.Hide()
				addBtn.Show()
				addBtn.Enable()
				progressBar.Hide()
				pickerStatus.SetText("")
				cancelFunc = nil

				if err != nil {
					dialog.ShowError(err, sm.GetSettingsWindow())
					pickerStatus.SetText(i18n.T("Error: ") + err.Error())
					return
				}

				if count == 0 {
					dialog.ShowError(fmt.Errorf("no photos selected"), sm.GetSettingsWindow())
					return
				}

				urlStr := "googlephotos://" + guid
				defaultDesc := fmt.Sprintf(i18n.T("Collection %s (%d items)"), time.Now().Format("Jan 02 15:04"), count)

				urlEntry := widget.NewEntry()
				urlEntry.SetText(urlStr)
				urlEntry.Disable()
				descEntry := widget.NewEntry()
				descEntry.SetText(defaultDesc)

				activeCheck := widget.NewCheck(i18n.T("Active"), nil)
				activeCheck.SetChecked(true)

				form := container.NewVBox(
					widget.NewLabel(i18n.T("Internal ID:")),
					urlEntry,
					widget.NewLabel(i18n.T("Description:")),
					descEntry,
					activeCheck,
				)

				d := dialog.NewCustomConfirm(
					i18n.T("Save Collection"),
					i18n.T("Save"),
					i18n.T("Cancel"),
					form,
					func(save bool) {
						if save {
							if err := v.OnSaveCollection(guid, descEntry.Text, activeCheck.Checked); err != nil {
								dialog.ShowError(err, sm.GetSettingsWindow())
							} else {
								sm.SetRefreshFlag("queries")
								sm.GetCheckAndEnableApplyFunc()()
								sm.fullRefresh()
							}
						} else {
							if v.OnCancelCollection != nil {
								v.OnCancelCollection(guid)
							}
						}
					},
					sm.GetSettingsWindow(),
				)
				d.Resize(fyne.NewSize(500, 350))
				d.Show()
			})
		}()
	}

	pickerContainer.Add(container.NewStack(addBtn, cancelBtn))
	pickerContainer.Add(progressBar)
	pickerContainer.Add(pickerStatus)

	mainStack := container.NewVBox(authContainer, pickerContainer)
	sm.allWidgets[v.Name] = mainStack
	return mainStack
}

// renderHorizontalRowWithGroup groups multiple items horizontally, synchronizing
// trailing columns across sibling RowLayoutHBoxSpacer rows in the same section.
func (sm *SettingsManager) renderHorizontalRowWithGroup(v schema.HorizontalRowItem, group *tabularRowGroup) fyne.CanvasObject {
	if len(v.Items) == 0 {
		return nil
	}
	if v.Layout == schema.RowLayoutHBoxSpacer && len(v.Items) >= 2 && group == nil {
		group = newTabularRowGroup(nil, nil)
	}

	temps := make([]*fyne.Container, len(v.Items))
	for i, item := range v.Items {
		temp := container.NewVBox()
		switch item := item.(type) {
		case schema.TextItem:
			sm.renderTextEntrySetting(&textEntrySettingConfig{
				Name:               item.Name,
				InitialValue:       item.InitialValue,
				PlaceHolder:        item.PlaceHolder,
				IsPassword:         item.IsPassword,
				NeedsRefresh:       item.NeedsRefresh,
				DisplayStatus:      item.DisplayStatus,
				ValidationDebounce: item.ValidationDebounce,
				OnChanged:          item.OnChanged,
				PostValidateCheck:  item.PostValidateCheck,
				ApplyFunc:          item.ApplyFunc,
				Validator:          item.Validator,
				EnabledIf:          item.EnabledIf,
				VisibleIf:          item.VisibleIf,
			}, temp)
		case schema.ButtonItem:
			sm.renderButtonSetting(&buttonConfig{
				Name:       item.Name,
				ButtonText: item.ButtonText,
				Importance: sm.mapImportance(item.Importance),
				OnPressed:  item.OnPressed,
				IconName:   item.IconName,
				EnabledIf:  item.EnabledIf,
				VisibleIf:  item.VisibleIf,
			}, temp)
		case schema.ConfirmButtonItem:
			sm.renderButtonWithConfirmationSetting(&buttonWithConfirmationConfig{
				Name:           item.Name,
				ButtonText:     item.ButtonText,
				ConfirmTitle:   item.ConfirmTitle,
				ConfirmMessage: item.ConfirmMessage,
				Importance:     sm.mapImportance(item.Importance),
				OnPressed:      item.OnPressed,
				IconName:       item.IconName,
				EnabledIf:      item.EnabledIf,
				VisibleIf:      item.VisibleIf,
			}, temp)
		case schema.BoolItem:
			var hlp fyne.CanvasObject
			if item.Help != "" {
				hlp = sm.CreateSettingDescriptionLabel(item.Help)
			}
			sm.renderBoolSetting(&boolConfig{
				Name:         item.Name,
				InitialValue: item.InitialValue,
				LabelText:    item.Label,
				Label:        nil, // Inline label for row items to prevent NewSplitRow squishing
				HelpContent:  hlp,
				OnChanged:    item.OnChanged,
				ApplyFunc:    item.ApplyFunc,
				NeedsRefresh: item.NeedsRefresh,
				EnabledIf:    item.EnabledIf,
				VisibleIf:    item.VisibleIf,
			}, temp)
		case schema.LabelItem:
			if item.IsTitle {
				temp.Add(sm.CreateSettingTitleLabel(item.Text))
			} else {
				temp.Add(sm.CreateSettingDescriptionLabel(item.Text))
			}
		case schema.DisplayTargetItem:
			var onBadgeChanged func()
			if group != nil {
				if v.Layout == schema.RowLayoutHBoxSpacer && i > 0 {
					group.setColMinWidth(i-1, sm.displayBadgeMinWidth())
				}
				onBadgeChanged = group.refresh
			}
			temp.Add(sm.renderDisplayTargetSettingWithCallback(item, onBadgeChanged))
		}
		temps[i] = temp
	}

	var res fyne.CanvasObject
	if v.Layout == schema.RowLayoutHBoxSpacer && len(temps) >= 2 {
		trailing := make([]fyne.CanvasObject, 0, len(temps)-1)
		for _, t := range temps[1:] {
			trailing = append(trailing, t)
		}
		res = group.addRow(temps[0], trailing...)
	} else {
		row := container.NewAdaptiveGrid(len(v.Items))
		for _, t := range temps {
			row.Add(t)
		}
		res = row
	}

	if v.ShowSeparator {
		return container.NewVBox(res, widget.NewSeparator())
	}
	return res
}

func (sm *SettingsManager) mapImportance(i schema.Importance) widget.Importance {
	switch i {
	case schema.ImportanceHigh:
		return widget.HighImportance
	case schema.ImportanceMedium:
		return widget.MediumImportance
	case schema.ImportanceLow:
		return widget.LowImportance
	case schema.ImportanceSuccess:
		return widget.SuccessImportance
	case schema.ImportanceDanger:
		return widget.DangerImportance
	default:
		return widget.MediumImportance
	}
}

func (sm *SettingsManager) getIconResource(name string) fyne.Resource {
	switch strings.ToLower(name) {
	case "help", "question":
		return theme.HelpIcon()
	case "map", "mappin":
		return theme.InfoIcon()
	case "home", "browser":
		return theme.HomeIcon()
	case "heart", "favorite":
		return theme.ConfirmIcon()
	case "info":
		return theme.InfoIcon()
	case "add", "plus":
		return theme.ContentAddIcon()
	case "settings", "prefs":
		return theme.SettingsIcon()
	case "search":
		return theme.SearchIcon()
	default:
		return nil
	}
}

// ShowError displays a modal error dialog to the user.
func (sm *SettingsManager) ShowError(err error) {
	dialog.ShowError(err, sm.prefsWindow)
}

// ShowConfirm displays a modal confirmation dialog to the user.
func (sm *SettingsManager) ShowConfirm(title, message string, callback func(bool)) {
	d := dialog.NewConfirm(title, message, callback, sm.prefsWindow)
	d.Show()
}

// ShowAddQueryDialog opens the modal for adding image queries.
func (sm *SettingsManager) ShowAddQueryDialog(cfg schema.AddQueryConfig, initialURL, initialDesc string, onAdded func()) {
	if sm.queueDialogs {
		utilLog.Debugf("ShowAddQueryDialog: window not shown yet, queueing dialog for URL: %s", initialURL)
		sm.queuedDialogs = append(sm.queuedDialogs, func() {
			sm.ShowAddQueryDialog(cfg, initialURL, initialDesc, onAdded)
		})
		return
	}
	utilLog.Debugf("ShowAddQueryDialog: Triggered with URL: %s", initialURL)

	urlEntry := widget.NewEntry()
	urlEntry.SetPlaceHolder(cfg.URLPlaceholder)
	urlEntry.SetText(initialURL)
	if cfg.URLValidator != "" {
		urlEntry.Validator = validation.NewRegexp(cfg.URLValidator, cfg.URLErrorMsg)
	}

	descEntry := widget.NewEntry()
	descEntry.SetPlaceHolder(cfg.DescPlaceholder)
	descEntry.SetText(initialDesc)
	if cfg.DescValidator != "" {
		descEntry.Validator = validation.NewRegexp(cfg.DescValidator, cfg.DescErrorMsg)
	}

	formStatus := widget.NewLabel("")
	activeBool := widget.NewCheck(i18n.T("Active"), nil)
	activeBool.SetChecked(true)

	cancelButton := widget.NewButton(i18n.T("Cancel"), nil)
	saveButton := widget.NewButton(i18n.T("Save"), nil)

	if initialURL == "" {
		saveButton.Disable()
	} else {
		saveButton.Enable()
	}

	// Validation logic
	formValidator := func(who *widget.Entry) bool {
		if urlEntry.Text == "" || descEntry.Text == "" {
			return false
		}
		if err := urlEntry.Validate(); err != nil {
			if who == urlEntry {
				formStatus.SetText(err.Error())
				formStatus.Importance = widget.DangerImportance
				formStatus.Refresh()
			}
			return false
		}
		if err := descEntry.Validate(); err != nil {
			if who == descEntry {
				formStatus.SetText(err.Error())
				formStatus.Importance = widget.DangerImportance
				formStatus.Refresh()
			}
			return false
		}
		if cfg.ValidateFunc != nil {
			if err := cfg.ValidateFunc(urlEntry.Text, descEntry.Text); err != nil {
				if who == urlEntry || (who == descEntry && urlEntry.Text != "") {
					formStatus.SetText(err.Error())
					formStatus.Importance = widget.DangerImportance
					formStatus.Refresh()
				}
				return false
			}
		}
		formStatus.SetText(i18n.T("Everything looks good"))
		formStatus.Importance = widget.SuccessImportance
		formStatus.Refresh()
		return true
	}

	// Entry listeners with max length enforcement
	const maxURLLen = 500
	const maxDescLen = 100
	newChecker := func(entry *widget.Entry, maxLen int) func(string) {
		return func(s string) {
			if len(s) > maxLen {
				entry.SetText(s[:maxLen])
				return
			}
			if formValidator(entry) {
				saveButton.Enable()
			} else {
				saveButton.Disable()
			}
		}
	}
	urlEntry.OnChanged = newChecker(urlEntry, maxURLLen)
	descEntry.OnChanged = newChecker(descEntry, maxDescLen)

	// Build dialog layout
	inputContainer := container.NewVBox()
	if cfg.Description != "" {
		inputContainer.Add(widget.NewLabel(cfg.Description))
	}
	inputContainer.Add(sm.CreateSettingTitleLabel(i18n.T("URL / Search Term:")))
	inputContainer.Add(urlEntry)
	inputContainer.Add(sm.CreateSettingTitleLabel(i18n.T("Description:")))
	inputContainer.Add(descEntry)
	inputContainer.Add(formStatus)
	inputContainer.Add(activeBool)
	inputContainer.Add(widget.NewSeparator())
	inputContainer.Add(container.NewHBox(cancelButton, layout.NewSpacer(), saveButton))

	d := dialog.NewCustomWithoutButtons(cfg.Title, inputContainer, sm.prefsWindow)
	d.Resize(fyne.NewSize(600, 200))

	saveButton.OnTapped = func() {
		if cfg.ValidateFunc != nil {
			if err := cfg.ValidateFunc(urlEntry.Text, descEntry.Text); err != nil {
				formStatus.SetText(err.Error())
				formStatus.Importance = widget.DangerImportance
				formStatus.Refresh()
				return
			}
		}

		newID, err := cfg.AddHandler(descEntry.Text, urlEntry.Text, activeBool.Checked)
		if err != nil {
			formStatus.SetText(err.Error())
			formStatus.Importance = widget.DangerImportance
			formStatus.Refresh()
			return
		}

		if onAdded != nil {
			onAdded()
		}

		if activeBool.Checked {
			sm.SetRefreshFlag(newID)
			sm.checkAndEnableApply()
		}

		d.Hide()
	}

	cancelButton.OnTapped = func() {
		d.Hide()
	}

	utilLog.Debug("ShowAddQueryDialog: Calling d.Show()")
	d.Show()
}

// showQueuedDialogs stops queueing and shows any dialogs requested while the window was being built.
// Must be called once the preferences window has its content, size and has been shown.
func (sm *SettingsManager) showQueuedDialogs() {
	sm.queueDialogs = false
	queued := sm.queuedDialogs
	sm.queuedDialogs = nil
	for _, show := range queued {
		show()
	}
}

type queryRowWidgets struct {
	id            string
	row           *fyne.Container
	urlLink       *widget.Hyperlink
	activeCheck   *widget.Check
	displayButton *widget.Button
	deleteButton  *widget.Button
}

// queryListWidget renders query rows in a non-scrolling VBox so its MinSize reflects all rows
// and it scrolls naturally as part of the enclosing panel VScroll (avoiding 1-row widget.List collapse).
type queryListWidget struct {
	widget.BaseWidget
	box      *fyne.Container
	rows     []queryRowWidgets
	colGroup *tabularRowGroup
	syncFn   func()
}

func (q *queryListWidget) CreateRenderer() fyne.WidgetRenderer {
	return widget.NewSimpleRenderer(q.box)
}

func (q *queryListWidget) Refresh() {
	if q.syncFn != nil {
		q.syncFn()
	}
	q.BaseWidget.Refresh()
}

// renderQueryList builds a VBox-backed query list widget for query management.
// It handles baseline seeding, pending state preservation across refreshes,
// and wires up the enable/disable/delete interactions with the SettingsManager.
func (sm *SettingsManager) renderQueryList(v schema.QueryListItem) fyne.CanvasObject {
	ql := &queryListWidget{
		box: container.NewVBox(),
	}
	ql.ExtendBaseWidget(ql)

	isRowChecked := func(query schema.Query) bool {
		if sm.HasPendingChange(query.ID) {
			if base, ok := sm.GetBaseline(query.ID).(bool); ok {
				return !base
			}
		}
		return query.Active
	}

	bindRow := func(rw *queryRowWidgets, query schema.Query, checkedCount int) {
		queryKey := query.ID

		// Set display text
		if v.GetDisplayText != nil {
			rw.urlLink.SetText(v.GetDisplayText(query))
		} else {
			rw.urlLink.SetText(query.Description)
		}

		// Set clickable URL
		if v.GetDisplayURL != nil {
			if u := v.GetDisplayURL(query); u != nil {
				rw.urlLink.SetURL(u)
			}
		} else {
			if u, err := url.Parse(query.URL); err == nil {
				rw.urlLink.SetURL(u)
			}
		}

		// Keep committed baseline synced whenever there is no uncommitted pending edit on this row
		if !sm.HasPendingChange(queryKey) {
			sm.SeedBaseline(queryKey, query.Active)
		}

		// Clear OnChanged before SetChecked to prevent recursive callback triggers
		rw.activeCheck.OnChanged = nil

		checked := isRowChecked(query)
		rw.activeCheck.SetChecked(checked)
		if v.MaxActive > 0 && !checked && checkedCount >= v.MaxActive {
			rw.activeCheck.Disable()
		} else {
			rw.activeCheck.Enable()
		}
		rw.activeCheck.Refresh()

		// Wire checkbox toggle
		rw.activeCheck.OnChanged = func(b bool) {
			if b != sm.GetBaseline(queryKey).(bool) {
				sm.SetSettingChangedCallback(queryKey, func() {
					var err error
					if b {
						err = v.EnableQuery(query.ID)
					} else {
						err = v.DisableQuery(query.ID)
					}
					if err != nil {
						utilLog.Printf("Failed to update query status: %v", err)
					} else {
						sm.SeedBaseline(queryKey, b)
						query.Active = b
					}
				})
				sm.SetRefreshFlag(queryKey)
			} else {
				sm.RemoveSettingChangedCallback(queryKey)
				sm.UnsetRefreshFlag(queryKey)
			}
			sm.checkAndEnableApply()
			sm.RefreshUI() // Update UI states (accordion titles) without triggering wallpaper changes
		}

		// Wire action button
		label := i18n.T("Delete")
		if v.DeleteLabel != "" {
			label = v.DeleteLabel
		}
		rw.deleteButton.SetText(label)

		rw.deleteButton.OnTapped = func() {
			confirmTitle := i18n.T("Please Confirm")
			confirmMsg := i18n.Tf("Are you sure you want to delete {{.Description}}?", map[string]any{"Description": query.Description})

			if v.DeleteConfirmMessage != "" {
				confirmMsg = v.DeleteConfirmMessage
			} else if query.Managed || v.ForceActionEnabled {
				if v.DeleteLabel == i18n.T("Clear") {
					confirmMsg = i18n.T("Are you sure you want to delete all saved favorites?")
				}
			}

			sm.ShowConfirm(confirmTitle, confirmMsg, func(b bool) {
				if b {
					sm.RemoveSettingChangedCallback(queryKey)
					if query.Active {
						sm.SetRefreshFlag(queryKey)
						sm.checkAndEnableApply()
					}
					if err := v.RemoveQuery(query.ID); err != nil {
						utilLog.Printf("Failed to remove query: %v", err)
					}
					ql.Refresh()
				}
			})
		}

		// Managed/synced queries: show a disabled Delete button for visual consistency.
		// Non-managed queries: enable the Delete button.
		if query.Managed && !v.ForceActionEnabled {
			rw.deleteButton.Disable()
		} else {
			rw.deleteButton.Enable()
		}
		rw.deleteButton.Refresh()

		// Wire per-query Display Selection badge & staged Apply Changes state
		targetKey := queryKey + "_displays"
		initialTargets := normalizeDisplayTargets(query.TargetMonitors)
		if v.GetTargetMonitors != nil && len(initialTargets) == 0 {
			initialTargets = normalizeDisplayTargets(v.GetTargetMonitors(query.ID))
		}
		if !sm.HasPendingChange(targetKey) {
			sm.SeedBaseline(targetKey, initialTargets)
		}

		stagedTargets := append([]string(nil), initialTargets...)
		if sm.HasPendingChange(targetKey) {
			if getter, ok := sm.valueGetters[targetKey]; ok {
				if cur, ok := getter().([]string); ok {
					stagedTargets = normalizeDisplayTargets(cur)
				}
			}
		}

		sm.valueGetters[targetKey] = func() interface{} {
			return append([]string(nil), stagedTargets...)
		}
		if v.SetTargetMonitors != nil {
			sm.applyFuncs[targetKey] = func(val interface{}) {
				if targets, ok := val.([]string); ok {
					_ = v.SetTargetMonitors(query.ID, targets)
				}
			}
		}

		refreshDisplayBadge := func() {
			var displays []schema.DisplayOption
			if v.GetDisplays != nil {
				displays = v.GetDisplays()
			}
			text, visible := formatDisplayTargetBadge(stagedTargets, displays)
			rw.displayButton.SetText(text)
			if visible && v.SetTargetMonitors != nil {
				rw.displayButton.Show()
			} else {
				rw.displayButton.Hide()
			}
			rw.displayButton.Refresh()
			ql.box.Refresh()
		}
		refreshDisplayBadge()

		sourceTitle := query.Description
		if v.GetDisplayText != nil {
			if dt := strings.TrimSpace(v.GetDisplayText(query)); dt != "" {
				sourceTitle = dt
			}
		}

		rw.displayButton.OnTapped = func() {
			var displays []schema.DisplayOption
			if v.GetDisplays != nil {
				displays = v.GetDisplays()
			}
			sm.showDisplaySelectionModal(sourceTitle, stagedTargets, displays, func(selected []string) {
				stagedTargets = normalizeDisplayTargets(selected)
				refreshDisplayBadge()

				baseline, _ := sm.GetBaseline(targetKey).([]string)
				if !exactStringSlicesEqual(stagedTargets, baseline) {
					cp := append([]string(nil), stagedTargets...)
					sm.SetSettingChangedCallback(targetKey, func() {
						if v.SetTargetMonitors != nil {
							if err := v.SetTargetMonitors(query.ID, cp); err != nil {
								utilLog.Printf("Failed to set query target monitors: %v", err)
							}
						}
					})
					sm.SetRefreshFlag(targetKey)
				} else {
					sm.RemoveSettingChangedCallback(targetKey)
					sm.UnsetRefreshFlag(targetKey)
				}
				sm.checkAndEnableApply()
			})
		}

		origDelete := rw.deleteButton.OnTapped
		rw.deleteButton.OnTapped = func() {
			sm.RemoveSettingChangedCallback(targetKey)
			sm.UnsetRefreshFlag(targetKey)
			if origDelete != nil {
				origDelete()
			}
		}
	}

	ql.syncFn = func() {
		queries := v.GetQueries()
		checkedCount := 0
		for _, q := range queries {
			if isRowChecked(q) {
				checkedCount++
			}
		}

		sameIDs := len(queries) == len(ql.rows)
		if sameIDs {
			for i, q := range queries {
				if ql.rows[i].id != q.ID {
					sameIDs = false
					break
				}
			}
		}

		if sameIDs {
			for i, q := range queries {
				bindRow(&ql.rows[i], q, checkedCount)
			}
			ql.colGroup.invalidate()
			ql.box.Refresh()
			return
		}

		colGroup := newTabularRowGroup(map[int]float32{
			1: sm.displayBadgeMinWidth(),
		}, func() {
			ql.box.Refresh()
		})
		ql.colGroup = colGroup
		newRows := make([]queryRowWidgets, len(queries))
		objects := make([]fyne.CanvasObject, len(queries))
		for i, q := range queries {
			urlLink := widget.NewHyperlink(i18n.T("Placeholder"), nil)
			// Truncate long descriptions so they never inflate the panel's (and window's) minimum width.
			urlLink.Truncation = fyne.TextTruncateEllipsis
			activeCheck := widget.NewCheck(i18n.T("Active"), nil)
			displayButton := widget.NewButton(i18n.T("Displays: All"), nil)
			displayButton.Hide()
			deleteButton := widget.NewButton(i18n.T("Delete"), func() {})
			row := colGroup.addRow(urlLink, activeCheck, displayButton, deleteButton)
			newRows[i] = queryRowWidgets{
				id:            q.ID,
				row:           row,
				urlLink:       urlLink,
				activeCheck:   activeCheck,
				displayButton: displayButton,
				deleteButton:  deleteButton,
			}
			bindRow(&newRows[i], q, checkedCount)
			objects[i] = row
		}
		ql.rows = newRows
		ql.box.Objects = objects
		ql.box.Refresh()
	}

	ql.syncFn()
	return ql
}

func normalizeDisplayTargets(in []string) []string {
	if len(in) == 0 {
		return nil
	}
	seen := make(map[string]bool, len(in))
	var out []string
	for _, raw := range in {
		s := strings.TrimSpace(raw)
		if s == "" || seen[s] {
			continue
		}
		seen[s] = true
		out = append(out, s)
	}
	if len(out) == 0 {
		return nil
	}
	sort.Strings(out)
	return out
}

func exactStringSlicesEqual(a, b []string) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

func truncateDisplayBadgeLabel(s string, maxRunes int) string {
	runes := []rune(strings.TrimSpace(s))
	if len(runes) <= maxRunes || maxRunes <= 1 {
		return string(runes)
	}
	return string(runes[:maxRunes-1]) + "…"
}

func (sm *SettingsManager) displayBadgeMinWidth() float32 {
	if sm != nil && sm.cachedDisplayBadgeWidth > 0 {
		return sm.cachedDisplayBadgeWidth
	}
	w := minDisplayBadgeWidth()
	if sm != nil {
		sm.cachedDisplayBadgeWidth = w
	}
	return w
}

func minDisplayBadgeWidth() float32 {
	sample := i18n.Tf("Displays: {{.Display}}", map[string]any{
		"Display": i18n.Tf("Display {{.ID}}", map[string]any{"ID": 2}),
	})
	return widget.NewButton(sample, nil).MinSize().Width
}

// formatDisplayTargetBadge returns the compact button label and whether the button
// should be visible (hidden on single-monitor setups unless a saved filter exists).
func formatDisplayTargetBadge(targets []string, displays []schema.DisplayOption) (string, bool) {
	connectedCount := 0
	byID := make(map[string]schema.DisplayOption, len(displays))
	for _, d := range displays {
		byID[d.ID] = d
		if d.Connected {
			connectedCount++
		}
	}

	if connectedCount <= 1 && len(targets) == 0 {
		return i18n.T("Displays: All"), false
	}
	if len(targets) == 0 {
		return i18n.T("Displays: All"), true
	}
	if len(targets) == 1 {
		if opt, ok := byID[targets[0]]; ok {
			lbl := truncateDisplayBadgeLabel(opt.Label, 18)
			if opt.Connected {
				return i18n.Tf("Displays: {{.Display}}", map[string]any{"Display": lbl}), true
			}
			return i18n.Tf("Displays: {{.Display}} (Offline)", map[string]any{"Display": lbl}), true
		}
		return i18n.T("Displays: 1 (Offline)"), true
	}
	return i18n.Tf("Displays: {{.Count}}", map[string]any{"Count": len(targets)}), true
}

// renderDisplayTargetSetting renders a standalone staged DisplayTargetItem button
// (used on museum collection rows) participating in SettingsManager's Apply Changes registry.
func (sm *SettingsManager) renderDisplayTargetSetting(v schema.DisplayTargetItem) fyne.CanvasObject {
	return sm.renderDisplayTargetSettingWithCallback(v, nil)
}

func (sm *SettingsManager) renderDisplayTargetSettingWithCallback(v schema.DisplayTargetItem, onBadgeChanged func()) fyne.CanvasObject {
	staged := normalizeDisplayTargets(v.InitialValue)
	sm.registry[v.Name] = append([]string(nil), staged...)
	sm.valueGetters[v.Name] = func() interface{} {
		return append([]string(nil), staged...)
	}
	if v.ApplyFunc != nil {
		sm.applyFuncs[v.Name] = func(val interface{}) {
			if targets, ok := val.([]string); ok {
				v.ApplyFunc(targets)
			}
		}
	}

	btn := widget.NewButton(i18n.T("Displays: All"), nil)

	refreshBadge := func() {
		var displays []schema.DisplayOption
		if v.GetDisplays != nil {
			displays = v.GetDisplays()
		}
		text, visible := formatDisplayTargetBadge(staged, displays)
		btn.SetText(text)
		if visible {
			btn.Show()
		} else {
			btn.Hide()
		}
		btn.Refresh()
		if onBadgeChanged != nil {
			onBadgeChanged()
		}
	}
	refreshBadge()
	sm.RegisterRefreshFunc(refreshBadge)

	commitStagedSelection := func(selected []string) {
		staged = normalizeDisplayTargets(selected)
		refreshBadge()

		baseline, _ := sm.registry[v.Name].([]string)
		if !exactStringSlicesEqual(staged, baseline) {
			cp := append([]string(nil), staged...)
			sm.SetSettingChangedCallback(v.Name, func() {
				if v.ApplyFunc != nil {
					v.ApplyFunc(cp)
				}
			})
			if v.NeedsRefresh {
				sm.SetRefreshFlag(v.Name)
			}
		} else {
			sm.RemoveSettingChangedCallback(v.Name)
			sm.UnsetRefreshFlag(v.Name)
		}
		if sm.checkAndEnableApply != nil {
			sm.checkAndEnableApply()
		}
	}

	btn.OnTapped = func() {
		var displays []schema.DisplayOption
		if v.GetDisplays != nil {
			displays = v.GetDisplays()
		}
		sm.showDisplaySelectionModal(v.SourceTitle, staged, displays, commitStagedSelection)
	}

	sm.allWidgets[v.Name] = btn
	return btn
}

type displayModalControls struct {
	body          *fyne.Container
	shownDisplays []schema.DisplayOption
	allCheck      *widget.Check
	monChecks     []*widget.Check
	hintLabel     *widget.Label
	cancelBtn     *widget.Button
	okBtn         *widget.Button
}

func buildDisplaySelectionModalControls(
	currentTargets []string,
	displays []schema.DisplayOption,
	onCancel func(),
	onConfirm func([]string),
) displayModalControls {
	selectedSet := make(map[string]bool, len(currentTargets))
	for _, t := range currentTargets {
		selectedSet[t] = true
	}

	// Include all connected displays plus any offline displays currently pinned on this query.
	shownDisplays := make([]schema.DisplayOption, 0, len(displays))
	knownIDs := make(map[string]bool, len(displays))
	for _, d := range displays {
		if d.Connected || selectedSet[d.ID] {
			shownDisplays = append(shownDisplays, d)
			knownIDs[d.ID] = true
		}
	}
	for _, t := range currentTargets {
		if !knownIDs[t] {
			shownDisplays = append(shownDisplays, schema.DisplayOption{
				ID:        t,
				Label:     t,
				Detail:    i18n.Tf("{{.Label}} (Disconnected)", map[string]any{"Label": t}),
				Connected: false,
			})
		}
	}

	allCheck := widget.NewCheck(i18n.T("All Displays"), nil)
	monChecks := make([]*widget.Check, len(shownDisplays))

	hintLabel := widget.NewLabel("")
	hintLabel.Importance = widget.WarningImportance
	hintLabel.Wrapping = fyne.TextWrapWord
	hintLabel.Hide()

	cancelBtn := widget.NewButton(i18n.T("Cancel"), nil)
	okBtn := widget.NewButton(i18n.T("OK"), nil)
	okBtn.Importance = widget.HighImportance

	syncing := true

	updateValidation := func() {
		if allCheck.Checked {
			okBtn.Enable()
			hintLabel.Hide()
			return
		}
		checkedCount := 0
		for _, chk := range monChecks {
			if chk.Checked {
				checkedCount++
			}
		}
		if checkedCount == 0 {
			okBtn.Disable()
			hintLabel.SetText(i18n.T("Select at least one display, or uncheck Active to disable this source."))
			hintLabel.Show()
		} else {
			okBtn.Enable()
			hintLabel.Hide()
		}
	}

	isAll := len(currentTargets) == 0
	allCheck.SetChecked(isAll)

	for i, opt := range shownDisplays {
		chk := widget.NewCheck(opt.Detail, nil)
		chk.SetChecked(isAll || selectedSet[opt.ID])
		monChecks[i] = chk
	}

	allCheck.OnChanged = func(checked bool) {
		if syncing {
			return
		}
		syncing = true
		for _, chk := range monChecks {
			chk.SetChecked(checked)
		}
		syncing = false
		updateValidation()
	}

	for i := range monChecks {
		monChecks[i].OnChanged = func(_ bool) {
			if syncing {
				return
			}
			syncing = true
			allConnectedChecked := len(shownDisplays) > 0
			anyOfflineSelected := false
			for j, chk := range monChecks {
				if shownDisplays[j].Connected {
					if !chk.Checked {
						allConnectedChecked = false
					}
				} else if chk.Checked {
					anyOfflineSelected = true
				}
			}
			// Checking every connected monitor (with no offline-only pin) snaps back to "All Displays".
			if allConnectedChecked && !anyOfflineSelected {
				allCheck.SetChecked(true)
			} else {
				allCheck.SetChecked(false)
			}
			syncing = false
			updateValidation()
		}
	}

	syncing = false
	updateValidation()

	checksBox := container.NewVBox(allCheck, widget.NewSeparator())
	for _, chk := range monChecks {
		checksBox.Add(chk)
	}

	body := container.NewVBox(
		checksBox,
		hintLabel,
		widget.NewSeparator(),
		container.NewHBox(layout.NewSpacer(), cancelBtn, okBtn),
	)

	cancelBtn.OnTapped = func() {
		if onCancel != nil {
			onCancel()
		}
	}
	okBtn.OnTapped = func() {
		var result []string
		if !allCheck.Checked {
			for i, chk := range monChecks {
				if chk.Checked {
					result = append(result, shownDisplays[i].ID)
				}
			}
		}
		if onConfirm != nil {
			onConfirm(result)
		}
	}

	return displayModalControls{
		body:          body,
		shownDisplays: shownDisplays,
		allCheck:      allCheck,
		monChecks:     monChecks,
		hintLabel:     hintLabel,
		cancelBtn:     cancelBtn,
		okBtn:         okBtn,
	}
}

// showDisplaySelectionModal opens the per-query display assignment dialog.
// All mutations stay staged in UI memory until the user clicks Apply Changes.
func (sm *SettingsManager) showDisplaySelectionModal(
	sourceTitle string,
	currentTargets []string,
	displays []schema.DisplayOption,
	onConfirm func([]string),
) {
	title := i18n.T("Assign Displays")
	if strings.TrimSpace(sourceTitle) != "" {
		title = i18n.Tf("Assign Displays: {{.Title}}", map[string]any{"Title": sourceTitle})
	}

	win := sm.prefsWindow
	if win == nil && fyne.CurrentApp() != nil {
		if all := fyne.CurrentApp().Driver().AllWindows(); len(all) > 0 {
			win = all[0]
		}
	}

	var d dialog.Dialog
	ctrls := buildDisplaySelectionModalControls(
		currentTargets,
		displays,
		func() {
			if d != nil {
				d.Hide()
			}
		},
		func(result []string) {
			if d != nil {
				d.Hide()
			}
			if onConfirm != nil {
				onConfirm(result)
			}
		},
	)

	d = dialog.NewCustomWithoutButtons(title, ctrls.body, win)
	d.Resize(fyne.NewSize(480, 260))
	d.Show()
}

// RenderTabs takes a declarative tabs schema and renders it into a Fyne container.
func (sm *SettingsManager) RenderTabs(t schema.TabsSchema) fyne.CanvasObject {
	var tabItems []*container.TabItem
	for _, item := range t.Items {
		var content fyne.CanvasObject
		if item.Accordion != nil {
			content = sm.RenderAccordion(*item.Accordion)
		} else if item.Panel != nil {
			content = sm.RenderSchema(*item.Panel)
		}
		if content == nil {
			content = container.NewVBox()
		}

		var icon fyne.Resource
		if len(item.IconBytes) > 0 {
			icon = fyne.NewStaticResource(item.IconName, item.IconBytes)
		} else if item.IconName != "" {
			icon = sm.resolveIcon(item.IconName)
		}
		if icon != nil {
			tabItems = append(tabItems, container.NewTabItemWithIcon(item.Title, icon, content))
		} else {
			tabItems = append(tabItems, container.NewTabItem(item.Title, content))
		}
	}

	tabs := container.NewAppTabs(tabItems...)
	switch t.Location {
	case schema.TabLocationLeading:
		tabs.SetTabLocation(container.TabLocationLeading)
	case schema.TabLocationBottom:
		tabs.SetTabLocation(container.TabLocationBottom)
	case schema.TabLocationTrailing:
		tabs.SetTabLocation(container.TabLocationTrailing)
	default:
		tabs.SetTabLocation(container.TabLocationTop)
	}

	if t.Selected >= 0 && t.Selected < len(tabs.Items) {
		tabs.SelectIndex(t.Selected)
	}
	if t.OnSelected != nil {
		onSel := t.OnSelected
		tabs.OnSelected = func(selected *container.TabItem) {
			for idx, ti := range tabs.Items {
				if ti == selected {
					onSel(idx)
					return
				}
			}
		}
	}

	return container.NewStack(tabs)
}

// RenderAccordion takes a declarative accordion schema and renders an interactive collapsing container.
// Collapsed items are rendered lazily on first open and cached thereafter to preserve widget state
// and SettingsManager bindings across header refreshes while keeping Preferences open latency minimal.
func (sm *SettingsManager) RenderAccordion(a schema.AccordionSchema) fyne.CanvasObject {
	accordionContainer := container.NewStack()

	items := a.Items

	// Lazily render each accordion panel on first open and cache it to preserve widget state and bindings.
	renderedContents := make([]fyne.CanvasObject, len(items))
	ensureRendered := func(index int) fyne.CanvasObject {
		if index < 0 || index >= len(items) {
			return nil
		}
		if renderedContents[index] == nil && items[index].Content != nil {
			renderedContents[index] = sm.RenderSchema(*items[index].Content)
			if sm.checkAndEnableApply != nil {
				sm.checkAndEnableApply()
			}
		}
		return renderedContents[index]
	}

	var titleLabels []*widget.Label
	var buildAccordion func()
	buildAccordion = func() {
		if len(items) == 0 {
			titleLabels = nil
			msg := a.EmptyMessage
			if msg == "" {
				msg = i18n.T("No items available.")
			}
			accordionContainer.Objects = []fyne.CanvasObject{widget.NewLabel(msg)}
			accordionContainer.Refresh()
			return
		}

		titleLabels = make([]*widget.Label, len(items))
		topHeaders := container.NewVBox()
		bottomHeaders := container.NewVBox()
		var centerContent fyne.CanvasObject
		foundOpen := false

		for i := range items {
			index := i
			item := &items[index]

			var arrowIcon fyne.Resource
			if item.Open {
				arrowIcon = theme.MoveDownIcon()
			} else {
				arrowIcon = theme.NavigateNextIcon()
			}

			onTapped := func() {
				if item.Open {
					item.Open = false
					nextIndex := (index + 1) % len(items)
					items[nextIndex].Open = true
				} else {
					for j := range items {
						items[j].Open = (j == index)
					}
				}
				buildAccordion()
			}

			bgBtn := widget.NewButton("", onTapped)
			bgBtn.Alignment = widget.ButtonAlignLeading

			title := item.Title
			if item.TitleFunc != nil {
				title = item.TitleFunc()
			}

			titleLabel := widget.NewLabel(title)
			titleLabel.TextStyle = fyne.TextStyle{Bold: item.Open}
			titleLabels[index] = titleLabel

			headerContent := container.NewHBox(
				widget.NewIcon(arrowIcon),
			)
			var headerIcon fyne.Resource
			if len(item.IconBytes) > 0 {
				headerIcon = fyne.NewStaticResource(item.IconName, item.IconBytes)
			} else if item.IconName != "" {
				headerIcon = sm.resolveIcon(item.IconName)
			}
			if headerIcon != nil {
				headerContent.Add(widget.NewIcon(headerIcon))
			}
			headerContent.Add(titleLabel)

			headerStack := container.NewStack(bgBtn, container.NewPadded(headerContent))

			if item.Open {
				topHeaders.Add(headerStack)
				centerContent = ensureRendered(index)
				foundOpen = true
			} else {
				if foundOpen {
					bottomHeaders.Add(headerStack)
				} else {
					topHeaders.Add(headerStack)
				}
			}
		}

		content := container.NewBorder(topHeaders, bottomHeaders, nil, nil, centerContent)
		accordionContainer.Objects = []fyne.CanvasObject{content}
		accordionContainer.Refresh()
	}

	refreshAccordion := func() {
		fyne.Do(buildAccordion)
	}
	updateAccordionTitles := func() {
		for i := range items {
			if items[i].TitleFunc != nil && i < len(titleLabels) && titleLabels[i] != nil {
				if next := items[i].TitleFunc(); titleLabels[i].Text != next {
					titleLabels[i].SetText(next)
				}
			}
		}
	}

	sm.RegisterOnSettingsSaved(func() {
		refreshAccordion()
	})
	sm.RegisterRefreshFunc(func() {
		refreshAccordion()
	})
	sm.uiRefreshFuncs = append(sm.uiRefreshFuncs, updateAccordionTitles)

	buildAccordion()
	return accordionContainer
}

func (sm *SettingsManager) resolveIcon(name string) fyne.Resource {
	if name == "" {
		return nil
	}
	switch name {
	case "settings":
		return theme.SettingsIcon()
	case "color_palette":
		return theme.ColorPaletteIcon()
	case "grid":
		return theme.GridIcon()
	case "folder":
		return theme.FolderIcon()
	case "history":
		return theme.HistoryIcon()
	case "fullscreen":
		return theme.ViewFullScreenIcon()
	case "image":
		return theme.FileImageIcon()
	case "check":
		return theme.CheckButtonCheckedIcon()
	case "computer":
		return theme.ComputerIcon()
	case "refresh":
		return theme.ViewRefreshIcon()
	case "pause":
		return theme.MediaPauseIcon()
	}
	if sm.assetMgr != nil {
		if res, err := sm.assetMgr.GetIcon(name); err == nil && res != nil {
			return res
		}
	}
	return nil
}
