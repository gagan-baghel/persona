package hometerm

import (
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/nwverse/persona/server/internal/lazyre"
)

// The text's way out, in this order: the node's read, readAbove lines more than the call keeps; plain (escape
// sequences, controls and invisible characters gone); headlessKey and transcript.MaskSecrets on the whole read;
// newest (the lines the call asked for); tail (the newest whole lines of those that fit); the quoted wrapper
// (prompts.RenderHomeTerminalRead). Masking comes before both cuts, so neither leaves a secret's end without the part
// that shows it is one (a private key's BEGIN line, a variable's name). Only the node's own cut comes first: a key
// whose BEGIN line is above even the lines read is masked from the read's start through its END line (headlessKey).

// keyBegin and keyEnd are a private key's first and last lines, as transcript.MaskSecrets finds them.
var (
	keyBegin = lazyre.New(`(?i)-----BEGIN [A-Z0-9 ]*PRIVATE KEY(?: BLOCK)?-----`)
	keyEnd   = lazyre.New(`(?i)-----END [A-Z0-9 ]*PRIVATE KEY(?: BLOCK)?-----`)
)

// headlessKey is s with the private key it starts inside masked: when an END line comes before any BEGIN line, all
// from the start through that END line. transcript.MaskSecrets masks a key from its BEGIN line, which a read that
// starts inside the key has not got.
func headlessKey(s string) string {
	end := keyEnd.FindStringIndex(s)
	if end == nil {
		return s
	}
	if begin := keyBegin.FindStringIndex(s); begin != nil && begin[0] < end[0] {
		return s
	}
	return "[REDACTED PRIVATE KEY]" + s[end[1]:]
}

// newest is the newest n lines of s, without blank lines at its start.
func newest(s string, n int) string {
	lines := strings.Split(s, "\n")
	return strings.TrimLeft(strings.Join(lines[max(0, len(lines)-n):], "\n"), "\n")
}

// plain is a terminal's text with what a reader is not shown taken out: escape sequences (CSI, OSC, DCS and the other
// strings, the two-byte escapes, their 8-bit forms), every other control character but tab and newline, Unicode
// format characters (Cf: zero-width ones, direction marks, the tag characters) and variation selectors, which can
// carry words the owner never sees on the screen to the model. A node's plain read holds no escapes; this keeps a host
// that lets one through from passing it on. Each line loses its trailing blanks, and blank lines at either end go.
func plain(s string) string {
	rs := []rune(strings.ToValidUTF8(s, "�"))
	var b strings.Builder
	for i := 0; i < len(rs); {
		r := rs[i]
		i++
		switch {
		case r == 0x1b: // ESC
			i = skipEscape(rs, i)
		case r == 0x9b: // CSI
			i = skipCSI(rs, i)
		case r == 0x90 || r == 0x98 || r == 0x9d || r == 0x9e || r == 0x9f: // DCS, SOS, OSC, PM, APC
			i = skipString(rs, i)
		case r == '\t' || r == '\n':
			b.WriteRune(r)
		case r < 0x20 || r >= 0x7f && r < 0xa0: // the other C0 and C1 controls, DEL, a carriage return
		case invisible(r):
		default:
			b.WriteRune(r)
		}
	}
	lines := strings.Split(b.String(), "\n")
	for i, l := range lines {
		lines[i] = strings.TrimRight(l, " \t")
	}
	return strings.Trim(strings.Join(lines, "\n"), "\n")
}

// invisible: a format character (Cf, the tag characters among them) or a variation selector, shown as nothing.
func invisible(r rune) bool {
	return unicode.Is(unicode.Cf, r) || r >= 0xe0000 && r <= 0xe007f || r >= 0xfe00 && r <= 0xfe0f ||
		r >= 0xe0100 && r <= 0xe01ef
}

// skipEscape is where an escape sequence whose ESC came before rs[i] ends.
func skipEscape(rs []rune, i int) int {
	if i >= len(rs) {
		return i
	}
	switch c := rs[i]; {
	case c == '[':
		return skipCSI(rs, i+1)
	case c == ']' || c == 'P' || c == 'X' || c == '^' || c == '_': // OSC, DCS, SOS, PM, APC
		return skipString(rs, i+1)
	case c >= 0x20 && c <= 0x2f: // intermediates, then the final character
		for i < len(rs) && rs[i] >= 0x20 && rs[i] <= 0x2f {
			i++
		}
		if i < len(rs) && rs[i] >= 0x30 && rs[i] <= 0x7e {
			i++
		}
		return i
	case c >= 0x30 && c <= 0x7e: // a two-character escape
		return i + 1
	default: // a lone ESC
		return i
	}
}

// skipCSI is where a control sequence whose introducer came before rs[i] ends: parameters and intermediates, then the
// final character. One broken off by anything else ends before it.
func skipCSI(rs []rune, i int) int {
	for ; i < len(rs); i++ {
		switch c := rs[i]; {
		case c >= 0x40 && c <= 0x7e:
			return i + 1
		case c >= 0x20 && c <= 0x3f:
		default:
			return i
		}
	}
	return i
}

// skipString is where a control string (OSC, DCS…) whose introducer came before rs[i] ends: after its terminator (ST
// as ESC \ or 0x9c, or BEL) or the CAN or SUB that cancels it; one never ended runs to the end, as a terminal shows
// none of it either.
func skipString(rs []rune, i int) int {
	for ; i < len(rs); i++ {
		switch rs[i] {
		case 0x07, 0x9c, 0x18, 0x1a:
			return i + 1
		case 0x1b:
			if i+1 < len(rs) && rs[i+1] == '\\' {
				return i + 2
			}
		}
	}
	return i
}

// tail is the newest whole lines of s that fit in most bytes, with how many lines it holds and whether older ones
// went. A newest line longer than most on its own keeps its end, cut at a character.
func tail(s string, most int) (string, int, bool) {
	if s == "" {
		return "", 0, false
	}
	lines := strings.Split(s, "\n")
	if len(s) <= most {
		return s, len(lines), false
	}
	size, from := 0, len(lines)
	for from > 0 {
		next := size + len(lines[from-1])
		if from < len(lines) {
			next++ // the newline before the lines kept so far
		}
		if next > most {
			break
		}
		size, from = next, from-1
	}
	if from == len(lines) { // the newest line alone is too long
		last := lines[len(lines)-1]
		cut := len(last) - most
		for cut < len(last) && !utf8.RuneStart(last[cut]) {
			cut++
		}
		return last[cut:], 1, true
	}
	return strings.Join(lines[from:], "\n"), len(lines) - from, true
}
