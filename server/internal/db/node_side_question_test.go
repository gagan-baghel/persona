package db

import (
	"context"
	"testing"
)

func TestNodeSideQuestionStateRoundTrip(t *testing.T) {
	d, ctx := open(t), context.Background()
	put := func(state NodeSession) {
		t.Helper()
		if err := d.PutNodeSession(ctx, "server", "question", state); err != nil {
			t.Fatal(err)
		}
	}
	check := func(parent string, promoted bool) {
		t.Helper()
		rows, err := d.NodeSessions(ctx, "server")
		if err != nil {
			t.Fatal(err)
		}
		got, exists := rows["question"]
		if !exists || got.SideOf != parent || got.SidePromoted != promoted {
			t.Fatalf("side state: exists=%v parent=%q promoted=%v; want %q %v", exists, got.SideOf, got.SidePromoted, parent, promoted)
		}
	}
	put(NodeSession{Cwd: "/work", SideOf: "parent"})
	check("parent", false)
	// A partial observation or an older node cannot erase the saved membership.
	put(NodeSession{Cwd: "/work"})
	check("parent", false)
	put(NodeSession{Cwd: "/work", SidePromoted: true})
	check("", true)
	// A stale observation cannot reattach a conversation explicitly promoted by its owner.
	put(NodeSession{Cwd: "/work", SideOf: "parent"})
	check("", true)
}
