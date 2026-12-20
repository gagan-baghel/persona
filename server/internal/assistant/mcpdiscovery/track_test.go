package mcpdiscovery

import (
	"context"
	"errors"
	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/db"
	"github.com/nwverse/persona/server/internal/proto"
	"testing"
)

type discoveryScopeStore struct {
	rows []db.SpaceConversation
	err  error
}

func (s *discoveryScopeStore) ConversationRegistrations(context.Context, string) ([]db.SpaceConversation, error) {
	return s.rows, s.err
}

func TestRegisteredTrackRequiresExactScope(t *testing.T) {
	const machine, id, slug = "server", "qa-conversation-a", "qa-plain"
	row := proto.Session{MachineID: machine, SessionID: id, Assistant: true, Space: slug, Cwd: "/home/me/.persona/tracks/" + slug}
	registration := db.SpaceConversation{MachineID: machine, SessionID: id, Space: slug}
	store := &discoveryScopeStore{rows: []db.SpaceConversation{registration}}
	bind := func(r proto.Session, effective string) string {
		return RegisteredTrack(t.Context(), store, "", machine, id, r, effective)
	}
	if bind(row, slug) != slug || bind(row, "") != "" || bind(row, "qa-second") != "" {
		t.Fatal("effective scope mismatch")
	}
	for name, change := range map[string]func(*proto.Session){
		"machine":           func(p *proto.Session) { p.MachineID = "other" },
		"session":           func(p *proto.Session) { p.SessionID += "0" },
		"manager":           func(p *proto.Session) { p.Manager = "another" },
		"reported space":    func(p *proto.Session) { p.Space = "qa-other" },
		"directory":         func(p *proto.Session) { p.Cwd = "/home/me/.persona/tracks/qa-other" },
		"missing directory": func(p *proto.Session) { p.Cwd = "" },
		"archived":          func(p *proto.Session) { p.Archived = true },
		"placeholder":       func(p *proto.Session) { p.LogicalPlaceholder = true },
		"not an assistant":  func(p *proto.Session) { p.Assistant = false },
	} {
		t.Run(name, func(t *testing.T) {
			r := row
			change(&r)
			if bind(r, slug) != "" {
				t.Fatal("invalid session was bound")
			}
		})
	}
	for name, rows := range map[string][]db.SpaceConversation{
		"missing":               nil,
		"ambiguous":             {registration, registration},
		"prefix":                {{MachineID: machine, SessionID: id + "-suffix", Space: slug}},
		"other device":          {{MachineID: "other", SessionID: id, Space: slug}},
		"other track":           {{MachineID: machine, SessionID: id, Space: "qa-other"}},
		"deleted":               {{MachineID: machine, SessionID: id, Space: slug, Deleted: true}},
		"archived registration": {{MachineID: machine, SessionID: id, Space: slug, Archived: true}},
	} {
		t.Run(name, func(t *testing.T) {
			store.rows = rows
			if bind(row, slug) != "" {
				t.Fatal("invalid registration admitted")
			}
		})
	}
	store.rows = []db.SpaceConversation{registration}
	store.err = errors.New("unavailable")
	if bind(row, slug) != "" {
		t.Fatal("failed registration lookup admitted")
	}
	store.err = nil
}

func TestRevokedTrackSignalRetainsOrdinaryWait(t *testing.T) {
	h := newFakeHost([]string{"c1", "c2"}, []assistantwire.ToolVisibilityDecision{open}, twoTools[:1])
	first := "c1:guard:catalog_digest=" + digestOf(t, twoTools[:1])
	signal := make(chan struct{})
	close(signal)
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	h.track = WatchTrack(signal, func() bool {
		cancel()
		return false
	})
	out := New(h).Discover(ctx, "mac", "s1", true, false, first)
	if out["unchanged"] != true || out["revision"] != first || out["tools"] != nil {
		t.Fatal("revoked track caused a relist")
	}
}
