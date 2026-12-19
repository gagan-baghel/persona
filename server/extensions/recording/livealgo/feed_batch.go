package livealgo

import (
	"unicode/utf8"

	feedwire "github.com/nwverse/persona/server/extensions/recording/livealgo/wire"
)

// FeedBatchRunes is the most live text (runes) one feed batch carries. The
// latest lines that fit are kept; every older non-empty line is counted left
// out. Copied verbatim from the recording module's feedBatchRunes.
const FeedBatchRunes = 12000

// Strong contract aliases so callers name them livealgo.FeedAsk and friends.
type (
	AskID     = feedwire.AskID
	AskState  = feedwire.AskState
	FeedAsk   = feedwire.FeedAsk
	FeedBatch = feedwire.FeedBatch
)

// AskAnswered is the state of an ask whose answer is fed.
const AskAnswered = feedwire.AskAnswered

// FeedBatchOf builds the batch of l's live lines and asks: the lines from the
// last one fed (from the start when fresh, the session not being the one fed
// before), the latest that fit FeedBatchRunes, and the questions answered and
// not given yet (all of them when fresh). Empty positions are never fed. It
// returns the upto position, the selected lines oldest first, the count of
// older non-empty lines left out, the selected asks in log order with their
// id set, and the fresh/end flags. Ported verbatim from feedBatchOf; nil and
// empty inputs keep their nil-vs-empty result semantics.
func FeedBatchOf(segs []Segment, asks []FeedAsk, fed int, fresh, end bool) FeedBatch {
	b := FeedBatch{Upto: len(segs), SoFar: fresh, End: end, Asks: map[AskID]bool{}}
	from := min(fed, b.Upto)
	if fresh {
		from = 0
	}
	runes := 0
	for i := b.Upto - 1; i >= from; i-- { // the latest first; once one does not fit, every older one is left out
		sg := segs[i]
		if sg.Text == "" {
			continue
		}
		if n := utf8.RuneCountInString(sg.Text); b.LeftOut == 0 && runes+n <= FeedBatchRunes {
			runes += n
			b.Lines = append(b.Lines, sg)
			continue
		}
		b.LeftOut++
	}
	for i, j := 0, len(b.Lines)-1; i < j; i, j = i+1, j-1 {
		b.Lines[i], b.Lines[j] = b.Lines[j], b.Lines[i]
	}
	for _, a := range asks {
		if a.State == AskAnswered && a.Answer != "" && (fresh || !a.Fed) {
			b.Answers = append(b.Answers, a)
			b.Asks[a.ID] = true
		}
	}
	return b
}
