package agentwait

import (
	"encoding/json"
	"math"
	"strings"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/proto"
	"github.com/nwverse/persona/server/internal/transcript"
	"pgregory.net/rapid"
)

// This file is a local property-based verification of the hard system invariants that agentwait's
// polling gate and transcript observer promise. The random sequences deliberately allow reordering,
// repetition, stalled or backwards clocks, status jumps, stale events after a terminal state and
// noisy text. Oracles below encode the contracts in words (the required invariants), not the
// production branch structure.

var rapidBase = time.Date(2026, 12, 18, 12, 0, 0, 0, time.UTC)

func rapidStatus(t *rapid.T) string {
	return rapid.OneOf(
		rapid.Just(proto.StatusWorking),
		rapid.Just(proto.StatusIdle),
		rapid.Just(proto.StatusDone),
		rapid.Just(proto.StatusInterrupted),
		rapid.Just(proto.StatusOffline),
	).Draw(t, "status")
}

// rapidSnapKey is the contract-relevant projection of a live session snapshot. It mirrors the
// fields the gate is allowed to react to, with the same zero-time normalization the wire uses.
type rapidSnapKey struct {
	status              string
	rev                 int64
	updatedAt           int64
	lastText            string
	pendingInteractions int
}

func rapidKeyOf(c proto.Session) rapidSnapKey {
	var updated int64
	if !c.UpdatedAt.IsZero() {
		updated = c.UpdatedAt.UnixNano()
	}
	return rapidSnapKey{
		status:              c.Status,
		rev:                 c.Rev,
		updatedAt:           updated,
		lastText:            c.LastText,
		pendingInteractions: c.PendingInteractions,
	}
}

// drawSession builds a session whose watched fields are independently held or changed, including
// zero timestamps and arbitrary text.
func drawSession(t *rapid.T) proto.Session {
	return proto.Session{
		Status:              rapidStatus(t),
		Rev:                 rapid.Int64Range(0, 1000).Draw(t, "rev"),
		UpdatedAt:           drawClockTS(t, rapidBase),
		LastText:            rapid.String().Draw(t, "lastText"),
		PendingInteractions: rapid.IntRange(0, 4).Draw(t, "pending"),
	}
}

func drawClockTS(t *rapid.T, base time.Time) time.Time {
	switch rapid.IntRange(0, 3).Draw(t, "tsKind") {
	case 0:
		return time.Time{}
	case 1:
		return base
	case 2:
		return base.Add(time.Duration(rapid.Int64Range(-5000, 5000).Draw(t, "ms")) * time.Millisecond)
	default:
		return base.Add(time.Duration(rapid.Int64Range(-24, 24).Draw(t, "h")) * time.Hour)
	}
}

func drawFallback(t *rapid.T) time.Duration {
	switch rapid.IntRange(0, 5).Draw(t, "fbKind") {
	case 0:
		return 0
	case 1:
		return -time.Second
	case 2:
		return time.Nanosecond
	case 3:
		return time.Second
	case 4:
		return FallbackPollMultiplier * time.Second
	default:
		return time.Duration(rapid.Int64Range(1, 3600).Draw(t, "fbSec")) * time.Second
	}
}

type rapidTarget struct{ machine, session string }

// pollGateSM is an independent minimal reference model of the gate's observable contract. It tracks
// only the history the test itself drove; its expectations are the named invariants in the task.
type pollGateSM struct {
	gate    PollGate
	now     time.Time
	targets []rapidTarget

	hasSnap bool
	recM    string
	recS    string
	recAt   time.Time
	recKey  rapidSnapKey
	nw      int
}

func newPollGateSM() *pollGateSM {
	return &pollGateSM{
		now: rapidBase,
		targets: []rapidTarget{
			{machine: "box-a", session: "s1"},
			{machine: "box-a", session: "s2"},
			{machine: "box-b", session: "s1"},
			{machine: "", session: "s3"},
		},
	}
}

func (m *pollGateSM) target(t *rapid.T) rapidTarget {
	return m.targets[rapid.IntRange(0, len(m.targets)-1).Draw(t, "target")]
}

// Check runs after every action: the gate's observable HasRead must agree with the model.
func (m *pollGateSM) Check(t *rapid.T) {
	t.Helper()
	if m.gate.HasRead() != m.hasSnap {
		t.Fatalf("HasRead=%v but reference model hasSnap=%v", m.gate.HasRead(), m.hasSnap)
	}
}

// Advance moves the virtual clock: frozen, tiny step, exact-ish boundary, forward jump or backward.
func (m *pollGateSM) Advance(t *rapid.T) {
	switch rapid.IntRange(0, 6).Draw(t, "clock") {
	case 0:
		// stall
	case 1:
		m.now = m.now.Add(time.Nanosecond)
	case 2:
		m.now = m.now.Add(time.Duration(rapid.Int64Range(1, 1000).Draw(t, "ms")) * time.Millisecond)
	case 3:
		m.now = m.now.Add(time.Second)
	case 4:
		m.now = m.now.Add(FallbackPollMultiplier * time.Second)
	case 5:
		m.now = m.now.Add(time.Duration(rapid.Int64Range(1, 48).Draw(t, "h")) * time.Hour)
	case 6:
		m.now = m.now.Add(-time.Duration(rapid.Int64Range(1, 48).Draw(t, "h")) * time.Hour)
	}
}

// ShouldRead drives one decision and checks the clause that governs it.
func (m *pollGateSM) ShouldRead(t *rapid.T) {
	t.Helper()
	tg := m.target(t)
	fb := drawFallback(t)
	c := drawSession(t)
	got := m.gate.ShouldRead(tg.machine, tg.session, m.now, fb, c)
	key := rapidKeyOf(c)

	switch {
	case !m.hasSnap || tg.machine != m.recM || tg.session != m.recS:
		// First read, target switch, or a read invalidated by Record(hasSnap=false): never miss.
		if !got {
			t.Fatalf("first/switch/invalidated read suppressed: target=%q/%q hasSnap=%v rec=%q/%q now=%v fb=%v snap=%+v",
				tg.machine, tg.session, m.hasSnap, m.recM, m.recS, m.now, fb, c)
		}
	case fb <= 0 || m.now.Sub(m.recAt) >= fb:
		// Fallback floor: non-positive fallback or elapsed interval must always read.
		if !got {
			t.Fatalf("fallback floor suppressed read: now=%v lastRead=%v elapsed=%v fb=%v",
				m.now, m.recAt, m.now.Sub(m.recAt), fb)
		}
	case key.status == proto.StatusWorking:
		want := m.recKey.status != proto.StatusWorking || key.pendingInteractions != m.recKey.pendingInteractions
		if got != want {
			t.Fatalf("working rule mismatch: got=%v want=%v recStatus=%q recPending=%d curPending=%d",
				got, want, m.recKey.status, m.recKey.pendingInteractions, key.pendingInteractions)
		}
	case key != m.recKey:
		// A changed non-working snapshot must read immediately.
		if !got {
			t.Fatalf("changed non-working snapshot suppressed: rec=%+v cur=%+v", m.recKey, key)
		}
	default:
		// Unchanged non-working snapshot inside the fallback window: one immediate retry then suppress.
		want := m.nw < 1
		if got != want {
			t.Fatalf("unchanged non-working throttle mismatch: got=%v want=%v nw=%d", got, want, m.nw)
		}
	}
}

// RecordSnap records a completed read with a live snapshot and advances the reference counter.
func (m *pollGateSM) RecordSnap(t *rapid.T) {
	t.Helper()
	tg := m.target(t)
	c := drawSession(t)
	m.gate.Record(tg.machine, tg.session, m.now, c, true)
	key := rapidKeyOf(c)
	if m.hasSnap && tg.machine == m.recM && tg.session == m.recS && key == m.recKey && key.status != proto.StatusWorking {
		m.nw++
	} else {
		m.nw = 0
	}
	m.hasSnap = true
	m.recM, m.recS, m.recAt, m.recKey = tg.machine, tg.session, m.now, key
}

// RecordMissing records a read that returned no live session snapshot: it invalidates the gate.
func (m *pollGateSM) RecordMissing(t *rapid.T) {
	t.Helper()
	tg := m.target(t)
	m.gate.Record(tg.machine, tg.session, m.now, proto.Session{}, false)
	m.hasSnap = false
	m.nw = 0
}

// TestRapidPollGateStateMachine interleaves reads, records, clocks, targets and snapshots at random.
func TestRapidPollGateStateMachine(t *testing.T) {
	rapid.Check(t, func(t *rapid.T) {
		sm := newPollGateSM()
		t.Repeat(rapid.StateMachineActions(sm))
	})
}

// TestRapidPollGateNonWorkingRetryBound pins the quantitative "one immediate retry, then suppress"
// promise on a fixed unchanged non-working snapshot, with time kept inside the fallback window.
func TestRapidPollGateNonWorkingRetryBound(t *testing.T) {
	rapid.Check(t, func(t *rapid.T) {
		status := rapid.OneOf(
			rapid.Just(proto.StatusIdle), rapid.Just(proto.StatusDone),
			rapid.Just(proto.StatusInterrupted), rapid.Just(proto.StatusOffline),
		).Draw(t, "status")
		fbTicks := rapid.IntRange(8, 200).Draw(t, "fbTicks")
		fb := time.Duration(fbTicks) * time.Millisecond

		var g PollGate
		base := rapidBase
		snap := proto.Session{Status: status, Rev: 7, UpdatedAt: base, LastText: "settled"}
		g.Record("m", "s", base, snap, true)

		// The first decision on the unchanged snapshot is the single immediate flush retry.
		retryAt := base.Add(2 * time.Millisecond)
		if !g.ShouldRead("m", "s", retryAt, fb, snap) {
			t.Fatalf("first unchanged %s read must be allowed as the one retry", status)
		}
		g.Record("m", "s", retryAt, snap, true) // consume the retry read

		// Every later unchanged decision before the fallback deadline must be suppressed.
		lastRec := retryAt
		for k := 1; k <= 6; k++ {
			now := lastRec.Add(time.Duration(k) * time.Millisecond)
			if now.Sub(lastRec) >= fb {
				break
			}
			if g.ShouldRead("m", "s", now, fb, snap) {
				t.Fatalf("second+ unchanged %s read at +%dms inside fallback must be suppressed", status, k)
			}
		}

		// At the fallback boundary the floor must fire again.
		if !g.ShouldRead("m", "s", lastRec.Add(fb), fb, snap) {
			t.Fatalf("fallback boundary must read for unchanged %s", status)
		}
	})
}

// TestRapidPollGateWorkingRules checks the working-state suppression and wake transitions.
func TestRapidPollGateWorkingRules(t *testing.T) {
	rapid.Check(t, func(t *rapid.T) {
		fb := time.Duration(rapid.IntRange(10, 500).Draw(t, "fbMs")) * time.Millisecond
		var g PollGate
		base := rapidBase
		working := proto.Session{Status: proto.StatusWorking, Rev: 1, UpdatedAt: base, LastText: "step 1"}
		if !g.ShouldRead("m", "s", base, fb, working) {
			t.Fatal("first working read must happen")
		}
		g.Record("m", "s", base, working, true)

		// Rev/UpdatedAt/LastText ticks while still working and pending unchanged are suppressed.
		tick := base.Add(time.Millisecond)
		changing := working
		changing.Rev = rapid.Int64Range(2, 100).Draw(t, "rev")
		changing.UpdatedAt = tick
		changing.LastText = rapid.String().Draw(t, "text")
		if g.ShouldRead("m", "s", tick, fb, changing) {
			t.Fatal("working metadata-only tick inside fallback must be suppressed")
		}

		// A pending-interaction change wakes immediately.
		pending := changing
		pending.PendingInteractions = rapid.IntRange(1, 9).Draw(t, "pending")
		if !g.ShouldRead("m", "s", tick, fb, pending) {
			t.Fatal("pending interaction change must wake a working read")
		}
		g.Record("m", "s", tick, pending, true)

		// Leaving working and coming back to working is a fresh entry and must read.
		done := proto.Session{Status: proto.StatusDone, Rev: 9, UpdatedAt: tick.Add(time.Second)}
		if !g.ShouldRead("m", "s", tick.Add(time.Second), fb, done) {
			t.Fatal("working -> non-working transition must read")
		}
		g.Record("m", "s", tick.Add(time.Second), done, true)
		backWorking := proto.Session{Status: proto.StatusWorking, Rev: 10, UpdatedAt: tick.Add(2 * time.Second)}
		if !g.ShouldRead("m", "s", tick.Add(2*time.Second), fb, backWorking) {
			t.Fatal("re-entry into working must read")
		}
	})
}

// rapidItem builds one transcript item with a role/kind profile chosen by the test.
func drawRapidItem(t *rapid.T, inputID string, ts time.Time) proto.Item {
	role := rapid.OneOf(
		rapid.Just("user"), rapid.Just("assistant"), rapid.Just("system"), rapid.Just(""),
	).Draw(t, "role")
	kind := rapid.OneOf(
		rapid.Just(proto.KindText), rapid.Just(proto.KindNotice), rapid.Just(proto.KindToolUse),
		rapid.Just(proto.KindToolResult), rapid.Just(proto.KindThinking), rapid.Just(proto.KindVisualization),
		rapid.Just(proto.KindRecap), rapid.Just("turn_duration"), rapid.Just("model_change"),
	).Draw(t, "kind")
	it := proto.Item{
		ID:          rapid.OneOf(rapid.Just(""), rapid.StringMatching(`[a-z]{1,8}`)).Draw(t, "id"),
		Role:        role,
		Kind:        kind,
		Text:        rapid.String().Draw(t, "text"),
		TS:          ts,
		ClientMsgID: rapid.OneOf(rapid.Just(""), rapid.Just(inputID), rapid.StringMatching(`m[0-9]{1,3}`)).Draw(t, "cmid"),
	}
	it.Narration = rapid.Bool().Draw(t, "narration")
	it.IsError = rapid.Bool().Draw(t, "isError")
	it.Wake = rapid.Bool().Draw(t, "wake")
	it.CodexHeartbeatQuiet = rapid.Bool().Draw(t, "quiet")
	it.FullSize = rapid.OneOf(rapid.Just(0), rapid.IntRange(1, 50000)).Draw(t, "fullSize")
	if rapid.Bool().Draw(t, "refusal") {
		it.ModelRefusal = &proto.ModelRefusal{Subtype: "model_refusal_fallback"}
	}
	if rapid.Bool().Draw(t, "turnDur") {
		it.TurnDuration = &proto.TurnDuration{Source: "agy_turn_end"}
	}
	if rapid.Bool().Draw(t, "injected") {
		it.Injected = &proto.Injected{}
	}
	return it
}

// TestRapidObserveSafetyInvariants throws arbitrary, out-of-order, stale and noisy transcripts at
// Observe and checks the never-false-attribution / never-false-completion hard invariants.
func TestRapidObserveSafetyInvariants(t *testing.T) {
	rapid.Check(t, func(t *rapid.T) {
		inputID := rapid.OneOf(rapid.Just(""), rapid.StringMatching(`[a-z]{2,10}`)).Draw(t, "inputID")
		n := rapid.IntRange(0, 40).Draw(t, "n")
		items := make([]proto.Item, 0, n)
		for i := 0; i < n; i++ {
			ts := rapidBase.Add(time.Duration(rapid.Int64Range(-3600, 3600).Draw(t, "sec")) * time.Second)
			if rapid.Bool().Draw(t, "zeroTS") {
				ts = time.Time{}
			}
			items = append(items, drawRapidItem(t, inputID, ts))
		}
		c := proto.Session{
			Status:    rapidStatus(t),
			UpdatedAt: drawClockTS(t, rapidBase),
			Agent:     rapid.OneOf(rapid.Just(""), rapid.Just("agy"), rapid.Just("claude"), rapid.Just("codex")).Draw(t, "agent"),
			Launcher:  rapid.OneOf(rapid.Just(""), rapid.Just("agy"), rapid.Just("claude")).Draw(t, "launcher"),
		}

		state, reply, _, ok := Observe(items, inputID, c)

		// Zero/empty input id can never match.
		if inputID == "" && ok {
			t.Fatalf("Observe(%q) returned ok for empty inputID: state=%q", inputID, state)
		}

		firstMatch := -1
		for i := range items {
			if items[i].Role == "user" && items[i].ClientMsgID == inputID && inputID != "" {
				firstMatch = i
				break
			}
		}
		if firstMatch < 0 && ok {
			t.Fatalf("Observe returned ok without any item carrying inputID %q", inputID)
		}

		// A non-matching plain user text after the first match blocks attribution outright.
		blocked := false
		if firstMatch >= 0 {
			for j := firstMatch + 1; j < len(items); j++ {
				if items[j].Role == "user" && items[j].Kind == proto.KindText && items[j].ClientMsgID != inputID {
					blocked = true
					break
				}
			}
		}
		if blocked && ok {
			t.Fatalf("Observe confirmed after a successor plain user message: state=%q reply=%q", state, reply)
		}

		// A live working session can never be confirmed.
		if c.Status == proto.StatusWorking && ok {
			t.Fatalf("Observe returned ok for StatusWorking: state=%q", state)
		}

		if !ok {
			return
		}
		switch state {
		case "completed":
			assertCompletedFreshness(t, items, reply, c)
		case "interrupted":
			if c.Status != proto.StatusInterrupted && c.Status != proto.StatusOffline {
				t.Fatalf("interrupted state returned for status %q", c.Status)
			}
			if reply != "" {
				t.Fatalf("interrupted must carry no confirmed reply, got %q", reply)
			}
		default:
			t.Fatalf("unexpected ok state %q", state)
		}
	})
}

// assertCompletedFreshness checks the stale-snapshot and genuine-reply postconditions on a positive
// completion: the returned text must be a real answer and the completion must be backed by a fresh
// snapshot or a legal end marker.
func assertCompletedFreshness(t *rapid.T, items []proto.Item, reply string, c proto.Session) {
	t.Helper()
	if strings.TrimSpace(reply) == "" {
		t.Fatal("completed with empty reply")
	}
	var chosen *proto.Item
	for i := range items {
		it := &items[i]
		if it.Role == "assistant" && it.Kind == proto.KindText && !it.Narration && it.Text == reply {
			if !it.IsError && it.ModelRefusal == nil && !it.CodexHeartbeatQuiet &&
				!assistantwire.CutOff(it.Text) && !(it.FullSize == 0 && transcript.ReplyPlaceholder(it.Text)) {
				chosen = it
			}
		}
	}
	if chosen == nil {
		t.Fatalf("completed reply %q is not a genuine non-error assistant text item", reply)
	}
	if chosen.ID == "" || chosen.TS.IsZero() {
		t.Fatalf("completed reply lacks id/timestamp: %+v", chosen)
	}
	fresh := !c.UpdatedAt.Before(chosen.TS)
	if !fresh {
		if key, end := transcript.LastTurnEndForSession(c, items); key != "" && !end.Before(chosen.TS) {
			fresh = true
		}
	}
	if !fresh {
		t.Fatalf("completed on stale snapshot: updatedAt=%v replyTS=%v reply=%q", c.UpdatedAt, chosen.TS, reply)
	}
}

// TestRapidObserveConstructedTurns builds a known-good turn and randomly adds safe or blocking
// tails, proving both positive completion and the noise rejection are real.
func TestRapidObserveConstructedTurns(t *testing.T) {
	rapid.Check(t, func(t *rapid.T) {
		inputID := "corr-" + rapid.StringMatching(`[a-z0-9]{4}`).Draw(t, "id")
		base := rapidBase
		input := proto.Item{ID: "in", Role: "user", Kind: proto.KindText, ClientMsgID: inputID, Text: "please do it", TS: base}
		good := proto.Item{ID: "r1", Role: "assistant", Kind: proto.KindText, Text: "the answer is forty two", TS: base.Add(time.Second)}
		items := []proto.Item{input, good}

		// Random safe presentation tails must not disturb completion.
		safeTails := []proto.Item{
			{ID: "v1", Role: "assistant", Kind: proto.KindVisualization, TS: base.Add(2 * time.Second)},
			{ID: "rc", Kind: proto.KindRecap, TS: base.Add(2 * time.Second)},
			{Role: "system", Kind: "model_change", TS: base.Add(2 * time.Second)},
			{ID: "n", Role: "system", Kind: proto.KindNotice, Text: "ordinary status", TS: base.Add(2 * time.Second)},
		}
		for _, idx := range rapid.SliceOfN(rapid.IntRange(0, len(safeTails)-1), 0, len(safeTails)).Draw(t, "safe") {
			items = append(items, safeTails[idx])
		}
		if rapid.Bool().Draw(t, "endMarker") {
			items = append(items, proto.Item{ID: "end", Role: "system", Kind: "turn_duration", TS: base.Add(3 * time.Second)})
		}

		status := rapid.OneOf(rapid.Just(proto.StatusDone), rapid.Just(proto.StatusIdle)).Draw(t, "status")
		// UpdatedAt is fresh in the happy case, sometimes exactly at the reply timestamp.
		updated := good.TS
		if rapid.Bool().Draw(t, "ahead") {
			updated = good.TS.Add(time.Duration(rapid.Int64Range(0, 60).Draw(t, "s")) * time.Second)
		}
		c := proto.Session{Status: status, UpdatedAt: updated}

		state, reply, _, ok := Observe(items, inputID, c)
		if !ok || state != "completed" || reply != good.Text {
			t.Fatalf("clean turn not completed: ok=%v state=%q reply=%q", ok, state, reply)
		}

		// Now append one active/polluting tail; completion must be refused.
		badTail := rapid.OneOf(
			rapid.Just(proto.Item{ID: "tu", Role: "assistant", Kind: proto.KindToolUse, ToolName: "Bash", TS: base.Add(4 * time.Second)}),
			rapid.Just(proto.Item{ID: "th", Role: "assistant", Kind: proto.KindThinking, Text: "planning", TS: base.Add(4 * time.Second)}),
			rapid.Just(proto.Item{ID: "n", Role: "system", Kind: proto.KindNotice, IsError: true, Text: "Request failed", TS: base.Add(4 * time.Second)}),
			rapid.Just(proto.Item{ID: "e", Role: "assistant", Kind: proto.KindText, IsError: true, Text: "Connection reset", TS: base.Add(4 * time.Second)}),
			rapid.Just(proto.Item{ID: "nar", Role: "assistant", Kind: proto.KindText, Narration: true, Text: "thinking", TS: base.Add(4 * time.Second)}),
			rapid.Just(proto.Item{ID: "p", Role: "assistant", Kind: proto.KindText, Text: "No response requested.", TS: base.Add(4 * time.Second)}),
			rapid.Just(proto.Item{ID: "cut", Role: "assistant", Kind: proto.KindText, Text: "API Error: 529 overloaded", TS: base.Add(4 * time.Second)}),
			rapid.Just(proto.Item{ID: "later", Role: "user", Kind: proto.KindText, Text: "another question", TS: base.Add(5 * time.Second)}),
		).Draw(t, "badTail")
		polluted := append(append([]proto.Item{}, items...), badTail)
		if _, _, _, pollOK := Observe(polluted, inputID, c); pollOK {
			t.Fatalf("polluting tail %+v still confirmed completion", badTail)
		}
	})
}

// TestRapidFindInputCorrelation checks the exact-correlator and ambiguity isolation on realistic
// transcript rows (every user row carries a node-assigned id), with arbitrary order and repetition.
func TestRapidFindInputCorrelation(t *testing.T) {
	rapid.Check(t, func(t *rapid.T) {
		inputID := "corr-" + rapid.StringMatching(`[a-z0-9]{3}`).Draw(t, "id")
		n := rapid.IntRange(0, 25).Draw(t, "n")
		items := make([]proto.Item, 0, n)
		for i := 0; i < n; i++ {
			it := drawRapidItem(t, inputID, rapidBase.Add(time.Duration(i)*time.Second))
			// Force the role/kind relevant to correlation often enough.
			if rapid.Bool().Draw(t, "userText") {
				it.Role = "user"
				it.Kind = proto.KindText
			}
			// A real transcript user row always has an id; keep that domain invariant so the
			// ambiguity reference below stays unambiguous. Empty-id correlator rows are covered
			// separately by TestRapidFindInputEmptyIDEdge.
			if it.Role == "user" && it.ID == "" {
				it.ID = rapid.StringMatching(`u[0-9]{1,4}`).Draw(t, "uid")
			}
			items = append(items, it)
		}

		// Independent contract reference: the located input is the last exact correlator user row.
		// Once any located input exists, a later plain user text with a different correlator makes
		// attribution ambiguous. A non-matching text before the first located input is irrelevant.
		firstLocated := -1
		lastLocated := -1
		for i := range items {
			if items[i].Role == "user" && items[i].ClientMsgID == inputID && items[i].ID != "" {
				if firstLocated < 0 {
					firstLocated = i
				}
				lastLocated = i
			}
		}
		ambiguous := false
		if firstLocated >= 0 {
			for j := firstLocated + 1; j < len(items); j++ {
				if items[j].Role == "user" && items[j].Kind == proto.KindText && items[j].ClientMsgID != inputID {
					ambiguous = true
					break
				}
			}
		}
		wantOK := lastLocated >= 0 && !ambiguous

		got, ok := FindInput(items, inputID)
		if ok != wantOK {
			t.Fatalf("FindInput ok=%v want=%v (first=%d last=%d ambiguous=%v)", ok, wantOK, firstLocated, lastLocated, ambiguous)
		}
		if !ok {
			return
		}
		if got.Role != "user" || got.ClientMsgID != inputID || got.ID == "" {
			t.Fatalf("FindInput returned non-correlated item %+v", got)
		}
		// Safety postcondition: no non-matching plain user text may follow the returned input.
		for j := lastLocated + 1; j < len(items); j++ {
			if items[j].Role == "user" && items[j].Kind == proto.KindText && items[j].ClientMsgID != inputID {
				t.Fatalf("FindInput resolved %q despite successor plain user text at %d", got.ID, j)
			}
		}
	})
}

// TestRapidFindInputEmptyIDEdge pins the empty-id correlator handling: a match without an id is not
// a usable input, but a later valid correlator row is still returned (the empty row re-arms nothing
// unsafe, and Observe separately blocks on any intervening plain user text).
func TestRapidFindInputEmptyIDEdge(t *testing.T) {
	rapid.Check(t, func(t *rapid.T) {
		inputID := "corr-" + rapid.StringMatching(`[a-z0-9]{3}`).Draw(t, "id")
		items := []proto.Item{
			{ID: "", Role: "user", Kind: proto.KindText, ClientMsgID: inputID, TS: rapidBase},
		}
		if rapid.Bool().Draw(t, "validLater") {
			items = append(items, proto.Item{ID: "valid", Role: "user", Kind: proto.KindText, ClientMsgID: inputID, TS: rapidBase.Add(time.Second)})
		}
		got, ok := FindInput(items, inputID)
		if len(items) == 1 {
			if ok {
				t.Fatalf("empty-id-only correlator must not resolve: %+v", got)
			}
			return
		}
		if !ok || got.ID != "valid" {
			t.Fatalf("later valid correlator should resolve to it, got ok=%v %+v", ok, got)
		}
	})
}

// TestRapidMatchQuestionIsolation generates random cards and verifies every isolation bound.
func TestRapidMatchQuestionIsolation(t *testing.T) {
	rapid.Check(t, func(t *rapid.T) {
		machine := rapid.StringMatching(`[a-z]{1,6}`).Draw(t, "machine")
		session := rapid.StringMatching(`s[0-9]{1,3}`).Draw(t, "session")
		inputZero := rapid.Bool().Draw(t, "zeroTS")
		var inputTS time.Time
		if !inputZero {
			inputTS = rapidBase.Add(time.Duration(rapid.Int64Range(-7200, 7200).Draw(t, "sec")) * time.Second)
		}
		n := rapid.IntRange(0, 30).Draw(t, "n")
		cards := make([]proto.Interaction, 0, n)
		for i := 0; i < n; i++ {
			cards = append(cards, proto.Interaction{
				ID:        rapid.StringMatching(`ix[0-9]{1,4}`).Draw(t, "id"),
				MachineID: rapid.OneOf(rapid.Just(""), rapid.StringMatching(`[a-z]{1,6}`)).Draw(t, "machineID"),
				SessionID: rapid.OneOf(rapid.Just(session), rapid.StringMatching(`s[0-9]{1,3}`)).Draw(t, "sessionID"),
				Kind: rapid.OneOf(
					rapid.Just(proto.IxQuestion), rapid.Just(proto.IxElicitation),
					rapid.Just("approval"), rapid.Just("other"),
				).Draw(t, "kind"),
				Private:   rapid.Bool().Draw(t, "private"),
				CreatedAt: rapidBase.Add(time.Duration(rapid.Int64Range(-7200, 7200).Draw(t, "sec")) * time.Second),
			})
		}

		got, ok := MatchQuestion(cards, machine, session, inputTS)
		if inputTS.IsZero() {
			if ok {
				t.Fatalf("zero inputTS matched %+v", got)
			}
			return
		}
		qualifies := func(ix proto.Interaction) bool {
			return ix.SessionID == session &&
				(ix.MachineID == "" || ix.MachineID == machine) &&
				(ix.Kind == proto.IxQuestion || ix.Kind == proto.IxElicitation) &&
				!ix.Private &&
				!ix.CreatedAt.Before(inputTS)
		}
		anyQualifies := false
		for _, ix := range cards {
			if qualifies(ix) {
				anyQualifies = true
			}
		}
		if ok != anyQualifies {
			t.Fatalf("MatchQuestion ok=%v but existsQualifying=%v", ok, anyQualifies)
		}
		if ok {
			if got.Private || got.SessionID != session ||
				(got.MachineID != "" && got.MachineID != machine) ||
				got.CreatedAt.Before(inputTS) ||
				(got.Kind != proto.IxQuestion && got.Kind != proto.IxElicitation) {
				t.Fatalf("MatchQuestion returned an out-of-bounds card: %+v", got)
			}
		}
	})
}

// TestRapidWaitDurationBounds checks the parse/clamp contract over random and boundary integers.
func TestRapidWaitDurationBounds(t *testing.T) {
	edge := []int{0, 1, 49, 50, 51, 100, math.MaxInt32, math.MaxInt - 1, math.MaxInt, -1, -50, math.MinInt}
	rapid.Check(t, func(t *rapid.T) {
		seconds := rapid.OneOf(
			rapid.Int(),
			rapid.SampledFrom(edge),
		).Draw(t, "seconds")
		raw, err := json.Marshal(struct {
			Seconds int `json:"wait_seconds"`
		}{Seconds: seconds})
		if err != nil {
			t.Fatal(err)
		}
		got, perr := WaitDuration(raw)
		if seconds < 0 {
			if perr == nil || got != 0 {
				t.Fatalf("negative seconds %d: got %v err=%v, want error and zero", seconds, got, perr)
			}
			return
		}
		if perr != nil {
			t.Fatalf("nonnegative seconds %d rejected: %v", seconds, perr)
		}
		if got < 0 || got > MaxWait {
			t.Fatalf("WaitDuration(%d) = %v outside [0,%v]", seconds, got, MaxWait)
		}
		if seconds <= int(MaxWait/time.Second) && got != time.Duration(seconds)*time.Second {
			t.Fatalf("WaitDuration(%d) = %v, want exact", seconds, got)
		}
		if seconds > int(MaxWait/time.Second) && got != MaxWait {
			t.Fatalf("WaitDuration(%d) = %v, want clamp %v", seconds, got, MaxWait)
		}
	})

	// Malformed or wrong-typed payloads must error, never panic. An empty object or null is the valid zero.
	for _, raw := range []string{`not json`, `{"wait_seconds":"1"}`, `{"wait_seconds":0.5}`} {
		if _, err := WaitDuration(json.RawMessage(raw)); err == nil {
			t.Fatalf("WaitDuration(%s) unexpectedly succeeded", raw)
		}
	}
}
