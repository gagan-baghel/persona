package writers

import "testing"

// Meeting.Clone copies Speakers deeply so mutating the clone never mutates the original.
func TestMeetingCloneCopiesSpeakersDeeply(t *testing.T) {
	orig := Meeting{
		Speakers: &MeetingSpeakers{
			State:   SpeakerStateReady,
			Quality: SpeakerQualityOk,
			Next:    3,
			People:  []SpeakerPerson{{ID: "s1", Name: "Ada"}, {ID: "s2"}},
			Stats:   map[SpeakerID]SpeakerStat{"s1": {Seconds: 80, Lines: 3}, "s2": {Seconds: 40, Lines: 2}},
			Edits:   SpeakerEdits{Name: 1},
		},
		Revs: map[string]int64{PartSpeakers: 2},
	}
	cloned := orig.Clone()
	cloned.Speakers.People[0].Name = "Changed"
	cloned.Speakers.Stats["s1"] = SpeakerStat{Seconds: 1, Lines: 1}
	cloned.Revs[PartSpeakers] = 99
	if orig.Speakers.People[0].Name != "Ada" || orig.Speakers.Stats["s1"].Seconds != 80 || orig.Revs[PartSpeakers] != 2 {
		t.Fatalf("mutating clone affected original: %+v", orig.Speakers)
	}
}
