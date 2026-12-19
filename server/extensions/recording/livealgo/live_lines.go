package livealgo

import (
	"bytes"
	"encoding/json"
	"math"
	"strconv"
	"strings"

	livewire "github.com/nwverse/persona/server/extensions/recording/livealgo/wire"
)

// Live-log JSON integer validation and GET .../live pagination rules, ported
// verbatim from the recording module's meeting_live.go for Wave B2-5f
// (Tracking #34719).
const (
	// MaxLiveLines is how many live lines one GET .../live?from= gives at
	// most (more says there are more).
	MaxLiveLines = 500
)

// Strong contract alias so callers name it livealgo.LiveLine.
type LiveLine = livewire.LiveLine

// WholeNumber is raw as a whole JSON number (12 or 12.0); false for anything
// else, null and absent included. Ported verbatim from wholeNumber.
func WholeNumber(raw json.RawMessage) (int64, bool) {
	raw = bytes.TrimSpace(raw)
	if len(raw) == 0 || raw[0] == '"' {
		return 0, false
	}
	var n json.Number
	if json.Unmarshal(raw, &n) != nil || n == "" {
		return 0, false
	}
	if v, err := strconv.ParseInt(string(n), 10, 64); err == nil {
		return v, true
	}
	f, err := n.Float64()
	if err != nil || f != math.Trunc(f) || math.Abs(f) > 1<<53 {
		return 0, false
	}
	return int64(f), true
}

// ParseLiveFrom parses GET .../live's from query value: has says the parameter
// was given, given is the same, and ok says it is a whole number of 0 or more
// (the route answers 400 otherwise). The host passes
// r.URL.Query()["from"] and whether the key was present. Ported verbatim from
// liveFrom's parsing body.
func ParseLiveFrom(vals []string, has bool) (from int, given, ok bool) {
	if !has {
		return 0, false, true
	}
	v := vals[0]
	if v == "" || strings.Trim(v, "0123456789") != "" {
		return 0, true, false
	}
	n, err := strconv.Atoi(v)
	return n, true, err == nil
}

// LiveLines are segs' positions from from, at most MaxLiveLines, and whether
// more follow them. Text "" positions are included (a placeholder). Returns a
// non-nil empty slice when from is at or past the end, matching the host's
// append-built []liveLine{}. Ported verbatim from liveLines.
func LiveLines(segs []Segment, from int) ([]LiveLine, bool) {
	out := []LiveLine{}
	for n := from; n < len(segs) && len(out) < MaxLiveLines; n++ {
		sg := segs[n]
		out = append(out, LiveLine{N: n, Start: sg.Start, End: sg.End, Text: sg.Text, Source: sg.Source})
	}
	return out, from+len(out) < len(segs)
}
