package sendlist

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"go.mau.fi/whatsmeow/types"
)

func phone(user string) types.JID { return types.NewJID(user, types.DefaultUserServer) }

func TestParse_AcceptsListedPhoneJIDsAndIgnoresOtherFields(t *testing.T) {
	set, err := Parse([]byte(`{"version":2,"contacts":[
		{"name":"Ali","jid":"34600111222@s.whatsapp.net","added":"2026-12-04","note":"x"},
		{"jid":"447700900001@s.whatsapp.net"},
		{"jid":"34600111222@s.whatsapp.net"}]}`))
	if err != nil {
		t.Fatal(err)
	}
	if set.Len() != 2 {
		t.Fatalf("Len = %d, want 2 (duplicate collapsed)", set.Len())
	}
	if !set.Contains(phone("34600111222")) || !set.Contains(phone("447700900001")) {
		t.Fatal("listed JIDs not contained")
	}
	if set.Contains(phone("34600111223")) {
		t.Fatal("unlisted JID contained")
	}
	device := types.JID{User: "34600111222", Device: 7, Server: types.DefaultUserServer}
	if !set.Contains(device) {
		t.Fatal("a device of a listed user must match the listed user")
	}
	if set.Contains(types.NewJID("34600111222", types.GroupServer)) || set.Contains(types.NewJID("34600111222", types.HiddenUserServer)) {
		t.Fatal("same digits on another server must not match")
	}
}

func TestParse_EmptyListIsValidAndContainsNothing(t *testing.T) {
	set, err := Parse([]byte(`{"contacts":[]}`))
	if err != nil {
		t.Fatal(err)
	}
	if set.Len() != 0 || set.Contains(phone("34600111222")) {
		t.Fatal("empty list must contain nothing")
	}
	var zero Set
	if zero.Contains(phone("34600111222")) {
		t.Fatal("zero Set must contain nothing")
	}
}

func TestParse_InvalidFileIsRejectedWithoutQuotingIt(t *testing.T) {
	const secret = "34699887766"
	cases := map[string]string{
		"group entry":      `{"contacts":[{"jid":"34600111222@s.whatsapp.net"},{"jid":"120363000000000000@g.us"}]}`,
		"lid entry":        `{"contacts":[{"jid":"123456789012345@lid"}]}`,
		"device suffix":    `{"contacts":[{"jid":"` + secret + `:5@s.whatsapp.net"}]}`,
		"no server":        `{"contacts":[{"jid":"` + secret + `"}]}`,
		"non digit user":   `{"contacts":[{"jid":"` + secret + `x@s.whatsapp.net"}]}`,
		"empty jid":        `{"contacts":[{"jid":""}]}`,
		"missing jid":      `{"contacts":[{"name":"` + secret + `"}]}`,
		"no contacts key":  `{"people":[{"jid":"` + secret + `@s.whatsapp.net"}]}`,
		"contacts null":    `{"contacts":null}`,
		"top level array":  `[{"jid":"` + secret + `@s.whatsapp.net"}]`,
		"not json":         `contacts ` + secret,
		"truncated":        `{"contacts":[{"jid":"` + secret + `@s.whatsapp.net"}`,
		"trailing garbage": `{"contacts":[]} ` + secret,
		"empty file":       ``,
	}
	for name, body := range cases {
		t.Run(name, func(t *testing.T) {
			set, err := Parse([]byte(body))
			if err == nil {
				t.Fatalf("accepted %q", body)
			}
			if set.Len() != 0 {
				t.Fatal("an invalid file must yield no entries")
			}
			if strings.Contains(err.Error(), secret) {
				t.Fatalf("error quotes the file: %v", err)
			}
		})
	}
}

func TestLoad_MissingUnreadableAndValidFiles(t *testing.T) {
	dir := t.TempDir()
	if _, err := Load(filepath.Join(dir, "absent.json")); err == nil || !strings.Contains(err.Error(), "not found") {
		t.Fatalf("missing file: %v", err)
	}
	if _, err := Load(dir); err == nil {
		t.Fatal("a directory must not load")
	}
	path := filepath.Join(dir, "list.json")
	if err := os.WriteFile(path, []byte(`{"contacts":[{"jid":"34600111222@s.whatsapp.net"}]}`), 0o600); err != nil {
		t.Fatal(err)
	}
	set, err := Load(path)
	if err != nil || !set.Contains(phone("34600111222")) {
		t.Fatalf("valid file: %v", err)
	}
}

func TestLoad_OversizedFileIsRejected(t *testing.T) {
	path := filepath.Join(t.TempDir(), "big.json")
	if err := os.WriteFile(path, []byte(strings.Repeat(" ", maxFileBytes+1)), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := Load(path); err == nil || !strings.Contains(err.Error(), "larger than") {
		t.Fatalf("oversized file: %v", err)
	}
}
