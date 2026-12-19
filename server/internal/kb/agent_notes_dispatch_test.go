package kb

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/nwverse/persona/server/internal/prompts"
)

func TestParseAgentNote(t *testing.T) {
	header := "\ufeff---\r\ntitle: Example\r\nagent_notes:\r\n  always: true\r\n  repos: [fixture/widget]\r\n  dirs: [\"**/widget-*\"]\r\n---\r\n"
	const body = "# Example\r\n\r\nRule text\r\n"
	scope, got := parseAgentNote(header + body)
	if !scope.Always || !slices.Equal(scope.Repos, []string{"fixture/widget"}) ||
		!slices.Equal(scope.Dirs, []string{"**/widget-*"}) || got != body {
		t.Fatalf("got %+v and %q", scope, got)
	}
	if scope, got := parseAgentNote(body); scope.Always || got != body {
		t.Fatalf("plain Markdown changed: %+v, %q", scope, got)
	}
	if scope, _ := parseAgentNote("---\nagent_notes: broken\n---\n" + body); scope.Always || len(scope.Repos)+len(scope.Dirs) != 0 {
		t.Fatalf("invalid metadata gave a scope: %+v", scope)
	}
}

func TestAgentNotesDispatchSelectionAndBudget(t *testing.T) {
	archive := t.TempDir()
	write := func(path, text string) {
		t.Helper()
		file := filepath.Join(archive, path, "agent-notes.md")
		if err := os.MkdirAll(filepath.Dir(file), 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(file, []byte(text), 0600); err != nil {
			t.Fatal(err)
		}
	}
	write("topics/always", "---\nagent_notes: {always: true}\n---\n# Always\n"+strings.Repeat("a", 6000))
	write("projects/repo", "---\nagent_notes: {repos: [fixture/widget]}\n---\n# Repository\n"+strings.Repeat("b", 1200))
	write("projects/directory", "---\nagent_notes: {dirs: [\"**/widget-*\" ]}\n---\n# Directory\nCheck fixtures.")
	write("projects/unrelated", "---\nagent_notes: {repos: [fixture/other]}\n---\n# Unrelated\nAnother project.")
	write("topics/large", "# Large topic\n"+strings.Repeat("c", 2000))
	write("topics/named", "# Named\nRead the acceptance criteria.")
	write("chats/private", "---\nagent_notes: {always: true}\n---\nPrivate source")
	titles := func(rows []prompts.AgentNote) []string {
		var out []string
		for _, row := range rows {
			out = append(out, row.Title)
		}
		return out
	}
	for _, tc := range []struct {
		name            string
		budget, omitted int
		full, index     []string
	}{
		{"default", 8192, 1, []string{"Always", "Directory", "Repository", "Named"}, []string{"Unrelated", "Large topic"}},
		{"smaller", 1024, 3, []string{"Directory", "Named"}, []string{"Repository", "Unrelated", "Always", "Large topic"}},
		{"larger", 16384, 0, []string{"Always", "Directory", "Repository", "Large topic", "Named"}, []string{"Unrelated"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			named := []string{"large", "named", "always", "named"}
			full, index, omitted := AgentNotesForDispatch(t.Context(), archive, "github.com/fixture/widget", "/work/widget-test/src", "", "", "", named, tc.budget)
			if got := titles(full); !slices.Equal(got, tc.full) {
				t.Fatalf("full notes = %v, want %v", got, tc.full)
			}
			if got := titles(index); omitted != tc.omitted || !slices.Equal(got, tc.index) {
				t.Fatalf("index = %v, omitted = %d; want %v and %d", got, omitted, tc.index, tc.omitted)
			}
			for _, row := range index {
				if row.Text != "" {
					t.Fatalf("index carried body: %q", row.Path)
				}
			}
		})
	}
}

func TestAgentNotesDispatchTaskProject(t *testing.T) {
	archive := t.TempDir()
	for path, text := range map[string]string{
		"projects/billing": "# Billing\nRun the ledger fixtures.",
		"topics/billing":   "# Billing topic\nA topic that shares the slug.",
		"projects/other":   "# Other\nAnother project.",
	} {
		file := filepath.Join(archive, path, "agent-notes.md")
		if err := os.MkdirAll(filepath.Dir(file), 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(file, []byte(text), 0600); err != nil {
			t.Fatal(err)
		}
	}
	paths := func(rows []prompts.AgentNote) []string {
		var out []string
		for _, row := range rows {
			out = append(out, row.Path)
		}
		return out
	}
	full, index, _ := AgentNotesForDispatch(t.Context(), archive, "", "", "", "", "billing", nil, 8192)
	if got, want := paths(full), []string{"projects/billing/agent-notes.md"}; !slices.Equal(got, want) {
		t.Fatalf("full notes = %v, want %v", got, want)
	}
	if got, want := paths(index), []string{"projects/other/agent-notes.md", "topics/billing/agent-notes.md"}; !slices.Equal(got, want) {
		t.Fatalf("index = %v, want %v", got, want)
	}
	if full, _, _ := AgentNotesForDispatch(t.Context(), archive, "", "", "", "", "", nil, 8192); len(full) != 0 {
		t.Fatalf("no project still carried %v in full", paths(full))
	}
}
