package livealgo

import (
	"fmt"
	"math"
	"regexp"
	"sort"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"
)

// CutBytes is s within n bytes, cut at a character boundary. Ported verbatim
// from writers.cutBytes.
func CutBytes(s string, n int) string {
	if len(s) <= n {
		return s
	}
	for n > 0 && !utf8.RuneStart(s[n]) {
		n--
	}
	return s[:n]
}

// TopicLine is a topic's title or note on one line, valid UTF-8.
func TopicLine(s string) string {
	return strings.Join(strings.Fields(strings.ToValidUTF8(s, "\uFFFD")), " ")
}

// CleanTopics is topics as the live log keeps them, or ErrBadTopics saying
// which limit they break: at most MaxTopics, each with a title of at most
// MaxTopicTitle characters and a state done, current or open (at most one
// current), at (when given) 0 or more seconds, a note of at most
// MaxTopicNote characters. Titles and notes are put on one line first; none at
// all is nil.
func CleanTopics(topics []Topic) ([]Topic, error) {
	if len(topics) > MaxTopics {
		return nil, fmt.Errorf("%w: %d topics, over the %d the meeting may have", ErrBadTopics, len(topics), MaxTopics)
	}
	var out []Topic
	current := 0
	for i, t := range topics {
		n := i + 1
		t.Title, t.Note = TopicLine(t.Title), TopicLine(t.Note)
		t.State = TopicState(strings.ToLower(strings.TrimSpace(string(t.State))))
		switch c := utf8.RuneCountInString(t.Title); {
		case c == 0:
			return nil, fmt.Errorf("%w: topic %d has no title", ErrBadTopics, n)
		case c > MaxTopicTitle:
			return nil, fmt.Errorf("%w: topic %d's title is %d characters, over the %d a title may have", ErrBadTopics, n, c, MaxTopicTitle)
		}
		switch t.State {
		case TopicDone, TopicOpen:
		case TopicCurrent:
			current++
		default:
			return nil, fmt.Errorf("%w: topic %d's state is %q, not done, current or open", ErrBadTopics, n, string(t.State))
		}
		if t.At != nil && (math.IsNaN(*t.At) || math.IsInf(*t.At, 0) || *t.At < 0) {
			return nil, fmt.Errorf("%w: topic %d's at is not 0 or more seconds from the meeting's start", ErrBadTopics, n)
		}
		if c := utf8.RuneCountInString(t.Note); c > MaxTopicNote {
			return nil, fmt.Errorf("%w: topic %d's note is %d characters, over the %d a note may have", ErrBadTopics, n, c, MaxTopicNote)
		}
		if t.At != nil {
			at := *t.At
			t.At = &at
		}
		out = append(out, t)
	}
	if current > 1 {
		return nil, fmt.Errorf("%w: %d topics are current, and at most one may be", ErrBadTopics, current)
	}
	return out, nil
}

// LiveClock is the clock time a batch gives the moment sec seconds from a
// recording's start at startedAt, in loc ("15:04"): the [HH:MM] of a batch's
// lines and the minute a highlight's said_at names, one function so the two
// never differ.
func LiveClock(startedAt time.Time, sec float64, loc *time.Location) string {
	return startedAt.Add(time.Duration(sec * float64(time.Second))).In(loc).Format("15:04")
}

// highlightSaidAt is H:MM or HH:MM, hours 0 to 23.
var highlightSaidAt = regexp.MustCompile(`^([01]?[0-9]|2[0-3]):[0-5][0-9]$`)

// HighlightMinute is the minute said (a said_at) names, as LiveClock writes it
// ("9:05" is "09:05"), brackets and spaces around it dropped; false when it
// is not H:MM or HH:MM.
func HighlightMinute(said string) (string, bool) {
	said = strings.TrimFunc(said, func(r rune) bool { return unicode.IsSpace(r) || r == '[' || r == ']' })
	if !highlightSaidAt.MatchString(said) {
		return "", false
	}
	if len(said) == len("9:05") {
		said = "0" + said
	}
	return said, true
}

// CleanHighlights is said as HighlightsSet resolves it, or ErrBadHighlights
// saying which limit it breaks: at most MaxHighlights, each an object with a
// string text and a string said_at, a text of 1 to MaxHighlightText characters
// once on one line, a said_at H:MM or HH:MM (put as HH:MM). None at all is
// nil.
func CleanHighlights(said []HighlightSaid) ([]HighlightSaid, error) {
	if len(said) > MaxHighlights {
		return nil, fmt.Errorf("%w: %d highlights, over the %d the meeting may have", ErrBadHighlights, len(said), MaxHighlights)
	}
	var out []HighlightSaid
	for i, h := range said {
		n := i + 1
		if h.Malformed {
			return nil, fmt.Errorf("%w: highlight %d is not an object with a string text and a string said_at", ErrBadHighlights, n)
		}
		h.Text = TopicLine(h.Text)
		switch c := utf8.RuneCountInString(h.Text); {
		case c == 0:
			return nil, fmt.Errorf("%w: highlight %d has no text", ErrBadHighlights, n)
		case c > MaxHighlightText:
			return nil, fmt.Errorf("%w: highlight %d's text is %d characters, over the %d a highlight may have", ErrBadHighlights, n, c, MaxHighlightText)
		}
		minute, ok := HighlightMinute(h.SaidAt)
		if !ok {
			return nil, fmt.Errorf("%w: highlight %d's said_at is %q, not the H:MM or HH:MM of a batch line", ErrBadHighlights, n, h.SaidAt)
		}
		out = append(out, HighlightSaid{Text: h.Text, SaidAt: minute})
	}
	return out, nil
}

// HighlightsResolved are clean's highlights with the moments of their minutes in
// recording r's live log segs (HighlightLines), sorted by at (those of one
// minute in the order given); ErrBadHighlights for one whose minute has no
// line.
func HighlightsResolved(clean []HighlightSaid, segs []Segment, startedAt time.Time, loc *time.Location) ([]Highlight, error) {
	if len(clean) == 0 {
		return nil, nil
	}
	clocks := make([]string, len(segs)) // each line's minute as a batch writes it; "" for a placeholder, which never counts
	for i, sg := range segs {
		if sg.Text != "" {
			clocks[i] = LiveClock(startedAt, sg.Start, loc)
		}
	}
	var out []Highlight
	for i, h := range clean {
		at, end, ok := HighlightLines(segs, clocks, h.SaidAt)
		if !ok {
			return nil, fmt.Errorf("%w: highlight %d's said_at %s is not the minute of any line of the meeting so far", ErrBadHighlights, i+1, h.SaidAt)
		}
		out = append(out, Highlight{Text: h.Text, At: at, End: end})
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].At < out[j].At })
	return out, nil
}

// HighlightLines is minute (HH:MM) in the live log segs, whose lines a batch
// writes at clocks: the earliest start and the latest end of the positions whose
// clock is minute. A minute the clock shows twice (it went back an hour) is its
// first occurrence: the lines that start within a minute of the earliest.
// False when no line is in it.
func HighlightLines(segs []Segment, clocks []string, minute string) (at, end float64, ok bool) {
	for i, sg := range segs {
		if clocks[i] == minute && (!ok || sg.Start < at) {
			at, ok = sg.Start, true
		}
	}
	if !ok {
		return 0, 0, false
	}
	end = at
	for i, sg := range segs {
		if clocks[i] == minute && sg.Start-at < 60 {
			end = max(end, sg.End)
		}
	}
	return at, end, true
}
