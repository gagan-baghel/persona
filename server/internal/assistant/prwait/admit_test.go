package prwait

import (
	"context"
	"errors"
	"testing"
)

func TestAdmitDraftReviewRefused(t *testing.T) {
	d := Admit(Fact{available: true, state: "open", draft: true}, "merge_review", "")
	if d.Refuse() == "" {
		t.Fatal("draft merge_review must be refused")
	}
	d = Admit(Fact{available: true, state: "open", draft: true}, "external_event", "terminal_or_review")
	if d.Refuse() == "" {
		t.Fatal("draft terminal_or_review must be refused")
	}
}

func TestAdmitDraftTerminalWarnsOnly(t *testing.T) {
	d := Admit(Fact{available: true, state: "open", draft: true}, "external_event", "terminal")
	if d.Refuse() != "" || d.Warn() == "" {
		t.Fatalf("draft terminal should warn, got %+v", d)
	}
}

func TestAdmitClosedUnmergedRefused(t *testing.T) {
	for _, event := range []string{"merged", "terminal", "terminal_or_review"} {
		d := Admit(Fact{available: true, state: "closed", draft: false}, "external_event", event)
		if d.Refuse() == "" {
			t.Fatalf("closed-unmerged with event %s must be refused", event)
		}
	}
	d := Admit(Fact{available: true, state: "closed", merged: false}, "merge_review", "")
	if d.Refuse() == "" {
		t.Fatal("closed-unmerged merge_review must be refused")
	}
}

func TestAdmitMergedRefusedForFutureEvent(t *testing.T) {
	d := Admit(Fact{available: true, state: "merged", merged: true}, "external_event", "merged")
	if d.Refuse() == "" {
		t.Fatal("already merged PR must not register a future merged wait")
	}
}

func TestAdmitOpenReadyAllowed(t *testing.T) {
	for _, tc := range []struct {
		kind, event string
	}{
		{"merge_review", ""},
		{"external_event", "terminal"},
		{"external_event", "merged"},
		{"external_event", "terminal_or_review"},
	} {
		d := Admit(Fact{available: true, state: "open"}, tc.kind, tc.event)
		if d.Refuse() != "" || d.Warn() != "" {
			t.Fatalf("open ready %s/%s rejected: %+v", tc.kind, tc.event, d)
		}
	}
}

func TestAdmitUnknownFactsNeverRefuse(t *testing.T) {
	d := Admit(Fact{available: false}, "merge_review", "")
	if d.Refuse() != "" || d.Warn() != "" {
		t.Fatalf("unknown facts must defer to observation: %+v", d)
	}
}

func TestParseGitHubPR(t *testing.T) {
	repo, n, ok := ParseGitHubPR("https://github.com/nwverse/persona/pull/29997/files")
	if !ok || repo != "nwverse/persona" || n != 29997 {
		t.Fatalf("ref = %q %d %v", repo, n, ok)
	}
	if _, _, ok := ParseGitHubPR("https://example.com/team/project/merge_requests/42"); ok {
		t.Fatal("non-/pull/ URL should not parse")
	}
}

func TestCheckFetchErrorDefers(t *testing.T) {
	d := Check(context.Background(), Binding{url: "https://github.com/o/r/pull/1", kind: "merge_review"},
		func(context.Context, string, int) (Status, error) { return Status{}, errors.New("offline") })
	if d.Refuse() != "" {
		t.Fatalf("fetch error must defer, got %q", d.Refuse())
	}
	d = Check(context.Background(), Binding{url: "https://github.com/o/r/pull/1", kind: "merge_review"},
		func(context.Context, string, int) (Status, error) { return Status{state: "open", draft: true}, nil })
	if d.Refuse() == "" {
		t.Fatal("draft review should refuse")
	}
}

// A wait on the PR the current park already waits on is that park taken over or registered again, not a new wait.
func TestSamePR(t *testing.T) {
	const pr = "https://github.com/acme/widgets/pull/42"
	for _, tc := range []struct {
		a, b string
		want bool
	}{
		{pr, pr, true},
		{pr, "https://github.com/Acme/Widgets/pull/42", true},
		{pr, pr + "/files", true},
		{pr, "https://github.com/acme/widgets/pull/43", false},
		{pr, "https://github.com/acme/other/pull/42", false},
		{pr, "", false},
		{"", "", false},
		{"https://example.org/acme/widgets/pull/42", "https://example.org/acme/widgets/pull/42", false},
	} {
		if got := SamePR(tc.a, tc.b); got != tc.want {
			t.Errorf("SamePR(%q, %q) = %v, want %v", tc.a, tc.b, got, tc.want)
		}
	}
}
