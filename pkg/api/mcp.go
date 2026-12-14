package api

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"time"

	"github.com/dixieflatline76/Spice/v3/config"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// MCPMonitorStatus describes the live wallpaper state of a connected display.
type MCPMonitorStatus struct {
	DisplayNumber int    `json:"display_number"`
	MonitorID     int    `json:"monitor_id"`
	Name          string `json:"name"`
	Width         int    `json:"width"`
	Height        int    `json:"height"`
	Primary       bool   `json:"primary"`
	Paused        bool   `json:"paused"`
	FocusMode     bool   `json:"focus_mode"`
	WallpaperID   string `json:"wallpaper_id,omitempty"`
	Provider      string `json:"provider,omitempty"`
	Title         string `json:"title,omitempty"`
	Attribution   string `json:"attribution,omitempty"`
	ViewURL       string `json:"view_url,omitempty"`
	Favorited     bool   `json:"favorited"`
	VirtualFramed bool   `json:"virtual_framed"`
	CropAnchor    string `json:"crop_anchor,omitempty"`
}

// MCPStateSnapshot describes the overall Spice engine state across all connected displays.
type MCPStateSnapshot struct {
	FocusModeActive    bool               `json:"focus_mode_active"`
	ActivitySuppressed bool               `json:"activity_suppressed"`
	FrequencyMinutes   int                `json:"frequency_minutes"`
	SmartFitMode       string             `json:"smart_fit_mode"`
	Displays           []MCPMonitorStatus `json:"displays"`
}

// MCPWallpaperController is the hexagonal domain port exposed over Spice's loopback MCP server.
type MCPWallpaperController interface {
	IsMCPAllowed() bool
	GetMCPState() MCPStateSnapshot
	NextWallpaper(monitorID int) error
	PreviousWallpaper(monitorID int) error
	ShuffleWallpapers(monitorID int) error
	SetRotationPaused(monitorID int, paused bool) error
	SetFocusMode(enabled bool) error
	SetFavoriteWallpaper(monitorID int, favorited *bool) (newState bool, wallpaperID string, err error)
	BlockCurrentWallpaper(monitorID int) (blockedID string, err error)
	TuneCurrentWallpaper(monitorID int, virtualFrame *bool, anchor string) (summary string, err error)
}

type mcpEmptyInput struct{}

type mcpDisplayInput struct {
	Display int `json:"display,omitempty" jsonschema:"1-based display number from get_wallpapers (1 for Display 1, 2 for Display 2). Omit or pass 0 to target all displays."`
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
		Description: "Get live status of all connected displays, current wallpapers, sources, rotation pause state, and Focus Mode.",
	}, func(_ context.Context, _ *mcp.CallToolRequest, _ mcpEmptyInput) (*mcp.CallToolResult, any, error) {
		if !ctrl.IsMCPAllowed() {
			return mcpErrorResult("MCP server requires Spice Full Edition"), nil, nil
		}
		state := ctrl.GetMCPState()
		raw, err := json.MarshalIndent(state, "", "  ")
		if err != nil {
			return mcpErrorResult(err.Error()), nil, nil
		}
		return mcpTextResult(string(raw)), nil, nil
	})

	mcp.AddTool(mcpServer, &mcp.Tool{
		Name:        "next_wallpaper",
		Description: "Advance to the next wallpaper on a specific display (1-based) or across all displays (0 or omitted).",
	}, func(_ context.Context, _ *mcp.CallToolRequest, in mcpDisplayInput) (*mcp.CallToolResult, any, error) {
		if !ctrl.IsMCPAllowed() {
			return mcpErrorResult("MCP server requires Spice Full Edition"), nil, nil
		}
		mid, err := resolveOptionalAllDisplay(in.Display)
		if err != nil {
			return mcpErrorResult(err.Error()), nil, nil
		}
		if err := ctrl.NextWallpaper(mid); err != nil {
			return mcpErrorResult(err.Error()), nil, nil
		}
		return mcpTextResult(fmt.Sprintf("Advanced to next wallpaper on %s.", formatDisplayScope(in.Display))), nil, nil
	})

	mcp.AddTool(mcpServer, &mcp.Tool{
		Name:        "previous_wallpaper",
		Description: "Return to the previous wallpaper on a specific display (1-based) or across all displays (0 or omitted).",
	}, func(_ context.Context, _ *mcp.CallToolRequest, in mcpDisplayInput) (*mcp.CallToolResult, any, error) {
		if !ctrl.IsMCPAllowed() {
			return mcpErrorResult("MCP server requires Spice Full Edition"), nil, nil
		}
		mid, err := resolveOptionalAllDisplay(in.Display)
		if err != nil {
			return mcpErrorResult(err.Error()), nil, nil
		}
		if err := ctrl.PreviousWallpaper(mid); err != nil {
			return mcpErrorResult(err.Error()), nil, nil
		}
		return mcpTextResult(fmt.Sprintf("Returned to previous wallpaper on %s.", formatDisplayScope(in.Display))), nil, nil
	})

	mcp.AddTool(mcpServer, &mcp.Tool{
		Name:        "shuffle_wallpapers",
		Description: "Reshuffle the wallpaper rotation deck on a specific display (1-based) or across all displays (0 or omitted).",
	}, func(_ context.Context, _ *mcp.CallToolRequest, in mcpDisplayInput) (*mcp.CallToolResult, any, error) {
		if !ctrl.IsMCPAllowed() {
			return mcpErrorResult("MCP server requires Spice Full Edition"), nil, nil
		}
		mid, err := resolveOptionalAllDisplay(in.Display)
		if err != nil {
			return mcpErrorResult(err.Error()), nil, nil
		}
		if err := ctrl.ShuffleWallpapers(mid); err != nil {
			return mcpErrorResult(err.Error()), nil, nil
		}
		return mcpTextResult(fmt.Sprintf("Shuffled wallpaper deck on %s.", formatDisplayScope(in.Display))), nil, nil
	})

	mcp.AddTool(mcpServer, &mcp.Tool{
		Name:        "pause_rotation",
		Description: "Pause automatic wallpaper rotation on a specific display (1-based) or across all displays (0 or omitted).",
	}, func(_ context.Context, _ *mcp.CallToolRequest, in mcpDisplayInput) (*mcp.CallToolResult, any, error) {
		if !ctrl.IsMCPAllowed() {
			return mcpErrorResult("MCP server requires Spice Full Edition"), nil, nil
		}
		mid, err := resolveOptionalAllDisplay(in.Display)
		if err != nil {
			return mcpErrorResult(err.Error()), nil, nil
		}
		if err := ctrl.SetRotationPaused(mid, true); err != nil {
			return mcpErrorResult(err.Error()), nil, nil
		}
		return mcpTextResult(fmt.Sprintf("Paused automatic rotation on %s.", formatDisplayScope(in.Display))), nil, nil
	})

	mcp.AddTool(mcpServer, &mcp.Tool{
		Name:        "resume_rotation",
		Description: "Resume automatic wallpaper rotation on a specific display (1-based) or across all displays (0 or omitted).",
	}, func(_ context.Context, _ *mcp.CallToolRequest, in mcpDisplayInput) (*mcp.CallToolResult, any, error) {
		if !ctrl.IsMCPAllowed() {
			return mcpErrorResult("MCP server requires Spice Full Edition"), nil, nil
		}
		mid, err := resolveOptionalAllDisplay(in.Display)
		if err != nil {
			return mcpErrorResult(err.Error()), nil, nil
		}
		if err := ctrl.SetRotationPaused(mid, false); err != nil {
			return mcpErrorResult(err.Error()), nil, nil
		}
		return mcpTextResult(fmt.Sprintf("Resumed automatic rotation on %s.", formatDisplayScope(in.Display))), nil, nil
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
		SessionTimeout: 30 * time.Minute,
	})
	s.mux.Handle("/mcp", handler)
}
