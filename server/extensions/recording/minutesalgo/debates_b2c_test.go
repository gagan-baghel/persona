package minutesalgo

import (
	"strings"
	"testing"
	"time"
)

// --- ParseModelHolder / FormatPromptSpeaker -------------------------------

func TestParseModelHolder(t *testing.T) {
	cases := map[string]SpeakerID{
		"S2":     "s2",
		"s1":     "s1",
		"S1?":    "s1",
		"s3?":    "s3",
		"  S12 ": "s12",
		"":       "",
		"X2":     "",
		"S0":     "",
		"S100":   "s100",
		"S1a":    "",
		"1":      "",
	}
	for in, want := range cases {
		if got := ParseModelHolder(in); got != want {
			t.Errorf("ParseModelHolder(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestFormatPromptSpeaker(t *testing.T) {
	if got := FormatPromptSpeaker("s2", false); got != "S2" {
		t.Errorf("plain = %q want S2", got)
	}
	if got := FormatPromptSpeaker("s1", true); got != "S1?" {
		t.Errorf("unsure = %q want S1?", got)
	}
	if got := FormatPromptSpeaker("", false); got != "" {
		t.Errorf("empty = %q want empty", got)
	}
}

// --- BuildDebates ----------------------------------------------------------

func buildDebateLines() map[int]Line {
	return map[int]Line{
		1: {N: 1, At: 10, End: 12, Text: "a"},
		2: {N: 2, At: 20, End: 24, Text: "b"},
		3: {N: 3, At: 30, End: 33, Text: "c"},
		4: {N: 4, At: 40, End: 41, Text: "d"},
		5: {N: 5, At: 50, End: 51, Text: "e"},
		6: {N: 6, At: 60, End: 62, Text: "dec1"},
		7: {N: 7, At: 70, End: 72, Text: "dec2"},
		8: {N: 8, At: 80, End: 81, Text: "dec3"},
	}
}

func TestBuildDebatesFiltersLinksAndSorts(t *testing.T) {
	raw := []Debate{{
		Question: "**Count** per item?",
		Topic:    "**Export**",
		Status:   DebateStatus("settled"),
		Positions: []DebatePosition{
			{Stance: "Per **recording**", Line: 2, Who: "**Bo**"},
			{Stance: "Per **item**", Line: 1, Who: "**Ada**"},
			{Stance: "Ghost", Line: 3, Who: "Ghost"},
			{Stance: "Fourth", Line: 4},
			{Stance: "Fifth over cap", Line: 5},
		},
		Outcome: &DebateOutcome{Text: "Per **item** for release", Line: 7},
	}}
	named := func(w string) string { return StripMarks(w) }
	got := BuildDebates(raw, buildDebateLines(), []int{6, 7}, named, true, true)
	if len(got) != 1 {
		t.Fatalf("got %d debates want 1: %+v", len(got), got)
	}
	d := got[0]
	if d.Question != "Count per item?" || d.Topic != "Export" || d.Status != DebateSettled || d.At != 10 {
		t.Fatalf("header %+v", d)
	}
	if len(d.Positions) != DebatePosMax {
		t.Fatalf("positions %d want %d", len(d.Positions), DebatePosMax)
	}
	// Sorted by At: line1 (10) then line2 (20); line3 who Ghost -> named strips
	// marks but still returns "Ghost" (the test resolver does not filter).
	if d.Positions[0].Stance != "Per item" || d.Positions[0].At != 10 || d.Positions[0].Who != "Ada" {
		t.Errorf("pos0 %+v", d.Positions[0])
	}
	if d.Positions[1].Stance != "Per recording" || d.Positions[1].At != 20 || d.Positions[1].Who != "Bo" {
		t.Errorf("pos1 %+v", d.Positions[1])
	}
	// storeSpan + numbered set span and parsed holder.
	p0 := d.Positions[0]
	if p0.Span == nil || *p0.Span != [2]float64{10, 12} {
		t.Errorf("span %+v", p0.Span)
	}
	if p0.SaidBy != "" { // holder absent in this fixture
		t.Errorf("saidBy should be empty, got %q", p0.SaidBy)
	}
	if d.Outcome == nil || d.Outcome.Text != "Per item for release" || d.Outcome.At != 70 {
		t.Fatalf("outcome %+v", d.Outcome)
	}
	if d.Outcome.Decision == nil || *d.Outcome.Decision != 1 {
		t.Errorf("decision link %+v want 1", d.Outcome.Decision)
	}
}

func TestBuildDebatesDropsInvalidAndDowngrades(t *testing.T) {
	lines := buildDebateLines()
	raw := []Debate{
		// Photo/out-of-range citations leave fewer than 2 positions -> dropped.
		{Question: "Too few", Positions: []DebatePosition{
			{Stance: "A", Line: 1}, {Stance: "Photo", Line: 99},
		}},
		// Settled but outcome line missing -> downgraded to open, no outcome.
		{Question: "Bad outcome", Status: DebateSettled, Positions: []DebatePosition{
			{Stance: "A", Line: 3}, {Stance: "B", Line: 4},
		}, Outcome: &DebateOutcome{Text: "x", Line: 99}},
		// Duplicate question after first kept -> only one.
		{Question: "Same", Positions: []DebatePosition{{Stance: "A", Line: 1}, {Stance: "B", Line: 2}}},
		{Question: "same", Positions: []DebatePosition{{Stance: "A", Line: 3}, {Stance: "B", Line: 4}}},
	}
	got := BuildDebates(raw, lines, nil, func(w string) string { return w }, false, false)
	if len(got) != 2 {
		t.Fatalf("got %d debates want 2: %+v", len(got), got)
	}
	byQ := map[string]StoredDebate{}
	for _, d := range got {
		byQ[d.Question] = d
	}
	bad := byQ["Bad outcome"]
	if bad.Status != DebateOpen || bad.Outcome != nil || bad.At != 30 {
		t.Errorf("downgraded debate %+v", bad)
	}
	if byQ["Same"].Question != "Same" {
		t.Errorf("duplicate handling: %+v", got)
	}
	// Sorted by At across the two kept debates.
	if got[0].At > got[1].At {
		t.Errorf("debates not sorted by At: %v", got)
	}
}

func TestBuildDebatesCapAndOrder(t *testing.T) {
	lines := map[int]Line{}
	for i := 1; i <= 16; i++ {
		lines[i] = Line{N: i, At: float64(i * 10)}
	}
	var raw []Debate
	for i := range 8 {
		l1 := 8 - i
		if l1 < 1 {
			l1 = 1
		}
		l2 := (l1 % 8) + 1
		raw = append(raw, Debate{Question: "Q" + string(rune('A'+i)), Positions: []DebatePosition{
			{Stance: "A", Line: l1}, {Stance: "B", Line: l2},
		}})
	}
	got := BuildDebates(raw, lines, nil, func(w string) string { return w }, false, false)
	if len(got) != DebatesMax {
		t.Fatalf("got %d want cap %d", len(got), DebatesMax)
	}
	for i := 1; i < len(got); i++ {
		if got[i].At < got[i-1].At {
			t.Fatalf("not sorted at %d: %v", i, got)
		}
	}
}

func TestBuildDebatesAlsoAndHolder(t *testing.T) {
	lines := buildDebateLines()
	raw := []Debate{{
		Question: "Q",
		Positions: []DebatePosition{{
			Stance: "A", Line: 1, Holder: "S2",
			Also: []DebateAlso{
				{Line: 2, Holder: "S3"},
				{Line: 99},              // missing line dropped
				{Line: 2, Holder: "S9"}, // duplicate line skipped
				{Line: 3, Holder: "S4"},
				{Line: 4, Holder: "S5"}, // beyond AlsoMax (2 kept: lines 2,3)
			},
		}, {Stance: "B", Line: 5, Holder: "s1"}},
	}}
	got := BuildDebates(raw, lines, nil, func(w string) string { return w }, true, true)
	if len(got) != 1 {
		t.Fatalf("got %d", len(got))
	}
	p := got[0].Positions[0]
	if p.SaidBy != "s2" {
		t.Errorf("saidBy=%q", p.SaidBy)
	}
	if len(p.Also) != DebateAlsoMax || p.Also[0].At != 20 || p.Also[0].SaidBy != "s3" || p.Also[1].At != 30 {
		t.Errorf("also %+v", p.Also)
	}
	if p.Also[0].Span == nil || *p.Also[0].Span != [2]float64{20, 24} {
		t.Errorf("also span %+v", p.Also[0].Span)
	}
}

func TestBuildDebatesNilAndEmpty(t *testing.T) {
	if got := BuildDebates(nil, map[int]Line{}, nil, nil, false, false); got != nil {
		t.Errorf("nil raw = %v want nil", got)
	}
	if got := BuildDebates([]Debate{{Question: "Q"}}, map[int]Line{}, nil, nil, false, false); got != nil {
		t.Errorf("no valid positions = %v want nil", got)
	}
}

// --- DebateNotesForMerge ---------------------------------------------------

func TestDebateNotesForMerge(t *testing.T) {
	lines := map[int]int{1: 0, 2: 1, 3: 2, 4: 3}
	lineByN := map[int]Line{
		1: {N: 1, At: 0, Speaker: "s1"},
		2: {N: 2, At: 10, Speaker: "s2", Unsure: true},
		3: {N: 3, At: 20},
		4: {N: 4, At: 30},
	}
	a := Answer{Debates: []Debate{
		{Question: "Debate **one**", Topic: "**Backup**", Status: DebateOpen, Positions: []DebatePosition{
			{Stance: "Use zip", Line: 1, Who: "**Ada**", Holder: "S1"},
			{Stance: "Out", Line: 99},
		}},
		{Question: "Two", Status: DebateSettled, Positions: []DebatePosition{
			{Stance: "7 days", Line: 2}, {Stance: "30", Line: 3},
		}, Outcome: &DebateOutcome{Text: "Keep 7", Line: 4}},
	}}
	got := DebateNotesForMerge(a, lines, lineByN, DebatesMax)
	if len(got) != 2 {
		t.Fatalf("got %d notes want 2: %+v", len(got), got)
	}
	// Ordered by earliest position place: debate one earliest at place 0.
	if got[0].Question != "Debate one" || got[0].Topic != "Backup" {
		t.Errorf("note0 %+v", got[0])
	}
	if len(got[0].Positions) != 1 || got[0].Positions[0].Who != "Ada" ||
		got[0].Positions[0].Speaker != "S1" || got[0].Positions[0].Holder != "S1" {
		t.Errorf("note0 pos %+v", got[0].Positions[0])
	}
	if !got[1].Settled || got[1].OutcomeLine != 4 || got[1].OutcomeText != "Keep 7" {
		t.Errorf("note1 outcome %+v", got[1])
	}
	if got[1].Positions[0].Speaker != "S2?" {
		t.Errorf("unsure speaker tag %q", got[1].Positions[0].Speaker)
	}
}

func TestDebateNotesForMergeQuota(t *testing.T) {
	lines := map[int]int{1: 0, 2: 1}
	lineByN := map[int]Line{1: {N: 1}, 2: {N: 2}}
	var ds []Debate
	for range 5 {
		ds = append(ds, Debate{Question: "Q", Positions: []DebatePosition{
			{Stance: "A", Line: 1}, {Stance: "B", Line: 2},
		}})
	}
	if got := DebateNotesForMerge(Answer{Debates: ds}, lines, lineByN, 2); len(got) != 2 {
		t.Fatalf("limit 2 got %d", len(got))
	}
	if got := DebateNotesForMerge(Answer{Debates: ds}, lines, lineByN, 0); got != nil {
		t.Fatalf("limit 0 must be nil")
	}
}

// --- Clear / Remap ---------------------------------------------------------

func sampleStoredDebates() []StoredDebate {
	over := map[SpeakerID]float64{"s1": 0.5}
	span := Span{0, 10}
	return []StoredDebate{{
		Question: "Q", Status: DebateSettled,
		Positions: []StoredPosition{{
			Stance: "A", At: 1, Span: &span, Est: true, Over: over,
			SaidBy: "s1", Speaker: "s1", SpeakerUnsure: true, Who: "Ada",
			Also: []StoredAlso{{At: 2, Span: &span, Est: true, Over: over, SaidBy: "s2", Speaker: "s2"}},
		}},
		Outcome: &StoredOutcome{Text: "O", Decision: ptrInt(2)},
	}}
}

func ptrInt(i int) *int { return &i }

func TestClearDebateAttributionKeepsSpan(t *testing.T) {
	ds := sampleStoredDebates()
	ClearDebateAttribution(ds)
	p := ds[0].Positions[0]
	if p.Over != nil || p.Speaker != "" || p.SpeakerUnsure {
		t.Errorf("attribution not cleared: %+v", p)
	}
	if p.Span == nil || !p.Est || p.SaidBy != "s1" {
		t.Errorf("span/est/saidBy must survive: %+v", p)
	}
	if p.Also[0].Over != nil || p.Also[0].Speaker != "" {
		t.Errorf("also attribution not cleared: %+v", p.Also[0])
	}
	if p.Also[0].Span == nil {
		t.Errorf("also span must survive")
	}
}

func TestClearDebateSpeakerDataRemovesAll(t *testing.T) {
	ds := sampleStoredDebates()
	ClearDebateSpeakerData(ds)
	p := ds[0].Positions[0]
	if p.Span != nil || p.Est || p.Over != nil || p.SaidBy != "" || p.Speaker != "" || p.SpeakerUnsure || p.Also != nil {
		t.Errorf("speaker data not fully cleared: %+v", p)
	}
}

func TestRemapDebateDecisions(t *testing.T) {
	ds := sampleStoredDebates()
	RemapDebateDecisions(ds, []int{-1, 0, 3}) // old 2 -> new 3
	if ds[0].Outcome.Decision == nil || *ds[0].Outcome.Decision != 3 {
		t.Errorf("remap to 3 got %+v", ds[0].Outcome.Decision)
	}
	ds2 := sampleStoredDebates()
	RemapDebateDecisions(ds2, []int{0, -1, -1}) // old 2 removed
	if ds2[0].Outcome.Decision != nil {
		t.Errorf("removed decision should be nil, got %+v", ds2[0].Outcome.Decision)
	}
	// out of range -> nil
	ds3 := sampleStoredDebates()
	RemapDebateDecisions(ds3, []int{0})
	if ds3[0].Outcome.Decision != nil {
		t.Errorf("out-of-range should be nil")
	}
}

// --- RenderDebatesMarkdown -------------------------------------------------

func testDebateLabels() DebateLabels {
	return DebateLabels{Heading: "Disagreements", StatusOpen: " (open)", StatusSettled: " (settled)", Outcome: "Outcome: "}
}

func TestRenderDebatesMarkdownEmpty(t *testing.T) {
	var b strings.Builder
	RenderDebatesMarkdown(&b, nil, DebateRenderOptions{})
	if b.Len() != 0 {
		t.Errorf("empty debates wrote %q", b.String())
	}
}

func TestRenderDebatesMarkdownBothLayouts(t *testing.T) {
	ds := []StoredDebate{
		{
			Question: "Count **per** item?", Status: DebateSettled, At: 10,
			Positions: []StoredPosition{
				{Stance: "Per item", At: 10, Who: "Ada"},
				{Stance: "Per recording", At: 20},
			},
			Outcome: &StoredOutcome{Text: "Per item", At: 70},
		},
		{Question: "Open Q", Status: DebateOpen, Positions: []StoredPosition{{Stance: "A", At: 30}, {Stance: "B", At: 40}}},
	}
	clock := func(sec float64) string { return "[" + formatClock(sec) + "] " }
	who := func(p StoredPosition) string {
		if p.Who != "" {
			return " (" + p.Who + ")"
		}
		return ""
	}
	// Legacy layout: identity escape.
	var legacy strings.Builder
	RenderDebatesMarkdown(&legacy, ds, DebateRenderOptions{Labels: testDebateLabels(), Clock: clock, Esc: func(s string) string { return s }, Who: who})
	wantLegacy := "\n## Disagreements\n" +
		"\n### Count **per** item? (settled)\n" +
		"- [00:00:10] Per item (Ada)\n" +
		"- [00:00:20] Per recording\n" +
		"- [00:01:10] Outcome: Per item\n" +
		"\n### Open Q (open)\n" +
		"- [00:00:30] A\n" +
		"- [00:00:40] B\n"
	if legacy.String() != wantLegacy {
		t.Errorf("legacy markdown:\n%s\nwant:\n%s", legacy.String(), wantLegacy)
	}
	// Overview layout: star escaping changes the question/stance.
	var overview strings.Builder
	RenderDebatesMarkdown(&overview, ds, DebateRenderOptions{Labels: testDebateLabels(), Clock: clock, Esc: EscapeStars, Who: who})
	if !strings.Contains(overview.String(), `Count \*\*per\*\* item?`) {
		t.Errorf("overview should escape stars:\n%s", overview.String())
	}
	if strings.Contains(overview.String(), "**per**") {
		t.Errorf("overview left literal stars unescaped")
	}
}

func formatClock(sec float64) string {
	return time.Unix(0, 0).UTC().Add(time.Duration(sec * float64(time.Second))).Format("15:04:05")
}
