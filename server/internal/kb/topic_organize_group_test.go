package kb

import (
	"fmt"
	"os"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/kbwire"
)

// New groups (topic_organize_group.go): a topic made to hold other topics, made by a call of its own or by a pending
// batch the user confirms, held so that forgetting sources does not remove it, and taken away by an undo while it is
// empty. The examples are made up: a garden, a workshop, tools.

var groupExt = ExtensionWriter("curator")

func groupOf(name, note string) *TopicGroup { return &TopicGroup{Name: name, Note: note} }

// makeGroup runs a call that makes topic slug as a group, as writer, and answers it.
func makeGroup(t *testing.T, e *Engine, slug string, o TopicOrganize, writer string) TopicOrganizeResult {
	t.Helper()
	res, err := e.OrganizeTopic(slug, o, writer, true, organizeNow)
	if err != nil {
		t.Fatalf("make group %s: %v", slug, err)
	}
	return res
}

// groupCall is a call that makes a group named name (and one line note) and, when parent is not empty, sits it under that.
func groupCall(name, note, parent string, more ...func(*TopicOrganize)) TopicOrganize {
	o := TopicOrganize{TopicEdits: TopicEdits{NewGroup: groupOf(name, note)}}
	if parent != "" {
		o.Parent = strPtr(parent)
	}
	for _, f := range more {
		f(&o)
	}
	return o
}

func pending(o *TopicOrganize)  { o.Pending = true }
func dryRun(o *TopicOrganize)   { o.DryRun = true }
func topLevel(o *TopicOrganize) { o.Parent = strPtr("") }
func inBatch(id TopicBatchID) func(*TopicOrganize) {
	return func(o *TopicOrganize) { o.Batch = id }
}

// opOf is the outcome of op on topic in a batch's answer, which holds one per topic.
func opOf(t *testing.T, res TopicOrganizeResult, topic string, op TopicOpKind) TopicOpResult {
	t.Helper()
	for _, r := range res.Ops {
		if r.Topic == topic && r.Op == op {
			return r
		}
	}
	t.Fatalf("no %s outcome for %s in %v", op, topic, res.Ops)
	return TopicOpResult{}
}

func topicExists(e *Engine, slug string) bool {
	_, ok := e.Store.Topic(slug)
	return ok
}

// groupFixture is organizeFixture (garden, an empty group the user made, with beds under it; compost) and a topic of
// tools with one point.
func groupFixture(t *testing.T) *Engine {
	t.Helper()
	e := organizeFixture(t)
	putTopic(t, e, &Topic{Slug: "tools", Name: "Tools"}, topicFile{Next: 2, Points: []TopicPoint{{ID: "p1", Kind: "fact", Text: "A rake and a spade"}}})
	return e
}

// fill gives topic slug the points and candidates f says, keeping the topic as it was made.
func fill(t *testing.T, e *Engine, slug string, f topicFile) {
	t.Helper()
	g, ok := e.Store.Topic(slug)
	if !ok {
		t.Fatalf("no topic %s", slug)
	}
	e.Store.topicMu.Lock()
	defer e.Store.topicMu.Unlock()
	if err := e.Store.writeTopic(g, f, organizeNow.Add(time.Minute)); err != nil {
		t.Fatal(err)
	}
}

// fillTopics makes n topics with a point each, named and slugged s-000, s-001, ….
func fillTopics(t *testing.T, e *Engine, n int) {
	t.Helper()
	for i := range n {
		putTopic(t, e, &Topic{Slug: fmt.Sprintf("s-%03d", i), Name: fmt.Sprintf("Subject %03d", i)},
			topicFile{Next: 2, Points: []TopicPoint{{ID: "p1", Kind: "fact", Text: "x"}}})
	}
}

// A call makes a group: a dry run answers and writes nothing, the real one writes a topic with a name, one line and no
// points, held as a group by its writer; a later call of the batch puts a topic under it; the undo takes the group away
// again, being empty then, and its index row with it.
func TestTopicOrganizeNewGroupDryRunMadeAndUndone(t *testing.T) {
	e := groupFixture(t)
	var indexed, unindexed []string
	e.Index = func(kind, id, _ string, _ Tagging, _ string, _ time.Time) { indexed = append(indexed, kind+"/"+id) }
	e.Unindex = func(kind string, ids []string) { unindexed = append(unindexed, kind+"/"+strings.Join(ids, ",")) }
	call := groupCall("Workshop", "Tools,   and what is\nkept in the shed", "", func(o *TopicOrganize) { o.Why = "a place for the tools" })

	res := makeGroup(t, e, "workshop", call, groupExt)
	if r := outcomeOf(t, res, TopicOpNewGroup, 0); r.Outcome != TopicOpApplied || res.Batch == "" {
		t.Fatalf("made: %+v, batch %q", r, res.Batch)
	}
	g, ok := e.Store.Topic("workshop")
	if !ok {
		t.Fatal("the group is not a topic")
	}
	if g.Name != "Workshop" || g.Note != "Tools, and what is kept in the shed" || g.Points != 0 || g.Parent != "" || !g.Created.Equal(organizeNow) {
		t.Errorf("the group: name %q note %q points %d parent %q created %v", g.Name, g.Note, g.Points, g.Parent, g.Created)
	}
	if heldBy(&g.Tagging, groupField) != groupExt || !slices.Contains(g.LockedFields, groupField) {
		t.Errorf("held by %q, locked %v", heldBy(&g.Tagging, groupField), g.LockedFields)
	}
	if p := g.Provenance[groupField]; p.By != groupExt || !p.At.Equal(organizeNow) {
		t.Errorf("provenance %+v", p)
	}
	if f := topicFileOf(t, e, "workshop"); len(f.Points) != 0 || len(f.Pending) != 0 {
		t.Errorf("the group holds %+v", f)
	}
	if sum := e.Store.Summary(KindTopic, "workshop"); !strings.Contains(sum, "Workshop") || !strings.Contains(sum, "kept in the shed") {
		t.Errorf("summary.md: %q", sum)
	}
	if !slices.Contains(indexed, "topics/workshop") {
		t.Errorf("the index mirror was not told: %v", indexed)
	}
	d, err := e.Get(KindTopic, "workshop", 0)
	if err != nil || d.Fingerprint == "" || d.Fingerprint != res.Fingerprint || len(d.Points) != 0 {
		t.Fatalf("kb.get: %v, fingerprint %q vs the answer's %q, points %d", err, d.Fingerprint, res.Fingerprint, len(d.Points))
	}

	// The same call as a dry run, on a slug that is free: the same outcome, nothing written, no batch.
	dry := makeGroup(t, e, "yard", groupCall("Yard", "", "", dryRun), groupExt)
	if r := outcomeOf(t, dry, TopicOpNewGroup, 0); r.Outcome != TopicOpApplied || dry.Batch != "" || dry.Fingerprint != "" {
		t.Errorf("dry run: %+v batch %q fingerprint %q", r, dry.Batch, dry.Fingerprint)
	}
	if topicExists(e, "yard") || pathExists(e.Store.path(KindTopic, "yard")) {
		t.Fatal("a dry run made the group")
	}

	// A group no topic sits under is not listed; one with a topic of points under it is the group a client draws.
	if gs := e.TopicGroups(e.listTopics(func([]string) bool { return true })); slices.ContainsFunc(gs, func(x Entry) bool { return x.ID == "workshop" }) {
		t.Errorf("an empty group is listed: %+v", gs)
	}
	att := organize(t, e, "tools", TopicOrganize{TopicEdits: TopicEdits{Parent: strPtr("workshop")}, Batch: res.Batch}, groupExt, true)
	if r := outcomeOf(t, att, TopicOpParent, 0); r.Outcome != TopicOpApplied {
		t.Fatalf("a topic under the group: %+v", r)
	}
	if gs := e.TopicGroups(e.listTopics(func([]string) bool { return true })); !slices.ContainsFunc(gs, func(x Entry) bool { return x.ID == "workshop" }) {
		t.Errorf("the group is not listed above its topic: %+v", gs)
	}

	// The undo, newest first: the topic comes out from under the group, which is empty then and goes.
	un, err := e.UndoTopicBatch("workshop", res.Batch, groupExt, organizeNow.Add(time.Hour))
	if err != nil {
		t.Fatal(err)
	}
	if want := []string{"parent[1] undone", "new_group[0] undone"}; !slices.Equal(outcomes(un), want) {
		t.Errorf("the undo: %v, want %v", outcomes(un), want)
	}
	if p, _ := parentHeld(t, e, "tools"); p != "" {
		t.Errorf("tools is still under %q", p)
	}
	if topicExists(e, "workshop") || pathExists(e.Store.path(KindTopic, "workshop")) {
		t.Error("the group is still there")
	}
	if !slices.Equal(unindexed, []string{"topics/workshop"}) || !e.Store.search.purge.Load() {
		t.Errorf("the group's index row and search text stayed: %v, purge %v", unindexed, e.Store.search.purge.Load())
	}
	if _, err := e.UndoTopicBatch("workshop", res.Batch, groupExt, organizeNow.Add(time.Hour)); err == nil {
		t.Error("a batch was undone twice")
	}
	if got := batchState(t, e, res.Batch); got != kbwire.TopicBatchUndone {
		t.Errorf("the batch is %s", got)
	}
}

// An undo leaves a group that holds something, and says what: a topic under it, a point, a candidate, or all three.
// A group gone, or made again under its slug since, is left as any topic is.
func TestTopicOrganizeNewGroupUndoLeavesAGroupThatHoldsSomething(t *testing.T) {
	point := TopicPoint{ID: "p1", Kind: "fact", Text: "filed under the group"}
	candidate := TopicPoint{Kind: "fact", Text: "a candidate", Sources: []TopicSource{{Kind: KindChat, ID: "c1"}}}
	cases := []struct {
		name   string
		change func(t *testing.T, e *Engine)
		detail string
	}{
		{"a topic under it", func(t *testing.T, e *Engine) {
			if _, err := e.ApplyUser(KindTopic, "tools", UserUpdate{Parent: strPtr("workshop")}); err != nil {
				t.Fatal(err)
			}
		}, "1 topic(s) under it"},
		{"a point", func(t *testing.T, e *Engine) { fill(t, e, "workshop", topicFile{Next: 2, Points: []TopicPoint{point}}) }, "1 point"},
		{"a candidate", func(t *testing.T, e *Engine) { fill(t, e, "workshop", topicFile{Pending: []TopicPoint{candidate}}) }, "1 candidate(s)"},
		{"all of them", func(t *testing.T, e *Engine) {
			fill(t, e, "workshop", topicFile{Next: 2, Points: []TopicPoint{point}, Pending: []TopicPoint{candidate}})
			if _, err := e.ApplyUser(KindTopic, "tools", UserUpdate{Parent: strPtr("workshop")}); err != nil {
				t.Fatal(err)
			}
		}, "1 point, 1 candidate(s), 1 topic(s) under it"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			e := groupFixture(t)
			res := makeGroup(t, e, "workshop", groupCall("Workshop", "Tools", "garden"), groupExt)
			c.change(t, e)
			un, err := e.UndoTopicBatch("workshop", res.Batch, groupExt, organizeNow.Add(time.Hour))
			if err != nil {
				t.Fatal(err)
			}
			r := outcomeOf(t, un, TopicOpNewGroup, 0)
			if r.Outcome != TopicOpSkipped || r.Reason != TopicOpNotEmpty || r.Detail != c.detail {
				t.Errorf("the undo of a group that holds something: %+v, want skipped not_empty %q", r, c.detail)
			}
			g, ok := e.Store.Topic("workshop")
			if !ok || g.Name != "Workshop" || g.Parent != "garden" {
				t.Fatalf("the group was touched: %+v %v", g, ok)
			}
			if got := batchState(t, e, res.Batch); got != kbwire.TopicBatchUndone {
				t.Errorf("the batch is %s", got)
			}
		})
	}
	t.Run("gone", func(t *testing.T) {
		e := groupFixture(t)
		res := makeGroup(t, e, "workshop", groupCall("Workshop", "Tools", ""), groupExt)
		if err := os.RemoveAll(e.Store.path(KindTopic, "workshop")); err != nil {
			t.Fatal(err)
		}
		un, err := e.UndoTopicBatch("workshop", res.Batch, groupExt, organizeNow.Add(time.Hour))
		if err != nil {
			t.Fatal(err)
		}
		if r := outcomeOf(t, un, kbwire.TopicOpTopic, 0); r.Outcome != TopicOpSkipped || r.Reason != TopicOpChanged || r.Detail != "gone" {
			t.Errorf("a group gone: %+v", r)
		}
	})
	t.Run("made again", func(t *testing.T) {
		e := groupFixture(t)
		res := makeGroup(t, e, "workshop", groupCall("Workshop", "Tools", ""), groupExt)
		if err := os.RemoveAll(e.Store.path(KindTopic, "workshop")); err != nil {
			t.Fatal(err)
		}
		putTopic(t, e, &Topic{Slug: "workshop", Name: "Workshop again", Created: organizeNow.Add(time.Hour)}, topicFile{})
		un, err := e.UndoTopicBatch("workshop", res.Batch, groupExt, organizeNow.Add(2*time.Hour))
		if err != nil {
			t.Fatal(err)
		}
		if r := outcomeOf(t, un, kbwire.TopicOpTopic, 0); r.Outcome != TopicOpSkipped || r.Detail != "made again since" {
			t.Errorf("a group made again: %+v", r)
		}
		if g, ok := e.Store.Topic("workshop"); !ok || g.Name != "Workshop again" {
			t.Errorf("the topic made again was touched: %+v %v", g, ok)
		}
	})
}

// Each check on a new group drops that one edit with its reason, and writes nothing: a name or slug somebody has (a
// topic's name, slug or alias, read as findTopic reads them), a slug that is not a plain one, a missing or long name, a
// parent that is missing or the group itself. Who calls and how is checked too.
func TestTopicOrganizeNewGroupChecks(t *testing.T) {
	e := groupFixture(t)
	putTopic(t, e, &Topic{Slug: "yard", Name: "Hand Tools", Aliases: []string{"Allotment"}}, topicFile{})
	if err := os.MkdirAll(e.Store.path(KindTopic, "stray"), 0o700); err != nil { // a directory with no topic in it
		t.Fatal(err)
	}
	cases := []struct {
		name   string
		slug   string
		group  string
		reason TopicOpReason
		detail string
	}{
		{"a slug a topic has", "garden", "Orchard", TopicOpSlugTaken, "garden"},
		{"a slug a directory has", "stray", "Orchard", TopicOpSlugTaken, "stray"},
		{"a name a topic has", "orchard", "Garden", TopicOpNameTaken, "garden"},
		{"a name read the same", "orchard", "  GARDEN!  ", TopicOpNameTaken, "garden"},
		{"a name another topic has as its slug", "orchard", "Compost", TopicOpNameTaken, "compost"},
		{"a name another topic has as an alias", "orchard", "allotment", TopicOpNameTaken, "yard"},
		{"a slug another topic has as its name", "hand-tools", "Equipment", TopicOpNameTaken, "yard"},
		{"no name", "orchard", "   ", TopicOpBadName, "a group needs a name"},
		{"a long name", "orchard", strings.Repeat("x", maxGroupNameRunes+1), TopicOpBadName, fmt.Sprintf("a name over %d characters", maxGroupNameRunes)},
		{"a slug that is not a plain one", "Not A Slug", "Orchard", TopicOpBadName, "the slug is not a plain one: lower-case letters, digits and hyphens"},
		{"a slug with a dot in front", ".hidden", "Orchard", TopicOpBadName, "the slug is not a plain one: lower-case letters, digits and hyphens"},
	}
	before := len(e.Store.Topics())
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			for _, mode := range []string{"dry run", "applied", "pending"} {
				var more []func(*TopicOrganize)
				switch mode {
				case "dry run":
					more = append(more, dryRun)
				case "pending":
					more = append(more, pending)
				}
				res := makeGroup(t, e, c.slug, groupCall(c.group, "", "garden", more...), groupExt)
				r := outcomeOf(t, res, TopicOpNewGroup, 0)
				if r.Outcome != TopicOpDropped || r.Reason != c.reason || r.Detail != c.detail {
					t.Fatalf("%s: %+v, want dropped %s %q", mode, r, c.reason, c.detail)
				}
				// Its parent is dropped with it: nothing sits anywhere.
				if p := outcomeOf(t, res, TopicOpParent, 0); p.Outcome != TopicOpDropped || p.Detail != "the group was not made" {
					t.Errorf("%s: its parent: %+v", mode, p)
				}
				if res.Batch != "" {
					t.Errorf("%s: a batch %s was made of nothing", mode, res.Batch)
				}
			}
		})
	}
	if got := len(e.Store.Topics()); got != before {
		t.Errorf("%d topics, %d before: a dropped group was made", got, before)
	}
	if all, _ := e.AllTopicBatches(); len(all) != 0 {
		t.Errorf("batches of dropped edits: %+v", all)
	}

	// What passes: a name that only looks like another's (a longer one), the note kept to one line, a fingerprint nobody
	// reads, a pass of the pipeline's own.
	res := makeGroup(t, e, "orchard", groupCall("Garden orchard", strings.Repeat("a ", 200), "", func(o *TopicOrganize) { o.ExpectedFingerprint = "anything" }), groupExt)
	if r := outcomeOf(t, res, TopicOpNewGroup, 0); r.Outcome != TopicOpApplied {
		t.Fatalf("a name of its own: %+v", r)
	}
	// One line of 200 characters and the mark that it was cut: what a hand edit's note is (oneLine).
	if g, _ := e.Store.Topic("orchard"); len([]rune(g.Note)) != 201 || !strings.HasSuffix(g.Note, "…") || strings.ContainsAny(g.Note, "\n\t") {
		t.Errorf("the note %q is not one clipped line", g.Note)
	}
	own := makeGroup(t, e, "greenhouse", groupCall("Greenhouse", "Glass and seedlings", "garden"), PipelineWriter)
	if r := outcomeOf(t, own, TopicOpNewGroup, 0); r.Outcome != TopicOpApplied {
		t.Fatalf("the pipeline's: %+v", r)
	}
	gh, _ := e.Store.Topic("greenhouse")
	if heldBy(&gh.Tagging, groupField) != PipelineWriter || gh.Parent != "garden" || heldBy(&gh.Tagging, "parent") != "" {
		t.Errorf("the pipeline's group: held %q, parent %q held %q (it holds a group, never a parent)", heldBy(&gh.Tagging, groupField), gh.Parent, heldBy(&gh.Tagging, "parent"))
	}
	// lock: false adds no lock on the parent, and the group is held all the same.
	free, err := e.OrganizeTopic("shed-group", groupCall("Shed group", "", "garden"), groupExt, false, organizeNow)
	if err != nil {
		t.Fatal(err)
	}
	if r := outcomeOf(t, free, TopicOpNewGroup, 0); r.Outcome != TopicOpApplied {
		t.Fatalf("with lock false: %+v", r)
	}
	sg, _ := e.Store.Topic("shed-group")
	if heldBy(&sg.Tagging, groupField) != groupExt || heldBy(&sg.Tagging, "parent") != "" {
		t.Errorf("lock false: group held %q, parent held %q", heldBy(&sg.Tagging, groupField), heldBy(&sg.Tagging, "parent"))
	}

	// A group's parent is checked as any parent edit: a topic that is not there, the group itself.
	for _, c := range []struct {
		parent string
		reason TopicOpReason
	}{{"nowhere", TopicOpParentMissing}, {"cellar", TopicOpParentSelf}, {"(top level)", TopicOpNoChange}} {
		more := []func(*TopicOrganize){dryRun}
		if c.parent == "(top level)" { // a new group is at the top level already
			more = append(more, topLevel)
			c.parent = ""
		}
		res := makeGroup(t, e, "cellar", groupCall("Cellar", "", c.parent, more...), groupExt)
		if r := outcomeOf(t, res, TopicOpNewGroup, 0); r.Outcome != TopicOpApplied {
			t.Fatalf("parent %q: the group itself: %+v", c.parent, r)
		}
		if p := outcomeOf(t, res, TopicOpParent, 0); p.Outcome != TopicOpDropped || p.Reason != c.reason {
			t.Errorf("parent %q: %+v, want dropped %s", c.parent, p, c.reason)
		}
	}
	// ...and the group is made without it.
	res = makeGroup(t, e, "cellar", groupCall("Cellar", "", "nowhere"), groupExt)
	if g, ok := e.Store.Topic("cellar"); !ok || g.Parent != "" || outcomeOf(t, res, TopicOpParent, 0).Outcome != TopicOpDropped {
		t.Errorf("a group whose parent was dropped: %+v %v", g, ok)
	}

	// Calls refused whole.
	refused := map[string]struct {
		o      TopicOrganize
		writer string
	}{
		"points to arrange":                 {TopicOrganize{TopicEdits: TopicEdits{NewGroup: groupOf("Attic", ""), MovePoints: []TopicMove{{IDs: []TopicPointID{"p1"}}}}}, groupExt},
		"a fold":                            {TopicOrganize{TopicEdits: TopicEdits{NewGroup: groupOf("Attic", ""), FoldPath: []TopicFold{{Path: []string{"x"}}}}}, groupExt},
		"the user":                          {groupCall("Attic", "", ""), UserWriter},
		"no writer":                         {groupCall("Attic", "", ""), ""},
		"a batch action":                    {groupCall("Attic", "", "", func(o *TopicOrganize) { o.ConfirmBatch = "b1" }), groupExt},
		"no such batch":                     {groupCall("Attic", "", "", inBatch("b-none")), groupExt},
		"a pending batch for a direct call": {groupCall("Attic", "", "", inBatch(makeGroup(t, e, "attic-1", groupCall("Attic one", "", "", pending), groupExt).Batch)), groupExt},
	}
	for name, c := range refused {
		if _, err := e.OrganizeTopic("attic", c.o, c.writer, true, organizeNow); err == nil || !strings.Contains(err.Error(), ErrInvalidOrganize.Error()) {
			t.Errorf("%s: %v, want an invalid organizing call", name, err)
		}
	}
	if topicExists(e, "attic") {
		t.Error("a refused call made the group")
	}
	ro := organizeFixture(t)
	ro.Store.readOnly = true
	if _, err := ro.OrganizeTopic("attic", groupCall("Attic", "", ""), groupExt, true, organizeNow); err != ErrReadOnly {
		t.Errorf("a read-only knowledge base: %v", err)
	}

	// A hint for what a group adds: a thirteenth topic under one topic.
	hub := groupFixture(t)
	if r := makeGroup(t, hub, "hub", groupCall("Hub", "", ""), groupExt); r.Batch == "" {
		t.Fatal("no hub")
	}
	for i := range 12 {
		makeGroup(t, hub, fmt.Sprintf("room-%02d", i), groupCall(fmt.Sprintf("Room %02d", i), "", "hub"), groupExt)
	}
	res = makeGroup(t, hub, "room-12", groupCall("Room 12", "", "hub", dryRun), groupExt)
	if !slices.ContainsFunc(res.Hints, func(h TopicHint) bool {
		return h.Code == kbwire.TopicHintManyTopics && h.Topic == "hub" && h.Count == 13
	}) {
		t.Errorf("the thirteenth group under a topic: hints %+v", res.Hints)
	}
}

// The pipeline stops opening topics at 150, and a group is a topic that counts: one made by a pass takes a place the
// pipeline would have had, and the pipeline's takes one a group would have had. A topic with no points counts too.
func TestTopicOrganizeNewGroupCountsTowardsTheTopicLimit(t *testing.T) {
	t.Run("a pass first", func(t *testing.T) {
		e := testEngine(t, nil)
		fillTopics(t, e, maxTopics-2)
		if r := outcomeOf(t, makeGroup(t, e, "orchard", groupCall("Orchard", "", ""), groupExt), TopicOpNewGroup, 0); r.Outcome != TopicOpApplied {
			t.Fatalf("the 149th: %+v", r)
		}
		_ = e.Store.PutChat(&Chat{ID: "c-new", Source: "lark", Kind: "group", Name: "chat"})
		if err := e.fileCandidates(distillSource{kind: KindChat, id: "c-new"}, []distillPoint{{Topic: "Brand New", Kind: "fact", Text: "a new subject"}}, topicMark{}, organizeNow, distillBounds{}); err != nil {
			t.Fatal(err)
		}
		if !topicExists(e, "brand-new") {
			t.Fatal("the pipeline's 150th topic was not opened")
		}
		r := outcomeOf(t, makeGroup(t, e, "cellar", groupCall("Cellar", "", ""), groupExt), TopicOpNewGroup, 0)
		if r.Outcome != TopicOpDropped || r.Reason != TopicOpTooManyTopics || r.Detail != fmt.Sprintf("%d topics already, at most %d", maxTopics, maxTopics) {
			t.Errorf("the 151st: %+v", r)
		}
		if topicExists(e, "cellar") {
			t.Error("a group was made past the limit")
		}
	})
	t.Run("the pipeline first, groups counted", func(t *testing.T) {
		e := testEngine(t, nil)
		fillTopics(t, e, maxTopics-3)
		for _, s := range []string{"one", "two"} {
			makeGroup(t, e, s, groupCall("Group "+s, "", ""), groupExt)
		}
		_ = e.Store.PutChat(&Chat{ID: "c-new", Source: "lark", Kind: "group", Name: "chat"})
		for _, name := range []string{"Brand New", "Another New"} {
			if err := e.fileCandidates(distillSource{kind: KindChat, id: "c-new"}, []distillPoint{{Topic: name, Kind: "fact", Text: "a new subject"}}, topicMark{}, organizeNow, distillBounds{}); err != nil {
				t.Fatal(err)
			}
		}
		if !topicExists(e, "brand-new") || topicExists(e, "another-new") || len(e.Store.Topics()) != maxTopics {
			t.Errorf("with two groups among the %d: %d topics, brand-new %v, another-new %v", maxTopics, len(e.Store.Topics()), topicExists(e, "brand-new"), topicExists(e, "another-new"))
		}
	})
	t.Run("in a pending batch", func(t *testing.T) {
		e := testEngine(t, nil)
		fillTopics(t, e, maxTopics-2)
		first := makeGroup(t, e, "one", groupCall("One", "", "", pending), groupExt)
		second := makeGroup(t, e, "two", groupCall("Two", "", "", pending, inBatch(first.Batch)), groupExt)
		third := makeGroup(t, e, "three", groupCall("Three", "", "", pending, inBatch(first.Batch)), groupExt)
		got := []string{string(outcomeOf(t, first, TopicOpNewGroup, 0).Outcome), string(outcomeOf(t, second, TopicOpNewGroup, 0).Outcome), string(outcomeOf(t, third, TopicOpNewGroup, 0).Outcome)}
		if !slices.Equal(got, []string{"pending", "pending", "dropped"}) || outcomeOf(t, third, TopicOpNewGroup, 0).Reason != TopicOpTooManyTopics {
			t.Errorf("two groups fit, the third is over: %v %+v", got, outcomeOf(t, third, TopicOpNewGroup, 0))
		}
	})
}

// A group the pass made is held, so forgetting sources does not remove it when it had a candidate filed under it and
// loses it; a topic nobody holds is removed as before, and a topic with no points that never had any is left, as ever.
func TestForgetSourceKeepsAGroupItsPassMade(t *testing.T) {
	e := groupFixture(t)
	st := e.Store
	_ = st.PutChat(&Chat{ID: "lark-1", Source: "lark", Connector: "lark", Kind: "group", Name: "chat one"})
	_ = st.PutChat(&Chat{ID: "mail-1", Source: "mail", Kind: "mail", Name: "mail one"})
	candidate := func(chat, text string) TopicPoint {
		return TopicPoint{Kind: "fact", Text: text, Sources: []TopicSource{{Kind: KindChat, ID: chat}}}
	}

	res := makeGroup(t, e, "workshop", groupCall("Workshop", "Tools", ""), groupExt)
	organize(t, e, "tools", TopicOrganize{TopicEdits: TopicEdits{Parent: strPtr("workshop")}, Batch: res.Batch}, groupExt, true)
	fill(t, e, "workshop", topicFile{Pending: []TopicPoint{candidate("lark-1", "filed under the group by its name")}}) // the pipeline's
	putTopic(t, e, &Topic{Slug: "plain", Name: "Plain"}, topicFile{Pending: []TopicPoint{candidate("lark-1", "a topic of the pipeline's")}})
	shedFixture(t, e, "never-had-points")

	out, err := e.ForgetSource("lark")
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(out.Items[KindTopic], []string{"plain"}) {
		t.Errorf("topics removed: %v, want only plain", out.Items[KindTopic])
	}
	g, ok := st.Topic("workshop")
	if !ok {
		t.Fatal("the group was removed with its last candidate")
	}
	if g.Name != "Workshop" || g.Points != 0 || g.Dirty || heldBy(&g.Tagging, groupField) != groupExt {
		t.Errorf("the group after: name %q points %d dirty %v held %q", g.Name, g.Points, g.Dirty, heldBy(&g.Tagging, groupField))
	}
	if f := topicFileOf(t, e, "workshop"); len(f.Points) != 0 || len(f.Pending) != 0 {
		t.Errorf("the group still holds %+v", f)
	}
	if p, _ := parentHeld(t, e, "tools"); p != "workshop" {
		t.Errorf("tools sits under %q: the tree came apart", p)
	}
	if !topicExists(e, "never-had-points") || !topicExists(e, "garden") {
		t.Error("a topic that never had points was removed")
	}
	// The user's own group (no hold: made by hand) is a topic like the others: removed when it loses its last candidate.
	fill(t, e, "garden", topicFile{Pending: []TopicPoint{candidate("mail-1", "filed under the garden")}})
	out, err = e.ForgetSource("mail")
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(out.Items[KindTopic], []string{"garden"}) || topicExists(e, "garden") {
		t.Errorf("a group nobody holds: removed %v", out.Items[KindTopic])
	}
}

// The user's confirmation makes the groups of a batch first and then sets the parents: a topic, a group under that
// group, a topic under the second group, each naming a group of the batch (by slug, or by name) before it exists. The
// pending batch writes nothing and a dry run of a call that joins it knows its groups. The user's undo takes the
// groups away, being empty once the topics are out from under them.
func TestTopicOrganizeNewGroupInAPendingBatchConfirmedAndUndone(t *testing.T) {
	e := groupFixture(t)
	putTopic(t, e, &Topic{Slug: "shed", Name: "Shed"}, topicFile{Next: 2, Points: []TopicPoint{{ID: "p1", Kind: "fact", Text: "A padlock"}}})

	first := makeGroup(t, e, "workshop", groupCall("Workshop", "Tools and the shed", "", pending, func(o *TopicOrganize) { o.Why = "the first grouping" }), groupExt)
	batch := first.Batch
	if r := outcomeOf(t, first, TopicOpNewGroup, 0); r.Outcome != TopicOpPending || batch == "" || first.Fingerprint != "" {
		t.Fatalf("pending: %+v batch %q fingerprint %q", r, batch, first.Fingerprint)
	}
	if topicExists(e, "workshop") || pathExists(e.Store.path(KindTopic, "workshop")) {
		t.Fatal("a pending group was written")
	}
	if b := e.TopicBatches("workshop"); len(b) != 1 || b[0].State != kbwire.TopicBatchPending || len(b[0].Edits) != 1 || b[0].Edits[0].NewGroup == nil || b[0].Edits[0].NewGroup.Name != "Workshop" {
		t.Fatalf("the batch as kb.get shows it: %+v", b)
	}

	// A dry run of a call that joins the batch knows the group; without the batch, the group is nowhere.
	joined := TopicOrganize{TopicEdits: TopicEdits{Parent: strPtr("workshop")}, Pending: true, DryRun: true, Batch: batch}
	if r := outcomeOf(t, organize(t, e, "tools", joined, groupExt, true), TopicOpParent, 0); r.Outcome != TopicOpPending {
		t.Fatalf("a dry run naming the group of its batch: %+v", r)
	}
	alone := TopicOrganize{TopicEdits: TopicEdits{Parent: strPtr("workshop")}, Pending: true, DryRun: true}
	if r := outcomeOf(t, organize(t, e, "tools", alone, groupExt, true), TopicOpParent, 0); r.Outcome != TopicOpDropped || r.Reason != TopicOpParentMissing {
		t.Fatalf("a dry run with no batch: %+v", r)
	}
	if b := e.TopicBatches("workshop"); len(b[0].Edits) != 1 {
		t.Fatalf("a dry run recorded an edit: %+v", b[0].Edits)
	}

	// The calls after it: by slug, by the group's name, a group under the group, a topic under that.
	for slug, parent := range map[string]string{"tools": "workshop", "compost": "Workshop"} {
		o := TopicOrganize{TopicEdits: TopicEdits{Parent: strPtr(parent)}, Pending: true, Batch: batch}
		if r := outcomeOf(t, organize(t, e, slug, o, groupExt, true), TopicOpParent, 0); r.Outcome != TopicOpPending {
			t.Fatalf("%s under %q: %+v", slug, parent, r)
		}
	}
	inner := makeGroup(t, e, "outdoors", groupCall("Outdoors", "Beyond the shed", "workshop", pending, inBatch(batch)), groupExt)
	if outcomeOf(t, inner, TopicOpNewGroup, 0).Outcome != TopicOpPending || outcomeOf(t, inner, TopicOpParent, 0).Outcome != TopicOpPending {
		t.Fatalf("a group under the group: %v", outcomes(inner))
	}
	o := TopicOrganize{TopicEdits: TopicEdits{Parent: strPtr("outdoors")}, Pending: true, Batch: batch}
	if r := outcomeOf(t, organize(t, e, "shed", o, groupExt, true), TopicOpParent, 0); r.Outcome != TopicOpPending {
		t.Fatalf("a topic under the second group: %+v", r)
	}
	b := e.TopicBatches("workshop")[0]
	if len(b.Edits) != 5 || b.Edits[1].Parent == nil || *b.Edits[1].Parent != "workshop" || b.Edits[2].Parent == nil || *b.Edits[2].Parent != "workshop" {
		t.Fatalf("the batch holds %d edits; a parent named by the group's name is recorded as its slug: %+v", len(b.Edits), b.Edits)
	}
	if topicExists(e, "outdoors") || topicExists(e, "workshop") {
		t.Fatal("something of a pending batch was written")
	}
	for _, slug := range []string{"tools", "compost", "shed"} {
		if p, _ := parentHeld(t, e, slug); p != "" {
			t.Fatalf("%s sits under %q before the confirmation", slug, p)
		}
	}

	// Confirmed through the group's own slug: the groups first, then the parents, as the user's own write.
	confirmed := organizeNow.Add(time.Hour)
	out, err := e.ConfirmTopicBatch("workshop", batch, confirmed)
	if err != nil || out.Stale {
		t.Fatalf("confirm: %v %+v", err, out)
	}
	for _, r := range out.Ops {
		if r.Outcome != TopicOpApplied {
			t.Errorf("an edit of the confirmation: %+v", r)
		}
	}
	if len(out.Ops) != 6 || out.Ops[0].Op != TopicOpNewGroup || out.Ops[0].Topic != "workshop" {
		t.Errorf("the answer, in the batch's order: %v", out.Ops)
	}
	for _, slug := range []string{"workshop", "outdoors"} {
		g, ok := e.Store.Topic(slug)
		if !ok || !g.Created.Equal(confirmed) || g.Points != 0 || heldBy(&g.Tagging, groupField) != UserWriter || len(g.Provenance[groupField].By) != 0 {
			t.Errorf("group %s: %+v %v (held %q)", slug, g, ok, heldBy(&g.Tagging, groupField))
		}
	}
	for slug, parent := range map[string]string{"tools": "workshop", "compost": "workshop", "outdoors": "workshop", "shed": "outdoors"} {
		if p, h := parentHeld(t, e, slug); p != parent || h != UserWriter {
			t.Errorf("%s: parent %q held by %q, want %q by the user", slug, p, h, parent)
		}
	}
	if got := batchState(t, e, batch); got != kbwire.TopicBatchApplied {
		t.Errorf("the batch is %s", got)
	}
	if again, err := e.ConfirmTopicBatch("tools", batch, confirmed); err != nil || again.Stale || again.Ops[0].Detail != "confirmed already" {
		t.Errorf("confirming again: %v %+v", err, again)
	}
	listed := e.listTopics(func([]string) bool { return true })
	gs := e.TopicGroups(listed)
	for _, slug := range []string{"workshop", "outdoors"} {
		if !slices.ContainsFunc(gs, func(x Entry) bool { return x.ID == slug }) {
			t.Errorf("the groups a client draws lack %s: %+v", slug, gs)
		}
	}
	// A later pass cannot move what the user confirmed.
	if r := outcomeOf(t, organize(t, e, "tools", TopicOrganize{TopicEdits: TopicEdits{Parent: strPtr("")}}, groupExt, true), TopicOpParent, 0); r.Reason != TopicOpHeld {
		t.Errorf("a later pass: %+v", r)
	}

	// The user's undo: the topics come out first, then each group is empty and goes.
	un, err := e.UndoTopicBatch("tools", batch, UserWriter, confirmed.Add(time.Hour))
	if err != nil {
		t.Fatal(err)
	}
	for _, r := range un.Ops {
		if r.Outcome != TopicOpUndone {
			t.Errorf("an undo outcome: %+v", r)
		}
	}
	for _, slug := range []string{"workshop", "outdoors"} {
		if topicExists(e, slug) || pathExists(e.Store.path(KindTopic, slug)) {
			t.Errorf("group %s is still there", slug)
		}
	}
	for _, slug := range []string{"tools", "compost", "shed"} {
		if tp, _ := e.Store.Topic(slug); tp.Parent != "" || slices.Contains(tp.LockedFields, "parent") {
			t.Errorf("%s after the undo: parent %q locked %v", slug, tp.Parent, tp.LockedFields)
		}
	}
}

// What a pending batch refuses of its groups, as it goes: a slug or a name already in it, a cycle through a group, a
// call that names a batch that is not open, a second call on a topic the batch has edits of.
func TestTopicOrganizeNewGroupPendingBatchChecks(t *testing.T) {
	e := groupFixture(t)
	shedFixture(t, e, "yard")
	batch := makeGroup(t, e, "workshop", groupCall("Workshop", "", "", pending), groupExt).Batch

	r := makeGroup(t, e, "workshop", groupCall("Another", "", "", pending, inBatch(batch)), groupExt)
	if x := outcomeOf(t, r, TopicOpNewGroup, 0); x.Reason != TopicOpSlugTaken {
		t.Errorf("the same slug twice: %+v", x)
	}
	r = makeGroup(t, e, "atelier", groupCall("workshop", "", "", pending, inBatch(batch)), groupExt)
	if x := outcomeOf(t, r, TopicOpNewGroup, 0); x.Reason != TopicOpNameTaken || x.Detail != "workshop" {
		t.Errorf("the same name twice: %+v", x)
	}
	// A group under a topic, then the topic under the group: a cycle, found before it is recorded.
	makeGroup(t, e, "loop", groupCall("Loop", "", "yard", pending, inBatch(batch)), groupExt)
	cyc := organize(t, e, "yard", TopicOrganize{TopicEdits: TopicEdits{Parent: strPtr("loop")}, Pending: true, Batch: batch}, groupExt, true)
	if x := outcomeOf(t, cyc, TopicOpParent, 0); x.Outcome != TopicOpDropped || x.Reason != TopicOpParentCycle {
		t.Errorf("a cycle through a group: %+v", x)
	}
	// The group itself as its parent, and a group under itself by way of two.
	self := makeGroup(t, e, "mirror", groupCall("Mirror", "", "mirror", pending, inBatch(batch)), groupExt)
	if x := outcomeOf(t, self, TopicOpParent, 0); x.Reason != TopicOpParentSelf {
		t.Errorf("a group as its own parent: %+v", x)
	}
	// An open batch of the writer's, in the right state, or none.
	if _, err := e.OrganizeTopic("hall", groupCall("Hall", "", "", inBatch(batch)), groupExt, true, organizeNow); err == nil {
		t.Error("a direct call joined a pending batch")
	}
	if _, err := e.OrganizeTopic("hall", groupCall("Hall", "", "", pending, inBatch(batch)), ExtensionWriter("other"), true, organizeNow); err == nil {
		t.Error("another writer joined the batch")
	}
	// A batch holds what was recorded: the three groups, and nothing of what was dropped.
	if b := e.TopicBatches("workshop")[0]; len(b.Edits) != 3 {
		t.Errorf("the batch holds %d edits, want the workshop, loop and mirror groups: %+v", len(b.Edits), b.Edits)
	}
	// A topic that is a group of a pending batch is no topic for a call of its own.
	if _, err := e.OrganizeTopic("workshop", TopicOrganize{TopicEdits: TopicEdits{Parent: strPtr("garden")}, ExpectedFingerprint: "x"}, groupExt, true, organizeNow); err == nil {
		t.Error("a call on a group that is not made yet was taken")
	}
}

// A batch that is rejected, or that turns stale, leaves no group behind and no parent set: its groups are made only
// when the whole batch confirms. Stale: a topic of the batch changed, the slug or the name of a group was taken
// meanwhile, the topic limit was reached, a cycle closed through a group, or a topic of the batch was forgotten away.
func TestTopicOrganizeNewGroupRejectedOrStaleMakesNothing(t *testing.T) {
	setup := func(t *testing.T) (*Engine, TopicBatchID) {
		e := groupFixture(t)
		shedFixture(t, e, "yard")
		batch := makeGroup(t, e, "workshop", groupCall("Workshop", "Tools", "yard", pending), groupExt).Batch
		organize(t, e, "tools", TopicOrganize{TopicEdits: TopicEdits{Parent: strPtr("workshop")}, Pending: true, Batch: batch}, groupExt, true)
		organize(t, e, "compost", TopicOrganize{TopicEdits: TopicEdits{Parent: strPtr("workshop")}, Pending: true, Batch: batch}, groupExt, true)
		return e, batch
	}
	nothing := func(t *testing.T, e *Engine, workshop bool) {
		t.Helper()
		if (workshop && !topicExists(e, "workshop")) || (!workshop && (topicExists(e, "workshop") || pathExists(e.Store.path(KindTopic, "workshop")))) {
			t.Errorf("the group is there: %v, want %v", topicExists(e, "workshop"), workshop)
		}
		for _, slug := range []string{"tools", "compost"} {
			if p, _ := parentHeld(t, e, slug); p != "" && !workshop {
				t.Errorf("%s sits under %q", slug, p)
			}
		}
	}

	t.Run("rejected", func(t *testing.T) {
		e, batch := setup(t)
		if _, err := e.RejectTopicBatch("workshop", batch, organizeNow); err != nil { // by the group's own slug
			t.Fatal(err)
		}
		nothing(t, e, false)
		if got := batchState(t, e, batch); got != kbwire.TopicBatchRejected {
			t.Errorf("the batch is %s", got)
		}
		if _, err := e.ConfirmTopicBatch("tools", batch, organizeNow); err == nil {
			t.Error("a rejected batch was confirmed")
		}
		nothing(t, e, false)
	})

	stale := []struct {
		name   string
		change func(t *testing.T, e *Engine)
		group  TopicOpReason // what the group's own edit says; "" when it is another edit that stopped it
		other  string        // the edit that stopped it: topic and op, when it is not the group's
	}{
		{"a topic of the batch changed", func(t *testing.T, e *Engine) {
			if _, err := e.ApplyUser(KindTopic, "tools", UserUpdate{Parent: strPtr("garden")}); err != nil {
				t.Fatal(err)
			}
		}, TopicOpStale, ""},
		{"the slug was taken", func(t *testing.T, e *Engine) {
			putTopic(t, e, &Topic{Slug: "workshop", Name: "Made by the pipeline"}, topicFile{})
		}, TopicOpSlugTaken, ""},
		{"a directory took the slug", func(t *testing.T, e *Engine) {
			if err := os.MkdirAll(e.Store.path(KindTopic, "workshop"), 0o700); err != nil {
				t.Fatal(err)
			}
		}, TopicOpSlugTaken, ""},
		{"the name was taken", func(t *testing.T, e *Engine) { putTopic(t, e, &Topic{Slug: "atelier", Name: "Workshop"}, topicFile{}) }, TopicOpNameTaken, ""},
		{"the limit was reached", func(t *testing.T, e *Engine) { fillTopics(t, e, maxTopics-len(e.Store.Topics())) }, TopicOpTooManyTopics, ""},
		{"a cycle closed through the group", func(t *testing.T, e *Engine) {
			// yard (outside the batch, so with no fingerprint to change) goes under tools, which the batch puts under a
			// group that sits under yard.
			if _, err := e.ApplyUser(KindTopic, "yard", UserUpdate{Parent: strPtr("tools")}); err != nil {
				t.Fatal(err)
			}
		}, "", "tools parent"},
		{"a topic of the batch was forgotten away", func(t *testing.T, e *Engine) {
			_ = e.Store.PutChat(&Chat{ID: "lark-1", Source: "lark", Connector: "lark", Kind: "group", Name: "chat one"})
			fill(t, e, "tools", topicFile{Next: 2, Points: []TopicPoint{{ID: "p1", Kind: "fact", Text: "x", Sources: []TopicSource{{Kind: KindChat, ID: "lark-1"}}}}})
			if _, err := e.ForgetSource("lark"); err != nil {
				t.Fatal(err)
			}
		}, TopicOpStale, ""},
	}
	for _, c := range stale {
		t.Run(c.name, func(t *testing.T) {
			e, batch := setup(t)
			c.change(t, e)
			topicsBefore := len(e.Store.Topics())
			parentsBefore := map[string]string{}
			for _, tp := range e.Store.Topics() {
				parentsBefore[tp.Slug] = tp.Parent
			}
			out, err := e.ConfirmTopicBatch("workshop", batch, organizeNow.Add(time.Hour))
			if err != nil {
				t.Fatal(err)
			}
			if !out.Stale {
				t.Fatalf("the confirmation went through: %v", out.Ops)
			}
			if c.group != "" {
				if r := opOf(t, out, "workshop", TopicOpNewGroup); r.Outcome != TopicOpDropped || r.Reason != c.group {
					t.Errorf("the group's edit: %+v, want dropped %s", r, c.group)
				}
			}
			if c.other != "" {
				var topic, op, _ = strings.Cut(c.other, " ")
				if r := opOf(t, out, topic, TopicOpKind(op)); r.Outcome != TopicOpDropped || r.Reason != TopicOpParentCycle {
					t.Errorf("the edit that closed a cycle: %+v", r)
				}
			}
			for _, tp := range e.Store.Topics() {
				if parentsBefore[tp.Slug] != tp.Parent {
					t.Errorf("%s moved to %q: half a batch was written", tp.Slug, tp.Parent)
				}
			}
			if len(e.Store.Topics()) != topicsBefore {
				t.Errorf("%d topics, %d before: a group was made", len(e.Store.Topics()), topicsBefore)
			}
			if tp, ok := e.Store.Topic("workshop"); ok && heldBy(&tp.Tagging, groupField) != "" {
				t.Error("a group was made")
			}
			if got := batchState(t, e, batch); got != kbwire.TopicBatchStale {
				t.Errorf("the batch is %s", got)
			}
			if _, err := e.ConfirmTopicBatch("workshop", batch, organizeNow.Add(2*time.Hour)); err == nil {
				t.Error("a stale batch was confirmed")
			}
			if _, err := e.RejectTopicBatch("workshop", batch, organizeNow.Add(2*time.Hour)); err != nil { // the user can still say no
				t.Errorf("rejecting a stale batch: %v", err)
			}
		})
	}
}

// stopGroupConfirm leaves pending batch id as ConfirmTopicBatch leaves it when the process stops: recorded applying
// with the whole plan, the groups made when made, and the first n parents set as the user's.
func stopGroupConfirm(t *testing.T, e *Engine, id TopicBatchID, made bool, n int) {
	t.Helper()
	s := e.Store
	s.applyMu.Lock()
	defer s.applyMu.Unlock()
	s.topicMu.Lock()
	defer s.topicMu.Unlock()
	l, _, err := s.readOrganize()
	if err != nil {
		t.Fatal(err)
	}
	b := l.find(id)
	if b == nil || b.State != kbwire.TopicBatchPending {
		t.Fatalf("no pending batch %s", id)
	}
	call := organizeCall{writer: UserWriter, now: organizeNow}
	type step struct {
		t    *Topic
		to   *string
		made bool
	}
	var steps []step
	var plan []topicUndo
	groups := map[string]*Topic{}
	for _, ed := range b.Edits {
		if ed.NewGroup != nil {
			groups[ed.Topic] = groupTopic(ed.Topic, cleanGroup(*ed.NewGroup), organizeNow, call)
		}
	}
	for i, ed := range b.Edits {
		tp := groups[ed.Topic]
		if tp == nil {
			tp, _ = s.Topic(ed.Topic)
		}
		f, _ := s.topicFile(ed.Topic)
		if ed.Parent != nil && groups[*ed.Parent] != nil {
			b.Edits[i].ParentCreated = groups[*ed.Parent].Created.UTC()
		}
		u := e.organizePlan(tp, f, f.Points, ed.Parent, call)
		u.Group = ed.NewGroup != nil
		steps, plan = append(steps, step{tp, ed.Parent, u.Group}), append(plan, u)
	}
	b.Inflight = &organizeInflight{Resume: kbwire.TopicBatchPending, Edits: len(b.Edits), Undo: len(b.Undo), Applier: b.Applier, Decided: b.Decided}
	b.State, b.Decided, b.Applier, b.Undo = kbwire.TopicBatchApplying, organizeNow, UserWriter, append(b.Undo, plan...)
	if err := s.writeOrganize(l, organizeNow); err != nil {
		t.Fatal(err)
	}
	if made {
		for _, st := range steps {
			if st.made {
				if err := e.createGroup(st.t, call); err != nil {
					t.Fatal(err)
				}
			}
		}
	}
	for _, st := range steps[:n] {
		if err := e.writeOrganized(st.t, topicFile{}, nil, st.to, call); err != nil {
			t.Fatal(err)
		}
	}
}

// A write a stop left is settled by the next organizing call, with groups in it: the user's confirmation is finished
// (a group not made yet is made, one made counts, a parent that names the group is set), any other write is put back
// (a group made is taken away, and a directory half made of one).
func TestTopicOrganizeNewGroupStoppedWrites(t *testing.T) {
	pending := func(t *testing.T) (*Engine, TopicBatchID) {
		e := groupFixture(t)
		batch := makeGroup(t, e, "workshop", groupCall("Workshop", "Tools", "", func(o *TopicOrganize) { o.Pending = true }), groupExt).Batch
		makeGroup(t, e, "outdoors", groupCall("Outdoors", "", "workshop", func(o *TopicOrganize) { o.Pending, o.Batch = true, batch }), groupExt)
		organize(t, e, "tools", TopicOrganize{TopicEdits: TopicEdits{Parent: strPtr("outdoors")}, Pending: true, Batch: batch}, groupExt, true)
		return e, batch
	}
	finished := func(t *testing.T, e *Engine, batch TopicBatchID) {
		t.Helper()
		anyCall(t, e)
		for slug, parent := range map[string]string{"outdoors": "workshop", "tools": "outdoors"} {
			if p, h := parentHeld(t, e, slug); p != parent || h != UserWriter {
				t.Errorf("%s: parent %q held by %q, want %q by the user", slug, p, h, parent)
			}
		}
		for _, slug := range []string{"workshop", "outdoors"} {
			if g, ok := e.Store.Topic(slug); !ok || heldBy(&g.Tagging, groupField) != UserWriter || !g.Created.Equal(organizeNow) {
				t.Errorf("group %s: %+v %v", slug, g, ok)
			}
		}
		if got := batchState(t, e, batch); got != kbwire.TopicBatchApplied {
			t.Errorf("the batch is %s", got)
		}
		// It can be undone whole.
		if _, err := e.UndoTopicBatch("workshop", batch, UserWriter, organizeNow.Add(time.Hour)); err != nil {
			t.Fatal(err)
		}
		if topicExists(e, "workshop") || topicExists(e, "outdoors") {
			t.Error("the groups are still there after the undo")
		}
	}
	t.Run("a confirmation stopped before the groups were made", func(t *testing.T) {
		e, batch := pending(t)
		stopGroupConfirm(t, e, batch, false, 0)
		if topicExists(e, "workshop") || batchState(t, e, batch) != kbwire.TopicBatchApplying {
			t.Fatalf("after the stop: workshop %v, batch %s", topicExists(e, "workshop"), batchState(t, e, batch))
		}
		finished(t, e, batch)
	})
	t.Run("a confirmation stopped after the groups and one parent", func(t *testing.T) {
		e, batch := pending(t)
		stopGroupConfirm(t, e, batch, true, 2)
		if !topicExists(e, "outdoors") {
			t.Fatal("the stop left no group")
		}
		finished(t, e, batch)
	})
	t.Run("a confirmation stopped half way through a group", func(t *testing.T) {
		e, batch := pending(t)
		stopGroupConfirm(t, e, batch, false, 0)
		// points.json and summary.md of the first group are written, its meta.json not.
		dir := e.Store.path(KindTopic, "workshop")
		if err := os.MkdirAll(dir, 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(dir+"/points.json", []byte(`{"next":0,"points":[]}`), 0o600); err != nil {
			t.Fatal(err)
		}
		finished(t, e, batch)
	})
	t.Run("the slug was taken since", func(t *testing.T) {
		e, batch := pending(t)
		var logged []string
		e.Logf = func(f string, a ...any) { logged = append(logged, fmt.Sprintf(f, a...)) }
		stopGroupConfirm(t, e, batch, false, 0)
		putTopic(t, e, &Topic{Slug: "workshop", Name: "Made by the pipeline", Created: organizeNow.Add(time.Hour)}, topicFile{})
		anyCall(t, e)
		if g, _ := e.Store.Topic("workshop"); g.Name != "Made by the pipeline" || heldBy(&g.Tagging, groupField) != "" {
			t.Errorf("the topic that took the slug was touched: %+v", g)
		}
		if p, _ := parentHeld(t, e, "outdoors"); p != "" {
			t.Errorf("outdoors was put under the topic that took the slug: %q", p)
		}
		if !topicExists(e, "outdoors") {
			t.Error("the group that was free was not made")
		}
		if p, _ := parentHeld(t, e, "tools"); p != "outdoors" {
			t.Errorf("tools under %q, want outdoors", p)
		}
		for _, want := range []string{"left group workshop: another topic has its slug since", "workshop was made again since"} {
			if !slices.ContainsFunc(logged, func(s string) bool { return strings.Contains(s, want) }) {
				t.Errorf("not logged: %q in %q", want, logged)
			}
		}
	})

	// A write that is not the user's is put back, the group with it.
	direct := func(t *testing.T) (*Engine, TopicBatchID) {
		e := groupFixture(t)
		res := makeGroup(t, e, "workshop", groupCall("Workshop", "Tools", "garden"), groupExt)
		e.Store.topicMu.Lock()
		l, _, err := e.Store.readOrganize()
		if err != nil {
			e.Store.topicMu.Unlock()
			t.Fatal(err)
		}
		b := l.find(res.Batch)
		b.State, b.Inflight = kbwire.TopicBatchApplying, &organizeInflight{}
		if err := e.Store.writeOrganize(l, organizeNow); err != nil {
			e.Store.topicMu.Unlock()
			t.Fatal(err)
		}
		e.Store.topicMu.Unlock()
		return e, res.Batch
	}
	gone := func(t *testing.T, e *Engine, batch TopicBatchID) {
		t.Helper()
		anyCall(t, e)
		if topicExists(e, "workshop") || pathExists(e.Store.path(KindTopic, "workshop")) {
			t.Error("the group of a write that was put back is still there")
		}
		all, _ := e.AllTopicBatches()
		if slices.ContainsFunc(all, func(b TopicBatch) bool { return b.ID == batch }) {
			t.Errorf("the batch of the write put back is still there: %+v", all)
		}
	}
	t.Run("a write stopped after the group was made", func(t *testing.T) {
		e, batch := direct(t)
		gone(t, e, batch)
	})
	t.Run("a write stopped before the group was made", func(t *testing.T) {
		e, batch := direct(t)
		if err := os.RemoveAll(e.Store.path(KindTopic, "workshop")); err != nil {
			t.Fatal(err)
		}
		gone(t, e, batch)
	})
	t.Run("a write stopped half way through the group", func(t *testing.T) {
		e, batch := direct(t)
		if err := os.Remove(e.Store.path(KindTopic, "workshop", "meta.json")); err != nil {
			t.Fatal(err)
		}
		gone(t, e, batch)
	})
	t.Run("a write stopped, and a topic put under the group since", func(t *testing.T) {
		e, batch := direct(t)
		if _, err := e.ApplyUser(KindTopic, "tools", UserUpdate{Parent: strPtr("workshop")}); err != nil {
			t.Fatal(err)
		}
		anyCall(t, e)
		if g, ok := e.Store.Topic("workshop"); !ok || g.Name != "Workshop" {
			t.Fatalf("the group a topic sits under was taken away: %+v %v", g, ok)
		}
		if p, _ := parentHeld(t, e, "tools"); p != "workshop" {
			t.Errorf("tools sits under %q", p)
		}
		all, _ := e.AllTopicBatches()
		if slices.ContainsFunc(all, func(b TopicBatch) bool { return b.ID == batch }) {
			t.Errorf("the batch of the write put back is still there")
		}
	})
}

// Calls at once that make the same group: one makes it, the others are told the slug is taken, and no batch of a dropped
// call is left. Run under -race.
func TestTopicOrganizeNewGroupConcurrent(t *testing.T) {
	e := groupFixture(t)
	const n = 8
	var wg sync.WaitGroup
	results := make([]TopicOrganizeResult, n)
	for i := range n {
		wg.Add(1)
		go func() {
			defer wg.Done()
			res, err := e.OrganizeTopic("workshop", groupCall(fmt.Sprintf("Workshop %d", i), "", ""), ExtensionWriter(fmt.Sprintf("curator-%d", i)), true, organizeNow)
			if err != nil {
				t.Errorf("call %d: %v", i, err)
			}
			results[i] = res
		}()
	}
	wg.Wait()
	made, taken := 0, 0
	for _, res := range results {
		switch r := res.Ops[0]; {
		case r.Outcome == TopicOpApplied:
			made++
		case r.Outcome == TopicOpDropped && r.Reason == TopicOpSlugTaken:
			taken++
		default:
			t.Errorf("an outcome: %+v", r)
		}
	}
	if made != 1 || taken != n-1 {
		t.Errorf("%d made it, %d were told the slug is taken", made, taken)
	}
	if all, _ := e.AllTopicBatches(); len(all) != 1 || all[0].State != kbwire.TopicBatchApplied {
		t.Errorf("batches: %+v", all)
	}
}
