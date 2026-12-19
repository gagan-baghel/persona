package node

import (
	"encoding/json"
	"slices"
	"testing"

	"github.com/nwverse/persona/server/internal/proto"
)

func TestCodexQueueEditUnderAppServerRoute(t *testing.T) {
	for _, tc := range []struct {
		name     string
		expected []string
		keep     []int
		deleted  string
		code     string
		routed   bool
	}{
		{"delete", []string{"one", "two"}, []int{1}, "q1", "", true},
		{"edit", []string{"one", "two"}, []int{0}, "q2", "", true},
		{"stale queue", []string{"old", "two"}, []int{1}, "", "queue_changed", true},
		{"old client", nil, []int{1}, "", "queue_edit_unsupported", true},
		{"multiple removals", []string{"one", "two"}, []int{}, "", "queue_edit_unsupported", true},
		{"external without route", []string{"one", "two"}, []int{1}, "", "codex_read_only", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			n := remoteTestNode(t)
			home := t.TempDir()
			f, _ := connectRemoteFixture(t, n, home, "one", remoteRaw)
			id := n.registerCodex(home, remoteRaw, "")
			var deleted string
			f.mu.Lock()
			f.response = func(method string, p map[string]any) (any, bool) {
				switch method {
				case "thread/queue/list":
					if p["cursor"] == "next" {
						return map[string]any{"data": []any{queuedEntryFixture("q2", "two")}}, true
					}
					return map[string]any{"data": []any{queuedEntryFixture("q1", "one")}, "nextCursor": "next"}, true
				case "thread/queue/delete":
					if p["threadId"] != remoteRaw {
						t.Errorf("deleted from wrong thread: %v", p["threadId"])
					}
					deleted, _ = p["queuedSubmissionId"].(string)
					return map[string]any{"deleted": true}, true
				}
				return nil, false
			}
			f.mu.Unlock()
			ctx := t.Context()
			if tc.routed {
				ctx = withSessionRoute(ctx, proto.SessionRouteRef{Kind: proto.SessionRouteAppServer, ID: "one"})
			}
			body, err := json.Marshal(map[string]any{"session_id": id, "keep": tc.keep, "expected_queue": tc.expected})
			if err != nil {
				t.Fatal(err)
			}
			res, err := n.handleMethod(ctx, "session.queue.edit", body)
			if tc.code != "" {
				if codeOf(err) != tc.code {
					t.Fatalf("want %s, got %v", tc.code, err)
				}
			} else {
				if err != nil {
					t.Fatal(err)
				}
				if queue := res.(map[string]any)["queue"].([]string); !slices.Equal(queue, tc.expected) {
					t.Fatalf("want original queue %v, got %v", tc.expected, queue)
				}
			}
			f.mu.Lock()
			got := deleted
			f.mu.Unlock()
			count := 0
			if tc.deleted != "" {
				count = 1
			}
			if got != tc.deleted || f.count("thread/queue/delete") != count || f.count("turn/steer") != 0 {
				t.Fatalf("want %d deletes of %q and no steer, got submission %q", count, tc.deleted, got)
			}
		})
	}
}
