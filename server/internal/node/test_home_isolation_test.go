package node

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/nwverse/persona/server/internal/identity"
	"github.com/nwverse/persona/server/internal/nodeclient"
)

// TestNodeTestsRunUnderThrowawayHome is the anti-pollution guard for the incidents where a plain
// `go test ./internal/node/` rewrote the developer's live ~/.claude / ~/.persona hook and MCP settings to the
// deleted go-build test binary (exit 127 for every new Persona session) or bound the live node's Unix sockets in
// ~/.persona. TestMain redirects HOME (and clears PERSONA_HOME plus its legacy alias) to a throw-away directory for
// the whole binary, and the marker is inherited by the partition children. This test fails if that isolation is
// removed, so neither config installers nor socket listeners can reach the real user state from a bare package run.
func TestNodeTestsRunUnderThrowawayHome(t *testing.T) {
	marker := os.Getenv(nodeTestHomeMarker)
	if marker == "" {
		t.Fatal("TestMain must set " + nodeTestHomeMarker + " to the throw-away HOME")
	}
	home, err := os.UserHomeDir()
	if err != nil {
		t.Fatal(err)
	}
	resolvedMarker, err := filepath.EvalSymlinks(marker)
	if err != nil {
		t.Fatal(err)
	}
	resolvedHome, err := filepath.EvalSymlinks(home)
	if err != nil {
		t.Fatal(err)
	}
	if resolvedHome != resolvedMarker {
		t.Fatalf("HOME=%q does not point at the isolated home %q", home, marker)
	}
	if !strings.HasPrefix(filepath.Base(resolvedHome), "persona-node-test-home-") {
		t.Fatalf("HOME=%q is not a throw-away node test home; a bare go test could rewrite the real ~/.persona", home)
	}
	if v := os.Getenv("PERSONA_HOME"); v != "" {
		t.Fatalf("PERSONA_HOME=%q must be cleared for the node test run", v)
	}
	if v := os.Getenv(legacyEnv("PERSONA_HOME")); v != "" {
		t.Fatalf("the former PERSONA_HOME name=%q must be cleared for the node test run", v)
	}
	// The default state directory every installer falls back to must live inside the isolated HOME, never the
	// developer's real one.
	if got, want := identity.DataDir(home), filepath.Join(home, ".persona"); got != want {
		t.Fatalf("default state directory = %q, want %q", got, want)
	}
	if !strings.HasPrefix(filepath.Clean(identity.DataDir(home)), filepath.Clean(resolvedHome)+string(filepath.Separator)) {
		t.Fatalf("state directory %q escapes the isolated HOME %q", identity.DataDir(home), resolvedHome)
	}
	wantPrefix := filepath.Clean(resolvedHome) + string(filepath.Separator)
	for _, p := range []string{identity.HomeDir(), AttachSocketPath(), nodeclient.SocketPath(), RuntimeSocketPath()} {
		if !strings.HasPrefix(filepath.Clean(p), wantPrefix) {
			t.Fatalf("node state/socket path %q escapes the isolated HOME %q", p, resolvedHome)
		}
	}
}

// TestNodeTestHomeMarkerIsInheritedByPartitionEnvironment pins the contract partition_test.go relies on: partition
// children are spawned with os.Environ, so the marker and redirected HOME must be present in the process environment
// TestMain set up. This is a static assertion on the environment the child will inherit.
func TestNodeTestHomeEnvironmentIsChildSafe(t *testing.T) {
	if os.Getenv(nodeTestHomeMarker) == "" {
		t.Fatal("marker missing")
	}
	home := os.Getenv("HOME")
	if home == "" || !filepath.IsAbs(home) {
		t.Fatalf("HOME=%q must be an absolute isolated directory", home)
	}
	if _, err := os.Stat(home); err != nil {
		t.Fatalf("isolated HOME %q does not exist: %v", home, err)
	}
}
