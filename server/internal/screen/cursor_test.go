package screen

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func readCursorSample(t *testing.T, name string) string {
	t.Helper()
	b, err := os.ReadFile(filepath.Join("testdata", name))
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

// cursor-agent 2026.12.04's command approval, as herdr reads it in text and in color.
func TestReadCursorApprovalShell(t *testing.T) {
	for _, name := range []string{"cursor-2026.12.04-shell-approval.txt", "cursor-2026.12.04-shell-approval.ansi"} {
		a := ReadCursorApproval(readCursorSample(t, name))
		if a == nil {
			t.Fatalf("%s: no approval read", name)
		}
		if a.Kind() != "shell" || a.Question() != "Run this command?" || a.Command() != "git status" ||
			a.Detail() != "Not in allowlist: git status" || len(a.options) != 4 {
			t.Fatalf("%s: %+v", name, a)
		}
		want := []cursorOption{
			{"Run (once)", "y", CursorAllow},
			{"Add Shell(git status) to allowlist?", "tab", CursorAlways},
			{"Run Everything", "shift+tab", CursorAll},
			{"Skip & tell the agent what to do instead", "n", CursorDecline},
		}
		for i, o := range want {
			if a.options[i] != o {
				t.Errorf("%s: option %d = %+v, want %+v", name, i, a.options[i], o)
			}
		}
		if key, _, ok := a.Option(CursorAlways); !ok || key != "tab" {
			t.Errorf("%s: always option = %q %v", name, key, ok)
		}
		if a.Rev() == "" {
			t.Fatalf("%s: no rev", name)
		}
	}
	// The arrow on another option is the same box; another command is another one.
	text := readCursorSample(t, "cursor-2026.12.04-shell-approval.txt")
	a := ReadCursorApproval(text)
	moved := strings.Replace(strings.Replace(text, "  → Run (once) (y)", "    Run (once) (y)", 1),
		"    Run Everything (shift+tab)", "  → Run Everything (shift+tab)", 1)
	if b := ReadCursorApproval(moved); b == nil || b.Rev() != a.Rev() {
		t.Fatalf("arrow moved: %+v", b)
	}
	other := strings.ReplaceAll(text, "git status", "git log")
	if b := ReadCursorApproval(other); b == nil || b.Rev() == a.Rev() || b.Command() != "git log" {
		t.Fatalf("other command: %+v", b)
	}
}

// Screens without an approval at the bottom: an idle Cursor, the plan-mode build question (a numbered box the generic
// reader handles), an approval scrolled up by later output, and a box without its decline option.
func TestReadCursorApprovalNone(t *testing.T) {
	approval := readCursorSample(t, "cursor-2026.12.04-shell-approval.txt")
	for name, text := range map[string]string{
		"idle":       readCursorSample(t, "cursor-2026.12.04-idle.txt"),
		"plan ready": readCursorSample(t, "cursor-2026.12.04-plan-ready.ansi"),
		"scrolled":   approval + "\n  clean tree\n\n  → Add a follow-up\n",
		"no decline": strings.Replace(approval, "    Skip & tell the agent what to do instead (esc or n)\n", "", 1),
		"empty":      "",
	} {
		if a := ReadCursorApproval(text); a != nil {
			t.Errorf("%s: read %+v", name, a)
		}
	}
}

func TestCursorKey(t *testing.T) {
	for in, want := range map[string]string{"y": "y", "tab": "tab", "shift+tab": "shift+tab", "esc or n": "n",
		"esc or n or p": "n", "esc": "escape"} {
		if got := cursorKey(in); got != want {
			t.Errorf("cursorKey(%q) = %q, want %q", in, got, want)
		}
	}
}
