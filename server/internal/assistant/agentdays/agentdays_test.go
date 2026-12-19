package agentdays

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/assistant/platform/platformtest"
	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/proto"
)

var day = time.Date(2026, 12, 2, 0, 0, 0, 0, time.UTC)

func at(hour, minute int) time.Time {
	return day.Add(time.Duration(hour)*time.Hour + time.Duration(minute)*time.Minute)
}

func user(seq int, ts time.Time, text string) proto.Item {
	return proto.Item{ID: fmt.Sprint("u", seq), Seq: seq, TS: ts, Role: "user", Kind: proto.KindText, Text: text}
}

func reply(seq int, ts time.Time, text string) proto.Item {
	return proto.Item{ID: fmt.Sprint("a", seq), Seq: seq, TS: ts, Role: "assistant", Kind: proto.KindText, Text: text}
}

func narrate(seq int, ts time.Time, text string) proto.Item {
	it := reply(seq, ts, text)
	it.Narration = true
	return it
}

func turnEnd(seq int, ts time.Time) proto.Item {
	return proto.Item{ID: fmt.Sprint("t", seq), Seq: seq, TS: ts, Role: "system", Kind: turnEndKind,
		TurnDuration: &proto.TurnDuration{DurationMS: 1000, Source: "claude_turn_duration"}}
}

func lines(turns []turn) string {
	var b []string
	for _, t := range turns {
		b = append(b, t.at.Format("15:04")+" "+t.line)
	}
	return strings.Join(b, " | ")
}

// A turn ends at its turn-end marker (Claude Code's and Codex's), or at the next typed line for a runtime that writes
// none; its line is the last reply that is not narration, the closeout's account when there is one, and the turns
// that end outside the window are not the day's.
func TestTurnsOfADay(t *testing.T) {
	closeoutReply := "All done.\n<closeout status=\"done\" merged=\"yes\" deployed=\"n/a\">\ndid: Rewrote the sign-in screen.\n" +
		"did: Added two tests.\nverified: go test ./... passes\n</closeout>"
	blocked := "Stopped.\n<closeout status=\"blocked\" merged=\"no\" deployed=\"no\">\ndid: Drafted the migration.\n" +
		"waiting: the owner's go-ahead\n</closeout>"
	errorItem := reply(41, at(16, 1), "API Error: overloaded")
	errorItem.IsError = true
	items := []proto.Item{
		user(1, at(-1, 0), "Yesterday's request."),
		reply(2, at(-1, 5), "Yesterday's answer."),
		turnEnd(3, at(-1, 6)),
		user(10, at(9, 0), "Fix the sign-in screen."),
		narrate(11, at(9, 1), "Looking at the screen first."),
		reply(12, at(9, 30), closeoutReply),
		turnEnd(13, at(9, 31)),
		user(20, at(10, 0), "And the migration?"),
		reply(21, at(10, 20), blocked),
		turnEnd(22, at(10, 21)),
		user(30, at(11, 0), "Plan the release."),
		narrate(31, at(11, 5), "Only narration came out of this turn."),
		turnEnd(32, at(11, 6)),
		user(35, at(12, 0), "Summarise the release."),
		reply(36, at(12, 10), "The real answer."),
		narrate(37, at(12, 11), "Narration written after it."),
		turnEnd(38, at(12, 12)),
		user(40, at(16, 0), "Try again."),
		errorItem,
		turnEnd(42, at(16, 2)),
		user(50, at(23, 50), "Late request."),
		reply(51, at(23, 55), "Answered  in\n\nseveral   lines."),
		turnEnd(52, at(24, 5)), // tomorrow
	}
	got := lines(turnsOf(items, day, day.AddDate(0, 0, 1), true))
	want := "09:31 Rewrote the sign-in screen. Added two tests. | 10:21 blocked: Drafted the migration. | " +
		"11:06 Only narration came out of this turn. | 12:12 The real answer."
	if got != want {
		t.Fatalf("turns:\n got %s\nwant %s", got, want)
	}

	// No turn-end marker (another runtime): the next typed line ends the turn; the last one ends with the session's
	// idle state, and stays open while it works.
	plain := []proto.Item{
		user(1, at(9, 0), "First."), reply(2, at(9, 10), "First done."),
		user(3, at(10, 0), "Second."), reply(4, at(10, 30), "Second done."),
	}
	if got := lines(turnsOf(plain, day, day.AddDate(0, 0, 1), true)); got != "09:10 First done. | 10:30 Second done." {
		t.Fatalf("idle without markers: %s", got)
	}
	if got := lines(turnsOf(plain, day, day.AddDate(0, 0, 1), false)); got != "09:10 First done." {
		t.Fatalf("working without markers: %s", got)
	}

	// Trailing narration-only turn on an idle session without turn-end markers.
	narrationOnly := []proto.Item{
		user(1, at(9, 0), "First."), narrate(2, at(9, 10), "First narration."),
		user(3, at(10, 0), "Second."), narrate(4, at(10, 30), "Second narration."),
	}
	if got := lines(turnsOf(narrationOnly, day, day.AddDate(0, 0, 1), true)); got != "09:10 First narration. | 10:30 Second narration." {
		t.Fatalf("idle narration-only without markers: %s", got)
	}
	if got := lines(turnsOf(narrationOnly, day, day.AddDate(0, 0, 1), false)); got != "09:10 First narration." {
		t.Fatalf("working narration-only without markers: %s", got)
	}
	long := lineOf(strings.Repeat("word ", 200))
	if n := len([]rune(long)); n > lineRunes+1 || strings.Contains(long, "  ") {
		t.Fatalf("a long reply: %d runes %q", n, long[:40])
	}
}

func TestAgentName(t *testing.T) {
	cases := []struct {
		name string
		s    proto.Session
		want string
	}{
		{name: "unix custom", s: proto.Session{Title: "Web sign-in", Cwd: "/home/u/web"}, want: "Web sign-in"},
		{name: "unix default", s: proto.Session{Title: "web", Cwd: "/home/u/web"}, want: ""},
		{name: "unix trailing slash", s: proto.Session{Title: "web", Cwd: "/home/u/web/"}, want: ""},
		{name: "windows default", s: proto.Session{Title: "web", Cwd: `C:\Users\alice\web`}, want: ""},
		{name: "windows trailing backslash", s: proto.Session{Title: "web", Cwd: `C:\Users\alice\web\`}, want: ""},
		{name: "windows mixed slash default", s: proto.Session{Title: "web", Cwd: `C:/Users/alice/web/`}, want: ""},
		{name: "windows unc default", s: proto.Session{Title: "web", Cwd: `\\server\share\web`}, want: ""},
		{name: "windows drive root default", s: proto.Session{Title: `\`, Cwd: `C:\`}, want: ""},
		{name: "windows custom", s: proto.Session{Title: "Fix parser", Cwd: `C:\Users\alice\web`}, want: "Fix parser"},
		{name: "claude default", s: proto.Session{Title: "Claude Code", Cwd: "/home/u/web"}, want: ""},
		{name: "empty cwd keeps custom title", s: proto.Session{Title: "Scratch", Cwd: ""}, want: "Scratch"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := agentName(tc.s); got != tc.want {
				t.Fatalf("agentName(title=%q, cwd=%q) = %q, want %q", tc.s.Title, tc.s.Cwd, got, tc.want)
			}
		})
	}
}

// pick spreads the day across the Agents: each one's latest turn first, at most turnsPerAgent each, until the limit,
// then oldest first.
func TestPickEveryAgentFirst(t *testing.T) {
	busy := agent{name: "busy", dir: "/b"}
	for i := range 10 {
		busy.turns = append(busy.turns, turn{at: at(8+i, 0), line: fmt.Sprint("busy ", i)})
	}
	quiet := agent{name: "quiet", dir: "/q", turns: []turn{{at: at(7, 0), line: "quiet 0"}}}
	third := agent{name: "third", dir: "/t", turns: []turn{{at: at(12, 0), line: "third 0"}, {at: at(13, 0), line: "third 1"}}}
	text := func(ls []conclusion) string {
		var b []string
		for _, l := range ls {
			b = append(b, l.Line)
		}
		return strings.Join(b, ",")
	}
	if got := text(pick([]agent{busy, quiet, third}, 4)); got != "quiet 0,third 1,busy 8,busy 9" {
		t.Fatalf("limit 4: %s", got)
	}
	if got := text(pick([]agent{busy, quiet, third}, 100)); got != "quiet 0,third 0,third 1,busy 6,busy 7,busy 8,busy 9" {
		t.Fatalf("at most %d each: %s", turnsPerAgent, got)
	}
}

// host is platformtest's base with the computers' Agent sessions.
type host struct {
	*platformtest.FakeBase
	mu       sync.Mutex
	sessions map[string][]proto.Session
	asked    []string
}

func (h *host) AgentSessions(machine string, since time.Time) []proto.Session {
	var out []proto.Session
	for _, c := range h.sessions[machine] {
		if !c.UpdatedAt.Before(since) {
			out = append(out, c)
		}
	}
	return out
}

// The day read end to end over the base: every reachable computer's Agent sessions changed since the day began, read
// back page by page only until the day's start, a session in a space left out, a computer that cannot be reached not
// asked.
func TestLinesReadsTheAgentsConversations(t *testing.T) {
	h := &host{FakeBase: platformtest.NewBase(t), sessions: map[string][]proto.Session{
		"mac": {
			{SessionID: "web", Title: "Web sign-in", Cwd: "/home/u/web", UpdatedAt: at(20, 0), Status: proto.StatusIdle},
			{SessionID: "health", Title: "Runs", Cwd: "/home/u/x", Space: "health", UpdatedAt: at(20, 0), Status: proto.StatusIdle},
			{SessionID: "old", Title: "Old", Cwd: "/home/u/old", UpdatedAt: day.Add(-48 * time.Hour), Status: proto.StatusIdle},
		},
		"studio": {{SessionID: "api", Cwd: "/home/u/api", UpdatedAt: at(20, 0), Status: proto.StatusIdle}},
	}}
	h.SetDevices(assistantwire.Device{ID: "mac", Name: "Mac", Online: true, Reachable: true},
		assistantwire.Device{ID: "studio", Name: "Studio"})
	// 30 turns of the web session, five items each, the first two days before: pages of 500 hold them all, so a page
	// size of 20 is served to make the read page.
	var web []proto.Item
	seq := 0
	for i := range 30 {
		ts := at(-30+i*2, 0) // from 30 hours before the day, one turn every two hours
		seq++
		web = append(web, user(seq, ts, fmt.Sprint("Turn ", i)))
		seq++
		web = append(web, reply(seq, ts.Add(10*time.Minute), fmt.Sprint("Did turn ", i, ".")))
		seq++
		web = append(web, turnEnd(seq, ts.Add(11*time.Minute)))
	}
	h.HandleCalls(func(_ context.Context, machine, method string, params any) (any, error) {
		request := params.(pageRequest)
		session := request.SessionID
		h.mu.Lock()
		h.asked = append(h.asked, fmt.Sprint(machine, "/", session, " before ", request.BeforeSeq))
		h.mu.Unlock()
		if method != assistantwire.DeviceSessionItems || machine != "mac" || session != "web" {
			return nil, errors.New("not served")
		}
		before := request.BeforeSeq
		end := len(web)
		if before > 0 {
			end = before - 1
		}
		start := max(0, end-20)
		return map[string]any{"items": web[start:end], "has_more": start > 0}, nil
	})
	got := New(h).Lines(context.Background(), day, day.AddDate(0, 0, 1), 150)
	if len(got) != turnsPerAgent || got[0].Agent != "Web sign-in" || got[0].Dir != "/home/u/web" ||
		got[turnsPerAgent-1].Line != "Did turn 26." || got[0].Line != "Did turn 23." {
		t.Fatalf("lines %+v", got)
	}
	// Three pages back reach before the day: the read stops there, the health session and the old one are never
	// asked, nor is the studio, which cannot be reached.
	h.mu.Lock()
	defer h.mu.Unlock()
	if strings.Join(h.asked, "; ") != "mac/web before 0; mac/web before 71; mac/web before 51" {
		t.Fatalf("asked %v", h.asked)
	}
}
