package recapalgo

import (
	"strings"
	"time"
	"unicode/utf8"

	"github.com/nwverse/persona/sdk/go/textfmt"

	minutesalgo "github.com/nwverse/persona/server/extensions/recording/minutesalgo"
)

// firstN returns s capped to n elements (the same backing slice when not
// capped), a verbatim move of writers.firstN.
func firstN[T any](s []T, n int) []T { return minutesalgo.FirstN(s, n) }

// clip is the hub's rune clip with an ellipsis.
func clip(s string, n int) string { return textfmt.Clip(s, n) }

// clipRunes normalizes whitespace then clips to n runes, as writers.clipRunes.
func clipRunes(s string, n int) string {
	return clip(strings.Join(strings.Fields(s), " "), n)
}

// clipText caps a built point/action text at TextRunes.
func clipText(s string) string { return clipRunes(s, TextRunes) }

// oneLine joins whitespace runs and clips to 200 runes, as writers.oneLine.
func oneLine(s string) string { return clip(strings.Join(strings.Fields(s), " "), 200) }

// speakerTag renders a merged speaker id as the prompt label ("S2"/"S2?"),
// identical to writers.formatPromptSpeaker.
func speakerTag(id SpeakerID, unsure bool) string {
	return minutesalgo.FormatPromptSpeaker(string(id), unsure)
}

// lineWeight is the rune budget of a recap line for chunking, including the
// optional speaker marker. Recap lines never carry a Persona marker, so this is
// the minutes weight without that branch.
func lineWeight(l Line) int {
	w := utf8.RuneCountInString(l.Text) + 16
	if tag := speakerTag(l.Speaker, l.Unsure); tag != "" {
		w += len(tag) + 3 // "〔" + tag + "〕 "
	}
	return w
}

// seconds maps a float recording-seconds offset to a duration.
func seconds(sec float64) time.Duration { return time.Duration(sec * float64(time.Second)) }

// clock formats a seconds offset from start in zone as HH:MM, as recapClock.
func clock(start time.Time, sec float64, zone *time.Location) string {
	return start.Add(seconds(sec)).In(zone).Format("15:04")
}

// HourStart is the start of t's clock hour in zone, by the zone's offset at t,
// so every hour is an hour of absolute time: the hour a fall-back repeats is
// two of them, never one of two hours. Verbatim move of recordingwire.HourStart.
func HourStart(t time.Time, zone *time.Location) time.Time {
	_, off := t.In(zone).Zone()
	shift := time.Duration(off) * time.Second
	return t.Add(shift).Truncate(time.Hour).Add(-shift).In(zone)
}

// normalizeKind maps a model-written kind onto the closed meeting/outside set.
func NormalizeEntryKind(k EntryKind) EntryKind {
	if strings.EqualFold(strings.TrimSpace(string(k)), string(EntryMeeting)) {
		return EntryMeeting
	}
	return EntryOutside
}
