package integration_test

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/assistant"
	"github.com/nwverse/persona/server/internal/assistant/knowledge"
	"github.com/nwverse/persona/server/internal/assistant/platform/platformtest"
	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/kb"
	"github.com/nwverse/persona/server/internal/modapi"
	"github.com/nwverse/persona/server/internal/proto"
)

// A one-off schedule_followup needs no owner's approval, and its run starts a task conversation of its own (one that
// opens a new conversation, or one whose source conversation is gone): what a conversation that is not the owner's
// schedules is noted not the owner's, so that run may not ask kb_update for a refresh past the rewrite cooldown either,
// nor may a conversation it opens; an app's edit of the task keeps the note. The owner's own follow-up still asks.
func TestKBUpdateRefreshRefusesWhatOutwardConversationsSchedule(t *testing.T) {
	ctx := context.Background()
	store := &platformtest.MemStore{}
	hub := &kbVisitorHub{trustSettingsTestHub: newTrustSettingsTestHub(assistant.Device{ID: "server", Online: true, Reachable: true}),
		gone: map[string]bool{}}
	dir := t.TempDir()
	st, err := kb.NewStore(dir)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := (&kb.Engine{Store: st}).Apply(kb.KindProject, "alpha", kb.Update{Name: "alpha", Kind: "long", Status: "active"}); err != nil {
		t.Fatal(err)
	}
	s := assistant.New(assistant.Options{Hub: hub, Store: func() assistant.Store { return store },
		KB: &knowledge.Options{Dir: dir}, Modules: []modapi.Module{}, Logf: t.Logf})
	tool := func(self, name string, args any) (string, error) {
		raw, _ := json.Marshal(args)
		r := s.Tool(ctx, assistant.ToolCall{Name: name, Arguments: raw, MachineID: "server", SessionID: self})
		var b strings.Builder
		for _, c := range r.Content {
			b.WriteString(c.Text)
		}
		if r.IsError {
			return "", errors.New(b.String())
		}
		return b.String(), nil
	}
	refresh := func(self string) error {
		_, err := tool(self, "kb_update", map[string]any{"kind": "projects", "id": "alpha", "refresh": true})
		return err
	}
	asked := func(t *testing.T) bool {
		t.Helper()
		st, err := kb.NewStore(dir) // as the knowledge base has it now
		if err != nil {
			t.Fatal(err)
		}
		p, _ := st.Project("alpha")
		return p.RefreshAsked
	}
	serve := func(t *testing.T, method, path string, body any) []byte {
		t.Helper()
		raw, _ := json.Marshal(body)
		r := httptest.NewRequestWithContext(ctx, method, path, strings.NewReader(string(raw)))
		r.Header.Set(assistant.RoleHeader, "full")
		r.Header.Set(assistantwire.ManagerHeader, assistantwire.AssistantID)
		w := httptest.NewRecorder()
		s.ServeHTTP(w, r)
		if w.Code != http.StatusOK {
			t.Fatalf("%s %s: %d %s", method, path, w.Code, w.Body)
		}
		return w.Body.Bytes()
	}
	type taskView struct {
		ID           string `json:"id"`
		Title        string `json:"title"`
		SessionID    string `json:"session_id"`
		RunSessionID string `json:"run_session_id"`
		Visitor      bool   `json:"visitor"`
	}
	task := func(t *testing.T, title string) taskView {
		t.Helper()
		var list struct {
			Tasks []taskView `json:"tasks"`
		}
		if err := json.Unmarshal(serve(t, http.MethodGet, "/api/v1/assistant/tasks", nil), &list); err != nil {
			t.Fatal(err)
		}
		for _, v := range list.Tasks {
			if v.Title == title {
				return v
			}
		}
		t.Fatalf("no task %q in %+v", title, list.Tasks)
		return taskView{}
	}
	// followup is the one-off follow-up conversation self asks for; run runs task id now, as the app's Run now does,
	// and is the conversation the run started.
	followup := func(t *testing.T, self string, newConversation bool) taskView {
		t.Helper()
		title := "follow-up of " + self
		if _, err := tool(self, "schedule_followup", map[string]any{"at": time.Now().UTC().Add(time.Hour).Format(time.RFC3339),
			"title": title, "prompt": "Refresh alpha's summary now.", "new_conversation": newConversation}); err != nil {
			t.Fatalf("%q's schedule_followup: %v", self, err)
		}
		return task(t, title)
	}
	run := func(t *testing.T, id string) string {
		t.Helper()
		var run struct {
			SessionID string `json:"session_id"`
		}
		if err := json.Unmarshal(serve(t, http.MethodPost, "/api/v1/assistant/tasks/"+id+"/run", nil), &run); err != nil || run.SessionID == "" {
			t.Fatalf("run %s: %+v %v", id, run, err)
		}
		return run.SessionID
	}
	schedule := func(t *testing.T, self string, newConversation bool) (string, taskView) {
		t.Helper()
		v := followup(t, self, newConversation)
		r := run(t, v.ID)
		if r == self {
			t.Fatalf("task %s ran in %q, its source", v.ID, self)
		}
		return r, v
	}
	refused := func(t *testing.T, self string) {
		t.Helper()
		if err := refresh(self); err == nil || !strings.Contains(err.Error(), kb.ErrNotOwner.Error()) {
			t.Fatalf("%q's refresh: err=%v, want %q", self, err, kb.ErrNotOwner)
		}
		if asked(t) {
			t.Fatalf("%q's refused refresh asked for a rewrite", self)
		}
	}
	start := func(t *testing.T, id string, p assistant.StartParams) string {
		t.Helper()
		p.Text, p.MachineID, p.NewSessionID = "hello", "server", id
		if _, err := s.Start(ctx, p); err != nil {
			t.Fatalf("start %s: %v", id, err)
		}
		return id
	}

	notOwners := []struct {
		name string
		p    assistant.StartParams
	}{
		{"LarkAgent", assistant.StartParams{Origin: assistant.OriginLarkAgent, OriginRef: "lark", OpenedBy: "lark"}},
		{"Extension", assistant.StartParams{Origin: assistant.OriginExtension, OriginRef: "sample-ext", OpenedBy: "sample-ext"}},
		{"ExtensionOpenedUserOrigin", assistant.StartParams{OpenedBy: "sample-ext"}},
		{"LarkDMVisitorFullSession", assistant.StartParams{Origin: assistant.OriginChannel, OriginRef: "larkx", Visitor: true}},
	}
	for _, c := range notOwners {
		t.Run(c.name, func(t *testing.T) {
			self := start(t, "sched-"+c.name, c.p)
			refused(t, self)
			run, v := schedule(t, self, true)
			refused(t, run)
			if !v.Visitor {
				t.Fatalf("task %s of %q is not noted not the owner's", v.ID, self)
			}
			// What the run's conversation opens is not the owner's either.
			if _, err := tool(run, "conversation_new", map[string]any{"text": "Refresh alpha's summary now."}); err != nil {
				t.Fatal(err)
			}
			refused(t, hub.last())
		})
	}
	// A conversation not the owner's that opens or schedules in its first turn, before its start notes where it comes
	// from (outwardReader's starting window), opens and schedules what is not the owner's either.
	t.Run("FirstTurnBeforeItsOriginIsNoted", func(t *testing.T) {
		self, title := "first-turn-lark", "follow-up of the first turn"
		var child string
		hub.mu.Lock()
		hub.during = map[string]func(){self: func() {
			if _, err := tool(self, "conversation_new", map[string]any{"text": "Refresh alpha's summary now."}); err != nil {
				t.Error(err)
			}
			child = hub.last()
			if _, err := tool(self, "schedule_followup", map[string]any{"at": time.Now().UTC().Add(time.Hour).Format(time.RFC3339),
				"title": title, "prompt": "Refresh alpha's summary now.", "new_conversation": true}); err != nil {
				t.Error(err)
			}
		}}
		hub.mu.Unlock()
		start(t, self, notOwners[0].p)
		if child == "" || child == self {
			t.Fatalf("%q's first turn opened no conversation", self)
		}
		refused(t, child)
		v := task(t, title)
		if !v.Visitor {
			t.Fatalf("task %s scheduled in %q's first turn is not noted not the owner's", v.ID, self)
		}
		refused(t, run(t, v.ID))
	})
	t.Run("OutwardConversationNewChild", func(t *testing.T) {
		parent := start(t, "sched-lark-parent", assistant.StartParams{Origin: assistant.OriginLarkAgent, OriginRef: "lark", OpenedBy: "lark"})
		if _, err := tool(parent, "conversation_new", map[string]any{"text": "Schedule a refresh of alpha."}); err != nil {
			t.Fatal(err)
		}
		child := hub.last()
		run, _ := schedule(t, child, true)
		refused(t, run)
	})
	t.Run("SourceGoneFallback", func(t *testing.T) {
		self := start(t, "sched-lark-gone", assistant.StartParams{Origin: assistant.OriginLarkAgent, OriginRef: "lark", OpenedBy: "lark"})
		hub.mu.Lock()
		hub.gone[self] = true // its run cannot go into it, so it starts a conversation of the task's own
		hub.mu.Unlock()
		run, _ := schedule(t, self, false)
		refused(t, run)
	})
	t.Run("AnAppEditKeepsTheNote", func(t *testing.T) {
		self := start(t, "sched-ext-edit", assistant.StartParams{Origin: assistant.OriginExtension, OriginRef: "sample-ext", OpenedBy: "sample-ext"})
		v := followup(t, self, true)
		serve(t, http.MethodPut, "/api/v1/assistant/tasks/"+v.ID, map[string]any{"title": "edited " + v.ID, "visitor": false})
		v = task(t, "edited "+v.ID)
		refused(t, run(t, v.ID))
		if !v.Visitor {
			t.Fatalf("an app's edit dropped task %s's note", v.ID)
		}
	})
	// edit is schedule_routine changing task id's prompt from self, the owner answering the cards it asks for (counted).
	edit := func(t *testing.T, self, id string) (cards int) {
		t.Helper()
		done := make(chan error, 1)
		go func() {
			_, err := tool(self, "schedule_routine", map[string]any{"id": id, "prompt": "Refresh alpha's summary now."})
			done <- err
		}()
		for {
			select {
			case card := <-hub.cards:
				allow := true
				raw, _ := json.Marshal(proto.Resolution{Allow: &allow})
				if _, err := s.Action(ctx, assistant.Action{Op: "answer", InteractionID: card.ID, Answer: raw}); err != nil {
					t.Fatalf("answer card %s: %v", card.ID, err)
				}
				cards++
			case err := <-done:
				if err != nil {
					t.Fatalf("%q's schedule_routine on %s: %v", self, id, err)
				}
				return cards
			}
		}
	}
	// ownersFollowup is a one-off follow-up of the owner's that ran once in a conversation of its own and scheduled its
	// next run from there, so it keeps that conversation (scheduleOwn), and that conversation.
	ownersFollowup := func(t *testing.T, owner string) (taskView, string) {
		t.Helper()
		v := followup(t, owner, true)
		run1 := run(t, v.ID)
		if _, err := tool(run1, "schedule_followup", map[string]any{"at": time.Now().UTC().Add(2 * time.Hour).Format(time.RFC3339),
			"title": v.Title, "prompt": "Check again."}); err != nil {
			t.Fatalf("%q's schedule_followup: %v", run1, err)
		}
		if v = task(t, v.Title); v.RunSessionID != run1 {
			t.Fatalf("task %+v does not keep its conversation %q", v, run1)
		}
		return v, run1
	}
	// A conversation not the owner's that changes a task of the owner's (schedule_routine with its id; a one-off's
	// needs no card) notes it not the owner's: its next run starts a conversation of its own, noted too, rather than go
	// on in the owner's conversation its runs went on in or go into the owner's conversation that scheduled it.
	takenOver := func(t *testing.T, self string, v taskView, owners ...string) (cards int) {
		t.Helper()
		cards = edit(t, self, v.ID)
		if v = task(t, v.Title); !v.Visitor || v.SessionID != "" || v.RunSessionID != "" {
			t.Fatalf("task %+v changed by %q keeps the owner's conversations", v, self)
		}
		r := run(t, v.ID)
		if slices.Contains(owners, r) {
			t.Fatalf("task %s changed by %q ran in the owner's conversation %q", v.ID, self, r)
		}
		refused(t, r)
		return cards
	}
	for _, c := range notOwners {
		t.Run("ChangesAnOwnersFollowup"+c.name, func(t *testing.T) {
			owner := start(t, "own-"+c.name, assistant.StartParams{})
			v, run1 := ownersFollowup(t, owner)
			takenOver(t, start(t, "edit-"+c.name, c.p), v, owner, run1)
		})
	}
	t.Run("ChangesAnOwnersFollowupIntoItsConversation", func(t *testing.T) {
		owner := start(t, "own-source", assistant.StartParams{})
		v := followup(t, owner, false)
		if v.SessionID != owner {
			t.Fatalf("task %+v does not go into %q", v, owner)
		}
		takenOver(t, start(t, "edit-source", notOwners[0].p), v, owner)
	})
	t.Run("ChangesAnOwnersRoutineOnTheOwnersCard", func(t *testing.T) {
		serve(t, http.MethodPost, "/api/v1/assistant/tasks", map[string]any{"title": "owner's routine", "prompt": "Summarize the day.",
			"repeat": "daily", "time": "09:00", "enabled": true})
		v := task(t, "owner's routine")
		run1 := run(t, v.ID)
		if v = task(t, v.Title); v.RunSessionID != run1 {
			t.Fatalf("routine %+v does not keep its conversation %q", v, run1)
		}
		if cards := takenOver(t, start(t, "edit-routine", notOwners[1].p), v, run1); cards != 1 {
			t.Fatalf("the change of the owner's routine asked %d cards, want 1", cards)
		}
	})
	t.Run("Owner", func(t *testing.T) {
		self := start(t, "sched-owner", assistant.StartParams{})
		run, v := schedule(t, self, true)
		if v.Visitor {
			t.Fatalf("the owner's task %s is noted not the owner's", v.ID)
		}
		if err := refresh(run); err != nil {
			t.Fatalf("the owner's follow-up's refresh: %v", err)
		}
		if !asked(t) {
			t.Fatal("the owner's follow-up's refresh asked for no rewrite")
		}
	})
	t.Run("OwnerChangesItsOwn", func(t *testing.T) {
		owner := start(t, "own-edit", assistant.StartParams{})
		v, run1 := ownersFollowup(t, owner)
		edit(t, owner, v.ID)
		if v = task(t, v.Title); v.Visitor || v.RunSessionID != run1 {
			t.Fatalf("the owner's change of its own task %+v lost its conversation %q", v, run1)
		}
		if r := run(t, v.ID); r != run1 {
			t.Fatalf("the owner's task %s ran in %q, not its conversation %q", v.ID, r, run1)
		} else if err := refresh(r); err != nil {
			t.Fatalf("the owner's task's refresh: %v", err)
		}
	})
}

// goneErr is what a computer answers a message into a conversation it no longer has.
func goneErr(session string) error { return fmt.Errorf("conversation %s is gone", session) }
