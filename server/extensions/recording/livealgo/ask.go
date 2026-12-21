package livealgo

import (
	"cmp"
	"encoding/json"
	"fmt"
	"regexp"
	"slices"
	"strings"
	"unicode/utf8"

	askwire "github.com/nwverse/persona/server/extensions/recording/livealgo/wire"
)

// Live question-and-answer and answer-formatting rules, ported verbatim from
// the recording module's meeting_ask.go and meeting_room_ask.go for Wave
// B2-5f (Tracking #34719). The constants are the single home of the limits;
// the host keeps same-named aliases so its existing call sites and tests read
// unchanged.
const (
	// HeardSeconds is how long before a tap an untyped question's spoken lines
	// are taken from.
	HeardSeconds = 45.0
	// MaxAnswerRunes is the most runes a model answer keeps.
	MaxAnswerRunes = 400
)

// Strong contract aliases so callers name them livealgo.AskSource and friends.
type (
	AskSourceKind = askwire.AskSourceKind
	AskSourceID   = askwire.AskSourceID
	AskSource     = askwire.AskSource
)

// Answer source kinds re-exported under the package's names. Their values are
// the stored wire kinds ("recordings"/"projects"), not the singular resource
// names the model sometimes uses.
const (
	AskSourceRecording = askwire.AskSourceRecording
	AskSourceProject   = askwire.AskSourceProject
)

// oneLine collapses every run of white space (line breaks among them) to one
// space and trims, exactly the host's textfmt.OneLine the answers used.
func oneLine(s string) string { return strings.Join(strings.Fields(s), " ") }

// HeardLines are the live sentences with text said in the HeardSeconds up to
// at: any that overlaps them, so a sentence still being said at the tap (its
// end can fall a little past at once the phone cuts its audio) is kept. Nil
// when none matches, matching the host's append-built result. Ported
// verbatim from heardLines.
func HeardLines(segs []Segment, at float64) []Segment {
	var out []Segment
	for _, sg := range segs {
		if sg.Text != "" && sg.Start <= at && sg.End >= at-HeardSeconds {
			out = append(out, sg)
		}
	}
	return out
}

// MeetingClock is seconds from a recording's start as a clock: m:ss, or
// h:mm:ss from the first hour on. A negative second count clamps to 0.
// Ported verbatim from meetingClock.
func MeetingClock(sec float64) string {
	n := int(max(sec, 0))
	if n >= 3600 {
		return fmt.Sprintf("%d:%02d:%02d", n/3600, n/60%60, n%60)
	}
	return fmt.Sprintf("%d:%02d", n/60, n%60)
}

// PlainAnswer is the model's answer as the phone shows and says it: one
// paragraph without Markdown emphasis or code marks, at most MaxAnswerRunes,
// cut at the end of a sentence when one ends in the latter half. Ported
// verbatim from plainAnswer; the rune cut is the same first-rune prefix
// textfmt.Cut gave for the JSON-decoded (valid UTF-8) answer.
func PlainAnswer(s string) string {
	s = oneLine(strings.NewReplacer("**", "", "__", "", "`", "").Replace(s))
	if utf8.RuneCountInString(s) <= MaxAnswerRunes {
		return s
	}
	head := string([]rune(s)[:MaxAnswerRunes-1])
	if i := strings.LastIndexAny(head, ".!?。！？"); i >= len(head)/2 { // i18n-ignore: sentence ends, not text
		_, size := utf8.DecodeRuneInString(head[i:])
		return head[:i+size]
	}
	return head + "…"
}

// mdLink and mdHeading are the precompiled Markdown-stripping patterns the
// host compiled lazily with internal/lazyre; stdlib MustCompile is equivalent
// for these fixed patterns and keeps the extension free of internal imports.
var (
	mdLink    = regexp.MustCompile(`\[([^\]]*)\]\([^)]*\)`)
	mdHeading = regexp.MustCompile(`(?m)^\s{0,3}(#{1,6}\s+|[-*+]\s+|\d+[.)]\s+|>\s?)`)
)

// StripMarkdown is a reply without Markdown: links as their text, no
// headings, list marks or quotes. Ported verbatim from stripMarkdown.
func StripMarkdown(s string) string {
	s = mdLink.ReplaceAllString(s, "$1")
	s = mdHeading.ReplaceAllString(s, "")
	return s
}

// AnswerSources are the sources the model named that the material holds: its
// earlier meetings (by id, case-insensitive) and their projects (by slug,
// exact), each once, in the model's order. Anything else is dropped. The
// "recordings/"/"projects/" prefix is stripped before matching; a bare JSON
// string or an {"id":...}/{"slug":...} object is accepted. Returns a
// non-nil empty slice when nothing matched. Ported verbatim from
// answerSources.
func AnswerSources(earlier []EarlierMeeting, named []json.RawMessage) []AskSource {
	out := []AskSource{}
	add := func(src AskSource) {
		if !slices.ContainsFunc(out, func(x AskSource) bool { return x.Kind == src.Kind && x.ID == src.ID }) {
			out = append(out, src)
		}
	}
	for _, raw := range named {
		var ref string
		if json.Unmarshal(raw, &ref) != nil {
			var obj struct {
				ID   string `json:"id"`
				Slug string `json:"slug"`
			}
			if json.Unmarshal(raw, &obj) != nil {
				continue
			}
			ref = cmp.Or(obj.ID, obj.Slug)
		}
		ref = strings.TrimSpace(ref)
		ref = strings.TrimPrefix(strings.TrimPrefix(ref, string(AskSourceRecording)+"/"), string(AskSourceProject)+"/")
		if ref == "" {
			continue
		}
		for _, em := range earlier {
			if strings.EqualFold(string(em.ID), ref) {
				add(AskSource{Kind: AskSourceRecording, ID: AskSourceID(em.ID), Name: em.Name, When: em.When, Start: em.Start, End: em.End})
			}
			for _, p := range em.Projects {
				if string(p.Slug) == ref {
					add(AskSource{Kind: AskSourceProject, ID: AskSourceID(p.Slug), Name: p.Name})
				}
			}
		}
	}
	return out
}
