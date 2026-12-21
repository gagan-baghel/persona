//go:build !persona_without_recording && !persona_core_only

package all_test

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/kb"
	"github.com/nwverse/persona/server/internal/kbwire"
	"github.com/nwverse/persona/server/internal/modules/recording/writers"
	"github.com/nwverse/persona/server/internal/modules/recording/writers/writerstest"
	"github.com/nwverse/persona/server/internal/recordingwire"
)

const (
	maxCalendarTitle     = 200
	maxCalendarName      = 100
	maxCalendarAttendees = 100
)

// funcModel answers each call with f's reply (an error, or JSON).
type funcModel struct {
	f     func(n int, system, user string) (string, error)
	calls [][2]string
}

func (m *funcModel) JSONMax(_ context.Context, system, user string, _ int, out any) error {
	m.calls = append(m.calls, [2]string{system, user})
	reply, err := m.f(len(m.calls), system, user)
	if err != nil {
		return err
	}
	return json.Unmarshal([]byte(reply), out)
}

// meetingUpload is a complete meeting recording of the given lines, 10 seconds each, started at start.
func meetingUpload(rev int64, start time.Time, texts ...string) recordingwire.RecordingUpload {
	u := recUpload(rev, start, true, texts...)
	u.Kind = recordingwire.RecordingMeeting
	return u
}

func putRecording(t *testing.T, e *testEngine, id string, u recordingwire.RecordingUpload, now time.Time) {
	t.Helper()
	if st, err := e.PutRecording(id, u, now); err != nil || st.Status != recordingwire.RecordingStored {
		t.Fatalf("put %s: %v %v", id, st, err)
	}
}

func recordingNow(t *testing.T, e *testEngine, id string) *recordingwire.Recording {
	t.Helper()
	r, ok := e.Store.Recording(id)
	if !ok {
		t.Fatalf("recording %s is gone", id)
	}
	return r
}

const minutesReply = `{
  "title": "发布评审",
  "where": "三号会议室",
  "attendees": ["Ada", "Bo", "Zed"],
  "points": [
    {"text": "导出超过 4 MB 的条目会被丢掉", "line": 2, "who": "Ada"},
    {"text": "编造的要点", "line": 99},
    {"text": "回归测试覆盖不到老版本", "line": "[4]", "who": "Zed"}
  ],
  "decisions": [{"text": "这一版先保留上限", "line": 3}],
  "actions": [
    {"who": "Bo", "what": "补上回归测试", "by": "周五前", "due_date": "2026-11-13", "line": "L4"},
    {"who": "", "what": "确认上限按条还是按录音算", "by": "", "due_date": "2025-01-01", "line": 5}
  ],
  "open": [{"text": "上限按条还是按录音", "line": 5}]
}`

// A meeting's minutes: every item at the time of the line it cites (others dropped), a person only when named in the
// transcript or the calendar, a due date only when it is a real day from the meeting on; stored next to the recording,
// readable from Get, searchable, told once. A photo is a line of the input of its own, by its words.
func TestMinutesWritten(t *testing.T) {
	m := &captureModel{reply: minutesReply}
	e := goldenEngine(t, m)
	var told []recordingwire.Minutes
	e.OnWritten(func(_ context.Context, r recordingwire.Recording, mm recordingwire.Minutes) { told = append(told, mm) }, nil)
	now := time.Date(2026, 11, 10, 16, 0, 0, 0, goldenZone)
	start := time.Date(2026, 11, 10, 14, 0, 0, 0, goldenZone)
	u := meetingUpload(1, start, "大家好，今天评审导出", "Ada 说导出超过 4 MB 的条目会被丢掉", "那这一版先保留上限", "Bo 你周五前补上回归测试", "上限按条还是按录音算还没定")
	u.Calendar = &recordingwire.RecordingCalendar{Title: " 发布评审 ", Attendees: []string{"Ada", " Cy ", "Ada", ""}, Location: ""}
	ended := start.Add(50 * time.Second)
	u.EndedAt = &ended
	putRecording(t, e, recID, u, now)
	if r := recordingNow(t, e, recID); r.MinutesState != recordingwire.MinutesPending || r.Name != "发布评审" || r.Kind != recordingwire.RecordingMeeting {
		t.Fatalf("after upload: state %q name %q kind %q", r.MinutesState, r.Name, r.Kind)
	}
	addPhoto(t, e, recID, photoUpload(1, 25, "白板", "导出上限：每条 4 MB"), false)
	if n := e.WriteMinutes(context.Background(), 2); n != 1 {
		t.Fatalf("wrote %d", n)
	}
	m.golden(t, "minutes")
	got, err := e.Store.ReadMinutes(recID)
	if err != nil {
		t.Fatal(err)
	}
	if got.Version != 1 || got.Revision != 1 || got.Title != "发布评审" || got.When != "2026-11-10 14:00–14:01" {
		t.Errorf("head %+v", got)
	}
	// The same span for clients to format themselves (#4713), in the user's zone, to the second.
	if got.Start.Format(time.RFC3339Nano) != start.Format(time.RFC3339) || !got.End.Equal(start.Add(time.Minute)) {
		t.Errorf("span %s – %s", got.Start.Format(time.RFC3339Nano), got.End.Format(time.RFC3339Nano))
	}
	// Calendar attendees first; the model's only when the transcript names them (Zed is not).
	if strings.Join(got.Attendees, ",") != "Ada,Cy,Bo" {
		t.Errorf("attendees %v", got.Attendees)
	}
	if got.Where != "" {
		t.Errorf("where %q: the transcript never says it", got.Where)
	}
	if len(got.Points) != 2 || got.Points[0].At != 10 || got.Points[0].Who != "Ada" || got.Points[1].At != 30 || got.Points[1].Who != "" {
		t.Errorf("points %+v", got.Points)
	}
	if len(got.Decisions) != 1 || got.Decisions[0].At != 20 {
		t.Errorf("decisions %+v", got.Decisions)
	}
	if len(got.Actions) != 2 || got.Actions[0] != (recordingwire.MinutesAction{ID: "a1", Who: "Bo", What: "补上回归测试", By: "周五前", DueDate: "2026-11-13", At: 30}) ||
		got.Actions[1].ID != "a2" || got.Actions[1].DueDate != "" {
		t.Errorf("actions %+v", got.Actions)
	}
	if len(got.Open) != 1 || got.Open[0].At != 40 {
		t.Errorf("open %+v", got.Open)
	}
	for _, want := range []string{"# 发布评审", "- 参会：Ada、Cy、Bo", "## 结论与决定", "- [14:00:30] Bo：补上回归测试（周五前）", "## 未决问题"} {
		if !strings.Contains(got.Markdown, want) {
			t.Errorf("markdown lacks %q:\n%s", want, got.Markdown)
		}
	}
	if md, _ := os.ReadFile(e.Store.Path(recordingwire.KindRecording, recID, "minutes.md")); strings.TrimSpace(string(md)) != got.Markdown {
		t.Errorf("minutes.md %q", md)
	}
	if r := recordingNow(t, e, recID); r.MinutesState != recordingwire.MinutesReady || r.MinutesVersion != 1 || r.MinutesRev != 1 {
		t.Errorf("after: %q v%d rev %d", r.MinutesState, r.MinutesVersion, r.MinutesRev)
	}
	if len(told) != 1 || told[0].Version != 1 {
		t.Errorf("told %d times", len(told))
	}
	d, err := e.Get(recordingwire.KindRecording, recID, 100)
	if err != nil || !strings.Contains(string(d.Minutes), `"补上回归测试"`) {
		t.Fatalf("Get: %v %s", err, d.Minutes)
	}
	// Searched in minutes.md, never twice through minutes.json.
	hits := e.Search("补上回归测试", false, 40)
	var files []string
	for _, h := range hits {
		files = append(files, h.Path)
	}
	if want := "recordings/" + recID + "/minutes.md"; !strings.Contains(strings.Join(files, " "), want) || strings.Contains(strings.Join(files, " "), "minutes.json") {
		t.Errorf("search hits %v", files)
	}
	found := e.Find("保留上限", 10)
	if len(found) != 1 || found[0].Entry.ID != recID || !strings.HasSuffix(found[0].Hits[0].Path, "/minutes.md") {
		t.Errorf("find %+v", found)
	}
	// Opening the search result finds what only the minutes say.
	if ms := e.Matches(recordingwire.KindRecording, recID, "覆盖不到老版本", 40); len(ms) != 1 || !strings.HasSuffix(ms[0].Path, "/minutes.md") {
		t.Errorf("matches %+v", ms)
	}
	// Done: nothing more to write, no second push.
	if n := e.WriteMinutes(context.Background(), 2); n != 0 || len(told) != 1 {
		t.Errorf("again: wrote %d, told %d", n, len(told))
	}
}

// An ordinary recording gets no minutes; one overlapping a calendar item of the knowledge base (and long enough) is a
// meeting named after it, the event winning over the video meeting, which is its imported meeting (#8872); asked for,
// any complete recording is one.
func TestMinutesCalendarAndAsking(t *testing.T) {
	calls := 0
	model := &funcModel{f: func(int, string, string) (string, error) {
		calls++
		return `{"title":"随便聊","points":[{"text":"聊了排期","line":1}]}`, nil
	}}
	e := goldenEngine(t, model)
	now := time.Date(2026, 11, 10, 18, 0, 0, 0, goldenZone)
	at := func(h, m int) time.Time { return time.Date(2026, 11, 10, h, m, 0, 0, goldenZone) }
	for _, it := range []*kb.Item{
		{Kind: recordingwire.KindEvent, ID: "e1", Title: "周会", At: at(9, 55)},
		{Kind: recordingwire.KindMeeting, ID: "m1", Title: "周会（视频）", At: at(10, 1)},
		{Kind: recordingwire.KindEvent, ID: "e2", Title: "太早的会", At: at(9, 30)},
		{Kind: recordingwire.KindEvent, ID: "e3", Title: "午饭", At: at(12, 0)},
	} {
		if err := e.Store.PutItem(it); err != nil {
			t.Fatal(err)
		}
	}
	long := recUpload(1, at(10, 0), true, strings.Split(strings.Repeat("聊了排期 ", 40), " ")[:40]...) // 400 s
	putRecording(t, e, recID, long, now)
	const short, alone = "1f8fad5b-d9cb-469f-a165-70867728950e", "2f8fad5b-d9cb-469f-a165-70867728950e"
	putRecording(t, e, short, recUpload(1, at(10, 2), true, "一句话"), now)
	putRecording(t, e, alone, recUpload(1, at(15, 0), true, "自己的笔记"), now)
	if n := e.WriteMinutes(context.Background(), 5); n != 1 || calls != 1 {
		t.Fatalf("wrote %d with %d calls, want only the long one", n, calls)
	}
	r := recordingNow(t, e, recID)
	if r.Meeting == nil || r.Meeting.ID != "e1" || r.Name != "周会" || strings.Join(r.Items, ",") != "events/e1,meetings/m1" || r.MinutesState != recordingwire.MinutesReady {
		t.Fatalf("long: %+v %q %v %q", r.Meeting, r.Name, r.Items, r.MinutesState)
	}
	if r.ImportedMeeting == nil || r.ImportedMeeting.ID != "m1" || r.ImportedMeeting.Kind != recordingwire.KindMeeting {
		t.Fatalf("long: imported meeting %+v", r.ImportedMeeting)
	}
	if got := listedMeetingID(t, e, recID); got != "m1" {
		t.Errorf("long: the list's meeting_id %q", got)
	}
	if mm, _ := e.Store.ReadMinutes(recID); mm == nil || mm.Title != "周会" {
		t.Fatalf("minutes %+v", mm)
	}
	d, _ := e.Get(recordingwire.KindRecording, recID, 0)
	var linked []string
	for _, l := range d.Links {
		linked = append(linked, l.ID)
	}
	if slices.Sort(linked); strings.Join(linked, ",") != "e1,m1" {
		t.Errorf("links %+v", d.Links) // the event and the imported meeting, as ranked
	}
	if s := recordingNow(t, e, short); s.Meeting == nil || s.MinutesState != "" {
		t.Errorf("short: matched %+v, state %q (too short to be a meeting by the calendar alone)", s.Meeting, s.MinutesState)
	}
	if a := recordingNow(t, e, alone); a.Meeting != nil || a.ImportedMeeting != nil || a.MinutesState != "" {
		t.Errorf("alone: %+v %+v %q", a.Meeting, a.ImportedMeeting, a.MinutesState)
	}
	if got := listedMeetingID(t, e, alone); got != "" {
		t.Errorf("alone: the list's meeting_id %q", got)
	}
	// Asked for: a meeting from now on, made at the next round.
	if err := e.AskMinutes(alone); err != nil {
		t.Fatal(err)
	}
	if a := recordingNow(t, e, alone); a.MinutesState != recordingwire.MinutesPending || !a.MinutesAsked {
		t.Fatalf("asked: %q", a.MinutesState)
	}
	if n := e.WriteMinutes(context.Background(), 5); n != 1 {
		t.Fatalf("asked: wrote %d", n)
	}
	// Asked again: made again, a new version.
	if err := e.AskMinutes(strings.ToUpper(alone)); err != nil {
		t.Fatal(err)
	}
	e.WriteMinutes(context.Background(), 5)
	if mm, _ := e.Store.ReadMinutes(alone); mm == nil || mm.Version != 2 {
		t.Fatalf("again: %+v", mm)
	}
	if err := e.AskMinutes("3f8fad5b-d9cb-469f-a165-70867728950e"); !errors.Is(err, kbwire.ErrNotFound) {
		t.Errorf("no such recording: %v", err)
	}
	const open = "4f8fad5b-d9cb-469f-a165-70867728950e"
	putRecording(t, e, open, recUpload(1, at(16, 0), false, "还在录"), now)
	if err := e.AskMinutes(open); !errors.Is(err, recordingwire.ErrRecordingIncomplete) {
		t.Errorf("incomplete: %v", err)
	}
}

// A meeting a connected app imports after the recording was matched to its calendar event: a later round links it as
// the recording's imported meeting, the nearer of two by its start, within a day of the end, the event and the match
// left as they were; the Meetings list's recording row names it, and the meetings list the app it came from (#8872).
func TestImportedMeetingAfterTheMatch(t *testing.T) {
	e := goldenEngine(t, nil) // no model: the rounds match, no minutes are written
	at := func(h, m int) time.Time { return time.Date(2026, 11, 10, h, m, 0, 0, goldenZone) }
	now := at(11, 0)
	e.SetClock(func() time.Time { return now })
	if err := e.Store.PutItem(&kb.Item{Kind: recordingwire.KindEvent, ID: "e1", Title: "周会", At: at(9, 55)}); err != nil {
		t.Fatal(err)
	}
	lines := strings.Split(strings.Repeat("聊了排期 ", 12), " ")[:12] // 120 s: 10:00 to 10:02
	putRecording(t, e, recID, meetingUpload(1, at(10, 0), lines...), now)
	const old = "1f8fad5b-d9cb-469f-a165-70867728950e"
	putRecording(t, e, old, meetingUpload(1, at(10, 0).AddDate(0, 0, -2), lines...), now)
	e.WriteMinutes(context.Background(), 2)
	r := recordingNow(t, e, recID)
	if r.Meeting == nil || r.Meeting.ID != "e1" || r.ImportedMeeting != nil || listedMeetingID(t, e, recID) != "" {
		t.Fatalf("matched: %+v %+v", r.Meeting, r.ImportedMeeting)
	}
	matched := r.MatchedRev

	// The video meeting's record comes after the call, with another one that started earlier; and one two days back.
	now = at(13, 0)
	for _, it := range []*kb.Item{
		{Kind: recordingwire.KindMeeting, ID: "m-early", Title: "早到的会", At: at(9, 50)},
		{Kind: recordingwire.KindMeeting, Source: "lark", ID: "m1", Title: "周会（视频）", At: at(10, 1)},
		{Kind: recordingwire.KindMeeting, ID: "m-old", Title: "两天前的会", At: at(10, 1).AddDate(0, 0, -2)},
	} {
		if err := e.Store.PutItem(it); err != nil {
			t.Fatal(err)
		}
	}
	e.WriteMinutes(context.Background(), 2)
	r = recordingNow(t, e, recID)
	if r.ImportedMeeting == nil || r.ImportedMeeting.ID != "m1" || r.ImportedMeeting.Name != "周会（视频）" {
		t.Fatalf("later: imported meeting %+v", r.ImportedMeeting)
	}
	if r.Meeting == nil || r.Meeting.ID != "e1" || r.MatchedRev != matched || r.Name != "周会" {
		t.Errorf("later: the calendar match moved: %+v rev %d name %q", r.Meeting, r.MatchedRev, r.Name)
	}
	if strings.Join(r.Items, ",") != "events/e1,meetings/m1" {
		t.Errorf("later: items %v", r.Items)
	}
	if got := listedMeetingID(t, e, recID); got != "m1" {
		t.Errorf("later: the list's meeting_id %q", got)
	}
	// The meetings list and the recording's links name the app it came from, for the one row's mark and its page.
	for _, en := range e.List(recordingwire.KindMeeting, "") {
		if want := map[string]string{"m1": "lark"}[en.ID]; en.Source != want {
			t.Errorf("meetings list: %s's source %q, want %q", en.ID, en.Source, want)
		}
	}
	d, err := e.Get(recordingwire.KindRecording, recID, 0)
	if err != nil {
		t.Fatal(err)
	}
	if i := slices.IndexFunc(d.Links, func(l kbwire.Entry) bool { return l.Kind == recordingwire.KindMeeting && l.ID == "m1" }); i < 0 || d.Links[i].Source != "lark" {
		t.Errorf("links: %+v", d.Links)
	}
	if o := recordingNow(t, e, old); o.ImportedMeeting != nil {
		t.Errorf("a recording that ended two days before: linked to %+v", o.ImportedMeeting)
	}
}

// listedMeetingID is recording id's meeting_id in the recordings list.
func listedMeetingID(t *testing.T, e *testEngine, id string) string {
	t.Helper()
	for _, en := range e.List(recordingwire.KindRecording, "") {
		if en.ID == id {
			return en.MeetingID
		}
	}
	t.Fatalf("recording %s is not listed", id)
	return ""
}

// No connection or the model paused: still pending, nothing counted. Answers that cite nothing count; the third makes
// them failed, until a new revision or a regenerate.
func TestMinutesFailures(t *testing.T) {
	var err error
	reply := `{"points":[{"text":"编的","line":42}]}`
	model := &funcModel{f: func(int, string, string) (string, error) { return reply, err }}
	e := goldenEngine(t, model)
	now := time.Date(2026, 11, 10, 18, 0, 0, 0, goldenZone)
	start := now.Add(-time.Hour)
	putRecording(t, e, recID, meetingUpload(1, start, "第一句", "第二句"), now)
	err = errors.New("dial tcp: connection refused")
	for range 5 {
		e.WriteMinutes(context.Background(), 2)
	}
	if r := recordingNow(t, e, recID); r.MinutesState != recordingwire.MinutesPending || r.MinutesFails != 0 {
		t.Fatalf("unreachable: %q fails %d", r.MinutesState, r.MinutesFails)
	}
	err = nil
	for i := range recordingwire.MinutesTries {
		e.WriteMinutes(context.Background(), 2)
		want := recordingwire.MinutesPending
		if i == recordingwire.MinutesTries-1 {
			want = recordingwire.MinutesFailed
		}
		if r := recordingNow(t, e, recID); r.MinutesState != want || r.MinutesFails != i+1 {
			t.Fatalf("unusable %d: %q fails %d", i+1, r.MinutesState, r.MinutesFails)
		}
	}
	calls := len(model.calls)
	e.WriteMinutes(context.Background(), 2)
	if len(model.calls) != calls {
		t.Fatal("a failed revision is asked again")
	}
	// A new revision starts over.
	putRecording(t, e, recID, meetingUpload(2, start, "第一句", "第二句", "第三句"), now)
	if r := recordingNow(t, e, recID); r.MinutesState != recordingwire.MinutesPending {
		t.Fatalf("new revision: %q", r.MinutesState)
	}
	reply = `{"title":"t","decisions":[{"text":"定了","line":3}]}`
	if n := e.WriteMinutes(context.Background(), 2); n != 1 {
		t.Fatalf("wrote %d", n)
	}
	// No model at all: nothing happens, nothing counted.
	e.Model = nil
	if err := e.AskMinutes(recID); err != nil {
		t.Fatal(err)
	}
	if n := e.WriteMinutes(context.Background(), 2); n != 0 {
		t.Fatal("wrote without a model")
	}
	if r := recordingNow(t, e, recID); r.MinutesState != recordingwire.MinutesPending {
		t.Fatalf("no model: %q", r.MinutesState)
	}
}

// A long transcript is read in chunks, each cited line checked against its chunk, then merged; the merge may cite only
// lines that were read. The parts' notes carry their topics (#6563), untagged ones too, but not a part's headline or
// conclusions; the merge writes the meeting's, and a conclusion citing a line no note carries goes.
func TestMinutesChunked(t *testing.T) {
	var texts []string
	for i := range 300 {
		texts = append(texts, fmt.Sprintf("第 %d 句：%s", i+1, strings.Repeat("讨论内容", 20)))
	}
	model := &funcModel{f: func(n int, system, user string) (string, error) {
		if strings.Contains(system, "已经分段整理过") {
			if !strings.Contains(user, "## 第 1 段") || !strings.Contains(user, "[1]〈开场〉 开场") || strings.Contains(user, "[9999]") ||
				!strings.Contains(user, "[300] 收尾") || strings.Contains(user, "段落概括") || strings.Contains(user, "段落结论") || strings.Contains(user, "**") {
				return "", fmt.Errorf("merge input:\n%s", user)
			}
			// 150 is a line of the transcript, but no part's notes cite it: the merge can't have read it.
			return `{"title":"长会","headline":"整场会的概括","conclusions":[{"text":"开场**定了**","line":1},{"text":"没读到的结论","line":150}],
			  "topics":[{"title":"开场","points":[{"text":"开场","line":1}]},
			            {"title":"收尾","points":[{"text":"收尾","line":300},{"text":"没读到的","line":301}],"decisions":[{"text":"定了","line":150}]}]}`, nil
		}
		first := strings.SplitN(strings.SplitN(user, "Transcript:\n", 2)[1], " ", 2)[0] // "[N]"
		cited := lineNumRe.FindAllStringSubmatch(user, -1)
		end := cited[len(cited)-1][1] // the part's last line, so no part stops early (partTail)
		last := ""
		if strings.Contains(user, "[300] ") {
			last = `,"points":[{"text":"收尾","line":300}]`
		}
		return fmt.Sprintf(`{"headline":"段落概括","conclusions":[{"text":"段落结论","line":%q}],`+
			`"topics":[{"title":"**开场**","points":[{"text":"**开场**","line":%q},{"text":"**开场**","line":%s},{"text":"不在这段","line":9999}]}]%s}`,
			first, first, end, last), nil
	}}
	e := goldenEngine(t, model)
	now := time.Date(2026, 11, 10, 18, 0, 0, 0, goldenZone)
	putRecording(t, e, recID, meetingUpload(1, now.Add(-2*time.Hour), texts...), now)
	if n := e.WriteMinutes(context.Background(), 2); n != 1 {
		t.Fatalf("wrote %d", n)
	}
	parts := len(model.calls) - 1
	if parts < 3 {
		t.Fatalf("%d parts", parts)
	}
	if !strings.Contains(model.calls[0][1], "This is part 1 of "+fmt.Sprint(parts)+".") {
		t.Errorf("part input:\n%s", model.calls[0][1])
	}
	mm, _ := e.Store.ReadMinutes(recID)
	if mm == nil || len(mm.Points) != 2 || mm.Points[1].At != 2990 || len(mm.Decisions) != 0 || mm.Partial {
		t.Fatalf("minutes %+v", mm)
	}
	if o := mm.Overview; o == nil || o.Headline != "整场会的概括" || len(o.Conclusions) != 1 || o.Conclusions[0].Text != "开场定了" ||
		!slices.Equal(writerstest.GroupsOf(o), []string{": 开场, 收尾"}) {
		t.Fatalf("overview %+v", mm.Overview)
	}
	writerstest.CheckOverview(t, mm)
}

// Deleted while the model was writing: the minutes don't bring the directory back. A new revision keeps the old
// minutes showing (pending) until new ones are written; confirmed to-dos are recorded for their version only, the
// overview and the Markdown kept as they are.
func TestMinutesDeleteRevisionAndTodos(t *testing.T) {
	var e *testEngine
	deleteDuring := false
	model := &funcModel{f: func(int, string, string) (string, error) {
		if deleteDuring {
			if _, err := e.DeleteRecording(recID, time.Now()); err != nil {
				return "", err
			}
		}
		return `{"title":"t","topics":[{"title":"计划","points":[{"text":"计划**写好**","line":1}]}],` +
			`"actions":[{"what":"写计划","line":1},{"what":"发邮件","line":2}]}`, nil
	}}
	e = goldenEngine(t, model)
	now := time.Now()
	putRecording(t, e, recID, meetingUpload(1, now.Add(-time.Hour), "写计划", "发邮件"), now)
	e.WriteMinutes(context.Background(), 2)
	before, err := e.Store.ReadMinutes(recID)
	if err != nil || before.Overview == nil {
		t.Fatalf("written: %+v %v", before, err)
	}
	if _, err := e.SetMinutesTodos(recID, 2, map[string]string{"a1": "todo_x"}, nil); !errors.Is(err, writers.ErrMinutesStale) {
		t.Fatalf("stale version: %v", err)
	}
	mm, err := e.SetMinutesTodos(recID, 1, map[string]string{"a1": "todo_x"}, nil)
	if err != nil || mm.Actions[0].TodoID != "todo_x" || mm.Actions[1].TodoID != "" {
		t.Fatalf("set: %v %+v", err, mm)
	}
	if again, _ := e.Store.ReadMinutes(recID); again.Actions[0].TodoID != "todo_x" || !writerstest.JSONEqual[recordingwire.MinutesOverview](t, again.Overview, before.Overview) ||
		again.Markdown != before.Markdown || readFile(t, e, recID, "minutes.md") != before.Markdown+"\n" {
		t.Fatalf("not stored as it was: %+v", again)
	}
	// Confirmed from version 1 while version 2 was written: linked by task in version 2.
	mm.Version, mm.Actions[0].TodoID = 2, ""
	putMeetingMinutes(t, e, recID, *mm)
	mm, err = e.SetMinutesTodos(recID, 1, map[string]string{"a1": "todo_x"}, map[string]string{recordingwire.MinutesTaskKey(mm.Actions[0]): "todo_x"})
	if err != nil || mm.Version != 2 || mm.Actions[0].TodoID != "todo_x" || mm.Actions[1].TodoID != "" {
		t.Fatalf("by task: %v %+v", err, mm)
	}
	putRecording(t, e, recID, meetingUpload(2, now.Add(-time.Hour), "写计划", "发邮件", "补一句"), now)
	r := recordingNow(t, e, recID)
	if old, _ := e.Store.ReadMinutes(recID); r.MinutesState != recordingwire.MinutesPending || old == nil || old.Revision != 1 {
		t.Fatalf("new revision: %q %+v", r.MinutesState, old)
	}
	if states, _ := e.RecordingStates(); len(states) != 1 || states[0].MinutesState != recordingwire.MinutesPending {
		t.Fatalf("states %+v", states)
	}
	deleteDuring = true
	e.WriteMinutes(context.Background(), 2)
	if _, err := os.Stat(e.Store.Path(recordingwire.KindRecording, recID)); !os.IsNotExist(err) {
		t.Fatalf("the deleted recording's directory is back: %v", err)
	}
	if _, err := e.Store.ReadMinutes(recID); !errors.Is(err, kbwire.ErrNotFound) {
		t.Fatalf("minutes after delete: %v", err)
	}
}

// What the phone may send: a kind of meeting or note (any case), a calendar hint within its limits.
func TestRecordingUploadKindAndCalendar(t *testing.T) {
	e := goldenEngine(t, nil)
	now := time.Now()
	u := recUpload(1, now.Add(-time.Minute), false, "一句")
	u.Kind = " Meeting "
	u.Calendar = &recordingwire.RecordingCalendar{Title: "  ", Attendees: []string{" ", ""}}
	putRecording(t, e, recID, u, now)
	if r := recordingNow(t, e, recID); r.Kind != recordingwire.RecordingMeeting || r.Calendar != nil || r.MinutesState != recordingwire.MinutesPending {
		t.Fatalf("%q %+v %q", r.Kind, r.Calendar, r.MinutesState)
	}
	u.Revision, u.Kind = 2, ""
	putRecording(t, e, recID, u, now)
	if r := recordingNow(t, e, recID); r.Kind != recordingwire.RecordingNote || r.MinutesState != "" {
		t.Fatalf("note: %q %q", r.Kind, r.MinutesState)
	}
	for _, bad := range []recordingwire.RecordingUpload{
		{Kind: "lecture"},
		{Calendar: &recordingwire.RecordingCalendar{Title: strings.Repeat("长", maxCalendarTitle+1)}},
		{Calendar: &recordingwire.RecordingCalendar{Title: "t", Attendees: make([]string, maxCalendarAttendees+1)}},
		{Calendar: &recordingwire.RecordingCalendar{Title: "t", Attendees: []string{strings.Repeat("名", maxCalendarName+1)}}},
	} {
		bad.Revision, bad.StartedAt, bad.Device = 3, now, "phone"
		if _, err := e.PutRecording(recID, bad, now); !errors.Is(err, recordingwire.ErrBadRecording) {
			t.Errorf("%+v: %v", bad, err)
		}
	}
}

// A calendar item collected after the recording ended still names it within minutesMatchWait; after that, a recording
// nothing overlaps is left alone.
func TestMinutesLateCalendar(t *testing.T) {
	e := goldenEngine(t, &funcModel{f: func(int, string, string) (string, error) {
		return `{"title":"t","points":[{"text":"聊了排期","line":1}]}`, nil
	}})
	now := time.Now()
	long := strings.Split(strings.Repeat("聊了排期 ", 40), " ")[:40] // 400 s
	putRecording(t, e, recID, recUpload(1, now.Add(-10*time.Minute), true, long...), now)
	const old = "5f8fad5b-d9cb-469f-a165-70867728950e"
	putRecording(t, e, old, recUpload(1, now.Add(-3*time.Hour), true, long...), now)
	e.WriteMinutes(context.Background(), 2)
	if r := recordingNow(t, e, recID); r.Meeting != nil || r.MatchedRev != 0 || r.MinutesState != "" {
		t.Fatalf("no item yet: %+v rev %d %q", r.Meeting, r.MatchedRev, r.MinutesState)
	}
	if r := recordingNow(t, e, old); r.MatchedRev != 1 {
		t.Fatalf("an old recording nothing overlaps is not settled: rev %d", r.MatchedRev)
	}
	for _, it := range []*kb.Item{
		{Kind: recordingwire.KindMeeting, ID: "m9", Title: "临时讨论", At: now.Add(-9 * time.Minute)},
		{Kind: recordingwire.KindMeeting, ID: "m8", Title: "更早的讨论", At: now.Add(-3*time.Hour + time.Minute)},
	} {
		if err := e.Store.PutItem(it); err != nil {
			t.Fatal(err)
		}
	}
	if n := e.WriteMinutes(context.Background(), 2); n != 1 {
		t.Fatalf("wrote %d", n)
	}
	if r := recordingNow(t, e, recID); r.Meeting == nil || r.Meeting.ID != "m9" || r.Name != "临时讨论" || r.MinutesState != recordingwire.MinutesReady {
		t.Fatalf("late item: %+v %q %q", r.Meeting, r.Name, r.MinutesState)
	}
	if r := recordingNow(t, e, old); r.Meeting != nil {
		t.Fatalf("settled recording matched later: %+v", r.Meeting)
	}
}

// Made again: a version past both meta.json's and minutes.json's (a crash may have left them apart), to-dos already
// made carried over to the same task for the same person, the same task for two people kept as two; asked again
// while a model call was running, the minutes it brings don't settle the new request.
func TestMinutesRemade(t *testing.T) {
	var e *testEngine
	askDuring := false
	model := &funcModel{f: func(int, string, string) (string, error) {
		if askDuring {
			askDuring = false
			if err := e.AskMinutes(recID); err != nil {
				return "", err
			}
		}
		return `{"title":"t","actions":[{"who":"Ada","what":"写计划","line":1},{"who":"Bo","what":"写计划","line":1},{"what":"发邮件","line":2}]}`, nil
	}}
	e = goldenEngine(t, model)
	now := time.Now()
	putRecording(t, e, recID, meetingUpload(1, now.Add(-time.Hour), "Ada 和 Bo 都写计划", "发邮件"), now)
	e.WriteMinutes(context.Background(), 2)
	m, _ := e.Store.ReadMinutes(recID)
	if m == nil || len(m.Actions) != 3 {
		t.Fatalf("actions %+v", m)
	}
	if _, err := e.SetMinutesTodos(recID, 1, map[string]string{"a2": "todo_bo"}, nil); err != nil {
		t.Fatal(err)
	}
	// minutes.json one version ahead of meta.json.
	m, _ = e.Store.ReadMinutes(recID)
	m.Version = 5
	putMeetingMinutes(t, e, recID, *m)
	askDuring = true
	if err := e.AskMinutes(recID); err != nil {
		t.Fatal(err)
	}
	e.WriteMinutes(context.Background(), 2)
	m, _ = e.Store.ReadMinutes(recID)
	if m.Version != 6 || m.Actions[1].Who != "Bo" || m.Actions[1].TodoID != "todo_bo" || m.Actions[0].TodoID != "" {
		t.Fatalf("remade: v%d %+v", m.Version, m.Actions)
	}
	if r := recordingNow(t, e, recID); r.MinutesState != recordingwire.MinutesPending || r.MinutesVersion != 6 {
		t.Fatalf("asked during the call: %q v%d", r.MinutesState, r.MinutesVersion)
	}
	e.WriteMinutes(context.Background(), 2)
	if r := recordingNow(t, e, recID); r.MinutesState != recordingwire.MinutesReady || r.MinutesVersion != 7 {
		t.Fatalf("then: %q v%d", r.MinutesState, r.MinutesVersion)
	}
}

// A recording that stops being a meeting keeps the minutes it has and asks for no more; at most max are tried a round,
// written or not.
func TestMinutesNoLongerMeetingAndRoundBound(t *testing.T) {
	model := &funcModel{f: func(int, string, string) (string, error) { return `{"points":[{"text":"x","line":1}]}`, nil }}
	e := goldenEngine(t, model)
	now := time.Now()
	putRecording(t, e, recID, meetingUpload(1, now.Add(-time.Hour), "一句"), now)
	e.WriteMinutes(context.Background(), 2)
	u := recUpload(2, now.Add(-time.Hour), true, "一句", "又一句")
	putRecording(t, e, recID, u, now)
	if r := recordingNow(t, e, recID); r.MinutesState != "" {
		t.Fatalf("no longer a meeting: %q", r.MinutesState)
	}
	if m, err := e.Store.ReadMinutes(recID); err != nil || m.Version != 1 {
		t.Fatalf("its minutes: %+v %v", m, err)
	}
	calls := len(model.calls)
	e.WriteMinutes(context.Background(), 2)
	if len(model.calls) != calls {
		t.Fatal("made again for a recording that is no meeting")
	}
	model.f = func(int, string, string) (string, error) { return `{"points":[{"text":"x","line":99}]}`, nil }
	for i, id := range []string{"6f8fad5b-d9cb-469f-a165-70867728950e", "7f8fad5b-d9cb-469f-a165-70867728950e", "8f8fad5b-d9cb-469f-a165-70867728950e"} {
		putRecording(t, e, id, meetingUpload(1, now.Add(-time.Duration(i+1)*time.Minute), "一句"), now)
	}
	calls = len(model.calls)
	e.WriteMinutes(context.Background(), 2)
	if got := len(model.calls) - calls; got != 2 {
		t.Fatalf("%d tried in a round, want 2", got)
	}
}
