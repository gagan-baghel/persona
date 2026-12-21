package progress_test

import (
	"cmp"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"
	"time"

	"github.com/nwverse/persona/sdk/go/wire"
	"github.com/nwverse/persona/server/internal/ai"
	"github.com/nwverse/persona/server/internal/assistant/ownerwords"
	"github.com/nwverse/persona/server/internal/assistant/ownerwords/ownerwordstest"
	"github.com/nwverse/persona/server/internal/assistant/ownerwords/progress"
	"github.com/nwverse/persona/server/internal/assistant/ownerwords/progress/progresstest"
	"github.com/nwverse/persona/server/internal/assistant/ownerwords/triage"
	"github.com/nwverse/persona/server/internal/assistant/platform/platformtest"
	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/chatsearch/searchtext"
	"github.com/nwverse/persona/server/internal/db"
	"github.com/nwverse/persona/server/internal/modapi"
	"github.com/nwverse/persona/server/internal/prompts"
	"github.com/nwverse/persona/server/internal/proto"
	"github.com/nwverse/persona/server/internal/wireids"
)

// world is a progress over fakes: the database, the host, the owner's computer with its sessions and their items, and
// a reading model that answers what reading says (nil: none set up).
type world struct {
	t      *testing.T
	st     *ownerwordstest.Store
	base   *platformtest.FakeBase
	host   *progresstest.Host
	p      *progress.Progress
	triage *triage.Triage
	mu     sync.Mutex
	items  map[string][]proto.Item // session → its transcript
	reads  []map[string]any        // the session.items calls, as asked
	shown  []prompts.OwnerWordsProgressReadInput
	cancel context.CancelFunc
}

var t0 = time.Date(2026, 12, 4, 9, 0, 0, 0, time.UTC)

func newWorld(t *testing.T) *world {
	t.Helper()
	w := &world{t: t, st: &ownerwordstest.Store{}, base: platformtest.NewBase(t), items: map[string][]proto.Item{}}
	w.base.SetHello(assistantwire.Hello{Locale: "en"})
	w.host = progresstest.New(w.base, w.st)
	w.triage = triage.New(w.host, w.host)
	w.p = progress.New(w.host, w.triage)
	w.base.HandleCalls(func(_ context.Context, _, method string, params any) (any, error) {
		if method != assistantwire.DeviceSessionItems {
			return nil, fmt.Errorf("unexpected call %s", method)
		}
		raw, _ := json.Marshal(params)
		var p map[string]any
		_ = json.Unmarshal(raw, &p)
		w.mu.Lock()
		defer w.mu.Unlock()
		w.reads = append(w.reads, p)
		all := w.items[p["session_id"].(string)]
		var out []proto.Item
		if after, ok := p["after_seq"].(float64); ok {
			for _, it := range all {
				if it.Seq > int(after) {
					out = append(out, it)
				}
			}
		} else {
			out = all // the last turns: all of a short transcript
		}
		return map[string]any{"items": out}, nil
	})
	return w
}

// run runs the progress's loop until the test ends, with away hours as the module's threshold.
func (w *world) run(away time.Duration) {
	ctx, cancel := context.WithCancel(w.t.Context())
	w.cancel = cancel
	done := make(chan struct{})
	go func() {
		defer close(done)
		_ = w.p.Run(ctx, func(json.RawMessage) time.Duration { return away })
	}()
	w.t.Cleanup(func() { cancel(); <-done })
	w.waitFor("the loop runs", func() bool { return progress.Running(w.p) })
}

// waitFor waits until ok holds.
func (w *world) waitFor(what string, ok func() bool) {
	w.t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	tk := time.NewTicker(5 * time.Millisecond)
	defer tk.Stop()
	for !ok() {
		if time.Now().After(deadline) {
			w.t.Fatalf("timed out waiting: %s", what)
		}
		<-tk.C
	}
}

// task adds an open task with sessions (machine mac-1) and lines of the owner's on it, the newest last.
func (w *world) task(id, title string, sessions []string, lines ...string) []int64 {
	t := db.TriageTask{ID: id, Title: title, UpdatedAt: t0}
	for _, s := range sessions {
		t.Sessions = append(t.Sessions, db.TriageTaskSession{MachineID: "mac-1", SessionID: s, Title: s + " tab", Dir: "/work/" + s})
	}
	w.st.Tasks = append(w.st.Tasks, t)
	var ids []int64
	for i, text := range lines {
		session := "chat"
		if len(sessions) > 0 {
			session = sessions[0]
		}
		at := time.Now().UTC().Add(-time.Hour + time.Duration(i)*time.Minute)
		id := w.st.Put(db.OwnerUtteranceRow{At: at, Channel: db.UtteranceChannelTerminal, MachineID: "mac-1", SessionID: session,
			ItemID: fmt.Sprintf("%s-%d", id, i), Text: text, Source: db.UtteranceSourceOwnerTyped})
		w.st.Link(id, t.ID, false, at)
		ids = append(ids, id)
	}
	return ids
}

// view gives task id the to-do view the To-dos list has in section (#23246): its phase as the list pairs them, ready for
// just_finished (finished work nobody ticked).
func (w *world) view(id string, section assistantwire.TodoListSection) {
	phase := map[assistantwire.TodoListSection]assistantwire.TodoPhase{assistantwire.TodoListSectionCanWait: assistantwire.TodoPhaseNeedsYou,
		assistantwire.TodoListSectionJustFinished: assistantwire.TodoPhaseReady}[section]
	w.host.SetView(id, cmp.Or(phase, assistantwire.TodoPhase(section)), section)
}

// sessions lists the sessions on mac-1, each updated now.
func (w *world) sessions(ids ...string) {
	var list []proto.Session
	for i, id := range ids {
		list = append(list, proto.Session{MachineID: "mac-1", SessionID: id, Rev: int64(100 + i), UpdatedAt: time.Now().UTC(), Status: "idle"})
	}
	w.base.SetSessions("mac-1", list...)
}

// transcript gives session the owner's line item (by its item id) and the Agent's answer.
func (w *world) transcript(session string, items ...proto.Item) {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.items[session] = items
}

// readingModel is the reading model as a Messages API that answers each read with answer, keeping what it was shown.
func (w *world) readingModel(answer string) {
	srv := httptest.NewServer(http.HandlerFunc(func(rw http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost || r.URL.Path != "/v1/messages" {
			http.NotFound(rw, r)
			return
		}
		var req struct {
			Messages []struct {
				Content string `json:"content"`
			} `json:"messages"`
		}
		_ = json.NewDecoder(r.Body).Decode(&req)
		var in prompts.OwnerWordsProgressReadInput
		if len(req.Messages) == 1 {
			_ = json.Unmarshal([]byte(req.Messages[0].Content), &in)
		}
		w.mu.Lock()
		w.shown = append(w.shown, in)
		w.mu.Unlock()
		text, _ := json.Marshal(answer)
		rw.Header().Set("Content-Type", "application/json")
		fmt.Fprintf(rw, `{"model":"reader-model","stop_reason":"end_turn","usage":{"input_tokens":10,"output_tokens":10},"content":[{"type":"text","text":%s}]}`, text)
	}))
	w.t.Cleanup(srv.Close)
	w.host.ReadModel = ai.New(ai.Config{BaseURL: srv.URL, APIKey: "example-key", Model: "reader-model"})
}

// started waits for the run's conversation and is it.
func (w *world) started() progresstest.Started {
	w.t.Helper()
	w.waitFor("the run's conversation", func() bool { return len(w.host.Conversations()) > 0 })
	return w.host.Conversations()[len(w.host.Conversations())-1]
}

// call is a tool call from the run's conversation s.
func call(s progresstest.Started) modapi.ToolCall {
	return modapi.ToolCall{Machine: wireids.MachineID(s.Machine), Session: wireids.SessionID(s.Conversation)}
}

// card is the newest drawing of the run's card.
func (w *world) card() wire.View {
	w.t.Helper()
	ids := w.host.Cards()
	if len(ids) == 0 {
		w.t.Fatal("no card")
	}
	c, _ := w.host.Card(ids[len(ids)-1])
	return c.Views[len(c.Views)-1]
}

// sectionKeys are a card's first page's sections, by key.
func sectionKeys(v wire.View) []string {
	var out []string
	for _, s := range v.Sections {
		out = append(out, s.Key)
	}
	return out
}

// The brief a run starts its conversation with carries a Persona message source: the chat search index leaves it out,
// so the queue of the owner's words never takes it for theirs, however it is read.
func TestTheBriefIsNeverTheOwnersWords(t *testing.T) {
	w := newWorld(t)
	w.task("todo_login", "Fix the login page", []string{"agent-1"}, "please fix the redirect")
	w.sessions("agent-1")
	w.run(2 * time.Hour)
	if _, err := w.p.Start(t.Context(), nil); err != nil {
		t.Fatal(err)
	}
	s := w.started()
	if s.Source == nil || s.Source.Kind != proto.SourceOwnerWordsProgress {
		t.Fatalf("the brief's source: %+v", s.Source)
	}
	// The root starts the conversation with prompts.MessageSourceText(text, source) (startConversation); the node keeps
	// that text as the conversation's first user line, with or without an id of its own.
	text := prompts.MessageSourceText(s.Text, s.Source)
	for _, it := range []proto.Item{
		{ID: "i1", Seq: 1, Role: "user", Kind: proto.KindText, Text: text, TS: time.Now().UTC()},
		{ID: "i2", Seq: 2, Role: "user", Kind: proto.KindText, Text: text, TS: time.Now().UTC(), ClientMsgID: "c1"},
		{ID: "i3", Seq: 3, Role: "user", Kind: proto.KindText, Text: "<persona-context>\nsnapshot\n</persona-context>\n" + text, TS: time.Now().UTC()},
	} {
		if src := prompts.DeliveredSource(it.Text); src == nil || src.Kind != proto.SourceOwnerWordsProgress {
			t.Errorf("%s: the text's source is %+v", it.ID, src)
		}
		if src := prompts.ItemSource(it); it.ClientMsgID == "" && (src == nil || src.Kind != proto.SourceOwnerWordsProgress) {
			t.Errorf("%s: the item's source is %+v", it.ID, src)
		}
		if got, ok := searchtext.IndexText(it); ok {
			t.Errorf("%s: the chat search index keeps the brief: %q", it.ID, got)
		}
		queue := &ownerwordstest.Store{}
		words := ownerwords.New(ownerwordstest.Host{Database: queue})
		var rows []db.SearchItemRow
		if body, ok := searchtext.IndexText(it); ok {
			rows = append(rows, db.SearchItemRow{Seq: it.Seq, ItemID: it.ID, Role: it.Role, TS: it.TS, Body: body})
		}
		words.ConversationLines(t.Context(), proto.Session{MachineID: s.Machine, SessionID: s.Conversation},
			func() string { return s.Title }, rows, []proto.Item{it}, time.Now().Add(-time.Hour))
		if got := queue.Rows(); len(got) != 0 {
			t.Errorf("%s: the queue keeps the brief as the owner's words: %+v", it.ID, got)
		}
	}
	// What the brief would be without its source is an ordinary user line the index keeps: the source is what keeps it out.
	if _, ok := searchtext.IndexText(proto.Item{Role: "user", Kind: proto.KindText, Text: s.Text, ClientMsgID: "c2"}); !ok {
		t.Error("without its source the brief should read as a user line; the test would prove nothing")
	}
}
