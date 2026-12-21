package recording

import (
	"testing"

	"github.com/nwverse/persona/server/internal/i18n"
	"github.com/nwverse/persona/server/internal/recordingwire"
)

func TestDayRecordingNameUsesOwnerLanguage(t *testing.T) {
	s := newServiceOn(t, newFakeHub(), &memStore{})
	e, err := s.KB(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	const day = "2026-11-11"
	if got := e.hooks.DayRecordingName(day); got != i18n.T(s.Lang(t.Context()), "assistant-day-recap.name", i18n.Args{"date": day}) {
		t.Fatalf("name %q", got)
	}
}

// The push counts only meetings the hub knows of (#5051): a day with one recorded meeting, and a one-to-one, a hallway
// chat and lunch the model still called meetings, reads "1 meeting"; the same meeting in a second entry counts once.
func TestDayRecapCountsOnlyKnownMeetings(t *testing.T) {
	known := &recordingwire.MeetingRef{Kind: recordingwire.KindRecording, ID: "rec-standup", Name: "Standup"}
	d := recordingwire.DayRecap{Timeline: []recordingwire.DayRecapEntry{
		{Kind: recordingwire.RecapMeeting, Title: "Standup", Meeting: known},
		{Kind: recordingwire.RecapMeeting, Title: "One-to-one about the release"},
		{Kind: recordingwire.RecapMeeting, Title: "Hallway chat"},
		{Kind: recordingwire.RecapMeeting, Title: "Lunch", Meeting: &recordingwire.MeetingRef{}},
		{Kind: recordingwire.RecapOutside, Title: "Writing the report"},
		{Kind: recordingwire.RecapMeeting, Title: "Standup, after the break", Meeting: known},
	}, Actions: []recordingwire.MinutesAction{{What: "send the notes"}}}
	if meetings, actions := dayRecapCounts([]recordingwire.DayRecap{d}); meetings != 1 || actions != 1 {
		t.Fatalf("meetings %d actions %d, want 1 and 1", meetings, actions)
	}
}
