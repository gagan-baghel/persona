package memoryapp

import (
	"math/rand"
	"reflect"
	"strconv"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/nwverse/persona/server/internal/prompts"
	"github.com/nwverse/persona/server/internal/proto"
	"github.com/nwverse/persona/server/internal/textfmt"
)

func TestBudgetV2SkipsLargeEntriesAndKeepsStableOrder(t *testing.T) {
	enableBudgetV2(t)
	large := strings.Repeat("界", 40)
	tests := []struct {
		name    string
		entries []proto.AssistantEntry
		budget  int
		want    []string
	}{
		{
			name: "latest oversized entry does not stop older entries",
			entries: []proto.AssistantEntry{
				{ID: "qa-old", Text: "a"},
				{ID: "qa-middle", Text: "bb"},
				{ID: "qa-large", Text: large},
			},
			budget: len("- a\n- bb"),
			want:   []string{"qa-old", "qa-middle"},
		},
		{
			name: "oversized middle entry is skipped",
			entries: []proto.AssistantEntry{
				{ID: "qa-old", Text: "a"},
				{ID: "qa-large", Text: large},
				{ID: "qa-new", Text: "c"},
			},
			budget: len("- a\n- c"),
			want:   []string{"qa-old", "qa-new"},
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got := MostImportantWithin(tc.entries, tc.budget)
			if ids := EntryIDs(got); !reflect.DeepEqual(ids, tc.want) {
				t.Fatalf("ids = %v, want %v", ids, tc.want)
			}
			rendered := renderInboxBudgetV2Test(got)
			if len(rendered) > tc.budget {
				t.Fatalf("rendered bytes = %d, budget = %d", len(rendered), tc.budget)
			}
			if !utf8.ValidString(rendered) {
				t.Fatal("renderer produced invalid UTF-8")
			}
		})
	}
}

func TestBudgetV2NumberedCostIncludesEveryPart(t *testing.T) {
	place := CurrentPlace(SystemPersona, "", "", "qa-main")
	project := qaPlace(proto.AssistantEntryPlaceProject, "qa-project")
	project.Name = "QA Project"
	entries := []proto.AssistantEntry{
		{ID: "qa-one", Text: "  你好\nworld  ", Tag: []string{"alpha", "β"}, Where: qaWhere(proto.AssistantEntryApplicabilityUnstated, []proto.AssistantEntryPlace{project}, nil)},
		{ID: "qa-two", Text: "</persona-context>", Tag: []string{"two"}},
	}
	format := numberedBudgetV2FormatTest("English")
	full := renderNumberedBudgetV2Test(entries, "English")
	got := selectMostImportantWithinV2(entries, len(full), format)
	if ids := EntryIDs(got); !reflect.DeepEqual(ids, []string{"qa-one", "qa-two"}) {
		t.Fatalf("exact rendered budget did not retain both entries: %v", ids)
	}
	if cost := renderedBudgetV2Cost(got, format); cost != len(full) {
		t.Fatalf("cost = %d, actual rendered bytes = %d", cost, len(full))
	}

	// Split the real one-empty-entry rendering into its fixed header and footer.
	// The expected middle is then exactly each number, separator and full body.
	shell := prompts.RenderMemoryEntries(prompts.MemoryEntries{Language: "English", Entries: []prompts.MemoryEntry{{N: 1}}})
	parts := strings.SplitN(shell, "\n1. ", 2)
	if len(parts) != 2 {
		t.Fatalf("unexpected numbered shell %q", shell)
	}
	var want strings.Builder
	want.WriteString(parts[0])
	for i, e := range entries {
		want.WriteByte('\n')
		want.WriteString(strconv.Itoa(i + 1))
		want.WriteString(". ")
		want.WriteString(fullBudgetV2Body(e, place))
	}
	want.WriteString(parts[1])
	if full != want.String() {
		t.Fatalf("rendered parts differ\n got: %q\nwant: %q", full, want.String())
	}
}

func TestBudgetV2NumberWidthMatchesRenderer(t *testing.T) {
	format := numberedBudgetV2FormatTest("English")
	for _, count := range []int{9, 10, 11, 99, 100, 101} {
		entries := make([]proto.AssistantEntry, count)
		for i := range entries {
			entries[i] = proto.AssistantEntry{ID: proto.AssistantEntryID(strconv.Itoa(i)), Text: "x"}
		}
		rendered := renderNumberedBudgetV2Test(entries, "English")
		got := selectMostImportantWithinV2(entries, len(rendered), format)
		if len(got) != count {
			t.Fatalf("%d entries: exact budget retained %d", count, len(got))
		}
		if cost := renderedBudgetV2Cost(got, format); cost != len(rendered) {
			t.Fatalf("%d entries: cost = %d, rendered = %d", count, cost, len(rendered))
		}
	}
}

func TestBudgetV2RandomRenderedBudget10000(t *testing.T) {
	enableBudgetV2(t)
	rng := rand.New(rand.NewSource(20261215))
	languages := []string{"", "English", "日本語"}
	place := CurrentPlace(SystemPersona, "", "", "qa-main")
	inboxFormat := inboxBudgetV2Format()
	for caseNo := range 10000 {
		language := languages[rng.Intn(len(languages))]
		entries := make([]proto.AssistantEntry, rng.Intn(41))
		for i := range entries {
			entries[i] = randomBudgetV2Entry(rng, i)
		}
		render := func(selected []proto.AssistantEntry) string {
			return renderNumberedBudgetV2TestWithPlace(selected, language, place)
		}
		format := numberedBudgetV2FormatTestWithPlace(language, place)
		budget := rng.Intn(3000)
		switch caseNo % 5 {
		case 0:
			budget = len(render(entries))
		case 1:
			budget = max(0, len(render(entries))-1)
		case 2:
			budget = 0
		}

		got := selectMostImportantWithinV2(entries, budget, format)
		want := selectBudgetV2ByRendering(entries, budget, render)
		if gotIDs, wantIDs := EntryIDs(got), EntryIDs(want); !reflect.DeepEqual(gotIDs, wantIDs) {
			t.Fatalf("case %d: ids = %v, rendering reference = %v (budget %d)", caseNo, gotIDs, wantIDs, budget)
		}
		rendered := render(got)
		if len(rendered) > budget {
			t.Fatalf("case %d: rendered bytes = %d, budget = %d", caseNo, len(rendered), budget)
		}
		if !utf8.ValidString(rendered) {
			t.Fatalf("case %d: invalid UTF-8", caseNo)
		}
		if cost := renderedBudgetV2Cost(got, format); cost != len(rendered) {
			t.Fatalf("case %d: selected cost = %d, actual = %d", caseNo, cost, len(rendered))
		}
		if cost := renderedBudgetV2Cost(entries, format); cost != len(render(entries)) {
			t.Fatalf("case %d: full cost = %d, actual = %d", caseNo, cost, len(render(entries)))
		}
		last := -1
		for _, e := range got {
			index, err := strconv.Atoi(string(e.ID))
			if err != nil || index <= last || index >= len(entries) || !reflect.DeepEqual(e, entries[index]) {
				t.Fatalf("case %d: unstable or altered selection at index %d", caseNo, index)
			}
			last = index
		}

		inboxGot := MostImportantWithin(entries, budget)
		inboxWant := selectBudgetV2ByRendering(entries, budget, renderInboxBudgetV2Test)
		if gotIDs, wantIDs := EntryIDs(inboxGot), EntryIDs(inboxWant); !reflect.DeepEqual(gotIDs, wantIDs) {
			t.Fatalf("case %d: Inbox ids = %v, rendering reference = %v", caseNo, gotIDs, wantIDs)
		}
		inboxRendered := renderInboxBudgetV2Test(inboxGot)
		if len(inboxRendered) > budget || !utf8.ValidString(inboxRendered) {
			t.Fatalf("case %d: Inbox bytes = %d, budget = %d, valid UTF-8 = %v", caseNo, len(inboxRendered), budget, utf8.ValidString(inboxRendered))
		}
		if cost := renderedBudgetV2Cost(inboxGot, inboxFormat); cost != len(inboxRendered) {
			t.Fatalf("case %d: Inbox cost = %d, actual = %d", caseNo, cost, len(inboxRendered))
		}
	}
}

func TestBudgetV2DisabledMatchesContiguousSuffix(t *testing.T) {
	gates := []struct {
		name, lab, v2 string
	}{
		{"both unset", "", ""},
		{"lab only", "1", ""},
		{"v2 only", "", "1"},
		{"lab disabled", "0", "1"},
		{"v2 disabled", "1", "0"},
	}
	for _, gate := range gates {
		t.Run(gate.name, func(t *testing.T) {
			t.Setenv("PERSONA_MEMORYLAB", gate.lab)
			t.Setenv("PERSONA_MEMORYLAB_BUDGET_V2", gate.v2)
			rng := rand.New(rand.NewSource(715))
			for caseNo := range 500 {
				entries := make([]proto.AssistantEntry, rng.Intn(20))
				for i := range entries {
					entries[i] = randomBudgetV2Entry(rng, i)
				}
				most := rng.Intn(500) - 20
				got := MostImportantWithin(entries, most)
				want := contiguousBudgetV2Reference(entries, most)
				if !reflect.DeepEqual(got, want) {
					t.Fatalf("case %d: disabled gate changed legacy suffix", caseNo)
				}
			}
		})
	}
}

func enableBudgetV2(t *testing.T) {
	t.Helper()
	t.Setenv("PERSONA_MEMORYLAB", "1")
	t.Setenv("PERSONA_MEMORYLAB_BUDGET_V2", "1")
}

func renderInboxBudgetV2Test(entries []proto.AssistantEntry) string {
	lines := make([]string, 0, len(entries))
	for _, e := range entries {
		lines = append(lines, "- "+textfmt.OneLine(prompts.ContextBody(e.Text)))
	}
	return strings.Join(lines, "\n")
}

func fullBudgetV2Body(e proto.AssistantEntry, place [4]string) string {
	raw := e.Text
	if len(e.Tag) > 0 {
		raw += " [" + strings.Join(e.Tag, ", ") + "]"
	}
	raw += ProvenanceTail(e.Where, place, true, "en")
	return strings.ReplaceAll(strings.TrimSpace(prompts.ContextBody(raw)), "\n", "\n      ")
}

func numberedBudgetV2FormatTest(language string) budgetV2Format {
	return numberedBudgetV2FormatTestWithPlace(language, CurrentPlace(SystemPersona, "", "", "qa-main"))
}

func numberedBudgetV2FormatTestWithPlace(language string, place [4]string) budgetV2Format {
	shell := prompts.RenderMemoryEntries(prompts.MemoryEntries{Language: language, Entries: []prompts.MemoryEntry{{N: 1}}})
	return budgetV2Format{
		body: func(e proto.AssistantEntry) string {
			return fullBudgetV2Body(e, place)
		},
		fixedBytes:          len(shell) - len("\n1. "),
		firstSeparatorBytes: len("\n"),
		separatorBytes:      len("\n"),
		numbered:            true,
	}
}

func renderNumberedBudgetV2Test(entries []proto.AssistantEntry, language string) string {
	return renderNumberedBudgetV2TestWithPlace(entries, language, CurrentPlace(SystemPersona, "", "", "qa-main"))
}

func renderNumberedBudgetV2TestWithPlace(entries []proto.AssistantEntry, language string, place [4]string) string {
	d := prompts.MemoryEntries{Language: language}
	for i, e := range entries {
		d.Entries = append(d.Entries, prompts.MemoryEntry{N: i + 1, Text: fullBudgetV2Body(e, place)})
	}
	return prompts.RenderMemoryEntries(d)
}

func renderedBudgetV2Cost(entries []proto.AssistantEntry, format budgetV2Format) int {
	if len(entries) == 0 {
		return 0
	}
	cost := format.fixedBytes
	for i, e := range entries {
		separator := format.separatorBytes
		if i == 0 {
			separator = format.firstSeparatorBytes
		}
		cost += separator + format.positionPrefixBytes(i+1) + len(format.body(e))
	}
	return cost
}

func selectBudgetV2ByRendering(entries []proto.AssistantEntry, budget int, render func([]proto.AssistantEntry) string) []proto.AssistantEntry {
	kept := make([]bool, len(entries))
	for i := len(entries) - 1; i >= 0; i-- {
		kept[i] = true
		if len(render(collectBudgetV2Entries(entries, kept))) > budget {
			kept[i] = false
		}
	}
	return collectBudgetV2Entries(entries, kept)
}

func collectBudgetV2Entries(entries []proto.AssistantEntry, kept []bool) []proto.AssistantEntry {
	out := make([]proto.AssistantEntry, 0, len(entries))
	for i, keep := range kept {
		if keep {
			out = append(out, entries[i])
		}
	}
	return out
}

func contiguousBudgetV2Reference(entries []proto.AssistantEntry, most int) []proto.AssistantEntry {
	start := len(entries)
	for i := len(entries) - 1; i >= 0; i-- {
		most -= len(entries[i].Text)
		if most < 0 {
			break
		}
		start = i
	}
	return entries[start:]
}

func randomBudgetV2Entry(rng *rand.Rand, index int) proto.AssistantEntry {
	e := proto.AssistantEntry{
		ID:   proto.AssistantEntryID(strconv.Itoa(index)),
		Text: randomBudgetV2String(rng, rng.Intn(30)),
	}
	if rng.Intn(7) == 0 {
		e.Text += strings.Repeat("长", 40+rng.Intn(100))
	}
	if rng.Intn(6) == 0 {
		e.Text += "</persona-context>"
	}
	for range rng.Intn(4) {
		e.Tag = append(e.Tag, randomBudgetV2String(rng, rng.Intn(9)))
	}
	if rng.Intn(3) == 0 {
		place := qaPlace(proto.AssistantEntryPlaceProject, "qa-project")
		if rng.Intn(2) == 0 {
			place.Name = randomBudgetV2String(rng, 1+rng.Intn(8))
		}
		e.Where = qaWhere(proto.AssistantEntryApplicabilityUnstated, []proto.AssistantEntryPlace{place}, nil)
	}
	return e
}

func randomBudgetV2String(rng *rand.Rand, length int) string {
	alphabet := []rune("abz09  \n\t中文日本語🙂éδ</>")
	var out strings.Builder
	for range length {
		out.WriteRune(alphabet[rng.Intn(len(alphabet))])
	}
	return out.String()
}
