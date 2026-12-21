package api

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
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
	imageCalls  []struct {
		id       int
		original bool
	}
	imageResult MCPWallpaperImage
	listCalls   []struct {
		provider   string
		activeOnly bool
	}
	listResult        MCPQueryListSnapshot
	addCalls          []MCPAddQueryRequest
	addResult         MCPQueryInfo
	manageCalls       []MCPManageQueryRequest
	manageSummary     string
	manageUpdatedInfo *MCPQueryInfo
	forceErr          error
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
func (f *fakeMCPWallpaperController) GetWallpaperImage(id int, original bool) (MCPWallpaperImage, error) {
	if f.forceErr != nil {
		return MCPWallpaperImage{}, f.forceErr
	}
	f.imageCalls = append(f.imageCalls, struct {
		id       int
		original bool
	}{id: id, original: original})
	return f.imageResult, nil
}
func (f *fakeMCPWallpaperController) ListWallpaperQueries(providerFilter string, activeOnly bool) (MCPQueryListSnapshot, error) {
	if f.forceErr != nil {
		return MCPQueryListSnapshot{}, f.forceErr
	}
	f.listCalls = append(f.listCalls, struct {
		provider   string
		activeOnly bool
	}{provider: providerFilter, activeOnly: activeOnly})
	return f.listResult, nil
}
func (f *fakeMCPWallpaperController) AddWallpaperQuery(req MCPAddQueryRequest) (MCPQueryInfo, error) {
	if f.forceErr != nil {
		return MCPQueryInfo{}, f.forceErr
	}
	f.addCalls = append(f.addCalls, req)
	return f.addResult, nil
}
func (f *fakeMCPWallpaperController) ManageWallpaperQuery(req MCPManageQueryRequest) (string, *MCPQueryInfo, error) {
	if f.forceErr != nil {
		return "", nil, f.forceErr
	}
	f.manageCalls = append(f.manageCalls, req)
	return f.manageSummary, f.manageUpdatedInfo, nil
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
					Title:         "Wheat Field with Cypresses",
					Artist:        "Vincent van Gogh",
					Year:          "1889",
					Description:   "Oil on canvas painted at Saint-Rémy.",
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
					Tags:          []string{"cyberpunk", "neon"},
				},
			},
		},
		favResult:   true,
		favWallID:   "MetMuseum_436535",
		blockedID:   "Wallhaven_x8g93l",
		tuneSummary: "Display 1: Virtual Frame On, Anchor Top Center",
		imageResult: MCPWallpaperImage{
			DisplayNumber: 1,
			DisplayName:   "U34G2G1",
			WallpaperID:   "MetMuseum_436535",
			Variant:       "fitted",
			SourceWidth:   3440,
			SourceHeight:  1440,
			PreviewWidth:  640,
			PreviewHeight: 268,
			MIMEType:      "image/jpeg",
			VirtualFramed: true,
			CropAnchor:    "Auto",
			VisionNote:    "JPEG pixels are attached in the accompanying MCP ImageContent block.",
			JPEGBytes:     []byte{0xFF, 0xD8, 0xFF, 0xE0, 0x00, 0x10, 0xFF, 0xD9},
		},
		listResult: MCPQueryListSnapshot{
			Count: 1,
			Queries: []MCPQueryInfo{
				{
					ID:             "q-wh-1",
					Provider:       "Wallhaven",
					ProviderTitle:  "Wallhaven",
					Description:    "Wallhaven: cyberpunk",
					URL:            "https://wallhaven.cc/api/v1/search?q=cyberpunk",
					Active:         true,
					Removable:      true,
					TargetDisplays: []int{1},
				},
			},
		},
		addResult: MCPQueryInfo{
			ID:             "q-wh-new",
			Provider:       "Wallhaven",
			ProviderTitle:  "Wallhaven",
			Description:    "Wallhaven: cyberpunk rain",
			URL:            "https://wallhaven.cc/api/v1/search?q=cyberpunk+rain",
			Active:         true,
			Removable:      true,
			TargetDisplays: []int{1},
		},
		manageSummary: "Updated Wallhaven query \"Wallhaven: cyberpunk\".",
		manageUpdatedInfo: &MCPQueryInfo{
			ID:            "q-wh-1",
			Provider:      "Wallhaven",
			ProviderTitle: "Wallhaven",
			Description:   "Wallhaven: cyberpunk",
			Active:        false,
			Removable:     true,
		},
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

	// 1. Verify all 14 tools are advertised with schemas
	toolsRes, err := session.ListTools(ctx, nil)
	require.NoError(t, err)
	gotNames := make([]string, 0, len(toolsRes.Tools))
	for _, tool := range toolsRes.Tools {
		gotNames = append(gotNames, tool.Name)
		assert.NotEmpty(t, tool.Description, "tool %s must have a clear description", tool.Name)
	}
	sort.Strings(gotNames)
	expectedNames := []string{
		"add_wallpaper_query",
		"block_wallpaper",
		"favorite_wallpaper",
		"get_wallpaper_image",
		"get_wallpapers",
		"list_wallpaper_queries",
		"manage_wallpaper_query",
		"next_wallpaper",
		"pause_rotation",
		"previous_wallpaper",
		"resume_rotation",
		"set_focus_mode",
		"shuffle_wallpapers",
		"tune_wallpaper",
	}
	assert.Equal(t, expectedNames, gotNames)

	// 2. get_wallpapers (all displays, single display filter, missing display error)
	getRes, err := session.CallTool(ctx, &mcp.CallToolParams{Name: "get_wallpapers"})
	require.NoError(t, err)
	assert.False(t, getRes.IsError)
	var snap MCPStateSnapshot
	require.NoError(t, json.Unmarshal([]byte(extractMCPText(t, getRes)), &snap))
	assert.Equal(t, 15, snap.FrequencyMinutes)
	require.Len(t, snap.Displays, 2)
	assert.Equal(t, "MetMuseum_436535", snap.Displays[0].WallpaperID)
	assert.Equal(t, "Vincent van Gogh", snap.Displays[0].Artist)
	assert.Equal(t, "1889", snap.Displays[0].Year)
	assert.Equal(t, "Oil on canvas painted at Saint-Rémy.", snap.Displays[0].Description)
	assert.Empty(t, snap.Displays[0].Tags)
	assert.Equal(t, []string{"cyberpunk", "neon"}, snap.Displays[1].Tags)

	getDisp2Res, err := session.CallTool(ctx, &mcp.CallToolParams{
		Name:      "get_wallpapers",
		Arguments: map[string]any{"display": 2},
	})
	require.NoError(t, err)
	assert.False(t, getDisp2Res.IsError)
	var snap2 MCPStateSnapshot
	require.NoError(t, json.Unmarshal([]byte(extractMCPText(t, getDisp2Res)), &snap2))
	require.Len(t, snap2.Displays, 1)
	assert.Equal(t, 2, snap2.Displays[0].DisplayNumber)
	assert.Equal(t, "Wallhaven_x8g93l", snap2.Displays[0].WallpaperID)

	getMissingRes, err := session.CallTool(ctx, &mcp.CallToolParams{
		Name:      "get_wallpapers",
		Arguments: map[string]any{"display": 9},
	})
	require.NoError(t, err)
	assert.True(t, getMissingRes.IsError)
	assert.Contains(t, extractMCPText(t, getMissingRes), "display 9 not found")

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
		"get_wallpapers", "get_wallpaper_image",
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

	// 11. get_wallpaper_image (default display 1 fitted, display 2 original, MIME fallback, single-base64 bytes)
	res, err = session.CallTool(ctx, &mcp.CallToolParams{Name: "get_wallpaper_image"})
	require.NoError(t, err)
	assert.False(t, res.IsError)
	require.Len(t, res.Content, 2)
	var meta MCPWallpaperImage
	require.NoError(t, json.Unmarshal([]byte(extractMCPText(t, res)), &meta))
	assert.Equal(t, 640, meta.PreviewWidth)
	assert.Equal(t, "fitted", meta.Variant)
	assert.Contains(t, meta.VisionNote, "ImageContent")
	imgContent, ok := res.Content[1].(*mcp.ImageContent)
	require.True(t, ok, "expected *mcp.ImageContent as second block")
	assert.Equal(t, "image/jpeg", imgContent.MIMEType)
	assert.Equal(t, ctrl.imageResult.JPEGBytes, imgContent.Data, "ImageContent.Data must match exact raw JPEG bytes (no double-base64)")

	ctrl.imageResult.MIMEType = "" // verify fallback to image/jpeg
	res, err = session.CallTool(ctx, &mcp.CallToolParams{
		Name:      "get_wallpaper_image",
		Arguments: map[string]any{"display": 2, "original": true},
	})
	require.NoError(t, err)
	assert.False(t, res.IsError)
	require.Len(t, res.Content, 2)
	imgContent2, ok := res.Content[1].(*mcp.ImageContent)
	require.True(t, ok)
	assert.Equal(t, "image/jpeg", imgContent2.MIMEType)
	require.Len(t, ctrl.imageCalls, 2)
	assert.Equal(t, 0, ctrl.imageCalls[0].id)
	assert.False(t, ctrl.imageCalls[0].original)
	assert.Equal(t, 1, ctrl.imageCalls[1].id)
	assert.True(t, ctrl.imageCalls[1].original)

	// 12. list_wallpaper_queries
	res, err = session.CallTool(ctx, &mcp.CallToolParams{
		Name:      "list_wallpaper_queries",
		Arguments: map[string]any{"provider": "wallhaven", "active_only": true},
	})
	require.NoError(t, err)
	assert.False(t, res.IsError)
	var listSnap MCPQueryListSnapshot
	require.NoError(t, json.Unmarshal([]byte(extractMCPText(t, res)), &listSnap))
	assert.Equal(t, 1, listSnap.Count)
	require.Len(t, ctrl.listCalls, 1)
	assert.Equal(t, "wallhaven", ctrl.listCalls[0].provider)
	assert.True(t, ctrl.listCalls[0].activeOnly)

	// 13. add_wallpaper_query (happy path + missing provider/query validation)
	res, err = session.CallTool(ctx, &mcp.CallToolParams{
		Name: "add_wallpaper_query",
		Arguments: map[string]any{
			"provider": "wallhaven",
			"query":    "cyberpunk rain",
			"sorting":  "toplist",
			"displays": []int{1},
		},
	})
	require.NoError(t, err)
	assert.False(t, res.IsError)
	var addedInfo MCPQueryInfo
	require.NoError(t, json.Unmarshal([]byte(extractMCPText(t, res)), &addedInfo))
	assert.Equal(t, "q-wh-new", addedInfo.ID)
	require.Len(t, ctrl.addCalls, 1)
	assert.Equal(t, "wallhaven", ctrl.addCalls[0].Provider)
	assert.Equal(t, "cyberpunk rain", ctrl.addCalls[0].Query)
	assert.Equal(t, []int{1}, ctrl.addCalls[0].Displays)

	badAdd1, err := session.CallTool(ctx, &mcp.CallToolParams{
		Name:      "add_wallpaper_query",
		Arguments: map[string]any{"provider": "   ", "query": "forest"},
	})
	require.NoError(t, err)
	assert.True(t, badAdd1.IsError)

	badAdd2, err := session.CallTool(ctx, &mcp.CallToolParams{
		Name:      "add_wallpaper_query",
		Arguments: map[string]any{"provider": "wallhaven", "query": "  "},
	})
	require.NoError(t, err)
	assert.True(t, badAdd2.IsError)

	// 14. manage_wallpaper_query (with updated query info, remove without info, and missing args)
	res, err = session.CallTool(ctx, &mcp.CallToolParams{
		Name:      "manage_wallpaper_query",
		Arguments: map[string]any{"query_id": "q-wh-1", "action": "disable"},
	})
	require.NoError(t, err)
	assert.False(t, res.IsError)
	assert.Contains(t, extractMCPText(t, res), "q-wh-1")

	ctrl.manageSummary = "Removed Wallhaven query \"Wallhaven: cyberpunk\"."
	ctrl.manageUpdatedInfo = nil
	res, err = session.CallTool(ctx, &mcp.CallToolParams{
		Name:      "manage_wallpaper_query",
		Arguments: map[string]any{"query_id": "q-wh-1", "action": "remove"},
	})
	require.NoError(t, err)
	assert.False(t, res.IsError)
	assert.Equal(t, ctrl.manageSummary, extractMCPText(t, res))

	badManage1, err := session.CallTool(ctx, &mcp.CallToolParams{
		Name:      "manage_wallpaper_query",
		Arguments: map[string]any{"query_id": "  ", "action": "enable"},
	})
	require.NoError(t, err)
	assert.True(t, badManage1.IsError)

	badManage2, err := session.CallTool(ctx, &mcp.CallToolParams{
		Name:      "manage_wallpaper_query",
		Arguments: map[string]any{"query_id": "q-wh-1", "action": " "},
	})
	require.NoError(t, err)
	assert.True(t, badManage2.IsError)

	// Error propagation from controller & dynamic edition guard across all tools
	toolValidArgs := func(toolName string) map[string]any {
		switch toolName {
		case "set_focus_mode":
			return map[string]any{"enabled": false}
		case "add_wallpaper_query":
			return map[string]any{"provider": "wallhaven", "query": "mountains"}
		case "manage_wallpaper_query":
			return map[string]any{"query_id": "q-wh-1", "action": "enable"}
		default:
			return map[string]any{}
		}
	}

	ctrl.forceErr = errors.New("Focus Mode is active")
	for _, toolName := range []string{
		"get_wallpaper_image", "list_wallpaper_queries", "add_wallpaper_query", "manage_wallpaper_query",
		"next_wallpaper", "previous_wallpaper", "shuffle_wallpapers",
		"pause_rotation", "resume_rotation", "set_focus_mode",
		"favorite_wallpaper", "block_wallpaper", "tune_wallpaper",
	} {
		errRes, callErr := session.CallTool(ctx, &mcp.CallToolParams{Name: toolName, Arguments: toolValidArgs(toolName)})
		require.NoError(t, callErr)
		assert.True(t, errRes.IsError, "tool %s must surface controller error as IsError=true", toolName)
	}

	ctrl.forceErr = nil
	ctrl.allowed = false
	for _, toolName := range expectedNames {
		deniedRes, callErr := session.CallTool(ctx, &mcp.CallToolParams{Name: toolName, Arguments: toolValidArgs(toolName)})
		require.NoError(t, callErr)
		assert.True(t, deniedRes.IsError, "tool %s must reject when edition is not allowed", toolName)
	}
}

func TestMCPServer_StatelessIgnoresStaleSessionHeader(t *testing.T) {
	ctrl := &fakeMCPWallpaperController{
		allowed: true,
		state: MCPStateSnapshot{
			FrequencyMinutes: 10,
			SmartFitMode:     "Quality",
			Displays: []MCPMonitorStatus{
				{DisplayNumber: 1, MonitorID: 0, Name: "Primary", WallpaperID: "MetMuseum_1"},
				{DisplayNumber: 2, MonitorID: 1, Name: "Side", WallpaperID: "Wallhaven_x8g93l"},
			},
		},
	}

	s := NewServer()
	s.EnableMCP(ctrl)
	ts := httptest.NewServer(s.Handler())
	defer ts.Close()

	payload := `{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"get_wallpapers","arguments":{"display":2}}}`
	req, err := http.NewRequest(http.MethodPost, ts.URL+"/mcp", bytes.NewBufferString(payload))
	require.NoError(t, err)
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json, text/event-stream")
	req.Header.Set("Mcp-Session-Id", "dead-session-from-previous-spice-process")

	resp, err := http.DefaultClient.Do(req)
	require.NoError(t, err)
	defer resp.Body.Close()

	body, err := io.ReadAll(resp.Body)
	require.NoError(t, err)
	assert.Equal(t, http.StatusOK, resp.StatusCode, "stateless MCP server must ignore stale Mcp-Session-Id instead of returning 404; body=%s", string(body))
	assert.Contains(t, string(body), "Wallhaven_x8g93l")
}
