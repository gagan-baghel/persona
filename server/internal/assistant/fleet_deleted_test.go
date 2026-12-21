//go:build !assistant_shard || assistant_fleet

package assistant

import (
	"bytes"
	"context"
	"encoding/json"
	"slices"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/domainkit/clock/clocktest"
	"github.com/nwverse/persona/server/internal/proto"
	"github.com/nwverse/persona/server/internal/rpc"
)

// #21216: hub sessions.deleted notes synced over Hello.DeletedSessions / fleet.deleted_sessions hide
// deleted offline Agent sessions from manager-side session reads, undelete when the session has new
// activity or the note is cleared, and leave behavior unchanged when an older hub sends nothing.
func TestHubDeletedSessionsHiddenAndUndeleted(t *testing.T) {
	ctx := context.Background()
	var wire bytes.Buffer
	h := newLineHub(&wire, true)
	d := newFleetDevs()
	d.add("mac", "Mac")
	s := New(Options{Hub: &hubOver{Hub: h.Hub, tell: h.tell}, Logf: func(string, ...any) {}, Devices: d})

	base := time.Date(2026, 12, 3, 8, 0, 0, 0, time.UTC)
	delAt := base.Add(10 * time.Minute)

	rows := func(oldStatus string, oldUpdated time.Time) []proto.Session {
		return []proto.Session{
			{SessionID: "s-del", Agent: "claude", PaneID: "p1", Status: oldStatus, SpaceID: "deleted-space", Title: "Deleted agent", UpdatedAt: oldUpdated},
			{SessionID: "s-keep", Agent: "claude", PaneID: "p2", Status: proto.StatusIdle, SpaceID: "keep-space", Title: "Kept agent", UpdatedAt: base},
			{SessionID: "s-asst", Agent: "claude", PaneID: "p3", Status: proto.StatusIdle, Assistant: true, LogicalPlaceholder: true, Title: "Persona", UpdatedAt: base},
		}
	}
	d.setSessions("mac", rows(proto.StatusIdle, base))

	hasID := func(list []proto.Session, id string) bool {
		return slices.ContainsFunc(list, func(r proto.Session) bool { return r.SessionID == id })
	}
	deviceSessions := func() []proto.Session {
		t.Helper()
		raw, handled, err := s.localFleetDeviceCall(ctx, DeviceCall{Device: "mac", Method: DeviceSessionsList})
		if !handled || err != nil {
			t.Fatalf("DeviceSessionsList: handled=%v err=%v", handled, err)
		}
		var res struct {
			Sessions []proto.Session `json:"sessions"`
		}
		if err := json.Unmarshal(raw, &res); err != nil {
			t.Fatal(err)
		}
		return res.Sessions
	}
	deviceSessionGet := func(sid string) (proto.Session, bool) {
		t.Helper()
		params, _ := json.Marshal(map[string]string{"session_id": sid})
		raw, handled, err := s.localFleetDeviceCall(ctx, DeviceCall{Device: "mac", Method: DeviceSessionGet, Params: params})
		if !handled || err != nil {
			t.Fatalf("DeviceSessionGet: handled=%v err=%v", handled, err)
		}
		var res struct {
			Session proto.Session `json:"session"`
			OK      bool          `json:"ok"`
		}
		if err := json.Unmarshal(raw, &res); err != nil {
			t.Fatal(err)
		}
		return res.Session, res.OK
	}
	lastFleetSessions := func() assistantwire.FleetSessions {
		t.Helper()
		h.mu.Lock()
		defer h.mu.Unlock()
		for i := len(h.values) - 1; i >= 0; i-- {
			if h.events[i] != assistantwire.EventFleetSessions {
				continue
			}
			var p assistantwire.FleetSessions
			if err := json.Unmarshal(h.values[i].(rpc.Marshaled), &p); err != nil {
				t.Fatal(err)
			}
			return p
		}
		t.Fatal("no fleet.sessions emitted")
		return assistantwire.FleetSessions{}
	}

	// Older hub (no deletion notes sent, or nil Deleted payload): every session is visible as before.
	rawNil, _ := json.Marshal(assistantwire.FleetDeletedSessions{Deleted: nil})
	if !s.FleetEvent(ctx, assistantwire.EventDeletedSessions, rawNil) {
		t.Fatal("EventDeletedSessions should be handled")
	}
	if list, err := s.sessions(ctx, "mac"); err != nil || !hasID(list, "s-del") || !hasID(list, "s-keep") {
		t.Fatalf("older hub sessions: %+v err=%v", list, err)
	}
	if _, ok := s.decoratedSession("mac", "s-del"); !ok {
		t.Fatal("older hub decoratedSession should find s-del")
	}
	if _, ok := deviceSessionGet("s-del"); !ok {
		t.Fatal("older hub DeviceSessionGet should find s-del")
	}

	// Hub sends fleet.deleted_sessions marking mac/s-del (and mac/s-asst, which must stay visible since Assistant=true).
	sendDeleted := func(entries ...assistantwire.DeletedSession) {
		t.Helper()
		if entries == nil {
			entries = []assistantwire.DeletedSession{}
		}
		raw, err := json.Marshal(assistantwire.FleetDeletedSessions{
			Deleted: &assistantwire.DeletedSessions{Sessions: entries},
		})
		if err != nil {
			t.Fatal(err)
		}
		s.FleetEvent(ctx, assistantwire.EventDeletedSessions, raw)
	}
	sendDeleted(
		assistantwire.DeletedSession{MachineID: "mac", SessionID: "s-del", DeletedAt: delAt},
		assistantwire.DeletedSession{MachineID: "mac", SessionID: "s-asst", DeletedAt: delAt},
	)

	// Manager-side session reads hide s-del while keeping s-keep and assistant row s-asst.
	if list, err := s.sessions(ctx, "mac"); err != nil || hasID(list, "s-del") || !hasID(list, "s-keep") || !hasID(list, "s-asst") {
		t.Fatalf("sessions after delete: %+v err=%v", list, err)
	}
	if list := deviceSessions(); hasID(list, "s-del") || !hasID(list, "s-keep") {
		t.Fatalf("DeviceSessionsList after delete: %+v", list)
	}
	if list := s.decorated("mac"); hasID(list, "s-del") || !hasID(list, "s-keep") {
		t.Fatalf("decorated after delete: %+v", list)
	}
	if list := s.decoratedInto("mac", nil); hasID(list, "s-del") || !hasID(list, "s-keep") {
		t.Fatalf("decoratedInto after delete: %+v", list)
	}
	if _, ok := s.decoratedSession("mac", "s-del"); ok {
		t.Fatal("decoratedSession should hide deleted s-del")
	}
	if _, ok := deviceSessionGet("s-del"); ok {
		t.Fatal("DeviceSessionGet should hide deleted s-del")
	}
	if _, ok := s.decoratedSession("mac", "s-asst"); !ok {
		t.Fatal("assistant conversation must never be hidden by sessions.deleted")
	}
	// Space order excludes deleted-space, while fleet.sessions still reports the raw row to the hub.
	told := lastFleetSessions()
	if !hasID(told.Sessions, "s-del") {
		t.Fatalf("fleet.sessions must still carry s-del for the hub: %+v", told.Sessions)
	}
	for _, sp := range told.Spaces {
		if sp.Group == "deleted-space" {
			t.Fatalf("space order should exclude deleted-space: %+v", told.Spaces)
		}
	}
	// Highlights excludes deleted s-del.
	hl := s.agentsHighlightsAt(ctx, delAt, clocktest.Fixed(delAt).Now())
	for _, g := range hl.Groups {
		for _, item := range g.Items {
			if item.SessionID == "s-del" {
				t.Fatalf("agentsHighlightsAt leaked deleted session: %+v", g.Items)
			}
		}
	}

	// Undelete 1: new activity (UpdatedAt after DeletedAt) shows s-del again everywhere.
	d.setSessions("mac", rows(proto.StatusIdle, delAt.Add(time.Second)))
	if list, err := s.sessions(ctx, "mac"); err != nil || !hasID(list, "s-del") {
		t.Fatalf("sessions after newer UpdatedAt: %+v err=%v", list, err)
	}
	if _, ok := s.decoratedSession("mac", "s-del"); !ok {
		t.Fatal("decoratedSession should show s-del after newer UpdatedAt")
	}
	if _, ok := deviceSessionGet("s-del"); !ok {
		t.Fatal("DeviceSessionGet should show s-del after newer UpdatedAt")
	}

	// Back to old timestamp, but running (StatusWorking) -> still visible.
	d.setSessions("mac", rows(proto.StatusWorking, base))
	if list, err := s.sessions(ctx, "mac"); err != nil || !hasID(list, "s-del") {
		t.Fatalf("sessions while working: %+v err=%v", list, err)
	}

	// Back to idle + old timestamp -> hidden again; then clearing hub deletion note shows it again.
	d.setSessions("mac", rows(proto.StatusIdle, base))
	if list, err := s.sessions(ctx, "mac"); err != nil || hasID(list, "s-del") {
		t.Fatalf("sessions once idle again: %+v err=%v", list, err)
	}
	sendDeleted()
	if list, err := s.sessions(ctx, "mac"); err != nil || !hasID(list, "s-del") {
		t.Fatalf("sessions after clearing deletion note: %+v err=%v", list, err)
	}
	if _, ok := s.decoratedSession("mac", "s-del"); !ok {
		t.Fatal("decoratedSession should show s-del after clearing deletion note")
	}
}

// #21216: when hub deletion hides/unhides an idle no-space session with AwaitsReply while another
// no-space row keeps the encoded FleetSessions payload unchanged, shownList must still update so
// reply reminders do not fire for a hidden session or stay suppressed after undeletion.
func TestHubDeletedSessionsRefreshShownListWhenPayloadUnchanged(t *testing.T) {
	ctx := context.Background()
	var wire bytes.Buffer
	h := newLineHub(&wire, true)
	d := newFleetDevs()
	d.add("mac", "Mac")
	s := New(Options{Hub: &hubOver{Hub: h.Hub, tell: h.tell}, Logf: func(string, ...any) {}, Devices: d})

	base := time.Date(2026, 12, 3, 8, 0, 0, 0, time.UTC)
	delAt := base.Add(10 * time.Minute)
	d.setSessions("mac", []proto.Session{
		{SessionID: "s-del", Agent: "claude", PaneID: "p1", Status: proto.StatusIdle, Asks: "Ready to merge?", Title: "Deleted awaiting", UpdatedAt: base},
		{SessionID: "s-other", Agent: "claude", PaneID: "p2", Status: proto.StatusIdle, Title: "Other no-space", UpdatedAt: base},
	})
	s.publishSessions("mac")

	hasShown := func(id string) bool {
		return slices.ContainsFunc(s.shownList("mac"), func(r proto.Session) bool { return r.SessionID == id })
	}
	if !hasShown("s-del") {
		t.Fatalf("expected s-del in shownList before delete, got %+v", s.shownList("mac"))
	}

	sendDeleted := func(entries ...assistantwire.DeletedSession) {
		t.Helper()
		if entries == nil {
			entries = []assistantwire.DeletedSession{}
		}
		raw, err := json.Marshal(assistantwire.FleetDeletedSessions{
			Deleted: &assistantwire.DeletedSessions{Sessions: entries},
		})
		if err != nil {
			t.Fatal(err)
		}
		s.FleetEvent(ctx, assistantwire.EventDeletedSessions, raw)
	}

	h.mu.Lock()
	beforeCount := len(h.events)
	h.mu.Unlock()

	sendDeleted(assistantwire.DeletedSession{MachineID: "mac", SessionID: "s-del", DeletedAt: delAt})
	h.mu.Lock()
	afterDeleteCount := len(h.events)
	h.mu.Unlock()
	if afterDeleteCount != beforeCount {
		t.Fatalf("test setup expected unchanged fleet.sessions payload (events %d -> %d)", beforeCount, afterDeleteCount)
	}
	if hasShown("s-del") {
		t.Fatalf("shownList still contains hub-deleted s-del when fleet payload was unchanged: %+v", s.shownList("mac"))
	}

	sendDeleted()
	if !hasShown("s-del") {
		t.Fatalf("shownList did not restore s-del after clearing deletion note: %+v", s.shownList("mac"))
	}
}
