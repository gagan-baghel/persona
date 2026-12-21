package assistant

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/nwverse/persona/sdk/go/wire"
	"github.com/nwverse/persona/server/internal/assistant/memoryapp"
	"github.com/nwverse/persona/server/internal/assistant/memrecall"
	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/db"
	"github.com/nwverse/persona/server/internal/extmgr"
	"github.com/nwverse/persona/server/internal/proto"
)

// fakeMemoryReader is the extensions' manager as the memory source reads it: out for every read, counted. onRead, when set, is told the number of each read while it runs (outside f's lock).
type fakeMemoryReader struct {
	mu     sync.Mutex
	gen    uint64
	reads  int
	out    []extmgr.MemorySourceRead
	onRead func(n int)
}

func (f *fakeMemoryReader) MemorySourceReads(_ context.Context, b extmgr.MemoryReadBounds) []extmgr.MemorySourceRead {
	f.mu.Lock()
	f.reads++
	n, out, onRead := f.reads, f.out, f.onRead
	f.mu.Unlock()
	if onRead != nil {
		onRead(n)
	}
	if b.PageLimit != memoryExtensionPageLimit || b.ReadTimeout != memoryExtensionReadTimeout || b.TotalMost != memoryExtensionTotalMost ||
		b.CallTimeout != memoryExtensionCallTimeout || b.AnswerMost != memoryExtensionAnswerMost {
		return []extmgr.MemorySourceRead{{Err: errors.New("unexpected bounds")}}
	}
	return out
}

func (f *fakeMemoryReader) MemorySourcesGeneration() uint64 {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.gen
}

// readsNow is how many reads f answered, once c's background read (if any) is done.
func (f *fakeMemoryReader) readsNow(t *testing.T, c *memoryExtensionCache) int {
	t.Helper()
	waitCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := c.cache().Wait(waitCtx); err != nil {
		t.Fatal("the background read did not finish in 5s")
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.reads
}

func qaMemoryPage(entries ...wire.MemoryEntry) []wire.MemoryEntriesResult {
	return []wire.MemoryEntriesResult{{Tagged: true, Entries: entries}}
}

// Merge rules: failed source contributes nothing, untagged entries are unknown, duplicate ids keep the first.
func TestMemoryExtensionMerge(t *testing.T) {
	b, failed := memoryExtensionMerge([]extmgr.MemorySourceRead{
		{Extension: "qa-memory", Name: "QA Memory", Pages: qaMemoryPage(wire.MemoryEntry{ID: "qa-a", Text: "qa: a", Status: "active", OriginSpace: "qa-plain"})},
		{Extension: "qa-old", Name: "QA Old", Pages: []wire.MemoryEntriesResult{{Entries: []wire.MemoryEntry{
			{ID: "qa-a", Text: "qa: again", Status: "active"}, {ID: "qa-b", Text: "qa: b", Status: "active"}}}}},
		{Extension: "qa-broken", Name: "QA Broken", Err: errors.New("no answer in 5s")},
	})
	if !failed || !b.Tagged || len(b.Entries) != 2 || strings.Join(b.Names, ",") != "QA Memory,QA Old" {
		t.Fatalf("%+v failed %v", b, failed)
	}
	if got := b.assistantEntries(); got[0].ID != memoryExtensionIDPrefix+"qa-a" || got[0].OriginSpace != "qa-plain" || got[1].ID != memoryExtensionIDPrefix+"qa-b" || got[1].OriginSpace != entryTrackUnknown {
		t.Fatalf("%+v", b.Entries)
	}
	s, _ := memoryExtensionService(t, true)
	if u := s.memoryExtensionUses(context.Background(), true)(memoryExtensionBatch{Entries: b.Entries[1:]}.assistantEntries()[0]); u.Known || !u.Sensitive() {
		t.Errorf("an untagged source's entry = %+v, want not known", u)
	}
	if b, failed := memoryExtensionMerge(nil); failed || len(b.Entries) != 0 {
		t.Errorf("no sources: %+v %v", b, failed)
	}
}

// The cache reads once per minute and generation, again sooner after a read in which a source failed, and its batch is what the sources answered.
func TestMemoryExtensionCache(t *testing.T) {
	if memoryExtensionCallTimeout != 10*time.Second {
		t.Fatalf("memoryExtensionCallTimeout = %s, want 10s", memoryExtensionCallTimeout)
	}
	ctx := context.Background()
	now := time.Date(2026, 12, 4, 12, 0, 0, 0, time.UTC)
	r := &fakeMemoryReader{out: []extmgr.MemorySourceRead{{Extension: "qa-memory", Name: "QA Memory",
		Pages: qaMemoryPage(wire.MemoryEntry{ID: "qa-a", Text: "qa: a", Status: "active", Standing: true})}}}
	advance := func(d time.Duration) { r.mu.Lock(); now = now.Add(d); r.mu.Unlock() }
	c := &memoryExtensionCache{r: r, now: func() time.Time { r.mu.Lock(); defer r.mu.Unlock(); return now }}
	for range 3 {
		if b, err := c.MemoryExtensionEntries(ctx, true); err != nil || len(b.Entries) != 1 || !b.Entries[0].IsStanding() {
			t.Fatalf("%+v %v", b, err)
		}
	}
	if n := r.readsNow(t, c); n != 1 {
		t.Fatalf("read %d times within a minute, want 1", n)
	}
	r.mu.Lock()
	r.gen++
	r.mu.Unlock()
	_, _ = c.MemoryExtensionEntries(ctx, true)
	if n := r.readsNow(t, c); n != 2 {
		t.Fatalf("an extension changed: read %d times, want 2", n)
	}
	// A minute later the kept batch is used at once and read again in the background.
	advance(memoryExtensionFresh + time.Second)
	if b, err := c.MemoryExtensionEntries(ctx, true); err != nil || len(b.Entries) != 1 {
		t.Fatalf("a stale batch is used while read again: %+v %v", b, err)
	}
	if n := r.readsNow(t, c); n != 3 {
		t.Fatalf("a minute later: read %d times, want 3", n)
	}
	r.mu.Lock()
	r.out = []extmgr.MemorySourceRead{{Extension: "qa-memory", Err: errors.New("not_ready: loading")}}
	r.gen++
	r.mu.Unlock()
	if b, _ := c.MemoryExtensionEntries(ctx, true); len(b.Entries) != 0 {
		t.Fatalf("a failed source gives nothing: %+v", b)
	}
	if n := r.readsNow(t, c); n != 4 {
		t.Fatalf("a failed read: read %d times, want 4", n)
	}
	advance(memoryExtensionRetry + time.Second)
	_, _ = c.MemoryExtensionEntries(ctx, true)
	if n := r.readsNow(t, c); n != 5 {
		t.Fatalf("after a failure: read %d times, want 5", n)
	}
	// The extensions' manager is a source as soon as the service is given it; a fake that reads none is not.
	s := newTestService(t, newFakeHub())
	s.setMemorySources(struct{}{})
	if s.memoryExtension != nil {
		t.Fatal("a manager without memory sources became one")
	}
	s.setMemorySources(r)
	if _, ok := s.memoryExtension.(*memoryExtensionCache); !ok {
		t.Fatalf("source %T", s.memoryExtension)
	}
}

// Standing never waits for a cold generation; a read ending on an older generation is followed within the same wait.
func TestMemoryExtensionCacheNoWaitAndGeneration(t *testing.T) {
	ctx := context.Background()
	r := &fakeMemoryReader{out: []extmgr.MemorySourceRead{{Extension: "qa-memory", Name: "QA Memory",
		Pages: qaMemoryPage(wire.MemoryEntry{ID: "qa-a", Text: "qa: a", Status: "active", Standing: true})}}}
	c := &memoryExtensionCache{r: r}
	if b := c.CachedMemoryExtensionEntries(ctx); len(b.Entries) != 0 {
		t.Fatalf("no batch yet: %+v", b)
	}
	if n := r.readsNow(t, c); n != 1 {
		t.Fatalf("the standing context started %d reads, want 1", n)
	}
	if b := c.CachedMemoryExtensionEntries(ctx); len(b.Entries) != 1 {
		t.Fatalf("the next message: %+v", b)
	}
	// An extension changes while the next read runs: that read is of the older generation, so a second is made.
	r.mu.Lock()
	r.gen++
	r.onRead = func(n int) {
		if n == 2 {
			r.mu.Lock()
			r.gen++
			r.mu.Unlock()
		}
	}
	r.mu.Unlock()
	if b, err := c.MemoryExtensionEntries(ctx, true); err != nil || len(b.Entries) != 1 {
		t.Fatalf("after a change during the read: %+v %v", b, err)
	}
	if n := r.readsNow(t, c); n != 3 {
		t.Fatalf("read %d times, want 3 (the one of the older generation, then the current)", n)
	}
}

func TestDecisionsQueryMemoryTags(t *testing.T) {
	s, _, st, _ := memoryAssembleService(t)
	s.memoryEntries = &memEntrySource{}
	s.setStore(func() Store { return &entriesMemStore{infoCategoryMemStore: st} })
	page := wire.MemoryEntriesResult{Tagged: true, Entries: []wire.MemoryEntry{
		{ID: "qa-workflow", Text: "qa: release checks include a rollback rehearsal", Facet: "workflow", Subjects: []string{"project-alpha"}, Status: "active"},
		{ID: "qa-unrelated", Text: "qa: prepare a weekly note", Facet: "judgement", Status: "active"},
		{ID: "qa-finance", Text: "qa: private budget", Facet: "workflow", Categories: []string{categoryFinance}, OriginSpace: "qa-finance", Status: "active"},
	}}
	s.memoryExtension = &memExtensionSource{batch: memoryExtensionBatchOf([]wire.MemoryEntriesResult{page})}
	for _, tc := range []struct{ tag, want string }{
		{"workflow", "qa-workflow"}, {"WORKFLOW", "qa-workflow"}, {"judgement", "qa-unrelated"},
		{"release rollback", "qa-workflow"}, {"  ROLLBACK \t RELEASE  ", "qa-workflow"},
		{"project-al", "qa-workflow"}, {"project-al workflow rollback", "qa-workflow"},
		{"release absent", "qa-workflow"}, {"nonexistent", ""}, {"finance", ""},
	} {
		t.Run(tc.tag, func(t *testing.T) {
			args, _ := json.Marshal(map[string]string{"tag": tc.tag})
			raw, err := s.toolEntries(t.Context(), "qa-machine", "qa-main", "decisions_query", args)
			if err != nil {
				t.Fatal(err)
			}
			mem, _ := parseRecalledMemory(t, raw)
			if tc.want == "" {
				if len(mem) != 0 {
					t.Fatalf("unrelated or hidden entries returned: %s", raw)
				}
			} else if len(mem) != 1 || mem[0].ID != memoryExtensionIDPrefix+tc.want {
				t.Fatalf("tag %q: %s", tc.tag, raw)
			}
		})
	}
	// An explicit category filter does not grant the category. Once granted, the mapped category is searchable.
	if err := s.tagConversation(t.Context(), "qa-main", []string{categoryFinance}, infoTaggedByModel, ""); err != nil {
		t.Fatal(err)
	}
	raw, err := s.toolEntries(t.Context(), "qa-machine", "qa-main", "decisions_query", json.RawMessage(`{"tag":"FINANCE workflow"}`))
	if err != nil {
		t.Fatal(err)
	}
	if mem, _ := parseRecalledMemory(t, raw); len(mem) != 2 || mem[0].ID != memoryExtensionIDPrefix+"qa-finance" || mem[1].ID != memoryExtensionIDPrefix+"qa-workflow" {
		t.Fatalf("category recall: %s", raw)
	}
	for _, args := range []string{`{"tag":"workflow","by":"user"}`, `{"tag":"workflow","trust":"user_verbatim"}`, `{"tag":"workflow","status":"superseded"}`} {
		raw, err := s.toolEntries(t.Context(), "qa-machine", "qa-main", "decisions_query", json.RawMessage(args))
		if err != nil {
			t.Fatal(err)
		}
		if mem, omitted := parseRecalledMemory(t, raw); len(mem) != 0 || omitted != "ledger_filters" {
			t.Fatalf("filter semantics: %s", raw)
		}
	}
}

// decisions_query carries the memory extension's entries in its memory field: the main space's and general ones, on the first page only, and none when a filter the extension's entries have no field for is asked.
func TestDecisionsQueryMemoryField(t *testing.T) {
	ctx := context.Background()
	s, _, st, _ := memoryAssembleService(t)
	s.memoryEntries = &memEntrySource{}
	s.memoryExtension = &memExtensionSource{batch: memoryExtensionBatch{Entries: extQAEntries(), Tagged: true}}
	main := entryQAMain
	main.Type = "decision"
	ledger := &entriesMemStore{infoCategoryMemStore: st, entries: []proto.AssistantEntry{main}}
	s.setStore(func() Store { return ledger })
	memory := func(args string) string {
		t.Helper()
		raw, err := s.toolEntries(ctx, "qa-machine", "qa-main", "decisions_query", json.RawMessage(args))
		if err != nil {
			t.Fatal(err)
		}
		var out struct {
			Entries       []proto.AssistantEntry `json:"entries"`
			Memory        []recalledMemory       `json:"memory"`
			MemoryOmitted string                 `json:"memory_omitted"`
		}
		if err := json.Unmarshal([]byte(raw), &out); err != nil || out.Entries == nil {
			t.Fatalf("decisions_query = %s (%v)", raw, err)
		}
		wantOmitted := args == `{"by":"user"}` || args == `{"trust":"user_verbatim"}` || args == `{"status":"superseded"}`
		if (out.MemoryOmitted == "ledger_filters") != wantOmitted {
			t.Errorf("%s: memory_omitted = %q", args, out.MemoryOmitted)
		}
		var ids []string
		for _, m := range out.Memory {
			if m.Text == "" {
				t.Errorf("an entry without its text: %+v", m)
			}
			ids = append(ids, m.ID)
		}
		return strings.Join(ids, ",")
	}
	want := extID(extQAPlain) + "," + extID(extQAMain)
	for _, args := range []string{`{}`, `{"status":"active"}`} {
		if got := memory(args); got != want {
			t.Errorf("%s: memory = %s, want %s", args, got, want)
		}
	}
	for _, args := range []string{`{"by":"user"}`, `{"trust":"user_verbatim"}`, `{"status":"superseded"}`} {
		if got := memory(args); got != "" {
			t.Errorf("%s: memory = %s, want none", args, got)
		}
	}
}

// A main-space conversation's context carries the standing section on the owner's computer, never the finance entry from qa-finance, and nothing on another computer.
func TestContextStandingMemory(t *testing.T) {
	ctx := context.Background()
	s, _ := memoryExtensionService(t, true)
	got := s.Context(ctx, ContextParams{MachineID: "qa-machine", SessionID: "qa-main"}).Text
	if !strings.Contains(got, extQAMain.Text) || strings.Contains(got, extQAFinance.Text) {
		t.Errorf("context = %q", got)
	}
	if got := s.Context(ctx, ContextParams{MachineID: "qa-other", SessionID: "qa-main"}).Text; strings.Contains(got, extQAMain.Text) {
		t.Errorf("another computer = %q", got)
	}
}

func TestMemoryExtensionStandingOnlyStanding(t *testing.T) {
	ctx := context.Background()
	s, src := memoryExtensionService(t, true)
	named := extQAPlain
	named.Standing = false
	src.batch.Entries = qaSourceEntries(named, extQAMain)
	a, err := s.standingMemory(ctx, "qa-main")
	if err != nil || !slices.Equal(entryIDList(a.Entries), []string{extID(extQAMain)}) {
		t.Errorf("standing = %s (%v), want only the standing entry", entryIDList(a.Entries), err)
	}
	if got := s.standingMemorySection(ctx, "qa-machine", "qa-main"); strings.Contains(got, named.Text) || !strings.Contains(got, extQAMain.Text) {
		t.Errorf("standing section = %q", got)
	}
	var ids []string
	for _, m := range s.recallExtensionMemory(ctx, "qa-main", "", "") {
		ids = append(ids, m.ID)
	}
	if got, want := strings.Join(ids, ","), extID(named)+","+extID(extQAMain); got != want {
		t.Errorf("recall = %s, want %s", got, want)
	}
}

// The main conversation's standing context: the main space's and general standing entries, never the finance one from qa-finance; nothing on a computer that is not the owner's, and nothing without a source or when it failed.
func TestStandingMemorySection(t *testing.T) {
	ctx := context.Background()
	s, src := memoryExtensionService(t, true)
	got := s.standingMemorySection(ctx, "qa-machine", "qa-main")
	if !strings.Contains(got, extQAPlain.Text) || !strings.Contains(got, extQAMain.Text) || strings.Contains(got, extQAFinance.Text) ||
		strings.Contains(got, extQAFinanceUntagged.Text) || strings.Contains(got, extQAUnknown.Text) {
		t.Errorf("main standing = %q", got)
	}
	if got := s.withStandingMemory(ctx, "qa-machine", "qa-main", "- 现在：qa"); !strings.HasPrefix(got, "- 现在：qa\n- ") || !strings.HasSuffix(got, "\n") {
		t.Errorf("after the snapshot = %q", got)
	}
	if got := s.withStandingMemory(ctx, "qa-other", "qa-main", "- 现在：qa"); got != "- 现在：qa" {
		t.Errorf("another computer = %q", got)
	}
	src.batch = memoryExtensionBatch{}
	if got := s.withStandingMemory(ctx, "qa-machine", "qa-main", "- 现在：qa"); got != "- 现在：qa" {
		t.Errorf("no entries = %q", got)
	}
	s.memoryExtension = &memoryExtensionCache{r: &fakeMemoryReader{out: []extmgr.MemorySourceRead{{Extension: "qa-memory", Err: errors.New("no answer in 5s")}}}}
	if got := s.standingMemorySection(ctx, "qa-machine", "qa-main"); got != "" {
		t.Errorf("a failed source = %q", got)
	}
	s.memoryExtension = nil
	if got := s.standingMemorySection(ctx, "qa-machine", "qa-main"); got != "" {
		t.Errorf("no source = %q", got)
	}
}

func TestGoldenStandingMemory(t *testing.T) {
	ctx := context.Background()
	for _, locale := range []string{"zh-Hans", "en", "ja"} {
		s, f, _, _ := memoryAssembleService(t)
		f.mu.Lock()
		f.hello.Locale = locale
		f.mu.Unlock()
		s.memoryEntries = &memEntrySource{}
		s.memoryExtension = &memExtensionSource{batch: memoryExtensionBatch{Entries: extQAEntries(), Tagged: true}}
		golden(t, "memory_standing."+locale, s.standingMemorySection(ctx, "qa-machine", "qa-main"))
	}
}

// A recall returns the extension's finance entry only once the conversation carries finance, the one from an unknown space never; a tag keeps the entries that name it.
func TestRecallExtensionMemory(t *testing.T) {
	ctx := context.Background()
	s, _ := memoryExtensionService(t, true)
	ids := func(tag string) string {
		var out []string
		for _, m := range s.recallExtensionMemory(ctx, "qa-main", tag, "") {
			out = append(out, m.ID)
		}
		return strings.Join(out, ",")
	}
	if got, want := ids(""), extID(extQAPlain)+","+extID(extQAMain); got != want {
		t.Errorf("without finance = %s, want %s", got, want)
	}
	if got := ids("envelope"); got != "" {
		t.Errorf("a finance tag without finance = %s", got)
	}
	if err := s.tagConversation(ctx, "qa-main", []string{categoryFinance}, infoTaggedByModel, ""); err != nil {
		t.Fatal(err)
	}
	if got := ids(""); !strings.Contains(got, extID(extQAFinance)) || strings.Contains(got, extID(extQAUnknown)) {
		t.Errorf("with finance = %s", got)
	}
	if got, want := ids("Envelope"), extID(extQAFinance); got != want {
		t.Errorf("tag = %s, want %s", got, want)
	}
}

func TestAgentStartMemory(t *testing.T) {
	ctx := context.Background()
	s, _ := memoryExtensionService(t, true)
	query := "qa: prepare the quarterly budget envelope totals and the weekly report bullet points"
	got := s.agentStartMemory(ctx, "qa-machine", query)
	if !strings.Contains(got, extQAMain.Text) || strings.Contains(got, extQAFinance.Text) || strings.Contains(got, extQAFinanceUntagged.Text) {
		t.Errorf("agent start = %q", got)
	}
	if got := s.agentStartMemory(ctx, "qa-other", query); got != "" {
		t.Errorf("another computer = %q", got)
	}
	if got := s.withProjectContextForTodo(ctx, "qa-machine", "", "", Todo{}, query); !strings.HasSuffix(got, "\n\n"+query) || !strings.Contains(got, extQAMain.Text) {
		t.Errorf("first message = %q", got)
	}
	on := true
	setSettings(t, s, func(v *Settings) { v.MemoryApplicability, v.MemoryHandoffStanding = &on, &on })
	if got := s.agentStartMemory(ctx, "qa-machine", "an unrelated task"); !strings.Contains(got, extQAPlain.Text) || !strings.Contains(got, extQAMain.Text) || strings.Contains(got, extQAFinance.Text) {
		t.Errorf("standing agent start = %q", got)
	}
}

// The Inbox's helper is given the general entries the item bears on under the extension's name, never a sensitive one.
func TestInboxMemoryContext(t *testing.T) {
	ctx := context.Background()
	s, src := memoryExtensionService(t, true)
	src.batch.Names = []string{"QA Memory"}
	blocks := s.inboxMemoryContext(ctx, "qa: can you send the quarterly budget envelope totals, and the weekly report bullet points")
	if len(blocks) != 1 || blocks[0].Name != "QA Memory" || blocks[0].Text != "- "+extQAMain.Text {
		t.Errorf("Inbox = %+v", blocks)
	}
	src.batch = memoryExtensionBatch{}
	if blocks := s.inboxMemoryContext(ctx, "qa: the weekly report bullet points"); len(blocks) != 0 {
		t.Errorf("no entries = %+v", blocks)
	}
}

// A targeted recall reaches the last page of a large source after it passes through mapping, the shared cache and the public tool handler. The output budget is applied after the tag match, not to a prefix of the source.
func TestDecisionsQueryMemoryBeyondFirstThousand(t *testing.T) {
	s, _, st, _ := memoryAssembleService(t)
	s.memoryEntries = &memEntrySource{}
	s.setStore(func() Store { return &entriesMemStore{infoCategoryMemStore: st} })
	var pages []wire.MemoryEntriesResult
	for start := 0; start < 24001; start += 200 {
		page := wire.MemoryEntriesResult{Tagged: true}
		for i := start; i < min(start+200, 24001); i++ {
			e := wire.MemoryEntry{ID: fmt.Sprintf("qa-%d", i), Text: "qa: unrelated filler", Status: "active"}
			if i == 24000 {
				e.Text, e.Subjects = "qa: late project entry", []string{"qa-late-project"}
			}
			page.Entries = append(page.Entries, e)
		}
		pages = append(pages, page)
	}
	s.memoryExtension = &memoryExtensionCache{r: &fakeMemoryReader{out: []extmgr.MemorySourceRead{{Pages: pages}}}}
	raw, err := s.toolEntries(t.Context(), "qa-machine", "qa-main", "decisions_query", json.RawMessage(`{"tag":"qa-late-project"}`))
	if err != nil {
		t.Fatal(err)
	}
	if mem, _ := parseRecalledMemory(t, raw); len(mem) != 1 || mem[0].ID != memoryExtensionIDPrefix+"qa-24000" {
		t.Fatalf("late entry not recalled: %s", raw)
	}
}

// decisions_query ranks full-term matches first, backfills remaining budget by multi-term hit count, subject weight and entry rank, skips entries that would exceed memoryRecallMax, and never leaks sensitive entries.
func TestDecisionsQueryMemoryRankedFallbackAndBudget(t *testing.T) {
	s, _, st, _ := memoryAssembleService(t)
	s.memoryEntries = &memEntrySource{}
	s.setStore(func() Store { return &entriesMemStore{infoCategoryMemStore: st} })
	page := wire.MemoryEntriesResult{Tagged: true, Entries: []wire.MemoryEntry{
		{ID: "qa-full", Text: "qa: deploy atlas rollback checklist", Subjects: []string{"atlas"}, Rank: 400, Status: "active"},
		{ID: "qa-two-high", Text: "qa: deploy atlas notes", Subjects: []string{"atlas"}, Rank: 900, Status: "active"},
		{ID: "qa-two-low", Text: "qa: deploy atlas legacy", Rank: 200, Status: "active"},
		{ID: "qa-one-high", Text: "qa: rollback procedure", Rank: 850, Status: "active"},
		{ID: "qa-huge", Text: "qa: atlas " + strings.Repeat("x", memoryRecallMax), Subjects: []string{"atlas"}, Rank: 999, Status: "active"},
		{ID: "qa-sensitive", Text: "qa: deploy atlas rollback secret", Subjects: []string{"atlas"}, Categories: []string{categoryFinance}, OriginSpace: "qa-finance", Rank: 999, Status: "active"},
	}}
	s.memoryExtension = &memExtensionSource{batch: memoryExtensionBatchOf([]wire.MemoryEntriesResult{page})}
	raw, err := s.toolEntries(t.Context(), "qa-machine", "qa-main", "decisions_query", json.RawMessage(`{"tag":"atlas deploy rollback"}`))
	if err != nil {
		t.Fatal(err)
	}
	got, _ := parseRecalledMemoryIDs(t, raw)
	want := []string{"qa-full", "qa-two-high", "qa-two-low", "qa-one-high"}
	if !slices.Equal(got, want) {
		t.Fatalf("order = %v, want %v (raw=%s)", got, want, raw)
	}
}

func parseRecalledMemory(t *testing.T, raw string) ([]recalledMemory, string) {
	t.Helper()
	var out struct {
		Memory        []recalledMemory `json:"memory"`
		MemoryOmitted string           `json:"memory_omitted"`
	}
	if err := json.Unmarshal([]byte(raw), &out); err != nil {
		t.Fatalf("unmarshal decisions_query output %q: %v", raw, err)
	}
	return out.Memory, out.MemoryOmitted
}

func parseRecalledMemoryIDs(t *testing.T, raw string) ([]string, string) {
	t.Helper()
	mem, omitted := parseRecalledMemory(t, raw)
	ids := make([]string, len(mem))
	for i, m := range mem {
		ids[i] = strings.TrimPrefix(m.ID, memoryExtensionIDPrefix)
	}
	return ids, omitted
}

// End-to-end ledger and project-matching wiring: Context() turnGen/dedup, Ack/RecoveryOnly no-op, and leader project fallback.
func TestContextTurnDedupAndLeaderFallback(t *testing.T) {
	ctx := context.Background()
	s, _, st, _ := memoryAssembleService(t)
	s.memoryEntries = &memEntrySource{}
	s.setStore(func() Store { return &entriesMemStore{infoCategoryMemStore: st} })
	setSettings(t, s, func(v *Settings) { v.Main = "qa-main"; v.Leaders = []string{"qa-lead"} })
	s.noteConversationSpaces(ctx, []db.ConversationSpace{{MachineID: "qa-machine", SessionID: "qa-lead", Space: ""}})
	_ = st.AddInfoCategories(ctx, db.InfoCategoryConversation, "qa-lead", []string{infoNoneTagged}, infoTaggedByModel, "")
	s.directions.mu.Lock()
	s.directions.loaded, s.directions.m = true, map[string]*direction{"qa-lead": {Project: "proj-alpha"}}
	s.directions.mu.Unlock()
	portrait := "portrait:dim:guardrails:01234567"
	page := wire.MemoryEntriesResult{Tagged: true, Entries: []wire.MemoryEntry{
		{ID: portrait, Text: "preferred style", Subjects: []string{"track:portrait"}, Rank: 620, Status: "active"},
		{ID: "qa-stand", Text: "deploy standing baseline rule", Standing: true, Rank: 950, Status: "active"},
		{ID: "qa-ent", Text: "deploy proj-alpha bare note", Subjects: []string{"proj-alpha"}, Rank: 850, Status: "active"},
		{ID: "qa-alpha-pref", Text: "deploy proj-alpha scoped rule", Subjects: []string{"scope:project:proj-alpha"}, Rank: 800, Status: "active"},
		{ID: "qa-beta", Text: "deploy proj-beta scoped rule", Subjects: []string{"scope:project:proj-beta"}, Rank: 900, Status: "active"},
		{ID: "qa-global", Text: "deploy global checklist", Subjects: []string{"scope:global"}, Rank: 700, Status: "active"},
	}}
	s.memoryExtension = &memExtensionSource{batch: memoryExtensionBatchOf([]wire.MemoryEntriesResult{page})}
	queryIDs := func(session, args string) []string {
		t.Helper()
		raw, err := s.toolEntries(ctx, "qa-machine", session, "decisions_query", json.RawMessage(args))
		if err != nil {
			t.Fatal(err)
		}
		ids, _ := parseRecalledMemoryIDs(t, raw)
		return ids
	}
	for _, channel := range []string{"portrait", "life", "people", "all"} {
		got := queryIDs("qa-lead", fmt.Sprintf(`{"channel":%q,"limit":1}`, channel))
		if !slices.Contains(got, portrait) || (channel == "all") != slices.Contains(got, "qa-beta") {
			t.Fatalf("leader %s: %v", channel, got)
		}
	}
	if got := queryIDs("qa-lead", `{"channel":"auto"}`); slices.Contains(got, portrait) || slices.Contains(got, "qa-beta") {
		t.Fatalf("bound auto: %v", got)
	}
	// Leader fallback before Context(): excludes qa-beta, boosts both bare and prefix proj-alpha entries above standing.
	if got, want := queryIDs("qa-lead", `{"tag":"deploy"}`), []string{"qa-ent", "qa-alpha-pref", "qa-stand", "qa-global"}; !slices.Equal(got, want) {
		t.Fatalf("leader auto-fallback recall = %v, want %v", got, want)
	}
	// Main chat without explicit project does not infer a project and keeps qa-beta.
	if got := queryIDs("qa-main", `{"tag":"deploy"}`); !slices.Contains(got, "qa-beta") {
		t.Fatalf("main recall unexpectedly excluded qa-beta: %v", got)
	}
	// Main Context() starts turn 1, seeds standing + entity; Ack and RecoveryOnly keep turnGen unchanged.
	s.Context(ctx, ContextParams{MachineID: "qa-machine", SessionID: "qa-main", Query: "check proj-alpha"})
	s.Context(ctx, ContextParams{MachineID: "qa-machine", SessionID: "qa-main", Ack: []assistantwire.ViewErrorReceipt{{ItemID: "v1"}}})
	s.Context(ctx, ContextParams{MachineID: "qa-machine", SessionID: "qa-main", RecoveryOnly: true, RecoveryID: "r1"})
	if gen := s.live.turnRecall.SessionGen("qa-main"); gen != 1 {
		t.Fatalf("main turnGen = %d, want 1", gen)
	}
	if got, want := queryIDs("qa-main", `{"tag":"deploy"}`), []string{"qa-beta", "qa-alpha-pref", "qa-global"}; !slices.Equal(got, want) {
		t.Fatalf("main turn 1 recall = %v, want %v", got, want)
	}
	if got := queryIDs("qa-main", `{"tag":"deploy"}`); len(got) != 0 {
		t.Fatalf("main turn 1 repeat recall = %v, want empty", got)
	}
	// Next Context() increments turnGen and resets turn dedup while re-seeding standing.
	s.Context(ctx, ContextParams{MachineID: "qa-machine", SessionID: "qa-main", Query: "general status"})
	if gen := s.live.turnRecall.SessionGen("qa-main"); gen != 2 {
		t.Fatalf("main turn 2 gen = %d, want 2", gen)
	}
	if got := queryIDs("qa-main", `{"tag":"deploy"}`); slices.Contains(got, "qa-stand") || !slices.Contains(got, "qa-beta") {
		t.Fatalf("main turn 2 recall = %v", got)
	}
	// Leader Context() delivers standing + leader project (bare & prefix); decisions_query skips them and excludes qa-beta.
	s.Context(ctx, ContextParams{MachineID: "qa-machine", SessionID: "qa-lead"})
	if got, want := queryIDs("qa-lead", `{"tag":"deploy"}`), []string{"qa-global"}; !slices.Equal(got, want) {
		t.Fatalf("leader turn 1 recall = %v, want %v", got, want)
	}
}

// A leader's rulebooks (the rulebooks component's LeaderSection) key the turn's dedup as the memory sections check it
// (normalizeMemoryLine), read the personal rules only on the owner's computer (ownersPersonal) and take the project of
// the leader's direction while it is open. Outside a turn's dedup (leaderRulebooksSection) it is the same text.
func TestLeaderRulebooksKeyTheTurnAsTheMemorySections(t *testing.T) {
	ctx := context.Background()
	s, f, st, _ := memoryAssembleService(t)
	f.setSessions("qa-machine", proto.Session{SessionID: "qa-lead", MachineID: "qa-machine", Assistant: true, Status: proto.StatusIdle})
	if _, err := s.makeDirection(ctx, "qa-lead", "", "", ""); err != nil {
		t.Fatal(err)
	}
	leader := assistantwire.RulebookAudience{Roles: []string{"leader"}, InjectSnapshot: true}
	alphaOnly := assistantwire.RulebookAudience{Roles: []string{"leader"}, Project: "proj-alpha", InjectSnapshot: true}
	setSettings(t, s, func(v *Settings) {
		v.Rulebooks = []assistantwire.RulebookConfig{{Slug: "lead", Title: "Lead", Audience: leader}, {Slug: "alpha", Title: "Alpha", Audience: alphaOnly}}
	})
	rule := func(id, book, text string) proto.AssistantEntry {
		return proto.AssistantEntry{ID: proto.AssistantEntryID(id), Type: "rule", Status: "active", Text: text, Rule: &proto.AssistantEntryRule{Rulebook: book, Key: id}}
	}
	review, own, alpha := rule("qa-review", "lead", "Check  the REVIEW\n date."), rule("qa-own", "lead", "An  OWN rule."), rule("qa-alpha", "alpha", "An ALPHA  rule.")
	review.Rule.CompactText, own.Scope.Personal = "**Review**  FIRST", true
	entries := []proto.AssistantEntry{review, own, alpha}
	s.setStore(func() Store { return &entriesMemStore{infoCategoryMemStore: st, entries: entries} })
	ended := time.Now()
	for _, c := range []struct {
		machine        string
		endedAt        *time.Time
		personal, proj bool
	}{{"qa-machine", nil, true, true}, {"other-box", nil, false, true}, {"qa-machine", &ended, true, false}} {
		s.directions.mu.Lock()
		s.directions.m["qa-lead"].Project, s.directions.m["qa-lead"].EndedAt = "proj-alpha", c.endedAt
		s.directions.mu.Unlock()
		dedup := memrecall.NewTurnDedup()
		text := s.leaderRulebooksSectionWith(ctx, c.machine, "qa-lead", dedup)
		if plain := s.leaderRulebooksSection(ctx, c.machine, "qa-lead"); plain != text {
			t.Errorf("%s, direction ended %v: the section without a turn's dedup is\n%s\nwant\n%s", c.machine, c.endedAt != nil, plain, text)
		}
		for key, want := range map[[2]string]bool{
			{"qa-review", ""}: true, {"", normalizeMemoryLine(review.Text)}: true, {"", normalizeMemoryLine(review.Rule.CompactText)}: true,
			{"qa-own", ""}: c.personal, {"", normalizeMemoryLine(own.Text)}: c.personal,
			{"qa-alpha", ""}: c.proj, {"", normalizeMemoryLine(alpha.Text)}: c.proj,
		} {
			if dedup.Has(key[0], key[1]) != want {
				t.Errorf("%s, direction ended %v: dedup has %q is %v, want %v:\n%s", c.machine, c.endedAt != nil, key, !want, want, text)
			}
		}
	}
}

// Project recall excludes other scope:project tags, boosts matching ones and leaves global entries unchanged.
func TestRecallExtensionMemoryProjectFilteringAndBoost(t *testing.T) {
	ctx := context.Background()
	s, _, st, _ := memoryAssembleService(t)
	s.memoryEntries = &memEntrySource{}
	s.setStore(func() Store { return &entriesMemStore{infoCategoryMemStore: st} })

	page := wire.MemoryEntriesResult{Tagged: true, Entries: []wire.MemoryEntry{
		{ID: "qa-beta", Text: "qa: deploy alpha checklist from beta", Subjects: []string{"deploy", "scope:project:beta"}, Rank: 950, Status: "active"},
		{ID: "qa-alpha-prefix", Text: "qa: deploy checklist for alpha-v2", Subjects: []string{"scope:project:alpha-v2"}, Rank: 940, Status: "active"},
		{ID: "qa-global-high", Text: "qa: deploy global high rule", Subjects: []string{"scope:global"}, Rank: 950, Status: "active"},
		{ID: "qa-alpha-boost", Text: "qa: deploy pipeline for alpha", Subjects: []string{"SCOPE:PROJECT: Alpha "}, Rank: 800, Status: "active"},
		{ID: "qa-alpha-below", Text: "qa: deploy note below global threshold", Subjects: []string{"scope:project:alpha", "scope:project:ALPHA"}, Rank: 740, Status: "active"},
		{ID: "qa-multi-tag", Text: "qa: deploy shared alpha and beta runbook", Subjects: []string{"scope:project:beta", "scope:project:alpha"}, Rank: 780, Status: "active"},
		{ID: "qa-empty-scope", Text: "qa: deploy entry with empty project tag", Subjects: []string{"scope:project:", "scope:global"}, Rank: 720, Status: "active"},
		{ID: "qa-global-low", Text: "qa: deploy global low rule", Rank: 700, Status: "active"},
	}}
	s.memoryExtension = &memExtensionSource{batch: memoryExtensionBatchOf([]wire.MemoryEntriesResult{page})}

	idsOf := func(tag, project string) []string {
		var ids []string
		for _, m := range s.recallExtensionMemory(ctx, "qa-main", tag, project) {
			ids = append(ids, strings.TrimPrefix(m.ID, memoryExtensionIDPrefix))
		}
		return ids
	}

	// 1. Empty and whitespace-only project keep identical baseline behavior (beta stays and ranks by score/rank).
	baseNoTag := idsOf("", "")
	if got := idsOf("", "  \t "); !slices.Equal(got, baseNoTag) {
		t.Fatalf("whitespace project changed no-tag recall: %v vs %v", got, baseNoTag)
	}
	if !slices.Contains(baseNoTag, "qa-beta") || !slices.Contains(baseNoTag, "qa-alpha-boost") {
		t.Fatalf("empty project dropped entries: %v", baseNoTag)
	}
	baseWithTag := idsOf("deploy", "")
	if got := idsOf("deploy", "   "); !slices.Equal(got, baseWithTag) {
		t.Fatalf("whitespace project changed tagged recall: %v vs %v", got, baseWithTag)
	}
	if len(baseWithTag) == 0 || baseWithTag[0] != "qa-beta" {
		t.Fatalf("baseline top deploy match = %v, want qa-beta first", baseWithTag)
	}

	// 2. Non-empty project ("  AlPhA ") excludes beta/alpha-v2, boosts alpha by +200 once, preserves global/empty-scope and multi-tag matches.
	wantTagged := []string{"qa-alpha-boost", "qa-multi-tag", "qa-global-high", "qa-alpha-below", "qa-empty-scope", "qa-global-low"}
	if got := idsOf("deploy", "  AlPhA "); !slices.Equal(got, wantTagged) {
		t.Fatalf("tagged project recall = %v, want %v", got, wantTagged)
	}
	// 3. Empty tag with non-empty project still filters out other projects and applies the +200 boost.
	if got := idsOf("", "alpha"); !slices.Equal(got, wantTagged) {
		t.Fatalf("no-tag project recall = %v, want %v", got, wantTagged)
	}
	// 3b. Opt-in PERSONA_MEMRECALL_SNR=1 routes through memrecall.SelectRecall (MatchTier 3 project match beats higher-rank Tier 1 global).
	t.Run("snr_switch_on", func(t *testing.T) {
		t.Setenv("PERSONA_MEMRECALL_SNR", "1")
		if got, want := idsOf("deploy", "alpha"), []string{"qa-alpha-boost", "qa-multi-tag", "qa-alpha-below", "qa-global-high", "qa-empty-scope", "qa-global-low"}; !slices.Equal(got, want) {
			t.Fatalf("SNR tagged project recall = %v, want %v", got, want)
		}
	})
	// 4. Multi-term fullMatch/matchedTerms still take precedence over +200 score boost, while +200 breaks ties and wins budget within memoryRecallMax when term matches are equal.
	pageMulti := wire.MemoryEntriesResult{Tagged: true, Entries: []wire.MemoryEntry{
		{ID: "qa-global-full", Text: "qa: deploy rollback global checklist", Subjects: []string{"scope:global"}, Rank: 500, Status: "active"},
		{ID: "qa-alpha-partial", Text: "qa: deploy alpha pipeline", Subjects: []string{"scope:project:alpha"}, Rank: 800, Status: "active"},
		{ID: "qa-beta-full", Text: "qa: deploy rollback beta checklist", Subjects: []string{"scope:project:beta"}, Rank: 999, Status: "active"},
	}}
	s.memoryExtension = &memExtensionSource{batch: memoryExtensionBatchOf([]wire.MemoryEntriesResult{pageMulti})}
	if got, want := idsOf("deploy rollback", "alpha"), []string{"qa-global-full", "qa-alpha-partial"}; !slices.Equal(got, want) {
		t.Fatalf("multi-term project recall = %v, want %v", got, want)
	}
	// Budget packing: boosted project entry (Rank 800 -> score 1010) claims memoryRecallMax ahead of higher-rank global entry (Rank 950 -> score 960).
	filler := strings.Repeat("a", 2000)
	pageBudget := wire.MemoryEntriesResult{Tagged: true, Entries: []wire.MemoryEntry{
		{ID: "qa-global-big", Text: "qa: deploy global " + filler, Subjects: []string{"scope:global"}, Rank: 950, Status: "active"},
		{ID: "qa-alpha-big", Text: "qa: deploy alpha " + filler, Subjects: []string{"scope:project:alpha"}, Rank: 800, Status: "active"},
	}}
	s.memoryExtension = &memExtensionSource{batch: memoryExtensionBatchOf([]wire.MemoryEntriesResult{pageBudget})}
	if got, want := idsOf("deploy", "alpha"), []string{"qa-alpha-big"}; !slices.Equal(got, want) {
		t.Fatalf("budget project recall = %v, want %v", got, want)
	}
}

// End-to-end project forwarding through params, tool schema and mcpCall without weakening visibility.
func TestDecisionsQueryProjectEndToEnd(t *testing.T) {
	ctx := context.Background()
	s, _, st, _ := memoryAssembleService(t)
	s.memoryEntries = &memEntrySource{}
	s.setStore(func() Store { return &entriesMemStore{infoCategoryMemStore: st} })
	page := wire.MemoryEntriesResult{Tagged: true, Entries: []wire.MemoryEntry{
		{ID: "qa-beta", Text: "qa: deploy beta service", Subjects: []string{"scope:project:beta"}, Rank: 950, Status: "active"},
		{ID: "qa-global", Text: "qa: deploy global standard", Subjects: []string{"scope:global"}, Rank: 900, Status: "active"},
		{ID: "qa-alpha", Text: "qa: deploy alpha service", Subjects: []string{"scope:project:alpha"}, Rank: 800, Status: "active"},
		{ID: "qa-alpha-secret", Text: "qa: deploy alpha finance rule", Subjects: []string{"scope:project:alpha"}, Categories: []string{categoryFinance}, OriginSpace: "qa-finance", Rank: 990, Status: "active"},
	}}
	s.memoryExtension = &memExtensionSource{batch: memoryExtensionBatchOf([]wire.MemoryEntriesResult{page})}
	check := func(args, omission string, want ...string) {
		t.Helper()
		raw, err := s.toolEntries(ctx, "qa-machine", "qa-main", "decisions_query", json.RawMessage(args))
		if err != nil {
			t.Fatal(err)
		}
		if ids, omitted := parseRecalledMemoryIDs(t, raw); !slices.Equal(ids, want) || omitted != omission {
			t.Fatalf("%s: %v omitted=%q want %v %q", args, ids, omitted, want, omission)
		}
	}
	check(`{"tag":"deploy","project":"  Alpha  "}`, "", "qa-alpha", "qa-global")
	check(`{"project":"alpha"}`, "", "qa-alpha", "qa-global")
	check(`{"scope":{"project":["global","alpha"]}}`, "", "qa-alpha", "qa-global")
	check(`{"tag":"deploy","project":"alpha","by":"user"}`, "ledger_filters")
	// Full MCP call dispatch via mcpCall -> Tool -> runTool -> toolEntries forwards project end-to-end.
	res := s.mcpCall(ctx, "qa-machine", "qa-main", "decisions_query", json.RawMessage(`{"tag":"deploy","project":"alpha"}`), true)
	if res.IsError || len(res.Content) == 0 {
		t.Fatalf("unexpected mcpCall result: %+v", res)
	}
	if ids, omitted := parseRecalledMemoryIDs(t, res.Content[0].Text); !slices.Equal(ids, []string{"qa-alpha", "qa-global"}) || omitted != "" {
		t.Fatalf("mcpCall(decisions_query) = %v omitted=%q (raw=%s)", ids, omitted, res.Content[0].Text)
	}
	// Once conversation carries finance, the sensitive alpha entry becomes eligible while beta stays excluded.
	if err := s.tagConversation(ctx, "qa-main", []string{categoryFinance}, infoTaggedByModel, ""); err != nil {
		t.Fatal(err)
	}
	check(`{"tag":"deploy","project":"alpha"}`, "", "qa-alpha-secret", "qa-alpha", "qa-global")
}

func TestDecisionsQuerySensitivePortraits(t *testing.T) {
	s, _, st, _ := memoryAssembleService(t)
	s.memoryEntries = &memEntrySource{}
	s.setStore(func() Store { return &entriesMemStore{infoCategoryMemStore: st} })
	var cards []wire.MemoryEntry
	for _, cat := range infoCategories {
		id := "portrait:cat:" + cat + ":example"
		cards = append(cards, wire.MemoryEntry{ID: id, Text: "restricted " + cat, Categories: []string{cat}, Subjects: []string{"track:portrait"}, OriginSpace: "qa-plain", Status: "active", Standing: false, Rank: 620})
	}
	s.memoryExtension = &memExtensionSource{batch: memoryExtensionBatchOf(qaMemoryPage(cards...))}
	query := func() []string {
		raw, err := s.toolEntries(t.Context(), "qa-machine", "qa-main", "decisions_query", json.RawMessage(`{"channel":"portrait"}`))
		if err != nil {
			t.Fatal(err)
		}
		ids, _ := parseRecalledMemoryIDs(t, raw)
		return ids
	}
	if got := query(); len(got) != 0 {
		t.Fatal(got)
	}
	if err := s.tagConversation(t.Context(), "qa-main", []string{categoryFinance}, infoTaggedByModel, ""); err != nil {
		t.Fatal(err)
	}
	if got := query(); !slices.Equal(got, []string{"portrait:cat:finance:example"}) {
		t.Fatal(got)
	}
	if err := s.tagConversation(t.Context(), "qa-main", infoCategories, infoTaggedByModel, ""); err != nil {
		t.Fatal(err)
	}
	if got := query(); len(got) != len(cards) {
		t.Fatalf("granted categories: %v", got)
	}
	if got := s.standingMemorySection(t.Context(), "qa-machine", "qa-main"); strings.Contains(got, "restricted") {
		t.Fatal("sensitive portrait entered standing memory")
	}
}

type sceneMemoryReader struct {
	fakeMemoryReader
	asked []wire.MemoryEntriesParams
	scene []extmgr.MemorySourceRead
}

func (r *sceneMemoryReader) MemorySceneReads(_ context.Context, _ extmgr.MemoryReadBounds, p wire.MemoryEntriesParams) []extmgr.MemorySourceRead {
	r.asked = append(r.asked, p)
	if r.scene != nil {
		return r.scene
	}
	no := false
	return []extmgr.MemorySourceRead{{Extension: "qa", SceneMatched: true, Pages: qaMemoryPage(
		wire.MemoryEntry{ID: "answer", Layer: "stance", Domain: "work", Text: "verify assumptions", Topic: "milestone", Status: "active", SpeakerVerified: &no},
		wire.MemoryEntry{ID: "unrelated", Layer: "fact", Domain: "health", Text: "private example", Topic: "milestone", Status: "active"},
		wire.MemoryEntry{ID: "elsewhere", Layer: "stance", Domain: "work", Text: "outside project", Topic: "milestone", Status: "active", Where: &wire.MemoryWhere{Mode: "limited", Places: []wire.MemoryPlaceRef{{Kind: "project", ID: "other"}}}},
	)}}
}

func TestMemorySceneProviderAndTool(t *testing.T) {
	s, _, st, _ := memoryAssembleService(t)
	s.setStore(func() Store { return &entriesMemStore{infoCategoryMemStore: st} })
	r := &sceneMemoryReader{}
	s.setMemorySources(r)
	p := ContextParams{MachineID: "qa-machine", SessionID: "qa-plain-1", Query: "checkpoint"}
	text := s.Context(t.Context(), p).Text
	if !strings.Contains(text, "verify assumptions") || strings.Contains(text, "private example") || strings.Contains(text, "outside project") {
		t.Fatal(text)
	}
	if len(r.asked) != 1 || r.asked[0].Space != "qa-plain" || r.asked[0].Domain != "work" || r.asked[0].Query != "checkpoint" || !slices.Contains(r.asked[0].Layers, "stance") {
		t.Fatal(r.asked)
	}
	// Start a new turn without the topic. A tool can now retrieve the same item.
	p.Query = ""
	s.Context(t.Context(), p)
	got, err := s.toolEntries(t.Context(), p.MachineID, p.SessionID, "decisions_query", json.RawMessage(`{"domain":"work","layers":["stance"],"project":"demo","tag":"checkpoint"}`))
	if err != nil || !strings.Contains(got, "verify assumptions") || strings.Contains(got, "outside project") || strings.Contains(got, "private example") {
		t.Fatal(err, got)
	}
	if len(r.asked) != 2 || !slices.Equal(r.asked[1].Projects, []string{"demo"}) || !slices.Equal(r.asked[1].Layers, []string{"stance"}) {
		t.Fatal(r.asked)
	}
}

func TestMemoryScenePreservesPoolMetadata(t *testing.T) {
	s, src := memoryExtensionService(t, false)
	pool := src.batch
	pool.Names, pool.StandingBytes, pool.Drops = []string{"pool"}, 4096, map[string]int{"old": 2}
	r := &sceneMemoryReader{scene: []extmgr.MemorySourceRead{{Err: context.DeadlineExceeded}}}
	s.setMemorySources(r)
	read := func() memoryExtensionBatch { return s.sceneBatch(t.Context(), memoryapp.Scene{}, true, pool) }
	if b := read(); b.Tagged || b.StandingBytes != 4096 || !slices.Equal(b.Names, pool.Names) || b.Drops["old"] != 2 || len(b.Entries) != len(pool.Entries) {
		t.Fatal(b)
	}
	r.scene = append(r.scene, extmgr.MemorySourceRead{Name: "new", Extension: "sample", Pages: qaMemoryPage(wire.MemoryEntry{ID: "added", Text: "sample", Status: "active"}), Drops: map[string]int{"where": 1}})
	if b := read(); b.Tagged || b.StandingBytes != 4096 || !slices.Equal(b.Names, []string{"new", "pool"}) || b.Drops["old"] != 2 || b.Drops["sample/where"] != 1 || len(pool.Drops) != 1 {
		t.Fatal(b)
	}
}

func TestMemoryMainWorkStandingIgnoresEmptyWhere(t *testing.T) {
	s, src := memoryExtensionService(t, true)
	for _, w := range []*wire.MemoryWhere{nil, {Mode: "any"}, {Mode: "unstated"}} {
		src.batch.Entries = qaSourceEntries(wire.MemoryEntry{ID: "example", Text: "work-only", Domain: "work", OriginSpace: "qa-plain", Standing: true, Where: w})
		a, err := s.standingMemory(t.Context(), "qa-main")
		if err != nil || len(a.Entries) != 0 {
			t.Fatal(w, a, err)
		}
	}
}

func TestMemoryStandingOutwardSkipsSource(t *testing.T) {
	s, src := memoryExtensionService(t, true)
	if got := s.standingMemorySection(withOutwardReader(t.Context()), "qa-machine", "qa-main"); got != "" || len(src.asked) != 0 {
		t.Fatal(got, src.asked)
	}
}
