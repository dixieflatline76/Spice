package api

import (
	"context"
	"log"
	"net"
	"net/http"
	"sync"
	"sync/atomic"
	"time"

	"github.com/gorilla/websocket"
)

// NamespaceResolver is called when a static namespace lookup fails.
// It receives the namespace and collectionID from the URL and returns
// the direct path to serve (bypassing resolveCollectionPath) and whether it matched.
type NamespaceResolver func(namespace, collectionID string) (directPath string, ok bool)

// Server represents the Local REST/WebSocket server and manages Spice's isolated MCP listener.
type Server struct {
	srvMu      sync.Mutex
	bridgeAddr string
	httpServer *http.Server
	running    atomic.Bool
	mux        *http.ServeMux
	upgrader   websocket.Upgrader

	// WebSocket management
	clients   map[*websocket.Conn]bool
	clientsMu sync.Mutex

	// Local file serving
	namespaces map[string]string // name -> absPath
	resolver   NamespaceResolver // dynamic fallback resolver

	// Callbacks
	onAddCollection func(url string) error

	// Isolated dedicated MCP listener state (never shares :49452 mux or socket)
	mcpCtrl       MCPWallpaperController
	mcpRawHandler http.Handler
	mcpMode       atomic.Int32
	mcpPort       atomic.Int32
	mcpMu         sync.Mutex
	mcpHTTPServer *http.Server
	mcpListener   net.Listener
	mcpListenFunc func(network, address string) (net.Listener, error)
	mcpBoundAddr  string
	mcpActiveSpec string
	mcpStopping   bool
	mcpSchedMu    sync.Mutex
	mcpSeq        uint64
	mcpWG         sync.WaitGroup
}

var (
	globalServer *Server
)

// GetServer returns the global API server instance.
func GetServer() *Server {
	return globalServer
}

// NewServer creates a new API server.
func NewServer() *Server {
	s := &Server{
		bridgeAddr: "127.0.0.1:49452",
		mux:        http.NewServeMux(),
		upgrader: websocket.Upgrader{
			CheckOrigin: func(r *http.Request) bool {
				return true
			},
		},
		clients:    make(map[*websocket.Conn]bool),
		namespaces: make(map[string]string),
	}
	s.mcpPort.Store(DefaultMCPPort)
	s.setupRoutes()
	globalServer = s
	return s
}

func (s *Server) setupRoutes() {
	s.mux.HandleFunc("/health", s.enableCORS(s.handleHealth))
	s.mux.HandleFunc("/ws", s.handleWebSocket)
	s.mux.HandleFunc("/add", s.enableCORS(s.handleAdd))
	s.mux.HandleFunc("/local/", s.enableCORS(s.handleLocal))
}

// RegisterNamespace registers a local directory to be served under /local/{name}.
func (s *Server) RegisterNamespace(name, path string) {
	s.namespaces[name] = path
}

// SetDynamicResolver sets a callback for resolving namespaces not found in the static map.
// This enables providers like Local Folder to serve user-selected directories dynamically.
func (s *Server) SetDynamicResolver(resolver NamespaceResolver) {
	s.resolver = resolver
}

// enableCORS adds CORS headers to the handler.
func (s *Server) enableCORS(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		// Allow extensions to access localhost
		w.Header().Set("Access-Control-Allow-Origin", "*")
		w.Header().Set("Access-Control-Allow-Methods", "GET, POST, OPTIONS")
		w.Header().Set("Access-Control-Allow-Headers", "Content-Type")

		// Handle preflight requests
		if r.Method == "OPTIONS" {
			w.WriteHeader(http.StatusOK)
			return
		}

		next(w, r)
	}
}

// SetAddCollectionHandler sets the callback for adding a collection.
func (s *Server) SetAddCollectionHandler(handler func(url string) error) {
	s.onAddCollection = handler
}

// Handler returns the HTTP handler for the server.
func (s *Server) Handler() http.Handler {
	return s.mux
}

// Start starts the loopback Local API server (:49452) and, if MCP is configured as enabled,
// starts the dedicated MCP listener on its configured host/port.
func (s *Server) Start() error {
	s.running.Store(true)
	if mode := s.GetMCPAccessMode(); mode != MCPAccessDisabled {
		if err := s.ConfigureMCP(mode, s.GetMCPPort()); err != nil {
			log.Printf("Failed to start dedicated MCP server (mode=%s port=%d): %v", mode, s.GetMCPPort(), err)
		}
	}

	httpSrv := &http.Server{
		Addr:              s.bridgeAddr,
		Handler:           s.mux,
		ReadHeaderTimeout: 3 * time.Second, // G112: Potential Slowloris Attack
	}
	s.srvMu.Lock()
	s.httpServer = httpSrv
	s.srvMu.Unlock()
	// This is blocking
	return httpSrv.ListenAndServe()
}

// Stop stops the dedicated MCP server (if active) and the loopback Local API server.
func (s *Server) Stop() error {
	s.running.Store(false)

	s.mcpMu.Lock()
	s.mcpStopping = true
	s.shutdownMCPLocked()
	s.mcpMu.Unlock()
	s.mcpWG.Wait()

	s.srvMu.Lock()
	httpSrv := s.httpServer
	s.srvMu.Unlock()
	if httpSrv != nil {
		return httpSrv.Shutdown(context.Background())
	}
	return nil
}

// BroadcastWallpaper sends a "set_wallpaper" command to all connected clients.
func (s *Server) BroadcastWallpaper(path string) error {
	s.clientsMu.Lock()
	defer s.clientsMu.Unlock()

	msg := map[string]string{
		"type": "set_wallpaper",
		"url":  path, // Using 'url' key to match extension expectation, though it's a path
	}

	for client := range s.clients {
		err := client.WriteJSON(msg)
		if err != nil {
			log.Printf("Failed to broadcast to client: %v", err)
			client.Close()
			delete(s.clients, client)
		}
	}
	return nil
}

// BroadcastLanguage sends a "set_language" command to all connected clients.
func (s *Server) BroadcastLanguage(langCode string) error {
	s.clientsMu.Lock()
	defer s.clientsMu.Unlock()

	msg := map[string]string{
		"type":     "set_language",
		"language": langCode,
	}

	for client := range s.clients {
		err := client.WriteJSON(msg)
		if err != nil {
			log.Printf("Failed to broadcast language: %v", err)
			client.Close()
			delete(s.clients, client)
		}
	}
	return nil
}
