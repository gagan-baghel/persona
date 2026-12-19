package mail

import (
	"strings"
	"unicode"

	gomail "github.com/emersion/go-message/mail"

	"github.com/nwverse/persona/sdk/go/mailwire"
)

// ThreadKey returns the historical Inbox grouping key for this message.
func ThreadKey(subject, from string) string {
	return mailwire.ThreadKey(subject, from)
}

// StripSubjectPrefix removes the same prefixes that Inbox ignores for grouping.
func StripSubjectPrefix(subject string) string {
	return mailwire.StripSubjectPrefix(subject)
}

// MsgIDs reads a Message-ID, In-Reply-To or References field as message ids without the angle brackets, in order.
// go-message's parser gives up on the whole field for one comma between ids, an obsolete phrase (RFC 5322 4.5.4,
// which a receiver must still accept) or an id it does not like, such as one without '@'; then every <...> group of
// the value counts on its own, so the rest of the chain survives.
func MsgIDs(h gomail.Header, key string) []string {
	if ids, err := h.MsgIDList(key); err == nil {
		return ids
	}
	var ids []string
	v := h.Get(key)
	for i := 0; i < len(v); {
		rel := strings.IndexByte(v[i:], '<')
		if rel < 0 {
			return ids
		}
		id, ok, next := scanAngleMsgID(v, i+rel)
		if ok {
			ids = append(ids, id)
		}
		i = next
	}
	return ids
}

// scanAngleMsgID parses one <...> group starting at s[pos] == '<', respecting quoted strings.
// On an unclosed '<' followed by another '<', it returns next at the inner '<' so scanning can resume there.
func scanAngleMsgID(s string, pos int) (id string, ok bool, next int) {
	inQuotes := false
	escaped := false
	for j := pos + 1; j < len(s); j++ {
		b := s[j]
		if inQuotes {
			if escaped {
				escaped = false
			} else if b == '\\' {
				escaped = true
			} else if b == '"' {
				inQuotes = false
			}
			continue
		}
		switch b {
		case '"':
			inQuotes = true
		case '<':
			// An unclosed '<': the next id starts here.
			return "", false, j
		case '>':
			cand := strings.Trim(s[pos+1:j], " \t")
			return cand, validMsgID(cand), j + 1
		}
	}
	return "", false, len(s)
}

// ParseMsgIDTokens extracts valid Message-IDs (without outer angle brackets) from a string
// containing angle-bracketed groups and/or bare IDs separated by spaces, tabs, commas, or
// folded line breaks. Quoted local parts (such as "p 1"@example.com) are preserved; empty
// tokens and control-character inputs are dropped.
func ParseMsgIDTokens(s string) []string {
	var out []string
	for i := 0; i < len(s); {
		if s[i] == ' ' || s[i] == '\t' || s[i] == ',' {
			i++
			continue
		}
		if step := foldedWSLen(s, i); step > 0 {
			i += step
			continue
		}
		if s[i] == '\r' || s[i] == '\n' {
			i = skipUnfoldedLine(s, i)
			continue
		}
		if s[i] == '<' {
			id, ok, next := scanAngleMsgID(s, i)
			if ok {
				out = append(out, id)
			}
			i = next
			continue
		}

		start := i
		inQuotes := false
		escaped := false
		tainted := false
		for i < len(s) {
			b := s[i]
			if inQuotes {
				if escaped {
					escaped = false
				} else if b == '\\' {
					escaped = true
				} else if b == '"' {
					inQuotes = false
				}
				i++
				continue
			}
			if b == '"' {
				inQuotes = true
				i++
				continue
			}
			if b == ' ' || b == '\t' || b == ',' || b == '<' {
				break
			}
			if foldedWSLen(s, i) > 0 {
				break
			}
			if b == '\r' || b == '\n' {
				tainted = true
				break
			}
			i++
		}
		if tainted {
			i = skipUnfoldedLine(s, i)
			continue
		}
		if tok := strings.Trim(s[start:i], " \t"); validMsgID(tok) {
			out = append(out, tok)
		}
	}
	return out
}

// foldedWSLen returns the length of an RFC 5322 folded line break (\r\n or \n followed by space or tab) at s[i:].
func foldedWSLen(s string, i int) int {
	if s[i] == '\r' && i+2 < len(s) && s[i+1] == '\n' && (s[i+2] == ' ' || s[i+2] == '\t') {
		return 3
	}
	if s[i] == '\n' && i+1 < len(s) && (s[i+1] == ' ' || s[i+1] == '\t') {
		return 2
	}
	return 0
}

// skipUnfoldedLine consumes an unfolded CR/LF and the rest of the injected line after it.
func skipUnfoldedLine(s string, i int) int {
	if s[i] == '\r' && i+1 < len(s) && s[i+1] == '\n' {
		i += 2
	} else {
		i++
	}
	for i < len(s) && s[i] != '\r' && s[i] != '\n' {
		i++
	}
	return i
}

// validMsgID reports whether id (without outer angle brackets) is safe to emit inside <...>.
// ASCII spaces inside balanced double-quoted strings are allowed; control characters, unquoted
// whitespace, unquoted angle brackets, and unclosed quotes or escapes are rejected.
func validMsgID(id string) bool {
	if id == "" {
		return false
	}
	inQuotes := false
	escaped := false
	for _, r := range id {
		if unicode.IsControl(r) {
			return false
		}
		if inQuotes {
			if escaped {
				if unicode.IsSpace(r) && r != ' ' {
					return false
				}
				escaped = false
				continue
			}
			switch r {
			case '\\':
				escaped = true
			case '"':
				inQuotes = false
			default:
				if unicode.IsSpace(r) && r != ' ' {
					return false
				}
			}
			continue
		}
		if r == '"' {
			inQuotes = true
			continue
		}
		if unicode.IsSpace(r) || r == '<' || r == '>' {
			return false
		}
	}
	return !inQuotes && !escaped
}
