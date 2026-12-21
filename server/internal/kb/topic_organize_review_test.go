package kb

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/kbwire"
)

// The cases an independent review of the organizing interface found or found untested, each pinned.

func parentHeld(t *testing.T, e *Engine, slug string) (string, string) {
	t.Helper()
	tp, ok := e.Store.Topic(slug)
	if !ok {
		t.Fatalf("no topic %s", slug)
	}
	return tp.Parent, heldBy(&tp.Tagging, "parent")
}

// An undo does not put back a parent that is gone or that would close a cycle now: it names it and leaves the topic
// where it is.
func TestTopicOrganizeUndoChecksTheParent(t *testing.T) {
	e := organizeFixture(t)
	organize(t, e, "compost", TopicOrganize{TopicEdits: TopicEdits{Parent: strPtr("garden")}}, PipelineWriter, false)
	toTop := organize(t, e, "compost", TopicOrganize{TopicEdits: TopicEdits{Parent: strPtr("")}}, PipelineWriter, false)
	if _, err := e.ApplyUser(KindTopic, "garden", UserUpdate{Parent: strPtr("compost")}); err != nil {
		t.Fatal(err)
	}
	u, err := e.UndoTopicBatch("compost", toTop.Batch, UserWriter, organizeNow.Add(time.Hour))
	if err != nil {
		t.Fatal(err)
	}
	if o := outcomeOf(t, u, TopicOpParent, 0); o.Outcome != TopicOpSkipped || o.Reason != TopicOpParentCycle || o.Detail != "garden" {
		t.Fatalf("an undo that would close a cycle: %s %q %q", o.Outcome, o.Reason, o.Detail)
	}
	if c, _ := parentHeld(t, e, "compost"); c != "" {
		t.Fatalf("a cycle on disk: compost under %q, garden under compost", c)
	}
	// A parent that is gone.
	shedFixture(t, e, "shed")
	shedFixture(t, e, "tools")
	organize(t, e, "tools", TopicOrganize{TopicEdits: TopicEdits{Parent: strPtr("shed")}}, PipelineWriter, false)
	out := organize(t, e, "tools", TopicOrganize{TopicEdits: TopicEdits{Parent: strPtr("")}}, PipelineWriter, false)
	if err := os.RemoveAll(e.Store.path(KindTopic, "shed")); err != nil {
		t.Fatal(err)
	}
	u, err = e.UndoTopicBatch("tools", out.Batch, UserWriter, organizeNow.Add(time.Hour))
	if err != nil {
		t.Fatal(err)
	}
	if o := outcomeOf(t, u, TopicOpParent, 0); o.Outcome != TopicOpSkipped || o.Reason != TopicOpParentMissing {
		t.Fatalf("an undo to a parent that is gone: %s %q", o.Outcome, o.Reason)
	}
	if p, _ := parentHeld(t, e, "tools"); p != "" {
		t.Fatalf("tools put under a topic that is gone: %q", p)
	}
}

// A topic removed and made again under the same slug is another topic: an undo leaves it whole, even where a new
// point has an id and path an old change names.
func TestTopicOrganizeUndoLeavesATopicMadeAgain(t *testing.T) {
	e := organizeFixture(t)
	r := organize(t, e, "beds", TopicOrganize{TopicEdits: TopicEdits{FoldPath: []TopicFold{{Path: []string{"Watering"}}}}}, PipelineWriter, false)
	if err := os.RemoveAll(e.Store.path(KindTopic, "beds")); err != nil {
		t.Fatal(err)
	}
	putTopic(t, e, &Topic{Slug: "beds", Name: "Beds", Created: organizeNow.Add(time.Hour)}, topicFile{Next: 5, Points: []TopicPoint{
		{ID: "p4", Kind: "fact", Text: "An unrelated new point"},
	}})
	u, err := e.UndoTopicBatch("beds", r.Batch, UserWriter, organizeNow.Add(24*time.Hour))
	if err != nil {
		t.Fatal(err)
	}
	if o := outcomeOf(t, u, kbwire.TopicOpTopic, 0); o.Outcome != TopicOpSkipped || o.Detail != "made again since" {
		t.Fatalf("undo on a topic made again: %+v", u.Ops)
	}
	if got := pointPaths(t, e, "beds")["p4"]; got != "" {
		t.Fatalf("an undo moved the new topic's point to %q", got)
	}
	// One gone is named too.
	if err := os.RemoveAll(e.Store.path(KindTopic, "beds")); err != nil {
		t.Fatal(err)
	}
	r2 := organize(t, e, "compost", TopicOrganize{TopicEdits: TopicEdits{Parent: strPtr("garden")}}, PipelineWriter, false)
	if err := os.RemoveAll(e.Store.path(KindTopic, "compost")); err != nil {
		t.Fatal(err)
	}
	u, err = e.UndoTopicBatch("compost", r2.Batch, UserWriter, organizeNow.Add(time.Hour))
	if err != nil {
		t.Fatal(err)
	}
	if o := outcomeOf(t, u, kbwire.TopicOpTopic, 0); o.Outcome != TopicOpSkipped || o.Detail != "gone" {
		t.Fatalf("undo on a topic that is gone: %+v", u.Ops)
	}
}

// Confirming is all or nothing (issue 8): an edit that would no longer apply (here a cycle the user made since, which
// no fingerprint sees) leaves the whole batch stale, every edit unwritten, with the reason; never "applied" with an
// edit dropped.
func TestTopicOrganizeConfirmIsAllOrNothing(t *testing.T) {
	e := organizeFixture(t)
	ext := ExtensionWriter("curator")
	shedFixture(t, e, "shed")
	first := organize(t, e, "shed", TopicOrganize{TopicEdits: TopicEdits{Parent: strPtr("garden")}, Pending: true}, ext, true)
	organize(t, e, "compost", TopicOrganize{TopicEdits: TopicEdits{Parent: strPtr("garden")}, Pending: true, Batch: first.Batch}, ext, true)
	if _, err := e.ApplyUser(KindTopic, "garden", UserUpdate{Parent: strPtr("compost")}); err != nil {
		t.Fatal(err)
	}
	out, err := e.ConfirmTopicBatch("shed", first.Batch, organizeNow)
	if err != nil {
		t.Fatal(err)
	}
	if !out.Stale || !slices.ContainsFunc(out.Ops, func(r TopicOpResult) bool { return r.Topic == "compost" && r.Reason == TopicOpParentCycle }) {
		t.Fatalf("a confirmation with an edit that no longer applies: %+v", out)
	}
	if p, _ := parentHeld(t, e, "shed"); p != "" {
		t.Errorf("half a batch was confirmed: shed under %q", p)
	}
	if b := e.TopicBatches("shed"); len(b) != 1 || b[0].State != "stale" {
		t.Errorf("the batch: %+v", b)
	}
}

// Within one pending batch, an earlier call's parent counts for a later call's cycle check.
func TestTopicOrganizePendingBatchChecksItsOwnCycles(t *testing.T) {
	e := organizeFixture(t)
	ext := ExtensionWriter("curator")
	first := organize(t, e, "compost", TopicOrganize{TopicEdits: TopicEdits{Parent: strPtr("garden")}, Pending: true}, ext, true)
	second := organize(t, e, "garden", TopicOrganize{TopicEdits: TopicEdits{Parent: strPtr("compost")}, Pending: true, Batch: first.Batch}, ext, true)
	if o := outcomeOf(t, second, TopicOpParent, 0); o.Reason != TopicOpParentCycle {
		t.Fatalf("a cycle inside one pending batch: %s %q", o.Outcome, o.Reason)
	}
}

// Joining a batch: only an open one of the same writer, of the same kind (pending or applied), and never past
// maxBatchEdits.
func TestTopicOrganizeJoinRefusals(t *testing.T) {
	e := organizeFixture(t)
	ext := ExtensionWriter("curator")
	applied := organize(t, e, "beds", TopicOrganize{TopicEdits: TopicEdits{FoldPath: []TopicFold{{Path: []string{"Watering"}}}}}, ext, true)
	pending := organize(t, e, "compost", TopicOrganize{TopicEdits: TopicEdits{Parent: strPtr("garden")}, Pending: true}, ext, true)
	move := TopicEdits{MovePoints: []TopicMove{{IDs: []TopicPointID{"p1"}, To: []string{"Soil"}}}}
	for _, c := range []struct {
		what   string
		o      TopicOrganize
		writer string
	}{
		{"a batch that does not exist", TopicOrganize{TopicEdits: move, Batch: "b-none"}, ext},
		{"another writer's batch", TopicOrganize{TopicEdits: move, Batch: applied.Batch}, ExtensionWriter("other")},
		{"a pending batch for an applied call", TopicOrganize{TopicEdits: move, Batch: pending.Batch}, ext},
		{"an applied batch for a pending call", TopicOrganize{TopicEdits: move, Batch: applied.Batch, Pending: true}, ext},
	} {
		c.o.ExpectedFingerprint = fingerprintNow(t, e, "beds")
		if _, err := e.OrganizeTopic("beds", c.o, c.writer, true, organizeNow); err == nil {
			t.Errorf("%s was joined", c.what)
		}
	}
	// A batch the user confirmed is the user's now: the writer that proposed it adds no write of its own to it, as a
	// topic edit or as a new group (its undo would be refused, and the user's undo would take writes they never saw).
	if _, err := e.ConfirmTopicBatch("compost", pending.Batch, organizeNow); err != nil {
		t.Fatal(err)
	}
	confirmed := TopicOrganize{TopicEdits: move, Batch: pending.Batch, ExpectedFingerprint: fingerprintNow(t, e, "beds")}
	if _, err := e.OrganizeTopic("beds", confirmed, ext, true, organizeNow); err == nil {
		t.Error("a batch the user confirmed was joined")
	}
	if _, err := e.OrganizeTopic("sheds", groupCall("Sheds", "Where the tools go", "", inBatch(pending.Batch)), ext, true, organizeNow); err == nil {
		t.Error("a batch the user confirmed was joined by a new group")
	}
	// A batch takes at most maxBatchEdits calls.
	id := applied.Batch
	for i := 1; i < maxBatchEdits; i++ {
		to := []string{"A"}
		if i%2 == 1 {
			to = []string{"B"}
		}
		r := organize(t, e, "beds", TopicOrganize{TopicEdits: TopicEdits{MovePoints: []TopicMove{{IDs: []TopicPointID{"p4"}, To: to}}}, Batch: id}, ext, true)
		if r.Batch != id {
			t.Fatalf("call %d went to %q", i, r.Batch)
		}
	}
	_, err := e.OrganizeTopic("beds", TopicOrganize{TopicEdits: TopicEdits{MovePoints: []TopicMove{{IDs: []TopicPointID{"p4"}, To: []string{"C"}}}},
		Batch: id, ExpectedFingerprint: fingerprintNow(t, e, "beds")}, ext, true, organizeNow)
	if err == nil || !strings.Contains(err.Error(), "open a new one") {
		t.Fatalf("a batch past %d calls: %v", maxBatchEdits, err)
	}
}

// Undo's own checks: only the writer that applied it or the user, within organizeKeepFor; and it puts back the
// holder the parent had (here an extension's, after the user confirmed a batch that took it over).
func TestTopicOrganizeUndoWhoAndWhen(t *testing.T) {
	e := organizeFixture(t)
	ext := ExtensionWriter("curator")
	r := organize(t, e, "beds", TopicOrganize{TopicEdits: TopicEdits{FoldPath: []TopicFold{{Path: []string{"Watering"}}}}}, ext, true)
	if _, err := e.UndoTopicBatch("beds", r.Batch, ExtensionWriter("other"), organizeNow); err == nil || !strings.Contains(err.Error(), "applied by") {
		t.Errorf("another writer undid a batch: %v", err)
	}
	if _, err := e.UndoTopicBatch("beds", r.Batch, ext, organizeNow.Add(organizeKeepFor+time.Hour)); err == nil || !strings.Contains(err.Error(), "older than") {
		t.Errorf("a batch past %v was undone: %v", organizeKeepFor, err)
	}
	// The holder goes back to the extension.
	organize(t, e, "compost", TopicOrganize{TopicEdits: TopicEdits{Parent: strPtr("garden")}}, ext, true)
	p := organize(t, e, "compost", TopicOrganize{TopicEdits: TopicEdits{Parent: strPtr("beds")}, Pending: true}, ExtensionWriter("other"), true)
	if _, err := e.ConfirmTopicBatch("compost", p.Batch, organizeNow); err != nil {
		t.Fatal(err)
	}
	if par, held := parentHeld(t, e, "compost"); par != "beds" || held != UserWriter {
		t.Fatalf("confirmed: %q held by %q", par, held)
	}
	if _, err := e.UndoTopicBatch("compost", p.Batch, UserWriter, organizeNow.Add(time.Hour)); err != nil {
		t.Fatal(err)
	}
	if par, held := parentHeld(t, e, "compost"); par != "garden" || held != ext {
		t.Fatalf("after the undo: %q held by %q, want garden held by %s", par, held, ext)
	}
	// A parent changed since is left.
	q := organize(t, e, "compost", TopicOrganize{TopicEdits: TopicEdits{Parent: strPtr("")}}, ext, true)
	if _, err := e.ApplyUser(KindTopic, "compost", UserUpdate{Parent: strPtr("beds")}); err != nil {
		t.Fatal(err)
	}
	u, err := e.UndoTopicBatch("compost", q.Batch, UserWriter, organizeNow.Add(time.Hour))
	if err != nil {
		t.Fatal(err)
	}
	if o := outcomeOf(t, u, TopicOpParent, 0); o.Outcome != TopicOpSkipped || o.Reason != TopicOpChanged {
		t.Fatalf("an undo over the user's later parent: %s %q", o.Outcome, o.Reason)
	}
	if par, _ := parentHeld(t, e, "compost"); par != "beds" {
		t.Fatalf("the user's later parent was undone: %q", par)
	}
}

// A rename that would take a point's whole path past topicPathTotalRunes is dropped (issue 10), so every subtopic
// stays one a later edit can name.
func TestTopicOrganizeRenameKeepsTheWholePath(t *testing.T) {
	e := testEngine(t, nil)
	path := []string{"a"}
	for i := range 9 {
		path = append(path, strings.Repeat(string(rune('b'+i)), topicPathRunes))
	}
	path = append(path, strings.Repeat("y", 39)) // 1 + 360 + 39 = 400 in all
	putTopic(t, e, &Topic{Slug: "deep", Name: "Deep"}, topicFile{Next: 2, Points: []TopicPoint{{ID: "p1", Path: path, Kind: "fact", Text: "x"}}})
	r := organize(t, e, "deep", TopicOrganize{TopicEdits: TopicEdits{RenamePath: []TopicRename{{Path: []string{"a"}, Name: strings.Repeat("z", topicPathRunes)}}}}, PipelineWriter, false)
	if o := outcomeOf(t, r, kbwire.TopicOpRenamePath, 0); o.Outcome != TopicOpDropped || o.Reason != TopicOpBadPath {
		t.Fatalf("a rename past the whole path's limit: %s %q %q", o.Outcome, o.Reason, o.Detail)
	}
	if got := e.Store.TopicPoints("deep")[0].Path; !slices.Equal(got, path) {
		t.Fatalf("the path changed: %v", got)
	}
	// A rename that fits goes through.
	r = organize(t, e, "deep", TopicOrganize{TopicEdits: TopicEdits{RenamePath: []TopicRename{{Path: []string{"a"}, Name: "b"}}}}, PipelineWriter, false)
	if o := outcomeOf(t, r, kbwire.TopicOpRenamePath, 0); o.Outcome != TopicOpApplied {
		t.Fatalf("a rename within the limit: %s %q", o.Outcome, o.Reason)
	}
}

// A stale answer gives no fingerprint back (issue 13): the caller reads the topic again.
func TestTopicOrganizeStaleGivesNoFingerprint(t *testing.T) {
	e := organizeFixture(t)
	res, err := e.OrganizeTopic("beds", TopicOrganize{TopicEdits: TopicEdits{Parent: strPtr("")}, ExpectedFingerprint: "not-it"}, PipelineWriter, false, organizeNow)
	if err != nil || !res.Stale || res.Fingerprint != "" {
		t.Fatalf("stale %v, fingerprint %q, %v", res.Stale, res.Fingerprint, err)
	}
}

// Write first (issue 5): a write stopped after it touched a topic and before it was marked applied is put back the
// next time a write reads the log, and its batch goes as if it had never been.
func TestTopicOrganizeStoppedWriteIsPutBack(t *testing.T) {
	e := organizeFixture(t)
	r := organize(t, e, "beds", TopicOrganize{TopicEdits: TopicEdits{FoldPath: []TopicFold{{Path: []string{"Watering"}}}}}, ExtensionWriter("curator"), true)
	if got := pointPaths(t, e, "beds")["p4"]; got != "" {
		t.Fatalf("p4 at %q after the fold", got)
	}
	// What a stop leaves: the topic written, the batch still applying.
	e.Store.topicMu.Lock()
	l, _, err := e.Store.readOrganize()
	if err != nil {
		e.Store.topicMu.Unlock()
		t.Fatal(err)
	}
	b := l.find(r.Batch)
	b.State, b.Inflight = kbwire.TopicBatchApplying, &organizeInflight{}
	if err := e.Store.writeOrganize(l, organizeNow); err != nil {
		e.Store.topicMu.Unlock()
		t.Fatal(err)
	}
	e.Store.topicMu.Unlock()
	if b := e.TopicBatches("beds"); len(b) != 1 || b[0].State != "applying" {
		t.Fatalf("a stopped batch shows as %+v", b)
	}
	// The next write puts it back.
	organize(t, e, "compost", TopicOrganize{TopicEdits: TopicEdits{Parent: strPtr("garden")}, DryRun: true}, PipelineWriter, false)
	if got := pointPaths(t, e, "beds")["p4"]; got != "Watering" {
		t.Fatalf("p4 at %q after the stopped write was put back", got)
	}
	all, _ := e.AllTopicBatches()
	if slices.ContainsFunc(all, func(b TopicBatch) bool { return b.ID == r.Batch }) {
		t.Fatalf("the stopped batch is still there: %+v", all)
	}
}

// A write that fails partway through a confirmation is put back whole and the batch is pending again (issues 5 and
// 8). When even that fails, the batch stays applying, and once the cause is gone the confirmation is finished.
func TestTopicOrganizeConfirmFailingHalfwayIsPutBack(t *testing.T) {
	e := organizeFixture(t)
	ext := ExtensionWriter("curator")
	first := organize(t, e, "beds", TopicOrganize{TopicEdits: TopicEdits{FoldPath: []TopicFold{{Path: []string{"Watering"}}}}, Pending: true}, ext, true)
	putTopic(t, e, &Topic{Slug: "shed", Name: "Shed"}, topicFile{Next: 2, Points: []TopicPoint{{ID: "p1", Path: []string{"Tools"}, Kind: "fact", Text: "A rake"}}})
	organize(t, e, "shed", TopicOrganize{TopicEdits: TopicEdits{FoldPath: []TopicFold{{Path: []string{"Tools"}}}}, Pending: true, Batch: first.Batch}, ext, true)
	// The second topic's summary.md cannot be written (a directory in its place), after its points.json was.
	summary := e.Store.path(KindTopic, "shed", "summary.md")
	if err := os.Remove(summary); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(summary, "x"), 0o700); err != nil {
		t.Fatal(err)
	}
	if _, err := e.ConfirmTopicBatch("beds", first.Batch, organizeNow); err == nil {
		t.Fatal("a confirmation that could not write reported success")
	}
	if got := pointPaths(t, e, "beds")["p4"]; got != "Watering" {
		t.Fatalf("half a batch was confirmed: p4 at %q", got)
	}
	if b := e.TopicBatches("beds"); len(b) != 1 || b[0].State != "applying" {
		// shed's points.json was written but its summary.md cannot be put back either: the batch waits, applying.
		t.Fatalf("after the failed confirmation: %+v", b)
	}
	if err := os.RemoveAll(summary); err != nil {
		t.Fatal(err)
	}
	// The user's yes stands: the next call finishes the confirmation (topic_organize_log.go), and confirming again
	// answers as the first time would have.
	out, err := e.ConfirmTopicBatch("beds", first.Batch, organizeNow)
	if err != nil || out.Stale {
		t.Fatalf("confirming once the cause is gone: %v %+v", err, out)
	}
	if got := pointPaths(t, e, "beds")["p4"]; got != "" {
		t.Fatalf("p4 at %q after the confirmation", got)
	}
	if got := pointPaths(t, e, "shed")["p1"]; got != "" {
		t.Fatalf("shed's p1 at %q after the confirmation", got)
	}
}

// Kept by time (issue 6): an applied batch stays undoable for organizeKeepFor whatever came after it, and goes after.
func TestTopicOrganizeBatchesKeptByTime(t *testing.T) {
	e := organizeFixture(t)
	first := organize(t, e, "beds", TopicOrganize{TopicEdits: TopicEdits{FoldPath: []TopicFold{{Path: []string{"Watering"}}}}}, PipelineWriter, false)
	for i := range 150 {
		to := "A"
		if i%2 == 1 {
			to = "B"
		}
		organize(t, e, "compost", TopicOrganize{TopicEdits: TopicEdits{Parent: strPtr(map[string]string{"A": "garden", "B": ""}[to])}}, PipelineWriter, false)
	}
	if _, err := e.UndoTopicBatch("beds", first.Batch, UserWriter, organizeNow.Add(time.Hour)); err != nil {
		t.Fatalf("the first of 151 batches, an hour old: %v", err)
	}
	// Past organizeKeepFor the next write drops it.
	late := organizeNow.Add(organizeKeepFor + 2*time.Hour)
	if _, err := e.OrganizeTopic("compost", TopicOrganize{TopicEdits: TopicEdits{Parent: strPtr("garden")},
		ExpectedFingerprint: fingerprintNow(t, e, "compost")}, PipelineWriter, false, late); err != nil {
		t.Fatal(err)
	}
	all, _ := e.AllTopicBatches()
	if len(all) != 1 {
		t.Fatalf("%d batches kept past %v, want the new one only", len(all), organizeKeepFor)
	}
}

// Topics removed (forgetting their only source): a pending batch about nothing but them turns stale, so it stops
// waiting and stops taking its writer's room (issue 9).
func TestTopicOrganizeRemovedTopicsLeaveNoPending(t *testing.T) {
	e := organizeFixture(t)
	putTopic(t, e, &Topic{Slug: "shed", Name: "Shed"}, topicFile{Next: 2, Points: []TopicPoint{{ID: "p1", Kind: "fact", Text: "A rake",
		Sources: []TopicSource{{Kind: KindChat, ID: "c-shed", Day: "2026-02-01"}}}}})
	p := organize(t, e, "shed", TopicOrganize{TopicEdits: TopicEdits{Parent: strPtr("garden")}, Pending: true}, ExtensionWriter("curator"), true)
	removed, err := e.forgetTopicSources([]string{"c-shed"}, nil, nil)
	if err != nil || !slices.Contains(removed, "shed") {
		t.Fatalf("forgetting: %v %v", removed, err)
	}
	all, _ := e.AllTopicBatches()
	i := slices.IndexFunc(all, func(b TopicBatch) bool { return b.ID == p.Batch })
	if i < 0 || all[i].State != "stale" {
		t.Fatalf("the pending batch of a removed topic: %+v", all)
	}
}

// A damaged batch file is kept aside and logged, and organizing goes on as if there were none (issue 15).
func TestTopicOrganizeDamagedLogIsKeptAside(t *testing.T) {
	e := organizeFixture(t)
	var logged []string
	e.Logf = func(f string, a ...any) { logged = append(logged, fmt.Sprintf(f, a...)) }
	organize(t, e, "compost", TopicOrganize{TopicEdits: TopicEdits{Parent: strPtr("garden")}}, PipelineWriter, false)
	if err := os.WriteFile(e.Store.organizePath(), []byte(`{"batches": [ trunc`), 0o600); err != nil {
		t.Fatal(err)
	}
	r := organize(t, e, "beds", TopicOrganize{TopicEdits: TopicEdits{FoldPath: []TopicFold{{Path: []string{"Watering"}}}}}, PipelineWriter, false)
	if r.Batch == "" {
		t.Fatal("no batch after a damaged log")
	}
	kept, _ := filepath.Glob(e.Store.organizePath() + ".broken-*")
	if len(kept) != 1 || !slices.ContainsFunc(logged, func(s string) bool { return strings.Contains(s, "did not decode") }) {
		t.Fatalf("kept %v, logged %v", kept, logged)
	}
	raw, err := os.ReadFile(e.Store.organizePath())
	var l organizeLog
	if err != nil || json.Unmarshal(raw, &l) != nil || len(l.Batches) != 1 {
		t.Fatalf("the new log: %v %s", err, raw)
	}
}

// Organizing, the user's answers and the curation's own writes at once: no race, no lost point (go test -race).
func TestTopicOrganizeConcurrent(t *testing.T) {
	e := organizeFixture(t)
	var wg sync.WaitGroup
	for g := range 4 {
		wg.Add(1)
		go func(g int) {
			defer wg.Done()
			for i := range 30 {
				switch g {
				case 0, 1:
					d, err := e.Get(KindTopic, "beds", 0)
					if err != nil {
						continue
					}
					to := []string{"A", "B", "C"}[(i+g)%3]
					_, _ = e.OrganizeTopic("beds", TopicOrganize{ExpectedFingerprint: d.Fingerprint, Pending: i%5 == 0,
						TopicEdits: TopicEdits{MovePoints: []TopicMove{{IDs: []TopicPointID{"p5"}, To: []string{to}}}}}, ExtensionWriter(fmt.Sprint("x", g)), true, organizeNow)
				case 2:
					_, _ = e.ApplyUser(KindTopic, "beds", UserUpdate{Parent: strPtr([]string{"garden", ""}[i%2])})
					_, _ = e.ApplyUser(KindTopic, "beds", UserUpdate{Update: Update{Note: "n" + strings.Repeat("x", i%3)}})
				case 3:
					for _, b := range e.TopicBatches("beds") {
						if b.State == "pending" {
							if i%2 == 0 {
								_, _ = e.ConfirmTopicBatch("beds", b.ID, organizeNow)
							} else {
								_, _ = e.RejectTopicBatch("beds", b.ID, organizeNow)
							}
						}
					}
					for _, b := range e.TopicBatches("beds") {
						if b.State == "applied" {
							_, _ = e.UndoTopicBatch("beds", b.ID, UserWriter, organizeNow)
						}
					}
				}
			}
		}(g)
	}
	wg.Wait()
	f := topicFileOf(t, e, "beds")
	if len(f.Points) != 6 {
		t.Fatalf("%d points after it all, want 6", len(f.Points))
	}
	l, _, err := e.Store.readOrganize()
	if err != nil {
		t.Fatal(err)
	}
	for _, b := range l.Batches {
		if b.State == kbwire.TopicBatchApplying {
			t.Fatalf("a batch left applying: %s", b.ID)
		}
	}
}

// The organizing log is topics/.organize.json, a file beside the topics' directories: it is no topic, so a topic
// slugged "organize" (which SafeID would read the log's name as) is listed once, not twice.
func TestTopicOrganizeLogIsNoTopic(t *testing.T) {
	e := organizeFixture(t)
	putTopic(t, e, &Topic{Slug: "organize", Name: "Organize"}, topicFile{Next: 2, Points: []TopicPoint{
		{ID: "p1", Kind: "practice", Text: "Sort the shed every autumn"},
	}})
	before := len(e.Store.Topics())
	organize(t, e, "beds", TopicOrganize{TopicEdits: TopicEdits{RenamePath: []TopicRename{
		{Path: []string{"Watering"}, Name: "Irrigation"},
	}}}, ExtensionWriter("curator"), true)
	if _, err := os.Stat(e.Store.organizePath()); err != nil {
		t.Fatalf("the call recorded no batch: %v", err)
	}
	seen := 0
	for _, tp := range e.Store.Topics() {
		if tp.Slug == "organize" {
			seen++
		}
	}
	if got := len(e.Store.Topics()); got != before || seen != 1 {
		t.Fatalf("after an organizing call: %d topics (%d before), \"organize\" listed %d times", got, before, seen)
	}
}
