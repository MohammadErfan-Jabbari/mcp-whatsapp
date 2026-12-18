package mcp

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"log"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"

	"go.mau.fi/whatsmeow/types"

	"github.com/sealjay/mcp-whatsapp/internal/client"
	"github.com/sealjay/mcp-whatsapp/internal/store"
)

const (
	listedJID   = "34600111222@s.whatsapp.net"
	unlistedJID = "34600999888@s.whatsapp.net"
	groupJID    = "120363000000000000@g.us"
	listedGroup = "120363000000000009@g.us"
	mappedLID   = "100000000000001@lid"
	unmappedLID = "100000000000002@lid"
	otherLID    = "100000000000003@lid"
	messageText = "secret-message-text-4417"
)

// fakeLIDs verifies the mappings it holds and nothing else.
type fakeLIDs map[string]string

func (f fakeLIDs) VerifiedPNForLID(_ context.Context, lid types.JID) (types.JID, error) {
	pn, ok := f[lid.ToNonAD().String()]
	if !ok {
		return types.EmptyJID, errors.New("no mapping")
	}
	return types.ParseJID(pn)
}

func writeList(t *testing.T, path string, jids ...string) {
	t.Helper()
	var entries []map[string]string
	for _, j := range jids {
		entries = append(entries, map[string]string{"name": "n", "jid": j, "added": "2026-12-04"})
	}
	raw, err := json.Marshal(map[string]any{"contacts": entries})
	if err != nil {
		t.Fatal(err)
	}
	writeRaw(t, path, string(raw))
}

// writeRaw replaces the file the way its owner does: atomically.
func writeRaw(t *testing.T, path, body string) {
	t.Helper()
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(tmp, path); err != nil {
		t.Fatal(err)
	}
}

// offlineClient is a client that never connects, so a send that passes the
// gate stops at "Not connected to WhatsApp" and nothing reaches the network.
func offlineClient(t *testing.T) *client.Client {
	t.Helper()
	dir := t.TempDir()
	st, err := store.Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	c, err := client.New(context.Background(), client.Config{
		StoreDir: dir,
		Store:    st,
		Logger:   client.NewStderrLogger("test", "ERROR", false),
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(c.Disconnect)
	return c
}

// gatedServer returns a read-only server whose send list is the file at path,
// and the buffer that receives its send log. c may be nil when the test only
// sends to chats the gate refuses.
func gatedServer(t *testing.T, c *client.Client, path string) (*Server, *bytes.Buffer) {
	t.Helper()
	logs := &bytes.Buffer{}
	lids := fakeLIDs{mappedLID: listedJID, otherLID: unlistedJID}
	s := NewReadOnlyServer(c, nil, false, func(s *Server) {
		s.gate = newSendGate(path, lids)
		s.gate.log = log.New(logs, "", 0)
	})
	return s, logs
}

func toolNames(s *Server) []string {
	var names []string
	for name := range s.MCP().ListTools() {
		names = append(names, name)
	}
	sort.Strings(names)
	return names
}

func TestSendList_ToolListIsReadOnlyPlusTwoSendTools(t *testing.T) {
	want := []string{"send_message", "send_reply"}
	for name := range expectedReadOnlyTools {
		want = append(want, name)
	}
	sort.Strings(want)

	s := NewReadOnlyServer(nil, nil, true, func(s *Server) { s.gate = newSendGate("x", fakeLIDs{}) })
	if got := toolNames(s); strings.Join(got, ",") != strings.Join(want, ",") {
		t.Fatalf("tools with a send list:\n got %v\nwant %v", got, want)
	}
	for _, name := range []string{"send_file", "send_reaction", "send_poll", "edit_message", "delete_message", "send_typing", "mark_read", "is_on_whatsapp"} {
		if s.MCP().ListTools()[name] != nil {
			t.Errorf("%s registered in send-list mode", name)
		}
	}
}

func TestSendList_AbsentWithoutTheOption(t *testing.T) {
	s := NewReadOnlyServer(nil, nil, true)
	for _, name := range []string{"send_message", "send_reply"} {
		if s.MCP().ListTools()[name] != nil {
			t.Errorf("%s registered in read-only mode without a send list", name)
		}
	}
	if readOnlyToolAccess["send_message"] || readOnlyToolAccess["send_reply"] {
		t.Error("readOnlyToolAccess must keep the send tools false")
	}
}

func TestSendList_WithSendListOptionBuildsTheGate(t *testing.T) {
	s := NewReadOnlyServer(nil, nil, false, WithSendList("/some/list.json"))
	if s.gate == nil || s.gate.path != "/some/list.json" {
		t.Fatalf("gate = %+v", s.gate)
	}
	if s.MCP().ListTools()["send_message"] == nil || s.MCP().ListTools()["send_reply"] == nil {
		t.Fatal("send tools missing")
	}
}

// Every refused send fails before the client is touched: the server has a nil
// client, so reaching it would panic.
func TestSendList_RefusesWhatIsNotOnTheList(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "list.json")
	writeList(t, path, listedJID)
	s, logs := gatedServer(t, nil, path)

	cases := []struct{ name, recipient string }{
		{"unlisted phone", unlistedJID},
		{"unlisted bare digits", "34600999888"},
		{"unlisted group", groupJID},
		{"legacy group id", "34600111222-1600000000@g.us"},
		{"lid without a verified mapping", unmappedLID},
		{"lid mapped to an unlisted phone", otherLID},
		{"broadcast", "status@broadcast"},
		{"unparseable", "not a number"},
	}
	for _, c := range cases {
		t.Run("send_message/"+c.name, func(t *testing.T) {
			out, isErr := callTool(t, s, "send_message", map[string]any{"recipient": c.recipient, "message": messageText})
			assertRefusal(t, out, isErr)
		})
		t.Run("send_reply/"+c.name, func(t *testing.T) {
			out, isErr := callTool(t, s, "send_reply", map[string]any{"chat_jid": c.recipient, "target_message_id": "a1", "body": messageText})
			assertRefusal(t, out, isErr)
		})
	}
	if strings.Contains(logs.String(), messageText) {
		t.Fatalf("the log holds message text:\n%s", logs)
	}
	for _, want := range []string{"refused tool=send_message chat=" + unlistedJID, "refused tool=send_reply chat=" + groupJID, "not on the list"} {
		if !strings.Contains(logs.String(), want) {
			t.Errorf("log lacks %q:\n%s", want, logs)
		}
	}
}

func assertRefusal(t *testing.T, out string, isErr bool) {
	t.Helper()
	if !isErr || out != "recipient is not on the send list" {
		t.Fatalf("result = %q (error %v), want the not-on-list refusal", out, isErr)
	}
	if strings.Contains(strings.ToLower(out), "add") {
		t.Fatalf("a refusal must not say how to add someone: %q", out)
	}
}

// A send the gate admits reaches the client, which here is offline.
func TestSendList_AdmitsListedPhonesAndVerifiedLIDs(t *testing.T) {
	path := filepath.Join(t.TempDir(), "list.json")
	writeList(t, path, listedJID)
	s, logs := gatedServer(t, offlineClient(t), path)

	for _, recipient := range []string{listedJID, "34600111222", "+34600111222", mappedLID} {
		out, isErr := callTool(t, s, "send_message", map[string]any{"recipient": recipient, "message": messageText})
		if out == "recipient is not on the send list" {
			t.Errorf("send_message to %s refused", recipient)
		}
		if isErr || !strings.Contains(out, "Not connected to WhatsApp") {
			t.Errorf("send_message to %s: %q (error %v), want the offline client's answer", recipient, out, isErr)
		}
	}
	for _, chat := range []string{listedJID, mappedLID} {
		out, isErr := callTool(t, s, "send_reply", map[string]any{"chat_jid": chat, "target_message_id": "a1", "body": messageText})
		if !isErr || !strings.Contains(out, "not connected") {
			t.Errorf("send_reply to %s: %q (error %v), want the offline client's error", chat, out, isErr)
		}
	}
	for _, want := range []string{"allowed tool=send_message chat=" + listedJID + " to=" + listedJID, "allowed tool=send_reply chat=" + mappedLID + " to=" + listedJID} {
		if !strings.Contains(logs.String(), want) {
			t.Errorf("log lacks %q:\n%s", want, logs)
		}
	}
	if strings.Contains(logs.String(), messageText) {
		t.Fatalf("the log holds message text:\n%s", logs)
	}
}

func TestSendList_AdmitsAListedGroupAndRefusesAnotherGroup(t *testing.T) {
	path := filepath.Join(t.TempDir(), "list.json")
	writeList(t, path, listedJID, listedGroup)
	s, logs := gatedServer(t, offlineClient(t), path)

	out, isErr := callTool(t, s, "send_message", map[string]any{"recipient": listedGroup, "message": messageText})
	if isErr || !strings.Contains(out, "Not connected to WhatsApp") {
		t.Fatalf("send_message to the listed group: %q (error %v), want the offline client's answer", out, isErr)
	}
	out, isErr = callTool(t, s, "send_reply", map[string]any{"chat_jid": listedGroup, "target_message_id": "a1", "body": messageText})
	if !isErr || !strings.Contains(out, "not connected") {
		t.Fatalf("send_reply to the listed group: %q (error %v), want the offline client's error", out, isErr)
	}
	out, isErr = callTool(t, s, "send_message", map[string]any{"recipient": groupJID, "message": messageText})
	assertRefusal(t, out, isErr)
	for _, want := range []string{"allowed tool=send_message chat=" + listedGroup, "allowed tool=send_reply chat=" + listedGroup, "refused tool=send_message chat=" + groupJID} {
		if !strings.Contains(logs.String(), want) {
			t.Errorf("log lacks %q:\n%s", want, logs)
		}
	}
}

func TestSendList_TicketLogsTheMessageIDOnSuccess(t *testing.T) {
	logs := &bytes.Buffer{}
	g := newSendGate("x", fakeLIDs{})
	g.log = log.New(logs, "", 0)
	(&sendTicket{gate: g, tool: "send_message", chat: listedJID, to: listedJID}).done("3EB0ABC", true)
	if got := logs.String(); !strings.Contains(got, "allowed tool=send_message chat="+listedJID) || !strings.Contains(got, "id=3EB0ABC") {
		t.Fatalf("log = %q", got)
	}
	var none *sendTicket
	none.done("x", true) // a server without a send list logs nothing and must not panic
}

func TestSendList_MissingOrInvalidFileRefusesEverySend(t *testing.T) {
	dir := t.TempDir()
	const secret = "34699887766"
	cases := map[string]func(path string){
		"missing":  func(string) {},
		"not json": func(p string) { writeRaw(t, p, "contacts "+secret) },
		"legacy group entry": func(p string) {
			writeRaw(t, p, `{"contacts":[{"jid":"`+listedJID+`"},{"jid":"34600111222-1600000000@g.us"}]}`)
		},
		"lid entry": func(p string) { writeRaw(t, p, `{"contacts":[{"jid":"`+listedJID+`"},{"jid":"`+mappedLID+`"}]}`) },
		"directory": func(p string) { _ = os.Mkdir(p, 0o700) },
	}
	for name, setup := range cases {
		t.Run(name, func(t *testing.T) {
			path := filepath.Join(dir, strings.ReplaceAll(name, " ", "_")+".json")
			setup(path)
			s, logs := gatedServer(t, nil, path)
			for _, recipient := range []string{listedJID, unlistedJID} {
				out, isErr := callTool(t, s, "send_message", map[string]any{"recipient": recipient, "message": "hi"})
				if !isErr || !strings.HasPrefix(out, "send refused: send list ") {
					t.Fatalf("send to %s: %q (error %v), want a send-list refusal", recipient, out, isErr)
				}
				if strings.Contains(out, secret) || strings.Contains(out, dir) {
					t.Fatalf("error exposes the file or its path: %q", out)
				}
			}
			if !strings.Contains(logs.String(), "refused tool=send_message") {
				t.Errorf("no refusal logged:\n%s", logs)
			}
		})
	}
}

func TestSendList_EditingTheFileChangesTheNextCallWithoutARestart(t *testing.T) {
	path := filepath.Join(t.TempDir(), "list.json")
	writeList(t, path, listedJID)
	s, _ := gatedServer(t, offlineClient(t), path)
	send := func(recipient string) string {
		out, _ := callTool(t, s, "send_message", map[string]any{"recipient": recipient, "message": "hi"})
		return out
	}
	refused := "recipient is not on the send list"

	if send(unlistedJID) != refused {
		t.Fatal("unlisted phone was admitted")
	}
	writeList(t, path, listedJID, unlistedJID)
	if send(unlistedJID) == refused {
		t.Fatal("a phone added to the file was still refused")
	}
	writeList(t, path, unlistedJID)
	if send(listedJID) != refused {
		t.Fatal("a phone removed from the file was still admitted")
	}
	writeRaw(t, path, "{")
	if got := send(unlistedJID); got == refused || !strings.HasPrefix(got, "send refused:") {
		t.Fatalf("an invalid file gave %q, want a send-list refusal", got)
	}
}

func TestSendList_GetStatusAndInstructionsReportIt(t *testing.T) {
	c := offlineClient(t)
	path := filepath.Join(t.TempDir(), "list.json")
	gated, _ := gatedServer(t, c, path)
	plain := NewReadOnlyServer(c, nil, false)
	full := NewServer(c, nil, false)

	for name, tc := range map[string]struct {
		s    *Server
		want bool
	}{"with list": {gated, true}, "read-only": {plain, false}, "full": {full, false}} {
		out, isErr := callTool(t, tc.s, "get_status", nil)
		var status map[string]any
		if isErr || json.Unmarshal([]byte(out), &status) != nil {
			t.Fatalf("%s: get_status = %q", name, out)
		}
		if status["send_allowlist"] != tc.want {
			t.Errorf("%s: send_allowlist = %v, want %v", name, status["send_allowlist"], tc.want)
		}
	}

	instructions := func(s *Server) string {
		response := s.MCP().HandleMessage(context.Background(), json.RawMessage(`{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2024-11-05","capabilities":{},"clientInfo":{"name":"test","version":"1"}}}`))
		raw, err := json.Marshal(response)
		if err != nil {
			t.Fatal(err)
		}
		return string(raw)
	}
	if got := instructions(gated); !strings.Contains(got, "send_message and send_reply") || !strings.Contains(got, "send list") {
		t.Errorf("gated instructions do not describe the send tools: %s", got)
	}
	if got := instructions(plain); strings.Contains(got, "send list") {
		t.Errorf("plain read-only instructions mention a send list: %s", got)
	}
}
