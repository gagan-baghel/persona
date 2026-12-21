package assistant

import (
	"context"
	"strings"
	"time"

	"github.com/nwverse/persona/sdk/go/wire"
	"github.com/nwverse/persona/server/internal/ai"
	"github.com/nwverse/persona/server/internal/assistant/ownerwords"
	"github.com/nwverse/persona/server/internal/assistant/ownerwords/progress"
	"github.com/nwverse/persona/server/internal/assistant/ownerwords/source"
	"github.com/nwverse/persona/server/internal/assistant/ownerwords/utterance/utteranceadapt"
	"github.com/nwverse/persona/server/internal/assistant/platform"
	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/db"
	"github.com/nwverse/persona/server/internal/kb"
	"github.com/nwverse/persona/server/internal/modapi"
	"github.com/nwverse/persona/server/internal/proto"
)

// ownerWords is the queue of the owner's words (ownerwords) with this service as its host; it holds no state.
func (s *Service) ownerWords() ownerwords.Words { return ownerwords.New(s) }

// noteOwnerAgentInput records an owner message that AgentInput says to keep, and queues its words and known session
// metadata in a counted background write outside health-space sessions.
func (s *Service) noteOwnerAgentInput(ref SessionRef, text, inputSource, clientMsgID string, at time.Time) {
	detail, at, ok := ownerwords.AgentInput(text, inputSource, clientMsgID, at)
	if !ok || ref.MachineID == "" || ref.SessionID == "" {
		return
	}
	s.workEventAt(ref.MachineID, ref.SessionID, source.OwnerInputEvent, at, detail)
	if c, ok := s.nodeSession(ref.MachineID, ref.SessionID); !ok || runSpace(c) != SpaceHealth {
		send := utteranceadapt.Record{At: at, Machine: ref.MachineID, Session: ref.SessionID, Text: strings.TrimSpace(text), TabTitle: c.RenamableTabName(), Directory: c.Cwd, ConversationTitle: ownTitle(c)}
		s.startEventWrite(func() { s.ownerWords().AgentSend(context.Background(), send, clientMsgID) })
	}
}

// ownerWordsHost is source.Host, triage.Host and triage.Waker: the Service's platform.Base and what only the assistant answers.
type ownerWordsHost struct {
	platform.Base
	s *Service
}

func (h ownerWordsHost) Canonical(id string) string             { return h.s.canonical(id) }
func (h ownerWordsHost) PurposeModel(id string) *ai.Client      { return h.s.models().PurposeModel(id) }
func (h ownerWordsHost) TasksKernelOn(ctx context.Context) bool { return h.s.tasksKernelEnabled(ctx) }
func (h ownerWordsHost) TriageSetting(ctx context.Context, key string) []byte {
	return moduleStored(h.s.settings(ctx), key)
}

// sigOwnerWords tells a supervisor the owner's new words the triage attached to its task waiting on the owner (#29394).
const sigOwnerWords = "owner_words"

// Supervisor is where a supervision message about task goes ("" unsupervised); WakeSupervisor sends one (triage/wake.go).
func (h ownerWordsHost) Supervisor(ctx context.Context, task string) string {
	if t, ok := h.s.todoNow(task); ok && t.Supervision != nil {
		return h.s.digestTarget(ctx, h.s.settings(ctx), superviseSignal{Todo: task, Kind: sigOwnerWords})
	}
	return ""
}
func (h ownerWordsHost) WakeSupervisor(task, key, detail string) {
	h.s.signal(superviseSignal{Todo: task, Kind: sigOwnerWords, Key: key, Detail: detail})
}

// TellLeader sends a direction's leader conversation the same message with no task (a standing instruction, #29466).
func (h ownerWordsHost) TellLeader(ctx context.Context, direction, key, detail string) bool {
	ok := h.s.validateSupervisorLead(ctx, direction) == nil // a current leader with a conversation of its own
	if ok {
		h.s.signal(superviseSignal{Kind: sigOwnerWords, To: direction, Key: key, Detail: detail})
	}
	return ok
}

// CreateTask is task_create's create path, with the triage's id for the task.
func (h ownerWordsHost) CreateTask(ctx context.Context, id, title, notes, project string) error {
	row := h.s.newTaskTodoRow(ctx, id, title, notes, "", "", project, "", "", "")
	row.ItemType, row.OwnerRequested = db.ItemTypeTask, true
	_, err := h.s.insertTodo(ctx, row)
	return err
}

func (h ownerWordsHost) PersonaConversations(ctx context.Context, since time.Time) []proto.Session {
	list, main := h.s.searchIndex().Conversations(ctx) // the older ones too: the live list keeps a week (#25046)
	out := list[:0]
	for _, c := range list {
		if (c.UpdatedAt.IsZero() || !c.UpdatedAt.Before(since)) && runSpace(c) != SpaceHealth {
			c.Title = conversationName(c, main)
			out = append(out, c)
		}
	}
	return out
}

func (h ownerWordsHost) AgentSessions(machine string, since time.Time) []proto.Session {
	fm, known := h.s.fleetMachine(machine) // not under the devices' lock, where the filter runs
	rows, _ := h.s.nodeSessionsWhere(machine, func(c *proto.Session) bool {
		return !assistantRow(*c, fm, known) && !c.IsSubagent && !c.LogicalPlaceholder && !c.IsDeleted() &&
			(c.UpdatedAt.IsZero() || !c.UpdatedAt.Before(since)) && runSpace(*c) != SpaceHealth
	})
	return rows
}

func (h ownerWordsHost) ActivityVisible(ctx context.Context, session proto.Session) bool {
	return !h.activityReader().hides(ctx, session)
}

func (h ownerWordsHost) activityReader() conversationReader {
	return conversationReader{service: h.s, excludeSensitive: true}
}

func (h ownerWordsHost) ActivityConversations(ctx context.Context) (map[[2]string]string, error) {
	list, main, err := h.activityReader().list(ctx, true)
	if err != nil {
		return nil, err
	}
	titles := make(map[[2]string]string, len(list))
	for _, session := range list {
		titles[[2]string{session.MachineID, session.SessionID}] = conversationName(session, main)
	}
	return titles, nil
}

func (h ownerWordsHost) ActivityAgent(ctx context.Context, machine, session string) (string, string, bool) {
	row, listed := h.s.nodeSession(machine, session)
	fleet, known := h.s.fleetMachine(machine)
	if !listed || runSpace(row) != "" || assistantRow(row, fleet, known) || row.IsSubagent || row.LogicalPlaceholder || row.IsDeleted() || !h.ActivityVisible(ctx, row) {
		return "", "", false
	}
	return ownTitle(row), row.Cwd, true
}

func (h ownerWordsHost) ActivityKnowledge(ctx context.Context) (*kb.Engine, error) {
	return h.s.knowledge.Get(ctx)
}

// OwnersOwn: a call from one of the owner's own conversations: not a guest, none that writes to other people, never
// the hub's own run (which names no conversation).
func (h ownerWordsHost) OwnersOwn(ctx context.Context) bool {
	c, _ := ctx.Value(toolCallerKey{}).(toolCaller)
	_, guest, err := h.s.guestOf(ctx, c.machine, c.conversation)
	return c.conversation != "" && !isOutwardReader(ctx) && err == nil && !guest
}

// OwnerSentTurn (hometerm): every message of the calling turn (a later picture alone too) is one the owner's app sent
// from a full device, as the hub vouched: handoffUserTurn's rule; a first message via hasFirst, words only, no picture.
// A side chat calling on its source's authority (asideSourceContext) takes its own turn, which #24424 never serves.
func (h ownerWordsHost) OwnerSentTurn(ctx context.Context) bool {
	c, _ := ctx.Value(toolCallerKey{}).(toolCaller)
	return ctx.Value(asideCallerKey{}) == nil && h.s.schedule().VerifiedOwnerTurn(ctx, c.machine, c.conversation)
}

// The progress host (ownerwords/progress): the main chat, a run's conversation and its card there, a sort's hand-off.
func (h ownerWordsHost) MainConversation(ctx context.Context) (string, string) {
	return h.s.settings(ctx).mainRouteMachine(), h.s.settings(ctx).Main
}
func (h ownerWordsHost) AwaySetting(ctx context.Context) []byte {
	return moduleStored(h.s.settings(ctx), modapi.OwnerWordsProgressAwayKey)
}
func (h ownerWordsHost) ArchiveConversation(ctx context.Context, machine, id string) (bool, error) {
	return h.s.setArchived(ctx, machine, id, true, titleByAssistant)
}
func (h ownerWordsHost) DrawCard(ctx context.Context, machine, conversation, id string, v wire.View, show bool) error {
	if !show {
		return h.s.viewsComp().RewriteView(ctx, conversation, id, func(old *wire.View) bool { *old = v; return true })
	}
	st, err := h.s.viewsComp().ViewsStore()
	if err == nil {
		_, err = h.s.viewsComp().ShowView(ctx, st, machine, conversation, id, &v, db.AssistantViewPinTop) // pinned: ownerwords/progress
	}
	return err
}

// TaskViews are ids' to-do views and the main chat tray's In progress entry (ownerwords/progress, #23246, #23240).
func (h ownerWordsHost) TaskViews(ctx context.Context, ids map[string]bool) (map[string]assistantwire.TodoSummary, *assistantwire.ConversationTrayEntry, error) {
	if err := h.s.ensureTodosLoaded(ctx); err != nil || len(ids) == 0 {
		return nil, nil, err
	}
	h.s.todos.mu.RLock()
	around := h.s.todosAroundLocked(ids)
	h.s.todos.mu.RUnlock()
	p, err := h.s.todoViewsOf(ctx, around, h.s.todoViewNow())
	return p.byID(), h.s.fleet.live.trays.RunningOf(h.s.settings(ctx).Main), err
}

func (h ownerWordsHost) StartConversation(ctx context.Context, text string, src *proto.MessageSource, title string) (string, string, error) {
	c, err := h.s.startConversation(ctx, startParams{Text: text, Purpose: progress.Purpose, Origin: OriginTask, OriginRef: progress.Purpose, Source: src})
	if err == nil {
		h.s.titleSet(c.MachineID, c.SessionID, title, titleByAssistant)
	}
	return c.MachineID, c.SessionID, err
}

func (h ownerWordsHost) SetTaskDone(ctx context.Context, id string, done bool) error {
	_, err := h.s.editTodoWithCloseActivity(ctx, id, db.TodoEdit{Done: &done}, false)
	return err
}
func (h ownerWordsHost) HandToMain(ctx context.Context, text, key string) (string, string, error) {
	to, err := h.s.sendHandoff(ctx, text, namedClientID("owner words sort\n"+key))
	return to.MachineID, to.SessionID, err
}

// assistantRow: c is an assistant conversation, by its flag or fm's directory (the devices' rows do not mark them).
func assistantRow(c proto.Session, fm fleetMachine, known bool) bool {
	return c.Assistant || known && fm.isAssistant(c)
}
