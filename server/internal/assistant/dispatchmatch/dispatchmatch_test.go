package dispatchmatch

import (
	"strings"
	"testing"
)

func TestMissing(t *testing.T) {
	reasons := map[string]string{
		"todo_one": "  independent validation  ",
		"todo_two": " \n\t ",
	}
	got := Missing([]string{"todo_one", "todo_two", "todo_three", "todo_one", " "}, reasons)
	want := []string{"todo_two", "todo_three"}
	if len(got) != len(want) {
		t.Fatalf("Missing() = %v, want %v", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("Missing() = %v, want %v", got, want)
		}
	}
	if !Covered(" todo_one ", reasons) {
		t.Fatal("a trimmed id with a reason should be covered")
	}
	if Covered("todo_two", reasons) || Covered("todo_absent", reasons) {
		t.Fatal("empty and absent reasons are not coverage")
	}
	if got := Missing(nil, reasons); len(got) != 0 {
		t.Fatalf("no candidates produced %v", got)
	}
}

func TestTitleAndSessionMatching(t *testing.T) {
	if !SameTitle("  Fix   login crash\n", "fix login crash") {
		t.Fatal("normalized titles should match")
	}
	if SameTitle(" ", "") || SameTitle("fix login", "fix billing") {
		t.Fatal("different or empty titles matched")
	}
	if !SessionIDPrefix("01a2b3c4", "01a2b3c4-session") {
		t.Fatal("valid eight-hex prefix should match")
	}
	if SessionIDPrefix("not-hex!", "not-hex!session") || SessionIDPrefix("01a2", "01a2-session") {
		t.Fatal("invalid or short prefix matched")
	}
}

func TestNeedsReason(t *testing.T) {
	if got := NeedsReason(nil); got != "" {
		t.Fatalf("NeedsReason(nil) = %q", got)
	}
	got := NeedsReason([]string{"todo_one", "todo_two"})
	for _, want := range []string{"distinct_from", "todo_one", "todo_two", "nonempty reason"} {
		if !strings.Contains(got, want) {
			t.Fatalf("NeedsReason() = %q, missing %q", got, want)
		}
	}
}

func TestReadonlyGateSatisfied(t *testing.T) {
	const override = "Owner confirmed separate start"
	for _, tc := range []struct {
		name       string
		todoID     string
		todoDone   bool
		reasons    map[string]string
		ownerStart bool
		want       bool
	}{
		{
			name:       "closed todo with distinct_from passes owner Start",
			todoID:     "todo_audit",
			todoDone:   true,
			reasons:    map[string]string{"todo_audit": "implement approved changes"},
			ownerStart: true,
			want:       true,
		},
		{
			name:       "closed todo without distinct_from blocks owner Start",
			todoID:     "todo_audit",
			todoDone:   true,
			reasons:    map[string]string{"todo_other": "unrelated"},
			ownerStart: true,
			want:       false,
		},
		{
			name:       "closed todo with blank distinct_from reason blocks owner Start",
			todoID:     "todo_audit",
			todoDone:   true,
			reasons:    map[string]string{"todo_audit": "   "},
			ownerStart: true,
			want:       false,
		},
		{
			name:       "closed todo with distinct_from still blocks non-owner auto-start",
			todoID:     "todo_audit",
			todoDone:   true,
			reasons:    map[string]string{"todo_audit": "implement approved changes"},
			ownerStart: false,
			want:       false,
		},
		{
			name:       "spoofed override wording without owner Start is refused",
			todoID:     "todo_audit",
			todoDone:   true,
			reasons:    map[string]string{"todo_audit": override},
			ownerStart: false,
			want:       false,
		},
		{
			name:       "open todo with bare distinct_from still blocks plain owner Start",
			todoID:     "todo_open",
			todoDone:   false,
			reasons:    map[string]string{"todo_open": "separate writable implementation"},
			ownerStart: true,
			want:       false,
		},
		{
			name:       "open todo with owner override wording passes owner Start",
			todoID:     "todo_open",
			todoDone:   false,
			reasons:    map[string]string{"todo_open": override},
			ownerStart: true,
			want:       true,
		},
		{
			name:       "empty todoID never passes",
			todoID:     " ",
			todoDone:   true,
			reasons:    map[string]string{"": override},
			ownerStart: true,
			want:       false,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := ReadonlyGateSatisfied(tc.todoID, tc.todoDone, tc.reasons, tc.ownerStart, override); got != tc.want {
				t.Fatalf("ReadonlyGateSatisfied() = %v, want %v", got, tc.want)
			}
		})
	}
}

func TestReadonlyOverlapErrorKey(t *testing.T) {
	if got := ReadonlyOverlapErrorKey(false); got != "assistant-tasks.readonly_overlap" {
		t.Fatalf("ReadonlyOverlapErrorKey(false) = %q", got)
	}
	if got := ReadonlyOverlapErrorKey(true); got != "assistant-tasks.readonly_overlap_closed" {
		t.Fatalf("ReadonlyOverlapErrorKey(true) = %q", got)
	}
}

func TestReadonlyClosedApproved(t *testing.T) {
	reasons := map[string]string{"todo_ro": "Owner approved writable follow-up"}
	if !ReadonlyClosedApproved("todo_ro", true, true, true, reasons) {
		t.Fatal("closed read-only todo with plan + owner approval + distinct_from must pass")
	}
	for _, tc := range []struct {
		name          string
		todoDone      bool
		fromPlan      bool
		ownerApproved bool
		reasons       map[string]string
	}{
		{name: "open todo stays gated", todoDone: false, fromPlan: true, ownerApproved: true, reasons: reasons},
		{name: "direct agent_start stays gated", todoDone: true, fromPlan: false, ownerApproved: true, reasons: reasons},
		{name: "missing owner approval stays gated", todoDone: true, fromPlan: true, ownerApproved: false, reasons: reasons},
		{name: "missing distinct_from stays gated", todoDone: true, fromPlan: true, ownerApproved: true, reasons: nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if ReadonlyClosedApproved("todo_ro", tc.todoDone, tc.fromPlan, tc.ownerApproved, tc.reasons) {
				t.Fatal("ReadonlyClosedApproved unexpectedly passed")
			}
		})
	}
}

func TestExistingTodoErrorForStateClosedOmitsTaskScopeAdvice(t *testing.T) {
	openErr := ExistingTodoErrorForState("todo_1", "Audit", "matches this request", "its Agent", true, false, []string{"todo_1"})
	if !strings.Contains(openErr.Error(), "use task_scope with the full expanded done_when") {
		t.Fatalf("open error missing task_scope advice: %v", openErr)
	}
	closedErr := ExistingTodoErrorForState("todo_1", "Audit", "matches this request", "its Agent", true, true, []string{"todo_1"})
	if strings.Contains(closedErr.Error(), "use task_scope") {
		t.Fatalf("closed error must not recommend task_scope: %v", closedErr)
	}
	if !strings.Contains(closedErr.Error(), "brief is closed") || !strings.Contains(closedErr.Error(), "distinct_from") {
		t.Fatalf("closed error missing closed-brief guidance: %v", closedErr)
	}
}

func TestClosedReadonlyErrorKeysAndContractGuidance(t *testing.T) {
	if got := ReadonlyScopeOwnerErrorKey(false); got != "assistant-tasks.readonly_scope_owner" {
		t.Fatalf("ReadonlyScopeOwnerErrorKey(false) = %q", got)
	}
	if got := ReadonlyScopeOwnerErrorKey(true); got != "assistant-tasks.readonly_overlap_closed" {
		t.Fatalf("ReadonlyScopeOwnerErrorKey(true) = %q", got)
	}
	if got := ReadonlyScopeWaitHintKey(false); got != "assistant-tasks.readonly_scope_wait_hint" {
		t.Fatalf("ReadonlyScopeWaitHintKey(false) = %q", got)
	}
	if got := ReadonlyScopeWaitHintKey(true); got != "assistant-tasks.readonly_scope_wait_hint_closed" {
		t.Fatalf("ReadonlyScopeWaitHintKey(true) = %q", got)
	}
	openErr := ContinuationContractError(1, "todo_open", true, false)
	if !strings.Contains(openErr.Error(), "Use task_scope") {
		t.Fatalf("open contract error = %v", openErr)
	}
	closedErr := ContinuationContractError(1, "todo_closed", true, true)
	if strings.Contains(closedErr.Error(), "Use task_scope") || !strings.Contains(closedErr.Error(), "distinct_from") || !strings.Contains(closedErr.Error(), "already closed") {
		t.Fatalf("closed contract error = %v", closedErr)
	}
}
