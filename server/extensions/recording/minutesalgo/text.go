package minutesalgo

import (
	"regexp"
	"strings"
	"unicode"
	"unicode/utf8"

	sdktextfmt "github.com/nwverse/persona/sdk/go/textfmt"
)

// speakerMarkerRe matches transcript speaker markers (〔S2〕, 〔S1?〕) so any
// marker a model accidentally echoes into a text field is stripped before
// storage. The hub used the lazy compiled wrapper; the pattern is unchanged and
// stdlib regexp compiles it once here.
var speakerMarkerRe = regexp.MustCompile(`〔\s*[Ss][0-9]+\s*\??\s*〕`)

// StripSpeakerMarkers removes leaked transcript speaker markers (〔S…〕) from s.
func StripSpeakerMarkers(s string) string {
	if !strings.ContainsRune(s, '〔') {
		return s
	}
	return speakerMarkerRe.ReplaceAllString(s, "")
}

// StripMarks is s without the model's ** marks and any leaked transcript speaker
// markers (〔S…〕).
func StripMarks(s string) string {
	return strings.ReplaceAll(StripSpeakerMarkers(s), "**", "")
}

// oneLine joins whitespace runs and clips to n runes (the "…" of a cut counted),
// as the hub's clip + strings.Fields did.
func oneLine(s string, n int) string {
	return sdktextfmt.Clip(strings.Join(strings.Fields(s), " "), n)
}

// PlainLine is a short field the model writes (the minutes' title, the place, a
// name, a deadline as said) on one line and without marks.
func PlainLine(s string) string { return oneLine(StripMarks(s), PlainLineRunes) }

// CardLine is s without marks on one line, at most n runes ("…" marking a cut
// and counted): a headline, a title, an action item or an open question.
func CardLine(s string, n int) string {
	return ClipAtMost(strings.Join(strings.Fields(StripMarks(s)), " "), n)
}

// ClipAtMost is s cut to at most n runes, the last of them "…" when it was cut.
func ClipAtMost(s string, n int) string {
	if utf8.RuneCountInString(s) <= n {
		return s
	}
	return sdktextfmt.Clip(s, n-1)
}

// TopicIcon is icon when it is one of TopicIcons (any case), else General.
func TopicIcon(icon string) string {
	icon = strings.ToLower(strings.TrimSpace(icon))
	for _, known := range TopicIcons {
		if known == icon {
			return icon
		}
	}
	return "general"
}

// StrongText is the model's text s without its **…** marks, on one line and at
// most n runes (n at least 1; "…" marking a cut and counted, as CardLine), and
// the places they marked that every client finds where the model put them
// (StrongSpans): at most StrongMax, each 1 to StrongRunes runes and never the
// whole text, the spaces and punctuation at its ends moved outside it
// (StrongEdge). A mark the cut reaches, or one the rule would find elsewhere (an
// earlier copy of the same figure), is left out; its words stay. An unclosed **
// is dropped.
func StrongText(s string, n int) (string, []string) {
	s = StripSpeakerMarkers(s)
	parts := strings.Split(s, "**")
	var runes []rune
	var mark []int // the mark each rune is in, from 1; 0 outside any
	for i, p := range parts {
		in := 0
		if i%2 == 1 && i < len(parts)-1 { // the last part after an odd mark is an unclosed one's
			in = (i + 1) / 2
		}
		for _, r := range p {
			runes, mark = append(runes, r), append(mark, in)
		}
	}
	// One line, as clipRunes: runs of spaces become one, none at the ends. A space is in a mark when both sides are.
	text, in := make([]rune, 0, len(runes)), make([]int, 0, len(runes))
	space := false
	for i, r := range runes {
		if unicode.IsSpace(r) {
			space = len(text) > 0
			continue
		}
		if space {
			m := 0
			if mark[i] != 0 && in[len(in)-1] == mark[i] {
				m = mark[i]
			}
			text, in = append(text, ' '), append(in, m)
			space = false
		}
		text, in = append(text, r), append(in, mark[i])
	}
	if len(text) > n { // cut to n-1 runes and "…"
		cut := map[int]bool{} // marks the cut reaches: not what the model marked any more
		for _, k := range in[n-1:] {
			cut[k] = k != 0
		}
		text, in = append(text[:n-1:n-1], '…'), append(in[:n-1:n-1], 0)
		for i, k := range in {
			if cut[k] {
				in[i] = 0
			}
		}
	}
	plain := string(text)
	whole := strings.TrimFunc(plain, StrongEdge)
	at := make([]int, len(text)+1) // the byte each rune starts at in plain, as StrongSpans counts
	for i, r := range text {
		at[i+1] = at[i] + utf8.RuneLen(r)
	}
	var strong []string
	cursor := 0
	for from := 0; from < len(in) && len(strong) < StrongMax; {
		if in[from] == 0 {
			from++
			continue
		}
		to := from + 1 // a mark's runes are next to each other
		for to < len(in) && in[to] == in[from] {
			to++
		}
		next := to
		for from < to && StrongEdge(text[from]) {
			from++
		}
		for to > from && StrongEdge(text[to-1]) {
			to--
		}
		if n := to - from; n >= 1 && n <= StrongRunes {
			entry, pos := plain[at[from]:at[to]], at[from]
			if i := strings.Index(plain[cursor:], entry); entry != whole && i >= 0 && cursor+i == pos {
				strong = append(strong, entry)
				cursor = pos + len(entry)
			}
		}
		from = next
	}
	return plain, strong
}

// StrongEdge reports whether r is moved out of the ends of a bold place: a
// space, or punctuation other than what a figure or a name holds (40%, #3,
// @Ada, -5).
func StrongEdge(r rune) bool {
	if unicode.IsSpace(r) {
		return true
	}
	return unicode.IsPunct(r) && !strings.ContainsRune("%‰‱#@&-", r)
}

// StrongSpans are the byte ranges of text that strong sets in bold, as every
// client finds them: from the start, each entry's first exact occurrence at or
// after the end of the one before (no case folding or normalization); an entry
// not found (or empty) is skipped and bolds nothing.
func StrongSpans(text string, strong []string) [][2]int {
	var out [][2]int
	at := 0
	for _, s := range strong {
		if s == "" {
			continue
		}
		i := strings.Index(text[at:], s)
		if i < 0 {
			continue
		}
		out = append(out, [2]int{at + i, at + i + len(s)})
		at += i + len(s)
	}
	return out
}

// CardMarkdown is text for the summary card's Markdown: a literal * escaped, the
// places strong bolds in **.
func CardMarkdown(text string, strong []string) string {
	var b strings.Builder
	at := 0
	for _, sp := range StrongSpans(text, strong) {
		b.WriteString(EscapeStars(text[at:sp[0]]) + "**" + EscapeStars(text[sp[0]:sp[1]]) + "**")
		at = sp[1]
	}
	b.WriteString(EscapeStars(text[at:]))
	return b.String()
}

// EscapeStars escapes literal asterisks for Markdown.
func EscapeStars(s string) string { return strings.ReplaceAll(s, "*", `\*`) }

// SameText is how alike a and b are in wording, from 0 to 1: the share of their
// pairs of adjacent letters they have in common (Dice), marks, spaces and
// punctuation left out, any case; 0 when they don't give the same figures (a
// deadline moved, another target), which never make the same item.
func SameText(a, b string) float64 {
	if !equalStrings(FiguresOf(a), FiguresOf(b)) {
		return 0
	}
	pairs := func(s string) map[[2]rune]int {
		var rs []rune
		for _, r := range strings.ToLower(StripMarks(s)) {
			if unicode.IsLetter(r) || unicode.IsDigit(r) {
				rs = append(rs, r)
			}
		}
		m := map[[2]rune]int{}
		for i := 0; i+1 < len(rs); i++ {
			m[[2]rune{rs[i], rs[i+1]}]++
		}
		return m
	}
	pa, pb := pairs(a), pairs(b)
	na, nb, both := 0, 0, 0
	for k, n := range pa {
		na += n
		both += min(n, pb[k])
	}
	for _, n := range pb {
		nb += n
	}
	if na+nb == 0 {
		return 0
	}
	return 2 * float64(both) / float64(na+nb)
}

// FiguresOf is the runs of digits in s, in order.
func FiguresOf(s string) []string {
	return strings.FieldsFunc(s, func(r rune) bool { return !unicode.IsDigit(r) })
}

// SpreadN is n of s spread evenly over it, the first and the last included, in
// s's order; all of s when it has at most n. A cap that keeps only the first n
// leaves a meeting's latest items out first.
func SpreadN[T any](s []T, n int) []T {
	if len(s) <= n {
		return s
	}
	if n <= 0 {
		return nil
	}
	if n == 1 {
		return s[:1]
	}
	out := make([]T, 0, n)
	for i := range n {
		out = append(out, s[i*(len(s)-1)/(n-1)])
	}
	return out
}

func equalStrings(a, b []string) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

// SpeakerTag renders a merged speaker id ("s2") as the uppercase label shown to
// the minutes model ("S2" or "S2?"), or "" when absent. It is the same rule as
// FormatPromptSpeaker; the older name stays for the chunk weight call site.
func SpeakerTag(id string, unsure bool) string {
	return FormatPromptSpeaker(id, unsure)
}

// LineWeight is the rune budget of l for chunking, including the optional
// 〔S…〕 speaker marker. It mirrors writers.minutesLineWeight.
func LineWeight(l Line) int {
	w := utf8.RuneCountInString(l.Text) + 16
	if l.Persona {
		w += len("Persona") + 3
	} else if tag := SpeakerTag(l.Speaker, l.Unsure); tag != "" {
		w += len(tag) + 3 // "〔" + tag + "〕 "
	}
	return w
}
