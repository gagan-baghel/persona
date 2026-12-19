package leaderdown

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/i18n"
	"github.com/nwverse/persona/server/internal/proto"
)

type fakeHost struct {
	info   Info
	events []Event
}

func (h *fakeHost) LDInfo(context.Context, string, string) Info { return h.info }
func (h *fakeHost) LDEmit(_ context.Context, ev Event)          { h.events = append(h.events, ev) }

func leaderInfo() Info {
	return NewInfo(true, "main-chat", i18n.En, "Synthetic direction", "", false)
}

func quotaRow(at time.Time) proto.Session {
	return proto.Session{SessionID: "lead-chat", MachineID: "server", Assistant: true, Launcher: "sub",
		UpdatedAt: at, TurnErrorKind: proto.TurnErrorUsageLimit}
}

// 1. A switch that succeeds emits only the switched notice; the component never emits a down event for it.
func TestSwitchedNotice(t *testing.T) {
	h := &fakeHost{info: leaderInfo()}
	n := New(h)
	reset := time.Now().Add(2 * time.Hour)
	n.Switched(context.Background(), "server", "lead-chat", quotaRow(time.Now()), "sub", "backup", reset, "batch1")
	if len(h.events) != 1 {
		t.Fatalf("want one switched event, got %+v", h.events)
	}
	ev := h.events[0]
	if ev.Report() != ReportSwitched || ev.To() != "main-chat" || ev.Key() != SwitchedKey("batch1") {
		t.Fatalf("unexpected switched event: %+v", ev)
	}
	if strings.Contains(ev.Detail(), "is down") {
		t.Fatalf("switched detail must not be a down line: %q", ev.Detail())
	}
	if len(Key("lead-chat", reset)) == 0 || ev.Key() == Key("lead-chat", reset) {
		t.Fatal("switched key must differ from a down stretch key")
	}
}

// 2. A failed switch with no target emits exactly one down event naming the reason, localized and free of raw codes.
func TestStartedEmitsOneDown(t *testing.T) {
	h := &fakeHost{info: leaderInfo()}
	n := New(h)
	reset := time.Now().Add(2 * time.Hour)
	n.StartedSkips(context.Background(), "server", "lead-chat", quotaRow(time.Now()), reset,
		ReasonNoTarget, []Skip{{launcher: "backup", code: SkipUsageLimit}, {launcher: "gateway2", code: SkipGateway}})
	if len(h.events) != 1 {
		t.Fatalf("want one event, got %d", len(h.events))
	}
	ev := h.events[0]
	if ev.Report() != ReportDown || ev.To() != "main-chat" || ev.RaisedBy() != "lead-chat" || ev.Machine() != "server" {
		t.Fatalf("bad routing fields: %+v", ev)
	}
	if !strings.HasPrefix(ev.Key(), Kind+"@lead-chat@") {
		t.Fatalf("bad stretch key: %q", ev.Key())
	}
	for _, raw := range []string{"usage_limit", "capacity_cooldown", "no eligible launcher", "lead-chat"} {
		if strings.Contains(ev.Detail(), raw) {
			t.Fatalf("detail leaks raw/internal token %q: %q", raw, ev.Detail())
		}
	}
	if !strings.Contains(ev.Detail(), "usage limit") || !strings.Contains(ev.Detail(), "failing") {
		t.Fatalf("detail must carry localized skip reasons: %q", ev.Detail())
	}
}

// 2b. A free-form resolver detail is classified and never echoed verbatim.
func TestStartedRawDetailIsSanitized(t *testing.T) {
	h := &fakeHost{info: leaderInfo()}
	n := New(h)
	n.Started(context.Background(), "server", "lead-chat", quotaRow(time.Now()), time.Now().Add(2*time.Hour), time.Time{},
		ReasonBlocked, "no eligible launcher (backup: usage_limit)")
	if len(h.events) != 1 {
		t.Fatalf("want one event, got %d", len(h.events))
	}
	d := h.events[0].Detail()
	if strings.Contains(d, "usage_limit") || strings.Contains(d, "no eligible launcher") {
		t.Fatalf("raw internal reason leaked: %q", d)
	}
	if !strings.Contains(d, "usage limit") {
		t.Fatalf("expected localized usage-limit clause: %q", d)
	}
}

// 3. The same failed stretch computes the same key on every settle, so the root dedup tells it once.
func TestSameStretchSameKey(t *testing.T) {
	at := time.Date(2026, 12, 16, 12, 0, 0, 0, time.UTC)
	reset := at.Add(2 * time.Hour)
	row := quotaRow(at)
	k1 := Key("lead-chat", Stamp(reset, time.Time{}, row.UpdatedAt))
	k2 := Key("lead-chat", Stamp(reset, time.Time{}, row.UpdatedAt))
	if k1 != k2 {
		t.Fatalf("stretch key unstable: %q vs %q", k1, k2)
	}
	if ID("server", "lead-chat") != Kind+"@server/lead-chat" {
		t.Fatalf("bad slot id: %q", ID("server", "lead-chat"))
	}
}

// 4. A later failure with a fresh reset is a new key and can be told again.
func TestNewStretchNewKey(t *testing.T) {
	at := time.Now()
	first := Key("lead-chat", Stamp(at.Add(2*time.Hour), time.Time{}, at))
	second := Key("lead-chat", Stamp(at.Add(26*time.Hour), time.Time{}, at))
	if first == second {
		t.Fatal("a new reset must produce a new dedup key")
	}
}

// 5. A non-leader conversation is never reported, even with a qualifying row.
func TestNonLeaderSilent(t *testing.T) {
	h := &fakeHost{info: NewInfo(false, "main-chat", i18n.En, "", "", false)}
	n := New(h)
	n.Started(context.Background(), "server", "main-chat", quotaRow(time.Now()),
		time.Now().Add(2*time.Hour), time.Time{}, ReasonOff, "")
	if len(h.events) != 0 {
		t.Fatalf("non-leader must not emit: %+v", h.events)
	}
	// No main conversation configured: silent too.
	h.info = NewInfo(true, "", i18n.En, "", "", false)
	n.Started(context.Background(), "server", "lead-chat", quotaRow(time.Now()),
		time.Now().Add(2*time.Hour), time.Time{}, ReasonOff, "")
	if len(h.events) != 0 {
		t.Fatalf("missing main must not emit: %+v", h.events)
	}
}

// Short resets are waited out as before and say nothing.
func TestShortResetSilent(t *testing.T) {
	h := &fakeHost{info: leaderInfo()}
	n := New(h)
	n.Started(context.Background(), "server", "lead-chat", quotaRow(time.Now()),
		time.Now().Add(5*time.Minute), time.Time{}, ReasonShortReset, "")
	if len(h.events) != 0 {
		t.Fatalf("short reset must be silent: %+v", h.events)
	}
}

// Private-space leaders render kind-only and never expose the name/detail.
func TestPrivateEntryKindOnly(t *testing.T) {
	ev := NewEvent(ReportDown, "main-chat", "space-lead", "secret-space", "server", "space-lead", "x", "k", "Direction Secret lead is down: launcher x", time.Now())
	info := NewInfo(true, "main-chat", i18n.En, "Synthetic direction", "secret-space", true)
	e := Entry(ev, info, "Private space")
	if e.Detail != Kind || e.Title != "Private space" {
		t.Fatalf("private entry must be kind-only: %+v", e)
	}
	if strings.Contains(e.Title, "Secret") || strings.Contains(e.Detail, "Secret") {
		t.Fatal("private entry leaked the direction name")
	}
}

// Gateway (non-limit) causes use the gateway wording.
func TestGatewayCauseWording(t *testing.T) {
	h := &fakeHost{info: leaderInfo()}
	n := New(h)
	at := time.Now().Add(-time.Minute)
	row := proto.Session{SessionID: "lead-chat", MachineID: "server", Assistant: true, Launcher: "sub", UpdatedAt: at}
	n.Started(context.Background(), "server", "lead-chat", row, time.Time{}, at, ReasonBlocked, "guard")
	if len(h.events) != 1 || !strings.Contains(h.events[0].Detail(), "gateway") {
		t.Fatalf("expected gateway cause wording, got %+v", h.events)
	}
}
