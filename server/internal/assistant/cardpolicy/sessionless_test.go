package cardpolicy

import (
	"strings"
	"testing"

	"github.com/nwverse/persona/server/internal/proto"
)

func TestIsSessionlessOwnerDecision(t *testing.T) {
	cases := []struct {
		name string
		ix   proto.Interaction
		want bool
	}{
		{"empty permission", proto.Interaction{Kind: proto.IxPermission}, true},
		{"empty plan", proto.Interaction{Kind: proto.IxPlan}, true},
		{"session permission", proto.Interaction{Kind: proto.IxPermission, SessionID: "s1"}, false},
		{"empty question", proto.Interaction{Kind: proto.IxQuestion}, false},
		{"empty screen", proto.Interaction{Kind: proto.IxScreen}, false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := IsSessionlessOwnerDecision(tc.ix); got != tc.want {
				t.Fatalf("IsSessionlessOwnerDecision = %v, want %v", got, tc.want)
			}
		})
	}
}

func TestSessionlessOwnerAnswerError(t *testing.T) {
	permission := SessionlessOwnerAnswerError(proto.Interaction{ID: "ix_1", Kind: proto.IxPermission})
	msg := permission.Error()
	if !strings.Contains(msg, "ix_1") || !strings.Contains(msg, "only the owner") || !strings.Contains(msg, "Needs you") {
		t.Fatalf("permission error not actionable: %q", msg)
	}
	if strings.Contains(msg, "plan") {
		t.Fatalf("permission card should say approval, got %q", msg)
	}
	plan := SessionlessOwnerAnswerError(proto.Interaction{ID: "ix_2", Kind: proto.IxPlan})
	if !strings.Contains(plan.Error(), "owner plan") {
		t.Fatalf("plan error should say plan: %q", plan.Error())
	}
}

func TestOwnershipMismatchError(t *testing.T) {
	sessionless := proto.Interaction{ID: "ix_1", Kind: proto.IxPermission}
	msg := OwnershipMismatchError(sessionless).Error()
	if !strings.Contains(msg, "only the owner") || strings.Contains(msg, "belongs to another agent") {
		t.Fatalf("sessionless mismatch should be owner-only: %q", msg)
	}
	owned := proto.Interaction{ID: "ix_2", Kind: proto.IxPermission, MachineID: "hub", SessionID: "agent-1"}
	msg = OwnershipMismatchError(owned).Error()
	if !strings.Contains(msg, "belongs to another agent") || !strings.Contains(msg, "machine=hub") ||
		!strings.Contains(msg, "session_id=agent-1") {
		t.Fatalf("ordinary mismatch must keep wording: %q", msg)
	}
}
