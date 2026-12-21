package trackdispatch

import "github.com/nwverse/persona/server/internal/assistantwire"

// pushLevelRank orders the push levels, the most interrupting first.
func PushLevelRank(level string) int {
	switch level {
	case assistantwire.LevelP1:
		return 1
	case assistantwire.LevelP2:
		return 2
	}
	return 0
}

// impliedLevel is the level a push that is no card has: its own, or for "" the one the hub derives for a conversation
// that is not the main one (hub push_grading.go levelFor, fleet_link.go pushGradingNotifyLevel): a finished turn is
// P2, anything else P1. A track's conversation is never the main one.
func ImpliedLevel(kind, level string) string {
	switch {
	case level != "":
		return level
	case kind == assistantwire.NotifyDone:
		return assistantwire.LevelP2
	}
	return assistantwire.LevelP1
}

// cappedLevel is the level of a push of kind with level, held to at most limit: level itself (even "", for the hub to
// derive) when what it implies is no louder, else limit. A limit of P0 (or none) leaves every level as it is.
func CappedLevel(kind, level, limit string) string {
	if PushLevelRank(limit) == 0 || PushLevelRank(ImpliedLevel(kind, level)) >= PushLevelRank(limit) {
		return level
	}
	return limit
}

// cardPush: n carries a card (a question or an approval, a to-do's decision), which push_cap never lowers.
func CardPush(n assistantwire.Notification) bool {
	return n.Interaction != nil || n.Todo != nil || n.Kind == assistantwire.NotifyInput || n.Kind == assistantwire.NotifyDecide
}
