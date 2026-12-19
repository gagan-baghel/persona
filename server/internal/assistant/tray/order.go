package tray

import (
	"strings"
	"time"
)

// ms is t in Unix milliseconds, 0 for none: the web's timeMs, which reads a time to the millisecond and an absent one
// as 0.
func ms(t time.Time) int64 {
	if t.IsZero() {
		return 0
	}
	return t.UnixMilli()
}

// byTime compares two times for a sort, the earlier first; none is the earliest (the web's byTime).
func byTime(a, b time.Time) int64 { return ms(a) - ms(b) }

// asciiPunctuation is the order the Unicode root collation gives the ASCII punctuation and symbols, before the digits
// and the letters.
const asciiPunctuation = "\t\n\v\f\r _-,;:!?.'\"()[]{}@*/\\&#%`^+<=>|~$"

// primary is c's place in the root collation's first level: whitespace and punctuation, then digits, then letters
// with case ignored; bytes outside ASCII after all of them, in byte order.
func primary(c byte) int {
	if i := strings.IndexByte(asciiPunctuation, c); i >= 0 {
		return i
	}
	switch {
	case c >= '0' && c <= '9':
		return 100 + int(c-'0')
	case c >= 'a' && c <= 'z':
		return 200 + int(c-'a')
	case c >= 'A' && c <= 'Z':
		return 200 + int(c-'A')
	}
	return 300 + int(c)
}

// localeCompare orders two ids as the web's String.prototype.localeCompare does for the ASCII ids the tray compares:
// the root collation's first level (punctuation, digits, letters, case ignored), then lowercase before uppercase,
// then bytes. The web breaks ties between rows of the same moment this way.
func localeCompare(a, b string) int {
	for i := 0; i < len(a) && i < len(b); i++ {
		if pa, pb := primary(a[i]), primary(b[i]); pa != pb {
			return pa - pb
		}
	}
	if len(a) != len(b) {
		return len(a) - len(b)
	}
	for i := range len(a) {
		la, lb := a[i] >= 'a' && a[i] <= 'z', b[i] >= 'a' && b[i] <= 'z'
		if la != lb {
			if la {
				return -1
			}
			return 1
		}
	}
	return strings.Compare(a, b)
}

// sign is d as -1, 0 or 1.
func sign(d int64) int {
	switch {
	case d < 0:
		return -1
	case d > 0:
		return 1
	}
	return 0
}
