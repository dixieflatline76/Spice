package api

import (
	"context"
	"fmt"
	"log"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"strconv"
	"strings"
	"time"
)

// MCPAccessMode controls whether and where Spice's dedicated MCP Streamable HTTP server listens.
type MCPAccessMode string

const (
	MCPAccessDisabled  MCPAccessMode = "disabled"
	MCPAccessLocalhost MCPAccessMode = "localhost" // 127.0.0.1
	MCPAccessLAN       MCPAccessMode = "lan"       // 0.0.0.0 (private LAN only)
)

const (
	// InternalBridgePort is reserved for Spice's loopback-only /local/, /ws, /add, and /health server.
	InternalBridgePort = 49452
	// DefaultMCPPort is the deterministic default TCP port for Spice's dedicated MCP server.
	DefaultMCPPort = 49453
	MinMCPPort     = 1024
	MaxMCPPort     = 65535
)

// MCPPortErrorKind classifies port validation failures without coupling pkg/api to UI i18n strings.
type MCPPortErrorKind int

const (
	MCPPortOK MCPPortErrorKind = iota
	MCPPortErrRange
	MCPPortErrReservedBridge
)

var cgnatTailscalePrefix = netip.MustParsePrefix("100.64.0.0/10")

// NormalizeMCPAccessMode normalizes a raw mode string to a valid MCPAccessMode (defaulting to Disabled).
func NormalizeMCPAccessMode(raw string) MCPAccessMode {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "localhost", "127.0.0.1":
		return MCPAccessLocalhost
	case "lan", "0.0.0.0":
		return MCPAccessLAN
	default:
		return MCPAccessDisabled
	}
}

func mcpModeToInt32(mode MCPAccessMode) int32 {
	switch NormalizeMCPAccessMode(string(mode)) {
	case MCPAccessLocalhost:
		return 1
	case MCPAccessLAN:
		return 2
	default:
		return 0
	}
}

func mcpModeFromInt32(v int32) MCPAccessMode {
	switch v {
	case 1:
		return MCPAccessLocalhost
	case 2:
		return MCPAccessLAN
	default:
		return MCPAccessDisabled
	}
}

// ParseAndValidateMCPPort parses a user-entered port string.
// An empty or whitespace-only string resolves to DefaultMCPPort (49453).
func ParseAndValidateMCPPort(raw string) (int, MCPPortErrorKind) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return DefaultMCPPort, MCPPortOK
	}
	port, err := strconv.Atoi(trimmed)
	if err != nil || port < MinMCPPort || port > MaxMCPPort {
		return 0, MCPPortErrRange
	}
	if port == InternalBridgePort {
		return 0, MCPPortErrReservedBridge
	}
	return port, MCPPortOK
}

// NormalizeMCPPort returns port when valid (1024..65535 and != 49452), otherwise DefaultMCPPort.
func NormalizeMCPPort(port int) int {
	if port < MinMCPPort || port > MaxMCPPort || port == InternalBridgePort {
		return DefaultMCPPort
	}
	return port
}

type netInterfaceSnapshot struct {
	Name  string
	Flags net.Flags
	Addrs []netip.Addr
}

func isVirtualInterfaceName(name string) bool {
	lower := strings.ToLower(strings.TrimSpace(name))
	for _, token := range []string{
		"docker", "vethernet", "wsl", "vboxnet", "vmnet", "virbr",
		"utun", "tailscale", "hyper-v", "podman", "br-", "cni", "flannel",
	} {
		if strings.Contains(lower, token) {
			return true
		}
	}
	return false
}

func detectPrimaryLANIPv4FromInterfaces(ifaces []netInterfaceSnapshot) string {
	var fallbackVirtual string
	for _, iface := range ifaces {
		if iface.Flags&net.FlagUp == 0 || iface.Flags&net.FlagLoopback != 0 {
			continue
		}
		isVirt := isVirtualInterfaceName(iface.Name)
		for _, addr := range iface.Addrs {
			ip := addr.Unmap()
			if !ip.Is4() || !ip.IsPrivate() || ip.IsLoopback() || ip.IsLinkLocalUnicast() {
				continue
			}
			if !isVirt {
				return ip.String()
			}
			if fallbackVirtual == "" {
				fallbackVirtual = ip.String()
			}
		}
	}
	return fallbackVirtual
}

var listOSInterfaces = func() ([]netInterfaceSnapshot, error) {
	sysIfaces, err := net.Interfaces()
	if err != nil {
		return nil, err
	}
	snaps := make([]netInterfaceSnapshot, 0, len(sysIfaces))
	for _, iface := range sysIfaces {
		rawAddrs, addrErr := iface.Addrs()
		if addrErr != nil {
			continue
		}
		addrs := make([]netip.Addr, 0, len(rawAddrs))
		for _, a := range rawAddrs {
			if ipNet, ok := a.(*net.IPNet); ok && ipNet.IP != nil {
				if parsed, okParse := netip.AddrFromSlice(ipNet.IP); okParse {
					addrs = append(addrs, parsed.Unmap())
				}
			}
		}
		snaps = append(snaps, netInterfaceSnapshot{
			Name:  iface.Name,
			Flags: iface.Flags,
			Addrs: addrs,
		})
	}
	return snaps, nil
}

// DetectPrimaryLANIPv4 inspects local OS network interfaces offline and returns the primary
// private RFC 1918 IPv4 address (preferring physical NICs over virtual/container adapters).
func DetectPrimaryLANIPv4() string {
	snaps, err := listOSInterfaces()
	if err != nil {
		return ""
	}
	return detectPrimaryLANIPv4FromInterfaces(snaps)
}

// FormatMCPEndpointURLs builds ready-to-paste Streamable HTTP MCP URLs for local and LAN clients.
func FormatMCPEndpointURLs(port int, lanIP string) (localURL, lanURL string, hasLANIP bool) {
	p := NormalizeMCPPort(port)
	localURL = fmt.Sprintf("http://127.0.0.1:%d/mcp", p)
	trimmedIP := strings.TrimSpace(lanIP)
	if trimmedIP != "" {
		return localURL, fmt.Sprintf("http://%s:%d/mcp", trimmedIP, p), true
	}
	return localURL, fmt.Sprintf("http://<this-machine-ip>:%d/mcp", p), false
}

func parseRemoteIP(remoteAddr string) (netip.Addr, bool) {
	trimmed := strings.TrimSpace(remoteAddr)
	if trimmed == "" {
		return netip.Addr{}, false
	}
	host := trimmed
	if h, _, err := net.SplitHostPort(trimmed); err == nil {
		host = h
	}
	ip, err := netip.ParseAddr(strings.Trim(host, "[]"))
	if err != nil {
		return netip.Addr{}, false
	}
	return ip.Unmap(), true
}

func isAllowedLANAddr(ip netip.Addr) bool {
	u := ip.Unmap()
	return u.IsLoopback() || u.IsPrivate() || u.IsLinkLocalUnicast() || cgnatTailscalePrefix.Contains(u)
}

func stripHostPort(hostPort string) (string, bool) {
	trimmed := strings.TrimSpace(hostPort)
	if trimmed == "" {
		return "", false
	}
	host := trimmed
	if h, _, err := net.SplitHostPort(trimmed); err == nil {
		host = h
	}
	host = strings.ToLower(strings.Trim(host, "[]"))
	if host == "" || strings.ContainsAny(host, " \t/\\") {
		return "", false
	}
	return host, true
}

func isValidDNSLabel(label string) bool {
	if len(label) == 0 || len(label) > 63 {
		return false
	}
	if label[0] == '-' || label[len(label)-1] == '-' {
		return false
	}
	for i := 0; i < len(label); i++ {
		c := label[i]
		isLower := c >= 'a' && c <= 'z'
		isDigit := c >= '0' && c <= '9'
		if !isLower && !isDigit && c != '-' {
			return false
		}
	}
	return true
}

func isValidDNSLabelChain(chain string) bool {
	for _, lbl := range strings.Split(chain, ".") {
		if !isValidDNSLabel(lbl) {
			return false
		}
	}
	return true
}

func isAllowedMCPHost(hostPort string, mode MCPAccessMode) bool {
	host, ok := stripHostPort(hostPort)
	if !ok {
		return false
	}
	if host == "localhost" {
		return true
	}
	if ip, err := netip.ParseAddr(host); err == nil {
		u := ip.Unmap()
		if mode == MCPAccessLAN {
			return isAllowedLANAddr(u)
		}
		return u.IsLoopback()
	}
	if mode == MCPAccessLAN {
		if !strings.Contains(host, ".") {
			return isValidDNSLabel(host)
		}
		for _, suffix := range []string{".local", ".lan", ".home.arpa"} {
			if strings.HasSuffix(host, suffix) && len(host) > len(suffix) {
				prefix := strings.TrimSuffix(host, suffix)
				return isValidDNSLabelChain(prefix)
			}
		}
	}
	return false
}

func validateAndApplyMCPOrigin(w http.ResponseWriter, r *http.Request, mode MCPAccessMode) (handled bool, ok bool) {
	origin := strings.TrimSpace(r.Header.Get("Origin"))
	if origin == "" {
		if r.Method == http.MethodOptions {
			w.WriteHeader(http.StatusNoContent)
			return true, true
		}
		return false, true
	}

	u, err := url.Parse(origin)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || !isAllowedMCPHost(u.Host, mode) {
		http.Error(w, "forbidden origin", http.StatusForbidden)
		return true, false
	}

	w.Header().Set("Access-Control-Allow-Origin", origin)
	w.Header().Set("Vary", "Origin")
	w.Header().Set("Access-Control-Allow-Methods", "GET, POST, DELETE, OPTIONS")
	w.Header().Set("Access-Control-Allow-Headers", "Content-Type, Accept, Mcp-Session-Id, Mcp-Protocol-Version, Last-Event-ID")
	w.Header().Set("Access-Control-Expose-Headers", "Mcp-Session-Id")
	w.Header().Set("Access-Control-Allow-Private-Network", "true")

	if r.Method == http.MethodOptions {
		w.WriteHeader(http.StatusNoContent)
		return true, true
	}
	return false, true
}

func (s *Server) serveMCP(w http.ResponseWriter, r *http.Request) {
	if r.URL.Path != "/mcp" {
		http.NotFound(w, r)
		return
	}
	if s.mcpRawHandler == nil || s.mcpCtrl == nil {
		http.NotFound(w, r)
		return
	}
	mode := s.GetMCPAccessMode()
	if mode == MCPAccessDisabled {
		http.NotFound(w, r)
		return
	}

	ip, ok := parseRemoteIP(r.RemoteAddr)
	if !ok {
		http.Error(w, "forbidden", http.StatusForbidden)
		return
	}
	if mode == MCPAccessLocalhost && !ip.IsLoopback() {
		http.Error(w, "forbidden", http.StatusForbidden)
		return
	}
	if mode == MCPAccessLAN && !isAllowedLANAddr(ip) {
		http.Error(w, "forbidden", http.StatusForbidden)
		return
	}

	if !isAllowedMCPHost(r.Host, mode) {
		http.Error(w, "forbidden host", http.StatusForbidden)
		return
	}

	handled, originOK := validateAndApplyMCPOrigin(w, r, mode)
	if handled || !originOK {
		return
	}

	s.mcpRawHandler.ServeHTTP(w, r)
}

// MCPHandler returns the guarded HTTP handler for Spice's dedicated MCP server.
func (s *Server) MCPHandler() http.Handler {
	return http.HandlerFunc(s.serveMCP)
}

// GetMCPAccessMode returns the active MCP access mode.
func (s *Server) GetMCPAccessMode() MCPAccessMode {
	if s == nil {
		return MCPAccessDisabled
	}
	return mcpModeFromInt32(s.mcpMode.Load())
}

// GetMCPPort returns the configured MCP TCP port (normalized to DefaultMCPPort if unset/invalid).
func (s *Server) GetMCPPort() int {
	if s == nil {
		return DefaultMCPPort
	}
	return NormalizeMCPPort(int(s.mcpPort.Load()))
}

// MCPBoundAddr returns the active TCP address bound by the dedicated MCP listener, or "" when stopped.
func (s *Server) MCPBoundAddr() string {
	if s == nil {
		return ""
	}
	s.mcpMu.Lock()
	defer s.mcpMu.Unlock()
	return s.mcpBoundAddr
}

func (s *Server) effectiveMCPMode(mode MCPAccessMode) MCPAccessMode {
	if s.mcpCtrl == nil || !s.mcpCtrl.IsMCPAllowed() {
		return MCPAccessDisabled
	}
	return NormalizeMCPAccessMode(string(mode))
}

// SetMCPPolicy updates the in-memory MCP access mode and port atomically without binding an OS socket.
func (s *Server) SetMCPPolicy(mode MCPAccessMode, port int) {
	if s == nil {
		return
	}
	effMode := s.effectiveMCPMode(mode)
	effPort := NormalizeMCPPort(port)
	s.mcpMode.Store(mcpModeToInt32(effMode))
	s.mcpPort.Store(int32(effPort)) //nolint:gosec // G115: effPort is validated within [1024, 65535]
}

// ConfigureMCP updates MCP policy and starts, rebinds, or stops the dedicated MCP HTTP listener.
func (s *Server) ConfigureMCP(mode MCPAccessMode, port int) error {
	return s.configureMCP(mode, port, false)
}

func (s *Server) configureMCP(mode MCPAccessMode, port int, allowEphemeral bool) error {
	if s == nil {
		return nil
	}
	effMode := s.effectiveMCPMode(mode)
	effPort := port
	if !allowEphemeral || port != 0 {
		effPort = NormalizeMCPPort(port)
	}

	s.mcpMu.Lock()
	defer s.mcpMu.Unlock()

	if s.mcpStopping {
		s.mcpMode.Store(mcpModeToInt32(MCPAccessDisabled))
		s.shutdownMCPLocked()
		return nil
	}

	s.mcpMode.Store(mcpModeToInt32(effMode))
	if effPort != 0 {
		s.mcpPort.Store(int32(effPort)) //nolint:gosec // G115: effPort is validated within [1024, 65535]
	}

	if effMode == MCPAccessDisabled {
		s.shutdownMCPLocked()
		return nil
	}

	bindHost := "127.0.0.1"
	if effMode == MCPAccessLAN {
		bindHost = "0.0.0.0"
	}
	wantSpec := net.JoinHostPort(bindHost, strconv.Itoa(effPort))
	if s.mcpHTTPServer != nil && s.mcpActiveSpec == wantSpec && effPort != 0 {
		return nil
	}

	s.shutdownMCPLocked()

	var (
		ln  net.Listener
		err error
	)
	for attempt := 0; attempt < 5; attempt++ {
		//nolint:gosec // G102: 0.0.0.0 is bound on the isolated MCP-only listener solely when the user explicitly opts into Local Network MCP mode, guarded by private-IP, Host, and Origin filters.
		ln, err = net.Listen("tcp4", wantSpec)
		if err == nil {
			break
		}
		time.Sleep(25 * time.Millisecond)
	}
	if err != nil {
		return fmt.Errorf("failed to listen on MCP address %s: %w", wantSpec, err)
	}

	mcpSrv := &http.Server{
		Handler:           s.MCPHandler(),
		ReadHeaderTimeout: 3 * time.Second, // G112: Potential Slowloris Attack
	}
	s.mcpHTTPServer = mcpSrv
	s.mcpListener = ln
	s.mcpBoundAddr = ln.Addr().String()
	s.mcpActiveSpec = wantSpec

	go func() {
		if serveErr := mcpSrv.Serve(ln); serveErr != nil && serveErr != http.ErrServerClosed {
			log.Printf("MCP server stopped unexpectedly on %s: %v", wantSpec, serveErr)
		}
	}()
	return nil
}

func (s *Server) shutdownMCPLocked() {
	if s.mcpHTTPServer != nil {
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		_ = s.mcpHTTPServer.Shutdown(ctx)
		cancel()
		s.mcpHTTPServer = nil
	}
	if s.mcpListener != nil {
		_ = s.mcpListener.Close()
		s.mcpListener = nil
	}
	s.mcpBoundAddr = ""
	s.mcpActiveSpec = ""
}

func (s *Server) hasActiveMCPListener() bool {
	s.mcpMu.Lock()
	defer s.mcpMu.Unlock()
	return s.mcpHTTPServer != nil
}

// ApplyMCPConfigAsync updates in-memory policy immediately and, when the server is running
// (or an MCP listener is already active), applies TCP bind/rebind asynchronously off the UI thread.
// Any optional onError callbacks are invoked if binding the dedicated MCP port fails.
func (s *Server) ApplyMCPConfigAsync(mode MCPAccessMode, port int, onError ...func(error)) {
	if s == nil {
		return
	}
	s.SetMCPPolicy(mode, port)
	if !s.running.Load() && !s.hasActiveMCPListener() {
		return
	}

	s.mcpSchedMu.Lock()
	s.mcpSeq++
	seq := s.mcpSeq
	s.mcpWG.Add(1)
	s.mcpSchedMu.Unlock()

	go func() {
		defer s.mcpWG.Done()
		s.mcpSchedMu.Lock()
		latest := s.mcpSeq
		s.mcpSchedMu.Unlock()
		if seq != latest {
			return
		}
		if err := s.ConfigureMCP(mode, port); err != nil {
			log.Printf("Failed to apply MCP configuration (mode=%s port=%d): %v", mode, port, err)
			for _, cb := range onError {
				if cb != nil {
					cb(err)
				}
			}
		}
	}()
}
