package db

import (
	"context"
	"testing"
)

// A branch nothing has started yet (node/fork.go) keeps that mark across a node restart (#23004): it is written with
// the node's state and comes back with state.load, set and then cleared once the branch has run. A row from an older
// node has no flag: no branch.
func TestNodeFreshForkIsPersisted(t *testing.T) {
	d, ctx := open(t), context.Background()
	s := NodeSession{Launcher: "claude", Cwd: "/tmp/project"}
	for _, fresh := range []bool{true, false} {
		s.FreshFork = fresh
		if err := d.PutNodeSession(ctx, "machine", "branch", s); err != nil {
			t.Fatal(err)
		}
		out, err := d.NodeSessions(ctx, "machine")
		if err != nil {
			t.Fatal(err)
		}
		if got, ok := out["branch"]; !ok || got.FreshFork != fresh {
			t.Fatalf("fresh fork = %v (present=%v), want %v", got.FreshFork, ok, fresh)
		}
	}
	if err := d.PutSetting(ctx, "node_model.machine.branch", map[string]any{"model": "example"}); err != nil {
		t.Fatal(err)
	}
	if out, err := d.NodeSessions(ctx, "machine"); err != nil || out["branch"].FreshFork {
		t.Fatalf("an older node's row became a fresh branch: %+v %v", out["branch"], err)
	}
}
