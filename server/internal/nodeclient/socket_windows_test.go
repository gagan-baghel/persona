//go:build windows

package nodeclient

import (
	"bufio"
	"context"
	"net"
	"os"
	"path/filepath"
	"testing"
)

func TestWindowsSocketPathUsesIsolatedSubdirAndKeepsAuxPathsInDataDir(t *testing.T) {
	home := t.TempDir()
	dataDir := filepath.Join(home, "state")
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	t.Setenv("PERSONA_HOME", dataDir)

	if got, want := DataDir(), dataDir; got != want {
		t.Fatalf("DataDir() = %q, want %q", got, want)
	}
	if got, want := SocketPath(), filepath.Join(dataDir, "run", "sock", "node.sock"); got != want {
		t.Fatalf("SocketPath() = %q, want %q", got, want)
	}
	if got, want := LegacySocketPath(), filepath.Join(dataDir, "node.sock"); got != want {
		t.Fatalf("LegacySocketPath() = %q, want %q", got, want)
	}
	if got, want := LaunchKeyPath(), filepath.Join(dataDir, "launch.key"); got != want {
		t.Fatalf("LaunchKeyPath() = %q, want %q", got, want)
	}
	if got, want := RestartMarkPath(), filepath.Join(dataDir, restartMarkFile); got != want {
		t.Fatalf("RestartMarkPath() = %q, want %q", got, want)
	}
}

func TestWindowsDialFallsBackToLegacySocketDuringRollingUpgrade(t *testing.T) {
	dir, err := os.MkdirTemp("", "nc-win-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(dir) })
	t.Setenv("HOME", dir)
	t.Setenv("USERPROFILE", dir)
	t.Setenv("PERSONA_HOME", dir)

	ln, err := net.Listen("unix", LegacySocketPath())
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	go func() {
		c, err := ln.Accept()
		if err != nil {
			return
		}
		defer c.Close()
		_, _ = bufio.NewReader(c).ReadBytes('\n')
		_, _ = c.Write([]byte(`{"ok":true,"legacy":true}` + "\n"))
	}()

	if !hasNodeSocket() {
		t.Fatal("hasNodeSocket() = false while legacy socket exists")
	}
	line, err := Dial(context.Background(), Request{Kind: "ping"})
	if err != nil || string(line) != "{\"ok\":true,\"legacy\":true}\n" {
		t.Fatalf("Dial fallback = (%q, %v), want legacy response", string(line), err)
	}
}
