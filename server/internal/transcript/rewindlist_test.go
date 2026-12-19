package transcript

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// Where the app's prompt sits in Claude Code's /rewind list (#5397): a slash command written as system lines is one of
// the user's messages in the app and not in Claude's list; one written as a user line (older Claude Code) is in both.
func TestAsListedLeavesOutLocalCommands(t *testing.T) {
	lines := []string{
		`{"type":"user","uuid":"u1","parentUuid":null,"timestamp":"2026-11-06T09:00:00Z","message":{"role":"user","content":"again"}}`,
		`{"type":"assistant","uuid":"a1","parentUuid":"u1","timestamp":"2026-11-06T09:00:05Z","message":{"id":"m1","role":"assistant","content":[{"type":"text","text":"one"}]}}`,
		// An older Claude Code: the command and its output as user lines (Claude lists the command).
		`{"type":"user","uuid":"o1","parentUuid":"a1","timestamp":"2026-11-06T09:00:30Z","message":{"role":"user","content":"<command-name>/model</command-name>\n            <command-message>model</command-message>\n            <command-args></command-args>"},"version":"2.1.30"}`,
		`{"type":"user","uuid":"o2","parentUuid":"o1","timestamp":"2026-11-06T09:00:30Z","message":{"role":"user","content":"<local-command-stdout>Kept model as Model 5</local-command-stdout>"},"version":"2.1.30"}`,
		`{"type":"user","uuid":"u2","parentUuid":"o2","timestamp":"2026-11-06T09:01:00Z","message":{"role":"user","content":"again"}}`,
		`{"type":"assistant","uuid":"a2","parentUuid":"u2","timestamp":"2026-11-06T09:01:05Z","message":{"id":"m2","role":"assistant","content":[{"type":"text","text":"two"}]}}`,
		// Newer: /rename as system lines (not listed).
		`{"type":"system","subtype":"local_command","uuid":"c1","parentUuid":"a2","timestamp":"2026-11-06T09:02:00Z","content":"<command-name>/rename</command-name>\n            <command-message>rename</command-message>\n            <command-args>again</command-args>","level":"info","isMeta":false,"version":"2.1.309"}`,
		`{"type":"system","subtype":"local_command","uuid":"c2","parentUuid":"c1","timestamp":"2026-11-06T09:02:00Z","content":"<local-command-stdout>Session renamed to: again</local-command-stdout>","level":"info","isMeta":false,"commandRun":{"command":"rename","args":"again"},"version":"2.1.309"}`,
		`{"type":"user","uuid":"u3","parentUuid":"c2","timestamp":"2026-11-06T09:03:00Z","message":{"role":"user","content":"again"}}`,
	}
	p := filepath.Join(t.TempDir(), "t.jsonl")
	if err := os.WriteFile(p, []byte(strings.Join(lines, "\n")+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	f := NewFile(p)
	if _, err := f.Refresh(); err != nil {
		t.Fatal(err)
	}
	// The app: again, /model, again, /rename again, again.
	for _, c := range []struct {
		name               string
		prompt             string
		occurrence, after  int
		wantOcc, wantAfter int
		ok                 bool
	}{
		{"the last one", "again", 1, 0, 1, 0, true},
		{"before /rename", "again", 2, 2, 2, 1, true},
		{"the first", "again", 3, 4, 3, 3, true},
		{"/model is listed", "/model", 1, 3, 1, 2, true},
		{"/rename is not", "/rename again", 1, 1, 0, 0, false},
		{"a count off", "again", 2, 1, 0, 0, false},
		{"not there", "again", 4, 5, 0, 0, false},
	} {
		occ, after, ok := f.AsListed(c.prompt, c.occurrence, c.after)
		if ok != c.ok || occ != c.wantOcc || after != c.wantAfter {
			t.Errorf("%s: %d, %d, %v; want %d, %d, %v", c.name, occ, after, ok, c.wantOcc, c.wantAfter, c.ok)
		}
	}
}

// A message Claude Code took back (#24231) is one of the user's messages in the app (its items stay) and not in Claude's
// /rewind list (measured on 2.1.337: the list held only the conversation's messages).
func TestAsListedLeavesOutWithdrawnMessages(t *testing.T) {
	lines := []string{
		`{"type":"user","uuid":"u1","parentUuid":null,"timestamp":"2026-11-06T09:00:00Z","message":{"role":"user","content":"again"}}`,
		`{"type":"assistant","uuid":"a1","parentUuid":"u1","timestamp":"2026-11-06T09:00:05Z","message":{"id":"m1","role":"assistant","content":[{"type":"text","text":"one"}]}}`,
		`{"type":"system","subtype":"turn_duration","uuid":"t1","parentUuid":"a1","timestamp":"2026-11-06T09:00:06Z","durationMs":6000}`,
		`{"type":"user","uuid":"w1","parentUuid":"t1","timestamp":"2026-11-06T09:01:00Z","message":{"role":"user","content":"again"}}`,
		`{"type":"attachment","uuid":"x1","parentUuid":"w1","timestamp":"2026-11-06T09:01:00Z","attachment":{"type":"environment"}}`,
		`{"type":"user","uuid":"u2","parentUuid":"t1","timestamp":"2026-11-06T09:02:00Z","message":{"role":"user","content":"again"}}`,
		`{"type":"assistant","uuid":"a2","parentUuid":"u2","timestamp":"2026-11-06T09:02:05Z","message":{"id":"m2","role":"assistant","content":[{"type":"text","text":"two"}]}}`,
	}
	p := filepath.Join(t.TempDir(), "t.jsonl")
	if err := os.WriteFile(p, []byte(strings.Join(lines, "\n")+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	f := NewFile(p)
	if _, err := f.Refresh(); err != nil {
		t.Fatal(err)
	}
	if !f.IsWithdrawn("w1") {
		t.Fatal("w1 is not withdrawn")
	}
	// The app: again, again (withdrawn), again. Claude's list: again, again.
	for _, c := range []struct {
		name               string
		occurrence, after  int
		wantOcc, wantAfter int
		ok                 bool
	}{
		{"the last one", 1, 0, 1, 0, true},
		{"the withdrawn one", 2, 1, 0, 0, false},
		{"the first", 3, 2, 2, 1, true},
	} {
		occ, after, ok := f.AsListed("again", c.occurrence, c.after)
		if ok != c.ok || occ != c.wantOcc || after != c.wantAfter {
			t.Errorf("%s: %d, %d, %v; want %d, %d, %v", c.name, occ, after, ok, c.wantOcc, c.wantAfter, c.ok)
		}
	}
}

func TestResolveRewindItem(t *testing.T) {
	lines := []string{
		`{"type":"user","uuid":"u1","parentUuid":null,"timestamp":"2026-11-06T09:00:00Z","message":{"role":"user","content":"again"}}`,
		`{"type":"assistant","uuid":"a1","parentUuid":"u1","timestamp":"2026-11-06T09:00:05Z","message":{"id":"m1","role":"assistant","content":[{"type":"text","text":"one"}]}}`,
		`{"type":"user","uuid":"u2","parentUuid":"a1","timestamp":"2026-11-06T09:01:00Z","message":{"role":"user","content":[{"type":"image","source":{"type":"base64","media_type":"image/png","data":"iVBORw0KGgo="}},{"type":"text","text":"with image"}]}}`,
		`{"type":"assistant","uuid":"a2","parentUuid":"u2","timestamp":"2026-11-06T09:01:05Z","message":{"id":"m2","role":"assistant","content":[{"type":"text","text":"two"}]}}`,
		`{"type":"system","subtype":"local_command","uuid":"c1","parentUuid":"a2","timestamp":"2026-11-06T09:02:00Z","content":"<command-name>/rename</command-name>\n            <command-message>rename</command-message>\n            <command-args>again</command-args>","level":"info","isMeta":false,"version":"2.1.309"}`,
		`{"type":"user","uuid":"img1","parentUuid":"c1","timestamp":"2026-11-06T09:02:30Z","message":{"role":"user","content":[{"type":"image","source":{"type":"base64","media_type":"image/png","data":"iVBORw0KGgo="}}]}}`,
		`{"type":"user","uuid":"u3","parentUuid":"img1","timestamp":"2026-11-06T09:03:00Z","message":{"role":"user","content":"again"}}`,
	}
	p := filepath.Join(t.TempDir(), "t.jsonl")
	if err := os.WriteFile(p, []byte(strings.Join(lines, "\n")+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	f := NewFile(p)
	if _, err := f.Refresh(); err != nil {
		t.Fatal(err)
	}

	for _, tc := range []struct {
		name       string
		targetID   string
		wantPrompt string
		wantOcc    int
		wantAfter  int
		wantUUID   string
		wantListed bool
		wantFound  bool
	}{
		{"first duplicate before local command", "u1#0", "again", 2, 4, "u1", true, true},
		{"image followed by text has no leading newline", "u2#0", "with image", 1, 3, "u2", true, true},
		{"last prompt", "u3#0", "again", 1, 0, "u3", true, true},
		{"assistant item is not listed", "a1#0", "", 0, 0, "", false, true},
		{"local slash command is not listed", "c1#0", "", 0, 0, "c1", false, true},
		{"image-only prompt is not listed", "img1#0", "", 0, 0, "img1", false, true},
		{"missing item is not found", "missing#0", "", 0, 0, "", false, false},
		{"blank id is not found", "   ", "", 0, 0, "", false, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			prompt, occ, after, uuid, listed, found := f.ResolveRewindItem(tc.targetID)
			if prompt != tc.wantPrompt || occ != tc.wantOcc || after != tc.wantAfter || uuid != tc.wantUUID || listed != tc.wantListed || found != tc.wantFound {
				t.Fatalf("ResolveRewindItem(%q) = (%q, %d, %d, %q, listed=%v, found=%v), want (%q, %d, %d, %q, listed=%v, found=%v)",
					tc.targetID, prompt, occ, after, uuid, listed, found,
					tc.wantPrompt, tc.wantOcc, tc.wantAfter, tc.wantUUID, tc.wantListed, tc.wantFound)
			}
			if listed {
				if _, _, ok := f.AsListed(prompt, occ, after); !ok {
					t.Fatalf("AsListed(%q, %d, %d) = false for listed item %q", prompt, occ, after, tc.targetID)
				}
			}
		})
	}
}

func TestAsListedLoadsOlderWindows(t *testing.T) {
	defer func(w int64) { windowBytes = w }(windowBytes)
	padding := strings.Repeat("p", 900)
	lines := []string{
		`{"type":"user","uuid":"u1","parentUuid":null,"timestamp":"2026-11-06T09:00:00Z","message":{"role":"user","content":"again"}}`,
		`{"type":"assistant","uuid":"a1","parentUuid":"u1","timestamp":"2026-11-06T09:00:05Z","message":{"id":"m1","role":"assistant","content":[{"type":"text","text":"` + padding + `"}]}}`,
		`{"type":"system","subtype":"local_command","uuid":"c1","parentUuid":"a1","timestamp":"2026-11-06T09:01:00Z","content":"<command-name>/rename</command-name>\n<command-message>rename</command-message>\n<command-args>again</command-args>","level":"info","isMeta":false,"version":"2.1.309"}`,
		`{"type":"user","uuid":"u2","parentUuid":"c1","timestamp":"2026-11-06T09:02:00Z","message":{"role":"user","content":"middle"}}`,
		`{"type":"assistant","uuid":"a2","parentUuid":"u2","timestamp":"2026-11-06T09:02:05Z","message":{"id":"m2","role":"assistant","content":[{"type":"text","text":"` + padding + `"}]}}`,
		`{"type":"user","uuid":"u3","parentUuid":"a2","timestamp":"2026-11-06T09:03:00Z","message":{"role":"user","content":"again"}}`,
		`{"type":"assistant","uuid":"a3","parentUuid":"u3","timestamp":"2026-11-06T09:03:05Z","message":{"id":"m3","role":"assistant","content":[{"type":"text","text":"` + padding + `"}]}}`,
	}
	p := filepath.Join(t.TempDir(), "paged.jsonl")
	if err := os.WriteFile(p, []byte(strings.Join(lines, "\n")+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	// Keep windowBytes small enough that Refresh only loads the tail window (u1/c1 stay cold).
	windowBytes = 1200
	f := NewFile(p)
	if _, err := f.Refresh(); err != nil {
		t.Fatal(err)
	}
	f.mu.Lock()
	baseBefore := f.base
	f.mu.Unlock()
	if baseBefore == 0 {
		t.Fatalf("expected paged tail window with f.base > 0, got 0")
	}
	// Invalid arguments must return false without loading older windows.
	if _, _, ok := f.AsListed("", 1, 0); ok {
		t.Fatal("AsListed with empty prompt unexpectedly succeeded")
	}
	f.mu.Lock()
	baseAfterInvalid := f.base
	f.mu.Unlock()
	if baseAfterInvalid != baseBefore {
		t.Fatalf("invalid AsListed loaded older windows: base %d -> %d", baseBefore, baseAfterInvalid)
	}
	// App prompts: u1("again"), c1("/rename again"), u2("middle"), u3("again") -> u1 has occurrence=2, after=3.
	// Claude's /rewind list excludes c1 -> listedOccurrence=2, listedAfter=2.
	occ, after, ok := f.AsListed("again", 2, 3)
	if !ok || occ != 2 || after != 2 {
		t.Fatalf("AsListed(\"again\", 2, 3) on paged transcript = (%d, %d, %v), want (2, 2, true)", occ, after, ok)
	}
}
