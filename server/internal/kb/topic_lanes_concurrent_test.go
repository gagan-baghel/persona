package kb

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/kbwire"
)

// The topics lane and the organize lane write the same topic at once (docs/assistant/knowledge.md "Daily tidying of
// topics (Labs)"): the topics lane files candidates (the distill step) and folds them into points (the merge step), the
// organize lane moves the points that sit at the root under a subtopic through OrganizeTopic, and the user edits the
// topic's one line meanwhile. Every write takes topicMu, an organizing call applyMu before it, so whatever the order,
// no candidate is lost, no point is written twice, and the three files of the topic still agree.

// everyCandidate answers a merge call by adding all the candidates it was given, as new points.
type everyCandidate struct{ ops string }

func newEveryCandidate() *everyCandidate {
	var b strings.Builder
	b.WriteString(`{"note":"","ops":[`)
	for i := 1; i <= mergeBatch; i++ {
		if i > 1 {
			b.WriteString(",")
		}
		fmt.Fprintf(&b, `{"op":"add","from":["c%d"]}`, i)
	}
	b.WriteString("]}")
	return &everyCandidate{b.String()}
}

func (m *everyCandidate) JSONMax(_ context.Context, _, _ string, _ int, out any) error {
	return json.Unmarshal([]byte(m.ops), out)
}

func TestTopicsLaneAndOrganizeLaneOnOneTopic(t *testing.T) {
	const filed = 45
	m := newEveryCandidate()
	e := testEngine(t, m)
	putTopic(t, e, &Topic{Slug: "beds", Name: "Beds"}, topicFile{Next: 3, Points: []TopicPoint{
		{ID: "p1", Path: []string{"Soil"}, Kind: "fact", Text: "Raised beds drain well"},
		{ID: "p2", Path: []string{"Soil"}, Kind: "fact", Text: "Clay holds water"},
	}})
	quietProject(t, e, "p", "a line")
	src := distillSource{kind: KindProject, id: "p"}

	var wg sync.WaitGroup
	done := make(chan struct{})
	errs := make(chan error, 64)
	report := func(err error) {
		if err != nil {
			select {
			case errs <- err:
			default:
			}
		}
	}
	wg.Add(1)
	go func() { // the distill step: one candidate at a time, as a source's call files them
		defer wg.Done()
		defer close(done)
		for i := range filed {
			report(e.fileCandidates(src, []distillPoint{{Topic: "Beds", Kind: "fact", Text: fmt.Sprintf("Candidate %02d", i)}},
				topicMark{Lines: i + 1}, time.Now(), distillBounds{}))
		}
	}()
	wg.Add(1)
	go func() { // the merge step, until the filing is over
		defer wg.Done()
		for {
			select {
			case <-done:
				return
			default:
				report(e.mergeTopic(context.Background(), "beds"))
			}
		}
	}()
	// The user's edits are handed over between the organize lane's read and its write, on every other call: the lane
	// asks for one on edit once it has read the topic, and writes only after edited says it is done. A hand edit changes
	// the fingerprint, so that call must be refused as stale; the calls in between race only the distill and merge steps.
	edit, edited := make(chan struct{}), make(chan struct{})
	var moved int
	wg.Add(1)
	go func() { // the organize lane: whatever is at the root goes under Soil, with the fingerprint it read
		defer wg.Done()
		for calls := 0; ; {
			select {
			case <-done:
				return
			default:
			}
			d, err := e.Get(KindTopic, "beds", 0)
			if err != nil {
				report(err)
				return
			}
			var ids []TopicPointID
			for _, p := range d.Points {
				if len(p.Path) == 0 {
					ids = append(ids, TopicPointID(p.ID))
				}
			}
			if len(ids) == 0 {
				continue
			}
			handEdit := calls%2 == 1
			calls++
			if handEdit {
				select {
				case edit <- struct{}{}:
					<-edited
				case <-done:
					return
				}
			}
			res, err := e.OrganizeTopic("beds", TopicOrganize{ExpectedFingerprint: d.Fingerprint, Why: "daily tidy",
				TopicEdits: TopicEdits{MovePoints: []TopicMove{{IDs: ids, To: []string{"Soil"}}}}}, PipelineWriter, true, time.Now().UTC())
			report(err)
			switch {
			case err != nil:
			case handEdit && !res.Stale:
				report(fmt.Errorf("a call that read the topic before the user's edit was not refused as stale: %+v", res))
			case !res.Stale && len(res.Ops) == 1 && res.Ops[0].Outcome == kbwire.TopicOpApplied:
				moved += len(ids)
			}
		}
	}()
	wg.Add(1)
	go func() { // the user changes the topic's one line, each time the organize lane hands over
		defer wg.Done()
		for i := 0; ; i++ {
			select {
			case <-done:
				return
			case <-edit:
			}
			_, err := e.Apply(KindTopic, "beds", Update{Note: fmt.Sprintf("Note %d", i)})
			report(err)
			edited <- struct{}{}
		}
	}()
	wg.Wait()
	close(errs)
	for err := range errs {
		t.Errorf("a writer failed: %v", err)
	}
	for range 10 { // what the merge step had not reached
		if err := e.mergeTopic(context.Background(), "beds"); err != nil {
			t.Fatal(err)
		}
	}

	f := topicFileOf(t, e, "beds")
	if len(f.Pending) != 0 {
		t.Fatalf("%d candidates were left waiting", len(f.Pending))
	}
	seen := map[string]bool{}
	texts := map[string]bool{}
	for _, p := range f.Points {
		if seen[p.ID] {
			t.Errorf("point %s is there twice", p.ID)
		}
		seen[p.ID] = true
		texts[p.Text] = true
	}
	for i := range filed {
		if !texts[fmt.Sprintf("Candidate %02d", i)] {
			t.Errorf("candidate %02d was lost", i)
		}
	}
	if len(f.Points) != 2+filed {
		t.Errorf("%d points, want %d", len(f.Points), 2+filed)
	}
	tp, ok := e.Store.Topic("beds")
	if !ok || tp.Points != len(f.Points) || tp.Dirty {
		t.Errorf("meta.json says %d points, dirty %v; points.json holds %d", tp.Points, tp.Dirty, len(f.Points))
	}
	if sum, _ := os.ReadFile(e.Store.path(KindTopic, "beds", "summary.md")); string(sum) != topicSummary(tp, f.Points) {
		t.Error("summary.md does not follow points.json")
	}
	batches, err := e.AllTopicBatches()
	if err != nil {
		t.Fatal(err)
	}
	for _, b := range batches {
		if b.State == kbwire.TopicBatchApplying {
			t.Errorf("batch %s was left applying", b.ID)
		}
	}
	// What the organize lane's calls did while the others wrote is whatever the order was: a call that read before a
	// write of another is refused as stale, and how often is up to the machine. What must hold is that it can do its
	// work on what the others left: one more pass, alone, moves what is at the root, and it applies.
	d, err := e.Get(KindTopic, "beds", 0)
	if err != nil {
		t.Fatal(err)
	}
	var root []TopicPointID
	for _, p := range d.Points {
		if len(p.Path) == 0 {
			root = append(root, TopicPointID(p.ID))
		}
	}
	if len(root) == 0 && moved == 0 {
		t.Fatal("no candidate was left at the root, and the lane moved none: the test did not exercise the organizing")
	}
	if len(root) > 0 {
		res, err := e.OrganizeTopic("beds", TopicOrganize{ExpectedFingerprint: d.Fingerprint, Why: "daily tidy",
			TopicEdits: TopicEdits{MovePoints: []TopicMove{{IDs: root, To: []string{"Soil"}}}}}, PipelineWriter, true, time.Now().UTC())
		if err != nil || res.Stale || len(res.Ops) != 1 || res.Ops[0].Outcome != kbwire.TopicOpApplied {
			t.Fatalf("a pass on what the others left: %v %+v", err, res)
		}
		for _, p := range e.Store.TopicPoints("beds") {
			if slices.Contains(root, TopicPointID(p.ID)) && !slices.Equal(p.Path, []string{"Soil"}) {
				t.Errorf("point %s is at %v after the pass", p.ID, p.Path)
			}
		}
	}
}
