package ui

import (
	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/container"
	"fyne.io/fyne/v2/theme"
)

// Alignment specifies the horizontal alignment.
type Alignment int

const (
	alignLeft Alignment = iota
	alignCenter
	alignRight
	alignOpposed
)

// SplitAlign is a namespace for the Alignment constants.
var SplitAlign = struct {
	Left    Alignment // AlignLeft left-align both widgets.
	Center  Alignment // AlignCenter center-align both widgets.
	Right   Alignment // AlignRight right-align both widgets.
	Opposed Alignment // AlignOpposed align the first widget to the left and the second widget to the right.
}{
	Left:    alignLeft,
	Center:  alignCenter,
	Right:   alignRight,
	Opposed: alignOpposed,
}

// FirstWidgetProportion represents the predefined split ratios.
type FirstWidgetProportion int

const (
	oneThird     FirstWidgetProportion = iota // 1/3 - 2/3
	oneFourth                                 // 1/4 - 3/4
	oneFifth                                  // 1/5 - 4/5
	twoFifths                                 // 2/5 - 3/5
	twoThirds                                 // 2/3 - 1/3
	threeFourths                              // 3/4 - 1/4
	fourFifths                                // 4/5 - 1/5
	threeFifths                               // 3/5 - 2/5
)

// SplitProportion is a namespace for the FirstWidgetProportion constants.  This is the key change.
var SplitProportion = struct {
	OneThird     FirstWidgetProportion // OneThird 1/3 - 2/3
	OneFourth    FirstWidgetProportion // OneFourth 1/4 - 3/4
	OneFifth     FirstWidgetProportion // OneFifth 1/5 - 4/5
	TwoFifths    FirstWidgetProportion // TwoFifths 2/5 - 3/5
	TwoThirds    FirstWidgetProportion // TwoThirds 2/3 - 1/3
	ThreeFourths FirstWidgetProportion // ThreeFourths 3/4 - 1/4
	FourFifths   FirstWidgetProportion // FourFifths 4/5 - 1/5
	ThreeFifths  FirstWidgetProportion // ThreeFifths 3/5 - 2/5
}{
	OneThird:     oneThird,
	OneFourth:    oneFourth,
	OneFifth:     oneFifth,
	TwoFifths:    twoFifths,
	TwoThirds:    twoThirds,
	ThreeFourths: threeFourths,
	FourFifths:   fourFifths,
	ThreeFifths:  threeFifths,
}

// splitLayout is our custom layout.
type splitLayout struct {
	widget1    fyne.CanvasObject
	widget2    fyne.CanvasObject
	proportion FirstWidgetProportion
	alignment  Alignment
}

// MinSize calculates the minimum size.
func (s *splitLayout) MinSize(objects []fyne.CanvasObject) fyne.Size {
	w1Size := s.widget1.MinSize()
	w2Size := s.widget2.MinSize()
	maxWidth := w1Size.Width + w2Size.Width
	maxHeight := fyne.Max(w1Size.Height, w2Size.Height)
	return fyne.NewSize(maxWidth, maxHeight)
}

// Layout arranges the widgets.
func (s *splitLayout) Layout(objects []fyne.CanvasObject, containerSize fyne.Size) {
	var widget1Width float32

	// Determine widget widths based on the FirstWidgetProportion.
	switch s.proportion {
	case oneThird: // Use the internal constants
		widget1Width = containerSize.Width / 3
	case oneFourth:
		widget1Width = containerSize.Width / 4
	case oneFifth:
		widget1Width = containerSize.Width / 5
	case twoFifths:
		widget1Width = containerSize.Width * 2 / 5
	case twoThirds:
		widget1Width = containerSize.Width * 2 / 3
	case threeFourths:
		widget1Width = containerSize.Width * 3 / 4
	case fourFifths:
		widget1Width = containerSize.Width * 4 / 5
	case threeFifths:
		widget1Width = containerSize.Width * 3 / 5
	}

	widget2Width := containerSize.Width - widget1Width

	s.widget1.Resize(fyne.NewSize(widget1Width, s.widget1.MinSize().Height))
	s.widget2.Resize(fyne.NewSize(widget2Width, s.widget2.MinSize().Height))

	// Calculate X positions based on alignment:
	var widget1X, widget2X float32
	switch s.alignment {
	case alignLeft:
		widget1X = 0
		widget2X = widget1Width
	case alignRight:
		widget1X = containerSize.Width - widget1Width - widget2Width
		widget2X = containerSize.Width - widget2Width
	case alignOpposed:
		widget1X = 0
		widget2X = containerSize.Width - widget2Width
	case alignCenter:
		widget1X = (containerSize.Width - widget1Width - widget2Width) / 2
		widget2X = widget1X + widget1Width
	}

	s.widget1.Move(fyne.NewPos(widget1X, 0))
	s.widget2.Move(fyne.NewPos(widget2X, 0))
}

// NewSplitRowWithAlignment creates a split row with specified alignment and proportion.
func NewSplitRowWithAlignment(widget1, widget2 fyne.CanvasObject, proportion FirstWidgetProportion, alignment Alignment) *fyne.Container {
	layout := &splitLayout{
		widget1:    widget1,
		widget2:    widget2,
		proportion: proportion,
		alignment:  alignment,
	}
	return container.New(layout, widget1, widget2)
}

// NewSplitRow creates a split row with default (left) alignment.
func NewSplitRow(widget1, widget2 fyne.CanvasObject, proportion FirstWidgetProportion) *fyne.Container {
	return NewSplitRowWithAlignment(widget1, widget2, proportion, alignLeft)
}

func isEffectivelyVisible(obj fyne.CanvasObject) bool {
	if obj == nil || !obj.Visible() {
		return false
	}
	if c, ok := obj.(*fyne.Container); ok {
		for _, child := range c.Objects {
			if isEffectivelyVisible(child) {
				return true
			}
		}
		return false
	}
	return true
}

type tabularRowEntry struct {
	lead fyne.CanvasObject
	cols []fyne.CanvasObject
}

// tabularRowGroup synchronizes trailing action-column widths across sibling rows
// (query lists and curated collection sections) so checkboxes and buttons stay
// vertically aligned regardless of per-row badge text length.
type tabularRowGroup struct {
	rows         []tabularRowEntry
	colMinWidth  map[int]float32
	onRefresh    func()
	cachedWidths []float32
	cachedTextSz float32
	dirty        bool
}

func newTabularRowGroup(colMinWidth map[int]float32, onRefresh func()) *tabularRowGroup {
	copied := make(map[int]float32, len(colMinWidth))
	for k, v := range colMinWidth {
		copied[k] = v
	}
	return &tabularRowGroup{
		colMinWidth: copied,
		onRefresh:   onRefresh,
		dirty:       true,
	}
}

func (g *tabularRowGroup) invalidate() {
	if g != nil {
		g.dirty = true
	}
}

func (g *tabularRowGroup) setColMinWidth(col int, minW float32) {
	if g.colMinWidth == nil {
		g.colMinWidth = make(map[int]float32)
	}
	if minW > g.colMinWidth[col] {
		g.colMinWidth[col] = minW
		g.dirty = true
	}
}

func (g *tabularRowGroup) refresh() {
	if g == nil {
		return
	}
	g.dirty = true
	if g.onRefresh != nil {
		g.onRefresh()
	}
}

func (g *tabularRowGroup) addRow(lead fyne.CanvasObject, cols ...fyne.CanvasObject) *fyne.Container {
	idx := len(g.rows)
	copiedCols := append([]fyne.CanvasObject(nil), cols...)
	g.rows = append(g.rows, tabularRowEntry{
		lead: lead,
		cols: copiedCols,
	})
	g.dirty = true

	objs := make([]fyne.CanvasObject, 0, 1+len(copiedCols))
	if lead != nil {
		objs = append(objs, lead)
	}
	for _, col := range copiedCols {
		if col != nil {
			objs = append(objs, col)
		}
	}
	return container.New(&tabularRowLayout{group: g, rowIdx: idx}, objs...)
}

func (g *tabularRowGroup) colWidths() []float32 {
	textSz := theme.TextSize()
	if !g.dirty && g.cachedTextSz == textSz {
		return g.cachedWidths
	}

	maxCols := 0
	for _, r := range g.rows {
		if len(r.cols) > maxCols {
			maxCols = len(r.cols)
		}
	}
	if maxCols == 0 {
		g.cachedWidths = nil
		g.cachedTextSz = textSz
		g.dirty = false
		return nil
	}

	widths := make([]float32, maxCols)
	for c := 0; c < maxCols; c++ {
		anyVisible := false
		maxW := g.colMinWidth[c]
		for _, r := range g.rows {
			if c >= len(r.cols) || !isEffectivelyVisible(r.cols[c]) {
				continue
			}
			anyVisible = true
			if w := r.cols[c].MinSize().Width; w > maxW {
				maxW = w
			}
		}
		if anyVisible {
			widths[c] = maxW
		}
	}
	g.cachedWidths = widths
	g.cachedTextSz = textSz
	g.dirty = false
	return widths
}

type tabularRowLayout struct {
	group  *tabularRowGroup
	rowIdx int
}

func (l *tabularRowLayout) entry() tabularRowEntry {
	if l.group == nil || l.rowIdx < 0 || l.rowIdx >= len(l.group.rows) {
		return tabularRowEntry{}
	}
	return l.group.rows[l.rowIdx]
}

func (l *tabularRowLayout) MinSize(_ []fyne.CanvasObject) fyne.Size {
	r := l.entry()
	pad := theme.Padding()

	leadMin := fyne.NewSize(0, 0)
	hasLead := r.lead != nil && isEffectivelyVisible(r.lead)
	if hasLead {
		leadMin = r.lead.MinSize()
	}

	maxH := leadMin.Height
	widths := l.group.colWidths()
	trailingW := float32(0)
	visibleCols := 0
	for c, cw := range widths {
		if cw > 0 {
			if visibleCols > 0 {
				trailingW += pad
			}
			trailingW += cw
			visibleCols++
		}
		if c < len(r.cols) && isEffectivelyVisible(r.cols[c]) {
			if h := r.cols[c].MinSize().Height; h > maxH {
				maxH = h
			}
		}
	}

	totalW := leadMin.Width
	if trailingW > 0 {
		if hasLead {
			totalW += pad + trailingW
		} else {
			totalW = trailingW
		}
	}
	return fyne.NewSize(totalW, maxH)
}

func (l *tabularRowLayout) Layout(_ []fyne.CanvasObject, containerSize fyne.Size) {
	r := l.entry()
	pad := theme.Padding()
	widths := l.group.colWidths()

	rightCursor := containerSize.Width
	anyTrailing := false
	for c := len(widths) - 1; c >= 0; c-- {
		cw := widths[c]
		if cw <= 0 {
			continue
		}
		if anyTrailing {
			rightCursor -= pad
		}
		colX := rightCursor - cw
		if c < len(r.cols) && isEffectivelyVisible(r.cols[c]) {
			obj := r.cols[c]
			objH := obj.MinSize().Height
			if objH > containerSize.Height {
				objH = containerSize.Height
			}
			objY := (containerSize.Height - objH) / 2
			obj.Resize(fyne.NewSize(cw, objH))
			obj.Move(fyne.NewPos(colX, objY))
		}
		rightCursor = colX
		anyTrailing = true
	}

	if r.lead != nil && isEffectivelyVisible(r.lead) {
		leadW := rightCursor
		if anyTrailing {
			leadW -= pad
		}
		if leadW < 0 {
			leadW = 0
		}
		leadH := r.lead.MinSize().Height
		if leadH > containerSize.Height {
			leadH = containerSize.Height
		}
		leadY := (containerSize.Height - leadH) / 2
		r.lead.Resize(fyne.NewSize(leadW, leadH))
		r.lead.Move(fyne.NewPos(0, leadY))
	}
}
