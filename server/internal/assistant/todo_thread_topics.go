package assistant

import (
	"context"
	"time"

	"github.com/nwverse/persona/server/internal/assistant/threadguard"
	"github.com/nwverse/persona/server/internal/db"
	"github.com/nwverse/persona/server/internal/larkhost"
	"github.com/nwverse/persona/server/internal/proto"
)

const threadPostSettle = 3 * time.Second

type threadPoster struct {
	now   func() time.Time
	after func(d time.Duration, f func())
	asked func()
}

func (s *Service) threadOf(id string) *TodoThread {
	s.todos.mu.RLock()
	defer s.todos.mu.RUnlock()
	if t, ok := s.todos.todos[id]; ok && t.Thread != nil {
		th := *t.Thread
		return &th
	}
	return nil
}

// insertDecision is InsertTodoDecision, and tells the todo's topic of a decision that was written (postable says which).
func (s *Service) insertDecision(ctx context.Context, st todoStore, row db.TodoDecisionRow) (bool, error) {
	ok, err := st.InsertTodoDecision(ctx, row)
	if err == nil && ok {
		s.decisionInserted(ctx, row)
	}
	return ok, err
}

func (s *Service) decisionInserted(ctx context.Context, row db.TodoDecisionRow) {
	s.todoDecisionEvent(row)
	if row.Source == db.DecisionManual {
		s.askTodoDecided(context.WithoutCancel(ctx), row)
	}
	s.parkDecided(context.WithoutCancel(ctx), row)
	if postable(row) && !threadguard.Suppressed(ctx) {
		s.postThreadEvent(ctx, row.TodoID, row.SourceMachine, row.SourceSession, larkhost.ThreadEvent{Kind: larkhost.ThreadDecision, Text: decisionLine(row)})
	}
}

type threadPolicy struct {
	s   *Service
	ctx context.Context
}

func (p TrackPolicy) blocksThread() bool                     { return p.Redact || p.ConfirmOutbound }
func (p threadPolicy) JustMe(m, sid string) bool             { return p.s.justMeNow(m, sid) }
func (p threadPolicy) IxSensitive(ix proto.Interaction) bool { return p.s.ixSensitive(p.ctx, ix) }
func (p threadPolicy) SessionSpaceBlocked(m, sid string) bool {
	return p.s.sessionSpacePolicyBlocked(p.ctx, m, sid)
}
func (p threadPolicy) SessionMachine(sid string) string {
	return p.s.conversationMachine(p.ctx, sid, "")
}
func (p threadPolicy) NotedSpaces(ids []string) (map[string]string, error) {
	return p.s.readNotedSpaces(p.ctx, ids)
}
func (p threadPolicy) SpaceBlocked(sp string) bool { return p.s.trackPolicy(p.ctx, sp).blocksThread() }
func (p threadPolicy) IxPolicyBlocked(ix proto.Interaction) bool {
	return p.s.ixPolicy(p.ctx, ix).blocksThread()
}
func (p threadPolicy) TextBlocked(tx, sid string) bool {
	return p.s.exitPolicy(p.ctx, tx, sid, "").blocksThread()
}

func (s *Service) cardThreadCtx(ctx context.Context, todoID string, ix proto.Interaction) context.Context {
	return threadguard.CardContext(ctx, s.threadOf(todoID) != nil, ix, threadPolicy{s: s, ctx: ctx})
}

func (s *Service) threadPostBlocked(ctx context.Context, todoID, sourceMachine, sourceSession, sourceSpace, text string) bool {
	if ctx == nil {
		ctx = s.runCtx()
	}
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	t, ok := s.todoNow(todoID)
	if !ok {
		return true
	}
	cfg := s.settings(ctx)
	agents := make([]threadguard.Agent, len(t.Agents))
	for i, ag := range t.Agents {
		agents[i] = threadguard.NewAgent(ag.MachineID, ag.SessionID, ag.Cwd)
	}
	sup := ""
	if t.Supervision != nil {
		sup = t.Supervision.Supervisor
	}
	return threadguard.TodoBlocked(threadPolicy{s: s, ctx: ctx}, s.todoPolicyBlocked(ctx, sourceMachine, t), t.Origin, sup, agents, sourceMachine, sourceSession, sourceSpace, text, cfg.MachineID, cfg.mainRouteMachine())
}

func (s *Service) postThreadEvent(ctx context.Context, todoID, sourceMachine, sourceSession string, ev larkhost.ThreadEvent) {
	s.postThreadEventInSpace(ctx, todoID, sourceMachine, sourceSession, "", ev)
}

func (s *Service) postThreadEventInSpace(ctx context.Context, todoID, sourceMachine, sourceSession, sourceSpace string, ev larkhost.ThreadEvent) {
	if todoID == "" || s.threadOf(todoID) == nil || s.threadPostBlocked(ctx, todoID, sourceMachine, sourceSession, sourceSpace, ev.Text) {
		return
	}
	s.chat().ThreadPost(todoID, ev)
}

func (s *Service) threadAgentDone(machine string, sess proto.Session) {
	if id := s.activeTodoOf(machine, sess.SessionID); id != "" {
		s.postThreadEventInSpace(nil, id, machine, sess.SessionID, runSpace(sess), larkhost.ThreadEvent{Kind: larkhost.ThreadAgentFinished, Agent: threadName(agentLabel(sess))})
	}
}

func (s *Service) threadAgentAsks(ix proto.Interaction) {
	if f := s.tposts.asked; f != nil {
		defer f()
	}
	id := s.activeTodoOf(ix.MachineID, ix.SessionID)
	th := s.threadOf(id)
	if th == nil {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	if threadguard.InteractionBlocked(ix, threadPolicy{s: s, ctx: ctx}) {
		return
	}
	private, topic := s.interactionRuns(ix)
	if topic != nil {
		if ext := s.runExts(topic, "chat", "thread"); ext["chat"] == th.ChatID && ext["thread"] == th.ThreadID {
			return
		}
	}
	s.postThreadEvent(ctx, id, ix.MachineID, ix.SessionID, threadguard.AskEvent(ix, s.larkModule().AskWanted(ctx, ix), private != nil, topic != nil))
}

func threadName(s string) string { return threadguard.AgentName(s) }

func (s *Service) activeTodoOf(machine, session string) string {
	s.todos.mu.RLock()
	defer s.todos.mu.RUnlock()
	return s.todos.activeBySession[[2]string{machine, session}]
}

func (p *threadPoster) clock() time.Time {
	if p.now != nil {
		return p.now()
	}
	return time.Now()
}

func (p *threadPoster) later(d time.Duration, f func()) {
	if p.after != nil {
		p.after(d, f)
		return
	}
	time.AfterFunc(d, f)
}
