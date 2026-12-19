package models

import (
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/proto"
	"github.com/nwverse/persona/server/internal/rpc"
)

// Only an explicit sign-in check's "signed out" keeps a native channel out of the pickers and of dispatch, and only for
// healthSignedOutTrust (#24277): the check's not_logged_in flag or a start the node refused by code counts; an error's
// words do not, and do not wipe a check's either; a pass clears it.
func TestSignedOutNeedsASignInCheck(t *testing.T) {
	h := newHealthCleanupHost(t)
	h.standalone = true
	c := New(h)
	ctx := t.Context()
	words := HealthResult{Agent: "claude", Err: "Not logged in · Please run /login", Source: HealthSourceStart}

	r := c.RecordHealth(ctx, "box", "claude", words)
	if r.State != HealthNotLoggedIn || r.ChannelKind != proto.ChannelNative || r.SignedOut(time.Now()) || r.UnusableForDispatch() {
		t.Fatalf("words alone: %+v", r)
	}
	r = c.RecordHealth(ctx, "box", "claude", HealthResult{Agent: "claude", NotLoggedIn: true, Err: "not logged in", Source: HealthSourceCheck})
	checked := r.SignedOutAt
	if checked.IsZero() || !r.SignedOut(time.Now()) || !r.UnusableForDispatch() || r.Failing() {
		t.Fatalf("sign-in check: %+v", r)
	}
	if r = c.RecordHealth(ctx, "box", "claude", words); !r.SignedOutAt.Equal(checked) || !r.UnusableForDispatch() {
		t.Fatalf("words after the check: %+v", r)
	}
	if r.SignedOut(checked.Add(HealthSignedOutTrust)) {
		t.Fatal("a sign-in check counts past healthSignedOutTrust")
	}
	refused := time.Now()
	if c.SignedInSince(ctx, "box", "claude", refused) {
		t.Fatal("signed in while signed out")
	}
	if r = c.RecordHealth(ctx, "box", "claude", HealthResult{Ok: true, Agent: "claude", Source: HealthSourceCheck}); !r.SignedOutAt.IsZero() || r.UnusableForDispatch() {
		t.Fatalf("after signing in: %+v", r)
	}
	if !c.SignedInSince(ctx, "box", "claude", refused) || c.SignedInSince(ctx, "box", "claude", time.Now().Add(time.Minute)) {
		t.Fatal("SignedInSince does not follow the pass's time")
	}
	if r = c.RecordHealth(ctx, "box", "claude", words); r.UnusableForDispatch() {
		t.Fatalf("a new signed-out run kept the earlier check: %+v", r)
	}

	for _, code := range []string{proto.CodeClaudeNotLoggedIn, proto.CodeCodexNotLoggedIn, proto.CodeAgyNotLoggedIn} {
		launcher := strings.TrimSuffix(code, "_not_logged_in")
		c.RecordStartFailure(ctx, "box", launcher, &rpc.Error{Code: code, Message: "isn't signed in on that computer"})
		if r, _ := c.LauncherHealth(ctx, "box", launcher); !r.SignedOut(time.Now()) {
			t.Fatalf("%s refusal: %+v", code, r)
		}
	}
}

func TestSignedOutBoundaryForCandidatePreview(t *testing.T) {
	// No record: the launcher may just have been discovered and not checked yet, so it is not blocked.
	var missing LauncherHealth
	if missing.Unusable() {
		t.Fatal("a missing health record blocks a candidate")
	}
	// Words alone say not_logged_in but are not an explicit sign-in check (#24277).
	words := LauncherHealth{State: HealthNotLoggedIn, Kind: ErrKindNotLoggedIn}
	if words.Unusable() {
		t.Fatal("sign-out read from error words alone blocks a candidate")
	}
	checked := words
	checked.SignedOutAt = time.Now()
	if !checked.Unusable() {
		t.Fatal("a recent explicit sign-in check does not block a candidate")
	}
	checked.SignedOutAt = time.Now().Add(-HealthSignedOutTrust - time.Minute)
	if checked.Unusable() {
		t.Fatal("an expired sign-in check still blocks a candidate")
	}
}

// The check's time is kept with the records across a restart, never sent with them (GET /launchers/health), and goes
// when the record leaves not_logged_in.
func TestSignedOutSurvivesARestartOffTheWire(t *testing.T) {
	h := newHealthCleanupHost(t)
	h.standalone = true
	ctx := t.Context()
	New(h).RecordHealth(ctx, "box", "claude", HealthResult{Agent: "claude", NotLoggedIn: true, Err: "not logged in", Source: HealthSourceCheck})

	c := New(h)
	r, ok := c.LauncherHealth(ctx, "box", "claude")
	if !ok || !r.SignedOut(time.Now()) {
		t.Fatalf("after a restart: %+v (ok=%v)", r, ok)
	}
	c.discoveredAllowAll = true
	c.LauncherHealthRoutes()
	for _, rec := range getHealthRecordsHTTP(t, h.mux, "/api/v1/launchers/health") {
		if !rec.SignedOutAt.IsZero() {
			t.Fatalf("on the wire: %+v", rec)
		}
	}
	if raw, _ := json.Marshal(r); strings.Contains(string(raw), "signed_out") {
		t.Fatalf("record JSON: %s", raw)
	}
	var stored HealthStore
	if _, err := h.MemStore().Setting(ctx, LaunchersHealthKey, &stored); err != nil || len(stored.SignedOut) != 1 {
		t.Fatalf("stored: %+v %v", stored.SignedOut, err)
	}
	c.RecordHealth(ctx, "box", "claude", HealthResult{Ok: true, Agent: "claude", Source: HealthSourceCheck})
	var after HealthStore
	if _, err := h.MemStore().Setting(ctx, LaunchersHealthKey, &after); err != nil || len(after.SignedOut) != 0 {
		t.Fatalf("stored after signing in: %+v %v", after.SignedOut, err)
	}
}

// A signed-out default gives way to the first usable launcher of its kind the list offers, never another kind, a
// failing one, or a remote agent; one not signed out, or with nothing of its kind left, keeps the default.
func TestSignedInStandIn(t *testing.T) {
	h := newHealthCleanupHost(t)
	h.standalone = true
	c := New(h)
	ctx := t.Context()
	list := []proto.Launcher{
		{Name: "claude", Source: "builtin"}, {Name: "codex", Source: "zshrc", Agent: "codex"},
		{Name: "broken", Source: "zshrc"}, {Name: "aster", Source: "path"}, {Name: "ca", Source: "zshrc"},
	}
	if to := c.SignedInStandIn(ctx, "box", "claude", list); to != "" {
		t.Fatalf("never checked: %q", to)
	}
	c.RecordHealth(ctx, "box", "claude", HealthResult{Agent: "claude", NotLoggedIn: true, Err: "not logged in", Source: HealthSourceCheck})
	c.RecordHealth(ctx, "box", "broken", HealthResult{Agent: "claude", Err: "API Error: 400 Bare Claude model name cannot be routed", Source: HealthSourceCheck})
	if to := c.SignedInStandIn(ctx, "box", "claude", list); to != "aster" {
		t.Fatalf("stand-in %q, want aster", to)
	}
	if to := c.SignedInStandIn(ctx, "box", "claude", list[:3]); to != "" {
		t.Fatalf("nothing of its kind left, got %q", to)
	}
	def := map[string]any{"provider": "claude", "model": "", "effort": ""}
	shown := []LauncherWithHealth{{ConfiguredLauncher: assistantwire.ConfiguredLauncher{Launcher: proto.Launcher{Name: "ca", Source: "zshrc"}}}}
	if got := c.SignedInDefaultHere(ctx, assistantwire.Device{ID: "box"}, def, shown); got["provider"] != "ca" {
		t.Fatalf("New Agent's default: %v", got)
	}
	if got := c.SignedInDefaultHere(ctx, assistantwire.Device{ID: "other"}, def, shown); got["provider"] != "claude" {
		t.Fatalf("another computer's default: %v", got)
	}
}
