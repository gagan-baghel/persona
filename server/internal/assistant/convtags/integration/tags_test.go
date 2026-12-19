package integration_test

import (
	"context"
	"encoding/json"
	"net/http"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/assistant"
	"github.com/nwverse/persona/server/internal/assistant/convtags"
	g "github.com/nwverse/persona/server/internal/assistant/convtags/grouptest"
	"github.com/nwverse/persona/server/internal/assistant/platform/platformtest"
	"github.com/nwverse/persona/server/internal/assistant/settings"
	w "github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/proto"
)

// Only the node RPC that opens the child is simulated. The tool and the tag write both run on the Service.
type spawnNode struct {
	*g.Node
	starts atomic.Int32
}

func (n *spawnNode) DeviceCall(ctx context.Context, call w.DeviceCall) (json.RawMessage, error) {
	if call.Method == w.DeviceAssistantSend {
		n.starts.Add(1)
		return json.RawMessage(`{"session_id":"child-0001"}`), nil
	}
	return n.Node.DeviceCall(ctx, call)
}
func TestConversationNewWithTags(t *testing.T) {
	st := new(g.Store)
	g.Put(t, st, settings.ProfileKey, assistant.Settings{MachineID: "server", Main: "parent-1"})
	n := &spawnNode{Node: g.Inventory("server", "parent-1")}
	s := assistant.New(assistant.Options{Hub: n, Store: func() assistant.Store { return st }})
	call := func(body string) proto.ToolResult {
		return tool(t.Context(), s, "server", "parent-1", "conversation_new", body)
	}
	result := text(t, call(`{"text":"go research","tags":[" alpha ","alpha","beta"]}`), false)
	rec := book(t, st)["child-0001"]
	if n.starts.Load() != 1 || rec == nil || rec.By != "assistant" || !slices.Equal(rec.Tags, []string{"alpha", "beta"}) || !strings.Contains(result, "Started conversation child-0001;") || !strings.Contains(result, "tags: alpha, beta") {
		t.Fatalf("started %d, tags %+v, result %q", n.starts.Load(), rec, result)
	}
	result = text(t, call(`{"text":"go research","tags":["t01","t02","t03","t04","t05","t06","t07","t08","t09","t10","t11"]}`), true)
	if !strings.Contains(result, "10") || n.starts.Load() != 1 {
		t.Fatalf("invalid tags started a conversation: %q, starts=%d", result, n.starts.Load())
	}
}

func TestConversationTagsPutPersistsDecoratesAndClears(t *testing.T) {
	st := new(platformtest.MemStore)
	s := mac(t, st, assistant.Settings{})
	path := g.Root + "/conversations/" + g.Main + "/tags"
	new(g.Trace).Edit(t, s, http.MethodPut, path, `{"tags":[" planning ","trip","trip"]}`, 200, true)
	want := []string{"planning", "trip"}
	assertDecorated := func(s *assistant.Service) {
		t.Helper()
		tags := view(t, s, "").row(t, g.Main).Tags
		if tags == nil || !slices.Equal(*tags, want) {
			t.Fatalf("decorated tags: %v", tags)
		}
	}
	assertDecorated(s)
	if rec := book(t, st)[g.Main]; rec == nil || rec.MachineID != "mac" || rec.By != "user" {
		t.Fatalf("provenance: %+v", rec)
	}
	n := g.Inventory("mac", g.Main, g.Other)
	assertDecorated(manager(st, n, n.Fleet()))
	new(g.Trace).Edit(t, s, http.MethodPut, path, `{"tags":["planning","trip"]}`, 200, false)
	new(g.Trace).Edit(t, s, http.MethodPut, path, `{"tags":[]}`, 200, true)
	if book(t, st)[g.Main] != nil || view(t, s, "").row(t, g.Main).Tags != nil {
		t.Fatal("cleared record still stored or decorated")
	}
}
func TestConversationTagsRouteGuards(t *testing.T) {
	s := mac(t, new(platformtest.MemStore), assistant.Settings{})
	for _, tc := range []struct {
		role, id, body string
		status         int
	}{
		{"answer", g.Main, `{"tags":["x"]}`, 403}, {"full", "bad!id", `{"tags":["x"]}`, 400}, {"full", g.Main, `{not json`, 400},
		{"full", g.Main, `{"tags":["` + strings.Repeat("好", convtags.TagMaxRunes+1) + `"]}`, 400}, {"full", g.Main, `{"tags":["t01","t02","t03","t04","t05","t06","t07","t08","t09","t10","t11"]}`, 400},
	} {
		r := g.HTTP(t.Context(), s, tc.role, http.MethodPut, g.Root+"/conversations/"+tc.id+"/tags", tc.body)
		if r.Code != tc.status {
			t.Errorf("%s: HTTP %d, want %d: %s", tc.id, r.Code, tc.status, r.Body)
		}
	}
}
func TestConversationTagsDeletedWithConversation(t *testing.T) {
	st := new(platformtest.MemStore)
	s := mac(t, st, assistant.Settings{})
	new(g.Trace).Edit(t, s, http.MethodPut, g.Tags, `{"tags":["trip"]}`, 200, true)
	new(g.Trace).Do(t, s, http.MethodDelete, g.Root+"/conversations/"+g.Other, `{"machine_id":"mac"}`, 200)
	if rec := book(t, st)[g.Other]; rec != nil {
		t.Fatalf("tag outlived conversation: %+v", rec)
	}
}
func TestProfileTagFilter(t *testing.T) {
	s := mac(t, new(platformtest.MemStore), assistant.Settings{})
	new(g.Trace).Edit(t, s, http.MethodPut, g.Tags, `{"tags":["trip","planning"]}`, 200, true)
	for query, want := range map[string][]string{"": {g.Main, g.Other}, "?tag=trip": {g.Other}, "?tag=missing": {}} {
		var ids []string
		for _, row := range view(t, s, query).Conversations {
			ids = append(ids, row.SessionID)
		}
		if !slices.Equal(ids, want) {
			t.Fatalf("GET %s: %v, want %v", query, ids, want)
		}
	}
}
func tool(ctx context.Context, s *assistant.Service, machine, self, name, args string) proto.ToolResult {
	return s.Tool(ctx, w.ToolCall{MachineID: machine, SessionID: self, Name: name, Arguments: json.RawMessage(args)})
}
func text(t *testing.T, res proto.ToolResult, isErr bool) string {
	t.Helper()
	if res.IsError != isErr || len(res.Content) == 0 {
		t.Fatalf("unexpected tool result: %+v", res)
	}
	return res.Content[0].Text
}
func TestConversationTagsToolAndListFilter(t *testing.T) {
	s := mac(t, new(platformtest.MemStore), assistant.Settings{})
	call := func(name, args string, refused bool) string {
		t.Helper()
		return text(t, tool(t.Context(), s, "mac", g.Main, name, args), refused)
	}
	call("conversation_tags_set", `{"id":"conv-b-0","tags":["x","y"]}`, false)
	if tags := view(t, s, "").row(t, g.Other).Tags; tags == nil || !slices.Equal(*tags, []string{"x", "y"}) {
		t.Fatalf("tool write: %v", tags)
	}
	if got := call("conversation_tags_set", `{"id":"conv-a-0001","tags":["self"]}`, false); !strings.Contains(got, "Tagged this conversation") {
		t.Fatal(got)
	}
	if got := call("conversation_tags_set", `{"id":"conv-a-0001","tags":["t01","t02","t03","t04","t05","t06","t07","t08","t09","t10","t11"]}`, true); !strings.Contains(got, "10") {
		t.Fatal(got)
	}
	if out := call("conversations_list", `{"tag":"x"}`, false); !strings.Contains(out, g.Other) || strings.Contains(out, g.Main) || !strings.Contains(out, "tags: x, y") {
		t.Fatal(out)
	}
	if out := call("conversations_list", `{"tag":"missing"}`, false); !strings.Contains(out, "No conversation matches") {
		t.Fatal(out)
	}
	if out := call("conversations_list", `{}`, false); !strings.Contains(out, g.Main) || !strings.Contains(out, "tags: self") {
		t.Fatal(out)
	}
}

const health = "sleep-000-0000"
const work = "work-0000-0000"
const tagTool = "conversation_tags_set"

func healthManager(t *testing.T, st assistant.Store, groups []w.ConversationGroup) (*assistant.Service, *g.Node) {
	t.Helper()
	n := g.Inventory("server", "main-0000-0000", work, health, "steps-000-0000")
	n.Rows[1].Title = "1105 | 研究 | 工作的事"
	n.Rows[2].Cwd, n.Rows[2].Space = "/home/u/.persona/health", "health"
	n.Rows[3].Cwd = "/home/u/.persona/health"
	g.Put(t, st, settings.ProfileKey, assistant.Settings{MachineID: "server", Main: n.Rows[0].SessionID, ConversationGroups: groups})
	return manager(st, n, nil), n
}

// The result must wait for the actual permission card, not just a call to a confirmation callback.
func pending(t *testing.T, s *assistant.Service, n *g.Node, args string) (proto.Interaction, func(bool) proto.ToolResult) {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	t.Cleanup(cancel)
	done := make(chan proto.ToolResult, 1)
	go func() { done <- tool(ctx, s, "server", health, tagTool, args) }()
	var card proto.Interaction
	for card.ID == "" {
		select {
		case ix := <-n.Cards:
			if ix.ToolName == tagTool && ix.SessionID == health {
				card = ix
			}
		case res := <-done:
			t.Fatalf("tool returned before owner answered: %+v", res)
		case <-ctx.Done():
			t.Fatal("no outbound permission card")
		}
	}
	if card.Kind != proto.IxPermission || card.Cwd != "/home/u/.persona/health" {
		t.Fatalf("wrong card: %+v", card)
	}
	return card, func(allow bool) proto.ToolResult {
		t.Helper()
		ans, _ := json.Marshal(proto.Resolution{Allow: &allow})
		if _, err := s.Action(ctx, w.Action{Op: "answer", InteractionID: card.ID, Answer: ans}); err != nil {
			t.Fatal(err)
		}
		select {
		case r := <-done:
			return r
		case <-ctx.Done():
			t.Fatal("answered tool did not finish")
		}
		return proto.ToolResult{}
	}
}
func TestConversationTagsToolSpaceIsolation(t *testing.T) {
	st := new(platformtest.MemStore)
	s, n := healthManager(t, st, nil)
	text(t, tool(t.Context(), s, "server", "main-0000-0000", tagTool, `{"id":"sleep-000-0000","tags":["x"]}`), true)
	for _, tc := range []struct {
		tag   string
		allow bool
	}{{"approved", true}, {"declined", false}} {
		card, answer := pending(t, s, n, `{"id":"work-0000-0000","tags":["`+tc.tag+`"]}`)
		if !strings.Contains(card.Summary+string(card.ToolInput), "工作的事") {
			t.Fatalf("card did not identify target: %+v", card)
		}
		if result := text(t, answer(tc.allow), !tc.allow); !tc.allow && !strings.Contains(result, "declined") {
			t.Fatal(result)
		}
	}
	text(t, tool(t.Context(), s, "server", health, tagTool, `{"id":"steps-000-0000","tags":["sleep"]}`), false)
	b := book(t, st)
	if b["steps-000-0000"] == nil || b[work] == nil || !slices.Equal(b["steps-000-0000"].Tags, []string{"sleep"}) || !slices.Equal(b[work].Tags, []string{"approved"}) {
		t.Fatalf("saved tag records: %v", b)
	}
}
func TestConversationTagsToolCommitsOnlyTheConfirmedProposal(t *testing.T) {
	const groups = `[{"tag":"planning","color":"blue"},{"tag":"trip","color":"green"}]`
	for _, name := range []string{"approved", "group changed", "tags changed", "unchanged proposal overtaken"} {
		t.Run(name, func(t *testing.T) {
			st := new(g.Store)
			s, n := healthManager(t, st, []w.ConversationGroup{{Tag: "planning", Color: "blue"}, {Tag: "trip", Color: "green"}})
			args, before := `{"id":"work-000","tags":[" planning ","trip","keep","trip"]}`, `["planning"]`
			want := []string{"trip", "keep"}
			if name == "unchanged proposal overtaken" {
				args, before = `{"id":"work-000","tags":["trip","keep"]}`, `["trip","keep"]`
			}
			path := g.Root + "/conversations/" + work + "/tags"
			new(g.Trace).Edit(t, s, http.MethodPut, path, `{"tags":`+before+`}`, 200, true)
			card, answer := pending(t, s, n, args)
			var proposal struct {
				ID   string   `json:"id"`
				Tags []string `json:"tags"`
			}
			if err := json.Unmarshal(card.ToolInput, &proposal); err != nil || proposal.ID != work || !slices.Equal(proposal.Tags, want) {
				t.Fatalf("wrong proposal %s (%v)", card.ToolInput, err)
			}
			switch name {
			case "group changed":
				new(g.Trace).Edit(t, s, http.MethodPost, g.Rename, `{"from":"trip","to":"travel","expected_conversation_groups":`+groups+`}`, 200, true)
			case "tags changed", "unchanged proposal overtaken":
				new(g.Trace).Edit(t, s, http.MethodPut, path, `{"tags":["elsewhere"]}`, 200, true)
			}
			old := g.Pair(t, st)
			res := answer(true)
			next := g.Pair(t, st)
			if old[0] != next[0] {
				t.Fatal("tag tool rewrote the profile")
			}
			if name != "approved" {
				if out := text(t, res, true); !strings.Contains(out, convtags.ErrGroupsChanged.Error()) || old[1] != next[1] {
					t.Fatalf("stale proposal: %s, revisions %d -> %d", out, old[1].Rev, next[1].Rev)
				}
				return
			}
			rec := book(t, st)[work]
			if out := text(t, res, false); !strings.Contains(out, strings.Join(proposal.Tags, ", ")) || next[1].Rev != old[1].Rev+1 || rec == nil || !slices.Equal(rec.Tags, proposal.Tags) || rec.By != "assistant" || rec.MachineID != "server" {
				t.Fatalf("approved %v: result=%s, saved=%+v", proposal.Tags, out, rec)
			}
		})
	}
}
