package lark

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/botcard"
	"github.com/nwverse/persona/server/internal/i18n"
)

// ---- direct unit tests of the shared keyed coalescer ----

// fakeCoalescerDriver is a deterministic digestDriver[E] with a movable clock, recorded
// posts/updates/remembers and a manually fired timer queue.
type fakeCoalescerDriver[E any] struct {
	mu           sync.Mutex
	now          time.Time
	posts        []string // message ids returned by digestPost
	postKinds    []string // msg_type each successful post landed as, paired with posts
	postKind     string   // kind every successful post returns when kindQueue is empty; "" = unknown
	kindQueue    []string // optional per-post kinds, consumed in order (may include "")
	postAttempts int
	postErr      error
	postID       string // non-empty with postErr models an ambiguous post that returned a message id
	updateErr    error
	updateErrs   map[string]error // per-message-id update errors (wins over updateErr)
	updates      []string         // message ids edited
	remembers    []string
	timers       []func()
	logs         []string
	allowed      bool
}

func (d *fakeCoalescerDriver[E]) digestNow() time.Time {
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.now
}
func (d *fakeCoalescerDriver[E]) digestLater(_ time.Duration, f func()) {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.timers = append(d.timers, f)
}
func (d *fakeCoalescerDriver[E]) digestLog(format string, args ...any) {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.logs = append(d.logs, fmt.Sprintf(format, args...))
}
func (d *fakeCoalescerDriver[E]) renderFirst(_ context.Context, _ string, e E) (*botcard.Card, string) {
	return botcard.NewCard("first:"+fmt.Sprint(e), botcard.Blue, "first"), "fb"
}
func (d *fakeCoalescerDriver[E]) renderSummary(_ context.Context, _ string, entries []E, total int) (*botcard.Card, string) {
	return botcard.NewCard("summary:"+strconv.Itoa(total), botcard.Blue, "summary"), "fb"
}
func (d *fakeCoalescerDriver[E]) digestPost(_ context.Context, _ *botcard.Card, _ string) (string, string, error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.postAttempts++
	if d.postErr != nil {
		return d.postID, "", d.postErr
	}
	id := "p" + strconv.Itoa(len(d.posts)+1)
	d.posts = append(d.posts, id)
	kind := d.postKind
	if len(d.kindQueue) > 0 {
		kind = d.kindQueue[0]
		d.kindQueue = d.kindQueue[1:]
	}
	d.postKinds = append(d.postKinds, kind)
	return id, kind, nil
}
func (d *fakeCoalescerDriver[E]) digestUpdate(_ context.Context, messageID string, _ *botcard.Card) error {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.updates = append(d.updates, messageID)
	if err, ok := d.updateErrs[messageID]; ok {
		return err
	}
	return d.updateErr
}
func (d *fakeCoalescerDriver[E]) rememberFirst(_ context.Context, messageID, _ string, _ E) {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.remembers = append(d.remembers, "first:"+messageID)
}
func (d *fakeCoalescerDriver[E]) rememberSummary(_ context.Context, messageID, _ string) {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.remembers = append(d.remembers, "summary:"+messageID)
}
func (d *fakeCoalescerDriver[E]) flushContext(string) (context.Context, context.CancelFunc) {
	return context.Background(), func() {}
}
func (d *fakeCoalescerDriver[E]) flushAllowed(context.Context) bool { return d.allowed }

// fireTimers runs every queued callback once and drains the queue (callbacks may arm nothing in
// the fake unless the flush posts with arm=true, which the trailing flush does not).
func (d *fakeCoalescerDriver[E]) fireTimers() {
	d.mu.Lock()
	fs := append([]func(){}, d.timers...)
	d.timers = nil
	d.mu.Unlock()
	for _, f := range fs {
		f()
	}
}

func newTestCoalescer(t *testing.T) (*keyedCoalescer[string], *fakeCoalescerDriver[string], time.Time) {
	t.Helper()
	now := time.Unix(70_000, 0)
	d := &fakeCoalescerDriver[string]{now: now, allowed: true}
	c := newKeyedCoalescer[string](digestWindow, digestRenotify, digestMost, d)
	return c, d, now
}

func TestKeyedCoalescerIsolatesKeysAndEditsActiveCard(t *testing.T) {
	c, d, _ := newTestCoalescer(t)
	ctx := context.Background()
	k1, k2 := "mac\x00s1", "mac\x00s2"

	c.Add(ctx, k1, "a1") // first in k1: ordinary first card p1
	c.Add(ctx, k2, "b1") // first in k2: its own first card p2
	if got := d.postsSnapshot(); len(got) != 2 || got[0] != "p1" || got[1] != "p2" {
		t.Fatalf("first arrivals posted %v, want [p1 p2]", got)
	}
	if c.windowTotal(k1) != 1 || c.windowTotal(k2) != 1 {
		t.Fatalf("totals k1=%d k2=%d, want 1/1", c.windowTotal(k1), c.windowTotal(k2))
	}

	d.advance(time.Minute)
	c.Add(ctx, k1, "a2") // within renotify: edit p1
	if got := d.updatesSnapshot(); len(got) != 1 || got[0] != "p1" {
		t.Fatalf("second k1 arrival updates %v, want [p1]", got)
	}
	if got := d.postsSnapshot(); len(got) != 2 {
		t.Fatalf("k1 second arrival posted %d cards, want still 2", len(got))
	}
	if c.windowTotal(k1) != 2 || c.windowTotal(k2) != 1 {
		t.Fatalf("totals k1=%d k2=%d, want 2/1", c.windowTotal(k1), c.windowTotal(k2))
	}

	// A second arrival to k2 edits k2's own card p2, never k1's p1.
	d.advance(time.Minute)
	c.Add(ctx, k2, "b2")
	if got := d.updatesSnapshot(); len(got) != 2 || got[1] != "p2" {
		t.Fatalf("k2 second arrival updates %v, want [p1 p2]", got)
	}
}

func TestKeyedCoalescerWindowExpiryStartsNewCard(t *testing.T) {
	c, d, _ := newTestCoalescer(t)
	ctx := context.Background()
	k := "mac\x00s1"
	c.Add(ctx, k, "a1")
	d.advance(digestWindow + time.Second)
	c.Add(ctx, k, "a2") // past the window: a fresh first card for the new window
	if got := d.postsSnapshot(); len(got) != 2 || got[1] != "p2" {
		t.Fatalf("post-window arrival posted %v, want [p1 p2]", got)
	}
	if got := d.updatesSnapshot(); len(got) != 0 {
		t.Fatalf("post-window arrival updated %v, want no edit", got)
	}
	if total := c.windowTotal(k); total != 1 {
		t.Fatalf("new window total = %d, want 1", total)
	}
}

func TestKeyedCoalescerRenotifyPostsFreshSummary(t *testing.T) {
	c, d, _ := newTestCoalescer(t)
	ctx := context.Background()
	k := "mac\x00s1"
	c.Add(ctx, k, "a1") // p1 first card at t0
	d.advance(5 * time.Minute)
	c.Add(ctx, k, "a2") // edits p1
	if got := d.updatesSnapshot(); len(got) != 1 {
		t.Fatalf("within renotify updates = %d, want 1", len(got))
	}
	d.advance(6 * time.Minute) // +11m from p1: past digestRenotify
	c.Add(ctx, k, "a3")        // fresh summary p2 instead of editing p1
	if got := d.postsSnapshot(); len(got) != 2 || got[1] != "p2" {
		t.Fatalf("renotify arrival posts %v, want [p1 p2]", got)
	}
	if got := d.updatesSnapshot(); len(got) != 1 {
		t.Fatalf("renotify arrival unexpectedly updated (updates=%v)", got)
	}
	d.advance(time.Minute) // within renotify of p2
	c.Add(ctx, k, "a4")    // edits p2
	if got := d.updatesSnapshot(); len(got) != 2 || got[1] != "p2" {
		t.Fatalf("post-renotify edit targets %v, want second update to p2", got)
	}
}

func TestKeyedCoalescerTrailingFlushDebouncesGenerations(t *testing.T) {
	c, d, _ := newTestCoalescer(t)
	ctx := context.Background()
	k := "mac\x00s1"
	c.Add(ctx, k, "a1") // arms timer gen for p1
	d.advance(time.Minute)
	c.Add(ctx, k, "a2") // edit p1, re-arms (new generation)
	d.advance(time.Minute)
	c.Add(ctx, k, "a3") // edit p1, re-arms again

	// Three queued callbacks (one per arm); firing all must flush exactly once from the latest gen.
	d.fireTimers()
	if got := d.postsSnapshot(); len(got) != 2 || got[1] != "p2" {
		t.Fatalf("debounced trailing flush posts %v, want [p1 p2]", got)
	}
	// The flush does not re-arm a timer while idle; firing an empty queue changes nothing.
	d.fireTimers()
	if got := d.postsSnapshot(); len(got) != 2 {
		t.Fatalf("second timer drain posted %v, want still [p1 p2]", got)
	}
}

func TestKeyedCoalescerStaleTimerAfterRenotifyIsNoop(t *testing.T) {
	c, d, _ := newTestCoalescer(t)
	ctx := context.Background()
	k := "mac\x00s1"
	c.Add(ctx, k, "a1")
	d.advance(5 * time.Minute)
	c.Add(ctx, k, "a2") // edit p1, arms timer A
	d.advance(6 * time.Minute)
	c.Add(ctx, k, "a3") // arrival-driven renotify posts p2 and clears dirty
	if got := d.postsSnapshot(); len(got) != 2 {
		t.Fatalf("renotify posts = %v, want [p1 p2]", got)
	}
	// Fire every armed callback, including p1's stale timer A and p2's flush timer: the renotify
	// post already announced the burst (dirty=false), so none posts again.
	d.fireTimers()
	if got := d.postsSnapshot(); len(got) != 2 {
		t.Fatalf("timers after arrival renotify posted %v, want still [p1 p2]", got)
	}
}

func TestKeyedCoalescerUpdateErrorFallbacks(t *testing.T) {
	ctx := context.Background()
	t.Run("generic update error reposts summary", func(t *testing.T) {
		now := time.Unix(80_000, 0)
		d := &fakeCoalescerDriver[string]{now: now, allowed: true, updateErr: errors.New("500 internal")}
		c := newKeyedCoalescer[string](digestWindow, digestRenotify, digestMost, d)
		k := "k"
		c.Add(ctx, k, "a1")
		d.now = now.Add(time.Minute)
		c.Add(ctx, k, "a2") // update fails -> fallback post p2
		if got := d.postsSnapshot(); len(got) != 2 {
			t.Fatalf("update error posts %v, want [p1 p2]", got)
		}
	})
	t.Run("rate limited update arms flush without fallback post", func(t *testing.T) {
		now := time.Unix(81_000, 0)
		d := &fakeCoalescerDriver[string]{now: now, allowed: true,
			updateErr: fmt.Errorf("feishu update card: 230020 The message is updated too often")}
		c := newKeyedCoalescer[string](digestWindow, digestRenotify, digestMost, d)
		k := "k"
		c.Add(ctx, k, "a1")
		d.now = now.Add(time.Minute)
		c.Add(ctx, k, "a2")
		if got := d.postsSnapshot(); len(got) != 1 {
			t.Fatalf("rate-limited update posted %v, want only the first card", got)
		}
		// The armed trailing flush still delivers the closing summary once the burst settles.
		d.fireTimers()
		if got := d.postsSnapshot(); len(got) != 2 {
			t.Fatalf("rate-limited trailing flush posts %v, want [p1 p2]", got)
		}
	})
	t.Run("gone card forgets message and reposts", func(t *testing.T) {
		now := time.Unix(82_000, 0)
		d := &fakeCoalescerDriver[string]{now: now, allowed: true,
			updateErr: fmt.Errorf("feishu update card: 230011 The message has been withdrawn")}
		c := newKeyedCoalescer[string](digestWindow, digestRenotify, digestMost, d)
		k := "k"
		c.Add(ctx, k, "a1")
		d.now = now.Add(time.Minute)
		c.Add(ctx, k, "a2") // MessageGone: clear p1, repost p2
		if got := d.postsSnapshot(); len(got) != 2 {
			t.Fatalf("gone-card repost posts %v, want [p1 p2]", got)
		}
	})
}

func (d *fakeCoalescerDriver[E]) postsSnapshot() []string {
	d.mu.Lock()
	defer d.mu.Unlock()
	return append([]string{}, d.posts...)
}
func (d *fakeCoalescerDriver[E]) updatesSnapshot() []string {
	d.mu.Lock()
	defer d.mu.Unlock()
	return append([]string{}, d.updates...)
}
func (d *fakeCoalescerDriver[E]) advance(delta time.Duration) {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.now = d.now.Add(delta)
}

// ---- Layer-level task digest tests through the lark test harness ----

func taskMirrorRef(machine, session, label string) assistantwire.LarkMirror {
	return assistantwire.LarkMirror{
		SessionRef: assistantwire.SessionRef{MachineID: machine, SessionID: session},
		Label:      label,
	}
}

func taskTurn(question, answer, turn string) assistantwire.LarkMirrorTurn {
	return assistantwire.LarkMirrorTurn{Asked: "asked:" + question, Question: question, Answer: answer, Turn: turn}
}

func assertTaskDigestCardTitle(t *testing.T, cardJSON string, wantCount int) {
	t.Helper()
	var parsed struct {
		Header struct {
			Title struct {
				Content string `json:"content"`
			} `json:"title"`
		} `json:"header"`
	}
	if err := json.Unmarshal([]byte(cardJSON), &parsed); err != nil {
		t.Fatalf("unmarshal task digest card JSON: %v\n%s", err, cardJSON)
	}
	want := i18n.T("", "assistant-feishu_cards.task_digest_title") + " · " + strconv.Itoa(wantCount)
	if parsed.Header.Title.Content != want {
		t.Fatalf("task digest card title = %q, want %q\n%s", parsed.Header.Title.Content, want, cardJSON)
	}
}

// assertCardHeaderContent checks a card's header title text (the F1 first card keeps the task label
// as its header instead of the "汇总 · 1" digest title).
func assertCardHeaderContent(t *testing.T, cardJSON, want string) {
	t.Helper()
	var parsed struct {
		Header struct {
			Title struct {
				Content string `json:"content"`
			} `json:"title"`
		} `json:"header"`
	}
	if err := json.Unmarshal([]byte(cardJSON), &parsed); err != nil {
		t.Fatalf("unmarshal card JSON: %v\n%s", err, cardJSON)
	}
	if parsed.Header.Title.Content != want {
		t.Fatalf("card header title = %q, want %q\n%s", parsed.Header.Title.Content, want, cardJSON)
	}
}

func TestTaskDigestMirrorCoalescesRoutineTurns(t *testing.T) {
	now := time.Unix(90_000, 0)
	s, f := digestTestService(t, &now)
	layer := s.layer
	label := "定时任务「周会备稿」"
	to := taskMirrorRef("mac", "task1", label)

	layer.TaskDigestMirror(context.Background(), to, taskTurn("日历检查", "今天没有新会议", "turn-1"))
	posts := f.appParams(AppFeishu, FeishuPost)
	if len(posts) != 1 {
		t.Fatalf("first task turn posted %d cards, want 1", len(posts))
	}
	firstCard, _ := posts[0]["card"].(string)
	// F1: the first arrival is the full Mirror-style single card — task label header, whole answer,
	// open button — not a clipped "汇总 · 1" summary.
	assertCardHeaderContent(t, firstCard, label)
	if strings.Contains(firstCard, i18n.T("", "assistant-feishu_cards.task_digest_title")) {
		t.Fatalf("first card must not be the digest summary:\n%s", firstCard)
	}
	for _, want := range []string{"今天没有新会议", label, "https://hub.example/persona/task1"} {
		if !strings.Contains(firstCard, want) {
			t.Fatalf("first task card missing %q:\n%s", want, firstCard)
		}
	}
	if got := len(f.appParams(AppFeishu, FeishuUpdateCard)); got != 0 {
		t.Fatalf("first task turn updated %d cards, want 0", got)
	}

	now = now.Add(time.Minute)
	layer.TaskDigestMirror(context.Background(), to, taskTurn("再查一次", "新增一个会议", "turn-2"))
	if got := len(f.appParams(AppFeishu, FeishuPost)); got != 1 {
		t.Fatalf("second task turn posted %d cards total, want still 1", got)
	}
	updates := f.appParams(AppFeishu, FeishuUpdateCard)
	if len(updates) != 1 || updates[0]["message_id"] != "om_done_1" {
		t.Fatalf("second task turn updates = %v, want 1 update to om_done_1", updates)
	}
	card, _ := updates[0]["card"].(string)
	assertTaskDigestCardTitle(t, card, 2)
	for _, want := range []string{"日历检查", "今天没有新会议", "再查一次", "新增一个会议"} {
		if !strings.Contains(card, want) {
			t.Fatalf("updated task digest missing %q:\n%s", want, card)
		}
	}
	// The digest card is bound to the task conversation so a reply continues it.
	assertDigestThreadTarget(t, s, "om_done_1", targetPersona)
}

func TestTaskDigestMirrorKeysConversationsSeparately(t *testing.T) {
	now := time.Unix(91_000, 0)
	s, f := digestTestService(t, &now)
	layer := s.layer

	layer.TaskDigestMirror(context.Background(), taskMirrorRef("mac", "task-a", "任务A"), taskTurn("A1", "结果A1", "ta1"))
	layer.TaskDigestMirror(context.Background(), taskMirrorRef("mac", "task-b", "任务B"), taskTurn("B1", "结果B1", "tb1"))
	posts := f.appParams(AppFeishu, FeishuPost)
	if len(posts) != 2 {
		t.Fatalf("two conversations posted %d cards, want 2", len(posts))
	}
	// The post responses assign om_done_1/om_done_2; the thread book records the binding.
	assertDigestThreadTarget(t, s, "om_done_1", targetPersona)
	assertDigestThreadTarget(t, s, "om_done_2", targetPersona)

	now = now.Add(time.Minute)
	layer.TaskDigestMirror(context.Background(), taskMirrorRef("mac", "task-a", "任务A"), taskTurn("A2", "结果A2", "ta2"))
	updates := f.appParams(AppFeishu, FeishuUpdateCard)
	if len(updates) != 1 || updates[0]["message_id"] != "om_done_1" {
		t.Fatalf("task-a second turn updates = %v, want one update to om_done_1", updates)
	}
	card, _ := updates[0]["card"].(string)
	if strings.Contains(card, "结果B1") || !strings.Contains(card, "结果A2") {
		t.Fatalf("task-a digest card crossed key isolation:\n%s", card)
	}
	// om_done_2 stays bound to task-b's conversation.
	b := s.chat().fbot()
	b.mu.Lock()
	thB := b.st.Threads["om_done_2"]
	b.mu.Unlock()
	if thB == nil || thB.Target.SessionID != "task-b" {
		t.Fatalf("om_done_2 thread = %+v, want session task-b", thB)
	}
	if total := layer.tasks.windowTotal(taskDigestKey(assistantwire.SessionRef{MachineID: "mac", SessionID: "task-a"})); total != 2 {
		t.Fatalf("task-a window total = %d, want 2", total)
	}
	if total := layer.tasks.windowTotal(taskDigestKey(assistantwire.SessionRef{MachineID: "mac", SessionID: "task-b"})); total != 1 {
		t.Fatalf("task-b window total = %d, want 1", total)
	}
}

func TestTaskDigestMirrorRenotifiesAfterInterval(t *testing.T) {
	now := time.Unix(92_000, 0)
	s, f := digestTestService(t, &now)
	layer := s.layer
	to := taskMirrorRef("mac", "task-renotify", "高频任务")

	layer.TaskDigestMirror(context.Background(), to, taskTurn("run1", "r1", "t1")) // om_done_1
	now = now.Add(5 * time.Minute)
	layer.TaskDigestMirror(context.Background(), to, taskTurn("run2", "r2", "t2")) // edits om_done_1
	if got := len(f.appParams(AppFeishu, FeishuUpdateCard)); got != 1 {
		t.Fatalf("within renotify updates = %d, want 1", got)
	}
	now = now.Add(6 * time.Minute)                                                 // +11m from the first card: past digestRenotify
	layer.TaskDigestMirror(context.Background(), to, taskTurn("run3", "r3", "t3")) // fresh om_done_2
	posts := f.appParams(AppFeishu, FeishuPost)
	if len(posts) != 2 {
		t.Fatalf("renotify posted %d cards, want 2", len(posts))
	}
	if got := len(f.appParams(AppFeishu, FeishuUpdateCard)); got != 1 {
		t.Fatalf("renotify arrival updated %d cards, want still 1", got)
	}
	card, _ := posts[1]["card"].(string)
	assertTaskDigestCardTitle(t, card, 3)
	for _, want := range []string{"run1", "run2", "run3"} {
		if !strings.Contains(card, want) {
			t.Fatalf("renotify task digest missing %q:\n%s", want, card)
		}
	}
	assertDigestThreadTarget(t, s, "om_done_2", targetPersona)
}

func TestTaskDigestMirrorTrailingFlushAfterEdits(t *testing.T) {
	now := time.Unix(92_500, 0)
	s, f := digestTestService(t, &now)
	layer := s.layer
	to := taskMirrorRef("mac", "task-flush", "高频任务")

	// A single completion is already announced by its own card; firing its timer must not repost.
	layer.TaskDigestMirror(context.Background(), to, taskTurn("run1", "r1", "t1")) // om_done_1
	s.fireLater()
	if got := len(f.appParams(AppFeishu, FeishuPost)); got != 1 {
		t.Fatalf("timer after single turn posted %d cards, want 1", got)
	}

	// A second turn silently edits om_done_1 and arms the debounced trailing flush.
	now = now.Add(time.Minute)
	layer.TaskDigestMirror(context.Background(), to, taskTurn("run2", "r2", "t2"))
	if got := len(f.appParams(AppFeishu, FeishuUpdateCard)); got != 1 {
		t.Fatalf("second turn updates = %d, want 1", got)
	}
	now = now.Add(digestRenotify)
	s.fireLater()

	posts := f.appParams(AppFeishu, FeishuPost)
	if len(posts) != 2 {
		t.Fatalf("trailing flush posted %d cards (%v), want 2", len(posts), posts)
	}
	card, _ := posts[1]["card"].(string)
	assertTaskDigestCardTitle(t, card, 2)
	for _, want := range []string{"run1", "run2"} {
		if !strings.Contains(card, want) {
			t.Fatalf("flushed task digest missing %q:\n%s", want, card)
		}
	}
	assertDigestThreadTarget(t, s, "om_done_2", targetPersona)

	// The flush itself arms no timer while idle; a second drain posts nothing.
	s.fireLater()
	if got := len(f.appParams(AppFeishu, FeishuPost)); got != 2 {
		t.Fatalf("idle second fireLater posted %d cards, want still 2", got)
	}
}

func TestTaskDigestMirrorSkipsWhenPushesOff(t *testing.T) {
	now := time.Unix(93_000, 0)
	f := newFakeHub()
	f.answerApp(AppFeishu, FeishuStatusGet, func(json.RawMessage) (any, error) {
		return FeishuStatus{Ready: true, Enabled: true, Owner: "ou_a", PairedAt: time.Unix(100, 0),
			PublicURL: "https://hub.example", Features: FeishuFeatures{Main: true, Pushes: false}}, nil
	})
	posts := 0
	f.answerApp(AppFeishu, FeishuPost, func(json.RawMessage) (any, error) {
		posts++
		return map[string]any{"message_id": "om_x"}, nil
	})
	s := newTestService(t, f)
	s.chans.now = func() time.Time { return now }
	s.layer.TaskDigestMirror(context.Background(), taskMirrorRef("mac", "s1", "task"), taskTurn("q", "a", "t"))
	if posts != 0 {
		t.Fatalf("TaskDigestMirror with pushes off posted %d cards, want 0", posts)
	}
}

// F1 regression: the window's first arrival (the common case for per-hour/daily session tasks,
// which always land in total==1) must render the full Mirror-style card with the whole Markdown
// answer, not a clipped "汇总 · 1" row. The summary card only appears from the second arrival.
func TestTaskDigestMirrorFirstCardRendersFullAnswer(t *testing.T) {
	now := time.Unix(94_100, 0)
	s, f := digestTestService(t, &now)
	layer := s.layer
	label := "每日日历备稿"
	// A distinctive paragraph longer than the old 240-rune summary clip, plus Markdown structure.
	longMarker := strings.Repeat("详", 260)
	answer := "## 详细结论\n\n" + longMarker + "\n\n- 要点甲\n- 要点乙"
	to := taskMirrorRef("mac", "daily-task", label)

	layer.TaskDigestMirror(context.Background(), to, taskTurn("每日检查", answer, "turn-full-1"))
	posts := f.appParams(AppFeishu, FeishuPost)
	if len(posts) != 1 {
		t.Fatalf("first turn posted %d cards, want 1", len(posts))
	}
	firstCard, _ := posts[0]["card"].(string)
	assertCardHeaderContent(t, firstCard, label)
	if strings.Contains(firstCard, i18n.T("", "assistant-feishu_cards.task_digest_title")) {
		t.Fatalf("first card must use the task-label header, not the digest title:\n%s", firstCard)
	}
	if !strings.Contains(firstCard, longMarker) {
		t.Fatalf("first card clipped the long answer (missing 260-rune marker):\n%s", firstCard)
	}
	for _, want := range []string{"详细结论", "要点甲", "https://hub.example/persona/daily-task"} {
		if !strings.Contains(firstCard, want) {
			t.Fatalf("first full card missing %q:\n%s", want, firstCard)
		}
	}

	// The second arrival switches the tracked card in place to the count-2 summary.
	now = now.Add(time.Minute)
	layer.TaskDigestMirror(context.Background(), to, taskTurn("第二次检查", "第二条结果", "turn-full-2"))
	updates := f.appParams(AppFeishu, FeishuUpdateCard)
	if len(updates) != 1 {
		t.Fatalf("second turn updates = %d, want 1", len(updates))
	}
	summaryCard, _ := updates[0]["card"].(string)
	assertTaskDigestCardTitle(t, summaryCard, 2)
}

// F2 regression: when a notifications companion is registered and freshly polling (workbench on),
// TaskDigestMirror must delegate to Layer.Mirror so postMirror diverts the task card to the companion
// (noticesTaken) instead of posting it into the owner DM through the digest poster.
func TestTaskDigestMirrorCompanionTakesNotices(t *testing.T) {
	now := time.Unix(94_200, 0)
	f := newFakeHub()
	f.answerApp(AppFeishu, FeishuStatusGet, func(json.RawMessage) (any, error) {
		return FeishuStatus{Ready: true, Enabled: true, Owner: "ou_a", PairedAt: time.Unix(100, 0),
			PublicURL: "https://hub.example",
			Features:  FeishuFeatures{Main: true, Cards: true, Pushes: true, Workbench: true}}, nil
	})
	posts := 0
	f.answerApp(AppFeishu, FeishuPost, func(json.RawMessage) (any, error) {
		posts++
		return map[string]any{"message_id": "om_comp"}, nil
	})
	s := newTestService(t, f)
	s.chans.now = func() time.Time { return now }
	layer := s.layer
	ctx := context.Background()

	layer.chat().book(ctx, func(b chatBook) {
		b.SetCompanions([]CompanionBot{{Kind: CompanionNotify, Name: "Notices", AppID: "cli_noticebot1"}})
	})
	layer.turns.comp.mu.Lock()
	layer.turns.comp.polled = time.Now() // fresh poll (< companionFresh)
	layer.turns.comp.mu.Unlock()

	to := taskMirrorRef("mac", "companion-task", "伴侣分流任务")
	layer.TaskDigestMirror(ctx, to, taskTurn("伴侣检查", "伴侣答案正文 MARKER", "turn-comp-1"))

	if posts != 0 {
		t.Fatalf("companion user: digest path posted %d main-DM cards, want 0", posts)
	}
	if got := len(f.appParams(AppFeishu, FeishuPost)); got != 0 {
		t.Fatalf("companion user: FeishuPost app calls = %d, want 0 (%v)", got, f.appParams(AppFeishu, FeishuPost))
	}
	if got := layer.tasks.windowCount(); got != 0 {
		t.Fatalf("companion delegation created %d digest windows, want 0", got)
	}
	layer.turns.comp.mu.Lock()
	notices := append([]notice(nil), layer.turns.comp.list...)
	layer.turns.comp.mu.Unlock()
	if len(notices) != 1 {
		t.Fatalf("companion notices = %d, want 1", len(notices))
	}
	if notices[0].Kind != assistantwire.NoticeTask() {
		t.Fatalf("notice kind = %q, want %q", notices[0].Kind, assistantwire.NoticeTask())
	}
	if !strings.Contains(string(notices[0].Card), "伴侣答案正文 MARKER") {
		t.Fatalf("companion notice card missing the task answer:\n%s", notices[0].Card)
	}
}

// F3① Layer-level: replaying the same turn (same Turn id) within a window counts once and does not
// edit the card; a genuinely new turn joins and edits the first card into the summary.
func TestTaskDigestMirrorDedupsSameTurnReplay(t *testing.T) {
	now := time.Unix(94_300, 0)
	s, f := digestTestService(t, &now)
	layer := s.layer
	to := taskMirrorRef("mac", "dedup-task", "去重任务")
	turn := taskTurn("同一轮", "稳定答案", "turn-stable-1")

	layer.TaskDigestMirror(context.Background(), to, turn)
	layer.TaskDigestMirror(context.Background(), to, turn) // redrive/replay of the same occurrence
	if got := len(f.appParams(AppFeishu, FeishuPost)); got != 1 {
		t.Fatalf("same-turn replay posted %d cards, want 1", got)
	}
	if got := len(f.appParams(AppFeishu, FeishuUpdateCard)); got != 0 {
		t.Fatalf("same-turn replay updated %d cards, want 0", got)
	}

	now = now.Add(time.Minute)
	layer.TaskDigestMirror(context.Background(), to, taskTurn("下一轮", "第二个答案", "turn-stable-2"))
	if got := len(f.appParams(AppFeishu, FeishuPost)); got != 1 {
		t.Fatalf("new turn posted %d cards total, want still 1", got)
	}
	updates := f.appParams(AppFeishu, FeishuUpdateCard)
	if len(updates) != 1 || updates[0]["message_id"] != "om_done_1" {
		t.Fatalf("new turn updates = %v, want one edit to om_done_1", updates)
	}
	if total := layer.tasks.windowTotal(taskDigestKey(to.SessionRef)); total != 2 {
		t.Fatalf("window total = %d, want 2 (replay not counted)", total)
	}
}

func TestTaskDigestMirrorRetriesFullFirstCardOnSameTurnReplay(t *testing.T) {
	now := time.Unix(94_350, 0)
	s, f := digestTestService(t, &now)
	postCalls := 0
	f.answerApp(AppFeishu, FeishuPost, func(json.RawMessage) (any, error) {
		postCalls++
		if postCalls == 1 {
			return nil, errors.New("temporary post failure")
		}
		return map[string]any{"message_id": "om_recovered"}, nil
	})
	layer := s.layer
	to := taskMirrorRef("mac", "retry-task", "重试任务")
	turn := taskTurn("同一轮", "完整答案 MARKER", "turn-retry-1")

	layer.TaskDigestMirror(context.Background(), to, turn)
	layer.TaskDigestMirror(context.Background(), to, turn)

	posts := f.appParams(AppFeishu, FeishuPost)
	if len(posts) != 2 {
		t.Fatalf("post calls = %d, want the failed attempt plus one same-turn replay", len(posts))
	}
	card, _ := posts[1]["card"].(string)
	assertCardHeaderContent(t, card, to.Label)
	if strings.Contains(card, i18n.T("", "assistant-feishu_cards.task_digest_title")) || !strings.Contains(card, "完整答案 MARKER") {
		t.Fatalf("recovered card is not the full first card:\n%s", card)
	}
	if got := len(f.appParams(AppFeishu, FeishuUpdateCard)); got != 0 {
		t.Fatalf("same-turn replay updated %d cards, want 0", got)
	}
	if total := layer.tasks.windowTotal(taskDigestKey(to.SessionRef)); total != 1 {
		t.Fatalf("window total = %d, want the replayed turn counted once", total)
	}
	assertDigestThreadTarget(t, s, "om_recovered", targetPersona)

	layer.TaskDigestMirror(context.Background(), to, turn)
	if got := len(f.appParams(AppFeishu, FeishuPost)); got != 2 {
		t.Fatalf("delivered same-turn replay posted %d cards total, want still 2", got)
	}
}

func TestTaskDigestMirrorAutomaticallyRetriesFailedFirstPost(t *testing.T) {
	now := time.Unix(94_375, 0)
	s, f := digestTestService(t, &now)
	postCalls := 0
	f.answerApp(AppFeishu, FeishuPost, func(json.RawMessage) (any, error) {
		postCalls++
		if postCalls == 1 {
			return nil, errors.New("temporary post failure")
		}
		return map[string]any{"message_id": "om_auto_retry"}, nil
	})
	layer := s.layer
	to := taskMirrorRef("mac", "auto-retry-task", "自动重试任务")

	layer.TaskDigestMirror(context.Background(), to, taskTurn("唯一一轮", "自动恢复完整答案 MARKER", "turn-auto-retry-1"))
	if got := len(f.appParams(AppFeishu, FeishuPost)); got != 1 {
		t.Fatalf("initial post calls = %d, want 1", got)
	}

	// No caller redrives TaskDigestMirror: the coalescer's own bounded timer must recover it.
	s.fireLater()
	posts := f.appParams(AppFeishu, FeishuPost)
	if len(posts) != 2 {
		t.Fatalf("post calls after timer = %d, want the initial failure plus autonomous retry", len(posts))
	}
	card, _ := posts[1]["card"].(string)
	assertCardHeaderContent(t, card, to.Label)
	if strings.Contains(card, i18n.T("", "assistant-feishu_cards.task_digest_title")) || !strings.Contains(card, "自动恢复完整答案 MARKER") {
		t.Fatalf("automatically recovered card is not the full first card:\n%s", card)
	}
	if total := layer.tasks.windowTotal(taskDigestKey(to.SessionRef)); total != 1 {
		t.Fatalf("window total = %d, want 1", total)
	}
	assertDigestThreadTarget(t, s, "om_auto_retry", targetPersona)

	s.fireLater() // the successful retry's trailing timer is idle and must not repost
	if got := len(f.appParams(AppFeishu, FeishuPost)); got != 2 {
		t.Fatalf("idle timer posted %d cards total, want still 2", got)
	}
}

// F3① unit: the generic coalescer's optional dedupKey suppresses a repeated occurrence id.
func TestKeyedCoalescerDedupsStableOccurrence(t *testing.T) {
	c, d, _ := newTestCoalescer(t)
	c.dedupKey = func(s string) string { return s }
	ctx := context.Background()
	k := "mac\x00s1"

	c.Add(ctx, k, "turn-1")
	c.Add(ctx, k, "turn-1") // replay
	c.Add(ctx, k, "turn-2")

	if total := c.windowTotal(k); total != 2 {
		t.Fatalf("total = %d, want 2", total)
	}
	if posts := d.postsSnapshot(); len(posts) != 1 || posts[0] != "p1" {
		t.Fatalf("posts = %v, want only the first card p1", posts)
	}
	if ups := d.updatesSnapshot(); len(ups) != 1 || ups[0] != "p1" {
		t.Fatalf("updates = %v, want one edit to p1 for turn-2", ups)
	}
}

func TestKeyedCoalescerRetriesUnpostedFirstOnSameTurnReplay(t *testing.T) {
	c, d, _ := newTestCoalescer(t)
	c.dedupKey = func(s string) string { return s }
	d.postErr = errors.New("temporary post failure")
	ctx := context.Background()
	k := "mac\x00s1"

	c.Add(ctx, k, "turn-1")
	d.postErr = nil
	c.Add(ctx, k, "turn-1") // replay of the occurrence whose first card was not posted

	if d.postAttempts != 2 {
		t.Fatalf("post attempts = %d, want the failed attempt plus one replay", d.postAttempts)
	}
	if posts := d.postsSnapshot(); len(posts) != 1 || posts[0] != "p1" {
		t.Fatalf("posts = %v, want recovered first card p1", posts)
	}
	if total := c.windowTotal(k); total != 1 {
		t.Fatalf("total = %d, want the replayed occurrence counted once", total)
	}
	c.Add(ctx, k, "turn-1")
	if d.postAttempts != 2 {
		t.Fatalf("post attempts after delivered replay = %d, want still 2", d.postAttempts)
	}
}

func TestKeyedCoalescerBoundsAutomaticFirstPostRetries(t *testing.T) {
	c, d, _ := newTestCoalescer(t)
	d.postErr = errors.New("temporary post failure")

	c.Add(context.Background(), "mac\x00s1", "turn-1")
	for range mirrorRetries + 2 {
		d.fireTimers()
	}
	if want := 1 + mirrorRetries; d.postAttempts != want {
		t.Fatalf("post attempts = %d, want initial post plus %d bounded retries", d.postAttempts, mirrorRetries)
	}
	if got := len(d.timers); got != 0 {
		t.Fatalf("timers after retry budget exhausted = %d, want 0", got)
	}
}

func TestKeyedCoalescerAmbiguousFirstPostDoesNotDuplicate(t *testing.T) {
	c, d, _ := newTestCoalescer(t)
	c.dedupKey = func(s string) string { return s }
	d.postErr = errors.New("response lost after post")
	d.postID = "om_ambiguous"
	ctx := context.Background()
	k := "mac\x00s1"

	c.Add(ctx, k, "turn-1")
	d.postErr = nil
	c.Add(ctx, k, "turn-1") // replay must not post the already-created card again
	d.fireTimers()          // an ambiguous success must not leave a retry that reposts it
	if d.postAttempts != 1 {
		t.Fatalf("post attempts after replay and timers = %d, want only the ambiguous first post", d.postAttempts)
	}
	c.Add(ctx, k, "turn-2") // the next occurrence must edit the returned message id

	if d.postAttempts != 1 {
		t.Fatalf("post attempts = %d, want only the ambiguous first post", d.postAttempts)
	}
	if ups := d.updatesSnapshot(); len(ups) != 1 || ups[0] != "om_ambiguous" {
		t.Fatalf("updates = %v, want one edit to om_ambiguous", ups)
	}
	if total := c.windowTotal(k); total != 2 {
		t.Fatalf("total = %d, want 2", total)
	}
}

// F3② unit: once the window map reaches digestMaxWindows keys, creating a new key reaps expired,
// idle (non-dirty) windows so historical sessions do not accumulate forever.
func TestKeyedCoalescerReapsExpiredIdleWindows(t *testing.T) {
	c, d, _ := newTestCoalescer(t)
	ctx := context.Background()

	for i := 0; i < digestMaxWindows; i++ {
		c.Add(ctx, "k"+strconv.Itoa(i), "e"+strconv.Itoa(i))
	}
	if got := c.windowCount(); got != digestMaxWindows {
		t.Fatalf("windows before advance = %d, want %d", got, digestMaxWindows)
	}
	// All 64 windows are older than the window duration and idle (the first post succeeded and
	// cleared dirty); the fake clock advances without firing the armed timers.
	d.advance(digestWindow + time.Second)

	c.windowFor("k-new") // triggers the bound reap before inserting
	c.mu.Lock()
	got := len(c.windows)
	_, oldKept := c.windows["k0"]
	_, newPresent := c.windows["k-new"]
	c.mu.Unlock()
	if got != 1 || oldKept || !newPresent {
		t.Fatalf("after reap count=%d oldKept=%v newPresent=%v, want only k-new", got, oldKept, newPresent)
	}
}

func TestKeyedCoalescerRecoversFailedSummaryPost(t *testing.T) {
	ctx := context.Background()

	t.Run("MessageGone fallback postSummary failure arms bounded retry", func(t *testing.T) {
		c, d, _ := newTestCoalescer(t)
		k := "mac\x00s1"
		c.Add(ctx, k, "a1") // posts p1
		d.advance(time.Minute)
		d.updateErr = fmt.Errorf("feishu update card: 230011 The message has been withdrawn")
		d.postErr = errors.New("temporary post failure")
		c.Add(ctx, k, "a2") // MessageGone clears p1, fallback postSummary fails transiently

		d.postErr = nil
		d.fireTimers()
		if got := d.postsSnapshot(); len(got) != 2 || got[1] != "p2" {
			t.Fatalf("posts after retry = %v, want [p1 p2]", got)
		}
	})

	t.Run("unposted window summary post failure arms bounded retry", func(t *testing.T) {
		c, d, _ := newTestCoalescer(t)
		k := "mac\x00s1"
		// Permanent failure on arrival 1 leaves messageID empty with no retry armed.
		d.postErr = &botcard.APIError{Code: 230001, Msg: "invalid card"}
		c.Add(ctx, k, "a1")
		if got := len(d.timers); got != 0 {
			t.Fatalf("permanent first failure armed %d timers, want 0", got)
		}

		// Arrival 2 hits a transient postSummary failure on the unposted window.
		d.advance(time.Minute)
		d.postErr = errors.New("temporary post failure")
		c.Add(ctx, k, "a2")

		d.postErr = nil
		d.fireTimers()
		if got := d.postsSnapshot(); len(got) != 1 || got[0] != "p1" {
			t.Fatalf("posts after unposted summary retry = %v, want [p1]", got)
		}
	})

	t.Run("renotify postSummary failure while card tracked arms trailing flush", func(t *testing.T) {
		c, d, _ := newTestCoalescer(t)
		k := "mac\x00s1"
		c.Add(ctx, k, "a1") // posts p1 and arms initial idle flush timer
		d.fireTimers()      // initial timer fires idle (dirty==false) and does not re-arm

		d.advance(digestRenotify + time.Minute)
		d.postErr = errors.New("temporary post failure")
		c.Add(ctx, k, "a2") // past renotify: postSummary fails while p1 is still tracked

		d.postErr = nil
		d.fireTimers()
		if got := d.postsSnapshot(); len(got) != 2 || got[1] != "p2" {
			t.Fatalf("posts after trailing flush = %v, want [p1 p2]", got)
		}
	})
}

// ---- not-a-card target type and fallback-kind preservation ----

// A tracked message that landed as rich text (the card post degraded) must never be PATCHed:
// arrivals coalesce the replacement to the debounced trailing flush, so a burst creates at most
// one replacement instead of a chain of fallback messages per arrival.
func TestKeyedCoalescerKnownNonCardSkipsUpdateAndCoalescesReplacement(t *testing.T) {
	ctx := context.Background()
	now := time.Unix(83_000, 0)
	d := &fakeCoalescerDriver[string]{now: now, allowed: true, postKind: botcard.TypePost}
	c := newKeyedCoalescer[string](digestWindow, digestRenotify, digestMost, d)
	k := "k"

	c.Add(ctx, k, "a1") // first post lands as a rich-text fallback p1
	if got := d.postsSnapshot(); len(got) != 1 || got[0] != "p1" {
		t.Fatalf("first post = %v, want [p1]", got)
	}
	if got := d.postKindsSnapshot(); len(got) != 1 || got[0] != botcard.TypePost {
		t.Fatalf("first post kinds = %v, want [post]", got)
	}

	d.advance(time.Minute)
	c.Add(ctx, k, "a2") // known non-card: no PATCH, no immediate replacement, one flush armed
	c.Add(ctx, k, "a3") // another arrival in the same burst: still no replacement
	if got := d.updatesSnapshot(); len(got) != 0 {
		t.Fatalf("known non-card target was PATCHed: %v, want no updates", got)
	}
	if got := d.postsSnapshot(); len(got) != 1 {
		t.Fatalf("arrivals against a fallback target posted %v, want only p1 (coalesced)", got)
	}

	d.fireTimers() // one debounced replacement after the burst settles
	if got := d.postsSnapshot(); len(got) != 2 || got[1] != "p2" {
		t.Fatalf("flush posts = %v, want [p1 p2]", got)
	}
	if got := d.updatesSnapshot(); len(got) != 0 {
		t.Fatalf("the flush replacement must post, never PATCH: updates=%v", got)
	}

	// A later burst against the new fallback likewise produces at most one more replacement.
	d.advance(time.Minute)
	c.Add(ctx, k, "a4")
	if got := d.postsSnapshot(); len(got) != 2 {
		t.Fatalf("next arrival immediately replaced: posts=%v, want still [p1 p2]", got)
	}
	d.fireTimers()
	if got := d.postsSnapshot(); len(got) != 3 || got[2] != "p3" {
		t.Fatalf("second burst flush posts = %v, want [p1 p2 p3]", got)
	}
}

// An update that answers 230001 "This message is NOT a card" (kind unknown) classifies as a
// target-type error: one immediate coherent replacement with one rebind, then the sticky non-card
// gate debounces further arrivals instead of replacing per arrival.
func TestKeyedCoalescerNotCardReplacesOnceThenCoalesces(t *testing.T) {
	ctx := context.Background()
	now := time.Unix(84_000, 0)
	notCard := fmt.Errorf("feishu update card: 230001 This message is NOT a card")
	d := &fakeCoalescerDriver[string]{now: now, allowed: true, updateErrs: map[string]error{"p1": notCard}}
	c := newKeyedCoalescer[string](digestWindow, digestRenotify, digestMost, d)
	k := "k"

	c.Add(ctx, k, "a1") // p1 kind unknown
	d.advance(time.Minute)
	c.Add(ctx, k, "a2") // PATCH p1 -> NotCard -> one immediate replacement p2
	if got := d.updatesSnapshot(); len(got) != 1 || got[0] != "p1" {
		t.Fatalf("updates = %v, want one PATCH to p1", got)
	}
	if got := d.postsSnapshot(); len(got) != 2 || got[1] != "p2" {
		t.Fatalf("NotCard replacement posts = %v, want [p1 p2]", got)
	}
	if got := d.remembersSnapshot(); !slices.Contains(got, "summary:p2") {
		t.Fatalf("replacement p2 not rebound once: %v", got)
	}

	// The replacement's kind is still unknown in this fake; the sticky gate must hold and the next
	// arrival must not PATCH p2 or post another replacement immediately.
	d.advance(time.Minute)
	c.Add(ctx, k, "a3")
	if got := d.updatesSnapshot(); len(got) != 1 {
		t.Fatalf("second arrival PATCHed again: updates=%v, want only [p1]", got)
	}
	if got := d.postsSnapshot(); len(got) != 2 {
		t.Fatalf("second arrival created a replacement chain: posts=%v, want [p1 p2]", got)
	}
	d.fireTimers()
	if got := d.postsSnapshot(); len(got) != 3 || got[2] != "p3" {
		t.Fatalf("debounced flush posts = %v, want [p1 p2 p3]", got)
	}
}

// A NotCard replacement that lands as a real card clears the gate: subsequent arrivals edit the
// new card in place instead of coalescing.
func TestKeyedCoalescerNotCardRecoveryToCardResumesEdits(t *testing.T) {
	ctx := context.Background()
	now := time.Unix(85_000, 0)
	notCard := &botcard.APIError{Op: "update card", Code: 230001, Msg: "This message is NOT a card"}
	d := &fakeCoalescerDriver[string]{now: now, allowed: true,
		updateErrs: map[string]error{"p1": notCard},
		kindQueue:  []string{"", botcard.TypeInteractive}}
	c := newKeyedCoalescer[string](digestWindow, digestRenotify, digestMost, d)
	k := "k"

	c.Add(ctx, k, "a1")
	d.advance(time.Minute)
	c.Add(ctx, k, "a2") // NotCard on p1 -> replacement p2 lands as a card
	if got := d.postsSnapshot(); len(got) != 2 {
		t.Fatalf("posts = %v, want [p1 p2]", got)
	}
	d.advance(time.Minute)
	c.Add(ctx, k, "a3") // p2 is a card: edit it
	if got := d.updatesSnapshot(); len(got) != 2 || got[1] != "p2" {
		t.Fatalf("updates = %v, want [p1 p2] (edit recovered card p2)", got)
	}
}

// A rich-text fallback kind is preserved on the window and exposed for inspection.
func TestKeyedCoalescerPreservesFallbackKind(t *testing.T) {
	ctx := context.Background()
	c, d, _ := newTestCoalescer(t)
	d.postKind = botcard.TypeText
	k := "k"
	c.Add(ctx, k, "a1")
	w := c.windowFor(k)
	w.mu.Lock()
	kind, nonCard := w.messageKind, w.nonCard
	w.mu.Unlock()
	if kind != botcard.TypeText || !nonCard {
		t.Fatalf("window kind=%q nonCard=%v, want text/true", kind, nonCard)
	}
}

func (d *fakeCoalescerDriver[E]) postKindsSnapshot() []string {
	d.mu.Lock()
	defer d.mu.Unlock()
	return append([]string{}, d.postKinds...)
}

func (d *fakeCoalescerDriver[E]) remembersSnapshot() []string {
	d.mu.Lock()
	defer d.mu.Unlock()
	return append([]string{}, d.remembers...)
}

// Layer-level: when the hub reports the posted digest message as rich text (the card degraded),
// the module must not call FeishuUpdateCard on that id at all; the replacement is debounced.
func TestTaskDigestMirrorKnownFallbackSkipsUpdateAndCoalesces(t *testing.T) {
	now := time.Unix(95_000, 0)
	s, f := digestTestService(t, &now)
	// Every read of the just-posted message reports the rich-text fallback type.
	f.answerApp(AppFeishu, FeishuMessages, func(json.RawMessage) (any, error) {
		return map[string]any{"items": []map[string]any{{"message_id": "om_done_1", "msg_type": botcard.TypePost}}}, nil
	})
	layer := s.layer
	to := taskMirrorRef("mac", "fallback-task", "降级任务")

	layer.TaskDigestMirror(context.Background(), to, taskTurn("run1", "答案一", "tf-1"))
	if posts := f.appParams(AppFeishu, FeishuPost); len(posts) != 1 {
		t.Fatalf("first turn posts = %d, want 1", len(posts))
	}
	if got := len(f.appParams(AppFeishu, FeishuUpdateCard)); got != 0 {
		t.Fatalf("first turn updated %d cards, want 0", got)
	}

	now = now.Add(time.Minute)
	layer.TaskDigestMirror(context.Background(), to, taskTurn("run2", "答案二", "tf-2"))
	now = now.Add(time.Minute)
	layer.TaskDigestMirror(context.Background(), to, taskTurn("run3", "答案三", "tf-3"))
	if ups := f.appParams(AppFeishu, FeishuUpdateCard); len(ups) != 0 {
		t.Fatalf("fallback target must never be PATCHed, got %d updates: %v", len(ups), ups)
	}
	if posts := f.appParams(AppFeishu, FeishuPost); len(posts) != 1 {
		t.Fatalf("burst against fallback posted %d messages, want only the first", len(posts))
	}

	// The debounced trailing flush posts exactly one replacement after the burst.
	s.fireLater()
	posts := f.appParams(AppFeishu, FeishuPost)
	if len(posts) != 2 {
		t.Fatalf("flush posts = %d, want 2: %v", len(posts), posts)
	}
	card, _ := posts[1]["card"].(string)
	assertTaskDigestCardTitle(t, card, 3)
}

// Layer-level: a 230001 "This message is NOT a card" update is classified as target-type: the
// hub-side content/button retries never reach the module (here the fake answers once), the
// coalescer replaces once and then stops targeting the chain per arrival.
func TestTaskDigestMirrorNotCardReplacesCoherently(t *testing.T) {
	now := time.Unix(96_000, 0)
	s, f := digestTestService(t, &now)
	notCardCalls := 0
	f.answerApp(AppFeishu, FeishuUpdateCard, func(p json.RawMessage) (any, error) {
		var m map[string]any
		_ = json.Unmarshal(p, &m)
		if m["message_id"] == "om_done_1" {
			notCardCalls++
			return nil, errors.New("feishu update card: 230001 This message is NOT a card")
		}
		return map[string]any{}, nil
	})
	layer := s.layer
	to := taskMirrorRef("mac", "notcard-task", "非卡片任务")

	layer.TaskDigestMirror(context.Background(), to, taskTurn("run1", "答案一", "nc-1"))
	now = now.Add(time.Minute)
	layer.TaskDigestMirror(context.Background(), to, taskTurn("run2", "答案二", "nc-2")) // NotCard -> replacement om_done_2
	if notCardCalls != 1 {
		t.Fatalf("NotCard update calls = %d, want exactly 1 (no content/button retry at module level)", notCardCalls)
	}
	posts := f.appParams(AppFeishu, FeishuPost)
	if len(posts) != 2 {
		t.Fatalf("posts = %d, want first + one replacement", len(posts))
	}
	assertDigestThreadTarget(t, s, "om_done_2", targetPersona)

	now = now.Add(time.Minute)
	layer.TaskDigestMirror(context.Background(), to, taskTurn("run3", "答案三", "nc-3"))
	updates := f.appParams(AppFeishu, FeishuUpdateCard)
	if len(updates) != 1 || updates[0]["message_id"] != "om_done_1" {
		t.Fatalf("later arrivals must not PATCH the chain: updates=%v, want only om_done_1", updates)
	}
	if posts = f.appParams(AppFeishu, FeishuPost); len(posts) != 2 {
		t.Fatalf("third arrival posted %d, want no immediate replacement chain", len(posts))
	}
}
