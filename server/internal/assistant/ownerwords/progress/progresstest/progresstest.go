// Package progresstest is a fake host for the progress conversation (package progress), for tests: the triage's fake
// host (ownerwordstest.TriageHost) with an in-memory main chat, run conversations, live cards and Task Kernel, and a
// state note that lasts.
//
//persona:layer testkit
package progresstest

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"sync"

	"github.com/nwverse/persona/sdk/go/wire"
	"github.com/nwverse/persona/server/internal/ai"
	"github.com/nwverse/persona/server/internal/assistant/ownerwords/ownerwordstest"
	"github.com/nwverse/persona/server/internal/assistant/ownerwords/progress"
	"github.com/nwverse/persona/server/internal/assistant/platform"
	"github.com/nwverse/persona/server/internal/assistant/platform/platformtest"
	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/db"
	"github.com/nwverse/persona/server/internal/proto"
)

// Host is a progress's host: TriageHost's base, database and models, ReadModel as the reading model (nil: none set
// up), the main chat on Main, Away as the module's stored setting, the tasks' to-do views (SetView; FailViews fails their
// read), and the conversations, cards, archives and closings it was asked for. StartErr fails the conversation's start;
// OnCard, when set, hears each card drawn.
type Host struct {
	*ownerwordstest.TriageHost
	ReadModel *ai.Client
	Main      [2]string
	Away      json.RawMessage
	StartErr  error
	OnCard    func(id string, version int64, v wire.View)
	// HandErr fails a sort's hand-off to the main chat.
	HandErr error

	settings *platformtest.MemStore
	mu       sync.Mutex
	started  []Started
	pinned   map[string]string // conversation → its pinned card
	steps    []string
	cards    map[string]*Card
	order    []string
	archived []string
	closed   []string
	views    map[string]assistantwire.TodoSummary
	running  *assistantwire.ConversationTrayEntry
	viewsErr error
	handed   []Handed
	reopened []string
}

// Handed is a sort handed to the main chat: its text, its key, and the main chat it went to.
type Handed struct {
	Text, Key             string
	Machine, Conversation string
}

// Started is a run's conversation as it was started: its first message, the source it is marked with, its title, and
// the computer and id it got.
type Started struct {
	Text                  string
	Source                *proto.MessageSource
	Title                 string
	Machine, Conversation string
}

// Card is a live card: where it is, its versions as drawn (the last is the card now).
type Card struct {
	Machine, Conversation string
	Views                 []wire.View
}

var _ progress.Host = (*Host)(nil)

// New is a host over database, with the main chat main-1 on mac-hub and no reading model.
func New(base *platformtest.FakeBase, database *ownerwordstest.Store) *Host {
	return &Host{TriageHost: &ownerwordstest.TriageHost{FakeBase: base, Database: database}, Main: [2]string{"mac-hub", "main-1"},
		settings: &platformtest.MemStore{}, cards: map[string]*Card{}}
}

// store is the database beside settings that last.
type store struct {
	*platformtest.MemStore
	*ownerwordstest.Store
}

// Setting is the database's Settings when they hold the key, else the host's.
func (s store) Setting(ctx context.Context, key string, out any) (bool, error) {
	if ok, err := s.Store.Setting(ctx, key, out); ok || err != nil {
		return ok, err
	}
	return s.MemStore.Setting(ctx, key, out)
}

// Store is the database beside the host's settings.
func (h *Host) Store() platform.Store { return store{MemStore: h.settings, Store: h.Database} }

// PurposeModel is ReadModel for the reading sub-task, else the triage's Model.
func (h *Host) PurposeModel(id string) *ai.Client {
	if id == progress.ReadPurpose {
		return h.ReadModel
	}
	return h.Model
}

func (h *Host) MainConversation(context.Context) (string, string) { return h.Main[0], h.Main[1] }

func (h *Host) StartConversation(_ context.Context, text string, source *proto.MessageSource, title string) (string, string, error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.StartErr != nil {
		return "", "", h.StartErr
	}
	s := Started{Text: text, Source: source, Title: title, Machine: "mac-hub", Conversation: fmt.Sprintf("progress-%d", len(h.started)+1)}
	h.started = append(h.started, s)
	return s.Machine, s.Conversation, nil
}

func (h *Host) ArchiveConversation(_ context.Context, _, conversation string) (bool, error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.archived = append(h.archived, conversation)
	return true, nil
}

// DrawCard keeps v as the card's next version, or with show as its first; a card that is no assistant card fails, as
// the apps would refuse it.
func (h *Host) DrawCard(ctx context.Context, machine, conversation, id string, v wire.View, show bool) error {
	if !show {
		return h.redraw(ctx, conversation, id, v)
	}
	if err := check(v); err != nil {
		return err
	}
	h.mu.Lock()
	h.cards[id] = &Card{Machine: machine, Conversation: conversation, Views: []wire.View{v}}
	if h.pinned == nil {
		h.pinned = map[string]string{}
	}
	h.pinned[conversation] = id
	h.steps = append(h.steps, "show "+id)
	h.order = append(h.order, id)
	on := h.OnCard
	h.mu.Unlock()
	if on != nil {
		on(id, 1, v)
	}
	return nil
}

// redraw keeps v as the card's next version.
func (h *Host) redraw(_ context.Context, conversation, id string, v wire.View) error {
	if err := check(v); err != nil {
		return err
	}
	h.mu.Lock()
	c, ok := h.cards[id]
	if !ok || c.Conversation != conversation {
		h.mu.Unlock()
		return fmt.Errorf("no card %s in %s", id, conversation)
	}
	c.Views = append(c.Views, v)
	version := int64(len(c.Views))
	h.steps = append(h.steps, "draw "+id)
	on := h.OnCard
	h.mu.Unlock()
	if on != nil {
		on(id, version, v)
	}
	return nil
}

// check refuses what the apps would not draw.
func check(v wire.View) error {
	raw, err := json.Marshal(v)
	if err != nil {
		return err
	}
	_, err = wire.ParseAssistantView(raw)
	return err
}

// SetTaskDone closes the task (it leaves the open tasks), or opens it again.
func (h *Host) SetTaskDone(_ context.Context, id string, done bool) error {
	h.mu.Lock()
	if done {
		h.closed = append(h.closed, id)
	} else {
		h.reopened = append(h.reopened, id)
	}
	h.mu.Unlock()
	if done {
		h.Database.CloseTask(id)
	} else {
		h.Database.ReopenTask(id)
	}
	return nil
}

func (h *Host) AwaySetting(context.Context) []byte { return h.Away }

// HandToMain keeps the hand-off (once per key) and answers the main chat; HandErr fails it.
func (h *Host) HandToMain(_ context.Context, text, key string) (string, string, error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.HandErr != nil {
		return "", "", h.HandErr
	}
	if !slices.ContainsFunc(h.handed, func(x Handed) bool { return x.Key == key }) {
		h.handed = append(h.handed, Handed{Text: text, Key: key, Machine: h.Main[0], Conversation: h.Main[1]})
	}
	return h.Main[0], h.Main[1], nil
}

// Handoffs are the sorts handed to the main chat, in order; Reopened the tasks reopened.
func (h *Host) Handoffs() []Handed {
	h.mu.Lock()
	defer h.mu.Unlock()
	return slices.Clone(h.handed)
}

func (h *Host) Reopened() []string {
	h.mu.Lock()
	defer h.mu.Unlock()
	return slices.Clone(h.reopened)
}

// SetView makes task id's to-do view the one in phase and section, as the To-dos list would have it now.
func (h *Host) SetView(id string, phase assistantwire.TodoPhase, section assistantwire.TodoListSection) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.views == nil {
		h.views = map[string]assistantwire.TodoSummary{}
	}
	h.views[id] = assistantwire.TodoSummary{Phase: phase, Section: section}
}

// SetRunning sets the main chat tray's In progress entry (nil clears it back to unknown).
func (h *Host) SetRunning(running *assistantwire.ConversationTrayEntry) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if running == nil {
		h.running = nil
		return
	}
	cp := *running
	cp.Rows = slices.Clone(running.Rows)
	cp.Shelved = slices.Clone(running.Shelved)
	h.running = &cp
}

// FailViews makes every read of the tasks' views fail with err from now on (nil: they are read again).
func (h *Host) FailViews(err error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.viewsErr = err
}

// TaskViews are the views set of ids (SetView) and the main chat tray's running entry (SetRunning); FailViews fails them.
func (h *Host) TaskViews(_ context.Context, ids map[string]bool) (map[string]assistantwire.TodoSummary, *assistantwire.ConversationTrayEntry, error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.viewsErr != nil {
		return nil, nil, h.viewsErr
	}
	out := map[string]assistantwire.TodoSummary{}
	for id := range ids {
		if v, ok := h.views[id]; ok {
			out[id] = v
		}
	}
	var running *assistantwire.ConversationTrayEntry
	if h.running != nil {
		cp := *h.running
		cp.Rows = slices.Clone(h.running.Rows)
		cp.Shelved = slices.Clone(h.running.Shelved)
		running = &cp
	}
	return out, running, nil
}

// Conversations are the run conversations started, in order.
func (h *Host) Conversations() []Started {
	h.mu.Lock()
	defer h.mu.Unlock()
	return slices.Clone(h.started)
}

// Card is the card id as drawn, false for none.
func (h *Host) Card(id string) (Card, bool) {
	h.mu.Lock()
	defer h.mu.Unlock()
	c, ok := h.cards[id]
	if !ok {
		return Card{}, false
	}
	return Card{Machine: c.Machine, Conversation: c.Conversation, Views: slices.Clone(c.Views)}, true
}

// Cards are the ids of the cards shown, in the order they were shown.
func (h *Host) Cards() []string {
	h.mu.Lock()
	defer h.mu.Unlock()
	return slices.Clone(h.order)
}

// Pinned is conversation's pinned card ("" for none): the newest the progress showed, as the database keeps it.
func (h *Host) Pinned(conversation string) string {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.pinned[conversation]
}

// Steps are the cards shown and drawn, in order ("show <id>", "draw <id>").
func (h *Host) Steps() []string {
	h.mu.Lock()
	defer h.mu.Unlock()
	return slices.Clone(h.steps)
}

// Archived are the run conversations archived, in order; Closed the tasks closed.
func (h *Host) Archived() []string {
	h.mu.Lock()
	defer h.mu.Unlock()
	return slices.Clone(h.archived)
}

func (h *Host) Closed() []string {
	h.mu.Lock()
	defer h.mu.Unlock()
	return slices.Clone(h.closed)
}

// Task is an open task for the database: id, title, its Agents' sessions (machine/session pairs), updated at.
func Task(id, title string, sessions ...db.TriageTaskSession) db.TriageTask {
	return db.TriageTask{ID: id, Title: title, Sessions: sessions}
}
