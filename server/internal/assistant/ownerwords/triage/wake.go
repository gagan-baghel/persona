package triage

import (
	"cmp"
	"context"
	"encoding/json"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/nwverse/persona/server/internal/db"
	"github.com/nwverse/persona/server/internal/prompts"
	"github.com/nwverse/persona/server/internal/textfmt"
)

// Waker is the supervision path wake.go asks for: Supervisor names the conversation a task's supervision messages
// go to ("" while nobody supervises it), and WakeSupervisor sends one detail under a dedup key. It is a separate
// collaborator from Host because only this wake path uses it; New receives it explicitly.
type Waker interface {
	Supervisor(ctx context.Context, task string) string
	WakeSupervisor(task, key, detail string)
	// TellLeader tells the leader conversation of direction (a direction's id is its leader conversation's) detail,
	// once per key: the same supervision message without a task (#29466). False, telling nobody, when the direction has
	// no leader conversation to tell.
	TellLeader(ctx context.Context, direction, key, detail string) bool
}

// Waking a task's supervisor (#29394, docs/assistant/owner-utterances.md "Triage"): when a round attaches a line to an
// open task that waits on the owner (waiting_kind owner_decision or owner_action, or an owner ask open on it:
// waitsOnOwner), the task's supervisor is told what the owner said, when and where (Waker.WakeSupervisor, a supervision
// message). It changes nothing on the task: the supervisor decides whether the words answer what it waits for.
//
//   - Only a round's attaches: a window run and a dry run tell nobody.
//   - Only new lines: not one written before the loop saw the triage turned on (the backlog that sorts then), not one
//     the backfill wrote, not one written longer than wakeFresh (or twice the owner's interval) before its round began.
//   - Not a line written in the supervising conversation itself: it was read there.
//   - At most one message per task in wakeEvery: what is attached meanwhile is held and goes together, in one message,
//     once wakeEvery has passed (the loop's tick, flush), when the task still waits on the owner.
//
// Telling a direction's leader (#29466): when a round finds a line the owner's standing instruction for a direction
// (a line's outcome aside: batch.standingOf), the direction's leader conversation is told the words, when and where
// they were written, with the same supervision message (Waker.TellLeader) and the same rules: only a round's, only new
// lines, not a line written in the leader's own conversation, at most one message per direction in wakeEvery.
const (
	wakeEvery = 15 * time.Minute
	wakeFresh = time.Hour
	// wakeLines is the most lines one message quotes (the newest), wakeText how much of each, in characters.
	wakeLines = 5
	wakeText  = 300
)

// waking is what the triage remembers of the supervisors it tells: whether triage was on when the loop last looked,
// since when it is on (zero: on when the loop started, or not seen turned on), when each task's supervisor was last told
// and the lines held for each task until wakeEvery has passed.
type waking struct {
	mu     sync.Mutex
	looked bool
	on     bool
	since  time.Time
	told   map[string]time.Time
	held   map[string][]db.OwnerUtteranceRow
	// led and leadHeld are told and held for the directions' leaders, by the direction.
	led      map[string]time.Time
	leadHeld map[string][]standingLine
}

// standingLine is a line a round took for the owner's standing instruction for a direction.
type standingLine struct {
	row db.OwnerUtteranceRow
	standing
}

// seen is what the loop saw of the triage's switch at now: a line written before it was turned on tells nobody.
func (w *waking) seen(on bool, now time.Time) {
	w.mu.Lock()
	defer w.mu.Unlock()
	if on && w.looked && !w.on {
		w.since = now
	}
	w.looked, w.on = true, on
}

// wake tells the supervisors of the tasks a round that began at start attached new lines to (read: the round's lines by
// id), and the leaders of the directions it found new standing instructions for, or holds the lines while a task's
// supervisor or a direction's leader was told less than wakeEvery ago.
func (t *Triage) wake(ctx context.Context, st Store, start time.Time, read map[int64]db.OwnerUtteranceRow, attached []db.TaskWordsLink,
	standings []standingLine) {
	if t.waker == nil || len(attached) == 0 && len(standings) == 0 {
		return
	}
	fresh := start.Add(-max(2*t.every(ctx), wakeFresh))
	t.waking.mu.Lock()
	defer t.waking.mu.Unlock()
	fresh = later(fresh, t.waking.since)
	ctx = context.WithoutCancel(ctx) // a round that lost its lease still tells what it found
	t.lead(ctx, fresh, standings)
	var tasks []string
	lines := map[string][]db.OwnerUtteranceRow{}
	for _, l := range attached {
		r, ok := read[l.UtteranceID]
		if !ok || r.At.Before(fresh) || backfilled(r.Evidence) {
			continue
		}
		if _, ok := lines[l.TaskID]; !ok {
			tasks = append(tasks, l.TaskID)
		}
		lines[l.TaskID] = append(lines[l.TaskID], r)
	}
	for _, task := range tasks {
		if last, ok := t.waking.told[task]; ok && t.now().Sub(last) < wakeEvery {
			if t.waitsOnOwner(ctx, st, task) != "" {
				t.waking.held[task] = append(t.waking.held[task], lines[task]...)
			}
			continue
		}
		t.tell(ctx, st, task, lines[task])
	}
}

// flush tells the lines held for each task whose supervisor, and each direction whose leader, was told wakeEvery ago
// or more.
func (t *Triage) flush(ctx context.Context) {
	if t.waker == nil {
		return
	}
	t.waking.mu.Lock()
	defer t.waking.mu.Unlock()
	if len(t.waking.leadHeld)+len(t.waking.held) == 0 {
		return
	}
	st := t.store()
	if st == nil {
		return
	}
	for d, lines := range t.waking.leadHeld {
		if t.now().Sub(t.waking.led[d]) >= wakeEvery {
			delete(t.waking.leadHeld, d)
			live, err := retained(ctx, st, "", lines, func(l standingLine) int64 { return l.row.ID })
			if err != nil {
				t.host.Logf("assistant: owner words triage: check held instructions: %v", err)
			} else if len(live) != 0 {
				t.tellLeader(ctx, d, live)
			}
		}
	}
	for task, lines := range t.waking.held {
		if t.now().Sub(t.waking.told[task]) < wakeEvery {
			continue
		}
		delete(t.waking.held, task)
		live, err := retained(ctx, st, task, lines, func(l db.OwnerUtteranceRow) int64 { return l.ID })
		if err != nil {
			t.host.Logf("assistant: owner words triage: check held lines: %v", err)
		} else if len(live) != 0 {
			t.tell(ctx, st, task, live)
		}
	}
}

// tell tells task's supervisor lines in one message while the task is open and waits on the owner, but for those written
// in the supervisor's own conversation. Called with t.waking.mu held.
func (t *Triage) tell(ctx context.Context, st Store, task string, lines []db.OwnerUtteranceRow) {
	waiting := t.waitsOnOwner(ctx, st, task)
	if waiting == "" {
		return
	}
	supervisor := t.waker.Supervisor(ctx, task)
	lines = slices.DeleteFunc(slices.Clone(lines), func(r db.OwnerUtteranceRow) bool { return r.SessionID == supervisor })
	if supervisor == "" || len(lines) == 0 {
		return
	}
	slices.SortStableFunc(lines, func(a, b db.OwnerUtteranceRow) int { return a.At.Compare(b.At) })
	lines = lines[max(0, len(lines)-wakeLines):]
	loc := t.host.Location(ctx)
	w := prompts.OwnerWordsWake{Language: languageName(t.host.Lang(ctx)), Waiting: waiting}
	for _, r := range lines {
		w.Lines = append(w.Lines, prompts.OwnerWordsWakeLine{At: r.At.In(loc).Format("01-02 15:04"),
			Where: cmp.Or(r.ConversationTitle, r.TabTitle, r.Directory), Text: oneLine(r.Text, wakeText)})
	}
	if t.waking.told == nil {
		t.waking.told, t.waking.held = map[string]time.Time{}, map[string][]db.OwnerUtteranceRow{}
	}
	t.waking.told[task] = t.now()
	t.waker.WakeSupervisor(task, "line:"+strconv.FormatInt(lines[len(lines)-1].ID, 10), prompts.RenderOwnerWordsWake(w))
}

// lead tells the leader of each direction the new standing instructions found for it, but for those written in the
// leader's own conversation (a direction's id is its leader conversation's), or holds them while it was told less than
// wakeEvery ago. Called with t.waking.mu held.
func (t *Triage) lead(ctx context.Context, fresh time.Time, standings []standingLine) {
	var directions []string
	lines := map[string][]standingLine{}
	for _, s := range standings {
		if s.row.At.Before(fresh) || backfilled(s.row.Evidence) || s.row.SessionID == s.Direction {
			continue
		}
		if _, ok := lines[s.Direction]; !ok {
			directions = append(directions, s.Direction)
		}
		lines[s.Direction] = append(lines[s.Direction], s)
	}
	for _, d := range directions {
		if last, ok := t.waking.led[d]; ok && t.now().Sub(last) < wakeEvery {
			t.waking.leadHeld[d] = append(t.waking.leadHeld[d], lines[d]...)
			continue
		}
		t.tellLeader(ctx, d, lines[d])
	}
}

// tellLeader tells direction's leader conversation lines in one message, the newest wakeLines oldest first. Called with
// t.waking.mu held.
func (t *Triage) tellLeader(ctx context.Context, direction string, lines []standingLine) {
	lines = slices.Clone(lines)
	slices.SortStableFunc(lines, func(a, b standingLine) int { return a.row.At.Compare(b.row.At) })
	lines = lines[max(0, len(lines)-wakeLines):]
	loc := t.host.Location(ctx)
	w := prompts.OwnerWordsStanding{Language: languageName(t.host.Lang(ctx))}
	for _, s := range lines {
		w.Lines = append(w.Lines, prompts.OwnerWordsWakeLine{At: s.row.At.In(loc).Format("01-02 15:04"),
			Where: cmp.Or(s.row.ConversationTitle, s.row.TabTitle, s.row.Directory), Text: oneLine(s.row.Text, wakeText),
			Why: oneLine(s.Reason, wakeText)})
	}
	if t.waking.led == nil {
		t.waking.led, t.waking.leadHeld = map[string]time.Time{}, map[string][]standingLine{}
	}
	if t.waker.TellLeader(ctx, direction, "line:"+strconv.FormatInt(lines[len(lines)-1].row.ID, 10), prompts.RenderOwnerWordsStanding(w)) {
		t.waking.led[direction] = t.now()
	}
}

// oneLine is text on one line, cut to most characters.
func oneLine(text string, most int) string {
	return strings.Join(strings.Fields(textfmt.Clip(text, most)), " ")
}

// waitsOnOwner is what open task waits on of the owner (db.WaitingKindOwnerDecision or db.WaitingKindOwnerAction), ""
// for nothing (or a task it cannot read): its waiting_kind, else the owner's decision while an owner ask is open on it,
// marked or not (#33400): execution state waiting_owner or, where none is recorded, a pending needs_user review.
func (t *Triage) waitsOnOwner(ctx context.Context, st Store, task string) string {
	todo, err := withTimeout(ctx, func(ctx context.Context) (*db.TodoRow, error) { return st.GetTodo(ctx, task) })
	if err != nil || todo == nil || todo.DoneAt != nil {
		return ""
	}
	if todo.WaitingKind == db.WaitingKindOwnerDecision || todo.WaitingKind == db.WaitingKindOwnerAction {
		return todo.WaitingKind
	}
	s, err := withTimeout(ctx, func(ctx context.Context) (db.TodoStateRow, error) { return st.ReadTodoState(ctx, task) })
	if err == nil && (s.State.ExecutionState == "waiting_owner" || s.State.ExecutionState == "" && s.SupervisionState == "needs_user") {
		return db.WaitingKindOwnerDecision
	}
	return ""
}

// backfilled says the line's evidence marks it written by the backfill (`assistant owner-utterances backfill`).
func backfilled(evidence json.RawMessage) bool {
	var e struct {
		Backfill bool `json:"backfill"`
	}
	_ = json.Unmarshal(evidence, &e)
	return e.Backfill
}

func later(a, b time.Time) time.Time {
	if b.After(a) {
		return b
	}
	return a
}
