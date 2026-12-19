package kb

import (
	"context"
	"fmt"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/nwverse/persona/sdk/go/history"
)

// windowEngine is an engine over a fresh store in UTC whose clock is clock, for the chat window tests that archive
// through Ingest (its messages must be recent: Engine.textCutoff).
func windowEngine(t *testing.T, clock *syncClock, m Model) *Engine {
	t.Helper()
	st, err := NewStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	st.zone = time.UTC
	e := &Engine{Store: st, Model: m, Owner: "me", Logf: func(string, ...any) {}, Pacing: DefaultPacing}
	e.clock = clock.Now
	return e
}

// drainCompressions runs the chats due at the clock until none is, a minute apart, and returns how many it ran; more
// than limit fails the test (a window that does not get further).
func drainCompressions(t *testing.T, e *Engine, clock *syncClock, limit int, id string) int {
	t.Helper()
	calls := 0
	for due := e.DueForCompression(clock.Now()); len(due) > 0; due = e.DueForCompression(clock.Now()) {
		if calls++; calls > limit {
			c := mustChat(t, e, id)
			t.Fatalf("still due after %d compressions: covered_until=%v pending=%d compress_more=%v", limit, c.CoveredUntil, c.Pending, c.CompressMore)
		}
		if err := e.Compress(context.Background(), due[0]); err != nil {
			t.Fatal(err)
		}
		clock.Advance(time.Minute)
	}
	return calls
}

// A message archived after newer ones (written after them in its day file, its minute reopening the coverage) is
// read: the windows go by time, not by where the lines are in the file, so one that stops at the late minute does not
// start and stop there again at every round.
func TestCompressWindowReadsALateMessageWrittenAfterNewerOnes(t *testing.T) {
	t0 := time.Now().UTC().Truncate(24 * time.Hour).Add(10 * time.Hour)
	clock := &syncClock{now: t0}
	m := &recordingPacingModel{}
	e := windowEngine(t, clock, m)
	src := &bytesDownloadSource{named: "chat"}
	sc := SourceChat{ID: "late-1", Name: "Late", Kind: "group"}
	id := ChatID("chat", sc.ID)
	ingest := func(msgs ...SourceMessage) {
		t.Helper()
		if _, err := e.Ingest(context.Background(), src, sc, msgs); err != nil {
			t.Fatal(err)
		}
	}

	ingest(SourceMessage{ID: "m0", SenderID: "u1", SenderName: "Sam", Text: "hello", At: t0})
	clock.Set(t0.Add(compressQuiet + time.Minute))
	if err := e.Compress(context.Background(), mustChat(t, e, id)); err != nil {
		t.Fatal(err)
	}
	ingest(SourceMessage{ID: "m1", SenderID: "u1", SenderName: "Sam", Text: "AT_1005 " + strings.Repeat("a", 15000), At: t0.Add(5 * time.Minute)})
	clock.Set(t0.Add(4 * time.Hour))
	if err := e.Compress(context.Background(), mustChat(t, e, id)); err != nil {
		t.Fatal(err)
	}
	if c := mustChat(t, e, id); c.Pending != 0 || c.CompressMore {
		t.Fatalf("after 10:05: pending=%d compress_more=%v", c.Pending, c.CompressMore)
	}

	// 10:03 arrives now: appended after 10:05 in the day file, the coverage reopened back to 10:03.
	ingest(SourceMessage{ID: "m2", SenderID: "u2", SenderName: "Lee", Text: "LATE_1003 " + strings.Repeat("b", 15000), At: t0.Add(3 * time.Minute)})
	clock.Set(t0.Add(8 * time.Hour))
	calls := drainCompressions(t, e, clock, 3, id)
	if all := strings.Join(m.chatUsers, "\n"); !strings.Contains(all, "LATE_1003") {
		t.Fatalf("the late message never reached the model in %d calls", calls)
	}
	if c := mustChat(t, e, id); c.Pending != 0 || c.CompressMore {
		t.Fatalf("after the late message: pending=%d compress_more=%v", c.Pending, c.CompressMore)
	}

	// Three minutes in the file out of order: 10:12, 10:15, then 10:13. Nothing is passed over.
	ingest(SourceMessage{ID: "m3", SenderID: "u1", SenderName: "Sam", Text: "AT_1012 " + strings.Repeat("c", 15000), At: t0.Add(12 * time.Minute)},
		SourceMessage{ID: "m4", SenderID: "u1", SenderName: "Sam", Text: "AT_1015 " + strings.Repeat("d", 15000), At: t0.Add(15 * time.Minute)})
	ingest(SourceMessage{ID: "m5", SenderID: "u2", SenderName: "Lee", Text: "AT_1013 " + strings.Repeat("e", 5000), At: t0.Add(13 * time.Minute)})
	clock.Set(t0.Add(12 * time.Hour))
	before := len(m.chatUsers)
	drainCompressions(t, e, clock, 3, id)
	read := strings.Join(m.chatUsers[before:], "\n")
	for _, want := range []string{"AT_1012", "AT_1013", "AT_1015"} {
		if strings.Count(read, want) != 1 {
			t.Errorf("%s read %d times, want once:\n%.300s", want, strings.Count(read, want), read)
		}
	}
}

// A backlog read in several windows goes on at once only through the messages there were when its first window read:
// long messages that keep coming meanwhile wait for the pacing (fewer than chat_min_lines, the chat not quiet, inside
// chat_min_interval), instead of keeping the windows going at every round.
func TestCompressWindowGoesOnOnlyThroughItsBacklog(t *testing.T) {
	clock := &syncClock{now: pacingStart().Add(9 * time.Hour)}
	m := &recordingPacingModel{}
	e := pacingEngine(t, t.TempDir(), &pacingClock{now: clock.Now()}, m, DefaultPacing())
	e.clock = clock.Now
	pacingChat(t, e, "c-trickle", "alpha", clock.Now())
	write := func(at time.Time, text string) {
		t.Helper()
		c := mustChat(t, e, "c-trickle")
		if err := e.Store.AppendMessages(c, []Line{{At: at, Sender: "Sam", Text: text}}); err != nil {
			t.Fatal(err)
		}
		c = mustChat(t, e, "c-trickle")
		c.Pending++
		c.LastAt = at
		if err := e.Store.PutChat(c); err != nil {
			t.Fatal(err)
		}
	}

	write(clock.Now(), "first")
	clock.Advance(compressQuiet + time.Minute)
	if err := e.Compress(context.Background(), mustChat(t, e, "c-trickle")); err != nil {
		t.Fatal(err)
	}
	t0 := mustChat(t, e, "c-trickle").CompressedAt
	for i := range 10 { // 30 KB in its cooldown: more than one call reads
		write(t0.Add(time.Duration(10+i)*time.Minute), fmt.Sprintf("backlog-%d %s", i, strings.Repeat("x", 3000)))
	}
	clock.Set(t0.Add(3 * time.Hour))
	if err := e.Compress(context.Background(), mustChat(t, e, "c-trickle")); err != nil {
		t.Fatal(err)
	}
	if c := mustChat(t, e, "c-trickle"); !c.CompressMore {
		t.Fatal("the first window read the whole backlog")
	}

	// A 25 KB message every two minutes for ten minutes.
	calls := 1
	for round := 1; round <= 5; round++ {
		clock.Advance(time.Minute)
		write(clock.Now(), fmt.Sprintf("%s fresh-%d.", strings.Repeat("y", 25000), round)) // a cut keeps a message's end
		clock.Advance(time.Minute)
		if due := e.DueForCompression(clock.Now()); len(due) == 1 {
			if err := e.Compress(context.Background(), due[0]); err != nil {
				t.Fatal(err)
			}
			calls++
		}
	}
	if calls != 2 {
		t.Fatalf("%d compressions in the ten minutes after the backlog's first, want 2 (the backlog's second, then none)", calls)
	}
	c := mustChat(t, e, "c-trickle")
	if c.CompressMore || c.Pending != 5 || !c.CoveredUntil.Equal(t0.Add(20*time.Minute)) {
		t.Fatalf("after the backlog: compress_more=%v pending=%d covered_until=%v, want false, 5, %v", c.CompressMore, c.Pending, c.CoveredUntil, t0.Add(20*time.Minute))
	}
	read := strings.Join(m.chatUsers, "\n")
	for i := range 10 {
		if n := strings.Count(read, fmt.Sprintf("backlog-%d ", i)); n != 1 {
			t.Errorf("backlog-%d read %d times, want once", i, n)
		}
	}

	// The new messages are not lost: once the chat is quiet past chat_min_interval, they are read, a backlog of their
	// own (25 KB each: a window each).
	clock.Set(t0.Add(6*time.Hour + compressQuiet))
	before := len(m.chatUsers)
	drainCompressions(t, e, clock, 6, "c-trickle")
	read = strings.Join(m.chatUsers[before:], "\n")
	for round := 1; round <= 5; round++ {
		if !strings.Contains(read, fmt.Sprintf("fresh-%d.", round)) {
			t.Errorf("fresh-%d never read", round)
		}
	}
	if c := mustChat(t, e, "c-trickle"); c.Pending != 0 || c.CompressMore {
		t.Fatalf("at the end: pending=%d compress_more=%v", c.Pending, c.CompressMore)
	}
}

// A reaction to the first of 60 short messages (3 KB in all) reopens the coverage back to it, and the next compression
// reads from there: the message and its reaction reach the model, not only the newest pending count of messages.
func TestCompressWindowReadsAReactionToAnOldMessage(t *testing.T) {
	t0 := time.Now().UTC().Truncate(24 * time.Hour).Add(9 * time.Hour)
	clock := &syncClock{now: t0}
	m := &recordingPacingModel{}
	e := windowEngine(t, clock, m)
	src := &bytesDownloadSource{named: "chat"}
	sc := SourceChat{ID: "rx-60", Name: "Team Decisions", Kind: "group"}
	id := ChatID("chat", sc.ID)

	msgs := []SourceMessage{{ID: "m-00", SenderID: "u1", SenderName: "Alice", Text: "SHIP_ON_FRIDAY?", At: t0}}
	for i := 1; i < 60; i++ {
		msgs = append(msgs, SourceMessage{ID: fmt.Sprintf("m-%02d", i), SenderID: "u2", SenderName: "Bob", Text: fmt.Sprintf("short chatter %02d", i), At: t0.Add(time.Duration(i) * time.Minute)})
	}
	if _, err := e.Ingest(context.Background(), src, sc, msgs); err != nil {
		t.Fatal(err)
	}
	clock.Set(t0.Add(75 * time.Minute))
	if err := e.Compress(context.Background(), mustChat(t, e, id)); err != nil {
		t.Fatal(err)
	}
	if _, err := e.Ingest(context.Background(), src, sc, []SourceMessage{{ID: "m-00", SenderID: "u1", SenderName: "Alice", At: t0, Text: "SHIP_ON_FRIDAY?",
		ReactionsUpdated: true, Reactions: []history.SourceReaction{{Key: "THUMBSUP", Label: "Approved", Count: 1}}}}); err != nil {
		t.Fatal(err)
	}
	if c := mustChat(t, e, id); c.Pending != 1 || !c.CoveredUntil.Equal(t0) {
		t.Fatalf("after the reaction: pending=%d covered_until=%v, want 1 and %v", c.Pending, c.CoveredUntil, t0)
	}
	clock.Set(t0.Add(5 * time.Hour))
	before := len(m.chatUsers)
	if calls := drainCompressions(t, e, clock, 1, id); calls != 1 {
		t.Fatalf("%d compressions, want 1", calls)
	}
	if read := strings.Join(m.chatUsers[before:], "\n"); !strings.Contains(read, "SHIP_ON_FRIDAY") || !strings.Contains(read, "THUMBSUP") {
		t.Fatalf("the reacted message or its reaction did not reach the model:\n%.400s", read)
	}
	if c := mustChat(t, e, id); c.Pending != 0 || c.CompressMore {
		t.Fatalf("after: pending=%d compress_more=%v", c.Pending, c.CompressMore)
	}
}

// A minute longer than a whole call that comes after lines without a time (a day file edited by hand, or an old one:
// the archive writes every message with its time) is cut to its newest part as one alone is: the untimed lines go with
// every read of their day, so a window that stopped before the minute would read only them, again at every round.
func TestCompressWindowCutsALongMinuteAfterUntimedLines(t *testing.T) {
	t0 := time.Now().UTC().Truncate(24 * time.Hour).Add(9 * time.Hour)
	clock := &syncClock{now: t0}
	m := &recordingPacingModel{}
	e := windowEngine(t, clock, m)
	pacingChat(t, e, "untimed", "alpha", t0)
	say(t, e, "untimed", t0, 1)
	clock.Advance(compressQuiet + time.Minute)
	if err := e.Compress(context.Background(), mustChat(t, e, "untimed")); err != nil {
		t.Fatal(err)
	}

	day, at := t0.Format("2006-01-02"), t0.Add(15*time.Minute)
	body := fmt.Sprintf("# alpha · %s\n\n- an untimed note\n- %s Sam: %s END_OF_LONG\n", day, at.Format("15:04"), strings.Repeat("U", 25000))
	if err := os.WriteFile(e.Store.path(KindChat, "untimed", "messages", day+".md"), []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	c := mustChat(t, e, "untimed")
	c.Pending, c.LastAt = 1, at
	if err := e.Store.PutChat(c); err != nil {
		t.Fatal(err)
	}
	clock.Set(t0.Add(4 * time.Hour))
	before := len(m.chatUsers)
	if calls := drainCompressions(t, e, clock, 2, "untimed"); calls != 1 {
		t.Fatalf("%d compressions, want 1", calls)
	}
	if read := strings.Join(m.chatUsers[before:], "\n"); !strings.Contains(read, "END_OF_LONG") {
		t.Fatalf("the long minute's newest part did not reach the model:\n%.300s", read)
	}
	if c := mustChat(t, e, "untimed"); c.Pending != 0 || c.CompressMore {
		t.Fatalf("after: pending=%d compress_more=%v", c.Pending, c.CompressMore)
	}
}
