package kb

import (
	"context"
	"os"
	"slices"
	"strings"
	"testing"
)

func topicTreeFixture(t *testing.T) *Engine {
	t.Helper()
	e := testEngine(t, nil)
	for _, slug := range []string{"garden", "beds", "compost", "cooking"} {
		putTopic(t, e, &Topic{Slug: slug, Name: "Topic " + slug}, topicFile{})
	}
	return e
}

func topicParentOf(t *testing.T, e *Engine, slug string) (string, bool) {
	t.Helper()
	tp, ok := e.Store.Topic(slug)
	if !ok {
		t.Fatalf("no topic %s", slug)
	}
	return tp.Parent, slices.Contains(tp.LockedFields, "parent")
}

// A user's parent is written and locked, read back in the parent index, and moved back to the top with "".
func TestTopicParentSetLockAndIndex(t *testing.T) {
	e := topicTreeFixture(t)
	for child, parent := range map[string]string{"beds": "garden", "compost": "Topic beds"} { // by slug and by name
		p := parent
		if _, err := e.ApplyUser(KindTopic, child, UserUpdate{Parent: &p}); err != nil {
			t.Fatalf("%s under %s: %v", child, parent, err)
		}
	}
	if p, locked := topicParentOf(t, e, "compost"); p != "beds" || !locked {
		t.Fatalf("compost: parent %q locked %v", p, locked)
	}
	idx := e.TopicParentIndex()
	if idx["beds"] != "garden" || idx["compost"] != "beds" || idx["cooking"] != "" {
		t.Fatalf("index %v", idx)
	}
	top := ""
	if _, err := e.ApplyUser(KindTopic, "compost", UserUpdate{Parent: &top}); err != nil {
		t.Fatal(err)
	}
	if p, locked := topicParentOf(t, e, "compost"); p != "" || !locked {
		t.Fatalf("back at the top: parent %q locked %v", p, locked)
	}
}

// The project tree's refusals: itself, a cycle, a missing parent; a refused change writes nothing.
func TestTopicParentRefusals(t *testing.T) {
	e := topicTreeFixture(t)
	garden := "garden"
	if _, err := e.ApplyUser(KindTopic, "beds", UserUpdate{Parent: &garden}); err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct{ child, parent, code string }{
		{"beds", "beds", CodeParentSelf},
		{"garden", "beds", CodeParentCycle},
		{"cooking", "nowhere", CodeParentNotFound},
	} {
		p := c.parent
		_, err := e.ApplyUser(KindTopic, c.child, UserUpdate{Parent: &p})
		if treeCode(err) != c.code {
			t.Errorf("%s under %s: %v, want %s", c.child, c.parent, err, c.code)
		}
	}
	if p, _ := topicParentOf(t, e, "garden"); p != "" {
		t.Fatalf("a refused change was written: garden under %q", p)
	}
}

// A parent written by hand that closes a cycle, or names no topic, leaves the topic at the top in the index.
func TestTopicParentsDropBrokenParents(t *testing.T) {
	got := TopicParents([]*Topic{{Slug: "a", Parent: "b"}, {Slug: "b", Parent: "a"}, {Slug: "c", Parent: "gone"}, {Slug: "d", Parent: "d"}})
	if _, ok := got["c"]; ok {
		t.Errorf("missing parent kept: %v", got)
	}
	if _, ok := got["d"]; ok {
		t.Errorf("self parent kept: %v", got)
	}
	if len(got) != 1 {
		t.Errorf("a cycle of two keeps exactly one link, got %v", got)
	}
}

// A parent on meta.json survives curation's own writes: writing the topic's points keeps it.
func TestTopicParentKeptByPointWrites(t *testing.T) {
	e := topicTreeFixture(t)
	garden := "garden"
	if _, err := e.ApplyUser(KindTopic, "beds", UserUpdate{Parent: &garden}); err != nil {
		t.Fatal(err)
	}
	tp, _ := e.Store.Topic("beds")
	putTopic(t, e, tp, topicFile{Next: 2, Points: []TopicPoint{{ID: "p1", Kind: "fact", Text: "x"}}})
	if p, locked := topicParentOf(t, e, "beds"); p != "garden" || !locked {
		t.Fatalf("after a points write: parent %q locked %v", p, locked)
	}
	raw, err := os.ReadFile(e.Store.path(KindTopic, "beds", "meta.json"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(raw), `"parent": "garden"`) {
		t.Fatalf("meta.json has no string parent:\n%s", raw)
	}
}

// Subtopic paths keep every level now; each level is still clipped, and a runaway path stops at the total cap.
func TestCleanTopicPathAnyDepth(t *testing.T) {
	got := cleanTopicPath([]string{"a", " ", "b", "c", "d", "e"})
	if strings.Join(got, "/") != "a/b/c/d/e" {
		t.Fatalf("got %v", got)
	}
	long := strings.Repeat("长", topicPathRunes+5)
	if got := cleanTopicPath([]string{long}); got[0] != clipRunes(long, topicPathRunes) {
		t.Fatalf("a level is clipped as before, got %q", got[0])
	}
	var many []string
	for range 30 {
		many = append(many, strings.Repeat("x", topicPathRunes))
	}
	if got := cleanTopicPath(many); len(got) != topicPathTotalRunes/topicPathRunes {
		t.Fatalf("total cap: %d levels kept", len(got))
	}
}

// summary.md follows the whole path: two levels read as before, deeper ones under "#### a / b / c…".
func TestTopicSummaryDeepPaths(t *testing.T) {
	md := topicSummary(&Topic{Name: "Garden", Note: "beds"}, []TopicPoint{
		{ID: "p1", Path: []string{"Sowing"}, Kind: "fact", Text: "one"},
		{ID: "p2", Path: []string{"Sowing", "Spring"}, Kind: "fact", Text: "two"},
		{ID: "p3", Path: []string{"Sowing", "Spring", "Early"}, Kind: "fact", Text: "three"},
		{ID: "p4", Path: []string{"Sowing", "Spring", "Early", "Indoors"}, Kind: "fact", Text: "four"},
	})
	want := []string{"## Sowing", "### Sowing / Spring", "#### Sowing / Spring / Early", "#### Sowing / Spring / Early / Indoors"}
	at := -1
	for _, h := range want {
		i := strings.Index(md, h+"\n")
		if i <= at {
			t.Fatalf("heading %q missing or out of order in:\n%s", h, md)
		}
		at = i
	}
	if strings.Contains(md, "#####") {
		t.Fatalf("headings past four marks:\n%s", md)
	}
	if !strings.Contains(md, "four") {
		t.Fatalf("the deepest point is missing:\n%s", md)
	}
}

// A curation merge keeps what it does not touch: a point three levels down stays there, a new point the model files
// four levels down keeps its whole path, and the user's parent survives the merge's write of the topic.
func TestTopicMergeKeepsDeepPathsAndParent(t *testing.T) {
	m := &topicModel{replies: []string{`{"ops":[{"op":"add","from":["c1"],"path":["Sowing","Spring","Early","Indoors"],"kind":"practice","text":"Start tomatoes on a sunny windowsill"}]}`}}
	e := testEngine(t, m)
	putTopic(t, e, &Topic{Slug: "garden", Name: "Garden"}, topicFile{})
	putTopic(t, e, &Topic{Slug: "beds", Name: "Beds", Dirty: true}, topicFile{Next: 2,
		Points:  []TopicPoint{{ID: "p1", Path: []string{"Sowing", "Spring", "Early"}, Kind: "fact", Text: "Cover early rows at night", When: "2026-11-01"}},
		Pending: []TopicPoint{{ID: "c1", Path: []string{"Sowing"}, Kind: "practice", Text: "Start tomatoes indoors", When: "2026-11-09"}}})
	garden := "garden"
	if _, err := e.ApplyUser(KindTopic, "beds", UserUpdate{Parent: &garden}); err != nil {
		t.Fatal(err)
	}
	if n := e.RefreshTopics(context.Background(), 1); n != 1 || len(m.asked) != 1 {
		t.Fatalf("merged %d with %d call(s), want 1 and 1", n, len(m.asked))
	}
	f := topicFileOf(t, e, "beds")
	paths := map[string]string{}
	for _, p := range f.Points {
		paths[p.Text] = strings.Join(p.Path, "/")
	}
	if paths["Cover early rows at night"] != "Sowing/Spring/Early" {
		t.Errorf("the untouched three-level point moved: %v", paths)
	}
	if paths["Start tomatoes on a sunny windowsill"] != "Sowing/Spring/Early/Indoors" {
		t.Errorf("the merged four-level point lost levels: %v", paths)
	}
	if p, locked := topicParentOf(t, e, "beds"); p != "garden" || !locked {
		t.Errorf("after the merge: parent %q locked %v", p, locked)
	}
}
