package spacework

import (
	"context"
	"encoding/json"
	"errors"
	"testing"

	"github.com/nwverse/persona/server/internal/nodeproto"
)

func TestA2AWorkspaceIDStablePerSpace(t *testing.T) {
	for _, space := range []string{"notes", "qa-money", "スペース"} {
		id := A2AWorkspaceID(space)
		if id != A2AWorkspaceID(space) || !nodeproto.ValidScratchID(id) {
			t.Fatalf("A2AWorkspaceID(%q) = %q, not a stable valid scratch ID", space, id)
		}
	}
	if A2AWorkspaceID("notes") == A2AWorkspaceID("other") {
		t.Fatal("different Spaces share an A2A workspace ID")
	}
}

func TestRemoteHostAllowed(t *testing.T) {
	for _, tc := range []struct {
		name                 string
		space                string
		sensitive, health    bool
		online, pending, old bool
		syncCapable          bool
		want                 bool
	}{
		{name: "ordinary online confirmed", space: "notes", online: true, syncCapable: true, want: true},
		{name: "main", space: "", online: true, syncCapable: true},
		{name: "sensitive", space: "money", sensitive: true, online: true, syncCapable: true},
		{name: "health", space: "health", health: true, online: true, syncCapable: true},
		{name: "offline", space: "notes", syncCapable: true},
		{name: "sync capability missing", space: "notes", online: true},
		{name: "pending", space: "notes", online: true, pending: true, syncCapable: true},
		{name: "legacy work machine", space: "notes", online: true, old: true, syncCapable: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got := RemoteHostAllowed(tc.space, tc.sensitive, tc.health, tc.online, tc.pending, tc.old, tc.syncCapable)
			if got != tc.want {
				t.Fatalf("RemoteHostAllowed = %v, want %v", got, tc.want)
			}
		})
	}
}

func TestNormalizeCwdWindowsNodePath(t *testing.T) {
	for _, tc := range []struct{ in, want string }{
		{`C:\Users\me\.persona\tracks\notes\work`, "C:/Users/me/.persona/tracks/notes/work"},
		{`\\server\share\spaces\notes\work`, "//server/share/spaces/notes/work"},
		{`/home/me/.persona/tracks/notes/work`, "/home/me/.persona/tracks/notes/work"},
	} {
		if got := NormalizeCwd(tc.in, ""); got != tc.want {
			t.Errorf("NormalizeCwd(%q) = %q, want %q", tc.in, got, tc.want)
		}
	}
}

func TestCollectDeletedGroupsByOrigin(t *testing.T) {
	ctx := context.Background()
	origins := map[string]string{"a": "remote", "b": "remote"}
	calls := map[string][]string{}
	got := CollectDeleted(ctx, "primary", []string{"a", "b", "c"}, origins, nil,
		func(_ context.Context, machine, id string) (string, bool, error) {
			calls[machine] = append(calls[machine], id)
			return machine + ":" + id, true, nil
		}, nil)
	if len(calls["remote"]) != 2 || len(calls["primary"]) != 1 {
		t.Fatalf("groups = %+v, want two remote and one primary lookup", calls)
	}
	if got["a"] != "remote:a" || got["c"] != "primary:c" {
		t.Fatalf("merged rows = %+v", got)
	}
}

func TestCollectDeletedStoreErrorSkipsOnlyThatMachine(t *testing.T) {
	ctx := context.Background()
	store := fakeDeletionStore{err: errors.New("unavailable")}
	got := CollectDeleted[string](ctx, "primary", []string{"a"}, map[string]string{"a": "remote"}, store, nil, nil)
	if len(got) != 0 {
		t.Fatalf("got %+v, want no rows", got)
	}
}

type fakeDeletionStore struct{ err error }

func (f fakeDeletionStore) ConversationDeletions(context.Context, string, []string) (map[string]json.RawMessage, error) {
	return nil, f.err
}
