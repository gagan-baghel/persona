package kb

import (
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/kbwire"
)

// Organizing topics (topic_organize.go): the edits a pass makes, each checked on its own, refused whole when the topic
// changed since the fingerprint read, kept in batches the user confirms or rejects and that an undo puts back.

var organizeNow = time.Date(2026, 3, 2, 10, 0, 0, 0, time.UTC)

// organizeFixture: a group (garden) with no points, a topic under it (beds) with six points in three subtopics, and a
// spare topic (compost).
func organizeFixture(t *testing.T) *Engine {
	t.Helper()
	e := testEngine(t, nil)
	putTopic(t, e, &Topic{Slug: "garden", Name: "Garden"}, topicFile{})
	putTopic(t, e, &Topic{Slug: "compost", Name: "Compost", Dirty: true}, topicFile{})
	putTopic(t, e, &Topic{Slug: "beds", Name: "Beds"}, topicFile{Next: 7, Points: []TopicPoint{
		{ID: "p1", Path: []string{"Soil", "Drainage"}, Kind: "fact", Text: "Raised beds drain well"},
		{ID: "p2", Path: []string{"Soil", "Drainage"}, Kind: "fact", Text: "Clay holds water"},
		{ID: "p3", Path: []string{"Soil", "Mixing"}, Kind: "practice", Text: "Mix in compost each spring"},
		{ID: "p4", Path: []string{"Watering"}, Kind: "practice", Text: "Water deeply, not often"},
		{ID: "p5", Kind: "concept", Text: "Beds are raised for warmth"},
		{ID: "p6", Path: []string{"Soil"}, Kind: "fact", Text: "Soil is tested yearly"},
	}})
	if _, err := e.ApplyUser(KindTopic, "beds", UserUpdate{Parent: strPtr("garden")}); err != nil {
		t.Fatal(err)
	}
	return e
}

func strPtr(s string) *string { return &s }

// fingerprintNow is the topic's fingerprint as kb.get shows it.
func fingerprintNow(t *testing.T, e *Engine, slug string) string {
	t.Helper()
	d, err := e.Get(KindTopic, slug, 0)
	if err != nil {
		t.Fatal(err)
	}
	return d.Fingerprint
}

// organize runs one call against the topic, with before read from the store, as a pass does.
func organize(t *testing.T, e *Engine, slug string, o TopicOrganize, writer string, lock bool) TopicOrganizeResult {
	t.Helper()
	if o.ExpectedFingerprint == "" {
		if d, err := e.Get(KindTopic, slug, 0); err == nil {
			o.ExpectedFingerprint = d.Fingerprint
		}
	}
	res, err := e.OrganizeTopic(slug, o, writer, lock, organizeNow)
	if err != nil {
		t.Fatalf("organize %s: %v", slug, err)
	}
	return res
}

func pointPaths(t *testing.T, e *Engine, slug string) map[string]string {
	t.Helper()
	out := map[string]string{}
	for _, p := range e.Store.TopicPoints(slug) {
		out[p.ID] = strings.Join(p.Path, "/")
	}
	return out
}

func outcomes(res TopicOrganizeResult) []string {
	var out []string
	for _, r := range res.Ops {
		out = append(out, fmt.Sprintf("%s[%d] %s", r.Op, r.Index, r.Outcome))
	}
	return out
}

func outcomeOf(t *testing.T, res TopicOrganizeResult, op TopicOpKind, index int) TopicOpResult {
	t.Helper()
	for _, r := range res.Ops {
		if r.Op == op && r.Index == index {
			return r
		}
	}
	t.Fatalf("no outcome for %s[%d] in %v", op, index, outcomes(res))
	return TopicOpResult{}
}

// A move files the points under a subtopic that exists or a new one, and a dry run answers the same without writing.
func TestTopicOrganizeMovePointsAndDryRun(t *testing.T) {
	e := organizeFixture(t)
	dry := organize(t, e, "beds", TopicOrganize{TopicEdits: TopicEdits{
		MovePoints: []TopicMove{{IDs: []TopicPointID{"p1", "p2"}, To: []string{"Soil", "Drainage", "Raised"}}},
	}, DryRun: true}, ExtensionWriter("curator"), true)
	if r := outcomeOf(t, dry, kbwire.TopicOpMovePoints, 0); r.Outcome != TopicOpApplied {
		t.Fatalf("dry run: %v (detail %q)", r.Outcome, r.Detail)
	}
	if got := pointPaths(t, e, "beds")["p1"]; got != "Soil/Drainage" {
		t.Fatalf("a dry run moved a point: p1 at %q", got)
	}
	if dry.Batch != "" {
		t.Errorf("a dry run made a batch: %s", dry.Batch)
	}
	res := organize(t, e, "beds", TopicOrganize{TopicEdits: TopicEdits{
		MovePoints: []TopicMove{{IDs: []TopicPointID{"p1", "p2"}, To: []string{"Soil", "Drainage", "Raised"}}},
	}, Why: "raised beds drain"}, ExtensionWriter("curator"), true)
	if res.Batch == "" {
		t.Fatal("no batch for an applied call")
	}
	if got := pointPaths(t, e, "beds"); got["p1"] != "Soil/Drainage/Raised" || got["p2"] != "Soil/Drainage/Raised" || got["p3"] != "Soil/Mixing" {
		t.Fatalf("paths after the move: %v", got)
	}
	// The fingerprint a call gets back applies to the topic as it now is.
	again := organize(t, e, "beds", TopicOrganize{TopicEdits: TopicEdits{
		MovePoints: []TopicMove{{IDs: []TopicPointID{"p4"}, To: []string{}}},
	}, ExpectedFingerprint: res.Fingerprint}, ExtensionWriter("curator"), true)
	if again.Stale {
		t.Fatalf("the fingerprint an applied call answered with was stale: %v", again.Ops)
	}
	if got := pointPaths(t, e, "beds"); got["p4"] != "" {
		t.Fatalf("p4 at %q, want the topic itself", got)
	}
}

// Every check on a move drops that one edit with its reason and leaves the others alone.
func TestTopicOrganizeMovePointChecks(t *testing.T) {
	e := organizeFixture(t)
	res := organize(t, e, "beds", TopicOrganize{TopicEdits: TopicEdits{MovePoints: []TopicMove{
		{IDs: []TopicPointID{"p1", "(leaderboard release, 22 points)"}, To: []string{"Soil"}}, // a placeholder, as a child agent once answered
		{IDs: []TopicPointID{"p2"}, To: []string{"Soil", ""}},
		{IDs: []TopicPointID{"p3"}, To: []string{strings.Repeat("x", topicPathRunes+1)}},
		{IDs: []TopicPointID{}, To: []string{"Soil"}},
		{IDs: []TopicPointID{"p4"}, To: []string{"Watering"}}, // already there
		{IDs: []TopicPointID{"p5"}, To: []string{"Soil"}},
	}}}, ExtensionWriter("curator"), true)
	for i, want := range []struct {
		outcome TopicOpOutcome
		reason  TopicOpReason
	}{
		{TopicOpDropped, TopicOpPointNotFound},
		{TopicOpDropped, TopicOpBadPath},
		{TopicOpDropped, TopicOpBadPath},
		{TopicOpDropped, TopicOpPointNotFound},
		{TopicOpDropped, TopicOpNoChange},
		{TopicOpApplied, ""},
	} {
		if r := outcomeOf(t, res, kbwire.TopicOpMovePoints, i); r.Outcome != want.outcome || r.Reason != want.reason {
			t.Errorf("move %d: %s %q, want %s %q", i, r.Outcome, r.Reason, want.outcome, want.reason)
		}
	}
	if !strings.Contains(outcomeOf(t, res, kbwire.TopicOpMovePoints, 0).Detail, "(leaderboard release, 22 points)") {
		t.Errorf("a dropped edit should name the ids it does not have: %q", outcomeOf(t, res, kbwire.TopicOpMovePoints, 0).Detail)
	}
	got := pointPaths(t, e, "beds")
	if got["p1"] != "Soil/Drainage" || got["p2"] != "Soil/Drainage" || got["p3"] != "Soil/Mixing" || got["p4"] != "Watering" {
		t.Errorf("a dropped edit moved points: %v", got)
	}
	if got["p5"] != "Soil" { // the applied one did move it
		t.Errorf("p5 at %q, want Soil", got["p5"])
	}
	// Points are the same points: count, ids, kinds and texts unchanged.
	f := topicFileOf(t, e, "beds")
	if len(f.Points) != 6 {
		t.Fatalf("%d points, want 6", len(f.Points))
	}
}

// A rename moves the whole subtree to the new name and says when the name was already there; a rename of nothing or
// to the same name is dropped.
func TestTopicOrganizeRenamePath(t *testing.T) {
	e := organizeFixture(t)
	res := organize(t, e, "beds", TopicOrganize{TopicEdits: TopicEdits{RenamePath: []TopicRename{
		{Path: []string{"Soil", "Drainage"}, Name: "Draining"},
		{Path: []string{"Gone"}, Name: "Nowhere"},
		{Path: []string{"Soil"}, Name: "Soil"},
		{Path: []string{"Watering"}, Name: ""},
	}}}, ExtensionWriter("curator"), true)
	for i, want := range []TopicOpOutcome{TopicOpApplied, TopicOpDropped, TopicOpDropped, TopicOpDropped} {
		if r := outcomeOf(t, res, kbwire.TopicOpRenamePath, i); r.Outcome != want {
			t.Errorf("rename %d: %s %q %q, want %s", i, r.Outcome, r.Reason, r.Detail, want)
		}
	}
	if r := outcomeOf(t, res, kbwire.TopicOpRenamePath, 1); r.Reason != TopicOpPathNotFound {
		t.Errorf("rename of nothing: %q", r.Reason)
	}
	got := pointPaths(t, e, "beds")
	if got["p1"] != "Soil/Draining" || got["p2"] != "Soil/Draining" || got["p3"] != "Soil/Mixing" {
		t.Fatalf("after the rename: %v", got)
	}
	// Renaming onto a sibling's name joins them, and the answer says so.
	res = organize(t, e, "beds", TopicOrganize{TopicEdits: TopicEdits{RenamePath: []TopicRename{
		{Path: []string{"Soil", "Mixing"}, Name: "Draining"},
	}}}, ExtensionWriter("curator"), true)
	if r := outcomeOf(t, res, kbwire.TopicOpRenamePath, 0); r.Outcome != TopicOpApplied || !strings.Contains(r.Detail, "joined") {
		t.Fatalf("rename onto a sibling: %s %q", r.Outcome, r.Detail)
	}
	if got := pointPaths(t, e, "beds"); got["p3"] != "Soil/Draining" {
		t.Fatalf("p3 at %q", got)
	}
}

// A fold moves a subtopic's points up one level, the topic's own points when the path is its own; nothing there is
// dropped.
func TestTopicOrganizeFoldPath(t *testing.T) {
	e := organizeFixture(t)
	res := organize(t, e, "beds", TopicOrganize{TopicEdits: TopicEdits{FoldPath: []TopicFold{
		{Path: []string{"Soil", "Drainage"}},
		{Path: []string{"Gone"}},
		{Path: []string{}},
	}}}, ExtensionWriter("curator"), true)
	for i, want := range []TopicOpOutcome{TopicOpApplied, TopicOpDropped, TopicOpDropped} {
		if r := outcomeOf(t, res, kbwire.TopicOpFoldPath, i); r.Outcome != want {
			t.Errorf("fold %d: %s %q, want %s", i, r.Outcome, r.Reason, want)
		}
	}
	if r := outcomeOf(t, res, kbwire.TopicOpFoldPath, 0); r.Detail != "2 points up one level" {
		t.Errorf("fold detail: %q", r.Detail)
	}
	got := pointPaths(t, e, "beds")
	if got["p1"] != "Soil" || got["p2"] != "Soil" || got["p6"] != "Soil" {
		t.Fatalf("after the fold: %v", got)
	}
	if n := len(topicFileOf(t, e, "beds").Points); n != 6 {
		t.Fatalf("%d points after a fold, want 6", n)
	}
}

// The parent: a topic set under another, never itself or below it; a parent the user holds is not changed by a pass,
// and an extension that sets one holds it.
func TestTopicOrganizeParentChecks(t *testing.T) {
	e := organizeFixture(t)
	// The user holds beds' parent (the fixture set it), so a pass may not change it.
	res := organize(t, e, "beds", TopicOrganize{TopicEdits: TopicEdits{Parent: strPtr("")}}, ExtensionWriter("curator"), true)
	if r := outcomeOf(t, res, TopicOpParent, 0); r.Outcome != TopicOpDropped || r.Reason != TopicOpHeld || r.Detail != UserWriter {
		t.Fatalf("a held parent: %s %q %q", r.Outcome, r.Reason, r.Detail)
	}
	// Compost's parent is free: a pass sets it and holds it.
	res = organize(t, e, "compost", TopicOrganize{TopicEdits: TopicEdits{Parent: strPtr("garden")}}, ExtensionWriter("curator"), true)
	if r := outcomeOf(t, res, TopicOpParent, 0); r.Outcome != TopicOpApplied {
		t.Fatalf("a free parent: %s %q", r.Outcome, r.Reason)
	}
	if t2, _ := e.Store.Topic("compost"); t2.Parent != "garden" || heldBy(&t2.Tagging, "parent") != ExtensionWriter("curator") {
		t.Fatalf("compost: parent %q held %q", t2.Parent, heldBy(&t2.Tagging, "parent"))
	}
	// Another pass does not take it over; the same one may change it.
	res = organize(t, e, "compost", TopicOrganize{TopicEdits: TopicEdits{Parent: strPtr("")}}, ExtensionWriter("other"), true)
	if r := outcomeOf(t, res, TopicOpParent, 0); r.Reason != TopicOpHeld {
		t.Errorf("another extension's write: %s %q", r.Outcome, r.Reason)
	}
	res = organize(t, e, "compost", TopicOrganize{TopicEdits: TopicEdits{Parent: strPtr("")}}, ExtensionWriter("curator"), true)
	if r := outcomeOf(t, res, TopicOpParent, 0); r.Outcome != TopicOpApplied {
		t.Errorf("the holder's own write: %s %q", r.Outcome, r.Reason)
	}
	// The pipeline does not take over an extension's parent either; on a free one it writes and holds nothing.
	res = organize(t, e, "compost", TopicOrganize{TopicEdits: TopicEdits{Parent: strPtr("garden")}}, PipelineWriter, false)
	if r := outcomeOf(t, res, TopicOpParent, 0); r.Reason != TopicOpHeld {
		t.Errorf("the pipeline over an extension's parent: %s %q", r.Outcome, r.Reason)
	}
	putTopic(t, e, &Topic{Slug: "shed", Name: "Shed"}, topicFile{})
	res = organize(t, e, "shed", TopicOrganize{TopicEdits: TopicEdits{Parent: strPtr("garden")}}, PipelineWriter, false)
	if r := outcomeOf(t, res, TopicOpParent, 0); r.Outcome != TopicOpApplied {
		t.Errorf("the pipeline's free parent: %s %q", r.Outcome, r.Reason)
	}
	if t2, _ := e.Store.Topic("shed"); heldBy(&t2.Tagging, "parent") != "" {
		t.Errorf("the pipeline held a parent: %q", heldBy(&t2.Tagging, "parent"))
	}
	// Its own parent, a cycle, nothing there, and no change at all.
	res = organize(t, e, "compost", TopicOrganize{TopicEdits: TopicEdits{Parent: strPtr("compost")}}, PipelineWriter, false)
	if r := outcomeOf(t, res, TopicOpParent, 0); r.Reason != TopicOpParentSelf {
		t.Errorf("itself: %q", r.Reason)
	}
	res = organize(t, e, "garden", TopicOrganize{TopicEdits: TopicEdits{Parent: strPtr("beds")}}, PipelineWriter, false)
	if r := outcomeOf(t, res, TopicOpParent, 0); r.Reason != TopicOpParentCycle {
		t.Errorf("a cycle: %q", r.Reason)
	}
	res = organize(t, e, "compost", TopicOrganize{TopicEdits: TopicEdits{Parent: strPtr("nowhere")}}, ExtensionWriter("curator"), true)
	if r := outcomeOf(t, res, TopicOpParent, 0); r.Reason != TopicOpParentMissing {
		t.Errorf("nothing there: %q", r.Reason)
	}
	res = organize(t, e, "shed", TopicOrganize{TopicEdits: TopicEdits{Parent: strPtr("garden")}}, PipelineWriter, false)
	if r := outcomeOf(t, res, TopicOpParent, 0); r.Reason != TopicOpNoChange {
		t.Errorf("no change: %q", r.Reason)
	}
}

// The before fingerprint: edits made against a tree that changed since are refused whole, nothing written. This is the
// case from the trial: a daily pass's edits, made before a weekly pass rearranged the topic, would quietly rebuild a
// subtopic that was folded away, passing every other check.
func TestTopicOrganizeStaleFingerprint(t *testing.T) {
	e := organizeFixture(t)
	d, err := e.Get(KindTopic, "beds", 0)
	if err != nil {
		t.Fatal(err)
	}
	// The topic changes after the pass read it.
	if _, err := e.ApplyUser(KindTopic, "beds", UserUpdate{Note: "raised, two of them"}); err != nil {
		t.Fatal(err)
	}
	res := organize(t, e, "beds", TopicOrganize{TopicEdits: TopicEdits{
		Parent:     strPtr(""),
		MovePoints: []TopicMove{{IDs: []TopicPointID{"p1"}, To: []string{"Soil", "Drainage"}}},
		RenamePath: []TopicRename{{Path: []string{"Soil"}, Name: "Earth"}},
	}, ExpectedFingerprint: d.Fingerprint}, ExtensionWriter("curator"), true)
	if !res.Stale || res.Batch != "" {
		t.Fatalf("stale %v, batch %q", res.Stale, res.Batch)
	}
	if len(res.Ops) != 3 || slices.ContainsFunc(res.Ops, func(r TopicOpResult) bool { return r.Reason != TopicOpStale }) {
		t.Fatalf("a stale call's outcomes: %v", res.Ops)
	}
	if p, _ := topicParentOf(t, e, "beds"); p != "garden" {
		t.Errorf("a stale call changed the parent: %q", p)
	}
	if got := pointPaths(t, e, "beds")["p1"]; got != "Soil/Drainage" {
		t.Errorf("a stale call moved a point: %q", got)
	}
	if batches := e.TopicBatches("beds"); len(batches) != 0 {
		t.Errorf("a stale call made a batch: %v", batches)
	}
}

// An undo puts back the paths and the parent an applied batch changed; what changed again since stays as it is now.
func TestTopicOrganizeUndoBatch(t *testing.T) {
	e := organizeFixture(t)
	res := organize(t, e, "beds", TopicOrganize{
		TopicEdits: TopicEdits{
			Parent:     strPtr(""), // held by the user: dropped, so the undo has no parent to put back
			MovePoints: []TopicMove{{IDs: []TopicPointID{"p4"}, To: []string{"Watering", "Summer"}}},
			FoldPath:   []TopicFold{{Path: []string{"Soil", "Drainage"}}},
		},
		Why: "summer",
	}, ExtensionWriter("curator"), true)
	want := map[string]string{"p1": "Soil", "p2": "Soil", "p4": "Watering/Summer"}
	if got := pointPaths(t, e, "beds"); got["p1"] != want["p1"] || got["p4"] != want["p4"] {
		t.Fatalf("applied: %v", got)
	}
	undo, err := e.UndoTopicBatch("beds", res.Batch, ExtensionWriter("curator"), organizeNow.Add(time.Hour))
	if err != nil {
		t.Fatal(err)
	}
	if got := pointPaths(t, e, "beds"); got["p1"] != "Soil/Drainage" || got["p2"] != "Soil/Drainage" || got["p4"] != "Watering" {
		t.Fatalf("after the undo: %v", got)
	}
	if len(undo.Ops) == 0 || undo.Ops[0].Outcome != TopicOpUndone {
		t.Errorf("undo outcomes: %v", undo.Ops)
	}
	// Undone once: not again, and not by another writer.
	if _, err := e.UndoTopicBatch("beds", res.Batch, ExtensionWriter("curator"), organizeNow); err == nil {
		t.Error("a batch was undone twice")
	}
	if _, err := e.UndoTopicBatch("beds", res.Batch, ExtensionWriter("other"), organizeNow); err == nil {
		t.Error("another writer undid a batch")
	}
	// A point the curation moved again since is left where it is now.
	res2 := organize(t, e, "beds", TopicOrganize{TopicEdits: TopicEdits{
		MovePoints: []TopicMove{{IDs: []TopicPointID{"p3"}, To: []string{"Soil", "Deep"}}},
	}}, ExtensionWriter("curator"), true)
	organize(t, e, "beds", TopicOrganize{TopicEdits: TopicEdits{
		MovePoints: []TopicMove{{IDs: []TopicPointID{"p3"}, To: []string{"Soil", "Deeper"}}},
	}}, ExtensionWriter("curator"), true)
	undo, err = e.UndoTopicBatch("beds", res2.Batch, ExtensionWriter("curator"), organizeNow.Add(2*time.Hour))
	if err != nil {
		t.Fatal(err)
	}
	if got := pointPaths(t, e, "beds")["p3"]; got != "Soil/Deeper" {
		t.Fatalf("a later write was undone: p3 at %q", got)
	}
	if r := undo.Ops[0]; r.Outcome != TopicOpSkipped || r.Reason != TopicOpChanged {
		t.Errorf("undo of a changed point: %s %q", r.Outcome, r.Reason)
	}
}

// The user's first grouping: a pass keeps its edits pending, nothing written; the user confirms once and the parents
// it set are the user's (locked, no provenance), so a later pass can only propose a change to them.
func TestTopicOrganizePendingConfirmedByUser(t *testing.T) {
	e := organizeFixture(t)
	res := organize(t, e, "compost", TopicOrganize{TopicEdits: TopicEdits{Parent: strPtr("garden")}, Pending: true, Why: "the first grouping"}, ExtensionWriter("curator"), true)
	if r := outcomeOf(t, res, TopicOpParent, 0); r.Outcome != TopicOpPending {
		t.Fatalf("pending: %s %q", r.Outcome, r.Reason)
	}
	if t2, _ := e.Store.Topic("compost"); t2.Parent != "" {
		t.Fatalf("a pending edit was written: parent %q", t2.Parent)
	}
	batches := e.TopicBatches("compost")
	if len(batches) != 1 || batches[0].State != "pending" || batches[0].By != ExtensionWriter("curator") {
		t.Fatalf("pending batches: %+v", batches)
	}
	// Another call of the same batch on the same topic is refused: its edits were checked against the topic as it is.
	if _, err := e.OrganizeTopic("compost", TopicOrganize{TopicEdits: TopicEdits{MovePoints: []TopicMove{{IDs: []TopicPointID{"p1"}, To: []string{"x"}}}},
		ExpectedFingerprint: fingerprintNow(t, e, "compost"), Pending: true, Batch: batches[0].ID}, ExtensionWriter("curator"), true, organizeNow); err == nil {
		t.Error("a second pending call for one topic in one batch was taken")
	}
	// Only the user confirms, and only through a topic the batch names.
	if _, err := e.ConfirmTopicBatch("beds", batches[0].ID, organizeNow); err == nil {
		t.Error("a batch was confirmed through a topic it does not name")
	}
	out, err := e.ConfirmTopicBatch("compost", batches[0].ID, organizeNow)
	if err != nil {
		t.Fatal(err)
	}
	if r := outcomeOf(t, out, TopicOpParent, 0); r.Outcome != TopicOpApplied {
		t.Fatalf("confirmed: %v", out.Ops)
	}
	t2, _ := e.Store.Topic("compost")
	if t2.Parent != "garden" || !slices.Contains(t2.LockedFields, "parent") || heldBy(&t2.Tagging, "parent") != UserWriter {
		t.Fatalf("a confirmed parent: %q locked %v held %q", t2.Parent, t2.LockedFields, heldBy(&t2.Tagging, "parent"))
	}
	if len(t2.Provenance) != 0 {
		t.Errorf("a confirmed parent carries provenance: %v", t2.Provenance)
	}
	// A later pass reads it as the user's and cannot change it; it can propose it.
	res = organize(t, e, "compost", TopicOrganize{TopicEdits: TopicEdits{Parent: strPtr("")}}, ExtensionWriter("curator"), true)
	if r := outcomeOf(t, res, TopicOpParent, 0); r.Outcome != TopicOpDropped || r.Reason != TopicOpHeld {
		t.Errorf("a pass after the confirmation: %s %q", r.Outcome, r.Reason)
	}
	// The user can undo the confirmation.
	if _, err := e.UndoTopicBatch("compost", batches[0].ID, UserWriter, organizeNow.Add(time.Hour)); err != nil {
		t.Fatal(err)
	}
	if t3, _ := e.Store.Topic("compost"); t3.Parent != "" || slices.Contains(t3.LockedFields, "parent") {
		t.Errorf("after the undo: parent %q locked %v", t3.Parent, t3.LockedFields)
	}
}

// What makes a pending batch stale (issue 4 of the review): a parent edit only needs the topic's place in the tree
// unchanged (the same topic, parent and holder), so new points and a reworded one line do not stop it; an edit that
// moves points also needs the same points. A stale confirmation writes nothing, and a stale batch cannot be confirmed.
func TestTopicOrganizePendingGoesStale(t *testing.T) {
	e := organizeFixture(t)
	addPoint := func(slug string) {
		t.Helper()
		e.Store.topicMu.Lock()
		defer e.Store.topicMu.Unlock()
		f, _ := e.Store.topicFile(slug)
		tp, _ := e.Store.Topic(slug)
		f.Points = append(f.Points, TopicPoint{ID: fmt.Sprintf("p%d", len(f.Points)+10), Kind: "fact", Text: "Turned weekly"})
		tp.Note = "reworded by the merge"
		if err := e.Store.writeTopic(tp, f, organizeNow); err != nil {
			t.Fatal(err)
		}
	}
	// A parent edit survives new points and a new one line.
	parentOnly := organize(t, e, "compost", TopicOrganize{TopicEdits: TopicEdits{Parent: strPtr("garden")}, Pending: true}, ExtensionWriter("curator"), true)
	addPoint("compost")
	out, err := e.ConfirmTopicBatch("compost", parentOnly.Batch, organizeNow)
	if err != nil || out.Stale {
		t.Fatalf("a parent edit after new points: stale %v, %v %v", out.Stale, err, out.Ops)
	}
	if tp, _ := e.Store.Topic("compost"); tp.Parent != "garden" {
		t.Fatalf("the confirmed parent: %q", tp.Parent)
	}
	// An edit that moves points does not survive them.
	moves := organize(t, e, "beds", TopicOrganize{TopicEdits: TopicEdits{MovePoints: []TopicMove{{IDs: []TopicPointID{"p4"}, To: []string{"Soil"}}}}, Pending: true}, ExtensionWriter("curator"), true)
	addPoint("beds")
	out, err = e.ConfirmTopicBatch("beds", moves.Batch, organizeNow)
	if err != nil || !out.Stale || out.Ops[0].Reason != TopicOpStale || out.Ops[0].Detail != "changed since" {
		t.Fatalf("a move after new points: %+v %v", out, err)
	}
	if got := pointPaths(t, e, "beds")["p4"]; got != "Watering" {
		t.Errorf("a stale confirmation moved a point: %q", got)
	}
	if b := e.TopicBatches("beds"); len(b) != 1 || b[0].State != "stale" {
		t.Errorf("the batch after a stale confirmation: %+v", b)
	}
	if _, err := e.ConfirmTopicBatch("beds", moves.Batch, organizeNow); err == nil {
		t.Error("a stale batch was confirmed")
	}
	// A parent edit does not survive its topic's place changing: another parent, another holder.
	shedFixture(t, e, "shed")
	moved := organize(t, e, "shed", TopicOrganize{TopicEdits: TopicEdits{Parent: strPtr("garden")}, Pending: true}, ExtensionWriter("curator"), true)
	if _, err := e.ApplyUser(KindTopic, "shed", UserUpdate{Parent: strPtr("compost")}); err != nil {
		t.Fatal(err)
	}
	if out, _ := e.ConfirmTopicBatch("shed", moved.Batch, organizeNow); !out.Stale {
		t.Errorf("a parent edit after the user moved the topic: %+v", out)
	}
	if tp, _ := e.Store.Topic("shed"); tp.Parent != "compost" {
		t.Errorf("the user's parent after a stale confirmation: %q", tp.Parent)
	}
}

// shedFixture adds an empty topic.
func shedFixture(t *testing.T, e *Engine, slug string) {
	t.Helper()
	putTopic(t, e, &Topic{Slug: slug, Name: "Topic " + slug}, topicFile{})
}

// The answer names only the thresholds a call added, before and after: a move that puts 31 points under one subtopic
// adds many_points; one that leaves the counts as they were adds nothing.
func TestTopicOrganizeHintsOnlyTheNew(t *testing.T) {
	e := testEngine(t, nil)
	var points []TopicPoint
	for i := 1; i <= hintDirectPoints+1; i++ {
		points = append(points, TopicPoint{ID: fmt.Sprintf("p%d", i), Path: []string{"Root"}, Kind: "fact", Text: fmt.Sprintf("Fact %d", i)})
	}
	points = append(points, TopicPoint{ID: "p32", Path: []string{"Root", "Small"}, Kind: "fact", Text: "One"})
	for i := 1; i <= hintSmallTopicSize; i++ { // 20+ points make a one-point subtopic small
		points = append(points, TopicPoint{ID: fmt.Sprintf("q%d", i), Kind: "fact", Text: fmt.Sprintf("More %d", i)})
	}
	putTopic(t, e, &Topic{Slug: "garden", Name: "Garden"}, topicFile{Next: len(points) + 1, Points: points})
	res := organize(t, e, "garden", TopicOrganize{TopicEdits: TopicEdits{
		MovePoints: []TopicMove{{IDs: []TopicPointID{"p32"}, To: []string{"Root"}}}, // folds the small subtopic away
	}, DryRun: true}, ExtensionWriter("curator"), true)
	for _, h := range res.Hints {
		if h.Code == "small_subtopic" || h.Code == "many_points" && len(h.Path) == 1 {
			t.Errorf("a dry run reported a threshold it did not add: %+v", h)
		}
	}
	res = organize(t, e, "garden", TopicOrganize{TopicEdits: TopicEdits{
		MovePoints: []TopicMove{{IDs: []TopicPointID{"p1"}, To: []string{"Root", "Deep", "Deeper", "Deepest"}}},
	}, DryRun: true}, ExtensionWriter("curator"), true)
	if !slices.ContainsFunc(res.Hints, func(h TopicHint) bool { return h.Code == "deep_subtopic" && len(h.Path) == 4 }) {
		t.Errorf("a four-level subtopic is not reported: %+v", res.Hints)
	}
}

// An organizing call that does not hold what it needs is refused as a whole, and nothing is written.
func TestTopicOrganizeRefusals(t *testing.T) {
	e := organizeFixture(t)
	d, _ := e.Get(KindTopic, "beds", 0)
	for _, c := range []struct {
		what   string
		topic  string
		o      TopicOrganize
		writer string
	}{
		{"no expected_fingerprint", "beds", TopicOrganize{TopicEdits: TopicEdits{Parent: strPtr("")}}, ExtensionWriter("curator")},
		{"no edits", "beds", TopicOrganize{ExpectedFingerprint: d.Fingerprint}, ExtensionWriter("curator")},
		{"a batch action with edits", "beds", TopicOrganize{TopicEdits: TopicEdits{Parent: strPtr("")}, ConfirmBatch: "b1", ExpectedFingerprint: d.Fingerprint}, ExtensionWriter("curator")},
		{"the user's edits", "beds", TopicOrganize{TopicEdits: TopicEdits{Parent: strPtr("")}, ExpectedFingerprint: d.Fingerprint}, UserWriter},
		{"a topic not there", "nowhere", TopicOrganize{TopicEdits: TopicEdits{Parent: strPtr("")}, ExpectedFingerprint: d.Fingerprint}, ExtensionWriter("curator")},
	} {
		if _, err := e.OrganizeTopic(c.topic, c.o, c.writer, true, organizeNow); err == nil {
			t.Errorf("%s was taken", c.what)
		}
	}
	if p, _ := topicParentOf(t, e, "beds"); p != "garden" {
		t.Fatalf("a refused call changed the parent: %q", p)
	}
}

// An organizing write leaves the rest of the topic as it is: its name, note, aliases, tags and pinned facts.
func TestTopicOrganizeKeepsTheTopicFields(t *testing.T) {
	e := testEngine(t, nil)
	putTopic(t, e, &Topic{Slug: "garden", Name: "Garden", Note: "what grows", Aliases: []string{"Plot"},
		Tagging: Tagging{Importance: "P1", Relevance: 70, Tags: []string{"outdoors"}, Pinned: "Two beds", Locked: true}},
		topicFile{Next: 3, Points: []TopicPoint{{ID: "p1", Kind: "fact", Text: "One"}, {ID: "p2", Path: []string{"A"}, Kind: "fact", Text: "Two"}}})
	organize(t, e, "garden", TopicOrganize{TopicEdits: TopicEdits{
		Parent:     strPtr(""),
		MovePoints: []TopicMove{{IDs: []TopicPointID{"p1"}, To: []string{"B"}}},
	}}, ExtensionWriter("curator"), true)
	t2, ok := e.Store.Topic("garden")
	if !ok {
		t.Fatal("the topic is gone")
	}
	if t2.Name != "Garden" || t2.Note != "what grows" || !slices.Equal(t2.Aliases, []string{"Plot"}) ||
		t2.Importance != "P1" || t2.Relevance != 70 || !slices.Equal(t2.Tags, []string{"outdoors"}) || t2.Pinned != "Two beds" {
		t.Fatalf("the organizing write changed the topic's own fields: %+v", t2)
	}
	if t2.Parent != "" || len(t2.LockedFields) != 0 {
		t.Fatalf("parent %q, locked %v", t2.Parent, t2.LockedFields)
	}
	// The detail a pass reads carries the fingerprint and no batches.
	d, err := e.Get(KindTopic, "garden", 0)
	if err != nil || d.Fingerprint == "" {
		t.Fatalf("detail: %v %q", err, d.Fingerprint)
	}
	if len(d.Organizing) != 0 {
		t.Errorf("organizing on a detail without batches: %v", d.Organizing)
	}
}

// The rule no edit may break, held on its own: a lost point, an added one, or a point changed beyond its path is
// refused before anything is written.
func TestTopicOrganizeSamePointsGuard(t *testing.T) {
	before := []TopicPoint{{ID: "p1", Path: []string{"A"}, Kind: "fact", Text: "One"}, {ID: "p2", Kind: "fact", Text: "Two"}}
	moved := slices.Clone(before)
	moved[0].Path = []string{"B", "C"}
	if err := samePoints(before, moved); err != nil {
		t.Fatalf("a moved point: %v", err)
	}
	for what, after := range map[string][]TopicPoint{
		"a lost point":    before[:1],
		"an added point":  append(slices.Clone(before), TopicPoint{ID: "p3", Kind: "fact", Text: "Three"}),
		"a changed text":  {{ID: "p1", Path: []string{"A"}, Kind: "fact", Text: "Uno"}, before[1]},
		"a changed id":    {{ID: "p9", Path: []string{"A"}, Kind: "fact", Text: "One"}, before[1]},
		"a reordered set": {before[1], before[0]},
	} {
		if err := samePoints(before, after); err == nil {
			t.Errorf("%s passed the guard", what)
		}
	}
}

// Batches waiting for the user are bounded per writer: past maxPendingPerWriter a writer's pending call is refused
// until the user answers, while another writer's still goes through, and an applied call always does.
func TestTopicOrganizePendingBatchesAreBounded(t *testing.T) {
	e := organizeFixture(t)
	for i := range maxPendingPerWriter {
		slug := fmt.Sprintf("shed-%02d", i)
		putTopic(t, e, &Topic{Slug: slug, Name: "Shed " + slug}, topicFile{})
		organize(t, e, slug, TopicOrganize{TopicEdits: TopicEdits{Parent: strPtr("garden")}, Pending: true}, ExtensionWriter("curator"), true)
	}
	pending := TopicOrganize{TopicEdits: TopicEdits{Parent: strPtr("garden")}, Pending: true, ExpectedFingerprint: fingerprintNow(t, e, "compost")}
	if _, err := e.OrganizeTopic("compost", pending, ExtensionWriter("curator"), true, organizeNow); err == nil {
		t.Fatal("a pending batch past the writer's bound was kept")
	}
	if r := outcomeOf(t, organize(t, e, "compost", pending, ExtensionWriter("other"), true), TopicOpParent, 0); r.Outcome != TopicOpPending {
		t.Fatalf("another writer's pending call: %s %q", r.Outcome, r.Reason)
	}
	if r := outcomeOf(t, organize(t, e, "compost", TopicOrganize{TopicEdits: TopicEdits{Parent: strPtr("garden")}}, ExtensionWriter("curator"), true), TopicOpParent, 0); r.Outcome != TopicOpApplied {
		t.Fatalf("an applied call past the bound: %s %q", r.Outcome, r.Reason)
	}
}
