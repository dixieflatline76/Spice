package schema

import (
	"context"
	"net/url"
	"time"
)

// ItemSchema is the common interface for all declarative UI elements.
type ItemSchema interface {
	isItemSchema() // Private marker method to ensure only our types implement the interface
}

// ButtonStyle represents the visual priority of a button in a pure Go way.
type ButtonStyle string

const (
	ButtonStyleDefault ButtonStyle = "default"
	ButtonStylePrimary ButtonStyle = "primary"
	ButtonStyleDanger  ButtonStyle = "danger"
	ButtonStyleSuccess ButtonStyle = "success"
)

// Importance defines the visual weight of a UI element.
type Importance string

const (
	ImportanceHigh    Importance = "high"
	ImportanceMedium  Importance = "medium"
	ImportanceLow     Importance = "low"
	ImportanceSuccess Importance = "success"
	ImportanceDanger  Importance = "danger"
)

// PanelSchema is the root of the declarative UI definition.
type PanelSchema struct {
	Sections []SectionSchema
}

// SectionSchema represents a logical grouping of settings.
type SectionSchema struct {
	ID          string // Unique identifier for this section (e.g., "met", "aic")
	Title       string
	Description string
	Compact     bool // If true, rendering will use high-density layouts
	Items       []ItemSchema
}

// BoolItem represents a checkbox/toggle.
type BoolItem struct {
	Name         string
	Label        string
	Help         string
	ActionText   string // Optional: Hyperlink text to display next to the checkbox
	ActionFunc   func() // Optional: Function to execute when the hyperlink is clicked
	InitialValue bool
	OnChanged    func(bool)
	ApplyFunc    func(bool)
	NeedsRefresh bool
	EnabledIf    func() bool
	VisibleIf    func() bool
}

func (BoolItem) isItemSchema() {}

// TextItem represents a text entry field.
type TextItem struct {
	Name               string
	Label              string
	Help               string
	InitialValue       string
	PlaceHolder        string
	IsPassword         bool
	DisplayStatus      bool
	IsNumeric          bool
	ValidationDebounce time.Duration
	Validator          func(string) error // Pure Go validator
	PostValidateCheck  func(string) error
	OnChanged          func(string)
	ApplyFunc          func(string)
	NeedsRefresh       bool
	SkipApply          bool // When true, changes won't register with the Apply button (e.g. verify-first fields)
	EnabledIf          func() bool
	VisibleIf          func() bool
}

func (TextItem) isItemSchema() {}

// SelectItem represents a dropdown/select field.
type SelectItem struct {
	Name         string
	Label        string
	Help         string
	Options      []string
	InitialValue interface{}
	OnChanged    func(string, interface{})
	ApplyFunc    func(interface{})
	NeedsRefresh bool
	EnabledIf    func() bool
	VisibleIf    func() bool
}

func (SelectItem) isItemSchema() {}

// SliderItem represents a slider control for numeric values.
type SliderItem struct {
	Name         string
	Label        string
	Help         string
	Min          float64
	Max          float64
	Step         float64
	InitialValue float64
	Format       string // e.g. "%.0f%%"
	OnChanged    func(float64)
	ApplyFunc    func(float64)
	NeedsRefresh bool
	EnabledIf    func() bool
	VisibleIf    func() bool
}

func (SliderItem) isItemSchema() {}

// AsyncButtonItem represents a button that performs a background task.
type AsyncButtonItem struct {
	Name            string
	ButtonText      string
	LoadingText     string
	Style           ButtonStyle
	TargetStatusKey string
	OnPressed       func() error
	OnCompleted     func(error)
	NeedsRefresh    bool
	IconName        string
	EnabledIf       func() bool
	VisibleIf       func() bool
}

func (AsyncButtonItem) isItemSchema() {}

// ConfirmButtonItem represents a button that requires confirmation before execution.
type ConfirmButtonItem struct {
	Name           string
	Label          string
	Help           string
	ButtonText     string
	ConfirmTitle   string
	ConfirmMessage string
	Importance     Importance
	OnPressed      func()
	IconName       string
	EnabledIf      func() bool
	VisibleIf      func() bool
}

func (ConfirmButtonItem) isItemSchema() {}

// ButtonItem represents a standard action button.
type ButtonItem struct {
	Name       string
	Label      string
	Help       string
	ButtonText string
	Importance Importance
	OnPressed  func()
	IconName   string
	EnabledIf  func() bool
	VisibleIf  func() bool
}

func (ButtonItem) isItemSchema() {}

// HyperlinkItem represents a clickable URL.
type HyperlinkItem struct {
	ID   string
	Text string
	URL  string
}

func (HyperlinkItem) isItemSchema() {}

// LabelItem represents static text or a sub-title.
type LabelItem struct {
	ID         string
	Text       string
	IsTitle    bool
	Importance Importance // Low importance maps to muted description style
}

func (LabelItem) isItemSchema() {}

// OAuthPickerItem defines the contract for complex OAuth sessions and picker workflows.
type OAuthPickerItem struct {
	Name  string
	Label string
	Help  string

	// Pure Domain Core Logic
	CheckAuthStatus    func() (isAuth bool, isExpired bool)
	OnAuthorize        func() error
	OnAuthorizeContext func(ctx context.Context) error
	OnDisconnect       func() error

	// Async Polling & Download (Takes a pure string callback for UI stream updates)
	OnLaunchPicker func(ctx context.Context, updateStatus func(string)) (itemCount int, guid string, err error)

	// Collection Persistence Hooks
	OnSaveCollection   func(guid string, description string, active bool) error
	OnCancelCollection func(guid string)
}

func (OAuthPickerItem) isItemSchema() {}

// FolderPickerItem represents a button that launches a directory selection dialog.
type FolderPickerItem struct {
	Name       string
	Label      string
	Help       string
	ButtonText string
	// OnFolderSelected is called when a folder is picked.
	// It should add the query (inactive) and return its ID.
	OnFolderSelected func(path string) (string, error)
	// EnableQuery activates a query by its ID when Apply is clicked.
	EnableQuery func(id string) error
	EnabledIf   func() bool
	VisibleIf   func() bool
}

func (FolderPickerItem) isItemSchema() {}

// AppPickerItem represents a button that launches a native application/executable selection dialog
// and displays a list of selected applications where each entry has its own Delete button.
// Additions and removals are staged in the UI and persisted only when ApplyFunc is invoked via Apply Changes.
type AppPickerItem struct {
	Name         string
	Label        string
	Help         string
	ButtonText   string
	InitialValue []string
	ApplyFunc    func([]string)
	EnabledIf    func() bool
	VisibleIf    func() bool
}

func (AppPickerItem) isItemSchema() {}

// DisplayOption represents a selectable physical monitor (connected or previously known)
// for per-query display targeting.
type DisplayOption struct {
	ID        string // Stable monitor key (Monitor.DeviceKey())
	Label     string // Compact badge label, e.g. "Display 1"
	Detail    string // Detailed modal checkbox label, e.g. "Display 1 (U34G2G1) (3440x1440, Primary)"
	Connected bool   // True if currently plugged in; false if remembered from KnownMonitors
}

// DisplayTargetItem represents a compact button + modal dialog for assigning
// a source/collection to All Displays or specific monitors, staged via Apply Changes.
type DisplayTargetItem struct {
	Name         string
	SourceTitle  string
	InitialValue []string
	GetDisplays  func() []DisplayOption
	ApplyFunc    func([]string)
	NeedsRefresh bool
}

func (DisplayTargetItem) isItemSchema() {}

// Query represents a generic abstract query data record to break dependency chains.
type Query struct {
	ID             string
	URL            string
	Description    string
	Active         bool
	Managed        bool     // Whether this query is managed by sync (cannot be deleted)
	TargetMonitors []string // Nil/empty = All Displays
}

// QueryListItem represents the abstraction for the list of queries/collections.
type QueryListItem struct {
	ID                   string
	GetQueries           func() []Query
	EnableQuery          func(id string) error
	DisableQuery         func(id string) error
	RemoveQuery          func(id string) error
	MaxActive            int // Optional: when > 0, caps simultaneously checked rows (disabling unchecked rows at cap)
	GetDisplays          func() []DisplayOption
	GetTargetMonitors    func(id string) []string
	SetTargetMonitors    func(id string, targets []string) error
	GetDisplayText       func(Query) string // Optional: converts a query to its display label
	GetDisplayURL        func(Query) *url.URL
	DeleteLabel          string // Text for the action button. Default is "Delete".
	ForceActionEnabled   bool   // Enable the action button even for managed queries.
	DeleteConfirmMessage string // Custom message for the confirmation dialog.
}

func (QueryListItem) isItemSchema() {}

// RowLayout defines how items are arranged inside a HorizontalRowItem.
type RowLayout string

const (
	RowLayoutAdaptiveGrid RowLayout = ""            // Default: Divides space equally among items
	RowLayoutHBoxSpacer   RowLayout = "hbox_spacer" // Places a spacer between the first and second item, pushing them to opposite sides
)

// HorizontalRowItem groups multiple items horizontally.
type HorizontalRowItem struct {
	ID            string
	Items         []ItemSchema
	Layout        RowLayout
	ShowSeparator bool
}

func (HorizontalRowItem) isItemSchema() {}

// AddQueryConfig defines the configuration for a standardized Add Query modal.
type AddQueryConfig struct {
	Title           string
	Description     string // Optional description for the modal
	URLPlaceholder  string
	URLValidator    string
	URLErrorMsg     string
	DescPlaceholder string
	DescValidator   string
	DescErrorMsg    string

	// ValidateFunc is an optional custom validation logic.
	ValidateFunc func(url, desc string) error

	// AddHandler performs the actual addition of the query.
	// It returns the new query ID and an error if it fails.
	AddHandler func(desc, url string, active bool) (string, error)
}

// SecretItem represents a sensitive credential (like an API key).
type SecretItem struct {
	Name         string
	Label        string
	Help         string
	InitialValue string
	Placeholder  string
	OnVerify     func(key string) error
	OnClear      func()
	ApplyFunc    func(string)
}

func (SecretItem) isItemSchema() {}

// TabLocation defines where tabs are positioned.
type TabLocation string

const (
	TabLocationTop      TabLocation = "top"
	TabLocationLeading  TabLocation = "leading"
	TabLocationBottom   TabLocation = "bottom"
	TabLocationTrailing TabLocation = "trailing"
)

// TabsSchema represents a tabbed navigation container (e.g. Preferences window tabs).
type TabsSchema struct {
	Items      []TabItemSchema
	Selected   int
	Location   TabLocation
	OnSelected func(index int)
}

// TabItemSchema represents an individual tab.
type TabItemSchema struct {
	Title     string
	IconName  string
	IconBytes []byte
	Panel     *PanelSchema
	Accordion *AccordionSchema
}

// AccordionSchema represents a set of collapsible accordion items.
type AccordionSchema struct {
	Items        []AccordionItemSchema
	EmptyMessage string
}

// AccordionItemSchema represents a collapsible section with dynamic headers.
type AccordionItemSchema struct {
	Title     string
	TitleFunc func() string // Optional dynamic title evaluator (e.g. for reactive item counts)
	IconName  string
	IconBytes []byte
	Open      bool
	Content   *PanelSchema
}

// MenuSchema represents a context or tray menu.
type MenuSchema struct {
	Label string
	Items []MenuItemSchema
}

// MenuItemSchema represents an individual entry in a menu.
type MenuItemSchema struct {
	Label       string
	IconName    string
	IconBytes   []byte
	Action      func()
	IsSeparator bool
	IsChecked   bool
	IsDisabled  bool
	SubMenu     *MenuSchema
}
