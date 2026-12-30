package ui

import (
	"context"
	"fmt"
	"strings"
	"sync"
	"time"
	"unicode"

	"github.com/dixieflatline76/Spice/v3/pkg/i18n"
	pkgui "github.com/dixieflatline76/Spice/v3/pkg/ui"
	utilLog "github.com/dixieflatline76/Spice/v3/util/log"
)

const defaultAskChilliDebounce = 120 * time.Millisecond

// askChilliViewSnapshot is an immutable UI state snapshot emitted to the native Concept A renderer.
type askChilliViewSnapshot struct {
	Input        string
	CursorRunes  int
	SelectedAll  bool
	ForcePersist bool
	TargetID     int    // -1 for All Displays, or >= 0 MonitorID
	TargetChip   string // "#1", "#2", "ALL", or "" when <= 1 display
	Eval         pkgui.AskChilliEval
	Mood         pkgui.AskChilliMood
	Whisper      string
	IsError      bool
	Executing    bool
	StatusText   string
	SelectedRow  int
}

// askChilliVM owns the pure, thread-safe text editor and UI interaction state machine for Ask Chilli.
// Completely decoupled from both OS windowing and pkg/askchilli NLU internals so unit tests exercise
// every keystroke, cursor edit, drawer selection, Tab target cycle, and async cancellation deterministically.
type askChilliVM struct {
	mu            sync.Mutex
	spec          pkgui.AskChilliPopupSpec
	debounceDelay time.Duration
	onUpdate      func(askChilliViewSnapshot)
	onHide        func()

	input           string
	cursorRunes     int
	selectedAll     bool
	forcePersist    bool
	targetID        int
	eval            pkgui.AskChilliEval
	mood            pkgui.AskChilliMood
	executing       bool
	statusText      string
	selectedRow     int
	seq             uint64
	debounceTimer   *time.Timer
	semanticCancel  context.CancelFunc
	inFlightCancel  context.CancelFunc
	semanticPending bool
}

func newAskChilliVM(debounce time.Duration, onUpdate func(askChilliViewSnapshot), onHide func()) *askChilliVM {
	if debounce <= 0 {
		debounce = defaultAskChilliDebounce
	}
	return &askChilliVM{
		debounceDelay: debounce,
		onUpdate:      onUpdate,
		onHide:        onHide,
		mood:          pkgui.AskChilliMoodIdle,
		targetID:      -1,
		selectedRow:   -1,
	}
}

// Reset prepares the view-model for a fresh Ask Chilli summon with a new domain port spec.
func (vm *askChilliVM) Reset(spec pkgui.AskChilliPopupSpec) {
	vm.mu.Lock()
	vm.cancelTimersLocked()
	vm.cancelInFlightLocked()
	vm.spec = spec
	vm.targetID = spec.DefaultMonitorID
	vm.input = ""
	vm.cursorRunes = 0
	vm.selectedAll = false
	vm.forcePersist = false
	vm.selectedRow = -1
	vm.executing = false
	vm.statusText = ""
	vm.semanticPending = false
	vm.reparseLocked()
	snap := vm.snapshotLocked()
	cb := vm.onUpdate
	vm.mu.Unlock()

	if cb != nil {
		cb(snap)
	}
}

// OnTextChanged replaces the full text buffer and evaluates instant domain feedback (<0.5 ms).
func (vm *askChilliVM) OnTextChanged(text string) {
	vm.mu.Lock()
	if vm.executing {
		vm.mu.Unlock()
		return
	}
	clean := sanitizeSingleLine(text)
	vm.input = clean
	vm.cursorRunes = len([]rune(clean))
	vm.selectedAll = false
	vm.statusText = ""
	vm.reparseLocked()
	snap := vm.snapshotLocked()
	cb := vm.onUpdate
	vm.mu.Unlock()

	if cb != nil {
		cb(snap)
	}
}

// InsertText inserts typed or pasted runes at the current cursor position (replacing selection if SelectedAll).
func (vm *askChilliVM) InsertText(s string) {
	clean := sanitizeSingleLine(s)
	if clean == "" {
		return
	}
	vm.mu.Lock()
	if vm.executing {
		vm.mu.Unlock()
		return
	}
	ins := []rune(clean)
	if vm.selectedAll {
		vm.input = string(ins)
		vm.cursorRunes = len(ins)
		vm.selectedAll = false
	} else {
		cur := []rune(vm.input)
		pos := clampCursor(vm.cursorRunes, len(cur))
		out := make([]rune, 0, len(cur)+len(ins))
		out = append(out, cur[:pos]...)
		out = append(out, ins...)
		out = append(out, cur[pos:]...)
		vm.input = string(out)
		vm.cursorRunes = pos + len(ins)
	}
	vm.statusText = ""
	vm.reparseLocked()
	snap := vm.snapshotLocked()
	cb := vm.onUpdate
	vm.mu.Unlock()

	if cb != nil {
		cb(snap)
	}
}

// Backspace deletes the rune (or previous word when word==true) before the cursor.
func (vm *askChilliVM) Backspace(word bool) {
	vm.mu.Lock()
	if vm.executing {
		vm.mu.Unlock()
		return
	}
	cur := []rune(vm.input)
	if len(cur) == 0 {
		vm.mu.Unlock()
		return
	}
	if vm.selectedAll {
		vm.input = ""
		vm.cursorRunes = 0
		vm.selectedAll = false
	} else {
		pos := clampCursor(vm.cursorRunes, len(cur))
		if pos == 0 {
			vm.mu.Unlock()
			return
		}
		delFrom := pos - 1
		if word {
			for delFrom > 0 && unicode.IsSpace(cur[delFrom-1]) {
				delFrom--
			}
			for delFrom > 0 && !unicode.IsSpace(cur[delFrom-1]) {
				delFrom--
			}
		}
		vm.input = string(append(cur[:delFrom], cur[pos:]...))
		vm.cursorRunes = delFrom
	}
	vm.statusText = ""
	vm.reparseLocked()
	snap := vm.snapshotLocked()
	cb := vm.onUpdate
	vm.mu.Unlock()

	if cb != nil {
		cb(snap)
	}
}

// DeleteForward deletes the rune ahead of the cursor (Delete key).
func (vm *askChilliVM) DeleteForward() {
	vm.mu.Lock()
	if vm.executing {
		vm.mu.Unlock()
		return
	}
	cur := []rune(vm.input)
	if len(cur) == 0 {
		vm.mu.Unlock()
		return
	}
	if vm.selectedAll {
		vm.input = ""
		vm.cursorRunes = 0
		vm.selectedAll = false
	} else {
		pos := clampCursor(vm.cursorRunes, len(cur))
		if pos >= len(cur) {
			vm.mu.Unlock()
			return
		}
		vm.input = string(append(cur[:pos], cur[pos+1:]...))
	}
	vm.statusText = ""
	vm.reparseLocked()
	snap := vm.snapshotLocked()
	cb := vm.onUpdate
	vm.mu.Unlock()

	if cb != nil {
		cb(snap)
	}
}

// MoveCursor moves the caret by delta (-1, +1) or jumps to start/end when toBoundary is true.
func (vm *askChilliVM) MoveCursor(delta int, toBoundary bool) {
	vm.mu.Lock()
	cur := []rune(vm.input)
	if toBoundary {
		if delta < 0 {
			vm.cursorRunes = 0
		} else {
			vm.cursorRunes = len(cur)
		}
	} else {
		if vm.selectedAll {
			if delta < 0 {
				vm.cursorRunes = 0
			} else {
				vm.cursorRunes = len(cur)
			}
		} else {
			vm.cursorRunes = clampCursor(vm.cursorRunes+delta, len(cur))
		}
	}
	vm.selectedAll = false
	snap := vm.snapshotLocked()
	cb := vm.onUpdate
	vm.mu.Unlock()

	if cb != nil {
		cb(snap)
	}
}

// SelectAll selects the entire text buffer (Ctrl+A / Cmd+A).
func (vm *askChilliVM) SelectAll() {
	vm.mu.Lock()
	if vm.input == "" {
		vm.mu.Unlock()
		return
	}
	vm.selectedAll = true
	vm.cursorRunes = len([]rune(vm.input))
	snap := vm.snapshotLocked()
	cb := vm.onUpdate
	vm.mu.Unlock()

	if cb != nil {
		cb(snap)
	}
}

// CutAll returns the current text buffer and clears it.
func (vm *askChilliVM) CutAll() string {
	vm.mu.Lock()
	if vm.executing || vm.input == "" {
		vm.mu.Unlock()
		return ""
	}
	out := vm.input
	vm.input = ""
	vm.cursorRunes = 0
	vm.selectedAll = false
	vm.statusText = ""
	vm.reparseLocked()
	snap := vm.snapshotLocked()
	cb := vm.onUpdate
	vm.mu.Unlock()

	if cb != nil {
		cb(snap)
	}
	return out
}

// CycleTarget cycles the default display target (ALL -> #1 -> #2 -> ALL) on Tab or badge click.
func (vm *askChilliVM) CycleTarget(reverse bool) {
	vm.mu.Lock()
	if vm.executing || len(vm.spec.Displays) <= 1 {
		vm.mu.Unlock()
		return
	}
	order := make([]int, 0, len(vm.spec.Displays)+1)
	order = append(order, -1)
	for _, d := range vm.spec.Displays {
		order = append(order, d.MonitorID)
	}
	idx := 0
	for i, id := range order {
		if id == vm.targetID {
			idx = i
			break
		}
	}
	if reverse {
		idx = (idx - 1 + len(order)) % len(order)
	} else {
		idx = (idx + 1) % len(order)
	}
	vm.targetID = order[idx]
	vm.statusText = ""
	vm.reparseLocked()
	snap := vm.snapshotLocked()
	cb := vm.onUpdate
	vm.mu.Unlock()

	if cb != nil {
		cb(snap)
	}
}

// MoveDrawerSelection steps ↑/↓ through Concept A's expandable Answer Drawer rows.
func (vm *askChilliVM) MoveDrawerSelection(delta int) {
	vm.mu.Lock()
	if vm.eval.Answer == nil || len(vm.eval.Answer.Rows) == 0 {
		vm.mu.Unlock()
		return
	}
	n := len(vm.eval.Answer.Rows)
	cur := vm.selectedRow
	if cur < 0 {
		if delta >= 0 {
			cur = 0
		} else {
			cur = n - 1
		}
	} else {
		cur = (cur + delta + n) % n
	}
	vm.selectedRow = cur
	snap := vm.snapshotLocked()
	cb := vm.onUpdate
	vm.mu.Unlock()

	if cb != nil {
		cb(snap)
	}
}

// ActivateDrawerRow clicks or presses Enter on rowIdx in Concept A's Answer Drawer.
func (vm *askChilliVM) ActivateDrawerRow(rowIdx int) {
	vm.mu.Lock()
	if vm.executing || vm.eval.Answer == nil || rowIdx < 0 || rowIdx >= len(vm.eval.Answer.Rows) {
		vm.mu.Unlock()
		return
	}
	row := vm.eval.Answer.Rows[rowIdx]
	if strings.TrimSpace(row.FillPrompt) != "" {
		fill := sanitizeSingleLine(row.FillPrompt)
		utilLog.Debugf("[AskChilli] Activated drawer prompt %q from input=%q", fill, vm.input)
		vm.input = fill
		vm.cursorRunes = len([]rune(fill))
		vm.selectedAll = false
		vm.statusText = ""
		vm.reparseLocked()
		snap := vm.snapshotLocked()
		cb := vm.onUpdate
		vm.mu.Unlock()
		if cb != nil {
			cb(snap)
		}
		return
	}
	if row.OpenDisplay > 0 {
		vm.startOpenDisplayLocked(row.OpenDisplay)
		return
	}
	vm.mu.Unlock()
}

// TogglePersist flips Shift+Return mode between one-shot Show Now and persistent Add to Rotation.
func (vm *askChilliVM) TogglePersist() {
	vm.mu.Lock()
	if vm.executing {
		vm.mu.Unlock()
		return
	}
	vm.forcePersist = !vm.forcePersist
	vm.statusText = ""
	vm.reparseLocked()
	snap := vm.snapshotLocked()
	cb := vm.onUpdate
	vm.mu.Unlock()

	if cb != nil {
		cb(snap)
	}
}

// Submit executes the current evaluated plan asynchronously on a cancellable context,
// or confirms/activates Concept A's conversational Answer Drawer without hijacking
// the first Enter press after typing a question.
func (vm *askChilliVM) Submit() {
	vm.mu.Lock()
	if vm.executing {
		vm.mu.Unlock()
		return
	}
	if strings.TrimSpace(vm.input) == "" {
		vm.mu.Unlock()
		return
	}

	if vm.eval.Answer != nil && vm.eval.Error == "" {
		if vm.selectedRow >= 0 && vm.selectedRow < len(vm.eval.Answer.Rows) && isInteractiveAnswerRow(vm.eval.Answer.Rows[vm.selectedRow]) {
			rowIdx := vm.selectedRow
			vm.mu.Unlock()
			vm.ActivateDrawerRow(rowIdx)
			return
		}
		firstIdx := firstInteractiveDrawerRow(vm.eval.Answer)
		utilLog.Debugf("[AskChilli] Answered question input=%q heading=%q interactiveRow=%d",
			vm.input, vm.eval.Answer.Heading, firstIdx)
		if firstIdx >= 0 {
			vm.selectedRow = firstIdx
			snap := vm.snapshotLocked()
			cb := vm.onUpdate
			vm.mu.Unlock()
			if cb != nil {
				cb(snap)
			}
			return
		}
		vm.mu.Unlock()
		return
	}

	vm.cancelTimersLocked()
	eval := vm.eval
	needRefine := vm.semanticPending && vm.spec.RefineSemantic != nil && eval.NeedsRefinement
	if !needRefine && !eval.Executable {
		utilLog.Debugf("[AskChilli] Rejected non-executable submit input=%q err=%q", vm.input, eval.Error)
		vm.mood = pkgui.AskChilliMoodConfused
		if eval.Error != "" {
			vm.statusText = eval.Error
		}
		snap := vm.snapshotLocked()
		cb := vm.onUpdate
		vm.mu.Unlock()
		if cb != nil {
			cb(snap)
		}
		return
	}

	vm.startExecutionLocked(eval, needRefine)
}

func (vm *askChilliVM) startOpenDisplayLocked(displayNumber int) {
	openFn := vm.spec.OpenDisplayURL
	curEval := vm.eval
	if openFn == nil {
		vm.mu.Unlock()
		return
	}
	ctx, cancel := context.WithCancel(context.Background())
	vm.inFlightCancel = cancel
	vm.executing = true
	vm.semanticPending = false
	vm.mood = pkgui.AskChilliMoodThinking
	vm.statusText = i18n.T("Chilli is fetching…")
	vm.seq++
	runSeq := vm.seq
	snap := vm.snapshotLocked()
	cb := vm.onUpdate
	vm.mu.Unlock()

	if cb != nil {
		cb(snap)
	}

	go func() {
		defer cancel()
		summary, err := openFn(ctx, displayNumber)
		vm.finishExecution(runSeq, curEval, summary, err)
	}()
}

// startExecutionLocked launches async execution (caller holds vm.mu; startExecutionLocked unlocks vm.mu).
func (vm *askChilliVM) startExecutionLocked(eval pkgui.AskChilliEval, needRefine bool) {
	execFn := vm.spec.Execute
	refineFn := vm.spec.RefineSemantic
	targetID := vm.targetID
	if execFn == nil {
		vm.mu.Unlock()
		return
	}

	ctx, cancel := context.WithCancel(context.Background())
	vm.inFlightCancel = cancel
	vm.executing = true
	vm.semanticPending = false
	vm.mood = pkgui.AskChilliMoodThinking
	vm.statusText = i18n.T("Chilli is fetching…")
	vm.seq++
	runSeq := vm.seq
	snap := vm.snapshotLocked()
	cb := vm.onUpdate
	vm.mu.Unlock()

	if cb != nil {
		cb(snap)
	}

	go func() {
		defer cancel()
		finalEval := eval
		if needRefine {
			finalEval = refineFn(ctx, eval, targetID)
			if !finalEval.Executable {
				if finalEval.Answer != nil && finalEval.Error == "" {
					vm.finishReadOnlyPromotion(runSeq, finalEval)
					return
				}
				vm.finishExecution(runSeq, finalEval, "", errFromEval(finalEval))
				return
			}
		}
		summary, err := execFn(ctx, finalEval)
		vm.finishExecution(runSeq, finalEval, summary, err)
	}()
}

// HandleOutsideClick dismisses the Spotlight overlay cleanly when the user clicks away.
// Unlike Escape, clicking back to another app does NOT abort an already-submitted wallpaper fetch.
func (vm *askChilliVM) HandleOutsideClick() {
	vm.mu.Lock()
	vm.cancelTimersLocked()
	if !vm.executing {
		vm.input = ""
		vm.cursorRunes = 0
		vm.selectedAll = false
		vm.forcePersist = false
		vm.selectedRow = -1
		vm.statusText = ""
		vm.seq++
	}
	hideCb := vm.onHide
	vm.mu.Unlock()

	if hideCb != nil {
		hideCb()
	}
}

// HandleEscape cancels an in-flight execution if running, or hides and clears the popup when idle.
func (vm *askChilliVM) HandleEscape() {
	vm.mu.Lock()
	if vm.executing {
		vm.cancelInFlightLocked()
		vm.executing = false
		vm.seq++
		vm.statusText = i18n.T("Canceled")
		if vm.eval.Executable || vm.eval.Answer != nil {
			vm.mood = pkgui.AskChilliMoodAha
		} else {
			vm.mood = pkgui.AskChilliMoodIdle
		}
		snap := vm.snapshotLocked()
		cb := vm.onUpdate
		vm.mu.Unlock()
		if cb != nil {
			cb(snap)
		}
		return
	}

	vm.cancelTimersLocked()
	vm.input = ""
	vm.cursorRunes = 0
	vm.selectedAll = false
	vm.forcePersist = false
	vm.selectedRow = -1
	vm.eval = pkgui.AskChilliEval{Mood: pkgui.AskChilliMoodIdle, Whisper: vm.idleWhisperLocked()}
	vm.mood = pkgui.AskChilliMoodIdle
	vm.statusText = ""
	vm.seq++
	hideCb := vm.onHide
	vm.mu.Unlock()

	if hideCb != nil {
		hideCb()
	}
}

// Close cancels all timers and in-flight work cleanly.
func (vm *askChilliVM) Close() {
	vm.mu.Lock()
	vm.cancelTimersLocked()
	vm.cancelInFlightLocked()
	vm.executing = false
	vm.seq++
	vm.mu.Unlock()
}

func (vm *askChilliVM) Snapshot() askChilliViewSnapshot {
	vm.mu.Lock()
	defer vm.mu.Unlock()
	return vm.snapshotLocked()
}

func (vm *askChilliVM) idleWhisperLocked() string {
	if vm.spec.IdleWhisper != "" {
		return vm.spec.IdleWhisper
	}
	return i18n.T("Try \"Monet water lilies\", \"who painted this?\", or \"?\" · Tab switches screen")
}

func (vm *askChilliVM) reparseLocked() {
	vm.cancelTimersLocked()
	vm.seq++
	curSeq := vm.seq

	if strings.TrimSpace(vm.input) == "" {
		vm.eval = pkgui.AskChilliEval{
			Mood:    pkgui.AskChilliMoodIdle,
			Whisper: vm.idleWhisperLocked(),
		}
		vm.mood = pkgui.AskChilliMoodIdle
		vm.selectedRow = -1
		vm.semanticPending = false
		return
	}

	var eval pkgui.AskChilliEval
	if vm.spec.EvaluateFast != nil {
		eval = vm.spec.EvaluateFast(vm.input, vm.forcePersist, vm.targetID)
	}
	vm.eval = eval
	vm.mood = eval.Mood
	vm.selectedRow = -1
	vm.semanticPending = false

	if vm.spec.RefineSemantic != nil && eval.NeedsRefinement {
		vm.semanticPending = true
		vm.mood = pkgui.AskChilliMoodThinking
		delay := vm.debounceDelay
		refineFn := vm.spec.RefineSemantic
		targetID := vm.targetID
		vm.debounceTimer = time.AfterFunc(delay, func() {
			vm.runSemanticRefinement(curSeq, eval, targetID, refineFn)
		})
	}
}

func (vm *askChilliVM) syncSelectedRowLocked() {
	if vm.eval.Answer == nil || len(vm.eval.Answer.Rows) == 0 || vm.selectedRow >= len(vm.eval.Answer.Rows) {
		vm.selectedRow = -1
	}
}

func isInteractiveAnswerRow(r pkgui.AskChilliAnswerRow) bool {
	return strings.TrimSpace(r.FillPrompt) != "" || r.OpenDisplay > 0
}

func firstInteractiveDrawerRow(ans *pkgui.AskChilliAnswerCard) int {
	if ans == nil {
		return -1
	}
	for i, r := range ans.Rows {
		if isInteractiveAnswerRow(r) {
			return i
		}
	}
	return -1
}

func (vm *askChilliVM) runSemanticRefinement(
	seq uint64,
	baseEval pkgui.AskChilliEval,
	targetID int,
	refineFn func(context.Context, pkgui.AskChilliEval, int) pkgui.AskChilliEval,
) {
	vm.mu.Lock()
	if seq != vm.seq || vm.executing {
		vm.mu.Unlock()
		return
	}
	ctx, cancel := context.WithCancel(context.Background())
	vm.semanticCancel = cancel
	vm.mu.Unlock()

	refined := refineFn(ctx, baseEval, targetID)
	cancel()

	vm.mu.Lock()
	if seq != vm.seq || vm.executing {
		vm.mu.Unlock()
		return
	}
	vm.semanticCancel = nil
	vm.semanticPending = false
	vm.eval = refined
	vm.mood = refined.Mood
	vm.syncSelectedRowLocked()
	snap := vm.snapshotLocked()
	cb := vm.onUpdate
	vm.mu.Unlock()

	if cb != nil {
		cb(snap)
	}
}

func (vm *askChilliVM) finishReadOnlyPromotion(runSeq uint64, finalEval pkgui.AskChilliEval) {
	vm.mu.Lock()
	if runSeq != vm.seq {
		vm.mu.Unlock()
		return
	}
	vm.executing = false
	vm.inFlightCancel = nil
	vm.eval = finalEval
	vm.mood = pkgui.AskChilliMoodAha
	vm.statusText = ""
	vm.selectedRow = firstInteractiveDrawerRow(finalEval.Answer)
	snap := vm.snapshotLocked()
	cb := vm.onUpdate
	vm.mu.Unlock()

	if cb != nil {
		cb(snap)
	}
}

func (vm *askChilliVM) finishExecution(runSeq uint64, finalEval pkgui.AskChilliEval, summary string, err error) {
	vm.mu.Lock()
	if runSeq != vm.seq {
		vm.mu.Unlock()
		return
	}
	vm.executing = false
	vm.inFlightCancel = nil
	vm.eval = finalEval

	if err != nil {
		vm.mood = pkgui.AskChilliMoodConfused
		vm.statusText = err.Error()
		snap := vm.snapshotLocked()
		cb := vm.onUpdate
		vm.mu.Unlock()
		if cb != nil {
			cb(snap)
		}
		return
	}

	vm.mood = pkgui.AskChilliMoodAha
	vm.statusText = summary
	snap := vm.snapshotLocked()
	cb := vm.onUpdate
	hideCb := vm.onHide
	vm.mu.Unlock()

	if cb != nil {
		cb(snap)
	}
	if hideCb != nil {
		hideCb()
	}
}

func (vm *askChilliVM) cancelTimersLocked() {
	if vm.debounceTimer != nil {
		vm.debounceTimer.Stop()
		vm.debounceTimer = nil
	}
	if vm.semanticCancel != nil {
		vm.semanticCancel()
		vm.semanticCancel = nil
	}
}

func (vm *askChilliVM) cancelInFlightLocked() {
	if vm.inFlightCancel != nil {
		vm.inFlightCancel()
		vm.inFlightCancel = nil
	}
}

func (vm *askChilliVM) snapshotLocked() askChilliViewSnapshot {
	whisper := vm.eval.Whisper
	isErr := vm.eval.Error != ""
	if vm.statusText != "" {
		whisper = vm.statusText
		isErr = vm.mood == pkgui.AskChilliMoodConfused
	}
	if whisper == "" {
		whisper = vm.idleWhisperLocked()
	}

	chip := ""
	if len(vm.spec.Displays) > 1 {
		chip = "ALL"
		if vm.targetID >= 0 {
			for _, d := range vm.spec.Displays {
				if d.MonitorID == vm.targetID {
					chip = fmt.Sprintf("#%d", d.DisplayNumber)
					break
				}
			}
		}
	}

	return askChilliViewSnapshot{
		Input:        vm.input,
		CursorRunes:  vm.cursorRunes,
		SelectedAll:  vm.selectedAll,
		ForcePersist: vm.forcePersist,
		TargetID:     vm.targetID,
		TargetChip:   chip,
		Eval:         vm.eval,
		Mood:         vm.mood,
		Whisper:      whisper,
		IsError:      isErr,
		Executing:    vm.executing,
		StatusText:   vm.statusText,
		SelectedRow:  vm.selectedRow,
	}
}

func sanitizeSingleLine(s string) string {
	var b strings.Builder
	b.Grow(len(s))
	for _, r := range s {
		if r == '\r' || r == '\n' || r == '\t' {
			b.WriteByte(' ')
			continue
		}
		if unicode.IsControl(r) {
			continue
		}
		b.WriteRune(r)
	}
	return b.String()
}

func clampCursor(pos, maxLen int) int {
	if pos < 0 {
		return 0
	}
	if pos > maxLen {
		return maxLen
	}
	return pos
}

func errFromEval(eval pkgui.AskChilliEval) error {
	if eval.Error != "" {
		return errString(eval.Error)
	}
	return errString("nothing to execute")
}

type errString string

func (e errString) Error() string { return string(e) }
