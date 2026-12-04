package main

import (
	"os"
	"strings"
	"testing"

	"github.com/sealjay/mcp-whatsapp/internal/security"
)

func TestIsLoopbackAddr(t *testing.T) {
	cases := map[string]bool{
		"127.0.0.1:8765": true,
		"127.0.0.1:0":    true,
		"[::1]:8765":     true,
		"localhost:8765": true,
		"0.0.0.0:8765":   false,
		"192.168.1.1:80": false,
		"10.0.0.1:8765":  false,
	}
	for addr, want := range cases {
		t.Run(addr, func(t *testing.T) {
			if got := isLoopbackAddr(addr); got != want {
				t.Fatalf("isLoopbackAddr(%q): want %v, got %v", addr, want, got)
			}
		})
	}
}

func TestRunServe_RejectsInvalidReadOnlyEnvironment(t *testing.T) {
	t.Setenv("WHATSAPP_MCP_READ_ONLY", "invalid")
	output, err := os.CreateTemp(t.TempDir(), "stderr")
	if err != nil {
		t.Fatal(err)
	}

	defer output.Close()
	originalStderr := os.Stderr
	os.Stderr = output
	defer func() { os.Stderr = originalStderr }()

	code := runServe(t.TempDir(), &security.Redactor{}, []string{"-addr", "0.0.0.0:1"})
	raw, err := os.ReadFile(output.Name())
	if err != nil {
		t.Fatal(err)
	}
	if code != 2 || !strings.Contains(string(raw), "WHATSAPP_MCP_READ_ONLY") {
		t.Fatalf("invalid read-only config: code %d, stderr %s", code, raw)
	}
}

func TestRunServe_RejectsInvalidLabelsEnvironment(t *testing.T) {
	t.Setenv("WHATSAPP_MCP_LABELS", "invalid")
	output, err := os.CreateTemp(t.TempDir(), "stderr")
	if err != nil {
		t.Fatal(err)
	}
	defer output.Close()
	originalStderr := os.Stderr
	os.Stderr = output
	defer func() { os.Stderr = originalStderr }()

	code := runServe(t.TempDir(), &security.Redactor{}, []string{"-addr", "0.0.0.0:1"})
	raw, err := os.ReadFile(output.Name())
	if err != nil {
		t.Fatal(err)
	}
	if code != 2 || !strings.Contains(string(raw), "WHATSAPP_MCP_LABELS") {
		t.Fatalf("invalid labels config: code %d, stderr %s", code, raw)
	}
}

// A send list without -read-only is a usage error: a full-access server
// already sends anywhere, so the flag would mislead the operator.
func TestRunServe_RejectsSendAllowlistWithoutReadOnly(t *testing.T) {
	for name, tc := range map[string]struct {
		env  string
		args []string
	}{
		"flag":                   {args: []string{"-send-allowlist", "/tmp/list.json", "-addr", "0.0.0.0:1"}},
		"environment":            {env: "/tmp/list.json", args: []string{"-addr", "0.0.0.0:1"}},
		"read-only turned off":   {env: "/tmp/list.json", args: []string{"-read-only=false", "-addr", "0.0.0.0:1"}},
		"flag and read-only off": {args: []string{"-read-only=false", "-send-allowlist", "/tmp/list.json", "-addr", "0.0.0.0:1"}},
	} {
		t.Run(name, func(t *testing.T) {
			t.Setenv("WHATSAPP_MCP_READ_ONLY", "")
			t.Setenv("WHATSAPP_MCP_SEND_ALLOWLIST", tc.env)
			output, err := os.CreateTemp(t.TempDir(), "stderr")
			if err != nil {
				t.Fatal(err)
			}
			defer output.Close()
			originalStderr := os.Stderr
			os.Stderr = output
			defer func() { os.Stderr = originalStderr }()

			code := runServe(t.TempDir(), &security.Redactor{}, tc.args)
			raw, err := os.ReadFile(output.Name())
			if err != nil {
				t.Fatal(err)
			}
			if code != 2 || !strings.Contains(string(raw), "requires -read-only") {
				t.Fatalf("code %d, stderr %s", code, raw)
			}
		})
	}
}
