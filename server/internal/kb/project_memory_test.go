package kb

import (
	"encoding/json"
	"fmt"
	"os"
	"reflect"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"
)

func projectMemoryEngine(t *testing.T, dir string) *Engine {
	t.Helper()
	st, err := NewStore(dir)
	if err != nil {
		t.Fatal(err)
	}
	return &Engine{Store: st}
}

func putMemoryProject(t *testing.T, e *Engine, slug string) {
	t.Helper()
	if err := e.Store.PutProject(&Project{Slug: slug, Name: slug, Status: "active"}); err != nil {
		t.Fatal(err)
	}
}

// readProjectMemoryFile reads the durable JSONL itself, so the assertions do not rely on a read API hiding duplicate
// lines or not writing a field through.
func readProjectMemoryFile(t *testing.T, e *Engine, slug string) []ProjectMemoryRecord {
	t.Helper()
	raw, err := os.ReadFile(e.Store.Path(KindProject, slug, "memory.jsonl"))
	if err != nil {
		t.Fatal(err)
	}
	if len(raw) == 0 || !strings.HasSuffix(string(raw), "\n") {
		t.Fatalf("memory.jsonl is not newline-terminated JSONL: %q", raw)
	}
	lines := strings.Split(strings.TrimSuffix(string(raw), "\n"), "\n")
	out := make([]ProjectMemoryRecord, len(lines))
	for i, line := range lines {
		if err := json.Unmarshal([]byte(line), &out[i]); err != nil {
			t.Fatalf("memory.jsonl line %d is not a record: %v; %q", i+1, err, line)
		}
	}
	return out
}

// A worker outcome is appended whole to its owning project's JSONL file, including the original conclusion and links;
// another project's outcome neither changes that file nor appears in its reads.
func TestProjectMemoryAppend(t *testing.T) {
	e := projectMemoryEngine(t, t.TempDir())
	putMemoryProject(t, e, "persona")
	putMemoryProject(t, e, "other")
	record := ProjectMemoryRecord{
		ID:         "todo-7/worker-2/turn-3/item-1",
		TodoID:     "todo-7",
		Agent:      "worker-2",
		Turn:       3,
		ItemIndex:  1,
		Conclusion: "Fixed the retry loop.",
		Links:      []string{"https://github.com/o/r/pull/42", "https://github.com/o/r/issues/10219"},
		Decision:   "keep",
		Reason:     "The original conclusion still describes the result.",
	}
	if err := e.AppendProjectMemory("persona", record); err != nil {
		t.Fatal(err)
	}
	if got := e.ProjectMemory("persona", 10); !reflect.DeepEqual(got, []ProjectMemoryRecord{record}) {
		t.Fatalf("ProjectMemory = %+v, want %+v", got, record)
	}
	if got := readProjectMemoryFile(t, e, "persona"); !reflect.DeepEqual(got, []ProjectMemoryRecord{record}) {
		t.Fatalf("memory.jsonl = %+v, want one complete record %+v", got, record)
	}

	other := ProjectMemoryRecord{ID: "todo-8/worker-1/turn-1/item-0", TodoID: "todo-8", Agent: "worker-1", Turn: 1, Conclusion: "Updated docs."}
	if err := e.AppendProjectMemory("other", other); err != nil {
		t.Fatal(err)
	}
	if got := e.ProjectMemory("other", 10); !reflect.DeepEqual(got, []ProjectMemoryRecord{other}) {
		t.Fatalf("other ProjectMemory = %+v, want %+v", got, other)
	}
	if got := readProjectMemoryFile(t, e, "persona"); !reflect.DeepEqual(got, []ProjectMemoryRecord{record}) {
		t.Fatalf("owning project's memory changed: %+v", got)
	}
}

// Repeating an outcome is a no-op both in one Engine and after a new Store and Engine have only the existing disk file
// to dedupe against. The file, not just the bounded view, retains one physical record.
func TestProjectMemoryDeduplicatesAcrossReopenedEngine(t *testing.T) {
	dir := t.TempDir()
	e := projectMemoryEngine(t, dir)
	putMemoryProject(t, e, "persona")
	record := ProjectMemoryRecord{
		ID: "todo-7/worker-2/turn-3/item-1", TodoID: "todo-7", Agent: "worker-2", Turn: 3, ItemIndex: 1,
		Conclusion: "Fixed the retry loop.", Links: []string{"https://github.com/o/r/pull/42"},
	}
	for range 2 {
		if err := e.AppendProjectMemory("persona", record); err != nil {
			t.Fatal(err)
		}
	}

	reopened := projectMemoryEngine(t, dir)
	replayed := record
	replayed.Conclusion = "A replay must not replace or duplicate the recorded ID."
	if err := reopened.AppendProjectMemory("persona", replayed); err != nil {
		t.Fatal(err)
	}
	if got := readProjectMemoryFile(t, reopened, "persona"); !reflect.DeepEqual(got, []ProjectMemoryRecord{record}) {
		t.Fatalf("memory.jsonl after replay and reopen = %+v, want one record", got)
	}
	if got := reopened.ProjectMemory("persona", 10); !reflect.DeepEqual(got, []ProjectMemoryRecord{record}) {
		t.Fatalf("ProjectMemory after replay and reopen = %+v, want one record", got)
	}
}

// Reads return the latest outcomes newest first, never more than the requested bound; a non-positive bound is empty and
// a bound beyond the file's length returns every record.
func TestProjectMemoryBoundedRead(t *testing.T) {
	e := projectMemoryEngine(t, t.TempDir())
	putMemoryProject(t, e, "persona")
	for i, id := range []string{"outcome-0", "outcome-1", "outcome-2", "outcome-3"} {
		record := ProjectMemoryRecord{ID: id, TodoID: "todo-7", Agent: "worker-2", Turn: 3, ItemIndex: i, Conclusion: id}
		if err := e.AppendProjectMemory("persona", record); err != nil {
			t.Fatal(err)
		}
	}

	for _, tc := range []struct {
		limit int
		want  []string
	}{
		{limit: -1},
		{limit: 0},
		{limit: 1, want: []string{"outcome-3"}},
		{limit: 2, want: []string{"outcome-3", "outcome-2"}},
		{limit: 4, want: []string{"outcome-3", "outcome-2", "outcome-1", "outcome-0"}},
		{limit: 10, want: []string{"outcome-3", "outcome-2", "outcome-1", "outcome-0"}},
	} {
		got := e.ProjectMemory("persona", tc.limit)
		ids := make([]string, len(got))
		for i, record := range got {
			ids[i] = record.ID
		}
		if !slices.Equal(ids, tc.want) {
			t.Errorf("ProjectMemory(limit=%d) ids = %v, want %v", tc.limit, ids, tc.want)
		}
		if tc.limit >= 0 && len(got) > tc.limit {
			t.Errorf("ProjectMemory(limit=%d) returned %d records", tc.limit, len(got))
		}
	}
}

func TestProjectMemoryForDispatchSelectsEachKindAndKeepsConflicts(t *testing.T) {
	e := projectMemoryEngine(t, t.TempDir())
	putMemoryProject(t, e, "persona")
	append := func(record ProjectMemoryRecord) {
		t.Helper()
		if err := e.AppendProjectMemory("persona", record); err != nil {
			t.Fatal(err)
		}
	}
	for i := 0; i < 6; i++ {
		append(ProjectMemoryRecord{ID: fmt.Sprintf("outcome-%d", i), Type: ProjectMemoryOutcome, Conclusion: fmt.Sprintf("result-%d", i)})
	}
	for i := 0; i < 7; i++ {
		record := ProjectMemoryRecord{ID: fmt.Sprintf("decision-%d", i), Type: ProjectMemoryDecision,
			Question: "shared question", Decision: fmt.Sprintf("choice-%d", i), Reason: fmt.Sprintf("reason-%d", i),
			RecordedAt: fmt.Sprintf("2026-11-20T04:0%d:00Z", i)}
		if i == 6 {
			record.SupersedesID = "decision-0"
		}
		append(record)
	}
	for i := 0; i < 4; i++ {
		append(ProjectMemoryRecord{ID: fmt.Sprintf("pitfall-%d", i), Type: ProjectMemoryPitfall, Conclusion: fmt.Sprintf("pit-%d", i)})
	}
	got, ok := e.ProjectMemoryForDispatch("persona", 5, 5, 3)
	if !ok {
		t.Fatal("usable memory was not recognized")
	}
	ids := func(records []ProjectMemoryRecord) []string {
		out := make([]string, len(records))
		for i, record := range records {
			out[i] = record.ID
		}
		return out
	}
	if !slices.Equal(ids(got.Outcomes), []string{"outcome-5", "outcome-4", "outcome-3", "outcome-2", "outcome-1"}) {
		t.Fatalf("outcomes = %v", ids(got.Outcomes))
	}
	if !slices.Equal(ids(got.Decisions), []string{"decision-6", "decision-5", "decision-4", "decision-3", "decision-2"}) {
		t.Fatalf("effective decisions = %v", ids(got.Decisions))
	}
	if got.Decisions[0].Question != got.Decisions[1].Question || got.Decisions[0].Decision == got.Decisions[1].Decision ||
		got.Decisions[0].RecordedAt == "" || got.Decisions[1].RecordedAt == "" {
		t.Fatalf("conflicting distinct IDs or their timestamps were merged: %+v", got.Decisions[:2])
	}
	if !slices.Equal(ids(got.Pitfalls), []string{"pitfall-3", "pitfall-2", "pitfall-1"}) {
		t.Fatalf("pitfalls = %v", ids(got.Pitfalls))
	}
}

func TestProjectMemoryForDispatchReadsLegacyDecision(t *testing.T) {
	e := projectMemoryEngine(t, t.TempDir())
	putMemoryProject(t, e, "persona")
	legacy := ProjectMemoryRecord{ID: "m1", Conclusion: "finished", Decision: "keep the cap", Reason: "bounded input"}
	if err := e.AppendProjectMemory("persona", legacy); err != nil {
		t.Fatal(err)
	}
	got, ok := e.ProjectMemoryForDispatch("persona", 5, 5, 3)
	if !ok || len(got.Outcomes) != 1 || len(got.Decisions) != 1 || got.Decisions[0].ID != "m1:legacy-decision" ||
		got.Decisions[0].Decision != "keep the cap" || got.Decisions[0].RecordedAt != "" {
		t.Fatalf("legacy projection = %+v, %v", got, ok)
	}
	if _, ok := e.ProjectMemoryForDispatch("missing", 5, 5, 3); ok {
		t.Fatal("a project without memory.jsonl must use the legacy prompt")
	}
}

func TestProjectSummaryIsRuneBounded(t *testing.T) {
	e := projectMemoryEngine(t, t.TempDir())
	putMemoryProject(t, e, "persona")
	path := e.Store.Path(KindProject, "persona", "summary.md")
	if err := os.WriteFile(path, []byte(strings.Repeat("界", 8)), 0o600); err != nil {
		t.Fatal(err)
	}
	if got := e.Store.ProjectSummary("persona", 5); got != "界界界界…" || len([]rune(got)) != 5 {
		t.Fatalf("bounded summary = %q (%d runes)", got, len([]rune(got)))
	}
	if err := os.WriteFile(path, []byte("  short summary\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if got := e.Store.ProjectSummary("persona", 100); got != "short summary" {
		t.Fatalf("short summary = %q", got)
	}
	if err := os.WriteFile(path, []byte(strings.Repeat(" ", 20)+"meaningful"), 0o600); err != nil {
		t.Fatal(err)
	}
	if got := e.Store.ProjectSummary("persona", 5); got != "mean…" {
		t.Fatalf("leading whitespace hid or shortened the summary: %q", got)
	}
	if got := e.Store.ProjectSummary("missing", 100); got != "" {
		t.Fatalf("missing summary = %q", got)
	}
}

func TestProjectMemoryBatchDoesNotSpliceConcurrentExtractions(t *testing.T) {
	for i := 0; i < 20; i++ {
		e := projectMemoryEngine(t, t.TempDir())
		putMemoryProject(t, e, "persona")
		base := "todo/worker/turn/item"
		a := []ProjectMemoryRecord{
			{ID: base + "/decision/1", Type: ProjectMemoryDecision, Decision: "A1"},
			{ID: base + "/decision/2", Type: ProjectMemoryDecision, Decision: "A2"},
			{ID: base, Type: ProjectMemoryOutcome, Conclusion: "outcome A"},
		}
		b := []ProjectMemoryRecord{
			{ID: base + "/decision/1", Type: ProjectMemoryDecision, Decision: "B1"},
			{ID: base + "/pitfall/1", Type: ProjectMemoryPitfall, Conclusion: "pitfall B"},
			{ID: base, Type: ProjectMemoryOutcome, Conclusion: "outcome B"},
		}
		start := make(chan struct{})
		errs := make(chan error, 2)
		var wg sync.WaitGroup
		for _, batch := range [][]ProjectMemoryRecord{a, b} {
			wg.Add(1)
			go func() {
				defer wg.Done()
				<-start
				errs <- e.AppendProjectMemoryBatch("persona", batch)
			}()
		}
		close(start)
		wg.Wait()
		close(errs)
		for err := range errs {
			if err != nil {
				t.Fatal(err)
			}
		}
		records := e.ProjectMemory("persona", 10)
		if len(records) != 3 {
			t.Fatalf("iteration %d spliced concurrent batches: %+v", i, records)
		}
		switch records[0].Conclusion {
		case "outcome A":
			if records[1].Decision != "A2" || records[2].Decision != "A1" {
				t.Fatalf("iteration %d mixed A with another extraction: %+v", i, records)
			}
		case "outcome B":
			if records[1].Conclusion != "pitfall B" || records[2].Decision != "B1" {
				t.Fatalf("iteration %d mixed B with another extraction: %+v", i, records)
			}
		default:
			t.Fatalf("iteration %d has no complete outcome: %+v", i, records)
		}
	}
}

func TestProjectMemoryBatchRepairsTornTailBeforeRetry(t *testing.T) {
	e := projectMemoryEngine(t, t.TempDir())
	putMemoryProject(t, e, "persona")
	base := "todo/worker/turn/item"
	first := ProjectMemoryRecord{ID: base + "/decision/1", Type: ProjectMemoryDecision, Decision: "first"}
	raw, err := json.Marshal(first)
	if err != nil {
		t.Fatal(err)
	}
	path := e.Store.Path(KindProject, "persona", "memory.jsonl")
	torn := append(append(raw, '\n'), []byte(`{"id":"`+base+`/decision/2"`)...)
	if err := os.WriteFile(path, torn, 0o600); err != nil {
		t.Fatal(err)
	}
	batch := []ProjectMemoryRecord{
		first,
		{ID: base + "/decision/2", Type: ProjectMemoryDecision, Decision: "second"},
		{ID: base, Type: ProjectMemoryOutcome, Conclusion: "complete"},
	}
	if err := e.AppendProjectMemoryBatch("persona", batch); err != nil {
		t.Fatal(err)
	}
	records := e.ProjectMemory("persona", 10)
	if len(records) != 3 || records[0].ID != base || records[1].ID != base+"/decision/2" || records[2].ID != base+"/decision/1" {
		t.Fatalf("torn retry lost a record: %+v", records)
	}
	before, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := e.AppendProjectMemoryBatch("persona", batch); err != nil {
		t.Fatal(err)
	}
	after, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if string(after) != string(before) {
		t.Fatalf("completed retry appended another batch:\nbefore %q\nafter %q", before, after)
	}
}

func TestProjectMemoryForDispatchHonorsSupersedesOnOutcomeAndPitfall(t *testing.T) {
	e := projectMemoryEngine(t, t.TempDir())
	putMemoryProject(t, e, "persona")
	records := []ProjectMemoryRecord{
		{ID: "t1/a1/1/0/pitfall/1", TodoID: "t1", Type: ProjectMemoryPitfall, Conclusion: "Watch lock ordering", Verification: ProjectMemoryAgentReported, RecordedAt: "2026-12-08T01:00:00Z"},
		{ID: "t1/a1/1/0", TodoID: "t1", Type: ProjectMemoryOutcome, Conclusion: "Fixed deadlock", Verification: ProjectMemoryAgentReported, RecordedAt: "2026-12-08T01:00:00Z"},
		{ID: "accepted:t1:2026-12-08T02:00:00Z/promote/pitfall/1", TodoID: "t1", Type: ProjectMemoryPitfall, Conclusion: "Watch lock ordering", Verification: ProjectMemoryAccepted, SupersedesID: "t1/a1/1/0/pitfall/1", RecordedAt: "2026-12-08T02:00:00Z"},
		{ID: "accepted:t1:2026-12-08T02:00:00Z", TodoID: "t1", Type: ProjectMemoryOutcome, Conclusion: "Fixed deadlock", Verification: ProjectMemoryAccepted, SupersedesID: "t1/a1/1/0", RecordedAt: "2026-12-08T02:00:00Z"},
	}
	if err := e.AppendProjectMemoryBatch("persona", records); err != nil {
		t.Fatal(err)
	}
	got, ok := e.ProjectMemoryForDispatch("persona", 5, 5, 3)
	if !ok {
		t.Fatal("ProjectMemoryForDispatch returned ok=false")
	}
	if len(got.Outcomes) != 1 || got.Outcomes[0].Verification != ProjectMemoryAccepted {
		t.Fatalf("Outcomes = %+v, want 1 accepted outcome (superseded agent_reported omitted)", got.Outcomes)
	}
	if len(got.Pitfalls) != 1 || got.Pitfalls[0].Verification != ProjectMemoryAccepted {
		t.Fatalf("Pitfalls = %+v, want 1 accepted pitfall (superseded agent_reported omitted)", got.Pitfalls)
	}
}

func TestSettleAcceptedProjectMemoryPromotesIdempotentlyAndPreservesConflicts(t *testing.T) {
	dir := t.TempDir()
	e := projectMemoryEngine(t, dir)
	putMemoryProject(t, e, "persona")
	path := e.Store.Path(KindProject, "persona", "memory.jsonl")

	// Seed agent_reported worker records for todo-1 plus an unrelated conflicting decision for todo-2.
	seed := []ProjectMemoryRecord{
		{ID: "todo-2/a2/1/0/decision/1", TodoID: "todo-2", Agent: "a2", Type: ProjectMemoryDecision, Question: "Cache store", Decision: "Redis", Reason: "Shared", Verification: ProjectMemoryAgentReported, RecordedAt: "2026-12-08T00:30:00Z"},
		{ID: "todo-1/a1/1/0/decision/1", TodoID: "todo-1", Agent: "a1", Turn: 1, ItemIndex: 0, Type: ProjectMemoryDecision, Question: "Cache store", Decision: "In-memory", Reason: "Zero latency", Verification: ProjectMemoryAgentReported, RecordedAt: "2026-12-08T01:00:00Z"},
		{ID: "todo-1/a1/1/0/pitfall/1", TodoID: "todo-1", Agent: "a1", Turn: 1, ItemIndex: 0, Type: ProjectMemoryPitfall, Conclusion: "Avoid holding mu across RPC", Verification: ProjectMemoryAgentReported, RecordedAt: "2026-12-08T01:00:00Z"},
		{ID: "todo-1/a1/1/0", TodoID: "todo-1", Agent: "a1", Turn: 1, ItemIndex: 0, Type: ProjectMemoryOutcome, Conclusion: "Implemented in-memory cache", Links: []string{"https://example.com/pr/1"}, Verification: ProjectMemoryAgentReported, RecordedAt: "2026-12-08T01:00:00Z"},
	}
	if err := e.AppendProjectMemoryBatch("persona", seed); err != nil {
		t.Fatal(err)
	}
	beforeRaw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}

	doneAt := time.Date(2026, 12, 8, 2, 0, 0, 0, time.UTC)
	in := NewAcceptedProjectMemoryInput("todo-1", "a1", doneAt, "Verified in-memory cache with race tests",
		[]string{"https://example.com/pr/2", "https://example.com/pr/1"}, nil)
	in.recordedAt = doneAt
	if err := e.SettleAcceptedProjectMemory("persona", in); err != nil {
		t.Fatal(err)
	}
	afterRaw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	// Append-only: original bytes must remain an exact prefix.
	if !strings.HasPrefix(string(afterRaw), string(beforeRaw)) {
		t.Fatalf("SettleAcceptedProjectMemory rewrote existing JSONL prefix")
	}

	// Replaying after reopening Engine must be a byte-identical no-op.
	e2 := projectMemoryEngine(t, dir)
	if err := e2.SettleAcceptedProjectMemory("persona", in); err != nil {
		t.Fatal(err)
	}
	replayRaw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if string(replayRaw) != string(afterRaw) {
		t.Fatalf("replay appended duplicate settlement lines")
	}

	disp, ok := e2.ProjectMemoryForDispatch("persona", 5, 5, 3)
	if !ok {
		t.Fatal("ProjectMemoryForDispatch returned ok=false")
	}
	if len(disp.Outcomes) != 1 || disp.Outcomes[0].Verification != ProjectMemoryAccepted || disp.Outcomes[0].Agent != "a1" ||
		disp.Outcomes[0].Conclusion != "Verified in-memory cache with race tests" ||
		!slices.Equal(disp.Outcomes[0].Links, []string{"https://example.com/pr/2", "https://example.com/pr/1"}) {
		t.Fatalf("Outcomes = %+v", disp.Outcomes)
	}
	// todo-1's decision is promoted to accepted; todo-2's conflicting decision stays distinct & intact.
	if len(disp.Decisions) != 2 || disp.Decisions[0].TodoID != "todo-1" || disp.Decisions[0].Verification != ProjectMemoryAccepted ||
		disp.Decisions[1].TodoID != "todo-2" || disp.Decisions[1].Verification != ProjectMemoryAgentReported {
		t.Fatalf("Decisions = %+v", disp.Decisions)
	}
	if len(disp.Pitfalls) != 1 || disp.Pitfalls[0].Verification != ProjectMemoryAccepted || disp.Pitfalls[0].Conclusion != "Avoid holding mu across RPC" {
		t.Fatalf("Pitfalls = %+v", disp.Pitfalls)
	}

	// Direct accepted settlement when no worker records existed for todo-3.
	done3 := time.Date(2026, 12, 8, 3, 0, 0, 0, time.UTC)
	in3 := NewAcceptedProjectMemoryInput("todo-3", "a3", done3, "Shipped retry guard", nil, []string{"Reset backoff after success"})
	in3.AddDecision("Backoff", "Exponential", "Avoid storms")
	in3.recordedAt = done3
	if err := e2.SettleAcceptedProjectMemory("persona", in3); err != nil {
		t.Fatal(err)
	}
	disp3, _ := e2.ProjectMemoryForDispatch("persona", 5, 5, 3)
	if len(disp3.Outcomes) != 2 || disp3.Outcomes[0].TodoID != "todo-3" || disp3.Outcomes[0].Verification != ProjectMemoryAccepted {
		t.Fatalf("todo-3 outcome = %+v", disp3.Outcomes)
	}
	if len(disp3.Decisions) != 3 || disp3.Decisions[0].TodoID != "todo-3" || disp3.Decisions[0].Verification != ProjectMemoryAccepted || disp3.Decisions[0].Decision != "Exponential" ||
		disp3.Decisions[0].Question != "Backoff" || disp3.Decisions[0].Reason != "Avoid storms" || disp3.Decisions[0].Agent != "a3" {
		t.Fatalf("todo-3 decisions = %+v", disp3.Decisions)
	}
	if len(disp3.Pitfalls) != 2 || disp3.Pitfalls[0].TodoID != "todo-3" || disp3.Pitfalls[0].Verification != ProjectMemoryAccepted {
		t.Fatalf("todo-3 pitfalls = %+v", disp3.Pitfalls)
	}
}

func TestFormatLeaderKBMemoryDeterministicAndBounded(t *testing.T) {
	mem := ProjectMemoryDispatch{
		Decisions: []ProjectMemoryRecord{
			{ID: "d1", Question: "Auth mode", Decision: "Strict", Reason: "Fail closed", Verification: ProjectMemoryAccepted},
			{ID: "d2", Question: "Auth mode", Decision: "Strict", Reason: "Fail closed", Verification: ProjectMemoryAccepted}, // duplicate line deduped
		},
		Pitfalls: []ProjectMemoryRecord{
			{ID: "p1", Conclusion: "Check empty cwd before resolving", Verification: ProjectMemoryAgentReported},
		},
	}
	lessons := []ProjectMemoryRecord{
		{ID: "l1", Kind: LessonRepeatedMistake, Conclusion: "Run -race on all store tests", Seen: 3},
	}
	a := FormatLeaderKBMemory("persona", mem, lessons, 1536)
	b := FormatLeaderKBMemory("persona", mem, lessons, 1536)
	if !reflect.DeepEqual(a, b) || len(a) != 3 {
		t.Fatalf("FormatLeaderKBMemory non-deterministic or wrong count: a=%+v b=%+v", a, b)
	}
	if !strings.Contains(a[0].Text(), "[decision|accepted] Auth mode -> Strict (reason: Fail closed)") ||
		!strings.Contains(a[1].Text(), "[pitfall|agent_reported] Check empty cwd") ||
		!strings.Contains(a[2].Text(), "[lesson:repeated_mistake] Run -race on all store tests (seen 3x)") ||
		a[0].Source() != "project/persona/memory.jsonl#d1" || a[2].Source() != "project/persona/memory.jsonl#l1" {
		t.Fatalf("unexpected formatted entries: %+v", a)
	}
	// Strict byte bound check.
	capped := FormatLeaderKBMemory("persona", mem, lessons, 90)
	total := 0
	for _, e := range capped {
		total += len(e.Text())
	}
	if total == 0 || total > 90 {
		t.Fatalf("byte budget violated: total=%d capped=%+v", total, capped)
	}
}
