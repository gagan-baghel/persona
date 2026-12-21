package materialalgo

import (
	"errors"
	"math"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	matwire "github.com/nwverse/persona/server/extensions/recording/materialalgo/wire"
)

func validUpload() Upload {
	return Upload{
		Revision:  1,
		StartedAt: time.Date(2026, 11, 5, 12, 0, 0, 0, time.UTC),
		Device:    "phone",
		Kind:      KindMeeting,
		Language:  " zh-CN ",
		Title:     "  Sprint   Review ",
		Segments:  []Segment{{Start: 0, Text: "hello"}},
		Bookmarks: []TranscriptBookmark{{At: 1, Label: "bm"}},
	}
}

func TestCleanUploadValidationOrderAndMessages(t *testing.T) {
	cases := []struct {
		name   string
		mutate func(*Upload)
		want   string
	}{
		{"revision zero", func(u *Upload) { u.Revision = 0 }, "revision must be > 0"},
		{"revision negative", func(u *Upload) { u.Revision = -3 }, "revision must be > 0"},
		{"started zero", func(u *Upload) { u.StartedAt = time.Time{} }, "started_at is required"},
		{"bad device", func(u *Upload) { u.Device = "desktop" }, "device must be phone, watch, computer or lark"},
		{"bad kind", func(u *Upload) { u.Kind = "nope" }, "kind must be meeting, note or day"},
		{"bad capture kind", func(u *Upload) {
			u.Capture = &Capture{Kind: "wechat"}
		}, "capture kind must be lark"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			u := validUpload()
			tc.mutate(&u)
			err := CleanUpload(&u)
			if err == nil {
				t.Fatal("expected error")
			}
			if !errors.Is(err, ErrBadUpload) {
				t.Fatalf("expected ErrBadUpload, got %v", err)
			}
			if want := "invalid recording: " + tc.want; err.Error() != want {
				t.Fatalf("error = %q, want %q", err.Error(), want)
			}
		})
	}
}

func TestCleanUploadNormalizesMeeting(t *testing.T) {
	u := validUpload()
	u.Segments = []Segment{
		{Start: 9, Text: "  second   line "},
		{Start: 0, Text: "first"},
		{Start: 4, Text: "   "}, // empty dropped
	}
	if err := CleanUpload(&u); err != nil {
		t.Fatal(err)
	}
	if u.Kind != KindMeeting {
		t.Fatalf("kind = %q", u.Kind)
	}
	if u.Language != "zh-CN" {
		t.Fatalf("language = %q", u.Language)
	}
	if u.Title != "Sprint Review" {
		t.Fatalf("title = %q", u.Title)
	}
	if u.Next != 3 { // positions count the original slice including the empty one
		t.Fatalf("next = %d", u.Next)
	}
	if len(u.Segments) != 2 {
		t.Fatalf("segments = %+v", u.Segments)
	}
	if u.Segments[0].Text != "first" || u.Segments[1].Text != "second   line" {
		t.Fatalf("segments not sorted/trimmed (internal spacing kept): %+v", u.Segments)
	}
}

func TestCleanUploadDefaultsEmptyKindToNote(t *testing.T) {
	u := validUpload()
	u.Kind = "  "
	if err := CleanUpload(&u); err != nil {
		t.Fatal(err)
	}
	if u.Kind != KindNote {
		t.Fatalf("kind = %q", u.Kind)
	}
}

func TestCleanUploadAcceptsDevices(t *testing.T) {
	for _, d := range []string{"phone", "watch", "computer", DeviceLark} {
		u := validUpload()
		u.Device = d
		if err := CleanUpload(&u); err != nil {
			t.Errorf("device %q: %v", d, err)
		}
	}
}

func TestCleanUploadTitleClipped(t *testing.T) {
	u := validUpload()
	u.Title = strings.Repeat("T", MaxOneLineRunes+5)
	if err := CleanUpload(&u); err != nil {
		t.Fatal(err)
	}
	if want := strings.Repeat("T", MaxOneLineRunes) + "…"; u.Title != want {
		t.Fatalf("title len %d, want clipped", len(u.Title))
	}
}

func TestCleanUploadSegmentLimit(t *testing.T) {
	t.Run("non-day refuses", func(t *testing.T) {
		u := validUpload()
		u.Segments = make([]Segment, MaxUploadSegments+1)
		err := CleanUpload(&u)
		if err == nil || !strings.Contains(err.Error(), "at most 20000 segments") {
			t.Fatalf("err = %v", err)
		}
	})
	t.Run("day marks DayFull and keeps going", func(t *testing.T) {
		u := validUpload()
		u.Kind = KindDay
		u.Day = "2026-11-05"
		u.Segments = make([]Segment, MaxUploadSegments+1)
		for i := range u.Segments {
			u.Segments[i] = Segment{Start: float64(i), Text: "x"}
		}
		if err := CleanUpload(&u); err != nil {
			t.Fatalf("day over limit should not refuse: %v", err)
		}
		if !u.DayFull {
			t.Fatal("expected DayFull")
		}
	})
}

func TestCleanUploadTextLimit(t *testing.T) {
	t.Run("non-day refuses", func(t *testing.T) {
		u := validUpload()
		u.Segments = []Segment{{Start: 0, Text: strings.Repeat("a", MaxUploadTextBytes+1)}}
		err := CleanUpload(&u)
		if err == nil || !strings.Contains(err.Error(), "the transcript is over 4194304 bytes") {
			t.Fatalf("err = %v", err)
		}
	})
	t.Run("day marks DayFull", func(t *testing.T) {
		u := validUpload()
		u.Kind = KindDay
		u.Day = "2026-11-05"
		u.Segments = []Segment{{Start: 0, Text: strings.Repeat("a", MaxUploadTextBytes+1)}}
		if err := CleanUpload(&u); err != nil {
			t.Fatal(err)
		}
		if !u.DayFull {
			t.Fatal("expected DayFull")
		}
	})
}

func TestCleanUploadEchoMarking(t *testing.T) {
	u := validUpload()
	u.Segments = []Segment{
		{Start: 0, End: 2, Text: "hello"},
		{Start: 10, End: 12, Text: "already marked", Echo: true},
	}
	u.Spoken = []SpokenSpan{{Start: 0, End: 2, Text: "hello"}}
	if err := CleanUpload(&u); err != nil {
		t.Fatal(err)
	}
	if !u.Segments[0].Echo {
		t.Fatal("expected the spoken-matching line to be marked echo")
	}
	if !u.Segments[1].Echo {
		t.Fatal("phone mark must stay")
	}
}

func TestCleanUploadCaptureCleaned(t *testing.T) {
	u := validUpload()
	u.Capture = &Capture{
		Kind:          "  LARK ",
		MeetingID:     "  mid ",
		MeetingNo:     " no ",
		BotOpenID:     " bot ",
		PageToken:     " pt ",
		CardMessageID: " cm ",
		CardChatID:    " cc ",
		Owner:         CaptureOwnerID(" ow "),
		Participants:  []string{"  Ada  ", "Ada", ""},
		JoinedAt:      time.Date(2026, 1, 2, 3, 4, 5, 0, time.FixedZone("X", 5*3600)),
	}
	if err := CleanUpload(&u); err != nil {
		t.Fatal(err)
	}
	c := u.Capture
	if c.Kind != CaptureKindLark || c.MeetingID != "mid" || c.MeetingNo != "no" || c.BotOpenID != "bot" ||
		c.PageToken != "pt" || c.CardMessageID != "cm" || c.CardChatID != "cc" || c.Owner != CaptureOwnerID("ow") {
		t.Fatalf("capture not trimmed: %+v", c)
	}
	// The owner keeps its strong named type through cleaning rather than being
	// flattened to a bare string (the PR #35273 ma-review P2).
	var _ CaptureOwnerID = c.Owner
	if got := reflect.TypeOf(c.Owner); got.Name() != "CaptureOwnerID" ||
		!strings.HasSuffix(got.PkgPath(), "materialalgo/wire") {
		t.Fatalf("Owner type = %v, want wire.CaptureOwnerID", got)
	}
	if !slices.Equal(c.Participants, []string{"Ada"}) {
		t.Fatalf("participants = %+v", c.Participants)
	}
	if c.JoinedAt.Format(time.RFC3339) != "2026-01-01T22:04:05Z" {
		t.Fatalf("JoinedAt not converted to UTC: %v", c.JoinedAt)
	}
}

// TestCaptureOwnerIDIsWireAlias pins the parent package alias to the wire
// contract type so callers name one strong type end to end.
func TestCaptureOwnerIDIsWireAlias(t *testing.T) {
	var fromWire matwire.CaptureOwnerID = "owner-7"
	var fromAlgo CaptureOwnerID = fromWire
	if string(fromAlgo) != "owner-7" {
		t.Fatalf("alias value = %q", fromAlgo)
	}
}

func TestCleanUploadCalendar(t *testing.T) {
	t.Run("cleans and clones", func(t *testing.T) {
		u := validUpload()
		u.Calendar = &Calendar{Title: "  Sprint   Review ", Location: "  Room\t3 ", Attendees: []string{"  Ada  ", "", "Bo\tLi", "Ada"}}
		if err := CleanUpload(&u); err != nil {
			t.Fatal(err)
		}
		if u.Calendar == nil || u.Calendar.Title != "Sprint Review" || u.Calendar.Location != "Room 3" ||
			!slices.Equal(u.Calendar.Attendees, []string{"Ada", "Bo Li"}) {
			t.Fatalf("calendar = %+v", u.Calendar)
		}
	})
	t.Run("blank dropped", func(t *testing.T) {
		u := validUpload()
		u.Calendar = &Calendar{Title: "   ", Location: "\n", Attendees: []string{"  "}}
		if err := CleanUpload(&u); err != nil {
			t.Fatal(err)
		}
		if u.Calendar != nil {
			t.Fatalf("expected nil calendar, got %+v", u.Calendar)
		}
	})
	t.Run("title overlong", func(t *testing.T) {
		u := validUpload()
		u.Calendar = &Calendar{Title: strings.Repeat("t", MaxCalendarTitle+1)}
		err := CleanUpload(&u)
		if err == nil || !strings.Contains(err.Error(), "calendar title and location are at most 200 characters") {
			t.Fatalf("err = %v", err)
		}
	})
	t.Run("too many attendees", func(t *testing.T) {
		u := validUpload()
		u.Calendar = &Calendar{Attendees: make([]string, MaxCalendarAttendees+1)}
		err := CleanUpload(&u)
		if err == nil || !strings.Contains(err.Error(), "at most 100 calendar attendees") {
			t.Fatalf("err = %v", err)
		}
	})
	t.Run("attendee overlong", func(t *testing.T) {
		u := validUpload()
		u.Calendar = &Calendar{Attendees: []string{strings.Repeat("a", MaxCalendarName+1)}}
		err := CleanUpload(&u)
		if err == nil || !strings.Contains(err.Error(), "a calendar attendee is at most 100 characters") {
			t.Fatalf("err = %v", err)
		}
	})
}

func TestCleanNames(t *testing.T) {
	got := CleanNames([]string{"  Ada  ", "", "Bo\tLi", "Ada", strings.Repeat("x", MaxCalendarName+1)})
	want := []string{"Ada", "Bo Li"}
	if !slices.Equal(got, want) {
		t.Fatalf("CleanNames = %+v, want %+v", got, want)
	}
	t.Run("cap at max attendees", func(t *testing.T) {
		in := make([]string, MaxCalendarAttendees+5)
		for i := range in {
			in[i] = string(rune('a'+i%26)) + string(rune('a'+i/26)) + "x"
		}
		if got := CleanNames(in); len(got) != MaxCalendarAttendees {
			t.Fatalf("len = %d", len(got))
		}
	})
}

func TestValidDay(t *testing.T) {
	for _, s := range []string{"2026-11-05", "2024-02-29"} {
		if !ValidDay(s) {
			t.Errorf("expected valid %q", s)
		}
	}
	for _, s := range []string{"2026-11-5", "2026/11/05", "2023-02-29", "not-a-day", "", "2026-13-01", "2026-11-32"} {
		if ValidDay(s) {
			t.Errorf("expected invalid %q", s)
		}
	}
}

func TestCleanUploadDay(t *testing.T) {
	base := func() Upload {
		u := validUpload()
		u.Kind = KindDay
		u.Day = " 2026-11-05 "
		u.TZ = " Asia/Shanghai "
		return u
	}
	t.Run("defaults part and drops calendar and spoken", func(t *testing.T) {
		u := base()
		u.Calendar = &Calendar{Title: "x"}
		u.Spoken = []SpokenSpan{{Start: 0, Text: "y"}}
		u.Segments = []Segment{{Start: 0, Text: "a"}}
		if err := CleanUpload(&u); err != nil {
			t.Fatal(err)
		}
		if u.Part != 1 || u.Day != "2026-11-05" || u.TZ != "Asia/Shanghai" {
			t.Fatalf("day fields = %+v", u)
		}
		if u.Calendar != nil || u.Spoken != nil {
			t.Fatalf("calendar/spoken must be dropped: cal=%v spoken=%v", u.Calendar, u.Spoken)
		}
	})
	t.Run("bad day", func(t *testing.T) {
		u := base()
		u.Day = "nope"
		err := CleanUpload(&u)
		if err == nil || err.Error() != "invalid recording: day must be a date, YYYY-MM-DD" {
			t.Fatalf("err = %v", err)
		}
	})
	t.Run("bad tz", func(t *testing.T) {
		u := base()
		u.TZ = "Not/AZone"
		err := CleanUpload(&u)
		if err == nil || !strings.Contains(err.Error(), "tz must be an IANA time zone") {
			t.Fatalf("err = %v", err)
		}
	})
	t.Run("local tz rejected like DayLocation", func(t *testing.T) {
		u := base()
		u.TZ = "Local"
		if err := CleanUpload(&u); err == nil {
			t.Fatal("Local must be rejected")
		}
	})
	t.Run("part range", func(t *testing.T) {
		for _, p := range []int{-1, 100} {
			u := base()
			u.Part = p
			if err := CleanUpload(&u); err == nil || !strings.Contains(err.Error(), "part must be 1 to 99") {
				t.Fatalf("part %d err = %v", p, err)
			}
		}
	})
	t.Run("coverage non-finite refused", func(t *testing.T) {
		u := base()
		u.Coverage = &Coverage{To: 1}
		u.Coverage.Gaps = []Gap{{From: 0, To: math.Inf(-1)}} // non-finite
		err := CleanUpload(&u)
		if err == nil || !strings.Contains(err.Error(), "coverage gaps must be numbers") {
			t.Fatalf("err = %v", err)
		}
	})
}

func TestMendCoverage(t *testing.T) {
	long := strings.Repeat("x", 40)
	c, err := MendCoverage(&Coverage{To: -5, Gaps: []Gap{
		{From: 300, To: 200, Reason: " paused "},    // ends swapped
		{From: 250, To: 400, Reason: "paused"},      // overlaps the one before, same reason: one
		{From: 400, To: 450, Reason: "paused"},      // touches it, same reason: one
		{From: 420, To: 500, Reason: "interrupted"}, // overlaps another reason: starts where it ends
		{From: 430, To: 440, Reason: "erased"},      // inside one before: gone
		{From: -10, To: 10, Reason: long},           // clamped, reason cut
		{From: 600, To: 600, Reason: "lost"},        // empty
		{From: 700, To: 800, Reason: "something new"},
		{From: 800, To: 810, Reason: GapErased}, // touches another reason: apart
	}})
	if err != nil {
		t.Fatal(err)
	}
	want := []Gap{{From: 0, To: 10, Reason: long[:MaxGapReasonBytes]}, {From: 200, To: 450, Reason: "paused"}, {From: 450, To: 500, Reason: "interrupted"}, {From: 700, To: 800, Reason: "something new"},
		{From: 800, To: 810, Reason: GapErased}}
	if c.To != 0 || !slices.Equal(c.Gaps, want) {
		t.Fatalf("mended %+v\nwant %+v", c, want)
	}
	if c, err := MendCoverage(nil); err != nil || c != nil {
		t.Fatalf("nil coverage -> %v, %v", c, err)
	}
	if _, err := MendCoverage(&Coverage{To: math.Inf(1)}); err == nil || !strings.Contains(err.Error(), "coverage.to must be a number") {
		t.Fatalf("non-finite To err = %v", err)
	}
}

func TestMendCoverageJoinsClosest(t *testing.T) {
	var gaps []Gap
	for i := range MaxCoverageGaps + 20 {
		at := float64(i * 100)
		if i%2 == 1 {
			at -= 50 // every other one closer to the one before
		}
		gaps = append(gaps, Gap{From: at, To: at + 10, Reason: GapPaused})
	}
	c, _ := MendCoverage(&Coverage{To: 1e6, Gaps: gaps})
	if len(c.Gaps) != MaxCoverageGaps {
		t.Fatalf("%d gaps", len(c.Gaps))
	}
	for i := 1; i < len(c.Gaps); i++ {
		if c.Gaps[i].From < c.Gaps[i-1].To {
			t.Fatalf("overlapping after joining: %+v %+v", c.Gaps[i-1], c.Gaps[i])
		}
	}
	if c.Gaps[0] != (Gap{From: 0, To: 60, Reason: GapPaused}) {
		t.Errorf("first joined %+v", c.Gaps[0])
	}
}
