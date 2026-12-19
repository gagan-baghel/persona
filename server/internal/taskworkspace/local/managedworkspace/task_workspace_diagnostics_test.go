package managedworkspace

import (
	"strings"
	"testing"
)

func TestWorkspaceGitStderrSummaryRecognizesLocalWorktreeDiagnostics(t *testing.T) {
	cases := []struct {
		name   string
		stderr string
		want   []string
	}{
		{
			name:   "worktree path already exists",
			stderr: "fatal: '/srv/repo/.persona/workspace/isolated/t1' already exists",
			want:   []string{"already exists"},
		},
		{
			name:   "branch already checked out",
			stderr: "fatal: 'review/x/todo' is already checked out at '/srv/other'",
			want:   []string{"already checked out"},
		},
		{
			name:   "missing but registered worktree",
			stderr: "fatal: '/tmp/gone' is a missing but already registered worktree",
			want:   []string{"missing but already registered worktree"},
		},
		{
			name:   "invalid reference",
			stderr: "fatal: invalid reference: refs/heads/review/x",
			want:   []string{"invalid reference"},
		},
		{
			name:   "not a valid object name",
			stderr: "fatal: Not a valid object name abcdef0123456789",
			want:   []string{"not a valid object name"},
		},
		{
			name:   "cannot lock ref",
			stderr: "fatal: cannot lock ref 'refs/heads/review/x': Unable to create '.git/refs/heads/review/x.lock': File exists.",
			want:   []string{"cannot lock ref"},
		},
		{
			name:   "index lock",
			stderr: "Unable to create '/srv/repo/.git/index.lock': File exists.",
			want:   []string{"index.lock"},
		},
		{
			name:   "unable to create file",
			stderr: "error: unable to create file worktree/file.txt: No such file or directory",
			want:   []string{"unable to create file"},
		},
		{
			name:   "context deadline from git",
			stderr: "fatal: context deadline exceeded",
			want:   []string{"context deadline exceeded"},
		},
		{
			name:   "paths and credentials stay out of the summary",
			stderr: "fatal: unable to create '/Users/alice/secret repo/.git/index.lock' for https://alice:token@example.invalid/repo.git",
			want:   []string{"index.lock"},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := workspaceGitStderrSummary(tc.stderr)
			if got == "unrecognized git diagnostic" {
				t.Fatalf("summary fell back to unrecognized for %q", tc.stderr)
			}
			for _, phrase := range tc.want {
				if !strings.Contains(got, phrase) {
					t.Fatalf("summary %q does not contain %q", got, phrase)
				}
			}
		})
	}
}

func TestWorkspaceGitFailureSummaryTimeoutLabel(t *testing.T) {
	if got := GitFailureSummary("some local failure: already exists", true); !strings.Contains(got, "git command timed out") {
		t.Fatalf("timed-out summary %q must lead with the timeout label", got)
	}
	if got := GitFailureSummary("", true); got != "git command timed out" {
		t.Fatalf("empty stderr on timeout = %q, want the timeout label", got)
	}
	if got := GitFailureSummary("totally unknown noise", true); !strings.Contains(got, "git command timed out") {
		t.Fatalf("unknown stderr on timeout %q must still carry the timeout label", got)
	}
	if got := GitFailureSummary("fatal: already exists", false); strings.Contains(got, "git command timed out") {
		t.Fatalf("non-timeout summary %q must not carry the timeout label", got)
	}
}

func TestWorkspaceGitObjectDiagnostics(t *testing.T) {
	for stderr, want := range map[string]string{
		"warning: lazy fetching disabled; some objects may not be available":                                "lazy fetching disabled",
		"fatal: could not fetch abc123 from promisor remote https://secret.invalid":                         "promisor remote",
		"fatal: missing blob object 'abc123'":                                                               "missing blob",
		"fatal: bad tree object abc123":                                                                     "bad tree object",
		"fatal: unable to read sha1 file of /private/file (abc123)":                                         "unable to read sha1 file",
		"fatal: partial clone failed for /private/path":                                                     "partial clone",
		"fatal: transport 'ext' not allowed":                                                                "transport not allowed",
		"fatal: transport 'private-helper' not allowed\nfatal: could not fetch abc123 from promisor remote": "promisor remote, transport not allowed",
	} {
		if got := GitFailureSummary(stderr, false); got != want {
			t.Errorf("summary = %q, want %q", got, want)
		}
	}
}
