package knowledge

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/ai"
	"github.com/nwverse/persona/server/internal/kb"
	"github.com/nwverse/persona/server/internal/prompts"
)

// The organize lane's daily tidy (kb_organize.go) against a fake hub, a real knowledge base on disk and a fake model:
// when it runs and when it does not, what it asks the model and what it lets through to the topic organizing
// interface, and what it leaves alone. Every topic, subtopic and point below is a placeholder.

// organizeModelFake answers the lane's calls from answer, and keeps what it was asked.
type organizeModelFake struct {
	mu     sync.Mutex
	asked  [][2]string // system, user
	answer func(n int, system, user string) (string, error)
	during func(n int) // runs before the answer, with the call's number (from 1)
}

func (m *organizeModelFake) JSONMax(_ context.Context, system, user string, _ int, out any) error {
	m.mu.Lock()
	m.asked = append(m.asked, [2]string{system, user})
	n, answer, during := len(m.asked), m.answer, m.during
	m.mu.Unlock()
	if during != nil {
		during(n)
	}
	if answer == nil {
		return errors.New("the fake model was not asked to answer")
	}
	raw, err := answer(n, system, user)
	if err != nil {
		return err
	}
	return json.Unmarshal([]byte(raw), out)
}

func (m *organizeModelFake) calls() int {
	m.mu.Lock()
	defer m.mu.Unlock()
	return len(m.asked)
}

// organizeSeen is one organizing call the lane made.
type organizeSeen struct {
	slug string
	o    kb.TopicOrganize
}

// organizeRig is a knowledge base with the topics on, the switch on and the user in Shanghai, and the lane's own
// bookkeeping with a clock a test sets.
type organizeRig struct {
	t    *testing.T
	f    *fakeHub
	c    *Component
	e    *kb.Engine
	r    *kbOrganizeRuns
	m    *organizeModelFake
	zone *time.Location
	now  time.Time

	mu   sync.Mutex
	seen []organizeSeen
}

func newOrganizeRig(t *testing.T) *organizeRig {
	t.Helper()
	g := &organizeRig{t: t, f: newFakeHub(), m: &organizeModelFake{}}
	g.f.setTopics(true)
	g.f.setZone(t, "Asia/Shanghai")
	g.zone, _ = time.LoadLocation("Asia/Shanghai")
	g.c = newKBService(t, g.f)
	g.e = kbEng(t, g.c)
	g.e.ModelFor = func(string) kb.Model { return g.m }
	g.now = time.Date(2026, 12, 14, 3, 30, 0, 0, g.zone)
	g.handsOff()
	topics := &kbScans{}
	topics.ran(g.now, false) // the topics lane ran and has no work left
	g.r = &kbOrganizeRuns{topics: topics, clock: func() time.Time { return g.now }}
	g.r.organize = func(e *kb.Engine, slug string, o kb.TopicOrganize, now time.Time) (kb.TopicOrganizeResult, error) {
		g.mu.Lock()
		g.seen = append(g.seen, organizeSeen{slug, o})
		g.mu.Unlock()
		return e.OrganizeTopic(slug, o, kb.PipelineWriter, true, now)
	}
	g.switchOn(true)
	return g
}

// handsOff sets the engine's clock an hour behind the lane's: the user's edits a test makes (its topics, made by hand)
// are then always older than organizeQuiet when the lane looks, whatever the machine's own time. On the machine's
// clock they were stamped at the real time, and a lane clock up to ten minutes after it waited for the user.
func (g *organizeRig) handsOff() {
	g.e.SetClock(func() time.Time { return g.now.Add(-time.Hour) })
}

func (g *organizeRig) switchOn(on bool) {
	g.t.Helper()
	if _, err := g.c.putOrganizing(context.Background(), kbOrganizingDoc{Enabled: on, Limits: g.limits()}, nil); err != nil {
		g.t.Fatal(err)
	}
}

// limits are the document's limits as they stand.
func (g *organizeRig) limits() *kbOrganizingLimits {
	if cur := g.c.kb.organizing.cur.Load(); cur != nil {
		return cur.doc.Limits
	}
	return nil
}

func (g *organizeRig) setLimits(topics, calls int) {
	g.t.Helper()
	doc := g.c.kbOrganizingNow()
	doc.Limits = &kbOrganizingLimits{DailyTopics: topics, DailyCalls: calls}
	if _, err := g.c.putOrganizing(context.Background(), doc, nil); err != nil {
		g.t.Fatal(err)
	}
}

// lane runs the organize lane once.
func (g *organizeRig) lane() bool {
	g.t.Helper()
	return g.c.kbOrganizeLane(context.Background(), g.e, g.r)
}

func (g *organizeRig) organizeCalls() []organizeSeen {
	g.mu.Lock()
	defer g.mu.Unlock()
	return slices.Clone(g.seen)
}

// topic makes (or rewrites) a topic with these points, in the order given, as the curation leaves it.
func (g *organizeRig) topic(slug, name string, pts ...kb.TopicPoint) {
	g.t.Helper()
	if _, ok := g.e.Store.Topic(slug); !ok {
		r := httptest.NewRequest("PUT", "/api/v1/kb/topics/"+slug, strings.NewReader(`{"name":"`+name+`","create":true}`))
		w := httptest.NewRecorder()
		serveHTTP(g.c, w, r)
		if w.Code/100 != 2 {
			g.t.Fatalf("create %s: %d %s", slug, w.Code, w.Body.String())
		}
	}
	g.points(slug, pts...)
}

// points replaces a topic's points.json and its count.
func (g *organizeRig) points(slug string, pts ...kb.TopicPoint) {
	g.t.Helper()
	next := 1
	for _, p := range pts {
		next = max(next, organizeNumber(p.ID)+1)
	}
	file, err := json.Marshal(struct {
		Next   int             `json:"next"`
		Points []kb.TopicPoint `json:"points"`
	}{next, pts})
	if err != nil {
		g.t.Fatal(err)
	}
	dir := g.e.Store.Path("topics", slug)
	if err := os.WriteFile(filepath.Join(dir, "points.json"), file, 0o600); err != nil {
		g.t.Fatal(err)
	}
	raw, err := os.ReadFile(filepath.Join(dir, "meta.json"))
	if err != nil {
		g.t.Fatal(err)
	}
	var meta map[string]any
	if err := json.Unmarshal(raw, &meta); err != nil {
		g.t.Fatal(err)
	}
	meta["points"] = len(pts)
	out, _ := json.Marshal(meta)
	if err := os.WriteFile(filepath.Join(dir, "meta.json"), out, 0o600); err != nil {
		g.t.Fatal(err)
	}
}

// pathsOf is each point's path of a topic, as "a/b".
func (g *organizeRig) pathsOf(slug string) map[string]string {
	g.t.Helper()
	out := map[string]string{}
	for _, p := range g.e.Store.TopicPoints(slug) {
		out[p.ID] = strings.Join(p.Path, "/")
	}
	return out
}

func pt(id, text string, path ...string) kb.TopicPoint {
	return kb.TopicPoint{ID: id, Kind: "fact", Text: text, Path: path}
}

// bedsOld are the points of a topic with three subtopics: nodes 1 Soil, 2 Soil › Drainage, 3 Soil › Mixing, 4 Watering.
func bedsOld() []kb.TopicPoint {
	return []kb.TopicPoint{
		pt("p1", "Raised beds drain well", "Soil", "Drainage"),
		pt("p2", "Clay holds water", "Soil", "Drainage"),
		pt("p3", "Mix in compost each spring", "Soil", "Mixing"),
		pt("p4", "Water deeply, not often", "Watering"),
		pt("p5", "Mulch keeps water in", "Watering"),
	}
}

// bedsNew are bedsOld and two points that came after, at the topic's root.
func bedsNew() []kb.TopicPoint {
	return append(bedsOld(), pt("p6", "Sandy soil drains in minutes"), pt("p7", "Check the drip line every Monday"))
}

// answerPlace answers a placement call with the places given (topic → point id → node number).
func answerPlace(places map[string]map[string]int) func(int, string, string) (string, error) {
	return func(int, string, string) (string, error) {
		type entry struct {
			ID   string `json:"id"`
			Node int    `json:"node"`
		}
		type topic struct {
			Topic string  `json:"topic"`
			Place []entry `json:"place"`
		}
		var out struct {
			Topics []topic `json:"topics"`
		}
		for slug, ids := range places {
			tp := topic{Topic: slug}
			for id, node := range ids {
				tp.Place = append(tp.Place, entry{id, node})
			}
			slices.SortFunc(tp.Place, func(a, b entry) int { return strings.Compare(a.ID, b.ID) })
			out.Topics = append(out.Topics, tp)
		}
		slices.SortFunc(out.Topics, func(a, b topic) int { return strings.Compare(a.Topic, b.Topic) })
		raw, err := json.Marshal(out)
		return string(raw), err
	}
}

// started has the lane look once (the first look) at a topic as it is, then the new points come in.
func (g *organizeRig) started(slug, name string, old []kb.TopicPoint, now []kb.TopicPoint) {
	g.t.Helper()
	g.baseline(topicSpec{slug, name, old})
	g.points(slug, now...)
}

// topicSpec is a topic to make before the first look.
type topicSpec struct {
	slug, name string
	pts        []kb.TopicPoint
}

// baseline makes the topics and has the lane look once, as the switch is turned on: they are old from now on.
func (g *organizeRig) baseline(specs ...topicSpec) {
	g.t.Helper()
	for _, s := range specs {
		g.topic(s.slug, s.name, s.pts...)
	}
	if g.lane() {
		g.t.Fatal("the first look did work")
	}
}

// The switch off: the lane asks the model nothing, reads no topic and keeps no state, with new points waiting. With the
// topics off too, as the second half has it, it is the same.
func TestKBOrganizeOffCallsNoModel(t *testing.T) {
	g := newOrganizeRig(t)
	g.switchOn(false)
	g.topic("beds", "Beds", bedsNew()...)
	g.m.answer = answerPlace(map[string]map[string]int{"beds": {"p6": 2}})
	if g.lane() || g.m.calls() != 0 || len(g.organizeCalls()) != 0 {
		t.Fatalf("switched off: worked %v, %d model call(s), %d organizing call(s)", false, g.m.calls(), len(g.organizeCalls()))
	}
	var raw json.RawMessage
	if ok, _ := g.f.Store().Setting(context.Background(), organizeDailyKey, &raw); ok {
		t.Fatalf("switched off, yet state was kept: %s", raw)
	}
	g.switchOn(true)
	g.f.setTopics(false)
	if g.lane() || g.m.calls() != 0 {
		t.Fatal("the topics are off, yet the lane worked")
	}
	if got := g.pathsOf("beds")["p6"]; got != "" {
		t.Fatalf("p6 moved to %q", got)
	}
}

// The switch on, the first look leaves what is there as it is: no model call, no write; the tidy is for what comes after.
func TestKBOrganizeFirstLookLeavesWhatIsThere(t *testing.T) {
	g := newOrganizeRig(t)
	g.topic("beds", "Beds", bedsNew()...) // two new points are already at the root
	g.m.answer = answerPlace(map[string]map[string]int{"beds": {"p6": 2, "p7": 4}})
	if g.lane() || g.m.calls() != 0 || len(g.organizeCalls()) != 0 {
		t.Fatalf("the first look worked: %d model call(s), %d organizing call(s)", g.m.calls(), len(g.organizeCalls()))
	}
	if g.lane() || g.m.calls() != 0 { // nothing came after
		t.Fatal("the second look worked, with nothing new")
	}
	if p := g.pathsOf("beds"); p["p6"] != "" || p["p7"] != "" {
		t.Fatalf("what was there moved: %v", p)
	}
	if st := g.r.state; st == nil || st.Baseline.IsZero() || st.Topics["beds"].Max != 7 {
		t.Fatalf("state after the first look: %+v", st)
	}
}

// When the lane waits: before three in the morning of the user's day, once that day's tidy is done, while the topics
// lane has work left, while the user is at a topic; and what comes after each. A look that finds nothing new does
// not use up the day.
func TestKBOrganizeWhenItRuns(t *testing.T) {
	setup := func(t *testing.T) *organizeRig {
		g := newOrganizeRig(t)
		g.started("beds", "Beds", bedsOld(), bedsNew())
		g.m.answer = answerPlace(map[string]map[string]int{"beds": {"p6": 2, "p7": 4}})
		return g
	}
	t.Run("not yet", func(t *testing.T) {
		g := setup(t)
		g.now = time.Date(2026, 12, 14, 2, 59, 0, 0, g.zone)
		if g.lane() || g.m.calls() != 0 {
			t.Fatal("it worked before 03:00 of the user's day")
		}
		g.now = time.Date(2026, 12, 14, 3, 0, 0, 0, g.zone)
		if !g.lane() || g.m.calls() != 1 {
			t.Fatalf("at 03:00 it did not work: %d model call(s)", g.m.calls())
		}
	})
	t.Run("the zone is the user's", func(t *testing.T) {
		g := setup(t)
		g.now = time.Date(2026, 12, 13, 19, 0, 0, 0, time.UTC) // 03:00 on the 14th in Shanghai
		if !g.lane() || g.m.calls() != 1 {
			t.Fatalf("03:00 in the user's zone: %d model call(s)", g.m.calls())
		}
	})
	t.Run("once a day", func(t *testing.T) {
		g := setup(t)
		if !g.lane() || g.m.calls() != 1 {
			t.Fatal("the first run did not work")
		}
		g.points("beds", append(g.e.Store.TopicPoints("beds"), pt("p8", "Pruning waits for winter"))...)
		g.now = g.now.Add(5 * time.Hour)
		if g.lane() || g.m.calls() != 1 {
			t.Fatalf("it worked twice in a day: %d model call(s)", g.m.calls())
		}
		if g.r.state.Wait != organizeWaitDone {
			t.Fatalf("waiting for %q, want %q", g.r.state.Wait, organizeWaitDone)
		}
		g.now = g.now.Add(24 * time.Hour)
		if !g.lane() || g.m.calls() != 2 {
			t.Fatalf("the next day it did not work: %d model call(s)", g.m.calls())
		}
	})
	t.Run("the topics lane has work left", func(t *testing.T) {
		g := setup(t)
		g.r.topics.ran(g.now, true)
		if g.lane() || g.m.calls() != 0 || g.r.state.Wait != organizeWaitTopics {
			t.Fatalf("it worked with a backlog: %d model call(s), waiting for %q", g.m.calls(), g.r.state.Wait)
		}
		g.r.topics.ran(g.now, false)
		if !g.lane() || g.m.calls() != 1 {
			t.Fatalf("with the backlog gone it did not work: %d model call(s)", g.m.calls())
		}
	})
	t.Run("the topics lane has not run yet", func(t *testing.T) {
		g := setup(t)
		g.r.topics = &kbScans{}
		if g.lane() || g.m.calls() != 0 {
			t.Fatal("it worked before the topics lane ran once")
		}
	})
	t.Run("the user changed a topic", func(t *testing.T) {
		g := setup(t)
		g.e.SetClock(func() time.Time { return g.now.Add(-5 * time.Minute) })
		if _, err := g.e.Apply(kb.KindTopic, "beds", kb.Update{Note: "by hand"}); err != nil {
			t.Fatal(err)
		}
		if g.lane() || g.m.calls() != 0 || g.r.state.Wait != organizeWaitUser {
			t.Fatalf("it worked 5 minutes after the user's edit: %d model call(s), waiting for %q", g.m.calls(), g.r.state.Wait)
		}
		g.now = g.now.Add(5*time.Minute + time.Second)
		g.handsOff()
		if !g.lane() || g.m.calls() != 1 {
			t.Fatalf("10 minutes after the edit it did not work: %d model call(s)", g.m.calls())
		}
	})
	t.Run("nothing new", func(t *testing.T) {
		g := newOrganizeRig(t)
		g.started("beds", "Beds", bedsOld(), bedsOld())
		g.m.answer = answerPlace(nil)
		if g.lane() || g.m.calls() != 0 {
			t.Fatal("it worked with nothing new")
		}
		if g.r.state.Today.Done || g.r.state.Wait != organizeWaitContent {
			t.Fatalf("a look with nothing found used the day up: %+v", g.r.state.Today)
		}
		g.points("beds", bedsNew()...)
		g.now = g.now.Add(organizeRecheck + time.Minute)
		if !g.lane() || g.m.calls() != 1 {
			t.Fatalf("the same day, with news, it did not work: %d model call(s)", g.m.calls())
		}
	})
}

// New points go under the subtopics their topic has, in one batch for every topic of the day, each call first as a dry
// run with the fingerprint the model's input was made from; one undo puts all of it back.
func TestKBOrganizePlacesNewPointsInOneBatch(t *testing.T) {
	g := newOrganizeRig(t)
	shedOld := []kb.TopicPoint{pt("p1", "Hammers hang on the left wall", "Tools"), pt("p2", "Saws hang on the right", "Tools")}
	g.baseline(topicSpec{"beds", "Beds", bedsOld()}, topicSpec{"shed", "Shed", shedOld})
	g.points("beds", bedsNew()...)
	g.points("shed", pt("p1", "Hammers hang on the left wall", "Tools"), pt("p2", "Saws hang on the right", "Tools"), pt("p3", "The key is under the pot"))
	g.m.answer = answerPlace(map[string]map[string]int{"beds": {"p6": 2, "p7": 4}, "shed": {"p3": 0}})
	var fp = map[string]string{}
	for _, slug := range []string{"beds", "shed"} {
		d, err := g.e.Get(kb.KindTopic, slug, 0)
		if err != nil {
			t.Fatal(err)
		}
		fp[slug] = d.Fingerprint
	}
	if !g.lane() {
		t.Fatal("the lane did no work")
	}
	if g.m.calls() != 1 {
		t.Fatalf("%d model calls for two topics", g.m.calls())
	}
	if p := g.pathsOf("beds"); p["p6"] != "Soil/Drainage" || p["p7"] != "Watering" || p["p1"] != "Soil/Drainage" {
		t.Fatalf("beds after the tidy: %v", p)
	}
	if p := g.pathsOf("shed"); p["p3"] != "" { // the model left it at the root
		t.Fatalf("shed after the tidy: %v", p)
	}
	// Only beds was written: a dry run, then the call, with the fingerprint read; the shed's only point stays where it is.
	calls := g.organizeCalls()
	if len(calls) != 2 || calls[0].slug != "beds" || !calls[0].o.DryRun || calls[1].o.DryRun {
		t.Fatalf("organizing calls: %+v", calls)
	}
	for _, c := range calls {
		if c.o.ExpectedFingerprint != fp["beds"] || c.o.Why == "" {
			t.Errorf("a call without the fingerprint it was made from, or without a reason: %+v", c.o)
		}
		if c.o.Pending || c.o.ConfirmBatch != "" || c.o.RejectBatch != "" || c.o.UndoBatch != "" {
			t.Errorf("a call that is not an organizing edit: %+v", c.o)
		}
	}
	batches, err := g.e.AllTopicBatches()
	if err != nil || len(batches) != 1 || batches[0].By != kb.PipelineWriter || batches[0].State != "applied" {
		t.Fatalf("batches: %+v %v", batches, err)
	}
	if st := g.r.state; st.Today.Batch != string(batches[0].ID) || !st.Today.Done || st.Today.Tally.Placed != 2 || len(st.Runs) != 1 || st.Runs[0].Batch != st.Today.Batch {
		t.Fatalf("the day's record: %+v, runs %+v", st.Today, st.Runs)
	}
	// One undo puts the tidy back.
	if _, err := g.e.UndoTopicBatch("beds", batches[0].ID, kb.PipelineWriter, g.now); err != nil {
		t.Fatalf("undo: %v", err)
	}
	if p := g.pathsOf("beds"); p["p6"] != "" || p["p7"] != "" || p["p1"] != "Soil/Drainage" {
		t.Fatalf("beds after the undo: %v", p)
	}
}

// All of a day's writes to different topics go into one batch: the second topic's call joins the batch the first opened.
func TestKBOrganizeTwoTopicsOneBatch(t *testing.T) {
	g := newOrganizeRig(t)
	g.baseline(topicSpec{"beds", "Beds", bedsOld()}, topicSpec{"rows", "Rows", bedsOld()})
	g.points("beds", bedsNew()...)
	g.points("rows", bedsNew()...)
	g.m.answer = answerPlace(map[string]map[string]int{"beds": {"p6": 2, "p7": 4}, "rows": {"p6": 3, "p7": 1}})
	if !g.lane() {
		t.Fatal("the lane did no work")
	}
	var real []organizeSeen
	for _, c := range g.organizeCalls() {
		if !c.o.DryRun {
			real = append(real, c)
		}
	}
	if len(real) != 2 || real[0].o.Batch != "" || real[1].o.Batch == "" {
		t.Fatalf("the calls that wrote: %+v", real)
	}
	batches, _ := g.e.AllTopicBatches()
	if len(batches) != 1 || len(batches[0].Edits) != 2 || string(real[1].o.Batch) != string(batches[0].ID) {
		t.Fatalf("batches: %+v", batches)
	}
	if p := g.pathsOf("rows"); p["p6"] != "Soil/Mixing" || p["p7"] != "Soil" {
		t.Fatalf("rows after the tidy: %v", p)
	}
}

// What the model names that the topic does not have never reaches the interface: a subtopic number that was not listed,
// a point that was not listed as new, a rename onto a sibling's name or to a name too long; the interface would take
// a path that is new, so it is the lane that must stop it.
func TestKBOrganizeDropsWhatTheTopicDoesNotHave(t *testing.T) {
	g := newOrganizeRig(t)
	g.started("beds", "Beds", bedsOld(), bedsNew())
	g.m.answer = func(int, string, string) (string, error) {
		return `{"topics":[
			{"topic":"beds","place":[
				{"id":"p6","node":2},
				{"id":"p7","node":9},
				{"id":"p1","node":4},
				{"id":"p99","node":1},
				{"id":"p6","node":4}],
			 "rename":[
				{"node":2,"name":"Mixing"},
				{"node":3,"name":"` + strings.Repeat("Long", 12) + `"},
				{"node":8,"name":"Nowhere"},
				{"node":4,"name":"Irrigation"},
				{"node":1,"name":"Ground"}]},
			{"topic":"not-a-topic","place":[{"id":"p1","node":1}]}]}`, nil
	}
	if !g.lane() {
		t.Fatal("the lane did no work")
	}
	var real []organizeSeen
	for _, c := range g.organizeCalls() {
		if !c.o.DryRun {
			real = append(real, c)
		}
	}
	if len(real) != 1 {
		t.Fatalf("calls that wrote: %+v", real)
	}
	o := real[0].o
	if len(o.MovePoints) != 1 || o.MovePoints[0].To[0] != "Soil" || len(o.MovePoints[0].IDs) != 1 || o.MovePoints[0].IDs[0] != "p6" {
		t.Fatalf("moves sent: %+v", o.MovePoints)
	}
	if len(o.RenamePath) != organizeRenames || o.RenamePath[0].Name != "Irrigation" || o.RenamePath[1].Name != "Ground" {
		t.Fatalf("renames sent: %+v", o.RenamePath)
	}
	p := g.pathsOf("beds")
	if p["p6"] != "Ground/Drainage" || p["p7"] != "" || p["p1"] != "Ground/Drainage" {
		t.Fatalf("beds after the tidy: %v", p)
	}
	for id, path := range p {
		if path != "" && !strings.HasPrefix(path, "Ground") && !strings.HasPrefix(path, "Irrigation") {
			t.Errorf("point %s sits at %q, a subtopic nobody listed", id, path)
		}
	}
	if g.r.state.Today.Tally.Dropped != 7 {
		t.Errorf("dropped %d, want the seven it refused (an unlisted subtopic, an old point, a point twice, an unlisted point, a rename onto a sibling, a name too long, a rename of a subtopic that is not there)", g.r.state.Today.Tally.Dropped)
	}
}

// A topic that changes after the lane read it, while the model thinks, is given up for the day whole: the dry run is
// stale, nothing is sent, its mark stays; the other topics go on.
func TestKBOrganizeGivesUpAStaleTopic(t *testing.T) {
	g := newOrganizeRig(t)
	g.baseline(topicSpec{"beds", "Beds", bedsOld()}, topicSpec{"rows", "Rows", bedsOld()})
	g.points("beds", bedsNew()...)
	g.points("rows", bedsNew()...)
	g.m.answer = answerPlace(map[string]map[string]int{"beds": {"p6": 2, "p7": 4}, "rows": {"p6": 3, "p7": 1}})
	g.m.during = func(int) { // the topics lane files a point of its own into beds while the model answers
		pts := g.e.Store.TopicPoints("beds")
		g.points("beds", append(pts, pt("p8", "A point that came meanwhile"))...)
	}
	if !g.lane() {
		t.Fatal("the lane did no work")
	}
	if p := g.pathsOf("beds"); p["p6"] != "" || p["p7"] != "" {
		t.Fatalf("a stale topic was written: %v", p)
	}
	if p := g.pathsOf("rows"); p["p6"] != "Soil/Mixing" {
		t.Fatalf("the other topic was not tidied: %v", p)
	}
	for _, c := range g.organizeCalls() {
		if c.slug == "beds" && !c.o.DryRun {
			t.Fatalf("a call that writes went out for the stale topic: %+v", c.o)
		}
	}
	if st := g.r.state; st.Today.Tally.Stale != 1 || st.Topics["beds"].Max != 5 || st.Topics["rows"].Max != 7 {
		t.Fatalf("stale %d, marks %+v", st.Today.Tally.Stale, st.Topics)
	}
}

// At most the day's limits: topics and model calls; the topics with the most new points come first, and the rest wait.
func TestKBOrganizeLimits(t *testing.T) {
	g := newOrganizeRig(t)
	g.setLimits(2, 16)
	for i, slug := range []string{"a", "b", "c"} {
		g.topic(slug, strings.ToUpper(slug), bedsOld()...)
		_ = i
	}
	g.lane()
	g.points("a", append(bedsOld(), pt("p6", "one"))...)
	g.points("b", append(bedsOld(), pt("p6", "one"), pt("p7", "two"), pt("p8", "three"))...)
	g.points("c", append(bedsOld(), pt("p6", "one"), pt("p7", "two"))...)
	g.m.answer = func(int, string, string) (string, error) {
		return `{"topics":[{"topic":"a","place":[{"id":"p6","node":1}]},{"topic":"b","place":[{"id":"p6","node":1},{"id":"p7","node":1},{"id":"p8","node":1}]},{"topic":"c","place":[{"id":"p6","node":1},{"id":"p7","node":1}]}]}`, nil
	}
	if !g.lane() {
		t.Fatal("the lane did no work")
	}
	if g.pathsOf("b")["p6"] != "Soil" || g.pathsOf("c")["p6"] != "Soil" || g.pathsOf("a")["p6"] != "" {
		t.Fatalf("with room for two: a %v, b %v, c %v", g.pathsOf("a"), g.pathsOf("b"), g.pathsOf("c"))
	}
	asked := func(slug string) bool {
		return strings.Contains(g.m.asked[0][1], "# Topic "+slug+":") || strings.Contains(g.m.asked[0][1], "# 主题 "+slug+"：")
	}
	if g.m.calls() != 1 || !asked("b") || !asked("c") || asked("a") {
		t.Fatalf("%d call(s); b asked %v, c asked %v, a (the fewest new points, past the limit) asked %v:\n%s",
			g.m.calls(), asked("b"), asked("c"), asked("a"), g.m.asked[0][1])
	}
	if st := g.r.state; st.Topics["a"].Max != 5 || st.Today.Topics != 2 {
		t.Fatalf("marks %+v, topics today %d", st.Topics, st.Today.Topics)
	}
	// Tomorrow the one that waited has its turn.
	g.now = g.now.Add(24 * time.Hour)
	if !g.lane() || g.pathsOf("a")["p6"] != "Soil" {
		t.Fatalf("the next day: a %v", g.pathsOf("a"))
	}
}

func TestKBOrganizeCallLimit(t *testing.T) {
	g := newOrganizeRig(t)
	g.setLimits(20, 1)
	g.started("beds", "Beds", bedsOld(), bedsNew())
	g.topic("greenhouse", "Greenhouse", pt("p1", "Vents open at 25 degrees"))
	g.m.answer = func(n int, system, user string) (string, error) {
		if strings.Contains(system, `"parents"`) {
			return `{"parents":[{"topic":"greenhouse","parent":"beds"}]}`, nil
		}
		return `{"topics":[{"topic":"beds","place":[{"id":"p6","node":2},{"id":"p7","node":4}]}]}`, nil
	}
	if !g.lane() {
		t.Fatal("the lane did no work")
	}
	if g.m.calls() != 1 || g.r.state.Today.Calls != 1 {
		t.Fatalf("with one call a day, %d model call(s), %d counted", g.m.calls(), g.r.state.Today.Calls)
	}
	if g.pathsOf("beds")["p6"] != "Soil/Drainage" {
		t.Fatalf("the placement, first in line, did not happen: %v", g.pathsOf("beds"))
	}
	if tp, _ := g.e.Store.Topic("greenhouse"); tp.Parent != "" || g.r.state.Topics["greenhouse"].Asked {
		t.Fatalf("the parent question had no call left, yet greenhouse is %+v", tp)
	}
	// Tomorrow the question the limit left is asked, though nothing else about the topic changed.
	g.now = g.now.Add(24 * time.Hour)
	if !g.lane() || g.m.calls() != 2 {
		t.Fatalf("the next day: %d model call(s)", g.m.calls())
	}
	if tp, _ := g.e.Store.Topic("greenhouse"); tp.Parent != "beds" || !g.r.state.Topics["greenhouse"].Asked {
		t.Fatalf("greenhouse after the question: %+v, marks %+v", tp, g.r.state.Topics["greenhouse"])
	}
}

// Subtopics of fewer than 2 points are folded into the level above in a topic of 20 points or more, and only there.
func TestKBOrganizeFoldsSmallSubtopics(t *testing.T) {
	g := newOrganizeRig(t)
	var big []kb.TopicPoint
	for i := 1; i <= 18; i++ {
		big = append(big, pt(fmt.Sprintf("p%d", i), fmt.Sprintf("Point %d", i), "Beds", fmt.Sprintf("Row %d", (i-1)/6)))
	}
	big = append(big, pt("p19", "Lonely point", "Beds", "Corner"), pt("p20", "Deep lonely point", "Beds", "Corner", "Under"))
	small := append(slices.Clone(big[:8]), pt("p9", "Lonely in a small topic", "Odd"))
	g.baseline(topicSpec{"big", "Big", big}, topicSpec{"small", "Small", small})
	g.points("big", append(slices.Clone(big), pt("p21", "A new one", "Beds", "Row 0"))...)
	g.points("small", append(slices.Clone(small), pt("p10", "A new one", "Beds", "Row 0"))...)
	g.m.answer = answerPlace(nil)
	if !g.lane() {
		t.Fatal("the lane did no work")
	}
	p := g.pathsOf("big")
	if p["p20"] != "Beds/Corner" || p["p19"] != "Beds/Corner" {
		t.Fatalf("the one-point leaf was not folded one level, or the other was: %v", p)
	}
	if p["p1"] != "Beds/Row 0" {
		t.Fatalf("a subtopic of enough points moved: %v", p)
	}
	if q := g.pathsOf("small"); q["p9"] != "Odd" || q["p1"] != "Beds/Row 0" {
		t.Fatalf("a topic under 20 points was folded: %v", q)
	}
	if st := g.r.state; st.Today.Tally.Folded != 1 {
		t.Fatalf("folded %d subtopic(s), want the one", st.Today.Tally.Folded)
	}
	if g.m.calls() != 0 {
		t.Fatalf("folding needs no model, yet %d call(s)", g.m.calls())
	}
}

// A topic made since the first look is asked about once: its parent, among the topics that exist; a parent the model
// was not shown is dropped, and the user's hold on a parent stands.
func TestKBOrganizeFilesANewTopicUnderAParent(t *testing.T) {
	g := newOrganizeRig(t)
	g.topic("garden", "Garden", pt("p1", "Everything outdoors", "Plan"))
	g.topic("kitchen", "Kitchen", pt("p1", "Knives are sharp", "Tools"))
	g.lane() // the first look
	g.topic("greenhouse", "Greenhouse", pt("p1", "Vents open at 25 degrees"))
	g.topic("pantry", "Pantry", pt("p1", "Flour keeps for a year"))
	g.m.answer = func(int, string, string) (string, error) {
		return `{"parents":[{"topic":"greenhouse","parent":"garden"},{"topic":"pantry","parent":"nowhere"}]}`, nil
	}
	if !g.lane() {
		t.Fatal("the lane did no work")
	}
	if g.m.calls() != 1 || !strings.Contains(g.m.asked[0][1], "greenhouse") || !strings.Contains(g.m.asked[0][1], "garden") {
		t.Fatalf("model calls %d: %v", g.m.calls(), g.m.asked)
	}
	if tp, _ := g.e.Store.Topic("greenhouse"); tp.Parent != "garden" {
		t.Fatalf("greenhouse sits under %q", tp.Parent)
	}
	if tp, _ := g.e.Store.Topic("pantry"); tp.Parent != "" {
		t.Fatalf("pantry was filed under a topic the model was not shown: %q", tp.Parent)
	}
	// Asked once: the next day, with something else new, the question is not asked again.
	g.points("garden", pt("p1", "Everything outdoors", "Plan"), pt("p2", "A later point"))
	g.now = g.now.Add(24 * time.Hour)
	g.m.answer = func(_ int, system, _ string) (string, error) {
		if strings.Contains(system, `"parents"`) {
			t.Error("the parent question was asked again")
		}
		return `{"topics":[]}`, nil
	}
	g.lane()
}

// A parent the user holds is not changed, a top level they chose on purpose included: the interface drops the edit as
// held and the lane counts it.
func TestKBOrganizeLeavesAParentTheUserHolds(t *testing.T) {
	g := newOrganizeRig(t)
	g.topic("garden", "Garden", pt("p1", "Everything outdoors", "Plan"))
	g.topic("kitchen", "Kitchen", pt("p1", "Knives are sharp", "Tools"))
	g.lane()
	g.topic("greenhouse", "Greenhouse", pt("p1", "Vents open at 25 degrees"))
	if _, err := g.e.ApplyUser(kb.KindTopic, "greenhouse", kb.UserUpdate{Parent: strPtr("")}); err != nil { // top level, on purpose
		t.Fatal(err)
	}
	g.m.answer = func(int, string, string) (string, error) {
		return `{"parents":[{"topic":"greenhouse","parent":"garden"}]}`, nil
	}
	if !g.lane() {
		t.Fatal("the lane did no work")
	}
	if g.m.calls() != 1 {
		t.Fatalf("the parent question was not asked: %d call(s)", g.m.calls())
	}
	if tp, _ := g.e.Store.Topic("greenhouse"); tp.Parent != "" {
		t.Fatalf("the user's top level was changed to %q", tp.Parent)
	}
	if tally := g.r.state.Today.Tally; tally.Parented != 0 || tally.Dropped != 1 {
		t.Fatalf("tally %+v: the interface should have refused the one edit as held", tally)
	}
}

func strPtr(s string) *string { return &s }

// Turned off while it runs, the lane stops at once: no more model calls, nothing written, its marks where they were; it
// keeps what it knew, and goes on from there when it is turned on again.
func TestKBOrganizeStopsWhenSwitchedOff(t *testing.T) {
	g := newOrganizeRig(t)
	g.started("beds", "Beds", bedsOld(), bedsNew())
	g.m.answer = answerPlace(map[string]map[string]int{"beds": {"p6": 2, "p7": 4}})
	g.m.during = func(int) { g.switchOn(false) }
	g.lane()
	if len(g.organizeCalls()) != 0 || g.pathsOf("beds")["p6"] != "" {
		t.Fatalf("it wrote after it was switched off: %+v", g.organizeCalls())
	}
	if st := g.r.state; st.Today.Done || st.Topics["beds"].Max != 5 {
		t.Fatalf("state after the stop: %+v", st.Today)
	}
	g.m.during = nil
	g.switchOn(true)
	if !g.lane() || g.pathsOf("beds")["p6"] != "Soil/Drainage" {
		t.Fatalf("switched on again, it did not go on: %v", g.pathsOf("beds"))
	}
	if !g.r.state.Today.Done || g.r.state.Today.Calls != 2 {
		t.Fatalf("the day: %+v", g.r.state.Today)
	}
}

// With no model set up, or the connection paused, the lane stops without using up the day or a call; it goes on once a
// model answers.
func TestKBOrganizeWithoutAModel(t *testing.T) {
	g := newOrganizeRig(t)
	g.started("beds", "Beds", bedsOld(), bedsNew())
	unset := ai.New(ai.Config{}).JSONMax(context.Background(), "", "", 1, &struct{}{})
	if !ai.IsNotConfigured(unset) {
		t.Fatalf("no model set up is %v", unset)
	}
	g.m.answer = func(int, string, string) (string, error) { return "", unset }
	g.lane()
	if st := g.r.state; st.Today.Done || st.Today.Calls != 0 || st.Wait != organizeWaitModel {
		t.Fatalf("with no model: %+v, waiting for %q", st.Today, st.Wait)
	}
	paused := &ai.PausedError{Pause: ai.Pause{Reason: ai.ReasonBusy, Until: g.now}}
	g.m.answer = func(int, string, string) (string, error) { return "", paused }
	g.lane()
	if st := g.r.state; st.Today.Done || st.Today.Calls != 0 {
		t.Fatalf("with the connection paused: %+v", st.Today)
	}
	g.m.answer = answerPlace(map[string]map[string]int{"beds": {"p6": 2, "p7": 4}})
	if !g.lane() || g.pathsOf("beds")["p6"] != "Soil/Drainage" || g.r.state.Today.Calls != 1 {
		t.Fatalf("with a model: %v, calls %d", g.pathsOf("beds"), g.r.state.Today.Calls)
	}
}

// An answer that runs out of room is asked again once, in halves: two topics go one each.
func TestKBOrganizeTruncatedAnswerIsAskedAgainInHalves(t *testing.T) {
	g := newOrganizeRig(t)
	g.baseline(topicSpec{"beds", "Beds", bedsOld()}, topicSpec{"rows", "Rows", bedsOld()})
	g.points("beds", bedsNew()...)
	g.points("rows", bedsNew()...)
	g.m.answer = func(n int, _, user string) (string, error) {
		if n == 1 {
			return "", fmt.Errorf("answer cut: %w", ai.ErrTruncated)
		}
		slug := "beds"
		if strings.Contains(user, "rows") {
			slug = "rows"
		}
		return `{"topics":[{"topic":"` + slug + `","place":[{"id":"p6","node":2},{"id":"p7","node":4}]}]}`, nil
	}
	if !g.lane() || g.m.calls() != 3 {
		t.Fatalf("model calls: %d", g.m.calls())
	}
	if g.pathsOf("beds")["p6"] != "Soil/Drainage" || g.pathsOf("rows")["p6"] != "Soil/Drainage" {
		t.Fatalf("beds %v, rows %v", g.pathsOf("beds"), g.pathsOf("rows"))
	}
	if g.r.state.Today.Tally.Failed != 0 {
		t.Fatalf("a call that was asked again counted as failed: %+v", g.r.state.Today.Tally)
	}
}

// What a call is sent stays within the input limit, however big the topic, and the numbers the answer is checked against
// are the ones listed.
func TestKBOrganizeInputFitsTheLimit(t *testing.T) {
	var pts []kb.TopicPoint
	for i := 1; i <= 300; i++ {
		pts = append(pts, pt(fmt.Sprintf("p%d", i), strings.Repeat("A long line of text for a point. ", 4),
			fmt.Sprintf("Area %d", i%15), fmt.Sprintf("Section %d", i%40), fmt.Sprintf("Part %d", i%90)))
	}
	var fresh []kb.TopicPoint
	for i := 301; i <= 340; i++ {
		fresh = append(fresh, pt(fmt.Sprintf("p%d", i), strings.Repeat("A new point. ", 5)))
	}
	topic := &kb.Topic{Slug: "huge", Name: "Huge"}
	blk, paths, shown, fits := organizeFit("", topic, organizeNodes(pts), fresh, organizeInputMax)
	if !fits {
		t.Fatal("a topic of 90 parts under 40 sections under 15 areas did not fit")
	}
	in := prompts.RenderKBOrganizePlaceInput(prompts.KBOrganizePlaceInput{Topics: []prompts.KBOrganizeTopic{blk}})
	if len(in) > organizeInputMax {
		t.Fatalf("the input is %d bytes, over %d", len(in), organizeInputMax)
	}
	if len(shown) == 0 || len(blk.New) != len(shown) || len(blk.Nodes) == 0 || len(paths) != len(blk.Nodes) {
		t.Fatalf("shown %d new points, %d nodes, %d paths", len(shown), len(blk.Nodes), len(paths))
	}
	for _, nd := range blk.Nodes {
		if strings.Join(paths[nd.N], " › ") != nd.Path {
			t.Fatalf("node %d is %q, its path is %v", nd.N, nd.Path, paths[nd.N])
		}
	}
	// A topic that fits keeps its samples.
	small, _, _, _ := organizeFit("", topic, organizeNodes(bedsOld()), []kb.TopicPoint{pt("p6", "New")}, organizeInputMax)
	if len(small.Nodes) != 4 || len(small.Nodes[1].Samples) == 0 {
		t.Fatalf("a small topic was cut down: %+v", small.Nodes)
	}
}

// A topic whose subtopics, even the top level alone, do not fit one call is left as it is, whole: no call, no write; its
// new points are seen, so it takes no room tomorrow either; the others go on.
func TestKBOrganizeTopicTooBigForACallIsLeftAlone(t *testing.T) {
	g := newOrganizeRig(t)
	var huge []kb.TopicPoint
	for i := 1; i <= 400; i++ {
		huge = append(huge, pt(fmt.Sprintf("p%d", i), "A point", fmt.Sprintf("A top level subtopic with a rather long name, number %03d", i)))
	}
	g.baseline(topicSpec{"huge", "Huge", huge}, topicSpec{"beds", "Beds", bedsOld()})
	g.points("huge", append(slices.Clone(huge), pt("p401", "A new one"))...)
	g.points("beds", bedsNew()...)
	g.m.answer = answerPlace(map[string]map[string]int{"beds": {"p6": 2, "p7": 4}, "huge": {"p401": 1}})
	if !g.lane() {
		t.Fatal("the lane did no work")
	}
	if g.pathsOf("huge")["p401"] != "" || g.r.state.Topics["huge"].Max != 401 {
		t.Fatalf("the topic that did not fit was touched: %q, mark %+v", g.pathsOf("huge")["p401"], g.r.state.Topics["huge"])
	}
	if g.pathsOf("beds")["p6"] != "Soil/Drainage" || g.m.calls() != 1 {
		t.Fatalf("the other topic: %v, %d call(s)", g.pathsOf("beds"), g.m.calls())
	}
	for _, q := range g.m.asked {
		if strings.Contains(q[1], "huge") {
			t.Fatal("the topic that did not fit was in a call")
		}
	}
}

// A topic whose new points would go to more subtopics than one call takes edits for has the first fifty of them
// moved; the rest stay where they are, and nothing fails.
func TestKBOrganizeMoreMovesThanACallTakes(t *testing.T) {
	g := newOrganizeRig(t)
	var old, fresh []kb.TopicPoint
	for i := 1; i <= 70; i++ {
		old = append(old, pt(fmt.Sprintf("p%d", i), "Old", fmt.Sprintf("S%02d", i)))
	}
	fresh = slices.Clone(old)
	places := map[string]int{}
	for i := 1; i <= 70; i++ {
		id := fmt.Sprintf("p%d", 100+i)
		fresh = append(fresh, pt(id, "New"))
		places[id] = i
	}
	g.baseline(topicSpec{"wide", "Wide", old})
	g.points("wide", fresh...)
	g.m.answer = answerPlace(map[string]map[string]int{"wide": places})
	if !g.lane() {
		t.Fatal("the lane did no work")
	}
	moved := 0
	for id, path := range g.pathsOf("wide") {
		if organizeNumber(id) > 100 && path != "" {
			moved++
		}
	}
	if moved != organizeMoves || g.r.state.Today.Tally.Failed != 0 {
		t.Fatalf("%d points moved (want %d), %+v", moved, organizeMoves, g.r.state.Today.Tally)
	}
}

// Many topics are sent in as many calls as the limit asks, each within it.
func TestKBOrganizeSplitsTopicsIntoCalls(t *testing.T) {
	g := newOrganizeRig(t)
	slugs := []string{"t01", "t02", "t03", "t04", "t05", "t06", "t07", "t08", "t09", "t10", "t11", "t12"}
	var old, now []kb.TopicPoint
	for i := 1; i <= 30; i++ {
		old = append(old, pt(fmt.Sprintf("p%d", i), strings.Repeat("Some text about the soil. ", 3), fmt.Sprintf("Section number %d", i%10)))
	}
	now = append(slices.Clone(old), pt("p31", "A new point"))
	for _, s := range slugs {
		g.topic(s, strings.ToUpper(s), old...)
	}
	g.lane()
	for _, s := range slugs {
		g.points(s, now...)
	}
	g.m.answer = func(int, string, string) (string, error) { return `{"topics":[]}`, nil }
	g.lane()
	if g.m.calls() < 2 {
		t.Fatalf("%d model call(s) for twelve topics of this size", g.m.calls())
	}
	for _, q := range g.m.asked {
		if len(q[1]) > organizeInputMax {
			t.Fatalf("a call carried %d bytes", len(q[1]))
		}
	}
}

// The history keeps the last thirty days' summaries.
func TestKBOrganizeKeepsThirtyRuns(t *testing.T) {
	g := newOrganizeRig(t)
	g.started("beds", "Beds", bedsOld(), bedsNew())
	g.m.answer = func(int, string, string) (string, error) { return `{"topics":[]}`, nil }
	for day := range 33 {
		pts := g.e.Store.TopicPoints("beds")
		g.points("beds", append(pts, pt(fmt.Sprintf("p%d", 100+day), "Another point"))...)
		g.lane()
		g.now = g.now.Add(24 * time.Hour)
	}
	runs := g.r.state.Runs
	if len(runs) != organizeRunsKept || runs[0].Day <= runs[len(runs)-1].Day {
		t.Fatalf("%d runs kept, newest first? %v", len(runs), runs[0].Day > runs[len(runs)-1].Day)
	}
}

// The state is the lane's own settings key, and a lane that starts again reads it: a day done stays done.
func TestKBOrganizeStateSurvivesARestart(t *testing.T) {
	g := newOrganizeRig(t)
	g.started("beds", "Beds", bedsOld(), bedsNew())
	g.m.answer = answerPlace(map[string]map[string]int{"beds": {"p6": 2, "p7": 4}})
	if !g.lane() {
		t.Fatal("the lane did no work")
	}
	var raw json.RawMessage
	if ok, err := g.f.Store().Setting(context.Background(), organizeDailyKey, &raw); !ok || err != nil || !strings.Contains(string(raw), `"done":true`) {
		t.Fatalf("stored %s %v %v", raw, ok, err)
	}
	g.r.state = nil // a new process
	g.points("beds", append(g.e.Store.TopicPoints("beds"), pt("p8", "Another"))...)
	g.now = g.now.Add(time.Hour)
	calls := g.m.calls()
	if g.lane() || g.m.calls() != calls {
		t.Fatal("a day done was done again after a restart")
	}
}

// The tidy reads topics through the store's readers and writes through the topic organizing interface alone: of the
// store it calls only readers, of the engine only Get, OrganizeTopic, the user's last edit and the model; nothing
// that applies, puts, forgets, confirms, rejects, undoes or proposes a merge.
func TestKBOrganizeWritesOnlyThroughTheInterface(t *testing.T) {
	fset := token.NewFileSet()
	f, err := parser.ParseFile(fset, "kb_organize.go", nil, 0)
	if err != nil {
		t.Fatal(err)
	}
	storeReaders := map[string]bool{"Topics": true, "TopicPoints": true, "Topic": true}
	engineMethods := map[string]bool{"Get": true, "OrganizeTopic": true, "TopicEditedByUserAt": true, "ModelFor": true}
	var storeCalls, engineCalls int
	ast.Inspect(f, func(n ast.Node) bool {
		call, ok := n.(*ast.CallExpr)
		if !ok {
			return true
		}
		sel, ok := call.Fun.(*ast.SelectorExpr)
		if !ok {
			return true
		}
		switch x := sel.X.(type) {
		case *ast.SelectorExpr:
			switch x.Sel.Name {
			case "Store": // e.Store.X, j.e.Store.X
				storeCalls++
				if !storeReaders[sel.Sel.Name] {
					t.Errorf("%s: the tidy calls Store.%s", fset.Position(call.Pos()), sel.Sel.Name)
				}
			case "e": // j.e.X
				engineCalls++
				if !engineMethods[sel.Sel.Name] {
					t.Errorf("%s: the tidy calls the engine's %s", fset.Position(call.Pos()), sel.Sel.Name)
				}
			}
		case *ast.Ident:
			if x.Name == "e" { // e.X
				engineCalls++
				if !engineMethods[sel.Sel.Name] {
					t.Errorf("%s: the tidy calls the engine's %s", fset.Position(call.Pos()), sel.Sel.Name)
				}
			}
		}
		return true
	})
	if storeCalls == 0 || engineCalls == 0 {
		t.Fatalf("the check saw %d store call(s) and %d engine call(s): it is not looking at the lane", storeCalls, engineCalls)
	}
	src, _ := os.ReadFile("kb_organize.go")
	if n := strings.Count(string(src), ".OrganizeTopic("); n != 1 {
		t.Fatalf("OrganizeTopic is called in %d place(s), want the one in send", n)
	}
	if !strings.Contains(string(src), "kb.PipelineWriter") {
		t.Fatal("the tidy does not write as the pipeline")
	}
}
