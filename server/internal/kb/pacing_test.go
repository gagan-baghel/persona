package kb

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"hash/fnv"
	"math/rand/v2"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"testing"
	"time"
)

// pacingModel is a counting fake model: it answers each step by the shape it is asked for and counts the calls.
type pacingModel struct {
	mu                                   sync.Mutex
	chats, projects, distills, merges, n int
}

var pacingProjectTag = regexp.MustCompile(`#proj=([a-z]+)`)

var pacingProjectNames = map[string]string{"alpha": "Alpha Launch", "beta": "Beta Migration", "gamma": "Gamma Search", "delta": "Delta Billing"}

func (m *pacingModel) JSONMax(_ context.Context, _, user string, _ int, out any) error {
	m.mu.Lock()
	m.n++
	n := m.n
	var reply any
	switch out.(type) {
	case *chatDigest:
		m.chats++
		project := "Alpha Launch"
		if tag := pacingProjectTag.FindStringSubmatch(user); tag != nil {
			project = pacingProjectNames[tag[1]]
		}
		reply = map[string]any{"summary": fmt.Sprintf("## What\nDiscussion, take %d", n), "one_line": "busy", "importance": "P1",
			"relevance": 70, "tags": []string{"work"},
			"projects": []map[string]any{{"name": project, "kind": "long", "update": fmt.Sprintf("progress %d", n)}}}
	case *projectDigest:
		m.projects++
		reply = map[string]any{"summary": fmt.Sprintf("## Goal\nShip, take %d", n), "one_line": "moving", "goal": "ship",
			"kind": "long", "status": "active", "importance": "P1", "relevance": 70, "keywords": []string{"ship"}}
	case *distillDigest:
		m.distills++
		h := fnv.New32a()
		_, _ = h.Write([]byte(user))
		topic := []string{"Release practice", "Data model", "Search quality", "Billing rules"}[h.Sum32()%4]
		reply = map[string]any{"points": []map[string]any{
			{"topic": topic, "kind": "fact", "text": fmt.Sprintf("fact %d", n)},
			{"topic": topic, "kind": "decision", "text": fmt.Sprintf("decision %d", n)},
		}}
	case *mergeDigest:
		m.merges++
		from := make([]string, mergeBatch)
		for i := range from {
			from[i] = fmt.Sprintf("c%d", i+1)
		}
		reply = map[string]any{"note": "kept", "ops": []map[string]any{{"op": "add", "from": from, "kind": "fact", "text": fmt.Sprintf("merged %d", n)}}}
	default:
		m.mu.Unlock()
		return errors.New("pacingModel: unexpected call")
	}
	m.mu.Unlock()
	raw, _ := json.Marshal(reply)
	return json.Unmarshal(raw, out)
}

func (m *pacingModel) counts() (chats, projects, distills, merges int) {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.chats, m.projects, m.distills, m.merges
}

// pacingClock is a fake clock the engine reads through Engine.clock.
type pacingClock struct{ now time.Time }

func (c *pacingClock) advance(d time.Duration) { c.now = c.now.Add(d) }

// pacingEngine is an engine over a store in dir with the fake clock and the counting model, under pacing.
func pacingEngine(t *testing.T, dir string, clock *pacingClock, m Model, pace Pacing) *Engine {
	t.Helper()
	st, err := NewStore(dir)
	if err != nil {
		t.Fatal(err)
	}
	e := &Engine{Store: st, Model: m, Owner: "me", Logf: func(string, ...any) {}, Pacing: func() Pacing { return pace }}
	e.clock = func() time.Time { return clock.now }
	return e
}

func pacingStart() time.Time {
	y, mo, d := time.Now().AddDate(0, 0, -3).Date()
	return time.Date(y, mo, d, 0, 0, 0, 0, time.Local)
}

// pacingChat makes a group chat about project (a pacingProjectNames key).
func pacingChat(t *testing.T, e *Engine, id, project string, at time.Time) *Chat {
	t.Helper()
	c := &Chat{ID: id, Source: "lark", SourceID: id, Kind: "group", Name: "Squad " + id + " #proj=" + project, Created: at.Add(-time.Hour), LastAt: at.Add(-time.Hour),
		People: []string{"lark-u-" + id}}
	if err := e.Store.PutChat(c); err != nil {
		t.Fatal(err)
	}
	return c
}

// say appends n messages to chat id at now, one a second, as the archive does (pending count, last message time).
func say(t *testing.T, e *Engine, id string, now time.Time, n int) {
	t.Helper()
	c, ok := e.Store.Chat(id)
	if !ok {
		t.Fatalf("no chat %s", id)
	}
	lines := make([]Line, n)
	for i := range lines {
		lines[i] = Line{At: now.Add(time.Duration(i) * time.Second), Sender: "Sam", Text: fmt.Sprintf("message %d at %s", i, now.Format("15:04"))}
	}
	if err := e.Store.AppendMessages(c, lines); err != nil {
		t.Fatal(err)
	}
	c, _ = e.Store.Chat(id)
	c.Pending += n
	c.LastAt = lines[n-1].At
	if err := e.Store.PutChat(c); err != nil {
		t.Fatal(err)
	}
}

// pacingRound is one minute of the knowledge base loop as its lanes run it (kb_lanes.go, kb.go): compression (8 a
// round), project rewrites (3), then the topics lane's distill and merge (2 each). The timelines' file times follow
// the fake clock, so their quiet rule reads the simulated day.
func pacingRound(t *testing.T, e *Engine) {
	t.Helper()
	ctx := context.Background()
	for i, c := range e.DueForCompression(e.now()) {
		if i >= 8 {
			break
		}
		if err := e.Compress(ctx, c); err != nil {
			t.Fatal(err)
		}
	}
	e.RefreshProjects(ctx, 3)
	e.DistillTopics(ctx, 2)
	e.RefreshTopics(ctx, 2)
	for _, p := range e.Store.Projects() {
		path := e.Store.path(KindProject, p.Slug, "log.md")
		if info, err := os.Stat(path); err == nil && info.ModTime().After(e.now()) {
			_ = os.Chtimes(path, e.now(), e.now())
		}
	}
}

func mustProject(t *testing.T, e *Engine, slug string) *Project {
	t.Helper()
	p, ok := e.Store.Project(slug)
	if !ok {
		t.Fatalf("no project %s", slug)
	}
	return p
}

func TestParsePacing(t *testing.T) {
	p, err := ParsePacing(nil)
	if err != nil || p != DefaultPacing() {
		t.Fatalf("empty document = %+v, %v; want the defaults", p, err)
	}
	p, err = ParsePacing([]byte(`{"chat_min_interval":"90m","merge_batch":5}`))
	want := DefaultPacing()
	want.chatEvery, want.mergeBatch = 90*time.Minute, 5
	if err != nil || p != want {
		t.Fatalf("partial document = %+v, %v; want %+v", p, err, want)
	}
	p, err = ParsePacing([]byte(`{"chat_min_interval":"0s","project_cooldown":"0s","distill_cooldown":"0s","merge_batch":1,"merge_wait":"0s"}`))
	if err != nil || p.chatEvery != 0 || p.projectEvery != 0 || p.distillEvery != 0 || p.mergeBatch != 1 || p.mergeWait != 0 {
		t.Fatalf("no-wait document = %+v, %v", p, err)
	}
	raw, _ := json.Marshal(DefaultPacing())
	if string(raw) != `{"chat_min_interval":"3h0m0s","chat_min_lines":50,"project_cooldown":"4h0m0s","distill_cooldown":"6h0m0s","merge_batch":20,"merge_wait":"12h0m0s"}` {
		t.Fatalf("defaults as a document = %s", raw)
	}
	if back, err := ParsePacing(raw); err != nil || back != DefaultPacing() {
		t.Fatalf("the written document does not read back: %+v, %v", back, err)
	}
	for _, bad := range []string{`{"chat_min_interval":"-1h"}`, `{"project_cooldown":"169h"}`, `{"merge_wait":"soon"}`,
		`{"merge_batch":0}`, `{"merge_batch":41}`, `{"chat_min_lines":0}`, `{"cooldown":"1h"}`, `[1]`} {
		if _, err := ParsePacing([]byte(bad)); err == nil {
			t.Errorf("%s was accepted", bad)
		}
	}
}

// A chat compressed less than chat_min_interval ago waits while fewer than chat_min_lines messages are new, then is
// compressed with all of them; 50 new messages make it due at once, as before pacing.
func TestChatCompressionWaitsItsInterval(t *testing.T) {
	clock := &pacingClock{now: pacingStart().Add(9 * time.Hour)}
	m := &pacingModel{}
	e := pacingEngine(t, t.TempDir(), clock, m, DefaultPacing())
	pacingChat(t, e, "c1", "alpha", clock.now)
	say(t, e, "c1", clock.now, 3)
	clock.advance(compressQuiet + time.Minute)
	if !isDue(e, "c1", clock.now) {
		t.Fatal("a chat never compressed is not due after a quiet while")
	}
	pacingRound(t, e)
	first := mustChat(t, e, "c1").CompressedAt

	clock.advance(20 * time.Minute)
	say(t, e, "c1", clock.now, 5)
	clock.advance(compressQuiet + time.Minute)
	if isDue(e, "c1", clock.now) {
		t.Fatal("a chat compressed half an hour ago is due again with 5 new messages")
	}
	// The zero pacing is the rule before pacing: due after the quiet while.
	e.Pacing = func() Pacing { return Pacing{} }
	if !isDue(e, "c1", clock.now) {
		t.Fatal("without pacing the quiet chat is not due")
	}
	e.Pacing = func() Pacing { return DefaultPacing() }
	clock.now = first.Add(3 * time.Hour)
	if !isDue(e, "c1", clock.now) {
		t.Fatal("the chat is not due once its interval is over")
	}
	pacingRound(t, e)
	if c := mustChat(t, e, "c1"); c.Pending != 0 {
		t.Fatalf("the waiting messages were not compressed: pending %d", c.Pending)
	}
	if chats, _, _, _ := m.counts(); chats != 2 {
		t.Fatalf("compressions = %d, want 2", chats)
	}
}

func TestChatCompressionFiftyLinesOverride(t *testing.T) {
	clock := &pacingClock{now: pacingStart().Add(9 * time.Hour)}
	e := pacingEngine(t, t.TempDir(), clock, &pacingModel{}, DefaultPacing())
	pacingChat(t, e, "c1", "alpha", clock.now)
	say(t, e, "c1", clock.now, 2)
	clock.advance(compressQuiet)
	pacingRound(t, e)
	clock.advance(time.Minute)
	say(t, e, "c1", clock.now, 49)
	if isDue(e, "c1", clock.now) {
		t.Fatal("49 new messages, still talking, a minute after the last compression: due")
	}
	say(t, e, "c1", clock.now.Add(time.Minute), 1)
	if !isDue(e, "c1", clock.now.Add(time.Minute)) {
		t.Fatal("50 new messages do not make the chat due at once")
	}
}

func mustChat(t *testing.T, e *Engine, id string) *Chat {
	t.Helper()
	c, ok := e.Store.Chat(id)
	if !ok {
		t.Fatalf("no chat %s", id)
	}
	return c
}

// markNews logs a line into the project as a background writer does (an Agent's turn, a to-do's outcome): dirty.
func markNews(t *testing.T, e *Engine, slug, line string) {
	t.Helper()
	if _, err := e.Apply(KindProject, slug, Update{Log: line, Source: "Agent"}); err != nil {
		t.Fatal(err)
	}
	if !mustProject(t, e, slug).Dirty {
		t.Fatal("the news did not mark the project")
	}
}

// rewrittenProject is a project the model rewrote at clock's now.
func rewrittenProject(t *testing.T, e *Engine, clock *pacingClock, m *pacingModel) string {
	t.Helper()
	slug, err := e.Apply(KindProject, "Alpha Launch", Update{Name: "Alpha Launch", Kind: "long", Log: "kickoff"})
	if err != nil {
		t.Fatal(err)
	}
	if n := e.RefreshProjects(context.Background(), 3); n != 1 {
		t.Fatalf("first rewrite: %d", n)
	}
	if p := mustProject(t, e, slug); p.Dirty || !p.RewrittenAt.Equal(clock.now.UTC()) {
		t.Fatalf("after the rewrite: dirty %v, rewritten at %v, want %v", p.Dirty, p.RewrittenAt, clock.now.UTC())
	}
	return slug
}

// The marks a project gets inside its cooldown are one rewrite at its end.
func TestProjectRewriteCooldownCoalesces(t *testing.T) {
	clock := &pacingClock{now: pacingStart().Add(9 * time.Hour)}
	m := &pacingModel{}
	e := pacingEngine(t, t.TempDir(), clock, m, DefaultPacing())
	slug := rewrittenProject(t, e, clock, m)
	start := clock.now
	for _, at := range []time.Duration{10 * time.Minute, time.Hour, 2 * time.Hour, 3*time.Hour + 59*time.Minute} {
		clock.now = start.Add(at)
		markNews(t, e, slug, "news at "+at.String())
		if n := e.RefreshProjects(context.Background(), 3); n != 0 {
			t.Fatalf("rewritten %v after the last rewrite", at)
		}
	}
	var rewrites []time.Duration
	for clock.now = start.Add(4 * time.Hour); clock.now.Before(start.Add(9 * time.Hour)); clock.advance(time.Minute) {
		if e.RefreshProjects(context.Background(), 3) > 0 {
			rewrites = append(rewrites, clock.now.Sub(start))
		}
	}
	if len(rewrites) != 1 || rewrites[0] != 4*time.Hour {
		t.Fatalf("rewrites after the four marks: %v, want one at 4h", rewrites)
	}
	if _, projects, _, _ := m.counts(); projects != 2 {
		t.Fatalf("model rewrites = %d, want 2", projects)
	}
	if p := mustProject(t, e, slug); p.Dirty {
		t.Fatal("still dirty after the coalesced rewrite")
	}
}

// A restart (a new store and engine over the same directory) keeps the marks and the cooldown.
func TestProjectCooldownSurvivesRestart(t *testing.T) {
	dir := t.TempDir()
	clock := &pacingClock{now: pacingStart().Add(9 * time.Hour)}
	m := &pacingModel{}
	e := pacingEngine(t, dir, clock, m, DefaultPacing())
	slug := rewrittenProject(t, e, clock, m)
	start := clock.now
	clock.advance(30 * time.Minute)
	markNews(t, e, slug, "news before the restart")

	clock.advance(30 * time.Minute)
	e = pacingEngine(t, dir, clock, m, DefaultPacing())
	p := mustProject(t, e, slug)
	if !p.Dirty || !p.RewrittenAt.Equal(start.UTC()) {
		t.Fatalf("after the restart: dirty %v, rewritten at %v; want dirty, %v", p.Dirty, p.RewrittenAt, start.UTC())
	}
	if n := e.RefreshProjects(context.Background(), 3); n != 0 {
		t.Fatal("the restart started the cooldown over: rewritten an hour after the last rewrite")
	}
	clock.now = start.Add(4 * time.Hour)
	if n := e.RefreshProjects(context.Background(), 3); n != 1 {
		t.Fatal("the mark made before the restart was not rewritten at the end of the cooldown")
	}
	if _, projects, _, _ := m.counts(); projects != 2 {
		t.Fatalf("model rewrites = %d, want 2", projects)
	}
}

// The owner or the assistant asking for a project's refresh (kb_update refresh) rewrites it at the next round, inside
// its cooldown; the background writers' news does not.
func TestExplicitRefreshBypassesCooldown(t *testing.T) {
	dir := t.TempDir()
	clock := &pacingClock{now: pacingStart().Add(9 * time.Hour)}
	m := &pacingModel{}
	e := pacingEngine(t, dir, clock, m, DefaultPacing())
	slug := rewrittenProject(t, e, clock, m)
	clock.advance(5 * time.Minute)
	markNews(t, e, slug, "background news")
	if n := e.RefreshProjects(context.Background(), 3); n != 0 {
		t.Fatal("background news skipped the cooldown")
	}
	if _, err := e.ApplyUser(KindProject, slug, UserUpdate{Refresh: true}); err != nil {
		t.Fatal(err)
	}
	// The request is in the file: a restart before the next round keeps it.
	e = pacingEngine(t, dir, clock, m, DefaultPacing())
	if p := mustProject(t, e, slug); !p.RefreshAsked || !p.Dirty {
		t.Fatalf("the refresh request is not kept: asked %v, dirty %v", p.RefreshAsked, p.Dirty)
	}
	clock.advance(time.Minute)
	if n := e.RefreshProjects(context.Background(), 3); n != 1 {
		t.Fatal("the refresh request waited for the cooldown")
	}
	if p := mustProject(t, e, slug); p.RefreshAsked || p.Dirty || !p.RewrittenAt.Equal(clock.now.UTC()) {
		t.Fatalf("after the requested rewrite: asked %v, dirty %v, rewritten at %v", p.RefreshAsked, p.Dirty, p.RewrittenAt)
	}
	if _, err := e.ApplyUser(KindChat, "c1", UserUpdate{Refresh: true}); err == nil || !strings.Contains(err.Error(), "projects") {
		t.Fatalf("refresh of a chat: %v, want refused", err)
	}
}

// Forgetting a source is the owner's request too: the projects whose timelines lost its lines are rewritten at the
// next round, so their summaries do not keep what was forgotten for the rest of a cooldown.
func TestForgetRewritesInsideTheCooldown(t *testing.T) {
	clock := &pacingClock{now: pacingStart().Add(9 * time.Hour)}
	m := &pacingModel{}
	e := pacingEngine(t, t.TempDir(), clock, m, DefaultPacing())
	slug := rewrittenProject(t, e, clock, m)
	c := pacingChat(t, e, "imessage-0123456789ab", "alpha", clock.now)
	c.Source = "imessage"
	if err := e.Store.PutChat(c); err != nil {
		t.Fatal(err)
	}
	p := mustProject(t, e, slug)
	p.Chats = append(p.Chats, c.ID)
	if err := e.Store.PutProject(p); err != nil {
		t.Fatal(err)
	}
	if err := e.Store.AppendLog(slug, clock.now, c.Name, "a line from the source"); err != nil {
		t.Fatal(err)
	}
	clock.advance(10 * time.Minute)
	if got, err := e.ForgetSource("imessage"); err != nil || len(got.Projects) != 1 {
		t.Fatalf("forget: %+v, %v", got, err)
	}
	if n := e.RefreshProjects(context.Background(), 3); n != 1 {
		t.Fatal("the project that lost the forgotten lines waits for its cooldown")
	}
}

// The keyword backfill runs once: a marker keeps later starts from marking the same projects again.
func TestSeedKeywordsIsAOneTimeMigration(t *testing.T) {
	dir := t.TempDir()
	clock := &pacingClock{now: pacingStart().Add(9 * time.Hour)}
	e := pacingEngine(t, dir, clock, &pacingModel{}, DefaultPacing())
	p := &Project{Slug: "old-work", Name: "Old Work", Kind: "long", Status: "active", Created: clock.now.Add(-48 * time.Hour)}
	if err := e.Store.PutProject(p); err != nil {
		t.Fatal(err)
	}
	if n := e.SeedKeywords(60 * 24 * time.Hour); n != 1 {
		t.Fatalf("first start marked %d, want 1", n)
	}
	if _, err := os.Stat(filepath.Join(dir, KindProject, seedKeywordsFile)); err != nil {
		t.Fatalf("no marker: %v", err)
	}
	// The rewrite cleared the mark without giving keywords (the model gave none); then the hub restarts twice.
	p = mustProject(t, e, "old-work")
	p.Dirty = false
	if err := e.Store.writeProjectReplayMetadata(p); err != nil { // as commitProject writes it

		t.Fatal(err)
	}
	for range 2 {
		e = pacingEngine(t, dir, clock, &pacingModel{}, DefaultPacing())
		if n := e.SeedKeywords(60 * 24 * time.Hour); n != 0 {
			t.Fatalf("a later start marked %d project(s) again", n)
		}
		if mustProject(t, e, "old-work").Dirty {
			t.Fatal("a later start marked the project dirty again")
		}
	}
	if ids := e.Store.IDs(KindProject); len(ids) != 1 {
		t.Fatalf("the marker is listed as a project: %v", ids)
	}
}

// A project distilled to the end of its timeline waits distill_cooldown before its new lines are distilled; a pass that
// stopped short of the end goes on at once.
func TestDistillCooldown(t *testing.T) {
	clock := &pacingClock{now: pacingStart().Add(9 * time.Hour)}
	m := &pacingModel{}
	e := pacingEngine(t, t.TempDir(), clock, m, DefaultPacing())
	slug, err := e.Apply(KindProject, "Alpha Launch", Update{Name: "Alpha Launch", Kind: "long", Log: "kickoff"})
	if err != nil {
		t.Fatal(err)
	}
	due := func() bool {
		for _, src := range e.dueForDistill(clock.now) {
			if src.kind == KindProject && src.id == slug {
				return true
			}
		}
		return false
	}
	if !due() {
		t.Fatal("a project never distilled is not due")
	}
	if n := e.DistillTopics(context.Background(), 2); n == 0 {
		t.Fatal("not distilled")
	}
	start := clock.now
	clock.advance(time.Hour)
	for i := range distillBatch {
		markNews(t, e, slug, fmt.Sprintf("line %d", i))
	}
	if due() {
		t.Fatalf("%d new lines an hour after the last pass: due", distillBatch)
	}
	clock.now = start.Add(6 * time.Hour)
	if !due() {
		t.Fatal("not due once the cooldown is over")
	}
	// A pass cut short (its mark carries no size: the call's input was full) is not a new pass.
	mark := e.Store.topicMark(KindProject, slug)
	mark.Size, mark.At = 0, clock.now
	if err := e.Store.putTopicMark(KindProject, slug, mark); err != nil {
		t.Fatal(err)
	}
	if !due() {
		t.Fatal("the rest of a pass cut short waits for the cooldown")
	}
}

// pendingTopic is a topic with n candidates filed at since.
func pendingTopic(t *testing.T, e *Engine, slug string, n int, since time.Time) {
	t.Helper()
	f := topicFile{}
	for i := range n {
		f.Pending = append(f.Pending, TopicPoint{Kind: "fact", Text: fmt.Sprintf("candidate %d", i), Sources: []TopicSource{{Kind: KindChat, ID: "c1"}}})
	}
	tp := &Topic{Slug: slug, Name: slug, Created: since}
	if err := e.Store.writeTopic(tp, f, since); err != nil {
		t.Fatal(err)
	}
	if got, _ := e.Store.Topic(slug); got.Waiting != n || !got.WaitingSince.Equal(since) {
		t.Fatalf("topic %s: waiting %d since %v, want %d since %v", slug, got.Waiting, got.WaitingSince, n, since)
	}
}

// A topic's candidates wait for merge_batch of them or for merge_wait since the oldest.
func TestMergeWaitsForABatchOrTheOldestsWait(t *testing.T) {
	clock := &pacingClock{now: pacingStart().Add(9 * time.Hour)}
	m := &pacingModel{}
	e := pacingEngine(t, t.TempDir(), clock, m, DefaultPacing())
	pendingTopic(t, e, "few", 3, clock.now)
	pendingTopic(t, e, "batch", defaultMergeBatch, clock.now)
	start := clock.now
	clock.advance(time.Minute)
	if n := e.RefreshTopics(context.Background(), 2); n != 1 {
		t.Fatalf("merges at once = %d, want only the full batch", n)
	}
	if tp, _ := e.Store.Topic("batch"); tp.Dirty || tp.Waiting != 0 || !tp.WaitingSince.IsZero() {
		t.Fatalf("the merged topic still waits: %+v", tp)
	}
	// More candidates for the small topic later do not move its oldest's time.
	clock.now = start.Add(6 * time.Hour)
	f, _ := e.Store.topicFile("few")
	f.Pending = append(f.Pending, TopicPoint{Kind: "fact", Text: "later", Sources: []TopicSource{{Kind: KindChat, ID: "c1"}}})
	tp, _ := e.Store.Topic("few")
	if err := e.Store.writeTopic(tp, f, clock.now); err != nil {
		t.Fatal(err)
	}
	if tp, _ = e.Store.Topic("few"); tp.Waiting != 4 || !tp.WaitingSince.Equal(start) {
		t.Fatalf("waiting %d since %v, want 4 since %v", tp.Waiting, tp.WaitingSince, start)
	}
	clock.now = start.Add(12*time.Hour - time.Minute)
	if n := e.RefreshTopics(context.Background(), 2); n != 0 {
		t.Fatal("4 candidates merged before the oldest waited 12h")
	}
	clock.now = start.Add(12 * time.Hour)
	if n := e.RefreshTopics(context.Background(), 2); n != 1 {
		t.Fatal("the candidates were not merged once the oldest waited 12h")
	}
	if _, _, _, merges := m.counts(); merges != 2 {
		t.Fatalf("merges = %d, want 2", merges)
	}
	// A topic written before pacing (no waiting time) is merged as before.
	pendingTopic(t, e, "legacy", 1, clock.now)
	tp, _ = e.Store.Topic("legacy")
	tp.Waiting, tp.WaitingSince = 0, time.Time{}
	if err := e.Store.putEntity(KindTopic, tp.Slug, tp, &tp.Tagging, false); err != nil {
		t.Fatal(err)
	}
	if n := e.RefreshTopics(context.Background(), 2); n != 1 {
		t.Fatal("a topic from before pacing waits")
	}
}

// pacingDay is a synthetic busy day: twelve group chats about four projects. From 08:00 to 22:00 each chat has a short
// exchange (2–8 messages a minute apart) roughly every 25–75 minutes; one chat has a 70-message incident from 14:00.
type pacingBurst struct {
	chat string
	at   time.Duration // from the day's start
	n    int
}

func pacingDay() (chats map[string]string, bursts []pacingBurst) {
	r := rand.New(rand.NewPCG(7, 11))
	chats = map[string]string{}
	projects := []string{"alpha", "beta", "gamma", "delta"}
	for i := range 12 {
		id := fmt.Sprintf("g%02d", i+1)
		chats[id] = projects[i%4]
		for at := 8*time.Hour + time.Duration(r.IntN(60))*time.Minute; at < 22*time.Hour; at += time.Duration(25+r.IntN(51)) * time.Minute {
			bursts = append(bursts, pacingBurst{id, at, 2 + r.IntN(7)})
		}
	}
	for i := range 70 {
		bursts = append(bursts, pacingBurst{"g01", 14*time.Hour + time.Duration(i)*time.Minute, 1})
	}
	return chats, bursts
}

type pacingReplay struct{ chats, projects, distills, merges, messages int }

// replayDay runs the synthetic day minute by minute under pace, then 36 quiet hours so everything waiting settles.
// It returns the model calls made during the day, and those made in all, and fails when anything is left unprocessed.
func replayDay(t *testing.T, pace Pacing) (day, all pacingReplay) {
	t.Helper()
	start := pacingStart()
	clock := &pacingClock{now: start}
	m := &pacingModel{}
	e := pacingEngine(t, t.TempDir(), clock, m, pace)
	chats, bursts := pacingDay()
	for id, project := range chats {
		pacingChat(t, e, id, project, start)
	}
	at := map[time.Duration][]pacingBurst{}
	for _, b := range bursts {
		for i := range b.n {
			at[b.at+time.Duration(i)*time.Minute] = append(at[b.at+time.Duration(i)*time.Minute], pacingBurst{b.chat, 0, 1})
			day.messages++
		}
	}
	for minute := time.Duration(0); minute < 60*time.Hour; minute += time.Minute {
		clock.now = start.Add(minute)
		for _, b := range at[minute] {
			say(t, e, b.chat, clock.now, b.n)
		}
		pacingRound(t, e)
		if minute == 24*time.Hour-time.Minute {
			day.chats, day.projects, day.distills, day.merges = m.counts()
		}
	}
	all.chats, all.projects, all.distills, all.merges = m.counts()
	all.messages = day.messages
	// Nothing is lost: every message compressed, every project rewritten, every timeline distilled, every candidate merged.
	for _, c := range e.Store.Chats() {
		if c.Pending != 0 {
			t.Errorf("chat %s: %d message(s) never compressed", c.ID, c.Pending)
		}
	}
	for _, p := range e.Store.Projects() {
		if p.Dirty {
			t.Errorf("project %s: still dirty", p.Slug)
		}
		if mark := e.Store.topicMark(KindProject, p.Slug); mark.Lines != len(e.Store.timeline(p.Slug)) {
			t.Errorf("project %s: %d of %d timeline lines distilled", p.Slug, mark.Lines, len(e.Store.timeline(p.Slug)))
		}
	}
	for _, tp := range e.Store.Topics() {
		if tp.Dirty || tp.Waiting != 0 {
			t.Errorf("topic %s: %d candidate(s) never merged", tp.Slug, tp.Waiting)
		}
	}
	return day, all
}

// The synthetic busy day rewrites far fewer summaries under the default pacing than under the rules before it, and
// every message, mark and candidate is still processed.
func TestPacingBusyDayReplay(t *testing.T) {
	if testing.Short() {
		t.Skip("replays a simulated day and a half twice")
	}
	oldDay, oldAll := replayDay(t, Pacing{})
	newDay, newAll := replayDay(t, DefaultPacing())
	t.Logf("synthetic busy day: %d messages in 12 chats about 4 projects", oldDay.messages)
	t.Logf("in the 24h day   before pacing: chats %d, projects %d, distills %d, merges %d; with pacing: chats %d, projects %d, distills %d, merges %d",
		oldDay.chats, oldDay.projects, oldDay.distills, oldDay.merges, newDay.chats, newDay.projects, newDay.distills, newDay.merges)
	t.Logf("until all settled before pacing: chats %d, projects %d, distills %d, merges %d; with pacing: chats %d, projects %d, distills %d, merges %d",
		oldAll.chats, oldAll.projects, oldAll.distills, oldAll.merges, newAll.chats, newAll.projects, newAll.distills, newAll.merges)
	for _, c := range []struct {
		name     string
		old, new int
	}{
		{"chat compressions", oldAll.chats, newAll.chats},
		{"project rewrites", oldAll.projects, newAll.projects},
		{"distill calls", oldAll.distills, newAll.distills},
		{"topic merges", oldAll.merges, newAll.merges},
	} {
		// At least a third fewer, counting what the pacing put off until after the day.
		if c.new*3 > c.old*2 {
			t.Errorf("%s: %d with pacing, %d before: not a third fewer", c.name, c.new, c.old)
		}
	}
}

// One chat's news does not run the chain (compression, project rewrite, distill, merge) end to end: each step waits its
// own time. A first exchange runs the first three, whose steps never ran (the distill twice: the project's timeline and
// the chat's summary); the merge waits for its batch. A second exchange an hour later starts none of them.
func TestCascadeStepsKeepTheirOwnWaits(t *testing.T) {
	start := pacingStart().Add(9 * time.Hour)
	clock := &pacingClock{now: start}
	m := &pacingModel{}
	e := pacingEngine(t, t.TempDir(), clock, m, DefaultPacing())
	pacingChat(t, e, "c1", "alpha", start)
	run := func(from time.Duration, minutes int) {
		for i := range minutes {
			clock.now = start.Add(from + time.Duration(i)*time.Minute)
			pacingRound(t, e)
		}
	}
	say(t, e, "c1", start, 4)
	run(0, 60)
	if chats, projects, distills, merges := m.counts(); chats != 1 || projects != 1 || distills != 2 || merges != 0 {
		t.Fatalf("first exchange: compressions %d, rewrites %d, distills %d, merges %d; want 1, 1, 2, 0", chats, projects, distills, merges)
	}
	clock.now = start.Add(time.Hour)
	say(t, e, "c1", clock.now, 4)
	run(time.Hour, 60)
	if chats, projects, distills, merges := m.counts(); chats != 1 || projects != 1 || distills != 2 || merges != 0 {
		t.Fatalf("an hour later: compressions %d, rewrites %d, distills %d, merges %d; want still 1, 1, 2, 0", chats, projects, distills, merges)
	}
	if c := mustChat(t, e, "c1"); c.Pending != 4 {
		t.Fatalf("the second exchange's messages are not kept for the next compression: pending %d", c.Pending)
	}
}
