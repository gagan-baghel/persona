package knowledge

import (
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/i18n"
	"github.com/nwverse/persona/server/internal/kb"
	"github.com/nwverse/persona/server/internal/recordingwire"
)

const windowTestRecordingID = "22222222-2222-4222-8222-222222222222"

func newWindowTestEngine(t *testing.T) *kb.Engine {
	t.Helper()
	st, err := kb.NewStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if _, err := st.Rezone(time.UTC); err != nil {
		t.Fatal(err)
	}
	return &kb.Engine{Store: st}
}

func putWindowTestRecording(t *testing.T, e *kb.Engine, start time.Time, segments []kb.RecordingSegment) {
	t.Helper()
	_, err := e.PutExtensionRecording(kb.RecordingWrite{
		ID:         recordingwire.ID(windowTestRecordingID),
		Title:      "Synthetic window test",
		StartedAt:  start,
		Transcript: segments,
	}, "window-test", start.Add(time.Hour))
	if err != nil {
		t.Fatal(err)
	}
}

func renderWindowTestTool(e *kb.Engine, section, from, to string, recent *int, limit, maxBytes, offset int) (string, error) {
	return RenderKBGetTool(
		e, kb.KindRecording, windowTestRecordingID, section, from, to, recent,
		limit, maxBytes, offset, false, nil, time.UTC, i18n.En, nil, nil, nil,
	)
}

func TestKBGetRecordingWindowFiltersAndPaginates(t *testing.T) {
	e := newWindowTestEngine(t)
	start := time.Date(2030, 1, 2, 10, 0, 0, 0, time.UTC)
	segments := []kb.RecordingSegment{
		{Start: 3600, End: 3601, Text: "ALPHA_ELEVEN"},
		{Start: 14400, End: 14401, Text: "OUTSIDE_LATE"},
		{Start: 10800, End: 10801, Text: "GAMMA_THIRTEEN"},
	}
	for i := 0; i < 5; i++ {
		segments = append(segments, kb.RecordingSegment{Start: float64(7200 + i*10), End: float64(7201 + i*10), Text: fmt.Sprintf("WINDOW_LINE_%02d", i)})
	}
	putWindowTestRecording(t, e, start, segments)

	out, err := renderWindowTestTool(e, "", "12:00", "13:00", nil, 0, 0, 0)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out, "WINDOW_LINE_00") || !strings.Contains(out, "WINDOW_LINE_04") {
		t.Fatalf("window did not include the noon lines:\n%s", out)
	}
	for _, excluded := range []string{"ALPHA_ELEVEN", "GAMMA_THIRTEEN", "OUTSIDE_LATE"} {
		if strings.Contains(out, excluded) {
			t.Fatalf("window leaked %s:\n%s", excluded, out)
		}
	}
	if strings.Contains(out, "[transcript hour index;") {
		t.Fatalf("windowed read got an hour index:\n%s", out)
	}

	page, err := renderWindowTestTool(e, "messages", "12:00:00", "13:00:00", nil, 2, 0, 1)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(page, "WINDOW_LINE_01") || !strings.Contains(page, "WINDOW_LINE_02") ||
		strings.Contains(page, "WINDOW_LINE_00") || strings.Contains(page, "WINDOW_LINE_03") {
		t.Fatalf("window line page mismatch:\n%s", page)
	}
	if !strings.Contains(page, "[showing lines 2-3 of 5; pass offset=3, limit=2 for more]") {
		t.Fatalf("window pagination notice mismatch:\n%s", page)
	}

	const tinyBudget = 1024
	bounded, err := renderWindowTestTool(e, "", "12:00", "13:00", nil, 0, tinyBudget, 0)
	if err != nil {
		t.Fatal(err)
	}
	if len(bounded) > tinyBudget {
		t.Fatalf("window output is %d bytes, over %d", len(bounded), tinyBudget)
	}
	if EstTokens(bounded) > GetMaxTokens {
		t.Fatalf("window output is over the token ceiling")
	}

	if _, err := renderWindowTestTool(e, "", "13:00", "12:00", nil, 0, 0, 0); err == nil || !strings.Contains(err.Error(), "from must not be later than to") {
		t.Fatalf("reversed window error = %v", err)
	}
	if _, err := renderWindowTestTool(e, "", "noon", "", nil, 0, 0, 0); err == nil || !strings.Contains(err.Error(), "from: invalid clock time") {
		t.Fatalf("invalid from error = %v", err)
	}
	if _, err := RenderKBGetTool(e, kb.KindChat, "any-chat", "", "11:00", "", nil, 0, 0, 0, false, nil, time.UTC, i18n.En, nil, nil, nil); err == nil || !strings.Contains(err.Error(), "supported only for") {
		t.Fatalf("non-recording window error = %v", err)
	}
}

func TestKBGetRecordingHourIndexOnlyWhenTranscriptTruncated(t *testing.T) {
	e := newWindowTestEngine(t)
	start := time.Date(2030, 1, 2, 10, 0, 0, 0, time.UTC)
	var segments []kb.RecordingSegment
	for hour := 0; hour < 3; hour++ {
		for i := 0; i < 20; i++ {
			segments = append(segments, kb.RecordingSegment{
				Start: float64(3600*(hour+1) + i*60),
				End:   float64(3600*(hour+1) + i*60 + 5),
				Text:  fmt.Sprintf("HOUR_%d_LINE_%02d %s", hour+11, i, strings.Repeat("synthetic transcript text ", 8)),
			})
		}
	}
	putWindowTestRecording(t, e, start, segments)

	out, err := renderWindowTestTool(e, "", "", "", nil, 0, 4096, 0)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"[transcript hour index; local recording time]", "11:00-11:59", "12:00-12:59", "13:00-13:59", `from="HH:MM"`, "offset=<line>"} {
		if !strings.Contains(out, want) {
			t.Fatalf("truncated output missing %q:\n%s", want, out)
		}
	}
	if len(out) > 4096 {
		t.Fatalf("index pushed output to %d bytes over 4096", len(out))
	}

	paged, err := renderWindowTestTool(e, "messages", "", "", nil, 2, 0, 0)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(paged, "[transcript hour index;") {
		t.Fatalf("explicit line pagination got an index:\n%s", paged)
	}

	// A large explicit recent_chars leaves the complete transcript for max_bytes to cut; the index must then be
	// triggered by the fit itself rather than by the recent_chars prefix.
	recent := 24000
	small, err := renderWindowTestTool(e, "", "", "", &recent, 0, 2048, 0)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(small, "[transcript hour index") {
		t.Fatalf("max_bytes-truncated transcript missing index:\n%s", small)
	}
	if len(small) > 2048 {
		t.Fatalf("index pushed max_bytes output to %d bytes", len(small))
	}
}

func TestKBGetRecordingShortOutputIsUnchangedAndNoIndex(t *testing.T) {
	e := newWindowTestEngine(t)
	start := time.Date(2030, 1, 2, 10, 0, 0, 0, time.UTC)
	segments := []kb.RecordingSegment{
		{Start: 3600, End: 3601, Text: "First synthetic line"},
		{Start: 3660, End: 3661, Text: "Second synthetic line"},
	}
	putWindowTestRecording(t, e, start, segments)

	out, err := renderWindowTestTool(e, "", "", "", nil, 0, 0, 0)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(out, "[transcript hour index;") {
		t.Fatalf("short recording got an index:\n%s", out)
	}
	d, err := e.Get(kb.KindRecording, windowTestRecordingID, kbGetDefaultRecentChars)
	if err != nil {
		t.Fatal(err)
	}
	want := RenderKBGetBounded(e, kb.KindRecording, d, "", 0, 0, 0, time.UTC, i18n.En, "", nil, nil, nil)
	if out != want {
		t.Fatalf("short kb_get changed bytes:\n--- got ---\n%s\n--- want ---\n%s", out, want)
	}
}

func TestRecordingFitDoesNotCallATranscriptCutWhenOnlyMetaIsOmitted(t *testing.T) {
	e := newWindowTestEngine(t)
	start := time.Date(2030, 1, 2, 10, 0, 0, 0, time.UTC)
	d := &kb.Detail{
		Kind:     kb.KindRecording,
		ID:       windowTestRecordingID,
		Path:     t.TempDir(),
		Meta:     json.RawMessage(`{"synthetic":"` + strings.Repeat("m", 6000) + `"}`),
		Recent:   "- 11:00:00 short transcript\n",
		Segments: []kb.RecordingSegment{{Start: 3600, Text: "short transcript"}},
	}
	rec := kb.Recording{StartedAt: start}
	render := kbGetRender{
		e: e, kind: kb.KindRecording, detail: d, section: "",
		loc: time.UTC, lang: i18n.En,
	}
	_, info := render.run(1024)
	if info.transcriptCut() {
		t.Fatalf("a short transcript was classified as cut while only metadata was omitted: %+v", info.fit)
	}
	plan := &recordingPlan{rec: rec, zone: time.UTC, section: ""}
	if !plan.indexAllowed() {
		t.Fatal("default view should allow an index")
	}
}

func TestKBGetRecordingWindowAccessAndBytePages(t *testing.T) {
	e := newWindowTestEngine(t)
	start := time.Date(2030, 1, 2, 10, 0, 0, 0, time.UTC)
	putWindowTestRecording(t, e, start, []kb.RecordingSegment{
		{Start: 1, End: 2, Text: "EARLY " + strings.Repeat("x", kbGetDefaultRecentChars)},
		{Start: 3600, End: 3601, Text: "LATE_FIRST"},
		{Start: 3660, End: 3661, Text: "LATE_SECOND"},
	})
	read := func(section, from string, offset int, allow func(string) bool) (string, error) {
		return RenderKBGetTool(e, kb.KindRecording, kb.KindRecording+"/"+windowTestRecordingID, section,
			from, "", nil, 0, 1024, offset, true, allow, time.UTC, i18n.En, nil, nil, nil)
	}
	denied, err := read("", "11:00", 0, func(id string) bool { return id != windowTestRecordingID })
	if denied != "" || !errors.Is(err, kb.ErrNotFound) {
		t.Fatalf("denied recording returned %q, %v", denied, err)
	}
	for _, section := range []string{"", "messages"} {
		out, err := read(section, "", 0, nil)
		if err != nil || len(out) > 1024 || !strings.Contains(out, "[transcript hour index;") ||
			strings.Contains(out, "Path:") || strings.Contains(out, e.Store.Dir) || strings.Contains(out, "or read ") {
			t.Fatalf("outward index for %q = %q, %v", section, out, err)
		}
	}
	window, err := read("", "11:00", 0, nil)
	offset := strings.Index(window, "LATE_SECOND")
	if err != nil || offset < 1 || !strings.Contains(window, "LATE_FIRST") || strings.Contains(window, "EARLY") {
		t.Fatalf("late window = %q, %v", window, err)
	}
	page, err := read("", "11:00", offset, nil)
	if err != nil || !strings.Contains(page, "LATE_SECOND") || strings.Contains(page, "LATE_FIRST") ||
		strings.Contains(page, e.Store.Dir) || strings.Contains(page, "[transcript hour index;") {
		t.Fatalf("outward byte page = %q, %v", page, err)
	}
	past, err := read("", "11:00", len(window)+1, nil)
	if err != nil || !strings.Contains(past, "past end") || strings.Contains(past, "full entry at") {
		t.Fatalf("outward end = %q, %v", past, err)
	}
	recent := 22
	clipped, err := renderWindowTestTool(e, "messages", "11:00", "", &recent, 0, 0, 0)
	if err != nil || !strings.Contains(clipped, "LATE_FIRST") || strings.Contains(clipped, "LATE_SECOND") {
		t.Fatalf("window with explicit recent_chars = %q, %v", clipped, err)
	}
}

func TestKBGetRecordingIndexFitsTokenCeiling(t *testing.T) {
	e := newWindowTestEngine(t)
	start := time.Date(2030, 1, 2, 10, 0, 0, 0, time.UTC)
	putWindowTestRecording(t, e, start, []kb.RecordingSegment{
		{Start: 1, End: 2, Text: strings.Repeat("é", 20000)},
		{Start: 3600, End: 3601, Text: "Later"},
	})
	recent := kbGetMaxRecentChars
	out, err := renderWindowTestTool(e, "messages", "", "", &recent, 0, 0, 0)
	if err != nil || EstTokens(out) > GetMaxTokens || !strings.Contains(out, "[transcript hour index;") ||
		!strings.Contains(out, "11:00-11:59") {
		t.Fatalf("token-bound index missing or oversized (%d tokens, %v)", EstTokens(out), err)
	}
}

func TestKBGetRecordingEmptyWindowKeepsNotice(t *testing.T) {
	e := newWindowTestEngine(t)
	start := time.Date(2030, 1, 2, 10, 0, 0, 0, time.UTC)
	putWindowTestRecording(t, e, start, []kb.RecordingSegment{{Start: 1, End: 2, Text: "Outside"}})
	for _, recent := range []int{0, 1} {
		out, err := renderWindowTestTool(e, "messages", "11:00", "12:00", &recent, 0, 0, 0)
		const notice = `[no transcript lines in from="11:00" to="12:00"; times use the recording's local clock]`
		if err != nil || !strings.Contains(out, notice) || strings.Contains(out, "Outside") {
			t.Fatalf("empty window with recent_chars=%d returned %q, %v", recent, out, err)
		}
	}
}

func TestKBGetRecordingSmallBudgetKeepsBodyInsteadOfIndex(t *testing.T) {
	e := newWindowTestEngine(t)
	start := time.Date(2030, 1, 2, 0, 0, 0, 0, time.UTC)
	var segments []kb.RecordingSegment
	for hour := 0; hour < 20; hour++ {
		at := float64(hour * 3600)
		segments = append(segments, kb.RecordingSegment{Start: at, End: at + 1, Text: strings.Repeat("sample ", 20)})
	}
	putWindowTestRecording(t, e, start, segments)
	d, err := e.Get(kb.KindRecording, windowTestRecordingID, kbGetDefaultRecentChars)
	if err != nil {
		t.Fatal(err)
	}
	const budget = 1024
	plan := recordingPlan{rec: kb.Recording{StartedAt: start}, zone: time.UTC}
	if left := budget - len(plan.hourFooter(d)); left <= 0 || left >= 256 {
		t.Fatalf("fixture leaves %d bytes for the body, want 1 to 255", left)
	}
	want := RenderKBGetBounded(e, kb.KindRecording, d, "messages", 0, budget, 0, time.UTC, i18n.En, "", nil, nil, nil)
	out, err := renderWindowTestTool(e, "messages", "", "", nil, 0, budget, 0)
	if err != nil || out != want || !strings.Contains(out, "sample") {
		t.Fatalf("small budget should preserve the original transcript page, got %q, %v", out, err)
	}
}
