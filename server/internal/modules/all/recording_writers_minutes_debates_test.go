//go:build !persona_without_recording && !persona_core_only

package all_test

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/modules/recording/writers"
	"github.com/nwverse/persona/server/internal/recordingwire"
)

// TestMinutesDebatesLongMeeting verifies the four long-meeting changes through a forced two-part path:
// part notes carry debates under their own quota, notedLines collects debate position and outcome lines,
// out-of-chunk lines are dropped, and a cross-part disagreement survives final verification.
func TestMinutesDebatesLongMeeting(t *testing.T) {

	// End-to-end forced two-part meeting: side A in part 1 (line 2), side B in part 2 (line 6), settled on line 7.
	var calls [][2]string
	model := &funcModel{f: func(n int, system, user string) (string, error) {
		calls = append(calls, [2]string{system, user})
		switch n {
		case 1: // part 1 (lines 1..3)
			return `{"title":"Architecture review","points":[{"text":"Reviewed backup format","line":1}],
				"debates":[{"question":"Zip or plain folders for backups?","topic":"Backups","status":"open",
					"positions":[{"stance":"Use zip archives to save disk","line":2,"who":"Ada"},{"stance":"Bogus later line","line":6}]}]}`, nil
		case 2: // part 2 (lines 4..7)
			return `{"title":"Architecture review","points":[{"text":"Metrics stay under 200 MB","line":5}],
				"decisions":[{"text":"Use zip archives for backups","line":7}],
				"debates":[{"question":"Zip or plain folders for backups?","topic":"Backups","status":"settled",
					"positions":[{"stance":"Use plain folders for incremental sync","line":6,"who":"Bo"}],
					"outcome":{"text":"Use zip archives for now","line":7}}]}`, nil
		case 3: // merging call
			return `{"title":"Architecture review","headline":"Backups use zip archives",
				"conclusions":[{"text":"Backups use **zip archives**","line":7}],
				"topics":[{"title":"Backups","icon":"tooling",
					"points":[{"text":"Reviewed backup format","line":1},{"text":"Metrics stay under **200 MB**","line":5}],
					"decisions":[{"text":"Use **zip archives** for backups","line":7}]}],
				"debates":[{"question":"Should backups use zip archives or plain folders?","topic":"Backups","status":"settled",
					"positions":[
						{"stance":"Use zip archives to save disk","line":2,"who":"Ada"},
						{"stance":"Use plain folders for incremental sync","line":6,"who":"Bo"},
						{"stance":"Uncited filler line dropped","line":4}
					],
					"outcome":{"text":"Use zip archives for now","line":7}}]}`, nil
		default:
			return "", fmt.Errorf("unexpected call %d", n)
		}
	}}
	e := goldenEngine(t, model)
	writers.SetMinutesLimitsForTest(e.Writers, 270, 270)
	start := time.Date(2026, 11, 10, 14, 0, 0, 0, goldenZone)
	u := meetingUpload(1, start,
		"First let us review the backup storage format today.",
		"Ada proposes zip archives to save disk space.",
		"Next we check staging search latency numbers.",
		"Line four is an uncited filler transition note.",
		"Metrics pipeline stays under 200 MB all week.",
		"Bo argues for plain folders so incremental sync is easy.",
		"We decide to use zip archives for backups this release.",
	)
	u.Language = "en-US"
	u.Calendar = &recordingwire.RecordingCalendar{Title: "Architecture review", Attendees: []string{"Ada", "Bo"}}
	putRecording(t, e, recID, u, start.Add(time.Hour))

	if n := e.WriteMinutes(context.Background(), 2); n != 1 {
		t.Fatalf("wrote %d", n)
	}
	if len(calls) != 3 {
		t.Fatalf("got %d model calls, want 3 (2 parts + 1 merge)", len(calls))
	}
	mergeUser := calls[2][1]
	if !strings.Contains(mergeUser, "Use zip archives to save disk") ||
		!strings.Contains(mergeUser, "Use plain folders for incremental sync") ||
		strings.Contains(mergeUser, "Bogus later line") {
		t.Errorf("merge input missing part debates or kept out-of-chunk line:\n%s", mergeUser)
	}
	m, err := e.Store.ReadMinutes(recID)
	if err != nil {
		t.Fatal(err)
	}
	if len(m.Debates) != 1 {
		t.Fatalf("merged debates = %+v, want 1", m.Debates)
	}
	d := m.Debates[0]
	if d.Status != recordingwire.DebateSettled || d.At != 10 || len(d.Positions) != 2 ||
		d.Positions[0].At != 10 || d.Positions[0].Who != "Ada" ||
		d.Positions[1].At != 50 || d.Positions[1].Who != "Bo" ||
		d.Outcome == nil || d.Outcome.At != 60 || d.Outcome.Decision == nil || *d.Outcome.Decision != 0 {
		t.Errorf("cross-part debate: %+v", d)
	}
	if !strings.Contains(m.Markdown, "## Disagreements\n") || !strings.Contains(m.Markdown, "Use zip archives to save disk (Ada)") {
		t.Errorf("merged markdown lacks Disagreements:\n%s", m.Markdown)
	}
}

// TestMinutesDebatesRemadeTrimAndPhotoDelete verifies older recordings:
//  1. Minutes without debates -> confirm to-do -> AskMinutes -> WriteMinutes with debate:
//     new version has debates + Disagreements section (searchable via minutes.md) and to-do carries over.
//  2. Trimmed recording still answers ErrTranscriptExpired on AskMinutes.
//  3. Photo delete (photoUncite) removes photo-citing decisions/items, remaps outcome.decision, and keeps debates intact.
func TestMinutesDebatesRemadeTrimAndPhotoDelete(t *testing.T) {
	// 1. Older recording remade with debates; to-do carries over.
	withDebate := false
	model := &funcModel{f: func(int, string, string) (string, error) {
		if !withDebate {
			return `{"title":"Export sync","points":[{"text":"Reviewed export cap","line":1}],
				"actions":[{"who":"Bo","what":"Add regression test","line":4}]}`, nil
		}
		return `{"title":"Export sync","points":[{"text":"Reviewed export cap","line":1}],
			"decisions":[{"text":"Count cap per item","line":3}],
			"actions":[{"who":"Bo","what":"Add regression test","line":4}],
			"debates":[{"question":"Count cap per item or per recording?","status":"settled",
				"positions":[{"stance":"Per item avoids one large file blocking export","line":1,"who":"Ada"},
				             {"stance":"Per recording is easier to explain","line":2,"who":"Bo"}],
				"outcome":{"text":"Count per item","line":3}}]}`, nil
	}}
	e := goldenEngine(t, model)
	start := time.Date(2026, 11, 10, 14, 0, 0, 0, goldenZone)
	u := meetingUpload(1, start,
		"Ada wants the export cap per item.",
		"Bo prefers the export cap per recording.",
		"Decided to count the cap per item.",
		"Bo will add the regression test.",
	)
	u.Language = "en-US"
	u.Calendar = &recordingwire.RecordingCalendar{Title: "Export sync", Attendees: []string{"Ada", "Bo"}}
	putRecording(t, e, recID, u, start.Add(time.Hour))
	if n := e.WriteMinutes(context.Background(), 2); n != 1 {
		t.Fatalf("first write: %d", n)
	}
	m1, err := e.Store.ReadMinutes(recID)
	if err != nil || len(m1.Debates) != 0 || len(m1.Actions) != 1 {
		t.Fatalf("v1: %+v %v", m1, err)
	}
	if _, err := e.SetMinutesTodos(recID, m1.Version, map[string]string{m1.Actions[0].ID: "todo_bo"}, nil); err != nil {
		t.Fatal(err)
	}

	withDebate = true
	if err := e.AskMinutes(recID); err != nil {
		t.Fatalf("AskMinutes: %v", err)
	}
	if n := e.WriteMinutes(context.Background(), 2); n != 1 {
		t.Fatalf("remake write: %d", n)
	}
	m2, err := e.Store.ReadMinutes(recID)
	if err != nil {
		t.Fatal(err)
	}
	if m2.Version != m1.Version+1 || len(m2.Debates) != 1 || m2.Debates[0].Outcome == nil ||
		m2.Debates[0].Outcome.Decision == nil || *m2.Debates[0].Outcome.Decision != 0 {
		t.Fatalf("v2 debates: v%d %+v", m2.Version, m2.Debates)
	}
	if len(m2.Actions) != 1 || m2.Actions[0].TodoID != "todo_bo" {
		t.Fatalf("to-do did not carry over: %+v", m2.Actions)
	}
	if !strings.Contains(m2.Markdown, "## Disagreements\n") {
		t.Errorf("v2 markdown lacks Disagreements:\n%s", m2.Markdown)
	}
	if ms := e.Matches(recordingwire.KindRecording, recID, "easier to explain", 40); len(ms) != 1 || !strings.HasSuffix(ms[0].Path, "/minutes.md") {
		t.Errorf("disagreement not searchable in minutes.md: %+v", ms)
	}

	// 2. Trimmed recording still refuses AskMinutes with ErrTranscriptExpired.
	eTrim := goldenEngine(t, trimModel{t})
	eTrim.RecordingDaysFunc = func() int { return 14 }
	now := time.Date(2026, 11, 20, 12, 0, 0, 0, goldenZone)
	oldStart := now.AddDate(0, 0, -20)
	putRecording(t, eTrim, recID, meetingUpload(1, oldStart, "old transcript line"), oldStart)
	putMeetingMinutes(t, eTrim, recID, recordingwire.Minutes{Version: 1, Revision: 1, Title: "Old sync", When: "2026-10-31 12:00–12:01",
		Points: []recordingwire.MinutesPoint{{Text: "Old point", At: 0}}, Markdown: "# Old sync\n\n## Key points\n\n- [12:00:00] Old point"})
	changeRecording(t, eTrim, recID, func(r *recordingwire.Recording) { r.MinutesRev, r.MinutesVersion = 1, 1 })
	eTrim.PruneRecordings(now)
	if err := eTrim.AskMinutes(recID); !errors.Is(err, recordingwire.ErrTranscriptExpired) {
		t.Fatalf("trimmed AskMinutes = %v, want ErrTranscriptExpired", err)
	}

	// 3. Photo delete (photoUncite) keeps debates and Disagreements section intact and remaps outcome.decision.
	photoModel := &funcModel{f: func(int, string, string) (string, error) {
		return `{"title":"Photo sync","headline":"Export cap decided per item",
			"conclusions":[{"text":"From **whiteboard**","photo":1},{"text":"Cap **per item**","line":3}],
			"topics":[
				{"title":"Whiteboard","icon":"design","points":[{"text":"Board photocanary","photo":1}],"decisions":[{"text":"Follow photocanary","photo":1}]},
				{"title":"Export","icon":"progress","points":[{"text":"Export cap discussed","line":1}],"decisions":[{"text":"Count cap per item","line":3}]}
			],
			"debates":[{"question":"Per item or per recording?","topic":"Export","status":"settled",
				"positions":[{"stance":"Per item","line":1,"who":"Ada"},{"stance":"Per recording","line":2,"who":"Bo"}],
				"outcome":{"text":"Count per item","line":3}}]}`, nil
	}}
	ePhoto := goldenEngine(t, photoModel)
	uPhoto := meetingUpload(1, start,
		"Ada proposes counting per item.",
		"Bo prefers counting per recording.",
		"Decided to count per item.",
	)
	uPhoto.Language = "en-US"
	uPhoto.Calendar = &recordingwire.RecordingCalendar{Title: "Photo sync", Attendees: []string{"Ada", "Bo"}}
	putRecording(t, ePhoto, recID, uPhoto, start.Add(time.Hour))
	addPhoto(t, ePhoto, recID, photoUpload(1, 0, "Whiteboard", "photocanary"), false)
	if n := ePhoto.WriteMinutes(context.Background(), 2); n != 1 {
		t.Fatalf("photo write: %d", n)
	}
	before, err := ePhoto.Store.ReadMinutes(recID)
	if err != nil || len(before.Decisions) != 2 || len(before.Debates) != 1 ||
		before.Debates[0].Outcome == nil || before.Debates[0].Outcome.Decision == nil || *before.Debates[0].Outcome.Decision != 1 {
		t.Fatalf("before photo delete: decisions=%+v debates=%+v err=%v", before.Decisions, before.Debates, err)
	}
	if ok, err := ePhoto.PhotoDelete(recID, 1); !ok || err != nil {
		t.Fatalf("PhotoDelete: %v %v", ok, err)
	}
	after, err := ePhoto.Store.ReadMinutes(recID)
	if err != nil {
		t.Fatal(err)
	}
	if len(after.Decisions) != 1 || after.Decisions[0].Text != "Count cap per item" {
		t.Fatalf("after photo delete decisions: %+v", after.Decisions)
	}
	if len(after.Debates) != 1 || after.Debates[0].Outcome == nil || after.Debates[0].Outcome.Decision == nil ||
		*after.Debates[0].Outcome.Decision != 0 {
		t.Fatalf("after photo delete debates not preserved/remapped: %+v", after.Debates)
	}
	if strings.Contains(after.Markdown, "photocanary") || !strings.Contains(after.Markdown, "## Disagreements\n") ||
		!strings.Contains(after.Markdown, "Per item or per recording? (settled)") {
		t.Errorf("after photo delete markdown:\n%s", after.Markdown)
	}
}

func TestMinutesWithoutDebatesOnDisk(t *testing.T) {
	// 5. Minutes written without disagreements have no "debates" key in minutes.json.
	e2, m2, _ := writeOne(t, `{"title":"t","points":[{"text":"First","line":1}]}`)
	rawJSON := readFile(t, e2, recID, "minutes.json")
	if strings.Contains(rawJSON, `"debates"`) {
		t.Errorf("minutes.json carries debates key when absent: %s", rawJSON)
	}
	if strings.Contains(m2.Markdown, "Disagreements") {
		t.Errorf("markdown carries Disagreements when absent:\n%s", m2.Markdown)
	}
}
