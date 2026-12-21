package infotag

import (
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/proto"
)

// replayEvent is one turn of the replay: its conversation, when it starts, how long it runs, and its words; kind names
// the automation that started it ("" the owner). A turn starts with a send (assistant.send carries the conversation's
// categories, putConversationCategories), as every turn does, the background ones included; a queued one starts by
// itself when the turn before it ends (a message that arrived while that one ran).
type replayEvent struct {
	sid      string
	at, took time.Duration
	kind     string
	ask      string
	queued   bool
}

// replayDay is two hours of a busy owner's assistant: three bursts of chat in the main conversation, with Persona's
// task notices and supervision results arriving in it every five minutes (some while it works), the background
// supervisor's round every three minutes, a scheduled task every twenty minutes, a short chat in the health track,
// a chat in a private track whose defaults are every category, and an old main-space conversation that carries every
// category already.
func replayDay() []replayEvent {
	var day []replayEvent
	chats := []string{"Plan the week.", "What is on Monday?", "Move the dentist to Friday.", "Pay the bank invoice.",
		"Draft the reply to Sam.", "Thanks!"}
	for burst, start := range []time.Duration{5 * time.Minute, 50 * time.Minute, 95 * time.Minute} {
		at := start
		for i, ask := range chats {
			day = append(day, replayEvent{sid: "c-main", at: at, took: 15 * time.Second, ask: ask + " (" + strconv.Itoa(burst) + "." + strconv.Itoa(i) + ")"})
			if i == 2 { // a task notice arrives while this turn runs
				day = append(day, replayEvent{sid: "c-main", at: at + 15*time.Second, took: 10 * time.Second, kind: proto.SourceNotice,
					ask: "Task done " + strconv.Itoa(burst) + ": the meeting notes are out.", queued: true})
				at += 10 * time.Second
			}
			at += 15*time.Second + time.Duration(20+15*i)*time.Second // the reply, then reading and typing
		}
	}
	for i := range 24 {
		kind := proto.SourceNotice
		if i%2 == 1 {
			kind = proto.SourceSupervision
		}
		day = append(day, replayEvent{sid: "c-main", at: time.Duration(i)*5*time.Minute + 2*time.Minute, took: 10 * time.Second, kind: kind,
			ask: "Task update " + strconv.Itoa(i) + ": the doctor's booking script passed its checks."})
	}
	for i := range 40 {
		day = append(day, replayEvent{sid: "c-bg", at: time.Duration(i)*3*time.Minute + time.Minute, took: 20 * time.Second,
			kind: proto.SourceSupervision, ask: "Supervision round " + strconv.Itoa(i) + ": two tasks running, one waiting on review."})
	}
	for i := range 6 {
		day = append(day, replayEvent{sid: "c-task", at: time.Duration(i)*20*time.Minute + 7*time.Minute, took: 30 * time.Second,
			kind: proto.SourceScheduledTask, ask: "Scheduled run " + strconv.Itoa(i) + ": check the salary transfer status."})
	}
	for i, ask := range []string{"I slept badly.", "Log 20 minutes of walking.", "Remind me of the medicine.", "Thanks.", "Bye."} {
		day = append(day, replayEvent{sid: "c-health", at: 30*time.Minute + time.Duration(i)*45*time.Second, took: 10 * time.Second, ask: ask})
	}
	for i, ask := range []string{"Note the loan terms.", "And the clinic's number.", "Thanks."} {
		day = append(day, replayEvent{sid: "c-all", at: 40*time.Minute + time.Duration(i)*time.Minute, took: 10 * time.Second, ask: ask})
	}
	for i := range 8 {
		day = append(day, replayEvent{sid: "c-old", at: 20*time.Minute + time.Duration(i)*10*time.Minute, took: 10 * time.Second,
			ask: "Another note " + strconv.Itoa(i) + " on the house move."})
	}
	slices.SortStableFunc(day, func(a, b replayEvent) int { return int(a.at - b.at) })
	return day
}

// replayResult is what one conversation's replay asked of the model.
type replayResult struct {
	calls     int      // model calls
	sendCalls int      // of them, made while a send waited for them
	cats      []string // the conversation's categories at the end
}

// replay runs one conversation's turns (in time order, none overlapping) on a fresh tagging: each turn's send, its end,
// and the settle timer a minute after it, then an hour more. Every send must carry at least the categories of every
// word already in the conversation, and at the end the conversation must carry exactly them.
func replay(t *testing.T, turns []replayEvent) replayResult {
	x := newTagging(t)
	sid := turns[0].sid
	x.h.spaces["c-task"], x.h.spaces["c-old"] = "", ""
	x.h.SetSessions(machine, proto.Session{SessionID: sid, Space: x.h.spaces[sid], Assistant: true, Status: proto.StatusIdle})
	if sid == "c-old" {
		if err := x.c.tagConversation(t.Context(), sid, fakeCategories, ByModel, ""); err != nil {
			t.Fatal(err)
		}
	}
	truth := slices.Clone(x.h.floors[x.h.spaces[sid]])
	if sid == "c-old" {
		truth = slices.Clone(fakeCategories)
	}
	learn := func(text string) {
		for cat, words := range modelWords {
			if slices.ContainsFunc(words, func(w string) bool { return strings.Contains(strings.ToLower(text), w) }) && !slices.Contains(truth, cat) {
				truth = append(truth, cat)
			}
		}
	}
	working := func(on bool) {
		status := proto.StatusIdle
		if on {
			status = proto.StatusWorking
		}
		x.h.SetSessions(machine, proto.Session{SessionID: sid, Space: x.h.spaces[sid], Assistant: true, Status: status})
	}
	var r replayResult
	now := time.Duration(0)
	var settles []time.Duration
	until := func(at time.Duration) { // moves on to at, running the settle timers that come due
		for len(settles) > 0 && settles[0] <= at {
			settles = settles[1:]
			x.c.TurnSettled(t.Context(), machine, sid)
		}
		now = at
	}
	for i, ev := range turns {
		if !ev.queued {
			until(ev.at)
			before := x.model.calls()
			cats, unknown := x.send(sid)
			r.sendCalls += x.model.calls() - before
			if unknown {
				t.Fatalf("%s at %v: a send carried categories_unknown", sid, ev.at)
			}
			for _, cat := range truth {
				if !slices.Contains(cats, cat) {
					t.Fatalf("%s at %v: a send carried %q, without %s which the conversation holds", sid, ev.at, cats, cat)
				}
			}
		}
		working(true)
		until(now + ev.took)
		reply := "Done: " + ev.ask
		x.tr.write(sid, turn{kind: ev.kind, title: autoTurn(ev.kind, "", "").title, ask: ev.ask, reply: reply})
		learn(ev.ask + " " + reply)
		working(i+1 < len(turns) && turns[i+1].queued) // a queued turn starts at once
		x.ended(sid)
		settles = append(settles, now+time.Minute)
	}
	until(now + time.Hour)
	if x.h.waiting.Has(sid) {
		t.Fatalf("%s still waits after the replay", sid)
	}
	r.calls, r.cats = x.model.calls(), x.categories(sid)
	slices.Sort(truth)
	if !slices.Equal(r.cats, truth) {
		t.Fatalf("%s ends with %q, want %q", sid, r.cats, truth)
	}
	return r
}

// Replaying the same two hours: before the covered skip, info.tag was asked once per turn that ended idle (a turn that
// ended while the next ran was not tagged by itself). A conversation tagging can still add to is tagged exactly so
// still; one that already carries every category (a track whose defaults are every category, an old conversation
// tagged with all of them) asks no model. No send carries less than the conversation holds, and every conversation
// ends with the categories its words carry. Each conversation runs alone, to say where the calls go.
func TestReplayCallCountDrops(t *testing.T) {
	day := replayDay()
	var totalBefore, totalNow, totalSend int
	for _, sid := range []string{"c-main", "c-bg", "c-task", "c-health", "c-all", "c-old"} {
		var turns []replayEvent
		background, queued := 0, 0
		for _, ev := range day {
			if ev.sid != sid {
				continue
			}
			turns = append(turns, ev)
			if ev.kind != "" {
				background++
			}
			if ev.queued {
				queued++
			}
		}
		before := len(turns) - queued
		got := replay(t, turns)
		t.Logf("replay %-8s %2d turns (%2d background, %d queued): %2d info.tag calls before, %2d now (%d made in a send)",
			sid, len(turns), background, queued, before, got.calls, got.sendCalls)
		want := before
		if sid == "c-all" || sid == "c-old" {
			want = 0
		}
		if got.calls != want || got.sendCalls != 0 {
			t.Errorf("%s: %d info.tag calls (%d in a send), want %d and none in a send", sid, got.calls, got.sendCalls, want)
		}
		totalBefore += before
		totalNow += got.calls
		totalSend += got.sendCalls
	}
	t.Logf("replay total: %d info.tag calls before; %d now (%.0f%% fewer, %d made in a send)",
		totalBefore, totalNow, 100*float64(totalBefore-totalNow)/float64(totalBefore), totalSend)
}
