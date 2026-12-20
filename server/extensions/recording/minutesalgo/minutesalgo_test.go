package minutesalgo

import (
	"strings"
	"sync"
	"testing"
	"time"
)

func want[T comparable](t *testing.T, got, want T, label string) {
	t.Helper()
	if got != want {
		t.Fatalf("%s: got %v, want %v", label, got, want)
	}
}

func wantTrue(t *testing.T, got bool, label string) {
	t.Helper()
	if !got {
		t.Fatalf("%s: expected true", label)
	}
}

// --- coverage windows -------------------------------------------------------

func TestCoverSlotBoundaries(t *testing.T) {
	cases := []struct {
		sec  float64
		slot int
	}{
		{0, 0}, {299.999, 0}, {300, 1}, {599.999, 1}, {600, 2}, {3000, 10},
	}
	for _, c := range cases {
		want(t, CoverSlot(c.sec), c.slot, "CoverSlot")
	}
}

func TestTimesOfRoutingAndPriority(t *testing.T) {
	lines := []Line{
		{N: 1, At: 10},
		{N: 2, At: 20, Photo: 7},
		{N: 3, At: 30, Artifact: 9},
	}
	tm := TimesOf(lines)
	if sec, ok := tm.At(1, 0, 0); !ok || sec != 10 {
		t.Fatalf("line time = %v,%v want 10,true", sec, ok)
	}
	if sec, ok := tm.At(2, 7, 0); !ok || sec != 20 {
		t.Fatalf("photo time = %v,%v want 20,true", sec, ok)
	}
	if sec, ok := tm.At(3, 0, 9); !ok || sec != 30 {
		t.Fatalf("artifact time = %v,%v want 30,true", sec, ok)
	}
	// Photo wins over a line number, mirroring buildMinutes' resolution order.
	if sec, ok := tm.At(99, 7, 0); !ok || sec != 20 {
		t.Fatalf("photo priority = %v,%v want 20,true", sec, ok)
	}
	if _, ok := tm.At(404, 0, 0); ok {
		t.Fatal("missing citation must report absent")
	}

	ans := Answer{Points: []Point{{Text: "p", Citation: Citation{Line: 1}}}}
	times, latest := tm.Cited(ans)
	want(t, len(times), 1, "cited times")
	want(t, latest, 10.0, "latest cited")
}

// --- part tail --------------------------------------------------------------

func tailLines() []Line {
	long := strings.Repeat("a", 120)
	return []Line{
		{N: 1, At: 0, Text: "x"},
		{N: 2, At: 100, Text: long},
		{N: 3, At: 700, Text: long},
	}
}

func TestPartTailReturnsTailAtThreshold(t *testing.T) {
	lines := tailLines()
	ans := Answer{Points: []Point{{Citation: Citation{Line: 1}}}}
	tail := PartTail(lines, ans)
	if len(tail) != 2 {
		t.Fatalf("tail length = %d, want 2 (lines after the last citation)", len(tail))
	}
	want(t, tail[0].N, 2, "tail starts at first un-cited line past latest")
}

func TestPartTailBoundariesAndGuards(t *testing.T) {
	ans := Answer{Points: []Point{{Citation: Citation{Line: 1}}}}

	// Fewer than two lines: no tail.
	if got := PartTail([]Line{{N: 1, At: 0}}, ans); got != nil {
		t.Fatal("single line must have no tail")
	}
	// Nothing cited at all: the answer stands.
	if got := PartTail(tailLines(), Answer{}); got != nil {
		t.Fatal("uncited answer must have no tail")
	}
	// Tail duration just under PartTailSeconds (600s): 699-100 = 599.
	short := tailLines()
	short[2].At = 699
	if got := PartTail(short, ans); got != nil {
		t.Fatal("tail shorter than 600s must be nil")
	}
	// Exactly 600s is accepted (>=).
	exact := tailLines()
	exact[2].At = 700
	if got := PartTail(exact, ans); len(got) != 2 {
		t.Fatalf("exactly 600s tail must be kept, got %d", len(got))
	}
	// The tail must hold at least 1/PartTailShare of the text weight. Make the
	// cited line dominate the weight so the tail share is too small.
	dominant := []Line{
		{N: 1, At: 0, Text: strings.Repeat("z", 1000)},
		{N: 2, At: 100, Text: "a"},
		{N: 3, At: 700, Text: "b"},
	}
	if got := PartTail(dominant, ans); got != nil {
		t.Fatal("tail under one quarter of the text must be nil")
	}
}

// --- gaps text --------------------------------------------------------------

func TestGapsText(t *testing.T) {
	start := time.Date(2026, 12, 18, 9, 0, 0, 0, time.UTC)
	gaps := []Gap{{From: 0, To: 300, Items: 2}}
	want(t, GapsText(gaps, start, time.UTC), "09:00–09:05 (2)", "utc gap text")
	zone := time.FixedZone("plus1", 3600)
	want(t, GapsText(gaps, start, zone), "10:00–10:05 (2)", "zoned gap text")
	want(t, GapsText(nil, start, time.UTC), "", "empty gaps text")
}

// --- join parts -------------------------------------------------------------

func TestJoinPartsDedupesAttendeesAndOrders(t *testing.T) {
	parts := []Part{
		{Lines: []Line{{N: 1, At: 0}}, Answer: Answer{Title: "A", Attendees: []string{"s1", "s2"}, Points: []Point{{Text: "p1"}}}},
		{Lines: []Line{{N: 2, At: 10}}, Answer: Answer{Title: "B", Attendees: []string{"s2", "s3"}, Points: []Point{{Text: "p2"}}}},
	}
	a, read := JoinParts(parts)
	want(t, a.Title, "A", "first title wins")
	want(t, len(a.Attendees), 3, "attendees deduped")
	want(t, strings.Join(a.Attendees, ","), "s1,s2,s3", "attendee order")
	want(t, len(a.Points), 2, "points concatenated")
	want(t, len(read), 2, "read lines concatenated")
}

// --- cover parts ------------------------------------------------------------

func TestCoverPartsKeepsUncoveredItemAndExtendsRead(t *testing.T) {
	read := []Line{{N: 1, At: 0, Text: "merged cites this"}}
	merged := Answer{Decisions: []Item{{Text: "existing", Citation: Citation{Line: 1}}}}
	partLines := []Line{{N: 5, At: 1000, Text: "late decision"}}
	parts := []Part{{Lines: partLines, Answer: Answer{Decisions: []Item{{Text: "late", Citation: Citation{Line: 5}}}}}}

	got, readOut, gaps := CoverParts(merged, read, parts)
	if len(got.Decisions) != 2 {
		t.Fatalf("decisions = %d, want merged + kept part item", len(got.Decisions))
	}
	if len(gaps) != 1 || gaps[0].Items != 1 || gaps[0].From != 1000 {
		t.Fatalf("gaps = %+v, want one 1000s gap", gaps)
	}
	found := false
	for _, l := range readOut {
		if l.N == 5 {
			found = true
		}
	}
	wantTrue(t, found, "cited part line added to read")
	// The caller's read slice must not be mutated in place.
	if len(read) != 1 {
		t.Fatalf("input read mutated: len %d", len(read))
	}
}

func TestCoverPartsDropsCoveredAndSeenCitation(t *testing.T) {
	read := []Line{{N: 1, At: 0}}
	merged := Answer{Points: []Point{{Text: "m", Citation: Citation{Line: 1}}}}
	// The part item cites the same read line inside the already covered slot and
	// the merging call already read that citation.
	parts := []Part{{Lines: []Line{{N: 1, At: 0}}, Answer: Answer{Points: []Point{{Text: "dup", Citation: Citation{Line: 1}}}}}}
	got, _, gaps := CoverParts(merged, read, parts)
	want(t, len(got.Points), 1, "covered+seen item dropped")
	want(t, len(gaps), 0, "no gaps when nothing kept")
}

func TestCoverPartsDropsWordingDuplicate(t *testing.T) {
	merged := Answer{Points: []Point{{Text: "We should ship the release on Friday."}}}
	parts := []Part{{Lines: []Line{{N: 9, At: 4000}},
		Answer: Answer{Points: []Point{{Text: "We should ship the release on Friday!", Citation: Citation{Line: 9}}}}}}
	got, _, _ := CoverParts(merged, nil, parts)
	want(t, len(got.Points), 1, "near-identical point not duplicated")
}

func TestCoverPartsActionsDedupByPersonAndWording(t *testing.T) {
	merged := Answer{Actions: []Action{{Who: "Alice", What: "Review the design doc"}}}
	lines := []Line{{N: 1, At: 5000}}
	parts := []Part{{Lines: lines, Answer: Answer{Actions: []Action{
		{Who: "Alice", What: "Review the design doc", Citation: Citation{Line: 1}}, // duplicate person+task
		{Who: "Bob", What: "Review the design doc", Citation: Citation{Line: 1}},   // different person: kept
	}}}}
	got, _, _ := CoverParts(merged, nil, parts)
	want(t, len(got.Actions), 2, "same-person duplicate dropped, other person kept")
}

func TestCoverPartsGapsMergeAdjacentWindows(t *testing.T) {
	// Three kept items across slots 1 and the slot-1/2 boundary merge into one gap;
	// a later slot starts a second.
	mk := func(n int, sec float64) Part {
		return Part{Lines: []Line{{N: n, At: sec}}, Answer: Answer{Decisions: []Item{{Text: "d", Citation: Citation{Line: n}}}}}
	}
	parts := []Part{
		mk(1, 300), mk(2, 350), mk(3, 600), mk(4, 1300),
	}
	got, _, gaps := CoverParts(Answer{}, nil, parts)
	if len(got.Decisions) != 4 {
		t.Fatalf("decisions = %d want 4", len(got.Decisions))
	}
	if len(gaps) != 2 {
		t.Fatalf("gaps = %+v, want 2 merged stretches", gaps)
	}
	want(t, gaps[0].From, 300.0, "first gap from")
	want(t, gaps[0].To, 600.0, "first gap to (adjacent windows merge)")
	want(t, gaps[0].Items, 3, "first gap items")
	want(t, gaps[1].From, 1300.0, "second gap from (a two-window hole starts a new gap)")
}

// --- build overview ---------------------------------------------------------

func TestBuildOverviewRejectsEmptyAndOutsideTopics(t *testing.T) {
	if o, why := BuildOverview(Answer{}, nil, nil, nil, nil, nil, "T"); o != nil || why != "no point or decision" {
		t.Fatalf("empty = %v,%q", o, why)
	}
	_, why := BuildOverview(Answer{Topics: []Topic{{Title: "A"}}},
		[]PlacedPoint{{Text: "x", Topic: -1}}, nil, nil, nil, nil, "T")
	want(t, why, "points or decisions outside topics", "outside topic reason")
}

func TestBuildOverviewRejectsUntitledTopicAndTooMany(t *testing.T) {
	a := Answer{Topics: []Topic{{Title: "   "}}}
	_, why := BuildOverview(a, []PlacedPoint{{Text: "x", Topic: 0}}, nil, nil, nil, nil, "T")
	want(t, why, "a topic with items has no title", "untitled reason")

	topics := make([]Topic, 13)
	points := make([]PlacedPoint, 13)
	for i := 0; i < 13; i++ {
		topics[i] = Topic{Title: "Topic " + string(rune('A'+i))}
		points[i] = PlacedPoint{Text: "p", Topic: i}
	}
	_, why = BuildOverview(Answer{Topics: topics}, points, nil, nil, nil, nil, "T")
	want(t, why, "more than 12 topics", "too many reason")
}

func TestBuildOverviewMergesSameTitledTopicsAndSortsBullets(t *testing.T) {
	a := Answer{Topics: []Topic{
		{Title: "Design", Icon: "design"},
		{Title: "design", Icon: "general"},
	}}
	points := []PlacedPoint{
		{Text: "later", Topic: 0, At: 30},
		{Text: "earlier", Topic: 1, At: 5},
	}
	o, why := BuildOverview(a, points, nil, nil, nil, nil, "Minutes title")
	if why != "" {
		t.Fatalf("unexpected reason %q", why)
	}
	if len(o.Groups) != 1 || len(o.Groups[0].Topics) != 1 {
		t.Fatalf("groups = %+v, want one merged topic group", o.Groups)
	}
	tp := o.Groups[0].Topics[0]
	want(t, tp.Title, "Design", "first spelling kept")
	want(t, tp.Icon, "design", "first icon kept")
	if len(tp.Bullets) != 2 || tp.Bullets[0].Text != "earlier" {
		t.Fatalf("bullets not time-sorted: %+v", tp.Bullets)
	}
}

func TestBuildOverviewHeadlineDedupAndConclusions(t *testing.T) {
	lineAt := map[int]float64{1: 12.5}
	a := Answer{
		Headline: "Same as title",
		Conclusions: []Conclusion{
			{Text: "Same as title", Citation: Citation{Line: 1}}, // headline repeats title -> headline dropped
			{Text: "We decided to ship.", Citation: Citation{Line: 1}},
			{Text: "We decided to ship.", Citation: Citation{Line: 1}}, // duplicate text
			{Text: "Second conclusion.", Citation: Citation{Line: 1}},
			{Text: "Third conclusion.", Citation: Citation{Line: 1}},
			{Text: "Fourth conclusion.", Citation: Citation{Line: 1}},
			{Text: "Fifth dropped by cap.", Citation: Citation{Line: 1}},
		},
	}
	points := []PlacedPoint{{Text: "p", Topic: 0}}
	o, why := BuildOverview(a, points, nil, lineAt, nil, nil, "Same as title")
	if why != "" {
		t.Fatalf("reason %q", why)
	}
	if o.Headline != "" {
		t.Fatalf("headline repeating title must be dropped, got %q", o.Headline)
	}
	if len(o.Conclusions) != Conclusions {
		t.Fatalf("conclusions = %d, want cap %d and dedup", len(o.Conclusions), Conclusions)
	}
	if o.Conclusions[0].At != 12.5 {
		t.Fatalf("conclusion time = %v want 12.5", o.Conclusions[0].At)
	}
}

func TestBuildOverviewConclusionPhotoRequiresBulletCite(t *testing.T) {
	// A conclusion citing a photo is only anchored when a bullet cites that photo.
	photoAt := map[int]float64{3: 42}
	a := Answer{Topics: []Topic{{Title: "Topic"}},
		Conclusions: []Conclusion{{Text: "with photo", Citation: Citation{Photo: 3}}}}
	points := []PlacedPoint{{Text: "p", Topic: 0}} // no photo cite
	o, _ := BuildOverview(a, points, nil, nil, photoAt, nil, "T")
	if len(o.Conclusions) != 0 {
		t.Fatalf("photo conclusion without a bullet photo cite must be dropped, got %+v", o.Conclusions)
	}
	points[0].Photo = 3
	o, _ = BuildOverview(a, points, nil, nil, photoAt, nil, "T")
	if len(o.Conclusions) != 1 || o.Conclusions[0].At != 42 || o.Conclusions[0].Photo != 3 {
		t.Fatalf("photo conclusion should anchor once a bullet cites it: %+v", o.Conclusions)
	}
}

// --- arrange / normalize ----------------------------------------------------

func draft(title, group string, at float64) TopicDraft {
	return TopicDraft{Topic: CardTopic{Title: title, Bullets: []CardBullet{{Text: title, At: at}}}, Group: group}
}

func TestArrangeTopicsGroupingRules(t *testing.T) {
	// Fewer than GroupedTopics: one untitled group regardless of names.
	g := ArrangeTopics([]TopicDraft{draft("a", "G", 1), draft("b", "G", 2)})
	want(t, len(g), 1, "small draft count -> one group")
	want(t, g[0].Title, "", "small group untitled")

	// Four drafts, all named, two groups -> named groups ordered by first bullet.
	drafts := []TopicDraft{
		draft("t1", "Beta", 10),
		draft("t2", "Alpha", 1),
		draft("t3", "beta", 5),
		draft("t4", "Alpha", 20),
	}
	g = ArrangeTopics(drafts)
	if len(g) != 2 {
		t.Fatalf("named groups = %d want 2", len(g))
	}
	want(t, g[0].Title, "Alpha", "group ordered by earliest topic")
	want(t, g[1].Title, "Beta", "second group")
	if len(g[0].Topics) != 2 || len(g[1].Topics) != 2 {
		t.Fatalf("topics per group wrong: %+v", g)
	}

	// An empty group name disables grouping.
	drafts[1].Group = ""
	g = ArrangeTopics(drafts)
	want(t, len(g), 1, "one empty name -> single group")
	want(t, g[0].Title, "", "single group untitled")

	// More than GroupsMax distinct names disables grouping.
	many := make([]TopicDraft, 0, 5)
	for i := 0; i < 5; i++ {
		many = append(many, draft("t", string(rune('A'+i)), float64(i)))
	}
	g = ArrangeTopics(many)
	want(t, len(g), 1, ">4 group names -> single group")
}

func TestNormalizeOverviewDropsEmptyAndNil(t *testing.T) {
	if NormalizeOverview(nil) != nil {
		t.Fatal("nil overview stays nil")
	}
	o := &Overview{Groups: []CardGroup{{Title: "", Topics: []CardTopic{
		{Title: "empty", Bullets: nil},
		{Title: "kept", Bullets: []CardBullet{{Text: "b", At: 1}}},
	}}}}
	out := NormalizeOverview(o)
	if out == nil || len(out.Groups) != 1 || len(out.Groups[0].Topics) != 1 {
		t.Fatalf("normalize should drop empty topic: %+v", out)
	}
	// Every topic empty -> nil.
	empty := &Overview{Groups: []CardGroup{{Topics: []CardTopic{{Title: "x"}}}}}
	if NormalizeOverview(empty) != nil {
		t.Fatal("overview with no bullets normalizes to nil")
	}
}

// --- text / similarity / markdown -------------------------------------------

func TestSameTextSemantics(t *testing.T) {
	wantTrue(t, SameText("Ship the release now.", "ship the release now") >= 0.99, "case/punct-insensitive identical")
	// Different figures never match even with the same words.
	want(t, SameText("deadline on 5th", "deadline on 6th"), 0.0, "figure mismatch")
	// Empty/empty has no bigrams -> 0.
	want(t, SameText("", ""), 0.0, "empty similarity")
	// Partial overlap sits between 0 and 1.
	s := SameText("the quick brown fox", "the quick red fox")
	if s <= 0 || s >= 1 {
		t.Fatalf("partial similarity = %v want in (0,1)", s)
	}
}

func TestFiguresOf(t *testing.T) {
	got := FiguresOf("v2 and 10 then 3")
	want(t, strings.Join(got, ","), "2,10,3", "figures in order")
}

func TestSpreadN(t *testing.T) {
	all := []int{0, 1, 2, 3, 4, 5, 6, 7, 8, 9}
	if got := SpreadN(all, 3); len(got) != 3 || got[0] != 0 || got[2] != 9 {
		t.Fatalf("spread 3 = %v want endpoints 0,9", got)
	}
	if got := SpreadN(all, 1); len(got) != 1 || got[0] != 0 {
		t.Fatalf("spread 1 = %v want first", got)
	}
	if got := SpreadN(all, 0); got != nil {
		t.Fatalf("spread 0 = %v want nil", got)
	}
	if got := SpreadN([]int{1, 2}, 5); len(got) != 2 {
		t.Fatalf("spread beyond length returns all, got %v", got)
	}
}

func TestClipAndIconsAndTags(t *testing.T) {
	long := strings.Repeat("界", 10)
	clipped := ClipAtMost(long, 5)
	if len([]rune(clipped)) != 5 || !strings.HasSuffix(clipped, "…") {
		t.Fatalf("clip = %q want 5 runes ending ellipsis", clipped)
	}
	want(t, TopicIcon(" DESIGN "), "design", "known icon trimmed/lower")
	want(t, TopicIcon("nope"), "general", "unknown icon general")
	want(t, SpeakerTag("s2", false), "S2", "speaker tag")
	want(t, SpeakerTag("s2", true), "S2?", "unsure speaker tag")
	want(t, SpeakerTag("", true), "", "empty speaker tag")
	if w := LineWeight(Line{Text: "abc"}); w != 19 { // 3 runes + 16
		t.Fatalf("LineWeight = %d want 19", w)
	}
}

func TestStrongTextAndMarkdown(t *testing.T) {
	text, strong := StrongText("**important** and plain", 200)
	if text != "important and plain" {
		t.Fatalf("strong text = %q", text)
	}
	if len(strong) != 1 || strong[0] != "important" {
		t.Fatalf("strong spans = %v want [important]", strong)
	}
	md := CardMarkdown(text, strong)
	want(t, md, "**important** and plain", "markdown bold")
	want(t, CardMarkdown(`a*b`, nil), `a\*b`, "literal star escaped")
	if spans := StrongSpans("abc", []string{"b"}); len(spans) != 1 || spans[0] != [2]int{1, 2} {
		t.Fatalf("spans = %v", spans)
	}
	// A cut that reaches a mark drops the mark but keeps the words.
	cut, marks := StrongText("**abcdefghij** tail", 6)
	if strings.Contains(cut, "**") {
		t.Fatalf("cut text must not retain marks: %q", cut)
	}
	_ = marks
}

func TestStripSpeakerMarkers(t *testing.T) {
	want(t, StripSpeakerMarkers("hello 〔S2〕 world"), "hello  world", "strip marker")
	want(t, StripMarks("a **bold** 〔S1?〕 b"), "a bold  b", "strip marks+marker")
}

// --- concurrency: the algorithms are pure and safe under -race --------------

func TestConcurrentPureCalls(t *testing.T) {
	lines := []Line{{N: 1, At: 0, Text: "x"}, {N: 2, At: 700, Text: strings.Repeat("y", 100)}}
	var wg sync.WaitGroup
	for g := 0; g < 8; g++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for i := 0; i < 50; i++ {
				// Each call owns its inputs: CoverParts extends its merged answer.
				a := Answer{Topics: []Topic{{Title: "Design", Group: "G"}},
					Points:      []Point{{Text: "shared point"}},
					Conclusions: []Conclusion{{Text: "c", Citation: Citation{Line: 1}}}}
				_ = PartTail(lines, a)
				_, _, _ = CoverParts(a, nil, []Part{{Lines: lines, Answer: a}})
				_, _ = BuildOverview(a, []PlacedPoint{{Text: "p", Topic: 0}}, nil, map[int]float64{1: 0}, nil, nil, "T")
				_ = SameText("the quick brown fox", "the quick red fox")
				_ = ArrangeTopics([]TopicDraft{draft("a", "G", 1)})
			}
		}()
	}
	wg.Wait()
}

func TestDebateStatusIsClosedVocabulary(t *testing.T) {
	want(t, string(DebateOpen), "open", "open literal")
	want(t, string(DebateSettled), "settled", "settled literal")
	if !DebateOpen.Valid() || !DebateSettled.Valid() {
		t.Fatal("both canonical statuses must be valid")
	}
	if DebateStatus("").Valid() || DebateStatus("closed").Valid() {
		t.Fatal("unknown or empty status must not validate")
	}
	// The alias keeps the wire type name usable as a strong field type.
	d := Debate{Status: DebateSettled}
	want(t, d.Status, DebateSettled, "debate status carries the enum")
}
