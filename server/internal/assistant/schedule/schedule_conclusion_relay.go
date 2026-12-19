package schedule

import (
	"cmp"
	"context"
	"strings"
	"sync"

	"github.com/nwverse/persona/server/internal/assistant/autonomy"
	"github.com/nwverse/persona/server/internal/i18n"
	"github.com/nwverse/persona/server/internal/proto"
	"github.com/nwverse/persona/server/internal/textfmt"
)

// A scheduled run's conclusion in the main conversation (#30415, docs/assistant/assistant.md "Conclusions in the main
// conversation"). With assistant.schedule_conclusion_relay in effect (stored on, or Full autonomy), every run that
// ended without schedule_run_quiet, and every run that failed, leaves the main conversation one quiet message through
// the kept relay (KeepNoticeLater, wake: false): the task's title, its conclusion cut at conclusionRelayMax, and a link
// to the run's conversation. It starts no turn: the main conversation reads it in its block of messages that did not
// wake it, with the next message it gets. No prompt text changes.
//
// Left out: a quiet run, a run in the main conversation itself (the relay would come back to it), a dashboard routine,
// and an outcome the watcher could not confirm. A run is relayed at most once, whichever exit of its watcher gets
// there; an automatic retry is a run of its own.

const (
	// conclusionRelayMax is how much of a conclusion the main conversation is given; the link has the rest.
	conclusionRelayMax = 1200
	// conclusionRelayKeep is how many relayed run IDs are remembered against a second relay of the same run.
	conclusionRelayKeep = 512
	// cardRoutineDone is the source a finished routine's notices carry (the root's fleet_push.go).
	cardRoutineDone = "routine_done"
)

// ConclusionRelayHost is what the relay reads beyond Host. The root's scheduleHost has it; a host without it relays
// nothing, so a host made for another test never meets the switch.
type ConclusionRelayHost interface {
	// ScheduleConclusionRelay is the orchestration tier and assistant.schedule_conclusion_relay as stored, whose value
	// in effect is autonomy.ScheduleConclusionRelaySetting.
	ScheduleConclusionRelay(ctx context.Context) (policy string, stored *bool)
	// ConversationLink is what a link to machine's conversation sid says and its web address; "" when the hub has none.
	ConversationLink(ctx context.Context, machine, sid string) (label, web string)
}

// conclusionRelayBook remembers the runs already relayed, oldest first.
type conclusionRelayBook struct {
	mu    sync.Mutex
	sent  map[string]struct{}
	order []string
}

// first records run id and says whether it was not recorded yet.
func (b *conclusionRelayBook) first(id string) bool {
	b.mu.Lock()
	defer b.mu.Unlock()
	if _, seen := b.sent[id]; seen {
		return false
	}
	if b.sent == nil {
		b.sent = map[string]struct{}{}
	}
	b.sent[id] = struct{}{}
	b.order = append(b.order, id)
	if len(b.order) > conclusionRelayKeep {
		delete(b.sent, b.order[0])
		b.order = b.order[1:]
	}
	return true
}

// relayConclusion puts run's conclusion into the main conversation when assistant.schedule_conclusion_relay is in
// effect: failure is the failed run's error, "" for a run that went through, whose conclusion is its turn's last
// answer (sess's last words when the turn cannot be read). machine is the computer the run went to; a run that failed
// before it started has no conversation, and its message says so instead of linking one.
func (c *Component) relayConclusion(ctx context.Context, t Task, run ScheduleRun, machine string, sess proto.Session, failure string) {
	h, ok := c.host.(ConclusionRelayHost)
	if !ok || t.PageID != "" || run.ID == "" || (run.SessionID == "" && failure == "") {
		return
	}
	if policy, stored := h.ScheduleConclusionRelay(ctx); !autonomy.ScheduleConclusionRelaySetting(policy, stored) {
		return
	}
	main, known := c.host.KnownMain(ctx)
	if !known || main == "" || run.SessionID == main {
		return
	}
	if failure != "" {
		if to, ok := c.host.ScheduleFailureTarget(ctx, t); ok && to == main {
			return // its failure notice went to the main conversation already (NotifyScheduleFailed)
		}
	}
	if !c.conclusions.first(run.ID) {
		return
	}
	l := c.host.Lang(ctx)
	name := t.LabelIn(l)
	title := i18n.T(l, "assistant-schedule.conclusion_failed", i18n.Args{"name": name})
	body, src := failure, cardScheduleFailed
	if failure == "" {
		title, src = i18n.T(l, "assistant-schedule.conclusion_done", i18n.Args{"name": name}), cardRoutineDone
		body = c.conclusionOf(ctx, machine, run.SessionID, sess)
	}
	body = textfmt.Clip(strings.TrimSpace(body), conclusionRelayMax)
	if body == "" {
		body = i18n.T(l, "assistant-schedule.conclusion_empty")
	}
	link := i18n.T(l, "assistant-schedule.conclusion_not_started")
	if run.SessionID != "" {
		_, web := h.ConversationLink(ctx, machine, run.SessionID)
		link = cmp.Or(web, machine+"/"+run.SessionID)
	}
	text := i18n.T(l, "assistant-schedule.conclusion_text",
		i18n.Args{"title": title, "task": t.ID, "run": run.ID, "body": body, "link": link})
	if _, kept := c.host.KeepNoticeLater(main, src, title, text); !kept {
		c.host.Logf("task %s run %s: its conclusion could not be kept for the main conversation", t.ID, run.ID)
		return
	}
	c.host.Publish(ctx)
}

// conclusionOf is the last answer of the turn machine's conversation sid just ended, or sess's last words.
func (c *Component) conclusionOf(ctx context.Context, machine, sid string, sess proto.Session) string {
	if items, ok := c.host.LastTurnItems(ctx, machine, sid); ok {
		for i := len(items) - 1; i >= 0; i-- {
			if it := items[i]; it.Role == "assistant" && it.Kind == proto.KindText && strings.TrimSpace(it.Text) != "" {
				return it.Text
			}
		}
	}
	return sess.LastText
}
