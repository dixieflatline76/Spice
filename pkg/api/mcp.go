package api

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"

	"github.com/dixieflatline76/Spice/v3/config"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// MCPMonitorStatus describes the live wallpaper state of a connected display.
type MCPMonitorStatus struct {
	DisplayNumber int      `json:"display_number"`
	MonitorID     int      `json:"monitor_id"`
	Name          string   `json:"name"`
	Width         int      `json:"width"`
	Height        int      `json:"height"`
	Primary       bool     `json:"primary"`
	Paused        bool     `json:"paused"`
	FocusMode     bool     `json:"focus_mode"`
	WallpaperID   string   `json:"wallpaper_id,omitempty"`
	Provider      string   `json:"provider,omitempty"`
	Title         string   `json:"title,omitempty"`
	Artist        string   `json:"artist,omitempty"`
	Year          string   `json:"year,omitempty"`
	Description   string   `json:"description,omitempty"`
	Tags          []string `json:"tags,omitempty"`
	Attribution   string   `json:"attribution,omitempty"`
	ViewURL       string   `json:"view_url,omitempty"`
	Favorited     bool     `json:"favorited"`
	VirtualFramed bool     `json:"virtual_framed"`
	CropAnchor    string   `json:"crop_anchor,omitempty"`
}

// MCPStateSnapshot describes the overall Spice engine state across all connected displays.
type MCPStateSnapshot struct {
	FocusModeActive    bool               `json:"focus_mode_active"`
	ActivitySuppressed bool               `json:"activity_suppressed"`
	FrequencyMinutes   int                `json:"frequency_minutes"`
	SmartFitMode       string             `json:"smart_fit_mode"`
	Displays           []MCPMonitorStatus `json:"displays"`
}

// MCPWallpaperImage holds a downscaled JPEG preview and metadata for vision-capable MCP clients.
type MCPWallpaperImage struct {
	DisplayNumber int    `json:"display_number"`
	DisplayName   string `json:"display_name"`
	WallpaperID   string `json:"wallpaper_id"`
	Variant       string `json:"variant"` // "fitted" or "original"
	SourceWidth   int    `json:"source_width"`
	SourceHeight  int    `json:"source_height"`
	PreviewWidth  int    `json:"preview_width"`
	PreviewHeight int    `json:"preview_height"`
	MIMEType      string `json:"mime_type"`
	VirtualFramed bool   `json:"virtual_framed"`
	CropAnchor    string `json:"crop_anchor,omitempty"`
	VisionNote    string `json:"vision_note,omitempty"`
	JPEGBytes     []byte `json:"-"`
}

// MCPQueryInfo describes a configured wallpaper query/collection in Spice.
type MCPQueryInfo struct {
	ID                     string `json:"id"`
	Provider               string `json:"provider"`
	ProviderTitle          string `json:"provider_title"`
	Description            string `json:"description"`
	URL                    string `json:"url"`
	Active                 bool   `json:"active"`
	Managed                bool   `json:"managed"`
	Removable              bool   `json:"removable"`
	TargetDisplays         []int  `json:"target_displays,omitempty"` // Empty means All Displays
	HasDisconnectedTargets bool   `json:"has_disconnected_targets,omitempty"`
	AlreadyExisted         bool   `json:"already_existed,omitempty"`
	ShowWhenReady          bool   `json:"show_when_ready,omitempty"`
	StatusNote             string `json:"status_note,omitempty"`
}

// MCPQueryListSnapshot wraps the list of configured wallpaper queries.
type MCPQueryListSnapshot struct {
	Count                    int            `json:"count"`
	AvailableSearchProviders []string       `json:"available_search_providers,omitempty"`
	Queries                  []MCPQueryInfo `json:"queries"`
}

// MCPAddQueryRequest specifies a natural-language or URL query to add to a search-capable provider.
type MCPAddQueryRequest struct {
	Provider      string   `json:"provider,omitempty" jsonschema:"Optional source override: auto (default — Spice selects the best capable source automatically; leave omitted unless the user explicitly names a site), wallhaven, pexels, wikimedia, cleveland, smk, or artic."`
	Query         string   `json:"query" jsonschema:"Concise 1-2 core positive subject keywords (e.g. 'waterfall', 'Renoir', 'cyberpunk neon', 'misty pine forest') or a browser URL. Put negative exclusions in exclude rather than writing long multi-word sentences."`
	Exclude       []string `json:"exclude,omitempty" jsonschema:"Optional negative subjects/tags to exclude when the user says 'no X' or 'without Y' (e.g. ['people', 'text', 'cars']). Automatically routes to an exclusion-capable source."`
	Style         string   `json:"style,omitempty" jsonschema:"Optional visual medium when provider is omitted/auto: photo (real-world photography), digital_art (widescreen/ultrawide wallpapers, sci-fi, abstract, gaming), anime (anime/manga art), or classic_art (historical museum paintings, prints, fine art)."`
	ShowWhenReady bool     `json:"show_when_ready,omitempty" jsonschema:"Set true ONLY when the user asks to put/show the new topic on screen right now; leave false when adding to their rotation mix. When true, targeted displays update automatically as soon as the first compatible wallpaper downloads (do NOT call control_rotation next right now)."`
	Description   string   `json:"description,omitempty" jsonschema:"Optional human-friendly collection title shown in Spice Preferences (e.g. 'Renoir Paintings', 'Dutch Golden Age', 'Misty Pine Forests'). Choose a clear, natural title matching the user's request."`
	Displays      []int    `json:"displays,omitempty" jsonschema:"Optional 1-based display numbers to pin (e.g. [1]); omit or [] for All Displays."`
	Active        *bool    `json:"active,omitempty" jsonschema:"Activate and start fetching immediately (default true)."`
	Sorting       string   `json:"sorting,omitempty" jsonschema:"Wallhaven sort: favorites (default, all-time), toplist, random, date_added, views, or relevance."`
	TopRange      string   `json:"top_range,omitempty" jsonschema:"Wallhaven toplist window (only used when sorting=toplist): 1d, 3d, 1w, 1M, 3M, 6M (default), or 1y."`
	IncludeAnime  bool     `json:"include_anime,omitempty" jsonschema:"Wallhaven categories: false (General only) or true (General + Anime)."`
	AllowAIArt    bool     `json:"allow_ai_art,omitempty" jsonschema:"Wallhaven AI filter: false (hide AI art, default) or true (allow AI art)."`
	Orientation   string   `json:"orientation,omitempty" jsonschema:"Pexels orientation override: landscape, portrait, or square (auto-matched to pinned display orientation when omitted)."`
	WikimediaMode string   `json:"wikimedia_mode,omitempty" jsonschema:"Wikimedia keyword mode: search (default), category, or page."`
}

// MCPManageQueryRequest enables, disables, retargets displays, or removes an existing query by ID.
type MCPManageQueryRequest struct {
	QueryID  string `json:"query_id" jsonschema:"Query ID from list_wallpaper_queries."`
	Action   string `json:"action" jsonschema:"Operation to perform: enable, disable, set_displays, or remove (remove is only allowed for user-added non-managed queries)."`
	Displays []int  `json:"displays,omitempty" jsonschema:"For action=set_displays: 1-based display numbers to pin (e.g. [2]), or [] / [0] to target All Displays."`
}

// MCPShowWallpaperRequest specifies a one-shot natural-language or URL wallpaper request
// to display immediately without saving a permanent query to Spice's rotation config.
type MCPShowWallpaperRequest struct {
	Provider      string   `json:"provider,omitempty" jsonschema:"Optional source override: auto (default — Spice selects the best capable source automatically; leave omitted unless the user explicitly names a site), wallhaven, pexels, wikimedia, cleveland, smk, or artic."`
	Query         string   `json:"query" jsonschema:"Concise 1-2 core positive subject keywords (e.g. 'cyberpunk neon', 'misty pine forest', 'waterfall') or a direct wallpaper page URL. Put negative exclusions in exclude."`
	Exclude       []string `json:"exclude,omitempty" jsonschema:"Optional negative subjects/tags to exclude when the user says 'no X' or 'without Y' (e.g. ['people', 'text']). Automatically routes to an exclusion-capable source."`
	Style         string   `json:"style,omitempty" jsonschema:"Optional visual medium when provider is omitted/auto: photo, digital_art, anime, or classic_art."`
	Display       int      `json:"display,omitempty" jsonschema:"Optional 1-based display number (e.g. 1 for Display 1, 2 for Display 2). Omit or 0 to use displays / All Displays."`
	Displays      []int    `json:"displays,omitempty" jsonschema:"Optional 1-based display numbers (e.g. [1] or [2]); omit or [] for All Displays."`
	Sorting       string   `json:"sorting,omitempty" jsonschema:"Optional sort override: favorites (default), toplist, random, date_added, views, or relevance."`
	TopRange      string   `json:"top_range,omitempty" jsonschema:"Optional toplist window when sorting=toplist: 1d, 3d, 1w, 1M, 3M, 6M, or 1y."`
	IncludeAnime  bool     `json:"include_anime,omitempty" jsonschema:"Include anime category when supported."`
	AllowAIArt    bool     `json:"allow_ai_art,omitempty" jsonschema:"Allow AI-generated art when supported (default false)."`
	Orientation   string   `json:"orientation,omitempty" jsonschema:"Optional orientation override: landscape, portrait, or square (auto-matched to targeted display orientation when omitted)."`
	WikimediaMode string   `json:"wikimedia_mode,omitempty" jsonschema:"Optional Wikimedia mode: search (default), category, or page."`
}

// MCPShowWallpaperResult reports the live display state(s) updated by show_wallpaper_now.
type MCPShowWallpaperResult struct {
	Provider      string             `json:"provider"`
	ProviderTitle string             `json:"provider_title"`
	QuerySaved    bool               `json:"query_saved"`
	Displays      []MCPMonitorStatus `json:"displays"`
	StatusNote    string             `json:"status_note"`
}

// MCPWallpaperController is the hexagonal domain port exposed over Spice's loopback MCP server.
type MCPWallpaperController interface {
	IsMCPAllowed() bool
	GetMCPState() MCPStateSnapshot
	GetWallpaperImage(monitorID int, original bool) (MCPWallpaperImage, error)
	ListWallpaperQueries(providerFilter string, activeOnly bool) (MCPQueryListSnapshot, error)
	ShowWallpaperNow(ctx context.Context, req MCPShowWallpaperRequest) (MCPShowWallpaperResult, error)
	AddWallpaperQuery(req MCPAddQueryRequest) (MCPQueryInfo, error)
	ManageWallpaperQuery(req MCPManageQueryRequest) (summary string, updated *MCPQueryInfo, err error)
	NextWallpaper(monitorID int) error
	PreviousWallpaper(monitorID int) error
	ShuffleWallpapers(monitorID int) error
	SetRotationPaused(monitorID int, paused bool) error
	SetFocusMode(enabled bool) error
	SetFavoriteWallpaper(monitorID int, favorited *bool) (newState bool, wallpaperID string, err error)
	BlockCurrentWallpaper(monitorID int) (blockedID string, err error)
	TuneCurrentWallpaper(monitorID int, virtualFrame *bool, anchor string) (summary string, err error)
}

type mcpDisplayInput struct {
	Display int `json:"display,omitempty" jsonschema:"1-based display number from get_wallpapers (1 for Display 1, 2 for Display 2). Omit or pass 0 to target all displays."`
}

type mcpControlRotationInput struct {
	Action  string `json:"action" jsonschema:"Playback action: next, previous, shuffle, pause, or resume."`
	Display int    `json:"display,omitempty" jsonschema:"Optional 1-based display number (omit or 0 for all displays)."`
}

type mcpImageInput struct {
	Display  int  `json:"display,omitempty" jsonschema:"1-based display number (defaults to 1 for Primary Display when omitted)."`
	Original bool `json:"original,omitempty" jsonschema:"Optional: false (default) returns the fitted/framed wallpaper currently shown on screen; true returns the uncropped original master image."`
}

type mcpListQueriesInput struct {
	Provider   string `json:"provider,omitempty" jsonschema:"Optional case-insensitive provider filter (e.g. wallhaven, pexels, wikimedia, metmuseum). Omit to list all sources."`
	ActiveOnly bool   `json:"active_only,omitempty" jsonschema:"Optional: when true, return only currently active queries."`
}

type mcpFocusInput struct {
	Enabled bool `json:"enabled" jsonschema:"Set true to enter Focus Mode on all displays, or false to exit Focus Mode and restore wallpapers."`
}

type mcpFavoriteInput struct {
	Display   int   `json:"display,omitempty" jsonschema:"1-based display number (defaults to 1 for Primary Display when omitted)."`
	Favorited *bool `json:"favorited,omitempty" jsonschema:"Optional target state: true to add to favorites, false to remove. Omit to toggle."`
}

type mcpSingleDisplayInput struct {
	Display int `json:"display,omitempty" jsonschema:"1-based display number (defaults to 1 for Primary Display when omitted)."`
}

type mcpTuneInput struct {
	Display      int    `json:"display,omitempty" jsonschema:"1-based display number (defaults to 1 for Primary Display when omitted)."`
	VirtualFrame *bool  `json:"virtual_frame,omitempty" jsonschema:"Optional: true to enable Virtual Museum Frame, false to disable it (subject to Smart Fit aspect-ratio compatibility)."`
	Anchor       string `json:"anchor,omitempty" jsonschema:"Optional crop anchor: auto, center, top, bottom, left, right, top_left, top_right, bottom_left, or bottom_right."`
}

func mcpTextResult(text string) *mcp.CallToolResult {
	return &mcp.CallToolResult{
		Content: []mcp.Content{
			&mcp.TextContent{Text: text},
		},
	}
}

func mcpErrorResult(msg string) *mcp.CallToolResult {
	return &mcp.CallToolResult{
		IsError: true,
		Content: []mcp.Content{
			&mcp.TextContent{Text: msg},
		},
	}
}

func resolveOptionalAllDisplay(display int) (int, error) {
	if display < 0 {
		return 0, fmt.Errorf("display must be >= 0 (got %d)", display)
	}
	if display == 0 {
		return -1, nil
	}
	return display - 1, nil
}

func resolveSingleDisplay(display int) (int, error) {
	if display < 0 {
		return 0, fmt.Errorf("display must be >= 1 (got %d)", display)
	}
	if display == 0 {
		return 0, nil
	}
	return display - 1, nil
}

func formatDisplayScope(display int) string {
	if display <= 0 {
		return "all displays"
	}
	return fmt.Sprintf("Display %d", display)
}

// EnableMCP mounts the Model Context Protocol (MCP) Streamable HTTP endpoint at /mcp
// when permitted by the active edition policy (Spice Full Edition only).
func (s *Server) EnableMCP(ctrl MCPWallpaperController) {
	if s == nil || ctrl == nil || !ctrl.IsMCPAllowed() {
		return
	}

	ver := config.AppVersion
	if ver == "" {
		ver = "3.0.0"
	}
	mcpServer := mcp.NewServer(&mcp.Implementation{
		Name:    "spice-wallpaper-manager",
		Version: ver,
	}, nil)

	mcp.AddTool(mcpServer, &mcp.Tool{
		Name:        "get_wallpapers",
		Description: "Get live metadata for all connected displays (or a specific 1-based display), including title, artist, year, curatorial/photo description, subject tags, source link, framing, and pause/Focus Mode state. Always call this first for 'tell me about' or 'tell me something interesting about' wallpaper requests.",
	}, func(_ context.Context, _ *mcp.CallToolRequest, in mcpDisplayInput) (*mcp.CallToolResult, any, error) {
		if !ctrl.IsMCPAllowed() {
			return mcpErrorResult("MCP server requires Spice Full Edition"), nil, nil
		}
		if _, err := resolveOptionalAllDisplay(in.Display); err != nil {
			return mcpErrorResult(err.Error()), nil, nil
		}
		state := ctrl.GetMCPState()
		if in.Display > 0 {
			totalConnected := len(state.Displays)
			filtered := make([]MCPMonitorStatus, 0, 1)
			for _, d := range state.Displays {
				if d.DisplayNumber == in.Display {
					filtered = append(filtered, d)
					break
				}
			}
			if len(filtered) == 0 {
				return mcpErrorResult(fmt.Sprintf("display %d not found (%d connected)", in.Display, totalConnected)), nil, nil
			}
			state.Displays = filtered
		}
		raw, err := json.MarshalIndent(state, "", "  ")
		if err != nil {
			return mcpErrorResult(err.Error()), nil, nil
		}
		return mcpTextResult(string(raw)), nil, nil
	})

	mcp.AddTool(mcpServer, &mcp.Tool{
		Name:        "get_wallpaper_image",
		Description: "Fetch a compact JPEG pixel preview (max 640px) of a display's wallpaper. Do NOT call this for general 'tell me about the wallpaper' or museum/artwork questions when get_wallpapers already provides title, artist, description, or tags. Call ONLY with a vision-enabled model (mmproj loaded) when the user explicitly asks for pixel-level visual analysis of an untitled photo or crop-anchor framing advice.",
	}, func(_ context.Context, _ *mcp.CallToolRequest, in mcpImageInput) (*mcp.CallToolResult, any, error) {
		if !ctrl.IsMCPAllowed() {
			return mcpErrorResult("MCP server requires Spice Full Edition"), nil, nil
		}
		mid, err := resolveSingleDisplay(in.Display)
		if err != nil {
			return mcpErrorResult(err.Error()), nil, nil
		}
		img, err := ctrl.GetWallpaperImage(mid, in.Original)
		if err != nil {
			return mcpErrorResult(err.Error()), nil, nil
		}
		metaRaw, err := json.MarshalIndent(img, "", "  ")
		if err != nil {
			return mcpErrorResult(err.Error()), nil, nil
		}
		mimeType := img.MIMEType
		if mimeType == "" {
			mimeType = "image/jpeg"
		}
		return &mcp.CallToolResult{
			Content: []mcp.Content{
				&mcp.TextContent{Text: string(metaRaw)},
				&mcp.ImageContent{MIMEType: mimeType, Data: img.JPEGBytes},
			},
		}, nil, nil
	})

	mcp.AddTool(mcpServer, &mcp.Tool{
		Name:        "list_wallpaper_queries",
		Description: "List configured wallpaper queries and collections (optionally filtered by provider or active status), including query IDs, removable flags, and pinned displays.",
	}, func(_ context.Context, _ *mcp.CallToolRequest, in mcpListQueriesInput) (*mcp.CallToolResult, any, error) {
		if !ctrl.IsMCPAllowed() {
			return mcpErrorResult("MCP server requires Spice Full Edition"), nil, nil
		}
		snap, err := ctrl.ListWallpaperQueries(in.Provider, in.ActiveOnly)
		if err != nil {
			return mcpErrorResult(err.Error()), nil, nil
		}
		raw, err := json.MarshalIndent(snap, "", "  ")
		if err != nil {
			return mcpErrorResult(err.Error()), nil, nil
		}
		return mcpTextResult(string(raw)), nil, nil
	})

	mcp.AddTool(mcpServer, &mcp.Tool{
		Name:        "show_wallpaper_now",
		Description: "Find and immediately display ONE matching wallpaper right now on a specific display or all displays WITHOUT saving a permanent query or altering future rotation collections (including direct museum searches for classic_art). Call this when the user asks to see, put, or show A wallpaper right now (one-off/singular intent: 'put a Renoir painting on Display 1 right now', 'show me a cyberpunk wallpaper'). Always remind the user that this one-shot image is temporary until the next rotation and they can favorite it (favorite_wallpaper) to keep it permanently. Use 1-2 concise core keywords in query, put any 'no X / without Y' terms in exclude, and leave provider omitted (auto).",
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in MCPShowWallpaperRequest) (*mcp.CallToolResult, any, error) {
		if !ctrl.IsMCPAllowed() {
			return mcpErrorResult("MCP server requires Spice Full Edition"), nil, nil
		}
		if strings.TrimSpace(in.Query) == "" && len(in.Exclude) == 0 {
			return mcpErrorResult("query is required (keywords or URL)"), nil, nil
		}
		res, err := ctrl.ShowWallpaperNow(ctx, in)
		if err != nil {
			return mcpErrorResult(err.Error()), nil, nil
		}
		raw, err := json.MarshalIndent(res, "", "  ")
		if err != nil {
			return mcpErrorResult(err.Error()), nil, nil
		}
		return mcpTextResult(string(raw)), nil, nil
	})

	mcp.AddTool(mcpServer, &mcp.Tool{
		Name:        "add_wallpaper_query",
		Description: "Save a recurring wallpaper topic, collection, or browser URL into Spice's ongoing rotation mix (with capability-based source selection, optional negative exclusions, and display pinning). Call this ONLY when the user wants an ongoing topic added to future rotation ('I want to see MORE waterfall landscapes', 'add ukiyo-e prints to my rotation'); for a one-time 'put/show A <topic> wallpaper right now' request, call show_wallpaper_now instead.",
	}, func(_ context.Context, _ *mcp.CallToolRequest, in MCPAddQueryRequest) (*mcp.CallToolResult, any, error) {
		if !ctrl.IsMCPAllowed() {
			return mcpErrorResult("MCP server requires Spice Full Edition"), nil, nil
		}
		if strings.TrimSpace(in.Query) == "" && len(in.Exclude) == 0 {
			return mcpErrorResult("query is required (keywords or URL)"), nil, nil
		}
		info, err := ctrl.AddWallpaperQuery(in)
		if err != nil {
			return mcpErrorResult(err.Error()), nil, nil
		}
		raw, err := json.MarshalIndent(info, "", "  ")
		if err != nil {
			return mcpErrorResult(err.Error()), nil, nil
		}
		return mcpTextResult(string(raw)), nil, nil
	})

	mcp.AddTool(mcpServer, &mcp.Tool{
		Name:        "manage_wallpaper_query",
		Description: "Enable, disable, pin to specific displays (set_displays), or remove a user-added wallpaper query by query_id from list_wallpaper_queries.",
	}, func(_ context.Context, _ *mcp.CallToolRequest, in MCPManageQueryRequest) (*mcp.CallToolResult, any, error) {
		if !ctrl.IsMCPAllowed() {
			return mcpErrorResult("MCP server requires Spice Full Edition"), nil, nil
		}
		if strings.TrimSpace(in.QueryID) == "" {
			return mcpErrorResult("query_id is required"), nil, nil
		}
		if strings.TrimSpace(in.Action) == "" {
			return mcpErrorResult("action is required (enable, disable, set_displays, or remove)"), nil, nil
		}
		summary, updated, err := ctrl.ManageWallpaperQuery(in)
		if err != nil {
			return mcpErrorResult(err.Error()), nil, nil
		}
		if updated == nil {
			return mcpTextResult(summary), nil, nil
		}
		payload := struct {
			Summary string       `json:"summary"`
			Query   MCPQueryInfo `json:"query"`
		}{
			Summary: summary,
			Query:   *updated,
		}
		raw, err := json.MarshalIndent(payload, "", "  ")
		if err != nil {
			return mcpErrorResult(err.Error()), nil, nil
		}
		return mcpTextResult(string(raw)), nil, nil
	})

	mcp.AddTool(mcpServer, &mcp.Tool{
		Name:        "control_rotation",
		Description: "Advance (next), go back (previous), reshuffle (shuffle), pause, or resume wallpaper rotation on a specific 1-based display or across all displays (0 or omitted).",
	}, func(_ context.Context, _ *mcp.CallToolRequest, in mcpControlRotationInput) (*mcp.CallToolResult, any, error) {
		if !ctrl.IsMCPAllowed() {
			return mcpErrorResult("MCP server requires Spice Full Edition"), nil, nil
		}
		mid, err := resolveOptionalAllDisplay(in.Display)
		if err != nil {
			return mcpErrorResult(err.Error()), nil, nil
		}
		scope := formatDisplayScope(in.Display)
		switch strings.ToLower(strings.TrimSpace(in.Action)) {
		case "next":
			if err := ctrl.NextWallpaper(mid); err != nil {
				return mcpErrorResult(err.Error()), nil, nil
			}
			return mcpTextResult(fmt.Sprintf("Advanced to next wallpaper on %s.", scope)), nil, nil
		case "previous", "prev":
			if err := ctrl.PreviousWallpaper(mid); err != nil {
				return mcpErrorResult(err.Error()), nil, nil
			}
			return mcpTextResult(fmt.Sprintf("Returned to previous wallpaper on %s.", scope)), nil, nil
		case "shuffle":
			if err := ctrl.ShuffleWallpapers(mid); err != nil {
				return mcpErrorResult(err.Error()), nil, nil
			}
			return mcpTextResult(fmt.Sprintf("Shuffled wallpaper deck on %s.", scope)), nil, nil
		case "pause":
			if err := ctrl.SetRotationPaused(mid, true); err != nil {
				return mcpErrorResult(err.Error()), nil, nil
			}
			return mcpTextResult(fmt.Sprintf("Paused automatic rotation on %s.", scope)), nil, nil
		case "resume", "unpause", "play":
			if err := ctrl.SetRotationPaused(mid, false); err != nil {
				return mcpErrorResult(err.Error()), nil, nil
			}
			return mcpTextResult(fmt.Sprintf("Resumed automatic rotation on %s.", scope)), nil, nil
		default:
			return mcpErrorResult("action must be one of: next, previous, shuffle, pause, or resume"), nil, nil
		}
	})

	mcp.AddTool(mcpServer, &mcp.Tool{
		Name:        "set_focus_mode",
		Description: "Enter or exit Focus Mode across all displays (distraction-free neutral slate backdrop preserving per-display wallpapers and pause states).",
	}, func(_ context.Context, _ *mcp.CallToolRequest, in mcpFocusInput) (*mcp.CallToolResult, any, error) {
		if !ctrl.IsMCPAllowed() {
			return mcpErrorResult("MCP server requires Spice Full Edition"), nil, nil
		}
		if err := ctrl.SetFocusMode(in.Enabled); err != nil {
			return mcpErrorResult(err.Error()), nil, nil
		}
		if in.Enabled {
			return mcpTextResult("Entered Focus Mode across all displays."), nil, nil
		}
		return mcpTextResult("Exited Focus Mode and restored wallpapers."), nil, nil
	})

	mcp.AddTool(mcpServer, &mcp.Tool{
		Name:        "favorite_wallpaper",
		Description: "Add, remove, or toggle the current wallpaper on a display (defaults to Display 1) in Local Favorites.",
	}, func(_ context.Context, _ *mcp.CallToolRequest, in mcpFavoriteInput) (*mcp.CallToolResult, any, error) {
		if !ctrl.IsMCPAllowed() {
			return mcpErrorResult("MCP server requires Spice Full Edition"), nil, nil
		}
		mid, err := resolveSingleDisplay(in.Display)
		if err != nil {
			return mcpErrorResult(err.Error()), nil, nil
		}
		favState, wallID, err := ctrl.SetFavoriteWallpaper(mid, in.Favorited)
		if err != nil {
			return mcpErrorResult(err.Error()), nil, nil
		}
		if favState {
			return mcpTextResult(fmt.Sprintf("Display %d: Added %s to Favorites.", mid+1, wallID)), nil, nil
		}
		return mcpTextResult(fmt.Sprintf("Display %d: Removed %s from Favorites.", mid+1, wallID)), nil, nil
	})

	mcp.AddTool(mcpServer, &mcp.Tool{
		Name:        "block_wallpaper",
		Description: "Delete the current wallpaper on a display (defaults to Display 1), add it to the permanent block list, and advance to the next wallpaper.",
	}, func(_ context.Context, _ *mcp.CallToolRequest, in mcpSingleDisplayInput) (*mcp.CallToolResult, any, error) {
		if !ctrl.IsMCPAllowed() {
			return mcpErrorResult("MCP server requires Spice Full Edition"), nil, nil
		}
		mid, err := resolveSingleDisplay(in.Display)
		if err != nil {
			return mcpErrorResult(err.Error()), nil, nil
		}
		blockedID, err := ctrl.BlockCurrentWallpaper(mid)
		if err != nil {
			return mcpErrorResult(err.Error()), nil, nil
		}
		return mcpTextResult(fmt.Sprintf("Display %d: Deleted and blocked wallpaper %s.", mid+1, blockedID)), nil, nil
	})

	mcp.AddTool(mcpServer, &mcp.Tool{
		Name:        "tune_wallpaper",
		Description: "Enable or disable Virtual Museum Framing and/or adjust the crop anchor on a display's current wallpaper (defaults to Display 1).",
	}, func(_ context.Context, _ *mcp.CallToolRequest, in mcpTuneInput) (*mcp.CallToolResult, any, error) {
		if !ctrl.IsMCPAllowed() {
			return mcpErrorResult("MCP server requires Spice Full Edition"), nil, nil
		}
		mid, err := resolveSingleDisplay(in.Display)
		if err != nil {
			return mcpErrorResult(err.Error()), nil, nil
		}
		summary, err := ctrl.TuneCurrentWallpaper(mid, in.VirtualFrame, in.Anchor)
		if err != nil {
			return mcpErrorResult(err.Error()), nil, nil
		}
		return mcpTextResult(summary), nil, nil
	})

	handler := mcp.NewStreamableHTTPHandler(func(_ *http.Request) *mcp.Server {
		return mcpServer
	}, &mcp.StreamableHTTPOptions{
		Stateless: true,
	})
	s.mcpCtrl = ctrl
	s.mcpRawHandler = handler
}
