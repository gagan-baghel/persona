package assistant

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"sort"
	"strings"
	"time"

	"github.com/nwverse/persona/server/internal/i18n"
	"github.com/nwverse/persona/server/internal/prompts"
	"github.com/nwverse/persona/server/internal/proto"
)

// An Agent's question nobody answers goes on with the Agent's best judgment (#20507, docs/assistant/agent-work.md
// "Unanswered questions: go on with best judgment"). With assistant.question_timeout_minutes set (off by default), an
// Agent's question card that is none of the owner's six decisions (card_layers.go) and that nobody answered within that
// many minutes is answered by the manager: nobody answered, do not wait, go on with your best judgment and state the
// assumption you made. Its history and interaction_resolved say answered_by "timeout", so it is never the user's answer
// or a decision of theirs. Tool approvals, plans, terminal dialogs, forms, the assistant's own questions, a question in
// a turn the owner started and the owner's decisions never go on this way.
//
// The deadline is the card's own: created_at plus the setting, or questionTimeoutLead before the card expires when that
// comes first (a Claude Code hook card goes back to the terminal when it expires, and a dialog there is not answered
// so). Both are kept with the card, which a restart restores (restoreInteractions), so the first check after a restart
// answers what came due meanwhile. An answer given first wins: resolve claims the card under the fleet lock.

// maxQuestionTimeoutMinutes bounds assistant.question_timeout_minutes (a day).
const maxQuestionTimeoutMinutes = 1440

// questionTimeoutLead is how long before its card's own expiry a question is answered at the latest: more than one
// check apart (expireLoop, every 30 seconds), so the card does not expire first.
var questionTimeoutLead = time.Minute

// questionTimeoutRecheck is how soon a due question whose turn could not be read is looked at again.
var questionTimeoutRecheck = 5 * time.Minute

// questionTimeoutTools are the Agent question tools whose answer may be any text: Claude Code's AskUserQuestion and
// Codex's request_user_input. Other runtimes' questions (and Codex's asynchronous ones) keep waiting.
var questionTimeoutTools = []string{"AskUserQuestion", "request_user_input"}

// questionTimeoutMinutesOf is assistant.question_timeout_minutes in effect: 0 when off or out of range.
func questionTimeoutMinutesOf(v Settings) int {
	if v.QuestionTimeoutMinutes == nil || *v.QuestionTimeoutMinutes < 0 || *v.QuestionTimeoutMinutes > maxQuestionTimeoutMinutes {
		return 0
	}
	return *v.QuestionTimeoutMinutes
}

// questionDeadline is when question ix, given timeout, is answered: timeout after it was asked, or questionTimeoutLead
// before its card expires when that is sooner. false for a card with no real time it was asked.
func questionDeadline(ix proto.Interaction, timeout time.Duration) (time.Time, bool) {
	if ix.CreatedAt.Unix() <= 0 {
		return time.Time{}, false // a zero or epoch time is not when it was asked: never overdue by it
	}
	at := ix.CreatedAt.Add(timeout)
	if !ix.ExpiresAt.IsZero() {
		if last := ix.ExpiresAt.Add(-questionTimeoutLead); last.Before(at) {
			at = last
		}
	}
	return at, true
}

// timeoutQuestionLocked: pending p is an Agent's question that goes on when nobody answers it, by the card alone
// (s.fleet.mu held). Whose turn it is and its ledger source are questionTimeoutOwner's.
func (s *Service) timeoutQuestionLocked(p *pending) bool {
	ix := p.ix
	if ix.Kind != proto.IxQuestion || len(ix.Questions) == 0 || !slices.Contains(questionTimeoutTools, ix.ToolName) {
		return false
	}
	if p.claimed || p.local != nil || p.prepared != nil || p.handedToOwner || !p.answerDelivery.IsOpen() {
		return false // answered already, answered on a terminal or by the manager itself, or handed to the owner
	}
	if secretOrForm(ix) || ix.Private || ix.OutwardWrite || ix.OwnerProposal || ix.ApprovalBatchID != "" || ix.DecisionClass != "" ||
		ix.Delegate != nil || ix.NoExpiry || orcaOwnerItemCard(ix) || ix.Reversible != nil && !*ix.Reversible {
		return false // the owner's: typed in person, private, outward, classified, left to them with context, cannot be undone
	}
	if _, escalated := s.askUp.escalated[ix.ID]; escalated {
		return false // a supervisor handed it to the owner (ask_escalate)
	}
	return true
}

// questionTimeoutOwner says whether question ix is the owner's to answer, so it waits: one of the six decisions by its
// ledger source, or a question in a turn the owner started with no open task supervising its session (as
// ownerTurnQuestion, read again: announce's note of it is not kept over a restart). An ordinary Agent's question the
// owner gets straight because of assistant.agent_card_supervision (cardAgentCardsToOwner, ask_owner.go) is not theirs
// to decide by what it asks: it goes on like any other. known is false when the turn could not be read: it waits then
// too, and is looked at again later.
func (s *Service) questionTimeoutOwner(ctx context.Context, ix proto.Interaction) (owner, known bool) {
	if src := s.inputCardSource(ix, false); src != cardAgentCardsToOwner && cardCategoryOf(src) != cardCatNone {
		return true, true
	}
	if s.openTaskSupervises(ctx, ix) {
		return false, true // a supervised task's: its supervisor had it and did not answer
	}
	in := s.permissionTurnInput(ctx, ix)
	if in.err != nil {
		return false, false // a message typed in the terminal, a transcript not read: not known to be anyone else's
	}
	return in.owner, true
}

// questionTimeoutTick answers the Agents' questions past their deadline (expireLoop).
func (s *Service) questionTimeoutTick(now time.Time) {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	minutes := questionTimeoutMinutesOf(s.settings(ctx))
	type due struct {
		ix   proto.Interaction
		todo string
		at   time.Time
	}
	var list []due
	live := map[string]bool{}
	s.fleet.mu.Lock()
	for id, p := range s.fleet.interactions {
		live[id] = true
		if minutes == 0 || !s.timeoutQuestionLocked(p) {
			continue
		}
		if at, ok := questionDeadline(p.ix, time.Duration(minutes)*time.Minute); ok && !now.Before(at) {
			d := due{ix: p.ix, at: at}
			if p.route != nil {
				d.todo = p.route.todo
			}
			list = append(list, d)
		}
	}
	s.fleet.mu.Unlock()
	s.qTimeout.Keep(func(card string) bool { return live[card] }) // an entry goes with its card
	sort.Slice(list, func(i, j int) bool { return list[i].ix.CreatedAt.Before(list[j].ix.CreatedAt) })
	for _, d := range list {
		if s.qTimeout.Waits(d.ix.ID, d.ix.CreatedAt, now) {
			continue
		}
		owner, known := s.questionTimeoutOwner(ctx, d.ix)
		if owner || !known {
			s.qTimeout.Leave(d.ix.ID, d.ix.CreatedAt, owner, now.Add(questionTimeoutRecheck))
			continue
		}
		waited := max(1, int(d.at.Sub(d.ix.CreatedAt)/time.Minute))
		s.answerTimedOut(ctx, d.ix, d.todo, waited)
	}
}

// answerTimedOut answers question ix, which waited minutes unanswered: go on with your best judgment and state the
// assumption you made, as answered by the timeout. An answer that came first stays.
func (s *Service) answerTimedOut(ctx context.Context, ix proto.Interaction, todo string, minutes int) {
	text := strings.TrimSpace(prompts.RenderQuestionTimedOut(prompts.QuestionTimedOut{Language: answerLanguage(s.hello(ctx).Locale), Minutes: minutes}))
	answers := make(map[string]string, len(ix.Questions))
	for _, q := range ix.Questions {
		answers[q.Question] = text
	}
	reason := i18n.T(s.lang(ctx), "assistant-agents_work.question_timed_out", i18n.Args{"minutes": minutes})
	asked := ix.CreatedAt
	err := s.resolveAnswerAt(ctx, ix.ID, proto.Resolution{Answers: answers, AnsweredBy: proto.AnsweredByTimeout, Reason: reason},
		false, nil, nil, &interactionExpectation{createdAt: &asked})
	var first *answeredJustNow
	switch {
	case err == nil || errors.Is(err, errCodexAnswerQueued):
	case errors.Is(err, errNotPending) || errors.As(err, &first):
		return // someone answered it a moment before
	default:
		s.logf("ask %s: answer after %d minutes unanswered: %v", ix.ID, minutes, err)
		return
	}
	s.logf("ask %s: nobody answered within %d minutes; the agent goes on with its best judgment", ix.ID, minutes)
	detail := map[string]any{"id": ix.ID, "minutes": minutes, "tool": ix.ToolName}
	if todo != "" {
		detail["todo"] = todo
	}
	s.workEvent(ix.MachineID, ix.SessionID, "ask_timed_out", detail)
}

// setQuestionTimeoutMinutes is persona_settings' set of assistant.question_timeout_minutes.
func (s *Service) setQuestionTimeoutMinutes(ctx context.Context, raw json.RawMessage) (*ownChange, error) {
	var input *int
	if err := json.Unmarshal(raw, &input); err != nil || input == nil || *input < 0 || *input > maxQuestionTimeoutMinutes {
		return nil, i18n.Err("assistant-settings_tool.bad_question_timeout_minutes")
	}
	value := *input
	before := questionTimeoutMinutesOf(s.settings(ctx))
	if value == before {
		return &ownChange{summary: i18n.T(s.lang(ctx), "assistant-settings_tool.question_timeout_minutes_unchanged")}, nil
	}
	if s.store() == nil {
		return nil, errors.New("no database on this hub")
	}
	return &ownChange{cardText: func(l i18n.Lang) string {
		return i18n.T(l, "assistant-settings_tool.change_question_timeout_minutes", i18n.Args{"before": before, "after": value})
	}, apply: func(ctx context.Context) (string, error) {
		if _, err := s.updateSettings(ctx, func(v *Settings) error { v.QuestionTimeoutMinutes = &value; return nil }); err != nil {
			return "", err
		}
		s.settingsChanged(ctx)
		return i18n.T(s.lang(ctx), "assistant-settings_tool.question_timeout_minutes_saved", i18n.Args{"value": value}), nil
	}}, nil
}
