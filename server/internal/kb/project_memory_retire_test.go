package kb

import (
	"errors"
	"os"
	"strings"
	"testing"
	"time"
)

// A retired pitfall disappears from dispatch while the next pitfall fills the quota, and the tombstone keeps the
// original text and reason for audit.
func TestRetireProjectMemoryHidesRecordFromDispatchAndQuotaRefills(t *testing.T) {
	e := projectMemoryEngine(t, t.TempDir())
	putMemoryProject(t, e, "persona")
	records := []ProjectMemoryRecord{
		{ID: "pit-old", Type: ProjectMemoryPitfall, Conclusion: "Old stale cache note", RecordedAt: "2026-12-10T01:00:00Z"},
		{ID: "pit-new", Type: ProjectMemoryPitfall, Conclusion: "Current cache note", RecordedAt: "2026-12-11T01:00:00Z"},
	}
	if err := e.AppendProjectMemoryBatch("persona", records); err != nil {
		t.Fatal(err)
	}
	before, ok := e.ProjectMemoryForDispatch("persona", 5, 5, 1)
	if !ok || len(before.Pitfalls) != 1 || before.Pitfalls[0].ID != "pit-new" {
		t.Fatalf("before retire pitfalls = %+v ok=%v", before.Pitfalls, ok)
	}
	// Raise the quota so both are visible before retiring the old one.
	beforeTwo, _ := e.ProjectMemoryForDispatch("persona", 5, 5, 3)
	if len(beforeTwo.Pitfalls) != 2 {
		t.Fatalf("want 2 pitfalls before retire, got %+v", beforeTwo.Pitfalls)
	}

	now := time.Date(2026, 12, 16, 10, 0, 0, 0, time.UTC)
	tomb, err := e.RetireProjectMemory("persona", "pit-old", "superseded by the new cache behavior", ProjectMemoryOwner, now)
	if err != nil {
		t.Fatal(err)
	}
	if tomb.Type != ProjectMemoryRetired || tomb.SupersedesID != "pit-old" || tomb.Verification != ProjectMemoryOwner ||
		tomb.Reason != "superseded by the new cache behavior" || tomb.Conclusion != "Old stale cache note" ||
		!strings.HasPrefix(tomb.ID, "memory-retired-") || tomb.RecordedAt != now.Format(time.RFC3339Nano) {
		t.Fatalf("unexpected tombstone: %+v", tomb)
	}

	after, ok := e.ProjectMemoryForDispatch("persona", 5, 5, 3)
	if !ok {
		t.Fatal("dispatch not ok after retire")
	}
	if len(after.Pitfalls) != 1 || after.Pitfalls[0].ID != "pit-new" {
		t.Fatalf("retired pitfall still injected or quota not refilled: %+v", after.Pitfalls)
	}
	// The leader snapshot formatter must not render the tombstone itself.
	entries := FormatLeaderKBMemory("persona", after, nil, 4096)
	for _, en := range entries {
		if strings.Contains(en.Text(), "Old stale cache note") {
			t.Fatalf("tombstoned text reached leader snapshot: %q", en.Text())
		}
	}
}

// Retiring a missing id fails without writing the file.
func TestRetireProjectMemoryMissingIDWritesNothing(t *testing.T) {
	e := projectMemoryEngine(t, t.TempDir())
	putMemoryProject(t, e, "persona")
	if err := e.AppendProjectMemory("persona", ProjectMemoryRecord{
		ID: "pit-1", Type: ProjectMemoryPitfall, Conclusion: "keep me",
	}); err != nil {
		t.Fatal(err)
	}
	path := e.Store.Path(KindProject, "persona", "memory.jsonl")
	before, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := e.RetireProjectMemory("persona", "does-not-exist", "x", ProjectMemoryOwner, time.Now()); !errors.Is(err, ErrMemoryRecordGone) {
		t.Fatalf("missing id error = %v, want ErrMemoryRecordGone", err)
	}
	if _, err := e.RetireProjectMemory("persona", "   ", "", ProjectMemoryOwner, time.Now()); !errors.Is(err, ErrMemoryRecordGone) {
		t.Fatalf("empty id error = %v, want ErrMemoryRecordGone", err)
	}
	after, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if string(after) != string(before) {
		t.Fatalf("failed retire changed memory.jsonl:\nbefore %s\nafter %s", before, after)
	}
}

// Repeating the same retire is idempotent: one tombstone line and the same tombstone id.
func TestRetireProjectMemoryIdempotent(t *testing.T) {
	e := projectMemoryEngine(t, t.TempDir())
	putMemoryProject(t, e, "persona")
	if err := e.AppendProjectMemory("persona", ProjectMemoryRecord{
		ID: "dec-1", Type: ProjectMemoryDecision, Question: "DB", Decision: "Postgres",
	}); err != nil {
		t.Fatal(err)
	}
	first, err := e.RetireProjectMemory("persona", "dec-1", "wrong choice", ProjectMemoryLeader, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	second, err := e.RetireProjectMemory("persona", "dec-1", "a different reason must not append", ProjectMemoryOwner, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	if first.ID != second.ID {
		t.Fatalf("repeat retire created a second tombstone: %q vs %q", first.ID, second.ID)
	}
	lines := readProjectMemoryFile(t, e, "persona")
	if len(lines) != 2 {
		t.Fatalf("memory.jsonl lines = %d, want seed + one tombstone: %+v", len(lines), lines)
	}
	if lines[1].Type != ProjectMemoryRetired || lines[1].Reason != "wrong choice" || lines[1].Verification != ProjectMemoryLeader {
		t.Fatalf("tombstone changed on repeat or wrong fields: %+v", lines[1])
	}
}

// After retiring a record, a newly written record on the same topic is injected normally; the tombstone only hides
// the exact id it names.
func TestRetireProjectMemoryThenNewSameTopicRecordWorks(t *testing.T) {
	e := projectMemoryEngine(t, t.TempDir())
	putMemoryProject(t, e, "persona")
	if err := e.AppendProjectMemory("persona", ProjectMemoryRecord{
		ID: "pit-v1", Type: ProjectMemoryPitfall, Conclusion: "old retry rule",
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := e.RetireProjectMemory("persona", "pit-v1", "rule changed", ProjectMemoryOwner, time.Now()); err != nil {
		t.Fatal(err)
	}
	if err := e.AppendProjectMemory("persona", ProjectMemoryRecord{
		ID: "pit-v2", Type: ProjectMemoryPitfall, Conclusion: "new retry rule with jitter",
	}); err != nil {
		t.Fatal(err)
	}
	got, ok := e.ProjectMemoryForDispatch("persona", 5, 5, 5)
	if !ok || len(got.Pitfalls) != 1 || got.Pitfalls[0].ID != "pit-v2" {
		t.Fatalf("same-topic replacement not injected: %+v ok=%v", got.Pitfalls, ok)
	}
}

// Retiring the synthesized legacy decision id hides the inline decision but keeps its outcome row.
func TestRetireProjectMemoryLegacyDecision(t *testing.T) {
	e := projectMemoryEngine(t, t.TempDir())
	putMemoryProject(t, e, "persona")
	if err := e.AppendProjectMemory("persona", ProjectMemoryRecord{
		ID: "m1", Conclusion: "shipped", Decision: "keep the cap", Reason: "bounded input",
	}); err != nil {
		t.Fatal(err)
	}
	legacyID := "m1:legacy-decision"
	if _, err := e.RetireProjectMemory("persona", legacyID, "decision reversed", ProjectMemoryOwner, time.Now()); err != nil {
		t.Fatal(err)
	}
	got, ok := e.ProjectMemoryForDispatch("persona", 5, 5, 5)
	if !ok {
		t.Fatal("dispatch not ok")
	}
	if len(got.Outcomes) != 1 || got.Outcomes[0].ID != "m1" {
		t.Fatalf("outcome must survive legacy decision retire: %+v", got.Outcomes)
	}
	if len(got.Decisions) != 0 {
		t.Fatalf("legacy decision still injected: %+v", got.Decisions)
	}
	eff := e.ProjectMemoryEffective("persona")
	for _, en := range eff {
		if en.ID == legacyID {
			t.Fatalf("retired legacy decision still listed in effective memory: %+v", eff)
		}
	}
	if _, err := e.RetireProjectMemory("persona", legacyID, "", ProjectMemoryOwner, time.Now()); err != nil {
		t.Fatalf("legacy retire must be idempotent: %v", err)
	}
}

// Lesson ids must be refused: lessons have the owner lessons route with its own chain semantics.
func TestRetireProjectMemoryRejectsLesson(t *testing.T) {
	e := projectMemoryEngine(t, t.TempDir())
	putMemoryProject(t, e, "persona")
	if err := e.AppendProjectMemory("persona", ProjectMemoryRecord{
		ID: "lesson-1", Type: ProjectMemoryLesson, Kind: LessonImprovement, Conclusion: "run the race detector",
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := e.RetireProjectMemory("persona", "lesson-1", "", ProjectMemoryOwner, time.Now()); !errors.Is(err, ErrMemoryRetireLesson) {
		t.Fatalf("lesson retire error = %v, want ErrMemoryRetireLesson", err)
	}
	lines := readProjectMemoryFile(t, e, "persona")
	if len(lines) != 1 {
		t.Fatalf("refused lesson retire wrote a line: %+v", lines)
	}
}

// Read-only stores and reference-only projects refuse the tombstone write.
func TestRetireProjectMemoryWriteBoundaries(t *testing.T) {
	dir := t.TempDir()
	e := projectMemoryEngine(t, dir)
	putMemoryProject(t, e, "persona")
	if err := e.AppendProjectMemory("persona", ProjectMemoryRecord{
		ID: "pit-1", Type: ProjectMemoryPitfall, Conclusion: "x",
	}); err != nil {
		t.Fatal(err)
	}

	ro, err := OpenReadOnly(dir)
	if err != nil {
		t.Fatal(err)
	}
	roEngine := &Engine{Store: ro}
	if _, err := roEngine.RetireProjectMemory("persona", "pit-1", "", ProjectMemoryOwner, time.Now()); !errors.Is(err, ErrReadOnly) {
		t.Fatalf("read-only retire error = %v, want ErrReadOnly", err)
	}

	ref := referenceOnly
	if _, err := e.ApplyUser(KindProject, "persona", UserUpdate{ProjectMode: &ref}); err != nil {
		t.Fatal(err)
	}
	if _, err := e.RetireProjectMemory("persona", "pit-1", "", ProjectMemoryOwner, time.Now()); !errors.Is(err, ErrReferenceOnly) {
		t.Fatalf("reference-only retire error = %v, want ErrReferenceOnly", err)
	}
}

// ProjectMemoryEffective lists live records with their exact ids, newest first, and omits superseded and retired
// rows; the M1 inline decision keeps its synthesized id.
func TestProjectMemoryEffectiveListsIDs(t *testing.T) {
	e := projectMemoryEngine(t, t.TempDir())
	putMemoryProject(t, e, "persona")
	records := []ProjectMemoryRecord{
		{ID: "out-1", Type: ProjectMemoryOutcome, Conclusion: "outcome one", RecordedAt: "2026-12-10T01:00:00Z"},
		{ID: "m1", Conclusion: "legacy outcome", Decision: "legacy choice", RecordedAt: "2026-12-10T02:00:00Z"},
		{ID: "dec-1", Type: ProjectMemoryDecision, Question: "q", Decision: "c", RecordedAt: "2026-12-11T01:00:00Z"},
		{ID: "pit-old", Type: ProjectMemoryPitfall, Conclusion: "pit old", RecordedAt: "2026-12-12T01:00:00Z"},
		{ID: "pit-new", Type: ProjectMemoryPitfall, Conclusion: "pit new", SupersedesID: "pit-old", RecordedAt: "2026-12-13T01:00:00Z"},
	}
	if err := e.AppendProjectMemoryBatch("persona", records); err != nil {
		t.Fatal(err)
	}
	ids := func() []string {
		var out []string
		for _, en := range e.ProjectMemoryEffective("persona") {
			out = append(out, en.ID)
		}
		return out
	}
	// pit-old is hidden by pit-new's supersede; the other four rows (with the synthesized legacy decision) show.
	want := []string{"pit-new", "dec-1", "m1", "m1:legacy-decision", "out-1"}
	if got := ids(); strings.Join(got, ",") != strings.Join(want, ",") {
		t.Fatalf("effective ids before retire = %v, want %v", got, want)
	}
	if _, err := e.RetireProjectMemory("persona", "pit-new", "stale", ProjectMemoryOwner, time.Now()); err != nil {
		t.Fatal(err)
	}
	if _, err := e.RetireProjectMemory("persona", "dec-1", "stale", ProjectMemoryLeader, time.Now()); err != nil {
		t.Fatal(err)
	}
	wantAfter := []string{"m1", "m1:legacy-decision", "out-1"}
	if got := ids(); strings.Join(got, ",") != strings.Join(wantAfter, ",") {
		t.Fatalf("effective ids after retire = %v, want %v", got, wantAfter)
	}
	for _, en := range e.ProjectMemoryEffective("persona") {
		if en.Text == "" || en.Kind == "" || en.RecordedAt == "" {
			t.Fatalf("entry missing fields: %+v", en)
		}
	}
}

// S1: a pitfall retired before its task is accepted must stay retired after settlement. The tombstone marks the worker
// record superseded; settlement must not treat that as "no pitfall for the todo" and rewrite the same text from the
// accepted input as a fresh accepted record.
func TestRetiredPitfallDoesNotResurrectAtAcceptance(t *testing.T) {
	e := projectMemoryEngine(t, t.TempDir())
	putMemoryProject(t, e, "persona")
	if err := e.AppendProjectMemoryBatch("persona", []ProjectMemoryRecord{
		{ID: "w/pitfall/1", TodoID: "todo-1", Agent: "a", Type: ProjectMemoryPitfall, Conclusion: "STALE-PITFALL", Verification: ProjectMemoryAgentReported},
		{ID: "w", TodoID: "todo-1", Agent: "a", Type: ProjectMemoryOutcome, Conclusion: "did it", Verification: ProjectMemoryAgentReported},
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := e.RetireProjectMemory("persona", "w/pitfall/1", "stale", ProjectMemoryOwner, time.Now()); err != nil {
		t.Fatal(err)
	}
	in := NewAcceptedProjectMemoryInput("todo-1", "a", time.Unix(1700000000, 0).UTC(), "did it", nil, []string{"STALE-PITFALL"})
	if err := e.SettleAcceptedProjectMemory("persona", in); err != nil {
		t.Fatal(err)
	}
	mem, ok := e.ProjectMemoryForDispatch("persona", 10, 10, 10)
	if !ok {
		t.Fatal("dispatch not ok after settlement")
	}
	for _, p := range mem.Pitfalls {
		if p.Conclusion == "STALE-PITFALL" {
			t.Fatalf("retired pitfall resurrected in dispatch as %s", p.ID)
		}
	}
	for _, r := range readProjectMemoryFile(t, e, "persona") {
		if r.Type == ProjectMemoryPitfall && r.Conclusion == "STALE-PITFALL" && r.Verification == ProjectMemoryAccepted {
			t.Fatalf("settlement wrote a new accepted pitfall: %+v", r)
		}
	}
}

// S1 decision counterpart: a retired decision is not rewritten from the accepted input.
func TestRetiredDecisionDoesNotResurrectAtAcceptance(t *testing.T) {
	e := projectMemoryEngine(t, t.TempDir())
	putMemoryProject(t, e, "persona")
	if err := e.AppendProjectMemoryBatch("persona", []ProjectMemoryRecord{
		{ID: "w/decision/1", TodoID: "todo-2", Agent: "a", Type: ProjectMemoryDecision, Question: "DB", Decision: "old choice", Reason: "r", Verification: ProjectMemoryAgentReported},
		{ID: "w", TodoID: "todo-2", Agent: "a", Type: ProjectMemoryOutcome, Conclusion: "done", Verification: ProjectMemoryAgentReported},
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := e.RetireProjectMemory("persona", "w/decision/1", "superseded", ProjectMemoryOwner, time.Now()); err != nil {
		t.Fatal(err)
	}
	in := NewAcceptedProjectMemoryInput("todo-2", "a", time.Unix(1700000001, 0).UTC(), "done", nil, nil)
	in.AddDecision("DB", "old choice", "r")
	if err := e.SettleAcceptedProjectMemory("persona", in); err != nil {
		t.Fatal(err)
	}
	mem, ok := e.ProjectMemoryForDispatch("persona", 10, 10, 10)
	if !ok {
		t.Fatal("dispatch not ok")
	}
	for _, d := range mem.Decisions {
		if d.Decision == "old choice" {
			t.Fatalf("retired decision resurrected in dispatch as %s", d.ID)
		}
	}
}

// The normal acceptance path still promotes a non-retired worker pitfall to an accepted record.
func TestSettlePromotesNonRetiredPitfall(t *testing.T) {
	e := projectMemoryEngine(t, t.TempDir())
	putMemoryProject(t, e, "persona")
	if err := e.AppendProjectMemoryBatch("persona", []ProjectMemoryRecord{
		{ID: "w/pitfall/1", TodoID: "todo-3", Agent: "a", Type: ProjectMemoryPitfall, Conclusion: "KEEP-PITFALL", Verification: ProjectMemoryAgentReported},
		{ID: "w", TodoID: "todo-3", Agent: "a", Type: ProjectMemoryOutcome, Conclusion: "did it", Verification: ProjectMemoryAgentReported},
	}); err != nil {
		t.Fatal(err)
	}
	in := NewAcceptedProjectMemoryInput("todo-3", "a", time.Unix(1700000002, 0).UTC(), "did it", nil, []string{"KEEP-PITFALL"})
	if err := e.SettleAcceptedProjectMemory("persona", in); err != nil {
		t.Fatal(err)
	}
	mem, ok := e.ProjectMemoryForDispatch("persona", 10, 10, 10)
	if !ok {
		t.Fatal("dispatch not ok")
	}
	found := false
	for _, p := range mem.Pitfalls {
		if p.Conclusion == "KEEP-PITFALL" {
			found = true
		}
	}
	if !found {
		t.Fatalf("non-retired pitfall was not promoted/kept: %+v", mem.Pitfalls)
	}
}

// M1: retiring a whole outcome before acceptance must not let settlement recreate the same accepted outcome, and for a
// legacy outcome with an inline decision it must not rewrite that decision either. New content and other todos keep
// working. This is the committed counterpart of the independent TestV2_S1WholeOutcomeRetiredBoundary probe.
func TestSettleRetiredWholeOutcomeDoesNotResurrect(t *testing.T) {
	for _, legacy := range []bool{false, true} {
		name := "standalone"
		if legacy {
			name = "legacy-inline-decision"
		}
		t.Run(name, func(t *testing.T) {
			e := projectMemoryEngine(t, t.TempDir())
			putMemoryProject(t, e, "proj")
			rec := ProjectMemoryRecord{ID: "m1-whole", TodoID: "todo-whole", Agent: "a", Type: ProjectMemoryOutcome,
				Conclusion: "WHOLE-OUTCOME-TEXT", Verification: ProjectMemoryAgentReported}
			if legacy {
				rec.Decision = "WHOLE-OUTCOME-DEC"
			}
			if err := e.AppendProjectMemory("proj", rec); err != nil {
				t.Fatal(err)
			}
			if _, err := e.RetireProjectMemory("proj", "m1-whole", "outcome stale", ProjectMemoryOwner, time.Now()); err != nil {
				t.Fatal(err)
			}
			in := NewAcceptedProjectMemoryInput("todo-whole", "a", time.Unix(1700001003, 0).UTC(),
				"WHOLE-OUTCOME-TEXT", nil, nil)
			if legacy {
				in.AddDecision("Q", "WHOLE-OUTCOME-DEC", "r")
			}
			if err := e.SettleAcceptedProjectMemory("proj", in); err != nil {
				t.Fatal(err)
			}
			for _, r := range readProjectMemoryFile(t, e, "proj") {
				if r.Verification == ProjectMemoryAccepted && r.Type == ProjectMemoryOutcome &&
					strings.Contains(r.Conclusion, "WHOLE-OUTCOME-TEXT") {
					t.Fatalf("retired outcome rewritten as accepted record %+v", r)
				}
				if legacy && r.Verification == ProjectMemoryAccepted && r.Type == ProjectMemoryDecision &&
					strings.Contains(r.Decision, "WHOLE-OUTCOME-DEC") {
					t.Fatalf("retired inline decision rewritten as accepted record %+v", r)
				}
			}
			mem, ok := e.ProjectMemoryForDispatch("proj", 20, 20, 20)
			if !ok {
				t.Fatal("dispatch not ok")
			}
			for _, o := range mem.Outcomes {
				if strings.Contains(o.Conclusion, "WHOLE-OUTCOME-TEXT") {
					t.Fatalf("retired outcome still dispatched: %+v", o)
				}
			}
			for _, d := range mem.Decisions {
				if strings.Contains(d.Decision, "WHOLE-OUTCOME-DEC") {
					t.Fatalf("retired inline decision still dispatched: %+v", d)
				}
			}
		})
	}

	// A genuinely new accepted outcome text is not blocked by the old tombstone.
	t.Run("new-content-still-accepted", func(t *testing.T) {
		e := projectMemoryEngine(t, t.TempDir())
		putMemoryProject(t, e, "proj")
		if err := e.AppendProjectMemory("proj", ProjectMemoryRecord{ID: "m-old", TodoID: "todo-new", Agent: "a",
			Type: ProjectMemoryOutcome, Conclusion: "OLD-TEXT", Verification: ProjectMemoryAgentReported}); err != nil {
			t.Fatal(err)
		}
		if _, err := e.RetireProjectMemory("proj", "m-old", "stale", ProjectMemoryOwner, time.Now()); err != nil {
			t.Fatal(err)
		}
		in := NewAcceptedProjectMemoryInput("todo-new", "a", time.Unix(1700001010, 0).UTC(), "NEW-TEXT", nil, nil)
		if err := e.SettleAcceptedProjectMemory("proj", in); err != nil {
			t.Fatal(err)
		}
		found := false
		for _, r := range readProjectMemoryFile(t, e, "proj") {
			if r.Verification == ProjectMemoryAccepted && r.Type == ProjectMemoryOutcome && strings.Contains(r.Conclusion, "NEW-TEXT") {
				found = true
			}
		}
		if !found {
			t.Fatal("new accepted outcome content was blocked by the old outcome tombstone")
		}
	})

	// A tombstone for another todo must not affect this todo's normal acceptance.
	t.Run("other-todo-unaffected", func(t *testing.T) {
		e := projectMemoryEngine(t, t.TempDir())
		putMemoryProject(t, e, "proj")
		if err := e.AppendProjectMemory("proj", ProjectMemoryRecord{ID: "m-other", TodoID: "todo-other", Agent: "a",
			Type: ProjectMemoryOutcome, Conclusion: "OTHER-OLD", Verification: ProjectMemoryAgentReported}); err != nil {
			t.Fatal(err)
		}
		if _, err := e.RetireProjectMemory("proj", "m-other", "stale", ProjectMemoryOwner, time.Now()); err != nil {
			t.Fatal(err)
		}
		in := NewAcceptedProjectMemoryInput("todo-mine", "a", time.Unix(1700001011, 0).UTC(), "MINE-TEXT", nil, nil)
		if err := e.SettleAcceptedProjectMemory("proj", in); err != nil {
			t.Fatal(err)
		}
		mem, _ := e.ProjectMemoryForDispatch("proj", 20, 20, 20)
		ok := false
		for _, o := range mem.Outcomes {
			if strings.Contains(o.Conclusion, "MINE-TEXT") {
				ok = true
			}
		}
		if !ok {
			t.Fatal("another todo's tombstone blocked this todo's accepted outcome")
		}
	})
}

// A genuinely new accepted inline decision is not filtered by the retired outcome's old decision.
func TestSettleNewDecisionAfterWholeOutcomeRetiredStillWritten(t *testing.T) {
	e := projectMemoryEngine(t, t.TempDir())
	putMemoryProject(t, e, "proj")
	rec := ProjectMemoryRecord{ID: "m-d", TodoID: "todo-d", Agent: "a", Type: ProjectMemoryOutcome,
		Conclusion: "OLD-OUT", Decision: "OLD-DEC", Verification: ProjectMemoryAgentReported}
	if err := e.AppendProjectMemory("proj", rec); err != nil {
		t.Fatal(err)
	}
	if _, err := e.RetireProjectMemory("proj", "m-d", "stale", ProjectMemoryOwner, time.Now()); err != nil {
		t.Fatal(err)
	}
	in := NewAcceptedProjectMemoryInput("todo-d", "a", time.Unix(1700001020, 0).UTC(), "NEW-OUT", nil, nil)
	in.AddDecision("Q2", "NEW-DEC", "reason")
	if err := e.SettleAcceptedProjectMemory("proj", in); err != nil {
		t.Fatal(err)
	}
	mem, _ := e.ProjectMemoryForDispatch("proj", 20, 20, 20)
	seenNew, seenOld := false, false
	for _, d := range mem.Decisions {
		if strings.Contains(d.Decision, "NEW-DEC") {
			seenNew = true
		}
		if strings.Contains(d.Decision, "OLD-DEC") {
			seenOld = true
		}
	}
	if !seenNew {
		t.Fatal("a genuinely new accepted decision was suppressed by the old inline-decision veto")
	}
	if seenOld {
		t.Fatal("the retired inline decision resurfaced")
	}
}

// A1: the inline-decision veto is keyed by question+choice, so a new question that happens to share a short choice
// ("Yes") is still accepted, while the exact old question+choice (with whitespace variants) stays vetoed.
func TestSettleInlineDecisionVetoUsesQuestionAndChoice(t *testing.T) {
	t.Run("different-question-same-choice-kept", func(t *testing.T) {
		e := projectMemoryEngine(t, t.TempDir())
		putMemoryProject(t, e, "proj")
		rec := ProjectMemoryRecord{ID: "m-a1", TodoID: "todo-a1", Type: ProjectMemoryOutcome, Conclusion: "out",
			Question: "Ship on Friday?", Decision: "Yes", Verification: ProjectMemoryAgentReported}
		if err := e.AppendProjectMemory("proj", rec); err != nil {
			t.Fatal(err)
		}
		if _, err := e.RetireProjectMemory("proj", "m-a1", "stale", ProjectMemoryOwner, time.Now()); err != nil {
			t.Fatal(err)
		}
		in := NewAcceptedProjectMemoryInput("todo-a1", "a", time.Unix(1700001030, 0).UTC(), "out", nil, nil)
		in.AddDecision("Use the new icon set?", "Yes", "invented")
		if err := e.SettleAcceptedProjectMemory("proj", in); err != nil {
			t.Fatal(err)
		}
		mem, _ := e.ProjectMemoryForDispatch("proj", 20, 20, 20)
		kept := false
		for _, d := range mem.Decisions {
			if strings.Contains(d.Question, "Use the new icon set") && strings.Contains(d.Decision, "Yes") {
				kept = true
			}
		}
		if !kept {
			t.Fatal("a different question sharing the choice 'Yes' was over-filtered")
		}
	})

	t.Run("same-question-choice-variants-still-vetoed", func(t *testing.T) {
		e := projectMemoryEngine(t, t.TempDir())
		putMemoryProject(t, e, "proj")
		rec := ProjectMemoryRecord{ID: "m-a1b", TodoID: "todo-a1b", Type: ProjectMemoryOutcome, Conclusion: "out",
			Question: "Ship on Friday?", Decision: "Yes", Verification: ProjectMemoryAgentReported}
		if err := e.AppendProjectMemory("proj", rec); err != nil {
			t.Fatal(err)
		}
		if _, err := e.RetireProjectMemory("proj", "m-a1b", "stale", ProjectMemoryOwner, time.Now()); err != nil {
			t.Fatal(err)
		}
		in := NewAcceptedProjectMemoryInput("todo-a1b", "a", time.Unix(1700001031, 0).UTC(), "out", nil, nil)
		in.AddDecision("  Ship on Friday?  ", "  Yes ", "r") // whitespace variants collapse to the same key
		if err := e.SettleAcceptedProjectMemory("proj", in); err != nil {
			t.Fatal(err)
		}
		for _, r := range readProjectMemoryFile(t, e, "proj") {
			if r.Type == ProjectMemoryDecision && r.Verification == ProjectMemoryAccepted &&
				strings.Contains(r.Question, "Ship on Friday") {
				t.Fatalf("exact old question+choice was written back: %+v", r)
			}
		}
	})
}

// A2: when the accepted input repeats a retired claim but a newer never-retired worker outcome holds the corrected
// claim, the seal must adopt that live conclusion instead of blanking and superseding it.
func TestSettleVetoedInputFallsBackToLiveNewerOutcome(t *testing.T) {
	e := projectMemoryEngine(t, t.TempDir())
	putMemoryProject(t, e, "proj")
	if err := e.AppendProjectMemoryBatch("proj", []ProjectMemoryRecord{
		{ID: "w-e1", TodoID: "td-e", Type: ProjectMemoryOutcome, Conclusion: "Stale claim", Verification: ProjectMemoryAgentReported},
		{ID: "w-e2", TodoID: "td-e", Type: ProjectMemoryOutcome, Conclusion: "Corrected live claim", Verification: ProjectMemoryAgentReported},
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := e.RetireProjectMemory("proj", "w-e1", "stale", ProjectMemoryOwner, time.Now()); err != nil {
		t.Fatal(err)
	}
	in := NewAcceptedProjectMemoryInput("td-e", "a", time.Unix(1700001040, 0).UTC(), "Stale claim", nil, nil)
	if err := e.SettleAcceptedProjectMemory("proj", in); err != nil {
		t.Fatal(err)
	}
	mem, _ := e.ProjectMemoryForDispatch("proj", 20, 20, 20)
	sawCorrected, sawStale := false, false
	for _, o := range mem.Outcomes {
		if strings.Contains(o.Conclusion, "Corrected live claim") {
			sawCorrected = true
		}
		if strings.Contains(o.Conclusion, "Stale claim") {
			sawStale = true
		}
	}
	if !sawCorrected {
		t.Fatal("the newer live corrected outcome was hidden by a blank seal")
	}
	if sawStale {
		t.Fatal("the retired stale claim resurfaced")
	}
}

// S6: memory writes fan out through the existing Store.change observer (the kb.changed channel) with What="memory",
// after the write locks are released.
func TestProjectMemoryWritesNotifyChange(t *testing.T) {
	e := projectMemoryEngine(t, t.TempDir())
	putMemoryProject(t, e, "persona")
	var changes []Change
	e.Changed = func(c Change) { changes = append(changes, c) }
	e.ObserveChanges()

	if err := e.AppendProjectMemory("persona", ProjectMemoryRecord{ID: "pit-1", Type: ProjectMemoryPitfall, Conclusion: "x"}); err != nil {
		t.Fatal(err)
	}
	if _, err := e.RetireProjectMemory("persona", "pit-1", "", ProjectMemoryOwner, time.Now()); err != nil {
		t.Fatal(err)
	}
	in := NewAcceptedProjectMemoryInput("todo-1", "a", time.Unix(1700000100, 0).UTC(), "done", nil, nil)
	if err := e.SettleAcceptedProjectMemory("persona", in); err != nil {
		t.Fatal(err)
	}
	want := []Change{
		{Kind: KindProject, ID: "persona", What: "memory"},
		{Kind: KindProject, ID: "persona", What: "memory"},
		{Kind: KindProject, ID: "persona", What: "memory"},
	}
	if len(changes) != len(want) {
		t.Fatalf("changes = %+v, want %+v", changes, want)
	}
	for i := range want {
		if changes[i] != want[i] {
			t.Fatalf("change %d = %+v, want %+v", i, changes[i], want[i])
		}
	}
}

// S2: the tombstone's own id is not a valid new target; retiring it is an idempotent no-op with no extra line.
func TestRetireTombstoneIDIsIdempotentNoOp(t *testing.T) {
	e := projectMemoryEngine(t, t.TempDir())
	putMemoryProject(t, e, "persona")
	if err := e.AppendProjectMemory("persona", ProjectMemoryRecord{ID: "pit-x", Type: ProjectMemoryPitfall, Conclusion: "X"}); err != nil {
		t.Fatal(err)
	}
	tomb, err := e.RetireProjectMemory("persona", "pit-x", "", ProjectMemoryOwner, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	before := len(readProjectMemoryFile(t, e, "persona"))
	tomb2, status, err := e.RetireProjectMemoryDetailed("persona", tomb.ID, "undo?", ProjectMemoryOwner, time.Now())
	if err != nil {
		t.Fatalf("retiring tombstone id: %v", err)
	}
	if status != retireStatusTombstone || tomb2.ID != tomb.ID {
		t.Fatalf("tombstone target result = %+v status %q, want the same tombstone", tomb2, status)
	}
	if after := len(readProjectMemoryFile(t, e, "persona")); after != before {
		t.Fatalf("retiring a tombstone appended a line: %d -> %d", before, after)
	}
	mem, _ := e.ProjectMemoryForDispatch("persona", 5, 5, 5)
	for _, p := range mem.Pitfalls {
		if p.Conclusion == "X" {
			t.Fatal("retiring the tombstone id resurrected pit-x")
		}
	}
}

// S3: retiring an older version already hidden by a newer record is idempotent: no new line and the live version stays.
func TestRetireSupersededOldVersionIsIdempotentNoOp(t *testing.T) {
	e := projectMemoryEngine(t, t.TempDir())
	putMemoryProject(t, e, "persona")
	if err := e.AppendProjectMemoryBatch("persona", []ProjectMemoryRecord{
		{ID: "pit-old", TodoID: "t", Type: ProjectMemoryPitfall, Conclusion: "V1"},
		{ID: "pit-new", TodoID: "t", Type: ProjectMemoryPitfall, Conclusion: "V2", SupersedesID: "pit-old", Verification: ProjectMemoryAccepted},
	}); err != nil {
		t.Fatal(err)
	}
	before := len(readProjectMemoryFile(t, e, "persona"))
	_, status, err := e.RetireProjectMemoryDetailed("persona", "pit-old", "", ProjectMemoryOwner, time.Now())
	if err != nil {
		t.Fatalf("retiring superseded record: %v", err)
	}
	if status != retireStatusHidden {
		t.Fatalf("status = %q, want %q", status, retireStatusHidden)
	}
	if after := len(readProjectMemoryFile(t, e, "persona")); after != before {
		t.Fatalf("retiring a superseded record appended a line: %d -> %d", before, after)
	}
	mem, _ := e.ProjectMemoryForDispatch("persona", 5, 5, 5)
	if len(mem.Pitfalls) != 1 || mem.Pitfalls[0].ID != "pit-new" {
		t.Fatalf("live newer version changed: %+v", mem.Pitfalls)
	}
}
