package integration_test

import (
	"context"
	"net/http"
	"slices"
	"sync"
	"testing"

	"github.com/nwverse/persona/server/internal/assistant/convtags"
	g "github.com/nwverse/persona/server/internal/assistant/convtags/grouptest"
)

type beforeTagReadKey struct{}
type interleavedTagReader struct{ *g.Store }

func (st interleavedTagReader) SettingWithRevision(ctx context.Context, key string, out any) (int64, bool, error) {
	if f, ok := ctx.Value(beforeTagReadKey{}).(func()); ok && key == convtags.BookKey {
		f()
	}
	return st.Store.SettingWithRevision(ctx, key, out)
}

// The two proposal reads can straddle a sibling's atomic rename. Old groups plus new member tags
// can make a request look like a no-op even though it was never a no-op on either durable state.
func TestConversationGroupsNoOpAcrossRename(t *testing.T) {
	for _, tc := range []struct{ name, path, body string }{
		{"ungroup", g.Move, `{"group":"","expected_conversation_groups":` + g.Planning + `}`},
		{"replace tags", g.Tags, `{"tags":["trip","keep"]}`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			st := new(g.Store)
			winner := atomicManager(t, st)
			expected := g.Planning
			if tc.path == g.Tags {
				// Defining a new group leaves existing member tags intact. After the rename, both
				// requested tags are groups, so an ordinary tag replacement cannot keep them both.
				expected = `[{"tag":"planning","color":"blue"},{"tag":"keep","color":"green"}]`
				new(g.Trace).Edit(t, winner, http.MethodPut, g.Groups, `{"expected_conversation_groups":`+g.Planning+`,"conversation_groups":`+expected+`}`, 200, true)
			}
			n := g.Inventory("mac", g.Main, g.Other)
			stale := manager(interleavedTagReader{st}, n, n.Fleet())
			var committed [2]g.Row
			ctx := context.WithValue(t.Context(), beforeTagReadKey{}, sync.OnceFunc(func() {
				new(g.Trace).Edit(t, winner, http.MethodPost, g.Rename, `{"from":"planning","to":"trip","expected_conversation_groups":`+expected+`}`, 200, true)
				committed = g.Pair(t, st)
			}))
			trace := new(g.Trace)
			res := g.HTTP(trace.Context(ctx), stale, "full", http.MethodPut, tc.path, tc.body)
			if member := book(t, st)[g.Other]; committed[0].Rev == 0 || member == nil || !slices.Equal(member.Tags, []string{"trip", "keep"}) || g.Pair(t, st) != committed {
				t.Fatal("the competing rename must commit, and its two rows must survive the stale request")
			}
			if res.Code != http.StatusConflict {
				t.Fatalf("request spanning the rename: got %d %s, want 409", res.Code, res.Body)
			}
			trace.WantEvents(t, 0)
		})
	}
}
