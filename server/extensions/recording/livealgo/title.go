package livealgo

import (
	"strings"
	"time"
	"unicode/utf8"

	minutesalgo "github.com/nwverse/persona/server/extensions/recording/minutesalgo"
)

// LiveTitleDue reports whether the recording snapshot is still unnamed by
// anybody and has enough new text for its next live title. The rules are the
// writers' liveTitleDue, driven by a pure input snapshot.
func LiveTitleDue(in TitleDueInput, now time.Time) bool {
	switch {
	case in.Complete, in.Trimmed, in.Kind == RecordingDay:
		return false
	case in.Renamed != "" || in.Title != "" || in.CalendarTitle != "": // the owner's or the calendar's name comes first
		return false
	case in.AITitleFrom.Settled(): // settled by the summary or the minutes
		return false
	case in.Chars < LiveTitleFirstChars, in.LiveTitles >= LiveTitleMax, now.Sub(in.Updated) > LiveTitleStale:
		return false
	case in.LiveTitles > 0 && (now.Sub(in.LiveTitleAt) < LiveTitleEvery || in.Chars < 2*in.LiveTitleChars):
		return false
	}
	return true
}

// TitleLine is a title the model wrote, on one line, without marks or the
// quotes around it, at most TitleRunes.
func TitleLine(s string) string {
	s = strings.Join(strings.Fields(minutesalgo.StripMarks(s)), " ")
	s = strings.TrimSpace(strings.Trim(s, "\"'“”‘’「」『』《》"))
	return minutesalgo.ClipAtMost(s, TitleRunes)
}

// HeadAndTail is s when it has at most head+tail runes, else its first head and
// last tail runes around a mark.
func HeadAndTail(s string, head, tail int) string {
	if utf8.RuneCountInString(s) <= head+tail {
		return s
	}
	r := []rune(s)
	return string(r[:head]) + "\n…（中间省略）…\n" + string(r[len(r)-tail:])
}
