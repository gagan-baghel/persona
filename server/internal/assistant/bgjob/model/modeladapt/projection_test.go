package modeladapt

import (
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/nwverse/persona/server/internal/assistant/bgjob/model"
)

func TestSupervisedJobsKeys(t *testing.T) {
	for _, tc := range []struct{ kind, target, key, source, tool, want string }{
		{"builtin", "kb_history", "", "archive", "", "builtin|kb_history||archive|"},
		{"extension_rpc", "example", "import", "", "", "extension_rpc|example|import||"},
		{"extension_read_tool", "example", "", "", "batch_status", "extension_read_tool|example|||batch_status"},
	} {
		k := model.DedupKey(model.ParseProbe(tc.kind, tc.target), model.ParseSelector(tc.key, tc.source, tc.tool))
		if k.Wire() != tc.want {
			t.Fatal(k)
		}
	}
	if model.ParseSelector("x|y", "", "") == model.ParseSelector("x", "y|", "") {
		t.Fatal("separator collision")
	}
}

func TestSupervisedJobsDecisions(t *testing.T) {
	for _, tc := range []struct {
		state, old, want string
		age, until       int64
		resume, moved    bool
	}{
		{"running", "healthy", "stalled", 900, 0, false, false},
		{"running", "stalled", "stalled", 0, 0, false, false},
		{"running", "stalled", "healthy", 901, 0, false, true},
		{"running", "waiting_confirmation", "healthy", 9000, 0, false, false},
		{"resting", "healthy", "healthy", 9000, 3600, true, false},
		{"resting", "healthy", "healthy", 9000, -900, true, false},
		{"resting", "healthy", "resting_overdue", 9000, -901, true, false},
		{"resting", "healthy", "stalled", 0, 0, false, false},
		{"resting", "healthy", "stalled", 0, 86401, true, false},
		{"unknown", "healthy", "healthy", 86400, 0, false, false},
	} {
		a := model.Decide(model.ParseObservation(tc.state, tc.old, tc.resume, tc.moved), model.ParseWindow(tc.age, tc.until, 900, 86400))
		if a.Wire() != tc.want {
			t.Fatalf("%+v: %v", tc, a)
		}
	}
	for _, state := range []string{"waiting_confirmation", "paused", "failed", "probe_error", "completed"} {
		if a := model.Decide(model.ParseObservation(state, "healthy", false, false), model.ParseWindow(0, 0, 900, 86400)); a.Wire() != state {
			t.Fatal(a)
		}
	}
	for _, s := range []string{"password=example", "Bearer example", "api-key: example", "https://user:pass@example.com", "token=example"} {
		if model.ParseText(s).Wire() != "[redacted]" {
			t.Fatal("credential in text")
		}
	}
	s := model.ParseText(strings.Repeat("\u754c", 100)).Wire()
	if len(s) != 255 || !utf8.ValidString(s) {
		t.Fatal(len(s))
	}
}

func TestSupervisedJobsCredentialBoundaries(t *testing.T) {
	for _, s := range []string{"disk-full", "task-42", "ask-user", "desk-sync", "disk-guard", "token_expired", "credential_missing", "secret_rotation", "XOXO", "Slovakia", "sk-1", "monkey=example"} {
		if got := model.ParseText(s).Wire(); got != s {
			t.Errorf("ordinary text %q became %q", s, got)
		}
	}
	for _, s := range []string{
		"access_token = example", "client_secret: example", "\"credential\":\"example\"",
		"Authorization: Basic example", "(sk-example123)", "ghp_example123",
		"ghs_example123", "gho_example123", "glpat-example123", "github_pat_example123",
		"AKIA" + strings.Repeat("X", 16), "eyJexample.payload.signature", "private key: example",
	} {
		if model.ParseText(s).Wire() != "[redacted]" {
			t.Errorf("missed credential form %q", s)
		}
	}
}
