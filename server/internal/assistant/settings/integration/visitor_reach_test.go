package integration_test

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/nwverse/persona/server/internal/assistant"
	"github.com/nwverse/persona/server/internal/assistant/models"
	"github.com/nwverse/persona/server/internal/assistant/platform/platformtest"
	"github.com/nwverse/persona/server/internal/assistant/settings"
	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/db"
	"github.com/nwverse/persona/server/internal/proto"
)

// announcing is the fleet's devices whose nodes announce every capability (side chats, the hub's start ids).
type announcing struct{ *fleetTestDevices }

func (announcing) NodeAnnounced(string, string) bool { return true }

// custodyDown is a database whose custody records cannot be read while down is set.
type custodyDown struct {
	*db.DB
	down atomic.Bool
}

func (s *custodyDown) Custody(ctx context.Context, machine, session string) (*db.CustodyRow, error) {
	if s.down.Load() {
		return nil, errors.New("custody cannot be read")
	}
	return s.DB.Custody(ctx, machine, session)
}

// request is the status and body of the owner's app's request (a full device's).
func (w *visitorWorld) request(method, path, body string) (int, string) {
	r := httptest.NewRequestWithContext(w.t.Context(), method, path, strings.NewReader(body))
	r.Header.Set(assistant.RoleHeader, "full")
	r.Header.Set(assistantwire.ManagerHeader, assistantwire.AssistantID)
	rec := httptest.NewRecorder()
	w.s.ServeHTTP(rec, r)
	return rec.Code, rec.Body.String()
}

// ranMail says whether c's mail_list ran, as the owner's does.
func ranMail(c platformtest.VisitorConversation) bool {
	out, refused := c.Call("mail_list", `{}`)
	return !refused && strings.Contains(out, "MAIL-PRIVATE")
}

// labs turns on what the owner's app forks with: checkpoint rewind and the collaboration roles (@review on Claude,
// @fast on Codex); the hub reads them as it starts.
func (w *visitorWorld) labs() {
	ctx := w.t.Context()
	var cfg assistant.Settings
	_, err := w.db.Setting(ctx, settings.ProfileKey, &cfg)
	must(w.t, err)
	on := true
	cfg.CollaborationRoles, cfg.WorkspaceCheckpointRewind = &on, &on
	must(w.t, w.db.PutSetting(ctx, settings.ProfileKey, cfg))
	roles := map[string]assistantwire.ModelTier{"review": {Launcher: "claude", DisplayName: "Reviewer"}, "fast": {Launcher: "codex", DisplayName: "Fast Fixer"}}
	must(w.t, w.db.PutSetting(ctx, models.ModelProfilesKey, models.ModelProfiles{Revision: 1, Profiles: []assistantwire.ModelProfile{{ID: "test", Name: "Test", Tiers: roles}}}))
	must(w.t, w.db.PutSetting(ctx, models.ModelProfileStateKey, models.ModelProfileState{Active: "test"}))
}

// A visitor's start that a computer answers under an id the hub already knows (the owner's Agent, main conversation or
// own conversation, a guest's, one of the visitor's own) is refused: nothing is kept as the visitor's, nothing is
// stopped, the visitor is handed no id and no to-do of theirs is bound to it, and the owner keeps every tool of theirs
// on it, also after a restart. So is one under an id whose record cannot be read. One under an id nothing knows is
// still kept as theirs (TestVisitorStartsRunOnlyUnderTheHubsID).
func TestVisitorStartsAnsweredUnderAKnownIDAreRefused(t *testing.T) {
	w := newVisitorWorld(t)
	ctx := t.Context()
	custody := &custodyDown{DB: w.db}
	w.restart(custody)
	full := w.on("full session", w.full, true)
	book := func() map[string]string {
		var b map[string]string
		_, err := w.db.Setting(ctx, "assistant.larkx_dm_visitor_starts", &b)
		must(t, err)
		return b
	}
	answering := func(id string) {
		w.hub.vmu.Lock()
		defer w.hub.vmu.Unlock()
		w.hub.pick = nil
		if id != "" {
			w.hub.pick = func(string) string { return id }
		}
	}
	bound := func(id string) int { // to the visitor's to-dos
		agents, err := w.db.ListAllTodoAgents(ctx)
		must(t, err)
		todos, err := w.db.ListTodos(ctx)
		must(t, err)
		n := 0
		for _, a := range agents {
			if a.SessionID == id && slices.ContainsFunc(todos, func(r db.TodoRow) bool { return r.ID == a.TodoID && r.Origin == w.full }) {
				n++
			}
		}
		return n
	}
	owners := []struct {
		id        string
		assistant bool
	}{{w.ownAgent, false}, {"owner-main", true}, {w.chat, true}}
	for _, c := range []struct{ name, tool, id string }{
		{"the owner's Agent", "agent_start", w.ownAgent},
		{"the owner's main conversation", "agent_start", "owner-main"},
		{"the owner's own conversation", "conversation_new", w.chat},
		{"a guest's conversation", "conversation_new", w.readOnly},
		{"an Agent of the visitor's own", "agent_start", w.agent},
		{"an id whose record cannot be read", "agent_start", "picked-untold"},
	} {
		before, boundBefore := book()[c.id], bound(c.id)
		answering(c.id)
		if c.id == "picked-untold" {
			w.hub.on(func(string, string) { custody.down.Store(true) }, nil)
		}
		args := `{"text":"look into it"}`
		if c.tool == "agent_start" {
			args = `{"machine":"server","cwd":"/home/u/work/collide","prompt":"build it"}`
		}
		out, refused := full.Call(c.tool, args)
		w.hub.on(nil, nil)
		custody.down.Store(false)
		answering("")
		w.hub.vmu.Lock()
		stopped := slices.Clone(w.hub.stopped)
		w.hub.vmu.Unlock()
		if !refused || strings.Contains(out, c.id) || book()[c.id] != before || slices.Contains(stopped, c.id) || bound(c.id) != boundBefore {
			t.Errorf("a visitor's %s answered under %s (%s): refused %v, kept %q (was %q), stopped %v, bound to %d of their to-dos (was %d): %s",
				c.tool, c.name, c.id, refused, book()[c.id], before, stopped, bound(c.id), boundBefore, out)
		}
		for _, o := range owners {
			if !ranMail(w.on("owner", o.id, o.assistant)) {
				t.Errorf("after an answer under %s, the owner's %s lost mail_list", c.name, o.id)
			}
		}
	}
	w.restart(w.db)
	for _, o := range owners {
		if !ranMail(w.on("owner after a restart", o.id, o.assistant)) {
			t.Errorf("the owner's %s lost mail_list after a restart", o.id)
		}
	}
	if c := w.on("the guest", w.readOnly, true); !refusedMail(w, c) {
		t.Errorf("%s %s ran mail_list", c.Who, w.readOnly)
	}
}

// A session in a private-DM visitor's tree (their full session, what it opened, their Agent), or one whose tree cannot
// be told, is not forked from a checkpoint: 409 visitor_session, with nothing asked of its computer and nothing
// started, on any role. The owner's own Agent forks as on main, on Claude or a role's Codex, the candidate theirs.
func TestVisitorSessionsAreNotForked(t *testing.T) {
	w := newVisitorWorld(t)
	w.labs()
	forks := atomic.Int32{}
	w.hub.node(assistantwire.DeviceCheckpointList, func(map[string]any) (any, error) {
		return map[string]any{"checkpoints": []assistantwire.CheckpointTurn{{Turn: 1, Hash: "abc1234", CreatedAt: w.at}}}, nil
	})
	w.hub.node(assistantwire.DeviceCheckpointFork, func(map[string]any) (any, error) {
		n := forks.Add(1)
		return assistantwire.CheckpointForkNodeResult{Path: "/home/u/work/fork-" + string(rune('0'+n)), Branch: "fork/" + string(rune('0'+n)),
			Root: "/home/u/work", Hash: "abc1234"}, nil
	})
	w.restart(w.db)
	fork := func(session, body string) (int, string) {
		return w.request(http.MethodPost, "/api/v1/sessions/server/"+session+"/checkpoints/fork", body)
	}
	refused := func(t *testing.T, session string) {
		t.Helper()
		starts, forked := len(w.hub.agentStarts()), forks.Load()
		for _, body := range []string{`{"turn":1}`, `{"turn":1,"role":"@review"}`, `{"turn":1,"role":"@fast"}`} {
			if code, out := fork(session, body); code != http.StatusConflict || !strings.Contains(out, "visitor_session") {
				t.Errorf("fork of %s with %s: %d %s", session, body, code, out)
			}
		}
		if len(w.hub.agentStarts()) != starts || forks.Load() != forked {
			t.Errorf("a fork of %s asked its computer: %d starts, %d forks", session, len(w.hub.agentStarts())-starts, forks.Load()-forked)
		}
	}
	t.Run("a visitor's", func(t *testing.T) {
		for _, session := range []string{w.agent, w.full, w.child} {
			refused(t, session)
		}
	})
	t.Run("whose cannot be told", func(t *testing.T) {
		origins := &toggled{DB: w.db, keys: []string{"assistant.origins"}}
		origins.down.Store(true)
		w.restart(origins)
		refused(t, w.ownAgent)
		w.restart(w.db)
	})
	t.Run("the owner's", func(t *testing.T) {
		for _, body := range []string{`{"turn":1}`, `{"turn":1,"role":"@fast"}`} {
			code, out := fork(w.ownAgent, body)
			var res assistantwire.CheckpointForkResponse
			if err := json.Unmarshal([]byte(out), &res); code != http.StatusOK || err != nil || res.Session.SessionID == "" {
				t.Fatalf("the owner's fork with %s: %d %s", body, code, out)
			}
			if c := w.on("the owner's candidate", res.Session.SessionID, false); !ranMail(c) {
				t.Errorf("the owner's candidate %s (%s) has no mail_list", res.Session.SessionID, body)
			}
		}
	})
}

// No side chat opens beside a private-DM visitor's conversation (their full session, one it opened): it would read
// the owner's context, and its promotion would make it the owner's. 409 aside_unsupported, nothing asked of the
// computer. A side chat of one opened before this is followed back to it: its context leaves out the owner's own life,
// it has none of the owner's tools, and it is not promoted, also after a restart. The owner's own side chat opens,
// reads and is promoted as on main.
func TestVisitorConversationsHaveNoSideChats(t *testing.T) {
	w := newVisitorWorld(t)
	ctx := t.Context()
	w.devices = func() assistant.Devices { return announcing{&fleetTestDevices{hub: w.hub.fleetTestHub}} }
	asides, promotions := atomic.Int32{}, atomic.Int32{}
	w.hub.node("assistant.aside", func(p map[string]any) (any, error) {
		asides.Add(1)
		side, _ := p["new_session_id"].(string)
		w.hub.list("server", proto.Session{SessionID: side, MachineID: "server", Cwd: "/home/u/.persona/assistant", Assistant: true, Status: proto.StatusIdle, UpdatedAt: w.at})
		return map[string]any{"session_id": side, "agent": "claude", "launcher": "claude", "cwd": "/home/u/.persona/assistant"}, nil
	})
	w.hub.node("assistant.aside_promote", func(p map[string]any) (any, error) {
		promotions.Add(1)
		return map[string]any{"session_id": p["session_id"]}, nil
	})
	must(t, w.db.CreateTodo(ctx, db.TodoRow{ID: "todo_personal", Title: "PERSONAL-TODO-PRIVATE", ItemType: db.ItemTypePersonal, CreatedAt: w.at, UpdatedAt: w.at}))
	// A side chat of the visitor's full session the hub opened before it refused them.
	var origins map[string]map[string]any
	_, err := w.db.Setting(ctx, "assistant.origins", &origins)
	must(t, err)
	origins["aside-old"] = map[string]any{"machine_id": "server", "origin": assistant.OriginAside, "ref": w.full, "by": "start", "at": w.at}
	must(t, w.db.PutSetting(ctx, "assistant.origins", origins))
	w.hub.list("server", proto.Session{SessionID: "aside-old", MachineID: "server", Cwd: "/home/u/.persona/assistant", Assistant: true, Status: proto.StatusIdle, UpdatedAt: w.at})
	w.restart(w.db)
	private := func(text string) bool {
		return slices.ContainsFunc([]string{"PERSONAL-TODO-PRIVATE", "OWNER-NOTES-PRIVATE", "LARK-UNREAD-PRIVATE", "CAL-PRIVATE"}, func(m string) bool {
			return strings.Contains(text, m)
		})
	}
	for _, id := range []string{w.full, w.child} {
		if code, out := w.request(http.MethodPost, "/api/v1/assistant/conversations/"+id+"/aside", `{"text":"what did they ask?"}`); code != http.StatusConflict ||
			!strings.Contains(out, "aside_unsupported") {
			t.Errorf("a side chat of the visitor's %s: %d %s", id, code, out)
		}
	}
	if asides.Load() != 0 {
		t.Errorf("a visitor's side chat asked the computer %d times", asides.Load())
	}
	old := func(when string) {
		if got := w.context("aside-old"); private(got) {
			t.Errorf("%s, the old side chat's context has the owner's own life:\n%s", when, got)
		}
		if c := w.on("the old side chat "+when, "aside-old", true); !refusedMail(w, c) {
			t.Errorf("%s ran mail_list", c.Who)
		}
		if code, out := w.request(http.MethodPost, "/api/v1/assistant/conversations/aside-old/aside/promote", `{}`); code != http.StatusConflict ||
			!strings.Contains(out, "aside_unsupported") || promotions.Load() != 0 {
			t.Errorf("%s, the old side chat was promoted: %d %s", when, code, out)
		}
	}
	old("now")
	w.restart(w.db)
	old("after a restart")

	code, out := w.request(http.MethodPost, "/api/v1/assistant/conversations/owner-main/aside", `{"text":"what is next?"}`)
	var side struct {
		SessionID string `json:"session_id"`
	}
	if err := json.Unmarshal([]byte(out), &side); code != http.StatusOK || err != nil || side.SessionID == "" {
		t.Fatalf("the owner's side chat: %d %s", code, out)
	}
	if got := w.context(side.SessionID); !private(got) {
		t.Errorf("the owner's side chat's context lost the owner's own life:\n%s", got)
	}
	if code, out := w.request(http.MethodPost, "/api/v1/assistant/conversations/"+side.SessionID+"/aside/promote", `{}`); code != http.StatusOK {
		t.Fatalf("the owner's promotion: %d %s", code, out)
	}
	if !ranMail(w.on("the owner's promoted side chat", side.SessionID, true)) {
		t.Errorf("the owner's promoted side chat %s has no mail_list", side.SessionID)
	}
}

// A runtime that picks its own session id answers a visitor's start under it, its computer listing the new session
// (and the hub noting what it can of it) before it answers: an Agent their full session starts, and a conversation it
// opens. The session is the start's own, not one the hub knew before the start was sent, so it is kept as the
// visitor's and handed to them, closed to the owner's tools now and after a restart with its to-do done and its custody
// unwritten. The owner's own sessions keep theirs.
func TestVisitorStartsListedBeforeTheyAnswerAreTheirs(t *testing.T) {
	w := newVisitorWorld(t)
	ctx := t.Context()
	w.restart(noCustody{w.db})
	full := w.on("full session", w.full, true)
	w.picking(true)
	w.hub.vmu.Lock()
	w.hub.early = true
	w.hub.vmu.Unlock()
	made := map[string]bool{} // the session each start made, by whether it is a conversation
	for _, c := range []struct{ tool, args string }{
		{"agent_start", `{"machine":"server","cwd":"/home/u/work/listed-first","prompt":"build it"}`},
		{"conversation_new", `{"text":"look into it"}`},
	} {
		out, refused := full.Call(c.tool, c.args)
		id := w.hub.last("server")
		if made[id] = c.tool == "conversation_new"; refused || !strings.HasPrefix(id, "picked-") || !strings.Contains(out, id) {
			t.Errorf("a visitor's %s its computer answered under %s, listed first: refused %v: %s", c.tool, id, refused, out)
		}
	}
	w.hub.vmu.Lock()
	w.hub.early = false
	w.hub.vmu.Unlock()
	w.picking(false)
	var book map[string]string
	_, err := w.db.Setting(ctx, "assistant.larkx_dm_visitor_starts", &book)
	must(t, err)
	closed := func(when string) {
		for id, assistant := range made {
			if c := w.on("what the start made "+when, id, assistant); book[id] != w.full || !refusedMail(w, c) {
				t.Errorf("%s %s (kept as %q) ran mail_list, or is not the visitor's", c.Who, id, book[id])
			}
		}
	}
	closed("now")
	w.closeTodos(w.full)
	w.restart(w.db)
	closed("after a restart")
	for _, o := range []struct {
		id        string
		assistant bool
	}{{w.ownAgent, false}, {"owner-main", true}, {w.chat, true}} {
		if !ranMail(w.on("owner", o.id, o.assistant)) {
			t.Errorf("the owner's %s lost mail_list", o.id)
		}
	}
}
