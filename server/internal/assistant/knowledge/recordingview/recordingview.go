package recordingview

import (
	"fmt"
	"math"
	"sort"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/nwverse/persona/server/internal/kbwire"
	"github.com/nwverse/persona/server/internal/recordingwire"
)

const (
	secondsPerHour      = 3600
	secondsPerDay       = 24 * secondsPerHour
	maxSpeakersPerHour  = 3
	maxBookmarksPerHour = 2
	maxSpeakerNameRunes = 24
	maxBookmarkRunes    = 32
)

// ParseClock parses an hour-and-minute or hour-minute-second clock value in local recording time.
func ParseClock(value string) (int, error) {
	raw := strings.TrimSpace(value)
	parts := strings.Split(raw, ":")
	if len(parts) != 2 && len(parts) != 3 {
		return 0, fmt.Errorf("invalid clock time %q: want HH:MM or HH:MM:SS", value)
	}
	if len(parts[0]) < 1 || len(parts[0]) > 2 || len(parts[1]) != 2 || (len(parts) == 3 && len(parts[2]) != 2) {
		return 0, fmt.Errorf("invalid clock time %q: want HH:MM or HH:MM:SS", value)
	}
	numbers := make([]int, len(parts))
	for i, part := range parts {
		for _, r := range part {
			if r < '0' || r > '9' {
				return 0, fmt.Errorf("invalid clock time %q: want HH:MM or HH:MM:SS", value)
			}
		}
		n, err := strconv.Atoi(part)
		if err != nil {
			return 0, fmt.Errorf("invalid clock time %q: want HH:MM or HH:MM:SS", value)
		}
		numbers[i] = n
	}
	if numbers[0] > 23 || numbers[1] > 59 || (len(numbers) == 3 && numbers[2] > 59) {
		return 0, fmt.Errorf("clock time %q is outside 00:00:00 through 23:59:59", value)
	}
	return numbers[0]*secondsPerHour + numbers[1]*60 + valueSecond(numbers), nil
}

func valueSecond(parts []int) int {
	if len(parts) == 3 {
		return parts[2]
	}
	return 0
}

// ParseWindow validates optional from/to clock values. The returned interval is half-open: from inclusive, to
// exclusive. Empty sides are unbounded within the recording's local clock day.
func ParseWindow(from, to string) (lo, hi int, active bool, err error) {
	lo, hi = 0, secondsPerDay
	from, to = strings.TrimSpace(from), strings.TrimSpace(to)
	if from != "" {
		lo, err = ParseClock(from)
		if err != nil {
			return 0, 0, false, fmt.Errorf("from: %w", err)
		}
	}
	if to != "" {
		hi, err = ParseClock(to)
		if err != nil {
			return 0, 0, false, fmt.Errorf("to: %w", err)
		}
	}
	active = from != "" || to != ""
	if active && lo > hi {
		return 0, 0, false, fmt.Errorf("from must not be later than to (%s is after %s)", from, to)
	}
	return lo, hi, active, nil
}

type entry struct {
	offset   float64
	clock    int
	text     string
	speaker  string
	number   int
	bookmark bool
}

// SelectLines renders the complete transcript in display order, or only the lines whose start clock is inside the
// optional half-open window. Bookmarks use the same clock as the transcript segments.
func SelectLines(
	segments []kbwire.RecordingSegment,
	recording recordingwire.Recording,
	zone *time.Location,
	from, to string,
) ([]string, error) {
	lo, hi, active, err := ParseWindow(from, to)
	if err != nil {
		return nil, err
	}
	entries := buildEntries(segments, recording.Bookmarks, recording.StartedAt, zone)
	lines := make([]string, 0, len(entries))
	for _, e := range entries {
		if active && (e.clock < lo || e.clock >= hi) {
			continue
		}
		lines = append(lines, renderEntry(e))
	}
	return lines, nil
}

// HourIndex returns a compact directory of active local-clock hours. It is empty when the recording has no
// transcript lines. Speaker shares are character shares among segments that carry a speaker id.
func HourIndex(
	segments []kbwire.RecordingSegment,
	recording recordingwire.Recording,
	zone *time.Location,
	speakers *kbwire.DetailSpeakers,
) string {
	entries := buildEntries(segments, recording.Bookmarks, recording.StartedAt, zone)
	if len(entries) == 0 {
		return ""
	}
	names := speakerNames(speakers)
	type hour struct {
		hour      int
		lines     int
		chars     int
		speakers  map[string]int
		bookmarks []entry
		firstN    int
		lastN     int
	}
	byHour := map[int]*hour{}
	order := make([]int, 0, 24)
	for _, e := range entries {
		h := e.clock / secondsPerHour
		st := byHour[h]
		if st == nil {
			st = &hour{hour: h, speakers: map[string]int{}}
			byHour[h] = st
			order = append(order, h)
		}
		st.lines++
		if e.bookmark {
			st.bookmarks = append(st.bookmarks, e)
			continue
		}
		runes := utf8.RuneCountInString(e.text)
		st.chars += runes
		if e.speaker != "" {
			st.speakers[e.speaker] += runes
		}
		if e.number > 0 {
			if st.firstN == 0 || e.number < st.firstN {
				st.firstN = e.number
			}
			st.lastN = max(st.lastN, e.number)
		}
	}
	var b strings.Builder
	b.WriteString("[transcript hour index; local recording time]\n")
	for _, h := range order {
		st := byHour[h]
		fmt.Fprintf(&b, "%02d:00-%02d:59: %d lines, %d chars", st.hour, st.hour, st.lines, st.chars)
		if shares := speakerShares(st.speakers, names); len(shares) > 0 {
			b.WriteString("; speakers ")
			b.WriteString(strings.Join(shares, ", "))
		}
		if st.firstN > 0 {
			if st.firstN == st.lastN {
				fmt.Fprintf(&b, "; segment %d", st.firstN)
			} else {
				fmt.Fprintf(&b, "; segments %d-%d", st.firstN, st.lastN)
			}
		}
		if len(st.bookmarks) > 0 {
			b.WriteString("; bookmarks ")
			shown := min(len(st.bookmarks), maxBookmarksPerHour)
			for i := 0; i < shown; i++ {
				if i > 0 {
					b.WriteString(", ")
				}
				b.WriteString(formatClock(st.bookmarks[i].clock))
				if label := clipRunes(st.bookmarks[i].text, maxBookmarkRunes); label != "" {
					fmt.Fprintf(&b, " %q", label)
				}
			}
			if len(st.bookmarks) > shown {
				fmt.Fprintf(&b, " (+%d more)", len(st.bookmarks)-shown)
			}
		}
		b.WriteByte('\n')
	}
	b.WriteString("Use from=\"HH:MM\" to=\"HH:MM\" for a range (from inclusive, to exclusive), or " +
		"section=\"messages\" offset=<line> limit=<n> to page transcript lines from offset 0.\n")
	return b.String()
}

func buildEntries(
	segments []kbwire.RecordingSegment,
	bookmarks []recordingwire.RecordingBookmark,
	startedAt time.Time,
	zone *time.Location,
) []entry {
	entries := make([]entry, 0, len(segments)+len(bookmarks))
	for _, sg := range segments {
		if math.IsNaN(sg.Start) || math.IsInf(sg.Start, 0) {
			continue
		}
		text := strings.Join(strings.Fields(sg.Text), " ")
		if text == "" {
			continue
		}
		if sg.Echo {
			text = "[Persona echo] " + text
		}
		entries = append(entries, entry{
			offset:  sg.Start,
			clock:   clockAt(startedAt, zone, sg.Start),
			text:    text,
			speaker: string(sg.Speaker),
			number:  sg.N,
		})
	}
	for _, mark := range bookmarks {
		if math.IsNaN(mark.At) || math.IsInf(mark.At, 0) {
			continue
		}
		entries = append(entries, entry{
			offset:   mark.At,
			clock:    clockAt(startedAt, zone, mark.At),
			text:     strings.Join(strings.Fields(mark.Label), " "),
			bookmark: true,
		})
	}
	sort.SliceStable(entries, func(i, j int) bool { return entries[i].offset < entries[j].offset })
	return entries
}

func clockAt(startedAt time.Time, zone *time.Location, offset float64) int {
	at := startedAt.Add(time.Duration(offset * float64(time.Second)))
	if zone != nil {
		at = at.In(zone)
	}
	hour, minute, second := at.Clock()
	return hour*secondsPerHour + minute*60 + second
}

func renderEntry(e entry) string {
	if e.bookmark {
		if e.text == "" {
			return fmt.Sprintf("- %s [bookmark]", formatClock(e.clock))
		}
		return fmt.Sprintf("- %s [bookmark] %s", formatClock(e.clock), e.text)
	}
	return fmt.Sprintf("- %s %s", formatClock(e.clock), e.text)
}

func formatClock(seconds int) string {
	return fmt.Sprintf("%02d:%02d:%02d", seconds/secondsPerHour, seconds%secondsPerHour/60, seconds%60)
}

func speakerNames(speakers *kbwire.DetailSpeakers) map[string]string {
	names := map[string]string{}
	if speakers == nil {
		return names
	}
	for _, person := range speakers.People {
		id := string(person.ID)
		name := strings.TrimSpace(person.Name)
		if name == "" {
			name = id
		}
		names[id] = clipRunes(strings.Join(strings.Fields(name), " "), maxSpeakerNameRunes)
	}
	return names
}

func speakerShares(counts map[string]int, names map[string]string) []string {
	type share struct {
		id    string
		chars int
	}
	total := 0
	shares := make([]share, 0, len(counts))
	for id, chars := range counts {
		if chars <= 0 {
			continue
		}
		total += chars
		shares = append(shares, share{id: id, chars: chars})
	}
	if total == 0 {
		return nil
	}
	sort.Slice(shares, func(i, j int) bool {
		if shares[i].chars != shares[j].chars {
			return shares[i].chars > shares[j].chars
		}
		return shares[i].id < shares[j].id
	})
	out := make([]string, 0, min(len(shares), maxSpeakersPerHour))
	for _, sh := range shares[:min(len(shares), maxSpeakersPerHour)] {
		name := names[sh.id]
		if name == "" {
			name = sh.id
		}
		out = append(out, fmt.Sprintf("%s %d%%", name, sh.chars*100/total))
	}
	return out
}

func clipRunes(value string, limit int) string {
	if limit <= 0 || utf8.RuneCountInString(value) <= limit {
		return value
	}
	runes := []rune(value)
	return string(runes[:limit]) + "…"
}
