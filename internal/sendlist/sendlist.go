// Package sendlist reads the send list: the file that names the only chats, direct
// or group, a read-only daemon may send to.
//
// Another program owns the file and replaces it atomically. Its shape is
//
//	{"contacts":[{"name":"Ali","jid":"34600111222@s.whatsapp.net","added":"2026-12-04"}]}
//
// An entry is a phone, digits then @s.whatsapp.net, or a group, digits then @g.us.
// Load reads only each entry's jid and ignores every other field. It parses the
// file into a Set at this boundary, so code that holds a Set never sees a raw
// string. Errors name the problem and never quote the file.
package sendlist

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"

	"go.mau.fi/whatsmeow/types"
)

// maxFileBytes bounds the read, so a wrong path cannot pull a huge file into memory.
const maxFileBytes = 4 << 20

// Set holds the phone and group JIDs on the send list. Only Load and Parse build
// one, and they admit user JIDs on s.whatsapp.net and group JIDs on g.us alone,
// so a Set never holds a LID, a legacy dashed group id or a device-specific
// address. The zero Set is empty.
type Set struct {
	jids map[types.JID]struct{}
}

// Contains reports whether the phone or group JID is on the list. Device and
// agent suffixes are ignored. A JID on another server is never on the list.
func (s Set) Contains(jid types.JID) bool {
	_, ok := s.jids[jid.ToNonAD()]
	return ok
}

// Len returns the number of distinct JIDs, phones and groups together.
func (s Set) Len() int { return len(s.jids) }

// Load reads and parses the file at path. A missing, unreadable or invalid
// file returns an error and no Set, so the caller refuses every send.
func Load(path string) (Set, error) {
	f, err := os.Open(path)
	if err != nil {
		switch {
		case errors.Is(err, fs.ErrNotExist):
			return Set{}, errors.New("send list file not found")
		case errors.Is(err, fs.ErrPermission):
			return Set{}, errors.New("send list file is not readable (permission denied)")
		default:
			return Set{}, errors.New("send list file cannot be opened")
		}
	}
	defer f.Close()
	raw, err := io.ReadAll(io.LimitReader(f, maxFileBytes+1))
	if err != nil {
		return Set{}, errors.New("send list file cannot be read")
	}
	if len(raw) > maxFileBytes {
		return Set{}, fmt.Errorf("send list file is larger than %d bytes", maxFileBytes)
	}
	return Parse(raw)
}

// Parse parses the file's bytes. The error names the entry by position, never
// by value.
func Parse(raw []byte) (Set, error) {
	var doc struct {
		Contacts *[]struct {
			JID string `json:"jid"`
		} `json:"contacts"`
	}
	if err := json.Unmarshal(raw, &doc); err != nil {
		return Set{}, errors.New("send list file is not valid JSON in the expected shape")
	}
	if doc.Contacts == nil {
		return Set{}, errors.New(`send list file has no "contacts" array`)
	}
	set := Set{jids: make(map[types.JID]struct{}, len(*doc.Contacts))}
	for i, c := range *doc.Contacts {
		jid, ok := parseListJID(c.JID)
		if !ok {
			return Set{}, fmt.Errorf("send list entry %d is not a phone jid on s.whatsapp.net or a group jid on g.us", i+1)
		}
		set.jids[jid] = struct{}{}
	}
	return set, nil
}

// parseListJID accepts digits@s.whatsapp.net and, for a group, a digit string of
// 10 to 25 digits with no leading zero, then @g.us. It refuses a device or agent
// suffix, a legacy <phone>-<time>@g.us id and every other server. It matches
// the shapes oikos writes.
func parseListJID(s string) (types.JID, bool) {
	jid, err := types.ParseJID(s)
	if err != nil || (jid.Server != types.DefaultUserServer && jid.Server != types.GroupServer) {
		return types.EmptyJID, false
	}
	if jid.User == "" || jid.Device != 0 || jid.RawAgent != 0 || jid.Integrator != 0 {
		return types.EmptyJID, false
	}
	for _, r := range jid.User {
		if r < '0' || r > '9' {
			return types.EmptyJID, false
		}
	}
	if jid.Server == types.GroupServer && (len(jid.User) < 10 || len(jid.User) > 25 || jid.User[0] == '0') {
		return types.EmptyJID, false
	}
	return jid, true
}
