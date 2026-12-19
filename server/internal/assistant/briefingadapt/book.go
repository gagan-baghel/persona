package briefingadapt

import (
	"maps"
	"strings"
	"sync"
	"time"

	"github.com/nwverse/persona/server/internal/modapi"
)

type book struct {
	mu        sync.Mutex
	byTask    map[string]modapi.BriefRun
	bySession map[string]sessionRun
	mirrors   map[string]mirrorReceipt
}

type sessionRun struct {
	modapi.BriefRun
	occurrence string
}

type mirrorReceipt struct {
	turn      string
	claimedAt time.Time
}

func (book *book) lockAndPrune() time.Time {
	book.mu.Lock()
	if book.byTask == nil {
		book.byTask = make(map[string]modapi.BriefRun)
		book.bySession = make(map[string]sessionRun)
		book.mirrors = make(map[string]mirrorReceipt)
	}
	cutoff := time.Now().Add(-Keep)
	maps.DeleteFunc(book.byTask, func(_ string, run modapi.BriefRun) bool { return !run.Facts.At.After(cutoff) })
	maps.DeleteFunc(book.bySession, func(_ string, run sessionRun) bool { return !run.Facts.At.After(cutoff) })
	maps.DeleteFunc(book.mirrors, func(_ string, receipt mirrorReceipt) bool { return !receipt.claimedAt.After(cutoff) })
	return cutoff
}

func (r *Runner) SetTaskRun(taskID string, run *modapi.BriefRun) {
	cutoff := r.book.lockAndPrune()
	defer r.book.mu.Unlock()
	if run == nil || run.Facts == nil || !run.Facts.At.After(cutoff) {
		delete(r.book.byTask, taskID)
		return
	}
	r.book.byTask[taskID] = *run
}

func (r *Runner) SetSessionRun(session string, run *modapi.BriefRun) {
	cutoff := r.book.lockAndPrune()
	defer r.book.mu.Unlock()
	if run == nil || run.MirrorTurn != r.book.mirrors[session].turn {
		delete(r.book.mirrors, session)
	}
	if run == nil || run.Facts == nil || !run.Facts.At.After(cutoff) {
		delete(r.book.bySession, session)
		return
	}
	r.book.bySession[session] = sessionRun{BriefRun: *run}
}

func (r *Runner) ofTask(id string) *modapi.BriefRun {
	r.book.lockAndPrune()
	defer r.book.mu.Unlock()
	run, ok := r.book.byTask[id]
	if !ok {
		return nil
	}
	return &run
}

func (r *Runner) of(session string) *modapi.BriefRun {
	return r.book.forOccurrence(modapi.BriefScheduleRun{SessionID: session})
}

func (book *book) forOccurrence(scheduled modapi.BriefScheduleRun) *modapi.BriefRun {
	book.lockAndPrune()
	defer book.mu.Unlock()
	run, ok := book.bySession[scheduled.SessionID]
	if !ok || scheduled.RefID != "" && run.occurrence != "" && run.occurrence != FallbackID(scheduled.RefID, scheduled.Due) {
		return nil
	}
	return &run.BriefRun
}

func (r *Runner) HasSession(session string) bool { return r.of(session) != nil }

func (r *Runner) SessionRun(session string) *modapi.BriefRun { return r.of(session) }

func (r *Runner) TaskRunCount() int {
	r.book.lockAndPrune()
	defer r.book.mu.Unlock()
	return len(r.book.byTask)
}

func (r *Runner) attach(scheduled modapi.BriefScheduleRun) *modapi.BriefRun {
	id, session := scheduled.RefID, scheduled.SessionID
	book := &r.book
	book.lockAndPrune()
	defer book.mu.Unlock()
	run, ok := book.byTask[id]
	if !ok || session == "" {
		return nil
	}
	delete(book.byTask, id)
	delete(book.mirrors, session)
	bound := sessionRun{BriefRun: run}
	if !run.FallbackOnly || scheduled.ID != "" {
		bound.occurrence = FallbackID(id, scheduled.Due)
	}
	book.bySession[session] = bound
	return &run
}

func (r *Runner) ClaimMirror(session, asked, turn string, cut bool) (*modapi.BriefRun, string, bool) {
	if r == nil {
		return nil, "", false
	}
	scheduled := strings.HasPrefix(strings.TrimSpace(r.stripContext(asked)), "⏰")
	run, claimed := r.book.takeMirror(session, turn, scheduled && !cut)
	if run == nil {
		return nil, "", claimed
	}
	key := r.admit("mirror", run.occurrence)
	if key == "" {
		return nil, "", true
	}
	return &run.BriefRun, key, false
}

func (book *book) takeMirror(session, turn string, eligible bool) (*sessionRun, bool) {
	book.lockAndPrune()
	defer book.mu.Unlock()
	run, ok := book.bySession[session]
	if !ok {
		receipt, claimed := book.mirrors[session]
		return nil, claimed && receipt.turn == turn
	}
	if run.MirrorTurn != "" {
		return nil, run.MirrorTurn == turn
	}
	if run.FallbackOnly || !eligible {
		return nil, false
	}
	run.MirrorTurn = turn
	book.bySession[session] = run
	book.mirrors[session] = mirrorReceipt{turn: turn, claimedAt: time.Now()}
	return &run, false
}

func (book *book) takePush(session string) (*sessionRun, bool) {
	book.lockAndPrune()
	defer book.mu.Unlock()
	run, ok := book.bySession[session]
	if !ok || run.FallbackOnly || run.Pushed {
		return nil, run.Pushed
	}
	run.Pushed = true
	book.bySession[session] = run
	return &run, false
}
