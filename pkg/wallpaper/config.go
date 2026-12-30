package wallpaper

import (
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"os"
	"os/user"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/dixieflatline76/Spice/v3/util/log"

	"github.com/dixieflatline76/Spice/v3/asset"
	"github.com/dixieflatline76/Spice/v3/config"
	"github.com/dixieflatline76/Spice/v3/pkg/activity"
	"github.com/dixieflatline76/Spice/v3/pkg/api"
	"github.com/dixieflatline76/Spice/v3/pkg/i18n"
	"github.com/dixieflatline76/Spice/v3/pkg/provider"
	"github.com/zalando/go-keyring"
)

// Preferences represents the key-value configuration storage contract.
type Preferences interface {
	Bool(key string) bool
	BoolWithFallback(key string, fallback bool) bool
	SetBool(key string, value bool)
	Float(key string) float64
	FloatWithFallback(key string, fallback float64) float64
	SetFloat(key string, value float64)
	Int(key string) int
	IntWithFallback(key string, fallback int) int
	SetInt(key string, value int)
	String(key string) string
	StringWithFallback(key string, fallback string) string
	SetString(key string, value string)
	StringList(key string) []string
	StringListWithFallback(key string, fallback []string) []string
	SetStringList(key string, value []string)
	RemoveValue(key string)
}

// Package config provides configuration management for the Wallpaper Downloader service
// TODO: Explore moving all preferences Set/Get into this file
// TODO: Explore tradeoffs of using a single JSON string preference vs multiple preferences

// Config struct to hold all configuration data
type Config struct {
	Preferences       `json:"-"`      // DO NOT serialize the interface to JSON (prevents "null" unmarshal panics)
	WallhavenAPIKey   string          `json:"-"`
	Queries           []ImageQuery    `json:"queries"`        // Unified list of image queries
	ImageQueries      []ImageQuery    `json:"query_urls"`     // Legacy: List of image queries (Wallhaven)
	PexelsQueries     []ImageQuery    `json:"pexels_queries"` // Legacy: List of Pexels image queries
	WallhavenUsername string          `json:"-"`              // Wallhaven username for sync
	assetMgr          *asset.Manager  // Asset manager
	AvoidSet          map[string]bool `json:"avoid_set"` // Set of image URLs to avoid
	avoidMap          sync.Map        // Thread-safe map for InAvoidSet checks
	userid            string
	mu                sync.RWMutex      // Mutex for thread-safe access
	secretMu          sync.RWMutex      // Leaf mutex guarding secretCache & keyring I/O
	secretCache       map[string]string // In-memory keyring cache (presence == loaded, including ErrNotFound -> "")
	queryFilterEpoch  atomic.Uint64     // Monotonic epoch bumped whenever config/query filters change
	ratingRotations   atomic.Int64      // Lock-free rotation counter cached for O(1) Store rating milestone checks
	quickBarUses      atomic.Int64      // Lock-free Quick Bar action counter for 15-use progressive label graduation
	// Advanced
	LogLevel                string             `json:"-"`
	MaxConcurrentProcessors int                `json:"-"`
	VirtualFramingFallback  bool               `json:"virtual_framing_fallback"`
	VirtualFramingMode      VirtualFramingMode `json:"virtual_framing_mode"`
	VirtualFramingModeSet   bool               `json:"virtual_framing_mode_set,omitempty"`
	MuseumFraming           map[string]bool    `json:"museum_framing"`
	VirtualWallColor        VirtualWallMode    `json:"virtual_wall_color"`
	VirtualPaperMatting     bool               `json:"virtual_paper_matting"`
	VirtualFrameSize        float64            `json:"virtual_frame_size"`
	Tuning                  TuningConfig       `json:"-"`

	// Callbacks
	QueryRemovedCallback        func(queryID string)                         `json:"-"`
	QueryDisabledCallback       func(queryID string)                         `json:"-"`
	QueryEnabledCallback        func(queryID string)                         `json:"-"`
	FavoritesClearedCallback    func()                                       `json:"-"`
	AICollectionRemovedCallback func(queryID, dirPath string)                `json:"-"`
	ShortcutsDisabled           bool                                         `json:"-"`
	TargetedShortcutsDisabled   bool                                         `json:"-"`
	PowerHUDEnabled             bool                                         `json:"power_hud_enabled"`
	PowerHUDEnabledSet          bool                                         `json:"power_hud_enabled_set,omitempty"`
	PowerHUDTimeoutSeconds      float64                                      `json:"power_hud_timeout_seconds,omitempty"`
	QuickBarStyle               QuickBarStyleMode                            `json:"quick_bar_style,omitempty"`
	Stage2TriggerPreset         string                                       `json:"stage2_trigger_preset,omitempty"`
	Tier1DisabledActions        []string                                     `json:"tier1_disabled_actions,omitempty"`
	MCPAccessMode               string                                       `json:"mcp_access_mode,omitempty"`
	MCPPort                     int                                          `json:"mcp_port,omitempty"`
	WallhavenSyncEnabled        bool                                         `json:"-"`
	MonitorPauseStates          map[string]bool                              `json:"monitor_pause_states"`
	KnownMonitors               map[string]string                            `json:"known_monitors,omitempty"`
	GameProcesses               []string                                     `json:"game_processes,omitempty"`
	ImageTuning                 map[string]map[string]provider.TuningOptions `json:"image_tuning,omitempty"`
	editionPolicy               EditionPolicy
}

type VirtualFramingMode int

const (
	FramingOff        VirtualFramingMode = 0 // Disabled
	FramingBalanced   VirtualFramingMode = 1 // Same orientation + squares (>= 35% shape fit)
	FramingAggressive VirtualFramingMode = 2 // All aspect ratios (including opposite orientations)
)

func (m VirtualFramingMode) String() string {
	switch m {
	case FramingOff:
		return i18n.T("Disabled")
	case FramingBalanced:
		return i18n.T("Balanced")
	case FramingAggressive:
		return i18n.T("Aggressive")
	default:
		return i18n.T("Unknown")
	}
}

// GetVirtualFramingModes returns the localized display labels for VirtualFramingMode.
func GetVirtualFramingModes() []string {
	return []string{
		FramingOff.String(),
		FramingBalanced.String(),
		FramingAggressive.String(),
	}
}

// RotationBalanceMode controls how screen time (shuffle turns) and cache eviction slots are shared.
type RotationBalanceMode int

const (
	RotationBalanceSource     RotationBalanceMode = 0 // Equal screen time & cache quota per active source/provider (default)
	RotationBalanceQuery      RotationBalanceMode = 1 // Equal screen time & cache quota per individual collection/topic/folder
	RotationBalanceUnweighted RotationBalanceMode = 2 // Combined Pool: flat uniform random shuffle & oldest-first FIFO eviction
)

func (m RotationBalanceMode) String() string {
	switch m {
	case RotationBalanceSource:
		return i18n.T("Balance by Source")
	case RotationBalanceQuery:
		return i18n.T("Balance by Collection")
	case RotationBalanceUnweighted:
		return i18n.T("Combined Pool")
	default:
		return i18n.T("Unknown")
	}
}

// GetRotationBalanceModes returns the localized display labels for RotationBalanceMode.
func GetRotationBalanceModes() []string {
	return []string{
		RotationBalanceSource.String(),
		RotationBalanceQuery.String(),
		RotationBalanceUnweighted.String(),
	}
}

func normalizeRotationBalanceMode(raw int) RotationBalanceMode {
	mode := RotationBalanceMode(raw)
	if mode < RotationBalanceSource || mode > RotationBalanceUnweighted {
		return RotationBalanceSource
	}
	return mode
}

// GetRotationBalanceMode returns the configured source mix mode (default: RotationBalanceSource).
func (c *Config) GetRotationBalanceMode() RotationBalanceMode {
	if c == nil || c.Preferences == nil {
		return RotationBalanceSource
	}
	c.mu.RLock()
	defer c.mu.RUnlock()
	return normalizeRotationBalanceMode(c.IntWithFallback(RotationBalancePrefKey, int(RotationBalanceSource)))
}

// SetRotationBalanceMode clamps and persists the source mix mode.
func (c *Config) SetRotationBalanceMode(mode RotationBalanceMode) {
	if c == nil || c.Preferences == nil {
		return
	}
	clamped := normalizeRotationBalanceMode(int(mode))
	c.mu.Lock()
	c.SetInt(RotationBalancePrefKey, int(clamped))
	c.queryFilterEpoch.Add(1)
	c.mu.Unlock()
}

type VirtualWallMode int

const (
	WallAlgorithmic VirtualWallMode = iota
	WallNeutral
)

// ImageQuery struct to hold the URL of an image and whether it is active
type ImageQuery struct {
	ID             string   `json:"id"`
	Description    string   `json:"desc"`
	URL            string   `json:"url"`
	Active         bool     `json:"active"`
	Provider       string   `json:"provider"`                  // Provider name (e.g., "Wallhaven", "Unsplash", "Pexels")
	Managed        bool     `json:"managed"`                   // Whether this query is managed by sync
	TargetMonitors []string `json:"target_monitors,omitempty"` // nil/empty = All Displays
}

var (
	cfgInstance *Config
	cfgOnce     sync.Once
)

// SmartFitMode defines the behavior of the Smart Fit algorithm
type SmartFitMode int

const (
	SmartFitOff        SmartFitMode = 0 // Disabled (Legacy: SmartFit=false)
	SmartFitNormal     SmartFitMode = 1 // Strict Aspect Ratio (Legacy: SmartFit=true, Unlock=false)
	SmartFitAggressive SmartFitMode = 2 // Relaxed Aspect Ratio (Legacy: SmartFit=true, Unlock=true)
)

func (m SmartFitMode) String() string {
	switch m {
	case SmartFitOff:
		return i18n.T("Disabled")
	case SmartFitNormal:
		return i18n.T("Quality")
	case SmartFitAggressive:
		return i18n.T("Flexibility")
	default:
		return i18n.T("Unknown")
	}
}

// GetSmartFitModes returns a list of available smart fit modes as strings
func GetSmartFitModes() []string {
	return []string{
		SmartFitOff.String(),
		SmartFitNormal.String(),
		SmartFitAggressive.String(),
	}
}

// ParseSmartFitMode parses a string into a SmartFitMode
func ParseSmartFitMode(s string) SmartFitMode {
	switch s {
	case "Disabled":
		return SmartFitOff
	case "Quality":
		return SmartFitNormal
	case "Flexibility":
		return SmartFitAggressive
	default:
		return SmartFitNormal
	}
}

// GetConfig returns the singleton instance of Config.
func GetConfig(p Preferences) *Config {
	cfgOnce.Do(func() {
		cfgInstance = newConfig(p, DefaultEditionPolicy())
	})
	return cfgInstance
}

func newConfig(p Preferences, policy EditionPolicy) *Config {
	u, e := user.Current()
	if e != nil {
		// App Sandbox may restrict user database access (getpwuid_r).
		// Fall back to environment variables instead of crashing.
		log.Printf("Warning: user.Current() failed: %s. Using environment fallback.", e)
		uid := os.Getenv("UID")
		if uid == "" {
			uid = "sandbox-user"
		}
		username := os.Getenv("USER")
		if username == "" {
			username = "sandbox"
		}
		u = &user.User{Uid: uid, Username: username}
	}
	cfg := &Config{
		Preferences:            p,
		Queries:                make([]ImageQuery, 0),
		ImageQueries:           make([]ImageQuery, 0),
		PexelsQueries:          make([]ImageQuery, 0),
		assetMgr:               asset.NewManager(),
		AvoidSet:               make(map[string]bool),
		MonitorPauseStates:     make(map[string]bool),
		KnownMonitors:          make(map[string]string),
		GameProcesses:          make([]string, 0),
		ImageTuning:            make(map[string]map[string]provider.TuningOptions),
		PowerHUDEnabled:        true,
		PowerHUDEnabledSet:     true,
		PowerHUDTimeoutSeconds: DefaultPowerHUDTimeoutSeconds,
		Tier1DisabledActions:   make([]string, 0),
		MCPAccessMode:          string(api.MCPAccessDisabled),
		MCPPort:                api.DefaultMCPPort,
		userid:                 u.Uid,
		secretCache:            make(map[string]string),
		Tuning:                 LoadTuningConfig(config.GetWorkingDir()),
		editionPolicy:          policy,
	}
	// Load config from file
	if err := cfg.loadFromPrefs(); err != nil {
		// Handle error, e.g., log, use defaults
		log.Printf("Error loading config: %v", err)
	}
	return cfg
}

// GetEditionPolicy returns the active EditionPolicy for this Config instance.
func (c *Config) GetEditionPolicy() EditionPolicy {
	if c == nil {
		return DefaultEditionPolicy()
	}
	c.mu.RLock()
	pol := c.editionPolicy
	c.mu.RUnlock()
	return pol
}

// IsLiteEdition reports whether this Config is enforcing Spice Lite limits.
func (c *Config) IsLiteEdition() bool {
	return c.GetEditionPolicy().Lite
}

// SetEditionPolicy updates the active EditionPolicy (used by tests to switch Full <-> Lite).
func (c *Config) SetEditionPolicy(policy EditionPolicy) {
	c.mu.Lock()
	c.editionPolicy = policy
	c.queryFilterEpoch.Add(1)
	c.mu.Unlock()
}

// GetConfigInstance returns the already-initialized Config singleton.
// This panics if GetConfig has not been called yet.
func GetConfigInstance() *Config {
	if cfgInstance == nil {
		panic("wallpaper.GetConfigInstance called before GetConfig initialization")
	}
	return cfgInstance
}

// GetPath returns the path to the user's config directory
func GetPath() string {
	return config.GetAppDir()
}

// loadFromPrefs loads configuration from the specified file
func (c *Config) loadFromPrefs() error {
	c.mu.Lock()
	defer c.mu.Unlock()

	defaultCfg, err := c.assetMgr.GetText("default_config.json")
	if err != nil {
		return err
	}
	rawSaved := c.StringWithFallback(WallhavenConfigPrefKey, "")
	isFreshInstall := strings.TrimSpace(rawSaved) == ""
	cfgText := rawSaved
	if isFreshInstall {
		cfgText = defaultCfg
	}

	if err := json.Unmarshal([]byte(cfgText), c); err != nil {
		return err
	}
	if isFreshInstall {
		seedFreshInstallQueriesForPolicy(c.Queries, c.editionPolicy)
	}

	if c.VirtualFrameSize == 0 || c.VirtualFrameSize == 0.8 {
		// Enforce new defaults for new users (0) and upgrade existing users (0.8)
		c.VirtualFrameSize = 0.85
		c.VirtualFramingFallback = true
		c.VirtualFramingMode = FramingBalanced
		c.VirtualFramingModeSet = true
		c.VirtualPaperMatting = true
		c.VirtualWallColor = WallAlgorithmic
	} else if !c.VirtualFramingModeSet {
		if c.VirtualFramingFallback {
			c.VirtualFramingMode = FramingBalanced
		} else {
			c.VirtualFramingMode = FramingOff
		}
		c.VirtualFramingModeSet = true
	} else {
		c.VirtualFramingFallback = c.VirtualFramingMode != FramingOff
	}

	if !c.PowerHUDEnabledSet {
		c.PowerHUDEnabled = true
		c.PowerHUDEnabledSet = true
	}
	c.PowerHUDTimeoutSeconds = normalizePowerHUDTimeoutSeconds(c.PowerHUDTimeoutSeconds)
	c.QuickBarStyle = normalizeQuickBarStyleMode(int(c.QuickBarStyle))
	c.Tier1DisabledActions = normalizeActionIDs(c.Tier1DisabledActions)
	c.MCPAccessMode = string(api.NormalizeMCPAccessMode(c.MCPAccessMode))
	c.MCPPort = api.NormalizeMCPPort(c.MCPPort)

	// Execute Migration Chain
	migrations := NewMigrationChain()
	if err := migrations.Execute(c); err != nil {
		log.Printf("Error running configuration migrations: %v", err)
		// We continue even if migration fails, as we have a partial config
	}

	// Sync AvoidSet from JSON into the thread-safe avoidMap (Post-Migration)
	for id := range c.AvoidSet {
		c.avoidMap.Store(id, true)
	}

	// Sync GameProcesses between JSON config and preference key
	if len(c.GameProcesses) > 0 {
		c.GameProcesses = normalizeGameProcesses(c.GameProcesses)
		c.SetString(GateGameProcessesPrefKey, strings.Join(c.GameProcesses, ", "))
	} else if raw := c.StringWithFallback(GateGameProcessesPrefKey, ""); raw != "" {
		c.GameProcesses = normalizeGameProcesses(strings.Split(raw, ","))
	}

	if c.KnownMonitors == nil {
		c.KnownMonitors = make(map[string]string)
	}
	c.ImageTuning = normalizePersistedImageTuning(c.ImageTuning)
	for i := range c.Queries {
		c.Queries[i].TargetMonitors = normalizeTargetMonitors(c.Queries[i].TargetMonitors)
	}
	c.ratingRotations.Store(int64(c.IntWithFallback(StoreRatingRotationsPrefKey, 0)))
	c.quickBarUses.Store(int64(c.IntWithFallback(QuickBarUseCountPrefKey, 0)))
	c.queryFilterEpoch.Add(1)

	return nil
}

func (c *Config) countLocalFoldersLocked() int {
	n := 0
	for _, q := range c.Queries {
		if q.Provider == LocalFolderProviderID {
			n++
		}
	}
	return n
}

func (c *Config) countActiveInQuotaGroupLocked(group, excludeID string) int {
	n := 0
	for _, q := range c.Queries {
		if q.ID == excludeID || !q.Active {
			continue
		}
		if !c.editionPolicy.IsProviderAllowed(q.Provider) || !c.editionPolicy.IsWallhavenQueryAllowed(q) {
			continue
		}
		if g, _ := c.editionPolicy.QuotaGroup(q.Provider, nil); g == group {
			n++
		}
	}
	return n
}

// AddProviderQuery is the unified method for adding a query for ANY provider.
func (c *Config) AddProviderQuery(description, url, provider string, active, managed bool) (string, error) {
	c.mu.Lock()
	defer c.mu.Unlock()

	if !c.editionPolicy.IsProviderAllowed(provider) {
		return "", ErrEditionLimit
	}
	if !c.editionPolicy.IsWallhavenQueryAllowed(ImageQuery{Provider: provider, Managed: managed}) {
		return "", ErrEditionLimit
	}

	var id string
	if provider == "Favorites" {
		// Favorites uses the URL itself as the ID (legacy behavior)
		id = url
	} else {
		// Include provider in ID to prevent collisions across different providers using same IDs (e.g. object:123)
		id = GenerateQueryID(provider + ":" + url)
	}
	log.Debugf("[Config] AddProviderQuery: provider=%s, url=%s, generatedID=%s", provider, url, id)

	if c.isDuplicateID(id) {
		log.Debugf("[Config] AddProviderQuery: duplicate detected for ID=%s", id)
		// If it's favorites and already exists, just return it (no error)
		if provider == "Favorites" {
			// Ensure it's marked as managed if it was a legacy query
			for i := range c.Queries {
				if c.Queries[i].ID == id {
					if !c.Queries[i].Managed {
						log.Printf("AddProviderQuery: upgrading legacy Favorites query to managed")
						c.Queries[i].Managed = true
						c.save()
					}
					break
				}
			}
			return id, nil
		}
		return "", fmt.Errorf("duplicate query: this URL already exists")
	}

	if c.editionPolicy.Lite {
		if provider == LocalFolderProviderID && c.countLocalFoldersLocked() >= LiteMaxActiveLocalFolders {
			return "", ErrEditionLimit
		}
		if active {
			if group, maxActive := c.editionPolicy.QuotaGroup(provider, nil); maxActive > 0 && c.countActiveInQuotaGroupLocked(group, "") >= maxActive {
				if group == QuotaGroupMuseum {
					return "", ErrEditionLimit
				}
				// User-added search queries (e.g. Wallhaven via dialog or browser extension) save cleanly
				// as inactive when the active slot is already occupied.
				active = false
			}
		}
	}

	newQuery := ImageQuery{
		ID:          id,
		Description: description,
		URL:         url,
		Active:      active,
		Provider:    provider,
		Managed:     managed,
	}
	log.Debugf("[Config] AddProviderQuery: appending new query: %+v", newQuery)

	c.Queries = append([]ImageQuery{newQuery}, c.Queries...)
	c.save()

	if active && c.QueryEnabledCallback != nil {
		go c.QueryEnabledCallback(id)
	}
	return id, nil
}

// AddImageQuery adds a new Wallhaven image query.
func (c *Config) AddImageQuery(desc, url string, active bool) (string, error) {
	return c.AddProviderQuery(desc, url, "Wallhaven", active, false)
}

// AddPexelsQuery adds a new Pexels query.
func (c *Config) AddPexelsQuery(description, url string, active bool) (string, error) {
	return c.AddProviderQuery(description, url, "Pexels", active, false)
}

// AddWikimediaQuery adds a new Wikimedia query.
func (c *Config) AddWikimediaQuery(description, url string, active bool) (string, error) {
	return c.AddProviderQuery(description, url, "Wikimedia", active, false)
}

// isDuplicateID checks if a query ID already exists in the unified list.
func (c *Config) isDuplicateID(id string) bool {
	for _, q := range c.Queries {
		if q.ID == id {
			return true
		}
	}
	return false
}

// IsDuplicateID checks if a query ID already exists (exported version).
func (c *Config) IsDuplicateID(id string) bool {
	c.mu.RLock()
	defer c.mu.RUnlock()
	return c.isDuplicateID(id)
}

// findQueryIndex is a helper to find a query by its stable ID in the unified slice
func (c *Config) findQueryIndex(id string) (int, error) {
	for i, q := range c.Queries {
		if q.ID == id {
			return i, nil
		}
	}
	return -1, fmt.Errorf("query with ID %s not found", id)
}

// GetQuery returns a query by its ID. uniqueID is required.
func (c *Config) GetQuery(id string) (ImageQuery, bool) {
	c.mu.RLock()
	defer c.mu.RUnlock()
	idx, err := c.findQueryIndex(id)
	if err != nil {
		return ImageQuery{}, false
	}
	return cloneImageQuery(c.Queries[idx]), true
}

// SyncManagedQueries reconciles managed queries for a specific provider.
func (c *Config) SyncManagedQueries(provider string, remoteQueries []ImageQuery) {
	c.mu.Lock()
	defer c.mu.Unlock()

	log.Debugf("SyncManagedQueries starting for provider: %s. Remote count: %d", provider, len(remoteQueries))

	remoteMap := make(map[string]ImageQuery)
	for _, q := range remoteQueries {
		remoteMap[q.ID] = q
	}

	newQueries := make([]ImageQuery, 0, len(c.Queries))
	foundRemoteIDs := make(map[string]bool)

	// Update existing managed queries or keep non-managed ones
	for _, q := range c.Queries {
		if q.Provider == provider && q.Managed {
			if remoteQ, found := remoteMap[q.ID]; found {
				// Keep existing activation state, but update metadata if needed
				q.Description = remoteQ.Description
				newQueries = append(newQueries, q)
				foundRemoteIDs[q.ID] = true
				log.Debugf("SyncManagedQueries: Keeping existing managed query: %s", q.ID)
			} else {
				log.Debugf("SyncManagedQueries: Removing managed query no longer on remote: %s", q.ID)
			}
		} else {
			newQueries = append(newQueries, q)
		}
	}

	// Add new managed queries
	for _, remoteQ := range remoteQueries {
		if !foundRemoteIDs[remoteQ.ID] {
			log.Debugf("SyncManagedQueries: Adding new managed query: %s (%s)", remoteQ.ID, remoteQ.Description)
			newQueries = append(newQueries, remoteQ)
		}
	}

	c.Queries = newQueries
	log.Debugf("SyncManagedQueries finished. Total Queries now: %d", len(c.Queries))
	c.save()
}

func (c *Config) RemoveImageQuery(id string) error {
	c.mu.Lock()
	defer c.mu.Unlock()

	index, err := c.findQueryIndex(id)
	if err != nil {
		return err
	}

	if c.Queries[index].Managed {
		return fmt.Errorf("cannot remove a managed system query: %s", id)
	}

	removed := c.Queries[index]
	c.Queries = append(c.Queries[:index], c.Queries[index+1:]...)
	c.save()

	// Clean up Spice-managed AI collection directories strictly inside <AppDir>/ai_collections/.
	// User-browsed folders outside ai_collections/ are never modified on disk.
	if removed.Provider == LocalFolderProviderID && IsManagedAICollectionPath(removed.URL) {
		if cb := c.AICollectionRemovedCallback; cb != nil {
			go cb(id, removed.URL)
		} else {
			_ = os.RemoveAll(removed.URL)
		}
	}

	// Trigger callback
	if c.QueryRemovedCallback != nil {
		go c.QueryRemovedCallback(id)
	}
	return nil
}

// SetAICollectionRemovedCallback sets the callback invoked when a Spice-managed AI
// collection LocalFolder query is removed, allowing active hydration workers to stop
// before removing files on disk.
func (c *Config) SetAICollectionRemovedCallback(callback func(queryID, dirPath string)) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.AICollectionRemovedCallback = callback
}

// SetQueryRemovedCallback sets the callback for when a query is removed.
func (c *Config) SetQueryRemovedCallback(callback func(queryID string)) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.QueryRemovedCallback = callback
}

// SetQueryDisabledCallback sets the callback for when a query is disabled.
func (c *Config) SetQueryDisabledCallback(callback func(queryID string)) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.QueryDisabledCallback = callback
}

// SetQueryEnabledCallback sets the callback for when a query is enabled.
func (c *Config) SetQueryEnabledCallback(callback func(queryID string)) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.QueryEnabledCallback = callback
}

// SetFavoritesClearedCallback sets the callback for when all favorites are cleared.
func (c *Config) SetFavoritesClearedCallback(callback func()) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.FavoritesClearedCallback = callback
}

// RemoveUnsplashQuery removes an Unsplash query from the unified list.
func (c *Config) RemoveUnsplashQuery(id string) error {
	return c.RemoveImageQuery(id) // Reuse generic remove
}

// RemovePexelsQuery removes a Pexels query from the unified list.
func (c *Config) RemovePexelsQuery(id string) error {
	return c.RemoveImageQuery(id) // Reuse generic remove
}

// EnableImageQuery enables the image query with the specified ID
func (c *Config) EnableImageQuery(id string) error {
	c.mu.Lock()
	defer c.mu.Unlock()

	index, err := c.findQueryIndex(id)
	if err != nil {
		return err
	}

	q := c.Queries[index]
	if !c.editionPolicy.IsProviderAllowed(q.Provider) || !c.editionPolicy.IsWallhavenQueryAllowed(q) {
		return ErrEditionLimit
	}
	if group, maxActive := c.editionPolicy.QuotaGroup(q.Provider, nil); maxActive > 0 {
		if c.countActiveInQuotaGroupLocked(group, q.ID) >= maxActive {
			return ErrEditionLimit
		}
	}

	c.Queries[index].Active = true
	c.save()

	if c.QueryEnabledCallback != nil {
		go c.QueryEnabledCallback(id)
	}
	return nil
}

// EnableUnsplashQuery enables an Unsplash query.
func (c *Config) EnableUnsplashQuery(id string) error {
	return c.EnableImageQuery(id)
}

// EnablePexelsQuery enables a Pexels query.
func (c *Config) EnablePexelsQuery(id string) error {
	return c.EnableImageQuery(id)
}

// DisableImageQuery disables the image query with the specified ID
func (c *Config) DisableImageQuery(id string) error {
	c.mu.Lock()
	defer c.mu.Unlock()

	index, err := c.findQueryIndex(id)
	if err != nil {
		return err
	}

	c.Queries[index].Active = false
	c.save()

	// Trigger callback
	if c.QueryDisabledCallback != nil {
		go c.QueryDisabledCallback(id)
	}
	return nil
}

// DisableUnsplashQuery disables an Unsplash query.
func (c *Config) DisableUnsplashQuery(id string) error {
	return c.DisableImageQuery(id)
}

// DisablePexelsQuery disables a Pexels query.
func (c *Config) DisablePexelsQuery(id string) error {
	return c.DisableImageQuery(id)
}

// GetActiveQueryIDs returns a map of all currently active query IDs after applying EditionPolicy.
func (c *Config) GetActiveQueryIDs() map[string]bool {
	return c.GetEffectiveActiveQueryIDs(nil)
}

// GetEffectiveActiveQueryIDs returns active query IDs after applying EditionPolicy with optional providerTypes.
func (c *Config) GetEffectiveActiveQueryIDs(providerTypes map[string]provider.ProviderType) map[string]bool {
	c.mu.RLock()
	defer c.mu.RUnlock()
	return c.editionPolicy.EffectiveActiveQueryIDs(c.Queries, providerTypes)
}

// InAvoidSet checks if the given ID is in the avoid set (exact match only).
func (c *Config) InAvoidSet(id string) bool {
	_, found := c.avoidMap.Load(id)
	return found
}

// IsImageAvoided reports whether img.ID (or its upstream SourceID for non-favorited images)
// is in the avoid set. Favorited images remain viewable unless explicitly unfavorited.
func (c *Config) IsImageAvoided(img provider.Image) bool {
	if c == nil {
		return false
	}
	if c.InAvoidSet(img.ID) {
		return true
	}
	if !img.IsFavorited && img.Provider != "Favorites" && img.SourceID != "" && img.SourceID != img.ID {
		return c.InAvoidSet(img.SourceID)
	}
	return false
}

// AddToAvoidSet adds the given ID to the avoid set and removes any persisted per-image tuning.
func (c *Config) AddToAvoidSet(id string) {
	c.avoidMap.Store(id, true)
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.AvoidSet == nil {
		c.AvoidSet = make(map[string]bool)
	}
	c.AvoidSet[id] = true
	if len(c.ImageTuning) > 0 {
		delete(c.ImageTuning, canonicalWallpaperID(id))
	}
	c.save()
}

// ResetAvoidSet clears the avoid set
func (c *Config) ResetAvoidSet() {
	c.avoidMap.Range(func(key, value interface{}) bool {
		c.avoidMap.Delete(key)
		return true
	})
	c.mu.Lock()
	defer c.mu.Unlock()
	c.AvoidSet = make(map[string]bool)
	c.save()
}

// GetAvoidSet returns a copy of the avoid set.
func (c *Config) GetAvoidSet() map[string]bool {
	avoidSet := make(map[string]bool)
	c.avoidMap.Range(func(key, value interface{}) bool {
		avoidSet[key.(string)] = true
		return true
	})
	return avoidSet
}

// GetCacheSize returns the cache size enumeration from the config, or the default value if not set or invalid
func (c *Config) GetCacheSize() CacheSize {
	c.mu.RLock()
	defer c.mu.RUnlock()
	val := c.IntWithFallback(CacheSizePrefKey, int(Cache300Images)) // Default to 300 images
	if val == 0 || val == 2 {
		val = int(Cache300Images) // Migrate None (0) and 200 (2) to 300
	}
	return CacheSize(val)
}

// SetCacheSize sets the cache size enumeration and saves it
func (c *Config) SetCacheSize(size CacheSize) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.SetInt(CacheSizePrefKey, int(size))
}

func (cfg *Config) GetMuseumCollectionOTA() bool {
	return cfg.BoolWithFallback("museum_collection_ota", true) // Default to true
}

func (cfg *Config) SetMuseumCollectionOTA(enabled bool) {
	cfg.SetBool("museum_collection_ota", enabled)
}

func (cfg *Config) GetHideStatusBar() bool {
	cfg.mu.RLock()
	defer cfg.mu.RUnlock()
	return cfg.BoolWithFallback(SmartFitPrefKey, true) // Default to true
}

// GetSmartFit returns the smart fit preference from the config.
func (c *Config) GetSmartFit() bool {
	c.mu.RLock()
	defer c.mu.RUnlock()
	return c.BoolWithFallback(SmartFitPrefKey, true) // Default to true
}

// SetSmartFit sets the smart fit preference.
func (c *Config) SetSmartFit(enabled bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.SetBool(SmartFitPrefKey, enabled) // Save the preference to the config file
}

// GetWallpaperChangeFrequency returns the wallpaper change frequency enumeration from the config, or the default value if not set or invalid
func (c *Config) GetWallpaperChangeFrequency() Frequency {
	c.mu.RLock()
	// Check if the new key exists
	val := c.IntWithFallback(WallpaperChgFreqMinsPrefKey, -1)
	if val != -1 {
		c.mu.RUnlock()
		return Frequency(val)
	}

	// Legacy migration logic
	legacyVal := c.IntWithFallback(WallpaperChgFreqPrefKey, 5) // 5 was Hourly
	c.mu.RUnlock()

	// Map old enum to new minutes
	var newMins int
	switch legacyVal {
	case 0:
		newMins = 0
	case 1:
		newMins = 1
	case 2:
		newMins = 5
	case 3:
		newMins = 15
	case 4:
		newMins = 30
	case 5:
		newMins = 60
	case 6:
		newMins = 180
	case 7:
		newMins = 360
	case 8:
		newMins = 1440
	default:
		newMins = 60
	}

	// Save migrated value
	c.SetWallpaperChangeFrequency(Frequency(newMins))
	return Frequency(newMins)
}

// SetWallpaperChangeFrequency sets the frequency enumeration for wallpaper changes and saves it
func (c *Config) SetWallpaperChangeFrequency(frequency Frequency) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.SetInt(WallpaperChgFreqMinsPrefKey, int(frequency))
}

// GetImgShuffle returns the image shuffle preference from the config.
func (c *Config) GetImgShuffle() bool {
	return true // Permanently enabled
}

// SetImgShuffle sets the image shuffle preference.
func (c *Config) SetImgShuffle(enabled bool) {
	// No-op: Permanent Shuffle is active
}

func init() {
	initKeyringForEnvironment(testing.Testing())
}

// initKeyringForEnvironment switches zalando/go-keyring to its in-memory mock
// whenever linked into a `go test` binary (`testing.Testing() == true`),
// ensuring unit tests across every package remain strictly hermetic and can
// never read or overwrite credentials in the developer's real OS keychain.
func initKeyringForEnvironment(isTesting bool) {
	if isTesting {
		keyring.MockInit()
	}
}

// getSecret returns a cached keyring secret, querying the OS keyring at most once
// per key until mutated via setSecret. This avoids spawning /usr/bin/security on
// macOS during every Preferences open or provider fetch.
func (c *Config) getSecret(prefKey, label string, logNotFound bool) string {
	c.secretMu.RLock()
	if val, ok := c.secretCache[prefKey]; ok {
		c.secretMu.RUnlock()
		return val
	}
	c.secretMu.RUnlock()

	c.mu.RLock()
	uid := c.userid
	c.mu.RUnlock()

	c.secretMu.Lock()
	defer c.secretMu.Unlock()
	if c.secretCache == nil {
		c.secretCache = make(map[string]string)
	}
	if val, ok := c.secretCache[prefKey]; ok {
		return val
	}
	val, err := keyring.Get(prefKey, uid)
	if err != nil {
		if logNotFound || !errors.Is(err, keyring.ErrNotFound) {
			log.Printf("failed to retrieve %s from keyring: %v", label, err)
		}
		if errors.Is(err, keyring.ErrNotFound) {
			c.secretCache[prefKey] = ""
		}
		return ""
	}
	c.secretCache[prefKey] = val
	return val
}

func (c *Config) setSecret(prefKey, label, val string, deleteOnEmpty bool) {
	c.mu.RLock()
	uid := c.userid
	c.mu.RUnlock()

	c.secretMu.Lock()
	defer c.secretMu.Unlock()
	if c.secretCache == nil {
		c.secretCache = make(map[string]string)
	}
	if deleteOnEmpty && val == "" {
		_ = keyring.Delete(prefKey, uid)
		c.secretCache[prefKey] = ""
		return
	}
	if err := keyring.Set(prefKey, uid, val); err != nil {
		log.Printf("failed to save %s to keyring: %v", label, err)
		delete(c.secretCache, prefKey)
		return
	}
	c.secretCache[prefKey] = val
}

// GetWallhavenAPIKey returns the Wallhaven API key from the config.
// In Spice Lite it returns "" without modifying or deleting any stored keyring entry.
func (c *Config) GetWallhavenAPIKey() string {
	c.mu.RLock()
	isLite := c.editionPolicy.Lite
	c.mu.RUnlock()
	if isLite {
		return ""
	}
	return c.getSecret(WallhavenAPIKeyPrefKey, "Wallhaven API key", true)
}

// SetWallhavenAPIKey sets the Wallhaven API key.
func (c *Config) SetWallhavenAPIKey(apiKey string) {
	c.setSecret(WallhavenAPIKeyPrefKey, "Wallhaven API key", apiKey, false)
}

// GetPexelsAPIKey returns the Pexels API key from the config.
func (c *Config) GetPexelsAPIKey() string {
	return c.getSecret(PexelsAPIKeyPrefKey, "Pexels API key", false)
}

// SetPexelsAPIKey sets the Pexels API key.
func (c *Config) SetPexelsAPIKey(apiKey string) {
	c.setSecret(PexelsAPIKeyPrefKey, "Pexels API key", apiKey, false)
}

// GetWikimediaPersonalToken returns the Wikimedia Personal API Token from the keyring.
func (c *Config) GetWikimediaPersonalToken() string {
	return c.getSecret(WikimediaTokenPrefKey, "Wikimedia personal token", false)
}

// SetWikimediaPersonalToken sets the Wikimedia Personal API Token in the keyring.
func (c *Config) SetWikimediaPersonalToken(token string) {
	c.setSecret(WikimediaTokenPrefKey, "Wikimedia personal token", token, true)
}

// GetWikimediaToken returns the Wikimedia OAuth Access Token from the keyring.
func (c *Config) GetWikimediaToken() string {
	return c.getSecret(WikimediaAccessTokenPrefKey, "Wikimedia access token", false)
}

// SetWikimediaToken sets the Wikimedia OAuth Access Token in the keyring.
func (c *Config) SetWikimediaToken(token string) {
	c.setSecret(WikimediaAccessTokenPrefKey, "Wikimedia access token", token, true)
}

// GetWikimediaRefreshToken returns the Wikimedia OAuth Refresh Token from the keyring.
func (c *Config) GetWikimediaRefreshToken() string {
	return c.getSecret(WikimediaRefreshTokenPrefKey, "Wikimedia refresh token", false)
}

// SetWikimediaRefreshToken sets the Wikimedia OAuth Refresh Token in the keyring.
func (c *Config) SetWikimediaRefreshToken(token string) {
	c.setSecret(WikimediaRefreshTokenPrefKey, "Wikimedia refresh token", token, true)
}

// GetWikimediaTokenExpiry returns the Wikimedia OAuth Token Expiry from the keyring.
func (c *Config) GetWikimediaTokenExpiry() time.Time {
	c.mu.RLock()
	defer c.mu.RUnlock()
	expiryStr := c.StringWithFallback(WikimediaTokenExpiryPrefKey, "")
	if expiryStr == "" {
		return time.Time{}
	}
	expiry, err := time.Parse(time.RFC3339, expiryStr)
	if err != nil {
		log.Printf("failed to parse Wikimedia token expiry: %v", err)
		return time.Time{}
	}
	return expiry
}

// SetWikimediaTokenExpiry sets the Wikimedia OAuth Token Expiry in the keyring.
func (c *Config) SetWikimediaTokenExpiry(expiry time.Time) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.SetString(WikimediaTokenExpiryPrefKey, expiry.Format(time.RFC3339))
}

// GetGooglePhotosToken returns the Google Photos Access Token from the keyring.
func (c *Config) GetGooglePhotosToken() string {
	return c.getSecret(GooglePhotosTokenPrefKey, "Google Photos token", false)
}

// SetGooglePhotosToken sets the Google Photos Access Token in the keyring.
func (c *Config) SetGooglePhotosToken(token string) {
	c.setSecret(GooglePhotosTokenPrefKey, "Google Photos token", token, false)
}

// GetGooglePhotosRefreshToken returns the Google Photos Refresh Token from the keyring.
func (c *Config) GetGooglePhotosRefreshToken() string {
	return c.getSecret(GooglePhotosRefreshTokenPrefKey, "Google Photos refresh token", false)
}

// SetGooglePhotosRefreshToken sets the Google Photos Refresh Token in the keyring.
func (c *Config) SetGooglePhotosRefreshToken(token string) {
	c.setSecret(GooglePhotosRefreshTokenPrefKey, "Google Photos refresh token", token, false)
}

// GetGooglePhotosTokenExpiry returns the Google Photos Token Expiry from the keyring.
func (c *Config) GetGooglePhotosTokenExpiry() time.Time {
	c.mu.RLock()
	defer c.mu.RUnlock()
	expiryStr := c.StringWithFallback(GooglePhotosTokenExpiryPrefKey, "")
	if expiryStr == "" {
		return time.Time{}
	}
	expiry, err := time.Parse(time.RFC3339, expiryStr)
	if err != nil {
		log.Printf("failed to parse Google Photos token expiry: %v", err)
		return time.Time{}
	}
	return expiry
}

// SetGooglePhotosTokenExpiry sets the Google Photos Token Expiry in the keyring.
func (c *Config) SetGooglePhotosTokenExpiry(expiry time.Time) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.SetString(GooglePhotosTokenExpiryPrefKey, expiry.Format(time.RFC3339))
}

// AddFavoritesQuery adds a new Favorites query.
func (c *Config) AddFavoritesQuery(description, url string, active bool) (string, error) {
	return c.AddProviderQuery(description, url, "Favorites", active, true)
}

// GetFavoritesQueries returns only the Favorites query.
func (c *Config) GetFavoritesQueries() []ImageQuery {
	c.mu.RLock()
	defer c.mu.RUnlock()
	var queries []ImageQuery
	for i := range c.Queries {
		q := cloneImageQuery(c.Queries[i])
		if q.Provider == "Favorites" {
			q.Managed = true // Force managed flag in memory for UI consistency
			queries = append(queries, q)
		}
	}
	return queries
}

// AddLocalFolderQuery adds a new Local Folder query.
// The url parameter should be the absolute path to the user-selected folder.
func (c *Config) AddLocalFolderQuery(description, url string, active bool) (string, error) {
	log.Debugf("[Config] AddLocalFolderQuery: desc=%q, path=%q, active=%v", description, url, active)

	// Robust path normalization to catch duplicates even with trailing slashes or relative paths.
	cleanPath := filepath.Clean(url)
	if abs, err := filepath.Abs(cleanPath); err == nil {
		cleanPath = abs
	}

	return c.AddProviderQuery(description, cleanPath, LocalFolderProviderID, active, false)
}

// RemoveLocalFolderQuery removes a Local Folder query from the unified list.
func (c *Config) RemoveLocalFolderQuery(id string) error {
	return c.RemoveImageQuery(id)
}

// GetLocalFolderQueries returns a copy of the Local Folder queries in a thread-safe manner.
func (c *Config) GetLocalFolderQueries() []ImageQuery {
	return c.getQueriesByProvider(LocalFolderProviderID)
}

// AddGooglePhotosQuery adds a new Google Photos query.
func (c *Config) AddGooglePhotosQuery(description, url string, active bool) (string, error) {
	return c.AddProviderQuery(description, url, "GooglePhotos", active, false)
}

// RemoveGooglePhotosQuery removes a Google Photos query from the unified list.
func (c *Config) RemoveGooglePhotosQuery(id string) error {
	return c.RemoveImageQuery(id) // Reuse generic remove
}

// EnableGooglePhotosQuery enables a Google Photos query.
func (c *Config) EnableGooglePhotosQuery(id string) error {
	return c.EnableImageQuery(id)
}

// DisableGooglePhotosQuery disables a Google Photos query.
func (c *Config) DisableGooglePhotosQuery(id string) error {
	return c.DisableImageQuery(id)
}

// GetGooglePhotosQueries returns a copy of the Google Photos queries in a thread-safe manner.
func (c *Config) GetGooglePhotosQueries() []ImageQuery {
	return c.getQueriesByProvider("GooglePhotos")
}

// SetChgImgOnStart returns the change image on start preference.
func (c *Config) SetChgImgOnStart(enable bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.SetBool(ChgImgOnStartPrefKey, enable)
}

// GetChgImgOnStart returns the change image on start preference.
func (c *Config) GetChgImgOnStart() bool {
	c.mu.RLock()
	defer c.mu.RUnlock()
	return c.BoolWithFallback(ChgImgOnStartPrefKey, true) // Return the change image on start preference with a fallback value of true if not set
}

// SetNightlyRefresh sets the nightly refresh preference.
func (c *Config) SetNightlyRefresh(enable bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.SetBool(NightlyRefreshPrefKey, enable)
}

// GetNightlyRefresh returns the nightly refresh preference.
func (c *Config) GetNightlyRefresh() bool {
	c.mu.RLock()
	defer c.mu.RUnlock()
	return c.BoolWithFallback(NightlyRefreshPrefKey, true) // Return the change image on start preference with a fallback value of true if not set
}

// SetFaceBoostEnabled sets the face boost preference.
func (c *Config) SetFaceBoostEnabled(enable bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.SetBool(FaceBoostPrefKey, enable)
}

// GetStaggerMonitorChanges returns the stagger monitor changes preference.
func (c *Config) GetStaggerMonitorChanges() bool {
	c.mu.RLock()
	defer c.mu.RUnlock()
	return c.BoolWithFallback(StaggerMonitorChangesPrefKey, false) // Default to false
}

// SetStaggerMonitorChanges sets the stagger monitor changes preference.
func (c *Config) SetStaggerMonitorChanges(enable bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.SetBool(StaggerMonitorChangesPrefKey, enable)
}

// GetFaceBoostEnabled returns the face boost preference.
func (c *Config) GetFaceBoostEnabled() bool {
	c.mu.RLock()
	defer c.mu.RUnlock()
	return c.BoolWithFallback(FaceBoostPrefKey, false)
}

// SetFaceCropEnabled sets the face crop preference.
func (c *Config) SetFaceCropEnabled(enable bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.SetBool(FaceCropPrefKey, enable)
}

// GetFaceCropEnabled returns the face crop preference.
func (c *Config) GetFaceCropEnabled() bool {
	c.mu.RLock()
	defer c.mu.RUnlock()
	return c.BoolWithFallback(FaceCropPrefKey, true) // Default: true
}

// GetShortcutsDisabled returns the hotkey disabled preference.
func (c *Config) GetShortcutsDisabled() bool {
	if c == nil {
		return false
	}
	c.mu.RLock()
	defer c.mu.RUnlock()
	return c.BoolWithFallback(ShortcutsDisabledPrefKey, false) // Default: active
}

// SetShortcutsDisabled sets whether hotkeys are disabled.
func (c *Config) SetShortcutsDisabled(disabled bool) {
	if c == nil {
		return
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	c.SetBool(ShortcutsDisabledPrefKey, disabled)
}

// SetTargetedShortcutsDisabled sets whether targeted hotkeys are disabled.
func (c *Config) SetTargetedShortcutsDisabled(disabled bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.SetBool(TargetedShortcutsDisabledPrefKey, disabled)
}

// GetTargetedShortcutsDisabled returns whether targeted hotkeys are disabled.
func (c *Config) GetTargetedShortcutsDisabled() bool {
	c.mu.RLock()
	defer c.mu.RUnlock()
	return c.BoolWithFallback(TargetedShortcutsDisabledPrefKey, true) // Default: disabled
}

// IsPowerHUDEnabled reports whether the Stage 2 per-display Power HUD bar is enabled.
func (c *Config) IsPowerHUDEnabled() bool {
	if c == nil {
		return true
	}
	c.mu.RLock()
	defer c.mu.RUnlock()
	if !c.PowerHUDEnabledSet {
		return true
	}
	return c.PowerHUDEnabled
}

// SetPowerHUDEnabled updates whether the Stage 2 per-display Power HUD bar is enabled.
func (c *Config) SetPowerHUDEnabled(enabled bool) {
	if c == nil {
		return
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	c.PowerHUDEnabled = enabled
	c.PowerHUDEnabledSet = true
	c.save()
}

// IsQuickBarShortcutEnabled reports whether the unified Quick Bar keyboard shortcut is active.
// Honors either legacy disable flag (ShortcutsDisabled or PowerHUDEnabled=false) on upgraded configs.
func (c *Config) IsQuickBarShortcutEnabled() bool {
	if c == nil {
		return true
	}
	return !c.GetShortcutsDisabled() && c.IsPowerHUDEnabled()
}

// SetQuickBarShortcutEnabled atomically enables or disables the unified Quick Bar shortcut,
// synchronizing both legacy persistence fields so upgraded configs never stay half-disabled.
func (c *Config) SetQuickBarShortcutEnabled(enabled bool) {
	if c == nil {
		return
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	c.SetBool(ShortcutsDisabledPrefKey, !enabled)
	c.PowerHUDEnabled = enabled
	c.PowerHUDEnabledSet = true
	c.save()
}

// Quick bar auto-close timeout bounds (seconds) in 0.5s binary-exact increments.
const (
	DefaultPowerHUDTimeoutSeconds = 3.5
	MinPowerHUDTimeoutSeconds     = 2.0
	MaxPowerHUDTimeoutSeconds     = 5.0
	PowerHUDTimeoutStepSeconds    = 0.5
)

func normalizePowerHUDTimeoutSeconds(sec float64) float64 {
	if math.IsNaN(sec) || math.IsInf(sec, 0) || sec <= 0 {
		return DefaultPowerHUDTimeoutSeconds
	}
	if sec < MinPowerHUDTimeoutSeconds {
		return MinPowerHUDTimeoutSeconds
	}
	if sec > MaxPowerHUDTimeoutSeconds {
		return MaxPowerHUDTimeoutSeconds
	}
	return math.Round(sec/PowerHUDTimeoutStepSeconds) * PowerHUDTimeoutStepSeconds
}

// GetPowerHUDTimeoutSeconds returns the normalized quick bar idle auto-close timeout in seconds.
func (c *Config) GetPowerHUDTimeoutSeconds() float64 {
	if c == nil {
		return DefaultPowerHUDTimeoutSeconds
	}
	c.mu.RLock()
	defer c.mu.RUnlock()
	return normalizePowerHUDTimeoutSeconds(c.PowerHUDTimeoutSeconds)
}

// SetPowerHUDTimeoutSeconds clamps/snaps the quick bar idle timeout to [2.0, 5.0] in 0.5s steps and persists it.
func (c *Config) SetPowerHUDTimeoutSeconds(sec float64) {
	if c == nil {
		return
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	c.PowerHUDTimeoutSeconds = normalizePowerHUDTimeoutSeconds(sec)
	c.save()
}

// QuickBarStyleMode controls whether the floating Quick Bar displays progressive zone helper labels.
type QuickBarStyleMode int

const (
	QuickBarStyleAuto      QuickBarStyleMode = 0 // Show zone labels until QuickBarGraduationUses completed actions (default)
	QuickBarStyleCompact   QuickBarStyleMode = 1 // Always compact glass without zone headers
	QuickBarStyleLabeled   QuickBarStyleMode = 2 // Always display zone headers and ALL-mode hint
	QuickBarGraduationUses int               = 15
)

func (m QuickBarStyleMode) String() string {
	switch m {
	case QuickBarStyleAuto:
		return i18n.T("Auto (Hide labels after 15 uses)")
	case QuickBarStyleCompact:
		return i18n.T("Compact")
	case QuickBarStyleLabeled:
		return i18n.T("Always show labels")
	default:
		return i18n.T("Auto (Hide labels after 15 uses)")
	}
}

// GetQuickBarStyleOptions returns the localized dropdown labels for QuickBarStyleMode.
func GetQuickBarStyleOptions() []string {
	return []string{
		QuickBarStyleAuto.String(),
		QuickBarStyleCompact.String(),
		QuickBarStyleLabeled.String(),
	}
}

func normalizeQuickBarStyleMode(raw int) QuickBarStyleMode {
	mode := QuickBarStyleMode(raw)
	if mode < QuickBarStyleAuto || mode > QuickBarStyleLabeled {
		return QuickBarStyleAuto
	}
	return mode
}

// GetQuickBarStyleMode returns the persisted Quick Bar layout density mode (default: QuickBarStyleAuto).
func (c *Config) GetQuickBarStyleMode() QuickBarStyleMode {
	if c == nil {
		return QuickBarStyleAuto
	}
	c.mu.RLock()
	defer c.mu.RUnlock()
	return normalizeQuickBarStyleMode(int(c.QuickBarStyle))
}

// SetQuickBarStyleMode clamps and persists the Quick Bar layout density mode.
func (c *Config) SetQuickBarStyleMode(mode QuickBarStyleMode) {
	if c == nil {
		return
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	c.QuickBarStyle = normalizeQuickBarStyleMode(int(mode))
	c.save()
}

// GetQuickBarUseCount returns the number of completed Quick Bar feature actions.
func (c *Config) GetQuickBarUseCount() int {
	if c == nil {
		return 0
	}
	n := int(c.quickBarUses.Load())
	if n < 0 {
		return 0
	}
	return n
}

// RecordQuickBarAction increments the progressive Quick Bar onboarding counter in O(1).
// Once graduated past QuickBarGraduationUses, disk preference writes stop automatically.
func (c *Config) RecordQuickBarAction() {
	if c == nil {
		return
	}
	n := c.quickBarUses.Add(1)
	if c.Preferences != nil && n <= int64(QuickBarGraduationUses) {
		c.SetInt(QuickBarUseCountPrefKey, int(n))
	}
}

// ShouldShowQuickBarLabels reports whether the Quick Bar should render zone headers & ALL-mode hints.
func (c *Config) ShouldShowQuickBarLabels() bool {
	switch c.GetQuickBarStyleMode() {
	case QuickBarStyleCompact:
		return false
	case QuickBarStyleLabeled:
		return true
	default:
		return c.GetQuickBarUseCount() < QuickBarGraduationUses
	}
}

// GetStage2TriggerPreset returns the persisted Stage 2 summon trigger preset ID (empty means platform default).
func (c *Config) GetStage2TriggerPreset() string {
	if c == nil {
		return ""
	}
	c.mu.RLock()
	defer c.mu.RUnlock()
	return c.Stage2TriggerPreset
}

// SetStage2TriggerPreset persists the chosen Stage 2 summon trigger preset ID.
func (c *Config) SetStage2TriggerPreset(preset string) {
	if c == nil {
		return
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	c.Stage2TriggerPreset = strings.TrimSpace(preset)
	c.save()
}

// GetTier1DisabledActions returns a copy of the disabled Stage 1 action IDs.
func (c *Config) GetTier1DisabledActions() []string {
	if c == nil {
		return nil
	}
	c.mu.RLock()
	defer c.mu.RUnlock()
	out := make([]string, len(c.Tier1DisabledActions))
	copy(out, c.Tier1DisabledActions)
	return out
}

// IsTier1ActionEnabled reports whether a Stage 1 action ID (e.g. "frame", "favorite") is enabled.
func (c *Config) IsTier1ActionEnabled(actionID string) bool {
	if c == nil {
		return true
	}
	norm := strings.ToLower(strings.TrimSpace(actionID))
	c.mu.RLock()
	defer c.mu.RUnlock()
	for _, d := range c.Tier1DisabledActions {
		if d == norm {
			return false
		}
	}
	return true
}

// SetTier1ActionEnabled enables or disables one Stage 1 action ID and persists to config JSON.
func (c *Config) SetTier1ActionEnabled(actionID string, enabled bool) {
	if c == nil {
		return
	}
	norm := strings.ToLower(strings.TrimSpace(actionID))
	if norm == "" {
		return
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	filtered := make([]string, 0, len(c.Tier1DisabledActions)+1)
	for _, d := range c.Tier1DisabledActions {
		if d != norm {
			filtered = append(filtered, d)
		}
	}
	if !enabled {
		filtered = append(filtered, norm)
	}
	c.Tier1DisabledActions = normalizeActionIDs(filtered)
	c.save()
}

func normalizeActionIDs(in []string) []string {
	if len(in) == 0 {
		return nil
	}
	seen := make(map[string]bool, len(in))
	out := make([]string, 0, len(in))
	for _, s := range in {
		norm := strings.ToLower(strings.TrimSpace(s))
		if norm == "" || seen[norm] {
			continue
		}
		seen[norm] = true
		out = append(out, norm)
	}
	sort.Strings(out)
	return out
}

// GetMCPAccessMode returns the persisted MCP server access mode, clamped to Disabled in Spice Lite.
func (c *Config) GetMCPAccessMode() api.MCPAccessMode {
	if c == nil {
		return api.MCPAccessDisabled
	}
	c.mu.RLock()
	defer c.mu.RUnlock()
	if !c.editionPolicy.IsMCPAllowed() {
		return api.MCPAccessDisabled
	}
	return api.NormalizeMCPAccessMode(c.MCPAccessMode)
}

// SetMCPAccessMode normalizes and persists the MCP server access mode.
func (c *Config) SetMCPAccessMode(mode api.MCPAccessMode) {
	if c == nil {
		return
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	c.MCPAccessMode = string(api.NormalizeMCPAccessMode(string(mode)))
	c.save()
}

// GetMCPPort returns the persisted MCP server TCP port (normalized to DefaultMCPPort if unset/invalid).
func (c *Config) GetMCPPort() int {
	if c == nil {
		return api.DefaultMCPPort
	}
	c.mu.RLock()
	defer c.mu.RUnlock()
	return api.NormalizeMCPPort(c.MCPPort)
}

// SetMCPPort normalizes and persists the MCP server TCP port.
func (c *Config) SetMCPPort(port int) {
	if c == nil {
		return
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	c.MCPPort = api.NormalizeMCPPort(port)
	c.save()
}

// GetAssetManager returns the asset manager
func (c *Config) GetAssetManager() *asset.Manager {
	return c.assetMgr
}

// GetTuning returns a thread-safe value snapshot of the active engine tuning configuration.
func (c *Config) GetTuning() TuningConfig {
	if c == nil {
		return DefaultTuningConfig()
	}
	c.mu.RLock()
	t := c.Tuning
	c.mu.RUnlock()
	return t
}

// ReloadTuning refreshes c.Tuning from DefaultTuningConfig() overlaid with any optional tuning.json
// in Spice's working directory.
func (c *Config) ReloadTuning() {
	c.ReloadTuningFromDir(config.GetWorkingDir())
}

// ReloadTuningFromDir refreshes c.Tuning from DefaultTuningConfig() overlaid with any optional
// <dir>/tuning.json file.
func (c *Config) ReloadTuningFromDir(dir string) {
	if c == nil {
		return
	}
	loaded := LoadTuningConfig(dir)
	c.mu.Lock()
	c.Tuning = loaded
	c.mu.Unlock()
}

// SetUnlockAspectRatio sets the unlock aspect ratio flag.
func (c *Config) SetUnlockAspectRatio(enabled bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.SetBool("UnlockAspectRatio", enabled)
}

// SetSmartFitMode sets the smart fit mode.
func (c *Config) SetSmartFitMode(mode SmartFitMode) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.SetInt(SmartFitModePrefKey, int(mode))
}

func (c *Config) GetSmartFitMode() SmartFitMode {
	c.mu.RLock()
	defer c.mu.RUnlock()

	// Check if the new preference is set (check if key exists? Fyne prefs don't easily allow "exists" check without fallback)
	// We use -1 as a sentinel for "not set"
	val := c.IntWithFallback(SmartFitModePrefKey, -1)
	if val != -1 {
		return SmartFitMode(val)
	}

	// Migration Logic: Use the central SmartFitPrefKey constant
	smartFit := c.BoolWithFallback(SmartFitPrefKey, true)
	// Let's assume default "On" as per user experience.

	if !smartFit {
		return SmartFitOff
	}

	// Default to Quality (SmartFitNormal) so fresh installs pair cleanly with Balanced Virtual Framing,
	// while still migrating legacy users who explicitly enabled UnlockAspectRatio=true.
	unlock := c.BoolWithFallback("UnlockAspectRatio", false)
	if unlock {
		return SmartFitAggressive
	}
	return SmartFitNormal
}

// GetUnlockAspectRatio returns the unlock aspect ratio flag.
func (c *Config) GetUnlockAspectRatio() bool {
	c.mu.RLock()
	defer c.mu.RUnlock()
	return c.BoolWithFallback("UnlockAspectRatio", false)
}

// Save acquires c.mu and persists the current configuration to preferences.
func (c *Config) Save() {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.save()
}

// Save saves the current configuration to the user's config file
func (c *Config) save() {
	c.queryFilterEpoch.Add(1)
	// Don't lock the mutex here because we're already holding it in all calling functions
	// However, we MUST NOT block the calling functions (and Fyne's RLock polling) for the duration
	// of a massive JSON marshal. So we build a serialization object while under the current lock,
	// and then marshal that object.

	clone := &Config{
		VirtualFramingFallback: c.VirtualFramingFallback,
		VirtualFramingMode:     c.VirtualFramingMode,
		VirtualFramingModeSet:  c.VirtualFramingModeSet,
		MuseumFraming:          c.cloneMuseumFraming(),
		VirtualWallColor:       c.VirtualWallColor,
		VirtualPaperMatting:    c.VirtualPaperMatting,
		VirtualFrameSize:       c.VirtualFrameSize,
		PowerHUDEnabled:        c.PowerHUDEnabled,
		PowerHUDEnabledSet:     c.PowerHUDEnabledSet,
		PowerHUDTimeoutSeconds: c.PowerHUDTimeoutSeconds,
		QuickBarStyle:          c.QuickBarStyle,
		Stage2TriggerPreset:    c.Stage2TriggerPreset,
		MCPAccessMode:          c.MCPAccessMode,
		MCPPort:                c.MCPPort,
	}

	if len(c.Tier1DisabledActions) > 0 {
		clone.Tier1DisabledActions = make([]string, len(c.Tier1DisabledActions))
		copy(clone.Tier1DisabledActions, c.Tier1DisabledActions)
	}

	// Sync avoidMap to AvoidSet for JSON marshaling
	clone.AvoidSet = make(map[string]bool)
	c.avoidMap.Range(func(key, value interface{}) bool {
		clone.AvoidSet[key.(string)] = true
		return true
	})

	// Deep copy slices to avoid data races when marshaling in the background
	if c.Queries != nil {
		clone.Queries = cloneImageQueries(c.Queries)
	}

	if c.ImageQueries != nil {
		clone.ImageQueries = cloneImageQueries(c.ImageQueries)
	}

	if c.PexelsQueries != nil {
		clone.PexelsQueries = cloneImageQueries(c.PexelsQueries)
	}

	// Deep copy MonitorPauseStates map
	if c.MonitorPauseStates != nil {
		clone.MonitorPauseStates = make(map[string]bool)
		for k, v := range c.MonitorPauseStates {
			clone.MonitorPauseStates[k] = v
		}
	}

	// Deep copy KnownMonitors map
	if len(c.KnownMonitors) > 0 {
		clone.KnownMonitors = make(map[string]string, len(c.KnownMonitors))
		for k, v := range c.KnownMonitors {
			clone.KnownMonitors[k] = v
		}
	}

	// Deep copy ImageTuning map
	if len(c.ImageTuning) > 0 {
		clone.ImageTuning = cloneImageTuningMap(c.ImageTuning)
	}

	// Deep copy GameProcesses slice
	if c.GameProcesses != nil {
		clone.GameProcesses = make([]string, len(c.GameProcesses))
		copy(clone.GameProcesses, c.GameProcesses)
	}

	// Fast-path: spin off the actual marshaling/saving to a goroutine so the
	// caller's defer c.mu.Unlock() executes instantly and Fyne isn't blocked!
	// UPDATE: Removing goroutine to prevent "Stale Overwrite" race conditions where
	// multiple saves race to Preferences. Synchronous save is safe and fast here.
	data, err := json.MarshalIndent(clone, "", "  ") // Use indentation for readability
	if err != nil {
		log.Printf("Error encoding config data: %v", err)
		return
	}

	// SetString might internally lock Fyne preferences, but it's safe outside our own c.mu
	c.SetString(WallhavenConfigPrefKey, string(data))
}

// IsMonitorPaused returns true if the specified monitor is paused.
func (c *Config) IsMonitorPaused(devicePath string) bool {
	if devicePath == "" {
		return false
	}
	c.mu.RLock()
	defer c.mu.RUnlock()
	if c.MonitorPauseStates == nil {
		return false
	}
	return c.MonitorPauseStates[devicePath]
}

// SetMonitorPaused sets the pause state for a specific monitor.
func (c *Config) SetMonitorPaused(devicePath string, paused bool) {
	if devicePath == "" {
		return
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.MonitorPauseStates == nil {
		c.MonitorPauseStates = make(map[string]bool)
	}
	c.MonitorPauseStates[devicePath] = paused
	c.save()
}

func (c *Config) getQueriesByProvider(providerID string) []ImageQuery {
	c.mu.RLock()
	defer c.mu.RUnlock()
	var queries []ImageQuery
	for _, q := range c.Queries {
		if q.Provider == providerID {
			queries = append(queries, cloneImageQuery(q))
		}
	}
	return queries
}

// GetImageQueries returns a copy of the Wallhaven queries in a thread-safe manner.
func (c *Config) GetImageQueries() []ImageQuery {
	return c.getQueriesByProvider("Wallhaven")
}

// GetPexelsQueries returns a copy of the Pexels queries in a thread-safe manner.
func (c *Config) GetPexelsQueries() []ImageQuery {
	return c.getQueriesByProvider("Pexels")
}

// GetWikimediaQueries returns a copy of the Wikimedia queries in a thread-safe manner.
func (c *Config) GetWikimediaQueries() []ImageQuery {
	return c.getQueriesByProvider("Wikimedia")
}

// GetQueries returns a copy of all queries in a thread-safe manner.
func (c *Config) GetQueries() []ImageQuery {
	c.mu.RLock()
	defer c.mu.RUnlock()
	return cloneImageQueries(c.Queries)
}

// GetEffectiveQueries returns all queries after applying active EditionPolicy rules.
func (c *Config) GetEffectiveQueries(providerTypes map[string]provider.ProviderType) []ImageQuery {
	c.mu.RLock()
	defer c.mu.RUnlock()
	return c.editionPolicy.EffectiveQueries(c.Queries, providerTypes)
}

// GetEffectiveQueriesByProvider returns all queries for providerID after applying active EditionPolicy rules.
func (c *Config) GetEffectiveQueriesByProvider(providerID string) []ImageQuery {
	effective := c.GetEffectiveQueries(nil)
	var out []ImageQuery
	for _, q := range effective {
		if q.Provider == providerID {
			out = append(out, q)
		}
	}
	return out
}

// GetActiveQueries returns a copy of all active queries after applying active EditionPolicy rules.
func (c *Config) GetActiveQueries() []ImageQuery {
	c.mu.RLock()
	defer c.mu.RUnlock()
	return c.editionPolicy.EffectiveActiveQueries(c.Queries, nil)
}

// AddMetMuseumQuery adds a new Met Museum query.
func (c *Config) AddMetMuseumQuery(description, url string, active bool) (string, error) {
	return c.AddProviderQuery(description, url, "MetMuseum", active, false)
}

// RemoveMetMuseumQuery removes a Met Museum query.
func (c *Config) RemoveMetMuseumQuery(id string) error {
	return c.RemoveImageQuery(id)
}

// EnableMetMuseumQuery enables a Met Museum query.
func (c *Config) EnableMetMuseumQuery(id string) error {
	return c.EnableImageQuery(id)
}

// DisableMetMuseumQuery disables a Met Museum query.
func (c *Config) DisableMetMuseumQuery(id string) error {
	return c.DisableImageQuery(id)
}

// GetMetMuseumQueries returns a copy of the Met Museum queries.
func (c *Config) GetMetMuseumQueries() []ImageQuery {
	return c.getQueriesByProvider("MetMuseum")
}

// AddArtInstituteChicagoQuery adds a new AIC query.
func (c *Config) AddArtInstituteChicagoQuery(description, url string, active bool) (string, error) {
	return c.AddProviderQuery(description, url, "ArtInstituteChicago", active, false)
}

// EnableArtInstituteChicagoQuery enables an AIC query.
func (c *Config) EnableArtInstituteChicagoQuery(id string) error {
	return c.EnableImageQuery(id)
}

// DisableArtInstituteChicagoQuery disables an AIC query.
func (c *Config) DisableArtInstituteChicagoQuery(id string) error {
	return c.DisableImageQuery(id)
}

// GetArtInstituteChicagoQueries returns a copy of the AIC queries.
func (c *Config) GetArtInstituteChicagoQueries() []ImageQuery {
	return c.getQueriesByProvider("ArtInstituteChicago")
}

// AddStatensMuseumForKunstQuery adds a new SMK query.
func (c *Config) AddStatensMuseumForKunstQuery(description, url string, active bool) (string, error) {
	return c.AddProviderQuery(description, url, "StatensMuseumForKunst", active, false)
}

// EnableStatensMuseumForKunstQuery enables an SMK query.
func (c *Config) EnableStatensMuseumForKunstQuery(id string) error {
	return c.EnableImageQuery(id)
}

// DisableStatensMuseumForKunstQuery disables an SMK query.
func (c *Config) DisableStatensMuseumForKunstQuery(id string) error {
	return c.DisableImageQuery(id)
}

// GetStatensMuseumForKunstQueries returns a copy of the SMK queries.
func (c *Config) GetStatensMuseumForKunstQueries() []ImageQuery {
	return c.getQueriesByProvider("StatensMuseumForKunst")
}

// AddRijksmuseumQuery adds a new Rijksmuseum query.
func (c *Config) AddRijksmuseumQuery(description, url string, active bool) (string, error) {
	return c.AddProviderQuery(description, url, "Rijksmuseum", active, false)
}

// EnableRijksmuseumQuery enables a Rijksmuseum query.
func (c *Config) EnableRijksmuseumQuery(id string) error {
	return c.EnableImageQuery(id)
}

// DisableRijksmuseumQuery disables a Rijksmuseum query.
func (c *Config) DisableRijksmuseumQuery(id string) error {
	return c.DisableImageQuery(id)
}

// GetRijksmuseumQueries returns a copy of the Rijksmuseum queries.
func (c *Config) GetRijksmuseumQueries() []ImageQuery {
	return c.getQueriesByProvider("Rijksmuseum")
}

// AddClevelandMuseumQuery adds a new Cleveland Museum query.
func (c *Config) AddClevelandMuseumQuery(description, url string, active bool) (string, error) {
	return c.AddProviderQuery(description, url, "ClevelandMuseum", active, false)
}

// EnableClevelandMuseumQuery enables a Cleveland Museum query.
func (c *Config) EnableClevelandMuseumQuery(id string) error {
	return c.EnableImageQuery(id)
}

// DisableClevelandMuseumQuery disables a Cleveland Museum query.
func (c *Config) DisableClevelandMuseumQuery(id string) error {
	return c.DisableImageQuery(id)
}

// GetClevelandMuseumQueries returns a copy of the Cleveland Museum queries.
func (c *Config) GetClevelandMuseumQueries() []ImageQuery {
	return c.getQueriesByProvider("ClevelandMuseum")
}

// SetWallhavenSyncEnabled sets whether Wallhaven sync is enabled.
func (c *Config) SetWallhavenSyncEnabled(enabled bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	log.Debugf("Config: Setting WallhavenSyncEnabled to: %v", enabled)
	c.SetBool(WallhavenSyncEnabledPrefKey, enabled)
}

// GetWallhavenSyncEnabled returns whether Wallhaven sync is enabled.
// In Spice Lite it always returns false without modifying stored preferences.
func (c *Config) GetWallhavenSyncEnabled() bool {
	c.mu.RLock()
	defer c.mu.RUnlock()
	if c.editionPolicy.Lite {
		return false
	}
	return c.BoolWithFallback(WallhavenSyncEnabledPrefKey, false)
}

// SetWallhavenUsername sets the Wallhaven username for sync.
func (c *Config) SetWallhavenUsername(username string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	log.Debugf("Config: Setting WallhavenUsername to: '%s'", username)
	c.SetString(WallhavenUsernamePrefKey, username)
}

// GetWallhavenUsername returns the Wallhaven username for sync.
func (c *Config) GetWallhavenUsername() string {
	c.mu.RLock()
	defer c.mu.RUnlock()
	return c.StringWithFallback(WallhavenUsernamePrefKey, "")
}

// SetLogLevel sets the log level for the application.
func (c *Config) SetLogLevel(level string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.SetString(LogLevelPrefKey, level)
}

// GetLogLevel returns the log level for the application.
func (c *Config) GetLogLevel() string {
	c.mu.RLock()
	defer c.mu.RUnlock()
	return c.StringWithFallback(LogLevelPrefKey, "info")
}

// SetMaxConcurrentProcessors sets the maximum number of concurrent processors.
func (c *Config) SetMaxConcurrentProcessors(max int) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.SetInt(MaxConcurrentProcessorsPrefKey, max)
}

// GetMaxConcurrentProcessors returns the maximum number of concurrent processors.
func (c *Config) GetMaxConcurrentProcessors() int {
	c.mu.RLock()
	defer c.mu.RUnlock()
	return c.IntWithFallback(MaxConcurrentProcessorsPrefKey, 0)
}

// AddNationalPalaceMuseumQuery adds a new National Palace Museum query.
func (c *Config) AddNationalPalaceMuseumQuery(description, url string, active bool) (string, error) {
	return c.AddProviderQuery(description, url, "NationalPalaceMuseum", active, false)
}

func (c *Config) GetMuseumFraming(providerID string) bool {
	c.mu.RLock()
	defer c.mu.RUnlock()
	if c.MuseumFraming == nil {
		return false
	}
	return c.MuseumFraming[providerID]
}

func (c *Config) SetMuseumFraming(providerID string, enabled bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.MuseumFraming == nil {
		c.MuseumFraming = make(map[string]bool)
	}
	c.MuseumFraming[providerID] = enabled
	c.save()
}

func (c *Config) GetVirtualFramingMode() VirtualFramingMode {
	c.mu.RLock()
	defer c.mu.RUnlock()
	if !c.VirtualFramingFallback {
		return FramingOff
	}
	if c.VirtualFramingModeSet {
		if c.VirtualFramingMode < FramingOff || c.VirtualFramingMode > FramingAggressive {
			return FramingBalanced
		}
		return c.VirtualFramingMode
	}
	return FramingAggressive
}

func (c *Config) SetVirtualFramingMode(mode VirtualFramingMode) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if mode < FramingOff || mode > FramingAggressive {
		mode = FramingBalanced
	}
	c.VirtualFramingMode = mode
	c.VirtualFramingModeSet = true
	c.VirtualFramingFallback = mode != FramingOff
	c.save()
}

func (c *Config) GetVirtualWallColor() VirtualWallMode {
	c.mu.RLock()
	defer c.mu.RUnlock()
	return c.VirtualWallColor
}

func (c *Config) SetVirtualWallColor(mode VirtualWallMode) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.VirtualWallColor = mode
	c.save()
}

func (c *Config) GetVirtualPaperMatting() bool {
	c.mu.RLock()
	defer c.mu.RUnlock()
	return c.VirtualPaperMatting
}

func (c *Config) SetVirtualPaperMatting(enabled bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.VirtualPaperMatting = enabled
	c.save()
}

func (c *Config) GetVirtualFrameSize() float64 {
	c.mu.RLock()
	defer c.mu.RUnlock()
	if c.VirtualFrameSize <= 0 {
		return 0.85
	}
	return c.VirtualFrameSize
}

func (c *Config) SetVirtualFrameSize(size float64) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.VirtualFrameSize = size
	c.save()
}

// BuildProcessingFlags constructs the canonical processing-mode flag map shared by
// ProcessImageJob (downloader.go) and syncStoreWithConfig (wallpaper.go).
func (c *Config) BuildProcessingFlags() map[string]bool {
	mode := c.GetSmartFitMode()
	framingMode := c.GetVirtualFramingMode()
	frameSize := c.GetVirtualFrameSize()
	wallColor := c.GetVirtualWallColor()
	matting := c.GetVirtualPaperMatting()

	flags := map[string]bool{
		"SmartFit":                               c.GetSmartFit(),
		"FitFlexibility":                         mode == SmartFitAggressive,
		"FitQuality":                             mode == SmartFitNormal,
		"FaceCrop":                               c.GetFaceCropEnabled(),
		"FaceBoost":                              c.GetFaceBoostEnabled(),
		"FrameFallback":                          framingMode != FramingOff,
		"FrameMiter3D":                           framingMode != FramingOff,
		"FrameArchetypesV1":                      framingMode != FramingOff,
		"FrameBalanced":                          framingMode == FramingBalanced,
		"FrameAggressive":                        framingMode == FramingAggressive,
		"WallNeutral":                            wallColor == WallNeutral,
		"Matting":                                matting,
		fmt.Sprintf("FrameSize_%.2f", frameSize): true,
	}

	defTuning := DefaultTuningConfig()
	c.mu.RLock()
	t := c.Tuning
	if t.effectiveMaxQualityCropLoss() != defTuning.MaxQualityCropLoss ||
		t.effectiveFlexibilityAbsoluteMaxLoss() != defTuning.FlexibilityAbsoluteMaxLoss {
		flags[fmt.Sprintf("TuningCrop_%.3f_%.3f",
			t.effectiveMaxQualityCropLoss(),
			t.effectiveFlexibilityAbsoluteMaxLoss())] = true
	}
	if t.effectiveBalancedFramingMinShapeFit() != defTuning.BalancedFramingMinShapeFit ||
		t.effectiveAggressiveFramingMinShapeFit() != defTuning.AggressiveFramingMinShapeFit {
		flags[fmt.Sprintf("TuningFrame_%.3f_%.3f",
			t.effectiveBalancedFramingMinShapeFit(),
			t.effectiveAggressiveFramingMinShapeFit())] = true
	}
	if t.effectiveFaceDetectConfidence() != defTuning.FaceDetectConfidence {
		flags[fmt.Sprintf("TuningFace_%.1f", t.effectiveFaceDetectConfidence())] = true
	}
	for provID, enabled := range c.MuseumFraming {
		if enabled {
			flags["MuseumFraming:"+provID] = true
		}
	}
	c.mu.RUnlock()

	return flags
}

func (c *Config) cloneMuseumFraming() map[string]bool {
	if c.MuseumFraming == nil {
		return nil
	}
	m := make(map[string]bool)
	for k, v := range c.MuseumFraming {
		m[k] = v
	}
	return m
}

// -------------------------------------------------------------------------
//  Activity Gate Preferences (Milestone 3.0 Engine Intelligence)
// -------------------------------------------------------------------------

// GetPauseWhenBusy returns whether rotation should pause during fullscreen apps/games.
func (c *Config) GetPauseWhenBusy() bool {
	c.mu.RLock()
	defer c.mu.RUnlock()
	return c.BoolWithFallback(PauseWhenBusyPrefKey, true)
}

// SetPauseWhenBusy sets the pause when busy preference.
func (c *Config) SetPauseWhenBusy(v bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.SetBool(PauseWhenBusyPrefKey, v)
}

// GetBatterySaver returns whether rotation should pause on low battery.
func (c *Config) GetBatterySaver() bool {
	c.mu.RLock()
	defer c.mu.RUnlock()
	return c.BoolWithFallback(BatterySaverPrefKey, true)
}

// SetBatterySaver sets the battery saver preference.
func (c *Config) SetBatterySaver(v bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.SetBool(BatterySaverPrefKey, v)
}

// GetBatterySaverLevel returns the dropdown index (0=10%, 1=15%, 2=20%, 3=25%).
func (c *Config) GetBatterySaverLevel() int {
	c.mu.RLock()
	defer c.mu.RUnlock()
	return c.IntWithFallback(BatterySaverLevelPrefKey, 2)
}

// SetBatterySaverLevel sets the battery saver level index.
func (c *Config) SetBatterySaverLevel(idx int) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.SetInt(BatterySaverLevelPrefKey, idx)
}

// BatterySaverThresholdPct converts the level index to an integer percentage.
func (c *Config) BatterySaverThresholdPct() int {
	switch c.GetBatterySaverLevel() {
	case 0:
		return 10
	case 1:
		return 15
	case 2:
		return 20
	case 3:
		return 25
	default:
		return 20
	}
}

// GetGameMode returns whether manual Game Mode is forced on.
func (c *Config) GetGameMode() bool {
	c.mu.RLock()
	defer c.mu.RUnlock()
	return c.BoolWithFallback(GameModePrefKey, false)
}

// SetGameMode sets manual Game Mode.
func (c *Config) SetGameMode(v bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.SetBool(GameModePrefKey, v)
}

// normalizeGameProcesses trims, extracts basenames, removes blanks, and deduplicates
// executable names case-insensitively while preserving order.
func normalizeGameProcesses(items []string) []string {
	out := make([]string, 0, len(items))
	for _, raw := range items {
		p := strings.TrimRight(strings.TrimSpace(raw), `/\`)
		if p == "" {
			continue
		}
		if i := strings.LastIndexAny(p, `/\`); i >= 0 {
			p = strings.TrimSpace(p[i+1:])
		}
		if p == "" || p == "." {
			continue
		}
		if activity.MatchesProcessList(p, strings.Join(out, ", ")) {
			continue
		}
		out = append(out, p)
	}
	return out
}

// GetGameProcesses returns a thread-safe copy of the configured game/app executable list.
func (c *Config) GetGameProcesses() []string {
	c.mu.RLock()
	defer c.mu.RUnlock()
	if len(c.GameProcesses) > 0 {
		cp := make([]string, len(c.GameProcesses))
		copy(cp, c.GameProcesses)
		return cp
	}
	raw := c.StringWithFallback(GateGameProcessesPrefKey, "")
	if raw == "" {
		return []string{}
	}
	return normalizeGameProcesses(strings.Split(raw, ","))
}

// SetGameProcesses replaces and persists the configured game/app executable list.
func (c *Config) SetGameProcesses(procs []string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.GameProcesses = normalizeGameProcesses(procs)
	c.SetString(GateGameProcessesPrefKey, strings.Join(c.GameProcesses, ", "))
	c.save()
}

// AddGameProcess adds an executable name to the game allowlist and persists it.
func (c *Config) AddGameProcess(exe string) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	cleaned := normalizeGameProcesses([]string{exe})
	if len(cleaned) == 0 {
		return fmt.Errorf("invalid executable name")
	}
	target := cleaned[0]
	current := c.GameProcesses
	if len(current) == 0 {
		if raw := c.StringWithFallback(GateGameProcessesPrefKey, ""); raw != "" {
			current = normalizeGameProcesses(strings.Split(raw, ","))
		}
	}
	if activity.MatchesProcessList(target, strings.Join(current, ", ")) {
		return nil
	}
	c.GameProcesses = append(append([]string{}, current...), target)
	c.SetString(GateGameProcessesPrefKey, strings.Join(c.GameProcesses, ", "))
	c.save()
	return nil
}

// RemoveGameProcess removes an executable name from the game allowlist and persists it.
func (c *Config) RemoveGameProcess(exe string) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	current := c.GameProcesses
	if len(current) == 0 {
		if raw := c.StringWithFallback(GateGameProcessesPrefKey, ""); raw != "" {
			current = normalizeGameProcesses(strings.Split(raw, ","))
		}
	}
	kept := make([]string, 0, len(current))
	for _, item := range current {
		if activity.MatchesProcessList(item, exe) {
			continue
		}
		kept = append(kept, item)
	}
	c.GameProcesses = kept
	c.SetString(GateGameProcessesPrefKey, strings.Join(c.GameProcesses, ", "))
	c.save()
	return nil
}

// GetGateGameProcesses returns the comma-separated process allowlist.
func (c *Config) GetGateGameProcesses() string {
	c.mu.RLock()
	defer c.mu.RUnlock()
	if len(c.GameProcesses) > 0 {
		return strings.Join(c.GameProcesses, ", ")
	}
	return c.StringWithFallback(GateGameProcessesPrefKey, "")
}

// SetGateGameProcesses sets the process allowlist.
func (c *Config) SetGateGameProcesses(v string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.GameProcesses = normalizeGameProcesses(strings.Split(v, ","))
	c.SetString(GateGameProcessesPrefKey, strings.Join(c.GameProcesses, ", "))
	c.save()
}

// GetGateGraceMinutes returns minutes to ignore busy after a manual unpause.
func (c *Config) GetGateGraceMinutes() int {
	c.mu.RLock()
	defer c.mu.RUnlock()
	return c.IntWithFallback(GateGraceMinutesPrefKey, 2)
}

// SetGateGraceMinutes sets the grace period.
func (c *Config) SetGateGraceMinutes(mins int) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.SetInt(GateGraceMinutesPrefKey, mins)
}

// -------------------------------------------------------------------------
//  Per-Display Query & Collection Targeting (v2.9)
// -------------------------------------------------------------------------

func cloneImageQuery(q ImageQuery) ImageQuery {
	if len(q.TargetMonitors) > 0 {
		cp := make([]string, len(q.TargetMonitors))
		copy(cp, q.TargetMonitors)
		q.TargetMonitors = cp
	} else {
		q.TargetMonitors = nil
	}
	return q
}

func cloneImageQueries(src []ImageQuery) []ImageQuery {
	out := make([]ImageQuery, len(src))
	for i, q := range src {
		out[i] = cloneImageQuery(q)
	}
	return out
}

// normalizeTargetMonitors trims, removes blanks, deduplicates, and sorts monitor keys.
// An empty result returns nil (representing "All Displays").
func normalizeTargetMonitors(monitors []string) []string {
	if len(monitors) == 0 {
		return nil
	}
	seen := make(map[string]bool, len(monitors))
	var out []string
	for _, raw := range monitors {
		m := strings.TrimSpace(raw)
		if m == "" || seen[m] {
			continue
		}
		seen[m] = true
		out = append(out, m)
	}
	if len(out) == 0 {
		return nil
	}
	sort.Strings(out)
	return out
}

// GetQueryFilterEpoch returns the current query-filter generation counter.
// MonitorControllers compare this lock-free atomic value to avoid unnecessary
// shuffle deck reconciliations during steady-state wallpaper rotations.
func (c *Config) GetQueryFilterEpoch() uint64 {
	return c.queryFilterEpoch.Load()
}

// DisallowedQueriesForMonitor evaluates all configured queries under a single RLock
// and returns whether any query has per-display scoping enabled, plus the set of
// query IDs explicitly excluded from monitorKey. When scoped is false, disallowed is nil.
func (c *Config) DisallowedQueriesForMonitor(monitorKey string) (bool, map[string]bool) {
	c.mu.RLock()
	defer c.mu.RUnlock()
	if !c.editionPolicy.IsDisplayPinningAllowed() {
		return false, nil
	}

	monitorKey = strings.TrimSpace(monitorKey)
	scoped := false
	var disallowed map[string]bool
	for _, q := range c.Queries {
		if len(q.TargetMonitors) == 0 {
			continue
		}
		scoped = true
		allowed := false
		if monitorKey != "" {
			for _, t := range q.TargetMonitors {
				if t == monitorKey {
					allowed = true
					break
				}
			}
		}
		if !allowed {
			if disallowed == nil {
				disallowed = make(map[string]bool, 4)
			}
			disallowed[q.ID] = true
		}
	}
	return scoped, disallowed
}

// HasMonitorScopedQueries reports whether at least one configured query has
// a non-empty TargetMonitors filter. Fast O(Q) check with zero allocations.
func (c *Config) HasMonitorScopedQueries() bool {
	c.mu.RLock()
	defer c.mu.RUnlock()
	if !c.editionPolicy.IsDisplayPinningAllowed() {
		return false
	}
	for _, q := range c.Queries {
		if len(q.TargetMonitors) > 0 {
			return true
		}
	}
	return false
}

// GetQueryTargetMonitors returns a defensive copy of the target monitor keys for queryID.
// Nil or empty slice means "All Displays".
func (c *Config) GetQueryTargetMonitors(queryID string) []string {
	c.mu.RLock()
	defer c.mu.RUnlock()
	if !c.editionPolicy.IsDisplayPinningAllowed() {
		return nil
	}
	idx, err := c.findQueryIndex(queryID)
	if err != nil {
		return nil
	}
	return cloneImageQuery(c.Queries[idx]).TargetMonitors
}

// SetQueryTargetMonitors updates and persists the target monitor keys for queryID.
// Passing nil or an empty slice resets the query to "All Displays".
func (c *Config) SetQueryTargetMonitors(queryID string, targetMonitors []string) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	normalized := normalizeTargetMonitors(targetMonitors)
	if len(normalized) > 0 && !c.editionPolicy.IsDisplayPinningAllowed() {
		return ErrEditionLimit
	}
	idx, err := c.findQueryIndex(queryID)
	if err != nil {
		return err
	}
	c.Queries[idx].TargetMonitors = normalized
	c.save()
	return nil
}

// SetOrCreateCuratedQueryActive enables or disables a curated museum entry by (providerID, urlKey),
// creating it if needed while preserving any pre-configured TargetMonitors.
func (c *Config) SetOrCreateCuratedQueryActive(description, urlKey, providerID string, active bool) (string, error) {
	c.mu.Lock()
	if active && !c.editionPolicy.IsProviderAllowed(providerID) {
		c.mu.Unlock()
		return "", ErrEditionLimit
	}

	var fireEnabled, fireDisabled string
	var resultID string
	foundIdx := -1
	for i := range c.Queries {
		if c.Queries[i].Provider == providerID && c.Queries[i].URL == urlKey {
			foundIdx = i
			resultID = c.Queries[i].ID
			break
		}
	}

	if active {
		if group, maxActive := c.editionPolicy.QuotaGroup(providerID, nil); maxActive > 0 {
			if c.countActiveInQuotaGroupLocked(group, resultID) >= maxActive {
				c.mu.Unlock()
				return "", ErrEditionLimit
			}
		}
	}

	if foundIdx >= 0 {
		if c.Queries[foundIdx].Active != active {
			c.Queries[foundIdx].Active = active
			c.save()
			if active {
				fireEnabled = resultID
			} else {
				fireDisabled = resultID
			}
		}
	} else if active {
		id := GenerateQueryID(providerID + ":" + urlKey)
		newQ := ImageQuery{
			ID:          id,
			Description: description,
			URL:         urlKey,
			Active:      true,
			Provider:    providerID,
			Managed:     false,
		}
		c.Queries = append([]ImageQuery{newQ}, c.Queries...)
		c.save()
		resultID = id
		fireEnabled = id
	}

	enabledCB := c.QueryEnabledCallback
	disabledCB := c.QueryDisabledCallback
	c.mu.Unlock()

	if fireEnabled != "" && enabledCB != nil {
		go enabledCB(fireEnabled)
	}
	if fireDisabled != "" && disabledCB != nil {
		go disabledCB(fireDisabled)
	}
	return resultID, nil
}

// DisableQuotaGroupQueries deactivates all currently active allowed queries in the specified
// QuotaGroup in a single save, without deleting saved queries or mutating locked/managed entries.
func (c *Config) DisableQuotaGroupQueries(group string) {
	if group == "" {
		return
	}
	c.mu.Lock()
	var disabledIDs []string
	for i := range c.Queries {
		q := c.Queries[i]
		if !q.Active || !c.editionPolicy.IsProviderAllowed(q.Provider) || !c.editionPolicy.IsWallhavenQueryAllowed(q) {
			continue
		}
		if g, _ := c.editionPolicy.QuotaGroup(q.Provider, nil); g == group {
			c.Queries[i].Active = false
			disabledIDs = append(disabledIDs, q.ID)
		}
	}
	if len(disabledIDs) > 0 {
		c.save()
	}
	disabledCB := c.QueryDisabledCallback
	c.mu.Unlock()

	if disabledCB != nil {
		for _, id := range disabledIDs {
			go disabledCB(id)
		}
	}
}

// DisableAllMuseumQueries deactivates all currently active museum collection queries in a single save.
func (c *Config) DisableAllMuseumQueries() {
	c.DisableQuotaGroupQueries(QuotaGroupMuseum)
}

// DisableAllLocalFolderQueries deactivates all currently active LocalFolder queries in a single save.
func (c *Config) DisableAllLocalFolderQueries() {
	c.DisableQuotaGroupQueries(QuotaGroupLocalFolder)
}

// SetOrCreateCuratedQueryTargets updates TargetMonitors for a curated museum entry by (providerID, urlKey).
// If the entry has not been enabled yet and targetMonitors is non-empty, it creates an inactive query
// record so the display assignment is persisted without activating the collection.
func (c *Config) SetOrCreateCuratedQueryTargets(description, urlKey, providerID string, targetMonitors []string) (string, error) {
	c.mu.Lock()
	defer c.mu.Unlock()

	normalized := normalizeTargetMonitors(targetMonitors)
	if len(normalized) > 0 && !c.editionPolicy.IsDisplayPinningAllowed() {
		return "", ErrEditionLimit
	}
	for i := range c.Queries {
		if c.Queries[i].Provider == providerID && c.Queries[i].URL == urlKey {
			c.Queries[i].TargetMonitors = normalized
			c.save()
			return c.Queries[i].ID, nil
		}
	}

	if len(normalized) == 0 {
		return "", nil
	}

	id := GenerateQueryID(providerID + ":" + urlKey)
	newQ := ImageQuery{
		ID:             id,
		Description:    description,
		URL:            urlKey,
		Active:         false,
		Provider:       providerID,
		Managed:        false,
		TargetMonitors: normalized,
	}
	c.Queries = append([]ImageQuery{newQ}, c.Queries...)
	c.save()
	return id, nil
}

// IsQueryAllowedOnMonitor reports whether images from queryID are eligible to appear on monitorKey.
// Empty queryID, unknown queryID, or empty TargetMonitors means allowed on all monitors ("All Displays").
func (c *Config) IsQueryAllowedOnMonitor(queryID, monitorKey string) bool {
	if queryID == "" {
		return true
	}
	c.mu.RLock()
	defer c.mu.RUnlock()
	if !c.editionPolicy.IsDisplayPinningAllowed() {
		return true
	}
	idx, err := c.findQueryIndex(queryID)
	if err != nil {
		return true
	}
	targets := c.Queries[idx].TargetMonitors
	if len(targets) == 0 {
		return true
	}
	monitorKey = strings.TrimSpace(monitorKey)
	if monitorKey == "" {
		return false
	}
	for _, t := range targets {
		if t == monitorKey {
			return true
		}
	}
	return false
}

// RecordKnownMonitors caches user-friendly labels for detected monitors and migrates
// any legacy name-keyed MonitorPauseStates to stable DevicePath keys when unambiguous.
func (c *Config) RecordKnownMonitors(monitors []Monitor) {
	if len(monitors) == 0 {
		return
	}
	c.mu.Lock()
	defer c.mu.Unlock()

	if c.KnownMonitors == nil {
		c.KnownMonitors = make(map[string]string)
	}
	c.ImageTuning = normalizePersistedImageTuning(c.ImageTuning)

	nameCounts := make(map[string]int, len(monitors))
	for _, m := range monitors {
		if name := strings.TrimSpace(m.Name); name != "" {
			nameCounts[name]++
		}
	}

	dirty := false
	for _, m := range monitors {
		key := m.DeviceKey()
		if key == "" {
			continue
		}
		label := m.DisplayLabel()
		if w, h := m.Rect.Dx(), m.Rect.Dy(); w > 0 && h > 0 {
			label = fmt.Sprintf("%s (%dx%d)", label, w, h)
		}
		if c.KnownMonitors[key] != label {
			c.KnownMonitors[key] = label
			dirty = true
		}

		// Migrate legacy localizedName pause states (e.g. macOS pre-v2.9) when unambiguous
		name := strings.TrimSpace(m.Name)
		if name != "" && name != key && nameCounts[name] == 1 && c.MonitorPauseStates != nil {
			if paused, exists := c.MonitorPauseStates[name]; exists {
				if _, alreadyNew := c.MonitorPauseStates[key]; !alreadyNew {
					c.MonitorPauseStates[key] = paused
				}
				delete(c.MonitorPauseStates, name)
				dirty = true
			}
		}
	}

	if dirty {
		c.save()
	}
}

// GetKnownMonitors returns a defensive copy of cached monitor key -> label mappings.
func (c *Config) GetKnownMonitors() map[string]string {
	c.mu.RLock()
	defer c.mu.RUnlock()
	out := make(map[string]string, len(c.KnownMonitors))
	for k, v := range c.KnownMonitors {
		out[k] = v
	}
	return out
}

// MaxPersistedImageTunings bounds durable per-image tuning entries in Config JSON.
const MaxPersistedImageTunings = 2048

func normalizeTuningOptions(opts provider.TuningOptions) provider.TuningOptions {
	if opts.Anchor == 0 {
		opts.Anchor = provider.AnchorAuto
	}
	return opts
}

func isDefaultTuningOptions(opts provider.TuningOptions) bool {
	return normalizeTuningOptions(opts) == provider.TuningOptions{Anchor: provider.AnchorAuto}
}

func mergeMissingTuningMap(img *provider.Image, src map[string]provider.TuningOptions) {
	if img == nil || len(src) == 0 {
		return
	}
	for resKey, opts := range src {
		if resKey == "" || isDefaultTuningOptions(opts) {
			continue
		}
		if img.Tuning == nil {
			img.Tuning = make(map[string]provider.TuningOptions)
		}
		if existing, exists := img.Tuning[resKey]; !exists || isDefaultTuningOptions(existing) {
			img.Tuning[resKey] = normalizeTuningOptions(opts)
		}
	}
}

func cloneImageTuningMap(src map[string]map[string]provider.TuningOptions) map[string]map[string]provider.TuningOptions {
	if len(src) == 0 {
		return make(map[string]map[string]provider.TuningOptions)
	}
	out := make(map[string]map[string]provider.TuningOptions, len(src))
	for id, resMap := range src {
		if len(resMap) == 0 {
			continue
		}
		inner := make(map[string]provider.TuningOptions, len(resMap))
		for resKey, opts := range resMap {
			inner[resKey] = normalizeTuningOptions(opts)
		}
		out[id] = inner
	}
	return out
}

func normalizePersistedImageTuning(raw map[string]map[string]provider.TuningOptions) map[string]map[string]provider.TuningOptions {
	out := make(map[string]map[string]provider.TuningOptions)
	for rawID, resMap := range raw {
		canonID := canonicalWallpaperID(strings.TrimSpace(rawID))
		if canonID == "" || len(resMap) == 0 {
			continue
		}
		for resKey, opts := range resMap {
			rk := strings.TrimSpace(resKey)
			if rk == "" || isDefaultTuningOptions(opts) {
				continue
			}
			if out[canonID] == nil {
				out[canonID] = make(map[string]provider.TuningOptions)
			}
			out[canonID][rk] = normalizeTuningOptions(opts)
		}
	}
	trimImageTuningCap(out, "")
	return out
}

func trimImageTuningCap(m map[string]map[string]provider.TuningOptions, keepID string) {
	if len(m) <= MaxPersistedImageTunings {
		return
	}
	keys := make([]string, 0, len(m))
	for k := range m {
		if k != keepID {
			keys = append(keys, k)
		}
	}
	sort.Strings(keys)
	for len(m) > MaxPersistedImageTunings && len(keys) > 0 {
		delete(m, keys[0])
		keys = keys[1:]
	}
}

// GetImageTuning returns a defensive copy of persisted per-resolution TuningOptions for canonicalWallpaperID(id).
func (c *Config) GetImageTuning(id string) map[string]provider.TuningOptions {
	if c == nil {
		return nil
	}
	canonID := canonicalWallpaperID(strings.TrimSpace(id))
	if canonID == "" {
		return nil
	}
	c.mu.RLock()
	defer c.mu.RUnlock()
	resMap := c.ImageTuning[canonID]
	if len(resMap) == 0 {
		return nil
	}
	out := make(map[string]provider.TuningOptions, len(resMap))
	for k, v := range resMap {
		out[k] = normalizeTuningOptions(v)
	}
	return out
}

// SetImageTuning persists (or clears when default) per-resolution TuningOptions under canonicalWallpaperID(id).
func (c *Config) SetImageTuning(id, resKey string, opts provider.TuningOptions) {
	if c == nil {
		return
	}
	canonID := canonicalWallpaperID(strings.TrimSpace(id))
	rk := strings.TrimSpace(resKey)
	if canonID == "" || rk == "" {
		return
	}
	normOpts := normalizeTuningOptions(opts)
	isDefault := isDefaultTuningOptions(normOpts)

	c.mu.Lock()
	defer c.mu.Unlock()
	if isDefault {
		resMap, exists := c.ImageTuning[canonID]
		if !exists {
			return
		}
		if _, hasRes := resMap[rk]; !hasRes {
			return
		}
		delete(resMap, rk)
		if len(resMap) == 0 {
			delete(c.ImageTuning, canonID)
		}
		c.save()
		return
	}

	if c.ImageTuning == nil {
		c.ImageTuning = make(map[string]map[string]provider.TuningOptions)
	}
	if existing, ok := c.ImageTuning[canonID][rk]; ok && existing == normOpts {
		return
	}
	if c.ImageTuning[canonID] == nil {
		c.ImageTuning[canonID] = make(map[string]provider.TuningOptions)
	}
	c.ImageTuning[canonID][rk] = normOpts
	trimImageTuningCap(c.ImageTuning, canonID)
	c.save()
}

// SeedImageTunings merges harvested store tunings into durable Config.ImageTuning (without overwriting
// existing durable entries), saving at most once and returning a defensive copy of the merged map.
func (c *Config) SeedImageTunings(harvested map[string]map[string]provider.TuningOptions) map[string]map[string]provider.TuningOptions {
	if c == nil {
		return nil
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.ImageTuning == nil {
		c.ImageTuning = make(map[string]map[string]provider.TuningOptions)
	}
	dirty := false
	for rawID, resMap := range harvested {
		canonID := canonicalWallpaperID(strings.TrimSpace(rawID))
		if canonID == "" || len(resMap) == 0 {
			continue
		}
		for resKey, opts := range resMap {
			rk := strings.TrimSpace(resKey)
			if rk == "" || isDefaultTuningOptions(opts) {
				continue
			}
			if _, exists := c.ImageTuning[canonID][rk]; !exists {
				if c.ImageTuning[canonID] == nil {
					c.ImageTuning[canonID] = make(map[string]provider.TuningOptions)
				}
				c.ImageTuning[canonID][rk] = normalizeTuningOptions(opts)
				dirty = true
			}
		}
	}
	if dirty {
		trimImageTuningCap(c.ImageTuning, "")
		c.save()
	}
	return cloneImageTuningMap(c.ImageTuning)
}
