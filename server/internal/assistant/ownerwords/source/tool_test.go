package source

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/proto"
)

// The tool the kernel registers answers only the owner's own conversations (Host.OwnersOwn); one it answers goes to the
// computers through the base (session.items, sessions.senders).
func TestOwnerMessagesToolIsTheOwnersOnly(t *testing.T) {
	in := time.Date(2026, 11, 21, 9, 0, 0, 0, time.UTC)
	h := (&fakeHost{
		machines: []fakeMachine{{id: "mac", name: "Mac", reachable: true, sessions: []proto.Session{{SessionID: "web", Title: "Web", Cwd: "/home/u/web", UpdatedAt: in}}}},
		pages:    &ownerPages{items: map[string][]proto.Item{"mac/web": {ownerText(1, in, "Please rename the settings tab everywhere in the app.")}}},
		senders: map[string]func(proto.SendersRequest) (proto.SendersResult, error){"mac": func(proto.SendersRequest) (proto.SendersResult, error) {
			return proto.SendersResult{Senders: []proto.SenderMatch{}, Stats: proto.SendersStats{Complete: true}}, nil
		}},
	}).start(t)
	r := New(h)
	t.Cleanup(r.Close)
	r.Tool() // a valid seam tool: NewTool raises a defect on a bad name or a nil function
	run := func() (string, error) {
		return r.answerOwners(context.Background(), json.RawMessage(`{"since":"2026-11-20T00:00:00Z","until":"2026-11-27T00:00:00Z"}`))
	}
	if out, err := run(); err == nil || !strings.Contains(err.Error(), "only available") || len(h.readList()) != 0 {
		t.Fatalf("a call that is not the owner's own: %q, %v, reads %v", out, err, h.readList())
	}
	h.owners = true
	if out, err := run(); err != nil || !strings.Contains(out, `"owner_typed":1`) || len(h.diskList()) != 1 {
		t.Fatalf("the owner's own call: %q, %v, disk %v", out, err, h.diskList())
	}
}
