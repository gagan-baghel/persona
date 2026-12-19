package supervisepure

import (
	"cmp"
	"slices"
	"strings"
	"time"

	"github.com/nwverse/persona/server/internal/proto"
)

// spinLines bounds the activity lines a stretch remembers; a line past it counts as a new one.
const spinLines = 64

// SpinWatch is what the hub saw of one agent since its last progress.
type SpinWatch struct {
	since      time.Time // the stretch began: when the agent was first seen, or its last progress
	progressAt time.Time // the last real progress or message, unlike since, never merely the first observation
	lastCall   time.Time // the latest tool call's ActivityAt
	seen       time.Time // when the agent was last observed
	calls      int       // tool calls seen in the stretch
	waits      int       // of them, waits or repeats
	lines      map[string]int
	plan       bool // a plan was seen: planDone and planCur hold
	planDone   int
	planCur    string
	postPR     bool // an open delivery PR was created or is associated with the task

	bgSeen bool // background work was observed at least once
	bg     BgProgressSnap
	step   int // the latest step its reports named
}

func (w *SpinWatch) Restart(now time.Time) {
	w.since, w.progressAt, w.calls, w.waits, w.lines = now, now, 0, 0, nil
}

// Observe counts each activity once. The caller serializes access per session.
func (w *SpinWatch) Observe(c proto.Session, now time.Time, running func(proto.Workflow) bool) {
	if p := c.Plan; p != nil {
		if w.plan && (p.Done > w.planDone || p.Current != w.planCur) {
			w.Restart(now)
		}
		w.plan, w.planDone, w.planCur = true, p.Done, p.Current
	}
	curBG := BackgroundProgressSnapshot(c, running)
	if w.bgSeen && BackgroundProgressed(w.bg, curBG) {
		w.Restart(now)
	}
	w.bgSeen, w.bg = true, curBG
	if c.ActivityAt == nil || c.Activity == "" || !c.ActivityAt.After(w.lastCall) {
		return
	}
	w.lastCall = *c.ActivityAt
	line := strings.TrimSpace(c.Activity)
	switch kind := ActivityCall(line); {
	case kind == CallProgress:
		w.Restart(now)
	default:
		key := ActivityKey(line)
		if key == "act_github_read" && (w.postPR || w.lines[line] > 0) || kind == CallNeutral && w.postPR {
			kind = CallWait
		}
		if kind == CallNeutral && w.lines[line] == 0 {
			w.noteLine(line)
			return
		}
		w.calls++
		if kind == CallWait || w.lines[line] > 0 {
			w.waits++
		}
		w.noteLine(line)
	}
}

func (w *SpinWatch) noteLine(line string) {
	if w.lines == nil {
		w.lines = map[string]int{}
	}
	if _, ok := w.lines[line]; ok || len(w.lines) < spinLines {
		w.lines[line]++
	}
}

// TopLines are the n activity lines seen most in the stretch, the most first: what it keeps doing.
func (w *SpinWatch) TopLines(n int) string {
	type seen struct {
		line  string
		count int
	}
	list := make([]seen, 0, len(w.lines))
	for l, c := range w.lines {
		list = append(list, seen{l, c})
	}
	slices.SortFunc(list, func(a, b seen) int { return cmp.Or(b.count-a.count, strings.Compare(a.line, b.line)) })
	out := make([]string, 0, n)
	for i := 0; i < len(list) && i < n; i++ {
		out = append(out, list[i].line)
	}
	return strings.Join(out, "; ")
}

func NewSpinWatch(now time.Time) *SpinWatch { return &SpinWatch{since: now, seen: now} }

func (w *SpinWatch) MarkSeen(now time.Time)                          { w.seen = now }
func (w *SpinWatch) Expired(now time.Time, limit time.Duration) bool { return now.Sub(w.seen) > limit }

func (w *SpinWatch) Report(now time.Time, evidence, step int) {
	if evidence > 0 || step > w.step {
		w.Restart(now)
	}
	w.step = max(step, w.step)
}

// A shared session must use the delivery status of the current task.
func (w *SpinWatch) BindDelivery(open bool) { w.postPR = open }

func (w *SpinWatch) Latest(at time.Time, spinning bool) time.Time {
	if spinning && w.since.After(at) {
		at = w.since
	}
	if w.progressAt.After(at) {
		return w.progressAt
	}
	return at
}

func (w *SpinWatch) Matches(key, session string) bool { return key == SpinKey(session, w.since) }
func SpinKey(session string, since time.Time) string {
	return session + "@" + since.UTC().Format(time.RFC3339Nano)
}

func (w *SpinWatch) Check(now time.Time, minimum int, after, postPR, silent time.Duration) (time.Time, int, int, bool) {
	if w.postPR {
		after = postPR
	}
	eligible := w.calls >= minimum && w.waits*5 >= w.calls*4 && now.Sub(w.since) >= after && now.Sub(w.lastCall) <= silent
	return w.since, w.calls, w.waits, eligible
}

func (w *SpinWatch) HasCounts(calls, waits int) bool { return w.calls == calls && w.waits == waits }
func (w *SpinWatch) ActivityCheckpoint() (time.Time, int) {
	if w == nil {
		return time.Time{}, -1
	}
	return w.lastCall, w.calls
}
