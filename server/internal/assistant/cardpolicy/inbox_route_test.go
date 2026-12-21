package cardpolicy

import (
	"errors"
	"testing"
)

func TestOffloadInboxToBackgroundMatrix(t *testing.T) {
	standalone := InboxRouteFacts{originInbox: true, originKnown: true, ownership: OwnershipStandalone}
	cases := []struct {
		name string
		f    InboxRouteFacts
		want bool
	}{
		{"inbox standalone permission unattended", func() InboxRouteFacts {
			f := standalone
			f.permission, f.turnKnown, f.unattended = true, true, true
			return f
		}(), true},
		{"inbox standalone question uses origin only", func() InboxRouteFacts {
			f := standalone
			f.permission = false
			return f
		}(), true},
		{"inbox permission owner turn stays main", func() InboxRouteFacts {
			f := standalone
			f.permission, f.turnKnown, f.unattended = true, true, false
			return f
		}(), false},
		{"inbox permission unknown turn stays main", func() InboxRouteFacts {
			f := standalone
			f.permission, f.turnKnown, f.unattended = true, false, false
			return f
		}(), false},
		{"inbox permission turn read error stays main", func() InboxRouteFacts {
			f := standalone
			f.permission, f.turnKnown = true, false
			return f
		}(), false},
		{"supervised todo never offloaded", func() InboxRouteFacts {
			f := standalone
			f.ownership = OwnershipSupervised
			f.permission, f.turnKnown, f.unattended = true, true, true
			return f
		}(), false},
		{"unknown todo load stays conservative", func() InboxRouteFacts {
			f := standalone
			f.ownership = OwnershipUnknown
			f.permission, f.turnKnown, f.unattended = true, true, true
			return f
		}(), false},
		{"non inbox origin stays main", func() InboxRouteFacts {
			f := standalone
			f.originInbox = false
			f.permission, f.turnKnown, f.unattended = true, true, true
			return f
		}(), false},
		{"unknown origin book stays main", func() InboxRouteFacts {
			f := standalone
			f.originKnown = false
			f.permission, f.turnKnown, f.unattended = true, true, true
			return f
		}(), false},
		{"zero facts stay main", InboxRouteFacts{}, false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := OffloadInboxToBackground(tc.f); got != tc.want {
				t.Fatalf("OffloadInboxToBackground = %v, want %v", got, tc.want)
			}
		})
	}
}

func TestStandaloneHoldEnabled(t *testing.T) {
	if !StandaloneHoldEnabled(false) {
		t.Fatal("interactive standalone permission should keep the short app hold")
	}
	if StandaloneHoldEnabled(true) {
		t.Fatal("unattended Inbox permission must not hand back to the owner on hold")
	}
}

func TestUnattendedOriginKindMatrix(t *testing.T) {
	for _, origin := range []string{"task", "inbox", "spawned", "extension"} {
		if !UnattendedOriginKind(origin) {
			t.Errorf("origin %q must be unattended", origin)
		}
	}
	for _, origin := range []string{"", "user", "channel", "lark_agent", "aside", "persisted-origin", "schedule-book", "unknown"} {
		if UnattendedOriginKind(origin) {
			t.Errorf("origin %q must stay interactive/owner", origin)
		}
	}
}

func TestScheduleTaskMatchesSessionMatrix(t *testing.T) {
	cases := []struct {
		name                   string
		runSession, runMachine string
		session, taskMachine   string
		sid, machine           string
		want                   bool
	}{
		{"run binding matches", "s1", "m1", "", "", "s1", "m1", true},
		{"legacy session binding matches", "", "", "s2", "m2", "s2", "m2", true},
		{"run session wrong machine", "s1", "m9", "", "", "s1", "m1", false},
		{"legacy machine falls back to home", "", "", "s2", "mhome", "s2", "mhome", true},
		{"different session", "s9", "m1", "s8", "m1", "s1", "m1", false},
		{"empty everything", "", "", "", "", "", "", false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := ScheduleTaskMatchesSession(tc.runSession, tc.runMachine, tc.session, tc.taskMachine, tc.sid, tc.machine); got != tc.want {
				t.Fatalf("ScheduleTaskMatchesSession = %v, want %v", got, tc.want)
			}
		})
	}
}

func TestOwnershipFromStateMatrix(t *testing.T) {
	cases := []struct {
		name                    string
		loaded, found, hasSuper bool
		state                   string
		want                    InboxOwnership
	}{
		{"store read failure unknown", false, false, false, "", OwnershipUnknown},
		{"successful read no todo standalone", true, false, false, "", OwnershipStandalone},
		{"todo without supervision standalone", true, true, false, "", OwnershipStandalone},
		{"accepted review standalone", true, true, true, ReviewStateAccepted, OwnershipStandalone},
		{"cancelled review standalone", true, true, true, ReviewStateCancelled, OwnershipStandalone},
		{"open review supervised", true, true, true, "in_progress", OwnershipSupervised},
		{"empty effective state supervised", true, true, true, "", OwnershipSupervised},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := OwnershipFromState(tc.loaded, tc.found, tc.hasSuper, tc.state); got != tc.want {
				t.Fatalf("OwnershipFromState = %v, want %v", got, tc.want)
			}
		})
	}
}

func TestManagerOwnedQuestionMatrix(t *testing.T) {
	for _, tool := range []string{"persona_triage", "persona_session_review", "persona_tool_loop"} {
		if !ManagerOwnedQuestion("question", tool) {
			t.Errorf("tool %q must be manager-owned", tool)
		}
	}
	for _, kind := range []string{"permission", "plan", "screen", ""} {
		if ManagerOwnedQuestion(kind, "persona_triage") {
			t.Errorf("kind %q must not be a manager question", kind)
		}
	}
	if ManagerOwnedQuestion("question", "ask_user") {
		t.Fatal("a plain ask_user question is not manager-owned")
	}
}

func TestBackgroundStartSucceededMatrix(t *testing.T) {
	if BackgroundStartSucceeded(nil, "bg1", "conv1") != true {
		t.Fatal("healthy start should succeed")
	}
	if BackgroundStartSucceeded(nil, "", "conv1") {
		t.Fatal("empty id must fail")
	}
	if BackgroundStartSucceeded(nil, "conv1", "conv1") {
		t.Fatal("reviewer equal to source must fail")
	}
	if BackgroundStartSucceeded(errors.New("boom"), "bg1", "conv1") {
		t.Fatal("start error must fail")
	}
}
