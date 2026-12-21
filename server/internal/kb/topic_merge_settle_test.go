package kb

import (
	"context"
	"encoding/json"
	"fmt"
	"sync"
	"testing"

	"github.com/nwverse/persona/server/internal/kbwire"
)

// Two lanes of the knowledge base write topics/: the topics lane (distill, merge, forgetting a source) and the organize
// lane (assistant/knowledge, through OrganizeTopic), both under topicMu, the organizing one under applyMu before it.
// The merge step's repair of a dirty topic writes points.json too, so it must read the points under that lock.

// settleFixture is a topic of three points whose meta.json still says it has candidates (dirty) though points.json
// holds none: a stop between the two writes left it so.
func settleFixture(t *testing.T) *Engine {
	t.Helper()
	e := testEngine(t, nil)
	putTopic(t, e, &Topic{Slug: "beds", Name: "Beds"}, topicFile{Next: 4, Points: []TopicPoint{
		{ID: "p1", Path: []string{"Soil"}, Kind: "fact", Text: "Raised beds drain well"},
		{ID: "p2", Path: []string{"Soil"}, Kind: "fact", Text: "Clay holds water"},
		{ID: "p3", Kind: "practice", Text: "Water deeply, not often"},
	}, Pending: []TopicPoint{{Kind: "fact", Text: "A candidate that went"}}})
	dropPending(t, e, "beds")
	if tp, ok := e.Store.Topic("beds"); !ok || !tp.Dirty {
		t.Fatalf("the fixture is not dirty: %+v", tp)
	}
	return e
}

// dropPending takes the candidates out of points.json and leaves meta.json as it is.
func dropPending(t *testing.T, e *Engine, slug string) {
	t.Helper()
	e.Store.topicMu.Lock()
	defer e.Store.topicMu.Unlock()
	f, err := e.Store.topicFile(slug)
	if err != nil {
		t.Fatal(err)
	}
	f.Pending = nil
	raw, err := json.MarshalIndent(f, "", " ")
	if err != nil {
		t.Fatal(err)
	}
	if err := writeFile(e.Store.path(KindTopic, slug, topicPointsFile), append(raw, '\n')); err != nil {
		t.Fatal(err)
	}
}

// A dirty topic with no candidates is written again from the points as they are, and only its dirty mark changes:
// the merge step reaches it through mergeTopic.
func TestSettleDirtyTopicClearsTheMark(t *testing.T) {
	e := settleFixture(t)
	before := pointPaths(t, e, "beds")
	if err := e.mergeTopic(context.Background(), "beds"); err != nil {
		t.Fatal(err)
	}
	tp, _ := e.Store.Topic("beds")
	if tp.Dirty || tp.Points != 3 {
		t.Fatalf("topic after the repair: dirty %v, points %d", tp.Dirty, tp.Points)
	}
	if got := pointPaths(t, e, "beds"); fmt.Sprint(got) != fmt.Sprint(before) {
		t.Fatalf("the repair changed the points: %v, was %v", got, before)
	}
	// Nothing to settle: no write (the topic's Updated stays).
	updated := tp.Updated
	if err := e.settleDirtyTopic("beds"); err != nil {
		t.Fatal(err)
	}
	if tp, _ = e.Store.Topic("beds"); !tp.Updated.Equal(updated) {
		t.Fatalf("a clean topic was written again")
	}
	if err := e.settleDirtyTopic("gone"); err != nil {
		t.Fatalf("a topic that is not there: %v", err)
	}
}

// What an organizing pass wrote before the repair stays: the repair reads the points under the lock it writes under.
func TestSettleDirtyTopicKeepsWhatAPassWrote(t *testing.T) {
	e := settleFixture(t)
	res, err := e.OrganizeTopic("beds", TopicOrganize{
		ExpectedFingerprint: fingerprintNow(t, e, "beds"),
		TopicEdits:          TopicEdits{MovePoints: []TopicMove{{IDs: []TopicPointID{"p3"}, To: []string{"Soil"}}}},
	}, PipelineWriter, true, organizeNow)
	if err != nil || res.Ops[0].Outcome != kbwire.TopicOpApplied {
		t.Fatalf("organize: %v %+v", err, res.Ops)
	}
	if err := e.settleDirtyTopic("beds"); err != nil {
		t.Fatal(err)
	}
	if got := pointPaths(t, e, "beds")["p3"]; got != "Soil" {
		t.Fatalf("p3 is at %q after the repair, want Soil", got)
	}
	if tp, _ := e.Store.Topic("beds"); tp.Dirty {
		t.Fatal("still dirty")
	}
}

// The repair and an organizing pass run at once, as the two lanes do: whatever the order, the paths the pass reported
// as written are the ones on disk afterwards, and no point is lost. A guard for the lock, not a reproduction: the
// window the repair used to leave between reading and writing is a few instructions wide.
func TestSettleDirtyTopicAgainstAPassConcurrently(t *testing.T) {
	e := settleFixture(t)
	const rounds = 60
	for i := range rounds {
		to := fmt.Sprintf("Soil %d", i)
		e.Store.topicMu.Lock() // the dirty state again, as a stop leaves it
		f, err := e.Store.topicFile("beds")
		if err != nil {
			e.Store.topicMu.Unlock()
			t.Fatal(err)
		}
		f.Pending = []TopicPoint{{Kind: "fact", Text: "candidate"}}
		tp, _ := e.Store.Topic("beds")
		if err := e.Store.writeTopic(tp, f, organizeNow); err != nil {
			e.Store.topicMu.Unlock()
			t.Fatal(err)
		}
		e.Store.topicMu.Unlock()
		dropPending(t, e, "beds")
		fp := fingerprintNow(t, e, "beds")

		var wg sync.WaitGroup
		var res TopicOrganizeResult
		var oerr, serr error
		start := make(chan struct{})
		wg.Add(2)
		go func() {
			defer wg.Done()
			<-start
			res, oerr = e.OrganizeTopic("beds", TopicOrganize{ExpectedFingerprint: fp,
				TopicEdits: TopicEdits{MovePoints: []TopicMove{{IDs: []TopicPointID{"p3"}, To: []string{to}}}}}, PipelineWriter, true, organizeNow)
		}()
		go func() {
			defer wg.Done()
			<-start
			serr = e.settleDirtyTopic("beds")
		}()
		close(start)
		wg.Wait()
		if oerr != nil || serr != nil {
			t.Fatalf("round %d: organize %v, settle %v", i, oerr, serr)
		}
		want := "" // p3 starts each round where the last one left it; a stale call moves nothing
		if !res.Stale && len(res.Ops) == 1 && res.Ops[0].Outcome == kbwire.TopicOpApplied {
			want = to
		}
		got := pointPaths(t, e, "beds")
		if len(got) != 3 || (want != "" && got["p3"] != want) {
			t.Fatalf("round %d: the pass wrote %q, the file has %v", i, want, got)
		}
	}
}
