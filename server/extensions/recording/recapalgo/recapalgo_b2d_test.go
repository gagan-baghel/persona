package recapalgo

import (
	"fmt"
	"strings"
	"sync"
	"testing"
	"time"
	"unicode/utf8"
)

func utc(y int, mo time.Month, d, h, min int) time.Time {
	return time.Date(y, mo, d, h, min, 0, 0, time.UTC)
}

func TestEntryKindClosedSet(t *testing.T) {
	cases := map[EntryKind]bool{
		EntryMeeting:         true,
		EntryOutside:         true,
		EntryKind("MEETING"): false, // raw words are normalized, not themselves valid
		EntryKind("call"):    false,
		EntryKind(""):        false,
	}
	for k, want := range cases {
		if got := k.Valid(); got != want {
			t.Errorf("EntryKind(%q).Valid() = %v, want %v", k, got, want)
		}
	}
	if k := NormalizeEntryKind("  MeEtInG "); k != EntryMeeting {
		t.Fatalf("normalize meeting = %q", k)
	}
	for _, raw := range []string{"", "call", "meeting-ish", "外部"} {
		if k := NormalizeEntryKind(EntryKind(raw)); k != EntryOutside {
			t.Errorf("NormalizeEntryKind(%q) = %q, want outside", raw, k)
		}
	}
}

func TestMeetingRefKindClosedSet(t *testing.T) {
	for _, k := range []MeetingRefKind{RefRecording, RefMeeting, RefEvent} {
		if !k.Valid() {
			t.Errorf("%q should be valid", k)
		}
	}
	if MeetingRefKind("calendar").Valid() {
		t.Error("unknown ref kind must be invalid")
	}
}

func TestRecapLinesOrderFilterClipAndExtend(t *testing.T) {
	segs := []Segment{
		{Start: 120, End: 150, Text: " second "},
		{Start: 10, End: 20, N: 7, Text: "first"},
		{Start: 30, End: 20, Text: "bad end"}, // end below start is clamped
		{Start: 40, End: 50, Text: "   "},     // empty after join skipped
		{Start: 9999, End: 10000, Text: "past coverage"},
	}
	// Coverage closes at 130s with coverage present: the 9999s segment waits.
	lines, to := RecapLines(segs, 130, true)
	if to != 130 {
		t.Fatalf("to = %v, want coverage base 130", to)
	}
	if len(lines) != 3 {
		t.Fatalf("got %d lines %+v, want 3", len(lines), lines)
	}
	if lines[0].N != 7 || lines[0].Text != "first" || lines[0].At != 10 {
		t.Errorf("line0 = %+v, want N=7 first @10", lines[0])
	}
	if lines[1].N != 2 || lines[1].Text != "bad end" || lines[1].End != 30 {
		t.Errorf("line1 = %+v, want fallback N=2 and clamped end 30", lines[1])
	}
	if lines[2].N != 4 || lines[2].Text != "second" || lines[2].At != 120 {
		t.Errorf("line2 = %+v, want fallback N=4 (empty segment still occupies an index) second @120", lines[2])
	}

	// Without coverage the base extends to the furthest segment end.
	lines2, to2 := RecapLines(segs, 0, false)
	if to2 != 10000 {
		t.Errorf("uncovered to = %v, want 10000", to2)
	}
	if len(lines2) != 4 { // the past-coverage segment now reads too
		t.Errorf("uncovered lines = %d, want 4", len(lines2))
	}

	// Long text is rune-clipped with an ellipsis.
	long := strings.Repeat("a", LineRunes+50)
	ls, _ := RecapLines([]Segment{{Start: 0, End: 1, Text: long}}, 10, true)
	if n := utf8.RuneCountInString(ls[0].Text); n != LineRunes+1 {
		t.Errorf("clipped runes = %d, want %d (limit + ellipsis)", n, LineRunes+1)
	}
	if !strings.HasSuffix(ls[0].Text, "…") {
		t.Error("clip should end with ellipsis")
	}
}

func TestRecapClockAndRenderDayLines(t *testing.T) {
	start := utc(2026, 1, 15, 9, 0)
	if got := RecapClock(start, 3661, time.UTC); got != "10:01" {
		t.Errorf("clock = %q, want 10:01", got)
	}
	lines := []Line{
		{N: 1, At: 60, Text: "hello"},
		{N: 2, At: 120, Text: "hmm", Speaker: "s2", Unsure: true},
		{N: 3, At: 180, Text: "yes", Speaker: "S1"},
	}
	got := RenderDayLines(lines, start, time.UTC)
	want := "[1] 09:01 hello\n[2] 09:02 〔S2?〕 hmm\n[3] 09:03 〔S1〕 yes"
	if got != want {
		t.Fatalf("render mismatch:\n got %q\nwant %q", got, want)
	}
}

func TestHourStartDSTRepeatedHour(t *testing.T) {
	ny, err := time.LoadLocation("America/New_York")
	if err != nil {
		t.Skipf("tzdata unavailable: %v", err)
	}
	// Fall-back day 2026-11-01: 01:30 occurs twice, EDT then EST.
	edt := time.Date(2026, 11, 1, 1, 30, 0, 0, ny)
	est := time.Date(2026, 11, 1, 1, 30, 0, 0, ny).Add(time.Hour) // second occurrence
	hEDT := HourStart(edt, ny)
	hEST := HourStart(est, ny)
	if hEDT.Equal(hEST) {
		t.Fatal("the repeated fall-back hour must map to two distinct absolute hour starts")
	}
	if hEDT.Format("15:04") != "01:00" || hEST.Format("15:04") != "01:00" {
		t.Errorf("both wall clocks should be 01:00, got %s / %s", hEDT, hEST)
	}
	if diff := hEST.Sub(hEDT); diff != time.Hour {
		t.Errorf("absolute hour starts differ by %v, want 1h", diff)
	}
}

func sampleLines() []Line {
	return []Line{
		{N: 1, At: 60, Text: "one", Speaker: "s1"},
		{N: 2, At: 120, Text: "two"},
		{N: 3, At: 3700, Text: "next hour"},
	}
}

func TestDayChunksHourAndHash(t *testing.T) {
	start := utc(2026, 1, 15, 9, 0)
	chunks := DayChunks(sampleLines(), start, time.UTC, 7200, nil)
	if len(chunks) != 2 {
		t.Fatalf("chunks = %d, want 2: %+v", len(chunks), chunks)
	}
	if !chunks[0].Hour.Equal(utc(2026, 1, 15, 9, 0)) || !chunks[1].Hour.Equal(utc(2026, 1, 15, 10, 0)) {
		t.Errorf("hours = %v, %v", chunks[0].Hour, chunks[1].Hour)
	}
	if len(chunks[0].Lines) != 2 || len(chunks[1].Lines) != 1 {
		t.Errorf("line split wrong: %d/%d", len(chunks[0].Lines), len(chunks[1].Lines))
	}
	for i, c := range chunks {
		if len(c.Hash) != 32 {
			t.Errorf("chunk %d hash len = %d, want 32 hex", i, len(c.Hash))
		}
	}
	// Deterministic hash for the same lines.
	again := DayChunks(sampleLines(), start, time.UTC, 7200, nil)
	if again[0].Hash != chunks[0].Hash {
		t.Error("chunk hash not deterministic")
	}
	// Coverage reaches the hour end -> finished; End is min(to, hour end).
	if !chunks[0].Finished {
		t.Error("chunk 0 should be finished once coverage reaches 10:00")
	}
	if chunks[0].End != 3600 {
		t.Errorf("chunk0 End = %v, want 3600", chunks[0].End)
	}
}

func TestDayChunksHeldGapUnfinished(t *testing.T) {
	start := utc(2026, 1, 15, 9, 0)
	held := []Gap{{From: 100, To: 200, Reason: GapPending}}
	chunks := DayChunks(sampleLines(), start, time.UTC, 7200, held)
	if chunks[0].Finished {
		t.Error("a chunk overlapping a held gap must not be finished")
	}
}

func TestDayChunksWeightSplitSameHour(t *testing.T) {
	start := utc(2026, 1, 15, 9, 0)
	big := strings.Repeat("a", 6000) // weight ~6016 each
	lines := []Line{
		{N: 1, At: 10, Text: big},
		{N: 2, At: 20, Text: big},
	}
	chunks := DayChunks(lines, start, time.UTC, 3600, nil)
	if len(chunks) != 2 {
		t.Fatalf("weight split produced %d chunks, want 2", len(chunks))
	}
	if !chunks[0].Finished {
		t.Error("first weight-full chunk must be marked finished")
	}
	if chunks[0].End != 20 {
		t.Errorf("same-hour continuation End = %v, want next line At 20", chunks[0].End)
	}
	if !chunks[0].Hour.Equal(chunks[1].Hour) {
		t.Error("weight split must stay in the same clock hour")
	}
}

func TestSelectChunksCap(t *testing.T) {
	var many []Chunk
	for i := 0; i < MaxChunks+1; i++ {
		many = append(many, Chunk{Hash: fmt.Sprintf("h%03d", i)})
	}
	kept, partial := SelectChunks(many)
	if !partial {
		t.Error("61 chunks must be partial")
	}
	if len(kept) != MaxChunks {
		t.Fatalf("kept %d, want %d", len(kept), MaxChunks)
	}
	if kept[0].Hash != "h000" || kept[KeepFirst-1].Hash != "h019" {
		t.Error("first KeepFirst chunks must be preserved")
	}
	// The 21st chunk (index 20) is dropped; the tail is the newest 40.
	if kept[KeepFirst].Hash != "h021" {
		t.Errorf("middle cut wrong: first tail = %s, want h021", kept[KeepFirst].Hash)
	}
	if kept[MaxChunks-1].Hash != "h060" {
		t.Error("newest chunk must be kept last")
	}

	exact, partial := SelectChunks(many[:MaxChunks])
	if partial || len(exact) != MaxChunks {
		t.Errorf("at cap: partial=%v len=%d", partial, len(exact))
	}
}

func TestFindChunk(t *testing.T) {
	cs := []Chunk{{Hash: "a"}, {Hash: "b"}}
	if c := FindChunk(cs, "b"); c.Hash != "b" {
		t.Errorf("FindChunk = %+v", c)
	}
	if c := FindChunk(cs, "zzz"); c.Hash != "" {
		t.Errorf("missing FindChunk should be zero, got %+v", c)
	}
}

func TestGapsWithinAndPending(t *testing.T) {
	gaps := []Gap{
		{From: 0, To: 100, Reason: GapPaused},
		{From: 100, To: 200, Reason: GapPending},
		{From: 200, To: 300, Reason: GapLost},
	}
	got := GapsWithin(gaps, 50, 150)
	if len(got) != 2 {
		t.Fatalf("within = %+v, want 2", got)
	}
	if got[0].From != 50 || got[0].To != 100 || got[1].From != 100 || got[1].To != 150 {
		t.Errorf("clipping wrong: %+v", got)
	}
	if g := GapsWithin(gaps, 1000, 2000); len(g) != 0 {
		t.Errorf("disjoint window must yield none, got %+v", g)
	}

	if p := PendingGaps(gaps, false); p != nil {
		t.Errorf("inactive pending = %v, want nil", p)
	}
	p := PendingGaps(gaps, true)
	if len(p) != 1 || p[0].Reason != GapPending {
		t.Errorf("pending = %+v", p)
	}
}

func TestChunkNoteRetryState(t *testing.T) {
	var nilNote *ChunkNote
	if f, to := nilNote.Tries(1); f != 0 || to != 0 {
		t.Error("nil note tries must be zero")
	}
	n := &ChunkNote{Base: 7, Fails: 2, Timeouts: 1, RetryAt: time.Now().Add(time.Hour)}
	if f, to := n.Tries(7); f != 2 || to != 1 {
		t.Errorf("tries = %d,%d", f, to)
	}
	if f, to := n.Tries(8); f != 0 || to != 0 {
		t.Errorf("other base tries = %d,%d", f, to)
	}
	if n.GaveUp(7, NoteTries, NoteTimeoutTries) {
		t.Error("2 fails / 1 timeout should not give up")
	}
	if (&ChunkNote{Base: 7, Fails: NoteTries}).GaveUp(7, NoteTries, NoteTimeoutTries) == false {
		t.Error("fails at limit must give up")
	}
	if (&ChunkNote{Base: 7, Timeouts: NoteTimeoutTries}).GaveUp(7, NoteTries, NoteTimeoutTries) == false {
		t.Error("timeouts at limit must give up")
	}
	if !n.Waiting(7, time.Now()) {
		t.Error("RetryAt in future must be waiting")
	}
	if n.Waiting(7, time.Now().Add(2*time.Hour)) {
		t.Error("RetryAt past must not be waiting")
	}
	if n.Waiting(8, time.Now()) {
		t.Error("wrong base must not be waiting")
	}
	if nilNote.Waiting(1, time.Now()) {
		t.Error("nil note must not be waiting")
	}

	notes := &Notes{Chunks: []ChunkNote{{Hash: "h1"}, {Hash: "h2"}}}
	if notes.Chunk("h2").Hash != "h2" {
		t.Error("Notes.Chunk missed h2")
	}
	if notes.Chunk("nope") != nil {
		t.Error("Notes.Chunk missing must be nil")
	}
}

func testChunk() Chunk {
	return Chunk{Hash: "h", Lines: []Line{
		{N: 1, At: 0, Text: "one", Speaker: "s1"},
		{N: 2, At: 10, Text: "two", Speaker: "s2"},
		{N: 3, At: 20, Text: "three"},
	}}
}

func TestChunkNotesFilterClipAndBounds(t *testing.T) {
	c := testChunk()
	a := Answer{
		Summary: "  a   summary  ",
		Entries: []AnswerEntry{{
			FromLine: 1, ToLine: 3, Kind: EntryKind("Meeting"), Title: "  The meeting  ",
			Points: []AnswerPoint{
				{Line: 3, Text: "third point", Who: "Ann"},
				{Line: 1, Text: "first point", Who: "Bob"},
				{Line: 99, Text: "cites missing line"},
				{Line: 2, Text: "second point"},
			},
		}, {
			Kind:   EntryOutside,
			Title:  "no valid points",
			Points: []AnswerPoint{{Line: 99, Text: "x"}},
		}},
		Actions: []AnswerAction{
			{Line: 2, What: "Do thing", Who: "Ann", By: "today", DueDate: "2026-01-16"},
			{Line: 99, What: "orphan action"},
		},
	}
	n := ChunkNotes(a, c)
	if !n.Noted || n.Hash != "h" || n.FromN != 1 || n.ToN != 3 {
		t.Fatalf("note header wrong: %+v", n)
	}
	if n.Summary != "a summary" {
		t.Errorf("summary = %q", n.Summary)
	}
	if len(n.Entries) != 1 {
		t.Fatalf("entries = %d, want only the cited one: %+v", len(n.Entries), n.Entries)
	}
	en := n.Entries[0]
	if en.Kind != EntryMeeting || en.Title != "The meeting" {
		t.Errorf("entry kind/title = %q %q", en.Kind, en.Title)
	}
	if len(en.Points) != 3 {
		t.Fatalf("points = %d, want 3", len(en.Points))
	}
	// Points keep answer order; first/last line spans are time-derived.
	if en.Points[0].Line != 3 || en.Points[1].Line != 1 || en.Points[2].Line != 2 {
		t.Errorf("point order = %d,%d,%d", en.Points[0].Line, en.Points[1].Line, en.Points[2].Line)
	}
	if en.FromLine != 1 || en.ToLine != 3 {
		t.Errorf("bounds = %d..%d, want 1..3", en.FromLine, en.ToLine)
	}
	if en.Points[1].Speaker != "S1" || en.Points[2].Speaker != "S2" || en.Points[0].Speaker != "" {
		t.Errorf("speaker tags = %q / %q / %q", en.Points[1].Speaker, en.Points[2].Speaker, en.Points[0].Speaker)
	}
	if len(n.Actions) != 1 || n.Actions[0].Text != "Do thing" || n.Actions[0].DueDate != "2026-01-16" {
		t.Errorf("actions = %+v", n.Actions)
	}
}

func TestChunkNotesQuotas(t *testing.T) {
	c := testChunk()
	var pts []AnswerPoint
	for i := 0; i < NotePoints+3; i++ {
		pts = append(pts, AnswerPoint{Line: 1, Text: fmt.Sprintf("p%d", i)})
	}
	a := Answer{Entries: []AnswerEntry{{Kind: EntryOutside, Points: pts}}}
	n := ChunkNotes(a, c)
	if len(n.Entries[0].Points) != NotePoints {
		t.Errorf("entry points = %d, want %d", len(n.Entries[0].Points), NotePoints)
	}

	// NotesForDay spreads the points budget across entries.
	cn := ChunkNote{Entries: []NoteEntry{
		{Points: []NoteItem{{Text: "a"}, {Text: "b"}, {Text: "c"}}},
		{Points: []NoteItem{{Text: "d"}, {Text: "e"}, {Text: "f"}}},
	}}
	part := NotesForDay(cn, 4, 2)
	if len(part.Entries) != 2 || len(part.Entries[0].Points) != 3 || len(part.Entries[1].Points) != 1 {
		t.Errorf("points quota projection wrong: %+v", part.Entries)
	}
	cn.Actions = []NoteItem{{Text: "1"}, {Text: "2"}, {Text: "3"}}
	part = NotesForDay(cn, 0, 2)
	if len(part.Entries) != 0 || len(part.Actions) != 2 {
		t.Errorf("zero points quota should drop entries, actions capped: %+v", part)
	}
}

func TestTaskKeyGoldenAndNormalization(t *testing.T) {
	want := "92bc075c57c7f19e688f90b2"
	if got := TaskKey(" bo ", "BO 负责发布"); got != want {
		t.Errorf("TaskKey = %s, want %s", got, want)
	}
	if TaskKey("bo", "BO 负责发布") != want {
		t.Error("case/whitespace normalization mismatch")
	}
	if TaskKey("Ann", "Ship") != TaskKey("Ann", "ship") {
		t.Error("case must fold")
	}
	if TaskKey("Ann", "Ship") == TaskKey("Ann", "Deliver") {
		t.Error("different what must differ")
	}
	if len(TaskKey("a", "b")) != 24 {
		t.Error("key must be 12 hex bytes = 24 chars")
	}
}

func TestKeepRecapTodos(t *testing.T) {
	key := TaskKey("Ann", "Ship it")
	// Nearest of two matching to-dos wins; window is inclusive.
	actions := []Action{{Who: "Ann", What: "Ship it", At: 100}}
	todos := []Todo{
		{Task: key, At: 200, Todo: "far"},  // 100s
		{Task: key, At: 150, Todo: "near"}, // 50s
		{Task: key, At: 2000, Todo: "away"},
		{Task: TaskKey("Other", "task"), At: 100, Todo: "other"},
	}
	if !KeepRecapTodos(actions, todos) {
		t.Fatal("expected a to-do match")
	}
	if actions[0].TodoID != "near" {
		t.Errorf("picked %q, want near", actions[0].TodoID)
	}

	// One to-do serves one action; a second action cannot reuse it.
	a2 := []Action{
		{Who: "Ann", What: "Ship it", At: 100},
		{Who: "Ann", What: "Ship it", At: 120},
	}
	t2 := []Todo{{Task: key, At: 110, Todo: "only"}}
	if !KeepRecapTodos(a2, t2) || a2[0].TodoID != "only" || a2[1].TodoID != "" {
		t.Errorf("one-to-one matching wrong: %+v", a2)
	}

	// A pre-assigned action consumes its to-do.
	a3 := []Action{{Who: "Ann", What: "Ship it", At: 100, TodoID: "only"}}
	t3 := []Todo{{Task: key, At: 100, Todo: "only"}}
	if KeepRecapTodos(a3, t3) {
		t.Error("already-linked action should not report a new grant")
	}

	// Outside the window nothing matches.
	a4 := []Action{{Who: "Ann", What: "Ship it", At: 0}}
	t4 := []Todo{{Task: key, At: TodoNearSeconds + 1, Todo: "late"}}
	if KeepRecapTodos(a4, t4) || a4[0].TodoID != "" {
		t.Error("to-do beyond the near window must not match")
	}
}

func TestMeetingNear(t *testing.T) {
	from := utc(2026, 1, 15, 10, 0)
	to := from.Add(time.Hour)
	span := Meeting{Ref: MeetingRef{Kind: RefMeeting}, From: from, To: to}
	if !MeetingNear(span, from.Add(10*time.Minute), from.Add(20*time.Minute)) {
		t.Error("overlapping span should be near")
	}
	if MeetingNear(span, to.Add(time.Minute), to.Add(2*time.Hour)) {
		t.Error("disjoint span should not be near")
	}
	// Touching boundaries count.
	if !MeetingNear(span, to, to.Add(time.Minute)) {
		t.Error("end-touching interval should count")
	}
	// Calendar item with only a start: within 15 minutes either side.
	cal := Meeting{Ref: MeetingRef{Kind: RefEvent}, From: from.Add(30 * time.Minute)}
	if !MeetingNear(cal, from, to) {
		t.Error("calendar start inside interval should match")
	}
	if !MeetingNear(cal, from.Add(15*time.Minute), from.Add(20*time.Minute)) {
		t.Error("calendar start at the window edge should match")
	}
	if MeetingNear(cal, from.Add(2*time.Hour), from.Add(3*time.Hour)) {
		t.Error("calendar start far away should not match")
	}
}

func TestWithdrawRepaired(t *testing.T) {
	covers := Span{From: 0, To: 3600}
	coverage := []Gap{
		{From: 100, To: 200, Reason: GapErased},
		{From: 3000, To: 3100, Reason: GapPaused},
	}
	rc := &Recap{
		Covers:  covers,
		Summary: "quoted something",
		Timeline: []Entry{
			{From: 100, To: 200, Points: []Point{{At: 150, Text: "erased entry"}}},
			{From: 0, To: 90, Points: []Point{
				{At: 10, Text: "kept point"},
				{At: 50, Text: "vanished point"},
			}},
		},
		Actions: []Action{
			{At: 150, What: "erased action"},
			{At: 10, What: "kept action"},
		},
	}
	starts := map[float64]bool{10: true}
	if !WithdrawRepaired(rc, starts, coverage) {
		t.Fatal("expected a change")
	}
	if rc.Summary != "" {
		t.Error("summary must be cleared on repair")
	}
	if len(rc.Timeline) != 1 || len(rc.Timeline[0].Points) != 1 || rc.Timeline[0].Points[0].Text != "kept point" {
		t.Errorf("timeline after withdraw = %+v", rc.Timeline)
	}
	if len(rc.Actions) != 1 || rc.Actions[0].What != "kept action" {
		t.Errorf("actions after withdraw = %+v", rc.Actions)
	}
	if len(rc.Gaps) != 2 {
		t.Errorf("gaps should be replaced with clipped coverage gaps, got %+v", rc.Gaps)
	}

	// Nothing to withdraw: no change.
	clean := &Recap{Covers: covers, Timeline: []Entry{{From: 0, To: 10, Points: []Point{{At: 10}}}},
		Actions: []Action{{At: 10, What: "keep"}}}
	if WithdrawRepaired(clean, map[float64]bool{10: true}, nil) {
		t.Error("a fully supported recap must report no change")
	}
}

func buildReadLines() []Line {
	return []Line{
		{N: 1, At: 0, Text: "Ann: let us ship the release today"},
		{N: 2, At: 60, Text: "Bob will review the patch"},
	}
}

func TestBuildDayRecapUnusable(t *testing.T) {
	_, err := BuildDayRecap(BuildInput{Day: "2026-01-15", Answer: Answer{}})
	if err != ErrUnusable {
		t.Fatalf("empty answer err = %v, want ErrUnusable", err)
	}
}

func TestBuildDayRecapCitationsNamesAndDates(t *testing.T) {
	in := BuildInput{
		Day:       "2026-01-15",
		StartedAt: utc(2026, 1, 15, 9, 0),
		CoverTo:   120,
		Read:      buildReadLines(),
		Noted:     map[int]bool{1: true, 2: true},
		Answer: Answer{
			Summary: "  release day  ",
			Timeline: []AnswerEntry{{
				Kind:  EntryKind("meeting"),
				Title: "Release sync",
				Points: []AnswerPoint{
					{Line: 1, Text: "ship release", Who: "Ann"},
					{Line: 1, Text: "ship release", Who: "Ann"}, // duplicate text dropped
					{Line: 2, Text: "review patch", Who: "Bob"},
					{Line: 50, Text: "not cited by notes"},
				},
			}},
			Actions: []AnswerAction{
				{Line: 1, What: "Ship release", Who: "Ann", By: "tomorrow", DueDate: "2026-01-16"},
				{Line: 1, What: "Ship release", Who: "Ann", By: "tomorrow", DueDate: "2026-01-16"}, // same task near
				{Line: 2, What: "Review patch", Who: "Bob", By: "bad", DueDate: "2020-01-01"},      // due before day -> dropped
			},
		},
	}
	rc, err := BuildDayRecap(in)
	if err != nil {
		t.Fatal(err)
	}
	if rc.Summary != "release day" {
		t.Errorf("summary = %q", rc.Summary)
	}
	if len(rc.Timeline) != 1 {
		t.Fatalf("timeline %+v", rc.Timeline)
	}
	en := rc.Timeline[0]
	if len(en.Points) != 2 {
		t.Fatalf("points = %d, want deduped 2: %+v", len(en.Points), en.Points)
	}
	if en.Points[0].Who != "Ann" || en.Points[1].Who != "Bob" {
		t.Errorf("spoken names should be kept: %q / %q", en.Points[0].Who, en.Points[1].Who)
	}
	if en.From != 0 || en.To != 60 {
		t.Errorf("span = %v..%v", en.From, en.To)
	}
	if len(rc.Actions) != 2 {
		t.Fatalf("actions = %d, want 2 (near duplicate merged): %+v", len(rc.Actions), rc.Actions)
	}
	if rc.Actions[0].ID != ActionID("a1") || rc.Actions[1].ID != ActionID("a2") {
		t.Errorf("ids = %q %q", rc.Actions[0].ID, rc.Actions[1].ID)
	}
	if rc.Actions[0].DueDate != "2026-01-16" {
		t.Errorf("valid due date = %q", rc.Actions[0].DueDate)
	}
	if rc.Actions[1].DueDate != "" || rc.Actions[1].By != "bad" {
		t.Errorf("out-of-range due must be blank but By kept: %+v", rc.Actions[1])
	}
}

func TestBuildDayRecapMeetingResolution(t *testing.T) {
	start := utc(2026, 1, 15, 9, 0)
	in := BuildInput{
		Day: "2026-01-15", StartedAt: start, CoverTo: 120, Read: buildReadLines(),
		Noted: map[int]bool{1: true},
		Meetings: []Meeting{
			{Ref: MeetingRef{Kind: RefRecording, ID: "rec1", Name: "Morning recording"}, From: start, To: start.Add(time.Hour)},
			{Ref: MeetingRef{Kind: RefMeeting, ID: "m2", Name: "Named sync"}, From: start.Add(5 * time.Minute)},
		},
		Answer: Answer{Timeline: []AnswerEntry{{
			Meeting: 2, // model points at the second meeting; but recording match wins
			Points:  []AnswerPoint{{Line: 1, Text: "inside recording"}},
		}}},
	}
	rc, err := BuildDayRecap(in)
	if err != nil {
		t.Fatal(err)
	}
	if rc.Timeline[0].Meeting == nil || rc.Timeline[0].Meeting.ID != "rec1" || rc.Timeline[0].Kind != EntryMeeting {
		t.Fatalf("recording meeting should win: %+v", rc.Timeline[0])
	}

	// Without a containing recording, the model-numbered meeting near the span wins.
	in.Meetings = in.Meetings[1:]
	in.Answer.Timeline[0].Meeting = 1 // renumbered to the single remaining meeting
	rc2, err := BuildDayRecap(in)
	if err != nil {
		t.Fatal(err)
	}
	if rc2.Timeline[0].Meeting == nil || rc2.Timeline[0].Meeting.ID != "m2" {
		t.Fatalf("named meeting should resolve: %+v", rc2.Timeline[0].Meeting)
	}
}

func TestBuildDayRecapCapsAndIDs(t *testing.T) {
	read := []Line{{N: 1, At: 0, Text: "x"}}
	noted := map[int]bool{1: true}
	var entries []AnswerEntry
	for i := 0; i < MaxEntries+5; i++ {
		entries = append(entries, AnswerEntry{Points: []AnswerPoint{{Line: 1, Text: fmt.Sprintf("e%d", i)}}})
	}
	var actions []AnswerAction
	for i := 0; i < ActionMax+5; i++ {
		actions = append(actions, AnswerAction{Line: 1, What: fmt.Sprintf("task %d", i)})
	}
	rc, err := BuildDayRecap(BuildInput{
		Day: "2026-01-15", StartedAt: utc(2026, 1, 15, 9, 0), CoverTo: 10,
		Read: read, Noted: noted, Answer: Answer{Timeline: entries, Actions: actions},
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(rc.Timeline) != MaxEntries {
		t.Errorf("timeline cap = %d, want %d", len(rc.Timeline), MaxEntries)
	}
	if len(rc.Actions) != ActionMax {
		t.Errorf("action spread cap = %d, want %d", len(rc.Actions), ActionMax)
	}
	for i, a := range rc.Actions {
		if a.ID != ActionID(fmt.Sprintf("a%d", i+1)) {
			t.Errorf("action %d id = %q", i, a.ID)
			break
		}
	}
}

func testLabels() Labels {
	return Labels{
		SoFar: " (so far)", ListSep: ", ", Meetings: "Meetings", Outside: "Outside",
		Actions: "Actions", Partial: "The day was too long.",
		Title:       func(d string) string { return "Day " + d },
		Covers:      func(f, t string) string { return "covers " + f + "–" + t },
		Gap:         func(f, t, r string) string { return "gap " + f + "-" + t + " " + r },
		NotRecorded: func(s string) string { return "not recorded: " + s },
		Aside:       func(s string) string { return " (" + s + ")" },
		Owner:       func(w string) string { return "@" + w + ": " },
		GapReason:   func(r GapReason) string { return "reason:" + string(r) },
	}
}

func renderClock(start time.Time) func(float64) string {
	return func(s float64) string { return RecapClock(start, s, time.UTC) }
}

func TestRenderDayRecapMinimalBoundaries(t *testing.T) {
	start := utc(2026, 1, 15, 9, 0)
	rc := &Recap{Day: "2026-01-15", Covers: Span{From: 0, To: 3600}, Final: true}
	opts := RenderOptions{Labels: testLabels(), Clock: renderClock(start)}

	final := RenderDayRecap(rc, opts)
	wantFinal := "# Day 2026-01-15\n\n- covers 09:00–10:00"
	if final != wantFinal {
		t.Errorf("final render:\n%q\nwant %q", final, wantFinal)
	}
	rc.Final = false
	soFar := RenderDayRecap(rc, opts)
	if !strings.HasSuffix(soFar, "- covers 09:00–10:00 (so far)") {
		t.Errorf("non-final should append so-far suffix:\n%q", soFar)
	}
}

func TestRenderDayRecapSections(t *testing.T) {
	start := utc(2026, 1, 15, 9, 0)
	rc := &Recap{
		Day: "2026-01-15", Covers: Span{From: 0, To: 3600}, Summary: "Overview",
		Gaps: []Gap{{From: 600, To: 900, Reason: GapPaused}},
		Timeline: []Entry{
			{
				From: 60, To: 120, Kind: EntryMeeting, Title: "Sync",
				Meeting: &MeetingRef{Kind: RefMeeting, ID: "m1", Name: "Calendar Sync"},
				Points:  []Point{{At: 60, Text: "point one", Who: "Ann"}},
			},
			{
				From: 200, To: 240, Kind: EntryOutside, Title: "Watercooler",
				Points: []Point{{At: 210, Text: "chat"}},
			},
		},
		Actions: []Action{
			{At: 300, Who: "Bob", What: "Send doc", By: "Friday"},
			{At: 360, What: "No owner", DueDate: "2026-01-16"},
		},
		Partial: true,
	}
	got := RenderDayRecap(rc, RenderOptions{Labels: testLabels(), Clock: renderClock(start)})
	for _, want := range []string{
		"# Day 2026-01-15",
		"Overview",
		"- covers 09:00–10:00",
		"- not recorded: gap 09:10-09:15 reason:paused",
		"## Meetings",
		"- 09:01–09:02 Sync (Calendar Sync)",
		"  - [09:01] point one (Ann)",
		"## Outside",
		"- 09:03–09:04 Watercooler",
		"  - [09:03] chat",
		"## Actions",
		"- [09:05] @Bob: Send doc (Friday)",
		"- [09:06] No owner (2026-01-16)",
		"> The day was too long.",
	} {
		if !strings.Contains(got, want) {
			t.Errorf("render missing %q\nfull:\n%s", want, got)
		}
	}
	// Meeting name equal to title must not be duplicated as an aside.
	if strings.Contains(got, "Sync (Sync)") {
		t.Error("duplicate meeting name aside rendered")
	}
}

func TestTookPush(t *testing.T) {
	got := TookPush([]string{"b", "a"}, []string{"c", "a", "", "d"})
	want := []string{"a", "b", "c", "d"}
	if strings.Join(got, ",") != strings.Join(want, ",") {
		t.Errorf("TookPush = %v, want %v", got, want)
	}
	if got = TookPush(nil, nil); got != nil {
		t.Errorf("empty inputs = %v, want nil", got)
	}
}

func TestSpeakerContextHash(t *testing.T) {
	if SpeakerContextHash(nil) != "" {
		t.Error("nil context must hash to empty")
	}
	c := &SpeakerContext{
		State: "ready", Quality: "high",
		People:  []SpeakerPerson{{ID: "s1", Me: true}, {ID: "s2", MergedInto: "s1"}},
		Turns:   []SpeakerTurn{{Start: 0, End: 3, Speaker: "s1"}},
		Covered: [][2]float64{{0, 3}},
	}
	h1 := SpeakerContextHash(c)
	h2 := SpeakerContextHash(c)
	if h1 != h2 || len(h1) != 32 {
		t.Fatalf("hash unstable/len: %q %q", h1, h2)
	}
	c.State = "done"
	if SpeakerContextHash(c) == h1 {
		t.Error("state change must change hash")
	}
	c.State = "ready"
	c.People[0].Minor = true
	if SpeakerContextHash(c) == h1 {
		t.Error("minor mark change must change hash")
	}
	c.People[0].Minor = false
	c.Turns[0].End = 4
	if SpeakerContextHash(c) == h1 {
		t.Error("turn change must change hash")
	}
	c.Turns[0].End = 3
	c.Covered[0][1] = 5
	if SpeakerContextHash(c) == h1 {
		t.Error("covered span change must change hash")
	}
}

func TestConcurrentReadersRace(t *testing.T) {
	// Pure algorithms share no mutable state; run them concurrently under -race.
	lines := sampleLines()
	start := utc(2026, 1, 15, 9, 0)
	rc := &Recap{Day: "d", Covers: Span{From: 0, To: 3600}, Timeline: []Entry{{Kind: EntryOutside, Title: "x"}}}
	var wg sync.WaitGroup
	for i := 0; i < 16; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_ = DayChunks(lines, start, time.UTC, 7200, nil)
			_ = RenderDayLines(lines, start, time.UTC)
			_ = RenderDayRecap(rc, RenderOptions{Labels: testLabels(), Clock: renderClock(start)})
			_ = TaskKey("a", "b")
		}()
	}
	wg.Wait()
}
