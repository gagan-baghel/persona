package writers

import (
	"errors"
	"slices"
	"strings"
	"testing"
	"time"
)

func TestCleanUploadCalendarDoesNotMutateCaller(t *testing.T) {
	now := time.Date(2026, 11, 5, 12, 0, 0, 0, goldenZone)
	t.Run("success clones struct and attendees", func(t *testing.T) {
		origAttendees := []string{"  Ada  ", "", "Bo\tLi", "Ada"}
		origCal := &RecordingCalendar{
			Title:     "  Sprint   Review ",
			Location:  "  Room\t3 ",
			Attendees: origAttendees,
		}
		u := recUpload(1, now, false, "hello")
		u.Calendar = origCal
		if err := cleanUpload(&u); err != nil {
			t.Fatalf("cleanUpload: %v", err)
		}
		if u.Calendar == nil || u.Calendar == origCal {
			t.Fatalf("expected cloned Calendar pointer, got %p (orig %p)", u.Calendar, origCal)
		}
		if u.Calendar.Title != "Sprint Review" || u.Calendar.Location != "Room 3" || !slices.Equal(u.Calendar.Attendees, []string{"Ada", "Bo Li"}) {
			t.Fatalf("unexpected cleaned calendar: %+v", u.Calendar)
		}
		if origCal.Title != "  Sprint   Review " || origCal.Location != "  Room\t3 " {
			t.Fatalf("caller Calendar title/location mutated: %+v", origCal)
		}
		wantOrig := []string{"  Ada  ", "", "Bo\tLi", "Ada"}
		if !slices.Equal(origCal.Attendees, wantOrig) || !slices.Equal(origAttendees, wantOrig) {
			t.Fatalf("caller Attendees mutated: struct=%q slice=%q", origCal.Attendees, origAttendees)
		}
	})

	t.Run("blank calendar dropped without mutating caller", func(t *testing.T) {
		origAttendees := []string{"  ", "\t"}
		origCal := &RecordingCalendar{Title: "   ", Location: "\n", Attendees: origAttendees}
		u := recUpload(1, now, false, "hello")
		u.Calendar = origCal
		if err := cleanUpload(&u); err != nil {
			t.Fatalf("cleanUpload: %v", err)
		}
		if u.Calendar != nil {
			t.Fatalf("expected blank calendar to be dropped, got %+v", u.Calendar)
		}
		if origCal.Title != "   " || origCal.Location != "\n" || !slices.Equal(origCal.Attendees, []string{"  ", "\t"}) {
			t.Fatalf("caller Calendar mutated when dropped: %+v", origCal)
		}
	})

	t.Run("overlong attendee error does not mutate caller", func(t *testing.T) {
		overlong := strings.Repeat("a", maxCalendarName+1)
		origAttendees := []string{"  Ada  ", "", "  Bo  ", overlong}
		origCal := &RecordingCalendar{
			Title:     "  Weekly   Sync ",
			Location:  "  Hall   A ",
			Attendees: origAttendees,
		}
		u := recUpload(1, now, false, "hello")
		u.Calendar = origCal
		if err := cleanUpload(&u); !errors.Is(err, ErrBadRecording) {
			t.Fatalf("expected ErrBadRecording, got %v", err)
		}
		if origCal.Title != "  Weekly   Sync " || origCal.Location != "  Hall   A " {
			t.Fatalf("caller Calendar title/location mutated on error: %+v", origCal)
		}
		wantOrig := []string{"  Ada  ", "", "  Bo  ", overlong}
		if !slices.Equal(origCal.Attendees, wantOrig) || !slices.Equal(origAttendees, wantOrig) {
			t.Fatalf("caller Attendees mutated on error: struct=%q slice=%q", origCal.Attendees, origAttendees)
		}
	})

	t.Run("overlong location error does not mutate caller", func(t *testing.T) {
		overlong := "  " + strings.Repeat("b", maxCalendarTitle+1) + "  "
		origCal := &RecordingCalendar{
			Title:    "  Design   Review ",
			Location: overlong,
		}
		u := recUpload(1, now, false, "hello")
		u.Calendar = origCal
		if err := cleanUpload(&u); !errors.Is(err, ErrBadRecording) {
			t.Fatalf("expected ErrBadRecording, got %v", err)
		}
		if origCal.Title != "  Design   Review " || origCal.Location != overlong {
			t.Fatalf("caller Calendar mutated on overlong location error: %+v", origCal)
		}
	})
}
