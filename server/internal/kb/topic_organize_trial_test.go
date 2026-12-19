package kb

import (
	"encoding/json"
	"fmt"
	"os"
	"slices"
	"strings"
	"testing"

	"github.com/nwverse/persona/server/internal/kbwire"
)

// The two cases a trial organizing run met (docs/assistant/knowledge.md "Organizing topics"), as tests.

// greenhouseFixture: a topic of twelve points, in "Seed intake" (four), "Watering" (four) and "Pests" (four).
func greenhouseFixture(t *testing.T) *Engine {
	t.Helper()
	e := testEngine(t, nil)
	f := topicFile{Next: 13}
	for i, sub := range []string{"Seed intake", "Seed intake", "Seed intake", "Seed intake", "Watering", "Watering",
		"Watering", "Watering", "Pests", "Pests", "Pests", "Pests"} {
		f.Points = append(f.Points, TopicPoint{ID: fmt.Sprintf("p%d", i+1), Path: []string{sub}, Kind: "fact",
			Text: fmt.Sprintf("%s note %d", sub, i+1), Sources: []TopicSource{{Kind: KindProject, ID: "greenhouse-build", Day: "2026-02-01"}}})
	}
	putTopic(t, e, &Topic{Slug: "greenhouse", Name: "Greenhouse", Note: "what we grow under glass"}, f)
	return e
}

// readBack is the topic's points as on disk, and it fails the test when points.json or meta.json does not decode.
func readBack(t *testing.T, e *Engine, slug string) []TopicPoint {
	t.Helper()
	for _, name := range []string{"points.json", "meta.json"} {
		raw, err := os.ReadFile(e.Store.path(KindTopic, slug, name))
		if err != nil {
			t.Fatal(err)
		}
		var v map[string]any
		if err := json.Unmarshal(raw, &v); err != nil {
			t.Fatalf("%s/%s does not decode: %v", slug, name, err)
		}
	}
	return topicFileOf(t, e, slug).Points
}

// A child agent once abbreviated part of its answer, writing placeholders such as "(release notes, 22 points)" where
// the ids go. The batch it belongs to carries good edits too. Only the edits with a placeholder are dropped, each
// naming what it did not find; the good ones apply; no point is lost or changed, and the files stay whole.
func TestTopicOrganizeTrialPlaceholdersDropOnlyThoseEdits(t *testing.T) {
	e := greenhouseFixture(t)
	before := readBack(t, e, "greenhouse")
	res := organize(t, e, "greenhouse", TopicOrganize{TopicEdits: TopicEdits{MovePoints: []TopicMove{
		{IDs: []TopicPointID{"p1", "p2"}, To: []string{"Seed intake", "Labels"}},                      // good
		{IDs: []TopicPointID{"(release notes, 22 points)"}, To: []string{"Seed intake", "Storage"}},   // a placeholder
		{IDs: []TopicPointID{"p5", "p6"}, To: []string{"Watering", "Drip lines"}},                     // good
		{IDs: []TopicPointID{"p9", "(the other pest notes)", "..."}, To: []string{"Pests", "Aphids"}}, // a placeholder among real ids
	}}, Why: "split the large subtopics"}, ExtensionWriter("curator"), true)
	got := map[int]TopicOpOutcome{}
	for _, r := range res.Ops {
		got[r.Index] = r.Outcome
	}
	want := map[int]TopicOpOutcome{0: TopicOpApplied, 1: TopicOpDropped, 2: TopicOpApplied, 3: TopicOpDropped}
	for i, w := range want {
		if got[i] != w {
			t.Errorf("edit %d: %s, want %s (%v)", i, got[i], w, outcomes(res))
		}
	}
	for _, i := range []int{1, 3} {
		if r := outcomeOf(t, res, kbwire.TopicOpMovePoints, i); r.Reason != TopicOpPointNotFound || !strings.Contains(r.Detail, "(") {
			t.Errorf("edit %d: %q %q", i, r.Reason, r.Detail)
		}
	}
	// p9 was named next to a placeholder: the edit is refused whole, so p9 stays where it was.
	paths := pointPaths(t, e, "greenhouse")
	for id, path := range map[string]string{"p1": "Seed intake/Labels", "p2": "Seed intake/Labels", "p3": "Seed intake",
		"p5": "Watering/Drip lines", "p9": "Pests", "p10": "Pests"} {
		if paths[id] != path {
			t.Errorf("%s at %q, want %q", id, paths[id], path)
		}
	}
	after := readBack(t, e, "greenhouse")
	if len(after) != len(before) {
		t.Fatalf("%d points after, %d before", len(after), len(before))
	}
	for i := range before {
		a, b := before[i], after[i]
		if a.ID != b.ID || a.Kind != b.Kind || a.Text != b.Text || !slices.Equal(a.Sources, b.Sources) {
			t.Errorf("point %s changed beyond its path: %+v -> %+v", a.ID, a, b)
		}
	}
	tp, _ := e.Store.Topic("greenhouse")
	if tp.Points != len(before) || tp.Name != "Greenhouse" || tp.Note != "what we grow under glass" {
		t.Errorf("meta after the batch: %+v", tp)
	}
	summary := e.Store.Summary(KindTopic, "greenhouse")
	if !strings.Contains(summary, "### Seed intake / Labels") || strings.Contains(summary, "Storage") || strings.Contains(summary, "Aphids") {
		t.Errorf("summary.md does not follow the applied edits only:\n%s", summary)
	}
}

// Edits worked out against an older tree, put on a tree that changed since. In the trial a daily pass's edits, made
// before the weekly pass, would have filed two new points under "Seed intake" at the top again after the weekly pass
// had moved that subtopic under "Supplies": every other check passes (the points and the path exist, nothing is lost),
// so only the fingerprint the daily pass read stops them.
func TestTopicOrganizeTrialEditsOnAnOlderTreeAreStale(t *testing.T) {
	e := greenhouseFixture(t)
	// The daily pass reads the topic.
	daily, err := e.Get(KindTopic, "greenhouse", 0)
	if err != nil {
		t.Fatal(err)
	}
	// The weekly pass, from its own read, moves the subtopic under a new one.
	weekly := organize(t, e, "greenhouse", TopicOrganize{TopicEdits: TopicEdits{
		MovePoints: []TopicMove{{IDs: []TopicPointID{"p1", "p2", "p3", "p4"}, To: []string{"Supplies", "Seed intake"}}},
	}, Why: "group what comes in"}, ExtensionWriter("weekly"), true)
	if weekly.Batch == "" || weekly.Stale {
		t.Fatalf("the weekly pass: %+v", weekly)
	}
	// The daily pass's edits, against its older read: two points into "Seed intake" at the top level.
	edits := TopicEdits{MovePoints: []TopicMove{{IDs: []TopicPointID{"p5", "p6"}, To: []string{"Seed intake"}}}}
	res, err := e.OrganizeTopic("greenhouse", TopicOrganize{TopicEdits: edits, ExpectedFingerprint: daily.Fingerprint}, PipelineWriter, false, organizeNow)
	if err != nil {
		t.Fatal(err)
	}
	if !res.Stale || res.Batch != "" || len(res.Ops) != 1 || res.Ops[0].Reason != TopicOpStale {
		t.Fatalf("edits on an older tree: %+v", res)
	}
	paths := pointPaths(t, e, "greenhouse")
	if paths["p5"] != "Watering" || paths["p6"] != "Watering" {
		t.Fatalf("edits on an older tree moved points: %v", paths)
	}
	for _, p := range e.Store.TopicPoints("greenhouse") {
		if len(p.Path) == 1 && p.Path[0] == "Seed intake" {
			t.Fatalf("the subtopic the weekly pass moved came back at the top: %s", p.ID)
		}
	}
	// The same edits pass every other check: as a dry run against the current fingerprint, they would apply. So it is
	// the fingerprint, and only it, that stops them.
	now, _ := e.Get(KindTopic, "greenhouse", 0)
	dry, err := e.OrganizeTopic("greenhouse", TopicOrganize{TopicEdits: edits, ExpectedFingerprint: now.Fingerprint, DryRun: true}, PipelineWriter, false, organizeNow)
	if err != nil {
		t.Fatal(err)
	}
	if dry.Stale || dry.Ops[0].Outcome != TopicOpApplied {
		t.Fatalf("the same edits on the current tree: %+v", dry)
	}
}
