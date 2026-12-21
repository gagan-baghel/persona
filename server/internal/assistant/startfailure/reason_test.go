package startfailure

import (
	"fmt"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/nwverse/persona/server/internal/proto"
	"github.com/nwverse/persona/server/internal/taskworkspace"
)

func TestFormatReasonPreservesWorkspaceCommandsAndRepeatedSpaces(t *testing.T) {
	t.Run("preserves repeated spaces in quoted paths and long local_objects_missing commands", func(t *testing.T) {
		longRepo := "/srv/my  workspace/" + strings.Repeat("nested-dir/", 30) + "partial  repo"
		hydrateCmd := "cd '" + longRepo + "' && git rev-list --objects --no-walk --missing=print feature/long-branch-name -- | sed -n 's/^?//p' | xargs git fetch --no-tags origin"
		unsetCmd := "git config --unset remote.origin.partialclonefilter"
		problem := taskworkspace.Failure("local_objects_missing", "worktree", "op_1", "local", "/tmp/ws")
		problem.Reason = fmt.Sprintf(
			"Partial clone (promisor=true, partialclonefilter=blob:none) lacks local objects for feature/long-branch-name (offline prep, not corruption). Batch-hydrate: %s; for full fetches: %s; then retry.",
			hydrateCmd, unsetCmd,
		)
		full := problem.Error()
		if n := utf8.RuneCountInString(full); n <= proto.CodedStartErrorMax {
			t.Fatalf("fixture must exceed CodedStartErrorMax (%d) to test truncation resistance, got %d runes", proto.CodedStartErrorMax, n)
		}

		got := FormatReason(full, false, fmt.Errorf("prepare failed: %w", problem))
		if got != full {
			t.Fatalf("FormatReason altered or truncated command:\ngot:  %q\nwant: %q", got, full)
		}
		if !strings.Contains(got, hydrateCmd) || !strings.Contains(got, unsetCmd) {
			t.Fatalf("FormatReason lost copyable command:\n%s", got)
		}

		stored := FormatStoredReason(got)
		if stored != full {
			t.Fatalf("FormatStoredReason altered or truncated command:\ngot:  %q\nwant: %q", stored, full)
		}
	})

	t.Run("flattens line breaks without collapsing spaces inside quoted workspace paths", func(t *testing.T) {
		problem := taskworkspace.Failure("local_objects_missing", "worktree", "op_2", "local", "/tmp/ws")
		raw := "task_workspace_local_objects_missing: line one\n\nBatch-hydrate: cd '/srv/a  b' && git fetch\r\nthen retry."
		got := FormatReason(raw, false, problem)
		want := "task_workspace_local_objects_missing: line one Batch-hydrate: cd '/srv/a  b' && git fetch then retry."
		if got != want {
			t.Fatalf("FormatReason = %q, want %q", got, want)
		}
		if stored := FormatStoredReason(raw); stored != want {
			t.Fatalf("FormatStoredReason = %q, want %q", stored, want)
		}
	})

	t.Run("keeps existing clipping and one-line behavior for non-workspace errors", func(t *testing.T) {
		plain := "plain   error\nwith   spaces " + strings.Repeat("x", 300)
		gotPlain := FormatReason(plain, false, fmt.Errorf("%s", plain))
		if strings.Contains(gotPlain, "   ") {
			t.Fatalf("plain error should still collapse spaces: %q", gotPlain)
		}
		if n := utf8.RuneCountInString(gotPlain); n > defaultStartErrorMax+1 {
			t.Fatalf("plain error exceeded 200-rune clip: %d runes", n)
		}

		coded := "coded   refusal " + strings.Repeat("y", 700)
		gotCoded := FormatReason(coded, true, fmt.Errorf("%s", coded))
		if strings.Contains(gotCoded, "   ") {
			t.Fatalf("coded non-workspace error should still collapse spaces: %q", gotCoded)
		}
		if n := utf8.RuneCountInString(gotCoded); n > proto.CodedStartErrorMax+1 {
			t.Fatalf("coded error exceeded CodedStartErrorMax clip: %d runes", n)
		}
	})
}
