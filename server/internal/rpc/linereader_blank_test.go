package rpc

import (
	"bytes"
	"encoding/json"
	"testing"
)

// A whole line read ahead whose envelope does not tell it gets the full decode's verdict, as it did before #23315: a
// line that does not decode is activity, blank ones included, and a reply is activity unless it is a deadline. A blank
// line gets that verdict without the decode (#23343), so a run of empty lines costs no failed decode each.
func TestDecodedActivityBlankAndMalformedLines(t *testing.T) {
	decoded := func(b []byte) bool {
		var m message
		return json.Unmarshal(b, &m) != nil || replyActivity(m)
	}
	for _, c := range []struct {
		line string
		want bool
	}{
		// Blank: JSON's own whitespace, or nothing.
		{"", true}, {" ", true}, {"\t", true}, {"\r", true}, {"\r\n", true}, {"  \t \r ", true},
		// Not JSON, or not all of it: Unicode's no-break space is not JSON whitespace, so it is decoded too.
		{"short line", true}, {"{", true}, {`{"id":"1","result":`, true}, {"null x", true}, {" ", true},
		// JSON: a reply unless a deadline; a request, an event or no message at all is not activity.
		{`{"id":"1","result":{}}`, true},
		{`{"id":"1","error":{"message":"boom"}}`, true},
		{`{"id":"1","error":{"message":"context deadline exceeded"}}`, false},
		{`{"id":"1","method":"session.list","params":{}}`, false},
		{`{"event":"session.update","params":{}}`, false},
		{"null", false}, {" {} ", false},
	} {
		if got, full := decodedActivity([]byte(c.line)), decoded([]byte(c.line)); got != c.want || full != c.want {
			t.Errorf("%q: decodedActivity %v, the full decode %v, want %v", c.line, got, full, c.want)
		}
	}
	blank := bytes.Repeat([]byte(" \t\r"), 1000)
	if n := testing.AllocsPerRun(100, func() { decodedActivity(blank) }); n != 0 {
		t.Errorf("a blank line: %v allocations for its verdict, want none (no decode)", n)
	}
}
