package mcp

import (
	"context"
	"errors"
	"log"
	"os"

	"github.com/mark3labs/mcp-go/mcp"
	"go.mau.fi/whatsmeow/types"

	"github.com/sealjay/mcp-whatsapp/internal/sendlist"
)

// sendListToolAccess names the two send tools a read-only server also
// registers when it has a send list. readOnlyToolAccess keeps them false: only
// the gate below can admit them, and only for a chat on the list.
var sendListToolAccess = map[string]bool{
	"send_message": true,
	"send_reply":   true,
}

// ServerOption configures a read-only server.
type ServerOption func(*Server)

// WithSendList lets a read-only server send text to the direct chats listed in
// the file at path (see package sendlist). The file is read again on every
// send, so an edit takes effect at once. Only a read-only server takes
// options, because a full-access server already sends anywhere.
func WithSendList(path string) ServerOption {
	return func(s *Server) { s.gate = newSendGate(path, s.client) }
}

// lidMapper resolves a LID chat to the phone JID the device verifiably pairs
// with it. *client.Client implements it.
type lidMapper interface {
	VerifiedPNForLID(ctx context.Context, lid types.JID) (types.JID, error)
}

// sendGate decides whether a send may go to a chat. It runs before any network call.
type sendGate struct {
	path string
	lids lidMapper
	log  *log.Logger
}

func newSendGate(path string, lids lidMapper) *sendGate {
	return &sendGate{path: path, lids: lids, log: log.New(os.Stderr, "", log.LstdFlags)}
}

// refusal is why the gate said no. Error is the text the caller sees: it says
// the recipient is not on the list and never says how to change that. detail
// goes to the log only.
type refusal struct{ public, detail string }

func (r refusal) Error() string { return r.public }

const notOnListText = "recipient is not on the send list"

// authorize returns the phone JID a send to chat reaches when the send list
// holds it, or a refusal. A group is always refused. A LID chat is admitted
// only through a verified mapping to a listed phone JID.
func (g *sendGate) authorize(ctx context.Context, chat types.JID) (types.JID, error) {
	set, err := sendlist.Load(g.path)
	if err != nil {
		return types.EmptyJID, refusal{public: "send refused: " + err.Error(), detail: err.Error()}
	}
	phone := chat
	switch chat.Server {
	case types.DefaultUserServer:
	case types.HiddenUserServer:
		phone, err = g.lids.VerifiedPNForLID(ctx, chat)
		if err != nil {
			return types.EmptyJID, refusal{public: notOnListText, detail: "no verified phone number for this LID: " + err.Error()}
		}
	case types.GroupServer:
		return types.EmptyJID, refusal{public: notOnListText, detail: "group chat"}
	default:
		return types.EmptyJID, refusal{public: notOnListText, detail: "unsupported chat type " + chat.Server}
	}
	if !set.Contains(phone) {
		return types.EmptyJID, refusal{public: notOnListText, detail: "not on the list"}
	}
	return phone.ToNonAD(), nil
}

// sendTicket is the gate's approval of one send. Its done method logs the
// outcome. A nil ticket, from a server with no send list, logs nothing.
type sendTicket struct {
	gate           *sendGate
	tool, chat, to string
}

// gateSend checks a send to chat (a JID string, empty when the caller's
// recipient did not parse). It returns a ticket when the send may proceed, or a
// nil ticket when the server has no send list. When the chat is not on the
// list, it logs the refusal and returns the tool error to hand back.
func (s *Server) gateSend(ctx context.Context, tool, chat string) (*sendTicket, *mcp.CallToolResult) {
	if s.gate == nil {
		return nil, nil
	}
	jid, err := types.ParseJID(chat)
	if err != nil || jid.IsEmpty() {
		s.gate.log.Printf("send-allowlist: refused tool=%s chat=unparseable", tool)
		return nil, mcp.NewToolResultError(notOnListText)
	}
	phone, err := s.gate.authorize(ctx, jid)
	if err != nil {
		var r refusal
		errors.As(err, &r)
		s.gate.log.Printf("send-allowlist: refused tool=%s chat=%s reason=%q", tool, jid, r.detail)
		return nil, mcp.NewToolResultError(err.Error())
	}
	return &sendTicket{gate: s.gate, tool: tool, chat: jid.String(), to: phone.String()}, nil
}

// done records the outcome of a send the gate allowed: the message ID on
// success, or that the send failed. It never logs message text.
func (t *sendTicket) done(id string, sent bool) {
	if t == nil {
		return
	}
	if sent {
		t.gate.log.Printf("send-allowlist: allowed tool=%s chat=%s to=%s id=%s", t.tool, t.chat, t.to, id)
		return
	}
	t.gate.log.Printf("send-allowlist: allowed tool=%s chat=%s to=%s send failed", t.tool, t.chat, t.to)
}
