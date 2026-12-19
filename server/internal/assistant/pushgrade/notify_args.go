package pushgrade

import (
	"encoding/json"
	"fmt"
	"strings"

	"github.com/nwverse/persona/server/internal/assistantwire"
)

// Args is what notify_user is called with. It is an alias of the anonymous shape, not a new record: the fields mirror
// the tool's JSON arguments, so nothing here is a concept the domain model should own.
type Args = struct {
	Title      string `json:"title"`
	Body       string `json:"body"`
	PushLevel  string `json:"push_level"`
	RelatedKey string `json:"related_key"`
	OwnerQuote string `json:"owner_quote"`
}

// ParseArgs reads and checks a notify_user call. An empty level is passed through, not normalised to P1: with push
// grading on the hub decides by conversation (the main conversation's ordinary notices still interrupt,
// fleet_link.go pushGradingNotifyLevel); with it off the hub derives P1 for a NotifyPush anyway (hub/push_grading.go
// levelFor), so delivery there is unchanged. The notify judgment evaluation reads the model's calls with it too.
//
// A call a runtime's response parser truncated mid tool-call can arrive with the closing markup inside the body and no
// title at all (the fields after the truncated one were never parsed): that markup is cut from the body and, when no
// title came through, the body's own opening line (a **bold** heading here) becomes the title. The call is refused only
// when nothing readable is left.
func ParseArgs(raw json.RawMessage) (Args, error) {
	var a Args
	if err := json.Unmarshal(raw, &a); err != nil {
		return a, fmt.Errorf("title and body are required")
	}
	a.Title, a.Body = repairTruncatedCall(a.Title, a.Body)
	if strings.TrimSpace(a.Title) == "" || strings.TrimSpace(a.Body) == "" {
		return a, fmt.Errorf("title and body are required")
	}
	switch a.PushLevel {
	case "", assistantwire.LevelP0, assistantwire.LevelP1:
	default:
		return a, fmt.Errorf("push_level must be P0 or P1")
	}
	return a, nil
}

// repairTruncatedCall repairs the one shape a runtime's response parser leaves when it ends a notify_user call inside
// its body: a body with NO title that carries the call's closing markup and the fields after it, e.g.
// "…words</body>\n<parameter name=\"title\">邮件整理". The title is recovered from that fragment (or, failing that, the
// body's short opening line becomes it) and the markup leaves the body. Valid calls are never touched: a title already
// there keeps the body exactly as sent, so prose that mentions markup ("Use `</body>`…", "Use <parameter…") survives.
func repairTruncatedCall(title, body string) (string, string) {
	if strings.TrimSpace(title) != "" {
		return title, body // a real title, whatever it mentions: nothing may rewrite this body
	}
	// Only a call that lost its title is examined further: that is the broken shape being repaired.
	if recovered, words, ok := splitTruncatedCall(body); ok {
		if recovered != "" {
			return recovered, words
		}
		body = words
	} else if words, ok := trimTrailingClosingTag(body); ok {
		body = words // a closing tag with nothing after it ended the call
	}
	if line, remainder, ok := openingLine(body); ok {
		return line, remainder
	}
	return title, body
}

// splitTruncatedCall recognizes the truncated notify_user shape: a tool-call CLOSING tag ("</body>" or "</parameter>")
// in the body's LAST non-blank line that is immediately followed by the call's own `name="title"` fragment, with only
// whitespace or that fragment between them. It returns the title the fragment carries (bounded), the words before the
// tag, and whether the shape matched. A closing tag with prose after it is literal text, and when the fragment follows
// such prose the body keeps it: only the tag whose fragment comes next is the parser's own.
func splitTruncatedCall(body string) (recoveredTitle, words string, found bool) {
	trimmed := strings.TrimRight(body, " \t\r\n")
	for _, tag := range []string{"</body>", "</parameter>"} {
		i := strings.LastIndex(trimmed, tag)
		if i < 0 {
			continue
		}
		rest := strings.TrimLeft(trimmed[i+len(tag):], " \t\r\n")
		j := strings.Index(rest, `name="title"`)
		if j < 0 {
			continue
		}
		// Between the tag and the fragment only whitespace and the fragment's own `<parameter ` may stand.
		if lead := strings.TrimSpace(rest[:j]); lead != "" && lead != "<parameter" {
			continue
		}
		rest = rest[j+len(`name="title"`):]
		// The fragment's own opening: spaces, the tag's closing >, and a line break. Never the value's first
		// character (a title may legitimately start with ">").
		rest = strings.TrimLeft(rest, " \t\r\n")
		rest = strings.TrimPrefix(rest, ">")
		rest = strings.TrimLeft(rest, " \t")
		rest = strings.TrimPrefix(rest, `"`)
		// The value ends at a line break or at the next field's markup — a `<` that starts `<parameter` or a closing
		// tag — not at every `<`: a title may read "Latency < 1s".
		if k := strings.IndexAny(rest, "\r\n"); k >= 0 {
			rest = rest[:k]
		}
		for _, next := range []string{"<parameter", "</parameter>", "</body>"} {
			if k := strings.Index(rest, next); k >= 0 {
				rest = rest[:k]
			}
		}
		rest = strings.TrimSuffix(strings.TrimSpace(rest), `"`)
		return rest, strings.TrimRight(body[:i], " \t\r\n"), true
	}
	return "", body, false
}

// trimTrailingClosingTag cuts a closing tag that ends the body: the parser ended the call there, and nothing but
// whitespace follows. A tag with words after it is prose and stays.
func trimTrailingClosingTag(body string) (string, bool) {
	trimmed := strings.TrimRight(body, " \t\r\n")
	for _, tag := range []string{"</body>", "</parameter>"} {
		if strings.HasSuffix(trimmed, tag) {
			return strings.TrimRight(strings.TrimSuffix(trimmed, tag), " \t\r\n"), true
		}
	}
	return body, false
}

// cutToolCallMarkup is text without a leaked tool-call closing sequence ("</body>" or "</parameter>"): the response
// parser ended the call there, and what follows is the call's own markup, not words for the owner.
func cutToolCallMarkup(text string) string {
	for _, tag := range []string{"</body>", "</parameter>"} {
		if i := strings.Index(text, tag); i >= 0 {
			text = text[:i]
		}
	}
	return text
}

// openingLine is body's first non-blank line as a title and the body without it, when that line is short enough to be
// one (a heading, not a paragraph). The line loses a heading's MATCHED Markdown delimiters (a pair of ** around it, a
// run of # before it) and nothing else, so "**C#**" keeps its C#, and one that is only or partly a leaked closing tag is
// no title: the markup is cut first and an empty remainder refuses.
func openingLine(body string) (string, string, bool) {
	rest := strings.TrimSpace(body)
	if rest == "" {
		return "", body, false
	}
	first, remainder, _ := strings.Cut(rest, "\n")
	line := strings.TrimSpace(cutToolCallMarkup(first))
	line = trimHeadingMarkers(line)
	if line == "" || len([]rune(line)) > 80 {
		return "", body, false
	}
	return line, remainder, true
}

// trimHeadingMarkers removes a heading's own markup from line and leaves its text: a **…** pair around the whole line,
// then an ATX heading's opening run of # — which Markdown only counts when a space (or the line's end) follows it, so
// "#123 needs review" keeps its issue reference while "# Release" loses its heading mark.
func trimHeadingMarkers(line string) string {
	if len(line) > 4 && strings.HasPrefix(line, "**") && strings.HasSuffix(line, "**") {
		line = strings.TrimSpace(line[2 : len(line)-2])
	}
	if i := strings.IndexFunc(line, func(r rune) bool { return r != '#' }); i > 0 && i < len(line) &&
		(line[i] == ' ' || line[i] == '\t') {
		line = strings.TrimSpace(line[i:])
	}
	return line
}
