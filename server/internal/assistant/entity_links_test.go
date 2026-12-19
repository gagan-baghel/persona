package assistant

import (
	"testing"

	"github.com/nwverse/persona/server/internal/assistant/entitylinks/entitylinkstest"
	"github.com/nwverse/persona/server/internal/proto"
)

func TestEntityLinksHideSessionsExtensionsAreNotShown(t *testing.T) {
	s, _ := trackConversationsService(t)
	entitylinkstest.CheckVisibility(t, s)
}

func TestEntityLinksRequireExistingResources(t *testing.T) {
	s, _, _ := modelService(t)
	bus := &BusHub{svc: s, helloed: make(chan struct{})}
	close(bus.helloed)
	entitylinkstest.CheckSessionLinks(t, s, bus.request, s.attachSessionStartLinks, errEntityNotFound)
}

// The root's side of the graph's Host hides a session row as the session lists do: an assistant conversation by its
// own categories (plain-02 is tagged finance in a plain space), another session by the space its directory is in, a
// subfolder of a space's counting as the space.
func TestEntityLinksHostHidesSessionRowsAsTheListsDo(t *testing.T) {
	s, _ := trackConversationsService(t)
	if err := s.tagConversation(t.Context(), "plain-02-0000", []string{categoryFinance}, infoTaggedByModel, ""); err != nil {
		t.Fatal(err)
	}
	h := entityLinksHost{s, s, s}
	ctx := h.ExtensionReader(entitylinkstest.ExtensionRead("links")).Context()
	for _, c := range []struct {
		row    proto.Session
		hidden bool
	}{
		{proto.Session{MachineID: "server", SessionID: "main-0000-0000", Cwd: "/home/me/.persona/assistant", Assistant: true}, false},
		{proto.Session{MachineID: "server", SessionID: "fin-00-0000", Cwd: "/home/me/.persona/tracks/qa-finance", Assistant: true, Space: "qa-finance"}, true},
		{proto.Session{MachineID: "server", SessionID: "plain-02-0000", Cwd: "/home/me/.persona/tracks/qa-plain", Assistant: true, Space: "qa-plain"}, true},
		{proto.Session{MachineID: "server", SessionID: "w-plain", Cwd: "/home/me/.persona/tracks/qa-plain/repo"}, false},
		{proto.Session{MachineID: "server", SessionID: "w-finance", Cwd: "/home/me/.persona/tracks/qa-finance/repo"}, true},
	} {
		if got := h.HidesSession(ctx, c.row); got != c.hidden {
			t.Errorf("HidesSession(%s) = %v, want %v", c.row.SessionID, got, c.hidden)
		}
	}
}
