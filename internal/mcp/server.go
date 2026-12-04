// Package mcp wires mark3labs/mcp-go to the internal/client and internal/store
// packages, exposing the WhatsApp bridge over MCP Streamable HTTP.
package mcp

import (
	"net/http"

	"github.com/mark3labs/mcp-go/server"

	"github.com/sealjay/mcp-whatsapp/internal/client"
)

// pairingCache is the minimal pairing-state surface pairing_status needs.
// *daemon.PairCache satisfies it. The smoke command and tests pass nil, in
// which case pairing_status reports an "error" envelope.
type pairingCache interface {
	Paired() bool
	QR() string
	Expired() bool
}

// Server holds the MCP server, its bound WhatsApp client, and an optional
// pairing cache (used only by pairing_status).
type Server struct {
	client        *client.Client
	mcp           *server.MCPServer
	cache         pairingCache
	readOnly      bool
	labelsEnabled bool
	// gate is set only on a read-only server with a send list (WithSendList).
	gate *sendGate
}

// NewServer constructs an MCP server with all tools registered against the
// provided WhatsApp client. cache may be nil (smoke/tests); pairing_status is
// the only tool that consults it.
// Version is reported as serverInfo.version. cmd/whatsapp-mcp sets it from its
// -ldflags build version so the two cannot drift.
var Version = "dev"

func NewServer(c *client.Client, cache pairingCache, labelsEnabled bool) *Server {
	return newServer(c, cache, false, labelsEnabled)
}

// NewReadOnlyServer excludes tools that can mutate the WhatsApp account. With
// WithSendList it also registers send_message and send_reply, gated by the list.
func NewReadOnlyServer(c *client.Client, cache pairingCache, labelsEnabled bool, opts ...ServerOption) *Server {
	return newServer(c, cache, true, labelsEnabled, opts...)
}

const readOnlyInstructions = "This server is in read-only mode: tools cannot send messages or mutate the WhatsApp account. Downloads and history requests can still retrieve data and write the local cache. An explicit media download may ask your own phone to re-upload an expired attachment; it never notifies the sender or chat. Pairing remains an operator action through /pair."

const sendListInstructions = " Exception: send_message and send_reply can send text to the direct chats on the operator's send list, and refuse every other recipient, groups included. No other tool sends."

func newServer(c *client.Client, cache pairingCache, readOnly, labelsEnabled bool, opts ...ServerOption) *Server {
	s := &Server{client: c, cache: cache, readOnly: readOnly, labelsEnabled: labelsEnabled}
	for _, opt := range opts {
		opt(s)
	}
	instructions := ""
	if readOnly {
		instructions = readOnlyInstructions
		if s.gate != nil {
			instructions += sendListInstructions
		}
	}
	s.mcp = server.NewMCPServer(
		"whatsapp",
		Version,
		server.WithToolCapabilities(true),
		server.WithInstructions(instructions),
	)
	s.registerTools()
	if readOnly {
		for name := range s.mcp.ListTools() {
			if !readOnlyToolAccess[name] && !(s.gate != nil && sendListToolAccess[name]) {
				s.mcp.DeleteTools(name)
			}
		}
	}
	s.registerResources()
	return s
}

// MCP returns the underlying mcp-go server (tests only).
func (s *Server) MCP() *server.MCPServer { return s.mcp }

// AttachHTTP mounts the MCP Streamable HTTP handler on mux at /mcp. The
// actual listener lifecycle is owned by the caller (internal/daemon).
func (s *Server) AttachHTTP(mux *http.ServeMux) {
	// Stateless: nothing here is session-scoped (the pairing cache is process-wide
	// device state), so legacy clients get no Mcp-Session-Id either.
	httpHandler := server.NewStreamableHTTPServer(s.mcp, server.WithStateLess(true))
	mux.Handle("/mcp", httpHandler)
}
