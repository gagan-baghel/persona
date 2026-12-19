package kb

import (
	"errors"
	"fmt"
	"os"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/kbwire"
)

// propose runs one merge proposal against the topic, with the fingerprint read from the store.
func propose(t *testing.T, e *Engine, slug, into string, o TopicOrganize, writer string) TopicOrganizeResult {
	t.Helper()
	if o.ExpectedFingerprint == "" {
		o.ExpectedFingerprint = fingerprintNow(t, e, slug)
	}
	res, err := e.ProposeTopicMerge(slug, into, o, writer, organizeNow)
	if err != nil {
		t.Fatalf("propose %s into %s: %v", slug, into, err)
	}
	return res
}

// A whole-topic merge is proposed, never applied, and waits as a pending batch; the same merge again is told it
// waits; a merge past a topic's 300 points is refused with the way to do it instead; a rejected proposal is not
// proposed again; confirming one is not available yet.
func TestTopicOrganizeMergeIsOnlyProposed(t *testing.T) {
	e := organizeFixture(t)
	res := propose(t, e, "compost", "beds", TopicOrganize{Why: "the same area"}, ExtensionWriter("curator"))
	if r := outcomeOf(t, res, TopicOpMergeInto, 0); r.Outcome != TopicOpProposed || !strings.HasPrefix(r.Detail, string(res.Batch)) {
		t.Fatalf("merge: %s %q %q", r.Outcome, r.Reason, r.Detail)
	}
	if got := len(e.Store.TopicPoints("beds")); got != 6 {
		t.Fatalf("a proposal changed the kept topic: %d points", got)
	}
	if b := e.TopicBatches("beds"); len(b) != 1 || b[0].State != "pending" || b[0].Edits[0].MergeInto != "beds" {
		t.Fatalf("beds's pending batches: %+v", b)
	}
	if _, err := e.ConfirmTopicBatch("beds", res.Batch, organizeNow); err == nil || !strings.Contains(err.Error(), "not available yet") {
		t.Errorf("a merge proposal was confirmed: %v", err)
	}
	// A dry run answers without keeping anything.
	dry := propose(t, e, "compost", "garden", TopicOrganize{DryRun: true}, ExtensionWriter("curator"))
	if r := outcomeOf(t, dry, TopicOpMergeInto, 0); r.Outcome != TopicOpProposed || dry.Batch != "" {
		t.Errorf("a dry-run merge: %+v", dry)
	}
	// The same merge again waits already; a different pass is told the same.
	for _, w := range []string{ExtensionWriter("curator"), ExtensionWriter("other")} {
		r := outcomeOf(t, propose(t, e, "compost", "beds", TopicOrganize{}, w), TopicOpMergeInto, 0)
		if r.Reason != TopicOpNoChange || !strings.Contains(r.Detail, "already proposed") {
			t.Errorf("%s's repeated merge: %s %q %q", w, r.Outcome, r.Reason, r.Detail)
		}
	}
	// The user rejects it: the next pass is told, so it does not propose it again.
	if _, err := e.RejectTopicBatch("beds", res.Batch, organizeNow); err != nil {
		t.Fatal(err)
	}
	again := propose(t, e, "compost", "beds", TopicOrganize{}, ExtensionWriter("curator"))
	if r := outcomeOf(t, again, TopicOpMergeInto, 0); r.Reason != TopicOpRejected || again.Batch != "" {
		t.Errorf("a rejected merge proposed again: %s %q", r.Outcome, r.Reason)
	}
	// A merge that would pass 300 points is refused, with what to do instead.
	big := topicFile{Next: maxTopicPoints + 1}
	for i := 1; i <= maxTopicPoints-2; i++ {
		big.Points = append(big.Points, TopicPoint{ID: fmt.Sprintf("p%03d", i), Kind: "fact", Text: fmt.Sprintf("Point %d", i)})
	}
	putTopic(t, e, &Topic{Slug: "orchard", Name: "Orchard"}, big)
	r := outcomeOf(t, propose(t, e, "orchard", "beds", TopicOrganize{}, ExtensionWriter("curator")), TopicOpMergeInto, 0)
	if r.Reason != TopicOpTooManyPoints || !strings.Contains(r.Detail, "parent instead") {
		t.Errorf("a merge past 300 points: %s %q %q", r.Outcome, r.Reason, r.Detail)
	}
}

// A merge with confirmed facts on either side is still only proposed, flagged for the user, and the facts stay as they
// are; a merge into nothing, into itself, or with other edits, is refused; a stale fingerprint is stale.
func TestTopicOrganizeMergeFlagsAndRefusals(t *testing.T) {
	e := organizeFixture(t)
	if _, err := e.ApplyUser(KindTopic, "beds", UserUpdate{Update: Update{Pinned: strPtr("Two raised beds by the fence")}}); err != nil {
		t.Fatal(err)
	}
	res := propose(t, e, "compost", "Beds", TopicOrganize{Why: "perhaps the same"}, ExtensionWriter("curator")) // by name
	r := outcomeOf(t, res, TopicOpMergeInto, 0)
	if r.Outcome != TopicOpProposed || !strings.Contains(r.Detail, "confirmed facts") || !strings.Contains(r.Detail, "doubtful reason") {
		t.Fatalf("a merge into a topic with confirmed facts: %s %q", r.Outcome, r.Detail)
	}
	if tp, _ := e.Store.Topic("beds"); tp.Pinned != "Two raised beds by the fence" {
		t.Errorf("the confirmed facts changed: %q", tp.Pinned)
	}
	if r := outcomeOf(t, propose(t, e, "compost", "nowhere", TopicOrganize{}, ExtensionWriter("curator")), TopicOpMergeInto, 0); r.Reason != TopicOpMergeMissing {
		t.Errorf("a merge into nothing: %q", r.Reason)
	}
	if r := outcomeOf(t, propose(t, e, "compost", "compost", TopicOrganize{}, ExtensionWriter("curator")), TopicOpMergeInto, 0); r.Reason != TopicOpMergeSelf {
		t.Errorf("a merge into itself: %q", r.Reason)
	}
	if _, err := e.ProposeTopicMerge("compost", "garden", TopicOrganize{TopicEdits: TopicEdits{Parent: strPtr("")},
		ExpectedFingerprint: fingerprintNow(t, e, "compost")}, ExtensionWriter("curator"), organizeNow); err == nil {
		t.Error("a merge with other edits was taken")
	}
	if _, err := e.ProposeTopicMerge("compost", "garden", TopicOrganize{}, ExtensionWriter("curator"), organizeNow); err == nil {
		t.Error("a merge without expected_fingerprint was taken")
	}
	stale, err := e.ProposeTopicMerge("compost", "garden", TopicOrganize{ExpectedFingerprint: "not-it"}, ExtensionWriter("curator"), organizeNow)
	if err != nil || !stale.Stale || stale.Fingerprint != "" || stale.Ops[0].Reason != TopicOpStale {
		t.Errorf("a stale merge: %+v %v", stale, err)
	}
}

// The user's no outlives the batches (issue 6 of the review): however many batches come and go after it, the same
// merge is not proposed again; merge proposals take their writer's pending room; a proposal one side of which is
// removed turns stale.
func TestTopicOrganizeRejectedMergesAreRemembered(t *testing.T) {
	e := organizeFixture(t)
	m := propose(t, e, "compost", "garden", TopicOrganize{Why: "same"}, PipelineWriter)
	if _, err := e.RejectTopicBatch("compost", m.Batch, organizeNow); err != nil {
		t.Fatal(err)
	}
	// The rejected batch itself goes with time; the no stays.
	late := organizeNow.Add(organizeKeepFor + time.Hour)
	if _, err := e.OrganizeTopic("beds", TopicOrganize{TopicEdits: TopicEdits{FoldPath: []TopicFold{{Path: []string{"Watering"}}}},
		ExpectedFingerprint: fingerprintNow(t, e, "beds")}, PipelineWriter, false, late); err != nil {
		t.Fatal(err)
	}
	all, _ := e.AllTopicBatches()
	if slices.ContainsFunc(all, func(b TopicBatch) bool { return b.ID == m.Batch }) {
		t.Fatalf("the rejected batch is still kept past %v", organizeKeepFor)
	}
	if r := outcomeOf(t, propose(t, e, "compost", "garden", TopicOrganize{}, PipelineWriter), TopicOpMergeInto, 0); r.Reason != TopicOpRejected {
		t.Fatalf("a rejected merge after its batch went: %s %q", r.Outcome, r.Reason)
	}
	// Merge proposals count against their writer's pending room.
	for i := range maxPendingPerWriter {
		slug := fmt.Sprintf("bin-%02d", i)
		putTopic(t, e, &Topic{Slug: slug, Name: "Bin " + slug}, topicFile{})
		propose(t, e, slug, "beds", TopicOrganize{}, ExtensionWriter("curator"))
	}
	if _, err := e.ProposeTopicMerge("compost", "beds", TopicOrganize{ExpectedFingerprint: fingerprintNow(t, e, "compost")},
		ExtensionWriter("curator"), organizeNow); err == nil {
		t.Error("a merge proposal past the writer's pending room was kept")
	}
	// A proposal whose kept topic is removed turns stale.
	putTopic(t, e, &Topic{Slug: "heap", Name: "Heap"}, topicFile{Next: 2, Points: []TopicPoint{{ID: "p1", Kind: "fact", Text: "Turn it",
		Sources: []TopicSource{{Kind: KindChat, ID: "c-heap", Day: "2026-02-01"}}}}})
	p := propose(t, e, "compost", "heap", TopicOrganize{}, PipelineWriter)
	if _, err := e.forgetTopicSources([]string{"c-heap"}, nil, nil); err != nil {
		t.Fatal(err)
	}
	all, _ = e.AllTopicBatches()
	if i := slices.IndexFunc(all, func(b TopicBatch) bool { return b.ID == p.Batch }); i < 0 || all[i].State != "stale" {
		t.Fatalf("a merge into a removed topic: %+v", all)
	}
}

// A merge proposal on a topic that waits for a stopped write to be settled is a conflict, as every call on it is.
func TestTopicOrganizeMergeWaitsForAStoppedWrite(t *testing.T) {
	e := organizeFixture(t)
	r := organize(t, e, "beds", TopicOrganize{TopicEdits: TopicEdits{FoldPath: []TopicFold{{Path: []string{"Watering"}}}}}, ExtensionWriter("curator"), true)
	e.Store.topicMu.Lock()
	l, _, err := e.Store.readOrganize()
	if err == nil {
		b := l.find(r.Batch)
		b.State, b.Inflight = kbwire.TopicBatchApplying, &organizeInflight{}
		err = e.Store.writeOrganize(l, organizeNow)
	}
	e.Store.topicMu.Unlock()
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(e.Store.path(KindTopic, "beds", topicPointsFile), []byte("{ trunc"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := e.ProposeTopicMerge("beds", "garden", TopicOrganize{ExpectedFingerprint: "any"}, ExtensionWriter("curator"), organizeNow); !errors.Is(err, ErrConflict) {
		t.Errorf("a merge of a topic that waits: %v", err)
	}
	if res := propose(t, e, "compost", "garden", TopicOrganize{DryRun: true}, ExtensionWriter("curator")); res.Ops[0].Outcome != TopicOpProposed {
		t.Errorf("a merge of another topic: %+v", res)
	}
}
