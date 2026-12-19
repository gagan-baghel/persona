package livealgo

import (
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"

	"golang.org/x/text/unicode/norm"
)

// Fold normalizes s to NFC and lower-cases it, the same folding the writers'
// shim used for ranking terms and titles.
func Fold(s string) string { return norm.NFC.String(strings.ToLower(s)) }

// LatestPhotos are the last photos with words, at most n runes of them all
// (caption, recognized text and note), oldest first: the oldest one kept is cut
// to what is left, its caption first, then its text, then its note.
func LatestPhotos(photos []Photo, n int) []Photo {
	var out []Photo
	for i := len(photos) - 1; i >= 0 && n > 0; i-- {
		p := photos[i]
		words := utf8.RuneCountInString(p.Caption) + utf8.RuneCountInString(p.Text) + utf8.RuneCountInString(p.Note)
		if words == 0 {
			continue
		}
		if words > n {
			keep := func(s string) string {
				c := utf8.RuneCountInString(s)
				if c > n {
					s, c = string([]rune(s)[:n]), n
				}
				n -= c
				return s
			}
			p.Caption, p.Text, p.Note = keep(p.Caption), keep(p.Text), keep(p.Note)
			words = 0
		}
		n -= words
		out = append(out, p)
	}
	slices.Reverse(out)
	return out
}

// LatestLines is the last live sentences with text, at most n runes of it,
// oldest first.
func LatestLines(segs []Segment, n int) []Segment {
	var out []Segment
	for i := len(segs) - 1; i >= 0 && n > 0; i-- {
		sg := segs[i]
		if sg.Text == "" {
			continue
		}
		if c := utf8.RuneCountInString(sg.Text); c > n {
			r := []rune(sg.Text)
			sg.Text = string(r[len(r)-n:])
			n = 0
		} else {
			n -= c
		}
		out = append(out, sg)
	}
	slices.Reverse(out)
	return out
}

// CalendarHintTitle is the title of the phone's calendar hint only (the matched
// calendar item's title is a separate, host-side fallback).
func CalendarHintTitle(c *Calendar) string {
	if c != nil {
		return c.Title
	}
	return ""
}

// MaterialMinutes is m reduced to what the material may hold.
func MaterialMinutes(m Minutes) Minutes {
	out := Minutes{Title: m.Title, When: m.When, Attendees: slices.Clone(m.Attendees)}
	for _, p := range m.Points {
		out.Points = append(out.Points, MinutesPoint{Text: p.Text, Who: p.Who})
	}
	for _, d := range m.Decisions {
		out.Decisions = append(out.Decisions, MinutesItem{Text: d.Text})
	}
	for _, a := range m.Actions {
		out.Actions = append(out.Actions, MinutesAction{Who: a.Who, What: a.What, By: a.By, DueDate: a.DueDate, TodoID: a.TodoID})
	}
	for _, o := range m.Open {
		out.Open = append(out.Open, MinutesItem{Text: o.Text})
	}
	return out
}

// MeetingTerms is what ranks earlier meetings for a question asked in this
// one. Its fields stay private: the only cross-package use is
// BuildMeetingTerms followed by ScoreEarlierMeeting.
type MeetingTerms struct {
	question   map[string]bool
	titles     []string // this meeting's titles, folded (the user's, the calendar hint's)
	titleTerms map[string]bool
	attendees  []string // folded
}

// BuildMeetingTerms builds the ranking terms for the meeting the question is
// asked in: the question's terms, the folded own and calendar-hint titles
// (trimmed, de-duplicated), their joined terms and the folded attendees. The
// title/attendee folding and de-duplication mirror the writers' earlierMeetings
// setup exactly.
func BuildMeetingTerms(question, ownTitle, hintTitle string, attendees []string) MeetingTerms {
	t := MeetingTerms{question: TermsOf(question)}
	for _, title := range []string{ownTitle, hintTitle} {
		if title = Fold(strings.TrimSpace(title)); title != "" && !slices.Contains(t.titles, title) {
			t.titles = append(t.titles, title)
		}
	}
	t.titleTerms = TermsOf(strings.Join(t.titles, " "))
	for _, a := range attendees {
		t.attendees = append(t.attendees, Fold(a))
	}
	return t
}

// ScoreEarlierMeeting ranks an earlier meeting: the question's terms its
// minutes or projects hold count most, then the same title as this meeting, the
// title's terms, and the attendees both have. Recency breaks ties in the host.
func (t MeetingTerms) ScoreEarlierMeeting(m *EarlierMeeting) int {
	var text strings.Builder
	add := func(s ...string) {
		for _, x := range s {
			text.WriteString(x)
			text.WriteByte('\n')
		}
	}
	mm := &m.Minutes
	add(mm.Title)
	add(mm.Attendees...)
	for _, p := range mm.Points {
		add(p.Text, p.Who)
	}
	for _, d := range mm.Decisions {
		add(d.Text)
	}
	for _, a := range mm.Actions {
		add(a.Who, a.What, a.By)
	}
	for _, o := range mm.Open {
		add(o.Text)
	}
	for _, p := range m.Projects {
		add(p.Name)
	}
	has := TermsOf(text.String())
	score := 0
	for w := range t.question {
		if has[w] {
			score += 3
		}
	}
	title := Fold(strings.TrimSpace(mm.Title))
	if title != "" && slices.Contains(t.titles, title) {
		score += 8
	}
	titleHas := TermsOf(mm.Title)
	for w := range t.titleTerms {
		if titleHas[w] {
			score += 2
		}
	}
	for _, a := range mm.Attendees {
		if slices.Contains(t.attendees, Fold(a)) {
			score += 2
		}
	}
	return score
}

// TermsOf is the terms of s for ranking, folded: words of letters and digits
// (two runes or more, a few function words left out) and, for scripts written
// without spaces (Han, kana, Hangul), each pair of adjacent characters (a
// lone one by itself).
func TermsOf(s string) map[string]bool {
	out := map[string]bool{}
	var word, run []rune
	flushWord := func() {
		if len(word) >= 2 && !stopTerms[string(word)] {
			out[string(word)] = true
		}
		word = word[:0]
	}
	flushRun := func() {
		if len(run) == 1 {
			out[string(run)] = true
		}
		for i := 0; i+1 < len(run); i++ {
			out[string(run[i:i+2])] = true
		}
		run = run[:0]
	}
	for _, c := range Fold(s) {
		switch {
		case unicode.In(c, unicode.Han, unicode.Hiragana, unicode.Katakana, unicode.Hangul):
			flushWord()
			run = append(run, c)
		case unicode.IsLetter(c) || unicode.IsDigit(c):
			flushRun()
			word = append(word, c)
		default:
			flushWord()
			flushRun()
		}
	}
	flushWord()
	flushRun()
	return out
}

// stopTerms are words too common to rank by.
var stopTerms = map[string]bool{
	"the": true, "and": true, "for": true, "what": true, "did": true, "does": true, "about": true, "was": true,
	"were": true, "who": true, "how": true, "when": true, "with": true, "that": true, "this": true, "our": true,
	"you": true, "are": true, "is": true, "of": true, "to": true, "in": true, "on": true, "we": true, "it": true,
	"do": true, "an": true, "at": true, "be": true, "by": true, "or": true, "as": true, "last": true, "time": true,
}
