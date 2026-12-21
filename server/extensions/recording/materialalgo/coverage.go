package materialalgo

import (
	"cmp"
	"math"
	"slices"
	"sort"
	"strings"

	"github.com/nwverse/persona/server/extensions/recording/livealgo"
	matwire "github.com/nwverse/persona/server/extensions/recording/materialalgo/wire"
)

// Limits of a day recording's coverage.
const (
	// MaxCoverageGaps is the most gaps a stored coverage keeps.
	MaxCoverageGaps = 500
	// MaxGapReasonBytes caps a gap reason's UTF-8 byte length.
	MaxGapReasonBytes = 32
)

// Coverage gap reasons (mirror recordingwire's closed set).
const (
	GapPaused      = "paused"
	GapInterrupted = "interrupted"
	GapStopped     = "stopped"
	GapPending     = "pending"
	GapLost        = "lost"
	GapErased      = "erased"
)

// The coverage shapes are the wire contract types, aliased here.
type (
	Coverage = matwire.Coverage
	Gap      = matwire.Gap
)

// finite reports whether f is a real number (not NaN or +/-Inf).
func finite(f float64) bool { return !math.IsNaN(f) && !math.IsInf(f, 0) }

// MendCoverage is c as the hub keeps it, mended rather than refused: to and the
// gaps clamped to 0 and above, a gap's ends put in order, empty gaps dropped,
// the rest sorted; overlapping gaps (and touching ones) of the same reason are
// made one, and where reasons differ the gap that starts first keeps the overlap.
// Past MaxCoverageGaps the closest gaps of the same reason are joined
// (joinGaps); erased gaps, what the recap's withdrawal reads, are never joined.
// Reasons are trimmed to MaxGapReasonBytes bytes, unknown ones kept. Only a
// number that is not finite is refused (JSON has none: Go callers). Ported
// verbatim from writers.mendCoverage.
func MendCoverage(c *Coverage) (*Coverage, error) {
	if c == nil {
		return nil, nil
	}
	if !finite(c.To) {
		return nil, badUpload("coverage.to must be a number")
	}
	out := &Coverage{To: max(0, c.To)}
	gaps := make([]Gap, 0, len(c.Gaps))
	for _, g := range c.Gaps {
		if !finite(g.From) || !finite(g.To) {
			return nil, badUpload("coverage gaps must be numbers")
		}
		g.From, g.To = max(0, g.From), max(0, g.To)
		if g.To < g.From {
			g.From, g.To = g.To, g.From
		}
		if g.To == g.From {
			continue
		}
		g.Reason = livealgo.CutBytes(strings.TrimSpace(strings.ToValidUTF8(g.Reason, "")), MaxGapReasonBytes)
		gaps = append(gaps, g)
	}
	sort.SliceStable(gaps, func(i, j int) bool {
		if gaps[i].From != gaps[j].From {
			return gaps[i].From < gaps[j].From
		}
		return gaps[i].To < gaps[j].To
	})
	for _, g := range gaps {
		if n := len(out.Gaps); n > 0 {
			last := &out.Gaps[n-1]
			switch {
			case g.Reason == last.Reason && g.From <= last.To:
				last.To = max(last.To, g.To)
				continue
			case g.From < last.To:
				if g.From = last.To; g.To <= g.From {
					continue // all of it inside the one before
				}
			}
		}
		out.Gaps = append(out.Gaps, g)
	}
	out.Gaps = joinGaps(out.Gaps, func(a, b Gap) bool { return a.Reason == b.Reason && a.Reason != GapErased })
	// Only a phone gone wrong alternates reasons this often: the closest of any reason then, erased still kept exactly,
	// so what the hub keeps stays bounded.
	out.Gaps = joinGaps(out.Gaps, func(a, b Gap) bool { return a.Reason != GapErased && b.Reason != GapErased })
	return out, nil
}

// joinGaps joins the closest neighbours among gaps (sorted, apart) that may be
// joined, the first one's reason kept, until at most MaxCoverageGaps are left
// or no pair may be.
func joinGaps(gaps []Gap, may func(a, b Gap) bool) []Gap {
	extra := len(gaps) - MaxCoverageGaps
	if extra <= 0 {
		return gaps
	}
	var pairs []int // i: gaps[i] and gaps[i+1]
	for i := range len(gaps) - 1 {
		if may(gaps[i], gaps[i+1]) {
			pairs = append(pairs, i)
		}
	}
	// Whether a pair may be joined is the same once its neighbours are: the closest extra pairs, in one pass.
	dist := func(i int) float64 { return gaps[i+1].From - gaps[i].To }
	slices.SortStableFunc(pairs, func(a, b int) int { return cmp.Compare(dist(a), dist(b)) })
	join := make([]bool, len(gaps))
	for _, i := range pairs[:min(extra, len(pairs))] {
		join[i] = true
	}
	out := gaps[:1]
	for i, g := range gaps[1:] {
		if join[i] {
			out[len(out)-1].To = g.To
			continue
		}
		out = append(out, g)
	}
	return out
}
