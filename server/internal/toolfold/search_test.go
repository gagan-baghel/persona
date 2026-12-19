package toolfold

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/nwverse/persona/server/internal/prompts"
)

func searchFixture() []Entry {
	mk := func(name, group, desc string, schema ...[]byte) Entry {
		var sc []byte
		if len(schema) > 0 {
			sc = schema[0]
		}
		return NewEntry(name, group, desc, sc)
	}
	return []Entry{
		mk("mail_send", "mail", "send email to someone"),
		mk("todo", "todo", "the canonical todo tool"),
		mk("todo_alpha", "todo", "alpha todo helper"),
		mk("todo_beta", "todo", "beta todo helper"),
		mk("my_todo_tool", "todo", "a custom todo-ish tool"),
		mk("zzz_tool", "other", "handles todo items"),
		mk("todo_list", "todo", "list todos"),
		mk("personal_todo_list", "personal-todos", "list personal todos"),
		mk("list_todo", "todo", "list todo entries"),
		mk("todo_unknown", "todo", "a tool with a list of things"),
		mk("calendar_x", "calendar", "todo and list planning"),
	}
}

func namesOf(entries []Entry) []string {
	out := make([]string, len(entries))
	for i, e := range entries {
		out[i] = e.Name()
	}
	return out
}

// TestSearchRankingOrder pins the deterministic rank chain: exact name > name prefix > all words in name >
// word in description; ties break by name ascending. A dedicated small fixture makes every tier exact.
func TestSearchRankingOrder(t *testing.T) {
	// Single word "todo": one entry per rank tier, plus a no-match entry.
	single := []Entry{
		NewEntry("mail_send", "mail", "send email to someone", nil),   // no match
		NewEntry("zzz_desc_tool", "other", "handles todo items", nil), // rank 3: description only
		NewEntry("my_todo_tool", "todo", "a custom tool", nil),        // rank 2: word in name, not prefix
		NewEntry("todo_beta", "todo", "beta helper", nil),             // rank 1: prefix
		NewEntry("todo_alpha", "todo", "alpha helper", nil),           // rank 1: prefix (tie, name order)
		NewEntry("todo", "todo", "the canonical todo tool", nil),      // rank 0: exact
	}
	got := namesOf(Search(single, "todo", nil, 10))
	want := []string{"todo", "todo_alpha", "todo_beta", "my_todo_tool", "zzz_desc_tool"}
	if strings.Join(got, ",") != strings.Join(want, ",") {
		t.Fatalf("single-word ranking:\n got %v\nwant %v", got, want)
	}

	// Multi-word "todo list": rank 2 needs every word in the name; rank 3 is a description hit.
	multi := []Entry{
		NewEntry("mail_send", "mail", "send email", nil),                      // no match
		NewEntry("todo_only", "todo", "single todo word in description", nil), // rank 3
		NewEntry("calendar_x", "calendar", "todo and list planning", nil),     // rank 3
		NewEntry("list_todo", "todo", "list todo entries", nil),               // rank 2
		NewEntry("todo_list", "todo", "list todos", nil),                      // rank 2
	}
	got = namesOf(Search(multi, "todo list", nil, 10))
	want = []string{"list_todo", "todo_list", "calendar_x", "todo_only"}
	if strings.Join(got, ",") != strings.Join(want, ",") {
		t.Fatalf("multi-word ranking:\n got %v\nwant %v", got, want)
	}
}

// TestSearchDeterministicAcrossInputOrder shuffles the input and asserts identical output.
func TestSearchDeterministicAcrossInputOrder(t *testing.T) {
	base := searchFixture()
	first := namesOf(Search(base, "todo", nil, 10))
	shuffled := []Entry{base[10], base[0], base[7], base[3], base[5], base[2], base[9], base[1], base[8], base[4], base[6]}
	second := namesOf(Search(shuffled, "todo", nil, 10))
	if strings.Join(first, ",") != strings.Join(second, ",") {
		t.Fatalf("order depends on input:\n first  %v\nsecond %v", first, second)
	}
}

// TestSearchNamesExact fetches exact schemas in the requested order, skipping unknown and duplicate names.
func TestSearchNamesExact(t *testing.T) {
	entries := searchFixture()
	got := Search(entries, "", []string{"todo_beta", "todo", "missing_tool", "todo_beta", "mail_send"}, 10)
	want := []string{"todo_beta", "todo", "mail_send"}
	if names := namesOf(got); strings.Join(names, ",") != strings.Join(want, ",") {
		t.Fatalf("names fetch = %v, want %v", names, want)
	}
	// The exact fetch carries the full entry (schema/description untouched).
	if got[1].Description() != "the canonical todo tool" {
		t.Fatalf("exact fetch lost the entry: %+v", got[1])
	}
	// limit applies to the exact fetch too.
	if got := Search(entries, "", []string{"todo_beta", "todo", "mail_send"}, 2); len(got) != 2 {
		t.Fatalf("names limit = %d, want 2", len(got))
	}
}

// TestSearchEmptyQueryGroupIndex returns name/group rows sorted by group then name with no schema payload, and the
// encoded index for the full built-in catalog stays within the 6 KiB budget.
func TestSearchEmptyQueryGroupIndex(t *testing.T) {
	entries := searchFixture()
	rows := Search(entries, "  ", nil, 0) // blank query behaves as empty
	if len(rows) != len(entries) {
		t.Fatalf("group index rows = %d, want all %d", len(rows), len(entries))
	}
	for _, e := range rows {
		if len(e.Schema()) != 0 || e.Description() != "" {
			t.Fatalf("index row %s must carry name/group only", e.Name())
		}
	}
	for i := 1; i < len(rows); i++ {
		a, b := rows[i-1], rows[i]
		if a.Group() > b.Group() || (a.Group() == b.Group() && a.Name() > b.Name()) {
			t.Fatalf("index not sorted at %d: %s/%s after %s/%s", i, a.Group(), a.Name(), b.Group(), b.Name())
		}
	}

	// Real built-in catalog (228 tools) under stable groups: the group index must fit 6 KiB.
	var catalog []Entry
	for _, name := range prompts.ToolNames() {
		catalog = append(catalog, NewEntry(name, "persona", "", nil))
	}
	raw := EncodeGroupIndex(catalog, GroupIndexMaxBytes)
	if len(raw) > GroupIndexMaxBytes {
		t.Fatalf("built-in group index is %d bytes, over %d", len(raw), GroupIndexMaxBytes)
	}
	var idx map[string][]string
	if err := json.Unmarshal(raw, &idx); err != nil {
		t.Fatal(err)
	}
	if len(idx["persona"]) != len(prompts.ToolNames()) {
		t.Fatalf("group index dropped names: %d vs %d", len(idx["persona"]), len(prompts.ToolNames()))
	}
	t.Logf("built-in group index: %d names, %d JSON bytes (budget %d)", len(prompts.ToolNames()), len(raw), GroupIndexMaxBytes)
}

// TestSearchLimitClampsAndDefaults checks the default five and the hard cap of ten.
func TestSearchLimitClampsAndDefaults(t *testing.T) {
	var entries []Entry
	for i := 0; i < 15; i++ {
		entries = append(entries, NewEntry("alpha_"+pad2(i), "g", "alpha match", nil))
	}
	if got := Search(entries, "alpha", nil, 0); len(got) != DefaultSearchLimit {
		t.Errorf("default limit = %d, want %d", len(got), DefaultSearchLimit)
	}
	if got := Search(entries, "alpha", nil, 3); len(got) != 3 {
		t.Errorf("explicit limit 3 = %d", len(got))
	}
	if got := Search(entries, "alpha", nil, 100); len(got) != MaxSearchLimit {
		t.Errorf("limit 100 clamped to %d, got %d", MaxSearchLimit, len(got))
	}
}

// TestSearch24KBTruncation keeps rank order and cuts entries so the compact result stays within 24 KiB even when
// the count limit would allow ten.
func TestSearch24KBTruncation(t *testing.T) {
	bigSchema := []byte(`{"type":"object","properties":{"padding":"` + strings.Repeat("x", 3800) + `"}}`)
	var entries []Entry
	for i := 0; i < 12; i++ {
		entries = append(entries, NewEntry("big_"+pad2(i), "g", "big matching tool", bigSchema))
	}
	got := Search(entries, "big", nil, MaxSearchLimit)
	if len(got) >= MaxSearchLimit {
		t.Fatalf("byte truncation did not cut: %d entries", len(got))
	}
	total := 2
	for _, e := range got {
		total += resultEntryBytes(e) + 1
	}
	if total > SearchResultMaxBytes {
		t.Fatalf("result is %d bytes, over %d", total, SearchResultMaxBytes)
	}
	// Rank order is name order among the prefix matches.
	for i := 1; i < len(got); i++ {
		if got[i-1].Name() > got[i].Name() {
			t.Fatalf("truncated result out of order: %s before %s", got[i-1].Name(), got[i].Name())
		}
	}
	// The first entry's schema is intact.
	if len(got[0].Schema()) != len(bigSchema) {
		t.Fatal("truncation damaged a returned schema")
	}
	t.Logf("24 KiB truncation kept %d of 12 entries (~%d bytes)", len(got), total)
}

// TestSearchNoMatch returns nothing.
func TestSearchNoMatch(t *testing.T) {
	if got := Search(searchFixture(), "zzzz-no-such-tool", nil, 5); len(got) != 0 {
		t.Fatalf("no-match query returned %d entries", len(got))
	}
}

// TestSearchCompactStaysUnder8KiB verifies that compact schema summaries keep multi-tool supervision queries well
// below CompactSearchMaxBytes (8 KiB) while preserving required fields and top-level property keys (#26405).
func TestSearchCompactStaysUnder8KiB(t *testing.T) {
	names := []string{"task_plan", "task_review", "task_scope", "task_retry", "task_plan_withdraw", "todo_create", "agent_send"}
	var entries []Entry
	for _, n := range names {
		tool := prompts.Tool(n, "en")
		entries = append(entries, NewEntry(tool.Name, "tasks", tool.Description, tool.InputSchema))
	}

	fullHits := Search(entries, "task", nil, DefaultSearchLimit)
	compactHits := SearchCompact(entries, "task", nil, DefaultSearchLimit)
	if len(compactHits) < 4 {
		t.Fatalf("compact search returned only %d hits, want >= 4", len(compactHits))
	}

	fullBytes, compactBytes := 2, 2
	for _, e := range fullHits {
		fullBytes += resultEntryBytes(e) + 1
	}
	for _, e := range compactHits {
		compactBytes += resultEntryBytes(e) + 1
	}
	if compactBytes > CompactSearchMaxBytes {
		t.Fatalf("compact result is %d bytes, over %d", compactBytes, CompactSearchMaxBytes)
	}
	if compactBytes >= fullBytes {
		t.Fatalf("compact result (%d B) should be smaller than full (%d B)", compactBytes, fullBytes)
	}

	// Compact task_review schema must still carry required fields and top-level property types.
	var review *Entry
	for i := range compactHits {
		if compactHits[i].Name() == "task_review" {
			review = &compactHits[i]
			break
		}
	}
	if review == nil {
		t.Fatalf("expected task_review in compact hits: %v", namesOf(compactHits))
	}
	var schema struct {
		Type       string                    `json:"type"`
		Required   []string                  `json:"required"`
		Properties map[string]map[string]any `json:"properties"`
	}
	if err := json.Unmarshal(review.Schema(), &schema); err != nil {
		t.Fatalf("compact schema not valid JSON: %v", err)
	}
	if schema.Type != "object" || len(schema.Required) == 0 || len(schema.Properties) == 0 {
		t.Fatalf("compact schema lost structural fields: %s", review.Schema())
	}
	t.Logf("task query: full=%d bytes (%d hits), compact=%d bytes (%d hits)", fullBytes, len(fullHits), compactBytes, len(compactHits))
}

func pad2(i int) string {
	if i < 10 {
		return "0" + string(rune('0'+i))
	}
	return string(rune('0'+i/10)) + string(rune('0'+i%10))
}
