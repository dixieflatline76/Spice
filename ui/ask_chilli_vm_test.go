package ui

import (
	"context"
	"errors"
	"strings"
	"sync"
	"testing"
	"time"

	pkgui "github.com/dixieflatline76/Spice/v3/pkg/ui"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func makeStubAskChilliEvaluator() func(input string, forcePersist bool, targetID int) pkgui.AskChilliEval {
	return func(input string, forcePersist bool, _ int) pkgui.AskChilliEval {
		low := strings.ToLower(strings.TrimSpace(input))
		switch low {
		case "what can you do?":
			return pkgui.AskChilliEval{
				Mood:    pkgui.AskChilliMoodAha,
				Whisper: "Read-only guide",
				Answer: &pkgui.AskChilliAnswerCard{
					Heading: "Hi! I'm Chilli",
					Rows: []pkgui.AskChilliAnswerRow{
						{Badge: "ART", Title: "Monet water lilies", FillPrompt: "Monet water lilies on my ultrawide"},
						{Badge: "INFO", Title: "Who painted this?", FillPrompt: "who painted this?"},
					},
				},
			}
		case "status":
			return pkgui.AskChilliEval{
				Mood:    pkgui.AskChilliMoodAha,
				Whisper: "Live status",
				Answer: &pkgui.AskChilliAnswerCard{
					Heading: "Live Spice Wallpaper Status",
					Rows:    []pkgui.AskChilliAnswerRow{{Badge: "PLAY", Title: "Every 15 min"}},
				},
			}
		case "who painted this?":
			return pkgui.AskChilliEval{
				Mood:    pkgui.AskChilliMoodAha,
				Whisper: "Live screen info",
				Answer: &pkgui.AskChilliAnswerCard{
					Heading: "Display 1",
					Rows: []pkgui.AskChilliAnswerRow{
						{Badge: "NOW", Title: "Water Lilies", OpenDisplay: 1, PrimaryCTA: "Open Source"},
					},
				},
			}
		case "monet on display 9":
			return pkgui.AskChilliEval{
				Mood:    pkgui.AskChilliMoodConfused,
				Whisper: "Display 9 is not connected",
				Error:   "Display 9 is not connected",
			}
		case "next wallpaper":
			return pkgui.AskChilliEval{
				Mood:       pkgui.AskChilliMoodAha,
				Whisper:    "Command · Next Wallpaper",
				Executable: true,
				Plan:       "next",
			}
		default:
			actionTag := "show"
			if forcePersist {
				actionTag = "add"
			}
			return pkgui.AskChilliEval{
				Mood:            pkgui.AskChilliMoodAha,
				Whisper:         actionTag + ":" + input,
				Executable:      true,
				NeedsRefinement: true,
				Plan:            actionTag + ":" + input,
			}
		}
	}
}

func TestAskChilliVM_StateMachineDebounceSubmitAndEscape(t *testing.T) {
	var mu sync.Mutex
	var snapshots []askChilliViewSnapshot
	hiddenCh := make(chan struct{}, 8)

	vm := newAskChilliVM(30*time.Millisecond, func(snap askChilliViewSnapshot) {
		mu.Lock()
		snapshots = append(snapshots, snap)
		mu.Unlock()
	}, func() {
		select {
		case hiddenCh <- struct{}{}:
		default:
		}
	})
	defer vm.Close()

	assert.Equal(t, -1, firstInteractiveDrawerRow(nil))
	defaultVM := newAskChilliVM(0, nil, nil)
	assert.Equal(t, defaultAskChilliDebounce, defaultVM.debounceDelay)
	defaultVM.Close()

	refinedCh := make(chan string, 2)
	execStarted := make(chan struct{}, 4)
	execRelease := make(chan error, 4)
	openedDispCh := make(chan int, 2)

	spec := pkgui.AskChilliPopupSpec{
		DefaultMonitorID: -1,
		IdleWhisper:      "Custom idle whisper",
		Displays: []pkgui.AskChilliDisplayTarget{
			{MonitorID: 0, DisplayNumber: 1},
			{MonitorID: 1, DisplayNumber: 2},
		},
		EvaluateFast: makeStubAskChilliEvaluator(),
		RefineSemantic: func(_ context.Context, eval pkgui.AskChilliEval, _ int) pkgui.AskChilliEval {
			if eval.Error != "" || !eval.NeedsRefinement {
				return eval
			}
			updated := eval
			updated.NeedsRefinement = false
			updated.Mood = pkgui.AskChilliMoodAha
			updated.Whisper = "refined:" + eval.Whisper
			if s, ok := eval.Plan.(string); ok {
				select {
				case refinedCh <- s:
				default:
				}
			}
			return updated
		},
		Execute: func(ctx context.Context, _ pkgui.AskChilliEval) (string, error) {
			execStarted <- struct{}{}
			select {
			case err := <-execRelease:
				if err != nil {
					return "", err
				}
				return "Done", nil
			case <-ctx.Done():
				return "", ctx.Err()
			}
		},
		OpenDisplayURL: func(ctx context.Context, dispNum int) (string, error) {
			openedDispCh <- dispNum
			execStarted <- struct{}{}
			select {
			case err := <-execRelease:
				if err != nil {
					return "", err
				}
				return "Opened source", nil
			case <-ctx.Done():
				return "", ctx.Err()
			}
		},
	}

	vm.Reset(spec)
	assert.Equal(t, pkgui.AskChilliMoodIdle, vm.Snapshot().Mood)
	assert.Equal(t, "ALL", vm.Snapshot().TargetChip)
	assert.Equal(t, "Custom idle whisper", vm.Snapshot().Whisper)

	// 1. Rich text buffer editing: InsertText, MoveCursor, Backspace (char & word), DeleteForward, SelectAll, CutAll.
	vm.InsertText("")
	vm.Backspace(false)
	vm.DeleteForward()
	vm.SelectAll()
	assert.Equal(t, "", vm.CutAll())

	vm.InsertText("monet\nwater   lilies")
	assert.Equal(t, "monet water   lilies", vm.Snapshot().Input)
	vm.MoveCursor(-1, false)
	vm.Backspace(false)
	vm.DeleteForward()
	assert.Equal(t, "monet water   lili", vm.Snapshot().Input)
	vm.MoveCursor(0, false)
	vm.Backspace(true)
	assert.Equal(t, "monet water   ", vm.Snapshot().Input)
	vm.MoveCursor(-1, true)
	assert.Equal(t, 0, vm.Snapshot().CursorRunes)
	vm.Backspace(false)
	vm.MoveCursor(1, true)
	vm.DeleteForward()
	vm.SelectAll()
	assert.True(t, vm.Snapshot().SelectedAll)
	vm.MoveCursor(-1, false)
	assert.Equal(t, 0, vm.Snapshot().CursorRunes)
	vm.SelectAll()
	vm.MoveCursor(1, false)
	vm.SelectAll()
	vm.InsertText("cyber")
	assert.Equal(t, "cyber", vm.Snapshot().Input)
	vm.SelectAll()
	vm.Backspace(false)
	assert.Empty(t, vm.Snapshot().Input)
	vm.InsertText("abc")
	vm.SelectAll()
	vm.DeleteForward()
	assert.Empty(t, vm.Snapshot().Input)
	vm.InsertText("cut me")
	assert.Equal(t, "cut me", vm.CutAll())
	assert.Empty(t, vm.Snapshot().Input)

	// 2. Tab target cycling (ALL -> #1 -> #2 -> ALL and reverse).
	vm.CycleTarget(false)
	assert.Equal(t, "#1", vm.Snapshot().TargetChip)
	vm.CycleTarget(false)
	assert.Equal(t, "#2", vm.Snapshot().TargetChip)
	vm.CycleTarget(true)
	assert.Equal(t, "#1", vm.Snapshot().TargetChip)
	vm.CycleTarget(true)
	assert.Equal(t, "ALL", vm.Snapshot().TargetChip)

	// 3. Help drawer ("what can you do?") 2-step Enter UX & arrow navigation
	vm.MoveDrawerSelection(1)
	vm.OnTextChanged("what can you do?")
	require.NotNil(t, vm.Snapshot().Eval.Answer)
	assert.Equal(t, -1, vm.Snapshot().SelectedRow)
	vm.Submit() // First Enter highlights row 0 while keeping question open
	assert.Equal(t, "what can you do?", vm.Snapshot().Input)
	assert.Equal(t, 0, vm.Snapshot().SelectedRow)

	vm.mu.Lock()
	vm.selectedRow = -1
	vm.mu.Unlock()
	vm.MoveDrawerSelection(-1)
	vm.mu.Lock()
	vm.selectedRow = -1
	vm.mu.Unlock()
	vm.MoveDrawerSelection(1)
	assert.Equal(t, 0, vm.Snapshot().SelectedRow)
	vm.MoveDrawerSelection(1)
	assert.Equal(t, 1, vm.Snapshot().SelectedRow)
	vm.MoveDrawerSelection(-1)
	assert.Equal(t, 0, vm.Snapshot().SelectedRow)
	vm.finishReadOnlyPromotion(0, pkgui.AskChilliEval{}) // stale seq drop
	vm.Submit()                                          // Second Enter activates highlighted row 0 FillPrompt
	assert.Contains(t, vm.Snapshot().Input, "Monet water lilies")

	// Status read-only card Submit & ActivateDrawerRow are safe no-ops
	vm.OnTextChanged("status")
	require.NotNil(t, vm.Snapshot().Eval.Answer)
	vm.Submit()
	vm.ActivateDrawerRow(0)
	assert.False(t, vm.Snapshot().Executing)

	// Inspect drawer: first Enter highlights Row 0; second Enter calls OpenDisplayURL(1)!
	vm.OnTextChanged("who painted this?")
	require.NotNil(t, vm.Snapshot().Eval.Answer)
	assert.Equal(t, -1, vm.Snapshot().SelectedRow)
	vm.Submit()
	assert.Equal(t, 0, vm.Snapshot().SelectedRow)
	assert.False(t, vm.Snapshot().Executing)
	vm.Submit()
	assert.Equal(t, 1, <-openedDispCh)
	<-execStarted
	execRelease <- nil
	<-hiddenCh

	// 4. Stage-1 -> debounced Stage-2 refinement + TogglePersist + in-flight guards + Escape cancel + OutsideClick.
	vm.Reset(spec)
	vm.OnTextChanged("edward hopper")
	assert.Equal(t, pkgui.AskChilliMoodThinking, vm.Snapshot().Mood)
	vm.OnTextChanged("edward hopper nighthawks")

	select {
	case got := <-refinedCh:
		assert.Equal(t, "show:edward hopper nighthawks", got)
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for debounced Stage-2 refinement")
	}

	require.Eventually(t, func() bool {
		s := vm.Snapshot()
		return s.Mood == pkgui.AskChilliMoodAha && strings.HasPrefix(s.Whisper, "refined:")
	}, 2*time.Second, 10*time.Millisecond)

	vm.TogglePersist()
	assert.True(t, vm.Snapshot().ForcePersist)
	assert.Equal(t, "add:edward hopper nighthawks", vm.Snapshot().Eval.Plan)

	vm.Submit()
	<-execStarted
	assert.True(t, vm.Snapshot().Executing)
	vm.Submit()
	vm.OnTextChanged("ignored")
	vm.InsertText("x")
	vm.Backspace(false)
	vm.DeleteForward()
	assert.Empty(t, vm.CutAll())
	vm.CycleTarget(false)
	vm.ActivateDrawerRow(0)
	vm.TogglePersist()

	vm.HandleOutsideClick()
	<-hiddenCh
	assert.True(t, vm.Snapshot().Executing)

	vm.HandleEscape()
	assert.False(t, vm.Snapshot().Executing)
	assert.Equal(t, pkgui.AskChilliMoodAha, vm.Snapshot().Mood)

	vm.HandleOutsideClick()
	<-hiddenCh
	assert.Empty(t, vm.Snapshot().Input)

	// 5. Execution error transitions to AskChilliMoodConfused and keeps popup open.
	vm.OnTextChanged("cyberpunk 2077")
	vm.Submit()
	<-execStarted
	execRelease <- errors.New("no matching wallpaper found")
	require.Eventually(t, func() bool {
		s := vm.Snapshot()
		return !s.Executing && s.Mood == pkgui.AskChilliMoodConfused && s.IsError
	}, 2*time.Second, 10*time.Millisecond)

	// 6. Idle Escape, empty submit, invalid plan, nil OpenDisplayURL, and Stage-2 read-only promotion.
	vm.OnTextChanged("")
	vm.Submit()
	vm.OnTextChanged("monet on display 9")
	vm.Submit()
	assert.Equal(t, pkgui.AskChilliMoodConfused, vm.Snapshot().Mood)
	vm.HandleEscape()
	<-hiddenCh

	noOpenSpec := spec
	noOpenSpec.OpenDisplayURL = nil
	noOpenSpec.IdleWhisper = ""
	vm.Reset(noOpenSpec)
	assert.NotEmpty(t, vm.Snapshot().Whisper)
	vm.OnTextChanged("who painted this?")
	vm.ActivateDrawerRow(0)
	assert.False(t, vm.Snapshot().Executing)

	roPromoteSpec := spec
	roPromoteSpec.RefineSemantic = func(_ context.Context, _ pkgui.AskChilliEval, _ int) pkgui.AskChilliEval {
		return spec.EvaluateFast("what can you do?", false, -1)
	}
	vm.Reset(roPromoteSpec)
	vm.OnTextChanged("show capabilities overview")
	vm.Submit()
	require.Eventually(t, func() bool {
		s := vm.Snapshot()
		return !s.Executing && s.Mood == pkgui.AskChilliMoodAha && s.Eval.Answer != nil
	}, 2*time.Second, 10*time.Millisecond)

	failSpec := spec
	failSpec.RefineSemantic = func(_ context.Context, eval pkgui.AskChilliEval, _ int) pkgui.AskChilliEval {
		eval.Executable = false
		eval.Error = "refinement rejected"
		eval.Mood = pkgui.AskChilliMoodConfused
		return eval
	}
	vm.Reset(failSpec)
	vm.OnTextChanged("ambiguous phrase")
	vm.Submit()
	require.Eventually(t, func() bool {
		s := vm.Snapshot()
		return !s.Executing && s.Mood == pkgui.AskChilliMoodConfused && s.StatusText == "refinement rejected"
	}, 2*time.Second, 10*time.Millisecond)

	assert.Equal(t, "nothing to execute", errFromEval(pkgui.AskChilliEval{}).Error())
	assert.Equal(t, 0, clampCursor(-5, 3))
	assert.Equal(t, 3, clampCursor(9, 3))
	assert.Equal(t, "a b", sanitizeSingleLine("a\tb\x00"))

	noExecSpec := spec
	noExecSpec.Execute = nil
	vm.Reset(noExecSpec)
	vm.OnTextChanged("next wallpaper")
	vm.Submit()
	assert.False(t, vm.Snapshot().Executing)

	semEntered := make(chan struct{}, 1)
	semCanceled := make(chan struct{}, 1)
	slowSpec := spec
	slowSpec.RefineSemantic = func(ctx context.Context, eval pkgui.AskChilliEval, _ int) pkgui.AskChilliEval {
		select {
		case semEntered <- struct{}{}:
		default:
		}
		<-ctx.Done()
		select {
		case semCanceled <- struct{}{}:
		default:
		}
		return eval
	}
	vm.Reset(slowSpec)
	vm.OnTextChanged("edward hopper")
	<-semEntered
	vm.OnTextChanged("next wallpaper")
	<-semCanceled
	vm.runSemanticRefinement(0, pkgui.AskChilliEval{}, -1, slowSpec.RefineSemantic)
}
