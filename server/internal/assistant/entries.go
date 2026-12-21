package assistant

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"sync/atomic"

	entriesapi "github.com/nwverse/persona/server/internal/assistant/entries"
	"github.com/nwverse/persona/server/internal/assistant/entrysources"
	"github.com/nwverse/persona/server/internal/assistant/platform"
	"github.com/nwverse/persona/server/internal/proto"
)

// The memory ledger's API is internal/assistant/entries (#7891): its routes, its RPC answers, the hub's live read
// grant and the same-machine proof. This is the root's side: the Service field's type, the accessor, the Host
// adapter, and the hub's two ledger calls, which stay BusHub's. The package is imported as entriesapi because a root
// test declares a function named entries (inbox_chain_last_test.go).

// entriesRef is the Service field that holds the ledger's API (Service.entriesDial). The field keeps the name it had
// when it held only the node dial, which the API took with it: a new name would be a field the root ratchet names as
// gained while the root is over its field limit.
type entriesRef = atomic.Pointer[entriesapi.Component]

// entries is the Service's ledger API: made at its first use (New's routes), a Service a test builds as a literal too.
func (s *Service) entries() *entriesapi.Component {
	if c := s.entriesDial.Load(); c != nil {
		return c
	}
	s.entriesDial.CompareAndSwap(nil, entriesapi.New(&entriesHost{s}))
	return s.entriesDial.Load()
}

// entriesHost is the ledger API's Host: the Service it forwards to, held in a field (platform_host.go says why). Each
// method reads the Service when it is called, never when the component is made: tests set s.hub after New.
type entriesHost struct{ s *Service }

func (h *entriesHost) Handle(pattern string, fn http.HandlerFunc) { h.s.handle(pattern, fn) }
func (h *entriesHost) Store() platform.Store                      { return h.s.store() }
func (h *entriesHost) Logf(format string, args ...any)            { h.s.logf(format, args...) }
func (h *entriesHost) OwnerMachine(ctx context.Context) string    { return h.s.settings(ctx).MachineID }
func (h *entriesHost) Hub() Hub                                   { return h.s.hub }
func (h *entriesHost) WithExtensionReader(ctx context.Context, ext string) context.Context {
	return h.s.withExtensionReader(ctx, ext)
}

// ExtensionHidesEntry is extensionHidesEntryWith (extension_trust.go) over the grant ctx names, read now, and each
// origin space's track use, read at its first entry and kept for the listing.
func (h *entriesHost) ExtensionHidesEntry(ctx context.Context) func(proto.AssistantEntry) bool {
	grant := readerGrant(ctx)
	trackUses := map[string]infoUse{}
	return func(e proto.AssistantEntry) bool {
		u, ok := trackUses[e.OriginSpace]
		if !ok {
			u = h.s.trackUse(ctx, e.OriginSpace)
			trackUses[e.OriginSpace] = u
		}
		return extensionHidesEntryWith(grant, u, e)
	}
}

type entriesEventPublisher interface{ EntriesEvent(string, any) error }

func (b *BusHub) EntriesEvent(event string, params any) error { return b.notifyHub(event, params) }

// The hub supplies the authenticated extension ID; this live registry lookup is
// deliberately separate from the token's initial scope snapshot.
type entriesAuthorizer interface{ EntriesReadAccess(string) (bool, bool) }

func (b *BusHub) EntriesReadAccess(id string) (bool, bool) {
	if a, ok := b.opts.Extensions.(entriesAuthorizer); ok {
		return a.EntriesReadAccess(id)
	}
	return false, false
}

// The card decisions and the entries tool are internal/assistant/entrysources (#7891), which lists the ledger through
// the API above. Their root side is here too, so the root gains no file: the accessor, the names the rest of the
// package calls, and the Host adapter.

// The tags a card decision carries for its to-do and its direction, which leader_memory.go reads back.
const (
	entryTagTodoPrefix      = entrysources.TodoTagPrefix
	entryTagDirectionPrefix = entrysources.DirectionTagPrefix
)

// entrySources is the ledger's sources on the Service, made at each call: the component holds no state.
func (s *Service) entrySources() *entrysources.Component {
	return entrysources.New(&entrySourcesHost{s})
}

// ledgerCardDecisions writes the owner's answers to card ix into the ledger (todo_decisions.go and tools.go call it).
func (s *Service) ledgerCardDecisions(ctx context.Context, ix proto.Interaction, r proto.Resolution, status string) error {
	return s.entrySources().CardDecisions(ctx, ix, r, status)
}

// toolEntries is the entries tool, decisions_query and decision_record (tools.go's dispatch calls it).
func (s *Service) toolEntries(ctx context.Context, machine, session, name string, args json.RawMessage) (string, error) {
	return s.entrySources().Tool(ctx, machine, session, name, args)
}

// entrySourcesHost is the ledger sources' Host: the Service it forwards to, held in a field (platform_host.go says
// why). Each method reads the Service when it is called.
type entrySourcesHost struct{ s *Service }

func (h *entrySourcesHost) Store() platform.Store           { return h.s.store() }
func (h *entrySourcesHost) Logf(format string, args ...any) { h.s.logf(format, args...) }
func (h *entrySourcesHost) Session(ctx context.Context, machine, id string) (proto.Session, bool) {
	return h.s.session(ctx, machine, id)
}
func (h *entrySourcesHost) OwnerMachine(ctx context.Context) string {
	return h.s.settings(ctx).MachineID
}
func (h *entrySourcesHost) Guest(ctx context.Context, machine, session string) (bool, error) {
	_, guest, err := h.s.guestOf(ctx, machine, session)
	return guest, err
}
func (h *entrySourcesHost) OutwardReader(ctx context.Context) bool { return isOutwardReader(ctx) }
func (h *entrySourcesHost) IsLeader(ctx context.Context, conversation string) bool {
	return h.s.supervisionRoleOf(ctx, conversation).IsLeader()
}
func (h *entrySourcesHost) LeaderBoundProject(ctx context.Context, session string) (string, string) {
	return h.s.leaderBoundProject(ctx, session)
}
func (h *entrySourcesHost) ListEntries(ctx context.Context, p proto.AssistantEntriesParams, personal bool) (proto.AssistantEntriesResult, error) {
	return h.s.entries().List(ctx, p, personal)
}
func (h *entrySourcesHost) RecallMemory(ctx context.Context, session string, entries []proto.AssistantEntry) []proto.AssistantEntry {
	return h.s.recallMemory(ctx, session, entries).Entries
}
func (h *entrySourcesHost) JournalMemory(ctx context.Context, session, role, scene string, entries []proto.AssistantEntry) {
	h.s.journalMemory(ctx, session, role, scene, entries)
}

// RecallExtensionMemory is recallExtensionMemoryFor (memory_extension_source.go) under the project resolveRecallProject
// gives, each recalled entry as the proto entry of its id, text and extension.
func (h *entrySourcesHost) RecallExtensionMemory(ctx context.Context, machine, session, project string, q entrysources.RecallQuery) []proto.AssistantEntry {
	slug, name := entrysources.ResolveRecallProject(ctx, machine, session, project, q, h.s.resolveRecallProject)
	var out []proto.AssistantEntry
	for _, m := range h.s.recallExtensionMemoryFor(ctx, session, q, slug, name) {
		out = append(out, proto.AssistantEntry{ID: proto.AssistantEntryID(m.ID), Text: m.Text, MemoryExtension: m.Extension})
	}
	return out
}

// CardTodoScope is the card's to-do from the to-do book: the one it names, else the one active in the conversation,
// loaded from the database first when there is one, and its project, supervisor and direction when the book has it.
func (h *entrySourcesHost) CardTodoScope(ctx context.Context, todo, machine, session string) (id, project, supervisor, direction string) {
	s := h.s
	if todo == "" && machine != "" && session != "" {
		s.todos.mu.RLock()
		todo = strings.TrimSpace(s.todos.activeBySession[[2]string{machine, session}])
		s.todos.mu.RUnlock()
	}
	if todo == "" {
		return "", "", "", ""
	}
	if s.todoDB() != nil {
		_ = s.ensureTodosLoaded(ctx)
	}
	t, ok := s.todoNow(todo)
	if !ok {
		return todo, "", "", ""
	}
	if t.Supervision != nil {
		supervisor = t.Supervision.Supervisor
	}
	return todo, t.Project, supervisor, t.DirectionID
}
