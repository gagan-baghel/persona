package relayfold

import (
	"fmt"
	"strings"
	"time"
)

// QuoteExcerpt matches words in whitespace-folded text and returns the corresponding original
// bytes, including any spaces, tabs and line breaks between the first and last words. The
// selector has already been folded to one line (textfmt.OneLine). It returns "" when the
// folded selector does not occur.
func QuoteExcerpt(text, words string) string {
	fields := strings.Fields(text)
	start := strings.Index(strings.Join(fields, " "), words)
	if start < 0 {
		return ""
	}
	end := start + len(words)
	var raw, folded, from int
	for _, field := range fields {
		raw += strings.Index(text[raw:], field)
		next := folded + len(field)
		if folded <= start && start < next {
			from = raw + start - folded
		}
		if end <= next {
			return text[from : raw+end-folded]
		}
		raw += len(field)
		folded = next + 1
	}
	return ""
}

// QuoteNote is what a send's result says about the quote it carried: the owner's message id
// went with the relay verbatim, with the part wording when only an excerpt was selected.
func QuoteNote(messageID string, part bool) string {
	if part {
		return fmt.Sprintf(" Part of the user's message %s went with it verbatim. Work handed out on it records those words.", messageID)
	}
	return fmt.Sprintf(" The user's message %s went with it verbatim. Work handed out on it records their words.", messageID)
}

// QuotePlaceName decides where the owner wrote a quote for the plain-language where line. The
// main conversation is named by each language itself, so it returns main=true with an empty
// name; an empty id names no place; any other conversation uses its stored title, which may be
// empty when Persona has no name for it (the place is then left out rather than printing an id).
func QuotePlaceName(id, mainID, title string) (name string, main bool) {
	switch {
	case id == "":
		return "", false
	case id == mainID:
		return "", true
	default:
		return title, false
	}
}

// QuoteTime renders the moment the owner wrote the quote on their own clock. A nil zone reads
// UTC, matching the zero value of the where/when projection.
func QuoteTime(at time.Time, zone *time.Location) time.Time {
	if zone == nil {
		return at.UTC()
	}
	return at.In(zone)
}
