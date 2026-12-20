package recapalgo

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
)

// SpeakerContextHash fingerprints only what can change the labels or the
// owner mapping the recap prompt sees: state, quality, merges, minor marks, the
// "me" person, and the timeline turns and covered spans. Speaker stats and plain
// name edits deliberately do not change it. A nil context (no speaker block) is
// "". It is a verbatim move of writers.speakerContextHash.
func SpeakerContextHash(c *SpeakerContext) string {
	if c == nil {
		return ""
	}
	h := sha256.New()
	fmt.Fprintf(h, "state=%s\nquality=%s\n", c.State, c.Quality)
	for _, p := range c.People {
		fmt.Fprintf(h, "person=%s>%s minor=%t me=%t\n", p.ID, p.MergedInto, p.Minor, p.Me)
	}
	for _, t := range c.Turns {
		fmt.Fprintf(h, "turn=%g,%g,%s\n", t.Start, t.End, t.Speaker)
	}
	for _, cv := range c.Covered {
		fmt.Fprintf(h, "covered=%g,%g\n", cv[0], cv[1])
	}
	return hex.EncodeToString(h.Sum(nil)[:16])
}
