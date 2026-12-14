package api

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"sort"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

type fakeMCPWallpaperController struct {
	allowed      bool
	state        MCPStateSnapshot
	nextCalls    []int
	prevCalls    []int
	shuffleCalls []int
	pauseCalls   []struct {
		id     int
		paused bool
	}
	focusCalls []bool
	favCalls   []struct {
		id  int
		fav *bool
	}
	favResult  bool
	favWallID  string
	blockCalls []int
	blockedID  string
	tuneCalls  []struct {
		id     int
		frame  *bool
		anchor string
	}
	tuneSummary string
	forceErr    error
}

func (f *fakeMCPWallpaperController) IsMCPAllowed() bool            { return f.allowed }
func (f *fakeMCPWallpaperController) GetMCPState() MCPStateSnapshot { return f.state }
func (f *fakeMCPWallpaperController) NextWallpaper(id int) error {
	if f.forceErr != nil {
		return f.forceErr
	}
	f.nextCalls = append(f.nextCalls, id)
	return nil
}
func (f *fakeMCPWallpaperController) PreviousWallpaper(id int) error {
	if f.forceErr != nil {
		return f.forceErr
	}
	f.prevCalls = append(f.prevCalls, id)
	return nil
}
func (f *fakeMCPWallpaperController) ShuffleWallpapers(id int) error {
	if f.forceErr != nil {
		return f.forceErr
	}
	f.shuffleCalls = append(f.shuffleCalls, id)
	return nil
}
func (f *fakeMCPWallpaperController) SetRotationPaused(id int, paused bool) error {
	if f.forceErr != nil {
		return f.forceErr
	}
	f.pauseCalls = append(f.pauseCalls, struct {
		id     int
		paused bool
	}{id: id, paused: paused})
	return nil
}
func (f *fakeMCPWallpaperController) SetFocusMode(enabled bool) error {
	if f.forceErr != nil {
		return f.forceErr
	}
	f.focusCalls = append(f.focusCalls, enabled)
	return nil
}
func (f *fakeMCPWallpaperController) SetFavoriteWallpaper(id int, favorited *bool) (bool, string, error) {
	if f.forceErr != nil {
		return false, "", f.forceErr
	}
	f.favCalls = append(f.favCalls, struct {
		id  int
		fav *bool
	}{id: id, fav: favorited})
	return f.favResult, f.favWallID, nil
}
func (f *fakeMCPWallpaperController) BlockCurrentWallpaper(id int) (string, error) {
	if f.forceErr != nil {
		return "", f.forceErr
	}
	f.blockCalls = append(f.blockCalls, id)
	return f.blockedID, nil
}
func (f *fakeMCPWallpaperController) TuneCurrentWallpaper(id int, virtualFrame *bool, anchor string) (string, error) {
	if f.forceErr != nil {
		return "", f.forceErr
	}
	f.tuneCalls = append(f.tuneCalls, struct {
		id     int
		frame  *bool
		anchor string
	}{id: id, frame: virtualFrame, anchor: anchor})
	return f.tuneSummary, nil
}

func extractMCPText(t *testing.T, res *mcp.CallToolResult) string {
	t.Helper()
	require.NotNil(t, res)
	require.NotEmpty(t, res.Content)
	tc, ok := res.Content[0].(*mcp.TextContent)
	require.True(t, ok, "expected *mcp.TextContent, got %T", res.Content[0])
	return tc.Text
}

func TestMCPServer_NotMountedInSpiceLiteOrNilController(t *testing.T) {
	// 1. Nil controller -> /mcp is not mounted
	sNil := NewServer()
	sNil.EnableMCP(nil)
	recNil := httptest.NewRecorder()
	reqNil := httptest.NewRequest(http.MethodPost, "/mcp", nil)
	sNil.Handler().ServeHTTP(recNil, reqNil)
	assert.Equal(t, http.StatusNotFound, recNil.Code)

	// 2. Spice Lite controller (IsMCPAllowed == false) -> /mcp returns 404 Not Found
	sLite := NewServer()
	sLite.EnableMCP(&fakeMCPWallpaperController{allowed: false})
	ts := httptest.NewServer(sLite.Handler())
	defer ts.Close()

	resp, err := http.Post(ts.URL+"/mcp", "application/json", nil)
	require.NoError(t, err)
	defer resp.Body.Close()
	assert.Equal(t, http.StatusNotFound, resp.StatusCode)

	// /health still works normally in Spice Lite
	healthResp, err := http.Get(ts.URL + "/health")
	require.NoError(t, err)
	defer healthResp.Body.Close()
	assert.Equal(t, http.StatusOK, healthResp.StatusCode)
}

func TestMCPServer_FullEditionEndToEndToolsOverStreamableHTTP(t *testing.T) {
	ctrl := &fakeMCPWallpaperController{
		allowed: true,
		state: MCPStateSnapshot{
			FocusModeActive:    false,
			ActivitySuppressed: false,
			FrequencyMinutes:   15,
			SmartFitMode:       "Quality",
			Displays: []MCPMonitorStatus{
				{
					DisplayNumber: 1,
					MonitorID:     0,
					Name:          "U34G2G1",
					Width:         3440,
					Height:        1440,
					Primary:       true,
					WallpaperID:   "MetMuseum_436535",
					Provider:      "The Metropolitan Museum of Art",
					Attribution:   "Vincent van Gogh",
					VirtualFramed: true,
					CropAnchor:    "Auto",
				},
				{
					DisplayNumber: 2,
					MonitorID:     1,
					Name:          "Portrait",
					Width:         1600,
					Height:        2560,
					Paused:        true,
					WallpaperID:   "Wallhaven_x8g93l",
					Provider:      "wallhaven",
				},
			},
		},
		favResult:   true,
		favWallID:   "MetMuseum_436535",
		blockedID:   "Wallhaven_x8g93l",
		tuneSummary: "Display 1: Virtual Frame On, Anchor Top Center",
	}

	s := NewServer()
	s.EnableMCP(ctrl)
	ts := httptest.NewServer(s.Handler())
	defer ts.Close()

	ctx := context.Background()
	client := mcp.NewClient(&mcp.Implementation{Name: "spice-test-client", Version: "3.0.0"}, nil)
	session, err := client.Connect(ctx, &mcp.StreamableClientTransport{
		Endpoint:             ts.URL + "/mcp",
		DisableStandaloneSSE: true,
	}, nil)
	require.NoError(t, err)
	defer session.Close()

	// 1. Verify all 10 tools are advertised with schemas
	toolsRes, err := session.ListTools(ctx, nil)
	require.NoError(t, err)
	gotNames := make([]string, 0, len(toolsRes.Tools))
	for _, tool := range toolsRes.Tools {
		gotNames = append(gotNames, tool.Name)
		assert.NotEmpty(t, tool.Description, "tool %s must have a clear description", tool.Name)
	}
	sort.Strings(gotNames)
	expectedNames := []string{
		"block_wallpaper",
		"favorite_wallpaper",
		"get_wallpapers",
		"next_wallpaper",
		"pause_rotation",
		"previous_wallpaper",
		"resume_rotation",
		"set_focus_mode",
		"shuffle_wallpapers",
		"tune_wallpaper",
	}
	assert.Equal(t, expectedNames, gotNames)

	// 2. get_wallpapers
	getRes, err := session.CallTool(ctx, &mcp.CallToolParams{Name: "get_wallpapers"})
	require.NoError(t, err)
	assert.False(t, getRes.IsError)
	var snap MCPStateSnapshot
	require.NoError(t, json.Unmarshal([]byte(extractMCPText(t, getRes)), &snap))
	assert.Equal(t, 15, snap.FrequencyMinutes)
	require.Len(t, snap.Displays, 2)
	assert.Equal(t, "MetMuseum_436535", snap.Displays[0].WallpaperID)

	// 3. next_wallpaper (all displays: omitted/0, and Display 2 -> monitorID 1)
	res, err := session.CallTool(ctx, &mcp.CallToolParams{Name: "next_wallpaper"})
	require.NoError(t, err)
	assert.False(t, res.IsError)
	res, err = session.CallTool(ctx, &mcp.CallToolParams{
		Name:      "next_wallpaper",
		Arguments: map[string]any{"display": 2},
	})
	require.NoError(t, err)
	assert.False(t, res.IsError)
	assert.Equal(t, []int{-1, 1}, ctrl.nextCalls)

	// Negative display number validation across all display-accepting tools
	for _, toolName := range []string{
		"next_wallpaper", "previous_wallpaper", "shuffle_wallpapers",
		"pause_rotation", "resume_rotation",
		"favorite_wallpaper", "block_wallpaper", "tune_wallpaper",
	} {
		badDispRes, badErr := session.CallTool(ctx, &mcp.CallToolParams{
			Name:      toolName,
			Arguments: map[string]any{"display": -1},
		})
		require.NoError(t, badErr)
		assert.True(t, badDispRes.IsError, "tool %s must reject negative display number", toolName)
	}

	// 4. previous_wallpaper
	res, err = session.CallTool(ctx, &mcp.CallToolParams{
		Name:      "previous_wallpaper",
		Arguments: map[string]any{"display": 1},
	})
	require.NoError(t, err)
	assert.False(t, res.IsError)
	assert.Equal(t, []int{0}, ctrl.prevCalls)

	// 5. shuffle_wallpapers
	res, err = session.CallTool(ctx, &mcp.CallToolParams{Name: "shuffle_wallpapers"})
	require.NoError(t, err)
	assert.False(t, res.IsError)
	assert.Equal(t, []int{-1}, ctrl.shuffleCalls)

	// 6. pause_rotation & resume_rotation
	res, err = session.CallTool(ctx, &mcp.CallToolParams{
		Name:      "pause_rotation",
		Arguments: map[string]any{"display": 2},
	})
	require.NoError(t, err)
	assert.False(t, res.IsError)

	res, err = session.CallTool(ctx, &mcp.CallToolParams{Name: "resume_rotation"})
	require.NoError(t, err)
	assert.False(t, res.IsError)
	require.Len(t, ctrl.pauseCalls, 2)
	assert.Equal(t, 1, ctrl.pauseCalls[0].id)
	assert.True(t, ctrl.pauseCalls[0].paused)
	assert.Equal(t, -1, ctrl.pauseCalls[1].id)
	assert.False(t, ctrl.pauseCalls[1].paused)

	// 7. set_focus_mode (enter and exit)
	res, err = session.CallTool(ctx, &mcp.CallToolParams{
		Name:      "set_focus_mode",
		Arguments: map[string]any{"enabled": true},
	})
	require.NoError(t, err)
	assert.False(t, res.IsError)
	res, err = session.CallTool(ctx, &mcp.CallToolParams{
		Name:      "set_focus_mode",
		Arguments: map[string]any{"enabled": false},
	})
	require.NoError(t, err)
	assert.False(t, res.IsError)
	assert.Equal(t, []bool{true, false}, ctrl.focusCalls)

	// 8. favorite_wallpaper (default display=1 -> monitorID 0, plus explicit favorited=false)
	res, err = session.CallTool(ctx, &mcp.CallToolParams{Name: "favorite_wallpaper"})
	require.NoError(t, err)
	assert.False(t, res.IsError)
	assert.Contains(t, extractMCPText(t, res), "MetMuseum_436535")
	require.Len(t, ctrl.favCalls, 1)
	assert.Equal(t, 0, ctrl.favCalls[0].id)
	assert.Nil(t, ctrl.favCalls[0].fav)

	ctrl.favResult = false
	res, err = session.CallTool(ctx, &mcp.CallToolParams{
		Name:      "favorite_wallpaper",
		Arguments: map[string]any{"display": 1, "favorited": false},
	})
	require.NoError(t, err)
	assert.False(t, res.IsError)
	require.Len(t, ctrl.favCalls, 2)
	require.NotNil(t, ctrl.favCalls[1].fav)
	assert.False(t, *ctrl.favCalls[1].fav)

	// 9. block_wallpaper
	res, err = session.CallTool(ctx, &mcp.CallToolParams{
		Name:      "block_wallpaper",
		Arguments: map[string]any{"display": 2},
	})
	require.NoError(t, err)
	assert.False(t, res.IsError)
	assert.Equal(t, []int{1}, ctrl.blockCalls)
	assert.Contains(t, extractMCPText(t, res), "Wallhaven_x8g93l")

	// 10. tune_wallpaper
	res, err = session.CallTool(ctx, &mcp.CallToolParams{
		Name:      "tune_wallpaper",
		Arguments: map[string]any{"display": 1, "virtual_frame": true, "anchor": "top"},
	})
	require.NoError(t, err)
	assert.False(t, res.IsError)
	assert.Contains(t, extractMCPText(t, res), "Virtual Frame On")
	require.Len(t, ctrl.tuneCalls, 1)
	assert.Equal(t, 0, ctrl.tuneCalls[0].id)
	require.NotNil(t, ctrl.tuneCalls[0].frame)
	assert.True(t, *ctrl.tuneCalls[0].frame)
	assert.Equal(t, "top", ctrl.tuneCalls[0].anchor)

	// Error propagation from controller & dynamic edition guard
	ctrl.forceErr = errors.New("Focus Mode is active")
	for _, toolName := range []string{
		"next_wallpaper", "previous_wallpaper", "shuffle_wallpapers",
		"pause_rotation", "resume_rotation", "set_focus_mode",
		"favorite_wallpaper", "block_wallpaper", "tune_wallpaper",
	} {
		args := map[string]any{}
		if toolName == "set_focus_mode" {
			args["enabled"] = false
		}
		errRes, callErr := session.CallTool(ctx, &mcp.CallToolParams{Name: toolName, Arguments: args})
		require.NoError(t, callErr)
		assert.True(t, errRes.IsError, "tool %s must surface controller error as IsError=true", toolName)
	}

	ctrl.forceErr = nil
	ctrl.allowed = false
	for _, toolName := range expectedNames {
		args := map[string]any{}
		if toolName == "set_focus_mode" {
			args["enabled"] = true
		}
		deniedRes, callErr := session.CallTool(ctx, &mcp.CallToolParams{Name: toolName, Arguments: args})
		require.NoError(t, callErr)
		assert.True(t, deniedRes.IsError, "tool %s must reject when edition is not allowed", toolName)
	}
}
