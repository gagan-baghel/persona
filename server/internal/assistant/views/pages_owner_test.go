package views

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"github.com/nwverse/persona/server/internal/db"
	"github.com/nwverse/persona/server/internal/proto"
)

func TestDashboardOwnerShapes(t *testing.T) {
	if pageOwnerSupported(nil) {
		t.Fatal("missing page has an owner")
	}
	s := New(pageSpaceHost{})
	main := PageCaller{machine: "server", session: "main-1", main: true}
	conversation := PageCaller{machine: "server", session: "conv-1"}
	for _, tc := range []struct {
		name, kind, machine, ref               string
		mainWrite, otherWrite, mainRead, slots bool
	}{
		{"main", "main", "", "", true, false, true, true},
		{"private conversation", "conversation", "server", "conv-1", false, true, false, true},
		{"shared conversation", "conversation", "server", "conv-2", false, false, true, true},
		{"unknown space", "conversation", "server", "conv-3", false, false, false, true},
		{"missing kind", "", "", "", false, false, false, false},
		{"main with reference", "main", "", "conv-1", false, false, false, false},
		{"main with machine", "main", "server", "", false, false, false, false},
		{"missing machine", "conversation", "", "conv-1", false, false, false, false},
		{"missing reference", "conversation", "server", "", false, false, false, false},
		{"reserved kind", "space", "", "sample", false, false, false, false},
		{"future kind", "other", "server", "conv-1", false, false, false, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			p := &db.AssistantPageRow{OwnerKind: tc.kind, OwnerMachine: tc.machine, OwnerRef: tc.ref, Status: db.AssistantPageActive,
				Watch: json.RawMessage(`{"display":"number","question":"Count"}`)}
			if s.pageWrites(main, p) != tc.mainWrite || s.pageWrites(conversation, p) != tc.otherWrite || s.pageMainRead(t.Context(), main, p) != tc.mainRead {
				t.Fatal("caller permissions do not match the stored owner")
			}
			for _, raw := range []json.RawMessage{nil, json.RawMessage(`{"reading":true}`)} {
				slots, err := EffectivePageSlots(p, raw)
				if tc.slots && (err != nil || !slots.Reading) || !tc.slots && !errors.Is(err, db.ErrPageSlotDenied) {
					t.Fatalf("slots %+v, err %v", slots, err)
				}
			}
		})
	}
}

type ownerGrantHost struct {
	slotHost
	page *db.AssistantPageRow
}

func (h ownerGrantHost) PageRoutineGrant(context.Context, string, string, string, string, string, string, bool) (*db.AssistantPageRow, string, string, string, error) {
	return h.page, "server", "slot-run", "run-1", nil
}

func TestDashboardOwnerRoutine(t *testing.T) {
	const id = "pg_0123456789abcdef"
	for _, page := range []*db.AssistantPageRow{nil, {ID: id, OwnerKind: "space"}, {ID: id, OwnerKind: db.AssistantPageOwnerMain}} {
		s := New(ownerGrantHost{slotHost: slotHost{id: id}, page: page})
		tools, err := s.PageToolListedChecked(t.Context(), "server", "slot-run", []proto.Tool{{Name: PageToolName}, {Name: "kb_search"}})
		listed := page != nil && page.OwnerKind == db.AssistantPageOwnerMain
		if err != nil || !hasToolNamed(tools, "kb_search") || hasToolNamed(tools, PageToolName) != listed {
			t.Fatalf("unexpected routine listing %+v, %v", tools, err)
		}
		if !listed {
			_, err := s.ToolPage(t.Context(), "server", "slot-run", json.RawMessage(`{"action":"get","id":"pg_0123456789abcdef"}`))
			if !errors.Is(err, db.ErrPageSlotDenied) {
				t.Fatalf("expected refusal before storage, got %v", err)
			}
		}
	}
}

type ownerTitleStore struct {
	PageStore
	page *db.AssistantPageRow
}

func (st ownerTitleStore) CreateAssistantPage(context.Context, db.NewAssistantPage) (*db.AssistantPageRow, error) {
	return nil, &db.AssistantPageTitleTakenError{ID: st.page.ID}
}

func (st ownerTitleStore) AssistantPage(context.Context, string) (*db.AssistantPageRow, error) {
	return st.page, nil
}

func TestDashboardOwnerTitleConflict(t *testing.T) {
	s := New(createHost{&pagesHost{fakeHub: newFakeHub(), store: &fakeViewsStore{}}})
	main := PageCaller{machine: "server", session: "main-1", main: true}
	in := pageToolInput{Action: "create", Title: "Count", Watch: json.RawMessage(`{"display":"number","question":"Count"}`)}
	page := &db.AssistantPageRow{ID: "pg_0123456789abcdef", Status: db.AssistantPageActive, OwnerKind: db.AssistantPageOwnerMain}
	st := ownerTitleStore{page: page}
	got, err := s.pageCreate(t.Context(), st, main.machine, main, in)
	if err != nil || !strings.Contains(got, page.ID) {
		t.Fatalf("owned conflict %s %v", got, err)
	}
	other := PageCaller{machine: "server", session: "conv-1"}
	if got, err := s.pageCreate(t.Context(), st, other.machine, other, in); got != "" || err != db.ErrAssistantPageTitleTaken {
		t.Fatalf("expected generic conflict for another caller, got %q %v", got, err)
	}
	page.OwnerKind = "space"
	if got, err := s.pageCreate(t.Context(), st, main.machine, main, in); got != "" || err != db.ErrAssistantPageTitleTaken {
		t.Fatalf("expected generic conflict, got %q %v", got, err)
	}
}

func TestDashboardOwnerAlert(t *testing.T) {
	// A committed reading still invalidates the page, index and Overview.
	// The host has no store for evaluating alerts or sending notifications.
	s := New(&pagesHost{fakeHub: newFakeHub()})
	page := &db.AssistantPageRow{ID: "pg_0123456789abcdef", OwnerKind: "space", Status: db.AssistantPageActive, OnOverview: true}
	s.PageReadingWritten(t.Context(), page)
	for _, id := range []string{page.ID, PagesIndex, OverviewCardID(page.ID)} {
		if waiting, last := s.PageEventWaiting(id); !waiting && last.IsZero() {
			t.Fatalf("missing invalidation for %q", id)
		}
	}
}

func TestDashboardOwnerTapRouting(t *testing.T) {
	node := newNodeHubL5()
	node.setSessions("server", proto.Session{SessionID: "conv-1", Assistant: true})
	s := New(&pagesHostL5{pagesHost: &pagesHost{fakeHub: node.fakeHub}})
	for _, tc := range []struct {
		name, kind, machine, ref, target string
		redirect                         bool
	}{
		{"main", "main", "", "", "main-1", false},
		{"conversation", "conversation", "server", "conv-1", "conv-1", false},
		{"deleted conversation", "conversation", "server", "gone", "main-1", true},
		{"unsupported", "space", "", "sample", "", false},
		{"incomplete", "conversation", "server", "", "", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			page := &db.AssistantPageRow{OwnerKind: tc.kind, OwnerMachine: tc.machine, OwnerRef: tc.ref}
			d := s.sendPageTap(t.Context(), page, &db.AssistantPageActionRow{}, db.AssistantPageDelivery{Status: db.AssistantPageTapPending})
			if tc.target == "" {
				if d.Status != db.AssistantPageTapFailed || d.Error == "" || d.TargetMachine != "" || d.TargetConversation != "" || d.Redirected {
					t.Fatalf("unexpected delivery %+v", d)
				}
			} else if d.Status != db.AssistantPageTapSent || d.TargetConversation != tc.target || d.Redirected != tc.redirect {
				t.Fatalf("unexpected delivery %+v", d)
			}
		})
	}
}
