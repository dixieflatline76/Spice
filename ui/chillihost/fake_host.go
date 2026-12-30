package chillihost

import (
	"image"
	"sync"
)

// FakeHost is a thread-safe in-memory OverlayHost used automatically under `go test`
// so overlay controller tests exercise full rendering, hit-testing, clipboard, and input
// flows hermetically without spawning OS desktop windows.
type FakeHost struct {
	mu          sync.Mutex
	Started     bool
	Visible     bool
	Closed      bool
	Clipboard   string
	LastCursor  CursorKind
	ShowCalls   int
	UpdateCalls int
	HideCalls   int
	LastPixW    int
	LastPixH    int
	Callbacks   EventCallbacks
}

func NewFakeHost() *FakeHost {
	return &FakeHost{}
}

func (f *FakeHost) Start(cb EventCallbacks) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.Started = true
	f.Callbacks = cb
	return nil
}

func (f *FakeHost) Show(_ image.Rectangle, render RenderForScaleFunc) error {
	var pw, ph int
	if render != nil {
		_, pw, ph, _, _ = render(1.25)
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	f.Visible = true
	f.ShowCalls++
	f.LastPixW = pw
	f.LastPixH = ph
	return nil
}

func (f *FakeHost) Update(_ image.Rectangle, render RenderForScaleFunc) error {
	var pw, ph int
	if render != nil {
		_, pw, ph, _, _ = render(1.25)
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	f.UpdateCalls++
	f.LastPixW = pw
	f.LastPixH = ph
	return nil
}

func (f *FakeHost) Hide() error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.Visible = false
	f.HideCalls++
	return nil
}

func (f *FakeHost) SetCursorKind(kind CursorKind) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.LastCursor = kind
}

func (f *FakeHost) ReadClipboard() string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.Clipboard
}

func (f *FakeHost) WriteClipboard(text string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.Clipboard = text
}

func (f *FakeHost) Close() error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.Closed = true
	f.Visible = false
	return nil
}
