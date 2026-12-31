package ui

import (
	"context"
	"errors"
	"sync/atomic"
	"testing"
	"time"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/test"
	"fyne.io/fyne/v2/widget"
	"github.com/dixieflatline76/Spice/v3/pkg/i18n"
	"github.com/dixieflatline76/Spice/v3/pkg/ui/schema"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func collectButtons(obj fyne.CanvasObject) []*widget.Button {
	var out []*widget.Button
	var walk func(o fyne.CanvasObject)
	walk = func(o fyne.CanvasObject) {
		if o == nil {
			return
		}
		if b, ok := o.(*widget.Button); ok {
			out = append(out, b)
			return
		}
		if c, ok := o.(*fyne.Container); ok {
			for _, child := range c.Objects {
				walk(child)
			}
		}
	}
	walk(obj)
	return out
}

func waitCtxDone(t *testing.T, ctxCh <-chan context.Context) {
	t.Helper()
	select {
	case ctx := <-ctxCh:
		select {
		case <-ctx.Done():
		case <-time.After(3 * time.Second):
			t.Fatal("timed out waiting for goroutine defer cancel()")
		}
	case <-time.After(3 * time.Second):
		t.Fatal("timed out waiting for goroutine context")
	}
}

func TestRenderOAuthPickerInline_LifecycleAndCancellation(t *testing.T) {
	app := test.NewApp()
	defer test.NewApp()
	win := app.NewWindow("OAuthPrefs")
	smIface := NewSettingsManager(win)
	sm := smIface.(*SettingsManager)

	var authorized atomic.Bool

	authStarted := make(chan struct{})
	authCancelReturned := make(chan struct{})
	var authAttempt atomic.Int32
	authCtxCh := make(chan context.Context, 1)

	pickerStarted := make(chan struct{})
	pickerCancelReturned := make(chan struct{})
	var pickerAttempt atomic.Int32
	pickerCtxCh := make(chan context.Context, 1)

	savedCh := make(chan string, 1)
	canceledColCh := make(chan string, 1)

	panel := schema.PanelSchema{
		Sections: []schema.SectionSchema{
			{
				Title: "Google Photos",
				Items: []schema.ItemSchema{
					schema.OAuthPickerItem{
						Name:  "gphotos_oauth",
						Label: "Google Photos",
						CheckAuthStatus: func() (bool, bool) {
							return authorized.Load(), false
						},
						OnAuthorizeContext: func(ctx context.Context) error {
							n := authAttempt.Add(1)
							switch n {
							case 1:
								close(authStarted)
								<-ctx.Done()
								defer close(authCancelReturned)
								return ctx.Err()
							case 2:
								authCtxCh <- ctx
								return errors.New("network failure")
							default:
								authorized.Store(true)
								authCtxCh <- ctx
								return nil
							}
						},
						OnDisconnect: func() error {
							authorized.Store(false)
							return errors.New("revoke warning")
						},
						OnLaunchPicker: func(ctx context.Context, updateStatus func(string)) (int, string, error) {
							n := pickerAttempt.Add(1)
							switch n {
							case 1:
								updateStatus("Waiting...")
								pickerCtxCh <- ctx
								return 0, "", errors.New("picker error")
							case 2:
								pickerCtxCh <- ctx
								return 0, "empty", nil
							case 3, 4:
								pickerCtxCh <- ctx
								return 4, "col-guid-1", nil
							default:
								close(pickerStarted)
								<-ctx.Done()
								defer close(pickerCancelReturned)
								return 0, "", ctx.Err()
							}
						},
						OnSaveCollection: func(guid, desc string, active bool) error {
							savedCh <- guid
							return nil
						},
						OnCancelCollection: func(guid string) {
							canceledColCh <- guid
						},
					},
				},
			},
		},
	}

	rendered := sm.RenderSchema(panel)
	require.NotNil(t, rendered)
	win.SetContent(rendered)

	btns := collectButtons(sm.allWidgets["gphotos_oauth"])
	require.Len(t, btns, 4) // connectBtn, authCancelBtn, addBtn, cancelBtn
	connectBtn, authCancelBtn, addBtn, pickerCancelBtn := btns[0], btns[1], btns[2], btns[3]

	// Unauthenticated addBtn guard
	addBtn.OnTapped()

	// 1. Start authorization and cancel mid-flight (zero background widget touches on Canceled)
	connectBtn.OnTapped()
	select {
	case <-authStarted:
	case <-time.After(3 * time.Second):
		t.Fatal("timed out waiting for auth start")
	}
	authCancelBtn.OnTapped()
	select {
	case <-authCancelReturned:
	case <-time.After(3 * time.Second):
		t.Fatal("timed out waiting for cancelled auth return")
	}

	// 2. Authorization error path (defer cancel() closes ctx after fyne.Do finishes)
	connectBtn.OnTapped()
	waitCtxDone(t, authCtxCh)

	// 3. Successful authorization path (defer cancel() closes ctx after fyne.Do finishes)
	connectBtn.OnTapped()
	waitCtxDone(t, authCtxCh)
	assert.Equal(t, i18n.T("Disconnect Authorisation"), connectBtn.Text)

	// 4. Picker error + zero-items paths
	addBtn.OnTapped()
	waitCtxDone(t, pickerCtxCh)

	addBtn.OnTapped()
	waitCtxDone(t, pickerCtxCh)

	// 5. Picker success -> Save Collection dialog -> tap Save
	addBtn.OnTapped()
	waitCtxDone(t, pickerCtxCh)

	overlays := win.Canvas().Overlays().List()
	if len(overlays) > 0 {
		if saveBtn := findButtonByText(overlays[len(overlays)-1], i18n.T("Save")); saveBtn != nil {
			test.Tap(saveBtn)
			select {
			case got := <-savedCh:
				assert.Equal(t, "col-guid-1", got)
			case <-time.After(time.Second):
				t.Fatal("expected OnSaveCollection")
			}
		}
	}

	// 6. Picker success -> Save Collection dialog -> tap Cancel
	addBtn.OnTapped()
	waitCtxDone(t, pickerCtxCh)
	overlays = win.Canvas().Overlays().List()
	if len(overlays) > 0 {
		if cancelDlgBtn := findButtonByText(overlays[len(overlays)-1], i18n.T("Cancel")); cancelDlgBtn != nil {
			test.Tap(cancelDlgBtn)
			select {
			case got := <-canceledColCh:
				assert.Equal(t, "col-guid-1", got)
			case <-time.After(time.Second):
				t.Fatal("expected OnCancelCollection")
			}
		}
	}

	// 7. Picker start + cancel mid-flight
	addBtn.OnTapped()
	select {
	case <-pickerStarted:
	case <-time.After(3 * time.Second):
		t.Fatal("timed out waiting for picker start")
	}
	pickerCancelBtn.OnTapped()
	select {
	case <-pickerCancelReturned:
	case <-time.After(3 * time.Second):
		t.Fatal("timed out waiting for cancelled picker return")
	}

	// 8. Disconnect
	connectBtn.OnTapped()
	assert.False(t, authorized.Load())
}
