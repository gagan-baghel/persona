package supervision

import (
	"encoding/json"
	"time"

	"github.com/nwverse/persona/server/internal/conversationlog/logwire"
	"github.com/nwverse/persona/server/internal/proto"
	"github.com/nwverse/persona/server/internal/transcript"
)

// ownerResultTimestampSkew allows small backward clock steps (OwnerResultPagePredates).
const ownerResultTimestampSkew = 5 * time.Minute

// OwnerResultNeedleSafe reports whether s is a non-empty string JSON writes as itself between quotes: safe to look
// for in a conversation's stored history as written.
func OwnerResultNeedleSafe(s string) bool {
	if s == "" {
		return false
	}
	raw, err := json.Marshal(s)
	return err == nil && len(raw) == len(s)+2 && raw[0] == '"' && raw[len(raw)-1] == '"' && string(raw[1:len(raw)-1]) == s
}

// HasSupervisionRoundInput reports whether items hold the input of a supervision round.
func HasSupervisionRoundInput(items []proto.Item) bool {
	for i := range items {
		if transcript.IsSupervisionRoundInput(items, i) {
			return true
		}
	}
	return false
}

// OwnerResultPrefixBeforeFirstInput is items up to the first supervision round input (all of them when there is none).
func OwnerResultPrefixBeforeFirstInput(items []proto.Item) []proto.Item {
	for i := range items {
		if transcript.IsSupervisionRoundInput(items, i) {
			if i == 0 {
				return nil
			}
			return items[:i]
		}
	}
	return items
}

// OwnerResultPagePredates reports whether every item of a page of history is older than after, by more than a small
// backward clock step.
func OwnerResultPagePredates(items []proto.Item, after time.Time) bool {
	if after.IsZero() {
		return false
	}
	var maxTS time.Time
	for _, it := range items {
		if it.TS.After(maxTS) {
			maxTS = it.TS
		}
		if it.Fold != nil && it.Fold.Until.After(maxTS) {
			maxTS = it.Fold.Until
		}
	}
	return !maxTS.IsZero() && maxTS.Before(after.Add(-ownerResultTimestampSkew))
}

// OwnerResultItemsSafe verifies every incomplete item in items is a truncated payload that
// cannot affect reply, round, or turn-boundary classification.
func OwnerResultItemsSafe(items []proto.Item, checkSupervisionTools bool) bool {
	var uses map[string]proto.Item
	if checkSupervisionTools {
		uses = make(map[string]proto.Item)
		for _, it := range items {
			if it.Kind == proto.KindToolUse && it.ToolUseID != "" {
				uses[it.ToolUseID] = it
			}
		}
	}
	for _, it := range items {
		if it.Stored == nil || it.Stored.Complete {
			continue
		}
		if !ownerResultIncompleteItemSafe(it, uses, checkSupervisionTools) {
			return false
		}
	}
	return true
}

// ownerResultIncompleteItemSafe reports whether an incomplete item is a truncated payload that cannot change a reply,
// a round or a turn boundary.
func ownerResultIncompleteItemSafe(it proto.Item, uses map[string]proto.Item, checkSupervisionTools bool) bool {
	if it.Wake || it.SupervisionUser || it.Injected != nil || it.Fold != nil {
		return false
	}
	switch it.Kind {
	case proto.KindToolResult:
		if !checkSupervisionTools || it.ToolUseID == "" {
			return true
		}
		use, ok := uses[it.ToolUseID]
		return ok && !transcript.ToolUseMayAffectSupervision(use)
	case proto.KindToolUse:
		if !checkSupervisionTools {
			return true
		}
		return !transcript.ToolUseMayAffectSupervision(it)
	case proto.KindThinking:
		return true
	case proto.KindImage, proto.KindVisualization:
		return it.FullSize == 0 && it.Stored != nil && it.Stored.SourceBytes <= logwire.MaxItemBytes
	default:
		return false
	}
}
