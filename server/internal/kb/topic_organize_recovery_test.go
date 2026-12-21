package kb

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/kbwire"
)

// The second review's cases: how a write a stop left is settled, and what a confirmation checks of the parent it sets.

// stopConfirm leaves pending batch id as ConfirmTopicBatch leaves it when the process stops after its first n topics
// were written: recorded applying with the whole plan, those n topics written as the user's, the rest not.
func stopConfirm(t *testing.T, e *Engine, id TopicBatchID, n int) {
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
		t      *Topic
		f      topicFile
		points []TopicPoint
		to     *string
	}
	var steps []step
	var plan []topicUndo
	for _, ed := range b.Edits {
		tp, _ := s.Topic(ed.Topic)
		f, err := s.topicFile(ed.Topic)
		if err != nil {
			t.Fatal(err)
		}
		points, _, _ := organizePoints(ed.Topic, f.Points, ed.TopicEdits)
		steps = append(steps, step{tp, f, points, ed.Parent})
		plan = append(plan, e.organizePlan(tp, f, points, ed.Parent, call))
	}
	b.Inflight = &organizeInflight{Resume: kbwire.TopicBatchPending, Edits: len(b.Edits), Undo: len(b.Undo), Applier: b.Applier, Decided: b.Decided}
	b.State, b.Decided, b.Applier, b.Undo = kbwire.TopicBatchApplying, organizeNow, UserWriter, append(b.Undo, plan...)
	if err := s.writeOrganize(l, organizeNow); err != nil {
		t.Fatal(err)
	}
	for _, st := range steps[:n] {
		if err := e.writeOrganized(st.t, st.f, st.points, st.to, call); err != nil {
			t.Fatal(err)
		}
	}
}

func batchState(t *testing.T, e *Engine, id TopicBatchID) kbwire.TopicBatchState {
	t.Helper()
	all, err := e.AllTopicBatches()
	if err != nil {
		t.Fatal(err)
	}
	if i := slices.IndexFunc(all, func(b TopicBatch) bool { return b.ID == id }); i >= 0 {
		return all[i].State
	}
	return ""
}

// anyCall is an organizing call of someone else on another topic: the pipeline's dry run on beds, which settles first
// what a stop left.
func anyCall(t *testing.T, e *Engine) {
	t.Helper()
	organize(t, e, "beds", TopicOrganize{DryRun: true, TopicEdits: TopicEdits{FoldPath: []TopicFold{{Path: []string{"Watering"}}}}}, PipelineWriter, false)
}

// A confirmation the process stopped halfway is finished, not put back (new 1 of the second review): the user said
// yes, so the topics still as it found them are written, and one the user set by hand since to what it writes counts as
// written. Confirming it again answers as the first time did.
func TestTopicOrganizeStoppedConfirmIsFinished(t *testing.T) {
	for _, byHand := range []bool{true, false} {
		t.Run(fmt.Sprintf("set by hand %v", byHand), func(t *testing.T) {
			e := organizeFixture(t)
			shedFixture(t, e, "shed")
			ext := ExtensionWriter("curator")
			r := organize(t, e, "compost", TopicOrganize{Pending: true, TopicEdits: TopicEdits{Parent: strPtr("garden")}}, ext, true)
			organize(t, e, "shed", TopicOrganize{Pending: true, Batch: r.Batch, TopicEdits: TopicEdits{Parent: strPtr("garden")}}, ext, true)
			stopConfirm(t, e, r.Batch, 1)
			if p, h := parentHeld(t, e, "shed"); p != "" || h != "" || batchState(t, e, r.Batch) != kbwire.TopicBatchApplying {
				t.Fatalf("after the stop: shed %q %q, batch %s", p, h, batchState(t, e, r.Batch))
			}
			if byHand { // the user sees half a grouping and sets the rest
				if _, err := e.ApplyUser(KindTopic, "shed", UserUpdate{Parent: strPtr("garden")}); err != nil {
					t.Fatal(err)
				}
			}
			anyCall(t, e)
			for _, slug := range []string{"compost", "shed"} {
				if p, h := parentHeld(t, e, slug); p != "garden" || h != UserWriter {
					t.Errorf("%s after the settling: parent %q held by %q", slug, p, h)
				}
			}
			if got := batchState(t, e, r.Batch); got != kbwire.TopicBatchApplied {
				t.Errorf("the batch is %s", got)
			}
			again, err := e.ConfirmTopicBatch("shed", r.Batch, organizeNow)
			if err != nil || again.Stale || len(again.Ops) != 2 || again.Ops[0].Detail != "confirmed already" {
				t.Errorf("confirming it again: %v %+v", err, again)
			}
			// The user can still undo it whole.
			if _, err := e.UndoTopicBatch("shed", r.Batch, UserWriter, organizeNow.Add(time.Hour)); err != nil {
				t.Fatal(err)
			}
			for _, slug := range []string{"compost", "shed"} {
				if p, _ := parentHeld(t, e, slug); p != "" {
					t.Errorf("%s after the undo: parent %q", slug, p)
				}
			}
		})
	}
}

// Finishing leaves what it must not write, names it in the log, and writes the rest: a topic removed or made again
// since, a parent removed or made again since, a parent that would close a cycle now, a parent the user changed to
// something else since; the points of a confirmation that moves them are finished too. No cycle is written.
func TestTopicOrganizeStoppedConfirmLeavesWhatChanged(t *testing.T) {
	cases := []struct {
		name  string
		after func(t *testing.T, e *Engine)
		want  map[string]string // slug: parent after the settling
		log   string
	}{
		{"topic removed", func(t *testing.T, e *Engine) {
			if _, err := e.forgetTopicSources([]string{"c-shed"}, nil, nil); err != nil {
				t.Fatal(err)
			}
		}, map[string]string{"compost": "garden"}, "left topic shed: it is gone"},
		{"topic made again", func(t *testing.T, e *Engine) {
			putTopic(t, e, &Topic{Slug: "shed", Name: "Shed", Created: organizeNow.Add(time.Hour)}, topicFile{})
		}, map[string]string{"compost": "garden", "shed": ""}, "left topic shed: it was made again since"},
		{"parent removed", func(t *testing.T, e *Engine) {
			if err := os.RemoveAll(e.Store.path(KindTopic, "garden")); err != nil {
				t.Fatal(err)
			}
		}, map[string]string{"shed": ""}, "garden is gone"},
		{"parent made again", func(t *testing.T, e *Engine) {
			if err := os.RemoveAll(e.Store.path(KindTopic, "garden")); err != nil {
				t.Fatal(err)
			}
			putTopic(t, e, &Topic{Slug: "garden", Name: "Garden", Created: organizeNow.Add(time.Hour)}, topicFile{})
		}, map[string]string{"shed": ""}, "garden was made again since"},
		{"cycle now", func(t *testing.T, e *Engine) {
			if _, err := e.ApplyUser(KindTopic, "garden", UserUpdate{Parent: strPtr("shed")}); err != nil {
				t.Fatal(err)
			}
		}, map[string]string{"compost": "garden", "shed": "", "garden": "shed"}, "garden would close a cycle now"},
		{"changed since", func(t *testing.T, e *Engine) {
			if _, err := e.ApplyUser(KindTopic, "shed", UserUpdate{Parent: strPtr("beds")}); err != nil {
				t.Fatal(err)
			}
		}, map[string]string{"compost": "garden", "shed": "beds"}, "left the parent of topic shed: changed since"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			e := organizeFixture(t)
			var logged []string
			e.Logf = func(f string, a ...any) { logged = append(logged, fmt.Sprintf(f, a...)) }
			putTopic(t, e, &Topic{Slug: "shed", Name: "Shed"}, topicFile{Next: 2, Points: []TopicPoint{{ID: "p1", Kind: "fact",
				Text: "A rake", Sources: []TopicSource{{Kind: KindChat, ID: "c-shed", Day: "2026-02-01"}}}}})
			ext := ExtensionWriter("curator")
			r := organize(t, e, "compost", TopicOrganize{Pending: true, TopicEdits: TopicEdits{Parent: strPtr("garden")}}, ext, true)
			organize(t, e, "shed", TopicOrganize{Pending: true, Batch: r.Batch, TopicEdits: TopicEdits{Parent: strPtr("garden")}}, ext, true)
			stopConfirm(t, e, r.Batch, 1)
			c.after(t, e)
			anyCall(t, e)
			for slug, want := range c.want {
				if p, _ := parentHeld(t, e, slug); p != want {
					t.Errorf("%s's parent %q, want %q", slug, p, want)
				}
			}
			if got := batchState(t, e, r.Batch); got != kbwire.TopicBatchApplied {
				t.Errorf("the batch is %s", got)
			}
			if !slices.ContainsFunc(logged, func(s string) bool { return strings.Contains(s, c.log) }) {
				t.Errorf("logged %q, want %q", logged, c.log)
			}
			parents := TopicParents(e.Store.Topics())
			for slug := range parents {
				if closesCycle(slug, parents[slug], parents) {
					t.Errorf("a cycle through %s: %v", slug, parents)
				}
			}
		})
	}
	t.Run("points", func(t *testing.T) {
		e := organizeFixture(t)
		putTopic(t, e, &Topic{Slug: "shed", Name: "Shed"}, topicFile{Next: 3, Points: []TopicPoint{
			{ID: "p1", Path: []string{"Tools"}, Kind: "fact", Text: "A rake"},
			{ID: "p2", Path: []string{"Tools"}, Kind: "fact", Text: "A hoe"},
		}})
		ext := ExtensionWriter("curator")
		r := organize(t, e, "beds", TopicOrganize{Pending: true, TopicEdits: TopicEdits{FoldPath: []TopicFold{{Path: []string{"Watering"}}}}}, ext, true)
		organize(t, e, "shed", TopicOrganize{Pending: true, Batch: r.Batch, TopicEdits: TopicEdits{FoldPath: []TopicFold{{Path: []string{"Tools"}}}}}, ext, true)
		stopConfirm(t, e, r.Batch, 1)
		organize(t, e, "compost", TopicOrganize{DryRun: true, TopicEdits: TopicEdits{Parent: strPtr("garden")}}, PipelineWriter, false)
		if got := pointPaths(t, e, "shed"); got["p1"] != "" || got["p2"] != "" {
			t.Errorf("shed's points after the settling: %v", got)
		}
		if got := pointPaths(t, e, "beds")["p4"]; got != "" {
			t.Errorf("beds's p4 at %q", got)
		}
		if got := batchState(t, e, r.Batch); got != kbwire.TopicBatchApplied {
			t.Errorf("the batch is %s", got)
		}
	})
}

// Finishing that fails again (a topic cannot be written) leaves the batch applying and logged; calls on its topics
// wait for it (ErrConflict), every other call goes on, the user's answers to other batches too; once the cause is gone
// the next call finishes it, writing only what is still missing.
func TestTopicOrganizeStoppedConfirmFailingAgain(t *testing.T) {
	e := organizeFixture(t)
	var logged []string
	e.Logf = func(f string, a ...any) { logged = append(logged, fmt.Sprintf(f, a...)) }
	putTopic(t, e, &Topic{Slug: "shed", Name: "Shed"}, topicFile{Next: 2, Points: []TopicPoint{{ID: "p1", Path: []string{"Tools"}, Kind: "fact", Text: "A rake"}}})
	ext := ExtensionWriter("curator")
	r := organize(t, e, "beds", TopicOrganize{Pending: true, TopicEdits: TopicEdits{FoldPath: []TopicFold{{Path: []string{"Watering"}}}}}, ext, true)
	organize(t, e, "shed", TopicOrganize{Pending: true, Batch: r.Batch, TopicEdits: TopicEdits{FoldPath: []TopicFold{{Path: []string{"Tools"}}}}}, ext, true)
	other := organize(t, e, "compost", TopicOrganize{Pending: true, TopicEdits: TopicEdits{Parent: strPtr("garden")}}, ext, true)
	stopConfirm(t, e, r.Batch, 1)
	summary := e.Store.path(KindTopic, "shed", "summary.md") // a directory in its place: shed cannot be written
	if err := os.Remove(summary); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(summary, "x"), 0o700); err != nil {
		t.Fatal(err)
	}
	organize(t, e, "compost", TopicOrganize{DryRun: true, TopicEdits: TopicEdits{Parent: strPtr("garden")}}, PipelineWriter, false)
	if _, err := e.RejectTopicBatch("compost", other.Batch, organizeNow); err != nil {
		t.Fatalf("the user's answer to another batch: %v", err)
	}
	if got := batchState(t, e, r.Batch); got != kbwire.TopicBatchApplying {
		t.Fatalf("the batch is %s", got)
	}
	if !slices.ContainsFunc(logged, func(s string) bool { return strings.Contains(s, "stays applying") }) {
		t.Errorf("not logged: %q", logged)
	}
	_, err := e.OrganizeTopic("shed", TopicOrganize{ExpectedFingerprint: fingerprintNow(t, e, "shed"), DryRun: true,
		TopicEdits: TopicEdits{Parent: strPtr("garden")}}, PipelineWriter, false, organizeNow)
	if !errors.Is(err, ErrConflict) {
		t.Errorf("a call on a topic of the batch: %v", err)
	}
	if _, err := e.UndoTopicBatch("beds", r.Batch, UserWriter, organizeNow); err == nil {
		t.Error("an undo of the batch while it is applying")
	}
	if err := os.RemoveAll(summary); err != nil {
		t.Fatal(err)
	}
	anyCall(t, e)
	if got := batchState(t, e, r.Batch); got != kbwire.TopicBatchApplied {
		t.Fatalf("once the cause is gone the batch is %s", got)
	}
	if pointPaths(t, e, "shed")["p1"] != "" || pointPaths(t, e, "beds")["p4"] != "" {
		t.Errorf("after the finish: shed %v, beds %v", pointPaths(t, e, "shed"), pointPaths(t, e, "beds"))
	}
}

// A stopped write (not a confirmation) whose topic cannot be read is left applying and logged: calls on that topic
// wait, the rest go on (new 2 of the second review). Once the topic reads again it is put back.
func TestTopicOrganizeUnreadableTopicHoldsOnlyItself(t *testing.T) {
	e := organizeFixture(t)
	ext := ExtensionWriter("curator")
	p := organize(t, e, "compost", TopicOrganize{Pending: true, TopicEdits: TopicEdits{Parent: strPtr("garden")}}, ext, true)
	r := organize(t, e, "beds", TopicOrganize{TopicEdits: TopicEdits{FoldPath: []TopicFold{{Path: []string{"Watering"}}}}}, ext, true)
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
	pointsFile := e.Store.path(KindTopic, "beds", topicPointsFile)
	good, err := os.ReadFile(pointsFile)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(pointsFile, []byte("{ trunc"), 0o600); err != nil {
		t.Fatal(err)
	}
	organize(t, e, "compost", TopicOrganize{DryRun: true, TopicEdits: TopicEdits{Parent: strPtr("garden")}}, PipelineWriter, false)
	if _, err := e.RejectTopicBatch("compost", p.Batch, organizeNow); err != nil {
		t.Fatalf("the user's answer to another batch: %v", err)
	}
	if _, err := e.OrganizeTopic("beds", TopicOrganize{ExpectedFingerprint: "any", DryRun: true,
		TopicEdits: TopicEdits{Parent: strPtr("")}}, PipelineWriter, false, organizeNow); !errors.Is(err, ErrConflict) {
		t.Errorf("a call on the unreadable topic: %v", err)
	}
	if err := os.WriteFile(pointsFile, good, 0o600); err != nil {
		t.Fatal(err)
	}
	organize(t, e, "compost", TopicOrganize{DryRun: true, TopicEdits: TopicEdits{Parent: strPtr("garden")}}, PipelineWriter, false)
	if got := pointPaths(t, e, "beds")["p4"]; got != "Watering" || batchState(t, e, r.Batch) != "" {
		t.Errorf("once beds reads again: p4 at %q, batch %s", got, batchState(t, e, r.Batch))
	}
}

// A record that decodes but does not add up (a hand edit, another version's) does not panic: the batch turns stale,
// its topics as they are, and the rest goes on (new 3 of the second review).
func TestTopicOrganizeInflightThatDoesNotAddUp(t *testing.T) {
	for _, inf := range []organizeInflight{
		{Resume: kbwire.TopicBatchPending, Edits: 1, Undo: 3},
		{Resume: kbwire.TopicBatchPending, Edits: -1},
		{Resume: kbwire.TopicBatchPending, Edits: 4},
		{Resume: "undone", Edits: 1},
	} {
		t.Run(fmt.Sprintf("%+v", inf), func(t *testing.T) {
			e := organizeFixture(t)
			r := organize(t, e, "compost", TopicOrganize{Pending: true, TopicEdits: TopicEdits{Parent: strPtr("garden")}}, ExtensionWriter("curator"), true)
			e.Store.topicMu.Lock()
			l, _, err := e.Store.readOrganize()
			if err == nil {
				b := l.find(r.Batch)
				b.State, b.Inflight = kbwire.TopicBatchApplying, &inf
				err = e.Store.writeOrganize(l, organizeNow)
			}
			e.Store.topicMu.Unlock()
			if err != nil {
				t.Fatal(err)
			}
			if _, err := e.RejectTopicBatch("compost", r.Batch, organizeNow); err != nil {
				t.Fatalf("reject: %v", err)
			}
			if got := batchState(t, e, r.Batch); got != kbwire.TopicBatchRejected {
				t.Errorf("the batch is %s", got)
			}
			if p, _ := parentHeld(t, e, "compost"); p != "" {
				t.Errorf("compost's parent %q", p)
			}
		})
	}
}

// A confirmation finds the parent a pending edit sets by its slug only, and only the topic that was there when the edit
// was checked (new 4 of the second review): one removed since, even when another topic now carries that name, or one
// made again under the slug, makes the batch stale, nothing written.
func TestTopicOrganizeConfirmFindsTheParentBySlug(t *testing.T) {
	for _, remade := range []bool{false, true} {
		t.Run(fmt.Sprintf("made again %v", remade), func(t *testing.T) {
			e := organizeFixture(t)
			shedFixture(t, e, "shed")
			r := organize(t, e, "compost", TopicOrganize{Pending: true, TopicEdits: TopicEdits{Parent: strPtr("shed")}}, ExtensionWriter("curator"), true)
			if err := os.RemoveAll(e.Store.path(KindTopic, "shed")); err != nil {
				t.Fatal(err)
			}
			want := "shed"
			if remade {
				putTopic(t, e, &Topic{Slug: "shed", Name: "Shed", Created: organizeNow.Add(time.Hour)}, topicFile{})
				want = "shed: made again since"
			} else {
				putTopic(t, e, &Topic{Slug: "tools", Name: "shed"}, topicFile{})
			}
			out, err := e.ConfirmTopicBatch("compost", r.Batch, organizeNow)
			if err != nil || !out.Stale {
				t.Fatalf("confirm: %v %+v", err, out)
			}
			if o := outcomeOf(t, out, TopicOpParent, 0); o.Reason != kbwire.TopicOpParentMissing || o.Detail != want {
				t.Errorf("the parent edit: %s %q", o.Reason, o.Detail)
			}
			if p, _ := parentHeld(t, e, "compost"); p != "" {
				t.Errorf("compost's parent %q", p)
			}
		})
	}
}

// Topics removed while the batch file cannot be read or written: the forgetting goes on and the failure is logged
// (new 5 of the second review).
func TestTopicOrganizeForgettingGoesOnWithoutTheLog(t *testing.T) {
	e := organizeFixture(t)
	var logged []string
	e.Logf = func(f string, a ...any) { logged = append(logged, fmt.Sprintf(f, a...)) }
	putTopic(t, e, &Topic{Slug: "shed", Name: "Shed"}, topicFile{Next: 2, Points: []TopicPoint{{ID: "p1", Kind: "fact", Text: "A rake",
		Sources: []TopicSource{{Kind: KindChat, ID: "c-shed", Day: "2026-02-01"}}}}})
	organize(t, e, "shed", TopicOrganize{TopicEdits: TopicEdits{Parent: strPtr("garden")}, Pending: true}, ExtensionWriter("curator"), true)
	if err := os.Remove(e.Store.organizePath()); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(e.Store.organizePath(), "x"), 0o700); err != nil { // cannot be read
		t.Fatal(err)
	}
	removed, err := e.forgetTopicSources([]string{"c-shed"}, nil, nil)
	if err != nil || !slices.Contains(removed, "shed") {
		t.Fatalf("forgetting: %v %v", removed, err)
	}
	if !slices.ContainsFunc(logged, func(s string) bool { return strings.Contains(s, "organizing batches stay as they are") }) {
		t.Errorf("not logged: %q", logged)
	}
}
