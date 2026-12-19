//go:build linux

package nodeupdate

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// fakeSystemdRun writes its first argument and stderr, then exits 1 like a systemd-run that cannot reach a bus.
func installFailingSystemdRun(t *testing.T, stderrText string) string {
	t.Helper()
	bin := t.TempDir()
	log := filepath.Join(t.TempDir(), "systemd-args")
	script := "#!/bin/sh\n" +
		"printf '%s\\n' \"$1\" >\"" + log + "\"\n" +
		"printf '%s' '" + stderrText + "' >&2\n" +
		"exit 1\n"
	if err := os.WriteFile(filepath.Join(bin, "systemd-run"), []byte(script), 0o700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	return log
}

func TestSystemdWatchdogFailureIncludesStderrAndScope(t *testing.T) {
	for _, tc := range []struct {
		name      string
		start     func(string, string, string) error
		wantFlag  string
		wantLabel string
	}{
		{name: "user", start: startSystemdWatchdog, wantFlag: "--user", wantLabel: "user"},
		{name: "system", start: startSystemSystemdWatchdog, wantFlag: "--system", wantLabel: "system"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			const diag = "Failed to connect to bus: No such file or directory"
			log := installFailingSystemdRun(t, diag)
			err := tc.start("/nonexistent/backup", "/nonexistent/marker", "0123456789abcdef0123456789abcdef")
			if err == nil {
				t.Fatal("expected systemd-run failure")
			}
			msg := err.Error()
			for _, want := range []string{"exit status 1", diag, "independent systemd " + tc.wantLabel + " watchdog"} {
				if !strings.Contains(msg, want) {
					t.Fatalf("error %q does not contain %q", msg, want)
				}
			}
			args, err := os.ReadFile(log)
			if err != nil {
				t.Fatal(err)
			}
			if strings.TrimSpace(string(args)) != tc.wantFlag {
				t.Fatalf("systemd-run first arg = %q, want %q", strings.TrimSpace(string(args)), tc.wantFlag)
			}
		})
	}
}

func TestSystemdWatchdogStderrIsBounded(t *testing.T) {
	// More than the 4 KiB capture limit; the tail marker must be discarded.
	stderrText := "HEAD-MARKER " + strings.Repeat("a", maxSystemdRunStderr*2) + " TAIL-MARKER"
	installFailingSystemdRun(t, stderrText)
	err := startSystemdWatchdog("/nonexistent/backup", "/nonexistent/marker", "0123456789abcdef0123456789abcdef")
	if err == nil {
		t.Fatal("expected systemd-run failure")
	}
	msg := err.Error()
	if !strings.Contains(msg, "HEAD-MARKER") {
		t.Fatalf("bounded error dropped the leading diagnostic: %q", msg)
	}
	if strings.Contains(msg, "TAIL-MARKER") {
		t.Fatalf("stderr was not bounded: %q", msg)
	}
}

func TestLimitedStderrKeepsPrefixAndReportsAllConsumed(t *testing.T) {
	var w limitedStderr
	w.limit = 4
	n, err := w.Write([]byte("abcdefgh"))
	if err != nil || n != 8 {
		t.Fatalf("Write = (%d, %v), want (8, nil)", n, err)
	}
	if got := w.String(); got != "abcd" {
		t.Fatalf("captured %q, want abcd", got)
	}
	n, err = w.Write([]byte("ij"))
	if err != nil || n != 2 {
		t.Fatalf("overflow Write = (%d, %v), want (2, nil)", n, err)
	}
	if got := w.String(); got != "abcd" {
		t.Fatalf("overflow changed capture to %q", got)
	}
}
