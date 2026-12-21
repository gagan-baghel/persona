package wire

// AskID is one live ask's id. Named because the feed batch selection keys its
// fed set by the ask id; the host maps recordingwire.LiveAsk.ID onto it
// without a bare string hop in the pure rule.
type AskID string

// AskState is one live ask's state as the feed batch rule reads it. The feed
// only takes answered asks; the host's recordingwire vocabulary also has
// pending and failed, which the rule never selects. Closed enough for the
// single comparison the batch makes.
type AskState string

const (
	// AskAnswered is the state of an ask whose answer may be fed.
	AskAnswered AskState = "answered"
)

// FeedAsk is the projection of one live ask the feed batch selection reads:
// its id, state, answer text and whether that answer was already fed. The
// host keeps the full recordingwire.LiveAsk for rendering and room filtering;
// the pure rule only needs these fields.
type FeedAsk struct {
	ID     AskID
	State  AskState
	Answer string
	Fed    bool
}

// FeedBatch is the pure batch FeedBatchOf builds: the live lines up to Upto
// that fit the rune cap (oldest first), how many older non-empty lines were
// left out, the answered asks not yet fed (all when fresh), their ids as the
// fed set, and the fresh/end flags. Nil Lines/Answers mean none, matching the
// host's append-built slices.
type FeedBatch struct {
	Upto    int
	Lines   []Segment
	LeftOut int
	Answers []FeedAsk
	Asks    map[AskID]bool
	SoFar   bool
	End     bool
}
