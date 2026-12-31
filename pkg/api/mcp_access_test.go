package api

import (
	"context"
	"errors"
	"net"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestMCPAccessModeAndPortNormalization(t *testing.T) {
	// Mode normalization
	assert.Equal(t, MCPAccessDisabled, NormalizeMCPAccessMode(""))
	assert.Equal(t, MCPAccessDisabled, NormalizeMCPAccessMode("disabled"))
	assert.Equal(t, MCPAccessDisabled, NormalizeMCPAccessMode("off"))
	assert.Equal(t, MCPAccessDisabled, NormalizeMCPAccessMode("unknown"))
	assert.Equal(t, MCPAccessLocalhost, NormalizeMCPAccessMode("localhost"))
	assert.Equal(t, MCPAccessLocalhost, NormalizeMCPAccessMode(" 127.0.0.1 "))
	assert.Equal(t, MCPAccessLocalhost, NormalizeMCPAccessMode(" LOCALHOST "))
	assert.Equal(t, MCPAccessLAN, NormalizeMCPAccessMode("lan"))
	assert.Equal(t, MCPAccessLAN, NormalizeMCPAccessMode("0.0.0.0"))
	assert.Equal(t, MCPAccessLAN, NormalizeMCPAccessMode(" LAN "))

	// Port string parsing & validation
	p, kind := ParseAndValidateMCPPort("")
	assert.Equal(t, DefaultMCPPort, p)
	assert.Equal(t, MCPPortOK, kind)

	p, kind = ParseAndValidateMCPPort("   ")
	assert.Equal(t, DefaultMCPPort, p)
	assert.Equal(t, MCPPortOK, kind)

	for _, valid := range []struct {
		raw  string
		want int
	}{
		{"1024", 1024},
		{"49453", 49453},
		{" 49500 ", 49500},
		{"65535", 65535},
	} {
		got, k := ParseAndValidateMCPPort(valid.raw)
		assert.Equal(t, valid.want, got, "raw=%q", valid.raw)
		assert.Equal(t, MCPPortOK, k, "raw=%q", valid.raw)
		assert.Equal(t, valid.want, NormalizeMCPPort(valid.want))
	}

	p, kind = ParseAndValidateMCPPort("49452")
	assert.Equal(t, 0, p)
	assert.Equal(t, MCPPortErrReservedBridge, kind)
	assert.Equal(t, DefaultMCPPort, NormalizeMCPPort(InternalBridgePort))

	for _, invalid := range []string{"0", "80", "1023", "65536", "abc", "-5"} {
		got, k := ParseAndValidateMCPPort(invalid)
		assert.Equal(t, 0, got, "raw=%q", invalid)
		assert.Equal(t, MCPPortErrRange, k, "raw=%q", invalid)
	}
	assert.Equal(t, DefaultMCPPort, NormalizeMCPPort(0))
	assert.Equal(t, DefaultMCPPort, NormalizeMCPPort(80))
	assert.Equal(t, DefaultMCPPort, NormalizeMCPPort(70000))
}

func TestDetectPrimaryLANIPv4AndFormatURLs(t *testing.T) {
	// Physical Ethernet/Wi-Fi beats virtual WSL/Docker/VM adapters
	ifaces := []netInterfaceSnapshot{
		{
			Name:  "lo",
			Flags: net.FlagUp | net.FlagLoopback,
			Addrs: []netip.Addr{netip.MustParseAddr("127.0.0.1")},
		},
		{
			Name:  "vEthernet (WSL)",
			Flags: net.FlagUp,
			Addrs: []netip.Addr{netip.MustParseAddr("172.24.0.1")},
		},
		{
			Name:  "docker0",
			Flags: net.FlagUp,
			Addrs: []netip.Addr{netip.MustParseAddr("172.17.0.1")},
		},
		{
			Name:  "DownNIC",
			Flags: 0,
			Addrs: []netip.Addr{netip.MustParseAddr("192.168.1.99")},
		},
		{
			Name:  "LinkLocalOnly",
			Flags: net.FlagUp,
			Addrs: []netip.Addr{netip.MustParseAddr("169.254.1.2"), netip.MustParseAddr("fe80::1"), netip.MustParseAddr("8.8.8.8")},
		},
		{
			Name:  "Ethernet",
			Flags: net.FlagUp,
			Addrs: []netip.Addr{netip.MustParseAddr("fe80::2"), netip.MustParseAddr("192.168.0.142")},
		},
	}
	assert.Equal(t, "192.168.0.142", detectPrimaryLANIPv4FromInterfaces(ifaces))

	// Falls back to virtual RFC 1918 interface when no physical interface is up
	virtualOnly := []netInterfaceSnapshot{
		{
			Name:  "vmnet8",
			Flags: net.FlagUp,
			Addrs: []netip.Addr{netip.MustParseAddr("192.168.188.1")},
		},
	}
	assert.Equal(t, "192.168.188.1", detectPrimaryLANIPv4FromInterfaces(virtualOnly))

	// Returns empty when offline or no private IPv4
	assert.Equal(t, "", detectPrimaryLANIPv4FromInterfaces(nil))
	assert.Equal(t, "", detectPrimaryLANIPv4FromInterfaces([]netInterfaceSnapshot{
		{Name: "eth0", Flags: net.FlagUp, Addrs: []netip.Addr{netip.MustParseAddr("8.8.4.4")}},
	}))

	// Live wrapper smoke test (deterministic: either empty or valid IPv4)
	if liveIP := DetectPrimaryLANIPv4(); liveIP != "" {
		parsed, err := netip.ParseAddr(liveIP)
		require.NoError(t, err)
		assert.True(t, parsed.Is4())
		assert.True(t, parsed.IsPrivate())
	}

	// Error branch of DetectPrimaryLANIPv4
	origList := listOSInterfaces
	t.Cleanup(func() { listOSInterfaces = origList })
	listOSInterfaces = func() ([]netInterfaceSnapshot, error) {
		return nil, errors.New("interface query failed")
	}
	assert.Equal(t, "", DetectPrimaryLANIPv4())
	listOSInterfaces = origList

	// FormatMCPEndpointURLs
	localURL, lanURL, hasLAN := FormatMCPEndpointURLs(49500, "192.168.0.142")
	assert.Equal(t, "http://127.0.0.1:49500/mcp", localURL)
	assert.Equal(t, "http://192.168.0.142:49500/mcp", lanURL)
	assert.True(t, hasLAN)

	localURL, lanURL, hasLAN = FormatMCPEndpointURLs(49452, "") // invalid port normalizes to 49453
	assert.Equal(t, "http://127.0.0.1:49453/mcp", localURL)
	assert.Equal(t, "http://<this-machine-ip>:49453/mcp", lanURL)
	assert.False(t, hasLAN)
}

func TestMCPHandler_SecurityGuardsAndSeparationFromBridge(t *testing.T) {
	ctrl := &fakeMCPWallpaperController{allowed: true}
	s := NewServer()
	s.EnableMCP(ctrl)

	// 1. /mcp is NEVER mounted on internal :49452 bridge s.Handler()
	recBridge := httptest.NewRecorder()
	reqBridge := httptest.NewRequest(http.MethodPost, "/mcp", nil)
	reqBridge.RemoteAddr = "127.0.0.1:51000"
	s.Handler().ServeHTTP(recBridge, reqBridge)
	assert.Equal(t, http.StatusNotFound, recBridge.Code)

	// 2. Non-/mcp paths on MCPHandler() always return 404
	s.SetMCPPolicy(MCPAccessLAN, DefaultMCPPort)
	for _, path := range []string{"/health", "/local/foo", "/ws", "/add"} {
		rec := httptest.NewRecorder()
		req := httptest.NewRequest(http.MethodGet, path, nil)
		req.RemoteAddr = "127.0.0.1:51000"
		req.Host = "127.0.0.1:49453"
		s.MCPHandler().ServeHTTP(rec, req)
		assert.Equal(t, http.StatusNotFound, rec.Code, "path=%s", path)
	}

	// 3. Disabled mode returns 404 even on 127.0.0.1
	s.SetMCPPolicy(MCPAccessDisabled, DefaultMCPPort)
	recDisabled := httptest.NewRecorder()
	reqDisabled := httptest.NewRequest(http.MethodPost, "/mcp", nil)
	reqDisabled.RemoteAddr = "127.0.0.1:51000"
	reqDisabled.Host = "127.0.0.1:49453"
	s.MCPHandler().ServeHTTP(recDisabled, reqDisabled)
	assert.Equal(t, http.StatusNotFound, recDisabled.Code)

	// 4. Localhost mode security matrix
	s.SetMCPPolicy(MCPAccessLocalhost, DefaultMCPPort)
	localhostCases := []struct {
		name       string
		method     string
		remoteAddr string
		host       string
		origin     string
		wantCode   int
		wantCORS   string
		notCode    []int
	}{
		{
			name:       "loopback IPv4 without Origin passes guard",
			method:     http.MethodOptions,
			remoteAddr: "127.0.0.1:51000",
			host:       "127.0.0.1:49453",
			wantCode:   http.StatusNoContent,
		},
		{
			name:       "loopback IPv6 without Origin passes guard",
			method:     http.MethodOptions,
			remoteAddr: "[::1]:51000",
			host:       "[::1]:49453",
			wantCode:   http.StatusNoContent,
		},
		{
			name:       "localhost Host + localhost Origin CORS preflight succeeds",
			method:     http.MethodOptions,
			remoteAddr: "127.0.0.1:51000",
			host:       "localhost:49453",
			origin:     "http://localhost:8081",
			wantCode:   http.StatusNoContent,
			wantCORS:   "http://localhost:8081",
		},
		{
			name:       "LAN remote IP rejected in Localhost mode",
			method:     http.MethodPost,
			remoteAddr: "192.168.0.205:51000",
			host:       "127.0.0.1:49453",
			wantCode:   http.StatusForbidden,
		},
		{
			name:       "invalid RemoteAddr rejected",
			method:     http.MethodPost,
			remoteAddr: "not-an-ip",
			host:       "127.0.0.1:49453",
			wantCode:   http.StatusForbidden,
		},
		{
			name:       "DNS rebinding external Host rejected",
			method:     http.MethodPost,
			remoteAddr: "127.0.0.1:51000",
			host:       "evil.com:49453",
			wantCode:   http.StatusForbidden,
		},
		{
			name:       "empty Host rejected",
			method:     http.MethodPost,
			remoteAddr: "127.0.0.1:51000",
			host:       "",
			wantCode:   http.StatusForbidden,
		},
		{
			name:       "external website Origin rejected",
			method:     http.MethodPost,
			remoteAddr: "127.0.0.1:51000",
			host:       "127.0.0.1:49453",
			origin:     "https://evil.com",
			wantCode:   http.StatusForbidden,
		},
		{
			name:       "null Origin rejected",
			method:     http.MethodPost,
			remoteAddr: "127.0.0.1:51000",
			host:       "127.0.0.1:49453",
			origin:     "null",
			wantCode:   http.StatusForbidden,
		},
		{
			name:       "LAN Origin rejected while in Localhost mode",
			method:     http.MethodOptions,
			remoteAddr: "127.0.0.1:51000",
			host:       "127.0.0.1:49453",
			origin:     "http://192.168.0.205:8081",
			wantCode:   http.StatusForbidden,
		},
	}

	for _, tc := range localhostCases {
		t.Run("Localhost/"+tc.name, func(t *testing.T) {
			rec := httptest.NewRecorder()
			req := httptest.NewRequest(tc.method, "/mcp", nil)
			req.RemoteAddr = tc.remoteAddr
			req.Host = tc.host
			if tc.origin != "" {
				req.Header.Set("Origin", tc.origin)
			}
			s.MCPHandler().ServeHTTP(rec, req)
			assert.Equal(t, tc.wantCode, rec.Code)
			if tc.wantCORS != "" {
				assert.Equal(t, tc.wantCORS, rec.Header().Get("Access-Control-Allow-Origin"))
				assert.Equal(t, "true", rec.Header().Get("Access-Control-Allow-Private-Network"))
			}
		})
	}

	// 5. LAN mode security matrix
	s.SetMCPPolicy(MCPAccessLAN, DefaultMCPPort)
	lanCases := []struct {
		name       string
		method     string
		remoteAddr string
		host       string
		origin     string
		wantCode   int
		wantCORS   string
	}{
		{
			name:       "RFC1918 LAN backend without Origin passes",
			method:     http.MethodOptions,
			remoteAddr: "192.168.0.205:51000",
			host:       "192.168.0.142:49453",
			wantCode:   http.StatusNoContent,
		},
		{
			name:       "Tailscale CGNAT IP passes",
			method:     http.MethodOptions,
			remoteAddr: "100.88.1.5:51000",
			host:       "100.88.1.2:49453",
			wantCode:   http.StatusNoContent,
		},
		{
			name:       "public internet IP rejected even in LAN mode",
			method:     http.MethodPost,
			remoteAddr: "8.8.8.8:51000",
			host:       "192.168.0.142:49453",
			wantCode:   http.StatusForbidden,
		},
		{
			name:       "single-label LAN hostname Host passes",
			method:     http.MethodOptions,
			remoteAddr: "192.168.0.205:51000",
			host:       "desktop-pc:49453",
			wantCode:   http.StatusNoContent,
		},
		{
			name:       "mDNS .local Host passes",
			method:     http.MethodOptions,
			remoteAddr: "192.168.0.205:51000",
			host:       "macbook.local:49453",
			wantCode:   http.StatusNoContent,
		},
		{
			name:       "multi-label .home.arpa Host passes",
			method:     http.MethodOptions,
			remoteAddr: "192.168.0.205:51000",
			host:       "nas.box.home.arpa:49453",
			wantCode:   http.StatusNoContent,
		},
		{
			name:       "malformed multi-colon non-IP Host rejected in LAN mode",
			method:     http.MethodPost,
			remoteAddr: "192.168.0.205:51000",
			host:       "foo:bar:baz",
			wantCode:   http.StatusForbidden,
		},
		{
			name:       "leading-hyphen invalid DNS label Host rejected in LAN mode",
			method:     http.MethodPost,
			remoteAddr: "192.168.0.205:51000",
			host:       "-badhost:49453",
			wantCode:   http.StatusForbidden,
		},
		{
			name:       "empty label before .local rejected in LAN mode",
			method:     http.MethodPost,
			remoteAddr: "192.168.0.205:51000",
			host:       "bad..local:49453",
			wantCode:   http.StatusForbidden,
		},
		{
			name:       "external multi-label Host rejected in LAN mode",
			method:     http.MethodPost,
			remoteAddr: "192.168.0.205:51000",
			host:       "attacker.example.com:49453",
			wantCode:   http.StatusForbidden,
		},
		{
			name:       "LAN browser Origin (llama.cpp WebUI) CORS preflight passes",
			method:     http.MethodOptions,
			remoteAddr: "192.168.0.205:51000",
			host:       "192.168.0.142:49453",
			origin:     "http://192.168.0.205:8081",
			wantCode:   http.StatusNoContent,
			wantCORS:   "http://192.168.0.205:8081",
		},
		{
			name:       "external Origin rejected in LAN mode",
			method:     http.MethodPost,
			remoteAddr: "192.168.0.205:51000",
			host:       "192.168.0.142:49453",
			origin:     "https://evil.com",
			wantCode:   http.StatusForbidden,
		},
		{
			name:       "non-http Origin scheme rejected",
			method:     http.MethodPost,
			remoteAddr: "192.168.0.205:51000",
			host:       "192.168.0.142:49453",
			origin:     "file://localhost",
			wantCode:   http.StatusForbidden,
		},
	}

	for _, tc := range lanCases {
		t.Run("LAN/"+tc.name, func(t *testing.T) {
			rec := httptest.NewRecorder()
			req := httptest.NewRequest(tc.method, "/mcp", nil)
			req.RemoteAddr = tc.remoteAddr
			req.Host = tc.host
			if tc.origin != "" {
				req.Header.Set("Origin", tc.origin)
			}
			s.MCPHandler().ServeHTTP(rec, req)
			assert.Equal(t, tc.wantCode, rec.Code)
			if tc.wantCORS != "" {
				assert.Equal(t, tc.wantCORS, rec.Header().Get("Access-Control-Allow-Origin"))
				assert.Equal(t, "true", rec.Header().Get("Access-Control-Allow-Private-Network"))
			}
		})
	}

	// 6. Spice Lite controller clamps ConfigureMCP to Disabled and never opens a socket
	sLite := NewServer()
	sLite.EnableMCP(&fakeMCPWallpaperController{allowed: false})
	require.NoError(t, sLite.ConfigureMCP(MCPAccessLAN, DefaultMCPPort))
	assert.Equal(t, MCPAccessDisabled, sLite.GetMCPAccessMode())
	assert.Equal(t, "", sLite.MCPBoundAddr())
}

func TestDedicatedMCPListener_LiveEphemeralLifecycleAndRace(t *testing.T) {
	ctrl := &fakeMCPWallpaperController{allowed: true}
	s := NewServer()
	defer func() {
		assert.NoError(t, s.Stop())
	}()
	s.EnableMCP(ctrl)

	// Disabled default opens zero sockets
	assert.Equal(t, MCPAccessDisabled, s.GetMCPAccessMode())
	assert.Equal(t, DefaultMCPPort, s.GetMCPPort())
	assert.Equal(t, "", s.MCPBoundAddr())

	// Bind 127.0.0.1:<ephemeral>
	require.NoError(t, s.configureMCP(MCPAccessLocalhost, 0, true))
	localAddr := s.MCPBoundAddr()
	require.True(t, strings.HasPrefix(localAddr, "127.0.0.1:"), "got %q", localAddr)

	// Live Streamable HTTP ListTools against real dedicated listener
	ctx := context.Background()
	client := mcp.NewClient(&mcp.Implementation{Name: "spice-live-test", Version: "3.0.0"}, nil)
	session, err := client.Connect(ctx, &mcp.StreamableClientTransport{
		Endpoint:             "http://" + localAddr + "/mcp",
		DisableStandaloneSSE: true,
	}, nil)
	require.NoError(t, err)
	toolsRes, err := session.ListTools(ctx, nil)
	require.NoError(t, err)
	assert.Len(t, toolsRes.Tools, 11)
	require.NoError(t, session.Close())

	// Re-calling ConfigureMCP with exact active host+port is a 0ms no-op (same address)
	_, portStr, err := net.SplitHostPort(localAddr)
	require.NoError(t, err)
	boundPort, err := strconv.Atoi(portStr)
	require.NoError(t, err)
	if boundPort >= MinMCPPort && boundPort != InternalBridgePort {
		require.NoError(t, s.ConfigureMCP(MCPAccessLocalhost, boundPort))
		assert.Equal(t, localAddr, s.MCPBoundAddr())
	}

	// Rebind in MCPAccessLAN mode: intercept the raw listen spec to assert "0.0.0.0:0" is requested
	// while binding the actual test OS socket to 127.0.0.1:0 so Windows Defender Firewall and macOS
	// Application Firewall never prompt on transient unsigned api.test binaries.
	var requestedNetwork, requestedSpec string
	s.mcpListenFunc = func(network, address string) (net.Listener, error) {
		requestedNetwork = network
		requestedSpec = address
		_, port, splitErr := net.SplitHostPort(address)
		if splitErr != nil {
			return nil, splitErr
		}
		return net.Listen(network, net.JoinHostPort("127.0.0.1", port))
	}
	require.NoError(t, s.configureMCP(MCPAccessLAN, 0, true))
	s.mcpListenFunc = nil
	assert.Equal(t, "tcp4", requestedNetwork)
	assert.Equal(t, "0.0.0.0:0", requestedSpec)
	lanAddr := s.MCPBoundAddr()
	_, lanPortStr, err := net.SplitHostPort(lanAddr)
	require.NoError(t, err)

	// Verify live CORS preflight from LAN Origin over real socket
	req, err := http.NewRequest(http.MethodOptions, "http://127.0.0.1:"+lanPortStr+"/mcp", nil)
	require.NoError(t, err)
	req.Header.Set("Origin", "http://192.168.0.205:8081")
	resp, err := http.DefaultClient.Do(req)
	require.NoError(t, err)
	_ = resp.Body.Close()
	assert.Equal(t, http.StatusNoContent, resp.StatusCode)
	assert.Equal(t, "http://192.168.0.205:8081", resp.Header.Get("Access-Control-Allow-Origin"))

	// Port conflict returns bind error cleanly
	busyLn, err := net.Listen("tcp4", "127.0.0.1:0")
	require.NoError(t, err)
	defer busyLn.Close()
	_, busyPortStr, err := net.SplitHostPort(busyLn.Addr().String())
	require.NoError(t, err)
	busyPort, err := strconv.Atoi(busyPortStr)
	require.NoError(t, err)
	if busyPort >= MinMCPPort && busyPort != InternalBridgePort {
		bindErr := s.ConfigureMCP(MCPAccessLocalhost, busyPort)
		assert.Error(t, bindErr)
	}

	// Async disable & Stop closes listener cleanly with zero goroutine leak
	// First test nil receiver safety
	var nilSrv *Server
	assert.Equal(t, MCPAccessDisabled, nilSrv.GetMCPAccessMode())
	assert.Equal(t, DefaultMCPPort, nilSrv.GetMCPPort())
	assert.Equal(t, "", nilSrv.MCPBoundAddr())
	nilSrv.SetMCPPolicy(MCPAccessLAN, 49500)
	assert.NoError(t, nilSrv.ConfigureMCP(MCPAccessLAN, 49500))
	nilSrv.ApplyMCPConfigAsync(MCPAccessLAN, 49500)

	// Re-open live ephemeral listener, then exercise ApplyMCPConfigAsync (both coalesced burst and clean disable)
	require.NoError(t, s.configureMCP(MCPAccessLocalhost, 0, true))
	require.NotEmpty(t, s.MCPBoundAddr())
	// Rapid burst: first call (with busyPort) gets coalesced or logs cleanly; second call disables live listener
	s.ApplyMCPConfigAsync(MCPAccessLocalhost, busyPort)
	s.ApplyMCPConfigAsync(MCPAccessDisabled, DefaultMCPPort)
	s.mcpWG.Wait()
	assert.Equal(t, MCPAccessDisabled, s.GetMCPAccessMode())
	assert.Equal(t, "", s.MCPBoundAddr())

	// Also exercise ApplyMCPConfigAsync error-logging & onError callback path directly when active
	require.NoError(t, s.configureMCP(MCPAccessLocalhost, 0, true))
	var asyncBindErr error
	s.ApplyMCPConfigAsync(MCPAccessLocalhost, busyPort, func(err error) {
		asyncBindErr = err
	})
	s.mcpWG.Wait()
	assert.Error(t, asyncBindErr)

	// Test unstarted ApplyMCPConfigAsync updates in-memory policy without opening a socket
	unstarted := NewServer()
	unstarted.EnableMCP(ctrl)
	unstarted.ApplyMCPConfigAsync(MCPAccessLAN, 49555)
	assert.Equal(t, MCPAccessLAN, unstarted.GetMCPAccessMode())
	assert.Equal(t, 49555, unstarted.GetMCPPort())
	assert.Equal(t, "", unstarted.MCPBoundAddr())

	// Stop sets mcpStopping; subsequent ConfigureMCP must remain disabled
	require.NoError(t, s.Stop())
	assert.NoError(t, s.ConfigureMCP(MCPAccessLocalhost, DefaultMCPPort))
	assert.Equal(t, "", s.MCPBoundAddr())
}

func TestServer_StartAndStopWithDedicatedMCP(t *testing.T) {
	// Pre-bind an ephemeral port to verify Start() logs and continues even if MCP port bind fails
	busyLn, err := net.Listen("tcp4", "127.0.0.1:0")
	require.NoError(t, err)
	defer busyLn.Close()
	_, busyPortStr, err := net.SplitHostPort(busyLn.Addr().String())
	require.NoError(t, err)
	busyPort, err := strconv.Atoi(busyPortStr)
	require.NoError(t, err)

	s := NewServer()
	s.bridgeAddr = "127.0.0.1:0"
	s.EnableMCP(&fakeMCPWallpaperController{allowed: true})
	if busyPort >= MinMCPPort && busyPort != InternalBridgePort {
		s.SetMCPPolicy(MCPAccessLocalhost, busyPort)
	}

	errCh := make(chan error, 1)
	go func() {
		errCh <- s.Start()
	}()

	require.Eventually(t, func() bool {
		s.srvMu.Lock()
		started := s.httpServer != nil
		s.srvMu.Unlock()
		return started
	}, 2*time.Second, 10*time.Millisecond)

	require.NoError(t, s.Stop())
	startErr := <-errCh
	assert.ErrorIs(t, startErr, http.ErrServerClosed)
}
