package integration_test

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/assistant"
	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/db"
	"github.com/nwverse/persona/server/internal/proto"
)

type directionEventHub struct {
	*hub
	directionEvents chan struct{}
}

func (h *directionEventHub) Broadcast(ctx context.Context, event assistant.Broadcast) {
	var change assistantwire.ChangedEvent
	if json.Unmarshal(event.Message, &change) == nil && change.Type == assistantwire.DirectionsChanged {
		select {
		case h.directionEvents <- struct{}{}:
		default:
		}
		return
	}
	h.hub.Broadcast(ctx, event)
}

func (h *directionEventHub) waitForTree(t *testing.T, state string) {
	t.Helper()
	select {
	case <-h.directionEvents:
	case <-time.After(5 * time.Second):
		t.Fatalf("no directions event after %s", state)
	}
}

func TestDirectionTreeBroadcastsDirectSessionState(t *testing.T) {
	for _, origin := range []string{"main", "ordinary"} {
		t.Run(origin, func(t *testing.T) {
			ctx := t.Context()
			st := newDirectionTreeStore(t, assistant.Settings{MachineID: "box", Main: "main"})
			origins := map[string]map[string]string{
				"assistant-child": {"origin": assistant.OriginSpawned, "ref": origin, "machine_id": "box"},
				"unknown-child":   {"origin": assistant.OriginSpawned, "ref": "unknown", "machine_id": "box"},
			}
			if err := st.PutSetting(ctx, "assistant.origins", origins); err != nil {
				t.Fatal(err)
			}
			h := &directionEventHub{hub: &hub{}, directionEvents: make(chan struct{}, 1)}
			svc := newDirectionTreeService(t, st, h)
			update := func(state string) {
				rows := []proto.Session{
					{SessionID: "main", Assistant: true},
					{SessionID: "ordinary", Assistant: true},
					{SessionID: "assistant-child", Title: "Check trail access", Agent: "codex", Assistant: true, State: state},
					{SessionID: "unknown-child", Title: "Find a picnic spot", State: proto.StateWorking},
				}
				h.mu.Lock()
				h.rows = rows
				h.mu.Unlock()
				svc.SessionsChanged(ctx, assistant.DeviceSessions{MachineID: "box", Sessions: rows})
			}
			type direction struct {
				ID        string `json:"id"`
				Secretary bool   `json:"secretary"`
				Running   bool   `json:"running"`
				Sessions  []struct {
					SessionID string `json:"session_id"`
					Agent     string `json:"agent"`
					Assistant bool   `json:"assistant"`
					State     string `json:"state"`
				} `json:"sessions"`
			}
			read := func(query, role string) ([]direction, []direction, string) {
				t.Helper()
				rec := httptest.NewRecorder()
				req := httptest.NewRequestWithContext(ctx, http.MethodGet, directionTreePath+query, nil)
				if role != "" {
					req.Header.Set(assistant.RoleHeader, role)
				}
				svc.ServeHTTP(rec, req)
				var tree struct{ Directions, Conversations []direction }
				if err := json.Unmarshal(rec.Body.Bytes(), &tree); rec.Code != http.StatusOK || err != nil {
					t.Fatalf("tree: %d %s (%v)", rec.Code, rec.Body, err)
				}
				return tree.Directions, tree.Conversations, rec.Body.String()
			}
			_, _, legacy := read("", "")
			update(proto.StateIdle)
			h.waitForTree(t, "initial inventory")
			for _, state := range []string{proto.StateWorking, proto.StateNeedsYou, proto.StateIdle} {
				update(state)
				h.waitForTree(t, state)
				_, _, currentLegacy := read("", "")
				if currentLegacy != legacy {
					t.Fatalf("%s changed the classic tree: %s", state, currentLegacy)
				}
				if state == proto.StateWorking {
					if _, _, scoped := read("?conversation_homes=1", "extension"); scoped != legacy {
						t.Fatalf("extension received owner-only conversation data: %s", scoped)
					}
				}
				directions, conversations, modern := read("?conversation_homes=1", "")
				if len(directions) != 1 || !directions[0].Secretary {
					t.Fatalf("missing secretary: %s", modern)
				}
				node := directions[0]
				if origin == "ordinary" && state != proto.StateIdle {
					if len(node.Sessions) != 0 || len(conversations) != 1 {
						t.Fatalf("expected only the ordinary home: %s", modern)
					}
					node = conversations[0]
				} else if len(conversations) != 0 {
					t.Fatalf("extra conversation homes: %s", modern)
				}
				if node.Running != (state == proto.StateWorking) {
					t.Fatalf("incorrect running state for %s: %s", state, modern)
				}
				if state == proto.StateIdle {
					if len(node.Sessions) != 0 {
						t.Fatalf("idle or unknown session shown: %s", modern)
					}
					continue
				}
				if node.ID != origin || len(node.Sessions) != 1 {
					t.Fatalf("session shown outside its single home: %s", modern)
				}
				child := node.Sessions[0]
				if child.SessionID != "assistant-child" || child.State != state || child.Agent != "codex" || !child.Assistant {
					t.Fatalf("child metadata: %+v", child)
				}
			}
		})
	}
}

func TestDirectionTreeTaskAgentsKeepOneHome(t *testing.T) {
	store := newDirectionTreeStore(t, assistant.Settings{MachineID: "box", Main: "main"})
	if err := store.PutSetting(t.Context(), "assistant.origins", map[string]map[string]string{
		"trail-worker": {"origin": assistant.OriginSpawned, "ref": "ordinary", "machine_id": "box"},
	}); err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	store.todos = []db.TodoRow{
		{ID: "trail-task", Title: "Check walking routes", ConversationID: "ordinary", CreatedAt: now, UpdatedAt: now},
		{ID: "main-task", Title: "Compare bus fares", ConversationID: "main", CreatedAt: now, UpdatedAt: now},
	}
	store.agents = []db.TodoAgentRow{
		{TodoID: "trail-task", MachineID: "box", SessionID: "trail-worker", LinkedAt: now},
		{TodoID: "main-task", MachineID: "box", SessionID: "main-worker", LinkedAt: now},
	}
	h := &hub{rows: []proto.Session{
		{SessionID: "main", Assistant: true},
		{SessionID: "ordinary", Assistant: true},
		{SessionID: "trail-worker", State: proto.StateWorking, Status: proto.StatusWorking},
		{SessionID: "main-worker", State: proto.StateWorking, Status: proto.StatusWorking},
	}}
	type group struct {
		ID       string            `json:"id"`
		Running  bool              `json:"running"`
		Sessions []json.RawMessage `json:"sessions"`
		Tasks    []struct {
			ID     string `json:"id"`
			Agents []struct {
				SessionID string `json:"session_id"`
			} `json:"agents"`
		} `json:"tasks"`
	}
	tree := directionTreeGET[struct{ Directions, Conversations []group }](t, newDirectionTreeService(t, store, h), conversationTreePath)
	if len(tree.Directions) != 1 || len(tree.Conversations) != 1 {
		t.Fatalf("unexpected homes: %+v", tree)
	}
	for _, want := range []struct {
		group
		id, task, agent string
	}{{tree.Directions[0], "main", "main-task", "main-worker"}, {tree.Conversations[0], "ordinary", "trail-task", "trail-worker"}} {
		if want.ID != want.id || !want.Running || len(want.Sessions) != 0 || len(want.Tasks) != 1 || want.Tasks[0].ID != want.task {
			t.Fatalf("expected active work only under %s: %+v", want.id, want.group)
		}
		agents := want.Tasks[0].Agents
		if len(agents) != 1 || agents[0].SessionID != want.agent {
			t.Fatalf("expected %s under its task once: %+v", want.agent, agents)
		}
	}
}
