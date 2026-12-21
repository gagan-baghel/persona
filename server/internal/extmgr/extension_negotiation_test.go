package extmgr

import (
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/extension/negotiation"
)

func actionDeadlineCapabilities(contribution string, version int, deadline time.Duration) negotiation.Set {
	return negotiation.Set{{Name: negotiation.UIActionDeadline, Methods: []negotiation.Method{{
		Contribution: contribution,
		Name:         negotiation.UIActionMethod,
		Version:      version,
		DeadlineMS:   deadline.Milliseconds(),
	}}}}
}

func TestActionDeadlineClampedWithoutExtensionID(t *testing.T) {
	const arbitraryExtensionID = "example-without-a-host-special-case"
	capabilities := actionDeadlineCapabilities("connection", 99, time.Hour)
	if got := uiActionCallBudget(arbitraryExtensionID, "connection", "refresh", capabilities); got != interactiveUIActionCallBudget {
		t.Fatalf("declared one-hour deadline = %s, want host maximum %s", got, interactiveUIActionCallBudget)
	}
	// The generic helper has no extension ID or action ID to special-case. Its version is also clamped to the host's.
	if got := negotiatedUIActionCallBudget("connection", capabilities); got != 35*time.Second {
		t.Fatalf("generic negotiated deadline = %s, want 35s", got)
	}
	if got := negotiatedUIActionCallBudget("connection", actionDeadlineCapabilities("connection", 1, 25*time.Second)); got != 25*time.Second {
		t.Fatalf("smaller extension deadline = %s, want 25s", got)
	}
	if got := negotiatedUIActionCallBudget("other", capabilities); got != uiTimeout {
		t.Fatalf("another contribution without a declaration = %s, want %s", got, uiTimeout)
	}
}

func TestLegacyExtensionIDCompatibilityRemains(t *testing.T) {
	if got := uiActionCallBudget(onepasswordExtensionID, onepasswordConnectionUI, onepasswordCheckAgain, nil); got != 35*time.Second {
		t.Fatalf("legacy Check again = %s, want its original 35s", got)
	}
	if got := uiActionCallBudget("example-other", onepasswordConnectionUI, onepasswordCheckAgain, nil); got != uiTimeout {
		t.Fatalf("another legacy extension = %s, want %s", got, uiTimeout)
	}
	// An explicit declaration, even an empty or unknown one, is not an old peer. Never revive the ID fallback for it.
	for _, capabilities := range []negotiation.Set{
		{},
		{{Name: "future.host.feature", Methods: []negotiation.Method{{
			Contribution: onepasswordConnectionUI, Name: negotiation.UIActionMethod, Version: 999, DeadlineMS: 999_000,
		}}}},
	} {
		if got := uiActionCallBudget(onepasswordExtensionID, onepasswordConnectionUI, onepasswordCheckAgain, capabilities); got != uiTimeout {
			t.Fatalf("explicit declaration %#v revived legacy ID fallback: %s", capabilities, got)
		}
	}
}
