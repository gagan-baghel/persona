package integration_test

import (
	"encoding/json"
	"slices"
	"testing"

	"github.com/nwverse/persona/server/internal/assistant/convtags"
	g "github.com/nwverse/persona/server/internal/assistant/convtags/grouptest"
	"github.com/nwverse/persona/server/internal/assistant/settings"
	w "github.com/nwverse/persona/server/internal/assistantwire"
)

// These are the exact requests made by Web before it learned about conditional group edits.
func TestLegacyConversationGroupCommands(t *testing.T) {
	st := new(g.Store)
	s := atomicManager(t, st)
	new(g.Trace).Edit(t, s, "PUT", g.Move, `{"group":"trip","color":"pink"}`, 200, true)
	new(g.Trace).Edit(t, s, "POST", g.Rename, `{"from":"trip","to":"travel"}`, 200, true)
	if got := book(t, st)[g.Other].Tags; !slices.Equal(got, []string{"keep", "travel"}) {
		t.Fatalf("renamed tags: %v", got)
	}
	new(g.Trace).Edit(t, s, "PUT", g.Move, `{"group":""}`, 200, true)
	new(g.Trace).Edit(t, s, "PUT", g.Move, `{"group":"planning"}`, 200, true)
	if got := book(t, st)[g.Other].Tags; !slices.Equal(got, []string{"keep", "planning"}) {
		t.Fatalf("moved tags: %v", got)
	}
	// Current clients still compare against the explicit list they saw.
	unchanged := g.UnchangedRows(t, st)
	new(g.Trace).Refusal(t, s, "PUT", g.Move, g.Trip)
	new(g.Trace).Refusal(t, s, "POST", g.Rename, `{"from":"planning","to":"new","expected_conversation_groups":[]}`)
	unchanged()
}

func TestLegacyConversationGroupList(t *testing.T) {
	st := new(g.Store)
	s := atomicManager(t, st)
	initial := book(t, st)[g.Other].Tags
	const both = `[{"tag":"trip","color":"pink"},{"tag":"planning","color":"blue"}]`
	const reordered = `[{"tag":"planning","color":"blue"},{"tag":"trip","color":"pink"}]`
	const recolored = `[{"tag":"planning","color":"amber"},{"tag":"trip","color":"pink"}]`
	for _, list := range []string{"[]", g.Planning, both, reordered, recolored, reordered, g.Planning, g.Planning} {
		out := new(g.Trace).Do(t, s, "PUT", g.Root, `{"conversation_groups":`+list+`}`, 200)
		var got struct {
			Groups      []w.ConversationGroup `json:"conversation_groups"`
			Conditional bool                  `json:"conversation_groups_conditional"`
		}
		if err := json.Unmarshal(out.Body.Bytes(), &got); err != nil || !got.Conditional || g.JSON(t, got.Groups) != list || g.JSON(t, profile(t, st).ConversationGroups) != list {
			t.Fatalf("list %s: received %+v, error %v", list, got, err)
		}
		if !slices.Equal(book(t, st)[g.Other].Tags, initial) {
			t.Fatal("profile list edited membership")
		}
	}
}

func TestLegacyConversationGroupsRejectEchoesAndMalformedWrites(t *testing.T) {
	st := new(g.Store)
	s := atomicManager(t, st)
	unchanged := g.UnchangedRows(t, st)
	for _, tc := range []struct {
		method, path, body string
		status             int
	}{
		{"PUT", g.Root, `{"conversation_groups":[{"tag":"retired","color":"blue"}]}`, 409},
		{"PUT", g.Root, `{"conversation_groups":[{"tag":"planning","color":"amber"},{"tag":"other","color":"blue"}]}`, 409},
		{"PATCH", g.Root, `{"conversation_groups":[]}`, 409},
		{"PUT", g.Root, `{"conversation_groups":[],"notes":"stale"}`, 409},
		{"PUT", g.Root, `{"conversation_groups":null}`, 409},
		{"PUT", g.Root, `{"CONVERSATION_GROUPS":[]}`, 409},
		{"PUT", g.Root, `{"conversation_groups":[],"conversation_groups":[]}`, 409},
		{"PUT", g.Root, `{"conversation_groups":[{"tag":"trip","color":"red"}]}`, 400},
		{"PUT", g.Groups, `{"conversation_groups":[]}`, 400},
		{"PUT", g.Move, `{"group":"trip","extra":true}`, 400},
		{"PUT", g.Move, `{"group":null}`, 400},
		{"PUT", g.Move, `{"group":"trip","expected_conversation_groups":null}`, 400},
		{"POST", g.Rename, `{"from":"planning","to":"trip","Expected_Conversation_Groups":[]}`, 400},
	} {
		new(g.Trace).Do(t, s, tc.method, tc.path, tc.body, tc.status)
	}
	for _, tc := range []struct{ method, path, body string }{
		{"PUT", g.Root, `{"conversation_groups":[]}`},
		{"PUT", g.Move, `{"group":"trip"}`},
		{"POST", g.Rename, `{"from":"planning","to":"trip"}`},
	} {
		if got := g.HTTP(t.Context(), s, "answer", tc.method, tc.path, tc.body); got.Code != 403 {
			t.Fatalf("answer role on %s: %d", tc.path, got.Code)
		}
	}
	unchanged()
}

func TestLegacyConversationGroupWritesStillCompareRevisions(t *testing.T) {
	for _, tc := range []struct{ method, path, body string }{
		{"PUT", g.Move, `{"group":"trip"}`},
		{"POST", g.Rename, `{"from":"planning","to":"trip"}`},
		{"PUT", g.Root, `{"conversation_groups":[]}`},
	} {
		t.Run(tc.path, func(t *testing.T) {
			st := new(g.Store)
			s := atomicManager(t, st)
			before := g.Pair(t, st)
			var winner [2]g.Row
			p := &g.Trace{BeforeCAS: func() {
				b := g.Read[convtags.Records](t, st, convtags.BookKey)
				b[g.Main].Tags = append(b[g.Main].Tags, "concurrent")
				g.Put(t, st, convtags.BookKey, b)
				winner = g.Pair(t, st)
			}}
			p.Refusal(t, s, tc.method, tc.path, tc.body)
			if p.Calls != 1 || p.Expected[settings.ProfileKey] != before[0].Rev || p.Expected[convtags.BookKey] != before[1].Rev || g.Pair(t, st) != winner {
				t.Fatal("legacy edit retried or displaced a concurrent write")
			}
		})
	}
}

// A second manager can still have a warm profile after the first removed a group.
// A matching PUT must return the stored list without saving or broadcasting it again.
func TestLegacyConversationGroupListNoOpRefreshesCachedProfile(t *testing.T) {
	st := new(g.Store)
	first := atomicManager(t, st)
	second := manager(st, g.Inventory("mac", g.Main, g.Other), nil)
	if got := view(t, second, "").Groups; g.JSON(t, got) != g.Planning {
		t.Fatalf("expected the initial planning group, got %v", got)
	}
	new(g.Trace).Edit(t, first, "PUT", g.Groups, g.Clear, 200, true)
	unchanged := g.UnchangedRows(t, st)
	again := new(g.Trace)
	out := again.Do(t, second, "PUT", g.Root, `{"conversation_groups":[]}`, 200)
	var reply struct {
		Groups []w.ConversationGroup `json:"conversation_groups"`
	}
	if err := json.Unmarshal(out.Body.Bytes(), &reply); err != nil {
		t.Fatal(err)
	}
	again.WantEvents(t, 0)
	again.WantCAS(t, 0, nil)
	unchanged()
	if got := g.JSON(t, reply.Groups); got != "[]" {
		t.Errorf("no-op returned a cached group list: %s", got)
	}
	if got := g.JSON(t, view(t, second, "").Groups); got != "[]" {
		t.Errorf("subsequent list read kept a stale membership view: %s", got)
	}
}
