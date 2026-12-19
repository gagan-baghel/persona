package transcript

import (
	"strings"
	"unicode"
	"unicode/utf8"
)

// AnswerPart is one block of an agent's words in a turn, and whether a tool call came after it before its next words.
type AnswerPart struct {
	Text       string
	BeforeTool bool
}

const (
	narrationMost          = 120
	narrationWithFinalMost = 240
	closingLineMost        = 48
	narrationSentences     = 2
)

// AnswerParts returns the indices of a turn's answer for both channel replies and completion pushes.
// Keep the last nonempty block and earlier blocks except for passing lines before tool calls.
func AnswerParts(parts []AnswerPart) []int {
	last := len(parts) - 1
	for last >= 0 && strings.TrimSpace(parts[last].Text) == "" {
		last--
	}
	if last < 0 {
		return nil
	}
	// A short, plain closing line may confirm a report written before a tool call. Keep the original limit
	// for that case and while a tool call still follows the latest text. A substantive final block permits
	// more room for inline identifiers and paths in passing lines. The cap protects long single-paragraph reports.
	limit := narrationMost
	final := parts[last]
	if !final.BeforeTool && !passingLine(strings.TrimSpace(final.Text), closingLineMost) {
		limit = narrationWithFinalMost
	}

	var keep []int
	for i, p := range parts[:last] {
		text := strings.TrimSpace(p.Text)
		if text != "" && (!p.BeforeTool || !passingLine(text, limit)) {
			keep = append(keep, i)
		}
	}
	return append(keep, last)
}

// Narration reports whether text fits the standard limit for a passing line before a tool call.
func Narration(text string) bool {
	return passingLine(strings.TrimSpace(text), narrationMost)
}

// passingLine checks trimmed text for one paragraph of at most two sentences and limit runes.
// Markdown block structure protects a report. Inline code can appear in an ordinary progress line.
func passingLine(text string, limit int) bool {
	if text == "" || utf8.RuneCountInString(text) > limit {
		return false
	}
	for line := range strings.SplitSeq(text, "\n") {
		line = strings.TrimSpace(line)
		if line == "" || structured(line) {
			return false
		}
	}
	return sentences(text) <= narrationSentences
}

// structured: a Markdown line that is more than a sentence (heading, list item, table row, quote, code fence, a bold
// lead-in, a "(1)" item).
func structured(line string) bool {
	for _, p := range []string{"#", "- ", "* ", "+ ", "> ", "|", "```", "~~~", "**", "__", "（", "("} {
		if strings.HasPrefix(line, p) {
			return true
		}
	}
	digits := strings.TrimLeftFunc(line, unicode.IsDigit)
	return len(digits) < len(line) && (strings.HasPrefix(digits, ". ") || strings.HasPrefix(digits, ") "))
}

// sentences counts the sentences in t: runs of sentence-ending marks (a "." only before a space or the end, so
// "v1.2" and "example.com" are one word), plus the words after the last one.
func sentences(t string) int {
	n, open := 0, false
	rs := []rune(t)
	for i, r := range rs {
		end := strings.ContainsRune("。！？!?；;…", r) || r == '.' && (i == len(rs)-1 || unicode.IsSpace(rs[i+1]))
		switch {
		case end && open:
			n++
			open = false
		case !end && !unicode.IsSpace(r):
			open = true
		}
	}
	if open {
		n++
	}
	return n
}

// turnPartMost bounds a part kept for TurnAnswer: the push body it feeds shows a couple of hundred runes.
const turnPartMost = 4 << 10

// turnSaid notes a block of the agent's words in the latest turn.
func (m *Meta) turnSaid(t string) {
	if strings.TrimSpace(t) == "" {
		return
	}
	if len(t) > turnPartMost {
		t = clipTo(t, turnPartMost)
	}
	m.turnParts = append(m.turnParts, AnswerPart{Text: t})
}

// turnTool notes a tool call in the latest turn: the words before it may be narration.
func (m *Meta) turnTool() {
	if n := len(m.turnParts); n > 0 {
		m.turnParts[n-1].BeforeTool = true
	}
}

// TurnAnswer is the latest turn's answer as read (AnswerParts), its parts joined by a blank line. LastText when the
// lines read held none of its words, or when the two disagree (a turn gone back over, Tail.Settle): it is what stands.
func (m *Meta) TurnAnswer() string {
	n := len(m.turnParts)
	if n == 0 || m.turnParts[n-1].Text != clipTo(m.LastText, turnPartMost) {
		return m.LastText
	}
	keep := AnswerParts(m.turnParts)
	out := make([]string, 0, len(keep))
	for _, i := range keep {
		out = append(out, strings.TrimSpace(m.turnParts[i].Text))
	}
	return strings.Join(out, "\n\n")
}
